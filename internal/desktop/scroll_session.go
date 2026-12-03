package desktop

import (
	"context"
	"image"
	"log"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/editor"
	"github.com/wildalley/framely/internal/scrollshot"
)

func (v *scrollWindow) runScrollCapture(ctx context.Context, request scrollRequest) {
	prepared, err := v.prepareScrollCapture(ctx, request)
	if err != nil {
		v.startFailed(err)
		return
	}
	defer prepared.Close()
	controller, err := scrollshot.NewController(prepared.baseline, prepared.automatic, time.Now())
	prepared.baseline = nil // Do not retain the full selection frame while capturing.
	if err != nil {
		v.startFailed(err)
		return
	}
	defer controller.Stitch.Release()
	slot, err := editor.ReservePicture(controller.Stitch.MaxPixels)
	if err != nil {
		v.startFailed(err)
		return
	}
	defer slot.Close()
	if prepared.fallback {
		controller.Notice = "已切换手动模式，请缓慢向下滚动，按截图快捷键完成。"
	}
	if err := capture.SetStreamRegion(ctx, prepared.Stream, prepared.region, prepared.size); err != nil {
		v.startFailed(err)
		return
	}
	// Install controls before any queued progress snapshots can reach them.
	controlsNotice := ""
	mygo.RunOnMain(func() {
		if !v.closed && ctx.Err() == nil {
			controlsNotice = v.scrollStarted(prepared)
		}
	})
	if controlsNotice != "" {
		controller.Notice = controlsNotice
	}
	session := scrollshot.Session{Controller: controller, Region: prepared.region, SourceSize: prepared.size,
		Commands: v.commands, Progress: v.applyScrollProgress}
	defer session.Close()
	if !session.Run(ctx, prepared) {
		if ctx.Err() == nil {
			v.later(func() { v.win.Destroy() })
		}
		return
	}
	if ctx.Err() != nil {
		return
	}
	pixels := controller.Stitch.Flatten()
	log.Printf(brand.Name+": long screenshot completed: %dx%d", pixels.Rect.Dx(), pixels.Rect.Dy())
	picture, err := slot.FromPixels(pixels, "长截图 "+time.Now().Format("15-04-05"))
	defer picture.Close()
	// The source remains alive until the editor handoff is queued.
	v.later(func() { v.showScrollPicture(picture, err) })
}

func shouldUseScrollOverlay(goos string, floating bool, screen *mygo.Display) bool {
	return screen != nil && (goos == "linux" || floating)
}

func (v *scrollWindow) scrollStarted(prepared *scrollCapture) string {
	v.busy, v.running, v.autoGranted, v.notice = false, true, prepared.automatic || runtime.GOOS == "windows", ""
	if prepared.screen != nil {
		v.display = *prepared.screen
	}
	if shouldUseScrollOverlay(runtime.GOOS, v.floating, prepared.screen) {
		v.openOverlay(*prepared.screen, prepared.region, prepared.size)
	} else if capture.StreamSourceType(prepared.Stream) == 2 {
		v.floating = true // A controller is never part of a window-only stream.
	}
	if v.floating && v.overlay == nil {
		v.win.SetBounds(floatingScrollWindowBounds(v.display, prepared.region, prepared.size))
		v.win.ShowInactive()
	}
	log.Printf(brand.Name+": long screenshot selection: source=%d region=%v overlay=%t floating=%t", capture.StreamSourceType(prepared.Stream), prepared.region, v.overlay != nil, v.floating)
	v.app.refreshTray()
	return v.notice
}

func floatingScrollWindowBounds(display mygo.Display, region image.Rectangle, sourceSize image.Point) mygo.Rectangle {
	const w, h, pad = 420, 170, 16
	area := display.WorkArea
	topRight := mygo.Rectangle{X: area.X + max(0, area.Width-w-pad), Y: area.Y + pad, Width: w, Height: h}
	if sourceSize.X <= 0 || sourceSize.Y <= 0 || region.Empty() {
		return topRight
	}
	b := display.Bounds
	if b.Width <= 0 || b.Height <= 0 {
		return topRight
	}
	sx, sy := float64(b.Width)/float64(sourceSize.X), float64(b.Height)/float64(sourceSize.Y)
	sel := mygo.Rectangle{
		X:      b.X + int(float64(region.Min.X)*sx),
		Y:      b.Y + int(float64(region.Min.Y)*sy),
		Width:  max(1, int(float64(region.Dx())*sx)),
		Height: max(1, int(float64(region.Dy())*sy)),
	}
	overlaps := func(a, b mygo.Rectangle) bool {
		return a.X < b.X+b.Width && a.X+a.Width > b.X && a.Y < b.Y+b.Height && a.Y+a.Height > b.Y
	}
	candidates := []mygo.Rectangle{
		topRight,
		{X: area.X + pad, Y: area.Y + pad, Width: w, Height: h},
		{X: area.X + max(0, area.Width-w-pad), Y: area.Y + max(0, area.Height-h-pad), Width: w, Height: h},
		{X: area.X + pad, Y: area.Y + max(0, area.Height-h-pad), Width: w, Height: h},
	}
	for _, r := range candidates {
		if !overlaps(r, sel) {
			return r
		}
	}
	// If the selection covers the entire monitor, at least keep the floating
	// controller off the selection's center where Windows sends wheel input.
	center := mygo.Rectangle{X: sel.X + sel.Width/2 - 24, Y: sel.Y + sel.Height/2 - 24, Width: 48, Height: 48}
	for _, r := range candidates {
		if !overlaps(r, center) {
			return r
		}
	}
	return topRight
}

func (v *scrollWindow) showScrollPicture(picture editor.Picture, err error) {
	if err != nil {
		v.app.notify("长截图生成失败：" + err.Error())
		v.win.Destroy()
		return
	}
	v.app.operations++ // Keep no-tray mode alive during the window handoff.
	v.win.Destroy()
	target := v.display.Bounds
	v.app.showPicture(picture, &target, "")
	log.Print(brand.Name + ": long screenshot editor opened")
	v.app.operations--
	v.app.maybeQuit()
}

func (v *scrollWindow) applyScrollProgress(progress scrollshot.Progress) {
	log.Printf(brand.Name+": long screenshot progress: height=%d paused=%t notice=%q", progress.Height, progress.Paused, progress.Notice)
	v.later(func() {
		if progress.Preview != nil {
			v.setPreview(progress.Preview)
		}
		v.height, v.canUndo, v.paused = progress.Height, progress.CanUndo, progress.Paused
		v.automatic, v.notice, v.sourceEnded = progress.Automatic, progress.Notice, progress.SourceEnded
		if v.overlay != nil {
			v.invalidateOverlays()
		} else if progress.Show {
			v.win.Show()
			v.win.Focus()
		}
	})
}
