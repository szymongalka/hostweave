// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const allGroup = "default" // the only group, as in a new cluster

func (s *Server) cluster(r *request) error {
	if !r.read() {
		return fail(http.StatusNotImplemented, "the hosts are independent and Hostweave manages the list; use the hostweave command or its panel")
	}
	name := r.at(2)
	waiting := map[int]int{} // definitions to change, per host
	if s.Missed != nil {
		seen := map[int]map[ref]bool{}
		for _, e := range s.Missed() {
			if seen[e.Host] == nil {
				seen[e.Host] = map[ref]bool{}
			}
			seen[e.Host][refOf(e)] = true
			waiting[e.Host] = len(seen[e.Host])
		}
	}
	switch r.at(1) {
	case "":
		reply(r.w, object{"enabled": true, "server_name": r.self().Name, "member_config": []any{}}, nil)
		return nil
	case "members":
		if name == "" {
			out := []any{}
			for _, m := range r.members {
				if r.query.Get("recursion") == "" {
					out = append(out, "/1.0/cluster/members/"+url.PathEscape(m.Name))
				} else {
					out = append(out, m.describe(waiting[m.ID]))
				}
			}
			reply(r.w, out, nil)
			return nil
		}
		for _, m := range r.members {
			if m.Name != name {
				continue
			}
			if r.at(3) == "state" {
				return s.memberState(r, m)
			}
			reply(r.w, m.describe(waiting[m.ID]), nil)
			return nil
		}
	case "groups":
		group := object{"name": allGroup, "description": "All hosts", "members": strings.Split(names(r.members), ", "), "config": object{}, "used_by": []any{}}
		switch name {
		case "":
			if r.query.Get("recursion") == "" {
				reply(r.w, []string{"/1.0/cluster/groups/" + allGroup}, nil)
			} else {
				reply(r.w, []any{group}, nil)
			}
			return nil
		case allGroup:
			reply(r.w, group, nil)
			return nil
		}
	}
	return fail(http.StatusNotFound, "not found")
}

func (m Member) describe(waiting int) object {
	status, text := "Online", "Independent host"
	if !m.Online {
		status, text = "Offline", "No sign of life"
	}
	if waiting > 0 {
		text += fmt.Sprintf("; changes to catch up on: %d", waiting)
	}
	return object{
		"server_name": m.Name, "url": m.URL, "status": status, "message": text, "architecture": "x86_64", // the only one Hostweave supports
		"database": false, "roles": []string{}, "groups": []string{allGroup}, "failure_domain": "default", "description": "", "config": object{},
	}
}

func (s *Server) memberState(r *request, m Member) error {
	if !m.Online {
		return offline(m)
	}
	a, err := m.call(r.Context(), http.MethodGet, "/1.0/resources", nil, "")
	if err != nil {
		return err
	}
	res, err := decode[struct {
		CPU    struct{ Total int64 }
		Memory struct{ Used, Total int64 }
		Load   struct {
			Average1Min, Average5Min, Average10Min float64
			Processes                              int64
		}
	}](strings.NewReader(string(a.Metadata)))
	if err != nil {
		return err
	}
	pools := object{}
	if a, err = m.call(r.Context(), http.MethodGet, "/1.0/storage-pools", nil, ""); err != nil {
		return err
	}
	list, err := decode[[]string](strings.NewReader(string(a.Metadata)))
	if err != nil {
		return err
	}
	for _, p := range list {
		if a, err := m.call(r.Context(), http.MethodGet, p+"/resources", nil, ""); err == nil {
			pools[p[strings.LastIndex(p, "/")+1:]] = a.Metadata
		}
	}
	reply(r.w, object{
		"sysinfo": object{
			"uptime":        0, // Incus does not report it for a single host; the web UI then shows a dash
			"load_averages": []float64{res.Load.Average1Min, res.Load.Average5Min, res.Load.Average10Min}, "processes": res.Load.Processes,
			"total_ram": res.Memory.Total, "free_ram": res.Memory.Total - res.Memory.Used, "shared_ram": 0, "buffered_ram": 0,
			"total_swap": 0, "free_swap": 0, "logical_cpus": res.CPU.Total,
		},
		"storage_pools": pools,
	}, nil)
	return nil
}
