package desktop

import (
	"context"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/config"
)

func TestShortcutAuthorizationIsVisibleAndCannotBeSubmittedTwice(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux portal authorization entry")
	}
	t.Setenv("XDG_CURRENT_DESKTOP", "GNOME")
	s := &application{ctx: context.Background(), shortcutDescription: "未绑定", shortcutError: "当前桌面未能创建快捷键会话"}
	v := &settingsWindow{app: s, ctx: context.Background(), draft: config.Default()}
	tt := ui.NewTester(v.view, 520, 500)
	if _, ok := tt.Find("授权快捷键"); !ok {
		t.Fatal("a failed shortcut registration has no authorization action")
	}
	s.shortcutPending = true
	tt.Frame()
	for _, label := range []string{"授权快捷键", "保存设置", "录制快捷键", "恢复默认快捷键"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		if v.saving || v.recording {
			t.Fatalf("%s started another request during authorization", label)
		}
	}
	v.save()
	if v.saving {
		t.Fatal("save did not reject an authorization already in progress")
	}
}

func TestNiriUsesAConfigurationConfirmationInsteadOfUnsupportedPortalRetry(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("niri integration")
	}
	t.Setenv("XDG_CURRENT_DESKTOP", "niri")
	s := &application{ctx: context.Background(), shortcutDescription: "未绑定", shortcutError: "门户后端不可用", shortcutPending: true}
	v := &settingsWindow{app: s, ctx: context.Background(), draft: config.Default()}
	tt := ui.NewTester(v.view, 520, 600)
	if _, ok := tt.Find("配置 niri 快捷键"); !ok {
		t.Fatal("niri has no configuration action")
	}
	if _, ok := tt.Find("授权快捷键"); ok {
		t.Fatal("niri repeats a portal request instead of offering configuration")
	}
	if err := tt.Click("配置 niri 快捷键"); err != nil {
		t.Fatal(err)
	}
	if v.saving {
		t.Fatal("pending registration allowed another configuration request")
	}
}

func TestSettingsTabsShareDraftAndKeepSaveVisibleAtMinimumSize(t *testing.T) {
	v := &settingsWindow{app: &application{ctx: context.Background()}, ctx: context.Background(), draft: config.Default()}
	tt := ui.NewTester(v.view, 420, 380)
	if err := tt.Click("常规"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("复制后关闭图片"); err != nil {
		t.Fatal(err)
	}
	if !v.draft.HideAfterCopy {
		t.Fatal("general preference was not changed")
	}
	if err := tt.Click("权限与长截图"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("打开长截图"); !ok {
		t.Fatal("capture permissions are not reachable")
	}
	wantAutomatic := v.draft.AutomaticScroll
	if capture.ScrollingSupported() {
		wantAutomatic = !v.draft.AutomaticScroll
		if err := tt.Click("长截图自动向下滚动"); err != nil {
			t.Fatal(err)
		}
		if v.draft.AutomaticScroll != wantAutomatic {
			t.Fatal("automatic scroll preference was not changed")
		}
	}
	if err := tt.Click("快捷键"); err != nil {
		t.Fatal(err)
	}
	if !v.draft.HideAfterCopy {
		t.Fatal("tab navigation discarded pending settings")
	}
	if v.draft.AutomaticScroll != wantAutomatic {
		t.Fatal("tab navigation discarded automatic scroll preference")
	}
	for _, label := range []string{"保存设置", "关闭"} {
		r, ok := tt.Find(label)
		if !ok || r.Y < 0 || r.Y+r.H > 380.5 || r.X+r.W > 420.5 {
			t.Fatalf("%s is obscured: %+v", label, r)
		}
	}
}

func TestRecordingSettingsTabEditsSaveLocation(t *testing.T) {
	v := &settingsWindow{app: &application{ctx: context.Background()}, ctx: context.Background(), draft: config.Default()}
	v.draft.RecordDir = "/data/录屏"
	tt := ui.NewTester(v.view, 420, 380)
	if err := tt.Click("录屏"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tt.Find("/data/录屏"); !ok {
		t.Fatal("configured location hidden")
	}
	if err := tt.Click("每次录屏和导出 GIF 时询问保存位置"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatal(err)
	}
	if !v.draft.AskRecordPath || v.draft.RecordDir != "" {
		t.Fatalf("draft: %+v", v.draft)
	}
	saveShortcutPreview(t, tt, "settings-recording")
}

func TestSettingsSwitchesBetweenBlueAndGraphiteThemes(t *testing.T) {
	defer brand.SetScheme(brand.SchemeBlue)
	brand.SetScheme(brand.SchemeBlue)

	v := &settingsWindow{app: &application{ctx: context.Background()}, ctx: context.Background(), draft: config.Default()}
	tt := ui.NewTester(v.view, 740, 600)
	if err := tt.Click("常规"); err != nil {
		t.Fatal(err)
	}
	saveShortcutPreview(t, tt, "settings-general-blue-light")
	if err := tt.Click("极致石墨灰"); err != nil {
		t.Fatal(err)
	}
	if v.draft.Theme != config.ThemeGraphite || brand.CurrentScheme() != brand.SchemeGraphite {
		t.Fatalf("expected graphite theme, got draft=%q active=%q", v.draft.Theme, brand.CurrentScheme())
	}
	tt.SetDark(true)
	saveShortcutPreview(t, tt, "settings-general-graphite-dark")
	tt.SetDark(false)
	if err := tt.Click("原生系统蓝"); err != nil {
		t.Fatal(err)
	}
	if v.draft.Theme != config.ThemeBlue || brand.CurrentScheme() != brand.SchemeBlue {
		t.Fatalf("expected blue theme, got draft=%q active=%q", v.draft.Theme, brand.CurrentScheme())
	}

	defer brand.SetGlass(false)
	defer brand.SetAppearance(brand.AppearanceSystem)
	if err := tt.Click("深色"); err != nil {
		t.Fatal(err)
	}
	if v.draft.Appearance != config.AppearanceDark || brand.CurrentAppearance() != brand.AppearanceDark {
		t.Fatalf("expected dark appearance, got draft=%q active=%q", v.draft.Appearance, brand.CurrentAppearance())
	}
	if err := tt.Click("浅色"); err != nil {
		t.Fatal(err)
	}
	if v.draft.Appearance != config.AppearanceLight || brand.CurrentAppearance() != brand.AppearanceLight {
		t.Fatalf("expected light appearance, got draft=%q active=%q", v.draft.Appearance, brand.CurrentAppearance())
	}
	if err := tt.Click("跟随系统"); err != nil {
		t.Fatal(err)
	}
	if v.draft.Appearance != config.AppearanceSystem || brand.CurrentAppearance() != brand.AppearanceSystem {
		t.Fatalf("expected system appearance, got draft=%q active=%q", v.draft.Appearance, brand.CurrentAppearance())
	}
	if err := tt.Click("液态玻璃质感"); err != nil {
		t.Fatal(err)
	}
	if !v.draft.GlassUI || !brand.Glass() {
		t.Fatalf("expected glass toggle enabled: draft=%v active=%v", v.draft.GlassUI, brand.Glass())
	}
	if err := tt.Click("液态玻璃质感"); err != nil {
		t.Fatal(err)
	}
	if v.draft.GlassUI || brand.Glass() {
		t.Fatalf("expected glass toggle disabled: draft=%v active=%v", v.draft.GlassUI, brand.Glass())
	}
}

func TestGlassUnifiedConsoles(t *testing.T) {
	defer brand.SetGlass(false)
	brand.SetGlass(true)

	for _, dark := range []bool{false, true} {
		// Verify translucent hover / pressed colors in glass mode.
		checkHover := ui.NewTester(func(c *ui.Context) {
			panelTheme(c)
			th := c.Theme()
			if th.SurfaceHover.A == 255 || th.SurfaceHover.A == 0 {
				t.Fatalf("dark=%v: expected translucent SurfaceHover in glass mode, got alpha=%d", dark, th.SurfaceHover.A)
			}
			if th.SurfacePressed.A == 255 || th.SurfacePressed.A == 0 {
				t.Fatalf("dark=%v: expected translucent SurfacePressed in glass mode, got alpha=%d", dark, th.SurfacePressed.A)
			}
			ui.Box(c).Fill()
		}, 200, 80)
		checkHover.SetDark(dark)
		checkHover.Frame()

		// Settings (wide sidebar + narrow)
		sv := &settingsWindow{app: &application{ctx: context.Background()}, ctx: context.Background(), draft: config.Config{GlassUI: true}, tab: 1}
		st := ui.NewTester(sv.view, 740, 600)
		st.SetDark(dark)
		st.Frame()
		if dark {
			saveShortcutPreview(t, st, "settings-glass-dark")
		} else {
			saveShortcutPreview(t, st, "settings-glass-light")
		}

		// OCR words & table
		ov := newOCRWindow()
		ov.setText("品名\t数量\n苹果\t10", false)
		ov.tab = ocrTabWords
		ot := ui.NewTester(ov.view, 760, 620)
		ot.SetDark(dark)
		ot.Frame()
		ov.tab = ocrTabTable
		ot.Frame()

		// Video main, floating control bar, and countdown badge
		vv := newVideoWindow(&application{ctx: context.Background()}, context.Background(), func() {})
		vv.running = true
		vv.countdownLeft = 3
		vt := ui.NewTester(vv.view, 480, 500)
		vt.SetDark(dark)
		vt.Frame()
		bt := ui.NewTester(vv.barView, recordBarWidth(), recordBarH)
		bt.SetDark(dark)
		bt.Frame()
		ct := ui.NewTester(vv.countdownView, int(countdownBadgeSize), int(countdownBadgeSize))
		ct.SetDark(dark)
		ct.Frame()

		// Scroll setup, overlay bar, preview card, and Windows floating console
		sc := &scrollWindow{
			app:            &application{ctx: context.Background()},
			running:        true,
			canAuto:        true,
			autoGranted:    true,
			canUndo:        true,
			height:         2400,
			overlayToolbar: ui.Rect{W: 420, H: 52},
		}
		sct := ui.NewTester(sc.view, 420, 540)
		sct.SetDark(dark)
		sct.Frame()
		sot := ui.NewTester(sc.overlayView, 420, 52)
		sot.SetDark(dark)
		sot.Frame()
		spt := ui.NewTester(sc.previewOverlayView, 210, 300)
		spt.SetDark(dark)
		spt.Frame()
		sft := ui.NewTester(sc.floatingView, 360, 160)
		sft.SetDark(dark)
		sft.Frame()
	}
}
