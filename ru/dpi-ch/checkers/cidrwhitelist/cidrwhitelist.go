// Checks if a censor restricts tcp/udp/etc connections by ip subnets (aka cidr censorship)

package cidrwhitelist

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

var (
	ErrDetected     = errors.New("cidrwhitelist: detected")
	ErrNoInetAccess = errors.New("cidrwhitelist: no internet access")
)

func Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := inetutil.ValidateLocalInterface(); err != nil {
		return err
	}
	cfg := config.Get().Checkers.CidrWhitelist

	var wg sync.WaitGroup
	var wlReached, regReached atomic.Bool
	var interfaceErr atomic.Pointer[error]
	reachable := func(ctx context.Context, url string) bool {
		_, err := inetutil.HeadFirstResponse(ctx, url, inetutil.HttpOpt{BrowserHeaders: true})
		if errors.Is(err, inetutil.ErrLocalInterface) {
			interfaceErr.CompareAndSwap(nil, &err)
		}
		return err == nil
	}

	var regCtx context.Context
	var regCancel context.CancelFunc
	if cfg.Timeout > 0 {
		regCtx, regCancel = context.WithTimeout(ctx, cfg.Timeout)
	} else {
		regCtx, regCancel = context.WithCancel(ctx)
	}
	wlCtx, wlCancel := context.WithCancel(regCtx)

	defer wlCancel()
	defer regCancel()

	for _, url := range cfg.Regular {
		wg.Go(func() {
			if reachable(regCtx, url) {
				regCancel()
				regReached.Store(true)
			}
		})
	}

	for _, url := range cfg.Whitelisted {
		wg.Go(func() {
			if reachable(wlCtx, url) {
				wlCancel()
				wlReached.Store(true)
			}
		})
	}

	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}

	if regReached.Load() {
		return nil
	}
	if errPtr := interfaceErr.Load(); errPtr != nil {
		return *errPtr
	}
	if wlReached.Load() {
		return ErrDetected
	}
	return ErrNoInetAccess
}

// Completed reports whether Check reached a verdict, including no internet access.
func Completed(err error) bool {
	return err == nil || errors.Is(err, ErrDetected) || errors.Is(err, ErrNoInetAccess)
}
