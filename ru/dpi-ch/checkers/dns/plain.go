package dns

import (
	"context"
	"errors"
	"log"
	"net"
	"net/netip"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/subnetfilter"
)

type addrLookupFunc func(ctx context.Context, resolver, target string, timeout time.Duration) ([]netip.Addr, error)

func (p Plan) checkSystemResult(ctx context.Context) ([]error, []Finding) {
	return p.runPlainProbes(ctx, []string{"system"}, p.systemLookup, "")
}

func (p Plan) checkPlainResult(ctx context.Context, index int) ([]error, []Finding) {
	provider := p.cfg.Checkers.Dns.Resolve.Providers[index].Plain
	return p.runPlainProbes(ctx, provider.Hosts, plainA, provider.Filter)
}

func (p Plan) runPlainProbes(ctx context.Context, hosts []string, lookup addrLookupFunc, providerFilter string) ([]error, []Finding) {
	resolve := &p.cfg.Checkers.Dns.Resolve
	opt := resolve.PlainOpt
	pctx, cancel := withProviderTimeout(ctx, opt.ProviderTimeout)
	defer cancel()

	dead := make([]bool, len(hosts))
	sf := subnetfilter.New(inetutil.ResolveHost)
	var findings []Finding

	probe := func(host, expected string, mismatch error, keep func(error) bool, failFast bool) {
		for i, addr := range hosts {
			if dead[i] || pctx.Err() != nil {
				continue
			}
			finding, markDead := p.probePlainAddr(pctx, sf, lookup, addr, host, expected, mismatch, opt.QueryTimeout)
			if pctx.Err() != nil {
				return
			}
			if markDead && failFast {
				dead[i] = true
			}
			if finding.Err == nil || (keep != nil && !keep(finding.Err)) {
				continue
			}
			if !errors.Is(finding.Err, mismatch) {
				log.Printf("dns plain: %s via %s: %v", host, addr, finding.Err)
			}
			findings = append(findings, finding)
		}
	}

	if resolve.Whoami.Host != "" && providerFilter != "" {
		keepWhoami := func(err error) bool {
			return len(resolve.Targets) == 0 || errors.Is(err, ErrProviderHijacking) || errors.Is(err, inetlookup.ErrUnavailable)
		}
		probe(resolve.Whoami.Host, providerFilter, ErrProviderHijacking, keepWhoami, len(resolve.Targets) == 0)
	}
	for _, target := range resolve.Targets {
		if pctx.Err() != nil {
			break
		}
		probe(target.Host, target.Filter, ErrResolveSpoofing, nil, true)
	}
	return finishProvider(pctx, findings)
}

func (p Plan) probePlainAddr(ctx context.Context, sf *subnetfilter.Compiler, lookup addrLookupFunc, addr, host, expected string, mismatch error, timeout time.Duration) (finding Finding, markDead bool) {
	ips, err := lookup(ctx, addr, host, timeout)
	if ctx.Err() != nil {
		return Finding{}, false
	}
	if err != nil {
		if dnsErr, ok := errors.AsType[*net.DNSError](err); ok {
			if dnsErr.IsNotFound {
				return Finding{Err: ErrNxdomainSpoofing, Endpoint: addr, Detail: host}, false
			}
			return Finding{Err: err, Endpoint: addr, Detail: dnsErr.Err}, true
		}
		return Finding{Err: err, Endpoint: addr}, true
	}
	if len(ips) == 0 {
		return Finding{}, false
	}

	matches, err := p.matchFilter(ctx, sf, ips, expected)
	if ctx.Err() != nil || (err == nil && matches) {
		return Finding{}, false
	}
	if err != nil {
		return Finding{Err: err, Endpoint: addr}, false
	}
	log.Printf("dns plain: %v for %s via %s: %v", mismatch, host, addr, ips)
	detail := ""
	switch mismatch {
	case ErrProviderHijacking:
		detail = lookupIpDetail(ctx, ips)
	case ErrResolveSpoofing:
		detail = host
		if info := lookupIpDetail(ctx, ips); info != "" {
			detail = host + " -> " + info
		}
	}
	return Finding{Err: mismatch, Endpoint: addr, Detail: detail}, false
}

func (p Plan) systemLookup(ctx context.Context, _, target string, timeout time.Duration) ([]netip.Addr, error) {
	qctx, cancel := withQueryTimeout(ctx, timeout)
	defer cancel()

	lookup := p.resolveHost
	if lookup == nil {
		lookup = inetutil.ResolveHost
	}
	raw, err := lookup(qctx, target)
	if err != nil {
		return nil, err
	}
	if v4 := ipv4Addrs(raw); len(v4) > 0 {
		return v4, nil
	}
	var nonPublic []netip.Addr
	for _, ip := range raw {
		if addr, ok := netip.AddrFromSlice(ip); ok {
			addr = addr.Unmap()
			if inetutil.IsNonPublicIp(addr) {
				nonPublic = append(nonPublic, addr)
			}
		}
	}
	return nonPublic, nil
}

func plainA(ctx context.Context, addr, target string, timeout time.Duration) ([]netip.Addr, error) {
	qctx, cancel := withQueryTimeout(ctx, timeout)
	defer cancel()

	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return inetutil.DialDnsResolver(ctx, network, addr)
		},
	}

	ips, err := resolver.LookupIP(qctx, "ip4", target)
	if err != nil {
		return nil, err
	}
	return ipv4Addrs(ips), nil
}
