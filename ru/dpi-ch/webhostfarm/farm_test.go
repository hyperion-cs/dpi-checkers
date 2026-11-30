package webhostfarm

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"go4.org/netipx"
)

var defaultFarmOpt = PoolOpt{
	Workers:          2,
	ConnTimeout:      250 * time.Millisecond,
	HandshakeTimeout: 250 * time.Millisecond,
}

func farmTestConfig(t *testing.T) {
	t.Helper()
	cfg := config.Clone()
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))
}

func farmTestSet(t *testing.T, ips ...string) *netipx.IPSet {
	t.Helper()
	var b netipx.IPSetBuilder
	for _, ip := range ips {
		b.Add(netip.MustParseAddr(ip))
	}
	set, err := b.IPSet()
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func farmTestTLS(t *testing.T, state func(net.Conn, http.ConnState)) *httptest.Server {
	t.Helper()
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Listener.Close()
	server.Listener = listener
	server.Config.ConnState = state
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func TestFarmCancelsHandshake(t *testing.T) {
	farmTestConfig(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	peerCh := make(chan net.Conn, 1)
	go func() {
		peer, _ := listener.Accept()
		peerCh <- peer
	}()
	var subnets netipx.IPSetBuilder
	subnets.AddPrefix(netip.MustParsePrefix("127.0.0.1/32"))
	set, _ := subnets.IPSet()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		for range farm(ctx, Target{Subnets: set, Count: 1, Port: listener.Addr().(*net.TCPAddr).Port}, 0, 0) {
		}
		close(done)
	}()
	select {
	case peer := <-peerCh:
		defer peer.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			peer.Close()
			<-done
			t.Fatal("farm ignored cancellation during TLS handshake")
		}
	case <-time.After(time.Second):
		t.Fatal("farm did not connect to the local peer")
	}
}

func TestFarmStreamsBeforeLastProbe(t *testing.T) {
	farmTestConfig(t)
	secondStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	var accepted atomic.Int32
	server := farmTestTLS(t, func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew && accepted.Add(1) == 2 {
			close(secondStarted)
			<-release
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		unblock()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("farm did not stop after cleanup cancellation")
		}
	})
	set := farmTestSet(t, "127.0.0.1", "127.0.0.2")
	items := make(chan struct{}, 2)
	go func() {
		defer close(done)
		for range farm(ctx, Target{Subnets: set, Count: 2, Port: server.Listener.Addr().(*net.TCPAddr).Port}, 5*time.Second, 5*time.Second) {
			items <- struct{}{}
		}
	}()
	select {
	case <-items:
	case <-time.After(time.Second):
		t.Fatal("first host waited for the last probe")
	}
	select {
	case <-secondStarted:
	case <-time.After(time.Second):
		t.Fatal("farm did not start the second probe")
	}
	select {
	case <-done:
		t.Fatal("farm finished while the second probe was blocked")
	default:
	}
	unblock()
	select {
	case <-items:
	case <-time.After(time.Second):
		t.Fatal("second host did not arrive after releasing its probe")
	}
}

func TestFarmBoundaries(t *testing.T) {
	farmTestConfig(t)
	server := farmTestTLS(t, nil)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	unused, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := unused.Addr().(*net.TCPAddr).Port
	unused.Close()
	set := farmTestSet(t, "127.0.0.1", "127.0.0.2")
	for _, tt := range []struct {
		name     string
		set      *netipx.IPSet
		count    int
		port     int
		canceled bool
		want     int
	}{
		{"count limit", set, 1, port, false, 1},
		{"exhausted set", set, 3, port, false, 2},
		{"fallback", set, 3, closedPort, false, 1},
		{"empty set", farmTestSet(t), 1, port, false, 0},
		{"zero count", set, 0, port, false, 0},
		{"negative count", set, -1, port, false, 0},
		{"canceled", set, 1, port, true, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if tt.canceled {
				cancel()
			}
			count := 0
			seen := map[netip.Addr]bool{}
			for ip := range farm(ctx, Target{Subnets: tt.set, Count: tt.count, Port: tt.port}, defaultFarmOpt.ConnTimeout, defaultFarmOpt.HandshakeTimeout) {
				count++
				if !ip.IsValid() || !tt.set.Contains(ip) || seen[ip] {
					t.Errorf("invalid or duplicate result: %v", ip)
				}
				seen[ip] = true
			}
			if count != tt.want {
				t.Fatalf("got %d hosts, want %d", count, tt.want)
			}
			if !tt.canceled && ctx.Err() != nil {
				t.Fatal("farm finished only after the context deadline")
			}
		})
	}
}

func TestFarmSkipsFallbackAfterSuccess(t *testing.T) {
	farmTestConfig(t)
	first := make(chan netip.Addr, 1)
	var accepted atomic.Int32
	server := farmTestTLS(t, func(conn net.Conn, state http.ConnState) {
		if state != http.StateNew {
			return
		}
		switch accepted.Add(1) {
		case 1:
			first <- conn.LocalAddr().(*net.TCPAddr).AddrPort().Addr().Unmap()
		case 2:
			conn.Close()
		}
	})
	set := farmTestSet(t, "127.0.0.1", "127.0.0.2")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	var found []netip.Addr
	for ip := range farm(ctx, Target{Subnets: set, Count: 2, Port: server.Listener.Addr().(*net.TCPAddr).Port}, defaultFarmOpt.ConnTimeout, defaultFarmOpt.HandshakeTimeout) {
		found = append(found, ip)
	}
	if accepted.Load() != 2 || ctx.Err() != nil {
		t.Fatalf("got %d probes, context: %v", accepted.Load(), ctx.Err())
	}
	if want := <-first; len(found) != 1 || found[0] != want {
		t.Fatalf("got %v, want only the successful address %v", found, want)
	}
}

func TestGochanBag(t *testing.T) {
	farmTestConfig(t)
	server := farmTestTLS(t, nil)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	set := farmTestSet(t, "127.0.0.1", "127.0.0.2")
	jobs := []Job[string]{
		{Bag: "first", In: Target{Subnets: set, Count: 2, Port: port}},
		{Bag: "second", In: Target{Subnets: set, Count: 1, Port: port}},
	}
	const discoveryTimeout = 2 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), discoveryTimeout)
	defer cancel()
	seen := map[string]int{}
	for item := range Gochan(ctx, defaultFarmOpt, jobs) {
		seen[item.Bag]++
		if !set.Contains(item.Ip) {
			t.Errorf("unexpected discovered IP: %v", item)
		}
	}
	if ctx.Err() != nil || seen["first"] != 2 || seen["second"] != 1 || len(seen) != 2 {
		t.Fatalf("got %v, context: %v", seen, ctx.Err())
	}
}

func TestGochanCancelsBlockedOutput(t *testing.T) {
	farmTestConfig(t)
	closed := make(chan struct{})
	var probes atomic.Int32
	server := farmTestTLS(t, func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed && probes.Add(1) == 1 {
			close(closed)
		}
	})
	jobs := []Job[string]{
		{
			Bag: "local",
			In: Target{
				Subnets: farmTestSet(t, "127.0.0.1", "127.0.0.2"),
				Count:   2,
				Port:    server.Listener.Addr().(*net.TCPAddr).Port,
			},
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opt := defaultFarmOpt
	opt.Workers = 1
	out := Gochan(ctx, opt, jobs)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("farm did not finish first TLS probe")
	}
	cancel()
	done := make(chan struct{})
	go func() {
		for range out {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("farm workers did not close a blocked output after cancellation")
	}
}

func TestRandomAddressesExhaustIpv4Ranges(t *testing.T) {
	var builder netipx.IPSetBuilder
	builder.AddPrefix(netip.MustParsePrefix("192.0.2.0/30"))
	builder.AddPrefix(netip.MustParsePrefix("198.51.100.0/31"))
	builder.AddPrefix(netip.MustParsePrefix("2001:db8::/126"))
	set, err := builder.IPSet()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	want := farmTestSet(t, "192.0.2.0", "192.0.2.1", "192.0.2.2", "192.0.2.3", "198.51.100.0", "198.51.100.1")
	seen := make(map[netip.Addr]bool)
	for ip := range randomIpsIter(ctx, set) {
		if !want.Contains(ip) || seen[ip] {
			t.Fatalf("unexpected or duplicate address: %v", ip)
		}
		seen[ip] = true
	}
	if len(seen) != 6 || ctx.Err() != nil {
		t.Fatalf("got %d addresses, context: %v", len(seen), ctx.Err())
	}
}

func TestRandomAddressesFromFullIpv4Range(t *testing.T) {
	var builder netipx.IPSetBuilder
	builder.AddPrefix(netip.MustParsePrefix("0.0.0.0/0"))
	set, err := builder.IPSet()
	if err != nil {
		t.Fatal(err)
	}
	for ip := range randomIpsIter(t.Context(), set) {
		if !ip.Is4() {
			t.Fatalf("expected an IPv4 address, got %v", ip)
		}
		return
	}
	t.Fatal("no address from the full IPv4 range")
}

func TestFarmStopsImmediatelyOnPermanentLocalErrors(t *testing.T) {
	var builder netipx.IPSetBuilder
	builder.AddPrefix(netip.MustParsePrefix("192.0.2.0/24"))
	set, err := builder.IPSet()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		iface       string
		fingerprint string
	}{
		{name: "invalid interface", iface: "203.0.113.254", fingerprint: "chrome"},
		{name: "unknown fingerprint", iface: "", fingerprint: "bogus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Clone()
			cfg.InetUtil.Iface = tc.iface
			cfg.InetUtil.Fingerprint = tc.fingerprint
			t.Cleanup(config.Override(cfg))

			ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
			defer cancel()
			count := 0
			for range farm(ctx, Target{Subnets: set, Count: 1, Port: 443}, time.Second, time.Second) {
				count++
			}
			if count != 0 || ctx.Err() != nil {
				t.Fatalf("farm yielded %d hosts with ctx err %v; expected immediate exit", count, ctx.Err())
			}
		})
	}
}
