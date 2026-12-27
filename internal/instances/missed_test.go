// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"hostweave/internal/incus/incustest"
	"hostweave/internal/mesh"
)

// A host that comes back makes the missed changes in its own Incus and tells the others that they are done.
func TestCatchUp(t *testing.T) {
	k := testKeeper(t)
	e := mesh.Edit{Host: k.Self, Op: mesh.EditSet, Kind: "profiles", Project: "default", Name: "web", Path: []string{"config", "limits.cpu"}, Value: json.RawMessage(`"2"`)}
	other := e
	other.Host = 3
	if err := k.Record([]mesh.Edit{e, other}); err != nil {
		t.Fatal(err)
	}
	put, broken := "", true
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			b, _ := io.ReadAll(r.Body)
			put = r.URL.RequestURI() + " " + string(b)
		}
		if broken {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": "database is locked"})
			return
		}
		incustest.Reply(w, map[string]any{"config": map[string]any{"limits.memory": "1GiB"}})
	}))
	if err := k.catchUp(); err == nil || len(k.State.Missed(k.Self)) != 1 {
		t.Fatal("a failed change was not kept", err)
	}
	broken = false
	if err := k.catchUp(); err != nil || put != `/1.0/profiles/web?project=default {"config":{"limits.cpu":"2","limits.memory":"1GiB"}}` {
		t.Fatal(err, put)
	}
	if left := k.State.Missed(0); len(left) != 1 || left[0].Host != 3 {
		t.Fatal(left)
	}
	if !strings.Contains(k.Saved(), `"Done":true`) {
		t.Fatal("not saved for the other hosts")
	}
}
