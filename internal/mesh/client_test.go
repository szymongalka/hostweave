// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"math/rand/v2"
	"reflect"
	"testing"
)

func TestMergeClientCommutative(t *testing.T) {
	for range 20000 {
		mk := func() Client {
			return Client{IP: "100.96.0.5", Name: string(rune('a' + rand.IntN(3))), Created: rand.Int64N(3), Updated: rand.Int64N(3), Deleted: rand.IntN(2) == 0}
		}
		a, b := mk(), mk()
		if x, y := mergeClient(a, b), mergeClient(b, a); !reflect.DeepEqual(x, y) {
			t.Fatalf("%+v %+v -> %+v / %+v", a, b, x, y)
		}
	}
}

func TestRemovedClientStaysRemoved(t *testing.T) {
	gone := Client{IP: "100.96.0.5", Created: 1, Updated: 2, Deleted: true}
	rekeyed := Client{IP: "100.96.0.5", Created: 1, Updated: 3, PubKey: testKey}
	if !mergeClient(gone, rekeyed).Deleted || !mergeClient(rekeyed, gone).Deleted {
		t.Fatal("zmiana klucza przywróciła usuniętego klienta")
	}
}

const testKey = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
