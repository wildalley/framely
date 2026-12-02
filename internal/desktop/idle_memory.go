package desktop

import (
	"runtime/debug"
	"time"
)

const defaultIdleTrimDelay = 3 * time.Second

func (s *application) isIdle() bool {
	return s.operations == 0 &&
		len(s.images) == 0 &&
		s.settings == nil &&
		!s.captureBusy &&
		s.video == nil &&
		s.scroll == nil &&
		len(s.ocrWindows) == 0
}

func (s *application) cancelIdleTrim() {
	s.idleTrimGen++
	if s.idleTrimTimer != nil {
		s.idleTrimTimer.Stop()
		s.idleTrimTimer = nil
	}
}

// scheduleIdleTrim debounces a single background memory reclamation pass once
// all windows have closed and no capture, OCR, scroll or recording task is
// active. Any new activity before the delay elapses cancels the pending pass.
func (s *application) scheduleIdleTrim() {
	if s.ctx == nil || s.ctx.Err() != nil {
		return
	}
	if !s.isIdle() {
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
			if s.ctx.Err() != nil || gen != s.idleTrimGen || !s.isIdle() {
				return
			}
			s.idleTrimTimer = nil
			s.worker(trim)
		})
	})
}

func reclaimIdleMemory() {
	debug.FreeOSMemory()
	trimNativeMemory()
}
