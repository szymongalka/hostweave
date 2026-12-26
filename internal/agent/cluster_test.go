// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostweave/internal/incus"
	"hostweave/internal/mesh"
)

// A request for another host goes through its agent to its Incus unchanged, without the secret of the network.
func TestRemoteIncus(t *testing.T) {
	dir, err := os.MkdirTemp("", "hw") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	old := incus.SocketPath
	incus.SocketPath = filepath.Join(dir, "s")
	t.Cleanup(func() { incus.SocketPath = old })
	l, err := net.Listen("unix", incus.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization")+string(b))
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	peer := httptest.NewServer(incusProxy())
	t.Cleanup(peer.Close)

	r := httptest.NewRequest("POST", "http://incus/1.0/instances/a%2Fb/state?project=x", strings.NewReader("body"))
	resp, err := remoteIncus{strings.TrimPrefix(peer.URL, "http://"), "secret"}.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); string(b) != "POST /1.0/instances/a%2Fb/state?project=x body" {
		t.Fatal(string(b))
	}
}

func TestClusterMembers(t *testing.T) {
	a := testAgent(t)
	a.Local.ID = 2
	a.seen = map[int]time.Time{1: time.Now(), 3: time.Now().Add(-time.Hour)}
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "fra"}
	a.state.Hosts[3] = mesh.Host{ID: 3, Name: "hel"}
	a.state.Hosts[4] = mesh.Host{ID: 4, Name: "gone", Deleted: true}
	got := ""
	for _, m := range a.clusterMembers() {
		got += m.Name + map[bool]string{true: "+ ", false: "- "}[m.Online]
	}
	if got != "fra+ waw+ hel- " { // this host first
		t.Fatal(got)
	}
}

// A host that comes back makes the missed changes in its own Incus and tells the others that they are done.
func TestCatchUp(t *testing.T) {
	a := testAgent(t)
	e := mesh.Edit{Host: a.Local.ID, Op: mesh.EditSet, Kind: "profiles", Project: "default", Name: "web", Path: []string{"config", "limits.cpu"}, Value: json.RawMessage(`"2"`)}
	other := e
	other.Host = 3
	if err := a.record([]mesh.Edit{e, other}); err != nil {
		t.Fatal(err)
	}
	put, broken := "", true
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			put = r.URL.RequestURI() + " " + string(b)
		}
		if broken {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": "database is locked"})
			return
		}
		incusReply(w, map[string]any{"config": map[string]any{"limits.memory": "1GiB"}})
	}))
	if err := a.catchUp(); err == nil || len(a.state.Missed(a.Local.ID)) != 1 {
		t.Fatal("a failed change was not kept", err)
	}
	broken = false
	if err := a.catchUp(); err != nil || put != `/1.0/profiles/web?project=default {"config":{"limits.cpu":"2","limits.memory":"1GiB"}}` {
		t.Fatal(err, put)
	}
	if left := a.state.Missed(0); len(left) != 1 || left[0].Host != 3 {
		t.Fatal(left)
	}
	if !strings.Contains(a.saved, `"Done":true`) {
		t.Fatal("not saved for the other hosts")
	}
}
