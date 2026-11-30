package testutil

import (
	"net"
	"testing"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/configtest"
)

func WebhostConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.Clone()
	cfg.DataDir = t.TempDir()
	cfg.Checkers.Webhost.Workers = 1
	cfg.Checkers.Webhost.FarmTimeout = 0
	cfg.Subnetfilter.Workers = 1
	cfg.WebhostFarm.Workers = 1
	cfg.InetUtil.Fingerprint = "chrome"
	return cfg
}

func DnsConfig(t *testing.T, raw string) *config.Config {
	t.Helper()
	return configtest.OverrideYaml(t, raw)
}

func DnsServer(t *testing.T, nxdomain string) string {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, addr, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var msg dnsmessage.Message
			if err := msg.Unpack(buf[:n]); err != nil || len(msg.Questions) == 0 || msg.Questions[0].Name.String() != nxdomain {
				continue
			}
			msg.Header.Response = true
			msg.Header.RCode = dnsmessage.RCodeNameError
			raw, err := msg.Pack()
			if err == nil {
				conn.WriteTo(raw, addr)
			}
		}
	}()
	t.Cleanup(func() { conn.Close(); <-done })
	return conn.LocalAddr().String()
}
