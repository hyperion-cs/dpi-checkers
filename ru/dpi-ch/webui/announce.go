package webui

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

var lanIfacePrefixes = [...]string{"en", "eth", "wl", "wi-fi", "ethernet"}

func printAvailableAt(w io.Writer, listener netip.AddrPort, addresses []inetutil.InterfaceAddress) {
	printAvailableAtFormatted(w, listener, addresses, supportsHyperlinks(w))
}

func printAvailableAtFormatted(w io.Writer, listener netip.AddrPort, addresses []inetutil.InterfaceAddress, hyperlinks bool) {
	boundIp := listener.Addr().Unmap()
	names := make(map[netip.Addr]string)
	for _, address := range addresses {
		ip := address.Ip
		if !boundIp.IsUnspecified() && ip != boundIp {
			continue
		}
		// IPv6 link-local destinations need a zone, which the Host check rejects.
		if ip.Is6() && (boundIp.Is4() || ip.IsLinkLocalUnicast()) {
			continue
		}
		if name, exists := names[ip]; exists && name != address.Name {
			names[ip] = ""
		} else {
			names[ip] = address.Name
		}
	}

	fallback := boundIp
	if boundIp.IsUnspecified() {
		fallback = netip.AddrFrom4([4]byte{127, 0, 0, 1})
	}
	if _, exists := names[fallback]; !exists {
		names[fallback] = ""
	}

	ips := slices.SortedFunc(maps.Keys(names), func(a, b netip.Addr) int {
		return cmp.Or(cmp.Compare(announceRank(a, names[a]), announceRank(b, names[b])), a.Compare(b))
	})

	type link struct{ url, name string }
	links := make([]link, 0, len(ips))
	port := strconv.Itoa(int(listener.Port()))
	width := 0
	for _, ip := range ips {
		url := "http://" + net.JoinHostPort(ip.String(), port)
		width = max(width, len(url))
		links = append(links, link{url, names[ip]})
	}
	fmt.Fprintln(w, "Available at:")
	for _, link := range links {
		display := link.url
		if hyperlinks {
			display = ansi.SetHyperlink(link.url) + link.url + ansi.ResetHyperlink()
		}
		if link.name == "" {
			fmt.Fprintf(w, "  - %s\n", display)
		} else {
			fmt.Fprintf(w, "  - %s%s (%s)\n", display, strings.Repeat(" ", width-len(link.url)), link.name)
		}
	}
}

func supportsHyperlinks(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	if runtime.GOOS == "windows" {
		return os.Getenv("WT_SESSION") != "" ||
			os.Getenv("TERM_PROGRAM") != "" ||
			os.Getenv("TERM") != "" ||
			os.Getenv("ANSICON") != ""
	}
	return true
}

func announceRank(ip netip.Addr, name string) int {
	if ip.Is6() {
		if ip.IsLoopback() {
			return 6
		}
		return 7
	}
	switch inetutil.ClassifyIp(ip) {
	case inetutil.IpLoopback:
		return 0
	case inetutil.IpPrivate:
		lan := isLanIface(name)
		if lan && ip.As4()[0] == 192 {
			return 1
		}
		if lan || ip.As4()[0] == 192 {
			return 2
		}
		return 3
	case inetutil.IpShared:
		return 4
	default:
		return 5
	}
}

func isLanIface(name string) bool {
	lower := strings.ToLower(name)
	for _, p := range lanIfacePrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}
