package screens

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/dns"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

type dnsFocus uint8

const (
	dnsFocusProviders dnsFocus = iota
	dnsFocusLeak
	dnsFocusSystem
	dnsFocusLeakSummary
)

type dnsModel struct {
	fetchState
	canceled      bool
	progress      string
	showSystem    bool
	showProviders bool
	showLeak      bool
	focus         dnsFocus
	systemErr     error
	systemCell    *dnsProviderCell
	plainErr      error
	dohErr        error
	leakErr       error
	leakItems     []inetlookup.IpInfoStrings
	leakExit      *inetlookup.IpInfoStrings
	leakVerdict   *fullcheck.StatusDto
	providerRows  map[string]dnsVerdictModel
	providerOrder []string
	providerTable table.Model
	leakTable     table.Model
	out           dnsChannelModel
}

type dnsVerdictModel struct {
	plain, doh *dnsProviderCell
}

type dnsProviderCell struct {
	errs     []error
	findings []dns.Finding
	pending  bool
}

type dnsChannelModel struct {
	system        <-chan dns.ProviderResult
	providerPlain <-chan dns.ProviderResult
	providerDoh   <-chan dns.ProviderResult
	leak          <-chan dns.LeakResult
	leakExit      <-chan *inetlookup.IpInfoStrings
}

type dnsProducerStartedMsg struct {
	out         dnsChannelModel
	checkSystem bool
	plain, doh  []string
}

type dnsProducerDoneMsg struct{}
type dnsSystemMsg dns.ProviderResult
type dnsLeakMsg dns.LeakResult
type dnsLeakExitMsg struct {
	info *inetlookup.IpInfoStrings
}
type dnsProviderMsg struct {
	result dns.ProviderResult
	doh    bool
}

func newDnsModel() *dnsModel {
	return &dnsModel{
		fetchState:    newFetchState(false),
		showProviders: true,
		showLeak:      true,
		providerRows:  map[string]dnsVerdictModel{},
		providerTable: primitives.NewTable(true),
		leakTable:     primitives.NewTable(false),
	}
}

func openDns(ctx context.Context) (Screen, tea.Cmd) {
	model := newDnsModel()
	model.fetching = true
	return model, tea.Batch(model.spinner.Tick, dnsProducerStartCmd(ctx))
}

func (model *dnsModel) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case dnsProducerStartedMsg:
		model.out = msg.out
		if msg.checkSystem {
			model.showSystem = true
			model.systemCell = &dnsProviderCell{pending: true}
		}
		model.initProviders(msg.plain, msg.doh)
	case dnsSystemMsg:
		model.processSystem(msg)
	case dnsProviderMsg:
		model.processProvider(msg)
	case dnsLeakMsg:
		model.processLeak(msg)
	case dnsLeakExitMsg:
		model.leakExit = msg.info
	case dnsProducerDoneMsg:
		if model.finish() {
			model.canceled = true
			model.markPendingProvidersCanceled()
		}
		model.out = dnsChannelModel{}
		model.focusPopulatedTable()
		model.updateProviderTable()
		return nil
	case spinner.TickMsg:
		return model.tick(msg)
	case tea.KeyPressMsg:
		return model.updateTables(msg)
	default:
		return nil
	}
	return dnsConsumerCmd(model.out)
}

func (model *dnsModel) View() string {
	var r string
	providerTotal, leakTotal := len(model.providerTable.Rows()), len(model.leakTable.Rows())
	showProviders := model.showProviders && (providerTotal > 0 || !model.fetching)
	showLeft := (model.showSystem && model.systemCell != nil) || showProviders
	showRight := model.showLeak && (leakTotal > 0 || !model.fetching)
	leakVerdict := model.leakSummaryStatus()
	showSubRow := (model.showSystem && model.systemCell != nil) ||
		(showRight && (leakVerdict != nil || model.fetching))

	var providerCol, leakCol string
	if showLeft {
		var lines []string
		lines = append(lines, "> DNS resolvers censorship")
		if showSubRow {
			sub := ""
			if model.showSystem && model.systemCell != nil {
				sub = "System DNS (OS default): " + model.systemCell.text(model.fetching)
				if model.focus == dnsFocusSystem {
					sub = primitives.ActiveRowStyle.Render(sub)
				}
				sub = "  " + sub
			}
			lines = append(lines, sub)
		}
		if showProviders {
			lines = append(lines, dnsTableView(model.providerTable))
		}
		for _, section := range []struct {
			label string
			err   error
		}{{"system", model.systemErr}, {"plain", model.plainErr}, {"doh", model.dohErr}} {
			if warning := dnsSectionWarning(section.label, section.err); warning != "" {
				lines = append(lines, primitives.WarningStyle.Render(warning))
			}
		}
		providerCol = strings.Join(lines, "\n")
	}
	if showRight {
		var lines []string
		lines = append(lines, "> Current DNS resolver hijacking test")
		if showSubRow {
			sub := ""
			if leakVerdict != nil {
				sub = "Summary: " + formatDnsLeakSummary(leakVerdict)
				if model.focus == dnsFocusLeakSummary {
					sub = primitives.ActiveRowStyle.Render(sub)
				}
				sub = "  " + sub
			} else if model.fetching {
				sub = "  Summary: ⏰ checking..."
			}
			lines = append(lines, sub)
		}
		warning := dnsSectionWarning("", model.visibleLeakErr())
		if leakTotal == 0 {
			fallback := "⚠️ No DNS resolver results"
			if model.canceled {
				fallback = "⚠️ canceled"
			}
			wrapped := ansi.Wrap(cmp.Or(warning, fallback), 46, " ")
			lines = append(lines, primitives.TableOuterBorderStyle().Render(" "+strings.ReplaceAll(wrapped, "\n", " \n ")+" "))
		} else {
			tblView := dnsTableView(model.leakTable)
			lines = append(lines, tblView)
			if warning != "" {
				wrapped := ansi.Wrap(warning, max(1, lipgloss.Width(tblView)), " ")
				lines = append(lines, primitives.WarningStyle.Render(wrapped))
			}
		}
		leakCol = strings.Join(lines, "\n")
	}
	if providerCol != "" || leakCol != "" {
		if providerCol != "" && leakCol != "" && !showProviders {
			r += lipgloss.JoinHorizontal(lipgloss.Top, providerCol, "  ", leakCol)
		} else {
			r += lipgloss.JoinHorizontal(lipgloss.Top, providerCol, leakCol)
		}
		if model.fetching || model.canceled {
			r += "\n\n"
		}
	}
	if model.fetching {
		r += model.statusLine(model.progress) + "\n"
	} else if model.canceled {
		r += "⚠️ canceled\n"
	}
	return r
}

func (model *dnsModel) updateTables(msg tea.KeyPressMsg) tea.Cmd {
	key := primitives.NormKey(msg.String())
	hasProviders := model.fetching || len(model.providerTable.Rows()) > 0
	hasLeak := model.fetching || len(model.leakTable.Rows()) > 0
	switch model.focus {
	case dnsFocusSystem:
		switch key {
		case "down":
			if hasProviders {
				model.setFocus(dnsFocusProviders)
			} else if hasLeak {
				model.setFocus(dnsFocusLeak)
			}
		case "right":
			if model.canFocusLeakSummary() {
				model.setFocus(dnsFocusLeakSummary)
			} else if hasLeak {
				model.setFocus(dnsFocusLeak)
			}
		}
		return nil
	case dnsFocusLeakSummary:
		switch key {
		case "down":
			if hasLeak {
				model.setFocus(dnsFocusLeak)
			} else if hasProviders {
				model.setFocus(dnsFocusProviders)
			}
		case "left":
			if model.canFocusSystem() {
				model.setFocus(dnsFocusSystem)
			} else if hasProviders {
				model.setFocus(dnsFocusProviders)
			}
		}
		return nil
	}
	switch key {
	case "left":
		if hasProviders {
			model.setFocus(dnsFocusProviders)
		}
	case "right":
		if hasLeak {
			model.setFocus(dnsFocusLeak)
		}
	default:
		focused := &model.providerTable
		if model.focus == dnsFocusLeak {
			focused = &model.leakTable
		}
		if key == "up" && focused.Cursor() == 0 {
			if model.focus == dnsFocusProviders && model.canFocusSystem() {
				model.setFocus(dnsFocusSystem)
				return nil
			}
			if model.focus == dnsFocusLeak && model.canFocusLeakSummary() {
				model.setFocus(dnsFocusLeakSummary)
				return nil
			}
		}
		var cmd tea.Cmd
		*focused, cmd = focused.Update(msg)
		return cmd
	}
	return nil
}

func (model *dnsModel) initProviders(plain, doh []string) {
	for _, name := range plain {
		verdict := model.providerRows[name]
		verdict.plain = &dnsProviderCell{pending: true}
		model.providerRows[name] = verdict
	}
	for _, name := range doh {
		verdict := model.providerRows[name]
		verdict.doh = &dnsProviderCell{pending: true}
		model.providerRows[name] = verdict
	}
	model.updateProviderTable()
}

func (model *dnsModel) markPendingProvidersCanceled() {
	if model.systemCell != nil && model.systemCell.pending {
		model.systemCell = &dnsProviderCell{errs: []error{context.Canceled}}
	}
	for name, verdict := range model.providerRows {
		if verdict.plain != nil && verdict.plain.pending {
			verdict.plain = &dnsProviderCell{errs: []error{context.Canceled}}
		}
		if verdict.doh != nil && verdict.doh.pending {
			verdict.doh = &dnsProviderCell{errs: []error{context.Canceled}}
		}
		model.providerRows[name] = verdict
	}
}

func (model *dnsModel) processSystem(msg dnsSystemMsg) {
	model.systemCell = &dnsProviderCell{errs: msg.Errs, findings: msg.Findings}
	model.progress = fmt.Sprintf("[System] %s", model.systemCell.text(model.fetching))
}

func (model *dnsModel) processProvider(msg dnsProviderMsg) {
	verdict := model.providerRows[msg.result.Provider]
	cell := &dnsProviderCell{errs: msg.result.Errs, findings: msg.result.Findings}
	protocol := "plain"
	if msg.doh {
		verdict.doh = cell
		protocol = "doh"
	} else {
		verdict.plain = cell
	}
	model.providerRows[msg.result.Provider] = verdict
	model.progress = fmt.Sprintf("[%s] %s: %s", primitives.TerminalText(msg.result.Provider), protocol, cell.text(model.fetching))
	model.updateProviderTable()
}

func (model *dnsModel) processLeak(msg dnsLeakMsg) {
	model.progress = "dns leak received"
	if msg.Err != nil {
		if model.leakErr == nil || (!dns.IsPersistentLeakError(model.leakErr) && dns.IsPersistentLeakError(msg.Err)) {
			model.leakErr = msg.Err
		}
		model.progress = "dns leak internal err"
	}
	model.applyLeakItems(msg.Items)
}

func (model *dnsModel) visibleLeakErr() error {
	if len(model.leakItems) == 0 || dns.IsPersistentLeakError(model.leakErr) || errors.Is(model.leakErr, fullcheck.ErrUnknownReason) {
		return model.leakErr
	}
	return nil
}

func (model *dnsModel) leakSummaryStatus() *fullcheck.StatusDto {
	if model.leakVerdict != nil {
		return model.leakVerdict
	}
	return fullcheck.DnsLeakVerdict(dns.AssessLeak(model.leakItems, model.leakExit))
}

func (model *dnsModel) canFocusSystem() bool {
	return model.showSystem && model.systemCell != nil
}

func (model *dnsModel) canFocusLeakSummary() bool {
	return model.leakSummaryStatus() != nil
}

func (model *dnsModel) focusPopulatedTable() {
	hasProviders, hasLeak := len(model.providerTable.Rows()) > 0, len(model.leakTable.Rows()) > 0
	if !hasProviders && !hasLeak {
		switch {
		case model.canFocusSystem():
			model.setFocus(dnsFocusSystem)
		case model.canFocusLeakSummary():
			model.setFocus(dnsFocusLeakSummary)
		}
		return
	}
	if hasProviders != hasLeak {
		if hasProviders {
			model.setFocus(dnsFocusProviders)
		} else {
			model.setFocus(dnsFocusLeak)
		}
	}
}

func (model *dnsModel) setFocus(target dnsFocus) {
	if model.focus == target &&
		(target != dnsFocusProviders || model.providerTable.Focused()) &&
		(target != dnsFocusLeak || model.leakTable.Focused()) {
		return
	}
	model.focus = target
	model.providerTable.Blur()
	model.leakTable.Blur()
	model.providerTable.SetStyles(primitives.TableStyle(target == dnsFocusProviders))
	model.leakTable.SetStyles(primitives.TableStyle(target == dnsFocusLeak))
	switch target {
	case dnsFocusProviders:
		model.providerTable.Focus()
	case dnsFocusLeak:
		model.leakTable.Focus()
	}
}

func (model *dnsModel) applyLeakItems(items []inetlookup.IpInfoStrings) {
	if len(items) == 0 {
		return
	}
	restoreCursor := saveCursor(&model.leakTable, model.leakItems, func(it inetlookup.IpInfoStrings) string { return it.Ip })
	model.leakItems = dns.MergeLeakItems(model.leakItems, items)
	rows := make([]table.Row, 0, len(model.leakItems))
	for _, item := range model.leakItems {
		rows = append(rows, primitives.TerminalRow(table.Row{
			formatResultIp(item.Ip, item.IpKind),
			item.Subnet,
			item.Asn,
			item.Org,
			formatLocationFlag(item.Location),
		}))
	}
	columns := primitives.AutoColumns(rows, []primitives.ColumnSpec{
		{Title: "IP"},
		{Title: "Prefix"},
		{Title: "AS", MinWidth: 7},
		{Title: "Org"},
		{Title: "Location", FixedWidth: 8},
	})
	model.setTableRows(&model.leakTable, columns, rows)
	restoreCursor(model.leakItems)
}

func (model *dnsModel) updateProviderTable() {
	restoreCursor := saveCursor(&model.providerTable, model.providerOrder, func(id string) string { return id })
	ids := make([]string, 0, len(model.providerRows))
	for id := range model.providerRows {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		return strings.Compare(primitives.TerminalText(a), primitives.TerminalText(b))
	})
	model.providerOrder = ids

	rows := make([]table.Row, 0, len(ids))
	for _, id := range ids {
		s := model.providerRows[id]
		rows = append(rows, table.Row{primitives.TerminalText(id), s.plain.text(model.fetching), s.doh.text(model.fetching)})
	}
	columns := primitives.AutoColumns(rows, []primitives.ColumnSpec{
		{Title: "Provider", MinWidth: 14},
		{Title: "Plain", MinWidth: 14},
		{Title: "DoH", MinWidth: 14},
	})
	model.setTableRows(&model.providerTable, columns, rows)
	restoreCursor(model.providerOrder)
}

func (model *dnsModel) setTableRows(tbl *table.Model, columns []table.Column, rows []table.Row) {
	tbl.SetColumns(columns)
	tbl.SetRows(rows)
	limit := config.Get().Checkers.Dns.TableMaxVisibleRows
	height := max(primitives.TableHeight(model.providerTable.Rows(), limit), primitives.TableHeight(model.leakTable.Rows(), limit))
	model.providerTable.SetHeight(height)
	model.leakTable.SetHeight(height)
	tbl.SetWidth(primitives.TableWidth(columns))
}

func dnsProducerStartCmd(ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		plan := dns.Prepare()
		return dnsProducerStartedMsg{
			checkSystem: plan.CheckSystem(),
			plain:       plan.PlainProviders(),
			doh:         plan.DohProviders(),
			out: dnsChannelModel{
				system:        plan.SystemGochan(ctx),
				leak:          plan.LeakGochan(ctx),
				leakExit:      plan.LeakExitGochan(ctx),
				providerPlain: plan.PlainGochan(ctx),
				providerDoh:   plan.DohGochan(ctx),
			},
		}
	}
}

func dnsConsumerCmd(out dnsChannelModel) tea.Cmd {
	return func() tea.Msg {
		for out.system != nil || out.providerPlain != nil || out.providerDoh != nil || out.leak != nil || out.leakExit != nil {
			select {
			case v, ok := <-out.system:
				if !ok {
					out.system = nil
					continue
				}
				return dnsSystemMsg(v)
			case v, ok := <-out.providerPlain:
				if !ok {
					out.providerPlain = nil
					continue
				}
				return dnsProviderMsg{result: v}
			case v, ok := <-out.providerDoh:
				if !ok {
					out.providerDoh = nil
					continue
				}
				return dnsProviderMsg{result: v, doh: true}
			case v, ok := <-out.leak:
				if !ok {
					out.leak = nil
					continue
				}
				return dnsLeakMsg(v)
			case v, ok := <-out.leakExit:
				if !ok {
					out.leakExit = nil
					continue
				}
				return dnsLeakExitMsg{info: v}
			}
		}
		return dnsProducerDoneMsg{}
	}
}

func dnsSectionWarning(label string, err error) string {
	if err == nil {
		return ""
	}
	prefix := "⚠️ "
	if label != "" {
		prefix += label + ": "
	}
	if errors.Is(err, context.Canceled) {
		return prefix + "canceled"
	}
	return resultErrorText(err, prefix+primitives.TerminalText(err.Error()))
}

func dnsTableView(tbl table.Model) string {
	tblView := tbl.View()
	total := len(tbl.Rows())
	help := fmt.Sprintf("↑/↓%s←/→: table%s%d/%d", primitives.DotChar, primitives.DotChar, min(tbl.Cursor()+1, total), total)
	lines := strings.Split(ansi.Wrap(help, max(1, lipgloss.Width(tblView)-2), " "), "\n")
	for i, line := range lines {
		lines[i] = " " + primitives.SubtleStyle.Render(line)
	}
	return primitives.TableOuterBorderStyle().Render(tblView + "\n" + strings.Join(lines, "\n"))
}
