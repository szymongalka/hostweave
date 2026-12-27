// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/cluster"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
)

// incusPath is where agents pass each other's requests to their Incus.
const incusPath = "/incus"

var peerIncus = &http.Transport{
	DialContext:     (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	IdleConnTimeout: 30 * time.Second, // shorter than on the server, so that it does not close a connection just taken
}

// remoteIncus sends requests for Incus through the agent of another host.
type remoteIncus struct{ addr, secret string }

func (t remoteIncus) RoundTrip(r *http.Request) (*http.Response, error) {
	u, err := url.Parse("http://" + t.addr + incusPath + r.URL.RequestURI())
	if err != nil {
		return nil, err
	}
	r = r.Clone(r.Context())
	r.URL, r.Host = u, ""
	r.Header.Set("Authorization", t.secret)
	return peerIncus.RoundTrip(r)
}

// incusProxy serves the local Incus to the agents of other hosts.
func incusProxy() http.Handler {
	p := &httputil.ReverseProxy{
		Transport:     incus.Local,
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", "incus", "incus"
			p.Out.Header.Del("Authorization")
		},
	}
	return http.StripPrefix(incusPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.NoDeadline(w)
		p.ServeHTTP(w, r)
	}))
}

// clusterView shows all hosts to the Incus web UI as one cluster.
func (a *Agent) clusterView() *cluster.Server {
	return &cluster.Server{
		Members: a.clusterMembers,
		Move: func(name, project string, from, to int) (mesh.Job, error) {
			return a.incus.Move(api.MoveReq{Name: name, Project: project, From: from, To: to})
		},
		Job: func(id string) (mesh.Job, bool) {
			a.Lock()
			defer a.Unlock()
			for _, st := range a.Status {
				if i := slices.IndexFunc(st.Jobs, func(j mesh.Job) bool { return j.ID == id }); i >= 0 {
					return st.Jobs[i], true
				}
			}
			return mesh.Job{}, false
		},
		Record: a.incus.Record,
		Missed: func() []mesh.Edit {
			a.Lock()
			defer a.Unlock()
			return a.State.Missed(0)
		},
	}
}

func (a *Agent) clusterMembers() []cluster.Member {
	a.Lock()
	defer a.Unlock()
	var out []cluster.Member
	for _, h := range a.State.Active() {
		m := cluster.Member{ID: h.ID, Name: h.Name, URL: fmt.Sprintf("https://%s:8443", mesh.HostIP(h.ID)), Instances: a.Status[h.ID].Instances}
		if h.ID == a.Local.ID {
			m.Online, m.Transport = true, incus.Local
			out = slices.Insert(out, 0, m)
			continue
		}
		t, ok := a.Seen[h.ID]
		m.Online = ok && time.Since(t) <= mesh.Silence
		m.Transport = remoteIncus{fmt.Sprintf("%s:%d", mesh.HostIP(h.ID), mesh.APIPort), a.Local.Secret}
		out = append(out, m)
	}
	return out
}
