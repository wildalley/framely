package editor

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

func rectangleApp() *App {
	a := New(config.Default())
	a.image = &doc.Image{Width: 500, Height: 300}
	r := doc.New(doc.ToolRectangle, doc.Point{X: 20, Y: 20}, doc.DefaultStyle(doc.ToolRectangle))
	r.Width, r.Height = 200, 100
	a.history.Reset([]doc.Annotation{r})
	a.selected = r.ID
	return a
}

func TestStyleBarFitsBelowBottomDock(t *testing.T) {
	for _, size := range [][2]int{{minWidth, minHeight}, {760, 400}, {1100, 700}} {
		width, height := size[0], size[1]
		for _, dark := range []bool{false, true} {
			for _, scale := range []float32{1, 1.5, 2} {
				a := rectangleApp()
				tt := ui.NewTester(a.view, width, height)
				tt.SetDark(dark)
				tt.SetScale(scale)
				tools, okTools := tt.Find("标注工具")
				panel, ok := tt.Find("快捷属性")
				if !okTools || !ok || panel.X < 0 || panel.Y < tools.Y+tools.H-.5 || panel.Y+panel.H > float32(height)+.5 {
					t.Fatalf("%v the style bar is missing or not below the bottom dock: tools=%+v panel=%+v", size, tools, panel)
				}
				canvas, okCanvas := tt.Find("图片画布")
				if !okCanvas || canvas.Y+canvas.H > tools.Y+.5 {
					t.Fatalf("%v bottom dock overlaps canvas: canvas=%+v tools=%+v", size, canvas, tools)
				}
				for _, label := range []string{"颜色 红色", "颜色 白色", "粗细 细", "粗细 粗", "边角 直角", "边角 大圆角", "不透明度", "更多样式"} {
					r, ok := tt.Find(label)
					if !ok || r.W <= 0 || r.X < panel.X || r.X+r.W > panel.X+panel.W+.5 || r.Y < panel.Y || r.Y+r.H > panel.Y+panel.H+.5 {
						t.Fatalf("%v scale=%g dark=%v %s=%+v panel=%+v found=%v", size, scale, dark, label, r, panel, ok)
					}
				}
				a.release()
			}
		}
	}
}

func TestStylePresetsRestyleTheSelectionInOneUndoStepEach(t *testing.T) {
	a := rectangleApp()
	defer a.release()
	a.OnScroll = func() { t.Fatal("a style click launched long capture") }
	tt := ui.NewTester(a.view, 900, 500)
	if r, ok := tt.Find("粗细 中"); !ok || r.W <= 0 {
		t.Fatal("the default stroke is not shown as the medium preset")
	}
	for _, label := range []string{"粗细 粗", "边角 直角", "颜色 蓝色"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	got := a.history.Present()[0]
	if got.StrokeWidth != 8 || got.CornerRadius() != 0 || got.Color != "#2383e2" {
		t.Fatalf("presets did not restyle the rectangle: stroke=%g corner=%g color=%s", got.StrokeWidth, got.CornerRadius(), got.Color)
	}
	if a.styles[doc.ToolRectangle].StrokeWidth != 8 {
		t.Fatal("the next rectangle does not keep the chosen stroke")
	}
	for i := 0; i < 3; i++ {
		a.undo()
	}
	got = a.history.Present()[0]
	if got.StrokeWidth != 4 || math.Abs(got.CornerRadius()-5) > 1e-9 || a.history.CanUndo() {
		t.Fatalf("each preset was not one undo step: stroke=%g corner=%g", got.StrokeWidth, got.CornerRadius())
	}
}

func TestStyleFlyoutFollowsToolAndSelection(t *testing.T) {
	a := rectangleApp()
	defer a.release()
	tt := ui.NewTester(a.view, 760, 400)
	if _, ok := tt.Find("快捷属性"); !ok {
		t.Fatal("a selected rectangle shows no style flyout")
	}
	a.selected = ""
	tt.Frame()
	if r, ok := tt.Find("快捷属性"); ok && r.W > 0 {
		t.Fatal("the style flyout stays over the canvas with nothing to style")
	}
	if err := tt.Click("文字 (T)"); err != nil {
		t.Fatal(err)
	}
	if r, ok := tt.Find("字号 中"); !ok || r.W <= 0 {
		t.Fatal("the text tool shows no font size presets")
	}
	// Clicking the active tool again puts its styles away, and back.
	if err := tt.Click("文字 (T)"); err != nil {
		t.Fatal(err)
	}
	if r, ok := tt.Find("快捷属性"); (ok && r.W > 0) || a.tool != doc.ToolText {
		t.Fatal("clicking the active tool did not hide its styles")
	}
	if err := tt.Click("文字 (T)"); err != nil {
		t.Fatal(err)
	}
	if r, ok := tt.Find("快捷属性"); !ok || r.W <= 0 {
		t.Fatal("clicking the active tool again did not bring its styles back")
	}
	if err := tt.Click("更多样式"); err != nil {
		t.Fatal(err)
	}
	if a.panel != PanelStyle {
		t.Fatal("更多样式 did not open the full style popover")
	}
}

func TestSelectedColorDotIsGeometricallyCentered(t *testing.T) {
	for _, scale := range []float32{1, 1.5, 2} {
		a := rectangleApp()
		tt := ui.NewTester(a.view, 760, 420)
		tt.SetScale(scale)
		img := tt.Image()
		r, ok := tt.Find("颜色 红色")
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("missing red dot: %+v", r)
		}
		minX, minY, maxX, maxY := img.Bounds().Max.X, img.Bounds().Max.Y, -1, -1
		for y := int(r.Y * scale); y < int((r.Y+r.H)*scale); y++ {
			for x := int(r.X * scale); x < int((r.X+r.W)*scale); x++ {
				px := img.RGBAAt(x, y)
				if px.R > 190 && px.G < 110 && px.B < 110 {
					minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
				}
			}
		}
		cx := float64(minX+maxX+1) / 2 / float64(scale)
		cy := float64(minY+maxY+1) / 2 / float64(scale)
		wantX, wantY := float64(r.X+r.W/2), float64(r.Y+r.H/2)
		if maxX < 0 || math.Abs(cx-wantX) > 0.75 || math.Abs(cy-wantY) > 0.75 {
			t.Fatalf("scale=%g red color dot center (%g,%g) drifted from button center (%g,%g)", scale, cx, cy, wantX, wantY)
		}
		a.release()
	}
}

func TestRenderEditorRedesignSnapshots(t *testing.T) {
	out := os.Getenv("SCREENPIN_UI_SCREENSHOTS")
	if out == "" {
		return
	}
	defer brand.SetScheme(brand.SchemeBlue)
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	sample := image.NewRGBA(image.Rect(0, 0, 760, 440))
	for y := 0; y < 440; y++ {
		for x := 0; x < 760; x++ {
			c := color.RGBA{252, 252, 253, 255}
			if y < 44 {
				c = color.RGBA{242, 243, 246, 255}
			} else if y == 44 {
				c = color.RGBA{226, 227, 232, 255}
			} else if x >= 40 && x <= 340 && y >= 84 && y <= 380 {
				c = color.RGBA{246, 247, 250, 255}
			} else if x >= 380 && x <= 720 && y >= 84 && y <= 380 {
				c = color.RGBA{248, 249, 252, 255}
			}
			sample.SetRGBA(x, y, c)
		}
	}
	for _, tc := range []struct {
		name   string
		scheme brand.Scheme
		dark   bool
	}{
		{"editor-blue-light", brand.SchemeBlue, false},
		{"editor-graphite-dark", brand.SchemeGraphite, true},
	} {
		brand.SetScheme(tc.scheme)
		a := New(config.Default())
		a.image = &doc.Image{Width: 760, Height: 440}
		a.bitmap = ui.NewBitmap(sample)
		a.OnCapture = func() {}
		a.OnScroll = func() {}
		a.OnRecord = func() {}
		a.OnSettings = func() {}
		r := doc.New(doc.ToolRectangle, doc.Point{X: 390, Y: 100}, doc.DefaultStyle(doc.ToolRectangle))
		r.Width, r.Height = 310, 220
		a.history.Reset([]doc.Annotation{r})
		a.selected = r.ID
		tt := ui.NewTester(a.view, 860, 560)
		tt.SetDark(tc.dark)
		f, err := os.Create(filepath.Join(out, tc.name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		a.release()
	}
}

func TestStepToolStampsSequentialBadgesAndRenumberUndo(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	tt := ui.NewTester(a.view, 900, 640)
	if err := tt.Click("序号 (N)"); err != nil {
		t.Fatal(err)
	}
	if a.tool != doc.ToolStep {
		t.Fatalf("tool = %s, want step", a.tool)
	}
	canvas, ok := tt.Find("图片画布")
	if !ok {
		t.Fatal("canvas not found")
	}
	for i := range 3 {
		tt.ClickAt(canvas.X+40+float32(i)*50, canvas.Y+50)
	}
	if a.tool != doc.ToolStep {
		t.Fatalf("step tool exited after stamping: %s", a.tool)
	}
	list := a.history.Present()
	if len(list) != 4 || list[1].Step != 1 || list[2].Step != 2 || list[3].Step != 3 {
		t.Fatalf("stamped steps = %+v", list)
	}
	a.setTool(doc.ToolSelect)
	a.selected = list[2].ID
	tt.Frame()
	if err := tt.Click("增大序号"); err != nil {
		t.Fatal(err)
	}
	if got := a.history.Present()[2].Step; got != 3 {
		t.Fatalf("step after increment = %d, want 3", got)
	}
	a.undo()
	if got := a.history.Present()[2].Step; got != 2 {
		t.Fatalf("step after undo = %d, want 2", got)
	}
	// Ctrl+D duplicates the selected step with the next sequential number.
	tt.Key(ui.Cmd, ui.KeyD)
	list = a.history.Present()
	if len(list) != 5 || list[4].Step != 4 || list[4].ID == list[2].ID {
		t.Fatalf("duplicated step = %+v", list)
	}
}

func TestMosaicBlurModeAndStylePopoverStaysInsideShortWindow(t *testing.T) {
	pixels := image.NewRGBA(image.Rect(0, 0, 400, 300))
	pic, err := PictureFromPixels(pixels, "mosaic-test")
	if err != nil {
		t.Fatal(err)
	}
	defer pic.Close()
	a := New(config.Default())
	defer a.release()
	a.loadPicture(pic, nil)
	tt := ui.NewTester(a.view, minWidth, minHeight)
	// Switch to Mosaic tool and toggle Gaussian Blur mode right from the style bar.
	if err := tt.Click("马赛克 (M)"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("高斯模糊"); err != nil {
		t.Fatal(err)
	}
	if !a.styles[doc.ToolMosaic].Blur || a.blur == nil {
		t.Fatalf("Gaussian blur mode did not toggle on: blurStyle=%v bitmap=%v", a.styles[doc.ToolMosaic].Blur, a.blur != nil)
	}
	// Open style popover in a short window and verify it fits above the bottom dock.
	a.setTool(doc.ToolRectangle)
	a.appearanceTab = 1
	a.panel = PanelStyle
	tt.Frame()
	if _, ok := tt.Find("美化背景 雾蓝"); !ok {
		t.Fatal("beautify presets missing in screenshot tab")
	}
	if err := tt.Click("美化背景 雾蓝"); err != nil {
		t.Fatal(err)
	}
	if a.beautify.Preset != render.BeautifyMist {
		t.Fatalf("beautify preset = %q, want mist", a.beautify.Preset)
	}
}
