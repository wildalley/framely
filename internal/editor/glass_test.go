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
		if _, ok := tt.Find("快捷属性"); !ok {
			t.Fatal("floating glass style bar missing")
		}
		if err := tt.Click("样式"); err != nil {
			t.Fatal(err)
		}
		if img := tt.Image(); img == nil {
			t.Fatal("editor glass popover render failed")
		}
		dumpGlassPreview(t, "editor-glass-popover-"+mode, tt)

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
