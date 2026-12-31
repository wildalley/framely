package translate

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// TranslateGGUFBatch packs short blocks into bounded prompts. A malformed
// reply falls back to individual calls so a missing line cannot shift a label.
func TranslateGGUFBatch(ctx context.Context, bin, path string, texts []string, target string) ([]string, error) {
	if !LocalLLMInstalled(path) {
		return nil, errors.New("请选择有效的 GGUF 模型")
	}
	total := 0
	for _, text := range texts {
		total += utf8.RuneCountInString(text)
		if total > MaxRunes {
			return nil, errors.New("翻译文字过长")
		}
	}
	if target == Auto {
		target = Detect(strings.Join(texts, "\n"))
	}
	out := make([]string, len(texts))
	for start := 0; start < len(texts); {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := start
		var input strings.Builder
		for end < len(texts) && end-start < 24 {
			text := strings.TrimSpace(texts[end])
			if text == "" || strings.ContainsAny(text, "\r\n") || input.Len()+len(text)+8 > ggufChunk {
				break
			}
			fmt.Fprintf(&input, "[%d] %s\n", end-start+1, text)
			end++
		}
		if end-start >= 2 {
			prompt := strings.Replace(buildLocalLLMPrompt(input.String(), target), "Keep the line breaks.", "Return exactly one line per item. Preserve every [number] prefix in order.", 1)
			res, err := runGGUF(ctx, bin, path, prompt, target)
			if err != nil {
				return nil, err
			}
			if parseGGUFLines(out[start:end], res.Text) {
				start = end
				continue
			}
		}
		end = max(end, start+1)
		for i := start; i < end; i++ {
			if strings.TrimSpace(texts[i]) == "" {
				continue
			}
			res, err := TranslateLocalGGUF(ctx, bin, path, texts[i], target)
			if err != nil {
				return nil, err
			}
			out[i] = res.Text
		}
		start = end
	}
	return out, nil
}

func parseGGUFLines(out []string, reply string) bool {
	lines := strings.Split(reply, "\n")
	if len(lines) != len(out) {
		return false
	}
	for i, line := range lines {
		text, ok := strings.CutPrefix(strings.TrimSpace(line), fmt.Sprintf("[%d]", i+1))
		if !ok || strings.TrimSpace(text) == "" {
			return false
		}
		out[i] = strings.TrimSpace(text)
	}
	return true
}
