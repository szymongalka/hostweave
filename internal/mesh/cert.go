// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
)

// Cert is a client certificate of a person. Every host adds it to its Incus and lets it into the panel.
// The private key never gets here.
type Cert struct {
	Fingerprint, Name         string
	Data                      []byte // DER
	Expires, Created, Updated int64  // Expires in seconds
	Deleted                   bool
}

const maxCert = 16 << 10

// NewCert describes a certificate given as DER.
func NewCert(name string, der []byte) (Cert, error) {
	x, err := x509.ParseCertificate(der)
	if err != nil || len(der) > maxCert {
		return Cert{}, errors.New("invalid certificate")
	}
	sum := sha256.Sum256(der)
	c := Cert{Fingerprint: hex.EncodeToString(sum[:]), Name: name, Data: der, Expires: x.NotAfter.Unix()}
	return c, validCertName(name)
}

func validCertName(name string) error {
	if !LabelRE.MatchString(name) {
		return errors.New("certificate name may contain up to 32 lower case letters a-z, digits and hyphens, and must start and end with a letter or digit")
	}
	return nil
}

func ValidCert(c Cert) error {
	want, err := NewCert(c.Name, c.Data)
	if err == nil && (want.Fingerprint != c.Fingerprint || want.Expires != c.Expires) {
		err = errors.New("invalid certificate")
	}
	return err
}

func (c Cert) Expired(now time.Time) bool { return now.Unix() >= c.Expires }

// mergeCert: a removal is final, so an old copy cannot give the access back.
func mergeCert(a, b Cert) Cert {
	if a.Deleted != b.Deleted {
		if a.Deleted {
			return a
		}
		return b
	}
	return newer(a, b, a.Updated, b.Updated)
}

func (s *State) CertList() []Cert {
	var out []Cert
	for _, c := range s.Certs {
		if !c.Deleted {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, compareCerts)
	return out
}

func compareCerts(a, b Cert) int {
	return strings.Compare(a.Name+" "+a.Fingerprint, b.Name+" "+b.Fingerprint)
}

// CertList also returns removed certificates that some host may still accept.
func (v View) CertList() []Cert {
	out := v.State.CertList()
	for _, c := range v.State.Certs {
		if c.Deleted && len(v.CertWaits(c)) > 0 {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, compareCerts)
	return out
}

// CertWaits returns the hosts that have not added the certificate yet, or have not removed it yet.
func (v View) CertWaits(c Cert) []string {
	var out []string
	for _, h := range v.State.Active() {
		if slices.Contains(v.Status[h.ID].Certs, c.Fingerprint) == c.Deleted {
			out = append(out, h.Name)
		}
	}
	return out
}

// CertState describes the certificate in one word.
func (v View) CertState(c Cert, now time.Time) string {
	switch {
	case c.Deleted:
		return "being removed"
	case c.Expired(now):
		return "expired"
	case len(v.CertWaits(c)) > 0:
		return "being added"
	}
	return "active"
}
