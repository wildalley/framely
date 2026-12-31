package ocr

import "testing"

func TestMeasuredSeparator(t *testing.T) {
	g := &TableGrid{Width: 180, Height: 100, HLines: []int{20, 40, 60, 80}, VLines: []int{60, 120}}
	for r := 0; r < 3; r++ {
		g.Regions = append(g.Regions, TableRegion{r, 0, r + 1, 1})
	}
	var lines []Line
	for r := 0; r < 5; r++ {
		if r == 2 {
			continue
		}
		y := float64(r * 20)
		lines = append(lines, lineBox("一", 12, y, 29, y+19), lineBox("部", 26, y, 44, y+20), lineBox("甲乙", 66, y-8, 113, y+27), lineBox("地区", 125, y-8, 165, y+27))
	}
	got := ExtractTable(lines, g)
	if got.NumRows() != 5 || got.NumCols() != 3 || got.Rows[2][1].Text != "" || got.Rows[3][0].Text != "一部" || got.Rows[4][2].Text != "地区" {
		t.Fatal(got.TSV())
	}
	bs := toTextBoxes(lines)
	if _, ok := measuredBands(g, bs[:len(bs)-1]); ok {
		t.Fatal("incomplete row")
	}
	if _, ok := measuredBands(g, append(bs, bs[2])); ok {
		t.Fatal("duplicate cell")
	}
	g.Regions = []TableRegion{{Bottom: 3, Right: 1}}
	if _, ok := measuredBands(g, bs); ok {
		t.Fatal("explicit merge")
	}
}

func TestDurationResultAnchor(t *testing.T) {
	g := &TableGrid{Width: 350, Height: 100, HLines: []int{20, 40, 60, 80}, VLines: []int{70, 160}}
	lines := []Line{lineBox("部门", 0, 1, 50, 19), lineBox("开始时间", 70, 1, 159, 19), lineBox("结束时间总时长", 160, 1, 349, 19)}
	for r := 1; r <= 4; r++ {
		y := float64(20 * r)
		lines = append(lines, lineBox("甲", 2, y, 45, y+19), lineBox("08:30", 95, y, 154, y+19), lineBox("17:30", 182, y, 240, y+19))
	}
	if _, ok := durationRecords(g, toTextBoxes(lines), 19); ok {
		t.Fatal("split without result evidence")
	}
	lines = append(lines, lineBox("9:00", 281, 21, 346, 39))
	got, ok := durationRecords(g, toTextBoxes(lines), 19)
	if !ok || got.NumCols() != 4 || got.Rows[0][3].Text != "总时长" || got.Rows[4][3].Text != "" {
		t.Fatal(got.TSV())
	}
	lines[4].Text = "型号"
	if _, ok := durationRecords(g, toTextBoxes(lines), 19); ok {
		t.Fatal("mixed content")
	}
}
