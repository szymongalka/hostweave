// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

func (a *Agent) setJob(j mesh.Job) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i := slices.IndexFunc(a.jobs, func(x mesh.Job) bool { return x.ID == j.ID }); i >= 0 {
		a.jobs[i] = j
	} else {
		a.jobs = append(a.jobs, j)
	}
	if st, ok := a.status[a.Local.ID]; ok { // visible at once, without waiting for the next round
		st.Jobs, st.Seq = slices.Clone(a.jobs), mesh.Stamp(st.Seq)
		a.status[a.Local.ID] = st
	}
}

func (a *Agent) move(r api.MoveReq) (mesh.Job, error) {
	s := a.snapshot()
	dst, ok := s.State.Hosts[r.To]
	if !ok || dst.Deleted || dst.Pending {
		return mesh.Job{}, errors.New("no such destination host")
	}
	if r.From == r.To {
		return mesh.Job{}, errors.New("the instance is already on this host")
	}
	if r.From != a.Local.ID {
		var j mesh.Job
		err := a.call(mesh.HostIP(r.From), "/move", r, &j)
		return j, err
	}
	i := slices.IndexFunc(s.Status[a.Local.ID].Instances, func(x mesh.Instance) bool { return x.Name == r.Name && x.Project == r.Project })
	if i < 0 {
		return mesh.Job{}, errors.New("no such instance on this host")
	}
	in := s.Status[a.Local.ID].Instances[i]
	if slices.ContainsFunc(s.Status[r.To].Instances, func(x mesh.Instance) bool { return x.Name == r.Name && x.Project == r.Project }) {
		return mesh.Job{}, fmt.Errorf("host %s already has an instance named %s", dst.Name, r.Name)
	}
	a.mu.Lock()
	for _, j := range a.jobs {
		if !j.Done && strings.HasPrefix(j.ID, r.Project+"/"+r.Name+"@") {
			a.mu.Unlock()
			return mesh.Job{}, errors.New("this instance is already being moved")
		}
	}
	if slices.ContainsFunc(a.moves, func(m moving) bool { return m.Name == r.Name && m.Project == r.Project }) {
		a.mu.Unlock()
		return mesh.Job{}, errors.New("this instance is already being moved")
	}
	now := time.Now()
	job := mesh.Job{ID: fmt.Sprintf("%s/%s@%d", r.Project, r.Name, now.UnixNano()), Text: r.Name + " → " + dst.Name + ": preparing", Started: now.Unix()}
	a.jobs = append(a.jobs, job)
	a.mu.Unlock()
	started := job // the goroutine below changes job
	go func() {
		step := func(t string) { job.Text = r.Name + " → " + dst.Name + ": " + t; a.setJob(job) }
		err := a.doMove(in, dst, step)
		job.Done, job.Error = true, err != nil
		if err != nil {
			step("error: " + err.Error())
		} else {
			step(fmt.Sprintf("done in %.0f s", time.Since(now).Seconds()))
		}
		log.Print(job.Text)
		a.poke()
	}()
	return started, nil
}

func (a *Agent) doMove(in mesh.Instance, dst mesh.Host, step func(string)) error {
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
	for _, n := range in.Nics {
		if n.IP == "" && in.Status != "Stopped" {
			return errors.New("the instance has no pinned address yet, try again in a moment")
		}
	}
	remote := remoteName(dst.ID)
	if err := a.ensureRemote(remote, dst.ID); err != nil {
		return err
	}
	running, stopped := in.Status == "Running", false
	if running {
		m := moving{Project: in.Project, Name: in.Name, To: dst.ID}
		if err := a.setMoving(m, true); err != nil {
			return err
		}
		defer func() {
			if stopped {
				a.mu.Lock()
				a.broken[m] = time.Time{} // the Incus loop tries to start it
				a.mu.Unlock()
				return
			}
			_ = a.setMoving(m, false)
		}()
		step("stopping")
		if _, err := system.RunIn(2*time.Minute, "", "incus", "stop", in.Name, "--project", in.Project, "--timeout", "90"); err != nil {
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

func remoteName(host int) string { return fmt.Sprintf("hostweave-h%d", host) }

func (a *Agent) ensureRemote(remote string, id int) error {
	a.remoteMu.Lock() // two moves at once would remove each other's remote
	defer a.remoteMu.Unlock()
	if _, err := system.Run("incus", "query", remote+":/1.0/instances"); err == nil {
		return nil
	}
	_, _ = system.Run("incus", "remote", "remove", remote)
	var token string
	if err := a.call(mesh.HostIP(id), "/trust", nil, &token); err != nil {
		return fmt.Errorf("destination host is not responding: %w", err)
	}
	_, err := system.RunIn(time.Minute, "", "incus", "remote", "add", remote, token)
	return err
}

// trustToken lets the host into this Incus. It asks only when it has no access, so an entry it already has, for example
// from before this host left the network and joined again, is of no use and would make Incus refuse the new one.
func (a *Agent) trustToken(from int) (string, error) {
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
