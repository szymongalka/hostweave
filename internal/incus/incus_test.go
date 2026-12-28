// SPDX-License-Identifier: AGPL-3.0-or-later

package incus_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"hostweave/internal/incus"
	"hostweave/internal/incus/incustest"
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
