package screens

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/webhost"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

type webhostModel struct {
	fetchState
	canceled    bool
	progress    string
	table       table.Model
	items       []fullcheck.WebhostItemDto
	farmTimeout bool
	farmLimit   time.Duration
	err         error
	out         webhost.RunOut
}

type webhostProducerStartedMsg struct{ out webhost.RunOut }
type webhostProducerDoneMsg webhost.Summary
type webhostItemMsg webhost.Item
type webhostDiscoveredMsg webhost.Discovery

func newWebhostModel() *webhostModel {
	t := primitives.NewTable(true)
	t.Help.ShortSeparator = primitives.DotChar
	return &webhostModel{table: t, fetchState: newFetchState(false)}
}

func openWebhost(ctx context.Context, targets []config.WebhostTarget) (Screen, tea.Cmd) {
	model := newWebhostModel()
	model.fetching = true
	model.progress = "webhost checker => running..."
	model.farmLimit = config.Get().Checkers.Webhost.FarmTimeout
	start := func() tea.Msg { return webhostProducerStartedMsg{out: webhost.Run(ctx, targets)} }
	return model, tea.Batch(model.spinner.Tick, start)
}

func (model *webhostModel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case webhostProducerStartedMsg:
		model.out = msg.out
		return webhostConsumerCmd(model.out)
	case webhostItemMsg:
		model.processItem(msg)
		return webhostConsumerCmd(model.out)
	case webhostDiscoveredMsg:
		if msg.Found > 0 {
			model.progress = fmt.Sprintf("webhost checker => discovered hosts: %d", msg.Found)
		}
		return webhostConsumerCmd(model.out)
	case webhostProducerDoneMsg:
		if model.finish() {
			model.canceled = true
		}
		model.farmTimeout, model.err = msg.FarmTimeout, msg.Err
	case tea.KeyPressMsg:
		var cmd tea.Cmd
		model.table, cmd = model.table.Update(msg)
		return cmd
	case spinner.TickMsg:
		return model.tick(msg)
	}
	return nil
}

func (model *webhostModel) View() string {
	var r string
	limit := config.Get().Checkers.Webhost.TableMaxVisibleRows
	total := len(model.table.Rows())
	if total > 0 {
		over := ""
		if total > limit {
			over = " 👀"
		}
		inner := model.table.View() +
			"\n " + model.table.HelpView() +
			primitives.SubtleStyle.Render(fmt.Sprintf("; cursor: %d/%d%s", model.table.Cursor()+1, total, over))
		r += primitives.TableOuterBorderStyle().Render(inner) + "\n\n"
	}
	if model.fetching {
		r += model.statusLine(model.progress) + "\n"
	}
	if model.farmTimeout {
		r += "⏰ farming timeout exceeded"
		if model.farmLimit > 0 {
			r += " (" + model.farmLimit.String() + ")"
		}
		r += "\n"
	}
	if model.canceled || errors.Is(model.err, context.Canceled) {
		r += "⚠️ canceled\n"
	} else if model.err != nil {
		r += resultErrorText(model.err, "⚠️ error: "+primitives.TerminalText(model.err.Error())) + "\n"
	}
	return r + fmt.Sprintf("count: %d pcs.", total)
}

func webhostConsumerCmd(out webhost.RunOut) tea.Cmd {
	return func() tea.Msg {
		for out.Out != nil || out.Discovered != nil {
			select {
			case v, ok := <-out.Out:
				if !ok {
					out.Out = nil
					continue
				}
				return webhostItemMsg(v)
			case v, ok := <-out.Discovered:
				if !ok {
					out.Discovered = nil
					continue
				}
				return webhostDiscoveredMsg(v)
			}
		}
		return webhostProducerDoneMsg(<-out.Summary)
	}
}

func webhostRowKey(item fullcheck.WebhostItemDto) string {
	return item.Group + "\x00" + item.IP + "\x00" + strconv.Itoa(item.Port) + "\x00" + item.Sni
}

func (model *webhostModel) applyItems(items []fullcheck.WebhostItemDto) {
	limit := config.Get().Checkers.Webhost.TableMaxVisibleRows
	restoreCursor := saveCursor(&model.table, model.items, webhostRowKey)

	model.items = append(model.items, items...)
	slices.SortStableFunc(model.items, func(a, b fullcheck.WebhostItemDto) int {
		if aRu, bRu := a.Location == "RU", b.Location == "RU"; aRu != bRu {
			if aRu {
				return 1
			}
			return -1
		}
		return cmp.Compare(primitives.TerminalText(a.Group), primitives.TerminalText(b.Group))
	})

	rows := make([]table.Row, 0, len(model.items))
	for _, item := range model.items {
		tlsVer := ""
		if item.Tls != nil {
			tlsVer = item.Tls.V
		}
		tcp1620 := fullcheck.ErrorFromStatus(item.Tcp1620)
		siberian := fullcheck.ErrorFromStatus(item.Siberian)
		rows = append(rows, primitives.TerminalRow(table.Row{
			cmp.Or(item.Group, "—"),
			cmp.Or(item.Org, "—"),
			cmp.Or(item.AS, "—"),
			cmp.Or(formatLocationFlag(item.Location), "—"),
			webhostPrettyIpCell(item.IP, item.IpKind),
			cmp.Or(item.Prefix, "—"),
			webhostPrettyAlive(fullcheck.ErrorFromStatus(item.Alive)),
			cmp.Or(tlsVer, "—"),
			webhostPrettyCertCell(item.Tls),
			webhostPrettyRestriction(webhost.Tcp1620Outcome(tcp1620), tcp1620),
			webhostPrettyRestriction(webhost.SiberianOutcome(siberian), siberian),
			webhostPrettyTiming(item.TcpMs, item.TlsMs, item.HttpMs),
		}))
	}

	columns := primitives.AutoColumns(rows, []primitives.ColumnSpec{
		{Title: "Group"},
		{Title: "Org"},
		{Title: "AS", MinWidth: 7},
		{Title: "Loc", FixedWidth: 5},
		{Title: "IP"},
		{Title: "Prefix"},
		{Title: "Alive", MinWidth: 6},
		{Title: "TlsV"},
		{Title: "Cert SAN/CN"},
		{Title: "Tcp 16-20"},
		{Title: "Siberian"},
		{Title: "Timing"},
	})
	model.table.SetColumns(columns)
	model.table.SetRows(rows)
	model.table.SetHeight(primitives.TableHeight(rows, limit))
	model.table.SetWidth(primitives.TableWidth(columns))
	restoreCursor(model.items)
}

func (model *webhostModel) processItem(msg webhostItemMsg) {
	item := fullcheck.WebhostItem(webhost.Item(msg))
	model.progress = fmt.Sprintf(
		`webhost checker => for "%s" host is ready: %s`,
		primitives.TerminalText(msg.Group),
		cmp.Or(item.IP, "—"),
	)
	model.applyItems([]fullcheck.WebhostItemDto{item})
}
