package inetutil

import (
	"errors"
	"io"
	"testing"
)

func TestKnownErr(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{"eof", io.EOF, ErrTcpConnClosed},
		{"unexpected eof", io.ErrUnexpectedEOF, ErrTcpConnClosed},
		{"transport eof", errors.New("net/http: Transport failed to read from server: EOF"), ErrTcpConnClosed},
		{"unrecognized name alert", tlsAlertUnrecognizedName, ErrTlsUnrecognizedName},
		{"unrecognized name msg", errors.New("remote error: tls: unrecognized name"), ErrTlsUnrecognizedName},
		{"no alpn alert", tlsAlertNoApplicationProtocol, ErrTlsNoAlpn},
		{"no alpn msg", errors.New("remote error: tls: no application protocol"), ErrTlsNoAlpn},
		{"not tls msg", errors.New("tls: first record does not look like a TLS handshake"), ErrTlsNotTls},
		{"h2 stream protocol error", errors.New("stream error: stream ID 1; PROTOCOL_ERROR; received from peer"), ErrHttpMalformedResponse},
		{"h2 stream internal error", errors.New("stream error: stream ID 1; INTERNAL_ERROR; received from peer"), ErrHttpMalformedResponse},
		{"h2 head data error", errors.New("protocol error: received DATA on a HEAD request"), ErrHttpMalformedResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := knownErr(tc.err); !errors.Is(got, tc.want) {
				t.Fatalf("knownErr(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
