// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// testPanel uruchamia panel na 127.0.0.1. Zwraca też przeglądarkę: klienta z ciasteczkami i opcjonalnym certyfikatem.
func testPanel(t *testing.T, cfg webConfig, cert *tls.Certificate) (*panel, string, *http.Client) {
	t.Helper()
	stateDirForTest(t)
	sc, err := serverCert("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "https://" + l.Addr().String()
	if cfg.OIDC != nil && cfg.OIDC.URL == "" {
		cfg.OIDC.URL = base
	}
	api := http.NewServeMux()
	api.HandleFunc("GET /view", func(w http.ResponseWriter, _ *http.Request) { reply(w, "widok", nil) })
	api.HandleFunc("POST /dns", handle(func(Settings) (bool, error) { return true, nil }))
	p := newPanel(cfg, sc, api)
	go func() { _ = p.srv.ServeTLS(l, "", "") }()
	t.Cleanup(func() { _ = p.srv.Close() })
	jar, _ := cookiejar.New(nil)
	tc := &tls.Config{InsecureSkipVerify: true}
	if cert != nil {
		tc.Certificates = []tls.Certificate{*cert}
	}
	return p, base, &http.Client{Jar: jar, Transport: &http.Transport{TLSClientConfig: tc}}
}

func ask(t *testing.T, c *http.Client, method, target, body string, head ...string) (int, string) {
	t.Helper()
	r, _ := http.NewRequest(method, target, strings.NewReader(body))
	for i := 0; i < len(head); i += 2 {
		r.Header.Set(head[i], head[i+1])
	}
	resp, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(b))
}

func clientCert(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	stateDirForTest(t)
	c, err := serverCert("192.0.2.1") // rodzaj certyfikatu nie ma znaczenia, liczy się odcisk
	if err != nil {
		t.Fatal(err)
	}
	return c, fingerprint(c.Leaf)
}

func TestPanelCertificate(t *testing.T) {
	good, fp := clientCert(t)
	bad, _ := clientCert(t)
	cfg := webConfig{Certs: []webCert{{"laptop", fp}}}

	for name, cert := range map[string]*tls.Certificate{"bez certyfikatu": nil, "zły odcisk": &bad} {
		_, base, c := testPanel(t, cfg, cert)
		if code, body := ask(t, c, "GET", base+"/api/session", ""); code != 401 || body != `{"OIDC":false}` {
			t.Error(name, code, body)
		}
		for _, h := range []string{"X-Client-Cert", "X-Forwarded-Client-Cert", "X-SSL-Client-Fingerprint", "X-Forwarded-User"} {
			if code, _ := ask(t, c, "GET", base+"/api/view", "", h, fp); code != 401 {
				t.Error(name, h, code)
			}
		}
		if code, _ := ask(t, c, "POST", base+"/api/dns", "{}", "X-Hostweave", "1", "Origin", base); code != 401 {
			t.Error(name, code)
		}
	}

	_, base, c := testPanel(t, cfg, &good)
	if code, body := ask(t, c, "GET", base+"/api/session", ""); code != 200 || body != `{"Login":"certyfikat","Name":"laptop","OIDC":false}` {
		t.Fatal(code, body)
	}
	if code, body := ask(t, c, "GET", base+"/api/view", ""); code != 200 || body != `"widok"` {
		t.Fatal(code, body)
	}
	for _, x := range []struct {
		code int
		body string
		head []string
	}{
		{200, "{}", []string{"X-Hostweave", "1", "Origin", base}},
		{403, "{}", []string{"Origin", base}},
		{403, "{}", []string{"X-Hostweave", "1"}},
		{403, "{}", []string{"X-Hostweave", "1", "Origin", "https://example.com"}},
		{403, "{}", []string{"X-Hostweave", "1", "Origin", "null"}},
		{400, `{"DNS":["` + strings.Repeat("a", 1<<20) + `"]}`, []string{"X-Hostweave", "1", "Origin", base}},
	} {
		if code, body := ask(t, c, "POST", base+"/api/dns", x.body, x.head...); code != x.code {
			t.Error(x.head, code, body)
		}
	}
}

// issuer to wystawca OIDC, który zawsze loguje tę samą osobę.
type issuer struct {
	*httptest.Server
	key              *rsa.PrivateKey
	claims           map[string]any
	nonce, challenge string
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &issuer{key: key, claims: map[string]any{}}
	b64 := base64.RawURLEncoding.EncodeToString
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]string{"issuer": s.URL, "authorization_endpoint": s.URL + "/auth", "token_endpoint": s.URL + "/token", "jwks_uri": s.URL + "/keys"}, nil)
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}}, nil)
	})
	mux.HandleFunc("GET /auth", func(w http.ResponseWriter, r *http.Request) {
		s.nonce, s.challenge = r.FormValue("nonce"), r.FormValue("code_challenge")
		http.Redirect(w, r, r.FormValue("redirect_uri")+"?code=kod&state="+url.QueryEscape(r.FormValue("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("code") != "kod" || b64(sum[:]) != s.challenge {
			http.Error(w, "zły kod", http.StatusBadRequest)
			return
		}
		c := map[string]any{"iss": s.URL, "aud": "hostweave", "exp": time.Now().Add(time.Minute).Unix(), "nonce": s.nonce, "sub": "123"}
		for k, v := range s.claims {
			c[k] = v
		}
		body, _ := json.Marshal(c)
		msg := b64([]byte(`{"alg":"RS256"}`)) + "." + b64(body)
		h := sha256.Sum256([]byte(msg))
		sig, _ := rsa.SignPKCS1v15(nil, key, crypto.SHA256, h[:])
		reply(w, map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": msg + "." + b64(sig)}, nil)
	})
	s.Server = httptest.NewTLSServer(mux)
	t.Cleanup(s.Close)
	return s
}

func TestPanelOIDC(t *testing.T) {
	s := newIssuer(t)
	mail := "anna@example.com"
	for _, x := range []struct {
		name, user string
		claims     map[string]any
		ok         bool
	}{
		{"sub", "123", nil, true},
		{"e-mail", mail, map[string]any{"email": mail, "email_verified": true}, true},
		{"niepotwierdzony e-mail", mail, map[string]any{"email": mail, "email_verified": false}, false},
		{"e-mail bez informacji o potwierdzeniu", mail, map[string]any{"email": mail}, false},
		{"inny użytkownik", "456", map[string]any{"email": mail, "email_verified": true}, false},
		{"zły nonce", "123", map[string]any{"nonce": "inny"}, false},
		{"inny odbiorca", "123", map[string]any{"aud": "inny"}, false},
		{"inny wystawca", "123", map[string]any{"iss": "https://example.com"}, false},
		{"przeterminowany", "123", map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}, false},
	} {
		s.claims = x.claims
		p, base, c := testPanel(t, webConfig{OIDC: &webOIDC{Issuer: s.URL, ClientID: "hostweave", User: x.user}}, nil)
		p.client = s.Client()
		code, body := ask(t, c, "GET", base+"/auth/oidc", "")
		if !x.ok && code != 403 {
			t.Error(x.name, code, body)
		}
		want := 401
		if x.ok {
			want = 200
		}
		if code, body := ask(t, c, "GET", base+"/api/session", ""); code != want || !strings.Contains(body, `"OIDC":true`) {
			t.Error(x.name, code, body)
		}
	}
}

func TestPanelSession(t *testing.T) {
	s := newIssuer(t)
	p, base, c := testPanel(t, webConfig{OIDC: &webOIDC{Issuer: s.URL, ClientID: "hostweave", User: "123"}}, nil)
	p.client = s.Client()
	session := func() int {
		code, _ := ask(t, c, "GET", base+"/api/session", "")
		return code
	}

	if code, _ := ask(t, c, "GET", base+"/auth/callback?code=kod&state=x", ""); code != 403 {
		t.Fatal("callback bez rozpoczętego logowania:", code)
	}
	follow := c.CheckRedirect
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Get(base + "/auth/oidc")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	to, _ := resp.Location()
	if q := to.Query(); q.Get("redirect_uri") != base+"/auth/callback" || q.Get("code_challenge_method") != "S256" {
		t.Fatal(to)
	}
	if code, _ := ask(t, c, "GET", base+"/auth/callback?code=kod&state=zly", ""); code != 403 || session() != 401 {
		t.Fatal("przyjęto zły state")
	}
	c.CheckRedirect = follow

	ask(t, c, "GET", base+"/auth/oidc", "")
	if session() != 200 {
		t.Fatal("logowanie nie działa")
	}
	p.mu.Lock()
	for k, v := range p.sessions {
		v.expires = time.Now().Add(-time.Second)
		p.sessions[k] = v
	}
	p.mu.Unlock()
	if session() != 401 {
		t.Fatal("sesja nie wygasła")
	}

	ask(t, c, "GET", base+"/auth/oidc", "")
	u, _ := url.Parse(base)
	old := c.Jar.Cookies(u)
	if code, _ := ask(t, c, "POST", base+"/auth/logout", ""); code != 403 || session() != 200 {
		t.Fatal("wylogowanie bez nagłówka")
	}
	if code, _ := ask(t, c, "POST", base+"/auth/logout", "", "X-Hostweave", "1", "Origin", base); code != 200 {
		t.Fatal(code)
	}
	c.Jar.SetCookies(u, old)
	if session() != 401 || len(p.sessions) != 0 {
		t.Fatal("stare ciasteczko działa po wylogowaniu")
	}
}

func TestPanelCookies(t *testing.T) {
	w := httptest.NewRecorder()
	setCookie(w, sessionCookie, "x", sessionTTL, http.SameSiteStrictMode)
	if got := w.Header().Get("Set-Cookie"); got != "__Host-hostweave=x; Path=/; Max-Age=28800; HttpOnly; Secure; SameSite=Strict" {
		t.Fatal(got)
	}
}

// Za proxy nagłówek Host może być dowolny, a adres panelu pochodzi z konfiguracji.
func TestPanelBehindProxy(t *testing.T) {
	p := newPanel(webConfig{OIDC: &webOIDC{URL: "https://panel.example.com"}}, tls.Certificate{}, http.NotFoundHandler())
	for origin, want := range map[string]int{"https://panel.example.com": 200, "https://example.com": 403, "http://panel.example.com": 403} {
		r := httptest.NewRequest("POST", "https://100.64.0.1:7443/auth/logout", nil)
		r.Header.Set("X-Hostweave", "1")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != want {
			t.Error(origin, w.Code)
		}
	}
}

func TestPanelFiles(t *testing.T) {
	dist := fstest.MapFS{"index.html": {Data: []byte("start")}, "assets/a.js": {Data: []byte("skrypt")}}
	for path, want := range map[string]string{"/": "start", "/klienci/1": "start", "/assets": "start", "/assets/a.js": "skrypt"} {
		w := httptest.NewRecorder()
		serveFiles(dist, w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Body.String() != want {
			t.Error(path, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	serveFiles(dist, w, httptest.NewRequest("GET", "/assets/b.js", nil))
	if w.Code != 404 {
		t.Error("brakujący skrypt:", w.Code)
	}
	w = httptest.NewRecorder()
	serveFiles(fstest.MapFS{}, w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 404 {
		t.Error(w.Code)
	}
	w = httptest.NewRecorder()
	newPanel(webConfig{}, tls.Certificate{}, http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
		if w.Header().Get(h) == "" {
			t.Error("brak nagłówka", h)
		}
	}
}

func TestPanelConfig(t *testing.T) {
	stateDirForTest(t)
	for name, v := range map[string]any{"state.json": newState(), "local.json": Local{ID: 1}} {
		if err := writeJSON(name, v); err != nil {
			t.Fatal(err)
		}
	}
	cert, err := serverCert(hostIP(1))
	if err != nil {
		t.Fatal(err)
	}
	pem := filepath.Join(stateDir, "web.pem")
	secret := filepath.Join(t.TempDir(), "sekret")
	if err := os.WriteFile(secret, []byte("tajne\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	good := webOIDC{Issuer: "https://sso.example.com", ClientID: "hostweave", User: "123", URL: "https://Panel.example.com:443/"}
	steps := []struct {
		args string
		oidc webOIDC
		ok   bool
	}{
		{"cert " + pem, webOIDC{}, true},
		{"cert " + pem, webOIDC{}, false},
		{"cert " + secret, webOIDC{}, false},
		{"oidc", good, true},
		{"oidc", webOIDC{Issuer: "http://sso.example.com", ClientID: "hostweave", User: "123", URL: good.URL}, false},
		{"oidc", webOIDC{Issuer: good.Issuer, ClientID: "hostweave", URL: good.URL}, false},
		{"oidc", webOIDC{Issuer: good.Issuer, ClientID: "hostweave", User: "123", URL: "https://panel.example.com/a"}, false},
		{"on", webOIDC{}, true},
		{"on teraz", webOIDC{}, false},
	}
	for _, s := range steps {
		if err := cmdWeb(strings.Fields(s.args), s.oidc, secret); (err == nil) != s.ok {
			t.Error(s.args, err)
		}
	}
	c, err := loadWeb()
	if err != nil || !c.On || len(c.Certs) != 1 || c.Certs[0].Fingerprint != fingerprint(cert.Leaf) || c.OIDC.Secret != "tajne" || c.OIDC.URL != "https://panel.example.com" {
		t.Fatal(c, err)
	}
	for _, f := range []string{"web.json", "web.pem"} {
		if st, err := os.Stat(filepath.Join(stateDir, f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Error(f, st, err)
		}
	}
	if again, _ := serverCert(hostIP(1)); fingerprint(again.Leaf) != fingerprint(cert.Leaf) {
		t.Error("certyfikat zmienił się bez powodu")
	}
	for _, args := range []string{"cert remove " + c.Certs[0].Fingerprint, "oidc off", "off"} {
		if err := cmdWeb(strings.Fields(args), webOIDC{}, ""); err != nil {
			t.Error(args, err)
		}
	}
	if c, _ := loadWeb(); c.On || len(c.Certs) != 0 || c.OIDC != nil {
		t.Error(c)
	}
}

// Panel, który nie może ruszyć albo przestał działać, zgłasza błąd, a agent próbuje dalej.
func TestPanelFailure(t *testing.T) {
	stateDirForTest(t)
	var s webServer
	sync := func() error { return s.sync("100.64.0.999", http.NotFoundHandler()) } // nieistniejący adres
	if err := sync(); err != nil || s.cur != nil {
		t.Fatal("panel domyślnie ma być wyłączony", err)
	}
	if err := writeJSON("web.json", webConfig{On: true}); err != nil {
		t.Fatal(err)
	}
	if sync() == nil || s.cur != nil {
		t.Fatal("brak błędu nasłuchu")
	}
	s.cur = newPanel(webConfig{On: true}, tls.Certificate{}, http.NotFoundHandler())
	if err := sync(); err != nil || s.cur == nil {
		t.Fatal("panel bez zmian ma działać dalej", err)
	}
	s.cur.failed <- io.ErrUnexpectedEOF
	if sync() != io.ErrUnexpectedEOF || s.cur != nil {
		t.Fatal("awaria panelu nie została zgłoszona")
	}
	s.cur = newPanel(webConfig{On: true}, tls.Certificate{}, http.NotFoundHandler())
	if err := os.WriteFile(filepath.Join(stateDir, "web.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sync() == nil || s.cur != nil {
		t.Fatal("panel działa mimo błędnej konfiguracji")
	}
}

// O dostępie klientów VPN do panelu decydują grupy, a od strony internetu nie otwiera go żadna reguła.
func TestPanelFirewall(t *testing.T) {
	st := newState()
	st.Clients["100.96.0.5"] = Client{IP: "100.96.0.5", Name: "laptop", User: "anna"}
	st.Clients["100.96.0.6"] = Client{IP: "100.96.0.6", Name: "laptop", User: "jan"}
	p := Policy{
		Rules:  []Rule{{ID: "1", Proto: "tcp", Ports: "7443", From: "internet"}},
		Groups: map[string][]string{"panel": {"hosts:7443/tcp"}, "ssh": {"hosts:22/tcp"}},
		Users:  map[string][]string{"anna": {"panel"}, "jan": {"ssh"}},
	}
	rules := firewallRules(1, st, p, `"eth0"`, false)
	clients, rest, _ := strings.Cut(rules, "chain antispoof")
	if strings.Count(clients, "7443") != 1 || !strings.Contains(clients, "ip saddr { 100.96.0.5 } ip daddr { 100.64.0.0/13 } tcp dport 7443 accept") {
		t.Error(clients)
	}
	raw, input, _ := strings.Cut(rest, "chain input")
	if !strings.Contains(raw, `iifname "eth0" ip daddr { 100.64.0.0/10, 172.16.0.0/16 } drop`) {
		t.Error("panel dostępny od strony internetu:\n", raw)
	}
	if strings.Index(input, `iifname "wgc0" jump clients`) > strings.Index(input, "7443") {
		t.Error("reguła zapory omija grupy:\n", input)
	}
}
