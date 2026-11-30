package whoami

import (
	"context"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
)

type Result struct {
	inetlookup.IpInfoStrings
	Ttlb time.Duration
}

func Check(ctx context.Context) (Result, error) {
	networkCtx := ctx
	var cancel context.CancelFunc = func() {}
	if timeout := config.Get().Checkers.Whoami.Timeout; timeout > 0 {
		networkCtx, cancel = context.WithTimeout(ctx, timeout)
	}
	defer cancel()

	ip, ttlb, err := inetlookup.ExternalIp(networkCtx)
	if err != nil {
		return Result{}, err
	}

	cancel()
	items, err := inetlookup.Default().IpInfo(ctx, ip)
	return Result{IpInfoStrings: inetlookup.IpInfoAsStrings(items[0]), Ttlb: ttlb}, err
}
