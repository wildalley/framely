package editor

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

// A pinned image is the image alone, on top of other windows, with a thin
// outline: dragging it moves the window, the wheel zooms it, a double-click
// goes back to editing, and resting the pointer on it shows a small bar of
// edit, copy, zoom and close.
const (
	pinMinSize = 24
	// capsuleMinWidth is the narrowest image that gets the hover bar; the
	// context menu offers the same actions on smaller ones.
	capsuleMinWidth = 132
)

func (a *App) pinnedView(c *ui.Context) {
	ww, wh := c.Size()
	z := math.Min(a.zoom, math.Min(float64(max(1, ww))/float64(a.image.Width), float64(max(1, wh))/float64(a.image.Height)))
	a.displayZoom = z
	list := a.history.Present()
	a.ensureMosaicFor(list)
	scene := &render.Scene{
		Image:       a.bitmap,
		Mosaic:      a.mosaic,
		Blur:        a.blur,
		Width:       a.image.Width,
		Height:      a.image.Height,
		Annotations: list,
		CornerRatio: a.history.ImageCornerRatio(),
		Strokes:     &a.strokes,
	}
	// Keep keyboard focus on the outer box and place DragWindow on a separate
	// non-focusable child surface: MyGo suppresses window dragging on elements
	// that carry any other interactive flag such as Focusable.
	root := ui.Box(c.Key("pinned")).Label("钉住的图片").Tooltip("拖动移动 · 滚轮缩放 · 双击编辑 · Tab 显示操作").Focusable().FocusRingOffset(-2).Fill().ContextMenu(a.contextMenu)
	root.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputScroll:
			if ev.DY != 0 {
				if ev.Mods&(ui.Cmd|ui.Alt) != 0 {
					step := 0.05
					if ev.DY > 0 {
						step = -0.05
					}
					a.SetPinOpacity(a.pinOpacity + step)
					return true
				}
				if ev.DY < 0 {
					a.setZoom(a.displayZoom * 1.1)
				} else {
					a.setZoom(a.displayZoom / 1.1)
				}
				return true
			}
		case ui.InputZoom:
			a.setZoom(a.displayZoom * float64(ev.Scale))
			return true
		}
		return false
	})
	root.Draw(func(p *ui.Painter, r ui.Rect) {
		s := float32(z)
		p.Clip(r, 0, func() {
			p.Transform(ui.Scaling(s, s).Then(ui.Translation(r.X, r.Y)), 0, 0, func() {
				render.Draw(p, scene)
			})
		})
		// Dual-layer border: an inner contrast halo plus an outer crisp frame
		// keeps pinned images clearly separated from both light and dark apps.
		innerHalo := ui.RGBA(255, 255, 255, .58)
		if p.Theme().Dark {
			innerHalo = ui.RGBA(0, 0, 0, .42)
		}
		if r.W > 4 && r.H > 4 {
			p.Stroke(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, innerHalo, 0, 1)
		}
		p.Stroke(r, brand.Selection(p.Theme().Dark).Alpha(.88), 0, 1)
	})
	root.Children(func() {
		drag := ui.Box(c.Key("pinned-drag")).Fill().DragWindow()
		if drag.WindowDoubleClicked() {
			a.deferUI(a.TogglePin)
		}
		if (root.Hovered() || root.FocusWithin()) && ww >= capsuleMinWidth && wh >= 48 {
			a.pinCapsule(c, ww)
		}
	})
}

func (a *App) pinCapsule(c *ui.Context, ww float32) {
	t := c.Theme()
	ui.Row(c.Key("pin-capsule")).Role(ui.RoleToolbar).FocusGroup(ui.Horizontal).Label("钉图操作").
		Absolute().Bottom(8).Left(0).Right(0).Margin(0, 0).Justify(ui.Center).PassThrough().Children(func() {
		body := ui.Row(c.Key("pin-capsule-body")).Height(36).Padding(2).Gap(2).Radius(18).AlignItems(ui.Center).
			Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, .20))
		brand.ApplyFloatingGlass(c, body, 0.12, t.Background.Alpha(.94), t.Border)
		body.Children(func() {
			if iconButton(c, "pin-edit", iconPen, "编辑（双击图片）", false).Radius(16).Clicked() {
				a.deferUI(a.TogglePin)
			}
			if iconButton(c, "pin-copy", iconCopy, "复制图片 ("+commandKey()+"+C)", a.busy).Radius(16).Clicked() {
				a.Copy()
			}
			zoom := ui.Button(c.Key("pin-zoom"), fmt.Sprintf("%d%%", int(math.Round(a.displayZoom*100)))).
				Height(32).Padding(0, 6).Radius(16).FontSize(12).FontFeatures("tnum").
				Border(0, ui.Transparent).
				Label("缩放到 100%").Tooltip("滚轮缩放 · " + commandKey() + "/Alt+滚轮调不透明度 · 点击回到 100%")
			bg := ui.Transparent
			if zoom.Pressed() {
				bg = t.SurfacePressed
			} else if zoom.Hovered() {
				bg = t.SurfaceHover
			}
			if zoom.Background(bg).Clicked() {
				a.setZoom(1)
			}
			if a.pinOpacity < 0.995 && ww >= 210 {
				op := ui.Button(c.Key("pin-opacity"), fmt.Sprintf("透 %d%%", int(math.Round(a.pinOpacity*100)))).
					Height(32).Padding(0, 6).Radius(16).FontSize(11).FontFeatures("tnum").
					TextColor(t.TextMuted).Border(0, ui.Transparent).
					Label("恢复不透明度").Tooltip("点击恢复 100% 不透明度")
				obg := ui.Transparent
				if op.Pressed() {
					obg = t.SurfacePressed
				} else if op.Hovered() {
					obg = t.SurfaceHover
				}
				if op.Background(obg).Clicked() {
					a.SetPinOpacity(1)
				}
			}
			if iconButton(c, "pin-close", iconClose, "关闭图片", false).Radius(16).Clicked() {
				a.Close()
			}
		})
	})
}

// imageOffset is where the image sits inside the editing window, so pinning
// keeps it in place on screen while the window's bottom dock disappears.
func (a *App) imageOffset(w, h int) (int, int) {
	iw := int(math.Round(float64(a.image.Width) * a.zoom))
	ih := int(math.Round(float64(a.image.Height) * a.zoom))
	dockH := a.dockHeight(a.styleBarOpen())
	availH := max(0, h-dockH)
	oy := max(0, (availH-ih)/2)
	if brand.Glass() && !a.usesExternalDock() && ih < availH {
		oy = availH - ih
	}
	return max(0, (w-iw)/2), oy
}

// SetPinOpacity sets the pinned window's opacity in [0.20, 1.0].
func (a *App) SetPinOpacity(v float64) {
	if a.closed {
		return
	}
	a.pinOpacity = math.Round(clamp(v, 0.20, 1.0)*100) / 100
	if a.win != nil && a.pinned {
		a.win.SetOpacity(a.pinOpacity)
	}
}

// PinOpacity reports the current pinned window opacity.
func (a *App) PinOpacity() float64 { return a.pinOpacity }

// Pinned reports whether this window is currently a pinned floating image.
func (a *App) Pinned() bool { return !a.closed && a.pinned }

// HideWindow hides the image window without destroying its contents.
func (a *App) HideWindow() {
	if a.closed || a.win == nil {
		return
	}
	a.win.Hide()
}

// ShowWindow restores a previously hidden image window.
func (a *App) ShowWindow() {
	if a.closed || a.win == nil {
		return
	}
	a.win.Show()
}

// ClickThrough reports whether this pinned image passes pointer events through.
func (a *App) ClickThrough() bool { return a.pinned && a.clickThrough }

// SetClickThrough toggles mouse pass-through for a pinned image.
func (a *App) SetClickThrough(on bool) {
	if a.closed || !a.pinned {
		return
	}
	if a.clickThrough == on {
		return
	}
	a.clickThrough = on
	if a.win != nil {
		a.win.SetIgnoreMouseEvents(on)
	}
	if on {
		a.toast("已开启鼠标穿透，可从托盘菜单取消")
	}
	if a.OnPinState != nil {
		a.OnPinState()
	}
}

// TogglePin pins the image above other windows without chrome, or brings
// back the editor, keeping the image where it is on screen.
func (a *App) TogglePin() {
	if a.closed || a.win == nil {
		return
	}
	a.finishEditing()
	x, y := a.win.Position()
	w, h := a.wantedSize()
	ox, oy := a.imageOffset(w, h)
	a.pinned = !a.pinned
	a.panX, a.panY, a.panning = 0, 0, false
	if a.pinned {
		a.userZoomed = false
		a.selected, a.tool, a.panel = "", doc.ToolSelect, PanelNone
		a.win.SetMinimumSize(pinMinSize, pinMinSize)
		if a.pinOpacity < 1 {
			a.win.SetOpacity(a.pinOpacity)
		}
	} else {
		if a.clickThrough {
			a.clickThrough = false
			a.win.SetIgnoreMouseEvents(false)
		}
		if a.pinOpacity < 1 {
			a.win.SetOpacity(1)
		}
	}
	if a.pinned {
		a.closeExternalDock()
	}
	a.win.SetAlwaysOnTop(a.pinned)
	a.fitWindow(false)
	a.syncExternalDock()
	a.win.Invalidate()
	if a.OnPinState != nil {
		a.OnPinState()
	}
	if a.pinned {
		a.win.SetPosition(x+ox, y+oy)
		return
	}
	w, h = a.wantedSize()
	ox, oy = a.imageOffset(w, h)
	a.win.SetMinimumSize(a.minWindowWidth(), a.minWindowHeight())
	a.win.SetPosition(x-ox, y-oy)
}

// applyPinPlacement sizes and positions a pinned window over its original
// screenshot selection, or centers it at fitZoom when no selection exists.
func (a *App) applyPinPlacement() {
	sel := a.selection
	if sel == nil || sel.Size.X <= 0 || sel.Size.Y <= 0 || sel.Region.Empty() {
		a.zoom = a.fitZoom()
		a.fitWindow(true)
		return
	}
	sx := float64(sel.Display.Width) / float64(sel.Size.X)
	sy := float64(sel.Display.Height) / float64(sel.Size.Y)
	a.zoom = roundZoom(clamp(float64(sel.Region.Dx())*sx/float64(a.image.Width), minZoom, maxZoom))
	a.fitWindow(false)
	a.win.SetPosition(sel.Display.X+int(math.Round(float64(sel.Region.Min.X)*sx)), sel.Display.Y+int(math.Round(float64(sel.Region.Min.Y)*sy)))
}

// PinInPlace pins a fresh screenshot over the region it was taken from, at
// the size it showed there. Without a known region it pins in place.
func (a *App) PinInPlace() {
	if a.closed || a.win == nil {
		return
	}
	sel := a.selection
	if sel == nil || sel.Size.X <= 0 || sel.Size.Y <= 0 || sel.Region.Empty() {
		if !a.pinned {
			a.TogglePin()
		}
		return
	}
	a.finishEditing()
	a.pinned, a.selected, a.tool, a.panel = true, "", doc.ToolSelect, PanelNone
	a.panX, a.panY, a.panning, a.userZoomed = 0, 0, false, false
	a.closeExternalDock()
	a.win.SetMinimumSize(pinMinSize, pinMinSize)
	a.win.SetAlwaysOnTop(true)
	a.applyPinPlacement()
	a.win.Invalidate()
	if a.OnPinState != nil {
		a.OnPinState()
	}
}

// UseTool starts the image window with an annotation tool chosen.
func (a *App) UseTool(t doc.Tool) {
	if a.closed || t == "" {
		return
	}
	a.setTool(t)
}
