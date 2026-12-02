package desktop

import (
	"image"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
)

const recordBarW, recordBarH = 304, 56

func recordBarWidth() int {
	if capture.RecordingAudioSupported() {
		return recordBarW + 82
	}
	return recordBarW
}

var (
	recordPauseIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M9 5v14M15 5v14"/></svg>`))
	recordResumeIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m8 5 11 7-11 7z"/></svg>`))
	recordStopIcon   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="6" width="12" height="12" rx="2"/></svg>`))
)

// openBar shows timer, pause and stop beside the recorded region, so the
// recording can be controlled without the tray.
func (v *videoWindow) openBar(display mygo.Display, region image.Rectangle, source image.Point) {
	if v.bar != nil || source.X <= 0 || source.Y <= 0 {
		return
	}
	b := display.Bounds
	sx, sy := float32(b.Width)/float32(source.X), float32(b.Height)/float32(source.Y)
	selected := ui.Rect{X: float32(region.Min.X) * sx, Y: float32(region.Min.Y) * sy, W: float32(region.Dx()) * sx, H: float32(region.Dy()) * sy}
	if v.frame == nil {
		if fw, _, hole, ok := openRegionFrame(v.ctx, brand.Title("录屏选区"), display, selected, v.frameView, v.app.worker); ok {
			v.frame, v.frameHole = fw, hole
		}
	}
	rect, ok := barBeside(selected, float32(b.Width), float32(b.Height), float32(recordBarWidth()), recordBarH)
	if !ok {
		v.notice = "录制区域周围没有空间放置控制条，请用托盘或录屏快捷键结束。"
		return
	}
	w, err := openControlBar(v.ctx, brand.Title("录屏控制"), display, rect, v.barView, v.app.worker)
	if err != nil {
		v.notice = err.Error() + "，请用托盘或录屏快捷键结束。"
		return
	}
	v.bar = w
	// Closing the bar (for example with the compositor's close key) ends the
	// recording and saves it, as the main window's close does.
	w.OnClose(func(e *mygo.CloseEvent) {
		if v.running {
			e.PreventDefault()
			v.command("finish")
		}
	})
}

func (v *videoWindow) closeBar() {
	v.closeCountdown()
	if v.bar != nil {
		if !v.bar.IsDestroyed() {
			v.bar.Destroy()
		}
		v.bar = nil
	}
	if v.frame != nil {
		if !v.frame.IsDestroyed() {
			v.frame.Destroy()
		}
		v.frame = nil
	}
}

func (v *videoWindow) frameView(c *ui.Context) {
	panelTheme(c)
	t := c.Theme()
	stroke := brand.Signal
	if v.paused {
		stroke = t.TextMuted
	}
	if v.ending {
		stroke = brand.Accent(t.Dark)
	}
	drawRegionFrame(c, v.frameHole, stroke)
}

func (v *videoWindow) microphoneButton(c *ui.Context) {
	label := "麦克风关"
	if v.micOn {
		if v.paused {
			label = "麦克风暂停"
		} else {
			label = "麦克风开"
		}
	}
	if v.micError {
		label = "麦克风故障"
	}
	button := brand.GlassButton(c, ui.Button(c, label).Size(76, 36).Padding(0).Shrink(0).
		Checked(v.micOn).Disabled(!v.running || v.ending || v.micPending || v.busy))
	if button.Clicked() {
		command := "mic-on"
		if v.micOn {
			command = "mic-off"
		}
		select {
		case v.commands <- command:
			v.micPending, v.micError = true, false
			v.invalidate()
		default:
		}
	}
}

func (v *videoWindow) barView(c *ui.Context) {
	panelTheme(c)
	c.Root().Background(ui.Transparent)
	t := c.Theme()
	bar := ui.Row(c).Fill().Padding(8).Gap(6).AlignItems(ui.Center).Radius(12)
	brand.ApplyFloatingGlass(c, bar, 0.12, t.Background, t.Border)
	bar.Children(func() {
		state, dot := "录制中", brand.Signal
		if v.paused {
			state, dot = "已暂停", t.TextMuted
		}
		if v.ending {
			state, dot = "正在保存…", brand.Accent(t.Dark)
		}
		// Keep the timer and both actions in fixed slots, including hour-long
		// recordings and in-flight commands, so a tick never moves the buttons.
		ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Padding(0, 4).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
			ui.Column(c).Gap(1).Children(func() {
				ui.Text(c, state).FontSize(11).TextColor(t.TextMuted).SingleLine()
				ui.Text(c, clock(v.status.ElapsedMS)).FontFeatures("tnum").FontSize(16).FontWeight(600).SingleLine()
			})
		})
		ui.Box(c).Size(1, 24).Background(brand.GlassDivider(c)).Shrink(0)
		if capture.RecordingAudioSupported() {
			v.microphoneButton(c.Key("bar-microphone"))
		}
		pause, icon := "暂停", recordPauseIcon
		if v.paused {
			pause, icon = "继续", recordResumeIcon
		}
		pauseDisabled := !v.running || v.busy || v.ending
		button := ui.Button(c.Key("bar-pause"), "").Size(72, 36).Padding(0).Gap(5).Radius(8).Shrink(0).
			Border(0, ui.Transparent).Label(pause).
			Disabled(pauseDisabled)
		background := brand.GlassWell(c)
		if !pauseDisabled {
			if button.Pressed() {
				background = t.SurfacePressed
			} else if button.Hovered() {
				background = t.SurfaceHover
			}
		}
		button.Background(background).Border(1, brand.GlassWellBorder(c)).Children(func() {
			ui.Icon(c, icon).Size(16, 16).AccessHidden(true)
			ui.Text(c, pause).FontSize(13).SingleLine()
		})
		if button.Clicked() {
			if v.paused {
				v.command("resume")
			} else {
				v.command("pause")
			}
		}
		stop := ui.Button(c.Key("bar-stop"), "").Size(76, 36).Padding(0).Gap(5).Radius(8).Shrink(0).
			Background(brand.Signal).TextColor(ui.Hex("#FFFFFF")).Border(0, ui.Transparent).
			Label("结束").Disabled(!v.running || v.ending).
			Children(func() {
				ui.Icon(c, recordStopIcon).Size(16, 16).AccessHidden(true)
				ui.Text(c, "结束").FontSize(13).FontWeight(500).SingleLine()
			})
		if stop.Clicked() {
			v.command("finish")
		}
	})
}
