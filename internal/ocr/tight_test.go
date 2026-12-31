package ocr

import (
	"image"
	"testing"
)

func TestFramedGridSpans(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 151, 91))
	for y := 0; y <= 90; y++ {
		for x := 0; x <= 150; x++ {
			if x%50 == 0 || y%18 == 0 && (y != 36 || x >= 50) {
				continue
			}
			i := im.PixOffset(x, y)
			for j := 0; j < 3; j++ {
				im.Pix[i+j] = 255
			}
		}
	}
	g := DetectTableGrid(im)
	if g == nil || len(g.Regions) != 14 || g.HLines[0] != 0 {
		t.Fatal(g)
	}
	tab := ExtractTable([]Line{lineBox("部门", 5, 1, 44, 16), lineBox("甲", 10, 29, 30, 44), lineBox("乙", 60, 37, 85, 52)}, g)
	if tab.NumRows() != 5 || tab.Rows[1][0].RowSpan != 2 || tab.Rows[1][0].Text != "甲" || !tab.Rows[2][0].Covered || tab.Rows[2][1].Text != "乙" {
		t.Fatal(tab)
	}
	for y := 0; y < 90; y++ {
		i := im.PixOffset(0, y)
		copy(im.Pix[i:i+3], []byte{255, 255, 255})
	}
	if g := DetectTableGrid(im); g != nil && g.HLines[0] == 0 {
		t.Fatal("open frame")
	}
}

func TestTightRecords(t *testing.T) {
	g := &TableGrid{Width: 150, Height: 80, HLines: []int{20, 40, 60}, VLines: []int{50, 100, 149}}
	lines := []Line{lineBox("序号", 10, 1, 42, 19), lineBox("部门", 60, 1, 91, 19), lineBox("姓名", 110, 1, 145, 19)}
	for y := 20.; y < 80; y += 20 {
		lines = append(lines, lineBox("01研发部", 26, y-3, 94, y+23), lineBox("甲", 106, y, 128, y+19))
	}
	bs := toTextBoxes(lines)
	if got, ok := splitTightRecords(g, bs); !ok || got.Rows[2][0].Text != "01" || got.Rows[2][1].Text != "研发部" {
		t.Fatal(got)
	}
	bs[0].text = "编号"
	if _, ok := splitTightRecords(g, bs); ok {
		t.Fatal("ambiguous numeric prefix")
	}
	bs[0].text = "序号"
	if _, ok := splitTightRecords(g, bs[:len(bs)-1]); ok {
		t.Fatal("incomplete")
	}
	g.Regions = []TableRegion{{Bottom: 2, Right: 1}}
	if _, ok := splitTightRecords(g, bs); ok {
		t.Fatal("vertical span")
	}
}

func TestTightHeadings(t *testing.T) {
	g := &TableGrid{Width: 180, Height: 80, HLines: []int{20, 40, 60}, VLines: []int{60, 120}}
	lines := []Line{lineBox("销售员日期", 4, 1, 103, 18), lineBox("数量", 122, 0, 163, 18)}
	for y := 20.; y < 80; y += 20 {
		lines = append(lines, lineBox("甲", 5, y, 25, y+18), lineBox("2021-1-1", 62, y, 118, y+18), lineBox("11", 150, y, 175, y+18))
	}
	lines = append(lines, lineBox("+", 112, 39, 136, 59))
	bs := toTextBoxes(lines)
	if got, ok := splitTightRecords(g, bs); !ok || got.Rows[0][1].Text != "日期" || got.Rows[2][2].Text != "+ 11" {
		t.Fatal(got)
	}
	bs[3].text = "无"
	if _, ok := splitTightRecords(g, bs); ok {
		t.Fatal("non-date")
	}
	bs = bs[:len(bs)-1]
	bs[0].text = "1月收入2月收入"
	if got, ok := splitTightRecords(g, bs); !ok || got.Rows[0][1].Text != "2月收入" {
		t.Fatal(got)
	}
	bs[0].text = "1月收入2月利润"
	if _, ok := splitTightRecords(g, bs); ok {
		t.Fatal("different headings")
	}
}
