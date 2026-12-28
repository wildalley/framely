package render

import (
	"image"
	"image/color"
	"testing"

	"github.com/wildalley/framely/internal/ocr"
)

func makeBox(x0, y0, x1, y1 float64) [4]ocr.Point {
	return [4]ocr.Point{
		{X: x0, Y: y0},
		{X: x1, Y: y0},
		{X: x1, Y: y1},
		{X: x0, Y: y1},
	}
}

func TestGroupTextBlocksSpeechBubble(t *testing.T) {
	lines := []ocr.Line{
		{Text: "Genius is", Box: makeBox(140, 100, 320, 140)},
		{Text: "1% inspiration", Box: makeBox(110, 152, 350, 192)},
		{Text: "and 99% Tokens.", Box: makeBox(105, 204, 355, 244)},
	}
	blocks := GroupTextBlocks(lines, image.Rect(0, 0, 500, 400))
	if len(blocks) != 1 {
		t.Fatalf("got %d blocks, want 1: %+v", len(blocks), blocks)
	}
	want := "Genius is 1% inspiration and 99% Tokens."
	if blocks[0].Source != want {
		t.Fatalf("Source = %q, want %q", blocks[0].Source, want)
	}
	if !blocks[0].Centered {
		t.Fatalf("expected Centered=true for centered speech bubble lines")
	}
}

func TestGroupTextBlocksSeparateColumns(t *testing.T) {
	lines := []ocr.Line{
		{Text: "Left A", Box: makeBox(20, 40, 100, 64)},
		{Text: "Right A", Box: makeBox(260, 40, 350, 64)},
		{Text: "Left B", Box: makeBox(20, 72, 100, 96)},
		{Text: "Right B", Box: makeBox(260, 72, 350, 96)},
	}
	blocks := GroupTextBlocks(lines, image.Rect(0, 0, 400, 200))
	if len(blocks) != 2 {
		t.Fatalf("got %d blocks, want 2 separate columns: %+v", len(blocks), blocks)
	}
}

func TestRenderTranslatedImageDarkBackground(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 320, 180))
	bg := color.RGBA{R: 28, G: 30, B: 32, A: 255}
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			src.SetRGBA(x, y, bg)
		}
	}
	// Paint bright yellow-white simulated original chalk strokes inside (60,40)-(260,140).
	chalk := color.RGBA{R: 245, G: 235, B: 170, A: 255}
	for y := 60; y < 120; y += 20 {
		for x := 80; x < 240; x++ {
			src.SetRGBA(x, y, chalk)
			src.SetRGBA(x, y+1, chalk)
		}
	}

	blocks := []TextBlock{{
		Rect:       image.Rect(60, 40, 260, 140),
		Source:     "Genius is 1% inspiration and 99% Tokens.",
		Translated: "天才有1%的灵感和99%的代币。",
		Centered:   true,
		AvgLineH:   30,
	}}
	out, err := RenderTranslatedImage(src, blocks)
	if err != nil {
		t.Fatalf("RenderTranslatedImage failed: %v", err)
	}
	if out.Bounds() != src.Bounds() {
		t.Fatalf("bounds = %v, want %v", out.Bounds(), src.Bounds())
	}
	// Outer background pixel must stay intact.
	if got := out.RGBAAt(10, 10); got != bg {
		t.Fatalf("outer pixel changed: got %+v, want %+v", got, bg)
	}
	// Inside the box, there must be bright rendered translated text pixels.
	bright := 0
	for y := 40; y < 140; y++ {
		for x := 60; x < 260; x++ {
			c := out.RGBAAt(x, y)
			if c.R > 160 && c.G > 160 {
				bright++
			}
		}
	}
	if bright < 80 {
		t.Fatalf("expected rendered bright translated text pixels, got %d", bright)
	}
}
