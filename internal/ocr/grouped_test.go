package ocr

import (
	"image"
	"testing"
)

func TestGroupedGrid(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		im := image.NewRGBA(image.Rect(0, 0, 161, 120))
		for y := 0; y < 120; y++ {
			for x := 0; x <= 160; x++ {
				k := im.PixOffset(x, y)
				v := byte(255)
				if x%80 == 0 || y == 20 || y == 60 || y > 0 && y%20 == 0 && (x > 80) != reverse {
					v = 100
				}
				for j := 0; j < 3; j++ {
					im.Pix[k+j] = v
				}
			}
		}
		g := DetectTableGrid(im)
		if g == nil || len(g.Regions) != 9 {
			t.Fatal(g)
		}
		a, b, col := 10., 90., 0
		if reverse {
			a, b, col = b, a, 1
		}
		lines := []Line{lineBox("组别", a, 0, a+55, 25), lineBox("姓名", b, 0, b+55, 25), lineBox("甲组", a, 29, a+55, 51), lineBox("乙组", a, 77, a+55, 103)}
		for y := 20.; y < 120; y += 20 {
			lines = append(lines, lineBox("记录", b, y-5, b+55, y+25))
		}
		got := ExtractTable(lines, g)
		if got.NumRows() != 6 || got.NumCols() != 2 || got.Rows[1][col].RowSpan != 2 || got.Rows[1][col].Text != "甲组" || !got.Rows[2][col].Covered || got.Rows[3][col].Text != "乙组" || got.Rows[3][col].RowSpan != 3 || got.Rows[0][1-col].Text != "姓名" {
			t.Fatal(got)
		}
		for y := 0; y < 120; y++ {
			k := im.PixOffset(0, y)
			copy(im.Pix[k:k+3], []byte{255, 255, 255})
		}
		if g := DetectTableGrid(im); g != nil && len(g.Regions) > 0 {
			t.Fatal("missing side")
		}
	}
}

func TestSparseHeading(t *testing.T) {
	g := &TableGrid{Width: 230, Height: 80, HLines: []int{20, 40, 60}, VLines: []int{55, 150}}
	g.Regions = []TableRegion{{0, 0, 1, 1}, {1, 0, 2, 1}}
	lines := []Line{lineBox("件数", 70, 0, 135, 26), lineBox("金额", 165, 0, 213, 25)}
	for y := 20.; y < 80; y += 20 {
		lines = append(lines, lineBox("样品", 4, y-5, 49, y+24), lineBox("10", 86, y-5, 117, y+24))
	}
	bs := toTextBoxes(lines)
	tab, ok := sparseHeading(g, bs)
	if !ok || tab.NumRows() != 4 || tab.Rows[0][0].Text != "" || tab.Rows[0][1].Text != "件数" || tab.Rows[1][1].Text != "10" || tab.Rows[1][2].Text != "" {
		t.Fatal(tab)
	}
	for _, invalid := range [][]textBox{bs[:len(bs)-1], append(bs, bs[0])} {
		if _, ok := sparseHeading(g, invalid); ok {
			t.Fatal("inconsistent occupancy")
		}
	}
	g.Regions = []TableRegion{{0, 0, 2, 1}}
	if _, ok := sparseHeading(g, bs); ok {
		t.Fatal("explicit merge")
	}
}

func TestOverlayBetweenWideFields(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 460, 90))
	for y := 0; y < 90; y++ {
		img.Pix[img.PixOffset(214, y)] = 255
	}
	ys := []int{18, 36, 54, 72}
	xs := []int{50, 100, 200, 214, 305, 410}
	if got := filterVerticalArtifacts(img, make([]byte, 460*90), ys, xs); len(got) != 5 || got[3] != 305 {
		t.Fatal(got)
	}
	for y := 0; y < 90; y++ {
		img.Pix[img.PixOffset(214, y)] = 0
	}
	if got := filterVerticalArtifacts(img, make([]byte, 460*90), ys, xs); len(got) != 6 {
		t.Fatal(got)
	}
}
