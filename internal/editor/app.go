// Package editor owns temporary image windows and the screenshot region picker.
package editor

import (
	"context"
	"github.com/wildalley/framely/internal/brand"
	"image"
	"math"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/imagelimit"
	"github.com/wildalley/framely/internal/ocr"
	"github.com/wildalley/framely/internal/render"
)

type Panel int

const (
	PanelNone Panel = iota
	PanelStyle
)

const (
	minZoom = 0.1
	maxZoom = 4.0
	// The window never gets smaller than this, so the bottom tool dock keeps
	// its tools, primary actions and overflow trigger reachable.
	minWidth       = 592
	minHeight      = 360
	glassMinWidth  = 120
	glassMinHeight = 80
	styleWidth     = 300
	styleHeight    = 330
)

// App belongs to one image. Closing it cancels its work and drops the image,
// annotations and undo history; only the desktop coordinator stays in the tray.
// Mutable fields are accessed on the UI thread. ctx and win do not change once
// Open returns, so workers may safely use them to dispatch guarded results.
type App struct {
	win             *mygo.Window
	dockWin         *mygo.Window
	dockPassThrough bool
	dockDragging    bool
	dockDragStart   mygo.Point
	dockDragOrigX   int
	dockDragOrigY   int
	ctx             context.Context
	cancel          context.CancelFunc
	closed          bool
	cfg             config.Config

	image    *doc.Image
	pixels   *image.RGBA
	mosaicPx *image.RGBA
	blurPx   *image.RGBA
	bitmap   *ui.Bitmap
	mosaic   *ui.Bitmap
	blur     *ui.Bitmap
	title    string
	history  doc.History
	dimmer   render.DimmerCache
	strokes  render.StrokeCache
	lease    *imagelimit.Lease

	tool          doc.Tool
	selected      string
	styles        map[doc.Tool]doc.Style
	zoom          float64
	userZoomed    bool
	panX, panY    float64
	panning       bool
	panButton     int
	panStartX     float32
	panStartY     float32
	panOrigX      float64
	panOrigY      float64
	stageW        float32
	stageH        float32
	pinned        bool
	pinOpacity    float64
	clickThrough  bool
	busy          bool
	ocrRunning    bool
	ocrCancel     context.CancelFunc
	ocrCache      *editorOCRCache
	panel         Panel
	lastPanel     Panel
	lastStyleBar  bool
	lastGlass     bool
	lastDockRev   dockRevision
	appearanceTab int
	// styleHidden puts the style flyout away until the tool or the
	// selection changes.
	styleHidden bool
	toasts      []string

	exportFormat  render.Format
	exportQuality float64
	beautify      render.BeautifyOptions

	drag           *drag
	cropping       bool
	cropRect       image.Rectangle
	cropDrag       *cropDrag
	cropUndo       *cropBackup
	hoverCursor    ui.Cursor
	editingID      string
	editingText    string
	editFresh      bool
	annotationText ui.Handle
	styleText      ui.Handle
	slidingKey     string
	textEdit       bool
	displayZoom    float64

	target    *mygo.Rectangle
	selection *ScreenSelection
	layout    layoutKey

	OnClosed            func()
	OnPinState          func()
	OnPaste             func()
	OnCapture           func()
	OnScroll            func()
	OnRecord            func()
	OnGIF               func()
	OnSettings          func()
	OnOCRResult         func(ocr.Result)
	OnOCRStart          func(context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error))
	OnOCRTranslateStart func(context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error))
	OnOCRTableStart     func(context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error))
	OnEditorPrefs       func(config.EditorPrefs)
}

func New(cfg config.Config) *App {
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{
		ctx: ctx, cancel: cancel, cfg: cfg, tool: doc.ToolSelect,
		styles: map[doc.Tool]doc.Style{}, zoom: 1, pinOpacity: 1, title: "截图",
		exportFormat: render.PNG, exportQuality: 0.92,
		beautify: render.BeautifyOptions{Preset: render.BeautifyNone, Padding: 36, Radius: 14, Shadow: true},
	}
	for _, t := range doc.DrawTools {
		a.styles[t] = doc.DefaultStyle(t)
	}
	a.applyEditorPrefs(cfg.Editor)
	return a
}

func (a *App) applyEditorPrefs(p config.EditorPrefs) {
	for _, t := range doc.DrawTools {
		saved, ok := p.ToolStyles.Get(string(t))
		if !ok {
			continue
		}
		s := a.styles[t]
		if len(saved.Color) == 7 && saved.Color[0] == '#' {
			s.Color = saved.Color
		}
		if saved.StrokeWidth >= 1 && saved.StrokeWidth <= 64 {
			s.StrokeWidth = saved.StrokeWidth
		}
		if saved.Opacity >= 0.1 && saved.Opacity <= 1.0 {
			s.Opacity = saved.Opacity
		}
		if saved.FontSize >= 10 && saved.FontSize <= 120 {
			s.FontSize = saved.FontSize
		}
		if t == doc.ToolRectangle {
			s.CornerRatio = doc.ClampCornerRatio(saved.CornerRatio)
		}
		if t == doc.ToolMosaic {
			s.Blur = saved.Blur
			s.Opacity = 1
		}
		if t == doc.ToolText {
			s.TextBackdrop = saved.TextBackdrop
		}
		a.styles[t] = s
	}
	switch render.Format(p.ExportFormat) {
	case render.PNG, render.JPEG, render.WebP:
		a.exportFormat = render.Format(p.ExportFormat)
	}
	if p.ExportQuality >= 0.5 && p.ExportQuality <= 1.0 {
		a.exportQuality = p.ExportQuality
	}
	switch render.BeautifyPreset(p.BeautifyPreset) {
	case render.BeautifyNone, render.BeautifyCloud, render.BeautifyMist, render.BeautifySlate, render.BeautifySunset, render.BeautifyPaper:
		a.beautify.Preset = render.BeautifyPreset(p.BeautifyPreset)
	}
	if p.BeautifyPad >= 16 && p.BeautifyPad <= 96 {
		a.beautify.Padding = p.BeautifyPad
	}
	if p.BeautifyRadius >= 0 && p.BeautifyRadius <= 32 {
		a.beautify.Radius = p.BeautifyRadius
	}
	a.beautify.Shadow = !p.BeautifyNoShadow
}

func (a *App) editorPrefsSnapshot() config.EditorPrefs {
	var styles config.ToolStylesPrefs
	for _, t := range doc.DrawTools {
		s, ok := a.styles[t]
		if !ok {
			continue
		}
		styles.Set(string(t), config.ToolStylePrefs{
			Color:        s.Color,
			StrokeWidth:  s.StrokeWidth,
			Opacity:      s.Opacity,
			FontSize:     s.FontSize,
			CornerRatio:  s.CornerRatio,
			Blur:         s.Blur,
			TextBackdrop: s.TextBackdrop,
		})
	}
	return config.EditorPrefs{
		ToolStyles:       styles,
		ExportFormat:     string(a.exportFormat),
		ExportQuality:    a.exportQuality,
		BeautifyPreset:   string(a.beautify.Preset),
		BeautifyPad:      a.beautify.Padding,
		BeautifyRadius:   a.beautify.Radius,
		BeautifyNoShadow: !a.beautify.Shadow,
	}
}

func (a *App) persistEditorPrefs() {
	if a.closed || a.OnEditorPrefs == nil {
		return
	}
	a.OnEditorPrefs(a.editorPrefsSnapshot())
}

// Open creates a window only after a complete image has been decoded. It is
// sized before being shown, so neither startup nor failed opens create a home.
func (a *App) Open(parent context.Context, picture Picture, target *mygo.Rectangle, token string) *mygo.Window {
	if a.closed || a.win != nil || picture.pixels == nil {
		return nil
	}
	a.cancel()
	a.ctx, a.cancel = context.WithCancel(parent)
	a.loadPicture(picture, target)
	startPinned := picture.Pick().Action == PickPin
	minW, minH := a.minWindowWidth(), a.minWindowHeight()
	if startPinned {
		a.pinned, a.selected, a.tool, a.panel = true, "", doc.ToolSelect, PanelNone
		minW, minH = pinMinSize, pinMinSize
	}
	a.win = mygo.NewWindow(mygo.WindowOptions{
		Title: a.title + " — " + brand.Name, Width: minW, Height: minH,
		MinWidth: minW, MinHeight: minH, UseContentSize: true,
		Frameless: true, AlwaysOnTop: startPinned, DisableMaximize: true, DisableFullScreen: true,
		Hidden: true, Content: ui.View(a.view),
	})
	a.win.OnClose(func(e *mygo.CloseEvent) {
		if a.dockWin != nil {
			e.PreventDefault()
			a.Close()
		}
	})
	a.win.OnClosed(a.release)
	a.win.OnResize(func() {
		w, h := a.win.ContentSize()
		a.syncDockAnchor(w, h)
	})
	a.win.OnFocus(func() { a.syncExternalDock() })
	if startPinned {
		a.applyPinPlacement()
	} else {
		a.zoom = a.fitZoom()
		a.fitWindow(true)
	}
	withActivationToken(token, a.Show)
	return a.win
}

func (a *App) loadPicture(picture Picture, target *mygo.Rectangle) {
	a.lease.Release()
	a.lease = picture.lease.Retain()
	im := picture.image
	a.image, a.pixels, a.mosaicPx = &im, picture.pixels, picture.mosaic
	a.title, a.target = picture.title, target
	a.selection = picture.selection
	a.bitmap = ui.NewBitmap(render.Preview(a.pixels, 4096))
	if a.mosaicPx != nil {
		a.mosaic = ui.NewBitmap(a.mosaicPx).Pixelated()
	}
}

func (a *App) canMosaic() bool {
	return a.pixels != nil || a.mosaic != nil || a.mosaicPx != nil
}

// ensureMosaic computes the pixelated bitmap on demand when mosaic is first used.
func (a *App) ensureMosaic() {
	if a.mosaicPx == nil && a.pixels != nil {
		a.mosaicPx = render.Pixelate(a.pixels)
	}
	if a.mosaic == nil && a.mosaicPx != nil {
		a.mosaic = ui.NewBitmap(a.mosaicPx).Pixelated()
	}
}

// ensureBlur computes the Gaussian-blurred bitmap on demand when blur redaction is used.
func (a *App) ensureBlur() {
	if a.blurPx == nil && a.pixels != nil {
		a.blurPx = render.Blur(a.pixels)
	}
	if a.blur == nil && a.blurPx != nil {
		a.blur = ui.NewBitmap(a.blurPx)
	}
}

func (a *App) ensureMosaicFor(list []doc.Annotation) {
	needMosaic, needBlur := false, false
	for i := range list {
		if list[i].Type == doc.ToolMosaic {
			if list[i].Blur {
				needBlur = true
			} else {
				needMosaic = true
			}
		}
	}
	if needMosaic {
		a.ensureMosaic()
	}
	if needBlur {
		a.ensureBlur()
	}
}

func (a *App) Window() *mygo.Window { return a.win }
func (a *App) SetConfig(cfg config.Config) {
	a.cfg = cfg
	if !a.closed && a.win != nil {
		a.win.Invalidate()
		a.invalidateDock()
	}
}

// release is also run for a window-manager close and application quit.
func (a *App) release() {
	if a.closed {
		return
	}
	a.closed = true
	a.cancel()
	a.dockPassThrough = false
	a.dockDragging = false
	a.closeExternalDock()
	a.ocrRunning, a.ocrCancel, a.ocrCache = false, nil, nil
	a.OnOCRResult = nil
	a.OnOCRStart = nil
	a.OnOCRTranslateStart = nil
	a.OnOCRTableStart = nil
	a.OnEditorPrefs = nil
	a.OnCapture, a.OnScroll, a.OnSettings, a.OnRecord, a.OnGIF = nil, nil, nil, nil, nil
	a.image, a.pixels, a.mosaicPx, a.blurPx = nil, nil, nil, nil
	a.bitmap, a.mosaic, a.blur = nil, nil, nil
	a.lease.Release()
	a.lease = nil
	a.history = doc.History{}
	a.dimmer = render.DimmerCache{}
	a.strokes = render.StrokeCache{}
	a.drag, a.cropDrag, a.cropUndo, a.styles, a.toasts = nil, nil, nil, nil, nil
	a.cropping = false
	a.cropRect = image.Rectangle{}
	a.selected, a.editingID, a.editingText, a.slidingKey, a.title = "", "", "", "", ""
	a.annotationText, a.styleText = ui.Handle{}, ui.Handle{}
	a.styleHidden = false
	a.target, a.panel, a.lastPanel = nil, PanelNone, PanelNone
	a.lastStyleBar, a.lastGlass = false, false
	a.selection = nil
	a.busy, a.pinned, a.clickThrough, a.pinOpacity, a.textEdit, a.editFresh = false, false, false, 1, false, false
	a.userZoomed, a.panX, a.panY, a.panning = false, 0, 0, false
	done := a.OnClosed
	a.OnClosed, a.OnPinState, a.OnPaste = nil, nil, nil
	if done != nil {
		done()
	}
}

func (a *App) accept(fn func()) {
	if a.closed || a.ctx.Err() != nil {
		return
	}
	fn()
	if !a.closed && a.win != nil {
		a.win.Invalidate()
		a.invalidateDock()
	}
}

func (a *App) later(fn func()) { mygo.RunOnMain(func() { a.accept(fn) }) }

// deferUI runs fn on the next main-loop turn (after any active ui.View frame
// finishes) so window-level mutations such as hiding/closing a Flyout or
// resizing/repositioning a window never execute synchronously mid-render.
// In headless tests (where a.win == nil), fn runs immediately.
func (a *App) deferUI(fn func()) {
	if a.win != nil {
		a.win.Update(func() {
			if !a.closed {
				fn()
			}
		})
		return
	}
	fn()
}

func (a *App) toast(message string) {
	if a.closed {
		return
	}
	a.toasts = append(a.toasts, message)
	if a.win != nil {
		a.win.Invalidate()
	}
}

// TrimMemory drops CPU mipmap copies for bitmaps whose GPU textures are already
// uploaded, leaving active interactions untouched. Must run on the main thread.
func (a *App) TrimMemory() {
	if a.closed || a.busy || a.drag != nil || a.cropDrag != nil || a.panning {
		return
	}
	if a.bitmap != nil {
		a.bitmap.ReleasePixels()
	}
	if a.mosaic != nil {
		a.mosaic.ReleasePixels()
	}
	if a.blur != nil {
		a.blur.ReleasePixels()
	}
}

// Show displays and focuses the editor window.
func (a *App) Show() {
	if a.closed || a.win == nil {
		return
	}
	a.win.Show()
	a.win.Focus()
	a.syncExternalDock()
}

// Close discards this image immediately. There is no project or hidden image
// window to restore, and a close never asks about unsaved annotations.
func (a *App) Close() {
	if a.win == nil {
		a.release()
		return
	}
	win := a.win
	// Defer closing past any active ui.View frame: hiding a Flyout mid-draw on
	// Linux bypasses MyGo's GL-render guard, and Wayland requires the child
	// popup to unmap before its parent toplevel closes.
	win.Update(func() {
		if a.dockWin != nil {
			a.closeExternalDock()
			win.Update(func() {
				if !win.IsDestroyed() {
					win.Close()
				}
			})
			return
		}
		if !win.IsDestroyed() {
			win.Close()
		}
	})
}

func (a *App) fitZoom() float64 {
	if a.image == nil {
		return 1
	}
	area := a.workArea()
	w := math.Max(120, float64(area.Width)-24)
	reserveH := float64(a.dockHeight(a.styleBarOpen()))
	if a.usesExternalDock() {
		// Leave comfortable room below the screenshot for the attached glass
		// toolbar flyout so it stays underneath instead of flipping on top.
		reserveH = float64(glassDockMinHeight + 4)
	}
	h := math.Max(120, float64(area.Height)-reserveH-24)
	z := math.Min(1, math.Min(w/float64(a.image.Width), h/float64(a.image.Height)))
	return roundZoom(clamp(z, minZoom, 1))
}

func (a *App) workArea() mygo.Rectangle {
	if a.target != nil {
		return mygo.Screen.DisplayMatching(*a.target).WorkArea
	}
	return mygo.Screen.DisplayMatching(a.win.Bounds()).WorkArea
}

func roundZoom(z float64) float64     { return math.Round(z*100) / 100 }
func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func (a *App) setZoom(z float64) {
	a.zoom = roundZoom(clamp(z, minZoom, maxZoom))
	a.userZoomed = true
	a.displayZoom = a.zoom
	if a.win != nil {
		a.fitWindow(false)
	}
}

func (a *App) setZoomAt(z float64, stageX, stageY float64) {
	oldZ := a.displayZoom
	if oldZ <= 0 {
		oldZ = a.zoom
	}
	nextZ := roundZoom(clamp(z, minZoom, maxZoom))
	if oldZ > 0 && a.stageW > 0 && a.stageH > 0 {
		cx, cy := float64(a.stageW)/2, float64(a.stageH)/2
		relX := (stageX - cx) - a.panX
		relY := (stageY - cy) - a.panY
		ratio := nextZ / oldZ
		a.panX = (stageX - cx) - relX*ratio
		a.panY = (stageY - cy) - relY*ratio
	}
	a.setZoom(nextZ)
}

func (a *App) zoomIn() {
	cur := a.displayZoom
	if cur <= 0 {
		cur = a.zoom
	}
	next := cur * 1.25
	if cur < 0.99 && next > 1.01 {
		next = 1
	}
	a.setZoom(next)
}

func (a *App) zoomOut() {
	cur := a.displayZoom
	if cur <= 0 {
		cur = a.zoom
	}
	next := cur / 1.25
	if cur > 1.01 && next < 0.99 {
		next = 1
	}
	a.setZoom(next)
}

func (a *App) zoomToScreen() {
	a.target = nil
	a.userZoomed = false
	a.panX, a.panY = 0, 0
	if a.win != nil {
		a.zoom = a.fitZoom()
		a.fitWindow(false)
	} else {
		a.zoom = 1
	}
}

func (a *App) stagePaddingPx() int {
	if a.beautify.Preset != render.BeautifyNone && !a.cropping {
		return max(8, min(160, a.beautify.Padding))
	}
	return 0
}

func (a *App) panBounds(stageW, stageH float32, zoom float64) (float64, float64) {
	if a.image == nil {
		return 0, 0
	}
	pad := a.stagePaddingPx()
	cw := float64(a.image.Width+pad*2) * zoom
	ch := float64(a.image.Height+pad*2) * zoom
	const margin = 16.0
	mx := math.Max(0, (cw+margin-float64(stageW))/2)
	my := math.Max(0, (ch+margin-float64(stageH))/2)
	return mx, my
}

func (a *App) canPan() bool {
	mx, my := a.panBounds(a.stageW, a.stageH, a.displayZoom)
	return mx > 0.5 || my > 0.5
}

func (a *App) clampPan(stageW, stageH float32, zoom float64) (float64, float64) {
	mx, my := a.panBounds(stageW, stageH, zoom)
	a.panX = clamp(a.panX, -mx, mx)
	a.panY = clamp(a.panY, -my, my)
	return mx, my
}

type layoutKey struct{ w, h int }

func (a *App) minWindowWidth() int {
	if a.usesExternalDock() {
		return glassMinWidth
	}
	return minWidth
}

func (a *App) minWindowHeight() int {
	if a.usesExternalDock() {
		return glassMinHeight
	}
	if brand.Glass() {
		return 140
	}
	return minHeight
}

func (a *App) fitWindow(center bool) {
	if a.closed || a.win == nil {
		return
	}
	if !a.pinned {
		a.win.SetMinimumSize(a.minWindowWidth(), a.minWindowHeight())
	}
	w, h := a.wantedSize()
	key := layoutKey{w, h}
	if key == a.layout && !center {
		a.syncDockAnchor(w, h)
		return
	}
	a.layout = key
	a.win.SetContentSize(w, h)
	if center {
		area := a.workArea()
		topOffset := 0
		if a.usesExternalDock() {
			topOffset = glassDockMinHeight / 2
		}
		a.win.SetPosition(area.X+max(0, (area.Width-w)/2), area.Y+max(0, (area.Height-h)/2-topOffset))
	}
	a.syncDockAnchor(w, h)
}

func (a *App) wantedSize() (int, int) {
	if a.pinned {
		area := a.workArea()
		w := min(max(pinMinSize, int(math.Round(float64(a.image.Width)*a.zoom))), area.Width)
		h := min(max(pinMinSize, int(math.Round(float64(a.image.Height)*a.zoom))), area.Height)
		return w, h
	}
	w := int(math.Round(float64(a.image.Width) * a.zoom))
	extraH := a.dockHeight(a.styleBarOpen())
	h := int(math.Round(float64(a.image.Height)*a.zoom)) + extraH
	if a.panel == PanelStyle {
		w = max(w, styleWidth+24)
		h = max(h, styleHeight+a.dockHeight(false)+24)
	}
	area := a.workArea()
	minW := a.minWindowWidth()
	minH := a.minWindowHeight()
	maxH := max(minH, area.Height-24)
	if a.usesExternalDock() {
		maxH = max(minH, area.Height-glassDockMinHeight-12)
	}
	w = min(max(w, minW), max(minW, area.Width-24))
	h = min(max(h, minH), maxH)
	return w, h
}

func safeFileName(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '-'
		}
		return r
	}, s))
	if s == "" {
		return brand.Name
	}
	return s
}
