// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"hostweave/internal/mesh"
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

func TestProjectUsage(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "krk")
	for i, f := range n.hosts {
		f.instance(fmt.Sprint("web", i), "container", "Running")
	}
	usage := func(kind string) string {
		_, v, _ := n.ask("GET", "/1.0/projects/default/state", "")
		o, _ := v.(object)
		res, _ := o["resources"].(object)
		r, _ := res[kind].(object)
		return fmt.Sprint(r["usage"])
	}
	if got := usage("instances"); got != "3" {
		t.Error("instances:", got)
	}
	if got := usage("networks"); got != "1" {
		t.Error("net0 is one network on all hosts, not", got)
	}
	n.hosts[1].failing = "projects/default/state"
	if code, v, _ := n.ask("GET", "/1.0/projects/default/state", ""); code != http.StatusInternalServerError || !strings.Contains(fmt.Sprint(v), "fra: database is locked") {
		t.Error("a sum without one host looks like the whole", code, v)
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

// The new project counts, also when the name stays the same.
func TestMoveToProjectWithTheName(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[0].instance("db", "container", "Stopped")
	n.hosts[0].instance("web", "container", "Stopped")
	n.hosts[1].instance("db", "container", "Stopped")
	n.hosts[1].objects["instances/db"]["project"] = "shop"
	if code, v, _ := n.ask("POST", "/1.0/instances/db?project=default", `{"name":"db","migration":true,"project":"shop"}`); code != http.StatusConflict || len(n.hosts[0].sent("POST")) != 0 {
		t.Error("two instances have the same name in project shop:", code, v)
	}
	if code, v, _ := n.ask("POST", "/1.0/instances/web?project=default", `{"name":"web","migration":true,"project":"shop"}`); code != http.StatusOK {
		t.Error(code, v)
	}
}

// Incus takes recursion=0 for a list of addresses, like no recursion at all.
func TestListWithoutRecursion(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[0].instance("a", "container", "Running")
	n.hosts[1].instance("b", "container", "Running")
	for _, path := range []string{"instances", "cluster/members", "cluster/groups", "networks", "operations"} {
		_, want, _ := n.ask("GET", "/1.0/"+path+"?project=default", "")
		code, got, _ := n.ask("GET", "/1.0/"+path+"?project=default&recursion=0", "")
		if code != http.StatusOK || text(got) != text(want) {
			t.Errorf("%s: %d %s, want %s", path, code, text(got), text(want))
		}
	}
}

// A project from before the host joined may be on one host only. The others answer that they do not know it.
// "Not found" would mean that the operation has ended long ago.
func TestOperationOfSilentHost(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.owners = map[string]int{"0123": 2}
	n.offline["fra"] = true
	if code, v, _ := n.ask("GET", "/1.0/operations/0123", ""); code != http.StatusServiceUnavailable || !strings.Contains(fmt.Sprint(v), "fra") {
		t.Fatal(code, v)
	}
	if code, _, _ := n.ask("GET", "/1.0/operations/4567", ""); code != http.StatusNotFound {
		t.Fatal(code)
	}
}

func TestProjectOnAnotherHost(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	fra := n.hosts[1]
	fra.put("projects/shop", object{"config": object{}})
	for _, kind := range []string{"profiles", "networks", "images"} {
		fra.objects = map[string]object{"projects/shop": fra.objects["projects/shop"], kind + "/web": {"name": "web", "fingerprint": "web", "project": "shop"}}
		code, v, _ := n.ask("GET", "/1.0/"+kind+"?recursion=1&project=shop", "")
		if code != http.StatusOK || !strings.Contains(text(v), `"web"`) {
			t.Error(kind, code, text(v))
		}
		if code, v, _ := n.ask("GET", "/1.0/"+kind+"?recursion=1&project=nowhere", ""); code != http.StatusNotFound {
			t.Error("a project that no host has:", kind, code, text(v))
		}
	}
}

func TestDoubledNameOnSilentHost(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	waw, fra := n.hosts[0], n.hosts[1]
	waw.instance("web", "container", "Running")
	waw.instance("db", "container", "Running")
	fra.instance("web", "container", "Running")
	refused := func(want int, name string) {
		t.Helper()
		for _, c := range [][3]string{{"DELETE", "", ""}, {"PUT", "/state", `{"action":"stop"}`}, {"PUT", "", `{"description":"x"}`}, {"POST", "", `{"name":"new"}`}, {"POST", "/exec", `{}`}} {
			if code, v, _ := n.ask(c[0], "/1.0/instances/"+name+c[1]+"?project=default", c[2]); code != want {
				t.Fatal(c, code, v)
			}
		}
		if l := append(waw.sent("P"), waw.sent("DELETE")...); len(l) != 0 {
			t.Fatal("guessed the host", l)
		}
	}
	n.offline["fra"] = true
	refused(http.StatusConflict, "web")
	if code, _, _ := n.ask("GET", "/1.0/instances/web?project=default", ""); code != http.StatusConflict {
		t.Fatal(code)
	}
	if code, _, _ := n.ask("PUT", "/1.0/instances/web/state?project=default&target=fra", `{"action":"stop"}`); code != http.StatusServiceUnavailable {
		t.Fatal(code)
	}
	// It counts as available, but does not answer.
	n.offline["fra"], fra.down = false, true
	refused(http.StatusConflict, "web")
	refused(http.StatusServiceUnavailable, "db") // may have been created there a moment ago
	if code, _, _ := n.ask("GET", "/1.0/instances/db?project=default", ""); code != 200 {
		t.Fatal(code)
	}
	fra.down = false
	for _, h := range n.hosts { // with the host given there is nothing to guess
		if code, v, _ := n.ask("GET", "/1.0/instances/web?project=default&target="+h.name, ""); code != 200 || v.(object)["location"] != h.name {
			t.Fatal(code, v)
		}
	}
	if code, _, _ := n.ask("PUT", "/1.0/instances/web/state?project=default&target=waw", `{"action":"stop"}`); code != http.StatusAccepted || len(waw.sent("PUT")) != 1 || len(fra.sent("PUT")) != 0 {
		t.Fatal(code)
	}
}

// impatient closes the request, like a closed browser tab, as soon as one host has made a change.
type impatient struct {
	*fakeIncus
	leave func()
}

func (i impatient) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := i.fakeIncus.RoundTrip(r)
	if r.Method != http.MethodGet {
		i.leave()
	}
	return resp, err
}

func TestChangeIsFinishedWithoutTheBrowser(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "krk")
	n.offline["krk"] = true
	for _, f := range n.hosts {
		f.put("profiles/web", object{"config": object{}})
	}
	ctx, leave := context.WithCancel(context.Background())
	members := n.Members
	n.Members = func() []Member {
		out := members()
		for i := range out {
			out[i].Transport = impatient{n.hosts[i], leave}
		}
		return out
	}
	n.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("DELETE", "/1.0/profiles/web?project=default", nil).WithContext(ctx))
	for _, f := range n.hosts[:2] {
		if f.objects["profiles/web"] != nil {
			t.Error("not removed from", f.name)
		}
	}
	if err := n.back(3); err != nil || n.hosts[2].objects["profiles/web"] != nil {
		t.Error("the silent host does not know about it", err)
	}
}

func TestRefusedChange(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "hel")
	waw, fra, hel := n.hosts[0], n.hosts[1], n.hosts[2]
	n.offline["hel"], fra.broken = true, "profiles"
	n.hosts[0].put("profiles/web", object{"description": "", "config": object{}, "devices": object{}, "used_by": []any{}})
	save := func(name string) int {
		code, _, _ := n.ask("PATCH", "/1.0/profiles/"+name+"?project=default", `{"config":{"limits.cpu":"2"}}`)
		return code
	}
	for range 2 { // saving again must not pretend that all is well
		if save("default") != http.StatusBadRequest || save("web") != http.StatusBadRequest {
			t.Fatal("accepted")
		}
		if text(waw.objects["profiles/default"]["config"]) != "{}" || text(waw.objects["profiles/web"]["config"]) != "{}" || len(n.state.Missed(0)) != 0 {
			t.Fatal("changed only on some hosts")
		}
	}
	fra.broken = ""
	if save("default") != 200 || n.back(3) != nil {
		t.Fatal("not saved")
	}
	for _, f := range []*fakeIncus{waw, fra, hel} {
		if text(f.objects["profiles/default"]["config"]) != `{"limits.cpu":"2"}` {
			t.Fatal(f.name, f.objects["profiles/default"])
		}
	}
}

func TestRecreatedWhileSilent(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.ask("POST", "/1.0/profiles?project=default", `{"name":"web","config":{"security.privileged":"true"},"devices":{"gpu":{"type":"gpu"}}}`)
	n.offline["fra"] = true
	n.ask("DELETE", "/1.0/profiles/web?project=default", "")
	n.ask("POST", "/1.0/profiles?project=default", `{"name":"web","config":{"limits.cpu":"1"}}`)
	if err := n.back(2); err != nil {
		t.Fatal(err)
	}
	if p := n.hosts[1].objects["profiles/web"]; text(p["config"])+text(p["devices"]) != `{"limits.cpu":"1"}{}` {
		t.Fatal("kept settings of the removed one", text(p))
	}
}

func TestRefusedForSilentHostAndCertificates(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.offline["fra"] = true
	if code, _, _ := n.ask("PUT", "/1.0?target=fra", `{"config":{"core.https_address":":9443"}}`); code != http.StatusServiceUnavailable {
		t.Fatal("a change that is not kept was accepted", code)
	}
	n.offline["fra"] = false
	for _, f := range n.hosts {
		f.objects["certificates/aa"] = object{"name": "hostweave-user-tom", "fingerprint": "aa"}
		f.objects["certificates/bb"] = object{"name": "tom", "fingerprint": "bb"}
	}
	if code, v, _ := n.ask("DELETE", "/1.0/certificates/aa", ""); code != http.StatusBadRequest || !strings.Contains(v.(string), "hostweave cert remove tom") {
		t.Fatal(code, v)
	}
	if code, v, _ := n.ask("DELETE", "/1.0/certificates/bb", ""); code != 200 {
		t.Fatal(code, v)
	}
}

// The copies of an image look like one, so a new alias belongs to all of them.
func TestAliasForAllCopies(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "krk")
	for _, f := range n.hosts[:2] {
		f.objects["images/abc"] = object{"fingerprint": "abc"}
	}
	if code, v, _ := n.ask("POST", "/1.0/images/aliases?project=default", `{"name":"web","target":"abc"}`); code != http.StatusOK {
		t.Fatal(code, v)
	}
	for i, want := range []int{1, 1, 0} {
		if got := len(n.hosts[i].sent("POST images/aliases")); got != want {
			t.Errorf("%s got %d requests, want %d", n.hosts[i].name, got, want)
		}
	}
}

// "Not found" would mean that the image was deleted.
func TestImageOnFailingHost(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].put("images/abc", object{"fingerprint": "abc"})
	if code, v, _ := n.ask("GET", "/1.0/images/abc?project=default", ""); code != 200 {
		t.Fatal(code, v)
	}
	if code, v, _ := n.ask("GET", "/1.0/images/def?project=default", ""); code != http.StatusNotFound {
		t.Fatal(code, v)
	}
	n.hosts[1].down = true
	if code, v, _ := n.ask("GET", "/1.0/images/abc?project=default", ""); code == http.StatusNotFound || !strings.Contains(fmt.Sprint(v), "host fra is not responding") {
		t.Fatal(code, v)
	}
}

func TestImageChangeErrorNamesAllHosts(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "krk")
	for _, f := range n.hosts {
		f.objects["images/abc"] = object{"fingerprint": "abc", "public": false}
	}
	n.hosts[1].broken = "images/abc"
	code, v, _ := n.ask("PUT", "/1.0/images/abc?project=default", `{"public":true}`)
	if code < 400 || !strings.Contains(fmt.Sprint(v), "fra: disk full (done on waw, krk)") {
		t.Fatal(code, v)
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
	// The settings with the scope "local" in /1.0/metadata/configuration of Incus 7.8, and the number that Hostweave gives each host.
	for _, k := range []string{"cluster.https_address", "core.bgp_address", "core.bgp_asn", "core.bgp_routerid", "core.debug_address", "core.dns_address", "core.https_address", "core.metrics_address",
		"core.storage_buckets_address", "core.syslog_socket", "storage.backups_volume", "storage.images_volume", "storage.logs_volume"} {
		if code, _, _ := n.ask("PATCH", "/1.0", `{"config":{"`+k+`":":8443"}}`); code != http.StatusBadRequest {
			t.Error(k, "changed on every host", code)
		}
	}
	if code, _, _ := n.ask("PATCH", "/1.0", `{"config":{"user.ui.title":"Mine"}}`); code != 200 {
		t.Fatal(code)
	}
	if got := text(fra.objects["config"]["config"]); got != `{"core.https_address":"fra:8443","user.ui.title":"Mine"}` {
		t.Fatal(got)
	}
}

// A program that reads the copy of one host sends back the ETag of that copy.
func TestChangeOfOneHostCopy(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	conf := func() object { return n.hosts[1].objects["networks/net0"]["config"].(object) }
	conf()["user.rack"] = "7" // set only there
	const path = "/1.0/networks/net0?project=default&target=fra"
	_, v, h := n.ask("GET", path, "")
	net := v.(object)
	delete(net["config"].(object), "user.rack")
	net["config"].(object)["ipv4.dhcp"] = "false"
	if code, v, _ := n.ask("PUT", path, text(net), "If-Match", h.Get("ETag")); code != http.StatusOK {
		t.Fatal(code, v)
	}
	if got := text(conf()); got != `{"bgp.peers.bird.address":"fra","ipv4.address":"100.72.0.1/9","ipv4.dhcp":"false"}` {
		t.Error("got", got)
	}
	if code, _, _ := n.ask("PUT", path, text(net), "If-Match", h.Get("ETag")); code != http.StatusPreconditionFailed {
		t.Error("an old version overwrote a newer one", code)
	}
	if got := n.hosts[0].sent("PUT"); len(got) != 0 {
		t.Error("changed another host", got)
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

// The web UI announces the part of each host and then creates the whole. When the second request never comes,
// the parts must not turn up in a network that somebody creates later under the same name.
func TestOldAnnouncement(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	announce := func() {
		if code, v, _ := n.ask("POST", "/1.0/networks?target=fra&project=default", `{"name":"lan","config":{"bridge.external_interfaces":"eth1"}}`); code != 200 {
			t.Fatal(code, v)
		}
	}
	create := func() any {
		if code, v, _ := n.ask("POST", "/1.0/networks?project=default", `{"name":"lan","config":{}}`); code != 200 {
			t.Fatal(code, v)
		}
		return n.hosts[1].objects["networks/lan"]["config"].(object)["bridge.external_interfaces"]
	}
	announce()
	if got := create(); got != "eth1" {
		t.Fatal("the part of the host is missing:", got)
	}
	n.ask("DELETE", "/1.0/networks/lan?project=default", "")
	announce()
	for id, p := range n.pending {
		p.at = time.Now().Add(-time.Hour)
		n.pending[id] = p
	}
	if got := create(); got != nil {
		t.Fatal("taken from an abandoned attempt:", got)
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

// The list shows one entry for all copies of an image, so a change must reach all of them.
func TestEditImageCopies(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "krk")
	for _, f := range n.hosts[:2] {
		f.objects["images/abc"] = object{"fingerprint": "abc", "public": false}
	}
	_, _, h := n.ask("GET", "/1.0/images/abc?project=default", "")
	tag := h.Get("ETag")
	if code, v, _ := n.ask("PUT", "/1.0/images/abc?project=default", `{"public":true}`, "If-Match", tag); code != http.StatusOK {
		t.Fatal(code, v)
	}
	for _, f := range n.hosts[:2] {
		if f.objects["images/abc"]["public"] != true {
			t.Error("the copy was not changed on", f.name)
		}
	}
	if len(n.hosts[2].sent("PUT")) != 0 {
		t.Error("sent to a host without the image")
	}
	n.hosts[1].objects["images/abc"]["public"] = false
	if code, _, _ := n.ask("PUT", "/1.0/images/abc?project=default", `{"public":true}`, "If-Match", `"old"`); code != http.StatusPreconditionFailed || n.hosts[1].objects["images/abc"]["public"] != false {
		t.Error("a change based on an old version was made", code)
	}
}

// A definition has the same name everywhere, also when one of the hosts refuses the new one.
func TestRefusedRename(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "krk")
	for _, f := range n.hosts {
		f.put("profiles/web", object{"config": object{}})
	}
	n.hosts[1].broken = "profiles/web"
	code, v, _ := n.ask("POST", "/1.0/profiles/web?project=default", `{"name":"www"}`)
	if code != http.StatusBadRequest || v != "fra: disk full" {
		t.Error(code, v)
	}
	for _, f := range n.hosts {
		if f.objects["profiles/web"] == nil || f.objects["profiles/www"] != nil {
			t.Error("renamed on", f.name)
		}
	}
	n.hosts[1].broken = ""
	if code, v, _ := n.ask("POST", "/1.0/profiles/web?project=default", `{"name":"www"}`); code != http.StatusOK {
		t.Error(code, v)
	}
	for _, f := range n.hosts {
		if f.objects["profiles/www"] == nil {
			t.Error("not renamed on", f.name)
		}
	}
}

func TestDeleteInUse(t *testing.T) {
	n := newNetwork(t, "waw", "fra", "hel")
	for _, f := range n.hosts {
		f.put("networks/lab0", object{"type": "bridge", "managed": true, "config": object{}, "used_by": []any{}})
	}
	n.hosts[1].objects["networks/lab0"]["used_by"] = []any{"/1.0/instances/db"}
	if code, v, _ := n.ask("DELETE", "/1.0/networks/lab0?project=default", ""); code != http.StatusBadRequest || v != "fra: in use" {
		t.Fatal(code, v)
	}
	for _, f := range n.hosts {
		if f.objects["networks/lab0"] == nil {
			t.Fatal("removed from", f.name)
		}
	}
}

// The copies of an image are one entry, which has the aliases of all of them.
func TestAliasesOfCopies(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[0].put("images/abc", object{"fingerprint": "abc", "aliases": []any{object{"name": "web"}}})
	n.hosts[1].put("images/abc", object{"fingerprint": "abc", "aliases": []any{object{"name": "web"}, object{"name": "db"}}})
	_, list, _ := n.ask("GET", "/1.0/images?recursion=1&project=default", "")
	_, item, h := n.ask("GET", "/1.0/images/abc?project=default", "")
	for _, v := range []any{list.([]any)[0], item} {
		if got := text(v.(object)["aliases"]); got != `[{"name":"web"},{"name":"db"}]` {
			t.Error("got", got)
		}
	}
	if len(list.([]any)) != 1 || h.Get("ETag") == "" {
		t.Error(text(list), h)
	}
}

// An image is made where its instance or snapshot is, and an alias belongs where its image is.
func TestImageFromInstance(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	waw, fra := n.hosts[0], n.hosts[1]
	fra.instance("db", "container", "Stopped")
	for _, source := range []string{`{"type":"instance","name":"db"}`, `{"type":"snapshot","name":"db/before"}`} {
		waw.log, fra.log = nil, nil
		delete(fra.objects, "images/")
		if code, v, _ := n.ask("POST", "/1.0/images?project=default", `{"source":`+source+`}`); code != http.StatusOK {
			t.Fatal(code, v)
		}
		if len(waw.sent("POST images")) != 0 || len(fra.sent("POST images")) != 1 {
			t.Fatal("sent to a host without the instance", waw.log, fra.log)
		}
	}
	fra.objects["images/abc"] = object{"fingerprint": "abc"}
	waw.log, fra.log = nil, nil
	if code, v, _ := n.ask("POST", "/1.0/images/aliases?project=default", `{"name":"web","target":"abc"}`); code != http.StatusOK {
		t.Fatal(code, v)
	}
	if len(waw.sent("POST images")) != 0 || len(fra.sent("POST images")) != 1 {
		t.Fatal("the alias was sent to a host without the image", waw.log, fra.log)
	}
}

// A network or pool may be on one host only, for example a pool on its own disk.
func TestStateOfDefinitionElsewhere(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].put("networks/lan", object{"type": "bridge", "managed": true})
	n.hosts[1].put("storage-pools/fast", object{"driver": "zfs"})
	for _, path := range []string{"networks/lan/state", "storage-pools/fast/resources"} {
		if code, v, _ := n.ask("GET", "/1.0/"+path+"?project=default", ""); code != http.StatusOK {
			t.Error(path, code, v)
		}
	}
	if code, _, _ := n.ask("GET", "/1.0/networks/net0/state?project=default", ""); code != http.StatusOK || len(n.hosts[1].sent("GET networks/net0/state")) != 0 {
		t.Error("this host is not the first choice", code)
	}
	if code, _, _ := n.ask("GET", "/1.0/networks/none/state?project=default", ""); code != http.StatusNotFound {
		t.Error(code)
	}
}

// A pool on a disk of one host is on the list of every host.
func TestVolumeInPoolElsewhere(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].put("storage-pools/fast", object{"driver": "zfs"})
	if code, v, _ := n.ask("POST", "/1.0/storage-pools/fast/volumes?project=default", `{"name":"data","type":"custom"}`); code != http.StatusOK || n.hosts[1].objects["storage-pools/fast/volumes/custom/data"] == nil {
		t.Error("not created on the host with the pool", code, v)
	}
	if code, v, _ := n.ask("POST", "/1.0/storage-pools/default/volumes?project=default", `{"name":"data","type":"custom"}`); code != http.StatusOK || n.hosts[0].objects["storage-pools/default/volumes/custom/data"] == nil {
		t.Error("this host is not the first choice", code, v)
	}
	if code, _, _ := n.ask("POST", "/1.0/storage-pools/none/volumes?project=default", `{"name":"data","type":"custom"}`); code != http.StatusNotFound {
		t.Error("created in a pool that does not exist", code)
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

// Without a host in the request, the copy is made where the volume is.
func TestVolumeCopy(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	waw, fra := n.hosts[0], n.hosts[1]
	fra.objects["storage-pools/default/volumes/custom/data"] = object{"name": "data", "project": "default"}
	const list = "/1.0/storage-pools/default/volumes/custom?project=default"
	for _, from := range []string{"data", "data/monday"} {
		waw.log, fra.log = nil, nil
		if code, v, _ := n.ask("POST", list, `{"name":"copy","type":"custom","source":{"type":"copy","pool":"default","name":"`+from+`"}}`); code != http.StatusOK {
			t.Fatal(code, v)
		}
		if len(waw.sent("POST")) != 0 || len(fra.sent("POST")) != 1 {
			t.Error("sent to a host without the volume", from, waw.log, fra.log)
		}
	}
	if code, v, _ := n.ask("POST", list+"&target=waw", `{"name":"other","type":"custom","source":{"type":"copy","pool":"default","name":"data"}}`); code != http.StatusNotImplemented {
		t.Error(code, v)
	}
	if code, v, _ := n.ask("POST", list, `{"name":"other","type":"custom","source":{"type":"copy","pool":"default","name":"missing"}}`); code != http.StatusNotFound {
		t.Error(code, v)
	}
}

func serve(t *testing.T, n *network) string {
	s := httptest.NewServer(n)
	t.Cleanup(s.Close)
	return "ws" + strings.TrimPrefix(s.URL, "http")
}

func TestVolumesOfMissingPool(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].put("storage-pools/fast", object{"driver": "zfs", "config": object{}}) // only this host has it
	for path, want := range map[string]int{"storage-pools/nowhere/volumes/custom": 404, "networks/nowhere/forwards": 404, "storage-pools/fast/volumes/custom": 200} {
		if code, v, _ := n.ask("GET", "/1.0/"+path+"?recursion=1", ""); code != want {
			t.Error(path, code, text(v))
		}
	}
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

// A move is reported only to those who asked for operations of its project.
func TestMoveEventsAreFiltered(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.jobs["db"] = mesh.Job{ID: "db", Text: "done", Done: true}
	n.moves = map[string]*move{"m": {id: "m", job: "db", host: "fra", project: "default", status: "Running", changed: time.Now()}}
	for query, want := range map[string]string{
		"all-projects=true":           "lifecycle operation",
		"project=default":             "lifecycle operation",
		"project=shop":                "",
		"type=operation":              "operation",
		"type=lifecycle":              "lifecycle",
		"type=logging":                "",
		"type=operation&project=shop": "",
	} {
		t.Run(query, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			c, _, err := websocket.Dial(ctx, serve(t, n)+"/1.0/events?"+query, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.CloseNow() }()
			var got []string
			for {
				_, b, err := c.Read(ctx)
				if err != nil {
					break
				}
				var e struct{ Type string }
				_ = json.Unmarshal(b, &e)
				got = append(got, e.Type)
			}
			slices.Sort(got)
			if strings.Join(got, " ") != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// The last report of a host that went away says that the move goes on, and it will say so forever.
func TestMoveFromSilentHost(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.jobs["db"] = mesh.Job{ID: "db", Text: "copying data"}
	n.moves = map[string]*move{"m": {id: "m", job: "db", host: "fra", status: "Running", changed: time.Now().Add(-moveLost - time.Second)}}
	if m := n.allMoves()[0]; m.status != "Running" {
		t.Fatal("the source host still reports the move", m)
	}
	n.offline["fra"] = true
	n.moves["m"].changed = time.Now().Add(-moveLost / 2)
	if m := n.allMoves()[0]; m.status != "Running" {
		t.Fatal("gave up too early", m)
	}
	n.moves["m"].changed = time.Now().Add(-moveLost - time.Second)
	if m := n.allMoves()[0]; m.status != "Failure" || !strings.Contains(m.err, "fra") {
		t.Fatal("still waiting for a host that is gone", m)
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

func TestListOfOneHost(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	for _, path := range []string{"storage-volumes", "warnings", "network-allocations"} {
		n.hosts[0].log, n.hosts[1].log = nil, nil
		if code, v, _ := n.ask("GET", "/1.0/"+path+"?recursion=1&target=fra", ""); code != http.StatusOK {
			t.Error(path, code, v)
		}
		if a, b := n.hosts[0].sent("GET"), n.hosts[1].sent("GET"); len(a) != 0 || len(b) != 1 {
			t.Error(path, "asked", a, b)
		}
	}
	if code, _, _ := n.ask("GET", "/1.0/storage-volumes?target=nowhere", ""); code != http.StatusNotFound {
		t.Error("an unknown host:", code)
	}
}

func TestOldAgent(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[1].Config.Handler = http.NotFoundHandler()
	if code, v, _ := n.ask("GET", "/1.0/resources?target=fra", ""); code != http.StatusBadGateway || !strings.Contains(text(v), "newer") {
		t.Fatal(code, v)
	}
}

// A copy on a host that cannot be read now would stay as it was, while the change looks complete.
// The other host may use the name for another image, or have a copy that also needs the alias.
func TestAliasWithUnknownHost(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	n.hosts[0].objects["images/abc"] = object{"fingerprint": "abc"}
	for _, path := range []string{"images/aliases/web", "images/abc"} {
		n.hosts[1].failing = path
		if code, v, _ := n.ask("POST", "/1.0/images/aliases?project=default", `{"name":"web","target":"abc"}`); code < 400 || !strings.Contains(fmt.Sprint(v), "database is locked") {
			t.Error(path, code, v)
		}
		if l := n.hosts[0].sent("POST"); len(l) != 0 {
			t.Fatal("guessed:", l)
		}
	}
}

func TestImageChangeWithUnknownCopy(t *testing.T) {
	n := newNetwork(t, "waw", "fra")
	for _, f := range n.hosts {
		f.objects["images/abc"] = object{"fingerprint": "abc", "public": false}
	}
	n.hosts[1].failing = "images/abc"
	for _, c := range [][2]string{{"DELETE", ""}, {"PUT", `{"public":true}`}} {
		if code, v, _ := n.ask(c[0], "/1.0/images/abc?project=default", c[1]); code < 400 || !strings.Contains(fmt.Sprint(v), "database is locked") {
			t.Error(c[0], code, v)
		}
	}
	if o := n.hosts[0].objects["images/abc"]; o == nil || o["public"] != false {
		t.Error("changed on one host only:", o)
	}
	if code, v, _ := n.ask("GET", "/1.0/images/abc?project=default", ""); code != http.StatusOK {
		t.Error("the copy of the other host can still be read:", code, v)
	}
}

// refusing is an Incus that can be read, but takes no change.
type refusing struct{}

func (refusing) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	if r.Method == http.MethodGet {
		reply(w, object{"config": object{}}, nil)
	} else {
		reply(w, nil, fail(http.StatusBadRequest, "unknown key"))
	}
	return w.Result(), nil
}

// The settings of Incus itself have no kind and no name, so the error has to say what it is about.
func TestCatchUpErrorNamesServerSettings(t *testing.T) {
	e := ref{}.edit(mesh.EditSet, "x")
	e.Path = []string{"config", "user.ui.title"}
	_, err := CatchUp(context.Background(), Member{ID: 2, Name: "fra", Transport: refusing{}}, []mesh.Edit{e})
	if err == nil || err.Error() != "server settings: unknown key" {
		t.Fatal(err)
	}
}
