// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"hostweave/internal/api"
)

// incusCSP is for the Incus web UI, which has scripts and styles inside its pages.
const incusCSP = "frame-ancestors 'none'; object-src 'none'; base-uri 'self'"

const loginCheck = 10 * time.Second

// forIncus reports a request for the Incus web UI or API; the rest belongs to the panel.
func forIncus(path string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	return first == "ui" || first == "1.0" || first == "documentation"
}

// serveIncus lets logged-in people into the web UI of all hosts. It has no limits on size and time.
func (p *panel) serveIncus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", incusCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if login, _ := p.who(r); login == "" {
		if r.Method == http.MethodGet && !strings.HasPrefix(r.URL.Path, "/1.0") {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		incusError(w, "login required")
		return
	}
	// A websocket is a GET that browsers send to other sites together with cookies and certificates.
	reads := (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.Header.Get("Upgrade") == ""
	if !reads && !p.sameOrigin(r) {
		incusError(w, "request from outside the panel")
		return
	}
	api.NoDeadline(w)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(p.ctx, cancel)()
	go func() { // an open console must not outlive the login
		t := time.NewTicker(loginCheck)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if login, _ := p.who(r); login == "" {
					cancel()
				}
			}
		}
	}()
	p.incus.ServeHTTP(w, r.WithContext(ctx))
}

func incusError(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": text, "error_code": http.StatusForbidden})
}
