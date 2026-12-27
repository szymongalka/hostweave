// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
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
	a.Seen = map[int]time.Time{1: time.Now(), 3: time.Now().Add(-time.Hour)}
	a.State.Hosts[2] = mesh.Host{ID: 2, Name: "fra"}
	a.State.Hosts[3] = mesh.Host{ID: 3, Name: "hel"}
	a.State.Hosts[4] = mesh.Host{ID: 4, Name: "gone", Deleted: true}
	got := ""
	for _, m := range a.clusterMembers() {
		got += m.Name + map[bool]string{true: "+ ", false: "- "}[m.Online]
	}
	if got != "fra+ waw+ hel- " { // this host first
		t.Fatal(got)
	}
}
