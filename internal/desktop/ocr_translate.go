package desktop

import (
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/ocr"
	"github.com/wildalley/framely/internal/render"
	"github.com/wildalley/framely/internal/translate"
)

const (
	translateModeText  = 0
	translateModeImage = 1
)

type ocrImageTranslation struct {
	mode         int // translateModeText or translateModeImage
	showOriginal bool
	running      bool
	exporting    bool
	cancel       context.CancelFunc
	gen          uint64
	target       string
	provider     string
	pixels       *image.RGBA
	bitmap       *ui.Bitmap
	err          string
	hint         string
	action       string
	blocksDone   int
	blocksTotal  int
}

// setTranslationConfig replaces the request's immutable configuration on the
// main thread. A changed service invalidates pending/results from the old one;
// saving settings alone must not send text to the newly selected service.
func (v *ocrWindow) setTranslationConfig(next config.Config) {
	if v.closed {
		return
	}
	previous := v.trConfig
	changed := previous.TranslateProvider != next.TranslateProvider ||
		previous.TranslateBaseURL != next.TranslateBaseURL ||
		previous.TranslateModel != next.TranslateModel ||
		previous.TranslateTarget != next.TranslateTarget ||
		previous.TranslateOfflineTier != next.TranslateOfflineTier ||
		previous.TranslateLocalGGUF != next.TranslateLocalGGUF
	if changed {
		v.resetTranslation()
		v.resetImageTranslation()
		v.autoTranslate = false
	}
	if previous.TranslateTarget != next.TranslateTarget {
		v.target = next.TranslateTarget
	}
	v.trConfig = next
	p := translate.Provider(next.TranslateProvider)
	v.provider = ""
	if p != translate.None {
		v.provider = p.Label()
	}
	v.offline = p == translate.Offline
	v.translator = func(ctx context.Context, text, target string) (translate.Result, error) {
		return translateWith(ctx, next, text, target)
	}
	if v.offline && next.TranslateOfflineTier == translate.OfflineTierLLM {
		v.batchTranslator = func(ctx context.Context, texts []string, target string) ([]string, error) {
			bin, err := localRuntime(next.TranslateLocalGGUF)
			if err != nil {
				return nil, err
			}
			return translate.TranslateGGUFBatch(ctx, bin, next.TranslateLocalGGUF, texts, target)
		}
	} else if v.offline {
		v.batchTranslator = translateOfflineBatch
	} else {
		v.batchTranslator = nil
	}
}

func (v *ocrWindow) resetTranslation() {
	if v.tr.cancel != nil {
		v.tr.cancel()
	}
	v.trGeneration++
	v.tr = ocrTranslation{}
}

// cancelTranslation invalidates late callbacks while preserving the last
// successful result and the source/direction that produced it.
func (v *ocrWindow) cancelTranslation() {
	if v.tr.cancel != nil {
		v.tr.cancel()
	}
	v.trGeneration++
	v.tr.running, v.tr.cancel, v.tr.canceled = false, nil, true
	v.tr.err, v.tr.hint, v.tr.action = "", "", ""
}

// startTranslate keeps the last successful result until its replacement arrives.
func (v *ocrWindow) startTranslate() {
	text := strings.TrimSpace(v.text)
	if v.closed || v.ctx.Err() != nil || text == "" || v.translator == nil {
		return
	}
	v.cancelTranslation()
	generation := v.trGeneration
	ctx, cancel := context.WithCancel(v.ctx)
	v.tr.running, v.tr.cancel, v.tr.source, v.tr.canceled, v.tr.details = true, cancel, v.text, false, false
	source := v.text
	translator, target, later := v.translator, v.target, v.later
	v.run(func() {
		defer cancel()
		result, err := translator(ctx, text, target)
		later(func() {
			if v.closed || generation != v.trGeneration || v.ctx.Err() != nil {
				return // Replaced, cancelled or closed.
			}
			v.tr.running, v.tr.cancel = false, nil
			if err != nil {
				v.tr.err = err.Error()
				v.tr.hint, v.tr.action = translationRecovery(err)
				return
			}
			v.tr.text, v.tr.resultSource, v.tr.resultTarget = result.Text, source, result.Target
		})
	})
}

var targetLabels = []string{"自动", "译成中文", "译成英文", "译成日文", "译成韩文", "译成法文", "译成德文", "译成西班牙文", "译成俄文"}
var targetValues = []string{
	translate.Auto,
	translate.Chinese,
	translate.English,
	translate.Japanese,
	translate.Korean,
	translate.French,
	translate.German,
	translate.Spanish,
	translate.Russian,
}

func (v *ocrWindow) canImageTranslate() bool {
	return v.srcPixels != nil && len(v.ocrLines) > 0
}

func (v *ocrWindow) resetImageTranslation() {
	if v.imgTr.cancel != nil {
		v.imgTr.cancel()
	}
	mode := v.imgTr.mode
	v.imgTr = ocrImageTranslation{mode: mode, gen: v.imgTr.gen + 1}
}

func (v *ocrWindow) cancelImageTranslation() {
	if v.imgTr.cancel != nil {
		v.imgTr.cancel()
	}
	v.imgTr.gen++
	v.imgTr.running, v.imgTr.cancel = false, nil
}

func (v *ocrWindow) startImageTranslate() {
	if v.closed || v.ctx.Err() != nil || v.translator == nil || !v.canImageTranslate() {
		return
	}
	v.cancelImageTranslation()
	gen := v.imgTr.gen
	ctx, cancel := context.WithCancel(v.ctx)
	v.imgTr.running = true
	v.imgTr.cancel = cancel
	v.imgTr.err, v.imgTr.hint, v.imgTr.action = "", "", ""
	v.imgTr.blocksDone, v.imgTr.blocksTotal = 0, 0
	v.imgTr.showOriginal = false

	src := v.srcPixels
	lines := append([]ocr.Line(nil), v.ocrLines...)
	translator, batchTranslator, target, provider, later := v.translator, v.batchTranslator, v.target, v.provider, v.later
	v.run(func() {
		defer cancel()
		blocks := render.GroupTextBlocks(lines, src.Bounds())
		if len(blocks) == 0 {
			later(func() {
				if v.closed || gen != v.imgTr.gen {
					return
				}
				v.imgTr.running, v.imgTr.cancel = false, nil
				v.imgTr.err = "未检测到可覆盖翻译的文本区域"
				v.imgTr.hint = v.imgTr.err
			})
			return
		}
		later(func() {
			if v.closed || gen != v.imgTr.gen {
				return
			}
			v.imgTr.blocksTotal = len(blocks)
		})
		if batchTranslator != nil {
			sources := make([]string, len(blocks))
			for i := range blocks {
				sources[i] = blocks[i].Source
			}
			translated, err := batchTranslator(ctx, sources, target)
			if err != nil {
				later(func() {
					if v.closed || gen != v.imgTr.gen || v.ctx.Err() != nil {
						return
					}
					v.imgTr.running, v.imgTr.cancel = false, nil
					v.imgTr.err = err.Error()
					v.imgTr.hint, v.imgTr.action = translationRecovery(err)
				})
				return
			}
			for i := range blocks {
				if i < len(translated) {
					blocks[i].Translated = strings.TrimSpace(translated[i])
				}
			}
			total := len(blocks)
			later(func() {
				if v.closed || gen != v.imgTr.gen {
					return
				}
				v.imgTr.blocksDone = total
			})
		} else {
			for i := range blocks {
				if ctx.Err() != nil {
					return
				}
				res, err := translator(ctx, blocks[i].Source, target)
				if err != nil {
					later(func() {
						if v.closed || gen != v.imgTr.gen || v.ctx.Err() != nil {
							return
						}
						v.imgTr.running, v.imgTr.cancel = false, nil
						v.imgTr.err = err.Error()
						v.imgTr.hint, v.imgTr.action = translationRecovery(err)
					})
					return
				}
				blocks[i].Translated = strings.TrimSpace(res.Text)
				done := i + 1
				later(func() {
					if v.closed || gen != v.imgTr.gen {
						return
					}
					v.imgTr.blocksDone = done
				})
			}
		}
		out, err := render.RenderTranslatedImage(src, blocks)
		if err != nil {
			later(func() {
				if v.closed || gen != v.imgTr.gen {
					return
				}
				v.imgTr.running, v.imgTr.cancel = false, nil
				v.imgTr.err = err.Error()
				v.imgTr.hint = "生成译图失败"
			})
			return
		}
		preview := render.Preview(out, 2048)
		later(func() {
			if v.closed || gen != v.imgTr.gen || v.ctx.Err() != nil {
				return
			}
			v.imgTr.running, v.imgTr.cancel = false, nil
			v.imgTr.pixels = out
			v.imgTr.bitmap = ui.NewBitmap(preview)
			v.imgTr.target = target
			v.imgTr.provider = provider
		})
	})
}

func (v *ocrWindow) copyTranslatedImage(c *ui.Context) {
	if v.imgTr.pixels == nil || v.imgTr.exporting || v.copyImage == nil {
		return
	}
	v.imgTr.exporting = true
	px := v.imgTr.pixels
	copyImg, later := v.copyImage, v.later
	v.run(func() {
		data, err := render.EncodeFastPNGContext(v.ctx, px)
		if err == nil {
			err = copyImg(data)
		}
		later(func() {
			v.imgTr.exporting = false
			if err != nil {
				v.pendingToast = "复制译图失败：" + err.Error()
			} else {
				v.pendingToast = "已复制译图"
			}
		})
	})
}

func (v *ocrWindow) saveTranslatedImage(c *ui.Context) {
	if v.imgTr.pixels == nil || v.imgTr.exporting || v.saveFile == nil || v.writeFile == nil {
		return
	}
	v.imgTr.exporting = true
	px := v.imgTr.pixels
	defaultName := fmt.Sprintf("framely-translated-%s.png", time.Now().Format("20060102-150405"))
	saveFile, writeFile, later := v.saveFile, v.writeFile, v.later
	v.run(func() {
		path, err := saveFile("保存译图", defaultName, "PNG 图片", "png")
		if err != nil || path == "" {
			later(func() { v.imgTr.exporting = false })
			return
		}
		data, err := render.EncodeFastPNGContext(v.ctx, px)
		if err == nil {
			err = writeFile(path, data)
		}
		later(func() {
			v.imgTr.exporting = false
			if err != nil {
				v.pendingToast = "保存译图失败：" + err.Error()
			} else {
				v.pendingToast = "已保存译图"
			}
		})
	})
}

// translationView shows the recognized text beside its translation, or
// what is needed before translating.
func (v *ocrWindow) translationView(c *ui.Context) {
	t := c.Theme()
	if v.provider == "" {
		ui.Column(c).Grow(1).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "还没有设置翻译服务").FontSize(16)
			ui.Text(c, "可下载离线模型在本机翻译，无需密钥；也可设置 DeepL、百度、腾讯或兼容 OpenAI 的服务，只发送文字。").FontSize(12).TextColor(t.TextMuted).MaxLines(4)
			if ui.PrimaryButton(c, "设置翻译服务").Clicked() && v.openSettings != nil {
				v.openSettings()
			}
		})
		return
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		choice := targetLabels[0]
		for i, value := range targetValues {
			if value == v.target {
				choice = targetLabels[i]
			}
		}
		if ui.Select(c.Key("translate-target"), &choice, targetLabels).Label("翻译方向").Width(120).Changed() {
			for i, label := range targetLabels {
				if label == choice {
					v.target = targetValues[i]
				}
			}
			if v.imgTr.mode == translateModeImage {
				v.startImageTranslate()
			} else {
				v.startTranslate()
			}
		}
		if v.canImageTranslate() {
			modeRow := ui.Row(c.Key("translate-mode")).Height(28).Gap(2).Shrink(0).AlignItems(ui.Center)
			if !brand.Glass() {
				modeRow.Padding(2).Radius(7).Background(t.Surface).Border(1, t.Border.Alpha(.75))
			}
			modeRow.Children(func() {
				for _, opt := range []struct {
					key   string
					label string
					mode  int
				}{{"tr-mode-text", "双栏文本", translateModeText}, {"tr-mode-img", "译图预览", translateModeImage}} {
					on := v.imgTr.mode == opt.mode
					b := ui.Toggle(c.Key(opt.key), &on, opt.label).Height(22).Padding(0, 8).Radius(5).FontSize(11).
						Border(0, ui.Transparent).Shrink(0)
					if on {
						b.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.18))
					} else if b.Hovered() {
						b.Background(t.SurfaceHover)
					} else {
						b.Background(ui.Transparent).TextColor(t.TextMuted)
					}
					if b.Changed() && opt.mode != v.imgTr.mode {
						v.imgTr.mode = opt.mode
						if opt.mode == translateModeImage && !v.imgTr.running &&
							(v.imgTr.pixels == nil || v.imgTr.target != v.target || v.imgTr.provider != v.provider) {
							v.startImageTranslate()
						}
					}
				}
			})
		}
		status := "由 " + v.provider + " 翻译"
		if v.imgTr.mode == translateModeImage {
			switch {
			case v.running:
				status = "等待识别完成…"
			case v.imgTr.running:
				if v.imgTr.blocksTotal > 0 {
					status = fmt.Sprintf("正在原位翻译 %d / %d 区块…", v.imgTr.blocksDone, v.imgTr.blocksTotal)
				} else {
					status = "正在生成译图…"
				}
			case v.imgTr.err != "":
				status = v.imgTr.hint
			case v.imgTr.showOriginal:
				status = "当前显示原图"
			case v.imgTr.pixels != nil:
				status = "原图覆盖译图已就绪"
			}
		} else {
			switch {
			case v.running:
				status = "等待识别完成…"
			case v.tr.running:
				status = "正在翻译…"
			case v.tr.err != "":
				status = v.tr.hint
			case v.tr.canceled:
				status = "已取消翻译"
			case v.tr.source != "" && v.tr.source != v.text:
				status = "原文已修改，可重新翻译"
			}
		}
		color := t.TextMuted
		if (v.imgTr.mode == translateModeImage && v.imgTr.err != "" && !v.imgTr.running) ||
			(v.imgTr.mode == translateModeText && v.tr.err != "" && !v.tr.running) {
			color = t.Danger
		}
		ui.Text(c, status).FontSize(12).TextColor(color).MaxLines(2).Grow(1).MinWidth(0).Selectable()
		if v.imgTr.mode == translateModeImage {
			if v.imgTr.running {
				if ui.Button(c.Key("imgtr-cancel"), "取消").Clicked() {
					v.cancelImageTranslation()
				}
			} else if ui.Button(c.Key("imgtr-again"), "重新生成").Disabled(v.running || !v.canImageTranslate()).Clicked() {
				v.startImageTranslate()
			}
		} else if v.tr.running {
			if ui.Button(c.Key("translate-cancel"), "取消翻译").Clicked() {
				v.cancelTranslation()
			}
		} else if ui.Button(c.Key("translate-again"), "重新翻译").Disabled(v.running || strings.TrimSpace(v.text) == "").Clicked() {
			v.startTranslate()
		}
	})
	if v.imgTr.mode == translateModeImage {
		v.imageTranslationBody(c)
		return
	}
	if v.tr.err != "" && !v.tr.running {
		ui.Row(c).Wrap().Gap(8).Children(func() {
			if ui.Button(c.Key("translate-recover"), v.tr.action).Clicked() && v.openSettings != nil {
				v.openSettings()
			}
			label := "查看错误详情"
			if v.tr.details {
				label = "收起错误详情"
			}
			if ui.Button(c.Key("translate-details"), label).Clicked() {
				v.tr.details = !v.tr.details
			}
			if v.tr.details && ui.Button(c.Key("translate-copy-error"), "复制错误详情").Clicked() {
				v.copy(c, v.tr.err)
			}
		})
		if v.tr.details {
			ui.Text(c, v.tr.err).FontSize(12).MaxLines(4).Tooltip(v.tr.err).Selectable()
		}
	}
	w, height := c.Size()
	compactPanes := w < 560 && height < 460
	pane := func(key, caption, text, empty string) {
		box := ui.Column(c.Key(key)).MinWidth(0).Padding(10).Gap(6).Radius(10)
		brand.ApplyGlassCard(c, box, t.Surface, t.Border)
		if compactPanes {
			box.Height(130).Shrink(0).FillWidth()
		} else {
			box.Grow(1).Basis(0).MinHeight(60).FillHeight()
		}
		box.Children(func() {
			previousSource := key == "translate-result" && v.tr.text != "" && v.tr.resultSource != v.text
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				heading := ui.Text(c, caption).FontSize(11).FontWeight(600).TextColor(t.TextMuted).Grow(1).MinWidth(0).MaxLines(2)
				if key == "translate-result" {
					heading.Tooltip(v.tr.resultSource)
				}
				if previousSource {
					label := "查看对应原文"
					if v.tr.showSource {
						label = "收起对应原文"
					}
					if ui.Button(c.Key("translate-result-source"), label).Height(24).FontSize(12).Padding(0, 6).Shrink(0).Clicked() {
						v.tr.showSource = !v.tr.showSource
					}
				}
			})
			ui.Scroll(c.Key(key + "-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				if previousSource && v.tr.showSource {
					ui.Text(c, v.tr.resultSource).FontSize(12).Selectable().FillWidth()
					ui.Box(c).Height(1).Margin(6, 0).FillWidth().Background(t.Border)
				}
				if text == "" {
					ui.Text(c, empty).FontSize(13).TextColor(t.TextMuted)
				} else {
					ui.Text(c, text).FontSize(14).LineHeight(1.6).Selectable().FillWidth()
				}
			})
		})
	}
	var body ui.Element
	if compactPanes {
		body = ui.Scroll(c.Key("translation")).Grow(1).MinHeight(0).FillWidth().Gap(10)
	} else if w < 560 {
		body = ui.Column(c.Key("translation")).Grow(1).MinHeight(0).FillWidth().Gap(10).AlignItems(ui.Stretch)
	} else {
		body = ui.Row(c.Key("translation")).Grow(1).MinHeight(0).FillWidth().Gap(10).AlignItems(ui.Stretch)
	}
	body.Children(func() {
		if !compactPanes {
			pane("translate-source", "原文", v.text, "识别出的文字会出现在这里")
		}
		caption := "译文"
		if v.tr.text != "" {
			if v.tr.running || v.tr.err != "" || v.tr.canceled || v.tr.resultSource != v.text {
				caption = "上次译文"
			}
			if lang := translate.TargetLabel(v.tr.resultTarget); lang != "" {
				caption += " · " + lang
			}
			if v.tr.resultSource != v.text {
				caption += " · 原文已修改"
			}
		}
		pane("translate-result", caption, v.tr.text, "译文会出现在这里")
		if compactPanes {
			pane("translate-source", "原文", v.text, "识别出的文字会出现在这里")
		}
	})
}

func (v *ocrWindow) imageTranslationBody(c *ui.Context) {
	t := c.Theme()
	if v.imgTr.err != "" && !v.imgTr.running {
		ui.Row(c).Wrap().Gap(8).Children(func() {
			if v.imgTr.action != "" && ui.Button(c.Key("imgtr-recover"), v.imgTr.action).Clicked() && v.openSettings != nil {
				v.openSettings()
			}
			if ui.Button(c.Key("imgtr-retry"), "重试").Clicked() {
				v.startImageTranslate()
			}
		})
	}
	card := ui.Box(c.Key("imgtr-preview-card")).Grow(1).MinHeight(120).FillWidth().Padding(8).Radius(12)
	brand.ApplyGlassCard(c, card, t.Surface, t.Border)
	card.Children(func() {
		if v.srcPixels != nil && v.srcBitmap == nil {
			v.srcBitmap = ui.NewBitmap(render.Preview(v.srcPixels, 2048))
		}
		bm := v.imgTr.bitmap
		px := v.imgTr.pixels
		if v.imgTr.showOriginal || bm == nil {
			bm = v.srcBitmap
			px = v.srcPixels
		}
		if bm == nil || px == nil {
			ui.Column(c).Fill().Justify(ui.Center).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Text(c, "译图预览不可用").FontSize(14).TextColor(t.TextMuted)
			})
			return
		}
		imgW, imgH := float32(px.Bounds().Dx()), float32(px.Bounds().Dy())
		ui.Box(c.Key("imgtr-canvas")).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 2 || r.H <= 2 || imgW <= 0 || imgH <= 0 {
				return
			}
			scale := min(r.W/imgW, r.H/imgH)
			dw, dh := imgW*scale, imgH*scale
			dst := ui.Rect{
				X: r.X + (r.W-dw)/2,
				Y: r.Y + (r.H-dh)/2,
				W: dw,
				H: dh,
			}
			p.Clip(dst, 8, func() {
				p.Image(bm, dst, ui.FillBox)
			})
			p.Stroke(dst, t.Border.Alpha(.7), 8, 1)
		})
	})
}
