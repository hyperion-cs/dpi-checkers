package screens

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
)

func TestAllViewLayout(t *testing.T) {
	spin := spinner.New()
	spin.Spinner = spinner.Line
	model := All{
		fetching: true, spinner: spin,
		tasks: map[fullcheck.Task][]allTask{
			fullcheck.TaskWhoami:        {{name: "Whoami", state: fullcheck.StateOk}},
			fullcheck.TaskCidrWhitelist: {{name: "CIDR whitelist", state: fullcheck.StateOk}},
			fullcheck.TaskDnsLeak:       {{name: "Leak", state: fullcheck.StateOk}},
			fullcheck.TaskDnsPlain:      {{name: "Plain"}},
			fullcheck.TaskDnsDoh:        {{name: "DoH", state: fullcheck.StateOk}},
			fullcheck.TaskWebhost: {
				{name: "Popular Web Services", state: fullcheck.StateOk},
				{name: "Foreign Infrastructure Providers"},
				{name: "Russian Infrastructure Providers", state: fullcheck.StateTimeout},
				{name: "Mobile Push Notification Providers"},
			},
		},
		progress: allProgressMsg{Msg: `webhost[Foreign Infrastructure Providers]: "Hetzner:de" ready`},
	}
	frame := ansi.Strip(spin.View())
	want := fmt.Sprintf(`Whoami: ✅ done
CIDR whitelist: ✅ done
DNS: { Leak: ✅ done · Plain: %s · DoH: ✅ done }
Webhost: Popular Web Services                ✅ done
         Foreign Infrastructure Providers    %s
         Russian Infrastructure Providers    ⏰ timeout
         Mobile Push Notification Providers  %s

%s webhost[Foreign Infrastructure Providers]: "Hetzner:de" ready`, frame, frame, frame, frame)
	if got := ansi.Strip(model.View()); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	model.tasks[fullcheck.TaskWebhost] = []allTask{{name: "界", state: fullcheck.StateOk}, {name: "abc", state: fullcheck.StateOk}}
	lines := strings.Split(ansi.Strip(model.View()), "\n")
	var columns []int
	for _, line := range lines {
		if strings.Contains(line, "界") || strings.Contains(line, "abc") {
			columns = append(columns, lipgloss.Width(line[:strings.Index(line, "✅")]))
		}
	}
	if len(columns) != 2 || columns[0] != columns[1] {
		t.Fatalf("misaligned Unicode names: %v", columns)
	}
	model.progress.Msg = strings.Repeat("long detail ", 30)
	if !strings.Contains(ansi.Strip(model.View()), model.progress.Msg) {
		t.Fatal("detailed progress was truncated")
	}
}

func TestAllCompletion(t *testing.T) {
	cfg := config.Clone()
	cfg.All.Checkers = []string{"whoami", "dns", "webhost"}
	cfg.All.AutoExit = false
	cfg.Checkers.Webhost.Sections = []config.WebhostSection{{Name: "first"}, {Name: "second"}}
	cfg.Checkers.Dns.Leak.Times = 2
	cfg.Checkers.Dns.Resolve.CheckSystem = false
	cfg.Checkers.Dns.Resolve.Providers = nil
	t.Cleanup(config.Override(cfg))
	screen, _ := OpenAll(context.Background())
	model := screen.(*All)
	if len(model.tasks) != 3 || len(model.tasks[fullcheck.TaskWebhost]) != 2 {
		t.Fatal("initial task list does not match configuration")
	}
	model.Update(allProgressMsg{
		Progress: fullcheck.Progress{Kind: fullcheck.EventTaskReady, Task: fullcheck.TaskWebhost, Index: 1, State: fullcheck.StateTimeout},
	})
	webhost := model.tasks[fullcheck.TaskWebhost]
	if webhost[0].state != fullcheck.StateRunning || webhost[1].state != fullcheck.StateTimeout {
		t.Fatal("sections were mixed up")
	}
	model.tasks[fullcheck.TaskWhoami] = append(model.tasks[fullcheck.TaskWhoami], allTask{name: "second"})
	model.Update(allProgressMsg{
		Progress: fullcheck.Progress{Kind: fullcheck.EventTaskReady, Task: fullcheck.TaskWhoami, Index: 1, State: fullcheck.StateError},
	})
	whoami := model.tasks[fullcheck.TaskWhoami]
	if whoami[0].state != fullcheck.StateRunning || whoami[1].state != fullcheck.StateError {
		t.Fatal("task indexing depends on checker kind")
	}
	model.Update(allProducerDoneMsg{})
	if model.fetching || model.progress.State != fullcheck.StateError {
		t.Fatal("unexpected channel close left progress running")
	}
	for _, tasks := range model.tasks {
		for _, task := range tasks {
			if task.state == fullcheck.StateRunning {
				t.Fatal("task kept spinning after channel close")
			}
		}
	}
}

func TestProgressBackpressure(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		ch := make(chan allProgressMsg, 1)
		ch <- allProgressMsg{Msg: "detail"}
		sendAll(ctx.Done(), ch, allProgressMsg{Msg: "discardable detail"}, false)
		terminal := allProgressMsg{Progress: fullcheck.Progress{Kind: fullcheck.EventTaskReady, Task: fullcheck.TaskWhoami, State: fullcheck.StateOk}}
		done := make(chan struct{})
		go func() {
			sendAll(ctx.Done(), ch, terminal, true)
			close(done)
		}()
		if canceled {
			cancel()
		} else {
			<-ch
			select {
			case got := <-ch:
				if got != terminal {
					t.Fatalf("got %v, want %v", got, terminal)
				}
			case <-time.After(time.Second):
				cancel()
				t.Fatal("completion was lost with a full buffer")
			}
		}
		select {
		case <-done:
		case <-time.After(time.Second):
			cancel()
			t.Fatal("progress sender did not stop")
		}
		cancel()
	}
}

func TestSaveError(t *testing.T) {
	cfg := config.Clone()
	cfg.All.Checkers = nil
	cfg.All.Format = "invalid"
	cfg.All.Prefix = t.TempDir() + "/report"
	t.Cleanup(config.Override(cfg))
	var last allProgressMsg
	for p := range runAll(t.Context(), fullcheck.ConfiguredPlan().Prepare()) {
		last = p
	}
	if last.Task != fullcheck.TaskNone || last.State != fullcheck.StateError {
		t.Fatalf("missing save error: %v", last)
	}
}

func TestCancellationWithFullProgress(t *testing.T) {
	cfg := config.Clone()
	cfg.All.Checkers = []string{"webhost"}
	cfg.Checkers.Webhost.Sections = make([]config.WebhostSection, 40)
	for i := range cfg.Checkers.Webhost.Sections {
		cfg.Checkers.Webhost.Sections[i].Name = fmt.Sprintf("section %d", i)
	}
	t.Cleanup(config.Override(cfg))
	const cancellationTimeout = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), cancellationTimeout)
	defer cancel()
	out := runAll(ctx, fullcheck.ConfiguredPlan().Prepare())
	<-ctx.Done()
	if len(out) != cap(out) {
		t.Fatalf("progress is not full: %d/%d", len(out), cap(out))
	}
	done := make(chan struct{})
	go func() {
		for range out {
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("ALL did not close after cancellation with a full progress buffer")
	}
}

func TestAllSavesRelativeReport(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cfg := config.Clone()
	cfg.All.Prefix, cfg.All.TsFormat, cfg.All.Format = "results_", "fixed", "json"
	t.Cleanup(config.Override(cfg))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var last allProgressMsg
	for update := range runAll(ctx, (fullcheck.Plan{CidrWhitelist: true}).Prepare()) {
		last = update
	}
	path := filepath.Join(dir, "results_fixed.json")
	if last.State != fullcheck.StateOk || last.Msg != "done; saved to "+path {
		t.Fatalf("report completion = %+v", last)
	}
	if _, err := fullcheck.Import(path); err != nil {
		t.Fatal(err)
	}
}

func TestAllUserCancelSavesPartialReport(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	cfg := config.Clone()
	cfg.All.Prefix, cfg.All.TsFormat, cfg.All.Format = "results_", "canceled", "json"
	cfg.All.AutoExit = true
	t.Cleanup(config.Override(cfg))

	sessionCtx, sessionCancel := context.WithCancel(t.Context())
	defer sessionCancel()
	checkCtx, checkCancel := context.WithCancelCause(WithSessionDone(sessionCtx, sessionCtx.Done()))

	checkCancel(ErrUserCanceled)
	out := runAll(checkCtx, (fullcheck.Plan{Whoami: true, CidrWhitelist: true}).Prepare())

	var last allProgressMsg
	for update := range out {
		last = update
	}
	path := filepath.Join(dir, "results_canceled.json")
	if last.State != fullcheck.StateCanceled || last.Msg != "canceled; saved to "+path {
		t.Fatalf("user cancel completion = %+v, want StateCanceled and saved to %s", last, path)
	}
	imported, err := fullcheck.Import(path)
	if err != nil {
		t.Fatal(err)
	}
	if imported.Whoami == nil || imported.Whoami.Status.Code != "CANCELED" ||
		imported.CidrWhitelist == nil || imported.CidrWhitelist.Status.Code != "CANCELED" {
		t.Fatalf("partial report did not mark unfinished checks as CANCELED: %+v", imported)
	}

	screen, _ := OpenAll(context.Background())
	model := screen.(*All)
	if !model.CanCancel() {
		t.Fatal("new All screen should be cancelable")
	}
	model.MarkCanceling()
	if model.CanCancel() || !strings.Contains(ansi.Strip(model.View()), "canceling...") {
		t.Fatalf("All did not enter canceling state: %s", ansi.Strip(model.View()))
	}
	if exitCmd := model.Update(allProducerDoneMsg{}); exitCmd != nil {
		t.Fatal("AutoExit must not auto-quit after user cancel")
	}
	if model.fetching || model.canceling || !strings.Contains(ansi.Strip(model.View()), "⚠️ canceled") {
		t.Fatalf("All did not render canceled state: %s", ansi.Strip(model.View()))
	}
}
