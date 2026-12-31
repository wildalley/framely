package desktop

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/assets"
)

func TestBrandMarkAndTrayIconShareSystemBluePalette(t *testing.T) {
	trayImg, err := png.Decode(bytes.NewReader(assets.TrayIcon))
	if err != nil {
		t.Fatalf("decode tray icon: %v", err)
	}
	var trayBlue, trayLight bool
	tb := trayImg.Bounds()
	for y := tb.Min.Y; y < tb.Max.Y; y++ {
		for x := tb.Min.X; x < tb.Max.X; x++ {
			r, g, b, a := trayImg.At(x, y).RGBA()
			if a < 0x8000 {
				continue
			}
			r8, g8, b8 := r>>8, g>>8, b>>8
			if b8 > 180 && r8 < 90 && b8 > g8+40 {
				trayBlue = true
			}
			if r8 > 235 && g8 > 238 && b8 > 242 {
				trayLight = true
			}
		}
	}
	if !trayBlue || !trayLight {
		t.Fatalf("tray icon should use light tile + system blue glyph (trayLight=%v trayBlue=%v)", trayLight, trayBlue)
	}

	tt := ui.NewTester(func(c *ui.Context) {
		panelTheme(c)
		ui.Box(c).Padding(8).Children(func() {
			brandMark(c, 28)
		})
	}, 44, 44)
	img := tt.Image()
	var markBlue bool
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			px := img.RGBAAt(x, y)
			if px.A > 200 && px.B > 180 && px.R < 90 && px.B > px.G+40 {
				markBlue = true
			}
		}
	}
	if !markBlue {
		t.Fatal("in-app brandMark did not render system blue glyph")
	}
}
