// SPDX-License-Identifier: AGPL-3.0-or-later

package cert

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"software.sslmate.com/src/go-pkcs12"

	"hostweave/internal/mesh"
)

func TestIssue(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	var sent mesh.Cert
	f, err := issue("jan-laptop", dir, func(c mesh.Cert) error { sent = c; return nil })
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(f.Path); st.Mode().Perm() != 0o600 {
		t.Fatal("others can read the key", st.Mode())
	}
	_, x, err := pkcs12.Decode(b, f.Password)
	if err != nil || !bytes.Equal(x.Raw, sent.Data) || mesh.ValidCert(sent) != nil {
		t.Fatal("the file and the network have different certificates", err)
	}
	if len(x.ExtKeyUsage) != 1 || x.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || x.IsCA {
		t.Fatal("the certificate can do more than log in")
	}
	if _, _, err := pkcs12.Decode(b, ""); err == nil {
		t.Fatal("the file opens without the password")
	}

	if _, err := issue("jan-laptop", dir, func(mesh.Cert) error { t.Fatal("added without a file"); return nil }); !errors.Is(err, os.ErrExist) {
		t.Fatal("overwrote an existing file", err)
	}
	if _, err := issue("other", dir, func(mesh.Cert) error { return errors.New("refused") }); err == nil {
		t.Fatal("the refusal got lost")
	}
	if _, err := os.Stat(filepath.Join(dir, "other.p12")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a useless file was left")
	}
	if _, err := issue("../x", dir, nil); err == nil {
		t.Fatal("the name led outside the directory")
	}
}

// openssl and many tools save the key in front of the certificate.
func TestRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jan.pem")
	block := func(kind, data string) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: []byte(data)}))
	}
	for _, c := range []struct{ file, want string }{
		{block("CERTIFICATE", "jan"), "jan"},
		{block("PRIVATE KEY", "secret") + block("CERTIFICATE", "jan") + block("CERTIFICATE", "issuer"), "jan"},
		{block("PRIVATE KEY", "secret"), ""},
		{"text", ""},
	} {
		if err := os.WriteFile(path, []byte(c.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := Read(path); string(got) != c.want || (err == nil) != (c.want != "") {
			t.Errorf("got %q %v, want %q from\n%s", got, err, c.want, c.file)
		}
	}
}
