package editor

import (
	"image"
	"math"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

// dockRevision snapshots every piece of editor state that can affect either
// the canvas window or the external floating glass toolbar so changes in one
// window immediately invalidate the other without repaint loops.
type dockRevision struct {
	tool         doc.Tool
	selected     string
	cropping     bool
	cropRect     image.Rectangle
	panel        Panel
	styleHidden  bool
	style        doc.Style
	hasStyle     bool
	selStep      int
	zoom         int
	displayZoom  int
	busy         bool
	ocrRunning   bool
	pinned       bool
	canUndo      bool
	canRedo      bool
	historyCount int
	beautify     render.BeautifyPreset
	format       render.Format
	glass        bool
	dark         bool
}

func (a *App) uiRevision() dockRevision {
	r := dockRevision{
		tool:         a.tool,
		selected:     a.selected,
		cropping:     a.cropping,
		cropRect:     a.cropRect,
		panel:        a.panel,
		styleHidden:  a.styleHidden,
		zoom:         int(math.Round(a.zoom * 1000)),
		displayZoom:  int(math.Round(a.displayZoom * 1000)),
		busy:         a.busy,
		ocrRunning:   a.ocrRunning,
		pinned:       a.pinned,
		canUndo:      a.history.CanUndo() || a.cropUndo != nil,
		canRedo:      a.history.CanRedo(),
		historyCount: len(a.history.Present()),
		beautify:     a.beautify.Preset,
		format:       a.exportFormat,
		glass:        brand.Glass(),
	}
	if s := a.activeStyle(); s != nil {
		r.style = *s
		r.hasStyle = true
	}
	if sel := a.selectedAnnotation(); sel != nil {
		r.selStep = sel.Step
	}
	return r
}

// usesExternalDock reports whether the editor renders its Glass toolbar in an
// independent transparent Flyout attached below the screenshot window so the
// screenshot window carries no extra chrome or empty corners.
func (a *App) usesExternalDock() bool {
	return brand.Glass() && a.win != nil && !a.pinned
}

func (a *App) closeExternalDock() {
	if a.dockWin == nil {
		return
	}
	dock := a.dockWin
	a.dockWin = nil
	dock.Hide()
	dock.Close()
}

// syncDockPassThrough makes the external glass toolbar transparent to pointer
// events while a canvas drag, crop drag, or stage pan is active. On Linux
// GTK3/Wayland, dragging past the bottom edge of the image window into the
// attached flyout popup would otherwise deliver coordinates relative to the
// flyout's top edge (y ≈ 0), snapping the dragged annotation back to the top.
func (a *App) syncDockPassThrough() {
	want := !a.closed && (a.drag != nil || a.cropDrag != nil || a.panning)
	if a.dockPassThrough == want {
		return
	}
	a.dockPassThrough = want
	if a.dockWin != nil {
		a.dockWin.SetIgnoreMouseEvents(want)
	}
}

const (
	glassDockPadTop    = 8
	glassDockPadX      = 22
	glassDockPadBottom = 22
	// glassDockMinHeight reserves transparent space below the main glass toolbar
	// for both the contextual style/crop strip and downward tooltips. MyGo lays
	// tooltips out inside the flyout window and clamps their height to available
	// vertical room; keeping this floor prevents tooltips from being squished
	// when the style bar closes (select mode, style popover open, etc.) and
	// avoids Wayland/GTK flyout unmap/remap flicker when toggling the style bar.
	glassDockMinHeight = glassDockPadTop + glassBottomBarHeight + glassDockGap + glassSubBarHeight + glassDockPadBottom
	glassDockMaxHeight = glassDockMinHeight + 24
)

func (a *App) syncExternalDock() {
	if a.closed || a.win == nil {
		return
	}
	if !a.usesExternalDock() {
		a.closeExternalDock()
		return
	}
	w, h := a.win.ContentSize()
	if w <= 0 || h <= 0 {
		w, h = a.wantedSize()
	}
	anchor := mygo.Rectangle{X: 0, Y: 0, Width: w, Height: h}
	if a.dockWin == nil {
		area := a.workArea()
		maxW := max(minWidth+44, area.Width-24)
		dockW := min(1060, maxW)
		dock := mygo.NewFlyout(mygo.FlyoutOptions{
			Parent:     a.win,
			Anchor:     anchor,
			Placement:  mygo.PlacementBottom,
			Gap:        2,
			Width:      dockW,
			Height:     glassDockMinHeight,
			FitContent: true,
			MinWidth:   dockW,
			MinHeight:  glassDockMinHeight,
			MaxWidth:   maxW,
			MaxHeight:  glassDockMaxHeight,
			Focusable:  false,
			Shadow:     false,
			Hidden:     true,
			Content:    ui.View(a.glassDockView),
		})
		a.dockWin = dock
		makeWindowTransparent(dock)
		if a.dockPassThrough {
			dock.SetIgnoreMouseEvents(true)
		}
		dock.OnClose(func(e *mygo.CloseEvent) {
			if !a.closed && a.dockWin == dock {
				e.PreventDefault()
			}
		})
	} else {
		a.dockWin.SetAnchor(anchor)
	}
	if !a.dockWin.IsVisible() {
		a.dockWin.ShowInactive()
	}
	a.dockWin.Invalidate()
}

func (a *App) syncDockAnchor(w, h int) {
	if a.closed || a.dockWin == nil || !a.usesExternalDock() || w <= 0 || h <= 0 {
		return
	}
	a.dockWin.SetAnchor(mygo.Rectangle{X: 0, Y: 0, Width: w, Height: h})
}

func (a *App) invalidateDock() {
	if !a.closed && a.dockWin != nil && a.usesExternalDock() {
		a.dockWin.Invalidate()
	}
}

// SyncAppearance refreshes both the editor window and its attached floating
// toolbar after theme, appearance or Glass mode changes in Settings.
func (a *App) SyncAppearance() {
	if a.closed || a.win == nil {
		return
	}
	a.syncExternalDock()
	a.win.Invalidate()
	a.invalidateDock()
}

func (a *App) glassDockView(c *ui.Context) {
	if a.closed || a.image == nil || a.pinned {
		return
	}
	brand.Apply(c)
	c.Root().Background(ui.Transparent)
	ww, _ := c.Size()
	// Reserve transparent padding around the pills so their rounded corners,
	// soft drop shadows and downward tooltips never clip against the flyout
	// window edges.
	barW := max(float32(minWidth), ww-glassDockPadX*2)
	before := a.uiRevision()
	ui.Column(c.Key("external-glass-dock")).Label("玻璃工具栏").FillWidth().MinHeight(glassDockMinHeight).
		Padding(glassDockPadTop, glassDockPadX, glassDockPadBottom, glassDockPadX).Gap(glassDockGap).
		AlignItems(ui.Center).Background(ui.Transparent).
		Children(func() {
			a.bottomBar(c, barW)
			a.styleBar(c, barW)
		})
	after := a.uiRevision()
	if after != before && a.win != nil && !a.closed {
		a.lastDockRev = after
		a.win.Invalidate()
	}
}
