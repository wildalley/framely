package ocr

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestCalendarNameBoundary(t *testing.T) {
	g := &TableGrid{HLines: []int{20, 40, 60}, VLines: []int{70}}
	lines := []Line{lineBox("日期", 5, 1, 35, 17), lineBox("姓名", 73, 1, 110, 17),
		lineBox("9月2日", 20, 22, 71, 38), lineBox("张三", 69, 22, 98, 38),
		lineBox("9月3日", 20, 42, 71, 58), lineBox("李四", 69, 42, 98, 58),
		lineBox("09月04日王小明", 5, 63, 115, 79)}
	got := splitDateNames(g, toTextBoxes(lines))
	if len(got) != 8 || got[6].text != "09月04日" || got[7].text != "王小明" || got[6].maxX != got[7].minX {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		i int
		s string
	}{{1, "备注"}, {4, "合计"}, {6, "9月4日A1"}, {6, "9月45日王小明"}} {
		modified := append([]Line(nil), lines...)
		modified[tc.i].Text = tc.s
		if len(splitDateNames(g, toTextBoxes(modified))) != len(lines) {
			t.Fatal(tc.s)
		}
	}
	lines = append(lines, lineBox("已有", 76, 63, 109, 79))
	if len(splitDateNames(g, toTextBoxes(lines))) != len(lines) {
		t.Fatal("overwrote an occupied cell")
	}
}

func TestSelectionCursorAndSolidPlus(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	for _, r := range []image.Rectangle{image.Rect(79, 23, 82, 32), image.Rect(76, 26, 85, 29)} {
		draw.Draw(img, r, image.Black, image.Point{}, draw.Src)
	}
	g := &TableGrid{Width: 100, Height: 100, VLines: []int{20, 40, 70}, HLines: []int{20, 40, 60, 80}}
	lines := []Line{lineBox("排名", 72, 1, 98, 16), lineBox("+", 74, 21, 89, 34)}
	lines[1].Confidence = .87
	if withoutSheetCursor(img, lines, g) != nil {
		t.Fatal("lost solid plus")
	}
	for i := -3; i <= 3; i++ {
		img.Set(80, 27+i, color.White)
		img.Set(80+i, 27, color.White)
	}
	if got := withoutSheetCursor(img, lines, g); len(got) != 1 || lines[1].Text != "+" {
		t.Fatal(got)
	}
	if withoutSheetCursor(img, append(lines, lineBox("3", 80, 61, 90, 78)), g) != nil {
		t.Fatal("populated column")
	}
}

func TestThinRulesBesideRightAlignedNumbers(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 150, 84))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	var lines []Line
	for r := 0; r < 7; r++ {
		y := 12 * r
		if r > 0 {
			draw.Draw(img, image.Rect(0, y, 150, y+1), image.Black, image.Point{}, draw.Src)
		}
		for c := 0; c < 5; c++ {
			x := 30 * (c + 1)
			if c < 4 {
				for j := y + 3; j < y+10; j++ {
					img.Set(x-2, j, color.Black)
				}
			}
			if r > 0 && c == 4 {
				continue
			}
			s := "85"
			if r == 0 {
				s = "标题"
			}
			lines = append(lines, lineBox(s, float64(x-16), float64(y+1), float64(x-2), float64(y+11)))
		}
	}
	for x := 30; x < 150; x += 30 {
		draw.Draw(img, image.Rect(x, 0, x+1, 84), image.Black, image.Point{}, draw.Src)
	}
	grid := DetectTableGrid(img)
	if grid == nil || len(grid.VLines) != 4 {
		t.Fatal(grid)
	}
	got, ok := croppedRecords(grid, toTextBoxes(lines))
	if !ok || got.NumCols() != 5 || got.Rows[6][4].Text != "" || got.Rows[6][3].Text != "85" {
		t.Fatal(got.TSV())
	}
}
