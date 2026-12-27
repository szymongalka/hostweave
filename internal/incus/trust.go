// SPDX-License-Identifier: AGPL-3.0-or-later

package incus

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// TrustName names the access given to another host for moving instances. RevokeTrust finds it by this name.
func TrustName(host int) string { return fmt.Sprintf("%s%d", trustPrefix(host), time.Now().Unix()) }

func trustPrefix(host int) string { return fmt.Sprintf("hostweave-h%d-", host) }

// RevokeAll takes away every access given through the network: of its hosts and of its certificates.
func RevokeAll() error {
	return revoke(func(name string) bool { return strings.HasPrefix(name, CertName) || anyHost.MatchString(name) })
}

var anyHost = regexp.MustCompile("^" + strings.Replace(trustPrefix(0), "0", "[0-9]+", 1))

// RevokeTrust takes access to this Incus away from the hosts: their certificates and tokens not used yet.
func RevokeTrust(hosts []int) error {
	if len(hosts) == 0 {
		return nil
	}
	return revoke(func(name string) bool {
		for _, h := range hosts {
			if strings.HasPrefix(name, trustPrefix(h)) {
				return true
			}
		}
		return false
	})
}

func revoke(revoked func(name string) bool) error {
	// Tokens first, so that none turns into a certificate after the certificates were checked.
	var ops map[string][]struct {
		ID, Class string
		Metadata  struct{ Request struct{ Name string } }
	}
	if err := Call("GET", "/1.0/operations?recursion=1", nil, &ops); err != nil {
		return err
	}
	var errs []error
	remove := func(path string) {
		if err := Call("DELETE", path, nil, nil); err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, err)
		}
	}
	for _, op := range ops["running"] {
		if op.Class == "token" && revoked(op.Metadata.Request.Name) {
			remove("/1.0/operations/" + url.PathEscape(op.ID))
		}
	}
	var certs []struct{ Name, Fingerprint string }
	if err := Call("GET", "/1.0/certificates?recursion=1", nil, &certs); err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, c := range certs {
		if revoked(c.Name) {
			remove("/1.0/certificates/" + url.PathEscape(c.Fingerprint))
		}
	}
	return errors.Join(errs...)
}
