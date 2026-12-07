package desktop

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/translate"
)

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
		previous.TranslateTarget != next.TranslateTarget
	if changed {
		v.resetTranslation()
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

var targetLabels = []string{"自动", "译成中文", "译成英文"}
var targetValues = []string{translate.Auto, translate.Chinese, translate.English}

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
			v.startTranslate()
		}
		status := "由 " + v.provider + " 翻译"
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
		color := t.TextMuted
		if v.tr.err != "" && !v.tr.running {
			color = t.Danger
		}
		ui.Text(c, status).FontSize(12).TextColor(color).MaxLines(2).Grow(1).MinWidth(0).Selectable()
		if v.tr.running {
			if ui.Button(c.Key("translate-cancel"), "取消翻译").Clicked() {
				v.cancelTranslation()
			}
		} else if ui.Button(c.Key("translate-again"), "重新翻译").Disabled(v.running || strings.TrimSpace(v.text) == "").Clicked() {
			v.startTranslate()
		}
	})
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
			if v.tr.resultTarget == translate.Chinese {
				caption += " · 中文"
			} else if v.tr.resultTarget == translate.English {
				caption += " · 英文"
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
