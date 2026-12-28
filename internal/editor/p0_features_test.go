package editor

import (
	"image"
	"math"
	"testing"

	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

func TestShiftConstrainedDrawing(t *testing.T) {
	a := New(config.Default())
	a.image = &doc.Image{Width: 400, Height: 300}

	// Rectangle with Shift -> square.
	a.tool = doc.ToolRectangle
	an := doc.New(doc.ToolRectangle, doc.Point{X: 50, Y: 50}, a.styles[doc.ToolRectangle])
	a.beginGesture([]doc.Annotation{an})
	a.drag = &drag{kind: dragDraw, id: an.ID, start: doc.Point{X: 50, Y: 50}}
	a.dragTo(doc.Point{X: 150, Y: 90}, true, true)
	w := a.working()
	if math.Abs(w.Width-100) > 1e-6 || math.Abs(w.Height-100) > 1e-6 {
		t.Fatalf("constrained rect = (%v, %v), want (100, 100)", w.Width, w.Height)
	}
	a.finishDrag()

	// Arrow with Shift -> snaps to nearest 45-degree increment (here 0 deg).
	a.tool = doc.ToolArrow
	arr := doc.New(doc.ToolArrow, doc.Point{X: 50, Y: 100}, a.styles[doc.ToolArrow])
	a.beginGesture([]doc.Annotation{arr})
	a.drag = &drag{kind: dragDraw, id: arr.ID, start: doc.Point{X: 50, Y: 100}}
	a.dragTo(doc.Point{X: 150, Y: 112}, true, true)
	w = a.working()
	if math.Abs(w.End().Y-100) > 1e-6 || w.End().X <= 140 {
		t.Fatalf("constrained arrow end = %+v, want horizontal snapped to y=100", w.End())
	}
	a.finishDrag()

	// Pen with Shift -> 2-point straight snapped line.
	a.tool = doc.ToolPen
	pen := doc.New(doc.ToolPen, doc.Point{X: 20, Y: 20}, a.styles[doc.ToolPen])
	a.beginGesture([]doc.Annotation{pen})
	a.drag = &drag{kind: dragDraw, id: pen.ID, start: doc.Point{X: 20, Y: 20}}
	a.dragTo(doc.Point{X: 120, Y: 110}, true, true)
	w = a.working()
	if len(w.Points) != 2 {
		t.Fatalf("constrained pen points = %d, want 2", len(w.Points))
	}
	dx := w.Points[1].X - w.Points[0].X
	dy := w.Points[1].Y - w.Points[0].Y
	if math.Abs(dx-dy) > 1e-6 {
		t.Fatalf("constrained pen diagonal = (%v, %v), want 45-deg equal dx/dy", dx, dy)
	}
	a.finishDrag()
}

func TestEditorPrefsPersistence(t *testing.T) {
	a := New(config.Default())
	var saved config.EditorPrefs
	called := 0
	a.OnEditorPrefs = func(p config.EditorPrefs) {
		saved = p
		called++
	}
	a.tool = doc.ToolText
	a.changeStyle(func(s *doc.Style) {
		s.Color = "#2383e2"
		s.FontSize = 36
		s.TextBackdrop = true
	}, false)
	a.exportFormat = render.WebP
	a.exportQuality = 0.80
	a.beautify.Preset = render.BeautifySlate
	a.beautify.Padding = 48
	a.beautify.Radius = 20
	a.beautify.Shadow = false
	a.persistEditorPrefs()

	if called < 2 {
		t.Fatalf("OnEditorPrefs called %d times, want >= 2", called)
	}

	cfg := config.Default()
	cfg.Editor = saved
	b := New(cfg)
	gotText := b.styles[doc.ToolText]
	if gotText.Color != "#2383e2" || gotText.FontSize != 36 || !gotText.TextBackdrop {
		t.Fatalf("restored text style = %+v", gotText)
	}
	if b.exportFormat != render.WebP || math.Abs(b.exportQuality-0.80) > 1e-6 {
		t.Fatalf("restored export = (%q, %v)", b.exportFormat, b.exportQuality)
	}
	if b.beautify.Preset != render.BeautifySlate || b.beautify.Padding != 48 || b.beautify.Radius != 20 || b.beautify.Shadow {
		t.Fatalf("restored beautify = %+v", b.beautify)
	}
}

func TestHandlesStackSlice(t *testing.T) {
	var buf [8]handlePoint
	arr := doc.New(doc.ToolArrow, doc.Point{X: 10, Y: 20}, doc.DefaultStyle(doc.ToolArrow))
	arr.SetEnd(doc.Point{X: 80, Y: 90})
	if got := handles(&arr, 1, &buf); len(got) != 2 {
		t.Fatalf("arrow handles = %d, want 2", len(got))
	}
	rect := doc.New(doc.ToolRectangle, doc.Point{X: 10, Y: 20}, doc.DefaultStyle(doc.ToolRectangle))
	rect.Width, rect.Height = 100, 60
	if got := handles(&rect, 1, &buf); len(got) != 8 {
		t.Fatalf("rect handles = %d, want 8", len(got))
	}
}

func TestOCRCacheMatches(t *testing.T) {
	px := image.NewRGBA(image.Rect(0, 0, 10, 10))
	an := doc.New(doc.ToolRectangle, doc.Point{X: 1, Y: 1}, doc.DefaultStyle(doc.ToolRectangle))
	cache := &editorOCRCache{
		pixels:      px,
		cornerRatio: 0.1,
		annotations: []doc.Annotation{an},
	}
	if !cache.matches(px, 0.1, []doc.Annotation{an.Clone()}) {
		t.Fatal("expected cache hit for identical state")
	}
	if cache.matches(px, 0.2, []doc.Annotation{an.Clone()}) {
		t.Fatal("expected cache miss on cornerRatio change")
	}
	if cache.matches(image.NewRGBA(image.Rect(0, 0, 10, 10)), 0.1, []doc.Annotation{an.Clone()}) {
		t.Fatal("expected cache miss on different pixels pointer")
	}
}
