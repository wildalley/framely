package desktop

import (
	"fmt"
	"log"
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"github.com/wildalley/framely/assets"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/editor"
)

func (s *application) shortcutsChanged() {
	if s.ctx.Err() != nil {
		return
	}
	s.shortcutDescription = s.shortcuts.Description()
	s.scrollShortcutDescription = s.shortcuts.ScrollDescription()
	s.recordShortcutDescription = s.shortcuts.RecordDescription()
	log.Printf(brand.Name+": actual shortcuts: capture=%q scroll=%q", s.shortcutDescription, s.scrollShortcutDescription)
	if s.shortcutDescription == "" {
		s.shortcutDescription = "未绑定"
	}
	s.refreshTray()
	if s.settings != nil {
		s.settings.win.Invalidate()
	}
}

// trayItems is shared by the native tray and its interaction regression tests.
func (s *application) trayItems() []*mygo.MenuItem {
	s.captureItem = &mygo.MenuItem{ID: "capture", Label: "截图", Click: func(*mygo.MenuItem, *mygo.Window) {
		if s.captureCountdownLeft > 0 {
			s.cancelCaptureCountdown()
			return
		}
		s.Capture()
	}}
	s.closeAllItem = &mygo.MenuItem{
		ID: "close-all-images", Label: "关闭所有贴图", Hidden: true,
		Click: func(*mygo.MenuItem, *mygo.Window) { s.closeAllImages() },
	}
	return []*mygo.MenuItem{
		{ID: "record-status", Label: "", Hidden: true, Disabled: true},
		// Start something.
		s.captureItem,
		{ID: "capture-delayed", Label: "延时截图", Submenu: []*mygo.MenuItem{
			{ID: "capture-delay-3", Label: "3 秒后截图", Click: func(*mygo.MenuItem, *mygo.Window) { s.CaptureDelayed(3) }},
			{ID: "capture-delay-5", Label: "5 秒后截图", Click: func(*mygo.MenuItem, *mygo.Window) { s.CaptureDelayed(5) }},
		}},
		{ID: "repeat-capture", Label: "重复上次区域", Disabled: true, Click: func(*mygo.MenuItem, *mygo.Window) { s.RepeatCapture() }},
		{ID: "scroll-capture", Label: "长截图…", Disabled: !capture.ScrollingSupported(), Click: func(*mygo.MenuItem, *mygo.Window) { s.showScroll() }},
		{ID: "record-start", Label: "开始录屏…", Click: func(*mygo.MenuItem, *mygo.Window) { s.RecordWithActivation("") }},
		{ID: "record-pause", Label: "暂停录屏", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
			if s.video != nil {
				if s.video.paused {
					s.video.command("resume")
				} else {
					s.video.command("pause")
				}
			}
		}},
		{ID: "record-finish", Label: "结束录屏", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
			if s.video != nil {
				s.video.command("finish")
			}
		}},
		{ID: "record-video", Label: "录屏设置…", Click: func(*mygo.MenuItem, *mygo.Window) { s.showVideo() }},
		mygo.Separator(),
		// Text and color.
		{ID: "ocr-capture", Label: "框选取字…", Click: func(*mygo.MenuItem, *mygo.Window) { s.CaptureText() }},
		{ID: "table-capture", Label: "框选提表格…", Click: func(*mygo.MenuItem, *mygo.Window) { s.CaptureTable() }},
		{ID: "translate-capture", Label: "框选翻译…", Click: func(*mygo.MenuItem, *mygo.Window) { s.CaptureTranslation() }},
		{ID: "color-picker", Label: "取色器…", Disabled: !ownPicker(), Click: func(*mygo.MenuItem, *mygo.Window) { s.PickColor() }},
		mygo.Separator(),
		// Images and videos.
		{ID: "paste", Label: "粘贴图片", Click: func(*mygo.MenuItem, *mygo.Window) { s.Paste() }},
		{ID: "open-image", Label: "打开图片…", Click: func(*mygo.MenuItem, *mygo.Window) { s.OpenImage() }},
		{ID: "video-gif", Label: "视频转 GIF…", Click: func(*mygo.MenuItem, *mygo.Window) { s.showGIF() }},
		{ID: "cancel-click-through", Label: "取消贴图鼠标穿透", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
			for _, img := range s.images {
				if img.ClickThrough() {
					img.SetClickThrough(false)
				}
			}
		}},
		{ID: "toggle-pins-visibility", Label: "隐藏所有钉图", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
			s.toggleAllPinsVisibility()
		}},
		s.closeAllItem,
		mygo.Separator(),
		{ID: "update-available", Label: "", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) { s.showSettingsTab(1, "") }},
		{ID: "settings", Label: "设置与快捷键…", Click: func(*mygo.MenuItem, *mygo.Window) { s.showSettings("") }},
		{ID: "quit", Label: "退出 " + brand.Name, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	}
}

func (s *application) closeAllImages() {
	s.pinsHidden = false
	list := slices.Clone(s.images)
	for _, img := range list {
		img.Close()
	}
}

func (s *application) toggleAllPinsVisibility() {
	pinCount := 0
	for _, img := range s.images {
		if img.Pinned() {
			pinCount++
		}
	}
	if pinCount == 0 {
		s.pinsHidden = false
		s.refreshTray()
		return
	}
	s.pinsHidden = !s.pinsHidden
	for _, img := range s.images {
		if !img.Pinned() {
			continue
		}
		if s.pinsHidden {
			img.HideWindow()
		} else {
			img.ShowWindow()
		}
	}
	s.refreshTray()
}

func (s *application) createTray() {
	s.menu = mygo.NewMenu(s.trayItems())
	icon, template := assets.IdleTrayIcon()
	tray, err := mygo.NewTray(mygo.TrayOptions{ID: capture.AppID, Icon: icon, IconIsTemplate: template, ToolTip: brand.Name, Menu: s.menu})
	if err != nil {
		log.Printf(brand.Name+": tray unavailable: %v", err)
		return
	}
	s.tray = tray
	s.refreshTray()
}

func (s *application) refreshTray() {
	if s.tray == nil {
		return
	}
	recording := s.video != nil && s.video.running
	videoStatus := s.video.trayStatus()
	status := s.menu.ItemByID("record-status")
	status.SetVisible(videoStatus != "")
	status.SetLabel(videoStatus)
	videoActive := s.video != nil && (s.video.running || s.video.busy)
	record := s.menu.ItemByID("record-video")
	record.SetLabel("录屏设置…")
	start := s.menu.ItemByID("record-start")
	startLabel := "开始录屏…"
	if s.recordingSetup.Selection != nil {
		startLabel = "录制上次区域"
	}
	if s.recordShortcutDescription != "" {
		startLabel += "（" + shortcutText(s.recordShortcutDescription, runtime.GOOS) + "）"
	}
	start.SetLabel(startLabel)
	start.SetVisible(!videoActive)
	start.SetEnabled(!s.captureBusy && (s.video == nil || !s.video.exporting))
	if videoActive {
		record.SetLabel("显示录屏窗口")
	}
	record.SetEnabled(videoActive || !s.captureBusy)
	for _, id := range []string{"record-pause", "record-finish"} {
		item := s.menu.ItemByID(id)
		item.SetVisible(recording)
		item.SetEnabled(recording && !s.video.busy && !s.video.ending)
	}
	if recording {
		label := "暂停录屏"
		if s.video.paused {
			label = "继续录屏"
		}
		s.menu.ItemByID("record-pause").SetLabel(label)
	}
	label := "截图"
	if !s.shortcutPending && s.shortcutError == "" {
		if key := shortcutText(s.shortcutDescription, runtime.GOOS); key != "" && key != "未绑定" {
			label += "（" + key + "）"
		}
	}
	if s.captureBusy {
		label = "正在截图…"
	}
	if s.captureCountdownLeft > 0 {
		label = fmt.Sprintf("取消截图倒计时（%d 秒）", s.captureCountdownLeft)
	}
	if videoActive {
		label = "截图（录屏中不可用）"
	}
	if s.scroll != nil && s.scroll.running {
		label = "完成长截图"
	}
	s.captureItem.SetLabel(label)
	s.captureItem.SetEnabled(!s.captureBusy || s.captureCountdownLeft > 0 || s.scroll != nil && s.scroll.running)
	idle := !s.captureBusy && !videoActive && (s.scroll == nil || !s.scroll.running)
	if item := s.menu.ItemByID("capture-delayed"); item != nil {
		item.SetEnabled(idle)
	}
	s.menu.ItemByID("repeat-capture").SetEnabled(idle && ownPicker() && editor.HasLastPick())
	s.menu.ItemByID("color-picker").SetEnabled(idle && ownPicker())
	longActive := s.scroll != nil && (s.scroll.loading || s.scroll.busy || s.scroll.running)
	for _, id := range []string{"paste", "open-image"} {
		s.menu.ItemByID(id).SetEnabled(!longActive)
	}
	if s.closeAllItem != nil {
		count := len(s.images)
		s.closeAllItem.SetVisible(count > 0 && !longActive)
		if count > 0 {
			s.closeAllItem.SetLabel(fmt.Sprintf("关闭所有贴图（%d）", count))
		}
	}
	if item := s.menu.ItemByID("toggle-pins-visibility"); item != nil {
		pinCount := 0
		for _, img := range s.images {
			if img.Pinned() {
				pinCount++
			}
		}
		if pinCount == 0 {
			s.pinsHidden = false
		}
		item.SetVisible(pinCount > 0 && !longActive)
		if pinCount > 0 {
			if s.pinsHidden {
				item.SetLabel(fmt.Sprintf("恢复所有钉图（%d）", pinCount))
			} else {
				item.SetLabel(fmt.Sprintf("隐藏所有钉图（%d）", pinCount))
			}
		}
	}
	if item := s.menu.ItemByID("cancel-click-through"); item != nil {
		anyPass := false
		for _, img := range s.images {
			if img.ClickThrough() {
				anyPass = true
				break
			}
		}
		item.SetVisible(anyPass)
	}
	scroll := s.menu.ItemByID("scroll-capture")
	scroll.SetEnabled(capture.ScrollingSupported() && (!s.captureBusy || s.scroll != nil))
	scroll.SetLabel("长截图…")
	if s.scrollShortcutDescription != "" {
		scroll.SetLabel("长截图（" + shortcutText(s.scrollShortcutDescription, runtime.GOOS) + "）")
	}
	if longActive {
		scroll.SetLabel("查看长截图…")
	}
	if item := s.menu.ItemByID("update-available"); item != nil {
		show := s.hasActiveUpdateNotice()
		item.SetVisible(show)
		if show {
			item.SetLabel("发现新版本 v" + s.update.release.Version + "…")
		}
	}
	tip := brand.Name
	if videoStatus != "" {
		tip = brand.Name + " — " + videoStatus
	} else if longActive {
		tip = brand.Name + " — 正在进行长截图"
	} else if s.captureBusy {
		tip = brand.Name + " — 正在截图…"
	}
	s.tray.SetToolTip(tip)
	s.setTrayRecording(videoActive && s.video.running)
	if runtime.GOOS == "darwin" {
		// The menu bar shows the elapsed time beside the icon, as QuickTime does.
		title := ""
		if s.video != nil && s.video.running {
			title = clock(s.video.status.ElapsedMS)
		}
		s.tray.SetTitle(title)
	}
	// NewTray installs the menu once. MenuItem setters update native items
	// in place; replacing the menu here interrupts clicks and allocates another
	// native menu every time a capture publishes progress.
}

// refreshTrayClock updates the recording status line, tooltip and macOS
// title in place. It runs every second while recording or exporting, so it
// must not call SetMenu: rebuilding the menu while it is open (dbusmenu on
// Linux panels) invalidates the items under the pointer and drops clicks,
// which made 结束录屏 unreachable.
func (s *application) refreshTrayClock() {
	if s.tray == nil {
		return
	}
	status := s.video.trayStatus()
	if item := s.menu.ItemByID("record-status"); item != nil && status != "" {
		item.SetLabel(status)
	}
	if status != "" {
		s.tray.SetToolTip(brand.Name + " — " + status)
	}
	if runtime.GOOS == "darwin" && s.video != nil && s.video.running {
		s.tray.SetTitle(clock(s.video.status.ElapsedMS))
	}
}

// setTrayRecording swaps the tray icon only when the state changes.
func (s *application) setTrayRecording(on bool) {
	if s.trayRecording == on {
		return
	}
	s.trayRecording = on
	icon, template := assets.IdleTrayIcon()
	if on {
		icon, template = assets.TrayRecording, false
	}
	if err := s.tray.SetIcon(icon, template); err != nil {
		log.Printf("%s: tray icon: %v", brand.Name, err)
	}
}

func (s *application) setAutostart(want bool) {
	if err := mygo.App.SetOpenAtLogin(want); err != nil {
		s.notify("设置开机自启失败: " + err.Error())
	}
	on := mygo.App.OpenAtLogin()
	if s.settings != nil {
		s.settings.autostart = on
		s.settings.win.Invalidate()
	}
}

func (s *application) bindingResult(description string, err error) {
	if s.shortcuts != nil {
		s.scrollShortcutDescription = s.shortcuts.ScrollDescription()
		s.recordShortcutDescription = s.shortcuts.RecordDescription()
		s.shortcutSystemManaged = s.shortcuts.SystemManaged()
	}
	log.Printf(brand.Name+": shortcut registration: capture=%q scroll=%q system-managed=%t", description, s.scrollShortcutDescription, s.shortcutSystemManaged)
	s.shortcutPending = false
	s.shortcutDescription = description
	if description == "" {
		s.shortcutDescription = "未绑定"
	}
	s.shortcutError = ""
	if err != nil {
		if description == "" {
			s.shortcutError = err.Error()
		}
		log.Printf(brand.Name+": shortcut: %v", err)
	}
	s.refreshTray()
}
