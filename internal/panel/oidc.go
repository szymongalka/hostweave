// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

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
