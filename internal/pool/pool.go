package pool

import (
	"context"
	"fmt"
	"runtime"
	"sync"
)

// Result holds the outcome of executing a single item in a concurrent map.
type Result[R any] struct {
	Index int
	Value R
	Err   error
}

// Map executes fn over items using at most concurrency workers, preserving input
// ordering in the returned slice. If concurrency <= 0, it defaults to min(len(items), max(4, NumCPU*2)).
// Context cancellation stops scheduling new items immediately without blocking.
func Map[T any, R any](ctx context.Context, items []T, concurrency int, fn func(context.Context, T) (R, error)) []Result[R] {
	n := len(items)
	if n == 0 {
		return nil
	}

	if concurrency <= 0 {
		concurrency = runtime.NumCPU() * 2
		if concurrency < 4 {
			concurrency = 4
		}
	}
	if concurrency > n {
		concurrency = n
	}

	results := make([]Result[R], n)
	jobs := make(chan int, concurrency)

	var wg sync.WaitGroup
	wg.Add(concurrency)
	for w := 0; w < concurrency; w++ {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if err := ctx.Err(); err != nil {
					results[idx] = Result[R]{Index: idx, Err: err}
					continue
				}
				val, err := safeCall(ctx, items[idx], fn)
				results[idx] = Result[R]{Index: idx, Value: val, Err: err}
			}
		}()
	}

feedLoop:
	for i := 0; i < n; i++ {
		select {
		case <-ctx.Done():
			for j := i; j < n; j++ {
				results[j] = Result[R]{Index: j, Err: ctx.Err()}
			}
			break feedLoop
		case jobs <- i:
		}
	}
	close(jobs)
	wg.Wait()

	return results
}

func safeCall[T any, R any](ctx context.Context, item T, fn func(context.Context, T) (R, error)) (val R, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("worker panic: %v", r)
		}
	}()
	return fn(ctx, item)
}

// Do runs independent tasks concurrently up to the given concurrency limit,
// returning per-task errors in input order.
func Do(ctx context.Context, concurrency int, tasks []func(context.Context) error) []error {
	if len(tasks) == 0 {
		return nil
	}
	res := Map(ctx, tasks, concurrency, func(c context.Context, fn func(context.Context) error) (struct{}, error) {
		return struct{}{}, fn(c)
	})
	errs := make([]error, len(res))
	for i, r := range res {
		errs[i] = r.Err
	}
	return errs
}
