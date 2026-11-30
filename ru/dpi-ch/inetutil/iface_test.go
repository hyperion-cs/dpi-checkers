package inetutil

import (
	"net/netip"
	"testing"
)

func TestClassifyIp(t *testing.T) {
	for _, test := range []struct {
		ip   string
		want IpKind
	}{
		{"127.255.255.255", IpLoopback},
		{"::1", IpLoopback},
		{"172.16.0.0", IpPrivate},
		{"172.31.255.255", IpPrivate},
		{"fd00::1", IpPrivate},
		{"::ffff:192.168.1.1", IpPrivate},
		{"169.254.1.1", IpLinkLocal},
		{"fe80::1%eth0", IpLinkLocal},
		{"100.64.0.0", IpShared},
		{"::ffff:100.127.255.255", IpShared},
		{"100.63.255.255", ""},
		{"100.128.0.0", ""},
		{"172.15.255.255", ""},
		{"172.32.0.0", ""},
		{"2001:4860:4860::8888", ""},
		{"224.0.0.1", ""},
		{"0.0.0.0", IpUnspecified},
		{"::", IpUnspecified},
		{"::ffff:0.0.0.0", IpUnspecified},
	} {
		ip := netip.MustParseAddr(test.ip)
		if got := ClassifyIp(ip); got != test.want {
			t.Errorf("ClassifyIp(%s) = %q, want %q", ip, got, test.want)
		}
	}

	for _, tc := range []struct {
		ip        string
		local     bool
		nonPublic bool
	}{
		{"0.0.0.0", false, true},
		{"::", false, true},
		{"127.0.0.1", true, true},
		{"192.168.1.1", true, true},
		{"169.254.1.1", true, true},
		{"100.64.0.1", true, true},
		{"1.1.1.1", false, false},
	} {
		ip := netip.MustParseAddr(tc.ip)
		if got := IsLocalIp(ip); got != tc.local {
			t.Errorf("IsLocalIp(%s) = %v, want %v", ip, got, tc.local)
		}
		if got := IsNonPublicIp(ip); got != tc.nonPublic {
			t.Errorf("IsNonPublicIp(%s) = %v, want %v", ip, got, tc.nonPublic)
		}
	}
}
