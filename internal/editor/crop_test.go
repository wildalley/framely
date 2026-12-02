package editor

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/doc"
)

func TestEditorCropShiftsAnnotationsAndSupportsUndo(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := range 300 {
		for x := range 400 {
			pixels.SetRGBA(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 90, A: 255})
		}
	}
	pic, err := PictureFromPixels(pixels, "crop-test")
	if err != nil {
		t.Fatal(err)
	}
	defer pic.Close()
	a := New(config.Default())
	defer a.release()
	a.loadPicture(pic, nil)

	inside := doc.New(doc.ToolRectangle, doc.Point{X: 120, Y: 90}, doc.DefaultStyle(doc.ToolRectangle))
	inside.Width, inside.Height = 80, 60
	outside := doc.New(doc.ToolRectangle, doc.Point{X: 5, Y: 5}, doc.DefaultStyle(doc.ToolRectangle))
	outside.Width, outside.Height = 20, 20
	a.history.Reset([]doc.Annotation{inside, outside})

	tt := ui.NewTester(a.view, 900, 640)
	// Start crop via C shortcut.
	tt.Key(0, ui.KeyC)
	if !a.cropping {
		t.Fatal("C did not enter crop mode")
	}
	// Cancel via Esc keeps the original dimensions.
	tt.Key(0, ui.KeyEscape)
	if a.cropping || a.image.Width != 400 || a.image.Height != 300 {
		t.Fatalf("Esc did not cleanly cancel crop: cropping=%v size=%dx%d", a.cropping, a.image.Width, a.image.Height)
	}

	// Re-enter crop, set exact box [100..300, 50..200], and apply via button.
	a.startCrop()
	a.cropRect = image.Rect(100, 50, 300, 200)
	tt.Frame()
	if err := tt.Click("应用裁剪"); err != nil {
		t.Fatal(err)
	}
	if a.cropping || a.image.Width != 200 || a.image.Height != 150 {
		t.Fatalf("cropped size = %dx%d, want 200x150", a.image.Width, a.image.Height)
	}
	if got := a.pixels.RGBAAt(0, 0); got != (color.RGBA{R: 100, G: 50, B: 90, A: 255}) {
		t.Fatalf("top-left cropped pixel = %+v, want {100 50 90 255}", got)
	}
	list := a.history.Present()
	if len(list) != 1 || list[0].ID != inside.ID || list[0].X != 20 || list[0].Y != 40 {
		t.Fatalf("annotations after crop = %+v", list)
	}

	// Ctrl+Z restores the pre-crop image and both annotations.
	tt.Key(ui.Cmd, ui.KeyZ)
	if a.image.Width != 400 || a.image.Height != 300 || len(a.history.Present()) != 2 {
		t.Fatalf("undo crop failed: size=%dx%d count=%d", a.image.Width, a.image.Height, len(a.history.Present()))
	}
	if got := a.history.Present()[0]; got.X != 120 || got.Y != 90 {
		t.Fatalf("restored annotation coordinates = (%g,%g), want (120,90)", got.X, got.Y)
	}
}
