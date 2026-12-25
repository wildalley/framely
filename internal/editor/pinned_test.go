package editor

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
)

func TestPinnedImageHasNoChromeUntilHovered(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	a.pinned, a.selected = true, ""
	tt := ui.NewTester(a.view, 500, 300)
	for _, label := range []string{"标注工具", "图片操作", "钉图操作"} {
		if r, ok := tt.Find(label); ok && r.W > 0 {
			t.Fatalf("a pinned image shows %s before the pointer rests on it", label)
		}
	}
	tt.Move(250, 150)
	bar, ok := tt.Find("钉图操作")
	if !ok || bar.W <= 0 || bar.Y+bar.H > 300 || bar.X < 0 || bar.X+bar.W > 500 {
		t.Fatalf("hovering shows no bar inside the image: %+v", bar)
	}
	if err := tt.Click("关闭图片"); err != nil {
		t.Fatal(err)
	}
	if !a.closed {
		t.Fatal("the pinned bar's close only hid the image")
	}
}

func TestPinnedImageZoomsWithTheWheelAndIgnoresToolKeys(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	a.pinned, a.selected, a.zoom = true, "", 1
	tt := ui.NewTester(a.view, 500, 300)
	tt.Wheel(250, 150, 0, -1)
	if a.zoom <= 1 {
		t.Fatalf("the wheel did not zoom the pinned image: %g", a.zoom)
	}
	tt.Key(0, ui.KeyR)
	if a.tool != doc.ToolSelect {
		t.Fatal("a tool key changed the tool of a pinned image")
	}
}

func TestTinyPinnedImageLeavesActionsToItsMenu(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	a.pinned, a.selected = true, ""
	tt := ui.NewTester(a.view, 100, 40)
	tt.Move(50, 20)
	if r, ok := tt.Find("钉图操作"); ok && r.W > 0 {
		t.Fatal("the hover bar covers a tiny pinned image")
	}
	tt.RightClickAt(50, 20)
	if len(tt.Menu()) == 0 {
		t.Fatal("a tiny pinned image has no menu")
	}
}

func TestPinnedActionsStayAvailableFromKeyboard(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	a.pinned, a.selected = true, ""
	tt := ui.NewTester(a.view, 500, 300)
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("钉住的图片") {
		t.Fatal("pinned image cannot receive keyboard focus")
	}
	if r, ok := tt.Find("钉图操作"); !ok || r.W <= 0 {
		t.Fatal("keyboard focus did not reveal actions")
	}
	tt.Key(0, ui.KeyTab)
	if !tt.Focused("编辑（双击图片）") {
		t.Fatal("Tab could not reach the revealed toolbar")
	}
	tt.Move(-10, -10)
	if r, ok := tt.Find("钉图操作"); !ok || r.W <= 0 {
		t.Fatal("pointer leaving removed focused actions")
	}
}

func TestTinyPinnedImageOpensMenuFromKeyboard(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	a.pinned, a.selected = true, ""
	tt := ui.NewTester(a.view, 100, 40)
	tt.Key(0, ui.KeyTab)
	tt.Key(ui.Shift, ui.KeyF10)
	if len(tt.Menu()) == 0 {
		t.Fatal("tiny pinned image has no keyboard menu")
	}
	if err := tt.ChooseMenuItem("关闭图片"); err != nil {
		t.Fatal(err)
	}
	if !a.closed {
		t.Fatal("keyboard menu did not close the image")
	}
}

func TestPinnedImageOpacityAndClickThrough(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	a.pinned, a.selected = true, ""
	var stateChanges int
	a.OnPinState = func() { stateChanges++ }
	tt := ui.NewTester(a.view, 500, 300)
	a.SetPinOpacity(0.75)
	if a.PinOpacity() != 0.75 {
		t.Fatalf("opacity = %g, want 0.75", a.PinOpacity())
	}
	// Clamps to [0.20, 1.0].
	a.SetPinOpacity(0.05)
	if a.PinOpacity() != 0.20 {
		t.Fatalf("clamped opacity = %g, want 0.20", a.PinOpacity())
	}
	tt.Move(250, 150)
	if err := tt.Click("恢复不透明度"); err != nil {
		t.Fatal(err)
	}
	if a.PinOpacity() != 1 {
		t.Fatalf("reset opacity = %g, want 1", a.PinOpacity())
	}
	tt.RightClickAt(250, 150)
	if err := tt.ChooseMenuItem("鼠标穿透"); err != nil {
		t.Fatal(err)
	}
	if !a.ClickThrough() || stateChanges == 0 {
		t.Fatalf("click-through = %v stateChanges=%d", a.ClickThrough(), stateChanges)
	}
	a.SetClickThrough(false)
	if a.ClickThrough() {
		t.Fatal("click-through did not disable")
	}
}

func TestGlassDockPinAndCloseButtonsDoNotPanic(t *testing.T) {
	defer brand.SetGlass(false)
	brand.SetGlass(true)

	a, _ := textApp()
	defer a.release()
	dockTT := ui.NewTester(a.glassDockView, 840, 120)
	if err := dockTT.Click("钉在屏幕上"); err != nil {
		t.Fatal(err)
	}
	if a.usesExternalDock() {
		t.Fatal("pinned or headless image must not report an active external dock")
	}
	if err := dockTT.Click("关闭图片"); err != nil {
		t.Fatal(err)
	}
	if !a.closed {
		t.Fatal("closing from glass dock did not close headless editor")
	}
}

func TestPinnedImageDragSurfaceDoesNotBlockFocusOrHover(t *testing.T) {
	a, _ := textApp()
	defer a.release()
	a.pinned, a.selected = true, ""
	tt := ui.NewTester(a.view, 500, 300)
	// Clicking the pinned image focuses the outer focusable container while
	// leaving the drag surface free of Focusable so MyGo starts window drag.
	tt.ClickAt(250, 120)
	if !tt.Focused("钉住的图片") {
		t.Fatal("clicking pinned image did not focus pinned container")
	}
	if r, ok := tt.Find("钉图操作"); !ok || r.W <= 0 {
		t.Fatal("hovering/clicking pinned image did not show pin capsule")
	}
	// Right-click still reaches the outer context menu through the drag surface.
	tt.RightClickAt(250, 120)
	if len(tt.Menu()) == 0 {
		t.Fatal("right-clicking pinned drag surface did not open context menu")
	}
}
