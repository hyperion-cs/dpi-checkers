package fullcheck

import (
	"maps"
	"slices"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

type WhoamiDto struct {
	Status   StatusDto
	Ip       string
	Subnet   string
	Asn      string
	Org      string
	Location string
	TtlbMs   int64
}

type CidrWhitelistDto struct {
	Status StatusDto
}

type DnsSystemDto struct {
	Status   StatusDto
	Statuses []StatusDto `json:",omitempty" yaml:",omitempty"`
}

type DnsLeakDto struct {
	Status  StatusDto
	Verdict *StatusDto `json:",omitempty" yaml:",omitempty"`
	Items   []inetlookup.IpInfoStrings
}

type DnsReportDto struct {
	Status    StatusDto
	Providers map[string][]StatusDto
}

type DnsDto struct {
	System *DnsSystemDto `json:",omitempty" yaml:",omitempty"`
	Leak   *DnsLeakDto
	Plain  *DnsReportDto
	Doh    *DnsReportDto
}

type WebhostTlsDto = webhost.Tls

type WebhostHttpDto = webhost.HttpInfo

type WebhostItemDto struct {
	Group       string
	Org         string
	AS          string
	Location    string
	IP          string
	IpKind      inetutil.IpKind `json:",omitempty" yaml:",omitempty"`
	Port        int             `json:",omitempty" yaml:",omitempty"`
	Sni         string          `json:",omitempty" yaml:",omitempty"`
	Prefix      string
	Alive       StatusDto
	Tls         *WebhostTlsDto
	Http        *WebhostHttpDto `json:",omitempty" yaml:",omitempty"`
	TcpMs       *int64          `json:",omitempty" yaml:",omitempty"`
	TlsMs       *int64          `json:",omitempty" yaml:",omitempty"`
	HttpMs      *int64          `json:",omitempty" yaml:",omitempty"`
	Tcp1620     StatusDto
	Siberian    StatusDto
	BurstTxKbps *float64
	BurstRxKbps *float64
}

type WebhostDto struct {
	Items       []WebhostItemDto
	FarmTimeout bool
	Status      *StatusDto `json:",omitempty" yaml:",omitempty"`
}

type StatusDetailDto struct {
	Endpoint string `json:",omitempty" yaml:",omitempty"`
	Detail   string `json:",omitempty" yaml:",omitempty"`
}

type StatusDto struct {
	Msg     string
	Code    string
	Reason  string
	Details []StatusDetailDto `json:",omitempty" yaml:",omitempty"`
}

type ReportDto struct {
	Version       formatVersion
	Whoami        *WhoamiDto
	CidrWhitelist *CidrWhitelistDto
	Dns           *DnsDto
	Webhost       map[string]WebhostDto
}

func NewReport() *ReportDto {
	return &ReportDto{Version: version, Webhost: map[string]WebhostDto{}}
}

// Merge adds the results from one update to an in-progress report.
func (r *ReportDto) Merge(update *ReportDto) {
	if update.Whoami != nil {
		r.Whoami = update.Whoami
	}
	if update.CidrWhitelist != nil {
		r.CidrWhitelist = update.CidrWhitelist
	}
	if update.Dns != nil {
		d := r.ensureDns()
		d.System = mergeDnsSystem(d.System, update.Dns.System)
		d.Leak = mergeDnsLeak(d.Leak, update.Dns.Leak)
		d.Plain = mergeDnsProviders(d.Plain, update.Dns.Plain)
		d.Doh = mergeDnsProviders(d.Doh, update.Dns.Doh)
	}
	for name, section := range update.Webhost {
		current := r.ensureWebhost(name)
		current.Items = append(current.Items, section.Items...)
		current.FarmTimeout = current.FarmTimeout || section.FarmTimeout
		if current.Status == nil {
			current.Status = section.Status
		}
		r.Webhost[name] = current
	}
}

func (r *ReportDto) HasResults() bool {
	return r.Whoami != nil || r.CidrWhitelist != nil || len(r.Webhost) != 0 || r.Dns.HasResults()
}

func (r *DnsDto) HasResults() bool {
	return r != nil && (r.System != nil || r.Leak != nil || r.Plain != nil || r.Doh != nil)
}

// FinalizeCanceled marks unfinished tasks as CANCELED while preserving any partial results already collected.
func (plan PreparedPlan) FinalizeCanceled(report *ReportDto, isCompleted func(PlannedTask) bool) {
	if report == nil {
		return
	}
	for _, task := range plan.tasks {
		if isCompleted != nil && isCompleted(task) {
			continue
		}
		switch task.Task {
		case TaskWhoami:
			if report.Whoami == nil {
				report.Whoami = &WhoamiDto{Status: canceledStatus}
			}
		case TaskCidrWhitelist:
			if report.CidrWhitelist == nil {
				report.CidrWhitelist = &CidrWhitelistDto{Status: canceledStatus}
			}
		case TaskDnsSystem:
			d := report.ensureDns()
			if d.System == nil {
				d.System = &DnsSystemDto{}
			}
			d.System.Status = canceledStatus
			if len(d.System.Statuses) == 0 {
				d.System.Statuses = []StatusDto{canceledStatus}
			}
		case TaskDnsLeak:
			d := report.ensureDns()
			if d.Leak == nil {
				d.Leak = &DnsLeakDto{Status: canceledStatus}
			} else {
				d.Leak.Status = canceledStatus
			}
		case TaskDnsPlain:
			d := report.ensureDns()
			d.Plain = finalizeCanceledDnsReport(d.Plain, task.Providers)
		case TaskDnsDoh:
			d := report.ensureDns()
			d.Doh = finalizeCanceledDnsReport(d.Doh, task.Providers)
		case TaskWebhost:
			section := report.ensureWebhost(task.Section)
			if section.Status == nil && !section.FarmTimeout {
				s := canceledStatus
				section.Status = &s
			}
			report.Webhost[task.Section] = section
		}
	}
}

func (r *ReportDto) ensureDns() *DnsDto {
	if r.Dns == nil {
		r.Dns = &DnsDto{}
	}
	return r.Dns
}

func (r *ReportDto) ensureWebhost(name string) WebhostDto {
	if r.Webhost == nil {
		r.Webhost = make(map[string]WebhostDto)
	}
	section, exists := r.Webhost[name]
	if !exists {
		section.Items = []WebhostItemDto{}
	}
	return section
}

func statusEqual(a, b StatusDto) bool {
	return a.Code == b.Code && a.Reason == b.Reason && a.Msg == b.Msg && slices.Equal(a.Details, b.Details)
}

func mergeDnsSystem(current, update *DnsSystemDto) *DnsSystemDto {
	if update == nil {
		return current
	}
	if current == nil {
		current = &DnsSystemDto{}
	}
	if len(update.Statuses) > 0 {
		current.Statuses = slices.Clone(update.Statuses)
	}
	if update.Status.Code != "" {
		current.Status = update.Status
	}
	return current
}

func mergeDnsLeak(current, update *DnsLeakDto) *DnsLeakDto {
	if update == nil {
		return current
	}
	if current == nil {
		current = &DnsLeakDto{Items: []inetlookup.IpInfoStrings{}}
	}
	current.Items = dns.MergeLeakItems(current.Items, update.Items)
	if update.Status.Code != "" {
		current.Status = update.Status
	}
	if update.Verdict != nil {
		verdict := *update.Verdict
		verdict.Details = slices.Clone(verdict.Details)
		current.Verdict = &verdict
	}
	return current
}

func mergeDnsProviders(current, update *DnsReportDto) *DnsReportDto {
	if update == nil {
		return current
	}
	if current == nil {
		current = &DnsReportDto{}
	}
	if current.Providers == nil {
		current.Providers = make(map[string][]StatusDto, len(update.Providers))
	}
	maps.Copy(current.Providers, update.Providers)
	if update.Status.Code != "" {
		current.Status = update.Status
	}
	return current
}

func finalizeCanceledDnsReport(current *DnsReportDto, providers []string) *DnsReportDto {
	if current == nil {
		current = &DnsReportDto{}
	}
	if current.Providers == nil {
		current.Providers = make(map[string][]StatusDto, len(providers))
	}
	current.Status = canceledStatus
	for _, name := range providers {
		if _, ok := current.Providers[name]; !ok {
			current.Providers[name] = []StatusDto{canceledStatus}
		}
	}
	return current
}
