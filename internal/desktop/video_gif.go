package desktop

import (
	"context"
	"fmt"
	"image"
	"log"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/recording"
	"golang.org/x/image/bmp"
)

func (v *videoWindow) gifView(c *ui.Context) {
	muted := c.Theme().TextMuted
	ui.Column(c).Gap(5).Children(func() {
		ui.Text(c, "视频").FontSize(12)
		srcCard := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 10).Radius(10)
		brand.ApplyGlassCard(c, srcCard, c.Theme().Surface, c.Theme().Border)
		srcCard.Children(func() {
			name := "尚未选择视频"
			if v.gifSource != "" {
				name = filepath.Base(v.gifSource)
				if v.gifLength > 0 {
					name += " · " + clock(int64(v.gifLength*1000))
				}
			}
			ui.Text(c, name).MaxLines(2).Grow(1).MinWidth(0).Tooltip(v.gifSource)
			label := "选择视频…"
			if v.choosing {
				label = "正在打开…"
			}
			if ui.Button(c.Key("gif-source"), label).Disabled(v.exporting || v.choosing).Clicked() {
				v.chooseVideo()
			}
		})
	})
	if v.gifSource == "" {
		ui.Text(c, "选择一段 MP4 视频，或先在「录制」页录一段。").FontSize(12).TextColor(muted)
		return
	}
	v.gifSelectionView(c)
	ui.Row(c).Gap(8).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Text(c, "开始（秒）").FontSize(12)
			if ui.TextInput(c, &v.gifStart).Label("GIF 开始秒数").Placeholder("0").FillWidth().Disabled(v.exporting).Invalid(v.gifErrors["start"] != "").Changed() {
				v.syncGIFRange(true)
			}
			v.gifFieldError(c, "start")
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Text(c, "时长（秒，最多 60）").FontSize(12)
			if ui.TextInput(c, &v.gifDuration).Label("GIF 时长秒数").Placeholder("10").FillWidth().Disabled(v.exporting).Invalid(v.gifErrors["duration"] != "").Changed() {
				v.syncGIFRange(false)
			}
			v.gifFieldError(c, "duration")
		})
	})
	ui.Row(c).Gap(8).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Text(c, "帧率").FontSize(12)
			ui.Select(c, &v.gifFPS, []string{"10", "15", "20", "30"}).Label("GIF 帧率").FillWidth().Disabled(v.exporting)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Text(c, "最大宽度").FontSize(12)
			ui.Select(c, &v.gifWidth, []string{"640", "960", "1280", "1920"}).Label("GIF 宽度").FillWidth().Disabled(v.exporting)
		})
	})
	where := "保存在视频旁边"
	if v.app.cfg.AskRecordPath {
		where = "导出时选择保存位置"
	}
	ui.Text(c, where+"。较低的帧率和宽度文件更小，更适合分享。").FontSize(12).TextColor(muted)
	if v.exporting {
		ui.Progress(c, v.gifProgress).FillWidth().Label("GIF 导出进度")
		ui.Text(c, fmt.Sprintf("正在导出 %d%%", int(v.gifProgress*100))).FontSize(12).TextColor(muted)
	}
	if v.gifResult != "" && !v.exporting {
		resCard := ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Radius(10)
		brand.ApplyGlassCard(c, resCard, c.Theme().Surface, c.Theme().Border)
		resCard.Children(func() {
			ui.Text(c, "GIF 已保存").FontWeight(600)
			ui.Text(c, v.gifResult).FontSize(12).Selectable()
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c.Key("open-gif"), "打开 GIF").Clicked() {
					v.openMediaPath(v.gifResult)
				}
				if ui.Button(c.Key("open-gif-folder"), "打开文件夹").Clicked() {
					v.openMediaPath(filepath.Dir(v.gifResult))
				}
			})
		})
	}
}

// useGIFSource loads a video into the GIF tab; length 0 means unknown.
func (v *videoWindow) useGIFSource(path string, length float64) {
	if math.IsNaN(length) || math.IsInf(length, 0) || length < 0 {
		length = 0
	}
	v.cancelGIFPreview()
	v.gifFrame.bitmap, v.gifFrame.err = nil, ""
	v.gifErrors = nil
	v.gifSource, v.gifLength, v.gifResult = path, length, ""
	v.gifStart = "0"
	duration := 10.0
	if length > 0 {
		duration = min(10, length)
	}
	v.gifDuration = strconv.FormatFloat(duration, 'f', -1, 64)
	if length > 0 && duration != float64(int(duration)) {
		v.gifDuration = strconv.FormatFloat(duration, 'f', 2, 64)
	}
	v.gifLow, v.gifHigh = 0, duration
	v.requestGIFPreview(0)
}

func (v *videoWindow) chooseVideo() {
	if v.choosing || v.exporting {
		return
	}
	v.choosing = true
	dir := v.app.recordDir()
	if v.gifSource != "" {
		dir = filepath.Dir(v.gifSource)
	}
	v.app.worker(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: v.win, Title: "选择要转为 GIF 的视频", DefaultPath: dir, Filters: []mygo.FileFilter{{Name: "MP4 视频", Extensions: []string{"mp4", "m4v", "mov"}}}})
		var length float64
		var durationErr error
		if err == nil && len(paths) > 0 {
			length, durationErr = recording.DurationContext(v.ctx, paths[0])
		}
		v.later(func() {
			v.choosing = false
			if err != nil {
				v.notice = "打开视频失败：" + err.Error()
				return
			}
			if len(paths) > 0 {
				v.useGIFSource(paths[0], length)
				v.notice = ""
				if durationErr != nil {
					log.Printf(brand.Name+": video duration: %v", durationErr)
					v.notice = "无法读取视频时长，请确认起点不超过视频长度。"
				}
			}
		})
	})
}

func (v *videoWindow) exportGIF() {
	if v.exporting || v.gifSource == "" {
		return
	}
	start, duration, valid := v.gifRange()
	fps, _ := strconv.Atoi(v.gifFPS)
	width, _ := strconv.Atoi(v.gifWidth)
	if !valid {
		v.notice = "请修正选段的开始时间和时长。"
		return
	}
	o := recording.GIFOptions{Start: start, Duration: duration, FPS: fps, Width: width}
	if err := o.Validate(); err != nil {
		v.notice = err.Error()
		return
	}
	ctx, cancel := context.WithCancel(v.ctx)
	v.exportCancel = cancel
	v.exporting, v.gifProgress, v.gifResult = true, 0, ""
	v.notice = ""
	v.app.refreshTray()
	source, ask := v.gifSource, v.app.cfg.AskRecordPath
	shown := -1
	o.Progress = func(done float64) {
		// Called on the export goroutine; forward whole percents only.
		if percent := int(done * 100); percent != shown {
			shown = percent
			v.later(func() {
				v.gifProgress = done
				v.app.refreshTrayClock()
			})
		}
	}
	v.app.worker(func() {
		defer cancel()
		path := recording.SiblingPath(source, ".gif")
		var err error
		if ask {
			path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: v.win, Title: "导出 GIF", DefaultPath: path, Filters: []mygo.FileFilter{{Name: "GIF 动图", Extensions: []string{"gif"}}}})
			if err == nil && path != "" && !strings.EqualFold(filepath.Ext(path), ".gif") {
				path += ".gif"
			}
		}
		if err == nil && path != "" {
			err = recording.ExportGIF(ctx, source, path, o)
		}
		v.later(func() {
			v.exporting = false
			v.exportCancel = nil
			v.app.refreshTray()
			v.app.scheduleIdleTrim()
			if v.quitAfter {
				mygo.App.Quit()
				return
			}
			switch {
			case err != nil && ctx.Err() != nil:
				v.notice = "已取消导出，原视频保留。"
			case err != nil:
				v.notice = err.Error()
			case path != "":
				v.gifResult = path
			}
		})
	})
}

func videoPreview(ctx context.Context, path string) image.Image {
	img, _ := videoPreviewAt(ctx, path, 0)
	return img
}

func videoPreviewAt(ctx context.Context, path string, seconds float64) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "framely-video-preview-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "preview.bmp")
	if err := recording.ThumbnailAt(ctx, path, file, seconds); err != nil {
		return nil, err
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return bmp.Decode(f)
}
