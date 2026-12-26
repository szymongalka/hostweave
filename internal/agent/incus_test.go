// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
)

// fakeIncus answers on a socket in place of the local Incus.
func fakeIncus(t *testing.T, h http.Handler) {
	t.Helper()
	dir, err := os.MkdirTemp("", "hw") // t.TempDir is too long for a socket path on macOS
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(l) }()
	old := incus.SocketPath
	incus.SocketPath = l.Addr().String()
	t.Cleanup(func() {
		_ = srv.Close()
		incus.SocketPath = old
		_ = os.RemoveAll(dir)
	})
}

func incusReply(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "sync", "metadata": v})
}

func TestHungIncusDoesNotStopTheAgent(t *testing.T) {
	a := testAgent(t)
	a.seen = map[int]time.Time{}
	a.insts = []mesh.Instance{{Name: "db"}}
	asked, answer, done := make(chan struct{}, 9), make(chan struct{}), make(chan struct{})
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked <- struct{}{}
		<-answer
		incusReply(w, []any{})
	}))
	go func() { a.syncIncus(); close(done) }()
	<-asked

	alive := make(chan struct{})
	go func() { a.publish(); a.settle(); a.news(); close(alive) }()
	select {
	case <-alive:
	case <-time.After(5 * time.Second):
		t.Fatal("the agent waits for Incus")
	}
	if in := a.snapshot().Status[1].Instances; len(in) != 1 {
		t.Fatal("instances disappeared while Incus was silent", in)
	}

	close(answer)
	<-done
	if a.publish(); len(a.snapshot().Status[1].Instances) != 0 {
		t.Fatal("the new list was not published")
	}
	select {
	case <-a.kick:
	default:
		t.Fatal("a changed list should be reported at once")
	}
}

func TestStartDoesNotWaitForever(t *testing.T) {
	start := time.Now()
	waitUpTo(10*time.Millisecond, make(chan struct{}))
	done := make(chan struct{})
	close(done)
	waitUpTo(time.Minute, done)
	if time.Since(start) > 5*time.Second {
		t.Fatal("waited too long")
	}
}

func TestRemovedHostLosesIncus(t *testing.T) {
	a := testAgent(t)
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey, Deleted: true}
	a.state.Hosts[21] = mesh.Host{ID: 21, Name: "home", PubKey: testKey}
	token := func(id, class, name string) map[string]any {
		return map[string]any{"id": id, "class": class, "metadata": map[string]any{"request": map[string]any{"name": name}}}
	}
	var deleted []string
	fail := true
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE" && fail:
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": "busy", "error_code": 500})
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path)
			incusReply(w, nil)
		case r.URL.Path == "/1.0/operations":
			incusReply(w, map[string]any{"running": []any{
				token("t1", "token", "hostweave-h2-100"), token("t2", "token", "hostweave-h21-100"), token("t3", "token", "laptop"),
				map[string]any{"id": "t4", "class": "task", "metadata": nil},
			}})
		case r.URL.Path == "/1.0/certificates":
			incusReply(w, []map[string]string{
				{"name": "hostweave-h2-90", "fingerprint": "aa"}, {"name": "hostweave-h21-90", "fingerprint": "bb"}, {"name": "incus-ui", "fingerprint": "cc"},
			})
		}
	}))
	a.revokeTrust()
	if a.errs["incus-trust"] == "" || a.revoked != 0 {
		t.Fatal("a failure must be reported and tried again")
	}
	fail = false
	a.revokeTrust()
	if !slices.Equal(deleted, []string{"/1.0/operations/t1", "/1.0/certificates/aa"}) || a.errs["incus-trust"] != "" || a.revoked != 1 {
		t.Fatal(deleted, a.errs)
	}
}

// A host that joined again still trusts the others from the first time, and Incus adds no certificate twice.
func TestTrustIsGivenAgain(t *testing.T) {
	a := testAgent(t)
	var deleted []string
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path)
			incusReply(w, nil)
		case r.URL.Path == "/1.0/operations":
			incusReply(w, map[string]any{})
		default:
			incusReply(w, []map[string]string{{"name": "hostweave-h2-90", "fingerprint": "aa"}, {"name": "hostweave-h21-90", "fingerprint": "bb"}})
		}
	}))
	fakeCommand(t, "echo token\n")
	if token, err := a.trustToken(2); err != nil || token != "token" || !slices.Equal(deleted, []string{"/1.0/certificates/aa"}) {
		t.Fatal(token, err, deleted)
	}
}

func TestAddressFilter(t *testing.T) {
	a := testAgent(t)
	a.seen = map[int]time.Time{}
	inst := func(name, mac, ip, current string, extra map[string]string) map[string]any {
		eth0 := map[string]string{"type": "nic", "network": mesh.NetMain, "hwaddr": mac, "ipv4.address": ip}
		for k, v := range extra {
			eth0[k] = v
		}
		in := map[string]any{"name": name, "project": "default", "status": "Running", "last_used_at": "2026-12-01T10:00:00Z", "expanded_devices": map[string]any{"eth0": eth0}}
		if current == "" {
			in["status"] = "Stopped"
		}
		if current != "" {
			in["state"] = map[string]any{"network": map[string]any{"eth0": map[string]any{
				"hwaddr": mac, "addresses": []map[string]string{{"address": current}}}}}
		}
		return in
	}
	list := []map[string]any{
		inst("new", "02:00:00:00:00:01", "", "", nil),
		inst("running", "02:00:00:00:00:02", "100.80.0.2", "100.80.0.2", nil),
		inst("restart", "02:00:00:00:00:03", "100.80.0.3", "100.80.0.33", nil),
		inst("router", "02:00:00:00:00:04", "100.80.0.4", "100.80.0.4", map[string]string{incus.FilterKey: "false"}),
		inst("vlan", "02:00:00:00:00:05", "100.80.0.5", "100.80.0.5", map[string]string{"vlan": "7"}),
		inst("starting", "02:00:00:00:00:06", "", "", nil), // it is just getting an address from DHCP
		inst("created", "02:00:00:00:00:07", "", "", nil),  // a change now would block its first start
	}
	list[6]["last_used_at"] = "1970-01-01T00:00:00Z"
	list[5]["status"] = "Running"
	eth0 := func(in map[string]any) map[string]string {
		return in["expanded_devices"].(map[string]any)["eth0"].(map[string]string)
	}
	writes := 0
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/1.0/instances" {
			incusReply(w, list)
			return
		}
		in := list[slices.IndexFunc(list, func(in map[string]any) bool { return "/1.0/instances/"+in["name"].(string) == r.URL.Path })]
		if r.Method == "PATCH" {
			writes++
			var q struct{ Devices map[string]map[string]string }
			_ = json.NewDecoder(r.Body).Decode(&q)
			in["expanded_devices"].(map[string]any)["eth0"] = q.Devices["eth0"]
		}
		incusReply(w, in)
	}))
	a.addresses()
	for i, want := range []string{"true", "true", "", "false", "", "", ""} {
		if got := eth0(list[i])[incus.FilterKey]; got != want {
			t.Errorf("%s: filter %q, want %q", list[i]["name"], got, want)
		}
	}
	if eth0(list[0])["ipv4.address"] == "" || eth0(list[1])["ipv4.address"] != "100.80.0.2" {
		t.Error("the filter lost the address")
	}
	if eth0(list[5])["ipv4.address"] != "" || a.state.LeaseOf("02:00:00:00:00:06", mesh.NetMain) != "" {
		t.Error("an address was assigned before the instance got one from DHCP")
	}
	if eth0(list[6])["ipv4.address"] != "" || a.state.LeaseOf("02:00:00:00:00:07", mesh.NetMain) != "" {
		t.Error("an address was assigned before the first start")
	}
	before := writes
	if a.addresses(); writes != before {
		t.Error("the second round changed something again")
	}
	// seen as stopped while it was being created, it already has an address assigned that Incus has not accepted
	a.state.Leases["100.80.0.6"] = mesh.Lease{IP: "100.80.0.6", Key: "02:00:00:00:00:06", Name: "starting", Project: "default", Host: 1}
	if a.addresses(); eth0(list[5])["ipv4.address"] != "" || a.state.LeaseOf("02:00:00:00:00:06", mesh.NetMain) != "100.80.0.6" {
		t.Error("a running instance got another address than the one from DHCP", eth0(list[5]))
	}
	list[5] = inst("starting", "02:00:00:00:00:06", "", "100.80.0.66", nil)
	a.addresses()
	if d := eth0(list[5]); d["ipv4.address"] != "100.80.0.66" {
		t.Error("the address from DHCP was not kept", d)
	}
	if !a.state.Leases["100.80.0.6"].Deleted {
		t.Error("the address that was never used stays taken")
	}
	a.addresses() // the list is read again only now
	if d := eth0(list[5]); d[incus.FilterKey] != "true" {
		t.Error("no filter after the instance got its address", d)
	}
}
