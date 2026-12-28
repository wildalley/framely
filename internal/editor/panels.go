package editor

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

func panelTitle(c *ui.Context, title, hint string) {
	ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontWeight(600)
		if hint != "" {
			ui.Text(c, hint).FontSize(12).TextColor(c.Theme().TextMuted)
		}
	})
}

// changeStyle changes the look of the selection, and the preset of its
// tool, or else of the active tool. live changes hold the slider's
// transaction instead of making a step each.
func (a *App) changeStyle(change func(*doc.Style), live bool) {
	t := a.styleTarget()
	if t == doc.ToolSelect {
		return
	}
	preset := a.styles[t]
	change(&preset)
	a.styles[t] = preset
	if !live {
		a.persistEditorPrefs()
	}
	list := a.history.Present()
	i := doc.IndexOf(list, a.selected)
	if i < 0 {
		return
	}
	an := list[i].Clone()
	s := an.Style()
	change(&s)
	an.SetStyle(s)
	next := doc.Replace(list, i, an)
	if live {
		a.history.SetTransient(next)
	} else {
		a.history.Commit(next)
	}
}

// slider is a labeled slider whose drag is one step of the history.
func (a *App) slider(c *ui.Context, key, label string, value, lo, hi float64, suffix string, set func(v float64, live bool)) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, label).TextColor(c.Theme().TextMuted).FontSize(12)
			ui.Textf(c, "%d%s", int(math.Round(value)), suffix).FontFeatures("tnum").FontSize(12)
		})
		v := value
		s := ui.SliderBase(c.Key(key), &v, lo, hi).Step(1).Label(label).FillWidth().Height(22).Padding(0, 6)
		hovered := s.Hovered() || s.Dragging()
		s.Draw(func(p *ui.Painter, r ui.Rect) {
			frac := float32(clamp((v-lo)/(hi-lo), 0, 1))
			drawSliderTrack(p, r, frac, 3.5, 5.5, hovered)
		})
		held := s.Pressed() || s.Dragging()
		if s.Changed() {
			if held {
				if a.slidingKey == "" {
					a.slidingKey = key
					a.history.Begin()
				}
				set(v, true)
			} else {
				set(v, false)
			}
		}
		if a.slidingKey == key && !held {
			a.slidingKey = ""
			a.history.End()
			a.persistEditorPrefs()
		}
	})
}

func (a *App) stylePanel(c *ui.Context, style doc.Style) {
	target := a.styleTarget()
	sel := a.selectedAnnotation()
	hint := "下次绘制"
	if sel != nil {
		hint = "编辑所选"
	}
	panelTitle(c, toolName(target), hint)
	if target == doc.ToolMosaic {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "打码方式").TextColor(c.Theme().TextMuted).FontSize(12)
			a.blurModeSegmented(c, style.Blur)
		})
	}
	if target == doc.ToolRectangle {
		a.cornerControl(c, "annotation-corners", "矩形圆角", style.CornerRatio, func(v float64, live bool) { a.changeStyle(func(s *doc.Style) { s.CornerRatio = v }, live) })
	}
	if target != doc.ToolMosaic {
		ui.Row(c.Key("panel-colors")).FillWidth().Gap(8).Wrap().Children(func() {
			for _, col := range doc.Colors {
				a.colorDot(c, col, strings.EqualFold(style.Color, col))
			}
		})
	}
	if target != doc.ToolMosaic && target != doc.ToolText && target != doc.ToolStep {
		hi := 16.0
		if target == doc.ToolHighlighter {
			hi = 40
		}
		a.slider(c, "stroke", "粗细", style.StrokeWidth, 1, hi, "px", func(v float64, live bool) {
			a.changeStyle(func(s *doc.Style) { s.StrokeWidth = v }, live)
		})
	}
	if target == doc.ToolText || target == doc.ToolStep {
		label := "字号"
		if target == doc.ToolStep {
			label = "尺寸"
		}
		a.slider(c, "font", label, style.FontSize, 12, 96, "px", func(v float64, live bool) {
			a.changeStyle(func(s *doc.Style) { s.FontSize = v }, live)
		})
	}
	if sel != nil && sel.Type == doc.ToolStep {
		ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "编号").TextColor(c.Theme().TextMuted).FontSize(12)
			a.stepStepper(c, sel.Step)
		})
	}
	if target != doc.ToolMosaic {
		a.slider(c, "opacity", "不透明度", style.Opacity*100, 10, 100, "%", func(v float64, live bool) {
			a.changeStyle(func(s *doc.Style) { s.Opacity = v / 100 }, live)
		})
	}
	if sel != nil && sel.Type == doc.ToolText && a.editingID == "" {
		ui.Text(c, "文字").FontSize(12).TextColor(c.Theme().TextMuted)
		text := sel.TextValue()
		field := ui.TextArea(c.Key("style-text"), &text).Bind(&a.styleText).Label("标注文字").Lines(2, 6).FillWidth()
		if field.Changed() {
			if !a.textEdit {
				a.textEdit = true
				a.history.Begin()
			}
			list := a.history.Present()
			if i := doc.IndexOf(list, sel.ID); i >= 0 {
				an := list[i].Clone()
				an.SetText(text)
				a.history.SetTransient(doc.Replace(list, i, an))
			}
		}
		if a.textEdit && !field.Focused() {
			a.textEdit = false
			a.history.End()
		}
	}
	if sel != nil {
		ui.Row(c).Gap(6).Children(func() {
			if iconButton(c, "layer-down", iconDown, "下移一层", false).Clicked() {
				a.moveLayer(-1)
			}
			if iconButton(c, "layer-up", iconUp, "上移一层", false).Clicked() {
				a.moveLayer(1)
			}
			if iconButton(c, "delete", iconTrash, "删除 (Delete)", false).TextColor(c.Theme().Danger).Clicked() {
				a.removeSelected()
			}
		})
	}
}

func (a *App) cornerControl(c *ui.Context, key, label string, ratio float64, set func(float64, bool)) {
	a.slider(c, key, label, ratio*100, 0, 100, "%", func(v float64, live bool) { set(v/100, live) })
	ui.Row(c.Key(key + "-presets")).Gap(4).Wrap().Children(func() {
		for _, percent := range []int{0, 10, 25, 50, 75, 100} {
			on := math.Abs(ratio*100-float64(percent)) < 0.5
			toggle := ui.Toggle(c.Key(fmt.Sprintf("%s-%d", key, percent)), &on, fmt.Sprintf("%d%%", percent)).Label(fmt.Sprintf("%s %d%%", label, percent)).Height(24).Padding(0, 6).Radius(6).FontSize(11)
			if on {
				toggle.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, c.Theme().Accent)
			} else if brand.Glass() {
				brand.GlassButton(c, toggle)
			}
			if toggle.Changed() {
				a.finishEditing()
				set(float64(percent)/100, false)
			}
		}
	})
}

func (a *App) appearancePanel(c *ui.Context, style *doc.Style, maxHeight float32) {
	theme := *c.Theme()
	theme.ScrollbarWidth = 3
	theme.Scrollbar = theme.Text.Alpha(.5)
	h := max(float32(190), maxHeight)
	ui.Themed(c, &theme).Background(ui.Transparent).Width(styleWidth).Height(h).Padding(10).Gap(8).Children(func() {
		before := a.appearanceTab
		ui.Tabs(c, &a.appearanceTab, "标注", "截图")
		if before != a.appearanceTab {
			a.finishEditing()
		}
		ui.Scroll(c.Key("appearance-content")).Grow(1).MinHeight(0).Gap(8).Children(func() {
			if a.appearanceTab == 0 {
				if style != nil {
					a.stylePanel(c, *style)
				} else {
					ui.Text(c, "选中标注或选择绘图工具后，可在此调整样式。").TextColor(c.Theme().TextMuted)
				}
			} else {
				a.cornerControl(c, "image-corners", "截图圆角", a.history.ImageCornerRatio(), func(v float64, _ bool) { a.history.SetImageCornerRatio(v) })
				ui.Box(c).FillWidth().Height(1).Background(brand.GlassDivider(c))
				panelTitle(c, "美化导出", "复制与保存生效")
				ui.Row(c.Key("beautify-presets")).FillWidth().Gap(5).Wrap().Children(func() {
					t := c.Theme()
					for _, preset := range render.BeautifyPresets {
						c0, c1, label := render.BeautifyPalette(preset)
						on := a.beautify.Preset == preset
						chip := ui.Toggle(c.Key("beautify-"+string(preset)), &on, "").Height(26).Padding(0, 8).Gap(5).Radius(7).
							AlignItems(ui.Center).Label("美化背景 " + label)
						if on {
							chip.Background(brand.Soft(c)).Border(1, t.Accent)
						} else if chip.Hovered() {
							chip.Background(t.SurfaceHover).Border(1, brand.GlassWellBorder(c))
						} else {
							chip.Background(brand.GlassWell(c)).Border(1, brand.GlassWellBorder(c))
						}
						chip.Children(func() {
							if preset != render.BeautifyNone {
								ui.Box(c).Size(11, 11).Radius(5.5).
									Background(ui.RGBA(uint8((int(c0.R)+int(c1.R))/2), uint8((int(c0.G)+int(c1.G))/2), uint8((int(c0.B)+int(c1.B))/2), 1)).
									Border(1, t.Text.Alpha(.2)).Shrink(0)
							}
							ink := t.Text
							if on {
								ink = brand.Ink(c)
							}
							ui.Text(c, label).FontSize(11).TextColor(ink).SingleLine()
						})
						if chip.Changed() {
							a.beautify.Preset = preset
							if a.beautify.Padding <= 0 {
								a.beautify.Padding = 36
							}
							a.persistEditorPrefs()
						}
					}
				})
				if a.beautify.Preset != render.BeautifyNone {
					a.slider(c, "beautify-padding", "外边距", float64(a.beautify.Padding), 16, 96, "px", func(v float64, live bool) {
						a.beautify.Padding = int(math.Round(v))
						if !live {
							a.persistEditorPrefs()
						}
					})
					a.slider(c, "beautify-radius", "卡片圆角", a.beautify.Radius, 0, 32, "px", func(v float64, live bool) {
						a.beautify.Radius = v
						if !live {
							a.persistEditorPrefs()
						}
					})
					if ui.Checkbox(c.Key("beautify-shadow"), &a.beautify.Shadow, "添加柔和阴影").Changed() {
						a.persistEditorPrefs()
					}
				}
			}
		})
	})
}
