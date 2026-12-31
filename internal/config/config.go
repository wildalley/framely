// Package config stores Framely settings and imports previous installations.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/wildalley/framely/internal/apppaths"
	"github.com/wildalley/framely/internal/shortcutkey"
	"github.com/wildalley/framely/internal/translationurl"
)

// DefaultShortcut is the global capture shortcut until the user records
// another: Win+Shift+S, as on Windows.
const DefaultShortcut = "Super+Shift+S"
const DefaultScrollShortcut = "Super+Shift+L"
const DefaultRecordShortcut = "Super+Shift+R"

// Config is the user's settings.
type Config struct {
	CaptureShortcut string `json:"captureShortcut"`
	ScrollShortcut  string `json:"scrollShortcut,omitempty"`
	RecordShortcut  string `json:"recordShortcut,omitempty"`
	// HideAfterCopy closes an unpinned image after copying. The JSON key stays
	// compatible with existing installations; closed images are not retained.
	HideAfterCopy   bool `json:"hideAfterCopy"`
	AutomaticScroll bool `json:"automaticScroll"`
	// RecordDir is where recordings and their GIFs are saved without asking;
	// empty means the system Videos folder's Framely subfolder.
	RecordDir string `json:"recordDir,omitempty"`
	// SaveDir is where quick-saved screenshots are written without a save dialog;
	// empty asks where to save each time.
	SaveDir string `json:"saveDir,omitempty"`
	// AskRecordPath shows a save dialog for every recording and GIF instead.
	AskRecordPath bool `json:"askRecordPath,omitempty"`
	// TranslateProvider is the translation service, empty for none. Its
	// keys are in the system credential store, never in this file.
	TranslateProvider string `json:"translateProvider,omitempty"`
	// TranslateTarget is "zh", "en" or empty to choose by the text.
	TranslateTarget string `json:"translateTarget,omitempty"`
	// TranslateBaseURL and TranslateModel set an OpenAI-compatible service.
	TranslateBaseURL string `json:"translateBaseURL,omitempty"`
	TranslateModel   string `json:"translateModel,omitempty"`
	// TranslateOfflineTier chooses the offline engine: ""/"light" (OPUS-MT /
	// NLLB-200) or "llm" (local GGUF model via framely-llm / llama-cli).
	TranslateOfflineTier string `json:"translateOfflineTier,omitempty"`
	// TranslateLocalGGUF is the absolute path to a downloaded or imported GGUF
	// model file used when TranslateOfflineTier == "llm".
	TranslateLocalGGUF string `json:"translateLocalGGUF,omitempty"`
	// Theme selects the UI color palette: "blue" (default) or "graphite".
	Theme string `json:"theme,omitempty"`
	// Appearance selects light/dark mode: "system" (default), "light", or "dark".
	Appearance string `json:"appearance,omitempty"`
	// GlassUI enables MyGo Liquid Glass surfaces and native window vibrancy.
	GlassUI bool `json:"glassUI,omitempty"`
	// DisableAutoUpdateCheck turns off the non-mandatory startup check against
	// GitHub Releases; manual checks in Settings remain available.
	DisableAutoUpdateCheck bool `json:"disableAutoUpdateCheck,omitempty"`
	// SkippedUpdateVersion suppresses passive update notifications for a
	// version the user explicitly chose to skip.
	SkippedUpdateVersion string `json:"skippedUpdateVersion,omitempty"`
	// Editor remembers last-used annotation tool styles and export defaults.
	Editor EditorPrefs `json:"editor,omitempty"`
}

// ToolStylePrefs stores persisted per-tool annotation defaults.
type ToolStylePrefs struct {
	Color        string  `json:"color,omitempty"`
	StrokeWidth  float64 `json:"strokeWidth,omitempty"`
	Opacity      float64 `json:"opacity,omitempty"`
	FontSize     float64 `json:"fontSize,omitempty"`
	CornerRatio  float64 `json:"cornerRatio,omitempty"`
	Blur         bool    `json:"blur,omitempty"`
	TextBackdrop bool    `json:"textBackdrop,omitempty"`
}

// ToolStylesPrefs stores persisted per-tool annotation defaults as a
// comparable value struct so Config remains directly comparable and race-free.
type ToolStylesPrefs struct {
	Rectangle     ToolStylePrefs `json:"rectangle,omitempty"`
	Ellipse       ToolStylePrefs `json:"ellipse,omitempty"`
	Arrow         ToolStylePrefs `json:"arrow,omitempty"`
	Pen           ToolStylePrefs `json:"pen,omitempty"`
	Highlighter   ToolStylePrefs `json:"highlighter,omitempty"`
	AreaHighlight ToolStylePrefs `json:"areaHighlight,omitempty"`
	Text          ToolStylePrefs `json:"text,omitempty"`
	Step          ToolStylePrefs `json:"step,omitempty"`
	Mosaic        ToolStylePrefs `json:"mosaic,omitempty"`
}

// Get returns the saved style for tool key, if any field was persisted.
func (t ToolStylesPrefs) Get(tool string) (ToolStylePrefs, bool) {
	var v ToolStylePrefs
	switch tool {
	case "rectangle":
		v = t.Rectangle
	case "ellipse":
		v = t.Ellipse
	case "arrow":
		v = t.Arrow
	case "pen":
		v = t.Pen
	case "highlighter":
		v = t.Highlighter
	case "area-highlight":
		v = t.AreaHighlight
	case "text":
		v = t.Text
	case "step":
		v = t.Step
	case "mosaic":
		v = t.Mosaic
	default:
		return ToolStylePrefs{}, false
	}
	return v, v != (ToolStylePrefs{})
}

// Set stores the style for tool key.
func (t *ToolStylesPrefs) Set(tool string, v ToolStylePrefs) {
	switch tool {
	case "rectangle":
		t.Rectangle = v
	case "ellipse":
		t.Ellipse = v
	case "arrow":
		t.Arrow = v
	case "pen":
		t.Pen = v
	case "highlighter":
		t.Highlighter = v
	case "area-highlight":
		t.AreaHighlight = v
	case "text":
		t.Text = v
	case "step":
		t.Step = v
	case "mosaic":
		t.Mosaic = v
	}
}

// EditorPrefs remembers last-used annotation styles and export preferences
// across screenshot windows.
type EditorPrefs struct {
	ToolStyles       ToolStylesPrefs `json:"toolStyles,omitempty"`
	ExportFormat     string          `json:"exportFormat,omitempty"`
	ExportQuality    float64         `json:"exportQuality,omitempty"`
	BeautifyPreset   string          `json:"beautifyPreset,omitempty"`
	BeautifyPad      int             `json:"beautifyPadding,omitempty"`
	BeautifyRadius   float64         `json:"beautifyRadius,omitempty"`
	BeautifyNoShadow bool            `json:"beautifyNoShadow,omitempty"`
}

const (
	ThemeBlue     = "blue"
	ThemeGraphite = "graphite"

	AppearanceSystem = "system"
	AppearanceLight  = "light"
	AppearanceDark   = "dark"
)

// NormalizeTheme returns a valid UI theme identifier, defaulting to ThemeBlue.
func NormalizeTheme(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case ThemeGraphite:
		return ThemeGraphite
	default:
		return ThemeBlue
	}
}

// NormalizeAppearance returns a valid appearance mode, defaulting to AppearanceSystem.
func NormalizeAppearance(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case AppearanceLight:
		return AppearanceLight
	case AppearanceDark:
		return AppearanceDark
	default:
		return AppearanceSystem
	}
}

// Default is the configuration of a first launch.
func Default() Config {
	return Config{CaptureShortcut: DefaultShortcut, AutomaticScroll: runtime.GOOS == "windows", Theme: ThemeBlue, Appearance: AppearanceSystem}
}

// Path is where the configuration is kept: ~/.config/framely/config.json
// on Linux, and the platform's configuration directory elsewhere.
func Path() (string, error) {
	return apppaths.ConfigFile("config.json")
}

// Load reads the configuration, or the default one when there is none or it
// cannot be read. A saved shortcut that is not valid falls back to the
// default, and repaired reports it so the caller can save the fix.
func Load() (c Config, repaired bool) {
	c = Default()
	path, err := Path()
	if err != nil {
		return c, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return c, false
	}
	if json.Unmarshal(data, &c) != nil {
		return Default(), false
	}
	if c.CaptureShortcut == "" {
		c.CaptureShortcut = DefaultShortcut
	}
	if ValidateShortcut(c.CaptureShortcut) != nil {
		c.CaptureShortcut = DefaultShortcut
		repaired = true
	}
	if c.RecordDir != "" && !filepath.IsAbs(c.RecordDir) {
		c.RecordDir = ""
		repaired = true
	}
	if c.SaveDir != "" && !filepath.IsAbs(c.SaveDir) {
		c.SaveDir = ""
		repaired = true
	}
	if c.TranslateLocalGGUF != "" && !filepath.IsAbs(c.TranslateLocalGGUF) {
		c.TranslateLocalGGUF = ""
		repaired = true
	}
	normalizedTheme := NormalizeTheme(c.Theme)
	if c.Theme != "" && c.Theme != normalizedTheme {
		repaired = true
	}
	c.Theme = normalizedTheme
	normalizedAppearance := NormalizeAppearance(c.Appearance)
	if c.Appearance != "" && c.Appearance != normalizedAppearance {
		repaired = true
	}
	c.Appearance = normalizedAppearance
	// Preserve an old endpoint for correction; never switch its credentials
	// to another service or discard unrelated shortcuts because of its URL.
	if c.validateShortcuts() != nil {
		c.ScrollShortcut = ""
		c.RecordShortcut = ""
		repaired = true
	}
	return c, repaired
}

func (c Config) Validate() error {
	if issues := c.ValidationErrors(); len(issues) > 0 {
		return issues[0]
	}
	return nil
}

// ValidationError identifies the setting to correct without parsing messages.
type ValidationError struct {
	Field string
	Err   error
}

func (e ValidationError) Error() string { return e.Err.Error() }
func (e ValidationError) Unwrap() error { return e.Err }

func (c Config) ValidationErrors() []ValidationError {
	var issues []ValidationError
	if c.RecordDir != "" && !filepath.IsAbs(c.RecordDir) {
		issues = append(issues, ValidationError{"recordDir", errors.New("录屏保存位置必须是完整路径")})
	}
	if c.SaveDir != "" && !filepath.IsAbs(c.SaveDir) {
		issues = append(issues, ValidationError{"saveDir", errors.New("截图默认保存位置必须是完整路径")})
	}
	if c.TranslateProvider == "openai" && c.TranslateBaseURL != "" {
		if err := translationurl.Validate(c.TranslateBaseURL); err != nil {
			issues = append(issues, ValidationError{"translateBaseURL", err})
		}
	}
	if c.TranslateLocalGGUF != "" && !filepath.IsAbs(c.TranslateLocalGGUF) {
		issues = append(issues, ValidationError{"translateLocalGGUF", errors.New("本地 GGUF 模型路径必须是完整路径")})
	}
	return append(issues, c.shortcutErrors()...)
}

func (c Config) validateShortcuts() error {
	if issues := c.shortcutErrors(); len(issues) > 0 {
		return issues[0]
	}
	return nil
}

func (c Config) shortcutErrors() []ValidationError {
	var issues []ValidationError
	seen := map[string]string{}
	for _, action := range []struct{ key, name, field string }{{c.CaptureShortcut, "", "captureShortcut"}, {c.ScrollShortcut, "长截图", "scrollShortcut"}, {c.RecordShortcut, "录屏", "recordShortcut"}} {
		if action.key == "" && action.field != "captureShortcut" {
			continue
		}
		key, err := shortcutkey.Parse(action.key, runtime.GOOS)
		if err != nil {
			if action.name != "" {
				err = fmt.Errorf("%s：%w", action.name, err)
			}
			issues = append(issues, ValidationError{action.field, err})
			continue
		}
		if previous := seen[key.Canonical()]; previous != "" {
			err := errors.New("截图、长截图与录屏不能使用同一个快捷键")
			issues = append(issues, ValidationError{action.field, err}, ValidationError{previous, err})
		}
		seen[key.Canonical()] = action.field
	}
	return issues
}

// Save writes the configuration, replacing the file in one step so a crash
// cannot leave half of it.
func (c Config) Save() error {
	if err := c.Validate(); err != nil {
		return err
	}
	path, err := Path()
	if err != nil {
		return errors.New("无法确定配置文件路径")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.New("创建配置目录失败: " + err.Error())
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return errors.New("保存临时配置失败: " + err.Error())
	}
	defer os.Remove(f.Name())
	if runtime.GOOS != "windows" {
		if err := f.Chmod(0o600); err != nil {
			f.Close()
			return errors.New("设置配置文件权限失败: " + err.Error())
		}
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return errors.New("保存临时配置失败: " + err.Error())
	}
	if err := f.Close(); err != nil {
		return errors.New("保存临时配置失败: " + err.Error())
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return errors.New("替换配置文件失败: " + err.Error())
	}
	return nil
}

// ValidateShortcut checks that s is modifiers and one key, in accelerator
// syntax ("Super+Shift+S"). Whether the system lets the app have the keys
// is for the registration to tell.
func ValidateShortcut(s string) error {
	_, err := shortcutkey.Parse(s, runtime.GOOS)
	return err
}

// DisplayShortcut uses the platform's own modifier names in text and inputs.
func DisplayShortcut(s string) string {
	parts := strings.Split(s, "+")
	for i, p := range parts {
		switch strings.ToLower(p) {
		case "commandorcontrol", "cmdorctrl":
			parts[i] = map[bool]string{true: "Cmd", false: "Ctrl"}[runtime.GOOS == "darwin"]
		case "super", "meta", "win", "cmd", "command":
			switch runtime.GOOS {
			case "darwin":
				parts[i] = "Cmd"
			case "windows":
				parts[i] = "Win"
			default:
				parts[i] = "Super"
			}
		case "control":
			parts[i] = "Ctrl"
		}
	}
	return strings.Join(parts, "+")
}
