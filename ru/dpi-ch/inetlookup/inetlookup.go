package inetlookup

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"sync"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup/internal/geolite"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"go4.org/netipx"
)

var (
	ErrUnavailable = errors.New("IP metadata unavailable")

	defaultLookup Lookup
)

type IpInfo struct {
	Ip         netip.Addr
	IpKind     inetutil.IpKind
	Asn        uint32
	Subnet     netip.Prefix
	Org        string
	CountryIso string
}

type IpInfoStrings struct {
	Ip       string
	IpKind   inetutil.IpKind `json:",omitempty" yaml:",omitempty"`
	Subnet   string
	Asn      string
	Org      string
	Location string
}

type Lookup struct {
	mu       sync.Mutex
	cfg      *config.Config
	options  geolite.Options
	provider *geolite.Provider
	cancel   context.CancelFunc
}

// Default returns the shared lookup handle without reading files or starting network requests.
func Default() *Lookup { return &defaultLookup }

// Init begins loading metadata in the background. The optional first channel
// reports a forced refresh. The second closes when background work has ended.
func Init(ctx context.Context) (forced <-chan error, done <-chan struct{}) {
	return Default().init(ctx)
}

func IpInfoAsStrings(info IpInfo) IpInfoStrings {
	result := IpInfoStrings{IpKind: info.IpKind, Org: info.Org, Location: info.CountryIso}
	if info.Ip.IsValid() {
		result.Ip = info.Ip.String()
	}
	if info.Subnet.IsValid() {
		result.Subnet = info.Subnet.String()
	}
	if info.Asn != 0 {
		result.Asn = fmt.Sprintf("AS%d", info.Asn)
	}
	return result
}

// IpInfo adds metadata to addresses using one consistent set of data.
// The returned entries retain their input addresses if metadata is unavailable.
func (l *Lookup) IpInfo(ctx context.Context, ips ...netip.Addr) ([]IpInfo, error) {
	items := make([]IpInfo, len(ips))
	needsProvider := false
	for i, ip := range ips {
		kind := inetutil.ClassifyIp(ip)
		items[i] = IpInfo{Ip: ip, IpKind: kind}
		needsProvider = needsProvider || kind == ""
	}
	if !needsProvider {
		return items, nil
	}
	lookup, err := l.snapshot(ctx)
	if err != nil {
		return items, err
	}
	for i, item := range items {
		if item.IpKind == "" {
			meta := lookup.IpInfo(item.Ip)
			items[i] = IpInfo{
				Ip:         item.Ip,
				Asn:        meta.Asn,
				Subnet:     meta.Subnet,
				Org:        meta.Org,
				CountryIso: meta.CountryIso,
			}
		}
	}
	return items, nil
}

func (l *Lookup) CountryCidrs(ctx context.Context, codes []string) (*netipx.IPSet, error) {
	lookup, err := l.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return lookup.CountryCidrs(codes), nil
}

func (l *Lookup) AsnCidrs(ctx context.Context, asns []uint32, ips []netip.Addr) (*netipx.IPSet, error) {
	lookup, err := l.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return lookup.AsnCidrs(asns, ips), nil
}

func (l *Lookup) OrgCidrs(ctx context.Context, terms []string, asns []uint32, ips []netip.Addr) (*netipx.IPSet, error) {
	lookup, err := l.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	return lookup.OrgCidrs(terms, asns, ips), nil
}

func (l *Lookup) init(ctx context.Context) (<-chan error, <-chan struct{}) {
	cfg := config.Get()
	l.mu.Lock()
	p := l.providerLocked(cfg)
	runCtx := ctx
	if l.cancel == nil {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithCancel(ctx)
		l.cancel = cancel
	}
	l.mu.Unlock()
	return p.Init(runCtx)
}

func (l *Lookup) providerLocked(cfg *config.Config) *geolite.Provider {
	if l.provider != nil && l.cfg == cfg {
		return l.provider
	}
	l.cfg = cfg
	options := geolite.ResolveOptions(cfg)
	if l.provider != nil && l.options == options {
		return l.provider
	}
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.options = options
	l.provider = geolite.NewProvider(options)
	return l.provider
}

func (l *Lookup) snapshot(ctx context.Context) (*geolite.Data, error) {
	cfg := config.Get()
	l.mu.Lock()
	p := l.providerLocked(cfg)
	l.mu.Unlock()
	data, err := p.Snapshot(ctx)
	if err == nil {
		return data, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	log.Printf("inetlookup: %v", err)
	return nil, ErrUnavailable
}
