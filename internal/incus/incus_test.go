// SPDX-License-Identifier: AGPL-3.0-or-later

package incus_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"hostweave/internal/incus"
	"hostweave/internal/incus/incustest"
	"hostweave/internal/mesh"
)

func TestOperation(t *testing.T) {
	var result map[string]any
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PATCH" {
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "async", "operation": "/1.0/operations/1"})
			return
		}
		incustest.Reply(w, result)
	}))
	for _, c := range []struct {
		code      int
		err, want string
	}{
		{200, "", ""},
		{400, "disk full", "incus: operation failed: disk full"},
		{103, "", "still running"}, // the wait ended before the operation
	} {
		result = map[string]any{"status_code": c.code, "err": c.err}
		err := incus.Call("PATCH", "/1.0/instances/db", nil, nil)
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%d: got %v, want %q", c.code, err, c.want)
		}
	}
}

// The default profile gets a network card together with the network. Later it belongs to the user, who may remove the card.
func TestDefaultProfileIsLeftAlone(t *testing.T) {
	networks := map[string]bool{}
	var nics, failures int
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/1.0/networks/")
		switch {
		case r.URL.Path == "/1.0/networks":
			var in struct{ Name string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			networks[in.Name] = true
		case name != r.URL.Path && r.Method == "DELETE":
			delete(networks, name)
		case name != r.URL.Path && !networks[name]:
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error_code": 404})
			return
		case r.URL.Path == "/1.0/profiles/default" && r.Method == "PATCH" && failures > 0:
			failures--
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error_code": 500, "error": "busy"})
			return
		case r.URL.Path == "/1.0/profiles/default" && r.Method == "PATCH":
			nics++
		}
		incustest.Reply(w, map[string]any{})
	}))
	ensure := func() error { return incus.EnsureNetworks(1, mesh.Settings{}) }
	failures = 1
	if ensure() == nil {
		t.Error("the failure is not reported")
	}
	if err := ensure(); err != nil || nics != 1 {
		t.Errorf("new network: %d cards added, want 1; %v", nics, err)
	}
	if err := ensure(); err != nil || nics != 1 {
		t.Errorf("the card removed by the user is back; %v", err)
	}
}

// The networks are created one after another. When another one fails, the card must not be forgotten for ever.
func TestCardWhenOtherNetworkFails(t *testing.T) {
	networks := map[string]bool{}
	cards, broken := 0, true
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/1.0/networks/")
		switch {
		case r.URL.Path == "/1.0/networks":
			var in struct{ Name string }
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Name != mesh.NetMain && broken {
				_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error_code": 400, "error": "the interface exists"})
				return
			}
			networks[in.Name] = true
		case name != r.URL.Path && !networks[name]:
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error_code": 404})
			return
		case r.URL.Path == "/1.0/profiles/default" && r.Method == "PATCH":
			cards++
		}
		incustest.Reply(w, map[string]any{})
	}))
	for range 50 { // the order of the networks is random
		if err := incus.EnsureNetworks(1, mesh.Settings{}); err == nil {
			t.Fatal("the failure is not reported")
		}
	}
	broken = false
	if err := incus.EnsureNetworks(1, mesh.Settings{}); err != nil || cards != 1 {
		t.Fatalf("%d cards added, want 1; %v", cards, err)
	}
}
