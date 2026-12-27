// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api connects the agent with the commands, the panel and the agents of other hosts.
package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"hostweave/internal/mesh"
	"hostweave/internal/network"
)

const SocketPath = "/run/hostweave.sock"

type InviteResp struct{ Token, Command string }

type JoinReq struct{ Name, PubKey, Endpoint string }

type JoinResp struct {
	Secret string
	Snap   mesh.Snapshot
}

type MoveReq struct {
	Name, Project string
	From, To      int
}

var meshHTTP = &http.Client{}

// How long to wait for the agent of another host. It answers most questions from memory, but asks its Incus for access.
var (
	peerAnswer  = 5 * time.Second // a variable for tests
	trustAnswer = 40 * time.Second
)

func Peer(addr, secret, path string, in, out any) error {
	b, _ := json.Marshal(in)
	limit := peerAnswer
	if path == "/trust" {
		limit = trustAnswer
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", fmt.Sprintf("http://%s:%d%s", addr, mesh.APIPort, path), bytes.NewReader(Pack(b)))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", secret)
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := meshHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func Pack(b []byte) []byte {
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	_, _ = z.Write(b)
	_ = z.Close()
	return out.Bytes()
}

func Reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func Decode[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	const limit = 64 << 20 // also after unpacking
	var v T
	body := http.MaxBytesReader(w, r.Body, limit)
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "invalid data", http.StatusBadRequest)
			return v, false
		}
		body = http.MaxBytesReader(w, z, limit)
	}
	if err := json.NewDecoder(body).Decode(&v); err != nil {
		http.Error(w, "invalid data", http.StatusBadRequest)
		return v, false
	}
	return v, true
}

// Handle serves a request with a function that only needs its body.
func Handle[Q, R any](f func(Q) (R, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if q, ok := Decode[Q](w, r); ok {
			v, err := f(q)
			Reply(w, v, err)
		}
	}
}

func NewServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
}

// NoDeadline lifts the time limits of NewServer from a request that may last long.
func NoDeadline(w http.ResponseWriter) {
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Time{})
	_ = c.SetWriteDeadline(time.Time{})
}

// Local talks to the agent on the same host.
func Local(method, path string, in, out any) error {
	c := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", SocketPath)
	}}}
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, "http://hostweave"+path, bytes.NewReader(b))
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("agent is not responding (systemctl status hostweave): %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(resp.Body)
		return errors.New(strings.TrimSpace(string(msg)))
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type ClientReq struct {
	Action, IP, Name, User, PubKey string
	External                       bool
	Keepalive                      int
}

type CertReq struct {
	Action, Name, Fingerprint string
	Data                      []byte // DER, without the private key
}

// IssueClient creates the key locally; only the public part reaches the agent.
func IssueClient(r ClientReq) (mesh.Client, string, error) {
	var c mesh.Client
	priv, pub, err := network.GenKey()
	if err != nil {
		return c, "", err
	}
	r.PubKey = pub
	err = Local("POST", "/client", r, &c)
	return c, priv, err
}

func View() (mesh.View, error) {
	var v mesh.View
	err := Local("GET", "/view", nil, &v)
	return v, err
}
