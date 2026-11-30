// Package checkmenu defines the check catalog shared by the terminal and web menus.
package checkmenu

import (
	"fmt"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
)

const (
	KindAll     Kind = "all"
	KindWhoami  Kind = "whoami"
	KindCidr    Kind = "cidr"
	KindDns     Kind = "dns"
	KindWebhost Kind = "webhost"

	AllTitle           = "ALL"
	WhoamiTitle        = "Who am I?"
	CidrWhitelistTitle = "Am I under the CIDR whitelist?"
	DnsTitle           = "DNS"
)

type Kind string

// Check describes a selectable check in the order used by the interactive menus.
type Check struct {
	Id          string                `json:"id"`
	Kind        Kind                  `json:"kind"`
	Title       string                `json:"title"`
	Description string                `json:"description"`
	Featured    bool                  `json:"-"`
	Section     config.WebhostSection `json:"-"`
}

var kindByTask = map[fullcheck.Task]Kind{
	fullcheck.TaskWhoami:        KindWhoami,
	fullcheck.TaskCidrWhitelist: KindCidr,
	fullcheck.TaskDnsSystem:     KindDns,
	fullcheck.TaskDnsLeak:       KindDns,
	fullcheck.TaskDnsPlain:      KindDns,
	fullcheck.TaskDnsDoh:        KindDns,
	fullcheck.TaskWebhost:       KindWebhost,
}

// KindFor returns the menu kind corresponding to a planned checker task.
func KindFor(task fullcheck.Task) Kind {
	return kindByTask[task]
}

func Catalog() []Check {
	checks := []Check{
		{Id: string(KindAll), Kind: KindAll, Title: AllTitle, Description: "long exec warn: run all checks specified in the config", Featured: true},
		{Id: string(KindWhoami), Kind: KindWhoami, Title: WhoamiTitle, Description: "about your internet connection", Featured: true},
		{Id: string(KindCidr), Kind: KindCidr, Title: CidrWhitelistTitle, Description: "checks if a censor restricts tcp/udp connections by ip subnets", Featured: true},
	}
	for i, section := range config.Get().Checkers.Webhost.Sections {
		checks = append(checks, Check{
			Id: fmt.Sprintf("webhost-%d", i), Kind: KindWebhost, Title: section.Name,
			Description: section.Desc, Featured: section.Default, Section: section,
		})
	}
	return append(checks, Check{
		Id: string(KindDns), Kind: KindDns, Title: DnsTitle, Description: "checks if a censor is spoofing dns responses, hijacking servers, DoH blocking, etc",
		Featured: true,
	})
}

func (check Check) Plan() fullcheck.Plan {
	switch check.Kind {
	case KindAll:
		return fullcheck.ConfiguredPlan()
	case KindWhoami:
		return fullcheck.Plan{Whoami: true}
	case KindCidr:
		return fullcheck.Plan{CidrWhitelist: true}
	case KindDns:
		return fullcheck.Plan{Dns: true}
	case KindWebhost:
		return fullcheck.Plan{Webhost: []config.WebhostSection{check.Section}}
	default:
		return fullcheck.Plan{}
	}
}
