package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/translate"
)

func (v *settingsWindow) offlineModels(c *ui.Context) {
	t := c.Theme()
	if v.models == nil {
		v.models = map[string]*modelState{}
		for _, m := range translate.Models {
			v.models[m.Direction] = &modelState{}
		}
		v.app.worker(func() {
			root, err := modelsRoot()
			installed := map[string]bool{}
			for _, m := range translate.Models {
				installed[m.Direction] = err == nil && translate.Installed(root, m)
			}
			v.later(func() {
				for direction, ok := range installed {
					v.models[direction].installed = ok
				}
			})
		})
	}
	ui.Text(c, "在本机翻译，不联网。可选择轻量中英/多语言模型，或下载/导入高质量本地 GGUF 大模型。").FontSize(12).TextColor(t.TextMuted).MaxLines(3)
	ui.Row(c.Key("offline-tier-row")).Gap(6).AlignItems(ui.Center).Children(func() {
		tier := v.draft.TranslateOfflineTier
		if tier != translate.OfflineTierLLM {
			tier = translate.OfflineTierLight
		}
		for _, opt := range []struct {
			key, label, value string
		}{
			{"tier-light", "轻量模型（OPUS-MT / NLLB）", translate.OfflineTierLight},
			{"tier-llm", "高质量本地大模型（GGUF）", translate.OfflineTierLLM},
		} {
			on := tier == opt.value
			b := ui.Toggle(c.Key(opt.key), &on, opt.label).Height(28).Padding(0, 10).Radius(7).FontSize(12).Border(1, t.Border)
			if on {
				b.Background(brand.Soft(c)).TextColor(brand.Ink(c)).Border(1, brand.Ink(c).Alpha(.22))
			} else if b.Hovered() {
				b.Background(t.SurfaceHover)
			} else {
				b.Background(t.Background).TextColor(t.TextMuted)
			}
			if b.Changed() && opt.value != tier {
				v.draft.TranslateOfflineTier = opt.value
				v.trResult = ""
				delete(v.fieldErrors, "offlineModel")
			}
		}
	})
	if v.draft.TranslateOfflineTier == translate.OfflineTierLLM {
		v.localLLMModels(c)
		return
	}
	ui.Column(c.Key("offline-models")).FillWidth().Gap(6).Padding(10).Radius(8).Background(t.Background).Border(1, t.Border).Children(func() {
		for _, m := range translate.Models {
			state := v.models[m.Direction]
			ui.Row(c.Key("model-" + m.Direction)).FillWidth().Gap(10).AlignItems(ui.Center).MinHeight(32).Children(func() {
				ui.Text(c, m.Label).FontWeight(600).Width(56)
				status := fmt.Sprintf("约 %d MB · 未下载", m.Size()>>20)
				color := t.TextMuted
				switch {
				case state.downloading:
					status = fmt.Sprintf("下载中 %d%%", state.percent)
				case state.installed:
					status = fmt.Sprintf("约 %d MB · 已安装", m.Size()>>20)
				case state.err != "":
					status, color = state.err, t.Danger
				}
				ui.Text(c, status).FontSize(12).TextColor(color).MaxLines(2).Grow(1).MinWidth(0).Selectable()
				switch {
				case state.downloading:
					ui.Progress(c, float64(state.percent)/100).Width(90)
					if ui.Button(c.Key("model-cancel-"+m.Direction), "取消").Clicked() && state.cancel != nil {
						state.cancel()
					}
				case state.installed:
					if ui.Button(c.Key("model-remove-"+m.Direction), "删除").Clicked() {
						v.removeModel(m)
					}
				default:
					if ui.Button(c.Key("model-download-"+m.Direction), "下载").Clicked() {
						v.downloadModel(m)
					}
				}
			})
		}
		ui.Box(c).Height(1).FillWidth().Background(t.Border)
		ui.Row(c.Key("offline-tier-ollama")).FillWidth().Gap(10).AlignItems(ui.Center).MinHeight(30).Children(func() {
			ui.Text(c, "高质量多语言").FontWeight(600).Width(84)
			ui.Text(c, "支持本机 Ollama / LM Studio（免密钥，支持中英日韩法德西俄）").FontSize(12).TextColor(t.TextMuted).MaxLines(2).Grow(1).MinWidth(0)
			if ui.Button(c.Key("switch-local-ollama"), "使用本机 Ollama").Height(26).FontSize(12).Padding(0, 10).Disabled(v.saving).Clicked() {
				v.draft.TranslateProvider = string(translate.OpenAI)
				v.trID, v.trKey, v.trResult = "", "", ""
				v.fieldErrors = nil
				v.applyLocalOpenAIPreset("http://127.0.0.1:11434/v1")
			}
		})
	})
}

// downloadModels runs model downloads; tests replace it.
var downloadModel = func(ctx context.Context, m translate.Model, progress func(done, total int64)) error {
	root, err := modelsRoot()
	if err != nil {
		return err
	}
	return translate.Download(ctx, nil, root, m, progress)
}

var downloadLocalLLM = func(ctx context.Context, m translate.LocalLLMModel, useMirror bool, progress func(done, total int64)) (string, error) {
	root, err := modelsRoot()
	if err != nil {
		return "", err
	}
	return translate.DownloadLocalLLM(ctx, nil, root, m, useMirror, progress)
}

func (v *settingsWindow) localLLMModels(c *ui.Context) {
	t := c.Theme()
	if v.llmModels == nil {
		v.llmModels = map[string]*modelState{}
		for _, m := range translate.LocalLLMModels {
			v.llmModels[m.ID] = &modelState{}
		}
		v.app.worker(func() {
			root, err := modelsRoot()
			installed := map[string]bool{}
			var firstInstalled string
			for _, m := range translate.LocalLLMModels {
				p := translate.LocalLLMPath(root, m)
				ok := err == nil && translate.VerifiedLocalLLM(root, m)
				installed[m.ID] = ok
				if ok && firstInstalled == "" {
					firstInstalled = p
				}
			}
			bin, binErr := translate.FindLocalLLMRuntime(root)
			v.later(func() {
				for id, ok := range installed {
					v.llmModels[id].installed = ok
				}
				if v.draft.TranslateLocalGGUF == "" && firstInstalled != "" {
					v.draft.TranslateLocalGGUF = firstInstalled
				}
				v.llmRuntimeCheck = true
				v.llmRuntimePath = bin
				if binErr != nil {
					v.llmRuntimeErr = binErr.Error()
				} else {
					v.llmRuntimeErr = ""
				}
			})
		})
	}
	ui.Column(c.Key("local-llm-box")).FillWidth().Gap(8).Padding(10).Radius(8).Background(t.Background).Border(1, t.Border).Children(func() {
		if v.llmRuntimeCheck {
			if v.llmRuntimeErr != "" {
				ui.Text(c, "提示："+v.llmRuntimeErr).FontSize(11).TextColor(t.Danger).MaxLines(2).Selectable()
			} else {
				ui.Text(c, "本地推理引擎就绪："+filepath.Base(v.llmRuntimePath)).FontSize(11).TextColor(brand.Success(t.Dark)).MaxLines(1)
			}
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Checkbox(c.Key("llm-use-mirror"), &v.llmUseMirror, "使用国内镜像（hf-mirror.com）加速下载")
		})
		for _, m := range translate.LocalLLMModels {
			state := v.llmModels[m.ID]
			ui.Row(c.Key("llm-" + m.ID)).FillWidth().Gap(8).AlignItems(ui.Center).MinHeight(32).Children(func() {
				ui.Text(c, m.Label).FontWeight(600).Width(168)
				status := fmt.Sprintf("约 %d MB · 未下载", (m.Size+500000)/1000000)
				color := t.TextMuted
				switch {
				case state.downloading:
					status = fmt.Sprintf("下载中 %d%%", state.percent)
				case state.installed:
					status = fmt.Sprintf("约 %d MB · 已下载", (m.Size+500000)/1000000)
					if root, err := modelsRoot(); err == nil && v.draft.TranslateLocalGGUF == translate.LocalLLMPath(root, m) {
						status = "当前使用中"
						color = brand.Success(t.Dark)
					}
				case state.err != "":
					status, color = state.err, t.Danger
				}
				ui.Text(c, status).FontSize(12).TextColor(color).MaxLines(2).Grow(1).MinWidth(0).Selectable()
				switch {
				case state.downloading:
					ui.Progress(c, float64(state.percent)/100).Width(80)
					if ui.Button(c.Key("llm-cancel-"+m.ID), "取消").Clicked() && state.cancel != nil {
						state.cancel()
					}
				case state.installed:
					if ui.Button(c.Key("llm-use-"+m.ID), "使用").Clicked() {
						if root, err := modelsRoot(); err == nil {
							v.draft.TranslateLocalGGUF = translate.LocalLLMPath(root, m)
							delete(v.fieldErrors, "offlineModel")
						}
					}
					if ui.Button(c.Key("llm-remove-"+m.ID), "删除").Clicked() {
						v.removeLocalLLM(m)
					}
				default:
					if ui.Button(c.Key("llm-download-"+m.ID), "下载").Clicked() {
						v.downloadLocalLLMModel(m)
					}
				}
			})
		}
		ui.Box(c).Height(1).FillWidth().Background(t.Border)
		ui.Row(c.Key("llm-custom-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			current := "未选择本地 .gguf 模型"
			if v.draft.TranslateLocalGGUF != "" {
				current = "当前模型：" + filepath.Base(v.draft.TranslateLocalGGUF)
			}
			ui.Text(c, current).FontSize(12).TextColor(t.TextMuted).MaxLines(1).Grow(1).MinWidth(0).Tooltip(v.draft.TranslateLocalGGUF)
			if ui.Button(c.Key("llm-pick-file"), "选择本地 .gguf…").Height(26).FontSize(12).Padding(0, 10).Disabled(v.saving).Clicked() {
				v.pickLocalGGUF()
			}
			if ui.Button(c.Key("llm-switch-ollama"), "改用 Ollama").Height(26).FontSize(12).Padding(0, 10).Disabled(v.saving).Clicked() {
				v.draft.TranslateProvider = string(translate.OpenAI)
				v.trID, v.trKey, v.trResult = "", "", ""
				v.fieldErrors = nil
				v.applyLocalOpenAIPreset("http://127.0.0.1:11434/v1")
			}
		})
	})
}

func (v *settingsWindow) downloadLocalLLMModel(m translate.LocalLLMModel) {
	state := v.llmModels[m.ID]
	if state == nil || state.downloading {
		return
	}
	ctx, cancel := context.WithCancel(v.ctx)
	state.downloading, state.percent, state.cancel, state.err = true, 0, cancel, ""
	useMirror := v.llmUseMirror
	v.app.worker(func() {
		defer cancel()
		path, err := downloadLocalLLM(ctx, m, useMirror, func(done, total int64) {
			pct := 0
			if total > 0 {
				pct = int(done * 100 / total)
			}
			v.later(func() {
				if state.downloading && pct != state.percent {
					state.percent = pct
				}
			})
		})
		v.later(func() {
			state.downloading, state.cancel = false, nil
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					state.err = err.Error()
				}
				return
			}
			state.installed = true
			v.draft.TranslateLocalGGUF = path
			delete(v.fieldErrors, "offlineModel")
		})
	})
}

func (v *settingsWindow) removeLocalLLM(m translate.LocalLLMModel) {
	state := v.llmModels[m.ID]
	if state == nil || state.downloading {
		return
	}
	v.app.worker(func() {
		root, err := modelsRoot()
		if err == nil {
			p := translate.LocalLLMPath(root, m)
			err = os.Remove(p)
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
			v.later(func() {
				if err != nil {
					state.err = err.Error()
					return
				}
				state.installed = false
				state.err = ""
				if v.draft.TranslateLocalGGUF == p {
					v.draft.TranslateLocalGGUF = ""
				}
			})
			return
		}
		v.later(func() { state.err = err.Error() })
	})
}

func (v *settingsWindow) pickLocalGGUF() {
	v.app.worker(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      v.win,
			Title:       "选择本地 GGUF 模型文件",
			ButtonLabel: "选择",
			Filters:     []mygo.FileFilter{{Name: "GGUF 模型", Extensions: []string{"gguf"}}},
		})
		v.later(func() {
			if err != nil || len(paths) == 0 {
				return
			}
			v.draft.TranslateLocalGGUF = paths[0]
			delete(v.fieldErrors, "offlineModel")
		})
	})
}

func (v *settingsWindow) downloadModel(m translate.Model) {
	state := v.models[m.Direction]
	ctx, cancel := context.WithCancel(v.ctx)
	state.downloading, state.percent, state.cancel, state.err = true, 0, cancel, ""
	v.app.worker(func() {
		shown := -1
		err := downloadModel(ctx, m, func(done, total int64) {
			// Only whole percents reach the window.
			if percent := int(done * 100 / max(1, total)); percent != shown {
				shown = percent
				v.later(func() { state.percent = percent })
			}
		})
		cancel()
		v.later(func() {
			state.downloading, state.cancel = false, nil
			switch {
			case err == nil:
				state.installed = true
				delete(v.fieldErrors, "offlineModel")
			case errors.Is(err, context.Canceled):
				state.err = ""
			default:
				state.err = err.Error()
			}
		})
	})
}

func (v *settingsWindow) removeModel(m translate.Model) {
	state := v.models[m.Direction]
	v.app.worker(func() {
		root, err := modelsRoot()
		if err == nil {
			err = translate.RemoveContext(v.ctx, root, m)
		}
		v.later(func() {
			if err != nil {
				state.err = "删除失败：" + err.Error()
				return
			}
			state.installed = false
		})
	})
}
