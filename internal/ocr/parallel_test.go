package ocr

import (
	"image"
	"testing"
)

// Use a taller header, a blank sequence column and independently
// drawn dividers. The last column contains ordinary unmerged blanks.
func TestParallelGroups(t *testing.T) {
	const w, h = 241, 147
	const first = 26
	sheet := func(split bool) *image.RGBA {
		im := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				v := byte(255)
				if x == 60 || x == 120 || x == 180 || y == first || y == 66 || y == 106 || (y > first && (y-first)%20 == 0 && (x >= 120 || split && x < 60)) {
					v = 30
				}
				k := im.PixOffset(x, y)
				im.Pix[k], im.Pix[k+1], im.Pix[k+2] = v, v, v
			}
		}
		return im
	}
	lines := []Line{lineBox("序号", 5, 0, 55, 28), lineBox("部门", 65, 0, 115, 29), lineBox("项目", 125, 1, 171, 28), lineBox("备注", 185, 1, 229, 29)}
	for y := 26.; y < 146; y += 20 {
		lines = append(lines, lineBox("项目甲", 125, y-5, 174, y+23))
	}
	for y := 26.; y < 146; y += 40 {
		lines = append(lines, lineBox("分组", 65, y+9, 114, y+31))
	}
	for _, split := range []bool{false, true} {
		g := DetectTableGrid(sheet(split))
		got := ExtractTable(lines, g)
		if got.NumRows() != 7 || got.NumCols() != 4 || got.Rows[0][2].Text != "项目" || got.Rows[1][2].Text != "项目甲" {
			t.Fatal(got)
		}
		for r := 1; r < 7; r += 2 {
			a, b := got.Rows[r], got.Rows[r+1]
			if a[1].Text != "分组" || a[1].RowSpan != 2 || !b[1].Covered || b[1].Text != "" || a[3].RowSpan != 1 || b[3].Covered {
				t.Fatal(got)
			}
			if a[0].Text != "" || b[0].Covered == split || a[0].RowSpan != map[bool]int{true: 1, false: 2}[split] {
				t.Fatal(got)
			}
		}
	}
}

func TestParallelGroupsRequireDetailAndHeader(t *testing.T) {
	const w, h = 181, 121
	g := &TableGrid{Width: w, Height: h, HLines: []int{20, 40, 60, 80, 100}, VLines: []int{60, 120}}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	lum := make([]byte, w*h)
	for i := range lum {
		x, y := i%w, i/w
		if x != 60 && x != 120 && y != 20 && y != 60 && y != 100 {
			lum[i] = 255
		}
	}
	if parallelGroups(img, lum, g) != nil {
		t.Fatal("no independent detail column")
	}
	for _, y := range []int{40, 80} {
		for x := 121; x < w; x++ {
			lum[y*w+x] = 0
		}
	}
	if parallelGroups(img, lum, g) == nil {
		t.Fatal("valid grouped sheet")
	}
	for x := 1; x < 60; x++ {
		lum[20*w+x] = 255
	}
	if parallelGroups(img, lum, g) != nil {
		t.Fatal("header crosses boundary")
	}
}

func TestParallelGroupsPreserveHighlightedNames(t *testing.T) {
	const w, h = 181, 121
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			k := img.PixOffset(x, y)
			if x == 60 || x == 120 || y == 20 || y == 60 || x >= 60 && y%20 == 0 {
				continue
			}
			img.Pix[k], img.Pix[k+1], img.Pix[k+2] = 255, 255, 255
			if x < 60 && (y/20 == 2 || y/20 == 4) {
				img.Pix[k+2] = 0
			}
		}
	}
	g := DetectTableGrid(img)
	if g == nil {
		t.Fatal("grid missing")
	}
	for _, a := range g.Regions {
		if a.Bottom > a.Top+1 {
			t.Fatalf("unexpected span %+v", a)
		}
	}
}
