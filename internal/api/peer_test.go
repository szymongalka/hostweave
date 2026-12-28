// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"testing"
)

// A proxy for the internet cannot reach the other hosts.
func TestPeerIgnoresProxy(t *testing.T) {
	tr, ok := meshHTTP.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("the settings of the environment decide how to reach another host")
	}
}
