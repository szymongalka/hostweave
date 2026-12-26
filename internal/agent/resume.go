// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"slices"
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

func (a *Agent) setMoving(m moving, on bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(a.moves), func(x moving) bool { return x == m })
	if on {
		next = append(next, m)
	}
	if err := system.WriteJSON(movesFile, next); err != nil {
		return err
	}
	a.moves = next
	return nil
}

// resumeMoves starts the instances left stopped by a move that broke off. The original is removed only after
// a complete copy, so as long as it is on this host, it is the one to start.
func (a *Agent) resumeMoves(insts []mesh.Instance) error {
	a.mu.Lock()
	for m, since := range a.broken {
		if since.IsZero() {
			a.broken[m] = time.Now()
		}
	}
	broken := maps.Clone(a.broken)
	a.mu.Unlock()
	var errs []error
	for m, since := range broken {
		done, result := a.resume(m, since, insts)
		if !done {
			if result != nil {
				errs = append(errs, fmt.Errorf("%s: %w", m.Name, result))
			}
			continue
		}
		if err := a.setMoving(m, false); err != nil {
			errs = append(errs, err)
			continue
		}
		a.mu.Lock()
		delete(a.broken, m)
		a.mu.Unlock()
		if result != nil {
			now := time.Now()
			job := mesh.Job{ID: fmt.Sprintf("%s/%s@%d", m.Project, m.Name, now.UnixNano()), Text: m.Name + " → " + a.snapshot().State.Hosts[m.To].Name + ": error: " + result.Error(), Started: now.Unix(), Done: true, Error: true}
			log.Print(job.Text)
			a.setJob(job)
		}
	}
	return errors.Join(errs...)
}

// resume reports whether the move needs no more attention, and what to tell the user.
func (a *Agent) resume(m moving, since time.Time, insts []mesh.Instance) (done bool, result error) {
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
	err := a.startMoved(m)
	if err != nil && time.Since(since) > resumeLimit {
		return true, fmt.Errorf("the move was interrupted and the instance could not be started on the new host: %w", err)
	}
	return err == nil, err
}

// startMoved starts an instance that is already on the other host.
func (a *Agent) startMoved(m moving) error {
	if h, ok := a.snapshot().State.Hosts[m.To]; !ok || h.Deleted {
		return errors.New("no such destination host")
	}
	remote := remoteName(m.To)
	if err := a.ensureRemote(remote, m.To); err != nil {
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
