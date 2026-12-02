package desktop

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestIdleMemoryTrimDebouncesAndCancelsOnActivity(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var trimmed atomic.Int32
	done := make(chan struct{}, 2)

	s := &application{
		ctx:           ctx,
		cancel:        cancel,
		idleTrimDelay: 30 * time.Millisecond,
		idleTrimDispatch: func(fn func()) {
			mu.Lock()
			defer mu.Unlock()
			fn()
		},
		idleTrimFunc: func() {
			trimmed.Add(1)
			done <- struct{}{}
		},
	}

	// Going idle schedules a trim; becoming busy before delay cancels it.
	mu.Lock()
	s.scheduleIdleTrim()
	mu.Unlock()
	time.Sleep(10 * time.Millisecond)

	mu.Lock()
	s.captureBusy = true
	s.cancelIdleTrim()
	mu.Unlock()
	time.Sleep(45 * time.Millisecond)
	if trimmed.Load() != 0 {
		t.Fatalf("expected trim to be cancelled while busy, got %d calls", trimmed.Load())
	}

	// Returning to idle triggers a single trim pass after the debounce delay.
	mu.Lock()
	s.captureBusy = false
	s.scheduleIdleTrim()
	mu.Unlock()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for idle memory trim")
	}
	s.workers.Wait()
	if got := trimmed.Load(); got != 1 {
		t.Fatalf("expected 1 idle trim call, got %d", got)
	}
}
