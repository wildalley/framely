package editor

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
)

var colorNames = map[string]string{
	"#e5484d": "红色", "#ff8a3d": "橙色", "#f2c94c": "黄色", "#1f9d73": "绿色",
	"#2383e2": "蓝色", "#7c5cff": "紫色", "#171717": "黑色", "#ffffff": "白色",
}

// preset is one choice of a segmented preset row: its glyph is drawn by
// glyph, sized for the value.
type preset struct {
	label string
	value float64
}

// strokePresets are thin, medium and thick for the tool.
func strokePresets(t doc.Tool) []preset {
	if t == doc.ToolHighlighter {
		return []preset{{"细", 12}, {"中", 18}, {"粗", 30}}
	}
	return []preset{{"细", 2}, {"中", 4}, {"粗", 8}}
}

var fontPresets = []preset{{"小", 18}, {"中", 28}, {"大", 44}}

var cornerPresets = []preset{{"直角", 0}, {"小圆角", .1}, {"大圆角", .3}}

// styleBarOpen reports whether the contextual style strip below the bottom tool
// dock should be displayed.
func (a *App) styleBarOpen() bool {
	if a.cropping {
		return true
	}
	style := a.activeStyle()
	return style != nil && !a.styleHidden && a.panel != PanelStyle
}

// styleBar docks a slim single-row contextual inspector below the bottom tool
// dock whenever a drawing tool or selected annotation has editable style
// properties, keeping the screenshot canvas unobstructed.
func (a *App) styleBar(c *ui.Context, width float32) {
	if a.cropping {
		a.cropBar(c)
		return
	}
	if !a.styleBarOpen() {
		return
	}
	style := a.activeStyle()
	target := a.styleTarget()
	sel := a.selectedAnnotation()
	t := c.Theme()

	renderStyleBar := func(gap float32, children func()) {
		if brand.Glass() {
			row := ui.Row(c.Key("properties")).Label("快捷属性").Height(glassSubBarHeight).
				Padding(3, 10).Gap(gap).MaxWidthPercent(100).AlignItems(ui.Center).Disabled(a.busy).
				Radius(11).Shadow(0, 6, 16, 0, ui.RGBA(0, 0, 0, .16))
			brand.ApplyFloatingGlass(c, row, 0.14, t.Surface, t.Border)
			row.Children(children)
			return
		}
		row := ui.Row(c.Key("properties")).Label("快捷属性").Height(styleBarHeight).
			Padding(0, 10).Gap(gap).AlignItems(ui.Center).Disabled(a.busy).
			FillWidth().Background(t.Surface).BorderWidth(1, 0, 0, 0).BorderColor(t.Border)
		row.Children(children)
	}

	if target == doc.ToolMosaic {
		renderStyleBar(8, func() {
			ui.Text(c, "打码方式").FontSize(12).TextColor(t.TextMuted).SingleLine().Shrink(0)
			a.blurModeSegmented(c, style.Blur)
			if !brand.Glass() {
				ui.Spacer(c).Grow(1).MinWidth(0)
			} else if sel != nil {
				toolbarDivider(c, "mosaic-div-sel")
			}
			if sel != nil {
				if compactIconButton(c, "quick-layer-down", iconDown, "下移一层").Clicked() {
					a.moveLayer(-1)
				}
				if compactIconButton(c, "quick-layer-up", iconUp, "上移一层").Clicked() {
					a.moveLayer(1)
				}
				if compactIconButton(c, "quick-delete", iconTrash, "删除 (Delete)").TextColor(t.Danger).Clicked() {
					a.removeSelected()
				}
			}
		})
		return
	}

	compact := width < 700
	barGap := float32(6)
	if compact {
		barGap = 4
	}
	renderStyleBar(barGap, func() {
		// Color palette dots with exact geometric centering.
		ui.Row(c.Key("colors")).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			for _, col := range doc.Colors {
				a.colorDotCompact(c, col, strings.EqualFold(style.Color, col))
			}
		})

		toolbarDivider(c, "style-div-color")

		// Stroke or font/badge size presets.
		if target == doc.ToolText || target == doc.ToolStep {
			a.presetRow(c, "font", fontPresets, style.FontSize, func(v float64) float32 { return float32(v) / 4 }, glyphText,
				func(v float64) { a.changeStyle(func(s *doc.Style) { s.FontSize = v }, false) })
		} else {
			scale := float32(1)
			if target == doc.ToolHighlighter {
				scale = .25
			}
			a.presetRow(c, "stroke", strokePresets(target), style.StrokeWidth, func(v float64) float32 { return float32(v) * scale }, glyphLine,
				func(v float64) { a.changeStyle(func(s *doc.Style) { s.StrokeWidth = v }, false) })
		}

		// Text backdrop pill toggle for high-contrast legibility on busy screenshots.
		if target == doc.ToolText {
			on := style.TextBackdrop
			b := ui.Toggle(c.Key("text-backdrop"), &on, "底色").Height(22).Padding(0, 7).Radius(5).FontSize(11).
				Border(0, ui.Transparent).Shrink(0).Label("文字底色").Tooltip("为文字添加高对比底色胶囊，复杂背景更清晰")
			if on {
				b.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.18))
			} else if b.Hovered() {
				b.Background(t.SurfaceHover).TextColor(t.Text)
			} else {
				b.Background(ui.Transparent).TextColor(t.TextMuted)
			}
			if b.Changed() {
				next := on
				a.changeStyle(func(s *doc.Style) { s.TextBackdrop = next }, false)
			}
		}

		// Step number stepper when a step badge is selected.
		if sel != nil && sel.Type == doc.ToolStep {
			a.stepStepper(c, sel.Step)
		}

		// Corner presets for rectangles.
		if target == doc.ToolRectangle {
			a.presetRow(c, "corner", cornerPresets, style.CornerRatio, func(v float64) float32 { return float32(v) }, glyphCorner,
				func(v float64) { a.changeStyle(func(s *doc.Style) { s.CornerRatio = v }, false) })
		}

		toolbarDivider(c, "style-div-opacity")

		// Compact inline opacity slider; tightens cleanly on narrow windows so More never clips.
		sliderW := float32(66)
		showValue := true
		if compact {
			sliderW = 48
			showValue = width >= 640
		}
		a.inlineSlider(c, "inline-opacity", "不透明度", style.Opacity*100, 10, 100, "%", sliderW, showValue, func(v float64, live bool) {
			a.changeStyle(func(s *doc.Style) { s.Opacity = v / 100 }, live)
		})

		if brand.Glass() {
			toolbarDivider(c, "style-div-more")
		} else {
			ui.Spacer(c).Grow(1).MinWidth(0)
		}

		// Quick layer & delete controls when an annotation is selected and room permits.
		if sel != nil && width >= 660 {
			if compactIconButton(c, "quick-layer-down", iconDown, "下移一层").Clicked() {
				a.moveLayer(-1)
			}
			if compactIconButton(c, "quick-layer-up", iconUp, "上移一层").Clicked() {
				a.moveLayer(1)
			}
			if compactIconButton(c, "quick-delete", iconTrash, "删除 (Delete)").TextColor(t.Danger).Clicked() {
				a.removeSelected()
			}
		}

		more := ui.Button(c.Key("more-style"), "更多…").Height(26).Padding(0, 7).Radius(6).FontSize(12).Shrink(0).
			Border(0, ui.Transparent).TextColor(brand.Ink(c)).
			Label("更多样式").Tooltip("全部样式、精确数值与截图圆角")
		if more.Pressed() {
			more.Background(t.SurfacePressed)
		} else if more.Hovered() {
			more.Background(t.SurfaceHover)
		} else {
			more.Background(ui.Transparent)
		}
		if more.Clicked() {
			a.appearanceTab = 0
			a.togglePanel(PanelStyle)
		}
	})
}

func (a *App) blurModeSegmented(c *ui.Context, blur bool) {
	t := c.Theme()
	row := ui.Row(c.Key("mosaic-mode")).Height(26).Gap(2).Shrink(0).AlignItems(ui.Center)
	if !brand.Glass() {
		row.Padding(2).Radius(7).Background(t.Background).Border(1, t.Border.Alpha(.75))
	}
	row.Children(func() {
		for _, opt := range []struct {
			key   string
			label string
			blur  bool
		}{{"mosaic-pixel", "像素马赛克", false}, {"mosaic-blur", "高斯模糊", true}} {
			on := blur == opt.blur
			b := ui.Toggle(c.Key(opt.key), &on, opt.label).Height(20).Padding(0, 9).Radius(5).FontSize(11).
				Border(0, ui.Transparent).Shrink(0).Label(opt.label)
			if on {
				b.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.18))
			} else if b.Hovered() {
				b.Background(t.SurfaceHover)
			} else {
				b.Background(ui.Transparent).TextColor(t.TextMuted)
			}
			if b.Changed() {
				nextBlur := opt.blur
				if nextBlur {
					a.ensureBlur()
				} else {
					a.ensureMosaic()
				}
				a.changeStyle(func(s *doc.Style) { s.Blur = nextBlur }, false)
			}
		}
	})
}

func (a *App) adjustStepNumber(delta int) {
	list := a.history.Present()
	i := doc.IndexOf(list, a.selected)
	if i < 0 || list[i].Type != doc.ToolStep {
		return
	}
	nextNum := max(1, min(999, list[i].Step+delta))
	if nextNum == list[i].Step {
		return
	}
	an := list[i].Clone()
	an.Step = nextNum
	a.history.Commit(doc.Replace(list, i, an))
}

func (a *App) stepStepper(c *ui.Context, step int) {
	t := c.Theme()
	row := ui.Row(c.Key("step-number")).Height(26).Gap(2).AlignItems(ui.Center).Shrink(0)
	if !brand.Glass() {
		row.Padding(2).Radius(7).Background(t.Background).Border(1, t.Border.Alpha(.75))
	}
	row.Children(func() {
		dec := ui.Button(c.Key("step-dec"), "−").Size(20, 20).Padding(0).Radius(5).FontSize(12).Center().Shrink(0).
			Border(0, ui.Transparent).Disabled(step <= 1).Label("减小序号")
		decBg := ui.Transparent
		if dec.Pressed() {
			decBg = t.SurfacePressed
		} else if dec.Hovered() {
			decBg = t.SurfaceHover
		}
		if dec.Background(decBg).Clicked() {
			a.adjustStepNumber(-1)
		}
		ui.Textf(c, "#%d", max(1, step)).FontFeatures("tnum").FontSize(11).FontWeight(600).Padding(0, 4).SingleLine().Shrink(0)
		inc := ui.Button(c.Key("step-inc"), "+").Size(20, 20).Padding(0).Radius(5).FontSize(12).Center().Shrink(0).
			Border(0, ui.Transparent).Disabled(step >= 999).Label("增大序号")
		incBg := ui.Transparent
		if inc.Pressed() {
			incBg = t.SurfacePressed
		} else if inc.Hovered() {
			incBg = t.SurfaceHover
		}
		if inc.Background(incBg).Clicked() {
			a.adjustStepNumber(1)
		}
	})
}

func compactIconButton(c *ui.Context, key string, svg *ui.SVG, label string) ui.Element {
	b := ui.Button(c.Key(key), "").Size(26, 26).Padding(0).Radius(6).Center().Shrink(0).
		Label(label).Tooltip(label).Border(0, ui.Transparent)
	bg := ui.Transparent
	if b.Pressed() {
		bg = c.Theme().SurfacePressed
	} else if b.Hovered() {
		bg = c.Theme().SurfaceHover
	}
	b.Background(bg)
	return b.Children(func() { ui.Icon(c, svg).Size(15, 15).Shrink(0) })
}

func drawSliderTrack(p *ui.Painter, r ui.Rect, frac float32, trackH, thumbR float32, hovered bool) {
	t := p.Theme()
	pad := thumbR + 1
	trackW := max(1, r.W-pad*2)
	x := r.X + pad + trackW*frac
	cy := r.Y + r.H/2
	p.Fill(ui.Rect{X: r.X + pad, Y: cy - trackH/2, W: trackW, H: trackH}, t.Border, trackH/2)
	if activeW := x - (r.X + pad); activeW > 0 {
		p.Fill(ui.Rect{X: r.X + pad, Y: cy - trackH/2, W: activeW, H: trackH}, t.Accent, trackH/2)
	}
	radius := thumbR
	if hovered {
		radius += 0.6
	}
	shadow := (&ui.Path{}).Circle(x, cy+0.8, radius+0.8)
	p.FillPath(shadow, ui.RGBA(0, 0, 0, .16))
	knob := (&ui.Path{}).Circle(x, cy, radius)
	p.FillPath(knob, t.Background)
	p.StrokePath(knob, 2, t.Accent)
}

func (a *App) inlineSlider(c *ui.Context, key, label string, value, lo, hi float64, suffix string, sliderW float32, showValue bool, set func(v float64, live bool)) {
	ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
		v := value
		s := ui.SliderBase(c.Key(key), &v, lo, hi).Step(1).Label(label).Tooltip(label).Width(sliderW).Height(22).Padding(0, 6)
		hovered := s.Hovered() || s.Dragging()
		s.Draw(func(p *ui.Painter, r ui.Rect) {
			frac := float32(clamp((v-lo)/(hi-lo), 0, 1))
			drawSliderTrack(p, r, frac, 3, 5, hovered)
		})
		held := s.Pressed() || s.Dragging()
		if s.Changed() {
			if held {
				if a.slidingKey == "" {
					a.slidingKey = key
					a.history.Begin()
				}
				set(v, true)
			} else {
				set(v, false)
			}
		}
		if a.slidingKey == key && !held {
			a.slidingKey = ""
			a.history.End()
			a.persistEditorPrefs()
		}
		if showValue {
			ui.Textf(c, "%d%s", int(math.Round(value)), suffix).FontFeatures("tnum").FontSize(11).TextColor(c.Theme().TextMuted).Width(34).SingleLine().Shrink(0)
		}
	})
}

func (a *App) drawColorDot(c *ui.Context, col string, chosen bool, size, dotR, ringR float32) {
	t := c.Theme()
	name := colorNames[col]
	if name == "" {
		name = col
	}
	b := ui.Button(c.Key("color-"+col), "").Size(size, size).Padding(0).Radius(size/2).Shrink(0).
		Background(ui.Transparent).Border(0, ui.Transparent).Label("颜色 " + name).Tooltip(name)
	hovered := b.Hovered()
	fill := ui.Hex(col)
	ringColor := brand.Ink(c)
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		if hovered && !chosen {
			p.FillPath((&ui.Path{}).Circle(cx, cy, ringR+0.5), t.SurfaceHover)
		}
		if chosen {
			p.StrokePath((&ui.Path{}).Circle(cx, cy, ringR), 1.8, ringColor)
		}
		dot := (&ui.Path{}).Circle(cx, cy, dotR)
		p.FillPath(dot, fill)
		edge := t.Text.Alpha(.18)
		if t.Dark {
			edge = t.Text.Alpha(.34)
		}
		p.StrokePath(dot, 1, edge)
	})
	if b.Clicked() {
		a.finishEditing()
		a.changeStyle(func(s *doc.Style) { s.Color = col }, false)
	}
}

func (a *App) colorDotCompact(c *ui.Context, col string, chosen bool) {
	a.drawColorDot(c, col, chosen, 22, 6.8, 9.6)
}

func (a *App) colorDot(c *ui.Context, col string, chosen bool) {
	a.drawColorDot(c, col, chosen, 28, 9.0, 12.2)
}

type glyph int

const (
	glyphLine glyph = iota
	glyphCorner
	glyphText
)

// presetRow is a compact segmented control; the chosen preset is highlighted.
func (a *App) presetRow(c *ui.Context, key string, presets []preset, value float64, size func(float64) float32, kind glyph, set func(float64)) {
	t := c.Theme()
	row := ui.Row(c.Key(key)).Height(26).Gap(1).AlignItems(ui.Center).Shrink(0)
	if !brand.Glass() {
		row.Padding(2).Radius(7).Background(t.Background).Border(1, t.Border.Alpha(.75))
	}
	row.Children(func() {
		for _, p := range presets {
			on := math.Abs(value-p.value) < 1e-3
			name := map[string]string{"stroke": "粗细", "font": "字号", "corner": "边角"}[key]
			b := ui.Toggle(c.Key(fmt.Sprintf("%s-%v", key, p.value)), &on, "").Size(24, 20).Padding(0).Radius(5).Center().Shrink(0).
				Border(0, ui.Transparent).Label(name + " " + p.label).Tooltip(p.label)
			if on {
				b.Background(brand.Soft(c)).Border(1, brand.Ink(c).Alpha(.18))
			} else if b.Hovered() {
				b.Background(t.SurfaceHover)
			} else {
				b.Background(ui.Transparent)
			}
			ink := t.Text
			if on {
				ink = brand.Ink(c)
			}
			v := p.value
			switch kind {
			case glyphLine:
				h := max(1.5, min(6.5, size(v)*0.85))
				b.Draw(func(pt *ui.Painter, r ui.Rect) {
					w := float32(13)
					pt.Fill(ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}, ink, h/2)
				})
			case glyphCorner:
				rad := float32(0)
				if v > 0 {
					rad = min(4.5, 1.8+size(v)*9)
				}
				b.Draw(func(pt *ui.Painter, r ui.Rect) {
					w, h := float32(13), float32(10)
					pt.Stroke(ui.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}, ink, rad, 1.6)
				})
			case glyphText:
				b.Children(func() {
					ui.Text(c, "A").FontSize(max(10, min(15, size(v)*1.35))).FontWeight(600).TextColor(ink)
				})
			}
			if b.Changed() {
				a.finishEditing()
				set(v)
			}
		}
	})
}
