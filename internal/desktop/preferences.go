package desktop

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/niribind"
	"github.com/wildalley/framely/internal/translate"
)

type settingsWindow struct {
	app                 *application
	win                 *mygo.Window
	ctx                 context.Context
	cancel              context.CancelFunc
	draft               config.Config
	autostart           bool
	access              capture.Access
	accessLoading       bool
	asking              bool
	saving              bool
	confirming          bool
	recording           bool
	recordingScroll     bool
	recordingVideo      bool
	recordingMods       ui.Modifiers
	shortcutHint        string
	shortcutInvalid     bool
	notice              string
	validationAttempted bool
	fieldErrors         map[string]string
	tab                 int
	streamIssue         string

	// Translation keys being entered; empty keeps what is stored.
	trID, trKey     string
	trStored        map[string]bool // provider → a key is stored
	trTesting       bool
	trResult        string
	trModels        []string // discovered OpenAI-compatible models
	trModelsLoading bool
	trModelsNote    string
	models          map[string]*modelState // direction → offline model
	llmModels       map[string]*modelState // LocalLLMModel.ID → download state
	llmRuntimePath  string
	llmRuntimeErr   string
	llmRuntimeCheck bool
	llmUseMirror    bool
}

func (s *application) showSettings(notice string) {
	s.showSettingsTab(-1, notice)
}

func (s *application) showSettingsTab(tab int, notice string) {
	if s.scroll != nil && s.scroll.running {
		s.scroll.show()
	}
	if s.settings != nil {
		if tab >= 0 && tab < len(settingsNavItems) {
			s.settings.tab = tab
		}
		if notice != "" {
			s.settings.notice = notice
		}
		s.settings.win.Show()
		s.settings.win.Focus()
		s.settings.win.Invalidate()
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	v := &settingsWindow{app: s, ctx: ctx, cancel: cancel, draft: s.cfg, autostart: mygo.App.OpenAtLogin(),
		access: capture.AccessUnsupported, notice: notice}
	if tab >= 0 && tab < len(settingsNavItems) {
		v.tab = tab
	}
	v.draft.Theme = config.NormalizeTheme(v.draft.Theme)
	v.draft.Appearance = config.NormalizeAppearance(v.draft.Appearance)
	v.win = mygo.NewWindow(mygo.WindowOptions{
		Title: brand.Title("设置"), Width: 740, Height: 600, MinWidth: 420, MinHeight: 380,
		UseContentSize: true, DisableMaximize: true, DisableFullScreen: true,
		Vibrancy: brand.WindowVibrancy(), Content: ui.View(v.view),
	})
	s.settings = v
	v.win.OnClosed(func() {
		v.cancel()
		v.recording = false
		brand.SetScheme(brand.NormalizeScheme(s.cfg.Theme))
		brand.SetAppearance(brand.NormalizeAppearance(s.cfg.Appearance))
		brand.SetGlass(s.cfg.GlassUI)
		s.syncAppearanceWindows()
		if s.settings == v {
			s.settings = nil
		}
		s.maybeQuit()
	})
	v.refreshAccess()
}

func (v *settingsWindow) later(fn func()) {
	v.app.dispatch(func() {
		if v.ctx.Err() == nil {
			fn()
			v.win.Invalidate()
		}
	})
}

var settingsNavItems = []string{"快捷键", "常规", "录屏", "权限与长截图", "翻译"}

var settingsNavIcons = []*ui.SVG{
	ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="5" width="20" height="14" rx="2.5"/><path d="M6 9h.01M10 9h.01M14 9h.01M18 9h.01M8 13h.01M12 13h.01M16 13h.01M7 16h10"/></svg>`)),
	ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><line x1="4" y1="7" x2="20" y2="7"/><line x1="4" y1="17" x2="20" y2="17"/><circle cx="9" cy="7" r="2.2" fill="currentColor" stroke="none"/><circle cx="15" cy="17" r="2.2" fill="currentColor" stroke="none"/></svg>`)),
	ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2.5" y="6" width="13.5" height="12" rx="2.5"/><path d="m16 10 5.5-3v10L16 14z"/></svg>`)),
	ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3 5 6v6c0 4.5 3 7.8 7 9 4-1.2 7-4.5 7-9V6l-7-3z"/><path d="m9.2 12.2 2 2 3.8-4.2"/></svg>`)),
	ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6h9M8.5 4v2m3 0c-.6 3.5-2.6 6.4-6 8.3M6.5 9.2c1.2 1.8 2.8 3.3 4.8 4.4"/><path d="m13 20 3.5-9 3.5 9m-5.8-2.6h4.6"/></svg>`)),
}

func (v *settingsWindow) setThemePreview(theme string) {
	theme = config.NormalizeTheme(theme)
	v.draft.Theme = theme
	brand.SetScheme(brand.NormalizeScheme(theme))
	if v.app != nil {
		v.app.syncAppearanceWindows()
	}
}

func (v *settingsWindow) setAppearancePreview(mode string) {
	mode = config.NormalizeAppearance(mode)
	v.draft.Appearance = mode
	brand.SetAppearance(brand.NormalizeAppearance(mode))
	if v.app != nil {
		v.app.syncAppearanceWindows()
	}
}

func (v *settingsWindow) setGlassPreview(on bool) {
	v.draft.GlassUI = on
	brand.SetGlass(on)
	if v.app != nil {
		v.app.syncAppearanceWindows()
	}
}

func (v *settingsWindow) themeCard(c *ui.Context, key, id, title, desc string, swatches [3]ui.Color) {
	t := c.Theme()
	active := config.NormalizeTheme(v.draft.Theme) == id
	card := ui.Toggle(c.Key(key), &active, "").Grow(1).Basis(0).MinWidth(130).
		Padding(10, 12).Radius(10).Label(title).Tooltip(desc)
	if active {
		card.Background(brand.Soft(c)).Border(1.5, t.Accent)
	} else if card.Hovered() {
		card.Background(t.SurfaceHover).Border(1, brand.GlassWellBorder(c))
	} else {
		bg := t.Background
		if brand.Glass() {
			bg = brand.GlassWell(c)
		}
		card.Background(bg).Border(1, brand.GlassWellBorder(c))
	}
	card.Children(func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				titleEl := ui.Text(c, title).FontSize(13).FontWeight(600)
				if active {
					titleEl.TextColor(brand.Ink(c))
				}
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					for _, sw := range swatches {
						ui.Box(c).Size(12, 12).Radius(6).Background(sw).Border(1, t.Text.Alpha(.18))
					}
				})
			})
			ui.Text(c, desc).FontSize(12).TextColor(t.TextMuted).MaxLines(2)
		})
	})
	if card.Changed() {
		v.setThemePreview(id)
	}
}

func (v *settingsWindow) sidebar(c *ui.Context) {
	t := c.Theme()
	side := ui.Column(c.Key("settings-sidebar")).Width(172).FillHeight().Shrink(0).
		Padding(14, 10).Gap(12)
	brand.ApplySidebarGlass(c, side, t.Surface, t.Border)
	side.Children(func() {
		ui.Row(c).Padding(4, 6).Gap(8).AlignItems(ui.Center).Children(func() {
			brandMark(c, 26)
			ui.Column(c).Gap(1).MinWidth(0).Children(func() {
				ui.Text(c, brand.Name).FontSize(14).FontWeight(700).MaxLines(1)
				ui.Text(c, brand.ChineseName+" "+Version).FontSize(12).TextColor(t.TextMuted).MaxLines(1)
			})
		})
		ui.Column(c.Key("settings-nav")).Role(ui.RoleTabList).Gap(3).FillWidth().Grow(1).Children(func() {
			for i, label := range settingsNavItems {
				selected := v.tab == i
				btn := ui.Toggle(c.Key("nav-"+label), &selected, "").FillWidth().Height(36).
					Padding(0, 10).Gap(8).Radius(8).Label(label).Border(0, ui.Transparent).Justify(ui.Start).AlignItems(ui.Center)
				switch {
				case selected:
					btn.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.16))
				case btn.Pressed():
					btn.Background(t.SurfacePressed)
				case btn.Hovered():
					btn.Background(t.SurfaceHover)
				default:
					btn.Background(ui.Transparent)
				}
				btn.Children(func() {
					iconColor := t.TextMuted
					weight := 400
					if selected {
						iconColor = brand.Ink(c)
						weight = 600
					}
					if i < len(settingsNavIcons) {
						ui.Icon(c, settingsNavIcons[i]).Size(15, 15).TextColor(iconColor).Shrink(0).AccessHidden(true)
					}
					ui.Text(c, label).FontSize(13).FontWeight(weight).MaxLines(1)
				})
				if btn.Changed() && v.tab != i {
					v.stopRecording()
					v.tab = i
				}
			}
		})
	})
}

func (v *settingsWindow) view(c *ui.Context) {
	panelTheme(c)
	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	}
	if v.validationAttempted {
		v.updateFieldErrors()
	}
	if !v.recording && (c.Shortcut(0, ui.KeyEscape) || c.Shortcut(ui.Cmd, ui.KeyW)) {
		v.win.Close()
		return
	}
	s := v.app
	t := c.Theme()
	width, _ := c.Size()
	useSidebar := width >= 540

	contentPane := func() {
		ui.Column(c.Key("settings-main")).Grow(1).FillHeight().MinWidth(0).Background(ui.Transparent).Children(func() {
			if !useSidebar {
				hdr := ui.Column(c).FillWidth().Padding(12, 14, 8).Gap(10)
				brand.ApplyGlassBar(c, hdr, false, t.Background, t.Border)
				hdr.Children(func() {
					panelHeader(c, "设置", brand.Name+" "+brand.ChineseName+" "+Version, nil)
					previousTab := v.tab
					ui.Tabs(c, &v.tab, settingsNavItems...)
					if previousTab != v.tab {
						v.stopRecording()
					}
				})
			}

			pad := float32(20)
			if !useSidebar {
				pad = 14
			}
			ui.Scroll(c.Key("settings-content")).Grow(1).MinHeight(0).FillWidth().Padding(pad).Gap(14).Children(func() {
				switch v.tab {
				case 0:
					v.shortcutsTab(c)
				case 1:
					v.generalTab(c, useSidebar)
				case 2:
					v.recordingTab(c)
				case 4:
					v.translateSettings(c)
				default:
					v.permissionsTab(c)
				}

				if v.confirming {
					ui.Text(c, "请在配置确认框中选择是否设置 niri 快捷键。").FontSize(12).TextColor(t.TextMuted)
				} else if v.saving {
					ui.Text(c, "正在应用设置，请完成系统显示的快捷键设置。").FontSize(12).TextColor(t.TextMuted)
				}
			})

			// Clean sticky footer bar.
			footer := ui.Row(c.Key("settings-footer")).FillWidth().Padding(10, 16).Gap(10).AlignItems(ui.Center)
			brand.ApplyGlassBar(c, footer, true, t.Background, t.Border)
			footer.Children(func() {
				if v.notice != "" {
					noticeColor := t.TextMuted
					switch {
					case strings.HasPrefix(v.notice, "设置已保存"), strings.HasPrefix(v.notice, "已修正"), strings.Contains(v.notice, "已配置"):
						noticeColor = brand.Success(t.Dark)
					case strings.Contains(v.notice, "失败"), strings.Contains(v.notice, "请修正"):
						noticeColor = t.Danger
					}
					ui.Text(c, v.notice).FontSize(12).TextColor(noticeColor).MaxLines(2).Grow(1).MinWidth(0).Tooltip(v.notice).Selectable()
				} else {
					ui.Spacer(c).Grow(1).MinWidth(0)
				}
				if ui.Button(c, "关闭").Shrink(0).Clicked() {
					v.win.Close()
				}
				label := "保存设置"
				if v.confirming {
					label = "等待确认…"
				} else if v.saving {
					label = "保存中…"
				}
				if ui.PrimaryButton(c.Key("save"), label).Shrink(0).Disabled(v.saving || s.shortcutPending || v.recording).Clicked() {
					v.save()
				}
			})
		})
	}

	if useSidebar {
		root := ui.Row(c).Fill()
		brand.ApplyPanelBackdrop(c, root)
		root.Children(func() {
			v.sidebar(c)
			contentPane()
		})
	} else {
		root := ui.Column(c).Fill()
		brand.ApplyPanelBackdrop(c, root)
		root.Children(contentPane)
	}
}

func (v *settingsWindow) generalTab(c *ui.Context, useSidebar bool) {
	s := v.app
	t := c.Theme()
	if useSidebar {
		sectionHeading(c, "常规与外观", "切换界面配色风格，控制启动与窗口关闭行为。")
	}
	settingCard(c, func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.Switch(c.Key("autostart"), &v.autostart).Label("开机自启").Changed() {
				s.setAutostart(v.autostart)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "开机自启").FontWeight(600)
				ui.Text(c, "登录后在托盘待命，改动立即生效。").FontSize(12).TextColor(t.TextMuted)
			})
		})
		ui.Box(c).FillWidth().Height(1).Background(brand.GlassDivider(c))
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Switch(c.Key("close-after-copy"), &v.draft.HideAfterCopy).Label("复制后关闭图片").Disabled(v.saving)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "复制后关闭图片").FontWeight(600)
				ui.Text(c, "置顶图片继续保留。关闭会清空该图片及其标注。").FontSize(12).TextColor(t.TextMuted)
			})
		})
	})
	settingCard(c, func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "外观模式").FontWeight(600)
			ui.Text(c, "点选即时预览").FontSize(12).TextColor(t.TextMuted)
		})
		appearanceModes := []string{config.AppearanceSystem, config.AppearanceLight, config.AppearanceDark}
		modeIdx := 0
		switch config.NormalizeAppearance(v.draft.Appearance) {
		case config.AppearanceLight:
			modeIdx = 1
		case config.AppearanceDark:
			modeIdx = 2
		}
		if ui.Segmented(c.Key("appearance-mode"), &modeIdx, "跟随系统", "浅色", "深色").
			FillEqually().Label("外观模式").Disabled(v.saving).Changed() {
			v.setAppearancePreview(appearanceModes[modeIdx])
		}
		ui.Box(c).FillWidth().Height(1).Background(brand.GlassDivider(c))
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "界面配色").FontWeight(600)
			ui.Text(c, "浅/深色自动适配").FontSize(12).TextColor(t.TextMuted)
		})
		blueSwatches := [3]ui.Color{ui.Hex("#FFFFFF"), ui.Hex("#F4F4F6"), ui.Hex("#2563EB")}
		graphiteSwatches := [3]ui.Color{ui.Hex("#FFFFFF"), ui.Hex("#F5F5F5"), ui.Hex("#18181B")}
		if t.Dark {
			blueSwatches = [3]ui.Color{ui.Hex("#16171A"), ui.Hex("#1F2025"), ui.Hex("#3B82F6")}
			graphiteSwatches = [3]ui.Color{ui.Hex("#141416"), ui.Hex("#1D1D20"), ui.Hex("#F4F4F5")}
		}
		ui.Row(c.Key("theme-picker")).FillWidth().Wrap().Gap(8).Children(func() {
			v.themeCard(c, "theme-blue", config.ThemeBlue, "原生系统蓝", "中性灰白底 + 克制系统蓝", blueSwatches)
			v.themeCard(c, "theme-graphite", config.ThemeGraphite, "极致石墨灰", "无彩色黑白高对比工具风", graphiteSwatches)
		})
		ui.Box(c).FillWidth().Height(1).Background(brand.GlassDivider(c))
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.Switch(c.Key("glass-ui"), &v.draft.GlassUI).Label("液态玻璃质感").Disabled(v.saving).Changed() {
				v.setGlassPreview(v.draft.GlassUI)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "液态玻璃质感（MyGo Glass）").FontWeight(600)
				ui.Text(c, "编辑器工具栏、样式弹窗、选区操作条、钉图胶囊与录屏控制条使用液态玻璃效果；macOS / Windows 11 同步启用原生窗口毛玻璃。").FontSize(12).TextColor(t.TextMuted).MaxLines(2)
			})
		})
	})
	settingCard(c, func() {
		ui.Text(c, "截图保存位置").FontWeight(600)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			dir := v.draft.SaveDir
			if dir == "" {
				dir = "每次保存时询问（默认）"
			}
			ui.Text(c, dir).FontSize(12).MaxLines(2).Grow(1).MinWidth(0).Tooltip(dir).Selectable()
			if ui.Button(c.Key("save-dir"), "更改…").Disabled(v.saving).Clicked() {
				v.chooseSaveDir()
			}
			if v.draft.SaveDir != "" && ui.Button(c.Key("save-dir-clear"), "恢复询问").Disabled(v.saving).Clicked() {
				v.draft.SaveDir = ""
			}
		})
		v.fieldError(c, "saveDir")
		ui.Text(c, "设置后，图片窗口按 Ctrl+S 可一键直存；仍可在保存菜单中选择「另存为…」。").FontSize(12).TextColor(t.TextMuted)
	})
	v.updateCard(c)
	ui.Text(c, brand.Name+" "+brand.ChineseName+" "+Version+" · MyGo").FontSize(12).TextColor(t.TextMuted)
}

func (v *settingsWindow) save() {
	if v.saving || v.app.shortcutPending || v.recording {
		return
	}
	if err := v.draft.Validate(); err != nil {
		v.showValidationErrors(err)
		return
	}
	if niribind.Current() && niribind.Installed() && (v.draft.CaptureShortcut != v.app.cfg.CaptureShortcut || v.draft.ScrollShortcut != v.app.cfg.ScrollShortcut || v.draft.RecordShortcut != v.app.cfg.RecordShortcut) {
		v.setupNiri()
		return
	}
	v.recording = false
	v.saving = true
	v.notice = ""
	provider, id, key := translate.Provider(v.draft.TranslateProvider), v.trID, v.trKey
	if provider != translate.None && (strings.TrimSpace(id) != "" || strings.TrimSpace(key) != "") {
		// Store the keys first, off the main thread: the credential store
		// may ask the user to unlock it.
		v.app.worker(func() {
			err := storeCredentials(provider, id, key)
			v.later(func() {
				if err != nil {
					v.saving = false
					v.notice = "保存翻译密钥失败：" + err.Error()
					return
				}
				v.trID, v.trKey = "", ""
				if v.trStored == nil {
					v.trStored = map[string]bool{}
				}
				v.trStored[string(provider)] = true
				v.saving = false
				v.save()
			})
		})
		return
	}
	v.app.saveSettings(v.ctx, v.draft, func(err error) {
		if v.ctx.Err() != nil {
			return
		}
		v.saving = false
		if err != nil {
			v.notice = "保存失败：" + err.Error()
		} else {
			v.notice = "设置已保存"
		}
		v.win.Invalidate()
	})
}

func (v *settingsWindow) updateFieldErrors() {
	if v.fieldErrors == nil {
		v.fieldErrors = map[string]string{}
	}
	for _, field := range []string{"recordDir", "saveDir", "translateBaseURL", "captureShortcut", "scrollShortcut", "recordShortcut"} {
		delete(v.fieldErrors, field)
	}
	for _, issue := range v.draft.ValidationErrors() {
		v.fieldErrors[issue.Field] = issue.Error()
	}
	if len(v.fieldErrors) == 0 && v.notice == "请修正标出的设置后再保存。" {
		v.notice = "已修正，可保存设置。"
	}
}

func (v *settingsWindow) showValidationErrors(err error) {
	v.validationAttempted = true
	v.updateFieldErrors()
	v.notice = "请修正标出的设置后再保存。"
	for _, issue := range v.draft.ValidationErrors() {
		switch issue.Field {
		case "recordDir":
			v.tab = 2
		case "saveDir":
			v.tab = 1
		case "translateBaseURL":
			v.tab = 4
		default:
			v.tab = 0
		}
		return
	}
	v.notice = err.Error()
}

func (v *settingsWindow) fieldError(c *ui.Context, field string) {
	if message := v.fieldErrors[field]; message != "" {
		label := map[string]string{"recordDir": "录屏保存位置错误", "saveDir": "截图保存位置错误", "translateBaseURL": "接口地址错误", "captureShortcut": "截图快捷键错误", "scrollShortcut": "长截图快捷键错误", "recordShortcut": "录屏快捷键错误", "translateModel": "模型名称错误", "translateID": "翻译服务 ID 错误", "translateKey": "翻译密钥错误", "offlineModel": "离线模型错误"}[field]
		ui.Text(c.Key("error-"+field), message).Label(label).FontSize(12).TextColor(c.Theme().Danger).FillWidth().Selectable()
	}
}
