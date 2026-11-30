package dns

import (
	"context"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/gochan"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

func (p Plan) SystemGochan(ctx context.Context) <-chan ProviderResult {
	if !p.checkSystem {
		return gochan.Closed[ProviderResult]()
	}
	return gochan.Map(ctx, 1, []int{0}, func(int) ProviderResult {
		errs, findings := p.checkSystemResult(ctx)
		return ProviderResult{
			Provider: "System",
			Errs:     errs,
			Findings: findings,
		}
	})
}

func (p Plan) PlainGochan(ctx context.Context) <-chan ProviderResult {
	return p.runProviders(ctx, p.plain, p.cfg.Checkers.Dns.Resolve.PlainOpt.Workers, p.checkPlainResult)
}

func (p Plan) DohGochan(ctx context.Context) <-chan ProviderResult {
	return p.runProviders(ctx, p.doh, p.cfg.Checkers.Dns.Resolve.DohOpt.Workers, p.checkDohResult)
}

func (p Plan) LeakGochan(ctx context.Context) <-chan LeakResult {
	return gochan.Times(ctx, p.cfg.Checkers.Dns.Leak.Workers, p.LeakAttempts(), func() LeakResult {
		return checkLeak(ctx, p.leakResolvers)
	})
}

func (p Plan) LeakExitGochan(ctx context.Context) <-chan *inetlookup.IpInfoStrings {
	if p.LeakAttempts() == 0 {
		return gochan.Closed[*inetlookup.IpInfoStrings]()
	}
	return gochan.Map(ctx, 1, []int{0}, func(int) *inetlookup.IpInfoStrings {
		return p.lookupLeakExit(ctx)
	})
}

func (p Plan) runProviders(ctx context.Context, indices []int, workers int, check func(context.Context, int) ([]error, []Finding)) <-chan ProviderResult {
	if err := inetutil.ValidateLocalInterface(); err != nil {
		workers = 1
		errs := NormalizeErrors(err)
		check = func(context.Context, int) ([]error, []Finding) {
			return errs, []Finding{{Err: errs[0]}}
		}
	}
	return gochan.Map(ctx, workers, indices, func(i int) ProviderResult {
		errs, findings := check(ctx, i)
		return ProviderResult{
			Provider: p.cfg.Checkers.Dns.Resolve.Providers[i].Name,
			Errs:     errs,
			Findings: findings,
		}
	})
}
