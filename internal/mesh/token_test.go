// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"net/netip"
	"strings"
	"testing"
)

func TestNormEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"":                          "",
		"203.0.113.5":               "203.0.113.5:51820",
		"203.0.113.5:7":             "203.0.113.5:7",
		"2001:db8::1":               "[2001:db8::1]:51820",
		"[2001:db8::1]:7":           "[2001:db8::1]:7",
		"::ffff:203.0.113.5":        "203.0.113.5:51820",
		"[::ffff:203.0.113.5]:7":    "203.0.113.5:7",
		"192.168.1.5":               "192.168.1.5:51820", // enough for hosts in one local network
		"Waw.Example.com":           "waw.example.com:51820",
		"waw.example.com:7":         "waw.example.com:7",
		"xn--zebys-0eb.example.com": "xn--zebys-0eb.example.com:51820",
	} {
		got, err := NormEndpoint(in)
		if err != nil || got != want {
			t.Errorf("%q: got %q %v, want %q", in, got, err, want)
		}
		if ValidPeer(testKey, got) != nil {
			t.Errorf("%q is not accepted from another host", got)
		}
		if name := strings.Contains(want, "example.com"); IsName(got) != name {
			t.Errorf("%q: a name: %v", got, !name)
		}
	}
	for _, in := range []string{"waw", "none", "203.0.113", "203.0.113.500", "203.0.113.5:0", "waw.example.com:", "waw.example.com:0", "waw.example.com:70000",
		"waw.example.com:7:8", "-x.example.com", "a b.example.com", "waw.example.com\nPostUp = id", "https://waw.example.com", "2001:db8::1:x",
		"0.0.0.0", "127.0.0.1", "127.0.0.1:51820", "::1", "[::]:51820", "224.0.0.1", "255.255.255.255", "169.254.1.1", "fe80::1", "fe80::1%eth0", "[fe80::1%eth0]:7", "2001:db8::1%eth0"} {
		if got, err := NormEndpoint(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
	for _, ep := range []string{"203.0.113.5", "waw.example.com", "WAW.example.com:7", "waw.example.com:07"} {
		if ValidPeer(testKey, ep) == nil {
			t.Errorf("%q accepted from another host", ep)
		}
	}
}

// hostweave status shows such addresses, but they work only once the hosts are connected.
func TestEndpointInsideNetwork(t *testing.T) {
	for _, in := range []string{"100.64.0.1", "100.64.0.1:51820", "100.80.0.5", "100.127.255.254", "172.16.0.1", "::ffff:100.64.0.1"} {
		if got, err := NormEndpoint(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		} else if !strings.Contains(err.Error(), "inside the Hostweave network") {
			t.Errorf("%q: the error does not say what is wrong: %v", in, err)
		}
	}
	for _, in := range []string{"100.63.255.255", "100.128.0.1", "172.17.0.1"} {
		if _, err := NormEndpoint(in); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
}

func TestIsPublic(t *testing.T) {
	for ip, want := range map[string]bool{"203.0.113.5": true, "2001:db8::1": true, "::ffff:203.0.113.5": true, "100.63.0.1": true,
		"100.64.0.1": false, "100.127.255.1": false, "::ffff:100.64.0.1": false, "10.0.0.1": false, "172.31.0.1": false, "192.168.1.1": false,
		"169.254.1.1": false, "127.0.0.1": false, "fe80::1": false, "fd00::1": false} {
		if IsPublic(netip.MustParseAddr(ip)) != want {
			t.Errorf("%s: want %v", ip, want)
		}
	}
	if IsPublic(netip.Addr{}) {
		t.Error("no address is not public")
	}
}

// The message has to help also when the letters are right.
func TestNameErrorTellsTheRules(t *testing.T) {
	c := Client{IP: "100.96.0.5", Name: "-phone", User: "jan"}
	for _, err := range []error{ValidClient(c), validCertName("office-"), validCertName(strings.Repeat("a", 33))} {
		if err == nil || !strings.Contains(err.Error(), "32") || !strings.Contains(err.Error(), "start and end") {
			t.Error(err)
		}
	}
}
