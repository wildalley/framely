package ocr

import "testing"

func TestModelColumnWithBlankResult(t *testing.T) {
	g := &TableGrid{Width: 390, Height: 224, HLines: []int{56, 112, 168}, VLines: []int{130, 260, 388}}
	lines := []Line{lineBox("品名", 8, 8, 143, 47), lineBox("型号", 122, 8, 248, 47), lineBox("结果", 278, 9, 364, 46)}
	for i := 1; i < 4; i++ {
		y := float64(i * 56)
		lines = append(lines, lineBox("上衣", 15, y+8, 110, y+44), lineBox("AB-001", 148, y+10, 235, y+47))
	}
	got := ExtractTable(lines, g)
	if got.NumRows() != 4 || got.NumCols() != 3 || got.Rows[1][1].Text != "AB-001" || got.Rows[3][2].Text != "" {
		t.Fatal(got)
	}
	if _, ok := croppedRecords(g, toTextBoxes(lines[1:])); ok {
		t.Fatal("missing header")
	}
	g.VLines = []int{260, 388}
	if _, ok := croppedRecords(g, toTextBoxes(lines)); ok {
		t.Fatal("invented divider")
	}
}
func TestDistributedNameSpacing(t *testing.T) {
	makeTable := func() Table {
		rows := make([][]TableCell, 5)
		for i, s := range []string{"姓名", "张 明", "欧阳君", "林小雨", "李 红"} {
			rows[i] = []TableCell{{Text: s, RowSpan: 1, ColSpan: 1}}
		}
		return Table{Rows: rows, Source: "grid"}
	}
	got := makeTable()
	joinNames(got, []Line{{Text: "李 红"}})
	if got.Rows[1][0].Text != "张明" || got.Rows[4][0].Text != "李 红" {
		t.Fatal(got)
	}
	other := makeTable()
	other.Rows[0][0].Text = "描述"
	joinNames(other, nil)
	if other.Rows[1][0].Text != "张 明" {
		t.Fatal(other)
	}
}
