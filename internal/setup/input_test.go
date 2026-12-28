// SPDX-License-Identifier: AGPL-3.0-or-later

package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hostweave/internal/mesh"
	"hostweave/internal/system"
)

const testPeerKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

func tempState(t *testing.T) {
	t.Helper()
	old := system.StateDir
	system.StateDir = t.TempDir()
	t.Cleanup(func() { system.StateDir = old })
}

func joinTestToken() string {
	return mesh.EncodeToken(mesh.Token{ID: 2, Key: "one-time", Inviter: 1, InviterKey: testPeerKey, Endpoint: "203.0.113.5:51820"})
}

func TestInitInputErrors(t *testing.T) {
	tempState(t)
	for _, tt := range []struct {
		name, host, endpoint, want string
	}{
		{"bad endpoint", "waw", "not-an-address", "public IP address"},
		{"missing endpoint", "waw", "", "--endpoint"},
		{"bad name", "bad name", "203.0.113.5", "letters a-z"},
		{"underscore", "bad_name", "203.0.113.5:51820", "letters a-z"},
		{"system name of a cloud host", "ip-10-20-30-40.eu-central-1.compute.internal", "203.0.113.5", "up to 40"}, // the default --name
		{"hyphen at the end", "waw-", "203.0.113.5", "start and end with a letter or digit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := Init(tt.host, tt.endpoint)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Init(%q, %q) = %v, want %q", tt.host, tt.endpoint, err, tt.want)
			}
		})
	}
}

func TestInitAlreadyInNetwork(t *testing.T) {
	tempState(t)
	if err := os.WriteFile(filepath.Join(system.StateDir, "local.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Init("waw", "203.0.113.5"); err == nil || !strings.Contains(err.Error(), "already in a network") {
		t.Fatal(err)
	}
}

func TestJoinInputErrors(t *testing.T) {
	tempState(t)
	token := joinTestToken()
	for _, tt := range []struct {
		name, token, host, endpoint, want string
	}{
		{"broken token", "hostweave1.broken", "waw", "", "invalid token"},
		{"garbage token", "not-a-token", "waw", "", "invalid token"},
		{"bad endpoint", token, "waw", "not-an-address", "public IP address"},
		{"bad name", token, "bad name", "203.0.113.5", "letters a-z"},
		{"missing name", token, "", "", "letters a-z"},
		{"name of every host", token, "all", "203.0.113.5", "every host"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := Join(tt.token, tt.host, tt.endpoint)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Join(%q, %q, %q) = %v, want %q", tt.token, tt.host, tt.endpoint, err, tt.want)
			}
		})
	}
}

func TestJoinAlreadyInNetwork(t *testing.T) {
	tempState(t)
	if err := os.WriteFile(filepath.Join(system.StateDir, "local.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Join(joinTestToken(), "waw", "203.0.113.5"); err == nil || !strings.Contains(err.Error(), "already in a network") {
		t.Fatal(err)
	}
}
