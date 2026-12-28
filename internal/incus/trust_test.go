// SPDX-License-Identifier: AGPL-3.0-or-later

package incus_test

import (
	"net/http"
	"slices"
	"testing"

	"hostweave/internal/incus"
	"hostweave/internal/incus/incustest"
)

func TestRevokeAll(t *testing.T) {
	var deleted []string
	incustest.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := func(id, name string) map[string]any {
			return map[string]any{"id": id, "class": "token", "metadata": map[string]any{"request": map[string]any{"name": name}}}
		}
		switch {
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.Path)
			incustest.Reply(w, nil)
		case r.URL.Path == "/1.0/operations":
			incustest.Reply(w, map[string]any{"running": []any{token("t1", "hostweave-h2-100"), token("t2", "laptop")}})
		case r.URL.Path == "/1.0/certificates":
			incustest.Reply(w, []map[string]string{
				{"name": "hostweave-h2-90", "fingerprint": "aa"}, {"name": "hostweave-user-jan", "fingerprint": "bb"},
				{"name": "incus-ui", "fingerprint": "cc"}, {"name": "hostweave-home", "fingerprint": "dd"},
			})
		}
	}))
	want := []string{"/1.0/operations/t1", "/1.0/certificates/aa", "/1.0/certificates/bb"}
	if err := incus.RevokeAll(); err != nil || !slices.Equal(deleted, want) {
		t.Fatalf("got %q %v, want %q", deleted, err, want)
	}
}
