package desktop

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
)

func (v *settingsWindow) recordingTab(c *ui.Context) {
	s := v.app
	sectionHeading(c, "录屏与 GIF", "区域录制为 MP4（30/60 fps），结束后可直接截取片段导出 GIF。")
	settingCard(c, func() {
		ui.Text(c, "保存位置").FontWeight(600)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			dir := v.draft.RecordDir
			if dir == "" {
				dir = s.recordDirFor("") + "（默认）"
			}
			ui.Text(c, dir).FontSize(12).MaxLines(2).Grow(1).MinWidth(0).Tooltip(dir).Selectable()
			if ui.Button(c.Key("record-dir"), "更改…").Disabled(v.saving).Clicked() {
				v.chooseRecordDir()
			}
			if v.draft.RecordDir != "" && ui.Button(c.Key("record-dir-default"), "恢复默认").Disabled(v.saving).Clicked() {
				v.draft.RecordDir = ""
			}
		})
		v.fieldError(c, "recordDir")
		ui.Checkbox(c.Key("ask-record-path"), &v.draft.AskRecordPath, "每次录屏和导出 GIF 时询问保存位置").Disabled(v.saving)
	})
	ui.Row(c).Gap(8).Children(func() {
		if ui.Button(c, "打开录屏").Disabled(s.captureBusy).Clicked() {
			s.showVideo()
		}
		if ui.Button(c, "视频转 GIF…").Clicked() {
			s.showGIF()
		}
	})
}

func (v *settingsWindow) permissionsTab(c *ui.Context) {
	s := v.app
	t := c.Theme()
	sectionHeading(c, "权限与长截图", "管理自动滚动行为及桌面环境的截图与共享权限。")
	settingCard(c, func() {
		ui.Text(c, "长截图").FontWeight(600)
		ui.Checkbox(c.Key("automatic-scroll"), &v.draft.AutomaticScroll, "长截图自动向下滚动").Disabled(v.saving || !capture.ScrollingSupported())
		ui.Text(c, "长截图需要持续共享所选窗口或显示器；截图快捷键授权与屏幕共享是两个独立权限。").FontSize(12).TextColor(t.TextMuted)
		if v.streamIssue != "" {
			ui.Text(c, v.streamIssue).FontSize(12).TextColor(t.Danger).Selectable()
		} else {
			ui.Text(c, "在鼠标所在显示器框选，松开后滚动页面或拖动滚动条。自动滚动不可用时，可缓慢手动滚动。").FontSize(12).TextColor(t.TextMuted)
		}
		if !capture.ScrollingSupported() {
			ui.Text(c, "当前系统暂不支持长截图。").FontSize(12).TextColor(t.TextMuted)
		}
		if runtime.GOOS == "linux" {
			ui.Text(c, "默认手动滚动；每块显示器首次使用时请选择对应共享来源，之后分别记住。自动模式需要额外的鼠标控制授权。").FontSize(12).TextColor(t.TextMuted)
		}
		ui.Row(c).Wrap().Gap(8).Children(func() {
			if ui.Button(c, "打开长截图").Disabled(s.captureBusy || !capture.ScrollingSupported()).Clicked() {
				s.showScroll()
			}
			if runtime.GOOS == "linux" {
				if ui.Button(c, "更换共享来源").Disabled(s.captureBusy || v.saving).Clicked() {
					v.app.worker(func() {
						err := capture.ForgetScrollSource()
						v.later(func() {
							if err != nil {
								v.notice = err.Error()
								return
							}
							if s.scroll != nil {
								s.scroll.start()
							} else {
								s.showScroll()
							}
						})
					})
				}
				if ui.Button(c, "重新检查权限").Disabled(v.accessLoading || v.asking).Clicked() {
					v.refreshAccess()
				}
			}
		})
	})
	if runtime.GOOS == "linux" {
		settingCard(c, func() {
			ui.Text(c, "截图权限").FontWeight(600)
			if v.accessLoading {
				ui.Text(c, "正在读取权限…").FontSize(12).TextColor(t.TextMuted)
			} else {
				hint := "使用系统选区界面。"
				switch v.access {
				case capture.AccessGranted:
					hint = "已授权，截图直接进入选区。"
				case capture.AccessUnknown:
					hint = "尚未授权，截图使用系统选区。"
				case capture.AccessDenied:
					hint = "已拒绝，可在系统的应用设置中允许 " + brand.Name + " 截图。"
				}
				ui.Text(c, hint).FontSize(12).TextColor(t.TextMuted)
				if v.access == capture.AccessUnknown {
					label := "允许直接选区"
					if v.asking {
						label = "等待授权…"
					}
					ui.Row(c).Children(func() {
						if ui.Button(c.Key("grant"), label).Disabled(v.asking || s.captureBusy).Clicked() {
							v.askAccess()
						}
					})
				}
			}
		})
	}
}

func (v *settingsWindow) refreshAccess() {
	if runtime.GOOS != "linux" || v.accessLoading {
		return
	}
	v.accessLoading = true
	v.app.worker(func() {
		access := capture.ScreenshotAccessContext(v.ctx)
		issue := capture.StreamConfigurationIssue()
		v.later(func() { v.access = access; v.streamIssue = issue; v.accessLoading = false })
	})
}

func (v *settingsWindow) askAccess() {
	v.asking = true
	v.win.Focus()
	v.app.worker(func() {
		_, err := capture.ScreenshotContext(v.ctx, false)
		access := capture.ScreenshotAccessContext(v.ctx)
		v.later(func() {
			v.asking = false
			v.access = access
			if err != nil && !cancelled(err) {
				v.notice = err.Error()
			}
		})
	})
}

// chooseRecordDir only changes the draft; "保存设置" applies it.
func (v *settingsWindow) chooseRecordDir() {
	current := v.app.recordDirFor(v.draft.RecordDir)
	v.app.worker(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: v.win, Title: "选择录屏保存位置", DefaultPath: current, Directory: true, CreateDirectories: true})
		v.later(func() {
			if err != nil {
				v.notice = "选择文件夹失败：" + err.Error()
			} else if len(paths) > 0 {
				v.draft.RecordDir = paths[0]
				v.notice = "点击“保存设置”后生效。"
			}
		})
	})
}

func (v *settingsWindow) chooseSaveDir() {
	current := v.draft.SaveDir
	v.app.worker(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: v.win, Title: "选择截图默认保存位置", DefaultPath: current, Directory: true, CreateDirectories: true})
		v.later(func() {
			if err != nil {
				v.notice = "选择文件夹失败：" + err.Error()
			} else if len(paths) > 0 {
				v.draft.SaveDir = paths[0]
				v.notice = "点击“保存设置”后生效。"
			}
		})
	})
}
