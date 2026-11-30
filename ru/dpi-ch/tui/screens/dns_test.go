package screens

import (
	"errors"
	"net"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

func TestDnsProviderTimeoutVerdict(t *testing.T) {
	for _, tt := range []struct {
		errs []error
		want string
	}{
		{nil, "✅ not detected"},
		{[]error{dns.ErrDohNon2xxResp}, "✅ not detected *"},
		{[]error{dns.ErrProviderTimeout}, "❗️timeout"},
		{[]error{dns.ErrResolveSpoofing, dns.ErrProviderTimeout}, "❗️response spoofing [+1]"},
		{dns.NormalizeErrors(dns.ErrProviderTimeout, &net.DNSError{Name: "first.example"},
			&net.DNSError{Name: "second.example"}), "❗️timeout [+1]"},
	} {
		if got := (&dnsProviderCell{errs: tt.errs}).text(false); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func TestDnsCompletionClearsPendingVerdicts(t *testing.T) {
	model := newDnsModel()
	model.fetching = true
	verdict := []error{dns.ErrResolveSpoofing, dns.ErrProviderTimeout}
	model.initProviders([]string{"example resolver", "plain only"}, []string{"example resolver"})
	if got := model.providerTable.Rows()[1][2]; got != "⏩ skip" {
		t.Fatalf("unconfigured DoH shows %q", got)
	}
	model.processProvider(dnsProviderMsg{result: dns.ProviderResult{Provider: "example resolver", Errs: verdict}})
	if !slices.Equal(model.providerRows["example resolver"].plain.errs, verdict) {
		t.Fatal("live DNS model replaced its original verdict")
	}
	if got := model.progress; got != "[example resolver] plain: ❗️response spoofing [+1]" {
		t.Fatalf("progress did not update with the verdict: %q", got)
	}
	if !strings.Contains(model.providerTable.Rows()[0][2], "checking") {
		t.Fatal("missing provider result was not pending")
	}
	cmd := model.Update(dnsProducerDoneMsg{})
	if model.fetching || cmd != nil || model.providerTable.Rows()[0][2] != "⏩ skip" {
		t.Fatal("completed DNS table still shows a pending check")
	}
}

func TestDnsLeakKeepsPartialResults(t *testing.T) {
	model := newDnsModel()
	model.fetching = true
	model.Update(dnsLeakMsg{})
	transientErr := errors.New("dns: leak lookup failed")
	model.Update(dnsLeakMsg{Err: transientErr})
	model.Update(dnsLeakMsg{Items: []inetlookup.IpInfoStrings{{Ip: "192.168.1.1", IpKind: inetutil.IpPrivate}}})
	model.Update(dnsLeakMsg{Items: []inetlookup.IpInfoStrings{{Ip: "192.168.1.1"}}})
	model.Update(dnsProducerDoneMsg{})
	if model.leakTable.Cursor() != 0 || len(model.leakTable.Rows()) != 1 {
		t.Fatal("first leak result was not selected")
	}
	if got := model.leakTable.Rows()[0][0]; got != "192.168.1.1 · Private network" {
		t.Fatalf("later partial observation replaced the address kind: %q", got)
	}
	if stripped := ansi.Strip(model.View()); strings.Contains(stripped, transientErr.Error()) {
		t.Fatalf("transient attempt error must be hidden once resolvers are found:\n%s", stripped)
	}

	// Persistent errors remain visible when resolvers are found and are not overwritten by transient errors.
	model.Update(dnsLeakMsg{Err: inetlookup.ErrUnavailable})
	model.Update(dnsLeakMsg{Err: errors.New("later transient error")})
	if model.leakErr != inetlookup.ErrUnavailable {
		t.Fatalf("leakErr = %v, want %v", model.leakErr, inetlookup.ErrUnavailable)
	}
	if stripped := ansi.Strip(model.View()); !strings.Contains(stripped, "⚠️ "+inetlookup.ErrUnavailable.Error()) {
		t.Fatalf("persistent leak error missing from view:\n%s", stripped)
	}
}

func TestDnsLeakWrapsErrorWhenAllAttemptsFail(t *testing.T) {
	model := newDnsModel()
	model.showProviders = false
	model.fetching = true
	model.Update(dnsLeakMsg{
		Err: errors.New(`Get "https://vjym3ees1iyc.dns4.browserleaks.net": dial tcp: lookup vjym3ees1iyc.dns4.browserleaks.net: no such host`),
	})
	model.Update(dnsProducerDoneMsg{})
	view := ansi.Strip(model.View())
	if !strings.Contains(view, "browserleaks.net") || !strings.Contains(view, "no such") {
		t.Fatalf("expected error text when all leak attempts failed:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if w := lipgloss.Width(line); w > 54 {
			t.Fatalf("leak fallback line exceeds wrapped width (%d > 54): %q\n%s", w, line, view)
		}
	}
}

func TestDnsDetailShowsProviderFindingsLiveUpdatesAndLeak(t *testing.T) {
	model := newDnsModel()
	model.fetching = true
	model.initProviders([]string{"Alpha\x1b[31mDNS"}, []string{"Alpha\x1b[31mDNS"})
	model.processProvider(dnsProviderMsg{
		result: dns.ProviderResult{
			Provider: "Alpha\x1b[31mDNS",
			Errs:     []error{dns.ErrProviderHijacking},
			Findings: []dns.Finding{{
				Err:      dns.ErrProviderHijacking,
				Endpoint: "1.1.1.1:53",
				Detail:   "AS12389, ISP (198.51.100.1)",
			}},
		},
	})

	detailFn := model.OpenDetail()
	if detailFn == nil {
		t.Fatal("expected provider OpenDetail closure")
	}
	before, ok := detailFn()
	if !ok {
		t.Fatal("expected open provider detail")
	}
	if strings.Contains(before.Title, "\x1b[31m") || before.Title != "AlphaDNS" {
		t.Fatalf("title not sanitized: %q", before.Title)
	}
	strippedBefore := ansi.Strip(before.Body)
	if !strings.Contains(strippedBefore, "1.1.1.1:53 => hijacked by AS12389, ISP (198.51.100.1)") {
		t.Fatalf("missing plain hijacking finding:\n%s", strippedBefore)
	}
	if !strings.Contains(strippedBefore, "DoH:   ⏰ checking...") {
		t.Fatalf("missing pending DoH state:\n%s", strippedBefore)
	}

	// Simulate DoH completing while modal stays open: closure should refresh live.
	model.fetching = false
	model.processProvider(dnsProviderMsg{
		doh: true,
		result: dns.ProviderResult{
			Provider: "Alpha\x1b[31mDNS",
			Errs:     []error{dns.ErrDohNon2xxResp},
			Findings: []dns.Finding{{
				Err:      dns.ErrDohNon2xxResp,
				Endpoint: "dns.alpha.example",
				Detail:   "http status 403 Forbidden",
			}},
		},
	})
	after, ok := detailFn()
	if !ok {
		t.Fatal("expected refreshed provider detail")
	}
	strippedAfter := ansi.Strip(after.Body)
	if !strings.Contains(strippedAfter, "DoH:   ✅ not detected *") ||
		!strings.Contains(strippedAfter, "dns.alpha.example => http status 403 Forbidden") {
		t.Fatalf("modal did not reflect DoH completion:\n%s", strippedAfter)
	}

	// Now focus leak table and verify leak row detail.
	model.applyLeakItems([]inetlookup.IpInfoStrings{{
		Ip:       "192.0.2.5",
		IpKind:   inetutil.IpPrivate,
		Subnet:   "192.0.2.0/24",
		Asn:      "AS64496",
		Org:      "Local Resolver",
		Location: "ZZ",
	}})
	// First verify transient leak errors stay hidden in row modal when items exist.
	model.leakErr = errors.New("partial leak warning")
	model.setFocus(dnsFocusLeak)
	leakFn := model.OpenDetail()
	if leakFn == nil {
		t.Fatal("expected leak OpenDetail closure")
	}
	transientContent, ok := leakFn()
	if !ok {
		t.Fatal("expected leak detail content")
	}
	if strings.Contains(ansi.Strip(transientContent.Body), "partial leak warning") {
		t.Fatalf("transient leak error leaked into row detail:\n%s", ansi.Strip(transientContent.Body))
	}

	// Persistent leak errors are shown in the leak row modal.
	model.leakErr = inetlookup.ErrUnavailable
	leakContent, ok := leakFn()
	if !ok {
		t.Fatal("expected leak detail content")
	}
	leakBody := ansi.Strip(leakContent.Body)
	for _, want := range []string{
		"192.0.2.5 · Private network",
		"192.0.2.0/24",
		"AS64496",
		"Local Resolver",
		inetlookup.ErrUnavailable.Error(),
	} {
		if !strings.Contains(leakBody, want) {
			t.Errorf("leak detail missing %q:\n%s", want, leakBody)
		}
	}
}

func TestDnsTableHelpDoesNotExpandBorder(t *testing.T) {
	model := newDnsModel()
	model.initProviders([]string{"AdGuard DNS", "Yandex DNS"}, []string{"AdGuard DNS"})
	model.applyLeakItems([]inetlookup.IpInfoStrings{{Ip: "1.1.1.1", Location: "US"}})

	for _, tbl := range []struct {
		name string
		wIn  int
		wOut int
	}{
		{"providerTable", lipgloss.Width(model.providerTable.View()), lipgloss.Width(dnsTableView(model.providerTable))},
		{"leakTable", lipgloss.Width(model.leakTable.View()), lipgloss.Width(dnsTableView(model.leakTable))},
	} {
		if tbl.wOut != tbl.wIn+2 {
			t.Errorf("%s outer width = %d, want table width + 2 = %d", tbl.name, tbl.wOut, tbl.wIn+2)
		}
	}
}

func TestDnsDetailTagsOnlyMixedErrorCategories(t *testing.T) {
	model := newDnsModel()
	dnsErr1 := &net.DNSError{Err: "i/o timeout", Name: "test.example"}
	dnsErr2 := &net.DNSError{Err: "i/o timeout", Name: "other.example"}
	model.initProviders([]string{"OpenDNS", "MixedDNS"}, nil)
	model.processProvider(dnsProviderMsg{
		result: dns.ProviderResult{
			Provider: "OpenDNS",
			Errs:     []error{dnsErr1, dnsErr2},
			Findings: []dns.Finding{
				{Err: dnsErr1, Endpoint: "208.67.222.222:53", Detail: "i/o timeout"},
				{Err: dnsErr2, Endpoint: "208.67.220.220:53", Detail: "i/o timeout"},
				{Err: dnsErr2, Endpoint: "208.67.220.220:53", Detail: "i/o timeout"},
			},
		},
	})
	model.processProvider(dnsProviderMsg{
		result: dns.ProviderResult{
			Provider: "MixedDNS",
			Errs:     []error{dns.ErrProviderHijacking, dnsErr1},
			Findings: []dns.Finding{
				{Err: dns.ErrProviderHijacking, Endpoint: "8.8.8.8:53", Detail: "AS12389"},
				{Err: dnsErr1, Endpoint: "8.8.4.4:53", Detail: "i/o timeout"},
			},
		},
	})

	// Cursor 0 is MixedDNS, cursor 1 is OpenDNS.
	model.providerTable.SetCursor(1)
	openContent, ok := model.OpenDetail()()
	if !ok {
		t.Fatal("expected OpenDNS detail")
	}
	openBody := ansi.Strip(openContent.Body)
	if strings.Contains(openBody, "[⚠️ lookup error]") || strings.Contains(openBody, "[lookup error]") {
		t.Fatalf("redundant tag shown when all findings share lookup error:\n%s", openBody)
	}
	if strings.Count(openBody, "208.67.220.220:53 => i/o timeout") != 1 {
		t.Fatalf("duplicate finding line was not deduplicated:\n%s", openBody)
	}

	model.providerTable.SetCursor(0)
	if cell := model.providerTable.Rows()[0][1]; cell != "❗️provider hijacking [+1]" {
		t.Fatalf("compact table cell = %q, want ❗️provider hijacking [+1]", cell)
	}
	mixedContent, ok := model.OpenDetail()()
	if !ok {
		t.Fatal("expected MixedDNS detail")
	}
	mixedBody := ansi.Strip(mixedContent.Body)
	if !strings.Contains(mixedBody, "Plain: ❗️provider hijacking, ⚠️ lookup error") ||
		!strings.Contains(mixedBody, "[provider hijacking] 8.8.8.8:53 => hijacked by AS12389") ||
		!strings.Contains(mixedBody, "[lookup error] 8.8.4.4:53 => i/o timeout") {
		t.Fatalf("missing full verdict list or mixed-verdict tags:\n%s", mixedBody)
	}
}

func TestDnsSummaryPrioritizesSevereErrorOverWarning(t *testing.T) {
	model := newDnsModel()
	errs := dns.NormalizeErrors(dns.ErrDohNon2xxResp, inetutil.ErrTlsHandshakeTimeout)
	model.initProviders(nil, []string{"Comss.one DNS"})
	model.processProvider(dnsProviderMsg{
		doh: true,
		result: dns.ProviderResult{
			Provider: "Comss.one DNS",
			Errs:     errs,
			Findings: []dns.Finding{
				{Err: dns.ErrDohNon2xxResp, Endpoint: "dns.comss.one (45.8.146.108)"},
				{Err: inetutil.ErrTlsHandshakeTimeout, Endpoint: "dns.comss.one (45.8.146.110)"},
			},
		},
	})

	if got := model.providerTable.Rows()[0][2]; got != "❗️ tls: handshake timeout [+1]" {
		t.Fatalf("summary cell = %q, want severe TLS error prioritized over non-2xx warning", got)
	}
	content, ok := model.OpenDetail()()
	if !ok {
		t.Fatal("expected Comss.one DNS detail")
	}
	body := ansi.Strip(content.Body)
	if !strings.Contains(body, "DoH:   ❗️ tls: handshake timeout, ⚠️ non-2xx response") {
		t.Fatalf("detail modal did not preserve distinct severity icons:\n%s", body)
	}
}

func TestDnsCancelMarksPendingProvidersCanceled(t *testing.T) {
	model := newDnsModel()
	model.fetching = true
	model.initProviders([]string{"DoneDNS", "PendingDNS"}, []string{"PendingDNS"})
	model.processProvider(dnsProviderMsg{result: dns.ProviderResult{Provider: "DoneDNS"}})

	if !model.CanCancel() {
		t.Fatal("fetching dns model should be cancelable")
	}
	model.MarkCanceling()
	if model.CanCancel() || !strings.Contains(ansi.Strip(model.View()), "canceling...") {
		t.Fatalf("expected canceling... view:\n%s", ansi.Strip(model.View()))
	}
	model.Update(dnsProducerDoneMsg{})
	if model.fetching || model.canceling || model.CanCancel() {
		t.Fatal("dns stayed fetching/canceling after done")
	}
	// Rows sorted: DoneDNS (0), PendingDNS (1).
	if got := model.providerTable.Rows()[0][1]; got != "✅ not detected" {
		t.Fatalf("DoneDNS plain = %q, want ✅ not detected", got)
	}
	if got := model.providerTable.Rows()[1][1]; got != "⚠️ canceled" {
		t.Fatalf("PendingDNS plain = %q, want ⚠️ canceled", got)
	}
	if got := model.providerTable.Rows()[1][2]; got != "⚠️ canceled" {
		t.Fatalf("PendingDNS doh = %q, want ⚠️ canceled", got)
	}
	if !strings.Contains(ansi.Strip(model.View()), "⚠️ canceled") {
		t.Fatalf("expected ⚠️ canceled status line:\n%s", ansi.Strip(model.View()))
	}

	emptyLeak := newDnsModel()
	emptyLeak.fetching = true
	emptyLeak.MarkCanceling()
	emptyLeak.Update(dnsProducerDoneMsg{})
	if view := ansi.Strip(emptyLeak.View()); strings.Contains(view, "No DNS resolver results") {
		t.Fatalf("canceled empty leak showed wrong fallback:\n%s", view)
	}
}

func TestDnsLeakModalRefreshesAndKeepsCursor(t *testing.T) {
	model := newDnsModel()
	model.fetching = true
	model.applyLeakItems([]inetlookup.IpInfoStrings{{Ip: "198.51.100.2"}})
	model.setFocus(dnsFocusLeak)
	detailFn := model.OpenDetail()
	if detailFn == nil {
		t.Fatal("expected leak detail closure")
	}
	model.applyLeakItems([]inetlookup.IpInfoStrings{{Ip: "192.0.2.1"}, {Ip: "198.51.100.2", Org: "Updated Org"}})
	if cur := model.leakTable.Cursor(); cur != 1 {
		t.Fatalf("leak cursor = %d, want 1 after prepending IP", cur)
	}
	model.leakErr = inetlookup.ErrUnavailable
	content, ok := detailFn()
	if !ok {
		t.Fatal("expected refreshed leak modal")
	}
	if body := ansi.Strip(content.Body); !strings.Contains(body, "Updated Org") || !strings.Contains(body, inetlookup.ErrUnavailable.Error()) {
		t.Fatalf("leak modal returned stale snapshot:\n%s", body)
	}
}

func TestDnsDetailSortsAndMergesInterleavedFindings(t *testing.T) {
	model := newDnsModel()
	timeoutErr := &net.DNSError{Err: "i/o timeout", Name: "www.youtube.com"}
	errs := dns.NormalizeErrors(dns.ErrProviderHijacking, dns.ErrNxdomainSpoofing, timeoutErr)
	model.initProviders([]string{"Google"}, nil)
	model.processProvider(dnsProviderMsg{
		result: dns.ProviderResult{
			Provider: "Google",
			Errs:     errs,
			Findings: []dns.Finding{
				{Err: dns.ErrProviderHijacking, Endpoint: "8.8.8.8:53", Detail: "194.226.75.81 (AS43832; MSK-IX)"},
				{Err: dns.ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.youtube.com"},
				{Err: timeoutErr, Endpoint: "8.8.4.4:53", Detail: "i/o timeout"},
				{Err: dns.ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.facebook.com"},
				{Err: dns.ErrNxdomainSpoofing, Endpoint: "8.8.8.8:53", Detail: "www.instagram.com"},
			},
		},
	})

	content, ok := model.OpenDetail()()
	if !ok {
		t.Fatal("expected Google detail")
	}
	body := ansi.Strip(content.Body)
	hijackLine := "- [provider hijacking] 8.8.8.8:53 => hijacked by 194.226.75.81 (AS43832; MSK-IX)"
	nxLine := "- [nxdomain spoofing] 8.8.8.8:53 => NXDOMAIN for www.youtube.com, www.facebook.com, www.instagram.com"
	lookupLine := "- [lookup error] 8.8.4.4:53 => i/o timeout"
	pHijack, pNx, pLookup := strings.Index(body, hijackLine), strings.Index(body, nxLine), strings.Index(body, lookupLine)
	if pHijack < 0 || pNx < 0 || pLookup < 0 || !(pHijack < pNx && pNx < pLookup) {
		t.Fatalf("findings not ordered/merged as expected (%d, %d, %d):\n%s", pHijack, pNx, pLookup, body)
	}
}

func TestDnsSystemResolverRenderFocusAndDetail(t *testing.T) {
	model := newDnsModel()
	model.fetching = true
	model.Update(dnsProducerStartedMsg{checkSystem: true, plain: []string{"Cloudflare DNS"}, doh: []string{"Cloudflare DNS"}})
	model.Update(dnsSystemMsg{
		Provider: "System",
		Errs:     []error{dns.ErrResolveSpoofing},
		Findings: []dns.Finding{{
			Err:      dns.ErrResolveSpoofing,
			Endpoint: "system",
			Detail:   "www.instagram.com -> 127.0.0.2 (loopback)",
		}},
	})
	model.Update(dnsProviderMsg{result: dns.ProviderResult{Provider: "Cloudflare DNS"}})
	model.Update(dnsProviderMsg{doh: true, result: dns.ProviderResult{Provider: "Cloudflare DNS"}})
	model.Update(dnsLeakMsg{Items: []inetlookup.IpInfoStrings{{Ip: "198.51.100.1", Asn: "AS12345", Location: "RU"}}})
	model.Update(dnsLeakExitMsg{info: &inetlookup.IpInfoStrings{Asn: "AS24940", Org: "Hetzner", Location: "DE"}})
	model.Update(dnsProducerDoneMsg{})

	view := ansi.Strip(model.View())
	provIdx := strings.Index(view, "> DNS resolvers censorship")
	leakHdrIdx := strings.Index(view, "> Current DNS resolver hijacking test")
	sysIdx := strings.Index(view, "System DNS (OS default): ❗️response spoofing")
	sumIdx := strings.Index(view, "Summary: 🔴 Possible DNS leak")
	if provIdx < 0 || leakHdrIdx < 0 || sysIdx < 0 || sumIdx < 0 || provIdx > sysIdx || leakHdrIdx > sumIdx {
		t.Fatalf("unexpected symmetrical 2x2 layout:\n%s", view)
	}

	// Arrow up from cursor 0 moves focus to System DNS; enter opens its details.
	model.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if model.focus != dnsFocusSystem || model.providerTable.Focused() || model.leakTable.Focused() {
		t.Fatalf("expected System DNS focused after Up from row 0: focus=%v plain=%v leak=%v",
			model.focus, model.providerTable.Focused(), model.leakTable.Focused())
	}
	if !strings.Contains(model.View(), primitives.ActiveRowStyle.Render("System DNS (OS default): ❗️response spoofing")) {
		t.Fatalf("expected ActiveRowStyle highlight on focused System DNS row:\n%s", model.View())
	}
	if model.StepDetail(1) != nil {
		t.Fatal("expected StepDetail(1) to return nil when System DNS is focused")
	}
	detailFn := model.OpenDetail()
	if detailFn == nil {
		t.Fatal("expected System DNS OpenDetail closure")
	}
	content, ok := detailFn()
	if !ok || content.Title != "System DNS (OS default)" {
		t.Fatalf("unexpected System DNS detail: ok=%v title=%q", ok, content.Title)
	}
	if body := ansi.Strip(content.Body); !strings.Contains(body, "system => www.instagram.com -> 127.0.0.2 (loopback)") {
		t.Fatalf("System DNS detail missing finding:\n%s", body)
	}

	// Arrow right from System DNS moves to Leak Summary; Enter opens its details.
	model.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if model.focus != dnsFocusLeakSummary {
		t.Fatalf("expected Leak Summary focused after Right from System DNS, got %v", model.focus)
	}
	if !strings.Contains(model.View(), primitives.ActiveRowStyle.Render("Summary: 🔴 Possible DNS leak")) {
		t.Fatalf("expected ActiveRowStyle highlight on focused Leak Summary row:\n%s", model.View())
	}
	if model.StepDetail(1) != nil {
		t.Fatal("expected StepDetail(1) to return nil when Leak Summary is focused")
	}
	leakSumFn := model.OpenDetail()
	if leakSumFn == nil {
		t.Fatal("expected Leak Summary OpenDetail closure")
	}
	leakSumContent, ok := leakSumFn()
	if !ok || leakSumContent.Title != "DNS leak summary" {
		t.Fatalf("unexpected Leak Summary detail: ok=%v title=%q", ok, leakSumContent.Title)
	}
	sumBody := ansi.Strip(leakSumContent.Body)
	if !strings.Contains(sumBody, "Summary: 🔴 Possible DNS leak") ||
		!strings.Contains(strings.ToLower(sumBody), "censor") ||
		strings.Contains(strings.ToLower(sumBody), "tspu") ||
		!strings.Contains(sumBody, "Exit network => DE (AS24940; Hetzner)") {
		t.Fatalf("unexpected Leak Summary detail body:\n%s", sumBody)
	}

	// Down moves to leakTable, Up returns to Leak Summary, Left returns to System DNS, Down returns to providerTable.
	model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if model.focus != dnsFocusLeak || !model.leakTable.Focused() {
		t.Fatalf("expected leakTable focused after Down from Leak Summary: focus=%v leak=%v", model.focus, model.leakTable.Focused())
	}
	model.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if model.focus != dnsFocusLeakSummary {
		t.Fatalf("expected Leak Summary focused after Up from leakTable row 0, got %v", model.focus)
	}
	model.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if model.focus != dnsFocusSystem {
		t.Fatalf("expected System DNS focused after Left from Leak Summary, got %v", model.focus)
	}
	model.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if model.focus != dnsFocusProviders || !model.providerTable.Focused() {
		t.Fatalf("expected providerTable focused after Down: focus=%v plain=%v", model.focus, model.providerTable.Focused())
	}
}
