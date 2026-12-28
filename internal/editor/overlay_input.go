package editor

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/doc"
)

const pickHandle = 4.5 // half the side of a resize handle, in DIPs

// pickHandles are the corners then the edges' middles: top-left, top-right,
// bottom-right, bottom-left, top, right, bottom, left.
func pickHandles(r doc.Rect) [8]doc.Point {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	return [8]doc.Point{
		{X: r.X, Y: r.Y}, {X: r.X + r.W, Y: r.Y}, {X: r.X + r.W, Y: r.Y + r.H}, {X: r.X, Y: r.Y + r.H},
		{X: cx, Y: r.Y}, {X: r.X + r.W, Y: cy}, {X: cx, Y: r.Y + r.H}, {X: r.X, Y: cy},
	}
}

func pickHandleAt(r doc.Rect, p doc.Point) int {
	for i, h := range pickHandles(r) {
		if math.Abs(p.X-h.X) <= pickHandle+4.5 && math.Abs(p.Y-h.Y) <= pickHandle+4.5 {
			return i
		}
	}
	return -1
}

func pickHandleCursor(i int) ui.Cursor {
	switch i {
	case 0, 2:
		return ui.CursorResizeNWSE
	case 1, 3:
		return ui.CursorResizeNESW
	case 4, 6:
		return ui.CursorResizeNS
	default:
		return ui.CursorResizeEW
	}
}

// resize moves the edges handle i holds to p, keeping the region inside
// w×h and the right way round.
func resizeRegion(r doc.Rect, i int, p doc.Point) doc.Rect {
	left, top, right, bottom := r.X, r.Y, r.X+r.W, r.Y+r.H
	switch i {
	case 0:
		left, top = p.X, p.Y
	case 1:
		right, top = p.X, p.Y
	case 2:
		right, bottom = p.X, p.Y
	case 3:
		left, bottom = p.X, p.Y
	case 4:
		top = p.Y
	case 5:
		right = p.X
	case 6:
		bottom = p.Y
	case 7:
		left = p.X
	}
	return doc.Rect{X: math.Min(left, right), Y: math.Min(top, bottom), W: math.Abs(right - left), H: math.Abs(bottom - top)}
}

func moveRegion(r doc.Rect, dx, dy, w, h float64) doc.Rect {
	r.X = clamp(r.X+dx, 0, w-r.W)
	r.Y = clamp(r.Y+dy, 0, h-r.H)
	return r
}

func (s *pick) startAdjusting(v *pickView, r doc.Rect) {
	s.active, s.sel, s.adjusting, s.dragging, s.snapShown = v, r, true, false, false
}

func (s *pick) updateSnap(v *pickView, p doc.Point, force bool) {
	if !s.snapReady || s.opts.Color || s.dragging || s.adjusting || v == nil {
		return
	}
	idx := v.snapIdx.Load()
	if idx == nil {
		return
	}
	now := time.Now()
	if !force && s.snapShown && s.hover == v {
		if math.Hypot(p.X-s.snapPointer.X, p.Y-s.snapPointer.Y) < 4 {
			return
		}
		if now.Sub(s.snapLastQuery) < 16*time.Millisecond {
			return
		}
	}
	s.snapPointer = p
	s.snapLastQuery = now
	cands := idx.Candidates(p.X, p.Y, s.full, s.opts.Minimum)
	s.snapCands = cands
	if len(cands) == 0 {
		s.snapShown = false
		s.snapIndexPos = 0
		return
	}
	s.snapIndexPos = 0
	s.snap = cands[0]
	s.snapShown = true
}

func (s *pick) cycleSnap(delta int, wrap bool) bool {
	if !s.snapShown || len(s.snapCands) <= 1 {
		return false
	}
	n := len(s.snapCands)
	next := s.snapIndexPos + delta
	if wrap {
		next = ((next % n) + n) % n
	} else {
		next = clampInt(next, 0, n-1)
	}
	if next == s.snapIndexPos {
		return true
	}
	s.snapIndexPos = next
	s.snap = s.snapCands[next]
	return true
}

// confirm ends the picking with the region v shows, or with the whole
// display when nothing is drawn.
func (s *pick) confirm(v *pickView, choice Pick, w, h float64) {
	r, ok := s.shown(v)
	if !ok {
		r = doc.Rect{W: w, H: h}
	}
	s.finish(v, &r, choice)
}

// redrawOthers repaints the other displays' overlays: a display draws
// only on its own events, so the magnifier or a region it showed would
// stay there after the pointer or the region moved to another display.
func (s *pick) redrawOthers(v *pickView) {
	for _, o := range s.views {
		if o != v && o.win != nil {
			o.win.Invalidate()
		}
	}
}

func (s *pick) input(v *pickView, ev ui.InputEvent, w, h float64) bool {
	if s.copying {
		if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
			s.cancel()
		}
		return true
	}
	if (ev.Kind == ui.InputPointerMove && s.hover != nil && s.hover != v) || ev.Kind == ui.InputPointerDown {
		s.redrawOthers(v)
	}
	if s.opts.Color {
		return s.colorInput(v, ev, w, h)
	}
	switch ev.Kind {
	case ui.InputKeyDown:
		return s.key(v, ev, w, h)
	case ui.InputKeyUp:
		if ev.Key == ui.KeySpace {
			s.space = false
			return true
		}
	case ui.InputPointerDown:
		p := doc.Point{X: clamp(float64(ev.X), 0, w), Y: clamp(float64(ev.Y), 0, h)}
		s.pointer, s.hover = p, v
		if ev.Button == 1 {
			if s.adjusting {
				s.adjusting, s.active = false, nil // Draw it again.
				s.updateSnap(v, p, true)
			} else {
				s.cancel()
			}
			return true
		}
		if ev.Button != 0 {
			return false
		}
		if v.win != nil {
			v.win.Focus()
		}
		if s.adjusting && s.active == v {
			if ev.Clicks >= 2 && s.sel.Contains(p) {
				s.finish(v, &s.sel, Pick{Action: PickPin})
				return true
			}
			if i := pickHandleAt(s.sel, p); i >= 0 {
				s.dragging, s.drag, s.handle, s.last = true, dragResizeRegion, i, p
				return true
			}
			if s.sel.Contains(p) {
				s.dragging, s.drag, s.last = true, dragMoveRegion, p
				return true
			}
		}
		s.active, s.dragging, s.drag, s.adjusting = v, true, dragCreate, false
		s.origin, s.corner, s.last = p, p, p
		return true
	case ui.InputPointerMove:
		p := doc.Point{X: clamp(float64(ev.X), 0, w), Y: clamp(float64(ev.Y), 0, h)}
		movedView := s.hover != v
		s.pointer, s.hover = p, v
		altHeld := ev.Mods&ui.Alt != 0
		if !s.dragging || s.active != v {
			if altHeld {
				s.snapShown = false
			} else {
				s.updateSnap(v, p, movedView || !s.snapShown)
			}
			return true // Redraw the magnifier and auto-snap highlight.
		}
		switch s.drag {
		case dragCreate:
			if s.space {
				// Move both corners, stopping at the edges so the region
				// keeps its size.
				dx := clamp(p.X-s.last.X, -math.Min(s.origin.X, s.corner.X), w-math.Max(s.origin.X, s.corner.X))
				dy := clamp(p.Y-s.last.Y, -math.Min(s.origin.Y, s.corner.Y), h-math.Max(s.origin.Y, s.corner.Y))
				s.origin.X, s.origin.Y = s.origin.X+dx, s.origin.Y+dy
				s.corner.X, s.corner.Y = s.corner.X+dx, s.corner.Y+dy
			} else {
				s.corner = p
			}
		case dragMoveRegion:
			s.sel = moveRegion(s.sel, p.X-s.last.X, p.Y-s.last.Y, w, h)
		case dragResizeRegion:
			target := p
			if !altHeld {
				if idx := v.snapIdx.Load(); idx != nil {
					const snapRadius = 5.0
					switch s.handle {
					case 0, 1, 2, 3:
						target.X = idx.SnapX(target.X, s.sel.Y, s.sel.Y+s.sel.H, snapRadius, s.full)
						target.Y = idx.SnapY(target.Y, s.sel.X, s.sel.X+s.sel.W, snapRadius, s.full)
					case 4, 6:
						target.Y = idx.SnapY(target.Y, s.sel.X, s.sel.X+s.sel.W, snapRadius, s.full)
					case 5, 7:
						target.X = idx.SnapX(target.X, s.sel.Y, s.sel.Y+s.sel.H, snapRadius, s.full)
					}
				}
			}
			s.sel = resizeRegion(s.sel, s.handle, target)
		}
		s.last = p
		return true
	case ui.InputScroll:
		if !s.dragging && !s.adjusting && s.snapShown && len(s.snapCands) > 1 {
			if ev.DY > 0 {
				return s.cycleSnap(+1, false)
			}
			if ev.DY < 0 {
				return s.cycleSnap(-1, false)
			}
		}
		return false
	case ui.InputPointerUp:
		if !s.dragging || s.active != v || ev.Button != 0 {
			return false
		}
		if ev.Canceled {
			s.dragging, s.space = false, false
			if s.drag == dragCreate {
				s.active = nil
			}
			return true
		}
		s.dragging = false
		if s.drag != dragCreate {
			if s.sel.W < minRegion || s.sel.H < minRegion {
				s.adjusting, s.active = false, nil
			}
			return true
		}
		if !s.space {
			s.corner = doc.Point{X: clamp(float64(ev.X), 0, w), Y: clamp(float64(ev.Y), 0, h)}
		}
		r := s.rect()
		if r.W < minRegion || r.H < minRegion {
			if r.W < minRegion && r.H < minRegion && s.snapShown && s.hover == v && s.snap.W >= minRegion && s.snap.H >= minRegion {
				snapRect := s.snap
				if s.opts.Actions {
					s.startAdjusting(v, snapRect)
				} else {
					s.finish(v, &snapRect, Pick{})
				}
				return true
			}
			s.active = nil
			return true
		}
		if s.opts.Actions {
			s.startAdjusting(v, r)
			return true
		}
		s.finish(v, &r, Pick{})
		return true
	}
	return false
}

func (s *pick) key(v *pickView, ev ui.InputEvent, w, h float64) bool {
	switch ev.Key {
	case ui.KeyEscape:
		s.cancel()
	case ui.KeyTab:
		if !s.dragging && !s.adjusting && s.snapShown && len(s.snapCands) > 1 {
			delta := 1
			if ev.Mods&ui.Shift != 0 {
				delta = -1
			}
			return s.cycleSnap(delta, true)
		}
		return false
	case ui.KeyEnter:
		if !s.opts.Actions {
			if !s.dragging && !s.adjusting && s.snapShown && s.hover == v {
				snapRect := s.snap
				s.finish(v, &snapRect, Pick{})
			} else {
				s.confirm(v, Pick{}, w, h)
			}
		} else if r, ok := s.shown(v); ok {
			s.finish(v, &r, Pick{Action: PickCopy})
		} else if s.snapShown && s.hover == v {
			s.startAdjusting(v, s.snap)
		} else {
			s.startAdjusting(v, doc.Rect{W: w, H: h})
		}
	case ui.KeySpace:
		s.space = true
	case ui.KeyR:
		display, r, ok := recallPick()
		if !ok || display != v.display.Bounds || s.dragging {
			return false
		}
		if !s.opts.Actions {
			s.finish(v, &r, Pick{})
		} else {
			s.startAdjusting(v, r)
		}
	case ui.KeyC:
		if s.hover != v {
			return false
		}
		if ev.Mods&ui.Shift != 0 {
			s.colorFormat = (s.colorFormat + 1) % colorFormatCount
			return true
		}
		s.copyColor(v, w, h)
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown:
		if !s.adjusting || s.active != v || s.dragging {
			return false
		}
		step := 1.0
		if ev.Mods&ui.Shift != 0 {
			step = 10
		}
		if ev.Mods&ui.Cmd != 0 {
			switch ev.Key {
			case ui.KeyLeft:
				s.sel.W = max(minRegion, s.sel.W-step)
			case ui.KeyRight:
				s.sel.W = min(w-s.sel.X, s.sel.W+step)
			case ui.KeyUp:
				s.sel.H = max(minRegion, s.sel.H-step)
			case ui.KeyDown:
				s.sel.H = min(h-s.sel.Y, s.sel.H+step)
			}
			return true
		}
		dx, dy := 0.0, 0.0
		switch ev.Key {
		case ui.KeyLeft:
			dx = -step
		case ui.KeyRight:
			dx = step
		case ui.KeyUp:
			dy = -step
		case ui.KeyDown:
			dy = step
		}
		s.sel = moveRegion(s.sel, dx, dy, w, h)
	default:
		return false
	}
	return true
}

// colorInput is the color picker's: the pointer moves the magnifier, a
// click or C copies the color under it, a right click or Esc cancels.
func (s *pick) colorInput(v *pickView, ev ui.InputEvent, w, h float64) bool {
	switch ev.Kind {
	case ui.InputPointerMove, ui.InputPointerDown:
		s.pointer, s.hover = doc.Point{X: clamp(float64(ev.X), 0, w), Y: clamp(float64(ev.Y), 0, h)}, v
		if ev.Kind == ui.InputPointerMove {
			return true
		}
		if ev.Button == 0 {
			s.copyColor(v, w, h)
		} else {
			s.cancel()
		}
		return true
	case ui.InputKeyDown:
		switch ev.Key {
		case ui.KeyEscape:
			s.cancel()
		case ui.KeyTab:
			s.colorFormat = (s.colorFormat + 1) % colorFormatCount
		case ui.KeyC, ui.KeyEnter:
			s.copyColor(v, w, h)
		default:
			return false
		}
		return true
	}
	return false
}

type colorFormat int

const (
	colorFormatHex colorFormat = iota
	colorFormatRGB
	colorFormatHSL
	colorFormatCount
)

// formatPickedColor formats an RGB pixel in HEX, RGB, or HSL notation.
func formatPickedColor(c color.RGBA, format colorFormat) string {
	switch format {
	case colorFormatRGB:
		return fmt.Sprintf("rgb(%d, %d, %d)", c.R, c.G, c.B)
	case colorFormatHSL:
		h, s, l := rgbToHSL(c.R, c.G, c.B)
		return fmt.Sprintf("hsl(%d, %d%%, %d%%)", h, s, l)
	default:
		return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
	}
}

func rgbToHSL(r8, g8, b8 uint8) (int, int, int) {
	r, g, b := float64(r8)/255, float64(g8)/255, float64(b8)/255
	maxC := math.Max(r, math.Max(g, b))
	minC := math.Min(r, math.Min(g, b))
	l := (maxC + minC) / 2
	d := maxC - minC
	var h, s float64
	if d > 0 {
		s = d / (1 - math.Abs(2*l-1))
		switch maxC {
		case r:
			h = math.Mod((g-b)/d, 6)
		case g:
			h = (b-r)/d + 2
		default:
			h = (r-g)/d + 4
		}
		h *= 60
		if h < 0 {
			h += 360
		}
	}
	return int(math.Round(h)) % 360, int(math.Round(s * 100)), int(math.Round(l * 100))
}

// copyColor puts the color under the pointer on the clipboard in the active
// color format and closes the picker.
func (s *pick) copyColor(v *pickView, w, h float64) {
	if s.hover != v {
		return
	}
	if _, formatted, ok := s.formattedColorAt(v, s.pointer, w, h); ok {
		writeColor(formatted)
		s.cancel()
	}
}

// writeColor puts a picked color on the clipboard; tests replace it, as
// the clipboard needs the running app.
var writeColor = func(hex string) { mygo.Clipboard.WriteText(hex) }

// pixelAt is the source pixel under p on v.
func (s *pick) pixelAt(v *pickView, p doc.Point, w, h float64) (image.Point, bool) {
	if s.full == nil || w <= 0 || h <= 0 {
		return image.Point{}, false
	}
	x := v.crop.Min.X + int(math.Floor(p.X*float64(v.crop.Dx())/w))
	y := v.crop.Min.Y + int(math.Floor(p.Y*float64(v.crop.Dy())/h))
	pt := image.Pt(min(x, v.crop.Max.X-1), min(y, v.crop.Max.Y-1))
	return pt, pt.In(s.full.Bounds())
}

func (s *pick) colorAt(v *pickView, p doc.Point, w, h float64) (string, bool) {
	hex, _, ok := s.formattedColorAt(v, p, w, h)
	return hex, ok
}

func (s *pick) formattedColorAt(v *pickView, p doc.Point, w, h float64) (hex, formatted string, ok bool) {
	pt, ok := s.pixelAt(v, p, w, h)
	if !ok {
		return "", "", false
	}
	c := s.full.RGBAAt(pt.X, pt.Y)
	return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B), formatPickedColor(c, s.colorFormat), true
}
