// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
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
	oldTransport, oldAnswer := meshHTTP.Transport, peerAnswer
	defer func() { meshHTTP.Transport, peerAnswer = oldTransport, oldAnswer }()
	meshHTTP.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}}
	peerAnswer = 50 * time.Millisecond
	var out string
	if err := Peer("100.64.0.2", "", "/sync", nil, &out); err == nil {
		t.Fatal("waited too long for a host that does not answer")
	}
	if err := Peer("100.64.0.2", "", "/trust", nil, &out); err != nil || out != "token" {
		t.Fatal(out, err)
	}
}
