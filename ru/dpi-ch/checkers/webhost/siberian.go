package webhost

import (
	"context"
	"errors"
	"log"
	"sync"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

// checkSiberian probes for "siberian" TLS restrictions with 4 parallel handshakes
// using the configured SNI (or a random non-empty SNI if none is set).
//
// Current censor behavior can diverge from the original write-up
// (https://gist.github.com/hyperion-cs/8806631ae7c234abcd124e8b6430abde):
// switching SNI after a freeze may not clear it, and an empty SNI can also
// trigger or remain under a freeze on some nodes. Because Alive has already
// verified reachability, we skip a post-freeze comparison handshake and report
// an incomplete series ending in a handshake timeout (or partial handshake
// failure) as detected.
func checkSiberian(ctx context.Context, tlsConnOpt inetutil.TlsConnOpt, fingerprintName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	const attempts = 4
	tlsConnOpt.Fingerprint = fingerprintName

	sni := tlsConnOpt.Sni
	if sni == "" {
		sni = randomHostname()
	}

	passed, err := siberianCheckSeq(ctx, tlsConnOpt, sni, attempts)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}

	log.Printf("webhost; webhostSiberianCheck ip: %s port: %d sni: %s passed: %d/%d err: %v",
		tlsConnOpt.Ip, tlsConnOpt.Port, sni, passed, attempts, err)

	if passed < attempts && (errors.Is(err, inetutil.ErrTlsHandshakeTimeout) || (passed > 0 && errors.Is(err, inetutil.ErrTlsHandshakeFail))) {
		return err
	}
	return nil
}

func siberianCheckSeq(ctx context.Context, tlsConnOpt inetutil.TlsConnOpt, sni string, count int) (int, error) {
	tlsConnOpt.Sni = sni
	errs := make([]error, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			tlsConn, err := inetutil.GetHandshakedUTlsConn(ctx, tlsConnOpt)
			if err != nil {
				errs[i] = err
				return
			}
			tlsConn.Close()
		})
	}
	wg.Wait()

	passed := 0
	var worst error
	for _, err := range errs {
		if err == nil {
			passed++
		} else if siberianErrRank(err) > siberianErrRank(worst) {
			worst = err
		}
	}
	return passed, worst
}

func siberianErrRank(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, inetutil.ErrTlsHandshakeTimeout):
		return 3
	case errors.Is(err, inetutil.ErrTlsHandshakeFail):
		return 2
	default:
		return 1
	}
}
