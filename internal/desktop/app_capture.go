package desktop

import (
	"context"
	"errors"
	"image"
	"log"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/editor"
)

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

func (s *application) CaptureText() { s.captureWithActivation("", captureText) }

// CaptureTable picks a region, recognizes its table structure, and opens the table view.
func (s *application) CaptureTable() { s.captureWithActivation("", captureTable) }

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
	captureTable                        // pick a region and extract an Excel/CSV table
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
	textOnly := mode == captureText || mode == captureTable || mode == captureTranslate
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
	// Keep ScreenPin's own windows out of a fresh screenshot. Hide in reverse
	// creation order so child flyouts unmap before their parent windows, then
	// restore parents first so attached glass docks anchor cleanly.
	focused := mygo.FocusedWindow()
	wins := mygo.Windows()
	var hidden []*mygo.Window
	for i := len(wins) - 1; i >= 0; i-- {
		win := wins[i]
		if win.IsVisible() {
			hidden = append(hidden, win)
			win.Hide()
		}
	}
	present := s.presentPick
	if textOnly {
		startTab := ocrTabWords
		switch mode {
		case captureTable:
			startTab = ocrTabTable
		case captureTranslate:
			startTab = ocrTabTranslate
		}
		present = func(p editor.Picture, _ *mygo.Rectangle, _ string) { s.recognize(p, startTab) }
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
			_, err = editor.PickScreen(ctx, full, displays, token, editor.PickOptions{Color: true, Hint: "移动鼠标取色 · 点击或 C 复制 · Tab 切换 HEX/RGB/HSL · Esc 取消"})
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
		pixels, data, choice, selection, remaining, err := grab(ctx, token, opts)
		if err != nil {
			return editor.Picture{}, nil, "", err
		}
		if choice.Action == editor.PickCopy {
			return editor.Picture{}.WithPick(choice), choice.Target, remaining, nil
		}
		title := "截图 " + time.Now().Format("15-04-05")
		var picture editor.Picture
		if pixels != nil {
			picture, err = editor.PictureFromPixels(pixels, title)
		} else {
			picture, err = editor.DecodePicture(data, title)
		}
		return picture.WithScreenSelection(selection).WithPick(choice), choice.Target, remaining, err
	}, func() {
		for i := len(hidden) - 1; i >= 0; i-- {
			win := hidden[i]
			if !win.IsDestroyed() {
				win.ShowInactive()
			}
		}
		for _, img := range s.images {
			img.SyncAppearance()
		}
		if focused != nil && !focused.IsDestroyed() {
			focused.Focus()
		}
		s.captureBusy = false
		s.refreshTray()
	}, present)
}

func captureLinuxDesktop(ctx context.Context) (*image.RGBA, error) {
	raw, err := capture.ScreenshotContext(ctx, false)
	if err != nil {
		return nil, err
	}
	return capture.Decode(raw)
}

// First-use capture uses the system selector without opening a fake editor
// just to focus a permission prompt. Once granted, use Framely's own picker.
func grab(ctx context.Context, token string, opts editor.PickOptions) (*image.RGBA, []byte, editor.Pick, *editor.ScreenSelection, string, error) {
	if runtime.GOOS != "linux" {
		data, err := capture.SystemContext(ctx, mygo.Clipboard.ReadImage)
		return nil, data, editor.Pick{}, nil, token, err
	}
	if capture.ScreenshotAccessContext(ctx) == capture.AccessGranted {
		full, err := captureLinuxDesktop(ctx)
		if err == nil {
			var displays []mygo.Display
			mygo.RunOnMain(func() { displays = mygo.Screen.Displays() })
			choice, pickErr := editor.PickScreen(ctx, full, displays, token, opts)
			// The token activated the picker; it must not be used a second time.
			token = ""
			if pickErr == nil {
				selection, _ := editor.ScreenSelectionFromDesktop(choice.Region, choice.Target, displays, full.Bounds())
				if choice.Action == editor.PickCopy {
					return nil, nil, choice, selection, token, nil
				}
				pixels, cropErr := capture.CropPixels(full, choice.Region)
				if cropErr == nil {
					return pixels, nil, choice, selection, token, nil
				}
				pickErr = cropErr
			}
			if cancelled(pickErr) || ctx.Err() != nil {
				return nil, nil, choice, nil, token, pickErr
			}
			log.Printf(brand.Name+": region picker: %v; using system selector", pickErr)
		} else if cancelled(err) || ctx.Err() != nil {
			return nil, nil, editor.Pick{}, nil, token, err
		}
	}
	data, err := capture.ScreenshotContext(ctx, true)
	return nil, data, editor.Pick{}, nil, token, err
}

// presentPick does what the region picker chose with a fresh screenshot.
func (s *application) presentPick(picture editor.Picture, target *mygo.Rectangle, token string) {
	switch choice := picture.Pick(); choice.Action {
	case editor.PickCopy:
		picture.Close() // The focused picker wrote the clipboard before closing.
	case editor.PickText:
		s.recognizePicture(picture)
	case editor.PickTable:
		s.recognizeTablePicture(picture)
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
