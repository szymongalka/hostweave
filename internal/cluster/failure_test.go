// SPDX-License-Identifier: AGPL-3.0-or-later

package cluster

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// flaky is a host that fails in the middle of a change. All its fields are used under the lock.
type flaky struct {
	*fakeIncus
	mu     *sync.Mutex
	gone   *bool  // no longer answers
	before bool   // goes away when it gets a change, without making it
	after  bool   // makes the change, but its answer is lost
	wrote  func() // called after every change that a host has made
}

func (f flaky) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	change := r.Method != http.MethodGet
	if change && f.before {
		*f.gone = true
	}
	gone := *f.gone
	f.mu.Unlock()
	if gone {
		return nil, errors.New("connection refused")
	}
	resp, err := f.fakeIncus.RoundTrip(r)
	if change {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.after {
			*f.gone = true
			if err == nil {
				_ = resp.Body.Close()
			}
			return nil, errors.New("connection reset")
		}
		if f.wrote != nil {
			f.wrote()
		}
	}
	return resp, err
}

// describe tells what a host has under both names.
func (f *fakeIncus) describe(kind string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, name := range []string{"web", "www"} {
		if o := f.objects[kind+"/"+name]; o != nil {
			out = append(out, fmt.Sprintf("%s=%v", name, o["description"]))
		}
	}
	return strings.Join(out, " ")
}

// Whatever goes wrong during a change, in the end all hosts have the same, and it is what the answer said:
// the new definition after a success and the old one after an error.
func TestEveryChangeSurvivesEveryFailure(t *testing.T) {
	const old = "web=old"
	changes := []struct{ name, method, path, body, was, want string }{
		{"create", "POST", "", `{"name":"web","description":"new","config":{}}`, "", "web=new"},
		{"edit", "PUT", "/web", `{"description":"new","config":{}}`, old, "web=new"},
		{"patch", "PATCH", "/web", `{"description":"new"}`, old, "web=new"},
		{"rename", "POST", "/web", `{"name":"www"}`, old, "www=old"},
		{"delete", "DELETE", "/web", "", old, ""},
	}
	failures := []string{"none", "offline", "refuses", "dies before the change", "dies after the change", "browser closed"}
	for _, kind := range []string{"profiles", "networks", "projects", "storage-pools"} {
		for _, c := range changes {
			if c.name == "rename" && kind == "storage-pools" { // Incus does not rename them
				continue
			}
			for _, failure := range failures {
				for victim := 2; victim <= 3; victim++ { // the first host is the one with the panel
					t.Run(fmt.Sprintf("%s/%s/%s/%d", kind, c.name, failure, victim), func(t *testing.T) {
						t.Parallel()
						n := newNetwork(t, "waw", "fra", "krk")
						if c.was != "" {
							for _, f := range n.hosts {
								f.put(kind+"/web", object{"description": "old", "config": object{}, "managed": true, "used_by": []any{}})
							}
						}
						ctx, leave := context.WithCancel(context.Background())
						defer leave()
						bad := n.hosts[victim-1]
						var mu sync.Mutex
						gone := false
						switch failure {
						case "offline":
							n.offline[bad.name] = true
						case "refuses":
							bad.broken = kind
						}
						members := n.Members
						n.Members = func() []Member {
							out := members()
							for i, f := range n.hosts {
								x := flaky{fakeIncus: f, mu: &mu, gone: new(bool)}
								if f == bad {
									x.gone, x.before, x.after = &gone, failure == "dies before the change", failure == "dies after the change"
								}
								if failure == "browser closed" {
									x.wrote = leave
								}
								out[i].Transport = x
							}
							return out
						}
						w := httptest.NewRecorder()
						r := httptest.NewRequest(c.method, "/1.0/"+kind+c.path+"?project=default", strings.NewReader(c.body)).WithContext(ctx)
						r.Header.Set("Content-Type", "application/json")
						n.ServeHTTP(w, r)

						// The obstacle is gone and the host catches up, as its agent does.
						bad.broken = ""
						n.Members = members
						if err := n.back(victim); err != nil {
							t.Error("catching up:", err)
						}
						want := c.was
						if w.Code == http.StatusOK {
							want = c.want
						}
						for _, f := range n.hosts {
							if kind == "storage-pools" && c.name == "delete" && failure == "refuses" && f != bad {
								continue // a removed pool cannot be restored; the answer names the hosts without it
							}
							if c.name == "rename" && failure == "dies after the change" && f == bad {
								continue // nobody knows whether it has the new name; new names are not kept for later
							}
							if got := f.describe(kind); got != want {
								t.Errorf("%s has %q, want %q after the answer %d %s", f.name, got, want, w.Code, strings.TrimSpace(w.Body.String()))
							}
						}
						if failure == "none" && w.Code != http.StatusOK || failure == "refuses" && w.Code == http.StatusOK {
							t.Error("answer", w.Code, w.Body)
						}
					})
				}
			}
		}
	}
}
