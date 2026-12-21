// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"net/http/httptest"
	"testing"
)

func TestDecodePacked(t *testing.T) {
	try := func(body []byte) (string, bool) {
		r := httptest.NewRequest("POST", "/sync", bytes.NewReader(body))
		r.Header.Set("Content-Encoding", "gzip")
		return Decode[string](httptest.NewRecorder(), r)
	}
	if s, ok := try(Pack([]byte(`"abc"`))); !ok || s != "abc" {
		t.Fatal(s, ok)
	}
	if _, ok := try([]byte(`"abc"`)); ok {
		t.Fatal("przyjęto dane, które nie są skompresowane")
	}
}
