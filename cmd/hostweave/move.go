// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"hostweave/internal/api"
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
		return fmt.Errorf("nie ma instancji %s w projekcie %s", name, project)
	}
	if len(found) > 1 {
		return fmt.Errorf("instancja %s jest na kilku hostach; podaj HOST:%s", name, name)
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
			return errors.New("host przerwał przenoszenie; sprawdź hostweave status i stan instancji w Incusie")
		}
		for _, j := range v.Status[found[0].Host].Jobs {
			if j.ID != job.ID {
				continue
			}
			misses = 0
			if j.Text != last {
				fmt.Println(j.Text)
				last = j.Text
			}
			if j.Error {
				return errors.New("przenoszenie nie powiodło się")
			}
			if j.Done {
				return waitVisible(to, name, project)
			}
		}
	}
}

// waitVisible czeka, aż host docelowy ogłosi instancję, żeby kolejne polecenie już ją widziało.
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
	return nil // przeniesienie się udało; status dotrze później
}
