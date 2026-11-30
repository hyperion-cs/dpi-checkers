package geolite

import (
	"cmp"
	"context"
	"errors"
	"log"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/updatefile"
)

const (
	retryInterval = time.Minute
	maxCheckWait  = time.Hour
)

var errUpdateFailed = errors.New("IP metadata update failed")

type Options struct {
	DataDir        string
	Read           config.GeoliteCsvPaths
	Dest           config.GeoliteCsvPaths
	Remote         config.GeoliteCsvPaths
	RepoOwner      string
	RepoName       string
	RepoBranch     string
	Timestamp      string
	Force          bool
	StartupTimeout time.Duration
	UpdatesEnabled bool
	UpdatePeriod   time.Duration
	UpdateTimeout  time.Duration
}

type Provider struct {
	options Options
	updater func(context.Context, bool, bool) (*Data, error)
	active  atomic.Pointer[Data]

	loadMu      sync.Mutex
	loadedStamp [3]csvFileStamp
	mu          sync.Mutex
	done        chan struct{}
	forced      chan error
	startup     *startupWait
}

type (
	csvFileStamp struct {
		modTime time.Time
		size    int64
	}
	startupWait struct {
		done     chan struct{}
		deadline time.Time
		err      error
	}
)

func ResolveOptions(cfg *config.Config) Options {
	const defStartupTimeout = 15 * time.Minute
	source := cfg.Updater.Geolite
	managedDir := cfg.DataPath(source.Dir)
	dest := config.GeoliteCsvPaths{
		Asn:    config.ResolvePath(managedDir, source.Asn.To),
		Region: config.ResolvePath(managedDir, source.Region.To),
		Names:  config.ResolvePath(managedDir, source.Names.To),
	}
	custom := cfg.InetLookupGeoliteCsv
	return Options{
		DataDir: cfg.DataDir,
		Read: config.GeoliteCsvPaths{
			Asn:    cmp.Or(custom.Asn, dest.Asn),
			Region: cmp.Or(custom.Region, dest.Region),
			Names:  cmp.Or(custom.Names, dest.Names),
		},
		Dest:           dest,
		Remote:         config.GeoliteCsvPaths{Asn: source.Asn.From, Region: source.Region.From, Names: source.Names.From},
		RepoOwner:      source.Owner,
		RepoName:       source.Repo,
		RepoBranch:     source.Branch,
		Timestamp:      cfg.DataPath(cfg.Updater.InetLookupTsFile),
		Force:          cfg.Updater.ForceInetLookupUpdate,
		StartupTimeout: cmp.Or(cfg.InetLookup.StartupTimeout, defStartupTimeout),
		UpdatesEnabled: cfg.InetLookup.UpdatesEnabled,
		UpdatePeriod:   cfg.InetLookup.UpdatePeriod,
		UpdateTimeout:  cfg.InetLookup.UpdateTimeout,
	}
}

func NewProvider(options Options) *Provider {
	p := &Provider{options: options}
	p.updater = p.update
	return p
}

// Init begins preparing the provider and maintaining its data for ctx's lifetime.
func (p *Provider) Init(ctx context.Context) (<-chan error, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done != nil {
		return p.forced, p.done
	}
	p.done = make(chan struct{})
	p.startup = &startupWait{done: make(chan struct{}), deadline: time.Now().Add(p.options.StartupTimeout)}
	if p.options.Force {
		p.forced = make(chan error, 1)
	}
	go p.maintain(ctx, p.startup)
	return p.forced, p.done
}

// Snapshot returns one immutable version of the data for the entire query.
func (p *Provider) Snapshot(ctx context.Context) (*Data, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if data := p.active.Load(); data != nil {
		return data, nil
	}
	p.mu.Lock()
	startup := p.startup
	p.mu.Unlock()
	if startup != nil {
		if err := startup.wait(ctx); err != nil {
			return nil, err
		}
		if data := p.active.Load(); data != nil {
			return data, nil
		}
	}
	return p.loadOnce(ctx)
}

func (p *Provider) loadOnce(ctx context.Context) (*Data, error) {
	p.loadMu.Lock()
	defer p.loadMu.Unlock()
	if data := p.active.Load(); data != nil {
		return data, nil
	}
	data, err := loadCsv(ctx, p.options.Read, &p.options.DataDir)
	if err != nil {
		return nil, err
	}
	stamps, _ := readCsvStamps(p.options.Read)
	p.publishLocked(data, stamps)
	return data, nil
}

func (p *Provider) publishLocked(data *Data, stamps [3]csvFileStamp) {
	if stamps != ([3]csvFileStamp{}) {
		p.loadedStamp = stamps
	}
	p.active.Store(data)
}

func (p *Provider) maintain(ctx context.Context, startup *startupWait) {
	defer close(p.done)
	auto := p.options.UpdatesEnabled && p.options.usesManagedFiles()
	force := p.forced != nil

	prepareCtx, cancelPrepare := context.WithDeadline(ctx, startup.deadline)
	data, loadErr := p.loadOnce(prepareCtx)
	repairOnStartup := data == nil && (force || auto)
	var updateErr error
	if repairOnStartup {
		updateCtx := prepareCtx
		if force {
			updateCtx = ctx
		}
		data, updateErr = p.refresh(updateCtx, force, p.options.Read == p.options.Dest)
		loadErr = updateErr
	}
	p.finishStartup(startup, data, loadErr)
	cancelPrepare()

	if !repairOnStartup && (force || auto) {
		_, updateErr = p.refresh(ctx, force, false)
	}
	if force {
		p.forced <- updateResult(updateErr)
		close(p.forced)
	} else if updateErr != nil && ctx.Err() == nil {
		log.Printf("inetlookup: %v", updateErr)
	}
	if !auto {
		return
	}

	timer := time.NewTimer(p.nextCheckWait())
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			repair := p.active.Load() == nil && p.options.Read == p.options.Dest
			if _, err := p.refresh(ctx, false, repair); err != nil && ctx.Err() == nil {
				log.Printf("inetlookup: %v", err)
			}
			timer.Reset(p.nextCheckWait())
		}
	}
}

func (p *Provider) nextCheckWait() time.Duration {
	if p.active.Load() == nil {
		return retryInterval
	}
	remaining := updatefile.NextDue(p.options.Timestamp, p.options.UpdatePeriod)
	if remaining < retryInterval {
		return retryInterval
	}
	return min(remaining, maxCheckWait)
}

func (p *Provider) finishStartup(wait *startupWait, data *Data, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if data == nil {
		wait.err = err
	}
	close(wait.done)
	p.startup = nil
}

func (p *Provider) refresh(ctx context.Context, force, repair bool) (*Data, error) {
	data, err := p.updater(ctx, force, repair)
	if data != nil {
		stamps, _ := readCsvStamps(p.options.Read)
		p.loadMu.Lock()
		p.publishLocked(data, stamps)
		p.loadMu.Unlock()
		return data, err
	}
	if err != nil {
		return nil, err
	}
	if existing := p.active.Load(); existing != nil {
		if p.options.Read == p.options.Dest {
			if reloaded, reloadErr := p.reloadIfStampsChanged(ctx); reloaded != nil || reloadErr != nil {
				return reloaded, reloadErr
			}
		}
		return existing, nil
	}
	return p.loadOnce(ctx)
}

func (p *Provider) reloadIfStampsChanged(ctx context.Context) (*Data, error) {
	stamps, ok := readCsvStamps(p.options.Dest)
	if !ok {
		return nil, nil
	}
	p.loadMu.Lock()
	defer p.loadMu.Unlock()
	if stamps == p.loadedStamp {
		return nil, nil
	}
	data, err := loadCsv(ctx, p.options.Read, &p.options.DataDir)
	if err != nil {
		return nil, err
	}
	p.publishLocked(data, stamps)
	return data, nil
}

func (o Options) usesManagedFiles() bool {
	return o.Read.Asn == o.Dest.Asn || o.Read.Region == o.Dest.Region || o.Read.Names == o.Dest.Names
}

func (w *startupWait) wait(ctx context.Context) error {
	timer := time.NewTimer(time.Until(w.deadline))
	defer timer.Stop()
	select {
	case <-w.done:
		return w.err
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		select {
		case <-w.done:
			return w.err
		default:
			return context.DeadlineExceeded
		}
	}
}

func readCsvStamps(paths config.GeoliteCsvPaths) ([3]csvFileStamp, bool) {
	var stamps [3]csvFileStamp
	for i, path := range [3]string{paths.Asn, paths.Region, paths.Names} {
		info, err := os.Stat(path)
		if err != nil {
			return [3]csvFileStamp{}, false
		}
		stamps[i] = csvFileStamp{modTime: info.ModTime(), size: info.Size()}
	}
	return stamps, true
}

func updateResult(err error) error {
	if err == nil {
		return nil
	}
	log.Printf("inetlookup: %v", err)
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return context.DeadlineExceeded
	}
	return errUpdateFailed
}
