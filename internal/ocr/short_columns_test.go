package ocr

import "testing"

func TestShortSheetObscuredRule(t *testing.T) {
	lines := []Line{
		lineBox("开始时间", 6, 0, 92, 21), lineBox("结束时间", 106, 0, 190, 21), lineBox("总时长", 212, 0, 278, 21),
		lineBox("08:20", 28, 21, 72, 40), lineBox("16:45", 128, 21, 172, 40), lineBox("08:25", 225, 21, 265, 40)}
	grid := TableGrid{Width: 290, Height: 40, HLines: []int{20}, VLines: []int{100}}
	got := ExtractTable(lines, &grid)
	if got.NumCols() != 3 || got.NumRows() != 2 || got.Rows[1][2].Text != "08:25" {
		t.Fatal(got.TSV())
	}
	for _, tc := range []struct {
		name   string
		change func(*TableGrid, []Line)
	}{
		{"text fragment", func(g *TableGrid, l []Line) { l[5].Text = "备注" }},
		{"misaligned", func(g *TableGrid, l []Line) { l[5] = lineBox("08:25", 250, 21, 282, 40) }},
		{"no row rule", func(g *TableGrid, l []Line) { g.HLines = nil }},
		{"explicit span", func(g *TableGrid, l []Line) { g.Regions = []TableRegion{{Right: 2, Bottom: 1}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, l := grid, append([]Line(nil), lines...)
			tc.change(&g, l)
			if got := ExtractTable(l, &g); got.NumCols() != 2 {
				t.Fatal(got.TSV())
			}
		})
	}
}

func TestMarkedResultColumns(t *testing.T) {
	g := &TableGrid{Width: 240, Height: 60, HLines: []int{20, 40}, VLines: []int{60}}
	lines := []Line{lineBox("期中", 5, 1, 45, 18), lineBox("期末", 65, 1, 105, 18), lineBox("总分", 125, 1, 165, 18), lineBox("排名", 185, 1, 225, 18),
		lineBox("80", 25, 21, 55, 39), lineBox("90", 85, 21, 115, 39), lineBox("=A2+B2", 121, 21, 214, 39), lineBox("72", 25, 41, 55, 59), lineBox("88", 85, 41, 115, 59)}
	got, ok := markedRecords(g, toTextBoxes(lines))
	if !ok || got.Rows[1][2].Text != "=A2+B2" || got.Rows[1][3].Text != "" {
		t.Fatal(got.TSV())
	}
	lines[6].Text = "说明"
	if _, ok := markedRecords(g, toTextBoxes(lines)); ok {
		t.Fatal("accepted ambiguous span")
	}
}

func TestMarkedSerialColumn(t *testing.T) {
	g := &TableGrid{Width: 180, Height: 80, HLines: []int{20, 40, 60}, VLines: []int{60, 120}}
	lines := []Line{lineBox("序号", 3, 1, 34, 19), lineBox("姓名", 63, 1, 98, 19), lineBox("销量", 122, 1, 158, 19)}
	for i, s := range []string{"01 张三", "02李四", "03王五"} {
		y := float64(21 + 20*i)
		lines = append(lines, lineBox(s, 36, y, 105, y+17), lineBox("50", 136, y, 171, y+17))
	}
	got, ok := markedRecords(g, toTextBoxes(lines))
	if !ok || got.Rows[1][0].Text != "01" || got.Rows[2][1].Text != "李四" {
		t.Fatal(got.TSV())
	}
	lines[0].Text = "型号"
	if _, ok := markedRecords(g, toTextBoxes(lines)); ok {
		t.Fatal("split product code")
	}
}
