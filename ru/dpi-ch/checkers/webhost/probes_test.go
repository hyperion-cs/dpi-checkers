package webhost

import (
	"context"
	"crypto/tls"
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
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/internal/testutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

func TestAliveSniDifferential(t *testing.T) {
	const original = "original.example"
	for _, tc := range []struct {
		name    string
		allowed string
		want    error
		names   []string
	}{
		{"original succeeds", original, nil, []string{original}},
		{"control succeeds", "google.com", ErrBlockedBySni, []string{original, "cf.com", "google.com"}},
		{"all names fail", "", inetutil.ErrTlsInternal, []string{original, "cf.com", "google.com"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testutil.WebhostConfig(t)
			t.Cleanup(config.Override(cfg))
			var mu sync.Mutex
			var names []string
			server := httptest.NewUnstartedServer(http.NotFoundHandler())
			server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
				mu.Lock()
				names = append(names, hello.ServerName)
				mu.Unlock()
				if hello.ServerName != tc.allowed {
					return nil, errors.New("reject SNI")
				}
				return nil, nil
			}}
			server.StartTLS()
			defer server.Close()
			addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
			conn, timing, err, cause := checkHandshakes(t.Context(), inetutil.TlsConnOpt{
				Ip: addr.Addr(), Port: int(addr.Port()), Sni: original,
				TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
			}, false)
			if err == nil {
				conn.Close()
			}
			mu.Lock()
			defer mu.Unlock()
			if !errors.Is(err, tc.want) || !slices.Equal(names, tc.names) {
				t.Fatalf("SNI sequence %v, error %v, want %v and %v", names, err, tc.names, tc.want)
			}
			if timing.Tcp <= 0 {
				t.Fatalf("expected positive TCP timing even on SNI error/success, got %+v", timing)
			}
			if tc.want == ErrBlockedBySni && (AliveOutcome(err) != Detected || cause == nil || timing.Tls != 0) {
				t.Fatalf("SNI-only rejection missed outcome/cause/timing: err=%v cause=%v timing=%+v", err, cause, timing)
			}
		})
	}
}

func TestL4PostExchange(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	const payload = 65_536 // Default L4 probe payload.
	const name = "l4.example"
	for _, tc := range []struct {
		name     string
		response string
		want     error
	}{
		{"exchange succeeds", "complete", nil},
		{"stalls before headers", "none", inetutil.ErrTcpReadTimeout},
		{"stalls after first response bytes", "partial", inetutil.ErrTcpReadTimeout},
		{"run canceled after payload", "cancel", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(config.Override(cfg))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			received := make(chan int64, 1)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.Close || r.Host != name || r.TLS.ServerName != name {
					t.Errorf("POST properties: method=%s close=%v host=%s SNI=%s", r.Method, r.Close, r.Host, r.TLS.ServerName)
				}
				size, err := io.Copy(io.Discard, r.Body)
				if err != nil {
					t.Errorf("reading payload: %v", err)
				}
				received <- size
				switch tc.response {
				case "complete":
					fmt.Fprint(w, "reply")
				case "partial":
					w.Header().Set("Content-Length", "24")
					fmt.Fprint(w, "partial")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				case "cancel":
					cancel()
					<-r.Context().Done()
				case "none":
					<-r.Context().Done()
				}
			}))
			defer server.Close()
			addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
			throughput, err := checkTcp1620(ctx, inetutil.TlsConnOpt{
				Ip: addr.Addr(), Port: int(addr.Port()), Sni: name, TlsHandshakeTimeout: time.Second,
			}, name, hostCheckOptions{readTimeout: 300 * time.Millisecond, writeTimeout: time.Second}, payload)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			select {
			case size := <-received:
				if size != payload {
					t.Fatalf("received %d bytes, want %d", size, payload)
				}
			default:
				t.Fatal("failed before the server received the POST body")
			}
			if tc.want == nil && (throughput.TxBytes <= payload || throughput.RxBytes < int64(len("reply"))) {
				t.Fatalf("incomplete throughput: %+v", throughput)
			}
			if tc.want == context.Canceled && Tcp1620Outcome(err) == Detected {
				t.Fatal("canceled L4 probe was reported as detected")
			}
			if tc.want == inetutil.ErrTcpReadTimeout && Tcp1620Outcome(err) != Detected {
				t.Fatal("L4 timeout was not detected")
			}
		})
	}
}

func TestSiberianConcurrentSeries(t *testing.T) {
	const count = 4
	for _, tc := range []struct {
		name     string
		sni      string
		failFrom int // 1-based connection index from which mode applies (0 = none)
		mode     string
		want     error
	}{
		{name: "clear configured SNI", sni: "configured.example"},
		{name: "clear empty SNI uses random", sni: ""},
		{name: "all time out", sni: "configured.example", failFrom: 1, mode: "stall", want: inetutil.ErrTlsHandshakeTimeout},
		{name: "one times out", sni: "configured.example", failFrom: 4, mode: "stall", want: inetutil.ErrTlsHandshakeTimeout},
		{name: "one rejects TLS", sni: "configured.example", failFrom: 4, mode: "alert", want: inetutil.ErrTlsHandshakeFail},
		{name: "all reject TLS", sni: "", failFrom: 1, mode: "alert", want: nil},
		{name: "non-detected alert", sni: "configured.example", failFrom: 4, mode: "internal", want: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testutil.WebhostConfig(t)
			cfg.InetUtil.Fingerprint = "firefox"
			t.Cleanup(config.Override(cfg))
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			var mu sync.Mutex
			var seenSni string
			calls := 0
			allParallel := make(chan struct{})
			server := httptest.NewUnstartedServer(http.NotFoundHandler())
			server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
				if !slices.Equal(hello.SupportedProtos, []string{"h2", "http/1.1"}) || !slices.Contains(hello.SupportedCurves, tls.X25519MLKEM768) {
					t.Errorf("unexpected Siberian ClientHello: ALPN=%v curves=%v", hello.SupportedProtos, hello.SupportedCurves)
				}
				mu.Lock()
				calls++
				idx := calls
				if seenSni == "" {
					seenSni = hello.ServerName
				} else if hello.ServerName != seenSni {
					t.Errorf("SNI changed mid-series: got %q, want %q", hello.ServerName, seenSni)
				}
				if tc.sni != "" && hello.ServerName != tc.sni {
					t.Errorf("SNI = %q, want %q", hello.ServerName, tc.sni)
				}
				if tc.sni == "" && (hello.ServerName == "" || !strings.HasSuffix(hello.ServerName, ".com")) {
					t.Errorf("expected random .com SNI when empty, got %q", hello.ServerName)
				}
				if idx == count {
					close(allParallel)
				}
				mu.Unlock()

				select {
				case <-allParallel:
				case <-ctx.Done():
					return nil, ctx.Err()
				}

				if tc.failFrom > 0 && idx >= tc.failFrom {
					switch tc.mode {
					case "alert":
						// Disjoint cipher suites make the TLS server send handshake_failure.
						rejected := server.TLS.Clone()
						rejected.GetConfigForClient = nil
						rejected.MaxVersion = tls.VersionTLS12
						rejected.CipherSuites = []uint16{tls.TLS_RSA_WITH_RC4_128_SHA}
						return rejected, nil
					case "internal":
						return nil, errors.New("reject with internal_error")
					case "stall":
						_, err := hello.Conn.Read(make([]byte, 1))
						return nil, err
					}
				}
				return nil, nil
			}}
			server.StartTLS()
			defer server.Close()
			addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
			err := checkSiberian(ctx, inetutil.TlsConnOpt{
				Ip: addr.Addr(), Port: int(addr.Port()), Sni: tc.sni,
				TcpConnTimeout: time.Second, TlsHandshakeTimeout: 400 * time.Millisecond,
			}, "chrome")
			mu.Lock()
			defer mu.Unlock()
			if !errors.Is(err, tc.want) || calls != count {
				t.Fatalf("Siberian returned %v with %d connections, want %v and %d", err, calls, tc.want, count)
			}
			if tc.want != nil && SiberianOutcome(err) != Detected {
				t.Fatal("Siberian result was not detected")
			}
		})
	}
}

func TestL4WriteTimeoutAfterServerReceivedData(t *testing.T) {
	const payload = 8_000_000
	const receiveBuffer = 4_096
	const bytesBeforeStall = 1_024
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))
	received := make(chan error, 1)
	finished := make(chan struct{})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.CopyN(io.Discard, r.Body, bytesBeforeStall)
		conn, _, hijackErr := w.(http.Hijacker).Hijack()
		received <- errors.Join(err, hijackErr)
		if hijackErr == nil {
			defer conn.Close()
			<-finished
		}
	}))
	server.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		if err := conn.(*tls.Conn).NetConn().(*net.TCPConn).SetReadBuffer(receiveBuffer); err != nil {
			t.Error(err)
		}
		return ctx
	}
	server.StartTLS()
	defer server.Close()
	defer close(finished)
	addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
	_, err := checkTcp1620(t.Context(), inetutil.TlsConnOpt{
		Ip: addr.Addr(), Port: int(addr.Port()),
		TlsHandshakeTimeout: time.Second, TcpWriteBuf: receiveBuffer,
	}, "l4.example", hostCheckOptions{readTimeout: 2 * time.Second, writeTimeout: 500 * time.Millisecond}, payload)
	if !errors.Is(err, inetutil.ErrTcpWriteTimeout) || Tcp1620Outcome(err) != Detected {
		t.Fatalf("got %v, want a detected write timeout", err)
	}
	select {
	case err := <-received:
		if err != nil {
			t.Fatalf("server did not receive initial data: %v", err)
		}
	default:
		t.Fatal("client timed out before the server received the initial data")
	}
	if Tcp1620Outcome(inetutil.ErrTlsWriteBrokenPipe) != Unsupported {
		t.Fatal("broken pipe must be reported as unsupported")
	}
}

func TestAliveSniDifferentialPreservesOriginalError(t *testing.T) {
	const original = "original.example"
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))

	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if hello.ServerName == original {
			rejected := server.TLS.Clone()
			rejected.GetConfigForClient = nil
			rejected.MaxVersion = tls.VersionTLS12
			rejected.CipherSuites = []uint16{tls.TLS_RSA_WITH_RC4_128_SHA}
			return rejected, nil
		}
		return nil, errors.New("reject control SNI")
	}}
	server.StartTLS()
	defer server.Close()
	addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
	conn, _, err, _ := checkHandshakes(t.Context(), inetutil.TlsConnOpt{
		Ip: addr.Addr(), Port: int(addr.Port()), Sni: original,
		TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
	}, false)
	if conn != nil {
		conn.Close()
	}
	if !errors.Is(err, inetutil.ErrTlsHandshakeFail) {
		t.Fatalf("got %v, want original error %v", err, inetutil.ErrTlsHandshakeFail)
	}
}

func TestSiberianReturnsCanceledOnParentCancel(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := checkSiberian(ctx, inetutil.TlsConnOpt{
		Ip: netip.MustParseAddr("127.0.0.1"), Port: 443,
	}, "chrome")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

func TestAliveAndL4PostExchangeHttp2(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))

	const name = "h2.example"
	const payload = 65_536

	t.Run("alive and full payload over http2", func(t *testing.T) {
		var sawHeadMajor, sawPostMajor int
		var sawSize int64
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodHead {
				sawHeadMajor = r.ProtoMajor
				w.WriteHeader(http.StatusOK)
				return
			}
			sawPostMajor = r.ProtoMajor
			n, err := io.Copy(io.Discard, r.Body)
			if err != nil {
				t.Errorf("reading payload: %v", err)
			}
			sawSize = n
			fmt.Fprint(w, "ok")
		}))
		server.EnableHTTP2 = true
		server.TLS = &tls.Config{NextProtos: []string{"h2"}}
		server.StartTLS()
		defer server.Close()

		addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
		opt := inetutil.TlsConnOpt{
			Ip: addr.Addr(), Port: int(addr.Port()), Sni: name,
			TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
		}
		conn, _, err, _ := checkHandshakes(t.Context(), opt, false)
		if err != nil {
			t.Fatal(err)
		}
		httpInfo, _, err := checkAlive(t.Context(), name, conn, hostCheckOptions{readTimeout: time.Second, writeTimeout: time.Second})
		if err != nil {
			conn.Close()
			t.Fatalf("checkAlive over HTTP/2 failed: %v", err)
		}
		if httpInfo == nil || httpInfo.Proto != "HTTP/2.0" || httpInfo.Status != http.StatusOK {
			t.Fatalf("unexpected checkAlive http info: %+v", httpInfo)
		}
		conn.Close()

		thp, err := checkTcp1620(t.Context(), opt, name, hostCheckOptions{readTimeout: time.Second, writeTimeout: time.Second}, payload)
		if err != nil {
			t.Fatalf("checkTcp1620 over HTTP/2 failed: %v", err)
		}
		if sawHeadMajor != 2 || sawPostMajor != 2 || sawSize != payload || thp.TxBytes <= payload || thp.RxBytes <= 0 {
			t.Fatalf("unexpected HTTP/2 exchange: head=HTTP/%d post=HTTP/%d size=%d throughput=%+v",
				sawHeadMajor, sawPostMajor, sawSize, thp)
		}
	})

	t.Run("early response without reading body reports unsupported", func(t *testing.T) {
		const largePayload = 2_000_000
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Reply immediately and reset stream without draining the request body.
			w.WriteHeader(http.StatusRequestEntityTooLarge)
		}))
		server.EnableHTTP2 = true
		server.TLS = &tls.Config{NextProtos: []string{"h2"}}
		server.StartTLS()
		defer server.Close()

		addr := server.Listener.Addr().(*net.TCPAddr).AddrPort()
		_, err := checkTcp1620(t.Context(), inetutil.TlsConnOpt{
			Ip: addr.Addr(), Port: int(addr.Port()), Sni: name,
			TcpConnTimeout: time.Second, TlsHandshakeTimeout: time.Second,
		}, name, hostCheckOptions{readTimeout: time.Second, writeTimeout: time.Second}, largePayload)
		if !errors.Is(err, inetutil.ErrTlsWriteBrokenPipe) || Tcp1620Outcome(err) != Unsupported {
			t.Fatalf("early HTTP/2 rejection returned %v (outcome=%v), want ErrTlsWriteBrokenPipe/Unsupported", err, Tcp1620Outcome(err))
		}
	})
}
