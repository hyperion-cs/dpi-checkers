package webhost

import (
	"cmp"
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"

	tls "github.com/refraction-networking/utls"
)

const (
	Clear Outcome = iota
	CustomHttp
	Detected
	Unsupported
	Skipped
	Failed
)

const (
	randomHostnameAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	randomHostnameLen      = 12
)

var (
	// Exact wire text kept for UI and v1 reports.
	ErrBlockedBySni = errors.New("tls: blocked by sni")
	ErrSkip         = errors.New("webhost: skip")
	ErrDnsNotFound  = errors.New("webhost: dns not found (NXDOMAIN)")
	ErrDnsLocalAddr = errors.New("webhost: dns local IP")
	ErrDnsNoAddr    = errors.New("webhost: dns no IPv4 address")

	// Well-known comparison SNIs used when the target handshake fails cleanly over TCP
	// to distinguish SNI-based blocking from general IP/port unreachability.
	sniFallbackProbes = []string{"cf.com", "google.com"}
)

type Outcome uint8

// ResolveDetail records the factual DNS outcome for one host() lookup
// when a target could not be resolved to any IPv4 address.
type ResolveDetail struct {
	Host   string
	Detail string
}

type HttpInfo struct {
	Proto    string `json:",omitempty" yaml:",omitempty"`
	Status   int    `json:",omitempty" yaml:",omitempty"`
	Server   string `json:",omitempty" yaml:",omitempty"`
	Location string `json:",omitempty" yaml:",omitempty"`
	AltSvc   string `json:",omitempty" yaml:",omitempty"`
}

type SingleResult struct {
	IpInfo         inetlookup.IpInfo
	Port           int
	Sni            string
	Tls            *Tls
	Http           *HttpInfo
	TcpTime        time.Duration
	TlsTime        time.Duration
	HttpTime       time.Duration
	Alive          error
	SniBlockCause  error
	Tcp1620        error
	Siberian       error
	ResolveDetails []ResolveDetail

	// Set only if Tcp1620 == nil
	Throughput Throughput
}

type (
	checkInput struct {
		group          string
		ip             netip.Addr
		port           int
		sni            string
		host           string
		tcp1620Skip    bool
		siberianSkip   bool
		randomHostname bool
		resolveErr     error
		resolveDetails []ResolveDetail
	}
	hostCheckOptions struct {
		connection          inetutil.TlsConnOpt
		readTimeout         time.Duration
		writeTimeout        time.Duration
		headers             map[string]string
		tcp1620Bytes        int
		siberianFingerprint string
		rootCAs             *x509.CertPool
	}
)

func AliveOutcome(err error) Outcome {
	switch {
	case errors.Is(err, inetutil.ErrHttpMalformedResponse):
		return CustomHttp
	case errors.Is(err, ErrBlockedBySni), errors.Is(err, ErrDnsNotFound),
		errors.Is(err, ErrDnsLocalAddr), errors.Is(err, ErrDnsNoAddr):
		return Detected
	case inetutil.IsKnownErr(err) &&
		!errors.Is(err, inetutil.ErrInternal) &&
		!errors.Is(err, inetutil.ErrTlsInvalidKeyShare) &&
		!errors.Is(err, inetutil.ErrTlsBadRecordMac):
		return Detected
	default:
		return ordinaryOutcome(err)
	}
}

func Tcp1620Outcome(err error) Outcome {
	switch {
	case errors.Is(err, inetutil.ErrTcpReadTimeout), errors.Is(err, inetutil.ErrTcpWriteTimeout):
		return Detected
	case errors.Is(err, inetutil.ErrTlsWriteBrokenPipe):
		return Unsupported
	default:
		return ordinaryOutcome(err)
	}
}

func SiberianOutcome(err error) Outcome {
	if errors.Is(err, inetutil.ErrTlsHandshakeTimeout) || errors.Is(err, inetutil.ErrTlsHandshakeFail) {
		return Detected
	}
	return ordinaryOutcome(err)
}

func checkHost(ctx context.Context, in checkInput, settings hostCheckOptions) SingleResult {
	if in.randomHostname {
		in.host = randomHostname()
		in.sni = in.host
	}

	res := SingleResult{
		IpInfo:   inetlookup.IpInfo{Ip: in.ip},
		Port:     in.port,
		Sni:      in.sni,
		Tcp1620:  ErrSkip,
		Siberian: ErrSkip,
	}

	tlsConnOpt := settings.connection
	tlsConnOpt.Ip, tlsConnOpt.Port, tlsConnOpt.Sni = in.ip, in.port, in.sni

	tlsConn, timing, err, sniBlockCause := checkHandshakes(ctx, tlsConnOpt, in.randomHostname)
	res.TcpTime, res.TlsTime = timing.Tcp, timing.Tls
	if err != nil {
		res.Alive = err
		res.SniBlockCause = sniBlockCause
		return res
	}
	defer tlsConn.Close()

	res.Tls = buildTlsInfo(in.ip, tlsConn.ConnectionState(), in.sni, in.randomHostname, settings.rootCAs)
	if ctx.Err() != nil {
		res.Alive = ctx.Err()
		return res
	}

	// The order of the checks is important.
	reqHost := requestURLHost(in.host, in.ip)
	res.Http, res.HttpTime, res.Alive = checkAlive(ctx, reqHost, tlsConn, settings)
	if res.Alive != nil && !errors.Is(res.Alive, inetutil.ErrHttpMalformedResponse) {
		return res
	}
	if !in.tcp1620Skip {
		res.Throughput, res.Tcp1620 = checkTcp1620(ctx, tlsConnOpt, reqHost, settings, settings.tcp1620Bytes)
	}
	if !in.siberianSkip {
		res.Siberian = checkSiberian(ctx, tlsConnOpt, settings.siberianFingerprint)
	}
	return res
}

func checkHandshakes(ctx context.Context, tlsConnOpt inetutil.TlsConnOpt, randomHostname bool) (conn *tls.UConn, timing inetutil.TlsTiming, err, sniBlockCause error) {
	conn, timing, origErr := inetutil.GetHandshakedUTlsConnTimed(ctx, tlsConnOpt)
	if origErr == nil {
		return conn, timing, nil, nil
	}
	if !inetutil.IsKnownErr(origErr) || errors.Is(origErr, inetutil.ErrTcpConnTimeout) ||
		randomHostname || tlsConnOpt.Sni == "" || ctx.Err() != nil {
		return nil, timing, origErr, nil
	}
	for _, s := range sniFallbackProbes {
		if ctx.Err() != nil {
			return nil, timing, ctx.Err(), nil
		}
		probeOpt := tlsConnOpt
		probeOpt.Sni = s
		probeConn, probeErr := inetutil.GetHandshakedUTlsConn(ctx, probeOpt)
		if probeErr == nil {
			probeConn.Close()
			return nil, timing, ErrBlockedBySni, origErr
		}
	}
	return nil, timing, cmp.Or(ctx.Err(), origErr), nil
}

func checkAlive(ctx context.Context, host string, tlsConn *tls.UConn, settings hostCheckOptions) (*HttpInfo, time.Duration, error) {
	if host == "" {
		host = tlsConn.RemoteAddr().String()
	}
	req, err := http.NewRequest(http.MethodHead, "https://"+host, http.NoBody)
	if err != nil {
		return nil, 0, err
	}
	req.Close = true
	inetutil.SetHeaders(req.Header, settings.headers)

	reqCtx := ctx
	if timeout := cmp.Or(settings.readTimeout, settings.writeTimeout); timeout > 0 {
		var cancel context.CancelFunc
		reqCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	start := time.Now()
	resp, err := inetutil.TlsDoHttpRequest(reqCtx, tlsConn, req)
	dur := time.Since(start)
	if err != nil {
		return nil, 0, err
	}
	info := &HttpInfo{
		Proto:  resp.Proto,
		Status: resp.StatusCode,
		Server: truncateRunes(strings.TrimSpace(resp.Header.Get("Server")), 120),
		AltSvc: parseAltSvc(resp.Header.Values("Alt-Svc")),
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		info.Location = truncateRunes(strings.TrimSpace(resp.Header.Get("Location")), 200)
	}
	resp.Body.Close()
	return info, dur, nil
}

func ordinaryOutcome(err error) Outcome {
	switch {
	case err == nil:
		return Clear
	case errors.Is(err, ErrSkip):
		return Skipped
	default:
		return Failed
	}
}

func parseAltSvc(values []string) string {
	const maxEntries = 4
	type altSvcEntry struct{ proto, normAuth, formatted string }

	var parsed []altSvcEntry
	seen := make(map[string]struct{})
	hasH3 := make(map[string]bool)

	for _, rawHeader := range values {
		for entry := range strings.SplitSeq(rawHeader, ",") {
			head, _, _ := strings.Cut(strings.TrimSpace(entry), ";")
			proto, authority, ok := strings.Cut(strings.TrimSpace(head), "=")
			proto = strings.ToLower(strings.TrimSpace(proto))
			if !ok || proto == "" || strings.ContainsFunc(proto, func(r rune) bool {
				return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.'
			}) {
				continue
			}
			authority = strings.Trim(strings.TrimSpace(authority), `"`)
			normAuth, formatted := authority, proto
			switch {
			case authority == "", authority == ":443":
				normAuth = ""
			case strings.HasPrefix(authority, ":"):
				formatted += authority
			default:
				formatted += " " + truncateRunes(authority, 40)
			}
			if _, exists := seen[formatted]; exists {
				continue
			}
			seen[formatted] = struct{}{}
			if proto == "h3" {
				hasH3[normAuth] = true
			}
			parsed = append(parsed, altSvcEntry{proto, normAuth, formatted})
		}
	}

	out := make([]string, 0, min(len(parsed), maxEntries))
	for _, entry := range parsed {
		if len(out) == maxEntries {
			break
		}
		if !(strings.HasPrefix(entry.proto, "h3-") && hasH3[entry.normAuth]) {
			out = append(out, entry.formatted)
		}
	}
	return strings.Join(out, ", ")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

func requestURLHost(host string, ip netip.Addr) string {
	if host != "" {
		return host
	}
	if ip.Is6() {
		return "[" + ip.String() + "]"
	}
	return ip.String()
}

func randomHostname() string {
	return inetutil.RandomLabel(randomHostnameAlphabet, randomHostnameLen) + ".com"
}
