// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"hostweave/internal/mesh"
)

// Definitions with the same meaning on every host. A change made here reaches all of them.
var shared = map[string]bool{
	"profiles": true, "projects": true, "networks": true, "storage-pools": true, "certificates": true,
	"network-acls": true, "network-zones": true, "network-address-sets": true,
}

// Lists nested in shared definitions whose entries live on one host.
var local = map[string]bool{"volumes": true, "buckets": true, "forwards": true, "load-balancers": true, "leases": true}

// route answers the request or returns an error. Changes it does not know are refused, not sent to a random host.
func (s *Server) route(r *request) error {
	target := r.query.Get("target")
	if k := r.at(0); !r.read() && (k == "" || shared[k] && len(r.path) <= 2 || k == "images" && len(r.path) > 1) {
		// Once started, a change is made on all hosts, also when the browser goes away. Each call has its own time limit.
		r.Request = r.WithContext(context.WithoutCancel(r.Context()))
	}
	switch kind := r.at(0); {
	case kind == "":
		return s.server(r, target)
	case kind == "cluster":
		return s.cluster(r)
	case kind == "events":
		return s.events(r)
	case kind == "operations":
		return s.operations(r)
	case kind == "instances":
		return s.instances(r, target)
	case kind == "images":
		return s.images(r)
	case kind == "warnings" && len(r.path) == 2:
		return s.toOwner(r, "")
	case kind == "warnings", kind == "storage-volumes", kind == "network-allocations":
		if r.read() && target == "" {
			return s.list(r)
		}
		if r.read() {
			m, err := r.member(target)
			if err != nil {
				return err
			}
			s.forward(r, m, false)
			return nil
		}
	case shared[kind] && len(r.path) <= 2:
		return s.shared(r, target)
	case shared[kind] && local[r.at(2)]:
		return s.nested(r, target)
	case kind == "projects" && r.at(2) == "state" && r.read():
		return s.projectState(r)
	case target != "":
		m, err := r.member(target)
		if err != nil {
			return err
		}
		s.forward(r, m, false)
		return nil
	case shared[kind] && r.read(): // this host may lack the definition
		found, _ := r.search(r.itemURL(2))
		s.forward(r, append(found, r.self())[0], false)
		return nil
	case r.read(): // the same on every host, or concerns only this one
		s.forward(r, r.self(), false)
		return nil
	}
	return unsupported()
}

func unsupported() error {
	return fail(http.StatusNotImplemented, "independent hosts do not support this; use the web UI of one host")
}

func (s *Server) toOwner(r *request, target string) error {
	var m Member
	var err error
	if target != "" {
		m, err = r.member(target)
	} else {
		m, err = r.find(r.url())
	}
	if err != nil {
		return err
	}
	s.forward(r, m, true)
	return nil
}

// hostKey reports a server setting that belongs to one host. Incus gives these the scope "local".
func hostKey(k string) bool {
	switch k {
	case "core.debug_address", "core.dns_address", "core.https_address", "core.metrics_address", "core.storage_buckets_address", "core.syslog_socket",
		"cluster.https_address", "storage.backups_volume", "storage.images_volume", "storage.logs_volume":
		return true
	}
	return strings.HasPrefix(k, "core.bgp_") // also core.bgp_asn, because Hostweave gives every host its own number
}

func (s *Server) server(r *request, target string) error {
	if target != "" {
		if !r.read() {
			if m := s.absent(r, r.ref(""), target); m != nil {
				return s.changeAbsent(r, r.ref(""), *m)
			}
		}
		m, err := r.member(target)
		if err != nil {
			return err
		}
		if !r.read() {
			s.forward(r, m, false)
			return nil
		}
		return s.serverInfo(r, m)
	}
	if r.read() {
		return s.serverInfo(r, r.self())
	}
	return s.change(r, nil, func(was, want object) error {
		for k := range changed(was, want) {
			if hostKey(k) {
				return fail(http.StatusBadRequest, "%s is separate on every host", k)
			}
		}
		return nil
	})
}

func (s *Server) serverInfo(r *request, m Member) error {
	a, err := m.call(r.Context(), http.MethodGet, "/1.0", nil, "")
	if err != nil {
		return err
	}
	v, err := decode[object](strings.NewReader(string(a.Metadata)))
	if err != nil {
		return err
	}
	if env, ok := v["environment"].(object); ok {
		env["server_clustered"], env["server_name"] = true, m.Name
	}
	if a.etag != "" {
		r.w.Header().Set("ETag", a.etag)
	}
	reply(r.w, v, nil)
	return nil
}

// list joins the lists of all hosts.
func (s *Server) list(r *request) error {
	out := []any{}
	seen := map[string]bool{}
	res := all(r.Context(), r.online(), get(r.Context(), r.url()))
	if !slices.ContainsFunc(res, func(a result) bool { return !isNotFound(a.err) }) { // no host has the pool or network
		return res[0].err
	}
	for _, a := range res {
		if isNotFound(a.err) { // for example a pool that only some hosts have
			continue
		}
		if a.err != nil {
			if a.ID == r.self().ID {
				return a.err
			}
			continue // the host has just gone away; the host list will show it
		}
		items, err := decode[[]any](strings.NewReader(string(a.Metadata)))
		if err != nil {
			return err
		}
		for _, it := range items {
			if o, ok := it.(object); ok {
				o["location"] = a.Name
			} else if path, ok := it.(string); ok { // without recursion the list has only addresses
				if seen[path] {
					continue
				}
				seen[path] = true
			}
			out = append(out, it)
		}
	}
	reply(r.w, out, nil)
	return nil
}

// nested serves entries that live on one host inside a shared pool or network.
func (s *Server) nested(r *request, target string) error {
	item := nestedItem(r)
	isList := len(r.path) < item
	if isList && r.read() && target == "" {
		return s.list(r)
	}
	m := r.self()
	var err error
	switch {
	case target != "":
		m, err = r.member(target)
	case !isList: // snapshots and backups follow their volume
		m, err = r.find(r.itemURL(item))
	default: // this host may lack the pool or network
		found, _ := r.search(r.itemURL(2))
		m = append(found, m)[0]
	}
	if err != nil {
		return err
	}
	if isList && r.Method == http.MethodPost && r.isJSON() {
		if m, err = r.volumeSource(m, target); err != nil {
			return err
		}
	}
	// The same request renames a volume (target = its host) and moves it (target = another host).
	if target != "" && len(r.path) == item && r.Method == http.MethodPost && r.at(2) == "volumes" {
		if _, err := m.call(r.Context(), http.MethodGet, r.itemURL(item), nil, ""); isNotFound(err) {
			return fail(http.StatusNotImplemented, "volumes cannot be moved between independent hosts; copy the data instead")
		}
	}
	s.forward(r, m, located(len(r.path) == item && r.read()))
	return nil
}

// itemURL is the address of the first n parts of the path.
func (r *request) itemURL(n int) string {
	u := "/1.0"
	for _, p := range r.path[:n] {
		u += "/" + url.PathEscape(p)
	}
	return u + "?project=" + url.QueryEscape(r.project())
}

// nestedItem is the path length of a single entry: volumes also have a type.
func nestedItem(r *request) int {
	if r.at(2) == "volumes" {
		return 5
	}
	return 4
}

// volumeOwner finds the host with the volume to copy when the request does not name it.
func (r *request) volumeOwner(src object) (Member, error) {
	pool, _ := src["pool"].(string)
	name, _ := src["name"].(string)
	name, _, _ = strings.Cut(name, "/") // a snapshot is VOLUME/NAME
	project, _ := src["project"].(string)
	return r.find("/1.0/storage-pools/" + url.PathEscape(cmp.Or(pool, r.at(1))) + "/volumes/custom/" + url.PathEscape(name) +
		"?project=" + url.QueryEscape(cmp.Or(project, r.project())))
}

// volumeSource checks where a copied volume comes from and removes the host name, unknown to a single Incus.
func (r *request) volumeSource(m Member, target string) (Member, error) {
	b, err := r.body()
	if err != nil {
		return m, err
	}
	src, _ := b["source"].(object)
	from, _ := src["location"].(string)
	if kind, _ := src["type"].(string); from == "" && kind == "copy" {
		if m, err = r.volumeOwner(src); err != nil {
			return m, err
		}
		from = m.Name
	}
	if from == "" {
		return m, nil
	}
	if target != "" && from != target {
		return m, fail(http.StatusNotImplemented, "volumes cannot be copied between independent hosts")
	}
	if m, err = r.member(from); err != nil {
		return m, err
	}
	delete(src, "location")
	out, err := json.Marshal(b)
	r.setBody(out)
	return m, err
}

// createAlias names an image on every host that has it, because the list shows one entry for all copies.
func (s *Server) createAlias(r *request) error {
	b, err := r.body()
	if err != nil {
		return err
	}
	target, _ := b["target"].(string)
	name, _ := b["name"].(string)
	project := "?project=" + url.QueryEscape(r.project())
	have, failed := r.search("/1.0/images/" + url.PathEscape(target) + project)
	if target == "" || len(have) == 0 || failed != nil { // a host that cannot say may have a copy without the alias
		return cmp.Or(failed, fail(http.StatusNotFound, "not found"))
	}
	used, failed := r.search("/1.0/images/aliases/" + url.PathEscape(name) + project)
	if name != "" && len(used) > 0 {
		return fail(http.StatusConflict, "%s already exists on %s", name, names(used))
	}
	if failed != nil { // or may use the name for another image
		return failed
	}
	return firstError(all(r.Context(), have, func(m Member) (answer, error) {
		return m.call(r.Context(), http.MethodPost, r.url(), b, "")
	}), r.w)
}

// imageHost picks the host for a new image: the one with the source instance, otherwise this one.
func (r *request) imageHost() (Member, error) {
	if r.Method != http.MethodPost || !r.isJSON() { // otherwise it is the file of an image
		return r.self(), nil
	}
	b, err := r.body()
	if err != nil {
		return Member{}, err
	}

	src, _ := b["source"].(object)
	if kind, _ := src["type"].(string); kind == "instance" || kind == "snapshot" {
		name, _ := src["name"].(string)
		name, _, _ = strings.Cut(name, "/") // a snapshot is INSTANCE/NAME
		return r.findInstance(name)
	}
	return r.self(), nil
}

func (s *Server) images(r *request) error {
	if r.at(1) == "" || r.at(1) == "aliases" && r.at(2) == "" {
		if r.at(1) == "aliases" && r.Method == http.MethodPost {
			return s.createAlias(r)
		}
		if !r.read() {
			m, err := r.imageHost()
			if err != nil {
				return err
			}
			s.forward(r, m, false)
			return nil
		}
		key := "fingerprint"
		if r.at(1) == "aliases" {
			key = "name"
		}
		return s.union(r, r.url(), key)
	}
	item := "/1.0/images/" + url.PathEscape(r.at(1))
	if r.at(1) == "aliases" {
		item += "/" + url.PathEscape(r.at(2))
	}
	have, failed := r.search(item + "?project=" + url.QueryEscape(r.project()))
	if len(have) == 0 {
		return cmp.Or(failed, fail(http.StatusNotFound, "not found"))
	}
	if !r.read() && failed != nil { // that host may have a copy too, which would stay as it was
		return failed
	}
	if r.Method == http.MethodDelete { // the list shows one entry for all copies
		return firstError(all(r.Context(), have, func(m Member) (answer, error) {
			return m.call(r.Context(), http.MethodDelete, r.url(), nil, "")
		}), r.w)
	}
	if len(have) > 1 && len(r.path) == 2 && r.read() {
		return r.imageCopies(have)
	}
	isItem := len(r.path) == 2 || r.at(1) == "aliases" && len(r.path) == 3
	if len(have) > 1 && isItem && !r.read() && r.isJSON() {
		return r.changeCopies(have)
	}
	s.forward(r, have[0], false)
	return nil
}

// imageCopies shows the first copy of an image with the aliases of all of them, like the list.
func (r *request) imageCopies(have []Member) error {
	var first object
	for i, a := range all(r.Context(), have, get(r.Context(), r.url())) {
		if a.err != nil {
			if i == 0 {
				return a.err
			}
			continue
		}
		o, err := decode[object](strings.NewReader(string(a.Metadata)))
		if err != nil {
			return err
		}
		if i > 0 {
			joinAliases(first, o)
			continue
		}
		first = o
		if a.etag != "" {
			r.w.Header().Set("ETag", a.etag)
		}
	}
	reply(r.w, first, nil)
	return nil
}

// changeCopies edits an image or alias on every host that has it. If-Match describes the first copy, the one that was read,
// so it is changed first and the others only when that succeeds.
func (r *request) changeCopies(have []Member) error {
	b, err := r.body()
	if err != nil {
		return err
	}
	if _, err := have[0].call(r.Context(), r.Method, r.url(), b, r.Header.Get("If-Match")); err != nil {
		return err
	}
	res := all(r.Context(), have[1:], func(m Member) (answer, error) {
		return m.call(r.Context(), r.Method, r.url(), b, "")
	})
	return firstError(append([]result{{Member: have[0]}}, res...), r.w)
}

// firstError replies with success or says on which hosts the change failed.
func firstError(res []result, w http.ResponseWriter) error {
	err := failed(res)
	if err == nil {
		reply(w, object{}, nil)
	}
	return err
}

func failed(res []result) error {
	var done []Member
	var errs []string
	code := http.StatusBadRequest
	for _, a := range res {
		if a.err == nil {
			done = append(done, a.Member)
			continue
		}
		if e, ok := a.err.(*apiError); ok {
			code = e.Code
		}
		errs = append(errs, a.Name+": "+a.err.Error())
	}
	if len(errs) == 0 {
		return nil
	}
	text := strings.Join(errs, "; ")
	if len(done) > 0 {
		text += " (done on " + names(done) + ")"
	}
	return fail(code, "%s", text)
}

func (s *Server) projectState(r *request) error {
	var sum object
	for _, a := range all(r.Context(), r.online(), get(r.Context(), r.url())) {
		if isNotFound(a.err) || isOffline(a.err) { // the host list shows the one that has gone away
			continue
		}
		if a.err != nil {
			return failed([]result{a})
		}
		v, err := decode[object](strings.NewReader(string(a.Metadata)))
		if err != nil {
			return err
		}
		if sum == nil {
			sum = v
			continue
		}
		to, _ := sum["resources"].(object)
		from, _ := v["resources"].(object)
		for k, x := range from {
			a, ok1 := to[k].(object)
			b, ok2 := x.(object)
			if !ok1 || !ok2 {
				continue
			}
			for f := range b {
				if !strings.EqualFold(f, "usage") {
					continue
				}
				if k == "networks" { // the same ones on every host
					a[f] = max(number(a[f]), number(b[f]))
				} else {
					a[f] = number(a[f]) + number(b[f])
				}
			}
		}
	}
	if sum == nil {
		return fail(http.StatusNotFound, "not found")
	}
	reply(r.w, sum, nil)
	return nil
}

func number(v any) int64 {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return i
	case int64:
		return n
	}
	return 0
}

// instanceOf describes an instance on a host that does not answer, from what it last reported.
func instanceOf(m Member, i mesh.Instance) object {
	return object{
		"name": i.Name, "project": i.Project, "type": i.Type, "location": m.Name, "status": "Error", "status_code": 112,
		"description": "", "architecture": "x86_64", "created_at": "1970-01-01T00:00:00Z", "last_used_at": "1970-01-01T00:00:00Z",
		"ephemeral": false, "stateful": false, "profiles": []string{}, "config": object{}, "devices": object{},
		"expanded_config": object{}, "expanded_devices": object{}, "state": nil, "snapshots": nil, "backups": nil,
	}
}
