// SPDX-License-Identifier: AGPL-3.0-or-later

package network

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"hostweave/internal/mesh"
)

// fakeBin puts a fake shell script for a command on the PATH and returns its directory.
func fakeBin(t *testing.T, name, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir
}

func TestPeers(t *testing.T) {
	dir := fakeBin(t, "wg", `#!/bin/sh
case $1 in
show) cat "$(dirname "$0")/dump" ;;
esac
`)
	dump := "selfkey\tselfpub\t51820\t(none)\n" + // the device itself: skipped as the header
		"PKA\tsecret\t(none)\t169.254.0.2/32\t1700000000\t111\t222\t5\n" +
		"PKB\tsecret\t[2001:db8::1]:51820\t169.254.0.3/32\t0\t0\t0\t(none)\n" +
		"junk\tshort\n"
	if err := os.WriteFile(filepath.Join(dir, "dump"), []byte(dump), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Peers("wg0")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d peers: %v", len(got), got)
	}
	if p := got["PKA"]; p.pub != "PKA" || p.Endpoint != "" || p.Allowed != "169.254.0.2/32" ||
		p.keepalive != "5" || p.Rx != 111 || p.Tx != 222 || p.Handshake.Unix() != 1700000000 {
		t.Errorf("PKA: %+v", p)
	}
	if p := got["PKB"]; p.pub != "PKB" || p.Endpoint != "[2001:db8::1]:51820" || p.Allowed != "169.254.0.3/32" ||
		p.keepalive != "(none)" || !p.Handshake.IsZero() {
		t.Errorf("PKB: %+v", p)
	}
	if err := os.WriteFile(filepath.Join(dir, "wg"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Peers("wg0"); err == nil {
		t.Error("a broken wg must be reported")
	}
}

func TestEnsurePeer(t *testing.T) {
	dir := fakeBin(t, "wg", `#!/bin/sh
echo "$@" >> "$(dirname "$0")/wg.log"
`)
	log := filepath.Join(dir, "wg.log")
	fresh, stale := time.Now(), time.Now().Add(-time.Hour)
	for _, c := range []struct {
		name string
		cur  Peer
		ep   string
		want string // the one wg call, or empty for none
	}{
		{"up to date", Peer{Allowed: mesh.UnderlayIP(2) + "/32", keepalive: "5", Endpoint: "203.0.113.4:51820", Handshake: fresh}, "203.0.113.4:51820", ""},
		{"a fresh peer keeps its endpoint", Peer{Allowed: mesh.UnderlayIP(2) + "/32", keepalive: "5", Endpoint: "203.0.113.4:51820", Handshake: fresh}, "203.0.113.8:51820", ""},
		{"a silent peer follows the new address", Peer{Allowed: mesh.UnderlayIP(2) + "/32", keepalive: "5", Endpoint: "203.0.113.4:51820", Handshake: stale}, "203.0.113.8:51820",
			"set wg0 peer PUB2 endpoint 203.0.113.8:51820"},
		{"an unchanged endpoint is not set again", Peer{Allowed: mesh.UnderlayIP(2) + "/32", keepalive: "5", Endpoint: "203.0.113.8:51820", Handshake: stale}, "203.0.113.8:51820", ""},
		{"a new peer gets its address and keepalive", Peer{}, "", "set wg0 peer PUB2 allowed-ips 169.254.0.2/32 persistent-keepalive 5"},
		{"a missing keepalive is set", Peer{Allowed: mesh.UnderlayIP(2) + "/32"}, "", "set wg0 peer PUB2 persistent-keepalive 5"},
		{"a host behind NAT has no endpoint", Peer{Allowed: mesh.UnderlayIP(2) + "/32", keepalive: "5", Handshake: stale}, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			_ = os.Remove(log)
			if err := EnsurePeer(2, "PUB2", c.ep, c.cur); err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(log)
			if c.want == "" {
				if err == nil && strings.TrimSpace(string(out)) != "" {
					t.Errorf("wg was called: %s", out)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s := strings.TrimSpace(string(out)); s != c.want {
				t.Errorf("wg was called with %q, want %q", s, c.want)
			}
		})
	}
}

func TestPaths(t *testing.T) {
	for _, c := range []struct {
		name string
		out  string
		fail bool
		want map[int]int
	}{
		{"routes", `[{"dst":"100.64.0.2","dev":"gre-h2"},` +
			`{"dst":"100.64.0.3","dev":"gre-h5"},` + // to host 3 through host 5
			`{"dst":"100.64.0.4","dev":"eth0"},` + // not a mesh interface
			`{"dst":"100.96.0.9","dev":"gre-h1"},` + // a client address, not a host
			`{"dst":"100.64.0.6","dev":"wg0"},` + // not through a tunnel
			`{"dst":"100.64.0.7/32","dev":"gre-h7"}]`, false, map[int]int{2: 2, 3: 5, 7: 7}},
		{"broken json", `nonsense`, false, map[int]int{}},
		{"ip fails", "", true, map[int]int{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "exit 1\n"
			if !c.fail {
				out := filepath.Join(dir, "out")
				if err := os.WriteFile(out, []byte(c.out), 0o600); err != nil {
					t.Fatal(err)
				}
				script = "cat \"" + out + "\"\n"
			}
			if err := os.WriteFile(filepath.Join(dir, "ip"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			if got := Paths(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestObservedEndpoint(t *testing.T) {
	st := mesh.NewState()
	st.Hosts[1] = mesh.Host{ID: 1, PubKey: "k1", Endpoint: "203.0.113.1:51820"} // public
	st.Hosts[2] = mesh.Host{ID: 2, PubKey: "k2"}                                // behind NAT: what we ask about
	st.Hosts[3] = mesh.Host{ID: 3, PubKey: "k3", Endpoint: "203.0.113.3:51820"} // public
	for _, c := range []struct {
		name   string
		status map[int]mesh.Status
		want   string
	}{
		{"newest report wins", map[int]mesh.Status{
			1: {Seq: 5, Endpoints: map[int]string{2: "198.51.100.2:1"}},
			3: {Seq: 2, Endpoints: map[int]string{2: "198.51.100.9:1"}},
		}, "198.51.100.2:1"},
		{"older report ignored", map[int]mesh.Status{
			1: {Seq: 2, Endpoints: map[int]string{2: "198.51.100.2:1"}},
			3: {Seq: 5, Endpoints: map[int]string{2: "198.51.100.9:1"}},
		}, "198.51.100.9:1"},
		{"nobody reported", map[int]mesh.Status{}, ""},
		{"a host behind NAT does not report endpoints", map[int]mesh.Status{
			2: {Seq: 9, Endpoints: map[int]string{2: "198.51.100.6:1"}},
		}, ""},
		{"an empty report is not an endpoint", map[int]mesh.Status{
			1: {Seq: 9, Endpoints: map[int]string{2: ""}},
		}, ""},
	} {
		if got := observedEndpoint(2, st, c.status); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBirdConfig(t *testing.T) {
	st := mesh.NewState()
	st.Hosts[1] = mesh.Host{ID: 1, PubKey: "k1"} // this host
	st.Hosts[2] = mesh.Host{ID: 2, PubKey: "k2"}
	st.Hosts[3] = mesh.Host{ID: 3, PubKey: "k3"}
	st.Hosts[4] = mesh.Host{ID: 4, PubKey: "k4", Deleted: true}
	st.Hosts[5] = mesh.Host{ID: 5, PubKey: "k5", Pending: true} // an invite not used yet
	s := birdConfig(1, st)
	for _, want := range []string{
		"router id 100.64.0.1",
		"neighbor 100.64.0.1 port 1790 as 4200000001", // the Incus agent on this host
		`protocol bgp h2 from mesh { local 169.254.1.1 as 4200000001; neighbor 169.254.1.2 as 4200000002; interface "gre-h2"; }`,
		`protocol bgp h3 from mesh { local 169.254.1.1 as 4200000001; neighbor 169.254.1.3 as 4200000003; interface "gre-h3"; }`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("%q missing in:\n%s", want, s)
		}
	}
	for _, gone := range []string{"bgp h1 ", "bgp h4 ", "bgp h5 "} {
		if strings.Contains(s, gone) {
			t.Errorf("%smust not have a BGP session:\n%s", gone, s)
		}
	}
	if s := birdConfig(1, mesh.NewState()); strings.Contains(s, "protocol bgp h") || !strings.Contains(s, "router id 100.64.0.1") {
		t.Errorf("an empty mesh has no peer sessions:\n%s", s)
	}
}

// A locked host keeps SSH from the local network only when it is behind NAT;
// without a default route nothing is decided about the internet side.
func TestFirewallLockedEdge(t *testing.T) {
	p := mesh.Policy{Locked: []int{1}}
	if !strings.Contains(firewallRules(1, mesh.NewState(), p, `"eth0"`, true),
		"ip saddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } tcp dport 22 accept") {
		t.Error("no emergency SSH from the local network:\n", firewallRules(1, mesh.NewState(), p, `"eth0"`, true))
	}
	if strings.Contains(firewallRules(1, mesh.NewState(), p, `"eth0"`, false), "tcp dport 22 accept") {
		t.Error("SSH open on a host with a public address:\n", firewallRules(1, mesh.NewState(), p, `"eth0"`, false))
	}
	if s := firewallRules(1, mesh.NewState(), p, "", true); strings.Contains(s, "oifname") ||
		strings.Contains(s, "masquerade") || strings.Contains(s, "dport 22") {
		t.Error("without a default route nothing is decided about the internet side:\n", s)
	}
}
