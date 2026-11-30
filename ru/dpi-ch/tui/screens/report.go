package screens

import (
	"context"
	"maps"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/whoami"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/checkmenu"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

const unknownResultText = "⚠️ Unknown"

func NewReportMenu(report *fullcheck.ReportDto, file string) *Menu {
	menu := &Menu{header: "Results from: " + primitives.TerminalText(file)}
	if result := report.Whoami; result != nil {
		menu.items = append(menu.items, reportItem(checkmenu.WhoamiTitle, func() Screen {
			return &whoamiModel{
				result: whoami.Result{
					IpInfoStrings: inetlookup.IpInfoStrings{
						Ip: result.Ip, Subnet: result.Subnet, Asn: result.Asn, Org: result.Org, Location: result.Location,
					},
					Ttlb: time.Duration(result.TtlbMs) * time.Millisecond,
				},
				err: fullcheck.ErrorFromStatus(result.Status),
			}
		}))
	}
	if result := report.CidrWhitelist; result != nil {
		menu.items = append(menu.items, reportItem(checkmenu.CidrWhitelistTitle, func() Screen {
			return &cidrwhitelistModel{err: fullcheck.ErrorFromStatus(result.Status)}
		}))
	}
	for _, name := range slices.Sorted(maps.Keys(report.Webhost)) {
		menu.items = append(menu.items, reportItem(name, func() Screen {
			return reportWebhost(report.Webhost[name])
		}))
	}
	if report.Dns.HasResults() {
		menu.items = append(menu.items, reportItem(checkmenu.DnsTitle, func() Screen { return reportDns(report.Dns, report.Whoami) }))
	}
	return menu
}

func reportItem(name string, view func() Screen) menuItem {
	return menuItem{name: name, featured: true, open: func(context.Context) (Screen, tea.Cmd) {
		return view(), nil
	}}
}

func reportWebhost(section fullcheck.WebhostDto) *webhostModel {
	model := newWebhostModel()
	model.applyItems(section.Items)
	model.farmTimeout = section.FarmTimeout
	if section.Status != nil {
		model.err = fullcheck.ErrorFromStatus(*section.Status)
	}
	return model
}

func reportDns(result *fullcheck.DnsDto, whoami *fullcheck.WhoamiDto) *dnsModel {
	model := newDnsModel()
	model.showSystem = result.System != nil
	model.showProviders = result.Plain != nil || result.Doh != nil
	model.showLeak = result.Leak != nil
	if result.System != nil {
		if result.System.Status.Code != "" || result.System.Status.Reason != "" {
			model.systemErr = fullcheck.ErrorFromStatus(result.System.Status)
		}
		model.systemCell = reportDnsCell(result.System.Statuses)
	}
	applySection := func(section *fullcheck.DnsReportDto, errDst *error, set func(*dnsVerdictModel, *dnsProviderCell)) {
		if section == nil {
			return
		}
		if section.Status.Code != "" || section.Status.Reason != "" {
			*errDst = fullcheck.ErrorFromStatus(section.Status)
		}
		for name, statuses := range section.Providers {
			verdict := model.providerRows[name]
			set(&verdict, reportDnsCell(statuses))
			model.providerRows[name] = verdict
		}
	}
	applySection(result.Plain, &model.plainErr, func(v *dnsVerdictModel, c *dnsProviderCell) { v.plain = c })
	applySection(result.Doh, &model.dohErr, func(v *dnsVerdictModel, c *dnsProviderCell) { v.doh = c })
	model.updateProviderTable()
	if result.Leak != nil {
		model.leakErr = fullcheck.ErrorFromStatus(result.Leak.Status)
		model.leakVerdict = result.Leak.Verdict
		if model.leakVerdict == nil && whoami != nil && (whoami.Location != "" || whoami.Asn != "") {
			model.leakExit = &inetlookup.IpInfoStrings{
				Ip: whoami.Ip, Subnet: whoami.Subnet, Asn: whoami.Asn, Org: whoami.Org, Location: whoami.Location,
			}
		}
		model.applyLeakItems(result.Leak.Items)
	}
	model.focusPopulatedTable()
	return model
}

func reportDnsCell(statuses []fullcheck.StatusDto) *dnsProviderCell {
	cell := &dnsProviderCell{errs: reportDnsErrors(statuses)}
	for _, status := range statuses {
		if len(status.Details) == 0 {
			continue
		}
		err := fullcheck.ErrorFromStatus(status)
		for _, d := range status.Details {
			cell.findings = append(cell.findings, dns.Finding{Err: err, Endpoint: d.Endpoint, Detail: d.Detail})
		}
	}
	return cell
}

func reportDnsErrors(statuses []fullcheck.StatusDto) []error {
	if len(statuses) == 0 {
		return []error{fullcheck.ErrUnknownReason}
	}
	errs := make([]error, 0, len(statuses))
	for _, status := range statuses {
		errs = append(errs, fullcheck.ErrorFromStatus(status))
	}
	return dns.NormalizeErrors(errs...)
}

func resultErrorText(err error, fallback string) string {
	if err == fullcheck.ErrUnknownReason {
		return unknownResultText
	}
	return fallback
}

func formatLocationFlag(raw string) string {
	loc := primitives.TerminalText(raw)
	if loc == "" {
		return ""
	}
	if flag := primitives.CountryIsoToFlagEmoji(loc); flag != "" {
		return flag + " " + loc
	}
	return loc
}

func formatResultIp(ip string, kind inetutil.IpKind) string {
	switch kind {
	case inetutil.IpLoopback:
		return ip + primitives.DotChar + "Loopback"
	case inetutil.IpPrivate:
		return ip + primitives.DotChar + "Private network"
	case inetutil.IpLinkLocal:
		return ip + primitives.DotChar + "Link-local"
	case inetutil.IpShared:
		return ip + primitives.DotChar + "Shared address (CGNAT)"
	case inetutil.IpUnspecified:
		return ip + primitives.DotChar + "Unspecified"
	default:
		return ip
	}
}
