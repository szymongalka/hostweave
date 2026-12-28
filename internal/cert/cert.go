// SPDX-License-Identifier: AGPL-3.0-or-later

// Package cert creates certificates with which people log in to Incus and the panel.
package cert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"software.sslmate.com/src/go-pkcs12"

	"hostweave/internal/api"
	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

const years = 2 // the panel gives the same

// File is a certificate with its key, ready to import into a browser. It exists only here.
type File struct {
	Cert           mesh.Cert
	Path, Password string
}

// Issue saves a new certificate in dir and adds it to the network.
// The file comes first, so that no host accepts a certificate whose key got lost.
func Issue(name, dir string) (File, error) {
	return issue(name, dir, func(c mesh.Cert) error {
		return api.Local("POST", "/cert", api.CertReq{Action: "add", Name: c.Name, Data: c.Data}, &c)
	})
}

func issue(name, dir string, add func(mesh.Cert) error) (File, error) {
	der, bundle, password, err := create(name, time.Now())
	if err != nil {
		return File{}, err
	}
	c, err := mesh.NewCert(name, der)
	if err != nil {
		return File{}, err
	}
	path := filepath.Join(dir, name+".p12")
	if err := system.WritePrivate(path, bundle); err != nil {
		return File{}, err
	}
	if err := add(c); unanswered(err) {
		return File{c, path, password}, fmt.Errorf("%w\nThe certificate may work anyway, see hostweave cert. If it is not there, delete %s; otherwise its password is %s", err, path, password)
	} else if err != nil {
		_ = os.Remove(path)
		return File{}, err
	}
	return File{c, path, password}, nil
}

// unanswered reports a request that reached the agent, or could have, but got no reply. It may have been carried out.
func unanswered(err error) bool {
	var request *url.Error
	var network *net.OpError
	return errors.As(err, &request) && !(errors.As(err, &network) && network.Op == "dial")
}

func create(name string, now time.Time) (der, bundle []byte, password string, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, "", err
	}
	t := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Hostweave " + name},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(years, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	if der, err = x509.CreateCertificate(rand.Reader, t, t, key.Public(), key); err != nil {
		return nil, nil, "", err
	}
	x, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, "", err
	}
	// macOS refuses files with newer encryption. It is the random password that keeps the key safe.
	password = rand.Text()
	bundle, err = pkcs12.LegacyDES.Encode(key, x, nil, password)
	return der, bundle, password, err
}

// Read returns the DER content of the first certificate in a PEM file, which may also hold its key.
func Read(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for p, rest := pem.Decode(b); p != nil; p, rest = pem.Decode(rest) {
		if p.Type == "CERTIFICATE" {
			return p.Bytes, nil
		}
	}
	return nil, fmt.Errorf("%s is not a PEM certificate", path)
}
