package ocr

import (
	"image"
	"image/color"
	"testing"
)

// Visibility of grid rules, not occupancy, determines the size of these
// sheets. There are no recognized boxes in any of the last three fields.
func TestSparseGridKeepsEmptyRecords(t *testing.T) {
	const w, h = 241, 161
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			shade := uint8(255)
			if x < 60 && y > 20 {
				shade = 184
			}
			if x%60 == 0 || y == 0 || y == h-1 || y == 60 || y == 120 || x >= 60 && y%20 == 0 || x < 60 && (y == 19 || y == 21) {
				shade = 20
			}
			im.SetRGBA(x, y, color.RGBA{shade, shade, shade, 255})
		}
	}
	lines := []Line{lineBox("序号", 5, 1, 45, 23), lineBox("事项", 66, 0, 110, 23), lineBox("开始", 115, 0, 166, 22), lineBox("完成", 174, 0, 220, 24), lineBox("1", 18, 30, 39, 50), lineBox("2", 18, 78, 39, 102), lineBox("3", 18, 130, 39, 150)}
	grid := DetectTableGrid(im)
	tab := ExtractTable(lines, grid)
	if tab.NumRows() != 8 || tab.NumCols() != 4 || tab.Rows[0][3].Text != "完成" || tab.Rows[3][0].Text != "2" || tab.Rows[3][0].RowSpan != 3 || !tab.Rows[5][0].Covered || tab.Rows[7][3].Covered {
		t.Fatal(tab)
	}
}

func TestSparseGridSecondHeader(t *testing.T) {
	const w, h = 241, 121
	lum := make([]byte, w*h)
	for i := range lum {
		x, y := i%w, i/w
		if x == 0 || x == w-1 || y%20 == 0 || y > 20 && x%60 == 0 {
			lum[i] = 205
		} else {
			lum[i] = 255
		}
	}
	// The middle divider is too short for the global detector.
	g := &TableGrid{Width: w, Height: h, HLines: []int{20, 40, 60, 80, 100}, VLines: []int{60, 180}}
	grid := sparseGrid(lum, g)
	if grid == nil {
		t.Fatal("missing title")
	}
	lines := []Line{lineBox("报表", 94, 0, 146, 25), lineBox("地区", 3, 16, 43, 43), lineBox("甲", 60, 15, 99, 43), lineBox("乙", 119, 17, 156, 42), lineBox("丙", 181, 12, 222, 41)}
	tab := ExtractTable(lines, grid)
	if tab.NumCols() != 4 || tab.NumRows() != 6 || tab.Rows[0][0].ColSpan != 4 || tab.Rows[0][0].Text != "报表" || tab.Rows[1][2].Text != "乙" || tab.Rows[1][3].Covered {
		t.Fatal(tab)
	}
	for y := 21; y < 40; y++ {
		lum[y*w+120] = 255
	}
	if sparseGrid(lum, g) != nil {
		t.Fatal("missing body divider")
	}
}

func TestSparseGridRedSelection(t *testing.T) {
	const w, h = 181, 151
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			shade := uint8(255)
			if x < 60 && y > 24 {
				shade = 195
			}
			if x%60 == 0 || y == 24 || y == 60 || y == 114 || x > 120 && y >= 24 && (y-24)%18 == 0 {
				shade = 45
			}
			im.SetRGBA(x, y, color.RGBA{shade, shade, shade, 255})
			if x < 3 || x >= w-3 || y < 3 || y >= h-3 {
				im.SetRGBA(x, y, color.RGBA{255, 0, 0, 255})
			}
		}
	}
	for x := 68; x < 116; x++ {
		im.SetRGBA(x, 100-x/2, color.RGBA{255, 0, 0, 255})
	}
	grid := DetectTableGrid(im)
	if grid == nil || len(grid.HLines) != 9 || len(grid.VLines) != 4 {
		t.Fatal(grid)
	}
	tab := ExtractTable([]Line{lineBox("序号", 8, 0, 43, 25), lineBox("分组", 65, 0, 109, 25), lineBox("甲组", 67, 33, 108, 55), lineBox("乙组", 65, 77, 109, 101)}, grid)
	if tab.NumRows() != 8 || tab.Rows[1][1].RowSpan != 2 || tab.Rows[3][1].RowSpan != 3 || tab.Rows[3][1].Text != "乙组" || tab.Rows[6][0].RowSpan != 2 {
		t.Fatal(tab)
	}
}
