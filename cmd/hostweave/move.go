// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/i18n"
	"hostweave/internal/mesh"
)

func cmdMove(name, host, project string) error {
	v, err := api.View()
	if err != nil {
		return err
	}
	to, err := v.HostByName(host)
	if err != nil {
		return err
	}
	from := 0
	if h, n, ok := strings.Cut(name, ":"); ok {
		if from, err = v.HostByName(h); err != nil {
			return err
		}
		name = n
	}
	var found []mesh.Row
	for _, r := range v.Rows() {
		if r.In.Name == name && r.In.Project == project && (from == 0 || r.Host == from) {
			found = append(found, r)
		}
	}
	if len(found) == 0 {
		return fmt.Errorf("no instance %s in project %s", name, project)
	}
	if len(found) > 1 {
		return fmt.Errorf("instance %s is on several hosts; use HOST:%s", name, name)
	}
	var job mesh.Job
	if err := api.Local("POST", "/move", api.MoveReq{Name: name, Project: project, From: found[0].Host, To: to}, &job); err != nil {
		return err
	}
	last, misses := "", 0
	for {
		time.Sleep(700 * time.Millisecond)
		v, err := api.View()
		if err != nil {
			if misses++; misses > 20 {
				return err
			}
			continue
		}
		if misses++; misses > 45 {
			if v.Stale(found[0].Host) {
				return fmt.Errorf("host %s is not responding; when it is back, check hostweave status and the state of the instance", v.State.Hosts[found[0].Host].Name)
			}
			return errors.New("the host stopped the move; check hostweave status and the state of the instance in Incus")
		}
		j, ok := moveReport(v, found[0].Host, job.ID)
		if !ok {
			continue
		}
		misses = 0
		if j.Text != last {
			fmt.Println(i18n.Text(j.Text))
			last = j.Text
		}
		if j.Error {
			return errors.New("the move failed")
		}
		if j.Done {
			return waitVisible(to, name, project)
		}
	}
}

// moveReport finds what the source host says about the move. An old report does not count, the host may be gone.
func moveReport(v mesh.View, host int, id string) (mesh.Job, bool) {
	if v.Stale(host) {
		return mesh.Job{}, false
	}
	for _, j := range v.Status[host].Jobs {
		if j.ID == id {
			return j, true
		}
	}
	return mesh.Job{}, false
}

// waitVisible waits until the destination host announces the instance, so that the next command can see it.
func waitVisible(host int, name, project string) error {
	for range 30 {
		if v, err := api.View(); err == nil {
			for _, in := range v.Status[host].Instances {
				if in.Name == name && in.Project == project {
					return nil
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return nil // the move succeeded; the status will arrive later
}
