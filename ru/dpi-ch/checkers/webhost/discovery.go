package webhost

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"

	"go4.org/netipx"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/gochan"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/subnetfilter"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/webhostfarm"
)

var errFarmTimeout = fmt.Errorf("webhost: discovery: %w", context.DeadlineExceeded)

type (
	targetFilter struct {
		input  checkInput
		count  int
		filter subnetfilter.Filter
	}
	filteredTarget struct {
		target     targetFilter
		subnets    *netipx.IPSet
		err        error
		resolveLog *resolveLog
	}
	resolveLogKey struct{}
	resolveLog    struct {
		details     []ResolveDetail
		localIP     netip.Addr
		hadIPv4     bool
		hasLocal    bool
		hasNotFound bool
		hasOther    bool
	}
	hostRunner struct {
		ctx           context.Context
		farmCtx       context.Context
		filterWorkers int
		farmOpt       webhostfarm.PoolOpt
		discoveredCh  chan Discovery
		checks        chan<- checkInput
		farmTimedOut  bool
		err           error
	}
)

func newHostRunner(ctx context.Context, appCfg *config.Config, discoveredCh chan Discovery, checks chan<- checkInput) (hostRunner, context.CancelFunc) {
	farmCtx, stopFarm := ctx, func() {}
	if timeout := appCfg.Checkers.Webhost.FarmTimeout; timeout > 0 {
		farmCtx, stopFarm = context.WithTimeoutCause(ctx, timeout, errFarmTimeout)
	}
	return hostRunner{
		ctx:           ctx,
		farmCtx:       farmCtx,
		filterWorkers: appCfg.Subnetfilter.Workers,
		farmOpt: webhostfarm.PoolOpt{
			Workers:          appCfg.WebhostFarm.Workers,
			ConnTimeout:      appCfg.WebhostFarm.TcpConnTimeout,
			HandshakeTimeout: appCfg.WebhostFarm.TlsHandshakeTimeout,
		},
		discoveredCh: discoveredCh,
		checks:       checks,
	}, stopFarm
}

func (r *hostRunner) compiler() *subnetfilter.Compiler {
	return subnetfilter.New(func(resolveCtx context.Context, host string) ([]net.IP, error) {
		ips, err := inetutil.ResolveHost(resolveCtx, host)
		if r.farmExpired() {
			return nil, errFarmTimeout
		}
		if err := resolveCtx.Err(); err != nil {
			return nil, err
		}
		if rec, ok := resolveCtx.Value(resolveLogKey{}).(*resolveLog); ok && rec != nil {
			ips = rec.add(host, ips, err)
		}
		return ips, err
	})
}

func (r *hostRunner) run(sfItems []targetFilter) {
	defer close(r.checks)
	jobs, pending, planned := r.planDiscovery(sfItems)
	if len(jobs) == 0 && len(pending) == 0 {
		close(r.discoveredCh)
		return
	}
	r.streamDiscovery(jobs, pending, planned)
}

func (r *hostRunner) planDiscovery(sfItems []targetFilter) (jobs []webhostfarm.Job[checkInput], unresolved []checkInput, planned int) {
	filtered := gochan.Map(r.ctx, r.filterWorkers, sfItems, func(target targetFilter) filteredTarget {
		filterCtx := r.ctx
		var rec *resolveLog
		if target.filter.UsesHost() {
			rec = &resolveLog{}
			filterCtx = context.WithValue(r.farmCtx, resolveLogKey{}, rec)
		}
		subnets, err := target.filter.Run(filterCtx)
		if err != nil && target.filter.UsesHost() && r.farmExpired() {
			err = errFarmTimeout
		}
		return filteredTarget{target: target, subnets: subnets, err: err, resolveLog: rec}
	})

	jobs = make([]webhostfarm.Job[checkInput], 0, len(sfItems))
	addUnresolved := func(in checkInput, err error, details []ResolveDetail) {
		log.Printf("subnetfilter => for %q: %v", in.group, err)
		planned++
		in.resolveErr, in.resolveDetails = err, details
		unresolved = append(unresolved, in)
	}

	for result := range filtered {
		target := result.target
		if result.err != nil {
			if r.ctx.Err() == nil && !errors.Is(result.err, errFarmTimeout) && target.filter.UsesHost() {
				if dnsErr, ok := errors.AsType[*net.DNSError](result.err); ok {
					details, _, _, _, _ := result.resolveLog.summary()
					if len(details) == 0 && dnsErr.Name != "" {
						details = []ResolveDetail{{Host: dnsErr.Name, Detail: cmp.Or(dnsErr.Err, result.err.Error())}}
					}
					addUnresolved(target.input, result.err, details)
					continue
				}
			}
			r.farmTimedOut = r.farmTimedOut || errors.Is(result.err, errFarmTimeout)
			r.err = errors.Join(r.err, result.err)
			log.Printf("subnetfilter => for %q: %v", target.input.group, result.err)
			continue
		}
		avail := ipv4AddrCount(result.subnets)
		if avail == 0 {
			if target.filter.UsesHost() {
				details, localIP, hadIPv4, hasLocal, allNotFound := result.resolveLog.summary()
				if hadIPv4 {
					continue
				}
				in := target.input
				resolveErr := ErrDnsNoAddr
				if hasLocal {
					in.ip, resolveErr = localIP, ErrDnsLocalAddr
				} else if allNotFound {
					resolveErr = ErrDnsNotFound
				}
				addUnresolved(in, resolveErr, details)
			}
			continue
		}
		planned += int(min(uint64(target.count), avail))
		log.Printf("subnetfilter => for %q found subnets: %d", target.input.group, len(result.subnets.Prefixes()))
		jobs = append(jobs, webhostfarm.Job[checkInput]{
			Bag: target.input,
			In:  webhostfarm.Target{Subnets: result.subnets, Count: target.count, Port: target.input.port, Sni: target.input.sni},
		})
	}
	return jobs, unresolved, planned
}

func (r *hostRunner) streamDiscovery(jobs []webhostfarm.Job[checkInput], pending []checkInput, planned int) {
	discovered := len(pending)
	r.publishDiscovery(Discovery{Found: discovered, Planned: planned})

	if len(jobs) > 0 {
		farmGochan := webhostfarm.Gochan(r.farmCtx, r.farmOpt, jobs)
		log.Println("webhostfarm => initialized")

	discovery:
		// Keep accepting discoveries while all check workers are busy.
		for {
			var send chan<- checkInput
			var next checkInput
			if len(pending) > 0 {
				send, next = r.checks, pending[0]
			}
			select {
			case <-r.ctx.Done():
				break discovery
			case send <- next:
				pending[0] = checkInput{}
				pending = pending[1:]
			case x, ok := <-farmGochan:
				if !ok {
					break discovery
				}
				log.Printf("webhostfarm => for %q discovered host %s", x.Bag.group, x.Ip)
				discovered++
				r.publishDiscovery(Discovery{Found: discovered, Planned: planned})

				job := x.Bag
				job.ip = x.Ip
				pending = append(pending, job)
			}
		}
	}
	r.farmTimedOut = r.farmTimedOut || context.Cause(r.farmCtx) == errFarmTimeout
	close(r.discoveredCh)

	// Checks for already discovered hosts keep the run context.
	for _, job := range pending {
		select {
		case <-r.ctx.Done():
			return
		case r.checks <- job:
		}
	}
}

func (r *hostRunner) publishDiscovery(d Discovery) {
	// Keep only the latest discovery update so callers can ignore intermediate ones.
	select {
	case <-r.discoveredCh:
	default:
	}
	r.discoveredCh <- d
}

func (r *hostRunner) farmExpired() bool {
	return context.Cause(r.farmCtx) == errFarmTimeout && r.ctx.Err() == nil
}

func (l *resolveLog) appendDetail(host, detail string) {
	if item := (ResolveDetail{Host: host, Detail: detail}); !slices.Contains(l.details, item) {
		l.details = append(l.details, item)
	}
}

func (l *resolveLog) add(host string, ips []net.IP, err error) []net.IP {
	if err != nil {
		if dnsErr, ok := errors.AsType[*net.DNSError](err); ok && dnsErr.IsNotFound {
			l.hasNotFound = true
			l.appendDetail(host, "no such host (NXDOMAIN)")
			return ips
		}
		l.hasOther = true
		if dnsErr, ok := errors.AsType[*net.DNSError](err); ok && dnsErr.Err != "" {
			l.appendDetail(host, dnsErr.Err)
		} else {
			l.appendDetail(host, err.Error())
		}
		return ips
	}

	var (
		publicIPs     []net.IP
		publicIPv4    bool
		hasPublicIPv6 bool
		nonPublic     []netip.Addr
	)
	for _, raw := range ips {
		addr, ok := netip.AddrFromSlice(raw)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		if inetutil.IsNonPublicIp(addr) {
			nonPublic = append(nonPublic, addr)
			continue
		}
		publicIPs = append(publicIPs, raw)
		publicIPv4 = publicIPv4 || addr.Is4()
		hasPublicIPv6 = hasPublicIPv6 || !addr.Is4()
	}
	if publicIPv4 {
		l.hadIPv4 = true
		return publicIPs
	}
	if len(nonPublic) > 0 {
		l.hasLocal = true
		var parts []string
		for _, addr := range nonPublic {
			if !l.localIP.IsValid() || (!l.localIP.Is4() && addr.Is4()) {
				l.localIP = addr
			}
			if part := fmt.Sprintf("%s (%s)", addr, inetutil.ClassifyIp(addr)); !slices.Contains(parts, part) {
				parts = append(parts, part)
			}
		}
		l.appendDetail(host, strings.Join(parts, ", "))
		return nil
	}
	l.hasOther = true
	detail := "no IPv4 address"
	if hasPublicIPv6 {
		detail = "IPv6 only"
	}
	l.appendDetail(host, detail)
	return ips
}

func (l *resolveLog) summary() (details []ResolveDetail, localIP netip.Addr, hadIPv4, hasLocal, allNotFound bool) {
	if l == nil {
		return nil, netip.Addr{}, false, false, false
	}
	return l.details, l.localIP, l.hadIPv4, l.hasLocal, l.hasNotFound && !l.hasOther
}

func filterItems(sf *subnetfilter.Compiler, targets []config.WebhostTarget) ([]targetFilter, error) {
	const (
		defTargetCount = 1
		defTargetPort  = 443
	)
	items := make([]targetFilter, 0, len(targets))
	for _, v := range targets {
		f, err := sf.Compile(v.Filter)
		if err != nil {
			log.Println("subnetfilter: compile", err)
			return nil, err
		}
		filterHost, _ := f.Hostname()
		items = append(items, targetFilter{
			count:  max(v.Count, defTargetCount),
			filter: f,
			input: checkInput{
				group:          v.Name,
				port:           cmp.Or(max(0, v.Port), defTargetPort),
				sni:            cmp.Or(v.Sni, filterHost),
				host:           cmp.Or(v.Host, filterHost),
				randomHostname: v.RandomHostname,
				tcp1620Skip:    v.Tcp1620skip,
				siberianSkip:   v.SiberianSkip,
			},
		})
	}
	return items, nil
}

func ipv4AddrCount(set *netipx.IPSet) uint64 {
	var total uint64
	for _, r := range set.Ranges() {
		if !r.From().Is4() {
			continue
		}
		from, to := r.From().As4(), r.To().As4()
		total += uint64(binary.BigEndian.Uint32(to[:])-binary.BigEndian.Uint32(from[:])) + 1
	}
	return total
}
