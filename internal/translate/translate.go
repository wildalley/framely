// Package translate sends recognized text to the translation service the
// user configured with their own key. Only text is sent, never images, and
// only when the user asks for a translation.
package translate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wildalley/framely/internal/translationurl"
)

// Provider names a translation service.
type Provider string

const (
	None    Provider = ""
	DeepL   Provider = "deepl"
	Baidu   Provider = "baidu"
	Tencent Provider = "tencent"
	OpenAI  Provider = "openai"  // any OpenAI-compatible chat completions API
	Offline Provider = "offline" // a downloaded model, on this computer
)

// Providers are the services offered, in the order settings lists them.
var Providers = []Provider{Offline, DeepL, Baidu, Tencent, OpenAI}

// Label is the provider's name as settings shows it.
func (p Provider) Label() string {
	switch p {
	case DeepL:
		return "DeepL"
	case Baidu:
		return "百度翻译"
	case Tencent:
		return "腾讯翻译君"
	case OpenAI:
		return "大模型（OpenAI 兼容）"
	case Offline:
		return "离线模型（本机）"
	}
	return "未启用"
}

// NeedsID reports whether the provider takes an ID beside its key: Baidu's
// App ID or Tencent's SecretId.
func (p Provider) NeedsID() bool { return p == Baidu || p == Tencent }

// Target languages.
const (
	Auto     = ""   // Chinese text into English, anything else into Chinese
	Chinese  = "zh" // Simplified Chinese
	English  = "en"
	Japanese = "ja"
	Korean   = "ko"
	French   = "fr"
	German   = "de"
	Spanish  = "es"
	Russian  = "ru"
)

// TargetLabel returns the short Chinese display name for a target language code.
func TargetLabel(code string) string {
	switch code {
	case Chinese:
		return "中文"
	case English:
		return "英文"
	case Japanese:
		return "日文"
	case Korean:
		return "韩文"
	case French:
		return "法文"
	case German:
		return "德文"
	case Spanish:
		return "西班牙文"
	case Russian:
		return "俄文"
	default:
		return ""
	}
}

// TargetPromptName returns the English language name used in LLM prompts.
func TargetPromptName(code string) string {
	switch code {
	case English:
		return "English"
	case Japanese:
		return "Japanese"
	case Korean:
		return "Korean"
	case French:
		return "French"
	case German:
		return "German"
	case Spanish:
		return "Spanish"
	case Russian:
		return "Russian"
	default:
		return "Simplified Chinese"
	}
}

// MaxRunes is the most text one translation sends.
const MaxRunes = 20000

// Options configure one translation.
type Options struct {
	Provider Provider
	ID, Key  string // credentials; ID only for Baidu and Tencent
	BaseURL  string // OpenAI-compatible API root, as https://api.openai.com/v1
	Model    string // OpenAI-compatible model
	Target   string // Auto, Chinese or English
	// Offline runs a downloaded model on lines for the direction ("en-zh"
	// or "zh-en"), returning a line for each.
	Offline func(ctx context.Context, direction string, lines []string) ([]string, error)
	// Endpoint replaces the provider's URL, for tests.
	Endpoint string
	Client   *http.Client
	now      func() time.Time
}

// Result is the translated text and the language it went into.
type Result struct {
	Text   string
	Target string
}

// ErrNotConfigured is returned when no provider or key is set.
var ErrNotConfigured = errors.New("未设置翻译服务：请在「设置与快捷键 › 翻译」中选择服务并填写密钥")

// Translate translates text with o. Text longer than one request allows is
// sent in pieces split at line breaks, one after another.
func Translate(ctx context.Context, o Options, text string) (Result, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return Result{}, errors.New("没有可翻译的文字")
	}
	if n := utf8.RuneCountInString(text); n > MaxRunes {
		return Result{}, fmt.Errorf("文字过长（%d 字），一次最多翻译 %d 字", n, MaxRunes)
	}
	target := o.Target
	if target == Auto {
		target = Detect(text)
	}
	if o.Provider == Offline {
		return offline(ctx, o, text, target)
	}
	if o.Provider == None || o.Provider.NeedsID() && strings.TrimSpace(o.ID) == "" {
		return Result{}, ErrNotConfigured
	}
	if strings.TrimSpace(o.Key) == "" && !(o.Provider == OpenAI && translationurl.IsLocal(o.BaseURL)) {
		return Result{}, ErrNotConfigured
	}
	if o.Provider == OpenAI && strings.TrimSpace(o.Model) == "" {
		return Result{}, errors.New("请填写大模型名称")
	}
	o.Client = translationClient(o.Client)
	if o.now == nil {
		o.now = time.Now
	}
	var translate func(context.Context, Options, string, string) (string, error)
	limit := 0
	switch o.Provider {
	case DeepL:
		translate, limit = deepL, MaxRunes
	case Baidu:
		translate, limit = baidu, 1500
	case Tencent:
		translate, limit = tencent, 1500
	case OpenAI:
		translate, limit = openAI, 6000
	default:
		return Result{}, fmt.Errorf("不支持的翻译服务：%s", o.Provider)
	}
	var out []string
	for _, piece := range split(text, limit) {
		got, err := translate(ctx, o, piece, target)
		if err != nil {
			return Result{}, err
		}
		out = append(out, strings.TrimSpace(got))
	}
	return Result{Text: strings.Join(out, "\n"), Target: target}, nil
}

// Preserve custom transports/timeouts without changing the caller's client.
// Every redirect passes the same policy as an initial request; even a local
// HTTP target cannot receive credentials replayed from an HTTPS request.
func translationClient(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	copy := *client
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := translationurl.ValidateURL(req.URL); err != nil {
			return err
		}
		if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("已阻止翻译接口跳转到 HTTP，以保护密钥和文字")
		}
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			return errors.New("已阻止翻译接口跨域名跳转，以保护密钥和文字")
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("翻译接口跳转次数过多")
		}
		return nil
	}
	return &copy
}

// offline translates line by line with a downloaded model.
func offline(ctx context.Context, o Options, text, target string) (Result, error) {
	if o.Offline == nil {
		return Result{}, ErrNotConfigured
	}
	var direction string
	if m, ok := ModelFor(target); ok {
		direction = m.Direction
	} else if TargetLabel(target) != "" {
		direction = "nllb:" + target
	} else {
		return Result{}, ErrNotConfigured
	}
	lines := strings.Split(text, "\n")
	out, err := o.Offline(ctx, direction, lines)
	if err != nil {
		return Result{}, err
	}
	if len(out) != len(lines) {
		return Result{}, errors.New("离线翻译结果行数不符")
	}
	return Result{Text: strings.Join(out, "\n"), Target: target}, nil
}

// Detect is the language to translate text into: English for text that is
// mostly Chinese, Chinese for anything else.
func Detect(text string) string {
	han, letters := 0, 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.IsLetter(r):
			letters++
		}
	}
	// A Chinese character carries about as much as a short word.
	if han > 0 && han*3 >= letters {
		return English
	}
	return Chinese
}

// split cuts text into pieces of at most limit runes at line breaks, and
// within a line too long for one piece.
func split(text string, limit int) []string {
	if utf8.RuneCountInString(text) <= limit {
		return []string{text}
	}
	var pieces []string
	var current []rune
	flush := func() {
		if len(current) > 0 {
			pieces = append(pieces, string(current))
			current = current[:0]
		}
	}
	for _, line := range strings.Split(text, "\n") {
		runes := []rune(line)
		for len(runes) > limit {
			flush()
			pieces = append(pieces, string(runes[:limit]))
			runes = runes[limit:]
		}
		if len(current)+len(runes)+1 > limit {
			flush()
		}
		if len(current) > 0 {
			current = append(current, '\n')
		}
		current = append(current, runes...)
	}
	flush()
	return pieces
}

// statusError explains an HTTP failure in the user's terms.
func statusError(service string, res *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	detail := strings.TrimSpace(string(body))
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%s：密钥无效或没有权限（HTTP %d）", service, res.StatusCode)
	case http.StatusTooManyRequests, 456:
		return fmt.Errorf("%s：请求过于频繁或额度已用完（HTTP %d）", service, res.StatusCode)
	}
	if detail != "" {
		return fmt.Errorf("%s：HTTP %d：%s", service, res.StatusCode, detail)
	}
	return fmt.Errorf("%s：HTTP %d", service, res.StatusCode)
}

// readLimit caps a response; translations of MaxRunes fit well within it.
const readLimit = 4 << 20
