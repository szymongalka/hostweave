// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"hostweave/internal/mesh"
)

// A change of a shared definition does not wait for the hosts that are silent. It is recorded for them in the state
// that all agents keep, and each of them makes it on its own copy after coming back, see CatchUp.

// ref names a shared definition.
type ref struct{ kind, project, name string }

func (r *request) ref(name string) ref {
	switch kind := r.at(0); kind {
	case "", "projects", "storage-pools", "certificates": // these are not in a project
		return ref{kind, "", name}
	default:
		return ref{kind, r.project(), name}
	}
}

func refOf(e mesh.Edit) ref { return ref{e.Kind, e.Project, e.Name} }

func (d ref) url() string {
	if d.kind == "" {
		return "/1.0"
	}
	return d.listURL("/" + url.PathEscape(d.name))
}

func (d ref) listURL(item string) string {
	u := "/1.0/" + d.kind + item
	if d.project != "" {
		u += "?project=" + url.QueryEscape(d.project)
	}
	return u
}

func (d ref) edit(op string, value any) mesh.Edit {
	e := mesh.Edit{Op: op, Kind: d.kind, Project: d.project, Name: d.name}
	if value != nil {
		e.Value, _ = json.Marshal(value)
	}
	return e
}

// elsewhere: the agents already keep ACLs of the default project the same, also after a break.
func (d ref) elsewhere() bool { return d.kind == "network-acls" && d.project == "default" }

// split divides the hosts into those to change now and those that will catch up. A host that has not yet made
// earlier changes of the definition is among the latter, so that it makes all of them in order.
func (s *Server) split(r *request, d ref) (near, away []Member) {
	waits := map[int]bool{}
	if s.Missed != nil {
		for _, e := range s.Missed() {
			if refOf(e) == d {
				waits[e.Host] = true
			}
		}
	}
	for _, m := range r.members {
		if m.Online && !waits[m.ID] {
			near = append(near, m)
		} else {
			away = append(away, m)
		}
	}
	return near, away
}

func isOffline(err error) bool {
	var e *apiError
	return errors.As(err, &e) && e.Code == http.StatusServiceUnavailable
}

// finish answers the request after the change on the hosts that respond, and records it for the others.
// When a host refuses the change, nothing is recorded: the person has to correct it anyway.
func (s *Server) finish(r *request, d ref, res []result, away []Member, edits func(Member) []mesh.Edit) error {
	silent := 0
	res = slices.DeleteFunc(slices.Clone(res), func(a result) bool {
		if isOffline(a.err) { // gone in the middle; making the change again does no harm
			away = append(away, a.Member)
			silent++
			return true
		}
		return false
	})
	if silent > 0 && len(res) == 0 {
		return offline(away[len(away)-1])
	}
	if err := failed(res); err != nil {
		return err
	}
	if !d.elsewhere() {
		var out []mesh.Edit
		for _, m := range away {
			for _, e := range edits(m) {
				e.Host = m.ID
				out = append(out, e)
			}
		}
		if len(out) > 0 {
			if s.Record == nil {
				return offline(away[0])
			}
			if err := s.Record(out); err != nil {
				return err
			}
		}
	}
	reply(r.w, object{}, nil)
	return nil
}

// diff lists the changed fields.
func (d ref) diff(was, want any, path ...string) []mesh.Edit {
	a, ok1 := was.(object)
	b, ok2 := want.(object)
	var out []mesh.Edit
	if !ok1 || !ok2 {
		if !reflect.DeepEqual(was, want) {
			e := d.edit(mesh.EditSet, nil)
			e.Value, _ = json.Marshal(want)
			e.Path = slices.Clone(path)
			out = append(out, e)
		}
		return out
	}
	for _, k := range slices.Sorted(maps.Keys(a)) {
		if _, ok := b[k]; !ok {
			e := d.edit(mesh.EditUnset, nil)
			e.Path = append(slices.Clone(path), k)
			out = append(out, e)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(b)) {
		p := append(slices.Clone(path), k)
		if old, ok := a[k]; ok {
			out = append(out, d.diff(old, b[k], p...)...)
			continue
		}
		e := d.edit(mesh.EditSet, nil)
		e.Value, _ = json.Marshal(b[k])
		e.Path = p
		out = append(out, e)
	}
	return out
}

// CatchUp makes the missed changes, given oldest first, on one host. It returns those made; one that fails
// does not hold up the others.
func CatchUp(ctx context.Context, m Member, edits []mesh.Edit) (made []mesh.Edit, err error) {
	var order []ref
	of := map[ref][]mesh.Edit{}
	for _, e := range edits {
		d := refOf(e)
		if of[d] == nil {
			order = append(order, d)
		}
		of[d] = append(of[d], e)
	}
	var errs []error
	for _, d := range order {
		if e := d.catchUp(ctx, m, of[d]); e != nil {
			what := d.kind + " " + d.name
			if d.kind == "" {
				what = "server settings"
			}
			errs = append(errs, fmt.Errorf("%s: %w", what, e))
			continue
		}
		made = append(made, of[d]...)
	}
	return made, errors.Join(errs...)
}

func (d ref) catchUp(ctx context.Context, m Member, edits []mesh.Edit) error {
	a, err := m.call(ctx, http.MethodGet, d.url(), nil, "")
	var was object
	if err == nil {
		if was, err = decode[object](strings.NewReader(string(a.Metadata))); err != nil {
			return err
		}
	} else if !isNotFound(err) {
		return err
	}
	want, err := d.apply(was, edits)
	switch {
	case err != nil:
		return err
	case want == nil && was == nil:
		return nil
	case want == nil:
		_, err = m.call(ctx, http.MethodDelete, d.url(), nil, "")
	case was == nil:
		want["name"] = d.name
		_, err = m.call(ctx, http.MethodPost, d.listURL(""), want, "")
	case !reflect.DeepEqual(was, want):
		_, err = m.call(ctx, http.MethodPut, d.url(), want, a.etag)
	}
	return err
}

// apply returns the definition after the changes; nil = there is none.
func (d ref) apply(was object, edits []mesh.Edit) (object, error) {
	o := was
	for _, e := range edits {
		var v any
		if e.Value != nil {
			var err error
			if v, err = decode[any](strings.NewReader(string(e.Value))); err != nil {
				return nil, err
			}
		}
		switch e.Op {
		case mesh.EditDelete:
			o = nil
		case mesh.EditAdd, mesh.EditCreate:
			body, ok := v.(object)
			switch {
			case !ok:
				return nil, fail(http.StatusBadRequest, "invalid change")
			case o == nil:
				o = body
			case e.Op == mesh.EditCreate: // the host already has its own: it takes over the common settings
				for _, k := range readOnly {
					delete(body, k)
				}
				if e.Replace && hostConfig[d.kind] == nil && d.kind != "projects" { // Incus adds settings of its own to the others
					o = maps.Clone(o)
					o["config"], o["devices"] = object{}, object{}
					maps.Copy(o, body)
					break
				}
				if c, ok := body["config"].(object); ok {
					for _, k := range hostConfig[d.kind] {
						delete(c, k)
					}
				}
				o = merge(o, body)
			}
		default:
			if o != nil && len(e.Path) > 0 {
				o = setField(o, e.Path, v, e.Op == mesh.EditUnset)
			}
		}
	}
	return o, nil
}

// setField returns a copy with one field changed. It does not create a device from a change of its single setting.
func setField(o object, path []string, v any, unset bool) object {
	out := maps.Clone(o)
	k := path[0]
	switch {
	case len(path) > 1:
		in, ok := out[k].(object)
		if !ok && len(path) > 2 {
			return o
		}
		if in == nil {
			in = object{}
		}
		if _, ok := in[path[1]]; !ok && len(path) > 2 {
			return o
		}
		out[k] = setField(in, path[1:], v, unset)
	case unset:
		delete(out, k)
	default:
		out[k] = v
	}
	return out
}
