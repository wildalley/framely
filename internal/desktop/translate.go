package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/ocr"
	"github.com/wildalley/framely/internal/translate"
	"github.com/wildalley/framely/internal/translationurl"
)

type translationSetupError struct {
	message string
	model   bool
	field   string
}

func (e *translationSetupError) Error() string { return e.message }

func translationRecovery(err error) (string, string) {
	var setup *translationSetupError
	switch {
	case errors.As(err, &setup):
		if setup.model {
			return setup.message, "下载离线模型"
		}
		return setup.message, "设置翻译服务"
	case errors.Is(err, translate.ErrNotConfigured):
		return "请先设置翻译服务和密钥，或选择离线模型。", "设置翻译服务"
	case errors.Is(err, context.DeadlineExceeded):
		return "翻译超时，请重试或检查服务设置。", "设置翻译服务"
	default:
		return "翻译未完成，请重试或检查服务设置。", "设置翻译服务"
	}
}

func (s *application) showTranslationSettings() {
	s.showSettings("")
	if s.settings != nil {
		s.settings.tab = 4
		s.settings.win.Invalidate()
	}
}

// secrets keeps translation keys under the product's name, the same for a
// development run and the installed app.
var secrets = mygo.Secrets.Service(brand.Name)

// credentials are one provider's ID and key, kept together as one secret.
type credentials struct {
	ID  string `json:"id,omitempty"`
	Key string `json:"key"`
}

func secretName(p translate.Provider) string { return "translate." + string(p) }

// loadCredentials reads a provider's keys. It may block while the system
// unlocks its credential store: call it off the main thread.
var loadCredentials = func(p translate.Provider) (credentials, error) {
	data, err := secrets.Get(secretName(p))
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return credentials{}, nil
	}
	if err != nil {
		return credentials{}, err
	}
	var c credentials
	if err := json.Unmarshal(data, &c); err != nil {
		return credentials{}, errors.New("保存的翻译密钥已损坏，请重新填写")
	}
	return c, nil
}

// saveCredentials stores a provider's keys, or deletes them when both are
// empty. It may block: call it off the main thread.
var saveCredentials = func(p translate.Provider, c credentials) error {
	c.ID, c.Key = strings.TrimSpace(c.ID), strings.TrimSpace(c.Key)
	if c.ID == "" && c.Key == "" {
		if err := secrets.Delete(secretName(p)); err != nil && !errors.Is(err, mygo.ErrSecretNotFound) {
			return err
		}
		return nil
	}
	data, _ := json.Marshal(c)
	if err := secrets.Set(secretName(p), data); err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return errors.New("系统没有可用的密钥存储（如 GNOME Keyring、KWallet），无法保存翻译密钥")
		}
		return err
	}
	return nil
}

// translateWith translates text with the service in cfg. Call it off the
// main thread: it reads the credential store and waits on the network.
func translateWith(ctx context.Context, cfg config.Config, text, target string) (translate.Result, error) {
	return translateConfigured(ctx, cfg, text, target, credentials{})
}

// translateConfigured is shared by document translations and the settings
// sample. Entered credentials override stored fields only when nonblank;
// offline translation never opens the system credential store.
func translateConfigured(ctx context.Context, cfg config.Config, text, target string, entered credentials) (translate.Result, error) {
	p := translate.Provider(cfg.TranslateProvider)
	if p == translate.None {
		return translate.Result{}, translate.ErrNotConfigured
	}
	if p == translate.OpenAI {
		if cfg.TranslateBaseURL != "" {
			if err := translationurl.Validate(cfg.TranslateBaseURL); err != nil {
				return translate.Result{}, &translationSetupError{message: err.Error(), field: "translateBaseURL"}
			}
		}
		if strings.TrimSpace(cfg.TranslateModel) == "" {
			return translate.Result{}, &translationSetupError{message: "请在翻译设置中填写模型名称。", field: "translateModel"}
		}
	}
	var c credentials
	if p != translate.Offline {
		var err error
		c, err = loadCredentials(p)
		if err != nil {
			return translate.Result{}, err
		}
		if strings.TrimSpace(entered.ID) != "" {
			c.ID = entered.ID
		}
		if strings.TrimSpace(entered.Key) != "" {
			c.Key = entered.Key
		}
	}
	if p == translate.Offline && cfg.TranslateOfflineTier == translate.OfflineTierLLM {
		return translateLocalGGUF(ctx, cfg.TranslateLocalGGUF, text, target)
	}
	return translate.Translate(ctx, translate.Options{
		Provider: p, ID: c.ID, Key: c.Key, BaseURL: cfg.TranslateBaseURL, Model: cfg.TranslateModel, Target: target,
		Offline: translateOffline,
	}, text)
}

// modelsRoot is where downloaded translation models are kept: the user's
// data folder, not the cache, which cleaners empty.
func modelsRoot() (string, error) {
	if runtime.GOOS == "linux" {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			data = filepath.Join(home, ".local", "share")
		}
		return filepath.Join(data, brand.Name, "models"), nil
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "models"), nil
}

// translateOffline runs a downloaded model through the text worker.
var translateOffline = func(ctx context.Context, direction string, lines []string) ([]string, error) {
	root, err := modelsRoot()
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(direction, "nllb:") {
		if translate.InstalledMultilingual(root) {
			return ocr.Translate(ctx, filepath.Join(root, translate.MultilingualDir), direction, lines)
		}
		return nil, &translationSetupError{
			message: "中英以外的离线翻译需要安装多语言模型（nllb-200），或切换至本机 Ollama / 在线翻译服务。",
			model:   true,
			field:   "offlineModel",
		}
	}
	for _, m := range translate.Models {
		if m.Direction != direction {
			continue
		}
		if translate.Installed(root, m) {
			return ocr.Translate(ctx, filepath.Join(root, direction), direction, lines)
		}
		if translate.InstalledMultilingual(root) {
			tgt := translate.Chinese
			if direction == "zh-en" {
				tgt = translate.English
			}
			return ocr.Translate(ctx, filepath.Join(root, translate.MultilingualDir), "nllb:"+tgt, lines)
		}
		return nil, &translationSetupError{message: fmt.Sprintf("请先下载「%s」离线模型。", m.Label), model: true, field: "offlineModel"}
	}
	return nil, fmt.Errorf("没有 %s 离线模型", direction)
}

// translateOfflineBatch translates multiple text blocks in a single offline
// worker invocation so the ONNX model is loaded once instead of once per block.
func translateOfflineBatch(ctx context.Context, texts []string, target string) ([]string, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	if target == translate.Auto {
		target = translate.Detect(strings.Join(texts, "\n"))
	}
	var direction string
	if m, ok := translate.ModelFor(target); ok {
		direction = m.Direction
	} else if translate.TargetLabel(target) != "" {
		direction = "nllb:" + target
	} else {
		return nil, translate.ErrNotConfigured
	}
	type span struct{ start, end int }
	spans := make([]span, len(texts))
	var allLines []string
	for i, text := range texts {
		norm := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
		if norm == "" {
			spans[i] = span{len(allLines), len(allLines)}
			continue
		}
		lines := strings.Split(norm, "\n")
		spans[i] = span{len(allLines), len(allLines) + len(lines)}
		allLines = append(allLines, lines...)
	}
	if len(allLines) == 0 {
		return make([]string, len(texts)), nil
	}
	translated, err := translateOffline(ctx, direction, allLines)
	if err != nil {
		return nil, err
	}
	if len(translated) != len(allLines) {
		return nil, errors.New("离线翻译结果行数不符")
	}
	out := make([]string, len(texts))
	for i, sp := range spans {
		if sp.end > sp.start {
			out[i] = strings.TrimSpace(strings.Join(translated[sp.start:sp.end], "\n"))
		}
	}
	return out, nil
}

// translateLocalGGUF runs a downloaded or imported local GGUF model via
// framely-llm / llama-cli. Tests may replace this hook.
var translateLocalGGUF = func(ctx context.Context, modelPath, text, target string) (translate.Result, error) {
	bin, err := localRuntime(modelPath)
	if err != nil {
		return translate.Result{}, err
	}
	return translate.TranslateLocalGGUF(ctx, bin, modelPath, text, target)
}

func localRuntime(modelPath string) (string, error) {
	if strings.TrimSpace(modelPath) == "" || !translate.LocalLLMInstalled(modelPath) {
		return "", &translationSetupError{
			message: "请先下载或选择本地 GGUF 大模型文件。",
			model:   true,
			field:   "offlineModel",
		}
	}
	root, err := modelsRoot()
	if err != nil {
		return "", err
	}
	for _, m := range translate.LocalLLMModels {
		if filepath.Clean(modelPath) == translate.LocalLLMPath(root, m) && !translate.VerifiedLocalLLM(root, m) {
			return "", &translationSetupError{message: "预置模型校验失败，请重新下载。", model: true, field: "offlineModel"}
		}
	}
	bin, err := translate.FindLocalLLMRuntime(root)
	if err != nil {
		return "", &translationSetupError{
			message: err.Error(),
			model:   true,
			field:   "offlineModel",
		}
	}
	return bin, nil

}

// storeCredentials merges what was typed into the stored keys: a blank
// field keeps what is stored. Call it off the main thread.
func storeCredentials(p translate.Provider, id, key string) error {
	c, err := loadCredentials(p)
	if err != nil {
		return err
	}
	if strings.TrimSpace(id) != "" {
		c.ID = id
	}
	if strings.TrimSpace(key) != "" {
		c.Key = key
	}
	return saveCredentials(p, c)
}

var providerLabels = func() []string {
	labels := []string{translate.None.Label()}
	for _, p := range translate.Providers {
		labels = append(labels, p.Label())
	}
	return labels
}()

func providerOf(label string) translate.Provider {
	for _, p := range translate.Providers {
		if p.Label() == label {
			return p
		}
	}
	return translate.None
}

// translateSettings chooses the service and takes its keys. Keys go to the
// system credential store on save and are never shown again.
func (v *settingsWindow) translateSettings(c *ui.Context) {
	t := c.Theme()
	provider := translate.Provider(v.draft.TranslateProvider)
	if v.trStored == nil {
		v.trStored = map[string]bool{}
		v.app.worker(func() {
			stored := map[string]bool{}
			for _, p := range translate.Providers {
				if creds, err := loadCredentials(p); err == nil && creds.Key != "" {
					stored[string(p)] = true
				}
			}
			v.later(func() { v.trStored = stored })
		})
	}
	sectionHeading(c, "翻译服务", "取字后可翻译识别出的文字。仅在你打开「翻译」或点「重新翻译」时发送文字，从不发送图片；密钥保存在系统密钥库。")
	field := func(label string, children func()) {
		ui.Column(c).Gap(4).FillWidth().Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(500)
			children()
		})
	}
	settingCard(c, func() {
		field("翻译服务", func() {
			choice := provider.Label()
			if ui.Select(c.Key("translate-provider"), &choice, providerLabels).Label("选择翻译服务").Width(240).Disabled(v.saving).Changed() {
				v.draft.TranslateProvider = string(providerOf(choice))
				v.trID, v.trKey, v.trResult = "", "", ""
				v.fieldErrors = nil
			}
		})
		if provider == translate.None {
			return
		}
		if provider == translate.Offline {
			v.offlineModels(c)
			v.fieldError(c, "offlineModel")
		}
		if provider.NeedsID() {
			label := "App ID"
			if provider == translate.Tencent {
				label = "SecretId"
			}
			field(label, func() {
				placeholder := "填写 " + label
				if v.trStored[string(provider)] {
					placeholder = "已保存，留空不修改"
				}
				if ui.TextInput(c.Key("translate-id"), &v.trID).Label(label).Placeholder(placeholder).FillWidth().Disabled(v.saving).Invalid(v.fieldErrors["translateID"] != "").Changed() {
					delete(v.fieldErrors, "translateID")
				}
				v.fieldError(c, "translateID")
			})
		}
		if provider != translate.Offline {
			v.keyField(c, provider, field)
		}
		if provider == translate.OpenAI {
			field("快捷预设（本机高质量离线大模型，免密钥）", func() {
				ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					if ui.Button(c.Key("preset-ollama"), "Ollama 本机").Height(26).FontSize(12).Padding(0, 10).Disabled(v.saving || v.trModelsLoading).Clicked() {
						v.applyLocalOpenAIPreset("http://127.0.0.1:11434/v1")
					}
					if ui.Button(c.Key("preset-lmstudio"), "LM Studio 本机").Height(26).FontSize(12).Padding(0, 10).Disabled(v.saving || v.trModelsLoading).Clicked() {
						v.applyLocalOpenAIPreset("http://127.0.0.1:1234/v1")
					}
					probeLabel := "探测可用模型"
					if v.trModelsLoading {
						probeLabel = "探测中…"
					}
					if ui.Button(c.Key("probe-openai-models"), probeLabel).Height(26).FontSize(12).Padding(0, 10).Disabled(v.saving || v.trModelsLoading).Clicked() {
						v.probeOpenAIModels()
					}
				})
				if v.trModelsNote != "" {
					noteColor := t.TextMuted
					if strings.HasPrefix(v.trModelsNote, "探测失败：") {
						noteColor = t.Danger
					}
					ui.Text(c, v.trModelsNote).FontSize(11).TextColor(noteColor).MaxLines(2)
				}
			})
			field("接口地址", func() {
				if ui.TextInput(c.Key("translate-base"), &v.draft.TranslateBaseURL).Label("接口地址").Placeholder("https://api.openai.com/v1 或 http://127.0.0.1:11434/v1").FillWidth().Disabled(v.saving).Invalid(v.fieldErrors["translateBaseURL"] != "").Changed() {
					delete(v.fieldErrors, "translateBaseURL")
					v.trModels = nil
					v.trModelsNote = ""
				}
				v.fieldError(c, "translateBaseURL")
			})
			field("模型", func() {
				if len(v.trModels) > 0 {
					picked := v.draft.TranslateModel
					if picked == "" {
						picked = v.trModels[0]
					}
					if ui.Select(c.Key("translate-model-pick"), &picked, v.trModels).Label("选择已探测模型").Width(240).Disabled(v.saving).Changed() {
						v.draft.TranslateModel = picked
						delete(v.fieldErrors, "translateModel")
					}
				}
				if ui.TextInput(c.Key("translate-model"), &v.draft.TranslateModel).Label("模型").Placeholder("例如 qwen2.5:1.5b、gemma3:1b、gpt-4o-mini").FillWidth().Disabled(v.saving).Invalid(v.fieldErrors["translateModel"] != "").Changed() {
					delete(v.fieldErrors, "translateModel")
				}
				v.fieldError(c, "translateModel")
			})
		}
		field("默认翻译方向", func() {
			choice := targetLabels[0]
			for i, value := range targetValues {
				if value == v.draft.TranslateTarget {
					choice = targetLabels[i]
				}
			}
			if ui.Select(c.Key("translate-default-target"), &choice, targetLabels).Label("选择默认翻译方向").Width(160).Disabled(v.saving).Changed() {
				for i, label := range targetLabels {
					if label == choice {
						v.draft.TranslateTarget = targetValues[i]
					}
				}
			}
			ui.Text(c, "自动：中文译成英文，其他语言译成中文。").FontSize(12).TextColor(t.TextMuted)
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).FillWidth().Children(func() {
			label := "测试翻译"
			if v.trTesting {
				label = "测试中…"
			}
			if ui.Button(c.Key("translate-test"), label).Disabled(v.trTesting || v.saving).Clicked() {
				v.testTranslation()
			}
			resColor := t.TextMuted
			switch {
			case strings.HasPrefix(v.trResult, "可用："):
				resColor = brand.Success(t.Dark)
			case strings.HasPrefix(v.trResult, "失败："):
				resColor = t.Danger
			}
			ui.Text(c, v.trResult).FontSize(12).TextColor(resColor).MaxLines(3).Grow(1).MinWidth(0).Selectable()
		})
	})
}

// testTranslation translates a sample with what is typed, or with what is
// stored where a field is left blank, without saving anything.
func (v *settingsWindow) testTranslation() {
	if v.trTesting || v.saving {
		return
	}
	entered, cfg := credentials{ID: v.trID, Key: v.trKey}, v.draft
	v.trTesting, v.trResult = true, ""
	v.app.worker(func() {
		ctx, cancel := context.WithTimeout(v.ctx, 30*time.Second)
		defer cancel()
		result, err := translateConfigured(ctx, cfg, "Screenshots, pinned and translated.", translate.Chinese, entered)
		v.later(func() {
			v.trTesting = false
			if v.draft.TranslateProvider != cfg.TranslateProvider || v.draft.TranslateBaseURL != cfg.TranslateBaseURL || v.draft.TranslateModel != cfg.TranslateModel || v.trID != entered.ID || v.trKey != entered.Key {
				return
			}
			if err != nil {
				v.trResult = "失败：" + err.Error()
				if v.fieldErrors == nil {
					v.fieldErrors = map[string]string{}
				}
				var setup *translationSetupError
				if errors.As(err, &setup) {
					v.fieldErrors[setup.field] = setup.message
				}
				if errors.Is(err, translate.ErrNotConfigured) && !v.trStored[cfg.TranslateProvider] {
					if strings.TrimSpace(entered.Key) == "" {
						v.fieldErrors["translateKey"] = "请填写密钥，或选择无需密钥的离线模型。"
					}
					if translate.Provider(cfg.TranslateProvider).NeedsID() && strings.TrimSpace(entered.ID) == "" {
						v.fieldErrors["translateID"] = "请填写服务的 ID。"
					}
				}
				return
			}
			v.trResult = "可用：" + result.Text
		})
	})
}

func (v *settingsWindow) applyLocalOpenAIPreset(baseURL string) {
	v.draft.TranslateBaseURL = baseURL
	delete(v.fieldErrors, "translateBaseURL")
	delete(v.fieldErrors, "translateKey")
	v.trResult = ""
	v.probeOpenAIModels()
}

var listOpenAIModels = func(ctx context.Context, baseURL, key string) ([]string, error) {
	return translate.ListOpenAIModels(ctx, nil, baseURL, key)
}

func (v *settingsWindow) probeOpenAIModels() {
	if v.trModelsLoading || v.saving {
		return
	}
	baseURL := strings.TrimSpace(v.draft.TranslateBaseURL)
	enteredKey := strings.TrimSpace(v.trKey)
	v.trModelsLoading = true
	v.trModelsNote = ""
	v.app.worker(func() {
		ctx, cancel := context.WithTimeout(v.ctx, 8*time.Second)
		defer cancel()
		key := enteredKey
		if key == "" && !translationurl.IsLocal(baseURL) {
			if creds, err := loadCredentials(translate.OpenAI); err == nil {
				key = creds.Key
			}
		}
		models, err := listOpenAIModels(ctx, baseURL, key)
		v.later(func() {
			v.trModelsLoading = false
			if strings.TrimSpace(v.draft.TranslateBaseURL) != baseURL {
				return
			}
			if err != nil {
				v.trModels = nil
				v.trModelsNote = "探测失败：" + err.Error()
				return
			}
			v.trModels = models
			if strings.TrimSpace(v.draft.TranslateModel) == "" && len(models) > 0 {
				v.draft.TranslateModel = models[0]
				delete(v.fieldErrors, "translateModel")
			}
			v.trModelsNote = fmt.Sprintf("已发现 %d 个模型，可在下方直接选择。", len(models))
		})
	})
}

func (v *settingsWindow) keyField(c *ui.Context, provider translate.Provider, field func(string, func())) {
	keyLabel := map[translate.Provider]string{translate.DeepL: "API Key", translate.Baidu: "密钥", translate.Tencent: "SecretKey", translate.OpenAI: "API Key"}[provider]
	field(keyLabel, func() {
		placeholder := "粘贴" + keyLabel
		if provider == translate.OpenAI && translationurl.IsLocal(v.draft.TranslateBaseURL) {
			placeholder = "本机服务（如 Ollama / LM Studio）可留空"
		} else if v.trStored[string(provider)] {
			placeholder = "已保存，留空不修改"
		}
		if ui.TextInput(c.Key("translate-key"), &v.trKey).Password().Label(keyLabel).Placeholder(placeholder).FillWidth().Disabled(v.saving).Invalid(v.fieldErrors["translateKey"] != "").Changed() {
			delete(v.fieldErrors, "translateKey")
		}
		v.fieldError(c, "translateKey")
	})
}

// modelState is an offline model's place in settings: installed, or being
// downloaded with its progress, or the last error.
type modelState struct {
	installed   bool
	downloading bool
	percent     int
	cancel      context.CancelFunc
	err         string
}

// offlineModels lists the downloadable models with what can be done to
// each. Nothing downloads until the user clicks; closing settings cancels
// a download and keeps no partial file.
