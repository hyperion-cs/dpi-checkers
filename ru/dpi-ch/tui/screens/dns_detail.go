package screens

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

var dnsErrorMeta = [...]dnsErrorMetaEntry{
	{inetlookup.ErrUnavailable, "IP metadata unavailable", "", "Network metadata could not be loaded. Other available results are shown.", true},
	{dns.ErrProviderHijacking, "provider hijacking", "", "The DNS identity probe resolved outside the expected network for this provider.", true},
	{dns.ErrResolveSpoofing, "response spoofing", "", "A DNS response contained addresses outside the expected networks for the test name.", true},
	{dns.ErrNxdomainSpoofing, "nxdomain spoofing", "", "The resolver reported that a known test name did not exist.", true},
	{dns.ErrDohBootstrapSpoofing, "bootstrap spoofing", "", "The DoH endpoint resolved outside its expected networks before the HTTPS probe.", true},
	{dns.ErrDohBootstrapEmpty, "empty bootstrap", "⚠️ ", "The DoH endpoint name did not resolve to any addresses for the HTTPS probe.", false},
	{dns.ErrDohInsecure, "invalid https certificate", "", "The resolver's HTTPS certificate could not be verified.", true},
	{dns.ErrDohNon2xxResp, "non-2xx response", "⚠️ ", "The DoH server returned an HTTP status outside the success range.", false},
	{dns.ErrProviderTimeout, "timeout", "", "The provider did not finish responding before the check's deadline.", true},
	{dns.ErrLeakPossible, "Possible DNS leak", "", "Traffic exits outside RU, while DNS queries go to Russian resolvers. If your traffic is routed through a tunnel or proxy, this likely indicates a DNS leak; Russian resolvers are also subject to filtering and spoofing by a censor.", true},
	{dns.ErrLeakPossiblePartial, "Possible DNS leak (partial)", "", "Traffic exits outside RU, while some DNS queries still go to Russian resolvers. This often indicates a partial DNS leak; Russian resolvers are also subject to filtering and spoofing by a censor.", true},
	{dns.ErrLeakIspRu, "ISP DNS (RU)", "", "DNS queries use your Russian ISP's resolvers. ISP DNS resolvers in RU are subject to filtering and response spoofing by a censor.", true},
	{dns.ErrLeakIspRuMixed, "ISP DNS (RU, mixed)", "", "Some DNS queries use your Russian ISP's resolvers while others go outside RU. ISP resolvers in RU are subject to filtering and spoofing by a censor.", true},
	{dns.ErrLeakMixed, "Mixed DNS (RU / non-RU)", "⚠️ ", "DNS queries are split between RU and non-RU resolvers (for example due to a secondary DNS server or unproxied IPv6 DNS). The RU portion is subject to filtering by a censor.", false},
	{dns.ErrLeakRu, "RU DNS", "⚠️ ", "All discovered DNS resolvers are located in RU. They are subject to DNS filtering and response spoofing by a censor.", false},
	{dns.ErrLeakNonRu, "Non-RU DNS", "", "All discovered DNS resolvers are located outside RU.", false},
	{fullcheck.ErrUnknownReason, "Unknown", "⚠️ ", commonErrorExplanation(fullcheck.ErrUnknownReason), false},
	{context.Canceled, "canceled", "⚠️ ", commonErrorExplanation(context.Canceled), false},
}

type dnsErrorMetaEntry struct {
	err         error
	label       string
	itemPrefix  string
	explanation string
	severe      bool
}

// OpenDetail builds a detail modal closure for the focused System DNS, Leak summary, provider, or leak row.
func (model *dnsModel) OpenDetail() primitives.DetailFunc {
	if model.focus == dnsFocusSystem {
		if model.systemCell == nil {
			return nil
		}
		return func() (primitives.DetailContent, bool) {
			if model.systemCell == nil {
				return primitives.DetailContent{}, false
			}
			return primitives.DetailContent{
				Title: "System DNS (OS default)",
				Body:  strings.Join(formatDnsCellDetail("System", model.systemCell, model.fetching), "\n"),
			}, true
		}
	}
	if model.focus == dnsFocusLeakSummary {
		if model.leakSummaryStatus() == nil {
			return nil
		}
		return func() (primitives.DetailContent, bool) {
			verdict := model.leakSummaryStatus()
			if verdict == nil {
				return primitives.DetailContent{}, false
			}
			return primitives.DetailContent{
				Title: "DNS leak summary",
				Body:  formatDnsLeakSummaryDetail(verdict, model.visibleLeakErr()),
			}, true
		}
	}
	if model.focus == dnsFocusLeak {
		idx := model.leakTable.Cursor()
		if idx < 0 || idx >= len(model.leakItems) {
			return nil
		}
		ip := model.leakItems[idx].Ip
		return func() (primitives.DetailContent, bool) {
			curIdx := slices.IndexFunc(model.leakItems, func(it inetlookup.IpInfoStrings) bool { return it.Ip == ip })
			if curIdx < 0 {
				return primitives.DetailContent{}, false
			}
			item := model.leakItems[curIdx]
			return primitives.DetailContent{
				Title: "DNS resolver" + primitives.DotChar + cmp.Or(primitives.TerminalText(item.Ip), "—"),
				Body:  formatDnsLeakDetail(item, model.visibleLeakErr()),
			}, true
		}
	}

	idx := model.providerTable.Cursor()
	if idx < 0 || idx >= len(model.providerOrder) {
		return nil
	}
	provider := model.providerOrder[idx]
	return func() (primitives.DetailContent, bool) {
		verdict, ok := model.providerRows[provider]
		if !ok {
			return primitives.DetailContent{}, false
		}
		return primitives.DetailContent{
			Title: primitives.TerminalText(provider),
			Body:  formatDnsProviderDetail(verdict, model.fetching),
		}, true
	}
}

// StepDetail moves the focused table cursor by delta rows and returns the updated detail source.
func (model *dnsModel) StepDetail(delta int) primitives.DetailFunc {
	if model.focus == dnsFocusSystem || model.focus == dnsFocusLeakSummary {
		return nil
	}
	tbl := &model.providerTable
	if model.focus == dnsFocusLeak {
		tbl = &model.leakTable
	}
	return stepTableDetail(tbl, delta, model.OpenDetail)
}

func (cell *dnsProviderCell) text(fetching bool) string {
	return cell.format(fetching, true)
}

func (cell *dnsProviderCell) fullText(fetching bool) string {
	return cell.format(fetching, false)
}

func (cell *dnsProviderCell) format(fetching, compact bool) string {
	switch {
	case cell == nil:
		return "⏩ skip"
	case cell.pending && fetching:
		return "⏰ checking..."
	case cell.pending:
		return "⏩ skip"
	case len(cell.errs) == 0:
		return "✅ not detected"
	case dns.OnlyHttpStatus(cell.errs):
		return "✅ not detected *"
	default:
		return formatDnsErrors(cell.errs, compact)
	}
}

func formatDnsLeakSummary(s *fullcheck.StatusDto) string {
	if s == nil {
		return ""
	}
	label := primitives.TerminalText(s.Msg)
	switch s.Code {
	case "DETECTED":
		return "🔴 " + cmp.Or(label, "Detected")
	case "WARNING":
		return "⚠️ " + cmp.Or(label, "Warning")
	case "OK":
		return "🟢 " + cmp.Or(label, "Ok")
	default:
		return cmp.Or(label, unknownResultText)
	}
}

func formatDnsLeakSummaryDetail(s *fullcheck.StatusDto, leakErr error) string {
	lines := []string{"Summary: " + formatDnsLeakSummary(s)}
	err := fullcheck.ErrorFromStatus(*s)
	if entry, ok := lookupDnsErrorMeta(err); ok && entry.explanation != "" {
		lines = append(lines, "  "+primitives.SubtleStyle.Render(entry.explanation))
	}
	for _, d := range s.Details {
		ep, det := primitives.TerminalText(d.Endpoint), primitives.TerminalText(d.Detail)
		switch {
		case ep != "" && det != "":
			lines = append(lines, fmt.Sprintf("  - %s => %s", ep, det))
		case ep != "":
			lines = append(lines, "  - "+ep)
		case det != "":
			lines = append(lines, "  - "+det)
		}
	}
	if warning := dnsSectionWarning("", leakErr); warning != "" {
		lines = append(lines, "", primitives.WarningStyle.Render(warning))
	}
	return strings.Join(lines, "\n")
}

func formatDnsLeakDetail(item inetlookup.IpInfoStrings, leakErr error) string {
	lines := []string{
		"IP:       " + cmp.Or(primitives.TerminalText(formatResultIp(item.Ip, item.IpKind)), "—"),
		"Prefix:   " + cmp.Or(primitives.TerminalText(item.Subnet), "—"),
		"AS:       " + cmp.Or(primitives.TerminalText(item.Asn), "—"),
		"Org:      " + cmp.Or(primitives.TerminalText(item.Org), "—"),
		"Location: " + cmp.Or(formatLocationFlag(item.Location), "—"),
	}
	if warning := dnsSectionWarning("", leakErr); warning != "" {
		lines = append(lines, "", primitives.WarningStyle.Render(warning))
	}
	return strings.Join(lines, "\n")
}

func formatDnsProviderDetail(verdict dnsVerdictModel, fetching bool) string {
	return strings.Join(formatDnsCellDetail("Plain", verdict.plain, fetching), "\n") +
		"\n\n" +
		strings.Join(formatDnsCellDetail("DoH", verdict.doh, fetching), "\n")
}

func formatDnsCellDetail(label string, cell *dnsProviderCell, fetching bool) []string {
	lines := []string{fmt.Sprintf("%-6s %s", label+":", cell.fullText(fetching))}
	if cell == nil {
		return append(lines, "  "+primitives.SubtleStyle.Render("No endpoint configured for this DNS protocol."))
	}
	if cell.pending {
		return lines
	}
	for _, expl := range dnsCellExplanations(cell.errs) {
		lines = append(lines, "  "+primitives.SubtleStyle.Render(expl))
	}
	showTag := hasMultipleDnsFindingErrs(cell.errs, cell.findings)
	type groupedFinding struct {
		err      error
		label    string
		endpoint string
		details  []string
		rank     int
	}
	errRank := func(label string) int {
		if label == "" {
			return len(cell.errs)
		}
		if i := slices.IndexFunc(cell.errs, func(err error) bool {
			l, _ := dnsErrorDesc(err)
			return l == label
		}); i >= 0 {
			return i
		}
		return len(cell.errs)
	}
	var groups []groupedFinding
	for _, f := range cell.findings {
		if primitives.TerminalText(f.Endpoint) == "" && primitives.TerminalText(f.Detail) == "" {
			continue
		}
		label, _ := dnsErrorDesc(f.Err)
		idx := slices.IndexFunc(groups, func(g groupedFinding) bool {
			return g.label == label && g.endpoint == f.Endpoint
		})
		if idx < 0 {
			idx = len(groups)
			groups = append(groups, groupedFinding{
				err:      f.Err,
				label:    label,
				endpoint: f.Endpoint,
				rank:     errRank(label),
			})
		}
		if f.Detail != "" && !slices.Contains(groups[idx].details, f.Detail) {
			groups[idx].details = append(groups[idx].details, f.Detail)
		}
	}
	slices.SortStableFunc(groups, func(a, b groupedFinding) int { return cmp.Compare(a.rank, b.rank) })
	for _, g := range groups {
		text := formatDnsFinding(dns.Finding{
			Err:      g.err,
			Endpoint: g.endpoint,
			Detail:   strings.Join(g.details, ", "),
		})
		if text == "" {
			continue
		}
		if showTag && g.label != "" {
			text = "[" + g.label + "] " + text
		}
		lines = append(lines, "  - "+text)
	}
	return lines
}

func hasMultipleDnsFindingErrs(errs []error, findings []dns.Finding) bool {
	var first string
	seenNew := func(err error) bool {
		if err == nil {
			return false
		}
		label, _ := dnsErrorDesc(err)
		if label == "" {
			return false
		}
		if first == "" {
			first = label
			return false
		}
		return label != first
	}
	return slices.ContainsFunc(errs, seenNew) || slices.ContainsFunc(findings, func(f dns.Finding) bool { return seenNew(f.Err) })
}

func formatDnsFinding(f dns.Finding) string {
	endpoint, detail := primitives.TerminalText(f.Endpoint), primitives.TerminalText(f.Detail)
	if endpoint == "" && detail == "" {
		return ""
	}
	if detail == "" {
		return endpoint
	}
	switch {
	case errors.Is(f.Err, dns.ErrProviderHijacking):
		detail = "hijacked by " + detail
	case errors.Is(f.Err, dns.ErrDohBootstrapSpoofing):
		detail = "resolved to " + detail
	case errors.Is(f.Err, dns.ErrNxdomainSpoofing):
		detail = "NXDOMAIN for " + detail
	}
	if endpoint != "" {
		return endpoint + " => " + detail
	}
	return detail
}

func lookupDnsErrorMeta(err error) (dnsErrorMetaEntry, bool) {
	for _, entry := range dnsErrorMeta {
		if errors.Is(err, entry.err) {
			return entry, true
		}
	}
	return dnsErrorMetaEntry{}, false
}

func dnsCellExplanations(errs []error) []string {
	var out []string
	for _, err := range errs {
		expl := commonErrorExplanation(err)
		if entry, ok := lookupDnsErrorMeta(err); ok && entry.explanation != "" {
			expl = entry.explanation
		}
		if expl != "" && !slices.Contains(out, expl) {
			out = append(out, expl)
		}
	}
	return out
}

func dnsErrorDesc(err error) (label, itemPrefix string) {
	if err == nil {
		return "", ""
	}
	if entry, ok := lookupDnsErrorMeta(err); ok {
		return entry.label, entry.itemPrefix
	}
	switch {
	case errors.Is(err, inetutil.ErrLocalInterface):
		return primitives.TerminalText(err.Error()), "⚠️ "
	case inetutil.IsKnownErr(err):
		return err.Error(), "❗️ "
	default:
		if _, ok := errors.AsType[*net.DNSError](err); ok {
			return "lookup error", "⚠️ "
		}
		return "internal error", "⚠️ "
	}
}

func formatDnsErrors(errs []error, compact bool) string {
	var prefix string
	if len(errs) > 0 {
		if entry, ok := lookupDnsErrorMeta(errs[0]); ok && entry.severe {
			prefix = "❗️"
		}
	}
	var unique []string
	for _, err := range errs {
		label, itemPrefix := dnsErrorDesc(err)
		if item := itemPrefix + label; !slices.Contains(unique, item) {
			unique = append(unique, item)
		}
	}
	if !compact {
		return prefix + strings.Join(unique, ", ")
	}
	switch len(unique) {
	case 0:
		return ""
	case 1:
		return prefix + unique[0]
	default:
		return fmt.Sprintf("%s%s [+%d]", prefix, unique[0], len(unique)-1)
	}
}
