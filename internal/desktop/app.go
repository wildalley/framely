// Package desktop keeps the tray, shortcuts and settings alive independently
// of ScreenPin's temporary image windows.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/wildalley/framely/assets"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/editor"
	"github.com/wildalley/framely/internal/niribind"
	"github.com/wildalley/framely/internal/ocr"
	"github.com/wildalley/framely/internal/portal"
	"github.com/wildalley/framely/internal/shortcuts"
)

type application struct {
	ctx                       context.Context
	cancel                    context.CancelFunc
	workers                   sync.WaitGroup
	cfg                       config.Config
	readyDone                 bool
	pendingFiles              []string
	images                    []*editor.App
	ocrWindows                []*ocrWindow
	settings                  *settingsWindow
	shortcuts                 *shortcuts.Manager
	shortcutDescription       string
	scrollShortcutDescription string
	recordShortcutDescription string
	shortcutSystemManaged     bool
	shortcutError             string
	shortcutPending           bool
	shortcutGeneration        int
	tray                      *mygo.Tray
	menu                      *mygo.Menu
	captureItem               *mygo.MenuItem
	closeAllItem              *mygo.MenuItem
	captureBusy               bool
	trayRecording             bool
	openingDialog             bool
	scroll                    *scrollWindow
	video                     *videoWindow
	recordingSetup            recordingSetup
	operations                int
}

func Run(launch Launch) error {
	mygo.App.SetName(brand.Name)
	mygo.App.SetVersion(Version)
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &application{ctx: ctx, cancel: cancel}
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{{Role: mygo.RoleAppMenu}, {Role: mygo.RoleEditMenu}}))
	} else {
		mygo.App.SetMenu(nil)
	}
	mygo.Theme.SetSource(mygo.ThemeSystem)
	mygo.App.WhenReady(func() { s.ready(launch) })
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		next, err := ParseArgs(args)
		if err != nil {
			return
		}
		if next.File != "" && !filepath.IsAbs(next.File) {
			next.File = filepath.Join(workingDir, next.File)
		}
		s.launch(next)
	})
	mygo.App.OnOpenFile(func(path string) {
		if !s.readyDone {
			s.pendingFiles = append(s.pendingFiles, path)
			return
		}
		s.OpenPath(path)
	})
	mygo.App.OnActivate(func(bool) {
		if len(s.images) > 0 {
			s.images[len(s.images)-1].Show()
		}
	})
	// MyGo normally quits on the last window. A tray utility instead keeps
	// running without any image or hidden home window.
	mygo.App.OnWindowAllClosed(s.maybeQuit)
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if v := s.video; v != nil && (v.running || v.busy || v.exporting) {
			e.PreventDefault()
			v.quitAfter = true
			if v.running {
				v.command("finish")
			} else {
				v.cancel()
				if v.exportCancel != nil {
					v.exportCancel()
				}
			}
		}
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		s.cancel()
		// Do not wait for a manager lock on the UI thread: its worker may be
		// registering a native shortcut by dispatching to this very thread.
		mygo.GlobalShortcut.UnregisterAll()
		if s.tray != nil {
			s.tray.Destroy()
			s.tray = nil
		}
	})
	err := mygo.App.Run()
	s.cancel()
	if s.shortcuts != nil {
		s.shortcuts.Close()
	}
	s.workers.Wait()
	ocr.Close()
	capture.Close()
	return err
}

func (s *application) worker(fn func()) {
	s.workers.Add(1)
	go func() { defer s.workers.Done(); fn() }()
}

func (s *application) dispatch(fn func()) {
	mygo.RunOnMain(func() {
		if s.ctx.Err() != nil {
			return
		}
		fn()
		if s.settings != nil {
			s.settings.win.Invalidate()
		}
	})
}

func (s *application) ready(launch Launch) {
	cfg, repaired := config.Load()
	brand.SetScheme(brand.NormalizeScheme(cfg.Theme))
	s.cfg, s.readyDone = cfg, true
	s.recordingSetup = loadRecordingSetup()
	s.shortcutDescription = "注册中…"
	s.shortcutPending = true
	s.shortcuts = shortcuts.New(s.CaptureWithActivation, s.ScrollWithActivation, s.RecordWithActivation, s.shortcutsChanged)
	s.createTray()
	mygo.App.OnDidBecomeActive(func() {
		if s.ctx.Err() != nil {
			return
		}
		on := mygo.App.OpenAtLogin()
		if s.settings != nil {
			s.settings.autostart = on
			s.settings.win.Invalidate()
		}
	})
	s.worker(func() {
		if repaired {
			if err := cfg.Save(); err != nil {
				log.Printf(brand.Name+": repaired configuration: %v", err)
			}
		}
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
		defer cancel()
		err := s.shortcuts.Start(ctx, cfg)
		description := s.shortcuts.Description()
		s.dispatch(func() {
			if s.shortcutGeneration != 0 {
				return
			}
			s.bindingResult(description, err)
			if err != nil && description == "" && !cancelled(err) && !launch.Hidden {
				s.showSettings("快捷键注册未完成，请在设置中重试。")
				if niribind.Current() {
					s.settings.setupNiri()
				}
			}
		})
	})
	s.launch(launch)
	for _, path := range s.pendingFiles {
		s.OpenPath(path)
	}
	s.pendingFiles = nil
	if s.tray == nil && s.operations == 0 {
		s.showSettings("系统托盘不可用，关闭最后一个窗口将退出 " + brand.Name + "。")
	}
}

func (s *application) launch(launch Launch) {
	if s.ctx.Err() != nil {
		return
	}
	switch {
	case launch.OCR:
		s.CaptureText()
	case launch.Translate:
		s.CaptureTranslation()
	case launch.Color:
		s.PickColor()
	case launch.Repeat:
		s.RepeatCapture()
	case launch.Scroll:
		s.ScrollWithActivation("")
	case launch.Record:
		s.RecordWithActivation("")
	case launch.Capture:
		s.Capture()
	case launch.File != "":
		s.OpenPath(launch.File)
		// Starting or re-launching without an image leaves the tray alone.
	}
}

func (s *application) maybeQuit() {
	if s.ctx.Err() != nil {
		return
	}
	if s.tray == nil && s.operations == 0 && len(s.images) == 0 && s.settings == nil {
		mygo.App.Quit()
	}
}

func (s *application) showPicture(picture editor.Picture, target *mygo.Rectangle, token string) {
	defer picture.Close()
	if s.scroll != nil && s.scroll.running {
		s.scroll.show()
	}
	image := editor.New(s.cfg)
	image.OnPaste = s.Paste
	image.OnCapture = s.Capture
	if capture.ScrollingSupported() {
		image.OnScroll = func() {
			selection := image.ScreenSelection()
			previous := s.scroll
			s.showScrollForSelection(selection)
			if previous == nil && selection != nil && s.scroll != nil && s.scroll.reuse != nil {
				// Converting a fresh screenshot replaces this draft. It must
				// not reappear beside the completed or cancelled long capture.
				image.Close()
			}
		}
	}
	image.OnSettings = func() { s.showSettings("") }
	image.OnRecord = func() {
		selection := image.ScreenSelection()
		if s.showVideoForSelection(selection) {
			image.Close()
		}
	}
	image.OnGIF = s.showGIF
	image.OnOCRResult = s.showOCR
	image.OnOCRStart = s.startOCR
	image.OnClosed = func() {
		if i := slices.Index(s.images, image); i >= 0 {
			s.images = slices.Delete(s.images, i, i+1)
		}
		s.refreshTray()
		s.maybeQuit()
	}
	choice := picture.Pick()
	if image.Open(s.ctx, picture, target, token) != nil {
		s.images = append(s.images, image)
		s.refreshTray()
		switch choice.Action {
		case editor.PickPin:
			image.PinInPlace()
		case editor.PickSave:
			image.Export()
		case editor.PickEdit:
			image.UseTool(choice.Tool)
		}
	}
}

// beginImage loads in the background and creates a new window only on success.
// All existing image windows keep their own pixels, annotations and history.
func (s *application) beginImage(load func(context.Context) (editor.Picture, *mygo.Rectangle, string, error), done func()) {
	s.beginPicture(load, done, s.showPicture)
}

func (s *application) beginPicture(load func(context.Context) (editor.Picture, *mygo.Rectangle, string, error), done func(), present func(editor.Picture, *mygo.Rectangle, string)) {
	if s.ctx.Err() != nil {
		return
	}
	s.operations++
	s.worker(func() {
		picture, target, token, err := load(s.ctx)
		defer picture.Close() // also releases an abandoned UI dispatch on shutdown
		s.dispatch(func() {
			s.operations--
			if done != nil {
				done()
			}
			if err == nil {
				present(picture, target, token)
			} else if !cancelled(err) {
				s.notify(err.Error())
			}
			s.maybeQuit()
		})
	})
}

func cancelled(err error) bool {
	return errors.Is(err, capture.ErrCancelled) || errors.Is(err, portal.ErrCancelled) || errors.Is(err, context.Canceled)
}

func (s *application) OpenPath(path string) {
	if s.blockPictureDuringScroll() {
		return
	}
	s.beginImage(func(ctx context.Context) (editor.Picture, *mygo.Rectangle, string, error) {
		if err := ctx.Err(); err != nil {
			return editor.Picture{}, nil, "", err
		}
		picture, err := editor.ReadPicture(path)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			picture.Close()
			return editor.Picture{}, nil, "", fmt.Errorf("打开图片失败: %w", err)
		}
		return picture, nil, "", nil
	}, nil)
}

func (s *application) OpenImage() {
	if s.blockPictureDuringScroll() {
		return
	}
	if s.ctx.Err() != nil || s.openingDialog {
		return
	}
	s.openingDialog = true
	s.operations++
	s.worker(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title: "打开图片", ButtonLabel: "打开",
			Filters: []mygo.FileFilter{{Name: "图片", Extensions: []string{"png", "jpg", "jpeg", "webp"}}},
		})
		s.dispatch(func() {
			s.openingDialog = false
			s.operations--
			if err != nil {
				s.notify("打开图片失败: " + err.Error())
			} else if len(paths) > 0 {
				s.OpenPath(paths[0])
			}
			s.maybeQuit()
		})
	})
}

func (s *application) Paste() {
	if s.blockPictureDuringScroll() {
		return
	}
	s.beginImage(func(ctx context.Context) (editor.Picture, *mygo.Rectangle, string, error) {
		if err := ctx.Err(); err != nil {
			return editor.Picture{}, nil, "", err
		}
		data := mygo.Clipboard.ReadImage()
		if len(data) == 0 {
			return editor.Picture{}, nil, "", errors.New("剪贴板中没有图片")
		}
		picture, err := editor.DecodePicture(data, "剪贴板图片")
		return picture, nil, "", err
	}, nil)
}

func (s *application) Capture() { s.CaptureWithActivation("") }

func (s *application) CaptureWithActivation(token string) {
	log.Print(brand.Name + ": capture action activated")
	s.captureWithActivation(token, captureRegion)
}

func (s *application) ScrollWithActivation(token string) {
	if s.ctx.Err() != nil || s.settings != nil && s.settings.recording {
		return
	}
	log.Print(brand.Name + ": scroll action activated")
	if s.scroll != nil && s.scroll.running {
		s.scroll.finish()
		return
	}
	s.showScroll()
}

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

func (s *application) CaptureText() { s.captureWithActivation("", captureText) }

// CaptureTranslation picks a region, recognizes its text and translates it.
func (s *application) CaptureTranslation() { s.captureWithActivation("", captureTranslate) }

// PickColor opens the picker as a color picker: a click copies #RRGGBB.
func (s *application) PickColor() { s.captureWithActivation("", captureColor) }

// RepeatCapture takes the region confirmed last again, without picking.
func (s *application) RepeatCapture() { s.captureWithActivation("", captureRepeat) }

// captureMode is what a capture is for.
type captureMode int

const (
	captureRegion    captureMode = iota // pick a region and what to do with it
	captureText                         // pick a region and recognize its text
	captureTranslate                    // pick a region, recognize and translate it
	captureColor                        // copy a color from the screen
	captureRepeat                       // take the last region again
)

// ownPicker reports whether this system shows Framely's own picker, which
// the color picker and repeating a region need.
func ownPicker() bool { return runtime.GOOS == "windows" || runtime.GOOS == "linux" }

// desktopImage is one image of the whole desktop for the picker.
func desktopImage(ctx context.Context) (*image.RGBA, []mygo.Display, error) {
	var displays []mygo.Display
	mygo.RunOnMain(func() { displays = mygo.Screen.Displays() })
	switch runtime.GOOS {
	case "windows":
		full, err := capture.DesktopPixels(ctx)
		return full, displays, err
	case "linux":
		if capture.ScreenshotAccessContext(ctx) != capture.AccessGranted {
			return nil, nil, errors.New("需要先在「设置与快捷键 › 权限与长截图」中允许直接截图")
		}
		data, err := capture.ScreenshotContext(ctx, false)
		if err != nil {
			return nil, nil, err
		}
		full, err := capture.Decode(data)
		return full, displays, err
	}
	return nil, nil, errors.New("当前系统暂不支持")
}

func (s *application) captureWithActivation(token string, mode captureMode) {
	textOnly := mode == captureText || mode == captureTranslate
	if s.ctx.Err() != nil {
		return
	}
	if s.settings != nil && s.settings.recording {
		return
	}
	if s.scroll != nil && s.scroll.running {
		if textOnly {
			s.scroll.show()
		} else {
			s.scroll.finish()
		}
		return
	}
	if s.captureBusy {
		return
	}
	if s.settings != nil && s.settings.asking {
		s.settings.notice = "正在等待截图授权，请先完成系统提示。"
		s.settings.win.Invalidate()
		return
	}
	s.captureBusy = true
	s.refreshTray()
	// Keep ScreenPin's own windows out of a fresh screenshot. These windows
	// are restored after selection; a user-closed image is never restored.
	focused := mygo.FocusedWindow()
	var hidden []*mygo.Window
	for _, win := range mygo.Windows() {
		if win.IsVisible() {
			hidden = append(hidden, win)
			win.Hide()
		}
	}
	present := s.presentPick
	if textOnly {
		present = func(p editor.Picture, _ *mygo.Rectangle, _ string) { s.recognize(p, mode == captureTranslate) }
	}
	// Text capture confirms on release; a screenshot keeps the region
	// adjustable and offers what to do with it.
	opts := editor.PickOptions{Minimum: image.Pt(4, 4)}
	if !textOnly {
		opts.Actions, opts.Scroll, opts.Record, opts.Text, opts.Translate = true, capture.ScrollingSupported(), true, true, true
	}
	s.beginPicture(func(ctx context.Context) (editor.Picture, *mygo.Rectangle, string, error) {
		if len(hidden) > 0 {
			timer := time.NewTimer(180 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return editor.Picture{}, nil, "", ctx.Err()
			case <-timer.C:
			}
		}
		switch mode {
		case captureColor:
			full, displays, err := desktopImage(ctx)
			if err != nil {
				return editor.Picture{}, nil, "", err
			}
			_, err = editor.PickScreen(ctx, full, displays, token, editor.PickOptions{Color: true, Hint: "移动鼠标取色 · 点击或 C 复制颜色值 · Esc 取消"})
			if err == nil {
				err = capture.ErrCancelled // The color is on the clipboard; nothing opens.
			}
			return editor.Picture{}, nil, "", err
		case captureRepeat:
			full, displays, err := desktopImage(ctx)
			if err != nil {
				return editor.Picture{}, nil, "", err
			}
			choice, err := editor.RepeatPick(full, displays)
			if err != nil {
				return editor.Picture{}, nil, "", err
			}
			pixels, err := capture.CropPixels(full, choice.Region)
			if err != nil {
				return editor.Picture{}, nil, "", err
			}
			picture, err := editor.PictureFromPixels(pixels, "截图 "+time.Now().Format("15-04-05"))
			selection, _ := editor.ScreenSelectionFromDesktop(choice.Region, choice.Target, displays, full.Bounds())
			return picture.WithScreenSelection(selection).WithPick(choice), choice.Target, "", err
		}
		if runtime.GOOS == "windows" {
			full, err := capture.DesktopPixels(ctx)
			if err != nil {
				return editor.Picture{}, nil, "", err
			}
			var displays []mygo.Display
			mygo.RunOnMain(func() { displays = mygo.Screen.Displays() })
			choice, err := editor.PickScreen(ctx, full, displays, token, opts)
			if err != nil {
				return editor.Picture{}, nil, "", err
			}
			if choice.Action == editor.PickCopy {
				return editor.Picture{}.WithPick(choice), choice.Target, "", nil
			}
			pixels, err := capture.CropPixels(full, choice.Region)
			if err != nil {
				return editor.Picture{}, nil, "", err
			}
			picture, err := editor.PictureFromPixels(pixels, "截图 "+time.Now().Format("15-04-05"))
			selection, _ := editor.ScreenSelectionFromDesktop(choice.Region, choice.Target, displays, full.Bounds())
			return picture.WithScreenSelection(selection).WithPick(choice), choice.Target, "", err
		}
		data, choice, selection, remaining, err := grab(ctx, token, opts)
		if err != nil {
			return editor.Picture{}, nil, "", err
		}
		if choice.Action == editor.PickCopy {
			return editor.Picture{}.WithPick(choice), choice.Target, remaining, nil
		}
		picture, err := editor.DecodePicture(data, "截图 "+time.Now().Format("15-04-05"))
		return picture.WithScreenSelection(selection).WithPick(choice), choice.Target, remaining, err
	}, func() {
		for _, win := range hidden {
			if !win.IsDestroyed() {
				win.ShowInactive()
			}
		}
		if focused != nil && !focused.IsDestroyed() {
			focused.Focus()
		}
		s.captureBusy = false
		s.refreshTray()
	}, present)
}

// First-use capture uses the system selector without opening a fake editor
// just to focus a permission prompt. Once granted, use Framely's own picker.
func grab(ctx context.Context, token string, opts editor.PickOptions) ([]byte, editor.Pick, *editor.ScreenSelection, string, error) {
	if runtime.GOOS != "linux" {
		data, err := capture.SystemContext(ctx, mygo.Clipboard.ReadImage)
		return data, editor.Pick{}, nil, token, err
	}
	if capture.ScreenshotAccessContext(ctx) == capture.AccessGranted {
		full, err := capture.ScreenshotContext(ctx, false)
		if err == nil {
			data, choice, selection, pickErr := editor.PickRegion(ctx, full, token, opts)
			// The token activated the picker; it must not be used a second time.
			token = ""
			if pickErr == nil || cancelled(pickErr) || ctx.Err() != nil {
				return data, choice, selection, token, pickErr
			}
			log.Printf(brand.Name+": region picker: %v; using system selector", pickErr)
		} else if cancelled(err) || ctx.Err() != nil {
			return nil, editor.Pick{}, nil, token, err
		}
	}
	data, err := capture.ScreenshotContext(ctx, true)
	return data, editor.Pick{}, nil, token, err
}

// presentPick does what the region picker chose with a fresh screenshot.
func (s *application) presentPick(picture editor.Picture, target *mygo.Rectangle, token string) {
	switch choice := picture.Pick(); choice.Action {
	case editor.PickCopy:
		picture.Close() // The focused picker wrote the clipboard before closing.
	case editor.PickText:
		s.recognizePicture(picture)
	case editor.PickTranslate:
		s.translatePicture(picture)
	case editor.PickScroll:
		selection := picture.Selection()
		picture.Close()
		s.showScrollForSelection(selection)
	case editor.PickRecord:
		selection := picture.Selection()
		picture.Close()
		s.showVideoForSelection(selection)
	default:
		s.showPicture(picture, target, token)
	}
}

// trayItems is shared by the native tray and its interaction regression tests.
func (s *application) trayItems() []*mygo.MenuItem {
	s.captureItem = &mygo.MenuItem{ID: "capture", Label: "截图", Click: func(*mygo.MenuItem, *mygo.Window) { s.Capture() }}
	s.closeAllItem = &mygo.MenuItem{
		ID: "close-all-images", Label: "关闭所有贴图", Hidden: true,
		Click: func(*mygo.MenuItem, *mygo.Window) { s.closeAllImages() },
	}
	return []*mygo.MenuItem{
		{ID: "record-status", Label: "", Hidden: true, Disabled: true},
		// Start something.
		s.captureItem,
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
		{ID: "translate-capture", Label: "框选翻译…", Click: func(*mygo.MenuItem, *mygo.Window) { s.CaptureTranslation() }},
		{ID: "color-picker", Label: "取色器…", Disabled: !ownPicker(), Click: func(*mygo.MenuItem, *mygo.Window) { s.PickColor() }},
		mygo.Separator(),
		// Images and videos.
		{ID: "paste", Label: "粘贴图片", Click: func(*mygo.MenuItem, *mygo.Window) { s.Paste() }},
		{ID: "open-image", Label: "打开图片…", Click: func(*mygo.MenuItem, *mygo.Window) { s.OpenImage() }},
		{ID: "video-gif", Label: "视频转 GIF…", Click: func(*mygo.MenuItem, *mygo.Window) { s.showGIF() }},
		s.closeAllItem,
		mygo.Separator(),
		{ID: "settings", Label: "设置与快捷键…", Click: func(*mygo.MenuItem, *mygo.Window) { s.showSettings("") }},
		{ID: "quit", Label: "退出 " + brand.Name, Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	}
}

func (s *application) closeAllImages() {
	list := slices.Clone(s.images)
	for _, img := range list {
		img.Close()
	}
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
	if videoActive {
		label = "截图（录屏中不可用）"
	}
	if s.scroll != nil && s.scroll.running {
		label = "完成长截图"
	}
	s.captureItem.SetLabel(label)
	s.captureItem.SetEnabled(!s.captureBusy || s.scroll != nil && s.scroll.running)
	idle := !s.captureBusy && !videoActive && (s.scroll == nil || !s.scroll.running)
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
	scroll := s.menu.ItemByID("scroll-capture")
	scroll.SetEnabled(capture.ScrollingSupported() && (!s.captureBusy || s.scroll != nil))
	scroll.SetLabel("长截图…")
	if s.scrollShortcutDescription != "" {
		scroll.SetLabel("长截图（" + shortcutText(s.scrollShortcutDescription, runtime.GOOS) + "）")
	}
	if longActive {
		scroll.SetLabel("查看长截图…")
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

func (s *application) saveSettings(ctx context.Context, next config.Config, done func(error)) {
	s.applySettings(ctx, next, s.shortcuts.Apply, done)
}

func (s *application) applySettings(ctx context.Context, next config.Config, apply func(context.Context, config.Config) error, done func(error)) {
	if s.shortcutPending {
		done(errors.New("系统正在处理快捷键授权，请等待当前请求完成"))
		return
	}
	s.shortcutPending = true
	s.shortcutGeneration++
	s.worker(func() {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		err := apply(ctx, next)
		description := s.shortcuts.Description()
		s.dispatch(func() {
			if err == nil {
				s.setConfig(next)
			}
			s.bindingResult(description, err)
			done(err)
		})
	})
}

// setConfig publishes a successful settings change to every open document.
// Configuration and window state are owned by the main thread.
func (s *application) setConfig(next config.Config) {
	s.cfg = next
	brand.SetScheme(brand.NormalizeScheme(next.Theme))
	for _, image := range s.images {
		image.SetConfig(next)
	}
	for _, window := range s.ocrWindows {
		window.setTranslationConfig(next)
		if window.win != nil {
			window.win.Invalidate()
		}
	}
	if s.video != nil {
		s.video.invalidate()
	}
	if s.scroll != nil {
		s.scroll.invalidateOverlays()
		if s.scroll.win != nil {
			s.scroll.win.Invalidate()
		}
	}
	if s.settings != nil && s.settings.win != nil {
		s.settings.win.Invalidate()
	}
}

// Errors from tray actions use a native dialog; they never manufacture an
// empty image window. Settings errors stay next to their controls.
func (s *application) notify(message string) {
	log.Printf(brand.Name+": %s", message)
	if s.settings != nil {
		s.settings.notice = message
		s.settings.win.Invalidate()
		return
	}
	s.operations++
	s.worker(func() {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{Type: mygo.MessageError, Title: brand.Name, Message: message, Buttons: []string{"关闭"}})
		s.dispatch(func() { s.operations--; s.maybeQuit() })
	})
}
