package webhost

import (
	"context"
	"errors"
	"log"
	"sync/atomic"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/gochan"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetlookup"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

type Item struct {
	Group  string
	Result SingleResult
}

// Discovery describes planned/discovered hosts for one webhost run.
type Discovery struct {
	Found   int
	Planned int
}

type RunOut struct {
	Out        <-chan Item
	Discovered <-chan Discovery // latest discovery progress, closed when discovery ends
	Summary    <-chan Summary
}

type Summary struct {
	FarmTimeout bool
	Err         error
}

func Run(ctx context.Context, targets []config.WebhostTarget) RunOut {
	summaryCh := make(chan Summary, 1)
	discoveredCh := make(chan Discovery, 1)
	appCfg := config.Get()
	cfg := appCfg.Checkers.Webhost

	log.Println("webhost checker => initialization...")

	finishEarly := func(err error) RunOut {
		publishSummary(summaryCh, false, errors.Join(ctx.Err(), err))
		close(discoveredCh)
		return RunOut{Out: gochan.Closed[Item](), Discovered: discoveredCh, Summary: summaryCh}
	}
	if len(targets) == 0 || ctx.Err() != nil {
		return finishEarly(nil)
	}
	if err := inetutil.ValidateLocalInterface(); err != nil {
		return finishEarly(err)
	}

	checks := make(chan checkInput)
	runner, stopFarm := newHostRunner(ctx, appCfg, discoveredCh, checks)
	sfItems, err := filterItems(runner.compiler(), targets)
	if err != nil {
		stopFarm()
		log.Println("subnetfilter =>", err)
		return finishEarly(err)
	}

	var lookupErr atomic.Pointer[error]
	producerDone := make(chan struct{})
	log.Println("subnetfilter => initialized")
	log.Println("webhost checker => initialized")
	go func() {
		defer close(producerDone)
		defer stopFarm()
		runner.run(sfItems)
	}()

	hostOptions := hostCheckOptions{
		connection: inetutil.TlsConnOpt{
			TcpConnTimeout:      cfg.TcpConnTimeout,
			TcpWriteBuf:         cfg.TcpWriteBuf,
			TcpReadBuf:          cfg.TcpReadBuf,
			TlsHandshakeTimeout: cfg.TlsHandshakeTimeout,
		},
		readTimeout:         cfg.TcpReadTimeout,
		writeTimeout:        cfg.TcpWriteTimeout,
		headers:             cfg.HttpStaticHeaders,
		tcp1620Bytes:        cfg.Tcp1620nBytes,
		siberianFingerprint: cfg.SiberianFingerprint,
	}
	out := gochan.Start(ctx, gochan.Opt[checkInput, Item]{
		Workers: max(1, cfg.Workers),
		Input:   checks,
		Executor: func(in checkInput) Item {
			if in.resolveErr != nil {
				return unresolvedItem(in)
			}
			res := checkHost(ctx, in, hostOptions)
			infos, err := inetlookup.Default().IpInfo(ctx, in.ip)
			if err != nil {
				lookupErr.CompareAndSwap(nil, &err)
			}
			res.IpInfo = infos[0]
			return Item{Group: in.group, Result: res}
		},
		Post: func() {
			<-producerDone
			var metaErr error
			if p := lookupErr.Load(); p != nil {
				metaErr = *p
			}
			publishSummary(summaryCh, runner.farmTimedOut, errors.Join(ctx.Err(), runner.err, metaErr))
		},
	})

	return RunOut{Out: out, Discovered: discoveredCh, Summary: summaryCh}
}

func unresolvedItem(in checkInput) Item {
	var ipInfo inetlookup.IpInfo
	if in.ip.IsValid() {
		ipInfo = inetlookup.IpInfo{Ip: in.ip, IpKind: inetutil.ClassifyIp(in.ip)}
	}
	return Item{
		Group: in.group,
		Result: SingleResult{
			IpInfo: ipInfo,
			Port:   in.port, Sni: in.sni, Alive: in.resolveErr,
			Tcp1620: ErrSkip, Siberian: ErrSkip, ResolveDetails: in.resolveDetails,
		},
	}
}

func publishSummary(ch chan<- Summary, farmTimedOut bool, err error) {
	if farmTimedOut {
		log.Println("webhost checker => farming timeout exceeded; stopping...")
	}
	ch <- Summary{FarmTimeout: farmTimedOut, Err: err}
	close(ch)
}
