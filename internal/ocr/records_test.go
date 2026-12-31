package ocr

import "testing"

func TestRepeatedRecords(t *testing.T) {
	grid := TableGrid{Width: 300, Height: 100, VLines: []int{120, 180, 240}, HLines: []int{20, 40, 60, 80}}
	var lines []Line
	for r := 0; r < 5; r++ {
		y := float64(r * 20)
		for c, s := range []string{"甲", "01", "女", "62", "80"} {
			if r == 0 {
				s = []string{"姓名", "编号", "组别", "成绩", "总分"}[c]
			}
			if r == 1 && c == 1 {
				lines = append(lines, lineBox("01女", 101, 21, 137, 39))
				continue
			}
			if r == 1 && c == 2 {
				continue
			}
			x := float64(c * 60)
			lines = append(lines, lineBox(s, x+10, y+1, x+45, y+19))
		}
	}
	got := extractTable(lines, &grid)
	if got.NumRows() != 5 || got.NumCols() != 5 || got.Rows[1][1].Text != "01" || got.Rows[1][2].Text != "女" {
		t.Fatal(got.TSV())
	}
	for _, tc := range []struct {
		name   string
		change func(*TableGrid, []textBox)
	}{
		{"missing split line", func(g *TableGrid, b []textBox) { g.VLines = []int{60, 180, 240} }},
		{"outer borders only", func(g *TableGrid, b []textBox) { g.HLines = []int{0, 100} }},
		{"irregular", func(g *TableGrid, b []textBox) { g.HLines = []int{20, 46, 60, 80} }},
		{"merged region", func(g *TableGrid, b []textBox) { g.Regions = []TableRegion{{}} }},
		{"mixed model", func(g *TableGrid, b []textBox) { b[6].text = "01A" }},
		{"empty neighbor", func(g *TableGrid, b []textBox) { b[6].maxX = 118 }},
		{"inconsistent peers", func(g *TableGrid, b []textBox) { b[11].text = "12" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, b := grid, toTextBoxes(lines)
			tc.change(&g, b)
			if _, ok := repeatedRecords(&g, b, 18); ok {
				t.Fatal("accepted ambiguous grid")
			}
		})
	}
}

func TestRepeatedRecordsOverlappingTail(t *testing.T) {
	grid := TableGrid{Width: 180, Height: 120, VLines: []int{60, 120}, HLines: []int{60}}
	var lines []Line
	for r := 0; r < 6; r++ {
		y := float64(r * 20)
		for c, s := range []string{"日期", "姓名", "200"} {
			x := float64(c * 60)
			lines = append(lines, lineBox(s, x-2, y-8, x+62, y+28))
		}
	}
	got := extractTable(lines, &grid)
	if got.NumRows() != 6 || got.NumCols() != 3 || got.Rows[5][2].Text != "200" {
		t.Fatal(got.TSV())
	}
}
