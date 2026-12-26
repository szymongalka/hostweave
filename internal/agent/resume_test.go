// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

// fakeCommand puts a script in place of the incus program and returns a function reading the starts it was asked for.
func fakeCommand(t *testing.T, script string) (starts func() string) {
	t.Helper()
	dir := t.TempDir()
	logFile := filepath.Join(dir, "log")
	body := "#!/bin/sh\nlog='" + logFile + "'\n" + script
	if err := os.WriteFile(filepath.Join(dir, "incus"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return func() string { b, _ := os.ReadFile(logFile); return strings.TrimSpace(string(b)) }
}

func brokenMove(t *testing.T) (*Agent, moving) {
	t.Helper()
	a := testAgent(t)
	a.status[1] = mesh.Status{Seq: 1}
	a.state.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey}
	m := moving{Project: "default", Name: "db", To: 2}
	if err := a.setMoving(m, true); err != nil {
		t.Fatal(err)
	}
	a.broken = map[moving]time.Time{m: {}}
	return a, m
}

func savedMoves(t *testing.T) []moving {
	t.Helper()
	var out []moving
	if err := system.ReadJSON(movesFile, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

const logStart = `[ "$1" != start ] || echo "$2" >>"$log"
`

func TestInterruptedMoveStartsHere(t *testing.T) {
	a, _ := brokenMove(t)
	starts := fakeCommand(t, "[ ! -e \"$log.busy\" ] || { echo busy >&2; exit 1; }\n"+logStart)
	busy := filepath.Join(strings.Split(os.Getenv("PATH"), ":")[0], "log.busy")
	stopped := []mesh.Instance{{Name: "db", Project: "default", Status: "Stopped"}}

	_ = os.WriteFile(busy, nil, 0o600)
	if a.resumeMoves(stopped) == nil || len(savedMoves(t)) != 1 {
		t.Fatal("a failed start must be reported and tried again")
	}
	_ = os.Remove(busy)
	if err := a.resumeMoves(stopped); err != nil || starts() != "db" || len(savedMoves(t)) != 0 || len(a.broken) != 0 {
		t.Fatal(err, starts(), a.broken)
	}
	if len(a.jobs) != 1 || !a.jobs[0].Error || !a.jobs[0].Done {
		t.Fatal("the user does not know that the move failed", a.jobs)
	}
	if _ = a.resumeMoves(stopped); starts() != "db" {
		t.Fatal("started an instance that the user stopped later")
	}
}

func TestInterruptedMoveStartsThere(t *testing.T) {
	a, _ := brokenMove(t)
	starts := fakeCommand(t, `[ "$1" != query ] || echo '{"status": "Stopped"}'
`+logStart)
	if err := a.resumeMoves([]mesh.Instance{}); err != nil || starts() != "hostweave-h2:db" || len(savedMoves(t)) != 0 {
		t.Fatal(err, starts())
	}
}

func TestInterruptedStopStillRuns(t *testing.T) {
	a, m := brokenMove(t)
	starts := fakeCommand(t, logStart)
	running := []mesh.Instance{{Name: "db", Project: "default", Status: "Running"}}
	if _ = a.resumeMoves(running); len(a.broken) != 1 {
		t.Fatal("Incus may still be stopping the instance")
	}
	a.broken[m] = time.Now().Add(-stopSettles - time.Second)
	if _ = a.resumeMoves(running); len(a.broken) != 0 || starts() != "" || len(a.jobs) != 0 {
		t.Fatal("a running instance needs nothing", a.broken, starts())
	}
}

func TestInterruptedMoveGivesUp(t *testing.T) {
	a, m := brokenMove(t)
	fakeCommand(t, `case $2 in *instances/*) echo "not found" >&2; exit 1 ;; esac
`)
	if a.resumeMoves([]mesh.Instance{}) == nil || len(a.broken) != 1 {
		t.Fatal("gave up too early")
	}
	a.broken[m] = time.Now().Add(-resumeLimit - time.Second)
	if err := a.resumeMoves([]mesh.Instance{}); err != nil || len(a.broken) != 0 || len(a.jobs) != 1 {
		t.Fatal("still looking for a deleted instance", err)
	}
}

// doMove leaves the entry only when the agent ends in the middle.
func TestMoveIsSavedWhileStopped(t *testing.T) {
	a := testAgent(t)
	a.status[1] = mesh.Status{Seq: 1}
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		incusReply(w, []map[string]any{{"name": "db", "project": "default", "status": "Running"}})
	}))
	saved := filepath.Join(system.StateDir, movesFile)
	starts := fakeCommand(t, `[ "$1" != stop ] || cp "`+saved+`" "$log.saved"
[ "$1" != move ] || exit 1
`+logStart)
	err := a.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {})
	if err == nil || starts() != "db" {
		t.Fatal("a failed copy should start the instance again", err, starts())
	}
	b, _ := os.ReadFile(filepath.Join(strings.Split(os.Getenv("PATH"), ":")[0], "log.saved"))
	if !strings.Contains(string(b), `"db"`) || len(savedMoves(t)) != 0 {
		t.Fatalf("saved while stopped: %s, after: %v", b, savedMoves(t))
	}
}

// The copy fails and Incus refuses to start the instance again at once.
func TestFailedStartIsRepeated(t *testing.T) {
	a := testAgent(t)
	a.status[1] = mesh.Status{Seq: 1}
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		incusReply(w, []map[string]any{{"name": "db", "project": "default", "status": "Running"}})
	}))
	starts := fakeCommand(t, `[ "$1" != move ] || exit 1
[ "$1" != start ] || [ -e "$log.up" ] || { touch "$log.up"; exit 1; }
`+logStart)
	if a.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {}) == nil || starts() != "" {
		t.Fatal("the first start should fail")
	}
	if len(savedMoves(t)) != 1 {
		t.Fatal("nobody remembers that the instance should run")
	}
	if err := a.resumeMoves([]mesh.Instance{{Name: "db", Project: "default", Status: "Stopped"}}); err != nil || starts() != "db" || len(savedMoves(t)) != 0 {
		t.Fatal(err, starts())
	}
}

// An instance gets its address with the first start, so there is nothing to wait for before it.
func TestMoveBeforeFirstStart(t *testing.T) {
	a := testAgent(t)
	a.status[1] = mesh.Status{Seq: 1}
	used := "1970-01-01T00:00:00Z"
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		incusReply(w, []map[string]any{{"name": "db", "project": "default", "status": "Stopped", "last_used_at": used,
			"expanded_devices": map[string]any{"eth0": map[string]string{"type": "nic", "network": mesh.NetMain, "hwaddr": "02:00:00:00:00:01"}}}})
	}))
	fakeCommand(t, "")
	move := func() error {
		return a.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {})
	}
	if err := move(); err != nil {
		t.Fatal(err)
	}
	if used = "2026-12-01T10:00:00Z"; move() == nil {
		t.Fatal("moved without a pinned address")
	}
}
