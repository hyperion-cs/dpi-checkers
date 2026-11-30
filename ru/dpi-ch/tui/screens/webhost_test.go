package screens

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

func TestWebhostTypedTimeout(t *testing.T) {
	cfg := config.Clone()
	cfg.Checkers.Webhost.FarmTimeout = 47 * time.Second
	t.Cleanup(config.Override(cfg))

	discovered := make(chan webhost.Discovery, 16)
	for i := range cap(discovered) {
		discovered <- webhost.Discovery{Found: i + 1, Planned: cap(discovered)}
	}
	close(discovered)
	items := make(chan webhost.Item)
	close(items)
	summary := make(chan webhost.Summary, 1)
	summary <- webhost.Summary{FarmTimeout: true}
	close(summary)
	screen, _ := openWebhost(t.Context(), nil)
	model := screen.(*webhostModel)
	cmd := model.Update(webhostProducerStartedMsg{out: webhost.RunOut{Out: items, Discovered: discovered, Summary: summary}})
	for i := 0; i <= cap(discovered); i++ {
		msg := cmd()
		cmd = model.Update(msg)
		if i < cap(discovered) && model.farmTimeout {
			t.Fatal("discovery update set the timeout flag")
		}
	}
	if model.fetching || !model.farmTimeout || cmd != nil {
		t.Fatalf("missing final timeout: fetching=%v, timeout=%v", model.fetching, model.farmTimeout)
	}
	if got := model.View(); !strings.Contains(got, "farming timeout exceeded (47s)") {
		t.Fatalf("live timeout lost its configured duration: %s", got)
	}
	model.Update(webhostProducerDoneMsg{})
	if model.farmTimeout {
		t.Fatal("normal completion retained the timeout flag")
	}
}

func TestWebhostSummaryErrorWithPartialResults(t *testing.T) {
	cfg := config.Clone()
	cfg.Checkers.Webhost.TableMaxVisibleRows = 1
	t.Cleanup(config.Override(cfg))

	model := newWebhostModel()
	model.Update(webhostItemMsg{Group: "partial"})
	err := fmt.Errorf("\x1b[31m%s\x1b[0m\ninvalid filter", "webhost: internal error")
	model.Update(webhostProducerDoneMsg{FarmTimeout: true, Err: err})

	const want = "⏰ farming timeout exceeded\n⚠️ error: webhost: internal error invalid filter\ncount: 1 pcs."
	if got := model.View(); !strings.Contains(got, "partial") || !strings.Contains(got, want) {
		t.Fatalf("missing partial row, final error, or timeout: %q", got)
	}
}

func TestWebhostRendersTypedTlsErrors(t *testing.T) {
	item := webhostItemMsg{Result: webhost.SingleResult{Alive: inetutil.ErrTlsBadRecordMac}}
	model := newWebhostModel()
	model.Update(item)
	if got := model.table.Rows()[0][6]; !strings.HasPrefix(got, "⚠️ ") {
		t.Fatalf("typed TLS warning = %q", got)
	}
	if got := webhostPrettyAlive(webhost.ErrBlockedBySni); got != "🔴 tls: blocked by sni" {
		t.Errorf("SNI block message = %q", got)
	}
}

func TestWebhostShortensUnicodeCertificateName(t *testing.T) {
	cn := strings.Repeat("例", 30) + ".com"
	want := strings.Repeat("例", 10) + "..." + strings.Repeat("例", 15) + ".com"
	if got := webhostPrettySanCn(nil, cn); got != want {
		t.Errorf("shortened certificate name = %q, want %q", got, want)
	}
}

func TestWebhostCertSanCnSelectionAndTruncation(t *testing.T) {
	for _, tt := range []struct {
		name string
		san  []string
		cn   string
		want string
	}{
		{
			name: "empty",
			want: "—",
		},
		{
			name: "single domain over wildcard and deeper subdomains",
			san:  []string{"www.sub.example.com", "*.example.com", "example.com"},
			cn:   "other.example.net",
			want: "example.com [+2]",
		},
		{
			name: "deterministic lexical tie break",
			san:  []string{"xyz.test", "abc.test"},
			want: "abc.test [+1]",
		},
		{
			name: "single label and IP SANs fall after normal domains",
			san:  []string{"localhost", "192.0.2.1", "app.example"},
			want: "app.example [+2]",
		},
		{
			name: "CN fallback with spaces uses tail ellipsis",
			cn:   "Example Organization Long Root Authority Name",
			want: "Example Organization Long Roo...",
		},
		{
			name: "single IP fallback",
			cn:   "192.0.2.1",
			want: "192.0.2.1",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := webhostPrettySanCn(tt.san, tt.cn); got != tt.want {
				t.Errorf("webhostPrettySanCn(%v, %q) = %q, want %q", tt.san, tt.cn, got, tt.want)
			}
		})
	}
}

func TestWebhostEmptyCellsRenderEmDash(t *testing.T) {
	model := newWebhostModel()
	model.Update(webhostItemMsg{
		Group: "Facebook",
		Result: webhost.SingleResult{
			Alive:    webhost.ErrDnsNotFound,
			Tcp1620:  webhost.ErrSkip,
			Siberian: webhost.ErrSkip,
		},
	})
	row := model.table.Rows()[0]
	for _, col := range []struct {
		idx  int
		name string
	}{
		{1, "Org"},
		{2, "AS"},
		{3, "Loc"},
		{4, "IP"},
		{5, "Prefix"},
		{7, "TlsV"},
		{8, "Cert SAN/CN"},
		{11, "Timing"},
	} {
		if row[col.idx] != "—" {
			t.Errorf("%s column = %q, want —", col.name, row[col.idx])
		}
	}
}

func TestWebhostAliveDnsOutcomes(t *testing.T) {
	if got := webhostPrettyAlive(webhost.ErrDnsNotFound); got != "🔴 dns: NXDOMAIN" {
		t.Errorf("ErrDnsNotFound = %q", got)
	}
	if got := webhostPrettyAlive(webhost.ErrDnsLocalAddr); got != "🔴 dns: local IP" {
		t.Errorf("ErrDnsLocalAddr = %q", got)
	}
	if got := webhostPrettyAlive(webhost.ErrDnsNoAddr); got != "🔴 dns: no IPv4 address" {
		t.Errorf("ErrDnsNoAddr = %q", got)
	}
	if got := webhostPrettyAlive(&net.DNSError{Err: "i/o timeout", Name: "slow.example"}); got != "⚠️ dns: i/o timeout" {
		t.Errorf("DNSError = %q", got)
	}
	if got := webhostPrettyAlive(inetutil.ErrTcpConnTimeout); got != "🔴 tcp: connection timeout" {
		t.Errorf("ErrTcpConnTimeout = %q", got)
	}
	if got := webhostPrettyAlive(inetutil.ErrLocalInterface); !strings.HasPrefix(got, "⚠️ ") {
		t.Errorf("ErrLocalInterface = %q, want ⚠️ prefix", got)
	}
	expl := webhostAliveExplanation(inetutil.ErrTcpConnTimeout)
	if !strings.Contains(strings.ToLower(expl), "censor") || strings.Contains(strings.ToLower(expl), "tspu") {
		t.Errorf("unexpected ErrTcpConnTimeout explanation: %q", expl)
	}
}

func TestWebhostDetailShowsFullCertResolveAndCauses(t *testing.T) {
	model := newWebhostModel()
	model.Update(webhostItemMsg{
		Group: "BlockedHost",
		Result: webhost.SingleResult{
			IpInfo: inetlookup.IpInfo{
				Ip:         netip.MustParseAddr("198.51.100.10"),
				Subnet:     netip.MustParsePrefix("198.51.100.0/24"),
				Asn:        64500,
				Org:        "Example Telecom",
				CountryIso: "US",
			},
			Port: 443,
			Sni:  "blocked.example.com",
			Tls: &webhost.Tls{
				V:                "1.3",
				Alpn:             "h2",
				Cipher:           "TLS_AES_128_GCM_SHA256",
				Issuer:           "Example CA (Example Inc)",
				NotBefore:        "2026-06-15T00:00:00Z",
				NotAfter:         "2028-06-15T00:00:00Z",
				Fingerprint:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				Chain:            []string{"very-long-common-name.example.com", "Example CA (Example Inc)"},
				SelfSigned:       true,
				HostnameMismatch: true,
				Cn:               "very-long-common-name.example.com",
				San:              []string{"first.example.com", "second.example.com", "third.example.com"},
			},
			Http: &webhost.HttpInfo{
				Proto:    "HTTP/2.0",
				Status:   302,
				Server:   "MockEdge",
				Location: "https://notice.example/",
				AltSvc:   "h3",
			},
			TcpTime:    7 * time.Millisecond,
			TlsTime:    15 * time.Millisecond,
			HttpTime:   22 * time.Millisecond,
			Tcp1620:    inetutil.ErrTcpReadTimeout,
			Siberian:   inetutil.ErrTlsHandshakeTimeout,
			Throughput: webhost.Throughput{TxBytes: 1250, RxBytes: 2500, TxElapsed: time.Second, RxElapsed: time.Second},
		},
	})
	model.Update(webhostItemMsg{
		Group: "NxHost",
		Result: webhost.SingleResult{
			Alive: webhost.ErrDnsNotFound,
			ResolveDetails: []webhost.ResolveDetail{
				{Host: "a.example", Detail: "no such host (NXDOMAIN)"},
				{Host: "b.example", Detail: "i/o timeout"},
			},
		},
	})

	cols := model.table.Columns()
	if len(cols) != 12 || cols[len(cols)-1].Title != "Timing" {
		t.Fatalf("unexpected webhost columns: %+v", cols)
	}
	for _, col := range cols {
		if col.Title == "Burst kb/s" {
			t.Fatalf("Burst kb/s column should not be in summary table: %+v", cols)
		}
	}
	if summaryView := ansi.Strip(model.View()); strings.Contains(summaryView, "Burst kb/s") {
		t.Fatalf("summary view still contains Burst kb/s:\n%s", summaryView)
	}
	if got := model.table.Rows()[0][7]; got != "1.3" {
		t.Fatalf("BlockedHost TlsV cell = %q, want %q", got, "1.3")
	}
	if got := model.table.Rows()[0][8]; got != "⚠️ first.example.com [+2]" {
		t.Fatalf("BlockedHost Cert SAN/CN cell = %q, want %q", got, "⚠️ first.example.com [+2]")
	}
	if got := model.table.Rows()[0][11]; got != "44 ms" {
		t.Fatalf("BlockedHost Timing cell = %q, want %q", got, "44 ms")
	}
	if got := model.table.Rows()[1][11]; got != "—" {
		t.Fatalf("NxHost Timing cell = %q, want %q", got, "—")
	}

	// Cursor 0 is BlockedHost ("BlockedHost" < "NxHost").
	detailFn := model.OpenDetail()
	if detailFn == nil {
		t.Fatal("expected OpenDetail closure for selected row")
	}

	// Inserting another item that sorts before BlockedHost must not mutate an already-opened modal item.
	model.Update(webhostItemMsg{
		Group:  "AlphaHost",
		Result: webhost.SingleResult{IpInfo: inetlookup.IpInfo{CountryIso: "DE"}},
	})

	content, ok := detailFn()
	if !ok {
		t.Fatal("detailFn returned !ok")
	}
	body := ansi.Strip(content.Body)
	for _, want := range []string{
		"198.51.100.10:443 (198.51.100.0/24)",
		"SNI:      blocked.example.com",
		"Example Telecom · AS64500",
		"🟢 yes · HTTP/2.0 302 · MockEdge · alt-svc h3",
		"Location: https://notice.example/",
		"Timing:   tcp 7 ms · tls 15 ms · http 22 ms",
		"TLS:      1.3 · h2 · TLS_AES_128_GCM_SHA256",
		"Cert:     ⚠️ self-signed · hostname mismatch",
		"Issuer:   Example CA (Example Inc)",
		"Period:   2026-06-15 .. 2028-06-15",
		"SHA-256:  0123456",
		"Chain (2 pcs.):\n  - #2 very-long-common-name.example.com\n  - #1 Example CA (Example Inc)",
		"very-long-common-name.example.com",
		"SAN (3 pcs.):",
		"  - first.example.com",
		"  - second.example.com",
		"  - third.example.com",
		"Tcp16-20: ❗️detected (tcp: read timeout)",
		"Siberian: ❗️detected (tls: handshake timeout)",
		"Burst:    ↑10.0 ↓20.0 kb/s",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("BlockedHost detail missing %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "CN:") >= strings.Index(body, "Chain (2 pcs.):") ||
		strings.Index(body, "Chain (2 pcs.):") >= strings.Index(body, "SAN (3 pcs.):") {
		t.Errorf("expected CN -> Chain -> SAN order in detail body:\n%s", body)
	}
	if strings.Contains(body, "0123456789abcdef") {
		t.Errorf("expected shortened 7-char SHA-256 in TUI detail body, got:\n%s", body)
	}

	// Cursor 2 is now NxHost (AlphaHost, BlockedHost, NxHost).
	model.table.SetCursor(2)
	nxFn := model.OpenDetail()
	nxContent, ok := nxFn()
	if !ok {
		t.Fatal("expected NxHost detail")
	}
	nxBody := ansi.Strip(nxContent.Body)
	for _, want := range []string{
		"🔴 dns: NXDOMAIN",
		"DNS responses may be spoofed; run the DNS check to verify.",
		"a.example => no such host (NXDOMAIN)",
		"b.example => i/o timeout",
	} {
		if !strings.Contains(nxBody, want) {
			t.Errorf("NxHost detail missing %q:\n%s", want, nxBody)
		}
	}
}

func TestWebhostPrettyCertCellFlagsInvalidCerts(t *testing.T) {
	validBefore := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	validAfter := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	for _, tc := range []struct {
		name string
		tls  *fullcheck.WebhostTlsDto
		want string
	}{
		{"empty", nil, "—"},
		{"valid", &fullcheck.WebhostTlsDto{Cn: "example.com", NotBefore: validBefore, NotAfter: validAfter}, "example.com"},
		{"self-signed", &fullcheck.WebhostTlsDto{Cn: "example.com", SelfSigned: true}, "⚠️ example.com"},
		{"untrusted", &fullcheck.WebhostTlsDto{Cn: "example.com", Untrusted: true}, "⚠️ example.com"},
		{"hostname mismatch", &fullcheck.WebhostTlsDto{Cn: "example.com", HostnameMismatch: true}, "⚠️ example.com"},
		{"expired", &fullcheck.WebhostTlsDto{Cn: "example.com", NotAfter: past}, "⚠️ example.com"},
		{"not yet valid", &fullcheck.WebhostTlsDto{Cn: "example.com", NotBefore: future, NotAfter: validAfter}, "⚠️ example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := webhostPrettyCertCell(tc.tls); got != tc.want {
				t.Errorf("webhostPrettyCertCell(%+v) = %q, want %q", tc.tls, got, tc.want)
			}
		})
	}
}

func TestWebhostPrettyTiming(t *testing.T) {
	ms := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		name           string
		tcp, tls, http *int64
		want           string
	}{
		{"all nil", nil, nil, nil, "—"},
		{"zero", ms(0), nil, nil, "0 ms"},
		{"tcp only", ms(8), nil, nil, "8 ms"},
		{"tcp and tls", ms(8), ms(15), nil, "23 ms"},
		{"all stages", ms(7), ms(15), ms(22), "44 ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := webhostPrettyTiming(tc.tcp, tc.tls, tc.http); got != tc.want {
				t.Errorf("webhostPrettyTiming(%v, %v, %v) = %q, want %q", tc.tcp, tc.tls, tc.http, got, tc.want)
			}
		})
	}
}

func TestWebhostSiberianExplanations(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"parallel timeout", inetutil.ErrTlsHandshakeTimeout, "One or more TLS handshakes in the parallel series timed out (possible filtering)."},
		{"parallel fail", inetutil.ErrTlsHandshakeFail, "One or more TLS handshakes in the parallel series failed (possible filtering)."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := webhostRestrictionExplanation("siberian", tc.err, webhost.Detected)
			if got != tc.want {
				t.Errorf("explanation(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestWebhostFormatCertStatus(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		tls  *fullcheck.WebhostTlsDto
		want string
	}{
		{
			name: "valid",
			tls: &fullcheck.WebhostTlsDto{
				Issuer:      "Let's Encrypt",
				NotBefore:   "2026-10-01T00:00:00Z",
				NotAfter:    "2027-01-01T00:00:00Z",
				Fingerprint: "abcdef1234",
			},
			want: "✅ valid",
		},
		{
			name: "valid without hostname check",
			tls: &fullcheck.WebhostTlsDto{
				Issuer:            "Let's Encrypt",
				NotBefore:         "2026-10-01T00:00:00Z",
				NotAfter:          "2027-01-01T00:00:00Z",
				Fingerprint:       "abcdef1234",
				HostnameUnchecked: true,
			},
			want: "✅ valid (no hostname check)",
		},
		{
			name: "untrusted",
			tls: &fullcheck.WebhostTlsDto{
				Issuer:    "Example CA",
				NotBefore: "2026-10-01T00:00:00Z",
				NotAfter:  "2027-01-01T00:00:00Z",
				Untrusted: true,
			},
			want: "⚠️ untrusted",
		},
		{
			name: "self-signed precedes untrusted",
			tls: &fullcheck.WebhostTlsDto{
				SelfSigned: true,
				Untrusted:  true,
			},
			want: "⚠️ self-signed",
		},
		{
			name: "untrusted and expired",
			tls: &fullcheck.WebhostTlsDto{
				Untrusted: true,
				NotBefore: "2026-01-01T00:00:00Z",
				NotAfter:  "2026-11-28T00:00:00Z",
			},
			want: "⚠️ untrusted · expired",
		},
		{
			name: "expired only",
			tls: &fullcheck.WebhostTlsDto{
				NotBefore: "2026-01-01T00:00:00Z",
				NotAfter:  "2026-11-28T00:00:00Z",
			},
			want: "⚠️ expired",
		},
		{
			name: "all warnings",
			tls: &fullcheck.WebhostTlsDto{
				SelfSigned:       true,
				HostnameMismatch: true,
				NotBefore:        "2026-01-01T00:00:00Z",
				NotAfter:         "2026-11-28T00:00:00Z",
			},
			want: "⚠️ self-signed · hostname mismatch · expired",
		},
		{
			name: "legacy without metadata",
			tls:  &fullcheck.WebhostTlsDto{Cn: "legacy.example"},
			want: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatWebhostCertStatus(tc.tls, now); got != tc.want {
				t.Errorf("formatWebhostCertStatus = %q, want %q", got, tc.want)
			}
		})
	}

	validBody := ansi.Strip(formatWebhostDetail(fullcheck.WebhostItemDto{Tls: &fullcheck.WebhostTlsDto{
		V:           "1.3",
		Issuer:      "Let's Encrypt",
		NotBefore:   "2026-10-01T00:00:00Z",
		NotAfter:    "2028-01-01T00:00:00Z",
		Fingerprint: "abcdef1234",
		Cn:          "valid.example",
	}}))
	if !strings.Contains(validBody, "Cert:     ✅ valid") {
		t.Fatalf("expected Cert: ✅ valid in detail modal:\n%s", validBody)
	}

	expiredBody := ansi.Strip(formatWebhostDetail(fullcheck.WebhostItemDto{Tls: &fullcheck.WebhostTlsDto{
		V:           "1.3",
		Issuer:      "Let's Encrypt",
		NotBefore:   "2026-01-01T00:00:00Z",
		NotAfter:    "2026-11-28T00:00:00Z",
		Fingerprint: "abcdef1234",
		Cn:          "expired.example",
	}}))
	if !strings.Contains(expiredBody, "Cert:     ⚠️ expired") ||
		!strings.Contains(expiredBody, "Period:   2026-01-01 .. 2026-11-28") ||
		strings.Contains(expiredBody, "2026-11-28 ⚠️ expired") {
		t.Fatalf("unexpected expired cert detail formatting:\n%s", expiredBody)
	}
}

func TestWebhostCancelLifecycle(t *testing.T) {
	model := newWebhostModel()
	model.fetching = true
	if !model.CanCancel() {
		t.Fatal("fetching webhost model should be cancelable")
	}
	model.MarkCanceling()
	if model.CanCancel() || !strings.Contains(ansi.Strip(model.View()), "canceling...") {
		t.Fatalf("expected canceling... view: %s", ansi.Strip(model.View()))
	}
	model.Update(webhostProducerDoneMsg{})
	if model.fetching || model.canceling || model.CanCancel() {
		t.Fatal("webhost stayed fetching/canceling after done")
	}
	if !strings.Contains(ansi.Strip(model.View()), "⚠️ canceled") {
		t.Fatalf("expected ⚠️ canceled in view:\n%s", ansi.Strip(model.View()))
	}
}

func TestWebhostTableFooterSeparatorHeaderAndCursor(t *testing.T) {
	model := newWebhostModel()
	model.Update(webhostItemMsg{Group: "Beta"})
	if model.table.Columns()[8].Width < len("Cert SAN/CN") {
		t.Fatalf("Cert SAN/CN width = %d, would truncate header", model.table.Columns()[8].Width)
	}
	model.Update(webhostItemMsg{Group: "Gamma"})
	model.table.SetCursor(1) // Gamma
	model.Update(webhostItemMsg{Group: "Alpha"})
	if cur := model.table.Cursor(); cur < 0 || cur >= len(model.items) || model.items[cur].Group != "Gamma" {
		t.Fatalf("live sort shifted cursor from Gamma to cursor=%d (%+v)", cur, model.items)
	}
	if view := ansi.Strip(model.View()); strings.Contains(view, "•") {
		t.Fatalf("webhost view rendered forbidden bullet separator:\n%s", view)
	}
}

func TestWebhostPrettyIpCellAndDetailWarning(t *testing.T) {
	model := newWebhostModel()
	model.Update(webhostItemMsg{
		Group: "Instagram",
		Result: webhost.SingleResult{
			IpInfo:         inetlookup.IpInfo{Ip: netip.MustParseAddr("127.0.0.2"), IpKind: inetutil.IpLoopback},
			Port:           443,
			Sni:            "www.instagram.com",
			Alive:          webhost.ErrDnsLocalAddr,
			Tcp1620:        webhost.ErrSkip,
			Siberian:       webhost.ErrSkip,
			ResolveDetails: []webhost.ResolveDetail{{Host: "www.instagram.com", Detail: "127.0.0.2 (loopback)"}},
		},
	})
	row := model.table.Rows()[0]
	if got := row[4]; got != "⚠️ 127.0.0.2" {
		t.Fatalf("IP column = %q, want ⚠️ 127.0.0.2", got)
	}
	if got := row[6]; got != "🔴 dns: local IP" {
		t.Fatalf("Alive column = %q, want 🔴 dns: local IP", got)
	}
	detailFn := model.OpenDetail()
	if detailFn == nil {
		t.Fatal("expected detail closure")
	}
	content, ok := detailFn()
	if !ok {
		t.Fatal("expected detail content")
	}
	body := ansi.Strip(content.Body)
	for _, want := range []string{
		"IP:       ⚠️ 127.0.0.2:443 · Loopback",
		"Non-public (local) address; public internet hosts are expected to resolve to a public IP.",
		"Alive:    🔴 dns: local IP",
		"The system DNS resolver returned a local/non-public address for this host.",
		"- www.instagram.com => 127.0.0.2 (loopback)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("local IP detail missing %q:\n%s", want, body)
		}
	}
}
