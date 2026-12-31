// Package desktop keeps the tray, shortcuts and settings alive independently
// of ScreenPin's temporary image windows.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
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
	captureCountdownLeft      int
	captureCountdownWin       *mygo.Window
	captureCountdownCancel    context.CancelFunc
	pinsHidden                bool
	trayRecording             bool
	openingDialog             bool
	scroll                    *scrollWindow
	video                     *videoWindow
	recordingSetup            recordingSetup
	operations                int
	idleTrimTimer             *time.Timer
	idleTrimGen               uint64
	idleTrimDelay             time.Duration
	idleTrimDispatch          func(func())
	idleTrimFunc              func()
	update                    updateState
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
		s.cancelIdleTrim()
		s.cancelUpdateDownload()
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
	brand.SetAppearance(brand.NormalizeAppearance(cfg.Appearance))
	brand.SetGlass(cfg.GlassUI)
	mygo.Theme.SetSource(brand.ThemeSource())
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
	s.scheduleAutoUpdateCheck()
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
		s.cancelIdleTrim()
		mygo.App.Quit()
		return
	}
	s.scheduleIdleTrim()
}

func (s *application) showPicture(picture editor.Picture, target *mygo.Rectangle, token string) {
	defer picture.Close()
	s.cancelIdleTrim()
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
	startEditorOCR := func(tab int) func(context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error)) {
		return func(cancel context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error)) {
			var source editor.Picture
			if px, err := image.CloneFlattened(); err == nil && px != nil {
				if pic, perr := editor.PictureFromPixels(px, "图片"); perr == nil {
					source = pic
				}
			}
			return s.startOCRModeWithSource(cancel, tab, source)
		}
	}
	image.OnOCRResult = s.showOCR
	image.OnOCRStart = startEditorOCR(ocrTabWords)
	image.OnOCRTranslateStart = startEditorOCR(ocrTabTranslate)
	image.OnOCRTableStart = startEditorOCR(ocrTabTable)
	image.OnEditorPrefs = s.saveEditorPrefs
	image.OnPinState = s.refreshTray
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
	s.cancelIdleTrim()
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

// saveEditorPrefs persists the latest editor tool styles and export defaults
// off the UI thread so future screenshot windows remember the user's setup.
func (s *application) saveEditorPrefs(prefs config.EditorPrefs) {
	s.cfg.Editor = prefs
	if s.settings != nil {
		s.settings.draft.Editor = prefs
	}
	snapshot := s.cfg
	s.worker(func() {
		if err := snapshot.Save(); err != nil {
			log.Printf(brand.Name+": save editor prefs: %v", err)
		}
	})
}

// setConfig publishes a successful settings change to every open document.
// Configuration and window state are owned by the main thread.
func (s *application) setConfig(next config.Config) {
	s.cfg = next
	brand.SetScheme(brand.NormalizeScheme(next.Theme))
	brand.SetAppearance(brand.NormalizeAppearance(next.Appearance))
	brand.SetGlass(next.GlassUI)
	s.syncAppearanceWindows()
	for _, image := range s.images {
		image.SetConfig(next)
	}
	for _, window := range s.ocrWindows {
		window.setTranslationConfig(next)
	}
}

func (s *application) syncAppearanceWindows() {
	if s.readyDone {
		mygo.Theme.SetSource(brand.ThemeSource())
	}
	vib := brand.WindowVibrancy()
	for _, image := range s.images {
		image.SyncAppearance()
	}
	for _, window := range s.ocrWindows {
		if window.win != nil {
			window.win.SetVibrancy(vib)
			window.win.Invalidate()
		}
	}
	if s.video != nil {
		if s.video.win != nil {
			s.video.win.SetVibrancy(vib)
		}
		s.video.invalidate()
	}
	if s.scroll != nil {
		s.scroll.invalidateOverlays()
		if s.scroll.win != nil {
			s.scroll.win.SetVibrancy(vib)
			s.scroll.win.Invalidate()
		}
	}
	if s.settings != nil && s.settings.win != nil {
		s.settings.win.SetVibrancy(vib)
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
