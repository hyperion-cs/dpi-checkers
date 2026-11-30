//go:build linux

package inetutil

import (
	"slices"
	"testing"
)

func TestFallbackLocalInterfaceAddresses(t *testing.T) {
	want, err := LocalInterfaceAddresses()
	if err != nil {
		t.Fatalf("LocalInterfaceAddresses() failed: %v", err)
	}
	got, err := fallbackLocalInterfaceAddresses()
	if err != nil {
		t.Fatalf("fallbackLocalInterfaceAddresses() failed: %v", err)
	}
	for _, a := range got {
		if !IsLocalIp(a.Ip) {
			t.Errorf("unexpected non-local address: %+v", a)
		}
	}
	for _, w := range want {
		found := slices.ContainsFunc(got, func(g InterfaceAddress) bool {
			return g.Ip == w.Ip && (!w.Ip.Is4() || g.Name == w.Name)
		})
		if !found {
			t.Errorf("missing address %+v in fallback result %+v", w, got)
		}
	}
}
