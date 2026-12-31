package ocr

import (
	"image"
	"testing"
)

func TestOverlayGroups(t *testing.T) {
	// The red box covers the first column's header rule. Some detail
	// rules have been missed by global detection.
	const w, h = 161, 180
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	lum := make([]byte, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := byte(255)
			if x == 80 || x == 160 || y%20 == 0 && (x > 80 || y == 100) {
				v = 220
			}
			k := img.PixOffset(x, y)
			img.Pix[k], img.Pix[k+1], img.Pix[k+2] = v, v, v
			if (x < 3 || x >= 74 && x < 77 || y == 20) && x < 77 && y >= 20 {
				img.Pix[k], img.Pix[k+1], img.Pix[k+2] = 255, 0, 0
				v = 76
			}
			lum[y*w+x] = v
		}
	}
	// Dark strokes in the labels are only a fraction of a true rule.
	for _, y := range []int{60, 140} {
		for x := 18; x < 42; x++ {
			lum[y*w+x] = 0
		}
	}
	g := &TableGrid{Width: w, Height: h, VLines: []int{77}, HLines: []int{20, 40, 100, 120, 160}}
	got := overlayGroups(img, lum, g)
	if got == nil || len(got.HLines) != 10 || got.VLines[1] != 80 {
		t.Fatal(got)
	}
	lines := []Line{lineBox("组别", 10, 0, 65, 22), lineBox("甲组", 8, 48, 70, 72), lineBox("乙组", 8, 128, 70, 152)}
	for y := 0.; y < 180; y += 20 {
		lines = append(lines, lineBox("明细", 88, y, 149, y+20))
	}
	tab := ExtractTable(lines, got)
	if tab.NumRows() != 9 || tab.Rows[1][0].Text != "甲组" || tab.Rows[5][0].Text != "乙组" || tab.Rows[1][0].RowSpan != 4 || tab.Rows[5][0].RowSpan != 4 || !tab.Rows[3][0].Covered {
		t.Fatal(tab)
	}
	// A real local divider must not be erased along with text strokes.
	for x := 3; x < 74; x++ {
		lum[60*w+x] = 220
	}
	got = overlayGroups(img, lum, g)
	if got == nil || got.Regions[2].Bottom != 3 {
		t.Fatal(got)
	}
	for x := 81; x < 160; x++ {
		lum[80*w+x] = 255
	}
	if overlayGroups(img, lum, g) != nil {
		t.Fatal("absent detail rule")
	}
	for x := 81; x < 160; x++ {
		lum[80*w+x] = 220
	}
	if overlayGroups(image.NewRGBA(img.Rect), lum, g) != nil {
		t.Fatal("no red overlay")
	}
	for y := 40; y < 60; y++ {
		lum[y*w+80] = 255
	}
	if overlayGroups(img, lum, g) != nil {
		t.Fatal("broken vertical divider")
	}
}
