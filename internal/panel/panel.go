// SPDX-License-Identifier: AGPL-3.0-or-later

// Package panel serves the agent API and the web interface after login.
package panel

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"hostweave/internal/api"
)

const (
	WebPort       = 7443
	sessionTTL    = 8 * time.Hour
	sessionCookie = "__Host-hostweave"
	loginCookie   = "__Host-hostweave-login"
	webCSP        = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; " +
		"connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

type session struct {
	name    string
	expires time.Time
}

// panel lives as long as its configuration; every change ends all sessions.
type panel struct {
	cfg      Config
	mux      *http.ServeMux
	client   *http.Client // for talking to the OIDC issuer
	srv      *http.Server
	failed   chan error
	mu       sync.Mutex
	sessions map[string]session
	provider *oidc.Provider
	incus    http.Handler // the Incus web UI and API of all hosts
	ctx      context.Context
	stop     context.CancelFunc // ends open consoles too
	certs    []Cert             // of the whole network; a change here does not end sessions
	removed  []string           // fingerprints removed from the whole network, refused even when the configuration still has them
}

func newPanel(cfg Config, cert tls.Certificate, handler, incus http.Handler) *panel {
	p := &panel{cfg: cfg, mux: http.NewServeMux(), client: &http.Client{Timeout: 10 * time.Second}, failed: make(chan error, 1), sessions: map[string]session{}, incus: incus}
	p.ctx, p.stop = context.WithCancel(context.Background())
	p.mux.HandleFunc("GET /api/session", p.session)
	p.mux.Handle("/api/", http.StripPrefix("/api", p.guard(handler)))
	p.mux.HandleFunc("GET /auth/oidc", p.login)
	p.mux.HandleFunc("GET /auth/callback", p.callback)
	p.mux.HandleFunc("POST /auth/logout", p.logout)
	p.mux.HandleFunc("/", static)
	p.srv = api.NewServer(p)
	p.srv.WriteTimeout = time.Minute
	p.srv.MaxHeaderBytes = 64 << 10
	p.srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	p.srv.TLSConfig.SessionTicketsDisabled = true // a resumed connection would not ask for a certificate added since
	asking := p.srv.TLSConfig.Clone()             // the browser offers a certificate only when asked; who checks the fingerprint
	asking.ClientAuth = tls.RequestClientCert
	asking.NextProtos = []string{"h2", "http/1.1"}
	p.srv.TLSConfig.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		if len(p.allCerts()) > 0 {
			return asking, nil
		}
		return nil, nil
	}
	return p
}

func (p *panel) allCerts() []Cert {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.DeleteFunc(slices.Concat(p.cfg.Certs, p.certs), func(c Cert) bool { return slices.Contains(p.removed, c.Fingerprint) })
}

func (p *panel) setCerts(certs []Cert, removed []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.certs, p.removed = certs, removed
}

// Server is the running panel, or nothing when it is off.
type Server struct{ cur *panel }

// Sync starts, stops and reloads the panel when its configuration changes. It lets in certs besides those from the configuration, and never those with a removed fingerprint.
func (s *Server) Sync(ip string, certs []Cert, removed []string, handler, incus http.Handler) error {
	c, err := LoadConfig()
	if s.cur != nil {
		select {
		case err := <-s.cur.failed: // the next round tries again
			s.cur.close()
			s.cur = nil
			return err
		default:
		}
		if err != nil || !reflect.DeepEqual(c, s.cur.cfg) {
			s.cur.close()
			s.cur = nil
		}
	}
	if s.cur != nil {
		s.cur.setCerts(certs, removed)
	}
	if err != nil || !c.On || s.cur != nil {
		return err
	}
	cert, err := ServerCert(ip)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", ip, WebPort))
	if err != nil {
		return err
	}
	p := newPanel(c, cert, handler, incus)
	p.setCerts(certs, removed)
	go func() { p.failed <- p.srv.ServeTLS(l, "", "") }()
	s.cur = p
	return nil
}

func (p *panel) close() {
	p.stop()
	_ = p.srv.Close()
}

func (p *panel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if forIncus(r.URL.Path) {
		p.serveIncus(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", webCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && (r.Header.Get("X-Hostweave") != "1" || !p.sameOrigin(r)) {
		http.Error(w, "request from outside the panel", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	p.mux.ServeHTTP(w, r)
}

// sameOrigin: behind a proxy the configured address counts, because Host may point at the agent itself.
func (p *panel) sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "https://"+r.Host || (p.cfg.OIDC != nil && o == p.cfg.OIDC.URL)
}

// who identifies the user. The certificate comes only from this TLS connection, never from a header.
func (p *panel) who(r *http.Request) (login, name string) {
	now := time.Now()
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		c := r.TLS.PeerCertificates[0]
		certs := p.allCerts()
		i := slices.IndexFunc(certs, func(k Cert) bool { return k.Fingerprint == Fingerprint(c) })
		if i >= 0 && now.After(c.NotBefore) && now.Before(c.NotAfter) {
			return "certificate", certs[i].Name
		}
	}
	if k, err := r.Cookie(sessionCookie); err == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		if s, ok := p.sessions[k.Value]; ok && now.Before(s.expires) {
			return "OIDC", s.name
		}
	}
	return "", ""
}

func (p *panel) guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if login, _ := p.who(r); login == "" {
			w.Header().Set("Connection", "close") // the browser is asked for a certificate only on a new one
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (p *panel) session(w http.ResponseWriter, r *http.Request) {
	hasOIDC := p.cfg.OIDC != nil
	login, name := p.who(r)
	if login == "" {
		w.Header().Set("Connection", "close")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(struct{ OIDC bool }{hasOIDC})
		return
	}
	api.Reply(w, struct {
		Login, Name string
		OIDC        bool
	}{login, name, hasOIDC}, nil)
}

func setCookie(w http.ResponseWriter, name, value string, age time.Duration, mode http.SameSite) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: int(age.Seconds()), HttpOnly: true, Secure: true, SameSite: mode}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (p *panel) logout(w http.ResponseWriter, r *http.Request) {
	if k, err := r.Cookie(sessionCookie); err == nil {
		p.mu.Lock()
		delete(p.sessions, k.Value)
		p.mu.Unlock()
	}
	setCookie(w, sessionCookie, "", 0, http.SameSiteStrictMode)
	api.Reply(w, true, nil)
}
