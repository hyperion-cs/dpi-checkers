package inetutil

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
)

const (
	ifaceCacheTTL = 5 * time.Second

	IpLoopback    IpKind = "loopback"
	IpPrivate     IpKind = "private"
	IpLinkLocal   IpKind = "link-local"
	IpShared      IpKind = "shared"
	IpUnspecified IpKind = "unspecified"
)

var (
	ErrLocalInterface = errors.New("invalid local network interface")

	cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")
	ifaceCache  struct {
		mu      sync.Mutex
		iface   string
		addr    *net.TCPAddr
		expires time.Time
	}
)

type (
	IpKind           string
	InterfaceAddress struct {
		Name string
		Ip   netip.Addr
	}
)

// ClassifyIp identifies non-public address ranges. Other addresses return the empty kind.
func ClassifyIp(addr netip.Addr) IpKind {
	addr = addr.Unmap()
	switch {
	case addr.IsUnspecified():
		return IpUnspecified
	case addr.IsLoopback():
		return IpLoopback
	case addr.IsPrivate():
		return IpPrivate
	case addr.IsLinkLocalUnicast():
		return IpLinkLocal
	case cgnatPrefix.Contains(addr):
		return IpShared
	default:
		return ""
	}
}

func IsLocalIp(addr netip.Addr) bool {
	kind := ClassifyIp(addr)
	return kind != "" && kind != IpUnspecified
}

func IsNonPublicIp(addr netip.Addr) bool {
	return ClassifyIp(addr) != ""
}

func ValidateLocalInterface() error {
	_, err := localDialAddr(config.Get().InetUtil.Iface)
	return err
}

func LocalInterfaceAddresses() ([]InterfaceAddress, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return fallbackLocalInterfaceAddresses()
	}
	var addresses []InterfaceAddress
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		ips, err := interfaceIps(&iface)
		if err != nil {
			continue
		}
		for _, ip := range ips {
			if IsLocalIp(ip) {
				addresses = append(addresses, InterfaceAddress{Name: iface.Name, Ip: ip})
			}
		}
	}
	return addresses, nil
}

func ResolveHost(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

func DialDnsResolver(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer, err := newDialer(config.Get().InetUtil.Iface, network)
	if err != nil {
		return nil, err
	}
	return dialFrom(ctx, dialer, network, addr)
}

func RandomLabel(alphabet string, length int) string {
	if length <= 0 || alphabet == "" {
		return ""
	}
	label := make([]byte, length)
	for i := range label {
		label[i] = alphabet[rand.IntN(len(alphabet))]
	}
	return string(label)
}

func newDialer(iface, network string) (net.Dialer, error) {
	localAddr, err := cachedLocalDialAddr(iface)
	if err != nil {
		return net.Dialer{}, err
	}
	var dialer net.Dialer
	if localAddr != nil {
		if strings.HasPrefix(network, "udp") {
			dialer.LocalAddr = &net.UDPAddr{IP: localAddr.IP}
		} else {
			dialer.LocalAddr = localAddr
		}
	}
	return dialer, nil
}

func cachedLocalDialAddr(iface string) (*net.TCPAddr, error) {
	if iface == "" {
		return nil, nil
	}
	now := time.Now()
	ifaceCache.mu.Lock()
	if ifaceCache.iface == iface && now.Before(ifaceCache.expires) {
		addr := ifaceCache.addr
		ifaceCache.mu.Unlock()
		return addr, nil
	}
	ifaceCache.mu.Unlock()

	addr, err := localDialAddr(iface)
	if err != nil {
		return nil, err
	}
	ifaceCache.mu.Lock()
	ifaceCache.iface, ifaceCache.addr, ifaceCache.expires = iface, addr, time.Now().Add(ifaceCacheTTL)
	ifaceCache.mu.Unlock()
	return addr, nil
}

func localDialAddr(iface string) (*net.TCPAddr, error) {
	if iface == "" {
		return nil, nil
	}
	addr, parseErr := netip.ParseAddr(iface)
	err := parseErr
	if parseErr != nil {
		addr, err = ifaceNameToIp4(iface)
	}
	if err != nil {
		return nil, fmt.Errorf("%w %q: %v", ErrLocalInterface, iface, err)
	}
	if !addr.Is4() {
		return nil, fmt.Errorf("%w %q: only IPv4 is supported", ErrLocalInterface, iface)
	}
	if addr.IsUnspecified() {
		return nil, fmt.Errorf("%w %q: source address is unspecified", ErrLocalInterface, iface)
	}
	if parseErr == nil {
		conn, bindErr := net.ListenUDP("udp4", &net.UDPAddr{IP: addr.AsSlice(), Port: 0})
		if bindErr == nil {
			conn.Close()
		} else if errors.Is(bindErr, syscall.EADDRNOTAVAIL) {
			return nil, fmt.Errorf("%w %q: %w", ErrLocalInterface, iface, bindErr)
		}
	}
	return &net.TCPAddr{IP: addr.AsSlice()}, nil
}

func dialFrom(ctx context.Context, dialer net.Dialer, network, addr string) (net.Conn, error) {
	conn, err := dialer.DialContext(ctx, network, addr)
	if dialer.LocalAddr != nil && errors.Is(err, syscall.EADDRNOTAVAIL) {
		return nil, fmt.Errorf("%w %q: %w", ErrLocalInterface, dialer.LocalAddr, err)
	}
	return conn, err
}

func ifaceNameToIp4(name string) (netip.Addr, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return netip.Addr{}, err
	}
	addresses, err := interfaceIps(iface)
	if err != nil {
		return netip.Addr{}, err
	}
	for _, ip := range addresses {
		if ip.Is4() {
			return ip, nil
		}
	}
	return netip.Addr{}, errors.New("no IPv4 address on the interface")
}

func interfaceIps(iface *net.Interface) ([]netip.Addr, error) {
	addresses, err := iface.Addrs()
	if err != nil {
		return nil, err
	}
	ips := make([]netip.Addr, 0, len(addresses))
	for _, addr := range addresses {
		if network, ok := addr.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(network.IP); ok {
				ips = append(ips, ip.Unmap())
			}
		}
	}
	return ips, nil
}
