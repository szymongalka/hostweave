// SPDX-License-Identifier: AGPL-3.0-or-later

// Package profile builds WireGuard configurations for user devices.
package profile

import (
	"fmt"
	"net"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"rsc.io/qr"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

func Text(c mesh.Client, h mesh.Host, s mesh.Settings, priv string) string {
	host, _, _ := net.SplitHostPort(h.Endpoint)
	dns := ""
	if len(s.DNS) > 0 {
		dns = "DNS = " + strings.Join(append(slices.Clone(s.DNS), s.Search...), ", ") + "\n"
	}
	return fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
MTU = %d
%s
[Peer]
PublicKey = %s
Endpoint = %s
AllowedIPs = 100.64.0.0/10, 172.16.0.0/16
PersistentKeepalive = %d
`, priv, c.IP, mesh.InnerMTU, dns, h.PubKey, net.JoinHostPort(host, strconv.Itoa(mesh.ClientPort)), c.Keepalive)
}

// Path names the file after the host, because devices use it as the connection name; Linux allows 15 characters.
// No host name contains "_", so the short form never equals the name of another host.
func Path(c mesh.Client, h mesh.Host) string {
	host := strings.ToLower(h.Name)
	if len(host) > 15 {
		host = fmt.Sprintf("host_%d", h.ID)
	}
	return filepath.Join(c.User, c.Name, host+".conf")
}

func Write(dir string, c mesh.Client, hosts []mesh.Host, s mesh.Settings, priv string) ([]string, error) {
	var out []string
	for _, h := range hosts {
		p := filepath.Join(dir, Path(c, h))
		if err := system.WritePrivate(p, []byte(Text(c, h, s, priv))); err != nil {
			return out, err
		}
		out = append(out, p)
	}
	return out, nil
}

// QR draws the code in the terminal, two rows of modules per line.
func QR(text string) (string, error) {
	c, err := qr.Encode(text, qr.L)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for y := -2; y < c.Size+2; y += 2 {
		b.WriteString("\x1b[30;107m")
		for x := -2; x < c.Size+2; x++ {
			switch top, bot := c.Black(x, y), c.Black(x, y+1); {
			case top && bot:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bot:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String(), nil
}
