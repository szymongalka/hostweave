// SPDX-License-Identifier: AGPL-3.0-or-later

package agent

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"hostweave/internal/api"
	"hostweave/internal/incus"
	"hostweave/internal/mesh"
	"hostweave/internal/panel"
)

func (a *Agent) cert(r api.CertReq) (mesh.Cert, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
		if old, ok := a.state.Certs[c.Fingerprint]; ok && old.Deleted {
			return c, errors.New("this certificate was removed and cannot be used again; create a new one")
		} else if ok {
			return c, errors.New("this certificate is already added")
		}
		for _, o := range a.state.CertList() {
			if o.Name == c.Name {
				return c, fmt.Errorf("certificate %s already exists", c.Name)
			}
		}
		c.Created = mesh.Stamp(0)
		c.Updated = c.Created
	case "remove":
		var ok bool
		if c, ok = a.state.Certs[r.Fingerprint]; !ok || c.Deleted {
			return c, errors.New("no such certificate")
		}
		c.Deleted, c.Updated = true, mesh.Stamp(c.Updated)
	default:
		return c, errors.New("unknown action")
	}
	a.state.Certs[c.Fingerprint] = c
	a.save()
	a.poke()
	signal(a.incusKick)
	return c, nil
}

// syncCerts brings the certificates in Incus in line with the registry. It leaves all others alone.
func (a *Agent) syncCerts() error {
	have, err := incus.Certs()
	if err != nil {
		return err
	}
	a.mu.Lock()
	certs := slices.SortedFunc(maps.Values(a.state.Certs), func(x, y mesh.Cert) int { return int(min(1, max(-1, x.Created-y.Created))) })
	a.mu.Unlock()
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
	a.mu.Lock()
	if !slices.Equal(a.certs, accepted) {
		a.certs = accepted
		a.poke()
	}
	a.mu.Unlock()
	return errors.Join(errs...)
}

// panelCerts lets the same people into the panel: full access to Incus already means control over the hosts.
// The fingerprints of removed certificates come second.
func (a *Agent) panelCerts() (certs []panel.Cert, removed []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.state.CertList() {
		certs = append(certs, panel.Cert{Name: c.Name, Fingerprint: c.Fingerprint})
	}
	for f, c := range a.state.Certs {
		if c.Deleted {
			removed = append(removed, f)
		}
	}
	return certs, removed
}
