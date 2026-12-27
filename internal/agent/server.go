// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/version"
)

func remoteID(r *http.Request) int {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	for id := 1; id <= mesh.MaxHosts; id++ {
		if host == mesh.HostIP(id) || host == mesh.UnderlayIP(id) {
			return id
		}
	}
	return 0
}

// peer lets in agents only: the WireGuard key proves the source address, and the secret is checked as well.
func (a *Agent) peer(h func(int, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := remoteID(r)
		a.Lock()
		p, ok := a.State.Hosts[id]
		a.Unlock()
		if !ok || p.Deleted || p.Pending || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte(a.Local.Secret)) != 1 {
			http.Error(w, "access denied", http.StatusForbidden)
			return
		}
		h(id, w, r)
	}
}

func (a *Agent) serve() error {
	peers := http.NewServeMux()
	peers.HandleFunc("POST /join", func(w http.ResponseWriter, r *http.Request) {
		if q, ok := api.Decode[api.JoinReq](w, r); ok {
			v, err := a.join(remoteID(r), q)
			api.Reply(w, v, err)
		}
	})
	peers.HandleFunc("POST /sync", a.peer(func(_ int, w http.ResponseWriter, r *http.Request) {
		if s, ok := api.Decode[mesh.Snapshot](w, r); ok {
			a.absorb(s)
			b, _ := json.Marshal(a.Snapshot())
			w.Header().Set("Content-Encoding", "gzip") // the Go HTTP client unpacks it by itself
			_, _ = w.Write(api.Pack(b))
		}
	}))
	peers.HandleFunc("POST /move", a.peer(func(_ int, w http.ResponseWriter, r *http.Request) {
		if q, ok := api.Decode[api.MoveReq](w, r); ok {
			if q.From != a.Local.ID {
				api.Reply(w, nil, errors.New("the instance is not on this host"))
				return
			}
			j, err := a.incus.Move(q)
			api.Reply(w, j, err)
		}
	}))
	peers.HandleFunc("POST /trust", a.peer(func(id int, w http.ResponseWriter, _ *http.Request) {
		t, err := a.incus.TrustToken(id)
		api.Reply(w, t, err)
	}))
	peers.HandleFunc("POST /invite", a.peer(func(_ int, w http.ResponseWriter, _ *http.Request) {
		t, err := a.invite()
		api.Reply(w, api.InviteResp{Token: t}, err)
	}))

	proxy := incusProxy()
	peers.HandleFunc(incusPath+"/", a.peer(func(_ int, w http.ResponseWriter, r *http.Request) { proxy.ServeHTTP(w, r) }))

	loc := http.NewServeMux()
	loc.HandleFunc("GET /view", func(w http.ResponseWriter, _ *http.Request) {
		s := a.Snapshot()
		s.State.Edits = nil // may hold passwords, for example from cloud-init
		v := mesh.View{Self: a.Local.ID, State: s.State, Status: s.Status, Age: map[int]int{}}
		a.Lock()
		for id, t := range a.Seen {
			v.Age[id] = int(time.Since(t).Seconds())
		}
		a.Unlock()
		api.Reply(w, v, nil)
	})
	loc.HandleFunc("POST /invite", func(w http.ResponseWriter, _ *http.Request) {
		t, err := a.invite()
		if err != nil { // this host is behind NAT: ask the first available public one
			s := a.Snapshot()
			for _, h := range s.State.Active() {
				var v api.InviteResp
				if h.Endpoint != "" && h.ID != a.Local.ID && a.call(mesh.HostIP(h.ID), "/invite", nil, &v) == nil {
					t, err = v.Token, nil
					break
				}
			}
		}
		api.Reply(w, api.InviteResp{Token: t, Command: version.JoinCommand(t)}, err)
	})
	loc.HandleFunc("POST /move", api.Handle(a.incus.Move))
	loc.HandleFunc("POST /client", api.Handle(a.client))
	loc.HandleFunc("POST /cert", api.Handle(a.incus.Cert))
	loc.HandleFunc("POST /policy", api.Handle(a.policy))
	loc.HandleFunc("POST /remove", api.Handle(func(id int) (bool, error) { return true, a.removeHost(id) }))
	loc.HandleFunc("POST /dns", api.Handle(func(s mesh.Settings) (bool, error) { return true, a.setDNS(s) }))
	loc.HandleFunc("POST /endpoint", api.Handle(func(s string) (bool, error) { return true, a.setEndpoint(s) }))
	a.api, a.view = loc, a.clusterView()
	for _, ip := range []string{mesh.UnderlayIP(a.Local.ID), mesh.HostIP(a.Local.ID)} {
		tl, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", ip, mesh.APIPort))
		if err != nil {
			return err
		}
		go func() { log.Fatal(api.NewServer(peers).Serve(tl)) }()
	}
	// The socket comes last: a second agent fails above on the busy port and cannot take it from the first.
	_ = os.Remove(api.SocketPath)
	old := syscall.Umask(0o177) // root only from the start
	ul, err := net.Listen("unix", api.SocketPath)
	syscall.Umask(old)
	if err != nil {
		return err
	}
	go func() { log.Fatal(api.NewServer(loc).Serve(ul)) }()
	return nil
}
