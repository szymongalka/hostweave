// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hostweave/internal/mesh"
)

// fakeIncus is a single, not clustered Incus kept in memory. Like the real one it refuses requests with a target.
type fakeIncus struct {
	*httptest.Server
	name    string
	mu      sync.Mutex
	objects map[string]object // key: path without /1.0, then the project for lists that have one
	ops     map[string]object
	subs    map[chan []byte]bool
	broken  string // path whose changes fail
	failing string // path that cannot be read
	down    bool   // does not answer
	log     []string
}

var inProject = map[string]bool{"instances": true, "profiles": true, "images": true, "networks": true, "network-acls": true}

func newFake(t testing.TB, name string) *fakeIncus {
	f := &fakeIncus{name: name, objects: map[string]object{}, ops: map[string]object{}, subs: map[chan []byte]bool{}}
	f.objects["config"] = object{"config": object{"core.https_address": name + ":8443", "user.ui.title": ""}}
	f.put("projects/default", object{"description": "Default project", "config": object{"features.images": "true", "features.profiles": "true"}, "used_by": []any{}})
	f.put("profiles/default", object{"description": "Default profile", "config": object{}, "devices": object{
		"eth0": object{"type": "nic", "network": "net0", "name": "eth0"}, "root": object{"type": "disk", "path": "/", "pool": "default"}}, "used_by": []any{}})
	f.put("networks/net0", object{"description": "", "type": "bridge", "managed": true, "status": "Created", "used_by": []any{},
		"config": object{"ipv4.address": "100.72.0.1/9", "bgp.peers.bird.address": name}})
	f.put("networks/eth0", object{"description": "", "type": "physical", "managed": false, "status": "", "used_by": []any{}, "config": object{}})
	f.put("storage-pools/default", object{"description": "", "driver": "zfs", "status": "Created", "used_by": []any{}, "config": object{"source": "/dev/" + name, "zfs.pool_name": name}})
	f.Server = httptest.NewServer(f)
	if t != nil {
		t.Cleanup(f.Close)
	}
	return f
}

func (f *fakeIncus) put(path string, o object) {
	o["name"] = path[strings.LastIndex(path, "/")+1:]
	if inProject[strings.SplitN(path, "/", 2)[0]] && o["project"] == nil {
		o["project"] = "default"
	}
	f.objects[path] = o
}

func (f *fakeIncus) instance(name, kind, status string) {
	o := instanceOf(Member{Name: "none"}, mesh.Instance{Name: name, Project: "default", Type: kind, Status: status})
	o["status"], o["location"], o["profiles"] = status, "none", []string{"default"}
	o["expanded_devices"] = f.objects["profiles/default"]["devices"]
	o["config"] = object{"image.os": "Debian", "image.release": "trixie"}
	o["description"], o["created_at"] = "on "+f.name, time.Now().Add(-48*time.Hour)
	o["state"] = object{"status": status, "cpu": object{"usage": 1e9}, "memory": object{"usage": 1 << 28, "total": 1 << 30}, "disk": object{"root": object{"usage": 1 << 30, "total": 0}}, "network": object{}, "pid": 1, "processes": 9}
	f.put("instances/"+name, o)
}

func (f *fakeIncus) list() []mesh.Instance {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []mesh.Instance
	for k, o := range f.objects {
		if strings.HasPrefix(k, "instances/") {
			out = append(out, mesh.Instance{Name: o["name"].(string), Project: "default", Type: o["type"].(string), Status: o["status"].(string)})
		}
	}
	return out
}

func (f *fakeIncus) RoundTrip(r *http.Request) (*http.Response, error) {
	if f.down {
		return nil, io.ErrUnexpectedEOF
	}
	r = r.Clone(r.Context())
	r.URL.Host = strings.TrimPrefix(f.URL, "http://")
	r.URL.Scheme = "http"
	return http.DefaultTransport.RoundTrip(r)
}

func (f *fakeIncus) sent(prefix string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(f.log), func(s string) bool { return !strings.HasPrefix(s, prefix) })
}

func (f *fakeIncus) emit(kind string, md object) {
	b, _ := json.Marshal(object{"type": kind, "timestamp": time.Now(), "project": "default", "metadata": md})
	for c := range f.subs {
		select {
		case c <- b:
		default:
		}
	}
}

// async runs the change as an operation.
func (f *fakeIncus) async(w http.ResponseWriter, text, resource string, change func()) {
	id := newID()
	op := object{"id": id, "class": "task", "description": text, "status": "Running", "status_code": 103, "created_at": time.Now(), "updated_at": time.Now(),
		"resources": object{"instances": []string{resource}}, "metadata": nil, "may_cancel": false, "err": "", "location": "none"}
	f.ops[id] = op
	f.emit("operation", op)
	first := maps.Clone(op)
	time.AfterFunc(300*time.Millisecond, func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		change()
		op = maps.Clone(op)
		op["status"], op["status_code"] = "Success", 200
		f.ops[id] = op
		f.emit("operation", op)
		f.emit("lifecycle", object{"action": "instance-updated", "source": resource})
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(object{"type": "async", "operation": "/1.0/operations/" + id, "metadata": first})
}

func (f *fakeIncus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/1.0"), "/")
	parts := strings.Split(path, "/")
	q := r.URL.Query()
	if path == "events" || strings.HasSuffix(path, "/websocket") {
		f.stream(w, r, path == "events")
		return
	}
	var body object
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, r.Method+" "+path)
	switch {
	case !strings.HasPrefix(r.URL.Path, "/1.0"):
		http.NotFound(w, r)
		return
	case q.Has("target"):
		reply(w, nil, fail(http.StatusBadRequest, "This server is not clustered"))
		return
	case r.Header.Get("Cookie") != "":
		reply(w, nil, fail(http.StatusBadRequest, "the panel cookie got out"))
		return
	case f.broken != "" && r.Method != http.MethodGet && strings.HasPrefix(path, f.broken):
		reply(w, nil, fail(http.StatusBadRequest, "disk full"))
		return
	case f.failing != "" && r.Method == http.MethodGet && strings.HasPrefix(path, f.failing):
		reply(w, nil, fail(http.StatusInternalServerError, "database is locked"))
		return
	}
	if path == "" {
		if r.Method == http.MethodGet {
			w.Header().Set("ETag", f.tag("config"))
			reply(w, object{"api_extensions": []string{"instances_rebuild", "storage_volumes_all", "network_forward", "resources"}, "api_status": "stable", "api_version": "1.0", "auth": "trusted", "auth_methods": []string{"tls"},
				"auth_user_method": "unix", "auth_user_name": "root", "config": f.objects["config"]["config"], "environment": object{"server_clustered": false, "server_name": "machine", "server_version": "7.2", "architectures": []string{"x86_64"},
					"storage_supported_drivers": []object{{"name": "zfs", "version": "2", "remote": false}, {"name": "dir", "version": "1", "remote": false}}, "kernel": "Linux", "driver": "lxc | qemu", "driver_version": "6 | 10"}}, nil)
			return
		}
		f.objects["config"] = object{"config": body["config"]}
		reply(w, object{}, nil)
		return
	}
	item := strings.Join(parts[:min(2, len(parts))], "/")
	switch parts[0] {
	case "operations":
		if len(parts) == 1 {
			out := map[string][]any{}
			for _, op := range f.ops {
				s := strings.ToLower(op["status"].(string))
				out[s] = append(out[s], op)
			}
			reply(w, out, nil)
			return
		}
		op := f.ops[parts[1]]
		if op == nil {
			reply(w, nil, fail(http.StatusNotFound, "Operation not found"))
			return
		}
		if len(parts) == 3 {
			for op["status"] == "Running" {
				f.mu.Unlock()
				time.Sleep(20 * time.Millisecond)
				f.mu.Lock()
				op = f.ops[parts[1]]
			}
		}
		reply(w, op, nil)
		return
	case "resources":
		reply(w, object{"cpu": object{"total": 8, "architecture": "x86_64", "sockets": []any{}}, "memory": object{"used": 4 << 30, "total": 16 << 30},
			"load": object{"average1min": 0.5, "average5min": 0.4, "average10min": 0.3, "processes": 200}, "gpu": object{"cards": []any{}}, "network": object{"cards": []any{}}, "storage": object{"disks": []any{}}, "usb": object{"devices": []any{}}, "pci": object{"devices": []any{}}, "system": object{}}, nil)
		return
	case "warnings", "storage-volumes", "network-allocations":
		reply(w, []any{}, nil)
		return
	case "metadata":
		reply(w, object{"configs": object{}}, nil)
		return
	}
	if path == "images/aliases" && r.Method == http.MethodPost {
		if target, _ := body["target"].(string); f.objects["images/"+target] == nil {
			reply(w, nil, fail(http.StatusNotFound, "Image not found"))
			return
		}
		reply(w, object{}, nil)
		return
	}
	if len(parts) == 1 {
		if r.Method == http.MethodPost {
			name, _ := body["name"].(string)
			if f.objects[path+"/"+name] != nil {
				reply(w, nil, fail(http.StatusConflict, "already exists"))
				return
			}
			if parts[0] == "instances" {
				f.async(w, "Creating instance", "/1.0/instances/"+name, func() { f.instance(name, "container", "Stopped") })
				return
			}
			body["used_by"] = []any{}
			if parts[0] == "networks" {
				body["managed"], body["status"] = true, "Created"
			}
			f.put(path+"/"+name, body)
			reply(w, object{}, nil)
			return
		}
		if p := q.Get("project"); p != "" && inProject[parts[0]] && parts[0] != "instances" && f.objects["projects/"+p] == nil {
			reply(w, nil, fail(http.StatusNotFound, "Failed loading project %q: Project not found", p))
			return
		}
		out := []any{}
		for _, k := range slices.Sorted(maps.Keys(f.objects)) {
			if !strings.HasPrefix(k, path+"/") || strings.Count(k, "/") != 1 {
				continue
			}
			if q.Get("recursion") == "" || q.Get("recursion") == "0" {
				out = append(out, "/1.0/"+k)
			} else {
				out = append(out, f.objects[k])
			}
		}
		reply(w, out, nil)
		return
	}
	o := f.objects[item]
	if o == nil || q.Get("project") != "" && o["project"] != nil && o["project"] != q.Get("project") {
		reply(w, nil, fail(http.StatusNotFound, "%s not found", parts[0]))
		return
	}
	if len(parts) > 2 {
		f.sub(w, r, parts, item, o, body)
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && m != f.tag(item) && m != strings.Trim(f.tag(item), `"`) {
		reply(w, nil, fail(http.StatusPreconditionFailed, "Precondition failed"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("ETag", f.tag(item))
		reply(w, o, nil)
	case http.MethodDelete:
		if parts[0] == "instances" {
			f.async(w, "Deleting instance", "/1.0/"+item, func() { delete(f.objects, item) })
			return
		}
		if used, _ := o["used_by"].([]any); len(used) > 0 {
			reply(w, nil, fail(http.StatusBadRequest, "in use"))
			return
		}
		delete(f.objects, item)
		reply(w, object{}, nil)
	case http.MethodPut:
		for _, k := range []string{"config", "description", "devices", "public"} {
			if v, ok := body[k]; ok {
				o[k] = v
			}
		}
		reply(w, object{}, nil)
	case http.MethodPost:
		delete(f.objects, item)
		f.put(parts[0]+"/"+body["name"].(string), o)
		reply(w, object{}, nil)
	}
}

func (f *fakeIncus) tag(key string) string {
	b, _ := json.Marshal(f.objects[key]["config"])
	return fmt.Sprintf(`"%x-%v"`, b, len(f.objects[key]))
}

func (f *fakeIncus) sub(w http.ResponseWriter, r *http.Request, parts []string, item string, o, body object) {
	switch parts[2] {
	case "state":
		if parts[0] == "projects" {
			n, nets := 0, 0
			for k, o := range f.objects {
				if strings.HasPrefix(k, "instances/") {
					n++
				} else if strings.HasPrefix(k, "networks/") && o["managed"] == true {
					nets++
				}
			}
			reply(w, object{"resources": object{"instances": object{"limit": -1, "usage": n}, "networks": object{"limit": -1, "usage": nets}}}, nil)
			return
		}
		if r.Method == http.MethodGet {
			reply(w, object{"addresses": []any{}, "counters": object{}, "hwaddr": "", "mtu": 1280, "state": "up", "type": "broadcast"}, nil)
			return
		}
		status := map[string]string{"start": "Running", "restart": "Running", "stop": "Stopped", "freeze": "Frozen"}[body["action"].(string)]
		f.async(w, "Changing state", "/1.0/"+item, func() { o["status"] = status })
	case "resources":
		reply(w, object{"space": object{"used": 20 << 30, "total": 100 << 30}, "inodes": object{"used": 1, "total": 100}}, nil)
	case "exec":
		f.async(w, "Executing command", "/1.0/"+item, func() {})
	case "volumes":
		key := strings.Join(parts, "/")
		switch {
		case r.Method == http.MethodPost && len(parts) <= 4:
			body["location"], body["project"] = "none", "default"
			f.objects[item+"/volumes/custom/"+body["name"].(string)] = body
			reply(w, object{}, nil)
		case len(parts) <= 4:
			out := []any{}
			for k, v := range f.objects {
				if strings.HasPrefix(k, item+"/volumes/") {
					out = append(out, v)
				}
			}
			reply(w, out, nil)
		case f.objects[key] == nil:
			reply(w, nil, fail(http.StatusNotFound, "Storage volume not found"))
		case r.Method == http.MethodDelete:
			delete(f.objects, key)
			reply(w, object{}, nil)
		default:
			reply(w, f.objects[key], nil)
		}
	default:
		reply(w, []any{}, nil)
	}
}

func (f *fakeIncus) stream(w http.ResponseWriter, r *http.Request, events bool) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	if !events { // a console that answers with the name of the host
		for {
			_, b, err := c.Read(r.Context())
			if err != nil || c.Write(r.Context(), websocket.MessageBinary, append([]byte(f.name+": "), b...)) != nil {
				return
			}
		}
	}
	ch := make(chan []byte, 100)
	f.mu.Lock()
	f.subs[ch] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.subs, ch)
		f.mu.Unlock()
	}()
	ctx := c.CloseRead(r.Context())
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-ch:
			if c.Write(ctx, websocket.MessageText, b) != nil {
				return
			}
		}
	}
}

// network is a Server over fake hosts.
type network struct {
	*Server
	t       testing.TB
	hosts   []*fakeIncus
	offline map[string]bool
	jobs    map[string]mesh.Job
	state   mesh.State
	mu      sync.Mutex
}

func newNetwork(t testing.TB, names ...string) *network {
	n := &network{t: t, offline: map[string]bool{}, jobs: map[string]mesh.Job{}, state: mesh.NewState()}
	for _, h := range names {
		n.hosts = append(n.hosts, newFake(t, h))
	}
	n.Server = &Server{
		Record: func(e []mesh.Edit) error {
			n.mu.Lock()
			defer n.mu.Unlock()
			n.state.Record(e)
			return nil
		},
		Missed: func() []mesh.Edit {
			n.mu.Lock()
			defer n.mu.Unlock()
			return n.state.Missed(0)
		},
		Members: func() []Member {
			var out []Member
			for i, f := range n.hosts {
				out = append(out, Member{ID: i + 1, Name: f.name, URL: "https://" + f.name + ":8443", Online: !n.offline[f.name], Instances: f.list(), Transport: f})
			}
			return out
		},
		Move: func(name, _ string, from, to int) (mesh.Job, error) {
			n.mu.Lock()
			defer n.mu.Unlock()
			j := mesh.Job{ID: name, Text: "copying data"}
			n.jobs[name] = j
			time.AfterFunc(1500*time.Millisecond, func() {
				src, dst := n.hosts[from-1], n.hosts[to-1]
				src.mu.Lock()
				o := src.objects["instances/"+name]
				delete(src.objects, "instances/"+name)
				src.mu.Unlock()
				dst.mu.Lock()
				dst.objects["instances/"+name] = o
				dst.mu.Unlock()
				n.mu.Lock()
				j.Done = true
				n.jobs[name] = j
				n.mu.Unlock()
			})
			return j, nil
		},
		Job: func(id string) (mesh.Job, bool) {
			n.mu.Lock()
			defer n.mu.Unlock()
			j, ok := n.jobs[id]
			return j, ok
		},
	}
	return n
}

// back makes a host available again; like its agent, it then makes the changes it has missed.
func (n *network) back(id int) error {
	f := n.hosts[id-1]
	n.offline[f.name] = false
	n.mu.Lock()
	defer n.mu.Unlock()
	made, err := CatchUp(context.Background(), Member{ID: id, Name: f.name, Transport: f}, n.state.Missed(id))
	n.state.Made(made)
	return err
}

// ask sends a request like the web UI and returns the status and the metadata or the error.
func (n *network) ask(method, path, body string, head ...string) (int, any, http.Header) {
	n.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "secret")
	for i := 0; i < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	w := httptest.NewRecorder()
	n.ServeHTTP(w, r)
	var v object
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		n.t.Fatalf("%s %s: %v: %s", method, path, err, w.Body)
	}
	if v["type"] == "error" {
		return w.Code, v["error"], w.Header()
	}
	return w.Code, v["metadata"], w.Header()
}

// TestDemo serves the real web UI over fake hosts, to look at a new version of it in a browser:
//
//	HOSTWEAVE_UI=path/to/build/ui go test -run TestDemo -timeout 0 ./internal/cluster
func TestDemo(t *testing.T) {
	dir := os.Getenv("HOSTWEAVE_UI")
	if dir == "" {
		t.Skip("HOSTWEAVE_UI is not set")
	}
	n := newNetwork(t, "waw", "fra", "hel", "home")
	n.hosts[0].instance("database", "container", "Running")
	n.hosts[0].instance("monitoring", "container", "Running")
	n.hosts[1].instance("git", "container", "Running")
	n.hosts[2].instance("windows", "virtual-machine", "Stopped")
	n.hosts[3].instance("backups", "container", "Running")
	n.offline["home"] = true
	files := http.FileServer(http.Dir(dir))
	mux := http.NewServeMux()
	mux.Handle("/", http.RedirectHandler("/ui/", http.StatusSeeOther))
	mux.HandleFunc("/ui/", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/ui")
		if _, err := os.Stat(dir + r.URL.Path); err != nil {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
	mux.HandleFunc("/1.0", n.ServeHTTP)
	mux.HandleFunc("/1.0/", func(w http.ResponseWriter, r *http.Request) { n.ServeHTTP(w, r) })
	mux.HandleFunc("/toggle", func(w http.ResponseWriter, _ *http.Request) {
		if n.offline["home"] = !n.offline["home"]; !n.offline["home"] {
			_, _ = fmt.Fprintln(w, "back, error:", n.back(4))
		}
	}) // the host home goes away or comes back
	t.Log("http://127.0.0.1:8099/ui/")
	t.Fatal(http.ListenAndServe("127.0.0.1:8099", mux))
}
