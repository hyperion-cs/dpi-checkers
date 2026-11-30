package inetutil

import (
	"cmp"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	tls "github.com/refraction-networking/utls"
)

const maxHttpBodyBytes = 16_777_216

var (
	httpMu             sync.Mutex
	httpTransport      *http.Transport
	httpCloseTransport *http.Transport
	httpKey            transportKey

	singleConnTransport = &http.Transport{
		Protocols:          http12Protocols(),
		DisableCompression: true,
		DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, ok := ctx.Value(singleConnKey{}).(net.Conn)
			if !ok {
				return nil, errors.New("inetutil: single-use TLS connection unavailable")
			}
			return conn, nil
		},
	}
)

type HttpOpt struct {
	BrowserHeaders bool
	Close          bool
	Headers        map[string]string
}

type (
	transportKey struct {
		localAddr   string
		keyLog      string
		fingerprint string
	}
	singleConnKey struct{}
	cappedReader  struct {
		r         io.Reader
		remaining int64
		err       error
	}
	clientConnBody struct {
		io.ReadCloser
		cc   *http.ClientConn
		once sync.Once
	}
)

// HeadFirstResponse returns the response status from the original endpoint without following redirects.
func HeadFirstResponse(ctx context.Context, url string, opt HttpOpt) (int, error) {
	opt.Close = true
	req, transport, err := newHttpRequest(ctx, http.MethodHead, url, opt)
	if err != nil {
		return 0, err
	}
	// RoundTrip returns the first response even when its Location header is malformed.
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}

// Get reads the response body regardless of the HTTP status.
func Get(ctx context.Context, url string, opt HttpOpt) ([]byte, error) {
	req, transport, err := newHttpRequest(ctx, http.MethodGet, url, opt)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(NewCappedReader(resp.Body, maxHttpBodyBytes,
		fmt.Errorf("http: response body exceeds %d bytes", maxHttpBodyBytes)))
}

func GetAndUnmarshal(ctx context.Context, url string, v any, opt HttpOpt) error {
	body, err := Get(ctx, url, opt)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

func SetHeaders(out http.Header, headers map[string]string) {
	for k, v := range headers {
		out.Set(k, v)
	}
}

// OpenDownload returns a successful download body. The caller closes it.
// Reading more than maxBytes from the body fails.
func OpenDownload(ctx context.Context, url string, maxBytes int64) (io.ReadCloser, error) {
	req, transport, err := newHttpRequest(ctx, http.MethodGet, url, HttpOpt{})
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("download: %s", resp.Status)
	}
	tooLarge := fmt.Errorf("download: body exceeds %d bytes", maxBytes)
	if resp.ContentLength > maxBytes {
		resp.Body.Close()
		return nil, tooLarge
	}
	return struct {
		io.Reader
		io.Closer
	}{Reader: NewCappedReader(resp.Body, maxBytes, tooLarge), Closer: resp.Body}, nil
}

// NewCappedReader wraps r so reading more than limit bytes returns tooLargeErr.
func NewCappedReader(r io.Reader, limit int64, tooLargeErr error) io.Reader {
	return &cappedReader{r: r, remaining: limit, err: tooLargeErr}
}

// TlsDoHttpRequest sends an HTTP request over an already-handshaked uTLS connection,
// negotiating HTTP/2 or HTTP/1.1 according to the connection's ALPN protocol.
func TlsDoHttpRequest(ctx context.Context, tlsConn *tls.UConn, req *http.Request) (*http.Response, error) {
	return TlsDoHttpRequestOn(ctx, tlsConn, tlsConn, req)
}

// TlsDoHttpRequestOn behaves like TlsDoHttpRequest using conn for transport I/O
// while still reporting tlsConn's TLS state.
func TlsDoHttpRequestOn(ctx context.Context, tlsConn *tls.UConn, conn net.Conn, req *http.Request) (*http.Response, error) {
	addr := net.JoinHostPort(req.URL.Hostname(), cmp.Or(req.URL.Port(), "443"))
	dialCtx := context.WithValue(ctx, singleConnKey{}, utlsNetConn{Conn: conn, uconn: tlsConn})

	cc, err := singleConnTransport.NewClientConn(dialCtx, "https", addr)
	if err != nil {
		return nil, classifyTlsErr(ctx, err, ErrTcpReadTimeout, true, "TlsDoHttpRequest/NewClientConn")
	}
	resp, err := cc.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cc.Close()
		return nil, classifyTlsErr(ctx, err, ErrTcpReadTimeout, true, "TlsDoHttpRequest")
	}
	resp.Body = &clientConnBody{ReadCloser: resp.Body, cc: cc}
	return resp, nil
}

func TlsDiscardHttpBody(ctx context.Context, body io.ReadCloser) error {
	defer body.Close()
	if _, err := io.Copy(io.Discard, body); err != nil {
		return classifyTlsErr(ctx, err, ErrTcpReadTimeout, true, "TlsDiscardHttpBody")
	}
	return nil
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.remaining < 0 {
		return 0, c.err
	}
	// One extra byte tells a body of exactly limit bytes from a longer one.
	if int64(len(p)) > c.remaining+1 {
		p = p[:c.remaining+1]
	}
	n, err := c.r.Read(p)
	c.remaining -= int64(n)
	if c.remaining < 0 {
		return max(0, n-1), c.err
	}
	return n, err
}

func (b *clientConnBody) Close() error {
	var err error
	b.once.Do(func() {
		err = errors.Join(b.ReadCloser.Close(), b.cc.Close())
	})
	return err
}

func newHttpRequest(ctx context.Context, method, url string, opt HttpOpt) (*http.Request, *http.Transport, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, http.NoBody)
	if err != nil {
		return nil, nil, err
	}
	req.Close = opt.Close
	cfg := config.Get().InetUtil
	if opt.BrowserHeaders {
		SetHeaders(req.Header, cfg.BrowserHeaders)
	}
	SetHeaders(req.Header, opt.Headers)
	transport, err := transportFor(cfg.Iface, cfg.KeyLogPath, cfg.Fingerprint, opt.Close)
	if err != nil {
		return nil, nil, err
	}
	return req, transport, nil
}

func transportFor(iface, keyLogPath, fingerprint string, disableKeepAlives bool) (*http.Transport, error) {
	dialer, err := newDialer(iface, "tcp")
	if err != nil {
		return nil, err
	}
	localIp := ""
	if dialer.LocalAddr != nil {
		localIp = dialer.LocalAddr.String()
	}
	key := transportKey{localAddr: localIp, keyLog: keyLogPath, fingerprint: fingerprint}
	httpMu.Lock()
	defer httpMu.Unlock()
	if httpTransport == nil || key != httpKey {
		writer, err := keyLogWriter(keyLogPath)
		if err != nil {
			return nil, err
		}
		if httpTransport != nil {
			httpTransport.CloseIdleConnections()
		}
		base := newHttpTransport(dialer, fingerprint, writer, nil)
		closed := base.Clone()
		closed.DisableKeepAlives = true
		httpTransport, httpCloseTransport = base, closed
		httpKey = key
	}
	if disableKeepAlives {
		return httpCloseTransport, nil
	}
	return httpTransport, nil
}

func resetHttpTransports() {
	httpMu.Lock()
	defer httpMu.Unlock()
	if httpTransport != nil {
		httpTransport.CloseIdleConnections()
	}
	httpTransport, httpCloseTransport, httpKey = nil, nil, transportKey{}
}

func newHttpTransport(dialer net.Dialer, fingerprint string, writer io.Writer, rootCAs *x509.CertPool) *http.Transport {
	fp, _ := lookupFingerprint(fingerprint)
	return &http.Transport{
		Protocols:       http12Protocols(),
		MaxIdleConns:    100,
		IdleConnTimeout: 90 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialFrom(ctx, dialer, network, addr)
		},
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if fp == nil {
				return nil, fmt.Errorf("inetutil: unknown TLS fingerprint %q", fingerprint)
			}
			return dialUTls(ctx, dialer, network, addr, handshakeOpt{
				fingerprint:       fp,
				verifyCertificate: true,
				keyLog:            writer,
				rootCAs:           rootCAs,
			})
		},
	}
}

func http12Protocols() *http.Protocols {
	var p http.Protocols
	p.SetHTTP1(true)
	p.SetHTTP2(true)
	return &p
}
