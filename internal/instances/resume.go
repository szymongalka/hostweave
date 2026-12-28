// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

const (
	movesFile = "moves.json"
	// A stop requested by the previous agent may still be running in Incus, which gives it 90 s.
	stopSettles = 2 * time.Minute
	// How long to look for the instance on the other host, which may be starting as well.
	resumeLimit = 10 * time.Minute
)

// moving is a running instance that was stopped to be moved. It is saved, so that the next agent
// starts it again if this one ends in the middle.
type moving struct {
	Project, Name string
	To            int
}

func (k *Keeper) setMoving(m moving, on bool) error {
	k.Lock()
	defer k.Unlock()
	next := slices.DeleteFunc(slices.Clone(k.moves), func(x moving) bool { return x == m })
	if on {
		next = append(next, m)
	}
	if err := system.WriteJSON(movesFile, next); err != nil {
		return err
	}
	k.moves = next
	return nil
}

// resumeMoves starts the instances left stopped by a move that broke off. The original is removed only after
// a complete copy, so as long as it is on this host, it is the one to start.
func (k *Keeper) resumeMoves(insts []mesh.Instance) error {
	k.Lock()
	for m, since := range k.broken {
		if since.IsZero() {
			k.broken[m] = time.Now()
		}
	}
	broken := maps.Clone(k.broken)
	k.Unlock()
	var errs []error
	for m, since := range broken {
		done, result := k.resume(m, since, insts)
		if !done {
			if result != nil {
				errs = append(errs, fmt.Errorf("%s: %w", m.Name, result))
			}
			continue
		}
		if err := k.setMoving(m, false); err != nil {
			errs = append(errs, err)
			continue
		}
		k.Lock()
		delete(k.broken, m)
		k.Unlock()
		if result != nil {
			now := time.Now()
			job := mesh.Job{ID: fmt.Sprintf("%s/%s@%d", m.Project, m.Name, now.UnixNano()), Text: m.Name + " → " + k.Snapshot().State.Hosts[m.To].Name + ": error: " + result.Error(), Started: now.Unix(), Done: true, Error: true}
			log.Print(job.Text)
			k.setJob(job)
		}
	}
	return errors.Join(errs...)
}

// resume reports whether the move needs no more attention, and what to tell the user.
func (k *Keeper) resume(m moving, since time.Time, insts []mesh.Instance) (done bool, result error) {
	i := slices.IndexFunc(insts, func(x mesh.Instance) bool { return x.Name == m.Name && x.Project == m.Project })
	if i >= 0 {
		if insts[i].Status == "Running" {
			return time.Since(since) > stopSettles, nil
		}
		if _, err := system.RunIn(2*time.Minute, "", "incus", "start", m.Name, "--project", m.Project); err != nil {
			return false, err
		}
		return true, errors.New("the move was interrupted, the instance runs on the old host again (delete an unfinished copy on the new one, if there is any)")
	}
	err := k.startMoved(m)
	if err != nil && time.Since(since) > resumeLimit {
		return true, fmt.Errorf("the move was interrupted and the instance could not be started on the new host: %w", err)
	}
	if err == nil {
		k.endMove(m)
	}
	return err == nil, err
}

// endMove corrects the report of a move that failed only at the first start on the new host.
func (k *Keeper) endMove(m moving) {
	k.Lock()
	i := -1
	for n, j := range k.jobs {
		if j.Done && j.Error && strings.HasPrefix(j.ID, m.Project+"/"+m.Name+"@") {
			i = n // the last one is about this move
		}
	}
	if i < 0 {
		k.Unlock()
		return
	}
	job := k.jobs[i]
	k.Unlock()
	job.Error = false
	job.Text = m.Name + " → " + k.Snapshot().State.Hosts[m.To].Name + ": " + fmt.Sprintf("done in %.0f s", time.Since(time.Unix(job.Started, 0)).Seconds())
	log.Print(job.Text)
	k.setJob(job)
}

// startMoved starts an instance that is already on the other host.
func (k *Keeper) startMoved(m moving) error {
	if h, ok := k.Snapshot().State.Hosts[m.To]; !ok || h.Deleted {
		return errors.New("no such destination host")
	}
	remote := remoteName(m.To)
	if err := k.ensureRemote(remote, m.To); err != nil {
		return err
	}
	out, err := system.Run("incus", "query", remote+":/1.0/instances/"+url.PathEscape(m.Name)+"?project="+url.QueryEscape(m.Project))
	if err != nil {
		return err
	}
	var in struct{ Status string }
	if err := json.Unmarshal([]byte(out), &in); err != nil {
		return err
	}
	if in.Status == "Running" {
		return nil
	}
	_, err = system.RunIn(2*time.Minute, "", "incus", "start", remote+":"+m.Name, "--project", m.Project)
	return err
}
