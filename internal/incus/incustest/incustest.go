// SPDX-License-Identifier: AGPL-3.0-or-later

// Package incustest stands in for the local Incus in tests.
package incustest

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"hostweave/internal/incus"
)

// dir is short, because t.TempDir is too long for a socket path on macOS.
var dir = filepath.Join(os.TempDir(), fmt.Sprintf("hw%d", os.Getpid()))

// The path is set once: a connection that http opens in advance may still read it when the test has ended.
func init() { incus.SocketPath = filepath.Join(dir, "s") }

// Serve answers on a socket in place of the local Incus.
func Serve(t *testing.T, h http.Handler) {
	t.Helper()
	_ = os.RemoveAll(dir)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", incus.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	srv.SetKeepAlivesEnabled(false) // the next test must not get a connection to this server
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() {
		_ = srv.Close()
		_ = os.RemoveAll(dir)
	})
}

func Reply(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "sync", "metadata": v})
}
