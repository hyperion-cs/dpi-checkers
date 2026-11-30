package fullcheck

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"slices"
	"sync"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/cidrwhitelist"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/whoami"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
)

const (
	StateRunning State = iota
	StateOk
	StateError
	StateTimeout
	StateCanceled
)

const (
	EventStarted   EventKind = "started"
	EventTaskReady EventKind = "task_ready"
	EventResolver  EventKind = "resolver"
	EventProvider  EventKind = "provider"
	EventDiscovery EventKind = "discovery"
	EventHost      EventKind = "host"
)

type State uint8

type EventKind string

// Progress identifies a task and what happened, independently of how it is displayed.
type Progress struct {
	Kind    EventKind
	Task    Task
	Index   int
	Section string
	Subject string
	State   State
}

// HostDiscovery describes the hosts found for one webhost section.
type HostDiscovery struct {
	Found   int
	Planned int
	Done    bool
}

// Update reports progress and carries unversioned result fragments for ReportDto.Merge.
type Update struct {
	Progress
	Result        *ReportDto
	HostDiscovery *HostDiscovery
}

// Run executes a plan, publishing updates serially.
func (plan PreparedPlan) Run(ctx context.Context, update func(Update)) error {
	var updateMu sync.Mutex
	emit := func(event Update) {
		updateMu.Lock()
		defer updateMu.Unlock()
		if update != nil {
			update(event)
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := config.ValidateWebhostSections(plan.webhost); err != nil {
		return err
	}
	emit(Update{Progress: Progress{Kind: EventStarted}})
	var whoamiExit chan *inetlookup.IpInfoStrings
	if slices.ContainsFunc(plan.tasks, func(t PlannedTask) bool { return t.Task == TaskWhoami }) {
		whoamiExit = make(chan *inetlookup.IpInfoStrings, 1)
	}
	var wg sync.WaitGroup
	for _, task := range plan.tasks {
		wg.Go(func() {
			switch task.Task {
			case TaskWhoami:
				defer close(whoamiExit)
				result, err := whoami.Check(ctx)
				if err == nil && (result.Location != "" || result.Asn != "") {
					info := result.IpInfoStrings
					whoamiExit <- &info
				}
				if ctx.Err() != nil && result.Ip == "" {
					return
				}
				val := whoamiDto(result, err)
				emit(task.readyUpdate(ctx, errorState(err), &ReportDto{Whoami: &val}))
			case TaskCidrWhitelist:
				err := cidrwhitelist.Check(ctx)
				completed := cidrwhitelist.Completed(err)
				if ctx.Err() != nil && !completed {
					return
				}
				val := cidrWhitelistDto(err)
				state := errorState(err)
				if completed {
					state = StateOk
				}
				emit(task.readyUpdate(ctx, state, &ReportDto{CidrWhitelist: &val}))
			case TaskDnsSystem:
				collectDnsSystem(ctx, plan.dnsPlan.SystemGochan(ctx), task, emit)
			case TaskDnsLeak:
				var exitCh <-chan *inetlookup.IpInfoStrings = whoamiExit
				if exitCh == nil {
					exitCh = plan.dnsPlan.LeakExitGochan(ctx)
				}
				collectDnsLeak(ctx, plan.dnsPlan.LeakGochan(ctx), exitCh, task, emit)
			case TaskDnsPlain:
				collectDnsProviders(ctx, plan.dnsPlan.PlainGochan(ctx), task, emit)
			case TaskDnsDoh:
				collectDnsProviders(ctx, plan.dnsPlan.DohGochan(ctx), task, emit)
			case TaskWebhost:
				collectWebhost(ctx, task, plan.webhost[task.Index].Targets, emit)
			}
		})
	}
	wg.Wait()
	return ctx.Err()
}

func (t PlannedTask) progress(kind EventKind, state State) Progress {
	return Progress{Kind: kind, Task: t.Task, Index: t.Index, Section: t.Section, State: state}
}

// Cancellation must not turn channel closure into a completed step,
// while still letting non-nil partial results merge into the report.
func (t PlannedTask) readyUpdate(ctx context.Context, state State, result *ReportDto) Update {
	if ctx.Err() != nil {
		return Update{Progress: Progress{Task: t.Task, Index: t.Index, Section: t.Section}, Result: result}
	}
	return Update{Progress: t.progress(EventTaskReady, state), Result: result}
}

func collectDnsSystem(ctx context.Context, out <-chan dns.ProviderResult, task PlannedTask, emit func(Update)) {
	var result *dns.ProviderResult
	for v := range out {
		result = &v
	}
	if ctx.Err() != nil && result == nil {
		return
	}
	var err error
	var statuses []StatusDto
	timedOut := false
	if result == nil {
		err = incompleteDns(0, 1)
	} else {
		statuses = dnsProviderStatuses(*result)
		if slices.Contains(result.Errs, inetlookup.ErrUnavailable) {
			err = inetlookup.ErrUnavailable
		}
		timedOut = slices.Contains(result.Errs, dns.ErrProviderTimeout)
	}
	state := errorState(err)
	if err == nil && timedOut {
		state = StateTimeout
	}
	emit(task.readyUpdate(ctx, state, &ReportDto{Dns: &DnsDto{System: &DnsSystemDto{Status: checkStatus(err), Statuses: statuses}}}))
}

func collectDnsLeak(ctx context.Context, out <-chan dns.LeakResult, exitCh <-chan *inetlookup.IpInfoStrings, task PlannedTask, emit func(Update)) {
	completed := 0
	var firstErr, persistentErr error
	var merged []inetlookup.IpInfoStrings
	for attempt := range out {
		completed++
		merged = dns.MergeLeakItems(merged, attempt.Items)
		delta := DnsLeakDto{Items: attempt.Items}
		if attempt.Err != nil {
			if firstErr == nil {
				firstErr = attempt.Err
			}
			if persistentErr == nil && dns.IsPersistentLeakError(attempt.Err) {
				persistentErr = attempt.Err
				delta.Status = checkStatus(persistentErr)
			}
		}
		emit(Update{
			Progress: Progress{Kind: EventResolver, Task: TaskDnsLeak},
			Result:   &ReportDto{Dns: &DnsDto{Leak: &delta}},
		})
	}
	if completed != task.Attempts {
		if ctx.Err() != nil {
			return
		}
		persistentErr = incompleteDns(completed, task.Attempts)
	}
	statusErr := persistentErr
	if len(merged) == 0 && statusErr == nil {
		statusErr = firstErr
	}
	var exit *inetlookup.IpInfoStrings
	if exitCh != nil && ctx.Err() == nil {
		select {
		case exit = <-exitCh:
		case <-ctx.Done():
			return
		}
	}
	emit(task.readyUpdate(ctx, errorState(statusErr), &ReportDto{Dns: &DnsDto{Leak: &DnsLeakDto{
		Status:  checkStatus(statusErr),
		Verdict: DnsLeakVerdict(dns.AssessLeak(merged, exit)),
	}}}))
}

func collectDnsProviders(ctx context.Context, out <-chan dns.ProviderResult, task PlannedTask, emit func(Update)) {
	send := func(progress Progress, result *DnsReportDto) {
		var report DnsDto
		if task.Task == TaskDnsPlain {
			report.Plain = result
		} else {
			report.Doh = result
		}
		emit(Update{Progress: progress, Result: &ReportDto{Dns: &report}})
	}
	completed, unavailable := 0, 0
	timedOut := false
	for v := range out {
		completed++
		if slices.Contains(v.Errs, inetlookup.ErrUnavailable) {
			unavailable++
		}
		timedOut = timedOut || slices.Contains(v.Errs, dns.ErrProviderTimeout)
		send(Progress{Kind: EventProvider, Task: task.Task, Subject: v.Provider}, &DnsReportDto{
			Providers: map[string][]StatusDto{v.Provider: dnsProviderStatuses(v)},
		})
	}
	if ctx.Err() != nil {
		return
	}
	var err error
	switch expected := len(task.Providers); {
	case completed != expected:
		err = incompleteDns(completed, expected)
	case unavailable > 0 && unavailable == completed:
		err = inetlookup.ErrUnavailable
	}
	state := errorState(err)
	if err == nil && timedOut {
		state = StateTimeout
	}
	send(task.progress(EventTaskReady, state), &DnsReportDto{Status: checkStatus(err)})
}

func collectWebhost(ctx context.Context, task PlannedTask, targets []config.WebhostTarget, emit func(Update)) {
	stream := webhost.Run(ctx, targets)
	rows, discovery := stream.Out, stream.Discovered
	found, planned := 0, 0
	for rows != nil || discovery != nil {
		select {
		case host, ok := <-rows:
			if !ok {
				rows = nil
				continue
			}
			p := task.progress(EventHost, StateRunning)
			p.Subject = host.Group
			emit(Update{
				Progress: p,
				Result: &ReportDto{Webhost: map[string]WebhostDto{
					task.Section: {Items: []WebhostItemDto{WebhostItem(host)}},
				}},
			})
		case d, ok := <-discovery:
			if ok {
				found, planned = d.Found, d.Planned
			} else {
				discovery = nil
			}
			emit(Update{
				Progress:      task.progress(EventDiscovery, StateRunning),
				HostDiscovery: &HostDiscovery{Found: found, Planned: planned, Done: !ok && ctx.Err() == nil},
			})
		}
	}
	summary := <-stream.Summary
	if ctx.Err() != nil && !summary.FarmTimeout {
		return
	}
	state := errorState(summary.Err)
	if summary.FarmTimeout {
		state = StateTimeout
	}
	group := WebhostDto{FarmTimeout: summary.FarmTimeout}
	if summary.Err != nil {
		log.Printf("fullcheck: webhost[%s]: %v", task.Section, summary.Err)
		issue := checkStatus(summary.Err)
		group.Status = &issue
	}
	emit(task.readyUpdate(ctx, state, &ReportDto{Webhost: map[string]WebhostDto{task.Section: group}}))
}

func incompleteDns(completed, expected int) error {
	return fmt.Errorf("%w (%d of %d finished)", dns.ErrProbesIncomplete, completed, expected)
}

func errorState(err error) State {
	if err == nil {
		return StateOk
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return StateTimeout
	}
	if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		return StateTimeout
	}
	return StateError
}
