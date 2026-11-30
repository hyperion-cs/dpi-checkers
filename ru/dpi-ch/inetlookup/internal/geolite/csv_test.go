package geolite

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
)

var fixture *Data

func TestMain(m *testing.M) {
	var err error
	fixture, err = loadCsv(context.Background(), fixturePaths(), nil)
	if err != nil {
		panic(err)
	}

	code := m.Run()
	os.Exit(code)
}

func fixturePaths() config.GeoliteCsvPaths {
	return config.GeoliteCsvPaths{
		Asn:    "../../testdata/geolite2_csv/cidr2as_ipv4.csv",
		Region: "../../testdata/geolite2_csv/cidr2countryIso_ipv4.csv",
		Names:  "../../testdata/geolite2_csv/geonameId2country_en.csv",
	}
}

func installedFixture(t *testing.T, dir string) config.GeoliteCsvPaths {
	t.Helper()
	src := fixturePaths()
	dest := config.GeoliteCsvPaths{
		Asn:    filepath.Join(dir, "asn.csv"),
		Region: filepath.Join(dir, "country.csv"),
		Names:  filepath.Join(dir, "names.csv"),
	}
	for from, to := range map[string]string{
		src.Asn: dest.Asn, src.Region: dest.Region, src.Names: dest.Names,
	} {
		payload, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, to, payload)
	}
	return dest
}

func TestOpenReportsMissingAndMalformedCsv(t *testing.T) {
	paths := fixturePaths()
	paths.Names = filepath.Join(t.TempDir(), "geonameid-country.csv")
	p := NewProvider(Options{Read: paths, StartupTimeout: time.Second})
	if _, err := p.Snapshot(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing CSV returned %v", err)
	}

	const malformed = "geoname_id,locale_code,continent_code,continent_name,country_iso_code\ninvalid,en,EU,Europe,RU\n"
	if err := os.WriteFile(paths.Names, []byte(malformed), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Snapshot(t.Context()); err == nil || !strings.Contains(err.Error(), paths.Names) {
		t.Fatalf("malformed CSV should report its path, got %v", err)
	}
}

func TestIpInfoFixture(t *testing.T) {
	ip := netip.MustParseAddr("31.44.8.1")
	got := fixture.IpInfo(ip)
	want := IpInfo{
		Ip:         ip,
		Asn:        200351,
		Org:        "Yandex.Cloud LLC",
		Subnet:     netip.MustParsePrefix("31.44.8.0/24"),
		CountryIso: "RU",
	}

	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAsnsByIp(t *testing.T) {
	got := fixture.Asns([]netip.Addr{
		netip.MustParseAddr("31.44.8.24"),
		netip.MustParseAddr("193.186.4.17"),
	})
	want := []uint32{15169, 200350, 200351}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCidrsMatchingOrganization(t *testing.T) {
	got := fixture.OrgCidrs([]string{"google"}, nil, nil).Prefixes()
	want := []netip.Prefix{
		netip.MustParsePrefix("1.179.112.0/20"),
		netip.MustParsePrefix("2.56.250.0/24"),
		netip.MustParsePrefix("34.0.128.0/19"),
		netip.MustParsePrefix("193.186.4.0/24"),
	}

	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestStagedCsvLoadsWhilePublicationIsLocked(t *testing.T) {
	paths := fixturePaths()
	root := t.TempDir()
	lock := fileLockFor(root)
	lock <- struct{}{}
	defer func() { <-lock }()
	const validationTimeout = time.Second
	ctx, cancel := context.WithTimeout(t.Context(), validationTimeout)
	defer cancel()
	if _, err := loadCsv(ctx, paths, nil); err != nil {
		t.Fatalf("staged files could not be loaded while publication was locked: %v", err)
	}
}

func TestIpInfoUsesMostSpecificPrefixIncludingDefaultRoute(t *testing.T) {
	address := netip.MustParseAddr("192.0.2.1")
	empty := newData(nil, nil)
	if got := empty.IpInfo(address); got != (IpInfo{Ip: address}) {
		t.Fatalf("unmatched address = %+v", got)
	}

	broad := netip.MustParsePrefix("0.0.0.0/0")
	narrow := netip.MustParsePrefix("192.0.2.0/24")
	lookup := newData(
		[]cidr2As{{cidr: narrow, asn: 64501}, {cidr: broad, asn: 64500}},
		[]cidr2CountryIso{{cidr: broad, countryIso: "AA"}, {cidr: narrow, countryIso: "BB"}},
	)
	if got := lookup.IpInfo(address); got.Subnet != narrow || got.Asn != 64501 || got.CountryIso != "BB" {
		t.Fatalf("specific match = %+v", got)
	}
	if got := lookup.IpInfo(netip.MustParseAddr("198.51.100.1")); got.Subnet != broad || got.Asn != 64500 || got.CountryIso != "AA" {
		t.Fatalf("default route match = %+v", got)
	}
}

func TestAsnsAndOrgTermsKeepFirstOccurrence(t *testing.T) {
	lookup := newData([]cidr2As{
		{cidr: netip.MustParsePrefix("192.0.2.0/24"), asn: 64500, org: "First"},
		{cidr: netip.MustParsePrefix("198.51.100.0/24"), asn: 64501, org: "Second"},
		{cidr: netip.MustParsePrefix("203.0.113.0/24"), asn: 64500, org: "First"},
	}, nil)
	ips := []netip.Addr{
		netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("203.0.113.1"),
	}
	if got := lookup.Asns(ips); !slices.Equal(got, []uint32{64500, 64501}) {
		t.Fatalf("ASNs = %v", got)
	}
	if got := lookup.OrgTerms(ips, nil); !slices.Equal(got, []string{"First", "Second"}) {
		t.Fatalf("organizations = %v", got)
	}
}

func TestCsvAcceptsHighAsnAndIgnoresBlankOrganizations(t *testing.T) {
	paths := installedFixture(t, t.TempDir())
	const csv = "network,asn,org\n192.0.2.0/24,4200000000,   \n198.51.100.0/24,64501,Example\n"
	writeTestFile(t, paths.Asn, []byte(csv))
	lookup, err := loadCsv(t.Context(), paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	addr := netip.MustParseAddr("192.0.2.1")
	if got := lookup.IpInfo(addr).Asn; got != 4_200_000_000 {
		t.Fatalf("got ASN %d", got)
	}
	if got := lookup.OrgTerms([]netip.Addr{addr}, nil); len(got) != 0 {
		t.Fatalf("blank CSV organization produced search terms: %q", got)
	}
	if got := lookup.OrgCidrs([]string{"", "   "}, nil, nil).Prefixes(); len(got) != 0 {
		t.Fatalf("blank search terms matched %v", got)
	}
}
