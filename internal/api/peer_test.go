// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A proxy for the internet cannot reach the other hosts.
func TestPeerIgnoresProxy(t *testing.T) {
	tr, ok := meshHTTP.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("the settings of the environment decide how to reach another host")
	}
}

// A host that joins repeats the request when the reply is lost, but not when it was refused.
func TestPeerRefused(t *testing.T) {
	for name, c := range map[string]struct {
		answer  http.HandlerFunc
		refused bool
	}{
		"refused": {func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "the invite has expired", http.StatusBadRequest)
		}, true},
		"refused, http in the name": {func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "name http-1 is already taken", http.StatusBadRequest)
		}, true},
		"no answer": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, false},
		"half of the answer": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte(`{"Secret":`))
		}, false},
	} {
		srv := httptest.NewUnstartedServer(c.answer)
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.Start()
		old := meshHTTP
		meshHTTP = &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
		}}}
		var out JoinResp
		err := Peer("127.0.0.1", "", "/join", JoinReq{}, &out)
		meshHTTP = old
		srv.Close()
		if err == nil || Refused(err) != c.refused {
			t.Errorf("%s: refused = %v, want %v: %v", name, !c.refused, c.refused, err)
		}
	}
}
