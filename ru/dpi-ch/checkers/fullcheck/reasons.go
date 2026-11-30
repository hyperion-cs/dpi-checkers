package fullcheck

import (
	"cmp"
	"context"
	"errors"
	"net"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/cidrwhitelist"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

var (
	ErrUnknownReason = errors.New("fullcheck: unknown reason")

	// Reason codes are part of the report format and survive Go symbol renames.
	reasons = [...]struct {
		reason  string
		err     error
		code    string
		msg     string
		dnsOnly bool
	}{
		{reason: "NONE", err: nil},
		{reason: "CANCELED", err: context.Canceled, code: "CANCELED", msg: "Canceled"},
		{reason: "INETLOOKUP_ERR_UNAVAILABLE", err: inetlookup.ErrUnavailable, code: "IP_METADATA_UNAVAILABLE", msg: inetlookup.ErrUnavailable.Error()},
		{reason: "CHECKERS_DNS_ERR_INCOMPLETE", err: dns.ErrProbesIncomplete, code: "INCOMPLETE"},
		{reason: "CHECKERS_CIDRWHITELIST_ERR_DETECTED", err: cidrwhitelist.ErrDetected, code: "DETECTED", msg: "You're UNDER one"},
		{reason: "CHECKERS_CIDRWHITELIST_ERR_NO_INET_ACCESS", err: cidrwhitelist.ErrNoInetAccess, code: "NO_INTERNET_ACCESS", msg: "It seems that there is no Internet access (even to resources from the whitelist)"},
		{reason: "CHECKERS_DNS_ERR_PROVIDER_HIJACKING", err: dns.ErrProviderHijacking, code: "PROVIDER_HIJACKING", msg: "Provider hijacking", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_RESOLVE_SPOOFING", err: dns.ErrResolveSpoofing, code: "RESPONSE_SPOOFING", msg: "Response spoofing", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_NXDOMAIN_SPOOFING", err: dns.ErrNxdomainSpoofing, code: "NXDOMAIN_SPOOFING", msg: "NXDOMAIN spoofing", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_DOH_BOOTSTRAP_SPOOFING", err: dns.ErrDohBootstrapSpoofing, code: "BOOTSTRAP_SPOOFING", msg: "Bootstrap spoofing", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_DOH_BOOTSTRAP_EMPTY", err: dns.ErrDohBootstrapEmpty, code: "EMPTY_BOOTSTRAP", msg: "Empty bootstrap", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_DOH_INSECURE", err: dns.ErrDohInsecure, code: "INVALID_HTTPS_CERT", msg: "Invalid https certificate", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_DOH_NON_2XX_RESP", err: dns.ErrDohNon2xxResp, code: "NON_2XX_RESP", msg: "Non-2xx response", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_PROVIDER_TIMEOUT", err: dns.ErrProviderTimeout, code: "PROVIDER_TIMEOUT", msg: "Provider timeout", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_LEAK_POSSIBLE", err: dns.ErrLeakPossible, code: "DETECTED", msg: "Possible DNS leak", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_LEAK_POSSIBLE_PARTIAL", err: dns.ErrLeakPossiblePartial, code: "DETECTED", msg: "Possible DNS leak (partial)", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_LEAK_ISP_RU", err: dns.ErrLeakIspRu, code: "DETECTED", msg: "ISP DNS (RU)", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_LEAK_ISP_RU_MIXED", err: dns.ErrLeakIspRuMixed, code: "DETECTED", msg: "ISP DNS (RU, mixed)", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_LEAK_MIXED", err: dns.ErrLeakMixed, code: "WARNING", msg: "Mixed DNS (RU / non-RU)", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_LEAK_RU", err: dns.ErrLeakRu, code: "WARNING", msg: "RU DNS", dnsOnly: true},
		{reason: "CHECKERS_DNS_ERR_LEAK_NON_RU", err: dns.ErrLeakNonRu, code: "OK", msg: "Non-RU DNS", dnsOnly: true},
		{reason: "CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI", err: webhost.ErrBlockedBySni, code: "DETECTED", msg: "TLS blocked by SNI"},
		{reason: "CHECKERS_WEBHOST_ERR_SKIP", err: webhost.ErrSkip},
		{reason: "CHECKERS_WEBHOST_ERR_DNS_NOT_FOUND", err: webhost.ErrDnsNotFound, code: "DETECTED", msg: "dns: NXDOMAIN"},
		{reason: "CHECKERS_WEBHOST_ERR_DNS_LOCAL_ADDR", err: webhost.ErrDnsLocalAddr, code: "DETECTED", msg: "dns: local IP"},
		{reason: "CHECKERS_WEBHOST_ERR_DNS_NO_ADDR", err: webhost.ErrDnsNoAddr, code: "DETECTED", msg: "dns: no IPv4 address"},
		{reason: "INETUTIL_ERR_TCP_CONN_RESET", err: inetutil.ErrTcpConnReset},
		{reason: "INETUTIL_ERR_TCP_CONN_CLOSED", err: inetutil.ErrTcpConnClosed},
		{reason: "INETUTIL_ERR_TCP_CONN_TIMEOUT", err: inetutil.ErrTcpConnTimeout},
		{reason: "INETUTIL_ERR_TCP_WRITE_TIMEOUT", err: inetutil.ErrTcpWriteTimeout},
		{reason: "INETUTIL_ERR_TCP_READ_TIMEOUT", err: inetutil.ErrTcpReadTimeout},
		{reason: "INETUTIL_ERR_TLS_CERTIFICATE_INVALID", err: inetutil.ErrTlsCertificateInvalid},
		{reason: "INETUTIL_ERR_TLS_HANDSHAKE_TIMEOUT", err: inetutil.ErrTlsHandshakeTimeout},
		{reason: "INETUTIL_ERR_TLS_HANDSHAKE_FAIL", err: inetutil.ErrTlsHandshakeFail},
		{reason: "INETUTIL_ERR_TLS_INTERNAL", err: inetutil.ErrTlsInternal},
		{reason: "INETUTIL_ERR_TLS_UNRECOGNIZED_NAME", err: inetutil.ErrTlsUnrecognizedName},
		{reason: "INETUTIL_ERR_TLS_NO_ALPN", err: inetutil.ErrTlsNoAlpn},
		{reason: "INETUTIL_ERR_TLS_NOT_TLS", err: inetutil.ErrTlsNotTls},
		{reason: "INETUTIL_ERR_TLS_BAD_RECORD_MAC", err: inetutil.ErrTlsBadRecordMac},
		{reason: "INETUTIL_ERR_TLS_INVALID_KEY_SHARE", err: inetutil.ErrTlsInvalidKeyShare},
		{reason: "INETUTIL_ERR_TLS_WRITE_BROKEN_PIPE", err: inetutil.ErrTlsWriteBrokenPipe},
		{reason: "INETUTIL_ERR_HTTP_MALFORMED_RESPONSE", err: inetutil.ErrHttpMalformedResponse, code: "OK_CUSTOM_HTTP", msg: "Ok, custom HTTP"},
		{reason: "INETUTIL_ERR_INTERNAL", err: inetutil.ErrInternal},
		{reason: "INETUTIL_ERR_LOCAL_INTERFACE", err: inetutil.ErrLocalInterface},
	}

	canceledStatus = statusDto(context.Canceled, "CANCELED", "Canceled")
)

type statusErr struct {
	sentinel error
	msg      string
}

func ErrorFromReason(reason string) error {
	for _, entry := range reasons {
		if entry.reason == reason {
			return entry.err
		}
	}
	return ErrUnknownReason
}

// ErrorFromStatus reconstructs the richest Go error available from a StatusDto
// without losing sentinel identity or report-level messages.
func ErrorFromStatus(s StatusDto) error {
	err := ErrorFromReason(s.Reason)
	if err == ErrUnknownReason {
		switch {
		case s.Code == "DNS_PROBLEM" || s.Code == "LOOKUP_ERR":
			return &net.DNSError{Err: cmp.Or(s.Msg, "DNS problem")}
		case s.Code == "INTERNAL_ERR":
			return errors.New(cmp.Or(s.Msg, "Internal error"))
		case (s.Code == "ERR" || s.Code == "INETUTIL_ERR") && s.Msg != "":
			return errors.New(s.Msg)
		default:
			return ErrUnknownReason
		}
	}
	if errors.Is(err, inetutil.ErrLocalInterface) && s.Msg != "" && s.Msg != err.Error() {
		return statusErr{sentinel: err, msg: s.Msg}
	}
	return err
}

func (e statusErr) Error() string { return e.msg }
func (e statusErr) Unwrap() error { return e.sentinel }

func reasonFor(err error) string {
	for _, entry := range reasons {
		if errors.Is(err, entry.err) {
			return entry.reason
		}
	}
	return "UNKNOWN"
}

func statusDto(err error, code, msg string) StatusDto {
	return StatusDto{Msg: msg, Code: code, Reason: reasonFor(err)}
}

func knownStatus(err error, dnsOnly bool) (StatusDto, bool) {
	for _, entry := range reasons {
		if entry.code != "" && entry.dnsOnly == dnsOnly && errors.Is(err, entry.err) {
			return StatusDto{Reason: entry.reason, Code: entry.code, Msg: cmp.Or(entry.msg, err.Error())}, true
		}
	}
	return StatusDto{}, false
}

func checkStatus(err error) StatusDto {
	if err == nil {
		return statusDto(nil, "OK", "Ok")
	}
	if s, ok := knownStatus(err, false); ok && (s.Code == "IP_METADATA_UNAVAILABLE" || s.Code == "INCOMPLETE" || s.Code == "CANCELED") {
		return s
	}
	return statusDto(err, "ERR", err.Error())
}
