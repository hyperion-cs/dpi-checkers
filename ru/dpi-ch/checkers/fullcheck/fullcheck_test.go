package fullcheck

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/internal/testutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/configtest"
)

func runPlan(ctx context.Context, plan PreparedPlan, onUpdate func(Update)) (*ReportDto, error) {
	report := NewReport()
	err := plan.Run(ctx, func(update Update) {
		if update.Result != nil {
			report.Merge(update.Result)
		}
		if onUpdate != nil {
			onUpdate(update)
		}
	})
	return report, err
}

func TestTaskCompletion(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.All.Checkers = []string{"cidrwhitelist", "dns", "webhost"}
	cfg.Checkers.CidrWhitelist.Regular = nil
	cfg.Checkers.CidrWhitelist.Whitelisted = nil
	cfg.Checkers.Dns.Leak.Times = 0
	cfg.Checkers.Dns.Leak.Workers = 1
	cfg.Checkers.Dns.Resolve.PlainOpt.Workers = 1
	cfg.Checkers.Dns.Resolve.DohOpt.Workers = 1
	cfg.Checkers.Dns.Resolve.CheckSystem = false
	cfg.Checkers.Dns.Resolve.Providers = nil
	cfg.Checkers.Webhost.Sections = make([]config.WebhostSection, 40)
	for i := range cfg.Checkers.Webhost.Sections {
		cfg.Checkers.Webhost.Sections[i].Name = fmt.Sprintf("section %d", i)
	}
	cfg.Checkers.Webhost.Sections[1].Targets = []config.WebhostTarget{{Filter: ")"}}
	t.Cleanup(config.Override(cfg))
	const runTimeout = 3 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
	defer cancel()
	var completions []Progress
	err := ConfiguredPlan().Prepare().Run(ctx, func(update Update) {
		if update.Kind == EventTaskReady {
			completions = append(completions, update.Progress)
		}
	})
	seen := make(map[[2]int]bool)
	for _, p := range completions {
		id := [2]int{int(p.Task), p.Index}
		if seen[id] {
			t.Fatalf("duplicate completion: %v", p)
		}
		seen[id] = true
		want := StateOk
		if p.Task == TaskWebhost && p.Index == 1 {
			want = StateError
		}
		if p.State != want {
			t.Fatalf("got state %v, want %v for %v", p.State, want, id)
		}
	}
	if len(seen) != 41 || err != nil {
		t.Fatalf("unfinished ALL: %d tasks, error %v", len(seen), err)
	}
}

func TestDnsProviderTimeout(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			addr := testutil.DnsServer(t, "missing.example.")
			cfg := testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    resolve:
      check-system: false
      targets: [{host: missing.example.}, {host: silent.example.}]
      providers:
        - name: local
          plain: {hosts: [%q]}
`, addr))
			cfg.All.Checkers = []string{"dns"}
			cfg.Checkers.Dns.Leak.Times = 0
			cfg.Checkers.Dns.Resolve.PlainOpt.ProviderTimeout = 100 * time.Millisecond
			t.Cleanup(config.Override(cfg))
			const runTimeout = 2 * time.Second
			ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
			defer cancel()
			seen := false
			report, runErr := runPlan(ctx, ConfiguredPlan().Prepare(), func(p Update) {
				if p.Task == TaskDnsPlain && p.Kind == EventTaskReady {
					seen = true
					if p.State != StateTimeout {
						t.Errorf("got state %v, want timeout", p.State)
					}
				}
			})
			if !seen || runErr != nil {
				t.Fatalf("completion received: %v, error: %v", seen, runErr)
			}
			file := filepath.Join(t.TempDir(), "report."+format)
			if _, err := report.WriteFile(file, format); err != nil {
				t.Fatal(err)
			}
			report, err := Import(file)
			if err != nil {
				t.Fatal(err)
			}
			statuses := report.Dns.Plain.Providers["local"]
			want := []StatusDto{
				{
					Reason: "CHECKERS_DNS_ERR_NXDOMAIN_SPOOFING", Code: "NXDOMAIN_SPOOFING", Msg: "NXDOMAIN spoofing",
					Details: []StatusDetailDto{{Endpoint: addr, Detail: "missing.example."}},
				},
				{Reason: "CHECKERS_DNS_ERR_PROVIDER_TIMEOUT", Code: "PROVIDER_TIMEOUT", Msg: "Provider timeout"},
			}
			if !slices.EqualFunc(statuses, want, statusEqual) ||
				ErrorFromReason(statuses[0].Reason) != dns.ErrNxdomainSpoofing || ErrorFromReason(statuses[1].Reason) != dns.ErrProviderTimeout {
				t.Fatalf("lost DNS findings in report: %v", statuses)
			}
		})
	}
}

func TestDnsProviderUpdates(t *testing.T) {
	addr := testutil.DnsServer(t, "missing.example.")
	cfg := testutil.DnsConfig(t, fmt.Sprintf(`checkers:
  dns:
    leak: {times: 0}
    resolve:
      check-system: false
      targets: [{host: missing.example.}]
      providers:
        - name: first
          plain: {hosts: [%q]}
        - name: skipped
`, addr))
	t.Cleanup(config.Override(cfg))
	plan := (Plan{Dns: true}).Prepare()
	tasks := plan.Tasks()
	if len(tasks) != 1 || tasks[0].Task != TaskDnsPlain || !slices.Equal(tasks[0].Providers, []string{"first"}) {
		t.Fatalf("expected only the configured Plain probe, got %+v", tasks)
	}
	var events []EventKind
	report, err := runPlan(t.Context(), plan, func(update Update) {
		events = append(events, update.Kind)
	})
	if err != nil || !slices.Equal(events, []EventKind{EventStarted, EventProvider, EventTaskReady}) {
		t.Fatalf("unexpected DNS updates: %v, error %v", events, err)
	}
	if report.Dns == nil || report.Dns.Leak != nil || report.Dns.Doh != nil || report.Dns.Plain == nil {
		t.Fatalf("unexpected DNS results: %+v", report.Dns)
	}
	statuses := report.Dns.Plain.Providers["first"]
	if len(report.Dns.Plain.Providers) != 1 || len(statuses) != 1 || ErrorFromReason(statuses[0].Reason) != dns.ErrNxdomainSpoofing {
		t.Fatalf("unexpected Plain result: %+v", report.Dns.Plain)
	}
}

func TestDnsLeakKeepsAddressesWhenAnAttemptFails(t *testing.T) {
	first := inetlookup.IpInfoStrings{Ip: "192.0.2.1"}
	second := inetlookup.IpInfoStrings{Ip: "192.0.2.2"}
	enrichedSecond := second
	enrichedSecond.Org = "Example resolver"
	attempts := make(chan dns.LeakResult, 3)
	attempts <- dns.LeakResult{Items: []inetlookup.IpInfoStrings{second}, Err: inetlookup.ErrUnavailable}
	attempts <- dns.LeakResult{Err: errors.New("leak attempt failed")}
	attempts <- dns.LeakResult{Items: []inetlookup.IpInfoStrings{first, enrichedSecond}}
	close(attempts)

	exitCh := make(chan *inetlookup.IpInfoStrings, 1)
	exitCh <- &inetlookup.IpInfoStrings{Asn: "AS24940", Org: "Hetzner", Location: "DE"}
	close(exitCh)

	report := NewReport()
	attempt := 0
	collectDnsLeak(t.Context(), attempts, exitCh, PlannedTask{Task: TaskDnsLeak, Attempts: len(attempts)}, func(update Update) {
		delta := update.Result.Dns.Leak
		report.Merge(update.Result)
		if update.Kind == EventResolver {
			attempt++
			switch attempt {
			case 1:
				if delta.Status.Code != "IP_METADATA_UNAVAILABLE" || !reflect.DeepEqual(delta.Items, []inetlookup.IpInfoStrings{second}) {
					t.Errorf("invalid partial result: %+v", delta)
				}
			case 3:
				if delta.Status.Code != "" {
					t.Errorf("a successful attempt overwrote the earlier failure: %+v", delta)
				}
			}
		} else if update.Kind == EventTaskReady {
			if update.Task != TaskDnsLeak || update.State != StateError || len(delta.Items) != 0 {
				t.Errorf("completion must publish the verdict without repeating the addresses: %+v", update)
			}
		}
	})
	final := report.Dns.Leak
	if final.Status.Code != "IP_METADATA_UNAVAILABLE" || ErrorFromReason(final.Status.Reason) != inetlookup.ErrUnavailable ||
		!reflect.DeepEqual(final.Items, []inetlookup.IpInfoStrings{first, enrichedSecond}) {
		t.Fatalf("final result lost addresses or error: %+v", final)
	}
}

func TestDnsLeakCountsCompletedAttemptsWithoutResolvers(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.Checkers.Dns.Leak.Times = 3
	cfg.Checkers.Dns.Leak.Workers = 1
	cfg.Checkers.Dns.Leak.ParentDomain = "localhost:invalid" // Fail URL construction locally without network requests.
	cfg.Checkers.Dns.Resolve.Providers = nil

	t.Cleanup(config.Override(cfg))
	completed := 0
	err := Plan{Dns: true}.Prepare().Run(t.Context(), func(update Update) {
		if update.Kind == EventResolver && update.Task == TaskDnsLeak {
			completed++
			if len(update.Result.Dns.Leak.Items) != 0 {
				t.Errorf("an unsuccessful attempt reported resolvers: %+v", update.Result.Dns.Leak)
			}
		}
	})
	if err != nil || completed != 3 {
		t.Fatalf("expected three completed attempts, got %d, error %v", completed, err)
	}
}

func TestWebhostTimeout(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		t.Run(format, func(t *testing.T) {
			cfg := testutil.WebhostConfig(t)
			cfg.Checkers.Webhost.FarmTimeout = time.Nanosecond
			cfg.Checkers.Webhost.Sections = []config.WebhostSection{{
				Name: "section", Targets: []config.WebhostTarget{{Filter: `subnet("127.0.0.1/32")`}},
			}}
			cfg.All.Checkers = []string{"webhost"}
			t.Cleanup(config.Override(cfg))
			report, runErr := runPlan(t.Context(), ConfiguredPlan().Prepare(), nil)
			if runErr != nil {
				t.Fatal(runErr)
			}
			file := filepath.Join(t.TempDir(), "report."+format)
			if _, err := report.WriteFile(file, format); err != nil {
				t.Fatal(err)
			}
			body, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			prefix := "{\n  \"Version\": 1,\n"
			if format == "yaml" {
				prefix = "version: 1\n"
			}
			if !bytes.HasPrefix(body, []byte(prefix)) {
				t.Fatalf("report should begin with version 1: %s", body)
			}
			report, err = Import(file)
			if err != nil {
				t.Fatal(err)
			}
			section, ok := report.Webhost["section"]
			if !ok || !section.FarmTimeout || !reflect.DeepEqual(section.Items, []WebhostItemDto{}) {
				t.Fatalf("expected a timed-out section with an empty list of items: %s", body)
			}
		})
	}
}

func TestWebhostSectionStatusSurvivesExport(t *testing.T) {
	t.Cleanup(config.Override(testutil.WebhostConfig(t)))
	plan := Plan{Webhost: []config.WebhostSection{
		{Name: "empty"},
		{Name: "broken", Targets: []config.WebhostTarget{{Filter: ")"}}},
	}}
	report, err := runPlan(t.Context(), plan.Prepare(), nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, format := range []string{"json", "yaml"} {
		body, err := report.Encode(format)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "report."+format)
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		imported, err := Import(path)
		if err != nil {
			t.Errorf("%s: %v", format, err)
			continue
		}
		if group := imported.Webhost["empty"]; group.Items == nil || len(group.Items) != 0 || group.FarmTimeout {
			t.Errorf("%s: expected a successful, empty group, got %+v", format, group)
		}
		if group := imported.Webhost["broken"]; group.Status == nil || group.Status.Code != "ERR" || len(group.Items) != 0 {
			t.Errorf("%s: expected a failed, empty group, got %+v", format, group)
		}
	}
}

func TestWebhostDiscoveryCountsResults(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	t.Cleanup(config.Override(cfg))
	const runTimeout = 3 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
	defer cancel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	port := server.Listener.Addr().(*net.TCPAddr).Port
	plan := Plan{Webhost: []config.WebhostSection{{
		Name: "sample",
		Targets: []config.WebhostTarget{
			{Name: "first", Filter: `subnet("127.0.0.1/32")`, Count: 8, Port: port, Tcp1620skip: true, SiberianSkip: true},
			{Name: "second", Filter: `subnet("127.0.0.1/32")`, Count: 3, Port: port, Tcp1620skip: true, SiberianSkip: true},
			{Name: "empty", Filter: `subnet()`, Count: 9, Port: port},
		},
	}}}
	found, rows := 0, 0
	discoveryDone, finished := false, false
	report, err := runPlan(ctx, plan.Prepare(), func(update Update) {
		if discovery := update.HostDiscovery; discovery != nil {
			if update.Index != 0 || discovery.Found < found || discoveryDone {
				t.Errorf("invalid discovery update: %+v", discovery)
			}
			found, discoveryDone = discovery.Found, discovery.Done
		}
		if update.Result != nil {
			rows += len(update.Result.Webhost["sample"].Items)
		}
		if update.Task == TaskWebhost && update.Kind == EventTaskReady {
			if !discoveryDone || found != 2 || rows != found {
				t.Errorf("completion before discovery and results: found %d, ready %d, discovery done %v", found, rows, discoveryDone)
			}
			finished = true
		}
	})
	if err != nil || !finished || len(report.Webhost["sample"].Items) != 2 {
		t.Fatalf("unexpected webhost result: finished %v, error %v, report %+v", finished, err, report)
	}
}

func TestPlainDoesNotNeedLookupToDetectNxdomain(t *testing.T) {
	addr := testutil.DnsServer(t, "missing.example.")
	testutil.DnsConfig(t, fmt.Sprintf(`updater: {enabled: false}
data-dir: ./missing-data
checkers:
  dns:
    leak: {times: 0}
    resolve:
      check-system: false
      targets: [{host: missing.example., filter: 'as(64496)'}]
      providers: [{name: local, plain: {hosts: [%q]}}]
`, addr))
	report, err := runPlan(t.Context(), Plan{Dns: true}.Prepare(), nil)
	if err != nil {
		t.Fatal(err)
	}
	status := report.Dns.Plain.Providers["local"]
	if len(status) != 1 || ErrorFromReason(status[0].Reason) != dns.ErrNxdomainSpoofing {
		t.Fatalf("expected the NXDOMAIN result despite missing lookup data, got %+v", status)
	}
}

func TestDnsProviderStreamCompletion(t *testing.T) {
	task := PlannedTask{Task: TaskDnsDoh, Providers: []string{"first", "second"}}
	timeout := []error{dns.ErrProviderTimeout}
	unavailable := []error{inetlookup.ErrUnavailable, dns.ErrProviderTimeout}
	tests := []struct {
		name     string
		results  [][]error
		canceled bool
		state    State
		reason   error
	}{
		{name: "empty stream", state: StateError, reason: dns.ErrProbesIncomplete},
		{name: "incomplete takes precedence", results: [][]error{unavailable}, state: StateError, reason: dns.ErrProbesIncomplete},
		{name: "all unavailable", results: [][]error{unavailable, unavailable}, state: StateError, reason: inetlookup.ErrUnavailable},
		{name: "partial metadata and timeout", results: [][]error{unavailable, nil}, state: StateTimeout},
		{name: "provider timeout", results: [][]error{nil, timeout}, state: StateTimeout},
		{name: "success", results: [][]error{nil, nil}, state: StateOk},
		{name: "canceled", results: [][]error{timeout}, canceled: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			providers := make(chan dns.ProviderResult, len(tt.results))
			for i, findings := range tt.results {
				providers <- dns.ProviderResult{Provider: task.Providers[i], Errs: findings}
			}
			close(providers)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var completions []Update
			collectDnsProviders(ctx, providers, task, func(update Update) {
				if update.Kind == EventTaskReady {
					completions = append(completions, update)
				} else if tt.canceled {
					cancel()
				}
			})
			if tt.canceled {
				if len(completions) != 0 {
					t.Fatalf("canceled DNS section emitted completion: %+v", completions)
				}
				return
			}
			if len(completions) != 1 {
				t.Fatalf("expected one completion, got %+v", completions)
			}
			done := completions[0]
			status := done.Result.Dns.Doh.Status
			if done.State != tt.state || ErrorFromReason(status.Reason) != tt.reason {
				t.Fatalf("unexpected completion: %+v, %+v", done.Progress, status)
			}
		})
	}
}

func TestDuplicateWebhostSectionsInPlan(t *testing.T) {
	plan := Plan{Webhost: []config.WebhostSection{{Name: "same"}, {Name: "same"}}}
	emitted := false
	report, err := runPlan(t.Context(), plan.Prepare(), func(Update) { emitted = true })
	if err == nil || emitted || len(report.Webhost) != 0 {
		t.Fatalf("duplicate sections should be rejected before execution, got report %+v, error %v", report, err)
	}
}

func TestRunCompletionBelongsToExecutor(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (Plan{}).Prepare().Run(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled run: %v", err)
	}
	if err := (Plan{Webhost: []config.WebhostSection{{Name: "same"}, {Name: "same"}}}).Prepare().Run(t.Context(), nil); err == nil {
		t.Fatal("invalid run unexpectedly succeeded")
	}
	if err := (Plan{}).Prepare().Run(t.Context(), nil); err != nil {
		t.Fatalf("completed run: %v", err)
	}
}

func TestPreparedPlanKeepsDnsWorkFromPreparation(t *testing.T) {
	cfg := testutil.DnsConfig(t, "{}")
	cfg.Checkers.Dns.Leak.Times = 0
	cfg.Checkers.Dns.Resolve.CheckSystem = false
	cfg.Checkers.Dns.Resolve.Providers = nil
	t.Cleanup(config.Override(cfg))
	prepared := (Plan{Dns: true}).Prepare()
	cfg.Checkers.Dns.Leak.Times = 1
	t.Cleanup(config.Override(cfg))
	report, err := runPlan(t.Context(), prepared, nil)
	if err != nil || report.Dns != nil || len(prepared.Tasks()) != 0 {
		t.Fatalf("prepared plan ran newly configured DNS work: %+v, %v", report, err)
	}
}

func TestPreparedPlanOwnsTaskData(t *testing.T) {
	testutil.DnsConfig(t, `checkers:
  dns:
    leak: {times: 0}
    resolve:
      check-system: false
      targets: [{host: example.invalid}]
      providers:
        - name: local
          plain: {hosts: ["127.0.0.1:53"]}
`)
	targets := []config.WebhostTarget{{Name: "first", Count: 3}}
	plan := Plan{Dns: true, Webhost: []config.WebhostSection{{Name: "sample", Targets: targets}}}
	prepared := plan.Prepare()

	plan.Webhost[0].Name = "changed"
	targets[0].Count = 99
	tasks := prepared.Tasks()
	if len(tasks) != 2 || tasks[0].Task != TaskDnsPlain || !slices.Equal(tasks[0].Providers, []string{"local"}) {
		t.Fatalf("unexpected prepared tasks: %+v", tasks)
	}
	tasks[0].Providers[0] = "changed"
	tasks[1].Section = "changed"

	tasks = prepared.Tasks()
	if tasks[0].Providers[0] != "local" || tasks[1].Section != "sample" {
		t.Fatalf("mutating the caller's data changed the task list: %+v", tasks)
	}
	if section := prepared.webhost[0]; section.Name != "sample" || section.Targets[0].Count != 3 {
		t.Fatalf("mutating the source plan changed the Webhost work: %+v", section)
	}
}

func TestDohReportPreservesTransportFailureWithHttpStatus(t *testing.T) {
	statuses := dnsStatuses([]error{dns.ErrDohNon2xxResp, inetutil.ErrTcpReadTimeout})
	if len(statuses) != 2 || ErrorFromReason(statuses[0].Reason) != dns.ErrDohNon2xxResp ||
		ErrorFromReason(statuses[1].Reason) != inetutil.ErrTcpReadTimeout {
		t.Fatalf("DoH report lost a finding: %+v", statuses)
	}
}

func TestAllDoesNotReportSuccessForAnUnplannedDnsProbe(t *testing.T) {
	testutil.DnsConfig(t, `all: {checkers: [dns]}
checkers:
  dns:
    leak: {times: 0}
    resolve:
      whoami: {host: ""}
      targets: []
      providers:
        - name: local
          plain: {hosts: ["127.0.0.1:53"]}
          doh: {hosts: ["127.0.0.1"]}
`)
	plan := ConfiguredPlan().Prepare()
	report, err := runPlan(t.Context(), plan, nil)
	if len(plan.Tasks()) != 0 || report.Dns != nil || err != nil {
		t.Fatalf("unplanned DNS probes became results: tasks=%v, DNS=%+v, err=%v", plan.Tasks(), report.Dns, err)
	}
}

func TestCanceledTaskPublishesPartialResultWithoutCompleting(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.Checkers.Dns.Leak.Times = 1
	cfg.Checkers.Dns.Leak.Workers = 1
	cfg.Checkers.Dns.Leak.ParentDomain = "localhost:invalid"
	t.Cleanup(config.Override(cfg))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var events []EventKind
	err := (Plan{Dns: true}).Prepare().Run(ctx, func(update Update) {
		events = append(events, update.Kind)
		if update.Kind == EventResolver {
			cancel()
		}
		if update.Kind == "" && (update.State != StateRunning || update.Task != TaskDnsLeak || update.Result == nil || update.Result.Dns.Leak == nil) {
			t.Errorf("partial task lost its result: %+v", update)
		}
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(events, []EventKind{EventStarted, EventResolver, ""}) {
		t.Fatalf("canceled task sent unexpected updates: %v, %v", err, events)
	}
}

func TestWebhostProbeOrderAndReportParity(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.InetUtil.Fingerprint = "firefox"
	cfg.Checkers.Webhost.SiberianFingerprint = "chrome"
	cfg.Checkers.Webhost.Tcp1620nBytes = 65_536
	cfg.Checkers.Webhost.TcpReadTimeout = 300 * time.Millisecond
	cfg.Checkers.Webhost.TcpWriteTimeout = time.Second
	cfg.Checkers.Webhost.TlsHandshakeTimeout = time.Second
	t.Cleanup(config.Override(cfg))

	const original = "target.example"
	var mu sync.Mutex
	var phases []string
	record := func(phase string) {
		mu.Lock()
		phases = append(phases, phase)
		mu.Unlock()
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r.Method)
		if r.Method == http.MethodPost {
			if n, err := io.Copy(io.Discard, r.Body); n != 65_536 || err != nil {
				t.Errorf("POST body: %d bytes, %v", n, err)
			}
			<-r.Context().Done()
		}
	}))
	server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		if slices.Contains(hello.SupportedCurves, tls.X25519MLKEM768) {
			if hello.ServerName != original {
				t.Errorf("Siberian SNI = %q, want %q", hello.ServerName, original)
			}
			record("Siberian")
		}
		return nil, nil
	}}
	server.StartTLS()
	defer server.Close()
	const section = "combined"
	for _, tc := range []struct {
		name                 string
		skipL4, skipSiberian bool
		order                []string
	}{
		{"both", false, false, []string{"HEAD", "POST", "Siberian", "Siberian", "Siberian", "Siberian"}},
		{"only L4", false, true, []string{"HEAD", "POST"}},
		{"only Siberian", true, false, []string{"HEAD", "Siberian", "Siberian", "Siberian", "Siberian"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targets := []config.WebhostTarget{{
				Name: "target", Filter: `subnet("127.0.0.1/32")`, Port: server.Listener.Addr().(*net.TCPAddr).Port,
				Host: original, Sni: original, Tcp1620skip: tc.skipL4, SiberianSkip: tc.skipSiberian,
			}}
			assertPhases := func() {
				t.Helper()
				mu.Lock()
				defer mu.Unlock()
				if !slices.Equal(phases, tc.order) {
					t.Fatalf("saw %v, want %v", phases, tc.order)
				}
				phases = nil
			}
			standalone := webhost.Run(t.Context(), targets)
			rows := make([]webhost.Item, 0, 1)
			for row := range standalone.Out {
				rows = append(rows, row)
			}
			if status := <-standalone.Summary; status.Err != nil || len(rows) != 1 {
				t.Fatalf("standalone rows: %+v, summary: %+v", rows, status)
			}
			assertPhases()
			want := WebhostItem(rows[0])
			l4, siberian := "DETECTED", "OK"
			if tc.skipL4 {
				l4 = "SKIP"
			}
			if tc.skipSiberian {
				siberian = "SKIP"
			}
			if want.Alive.Code != "OK" || want.Tcp1620.Code != l4 || want.Siberian.Code != siberian {
				t.Fatalf("unexpected verdicts: Alive=%+v L4=%+v Siberian=%+v", want.Alive, want.Tcp1620, want.Siberian)
			}
			plan := Plan{CidrWhitelist: true, Webhost: []config.WebhostSection{{Name: section, Targets: targets}}}
			report, err := runPlan(t.Context(), plan.Prepare(), nil)
			if err != nil || len(report.Webhost[section].Items) != 1 {
				t.Fatalf("combined run: %+v, %v", report, err)
			}
			assertPhases()
			got := report.Webhost[section].Items[0]
			if !statusEqual(got.Alive, want.Alive) || !statusEqual(got.Tcp1620, want.Tcp1620) || !statusEqual(got.Siberian, want.Siberian) {
				t.Fatalf("combined run changed verdicts: got %+v, want %+v", got, want)
			}
		})
	}
}

func TestCancelAllDuringL4StopsWithoutDetection(t *testing.T) {
	cfg := testutil.WebhostConfig(t)
	cfg.InetUtil.Fingerprint = "firefox"
	const payload = 65_536
	cfg.Checkers.Webhost.Tcp1620nBytes = payload
	cfg.Checkers.Webhost.TcpReadTimeout = 10 * time.Second
	cfg.Checkers.Webhost.TcpWriteTimeout = time.Second
	t.Cleanup(config.Override(cfg))

	runCtx, timeout := context.WithTimeout(t.Context(), 3*time.Second)
	defer timeout()
	ctx, cancel := context.WithCancel(runCtx)
	defer cancel()
	received := make(chan struct{}, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if n, err := io.Copy(io.Discard, r.Body); n != payload || err != nil {
			t.Errorf("POST body: %d bytes, %v", n, err)
		}
		received <- struct{}{}
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()
	plan := (Plan{Webhost: []config.WebhostSection{{Name: "test", Targets: []config.WebhostTarget{{
		Name: "local", Filter: `subnet("127.0.0.1/32")`, Port: server.Listener.Addr().(*net.TCPAddr).Port,
		Host: "target.example", Sni: "target.example", SiberianSkip: true,
	}}}}}).Prepare()
	report := NewReport()
	err := plan.Run(ctx, func(update Update) {
		if update.Kind == EventTaskReady {
			t.Error("canceled check was marked ready")
		}
		if update.Result != nil {
			report.Merge(update.Result)
		}
	})
	if len(received) != 1 || !errors.Is(err, context.Canceled) {
		t.Fatalf("after POST: received=%d, err=%v", len(received), err)
	}
	for _, host := range report.Webhost["test"].Items {
		if host.Tcp1620.Code == "DETECTED" || host.Tcp1620.Code != "CANCELED" || host.Tcp1620.Reason != "CANCELED" {
			t.Fatalf("canceled L4 probe got unexpected status: %+v", host)
		}
	}
}

func TestCollectDnsSystemStatusesMergeAndCancel(t *testing.T) {
	task := PlannedTask{Task: TaskDnsSystem}
	out := make(chan dns.ProviderResult, 1)
	out <- dns.ProviderResult{
		Provider: "System",
		Errs:     []error{dns.ErrResolveSpoofing},
		Findings: []dns.Finding{{
			Err:      dns.ErrResolveSpoofing,
			Endpoint: "system",
			Detail:   "www.instagram.com -> 127.0.0.2 (loopback)",
		}},
	}
	close(out)

	report := NewReport()
	var ready Update
	collectDnsSystem(t.Context(), out, task, func(u Update) {
		ready = u
		if u.Result != nil {
			report.Merge(u.Result)
		}
	})
	if ready.Kind != EventTaskReady || ready.Task != TaskDnsSystem || ready.State != StateOk ||
		report.Dns == nil || report.Dns.System == nil || len(report.Dns.System.Statuses) != 1 ||
		ErrorFromReason(report.Dns.System.Statuses[0].Reason) != dns.ErrResolveSpoofing {
		t.Fatalf("unexpected system completion: ready=%+v, system=%+v", ready, report.Dns)
	}

	canceled := NewReport()
	PreparedPlan{tasks: []PlannedTask{task}}.FinalizeCanceled(canceled, nil)
	if canceled.Dns == nil || canceled.Dns.System == nil || canceled.Dns.System.Status.Code != "CANCELED" ||
		len(canceled.Dns.System.Statuses) != 1 || canceled.Dns.System.Statuses[0].Code != "CANCELED" {
		t.Fatalf("unexpected canceled system report: %+v", canceled.Dns)
	}
}

func TestFullcheckDnsLeakReusesWhoamiExit(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/ip" {
			fmt.Fprint(w, `"31.44.8.1"`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	cfg := testutil.WebhostConfig(t)
	configtest.UseGeolite(t, cfg, "../../inetlookup/testdata/geolite2_csv")
	cfg.Checkers.Whoami.Timeout = 3 * time.Second
	cfg.InetLookup.YandexApiUrl = server.URL + "/"
	cfg.InetLookup.MailApiUrl = server.URL + "/"
	cfg.InetLookup.RipeApiUrl = server.URL + "/"
	cfg.Checkers.Dns.Leak.Times = 1
	cfg.Checkers.Dns.Leak.Workers = 1
	cfg.Checkers.Dns.Leak.ParentDomain = "localhost:invalid"
	cfg.Checkers.Dns.Resolve.CheckSystem = false
	cfg.Checkers.Dns.Resolve.Providers = nil
	t.Cleanup(config.Override(cfg))

	report, err := runPlan(t.Context(), Plan{Whoami: true, Dns: true}.Prepare(), nil)
	if err != nil {
		t.Fatalf("runPlan failed: %v", err)
	}
	if report.Whoami == nil || report.Whoami.Ip != "31.44.8.1" || report.Whoami.Asn != "AS200351" {
		t.Fatalf("unexpected whoami result: %+v", report.Whoami)
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("external IP requests = %d, want 1 (DNS leak must reuse whoami exit)", n)
	}
}

func TestDnsLeakIgnoresTransientAttemptErrorWhenResolversFound(t *testing.T) {
	t.Run("partial failure", func(t *testing.T) {
		attempts := make(chan dns.LeakResult, 2)
		attempts <- dns.LeakResult{Err: errors.New("dial tcp: lookup abc.dns4.browserleaks.net: no such host")}
		attempts <- dns.LeakResult{Items: []inetlookup.IpInfoStrings{{Ip: "1.1.1.1", Asn: "AS13335", Location: "DE"}}}
		close(attempts)

		report := NewReport()
		var ready Update
		collectDnsLeak(t.Context(), attempts, nil, PlannedTask{Task: TaskDnsLeak, Attempts: 2}, func(u Update) {
			if u.Result != nil {
				report.Merge(u.Result)
			}
			if u.Kind == EventTaskReady {
				ready = u
			}
		})
		if ready.State != StateOk || report.Dns == nil || report.Dns.Leak == nil ||
			report.Dns.Leak.Status.Code != "OK" || report.Dns.Leak.Verdict == nil || report.Dns.Leak.Verdict.Msg != "Non-RU DNS" {
			t.Fatalf("unexpected partial failure result: ready=%+v, leak=%+v", ready, report.Dns)
		}
	})

	t.Run("total failure", func(t *testing.T) {
		attempts := make(chan dns.LeakResult, 2)
		attempts <- dns.LeakResult{Err: errors.New("dial tcp: lookup abc.dns4.browserleaks.net: no such host")}
		attempts <- dns.LeakResult{Err: errors.New("context deadline exceeded")}
		close(attempts)

		report := NewReport()
		var ready Update
		collectDnsLeak(t.Context(), attempts, nil, PlannedTask{Task: TaskDnsLeak, Attempts: 2}, func(u Update) {
			if u.Result != nil {
				report.Merge(u.Result)
			}
			if u.Kind == EventTaskReady {
				ready = u
			}
		})
		if ready.State != StateError || report.Dns == nil || report.Dns.Leak == nil || report.Dns.Leak.Status.Code != "ERR" {
			t.Fatalf("unexpected total failure result: ready=%+v, leak=%+v", ready, report.Dns)
		}
	})
}
