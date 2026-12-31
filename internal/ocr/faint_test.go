package ocr

import (
	"image"
	"image/color"
	"testing"
)

func TestFaintGridWithoutOuterFrame(t *testing.T) {
	const w, h = 361, 161
	for _, title := range []bool{false, true} {
		im := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				v := uint8(255)
				if (y > 0 && y < h-1 && y%20 == 0) || (x > 0 && x < w-1 && x%60 == 0 && (!title || y >= 20)) {
					v = 218
				}
				im.SetRGBA(x, y, color.RGBA{v, v, v, 255})
			}
		}
		g := DetectTableGrid(im)
		if g == nil || len(g.HLines) != 9 || len(g.VLines) != 7 {
			t.Fatalf("title=%v grid=%+v", title, g)
		}
		first := lineBox("标题", 150, 2, 210, 17)
		span := 6
		if !title {
			first = lineBox("编号", 4, 2, 46, 17)
			span = 1
		}
		tab := ExtractTable([]Line{first, lineBox("姓名", 4, 22, 46, 37), lineBox("金额", 305, 22, 350, 37), lineBox("100", 305, 142, 350, 157)}, g)
		if tab.NumRows() != 8 || tab.NumCols() != 6 || tab.Rows[0][0].ColSpan != span || tab.Rows[1][0].Text != "姓名" || tab.Rows[7][5].Text != "100" || tab.Rows[5][3].Covered {
			t.Fatal(tab)
		}
	}
}
