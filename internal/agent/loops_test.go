// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"hostweave/internal/incus/incustest"
)

func TestHungIncusDoesNotStopTheAgent(t *testing.T) {
	a := testAgent(t)
	asked, answer, done := make(chan struct{}, 9), make(chan struct{}), make(chan struct{})
	var hangs atomic.Bool
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !hangs.Load() {
			incustest.Reply(w, []map[string]any{{"name": "db", "project": "default", "status": "Stopped"}})
			return
		}
		asked <- struct{}{}
		<-answer
		incustest.Reply(w, []any{})
	}))
	a.incus.Sync()
	<-a.Kick
	hangs.Store(true)
	go func() { a.incus.Sync(); close(done) }()
	<-asked

	alive := make(chan struct{})
	go func() { a.publish(); a.settle(); a.news(); close(alive) }()
	select {
	case <-alive:
	case <-time.After(5 * time.Second):
		t.Fatal("the agent waits for Incus")
	}
	if in := a.Snapshot().Status[1].Instances; len(in) != 1 {
		t.Fatal("instances disappeared while Incus was silent", in)
	}

	close(answer)
	<-done
	if a.publish(); len(a.Snapshot().Status[1].Instances) != 0 {
		t.Fatal("the new list was not published")
	}
	select {
	case <-a.Kick:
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
