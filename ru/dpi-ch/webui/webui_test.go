package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/checkmenu"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/configtest"
)

func socketUrl(serverUrl string) string {
	return "ws" + strings.TrimPrefix(serverUrl, "http") + socketPath()
}

func reportUrl(serverUrl, filename string) string {
	const placeholder = "{" + reportFileParam + "}"
	return serverUrl + strings.Replace(reportPath(), placeholder, filename, 1)
}

func readSnapshot(t *testing.T, store *runStore) (state, <-chan struct{}) {
	t.Helper()
	snapshot, changed, err := store.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return snapshot, changed
}

func TestWebRunLifecycle(t *testing.T) {
	const (
		maxSnapshotBytes = 1_048_576
		testTimeout      = 10 * time.Second
	)

	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()
	started := make(chan chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		release := make(chan struct{})
		started <- release
		select {
		case <-req.Context().Done():
		case <-release:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer target.Close()

	cfg := configtest.OverrideYaml(t, fmt.Sprintf(`all:
  checkers: [cidrwhitelist]
checkers:
  cidrwhitelist:
    regular: [%q]
    whitelisted: []
`, target.URL))
	configPath := cfg.Path

	store := newRunStore()
	assets := fstest.MapFS{"index.html": {Data: []byte("dpich")}}
	server := httptest.NewServer(webHandler(ctx, store, assets))
	defer server.Close()

	connect := func() *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, socketUrl(server.URL), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		conn.SetReadLimit(maxSnapshotBytes)
		return conn
	}
	request := func(conn *websocket.Conn, cmd command) response {
		t.Helper()
		if err := wsjson.Write(ctx, conn, cmd); err != nil {
			t.Fatal(err)
		}
		for {
			var msg response
			if err := wsjson.Read(ctx, conn, &msg); err != nil {
				t.Fatal(err)
			}
			if msg.Id == cmd.Id {
				return msg
			}
		}
	}
	readRun := func(msg response) run {
		t.Helper()
		if msg.State == nil || msg.State.Run == nil {
			t.Fatal("run missing from snapshot")
		}
		var r run
		if err := json.Unmarshal(msg.State.Run, &r); err != nil {
			t.Fatal(err)
		}
		return r
	}

	send := func(conn *websocket.Conn, cmd command) response {
		t.Helper()
		reply := request(conn, cmd)
		if reply.Error != "" {
			t.Fatal(reply.Error)
		}
		return reply
	}

	first := connect()
	var initial response
	if err := wsjson.Read(ctx, first, &initial); err != nil {
		t.Fatal(err)
	}
	if initial.State == nil || initial.State.Server.ConfigPath != configPath ||
		initial.State.Server.DataPath != config.Get().DataDir || initial.State.Server.StartedAt.IsZero() {
		t.Fatalf("unexpected server information: %+v", initial.State)
	}
	firstStart := send(first, command{Id: 1, Action: "start", Check: "all"})
	r := readRun(firstStart)
	id := r.Id
	if r.Status != runRunning {
		t.Fatalf("start reply did not include the active run: %+v", r)
	}
	if !validRunId(id) {
		t.Fatalf("invalid run ID %q", id)
	}
	waitForStart := func() chan struct{} {
		t.Helper()
		select {
		case <-ctx.Done():
			t.Fatal("checker did not start")
			return nil
		case release := <-started:
			return release
		}
	}
	release := waitForStart()
	_ = first.CloseNow()

	readState := func(conn *websocket.Conn) run {
		t.Helper()
		var msg response
		if err := wsjson.Read(ctx, conn, &msg); err != nil {
			t.Fatal(err)
		}
		return readRun(msg)
	}

	second := connect()
	observed := readState(second)
	if observed.Id != id || observed.Status != "running" || observed.Steps[0].Ready {
		t.Fatalf("unexpected running snapshot: %+v", observed)
	}
	if repeated := send(second, command{Id: 1, Action: "start", Check: "all"}); readRun(repeated).Id != id {
		t.Fatalf("retry replaced the active run: %+v", repeated)
	}
	if competing := request(second, command{Id: 2, Action: "start", Check: "cidr"}); competing.Error != errCheckRunning || competing.State != nil {
		t.Fatalf("a different check looked like a successful start: %+v", competing)
	}
	close(release)
	for observed.Status == "running" {
		var msg response
		if err := wsjson.Read(ctx, second, &msg); err != nil {
			t.Fatal(err)
		}
		observed = readRun(msg)
	}
	if observed.Status != "done" || !observed.Steps[0].Ready || observed.Data.CidrWhitelist.Status.Code != "NOT_DETECTED" {
		t.Fatalf("unexpected finished snapshot: %+v", observed)
	}

	for _, ext := range []string{".json", ".yaml"} {
		url := reportUrl(server.URL, id+ext)
		resp, err := server.Client().Get(url)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s download: HTTP %d, %v", ext, resp.StatusCode, err)
		}
		file := filepath.Join(t.TempDir(), "results"+ext)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := fullcheck.Import(file); err != nil {
			t.Fatal(err)
		}
	}

	restarted, _ := readSnapshot(t, newRunStore())
	if restarted.Run != nil {
		t.Fatalf("run survived a server restart: %+v", restarted)
	}
	resp, err := server.Client().Get(server.URL + routes.Pages.Run)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deep link returned HTTP %d", resp.StatusCode)
	}

	secondStart := send(second, command{Id: 3, Action: "start", Check: "all"})
	waitForStart()
	observed = readRun(secondStart)
	another := observed.Id
	if observed.Status != runRunning || another == id {
		t.Fatalf("unexpected replacement run: %+v", observed)
	}
	expiredReport, err := server.Client().Get(reportUrl(server.URL, id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	expiredReport.Body.Close()
	if expiredReport.StatusCode != http.StatusNotFound {
		t.Fatalf("evicted report returned HTTP %d", expiredReport.StatusCode)
	}
	send(second, command{Id: 4, Action: "cancel", RunId: another})
	for observed.Status == "running" {
		var msg response
		if err := wsjson.Read(ctx, second, &msg); err != nil {
			t.Fatal(err)
		}
		observed = readRun(msg)
	}
	if observed.Status != runStopped || observed.Steps[0].Ready || observed.Data.CidrWhitelist != nil {
		t.Fatalf("cancelled check was reported as ready: %+v", observed)
	}

	// Shutdown can be requested from another tab.
	activeId := readRun(send(second, command{Id: 5, Action: "start", Check: "all"})).Id
	waitForStart()
	other := connect()
	if r := readState(other); r.Id != activeId || r.Status != runRunning {
		t.Fatalf("new tab did not receive the running check: %+v", r)
	}
	send(other, command{Id: 1, Action: "shutdown"})
	for observed.Id != activeId || observed.Status == runRunning {
		observed = readState(second)
	}
	if observed.Status != runStopped || observed.Steps[0].Ready {
		t.Fatalf("shutdown acknowledged before the run stopped: %+v", observed)
	}
	send(other, command{Id: 2, Action: "shutdown"})
}

func TestBrowserRoutes(t *testing.T) {
	handler := webHandler(t.Context(), newRunStore(), fstest.MapFS{
		"index.html": {Data: []byte("dpi-ch")},
	})
	for path, want := range map[string]int{
		routes.Pages.Checks: http.StatusOK,
		routes.Pages.Report: http.StatusOK, routes.Pages.Report + "/": http.StatusOK,
		routes.Pages.Run: http.StatusOK, routes.Pages.Run + "/": http.StatusOK,
		routes.Pages.Server: http.StatusOK, routes.Pages.Server + "/": http.StatusOK,
		"/reports": http.StatusNotFound, "/reports/": http.StatusNotFound,
		"/runs/" + newRunId(): http.StatusNotFound,
		"/assets/missing.js":  http.StatusNotFound, routes.API.Prefix + "/missing": http.StatusNotFound,
	} {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:8095"
		handler.ServeHTTP(res, req)
		if res.Code != want || want == http.StatusOK && res.Body.String() != "dpi-ch" {
			t.Errorf("GET %s returned %d, want %d (%q)", path, res.Code, want, res.Body)
		}
	}
}

func TestLocalHost(t *testing.T) {
	for _, host := range []string{
		"localhost", "LOCALHOST.:8095", "127.0.0.1:8095", "10.1.0.1",
		"172.16.0.1", "192.168.0.114:8095", "169.254.1.1", "100.64.0.1",
		"[::1]", "[fd00::1]:8095", "[fe80::1]", "[::ffff:192.168.0.114]:8095",
	} {
		if !isLocalHost(host) {
			t.Errorf("rejected local host %q", host)
		}
	}
	for _, host := range []string{
		"", "example.test", "localhost.example.test", "127.0.0.1.example.test",
		"8.8.8.8", "[2606:4700::1111]", "0.0.0.0", "[::]", "224.0.0.1",
		"localhost:", "localhost:65536", "localhost:0", "[localhost]:80",
		"[192.168.0.114]:80", "[::1", "::1", "[fe80::1%eth0]:80", "127.1",
	} {
		if isLocalHost(host) {
			t.Errorf("accepted nonlocal or invalid host %q", host)
		}
	}
}

func TestHostGuardCoversAllRoutes(t *testing.T) {
	handler := webHandler(t.Context(), newRunStore(), fstest.MapFS{
		"index.html": {Data: []byte("dpi-ch")},
	})
	for _, path := range []string{routes.Pages.Checks, routes.Pages.Server, "/assets/bundle.js", socketPath(), reportUrl("", newRunId()+".json")} {
		req := httptest.NewRequest(http.MethodGet, "http://untrusted.test"+path, nil)
		req.Header.Set("X-Forwarded-Host", "localhost")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusMisdirectedRequest {
			t.Errorf("GET %s with an untrusted host returned %d", path, res.Code)
		}
	}
}

func TestWebSocketRejectsCrossOrigin(t *testing.T) {
	handler := webHandler(t.Context(), newRunStore(), nil)
	server := httptest.NewServer(handler)
	defer server.Close()
	for _, header := range []http.Header{
		{"Origin": {"http://untrusted.test"}},
		{"Origin": {"https" + strings.TrimPrefix(server.URL, "http")}},
		{"Origin": {server.URL + "/path"}},
		{"Origin": {server.URL, "http://untrusted.test"}},
		{"Origin": {"null"}},
		{"Sec-Fetch-Site": {"cross-site"}},
	} {
		conn, resp, err := websocket.Dial(t.Context(), socketUrl(server.URL),
			&websocket.DialOptions{HTTPHeader: header})
		if err == nil {
			_ = conn.CloseNow()
		}
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("unexpected WebSocket handshake result with %v: response %v, error %v", header, resp, err)
		}
	}
	conn, _, err := websocket.Dial(t.Context(), socketUrl(server.URL),
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": {server.URL}, "Sec-Fetch-Site": {"same-origin"}}})
	if err != nil {
		t.Fatalf("same-origin WebSocket rejected: %v", err)
	}
	_ = conn.CloseNow()
}

func TestCommandValidation(t *testing.T) {
	for _, payload := range []string{
		`{"id":1,"action":"start","check":"all","unknown":true}`,
		`{"id":1,"action":"shutdown"} {}`,
		`{"id":0,"action":"shutdown"}`,
		`{"id":1,"action":"shutdown","check":"all"}`,
		`{"id":1,"action":"watch"}`,
		`{"id":1,"action":"start","check":"all","run_id":"invalid"}`,
		`{"id":1,"action":"cancel","run_id":"invalid"}`,
		`{"id":1,"action":"unknown"}`,
	} {
		cmd, err := decodeCommand([]byte(payload))
		if err == nil && cmd.valid() {
			t.Errorf("accepted invalid command: %s", payload)
		}
	}
	cmd, err := decodeCommand([]byte(`{"id":1,"action":"shutdown"}`))
	if err != nil || !cmd.valid() {
		t.Fatalf("rejected valid command: %v", err)
	}
}

func TestAllProgressSnapshot(t *testing.T) {
	cfg := config.Clone()
	cfg.Checkers.Dns.Leak.Times = 1
	cfg.Checkers.Dns.Resolve.Providers = nil
	t.Cleanup(config.Override(cfg))
	store := newRunStore()
	r := &run{
		Id: newRunId(), Kind: "all", Status: runRunning,
		Steps: planSteps((fullcheck.Plan{
			Whoami: true, CidrWhitelist: true, Dns: true,
			Webhost: []config.WebhostSection{{Name: "first"}, {Name: "second"}, {Name: "third"}, {Name: "custom"}},
		}).Prepare().Tasks()),
		Data: fullcheck.NewReport(),
	}
	store.latest = r
	store.apply(r, fullcheck.Update{Progress: fullcheck.Progress{Kind: fullcheck.EventStarted}})
	store.apply(r, fullcheck.Update{Progress: fullcheck.Progress{
		Kind: fullcheck.EventTaskReady, Task: fullcheck.TaskDnsLeak, State: fullcheck.StateTimeout,
	}})
	store.apply(r, fullcheck.Update{Progress: fullcheck.Progress{
		Kind: fullcheck.EventTaskReady, Task: fullcheck.TaskWebhost, Index: 3, State: fullcheck.StateOk,
	}})
	const resolverEvent = fullcheck.EventResolver
	store.apply(r, fullcheck.Update{Progress: fullcheck.Progress{
		Kind: resolverEvent, Task: fullcheck.TaskDnsLeak,
	}})
	store.apply(r, fullcheck.Update{Progress: fullcheck.Progress{Kind: fullcheck.EventDiscovery, Task: fullcheck.TaskWebhost}, HostDiscovery: &fullcheck.HostDiscovery{Found: 2}})
	store.apply(r, fullcheck.Update{
		Progress: fullcheck.Progress{Task: fullcheck.TaskWhoami},
		Result:   &fullcheck.ReportDto{Whoami: &fullcheck.WhoamiDto{Ip: "192.0.2.1"}},
	})

	snapshot, _ := readSnapshot(t, store)
	var observed run
	if err := json.Unmarshal(snapshot.Run, &observed); err != nil {
		t.Fatal(err)
	}
	if len(observed.Steps) != 7 || observed.LastEvent == nil ||
		*observed.LastEvent != (runEvent{Code: resolverEvent, Kind: "dns", Part: "leak"}) {
		t.Fatalf("unexpected ALL progress: %+v", observed)
	}
	if observed.Data.Dns != nil {
		t.Fatalf("unexpected DNS progress before any results: %+v", observed)
	}
	if observed.Data.Whoami == nil || observed.Data.Whoami.Ip != "192.0.2.1" {
		t.Fatalf("canceled task lost its partial data: %+v", observed.Data)
	}
	ready := 0
	for _, step := range observed.Steps {
		if step.Ready {
			ready++
		}
		if step.Part == "leak" && (!step.Ready || step.State != "timeout") {
			t.Errorf("DNS Leak timeout was lost: %+v", step)
		}
		if step.Group == "custom" && !step.Ready {
			t.Errorf("custom Webhost group is still pending: %+v", step)
		}
	}
	if ready != 2 {
		t.Errorf("got %d ready steps, want 2", ready)
	}
}

func TestInitialDnsProgress(t *testing.T) {
	configtest.OverrideYaml(t, `checkers:
  dns:
    leak: {times: 3}
    resolve:
      providers:
        - name: first
          plain: {hosts: ["1.1.1.1:53"]}
          doh: {hosts: ["example.test"]}
        - name: second
          plain: {hosts: ["8.8.8.8:53"]}
        - name: skipped
          plain: {hosts: []}
          doh: {hosts: []}
`)
	for _, checkId := range []string{"dns", "all", "whoami", "cidr"} {
		t.Run(checkId, func(t *testing.T) {
			store := newRunStore()
			i := slices.IndexFunc(store.checks, func(c checkmenu.Check) bool { return c.Id == checkId })
			if i < 0 {
				t.Fatal("check missing from catalog")
			}
			check := store.checks[i]
			r := newRun(check, check.Plan().Prepare().Tasks(), func() {})
			store.latest = r
			initial, _ := readSnapshot(t, store)
			var observed run
			if err := json.Unmarshal(initial.Run, &observed); err != nil {
				t.Fatal(err)
			}
			findDnsStep := func(part string) step {
				for _, s := range observed.Steps {
					if s.Kind == checkmenu.KindDns && s.Part == part {
						return s
					}
				}
				return step{}
			}
			if !check.Plan().Dns {
				if len(observed.Steps) != 1 || observed.Steps[0].Kind == checkmenu.KindDns {
					t.Fatalf("unexpected single-result plan: %+v", observed)
				}
				return
			}
			if !slices.Equal(findDnsStep("plain").Providers, []string{"first", "second"}) ||
				!slices.Equal(findDnsStep("doh").Providers, []string{"first"}) ||
				findDnsStep("system").Kind != checkmenu.KindDns ||
				findDnsStep("leak").Attempts != 3 || observed.DnsLeakAttemptsCompleted != 0 || observed.Data.Dns != nil {
				t.Fatalf("DNS plan missing from first snapshot: %+v", observed)
			}
			for range 2 {
				store.apply(r, fullcheck.Update{
					Progress: fullcheck.Progress{Kind: fullcheck.EventResolver, Task: fullcheck.TaskDnsLeak},
					Result:   &fullcheck.ReportDto{Dns: &fullcheck.DnsDto{Leak: &fullcheck.DnsLeakDto{}}},
				})
			}
			partial, _ := readSnapshot(t, store)
			if err := json.Unmarshal(partial.Run, &observed); err != nil {
				t.Fatal(err)
			}
			if observed.DnsLeakAttemptsCompleted != 2 || findDnsStep("leak").Attempts != 3 {
				t.Fatalf("DNS leak attempt progress lost: %+v", observed)
			}
		})
	}
}

func TestWebhostDiscoveryInSnapshot(t *testing.T) {
	store := newRunStore()
	r := &run{
		Id: newRunId(), Status: "running",
		Steps: planSteps((fullcheck.Plan{
			Webhost: []config.WebhostSection{
				{Name: "first", Targets: []config.WebhostTarget{{}, {Count: -1}, {Count: 3}}},
				{Name: "second", Targets: []config.WebhostTarget{{Count: 4}}},
			},
		}).Prepare().Tasks()),
		Data: fullcheck.NewReport(),
	}
	store.latest = r
	initial, changed := readSnapshot(t, store)
	repeated, _ := readSnapshot(t, store)
	if &initial.Run[0] != &repeated.Run[0] {
		t.Fatal("unchanged run was encoded twice")
	}
	var observed run
	if err := json.Unmarshal(initial.Run, &observed); err != nil {
		t.Fatal(err)
	}
	for i := range []int{0, 1} {
		step := observed.Steps[i]
		if step.HostsPlanned != 0 || step.HostsFound != 0 || step.DiscoveryDone {
			t.Fatalf("unexpected discovery state at start for step %d: %+v", i, step)
		}
	}

	store.apply(r, fullcheck.Update{
		Progress:      fullcheck.Progress{Kind: fullcheck.EventDiscovery, Task: fullcheck.TaskWebhost, Index: 1},
		HostDiscovery: &fullcheck.HostDiscovery{Found: 0, Planned: 4},
	})

	select {
	case <-changed:
	default:
		t.Fatal("the planned count update did not invalidate the snapshot")
	}
	snapshot, changed := readSnapshot(t, store)
	if &snapshot.Run[0] == &initial.Run[0] {
		t.Fatal("the planned update reused the previous snapshot")
	}
	observed = run{}
	if err := json.Unmarshal(snapshot.Run, &observed); err != nil {
		t.Fatal(err)
	}
	if s := observed.Steps[1]; s.HostsPlanned != 4 || s.HostsFound != 0 || s.DiscoveryDone {
		t.Fatalf("planned discovery state is incorrect: %+v", s)
	}

	store.apply(r, fullcheck.Update{
		Progress:      fullcheck.Progress{Kind: fullcheck.EventDiscovery, Task: fullcheck.TaskWebhost, Index: 1},
		HostDiscovery: &fullcheck.HostDiscovery{Found: 3, Planned: 4, Done: true},
	})

	select {
	case <-changed:
	default:
		t.Fatal("the new discovery count did not invalidate the snapshot")
	}
	snapshot, _ = readSnapshot(t, store)
	if &snapshot.Run[0] == &initial.Run[0] {
		t.Fatal("the latest update reused the previous snapshot")
	}
	observed = run{}
	if err := json.Unmarshal(snapshot.Run, &observed); err != nil {
		t.Fatal(err)
	}
	first, second := observed.Steps[0], observed.Steps[1]
	if first.HostsPlanned != 0 || first.HostsFound != 0 || first.DiscoveryDone ||
		second.HostsPlanned != 4 || second.HostsFound != 3 || !second.DiscoveryDone || second.Ready {
		t.Fatalf("discovery counts or completion are incorrect: %+v", observed.Steps)
	}
}

func TestLookupFailurePreservesIndependentResults(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ip.html" {
			fmt.Fprint(w, `(none)({"IpAddress":"192.0.2.42"})`)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer host.Close()
	hostPort := host.Listener.Addr().(*net.TCPAddr).Port

	configtest.OverrideYaml(t, fmt.Sprintf(`updater: {enabled: false}
data-dir: ./missing-data
inetlookup: {mail-api-url: %q}
all:
  checkers: [whoami, cidrwhitelist, dns, webhost]
checkers:
  cidrwhitelist:
    regular: [%q]
    whitelisted: []
  dns:
    leak: {times: 0}
    resolve:
      check-system: false
      doh-opt: {workers: 1}
      targets: [{host: probe.example.}]
      providers:
        - name: Filtered
          doh: {hosts: ["127.0.0.1"], filter: 'as(64496)'}
        - name: Independent
          doh: {hosts: ["::1"]}
  webhost:
    exclude-default-sections: true
    sections:
      - name: Cannot run
        targets: [{filter: 'as(64496)'}]
      - name: Without metadata
        targets: [{filter: 'subnet("127.0.0.1/32")', port: %d, tcp1620-skip: true, siberian-skip: true}]
`, target.URL+"/", target.URL, hostPort))

	const testTimeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), testTimeout)
	defer cancel()
	store := newRunStore()
	server := httptest.NewServer(webHandler(ctx, store, fstest.MapFS{}))
	defer server.Close()
	conn, _, err := websocket.Dial(ctx, socketUrl(server.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, command{Id: 1, Action: "start", Check: "all"}); err != nil {
		t.Fatal(err)
	}
	var completed run
	for completed.Status != runDone {
		var reply response
		if err := wsjson.Read(ctx, conn, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Error != "" {
			t.Fatal(reply.Error)
		}
		if reply.State != nil && reply.State.Run != nil {
			if err := json.Unmarshal(reply.State.Run, &completed); err != nil {
				t.Fatal(err)
			}
		}
	}
	whoami := completed.Data.Whoami
	if whoami == nil || whoami.Ip != "192.0.2.42" || fullcheck.ErrorFromReason(whoami.Status.Reason) != inetlookup.ErrUnavailable {
		t.Fatalf("expected the external IP with a metadata warning, got %+v", whoami)
	}
	available := completed.Data.Webhost["Without metadata"]
	if len(available.Items) != 1 || available.Items[0].IP != "127.0.0.1" ||
		available.Items[0].IpKind != inetutil.IpLoopback || available.Status != nil {
		t.Fatalf("expected the loopback Webhost result without a metadata warning, got %+v", available)
	}
	if cidr := completed.Data.CidrWhitelist; cidr == nil || cidr.Status.Code != "NOT_DETECTED" {
		t.Fatalf("independent CIDR result was lost: %+v", cidr)
	}
	issue := completed.Data.Webhost["Cannot run"].Status
	if issue == nil || fullcheck.ErrorFromReason(issue.Reason) != inetlookup.ErrUnavailable {
		t.Fatalf("expected a lookup error for Webhost, got %+v", issue)
	}
	dnsReport := completed.Data.Dns
	if dnsReport == nil || dnsReport.Doh == nil {
		t.Fatalf("expected DoH results, got %+v", dnsReport)
	}
	if status := dnsReport.Doh.Providers["Filtered"]; len(status) != 1 || fullcheck.ErrorFromReason(status[0].Reason) != inetlookup.ErrUnavailable {
		t.Fatalf("expected a lookup error for the filtered DoH provider, got %+v", status)
	}
	if status := dnsReport.Doh.Providers["Independent"]; len(status) != 1 || fullcheck.ErrorFromReason(status[0].Reason) != dns.ErrDohBootstrapEmpty {
		t.Fatalf("independent DoH result was lost: %+v", status)
	}
	if !completed.Downloadable {
		t.Fatal("the completed results cannot be downloaded")
	}

	link := reportUrl(server.URL, completed.Id+".json")
	for i := range 5 {
		resp, err := server.Client().Get(link)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if i == 4 {
			if resp.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("download limit returned %d", resp.StatusCode)
			}
			break
		}
		var report fullcheck.ReportDto
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("download returned %d: %s", resp.StatusCode, body)
		}
		if err := json.Unmarshal(body, &report); err != nil {
			t.Fatal(err)
		}
		if report.CidrWhitelist == nil || !reflect.DeepEqual(report.CidrWhitelist.Status, completed.Data.CidrWhitelist.Status) {
			t.Fatal("download did not retain the independent result")
		}
		if !reflect.DeepEqual(report.Whoami, whoami) || !reflect.DeepEqual(report.Webhost["Without metadata"], available) {
			t.Fatal("download did not retain the partial results")
		}
		if !reflect.DeepEqual(report.Dns, dnsReport) {
			t.Fatal("download did not retain the DNS results")
		}
		if !reflect.DeepEqual(report.Webhost["Cannot run"].Status, issue) {
			t.Fatal("download did not retain the Webhost error")
		}
	}
}

func TestMethodNotAllowedAndAssetCaching(t *testing.T) {
	handler := webHandler(t.Context(), newRunStore(), fstest.MapFS{
		"index.html":    {Data: []byte("dpi-ch")},
		"assets/app.js": {Data: []byte("console.log('ok')")},
	})
	for _, path := range []string{socketPath(), reportUrl("", newRunId()+".json"), routes.Pages.Server} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Host = "127.0.0.1:8095"
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusMethodNotAllowed || res.Header().Get("Allow") == "" {
			t.Errorf("POST %s returned %d (Allow=%q), want 405", path, res.Code, res.Header().Get("Allow"))
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	req.Host = "127.0.0.1:8095"
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("GET /assets/app.js returned %d with Cache-Control %q", res.Code, res.Header().Get("Cache-Control"))
	}
	if res.Header().Get("X-Content-Type-Options") != "nosniff" || res.Header().Get("X-Frame-Options") != "DENY" ||
		res.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("missing security headers on asset response: %v", res.Header())
	}

	for _, path := range []string{"/assets/", "/assets/missing.js"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:8095"
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusNotFound || strings.Contains(res.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("GET %s returned %d with Cache-Control %q, want 404 without immutable",
				path, res.Code, res.Header().Get("Cache-Control"))
		}
	}

	for _, path := range []string{
		reportUrl("", newRunId()+".txt"),
		reportUrl("", "not-a-run-id.json"),
		reportUrl("", newRunId()+".json"),
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "127.0.0.1:8095"
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusNotFound {
			t.Errorf("GET %s returned %d, want 404", path, res.Code)
		}
	}
}

func TestWebSocketOriginDefaultPortsRateAndBinaryFrames(t *testing.T) {
	for _, pair := range [][2]string{
		{"http://localhost", "localhost:80"},
		{"http://localhost:80", "localhost"},
		{"http://[::1]:80", "[::1]"},
	} {
		req := httptest.NewRequest(http.MethodGet, socketPath(), nil)
		req.Host = pair[1]
		req.Header.Set("Origin", pair[0])
		if !allowsSocketOrigin(req) {
			t.Errorf("rejected equivalent origin %q for Host %q", pair[0], pair[1])
		}
	}

	handler := webHandler(t.Context(), newRunStore(), nil)
	server := httptest.NewServer(handler)
	defer server.Close()

	// Binary frame must be rejected cleanly with InvalidFramePayloadData.
	conn, _, err := websocket.Dial(t.Context(), socketUrl(server.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	var initial response
	if err := wsjson.Read(t.Context(), conn, &initial); err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(t.Context(), websocket.MessageBinary, []byte("bin")); err != nil {
		t.Fatal(err)
	}
	_, _, err = conn.Read(t.Context())
	if websocket.CloseStatus(err) != websocket.StatusInvalidFramePayloadData {
		t.Errorf("expected StatusInvalidFramePayloadData after binary frame, got %v", err)
	}
	_ = conn.CloseNow()

	// Rapid WebSocket handshakes exceed connectBurst (15) and receive 429.
	var limited bool
	for range 20 {
		c, resp, err := websocket.Dial(t.Context(), socketUrl(server.URL), nil)
		if err == nil {
			_ = c.CloseNow()
			continue
		}
		if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("expected 429 Too Many Requests on rapid WebSocket handshakes")
	}
}

func TestPeerLimiterIPv6Slash64AndZone(t *testing.T) {
	limiter := newPeerLimiter(1, 2)
	now := time.Unix(1_700_000_000, 0)
	limiter.now = func() time.Time { return now }

	p1 := netip.MustParseAddr("2001:db8:1:2::1%eth0")
	p2 := netip.MustParseAddr("2001:db8:1:2::dead:beef%eth1")
	otherPrefix := netip.MustParseAddr("2001:db8:1:3::1")

	if !limiter.allow(p1) || !limiter.allow(p2) {
		t.Fatal("first two requests in the same /64 should fit within burst")
	}
	if limiter.allow(p2) {
		t.Fatal("third request in the same /64 across zone/IID must be rate-limited")
	}
	if !limiter.allow(otherPrefix) {
		t.Fatal("different /64 prefix should have an independent rate bucket")
	}
}

func TestDownloadReportSanitizesContentDisposition(t *testing.T) {
	configtest.OverrideYaml(t, `all:
  prefix: 'exports/res"ult_'
  ts-format: '2006-01-02'
`)
	store := newRunStore()
	runID := newRunId()
	store.latest = &run{
		Id:           runID,
		Date:         time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC),
		Data:         &fullcheck.ReportDto{},
		Downloadable: true,
	}

	handler := webHandler(t.Context(), store, nil)
	req := httptest.NewRequest(http.MethodGet, reportUrl("", runID+".json"), nil)
	req.Host = "127.0.0.1:8095"
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)

	if res.Code != http.StatusOK {
		t.Fatalf("download returned %d, want 200", res.Code)
	}
	disp := res.Header().Get("Content-Disposition")
	mediaType, params, err := mime.ParseMediaType(disp)
	if err != nil {
		t.Fatalf("invalid Content-Disposition %q: %v", disp, err)
	}
	if mediaType != "attachment" || params["filename"] != `res"ult_2026-03-15.json` {
		t.Fatalf("unexpected Content-Disposition %q -> type=%q params=%v", disp, mediaType, params)
	}
}

func TestShutdownWebServerWaitsForActiveSockets(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	store := newRunStore()
	var sockets sync.WaitGroup
	server := httptest.NewServer(newWebHandler(ctx, store, nil, &sockets))
	defer server.Close()

	conn, _, err := websocket.Dial(t.Context(), socketUrl(server.URL), nil)
	if err != nil {
		t.Fatal(err)
	}
	var initial response
	if err := wsjson.Read(t.Context(), conn, &initial); err != nil {
		t.Fatal(err)
	}
	_ = conn.CloseNow()

	// Simulate an active WebSocket handler that exits slightly after shutdown starts.
	released := make(chan struct{})
	sockets.Add(1)
	go func() {
		defer sockets.Done()
		time.Sleep(30 * time.Millisecond)
		close(released)
	}()

	cancel()
	if err := shutdownWebServer(server.Config, store, &sockets, time.Second); err != nil {
		t.Fatalf("shutdownWebServer returned error: %v", err)
	}
	select {
	case <-released:
	default:
		t.Fatal("shutdownWebServer returned before active socket WaitGroup drained")
	}
}
