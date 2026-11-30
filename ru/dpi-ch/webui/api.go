package webui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/checkmenu"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/version"
)

const (
	reportJson   = "json"
	reportYaml   = "yaml"
	commandBurst = 20

	errInvalidCommand   commandError = "invalid_command"
	errCheckUnavailable commandError = "check_unavailable"
	errCheckRunning     commandError = "check_running"
	errServerStopping   commandError = "server_stopping"
	errRunUnavailable   commandError = "run_unavailable"
	errChecksStopping   commandError = "checks_stopping"
	errCommandFailed    commandError = "command_failed"
)

type commandError string

type command struct {
	Id     int    `json:"id"`
	Action string `json:"action"`
	Check  string `json:"check"`
	RunId  string `json:"run_id"`
}

type response struct {
	Id    int          `json:"id,omitempty"`
	Error commandError `json:"error,omitempty"`
	State *state       `json:"state,omitempty"`
}

type state struct {
	Version string            `json:"version"`
	Server  serverInfo        `json:"server"`
	Checks  []checkmenu.Check `json:"checks"`
	Run     json.RawMessage   `json:"run"`
}

type closeSignal struct {
	code   websocket.StatusCode
	reason string
}

func (e commandError) Error() string { return string(e) }

func (cmd command) valid() bool {
	if cmd.Id <= 0 {
		return false
	}
	switch cmd.Action {
	case "start":
		return cmd.Check != "" && cmd.RunId == ""
	case "cancel":
		return cmd.Check == "" && validRunId(cmd.RunId)
	case "shutdown":
		return cmd.Check == "" && cmd.RunId == ""
	default:
		return false
	}
}

// The encoded run is immutable and shared by all clients until the next update.
func (s *runStore) snapshot() (state, <-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *runStore) snapshotLocked() (state, <-chan struct{}, error) {
	if s.latest != nil && s.snapshotRun == nil {
		data, err := json.Marshal(s.latest)
		if err != nil {
			return state{}, nil, fmt.Errorf("encode run %s: %w", s.latest.Id, err)
		}
		s.snapshotRun = data
	}
	return state{Version: version.Value, Server: s.info, Checks: s.checks, Run: s.snapshotRun}, s.change, nil
}

func (s *runStore) serveSocket(parent context.Context, w http.ResponseWriter, r *http.Request, allowCommand func() bool) {
	const (
		maxCommandBytes    = 4_096
		socketWriteTimeout = 10 * time.Second
		heartbeatInterval  = 20 * time.Second
		heartbeatTimeout   = 5 * time.Second
		snapshotInterval   = 200 * time.Millisecond
	)

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxCommandBytes)

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	commands := make(chan command, commandBurst)
	// Keep reading control frames while the writer waits for an acknowledgement or a ping.
	readerClose := readSocketCommands(ctx, conn, commands, allowCommand, cancel)
	defer func() {
		_ = conn.CloseNow()
		for range readerClose {
		}
	}()
	send := func(msg response) error {
		writeCtx, stop := context.WithTimeout(ctx, socketWriteTimeout)
		defer stop()
		return wsjson.Write(writeCtx, conn, msg)
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()
	// Send a fresh snapshot at most five times per second while rows are arriving.
	updates := time.NewTimer(snapshotInterval)
	updates.Stop()
	defer updates.Stop()
	var (
		changed <-chan struct{}
		flush   <-chan time.Time
	)
	disarmUpdate := func() {
		updates.Stop()
		flush = nil
	}
	sendState := func() error {
		disarmUpdate()
		snapshot, nextChange, err := s.snapshot()
		if err != nil {
			fmt.Fprintf(os.Stderr, "webui: %v\n", err)
			_ = conn.Close(websocket.StatusInternalError, "Could not send check state.")
			return err
		}
		changed = nextChange
		return send(response{State: &snapshot})
	}
	closeOn := func(sig closeSignal, ok bool) {
		if ok {
			_ = conn.Close(sig.code, sig.reason)
		}
	}
	if sendState() != nil {
		return
	}
	for {
		select {
		case sig, ok := <-readerClose:
			closeOn(sig, ok)
			return
		default:
		}
		select {
		case <-ctx.Done():
			return
		case sig, ok := <-readerClose:
			closeOn(sig, ok)
			return
		case <-heartbeat.C:
			pingCtx, stop := context.WithTimeout(ctx, heartbeatTimeout)
			err := conn.Ping(pingCtx)
			stop()
			if err != nil {
				return
			}
		case <-changed:
			// A nil channel disables change notifications until the next snapshot.
			changed = nil
			if flush == nil {
				updates.Reset(snapshotInterval)
				flush = updates.C
			}
		case <-flush:
			flush = nil
			if sendState() != nil {
				return
			}
		case cmd := <-commands:
			if ctx.Err() != nil {
				return
			}
			reply, nextChange := s.handleCommand(ctx, parent, cmd)
			if nextChange != nil {
				changed = nextChange
				disarmUpdate()
			}
			if send(reply) != nil {
				return
			}
		}
	}
}

func (s *runStore) handleCommand(ctx, serverCtx context.Context, cmd command) (response, <-chan struct{}) {
	reply := response{Id: cmd.Id}
	if !cmd.valid() {
		reply.Error = errInvalidCommand
		return reply, nil
	}
	switch cmd.Action {
	case "start":
		snapshot, changed, err := s.start(serverCtx, cmd.Check)
		if err != nil {
			reply.Error = commandErrorCode(err)
		} else {
			reply.State = &snapshot
			return reply, changed
		}
	case "cancel":
		if err := s.stop(cmd.RunId); err != nil {
			reply.Error = commandErrorCode(err)
		}
	case "shutdown":
		const stopChecksTimeout = 8 * time.Second
		stopCtx, done := context.WithTimeout(ctx, stopChecksTimeout)
		defer done()
		if err := s.stopAll(stopCtx); err != nil {
			reply.Error = errChecksStopping
		}
	}
	return reply, nil
}

func (s *runStore) downloadReport(w http.ResponseWriter, req *http.Request) {
	id, format, found := strings.Cut(req.PathValue(reportFileParam), ".")
	if !found || !validRunId(id) || (format != reportJson && format != reportYaml) {
		http.NotFound(w, req)
		return
	}
	data, date, ok := s.report(id)
	if !ok {
		http.NotFound(w, req)
		return
	}
	contents, err := data.Encode(format)
	if err != nil {
		http.Error(w, "Could not encode report.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/"+format)
	w.Header().Set("Content-Disposition", contentDispositionAttachment(fullcheck.ReportFileName(date, format), format))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(contents)
}

func contentDispositionAttachment(filename, format string) string {
	clean := path.Base(strings.ReplaceAll(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, filename), `\`, "/"))
	if clean == "." || clean == ".." || clean == "" {
		clean = "report." + format
	}
	return cmp.Or(mime.FormatMediaType("attachment", map[string]string{"filename": clean}), fmt.Sprintf(`attachment; filename="report.%s"`, format))
}

func commandErrorCode(err error) commandError {
	if code, ok := errors.AsType[commandError](err); ok {
		return code
	}
	log.Printf("webui: command failed: %v", err)
	return errCommandFailed
}

func decodeCommand(message []byte) (command, error) {
	decoder := json.NewDecoder(bytes.NewReader(message))
	decoder.DisallowUnknownFields()
	var cmd command
	if err := decoder.Decode(&cmd); err != nil {
		return command{}, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return command{}, errors.New("expected one command")
	}
	return cmd, nil
}

func readSocketCommands(
	ctx context.Context,
	conn *websocket.Conn,
	commands chan<- command,
	allowCommand func() bool,
	cancel context.CancelFunc,
) <-chan closeSignal {
	readerClose := make(chan closeSignal, 1)
	reject := func(code websocket.StatusCode, reason string) {
		select {
		case readerClose <- closeSignal{code: code, reason: reason}:
		default:
		}
	}
	go func() {
		defer close(readerClose)
		for {
			kind, message, err := conn.Read(ctx)
			if err != nil {
				cancel()
				return
			}
			if !allowCommand() {
				reject(websocket.StatusPolicyViolation, "Too many commands.")
				return
			}
			if kind != websocket.MessageText {
				reject(websocket.StatusInvalidFramePayloadData, "Invalid command.")
				return
			}
			cmd, err := decodeCommand(message)
			if err != nil {
				reject(websocket.StatusInvalidFramePayloadData, "Invalid command.")
				return
			}
			select {
			case commands <- cmd:
			case <-ctx.Done():
				return
			default:
				reject(websocket.StatusPolicyViolation, "Too many pending commands.")
				return
			}
		}
	}()
	return readerClose
}
