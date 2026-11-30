package subnetfilter

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"net/netip"
	"reflect"
	"strings"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/vm"
	"go4.org/netipx"
)

const (
	contextName  = "ctx"
	hostFunction = "host"
)

var errInvalidResult = errors.New("subnetfilter: expected a set of IP addresses")

type Compiler struct {
	env         map[string]any
	resolveHost func(context.Context, string) ([]net.IP, error)
}

type Filter struct {
	program *vm.Program
	env     map[string]any
}

func New(resolve func(context.Context, string) ([]net.IP, error)) *Compiler {
	s := &Compiler{resolveHost: resolve}
	s.env = map[string]any{
		contextName:  context.Background(),
		hostFunction: s.host,
		"subnet":     s.subnet,
		"as":         s.as,
		"org":        s.org,
		"country":    s.country,
		"and":        func(a, b *netipx.IPSet) *netipx.IPSet { return combineSets(a, b, true) },
		"or":         func(a, b *netipx.IPSet) *netipx.IPSet { return combineSets(a, b, false) },
	}
	return s
}

func (s *Compiler) Compile(source string) (Filter, error) {
	program, err := expr.Compile(
		source,
		expr.Env(s.env),
		expr.WithContext(contextName),
		expr.Operator("&&", "and"),
		expr.Operator("||", "or"),
	)
	if err != nil {
		return Filter{}, err
	}
	if program.Node().Type() != reflect.TypeFor[*netipx.IPSet]() {
		return Filter{}, errInvalidResult
	}
	return Filter{program: program, env: s.env}, nil
}

// Run evaluates the filter with a context local to this invocation.
func (f Filter) Run(ctx context.Context) (*netipx.IPSet, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.program == nil {
		return nil, errors.New("subnetfilter: filter has not been compiled")
	}
	env := maps.Clone(f.env)
	env[contextName] = ctx
	result, err := expr.Run(f.program, env)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	set, ok := result.(*netipx.IPSet)
	if !ok || set == nil {
		return nil, errInvalidResult
	}
	return set, nil
}

// Hostname returns the literal in a single host() call with one argument.
func (f Filter) Hostname() (string, bool) {
	if f.program == nil {
		return "", false
	}
	node := f.program.Node()
	if !isHostCall(node) {
		return "", false
	}
	call := node.(*ast.CallNode)
	if len(call.Arguments) != 2 {
		return "", false
	}
	if ident, ok := call.Arguments[0].(*ast.IdentifierNode); !ok || ident.Value != contextName {
		return "", false
	}
	if literal, ok := call.Arguments[1].(*ast.StringNode); ok {
		return literal.Value, true
	}
	return "", false
}

func (f Filter) UsesHost() bool {
	if f.program == nil {
		return false
	}
	return ast.Find(f.program.Node(), isHostCall) != nil
}

func (s *Compiler) host(ctx context.Context, hosts ...string) (*netipx.IPSet, error) {
	if s.resolveHost == nil {
		return nil, errors.New("subnetfilter: host resolver unavailable")
	}
	var b netipx.IPSetBuilder

	for _, h := range hosts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ips, err := s.resolveHost(ctx, h)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if dnsErr, ok := errors.AsType[*net.DNSError](err); ok && dnsErr.IsNotFound {
				continue
			}
			return nil, err
		}
		for _, ip := range ips {
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				return nil, fmt.Errorf("host %q: invalid IP address", h)
			}
			b.Add(addr.Unmap())
		}
	}

	return b.IPSet()
}

// An address selects its most specific known prefix. A CIDR goes in directly.
func (s *Compiler) subnet(ctx context.Context, args ...string) (*netipx.IPSet, error) {
	var ips []netip.Addr
	var b netipx.IPSetBuilder
	for _, arg := range args {
		if prefix, err := netip.ParsePrefix(arg); err == nil {
			b.AddPrefix(prefix)
			continue
		}
		ip, err := netip.ParseAddr(arg)
		if err != nil {
			return nil, err
		}
		ips = append(ips, ip)
	}
	if len(ips) != 0 {
		infos, err := inetlookup.Default().IpInfo(ctx, ips...)
		if err != nil {
			return nil, err
		}
		for _, info := range infos {
			if info.Subnet.IsValid() {
				b.AddPrefix(info.Subnet)
			}
		}
	}
	return b.IPSet()
}

func (s *Compiler) as(ctx context.Context, args ...any) (*netipx.IPSet, error) {
	asns, ips, _, err := splitArgs("as", args, false)
	if err != nil {
		return nil, err
	}
	return inetlookup.Default().AsnCidrs(ctx, asns, ips)
}

func (s *Compiler) org(ctx context.Context, args ...any) (*netipx.IPSet, error) {
	asns, ips, terms, err := splitArgs("org", args, true)
	if err != nil {
		return nil, err
	}
	return inetlookup.Default().OrgCidrs(ctx, terms, asns, ips)
}

func (s *Compiler) country(ctx context.Context, isoCodes ...string) (*netipx.IPSet, error) {
	return inetlookup.Default().CountryCidrs(ctx, isoCodes)
}

func isHostCall(node ast.Node) bool {
	call, ok := node.(*ast.CallNode)
	if !ok {
		return false
	}
	ident, ok := call.Callee.(*ast.IdentifierNode)
	return ok && ident.Value == hostFunction
}

func splitArgs(fn string, args []any, allowTerms bool) (asns []uint32, ips []netip.Addr, terms []string, err error) {
	for _, arg := range args {
		switch v := arg.(type) {
		case int:
			if v < 0 || uint64(v) > math.MaxUint32 {
				return nil, nil, nil, fmt.Errorf("invalid ASN %d", v)
			}
			asns = append(asns, uint32(v))
		case string:
			if ip, parseErr := netip.ParseAddr(v); parseErr == nil {
				ips = append(ips, ip)
				continue
			}
			if !allowTerms {
				return nil, nil, nil, fmt.Errorf("%s: invalid IP %q", fn, v)
			}
			term := strings.TrimSpace(v)
			if term == "" {
				return nil, nil, nil, errors.New("org: expected a nonempty organization name")
			}
			terms = append(terms, term)
		default:
			expected := "ASN"
			if allowTerms {
				expected = "organization, ASN"
			}
			return nil, nil, nil, fmt.Errorf("%s: expected %s or IP, got %T", fn, expected, arg)
		}
	}
	return asns, ips, terms, nil
}

func combineSets(a, b *netipx.IPSet, intersect bool) *netipx.IPSet {
	var ab netipx.IPSetBuilder
	ab.AddSet(a)
	if intersect {
		ab.Intersect(b)
	} else {
		ab.AddSet(b)
	}
	s, _ := ab.IPSet()
	return s
}
