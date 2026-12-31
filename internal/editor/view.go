package editor

import (
	"fmt"
	"math"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

type toolItem struct {
	tool  doc.Tool
	label string
	icon  *ui.SVG
	key   ui.Key
	char  string
}

var toolItems = []toolItem{
	{doc.ToolSelect, "选择", iconSelect, ui.KeyV, "V"},
	{doc.ToolRectangle, "矩形", iconRect, ui.KeyR, "R"},
	{doc.ToolEllipse, "椭圆", iconEllipse, ui.KeyO, "O"},
	{doc.ToolArrow, "箭头", iconArrow, ui.KeyA, "A"},
	{doc.ToolPen, "画笔", iconPen, ui.KeyP, "P"},
	{doc.ToolHighlighter, "荧光笔", iconHighlighter, ui.KeyH, "H"},
	{doc.ToolAreaHighlight, "区域高亮", iconArea, ui.KeyG, "G"},
	{doc.ToolText, "文字", iconText, ui.KeyT, "T"},
	{doc.ToolStep, "序号", iconStep, ui.KeyN, "N"},
	{doc.ToolMosaic, "马赛克", iconMosaic, ui.KeyM, "M"},
}

func toolItemFor(t doc.Tool) toolItem {
	for _, it := range toolItems {
		if it.tool == t {
			return it
		}
	}
	return toolItems[0]
}

func toolName(t doc.Tool) string {
	for _, it := range toolItems {
		if it.tool == t {
			return it.label
		}
	}
	return string(t)
}

func commandKey() string {
	if runtime.GOOS == "darwin" {
		return "Cmd"
	}
	return "Ctrl"
}

// ShortcutRows is the image window's key reference, displayed from the tray.
func ShortcutRows() [][2]string {
	var rows [][2]string
	mod := commandKey()
	rows = append(rows,
		[2]string{mod + "+Z", "撤销"},
		[2]string{mod + "+Shift+Z / " + mod + "+Y", "重做"},
		[2]string{mod + "+C", "复制图片"},
		[2]string{mod + "+V", "粘贴为新图片窗口"},
		[2]string{mod + "+S", "保存图片"},
		[2]string{mod + "+Shift+S", "新截图"},
		[2]string{mod + "+Shift+L", "长截图"},
		[2]string{mod + "+Shift+O", "识别图片文字"},
		[2]string{mod + "+Shift+T", "翻译图片文字"},
		[2]string{mod + "+,", "设置与快捷键"},
		[2]string{mod + "++ / " + mod + "+-", "放大 / 缩小"},
		[2]string{mod + "+0", "100%"},
		[2]string{mod + "+滚轮 / 触控板捏合", "缩放"},
		[2]string{mod + "+D", "复制所选标注"},
		[2]string{"方向键 / Shift+方向键", "微调所选标注位置（1px / 10px）"},
		[2]string{"Shift+拖动绘制", "约束正方形 / 正圆 / 45° 直线箭头"},
		[2]string{"Delete / Backspace", "删除所选标注"},
		[2]string{"Alt+左键拖动", "任意工具下移动图片窗口"},
		[2]string{"钉图 拖动 / 滚轮 / 双击", "移动窗口 / 缩放 / 返回编辑"},
		[2]string{"钉图 " + mod + "/Alt+滚轮", "调节钉图不透明度"},
		[2]string{mod + "+W", "关闭并销毁图片"},
		[2]string{"Esc", "关闭样式 → 取消选择 → 关闭图片"},
		[2]string{"Tab / 方向键", "进入工具栏 / 切换控件"},
		[2]string{"双击文字 / " + mod + "+Enter", "编辑文字 / 完成编辑"},
	)
	for _, it := range toolItems {
		rows = append(rows, [2]string{it.char, it.label})
	}
	rows = append(rows, [2]string{"C", "裁剪图片"})
	return rows
}

func (a *App) view(c *ui.Context) {
	if a.closed || a.image == nil {
		return
	}
	brand.Apply(c)
	for _, message := range a.toasts {
		c.Toast(message)
	}
	a.toasts = nil
	a.shortcuts(c)
	if a.closed {
		return
	}
	if a.pinned {
		a.pinnedView(c)
		return
	}
	styleOpen := a.styleBarOpen()
	glassOn := brand.Glass()
	extDock := a.usesExternalDock()
	if a.lastPanel != a.panel || a.lastStyleBar != styleOpen || a.lastGlass != glassOn {
		a.lastPanel = a.panel
		a.lastStyleBar = styleOpen
		a.lastGlass = glassOn
		if a.win != nil {
			a.win.Update(func() {
				a.accept(func() {
					a.fitWindow(false)
					a.syncExternalDock()
				})
			})
		}
	}
	ww, wh := c.Size()
	if (glassOn && !extDock) || c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	}
	dockH := float32(a.dockHeight(styleOpen))
	stageW, stageH := max(1, ww), max(1, wh-dockH)
	fitH := max(1, stageH-16)
	innerW := max(1, stageW-16)
	if glassOn {
		fitH = stageH
		innerW = stageW
	}
	padPx := a.stagePaddingPx()
	fitZ := math.Min(float64(innerW)/float64(a.image.Width+padPx*2), float64(fitH)/float64(a.image.Height+padPx*2))
	z := math.Min(a.zoom, fitZ)
	if a.userZoomed {
		z = clamp(a.zoom, minZoom, maxZoom)
	}
	a.displayZoom = z
	a.stageW, a.stageH = stageW, stageH
	maxPanX, maxPanY := a.clampPan(stageW, stageH, z)
	canPan := maxPanX > 0.5 || maxPanY > 0.5
	contentW := float64(a.image.Width+padPx*2) * z
	contentH := float64(a.image.Height+padPx*2) * z
	contentLeft := float32((float64(stageW)-contentW)/2 + a.panX)
	contentTop := float32((float64(stageH)-contentH)/2 + a.panY)
	if glassOn && !extDock && contentH < float64(stageH) {
		contentTop = float32(float64(stageH) - contentH + a.panY)
	}

	var styleAnchor ui.Element
	root := ui.Column(c).Fill()
	switch {
	case extDock:
		brand.ApplyPanelBackdrop(c, root)
	case glassOn || c.Vibrancy():
		root.Background(ui.Transparent)
	default:
		root.Background(brand.Stage(c))
	}
	root.Children(func() {
		stage := ui.Box(c.Key("stage")).Grow(1).FillWidth().MinHeight(0).Clip()
		if c.Vibrancy() || glassOn {
			stage.Background(ui.Transparent)
		} else {
			stage.Background(brand.Stage(c))
		}
		if !canPan {
			stage.DragWindow()
		}
		if a.panning {
			stage.Cursor(ui.CursorGrabbing)
		}
		stage.HandleInput(func(ev ui.InputEvent) bool {
			return a.stageInput(ev, maxPanX, maxPanY)
		})
		stage.Children(func() {
			holder := ui.Box(c.Key("canvas-holder")).Absolute().Left(contentLeft).Top(contentTop)
			holder.Children(func() {
				if padPx > 0 {
					c0, c1, _ := render.BeautifyPalette(a.beautify.Preset)
					pScaled := float32(float64(padPx) * z)
					bg := ui.RGBA(uint8((int(c0.R)+int(c1.R))/2), uint8((int(c0.G)+int(c1.G))/2), uint8((int(c0.B)+int(c1.B))/2), 1)
					ui.Box(c.Key("beautify-frame")).Padding(pScaled).Radius(12).Background(bg).
						Border(1, c.Theme().Border).Children(func() {
						a.canvas(c, z)
					})
				} else {
					a.canvas(c, z)
				}
			})
		})
		switch {
		case extDock:
			styleAnchor = ui.Box(c.Key("ext-style-anchor")).Absolute().Bottom(8).Left(max(12, (ww-styleWidth)/2)).Size(1, 1).PassThrough()
		case glassOn:
			ui.Column(c.Key("glass-dock")).FillWidth().
				Padding(glassDockTopGap, 12, glassBottomInset, 12).
				Gap(glassDockGap).AlignItems(ui.Center).PassThrough().Children(func() {
				styleAnchor = a.bottomBar(c, ww)
				a.styleBar(c, ww)
			})
		default:
			styleAnchor = a.bottomBar(c, ww)
			a.styleBar(c, ww)
		}
		if a.closed || a.image == nil {
			return
		}
		a.stylePopover(c, styleAnchor, wh)
	})
	if extDock {
		cur := a.uiRevision()
		cur.dark = c.Theme().Dark
		if cur != a.lastDockRev {
			a.lastDockRev = cur
			a.invalidateDock()
		}
	}
}

func (a *App) shortcuts(c *ui.Context) {
	if a.closed {
		return
	}
	// Closing stays available while encoding or waiting on a save dialog.
	if c.Shortcut(ui.Cmd, ui.KeyW) {
		a.Close()
		return
	}
	if a.busy {
		return
	}
	typing := a.annotationText.FocusWithin(c) || a.styleText.FocusWithin(c)
	if !typing {
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyS) && a.OnCapture != nil {
			a.OnCapture()
		}
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyL) && a.OnScroll != nil {
			a.OnScroll()
		}
		if c.Shortcut(ui.Cmd, ui.KeyComma) && a.OnSettings != nil {
			a.OnSettings()
		}
		if c.Shortcut(ui.Cmd, ui.KeyZ) {
			a.undo()
		}
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyZ) || c.Shortcut(ui.Cmd, ui.KeyY) {
			a.redo()
		}
		if a.image != nil && c.Shortcut(ui.Cmd, ui.KeyC) {
			a.Copy()
		}
		if c.Shortcut(ui.Cmd, ui.KeyV) && a.OnPaste != nil {
			a.OnPaste()
		}
		if a.image != nil && !a.pinned && a.selected != "" && c.Shortcut(ui.Cmd, ui.KeyD) {
			a.duplicateSelected()
		}
	}
	if a.image != nil {
		if !typing && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyO) {
			a.recognize(false)
		}
		if !typing && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyT) {
			a.recognizeTranslate(false)
		}
		if c.Shortcut(ui.Cmd, ui.KeyS) {
			a.Save()
		}
		if c.Shortcut(ui.Cmd, ui.KeyEqual) || c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEqual) {
			a.zoomIn()
		}
		if c.Shortcut(ui.Cmd, ui.KeyMinus) {
			a.zoomOut()
		}
		if c.Shortcut(ui.Cmd, ui.Key0) {
			a.setZoom(1)
		}
	}
	if typing {
		return
	}
	if c.Shortcut(0, ui.KeyDelete) || c.Shortcut(0, ui.KeyBackspace) {
		a.removeSelected()
	}
	if c.Shortcut(0, ui.KeyEscape) {
		switch {
		case a.cropping:
			a.cancelCrop()
		case a.panel != PanelNone:
			a.finishEditing()
			a.panel = PanelNone
		case a.selected != "" || a.tool != doc.ToolSelect:
			a.selected = ""
			a.tool = doc.ToolSelect
		default:
			a.Close()
		}
		return
	}
	if a.cropping {
		if c.Shortcut(0, ui.KeyEnter) {
			a.applyCrop()
		}
		return
	}
	if a.image == nil || a.pinned {
		return // A pinned image has no tools.
	}
	if a.selected != "" && a.panel == PanelNone {
		step := 1.0
		if c.Shortcut(ui.Shift, ui.KeyLeft) {
			a.nudgeSelected(-10, 0)
			return
		}
		if c.Shortcut(ui.Shift, ui.KeyRight) {
			a.nudgeSelected(10, 0)
			return
		}
		if c.Shortcut(ui.Shift, ui.KeyUp) {
			a.nudgeSelected(0, -10)
			return
		}
		if c.Shortcut(ui.Shift, ui.KeyDown) {
			a.nudgeSelected(0, 10)
			return
		}
		if c.Shortcut(0, ui.KeyLeft) {
			a.nudgeSelected(-step, 0)
			return
		}
		if c.Shortcut(0, ui.KeyRight) {
			a.nudgeSelected(step, 0)
			return
		}
		if c.Shortcut(0, ui.KeyUp) {
			a.nudgeSelected(0, -step)
			return
		}
		if c.Shortcut(0, ui.KeyDown) {
			a.nudgeSelected(0, step)
			return
		}
	}
	if c.Shortcut(0, ui.KeyC) {
		a.startCrop()
		return
	}
	for _, it := range toolItems {
		if c.Shortcut(0, it.key) {
			if it.tool == doc.ToolMosaic && !a.canMosaic() {
				c.Toast("马赛克当前不可用")
				continue
			}
			a.setTool(it.tool)
		}
	}
}

func (a *App) undo() {
	if a.cropping {
		a.cancelCrop()
		return
	}
	a.finishEditing()
	if !a.history.CanUndo() && a.restoreCropBackup() {
		return
	}
	a.history.Undo()
	if doc.IndexOf(a.history.Present(), a.selected) < 0 {
		a.selected = ""
	}
}

func (a *App) redo() {
	a.finishEditing()
	a.history.Redo()
	if doc.IndexOf(a.history.Present(), a.selected) < 0 {
		a.selected = ""
	}
}

func (a *App) setTool(t doc.Tool) {
	a.finishEditing()
	a.cropping = false
	a.cropDrag = nil
	a.syncDockPassThrough()
	a.tool = t
	if t == doc.ToolMosaic {
		a.ensureMosaic()
	}
	a.styleHidden = false
	if t != doc.ToolSelect {
		a.selected = ""
	}
	if t == doc.ToolSelect && a.panel == PanelStyle {
		a.panel = PanelNone
	}
	a.hoverCursor = ui.CursorDefault
}

func (a *App) togglePanel(p Panel) {
	a.finishEditing()
	if a.panel == p {
		a.panel = PanelNone
	} else {
		a.panel = p
	}
}

func (a *App) removeSelected() {
	a.finishEditing()
	list := a.history.Present()
	i := doc.IndexOf(list, a.selected)
	if i < 0 {
		return
	}
	a.history.Commit(append(append([]doc.Annotation{}, list[:i]...), list[i+1:]...))
	a.selected = ""
}

func (a *App) duplicateSelected() {
	if a.selected == "" {
		return
	}
	a.finishEditing()
	list := a.history.Present()
	i := doc.IndexOf(list, a.selected)
	if i < 0 {
		return
	}
	copy := list[i].Moved(16, 16)
	copy.ID = doc.NewID()
	if copy.Type == doc.ToolStep {
		copy.Step = doc.NextStep(list)
	}
	next := append(append([]doc.Annotation{}, list...), copy)
	a.history.Commit(next)
	a.selected = copy.ID
	a.styleHidden = false
}

func (a *App) nudgeSelected(dx, dy float64) {
	if a.selected == "" {
		return
	}
	a.finishEditing()
	list := a.history.Present()
	i := doc.IndexOf(list, a.selected)
	if i < 0 {
		return
	}
	cdx, cdy := a.clampMoveDelta(list[i], dx, dy)
	if cdx == 0 && cdy == 0 {
		return
	}
	a.history.Commit(doc.Replace(list, i, list[i].Moved(cdx, cdy)))
}

func (a *App) moveLayer(dir int) {
	a.finishEditing()
	list := a.history.Present()
	i := doc.IndexOf(list, a.selected)
	j := i + dir
	if i < 0 || j < 0 || j >= len(list) {
		return
	}
	next := append([]doc.Annotation{}, list...)
	next[i], next[j] = next[j], next[i]
	a.history.Commit(next)
}

func iconButton(c *ui.Context, key string, svg *ui.SVG, label string, disabled bool) ui.Element {
	return iconButtonTip(c, key, svg, label, label, disabled)
}

func iconButtonTip(c *ui.Context, key string, svg *ui.SVG, label, tip string, disabled bool) ui.Element {
	return iconStateButtonTip(c, key, svg, label, tip, false, disabled)
}

// iconStateButton renders an action button that shows an active highlight when
// on is true, without turning into a checkbox item if it overflows a Toolbar
// menu (which would force a blank checkmark gutter in Windows native menus).
func iconStateButton(c *ui.Context, key string, svg *ui.SVG, label string, active, disabled bool) ui.Element {
	return iconStateButtonTip(c, key, svg, label, label, active, disabled)
}

func iconStateButtonTip(c *ui.Context, key string, svg *ui.SVG, label, tip string, active, disabled bool) ui.Element {
	b := ui.Button(c.Key(key), "").Size(32, 32).Padding(0).Radius(8).Center().Shrink(0).
		Label(label).Tooltip(tip).Disabled(disabled).
		Border(0, ui.Transparent)
	bg := ui.Transparent
	switch {
	case active && !disabled:
		bg = brand.Soft(c)
		b.TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.16))
	case !disabled && b.Pressed():
		bg = c.Theme().SurfacePressed
	case !disabled && b.Hovered():
		bg = c.Theme().SurfaceHover
	}
	b.Background(bg)
	return b.Children(func() { ui.Icon(c, svg).Size(17, 17).Shrink(0) })
}

func iconToggle(c *ui.Context, key string, svg *ui.SVG, label string, on *bool, disabled bool) ui.Element {
	return iconToggleTip(c, key, svg, label, label, on, disabled)
}

func iconToggleTip(c *ui.Context, key string, svg *ui.SVG, label, tip string, on *bool, disabled bool) ui.Element {
	b := ui.Toggle(c.Key(key), on, "").Size(32, 32).Padding(0).Radius(8).Center().Shrink(0).
		Label(label).Tooltip(tip).Disabled(disabled).
		Border(0, ui.Transparent)
	bg := ui.Transparent
	switch {
	case *on && !disabled:
		// A soft accent tile with subtle border and accent glyph marks the active tool.
		bg = brand.Soft(c)
		b.TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.16))
	case !disabled && b.Pressed():
		bg = c.Theme().SurfacePressed
	case !disabled && b.Hovered():
		bg = c.Theme().SurfaceHover
	}
	b.Background(bg)
	return b.Children(func() { ui.Icon(c, svg).Size(17, 17).Shrink(0) })
}

// The image window keeps the canvas clear with no top bar or side rail:
// all annotation tools, history, zoom and output actions live in one slim
// bottom dock, with a secondary style/crop sub-bar tucked directly below it
// whenever a drawing tool, crop mode or annotation is active so it never
// climbs upward into the screenshot canvas.
const (
	bottomBarHeight      = 46
	styleBarHeight       = 36
	glassBottomBarHeight = 40
	glassSubBarHeight    = 36
	glassDockTopGap      = 6
	glassDockGap         = 6
	glassBottomInset     = 14
)

// dockHeight is the vertical space reserved below the screenshot canvas for
// the main toolbar and (when open) the contextual style or crop strip.
func (a *App) dockHeight(styleOpen bool) int {
	if a.usesExternalDock() {
		return 0
	}
	if brand.Glass() {
		h := glassDockTopGap + glassBottomBarHeight + glassBottomInset
		if styleOpen {
			h += glassDockGap + glassSubBarHeight
		}
		return h
	}
	h := bottomBarHeight
	if styleOpen {
		h += styleBarHeight
	}
	return h
}

func toolbarDivider(c *ui.Context, key string) {
	ui.Box(c.Key(key)).Width(1).Height(18).Margin(0, 3).Background(brand.GlassDivider(c)).Shrink(0)
}

// dockDragHandle places a slim 6-dot grip at the start of the external glass
// toolbar on Windows and macOS so the editor window remains draggable even
// while a drawing tool or crop mode owns canvas pointer events.
func (a *App) dockDragHandle(c *ui.Context) {
	cursor := ui.CursorGrab
	if a.dockDragging {
		cursor = ui.CursorGrabbing
	}
	grip := ui.Box(c.Key("dock-drag")).Size(16, 32).Radius(6).Shrink(0).
		Cursor(cursor).Label("拖动移动窗口").Tooltip("拖动移动图片窗口")
	if a.dockDragging {
		grip.Background(c.Theme().SurfacePressed)
	} else if grip.Hovered() {
		grip.Background(c.Theme().SurfaceHover)
	}
	grip.HandleInput(func(ev ui.InputEvent) bool {
		if a.closed || a.win == nil {
			return false
		}
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			a.dockDragging = true
			a.dockDragStart = mygo.Screen.CursorScreenPoint()
			a.dockDragOrigX, a.dockDragOrigY = a.win.Position()
			return true
		case ui.InputPointerMove:
			if !a.dockDragging {
				return false
			}
			cur := mygo.Screen.CursorScreenPoint()
			a.win.SetPosition(a.dockDragOrigX+cur.X-a.dockDragStart.X, a.dockDragOrigY+cur.Y-a.dockDragStart.Y)
			return true
		case ui.InputPointerUp:
			if !a.dockDragging {
				return false
			}
			if ev.Canceled {
				a.win.SetPosition(a.dockDragOrigX, a.dockDragOrigY)
			}
			a.dockDragging = false
			return true
		}
		return false
	})
	grip.Draw(func(p *ui.Painter, r ui.Rect) {
		dot := p.Theme().TextMuted.Alpha(.65)
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		for _, dx := range []float32{-2.5, 2.5} {
			for _, dy := range []float32{-5, 0, 5} {
				p.FillPath((&ui.Path{}).Circle(cx+dx, cy+dy, 1.15), dot)
			}
		}
	})
}

func (a *App) bottomBar(c *ui.Context, width float32) ui.Element {
	var styleAnchor ui.Element
	t := c.Theme()
	glassOn := brand.Glass()
	buildContent := func() {
		if a.usesExternalDock() && runtime.GOOS != "linux" {
			a.dockDragHandle(c)
		}
		// Annotation tool strip on the left; in Glass mode icons sit directly
		// on the glass surface without a nested box, matching the selection bar.
		toolsRow := ui.Row(c.Key("tools")).Role(ui.RoleToolbar).FocusGroup(ui.Horizontal).Label("标注工具").
			AlignItems(ui.Center).Shrink(0).Disabled(a.busy)
		if glassOn {
			toolsRow.Gap(2).Padding(0)
		} else {
			toolsRow.Gap(1).Padding(2).Radius(9).Background(t.Surface).Border(1, t.Border.Alpha(.75))
		}
		toolsRow.Children(func() {
			showGroups := width >= 820
			for i, it := range toolItems {
				// Subtle micro-group hairlines separate: Select | Shapes | Freehand | Text/Step/Mosaic.
				if showGroups && (i == 1 || i == 4 || i == 7) {
					ui.Box(c.Key("tool-sep-"+string(it.tool))).Width(1).Height(14).Margin(0, 2).
						Background(brand.GlassDivider(c).Alpha(.65)).Shrink(0)
				}
				on := a.tool == it.tool
				disabled := it.tool == doc.ToolMosaic && !a.canMosaic()
				if iconToggle(c, "tool-"+string(it.tool), it.icon, it.label+" ("+it.char+")", &on, disabled).Changed() {
					if it.tool == a.tool && it.tool != doc.ToolSelect {
						// Clicking the active tool again toggles its contextual style bar.
						a.styleHidden = !a.styleHidden
					} else {
						a.setTool(it.tool)
					}
				}
			}
		})

		// Full appearance & image-corner popover right next to the drawing tools.
		styleOpen := a.panel == PanelStyle
		styleAnchor = iconToggleTip(c, "style", iconPalette, "样式", "样式与截图圆角", &styleOpen, a.busy)
		if styleAnchor.Changed() {
			if styleOpen {
				if a.activeStyle() == nil {
					a.appearanceTab = 1
				} else {
					a.appearanceTab = 0
				}
			}
			a.togglePanel(PanelStyle)
		}

		toolbarDivider(c, "div-tools")

		// History, zoom, capture extensions and export actions; overflows cleanly into More on narrow windows.
		actionsBar := ui.Toolbar(c.Key("actions"), func() {
			if iconButton(c, "undo", iconUndo, "撤销 ("+commandKey()+"+Z)", a.busy || (!a.history.CanUndo() && a.cropUndo == nil)).Clicked() {
				a.undo()
			}
			if iconButton(c, "redo", iconRedo, "重做 ("+commandKey()+"+Shift+Z)", a.busy || !a.history.CanRedo()).Clicked() {
				a.redo()
			}
			if iconStateButton(c, "crop", iconCrop, "裁剪图片 (C)", a.cropping, a.busy || a.pixels == nil).Clicked() {
				if a.cropping {
					a.cancelCrop()
				} else {
					a.startCrop()
				}
			}

			if iconButton(c, "zoom-out", iconZoomOut, "缩小 ("+commandKey()+"+-)", a.displayZoom <= minZoom+0.005).Clicked() {
				a.zoomOut()
			}
			zoomText := fmt.Sprintf("%d%%", int(math.Round(a.displayZoom*100)))
			zoomBtn := ui.Button(c.Key("zoom"), zoomText).Height(30).Padding(0, 6).Radius(7).
				FontFeatures("tnum").FontSize(12).TextColor(t.TextMuted).Shrink(0).
				Border(0, ui.Transparent).Label("缩放比例").
				Tooltip(fmt.Sprintf("%d × %d px · 点击选择缩放比例；%s+滚轮可缩放", a.image.Width, a.image.Height, commandKey()))
			zbg := ui.Transparent
			if zoomBtn.Pressed() {
				zbg = t.SurfacePressed
			} else if zoomBtn.Hovered() {
				zbg = t.SurfaceHover
			}
			zoomBtn.Background(zbg).Menu(a.zoomMenu)
			if iconButton(c, "zoom-in", iconZoomIn, "放大 ("+commandKey()+"++)", a.displayZoom >= maxZoom-0.005).Clicked() {
				a.zoomIn()
			}

			toolbarDivider(c, "div-history")

			ocrLabel := "识别文字"
			if a.ocrRunning {
				ocrLabel = "取消文字识别"
			}
			if iconStateButtonTip(c, "ocr", iconOCR, ocrLabel, "识别当前图片中的文字 ("+commandKey()+"+Shift+O)；右键画布可框选识别", a.ocrRunning, (a.OnOCRResult == nil && a.OnOCRStart == nil) || a.busy).Clicked() {
				if a.ocrRunning {
					if a.ocrCancel != nil {
						a.ocrCancel()
					}
				} else {
					a.recognize(false)
				}
			}

			if iconButtonTip(c, "pin", iconPin, "钉在屏幕上", "钉在屏幕上：只留图片，置于最前", false).Clicked() {
				a.deferUI(a.TogglePin)
			}

			iconButton(c, "save", iconDownload, "保存图片 ("+commandKey()+"+S)", a.busy).Menu(a.imageMenu)

			if iconButtonTip(c, "translate", iconTranslate, "翻译文字", "翻译当前图片中的文字 ("+commandKey()+"+Shift+T)；右键画布可框选翻译", a.ocrRunning || (a.OnOCRTranslateStart == nil && a.OnOCRResult == nil) || a.busy).Clicked() {
				a.recognizeTranslate(false)
			}

			toolbarDivider(c, "div-capture")

			if iconButtonTip(c, "capture", iconCapture, "新截图", "新截图 ("+commandKey()+"+Shift+S)", a.busy || a.OnCapture == nil).Clicked() {
				a.OnCapture()
			}
			scrollTip := "长截图 (" + commandKey() + "+Shift+L)"
			if a.selection != nil {
				scrollTip = "长截图：沿用本次选区 (" + commandKey() + "+Shift+L)"
			}
			if iconButtonTip(c, "scroll", iconScroll, "长截图", scrollTip, a.busy || a.OnScroll == nil).Clicked() {
				a.OnScroll()
			}
			recordTip := "录制屏幕区域"
			if a.selection != nil {
				recordTip = "录屏：沿用本次选区"
			}
			if iconButtonTip(c, "record", iconRecord, "录屏", recordTip, a.busy || a.OnRecord == nil).Clicked() {
				a.OnRecord()
			}
			if iconButton(c, "settings", iconSettings, "设置与快捷键", a.OnSettings == nil).Clicked() {
				a.OnSettings()
			}
		}).Label("图片操作").MinWidth(0).Height(32).Padding(0).Gap(2)
		if !glassOn {
			actionsBar.Grow(1)
		} else {
			actionsBar.Shrink(1)
		}

		copyBtn := ui.PrimaryButton(c.Key("copy"), "复制").Height(32).FontSize(12).Padding(0, 12).Radius(7).Shrink(0).Disabled(a.busy).
			Tooltip("复制图片 (" + commandKey() + "+C)")
		if copyBtn.Clicked() {
			a.Copy()
		}
		if iconButton(c, "close", iconClose, "关闭图片", false).Clicked() {
			a.Close()
		}
	}

	if glassOn {
		bar := ui.Row(c.Key("bottom-bar")).Height(glassBottomBarHeight).Padding(4).Gap(2).MaxWidthPercent(100).
			AlignItems(ui.Center).Radius(12).Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, .18))
		if !a.usesExternalDock() {
			bar.DragWindow()
		}
		brand.ApplyFloatingGlass(c, bar, 0.14, t.Background, t.Border)
		bar.Children(buildContent)
	} else {
		bar := ui.Row(c.Key("bottom-bar")).Height(bottomBarHeight).Padding(0, 8).Gap(4).AlignItems(ui.Center).DragWindow().
			FillWidth().Background(t.Background).BorderWidth(1, 0, 0, 0).BorderColor(t.Border)
		bar.Children(buildContent)
	}
	return styleAnchor
}

func (a *App) stylePopover(c *ui.Context, anchor ui.Element, windowHeight float32) {
	if a.closed || a.panel != PanelStyle {
		return
	}
	style := a.activeStyle()
	open := true
	maxH := min(float32(360), max(float32(210), windowHeight-bottomBarHeight-28))
	t := c.Theme()
	panel := ui.PopoverBase(c.Key("style-popover"), anchor, &open, func(p ui.Element) {
		// Anchor explicitly above the bottom dock with a clean floating gap so
		// the popover never sits flush on top of the toolbar or flips awkwardly.
		radius := float32(12)
		if brand.Glass() {
			radius = 14
		}
		p.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).
			Margin(0, 0, 10, 0).Padding(0).Radius(radius).Clip().
			Shadow(0, 12, 32, 0, ui.RGBA(0, 0, 0, .26))
		brand.ApplyFloatingGlass(c, p, 0.10, t.Background, t.Border)
		a.appearancePanel(c, style, maxH)
	})
	if panel.Dismissed() || !open {
		a.finishEditing()
		a.panel = PanelNone
	}
}

func (a *App) zoomMenu(m *ui.Menu) {
	if m.Item("放大").Chosen() {
		a.zoomIn()
	}
	if m.Item("缩小").Chosen() {
		a.zoomOut()
	}
	m.Separator()
	fitItem := m.Item("适应屏幕")
	if !a.userZoomed {
		fitItem = fitItem.Radio(true)
	}
	if fitItem.Chosen() {
		a.zoomToScreen()
	}
	for _, pct := range []int{50, 100, 150, 200} {
		v := float64(pct) / 100
		item := m.Item(fmt.Sprintf("%d%%", pct))
		if a.userZoomed && math.Abs(a.displayZoom-v) < 0.015 {
			item = item.Radio(true)
		}
		if item.Chosen() {
			a.setZoom(v)
		}
	}
	m.Separator()
	m.Item(fmt.Sprintf("%d × %d px", a.image.Width, a.image.Height)).Disabled(true)
}

func (a *App) imageMenu(m *ui.Menu) {
	if a.cfg.SaveDir != "" {
		if m.Item("快捷保存 " + a.exportFormat.Label() + " (" + commandKey() + "+S)").Disabled(a.busy).Chosen() {
			a.QuickSave()
		}
		m.Separator()
	}
	for _, format := range render.Formats {
		label := "保存 " + format.Label()
		if format.Lossy() {
			label = fmt.Sprintf("保存 %s（%d%%）", format.Label(), int(math.Round(a.exportQuality*100)))
		}
		if m.Item(label).Disabled(a.busy).Chosen() {
			a.exportFormat = format
			a.persistEditorPrefs()
			a.Export()
		}
	}
	m.Submenu("JPEG / WebP 质量", func(m *ui.Menu) {
		for _, quality := range []int{60, 80, 92, 100} {
			if m.Item(fmt.Sprintf("%d%%", quality)).Radio(int(math.Round(a.exportQuality*100)) == quality).Chosen() {
				a.exportQuality = float64(quality) / 100
				a.persistEditorPrefs()
			}
		}
	})
	m.Separator()
	m.Submenu(fmt.Sprintf("缩放（%d%%）", int(math.Round(a.displayZoom*100))), func(m *ui.Menu) {
		if m.Item("放大").Chosen() {
			a.zoomIn()
		}
		if m.Item("缩小").Chosen() {
			a.zoomOut()
		}
		if m.Item("100%").Chosen() {
			a.setZoom(1)
		}
		if m.Item("适应屏幕").Chosen() {
			a.zoomToScreen()
		}
	})
	m.Item(fmt.Sprintf("%d × %d px", a.image.Width, a.image.Height)).Disabled(true)
}

func (a *App) contextMenu(m *ui.Menu) {
	if m.Item("长截图…").Disabled(a.busy || a.OnScroll == nil).Chosen() {
		a.OnScroll()
	}
	if m.Item("录屏…").Disabled(a.busy || a.OnRecord == nil).Chosen() {
		a.OnRecord()
	}
	if m.Item("视频转 GIF…").Disabled(a.OnGIF == nil).Chosen() {
		a.OnGIF()
	}
	m.Separator()
	if m.Item("识别图片文字").Disabled(a.ocrRunning || (a.OnOCRStart == nil && a.OnOCRResult == nil)).Chosen() {
		a.recognize(false)
	}
	if m.Item("框选识别文字").Disabled(a.ocrRunning || (a.OnOCRStart == nil && a.OnOCRResult == nil)).Chosen() {
		a.recognize(true)
	}
	if m.Item("翻译图片文字").Disabled(a.ocrRunning || (a.OnOCRTranslateStart == nil && a.OnOCRResult == nil)).Chosen() {
		a.recognizeTranslate(false)
	}
	if m.Item("框选翻译文字").Disabled(a.ocrRunning || (a.OnOCRTranslateStart == nil && a.OnOCRResult == nil)).Chosen() {
		a.recognizeTranslate(true)
	}
	if m.Item("识别表格 / 导出 Excel").Disabled(a.ocrRunning || (a.OnOCRTableStart == nil && a.OnOCRResult == nil)).Chosen() {
		a.recognizeTable(false)
	}
	if m.Item("复制图片").Disabled(a.busy).Chosen() {
		a.Copy()
	}
	if m.Item("保存图片").Disabled(a.busy).Chosen() {
		a.Export()
	}
	pinItem := m.Item("钉在屏幕上")
	if a.pinned {
		pinItem = pinItem.Checked(true)
	}
	if pinItem.Chosen() {
		a.deferUI(a.TogglePin)
	}
	if !a.pinned && m.Item("裁剪图片").Disabled(a.busy || a.pixels == nil).Chosen() {
		a.startCrop()
	}
	if a.pinned {
		m.Submenu(fmt.Sprintf("不透明度（%d%%）", int(math.Round(a.pinOpacity*100))), func(m *ui.Menu) {
			for _, pct := range []int{100, 85, 70, 50, 30} {
				v := float64(pct) / 100
				item := m.Item(fmt.Sprintf("%d%%", pct))
				if math.Abs(a.pinOpacity-v) < 0.03 {
					item = item.Radio(true)
				}
				if item.Chosen() {
					a.SetPinOpacity(v)
				}
			}
		})
		if m.Item("鼠标穿透").Checked(a.clickThrough).Chosen() {
			a.SetClickThrough(!a.clickThrough)
		}
	}
	m.Separator()
	if m.Item("撤销").Disabled(!a.history.CanUndo() || a.busy).Chosen() {
		a.undo()
	}
	if m.Item("重做").Disabled(!a.history.CanRedo() || a.busy).Chosen() {
		a.redo()
	}
	if a.selected != "" {
		if m.Item("复制标注").Disabled(a.busy).Chosen() {
			a.duplicateSelected()
		}
		if m.Item("标注样式").Disabled(a.busy).Chosen() {
			a.togglePanel(PanelStyle)
		}
		if m.Item("上移一层").Disabled(a.busy).Chosen() {
			a.moveLayer(1)
		}
		if m.Item("下移一层").Disabled(a.busy).Chosen() {
			a.moveLayer(-1)
		}
		if m.Item("删除标注").Disabled(a.busy).Chosen() {
			a.removeSelected()
		}
	}
	m.Separator()
	if m.Item("关闭图片").Chosen() {
		a.Close()
	}
}

func (a *App) activeStyle() *doc.Style {
	if sel := a.selectedAnnotation(); sel != nil {
		s := sel.Style()
		return &s
	}
	if a.tool == doc.ToolSelect {
		return nil
	}
	s := a.styles[a.tool]
	return &s
}

func (a *App) styleTarget() doc.Tool {
	if sel := a.selectedAnnotation(); sel != nil {
		return sel.Type
	}
	return a.tool
}
