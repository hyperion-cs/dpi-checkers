package screens

import (
	"context"
	"errors"
	"fmt"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/table"
	tea "charm.land/bubbletea/v2"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/fullcheck"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/tui/primitives"
)

type fetchState struct {
	fetching  bool
	canceling bool
	spinner   spinner.Model
}

func newFetchState(fetching bool) fetchState {
	return fetchState{fetching: fetching, spinner: primitives.NewSpinner()}
}

func (f *fetchState) CanCancel() bool { return f.fetching && !f.canceling }
func (f *fetchState) MarkCanceling()  { f.canceling = true }

func (f *fetchState) tick(msg spinner.TickMsg) tea.Cmd {
	if !f.fetching {
		return nil
	}
	var cmd tea.Cmd
	f.spinner, cmd = f.spinner.Update(msg)
	return cmd
}

func (f *fetchState) finish() bool {
	wasCanceling := f.canceling
	f.fetching = false
	f.canceling = false
	return wasCanceling
}

func (f *fetchState) statusLine(progress string) string {
	if f.canceling {
		progress = "canceling..."
	}
	return fmt.Sprintf("%s %s", f.spinner.View(), progress)
}

func appendKV(lines *[]string, label, value string) {
	if value != "" {
		*lines = append(*lines, fmt.Sprintf("%-9s %s", label+":", value))
	}
}

func saveCursor[T any](tbl *table.Model, items []T, key func(T) string) func([]T) {
	cur := tbl.Cursor()
	if len(items) == 0 || cur < 0 || cur >= len(items) {
		return func([]T) {}
	}
	selectedKey := key(items[cur])
	if selectedKey == "" {
		return func([]T) {}
	}
	occ := 0
	for i := range cur {
		if key(items[i]) == selectedKey {
			occ++
		}
	}
	return func(next []T) {
		seen := 0
		for i, item := range next {
			if key(item) == selectedKey {
				if seen == occ {
					tbl.SetCursor(i)
					return
				}
				seen++
			}
		}
	}
}

var commonErrorExplanations = [...]struct {
	err  error
	expl string
}{
	{fullcheck.ErrUnknownReason, "The report contains no further details for this result."},
	{context.Canceled, "This check was canceled before it could finish."},
	{inetutil.ErrTcpConnTimeout, "The TCP connection timed out (no SYN-ACK received). For known public hosts this often indicates IP/TCP-level blocking by a censor (packet drop), though the host may also be unreachable."},
	{inetutil.ErrTcpConnReset, "The TCP connection was reset (RST). This often happens when a censor injects a TCP RST packet to block the connection, though the remote host can also reset it."},
	{inetutil.ErrTcpConnClosed, "The TCP connection closed unexpectedly (EOF). This can indicate a censor terminating the connection or an abrupt close by the remote peer."},
	{inetutil.ErrTcpReadTimeout, "The TCP probe hit its deadline while reading the response. This can indicate packet dropping by a censor."},
	{inetutil.ErrTcpWriteTimeout, "The TCP probe hit its deadline while sending data. This can indicate packet dropping by a censor."},
	{inetutil.ErrTlsHandshakeTimeout, "The TLS handshake did not finish before the deadline. This often indicates ClientHello/TLS dropping by a censor."},
	{inetutil.ErrTlsHandshakeFail, "The TLS handshake failed. This can indicate interference by a censor or a TLS negotiation mismatch."},
	{inetutil.ErrTlsNotTls, "The response did not look like a TLS handshake. This can happen when a censor redirects HTTPS to a plain-HTTP block page or the endpoint does not speak TLS."},
	{inetutil.ErrTlsNoAlpn, "The server rejected the offered ALPN protocols (no application protocol)."},
	{inetutil.ErrTlsUnrecognizedName, "The server rejected the requested server name (SNI) with an unrecognized_name TLS alert."},
	{inetutil.ErrTlsCertificateInvalid, "The TLS certificate could not be verified. This can indicate a censor intercepting TLS or a misconfigured server."},
	{inetutil.ErrTlsInternal, "The peer reported a TLS internal error during the handshake."},
	{inetutil.ErrTlsWriteBrokenPipe, "The TLS connection closed while the probe was still sending data."},
	{inetutil.ErrTlsBadRecordMac, "A TLS record failed its integrity check (bad record MAC)."},
	{inetutil.ErrTlsInvalidKeyShare, "The TLS handshake could not establish a shared key (invalid key share)."},
}

func commonErrorExplanation(err error) string {
	for _, entry := range commonErrorExplanations {
		if errors.Is(err, entry.err) {
			return entry.expl
		}
	}
	return ""
}
