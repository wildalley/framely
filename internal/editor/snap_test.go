package editor

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/doc"
)

func fillRect(img *image.RGBA, r image.Rectangle, c color.RGBA) {
	b := r.Intersect(img.Bounds())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.SetRGBA(x, y, c)
		}
	}
}

func strokeRect(img *image.RGBA, r image.Rectangle, c color.RGBA, thickness int) {
	fillRect(img, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+thickness), c)
	fillRect(img, image.Rect(r.Min.X, r.Max.Y-thickness, r.Max.X, r.Max.Y), c)
	fillRect(img, image.Rect(r.Min.X, r.Min.Y, r.Min.X+thickness, r.Max.Y), c)
	fillRect(img, image.Rect(r.Max.X-thickness, r.Min.Y, r.Max.X, r.Max.Y), c)
}

func TestAutoSnapDetectsNestedWindowAndCardAndCyclesWithWheelAndTab(t *testing.T) {
	// 1600x1000 physical image on an 800x500 (2x HiDPI) display.
	full := image.NewRGBA(image.Rect(0, 0, 1600, 1000))
	// Wallpaper background
	fillRect(full, full.Bounds(), color.RGBA{34, 40, 52, 255})
	// App window at DIP (100, 60, 600x380) -> physical (200, 120, 1400, 880)
	winRect := image.Rect(200, 120, 1400, 880)
	fillRect(full, winRect, color.RGBA{248, 249, 251, 255})
	strokeRect(full, winRect, color.RGBA{180, 188, 198, 255}, 2)
	// Inner white card at DIP (160, 120, 260x180) -> physical (320, 240, 840, 600)
	cardRect := image.Rect(320, 240, 840, 600)
	fillRect(full, cardRect, color.RGBA{255, 255, 255, 255})
	strokeRect(full, cardRect, color.RGBA{200, 206, 214, 255}, 2)

	display := mygo.Display{Bounds: mygo.Rectangle{Width: 800, Height: 500}, ScaleFactor: 2}
	v := &pickView{display: display, crop: full.Bounds()}
	v.snapIdx.Store(newSnapIndex(full, v.crop, display, nil))

	s := &pick{
		full:      full,
		bitmap:    ui.NewBitmap(full).Pixelated(),
		result:    make(chan pickResult, 1),
		snapReady: true,
		opts:      PickOptions{Minimum: image.Pt(4, 4), Actions: true, Text: true},
	}
	tt := ui.NewTester(func(c *ui.Context) { s.view(c, v) }, 800, 500)

	// Hover inside the inner card (DIP 250, 200).
	tt.Move(250, 200)
	if !s.snapShown || len(s.snapCands) < 3 {
		t.Fatalf("expected nested snap candidates (card -> window -> screen), got shown=%v cands=%+v", s.snapShown, s.snapCands)
	}
	// Candidate 0 should be the inner card (~160, 120, 260, 180).
	wantCard := doc.Rect{X: 160, Y: 120, W: 260, H: 180}
	if !rectClose(s.snap, wantCard, 4) {
		t.Fatalf("innermost snap = %+v, want ~%+v (all: %+v)", s.snap, wantCard, s.snapCands)
	}

	// Scroll down (expand outward) to the outer window (~100, 60, 600, 380).
	if !s.input(v, ui.InputEvent{Kind: ui.InputScroll, X: 250, Y: 200, DY: 1}, 800, 500) {
		t.Fatal("scroll event was not handled for snap cycling")
	}
	wantWin := doc.Rect{X: 100, Y: 60, W: 600, H: 380}
	if !rectClose(s.snap, wantWin, 4) {
		t.Fatalf("expanded snap = %+v, want ~%+v (all: %+v)", s.snap, wantWin, s.snapCands)
	}

	// Tab advances to full screen, Shift+Tab goes back to window.
	tt.Key(0, ui.KeyTab)
	if !rectClose(s.snap, doc.Rect{X: 0, Y: 0, W: 800, H: 500}, 2) {
		t.Fatalf("Tab snap = %+v, want full display", s.snap)
	}
	tt.Key(ui.Shift, ui.KeyTab)
	if !rectClose(s.snap, wantWin, 4) {
		t.Fatalf("Shift+Tab snap = %+v, want window", s.snap)
	}

	// Single click locks the currently highlighted window into adjusting mode.
	tt.Press(250, 200)
	tt.Release(250, 200)
	if !s.adjusting || !rectClose(s.sel, wantWin, 4) {
		t.Fatalf("single click did not select snapped window: adjusting=%v sel=%+v", s.adjusting, s.sel)
	}
	if _, ok := tt.Find("选区操作"); !ok {
		t.Fatal("expected action bar after single-click snap selection")
	}

	// Manual drag still overrides cleanly after right-clicking to reset.
	s.input(v, ui.InputEvent{Kind: ui.InputPointerDown, Button: 1, X: 250, Y: 200}, 800, 500)
	if s.adjusting || !s.snapShown {
		t.Fatalf("right click should return to hover snap: adjusting=%v snapShown=%v", s.adjusting, s.snapShown)
	}
	dragPick(tt, 40, 40, 140, 140)
	if !s.adjusting || math.Abs(s.sel.X-40) > 1 || math.Abs(s.sel.W-100) > 1 {
		t.Fatalf("manual drag failed after snap: sel=%+v", s.sel)
	}
}

func TestAutoSnapSingleClickConfirmsDirectlyWithoutActions(t *testing.T) {
	full := image.NewRGBA(image.Rect(0, 0, 800, 600))
	fillRect(full, full.Bounds(), color.RGBA{240, 242, 245, 255})
	box := image.Rect(150, 100, 550, 400)
	fillRect(full, box, color.RGBA{255, 255, 255, 255})
	strokeRect(full, box, color.RGBA{120, 130, 145, 255}, 2)

	display := mygo.Display{Bounds: mygo.Rectangle{Width: 800, Height: 600}, ScaleFactor: 1}
	v := &pickView{display: display, crop: full.Bounds()}
	v.snapIdx.Store(newSnapIndex(full, v.crop, display, nil))

	s := &pick{
		full:      full,
		bitmap:    ui.NewBitmap(full).Pixelated(),
		result:    make(chan pickResult, 1),
		snapReady: true,
		opts:      PickOptions{Minimum: image.Pt(4, 4), Actions: false},
	}
	tt := ui.NewTester(func(c *ui.Context) { s.view(c, v) }, 800, 600)
	tt.Move(300, 250)
	tt.Press(300, 250)
	tt.Release(300, 250)
	choice := waitPick(t, s)
	if choice.err != nil {
		t.Fatalf("unexpected error: %v", choice.err)
	}
	if math.Abs(float64(choice.Region.Min.X-150)) > 3 || math.Abs(float64(choice.Region.Dx()-400)) > 6 {
		t.Fatalf("direct click snap region = %v, want ~%v", choice.Region, box)
	}
}

func fillRoundedCard(img *image.RGBA, r image.Rectangle, radius int, fill, border color.RGBA) {
	rad := float64(radius)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			dx, dy := 0.0, 0.0
			if x < r.Min.X+radius {
				dx = float64(r.Min.X+radius-x) - 0.5
			} else if x >= r.Max.X-radius {
				dx = float64(x-(r.Max.X-radius)) + 0.5
			}
			if y < r.Min.Y+radius {
				dy = float64(r.Min.Y+radius-y) - 0.5
			} else if y >= r.Max.Y-radius {
				dy = float64(y-(r.Max.Y-radius)) + 0.5
			}
			dist := math.Hypot(dx, dy)
			if dist > rad {
				continue
			}
			onEdge := dist >= rad-1.2 || x == r.Min.X || x == r.Max.X-1 || y == r.Min.Y || y == r.Max.Y-1
			if onEdge {
				img.SetRGBA(x, y, border)
			} else {
				img.SetRGBA(x, y, fill)
			}
		}
	}
}

func TestAutoSnapDetectsRoundedWindowWithFaint1pxBorderOn2xHiDPI(t *testing.T) {
	// 2048x950 (2x HiDPI -> ds=2) with a large 16px-radius rounded window having
	// a subtle 1px border (diff = 9 on bottom edge!) and a rounded inner card.
	full := image.NewRGBA(image.Rect(0, 0, 2048, 950))
	fillRect(full, full.Bounds(), color.RGBA{255, 255, 255, 255})
	// Soft shadow halo outside window
	fillRoundedCard(full, image.Rect(42, 42, 2006, 932), 20, color.RGBA{236, 237, 240, 255}, color.RGBA{244, 244, 246, 255})
	// Outer window: light grey canvas inside, faint 1px border (diff=9 vs canvas!)
	outer := image.Rect(48, 48, 2000, 926)
	fillRoundedCard(full, outer, 18, color.RGBA{233, 235, 238, 255}, color.RGBA{224, 225, 229, 255})
	// Inner rounded white browser card
	inner := image.Rect(548, 334, 1590, 796)
	fillRoundedCard(full, inner, 16, color.RGBA{255, 255, 255, 255}, color.RGBA{214, 217, 222, 255})

	display := mygo.Display{Bounds: mygo.Rectangle{Width: 1024, Height: 475}, ScaleFactor: 2}
	idx := newSnapIndex(full, full.Bounds(), display, nil)

	// Hover inside inner card -> should detect BOTH inner card and outer rounded window.
	cands := idx.Candidates(500, 280, full, image.Pt(4, 4))
	wantInner := doc.Rect{X: 274, Y: 167, W: 521, H: 231}
	wantOuter := doc.Rect{X: 24, Y: 24, W: 976, H: 439}
	foundInner, foundOuter := false, false
	for _, c := range cands {
		if rectClose(c, wantInner, 6) {
			foundInner = true
		}
		if rectClose(c, wantOuter, 8) {
			foundOuter = true
		}
	}
	if !foundInner || !foundOuter {
		t.Fatalf("missing rounded candidates: inner=%v outer=%v cands=%+v", foundInner, foundOuter, cands)
	}
}

func TestAutoSnapProbeRealImage(t *testing.T) {
	path := os.Getenv("FRAMELY_TEST_SNAP_IMG")
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	rgba := image.NewRGBA(src.Bounds())
	draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)
	w, h := rgba.Bounds().Dx(), rgba.Bounds().Dy()
	display := mygo.Display{Bounds: mygo.Rectangle{Width: w, Height: h}, ScaleFactor: 1}
	idx := newSnapIndex(rgba, rgba.Bounds(), display, nil)
	for _, pt := range [][2]float64{{150, 250}, {360, 300}, {600, 300}, {500, 120}} {
		cands := idx.Candidates(pt[0], pt[1], rgba, image.Pt(4, 4))
		t.Logf("pt=(%.0f,%.0f) -> %d cands: %+v", pt[0], pt[1], len(cands), cands)
	}
}

func TestAutoSnapWorstCaseBusy2KStaysFast(t *testing.T) {
	// Simulate a very dense 2560x1440 desktop filled with dozens of nested
	// gridlines and high-frequency text/photo noise to ensure hover latency
	// never freezes the UI thread.
	full := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	for y := 0; y < 1440; y++ {
		for x := 0; x < 2560; x++ {
			v := uint8(((x*13 ^ y*29) & 0xFF))
			if x%40 == 0 || y%40 == 0 {
				v = 200
			}
			full.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	display := mygo.Display{Bounds: mygo.Rectangle{Width: 1280, Height: 720}, ScaleFactor: 2}
	t0 := time.Now()
	idx := newSnapIndex(full, full.Bounds(), display, nil)
	buildDur := time.Since(t0)

	t1 := time.Now()
	for i := range 20 {
		_ = idx.Candidates(float64(100+i*50), float64(100+i*25), full, image.Pt(4, 4))
	}
	avgQuery := time.Since(t1) / 20
	t.Logf("2560x1440 worst-case build=%v avgQuery=%v", buildDur, avgQuery)
	if avgQuery > 25*time.Millisecond {
		t.Fatalf("Candidates too slow on busy 2K screen: avg=%v", avgQuery)
	}
}

func TestAutoSnapFiltersOccludedLowerZNativeWindows(t *testing.T) {
	full := image.NewRGBA(image.Rect(0, 0, 800, 600))
	fillRect(full, full.Bounds(), color.RGBA{240, 240, 240, 255})
	display := mygo.Display{Bounds: mygo.Rectangle{Width: 800, Height: 600}, ScaleFactor: 1}
	// Z-order top to bottom: front covers hidden completely; back extends outside front.
	front := image.Rect(100, 100, 500, 400)
	hidden := image.Rect(140, 140, 420, 340)
	back := image.Rect(50, 50, 700, 550)
	idx := newSnapIndex(full, full.Bounds(), display, []image.Rectangle{front, hidden, back})

	cands := idx.Candidates(250, 250, full, image.Pt(4, 4))
	wantHidden := doc.Rect{X: 140, Y: 140, W: 280, H: 200}
	wantFront := doc.Rect{X: 100, Y: 100, W: 400, H: 300}
	wantBack := doc.Rect{X: 50, Y: 50, W: 650, H: 500}
	var gotFront, gotBack bool
	for _, c := range cands {
		if rectClose(c, wantHidden, 4) {
			t.Fatalf("occluded background window leaked into candidates: %+v", cands)
		}
		if rectClose(c, wantFront, 4) {
			gotFront = true
		}
		if rectClose(c, wantBack, 4) {
			gotBack = true
		}
	}
	if !gotFront || !gotBack {
		t.Fatalf("expected foreground and partially-visible outer window, got front=%v back=%v cands=%+v", gotFront, gotBack, cands)
	}
}

func TestAutoSnapAltDisablesSnapResizeSnapsEdgesAndCtrlArrowsResize(t *testing.T) {
	full := image.NewRGBA(image.Rect(0, 0, 800, 600))
	fillRect(full, full.Bounds(), color.RGBA{240, 242, 245, 255})
	win := image.Rect(100, 80, 500, 380)
	fillRect(full, win, color.RGBA{255, 255, 255, 255})
	strokeRect(full, win, color.RGBA{80, 90, 100, 255}, 2)

	display := mygo.Display{Bounds: mygo.Rectangle{Width: 800, Height: 600}, ScaleFactor: 1}
	v := &pickView{display: display, crop: full.Bounds()}
	v.snapIdx.Store(newSnapIndex(full, v.crop, display, []image.Rectangle{win}))

	s := &pick{
		full:      full,
		bitmap:    ui.NewBitmap(full).Pixelated(),
		result:    make(chan pickResult, 1),
		snapReady: true,
		opts:      PickOptions{Minimum: image.Pt(4, 4), Actions: true},
	}

	// Normal hover activates snap; holding Alt hides it; releasing Alt restores it.
	s.input(v, ui.InputEvent{Kind: ui.InputPointerMove, X: 250, Y: 200}, 800, 600)
	if !s.snapShown {
		t.Fatal("expected hover snap without Alt")
	}
	s.input(v, ui.InputEvent{Kind: ui.InputPointerMove, X: 255, Y: 200, Mods: ui.Alt}, 800, 600)
	if s.snapShown {
		t.Fatal("expected Alt to temporarily hide auto-snap")
	}
	s.input(v, ui.InputEvent{Kind: ui.InputPointerMove, X: 255, Y: 200}, 800, 600)
	if !s.snapShown {
		t.Fatal("expected auto-snap to resume once Alt is released")
	}

	// Lock a selection and drag its right handle within 3 DIPs of win's right edge (500):
	// magnetic snap pulls it flush to 500; holding Alt keeps exact cursor X=497.
	s.startAdjusting(v, doc.Rect{X: 150, Y: 120, W: 300, H: 200})
	s.input(v, ui.InputEvent{Kind: ui.InputPointerDown, X: 450, Y: 220}, 800, 600)
	s.input(v, ui.InputEvent{Kind: ui.InputPointerMove, X: 497, Y: 220}, 800, 600)
	if math.Abs((s.sel.X+s.sel.W)-500) > 1 {
		t.Fatalf("expected magnetic edge snap to 500, got right=%g", s.sel.X+s.sel.W)
	}
	s.input(v, ui.InputEvent{Kind: ui.InputPointerMove, X: 497, Y: 220, Mods: ui.Alt}, 800, 600)
	if math.Abs((s.sel.X+s.sel.W)-497) > 0.5 {
		t.Fatalf("expected Alt to bypass magnetic snap, got right=%g", s.sel.X+s.sel.W)
	}
	s.input(v, ui.InputEvent{Kind: ui.InputPointerUp, X: 497, Y: 220, Mods: ui.Alt}, 800, 600)

	// Ctrl+Arrow resizes width/height by 1 DIP; Ctrl+Shift+Arrow by 10 DIPs.
	origW, origH := s.sel.W, s.sel.H
	s.input(v, ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyRight, Mods: ui.Cmd}, 800, 600)
	s.input(v, ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyDown, Mods: ui.Cmd | ui.Shift}, 800, 600)
	if math.Abs(s.sel.W-(origW+1)) > 0.01 || math.Abs(s.sel.H-(origH+10)) > 0.01 {
		t.Fatalf("expected Ctrl+Arrow resize (+1,+10), got W=%g->%g H=%g->%g", origW, s.sel.W, origH, s.sel.H)
	}
}
