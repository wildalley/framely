package editor

import (
	"fmt"
	"math"
	"runtime"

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
	{doc.ToolMosaic, "马赛克", iconMosaic, ui.KeyM, "M"},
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
		[2]string{mod + "+,", "设置与快捷键"},
		[2]string{mod + "++ / " + mod + "+-", "放大 / 缩小"},
		[2]string{mod + "+0", "100%"},
		[2]string{mod + "+滚轮 / 触控板捏合", "缩放"},
		[2]string{"Delete / Backspace", "删除所选标注"},
		[2]string{mod + "+W", "关闭并销毁图片"},
		[2]string{"Esc", "关闭样式 → 取消选择 → 关闭图片"},
		[2]string{"Tab / 方向键", "进入工具栏 / 切换控件"},
		[2]string{"双击文字 / " + mod + "+Enter", "编辑文字 / 完成编辑"},
	)
	for _, it := range toolItems {
		rows = append(rows, [2]string{it.char, it.label})
	}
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
	if a.lastPanel != a.panel {
		a.lastPanel = a.panel
		if a.win != nil {
			a.win.Update(func() { a.accept(func() { a.fitWindow(false) }) })
		}
	}
	if a.pinned {
		a.pinnedView(c)
		return
	}
	ww, wh := c.Size()
	dockH := float32(bottomBarHeight)
	if a.styleBarOpen() {
		dockH += styleBarHeight
	}
	stageW, stageH := max(1, ww-16), max(1, wh-dockH-16)
	z := math.Min(a.zoom, math.Min(float64(stageW)/float64(a.image.Width), float64(stageH)/float64(a.image.Height)))
	a.displayZoom = z

	var styleAnchor ui.Element
	ui.Column(c).Fill().Background(brand.Stage(c)).Children(func() {
		ui.Box(c.Key("stage")).Grow(1).FillWidth().MinHeight(0).Padding(8).Clip().Background(brand.Stage(c)).DragWindow().Children(func() {
			ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				a.canvas(c, z)
			})
		})
		a.styleBar(c, ww)
		styleAnchor = a.bottomBar(c, ww)
		if a.closed || a.image == nil {
			return
		}
		a.stylePopover(c, styleAnchor)
	})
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
	}
	if a.image != nil {
		if !typing && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyO) {
			a.recognize(false)
		}
		if c.Shortcut(ui.Cmd, ui.KeyS) {
			a.Export()
		}
		if c.Shortcut(ui.Cmd, ui.KeyEqual) || c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEqual) {
			a.setZoom(a.displayZoom + 0.1)
		}
		if c.Shortcut(ui.Cmd, ui.KeyMinus) {
			a.setZoom(a.displayZoom - 0.1)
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
	if a.image == nil || a.pinned {
		return // A pinned image has no tools.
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
	a.finishEditing()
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
	b := ui.Button(c.Key(key), "").Size(32, 32).Padding(0).Radius(8).Center().Shrink(0).
		Label(label).Tooltip(label).Disabled(disabled).
		Border(0, ui.Transparent)
	bg := ui.Transparent
	if b.Pressed() {
		bg = c.Theme().SurfacePressed
	} else if b.Hovered() {
		bg = c.Theme().SurfaceHover
	}
	b.Background(bg)
	return b.Children(func() { ui.Icon(c, svg).Size(17, 17).Shrink(0) })
}

func iconToggle(c *ui.Context, key string, svg *ui.SVG, label string, on *bool, disabled bool) ui.Element {
	b := ui.Toggle(c.Key(key), on, "").Size(32, 32).Padding(0).Radius(8).Center().Shrink(0).
		Label(label).Tooltip(label).Disabled(disabled).
		Border(0, ui.Transparent)
	bg := ui.Transparent
	switch {
	case *on && !disabled:
		// A soft accent tile with subtle border and accent glyph marks the active tool.
		bg = brand.Soft(c)
		b.TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.16))
	case b.Pressed():
		bg = c.Theme().SurfacePressed
	case b.Hovered():
		bg = c.Theme().SurfaceHover
	}
	b.Background(bg)
	return b.Children(func() { ui.Icon(c, svg).Size(17, 17).Shrink(0) })
}

// The image window keeps the canvas clear with no top bar or side rail:
// all annotation tools, history, zoom and output actions live in one slim
// bottom dock, with a contextual style bar docked directly above it whenever
// a drawing tool or annotation is active.
const (
	bottomBarHeight = 46
	styleBarHeight  = 40
)

func toolbarDivider(c *ui.Context, key string) {
	ui.Box(c.Key(key)).Width(1).Height(18).Margin(0, 3).Background(c.Theme().Border).Shrink(0)
}

func (a *App) bottomBar(c *ui.Context, width float32) ui.Element {
	var styleAnchor ui.Element
	t := c.Theme()
	ui.Row(c.Key("bottom-bar")).FillWidth().Height(bottomBarHeight).Padding(0, 8).Gap(4).AlignItems(ui.Center).
		Background(t.Background).BorderWidth(1, 0, 0, 0).BorderColor(t.Border).DragWindow().Children(func() {
		// Annotation tool strip on the left inside a subtle pill well.
		ui.Row(c.Key("tools")).Role(ui.RoleToolbar).FocusGroup(ui.Horizontal).Label("标注工具").
			Gap(1).Padding(2).Radius(9).Background(t.Surface).Border(1, t.Border.Alpha(.75)).
			AlignItems(ui.Center).Shrink(0).Disabled(a.busy).Children(func() {
			for _, it := range toolItems {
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
		styleAnchor = iconToggle(c, "style", iconPalette, "样式", &styleOpen, a.busy).
			Tooltip("样式与截图圆角")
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
		ui.Toolbar(c.Key("actions"), func() {
			if iconButton(c, "undo", iconUndo, "撤销 ("+commandKey()+"+Z)", a.busy || !a.history.CanUndo()).Clicked() {
				a.undo()
			}
			if iconButton(c, "redo", iconRedo, "重做 ("+commandKey()+"+Shift+Z)", a.busy || !a.history.CanRedo()).Clicked() {
				a.redo()
			}

			zoomText := fmt.Sprintf("%d%%", int(math.Round(a.displayZoom*100)))
			zoomBtn := ui.Button(c.Key("zoom"), zoomText).Height(30).Padding(0, 8).Radius(7).
				FontFeatures("tnum").FontSize(12).TextColor(t.TextMuted).Shrink(0).
				Border(0, ui.Transparent).Label("缩放比例").
				Tooltip(fmt.Sprintf("%d × %d px · 点击调整缩放", a.image.Width, a.image.Height))
			zbg := ui.Transparent
			if zoomBtn.Pressed() {
				zbg = t.SurfacePressed
			} else if zoomBtn.Hovered() {
				zbg = t.SurfaceHover
			}
			zoomBtn.Background(zbg).Menu(a.zoomMenu)

			toolbarDivider(c, "div-history")

			ocrLabel := "识别文字"
			ocrOn := a.ocrRunning
			if a.ocrRunning {
				ocrLabel = "取消文字识别"
			}
			if iconToggle(c, "ocr", iconOCR, ocrLabel, &ocrOn, a.OnOCRResult == nil || a.busy).
				Tooltip("识别当前图片中的文字 (" + commandKey() + "+Shift+O)；右键画布可框选识别").Changed() {
				if a.ocrRunning {
					if a.ocrCancel != nil {
						a.ocrCancel()
					}
				} else {
					a.recognize(false)
				}
			}

			pinned := a.pinned
			if iconToggle(c, "pin", iconPin, "钉在屏幕上", &pinned, false).Tooltip("钉在屏幕上：只留图片，置于最前").Changed() {
				a.TogglePin()
			}

			iconButton(c, "save", iconDownload, "保存图片 ("+commandKey()+"+S)", a.busy).Menu(a.imageMenu)

			toolbarDivider(c, "div-capture")

			if iconButton(c, "capture", iconCapture, "新截图", a.busy || a.OnCapture == nil).
				Tooltip("新截图 (" + commandKey() + "+Shift+S)").Clicked() {
				a.OnCapture()
			}
			scrollTip := "长截图 (" + commandKey() + "+Shift+L)"
			if a.selection != nil {
				scrollTip = "长截图：沿用本次选区 (" + commandKey() + "+Shift+L)"
			}
			if iconButton(c, "scroll", iconScroll, "长截图", a.busy || a.OnScroll == nil).
				Tooltip(scrollTip).Clicked() {
				a.OnScroll()
			}
			recordTip := "录制屏幕区域"
			if a.selection != nil {
				recordTip = "录屏：沿用本次选区"
			}
			if iconButton(c, "record", iconRecord, "录屏", a.busy || a.OnRecord == nil).
				Tooltip(recordTip).Clicked() {
				a.OnRecord()
			}
			if iconButton(c, "settings", iconSettings, "设置与快捷键", a.OnSettings == nil).Clicked() {
				a.OnSettings()
			}
		}).Label("图片操作").Grow(1).MinWidth(0).Height(36).Padding(0).Gap(2)

		copyBtn := ui.PrimaryButton(c.Key("copy"), "复制").Height(32).Padding(0, 14).Radius(8).Shrink(0).Disabled(a.busy).
			Tooltip("复制图片 (" + commandKey() + "+C)")
		if copyBtn.Clicked() {
			a.Copy()
		}
		if iconButton(c, "close", iconClose, "关闭图片", false).Clicked() {
			a.Close()
		}
	})
	return styleAnchor
}

func (a *App) stylePopover(c *ui.Context, anchor ui.Element) {
	if a.closed || a.panel != PanelStyle {
		return
	}
	style := a.activeStyle()
	open := true
	panel := ui.Popover(c.Key("style-popover"), anchor, &open, func() {
		a.appearancePanel(c, style)
	})
	if panel.Dismissed() || !open {
		a.finishEditing()
		a.panel = PanelNone
	}
}

func (a *App) zoomMenu(m *ui.Menu) {
	if m.Item("放大").Chosen() {
		a.setZoom(a.displayZoom + 0.1)
	}
	if m.Item("缩小").Chosen() {
		a.setZoom(a.displayZoom - 0.1)
	}
	if m.Item("100%").Chosen() {
		a.setZoom(1)
	}
	if m.Item("适应屏幕").Chosen() {
		a.zoomToScreen()
	}
	m.Separator()
	m.Item(fmt.Sprintf("%d × %d px", a.image.Width, a.image.Height)).Disabled(true)
}

func (a *App) imageMenu(m *ui.Menu) {
	for _, format := range render.Formats {
		label := "保存 " + format.Label()
		if format.Lossy() {
			label = fmt.Sprintf("保存 %s（%d%%）", format.Label(), int(math.Round(a.exportQuality*100)))
		}
		if m.Item(label).Disabled(a.busy).Chosen() {
			a.exportFormat = format
			a.Export()
		}
	}
	m.Submenu("JPEG / WebP 质量", func(m *ui.Menu) {
		for _, quality := range []int{60, 80, 92, 100} {
			if m.Item(fmt.Sprintf("%d%%", quality)).Radio(int(math.Round(a.exportQuality*100)) == quality).Chosen() {
				a.exportQuality = float64(quality) / 100
			}
		}
	})
	m.Separator()
	m.Submenu(fmt.Sprintf("缩放（%d%%）", int(math.Round(a.displayZoom*100))), func(m *ui.Menu) {
		if m.Item("放大").Chosen() {
			a.setZoom(a.displayZoom + 0.1)
		}
		if m.Item("缩小").Chosen() {
			a.setZoom(a.displayZoom - 0.1)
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
	if m.Item("识别图片文字").Disabled(a.ocrRunning || a.OnOCRResult == nil).Chosen() {
		a.recognize(false)
	}
	if m.Item("框选识别文字").Disabled(a.ocrRunning || a.OnOCRResult == nil).Chosen() {
		a.recognize(true)
	}
	if m.Item("复制图片").Disabled(a.busy).Chosen() {
		a.Copy()
	}
	if m.Item("保存图片").Disabled(a.busy).Chosen() {
		a.Export()
	}
	if m.Item("钉在屏幕上").Checked(a.pinned).Chosen() {
		a.TogglePin()
	}
	m.Separator()
	if m.Item("撤销").Disabled(!a.history.CanUndo() || a.busy).Chosen() {
		a.undo()
	}
	if m.Item("重做").Disabled(!a.history.CanRedo() || a.busy).Chosen() {
		a.redo()
	}
	if a.selected != "" {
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
