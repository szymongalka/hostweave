// SPDX-License-Identifier: AGPL-3.0-or-later

package instances

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
)

// Cert adds or removes a certificate that opens Incus on every host.
func (k *Keeper) Cert(r api.CertReq) (mesh.Cert, error) {
	k.Lock()
	defer k.Unlock()
	var c mesh.Cert
	switch r.Action {
	case "add":
		var err error
		if c, err = mesh.NewCert(r.Name, r.Data); err != nil {
			return c, err
		}
		if c.Expired(time.Now()) {
			return c, errors.New("this certificate has expired")
		}
		if old, ok := k.State.Certs[c.Fingerprint]; ok && old.Deleted {
			return c, errors.New("this certificate was removed and cannot be used again; create a new one")
		} else if ok {
			return c, errors.New("this certificate is already added")
		}
		for _, o := range k.State.CertList() {
			if o.Name == c.Name {
				return c, fmt.Errorf("certificate %s already exists", c.Name)
			}
		}
		c.Created = mesh.Stamp(0)
		c.Updated = c.Created
	case "remove":
		var ok bool
		if c, ok = k.State.Certs[r.Fingerprint]; !ok || c.Deleted {
			return c, errors.New("no such certificate")
		}
		c.Deleted, c.Updated = true, mesh.Stamp(c.Updated)
	default:
		return c, errors.New("unknown action")
	}
	k.State.Certs[c.Fingerprint] = c
	k.Save()
	k.Poke()
	return c, nil
}

// syncCerts brings the certificates in Incus in line with the registry. It leaves all others alone.
func (k *Keeper) syncCerts() error {
	have, err := incus.Certs()
	if err != nil {
		return err
	}
	k.Lock()
	certs := slices.SortedFunc(maps.Values(k.State.Certs), func(x, y mesh.Cert) int { return int(min(1, max(-1, x.Created-y.Created))) })
	k.Unlock()
	var errs []error
	accepted := []string{}
	for _, c := range certs {
		on := have[c.Fingerprint]
		var err error
		switch {
		case c.Deleted && on:
			err = incus.RemoveCert(c.Fingerprint)
		case !c.Deleted && !on && !c.Expired(time.Now()):
			err = incus.AddCert(c)
		default:
			if on {
				accepted = append(accepted, c.Fingerprint)
			}
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, err))
		}
		if (err != nil) == on { // still there, or just added
			accepted = append(accepted, c.Fingerprint)
		}
	}
	slices.Sort(accepted)
	k.Lock()
	if !slices.Equal(k.accepted, accepted) {
		k.accepted = accepted
		k.Poke()
	}
	k.Unlock()
	return errors.Join(errs...)
}

// Certs lists the valid certificates and the fingerprints of the removed ones.
func (k *Keeper) Certs() (valid []mesh.Cert, removed []string) {
	k.Lock()
	defer k.Unlock()
	for f, c := range k.State.Certs {
		if c.Deleted {
			removed = append(removed, f)
		}
	}
	return k.State.CertList(), removed
}
