package handler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestBaseGoAndWaitBackground(t *testing.T) {
	b := &Base{}
	var ran atomic.Bool
	b.Go(func(ctx context.Context) { time.Sleep(20 * time.Millisecond); ran.Store(true) })
	if err := b.WaitBackground(context.Background()); err != nil || !ran.Load() {
		t.Fatalf("wait: err=%v ran=%v", err, ran.Load())
	}

	// A task that blocks until cancelled: the wait gives up at the deadline
	// and cancels the task context.
	cancelled := make(chan struct{})
	b.Go(func(ctx context.Context) { <-ctx.Done(); close(cancelled) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := b.WaitBackground(ctx); err == nil {
		t.Fatal("expected deadline error")
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("task context not cancelled")
	}
}
