package gochan

import (
	"context"
	"sync"
	"sync/atomic"
)

type Opt[In any, Out any] struct {
	Workers  int
	Input    <-chan In
	Executor func(In) Out
	Post     func()
}

func Start[In any, Out any](ctx context.Context, opt Opt[In, Out]) <-chan Out {
	return runPool(ctx, opt.Workers, opt.Post, func(send func(Out) bool) {
		for {
			select {
			case <-ctx.Done():
				return
			case in, ok := <-opt.Input:
				if !ok || ctx.Err() != nil || !send(opt.Executor(in)) {
					return
				}
			}
		}
	})
}

// Each runs fn for indices 0..count-1 across up to workers goroutines.
func Each[Out any](ctx context.Context, workers, count int, fn func(i int, send func(Out) bool)) <-chan Out {
	workers = min(workers, count)
	if workers <= 0 || ctx.Err() != nil {
		return Closed[Out]()
	}
	var next atomic.Int64
	return runPool(ctx, workers, nil, func(send func(Out) bool) {
		for ctx.Err() == nil {
			index := int(next.Add(1) - 1)
			if index >= count {
				return
			}
			fn(index, send)
		}
	})
}

// Map processes a fixed slice with bounded workers and no separate producer goroutine.
func Map[In any, Out any](ctx context.Context, workers int, items []In, exec func(In) Out) <-chan Out {
	return Each(ctx, workers, len(items), func(i int, send func(Out) bool) {
		send(exec(items[i]))
	})
}

// Times runs exec count times with bounded workers and no separate producer goroutine.
func Times[Out any](ctx context.Context, workers, count int, exec func() Out) <-chan Out {
	return Each(ctx, workers, count, func(_ int, send func(Out) bool) {
		send(exec())
	})
}

func Closed[T any]() <-chan T {
	ch := make(chan T)
	close(ch)
	return ch
}

func runPool[Out any](ctx context.Context, workers int, post func(), worker func(send func(Out) bool)) <-chan Out {
	if workers <= 0 {
		if post != nil {
			post()
		}
		return Closed[Out]()
	}
	out := make(chan Out)
	send := func(v Out) bool {
		select {
		case <-ctx.Done():
			return false
		case out <- v:
			return true
		}
	}
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() { worker(send) })
	}
	go func() {
		defer close(out)
		if post != nil {
			defer post()
		}
		wg.Wait()
	}()
	return out
}
