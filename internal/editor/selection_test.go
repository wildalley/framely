package editor

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/doc"
)

func TestDrawingShapesImmediatelyAllowsMoveAndResize(t *testing.T) {
	for _, zoom := range []float64{0.25, 1, 2} {
		a := New(config.Default())
		a.tool = doc.ToolRectangle
		gesture := func(from, to doc.Point) {
			a.canvasInput(ui.InputEvent{Kind: ui.InputPointerDown, X: float32(from.X * zoom), Y: float32(from.Y * zoom)}, zoom)
			a.canvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: float32(to.X * zoom), Y: float32(to.Y * zoom)}, zoom)
			a.canvasInput(ui.InputEvent{Kind: ui.InputPointerUp, X: float32(to.X * zoom), Y: float32(to.Y * zoom)}, zoom)
		}
		gesture(doc.Point{X: 20, Y: 30}, doc.Point{X: 220, Y: 230})
		if a.tool != doc.ToolSelect || a.selectedAnnotation() == nil {
			t.Fatal("new rectangle requires an explicit select-tool click")
		}
		gesture(doc.Point{X: 120, Y: 130}, doc.Point{X: 130, Y: 145})
		an := a.history.Present()[0]
		if len(a.history.Present()) != 1 || an.X != 30 || an.Y != 45 {
			t.Fatalf("zoom=%g move created another shape: %+v", zoom, an)
		}
		gesture(doc.Point{X: 230, Y: 245}, doc.Point{X: 250, Y: 265})
		an = a.history.Present()[0]
		if an.Width != 220 || an.Height != 220 {
			t.Fatalf("zoom=%g immediate resize: %+v", zoom, an)
		}
		a.undo()
		if a.history.Present()[0].Width != 200 {
			t.Fatal("resize did not undo separately")
		}
		a.undo()
		if a.history.Present()[0].X != 20 {
			t.Fatal("move did not undo separately")
		}
		a.undo()
		if len(a.history.Present()) != 0 {
			t.Fatal("draw did not undo")
		}
		a.release()
	}
}

func TestFreehandStillSupportsConsecutiveStrokes(t *testing.T) {
	for _, tool := range []doc.Tool{doc.ToolPen, doc.ToolHighlighter} {
		a := New(config.Default())
		a.tool = tool
		for _, y := range []float32{20, 50} {
			a.canvasInput(ui.InputEvent{Kind: ui.InputPointerDown, X: 20, Y: y}, 1)
			a.canvasInput(ui.InputEvent{Kind: ui.InputPointerUp, X: 100, Y: y}, 1)
		}
		if a.tool != tool || a.selected != "" || len(a.history.Present()) != 2 {
			t.Fatal("freehand stopped continuous drawing")
		}
		a.release()
	}
}

func TestImageAndRectangleCornerControlsHaveIndependentUndo(t *testing.T) {
	a := New(config.Default())
	defer a.release()
	rect := doc.New(doc.ToolRectangle, doc.Point{X: 20, Y: 20}, doc.DefaultStyle(doc.ToolRectangle))
	rect.Width, rect.Height = 200, 100
	a.history.Reset([]doc.Annotation{rect})
	a.selected = rect.ID
	tt := ui.NewTester(func(c *ui.Context) { a.appearancePanel(c, a.activeStyle(), styleHeight) }, 300, 340)
	if err := tt.Click("矩形圆角 50%"); err != nil {
		t.Fatal(err)
	}
	if got := a.history.Present()[0].CornerRadius(); got != 25 {
		t.Fatal(got)
	}
	if err := tt.Click("截图"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("截图圆角 100%"); err != nil {
		t.Fatal(err)
	}
	if a.history.ImageCornerRatio() != 1 || a.history.Present()[0].CornerRadius() != 25 {
		t.Fatal("image and annotation styles were mixed")
	}
	a.undo()
	if a.history.ImageCornerRatio() != 0 || a.history.Present()[0].CornerRadius() != 25 {
		t.Fatal("undo image corner style modified the annotation")
	}
	a.undo()
	if a.history.Present()[0].CornerRadius() != 5 {
		t.Fatal("rectangle corner change was not undoable")
	}
	a.redo()
	a.redo()
	if a.history.ImageCornerRatio() != 1 || a.history.Present()[0].CornerRadius() != 25 {
		t.Fatal("corner redo lost changes")
	}
}

func TestScreenshotCornerControlsAreAvailableWithoutAnAnnotation(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a := New(config.Default())
		a.image = &doc.Image{Width: 500, Height: 300}
		tt := ui.NewTester(a.view, 420, 500)
		tt.SetDark(dark)
		if err := tt.Click("样式"); err != nil {
			t.Fatal(err)
		}
		r, ok := tt.Find("截图圆角 50%")
		if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > 420.5 || r.Y+r.H > 500.5 {
			t.Fatalf("dark=%v image corner control is hidden: %+v", dark, r)
		}
		if err := tt.Click("截图圆角 50%"); err != nil {
			t.Fatal(err)
		}
		if a.history.ImageCornerRatio() != .5 {
			t.Fatal("image style required a selected annotation")
		}
		a.release()
	}
}

func TestDragEnablesDockPassThroughAndClampsToImageBounds(t *testing.T) {
	a := New(config.Default())
	defer a.release()
	a.image = &doc.Image{Width: 400, Height: 300}
	a.tool = doc.ToolRectangle

	// Draw past the bottom edge: pass-through is enabled during the drag and
	// the shape stops flush at the image bottom instead of overflowing.
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerDown, X: 50, Y: 200}, 1)
	if !a.dockPassThrough {
		t.Fatal("expected dock pass-through while drawing an annotation")
	}
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 180, Y: 360}, 1)
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerUp, X: 180, Y: 360}, 1)
	if a.dockPassThrough {
		t.Fatal("expected dock pass-through to clear after drawing completes")
	}
	an := a.history.Present()[0]
	if an.Y != 200 || an.Height != 100 {
		t.Fatalf("expected drawn rectangle clamped to bottom edge 300, got Y=%g H=%g", an.Y, an.Height)
	}

	// Move the rectangle down past the bottom edge: it stays pinned flush at the
	// bottom (Y=200..300) and never bounces back to the top.
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerDown, X: 100, Y: 250}, 1)
	if !a.dockPassThrough {
		t.Fatal("expected dock pass-through while moving an annotation")
	}
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 100, Y: 420}, 1)
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerUp, X: 100, Y: 420}, 1)
	if a.dockPassThrough {
		t.Fatal("expected dock pass-through to clear after move")
	}
	an = a.history.Present()[0]
	if b := an.Bounds(); b.Y != 200 || b.Y+b.H != 300 {
		t.Fatalf("expected moved rectangle flush at bottom edge, got %+v", b)
	}

	// Canceled drag also clears dock pass-through.
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerDown, X: 100, Y: 250}, 1)
	if !a.dockPassThrough {
		t.Fatal("expected dock pass-through on drag start")
	}
	a.canvasInput(ui.InputEvent{Kind: ui.InputPointerUp, X: 100, Y: 260, Canceled: true}, 1)
	if a.dockPassThrough {
		t.Fatal("expected dock pass-through to clear on canceled drag")
	}

	// Crop drag toggles dock pass-through too.
	a.pixels = image.NewRGBA(image.Rect(0, 0, 400, 300))
	a.startCrop()
	a.cropInput(ui.InputEvent{Kind: ui.InputPointerDown, X: 200, Y: 150}, 1)
	if !a.dockPassThrough {
		t.Fatal("expected dock pass-through while dragging crop box")
	}
	a.cropInput(ui.InputEvent{Kind: ui.InputPointerUp, X: 210, Y: 160}, 1)
	if a.dockPassThrough {
		t.Fatal("expected dock pass-through to clear after crop drag")
	}
	a.cancelCrop()
}

func TestTrimMemoryDropsPixelsWithoutBreakingRedraw(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	picture, err := PictureFromPixels(pixels, "trim test")
	if err != nil {
		t.Fatal(err)
	}
	defer picture.Close()

	a := New(config.Default())
	defer a.release()
	a.loadPicture(picture, nil)

	tt := ui.NewTester(a.view, 480, 360)
	_ = tt.Image()
	a.TrimMemory()
	_ = tt.Image()
}
