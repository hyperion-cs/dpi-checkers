package subnetfilter

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/configtest"

	"go4.org/netipx"
)

func installGeoLiteFixture(t *testing.T) {
	t.Helper()
	cfg := config.Clone()
	configtest.UseGeolite(t, cfg, "../inetlookup/testdata/geolite2_csv")
	t.Cleanup(config.Override(cfg))
}

func compileAndRunFilter(ctx context.Context, sf *Compiler, source string) (*netipx.IPSet, error) {
	f, err := sf.Compile(source)
	if err != nil {
		return nil, err
	}
	return f.Run(ctx)
}

func TestFilterSets(t *testing.T) {
	installGeoLiteFixture(t)
	sf := New(inetutil.ResolveHost)
	for _, tt := range []struct {
		filter string
		want   []string
	}{
		{`country("au")`, []string{"1.0.0.0/24"}},
		{`country("ru", "au")`, []string{"1.0.0.0/24", "31.44.8.0/21", "37.9.64.0/24"}},
		{`org("google")`, []string{"1.179.112.0/20", "2.56.250.0/24", "34.0.128.0/19", "193.186.4.0/24"}},
		{`org("yandex")`, []string{"5.45.192.0/18", "31.44.8.0/21", "37.9.64.0/24"}},
		{`org("yandex") && country("ru")`, []string{"31.44.8.0/21", "37.9.64.0/24"}},
		{`org("yandex") || country("au")`, []string{"1.0.0.0/24", "5.45.192.0/18", "31.44.8.0/21", "37.9.64.0/24"}},
		{`subnet("31.44.8.1", "198.51.100.0/24", "34.0.128.1")`, []string{"31.44.8.0/24", "34.0.128.0/19", "198.51.100.0/24"}},
		{`as(13238, "31.44.8.1")`, []string{"5.45.192.0/18", "31.44.8.0/21", "37.9.64.0/24"}},
		{`org(13335, "31.44.8.1", " google ")`, []string{"1.0.0.0/24", "1.179.112.0/20", "2.56.250.0/24", "31.44.8.0/21", "34.0.128.0/19", "152.114.0.0/17", "193.186.4.0/24"}},
	} {
		t.Run(tt.filter, func(t *testing.T) {
			set, err := compileAndRunFilter(t.Context(), sf, tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			if got := set.Prefixes(); !slices.EqualFunc(got, tt.want, func(prefix netip.Prefix, want string) bool {
				return prefix.String() == want
			}) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestExplicitSubnetSkipsMetadataLookup(t *testing.T) {
	cfg := config.Clone()
	cfg.InetLookup.StartupTimeout = time.Second
	cfg.InetLookupGeoliteCsv = config.GeoliteCsvPaths{
		Asn:    filepath.Join(t.TempDir(), "missing-as.csv"),
		Region: filepath.Join(t.TempDir(), "missing-country.csv"),
		Names:  filepath.Join(t.TempDir(), "missing-names.csv"),
	}
	t.Cleanup(config.Override(cfg))
	set, err := compileAndRunFilter(t.Context(), New(nil), `subnet("198.51.100.0/24")`)
	if err != nil {
		t.Fatal(err)
	}
	if got := set.Prefixes(); !slices.Equal(got, []netip.Prefix{netip.MustParsePrefix("198.51.100.0/24")}) {
		t.Fatalf("got %v", got)
	}
}

func TestFilterRunCanceled(t *testing.T) {
	filter, err := New(inetutil.ResolveHost).Compile(`host("example.invalid")`)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := filter.Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context canceled", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		defer cancel()
		if _, err := filter.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got %v, want deadline exceeded", err)
		}
	})
}

func TestFilterRunConcurrentContexts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan context.Context, 2)
		release := make(chan struct{})
		sf := New(func(ctx context.Context, _ string) ([]net.IP, error) {
			started <- ctx
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return []net.IP{net.ParseIP("::ffff:192.0.2.1"), net.ParseIP("2001:db8::1")}, nil
			}
		})
		filter, err := sf.Compile(`host("example.invalid")`)
		if err != nil {
			t.Fatal(err)
		}
		canceled := make(chan error, 1)
		go func() {
			_, err := filter.Run(cancelCtx)
			canceled <- err
		}()
		go func() {
			set, err := filter.Run(t.Context())
			if err != nil {
				t.Error(err)
				return
			}
			for _, ip := range []string{"192.0.2.1", "2001:db8::1"} {
				if !set.Contains(netip.MustParseAddr(ip)) {
					t.Errorf("missing %s", ip)
				}
			}
		}()
		synctest.Wait()
		if len(started) != 2 {
			t.Errorf("got %d concurrent resolver calls, want 2", len(started))
		} else if first, second := <-started, <-started; first == second {
			t.Error("resolver calls received the same context")
		}
		cancel()
		synctest.Wait()
		select {
		case err := <-canceled:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("got %v, want context canceled", err)
			}
		default:
			t.Error("canceling the context did not stop its filter")
		}
		close(release)
		synctest.Wait()
	})
}

func TestFilterHostnameAndUsesHost(t *testing.T) {
	sf := New(nil)
	for _, tt := range []struct {
		filter   string
		host     string
		ok       bool
		usesHost bool
	}{
		{`host("example.invalid")`, "example.invalid", true, true},
		{`host("")`, "", true, true},
		{`host("example.invalid", "other.invalid")`, "", false, true},
		{`org("google") && host("example.invalid")`, "", false, true},
		{`org("google") || country("ru")`, "", false, false},
		{`subnet("192.0.2.0/24")`, "", false, false},
	} {
		t.Run(tt.filter, func(t *testing.T) {
			f, err := sf.Compile(tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			host, ok := f.Hostname()
			if host != tt.host || ok != tt.ok {
				t.Fatalf("Hostname = %q, %v, want %q, %v", host, ok, tt.host, tt.ok)
			}
			if got := f.UsesHost(); got != tt.usesHost {
				t.Fatalf("UsesHost = %v, want %v", got, tt.usesHost)
			}
		})
	}
	if _, err := sf.Compile("true"); err == nil {
		t.Fatal("scalar filter was accepted")
	}
}

func TestHostDistinguishesNotFoundFromResolverFailure(t *testing.T) {
	addr := netip.MustParseAddr("192.0.2.1")
	for _, dnsErr := range []*net.DNSError{
		{Err: "not found", IsNotFound: true},
		{Err: "timeout", IsTimeout: true},
		{Err: "temporary failure", IsTemporary: true},
	} {
		t.Run(dnsErr.Err, func(t *testing.T) {
			filter := New(func(_ context.Context, host string) ([]net.IP, error) {
				if host == "found.example" {
					return []net.IP{addr.AsSlice()}, nil
				}
				return nil, dnsErr
			})
			program, err := filter.Compile(`host("found.example", "other.example")`)
			if err != nil {
				t.Fatal(err)
			}
			set, err := program.Run(t.Context())
			if dnsErr.IsNotFound {
				if err != nil || !set.Contains(addr) {
					t.Fatalf("missing name discarded a valid result: %v, %v", set, err)
				}
			} else if !errors.Is(err, dnsErr) {
				t.Fatalf("resolver failure became a usable result: %v, %v", set, err)
			}
		})
	}
}

func TestFilterValidatesOrganizationAndAsn(t *testing.T) {
	installGeoLiteFixture(t)
	sf := New(nil)
	for _, filter := range []string{`org("   ")`, `as("google")`, `as(-1)`, `as(4_294_967_296)`, `org(-1)`} {
		if _, err := compileAndRunFilter(t.Context(), sf, filter); err == nil {
			t.Errorf("invalid filter succeeded: %s", filter)
		}
	}
	set, err := compileAndRunFilter(t.Context(), sf, "as(4_200_000_000)")
	if err != nil || len(set.Prefixes()) != 0 {
		t.Fatalf("32-bit ASN lookup failed: %v, %v", set, err)
	}
}
