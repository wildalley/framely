package ocr

import "testing"

func TestCroppedGridMissingEdges(t *testing.T) {
	grid := &TableGrid{Width: 180, Height: 100, HLines: []int{20, 40, 60, 80}, VLines: []int{60, 120}}
	var lines []Line
	for r := 0; r < 5; r++ {
		y := float64(r * 20)
		lines = append(lines, lineBox("甲", 2, y, 36, y+24), lineBox("乙", 122, y, 157, y+24))
	}
	if got := ExtractTable(lines, grid); got.NumCols() != 3 || got.NumRows() != 5 || got.Rows[1][1].Text != "" || got.Rows[1][2].Text != "乙" {
		t.Fatal(got)
	}
	grid.VLines = []int{60}
	if _, ok := croppedRecords(grid, toTextBoxes(lines)); ok {
		t.Fatal("invented interior divider")
	}
	grid.VLines = []int{60, 120}
	grid.Regions = []TableRegion{{Top: 0, Left: 0, Bottom: 2, Right: 1}}
	if _, ok := croppedRecords(grid, toTextBoxes(lines)); ok {
		t.Fatal("overrode merge")
	}
	grid.Regions = nil
	for r := 0; r < 5; r++ {
		if r == 2 {
			continue
		}
		y := float64(r * 20)
		lines = append(lines, lineBox("数量", 62, y, 103, y+24))
	}
	if got := ExtractTable(lines, grid); got.NumRows() != 5 || got.Rows[2][1].Text != "" || got.Rows[0][1].Text != "数量" {
		t.Fatal(got)
	}
	lines = append(lines, lines[1])
	if _, ok := croppedRecords(grid, toTextBoxes(lines)); ok {
		t.Fatal("duplicate center")
	}
}
