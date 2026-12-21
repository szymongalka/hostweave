// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"
)

var NameRE = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,38}[a-zA-Z0-9])?$`)

type Token struct {
	ID         int    `json:"i"`
	Key        string `json:"k"`
	Inviter    int    `json:"n"`
	InviterKey string `json:"p"`
	Endpoint   string `json:"e"`
}

func EncodeToken(t Token) string {
	b, _ := json.Marshal(t)
	return "hostweave1." + base64.RawURLEncoding.EncodeToString(b)
}

func DecodeToken(s string) (t Token, err error) {
	bad := errors.New("nieprawidłowy token")
	raw, ok := strings.CutPrefix(strings.TrimSpace(s), "hostweave1.")
	b, e := base64.RawURLEncoding.DecodeString(raw)
	if !ok || e != nil || json.Unmarshal(b, &t) != nil || t.ID < 1 || t.ID > MaxHosts || t.Inviter < 1 || t.Inviter > MaxHosts || t.Endpoint == "" {
		return t, bad
	}
	if ValidPeer(t.InviterKey, t.Endpoint) != nil {
		return t, bad
	}
	return t, nil
}

func ValidPeer(pub, endpoint string) error {
	if b, err := base64.StdEncoding.DecodeString(pub); err != nil || len(b) != 32 {
		return errors.New("nieprawidłowy klucz publiczny")
	}
	if endpoint != "" {
		if _, err := netip.ParseAddrPort(endpoint); err != nil {
			return errors.New("nieprawidłowy adres publiczny " + endpoint)
		}
	}
	return nil
}

func NormEndpoint(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if a, err := netip.ParseAddr(s); err == nil {
		s = netip.AddrPortFrom(a, WGPort).String()
	}
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return "", errors.New("podaj publiczny adres IP, np. --endpoint 203.0.113.5")
	}
	return ap.String(), nil
}
