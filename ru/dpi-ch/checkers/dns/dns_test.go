package dns

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/internal/testutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"golang.org/x/net/dns/dnsmessage"
)

func TestDnsPlainQueryTimeout(t *testing.T) {
	cfg := testutil.DnsConfig(t, "{}")
	cfg.Checkers.Dns.Resolve.PlainOpt.QueryTimeout = 50 * time.Millisecond
	t.Cleanup(config.Override(cfg))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := plainA(ctx, testutil.DnsServer(t, ""), "probe.example.", cfg.Checkers.Dns.Resolve.PlainOpt.QueryTimeout)
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("got %v, parent context: %v", err, ctx.Err())
	}
}

func silentQueryServer(t *testing.T) (addr string, queried <-chan struct{}) {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan struct{})
	var once sync.Once
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			if _, _, err := conn.ReadFrom(buf); err != nil {
				return
			}
			once.Do(func() { close(seen) })
		}
	}()
	t.Cleanup(func() { conn.Close(); <-done })
	return conn.LocalAddr().String(), seen
}

func TestDnsProviderTimeoutDelivery(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		addr, _ := silentQueryServer(t)
		cfg := testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    resolve:
      targets: [{host: probe.example}]
      providers:
        - name: first
          plain: {hosts: [%q]}
        - name: second
          plain: {hosts: [%q]}
`, addr, addr))
		cfg.Checkers.Dns.Resolve.PlainOpt.QueryTimeout = time.Second
		cfg.Checkers.Dns.Resolve.PlainOpt.ProviderTimeout = time.Nanosecond
		cfg.Checkers.Dns.Resolve.PlainOpt.Workers = 1
		t.Cleanup(config.Override(cfg))
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		seen := map[string]bool{}
		for item := range Prepare().PlainGochan(ctx) {
			if !slices.Contains(item.Errs, ErrProviderTimeout) {
				t.Errorf("%s: got %v, want provider timeout", item.Provider, item.Errs)
			}
			seen[item.Provider] = true
		}
		if ctx.Err() != nil || len(seen) != 2 {
			t.Fatalf("got %v, parent context: %v", seen, ctx.Err())
		}
	})

	t.Run("doh", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cfg := testutil.DnsConfig(t, `checkers:
  dns:
    resolve:
      targets: [{host: probe.example}]
      providers:
        - name: first
          doh: {hosts: [resolver.example]}
        - name: second
          doh: {hosts: [resolver.example]}
`)
			cfg.Checkers.Dns.Resolve.DohOpt.QueryTimeout = time.Second
			cfg.Checkers.Dns.Resolve.DohOpt.ProviderTimeout = 50 * time.Millisecond
			cfg.Checkers.Dns.Resolve.DohOpt.Workers = 1
			t.Cleanup(config.Override(cfg))

			plan := Prepare()
			plan.resolveHost = func(ctx context.Context, _ string) ([]net.IP, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			out := plan.DohGochan(ctx)
			// Leave the first verdict blocked until its virtual provider deadline has passed.
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			seen := map[string]bool{}
			for item := range out {
				if !slices.Contains(item.Errs, ErrProviderTimeout) {
					t.Errorf("%s: got %v, want provider timeout", item.Provider, item.Errs)
				}
				seen[item.Provider] = true
			}
			if ctx.Err() != nil || len(seen) != 2 {
				t.Fatalf("got %v, parent context: %v", seen, ctx.Err())
			}
		})
	})
}

func TestDnsProviderTimeoutKeepsErrorsInTargetOrder(t *testing.T) {
	first := testutil.DnsServer(t, "missing.example.")
	second := testutil.DnsServer(t, "missing.example.")
	silent := testutil.DnsServer(t, "")
	cfg := testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    resolve:
      targets:
        - host: missing.example.
        - {host: "192.0.2.1", filter: 'subnet("198.51.100.0/24")'}
      providers:
        - name: local
          plain: {hosts: [%q, %q, %q]}
`, first, second, silent))
	cfg.Checkers.Dns.Resolve.PlainOpt.QueryTimeout = time.Second
	cfg.Checkers.Dns.Resolve.PlainOpt.ProviderTimeout = 100 * time.Millisecond
	t.Cleanup(config.Override(cfg))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	count := 0
	for item := range Prepare().PlainGochan(ctx) {
		count++
		if want := ([]error{ErrNxdomainSpoofing, ErrProviderTimeout}); !slices.Equal(item.Errs, want) {
			t.Errorf("got %v, want %v", item.Errs, want)
		}
	}
	if count != 1 || ctx.Err() != nil {
		t.Fatalf("received %d results, parent context: %v", count, ctx.Err())
	}
}

func TestDnsProviderCancellation(t *testing.T) {
	addr, queried := silentQueryServer(t)
	testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    resolve:
      targets: [{host: probe.example.}]
      providers:
        - name: local
          plain: {hosts: [%q]}
`, addr))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out := Prepare().PlainGochan(ctx)
	select {
	case <-queried:
		cancel()
	case <-time.After(time.Second):
		t.Fatal("DNS worker did not issue query")
	}
	done := make(chan struct{})
	go func() {
		for range out {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("DNS workers did not stop after cancellation")
	}
}

func TestDnsDohBodyTimeout(t *testing.T) {
	const bodyTimeout = 50 * time.Millisecond

	cfg := testutil.DnsConfig(t, "{}")
	cfg.InetUtil.Fingerprint = "chrome"
	cfg.Checkers.Dns.Resolve.DohOpt.QueryTimeout = bodyTimeout
	t.Cleanup(config.Override(cfg))
	plan := Prepare()
	for _, connectionClose := range []bool{false, true} {
		t.Run(fmt.Sprintf("connection-close=%v", connectionClose), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				r.Body.Close()
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				closeHeader := ""
				if connectionClose {
					closeHeader = "Connection: close\r\n"
				}
				fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n%s\r\n", closeHeader)
				io.Copy(io.Discard, conn)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			addr := netip.MustParseAddrPort(server.Listener.Addr().String())
			err := plan.dohRaw(ctx, "probe.example", inetutil.TlsConnOpt{
				Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
			})
			if err != inetutil.ErrTcpReadTimeout || ctx.Err() != nil {
				t.Fatalf("got %v, parent context: %v", err, ctx.Err())
			}
		})
	}
}

func TestDohHttpStatus(t *testing.T) {
	cfg := testutil.DnsConfig(t, "{}")
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))
	plan := Prepare()

	for _, status := range []int{http.StatusOK, http.StatusNoContent, http.StatusMultipleChoices - 1, http.StatusMultipleChoices, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer server.Close()
			addr := netip.MustParseAddrPort(server.Listener.Addr().String())
			var want error
			if status >= http.StatusMultipleChoices {
				want = ErrDohNon2xxResp
			}
			if err := plan.dohRaw(t.Context(), "probe.example", inetutil.TlsConnOpt{
				Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
			}); err != want {
				t.Fatalf("DoH HTTP %d returned %v, want %v", status, err, want)
			}
		})
	}
}

func TestDohSupportsHttp2OnlyServer(t *testing.T) {
	cfg := testutil.DnsConfig(t, "{}")
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))
	plan := Prepare()

	var (
		gotMajor       int
		gotContentType string
		gotQuery       dnsmessage.Message
	)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMajor = r.ProtoMajor
		gotContentType = r.Header.Get("Content-Type")
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			return
		}
		if err := gotQuery.Unpack(body); err != nil {
			t.Errorf("unpack DNS query: %v", err)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	server.EnableHTTP2 = true
	server.TLS = &tls.Config{NextProtos: []string{"h2"}}
	server.StartTLS()
	defer server.Close()

	addr := netip.MustParseAddrPort(server.Listener.Addr().String())
	if err := plan.dohRaw(t.Context(), "probe.example", inetutil.TlsConnOpt{
		Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
	}); err != nil {
		t.Fatalf("dohRaw over HTTP/2 failed: %v", err)
	}
	if gotMajor != 2 || gotContentType != "application/dns-message" ||
		len(gotQuery.Questions) != 1 || gotQuery.Questions[0].Name.String() != "probe.example." {
		t.Fatalf("unexpected DoH HTTP/2 request: proto=HTTP/%d content-type=%q questions=%+v",
			gotMajor, gotContentType, gotQuery.Questions)
	}
}

func TestDohBootstrapTimeouts(t *testing.T) {
	const (
		queryTimeout = 100 * time.Millisecond
		firstLookup  = 30 * time.Millisecond
		filterLookup = 20 * time.Millisecond
		shortBudget  = 60 * time.Millisecond
		cancelAfter  = 10 * time.Millisecond
		bootstrap    = "resolver.example"
		filterHost   = "address.example"
		filter       = `host("address.example") || host("another.example")`
	)
	for _, tc := range []struct {
		name         string
		providerTime time.Duration
		cancel       bool
		elapsed      time.Duration
		want         error
	}{
		{name: "query timeout", providerTime: time.Second, elapsed: queryTimeout, want: context.DeadlineExceeded},
		{name: "provider timeout", providerTime: shortBudget, elapsed: shortBudget, want: ErrProviderTimeout},
		{name: "equal timeouts", providerTime: queryTimeout, elapsed: queryTimeout, want: ErrProviderTimeout},
		{name: "canceled", providerTime: time.Second, cancel: true, elapsed: firstLookup + filterLookup + cancelAfter, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				pctx, pcancel := context.WithTimeoutCause(ctx, tc.providerTime, ErrProviderTimeout)
				defer pcancel()
				start := time.Now()
				var hosts []string
				lookup := func(ctx context.Context, host string) ([]net.IP, error) {
					hosts = append(hosts, host)
					switch host {
					case bootstrap:
						time.Sleep(firstLookup)
					case filterHost:
						time.Sleep(filterLookup)
					default:
						if tc.cancel {
							time.AfterFunc(cancelAfter, cancel)
						}
						<-ctx.Done()
						return nil, ctx.Err()
					}
					return []net.IP{net.IPv4(192, 0, 2, 1)}, nil
				}

				var p Plan
				p.cfg.Checkers.Dns.Resolve.DohOpt.QueryTimeout = queryTimeout
				p.filters = &sync.Map{}
				p.resolveHost = lookup
				_, err := p.dohBootstrap(pctx, bootstrap, filter)
				if !slices.Equal(hosts, []string{bootstrap, filterHost, "another.example"}) {
					t.Fatalf("unexpected DNS lookup order: %v", hosts)
				}
				if elapsed := time.Since(start); !errors.Is(err, tc.want) || elapsed != tc.elapsed {
					t.Fatalf("got %v after %v, want %v after %v", err, elapsed, tc.want, tc.elapsed)
				}
			})
		})
	}
}

func TestDohBootstrapPreservesInitialLookupError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const queryTimeout = 100 * time.Millisecond
		lookupError := &net.DNSError{Err: "lookup timed out", IsTimeout: true}
		lookup := func(ctx context.Context, host string) ([]net.IP, error) {
			<-ctx.Done()
			return nil, lookupError
		}
		var p Plan
		p.cfg.Checkers.Dns.Resolve.DohOpt.QueryTimeout = queryTimeout
		p.filters = &sync.Map{}
		p.resolveHost = lookup
		_, err := p.dohBootstrap(t.Context(), "resolver.example", "")
		if err != lookupError {
			t.Fatalf("bootstrap returned %v, want the DNS lookup error", err)
		}
	})
}

func TestDohStatusDoesNotHideAnotherProbeTimeout(t *testing.T) {
	status := ErrDohNon2xxResp
	timeout := inetutil.ErrTcpReadTimeout
	if got := NormalizeErrors(status, status); !OnlyHttpStatus(got) {
		t.Fatalf("repeated HTTP status was treated as a second error: %v", got)
	}
	wrapped := fmt.Errorf("wrapped probe: %w", errors.Join(timeout, status))
	if got := NormalizeErrors(wrapped); OnlyHttpStatus(got) || !slices.Equal(got, []error{timeout, status}) {
		t.Fatalf("lost or reordered DoH errors: %v", got)
	}
	if got := NormalizeErrors(status, inetutil.ErrTlsHandshakeTimeout); !slices.Equal(got, []error{inetutil.ErrTlsHandshakeTimeout, status}) {
		t.Fatalf("transport timeout did not outrank HTTP non-2xx: %v", got)
	}
}

func TestPlanRequiresAProbeAndKeepsPlainHijacking(t *testing.T) {
	addr := testutil.DnsServer(t, "resolver.example.")
	cfg := testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    leak: {times: 2}
    resolve:
      whoami: {host: resolver.example.}
      targets: []
      providers:
        - name: no probe
          plain: {hosts: [%q]}
          doh: {hosts: ["127.0.0.1"]}
        - name: hijacking only
          plain: {hosts: [%q], filter: 'subnet("192.0.2.0/24")'}
`, addr, addr))
	plan := Prepare()
	cfg.Checkers.Dns = (config.Config{}).Checkers.Dns
	t.Cleanup(config.Override(cfg))
	if !slices.Equal(plan.PlainProviders(), []string{"hijacking only"}) ||
		len(plan.DohProviders()) != 0 || plan.LeakAttempts() != 2 {
		t.Fatalf("unexpected plan: Plain %v, DoH %v, Leak %d", plan.PlainProviders(), plan.DohProviders(), plan.LeakAttempts())
	}
	out := plan.PlainGochan(t.Context())
	got, ok := <-out
	if !ok || got.Provider != "hijacking only" || !slices.Contains(got.Errs, ErrNxdomainSpoofing) {
		t.Fatalf("standalone hijacking probe did not publish its failure: %v", got)
	}
	if _, open := <-out; open {
		t.Fatal("unexpected extra Plain result")
	}
}

func TestPlainWhoamiFindingDependsOnProbeResult(t *testing.T) {
	resolver := testutil.DnsServer(t, "missing.example.")
	testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    resolve:
      whoami: {host: "missing.example."}
      targets: [{host: "192.0.2.1"}]
      providers:
        - name: local
          plain: {hosts: [%q], filter: 'subnet("198.51.100.0/24")'}
`, resolver))
	plan := Prepare()
	provider := plan.plain[0]
	if got, _ := plan.checkPlainResult(t.Context(), provider); len(got) != 0 {
		t.Fatalf("auxiliary whoami failure changed the verdict: %v", got)
	}
	plan.cfg.Checkers.Dns.Resolve.Whoami.Host = "192.0.2.1"
	errs, findings := plan.checkPlainResult(t.Context(), provider)
	if !slices.Equal(errs, []error{ErrProviderHijacking}) {
		t.Fatalf("whoami address outside the expected subnet classified as %v", errs)
	}
	wantFinding := []Finding{{Err: ErrProviderHijacking, Endpoint: resolver, Detail: "192.0.2.1"}}
	if !slices.Equal(findings, wantFinding) {
		t.Fatalf("hijacker findings = %+v, want %+v", findings, wantFinding)
	}
}

func TestNormalizeErrorsKeepsHijackingAndMissingMetadataInEitherOrder(t *testing.T) {
	want := []error{ErrProviderHijacking, inetlookup.ErrUnavailable}
	raw := slices.Clone(want)
	for range 2 {
		if got := NormalizeErrors(raw...); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		slices.Reverse(raw)
	}
}

func TestNormalizeErrorsKeepsEachKnownErrorOnce(t *testing.T) {
	var raw []error
	for _, err := range slices.Backward(dnsErrors) {
		raw = append(raw, errors.Join(err, fmt.Errorf("another probe: %w", err)))
	}
	raw = append(raw, dnsErrors...)
	if got := NormalizeErrors(raw...); !slices.Equal(got, dnsErrors) {
		t.Fatalf("got %v, want %v", got, dnsErrors)
	}
}

func TestPrepareA(t *testing.T) {
	// ID zero, recursion desired, one question for probe.example. A IN.
	want := []byte("\x00\x00\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x05probe\x07example\x00\x00\x01\x00\x01")
	for _, host := range []string{"probe.example", "probe.example."} {
		got, err := prepareA(host)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("prepareA(%q) = %x, %v, want %x", host, got, err, want)
		}
	}
	for _, host := range []string{"probe..example.", strings.Repeat("x", 64) + ".example.", strings.Repeat("x", 256) + ".example."} {
		if _, err := prepareA(host); err == nil {
			t.Errorf("prepareA(%q) accepted an invalid name", host)
		}
	}
}

func TestDnsLeakResponse(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []netip.Addr
		wantErr    error
	}{
		{"multiple resolvers", `{"192.0.2.1":["query"],"2001:db8::1":[]}`, []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")}, nil},
		{"invalid address", `{"192.0.2.1":[],"invalid":[]}`, nil, nil},
		{"timeout", "", nil, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.body == "" {
					<-r.Context().Done()
					return
				}
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			timeout := time.Second
			if tc.body == "" {
				timeout = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			got, err := readLeakResponse(ctx, server.URL)
			if tc.name == "invalid address" {
				if err == nil || !strings.Contains(err.Error(), "invalid resolver address") || len(got) != 0 {
					t.Fatalf("invalid response returned %v, %v", got, err)
				}
				return
			}
			slices.SortFunc(got, netip.Addr.Compare)
			if !slices.Equal(got, tc.want) || !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, %v, want %v, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestResolverValidatesEveryAddress(t *testing.T) {
	const filter = `subnet("192.0.2.0/24")`
	const target = "probe.example."
	valid := [4]byte{192, 0, 2, 1}
	foreign := [4]byte{198, 51, 100, 1}
	for _, tc := range []struct {
		name             string
		answers          [][4]byte
		plainErr, dohErr error
	}{
		{"match", [][4]byte{valid}, nil, nil},
		{"foreign last", [][4]byte{valid, foreign}, ErrResolveSpoofing, ErrDohBootstrapSpoofing},
		{"foreign first", [][4]byte{foreign, valid}, ErrResolveSpoofing, ErrDohBootstrapSpoofing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			addr := servePlainDns(t, "", tc.answers)
			testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    resolve:
      targets: [{host: %s, filter: '%s'}]
      providers: [{name: fixture, plain: {hosts: [%q]}}]
`, target, filter, addr))
			out := Prepare().PlainGochan(ctx)
			result, ok := <-out
			var want []error
			if tc.plainErr != nil {
				want = []error{tc.plainErr}
			}
			if !ok || !slices.Equal(result.Errs, want) {
				t.Fatalf("Plain returned %v, want %v", result.Errs, want)
			}
			if _, ok := <-out; ok {
				t.Fatal("Plain returned more than one result")
			}

			lookup := func(context.Context, string) ([]net.IP, error) {
				addresses := make([]net.IP, 0, len(tc.answers))
				for _, addr := range tc.answers {
					addresses = append(addresses, net.IP(addr[:]))
				}
				return addresses, nil
			}
			var p Plan
			p.cfg.Checkers.Dns.Resolve.DohOpt.QueryTimeout = time.Second
			p.filters = &sync.Map{}
			p.resolveHost = lookup
			got, err := p.dohBootstrap(ctx, target, filter)
			if !errors.Is(err, tc.dohErr) || err == nil && !slices.Equal(got, []netip.Addr{netip.AddrFrom4(valid)}) {
				t.Fatalf("DoH bootstrap returned %v, %v, want %v", got, err, tc.dohErr)
			}
		})
	}
}

func TestDohRejectsUntrustedCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("DoH sent a request before verifying the certificate")
	}))
	defer server.Close()
	cfg := testutil.DnsConfig(t, "{}")
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))
	addr := netip.MustParseAddrPort(server.Listener.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	plan := Prepare()
	err := plan.dohRaw(ctx, "probe.example.", inetutil.TlsConnOpt{
		Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com", VerifyCertificate: true,
	})
	if !errors.Is(err, ErrDohInsecure) {
		t.Fatalf("got %v, want %v", err, ErrDohInsecure)
	}
}

func TestPlainDnsUsesSelectedAddressOnUdpAndTcp(t *testing.T) {
	// A secondary address in the loopback range distinguishes the bound
	// source from the address the OS would normally select.
	const source = "127.0.0.2"
	probe, err := net.Listen("tcp4", source+":0")
	if err != nil {
		t.Skipf("secondary loopback unavailable: %v", err)
	}
	probe.Close()

	cfg := testutil.DnsConfig(t, "{}")
	cfg.InetUtil.Iface = source
	t.Cleanup(config.Override(cfg))
	answer := [4]byte{192, 0, 2, 1}
	addr := servePlainDns(t, source, [][4]byte{answer})
	got, err := plainA(t.Context(), addr, "probe.example.", time.Second)
	if err != nil || !slices.Equal(got, []netip.Addr{netip.AddrFrom4(answer)}) {
		t.Fatalf("Plain DNS returned %v, %v after UDP truncation", got, err)
	}
}

// When source is set, a truncated UDP reply forces the query over TCP.
func servePlainDns(t *testing.T, source string, answers [][4]byte) string {
	t.Helper()
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tcp.Close() })
	udp, err := net.ListenPacket("udp4", tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	reply := func(packet []byte, truncated bool) ([]byte, error) {
		var msg dnsmessage.Message
		if err := msg.Unpack(packet); err != nil {
			return nil, err
		}
		msg.Response, msg.Truncated = true, truncated
		if !truncated && msg.Questions[0].Type == dnsmessage.TypeA {
			for _, ip := range answers {
				msg.Answers = append(msg.Answers, dnsmessage.Resource{
					Header: dnsmessage.ResourceHeader{Name: msg.Questions[0].Name, Class: dnsmessage.ClassINET},
					Body:   &dnsmessage.AResource{A: ip},
				})
			}
		}
		return msg.Pack()
	}
	udpDone := make(chan struct{})
	go func() {
		defer close(udpDone)
		var packet [4_096]byte
		for {
			n, remote, err := udp.ReadFrom(packet[:])
			if err != nil {
				return
			}
			if source != "" && remote.(*net.UDPAddr).AddrPort().Addr().String() != source {
				t.Errorf("UDP source = %s, want %s", remote, source)
			}
			response, err := reply(packet[:n], source != "")
			if err != nil {
				t.Error(err)
				return
			}
			udp.WriteTo(response, remote)
		}
	}()
	tcpDone := make(chan struct{})
	go func() {
		defer close(tcpDone)
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			if source != "" && conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().String() != source {
				t.Errorf("TCP source = %s, want %s", conn.RemoteAddr(), source)
			}
			func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(time.Second))
				var size [2]byte
				if _, err := io.ReadFull(conn, size[:]); err != nil {
					t.Error(err)
					return
				}
				packet := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(conn, packet); err != nil {
					t.Error(err)
					return
				}
				response, err := reply(packet, false)
				if err != nil {
					t.Error(err)
					return
				}
				binary.BigEndian.PutUint16(size[:], uint16(len(response)))
				conn.Write(append(size[:], response...))
			}()
		}
	}()
	t.Cleanup(func() { udp.Close(); tcp.Close(); <-udpDone; <-tcpDone })
	return tcp.Addr().String()
}

func TestLeakKeepsResolverAddressesWhenMetadataIsUnavailable(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"192.0.2.1":[],"127.0.0.1":[]}`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result := checkLeak(ctx, func(ctx context.Context) ([]netip.Addr, error) {
		return readLeakResponse(ctx, server.URL)
	})
	if !errors.Is(result.Err, inetlookup.ErrUnavailable) || len(result.Items) != 2 {
		t.Fatalf("leak result = %+v", result)
	}
	addresses := map[string]inetlookup.IpInfoStrings{}
	for _, item := range result.Items {
		addresses[item.Ip] = item
	}
	if addresses["192.0.2.1"].Ip == "" || addresses["192.0.2.1"].Asn != "" || addresses["127.0.0.1"].IpKind != inetutil.IpLoopback {
		t.Fatalf("lost addresses or invented metadata: %+v", result.Items)
	}
}

func TestPlainFailFastSkipsDeadAddress(t *testing.T) {
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	queried := map[string]int{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var buf [4_096]byte
		for {
			n, remote, err := udp.ReadFrom(buf[:])
			if err != nil {
				return
			}
			var msg dnsmessage.Message
			if msg.Unpack(buf[:n]) == nil && len(msg.Questions) > 0 {
				mu.Lock()
				queried[msg.Questions[0].Name.String()]++
				mu.Unlock()
				msg.Response = true
				msg.RCode = dnsmessage.RCodeServerFailure
				if raw, err := msg.Pack(); err == nil {
					udp.WriteTo(raw, remote)
				}
			}
		}
	}()
	t.Cleanup(func() { udp.Close(); <-done })

	healthy := servePlainDns(t, "", [][4]byte{{192, 0, 2, 1}})
	cfg := testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    resolve:
      targets: [{host: a.example.}, {host: b.example.}, {host: c.example.}]
      providers:
        - name: mixed
          plain: {hosts: [%q, %q]}
`, udp.LocalAddr().String(), healthy))
	t.Cleanup(config.Override(cfg))
	got := <-Prepare().PlainGochan(t.Context())
	mu.Lock()
	seen := len(queried)
	firstCount := queried["a.example."]
	mu.Unlock()
	if got.Provider != "mixed" || len(got.Errs) != 1 || seen != 1 || firstCount == 0 {
		t.Fatalf("got findings=%v queried=%v, want 1 finding and queries only for a.example.", got.Errs, queried)
	}
}

func TestDohProbesOncePerBootstrappedEndpoint(t *testing.T) {
	var handshakes atomic.Int32
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.TLS = &tls.Config{
		GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			handshakes.Add(1)
			return nil, nil
		},
	}
	server.StartTLS()
	defer server.Close()

	cfg := testutil.DnsConfig(t, `checkers:
  dns:
    resolve:
      targets: [{host: a.example.}, {host: b.example.}, {host: c.example.}]
      providers:
        - name: local
          doh: {hosts: [127.0.0.1]}
`)
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))
	plan := Prepare()
	plan.dohPort = server.Listener.Addr().(*net.TCPAddr).Port
	got, _ := plan.checkDohResult(t.Context(), 0)
	if !slices.Equal(got, []error{ErrDohInsecure}) || handshakes.Load() != 1 {
		t.Fatalf("got findings=%v handshakes=%d, want [insecure] and 1 handshake", got, handshakes.Load())
	}
}

func TestFormatIpInfos(t *testing.T) {
	cases := []struct {
		name  string
		infos []inetlookup.IpInfo
		want  string
	}{
		{
			name:  "single IP with ASN and Org",
			infos: []inetlookup.IpInfo{{Ip: netip.MustParseAddr("194.226.75.83"), Asn: 43832, Org: "Example ISP"}},
			want:  "194.226.75.83 (AS43832; Example ISP)",
		},
		{
			name: "multiple IPs sharing ASN and Org",
			infos: []inetlookup.IpInfo{
				{Ip: netip.MustParseAddr("194.226.75.83"), Asn: 43832, Org: "Example ISP"},
				{Ip: netip.MustParseAddr("194.226.75.84"), Asn: 43832, Org: "Example ISP"},
			},
			want: "194.226.75.83, 194.226.75.84 (AS43832; Example ISP)",
		},
		{
			name:  "IP with only IpKind",
			infos: []inetlookup.IpInfo{{Ip: netip.MustParseAddr("192.168.1.1"), IpKind: "private"}},
			want:  "192.168.1.1 (private)",
		},
		{
			name:  "IP with no metadata",
			infos: []inetlookup.IpInfo{{Ip: netip.MustParseAddr("198.51.100.1")}},
			want:  "198.51.100.1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatIpInfos(tc.infos); got != tc.want {
				t.Fatalf("formatIpInfos() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFinishProviderSortsAndMergesFindings(t *testing.T) {
	dnsErr := &net.DNSError{Err: "i/o timeout", Name: "www.youtube.com"}
	errs, findings := finishProvider(t.Context(), []Finding{
		{Err: ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.youtube.com"},
		{Err: dnsErr, Endpoint: "8.8.4.4:53", Detail: "i/o timeout"},
		{Err: ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.facebook.com"},
		{Err: ErrProviderHijacking, Endpoint: "8.8.8.8:53", Detail: "194.226.75.81 (AS43832; MSK-IX)"},
		{Err: ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.instagram.com"},
		{Err: ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.facebook.com"},
	})
	if len(errs) != 3 || !errors.Is(errs[0], ErrProviderHijacking) || !errors.Is(errs[1], ErrNxdomainSpoofing) || errs[2] != dnsErr {
		t.Fatalf("unexpected errs order: %v", errs)
	}
	want := []Finding{
		{Err: ErrProviderHijacking, Endpoint: "8.8.8.8:53", Detail: "194.226.75.81 (AS43832; MSK-IX)"},
		{Err: ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.youtube.com, www.facebook.com, www.instagram.com"},
		{Err: dnsErr, Endpoint: "8.8.4.4:53", Detail: "i/o timeout"},
	}
	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d: %+v", len(findings), len(want), findings)
	}
	for i := range want {
		if !sameError(findings[i].Err, want[i].Err) || findings[i].Endpoint != want[i].Endpoint || findings[i].Detail != want[i].Detail {
			t.Fatalf("finding[%d] = %+v, want %+v", i, findings[i], want[i])
		}
	}
}

func TestSystemResolverChecksNonPublicAndNxdomain(t *testing.T) {
	cfg := testutil.DnsConfig(t, `checkers:
  dns:
    resolve:
      check-system: true
      targets:
        - {host: loopback.example}
        - {host: unspec.example}
        - {host: v6loop.example}
        - {host: missing.example}
        - {host: public.example}
      providers: []
`)
	t.Cleanup(config.Override(cfg))

	plan := Prepare()
	if !plan.CheckSystem() {
		t.Fatal("expected CheckSystem() = true")
	}
	plan.resolveHost = func(_ context.Context, host string) ([]net.IP, error) {
		switch host {
		case "loopback.example":
			return []net.IP{net.ParseIP("127.0.0.2")}, nil
		case "unspec.example":
			return []net.IP{net.ParseIP("0.0.0.0")}, nil
		case "v6loop.example":
			return []net.IP{net.ParseIP("::1")}, nil
		case "missing.example":
			return nil, &net.DNSError{Name: host, Err: "no such host", IsNotFound: true}
		case "public.example":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		default:
			return nil, errors.New("unexpected host")
		}
	}

	var results []ProviderResult
	for r := range plan.SystemGochan(t.Context()) {
		results = append(results, r)
	}
	if len(results) != 1 || results[0].Provider != "System" {
		t.Fatalf("unexpected system results: %+v", results)
	}
	res := results[0]
	if len(res.Errs) != 2 || !errors.Is(res.Errs[0], ErrResolveSpoofing) || !errors.Is(res.Errs[1], ErrNxdomainSpoofing) {
		t.Fatalf("system Errs = %v, want [ErrResolveSpoofing ErrNxdomainSpoofing]", res.Errs)
	}
	wantFindings := []Finding{
		{
			Err:      ErrResolveSpoofing,
			Endpoint: "system",
			Detail:   "loopback.example -> 127.0.0.2 (loopback), unspec.example -> 0.0.0.0 (unspecified), v6loop.example -> ::1 (loopback)",
		},
		{
			Err:      ErrNxdomainSpoofing,
			Endpoint: "system",
			Detail:   "missing.example",
		},
	}
	if !slices.Equal(res.Findings, wantFindings) {
		t.Fatalf("system Findings = %+v, want %+v", res.Findings, wantFindings)
	}

	cfg.Checkers.Dns.Resolve.CheckSystem = false
	t.Cleanup(config.Override(cfg))
	disabled := Prepare()
	var disabledResults []ProviderResult
	for r := range disabled.SystemGochan(t.Context()) {
		disabledResults = append(disabledResults, r)
	}
	if disabled.CheckSystem() || len(disabledResults) != 0 {
		t.Fatal("expected disabled CheckSystem() to produce no results")
	}
}

func TestEmptyFilterStillRejectsNonPublicInPlainAndDohBootstrap(t *testing.T) {
	cfg := testutil.DnsConfig(t, `checkers:
  dns:
    resolve:
      check-system: true
      targets:
        - {host: loopback.example}
      providers: []
`)
	t.Cleanup(config.Override(cfg))

	plan := Prepare()
	plan.resolveHost = func(_ context.Context, host string) ([]net.IP, error) {
		if host == "loopback.example" || host == "doh.example" {
			return []net.IP{net.ParseIP("127.0.0.2")}, nil
		}
		return []net.IP{net.ParseIP("0.0.0.0")}, nil
	}

	if _, err := plan.dohBootstrap(t.Context(), "doh.example", ""); !errors.Is(err, ErrDohBootstrapSpoofing) {
		t.Fatalf("dohBootstrap hostname with 127.0.0.2 and empty filter = %v, want ErrDohBootstrapSpoofing", err)
	}
	if _, err := plan.dohBootstrap(t.Context(), "unspec.example", ""); !errors.Is(err, ErrDohBootstrapSpoofing) {
		t.Fatalf("dohBootstrap hostname with 0.0.0.0 and empty filter = %v, want ErrDohBootstrapSpoofing", err)
	}
	if detail := formatIpInfos([]inetlookup.IpInfo{{Ip: netip.MustParseAddr("0.0.0.0"), IpKind: inetutil.IpUnspecified}}); detail != "0.0.0.0 (unspecified)" {
		t.Fatalf("formatIpInfos(0.0.0.0) = %q, want 0.0.0.0 (unspecified)", detail)
	}
}

func TestAssessLeak(t *testing.T) {
	ruIsp := inetlookup.IpInfoStrings{Ip: "198.51.100.1", Asn: "AS12345", Org: "RU Telecom", Location: "RU"}
	ruYandex := inetlookup.IpInfoStrings{Ip: "77.88.8.8", Asn: "AS13238", Org: "Yandex", Location: "RU"}
	deCf := inetlookup.IpInfoStrings{Ip: "172.68.192.33", Asn: "AS13335", Org: "Cloudflare", Location: "DE"}
	usGoogle := inetlookup.IpInfoStrings{Ip: "172.253.1.1", Asn: "AS15169", Org: "Google", Location: "US"}
	deHetzner := inetlookup.IpInfoStrings{Ip: "203.0.113.9", Asn: "AS24940", Org: "Hetzner", Location: "DE"}
	v6Unknown := inetlookup.IpInfoStrings{Ip: "2001:4860:4860::8888"}

	exitRu := &inetlookup.IpInfoStrings{Asn: "AS12345", Org: "RU Telecom", Location: "RU"}
	exitDe := &inetlookup.IpInfoStrings{Asn: "AS24940", Org: "Hetzner", Location: "DE"}

	if got := AssessLeak(nil, exitRu); got != nil {
		t.Fatalf("empty items -> %+v, want nil", got)
	}
	if got := AssessLeak([]inetlookup.IpInfoStrings{v6Unknown}, exitRu); got != nil {
		t.Fatalf("locationless items -> %+v, want nil", got)
	}

	for _, tc := range []struct {
		name       string
		items      []inetlookup.IpInfoStrings
		exit       *inetlookup.IpInfoStrings
		wantErr    error
		sameExitAs bool
	}{
		{"foreign exit with RU DNS", []inetlookup.IpInfoStrings{ruIsp}, exitDe, ErrLeakPossible, false},
		{"foreign exit with mixed RU and foreign DNS", []inetlookup.IpInfoStrings{ruIsp, deCf}, exitDe, ErrLeakPossiblePartial, false},
		{"RU exit matching ISP AS", []inetlookup.IpInfoStrings{ruIsp, ruYandex}, exitRu, ErrLeakIspRu, false},
		{"RU exit matching ISP AS plus foreign", []inetlookup.IpInfoStrings{ruIsp, deCf}, exitRu, ErrLeakIspRuMixed, false},
		{"RU exit other AS mixed with foreign", []inetlookup.IpInfoStrings{ruYandex, deCf}, exitRu, ErrLeakMixed, false},
		{"RU exit Yandex only", []inetlookup.IpInfoStrings{ruYandex}, exitRu, ErrLeakRu, false},
		{"unknown exit RU only", []inetlookup.IpInfoStrings{ruIsp}, nil, ErrLeakRu, false},
		{"unknown exit mixed", []inetlookup.IpInfoStrings{ruYandex, deCf}, nil, ErrLeakMixed, false},
		{"multi-country foreign anycast is non-RU", []inetlookup.IpInfoStrings{deCf, usGoogle, v6Unknown}, exitRu, ErrLeakNonRu, false},
		{"foreign exit matching all resolver AS", []inetlookup.IpInfoStrings{deHetzner}, exitDe, ErrLeakNonRu, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := AssessLeak(tc.items, tc.exit)
			if got == nil || !errors.Is(got.Err, tc.wantErr) || got.SameExitAs != tc.sameExitAs {
				t.Fatalf("AssessLeak() = %+v, want err=%v sameExitAs=%v", got, tc.wantErr, tc.sameExitAs)
			}
		})
	}
}
