package dns

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/subnetfilter"
	"go4.org/netipx"
)

var (
	ErrProviderHijacking    = errors.New("dns: provider hijacking")
	ErrResolveSpoofing      = errors.New("dns: response spoofing")
	ErrNxdomainSpoofing     = errors.New("dns: nxdomain spoofing")
	ErrDohBootstrapSpoofing = errors.New("dns: doh bootstrap spoofing")
	ErrDohBootstrapEmpty    = errors.New("dns: doh bootstrap empty")
	ErrDohInsecure          = errors.New("dns: doh insecure")
	ErrDohNon2xxResp        = errors.New("dns: doh non-2xx response")
	ErrProbesIncomplete     = errors.New("dns: not all probes ran")
	ErrProviderTimeout      = errors.New("dns: provider timeout")
	ErrLeakPossible         = errors.New("dns: possible DNS leak")
	ErrLeakPossiblePartial  = errors.New("dns: possible DNS leak (partial)")
	ErrLeakIspRu            = errors.New("dns: ISP DNS (RU)")
	ErrLeakIspRuMixed       = errors.New("dns: ISP DNS (RU, mixed)")
	ErrLeakMixed            = errors.New("dns: mixed DNS (RU / non-RU)")
	ErrLeakRu               = errors.New("dns: RU DNS")
	ErrLeakNonRu            = errors.New("dns: non-RU DNS")

	dnsErrors = []error{
		// In descending order of importance
		ErrProviderHijacking,
		ErrResolveSpoofing,
		ErrNxdomainSpoofing,
		ErrDohBootstrapSpoofing,
		ErrDohInsecure,
		ErrProviderTimeout,
		inetlookup.ErrUnavailable,
		ErrDohBootstrapEmpty,
		ErrDohNon2xxResp,
	}
)

// Plan fixes the DNS work for a run. Its zero value has no work.
type Plan struct {
	cfg         config.Config
	checkSystem bool
	plain, doh  []int
	filters     *sync.Map
	resolveHost func(context.Context, string) ([]net.IP, error)
	lookupExit  func(context.Context) (*inetlookup.IpInfoStrings, error)
	dohPort     int
}

// Finding records one probe error along with the endpoint that produced it
// (empty for provider-wide failures) and optional context.
type Finding struct {
	Err      error
	Endpoint string
	Detail   string
}

// ProviderResult contains the distinct errors from all probes for one provider
// plus per-endpoint findings for detailed views and reports.
type ProviderResult struct {
	Provider string
	Errs     []error
	Findings []Finding
}

// Prepare selects the work from the current DNS configuration without starting probes.
func Prepare() Plan {
	p := Plan{
		cfg:         *config.Get(),
		filters:     &sync.Map{},
		resolveHost: inetutil.ResolveHost,
		lookupExit:  defaultLookupExit,
	}
	dnsCfg := &p.cfg.Checkers.Dns
	resolve := &dnsCfg.Resolve
	dnsCfg.Leak.Times = max(0, dnsCfg.Leak.Times)
	hasTargets := len(resolve.Targets) > 0
	p.checkSystem = resolve.CheckSystem && hasTargets
	for i, provider := range resolve.Providers {
		hasWhoami := resolve.Whoami.Host != "" && provider.Plain.Filter != ""
		if len(provider.Plain.Hosts) > 0 && (hasTargets || hasWhoami) {
			p.plain = append(p.plain, i)
		}
		if len(provider.DoH.Hosts) > 0 && hasTargets {
			p.doh = append(p.doh, i)
		}
	}
	return p
}

// NormalizeErrors unwraps, deduplicates, and prioritizes errors reconstructed from a report.
func NormalizeErrors(errs ...error) []error {
	var out []error
	for _, err := range errs {
		out = appendError(out, err)
	}
	return distinctErrors(out)
}

// OnlyHttpStatus reports whether the resolver was reachable but returned an unexpected HTTP status.
func OnlyHttpStatus(errs []error) bool {
	return len(errs) == 1 && errors.Is(errs[0], ErrDohNon2xxResp)
}

func (p Plan) CheckSystem() bool      { return p.checkSystem }
func (p Plan) PlainProviders() []string { return p.providerNames(p.plain) }
func (p Plan) DohProviders() []string   { return p.providerNames(p.doh) }
func (p Plan) LeakAttempts() int        { return p.cfg.Checkers.Dns.Leak.Times }

func (p Plan) providerNames(indices []int) []string {
	names := make([]string, 0, len(indices))
	for _, i := range indices {
		names = append(names, p.cfg.Checkers.Dns.Resolve.Providers[i].Name)
	}
	return names
}

func (p Plan) matchFilter(ctx context.Context, sf *subnetfilter.Compiler, ips []netip.Addr, filter string) (bool, error) {
	if filter == "" {
		return !hasNonPublicIp(ips), nil
	}
	if p.filters != nil {
		if cached, ok := p.filters.Load(filter); ok {
			return !hasNonPublicIp(ips) && ipsetContainsAll(cached.(*netipx.IPSet), ips), nil
		}
	}

	compiled, err := sf.Compile(filter)
	if err != nil {
		return false, err
	}
	ipset, err := compiled.Run(ctx)
	if err != nil {
		return false, err
	}
	if p.filters != nil && !compiled.UsesHost() && ctx.Err() == nil {
		p.filters.Store(filter, ipset)
	}
	return !hasNonPublicIp(ips) && ipsetContainsAll(ipset, ips), nil
}

func withQueryTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return ctx, func() {}
	}
	deadline := time.Now().Add(timeout)
	if parentDeadline, ok := ctx.Deadline(); ok && !parentDeadline.After(deadline) {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, deadline)
}

func withProviderTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeoutCause(ctx, timeout, ErrProviderTimeout)
	}
	return context.WithCancel(ctx)
}

func ipv4Addrs(ips []net.IP) []netip.Addr {
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			out = append(out, netip.AddrFrom4([4]byte(v4)))
		}
	}
	return out
}

func hasNonPublicIp(ips []netip.Addr) bool {
	return slices.ContainsFunc(ips, inetutil.IsNonPublicIp)
}

func ipsetContainsAll(ipset *netipx.IPSet, ips []netip.Addr) bool {
	for _, ip := range ips {
		if !ipset.Contains(ip) {
			return false
		}
	}
	return true
}

func normalizeDnsErr(err error) error {
	for _, known := range dnsErrors {
		if errors.Is(err, known) {
			return known
		}
	}
	return err
}

func appendError(errs []error, err error) []error {
	if err == nil {
		return errs
	}
	for cause := err; cause != nil; cause = errors.Unwrap(cause) {
		if group, ok := cause.(interface{ Unwrap() []error }); ok {
			for _, child := range group.Unwrap() {
				errs = appendError(errs, child)
			}
			return errs
		}
	}
	return append(errs, normalizeDnsErr(err))
}

func finishProvider(pctx context.Context, findings []Finding) ([]error, []Finding) {
	if errors.Is(context.Cause(pctx), ErrProviderTimeout) {
		findings = append(findings, Finding{Err: ErrProviderTimeout})
	}
	type findingGroup struct {
		base    Finding
		details []string
	}
	var errs []error
	var groups []findingGroup
	for _, f := range findings {
		if f.Err == nil {
			continue
		}
		f.Err = normalizeDnsErr(f.Err)
		if errors.Is(f.Err, inetlookup.ErrUnavailable) {
			f.Endpoint, f.Detail = "", ""
		} else if errors.Is(f.Err, inetutil.ErrLocalInterface) {
			f.Endpoint = ""
		}
		errs = appendError(errs, f.Err)
		idx := slices.IndexFunc(groups, func(g findingGroup) bool {
			return sameError(g.base.Err, f.Err) && g.base.Endpoint == f.Endpoint
		})
		if idx < 0 {
			idx = len(groups)
			groups = append(groups, findingGroup{base: Finding{Err: f.Err, Endpoint: f.Endpoint}})
		}
		if f.Detail != "" && !slices.Contains(groups[idx].details, f.Detail) {
			groups[idx].details = append(groups[idx].details, f.Detail)
		}
	}
	slices.SortStableFunc(groups, func(a, b findingGroup) int {
		return cmp.Compare(errorPriority(a.base.Err), errorPriority(b.base.Err))
	})
	merged := make([]Finding, len(groups))
	for i, g := range groups {
		g.base.Detail = strings.Join(g.details, ", ")
		merged[i] = g.base
	}
	return distinctErrors(errs), merged
}

func sameError(a, b error) bool {
	return errors.Is(a, b) || errors.Is(b, a) || a.Error() == b.Error()
}

func lookupIpDetail(ctx context.Context, ips []netip.Addr) string {
	if len(ips) == 0 || ctx.Err() != nil {
		return ""
	}
	sorted := slices.Clone(ips)
	slices.SortFunc(sorted, netip.Addr.Compare)
	infos, _ := inetlookup.Default().IpInfo(ctx, sorted...)
	return formatIpInfos(infos)
}

func formatIpInfos(infos []inetlookup.IpInfo) string {
	type group struct {
		label string
		ips   []string
	}
	var groups []group
	byLabel := make(map[string]int)
	for _, info := range infos {
		if !info.Ip.IsValid() {
			continue
		}
		s := inetlookup.IpInfoAsStrings(info)
		label := string(s.IpKind)
		if s.Asn != "" && s.Org != "" {
			label = s.Asn + "; " + s.Org
		} else if meta := cmp.Or(s.Asn, s.Org); meta != "" {
			label = meta
		}
		key := cmp.Or(label, "ip:"+s.Ip)
		idx, ok := byLabel[key]
		if !ok {
			idx = len(groups)
			byLabel[key] = idx
			groups = append(groups, group{label: label})
		}
		if !slices.Contains(groups[idx].ips, s.Ip) {
			groups[idx].ips = append(groups[idx].ips, s.Ip)
		}
	}
	if len(groups) == 0 {
		return ""
	}
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		if g.label == "" {
			parts = append(parts, g.ips...)
		} else {
			parts = append(parts, fmt.Sprintf("%s (%s)", strings.Join(g.ips, ", "), g.label))
		}
	}
	return strings.Join(parts, "; ")
}

func errorPriority(err error) int {
	timeoutIdx := slices.Index(dnsErrors, ErrProviderTimeout)
	if i := slices.Index(dnsErrors, err); i >= 0 {
		if i <= timeoutIdx { // ErrProviderHijacking..ErrProviderTimeout
			return i
		}
		return i + 1 // reserve slot for known transport failures
	}
	if inetutil.IsKnownErr(err) && !errors.Is(err, inetutil.ErrLocalInterface) {
		return timeoutIdx + 1
	}
	return len(dnsErrors) + 1
}

func distinctErrors(errs []error) []error {
	slices.SortStableFunc(errs, func(a, b error) int { return cmp.Compare(errorPriority(a), errorPriority(b)) })
	unique := errs[:0]
	for _, err := range errs {
		if !slices.ContainsFunc(unique, func(prior error) bool { return sameError(prior, err) }) {
			unique = append(unique, err)
		}
	}
	clear(errs[len(unique):])
	return unique
}
