// SPDX-License-Identifier: AGPL-3.0-or-later

// Package api łączy agenta z poleceniami, panelem i agentami innych hostów.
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

type InviteResp struct{ Token string }

type JoinReq struct{ Name, PubKey, Endpoint string }

type JoinResp struct {
	Secret string
	Snap   mesh.Snapshot
}

type MoveReq struct {
	Name, Project string
	From, To      int
}

var meshHTTP = &http.Client{Timeout: 5 * time.Second}

func Peer(addr, secret, path string, in, out any) error {
	b, _ := json.Marshal(in)
	req, err := http.NewRequest("POST", fmt.Sprintf("http://%s:%d%s", addr, mesh.APIPort, path), bytes.NewReader(Pack(b)))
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
	const limit = 64 << 20 // także po rozpakowaniu
	var v T
	body := http.MaxBytesReader(w, r.Body, limit)
	if r.Header.Get("Content-Encoding") == "gzip" {
		z, err := gzip.NewReader(body)
		if err != nil {
			http.Error(w, "nieprawidłowe dane", http.StatusBadRequest)
			return v, false
		}
		body = http.MaxBytesReader(w, z, limit)
	}
	if err := json.NewDecoder(body).Decode(&v); err != nil {
		http.Error(w, "nieprawidłowe dane", http.StatusBadRequest)
		return v, false
	}
	return v, true
}

// Handle obsługuje żądanie funkcją, której wystarcza jego treść.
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

// Local rozmawia z agentem na tym samym hoście.
func Local(method, path string, in, out any) error {
	c := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", SocketPath)
	}}}
	b, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, "http://hostweave"+path, bytes.NewReader(b))
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("agent nie odpowiada (systemctl status hostweave): %w", err)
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

// IssueClient tworzy klucz lokalnie; do agenta trafia tylko część publiczna.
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
