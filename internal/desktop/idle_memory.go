package desktop

import (
	"runtime/debug"
	"time"
)

const defaultIdleTrimDelay = 3 * time.Second

func (s *application) activeWindowOps() int {
	n := len(s.ocrWindows)
	if s.video != nil {
		n++
	}
	if s.scroll != nil {
		n++
	}
	return n
}

func (s *application) canTrimMemory() bool {
	if s.operations > s.activeWindowOps() || s.captureBusy {
		return false
	}
	if s.video != nil && (s.video.running || s.video.busy || s.video.exporting) {
		return false
	}
	if s.scroll != nil && (s.scroll.running || s.scroll.busy) {
		return false
	}
	for _, w := range s.ocrWindows {
		if w != nil && (w.running || w.tr.running || w.tableExporting) {
			return false
		}
	}
	return true
}

func (s *application) cancelIdleTrim() {
	s.idleTrimGen++
	if s.idleTrimTimer != nil {
		s.idleTrimTimer.Stop()
		s.idleTrimTimer = nil
	}
}

// scheduleIdleTrim debounces a single background memory reclamation pass once
// no capture, scroll, recording or async operation is active (including while
// editor or pinned windows remain open, so transient full-desktop picker
// buffers and closed-window C heaps are returned promptly). Any new activity
// before the delay elapses cancels the pending pass.
func (s *application) scheduleIdleTrim() {
	if s.ctx == nil || s.ctx.Err() != nil {
		return
	}
	if !s.canTrimMemory() {
		s.cancelIdleTrim()
		return
	}
	if !s.readyDone && s.idleTrimFunc == nil {
		return
	}
	s.cancelIdleTrim()
	gen := s.idleTrimGen
	delay := s.idleTrimDelay
	if delay <= 0 {
		delay = defaultIdleTrimDelay
	}
	dispatch := s.dispatch
	if s.idleTrimDispatch != nil {
		dispatch = s.idleTrimDispatch
	}
	trim := reclaimIdleMemory
	if s.idleTrimFunc != nil {
		trim = s.idleTrimFunc
	}
	s.idleTrimTimer = time.AfterFunc(delay, func() {
		dispatch(func() {
			if s.ctx.Err() != nil || gen != s.idleTrimGen || !s.canTrimMemory() {
				return
			}
			s.idleTrimTimer = nil
			for _, img := range s.images {
				if img != nil {
					img.TrimMemory()
				}
			}
			s.worker(trim)
		})
	})
}

func reclaimIdleMemory() {
	debug.FreeOSMemory()
	trimNativeMemory()
}
