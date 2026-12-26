// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
