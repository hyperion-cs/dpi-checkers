package screens

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

var allTaskMeta = map[fullcheck.Task]struct {
	label, logName string
}{
	fullcheck.TaskWhoami:        {"Whoami", "whoami"},
	fullcheck.TaskCidrWhitelist: {"CIDR whitelist", "cidrwhitelist"},
	fullcheck.TaskDnsSystem:     {"System", "dns:system"},
	fullcheck.TaskDnsLeak:       {"Leak", "dns:leak"},
	fullcheck.TaskDnsPlain:      {"Plain", "dns:plain"},
	fullcheck.TaskDnsDoh:        {"DoH", "dns:doh"},
}

type AllExitMsg struct{}

type All struct {
	fetchState
	progress allProgressMsg
	out      <-chan allProgressMsg
	tasks    map[fullcheck.Task][]allTask
}

type allTask struct {
	name  string
	state fullcheck.State
}

type allProducerStartedMsg struct{ out <-chan allProgressMsg }

type allProgressMsg struct {
	fullcheck.Progress
	Msg string
}

type allProducerDoneMsg struct{}

func OpenAll(ctx context.Context) (Screen, tea.Cmd) {
	model := &All{
		fetchState: newFetchState(true),
		tasks:      make(map[fullcheck.Task][]allTask),
	}
	plan := fullcheck.ConfiguredPlan().Prepare()
	for _, task := range plan.Tasks() {
		name := primitives.TerminalText(task.Section)
		if meta, ok := allTaskMeta[task.Task]; ok {
			name = meta.label
		}
		model.tasks[task.Task] = append(model.tasks[task.Task], allTask{name: name})
	}
	return model, tea.Batch(model.spinner.Tick, func() tea.Msg {
		return allProducerStartedMsg{out: runAll(ctx, plan)}
	})
}

func (model *All) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case allProducerStartedMsg:
		model.out = msg.out
		return allConsumerCmd(model.out)
	case allProgressMsg:
		progress := msg
		if progress.Kind != "" {
			progress.Msg = allEventText(progress.Progress)
		}
		if progress.Msg != "" {
			model.progress = progress
		}
		tasks := model.tasks[progress.Task]
		if progress.Kind == fullcheck.EventTaskReady && progress.Index >= 0 && progress.Index < len(tasks) {
			tasks[progress.Index].state = progress.State
		}
		return allConsumerCmd(model.out)
	case allProducerDoneMsg:
		wasCanceling := model.finish()
		unfinishedState := fullcheck.StateError
		if wasCanceling || model.progress.State == fullcheck.StateCanceled {
			unfinishedState = fullcheck.StateCanceled
		}
		for _, tasks := range model.tasks {
			for i := range tasks {
				if tasks[i].state == fullcheck.StateRunning {
					tasks[i].state = unfinishedState
				}
			}
		}
		if model.progress.Task != fullcheck.TaskNone || model.progress.State == fullcheck.StateRunning {
			msg := "stopped before completion"
			if unfinishedState == fullcheck.StateCanceled {
				msg = "canceled"
			}
			model.progress = allStatusMsg(unfinishedState, msg)
		}
		if config.Get().All.AutoExit && unfinishedState != fullcheck.StateCanceled {
			return func() tea.Msg { return AllExitMsg{} }
		}
	case spinner.TickMsg:
		return model.tick(msg)
	}
	return nil
}

func (model *All) View() string {
	var lines []string
	frame := model.spinner.View()
	for _, kind := range []fullcheck.Task{fullcheck.TaskWhoami, fullcheck.TaskCidrWhitelist} {
		for _, task := range model.tasks[kind] {
			lines = append(lines, task.name+": "+allStatusView(task.state, frame, ""))
		}
	}
	var dns []string
	for _, kind := range []fullcheck.Task{fullcheck.TaskDnsSystem, fullcheck.TaskDnsLeak, fullcheck.TaskDnsPlain, fullcheck.TaskDnsDoh} {
		for _, task := range model.tasks[kind] {
			dns = append(dns, task.name+": "+allStatusView(task.state, frame, ""))
		}
	}
	if len(dns) > 0 {
		lines = append(lines, "DNS: { "+strings.Join(dns, primitives.DotChar)+" }")
	}
	wh := model.tasks[fullcheck.TaskWebhost]
	width := 0
	for _, task := range wh {
		width = max(width, lipgloss.Width(task.name))
	}
	for i, task := range wh {
		prefix := "         "
		if i == 0 {
			prefix = "Webhost: "
		}
		padding := strings.Repeat(" ", width-lipgloss.Width(task.name)+2)
		lines = append(lines, prefix+task.name+padding+allStatusView(task.state, frame, ""))
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	if model.progress.Msg == "" && !model.fetching {
		lines = append(lines, "idle")
	} else {
		state := model.progress.State
		msg := cmp.Or(model.progress.Msg, "fetching")
		if model.fetching && model.canceling {
			state = fullcheck.StateRunning
			msg = "canceling..."
		} else if model.fetching && model.progress.Task != fullcheck.TaskNone {
			state = fullcheck.StateRunning
		}
		lines = append(lines, allStatusView(state, frame, msg))
	}
	return strings.Join(lines, "\n")
}

func allStatusMsg(state fullcheck.State, msg string) allProgressMsg {
	return allProgressMsg{Progress: fullcheck.Progress{State: state}, Msg: msg}
}

func allEventText(event fullcheck.Progress) string {
	checker := allTaskMeta[event.Task].logName
	if event.Task == fullcheck.TaskWebhost {
		checker = fmt.Sprintf("webhost[%s]", primitives.TerminalText(event.Section))
	}
	switch event.Kind {
	case fullcheck.EventStarted:
		return "started"
	case fullcheck.EventTaskReady:
		return checker + " ready"
	case fullcheck.EventResolver:
		return checker + " result received"
	case fullcheck.EventProvider, fullcheck.EventHost:
		return fmt.Sprintf("%s: %q ready", checker, primitives.TerminalText(event.Subject))
	default:
		return ""
	}
}

func allConsumerCmd(out <-chan allProgressMsg) tea.Cmd {
	return func() tea.Msg {
		if out != nil {
			if progress, ok := <-out; ok {
				return progress
			}
		}
		return allProducerDoneMsg{}
	}
}

func allStatusView(state fullcheck.State, frame, msg string) string {
	switch state {
	case fullcheck.StateOk:
		return primitives.OkStyle.Render("✅ " + cmp.Or(msg, "done"))
	case fullcheck.StateError:
		return primitives.DangerStyle.Render("❌ " + cmp.Or(msg, "error"))
	case fullcheck.StateTimeout:
		return primitives.WarningStyle.Render("⏰ " + cmp.Or(msg, "timeout"))
	case fullcheck.StateCanceled:
		return primitives.WarningStyle.Render("⚠️ " + cmp.Or(msg, "canceled"))
	default:
		if msg == "" {
			return frame
		}
		return frame + " " + msg
	}
}

func runAll(ctx context.Context, plan fullcheck.PreparedPlan) <-chan allProgressMsg {
	const progressCapacity = 16
	out := make(chan allProgressMsg, progressCapacity)
	go func() {
		defer close(out)
		report := fullcheck.NewReport()
		completed := make(map[[2]int]bool)
		err := plan.Run(ctx, func(update fullcheck.Update) {
			if update.Kind == fullcheck.EventTaskReady {
				completed[[2]int{int(update.Task), update.Index}] = true
			}
			if update.Result != nil {
				report.Merge(update.Result)
			}
			if update.Kind != "" && update.Kind != fullcheck.EventDiscovery {
				stop := cmp.Or(sessionDone(ctx), ctx.Done())
				sendAll(stop, out, allProgressMsg{Progress: update.Progress}, update.Kind == fullcheck.EventTaskReady)
			}
		})
		if ctx.Err() != nil {
			if !errors.Is(context.Cause(ctx), ErrUserCanceled) {
				return
			}
			plan.FinalizeCanceled(report, func(task fullcheck.PlannedTask) bool {
				return completed[[2]int{int(task.Task), task.Index}]
			})
			if !report.HasResults() {
				sendAll(sessionDone(ctx), out, allStatusMsg(fullcheck.StateCanceled, "canceled"), true)
				return
			}
			saveAndSendAllReport(sessionDone(ctx), out, report, fullcheck.StateCanceled, "canceled; saved to ")
			return
		}
		if err != nil {
			sendAll(sessionDone(ctx), out, allStatusMsg(fullcheck.StateError, primitives.TerminalText(err.Error())), true)
			return
		}
		saveAndSendAllReport(sessionDone(ctx), out, report, fullcheck.StateOk, "done; saved to ")
	}()
	return out
}

func saveAndSendAllReport(stop <-chan struct{}, out chan<- allProgressMsg, report *fullcheck.ReportDto, doneState fullcheck.State, msgPrefix string) {
	format := config.Get().All.Format
	path, err := filepath.Abs(fullcheck.ReportFileName(time.Now(), format))
	if err != nil {
		log.Println("fullcheck/savepath:", err)
		sendAll(stop, out, allStatusMsg(fullcheck.StateError, "error with the output path; enable debug and check the logs"), true)
		return
	}
	path, err = report.WriteFile(path, format)
	if err != nil {
		log.Println("fullcheck/save:", err)
		sendAll(stop, out, allStatusMsg(fullcheck.StateError, "error when saving to a file; enable debug and check the logs"), true)
		return
	}
	sendAll(stop, out, allStatusMsg(doneState, msgPrefix+primitives.TerminalText(path)), true)
}

func sendAll(stop <-chan struct{}, out chan<- allProgressMsg, msg allProgressMsg, blocking bool) {
	if blocking {
		select {
		case out <- msg:
		case <-stop:
			return
		}
	} else {
		select {
		case out <- msg:
		default:
			return
		}
	}
	log.Println(msg)
}
