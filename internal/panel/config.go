// SPDX-License-Identifier: AGPL-3.0-or-later

package panel

import (
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hostweave/internal/cert"
	"hostweave/internal/system"
)

// Config holds the panel settings of this host; they are not replicated.
type Config struct {
	On    bool
	Certs []Cert
	OIDC  *OIDC
}

type Cert struct {
	Name, Fingerprint string
	Expires           int64 `json:",omitempty"` // in Unix time; zero when it is not known, as in files from older versions
}

type OIDC struct {
	Issuer, ClientID, Secret string
	User                     string // the only one let in: sub or a verified email
	URL                      string // address of the panel in the browser
}

func (c Config) Valid() error {
	if c.OIDC == nil {
		return nil
	}
	if u, err := url.Parse(c.OIDC.Issuer); err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("the OIDC issuer needs an https address")
	}
	if u, err := Origin(c.OIDC.URL); err != nil || u != c.OIDC.URL {
		return errors.New("give the panel address without a path, for example https://panel.example.com")
	}
	if c.OIDC.ClientID == "" || c.OIDC.User == "" {
		return errors.New("OIDC needs --client-id and --user")
	}
	return nil
}

// Origin writes the panel address the way browsers send it in the Origin header.
func Origin(s string) (string, error) {
	u, err := url.Parse(strings.TrimSuffix(s, "/"))
	if err != nil || u.Scheme != "https" || u.Host == "" || "https://"+u.Host != strings.TrimSuffix(s, "/") {
		return "", errors.New("invalid panel address")
	}
	return "https://" + strings.ToLower(strings.TrimSuffix(u.Host, ":443")), nil
}

func LoadConfig() (Config, error) {
	var c Config
	if err := system.ReadJSON("web.json", &c); err != nil && !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	return c, c.Valid()
}

func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

// ServerCert loads the panel certificate, or creates one if it is missing or does not match the address.
func ServerCert(ip string) (tls.Certificate, error) {
	path := filepath.Join(system.StateDir, "web.pem")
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
	if err := system.WriteFile(path, b, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(b, b)
}

func ReadCert(path string) (Cert, error) {
	der, err := cert.Read(path)
	if err != nil {
		return Cert{}, err
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return Cert{}, err
	}
	if time.Now().After(c.NotAfter) {
		return Cert{}, errors.New("this certificate has expired")
	}
	return Cert{cmp.Or(c.Subject.CommonName, filepath.Base(path)), Fingerprint(c), c.NotAfter.Unix()}, nil
}

// ReadSecret reads the secret from a file or standard input, so that it does not show in the process list.
func ReadSecret(path string) (string, error) {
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
		err = errors.New("the secret is empty")
	}
	return s, err
}
