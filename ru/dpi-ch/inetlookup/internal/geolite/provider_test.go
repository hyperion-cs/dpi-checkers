package geolite

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/configtest"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/updatefile"
)

const providerTestTimeout = 5 * time.Second

func TestInitWarmsLocalDataWhileForcedUpdateRuns(t *testing.T) {
	paths := installedFixture(t, t.TempDir())
	p := NewProvider(Options{Read: paths, Dest: paths, StartupTimeout: time.Second, Force: true})
	ctx, cancel := context.WithTimeout(t.Context(), providerTestTimeout)
	defer cancel()
	started := make(chan struct{})
	finish := make(chan struct{})
	var calls atomic.Int32
	updateErr := errors.New("source unavailable")
	p.updater = func(ctx context.Context, force, repair bool) (*Data, error) {
		if calls.Add(1) != 1 || !force || repair {
			t.Errorf("unexpected update call: force=%v, repair=%v", force, repair)
			return nil, updateErr
		}
		close(started)
		select {
		case <-finish:
			return nil, updateErr
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	forced, done := p.Init(ctx)
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("forced update did not start")
	}

	secondForce, secondDone := p.Init(ctx)
	if secondForce != forced || secondDone != done {
		t.Fatal("repeated Init started another lifecycle")
	}
	snapshot, err := p.Snapshot(ctx)
	ip := netip.MustParseAddr("31.44.8.1")
	if err != nil || snapshot.IpInfo(ip).Asn != 200351 {
		t.Fatalf("local data unavailable during forced update: %v", err)
	}
	close(finish)
	if err := <-forced; !errors.Is(err, errUpdateFailed) {
		t.Fatalf("forced result = %v", err)
	}
	<-done
	if snapshotAfter, err := p.Snapshot(ctx); err != nil || snapshotAfter != snapshot || calls.Load() != 1 {
		t.Fatalf("failed refresh changed the active snapshot: %v", err)
	}
}

func TestColdInitSharesInstallationAcrossQueries(t *testing.T) {
	dir := t.TempDir()
	paths := installedFixture(t, dir)
	p := NewProvider(Options{
		Read: paths, Dest: paths, StartupTimeout: time.Second, UpdatesEnabled: true,
	})
	if err := os.Remove(paths.Asn); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), providerTestTimeout)
	defer cancel()
	started := make(chan struct{})
	installed := make(chan struct{})
	p.updater = func(ctx context.Context, force, repair bool) (*Data, error) {
		if force || !repair {
			t.Errorf("unexpected update call: force=%v, repair=%v", force, repair)
		}
		close(started)
		select {
		case <-installed:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	forced, done := p.Init(ctx)
	if forced != nil {
		t.Fatal("ordinary startup exposed a forced result channel")
	}
	defer func() { cancel(); <-done }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("missing local data did not start an update")
	}

	query, stopQuery := context.WithCancel(ctx)
	defer stopQuery()
	first, firstWaiting := startQuery(p, query)
	second, secondWaiting := startQuery(p, ctx)
	for _, waiting := range []<-chan struct{}{firstWaiting, secondWaiting} {
		select {
		case <-waiting:
		case <-ctx.Done():
			t.Fatal("query did not wait for startup")
		}
	}
	stopQuery()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled query got %v", err)
	}
	select {
	case err := <-second:
		t.Fatalf("query finished before installation: %v", err)
	default:
	}
	installedFixture(t, dir)
	close(installed)
	if err := <-second; err != nil {
		t.Fatalf("query did not get the installed data: %v", err)
	}
}

type waitingContext struct {
	context.Context
	waiting chan struct{}
}

func (ctx waitingContext) Done() <-chan struct{} {
	close(ctx.waiting)
	return ctx.Context.Done()
}

func startQuery(p *Provider, ctx context.Context) (<-chan error, <-chan struct{}) {
	waiting := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := p.Snapshot(waitingContext{Context: ctx, waiting: waiting})
		result <- err
	}()
	return result, waiting
}

func TestColdInitRecoversAfterStartupTimeout(t *testing.T) {
	dir := t.TempDir()
	paths := installedFixture(t, dir)
	if err := os.Remove(paths.Asn); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		p := NewProvider(Options{
			Read: paths, Dest: paths, StartupTimeout: time.Second, UpdatesEnabled: true,
		})
		ctx, cancel := context.WithCancel(t.Context())
		started := make(chan struct{})
		installed := make(chan struct{})
		attempts := 0
		p.updater = func(ctx context.Context, force, repair bool) (*Data, error) {
			attempts++
			if force || !repair {
				t.Errorf("attempt %d: force=%t, repair=%t", attempts, force, repair)
			}
			if attempts == 1 {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			}
			installedFixture(t, dir)
			close(installed)
			return nil, nil
		}
		_, done := p.Init(ctx)
		defer func() { cancel(); <-done }()

		<-started
		if _, err := p.Snapshot(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cold lookup returned %v, want startup deadline", err)
		}
		select {
		case <-installed:
		case <-time.After(2 * time.Minute):
			t.Fatal("maintenance did not retry automatically")
		}
		synctest.Wait()
		snapshot, err := p.Snapshot(ctx)
		if err != nil || snapshot.IpInfo(netip.MustParseAddr("31.44.8.1")).Asn != 200351 {
			t.Fatalf("lookup after retry returned %v, %v", snapshot, err)
		}
	})
}

func TestColdForcedUpdateOutlivesStartupTimeout(t *testing.T) {
	dir := t.TempDir()
	paths := installedFixture(t, dir)
	if err := os.Remove(paths.Asn); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		p := NewProvider(Options{Read: paths, Dest: paths, StartupTimeout: time.Second, Force: true})
		ctx, cancel := context.WithCancel(t.Context())
		started := make(chan struct{})
		install := make(chan struct{})
		p.updater = func(ctx context.Context, force, repair bool) (*Data, error) {
			if !force || !repair {
				t.Errorf("refresh: force=%t, repair=%t", force, repair)
			}
			close(started)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-install:
				installedFixture(t, dir)
				return nil, nil
			}
		}
		forced, done := p.Init(ctx)
		defer func() { cancel(); <-done }()
		<-started
		if _, err := p.Snapshot(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("cold lookup returned %v, want startup deadline", err)
		}
		select {
		case err := <-forced:
			t.Fatalf("startup timeout ended the forced update: %v", err)
		default:
		}
		close(install)
		if err := <-forced; err != nil {
			t.Fatal(err)
		}
		snapshot, err := p.Snapshot(ctx)
		if err != nil || snapshot.IpInfo(netip.MustParseAddr("31.44.8.1")).Asn != 200351 {
			t.Fatalf("lookup after forced update = %v, %v", snapshot, err)
		}
	})
}

func TestNextCheckWaitAvoidsMinutePollingWhenWarm(t *testing.T) {
	dir := t.TempDir()
	paths := installedFixture(t, dir)
	ts := filepath.Join(dir, "last-check")
	if err := updatefile.Touch(ts); err != nil {
		t.Fatal(err)
	}
	p := NewProvider(Options{
		Read: paths, Dest: paths, Timestamp: ts, StartupTimeout: time.Second, UpdatePeriod: 24 * time.Hour,
	})
	if got := p.nextCheckWait(); got != retryInterval {
		t.Fatalf("cold provider wait = %v, want %v", got, retryInterval)
	}
	if _, err := p.Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := p.nextCheckWait(); got != maxCheckWait {
		t.Fatalf("warm provider wait = %v, want %v", got, maxCheckWait)
	}
}

func TestResolveOptions(t *testing.T) {
	dir := t.TempDir()
	cfg := configtest.ReadYaml(t, `
data-dir: `+filepath.Join(dir, "data")+`
updater:
  enabled: false
  period: 4h
  timeout: 9s
  inetlookup-ts-file: metadata-ts
  geolite:
    cidr-as: {to: custom.csv}
inetlookup-geolitecsv:
  cidr-country: `+filepath.Join(dir, "manual", "country.csv")+`
inetlookup:
  updates-enabled: false
  update-period: 4h
  update-timeout: 5s
`)
	cfg.Updater.ForceInetLookupUpdate = true
	got := ResolveOptions(cfg)
	wantData := filepath.Join(dir, "data")
	if got.DataDir != wantData ||
		got.Read.Asn != filepath.Join(wantData, "geolite", "custom.csv") ||
		got.Dest.Region != filepath.Join(wantData, "geolite", "cidr-country.csv") ||
		got.Read.Region != filepath.Join(dir, "manual", "country.csv") ||
		got.Timestamp != filepath.Join(wantData, "metadata-ts") {
		t.Fatalf("unexpected paths: %+v", got)
	}
	if got.UpdatesEnabled || !got.Force || got.UpdatePeriod != 4*time.Hour || got.UpdateTimeout != 5*time.Second ||
		got.Remote.Asn != "GeoLite2-ASN-Blocks-IPv4.csv" || got.RepoBranch != "release" {
		t.Fatalf("unexpected source or update policy: %+v", got)
	}
}
