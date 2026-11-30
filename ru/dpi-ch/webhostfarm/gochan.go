package webhostfarm

import (
	"context"
	"net/netip"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/gochan"
)

type Job[T any] struct {
	Bag T
	In  Target
}

type Discovery[T any] struct {
	Bag T
	Ip  netip.Addr
}

type PoolOpt struct {
	Workers          int
	ConnTimeout      time.Duration
	HandshakeTimeout time.Duration
}

// Gochan streams discoveries from a batch of jobs. Keep jobs unchanged until
// the output closes and cancel ctx if stopping consumption early.
func Gochan[T any](ctx context.Context, opt PoolOpt, jobs []Job[T]) <-chan Discovery[T] {
	return gochan.Each(ctx, opt.Workers, len(jobs), func(index int, send func(Discovery[T]) bool) {
		job := jobs[index]
		for ip := range farm(ctx, job.In, opt.ConnTimeout, opt.HandshakeTimeout) {
			if !send(Discovery[T]{Bag: job.Bag, Ip: ip}) {
				return
			}
		}
	})
}
