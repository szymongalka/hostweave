// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Wzorzec obejmuje web/dist, a bez zbudowanego panelu samo web/index.html, więc go build zawsze działa.
//
//go:embed all:web/[di]*
var webFiles embed.FS

const (
	webPort       = 7443
	sessionTTL    = 8 * time.Hour
	sessionCookie = "__Host-hostweave"
	loginCookie   = "__Host-hostweave-login"
	webCSP        = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; " +
		"connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
)

// webConfig to ustawienia panelu na tym hoście; nie są replikowane.
type webConfig struct {
	On    bool
	Certs []webCert
	OIDC  *webOIDC
}

type webCert struct{ Name, Fingerprint string }

type webOIDC struct {
	Issuer, ClientID, Secret string
	User                     string // jedyny wpuszczany: sub albo potwierdzony e-mail
	URL                      string // adres, pod którym panel widzi przeglądarka
}

func (c webConfig) valid() error {
	if c.OIDC == nil {
		return nil
	}
	if u, err := url.Parse(c.OIDC.Issuer); err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("wystawca OIDC musi mieć adres https")
	}
	if u, err := webOrigin(c.OIDC.URL); err != nil || u != c.OIDC.URL {
		return errors.New("adres panelu podaj bez ścieżki, np. https://panel.example.com")
	}
	if c.OIDC.ClientID == "" || c.OIDC.User == "" {
		return errors.New("OIDC wymaga --client-id i --user")
	}
	return nil
}

// webOrigin zapisuje adres panelu tak, jak przeglądarka podaje go w nagłówku Origin.
func webOrigin(s string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(s, "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" || "https://"+u.Host != strings.TrimSuffix(s, "/") {
		return "", errors.New("nieprawidłowy adres panelu")
	}
	return "https://" + strings.ToLower(strings.TrimSuffix(u.Host, ":443")), nil
}

func loadWeb() (webConfig, error) {
	var c webConfig
	if err := readJSON("web.json", &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	return c, c.valid()
}

func fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// serverCert wczytuje certyfikat panelu, a gdy go nie ma lub nie pasuje do adresu, tworzy nowy.
func serverCert(ip string) (tls.Certificate, error) {
	path := filepath.Join(stateDir, "web.pem")
	if b, err := os.ReadFile(path); err == nil {
		c, err := tls.X509KeyPair(b, b)
		if err == nil && c.Leaf.VerifyHostname(ip) == nil && time.Now().Before(c.Leaf.NotAfter) {
			return c, nil
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	t := &x509.Certificate{
		Subject:               pkix.Name{CommonName: "Hostweave " + ip},
		IPAddresses:           []net.IP{net.ParseIP(ip)},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, err
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	b := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})...)
	if err := writeFile(path, b, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(b, b)
}

type session struct {
	name    string
	expires time.Time
}

// panel żyje tak długo, jak jego konfiguracja; każda jej zmiana kończy wszystkie sesje.
type panel struct {
	cfg      webConfig
	mux      *http.ServeMux
	client   *http.Client // do rozmów z wystawcą OIDC
	srv      *http.Server
	failed   chan error
	mu       sync.Mutex
	sessions map[string]session
	provider *oidc.Provider
}

func newPanel(cfg webConfig, cert tls.Certificate, api http.Handler) *panel {
	p := &panel{cfg: cfg, mux: http.NewServeMux(), client: &http.Client{Timeout: 10 * time.Second}, failed: make(chan error, 1), sessions: map[string]session{}}
	p.mux.HandleFunc("GET /api/session", p.session)
	p.mux.Handle("/api/", http.StripPrefix("/api", p.guard(api)))
	p.mux.HandleFunc("GET /auth/oidc", p.login)
	p.mux.HandleFunc("GET /auth/callback", p.callback)
	p.mux.HandleFunc("POST /auth/logout", p.logout)
	p.mux.HandleFunc("/", static)
	p.srv = newServer(p)
	p.srv.WriteTimeout = time.Minute
	p.srv.MaxHeaderBytes = 64 << 10
	p.srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	if len(cfg.Certs) > 0 { // bez tego przeglądarka nie pyta o certyfikat; odcisk sprawdza who
		p.srv.TLSConfig.ClientAuth = tls.RequestClientCert
	}
	return p
}

// webServer to działający panel albo nic, gdy jest wyłączony.
type webServer struct{ cur *panel }

// sync włącza, wyłącza i odświeża panel po zmianie konfiguracji.
func (s *webServer) sync(ip string, api http.Handler) error {
	c, err := loadWeb()
	if s.cur != nil {
		select {
		case err := <-s.cur.failed: // następny obieg spróbuje od nowa
			_ = s.cur.srv.Close()
			s.cur = nil
			return err
		default:
		}
		if err != nil || !reflect.DeepEqual(c, s.cur.cfg) {
			_ = s.cur.srv.Close()
			s.cur = nil
		}
	}
	if err != nil || !c.On || s.cur != nil {
		return err
	}
	cert, err := serverCert(ip)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", ip, webPort))
	if err != nil {
		return err
	}
	p := newPanel(c, cert, api)
	go func() { p.failed <- p.srv.ServeTLS(l, "", "") }()
	s.cur = p
	return nil
}

func (p *panel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", webCSP)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && (r.Header.Get("X-Hostweave") != "1" || !p.sameOrigin(r)) {
		http.Error(w, "żądanie spoza panelu", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	p.mux.ServeHTTP(w, r)
}

// sameOrigin: za proxy liczy się adres z konfiguracji, bo Host może wskazywać na sam agent.
func (p *panel) sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	return o == "https://"+r.Host || (p.cfg.OIDC != nil && o == p.cfg.OIDC.URL)
}

// who rozpoznaje zalogowanego. Certyfikat pochodzi wyłącznie z tego połączenia TLS, nigdy z nagłówka.
func (p *panel) who(r *http.Request) (login, name string) {
	now := time.Now()
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		c := r.TLS.PeerCertificates[0]
		i := slices.IndexFunc(p.cfg.Certs, func(k webCert) bool { return k.Fingerprint == fingerprint(c) })
		if i >= 0 && now.After(c.NotBefore) && now.Before(c.NotAfter) {
			return "certyfikat", p.cfg.Certs[i].Name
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
			http.Error(w, "wymagane logowanie", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func (p *panel) session(w http.ResponseWriter, r *http.Request) {
	hasOIDC := p.cfg.OIDC != nil
	login, name := p.who(r)
	if login == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(struct{ OIDC bool }{hasOIDC})
		return
	}
	reply(w, struct {
		Login, Name string
		OIDC        bool
	}{login, name, hasOIDC}, nil)
}

// --- OIDC

func setCookie(w http.ResponseWriter, name, value string, age time.Duration, mode http.SameSite) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: int(age.Seconds()), HttpOnly: true, Secure: true, SameSite: mode}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// oauth pobiera opis wystawcy dopiero przy logowaniu, więc jego awaria nie blokuje panelu.
func (p *panel) oauth(ctx context.Context) (*oauth2.Config, *oidc.Provider, error) {
	c := p.cfg.OIDC
	if c == nil {
		return nil, nil, errors.New("OIDC nie jest skonfigurowane")
	}
	p.mu.Lock()
	pr := p.provider
	p.mu.Unlock()
	if pr == nil {
		var err error
		if pr, err = oidc.NewProvider(ctx, c.Issuer); err != nil {
			return nil, nil, err
		}
		p.mu.Lock()
		p.provider = pr
		p.mu.Unlock()
	}
	ep := pr.Endpoint()
	if c.Secret == "" {
		ep.AuthStyle = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{ClientID: c.ClientID, ClientSecret: c.Secret, Endpoint: ep, RedirectURL: c.URL + "/auth/callback", Scopes: []string{oidc.ScopeOpenID, "email", "profile"}}, pr, nil
}

func (p *panel) login(w http.ResponseWriter, r *http.Request) {
	conf, _, err := p.oauth(oidc.ClientContext(r.Context(), p.client))
	if err != nil {
		log.Print("panel, OIDC: ", err)
		http.Error(w, "logowanie OIDC jest teraz niedostępne", http.StatusBadGateway)
		return
	}
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	// Lax, bo przeglądarka wraca tu z cudzej strony.
	setCookie(w, loginCookie, state+"."+nonce+"."+verifier, 10*time.Minute, http.SameSiteLaxMode)
	http.Redirect(w, r, conf.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

func (p *panel) callback(w http.ResponseWriter, r *http.Request) {
	name, err := p.finishLogin(r)
	setCookie(w, loginCookie, "", 0, http.SameSiteLaxMode)
	if err != nil {
		log.Printf("panel, odrzucone logowanie OIDC: %q", err.Error())
		http.Error(w, "Logowanie odrzucone. Szczegóły są w dzienniku agenta.", http.StatusForbidden)
		return
	}
	now, id := time.Now(), rand.Text()
	p.mu.Lock()
	for k, s := range p.sessions {
		if now.After(s.expires) {
			delete(p.sessions, k)
		}
	}
	p.sessions[id] = session{name, now.Add(sessionTTL)}
	p.mu.Unlock()
	setCookie(w, sessionCookie, id, sessionTTL, http.SameSiteStrictMode)
	http.Redirect(w, r, "/", http.StatusFound)
}

// finishLogin sprawdza odpowiedź wystawcy i zwraca nazwę zalogowanego.
func (p *panel) finishLogin(r *http.Request) (string, error) {
	k, err := r.Cookie(loginCookie)
	if err != nil {
		return "", errors.New("logowanie wygasło albo zaczęło się pod innym adresem")
	}
	f := strings.Split(k.Value, ".")
	if len(f) != 3 || f[0] == "" || f[0] != r.FormValue("state") {
		return "", errors.New("niezgodny state")
	}
	if e := r.FormValue("error"); e != "" {
		return "", errors.New("wystawca odmówił: " + e)
	}
	ctx := oidc.ClientContext(r.Context(), p.client)
	conf, pr, err := p.oauth(ctx)
	if err != nil {
		return "", err
	}
	tok, err := conf.Exchange(ctx, r.FormValue("code"), oauth2.VerifierOption(f[2]))
	if err != nil {
		return "", err
	}
	raw, _ := tok.Extra("id_token").(string)
	id, err := pr.VerifierContext(ctx, &oidc.Config{ClientID: conf.ClientID}).Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	if f[1] == "" || id.Nonce != f[1] {
		return "", errors.New("niezgodny nonce")
	}
	var c struct {
		Name, Email string
		Verified    any `json:"email_verified"` // niektórzy wystawcy wpisują tu tekst; liczy się tylko true
	}
	if err := id.Claims(&c); err != nil {
		return "", err
	}
	if u := p.cfg.OIDC.User; id.Subject != u && (c.Email != u || c.Verified != true) {
		return "", fmt.Errorf("niedozwolony użytkownik (sub %s, e-mail %s)", id.Subject, c.Email)
	}
	return cmp.Or(c.Name, c.Email, id.Subject), nil
}

func (p *panel) logout(w http.ResponseWriter, r *http.Request) {
	if k, err := r.Cookie(sessionCookie); err == nil {
		p.mu.Lock()
		delete(p.sessions, k.Value)
		p.mu.Unlock()
	}
	setCookie(w, sessionCookie, "", 0, http.SameSiteStrictMode)
	reply(w, true, nil)
}

// --- pliki

func static(w http.ResponseWriter, r *http.Request) {
	dist, _ := fs.Sub(webFiles, "web/dist")
	serveFiles(dist, w, r)
}

// serveFiles zamiast nieznanej ścieżki podaje index.html, bo trasy obsługuje sam panel.
func serveFiles(dist fs.FS, w http.ResponseWriter, r *http.Request) {
	if _, err := fs.Stat(dist, "index.html"); err != nil {
		http.Error(w, "Ten plik hostweave zbudowano bez panelu.", http.StatusNotFound)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	asset := strings.HasPrefix(name, "assets/")
	if st, err := fs.Stat(dist, name); err != nil || st.IsDir() {
		if asset {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
	}
	w.Header().Set("Cache-Control", "no-cache")
	if asset { // nazwa zawiera skrót treści
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, dist, name)
}

// --- polecenia

const webUsage = `użycie:
  hostweave web                           stan panelu
  hostweave web on|off
  hostweave web cert PLIK.crt             wpuszczaj z tym certyfikatem klienta
  hostweave web cert remove ODCISK
  hostweave web oidc --issuer URL --client-id ID --user SUB|E-MAIL --url URL [--secret-file PLIK|-]
  hostweave web oidc off`

func readCert(path string) (webCert, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return webCert{}, err
	}
	p, _ := pem.Decode(b)
	if p == nil || p.Type != "CERTIFICATE" {
		return webCert{}, fmt.Errorf("%s nie jest certyfikatem PEM", path)
	}
	c, err := x509.ParseCertificate(p.Bytes)
	if err != nil {
		return webCert{}, err
	}
	if time.Now().After(c.NotAfter) {
		return webCert{}, errors.New("ten certyfikat już wygasł")
	}
	return webCert{cmp.Or(c.Subject.CommonName, filepath.Base(path)), fingerprint(c)}, nil
}

// readSecret czyta sekret z pliku albo ze standardowego wejścia, żeby nie było go widać w liście procesów.
func readSecret(path string) (string, error) {
	var b []byte
	var err error
	switch path {
	case "":
		return "", nil
	case "-":
		b, err = io.ReadAll(os.Stdin)
	default:
		b, err = os.ReadFile(path)
	}
	s := strings.TrimSpace(string(b))
	if err == nil && s == "" {
		err = errors.New("sekret jest pusty")
	}
	return s, err
}

func (c webConfig) print(ip string) error {
	if c.On {
		cert, err := serverCert(ip)
		if err != nil {
			return err
		}
		fmt.Printf("Panel: włączony, https://%s:%d\nOdcisk SHA-256 certyfikatu panelu: %s\n", ip, webPort, fingerprint(cert.Leaf))
	} else {
		fmt.Println("Panel: wyłączony")
	}
	for _, k := range c.Certs {
		fmt.Printf("Certyfikat klienta: %s  %s\n", k.Fingerprint, k.Name)
	}
	if o := c.OIDC; o != nil {
		fmt.Printf("OIDC: %s, użytkownik %s, adres panelu %s\n", o.Issuer, o.User, o.URL)
	}
	if len(c.Certs) == 0 && c.OIDC == nil {
		fmt.Println("Nikt się nie zaloguje, dopóki nie dodasz certyfikatu klienta albo OIDC.")
	}
	return nil
}

// cmdWeb zmienia tylko plik na tym hoście; agent sam zauważa zmianę.
func cmdWeb(args []string, o webOIDC, secretFile string) error {
	a, err := loadAgent()
	if err != nil {
		return err
	}
	var c webConfig // także błędną konfigurację trzeba móc poprawić
	if err := readJSON("web.json", &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ip := hostIP(a.local.ID)
	switch cmd := strings.Join(args, " "); {
	case cmd == "":
		return c.print(ip)
	case cmd == "on", cmd == "off":
		if c.On = cmd == "on"; c.On { // certyfikat powstaje, zanim agent zobaczy zmianę
			if _, err := serverCert(ip); err != nil {
				return err
			}
		}
	case cmd == "oidc off":
		c.OIDC = nil
	case cmd == "oidc":
		if o.URL, err = webOrigin(o.URL); err != nil {
			return errors.New(webUsage)
		}
		if o.Secret, err = readSecret(secretFile); err != nil {
			return err
		}
		c.OIDC = &o
	case len(args) == 2 && args[0] == "cert":
		k, err := readCert(args[1])
		if err != nil {
			return err
		}
		if slices.ContainsFunc(c.Certs, func(x webCert) bool { return x.Fingerprint == k.Fingerprint }) {
			return errors.New("ten certyfikat jest już dodany")
		}
		c.Certs = append(c.Certs, k)
	case len(args) == 3 && args[0] == "cert" && args[1] == "remove":
		n := len(c.Certs)
		c.Certs = slices.DeleteFunc(c.Certs, func(x webCert) bool { return x.Fingerprint == strings.ToLower(args[2]) })
		if len(c.Certs) == n {
			return errors.New("nie ma certyfikatu o takim odcisku; pełne odciski pokazuje hostweave web")
		}
	default:
		return errors.New(webUsage)
	}
	if err := c.valid(); err != nil {
		return err
	}
	if err := writeJSON("web.json", c); err != nil {
		return err
	}
	fmt.Println("Zapisano. Agent zastosuje zmianę w kilka sekund i zakończy otwarte sesje panelu.")
	return c.print(ip)
}
