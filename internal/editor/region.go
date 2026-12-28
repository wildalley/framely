package editor

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

type regionChoice struct {
	rect image.Rectangle
	err  error
}
type imagePicker struct {
	win            *mygo.Window
	bitmap         *ui.Bitmap
	bounds         image.Rectangle
	imageRect      ui.Rect
	start, end     image.Point
	dragging, done bool
	result         chan regionChoice
	title          string
	mode           dragKind
	handle         doc.Handle
	dragStart      image.Point
	original       image.Rectangle
	cursor         ui.Cursor
	quick          bool
	minimum        image.Point
	scene          *render.Scene
}

// SelectImageRegion chooses pixel coordinates from an immutable frame. The
// letterbox, UI scaling and high-DPI display do not change its source pixels.
func SelectImageRegion(ctx context.Context, img *image.RGBA, title string) (image.Rectangle, error) {
	return selectImageRegion(ctx, img, title, false, image.Pt(1, 1))
}

// SelectOCRRegion displays existing immutable pixels and annotations without
// allocating a full export image before the user has chosen a region.
func SelectOCRRegion(ctx context.Context, img, mosaic *image.RGBA, list []doc.Annotation, ratio float64) (image.Rectangle, error) {
	if img == nil || img.Bounds().Empty() {
		return image.Rectangle{}, errors.New("无法选择空图片")
	}
	for _, a := range list {
		if a.Type == doc.ToolMosaic && mosaic == nil {
			return image.Rectangle{}, render.ErrMosaicUnavailable
		}
	}
	return selectRegion(ctx, img, "框选识别区域", false, image.Pt(1, 1), &render.Scene{Width: img.Rect.Dx(), Height: img.Rect.Dy(), Annotations: list, CornerRatio: ratio}, mosaic)
}

// SelectScrollRegion confirms on release; OCR keeps its adjustable picker.
func SelectScrollRegion(ctx context.Context, img *image.RGBA) (image.Rectangle, error) {
	return selectImageRegion(ctx, img, "框选滚动内容，松开开始长截图", true, image.Pt(80, 160))
}

func SelectVideoRegion(ctx context.Context, img *image.RGBA) (image.Rectangle, error) {
	return selectImageRegion(ctx, img, "框选录屏区域，松开开始录制", true, image.Pt(64, 64))
}

func selectImageRegion(ctx context.Context, img *image.RGBA, title string, quick bool, minimum image.Point) (image.Rectangle, error) {
	return selectRegion(ctx, img, title, quick, minimum, nil, nil)
}

func selectRegion(ctx context.Context, img *image.RGBA, title string, quick bool, minimum image.Point, scene *render.Scene, mosaic *image.RGBA) (image.Rectangle, error) {
	if err := ctx.Err(); err != nil {
		return image.Rectangle{}, err
	}
	if img == nil || img.Bounds().Empty() {
		return image.Rectangle{}, errors.New("无法选择空图片")
	}
	p := &imagePicker{bounds: image.Rect(0, 0, img.Rect.Dx(), img.Rect.Dy()), result: make(chan regionChoice, 1), title: title, quick: quick, minimum: minimum, scene: scene}
	mygo.RunOnMain(func() {
		if ctx.Err() != nil {
			return
		}
		p.bitmap = ui.NewBitmap(render.Preview(img, 4096))
		if p.scene != nil {
			p.scene.Image = p.bitmap
			if mosaic != nil {
				p.scene.Mosaic = ui.NewBitmap(mosaic).Pixelated()
			}
		}
		display := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
		w, h := min(1100, max(480, img.Rect.Dx())), min(800, max(320, img.Rect.Dy()+100))
		w, h = min(w, max(320, display.WorkArea.Width-40)), min(h, max(240, display.WorkArea.Height-60))
		p.win = mygo.NewWindow(mygo.WindowOptions{
			Title: title, Width: w, Height: h, MinWidth: 320, MinHeight: 240,
			UseContentSize: true, Vibrancy: brand.WindowVibrancy(), Content: ui.View(p.view),
		})
		p.win.OnClose(func(*mygo.CloseEvent) { p.finish(image.Rectangle{}) })
		p.win.OnClosed(func() { p.finish(image.Rectangle{}) })
	})
	stop := context.AfterFunc(ctx, func() { mygo.RunOnMain(func() { p.finish(image.Rectangle{}) }) })
	defer stop()
	select {
	case <-ctx.Done():
		return image.Rectangle{}, ctx.Err()
	case choice := <-p.result:
		return choice.rect, choice.err
	}
}

func (p *imagePicker) selection() image.Rectangle {
	return image.Rect(min(p.start.X, p.end.X), min(p.start.Y, p.end.Y), max(p.start.X, p.end.X), max(p.start.Y, p.end.Y))
}
func (p *imagePicker) finish(rect image.Rectangle) {
	if p.done {
		return
	}
	if !rect.Empty() && (rect.Dx() < p.minimum.X || rect.Dy() < p.minimum.Y) {
		return
	}
	p.done = true
	p.bitmap = nil
	p.scene = nil
	if p.win != nil && !p.win.IsDestroyed() {
		p.win.Destroy()
	}
	choice := regionChoice{rect: rect}
	if rect.Empty() {
		choice.err = capture.ErrCancelled
	}
	p.result <- choice
}
func (p *imagePicker) point(x, y float32) image.Point {
	r := p.imageRect
	return image.Pt(int(clamp(float64((x-r.X)/max(1, r.W))*float64(p.bounds.Dx()), 0, float64(p.bounds.Dx()))), int(clamp(float64((y-r.Y)/max(1, r.H))*float64(p.bounds.Dy()), 0, float64(p.bounds.Dy()))))
}

func (p *imagePicker) handles(buf *[8]handlePoint) []handlePoint {
	r := p.selection()
	if r.Empty() {
		return nil
	}
	scale := float64(p.imageRect.W) / float64(p.bounds.Dx())
	out := rectHandles(doc.Rect{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())}, scale, buf)
	for i := range out {
		out[i].point.X += float64(p.imageRect.X)
		out[i].point.Y += float64(p.imageRect.Y)
	}
	return out
}
func (p *imagePicker) handleAt(x, y float32) (doc.Handle, bool) {
	var buf [8]handlePoint
	closest, distance := doc.Handle(""), float64(handleRadius+3)
	for _, hp := range p.handles(&buf) {
		d := math.Hypot(float64(x)-hp.point.X, float64(y)-hp.point.Y)
		if d < distance || d == distance && (closest == "" || hp.handle < closest) {
			closest, distance = hp.handle, d
		}
	}
	return closest, closest != ""
}
func (p *imagePicker) dragTo(at image.Point) {
	dx, dy := at.X-p.dragStart.X, at.Y-p.dragStart.Y
	r := p.original
	switch p.mode {
	case dragMove:
		dx = max(p.bounds.Min.X-r.Min.X, min(dx, p.bounds.Max.X-r.Max.X))
		dy = max(p.bounds.Min.Y-r.Min.Y, min(dy, p.bounds.Max.Y-r.Max.Y))
		r = r.Add(image.Pt(dx, dy))
	case dragResize:
		x0, y0, x1, y1 := r.Min.X, r.Min.Y, r.Max.X, r.Max.Y
		switch p.handle {
		case doc.HandleNW, doc.HandleNE, doc.HandleN:
			y0 += dy
		case doc.HandleSW, doc.HandleSE, doc.HandleS:
			y1 += dy
		}
		switch p.handle {
		case doc.HandleNW, doc.HandleSW, doc.HandleW:
			x0 += dx
		case doc.HandleNE, doc.HandleSE, doc.HandleE:
			x1 += dx
		}
		r = image.Rect(min(x0, x1), min(y0, y1), max(x0, x1), max(y0, y1))
	default:
		p.end = at
		return
	}
	p.start, p.end = r.Min, r.Max
}

func (p *imagePicker) adjust(dx, dy int, resize bool) {
	r := p.selection()
	if r.Empty() {
		return
	}
	if resize {
		r.Max.X = max(r.Min.X+1, min(p.bounds.Max.X, r.Max.X+dx))
		r.Max.Y = max(r.Min.Y+1, min(p.bounds.Max.Y, r.Max.Y+dy))
	} else {
		dx = max(-r.Min.X, min(dx, p.bounds.Max.X-r.Max.X))
		dy = max(-r.Min.Y, min(dy, p.bounds.Max.Y-r.Max.Y))
		r = r.Add(image.Pt(dx, dy))
	}
	p.start, p.end = r.Min, r.Max
}
func (p *imagePicker) view(c *ui.Context) {
	brand.Apply(c)
	if p.done {
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		p.finish(image.Rectangle{})
		return
	}
	if c.Shortcut(0, ui.KeyEnter) {
		r := p.selection()
		if !r.Empty() {
			p.finish(r)
			return
		}
	}
	for _, key := range []struct {
		key    ui.Key
		dx, dy int
	}{{ui.KeyLeft, -1, 0}, {ui.KeyRight, 1, 0}, {ui.KeyUp, 0, -1}, {ui.KeyDown, 0, 1}} {
		if c.Shortcut(0, key.key) {
			p.adjust(key.dx, key.dy, false)
		}
		if c.Shortcut(ui.Shift, key.key) {
			p.adjust(key.dx, key.dy, true)
		}
	}
	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	}
	col := ui.Column(c).Fill().Padding(12).Gap(10)
	brand.ApplyPanelBackdrop(c, col)
	col.Children(func() {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, p.title).FontWeight(600)
			if sel := p.selection(); !sel.Empty() {
				ui.Badge(c, fmt.Sprintf("%d × %d", sel.Dx(), sel.Dy())).Shrink(0)
			}
		})
		hint := "拖动框选；框内移动，边缘缩放。方向键移动，Shift+方向键调大小，Enter 确认。"
		if p.quick {
			if p.minimum.Y >= 160 {
				hint = fmt.Sprintf("避开滚动条和动画；框选至少 %d × %d 像素，松开立即开始。Esc 取消。", p.minimum.X, p.minimum.Y)
			} else {
				hint = fmt.Sprintf("框选至少 %d × %d 像素，松开立即开始。Esc 取消。", p.minimum.X, p.minimum.Y)
			}
		}
		ui.Text(c, hint).FontSize(12).TextColor(c.Theme().TextMuted)
		cursor := p.cursor
		if cursor == ui.CursorDefault {
			cursor = ui.CursorCrosshair
		}
		box := ui.Box(c.Key("image-region")).Label("图片选区").Grow(1).MinHeight(80).FillWidth().Radius(8).Clip().Cursor(cursor)
		brand.ApplyGlassCard(c, box, c.Theme().Surface, c.Theme().Border)
		box.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if p.quick && ev.Button == 1 {
					p.finish(image.Rectangle{})
					return true
				}
				if ev.Button != 0 {
					return false
				}
				at := p.point(ev.X, ev.Y)
				p.dragStart, p.original = at, p.selection()
				if h, ok := p.handleAt(ev.X, ev.Y); ok {
					p.mode, p.handle, p.cursor = dragResize, h, handleCursor(h)
				} else if !p.imageRect.Contains(ev.X, ev.Y) {
					return false
				} else if !p.original.Empty() && at.In(p.original) {
					p.mode, p.cursor = dragMove, ui.CursorMove
				} else {
					p.mode, p.cursor = dragDraw, ui.CursorCrosshair
					p.start, p.end = at, at
				}
				p.dragging = true
				return true
			case ui.InputPointerMove:
				if p.dragging {
					p.dragTo(p.point(ev.X, ev.Y))
					return true
				}
				p.cursor = ui.CursorCrosshair
				if h, ok := p.handleAt(ev.X, ev.Y); ok {
					p.cursor = handleCursor(h)
				} else if p.imageRect.Contains(ev.X, ev.Y) && p.point(ev.X, ev.Y).In(p.selection()) {
					p.cursor = ui.CursorMove
				}
				return true
			case ui.InputPointerUp:
				if p.dragging && ev.Button == 0 {
					if ev.Canceled {
						p.start, p.end = p.original.Min, p.original.Max
						p.dragging, p.cursor = false, ui.CursorCrosshair
						return true
					}
					p.dragTo(p.point(ev.X, ev.Y))
					p.dragging = false
					if p.quick && p.selection().Dx() >= p.minimum.X && p.selection().Dy() >= p.minimum.Y {
						p.finish(p.selection())
					}
					return true
				}
			}
			return false
		}).Draw(func(painter *ui.Painter, r ui.Rect) {
			scale := math.Min(float64(r.W)/float64(p.bounds.Dx()), float64(r.H)/float64(p.bounds.Dy()))
			w, h := float32(float64(p.bounds.Dx())*scale), float32(float64(p.bounds.Dy())*scale)
			p.imageRect = ui.Rect{X: (r.W - w) / 2, Y: (r.H - h) / 2, W: w, H: h}
			at := p.imageRect
			at.X += r.X
			at.Y += r.Y
			if p.scene == nil {
				painter.Image(p.bitmap, at, ui.FillBox)
			} else {
				painter.Transform(ui.Translation(at.X, at.Y), 0, 0, func() {
					painter.Transform(ui.Scaling(float32(scale), float32(scale)), 0, 0, func() { render.Draw(painter, p.scene) })
				})
			}
			if sel := p.selection(); !sel.Empty() {
				sx := at.X + float32(float64(sel.Min.X)*scale)
				sy := at.Y + float32(float64(sel.Min.Y)*scale)
				sw := float32(float64(sel.Dx()) * scale)
				sh := float32(float64(sel.Dy()) * scale)
				painter.Fill(ui.Rect{X: at.X, Y: at.Y, W: at.W, H: sy - at.Y}, pickDim, 0)
				painter.Fill(ui.Rect{X: at.X, Y: sy + sh, W: at.W, H: at.Y + at.H - sy - sh}, pickDim, 0)
				painter.Fill(ui.Rect{X: at.X, Y: sy, W: sx - at.X, H: sh}, pickDim, 0)
				painter.Fill(ui.Rect{X: sx + sw, Y: sy, W: at.X + at.W - sx - sw, H: sh}, pickDim, 0)
				painter.Stroke(ui.Rect{X: sx, Y: sy, W: sw, H: sh}, c.Theme().Accent, 0, 2)
				var buf [8]handlePoint
				for _, hp := range p.handles(&buf) {
					handle := ui.Rect{X: r.X + float32(hp.point.X) - 4, Y: r.Y + float32(hp.point.Y) - 4, W: 8, H: 8}
					painter.Fill(handle, ui.RGBA(255, 255, 255, 1), 2)
					painter.Stroke(handle, c.Theme().Accent, 2, 2)
				}
			}
		})
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				p.finish(image.Rectangle{})
			}
			if ui.Button(c, "选择整张").Clicked() {
				p.finish(p.bounds)
			}
			if !p.quick && ui.PrimaryButton(c, "使用选区").Disabled(p.selection().Empty()).Clicked() {
				p.finish(p.selection())
			}
		})
	})
}
