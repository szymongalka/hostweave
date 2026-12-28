// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

func (k *Keeper) setJob(j mesh.Job) {
	if j.Done {
		j.Ended = time.Now().Unix()
	}
	k.Lock()
	defer k.Unlock()
	if i := slices.IndexFunc(k.jobs, func(x mesh.Job) bool { return x.ID == j.ID }); i >= 0 {
		k.jobs[i] = j
	} else {
		k.jobs = append(k.jobs, j)
	}
	if st, ok := k.Status[k.Self]; ok { // visible at once, without waiting for the next round
		st.Jobs, st.Seq = slices.Clone(k.jobs), mesh.Stamp(st.Seq)
		k.Status[k.Self] = st
	}
}

// Move starts moving the instance to another host. The host that has it does the work.
func (k *Keeper) Move(r api.MoveReq) (mesh.Job, error) {
	s := k.Snapshot()
	dst, ok := s.State.Hosts[r.To]
	if !ok || dst.Deleted || dst.Pending {
		return mesh.Job{}, errors.New("no such destination host")
	}
	if r.From == r.To {
		return mesh.Job{}, errors.New("the instance is already on this host")
	}
	if r.From != k.Self {
		var j mesh.Job
		err := k.call(r.From, "/move", r, &j)
		return j, err
	}
	i := slices.IndexFunc(s.Status[k.Self].Instances, func(x mesh.Instance) bool { return x.Name == r.Name && x.Project == r.Project })
	if i < 0 {
		return mesh.Job{}, errors.New("no such instance on this host")
	}
	in := s.Status[k.Self].Instances[i]
	if slices.ContainsFunc(s.Status[r.To].Instances, func(x mesh.Instance) bool { return x.Name == r.Name && x.Project == r.Project }) {
		return mesh.Job{}, fmt.Errorf("host %s already has an instance named %s", dst.Name, r.Name)
	}
	k.Lock()
	for _, j := range k.jobs {
		if !j.Done && strings.HasPrefix(j.ID, r.Project+"/"+r.Name+"@") {
			k.Unlock()
			return mesh.Job{}, errors.New("this instance is already being moved")
		}
	}
	if slices.ContainsFunc(k.moves, func(m moving) bool { return m.Name == r.Name && m.Project == r.Project }) {
		k.Unlock()
		return mesh.Job{}, errors.New("this instance is already being moved")
	}
	now := time.Now()
	job := mesh.Job{ID: fmt.Sprintf("%s/%s@%d", r.Project, r.Name, now.UnixNano()), Text: r.Name + " → " + dst.Name + ": preparing", Started: now.Unix()}
	k.jobs = append(k.jobs, job)
	k.Unlock()
	started := job // the goroutine below changes job
	go func() {
		step := func(t string) { job.Text = r.Name + " → " + dst.Name + ": " + t; k.setJob(job) }
		err := system.Guard(func() error { return k.doMove(in, dst, step) })
		job.Done, job.Error = true, err != nil
		if err != nil {
			step("error: " + err.Error())
		} else {
			step(fmt.Sprintf("done in %.0f s", time.Since(now).Seconds()))
		}
		log.Print(job.Text)
		k.Poke()
	}()
	return started, nil
}

func (k *Keeper) doMove(in mesh.Instance, dst mesh.Host, step func(string)) error {
	// The published status may be a few seconds old, and it decides whether to start the instance again.
	live, err := incus.Instances()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(live, func(x mesh.Instance) bool { return x.Name == in.Name && x.Project == in.Project })
	if i < 0 {
		return errors.New("the instance is no longer on this host")
	}
	in = live[i]
	if in.Ephemeral && in.Status != "Stopped" {
		return errors.New("the instance is ephemeral, so stopping it for the move would delete it; set ephemeral to false in Incus first")
	}
	for _, n := range in.Nics {
		if n.IP == "" && in.Status != "Stopped" {
			return errors.New("the instance has no pinned address yet, try again in a moment")
		}
	}
	if in.Status == "Frozen" {
		return errors.New("the instance is paused; resume it or stop it before moving")
	}
	remote := remoteName(dst.ID)
	if err := k.ensureRemote(remote, dst.ID); err != nil {
		return err
	}
	if err := canTake(remote, dst.Name, in); err != nil {
		return err
	}
	running, stopped := in.Status == "Running", false
	if running {
		m := moving{Project: in.Project, Name: in.Name, To: dst.ID}
		if err := k.setMoving(m, true); err != nil {
			return err
		}
		defer func() {
			if stopped || k.setMoving(m, false) != nil { // the Incus loop tries to start it, or to save the end again
				k.Lock()
				k.broken[m] = time.Time{}
				k.Unlock()
			}
		}()
		step("stopping")
		if _, err := system.RunIn(2*time.Minute, "", "incus", "stop", in.Name, "--project", in.Project, "--timeout", "90"); err != nil {
			stopped = true // or it still may be: the guest got the request and can take longer
			return fmt.Errorf("could not stop the instance: %w", err)
		}
	}
	step("copying data")
	if _, err := system.RunIn(24*time.Hour, "", "incus", "move", in.Name, remote+":"+in.Name, "--project", in.Project, "--target-project", in.Project); err != nil {
		if running {
			if _, e := system.RunIn(2*time.Minute, "", "incus", "start", in.Name, "--project", in.Project); e != nil {
				stopped = true
				return fmt.Errorf("%w; starting it again on the old host failed too: %v", err, e)
			}
			return fmt.Errorf("%w (the instance keeps running on the old host)", err)
		}
		return err
	}
	if running {
		step("starting")
		if _, err := system.RunIn(2*time.Minute, "", "incus", "start", remote+":"+in.Name, "--project", in.Project); err != nil {
			stopped = true
			return fmt.Errorf("moved, but could not start: %w", err)
		}
	}
	return nil
}

// canTake finds what the new host lacks before the instance is stopped, because Incus would refuse the copy only after that.
func canTake(remote, host string, in mesh.Instance) error {
	has := func(path string) (bool, error) {
		_, err := system.Run("incus", "query", remote+":/1.0/"+path)
		if err != nil && strings.Contains(strings.ToLower(err.Error()), "not found") {
			return false, nil
		}
		return true, err
	}
	if ok, err := has("projects/" + url.PathEscape(in.Project)); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("host %s has no project %s; create it there first", host, in.Project)
	}
	for _, p := range in.Profiles {
		if ok, err := has("profiles/" + url.PathEscape(p) + "?project=" + url.QueryEscape(in.Project)); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("host %s has no profile %s; create it there first", host, p)
		}
	}
	return devicesFit(has, host, in)
}

// devicesFit finds a network or volume that a device uses and the new host lacks.
func devicesFit(has func(path string) (bool, error), host string, in mesh.Instance) error {
	project := "?project=" + url.QueryEscape(in.Project)
	var cur struct {
		Devices map[string]map[string]string `json:"expanded_devices"`
	}
	if err := incus.Call("GET", "/1.0/instances/"+url.PathEscape(in.Name)+project, nil, &cur); err != nil {
		return err
	}
	for _, dev := range slices.Sorted(maps.Keys(cur.Devices)) {
		d := cur.Devices[dev]
		network, where := d["network"], project
		if network == "" && d["type"] == "nic" { // an interface of the host itself, which Incus lists only in the default project
			network, where = d["parent"], "?project=default"
		}
		if network != "" {
			if ok, err := has("networks/" + url.PathEscape(network) + where); err != nil {
				return err
			} else if !ok {
				return fmt.Errorf("host %s has no network %s, which device %s uses; create it there or remove the device first", host, network, dev)
			}
		}
		if d["type"] == "disk" && d["pool"] != "" && d["source"] != "" {
			volume, _, _ := strings.Cut(d["source"], "/") // the rest is a path inside the volume
			if ok, err := has("storage-pools/" + url.PathEscape(d["pool"]) + "/volumes/custom/" + url.PathEscape(volume) + project); err != nil {
				return err
			} else if !ok {
				return fmt.Errorf("device %s uses volume %s, which is not on host %s and does not move with the instance; copy it there or remove the device first", dev, volume, host)
			}
		}
	}
	return nil
}

func remoteName(host int) string { return fmt.Sprintf("hostweave-h%d", host) }

func (k *Keeper) ensureRemote(remote string, id int) error {
	k.remoteMu.Lock() // two moves at once would remove each other's remote
	defer k.remoteMu.Unlock()
	if _, err := system.Run("incus", "query", remote+":/1.0/instances"); err == nil {
		return nil
	}
	_, _ = system.Run("incus", "remote", "remove", remote)
	var token string
	if err := k.call(id, "/trust", nil, &token); err != nil {
		if _, silent := errors.AsType[*url.Error](err); silent {
			return fmt.Errorf("destination host is not responding: %w", err)
		}
		return fmt.Errorf("destination host did not give access to its Incus: %w", err)
	}
	_, err := system.RunIn(time.Minute, "", "incus", "remote", "add", remote, token)
	return err
}

// TrustToken lets the host into this Incus. It asks only when it has no access, so an entry it already has, for example
// from before this host left the network and joined again, is of no use and would make Incus refuse the new one.
func (k *Keeper) TrustToken(from int) (string, error) {
	if err := incus.RevokeTrust([]int{from}); err != nil {
		return "", err
	}
	out, err := system.Run("incus", "config", "trust", "add", incus.TrustName(from), "-q")
	if err != nil {
		return "", err
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return "", errors.New("incus returned no token")
	}
	return f[len(f)-1], nil
}
