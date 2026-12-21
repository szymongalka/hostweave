// SPDX-License-Identifier: AGPL-3.0-or-later

package mesh

import (
	"math/rand/v2"
	"reflect"
	"testing"
)

func TestTargets(t *testing.T) {
	for in, want := range map[string]string{
		"all": "all", "HOSTS:22": "hosts:22/tcp", "100.80.0.5:443/tcp": "100.80.0.5:443/tcp",
		"100.80.0.5/24": "100.80.0.0/24", "172.16.0.9/32": "172.16.0.9", "instances:8000-8100/udp": "instances:8000-8100/udp",
	} {
		if got, err := ParseTarget(in); err != nil || got.String() != want {
			t.Errorf("%s -> %s, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "0.0.0.0/0", "192.168.1.1", "100.0.0.0/8", "172.16.0.0/12", "all:", "all:0", "all:80/icmp", "all:80 accept", "fd00::1", "::ffff:100.80.0.5", "100.80.0.5 } accept #"} {
		if got, err := ParseTarget(in); err == nil {
			t.Errorf("przyjęto %q jako %s", in, got)
		}
	}
}

func TestNewerCommutative(t *testing.T) {
	for range 5000 {
		mk := func() Access { return Access{Cur: Policy{Locked: []int{rand.IntN(3)}}, Updated: rand.Int64N(3)} }
		a, b := mk(), mk()
		if !reflect.DeepEqual(newer(a, b, a.Updated, b.Updated), newer(b, a, b.Updated, a.Updated)) {
			t.Fatalf("%+v %+v", a, b)
		}
	}
}
