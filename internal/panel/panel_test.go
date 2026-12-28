// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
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

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

var incusForTest = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "incus "+r.URL.Path) })

// testPanel runs the panel on 127.0.0.1. It also returns a browser: a client with cookies and an optional certificate.
func testPanel(t *testing.T, cfg Config, cert *tls.Certificate) (*panel, string, *http.Client) {
	t.Helper()
	stateDirForTest(t)
	sc, err := ServerCert("127.0.0.1")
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
	handler := http.NewServeMux()
	handler.HandleFunc("GET /view", func(w http.ResponseWriter, _ *http.Request) { api.Reply(w, "view", nil) })
	handler.HandleFunc("POST /dns", api.Handle(func(mesh.Settings) (bool, error) { return true, nil }))
	p := newPanel(cfg, sc, handler, incusForTest)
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
	c, err := ServerCert("192.0.2.1") // the kind of certificate does not matter, the fingerprint does
	if err != nil {
		t.Fatal(err)
	}
	return c, Fingerprint(c.Leaf)
}

func TestReadCert(t *testing.T) {
	c, fp := clientCert(t)
	key, _ := x509.MarshalPKCS8PrivateKey(c.PrivateKey)
	path := filepath.Join(t.TempDir(), "jan.pem")
	b := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Leaf.Raw})...)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadCert(path); err != nil || got.Fingerprint != fp || got.Expires != c.Leaf.NotAfter.Unix() {
		t.Fatal(got, err)
	}
}

func TestPanelCertificate(t *testing.T) {
	good, fp := clientCert(t)
	bad, _ := clientCert(t)
	cfg := Config{Certs: []Cert{{Name: "laptop", Fingerprint: fp}}}

	for name, cert := range map[string]*tls.Certificate{"no certificate": nil, "wrong fingerprint": &bad} {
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
	if code, body := ask(t, c, "GET", base+"/api/session", ""); code != 200 || body != `{"Login":"certificate","Name":"laptop","OIDC":false}` {
		t.Fatal(code, body)
	}
	if code, body := ask(t, c, "GET", base+"/api/view", ""); code != 200 || body != `"view"` {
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

// issuer is an OIDC issuer that always logs in the same person.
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
		api.Reply(w, map[string]string{"issuer": s.URL, "authorization_endpoint": s.URL + "/auth", "token_endpoint": s.URL + "/token", "jwks_uri": s.URL + "/keys"}, nil)
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		api.Reply(w, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}}, nil)
	})
	mux.HandleFunc("GET /auth", func(w http.ResponseWriter, r *http.Request) {
		s.nonce, s.challenge = r.FormValue("nonce"), r.FormValue("code_challenge")
		http.Redirect(w, r, r.FormValue("redirect_uri")+"?code=code&state="+url.QueryEscape(r.FormValue("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("code") != "code" || b64(sum[:]) != s.challenge {
			http.Error(w, "wrong code", http.StatusBadRequest)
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
		api.Reply(w, map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": msg + "." + b64(sig)}, nil)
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
		{"email", mail, map[string]any{"email": mail, "email_verified": true}, true},
		{"unverified email", mail, map[string]any{"email": mail, "email_verified": false}, false},
		{"email without verification status", mail, map[string]any{"email": mail}, false},
		{"another user", "456", map[string]any{"email": mail, "email_verified": true}, false},
		{"wrong nonce", "123", map[string]any{"nonce": "other"}, false},
		{"another audience", "123", map[string]any{"aud": "other"}, false},
		{"another issuer", "123", map[string]any{"iss": "https://example.com"}, false},
		{"expired", "123", map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}, false},
	} {
		s.claims = x.claims
		p, base, c := testPanel(t, Config{OIDC: &OIDC{Issuer: s.URL, ClientID: "hostweave", User: x.user}}, nil)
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
	p, base, c := testPanel(t, Config{OIDC: &OIDC{Issuer: s.URL, ClientID: "hostweave", User: "123"}}, nil)
	p.client = s.Client()
	session := func() int {
		code, _ := ask(t, c, "GET", base+"/api/session", "")
		return code
	}

	if code, _ := ask(t, c, "GET", base+"/auth/callback?code=code&state=x", ""); code != 403 {
		t.Fatal("callback without a started login:", code)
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
	if code, _ := ask(t, c, "GET", base+"/auth/callback?code=code&state=wrong", ""); code != 403 || session() != 401 {
		t.Fatal("accepted a wrong state")
	}
	c.CheckRedirect = follow

	ask(t, c, "GET", base+"/auth/oidc", "")
	if session() != 200 {
		t.Fatal("login does not work")
	}
	p.mu.Lock()
	for k, v := range p.sessions {
		v.expires = time.Now().Add(-time.Second)
		p.sessions[k] = v
	}
	p.mu.Unlock()
	if session() != 401 {
		t.Fatal("the session did not expire")
	}

	ask(t, c, "GET", base+"/auth/oidc", "")
	u, _ := url.Parse(base)
	old := c.Jar.Cookies(u)
	if code, _ := ask(t, c, "POST", base+"/auth/logout", ""); code != 403 || session() != 200 {
		t.Fatal("logout without the header")
	}
	if code, _ := ask(t, c, "POST", base+"/auth/logout", "", "X-Hostweave", "1", "Origin", base); code != 200 {
		t.Fatal(code)
	}
	c.Jar.SetCookies(u, old)
	if session() != 401 || len(p.sessions) != 0 {
		t.Fatal("an old cookie works after logout")
	}
}

func TestPanelCookies(t *testing.T) {
	w := httptest.NewRecorder()
	setCookie(w, sessionCookie, "x", sessionTTL, http.SameSiteStrictMode)
	if got := w.Header().Get("Set-Cookie"); got != "__Host-hostweave=x; Path=/; Max-Age=28800; HttpOnly; Secure; SameSite=Strict" {
		t.Fatal(got)
	}
}

// Behind a proxy the Host header can be anything; the panel address comes from the configuration.
func TestPanelBehindProxy(t *testing.T) {
	p := newPanel(Config{OIDC: &OIDC{URL: "https://panel.example.com"}}, tls.Certificate{}, http.NotFoundHandler(), nil)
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
	dist := fstest.MapFS{"index.html": {Data: []byte("start")}, "assets/a.js": {Data: []byte("script")}}
	for path, want := range map[string]string{"/": "start", "/clients/1": "start", "/assets": "start", "/assets/a.js": "script"} {
		w := httptest.NewRecorder()
		serveFiles(dist, w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || w.Body.String() != want {
			t.Error(path, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	serveFiles(dist, w, httptest.NewRequest("GET", "/assets/b.js", nil))
	if w.Code != 404 {
		t.Error("missing script:", w.Code)
	}
	w = httptest.NewRecorder()
	serveFiles(fstest.MapFS{}, w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 404 {
		t.Error(w.Code)
	}
	w = httptest.NewRecorder()
	newPanel(Config{}, tls.Certificate{}, http.NotFoundHandler(), nil).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
		if w.Header().Get(h) == "" {
			t.Error("missing header", h)
		}
	}
}

// Certificates of the network come and go while the panel runs, without ending sessions.
func TestPanelNetworkCerts(t *testing.T) {
	stateDirForTest(t)
	mine, err := ServerCert("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	p, base, browser := testPanel(t, Config{}, &mine)
	p.sessions["s"] = session{"jan", time.Now().Add(time.Hour)}
	browser.Transport.(*http.Transport).TLSClientConfig.ClientSessionCache = tls.NewLRUClientSessionCache(8) // like a real browser
	browser.Transport.(*http.Transport).ForceAttemptHTTP2 = true
	status := func() int { // no new connection is forced here; the panel itself has to end the refused one
		r, err := browser.Get(base + "/api/view")
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		return r.StatusCode
	}
	if status() != http.StatusUnauthorized {
		t.Fatal("let in without a certificate on the list")
	}
	p.setCerts([]Cert{{Name: "jan", Fingerprint: Fingerprint(mine.Leaf)}}, nil)
	if status() != http.StatusOK {
		t.Fatal("a certificate of the network does not work")
	}
	r, err := browser.Get(base + "/api/view") // the connection stays open
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Body.Close()
	p.setCerts(nil, nil)
	if r, err = browser.Get(base + "/api/view"); err != nil || r.StatusCode != http.StatusUnauthorized {
		t.Fatal("a removed certificate works on an open connection", err)
	}
	_ = r.Body.Close()
	if len(p.sessions) != 1 {
		t.Fatal("changing certificates ended a session")
	}
}

// A certificate removed from the network stays out also when hostweave web cert added it to this panel.
func TestPanelRemovedCert(t *testing.T) {
	stateDirForTest(t)
	mine, err := ServerCert("127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	p, base, browser := testPanel(t, Config{Certs: []Cert{{Name: "jan", Fingerprint: Fingerprint(mine.Leaf)}}}, &mine)
	for _, x := range []struct {
		removed []string
		want    int
	}{{nil, http.StatusOK}, {[]string{Fingerprint(mine.Leaf)}, http.StatusUnauthorized}} {
		p.setCerts(nil, x.removed)
		r, err := browser.Get(base + "/api/view")
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		if r.StatusCode != x.want {
			t.Error(x.removed, r.StatusCode)
		}
	}
}

// A panel that cannot start or has stopped reports an error, and the agent keeps trying.
func TestPanelFailure(t *testing.T) {
	stateDirForTest(t)
	var s Server
	sync := func() error { return s.Sync("100.64.0.999", nil, nil, http.NotFoundHandler(), nil) } // address that does not exist
	if err := sync(); err != nil || s.cur != nil {
		t.Fatal("the panel should be off by default", err)
	}
	if err := system.WriteJSON("web.json", Config{On: true}); err != nil {
		t.Fatal(err)
	}
	if sync() == nil || s.cur != nil {
		t.Fatal("no listen error")
	}
	s.cur = newPanel(Config{On: true}, tls.Certificate{}, http.NotFoundHandler(), nil)
	if err := sync(); err != nil || s.cur == nil {
		t.Fatal("an unchanged panel should keep running", err)
	}
	s.cur.failed <- io.ErrUnexpectedEOF
	if sync() != io.ErrUnexpectedEOF || s.cur != nil {
		t.Fatal("a panel failure was not reported")
	}
	s.cur = newPanel(Config{On: true}, tls.Certificate{}, http.NotFoundHandler(), nil)
	if err := os.WriteFile(filepath.Join(system.StateDir, "web.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sync() == nil || s.cur != nil {
		t.Fatal("the panel runs despite an invalid configuration")
	}
}

func stateDirForTest(t *testing.T) {
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
}

// The Incus web UI shares the login of the panel, but not its header: Origin protects it.
func TestPanelIncus(t *testing.T) {
	cert, fp := clientCert(t)
	_, base, browser := testPanel(t, Config{Certs: []Cert{{Name: "jan", Fingerprint: fp}}}, &cert)
	_, _, stranger := testPanel(t, Config{}, nil)
	stranger.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, c := range []struct {
		who          *http.Client
		method, path string
		head         []string
		want         int
	}{
		{browser, "GET", "/ui/", nil, 200},
		{browser, "GET", "/1.0/instances", nil, 200},
		{browser, "POST", "/1.0/instances", []string{"Origin", base}, 200},
		{browser, "POST", "/1.0/instances", nil, 403},
		{browser, "POST", "/1.0/instances", []string{"Origin", "https://evil.example.com"}, 403},
		{browser, "GET", "/1.0/events", []string{"Upgrade", "websocket", "Origin", "https://evil.example.com"}, 403},
		{stranger, "GET", "/ui/", nil, 303},
		{stranger, "GET", "/1.0", nil, 403},
		{stranger, "POST", "/1.0/instances", []string{"Origin", base}, 403},
	} {
		if code, body := ask(t, c.who, c.method, base+c.path, "", c.head...); code != c.want || code == 200 && body != "incus "+c.path {
			t.Fatal(c.method, c.path, c.head, code, body)
		}
	}
}
