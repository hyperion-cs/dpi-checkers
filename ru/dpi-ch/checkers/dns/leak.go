package dns

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"slices"
	"strings"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/checkers/whoami"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

type LeakResult struct {
	Items []inetlookup.IpInfoStrings
	Err   error
}

// IsPersistentLeakError reports whether err still affects DNS leak results
// even when at least one attempt discovered resolvers.
func IsPersistentLeakError(err error) bool {
	return err != nil && (errors.Is(err, inetlookup.ErrUnavailable) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, ErrProbesIncomplete) ||
		errors.Is(err, inetutil.ErrLocalInterface))
}

type LeakAssessment struct {
	Err        error
	Exit       *inetlookup.IpInfoStrings
	SameExitAs bool
}

// AssessLeak classifies discovered leak resolvers against the current exit network.
// Resolvers without country metadata (e.g., IPv6-only or missing GeoLite data) are ignored,
// returning nil when no resolver has a known location.
func AssessLeak(items []inetlookup.IpInfoStrings, exit *inetlookup.IpInfoStrings) *LeakAssessment {
	var hasRU, hasForeign, hasExitAs bool
	allExitAs := exit != nil && exit.Asn != "" && len(items) > 0
	for _, it := range items {
		if exit == nil || exit.Asn == "" || it.Asn != exit.Asn {
			allExitAs = false
		} else {
			hasExitAs = true
		}
		if it.Location == "" {
			continue
		}
		if strings.EqualFold(it.Location, "RU") {
			hasRU = true
		} else {
			hasForeign = true
		}
	}
	if !hasRU && !hasForeign {
		return nil
	}

	exitIsForeign := exit != nil && exit.Location != "" && !strings.EqualFold(exit.Location, "RU")
	exitIsRU := exit != nil && strings.EqualFold(exit.Location, "RU")

	var err error
	var sameExitAs bool
	switch {
	case hasRU && exitIsForeign:
		if hasForeign {
			err = ErrLeakPossiblePartial
		} else {
			err = ErrLeakPossible
		}
	case hasRU && exitIsRU && hasExitAs:
		if hasForeign {
			err = ErrLeakIspRuMixed
		} else {
			err = ErrLeakIspRu
		}
	case hasRU && hasForeign:
		err = ErrLeakMixed
	case hasRU:
		err = ErrLeakRu
	default:
		err = ErrLeakNonRu
		sameExitAs = exitIsForeign && allExitAs
	}
	return &LeakAssessment{
		Err:        err,
		Exit:       exit,
		SameExitAs: sameExitAs,
	}
}

func defaultLookupExit(ctx context.Context) (*inetlookup.IpInfoStrings, error) {
	res, err := whoami.Check(ctx)
	if err != nil {
		return nil, err
	}
	info := res.IpInfoStrings
	if info.Location == "" && info.Asn == "" {
		return nil, nil
	}
	return &info, nil
}

func (p Plan) lookupLeakExit(ctx context.Context) *inetlookup.IpInfoStrings {
	if p.lookupExit == nil {
		return nil
	}
	info, err := p.lookupExit(ctx)
	if err != nil {
		log.Println("dns leak exit:", err)
		return nil
	}
	return info
}

// MergeLeakItems adds observations to a resolver list already ordered by IP.
func MergeLeakItems(items, observations []inetlookup.IpInfoStrings) []inetlookup.IpInfoStrings {
	for _, observation := range observations {
		index, exists := slices.BinarySearchFunc(items, observation, compareLeakIp)
		if !exists {
			items = slices.Insert(items, index, observation)
			continue
		}
		item := &items[index]
		item.Subnet = cmp.Or(item.Subnet, observation.Subnet)
		item.Asn = cmp.Or(item.Asn, observation.Asn)
		item.Org = cmp.Or(item.Org, observation.Org)
		item.Location = cmp.Or(item.Location, observation.Location)
		item.IpKind = cmp.Or(item.IpKind, observation.IpKind)
	}
	return items
}

// DNS servers that are actually used. The answer may not be comprehensive.
func (p Plan) leakResolvers(ctx context.Context) ([]netip.Addr, error) {
	probe := p.cfg.Checkers.Dns.Leak
	if probe.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, probe.Timeout)
		defer cancel()
	}
	url := "https://" + inetutil.RandomLabel(probe.LabelAlpha, probe.LabelLen) + "." + probe.ParentDomain
	return readLeakResponse(ctx, url)
}

func readLeakResponse(ctx context.Context, url string) ([]netip.Addr, error) {
	var respRaw map[string][]string
	if err := inetutil.GetAndUnmarshal(ctx, url, &respRaw, inetutil.HttpOpt{BrowserHeaders: true, Close: true}); err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(respRaw))
	for k := range respRaw {
		ip, err := netip.ParseAddr(k)
		if err != nil {
			return nil, fmt.Errorf("dns: invalid resolver address in leak response: %w", err)
		}
		out = append(out, ip)
	}
	return out, nil
}

func checkLeak(ctx context.Context, resolve func(context.Context) ([]netip.Addr, error)) LeakResult {
	addrs, err := resolve(ctx)
	if err != nil {
		log.Println("dns leak:", err)
		return LeakResult{Err: err}
	}
	infos, err := inetlookup.Default().IpInfo(ctx, addrs...)
	items := make([]inetlookup.IpInfoStrings, 0, len(infos))
	for _, info := range infos {
		items = append(items, inetlookup.IpInfoAsStrings(info))
	}
	return LeakResult{Items: items, Err: err}
}

func compareLeakIp(a, b inetlookup.IpInfoStrings) int {
	aIp, aErr := netip.ParseAddr(a.Ip)
	bIp, bErr := netip.ParseAddr(b.Ip)
	switch {
	case aErr == nil && bErr == nil:
		// Keep input spellings distinct when importing older reports.
		return cmp.Or(aIp.Compare(bIp), strings.Compare(a.Ip, b.Ip))
	case aErr == nil:
		return -1
	case bErr == nil:
		return 1
	default:
		return strings.Compare(a.Ip, b.Ip)
	}
}
