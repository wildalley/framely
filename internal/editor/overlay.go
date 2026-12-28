package editor

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

// minRegion is the smallest drag, in DIPs, taken as a region rather than a
// stray click.
const minRegion = 4

// PickAction is what the user chose to do with a picked region.
type PickAction int

const (
	PickEdit      PickAction = iota // open the image window
	PickCopy                        // region already copied, no window
	PickPin                         // open it pinned
	PickSave                        // open it and ask where to save
	PickScroll                      // start a long capture of the region
	PickRecord                      // record the region
	PickText                        // recognize the region's text
	PickTable                       // recognize the region as a table for Excel/CSV export
	PickTranslate                   // recognize and translate the region's text
)

// PickOptions sets what the picker offers. With Actions, a released region
// stays adjustable and a bar beside it chooses what to do; without, the
// release confirms at once, as long capture and recording want. Scroll,
// Record and Text add those actions to the bar.
type PickOptions struct {
	Minimum              image.Point
	Hint                 string
	Actions              bool
	Scroll, Record, Text bool
	Translate            bool
	// Color picks no region: a click or C copies the color under the
	// pointer and closes, as a color picker.
	Color bool
}

// Pick is a confirmed region: source pixels, the display it was on, the
// chosen action and, for PickEdit, the annotation tool to start with.
type Pick struct {
	Region image.Rectangle
	Target *mygo.Rectangle
	Action PickAction
	Tool   doc.Tool
}

// pick is Framely's own region picker: each display gets a borderless
// overlay showing its part of one image of the whole desktop, and the user
// drags a region there. Esc cancels; a right click clears the region, or
// cancels when there is none; Enter takes the whole display; Space held
// while dragging moves the region. A magnifier follows the pointer and C
// copies the color under it.
type pick struct {
	full     *image.RGBA
	bitmap   *ui.Bitmap
	views    []*pickView
	done     bool
	result   chan pickResult
	displays []mygo.Display
	opts     PickOptions
	// Copy while the picker still owns keyboard focus. On Wayland, writing
	// after destroying its windows can silently leave the old selection.
	copyRegion func(image.Rectangle, func(error))
	copying    bool

	active         *pickView
	origin, corner doc.Point
	last           doc.Point
	dragging       bool
	space          bool // Space held: the drag moves the region
	// adjusting: a released region on active that can still move and
	// resize, held in sel, until an action confirms it.
	adjusting   bool
	sel         doc.Rect
	drag        pickDrag
	handle      int
	pointer     doc.Point
	hover       *pickView
	colorFormat colorFormat

	// Auto-detected window / UI element snapping while hovering before drag.
	nativeWindows []image.Rectangle
	snapReady     bool
	snapCands     []doc.Rect
	snapIndexPos  int
	snap          doc.Rect
	snapShown     bool
	snapPointer   doc.Point
	snapLastQuery time.Time
}

type pickDrag int

const (
	dragCreate pickDrag = iota
	dragMoveRegion
	dragResizeRegion
)

type pickView struct {
	display mygo.Display
	crop    image.Rectangle // the display's part of the image, in pixels
	win     *mygo.Window
	snapIdx atomic.Pointer[snapIndex]
}

type pickResult struct {
	Pick
	err error
}

// lastPick is the region confirmed last, which R brings back on the same
// display. Pickers write it on the main thread; repeating reads it from a
// capture's goroutine.
var lastPick struct {
	sync.Mutex
	display mygo.Rectangle
	rect    doc.Rect
	ok      bool
}

func rememberPick(display mygo.Rectangle, r doc.Rect) {
	lastPick.Lock()
	defer lastPick.Unlock()
	lastPick.display, lastPick.rect, lastPick.ok = display, r, true
}

func recallPick() (mygo.Rectangle, doc.Rect, bool) {
	lastPick.Lock()
	defer lastPick.Unlock()
	return lastPick.display, lastPick.rect, lastPick.ok
}

// PickRegionPixels shows the overlays for the PNG of the whole desktop and
// returns the cropped RGBA pixels directly without re-encoding to PNG.
// PickCopy writes the clipboard before returning and needs no returned pixels.
// Call it off the main thread.
func PickRegionPixels(ctx context.Context, png []byte, token string, opts PickOptions) (*image.RGBA, Pick, *ScreenSelection, error) {
	if err := ctx.Err(); err != nil {
		return nil, Pick{}, nil, err
	}
	full, err := capture.Decode(png)
	png = nil // Release the full-desktop PNG buffer before opening picker windows.
	if err != nil {
		return nil, Pick{}, nil, err
	}
	var displays []mygo.Display
	mygo.RunOnMain(func() { displays = mygo.Screen.Displays() })
	if opts.Minimum == (image.Point{}) {
		opts.Minimum = image.Pt(minRegion, minRegion)
	}
	choice, err := PickScreen(ctx, full, displays, token, opts)
	if err != nil {
		return nil, Pick{}, nil, err
	}
	selection, _ := ScreenSelectionFromDesktop(choice.Region, choice.Target, displays, full.Bounds())
	if choice.Action == PickCopy {
		return nil, choice, selection, nil
	}
	pixels, err := capture.CropPixels(full, choice.Region)
	return pixels, choice, selection, err
}

// PickRegion shows the overlays for the PNG of the whole desktop and waits
// for the region and what to do with it. PickCopy writes the clipboard before
// returning and needs no returned PNG. Call it off the main thread.
func PickRegion(ctx context.Context, png []byte, token string, opts PickOptions) ([]byte, Pick, *ScreenSelection, error) {
	pixels, choice, selection, err := PickRegionPixels(ctx, png, token, opts)
	if err != nil || choice.Action == PickCopy {
		return nil, choice, selection, err
	}
	data, err := render.EncodeFastPNGContext(ctx, pixels)
	return data, choice, selection, err
}

// PickScreenRegion selects on a display and returns source pixel
// coordinates as soon as the pointer is released. A single supplied
// display maps the stream frame onto that display.
func PickScreenRegion(ctx context.Context, full *image.RGBA, displays []mygo.Display, token string, minimum image.Point, hint string) (image.Rectangle, *mygo.Rectangle, error) {
	choice, err := PickScreen(ctx, full, displays, token, PickOptions{Minimum: minimum, Hint: hint})
	return choice.Region, choice.Target, err
}

// PickScreen selects on a display with opts and returns the choice. PickCopy
// completes its clipboard write while the picker still has focus.
func PickScreen(ctx context.Context, full *image.RGBA, displays []mygo.Display, token string, opts PickOptions) (Pick, error) {
	if err := ctx.Err(); err != nil {
		return Pick{}, err
	}
	if full == nil || full.Bounds().Empty() {
		return Pick{}, errors.New("无法选择空截图")
	}
	var err error
	s := &pick{full: full, displays: displays, opts: opts, result: make(chan pickResult, 1)}
	if !opts.Color {
		s.nativeWindows = detectNativeWindows(ctx, displays)
	}
	s.copyRegion = func(region image.Rectangle, complete func(error)) {
		go func() {
			pixels, err := capture.CropPixels(full, region)
			var data []byte
			if err == nil {
				data, err = render.EncodeFastPNGContext(ctx, pixels)
			}
			mygo.RunOnMain(func() {
				if s.done {
					return // Cancelled while encoding: never replace the clipboard.
				}
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				if err == nil {
					err = mygo.Clipboard.WriteImage(data)
				}
				complete(err)
			})
		}()
	}
	opened := false
	mygo.RunOnMain(func() {
		if ctx.Err() != nil {
			return
		}
		opened = true
		withActivationToken(token, func() { err = s.open() })
	})
	if !opened || err != nil {
		if ctx.Err() != nil {
			return Pick{}, ctx.Err()
		}
		if err != nil {
			return Pick{}, err
		}
		return Pick{}, capture.ErrCancelled
	}
	select {
	case r := <-s.result:
		return r.Pick, r.err
	case <-ctx.Done():
		mygo.RunOnMain(func() { s.cancel() })
		return Pick{}, ctx.Err()
	}
}

func (s *pick) open() error {
	displays := s.displays
	if displays == nil {
		displays = mygo.Screen.Displays()
	}
	if len(displays) == 0 {
		return errors.New("没有可用的显示器")
	}
	crops := displayCrops(s.full.Bounds(), displays, s.displays != nil)
	s.bitmap = ui.NewBitmap(s.full).Pixelated()
	if !s.opts.Color {
		s.snapReady = true
	}
	cursor := mygo.Screen.CursorScreenPoint()
	for i, d := range displays {
		v := &pickView{display: d, crop: crops[i]}
		s.views = append(s.views, v)
		if s.hover == nil && cursor.X >= d.Bounds.X && cursor.X < d.Bounds.X+d.Bounds.Width &&
			cursor.Y >= d.Bounds.Y && cursor.Y < d.Bounds.Y+d.Bounds.Height {
			s.hover = v
			s.pointer = doc.Point{
				X: clamp(float64(cursor.X-d.Bounds.X), 0, float64(d.Bounds.Width)),
				Y: clamp(float64(cursor.Y-d.Bounds.Y), 0, float64(d.Bounds.Height)),
			}
		}
		v.win = mygo.NewWindow(mygo.WindowOptions{
			Title:           brand.Title("选区"),
			X:               d.Bounds.X,
			Y:               d.Bounds.Y,
			Width:           d.Bounds.Width,
			Height:          d.Bounds.Height,
			UseContentSize:  true,
			Frameless:       true,
			AlwaysOnTop:     true,
			SkipTaskbar:     true,
			DisableResize:   true,
			DisableShadow:   true,
			DisableMinimize: true,
			DisableMaximize: true,
			BackgroundColor: "#000000",
			Content:         ui.View(func(c *ui.Context) { s.view(c, v) }),
		})
		if runtime.GOOS == "windows" {
			capture.ExcludeWindow(v.win.NativeHandle())
		}
		// Window managers place a new window on the display with the
		// pointer, whatever position it asks for, and Wayland gives apps
		// no say at all: full screen on a given display is what both
		// honor.
		if !fullscreenOnDisplay(v.win.NativeHandle(), d.Bounds) {
			v.win.SetBounds(d.Bounds)
			v.win.SetFullScreen(true)
		}
		v.win.OnClose(func(*mygo.CloseEvent) { s.cancel() })
		v.win.OnClosed(func() { s.cancel() })
	}
	if s.snapReady {
		full := s.full
		native := s.nativeWindows
		// Prioritize the display under the cursor so the first snap frame
		// appears as quickly as possible on multi-monitor setups, while
		// building other displays concurrently.
		views := make([]*pickView, 0, len(s.views))
		if s.hover != nil {
			views = append(views, s.hover)
		}
		for _, v := range s.views {
			if v != s.hover {
				views = append(views, v)
			}
		}
		for _, v := range views {
			v := v
			go func() {
				idx := newSnapIndex(full, v.crop, v.display, native)
				v.snapIdx.Store(idx)
				mygo.RunOnMain(func() {
					if s.done {
						v.snapIdx.Store(nil)
						return
					}
					if s.hover == v && !s.dragging && !s.adjusting {
						s.updateSnap(v, s.pointer, true)
						if v.win != nil {
							v.win.Invalidate()
						}
					}
				})
			}()
		}
	}
	return nil
}

// displayCrops is each display's part of an image of the whole desktop. A
// single display that was given maps the whole image, as a stream frame.
func displayCrops(b image.Rectangle, displays []mygo.Display, given bool) []image.Rectangle {
	crops := layoutScreens(displays, b.Dx(), b.Dy())
	if given && len(displays) == 1 {
		crops[0] = b
	} else if runtime.GOOS == "windows" {
		for i, d := range displays {
			crops[i] = physicalDisplay(d).Intersect(b)
		}
	}
	return crops
}

// HasLastPick reports whether a region was confirmed in this session.
func HasLastPick() bool { _, _, ok := recallPick(); return ok }

// RepeatPick is the region confirmed last, on a new image of the whole
// desktop, ready to open without picking again. It fails when that
// display is gone.
func RepeatPick(full *image.RGBA, displays []mygo.Display) (Pick, error) {
	display, rect, ok := recallPick()
	if !ok {
		return Pick{}, errors.New("还没有可重复的截图区域，请先截一次图")
	}
	crops := displayCrops(full.Bounds(), displays, true)
	for i, d := range displays {
		if d.Bounds != display {
			continue
		}
		r, err := regionToCrop(rect, float64(d.Bounds.Width), float64(d.Bounds.Height), crops[i])
		if err != nil {
			return Pick{}, err
		}
		target := d.Bounds
		return Pick{Region: r, Target: &target}, nil
	}
	return Pick{}, errors.New("上次截图所在的显示器已断开")
}

func physicalDisplay(d mygo.Display) image.Rectangle {
	scale := d.ScaleFactor
	if scale <= 0 {
		scale = 1
	}
	b := d.Bounds
	x, y := int(math.Round(float64(b.X)*scale)), int(math.Round(float64(b.Y)*scale))
	return image.Rect(x, y, x+int(math.Round(float64(b.Width)*scale)), y+int(math.Round(float64(b.Height)*scale)))
}

// layoutScreens maps each display onto the image of the whole desktop. The
// portal returns the bounding box of the displays, in pixels; scale it
// uniformly onto their DIPs.
func layoutScreens(displays []mygo.Display, width, height int) []image.Rectangle {
	left, top := math.MaxInt, math.MaxInt
	right, bottom := math.MinInt, math.MinInt
	for _, d := range displays {
		left, top = min(left, d.Bounds.X), min(top, d.Bounds.Y)
		right, bottom = max(right, d.Bounds.X+d.Bounds.Width), max(bottom, d.Bounds.Y+d.Bounds.Height)
	}
	sx := float64(width) / float64(max(1, right-left))
	sy := float64(height) / float64(max(1, bottom-top))
	crops := make([]image.Rectangle, len(displays))
	for i, d := range displays {
		x := int(math.Round(float64(d.Bounds.X-left) * sx))
		y := int(math.Round(float64(d.Bounds.Y-top) * sy))
		w := max(1, min(int(math.Round(float64(d.Bounds.Width)*sx)), width-x))
		h := max(1, min(int(math.Round(float64(d.Bounds.Height)*sy)), height-y))
		crops[i] = image.Rect(x, y, x+w, y+h)
	}
	return crops
}

// DesktopRegionToStream converts a whole-desktop selection into coordinates
// of the selected display's stream. Display geometry, rather than enumeration
// order or monitor name, identifies the selected screen.
func DesktopRegionToStream(region image.Rectangle, target mygo.Rectangle, displays []mygo.Display, desktopSize, sourceSize image.Point) (image.Rectangle, error) {
	if desktopSize.X <= 0 || desktopSize.Y <= 0 || sourceSize.X <= 0 || sourceSize.Y <= 0 || region.Empty() {
		return image.Rectangle{}, errors.New("无效的桌面选区或采集尺寸")
	}
	crops := layoutScreens(displays, desktopSize.X, desktopSize.Y)
	for i, display := range displays {
		if display.Bounds != target {
			continue
		}
		crop := crops[i]
		if !region.In(crop) {
			return image.Rectangle{}, errors.New("长截图选区超出了所选显示器")
		}
		sx, sy := float64(sourceSize.X)/float64(crop.Dx()), float64(sourceSize.Y)/float64(crop.Dy())
		return image.Rect(
			int(math.Floor(float64(region.Min.X-crop.Min.X)*sx)),
			int(math.Floor(float64(region.Min.Y-crop.Min.Y)*sy)),
			int(math.Ceil(float64(region.Max.X-crop.Min.X)*sx)),
			int(math.Ceil(float64(region.Max.Y-crop.Min.Y)*sy)),
		).Intersect(image.Rectangle{Max: sourceSize}), nil
	}
	return image.Rectangle{}, errors.New("框选的显示器已断开，请重新截图")
}

// regionToCrop maps a region of an overlay, in its DIPs, onto the image,
// inside the overlay's display.
func regionToCrop(r doc.Rect, viewW, viewH float64, crop image.Rectangle) (image.Rectangle, error) {
	if viewW <= 0 || viewH <= 0 {
		return image.Rectangle{}, errors.New("选区窗口尺寸无效")
	}
	cw, ch := float64(crop.Dx()), float64(crop.Dy())
	sx, sy := cw/viewW, ch/viewH
	left := clamp(math.Floor(r.X*sx), 0, cw-1)
	top := clamp(math.Floor(r.Y*sy), 0, ch-1)
	right := clamp(math.Ceil((r.X+r.W)*sx), left+1, cw)
	bottom := clamp(math.Ceil((r.Y+r.H)*sy), top+1, ch)
	return image.Rect(crop.Min.X+int(left), crop.Min.Y+int(top), crop.Min.X+int(right), crop.Min.Y+int(bottom)), nil
}

// cancel ends the picking without a region.
func (s *pick) cancel() { s.finish(nil, nil, Pick{}) }

// finish ends the picking once: region nil cancels. A region under the
// minimum leaves the picker open.
func (s *pick) finish(v *pickView, region *doc.Rect, choice Pick) {
	if s.done || s.copying && region != nil {
		return
	}
	var r image.Rectangle
	if region != nil {
		var err error
		r, err = regionToCrop(*region, float64(v.display.Bounds.Width), float64(v.display.Bounds.Height), v.crop)
		if err != nil || r.Dx() < s.opts.Minimum.X || r.Dy() < s.opts.Minimum.Y {
			return
		}
	}
	if region != nil && choice.Action == PickCopy && s.copyRegion != nil {
		s.copying = true
		selected := *region
		s.copyRegion(r, func(err error) {
			if !s.done {
				s.complete(v, &selected, choice, r, err)
			}
		})
		return
	}
	s.complete(v, region, choice, r, nil)
}

func (s *pick) complete(v *pickView, region *doc.Rect, choice Pick, r image.Rectangle, err error) {
	s.done = true
	for _, o := range s.views {
		o.snapIdx.Store(nil)
		o.win.Destroy()
	}
	s.full, s.bitmap, s.views, s.active, s.hover, s.displays, s.copyRegion = nil, nil, nil, nil, nil, nil, nil
	s.nativeWindows, s.snapCands = nil, nil
	s.dragging, s.space, s.adjusting, s.copying, s.snapReady, s.snapShown = false, false, false, false, false, false
	if region == nil {
		s.result <- pickResult{err: capture.ErrCancelled}
		return
	}
	if err != nil {
		s.result <- pickResult{err: fmt.Errorf("复制截图失败：%w", err)}
		return
	}
	rememberPick(v.display.Bounds, *region)
	target := v.display.Bounds
	choice.Region, choice.Target = r, &target
	s.result <- pickResult{Pick: choice}
}

func (s *pick) rect() doc.Rect {
	return doc.Rect{
		X: math.Min(s.origin.X, s.corner.X), Y: math.Min(s.origin.Y, s.corner.Y),
		W: math.Abs(s.corner.X - s.origin.X), H: math.Abs(s.corner.Y - s.origin.Y),
	}
}

// shown is the region drawn on v: the one being dragged out, or the one
// being adjusted.
func (s *pick) shown(v *pickView) (doc.Rect, bool) {
	if s.active != v {
		return doc.Rect{}, false
	}
	if s.dragging && s.drag == dragCreate {
		return s.rect(), true
	}
	return s.sel, s.adjusting
}
