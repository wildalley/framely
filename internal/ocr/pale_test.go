package ocr

import "testing"

func TestPaleSheetEmptyResultColumn(t *testing.T) {
	g := &TableGrid{Width: 210, Height: 74, HLines: []int{17, 37, 55}}
	lines := []Line{lineBox("姓名", 16, 0, 54, 22), lineBox("打卡", 85, 0, 125, 22), lineBox("迟到", 155, 0, 195, 22)}
	for j, name := range []string{"张三", "李四", "王五"} {
		y := float64(14 + 18*j)
		lines = append(lines, lineBox(name, 14, y, 56, y+28), lineBox("8:01:03", 77, y, 133, y+28))
	}
	got := ExtractTable(lines, g)
	if got.NumRows() != 4 || got.NumCols() != 3 || got.Rows[3][0].Text != "王五" || got.Rows[2][2].Text != "" {
		t.Fatal(got.TSV())
	}
	for _, tc := range []struct {
		name   string
		change func(*TableGrid, []Line)
	}{
		{"missing rule", func(g *TableGrid, l []Line) { g.HLines = []int{17, 55} }},
		{"mixed field", func(g *TableGrid, l []Line) { l[6].Text = "下午" }},
		{"overlap", func(g *TableGrid, l []Line) { l[7] = l[5] }},
		{"occupied tail", func(g *TableGrid, l []Line) { l[8] = lineBox("1", 165, 53, 183, 73) }},
		{"merged", func(g *TableGrid, l []Line) { g.Regions = []TableRegion{{Bottom: 2, Right: 1}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grid, l := *g, append([]Line(nil), lines...)
			tc.change(&grid, l)
			if _, ok := markedRecords(&grid, toTextBoxes(l)); ok {
				t.Fatal("accepted ambiguous bands")
			}
		})
	}
}

func TestTallerHeadingAndTrailingFields(t *testing.T) {
	grid := &TableGrid{Width: 240, Height: 93, HLines: []int{25, 42, 59, 76}, VLines: []int{60, 120, 180}}
	var lines []Line
	for i, text := range []string{"日期", "打卡", "迟到", "早退"} {
		x := float64(i * 60)
		lines = append(lines, lineBox(text, x+5, 0, x+49, 24))
	}
	for i := range 4 {
		y := float64(25 + 17*i)
		lines = append(lines, lineBox("7月1日", 5, y-5, 54, y+22))
		if i != 1 {
			lines = append(lines, lineBox("8:30", 72, y-4, 115, y+21))
		}
	}
	got := ExtractTable(lines, grid)
	if got.NumRows() != 5 || got.NumCols() != 4 || got.Rows[2][1].Text != "" || got.Rows[4][1].Text != "8:30" || got.Rows[4][3].Text != "" {
		t.Fatal(got.TSV())
	}
	grid.VLines = []int{60, 120}
	if _, ok := headerOnlyColumns(grid, toTextBoxes(lines)); ok {
		t.Fatal("unconfirmed second blank field")
	}
}

func TestSingleNumericBodyColumn(t *testing.T) {
	grid := &TableGrid{Width: 160, Height: 92, HLines: []int{24, 41, 58, 75}, VLines: []int{80}}
	lines := []Line{lineBox("编号", 20, 0, 60, 25), lineBox("人数", 100, 0, 140, 25)}
	for i, v := range []string{"01", "02", "03", "04"} {
		y := float64(24 + 17*i)
		lines = append(lines, lineBox(v, 24, y-4, 55, y+21))
	}
	got := ExtractTable(lines, grid)
	if got.NumRows() != 5 || got.NumCols() != 2 || got.Rows[4][0].Text != "04" || got.Rows[3][1].Text != "" {
		t.Fatal(got.TSV())
	}
}
