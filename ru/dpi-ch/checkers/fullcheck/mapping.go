package fullcheck

import (
	"cmp"
	"context"
	"errors"
	"net"
	"slices"
	"strings"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/cidrwhitelist"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/whoami"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

// WebhostItem converts a live webhost probe item into its serializable report DTO.
func WebhostItem(o webhost.Item) WebhostItemDto {
	info := inetlookup.IpInfoAsStrings(o.Result.IpInfo)
	dto := WebhostItemDto{
		Group:    o.Group,
		Org:      info.Org,
		AS:       info.Asn,
		Location: info.Location,
		IP:       info.Ip,
		IpKind:   info.IpKind,
		Port:     o.Result.Port,
		Sni:      o.Result.Sni,
		Prefix:   info.Subnet,
		Alive:    webhostAliveStatus(o.Result.Alive, o.Result.Sni, o.Result.SniBlockCause, o.Result.ResolveDetails),
		Tls:      o.Result.Tls,
		Http:     o.Result.Http,
		Tcp1620:  webhostDetectionStatus(webhost.Tcp1620Outcome(o.Result.Tcp1620), o.Result.Tcp1620),
		Siberian: webhostDetectionStatus(webhost.SiberianOutcome(o.Result.Siberian), o.Result.Siberian),
	}
	if o.Result.Http != nil {
		dto.HttpMs = new(o.Result.HttpTime.Milliseconds())
	}
	if o.Result.TcpTime > 0 {
		dto.TcpMs = new(o.Result.TcpTime.Milliseconds())
	}
	if o.Result.TlsTime > 0 {
		dto.TlsMs = new(o.Result.TlsTime.Milliseconds())
	}
	dto.BurstTxKbps, dto.BurstRxKbps = o.Result.Throughput.Kbps()
	return dto
}

func whoamiDto(r whoami.Result, err error) WhoamiDto {
	return WhoamiDto{
		Ip:       r.Ip,
		Subnet:   r.Subnet,
		Asn:      r.Asn,
		Org:      r.Org,
		Location: r.Location,
		TtlbMs:   r.Ttlb.Milliseconds(),
		Status:   checkStatus(err),
	}
}

func cidrWhitelistDto(err error) CidrWhitelistDto {
	if err == nil {
		return CidrWhitelistDto{Status: statusDto(nil, "NOT_DETECTED", "You're NOT under one")}
	}
	if s, ok := knownStatus(err, false); ok && (errors.Is(err, cidrwhitelist.ErrDetected) || errors.Is(err, cidrwhitelist.ErrNoInetAccess) || errors.Is(err, context.Canceled)) {
		return CidrWhitelistDto{Status: s}
	}
	if errors.Is(err, inetutil.ErrLocalInterface) {
		return CidrWhitelistDto{Status: checkStatus(err)}
	}
	return CidrWhitelistDto{Status: statusDto(err, "INTERNAL_ERR", "Internal error")}
}

// DnsLeakVerdict formats a DNS leak assessment as a StatusDto shared by live runs, reports, and TUI fallbacks.
func DnsLeakVerdict(a *dns.LeakAssessment) *StatusDto {
	if a == nil || a.Err == nil {
		return nil
	}
	s, ok := knownStatus(a.Err, true)
	if !ok {
		return nil
	}
	if a.Exit != nil {
		loc := cmp.Or(a.Exit.Location, "?")
		var meta []string
		if a.Exit.Asn != "" {
			meta = append(meta, a.Exit.Asn)
		}
		if a.Exit.Org != "" {
			meta = append(meta, a.Exit.Org)
		}
		if a.SameExitAs {
			meta = append(meta, "matches resolver AS")
		}
		detail := loc
		if len(meta) > 0 {
			detail += " (" + strings.Join(meta, "; ") + ")"
		}
		s.Details = []StatusDetailDto{{Endpoint: "Exit network", Detail: detail}}
	}
	return &s
}

func dnsProviderStatuses(result dns.ProviderResult) []StatusDto {
	statuses := dnsStatuses(result.Errs)
	if len(result.Findings) == 0 {
		return statuses
	}
	type detailKey struct {
		idx      int
		endpoint string
		detail   string
	}
	onlyHttp := len(statuses) == 1 && statuses[0].Reason == reasonFor(dns.ErrDohNon2xxResp)
	seen := make(map[detailKey]bool)
	for _, f := range result.Findings {
		if f.Endpoint == "" && f.Detail == "" {
			continue
		}
		idx := 0
		if !(onlyHttp && errors.Is(f.Err, dns.ErrDohNon2xxResp)) {
			s := dnsStatus(f.Err)
			idx = slices.IndexFunc(statuses, func(st StatusDto) bool { return st.Code == s.Code && st.Reason == s.Reason })
			if idx < 0 {
				continue
			}
		}
		details := statuses[idx].Details
		epIdx := slices.IndexFunc(details, func(d StatusDetailDto) bool { return d.Endpoint == f.Endpoint })
		if epIdx < 0 {
			epIdx = len(details)
			details = append(details, StatusDetailDto{Endpoint: f.Endpoint})
		}
		if f.Detail != "" && !seen[detailKey{idx, f.Endpoint, f.Detail}] {
			seen[detailKey{idx, f.Endpoint, f.Detail}] = true
			if details[epIdx].Detail == "" {
				details[epIdx].Detail = f.Detail
			} else {
				details[epIdx].Detail += ", " + f.Detail
			}
		}
		statuses[idx].Details = details
	}
	return statuses
}

func dnsStatuses(errs []error) []StatusDto {
	if len(errs) == 0 {
		return []StatusDto{dnsStatus(nil)}
	}
	if dns.OnlyHttpStatus(errs) {
		return []StatusDto{statusDto(errs[0], "OK", "Ok")}
	}

	firstDnsProblem := -1
	statuses := make([]StatusDto, 0, len(errs))
	for _, err := range errs {
		status := dnsStatus(err)
		if status.Code == "DNS_PROBLEM" {
			if firstDnsProblem >= 0 {
				if statuses[firstDnsProblem].Msg != status.Msg {
					statuses[firstDnsProblem].Msg = "DNS problem"
				}
				continue
			}
			firstDnsProblem = len(statuses)
		}
		if !slices.ContainsFunc(statuses, func(s StatusDto) bool { return statusEqual(s, status) }) {
			statuses = append(statuses, status)
		}
	}
	return statuses
}

func dnsStatus(err error) StatusDto {
	if err == nil || errors.Is(err, inetlookup.ErrUnavailable) || errors.Is(err, context.Canceled) {
		return checkStatus(err)
	}
	if s, ok := knownStatus(err, true); ok {
		return s
	}
	if errors.Is(err, inetutil.ErrLocalInterface) {
		return statusDto(err, "ERR", err.Error())
	}
	if inetutil.IsKnownErr(err) {
		return statusDto(err, "INETUTIL_ERR", err.Error())
	}
	if dnsErr, ok := errors.AsType[*net.DNSError](err); ok {
		return statusDto(err, "DNS_PROBLEM", cmp.Or(dnsErr.Err, "DNS problem"))
	}
	return statusDto(err, "INTERNAL_ERR", "Internal error")
}

func webhostAliveStatus(err error, sni string, sniBlockCause error, resolveDetails []webhost.ResolveDetail) StatusDto {
	var s StatusDto
	switch webhost.AliveOutcome(err) {
	case webhost.Clear:
		return statusDto(nil, "OK", "Ok")
	case webhost.CustomHttp:
		return statusDto(err, "OK_CUSTOM_HTTP", "Ok, custom HTTP")
	case webhost.Detected:
		if ks, ok := knownStatus(err, false); ok {
			s = ks
		} else {
			s = statusDto(err, "DETECTED", err.Error())
		}
	default:
		if errors.Is(err, context.Canceled) {
			return canceledStatus
		}
		if dnsErr, ok := errors.AsType[*net.DNSError](err); ok {
			s = statusDto(err, "DNS_PROBLEM", cmp.Or(dnsErr.Err, err.Error()))
		} else {
			s = statusDto(err, "ERR", err.Error())
		}
	}
	if errors.Is(err, webhost.ErrBlockedBySni) && sniBlockCause != nil {
		s.Details = []StatusDetailDto{{Endpoint: sni, Detail: sniBlockCause.Error()}}
	} else if len(resolveDetails) > 0 &&
		(errors.Is(err, webhost.ErrDnsNotFound) || errors.Is(err, webhost.ErrDnsLocalAddr) ||
			errors.Is(err, webhost.ErrDnsNoAddr) || s.Code == "DNS_PROBLEM") {
		s.Details = make([]StatusDetailDto, len(resolveDetails))
		for i, d := range resolveDetails {
			s.Details[i] = StatusDetailDto{Endpoint: d.Host, Detail: d.Detail}
		}
	}
	return s
}

func webhostDetectionStatus(outcome webhost.Outcome, err error) StatusDto {
	switch outcome {
	case webhost.Clear:
		return statusDto(nil, "OK", "No")
	case webhost.Detected:
		return statusDto(err, "DETECTED", "Detected")
	case webhost.Unsupported:
		return statusDto(err, "NOT_SUPPORTED_BY_HOST", "Not supported by host")
	case webhost.Skipped:
		return statusDto(webhost.ErrSkip, "SKIP", "Skipped")
	default:
		if errors.Is(err, context.Canceled) {
			return canceledStatus
		}
		return statusDto(err, "ERR", err.Error())
	}
}
