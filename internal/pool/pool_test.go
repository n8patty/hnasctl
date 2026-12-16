package pool

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMapPreservesOrderAndRespectsConcurrency(t *testing.T) {
	items := make([]int, 50)
	for i := range items {
		items[i] = i
	}

	var active int32
	var maxSeen int32
	const limit = 6

	res := Map(context.Background(), items, limit, func(ctx context.Context, v int) (int, error) {
		cur := atomic.AddInt32(&active, 1)
		for {
			prev := atomic.LoadInt32(&maxSeen)
			if cur <= prev || atomic.CompareAndSwapInt32(&maxSeen, prev, cur) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		atomic.AddInt32(&active, -1)
		return v * 2, nil
	})

	if len(res) != len(items) {
		t.Fatalf("expected %d results, got %d", len(items), len(res))
	}
	if maxSeen > limit {
		t.Fatalf("concurrency exceeded limit %d: maxSeen=%d", limit, maxSeen)
	}
	for i, r := range res {
		if r.Err != nil {
			t.Fatalf("unexpected error at %d: %v", i, r.Err)
		}
		if r.Value != i*2 {
			t.Fatalf("index %d: got %d, want %d", i, r.Value, i*2)
		}
	}
}

func TestMapContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res := Map(ctx, []int{1, 2, 3, 4}, 2, func(c context.Context, v int) (int, error) {
		return v, nil
	})
	for i, r := range res {
		if !errors.Is(r.Err, context.Canceled) {
			t.Fatalf("index %d: expected context.Canceled, got %v", i, r.Err)
		}
	}
}

func TestMapCancelWhileSaturatedDoesNotBlock(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	items := make([]int, 100)
	started := make(chan struct{})
	var once sync.Once

	done := make(chan []Result[int], 1)
	go func() {
		done <- Map(ctx, items, 2, func(c context.Context, v int) (int, error) {
			once.Do(func() { close(started) })
			<-c.Done()
			return 0, c.Err()
		})
	}()

	<-started
	cancel()

	select {
	case res := <-done:
		if len(res) != len(items) {
			t.Fatalf("expected %d results, got %d", len(items), len(res))
		}
		for i, r := range res {
			if !errors.Is(r.Err, context.Canceled) {
				t.Fatalf("index %d: expected context.Canceled, got %v", i, r.Err)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Map deadlocked or blocked too long on context cancellation")
	}
}

func BenchmarkMap(b *testing.B) {
	items := make([]int, 200)
	for i := range items {
		items[i] = i
	}
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Map(ctx, items, 16, func(_ context.Context, v int) (int, error) {
			return v * 3, nil
		})
	}
}
