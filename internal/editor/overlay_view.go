package editor

import (
	"fmt"
	"image"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
)

var (
	pickDim    = ui.RGBA(0, 0, 0, 0.42)
	pickWhite  = ui.RGBA(255, 255, 255, 1)
	pickHintBg = ui.RGBA(20, 21, 24, 0.88)
)

func (s *pick) view(c *ui.Context, v *pickView) {
	brand.Apply(c)
	if s.done || s.bitmap == nil {
		return
	}
	w, h := c.Size()
	sel, shown := s.shown(v)
	// The action bar is a sibling over the region's canvas, so that its
	// clicks reach its buttons rather than start a new region.
	ui.Box(c.Key("pick-root")).Fill().Children(func() { s.canvas(c, v, sel, shown, w, h) })
}

func (s *pick) canvas(c *ui.Context, v *pickView, sel doc.Rect, shown bool, w, h float32) {
	box := ui.Box(c.Key("pick")).Label("选区").Fill().Cursor(ui.CursorCrosshair).Focusable().FocusRing(false).Focus()
	if s.adjusting && s.active == v && s.hover == v {
		if s.dragging && s.drag == dragResizeRegion {
			box.Cursor(pickHandleCursor(s.handle))
		} else if i := pickHandleAt(sel, s.pointer); i >= 0 {
			box.Cursor(pickHandleCursor(i))
		} else if sel.Contains(s.pointer) {
			box.Cursor(ui.CursorMove)
		}
	}
	box.HandleInput(func(ev ui.InputEvent) bool { return s.input(v, ev, float64(w), float64(h)) })
	bm, crop, bmOrigin := s.bitmap, v.crop, s.full.Bounds().Min
	magnify := s.hover == v && (!s.adjusting || s.dragging && s.drag == dragResizeRegion)
	pointer := s.pointer
	hex, formattedColor, _ := s.formattedColorAt(v, pointer, float64(w), float64(h))
	colorMode := s.opts.Color
	pixel, _ := s.pixelAt(v, pointer, float64(w), float64(h))
	adjusting := s.adjusting && s.active == v
	snapActive := !shown && !s.opts.Color && s.snapShown && s.hover == v && s.snap.W > 0 && s.snap.H > 0
	snapRect := s.snap
	snapPos, snapTotal := s.snapIndexPos+1, len(s.snapCands)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		p.ImageRegion(bm, ui.Rect{X: float32(crop.Min.X - bmOrigin.X), Y: float32(crop.Min.Y - bmOrigin.Y), W: float32(crop.Dx()), H: float32(crop.Dy())}, r, ui.ImageOptions{})
		if !shown || sel.W <= 0 || sel.H <= 0 {
			if snapActive {
				x, y := r.X+float32(snapRect.X), r.Y+float32(snapRect.Y)
				sw, sh := float32(snapRect.W), float32(snapRect.H)
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: y - r.Y}, pickDim, 0)
				p.Fill(ui.Rect{X: r.X, Y: y + sh, W: r.W, H: r.Y + r.H - y - sh}, pickDim, 0)
				p.Fill(ui.Rect{X: r.X, Y: y, W: x - r.X, H: sh}, pickDim, 0)
				p.Fill(ui.Rect{X: x + sw, Y: y, W: r.X + r.W - x - sw, H: sh}, pickDim, 0)
				selColor, selHalo := brand.OverlaySelection()
				p.Stroke(ui.Rect{X: x - 1, Y: y - 1, W: sw + 2, H: sh + 2}, selHalo, 0, 1)
				p.Stroke(ui.Rect{X: x, Y: y, W: sw, H: sh}, selColor, 0, 2)
				if px, err := regionToCrop(snapRect, float64(r.W), float64(r.H), crop); err == nil {
					text := fmt.Sprintf("%d × %d", px.Dx(), px.Dy())
					if snapTotal > 1 {
						text += fmt.Sprintf(" · 滚轮/Tab 切换层级 (%d/%d)", snapPos, snapTotal)
					}
					label := ui.Span{Text: text, Size: 11, Font: "monospace", Color: pickWhite}
					lw, lh := p.MeasureText(0, label)
					at := ui.Rect{X: x, Y: y - lh - 10, W: lw + 12, H: lh + 6}
					if y-r.Y < 28 {
						at.X, at.Y = x+6, y+6
					}
					if at.X+at.W > r.X+r.W-6 {
						at.X = max(r.X+6, r.X+r.W-at.W-6)
					}
					p.Fill(at, pickHintBg, 5)
					p.RichText(at.X+6, at.Y+3, 0, label)
				}
			} else if !s.opts.Color {
				p.Fill(r, pickDim, 0)
			}
			text := s.opts.Hint
			if text == "" {
				if s.snapReady {
					text = "单击自动选区 · 拖动框选 · 滚轮切换层级 · R 上次 · C 取色 · Esc 取消"
				} else {
					text = "拖动框选 · Enter 复制 · R 上次区域 · C 取色 · Esc 取消"
				}
			}
			hint := ui.Span{Text: text, Size: 12, Color: pickWhite}
			tw, th := p.MeasureText(0, hint)
			pill := ui.Rect{X: r.X + (r.W-tw)/2 - 14, Y: r.Y + 44, W: tw + 28, H: th + 12}
			p.Fill(pill, pickHintBg, 14)
			p.Stroke(pill, ui.RGBA(255, 255, 255, .12), 14, 1)
			p.RichText(pill.X+14, pill.Y+6, 0, hint)
		} else {
			x, y := r.X+float32(sel.X), r.Y+float32(sel.Y)
			sw, sh := float32(sel.W), float32(sel.H)
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: y - r.Y}, pickDim, 0)
			p.Fill(ui.Rect{X: r.X, Y: y + sh, W: r.W, H: r.Y + r.H - y - sh}, pickDim, 0)
			p.Fill(ui.Rect{X: r.X, Y: y, W: x - r.X, H: sh}, pickDim, 0)
			p.Fill(ui.Rect{X: x + sw, Y: y, W: r.X + r.W - x - sw, H: sh}, pickDim, 0)
			selColor, selHalo := brand.OverlaySelection()
			p.Stroke(ui.Rect{X: x - 1, Y: y - 1, W: sw + 2, H: sh + 2}, selHalo, 0, 1)
			p.Stroke(ui.Rect{X: x, Y: y, W: sw, H: sh}, selColor, 0, 1.5)
			if adjusting {
				handleStroke := selColor
				if brand.CurrentScheme() == brand.SchemeGraphite {
					handleStroke = ui.Hex("#18181B")
				}
				for _, hp := range pickHandles(sel) {
					hr := ui.Rect{X: r.X + float32(hp.X) - pickHandle, Y: r.Y + float32(hp.Y) - pickHandle, W: 2 * pickHandle, H: 2 * pickHandle}
					p.Fill(hr, pickWhite, 2)
					p.Stroke(hr, handleStroke, 2, 1.5)
				}
			}
			if px, err := regionToCrop(sel, float64(r.W), float64(r.H), crop); err == nil {
				text := fmt.Sprintf("%d × %d", px.Dx(), px.Dy())
				if px.Dx() < s.opts.Minimum.X || px.Dy() < s.opts.Minimum.Y {
					text += fmt.Sprintf(" · 至少 %d × %d", s.opts.Minimum.X, s.opts.Minimum.Y)
				}
				label := ui.Span{Text: text, Size: 11, Font: "monospace", Color: pickWhite}
				lw, lh := p.MeasureText(0, label)
				at := ui.Rect{X: x, Y: y - lh - 10, W: lw + 12, H: lh + 6}
				if y-r.Y < 28 {
					at.X, at.Y = x+6, y+6
				}
				p.Fill(at, pickHintBg, 5)
				p.RichText(at.X+6, at.Y+3, 0, label)
			}
		}
		if magnify && hex != "" {
			drawMagnifier(p, r, bm, bmOrigin, pixel, pointer, hex, formattedColor, colorMode)
		}
	})
	if adjusting && !s.dragging && s.opts.Actions {
		s.actionBar(c, v, sel, w, h)
	}
}

const (
	loupeCells = 15 // source pixels across the magnifier
	loupeSize  = 120
)

// drawMagnifier shows the pixels around the pointer, the one under it
// outlined, with its color and position, beside the pointer and away from
// the screen's edges.
func drawMagnifier(p *ui.Painter, r ui.Rect, bm *ui.Bitmap, origin, pixel image.Point, pointer doc.Point, hex, displayColor string, colorMode bool) {
	if displayColor == "" {
		displayColor = hex
	}
	info := []ui.Span{{Text: displayColor, Size: 12, Color: pickWhite, Font: "monospace"}}
	hint := fmt.Sprintf("%d, %d · C 复制", pixel.X, pixel.Y)
	if colorMode {
		hint = fmt.Sprintf("%d, %d · Tab 切格式", pixel.X, pixel.Y)
	}
	coords := ui.Span{Text: hint, Size: 11, Color: pickWhite.Alpha(.75)}
	infoW, _ := p.MeasureText(0, info...)
	coordsW, _ := p.MeasureText(0, coords)
	panelW := max(float32(loupeSize+12), max(infoW+36, coordsW+16))
	panel := ui.Rect{X: r.X + float32(pointer.X) + 20, Y: r.Y + float32(pointer.Y) + 20, W: panelW, H: loupeSize + 52}
	if panel.X+panel.W > r.X+r.W {
		panel.X = r.X + float32(pointer.X) - 20 - panel.W
	}
	if panel.Y+panel.H > r.Y+r.H {
		panel.Y = r.Y + float32(pointer.Y) - 20 - panel.H
	}
	p.Fill(panel, pickHintBg, 10)
	p.Stroke(panel, ui.RGBA(255, 255, 255, .14), 10, 1)
	view := ui.Rect{X: panel.X + (panel.W-loupeSize)/2, Y: panel.Y + 6, W: loupeSize, H: loupeSize}
	half := loupeCells / 2
	src := ui.Rect{X: float32(pixel.X - origin.X - half), Y: float32(pixel.Y - origin.Y - half), W: loupeCells, H: loupeCells}
	p.Clip(view, 6, func() {
		p.Fill(view, ui.RGBA(0, 0, 0, 1), 0)
		p.ImageRegion(bm, src, view, ui.ImageOptions{})
	})
	cell := float32(loupeSize) / loupeCells
	center := ui.Rect{X: view.X + cell*float32(half), Y: view.Y + cell*float32(half), W: cell, H: cell}
	p.Stroke(center, pickWhite, 0, 1.5)
	p.Stroke(ui.Rect{X: center.X - 1, Y: center.Y - 1, W: cell + 2, H: cell + 2}, ui.RGBA(0, 0, 0, .6), 0, 1)
	sw := ui.Rect{X: panel.X + 8, Y: view.Y + view.H + 9, W: 14, H: 14}
	p.Fill(sw, ui.Hex(hex), 3)
	p.Stroke(sw, pickWhite.Alpha(.6), 3, 1)
	p.RichText(sw.X+20, sw.Y-1, 0, info...)
	p.RichText(panel.X+8, sw.Y+18, 0, coords)
}

// actionBar sits under the region, or above or inside it where the screen
// ends, and confirms the region with what to do.
func (s *pick) actionBar(c *ui.Context, v *pickView, sel doc.Rect, w, h float32) {
	const barHeight = 40
	t := c.Theme()
	tools := []toolItem{
		toolItemFor(doc.ToolRectangle),
		toolItemFor(doc.ToolArrow),
		toolItemFor(doc.ToolPen),
		toolItemFor(doc.ToolText),
		toolItemFor(doc.ToolMosaic),
	}
	actions := []struct {
		key, label string
		action     PickAction
		enabled    bool
	}{{"pick-scroll", "长截图", PickScroll, s.opts.Scroll}, {"pick-record", "录屏", PickRecord, s.opts.Record},
		{"pick-text", "取字", PickText, s.opts.Text}, {"pick-table", "表格", PickTable, s.opts.Text}, {"pick-translate", "翻译", PickTranslate, s.opts.Translate}}
	textWidth := func(label string, padding float32) float32 {
		width, _ := c.MeasureText(0, ui.Span{Text: label, Size: 12, Weight: 500})
		return float32(math.Ceil(float64(width))) + padding
	}
	copyWidth := textWidth("复制", 26)
	// Give every child its measured width; clamping only the container leaves
	// non-shrinking buttons beyond the display's edge.
	barWidth := float32(10+9*32+2*7+11*2) + copyWidth
	for _, action := range actions {
		if action.enabled {
			barWidth += textWidth(action.label, 16) + 2
		}
	}
	compact := barWidth > w-16
	if compact {
		barWidth = 10 + 2*32 + copyWidth + textWidth("更多", 16) + 3*2
	}
	radius := float32(10)
	if brand.Glass() {
		radius = 12
	}
	bar := ui.Row(c.Key("pick-actions")).Role(ui.RoleToolbar).FocusGroup(ui.Horizontal).Label("选区操作").
		Absolute().Size(barWidth, barHeight).Padding(4).Gap(2).AlignItems(ui.Center).Radius(radius).
		Shadow(0, 10, 28, 0, ui.RGBA(0, 0, 0, .28))
	brand.ApplyGlass(bar, 0.14, t.Background, t.Border)
	top := float32(sel.Y+sel.H) + 8
	if top+barHeight > h-8 {
		top = float32(sel.Y) - 8 - barHeight
		if top < 8 {
			top = float32(sel.Y+sel.H) - 8 - barHeight
		}
	}
	// Anchor to the selection's bottom-right corner where drags typically end,
	// clamping cleanly inside the display so the action bar stays reachable.
	left := float32(sel.X+sel.W) - barWidth
	bar.Top(max(8, min(top, h-barHeight-8))).Left(max(8, min(left, w-barWidth-8)))
	choose := func(choice Pick) { s.finish(v, &s.sel, choice) }
	bar.Children(func() {
		if !compact {
			for _, it := range tools {
				if iconButton(c, "pick-tool-"+string(it.tool), it.icon, it.label, false).Clicked() {
					choose(Pick{Action: PickEdit, Tool: it.tool})
					return
				}
			}
			toolbarDivider(c, "pick-div-tools")
			text := func(key, label string, action PickAction) bool {
				b := ui.Button(c.Key(key), label).Size(textWidth(label, 16), 32).Padding(0, 8).Radius(7).FontSize(12).Shrink(0).
					Border(0, ui.Transparent).Label(label)
				bg := ui.Transparent
				if b.Pressed() {
					bg = t.SurfacePressed
				} else if b.Hovered() {
					bg = t.SurfaceHover
				}
				if b.Background(bg).Clicked() {
					choose(Pick{Action: action})
					return true
				}
				return false
			}
			for _, action := range actions {
				if action.enabled && text(action.key, action.label, action.action) {
					return
				}
			}
			toolbarDivider(c, "pick-div-actions")
			if iconButton(c, "pick-pin", iconPin, "钉在屏幕上（双击选区）", false).Clicked() {
				choose(Pick{Action: PickPin})
				return
			}
			if iconButton(c, "pick-edit", iconFit, "打开编辑窗口", false).Clicked() {
				choose(Pick{Action: PickEdit})
				return
			}
		} else {
			moreBtn := ui.Button(c.Key("pick-more"), "更多").Size(textWidth("更多", 16), 32).Padding(0, 8).Radius(7).FontSize(12).Border(0, ui.Transparent).Label("更多选区操作")
			mbg := ui.Transparent
			if moreBtn.Pressed() {
				mbg = t.SurfacePressed
			} else if moreBtn.Hovered() {
				mbg = t.SurfaceHover
			}
			moreBtn.Background(mbg).Menu(func(m *ui.Menu) {
				for _, it := range tools {
					if m.Item(it.label).Chosen() {
						choose(Pick{Action: PickEdit, Tool: it.tool})
					}
				}
				m.Separator()
				for _, action := range actions {
					if action.enabled && m.Item(action.label).Chosen() {
						choose(Pick{Action: action.action})
					}
				}
				m.Separator()
				if m.Item("钉在屏幕上").Chosen() {
					choose(Pick{Action: PickPin})
				}
				if m.Item("打开编辑窗口").Chosen() {
					choose(Pick{Action: PickEdit})
				}
			})
		}
		if iconButton(c, "pick-save", iconDownload, "保存", false).Clicked() {
			choose(Pick{Action: PickSave})
			return
		}
		if iconButton(c, "pick-cancel", iconClose, "取消 (Esc)", false).Clicked() {
			s.cancel()
			return
		}
		if ui.PrimaryButton(c.Key("pick-copy"), "复制").Disabled(s.copying).Size(copyWidth, 32).FontSize(12).Padding(0, 12).Radius(7).Shrink(0).
			Tooltip("复制到剪贴板 (Enter)").Clicked() {
			choose(Pick{Action: PickCopy})
		}
	})
}
