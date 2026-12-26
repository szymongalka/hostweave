// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"math/big"
	"slices"
	"testing"
	"time"
)

func testCert(t *testing.T, name string) Cert {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	x := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, x, x, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCert(name, der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRemovedCertStaysRemoved(t *testing.T) {
	c := testCert(t, "laptop")
	c.Updated = 100
	gone := c
	gone.Deleted, gone.Updated = true, 50 // even with a slow clock
	for _, order := range [][]Cert{{c, gone}, {gone, c}} {
		s := NewState()
		for _, v := range order {
			s.Merge(State{Certs: map[string]Cert{v.Fingerprint: v}})
		}
		if !s.Certs[c.Fingerprint].Deleted {
			t.Fatal("an old copy gave the access back")
		}
	}
}

func TestMergeRejectsForgedCert(t *testing.T) {
	a, b := testCert(t, "a"), testCert(t, "b")
	swapped := a
	swapped.Data = b.Data
	renamed := a
	renamed.Name = "Bad name"
	s := NewState()
	for _, c := range []Cert{swapped, renamed, {Fingerprint: a.Fingerprint}} {
		s.Merge(State{Certs: map[string]Cert{a.Fingerprint: c}})
	}
	s.Merge(State{}) // a host with the previous version knows no certificates
	if len(s.Certs) != 0 {
		t.Fatal(s.Certs)
	}
}

func TestCertState(t *testing.T) {
	c, now := testCert(t, "laptop"), time.Now()
	v := View{State: NewState(), Status: map[int]Status{1: {Certs: []string{c.Fingerprint}}, 2: {}}}
	v.State.Hosts[1], v.State.Hosts[2] = Host{ID: 1, Name: "waw"}, Host{ID: 2, Name: "home"}
	v.State.Certs[c.Fingerprint] = c
	if v.CertState(c, now) != "being added" || !slices.Equal(v.CertWaits(c), []string{"home"}) {
		t.Fatal(v.CertState(c, now), v.CertWaits(c))
	}
	if v.CertState(c, now.Add(2*time.Hour)) != "expired" {
		t.Fatal("expired certificate not shown")
	}
	c.Deleted = true
	v.State.Certs[c.Fingerprint] = c
	if len(v.CertList()) != 1 || !slices.Equal(v.CertWaits(c), []string{"waw"}) {
		t.Fatal("a removed certificate must stay visible while a host accepts it")
	}
	v.Status[1] = Status{}
	if len(v.CertList()) != 0 {
		t.Fatal("removed everywhere, but still listed")
	}
}
