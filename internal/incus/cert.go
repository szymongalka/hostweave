// SPDX-License-Identifier: AGPL-3.0-or-later

package incus

import (
	"errors"
	"net/url"

	"hostweave/internal/mesh"
)

const certPath = "/1.0/certificates"

// CertName begins the names of the certificates of the whole network.
const CertName = "hostweave-user-"

// Certs returns the fingerprints of the certificates that this Incus accepts.
func Certs() (map[string]bool, error) {
	var list []struct{ Fingerprint string }
	if err := Call("GET", certPath+"?recursion=1", nil, &list); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, c := range list {
		out[c.Fingerprint] = true
	}
	return out, nil
}

// AddCert gives the certificate full access to this Incus.
// The name must not look like TrustName, because that access is taken away together with a host.
func AddCert(c mesh.Cert) error {
	return Call("POST", certPath, map[string]any{"name": CertName + c.Name, "type": "client", "certificate": c.Data}, nil)
}

func RemoveCert(fingerprint string) error {
	if err := Call("DELETE", certPath+"/"+url.PathEscape(fingerprint), nil, nil); !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}
