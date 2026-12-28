// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hostweave/internal/incus/incustest"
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

// serveInstance answers like an Incus with one instance, in a list and alone.
func serveInstance(t *testing.T, in func() map[string]any) {
	t.Helper()
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/1.0/instances" {
			incustest.Reply(w, []any{in()})
		} else {
			incustest.Reply(w, in())
		}
	}))
}

func brokenMove(t *testing.T) (*Keeper, moving) {
	t.Helper()
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	k.State.Hosts[2] = mesh.Host{ID: 2, Name: "krk", PubKey: testKey}
	m := moving{Project: "default", Name: "db", To: 2}
	if err := k.setMoving(m, true); err != nil {
		t.Fatal(err)
	}
	k.broken = map[moving]time.Time{m: {}}
	return k, m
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
	k, _ := brokenMove(t)
	starts := fakeCommand(t, "[ ! -e \"$log.busy\" ] || { echo busy >&2; exit 1; }\n"+logStart)
	busy := filepath.Join(strings.Split(os.Getenv("PATH"), ":")[0], "log.busy")
	stopped := []mesh.Instance{{Name: "db", Project: "default", Status: "Stopped"}}

	_ = os.WriteFile(busy, nil, 0o600)
	if k.resumeMoves(stopped) == nil || len(savedMoves(t)) != 1 {
		t.Fatal("a failed start must be reported and tried again")
	}
	_ = os.Remove(busy)
	if err := k.resumeMoves(stopped); err != nil || starts() != "db" || len(savedMoves(t)) != 0 || len(k.broken) != 0 {
		t.Fatal(err, starts(), k.broken)
	}
	if len(k.jobs) != 1 || !k.jobs[0].Error || !k.jobs[0].Done {
		t.Fatal("the user does not know that the move failed", k.jobs)
	}
	if _ = k.resumeMoves(stopped); starts() != "db" {
		t.Fatal("started an instance that the user stopped later")
	}
}

func TestInterruptedMoveStartsThere(t *testing.T) {
	k, _ := brokenMove(t)
	starts := fakeCommand(t, `[ "$1" != query ] || echo '{"status": "Stopped"}'
`+logStart)
	if err := k.resumeMoves([]mesh.Instance{}); err != nil || starts() != "hostweave-h2:db" || len(savedMoves(t)) != 0 {
		t.Fatal(err, starts())
	}
}

// Incus deletes an ephemeral instance as soon as it stops.
func TestRunningEphemeralIsNotMoved(t *testing.T) {
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		incustest.Reply(w, []map[string]any{{"name": "db", "project": "default", "status": "Running", "ephemeral": true}})
	}))
	commands := fakeCommand(t, `echo "$1" >>"$log"
`)
	err := k.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {})
	if err == nil || commands() != "" {
		t.Fatal("this would delete the instance:", commands())
	}
}

func TestInterruptedStopStillRuns(t *testing.T) {
	k, m := brokenMove(t)
	starts := fakeCommand(t, logStart)
	running := []mesh.Instance{{Name: "db", Project: "default", Status: "Running"}}
	if _ = k.resumeMoves(running); len(k.broken) != 1 {
		t.Fatal("Incus may still be stopping the instance")
	}
	k.broken[m] = time.Now().Add(-stopSettles - time.Second)
	if _ = k.resumeMoves(running); len(k.broken) != 0 || starts() != "" || len(k.jobs) != 0 {
		t.Fatal("a running instance needs nothing", k.broken, starts())
	}
}

// "Not responding" sends the user to look at the network, so it must not stand for an error of the other Incus.
func TestWhyThereIsNoAccess(t *testing.T) {
	k := testKeeper(t)
	fakeCommand(t, "exit 1\n")
	for _, c := range []struct {
		err    error
		silent bool
	}{
		{errors.New("Incus on this host: database is locked"), false},
		{&url.Error{Op: "Post", URL: "http://100.64.0.2:7946/trust", Err: os.ErrDeadlineExceeded}, true},
	} {
		k.call = func(int, string, any, any) error { return c.err }
		err := k.ensureRemote("hostweave-h2", 2)
		if err == nil || !errors.Is(err, c.err) || strings.Contains(err.Error(), "not responding") != c.silent {
			t.Errorf("%v: %v", c.err, err)
		}
	}
}

func TestInterruptedMoveGivesUp(t *testing.T) {
	k, m := brokenMove(t)
	fakeCommand(t, `case $2 in *instances/*) echo "not found" >&2; exit 1 ;; esac
`)
	if k.resumeMoves([]mesh.Instance{}) == nil || len(k.broken) != 1 {
		t.Fatal("gave up too early")
	}
	k.broken[m] = time.Now().Add(-resumeLimit - time.Second)
	if err := k.resumeMoves([]mesh.Instance{}); err != nil || len(k.broken) != 0 || len(k.jobs) != 1 {
		t.Fatal("still looking for a deleted instance", err)
	}
}

// Incus would try to move its memory as well, which needs a separate setup on both hosts.
func TestPausedInstanceIsNotMoved(t *testing.T) {
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		incustest.Reply(w, []map[string]any{{"name": "db", "project": "default", "status": "Frozen"}})
	}))
	commands := fakeCommand(t, `[ "$1" != move ] || echo "$1" >>"$log"
`)
	err := k.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "paused") || commands() != "" {
		t.Fatal(err, commands())
	}
}

// doMove leaves the entry only when the agent ends in the middle.
func TestMoveIsSavedWhileStopped(t *testing.T) {
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	serveInstance(t, func() map[string]any { return map[string]any{"name": "db", "project": "default", "status": "Running"} })
	saved := filepath.Join(system.StateDir, movesFile)
	starts := fakeCommand(t, `[ "$1" != stop ] || cp "`+saved+`" "$log.saved"
[ "$1" != move ] || exit 1
`+logStart)
	err := k.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {})
	if err == nil || starts() != "db" {
		t.Fatal("a failed copy should start the instance again", err, starts())
	}
	b, _ := os.ReadFile(filepath.Join(strings.Split(os.Getenv("PATH"), ":")[0], "log.saved"))
	if !strings.Contains(string(b), `"db"`) || len(savedMoves(t)) != 0 {
		t.Fatalf("saved while stopped: %s, after: %v", b, savedMoves(t))
	}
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

// The guest does not stop in time, but may still do so later. Then somebody has to start it again.
func TestLateStopIsWatched(t *testing.T) {
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	serveInstance(t, func() map[string]any { return map[string]any{"name": "db", "project": "default", "status": "Running"} })
	starts := fakeCommand(t, `[ "$1" != stop ] || exit 1
`+logStart)
	if k.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {}) == nil {
		t.Fatal("the instance did not stop")
	}
	if err := k.resumeMoves([]mesh.Instance{{Name: "db", Project: "default", Status: "Stopped"}}); err != nil || starts() != "db" {
		t.Fatal("left stopped for good", err, starts())
	}
}

// The copy fails and Incus refuses to start the instance again at once.
func TestFailedStartIsRepeated(t *testing.T) {
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	serveInstance(t, func() map[string]any { return map[string]any{"name": "db", "project": "default", "status": "Running"} })
	starts := fakeCommand(t, `[ "$1" != move ] || exit 1
[ "$1" != start ] || [ -e "$log.up" ] || { touch "$log.up"; exit 1; }
`+logStart)
	if k.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {}) == nil || starts() != "" {
		t.Fatal("the first start should fail")
	}
	if len(savedMoves(t)) != 1 {
		t.Fatal("nobody remembers that the instance should run")
	}
	if err := k.resumeMoves([]mesh.Instance{{Name: "db", Project: "default", Status: "Stopped"}}); err != nil || starts() != "db" || len(savedMoves(t)) != 0 {
		t.Fatal(err, starts())
	}
}

// What the new host lacks is found while the instance still runs.
func TestMoveNeeds(t *testing.T) {
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	db := map[string]any{"name": "db", "project": "shop", "status": "Running", "profiles": []string{"default", "big"}, "expanded_devices": map[string]any{
		"eth0": map[string]string{"type": "nic", "network": mesh.NetMain, "ipv4.address": "100.80.0.5"},
		"eth1": map[string]string{"type": "nic", "nictype": "macvlan", "parent": "enp5s0"},
		"lan":  map[string]string{"type": "nic", "network": "lan0"},
		"root": map[string]string{"type": "disk", "path": "/", "pool": "fast"},
		"data": map[string]string{"type": "disk", "path": "/srv", "pool": "slow", "source": "shop-data/2026"},
		"logs": map[string]string{"type": "disk", "path": "/logs", "source": "/var/log/shop"},
	}}
	serveInstance(t, func() map[string]any { return db })
	for _, c := range []struct{ missing, want string }{
		{"/projects/shop", "host krk has no project shop"},
		{"/profiles/big?project=shop", "host krk has no profile big"},
		{"/networks/lan0?project=shop", "host krk has no network lan0, which device lan uses"},
		{"/networks/enp5s0?project=default", "host krk has no network enp5s0, which device eth1 uses"},
		{"/storage-pools/slow/volumes/custom/shop-data?project=shop", "volume shop-data"},
	} {
		commands := fakeCommand(t, `case $1$2 in query*`+c.missing+`) echo "Error: not found" >&2; exit 1 ;; esac
[ "$1" = query ] || echo "$1" >>"$log"
`)
		err := k.doMove(mesh.Instance{Name: "db", Project: "shop"}, mesh.Host{ID: 2, Name: "krk"}, func(string) {})
		if err == nil || !strings.Contains(err.Error(), c.want) || commands() != "" {
			t.Fatalf("got %v, want %q; commands: %q", err, c.want, commands())
		}
	}
}

// An instance gets its address with the first start, so there is nothing to wait for before it.
func TestMoveBeforeFirstStart(t *testing.T) {
	k := testKeeper(t)
	k.Status[1] = mesh.Status{Seq: 1}
	status := "Stopped"
	serveInstance(t, func() map[string]any {
		return map[string]any{"name": "db", "project": "default", "status": status,
			"expanded_devices": map[string]any{"eth0": map[string]string{"type": "nic", "network": mesh.NetMain, "hwaddr": "02:00:00:00:00:01"}}}
	})
	fakeCommand(t, "")
	move := func() error {
		return k.doMove(mesh.Instance{Name: "db", Project: "default"}, mesh.Host{ID: 2}, func(string) {})
	}
	if err := move(); err != nil {
		t.Fatal(err)
	}
	if status = "Running"; move() == nil {
		t.Fatal("moved a running instance without a pinned address")
	}
}

// The instance runs on the new host in the end, so its move must not stay on the list as failed.
func TestLateStartEndsTheMove(t *testing.T) {
	k, _ := brokenMove(t)
	started := time.Now().Add(-time.Minute).Unix()
	k.setJob(mesh.Job{ID: "default/db@1", Text: "db → krk: error: moved, but could not start: no memory", Started: started, Done: true, Error: true})
	k.setJob(mesh.Job{ID: "default/web@2", Text: "web → krk: error: disk full", Started: started, Done: true, Error: true})
	fakeCommand(t, `[ "$1" != query ] || echo '{"status":"Stopped"}'
`)
	if err := k.resumeMoves(nil); err != nil {
		t.Fatal(err)
	}
	if j := k.jobs[0]; j.Error || !j.Done || !strings.HasPrefix(j.Text, "db → krk: done in ") {
		t.Error("the instance runs, but the move is shown as", j)
	}
	if j := k.jobs[1]; !j.Error {
		t.Error("the move of another instance has changed:", j)
	}
}
