package ocr

import (
	"image/color"
	"strings"
	"testing"
)

func TestRectangularMergesAndXLSX(t *testing.T) {
	white := color.RGBA{255, 255, 255, 255}
	img := makeBorderedTableImage(440, 200, white, color.RGBA{160, 160, 160, 255}, []int{20, 60, 100, 140, 180}, []int{20, 120, 220, 320, 420})
	// A1:B2, C1:D1, D3:D4. Short labels do not span their boxes.
	for x := 21; x < 220; x++ {
		img.SetRGBA(x, 60, white)
	}
	for y := 21; y < 100; y++ {
		img.SetRGBA(120, y, white)
	}
	for y := 21; y < 60; y++ {
		img.SetRGBA(320, y, white)
	}
	for x := 321; x < 420; x++ {
		img.SetRGBA(x, 140, white)
	}
	grid := DetectTableGrid(img)
	table := ExtractTable([]Line{lineBox("标题", 125, 62, 160, 80), lineBox("项目", 330, 30, 370, 50),
		lineBox("一", 340, 108, 355, 127), lineBox("二", 340, 150, 355, 169)}, grid)
	if table.NumRows() != 4 || table.NumCols() != 4 {
		t.Fatalf("grid=%+v table=%+v", grid, table)
	}
	if table.Rows[0][0].Text != "标题" || !table.Rows[1][1].Covered || table.Rows[0][2].Text != "项目" || table.Rows[2][3].Text != "一\n二" || table.Rows[3][0].Covered {
		t.Fatal(table)
	}
	xml := buildSheetXML(table, DefaultXLSXOptions())
	for _, ref := range []string{"A1:B2", "C1:D1", "D3:D4"} {
		if !strings.Contains(xml, `<mergeCell ref="`+ref+`"/>`) {
			t.Errorf("missing %s", ref)
		}
	}
}

func TestInvalidMergeFallsBack(t *testing.T) {
	h := []int{100, 100, 0, 100, 100, 100}
	v := []int{100, 0, 100, 100, 100, 100}
	if rectangles(h, v, 2, 2) != nil {
		t.Fatal("L-shaped merge")
	}
	grid := &TableGrid{HLines: []int{0, 30, 60}, VLines: []int{0, 80, 160}, Regions: []TableRegion{{0, 0, 2, 2}, {1, 1, 2, 2}}}
	if _, ok := grid.extractRegions(nil, 16); ok {
		t.Fatal("overlapping regions")
	}
}

func TestTallGridKeepsShortSegments(t *testing.T) {
	var ys []int
	for y := 20; y <= 3620; y += 24 {
		ys = append(ys, y)
	}
	img := makeBorderedTableImage(280, 3640, color.RGBA{255, 255, 255, 255}, color.RGBA{165, 165, 165, 255}, ys, []int{20, 100, 180, 260})
	g := DetectTableGrid(img)
	if g == nil || len(g.Regions) != 450 {
		t.Fatalf("unexpected grid %+v", g)
	}
}

func TestLeadingStrokeInFilteredRows(t *testing.T) {
	g := &TableGrid{HLines: []int{0, 40, 80, 120, 160}, VLines: []int{0, 18, 130, 260}}
	var lines []Line
	for i := 0; i < 4; i++ {
		for j := 0; j < 3; j++ {
			g.Regions = append(g.Regions, TableRegion{Top: i, Bottom: i + 1, Left: j, Right: j + 1})
		}
		y := float64(i*40 + 5)
		lines = append(lines, lineBox("项目", 2, y, 48, y+30), lineBox("甲", 145, y, 175, y+30))
	}
	if got := ExtractTable(lines, g); got.NumCols() != 2 || got.NumRows() != 4 || got.Rows[1][1].Text != "甲" {
		t.Fatal(got)
	}
	lines = append(lines, lineBox("1", 4, 6, 12, 30))
	if got := ExtractTable(lines, g); got.NumCols() != 3 {
		t.Fatal(got)
	}
}
