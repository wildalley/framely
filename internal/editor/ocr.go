package editor

import (
	"context"
	"errors"
	"image"

	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/ocr"
	"github.com/wildalley/framely/internal/render"
)

// editorOCRCache holds the most recent full-image OCR result for this window
// so switching between Text, Translate, and Table views on an unchanged image
// avoids re-running ONNX inference. Cleared on window close.
type editorOCRCache struct {
	pixels      *image.RGBA
	cornerRatio float64
	annotations []doc.Annotation
	result      ocr.Result
}

func (c *editorOCRCache) matches(px *image.RGBA, ratio float64, list []doc.Annotation) bool {
	return c != nil && c.pixels == px && c.cornerRatio == ratio && doc.Equal(c.annotations, list)
}

type ocrMode int

const (
	ocrModeWords ocrMode = iota
	ocrModeTranslate
	ocrModeTable
)

// CloneFlattened returns a newly rendered RGBA copy of the current image with
// annotations and rounded corners applied, safe for an OCR/translation window
// to retain after this editor window closes.
func (a *App) CloneFlattened() (*image.RGBA, error) {
	if a.closed || a.pixels == nil {
		return nil, nil
	}
	list := annotationSnapshot(a.history.Present())
	ratio := a.history.ImageCornerRatio()
	a.ensureMosaicFor(list)
	return render.FlattenRegionWithBlur(a.pixels, a.mosaicPx, a.blurPx, list, ratio, a.pixels.Bounds())
}

func (a *App) recognize(region bool) { a.recognizeWith(region, ocrModeWords) }

func (a *App) recognizeTranslate(region bool) { a.recognizeWith(region, ocrModeTranslate) }

func (a *App) recognizeTable(region bool) { a.recognizeWith(region, ocrModeTable) }

func (a *App) startOCRCallback(mode ocrMode, cancel context.CancelFunc) (func(ocr.Progress), func(ocr.Result, error)) {
	switch mode {
	case ocrModeTranslate:
		if a.OnOCRTranslateStart != nil {
			return a.OnOCRTranslateStart(cancel)
		}
	case ocrModeTable:
		if a.OnOCRTableStart != nil {
			return a.OnOCRTableStart(cancel)
		}
	}
	if a.OnOCRStart != nil {
		return a.OnOCRStart(cancel)
	}
	return nil, nil
}

func (a *App) recognizeWith(region bool, mode ocrMode) {
	if a.closed || a.busy || a.ocrRunning || a.image == nil || (a.OnOCRResult == nil && a.OnOCRStart == nil && a.OnOCRTranslateStart == nil && a.OnOCRTableStart == nil) {
		return
	}
	a.finishEditing()
	list := annotationSnapshot(a.history.Present())
	ratio := a.history.ImageCornerRatio()
	if !region && a.ocrCache.matches(a.pixels, ratio, list) {
		cached := a.ocrCache.result
		if _, complete := a.startOCRCallback(mode, func() {}); complete != nil {
			complete(cached, nil)
			return
		}
		if a.OnOCRResult != nil {
			a.OnOCRResult(cached)
			return
		}
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.ocrCancel = cancel
	a.ocrRunning = true
	a.ensureMosaicFor(list)
	px, mosaic, blur := a.pixels, a.mosaicPx, a.blurPx
	lease := a.lease.Retain()
	go func() {
		defer lease.Release()
		defer cancel()
		r := px.Bounds()
		var err error
		if region {
			r, err = SelectOCRRegion(ctx, px, mosaic, list, ratio)
			if err == nil {
				r = r.Add(px.Rect.Min)
			}
		}
		var progress func(ocr.Progress)
		var complete func(ocr.Result, error)
		if err == nil {
			a.later(func() {
				progress, complete = a.startOCRCallback(mode, cancel)
			})
		}
		var result ocr.Result
		if err == nil {
			result, err = ocr.RecognizePrepared(ctx, func(ctx context.Context) (*image.RGBA, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return render.FlattenRegionWithBlur(px, mosaic, blur, list, ratio, r)
			}, progress)
		}
		if err == nil && !region {
			cachedResult := result
			a.later(func() {
				a.ocrCache = &editorOCRCache{
					pixels:      px,
					cornerRatio: ratio,
					annotations: list,
					result:      cachedResult,
				}
			})
		}
		if complete != nil {
			complete(result, err)
		}
		a.later(func() {
			a.ocrRunning = false
			a.ocrCancel = nil
			if complete != nil {
				return // The result window owns progress and error feedback.
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) && !errors.Is(err, capture.ErrCancelled) {
					a.toast("识别失败：" + err.Error())
				}
				return
			}
			if len(result.Lines) == 0 {
				a.toast("没有识别到文字，请尝试框选或放大原图。 ")
				return
			}
			if complete == nil && a.OnOCRResult != nil {
				a.OnOCRResult(result)
			}
		})
	}()
}
