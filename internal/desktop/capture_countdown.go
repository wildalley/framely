package desktop

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
)

// CaptureDelayed displays a passive floating countdown badge for the given
// number of seconds, then launches a normal region capture so users can
// trigger hover tooltips, context menus, or dropdowns before capturing.
func (s *application) CaptureDelayed(seconds int) {
	if seconds <= 0 {
		s.Capture()
		return
	}
	if s.ctx.Err() != nil || s.captureBusy {
		return
	}
	if s.settings != nil && s.settings.recording {
		return
	}
	if s.scroll != nil && s.scroll.running {
		return
	}
	if s.video != nil && (s.video.running || s.video.busy) {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.captureBusy = true
	s.captureCountdownLeft = seconds
	s.captureCountdownCancel = cancel
	s.openCaptureCountdown()
	s.refreshTray()
	s.operations++
	s.worker(func() {
		defer func() {
			s.dispatch(func() {
				s.closeCaptureCountdown()
				s.captureCountdownCancel = nil
				s.operations--
				s.maybeQuit()
			})
		}()
		for rem := seconds; rem > 0; rem-- {
			if rem != seconds {
				r := rem
				s.dispatch(func() {
					s.captureCountdownLeft = r
					if s.captureCountdownWin != nil && !s.captureCountdownWin.IsDestroyed() {
						s.captureCountdownWin.Invalidate()
					}
					s.refreshTray()
				})
			}
			if err := waitForCapture(ctx, time.Second); err != nil {
				s.dispatch(func() {
					s.captureBusy = false
					s.captureCountdownLeft = 0
					s.refreshTray()
				})
				return
			}
		}
		s.dispatch(func() {
			s.closeCaptureCountdown()
		})
		// Give the compositor one brief frame to unmap the countdown badge so
		// it never appears inside the captured desktop frame.
		if err := waitForCapture(ctx, 60*time.Millisecond); err != nil {
			s.dispatch(func() {
				s.captureBusy = false
				s.captureCountdownLeft = 0
				s.refreshTray()
			})
			return
		}
		s.dispatch(func() {
			s.captureBusy = false
			s.captureCountdownLeft = 0
			s.captureCountdownCancel = nil
			s.refreshTray()
			s.CaptureWithActivation("")
		})
	})
}

func (s *application) cancelCaptureCountdown() {
	if s.captureCountdownCancel != nil {
		s.captureCountdownCancel()
		s.captureCountdownCancel = nil
	}
}

func (s *application) openCaptureCountdown() {
	if s.captureCountdownWin != nil {
		return
	}
	displays := mygo.Screen.Displays()
	if len(displays) == 0 {
		return
	}
	display := displays[0]
	for _, d := range displays {
		if d.Primary {
			display = d
			break
		}
	}
	b := display.Bounds
	rect := ui.Rect{
		X: max(float32(12), float32(b.Width)/2-countdownBadgeSize/2),
		Y: max(float32(12), float32(b.Height)/2-countdownBadgeSize/2),
		W: countdownBadgeSize,
		H: countdownBadgeSize,
	}
	w, err := openPassiveBar(s.ctx, brand.Title("截图倒计时"), display, rect, s.captureCountdownView, s.worker)
	if err == nil {
		s.captureCountdownWin = w
	}
}

func (s *application) closeCaptureCountdown() {
	if s.captureCountdownWin != nil {
		if !s.captureCountdownWin.IsDestroyed() {
			s.captureCountdownWin.Destroy()
		}
		s.captureCountdownWin = nil
	}
	s.captureCountdownLeft = 0
}

func (s *application) captureCountdownView(c *ui.Context) {
	panelTheme(c)
	c.Root().Background(ui.Transparent)
	left := s.captureCountdownLeft
	if left <= 0 {
		return
	}
	accent := brand.Selection(c.Theme().Dark)
	if brand.Glass() {
		ui.Box(c).Fill().Padding(4).Children(func() {
			badge := ui.Column(c.Key("capture-countdown")).Fill().Radius((countdownBadgeSize - 8) / 2).
				Justify(ui.Center).AlignItems(ui.Center).Gap(2)
			brand.ApplyFloatingGlass(c, badge, 0.10, ui.RGBA(18, 20, 24, 0.88), accent)
			badge.Border(2.5, accent).Children(func() {
				ui.Textf(c, "%d", left).FontSize(50).FontWeight(700).FontFeatures("tnum")
				ui.Text(c, "即将截图").FontSize(12).FontWeight(500).TextColor(c.Theme().TextMuted)
			})
		})
		return
	}
	ui.Box(c.Key("capture-countdown")).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
		card := ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 8}
		radius := card.W / 2
		p.Fill(card, ui.RGBA(18, 20, 24, 0.88), radius)
		p.Stroke(card, accent, radius, 3)

		num := ui.Span{Text: fmt.Sprintf("%d", left), Size: 52, Weight: 700, Color: ui.Hex("#FFFFFF")}
		nw, nh := p.MeasureText(0, num)
		sub := ui.Span{Text: "即将截图", Size: 12, Weight: 500, Color: ui.RGBA(255, 255, 255, 0.78)}
		sw, _ := p.MeasureText(0, sub)

		ny := card.Y + (card.H-nh)/2 - 10
		p.RichText(card.X+(card.W-nw)/2, ny, 0, num)
		p.RichText(card.X+(card.W-sw)/2, ny+nh+2, 0, sub)
	})
}
