// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

var nameRE = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,38}[a-zA-Z0-9])?$`)

// ValidHostName checks the name of a new host. In firewall rules "all" means every host.
func ValidHostName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid host name %q; use up to 40 letters a-z, digits, dots or hyphens, and start and end with a letter or digit", name)
	}
	if strings.EqualFold(name, "all") {
		return fmt.Errorf("a host cannot be called %s, because in firewall rules it means every host; choose another name", name)
	}
	return nil
}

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
	bad := errors.New("invalid token")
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
		return errors.New("invalid public key")
	}
	if endpoint != "" {
		if n, err := NormEndpoint(endpoint); err != nil || n != endpoint {
			return fmt.Errorf("invalid public address %s", endpoint)
		}
	}
	return nil
}

// NormEndpoint adds the default port to a public address or domain name.
func NormEndpoint(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	bad := errors.New("give a public IP address or a domain name, for example --endpoint 203.0.113.5")
	ap, err := netip.ParseAddrPort(s)
	if a, e := netip.ParseAddr(s); e == nil {
		ap, err = netip.AddrPortFrom(a, WGPort), nil
	}
	if err == nil && ap.Port() > 0 {
		// Other hosts could never reach such an address. A private one works between hosts in one local network.
		a := ap.Addr().Unmap()
		if !a.IsGlobalUnicast() || a.Zone() != "" {
			return "", bad
		}
		if internal(netip.PrefixFrom(a, a.BitLen())) {
			return "", fmt.Errorf("address %s is inside the Hostweave network; give the one at which the host can be reached without it", a)
		}
		return netip.AddrPortFrom(a, ap.Port()).String(), nil
	}
	host, port, found := strings.Cut(strings.ToLower(s), ":")
	if !found {
		port = strconv.Itoa(WGPort)
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || len(host) > 253 || !DomainRE.MatchString(host) || digits.MatchString(host) {
		return "", bad
	}
	return host + ":" + strconv.FormatUint(n, 10), nil
}

var digits = regexp.MustCompile(`\.[0-9]+$`) // a mistyped address, not a name

var shared = netip.MustParsePrefix("100.64.0.0/10") // between a provider and its customers, and inside this network

// IsPublic reports whether the address means the same host everywhere on the internet.
func IsPublic(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !shared.Contains(a)
}

// IsName reports whether the endpoint uses a domain name instead of an address.
func IsName(endpoint string) bool {
	_, err := netip.ParseAddrPort(endpoint)
	return endpoint != "" && err != nil
}
