package webui

import (
	"fmt"
	"net/netip"
	"testing"
	"time"
)

func TestPeerLimiterSweepsExpiredWhenFull(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	limiter := newPeerLimiter(1, 1)
	limiter.now = func() time.Time { return now }

	for i := range maxRatePeers {
		addr := netip.MustParseAddr(fmt.Sprintf("10.0.%d.%d", i/256, i%256))
		if !limiter.allow(addr) {
			t.Fatalf("initial peer %s rejected at index %d", addr, i)
		}
	}

	// Active peers filling the table must still cap newcomers before expiry.
	extra := netip.MustParseAddr("192.0.2.1")
	if limiter.allow(extra) {
		t.Fatal("accepted new peer while table was full of active peers")
	}

	// Advance past peer lifetime without waiting for an external sweep trigger:
	// the next newcomer must evict stale peers instead of self-locking out.
	now = now.Add(ratePeerLifetime)
	if !limiter.allow(extra) {
		t.Fatal("rejected new peer after all previous peers expired")
	}
	if len(limiter.peers) != 1 {
		t.Fatalf("expected 1 active peer after sweep, got %d", len(limiter.peers))
	}
}
