// SPDX-License-Identifier: AGPL-3.0-or-later

package system

import (
	"errors"
	"strings"
	"testing"
)

func TestGuard(t *testing.T) {
	want := errors.New("busy")
	if err := Guard(func() error { return want }); err != want {
		t.Fatal(err)
	}
	var m map[string]int
	err := Guard(func() error { m["a"] = 1; return nil })
	if err == nil || !strings.Contains(err.Error(), "nil map") || !strings.Contains(err.Error(), "TestGuard") {
		t.Fatal("the place of the panic is missing:", err)
	}
}
