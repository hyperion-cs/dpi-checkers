package inetutil

import (
	"cmp"
	"context"
	stdtls "crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	tls "github.com/refraction-networking/utls"
)

const (
	tlsAlertBadRecordMac          tls.AlertError = 20
	tlsAlertHandshakeFailure      tls.AlertError = 40
	tlsAlertInternalError         tls.AlertError = 80
	tlsAlertUnrecognizedName      tls.AlertError = 112
	tlsAlertNoApplicationProtocol tls.AlertError = 120
)

var (
	ErrTcpConnReset          = &netErr{"tcp: connection reset"}
	ErrTcpConnClosed         = &netErr{"tcp: closed"}
	ErrTcpConnTimeout        = &netErr{"tcp: connection timeout"}
	ErrTcpWriteTimeout       = &netErr{"tcp: write timeout"}
	ErrTcpReadTimeout        = &netErr{"tcp: read timeout"}
	ErrTlsCertificateInvalid = &netErr{"tls: certificate invalid"}
	ErrTlsHandshakeTimeout   = &netErr{"tls: handshake timeout"}
	ErrTlsHandshakeFail      = &netErr{"tls: handshake failure"}
	ErrTlsInternal           = &netErr{"tls: internal error"}
	ErrTlsUnrecognizedName   = &netErr{"tls: unrecognized name"}
	ErrTlsNoAlpn             = &netErr{"tls: no alpn"}
	ErrTlsNotTls             = &netErr{"tls: not tls"}
	ErrTlsBadRecordMac       = &netErr{"tls: bad record MAC"}
	ErrTlsInvalidKeyShare    = &netErr{"tls: invalid key share"}
	ErrTlsWriteBrokenPipe    = &netErr{"tls: broken write pipe"}
	ErrHttpMalformedResponse = &netErr{"http: malformed response"}
	ErrInternal              = &netErr{"net: internal error"}
	ErrUnknownFingerprint    = errors.New("inetutil: unknown TLS fingerprint")

	fingerprints = map[string]*tls.ClientHelloID{
		"chrome":  &tls.HelloChrome_133,
		"firefox": &tls.HelloFirefox_120,
		"safari":  &tls.HelloSafari_16_0,
		"ios":     &tls.HelloIOS_14,
		"android": &tls.HelloAndroid_11_OkHttp,
		"edge":    &tls.HelloEdge_85,
		"360":     &tls.Hello360_7_5,
		"qq":      &tls.HelloQQ_11_1,
	}
	knownTlsAlerts = map[tls.AlertError]error{
		tlsAlertHandshakeFailure:      ErrTlsHandshakeFail,
		tlsAlertInternalError:         ErrTlsInternal,
		tlsAlertUnrecognizedName:      ErrTlsUnrecognizedName,
		tlsAlertNoApplicationProtocol: ErrTlsNoAlpn,
		tlsAlertBadRecordMac:          ErrTlsBadRecordMac,
	}
	knownErrSubstrings = []struct {
		substr string
		err    error
	}{
		{"handshake failure", ErrTlsHandshakeFail},
		{"tls: internal error", ErrTlsInternal},
		{"unrecognized name", ErrTlsUnrecognizedName},
		{"no application protocol", ErrTlsNoAlpn},
		{"first record does not look like a TLS handshake", ErrTlsNotTls},
		{"bad record MAC", ErrTlsBadRecordMac},
		{"invalid server key share", ErrTlsInvalidKeyShare},
		{"malformed HTTP", ErrHttpMalformedResponse},
		{"malformed response from server:", ErrHttpMalformedResponse},
		{"connection error: PROTOCOL_ERROR", ErrHttpMalformedResponse},
		{"stream error:", ErrHttpMalformedResponse},
		{"received DATA on a HEAD request", ErrHttpMalformedResponse},
		{"http2: frame too large", ErrHttpMalformedResponse},
		{"connection reset", ErrTcpConnReset},
		{"failed to read from server: EOF", ErrTcpConnClosed},
		{"write: broken pipe", ErrTlsWriteBrokenPipe},
	}

	keyLogMu    sync.Mutex
	keyLogFiles = make(map[string]*syncKeyLogFile)
)

type TlsTiming struct {
	Tcp time.Duration
	Tls time.Duration
}

type TlsConnOpt struct {
	Ip                  netip.Addr
	Port                int
	Sni                 string
	TcpConnTimeout      time.Duration
	TcpWriteBuf         int
	TcpReadBuf          int
	TlsHandshakeTimeout time.Duration
	VerifyCertificate   bool
	Fingerprint         string
}

type (
	netErr       struct{ msg string }
	handshakeOpt struct {
		fingerprint       *tls.ClientHelloID
		sni               string
		verifyCertificate bool
		timeout           time.Duration
		keyLog            io.Writer
		rootCAs           *x509.CertPool
	}
	// utlsNetConn exposes an already-handshaked uTLS socket to net/http without
	// implementing HandshakeContext, preventing net/http from retrying a handshake.
	utlsNetConn struct {
		net.Conn
		uconn *tls.UConn
	}
	syncKeyLogFile struct {
		mu   sync.Mutex
		file *os.File
	}
)

func IsKnownErr(err error) bool {
	_, ok := errors.AsType[*netErr](err)
	return ok
}

func GetHandshakedUTlsConn(ctx context.Context, opt TlsConnOpt) (*tls.UConn, error) {
	conn, _, err := GetHandshakedUTlsConnTimed(ctx, opt)
	return conn, err
}

func GetHandshakedUTlsConnTimed(ctx context.Context, opt TlsConnOpt) (*tls.UConn, TlsTiming, error) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, TlsTiming{}, ctx.Err()
	}

	cfg := config.Get().InetUtil
	fingerprint, err := lookupFingerprint(cmp.Or(opt.Fingerprint, cfg.Fingerprint))
	if err != nil {
		return nil, TlsTiming{}, err
	}
	tcpDialer, err := newDialer(cfg.Iface, "tcp")
	if err != nil {
		return nil, TlsTiming{}, err
	}
	tcpDialer.Timeout = opt.TcpConnTimeout
	writer, err := keyLogWriter(cfg.KeyLogPath)
	if err != nil {
		return nil, TlsTiming{}, err
	}

	addr := net.JoinHostPort(opt.Ip.String(), strconv.Itoa(opt.Port))
	tcpStart := time.Now()
	tcpConn, err := dialFrom(ctx, tcpDialer, "tcp", addr)
	if err != nil {
		if errors.Is(err, ErrLocalInterface) {
			return nil, TlsTiming{}, err
		}
		return nil, TlsTiming{}, classifyTlsErr(ctx, err, ErrTcpConnTimeout, false, "getHandshakedUTlsConn/Dial")
	}
	timing := TlsTiming{Tcp: time.Since(tcpStart)}

	if rawTcpConn, ok := tcpConn.(*net.TCPConn); ok {
		if opt.TcpWriteBuf != 0 {
			_ = rawTcpConn.SetWriteBuffer(opt.TcpWriteBuf)
		}
		if opt.TcpReadBuf != 0 {
			_ = rawTcpConn.SetReadBuffer(opt.TcpReadBuf)
		}
	}

	tlsStart := time.Now()
	tlsConn, err := handshakeUTls(ctx, tcpConn, handshakeOpt{
		fingerprint:       fingerprint,
		sni:               opt.Sni,
		verifyCertificate: opt.VerifyCertificate,
		timeout:           opt.TlsHandshakeTimeout,
		keyLog:            writer,
	})
	if err != nil {
		return nil, timing, classifyTlsErr(ctx, err, ErrTlsHandshakeTimeout, false, "getHandshakedUTlsConn/Handshake")
	}
	timing.Tls = time.Since(tlsStart)
	return tlsConn, timing, nil
}

// CloseKeyLogs releases the TLS key logs that were opened by this process.
func CloseKeyLogs() error {
	resetHttpTransports()
	keyLogMu.Lock()
	defer keyLogMu.Unlock()
	var err error
	for _, writer := range keyLogFiles {
		writer.mu.Lock()
		err = errors.Join(err, writer.file.Close())
		writer.mu.Unlock()
	}
	clear(keyLogFiles)
	return err
}

func (e *netErr) Error() string { return e.msg }

func (c utlsNetConn) ConnectionState() stdtls.ConnectionState {
	cs := c.uconn.ConnectionState()
	return stdtls.ConnectionState{
		Version:                     cs.Version,
		HandshakeComplete:           cs.HandshakeComplete,
		DidResume:                   cs.DidResume,
		CipherSuite:                 cs.CipherSuite,
		NegotiatedProtocol:          cs.NegotiatedProtocol,
		NegotiatedProtocolIsMutual:  cs.NegotiatedProtocolIsMutual,
		ServerName:                  cs.ServerName,
		PeerCertificates:            cs.PeerCertificates,
		VerifiedChains:              cs.VerifiedChains,
		SignedCertificateTimestamps: cs.SignedCertificateTimestamps,
		OCSPResponse:                cs.OCSPResponse,
		TLSUnique:                   cs.TLSUnique,
	}
}

func (w *syncKeyLogFile) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Write(p)
}

func lookupFingerprint(name string) (*tls.ClientHelloID, error) {
	fingerprint := fingerprints[name]
	if fingerprint == nil {
		return nil, fmt.Errorf("%w %q", ErrUnknownFingerprint, name)
	}
	return fingerprint, nil
}

func handshakeUTls(ctx context.Context, tcpConn net.Conn, opt handshakeOpt) (*tls.UConn, error) {
	tlsConf := &tls.Config{
		InsecureSkipVerify: !opt.verifyCertificate,
		KeyLogWriter:       opt.keyLog,
		ServerName:         opt.sni,
		RootCAs:            opt.rootCAs,
	}
	tlsConn := tls.UClient(tcpConn, tlsConf, *opt.fingerprint)
	if opt.timeout != 0 {
		tlsConn.SetDeadline(time.Now().Add(opt.timeout))
		defer tlsConn.SetDeadline(time.Time{})
	}
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		tlsConn.Close()
		return nil, err
	}
	return tlsConn, nil
}

func dialUTls(ctx context.Context, dialer net.Dialer, network, addr string, opt handshakeOpt) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	tcpConn, err := dialFrom(ctx, dialer, network, addr)
	if err != nil {
		return nil, err
	}
	opt.sni = host
	uconn, err := handshakeUTls(ctx, tcpConn, opt)
	if err != nil {
		return nil, err
	}
	return utlsNetConn{Conn: uconn, uconn: uconn}, nil
}

func keyLogWriter(path string) (io.Writer, error) {
	if path == "" {
		return nil, nil
	}
	keyLogMu.Lock()
	defer keyLogMu.Unlock()
	if writer := keyLogFiles[path]; writer != nil {
		return writer, nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open TLS key log: %w", err)
	}
	writer := &syncKeyLogFile{file: file}
	keyLogFiles[path] = writer
	return writer, nil
}

func classifyTlsErr(ctx context.Context, err, timeoutErr error, checkCtxDeadline bool, op string) error {
	if cause := context.Cause(ctx); errors.Is(cause, ErrTcpWriteTimeout) || errors.Is(cause, ErrTcpReadTimeout) {
		return cause
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	if isTimeoutErr(err) || (checkCtxDeadline && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return timeoutErr
	}
	if known := knownErr(err); known != nil {
		return known
	}
	log.Println(op, err)
	return ErrInternal
}

func isTimeoutErr(err error) bool {
	ne, ok := errors.AsType[net.Error](err)
	return ok && ne.Timeout()
}

// knownErr maps non-timeout transport and TLS errors to sentinel values.
func knownErr(err error) error {
	if errors.Is(err, syscall.ECONNRESET) {
		return ErrTcpConnReset
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return ErrTcpConnClosed
	}
	if errors.Is(err, syscall.EPIPE) {
		return ErrTlsWriteBrokenPipe
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return ErrTlsCertificateInvalid
	}
	if alert, ok := errors.AsType[tls.AlertError](err); ok {
		if mapped, ok := knownTlsAlerts[alert]; ok {
			return mapped
		}
	}

	// Fallback for uTLS and net/http errors that do not wrap typed sentinels.
	msg := err.Error()
	for _, item := range knownErrSubstrings {
		if strings.Contains(msg, item.substr) {
			return item.err
		}
	}
	return nil
}
