package pool

import (
	"context"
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
// Context cancellation stops scheduling new items immediately.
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
				val, err := fn(ctx, items[idx])
				results[idx] = Result[R]{Index: idx, Value: val, Err: err}
			}
		}()
	}

	for i := 0; i < n; i++ {
		if ctx.Err() != nil {
			for j := i; j < n; j++ {
				results[j] = Result[R]{Index: j, Err: ctx.Err()}
			}
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	return results
}

// Do runs independent tasks concurrently up to the given concurrency limit,
// returning the first non-nil error if failFast is true, or collecting all errors.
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
