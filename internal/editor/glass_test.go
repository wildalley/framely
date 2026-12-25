package editor

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/ocr"
)

func dumpGlassPreview(t *testing.T, name string, tt *ui.Tester) {
	t.Helper()
	dir := os.Getenv("FRAMELY_GLASS_PREVIEW")
	if dir == "" {
		return
	}
	img := tt.Image()
	if img == nil {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestGlassModeRendersEditorStylePopoverAndOverlayCleanly(t *testing.T) {
	defer brand.SetGlass(false)
	brand.SetGlass(true)

	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		a, _ := textApp()
		a.tool = doc.ToolRectangle
		tt := ui.NewTester(a.view, 900, 620)
		tt.SetDark(dark)
		if img := tt.Image(); img == nil {
			t.Fatal("editor glass render failed")
		}
		dumpGlassPreview(t, "editor-glass-"+mode, tt)
		canvas, okCanvas := tt.Find("图片画布")
		tools, okTools := tt.Find("标注工具")
		panel, ok := tt.Find("快捷属性")
		if !okCanvas || !okTools || !ok {
			t.Fatalf("floating glass bars missing: canvas=%v tools=%v panel=%v", okCanvas, okTools, ok)
		}
		if canvas.Y+canvas.H > tools.Y+.5 || tools.Y-(canvas.Y+canvas.H) > float32(glassDockTopGap)+12 {
			t.Fatalf("glass toolbar should sit closely below canvas: canvas=%+v tools=%+v", canvas, tools)
		}
		if panel.Y < tools.Y+tools.H-.5 || panel.Y+panel.H > 620+.5 {
			t.Fatalf("floating glass style bar should sit below toolbar: tools=%+v panel=%+v", tools, panel)
		}
		if err := tt.Click("样式"); err != nil {
			t.Fatal(err)
		}
		if img := tt.Image(); img == nil {
			t.Fatal("editor glass popover render failed")
		}
		dumpGlassPreview(t, "editor-glass-popover-"+mode, tt)

		// Independent floating glass dock view (used by the attached Flyout).
		a.panel = PanelNone
		dockTT := ui.NewTester(a.glassDockView, 840, 120)
		dockTT.SetDark(dark)
		dockTools, okDockTools := dockTT.Find("标注工具")
		dockPanel, okDockPanel := dockTT.Find("快捷属性")
		if !okDockTools || !okDockPanel {
			t.Fatalf("external glass dock bars missing: tools=%v panel=%v", okDockTools, okDockPanel)
		}
		if dockTools.X < 20 || dockTools.X+dockTools.W > 840-20 {
			t.Fatalf("external glass toolbar clipped at flyout edges: tools=%+v", dockTools)
		}
		if dockPanel.Y < dockTools.Y+dockTools.H-.5 {
			t.Fatalf("external glass dock style bar should sit below toolbar: tools=%+v panel=%+v", dockTools, dockPanel)
		}

		// Selection overlay action bar in glass mode.
		_, _, overlayTT := actionPicker()
		overlayTT.SetDark(dark)
		dragPick(overlayTT, 120, 100, 420, 320)
		if _, ok := overlayTT.Find("选区操作"); !ok {
			t.Fatal("overlay glass action bar missing")
		}
		if img := overlayTT.Image(); img == nil {
			t.Fatal("overlay glass render failed")
		}
	}
}

func TestGlassExternalDockTooltipsAreNotSquished(t *testing.T) {
	defer brand.SetGlass(false)
	brand.SetGlass(true)

	measureTip := func(tt *ui.Tester, targetLabel string) (ui.Rect, int) {
		t.Helper()
		r, ok := tt.Find(targetLabel)
		if !ok {
			t.Fatalf("button %q not found", targetLabel)
		}
		tt.Move(0, 0)
		tt.Advance(time.Second)
		tt.Move(r.X+r.W/2, r.Y+r.H/2)
		tt.Advance(time.Second)
		var tips []ui.AccessInfo
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleTooltip {
				tips = append(tips, info)
			}
		}
		if len(tips) == 0 {
			t.Fatalf("expected tooltip for %q, found none (texts=%v)", targetLabel, tt.Texts())
		}
		return tips[0].Bounds, len(tips)
	}

	cases := []struct {
		name    string
		setup   func(*App)
		targets []string
	}{
		{
			name: "select-mode-no-stylebar",
			setup: func(a *App) {
				a.tool = doc.ToolSelect
				a.selected = ""
				a.panel = PanelNone
			},
			targets: []string{"选择 (V)", "画笔 (P)", "样式", "缩放比例", "识别文字", "关闭图片"},
		},
		{
			name: "style-popover-open-hides-stylebar",
			setup: func(a *App) {
				a.tool = doc.ToolText
				a.panel = PanelStyle
			},
			targets: []string{"画笔 (P)", "样式", "缩放比例", "识别文字", "关闭图片"},
		},
		{
			name: "stylebar-open",
			setup: func(a *App) {
				a.tool = doc.ToolText
				a.panel = PanelNone
			},
			targets: []string{"画笔 (P)", "样式", "识别文字", "更多样式"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := textApp()
			a.OnOCRResult = func(ocr.Result) {}
			tc.setup(a)

			dockTT := ui.NewTester(a.glassDockView, 840, glassDockMinHeight)
			tallTT := ui.NewTester(a.glassDockView, 840, 320)

			if dockRoot, ok := tallTT.Find("玻璃工具栏"); !ok {
				t.Fatal("external glass dock root missing")
			} else if dockRoot.H < float32(glassDockMinHeight)-0.5 {
				t.Fatalf("external glass dock shrank below min height: got=%v min=%d", dockRoot.H, glassDockMinHeight)
			}

			for _, label := range tc.targets {
				got, count := measureTip(dockTT, label)
				want, tallCount := measureTip(tallTT, label)
				if count != 1 || tallCount != 1 {
					t.Errorf("%s: expected 1 tooltip, got dock=%d tall=%d", label, count, tallCount)
				}
				if got.H < 20 || got.H < want.H-1 {
					t.Errorf("%s: tooltip height clipped: got=%+v want=%+v", label, got, want)
				}
				if got.Y < 0 || got.Y+got.H > float32(glassDockMinHeight)+0.5 {
					t.Errorf("%s: tooltip outside dock bounds [0,%d]: got=%+v", label, glassDockMinHeight, got)
				}
			}
		})
	}
}

func TestGlassExternalDockFitsAllPrimaryButtonsAtWideWidth(t *testing.T) {
	defer brand.SetGlass(false)
	brand.SetGlass(true)

	a, _ := textApp()
	defer a.release()
	a.OnCapture = func() {}
	a.OnScroll = func() {}
	a.OnRecord = func() {}
	a.OnSettings = func() {}
	a.OnOCRResult = func(ocr.Result) {}

	dockTT := ui.NewTester(a.glassDockView, 1060, glassDockMinHeight)
	for _, label := range []string{"钉在屏幕上", "保存图片 (" + commandKey() + "+S)", "新截图", "长截图", "录屏", "设置与快捷键", "复制", "关闭图片"} {
		if !visible(dockTT, label, 1060, glassDockMinHeight) {
			r, ok := dockTT.Find(label)
			t.Fatalf("expected %q to stay directly visible on 1060px glass dock (found=%v rect=%+v)", label, ok, r)
		}
	}
}
