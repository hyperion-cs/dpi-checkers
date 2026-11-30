package screens

import (
	"errors"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/cidrwhitelist"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/checkmenu"
)

func openReportScreen(t *testing.T, menu *Menu, name string) Screen {
	t.Helper()
	for i, item := range menu.items {
		if item.name == name {
			menu.pos = i
			_, open := menu.Selection()
			screen, cmd := open(t.Context())
			if cmd != nil {
				t.Fatal("opening saved results scheduled a command")
			}
			return screen
		}
	}
	t.Fatalf("missing menu entry %q", name)
	return nil
}

func showReportTableRows(t *testing.T) {
	t.Helper()
	cfg := config.Clone()
	cfg.Checkers.Dns.TableMaxVisibleRows = 5
	cfg.Checkers.Webhost.TableMaxVisibleRows = 5
	t.Cleanup(config.Override(cfg))
}

func TestImportMenuAndSavedScreens(t *testing.T) {
	cfg := config.Clone()
	cfg.Checkers.Webhost.Sections = []config.WebhostSection{{Name: "local config only"}}
	cfg.Checkers.Webhost.FarmTimeout = 47 * time.Second
	t.Cleanup(config.Override(cfg))
	report := &fullcheck.ReportDto{
		Version:       1,
		Whoami:        &fullcheck.WhoamiDto{Status: fullcheck.StatusDto{Code: "ERR", Reason: "NONE"}, Ip: "192.0.2.1", TtlbMs: 42},
		CidrWhitelist: &fullcheck.CidrWhitelistDto{Status: fullcheck.StatusDto{Code: "OK", Reason: "CHECKERS_CIDRWHITELIST_ERR_DETECTED"}},
		Webhost: map[string]fullcheck.WebhostDto{
			"saved section": {FarmTimeout: true},
		},
	}
	menu := NewReportMenu(report, "/reports/saved.yml")
	var names []string
	for _, item := range menu.items {
		names = append(names, item.name)
	}
	if !reflect.DeepEqual(names, []string{"Who am I?", "Am I under the CIDR whitelist?", "saved section"}) {
		t.Fatalf("menu depends on local configuration: %v", names)
	}
	if !strings.Contains(ansi.Strip(menu.View()), "Results from: /reports/saved.yml") {
		t.Fatal("menu lost report path")
	}
	whoami := openReportScreen(t, menu, checkmenu.WhoamiTitle).(*whoamiModel)
	if whoami.fetching || !strings.Contains(whoami.View(), "192.0.2.1") {
		t.Fatal("Whoami did not display saved results")
	}
	cidr := openReportScreen(t, menu, checkmenu.CidrWhitelistTitle).(*cidrwhitelistModel)
	if cidr.err != cidrwhitelist.ErrDetected || !strings.Contains(ansi.Strip(cidr.View()), "You're UNDER one") {
		t.Fatal("CIDR did not display the saved status in the first frame")
	}
	webhost := openReportScreen(t, menu, "saved section").(*webhostModel)
	view := ansi.Strip(webhost.View())
	if !webhost.farmTimeout || webhost.fetching || !strings.Contains(view, "farming timeout exceeded") || strings.Contains(view, "(47s)") {
		t.Fatalf("invalid imported timeout view: %s", view)
	}
	if report.Whoami.Ip != "192.0.2.1" || !report.Webhost["saved section"].FarmTimeout {
		t.Fatal("viewer mutated the report")
	}
}

func TestImportUsesLiveWebhostTable(t *testing.T) {
	item := webhost.Item{
		Group: "example",
		Result: webhost.SingleResult{
			IpInfo:     inetlookup.IpInfo{Ip: netip.MustParseAddr("192.0.2.1"), Subnet: netip.MustParsePrefix("192.0.2.0/24"), Asn: 64496, Org: "Example", CountryIso: "ZZ"},
			Tls:        &webhost.Tls{V: "1.3", Cn: "example.invalid", San: []string{"example.invalid"}},
			Tcp1620:    inetutil.ErrTcpReadTimeout,
			Throughput: webhost.Throughput{TxBytes: 1250, RxBytes: 2500, TxElapsed: time.Second, RxElapsed: time.Second},
		},
	}
	live := newWebhostModel()
	live.Update(webhostItemMsg(item))
	txKbps, rxKbps := 10.0, 20.0
	dto := fullcheck.WebhostItemDto{
		Group: "example", Org: "Example", AS: "AS64496", Location: "ZZ", IP: "192.0.2.1", Prefix: "192.0.2.0/24",
		Alive: fullcheck.StatusDto{Reason: "NONE"}, Tls: &fullcheck.WebhostTlsDto{V: "1.3", Cn: "example.invalid", San: []string{"example.invalid"}},
		Tcp1620: fullcheck.StatusDto{Reason: "INETUTIL_ERR_TCP_READ_TIMEOUT"}, Siberian: fullcheck.StatusDto{Reason: "NONE"},
		BurstTxKbps: &txKbps, BurstRxKbps: &rxKbps,
	}
	report := &fullcheck.ReportDto{Version: 1, Webhost: map[string]fullcheck.WebhostDto{"saved": {Items: []fullcheck.WebhostItemDto{dto, dto}}}}
	model := openReportScreen(t, NewReportMenu(report, ""), "saved").(*webhostModel)
	if !reflect.DeepEqual(model.table.Rows(), append(live.table.Rows(), live.table.Rows()...)) {
		t.Fatal("live and imported webhost rows differ")
	}
	model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if model.table.Cursor() != 1 {
		t.Fatal("imported table lost keyboard navigation")
	}
}

func TestImportUsesLiveDnsTables(t *testing.T) {
	leakItems := []inetlookup.IpInfoStrings{{Ip: "192.0.2.2"}, {Ip: "192.0.2.1"}}
	timeout := fullcheck.StatusDto{Reason: "CHECKERS_DNS_ERR_PROVIDER_TIMEOUT"}
	nxdomain := fullcheck.StatusDto{Reason: "CHECKERS_DNS_ERR_NXDOMAIN_SPOOFING"}
	httpStatus := fullcheck.StatusDto{Reason: "CHECKERS_DNS_ERR_DOH_NON_2XX_RESP"}
	report := &fullcheck.ReportDto{Version: 1, Dns: &fullcheck.DnsDto{
		Plain: &fullcheck.DnsReportDto{Providers: map[string][]fullcheck.StatusDto{
			"example resolver": {nxdomain, timeout, nxdomain, timeout},
		}},
		Doh: &fullcheck.DnsReportDto{Providers: map[string][]fullcheck.StatusDto{
			"non2xx resolver": {httpStatus, timeout, httpStatus, timeout},
		}},
		Leak: &fullcheck.DnsLeakDto{Status: fullcheck.StatusDto{Reason: "NONE"}, Items: leakItems},
	}}
	model := openReportScreen(t, NewReportMenu(report, ""), checkmenu.DnsTitle).(*dnsModel)
	live := newDnsModel()
	live.processProvider(dnsProviderMsg{result: dns.ProviderResult{
		Provider: "example resolver",
		Errs:     []error{dns.ErrNxdomainSpoofing, dns.ErrProviderTimeout, dns.ErrNxdomainSpoofing, dns.ErrProviderTimeout},
	}})
	live.processProvider(dnsProviderMsg{
		result: dns.ProviderResult{
			Provider: "non2xx resolver",
			Errs:     dns.NormalizeErrors(dns.ErrDohNon2xxResp, dns.ErrProviderTimeout),
		},
		doh: true,
	})
	live.processLeak(dnsLeakMsg{Items: leakItems})
	if got, want := model.providerTable.Rows(), live.providerTable.Rows(); !reflect.DeepEqual(got, want) {
		t.Fatalf("imported provider rows %v, want live rows %v", got, want)
	}
	if got, want := model.leakTable.Rows(), live.leakTable.Rows(); !reflect.DeepEqual(got, want) {
		t.Fatalf("imported leak rows %v, want live rows %v", got, want)
	}
	row := model.providerTable.Rows()[0]
	if row[1] != "❗️nxdomain spoofing [+1]" || row[2] != "⏩ skip" || model.leakTable.Rows()[0][0] != "192.0.2.1" {
		t.Fatalf("invalid imported DNS data: %v", row)
	}
	for _, current := range []*dnsModel{model, live} {
		current.Update(tea.KeyPressMsg{Code: tea.KeyRight})
		if !current.leakTable.Focused() || current.providerTable.Focused() {
			t.Fatal("DNS tables lost focus switching")
		}
		current.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		if current.leakTable.Cursor() != 1 {
			t.Fatal("DNS table lost cursor navigation")
		}
	}
}

func TestImportMissingDnsAndUnknownStatus(t *testing.T) {
	report := &fullcheck.ReportDto{Version: 1, Dns: &fullcheck.DnsDto{
		Doh: &fullcheck.DnsReportDto{Providers: map[string][]fullcheck.StatusDto{
			"future reason":  {{Reason: "CHECKERS_DNS_ERR_PROVIDER_TIMEOUT"}, {Reason: "FUTURE_CODE"}},
			"missing reason": {{Code: "OK", Msg: "ignored"}},
			"non2xx only":    {{Reason: "CHECKERS_DNS_ERR_DOH_NON_2XX_RESP"}},
			"non2xx unknown": {{Reason: "CHECKERS_DNS_ERR_DOH_NON_2XX_RESP"}, {Reason: "UNKNOWN"}},
			"network error":  {{Reason: "INETUTIL_ERR_TCP_CONN_TIMEOUT"}, {Reason: "UNKNOWN"}},
		}},
	}}
	model := openReportScreen(t, NewReportMenu(report, ""), checkmenu.DnsTitle).(*dnsModel)
	view := ansi.Strip(model.View())
	if model.showLeak || strings.Contains(view, "Current DNS resolver hijacking test") || strings.Contains(view, "checking") || strings.Contains(view, "ignored") {
		t.Fatalf("missing data was replaced with invented results: %s", view)
	}
	want := map[string]string{
		"future reason":  "❗️timeout [+1]",
		"missing reason": "⚠️ Unknown",
		"non2xx only":    "✅ not detected *",
		"non2xx unknown": "⚠️ non-2xx response [+1]",
		"network error":  "❗️ tcp: connection timeout [+1]",
	}
	for _, row := range model.providerTable.Rows() {
		if row[1] != "⏩ skip" || row[2] != want[row[0]] {
			t.Errorf("row %q got %q and %q, want ⏩ skip and %q", row[0], row[1], row[2], want[row[0]])
		}
	}
}

func TestImportShowsUnknownForMissingCheckerReason(t *testing.T) {
	showReportTableRows(t)
	status := fullcheck.StatusDto{Code: "OK", Msg: "ignored"}
	report := &fullcheck.ReportDto{
		Version:       1,
		Whoami:        &fullcheck.WhoamiDto{Status: status},
		CidrWhitelist: &fullcheck.CidrWhitelistDto{Status: status},
		Webhost: map[string]fullcheck.WebhostDto{"saved": {Items: []fullcheck.WebhostItemDto{{
			Alive: status, Tcp1620: status, Siberian: status,
		}}}},
		Dns: &fullcheck.DnsDto{Leak: &fullcheck.DnsLeakDto{
			Status: status, Items: []inetlookup.IpInfoStrings{{Ip: "192.0.2.1"}},
		}},
	}
	for _, tab := range []string{checkmenu.WhoamiTitle, checkmenu.CidrWhitelistTitle, "saved", checkmenu.DnsTitle} {
		model := openReportScreen(t, NewReportMenu(report, ""), tab)
		wantCount := 1
		if tab == "saved" {
			wantCount = 3
		}
		view := ansi.Strip(model.View())
		if strings.Count(view, "⚠️ Unknown") != wantCount || strings.Contains(view, "ignored") {
			t.Errorf("tab %q did not show its unknown reasons: %s", tab, view)
		}
	}
	report.Dns.Leak.Items = nil
	model := openReportScreen(t, NewReportMenu(report, ""), checkmenu.DnsTitle)
	if view := ansi.Strip(model.View()); !strings.Contains(view, "⚠️ Unknown") {
		t.Errorf("empty DNS Leak table did not show its unknown reason: %s", view)
	}

	// Imported Leak.Verdict and legacy Whoami+Leak fallback both display Summary in TUI.
	withVerdict := &fullcheck.ReportDto{
		Version: 1,
		Dns: &fullcheck.DnsDto{
			Leak: &fullcheck.DnsLeakDto{
				Status:  fullcheck.StatusDto{Code: "OK", Reason: "NONE"},
				Verdict: fullcheck.DnsLeakVerdict(dns.AssessLeak([]inetlookup.IpInfoStrings{{Ip: "77.88.8.8", Asn: "AS13238", Location: "RU"}}, nil)),
				Items:   []inetlookup.IpInfoStrings{{Ip: "77.88.8.8", Asn: "AS13238", Location: "RU"}},
			},
		},
	}
	verdictView := ansi.Strip(openReportScreen(t, NewReportMenu(withVerdict, ""), checkmenu.DnsTitle).View())
	if !strings.Contains(verdictView, "Summary: ⚠️ RU DNS") {
		t.Errorf("imported Verdict missing in TUI:\n%s", verdictView)
	}

	legacyLeak := &fullcheck.ReportDto{
		Version: 1,
		Whoami:  &fullcheck.WhoamiDto{Asn: "AS12345", Location: "RU"},
		Dns: &fullcheck.DnsDto{
			Leak: &fullcheck.DnsLeakDto{
				Status: fullcheck.StatusDto{Code: "OK", Reason: "NONE"},
				Items:  []inetlookup.IpInfoStrings{{Ip: "198.51.100.1", Asn: "AS12345", Location: "RU"}},
			},
		},
	}
	legacyView := ansi.Strip(openReportScreen(t, NewReportMenu(legacyLeak, ""), checkmenu.DnsTitle).View())
	if !strings.Contains(legacyView, "Summary: 🔴 ISP DNS (RU)") {
		t.Errorf("legacy Whoami+Leak fallback Summary missing in TUI:\n%s", legacyView)
	}
}

func TestImportRendersReportTextLiterally(t *testing.T) {
	showReportTableRows(t)
	const color = "\x1b[38;5;123m"
	section := color + "Saved\nwebhost"
	report := &fullcheck.ReportDto{
		Version: 1,
		Whoami: &fullcheck.WhoamiDto{
			Status: fullcheck.StatusDto{Reason: "NONE"}, Org: color + "Example\rNetwork",
		},
		Webhost: map[string]fullcheck.WebhostDto{section: {Items: []fullcheck.WebhostItemDto{{
			Group: color + "First\thost",
		}}}},
		Dns: &fullcheck.DnsDto{Plain: &fullcheck.DnsReportDto{
			Providers: map[string][]fullcheck.StatusDto{color + "Test\nprovider": {{Reason: "NONE"}}},
		}},
	}
	menu := NewReportMenu(report, color+"reports/test.json")
	for _, tt := range []struct{ tab, want string }{
		{"", "Saved webhost"}, {checkmenu.WhoamiTitle, "Example Network"}, {section, "First host"}, {checkmenu.DnsTitle, "Test provider"},
	} {
		var model Screen = menu
		if tt.tab != "" {
			model = openReportScreen(t, menu, tt.tab)
		}
		view := model.View()
		if strings.Contains(view, color) || !strings.Contains(ansi.Strip(view), tt.want) {
			t.Errorf("tab %q did not display plain report text %q", tt.tab, tt.want)
		}
	}
}

func TestImportUsesLiveAddressViews(t *testing.T) {
	report := &fullcheck.ReportDto{
		Whoami: &fullcheck.WhoamiDto{Status: fullcheck.StatusDto{Reason: "INETUTIL_ERR_INTERNAL"}},
		CidrWhitelist: &fullcheck.CidrWhitelistDto{
			Status: fullcheck.StatusDto{Reason: "CHECKERS_CIDRWHITELIST_ERR_NO_INET_ACCESS"},
		},
	}
	menu := NewReportMenu(report, "")
	importedWhoami := openReportScreen(t, menu, checkmenu.WhoamiTitle)
	liveWhoami := &whoamiModel{}
	liveWhoami.Update(whoamiResultMsg{err: inetutil.ErrInternal})
	if liveWhoami.err != inetutil.ErrInternal || liveWhoami.View() != "⚠️ error when fetching: net: internal error" || liveWhoami.View() != importedWhoami.View() {
		t.Fatal("Whoami did not preserve its typed error and detailed view")
	}

	importedCidr := openReportScreen(t, menu, checkmenu.CidrWhitelistTitle)
	liveCidr := &cidrwhitelistModel{}
	liveCidr.Update(cidrwhitelistResultMsg{err: cidrwhitelist.ErrNoInetAccess})
	if liveCidr.err != cidrwhitelist.ErrNoInetAccess || liveCidr.View() != importedCidr.View() {
		t.Fatal("CIDR did not preserve its typed error and specialized view")
	}
	liveCidr.Update(cidrwhitelistResultMsg{err: inetutil.ErrInternal})
	if got := ansi.Strip(liveCidr.View()); got != "error: net: internal error" {
		t.Fatalf("CIDR error view = %q", got)
	}
}

func TestImportSingleDnsTableNavigation(t *testing.T) {
	for _, tt := range []struct {
		name         string
		leakOnly     bool
		otherPresent bool
	}{
		{"providers only", false, false},
		{"leak only", true, false},
		{"failed leak", false, true},
		{"empty providers", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			leakOnly := tt.leakOnly
			dnsReport := &fullcheck.DnsDto{}
			wrongDirection := tea.KeyRight
			if leakOnly {
				dnsReport.Leak = &fullcheck.DnsLeakDto{Status: fullcheck.StatusDto{Reason: "NONE"}, Items: []inetlookup.IpInfoStrings{
					{Ip: "192.0.2.11invalid", Location: "\u00e9"}, {Ip: "192.0.2.10"}, {Ip: "192.0.2.2"},
				}}
				wrongDirection = tea.KeyLeft
			} else {
				dnsReport.Plain = &fullcheck.DnsReportDto{Providers: map[string][]fullcheck.StatusDto{
					"a": {{Reason: "CHECKERS_DNS_ERR_RESOLVE_SPOOFING"}}, "b": {{Reason: "NONE"}},
				}}
			}
			if tt.otherPresent {
				if leakOnly {
					dnsReport.Plain = &fullcheck.DnsReportDto{Status: fullcheck.StatusDto{Reason: "NONE"}}
				} else {
					dnsReport.Leak = &fullcheck.DnsLeakDto{Status: fullcheck.StatusDto{Reason: "UNKNOWN"}}
				}
			}
			menu := NewReportMenu(&fullcheck.ReportDto{Version: 1, Dns: dnsReport}, "")
			model := openReportScreen(t, menu, checkmenu.DnsTitle).(*dnsModel)
			for _, code := range []rune{wrongDirection, tea.KeyDown} {
				model.Update(tea.KeyPressMsg{Code: code})
			}
			visible, hidden := model.providerTable, model.leakTable
			if leakOnly {
				visible, hidden = hidden, visible
				rows := visible.Rows()
				if rows[0][0] != "192.0.2.2" || rows[1][0] != "192.0.2.10" || rows[2][0] != "192.0.2.11invalid" {
					t.Fatalf("invalid IP sort order: %v", rows)
				}
			} else if !strings.Contains(visible.Rows()[0][1], "response spoofing") {
				t.Fatal("status reason disappeared when message was absent")
			}
			if !visible.Focused() || hidden.Focused() || visible.Cursor() != 1 {
				t.Fatal("navigation moved focus away from the populated table")
			}
		})
	}
}

func TestImportDnsPreservesEndpointFindings(t *testing.T) {
	menu := NewReportMenu(&fullcheck.ReportDto{
		Version: 1,
		Dns: &fullcheck.DnsDto{
			System: &fullcheck.DnsSystemDto{
				Statuses: []fullcheck.StatusDto{{
					Code: "RESPONSE_SPOOFING", Reason: "CHECKERS_DNS_ERR_RESOLVE_SPOOFING", Msg: "Response spoofing",
					Details: []fullcheck.StatusDetailDto{{Endpoint: "system", Detail: "www.instagram.com -> 127.0.0.2 (loopback)"}},
				}},
			},
			Plain: &fullcheck.DnsReportDto{
				Providers: map[string][]fullcheck.StatusDto{
					"Google DNS": {{
						Code: "PROVIDER_HIJACKING", Reason: "CHECKERS_DNS_ERR_PROVIDER_HIJACKING", Msg: "Provider hijacking",
						Details: []fullcheck.StatusDetailDto{{Endpoint: "8.8.8.8:53", Detail: "AS12389, Example (198.51.100.1)"}},
					}},
				},
			},
		},
	}, "")
	model := openReportScreen(t, menu, checkmenu.DnsTitle).(*dnsModel)
	if !model.showSystem || model.systemCell == nil || len(model.systemCell.findings) != 1 ||
		model.systemCell.findings[0].Endpoint != "system" {
		t.Fatalf("imported system DNS not populated: show=%v cell=%+v", model.showSystem, model.systemCell)
	}
	findings := model.providerRows["Google DNS"].plain.findings
	if len(findings) != 1 || !errors.Is(findings[0].Err, dns.ErrProviderHijacking) ||
		findings[0].Endpoint != "8.8.8.8:53" || findings[0].Detail != "AS12389, Example (198.51.100.1)" {
		t.Fatalf("imported findings = %+v", findings)
	}
}

func TestImportWebhostAliveDnsOutcomes(t *testing.T) {
	nxItem := fullcheck.WebhostItemDto{
		Group: "Facebook",
		Alive: fullcheck.StatusDto{
			Code:    "DNS_PROBLEM",
			Reason:  "CHECKERS_WEBHOST_ERR_DNS_NOT_FOUND",
			Msg:     "No such host (NXDOMAIN)",
			Details: []fullcheck.StatusDetailDto{{Endpoint: "www.facebook.com", Detail: "no such host (NXDOMAIN)"}},
		},
	}
	if got := webhostPrettyAlive(fullcheck.ErrorFromStatus(nxItem.Alive)); got != "🔴 dns: NXDOMAIN" {
		t.Fatalf("imported NXDOMAIN Alive = %q", got)
	}

	localItem := fullcheck.WebhostItemDto{
		Group:  "Instagram",
		IP:     "127.0.0.2",
		IpKind: inetutil.IpLoopback,
		Alive: fullcheck.StatusDto{
			Code:    "DNS_PROBLEM",
			Reason:  "CHECKERS_WEBHOST_ERR_DNS_LOCAL_ADDR",
			Msg:     "Local/non-public IP",
			Details: []fullcheck.StatusDetailDto{{Endpoint: "www.instagram.com", Detail: "127.0.0.2 (loopback)"}},
		},
	}
	if got := webhostPrettyAlive(fullcheck.ErrorFromStatus(localItem.Alive)); got != "🔴 dns: local IP" {
		t.Fatalf("imported LocalAddr Alive = %q", got)
	}
	wantDetails := []fullcheck.StatusDetailDto{{Endpoint: "www.facebook.com", Detail: "no such host (NXDOMAIN)"}}
	if !reflect.DeepEqual(nxItem.Alive.Details, wantDetails) {
		t.Fatalf("imported resolveDetails = %+v, want %+v", nxItem.Alive.Details, wantDetails)
	}

	noAddrItem := fullcheck.WebhostItemDto{
		Group: "IPv6Only",
		Alive: fullcheck.StatusDto{Code: "DETECTED", Reason: "CHECKERS_WEBHOST_ERR_DNS_NO_ADDR", Msg: "dns: no IPv4 address"},
	}
	if got := webhostPrettyAlive(fullcheck.ErrorFromStatus(noAddrItem.Alive)); got != "🔴 dns: no IPv4 address" {
		t.Fatalf("imported NoAddr Alive = %q", got)
	}

	timeoutItem := fullcheck.WebhostItemDto{
		Group: "Slow",
		Alive: fullcheck.StatusDto{Code: "DNS_PROBLEM", Reason: "UNKNOWN", Msg: "i/o timeout"},
	}
	if got := webhostPrettyAlive(fullcheck.ErrorFromStatus(timeoutItem.Alive)); got != "⚠️ dns: i/o timeout" {
		t.Fatalf("imported DNS timeout Alive = %q", got)
	}

	sniItem := fullcheck.WebhostItemDto{
		Group: "SniBlocked",
		Port:  443,
		Sni:   "blocked.example",
		TcpMs: new(int64(8)),
		Alive: fullcheck.StatusDto{
			Code:    "ERR",
			Reason:  "CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI",
			Details: []fullcheck.StatusDetailDto{{Endpoint: "blocked.example", Detail: "tcp: connection reset"}},
		},
	}
	if sniBody := ansi.Strip(formatWebhostDetail(sniItem)); !strings.Contains(sniBody, "- blocked.example => tcp: connection reset") ||
		!strings.Contains(sniBody, "Timing:   tcp 8 ms") {
		t.Fatalf("detail modal missing SNI block cause or TCP timing:\n%s", sniBody)
	}

	extItem := fullcheck.WebhostItemDto{
		Group:  "Extended",
		Port:   443,
		Sni:    "ext.example",
		TcpMs:  new(int64(6)),
		TlsMs:  new(int64(14)),
		HttpMs: new(int64(21)),
		Http:   &fullcheck.WebhostHttpDto{Proto: "HTTP/2.0", Status: 200, AltSvc: "h3"},
		Tls: &fullcheck.WebhostTlsDto{
			V:                "1.3",
			NotBefore:        "2026-01-01T00:00:00Z",
			NotAfter:         "2028-01-01T00:00:00Z",
			Fingerprint:      "abcd",
			Chain:            []string{"ext.example", "Example CA"},
			SelfSigned:       true,
			HostnameMismatch: true,
			Cn:               "ext.example",
		},
	}
	extBody := ansi.Strip(formatWebhostDetail(extItem))
	for _, want := range []string{
		"HTTP/2.0 200 · alt-svc h3",
		"Timing:   tcp 6 ms · tls 14 ms · http 21 ms",
		"Cert:     ⚠️ self-signed · hostname mismatch",
		"Period:   2026-01-01 .. 2028-01-01",
		"SHA-256:  abcd",
		"Chain (2 pcs.):",
	} {
		if !strings.Contains(extBody, want) {
			t.Fatalf("imported detail missing %q:\n%s", want, extBody)
		}
	}

	sibItem := fullcheck.WebhostItemDto{
		Group: "Sib",
		Siberian: fullcheck.StatusDto{
			Code:   "DETECTED",
			Reason: "INETUTIL_ERR_TLS_HANDSHAKE_TIMEOUT",
		},
	}
	if body := ansi.Strip(formatWebhostDetail(sibItem)); !strings.Contains(body, "One or more TLS handshakes in the parallel series timed out (possible filtering).") {
		t.Fatalf("imported Siberian detail missing explanation:\n%s", body)
	}

	untrustedItem := fullcheck.WebhostItemDto{
		Group: "Untrusted",
		Tls: &fullcheck.WebhostTlsDto{
			V:         "1.3",
			NotBefore: "2026-01-01T00:00:00Z",
			NotAfter:  "2028-01-01T00:00:00Z",
			Untrusted: true,
		},
	}
	if body := ansi.Strip(formatWebhostDetail(untrustedItem)); !strings.Contains(body, "Cert:     ⚠️ untrusted") {
		t.Fatalf("imported untrusted detail missing warning:\n%s", body)
	}

	uncheckedItem := fullcheck.WebhostItemDto{
		Group: "Unchecked",
		Tls: &fullcheck.WebhostTlsDto{
			V:                 "1.3",
			Issuer:            "Let's Encrypt",
			NotBefore:         "2026-01-01T00:00:00Z",
			NotAfter:          "2028-01-01T00:00:00Z",
			Fingerprint:       "abcd",
			HostnameUnchecked: true,
		},
	}
	if body := ansi.Strip(formatWebhostDetail(uncheckedItem)); !strings.Contains(body, "Cert:     ✅ valid (no hostname check)") {
		t.Fatalf("imported unchecked detail missing status:\n%s", body)
	}
}

func TestImportPreservesDnsSectionStatuses(t *testing.T) {
	report := &fullcheck.ReportDto{
		Version: 1,
		Dns: &fullcheck.DnsDto{
			Plain: &fullcheck.DnsReportDto{
				Status: fullcheck.StatusDto{Code: "CANCELED", Reason: "CANCELED", Msg: "Canceled"},
			},
			Doh: &fullcheck.DnsReportDto{
				Status: fullcheck.StatusDto{Code: "INTERNAL_ERR", Reason: "UNKNOWN", Msg: "doh section boom"},
			},
		},
	}
	model := openReportScreen(t, NewReportMenu(report, ""), checkmenu.DnsTitle).(*dnsModel)
	view := ansi.Strip(model.View())
	if !strings.Contains(view, "⚠️ plain: canceled") || !strings.Contains(view, "⚠️ doh: doh section boom") {
		t.Fatalf("DNS section statuses missing from imported view:\n%s", view)
	}
}
