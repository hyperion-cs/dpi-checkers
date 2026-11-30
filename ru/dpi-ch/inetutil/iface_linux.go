//go:build linux

package inetutil

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/netip"
	"syscall"
)

// fallbackLocalInterfaceAddresses queries local IP addresses via an unbound
// NETLINK_ROUTE RTM_GETADDR dump, which works on Android 11+ where SELinux
// blocks bind() on netlink sockets and RTM_GETLINK used by net.Interfaces.
func fallbackLocalInterfaceAddresses() ([]InterfaceAddress, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)

	const reqLen = syscall.SizeofNlMsghdr + syscall.SizeofIfAddrmsg
	req := make([]byte, reqLen)
	binary.NativeEndian.PutUint32(req[0:4], reqLen)
	binary.NativeEndian.PutUint16(req[4:6], syscall.RTM_GETADDR)
	binary.NativeEndian.PutUint16(req[6:8], syscall.NLM_F_REQUEST|syscall.NLM_F_DUMP)
	binary.NativeEndian.PutUint32(req[8:12], 1)

	if err := syscall.Sendto(fd, req, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return nil, err
	}

	buf := make([]byte, max(syscall.Getpagesize(), 32768))
	var addresses []InterfaceAddress
	for {
		n, _, err := syscall.Recvfrom(fd, buf, 0)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return nil, err
		}
		multi := false
		for _, m := range msgs {
			if m.Header.Flags&syscall.NLM_F_MULTI != 0 {
				multi = true
			}
			switch m.Header.Type {
			case syscall.NLMSG_DONE:
				return addresses, nil
			case syscall.NLMSG_ERROR:
				if len(m.Data) >= 4 {
					if code := int32(binary.NativeEndian.Uint32(m.Data[:4])); code != 0 {
						return nil, syscall.Errno(-code)
					}
				}
			case syscall.RTM_NEWADDR:
				if addr, ok := parseNetlinkLocalAddr(m); ok {
					addresses = append(addresses, addr)
				}
			}
		}
		if !multi {
			return addresses, nil
		}
	}
}

func parseNetlinkLocalAddr(m syscall.NetlinkMessage) (InterfaceAddress, bool) {
	if len(m.Data) < syscall.SizeofIfAddrmsg {
		return InterfaceAddress{}, false
	}
	var expectedLen int
	switch m.Data[0] {
	case syscall.AF_INET:
		expectedLen = 4
	case syscall.AF_INET6:
		expectedLen = 16
	default:
		return InterfaceAddress{}, false
	}
	attrs, err := syscall.ParseNetlinkRouteAttr(&m)
	if err != nil {
		return InterfaceAddress{}, false
	}
	var localBytes, addrBytes []byte
	var label string
	for _, a := range attrs {
		switch a.Attr.Type {
		case syscall.IFA_LOCAL:
			localBytes = a.Value
		case syscall.IFA_ADDRESS:
			addrBytes = a.Value
		case syscall.IFA_LABEL:
			label = string(bytes.TrimRight(a.Value, "\x00"))
		}
	}
	ipBytes := localBytes
	if len(ipBytes) == 0 {
		ipBytes = addrBytes
	}
	if len(ipBytes) != expectedLen {
		return InterfaceAddress{}, false
	}
	ip, ok := netip.AddrFromSlice(ipBytes)
	if !ok {
		return InterfaceAddress{}, false
	}
	ip = ip.Unmap()
	if !IsLocalIp(ip) {
		return InterfaceAddress{}, false
	}
	return InterfaceAddress{Name: label, Ip: ip}, true
}
