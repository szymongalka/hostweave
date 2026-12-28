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
	from, err := findInstance(v, name, project)
	if err != nil {
		return err
	}
	name, project = from.In.Name, from.In.Project
	var job mesh.Job
	if err := api.Local("POST", "/move", api.MoveReq{Name: name, Project: project, From: from.Host, To: to}, &job); err != nil {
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
			if v.Stale(from.Host) {
				return fmt.Errorf("host %s is not responding; when it is back, check hostweave status and the state of the instance", v.State.Hosts[from.Host].Name)
			}
			return errors.New("the host stopped the move; check hostweave status and the state of the instance in Incus")
		}
		j, ok := moveReport(v, from.Host, job.ID)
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

// findInstance finds the instance given as [HOST:]NAME or, the way hostweave status shows it, [HOST:]PROJECT/NAME.
func findInstance(v mesh.View, name, project string) (mesh.Row, error) {
	from := 0
	if h, n, ok := strings.Cut(name, ":"); ok {
		var err error
		if from, err = v.HostByName(h); err != nil {
			return mesh.Row{}, err
		}
		name = n
	}
	label := name
	if p, n, ok := strings.Cut(name, "/"); ok { // no instance name contains it
		project, name = p, n
	}
	var found []mesh.Row
	for _, r := range v.Rows() {
		if r.In.Name == name && r.In.Project == project && (from == 0 || r.Host == from) {
			found = append(found, r)
		}
	}
	if len(found) == 0 {
		return mesh.Row{}, fmt.Errorf("no instance %s in project %s", name, project)
	}
	if len(found) > 1 {
		return mesh.Row{}, fmt.Errorf("instance %s is on several hosts; use HOST:%s", label, label)
	}
	return found[0], nil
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
