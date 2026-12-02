package editor

import (
	"image"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/config"
)

func TestLongScreenshotCanZoomPastFitAndPanWithWheel(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 1200, 3000))
	pic, err := PictureFromPixels(pixels, "long-zoom")
	if err != nil {
		t.Fatal(err)
	}
	defer pic.Close()
	a := New(config.Default())
	defer a.release()
	a.loadPicture(pic, nil)

	tt := ui.NewTester(a.view, 900, 640)
	// Initially in fit mode, displayZoom fits the 3000px height into the ~580px stage.
	if a.displayZoom >= 0.3 {
		t.Fatalf("initial fit zoom = %g, expected < 0.3", a.displayZoom)
	}
	// Clicking zoom-in or setting 100% must actually zoom past fit!
	a.setZoom(1.0)
	tt.Frame()
	if math.Abs(a.displayZoom-1.0) > 0.01 {
		t.Fatalf("100%% zoom was clamped to %g", a.displayZoom)
	}
	if !a.canPan() {
		t.Fatal("zoomed long screenshot should be pannable")
	}
	// Plain mouse wheel scrolls vertically through the tall screenshot.
	beforeY := a.panY
	tt.Wheel(450, 300, 0, 2)
	if a.panY >= beforeY {
		t.Fatalf("wheel down did not scroll panY: before=%g after=%g", beforeY, a.panY)
	}
	// Zoom in further to 200% and verify zoomIn / zoomOut snap cleanly through 100%.
	a.setZoom(0.85)
	tt.Frame()
	a.zoomIn()
	if a.zoom != 1.0 {
		t.Fatalf("zoomIn from 0.85 = %g, want 1.0 snap", a.zoom)
	}
	a.zoomIn()
	if a.zoom <= 1.2 {
		t.Fatalf("zoomIn from 1.0 = %g, want > 1.2", a.zoom)
	}
	// Fit to screen resets userZoomed and pan.
	a.zoomToScreen()
	tt.Frame()
	if a.userZoomed || a.panX != 0 || a.panY != 0 || a.displayZoom >= 0.3 {
		t.Fatalf("zoomToScreen did not reset: userZoomed=%v pan=(%g,%g) z=%g", a.userZoomed, a.panX, a.panY, a.displayZoom)
	}
}
