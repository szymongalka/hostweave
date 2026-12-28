// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"cmp"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

func (s *Server) instances(r *request, target string) error {
	name := r.at(1)
	switch {
	case name == "" && r.read():
		return s.instanceList(r)
	case name == "" && r.Method == http.MethodPost:
		m, err := r.placeInstance(target)
		if err != nil {
			return err
		}
		s.forward(r, m, false)
		return nil
	case name == "": // a change of the state of all instances
		return unsupported()
	}
	var m Member
	var err error
	move := len(r.path) == 2 && r.Method == http.MethodPost // there the target is the new host
	if target != "" && !move {
		m, err = r.member(target)
	} else {
		m, err = r.findInstance(name)
	}
	if err != nil {
		return err
	}
	if move {
		b, err := r.body()
		if err != nil {
			return err
		}
		if target != "" && target != m.Name {
			return s.startMove(r, m, target, b)
		}
		to, _ := b["name"].(string)
		project, _ := b["project"].(string)
		to, project = cmp.Or(to, name), cmp.Or(project, r.project())
		if to != name || project != r.project() {
			c := *r
			c.query = url.Values{"project": {project}}
			if err := c.nameFree(to); err != nil {
				return err
			}
		}
	}
	s.forward(r, m, located(len(r.path) == 2 && r.read()))
	return nil
}

func (s *Server) instanceList(r *request) error {
	if r.query.Get("recursion") == "" {
		return s.list(r)
	}
	out := []any{}
	res := all(r.Context(), r.online(), get(r.Context(), r.url()))
	silent := map[int]bool{}
	for _, m := range r.members {
		silent[m.ID] = !m.Online
	}
	for _, a := range res {
		if a.err != nil {
			if a.ID == r.self().ID {
				return a.err
			}
			silent[a.ID] = !isNotFound(a.err) // not found: this host does not have the project
			continue
		}
		items, err := decode[[]object](strings.NewReader(string(a.Metadata)))
		if err != nil {
			return err
		}
		for _, o := range items {
			o["location"] = a.Name
			out = append(out, o)
		}
	}
	match := nameFilter(r.query.Get("filter"))
	for _, m := range r.members {
		if !silent[m.ID] {
			continue
		}
		for _, i := range m.Instances {
			if match(i.Name) && (r.query.Get("all-projects") == "true" || i.Project == r.project()) {
				out = append(out, instanceOf(m, i))
			}
		}
	}
	reply(r.w, out, nil)
	return nil
}

var nameEq = regexp.MustCompile(`^name eq (\S+)$`)

// nameFilter understands the filter by name, which the web UI always sends. Any other leaves out
// the hosts that do not answer, because little is known about their instances.
func nameFilter(filter string) func(string) bool {
	if filter == "" {
		return func(string) bool { return true }
	}
	if m := nameEq.FindStringSubmatch(filter); m != nil {
		if re, err := regexp.Compile("(?i)^(?:" + m[1] + ")$"); err == nil {
			return re.MatchString
		}
	}
	return func(string) bool { return false }
}

// nameFree keeps names unique in the whole network, as in a cluster. Moving an instance depends on it.
func (r *request) nameFree(name string) error {
	m, err := r.findInstance(name)
	switch {
	case isNotFound(err):
		return nil
	case err != nil:
		return err
	}
	return fail(http.StatusConflict, "host %s already has an instance named %s", m.Name, name)
}

// placeInstance chooses the host for a new instance.
func (r *request) placeInstance(target string) (Member, error) {
	var on Member
	var err error
	if target == "@"+allGroup { // any host of the only group
		target = ""
	}
	if target != "" {
		if on, err = r.member(target); err != nil {
			return on, err
		}
	}
	if !r.isJSON() { // an uploaded backup, too large to look inside
		if n := cmp.Or(r.Header.Get("X-Incus-name"), r.Header.Get("X-LXD-name")); n != "" {
			if err := r.nameFree(n); err != nil {
				return on, err
			}
		}
		if target == "" {
			on = r.emptiest(r.online())
		}
		return on, nil
	}
	b, err := r.body()
	if err != nil {
		return on, err
	}
	if n, _ := b["name"].(string); n != "" {
		if err := r.nameFree(n); err != nil {
			return on, err
		}
	}
	src, _ := b["source"].(object)
	kind, _ := src["type"].(string)
	server, _ := src["server"].(string)
	project := r.project()
	if p, _ := src["project"].(string); p != "" {
		project = p
	}
	if from, _ := src["source"].(string); kind == "copy" && from != "" {
		inst, _, _ := strings.Cut(from, "/") // the name may point at a snapshot
		c := *r
		c.query = url.Values{"project": {project}}
		m, err := c.findInstance(inst)
		if err != nil {
			return on, err
		}
		if target != "" && target != m.Name {
			return on, fail(http.StatusNotImplemented, "%s is on host %s; copy it there and then move the copy", inst, m.Name)
		}
		return m, nil
	}
	if target != "" {
		return on, nil
	}
	among := r.online()
	image, _ := src["fingerprint"].(string)
	path := "/1.0/images/" + url.PathEscape(image)
	if alias, _ := src["alias"].(string); image == "" && alias != "" {
		image, path = alias, "/1.0/images/aliases/"+url.PathEscape(alias)
	}
	if kind == "image" && server == "" && image != "" { // an image that is already on some of the hosts
		var have []Member
		for _, a := range all(r.Context(), among, get(r.Context(), path+"?project="+url.QueryEscape(project))) {
			if a.err == nil {
				have = append(have, a.Member)
			}
		}
		if len(have) > 0 {
			among = have
		}
	}
	return r.emptiest(among), nil
}

func (r *request) emptiest(among []Member) Member {
	best := among[0]
	for _, m := range among {
		if len(m.Instances) < len(best.Instances) {
			best = m
		}
	}
	return best
}
