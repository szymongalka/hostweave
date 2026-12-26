// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"path"
	"slices"
	"testing"
	"time"

	"hostweave/internal/api"
)

func testDER(t *testing.T) []byte {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	x := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, x, x, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

func TestCerts(t *testing.T) {
	a := testAgent(t)
	trusted, broken := map[string]string{"someone-elses": "own"}, false
	fakeIncus(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case broken && r.Method != "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": "refused", "error_code": 400})
			return
		case r.Method == "GET":
			list := []map[string]string{}
			for f := range trusted {
				list = append(list, map[string]string{"fingerprint": f})
			}
			incusReply(w, list)
			return
		case r.Method == "POST":
			var q struct {
				Name, Type  string
				Certificate []byte
			}
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil || q.Type != "client" {
				t.Error(q, err)
			}
			sum := sha256.Sum256(q.Certificate)
			trusted[hex.EncodeToString(sum[:])] = q.Name
		case r.Method == "DELETE":
			delete(trusted, path.Base(r.URL.Path))
		}
		incusReply(w, nil)
	}))

	der := testDER(t)
	c, err := a.cert(api.CertReq{Action: "add", Name: "laptop", Data: der})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.cert(api.CertReq{Action: "add", Name: "laptop", Data: testDER(t)}); err == nil {
		t.Fatal("two certificates with one name")
	}
	broken = true
	if a.syncCerts() == nil || len(a.certs) != 0 {
		t.Fatal("a refusal by Incus was not reported", a.certs)
	}
	broken = false
	if err := a.syncCerts(); err != nil || trusted[c.Fingerprint] != "hostweave-user-laptop" || !slices.Equal(a.certs, []string{c.Fingerprint}) {
		t.Fatal(err, trusted, a.certs)
	}
	if p, removed := a.panelCerts(); len(p) != 1 || len(removed) != 0 || p[0].Fingerprint != c.Fingerprint {
		t.Fatal("the certificate does not open the panel", p)
	}

	if _, err := a.cert(api.CertReq{Action: "remove", Fingerprint: c.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	if p, removed := a.panelCerts(); len(p) != 0 || !slices.Equal(removed, []string{c.Fingerprint}) {
		t.Fatal("a removed certificate still opens the panel")
	}
	broken = true
	if a.syncCerts() == nil || len(a.certs) != 1 {
		t.Fatal("a certificate that Incus still accepts must stay reported")
	}
	broken = false
	if err := a.syncCerts(); err != nil || len(a.certs) != 0 || len(trusted) != 1 {
		t.Fatal("removed too much or too little", err, trusted)
	}
	if _, err := a.cert(api.CertReq{Action: "add", Name: "again", Data: der}); err == nil {
		t.Fatal("a removed certificate came back")
	}
}
