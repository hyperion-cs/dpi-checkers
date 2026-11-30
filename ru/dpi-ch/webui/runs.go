package webui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/checkmenu"
)

const (
	runIdBytes = 16

	runRunning runStatus = "running"
	runDone    runStatus = "done"
	runStopped runStatus = "stopped"
	runError   runStatus = "error"
)

type runStatus string

type step struct {
	Kind          checkmenu.Kind `json:"kind"`
	Part          string         `json:"part,omitempty"`
	Group         string         `json:"group,omitempty"`
	Providers     []string       `json:"providers,omitempty"`
	Attempts      int            `json:"attempts,omitempty"`
	Ready         bool           `json:"ready"`
	State         string         `json:"state,omitempty"`
	HostsPlanned  int            `json:"hosts_planned,omitempty"`
	HostsFound    int            `json:"hosts_found,omitempty"`
	DiscoveryDone bool           `json:"discovery_done,omitempty"`
	task          fullcheck.Task
	index         int
}

type runEvent struct {
	Code    fullcheck.EventKind `json:"code"`
	Kind    checkmenu.Kind      `json:"kind,omitempty"`
	Part    string              `json:"part,omitempty"`
	Group   string              `json:"group,omitempty"`
	Subject string              `json:"subject,omitempty"`
}

type run struct {
	Id                       string               `json:"run_id"`
	Check                    string               `json:"check"`
	Kind                     checkmenu.Kind       `json:"kind"`
	Title                    string               `json:"title"`
	Status                   runStatus            `json:"status"`
	Date                     time.Time            `json:"date"`
	Steps                    []step               `json:"steps"`
	DnsLeakAttemptsCompleted int                  `json:"dns_leak_attempts_completed,omitempty"`
	Data                     *fullcheck.ReportDto `json:"data"`
	Downloadable             bool                 `json:"downloadable"`
	LastEvent                *runEvent            `json:"last_event,omitempty"`
	cancel                   context.CancelFunc
	finished                 chan struct{}
}

type serverInfo struct {
	ConfigPath string    `json:"config_path"`
	DataPath   string    `json:"data_path"`
	StartedAt  time.Time `json:"started_at"`
}

type runStore struct {
	info        serverInfo
	mu          sync.Mutex
	checks      []checkmenu.Check
	latest      *run
	snapshotRun json.RawMessage
	change      chan struct{}
}

func newRunStore() *runStore {
	cfg := config.Get()
	return &runStore{
		info:   serverInfo{ConfigPath: cfg.Path, DataPath: cfg.DataDir, StartedAt: time.Now().UTC()},
		checks: checkmenu.Catalog(),
		change: make(chan struct{}),
	}
}

func (s *runStore) changedLocked() {
	s.snapshotRun = nil
	close(s.change)
	s.change = make(chan struct{})
}

func (s *runStore) latestLocked(id string) *run {
	if s.latest != nil && s.latest.Id == id {
		return s.latest
	}
	return nil
}

func (s *runStore) report(id string) (*fullcheck.ReportDto, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.latestLocked(id)
	if r == nil || !r.Downloadable {
		return nil, time.Time{}, false
	}
	return r.Data, r.Date, true
}

func (s *runStore) start(parent context.Context, id string) (state, <-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.checks, func(c checkmenu.Check) bool { return c.Id == id })
	if i < 0 {
		return state{}, nil, errCheckUnavailable
	}
	if s.latest != nil && s.latest.Status == runRunning {
		if s.latest.Check == id {
			return s.snapshotLocked()
		}
		return state{}, nil, errCheckRunning
	}
	check := s.checks[i]
	if parent.Err() != nil {
		return state{}, nil, errServerStopping
	}
	ctx, cancel := context.WithCancel(parent)
	plan := check.Plan().Prepare()
	r := newRun(check, plan.Tasks(), cancel)
	s.latest = r
	s.changedLocked()
	go s.execute(ctx, r, plan)
	// Capture the acknowledgement before a fast run can finish and be replaced.
	return s.snapshotLocked()
}

func (s *runStore) stop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.latestLocked(id)
	if r == nil {
		return errRunUnavailable
	}
	if r.cancel != nil {
		r.cancel()
	}
	return nil
}

func (s *runStore) execute(ctx context.Context, r *run, plan fullcheck.PreparedPlan) {
	defer close(r.finished)
	cancel := r.cancel
	defer cancel()
	err := plan.Run(ctx, func(update fullcheck.Update) {
		s.apply(r, update)
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	r.cancel = nil
	r.LastEvent = nil
	switch {
	case ctx.Err() != nil:
		r.Status = runStopped
	case err != nil:
		fmt.Fprintf(os.Stderr, "webui: run %s: %v\n", r.Id, err)
		r.Status = runError
	default:
		r.Status = runDone
		r.Downloadable = r.Kind == checkmenu.KindAll && r.Data.HasResults()
	}
	s.changedLocked()
}

// stopAll cancels the active run and waits for all its checkers to exit.
func (s *runStore) stopAll(ctx context.Context) error {
	s.mu.Lock()
	var finished <-chan struct{}
	if r := s.latest; r != nil {
		if r.cancel != nil {
			r.cancel()
		}
		finished = r.finished
	}
	s.mu.Unlock()
	if finished == nil {
		return nil
	}
	select {
	case <-finished:
		return nil
	default:
	}
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *runStore) apply(r *run, update fullcheck.Update) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.apply(update)
	s.changedLocked()
}

func (r *run) apply(update fullcheck.Update) {
	if event := update.Progress; event.Kind != "" && event.Kind != fullcheck.EventDiscovery {
		r.LastEvent = &runEvent{
			Code: event.Kind, Kind: checkmenu.KindFor(event.Task), Part: event.Task.Part(),
			Group: event.Section, Subject: event.Subject,
		}
		if event.Kind == fullcheck.EventResolver && event.Task == fullcheck.TaskDnsLeak {
			r.DnsLeakAttemptsCompleted++
		}
	}
	if update.Result != nil {
		r.Data.Merge(update.Result)
	}
	switch update.Kind {
	case fullcheck.EventDiscovery:
		if discovery := update.HostDiscovery; discovery != nil {
			if st := r.findStep(update.Task, update.Index); st != nil {
				st.HostsPlanned, st.HostsFound, st.DiscoveryDone = discovery.Planned, discovery.Found, discovery.Done
			}
		}
	case fullcheck.EventTaskReady:
		st := r.findStep(update.Task, update.Index)
		if st == nil {
			return
		}
		st.Ready = true
		switch update.State {
		case fullcheck.StateError:
			st.State = "error"
		case fullcheck.StateTimeout:
			st.State = "timeout"
		}
	}
}

func (r *run) findStep(task fullcheck.Task, index int) *step {
	for i := range r.Steps {
		if r.Steps[i].task == task && r.Steps[i].index == index {
			return &r.Steps[i]
		}
	}
	return nil
}

func newRun(check checkmenu.Check, tasks []fullcheck.PlannedTask, cancel context.CancelFunc) *run {
	return &run{
		Id: newRunId(), Check: check.Id, Kind: check.Kind, Title: check.Title,
		Status: runRunning, Date: time.Now().UTC(), Steps: planSteps(tasks),
		Data: fullcheck.NewReport(), cancel: cancel, finished: make(chan struct{}),
	}
}

func planSteps(tasks []fullcheck.PlannedTask) []step {
	steps := make([]step, 0, len(tasks))
	for _, task := range tasks {
		steps = append(steps, step{
			Kind: checkmenu.KindFor(task.Task), Part: task.Task.Part(), Group: task.Section,
			Providers: task.Providers, Attempts: task.Attempts,
			task: task.Task, index: task.Index,
		})
	}
	return steps
}

func newRunId() string {
	var b [runIdBytes]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func validRunId(id string) bool {
	const runIdAlphabet = "0123456789abcdef"
	return len(id) == hex.EncodedLen(runIdBytes) && strings.Trim(id, runIdAlphabet) == ""
}
