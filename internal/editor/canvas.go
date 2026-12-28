package editor

import (
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

type dragKind int

const (
	dragDraw dragKind = iota
	dragMove
	dragResize
)

// drag is a press on the canvas that has not been released yet.
type drag struct {
	kind     dragKind
	id       string
	start    doc.Point
	original doc.Annotation
	handle   doc.Handle
}

// handleRadius is the size of the selection's handles on screen, whatever
// the zoom, so they stay crisp on large images; handleGrab is how far from a
// handle's center the pointer still takes it, so small handles stay easy to grab.
const (
	handleRadius = 4.5
	handleGrab   = 8.5
)

// beginGesture opens the transaction of a drag, with a list of its own
// that the drag changes in place (see doc.History).
func (a *App) beginGesture(list []doc.Annotation) {
	a.history.Begin()
	a.history.SetTransient(slices.Clone(list))
}

// working returns the annotation being dragged, in the drag's own list.
func (a *App) working() *doc.Annotation {
	list := a.history.Present()
	if i := doc.IndexOf(list, a.drag.id); i >= 0 {
		return &list[i]
	}
	return nil
}

func (a *App) selectedAnnotation() *doc.Annotation {
	list := a.history.Present()
	if i := doc.IndexOf(list, a.selected); i >= 0 {
		return &list[i]
	}
	return nil
}

func (a *App) toImage(x, y float32, zoom float64) doc.Point {
	return doc.Point{X: float64(x) / zoom, Y: float64(y) / zoom}
}

type handlePoint struct {
	handle doc.Handle
	point  doc.Point
}

// handles writes the selection's handles in canvas DIPs into buf and returns
// the active slice (2 for arrows, 8 for boxed annotations), avoiding heap map
// allocations on every pointer move and paint frame.
func handles(an *doc.Annotation, zoom float64, buf *[8]handlePoint) []handlePoint {
	if an.Type == doc.ToolArrow {
		e := an.End()
		buf[0] = handlePoint{doc.HandleStart, doc.Point{X: an.X * zoom, Y: an.Y * zoom}}
		buf[1] = handlePoint{doc.HandleEnd, doc.Point{X: e.X * zoom, Y: e.Y * zoom}}
		return buf[:2]
	}
	return rectHandles(an.Bounds(), zoom, buf)
}

func rectHandles(b doc.Rect, zoom float64, buf *[8]handlePoint) []handlePoint {
	buf[0] = handlePoint{doc.HandleNW, doc.Point{X: b.X * zoom, Y: b.Y * zoom}}
	buf[1] = handlePoint{doc.HandleNE, doc.Point{X: (b.X + b.W) * zoom, Y: b.Y * zoom}}
	buf[2] = handlePoint{doc.HandleSW, doc.Point{X: b.X * zoom, Y: (b.Y + b.H) * zoom}}
	buf[3] = handlePoint{doc.HandleSE, doc.Point{X: (b.X + b.W) * zoom, Y: (b.Y + b.H) * zoom}}
	buf[4] = handlePoint{doc.HandleN, doc.Point{X: (b.X + b.W/2) * zoom, Y: b.Y * zoom}}
	buf[5] = handlePoint{doc.HandleS, doc.Point{X: (b.X + b.W/2) * zoom, Y: (b.Y + b.H) * zoom}}
	buf[6] = handlePoint{doc.HandleW, doc.Point{X: b.X * zoom, Y: (b.Y + b.H/2) * zoom}}
	buf[7] = handlePoint{doc.HandleE, doc.Point{X: (b.X + b.W) * zoom, Y: (b.Y + b.H/2) * zoom}}
	return buf[:]
}

// handleAt returns the selection's handle under the pointer, if any.
func (a *App) handleAt(x, y float32, zoom float64) (doc.Handle, bool) {
	sel := a.selectedAnnotation()
	if sel == nil {
		return "", false
	}
	var buf [8]handlePoint
	closest, distance := doc.Handle(""), float64(handleGrab)
	for _, hp := range handles(sel, zoom, &buf) {
		d := math.Hypot(float64(x)-hp.point.X, float64(y)-hp.point.Y)
		if d < distance || d == distance && (closest == "" || hp.handle < closest) {
			closest, distance = hp.handle, d
		}
	}
	return closest, closest != ""
}

func handleCursor(h doc.Handle) ui.Cursor {
	switch h {
	case doc.HandleNW, doc.HandleSE:
		return ui.CursorResizeNWSE
	case doc.HandleNE, doc.HandleSW:
		return ui.CursorResizeNESW
	case doc.HandleN, doc.HandleS:
		return ui.CursorResizeNS
	case doc.HandleW, doc.HandleE:
		return ui.CursorResizeEW
	}
	return ui.CursorMove
}

// stageInput handles wheel zoom (cursor-anchored), wheel scroll, trackpad
// pinch, and middle-button/empty-canvas pan across the entire editor stage.
func (a *App) stageInput(ev ui.InputEvent, maxPanX, maxPanY float64) bool {
	if a.busy {
		return false
	}
	canPan := maxPanX > 0.5 || maxPanY > 0.5
	switch ev.Kind {
	case ui.InputPointerDown:
		dragPan := a.userZoomed || maxPanX > 0.5 || math.Abs(a.panX) >= 0.5 || math.Abs(a.panY) >= 0.5
		if canPan && (ev.Button == 1 || (dragPan && ev.Button == 0 && a.tool == doc.ToolSelect && !a.cropping)) {
			a.panning = true
			a.panButton = ev.Button
			a.panStartX, a.panStartY = ev.X, ev.Y
			a.panOrigX, a.panOrigY = a.panX, a.panY
			a.syncDockPassThrough()
			return true
		}
	case ui.InputPointerMove:
		if a.panning {
			a.panX = clamp(a.panOrigX+float64(ev.X-a.panStartX), -maxPanX, maxPanX)
			a.panY = clamp(a.panOrigY+float64(ev.Y-a.panStartY), -maxPanY, maxPanY)
			return true
		}
	case ui.InputPointerUp:
		if a.panning && (ev.Button == a.panButton || ev.Canceled) {
			if ev.Canceled {
				a.panX, a.panY = a.panOrigX, a.panOrigY
			}
			a.panning = false
			a.syncDockPassThrough()
			return true
		}
	case ui.InputScroll:
		if ev.Mods&ui.Cmd != 0 && ev.DY != 0 {
			factor := 1.12
			if ev.DY > 0 {
				factor = 1 / 1.12
			}
			a.setZoomAt(a.displayZoom*factor, float64(ev.X), float64(ev.Y))
			return true
		}
		if canPan && (ev.DX != 0 || ev.DY != 0) {
			const step = 56.0
			if ev.Mods&ui.Shift != 0 && ev.DY != 0 {
				a.panX = clamp(a.panX-float64(ev.DY)*step, -maxPanX, maxPanX)
			} else {
				a.panX = clamp(a.panX-float64(ev.DX)*step, -maxPanX, maxPanX)
				a.panY = clamp(a.panY-float64(ev.DY)*step, -maxPanY, maxPanY)
			}
			return true
		}
	case ui.InputZoom:
		a.setZoomAt(a.displayZoom*float64(ev.Scale), float64(ev.X), float64(ev.Y))
		return true
	}
	return false
}

// canvasInput handles the pointer on the canvas. A press it leaves, on the
// empty image with the select tool, drags the window when the image fits, or
// pans the stage when zoomed in.
func (a *App) canvasInput(ev ui.InputEvent, zoom float64) bool {
	if a.busy {
		return true
	}
	if ev.Kind == ui.InputPointerDown && ev.Button == 1 {
		return false // Let stageInput handle middle-button pan.
	}
	if a.cropping {
		return a.cropInput(ev, zoom)
	}
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false // MyGo opens the native context menu.
		}
		if ev.Mods&ui.Alt != 0 {
			a.finishEditing()
			return false // Let DragWindow move the editor in any tool mode.
		}
		a.finishEditing()
		return a.pointerDown(ev, zoom)
	case ui.InputPointerMove:
		if a.drag != nil {
			a.dragTo(a.toImage(ev.X, ev.Y, zoom), false, ev.Mods&ui.Shift != 0)
			return true
		}
		a.hoverCursor = a.cursorAt(ev.X, ev.Y, zoom)
		return false
	case ui.InputPointerUp:
		if a.drag != nil && ev.Button == 0 {
			if ev.Canceled {
				a.history.Cancel()
				a.drag = nil
				a.syncDockPassThrough()
				if doc.IndexOf(a.history.Present(), a.selected) < 0 {
					a.selected = ""
				}
				return true
			}
			a.dragTo(a.toImage(ev.X, ev.Y, zoom), true, ev.Mods&ui.Shift != 0)
			a.finishDrag()
			return true
		}
	case ui.InputScroll, ui.InputZoom:
		return false // Bubble cleanly to stageInput for unified cursor-anchored zoom & pan.
	}
	return false
}

func (a *App) pointerDown(ev ui.InputEvent, zoom float64) bool {
	p := a.toImage(ev.X, ev.Y, zoom)
	list := a.history.Present()
	if a.tool == doc.ToolSelect {
		if h, ok := a.handleAt(ev.X, ev.Y, zoom); ok {
			sel := a.selectedAnnotation()
			a.drag = &drag{kind: dragResize, id: sel.ID, start: p, original: sel.Clone(), handle: h}
			a.beginGesture(list)
			a.syncDockPassThrough()
			return true
		}
		if i := doc.HitTest(list, p, 4/zoom); i >= 0 {
			an := list[i]
			if a.selected != an.ID {
				a.styleHidden = false
			}
			a.selected = an.ID
			if ev.Clicks >= 2 && an.Type == doc.ToolText {
				a.startEditing(an.ID)
				return true
			}
			a.drag = &drag{kind: dragMove, id: an.ID, start: p, original: an.Clone()}
			a.beginGesture(list)
			a.syncDockPassThrough()
			return true
		}
		a.selected = ""
		if a.panel == PanelStyle {
			a.panel = PanelNone
		}
		// A double click on the empty image would maximize the window.
		return ev.Clicks >= 2
	}
	if a.tool == doc.ToolMosaic {
		if !a.canMosaic() {
			return true
		}
		if a.styles[doc.ToolMosaic].Blur {
			a.ensureBlur()
		} else {
			a.ensureMosaic()
		}
	}
	an := doc.New(a.tool, p, a.styles[a.tool])
	if a.tool == doc.ToolStep {
		an.Step = doc.NextStep(list)
	}
	a.beginGesture(append(slices.Clone(list), an))
	a.drag = &drag{kind: dragDraw, id: an.ID, start: p}
	a.syncDockPassThrough()
	// Shapes stay selected to be adjusted right away. Strokes and step badges
	// are placed in runs: a selection would flash around each, and the style
	// bar would restyle the last item instead of the next.
	if a.tool.Freehand() || a.tool == doc.ToolStep {
		a.selected = ""
	} else {
		a.selected = an.ID
	}
	return true
}

func (a *App) clampImagePoint(p doc.Point) doc.Point {
	if a.image == nil || a.image.Width <= 0 || a.image.Height <= 0 {
		return p
	}
	return doc.Point{
		X: clamp(p.X, 0, float64(a.image.Width)),
		Y: clamp(p.Y, 0, float64(a.image.Height)),
	}
}

func (a *App) clampMoveDelta(orig doc.Annotation, dx, dy float64) (float64, float64) {
	if a.image == nil || a.image.Width <= 0 || a.image.Height <= 0 {
		return dx, dy
	}
	b := orig.Bounds()
	loX := math.Min(0, -b.X)
	hiX := math.Max(0, float64(a.image.Width)-(b.X+b.W))
	loY := math.Min(0, -b.Y)
	hiY := math.Max(0, float64(a.image.Height)-(b.Y+b.H))
	return clamp(dx, loX, hiX), clamp(dy, loY, hiY)
}

// snapAngle45 snaps the vector from start to end onto the nearest 45-degree
// increment while clamping the endpoint within the image bounds.
func (a *App) snapAngle45(start, end doc.Point) doc.Point {
	dx, dy := end.X-start.X, end.Y-start.Y
	if dx == 0 && dy == 0 {
		return end
	}
	dist := math.Hypot(dx, dy)
	angle := math.Round(math.Atan2(dy, dx)/(math.Pi/4)) * (math.Pi / 4)
	return a.clampImagePoint(doc.Point{
		X: start.X + dist*math.Cos(angle),
		Y: start.Y + dist*math.Sin(angle),
	})
}

func (a *App) dragTo(p doc.Point, final, constrain bool) {
	w := a.working()
	if w == nil {
		return
	}
	d := a.drag
	switch d.kind {
	case dragMove:
		dx, dy := a.clampMoveDelta(d.original, p.X-d.start.X, p.Y-d.start.Y)
		*w = d.original.Moved(dx, dy)
	case dragResize:
		cp := a.clampImagePoint(p)
		*w = d.original.Resized(d.handle, cp.X-d.start.X, cp.Y-d.start.Y)
	case dragDraw:
		cp := a.clampImagePoint(p)
		dx, dy := cp.X-d.start.X, cp.Y-d.start.Y
		switch {
		case w.Type.Freehand():
			if constrain {
				snapped := a.snapAngle45(d.start, cp)
				w.Points = []doc.Point{d.start, snapped}
				return
			}
			last := w.Points[len(w.Points)-1]
			if final {
				if last != cp {
					w.Points = append(w.Points, cp)
				}
			} else {
				minStep := math.Max(1.0, 1.5/math.Max(0.1, a.displayZoom))
				if math.Hypot(cp.X-last.X, cp.Y-last.Y) >= minStep {
					w.Points = append(w.Points, cp)
				}
			}
		case w.Type == doc.ToolArrow:
			if constrain {
				cp = a.snapAngle45(d.start, cp)
				dx, dy = cp.X-d.start.X, cp.Y-d.start.Y
			}
			w.SetEnd(cp)
			w.Width, w.Height = dx, dy
		case w.Type == doc.ToolText:
		case w.Type == doc.ToolStep:
			d := doc.StepDiameter(w.FontSize)
			w.X, w.Y = cp.X-d/2, cp.Y-d/2
		default:
			if constrain && w.Type.Boxed() {
				side := math.Max(math.Abs(dx), math.Abs(dy))
				sx, sy := 1.0, 1.0
				if dx < 0 {
					sx = -1
				}
				if dy < 0 {
					sy = -1
				}
				end := a.clampImagePoint(doc.Point{X: d.start.X + sx*side, Y: d.start.Y + sy*side})
				side = math.Min(math.Abs(end.X-d.start.X), math.Abs(end.Y-d.start.Y))
				dx, dy = sx*side, sy*side
			}
			w.Width, w.Height = dx, dy
		}
	}
}

func (a *App) finishDrag() {
	d := a.drag
	a.drag = nil
	a.syncDockPassThrough()
	list := a.history.Present()
	i := doc.IndexOf(list, d.id)
	var created *doc.Annotation
	if i >= 0 {
		if list[i].Type.Boxed() {
			list[i] = list[i].Normalized()
		}
		if d.kind == dragDraw && list[i].TooSmall() {
			a.history.SetTransient(slices.Delete(list, i, i+1))
			a.selected = ""
		} else if d.kind == dragDraw {
			created = &list[i]
		}
	}
	a.history.End()
	if created != nil && !created.Type.Freehand() && created.Type != doc.ToolStep {
		a.styleHidden = false
		a.tool = doc.ToolSelect
		a.hoverCursor = ui.CursorDefault
	}
	if created != nil && created.Type == doc.ToolText {
		a.tool = doc.ToolSelect
		a.startEditing(created.ID)
	}
}

func (a *App) cursorAt(x, y float32, zoom float64) ui.Cursor {
	if a.tool != doc.ToolSelect {
		if a.tool == doc.ToolMosaic && !a.canMosaic() {
			return ui.CursorNotAllowed
		}
		return ui.CursorCrosshair
	}
	if h, ok := a.handleAt(x, y, zoom); ok {
		return handleCursor(h)
	}
	if doc.HitTest(a.history.Present(), a.toImage(x, y, zoom), 4/zoom) >= 0 {
		return ui.CursorMove
	}
	return ui.CursorGrab
}

// startEditing edits the text annotation id in place.
func (a *App) startEditing(id string) {
	a.finishEditing()
	list := a.history.Present()
	i := doc.IndexOf(list, id)
	if i < 0 || list[i].Type != doc.ToolText {
		return
	}
	a.selected = id
	a.editingID = id
	a.editingText = list[i].TextValue()
	a.editFresh = true
	a.history.Begin()
}

// finishEditing ends the text edit, as one step of the history.
func (a *App) finishEditing() {
	if a.drag != nil {
		a.finishDrag()
	}
	if a.textEdit || a.slidingKey != "" {
		a.textEdit, a.slidingKey = false, ""
		a.history.End()
	}
	if a.editingID == "" {
		return
	}
	a.selected = a.editingID
	a.editingID = ""
	a.history.End()
}

func (a *App) setEditingText(s string) {
	list := a.history.Present()
	i := doc.IndexOf(list, a.editingID)
	if i < 0 {
		return
	}
	an := list[i].Clone()
	an.SetText(s)
	a.history.SetTransient(doc.Replace(list, i, an))
}

// canvas builds the image and its annotations at the display zoom.
func (a *App) canvas(c *ui.Context, zoom float64) ui.Element {
	w := float32(float64(a.image.Width) * zoom)
	h := float32(float64(a.image.Height) * zoom)
	list := a.history.Present()
	a.ensureMosaicFor(list)
	scene := &render.Scene{
		Image:       a.bitmap,
		Mosaic:      a.mosaic,
		Blur:        a.blur,
		Width:       a.image.Width,
		Height:      a.image.Height,
		Annotations: list,
		Hidden:      a.editingID,
		CornerRatio: a.history.ImageCornerRatio(),
		Dimmer:      &a.dimmer,
		Strokes:     &a.strokes,
	}
	box := ui.Box(c.Key("canvas")).Label("图片画布").Size(w, h).Cursor(a.hoverCursor).ContextMenu(a.contextMenu)
	if !brand.Glass() {
		if c.Theme().Dark {
			box.Shadow(0, 10, 32, 0, ui.RGBA(0, 0, 0, .44))
		} else {
			box.Shadow(0, 8, 26, 0, ui.RGBA(0, 0, 0, .12))
		}
	}
	if a.drag != nil {
		if a.drag.kind == dragResize {
			box.Cursor(handleCursor(a.drag.handle))
		} else if a.drag.kind == dragMove {
			box.Cursor(ui.CursorMove)
		}
	}
	if a.drag == nil && a.cropDrag == nil && (!a.canPan() || (!a.userZoomed && math.Abs(a.panX) < 0.5 && math.Abs(a.panY) < 0.5)) {
		box.DragWindow()
	}
	box.HandleInput(func(ev ui.InputEvent) bool { return a.canvasInput(ev, zoom) })
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		z := float32(zoom)
		p.Clip(r, 0, func() {
			p.Transform(ui.Scaling(z, z).Then(ui.Translation(r.X, r.Y)), 0, 0, func() {
				render.Draw(p, scene)
			})
			if a.cropping {
				a.drawCropOverlay(p, r, zoom, brand.Selection(p.Theme().Dark))
			} else if sel := a.selectedAnnotation(); sel != nil && a.editingID == "" {
				drawSelection(p, r, sel, zoom, brand.Selection(p.Theme().Dark))
			}
		})
	})
	box.Children(func() {
		if a.editingID != "" {
			a.textEditor(c, zoom)
		}
	})
	return box
}

func drawSelection(p *ui.Painter, r ui.Rect, an *doc.Annotation, zoom float64, accent ui.Color) {
	if an.Type != doc.ToolArrow {
		b := an.Bounds()
		outline := (&ui.Path{}).
			MoveTo(r.X+float32(b.X*zoom), r.Y+float32(b.Y*zoom)).
			LineTo(r.X+float32((b.X+b.W)*zoom), r.Y+float32(b.Y*zoom)).
			LineTo(r.X+float32((b.X+b.W)*zoom), r.Y+float32((b.Y+b.H)*zoom)).
			LineTo(r.X+float32(b.X*zoom), r.Y+float32((b.Y+b.H)*zoom)).
			Close().Cap(ui.ButtCap).Dash(0, 6, 4)
		p.StrokePath(outline, 1.5, accent)
	}
	var buf [8]handlePoint
	for _, h := range handles(an, zoom, &buf) {
		cx, cy := r.X+float32(h.point.X), r.Y+float32(h.point.Y)
		halo := (&ui.Path{}).Circle(cx, cy, handleRadius+1.5)
		p.FillPath(halo, ui.RGBA(0, 0, 0, .16))
		circle := (&ui.Path{}).Circle(cx, cy, handleRadius)
		p.FillPath(circle, ui.RGBA(255, 255, 255, 1))
		p.StrokePath(circle, 1.5, accent)
	}
}

// textEditor edits the text annotation in place, over where it shows.
func (a *App) textEditor(c *ui.Context, zoom float64) {
	list := a.history.Present()
	i := doc.IndexOf(list, a.editingID)
	if i < 0 {
		a.editingID = ""
		return
	}
	an := list[i]
	b := an.Bounds()
	z := float32(zoom)
	size := float32(an.FontSize) * z
	canvasW := float32(float64(a.image.Width) * zoom)
	canvasH := float32(float64(a.image.Height) * zoom)
	editorW := max(180*z, float32(b.W)*z+size*2)
	editorH := max(48*z, float32(b.H)*z)
	if canvasW > 0 {
		editorW = min(canvasW, editorW)
	}
	if canvasH > 0 {
		editorH = min(canvasH, editorH)
	}
	left := float32(an.X) * z
	top := float32(an.Y) * z
	if canvasW > 0 {
		left = max(float32(0), min(left, max(float32(0), canvasW-editorW)))
	}
	if canvasH > 0 {
		top = max(float32(0), min(top, max(float32(0), canvasH-editorH)))
	}
	area := ui.TextAreaBase(c.Key("text-edit"), &a.editingText).Bind(&a.annotationText).Label("编辑标注文字").
		Absolute().Left(left).Top(top).
		Width(editorW).
		MinHeight(editorH).
		FontSize(size).FontWeight(600).LineHeight(doc.LineHeight).
		TextColor(render.Color(an.Color, an.Opacity)).
		Background(ui.RGBA(255, 255, 255, 0.12)).
		Border(1, c.Theme().Accent).
		AutoFocus()
	if render.TextFont != "" {
		area.Font(render.TextFont)
	}
	if a.editFresh {
		a.editFresh = false
		area.SetTextSelection(0, len([]rune(a.editingText)))
	}
	if area.Changed() {
		a.setEditingText(a.editingText)
	}
	if area.Shortcut(0, ui.KeyEscape) || area.Shortcut(ui.Cmd, ui.KeyEnter) || !area.Focused() {
		a.finishEditing()
	}
}
