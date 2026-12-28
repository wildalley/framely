package editor

import (
	"fmt"
	"image"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

const minCropSide = 16

type cropBackup struct {
	image       doc.Image
	pixels      *image.RGBA
	annotations []doc.Annotation
	cornerRatio float64
	selection   *ScreenSelection
}

type cropDrag struct {
	handle doc.Handle // "" moves the crop box, "new" draws a fresh box
	start  doc.Point
	orig   image.Rectangle
}

func (a *App) startCrop() {
	if a.closed || a.busy || a.pinned || a.image == nil || a.pixels == nil {
		return
	}
	a.finishEditing()
	a.panel = PanelNone
	a.selected = ""
	a.tool = doc.ToolSelect
	a.cropping = true
	a.cropDrag = nil
	a.syncDockPassThrough()
	a.resetCropRect()
}

func (a *App) resetCropRect() {
	if a.image == nil {
		return
	}
	w, h := a.image.Width, a.image.Height
	insetX, insetY := min(w/10, 48), min(h/10, 48)
	if w-2*insetX < minCropSide || h-2*insetY < minCropSide {
		insetX, insetY = 0, 0
	}
	a.cropRect = image.Rect(insetX, insetY, w-insetX, h-insetY)
}

func (a *App) cancelCrop() {
	a.cropping = false
	a.cropDrag = nil
	a.syncDockPassThrough()
	a.hoverCursor = ui.CursorDefault
}

func (a *App) applyCrop() {
	if !a.cropping || a.image == nil || a.pixels == nil {
		return
	}
	full := a.pixels.Bounds()
	r := a.cropRect.Canon().Intersect(full)
	if r.Dx() < minCropSide || r.Dy() < minCropSide {
		a.toast(fmt.Sprintf("裁剪区域至少需要 %d × %d px", minCropSide, minCropSide))
		return
	}
	if r == full {
		a.cancelCrop()
		return
	}
	cropped, err := capture.CropPixels(a.pixels, r)
	if err != nil {
		a.toast("裁剪失败：" + err.Error())
		return
	}
	// Preserve one-step undo back to the full pre-crop image & annotations.
	prevImg := *a.image
	var prevSel *ScreenSelection
	if a.selection != nil {
		c := *a.selection
		prevSel = &c
	}
	a.cropUndo = &cropBackup{
		image:       prevImg,
		pixels:      a.pixels,
		annotations: annotationSnapshot(a.history.Present()),
		cornerRatio: a.history.ImageCornerRatio(),
		selection:   prevSel,
	}

	dx, dy := -float64(r.Min.X), -float64(r.Min.Y)
	bounds := doc.Rect{W: float64(r.Dx()), H: float64(r.Dy())}
	var shifted []doc.Annotation
	for _, an := range a.history.Present() {
		moved := an.Moved(dx, dy)
		b := moved.Bounds()
		if b.X+b.W <= 0 || b.Y+b.H <= 0 || b.X >= bounds.W || b.Y >= bounds.H {
			continue
		}
		shifted = append(shifted, moved)
	}
	nextImg := *a.image
	nextImg.Width, nextImg.Height = cropped.Rect.Dx(), cropped.Rect.Dy()
	a.image = &nextImg
	a.pixels = cropped
	a.mosaicPx, a.mosaic, a.blurPx, a.blur = nil, nil, nil, nil
	a.bitmap = ui.NewBitmap(render.Preview(cropped, 4096))
	a.dimmer = render.DimmerCache{}
	a.strokes = render.StrokeCache{}
	a.selection = nil
	ratio := a.history.ImageCornerRatio()
	a.history.Reset(shifted)
	a.history.SetImageCornerRatio(ratio)
	a.cropping = false
	a.cropDrag = nil
	a.syncDockPassThrough()
	a.selected = ""
	a.userZoomed = false
	a.panX, a.panY = 0, 0
	a.hoverCursor = ui.CursorDefault
	if a.win != nil {
		a.zoom = a.fitZoom()
		a.fitWindow(false)
	}
	a.toast(fmt.Sprintf("已裁剪为 %d × %d px（%s+Z 可撤销）", nextImg.Width, nextImg.Height, commandKey()))
}

func (a *App) restoreCropBackup() bool {
	if a.cropUndo == nil {
		return false
	}
	b := a.cropUndo
	a.cropUndo = nil
	img := b.image
	a.image = &img
	a.pixels = b.pixels
	a.mosaicPx, a.mosaic, a.blurPx, a.blur = nil, nil, nil, nil
	a.bitmap = ui.NewBitmap(render.Preview(b.pixels, 4096))
	a.dimmer = render.DimmerCache{}
	a.strokes = render.StrokeCache{}
	a.selection = b.selection
	a.history.Reset(b.annotations)
	a.history.SetImageCornerRatio(b.cornerRatio)
	a.selected = ""
	a.userZoomed = false
	a.panX, a.panY = 0, 0
	if a.win != nil {
		a.zoom = a.fitZoom()
		a.fitWindow(false)
	}
	a.toast("已撤销裁剪")
	return true
}

func (a *App) cropHandleAt(x, y float32, zoom float64) (doc.Handle, bool) {
	r := a.cropRect
	b := doc.Rect{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())}
	var buf [8]handlePoint
	closest, distance := doc.Handle(""), float64(handleGrab)
	for _, hp := range rectHandles(b, zoom, &buf) {
		d := math.Hypot(float64(x)-hp.point.X, float64(y)-hp.point.Y)
		if d < distance || d == distance && (closest == "" || hp.handle < closest) {
			closest, distance = hp.handle, d
		}
	}
	return closest, closest != ""
}

func (a *App) cropInput(ev ui.InputEvent, zoom float64) bool {
	p := a.toImage(ev.X, ev.Y, zoom)
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 || ev.Mods&ui.Alt != 0 {
			return false
		}
		if h, ok := a.cropHandleAt(ev.X, ev.Y, zoom); ok {
			a.cropDrag = &cropDrag{handle: h, start: p, orig: a.cropRect}
			a.syncDockPassThrough()
			return true
		}
		ix, iy := int(math.Round(p.X)), int(math.Round(p.Y))
		if image.Pt(ix, iy).In(a.cropRect) {
			if ev.Clicks >= 2 {
				a.applyCrop()
				return true
			}
			a.cropDrag = &cropDrag{handle: "", start: p, orig: a.cropRect}
			a.syncDockPassThrough()
			return true
		}
		a.cropDrag = &cropDrag{handle: "new", start: p, orig: a.cropRect}
		a.syncDockPassThrough()
		return true
	case ui.InputPointerMove:
		if a.cropDrag != nil {
			a.updateCropDrag(p)
			return true
		}
		if h, ok := a.cropHandleAt(ev.X, ev.Y, zoom); ok {
			a.hoverCursor = handleCursor(h)
		} else if image.Pt(int(math.Round(p.X)), int(math.Round(p.Y))).In(a.cropRect) {
			a.hoverCursor = ui.CursorMove
		} else {
			a.hoverCursor = ui.CursorCrosshair
		}
		return true
	case ui.InputPointerUp:
		if a.cropDrag != nil && ev.Button == 0 {
			if ev.Canceled {
				a.cropRect = a.cropDrag.orig
			} else {
				a.updateCropDrag(p)
			}
			a.cropDrag = nil
			a.syncDockPassThrough()
			return true
		}
	}
	return false
}

func (a *App) updateCropDrag(p doc.Point) {
	if a.cropDrag == nil || a.image == nil {
		return
	}
	maxW, maxH := a.image.Width, a.image.Height
	d := a.cropDrag
	dx := int(math.Round(p.X - d.start.X))
	dy := int(math.Round(p.Y - d.start.Y))
	r := d.orig
	switch d.handle {
	case "":
		w, h := r.Dx(), r.Dy()
		x0 := max(0, min(maxW-w, r.Min.X+dx))
		y0 := max(0, min(maxH-h, r.Min.Y+dy))
		a.cropRect = image.Rect(x0, y0, x0+w, y0+h)
	case "new":
		x0 := max(0, min(maxW, int(math.Round(d.start.X))))
		y0 := max(0, min(maxH, int(math.Round(d.start.Y))))
		x1 := max(0, min(maxW, int(math.Round(p.X))))
		y1 := max(0, min(maxH, int(math.Round(p.Y))))
		next := image.Rect(x0, y0, x1, y1).Canon()
		if next.Dx() >= minCropSide && next.Dy() >= minCropSide {
			a.cropRect = next
		}
	default:
		if d.handle == doc.HandleNW || d.handle == doc.HandleNE || d.handle == doc.HandleN {
			r.Min.Y = max(0, min(r.Max.Y-minCropSide, d.orig.Min.Y+dy))
		}
		if d.handle == doc.HandleSW || d.handle == doc.HandleSE || d.handle == doc.HandleS {
			r.Max.Y = min(maxH, max(r.Min.Y+minCropSide, d.orig.Max.Y+dy))
		}
		if d.handle == doc.HandleNW || d.handle == doc.HandleSW || d.handle == doc.HandleW {
			r.Min.X = max(0, min(r.Max.X-minCropSide, d.orig.Min.X+dx))
		}
		if d.handle == doc.HandleNE || d.handle == doc.HandleSE || d.handle == doc.HandleE {
			r.Max.X = min(maxW, max(r.Min.X+minCropSide, d.orig.Max.X+dx))
		}
		a.cropRect = r
	}
}

func (a *App) drawCropOverlay(p *ui.Painter, r ui.Rect, zoom float64, accent ui.Color) {
	cr := a.cropRect
	x := r.X + float32(float64(cr.Min.X)*zoom)
	y := r.Y + float32(float64(cr.Min.Y)*zoom)
	w := float32(float64(cr.Dx()) * zoom)
	h := float32(float64(cr.Dy()) * zoom)
	dim := ui.RGBA(0, 0, 0, .48)
	p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: max(0, y-r.Y)}, dim, 0)
	p.Fill(ui.Rect{X: r.X, Y: y + h, W: r.W, H: max(0, r.Y+r.H-y-h)}, dim, 0)
	p.Fill(ui.Rect{X: r.X, Y: y, W: max(0, x-r.X), H: h}, dim, 0)
	p.Fill(ui.Rect{X: x + w, Y: y, W: max(0, r.X+r.W-x-w), H: h}, dim, 0)

	// Rule-of-thirds guides inside the crop region.
	guide := ui.RGBA(255, 255, 255, .28)
	if w > 48 && h > 48 {
		for i := 1; i <= 2; i++ {
			gx := x + w*float32(i)/3
			gy := y + h*float32(i)/3
			p.Fill(ui.Rect{X: gx, Y: y, W: 1, H: h}, guide, 0)
			p.Fill(ui.Rect{X: x, Y: gy, W: w, H: 1}, guide, 0)
		}
	}
	p.Stroke(ui.Rect{X: x, Y: y, W: w, H: h}, accent, 0, 1.5)
	b := doc.Rect{X: float64(cr.Min.X), Y: float64(cr.Min.Y), W: float64(cr.Dx()), H: float64(cr.Dy())}
	var buf [8]handlePoint
	for _, hp := range rectHandles(b, zoom, &buf) {
		cx, cy := r.X+float32(hp.point.X), r.Y+float32(hp.point.Y)
		p.FillPath((&ui.Path{}).Circle(cx, cy, handleRadius+1.5), ui.RGBA(0, 0, 0, .18))
		circle := (&ui.Path{}).Circle(cx, cy, handleRadius)
		p.FillPath(circle, ui.RGBA(255, 255, 255, 1))
		p.StrokePath(circle, 1.5, accent)
	}
}

func (a *App) cropBar(c *ui.Context) {
	t := c.Theme()
	children := func() {
		ui.Text(c, "裁剪区域").FontSize(12).FontWeight(600).SingleLine()
		ui.Textf(c, "%d × %d px", a.cropRect.Dx(), a.cropRect.Dy()).
			FontFeatures("tnum").FontSize(12).TextColor(t.TextMuted).SingleLine()
		if brand.Glass() {
			toolbarDivider(c, "crop-div")
		} else {
			ui.Spacer(c).Grow(1).MinWidth(0)
		}
		if brand.GlassButton(c, ui.Button(c.Key("crop-reset"), "重置选区").Height(28).Padding(0, 10).Radius(7).FontSize(12)).Clicked() {
			a.resetCropRect()
		}
		if brand.GlassButton(c, ui.Button(c.Key("crop-cancel"), "取消").Height(28).Padding(0, 10).Radius(7).FontSize(12)).Clicked() {
			a.cancelCrop()
		}
		if ui.PrimaryButton(c.Key("crop-apply"), "应用裁剪").Height(28).Padding(0, 12).Radius(7).FontSize(12).Clicked() {
			a.applyCrop()
		}
	}
	if brand.Glass() {
		row := ui.Row(c.Key("crop-bar")).Label("裁剪工具栏").Height(glassSubBarHeight).
			Padding(3, 10).Gap(8).MaxWidthPercent(100).AlignItems(ui.Center).
			Radius(11).Shadow(0, 6, 16, 0, ui.RGBA(0, 0, 0, .16))
		brand.ApplyFloatingGlass(c, row, 0.14, t.Surface, t.Border)
		row.Children(children)
		return
	}
	row := ui.Row(c.Key("crop-bar")).Label("裁剪工具栏").Height(styleBarHeight).
		Padding(0, 10).Gap(8).AlignItems(ui.Center).
		FillWidth().Background(t.Surface).BorderWidth(1, 0, 0, 0).BorderColor(t.Border)
	row.Children(children)
}
