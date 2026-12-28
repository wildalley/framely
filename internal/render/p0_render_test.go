package render

import (
	"image"
	"image/color"
	"testing"

	"github.com/wildalley/framely/internal/doc"
)

func TestBlurRowMajorProducesSmoothGradient(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if y < 32 {
				img.SetRGBA(x, y, color.RGBA{240, 20, 20, 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{20, 20, 240, 255})
			}
		}
	}
	out := Blur(img)
	if out == nil || out.Bounds().Dx() != 64 || out.Bounds().Dy() != 64 {
		t.Fatalf("unexpected blur bounds: %v", out)
	}
	mid := out.RGBAAt(32, 32)
	if mid.R < 80 || mid.B < 80 || mid.A != 255 {
		t.Fatalf("expected vertical blend across seam, got %+v", mid)
	}
}

func TestFlattenTextBackdrop(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			src.SetRGBA(x, y, color.RGBA{0x30, 0x30, 0x30, 255})
		}
	}
	style := doc.DefaultStyle(doc.ToolText)
	style.Color = "#171717"
	style.TextBackdrop = true
	an := doc.New(doc.ToolText, doc.Point{X: 24, Y: 24}, style)
	an.SetText("Framely")

	out, err := Flatten(src, nil, []doc.Annotation{an})
	if err != nil {
		t.Fatalf("Flatten failed: %v", err)
	}
	// Backdrop pill padding around (24, 24) should brighten the dark background.
	px := out.RGBAAt(20, 24)
	if px.R < 150 || px.G < 150 || px.B < 150 {
		t.Fatalf("expected light backdrop pill around dark text, got %+v", px)
	}
}

func TestFlattenFreehandQuadraticSmoothing(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 120, 120))
	style := doc.DefaultStyle(doc.ToolPen)
	style.Color = "#e5484d"
	style.StrokeWidth = 6
	an := doc.New(doc.ToolPen, doc.Point{X: 10, Y: 60}, style)
	an.Points = []doc.Point{
		{X: 10, Y: 60},
		{X: 40, Y: 20},
		{X: 80, Y: 100},
		{X: 110, Y: 60},
	}
	out, err := Flatten(src, nil, []doc.Annotation{an})
	if err != nil {
		t.Fatalf("Flatten failed: %v", err)
	}
	painted := 0
	for y := 0; y < 120; y++ {
		for x := 0; x < 120; x++ {
			if out.RGBAAt(x, y).R > 180 {
				painted++
			}
		}
	}
	if painted < 100 {
		t.Fatalf("expected smoothed stroke pixels, got %d", painted)
	}
}
