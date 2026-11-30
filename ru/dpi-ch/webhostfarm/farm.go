package webhostfarm

import (
	"context"
	"encoding/binary"
	"errors"
	"iter"
	"math/rand/v2"
	"net/netip"
	"slices"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"

	"go4.org/netipx"
)

type Target struct {
	Subnets *netipx.IPSet
	Count   int
	Port    int
	Sni     string
}

func farm(ctx context.Context, opt Target, connectTimeout, handshakeTimeout time.Duration) iter.Seq[netip.Addr] {
	return func(yield func(netip.Addr) bool) {
		if opt.Count <= 0 {
			return
		}
		conn := inetutil.TlsConnOpt{
			Port:                opt.Port,
			Sni:                 opt.Sni,
			TcpConnTimeout:      connectTimeout,
			TlsHandshakeTimeout: handshakeTimeout,
		}
		found := 0
		for ip := range randomIpsIter(ctx, opt.Subnets) {
			conn.Ip = ip
			probe, err := inetutil.GetHandshakedUTlsConn(ctx, conn)
			if err != nil {
				if errors.Is(err, inetutil.ErrLocalInterface) || errors.Is(err, inetutil.ErrUnknownFingerprint) {
					return
				}
				continue
			}
			probe.Close()
			if ctx.Err() != nil || !yield(ip) {
				return
			}
			found++
			if found == opt.Count {
				return
			}
		}
		// Surface the last tried IP if every handshake failed so checkers report one failure instead of nothing.
		if found == 0 && conn.Ip.IsValid() && ctx.Err() == nil {
			yield(conn.Ip)
		}
	}
}

// randomIpsIter yields IPv4 addresses in uniform random order without repeats.
func randomIpsIter(ctx context.Context, subnets *netipx.IPSet) iter.Seq[netip.Addr] {
	type ipv4Range struct {
		start  uint32
		offset uint64 // cumulative address count before this range
		end    uint64 // exclusive upper bound
	}
	ranges := subnets.Ranges()
	ipv4 := make([]ipv4Range, 0, len(ranges))
	var total uint64
	for _, r := range ranges {
		if !r.From().Is4() {
			continue
		}
		from, to := r.From().As4(), r.To().As4()
		start := binary.BigEndian.Uint32(from[:])
		size := uint64(binary.BigEndian.Uint32(to[:])-start) + 1
		ipv4 = append(ipv4, ipv4Range{start: start, offset: total, end: total + size})
		total += size
	}

	return func(yield func(netip.Addr) bool) {
		// Sparse Fisher-Yates shuffle keeps O(1) time per pick with memory proportional to yielded count.
		swapped := make(map[uint64]uint64)
		resolve := func(i uint64) uint64 {
			if v, ok := swapped[i]; ok {
				return v
			}
			return i
		}
		for remaining := total; remaining > 0 && ctx.Err() == nil; remaining-- {
			pick := rand.Uint64N(remaining)
			last := remaining - 1
			index := resolve(pick)
			if pick != last {
				swapped[pick] = resolve(last)
			}
			delete(swapped, last)

			pos, _ := slices.BinarySearchFunc(ipv4, index, func(r ipv4Range, target uint64) int {
				if target < r.offset {
					return 1
				}
				if target >= r.end {
					return -1
				}
				return 0
			})
			var addr [4]byte
			binary.BigEndian.PutUint32(addr[:], ipv4[pos].start+uint32(index-ipv4[pos].offset))
			if !yield(netip.AddrFrom4(addr)) {
				return
			}
		}
	}
}
