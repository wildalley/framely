package translate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/wildalley/framely/internal/components"
)

// OfflineTier identifies which local offline translation engine to use.
const (
	OfflineTierLight = "light" // OPUS-MT / NLLB-200 via framely-ocr (ONNX Runtime)
	OfflineTierLLM   = "llm"   // Local GGUF model via framely-llm / llama-cli
)

// LocalLLMModel describes a downloadable open-weights GGUF model for local
// high-quality multilingual translation.
type LocalLLMModel struct {
	ID        string // stable folder/file key
	Label     string // display name
	FileName  string // .gguf file name stored under <modelsRoot>/llm/
	Size      int64
	URL       string // primary HTTPS download URL
	MirrorURL string // China-friendly HTTPS mirror URL
	SHA256    string // required for downloads
	License   string
}

// LocalLLMModels lists curated compact multilingual GGUF models suitable for
// CPU/iGPU screenshot translation.
var LocalLLMModels = []LocalLLMModel{
	{
		ID:        "qwen2.5-1.5b",
		Label:     "Qwen2.5 1.5B (Q4_K_M)",
		FileName:  "qwen2.5-1.5b-instruct-q4_k_m.gguf",
		Size:      1117320736,
		SHA256:    "6a1a2eb6d15622bf3c96857206351ba97e1af16c30d7a74ee38970e434e9407e",
		URL:       "https://huggingface.co/Qwen/Qwen2.5-1.5B-Instruct-GGUF/resolve/91cad51170dc346986eccefdc2dd33a9da36ead9/qwen2.5-1.5b-instruct-q4_k_m.gguf",
		MirrorURL: "https://hf-mirror.com/Qwen/Qwen2.5-1.5B-Instruct-GGUF/resolve/91cad51170dc346986eccefdc2dd33a9da36ead9/qwen2.5-1.5b-instruct-q4_k_m.gguf",
		License:   "Apache-2.0",
	},
	{
		ID:        "qwen2.5-0.5b",
		Label:     "Qwen2.5 0.5B (Q4_K_M · 轻量)",
		FileName:  "qwen2.5-0.5b-instruct-q4_k_m.gguf",
		Size:      491400032,
		SHA256:    "74a4da8c9fdbcd15bd1f6d01d621410d31c6fc00986f5eb687824e7b93d7a9db",
		URL:       "https://huggingface.co/Qwen/Qwen2.5-0.5B-Instruct-GGUF/resolve/9217f5db79a29953eb74d5343926648285ec7e67/qwen2.5-0.5b-instruct-q4_k_m.gguf",
		MirrorURL: "https://hf-mirror.com/Qwen/Qwen2.5-0.5B-Instruct-GGUF/resolve/9217f5db79a29953eb74d5343926648285ec7e67/qwen2.5-0.5b-instruct-q4_k_m.gguf",
		License:   "Apache-2.0",
	},
}

// LocalLLMPath returns the destination path for m under modelsRoot.
func LocalLLMPath(root string, m LocalLLMModel) string {
	return filepath.Join(root, "llm", m.FileName)
}

// LocalLLMInstalled reports whether the GGUF file has a plausible header.
func LocalLLMInstalled(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 1024 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	_, err = io.ReadFull(f, magic[:])
	return err == nil && string(magic[:]) == "GGUF"
}

// Cache only verified built-in models. User-imported models have no pinned digest.
var verifiedGGUF sync.Map

func VerifiedLocalLLM(root string, m LocalLLMModel) bool {
	path := LocalLLMPath(root, m)
	info, err := os.Stat(path)
	if err != nil || info.Size() != m.Size || !LocalLLMInstalled(path) {
		return false
	}
	if old, ok := verifiedGGUF.Load(m.SHA256); ok {
		prior := old.(os.FileInfo)
		if os.SameFile(prior, info) && prior.ModTime() == info.ModTime() {
			return true
		}
	}
	sum, err := fileSHA256(path)
	if err != nil || !strings.EqualFold(sum, m.SHA256) {
		return false
	}
	verifiedGGUF.Store(m.SHA256, info)
	return true
}

// FindLocalLLMRuntime locates a local llama.cpp CLI executable for running
// GGUF models without requiring Ollama:
//  1. FRAMELY_LLM_BIN (explicit absolute path override)
//  2. Bundled/installed component "framely-llm"
//  3. <modelsRoot>/runtime/llama-completion(.exe) or llama-cli(.exe)
//  4. System PATH: llama-completion / llama-cli
func FindLocalLLMRuntime(modelsRoot string) (string, error) {
	if override := strings.TrimSpace(os.Getenv("FRAMELY_LLM_BIN")); override != "" {
		if !filepath.IsAbs(override) {
			return "", errors.New("FRAMELY_LLM_BIN 必须是绝对路径")
		}
		if info, err := os.Stat(override); err == nil && info.Mode().IsRegular() {
			return override, nil
		}
		return "", fmt.Errorf("未找到 FRAMELY_LLM_BIN 指定的推理程序：%s", override)
	}
	if p, err := components.Find("framely-llm"); err == nil {
		return p, nil
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	if modelsRoot != "" {
		for _, name := range []string{"llama-completion" + suffix, "llama-cli" + suffix, "framely-llm" + suffix} {
			p := filepath.Join(modelsRoot, "runtime", name)
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
				return p, nil
			}
		}
	}
	for _, name := range []string{"llama-completion", "llama-cli"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("未检测到本地 GGUF 推理引擎（llama-cli / framely-llm）；请安装 llama.cpp 或改用「本机 Ollama」")
}

const maxGGUFBytes = 4 << 30 // 4 GiB safety cap

func validateGGUFURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.Hostname() == "" || u.User != nil {
		return errors.New("模型下载地址无效")
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "http" && (host == "127.0.0.1" || host == "localhost") {
		return nil // allow loopback servers in unit tests
	}
	if u.Scheme != "https" {
		return errors.New("模型下载仅允许 HTTPS 地址")
	}
	switch {
	case host == "huggingface.co",
		strings.HasSuffix(host, ".huggingface.co"),
		host == "hf.co",
		strings.HasSuffix(host, ".hf.co"),
		host == "hf-mirror.com",
		strings.HasSuffix(host, ".hf-mirror.com"),
		host == "github.com",
		host == "objects.githubusercontent.com",
		host == "release-assets.githubusercontent.com",
		host == "github-releases.githubusercontent.com",
		strings.HasSuffix(host, ".xethub.hf.co"):
		return nil
	default:
		return fmt.Errorf("拒绝从不受信任的域名下载模型：%s", host)
	}
}

// DownloadLocalLLM downloads a GGUF model atomically into <root>/llm/<FileName>,
// verifying HTTPS transport, size cap, and pinned SHA-256 digest.
func DownloadLocalLLM(ctx context.Context, client *http.Client, root string, m LocalLLMModel, useMirror bool, progress func(done, total int64)) (string, error) {
	if strings.ContainsAny(m.FileName, `/\`) || !strings.HasSuffix(strings.ToLower(m.FileName), ".gguf") {
		return "", errors.New("模型文件名无效")
	}
	if digest, err := hex.DecodeString(m.SHA256); err != nil || len(digest) != sha256.Size || m.Size <= 1024 || m.Size > maxGGUFBytes {
		return "", errors.New("缺少有效的模型大小或校验值")
	}
	rawURL := m.URL
	if useMirror && m.MirrorURL != "" {
		rawURL = m.MirrorURL
	}
	if err := validateGGUFURL(rawURL); err != nil {
		return "", err
	}
	dest := LocalLLMPath(root, m)
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return "", fmt.Errorf("创建模型目录失败：%w", err)
	}
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Minute}
	}
	dlClient := *client
	dlClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("模型下载重定向次数过多")
		}
		if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return errors.New("已阻止模型下载降级跳转到 HTTP")
		}
		return validateGGUFURL(req.URL.String())
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Framely-Model-Downloader")
	resp, err := dlClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载模型失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载模型失败：HTTP %d", resp.StatusCode)
	}
	total := m.Size
	if resp.ContentLength >= 0 && resp.ContentLength != total {
		return "", errors.New("模型大小不符")
	}
	f, err := os.CreateTemp(filepath.Dir(dest), ".gguf-*.part")
	if err != nil {
		return "", fmt.Errorf("创建临时模型文件失败：%w", err)
	}
	part := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(part)
	}

	h := sha256.New()
	reader := io.LimitReader(resp.Body, total+1)
	buf := make([]byte, 64*1024)
	var done int64
	var lastEmit time.Time
	for {
		n, rerr := reader.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				cleanup()
				return "", fmt.Errorf("写入模型文件失败：%w", werr)
			}
			_, _ = h.Write(buf[:n])
			done += int64(n)
			if done > total {
				cleanup()
				return "", errors.New("模型文件体积超出安全限制")
			}
			if progress != nil && (time.Since(lastEmit) >= 120*time.Millisecond || rerr == io.EOF) {
				lastEmit = time.Now()
				progress(done, max(total, done))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			cleanup()
			return "", fmt.Errorf("下载中断：%w", rerr)
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(part)
		return "", err
	}
	if done != total || !LocalLLMInstalled(part) {
		_ = os.Remove(part)
		return "", errors.New("下载的模型文件不完整")
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, m.SHA256) {
		_ = os.Remove(part)
		return "", fmt.Errorf("模型文件 SHA-256 校验失败")
	}
	info, statErr := os.Stat(part)
	if err := os.Rename(part, dest); err != nil {
		_ = os.Remove(part)
		return "", fmt.Errorf("保存模型文件失败：%w", err)
	}
	if statErr == nil {
		verifiedGGUF.Store(m.SHA256, info)
	}
	if progress != nil {
		progress(done, done)
	}
	return dest, nil
}

// buildLocalLLMPrompt constructs a compact ChatML translation prompt understood
// by Qwen2.5, HY-MT, Gemma and most modern instruction-tuned GGUF models.
func buildLocalLLMPrompt(text, target string) string {
	lang := TargetPromptName(target)
	return "<|im_start|>system\nYou translate text recognized from a screenshot into " + lang +
		". Keep the line breaks. Reply with the translation only, without notes or quotes.<|im_end|>\n" +
		"<|im_start|>user\n" + text + "<|im_end|>\n<|im_start|>assistant\n"
}

// cleanLocalLLMOutput strips end-of-turn markers and surrounding whitespace
// from llama-cli completion output.
func cleanLocalLLMOutput(raw string) string {
	out := strings.ReplaceAll(raw, "\r\n", "\n")
	for _, marker := range []string{"<|im_end|>", "<|endoftext|>", "<end_of_turn>", "</s>"} {
		if idx := strings.Index(out, marker); idx >= 0 {
			out = out[:idx]
		}
	}
	out = strings.TrimSpace(out)
	// Some llama.cpp builds append a trailing "[end of text]" marker.
	out = strings.TrimSuffix(out, "[end of text]")
	return strings.TrimSpace(out)
}

// TranslateLocalGGUF runs a local GGUF model via llama-cli / framely-llm to
// translate text into target. Nothing stays resident after the call returns.
func TranslateLocalGGUF(ctx context.Context, runtimeBin, modelPath, text, target string) (Result, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return Result{}, errors.New("没有可翻译的文字")
	}
	if utf8.RuneCountInString(text) > MaxRunes {
		return Result{}, errors.New("翻译文字过长")
	}
	if target == Auto {
		target = Detect(text)
	}
	if !LocalLLMInstalled(modelPath) {
		return Result{}, errors.New("请先下载或选择本地 GGUF 模型文件")
	}
	pieces := split(text, ggufChunk)
	out := make([]string, len(pieces))
	for i, piece := range pieces {
		res, err := runGGUF(ctx, runtimeBin, modelPath, buildLocalLLMPrompt(piece, target), target)
		if err != nil {
			return Result{}, err
		}
		out[i] = res.Text
	}
	return Result{Text: strings.Join(out, "\n"), Target: target}, nil
}

// Bound concurrent model loads across windows.
var ggufSlot = make(chan struct{}, 1)

const ggufChunk = 640

func runGGUF(ctx context.Context, runtimeBin, modelPath, prompt, target string) (Result, error) {
	select {
	case ggufSlot <- struct{}{}:
		defer func() { <-ggufSlot }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	threads := runtime.NumCPU()
	if threads > 6 {
		threads = 6
	}
	if threads < 1 {
		threads = 1
	}

	// Use a pipe on Unix. Windows file input needs a private temporary directory.
	input := "/dev/stdin"
	if runtime.GOOS == "windows" {
		dir, err := os.MkdirTemp("", "framely-prompt-*")
		if err != nil {
			return Result{}, err
		}
		defer os.Remove(dir)
		input = filepath.Join(dir, "input.txt")
		defer os.Remove(input)
		if err := os.WriteFile(input, []byte(prompt), 0600); err != nil {
			return Result{}, err
		}
	}
	cmd := exec.CommandContext(ctx, runtimeBin,
		"-m", modelPath,
		"--file", input,
		"-n", "1024",
		"-c", "4096",
		"-t", strconv.Itoa(threads),
		"--temp", "0",
		"--no-display-prompt",
		"--log-disable",
	)
	if runtime.GOOS != "windows" {
		cmd.Stdin = strings.NewReader(prompt)
	}
	configureLocalLLMProcess(cmd)
	var stdout limitedOutput
	cmd.Stdout = &stdout
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return Result{}, errors.New("本地大模型翻译超时")
			}
			return Result{}, ctx.Err()
		}
		return Result{}, fmt.Errorf("本地大模型推理失败：%v", err)
	}
	if stdout.overflow {
		return Result{}, errors.New("模型输出过长")
	}
	translated := cleanLocalLLMOutput(stdout.buf.String())
	if translated == "" {
		return Result{}, errors.New("本地大模型未返回译文")
	}
	return Result{Text: translated, Target: target}, nil
}

type limitedOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	n := min(len(p), readLimit-w.buf.Len())
	if n < len(p) {
		w.overflow = true
	}
	_, _ = w.buf.Write(p[:n])
	return len(p), nil
}
