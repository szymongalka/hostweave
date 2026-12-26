// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func text(v any) string { b, _ := json.Marshal(v); return string(b) }

func locations(v any) map[string]string {
	out := map[string]string{}
	for _, i := range v.([]any) {
		out[i.(object)["name"].(string)] = i.(object)["location"].(string)
	}
	return out
}

func TestLooksLikeCluster(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.offline["fra"] = true
	_, v, _ := n.ask("GET", "/1.0?", "")
	if env := v.(object)["environment"].(object); env["server_clustered"] != true || env["server_name"] != "waw" {
		t.Fatal(env)
	}
	_, v, _ = n.ask("GET", "/1.0/cluster/members?recursion=2", "")
	l := v.([]any)
	if len(l) != 2 || l[0].(object)["status"] != "Online" || l[1].(object)["status"] != "Offline" {
		t.Fatal(text(l))
	}
	if _, v, _ = n.ask("GET", "/1.0/cluster/members/waw/state", ""); v.(object)["storage_pools"].(object)["default"] == nil {
		t.Fatal(text(v))
	}
	for _, c := range [][2]string{{"PUT", "/1.0/cluster"}, {"POST", "/1.0/cluster/members/waw/state"}, {"POST", "/1.0/cluster/groups"}, {"POST", "/1.0/unknown"}, {"PUT", "/1.0/instances"}} {
		if code, _, _ := n.ask(c[0], c[1], "{}"); code != http.StatusNotImplemented {
			t.Fatal(c, code)
		}
	}
}

func TestInstances(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "hel")
	waw, fra, hel := n.hosts[0], n.hosts[1], n.hosts[2]
	waw.instance("a", "container", "Running")
	waw.instance("a2", "container", "Running")
	fra.instance("b", "container", "Running")
	hel.instance("c", "container", "Running")
	hel.instance("c2", "container", "Running")
	n.offline["hel"] = true

	_, v, _ := n.ask("GET", "/1.0/instances?recursion=2&all-projects=true", "")
	if got := text(locations(v)); got != `{"a":"waw","a2":"waw","b":"fra","c":"hel","c2":"hel"}` {
		t.Fatal(got)
	}
	_, v, _ = n.ask("GET", "/1.0/instances?recursion=2&project=default&filter=name+eq+%28%5E%24%7C%5EC.%2A%29", "")
	if got := locations(v); got["c"] != "hel" || got["c2"] != "hel" {
		t.Fatal("the filter hid a silent host", got)
	}
	_, v, h := n.ask("GET", "/1.0/instances/b?recursion=2&project=default", "")
	if v.(object)["location"] != "fra" || h.Get("ETag") == "" {
		t.Fatal(text(v), h)
	}
	if code, _, _ := n.ask("PUT", "/1.0/instances/b?project=default", `{"description":"new"}`, "If-Match", h.Get("ETag")); code != 200 || fra.objects["instances/b"]["description"] != "new" {
		t.Fatal(code, fra.objects["instances/b"])
	}
	if code, v, _ := n.ask("GET", "/1.0/instances/c?project=default", ""); code != http.StatusServiceUnavailable || !strings.Contains(v.(string), "hel") {
		t.Fatal(code, v)
	}
	if code, _, _ := n.ask("GET", "/1.0/instances/zzz?project=default", ""); code != http.StatusNotFound {
		t.Fatal(code)
	}

	code, v, _ := n.ask("PUT", "/1.0/instances/b/state?project=default", `{"action":"stop"}`)
	if code != http.StatusAccepted || v.(object)["location"] != "fra" {
		t.Fatal(code, text(v))
	}
	if _, v, _ = n.ask("GET", "/1.0/operations/"+v.(object)["id"].(string), ""); v.(object)["location"] != "fra" {
		t.Fatal(text(v))
	}

	// Names are unique in the whole network, also those on a silent host.
	for _, name := range []string{"a", "b", "c"} {
		if code, v, _ := n.ask("POST", "/1.0/instances?project=default&target=waw", `{"name":"`+name+`","source":{"type":"none"}}`); code != http.StatusConflict && code != http.StatusServiceUnavailable {
			t.Fatal(name, code, v)
		}
		if code, _, _ := n.ask("POST", "/1.0/instances/a2?project=default", `{"name":"`+name+`"}`); code == 200 {
			t.Fatal("renamed to a used name", name)
		}
	}
	if code, _, _ := n.ask("POST", "/1.0/instances?project=default&target=hel", `{"name":"x"}`); code != http.StatusServiceUnavailable {
		t.Fatal(code)
	}
	if code, _, _ := n.ask("POST", "/1.0/instances?project=default&target=fra", `{"name":"x","source":{"type":"copy","source":"a"}}`); code != http.StatusNotImplemented {
		t.Fatal(code)
	}
	if code, _, _ := n.ask("POST", "/1.0/instances?project=default&target=waw", `{"name":"x","source":{"type":"none"}}`); code != 202 || len(waw.sent("POST instances")) != 1 {
		t.Fatal(code)
	}
	if code, _, _ := n.ask("POST", "/1.0/instances?project=default&target=%40default", `{"name":"y","source":{"type":"none"}}`); code != 202 || len(fra.sent("POST instances")) != 1 {
		t.Fatal("not on the host with the fewest instances", code)
	}

	waw.instance("b", "container", "Running")
	if code, v, _ := n.ask("DELETE", "/1.0/instances/b?project=default", ""); code != http.StatusConflict || len(waw.sent("DELETE"))+len(fra.sent("DELETE")) != 0 {
		t.Fatal("a doubled name must not be guessed", code, v)
	}
}

func TestSharedChange(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	waw, fra := n.hosts[0], n.hosts[1]
	fra.objects["profiles/default"]["config"] = object{"limits.cpu": "2"} // set only there
	_, v, h := n.ask("GET", "/1.0/profiles/default?project=default", "")
	p := v.(object)
	p["description"] = "edited"
	p["config"] = object{"limits.memory": "1GiB"}
	if code, v, _ := n.ask("PUT", "/1.0/profiles/default?project=default", text(p), "If-Match", strings.Trim(h.Get("ETag"), `"`)); code != 200 {
		t.Fatal(code, v)
	}
	if got := text(waw.objects["profiles/default"]["config"]) + text(fra.objects["profiles/default"]["config"]); got != `{"limits.memory":"1GiB"}{"limits.cpu":"2","limits.memory":"1GiB"}` {
		t.Fatal(got)
	}
	if code, _, _ := n.ask("PUT", "/1.0/profiles/default?project=default", text(p), "If-Match", strings.Trim(h.Get("ETag"), `"`)); code != http.StatusPreconditionFailed {
		t.Fatal("an old version overwrote a newer one", code)
	}

	// The web UI first sends the configuration of one network copy to every host.
	_, v, _ = n.ask("GET", "/1.0/networks/net0?project=default", "")
	net := v.(object)
	if text(net["locations"]) != `["waw","fra"]` {
		t.Fatal(text(net))
	}
	for _, host := range []string{"waw", "fra"} {
		if code, v, _ := n.ask("PUT", "/1.0/networks/net0?project=default&target="+host, text(object{"name": "net0", "type": "bridge", "config": net["config"]})); code != 200 {
			t.Fatal(code, v)
		}
	}
	net["config"].(object)["ipv4.dhcp"] = "false"
	if code, v, _ := n.ask("PUT", "/1.0/networks/net0?project=default", text(net), "If-Match", ""); code != 200 {
		t.Fatal(code, v)
	}
	if c := fra.objects["networks/net0"]["config"].(object); c["bgp.peers.bird.address"] != "fra" || c["ipv4.dhcp"] != "false" {
		t.Fatal("settings of one host reached another:", c)
	}
	if code, _, _ := n.ask("PATCH", "/1.0", `{"config":{"core.https_address":":8443"}}`); code != http.StatusBadRequest {
		t.Fatal(code)
	}
	if code, _, _ := n.ask("PATCH", "/1.0", `{"config":{"user.ui.title":"Mine"}}`); code != 200 {
		t.Fatal(code)
	}
	if got := text(fra.objects["config"]["config"]); got != `{"core.https_address":"fra:8443","user.ui.title":"Mine"}` {
		t.Fatal(got)
	}
}

func TestMissedChanges(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	waw, fra := n.hosts[0], n.hosts[1]
	ok := func(method, path, body string) {
		t.Helper()
		if code, v, _ := n.ask(method, path, body); code != 200 {
			t.Fatal(method, path, code, v)
		}
	}
	ok("POST", "/1.0/profiles?project=default", `{"name":"old","config":{}}`)
	fra.objects["profiles/default"]["config"] = object{"limits.cpu": "2"} // set only there
	n.offline["fra"] = true

	ok("PATCH", "/1.0/profiles/default?project=default", `{"config":{"limits.memory":"1GiB"},"devices":{"eth1":{"type":"nic","network":"lab0"}}}`)
	ok("PATCH", "/1.0/profiles/default?project=default", `{"config":{"limits.memory":"2GiB"}}`)
	ok("DELETE", "/1.0/profiles/old?project=default", "")
	ok("PATCH", "/1.0", `{"config":{"user.ui.title":"Mine"}}`)
	for _, h := range []string{"waw", "fra"} { // the web UI asks every host, also a silent one
		ok("POST", "/1.0/networks?project=default&target="+h, `{"name":"lab0","type":"bridge"}`)
		ok("POST", "/1.0/storage-pools?target="+h, `{"name":"fast","driver":"zfs","config":{"source":"/dev/disk-`+h+`"}}`)
	}
	ok("POST", "/1.0/networks?project=default", `{"name":"lab0","type":"bridge","config":{"ipv4.address":"auto"}}`)
	ok("POST", "/1.0/storage-pools", `{"name":"fast","driver":"zfs","config":{"volume.size":"5GiB"}}`)
	for _, h := range []string{"waw", "fra"} {
		ok("PUT", "/1.0/networks/lab0?project=default&target="+h, `{"name":"lab0","type":"bridge","config":{"ipv4.address":"auto","bridge.external_interfaces":"nic-`+h+`"}}`)
	}
	ok("PUT", "/1.0/networks/lab0?project=default", `{"name":"lab0","type":"bridge","description":"Lab","config":{"ipv4.address":"auto","ipv6.address":"none"}}`)
	ok("POST", "/1.0/profiles?project=default", `{"name":"short","config":{}}`)
	ok("DELETE", "/1.0/profiles/short?project=default", "")
	if code, _, _ := n.ask("POST", "/1.0/profiles/default?project=default", `{"name":"x"}`); code != http.StatusServiceUnavailable {
		t.Fatal("renamed only on some hosts", code)
	}
	if code, _, _ := n.ask("POST", "/1.0/certificates", `{"type":"client"}`); code != http.StatusServiceUnavailable {
		t.Fatal(code)
	}
	if text(fra.objects["profiles/default"]["config"]) != `{"limits.cpu":"2"}` || waw.objects["profiles/old"] != nil {
		t.Fatal("changed the wrong host")
	}

	if _, v, _ := n.ask("GET", "/1.0/cluster/members/fra", ""); !strings.HasSuffix(v.(object)["message"].(string), "changes to catch up on: 6") {
		t.Fatal(text(v))
	}

	// The editor of the web UI needs an answer about every host.
	if _, v, _ := n.ask("GET", "/1.0/networks/net0?project=default&target=fra", ""); v.(object)["name"] != "net0" {
		t.Fatal(text(v))
	}
	if _, v, _ := n.ask("GET", "/1.0/networks?recursion=1&project=default&target=fra", ""); len(v.([]any)) != 2 { // without eth0
		t.Fatal(text(v))
	}
	if code, _, _ := n.ask("GET", "/1.0?target=fra", ""); code != http.StatusServiceUnavailable { // saved back, it would clear the settings of that host
		t.Fatal(code)
	}

	// A change that arrives before the host has caught up waits for its turn.
	n.offline["fra"] = false
	ok("PATCH", "/1.0/profiles/default?project=default", `{"description":"later"}`)
	if fra.objects["profiles/default"]["description"] == "later" {
		t.Fatal("overtook the earlier changes")
	}

	fra.broken = "storage-pools" // one failure does not hold up the rest
	if err := n.back(2); err == nil || !strings.Contains(err.Error(), "disk full") || len(n.state.Missed(2)) != 1 {
		t.Fatal(err, n.state.Missed(2))
	}
	fra.broken = ""
	if err := n.back(2); err != nil || len(n.state.Missed(2)) != 0 {
		t.Fatal(err)
	}
	p := fra.objects["profiles/default"]
	if got := text(p["config"]); got != `{"limits.cpu":"2","limits.memory":"2GiB"}` || p["description"] != "later" || p["devices"].(object)["eth1"] == nil {
		t.Fatal(text(p))
	}
	if fra.objects["profiles/old"] != nil || fra.objects["profiles/short"] != nil {
		t.Fatal("not removed")
	}
	if got := text(fra.objects["networks/lab0"]["config"]) + text(fra.objects["storage-pools/fast"]["config"]) + text(fra.objects["config"]["config"]); got !=
		`{"bridge.external_interfaces":"nic-fra","ipv4.address":"auto","ipv6.address":"none"}{"source":"/dev/disk-fra","volume.size":"5GiB"}{"core.https_address":"fra:8443","user.ui.title":"Mine"}` {
		t.Fatal(got)
	}
	sent := len(fra.sent("P"))
	if err := n.back(2); err != nil || len(fra.sent("P")) != sent {
		t.Fatal("made the changes again", err)
	}

	// A refused change is not kept for later.
	n.offline["fra"], waw.broken = true, "profiles"
	if code, _, _ := n.ask("PATCH", "/1.0/profiles/default?project=default", `{"description":"bad"}`); code != http.StatusBadRequest || len(n.state.Missed(2)) != 0 {
		t.Fatal(code)
	}
}

func TestSharedCreate(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	waw, fra := n.hosts[0], n.hosts[1]
	if code, _, _ := n.ask("POST", "/1.0/profiles?project=default", `{"name":"web","config":{}}`); code != 200 || waw.objects["profiles/web"] == nil || fra.objects["profiles/web"] == nil {
		t.Fatal(code)
	}
	if code, v, _ := n.ask("POST", "/1.0/profiles?project=default", `{"name":"web"}`); code != http.StatusConflict {
		t.Fatal(code, v)
	}
	delete(fra.objects, "profiles/web")
	if code, _, _ := n.ask("PUT", "/1.0/profiles/web?project=default", `{"description":"x"}`); code != 200 || fra.objects["profiles/web"]["description"] != "x" {
		t.Fatal("not added to the host without it", code)
	}
	fra.broken = "profiles"
	if code, v, _ := n.ask("POST", "/1.0/profiles?project=default", `{"name":"db"}`); code != http.StatusBadRequest || v != "fra: disk full" || waw.objects["profiles/db"] != nil {
		t.Fatal("left on some hosts", code, v)
	}
	fra.broken = ""
	if code, _, _ := n.ask("DELETE", "/1.0/profiles/web?project=default", ""); code != 200 || waw.objects["profiles/web"] != nil || fra.objects["profiles/web"] != nil {
		t.Fatal(code)
	}

	// A pool: first the part of every host, then the common one. An abandoned attempt does not limit it to some hosts.
	n.ask("POST", "/1.0/storage-pools?target=waw", `{"name":"slow","driver":"dir"}`)
	if code, _, _ := n.ask("POST", "/1.0/storage-pools", `{"name":"slow","driver":"dir"}`); code != 200 || fra.objects["storage-pools/slow"] == nil {
		t.Fatal(code)
	}
	for _, h := range []string{"waw", "fra"} {
		if code, _, _ := n.ask("POST", "/1.0/storage-pools?target="+h, `{"name":"fast","driver":"zfs","config":{"source":"/dev/disk-`+h+`"}}`); code != 200 || waw.objects["storage-pools/fast"] != nil {
			t.Fatal(code)
		}
	}
	if code, _, _ := n.ask("POST", "/1.0/storage-pools", `{"name":"fast","driver":"zfs","config":{"volume.size":"5GiB"}}`); code != 200 {
		t.Fatal(code)
	}
	if got := text(fra.objects["storage-pools/fast"]["config"]); got != `{"source":"/dev/disk-fra","volume.size":"5GiB"}` {
		t.Fatal(got)
	}
	if _, v, _ := n.ask("GET", "/1.0/storage-pools/fast", ""); text(v.(object)["config"]) != `{"volume.size":"5GiB"}` {
		t.Fatal("shows a setting of one host as common", text(v))
	}
	if _, v, _ := n.ask("GET", "/1.0/storage-pools/fast?target=fra", ""); v.(object)["config"].(object)["source"] != "/dev/disk-fra" {
		t.Fatal(text(v))
	}
	if _, v, _ := n.ask("GET", "/1.0/networks?recursion=1&project=default", ""); len(v.([]any)) != 2 {
		t.Fatal(text(v))
	}
}

func TestVolumes(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	for _, h := range []string{"waw", "fra"} {
		if code, v, _ := n.ask("POST", "/1.0/storage-pools/default/volumes?project=default&target="+h, `{"name":"`+h+`-data","type":"custom"}`); code != 200 {
			t.Fatal(code, v)
		}
	}
	_, v, _ := n.ask("GET", "/1.0/storage-pools/default/volumes?project=default&recursion=1", "")
	if got := text(locations(v)); got != `{"fra-data":"fra","waw-data":"waw"}` {
		t.Fatal(got)
	}
	item := "/1.0/storage-pools/default/volumes/custom/fra-data?project=default"
	if _, v, _ = n.ask("GET", item, ""); v.(object)["location"] != "fra" {
		t.Fatal(text(v))
	}
	if code, _, _ := n.ask("POST", item+"&target=waw", `{"name":"fra-data","pool":"default"}`); code != http.StatusNotImplemented {
		t.Fatal(code)
	}
	if code, _, _ := n.ask("DELETE", item+"&target=fra", ""); code != 200 {
		t.Fatal(code)
	}
}

func serve(t *testing.T, n *network) string {
	s := httptest.NewServer(n)
	t.Cleanup(s.Close)
	return "ws" + strings.TrimPrefix(s.URL, "http")
}

func TestMoveAndEvents(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].instance("b", "container", "Running")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, serve(t, n)+"/1.0/events?type=operation,lifecycle&all-projects=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	if code, _, _ := n.ask("POST", "/1.0/instances/b?project=default&target=waw", `{"migration":true,"pool":"other","project":""}`); code != http.StatusNotImplemented {
		t.Fatal(code)
	}
	code, v, _ := n.ask("POST", "/1.0/instances/b?project=default&target=waw", `{"migration":true,"live":false,"pool":"","project":""}`)
	if code != http.StatusAccepted {
		t.Fatal(code, v)
	}
	id := v.(object)["id"].(string)
	if _, v, _ = n.ask("GET", "/1.0/operations?recursion=1&project=default", ""); !strings.Contains(text(v.(object)["running"]), id) {
		t.Fatal(text(v))
	}
	if _, v, _ = n.ask("GET", "/1.0/operations/"+id+"/wait?timeout=0", ""); v.(object)["status"] != "Running" {
		t.Fatal(text(v))
	}
	if code, _, _ := n.ask("DELETE", "/1.0/operations/"+id, ""); code != http.StatusBadRequest {
		t.Fatal(code)
	}
	for done := false; !done; {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatal("no event about the end of the move:", err)
		}
		done = strings.Contains(string(b), id) && strings.Contains(string(b), "Success")
	}
	if _, v, _ = n.ask("GET", "/1.0/operations/"+id+"/wait?timeout=5", ""); v.(object)["status"] != "Success" {
		t.Fatal(text(v))
	}
	if _, v, _ = n.ask("GET", "/1.0/instances/b?project=default", ""); v.(object)["location"] != "waw" {
		t.Fatal(text(v))
	}
	// Events of another host carry its name.
	if code, _, _ := n.ask("POST", "/1.0/instances?project=default&target=fra", `{"name":"z","source":{"type":"none"}}`); code != 202 {
		t.Fatal(code)
	}
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatal("no event from another host:", err)
		}
		if strings.Contains(string(b), "Creating instance") {
			if strings.Count(string(b), `"location":"fra"`) != 2 {
				t.Fatal(string(b))
			}
			return
		}
	}
}

func TestConsole(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].instance("b", "container", "Running")
	_, v, _ := n.ask("POST", "/1.0/instances/b/exec?project=default", `{"command":["sh"]}`)
	id := v.(object)["id"].(string)
	n.owners = nil // the agent has restarted
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, serve(t, n)+"/1.0/operations/"+id+"/websocket?secret=x", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.CloseNow() }()
	if err := c.Write(ctx, websocket.MessageBinary, []byte("ls")); err != nil {
		t.Fatal(err)
	}
	if _, b, err := c.Read(ctx); err != nil || string(b) != "fra: ls" {
		t.Fatal(string(b), err)
	}
}

func TestOldAgent(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].Config.Handler = http.NotFoundHandler()
	if code, v, _ := n.ask("GET", "/1.0/resources?target=fra", ""); code != http.StatusBadGateway || !strings.Contains(text(v), "newer") {
		t.Fatal(code, v)
	}
}
