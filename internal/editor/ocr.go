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

func (a *App) recognize(region bool) { a.recognizeWith(region, false) }

func (a *App) recognizeTable(region bool) { a.recognizeWith(region, true) }

func (a *App) recognizeWith(region, asTable bool) {
	if a.closed || a.busy || a.ocrRunning || a.image == nil || (a.OnOCRResult == nil && a.OnOCRStart == nil && a.OnOCRTableStart == nil) {
		return
	}
	a.finishEditing()
	list := annotationSnapshot(a.history.Present())
	ratio := a.history.ImageCornerRatio()
	if !region && a.ocrCache.matches(a.pixels, ratio, list) {
		cached := a.ocrCache.result
		if asTable && a.OnOCRTableStart != nil {
			_, complete := a.OnOCRTableStart(func() {})
			if complete != nil {
				complete(cached, nil)
			}
			return
		}
		if a.OnOCRStart != nil {
			_, complete := a.OnOCRStart(func() {})
			if complete != nil {
				complete(cached, nil)
			}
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
				if asTable && a.OnOCRTableStart != nil {
					progress, complete = a.OnOCRTableStart(cancel)
				} else if a.OnOCRStart != nil {
					progress, complete = a.OnOCRStart(cancel)
				}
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
