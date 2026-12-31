package translate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDownloadLocalLLMVerifiesAndRejectsUntrustedHosts(t *testing.T) {
	payload := strings.Repeat("GGUF", 512)
	sum := sha256.Sum256([]byte(payload))
	goodHash := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer srv.Close()

	root := t.TempDir()
	m := LocalLLMModel{
		ID:       "test-llm",
		Label:    "Test LLM",
		FileName: "test-model.gguf",
		URL:      srv.URL + "/test-model.gguf",
		Size:     int64(len(payload)), SHA256: goodHash,
	}
	var lastDone, lastTotal int64
	dest, err := DownloadLocalLLM(context.Background(), srv.Client(), root, m, false, func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("DownloadLocalLLM failed: %v", err)
	}
	if !LocalLLMInstalled(dest) || lastDone != int64(len(payload)) || lastTotal != lastDone {
		t.Fatalf("installed=%v done=%d/%d", LocalLLMInstalled(dest), lastDone, lastTotal)
	}

	if !VerifiedLocalLLM(root, m) {
		t.Fatal("download not verified")
	}
	replacement := filepath.Join(root, "replacement.gguf")
	if err := os.WriteFile(replacement, []byte("GGUF"+strings.Repeat("a", len(payload)-4)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, dest); err != nil {
		t.Fatal(err)
	}
	if VerifiedLocalLLM(root, m) {
		t.Fatal("cached verification survived replacement")
	}
	missing := m
	missing.SHA256 = ""
	if _, err := DownloadLocalLLM(context.Background(), srv.Client(), root, missing, false, nil); err == nil {
		t.Fatal("accepted unpinned model")
	}

	// Tampered SHA-256 must fail and leave no partial file.
	bad := m
	bad.FileName = "bad-model.gguf"
	bad.SHA256 = strings.Repeat("0", 64)
	if _, err := DownloadLocalLLM(context.Background(), srv.Client(), root, bad, false, nil); err == nil {
		t.Fatal("expected SHA-256 mismatch error")
	}
	if LocalLLMInstalled(LocalLLMPath(root, bad)) {
		t.Fatal("tampered GGUF should not remain installed")
	}

	// Untrusted remote domain must be blocked.
	untrusted := m
	untrusted.URL = "https://evil.example.com/model.gguf"
	if _, err := DownloadLocalLLM(context.Background(), nil, root, untrusted, false, nil); err == nil {
		t.Fatal("expected untrusted domain error")
	}
}

func TestCleanLocalLLMOutputAndTranslateRunner(t *testing.T) {
	if got := cleanLocalLLMOutput("  你好世界<|im_end|> trailing "); got != "你好世界" {
		t.Fatalf("cleanLocalLLMOutput: %q", got)
	}
	if got := cleanLocalLLMOutput("Hello [end of text]\n"); got != "Hello" {
		t.Fatalf("cleanLocalLLMOutput end marker: %q", got)
	}

	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	modelPath := filepath.Join(dir, "fake.gguf")
	if err := os.WriteFile(modelPath, []byte(strings.Repeat("GGUF", 512)), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(dir, "llama-cli")
	script := "#!/bin/sh\ncase \"$*\" in *Hello*) exit 3;; esac\n[ \"$3\" = --file ] && grep -q 'Hello world' \"$4\" || exit 4\nprintf 'こんにちは世界<|im_end|>\\n'\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := TranslateLocalGGUF(context.Background(), fakeBin, modelPath, "Hello world", Japanese)
	if err != nil || res.Text != "こんにちは世界" || res.Target != Japanese {
		t.Fatalf("TranslateLocalGGUF: %+v err=%v", res, err)
	}
}

func TestInstalledTokenizers(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, MultilingualDir)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"encoder_model_quantized.onnx", "decoder_model_quantized.onnx", "vocab.json", "source.spm", "target.spm", "sentencepiece.bpe.model"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if InstalledMultilingual(root) != (name == "target.spm" || name == "sentencepiece.bpe.model") {
			t.Fatal(name)
		}
	}
}

func TestGGUFBatch(t *testing.T) {
	if parseGGUFLines(make([]string, 2), "[2] wrong\n[1] order") {
		t.Fatal("accepted reordered labels")
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	model := filepath.Join(dir, "model.gguf")
	if err := os.WriteFile(model, []byte(strings.Repeat("GGUF", 512)), 0600); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "completion")
	script := "#!/bin/sh\nprintf '%s\\n' \"$4\" >> \"$0.calls\"\ngrep -q '\\[2\\] world' \"$4\" || exit 1\nprintf '[1] 你好\\n[2] 世界\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	out, err := TranslateGGUFBatch(context.Background(), bin, model, []string{"hello", "world", ""}, Chinese)
	if err != nil || strings.Join(out, ",") != "你好,世界," {
		t.Fatal(out, err)
	}
	calls, err := os.ReadFile(bin + ".calls")
	if err != nil || strings.Count(string(calls), "\n") != 1 {
		t.Fatal("expected one invocation", err)
	}
	if strings.TrimSpace(string(calls)) != "/dev/stdin" {
		t.Fatal("expected prompt over stdin")
	}
}
