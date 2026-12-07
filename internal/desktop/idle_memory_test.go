package desktop

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/editor"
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

func TestIdleMemoryTrimRunsWhileEditorWindowRemainsOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var trimmed atomic.Int32
	done := make(chan struct{}, 2)

	img := editor.New(config.Default())
	defer img.Close()

	s := &application{
		ctx:           ctx,
		cancel:        cancel,
		images:        []*editor.App{img},
		idleTrimDelay: 25 * time.Millisecond,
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

	// Active scroll/video blocks trimming; once finished, trimming still runs
	// even while an editor or pinned image window stays open.
	mu.Lock()
	s.scroll = &scrollWindow{running: true}
	s.scheduleIdleTrim()
	mu.Unlock()
	time.Sleep(40 * time.Millisecond)
	if trimmed.Load() != 0 {
		t.Fatalf("expected trim to be skipped during active scroll, got %d", trimmed.Load())
	}

	mu.Lock()
	s.scroll.running = false
	s.scheduleIdleTrim()
	mu.Unlock()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for memory trim with open editor window")
	}
	s.workers.Wait()
	if got := trimmed.Load(); got != 1 {
		t.Fatalf("expected 1 trim call with open editor window, got %d", got)
	}
}

func TestTrimNativeMemoryRunsCleanly(t *testing.T) {
	trimNativeMemory()
}

func TestIdleMemoryTrimRunsWhileIdleOCRAndVideoWindowsOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var trimmed atomic.Int32
	done := make(chan struct{}, 2)

	ocrWin := newOCRWindow()
	ocrWin.running = true
	videoWin := &videoWindow{exporting: true}

	s := &application{
		ctx:           ctx,
		cancel:        cancel,
		operations:    2, // 1 for ocrWin + 1 for videoWin
		ocrWindows:    []*ocrWindow{ocrWin},
		video:         videoWin,
		idleTrimDelay: 25 * time.Millisecond,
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

	// Active OCR / GIF export blocks trimming.
	mu.Lock()
	s.scheduleIdleTrim()
	mu.Unlock()
	time.Sleep(40 * time.Millisecond)
	if trimmed.Load() != 0 {
		t.Fatalf("expected trim blocked while OCR/GIF active, got %d", trimmed.Load())
	}

	// Once both finish while the windows stay open, trimming proceeds.
	mu.Lock()
	ocrWin.running = false
	videoWin.exporting = false
	s.scheduleIdleTrim()
	mu.Unlock()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for memory trim with idle OCR/video windows open")
	}
	s.workers.Wait()
	if got := trimmed.Load(); got != 1 {
		t.Fatalf("expected 1 trim call, got %d", got)
	}
}
