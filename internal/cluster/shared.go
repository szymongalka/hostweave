// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"time"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
)

// Settings of pools and networks that belong to one host. A cluster shows them only when asked about that host.
var hostConfig = map[string][]string{
	"storage-pools": {"source", "size", "zfs.pool_name", "lvm.vg_name", "lvm.thinpool_name", "volatile.initial_source"},
	"networks":      {"parent", "bridge.external_interfaces"},
}

// Fields that Incus fills in itself.
var readOnly = []string{"used_by", "locations", "location", "status", "managed", "type", "driver", "name", "etag", "access_entitlements", "fingerprint"}

// Saving one of these also creates it on hosts that lack it, for example on one that has joined later.
var everywhere = map[string]bool{"profiles": true, "projects": true, "network-acls": true}

func (s *Server) shared(r *request, target string) error {
	kind := r.at(0)
	switch {
	case target != "" && r.read() && hostConfig[kind] != nil && r.silent(target):
		// The web UI asks every host before it opens the editor and gives up when one fails. The common part is known.
		if len(r.path) == 1 {
			return s.union(r, r.url(), "name")
		}
		return s.sharedItem(r)
	case target != "":
		if !r.read() {
			if m := s.absent(r, r.ref(r.at(1)), target); m != nil {
				if len(r.path) == 1 {
					return s.announce(r, *m)
				}
				return s.changeAbsent(r, r.ref(r.at(1)), *m)
			}
		}
		m, err := r.member(target)
		if err != nil {
			return err
		}
		if len(r.path) == 1 && r.Method == http.MethodPost {
			return s.announce(r, m)
		}
		if r.Method == http.MethodPut || r.Method == http.MethodPatch {
			return s.change(r, &m, nil)
		}
		s.forward(r, m, false)
		return nil
	case r.read() && len(r.path) == 1:
		key := "name"
		if kind == "certificates" {
			key = "fingerprint"
		}
		return s.union(r, r.url(), key)
	case r.read():
		return s.sharedItem(r)
	case r.Method == http.MethodPut || r.Method == http.MethodPatch:
		return s.change(r, nil, nil)
	}
	if len(r.path) == 1 {
		return s.create(r)
	}
	// Removing and renaming, on the hosts that have it.
	d := r.ref(r.at(1))
	near, away := s.split(r, d)
	var body any
	if r.Method == http.MethodPost {
		if len(away) > 0 && !d.elsewhere() {
			return fail(http.StatusServiceUnavailable, "host %s is not responding; names can be changed only when all hosts are available", away[0].Name)
		}
		b, err := r.body()
		if err != nil {
			return err
		}
		body = b
	}
	if err := allPresent(d, away); err != nil {
		return err
	}
	have, _, silent, err := r.having(near)
	if err != nil {
		return err
	}
	if r.Method == http.MethodPost && len(silent) > 0 && !d.elsewhere() {
		return offline(silent[0])
	}
	if r.Method == http.MethodDelete && d.kind == "certificates" {
		for _, a := range have {
			c, _ := decode[struct{ Name string }](strings.NewReader(string(a.Metadata)))
			if name, ok := strings.CutPrefix(c.Name, incus.CertName); ok { // the agents would add it again
				return fail(http.StatusBadRequest, "Hostweave manages this certificate; remove it with: hostweave cert remove %s", name)
			}
		}
	}
	// Incus refuses to remove what is in use. The hosts that use it most are asked first, so that a refusal leaves it on all.
	slices.SortStableFunc(have, func(a, b result) int { return b.uses(d.kind) - a.uses(d.kind) })
	var res []result
	for _, a := range have {
		res = append(res, all(r.Context(), []Member{a.Member}, func(m Member) (answer, error) {
			return m.call(r.Context(), r.Method, r.url(), body, "")
		})...)
		if err := res[len(res)-1].err; err != nil && !isOffline(err) {
			break
		}
	}
	if b, ok := body.(object); ok {
		if slices.ContainsFunc(res, func(a result) bool { return a.err != nil && !(isOffline(a.err) && d.elsewhere()) }) {
			to, _ := b["name"].(string)
			return failed(r.renameBack(d, to, res))
		}
	}
	if r.Method == http.MethodDelete && slices.ContainsFunc(res, func(a result) bool { return a.err != nil && !isOffline(a.err) }) {
		return failed(r.createBack(d, res, have))
	}
	return s.finish(r, d, res, append(away, silent...), func(Member) []mesh.Edit {
		return []mesh.Edit{d.edit(mesh.EditDelete, nil)}
	})
}

// createBack restores the definition where it was removed, when another host has refused to remove it. Hosts taken back
// do not count as done. A pool is not restored, because its files are gone, nor a certificate, because access was to be taken away.
func (r *request) createBack(d ref, res, before []result) []result {
	if d.kind == "storage-pools" || d.kind == "certificates" {
		return res
	}
	done := slices.DeleteFunc(slices.Clone(res), func(a result) bool { return a.err != nil })
	back := all(r.Context(), members(done), func(m Member) (answer, error) {
		i := slices.IndexFunc(before, func(a result) bool { return a.ID == m.ID })
		o, err := decode[object](strings.NewReader(string(before[i].Metadata)))
		if err != nil {
			return answer{}, err
		}
		for _, k := range readOnly {
			if k != "name" && k != "type" {
				delete(o, k)
			}
		}
		return m.call(r.Context(), http.MethodPost, d.listURL(""), o, "")
	})
	return slices.DeleteFunc(res, func(a result) bool {
		return a.err == nil && slices.ContainsFunc(back, func(b result) bool { return b.ID == a.ID && b.err == nil })
	})
}

// renameBack restores the name where it was changed, when another host has refused the new one. Hosts taken back do not count as done.
func (r *request) renameBack(d ref, name string, res []result) []result {
	done := slices.DeleteFunc(slices.Clone(res), func(a result) bool { return a.err != nil })
	from := ref{d.kind, d.project, name}
	back := all(r.Context(), members(done), func(m Member) (answer, error) {
		return m.call(r.Context(), http.MethodPost, from.url(), object{"name": d.name}, "")
	})
	return slices.DeleteFunc(res, func(a result) bool {
		return a.err == nil && slices.ContainsFunc(back, func(b result) bool { return b.ID == a.ID && b.err == nil })
	})
}

// uses counts the objects that use the definition. Images do not stop the removal of a pool.
func (a answer) uses(kind string) int {
	v, _ := decode[struct {
		UsedBy []string `json:"used_by"`
	}](strings.NewReader(string(a.Metadata)))
	return len(slices.DeleteFunc(v.UsedBy, func(u string) bool { return kind == "storage-pools" && strings.HasPrefix(u, "/1.0/images/") }))
}

// allPresent: access to Incus is not left for later; certificates that Hostweave keeps have their own way.
func allPresent(d ref, away []Member) error {
	if d.kind == "certificates" && len(away) > 0 {
		return fail(http.StatusServiceUnavailable, "host %s is not responding; change certificates with hostweave cert, which also reaches it later", away[0].Name)
	}
	return nil
}

// absent returns the host when it cannot take a change of the definition now.
func (s *Server) absent(r *request, d ref, host string) *Member {
	_, away := s.split(r, d)
	if i := slices.IndexFunc(away, func(m Member) bool { return m.Name == host }); i >= 0 {
		return &away[i]
	}
	return nil
}

// changeAbsent keeps the settings meant for one host until it comes back. The web UI sends them for every host with
// each change, together with the common ones, which follow in a request without a target.
func (s *Server) changeAbsent(r *request, d ref, m Member) error {
	// A full replacement of the settings of Incus is not kept, because nobody knows what it would remove there.
	if r.Method != http.MethodPut && r.Method != http.MethodPatch || d.kind == "certificates" || d.kind == "" && r.Method == http.MethodPut {
		return offline(m)
	}
	b, err := r.body()
	if err != nil {
		return err
	}
	c, _ := b["config"].(object)
	var edits []mesh.Edit
	for _, k := range slices.Sorted(maps.Keys(c)) {
		if d.kind == "" && r.Method == http.MethodPatch || slices.Contains(hostConfig[d.kind], k) {
			e := d.edit(mesh.EditSet, c[k])
			e.Path = []string{"config", k}
			edits = append(edits, e)
		}
	}
	return s.finish(r, d, nil, []Member{m}, func(Member) []mesh.Edit { return edits })
}

func members(res []result) []Member {
	var out []Member
	for _, a := range res {
		out = append(out, a.Member)
	}
	return out
}

// having returns the answers of the hosts that have the definition, and the hosts that do not or have just gone.
func (r *request) having(on []Member) (have []result, lack, silent []Member, err error) {
	path := r.itemURL(len(r.path))
	if len(r.path) == 0 {
		path = "/1.0"
	}
	for _, a := range all(r.Context(), on, get(r.Context(), path)) {
		switch {
		case a.err == nil:
			have = append(have, a)
		case isNotFound(a.err):
			lack = append(lack, a.Member)
		case isOffline(a.err):
			silent = append(silent, a.Member)
		default:
			return nil, nil, nil, a.err
		}
	}
	if len(have) == 0 {
		return nil, nil, silent, fail(http.StatusNotFound, "not found")
	}
	return have, lack, silent, nil
}

func (r *request) silent(host string) bool {
	return slices.ContainsFunc(r.members, func(m Member) bool { return m.Name == host && !m.Online })
}

// union joins lists of definitions; the same name on several hosts is one entry.
func (s *Server) union(r *request, path, key string) error {
	out := []any{}
	at := map[string]object{}
	seen := map[string]bool{}
	res := all(r.Context(), r.online(), get(r.Context(), path))
	nowhere := !slices.ContainsFunc(res, func(a result) bool { return !isNotFound(a.err) })
	for _, a := range res {
		if isNotFound(a.err) && !nowhere { // this host does not have the project
			continue
		}
		if a.err != nil {
			if a.ID == r.self().ID {
				return a.err
			}
			continue
		}
		items, err := decode[[]any](strings.NewReader(string(a.Metadata)))
		if err != nil {
			return err
		}
		for _, it := range items {
			o, ok := it.(object)
			if !ok { // an address, in a list without recursion
				if p, _ := it.(string); !seen[p] {
					seen[p] = true
					out = append(out, it)
				}
				continue
			}
			if o["managed"] == false && (a.ID != r.self().ID || r.query.Get("target") != "") { // an interface of another host
				continue
			}
			id, _ := o[key].(string)
			if p, _ := o["project"].(string); p != "" {
				id = p + "/" + id
			}
			if first := at[id]; first != nil {
				join(first, o, a.Name)
				continue
			}
			at[id] = o
			present(r.at(0), o, a.Name)
			out = append(out, o)
		}
	}
	reply(r.w, out, nil)
	return nil
}

// present gives a definition the form it has in a cluster.
func present(kind string, o object, host string) {
	if hostConfig[kind] == nil || o["managed"] == false {
		return
	}
	o["locations"] = []any{host}
	if c, ok := o["config"].(object); ok {
		for _, k := range hostConfig[kind] {
			delete(c, k)
		}
	}
}

func join(first, o object, host string) {
	if l, ok := first["locations"].([]any); ok && hostConfigured(first) {
		first["locations"] = append(l, host)
	}
	have, _ := first["used_by"].([]any)
	more, _ := o["used_by"].([]any)
	for _, u := range more {
		if !slices.Contains(have, u) {
			have = append(have, u)
		}
	}
	if len(have) > 0 {
		first["used_by"] = have
	}
	joinAliases(first, o)
}

// joinAliases adds the names that an image has only on another host.
func joinAliases(first, o object) {
	have, _ := first["aliases"].([]any)
	more, _ := o["aliases"].([]any)
	name := func(a any) any { v, _ := a.(object); return v["name"] }
	for _, a := range more {
		if !slices.ContainsFunc(have, func(b any) bool { return name(a) == name(b) }) {
			have = append(have, a)
		}
	}
	if len(have) > 0 {
		first["aliases"] = have
	}
}

// hostConfigured: only pools and networks have the locations set by present; images fill them in themselves.
func hostConfigured(o object) bool { return o["fingerprint"] == nil }

func (s *Server) sharedItem(r *request) error {
	near, away := s.split(r, r.ref(r.at(1)))
	for _, m := range away { // one that has not caught up yet comes last, because the first copy is shown
		if m.Online {
			near = append(near, m)
		}
	}
	have, _, _, err := r.having(near)
	if err != nil {
		return err
	}
	var first object
	for i, a := range have {
		o, e := decode[object](strings.NewReader(string(a.Metadata)))
		if e != nil {
			return e
		}
		if i == 0 {
			first = o
			present(r.at(0), first, a.Name)
			continue
		}
		join(first, o, a.Name)
	}
	if have[0].etag != "" {
		r.w.Header().Set("ETag", have[0].etag)
	}
	reply(r.w, first, nil)
	return nil
}

// change saves an edited definition on all hosts or only on the given one. The editor shows the copy of one host, so only what
// the person really changed reaches the others; settings that differ between hosts stay as they are.
func (s *Server) change(r *request, only *Member, check func(was, want object) error) error {
	d := r.ref(r.at(1))
	on, away := s.split(r, d)
	if only != nil {
		away = nil
	}
	if err := allPresent(d, away); err != nil {
		return err
	}
	body, err := r.body()
	if err != nil {
		return err
	}
	have, lack, silent, err := r.having(on)
	if err != nil {
		return err
	}
	away = append(away, silent...)
	kind := r.at(0)
	shown := have[0]
	if match := r.Header.Get("If-Match"); match != "" && match != "invalid-etag" && bareTag(match) != bareTag(shown.etag) {
		// A request for one host may have read the copy of that host.
		i := slices.IndexFunc(have, func(a result) bool { return only != nil && a.ID == only.ID && bareTag(match) == bareTag(a.etag) })
		if i < 0 {
			return fail(http.StatusPreconditionFailed, "somebody else has changed this in the meantime; reload the page")
		}
		shown = have[i]
	}
	was, err := decode[object](strings.NewReader(string(shown.Metadata)))
	if err != nil {
		return err
	}
	present(kind, was, shown.Name)
	want := body
	if r.Method == http.MethodPatch {
		want = merge(was, body)
	} else { // what the request leaves out stays
		want = maps.Clone(was)
		maps.Copy(want, body)
	}
	for _, k := range readOnly {
		delete(was, k)
		delete(want, k)
	}
	if c, ok := want["config"].(object); ok && only == nil {
		for _, k := range hostConfig[kind] {
			delete(c, k)
		}
	}
	if check != nil {
		if err := check(was, want); err != nil {
			return err
		}
	}
	if only != nil { // the web UI has shown the first copy, so the comparison above comes before this
		have = slices.DeleteFunc(have, func(a result) bool { return a.ID != only.ID })
		away = nil
		if len(have) == 0 {
			return fail(http.StatusNotFound, "not found")
		}
	}
	copies := map[int]object{}
	tags := map[int]string{}
	for _, a := range have {
		cur, err := decode[object](strings.NewReader(string(a.Metadata)))
		if err != nil {
			return err
		}
		next, _ := rebase(was, want, cur).(object)
		if reflect.DeepEqual(cur, next) {
			continue
		}
		copies[a.ID], tags[a.ID] = next, a.etag
	}
	var to []Member
	for _, a := range have {
		if copies[a.ID] != nil {
			to = append(to, a.Member)
		}
	}
	path := r.url()
	res := all(r.Context(), to, func(m Member) (answer, error) {
		return m.call(r.Context(), http.MethodPut, path, copies[m.ID], tags[m.ID])
	})
	fresh := maps.Clone(want)
	fresh["name"] = d.name
	if everywhere[kind] && only == nil {
		res = append(res, all(r.Context(), lack, func(m Member) (answer, error) {
			return m.call(r.Context(), http.MethodPost, d.listURL(""), fresh, "")
		})...)
	}
	if slices.ContainsFunc(res, func(a result) bool { return a.err != nil && !isOffline(a.err) }) {
		res = r.takeBack(d, res, have)
	}
	return s.finish(r, d, res, away, func(Member) []mesh.Edit {
		edits := d.diff(was, want)
		if everywhere[kind] && len(edits) > 0 {
			edits = append([]mesh.Edit{d.edit(mesh.EditAdd, fresh)}, edits...)
		}
		return edits
	})
}

// takeBack restores the definition where the change was made, when another host has refused it. Otherwise saving again
// would find nothing to change here and leave the others different. Hosts taken back do not count as done.
func (r *request) takeBack(d ref, res, before []result) []result {
	done := slices.DeleteFunc(slices.Clone(res), func(a result) bool { return a.err != nil })
	back := all(r.Context(), members(done), func(m Member) (answer, error) {
		if i := slices.IndexFunc(before, func(a result) bool { return a.ID == m.ID }); i >= 0 {
			return m.call(r.Context(), http.MethodPut, d.url(), before[i].Metadata, "")
		}
		return m.call(r.Context(), http.MethodDelete, d.url(), nil, "")
	})
	return slices.DeleteFunc(res, func(a result) bool {
		return a.err == nil && slices.ContainsFunc(back, func(b result) bool { return b.ID == a.ID && b.err == nil })
	})
}

func bareTag(t string) string { return strings.Trim(strings.TrimPrefix(t, "W/"), `"`) }

// merge applies a PATCH the way Incus does: maps are joined, everything else is replaced.
func merge(was, patch object) object {
	out := maps.Clone(was)
	for k, v := range patch {
		a, ok1 := out[k].(object)
		b, ok2 := v.(object)
		if ok1 && ok2 {
			c := maps.Clone(a)
			maps.Copy(c, b)
			v = c
		}
		out[k] = v
	}
	return out
}

// rebase repeats on cur the change from was to want.
func rebase(was, want, cur any) any {
	w, ok1 := was.(object)
	n, ok2 := want.(object)
	if !ok1 || !ok2 {
		if reflect.DeepEqual(was, want) {
			return cur
		}
		return want
	}
	c, _ := cur.(object)
	out := object{}
	maps.Copy(out, c)
	for k := range w {
		if _, ok := n[k]; !ok {
			delete(out, k)
		}
	}
	for k, v := range n {
		if old, ok := w[k]; !ok {
			out[k] = v
		} else if !reflect.DeepEqual(old, v) {
			out[k] = rebase(old, v, out[k])
		}
	}
	return out
}

// changed returns the config keys that differ.
func changed(was, want object) map[string]bool {
	a, _ := was["config"].(object)
	b, _ := want["config"].(object)
	out := map[string]bool{}
	for k := range a {
		if !reflect.DeepEqual(a[k], b[k]) {
			out[k] = true
		}
	}
	for k := range b {
		if !reflect.DeepEqual(a[k], b[k]) {
			out[k] = true
		}
	}
	return out
}

// announced keeps the parts of one definition by host. An abandoned one must not turn up in another definition later.
type announced struct {
	at    time.Time
	parts object
}

const announceKept = 5 * time.Minute

// announce stores the part of a new pool or network meant for one host. As in a cluster, it is created by
// the request without a target that follows.
func (s *Server) announce(r *request, m Member) error {
	b, err := r.body()
	if err != nil {
		return err
	}
	name, _ := b["name"].(string)
	id := r.at(0) + "/" + r.project() + "/" + name
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.pending, func(_ string, a announced) bool { return time.Since(a.at) > announceKept })
	if s.pending == nil || len(s.pending) > 100 {
		s.pending = map[string]announced{}
	}
	a := s.pending[id]
	if a.parts == nil {
		a.parts = object{}
	}
	a.at, a.parts[m.Name] = time.Now(), b
	s.pending[id] = a
	reply(r.w, object{}, nil)
	return nil
}

// create makes a definition on every host, or on none when one of them refuses.
func (s *Server) create(r *request) error {
	b, err := r.body()
	if err != nil {
		return err
	}
	kind := r.at(0)
	name, _ := b["name"].(string)
	id := kind + "/" + r.project() + "/" + name
	s.mu.Lock()
	var parts object
	if a := s.pending[id]; time.Since(a.at) < announceKept {
		parts = a.parts
	}
	delete(s.pending, id)
	s.mu.Unlock()
	d := r.ref(name)
	near, away := s.split(r, d)
	if err := allPresent(d, away); err != nil {
		return err
	}
	if kind != "certificates" {
		c := *r
		c.path = []string{kind, name}
		have, _, _, err := c.having(near)
		if err == nil {
			return fail(http.StatusConflict, "%s already exists on %s", name, names(members(have)))
		} else if !isNotFound(err) {
			return err
		}
	}
	bodyFor := func(m Member) object {
		if p, ok := parts[m.Name].(object); ok {
			return merge(b, p)
		}
		return b
	}
	res := all(r.Context(), near, func(m Member) (answer, error) {
		return m.call(r.Context(), http.MethodPost, r.url(), bodyFor(m), "")
	})
	var done []Member
	for _, a := range res {
		if a.err == nil {
			done = append(done, a.Member)
		}
	}
	if slices.ContainsFunc(res, func(a result) bool { return a.err != nil && !isOffline(a.err) }) && kind != "certificates" {
		back := all(r.Context(), done, func(m Member) (answer, error) {
			return m.call(r.Context(), http.MethodDelete, "/1.0/"+kind+"/"+url.PathEscape(name)+"?project="+url.QueryEscape(r.project()), nil, "")
		})
		res = slices.DeleteFunc(res, func(a result) bool { // those taken back do not count as done
			return a.err == nil && slices.ContainsFunc(back, func(b result) bool { return b.ID == a.ID && b.err == nil })
		})
	}
	return s.finish(r, d, res, away, func(m Member) []mesh.Edit {
		return []mesh.Edit{d.edit(mesh.EditCreate, bodyFor(m))}
	})
}
