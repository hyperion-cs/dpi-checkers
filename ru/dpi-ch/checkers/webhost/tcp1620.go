package webhost

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	randv2 "math/rand/v2"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

type Throughput struct {
	TxBytes   int64
	RxBytes   int64
	TxElapsed time.Duration
	RxElapsed time.Duration
}

type (
	atomicCounter struct{ atomic.Int64 }
	countingConn  struct {
		net.Conn
		payloadBytes int64
		bodyRead     *atomicCounter
		txBytes      atomic.Int64
		rxBytes      atomic.Int64

		mu          sync.Mutex
		start       time.Time
		writeDoneAt time.Time
		readTimeout time.Duration
		cancel      context.CancelCauseFunc
		timer       *time.Timer
		stopped     bool
	}
)

// Kbps returns both rates when both directions were measured.
func (t Throughput) Kbps() (*float64, *float64) {
	const bytesToKilobits = 8.0 / 1_000
	if t.TxElapsed <= 0 || t.RxElapsed <= 0 {
		return nil, nil
	}
	txKbps := float64(t.TxBytes) / t.TxElapsed.Seconds() * bytesToKilobits
	rxKbps := float64(t.RxBytes) / t.RxElapsed.Seconds() * bytesToKilobits
	return &txKbps, &rxKbps
}

func checkTcp1620(ctx context.Context, tlsConnOpt inetutil.TlsConnOpt, host string, settings hostCheckOptions, bytesToSend int) (Throughput, error) {
	tlsConn, err := inetutil.GetHandshakedUTlsConn(ctx, tlsConnOpt)
	if err != nil {
		return Throughput{}, err
	}
	defer tlsConn.Close()

	var bodyRead atomicCounter
	// Random bytes are streamed so that large bodies do not have to fit in memory.
	body := io.Reader(http.NoBody)
	if bytesToSend > 0 {
		var seed [32]byte
		rand.Read(seed[:])
		body = io.TeeReader(io.LimitReader(randv2.NewChaCha8(seed), int64(bytesToSend)), &bodyRead)
	}

	// keep-alive increases the chance that we will be able to push enough data into the connection
	host = requestURLHost(host, tlsConnOpt.Ip)
	req, err := http.NewRequest(http.MethodPost, "https://"+host, body)
	if err != nil {
		return Throughput{}, err
	}
	req.ContentLength = int64(bytesToSend)
	req.Close = false
	inetutil.SetHeaders(req.Header, settings.headers)

	reqCtx, cancelReq := context.WithCancelCause(ctx)
	defer cancelReq(nil)

	conn := &countingConn{
		Conn:         tlsConn,
		payloadBytes: int64(bytesToSend),
		bodyRead:     &bodyRead,
		start:        time.Now(),
		readTimeout:  settings.readTimeout,
		cancel:       cancelReq,
	}
	if settings.writeTimeout > 0 {
		conn.timer = time.AfterFunc(settings.writeTimeout, func() { cancelReq(inetutil.ErrTcpWriteTimeout) })
	}
	defer conn.stopTimer()

	resp, err := inetutil.TlsDoHttpRequestOn(reqCtx, tlsConn, conn, req)
	if err != nil && !errors.Is(err, inetutil.ErrHttpMalformedResponse) {
		return Throughput{}, err
	}
	if bodyRead.Load() < int64(bytesToSend) {
		if resp != nil {
			resp.Body.Close()
		}
		return Throughput{}, inetutil.ErrTlsWriteBrokenPipe
	}
	if err == nil {
		if err := inetutil.TlsDiscardHttpBody(reqCtx, resp.Body); err != nil {
			return Throughput{}, err
		}
	}

	txElapsed, rxElapsed := conn.elapsed()
	return Throughput{
		TxBytes:   conn.txBytes.Load(),
		TxElapsed: txElapsed,
		RxBytes:   conn.rxBytes.Load(),
		RxElapsed: rxElapsed,
	}, nil
}

func (c *countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.rxBytes.Add(int64(n))
	}
	return n, err
}

func (c *countingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		tx := c.txBytes.Add(int64(n))
		if c.payloadBytes == 0 || (c.bodyRead.Load() >= c.payloadBytes && tx > c.payloadBytes) {
			c.mu.Lock()
			c.markWriteDoneLocked()
			c.mu.Unlock()
		}
	}
	return n, err
}

func (c *countingConn) clearTimerLocked() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
}

func (c *countingConn) markWriteDoneLocked() {
	if !c.writeDoneAt.IsZero() {
		return
	}
	c.writeDoneAt = time.Now()
	c.clearTimerLocked()
	if !c.stopped && c.readTimeout > 0 {
		c.timer = time.AfterFunc(c.readTimeout, func() { c.cancel(inetutil.ErrTcpReadTimeout) })
	}
}

func (c *countingConn) stopTimer() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	c.clearTimerLocked()
}

func (c *countingConn) elapsed() (txElapsed, rxElapsed time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.markWriteDoneLocked()
	return c.writeDoneAt.Sub(c.start), time.Since(c.writeDoneAt)
}

func (a *atomicCounter) Write(p []byte) (int, error) {
	a.Add(int64(len(p)))
	return len(p), nil
}
