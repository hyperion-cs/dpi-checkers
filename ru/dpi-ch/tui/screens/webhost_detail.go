package screens

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

var webhostAliveExplanations = [...]struct {
	err  error
	expl string
}{
	{webhost.ErrBlockedBySni, "The TLS probes indicated that the connection was blocked when using the server name."},
	{webhost.ErrDnsNotFound, "The system DNS resolver reported that this host does not exist (NXDOMAIN). If you know this domain exists, DNS responses may be spoofed; run the DNS check to verify."},
	{webhost.ErrDnsLocalAddr, "The system DNS resolver returned a local/non-public address for this host. Public internet hosts are expected to resolve to a public IP; this often indicates DNS spoofing (or a local sinkhole/proxy). Run the DNS check to verify."},
	{webhost.ErrDnsNoAddr, "The system DNS resolver did not return any IPv4 addresses for this host. For public IPv4 services this can indicate DNS filtering (NODATA) by a censor, or an IPv6-only host."},
}

// OpenDetail builds a detail modal closure for the currently selected host row.
func (model *webhostModel) OpenDetail() primitives.DetailFunc {
	idx := model.table.Cursor()
	if idx < 0 || idx >= len(model.items) {
		return nil
	}
	item := model.items[idx]
	return func() (primitives.DetailContent, bool) {
		target := formatHostTarget(item.IP, item.Port)
		group := primitives.TerminalText(item.Group)
		title := cmp.Or(group, target, "Webhost")
		if group != "" && target != "" {
			title = group + primitives.DotChar + target
		}
		return primitives.DetailContent{Title: title, Body: formatWebhostDetail(item)}, true
	}
}

// StepDetail moves the table cursor by delta rows and returns the updated detail source.
func (model *webhostModel) StepDetail(delta int) primitives.DetailFunc {
	return stepTableDetail(&model.table, delta, model.OpenDetail)
}

func formatWebhostDetail(item fullcheck.WebhostItemDto) string {
	return strings.Join(nonEmpty(
		formatWebhostNetSection(item),
		formatWebhostChecksSection(item),
		formatWebhostTlsSection(item.Tls),
	), "\n\n")
}

func formatWebhostNetSection(item fullcheck.WebhostItemDto) string {
	var netLines []string
	target := formatHostTarget(item.IP, item.Port)
	prefix := primitives.TerminalText(item.Prefix)
	if target != "" {
		ipLine := primitives.TerminalText(formatResultIp(target, item.IpKind))
		if item.IpKind != "" {
			ipLine = "⚠️ " + ipLine
		}
		if prefix != "" {
			ipLine += " (" + prefix + ")"
		}
		appendKV(&netLines, "IP", ipLine)
		if item.IpKind != "" {
			netLines = append(netLines, "  "+primitives.SubtleStyle.Render("Non-public (local) address; public internet hosts are expected to resolve to a public IP."))
		}
	} else {
		if item.Port > 0 {
			appendKV(&netLines, "Port", strconv.Itoa(item.Port))
		}
		appendKV(&netLines, "Prefix", prefix)
	}
	appendKV(&netLines, "SNI", primitives.TerminalText(item.Sni))
	if netMeta := nonEmpty(
		primitives.TerminalText(item.Org),
		primitives.TerminalText(item.AS),
		formatLocationFlag(item.Location),
	); len(netMeta) > 0 {
		appendKV(&netLines, "Network", strings.Join(netMeta, primitives.DotChar))
	}
	return strings.Join(netLines, "\n")
}

func formatWebhostChecksSection(item fullcheck.WebhostItemDto) string {
	var checkLines []string
	alive := fullcheck.ErrorFromStatus(item.Alive)
	aliveValue := primitives.TerminalText(webhostPrettyAlive(alive))
	if httpSummary := formatHttpSummary(item.Http); httpSummary != "" {
		aliveValue += primitives.DotChar + httpSummary
	}
	appendKV(&checkLines, "Alive", aliveValue)
	if item.Http != nil && item.Http.Location != "" {
		checkLines = append(checkLines, "  "+primitives.SubtleStyle.Render("Location: "+primitives.TerminalText(item.Http.Location)))
	}
	if expl := webhostAliveExplanation(alive); expl != "" {
		checkLines = append(checkLines, "  "+primitives.SubtleStyle.Render(expl))
	}
	for _, d := range item.Alive.Details {
		ep := primitives.TerminalText(d.Endpoint)
		if errors.Is(alive, webhost.ErrBlockedBySni) && ep == "" {
			ep = primitives.TerminalText(item.Sni)
		}
		if vals := nonEmpty(ep, primitives.TerminalText(d.Detail)); len(vals) > 0 {
			checkLines = append(checkLines, "  - "+strings.Join(vals, " => "))
		}
	}
	appendKV(&checkLines, "Timing", formatWebhostTiming(item.TcpMs, item.TlsMs, item.HttpMs))

	tcp1620 := fullcheck.ErrorFromStatus(item.Tcp1620)
	siberian := fullcheck.ErrorFromStatus(item.Siberian)
	checkLines = appendRestrictionLines(checkLines, "Tcp16-20", "tcp1620", tcp1620, webhost.Tcp1620Outcome(tcp1620))
	checkLines = appendRestrictionLines(checkLines, "Siberian", "siberian", siberian, webhost.SiberianOutcome(siberian))

	burst := webhostBurstText(item.BurstTxKbps, item.BurstRxKbps)
	if item.BurstTxKbps != nil && item.BurstRxKbps != nil {
		burst += " kb/s"
	}
	appendKV(&checkLines, "Burst", burst)
	return strings.Join(checkLines, "\n")
}

func formatWebhostTlsSection(tls *fullcheck.WebhostTlsDto) string {
	if tls == nil {
		return ""
	}
	tlsV := strings.TrimSpace(primitives.TerminalText(tls.V))
	if tlsV == "—" {
		tlsV = ""
	}
	var tlsLines []string
	if summary := nonEmpty(tlsV, primitives.TerminalText(tls.Alpn), primitives.TerminalText(tls.Cipher)); len(summary) > 0 {
		appendKV(&tlsLines, "TLS", strings.Join(summary, primitives.DotChar))
	}
	appendKV(&tlsLines, "Cert", formatWebhostCertStatus(tls, time.Now()))
	appendKV(&tlsLines, "Issuer", primitives.TerminalText(tls.Issuer))
	if label, value := formatTlsValidity(tls.NotBefore, tls.NotAfter); value != "" {
		tlsLines = append(tlsLines, label+value)
	}
	appendKV(&tlsLines, "SHA-256", shortFingerprint(tls.Fingerprint))
	if tls.Cn != "" || len(tls.San) > 0 {
		appendKV(&tlsLines, "CN", cmp.Or(primitives.TerminalText(tls.Cn), "—"))
	}
	if n := len(tls.Chain); n > 1 {
		tlsLines = append(tlsLines, fmt.Sprintf("Chain (%d pcs.):", n))
		for i, cert := range tls.Chain {
			tlsLines = append(tlsLines, fmt.Sprintf("  - #%d %s", n-i, cmp.Or(primitives.TerminalText(cert), "—")))
		}
	}
	if len(tls.San) > 0 {
		tlsLines = append(tlsLines, fmt.Sprintf("SAN (%d pcs.):", len(tls.San)))
		for _, name := range tls.San {
			tlsLines = append(tlsLines, "  - "+primitives.TerminalText(name))
		}
	}
	return strings.Join(tlsLines, "\n")
}

func formatHostTarget(rawIP string, port int) string {
	ip := primitives.TerminalText(rawIP)
	if ip != "" && port > 0 {
		return net.JoinHostPort(ip, strconv.Itoa(port))
	}
	return ip
}

func nonEmpty(parts ...string) []string {
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func appendRestrictionLines(lines []string, label, kind string, err error, outcome webhost.Outcome) []string {
	val := primitives.TerminalText(webhostPrettyRestriction(outcome, err))
	if outcome == webhost.Detected && err != nil {
		val += " (" + primitives.TerminalText(err.Error()) + ")"
	}
	appendKV(&lines, label, val)
	if expl := webhostRestrictionExplanation(kind, err, outcome); expl != "" {
		lines = append(lines, "  "+primitives.SubtleStyle.Render(expl))
	}
	return lines
}

func formatHttpSummary(h *fullcheck.WebhostHttpDto) string {
	if h == nil {
		return ""
	}
	var head []string
	if proto := primitives.TerminalText(h.Proto); proto != "" {
		head = append(head, proto)
	}
	if h.Status > 0 {
		head = append(head, strconv.Itoa(h.Status))
	}
	var parts []string
	if len(head) > 0 {
		parts = append(parts, strings.Join(head, " "))
	}
	if server := primitives.TerminalText(h.Server); server != "" {
		parts = append(parts, server)
	}
	if altSvc := primitives.TerminalText(h.AltSvc); altSvc != "" {
		parts = append(parts, "alt-svc "+altSvc)
	}
	return strings.Join(parts, primitives.DotChar)
}

func formatWebhostTiming(tcpMs, tlsMs, httpMs *int64) string {
	var parts []string
	for _, metric := range []struct {
		name string
		val  *int64
	}{{"tcp", tcpMs}, {"tls", tlsMs}, {"http", httpMs}} {
		if metric.val != nil {
			parts = append(parts, fmt.Sprintf("%s %d ms", metric.name, *metric.val))
		}
	}
	return strings.Join(parts, primitives.DotChar)
}

func webhostAliveExplanation(err error) string {
	switch webhost.AliveOutcome(err) {
	case webhost.Clear:
		return ""
	case webhost.CustomHttp:
		return "Host responded over TLS with custom non-standard HTTP."
	}
	for _, entry := range webhostAliveExplanations {
		if errors.Is(err, entry.err) {
			return entry.expl
		}
	}
	if expl := commonErrorExplanation(err); expl != "" {
		return expl
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return "A DNS lookup failed before the check could reach a verdict."
	}
	return ""
}

func webhostRestrictionExplanation(kind string, err error, outcome webhost.Outcome) string {
	switch outcome {
	case webhost.Clear, webhost.Skipped:
		return ""
	case webhost.Unsupported:
		return "The host could not complete the probe required by this check."
	case webhost.Detected:
		if kind == "tcp1620" {
			if errors.Is(err, inetutil.ErrTcpWriteTimeout) {
				return "The TCP probe hit its deadline while sending; Tcp 16-20 treats this as possible filtering."
			}
			return "The TCP probe hit its deadline while reading; Tcp 16-20 treats this as possible filtering."
		}
		if kind == "siberian" {
			if errors.Is(err, inetutil.ErrTlsHandshakeTimeout) {
				return "One or more TLS handshakes in the parallel series timed out (possible filtering)."
			}
			return "One or more TLS handshakes in the parallel series failed (possible filtering)."
		}
		return "The probe matched the check's criteria for possible filtering."
	}
	return commonErrorExplanation(err)
}
