package editor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/wildalley/framely/internal/doc"
	"github.com/wildalley/framely/internal/render"
)

func withExtension(path, ext string) string {
	if strings.EqualFold(filepath.Ext(path), "."+ext) {
		return path
	}
	return path + "." + ext
}

// Workers take an independent annotation snapshot on the main thread. The
// pixels are immutable for the whole lifetime of this particular image.
func (a *App) snapshot() func() ([]byte, error) {
	list := annotationSnapshot(a.history.Present())
	a.ensureMosaicFor(list)
	px, mosaic, blur := a.pixels, a.mosaicPx, a.blurPx
	ratio := a.history.ImageCornerRatio()
	beautify := a.beautify
	ctx := a.ctx
	lease := a.lease.Retain()
	return func() ([]byte, error) {
		defer lease.Release()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		img, err := render.FlattenWithEffects(px, mosaic, blur, list, ratio)
		if err != nil {
			return nil, err
		}
		img = render.ApplyBeautify(img, beautify)
		return render.EncodeFastPNGContext(ctx, img)
	}
}

// Save saves immediately to cfg.SaveDir when configured, otherwise opens the save dialog.
func (a *App) Save() {
	if a.cfg.SaveDir != "" {
		a.QuickSave()
		return
	}
	a.Export()
}

// QuickSave writes the image directly into cfg.SaveDir without showing a dialog.
func (a *App) QuickSave() {
	if a.closed || a.busy || a.image == nil {
		return
	}
	dir := a.cfg.SaveDir
	if dir == "" {
		a.Export()
		return
	}
	a.finishEditing()
	a.panel, a.busy = PanelNone, true
	format, quality, title, ctx := a.exportFormat, a.exportQuality, a.title, a.ctx
	list := annotationSnapshot(a.history.Present())
	a.ensureMosaicFor(list)
	px, mosaic, blur := a.pixels, a.mosaicPx, a.blurPx
	ratio := a.history.ImageCornerRatio()
	beautify := a.beautify
	lease := a.lease.Retain()
	go func() {
		defer lease.Release()
		if ctx.Err() != nil {
			return
		}
		var savedPath string
		err := os.MkdirAll(dir, 0o755)
		if err == nil {
			img, flatErr := render.FlattenWithEffects(px, mosaic, blur, list, ratio)
			err = flatErr
			if err == nil {
				img = render.ApplyBeautify(img, beautify)
				var data []byte
				data, err = render.EncodeContext(ctx, img, format, quality)
				if err == nil {
					savedPath = uniqueImagePath(dir, safeFileName(title), format.Extension())
					err = writeImage(ctx, savedPath, data)
				}
			}
		}
		a.later(func() {
			a.busy = false
			if err != nil {
				a.toast("快捷保存失败: " + err.Error())
				return
			}
			a.toast("已保存至 " + filepath.Base(savedPath))
		})
	}()
}

func uniqueImagePath(dir, stem, ext string) string {
	base := filepath.Join(dir, stem+"."+ext)
	if _, err := os.Stat(base); os.IsNotExist(err) {
		return base
	}
	for i := 2; i < 10_000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d).%s", stem, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return base
}

// Export freezes input while choosing a destination, then snapshots the image.
// A dismissed or orphaned dialog keeps no pixels or annotations alive.
func (a *App) Export() {
	if a.closed || a.busy || a.image == nil {
		return
	}
	a.finishEditing()
	a.panel, a.busy = PanelNone, true
	format, quality, title, parent, ctx := a.exportFormat, a.exportQuality, a.title, a.win, a.ctx
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: parent, Title: "保存图片", ButtonLabel: "保存",
			DefaultPath: safeFileName(title) + "." + format.Extension(),
			Filters:     []mygo.FileFilter{{Name: format.Label() + " 图片", Extensions: []string{format.Extension()}}},
		})
		a.later(func() {
			if err != nil || path == "" {
				a.busy = false
				if err != nil {
					a.toast("保存图片失败: " + err.Error())
				}
				return
			}
			list := annotationSnapshot(a.history.Present())
			a.ensureMosaicFor(list)
			px, mosaic, blur := a.pixels, a.mosaicPx, a.blurPx
			ratio := a.history.ImageCornerRatio()
			beautify := a.beautify
			lease := a.lease.Retain()
			go func() {
				defer lease.Release()
				if ctx.Err() != nil {
					return
				}
				img, err := render.FlattenWithEffects(px, mosaic, blur, list, ratio)
				var data []byte
				if err == nil {
					img = render.ApplyBeautify(img, beautify)
					data, err = render.EncodeContext(ctx, img, format, quality)
				}
				if err == nil {
					err = writeImage(ctx, withExtension(path, format.Extension()), data)
				}
				a.later(func() {
					a.busy = false
					if err != nil {
						a.toast("保存图片失败: " + err.Error())
						return
					}
					a.toast(format.Label() + " 已保存")
				})
			}()
		})
	}()
}

// writeImage checks cancellation before writing; closing the image cancels
// work whose destination dialog has not completed yet.
func writeImage(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func (a *App) Copy() {
	if a.closed || a.busy || a.image == nil {
		return
	}
	a.finishEditing()
	a.busy = true
	makePNG := a.snapshot()
	go func() {
		data, err := makePNG()
		a.later(func() {
			// Dispatch the clipboard write only if this image still exists.
			a.busy = false
			if err == nil {
				err = mygo.Clipboard.WriteImage(data)
			}
			if err != nil {
				a.toast("复制图片失败: " + err.Error())
				return
			}
			if a.cfg.HideAfterCopy && !a.pinned {
				a.Close()
				return
			}
			a.toast("已复制到剪贴板")
		})
	}()
}

func annotationSnapshot(list []doc.Annotation) []doc.Annotation {
	copy := make([]doc.Annotation, len(list))
	for i := range list {
		copy[i] = list[i].Clone()
	}
	return copy
}
