package webui

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

func TestPrintAvailableAt(t *testing.T) {
	addresses := []inetutil.InterfaceAddress{
		{Name: "lo0", Ip: netip.MustParseAddr("::1")},
		{Name: "wlan0", Ip: netip.MustParseAddr("192.168.0.114")},
		{Name: "lo0", Ip: netip.MustParseAddr("127.0.0.1")},
		{Name: "eth0", Ip: netip.MustParseAddr("10.1.2.3")},
		{Name: "eth1", Ip: netip.MustParseAddr("10.1.2.3")},
		{Name: "wlan0", Ip: netip.MustParseAddr("fe80::1")},
	}
	for _, test := range []struct {
		name, bind string
		addresses  []inetutil.InterfaceAddress
		want       string
	}{
		{
			name: "dual stack", bind: "[::]:8080", addresses: addresses,
			want: "Available at:\n" +
				"  - http://127.0.0.1:8080     (lo0)\n" +
				"  - http://192.168.0.114:8080 (wlan0)\n" +
				"  - http://10.1.2.3:8080\n" +
				"  - http://[::1]:8080         (lo0)\n",
		},
		{
			name: "IPv4 only", bind: "0.0.0.0:8080", addresses: addresses,
			want: "Available at:\n" +
				"  - http://127.0.0.1:8080     (lo0)\n" +
				"  - http://192.168.0.114:8080 (wlan0)\n" +
				"  - http://10.1.2.3:8080\n",
		},
		{
			name: "priority order", bind: "[::]:8080",
			addresses: []inetutil.InterfaceAddress{
				{Name: "wlan0", Ip: netip.MustParseAddr("fd00::1")},
				{Name: "lo", Ip: netip.MustParseAddr("::1")},
				{Name: "eth1", Ip: netip.MustParseAddr("169.254.1.2")},
				{Name: "rmnet_data3", Ip: netip.MustParseAddr("100.64.1.2")},
				{Name: "vEthernet (WSL)", Ip: netip.MustParseAddr("172.25.0.1")},
				{Name: "docker0", Ip: netip.MustParseAddr("172.17.0.1")},
				{Name: "tun0", Ip: netip.MustParseAddr("10.8.0.2")},
				{Name: "vboxnet0", Ip: netip.MustParseAddr("192.168.56.1")},
				{Name: "eth0", Ip: netip.MustParseAddr("10.0.0.5")},
				{Name: "wlan0", Ip: netip.MustParseAddr("192.168.1.42")},
				{Name: "lo", Ip: netip.MustParseAddr("127.0.0.1")},
			},
			want: "Available at:\n" +
				"  - http://127.0.0.1:8080    (lo)\n" +
				"  - http://192.168.1.42:8080 (wlan0)\n" +
				"  - http://10.0.0.5:8080     (eth0)\n" +
				"  - http://192.168.56.1:8080 (vboxnet0)\n" +
				"  - http://10.8.0.2:8080     (tun0)\n" +
				"  - http://172.17.0.1:8080   (docker0)\n" +
				"  - http://172.25.0.1:8080   (vEthernet (WSL))\n" +
				"  - http://100.64.1.2:8080   (rmnet_data3)\n" +
				"  - http://169.254.1.2:8080  (eth1)\n" +
				"  - http://[::1]:8080        (lo)\n" +
				"  - http://[fd00::1]:8080    (wlan0)\n",
		},
		{
			name: "loopback listener", bind: "127.0.0.1:8080", addresses: addresses,
			want: "Available at:\n  - http://127.0.0.1:8080 (lo0)\n",
		},
		{
			name: "fallback", bind: "[::]:8080",
			want: "Available at:\n  - http://127.0.0.1:8080\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output strings.Builder
			printAvailableAt(&output, netip.MustParseAddrPort(test.bind), test.addresses)
			if got := output.String(); got != test.want {
				t.Errorf("startup links:\n%swant:\n%s", got, test.want)
			}
		})
	}
}

func TestPrintAvailableAtHyperlinks(t *testing.T) {
	addresses := []inetutil.InterfaceAddress{
		{Name: "lo0", Ip: netip.MustParseAddr("::1")},
		{Name: "wlan0", Ip: netip.MustParseAddr("192.168.0.114")},
		{Name: "lo0", Ip: netip.MustParseAddr("127.0.0.1")},
		{Name: "eth0", Ip: netip.MustParseAddr("10.1.2.3")},
		{Name: "eth1", Ip: netip.MustParseAddr("10.1.2.3")},
	}
	var output strings.Builder
	if supportsHyperlinks(&output) {
		t.Fatal("non-TTY writer should not advertise hyperlink support")
	}
	printAvailableAtFormatted(&output, netip.MustParseAddrPort("[::]:8080"), addresses, true)
	got := output.String()
	for _, url := range []string{
		"http://127.0.0.1:8080",
		"http://192.168.0.114:8080",
		"http://10.1.2.3:8080",
		"http://[::1]:8080",
	} {
		wantLink := ansi.SetHyperlink(url) + url + ansi.ResetHyperlink()
		if !strings.Contains(got, wantLink) {
			t.Errorf("output missing OSC 8 link %q:\n%s", wantLink, got)
		}
	}
	wantPlain := "Available at:\n" +
		"  - http://127.0.0.1:8080     (lo0)\n" +
		"  - http://192.168.0.114:8080 (wlan0)\n" +
		"  - http://10.1.2.3:8080\n" +
		"  - http://[::1]:8080         (lo0)\n"
	if stripped := ansi.Strip(got); stripped != wantPlain {
		t.Fatalf("stripped output:\n%swant:\n%s", stripped, wantPlain)
	}
}
