package desktop

import (
	"context"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/editor"
	"github.com/wildalley/framely/internal/niribind"
)

func (v *settingsWindow) shortcutsTab(c *ui.Context) {
	s := v.app
	t := c.Theme()
	sectionHeading(c, "快捷键", "配置全局触发键，并查看图片窗口常用操作。")
	ui.Column(c).Gap(10).Children(func() {
		if s.shortcutError != "" {
			settingCard(c, func() {
				ui.Text(c, "快捷键不可用："+s.shortcutError).FontSize(12).TextColor(t.Danger)
				if runtime.GOOS == "linux" {
					ui.Row(c).Children(func() {
						if niribind.Current() {
							if ui.Button(c.Key("niri-shortcut"), "配置 niri 快捷键").Disabled(v.saving || s.shortcutPending || v.recording).Clicked() {
								v.setupNiri()
							}
						} else if ui.Button(c.Key("authorize-shortcut"), "授权快捷键").Disabled(v.saving || s.shortcutPending || v.recording).Clicked() {
							v.save()
						}
					})
				}
			})
		}
		if s.shortcutPending {
			ui.Text(c, "正在请求系统快捷键授权，请在系统弹窗中确认。").FontSize(12).TextColor(t.TextMuted)
		}
		if s.shortcutSystemManaged {
			settingCard(c, func() {
				ui.Text(c, "全局快捷键").FontWeight(600)
				globalKeyRow(c, s.shortcutDescription, "截图")
				if capture.ScrollingSupported() {
					key := s.scrollShortcutDescription
					if key == "" {
						key = "未绑定"
					}
					globalKeyRow(c, key, "长截图")
				}
				globalKeyRow(c, s.recordShortcutDescription, "录屏")
				ui.Text(c, "再次按下可结束长截图或录屏；系统改键后自动更新。").FontSize(12).TextColor(t.TextMuted)
				ui.Row(c).Children(func() {
					if ui.Button(c, "配置系统快捷键").Disabled(v.saving || s.shortcutPending).Clicked() {
						v.configureShortcuts()
					}
				})
			})
		} else {
			settingCard(c, func() {
				ui.Text(c, "截图快捷键").FontWeight(600)
				ui.Column(c.Key("capture-shortcut")).Gap(6).Children(func() { v.shortcutEntry(c, false, false); v.fieldError(c, "captureShortcut") })
				current := s.shortcutDescription
				if current == "" {
					current = "未绑定"
				}
				ui.Text(c, "当前按键："+current).FontSize(12).TextColor(t.TextMuted)
			})
			if capture.ScrollingSupported() {
				settingCard(c, func() {
					ui.Text(c, "长截图快捷键").FontWeight(600)
					ui.Column(c.Key("scroll-shortcut")).Gap(6).Children(func() { v.shortcutEntry(c, true, false); v.fieldError(c, "scrollShortcut") })
					ui.Text(c, "留空不绑定。按下开始长截图，再次按下完成。").FontSize(12).TextColor(t.TextMuted)
				})
			}
			settingCard(c, func() {
				ui.Text(c, "录屏快捷键").FontWeight(600)
				ui.Column(c.Key("record-shortcut")).Gap(6).Children(func() { v.shortcutEntry(c, false, true); v.fieldError(c, "recordShortcut") })
				ui.Text(c, "留空不绑定。开始录屏并沿用上次区域，再次按下结束。").FontSize(12).TextColor(t.TextMuted)
			})
		}
	})
	settingCard(c, func() {
		ui.Text(c, "图片窗口快捷键").FontWeight(600)
		ui.Text(c, "以下按键仅在图片窗口中生效；输入文字时保留文本编辑操作。").FontSize(12).TextColor(t.TextMuted)
		for _, row := range editor.ShortcutRows() {
			keyRow(c, row[0], row[1])
		}
	})
	settingCard(c, func() {
		ui.Text(c, "选区操作").FontWeight(600)
		sizeMod := "Ctrl"
		if runtime.GOOS == "darwin" {
			sizeMod = "Cmd"
		}
		keyRow(c, "单击 / 滚轮 / Tab", "选中吸附区域 / 切换嵌套层级")
		keyRow(c, "按住 Alt", "临时关闭自动吸附与边缘磁吸")
		keyRow(c, "拖动 / 空格", "框选 / 整体移动选区")
		keyRow(c, "方向键 / "+sizeMod+"+方向键", "微调位置 / 宽高（加 Shift 为 10px）")
		keyRow(c, "Enter / Esc", "确认复制 / 取消")
	})
}

// setupNiri is an application configuration confirmation, not a simulated
// system permission dialog. The user sees the key, command and files first.
func (v *settingsWindow) setupNiri() {
	if v.saving || v.app.shortcutPending || v.recording {
		return
	}
	next := v.draft
	if err := next.Validate(); err != nil {
		v.showValidationErrors(err)
		return
	}
	v.recording, v.saving, v.confirming, v.notice = false, true, true, ""
	v.app.worker(func() {
		plan, err := niribind.PrepareShortcuts(next.CaptureShortcut, next.ScrollShortcut, next.RecordShortcut)
		if err != nil {
			v.later(func() { v.saving, v.confirming = false, false; v.notice = err.Error() })
			return
		}
		if v.ctx.Err() != nil {
			return
		}
		result, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: v.win, Type: mygo.MessageQuestion, Title: "配置 niri 截图快捷键",
			Message: "将 " + config.DisplayShortcut(plan.Key) + " 设置为截图快捷键，长截图设置为 " + config.DisplayShortcut(plan.ScrollKey) + "，录屏设置为 " + config.DisplayShortcut(plan.RecordKey) + "（空白为不绑定）？",
			Detail:  "这会在 niri 配置中添加一条 include，并创建 " + brand.Name + " 管理的按键文件。若该组合已有操作，将由 " + brand.Name + " 截图替换；更换按键会恢复原操作。原配置会先备份，取消不做修改。\n\n配置：" + plan.ConfigPath + "\n按键文件：" + plan.ShortcutPath + "\n执行：" + plan.Command + " --capture",
			Buttons: []string{"取消", "配置快捷键"}, DefaultButton: 0, CancelButton: 0,
		})
		v.later(func() {
			v.confirming = false
			if err != nil || result.Button != 1 {
				v.saving = false
				if err != nil {
					v.notice = err.Error()
				}
				return
			}
			v.app.applySettings(v.ctx, next, func(ctx context.Context, cfg config.Config) error {
				return plan.Apply(ctx, func() error { return v.app.shortcuts.Apply(ctx, cfg) })
			}, func(err error) {
				if v.ctx.Err() != nil {
					return
				}
				v.saving = false
				if err != nil {
					v.notice = "配置失败：" + err.Error()
				} else {
					v.notice = "niri 快捷键已配置，请按下组合键验证。"
				}
				v.win.Invalidate()
			})
		})
	})
}

// All shortcut configuration and reference now share the settings window.
func (s *application) showKeys() {
	s.showSettings("")
	s.settings.tab = 0
	s.settings.win.Invalidate()
}

func (v *settingsWindow) configureShortcuts() {
	if v.saving || v.app.shortcutPending {
		return
	}
	v.saving = true
	v.notice = "请在系统弹窗中设置快捷键；关闭弹窗后查看上方实际按键。"
	v.app.worker(func() {
		err := v.app.shortcuts.Configure(v.ctx)
		v.later(func() {
			v.saving = false
			if err != nil {
				v.notice = err.Error()
			}
		})
	})
}
