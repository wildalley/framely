package desktop

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
)

const countdownBadgeSize = float32(132)

// countdownRect centers the floating countdown badge inside the selected
// recording region in display-local DIPs, clamped inside the display bounds.
func countdownRect(display mygo.Display, region image.Rectangle, source image.Point) ui.Rect {
	b := display.Bounds
	w, h := float32(b.Width), float32(b.Height)
	cx, cy := w/2, h/2
	if source.X > 0 && source.Y > 0 && !region.Empty() {
		sx, sy := w/float32(source.X), h/float32(source.Y)
		cx = (float32(region.Min.X) + float32(region.Dx())/2) * sx
		cy = (float32(region.Min.Y) + float32(region.Dy())/2) * sy
	}
	x := max(float32(12), min(cx-countdownBadgeSize/2, w-countdownBadgeSize-12))
	y := max(float32(12), min(cy-countdownBadgeSize/2, h-countdownBadgeSize-12))
	return ui.Rect{X: x, Y: y, W: countdownBadgeSize, H: countdownBadgeSize}
}

func (v *videoWindow) openCountdown(selected recordingRegion) {
	if selected.screen == nil || v.countdownWin != nil {
		return
	}
	display := *selected.screen
	if selected.size.X > 0 && selected.size.Y > 0 && v.frame == nil {
		b := display.Bounds
		sx, sy := float32(b.Width)/float32(selected.size.X), float32(b.Height)/float32(selected.size.Y)
		rect := ui.Rect{
			X: float32(selected.region.Min.X) * sx,
			Y: float32(selected.region.Min.Y) * sy,
			W: float32(selected.region.Dx()) * sx,
			H: float32(selected.region.Dy()) * sy,
		}
		if fw, _, hole, ok := openRegionFrame(v.ctx, brand.Title("录屏选区"), display, rect, v.frameView, v.app.worker); ok {
			v.frame, v.frameHole = fw, hole
		}
	}
	rect := countdownRect(display, selected.region, selected.size)
	w, err := openPassiveBar(v.ctx, brand.Title("录屏倒计时"), display, rect, v.countdownView, v.app.worker)
	if err == nil {
		v.countdownWin = w
	}
}

func (v *videoWindow) closeCountdown() {
	if v.countdownWin != nil {
		if !v.countdownWin.IsDestroyed() {
			v.countdownWin.Destroy()
		}
		v.countdownWin = nil
	}
	v.countdownLeft = 0
}

func (v *videoWindow) countdownView(c *ui.Context) {
	panelTheme(c)
	c.Root().Background(ui.Transparent)
	left := v.countdownLeft
	if left <= 0 {
		return
	}
	accent := brand.Signal
	if brand.Glass() {
		ui.Box(c).Fill().Padding(4).Children(func() {
			badge := ui.Column(c.Key("record-countdown")).Fill().Radius((countdownBadgeSize - 8) / 2).
				Justify(ui.Center).AlignItems(ui.Center).Gap(2)
			brand.ApplyFloatingGlass(c, badge, 0.10, ui.RGBA(18, 20, 24, 0.88), accent)
			badge.Border(2.5, accent).Children(func() {
				ui.Textf(c, "%d", left).FontSize(50).FontWeight(700).FontFeatures("tnum")
				ui.Text(c, "即将开始").FontSize(12).FontWeight(500).TextColor(c.Theme().TextMuted)
			})
		})
		return
	}
	ui.Box(c.Key("record-countdown")).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
		card := ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 8}
		radius := card.W / 2
		p.Fill(card, ui.RGBA(18, 20, 24, 0.88), radius)
		p.Stroke(card, accent, radius, 3)

		num := ui.Span{Text: fmt.Sprintf("%d", left), Size: 52, Weight: 700, Color: ui.Hex("#FFFFFF")}
		nw, nh := p.MeasureText(0, num)
		sub := ui.Span{Text: "即将开始", Size: 12, Weight: 500, Color: ui.RGBA(255, 255, 255, 0.78)}
		sw, _ := p.MeasureText(0, sub)

		ny := card.Y + (card.H-nh)/2 - 10
		p.RichText(card.X+(card.W-nw)/2, ny, 0, num)
		p.RichText(card.X+(card.W-sw)/2, ny+nh+2, 0, sub)
	})
}

// runCountdown displays a clean 3..2..1 countdown overlay before recording
// starts, returning early if ctx is cancelled.
func (v *videoWindow) runCountdown(ctx context.Context, selected recordingRegion, seconds int) error {
	if seconds <= 0 {
		return nil
	}
	defer func() {
		mygo.RunOnMain(func() {
			v.closeCountdown()
			v.app.refreshTray()
		})
	}()
	mygo.RunOnMain(func() {
		if v.closed || ctx.Err() != nil {
			return
		}
		v.countdownLeft = seconds
		v.notice = fmt.Sprintf("%d 秒后开始录制…", seconds)
		v.openCountdown(selected)
		v.app.refreshTray()
		v.invalidate()
	})
	for rem := seconds; rem > 0; rem-- {
		if rem != seconds {
			r := rem
			v.later(func() {
				v.countdownLeft = r
				v.notice = fmt.Sprintf("%d 秒后开始录制…", r)
				v.app.refreshTrayClock()
			})
		}
		if err := waitForCapture(ctx, time.Second); err != nil {
			return err
		}
	}
	mygo.RunOnMain(func() {
		v.closeCountdown()
		v.app.refreshTray()
	})
	// Give the compositor one brief frame to unmap the countdown badge so it
	// never leaks into the first recorded video frame.
	return waitForCapture(ctx, 60*time.Millisecond)
}
