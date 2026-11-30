package inetlookup

import (
	"errors"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/configtest"
)

func TestParseMailExternalIp(t *testing.T) {
	tests := []struct {
		body string
		want string
	}{
		{`(none)({"ipAddress": "31.44.8.1", "xForwardedFor": "(none)"})`, "31.44.8.1"},
		{" \n(none)({\"ipAddress\":\"31.44.8.1\",\"xForwardedFor\":\"127.0.0.1\"})\n", "31.44.8.1"},
		{"", ""},
		{`{"ipAddress":"31.44.8.1"}`, ""},
		{`callback({"ipAddress":"31.44.8.1"})`, ""},
		{`(none)({"ipAddress":"31.44.8.1"}`, ""},
		{`(none)()`, ""},
		{`(none)({)`, ""},
		{`(none)({"xForwardedFor":"31.44.8.1"})`, ""},
		{`(none)({"ipAddress":"127.0.0.1","xForwardedFor":"31.44.8.1"})`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.body, func(t *testing.T) {
			got, err := parseMailExternalIp([]byte(tt.body))
			if tt.want == "" {
				if err == nil || got.IsValid() {
					t.Fatalf("got %v, %v; want zero address and error", got, err)
				}
				return
			}
			if err != nil || got.String() != tt.want {
				t.Fatalf("got %v, %v; want %s", got, err, tt.want)
			}
		})
	}
}

func TestParseExternalIp(t *testing.T) {
	tests := []struct {
		ip      string
		wantErr bool
	}{
		{"", true},
		{"not an ip", true},
		{"127.0.0.1", true},
		{"127.42.0.1", true},
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"192.168.1.1", true},
		{"169.254.1.1", true},
		{"100.64.0.0", true},
		{"100.127.255.255", true},
		{"0.0.0.0", true},
		{"224.0.0.1", true},
		{"255.255.255.255", true},
		{"::1", true},
		{"::", true},
		{"fc00::1", true},
		{"fd00::1", true},
		{"fe80::1", true},
		{"ff02::1", true},
		{"::ffff:127.0.0.1", true},
		{"::ffff:192.168.1.1", true},
		{"::ffff:100.64.0.1", true},
		{"31.44.8.1", false},
		{"100.63.255.255", false},
		{"100.128.0.0", false},
		{"172.15.255.255", false},
		{"172.32.0.0", false},
		{"2001:4860:4860::8888", false},
		{"::ffff:31.44.8.1", false},
	}
	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			got, err := parseExternalIp(tt.ip)
			if (err != nil) != tt.wantErr {
				t.Fatalf("got %v, %v; want error: %v", got, err, tt.wantErr)
			}
			if tt.wantErr {
				if got.IsValid() {
					t.Fatalf("got %v on error, want zero address", got)
				}
				return
			}
			if want := netip.MustParseAddr(tt.ip); got != want {
				t.Fatalf("got %v, want %v", got, want)
			}
		})
	}
}

func TestLookupIpInfoKeepsLocalResultsWithoutProvider(t *testing.T) {
	cfg := config.Clone()
	cfg.DataDir = t.TempDir()
	cfg.InetLookup.StartupTimeout = time.Second
	cfg.InetLookup.UpdatesEnabled = false
	cfg.InetLookupGeoliteCsv = config.GeoliteCsvPaths{
		Asn:    filepath.Join(cfg.DataDir, "missing-as.csv"),
		Region: filepath.Join(cfg.DataDir, "missing-country.csv"),
		Names:  filepath.Join(cfg.DataDir, "missing-names.csv"),
	}
	t.Cleanup(config.Override(cfg))

	var lookup Lookup
	local := netip.MustParseAddr("::ffff:192.168.1.1")
	public := netip.MustParseAddr("8.8.8.8")
	loopback := netip.MustParseAddr("::1")
	wantLocal := IpInfo{Ip: local, IpKind: inetutil.IpPrivate}
	wantLoopback := IpInfo{Ip: loopback, IpKind: inetutil.IpLoopback}

	items, err := lookup.IpInfo(t.Context(), local, loopback)
	if err != nil || len(items) != 2 || items[0] != wantLocal || items[1] != wantLoopback {
		t.Fatalf("local lookup = %+v, %v", items, err)
	}

	items, err = lookup.IpInfo(t.Context(), local, public, loopback, public)
	if !errors.Is(err, ErrUnavailable) || len(items) != 4 ||
		items[0] != wantLocal || items[1] != (IpInfo{Ip: public}) || items[2] != wantLoopback || items[3] != (IpInfo{Ip: public}) {
		t.Fatalf("mixed lookup = %+v, %v", items, err)
	}
}

func TestMappedAddressesUseTheSameMetadata(t *testing.T) {
	cfg := configtest.ReadYaml(t, "{}")
	configtest.UseGeolite(t, cfg, "testdata/geolite2_csv")
	t.Cleanup(config.Override(cfg))

	var lookup Lookup
	plain := netip.MustParseAddr("31.44.8.1")
	mapped := netip.MustParseAddr("::ffff:31.44.8.1")
	infos, err := lookup.IpInfo(t.Context(), plain, mapped)
	if err != nil || infos[1].Ip != mapped || infos[0].Asn == 0 {
		t.Fatalf("lookup failed: %+v, %v", infos, err)
	}
	infos[1].Ip = plain
	if infos[0] != infos[1] {
		t.Fatalf("inconsistent metadata: %+v", infos)
	}
	for _, query := range []func(netip.Addr) ([]netip.Prefix, error){
		func(ip netip.Addr) ([]netip.Prefix, error) {
			set, err := lookup.AsnCidrs(t.Context(), nil, []netip.Addr{ip})
			if err != nil {
				return nil, err
			}
			return set.Prefixes(), nil
		},
		func(ip netip.Addr) ([]netip.Prefix, error) {
			set, err := lookup.OrgCidrs(t.Context(), nil, nil, []netip.Addr{ip})
			if err != nil {
				return nil, err
			}
			return set.Prefixes(), nil
		},
	} {
		want, err := query(plain)
		if err != nil || len(want) == 0 {
			t.Fatalf("IPv4 query failed: %v, %v", want, err)
		}
		got, err := query(mapped)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("mapped query returned %v, %v, want %v", got, err, want)
		}
	}
}
