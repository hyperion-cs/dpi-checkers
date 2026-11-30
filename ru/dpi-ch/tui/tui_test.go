package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/screens"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.Clone()
	return cfg
}

func update(rm rootModel, msg tea.Msg) (rootModel, tea.Cmd) {
	next, cmd := rm.Update(msg)
	return next.(rootModel), cmd
}

func TestLiveTabInitialization(t *testing.T) {
	cfg := testConfig(t)
	cfg.Checkers.Webhost.Sections = []config.WebhostSection{{Name: "example section"}}
	cfg.Checkers.Webhost.FarmTimeout = 47 * time.Second
	t.Cleanup(config.Override(cfg))

	for i, title := range []string{"ALL", "Who am I?", "Am I under the CIDR whitelist?", "example section", "DNS"} {
		t.Run(title, func(t *testing.T) {
			model := newRootModel(TuiOpt{})
			for range i {
				model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyDown})
			}
			model, cmd := update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd == nil || model.session == nil || model.title != title {
				t.Fatal("live menu did not open the screen and schedule its commands")
			}
			raw := model.render()
			rendered := ansi.Strip(raw)
			if !strings.Contains(rendered, "Tab: "+title) || !strings.Contains(rendered, "c: cancel · m, backspace: menu · wasd: scroll · q, esc: quit") {
				t.Fatalf("screen lost its title or footer controls: %s", rendered)
			}
			wantDetailHint := title == "example section" || title == "DNS"
			hasStyledHint := strings.Contains(raw, primitives.SelectedStyle.Render("enter: row details"))
			if hasStyledHint != wantDetailHint {
				t.Fatalf("tab %q styled detail hint=%v, want %v:\n%s", title, hasStyledHint, wantDetailHint, rendered)
			}
			if wantDetailHint && !strings.Contains(rendered, "enter: row details · c: cancel · m, backspace: menu") {
				t.Fatalf("tab %q missing detail hint separator:\n%s", title, rendered)
			}
			model.quit()
		})
	}
}

func TestClosingScreenCancelsItsCommands(t *testing.T) {
	model := newRootModel(TuiOpt{})
	model, start := update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	run := model.session
	batch, ok := start().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("screen did not schedule its spinner and check as a batch")
	}
	tick := batch[0]()
	if message, ok := tick.(sessionMsg); !ok || message.session != run {
		t.Fatal("batch command was not scoped to the screen")
	} else if _, ok := message.msg.(spinner.TickMsg); !ok {
		t.Fatal("screen did not schedule a spinner tick")
	}

	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if !run.canceled() || model.screen != nil {
		t.Fatal("backspace did not close and cancel the check")
	}
	if msg := batch[1](); msg != nil {
		t.Fatal("a check scheduled before backspace started after cancellation")
	}

	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.session == nil || model.session == run {
		t.Fatal("reopening the screen did not start a new session")
	}
	model, cmd := update(model, sessionMsg{run, screens.AllExitMsg{}})
	if cmd != nil || model.quitting {
		t.Fatal("a delayed exit command quit the reopened ALL screen")
	}
	run = model.session
	model, cmd = update(model, tea.KeyPressMsg{Code: 'q', Text: "q"})
	if cmd == nil || !model.quitting || !run.canceled() {
		t.Fatal("quit did not cancel the active task")
	}
}

func TestQuitBeforeStartup(t *testing.T) {
	cfg := testConfig(t)
	cfg.Updater.ForceUpdate = true
	t.Cleanup(config.Override(cfg))
	model := newRootModel(TuiOpt{})
	startup := model.Init()()
	model, quit := update(model, tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !model.quitting || quit == nil {
		t.Fatal("quit did not begin")
	}
	model, cmd := update(model, startup)
	if model.screen != nil || model.session != nil || cmd != nil {
		t.Fatal("queued startup started work after quit")
	}
}

func TestUpdaterContinuesToAll(t *testing.T) {
	cfg := testConfig(t)
	cfg.Updater.Enabled = true
	cfg.DataDir = t.TempDir()
	cfg.Updater.ForceUpdate = false
	cfg.All.Flag, cfg.All.AutoExit = true, true
	t.Cleanup(config.Override(cfg))

	model := newRootModel(TuiOpt{ForcedLookupResult: make(chan error, 1)})
	model, cmd := update(model, model.Init()())
	if _, ok := model.screen.(*screens.Updater); !ok || cmd == nil {
		t.Fatal("startup did not select the updater")
	}
	updaterRun := model.session
	model, cmd = update(model, sessionMsg{updaterRun, screens.UpdaterDoneMsg{}})
	if _, ok := model.screen.(*screens.All); !ok || !updaterRun.canceled() || cmd == nil {
		t.Fatal("updater completion did not open ALL")
	}

	run := model.session
	var lines []string
	for _, line := range strings.Split(ansi.Strip(model.render()), "\n") {
		lines = append(lines, strings.TrimSpace(line))
	}
	const footer = "\n\nc: cancel · m, backspace: menu · wasd: scroll · q, esc: quit\n"
	if !strings.Contains(strings.Join(lines, "\n"), footer) {
		t.Fatal("ALL lost the blank line or footer controls")
	}
	model, cmd = update(model, sessionMsg{run, screens.AllExitMsg{}})
	if cmd == nil || !model.quitting || !run.canceled() {
		t.Fatal("ALL exit did not cancel the active task")
	}
}

func TestPathsToggleInLastRow(t *testing.T) {
	model := newRootModel(TuiOpt{})
	model.configPath = "/config/dpich/config.yaml"
	model.dataPath = "/data/dpich"
	checkFooter := func(path string) {
		t.Helper()
		const label = " · p: config/data · path: "
		rendered := strings.TrimSpace(ansi.Strip(model.render()))
		last := rendered[strings.LastIndexByte(rendered, '\n')+1:]
		if !strings.HasSuffix(last, label+path) || strings.Count(rendered, label) != 1 {
			t.Fatalf("expected %q only in the last row, got %q", path, last)
		}
	}
	checkFooter(model.configPath)
	model, _ = update(model, tea.KeyPressMsg{Code: 'p', Text: "p"})
	checkFooter(model.dataPath)

	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.screen == nil {
		t.Fatal("main menu did not open a checker")
	}
	checkFooter(model.dataPath)
	model, _ = update(model, tea.KeyPressMsg{Code: 'з', Text: "з"})
	checkFooter(model.configPath)

	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyBackspace})
	checkFooter(model.configPath)
}

func TestPathsFooterHighlightsOnlyUnwrittenConfig(t *testing.T) {
	model := newRootModel(TuiOpt{})
	model.configPath = "/config/dpich/config.yaml"
	model.dataPath = "/data/dpich"
	model.configCreateFailed = true
	if footer := model.renderFooter(); !strings.HasSuffix(footer, primitives.DangerStyle.Render(model.configPath)) {
		t.Fatalf("missing config path should be highlighted: %q", footer)
	}
	model.showDataPath = true
	if footer := model.renderFooter(); !strings.HasSuffix(footer, primitives.SubtleStyle.Render(model.dataPath)) {
		t.Fatalf("data path should use its normal style: %q", footer)
	}
}

func TestMissingLookupDoesNotBlockChecks(t *testing.T) {
	cfg := testConfig(t)
	cfg.Updater.Enabled = false
	cfg.Updater.ForceUpdate = false
	cfg.DataDir = t.TempDir()
	cfg.All.Flag = true
	cfg.All.Checkers = []string{"cidrwhitelist"}
	t.Cleanup(config.Override(cfg))

	model, cmd := update(newRootModel(TuiOpt{}), startupMsg{})
	if _, ok := model.screen.(*screens.All); !ok || cmd == nil || model.title != "ALL" {
		t.Fatal("missing lookup blocked ALL startup")
	}
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyBackspace})
	for range 2 {
		model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyDown})
	}
	model, cmd = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.screen == nil || cmd == nil || model.title != "Am I under the CIDR whitelist?" {
		t.Fatal("missing lookup blocked CIDR in the menu")
	}
}

func TestReportStaysOffline(t *testing.T) {
	cfg := testConfig(t)
	cfg.Updater.ForceUpdate = true
	cfg.All.Flag = true
	t.Cleanup(config.Override(cfg))
	model := newRootModel(TuiOpt{
		Report: &fullcheck.ReportDto{
			Whoami: &fullcheck.WhoamiDto{Ip: "192.0.2.1", Status: fullcheck.StatusDto{Reason: "NONE"}},
		},
		ReportPath: "/reports/saved.yml",
	})
	if model.Init() != nil || !strings.Contains(ansi.Strip(model.render()), "Results from: /reports/saved.yml") {
		t.Fatal("report viewer entered live initialization")
	}
	model, cmd := update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || model.screen == nil || !strings.Contains(model.screen.View(), "192.0.2.1") {
		t.Fatal("report viewer did not open the saved screen synchronously")
	}
	for _, msg := range []tea.Msg{startupMsg{}, screens.UpdaterDoneMsg{}, screens.AllExitMsg{}} {
		next, cmd := update(model, msg)
		if cmd != nil || next.screen != model.screen || next.quitting {
			t.Fatal("live message affected an open report")
		}
		model = next
	}
	model, cmd = update(model, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if cmd != nil || model.screen != nil || !strings.Contains(ansi.Strip(model.render()), "Results from: /reports/saved.yml") {
		t.Fatal("returning to the report menu scheduled work")
	}
}

func TestDetailModalLifecycleAndKeyIsolation(t *testing.T) {
	report := &fullcheck.ReportDto{
		Version: 1,
		Webhost: map[string]fullcheck.WebhostDto{
			"Services": {Items: []fullcheck.WebhostItemDto{
				{
					Group: "FirstHost", IP: "198.51.100.1",
					Alive: fullcheck.StatusDto{Reason: "CHECKERS_WEBHOST_ERR_BLOCKED_BY_SNI"},
					Tls: &fullcheck.WebhostTlsDto{
						V:   "1.3",
						Cn:  "full.common-name.example.org",
						San: []string{"san-one.example.org", "san-two.example.org"},
					},
				},
				{
					Group: "SecondHost", IP: "198.51.100.2",
					Alive: fullcheck.StatusDto{Reason: "NONE"},
				},
			}},
		},
	}
	model := newRootModel(TuiOpt{Report: report, ReportPath: "/reports/test.yml"})
	model, _ = update(model, tea.WindowSizeMsg{Width: 100, Height: 30})
	// Open "Services" screen from menu.
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if model.screen == nil || model.modal.IsOpen() {
		t.Fatal("expected webhost screen opened without modal")
	}

	// Open detail modal for FirstHost via Enter.
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.modal.IsOpen() {
		t.Fatal("Enter on webhost row did not open detail modal")
	}
	rendered := ansi.Strip(model.View().Content)
	if !strings.Contains(rendered, "full.common-name.example.org") || !strings.Contains(rendered, "san-two.example.org") {
		t.Fatalf("overlay modal did not appear in View:\n%s", rendered)
	}

	// Pressing q, w, down, a, d, or backspace while modal is open must NOT quit, leave screen, move cursor, or scroll root viewport.
	model, cmd := update(model, tea.KeyPressMsg{Code: tea.KeyDown})
	if cmd != nil {
		t.Fatal("down with open modal returned unexpected cmd")
	}
	model, cmd = update(model, tea.KeyPressMsg{Code: 'w', Text: "w"})
	if cmd != nil || model.quitting || model.screen == nil || model.viewport.YOffset() != 0 {
		t.Fatal("w affected rootModel instead of modal")
	}
	model, _ = update(model, tea.KeyPressMsg{Code: 'd', Text: "d"})
	model, _ = update(model, tea.KeyPressMsg{Code: 'a', Text: "a"})
	if model.viewport.XOffset() != 0 || !strings.Contains(ansi.Strip(model.View().Content), "full.common-name.example.org") {
		t.Fatal("a/d scrolled root viewport or changed modal row")
	}
	model, cmd = update(model, tea.KeyPressMsg{Code: 'q', Text: "q"})
	if cmd != nil || model.quitting || model.screen == nil || model.modal.IsOpen() {
		t.Fatal("q should have closed only the modal")
	}

	// Reopen via Enter: underlying cursor must still be on FirstHost; pressing Right switches live to SecondHost.
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.modal.IsOpen() {
		t.Fatal("failed to reopen modal")
	}
	if reRendered := ansi.Strip(model.View().Content); !strings.Contains(reRendered, "full.common-name.example.org") {
		t.Fatalf("down arrow while modal was open moved underlying table cursor:\n%s", reRendered)
	}
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyRight})
	if stepped := ansi.Strip(model.View().Content); !strings.Contains(stepped, "SecondHost") || strings.Contains(stepped, "full.common-name.example.org") {
		t.Fatalf("right arrow did not switch modal to SecondHost:\n%s", stepped)
	}
	model, cmd = update(model, tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd != nil || model.quitting || model.screen == nil || model.modal.IsOpen() {
		t.Fatal("esc should close only the modal, not quit TUI")
	}

	// Reopen: background cursor remained on SecondHost; pressing Left returns to FirstHost, ctrl+c quits TUI cleanly.
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.modal.IsOpen() || !strings.Contains(ansi.Strip(model.View().Content), "SecondHost") {
		t.Fatal("reopened modal did not keep stepped row selection")
	}
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyLeft})
	if !strings.Contains(ansi.Strip(model.View().Content), "full.common-name.example.org") {
		t.Fatal("left arrow did not step back to FirstHost")
	}
	model, cmd = update(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil || !model.quitting || model.modal.IsOpen() {
		t.Fatal("ctrl+c while modal was open did not quit TUI")
	}
}

func TestDetailModalAllowsBackgroundMessagesWhileOpen(t *testing.T) {
	model := newRootModel(TuiOpt{})
	model, _ = update(model, tea.WindowSizeMsg{Width: 100, Height: 30})
	// Open Whoami live screen so a session is running, open modal directly, verify Ctrl+C cancels session.
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyDown})
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	run := model.session
	if run == nil {
		t.Fatal("expected live session")
	}
	if !model.modal.Open(func() (primitives.DetailContent, bool) {
		return primitives.DetailContent{Title: "Live", Body: "Line 1"}, true
	}, nil, 100, 30) {
		t.Fatal("failed to open modal")
	}
	model, cmd := update(model, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil || !model.quitting || !run.canceled() || model.modal.IsOpen() {
		t.Fatal("ctrl+c with open modal did not cancel live session")
	}
}

func TestDnsModalRightArrowStepsProvidersInsteadOfSwitchingTables(t *testing.T) {
	report := &fullcheck.ReportDto{
		Version: 1,
		Dns: &fullcheck.DnsDto{
			Plain: &fullcheck.DnsReportDto{Providers: map[string][]fullcheck.StatusDto{
				"AlphaDNS": {{Reason: "NONE"}},
				"BetaDNS":  {{Reason: "CHECKERS_DNS_ERR_PROVIDER_TIMEOUT"}},
			}},
			Leak: &fullcheck.DnsLeakDto{
				Status: fullcheck.StatusDto{Reason: "NONE"},
				Items:  []inetlookup.IpInfoStrings{{Ip: "192.0.2.50"}},
			},
		},
	}
	model := newRootModel(TuiOpt{Report: report, ReportPath: "/reports/dns.yml"})
	model, _ = update(model, tea.WindowSizeMsg{Width: 110, Height: 30})
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !model.modal.IsOpen() || !strings.Contains(ansi.Strip(model.View().Content), "AlphaDNS") {
		t.Fatal("expected AlphaDNS modal opened")
	}
	model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyRight})
	view := ansi.Strip(model.View().Content)
	if !strings.Contains(view, "BetaDNS") || strings.Contains(view, "192.0.2.50 ·") {
		t.Fatalf("right arrow in DNS modal did not step to BetaDNS provider:\n%s", view)
	}
}

func TestCancelKeyStopsCheckInPlace(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{
		{Code: 'c', Text: "c"},
		{Code: 'с', Text: "с"},
	} {
		t.Run(key.Text, func(t *testing.T) {
			model := newRootModel(TuiOpt{})
			// Select "Who am I?" (index 1).
			model, _ = update(model, tea.KeyPressMsg{Code: tea.KeyDown})
			model, start := update(model, tea.KeyPressMsg{Code: tea.KeyEnter})
			if start == nil || model.session == nil {
				t.Fatal("expected running session")
			}
			if !strings.Contains(ansi.Strip(model.render()), "c: cancel") {
				t.Fatalf("expected c: cancel hint while fetching:\n%s", ansi.Strip(model.render()))
			}

			var observedCtx context.Context
			cancelledModel := newRootModel(TuiOpt{})
			cancelledModel.open("Test", func(ctx context.Context) (screens.Screen, tea.Cmd) {
				observedCtx = ctx
				return screens.OpenAll(ctx)
			})
			cancelledModel, _ = update(cancelledModel, key)
			if cancelledModel.screen == nil || cancelledModel.quitting {
				t.Fatal("cancel key closed the screen or quit TUI")
			}
			if cancelledModel.session.canceled() {
				t.Fatal("in-place cancel closed session lifetime channel")
			}
			if !errors.Is(context.Cause(observedCtx), screens.ErrUserCanceled) {
				t.Fatalf("check context cause = %v, want %v", context.Cause(observedCtx), screens.ErrUserCanceled)
			}
			rendered := ansi.Strip(cancelledModel.render())
			if strings.Contains(rendered, "c: cancel") || !strings.Contains(rendered, "canceling...") {
				t.Fatalf("expected c: cancel hidden and canceling... visible:\n%s", rendered)
			}

			model, _ = update(model, key)
			afterKey := ansi.Strip(model.render())
			if model.screen == nil || strings.Contains(afterKey, "c: cancel") || !strings.Contains(afterKey, "canceling...") {
				t.Fatalf("Whoami did not enter canceling state cleanly:\n%s", afterKey)
			}
			model.quit()
			cancelledModel.quit()
		})
	}

	// Modal open blocks 'c', and offline report hides 'c: cancel'.
	report := &fullcheck.ReportDto{
		Version: 1,
		Webhost: map[string]fullcheck.WebhostDto{
			"Services": {Items: []fullcheck.WebhostItemDto{{Group: "HostA", IP: "198.51.100.1"}}},
		},
	}
	offline := newRootModel(TuiOpt{Report: report, ReportPath: "/reports/test.yml"})
	offline, _ = update(offline, tea.KeyPressMsg{Code: tea.KeyEnter})
	if strings.Contains(ansi.Strip(offline.render()), "c: cancel") {
		t.Fatal("offline report must not show c: cancel")
	}

	liveModal := newRootModel(TuiOpt{})
	liveModal, _ = update(liveModal, tea.KeyPressMsg{Code: tea.KeyDown})
	liveModal, _ = update(liveModal, tea.KeyPressMsg{Code: tea.KeyEnter})
	liveModal.modal.Open(func() (primitives.DetailContent, bool) {
		return primitives.DetailContent{Title: "Row", Body: "Detail"}, true
	}, nil, 80, 24)
	liveModal, _ = update(liveModal, tea.KeyPressMsg{Code: 'c', Text: "c"})
	if can := liveModal.screen.(screens.Cancelable).CanCancel(); !can {
		t.Fatal("pressing c while modal is open canceled background check")
	}
	liveModal.quit()
}

func TestFarewellViewContainsHyperlinks(t *testing.T) {
	rendered := rootModel{quitting: true}.render()
	for _, link := range []string{
		"https://github.com/hyperion-cs/dpi-checkers/",
		"https://t.me/dpi_checkers",
	} {
		if !strings.Contains(rendered, ansi.SetHyperlink(link)) || !strings.Contains(rendered, link) {
			t.Errorf("farewell view missing OSC 8 hyperlink for %s:\n%s", link, rendered)
		}
	}
	if !strings.Contains(rendered, ansi.ResetHyperlink()) {
		t.Errorf("farewell view missing OSC 8 reset sequence:\n%s", rendered)
	}
}
