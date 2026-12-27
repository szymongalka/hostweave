// SPDX-License-Identifier: AGPL-3.0-or-later

// Package incustest stands in for the local Incus in tests.
package incustest

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"hostweave/internal/incus"
)

// Serve answers on a socket in place of the local Incus.
func Serve(t *testing.T, h http.Handler) {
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

func Reply(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "sync", "metadata": v})
}
