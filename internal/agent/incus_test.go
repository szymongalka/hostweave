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
