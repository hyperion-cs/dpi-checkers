package fullcheck

import (
	"slices"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
)

const (
	TaskNone Task = iota
	TaskWhoami
	TaskCidrWhitelist
	TaskDnsSystem
	TaskDnsLeak
	TaskDnsPlain
	TaskDnsDoh
	TaskWebhost
)

type Task uint8

// Plan selects checks independently of how their results are presented or saved.
type Plan struct {
	Whoami        bool
	CidrWhitelist bool
	Dns           bool
	Webhost       []config.WebhostSection
}

// PlannedTask describes work known before a task starts. Index identifies a
// Webhost section within the plan and in its progress events.
type PlannedTask struct {
	Task      Task
	Index     int
	Section   string
	Providers []string
	Attempts  int
}

type PreparedPlan struct {
	webhost []config.WebhostSection
	dnsPlan dns.Plan
	tasks   []PlannedTask
}

func ConfiguredPlan() Plan {
	cfg := config.Get()
	checks := cfg.All.Checkers
	plan := Plan{
		Whoami:        slices.Contains(checks, config.CheckerWhoami),
		CidrWhitelist: slices.Contains(checks, config.CheckerCidrWhitelist),
		Dns:           slices.Contains(checks, config.CheckerDns),
	}
	if slices.Contains(checks, config.CheckerWebhost) {
		plan.Webhost = cfg.Checkers.Webhost.Sections
	}
	return plan
}

// Part identifies a DNS sub-check in serialized UI state.
func (t Task) Part() string {
	switch t {
	case TaskDnsSystem:
		return "system"
	case TaskDnsLeak:
		return "leak"
	case TaskDnsPlain:
		return "plain"
	case TaskDnsDoh:
		return "doh"
	default:
		return ""
	}
}

func (plan Plan) Prepare() PreparedPlan {
	prepared := PreparedPlan{webhost: slices.Clone(plan.Webhost)}
	if plan.Dns {
		prepared.dnsPlan = dns.Prepare()
	}
	if plan.Whoami {
		prepared.tasks = append(prepared.tasks, PlannedTask{Task: TaskWhoami})
	}
	if plan.CidrWhitelist {
		prepared.tasks = append(prepared.tasks, PlannedTask{Task: TaskCidrWhitelist})
	}
	if prepared.dnsPlan.CheckSystem() {
		prepared.tasks = append(prepared.tasks, PlannedTask{Task: TaskDnsSystem})
	}
	if attempts := prepared.dnsPlan.LeakAttempts(); attempts > 0 {
		prepared.tasks = append(prepared.tasks, PlannedTask{Task: TaskDnsLeak, Attempts: attempts})
	}
	if providers := prepared.dnsPlan.PlainProviders(); len(providers) > 0 {
		prepared.tasks = append(prepared.tasks, PlannedTask{Task: TaskDnsPlain, Providers: providers})
	}
	if providers := prepared.dnsPlan.DohProviders(); len(providers) > 0 {
		prepared.tasks = append(prepared.tasks, PlannedTask{Task: TaskDnsDoh, Providers: providers})
	}
	for i := range prepared.webhost {
		section := &prepared.webhost[i]
		section.Targets = slices.Clone(section.Targets)
		prepared.tasks = append(prepared.tasks, PlannedTask{Task: TaskWebhost, Index: i, Section: section.Name})
	}
	return prepared
}

// Tasks lists the configured work in a stable order.
func (p PreparedPlan) Tasks() []PlannedTask {
	tasks := slices.Clone(p.tasks)
	for i := range tasks {
		tasks[i].Providers = slices.Clone(tasks[i].Providers)
	}
	return tasks
}
