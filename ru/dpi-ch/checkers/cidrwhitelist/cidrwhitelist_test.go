package cidrwhitelist

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

func TestCheckDistinguishesReachabilityAndCancellation(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wait" {
			close(started)
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	cfg := config.Clone()
	cfg.Checkers.CidrWhitelist.Timeout = time.Second
	cfg.Checkers.CidrWhitelist.Regular = []string{server.URL}
	t.Cleanup(config.Override(cfg))
	if err := Check(t.Context()); err != nil {
		t.Fatalf("an HTTP response confirms reachability, got %v", err)
	}

	cfg.Checkers.CidrWhitelist.Regular = []string{server.URL + "/wait"}
	t.Cleanup(config.Override(cfg))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- Check(ctx) }()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("probe did not reach the server")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check returned %v", err)
	}
}

func TestCheckCountsFirstResponseAndRejectsInvalidInterface(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Location", "://[invalid")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()

	cfg := config.Clone()
	cfg.Checkers.CidrWhitelist.Timeout = time.Second
	cfg.Checkers.CidrWhitelist.Regular = []string{server.URL}
	t.Cleanup(config.Override(cfg))
	if err := Check(t.Context()); err != nil || requests.Load() != 1 {
		t.Fatalf("redirect response: %v, requests: %d", err, requests.Load())
	}

	cfg.InetUtil.Iface = "dpich-nonexistent-interface"
	t.Cleanup(config.Override(cfg))
	if err := Check(t.Context()); !errors.Is(err, inetutil.ErrLocalInterface) || requests.Load() != 1 {
		t.Fatalf("invalid interface: %v, requests: %d", err, requests.Load())
	}
}

func TestCheckReachabilityMatrix(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/reachable" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		conn.Close()
	}))
	defer server.Close()
	for _, tc := range []struct {
		name, regular, allowed string
		want                   error
	}{
		{"both reachable", "/reachable", "/reachable", nil},
		{"regular reachable", "/reachable", "/missing", nil},
		{"only whitelist reachable", "/missing", "/reachable", ErrDetected},
		{"both unreachable", "/missing", "/missing", ErrNoInetAccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Clone()
			cfg.Checkers.CidrWhitelist.Timeout = time.Second
			cfg.Checkers.CidrWhitelist.Regular = []string{server.URL + tc.regular}
			cfg.Checkers.CidrWhitelist.Whitelisted = []string{server.URL + tc.allowed}
			t.Cleanup(config.Override(cfg))
			if err := Check(t.Context()); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestUnassignedSourceAddressIsNotAWhitelistVerdict(t *testing.T) {
	const source = "192.0.2.231"
	listener, err := net.Listen("tcp4", source+":0")
	if err == nil {
		listener.Close()
		t.Skip("host permits binding the chosen test address")
	}
	if !errors.Is(err, syscall.EADDRNOTAVAIL) {
		t.Skipf("platform reports unavailable source address differently: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("probe ignored the requested source address")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	cfg := config.Clone()
	cfg.InetUtil.Iface = source
	cfg.Checkers.CidrWhitelist.Regular = []string{server.URL}
	cfg.Checkers.CidrWhitelist.Whitelisted = []string{server.URL}
	cfg.Checkers.CidrWhitelist.Timeout = time.Second
	t.Cleanup(config.Override(cfg))
	if err := Check(t.Context()); !errors.Is(err, inetutil.ErrLocalInterface) || Completed(err) {
		t.Fatalf("got %v, want a source binding error with no verdict", err)
	}
}
