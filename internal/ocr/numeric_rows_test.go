package ocr

import "testing"

func TestAmountRows(t *testing.T) {
	lines := []Line{}
	for i, text := range []string{"金额", "￥1, 234.50", "-001.20", "8.00%", "0.00"} {
		y := float64(i * 20)
		lines = append(lines, lineBox(text, 2, y, 90, y+24))
	}
	grid := &TableGrid{HLines: []int{0, 41, 62, 104}}
	table := ExtractTable(lines, grid)
	if table.NumRows() != 5 || table.TSV() != "金额\n￥1,234.50\n-001.20\n8.00%\n0.00" {
		t.Fatal(table)
	}
	for _, text := range []string{"10, 20", "1.23, 45", "订单号 1, 234", "1, 23, 456"} {
		if groupedAmount.MatchString(text) {
			t.Fatal(text)
		}
	}
	lines[3].Text = "说明"
	if _, ok := alignedNumericRows(toTextBoxes(lines), 24); ok {
		t.Fatal("treated wrapped text as amounts")
	}
}

func TestNumericLayoutOverridesLostRowsAndColumns(t *testing.T) {
	var lines []Line
	for r := range 5 {
		for c, v := range []string{"品名", "类别", "25"} {
			x, y := float64(60*c+5), float64(24*r+3)
			lines = append(lines, lineBox(v, x, y, x+30, y+19))
		}
	}
	grid := &TableGrid{HLines: []int{0, 48, 72, 96, 120}, VLines: []int{0, 120, 180},
		Regions: []TableRegion{{0, 0, 1, 2}, {1, 0, 2, 1}, {1, 1, 2, 2}, {2, 0, 3, 2}, {3, 0, 4, 1}, {3, 1, 4, 2}}}
	tbl := ExtractTable(lines, grid)
	if tbl.NumRows() != 5 || tbl.NumCols() != 3 || tbl.Rows[4][2].Text != "25" {
		t.Fatal(tbl)
	}
}

func TestNumericRowsAcrossBrokenHorizontalLine(t *testing.T) {
	var lines []Line
	for r := 0; r < 5; r++ {
		y := float64(20*r + 1)
		lines = append(lines, lineBox("3", 3, y, 20, y+16), lineBox("¥1,500.00", 55, y, 102, y+16))
	}
	grid := &TableGrid{HLines: []int{0, 20, 60, 80, 100}, VLines: []int{0, 40, 110}}
	for r := 0; r < 4; r++ {
		for c := 0; c < 2; c++ {
			grid.Regions = append(grid.Regions, TableRegion{r, c, r + 1, c + 1})
		}
	}
	if got := ExtractTable(lines, grid); got.NumRows() != 5 {
		t.Fatal(got)
	}
}

func TestCompactNumericRows(t *testing.T) {
	lines := []Line{lineBox("0.14567", 9, 0, 50, 19), lineBox("0.015657", 4, 13, 49, 33), lineBox("0.05", 22, 25, 51, 46)}
	for n := 2; n <= 3; n++ {
		tbl := ExtractTable(lines[:n], &TableGrid{HLines: []int{2, 25, 41}})
		if tbl.NumRows() != n || tbl.NumCols() != 1 {
			t.Fatal(tbl)
		}
		for i := 0; i < n; i++ {
			if tbl.Rows[i][0].Text != lines[i].Text {
				t.Fatal(tbl)
			}
		}
	}
	lines[0].Text = "备注"
	if _, ok := alignedNumericRows(toTextBoxes(lines), 20); ok {
		t.Fatal("split wrapped note")
	}
	lines[0].Text = "1"
	lines[0].Box[1].X = 20
	lines[0].Box[2].X = 20
	if _, ok := alignedNumericRows(toTextBoxes(lines), 20); ok {
		t.Fatal("unaligned column")
	}
}

func TestShortTablePreservesKnownMerge(t *testing.T) {
	lines := []Line{lineBox("件数", 5, 2, 30, 20), lineBox("数量", 55, 2, 90, 20),
		lineBox("12", 5, 22, 30, 40), lineBox("23", 55, 22, 90, 40),
		lineBox("13", 5, 42, 30, 60), lineBox("24", 55, 42, 90, 60)}
	if table, ok := alignedNumericRows(toTextBoxes(lines), 18); !ok || table.NumRows() != 3 {
		t.Fatal(table)
	}
	grid := &TableGrid{HLines: []int{0, 21, 62}, VLines: []int{0, 50, 100},
		Regions: []TableRegion{{0, 0, 1, 1}, {0, 1, 1, 2}, {1, 0, 2, 2}}}
	table := ExtractTable(lines, grid)
	if table.NumRows() != 2 || table.Rows[1][0].ColSpan != 2 {
		t.Fatal(table)
	}
}

func TestOffsetCaptionsAndSparseAmounts(t *testing.T) {
	var lines []Line
	for c, txt := range []string{"语文", "数学", "英语"} {
		x := float64(50 + c*50)
		lines = append(lines, lineBox(txt, x, 0, x+24, 18))
	}
	for r := 1; r <= 5; r++ {
		y := float64(r * 18)
		lines = append(lines, lineBox("小明", 0, y, 29, y+18))
		for c := 0; c < 3; c++ {
			if r == 3 && c == 1 {
				continue
			}
			x := float64(81 + c*50)
			lines = append(lines, lineBox("87", x, y, x+18, y+18))
		}
	}
	grid := &TableGrid{HLines: []int{0, 18, 54, 90}}
	got := ExtractTable(lines, grid)
	if got.NumCols() != 4 || got.NumRows() != 6 || got.Rows[3][2].Text != "" || got.Rows[3][3].Text != "87" || got.Rows[0][1].Text != "语文" {
		t.Fatal(got)
	}
	rows := groupTextRows(toTextBoxes(lines), 18, false)
	rows[2][2].maxX += 18
	if _, ok := captionedAmounts(rows, 18); ok {
		t.Fatal("accepted inconsistent column")
	}
}
