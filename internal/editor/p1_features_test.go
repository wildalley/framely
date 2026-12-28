package editor

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/doc"
)

func TestNudgeSelectedAnnotation(t *testing.T) {
	a := New(config.Default())
	a.image = &doc.Image{Width: 200, Height: 100}
	rect := doc.New(doc.ToolRectangle, doc.Point{X: 20, Y: 20}, doc.DefaultStyle(doc.ToolRectangle))
	rect.Width, rect.Height = 40, 30
	a.history.Commit([]doc.Annotation{rect})
	a.selected = rect.ID

	a.nudgeSelected(1, 0)
	got := a.selectedAnnotation()
	if got.X != 21 || got.Y != 20 {
		t.Fatalf("after 1px nudge = (%v, %v), want (21, 20)", got.X, got.Y)
	}

	a.nudgeSelected(10, -10)
	got = a.selectedAnnotation()
	if got.X != 31 || got.Y != 10 {
		t.Fatalf("after 10px nudge = (%v, %v), want (31, 10)", got.X, got.Y)
	}

	// Clamping against top edge.
	a.nudgeSelected(0, -50)
	got = a.selectedAnnotation()
	if got.Y != 0 {
		t.Fatalf("expected clamped Y=0, got %v", got.Y)
	}
}

func TestColorPickerFormatCycling(t *testing.T) {
	c := color.RGBA{R: 0x23, G: 0x83, B: 0xE2, A: 0xFF}
	if got := formatPickedColor(c, colorFormatHex); got != "#2383E2" {
		t.Fatalf("HEX = %q, want #2383E2", got)
	}
	if got := formatPickedColor(c, colorFormatRGB); got != "rgb(35, 131, 226)" {
		t.Fatalf("RGB = %q, want rgb(35, 131, 226)", got)
	}
	if got := formatPickedColor(c, colorFormatHSL); got != "hsl(210, 77%, 51%)" {
		t.Fatalf("HSL = %q, want hsl(210, 77%%, 51%%)", got)
	}

	// Verify Tab cycles colorFormat in colorInput and Enter copies RGB.
	full := image.NewRGBA(image.Rect(0, 0, 10, 10))
	full.SetRGBA(5, 5, c)
	v := &pickView{crop: image.Rect(0, 0, 10, 10)}
	s := &pick{
		full:    full,
		opts:    PickOptions{Color: true},
		hover:   v,
		pointer: doc.Point{X: 5, Y: 5},
		result:  make(chan pickResult, 1),
	}
	var copied string
	origWrite := writeColor
	writeColor = func(val string) { copied = val }
	defer func() { writeColor = origWrite }()

	if !s.colorInput(v, ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyTab}, 10, 10) {
		t.Fatal("expected Tab to be handled in colorInput")
	}
	if s.colorFormat != colorFormatRGB {
		t.Fatalf("colorFormat = %v, want colorFormatRGB", s.colorFormat)
	}
	s.colorInput(v, ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEnter}, 10, 10)
	if copied != "rgb(35, 131, 226)" {
		t.Fatalf("copied = %q, want rgb(35, 131, 226)", copied)
	}
}
