package webui

import (
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	maxRatePeers     = 1_024
	ratePeerLifetime = time.Minute
)

type peerRate struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

type peerLimiter struct {
	mu        sync.Mutex
	peers     map[netip.Addr]peerRate
	nextSweep time.Time
	limit     rate.Limit
	burst     int
	now       func() time.Time
}

func newPeerLimiter(limit rate.Limit, burst int) *peerLimiter {
	return &peerLimiter{
		peers: make(map[netip.Addr]peerRate),
		limit: limit,
		burst: burst,
		now:   time.Now,
	}
}

func (l *peerLimiter) allow(ip netip.Addr) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !now.Before(l.nextSweep) {
		l.sweepLocked(now)
	}
	ip = ratePeerKey(ip)
	state, exists := l.peers[ip]
	if !exists {
		if len(l.peers) >= maxRatePeers {
			l.sweepLocked(now)
			if len(l.peers) >= maxRatePeers {
				return false
			}
		}
		state.limiter = rate.NewLimiter(l.limit, l.burst)
	}
	state.lastSeen = now
	l.peers[ip] = state
	return state.limiter.AllowN(now, 1)
}

func (l *peerLimiter) sweepLocked(now time.Time) {
	for peer, state := range l.peers {
		if now.Sub(state.lastSeen) >= ratePeerLifetime {
			delete(l.peers, peer)
		}
	}
	l.nextSweep = now.Add(ratePeerLifetime)
}

func ratePeerKey(ip netip.Addr) netip.Addr {
	if !ip.IsValid() {
		return netip.Addr{}
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	return ip
}
