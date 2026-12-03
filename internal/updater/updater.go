// Package updater checks GitHub Releases for newer Framely versions and
// downloads platform installers with SHA-256 verification. Updates are always
// opt-in and never forced.
package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"time"
)

const (
	// DefaultLatestReleaseURL points to the official Framely GitHub latest release API.
	DefaultLatestReleaseURL = "https://api.github.com/repos/wildalley/framely/releases/latest"
	// DefaultReleasesPageURL is the fallback human-readable GitHub releases page.
	DefaultReleasesPageURL = "https://github.com/wildalley/framely/releases/latest"

	maxJSONBytes     = 2 << 20   // 2 MiB API response cap
	maxChecksumBytes = 256 << 10 // 256 KiB SHA256SUMS cap
	maxAssetBytes    = 512 << 20 // 512 MiB installer cap
)

// LatestReleaseURL is overrideable in tests.
var LatestReleaseURL = DefaultLatestReleaseURL

// Asset describes one downloadable release artifact.
type Asset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"browser_download_url"`
	Size        int64  `json:"size"`
}

// Release describes a published GitHub release.
type Release struct {
	TagName     string  `json:"tag_name"`
	Version     string  `json:"-"`
	Name        string  `json:"name"`
	Body        string  `json:"body"`
	HTMLURL     string  `json:"html_url"`
	Draft       bool    `json:"draft"`
	Prerelease  bool    `json:"prerelease"`
	PublishedAt string  `json:"published_at"`
	Assets      []Asset `json:"assets"`

	// Asset is the best matching installer/package for the current platform.
	Asset *Asset `json:"-"`
	// ChecksumAsset is the SHA256SUMS manifest when published with the release.
	ChecksumAsset *Asset `json:"-"`
}

// Result reports the outcome of a version check.
type Result struct {
	Current   string
	Available bool
	Release   *Release
}

// Progress reports download progress in bytes.
type Progress struct {
	Done  int64
	Total int64
}

// CompareVersion compares two semantic versions ("v0.6.3", "0.6.2", etc.).
// Returns 1 if a > b, -1 if a < b, 0 if equal.
func CompareVersion(a, b string) int {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	if !okA && !okB {
		return strings.Compare(strings.TrimPrefix(strings.TrimSpace(a), "v"), strings.TrimPrefix(strings.TrimSpace(b), "v"))
	}
	if !okA {
		return -1
	}
	if !okB {
		return 1
	}
	for i := range 3 {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	return 0
}

func parseSemver(raw string) ([3]int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// NormalizeVersion strips a leading "v" prefix and surrounding spaces.
func NormalizeVersion(raw string) string {
	return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "v"), "V")
}

// DetectLinuxFamily returns "arch", "debian", or "" for the current Linux host.
func DetectLinuxFamily() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		if fam := parseOSReleaseFamily(string(data)); fam != "" {
			return fam
		}
	}
	if _, err := exec.LookPath("pacman"); err == nil {
		return "arch"
	}
	if _, err := exec.LookPath("dpkg"); err == nil {
		return "debian"
	}
	return ""
}

func parseOSReleaseFamily(content string) string {
	var id, idLike string
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ID=") {
			id = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID="), `"'`))
		} else if strings.HasPrefix(line, "ID_LIKE=") {
			idLike = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID_LIKE="), `"'`))
		}
	}
	combined := id + " " + idLike
	for _, token := range strings.Fields(combined) {
		switch token {
		case "arch", "cachyos", "endeavouros", "manjaro", "garuda":
			return "arch"
		case "debian", "ubuntu", "linuxmint", "pop":
			return "debian"
		}
	}
	return ""
}

// SelectAsset picks the best installer/archive for the target OS/arch/distro.
func SelectAsset(assets []Asset, goos, goarch, linuxFamily string) (*Asset, *Asset) {
	var checksum *Asset
	for i := range assets {
		if strings.EqualFold(assets[i].Name, "SHA256SUMS") {
			a := assets[i]
			checksum = &a
			break
		}
	}

	match := func(pred func(name string) bool) *Asset {
		for i := range assets {
			if pred(strings.ToLower(assets[i].Name)) {
				a := assets[i]
				return &a
			}
		}
		return nil
	}

	var best *Asset
	switch goos {
	case "windows":
		best = match(func(n string) bool { return strings.HasSuffix(n, "-windows-"+goarch+"-setup.exe") })
		if best == nil {
			best = match(func(n string) bool { return strings.HasSuffix(n, "-windows-"+goarch+"-portable.zip") })
		}
		if best == nil {
			best = match(func(n string) bool { return strings.HasSuffix(n, ".exe") })
		}
	case "darwin":
		best = match(func(n string) bool { return strings.HasSuffix(n, "-darwin-"+goarch+".dmg") })
		if best == nil {
			best = match(func(n string) bool { return strings.HasSuffix(n, ".dmg") })
		}
	case "linux":
		switch linuxFamily {
		case "arch":
			best = match(func(n string) bool { return strings.HasSuffix(n, ".pkg.tar.zst") })
		case "debian":
			best = match(func(n string) bool {
				return strings.HasSuffix(n, "-linux-"+goarch+".deb") || strings.HasSuffix(n, ".deb")
			})
		}
		if best == nil {
			best = match(func(n string) bool { return strings.HasSuffix(n, "-linux-"+goarch+"-portable.tar.gz") })
		}
		if best == nil {
			best = match(func(n string) bool { return strings.HasSuffix(n, ".tar.gz") })
		}
	}
	return best, checksum
}

// Check queries GitHub Releases for the latest stable version and compares it
// against currentVersion.
func Check(ctx context.Context, client *http.Client, currentVersion string) (Result, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, LatestReleaseURL, nil)
	if err != nil {
		return Result{Current: currentVersion}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Framely/"+NormalizeVersion(currentVersion))

	resp, err := client.Do(req)
	if err != nil {
		return Result{Current: currentVersion}, fmt.Errorf("检查更新失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return Result{Current: currentVersion}, errors.New("GitHub API 请求频率受限，请稍后再试")
	}
	if resp.StatusCode != http.StatusOK {
		return Result{Current: currentVersion}, fmt.Errorf("GitHub 返回状态 %d", resp.StatusCode)
	}

	var rel Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBytes)).Decode(&rel); err != nil {
		return Result{Current: currentVersion}, fmt.Errorf("解析版本信息失败: %w", err)
	}
	if rel.Draft || rel.Prerelease || strings.TrimSpace(rel.TagName) == "" {
		return Result{Current: currentVersion}, nil
	}
	rel.Version = NormalizeVersion(rel.TagName)
	if rel.HTMLURL == "" {
		rel.HTMLURL = DefaultReleasesPageURL
	}
	rel.Asset, rel.ChecksumAsset = SelectAsset(rel.Assets, runtime.GOOS, runtime.GOARCH, DetectLinuxFamily())
	available := CompareVersion(rel.Version, currentVersion) > 0
	return Result{
		Current:   NormalizeVersion(currentVersion),
		Available: available,
		Release:   &rel,
	}, nil
}

// Download fetches the selected release asset into dir, verifying its SHA-256
// checksum against SHA256SUMS when published. Returns the final file path.
func Download(ctx context.Context, client *http.Client, rel *Release, dir string, onProgress func(Progress)) (string, error) {
	if rel == nil || rel.Asset == nil || rel.Asset.DownloadURL == "" {
		return "", errors.New("当前平台没有可直接下载的安装包，请前往 GitHub 发布页查看")
	}
	if err := validateDownloadURL(rel.Asset.DownloadURL); err != nil {
		return "", err
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}

	var expectedHash string
	if rel.ChecksumAsset != nil && rel.ChecksumAsset.DownloadURL != "" {
		if err := validateDownloadURL(rel.ChecksumAsset.DownloadURL); err != nil {
			return "", err
		}
		h, err := fetchExpectedSHA256(ctx, client, rel.ChecksumAsset.DownloadURL, rel.Asset.Name)
		if err != nil {
			return "", err
		}
		expectedHash = h
	}

	targetDir := filepath.Join(dir, sanitizeSegment(rel.TagName))
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", fmt.Errorf("创建更新目录失败: %w", err)
	}
	finalName := filepath.Base(rel.Asset.Name)
	if finalName == "." || finalName == "/" || finalName == "" {
		return "", errors.New("安装包文件名无效")
	}
	finalPath := filepath.Join(targetDir, finalName)

	// Reuse an already-downloaded verified file if present.
	if expectedHash != "" {
		if ok, _ := verifyFileSHA256(finalPath, expectedHash); ok {
			if info, err := os.Stat(finalPath); err == nil && onProgress != nil {
				onProgress(Progress{Done: info.Size(), Total: info.Size()})
			}
			return finalPath, nil
		}
	}

	partPath := finalPath + ".part"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rel.Asset.DownloadURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Framely-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载更新包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载更新包失败：HTTP %d", resp.StatusCode)
	}

	total := rel.Asset.Size
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	if total > maxAssetBytes {
		return "", errors.New("更新包体积超出安全限制")
	}

	f, err := os.Create(partPath)
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败: %w", err)
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(partPath)
	}

	hasher := sha256.New()
	reader := io.LimitReader(resp.Body, maxAssetBytes+1)
	buf := make([]byte, 32*1024)
	var done int64
	var lastEmit time.Time
	for {
		n, readErr := reader.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				cleanup()
				return "", fmt.Errorf("写入更新包失败: %w", err)
			}
			_, _ = hasher.Write(buf[:n])
			done += int64(n)
			if done > maxAssetBytes {
				cleanup()
				return "", errors.New("更新包体积超出安全限制")
			}
			if onProgress != nil && (time.Since(lastEmit) >= 80*time.Millisecond || readErr == io.EOF) {
				lastEmit = time.Now()
				onProgress(Progress{Done: done, Total: total})
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanup()
			return "", fmt.Errorf("下载中断: %w", readErr)
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(partPath)
		return "", err
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if expectedHash != "" && !strings.EqualFold(actualHash, expectedHash) {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("安装包 SHA-256 校验失败（预期 %s…，实际 %s…）", expectedHash[:12], actualHash[:12])
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("保存更新包失败: %w", err)
	}
	if onProgress != nil {
		onProgress(Progress{Done: done, Total: max(done, total)})
	}
	return finalPath, nil
}

func fetchExpectedSHA256(ctx context.Context, client *http.Client, sumURL, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Framely-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("获取 SHA256SUMS 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("获取 SHA256SUMS 失败：HTTP %d", resp.StatusCode)
	}
	hash, ok := parseSHA256Sums(io.LimitReader(resp.Body, maxChecksumBytes), assetName)
	if !ok {
		return "", fmt.Errorf("SHA256SUMS 中未找到 %s 的校验值", assetName)
	}
	return hash, nil
}

func parseSHA256Sums(r io.Reader, assetName string) (string, bool) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		fields := strings.Fields(strings.TrimSpace(sc.Text()))
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if len(hash) != 64 {
			continue
		}
		if _, err := hex.DecodeString(hash); err != nil {
			continue
		}
		if filepath.Base(name) == filepath.Base(assetName) {
			return hash, true
		}
	}
	return "", false
}

func verifyFileSHA256(path, expected string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), expected), nil
}

func validateDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("更新地址无效: %w", err)
	}
	host := strings.ToLower(u.Hostname())
	// Allow local loopback HTTP in unit tests when LatestReleaseURL points there.
	if LatestReleaseURL != DefaultLatestReleaseURL && (host == "127.0.0.1" || host == "localhost") {
		return nil
	}
	if u.Scheme != "https" {
		return fmt.Errorf("拒绝非 HTTPS 下载地址: %s", u.Scheme)
	}
	switch host {
	case "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return nil
	default:
		if strings.HasSuffix(host, ".githubusercontent.com") {
			return nil
		}
		return fmt.Errorf("拒绝非 GitHub 官方下载域: %s", host)
	}
}

func sanitizeSegment(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "latest"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "latest"
	}
	return b.String()
}

// InstallCommand returns a ready-to-run shell command for Linux package files,
// or empty when the platform opens the installer directly.
func InstallCommand(path string) string {
	lower := strings.ToLower(path)
	switch {
	case strings.HasSuffix(lower, ".pkg.tar.zst"):
		return fmt.Sprintf("sudo pacman -U %q", path)
	case strings.HasSuffix(lower, ".deb"):
		return fmt.Sprintf("sudo apt install %q", path)
	case strings.HasSuffix(lower, ".tar.gz"):
		return fmt.Sprintf("tar -xzf %q", path)
	default:
		return ""
	}
}

// SummaryLines returns up to maxLines concise, trimmed preview lines from a
// GitHub release body for display in the Settings card.
func SummaryLines(body string, maxLines int) string {
	if maxLines <= 0 {
		return ""
	}
	var out []string
	for _, line := range strings.Split(body, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "```") {
			continue
		}
		s = strings.TrimLeft(s, "-*• ")
		s = strings.ReplaceAll(s, "**", "")
		if s == "" {
			continue
		}
		out = append(out, "• "+s)
		if len(out) >= maxLines {
			break
		}
	}
	return strings.Join(out, "\n")
}
