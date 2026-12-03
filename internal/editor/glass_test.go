package editor

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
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
