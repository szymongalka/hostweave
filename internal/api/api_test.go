// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hostweave/internal/mesh"
)

func TestDecodePacked(t *testing.T) {
	try := func(body []byte) (string, bool) {
		r := httptest.NewRequest("POST", "/sync", bytes.NewReader(body))
		r.Header.Set("Content-Encoding", "gzip")
		return Decode[string](httptest.NewRecorder(), r)
	}
	if s, ok := try(Pack([]byte(`"abc"`))); !ok || s != "abc" {
		t.Fatal(s, ok)
	}
	if _, ok := try([]byte(`"abc"`)); ok {
		t.Fatal("accepted data that is not compressed")
	}
}

// The other host asks its Incus before it answers this one, which may take a while.
func TestTrustMayTakeLonger(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		Reply(w, "token", nil)
	}))
	defer srv.Close()
	old := meshHTTP
	defer func() { meshHTTP = old }()
	meshHTTP = &http.Client{Timeout: 50 * time.Millisecond, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}}}
	var out string
	if err := Peer("100.64.0.2", "", "/sync", nil, &out); err == nil {
		t.Fatal("waited too long for a host that does not answer")
	}
	if err := Peer("100.64.0.2", "", "/trust", nil, &out); err != nil || out != "token" {
		t.Fatal(out, err)
	}
}

// The agent has saved the client, but its answer is lost. The key is nowhere else, so it must reach the user.
func TestIssueClientWithoutAnswer(t *testing.T) {
	dir, err := os.MkdirTemp("", "hw") // t.TempDir is too long for a socket path on macOS
	if err != nil {
		t.Fatal(err)
	}
	old := SocketPath
	SocketPath = filepath.Join(dir, "s")
	t.Cleanup(func() { SocketPath = old; _ = os.RemoveAll(dir) })
	l, err := net.Listen("unix", SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	refuse, silent := false, false
	askAgain = time.Millisecond
	t.Cleanup(func() { askAgain = 2 * time.Second })
	v := mesh.View{State: mesh.NewState()}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/view" {
			if silent { // still starting
				silent = false
				panic(http.ErrAbortHandler)
			}
			Reply(w, v, nil)
			return
		}
		if refuse {
			Reply(w, nil, errors.New("client exists"))
			return
		}
		var q ClientReq
		_ = json.NewDecoder(r.Body).Decode(&q)
		v.State.Clients["100.96.0.5"] = mesh.Client{IP: "100.96.0.5", Name: q.Name, User: q.User, PubKey: q.PubKey}
		silent = true
		panic(http.ErrAbortHandler) // closes the connection
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	c, key, err := IssueClient(ClientReq{Action: "add", Name: "laptop", User: "jan"})
	if err != nil || c.IP != "100.96.0.5" || key == "" {
		t.Fatal(c, err)
	}
	refuse = true
	if _, _, err := IssueClient(ClientReq{Action: "add", Name: "laptop", User: "jan"}); err == nil || !strings.Contains(err.Error(), "client exists") {
		t.Fatal(err)
	}
}
