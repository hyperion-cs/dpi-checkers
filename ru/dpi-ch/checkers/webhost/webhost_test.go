package webhost

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/internal/testutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"golang.org/x/net/dns/dnsmessage"
)

func TestRunnerSummary(t *testing.T) {
	for _, name := range []string{"completed", "canceled", "timeout", "empty", "invalid filter"} {
		t.Run(name, func(t *testing.T) {
			cfg := testutil.WebhostConfig(t)
			cfg.Checkers.Webhost.FarmTimeout = time.Hour
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var targets []config.WebhostTarget
			switch name {
			case "canceled":
				cancel()
			case "timeout":
				cfg.Checkers.Webhost.FarmTimeout = time.Nanosecond
				targets = []config.WebhostTarget{{Filter: `subnet("127.0.0.1/32")`}}
			case "empty":
				cfg.Checkers.Webhost.FarmTimeout = time.Nanosecond
				targets = []config.WebhostTarget{{Filter: "subnet()"}}
			case "invalid filter":
				targets = []config.WebhostTarget{{Filter: ")"}}
			}
			t.Cleanup(config.Override(cfg))
			out := Run(ctx, targets)
			for range out.Out {
			}
			select {
			case summary, ok := <-out.Summary:
				if !ok || summary.FarmTimeout != (name == "timeout") {
					t.Fatalf("got %v, open: %v", summary, ok)
				}
			case <-time.After(time.Second):
				t.Fatal("runner did not publish its summary")
			}
			if _, ok := <-out.Summary; ok {
				t.Fatal("runner published more than one summary")
			}
		})
	}
}

func TestRunnerFilterError(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.Checkers.Webhost.FarmTimeout = time.Second
	t.Cleanup(config.Override(cfg))
	out := Run(t.Context(), []config.WebhostTarget{
		{Name: "invalid", Filter: "as(true)"},
		{Name: "empty", Filter: "subnet()"},
	})
	for range out.Out {
	}
	summary := <-out.Summary
	if summary.Err == nil || summary.FarmTimeout {
		t.Fatalf("got %v, want filter error", summary)
	}
}

func TestTcp1620BodyTimeout(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	settings := hostCheckOptions{readTimeout: 50 * time.Millisecond, writeTimeout: time.Second}
	t.Cleanup(config.Override(cfg))
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	defer server.CloseClientConnections()
	host, portRaw, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portRaw)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := checkTcp1620(ctx, inetutil.TlsConnOpt{
			Ip: netip.MustParseAddr(host), Port: port,
		}, host, settings, 16)
		done <- err
	}()
	select {
	case err := <-done:
		if err != inetutil.ErrTcpReadTimeout {
			t.Fatalf("got %v, want TCP read timeout", err)
		}
	case <-time.After(time.Second):
		server.CloseClientConnections()
		<-done
		t.Fatal("response body ignored the read timeout")
	}
}

func TestCustomHttpStillRunsTcp1620(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))

	const payloadSize = 16
	methods := make(chan string, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method == http.MethodPost && len(body) != payloadSize {
			t.Errorf("%s request body: %d bytes, error %v", r.Method, len(body), err)
		}
		select {
		case methods <- r.Method:
		default:
			t.Error("unexpected extra HTTP request")
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		if _, err := rw.WriteString("NOT-HTTP 200 OK\r\n\r\n"); err != nil {
			t.Error(err)
		}
		if err := rw.Flush(); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
	const ioTimeout = time.Second
	in := checkInput{ip: addr.Addr(), port: int(addr.Port()), host: addr.Addr().String(), siberianSkip: true}
	result := checkHost(t.Context(), in, hostCheckOptions{
		readTimeout:  ioTimeout,
		writeTimeout: ioTimeout,
		tcp1620Bytes: payloadSize,
	})
	if result.Alive != inetutil.ErrHttpMalformedResponse || result.Tcp1620 != nil || result.Siberian != ErrSkip ||
		result.Throughput.TxBytes <= payloadSize || result.Throughput.RxBytes == 0 {
		t.Fatalf("unexpected result for non-HTTP host: %+v", result)
	}
	if len(methods) != 2 || <-methods != http.MethodHead || <-methods != http.MethodPost {
		t.Fatal("expected HEAD followed by POST")
	}
}

func TestRunnerFilterDeadline(t *testing.T) {
	for _, name := range []string{"parent deadline", "resolver deadline", "parent canceled"} {
		t.Run(name, func(t *testing.T) {
			const shortTimeout = 150 * time.Millisecond
			cfg := testutil.WebhostConfig(t)
			cfg.Checkers.Webhost.FarmTimeout = time.Hour
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch name {
			case "parent deadline":
				var stopDeadline context.CancelFunc
				ctx, stopDeadline = context.WithTimeout(ctx, shortTimeout)
				defer stopDeadline()
			case "resolver deadline":
				cfg.Checkers.Webhost.FarmTimeout = shortTimeout
			}
			t.Cleanup(config.Override(cfg))
			previousResolver := net.DefaultResolver
			started := make(chan struct{}, 1)
			net.DefaultResolver = &net.Resolver{
				PreferGo: true,
				Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
					select {
					case started <- struct{}{}:
					default:
					}
					if name == "parent canceled" {
						cancel()
					}
					<-ctx.Done()
					return nil, ctx.Err()
				},
			}
			t.Cleanup(func() { net.DefaultResolver = previousResolver })

			out := Run(ctx, []config.WebhostTarget{{Filter: `host("slow.invalid.")`}})
			const completionTimeout = 2 * time.Second
			select {
			case summary := <-out.Summary:
				wantErr := context.DeadlineExceeded
				if name == "parent canceled" {
					wantErr = context.Canceled
				}
				if summary.FarmTimeout != (name == "resolver deadline") || !errors.Is(summary.Err, wantErr) {
					t.Fatalf("unexpected filter summary: %+v", summary)
				}
			case <-time.After(completionTimeout):
				t.Fatal("runner did not finish after the filter was interrupted")
			}
			select {
			case <-started:
			default:
				t.Fatal("the filter did not start DNS resolution")
			}
		})
	}
}

func TestFarmDeadlineIsIndependentOfCheckWorkers(t *testing.T) {
	for _, farmStalls := range []bool{false, true} {
		name := "all hosts found while worker is busy"
		if farmStalls {
			name = "found host still checked after farm timeout"
		}
		t.Run(name, func(t *testing.T) {
			cfg := testutil.WebhostConfig(t)
			cfg.Checkers.Webhost.FarmTimeout = 500 * time.Millisecond
			cfg.Checkers.Webhost.TcpReadTimeout = 2 * time.Second
			cfg.Checkers.Webhost.TcpWriteTimeout = time.Second
			cfg.Checkers.Webhost.Workers = 1
			cfg.WebhostFarm.Workers = 2
			t.Cleanup(config.Override(cfg))

			release := make(chan struct{})
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-release:
					w.WriteHeader(http.StatusOK)
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			const runTimeout = 3 * time.Second
			ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
			defer cancel()

			const loopback = `subnet("127.0.0.1/32")`
			found := config.WebhostTarget{
				Name: "found", Filter: loopback, Port: server.Listener.Addr().(*net.TCPAddr).Port,
				Tcp1620skip: true, SiberianSkip: true,
			}
			other := found
			wantRows := 2
			if farmStalls {
				stalled, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				defer stalled.Close()
				other.Port = stalled.Addr().(*net.TCPAddr).Port
				wantRows = 1
			}

			out := Run(ctx, []config.WebhostTarget{found, other})
			discovered, planned := 0, 0
			for d := range out.Discovered {
				discovered = d.Found
				planned = d.Planned
			}
			close(release)

			rows := 0
			for row := range out.Out {
				if row.Result.Alive != nil {
					t.Errorf("found host did not finish: %v", row.Result.Alive)
				}
				if row.Result.IpInfo.IpKind != inetutil.IpLoopback {
					t.Errorf("found host was not classified as loopback: %+v", row.Result.IpInfo)
				}
				rows++
			}
			if planned != 2 || discovered != wantRows || rows != wantRows {
				t.Errorf("planned %d, discovered %d, checked %d, want planned=2 discovered=checked=%d", planned, discovered, rows, wantRows)
			}
			if summary := <-out.Summary; summary.FarmTimeout != farmStalls || summary.Err != nil {
				t.Errorf("incorrect farm summary: %+v", summary)
			}
		})
	}
}

func TestRunnerDiscoveryPlannedExcludesEmptyAndCapsByIPv4(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.Checkers.Webhost.FarmTimeout = 2 * time.Second
	cfg.Checkers.Webhost.Workers = 1
	cfg.WebhostFarm.Workers = 1
	t.Cleanup(config.Override(cfg))

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	out := Run(t.Context(), []config.WebhostTarget{
		{
			Name: "single-ip", Filter: `subnet("127.0.0.1/32")`, Count: 3,
			Port: server.Listener.Addr().(*net.TCPAddr).Port, Tcp1620skip: true, SiberianSkip: true,
		},
		{Name: "empty", Filter: "subnet()", Count: 2},
	})

	var last Discovery
	for d := range out.Discovered {
		if d.Planned != 1 {
			t.Fatalf("got Planned=%d, want 1", d.Planned)
		}
		last = d
	}
	for range out.Out {
	}
	if summary := <-out.Summary; summary.Err != nil || summary.FarmTimeout {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if last != (Discovery{Found: 1, Planned: 1}) {
		t.Fatalf("final discovery = %+v, want {Found:1 Planned:1}", last)
	}
}

func TestRunnerEmitsUnresolvedHostTargets(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.Checkers.Webhost.FarmTimeout = 2 * time.Second
	cfg.Checkers.Webhost.Workers = 2
	t.Cleanup(config.Override(cfg))

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 12 {
				continue
			}
			resp := append([]byte(nil), buf[:n]...)
			rcode := byte(3) // NXDOMAIN
			if bytes.Contains(buf[:n], []byte("broken")) {
				rcode = 2 // SERVFAIL
			}
			resp[2] = 0x81
			resp[3] = 0x80 | rcode
			clear(resp[6:12])
			_, _ = pc.WriteTo(resp, addr)
		}
	}()

	previousResolver := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
		},
	}
	t.Cleanup(func() { net.DefaultResolver = previousResolver })

	out := Run(t.Context(), []config.WebhostTarget{
		{Name: "missing", Filter: `host("missing.invalid")`},
		{Name: "broken", Filter: `host("broken.invalid")`},
	})

	var last Discovery
	for d := range out.Discovered {
		if d.Planned != 2 {
			t.Fatalf("got Planned=%d, want 2", d.Planned)
		}
		last = d
	}
	if last != (Discovery{Found: 2, Planned: 2}) {
		t.Fatalf("final discovery = %+v, want {Found:2 Planned:2}", last)
	}

	got := make(map[string]SingleResult, 2)
	for item := range out.Out {
		got[item.Group] = item.Result
	}
	if summary := <-out.Summary; summary.Err != nil || summary.FarmTimeout {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if len(got) != 2 {
		t.Fatalf("got %d items, want 2: %+v", len(got), got)
	}
	missing := got["missing"]
	wantMissingDetails := []ResolveDetail{{Host: "missing.invalid", Detail: "no such host (NXDOMAIN)"}}
	if !errors.Is(missing.Alive, ErrDnsNotFound) || AliveOutcome(missing.Alive) != Detected ||
		missing.Tcp1620 != ErrSkip || missing.Siberian != ErrSkip ||
		missing.IpInfo.Ip.IsValid() || !slices.Equal(missing.ResolveDetails, wantMissingDetails) {
		t.Fatalf("unexpected NXDOMAIN item: %+v", missing)
	}
	broken := got["broken"]
	if _, ok := errors.AsType[*net.DNSError](broken.Alive); !ok || broken.Tcp1620 != ErrSkip || broken.Siberian != ErrSkip ||
		broken.IpInfo.Ip.IsValid() || len(broken.ResolveDetails) != 1 || broken.ResolveDetails[0].Host != "broken.invalid" || broken.ResolveDetails[0].Detail == "" {
		t.Fatalf("unexpected DNS error item: %+v", broken)
	}
}

func TestBuildResolveDetails(t *testing.T) {
	rec := &resolveLog{}
	rec.add("missing.invalid", nil, &net.DNSError{Name: "missing.invalid", Err: "no such host", IsNotFound: true})
	rec.add("missing.invalid", nil, &net.DNSError{Name: "missing.invalid", Err: "no such host", IsNotFound: true})
	rec.add("ipv6.invalid", []net.IP{net.ParseIP("2001:db8::1")}, nil)
	rec.add("slow.invalid", nil, &net.DNSError{Name: "slow.invalid", Err: "i/o timeout", IsTimeout: true})
	rec.add("nodata.invalid", nil, nil)

	details, localIP, hadIPv4, hasLocal, allNotFound := rec.summary()
	if hadIPv4 || hasLocal || allNotFound || localIP.IsValid() {
		t.Fatalf("expected hadIPv4=false, hasLocal=false, allNotFound=false; got localIP=%v hadIPv4=%v hasLocal=%v allNotFound=%v",
			localIP, hadIPv4, hasLocal, allNotFound)
	}
	want := []ResolveDetail{
		{Host: "missing.invalid", Detail: "no such host (NXDOMAIN)"},
		{Host: "ipv6.invalid", Detail: "IPv6 only"},
		{Host: "slow.invalid", Detail: "i/o timeout"},
		{Host: "nodata.invalid", Detail: "no IPv4 address"},
	}
	if !slices.Equal(details, want) {
		t.Fatalf("resolveLog.summary() = %+v, want %+v", details, want)
	}

	nxOnly := &resolveLog{}
	nxOnly.add("nx.invalid", nil, &net.DNSError{Name: "nx.invalid", Err: "no such host", IsNotFound: true})
	_, _, _, _, allNotFound = nxOnly.summary()
	if !allNotFound || AliveOutcome(ErrDnsNotFound) != Detected || AliveOutcome(ErrDnsNoAddr) != Detected || AliveOutcome(ErrDnsLocalAddr) != Detected {
		t.Fatalf("unexpected NXDOMAIN/outcomes classification: allNotFound=%v", allNotFound)
	}
	for _, tc := range []struct {
		err  error
		want Outcome
	}{
		{inetutil.ErrTcpConnTimeout, Detected},
		{inetutil.ErrTcpConnReset, Detected},
		{inetutil.ErrTcpConnClosed, Detected},
		{inetutil.ErrTlsHandshakeTimeout, Detected},
		{inetutil.ErrTlsNotTls, Detected},
		{inetutil.ErrTlsInvalidKeyShare, Failed},
		{inetutil.ErrTlsBadRecordMac, Failed},
		{inetutil.ErrInternal, Failed},
		{inetutil.ErrLocalInterface, Failed},
		{&net.DNSError{Err: "i/o timeout"}, Failed},
		{context.Canceled, Failed},
		{inetutil.ErrHttpMalformedResponse, CustomHttp},
	} {
		if got := AliveOutcome(tc.err); got != tc.want {
			t.Errorf("AliveOutcome(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}

	localOnly := &resolveLog{}
	if out := localOnly.add("local.invalid", []net.IP{net.ParseIP("127.0.0.2"), net.ParseIP("0.0.0.0")}, nil); len(out) != 0 {
		t.Fatalf("expected non-public IPs to be stripped, got %v", out)
	}
	localDetails, localIP, hadIPv4, hasLocal, allNotFound := localOnly.summary()
	if hadIPv4 || !hasLocal || allNotFound || localIP != netip.MustParseAddr("127.0.0.2") {
		t.Fatalf("unexpected local summary: ip=%v hadIPv4=%v hasLocal=%v allNotFound=%v", localIP, hadIPv4, hasLocal, allNotFound)
	}
	if !slices.Equal(localDetails, []ResolveDetail{{Host: "local.invalid", Detail: "127.0.0.2 (loopback), 0.0.0.0 (unspecified)"}}) {
		t.Fatalf("unexpected local details: %+v", localDetails)
	}

	mixed := &resolveLog{}
	out := mixed.add("mixed.example", []net.IP{net.ParseIP("127.0.0.2"), net.ParseIP("198.51.100.1")}, nil)
	if len(out) != 1 || !out[0].Equal(net.ParseIP("198.51.100.1")) {
		t.Fatalf("expected only public IPv4 kept from mixed response, got %v", out)
	}
	_, _, hadIPv4, hasLocal, _ = mixed.summary()
	if !hadIPv4 || hasLocal {
		t.Fatalf("expected hadIPv4=true hasLocal=false for mixed response, got hadIPv4=%v hasLocal=%v", hadIPv4, hasLocal)
	}
}

func TestRunRejectsNonPublicHostAddrs(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.Checkers.Webhost.FarmTimeout = 2 * time.Second
	cfg.Checkers.Webhost.Workers = 2
	t.Cleanup(config.Override(cfg))

	// A listening TLS server on 127.0.0.1 should never be contacted by host() targets,
	// whereas explicit subnet("127.0.0.1/32") must still connect to it normally.
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	serverPort := server.Listener.Addr().(*net.TCPAddr).Port

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()

	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			var q dnsmessage.Message
			if err := q.Unpack(buf[:n]); err != nil || len(q.Questions) == 0 {
				continue
			}
			question := q.Questions[0]
			resp := dnsmessage.Message{
				Header:    dnsmessage.Header{ID: q.ID, Response: true, RecursionAvailable: true},
				Questions: []dnsmessage.Question{question},
			}
			var v4 [4]byte
			var v6 [16]byte
			useV6 := false
			switch question.Name.String() {
			case "loopback.invalid.":
				v4 = [4]byte{127, 0, 0, 2}
			case "unspec.invalid.":
				v4 = [4]byte{0, 0, 0, 0}
			case "private.invalid.":
				v4 = [4]byte{192, 168, 1, 1}
			case "shared.invalid.":
				v4 = [4]byte{100, 64, 0, 1}
			case "v6loop.invalid.":
				useV6 = true
				v6 = netip.MustParseAddr("::1").As16()
			default:
				resp.Header.RCode = dnsmessage.RCodeNameError
			}
			if resp.Header.RCode == dnsmessage.RCodeSuccess {
				if useV6 && question.Type == dnsmessage.TypeAAAA {
					resp.Answers = []dnsmessage.Resource{{
						Header: dnsmessage.ResourceHeader{Name: question.Name, Type: dnsmessage.TypeAAAA, Class: dnsmessage.ClassINET, TTL: 60},
						Body:   &dnsmessage.AAAAResource{AAAA: v6},
					}}
				} else if !useV6 && question.Type == dnsmessage.TypeA {
					resp.Answers = []dnsmessage.Resource{{
						Header: dnsmessage.ResourceHeader{Name: question.Name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 60},
						Body:   &dnsmessage.AResource{A: v4},
					}}
				}
			}
			if raw, err := resp.Pack(); err == nil {
				_, _ = pc.WriteTo(raw, addr)
			}
		}
	}()

	previousResolver := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "udp", pc.LocalAddr().String())
		},
	}
	t.Cleanup(func() { net.DefaultResolver = previousResolver })

	out := Run(t.Context(), []config.WebhostTarget{
		{Name: "loopback", Filter: `host("loopback.invalid")`, Port: serverPort},
		{Name: "unspec", Filter: `host("unspec.invalid")`},
		{Name: "private", Filter: `host("private.invalid")`},
		{Name: "shared", Filter: `host("shared.invalid")`},
		{Name: "v6loop", Filter: `host("v6loop.invalid")`},
		{Name: "explicit", Filter: `subnet("127.0.0.1/32")`, Port: serverPort, Tcp1620skip: true, SiberianSkip: true},
	})

	got := make(map[string]SingleResult, 6)
	for item := range out.Out {
		got[item.Group] = item.Result
	}
	if summary := <-out.Summary; summary.Err != nil || summary.FarmTimeout {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	for _, tc := range []struct {
		group  string
		ip     string
		kind   inetutil.IpKind
		detail string
	}{
		{"loopback", "127.0.0.2", inetutil.IpLoopback, "127.0.0.2 (loopback)"},
		{"unspec", "0.0.0.0", inetutil.IpUnspecified, "0.0.0.0 (unspecified)"},
		{"private", "192.168.1.1", inetutil.IpPrivate, "192.168.1.1 (private)"},
		{"shared", "100.64.0.1", inetutil.IpShared, "100.64.0.1 (shared)"},
		{"v6loop", "::1", inetutil.IpLoopback, "::1 (loopback)"},
	} {
		res := got[tc.group]
		if !errors.Is(res.Alive, ErrDnsLocalAddr) || AliveOutcome(res.Alive) != Detected {
			t.Fatalf("%s: Alive = %v, outcome = %v", tc.group, res.Alive, AliveOutcome(res.Alive))
		}
		if res.IpInfo.Ip != netip.MustParseAddr(tc.ip) || res.IpInfo.IpKind != tc.kind {
			t.Fatalf("%s: IpInfo = %+v, want %s (%s)", tc.group, res.IpInfo, tc.ip, tc.kind)
		}
		if len(res.ResolveDetails) != 1 || res.ResolveDetails[0].Detail != tc.detail {
			t.Fatalf("%s: ResolveDetails = %+v, want detail %q", tc.group, res.ResolveDetails, tc.detail)
		}
		if res.Tcp1620 != ErrSkip || res.Siberian != ErrSkip {
			t.Fatalf("%s: expected skipped probes, got tcp1620=%v siberian=%v", tc.group, res.Tcp1620, res.Siberian)
		}
	}

	if explicit := got["explicit"]; explicit.Alive != nil || explicit.IpInfo.Ip != netip.MustParseAddr("127.0.0.1") {
		t.Fatalf("explicit subnet target failed: %+v", explicit)
	}
}

func TestCheckHostCollectsHttpTlsPortSniAndTimings(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Server", "MockEdge/1.0")
		w.Header().Set("Location", "https://stub.invalid/block")
		w.Header().Set("Alt-Svc", `h3=":443"; ma=86400, h3-29=":443"; ma=86400`)
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()

	addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
	res := checkHost(t.Context(), checkInput{
		group: "Redirected",
		ip:    addr.Addr(),
		port:  int(addr.Port()),
		sni:   "target.example",
		host:  "target.example",
	}, hostCheckOptions{
		connection: inetutil.TlsConnOpt{
			TcpConnTimeout:      time.Second,
			TlsHandshakeTimeout: time.Second,
			Fingerprint:         cfg.InetUtil.Fingerprint,
		},
		readTimeout:  time.Second,
		writeTimeout: time.Second,
	})

	if res.Port != int(addr.Port()) || res.Sni != "target.example" {
		t.Fatalf("port/sni = %d/%q, want %d/target.example", res.Port, res.Sni, addr.Port())
	}
	if res.Tls == nil || res.Tls.Cipher == "" || res.Tls.NotBefore == "" || res.Tls.NotAfter == "" ||
		len(res.Tls.Fingerprint) != 64 || !res.Tls.SelfSigned || res.Tls.Untrusted ||
		!res.Tls.HostnameMismatch || res.Tls.HostnameUnchecked || len(res.Tls.Chain) != 0 {
		t.Fatalf("unexpected TLS metadata: %+v", res.Tls)
	}
	if res.Http == nil || res.Http.Proto == "" || res.Http.Status != http.StatusFound ||
		res.Http.Server != "MockEdge/1.0" || res.Http.Location != "https://stub.invalid/block" ||
		res.Http.AltSvc != "h3" {
		t.Fatalf("unexpected Http info: %+v", res.Http)
	}
	if res.TcpTime <= 0 || res.TlsTime <= 0 || res.HttpTime < 0 {
		t.Fatalf("unexpected timings: tcp=%v tls=%v http=%v", res.TcpTime, res.TlsTime, res.HttpTime)
	}

	// Random SNI must not flag HostnameMismatch even on a mismatched cert.
	randRes := checkHost(t.Context(), checkInput{
		group:          "Random",
		ip:             addr.Addr(),
		port:           int(addr.Port()),
		randomHostname: true,
		tcp1620Skip:    true,
		siberianSkip:   true,
	}, hostCheckOptions{
		connection: inetutil.TlsConnOpt{
			TcpConnTimeout:      time.Second,
			TlsHandshakeTimeout: time.Second,
			Fingerprint:         cfg.InetUtil.Fingerprint,
		},
		readTimeout:  time.Second,
		writeTimeout: time.Second,
	})
	if randRes.Tls == nil || !randRes.Tls.SelfSigned || randRes.Tls.Untrusted ||
		randRes.Tls.HostnameMismatch || !randRes.Tls.HostnameUnchecked {
		t.Fatalf("randomHostname should set HostnameUnchecked without HostnameMismatch: %+v", randRes.Tls)
	}
}

func TestCheckHostMultiCertChainAndAltSvcParsing(t *testing.T) {
	t.Run("parseAltSvc normalizes protocols and drops parameters", func(t *testing.T) {
		for _, tc := range []struct {
			in   []string
			want string
		}{
			{nil, ""},
			{[]string{"clear"}, ""},
			{[]string{`h3=":443"; ma=86400`}, "h3"},
			{[]string{`h3=":443"; ma=2592000, h3-29=":443"; ma=2592000, h3=":443"; persist=1`}, "h3"},
			{[]string{`h3-29=":443"; ma=60, h3=":443"; ma=60`}, "h3"},
			{[]string{`h3-29=":443"; ma=60`}, "h3-29"},
			{[]string{`h3=":8443"; ma=3600, h2="alt.example:443"; ma=60`}, "h3:8443, h2 alt.example:443"},
			{[]string{`h3=":443"; ma=60, h3-Q050=":443", h2c=":80", quic=":443", extra=":443"`}, "h3, h2c:80, quic, extra"},
		} {
			if got := parseAltSvc(tc.in); got != tc.want {
				t.Errorf("parseAltSvc(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("records cert chain and matched hostname", func(t *testing.T) {
		cfg := testutil.WebhostConfig(t)
		t.Cleanup(config.Override(cfg))

		caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		caTpl := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: "Mock Root CA", Organization: []string{"Example Org"}},
			NotBefore:             now.Add(-time.Hour),
			NotAfter:              now.Add(24 * time.Hour),
			KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
		caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}

		leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leafTpl := &x509.Certificate{
			SerialNumber: big.NewInt(2),
			Subject:      pkix.Name{CommonName: "service.example"},
			DNSNames:     []string{"service.example", "*.service.example"},
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.Add(24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, caTpl, &leafKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}

		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		server.TLS = &tls.Config{
			Certificates: []tls.Certificate{{
				Certificate: [][]byte{leafDER, caDER},
				PrivateKey:  leafKey,
			}},
		}
		server.StartTLS()
		defer server.Close()

		addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
		baseOpt := hostCheckOptions{
			connection: inetutil.TlsConnOpt{
				TcpConnTimeout:      time.Second,
				TlsHandshakeTimeout: time.Second,
				Fingerprint:         cfg.InetUtil.Fingerprint,
			},
			readTimeout:  time.Second,
			writeTimeout: time.Second,
		}
		res := checkHost(t.Context(), checkInput{
			group:        "SignedChain",
			ip:           addr.Addr(),
			port:         int(addr.Port()),
			sni:          "service.example",
			host:         "service.example",
			tcp1620Skip:  true,
			siberianSkip: true,
		}, baseOpt)
		if res.Tls == nil {
			t.Fatal("expected TLS result")
		}
		wantChain := []string{"service.example", "Mock Root CA (Example Org)"}
		if res.Tls.SelfSigned || !res.Tls.Untrusted || res.Tls.HostnameMismatch || res.Tls.HostnameUnchecked ||
			!slices.Equal(res.Tls.Chain, wantChain) {
			t.Fatalf("unexpected untrusted chain/flags: selfSigned=%v untrusted=%v mismatch=%v unchecked=%v chain=%v",
				res.Tls.SelfSigned, res.Tls.Untrusted, res.Tls.HostnameMismatch, res.Tls.HostnameUnchecked, res.Tls.Chain)
		}

		caCert, err := x509.ParseCertificate(caDER)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AddCert(caCert)
		trustedOpt := baseOpt
		trustedOpt.rootCAs = roots
		trustedRes := checkHost(t.Context(), checkInput{
			group:        "TrustedChain",
			ip:           addr.Addr(),
			port:         int(addr.Port()),
			sni:          "service.example",
			host:         "service.example",
			tcp1620Skip:  true,
			siberianSkip: true,
		}, trustedOpt)
		if trustedRes.Tls == nil || trustedRes.Tls.SelfSigned || trustedRes.Tls.Untrusted ||
			trustedRes.Tls.HostnameMismatch || trustedRes.Tls.HostnameUnchecked {
			t.Fatalf("expected trusted chain flags clear: %+v", trustedRes.Tls)
		}
	})
}

func TestCheckHostCertificateVerification(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))

	now := time.Now().UTC()
	serveCert := func(t *testing.T, chain [][]byte, key *ecdsa.PrivateKey) netip.AddrPort {
		t.Helper()
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))
		server.TLS = &tls.Config{
			Certificates: []tls.Certificate{{
				Certificate: chain,
				PrivateKey:  key,
			}},
		}
		server.StartTLS()
		t.Cleanup(server.Close)
		return server.Listener.Addr().(*net.TCPAddr).AddrPort()
	}

	opts := func(roots *x509.CertPool) hostCheckOptions {
		return hostCheckOptions{
			connection: inetutil.TlsConnOpt{
				TcpConnTimeout:      time.Second,
				TlsHandshakeTimeout: time.Second,
				Fingerprint:         cfg.InetUtil.Fingerprint,
			},
			readTimeout:  time.Second,
			writeTimeout: time.Second,
			rootCAs:      roots,
		}
	}

	t.Run("self-signed leaf without IsCA is still SelfSigned", func(t *testing.T) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		tpl := &x509.Certificate{
			SerialNumber: big.NewInt(1),
			Subject:      pkix.Name{CommonName: "TRAEFIK DEFAULT CERT"},
			DNSNames:     []string{"abc.traefik.default"},
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.Add(24 * time.Hour),
			KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		addr := serveCert(t, [][]byte{der}, key)
		res := checkHost(t.Context(), checkInput{
			group:        "SelfSignedLeaf",
			ip:           addr.Addr(),
			port:         int(addr.Port()),
			sni:          "abc.traefik.default",
			host:         "abc.traefik.default",
			tcp1620Skip:  true,
			siberianSkip: true,
		}, opts(nil))
		if res.Tls == nil || !res.Tls.SelfSigned || res.Tls.Untrusted ||
			res.Tls.HostnameMismatch || res.Tls.HostnameUnchecked {
			t.Fatalf("unexpected flags for non-CA self-signed leaf: %+v", res.Tls)
		}
	})

	t.Run("empty SNI marks HostnameUnchecked without HostnameMismatch", func(t *testing.T) {
		caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		caTpl := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: "Trusted Root"},
			NotBefore:             now.Add(-time.Hour),
			NotAfter:              now.Add(24 * time.Hour),
			KeyUsage:              x509.KeyUsageCertSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
		caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		caCert, err := x509.ParseCertificate(caDER)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AddCert(caCert)

		leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leafTpl := &x509.Certificate{
			SerialNumber: big.NewInt(2),
			Subject:      pkix.Name{CommonName: "service.example"},
			DNSNames:     []string{"service.example"},
			NotBefore:    now.Add(-time.Hour),
			NotAfter:     now.Add(24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, caTpl, &leafKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		addr := serveCert(t, [][]byte{leafDER, caDER}, leafKey)
		res := checkHost(t.Context(), checkInput{
			group:        "NoSni",
			ip:           addr.Addr(),
			port:         int(addr.Port()),
			tcp1620Skip:  true,
			siberianSkip: true,
		}, opts(roots))
		if res.Tls == nil || res.Tls.SelfSigned || res.Tls.Untrusted ||
			res.Tls.HostnameMismatch || !res.Tls.HostnameUnchecked {
			t.Fatalf("unexpected flags for empty SNI: %+v", res.Tls)
		}
	})

	t.Run("expired leaf keeps CA trust distinction", func(t *testing.T) {
		caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		caTpl := &x509.Certificate{
			SerialNumber:          big.NewInt(1),
			Subject:               pkix.Name{CommonName: "Test Root"},
			NotBefore:             now.Add(-72 * time.Hour),
			NotAfter:              now.Add(72 * time.Hour),
			KeyUsage:              x509.KeyUsageCertSign,
			BasicConstraintsValid: true,
			IsCA:                  true,
		}
		caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		caCert, err := x509.ParseCertificate(caDER)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AddCert(caCert)

		leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leafTpl := &x509.Certificate{
			SerialNumber: big.NewInt(2),
			Subject:      pkix.Name{CommonName: "expired.example"},
			DNSNames:     []string{"expired.example"},
			NotBefore:    now.Add(-48 * time.Hour),
			NotAfter:     now.Add(-24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
			ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, caTpl, &leafKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		addr := serveCert(t, [][]byte{leafDER, caDER}, leafKey)
		in := checkInput{
			group:        "Expired",
			ip:           addr.Addr(),
			port:         int(addr.Port()),
			sni:          "expired.example",
			host:         "expired.example",
			tcp1620Skip:  true,
			siberianSkip: true,
		}

		trustedRes := checkHost(t.Context(), in, opts(roots))
		if trustedRes.Tls == nil {
			t.Fatalf("expected non-nil Tls for expired cert from trusted CA")
		}
		notAfter, parseErr := time.Parse(time.RFC3339, trustedRes.Tls.NotAfter)
		if trustedRes.Tls.SelfSigned || trustedRes.Tls.Untrusted ||
			parseErr != nil || !notAfter.Before(now) {
			t.Fatalf("expired cert from trusted CA should not be marked Untrusted: %+v", trustedRes.Tls)
		}

		untrustedRes := checkHost(t.Context(), in, opts(nil))
		if untrustedRes.Tls == nil || untrustedRes.Tls.SelfSigned || !untrustedRes.Tls.Untrusted {
			t.Fatalf("expired cert from untrusted CA should be marked Untrusted: %+v", untrustedRes.Tls)
		}
	})
}

func TestSiberianErrRankPrefersTimeoutOverHandshakeFail(t *testing.T) {
	if siberianErrRank(inetutil.ErrTlsHandshakeTimeout) <= siberianErrRank(inetutil.ErrTlsHandshakeFail) {
		t.Fatal("expected ErrTlsHandshakeTimeout to outrank ErrTlsHandshakeFail")
	}
	if siberianErrRank(inetutil.ErrTlsHandshakeFail) <= siberianErrRank(inetutil.ErrInternal) {
		t.Fatal("expected ErrTlsHandshakeFail to outrank non-detected errors")
	}
	if siberianErrRank(nil) != 0 {
		t.Fatal("expected nil error rank 0")
	}
}

func TestSiberianCheckSeqPrefersTimeoutEvenWhenHandshakeFailsFirst(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))

	// First connection closes abruptly or fails TLS handshake fast; subsequent ones stall until TlsHandshakeTimeout.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var count atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		var held []net.Conn
		defer func() {
			for _, c := range held {
				c.Close()
			}
		}()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if count.Add(1) == 1 {
				// Return TLS alert handshake_failure immediately.
				// TLS record header: type=21(alert), version=0x0303, len=2, level=2(fatal), desc=40(handshake_failure)
				_, _ = c.Write([]byte{21, 3, 3, 0, 2, 2, 40})
				c.Close()
			} else {
				held = append(held, c)
			}
		}
	}()
	t.Cleanup(func() { ln.Close(); <-done })

	addr := ln.Addr().(*net.TCPAddr).AddrPort()
	passed, gotErr := siberianCheckSeq(t.Context(), inetutil.TlsConnOpt{
		Ip:                  addr.Addr(),
		Port:                int(addr.Port()),
		TcpConnTimeout:      time.Second,
		TlsHandshakeTimeout: 80 * time.Millisecond,
		Fingerprint:         "chrome",
	}, "test.example", 4)
	if passed != 0 || !errors.Is(gotErr, inetutil.ErrTlsHandshakeTimeout) {
		t.Fatalf("passed=%d err=%v, want passed=0 and ErrTlsHandshakeTimeout", passed, gotErr)
	}
}
