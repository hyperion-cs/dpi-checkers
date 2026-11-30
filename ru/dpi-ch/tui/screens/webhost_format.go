package screens

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

const (
	certNameLimit = 32
	certHeadLen   = 10
)

type sanRank struct {
	noDot, dots, wild, len int
}

func webhostPrettyIpCell(ip string, kind inetutil.IpKind) string {
	if ip == "" {
		return "—"
	}
	if kind != "" {
		return "⚠️ " + ip
	}
	return ip
}

func webhostPrettyCertCell(tls *fullcheck.WebhostTlsDto) string {
	if tls == nil {
		return "—"
	}
	text := webhostPrettySanCn(tls.San, tls.Cn)
	if len(webhostCertWarnings(tls, time.Now())) > 0 {
		return "⚠️ " + text
	}
	return text
}

func formatWebhostCertStatus(tls *fullcheck.WebhostTlsDto, now time.Time) string {
	if tls == nil {
		return ""
	}
	if warnings := webhostCertWarnings(tls, now); len(warnings) > 0 {
		return "⚠️ " + strings.Join(warnings, primitives.DotChar)
	}
	if tls.Fingerprint != "" || tls.NotBefore != "" || tls.NotAfter != "" || tls.Issuer != "" || tls.HostnameUnchecked {
		if tls.HostnameUnchecked {
			return "✅ valid (no hostname check)"
		}
		return "✅ valid"
	}
	return ""
}

func webhostCertWarnings(tls *fullcheck.WebhostTlsDto, now time.Time) []string {
	if tls == nil {
		return nil
	}
	var warnings []string
	if tls.SelfSigned {
		warnings = append(warnings, "self-signed")
	} else if tls.Untrusted {
		warnings = append(warnings, "untrusted")
	}
	if tls.HostnameMismatch {
		warnings = append(warnings, "hostname mismatch")
	}
	if to, ok := parseRfc3339(tls.NotAfter); ok && now.After(to) {
		warnings = append(warnings, "expired")
	}
	if from, ok := parseRfc3339(tls.NotBefore); ok && now.Before(from) {
		warnings = append(warnings, "not yet valid")
	}
	return warnings
}

func webhostBurstText(txKbps, rxKbps *float64) string {
	if txKbps != nil && rxKbps != nil {
		return fmt.Sprintf("↑%.1f ↓%.1f", *txKbps, *rxKbps)
	}
	return "⚠️ skip"
}

func webhostPrettyTiming(tcpMs, tlsMs, httpMs *int64) string {
	var total int64
	var any bool
	for _, v := range []*int64{tcpMs, tlsMs, httpMs} {
		if v != nil {
			total += *v
			any = true
		}
	}
	if !any {
		return "—"
	}
	return fmt.Sprintf("%d ms", total)
}

func shortFingerprint(raw string) string {
	const shortLen = 7
	s := primitives.TerminalText(raw)
	if runes := []rune(s); len(runes) > shortLen {
		return string(runes[:shortLen])
	}
	return s
}

func formatTlsValidity(rawBefore, rawAfter string) (string, string) {
	rawBefore, rawAfter = strings.TrimSpace(rawBefore), strings.TrimSpace(rawAfter)
	if rawBefore == "" && rawAfter == "" {
		return "", ""
	}
	from, okFrom := parseRfc3339(rawBefore)
	to, okTo := parseRfc3339(rawAfter)
	switch {
	case okFrom && okTo:
		return "Period:   ", from.UTC().Format("2006-01-02") + " .. " + to.UTC().Format("2006-01-02")
	case okTo:
		return "Expires:  ", to.UTC().Format("2006-01-02")
	case okFrom:
		return "Period:   ", "from " + from.UTC().Format("2006-01-02")
	case rawAfter != "":
		return "Expires:  ", primitives.TerminalText(rawAfter)
	default:
		return "Period:   ", primitives.TerminalText(rawBefore)
	}
}

func parseRfc3339(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, err == nil
}

func webhostPrettyAlive(err error) string {
	switch webhost.AliveOutcome(err) {
	case webhost.Clear:
		return "🟢 yes"
	case webhost.CustomHttp:
		return "🟢 custom http"
	case webhost.Detected:
		switch {
		case errors.Is(err, webhost.ErrDnsNotFound):
			return "🔴 dns: NXDOMAIN"
		case errors.Is(err, webhost.ErrDnsLocalAddr):
			return "🔴 dns: local IP"
		case errors.Is(err, webhost.ErrDnsNoAddr):
			return "🔴 dns: no IPv4 address"
		default:
			return fmt.Sprintf("🔴 %s", err)
		}
	default:
		if errors.Is(err, context.Canceled) {
			return "⚠️ canceled"
		}
		if errors.Is(err, fullcheck.ErrUnknownReason) {
			return unknownResultText
		}
		if dnsErr, ok := errors.AsType[*net.DNSError](err); ok {
			return fmt.Sprintf("⚠️ dns: %s", cmp.Or(dnsErr.Err, err.Error()))
		}
		return fmt.Sprintf("⚠️ %s", err)
	}
}

func webhostPrettyRestriction(outcome webhost.Outcome, err error) string {
	switch outcome {
	case webhost.Clear:
		return "✅ no"
	case webhost.Detected:
		return "❗️detected"
	case webhost.Skipped:
		return "⚠️ skip"
	case webhost.Unsupported:
		return "⚠️ not supported by host"
	default:
		if errors.Is(err, context.Canceled) {
			return "⚠️ canceled"
		}
		return resultErrorText(err, fmt.Sprintf("⚠️ %s", err))
	}
}

func webhostPrettySanCn(san []string, cn string) string {
	var best string
	count := 0
	for _, name := range san {
		if name == "" {
			continue
		}
		if count == 0 || compareCertName(name, best) < 0 {
			best = name
		}
		count++
	}
	if count > 0 {
		out := truncateCertName(best, certNameLimit, certHeadLen)
		if count > 1 {
			out += fmt.Sprintf(" [+%d]", count-1)
		}
		return out
	}
	if cn != "" {
		return truncateCertName(cn, certNameLimit, certHeadLen)
	}
	return "—"
}

func truncateCertName(name string, limit, headLen int) string {
	runes := []rune(name)
	if len(runes) <= limit {
		return name
	}
	if !strings.ContainsRune(name, ' ') && strings.ContainsRune(name, '.') {
		tail := limit - 3 - headLen
		return string(runes[:headLen]) + "..." + string(runes[len(runes)-tail:])
	}
	return strings.TrimRightFunc(string(runes[:limit-3]), unicode.IsSpace) + "..."
}

func compareCertName(a, b string) int {
	ra, rb := parseSanRank(a), parseSanRank(b)
	return cmp.Or(
		cmp.Compare(ra.noDot, rb.noDot),
		cmp.Compare(ra.dots, rb.dots),
		cmp.Compare(ra.wild, rb.wild),
		cmp.Compare(ra.len, rb.len),
		cmp.Compare(strings.ToLower(a), strings.ToLower(b)),
		cmp.Compare(a, b),
	)
}

func parseSanRank(name string) sanRank {
	wild := 0
	host, ok := strings.CutPrefix(name, "*.")
	if ok {
		wild = 1
	}
	dots := strings.Count(host, ".")
	noDot := 0
	if dots == 0 {
		noDot = 1
	}
	return sanRank{noDot, dots, wild, utf8.RuneCountInString(host)}
}
