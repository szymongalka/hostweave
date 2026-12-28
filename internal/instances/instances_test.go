// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"hostweave/internal/incus"
	"hostweave/internal/incus/incustest"
	"hostweave/internal/mesh"
	"hostweave/internal/registry"
	"hostweave/internal/system"
)

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func testKeeper(t *testing.T) *Keeper {
	t.Helper()
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
	k := New(registry.New(1), func(int, string, any, any) error { return errors.New("no other hosts in this test") })
	k.State.Hosts[1] = mesh.Host{ID: 1, Name: "waw", PubKey: testKey, Endpoint: "203.0.113.5:51820", Updated: 1}
	return k
}

// The same MAC on two separate bridges is legal. Each NIC has its own address.
func TestSameMACOnTwoNetworks(t *testing.T) {
	k := testKeeper(t)
	nics := []mesh.Nic{{Device: "eth0", Network: "net0", MAC: "10:66:6a:00:00:01", IP: "100.80.0.5"}, {Device: "eth1", Network: "pub0", MAC: "10:66:6a:00:00:01", IP: "172.16.5.5"}}
	if mesh.PoolOf(nics[0].IP) != "net0" || mesh.PoolOf(nics[1].IP) != "pub0" {
		t.Fatal(mesh.Pools)
	}
	for range 2 {
		k.assign([]mesh.Instance{{Name: "web", Project: "default", Status: "Running", Nics: slices.Clone(nics)}})
		for _, n := range nics {
			if l, ok := k.State.Leases[n.IP]; !ok || l.Deleted {
				t.Error("released although in use:", n.IP)
			}
		}
	}
	k.assign([]mesh.Instance{{Name: "web", Project: "default", Status: "Running", Nics: slices.Clone(nics[:1])}})
	if k.State.Leases[nics[0].IP].Deleted || !k.State.Leases[nics[1].IP].Deleted {
		t.Error("the address of a removed NIC is still taken", k.State.Leases)
	}
}

// "none" is a setting of Incus: this NIC is to have no IPv4 address.
func TestNicWithoutAddress(t *testing.T) {
	k := testKeeper(t)
	const mac = "02:00:00:00:00:01"
	k.State.Leases["100.80.0.5"] = mesh.Lease{IP: "100.80.0.5", Key: mac, Name: "db", Project: "default", Host: 1, Updated: 1}
	changed := false
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if changed = changed || r.Method != "GET"; changed {
			incustest.Reply(w, nil)
			return
		}
		db := map[string]any{"name": "db", "project": "default", "status": "Stopped", "expanded_devices": map[string]any{
			"eth0": map[string]string{"type": "nic", "network": mesh.NetMain, "hwaddr": mac, "ipv4.address": "none", "security.ipv4_filtering": "true"}}}
		if r.URL.Path == "/1.0/instances" {
			incustest.Reply(w, []any{db})
		} else {
			incustest.Reply(w, db)
		}
	}))
	k.addresses()
	if changed {
		t.Error("replaced the setting of the user with an address")
	}
	if !k.State.Leases["100.80.0.5"].Deleted {
		t.Error("the address the NIC had before is still taken")
	}
}

func TestBugDoesNotStopTheLoop(t *testing.T) {
	k := testKeeper(t)
	k.guarded(func() { k.State.Leases = nil; k.State.Leases["100.80.0.5"] = mesh.Lease{} })
	if !strings.Contains(k.Err("instances"), "nil map") {
		t.Fatal("not reported", k.Err("instances"))
	}
	k.guarded(func() {})
	if k.Err("instances") != "" {
		t.Fatal("still reported")
	}
}

func TestRemovedHostLosesIncus(t *testing.T) {
	k := testKeeper(t)
	k.State.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey, Deleted: true}
	k.State.Hosts[21] = mesh.Host{ID: 21, Name: "home", PubKey: testKey}
	token := func(id, class, name string) map[string]any {
		return map[string]any{"id": id, "class": class, "metadata": map[string]any{"request": map[string]any{"name": name}}}
	}
	var deleted []string
	fail := true
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE" && fail:
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": "busy", "error_code": 500})
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path)
			incustest.Reply(w, nil)
		case r.URL.Path == "/1.0/operations":
			incustest.Reply(w, map[string]any{"running": []any{
				token("t1", "token", "hostweave-h2-100"), token("t2", "token", "hostweave-h21-100"), token("t3", "token", "laptop"),
				map[string]any{"id": "t4", "class": "task", "metadata": nil},
			}})
		case r.URL.Path == "/1.0/certificates":
			incustest.Reply(w, []map[string]string{
				{"name": "hostweave-h2-90", "fingerprint": "aa"}, {"name": "hostweave-h21-90", "fingerprint": "bb"}, {"name": "incus-ui", "fingerprint": "cc"},
			})
		}
	}))
	k.revokeTrust()
	if k.Err("incus-trust") == "" || k.revoked != 0 {
		t.Fatal("a failure must be reported and tried again")
	}
	fail = false
	k.revokeTrust()
	if !slices.Equal(deleted, []string{"/1.0/operations/t1", "/1.0/certificates/aa"}) || k.Err("incus-trust") != "" || k.revoked != 1 {
		t.Fatal(deleted)
	}
}

// A host that joined again still trusts the others from the first time, and Incus adds no certificate twice.
func TestTrustIsGivenAgain(t *testing.T) {
	k := testKeeper(t)
	var deleted []string
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path)
			incustest.Reply(w, nil)
		case r.URL.Path == "/1.0/operations":
			incustest.Reply(w, map[string]any{})
		default:
			incustest.Reply(w, []map[string]string{{"name": "hostweave-h2-90", "fingerprint": "aa"}, {"name": "hostweave-h21-90", "fingerprint": "bb"}})
		}
	}))
	fakeCommand(t, "echo token\n")
	if token, err := k.TrustToken(2); err != nil || token != "token" || !slices.Equal(deleted, []string{"/1.0/certificates/aa"}) {
		t.Fatal(token, err, deleted)
	}
}

func TestAddressFilter(t *testing.T) {
	k := testKeeper(t)
	inst := func(name, mac, ip, current string, extra map[string]string) map[string]any {
		eth0 := map[string]string{"type": "nic", "network": mesh.NetMain, "hwaddr": mac, "ipv4.address": ip}
		for k, v := range extra {
			eth0[k] = v
		}
		in := map[string]any{"name": name, "project": "default", "status": "Running", "expanded_devices": map[string]any{"eth0": eth0}}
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
		inst("stopped", "02:00:00:00:00:01", "100.80.0.1", "", nil),
		inst("running", "02:00:00:00:00:02", "100.80.0.2", "100.80.0.2", nil),
		inst("restart", "02:00:00:00:00:03", "100.80.0.3", "100.80.0.33", nil),
		inst("router", "02:00:00:00:00:04", "100.80.0.4", "100.80.0.4", map[string]string{incus.FilterKey: "false"}),
		inst("vlan", "02:00:00:00:00:05", "100.80.0.5", "100.80.0.5", map[string]string{"vlan": "7"}),
		inst("starting", "02:00:00:00:00:06", "", "", nil), // it is just getting an address from DHCP
		inst("created", "02:00:00:00:00:07", "", "", nil),  // a change now would block its first start, or it is starting already
	}
	list[5]["status"] = "Running"
	eth0 := func(in map[string]any) map[string]string {
		return in["expanded_devices"].(map[string]any)["eth0"].(map[string]string)
	}
	writes := 0
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/1.0/instances" {
			incustest.Reply(w, list)
			return
		}
		in := list[slices.IndexFunc(list, func(in map[string]any) bool { return "/1.0/instances/"+in["name"].(string) == r.URL.Path })]
		if r.Method == "PATCH" {
			writes++
			var q struct{ Devices map[string]map[string]string }
			_ = json.NewDecoder(r.Body).Decode(&q)
			in["expanded_devices"].(map[string]any)["eth0"] = q.Devices["eth0"]
		}
		incustest.Reply(w, in)
	}))
	k.addresses()
	for i, want := range []string{"true", "true", "", "false", "", "", ""} {
		if got := eth0(list[i])[incus.FilterKey]; got != want {
			t.Errorf("%s: filter %q, want %q", list[i]["name"], got, want)
		}
	}
	if eth0(list[0])["ipv4.address"] != "100.80.0.1" || eth0(list[1])["ipv4.address"] != "100.80.0.2" {
		t.Error("the filter lost the address")
	}
	if eth0(list[5])["ipv4.address"] != "" || k.State.LeaseOf("02:00:00:00:00:06", mesh.NetMain) != "" {
		t.Error("an address was assigned before the instance got one from DHCP")
	}
	if eth0(list[6])["ipv4.address"] != "" || k.State.LeaseOf("02:00:00:00:00:07", mesh.NetMain) != "" {
		t.Error("an address was assigned before the first start")
	}
	before := writes
	if k.addresses(); writes != before {
		t.Error("the second round changed something again")
	}
	// seen as stopped while it was being created, it already has an address assigned that Incus has not accepted
	k.State.Leases["100.80.0.6"] = mesh.Lease{IP: "100.80.0.6", Key: "02:00:00:00:00:06", Name: "starting", Project: "default", Host: 1}
	if k.addresses(); eth0(list[5])["ipv4.address"] != "" || k.State.LeaseOf("02:00:00:00:00:06", mesh.NetMain) != "100.80.0.6" {
		t.Error("a running instance got another address than the one from DHCP", eth0(list[5]))
	}
	list[5] = inst("starting", "02:00:00:00:00:06", "", "100.80.0.66", nil)
	k.addresses()
	if d := eth0(list[5]); d["ipv4.address"] != "100.80.0.66" {
		t.Error("the address from DHCP was not kept", d)
	}
	if !k.State.Leases["100.80.0.6"].Deleted {
		t.Error("the address that was never used stays taken")
	}
	k.addresses() // the list is read again only now
	if d := eth0(list[5]); d[incus.FilterKey] != "true" {
		t.Error("no filter after the instance got its address", d)
	}
}

// Copying a large instance takes hours, and its result must stay for the user to see.
func TestLongMoveKeepsResult(t *testing.T) {
	k := testKeeper(t)
	now := time.Now().Unix()
	k.setJob(mesh.Job{ID: "long", Started: now - 7200, Done: true})
	k.setJob(mesh.Job{ID: "running", Started: now - 7200})
	k.jobs = append(k.jobs, mesh.Job{ID: "old", Started: now - 9000, Ended: now - 3700, Done: true})
	var st mesh.Status
	k.Report(&st)
	if len(st.Jobs) != 2 || st.Jobs[0].ID != "long" || st.Jobs[1].ID != "running" {
		t.Fatal(st.Jobs)
	}
	if end := st.Jobs[0].Finished(); end < now {
		t.Fatal("finished", now-end, "s ago")
	}
	if (mesh.Job{Started: 5}).Finished() != 5 {
		t.Fatal("a job from an older version has only its start")
	}
}
