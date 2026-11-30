package inetutil

import (
	"context"
	stdtls "crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
)

func TestHttpResponseWithNonSuccessStatus(t *testing.T) {
	const body = `{"message":"temporarily unavailable"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(body))
	}))
	defer server.Close()

	opt := HttpOpt{Close: true}
	code, err := HeadFirstResponse(t.Context(), server.URL, opt)
	if err != nil || code != http.StatusServiceUnavailable {
		t.Fatalf("HEAD returned %d, %v", code, err)
	}
	got, err := Get(t.Context(), server.URL, opt)
	if err != nil || string(got) != body {
		t.Fatalf("GET returned %q, %v", got, err)
	}
	var payload struct{ Message string }
	if err := GetAndUnmarshal(t.Context(), server.URL, &payload, opt); err != nil || payload.Message != "temporarily unavailable" {
		t.Fatalf("GET and decode returned %+v, %v", payload, err)
	}
}

func TestHttpCloseAcrossRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !r.Close {
			t.Errorf("%s permits connection reuse", r.URL.Path)
		}
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/final", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer server.Close()

	if body, err := Get(t.Context(), server.URL, HttpOpt{Close: true}); err != nil || string(body) != "ok" {
		t.Fatalf("GET after redirect returned %q, %v", body, err)
	}
}

func TestTlsCertificateVerificationRemainsOptIn(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	cfg := config.Clone()
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))
	addr := netip.MustParseAddrPort(server.Listener.Addr().String())
	opt := TlsConnOpt{Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com"}
	conn, err := GetHandshakedUTlsConn(t.Context(), opt)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()

	opt.VerifyCertificate = true
	if _, err := GetHandshakedUTlsConn(t.Context(), opt); !errors.Is(err, ErrTlsCertificateInvalid) {
		t.Fatalf("expected a certificate verification error, got %v", err)
	}

	cfg.InetUtil.Iface = "dpich-nonexistent-interface"
	t.Cleanup(config.Override(cfg))
	if _, err := GetHandshakedUTlsConn(t.Context(), opt); !errors.Is(err, ErrLocalInterface) {
		t.Fatalf("invalid interface was ignored: %v", err)
	}
	if _, err := Get(t.Context(), server.URL, HttpOpt{}); !errors.Is(err, ErrLocalInterface) {
		t.Fatalf("HTTP ignored the invalid interface: %v", err)
	}
	if _, err := OpenDownload(t.Context(), server.URL, 1); !errors.Is(err, ErrLocalInterface) {
		t.Fatalf("OpenDownload ignored the invalid interface: %v", err)
	}
}

func TestTlsPreservesContextCanceled(t *testing.T) {
	cfg := config.Clone()
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	ctx, cancel := context.WithCancel(t.Context())
	addr := listener.Addr().(*net.TCPAddr).AddrPort()
	errCh := make(chan error, 1)
	go func() {
		_, err := GetHandshakedUTlsConn(ctx, TlsConnOpt{Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com"})
		errCh <- err
	}()
	peer := <-accepted
	defer peer.Close()
	cancel()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled handshake returned %v, want context.Canceled", err)
	}
}

func TestHttpAndTlsUseConfiguredSourceAddress(t *testing.T) {
	const source = "127.0.0.2"
	probe, err := net.Listen("tcp4", source+":0")
	if err != nil {
		t.Skipf("secondary loopback unavailable: %v", err)
	}
	probe.Close()

	cfg := config.Clone()
	cfg.InetUtil.Iface = source
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))
	sources := make(chan string, 3)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	server.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		sources <- conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr().String()
		return ctx
	}
	server.StartTLS()
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	// Use plain HTTP on its own listener to test the standard HTTP client.
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			t.Error(err)
		}
		sources <- ip
		if r.URL.Path == "/download" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer httpServer.Close()
	if code, err := HeadFirstResponse(ctx, httpServer.URL, HttpOpt{Close: true}); err != nil || code != http.StatusNoContent {
		t.Fatalf("HTTP with configured interface returned %d, %v", code, err)
	}
	dl, err := OpenDownload(ctx, httpServer.URL+"/download", 1)
	if err != nil {
		t.Fatalf("OpenDownload with configured interface returned %v", err)
	}
	dl.Close()
	addr := netip.MustParseAddrPort(server.Listener.Addr().String())
	conn, err := GetHandshakedUTlsConn(ctx, TlsConnOpt{
		Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	for _, protocol := range []string{"HTTP", "Download", "TLS"} {
		select {
		case got := <-sources:
			if got != source {
				t.Errorf("%s source = %q, want %q", protocol, got, source)
			}
		case <-ctx.Done():
			t.Fatalf("%s did not connect: %v", protocol, ctx.Err())
		}
	}
}

func TestSupportedFingerprintsMatchConfig(t *testing.T) {
	got := slices.Sorted(maps.Keys(fingerprints))
	want := slices.Sorted(slices.Values(config.SupportedFingerprints))
	if !slices.Equal(got, want) {
		t.Fatalf("inetutil fingerprints %v, config accepts %v", got, want)
	}
}

func TestOpenDownloadLimitsBody(t *testing.T) {
	const limit = 8
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		size := limit
		if r.URL.Path == "/large" {
			size++
		}
		// Flushing first hides the length, so only the body reader can enforce the limit.
		w.(http.Flusher).Flush()
		io.WriteString(w, strings.Repeat("x", size))
	}))
	defer server.Close()
	for _, tc := range []struct {
		path    string
		wantErr bool
	}{{"/exact", false}, {"/large", true}} {
		body, err := OpenDownload(t.Context(), server.URL+tc.path, limit)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(body)
		body.Close()
		if tc.wantErr != (err != nil) || len(data) > limit {
			t.Fatalf("%s: read %d bytes, error %v", tc.path, len(data), err)
		}
	}
}

func TestHttpClientUsesUTlsAndHttp2(t *testing.T) {
	cfg := config.Clone()
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))

	var sawExpectedHello bool
	var sawProtoMajor int
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawProtoMajor = r.ProtoMajor
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	server.EnableHTTP2 = true
	server.TLS = &stdtls.Config{
		NextProtos: []string{"h2"},
		GetConfigForClient: func(hello *stdtls.ClientHelloInfo) (*stdtls.Config, error) {
			if slices.Equal(hello.SupportedProtos, []string{"h2", "http/1.1"}) &&
				slices.Contains(hello.SupportedCurves, stdtls.X25519MLKEM768) {
				sawExpectedHello = true
			}
			return nil, nil
		},
	}
	server.StartTLS()
	defer server.Close()

	// Without trusted roots the untrusted test server certificate must be rejected.
	if _, err := Get(t.Context(), server.URL, HttpOpt{Close: true}); err == nil {
		t.Fatal("expected certificate verification failure without trusted root CAs")
	}
	if !sawExpectedHello {
		t.Fatal("http.Client did not use Chrome uTLS ClientHello")
	}

	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	tr := newHttpTransport(net.Dialer{}, "chrome", nil, pool)
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}

	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "ok" || sawProtoMajor != 2 {
		t.Fatalf("GET over uTLS+HTTP/2 returned %q (proto HTTP/%d), err=%v", body, sawProtoMajor, err)
	}

	resp, err = client.Head(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || sawProtoMajor != 2 {
		t.Fatalf("HEAD over uTLS+HTTP/2 returned %d (proto HTTP/%d)", resp.StatusCode, sawProtoMajor)
	}
}

func TestTlsDoHttpRequestSupportsHttp1AndHttp2(t *testing.T) {
	cfg := config.Clone()
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))

	for _, useH2 := range []bool{false, true} {
		name := "http1"
		wantMajor := 1
		if useH2 {
			name = "http2"
			wantMajor = 2
		}
		t.Run(name, func(t *testing.T) {
			var gotMajor int
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMajor = r.ProtoMajor
				w.WriteHeader(http.StatusOK)
				w.Write([]byte("pong"))
			}))
			if useH2 {
				server.EnableHTTP2 = true
				server.TLS = &stdtls.Config{NextProtos: []string{"h2"}}
			}
			server.StartTLS()
			defer server.Close()

			addr := netip.MustParseAddrPort(server.Listener.Addr().String())
			conn, err := GetHandshakedUTlsConn(t.Context(), TlsConnOpt{
				Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
				TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()

			if useH2 && conn.ConnectionState().NegotiatedProtocol != "h2" {
				t.Fatalf("negotiated ALPN = %q, want h2", conn.ConnectionState().NegotiatedProtocol)
			}
			req, err := http.NewRequest(http.MethodPost, server.URL+"/probe", strings.NewReader("hello"))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := TlsDoHttpRequest(t.Context(), conn, req)
			if err != nil {
				t.Fatal(err)
			}
			if err := TlsDiscardHttpBody(t.Context(), resp.Body); err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK || gotMajor != wantMajor {
				t.Fatalf("got status=%d proto=HTTP/%d, want 200 HTTP/%d", resp.StatusCode, gotMajor, wantMajor)
			}
		})
	}
}

func TestTlsDoHttpRequestHandlesIPv6HostAndMalformedHttp2(t *testing.T) {
	cfg := config.Clone()
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))

	t.Run("ipv6 host without port", func(t *testing.T) {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ProtoMajor != 2 || r.Host != "[2001:db8::1]" {
				t.Errorf("got HTTP/%d Host=%q", r.ProtoMajor, r.Host)
			}
			w.WriteHeader(http.StatusOK)
		}))
		server.EnableHTTP2 = true
		server.TLS = &stdtls.Config{NextProtos: []string{"h2"}}
		server.StartTLS()
		defer server.Close()

		addr := netip.MustParseAddrPort(server.Listener.Addr().String())
		conn, err := GetHandshakedUTlsConn(t.Context(), TlsConnOpt{
			Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
			TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()

		req, err := http.NewRequest(http.MethodHead, "https://[2001:db8::1]/probe", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := TlsDoHttpRequest(t.Context(), conn, req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("malformed http2 response", func(t *testing.T) {
		certServer := httptest.NewTLSServer(http.NotFoundHandler())
		cert := certServer.TLS.Certificates[0]
		certServer.Close()

		ln, err := stdtls.Listen("tcp", "127.0.0.1:0", &stdtls.Config{
			Certificates: []stdtls.Certificate{cert},
			NextProtos:   []string{"h2"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()

		done := make(chan struct{})
		defer close(done)
		go func() {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			_, _ = c.Read(make([]byte, 24))
			_, _ = c.Write([]byte("NOT_HTTP2_GARBAGE\r\n"))
			<-done
		}()

		addr := netip.MustParseAddrPort(ln.Addr().String())
		conn, err := GetHandshakedUTlsConn(t.Context(), TlsConnOpt{
			Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
			TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()

		req, err := http.NewRequest(http.MethodHead, "https://example.com/probe", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := TlsDoHttpRequest(ctx, conn, req); !errors.Is(err, ErrHttpMalformedResponse) {
			t.Fatalf("got %v, want ErrHttpMalformedResponse", err)
		}
	})
}

func TestGetHandshakedUTlsConnTimed(t *testing.T) {
	cfg := config.Clone()
	cfg.InetUtil.Fingerprint = "chrome"
	t.Cleanup(config.Override(cfg))

	t.Run("records tcp and tls timings on success", func(t *testing.T) {
		server := httptest.NewTLSServer(http.NotFoundHandler())
		defer server.Close()

		addr := netip.MustParseAddrPort(server.Listener.Addr().String())
		conn, timing, err := GetHandshakedUTlsConnTimed(t.Context(), TlsConnOpt{
			Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
			TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		if timing.Tcp <= 0 || timing.Tls <= 0 {
			t.Fatalf("expected positive tcp and tls timings, got %+v", timing)
		}
	})

	t.Run("preserves tcp timing when tls fails", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				c.Close()
			}
		}()

		addr := netip.MustParseAddrPort(ln.Addr().String())
		conn, timing, err := GetHandshakedUTlsConnTimed(t.Context(), TlsConnOpt{
			Ip: addr.Addr(), Port: int(addr.Port()), Sni: "example.com",
			TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
		})
		if conn != nil {
			conn.Close()
		}
		if err == nil {
			t.Fatal("expected TLS failure when peer closes immediately")
		}
		if timing.Tcp <= 0 || timing.Tls != 0 {
			t.Fatalf("expected Tcp > 0 and Tls == 0 on TLS failure, got %+v", timing)
		}
	})
}
