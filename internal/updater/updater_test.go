package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.6.3", "0.6.2", 1},
		{"v0.6.3", "0.6.3", 0},
		{"0.6.2", "v0.6.3", -1},
		{"0.10.0", "0.6.9", 1},
		{"1.0.0", "0.99.99", 1},
		{"0.6.3-rc1", "0.6.2", 1},
	}
	for _, tc := range cases {
		if got := CompareVersion(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersion(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestSelectAsset(t *testing.T) {
	assets := []Asset{
		{Name: "framely-0.6.4-linux-amd64.deb", DownloadURL: "https://github.com/wildalley/framely/releases/download/v0.6.4/framely-0.6.4-linux-amd64.deb"},
		{Name: "framely-0.6.4-linux-amd64-portable.tar.gz", DownloadURL: "https://github.com/wildalley/framely/releases/download/v0.6.4/framely-0.6.4-linux-amd64-portable.tar.gz"},
		{Name: "framely-0.6.4-1-x86_64.pkg.tar.zst", DownloadURL: "https://github.com/wildalley/framely/releases/download/v0.6.4/framely-0.6.4-1-x86_64.pkg.tar.zst"},
		{Name: "framely-0.6.4-windows-amd64-setup.exe", DownloadURL: "https://github.com/wildalley/framely/releases/download/v0.6.4/framely-0.6.4-windows-amd64-setup.exe"},
		{Name: "framely-0.6.4-darwin-arm64.dmg", DownloadURL: "https://github.com/wildalley/framely/releases/download/v0.6.4/framely-0.6.4-darwin-arm64.dmg"},
		{Name: "SHA256SUMS", DownloadURL: "https://github.com/wildalley/framely/releases/download/v0.6.4/SHA256SUMS"},
	}
	cases := []struct {
		goos, goarch, family, want string
	}{
		{"linux", "amd64", "arch", "framely-0.6.4-1-x86_64.pkg.tar.zst"},
		{"linux", "amd64", "debian", "framely-0.6.4-linux-amd64.deb"},
		{"linux", "amd64", "", "framely-0.6.4-linux-amd64-portable.tar.gz"},
		{"windows", "amd64", "", "framely-0.6.4-windows-amd64-setup.exe"},
		{"darwin", "arm64", "", "framely-0.6.4-darwin-arm64.dmg"},
	}
	for _, tc := range cases {
		best, sums := SelectAsset(assets, tc.goos, tc.goarch, tc.family)
		if best == nil || best.Name != tc.want {
			t.Errorf("SelectAsset(%s/%s/%s) = %+v, want %s", tc.goos, tc.goarch, tc.family, best, tc.want)
		}
		if sums == nil || sums.Name != "SHA256SUMS" {
			t.Errorf("SelectAsset(%s/%s/%s) missing SHA256SUMS", tc.goos, tc.goarch, tc.family)
		}
	}
}

func TestCheckAndVerifiedDownload(t *testing.T) {
	payload := []byte("framely-test-installer-binary-content")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			rel := Release{
				TagName: "v0.6.4",
				Name:    "Framely v0.6.4",
				Body:    "## 更新内容\n- 悬浮玻璃工具栏体验优化\n- 自动检查更新",
				HTMLURL: srv.URL + "/releases/v0.6.4",
				Assets: []Asset{
					{Name: "framely-0.6.4-1-x86_64.pkg.tar.zst", DownloadURL: srv.URL + "/dl/pkg", Size: int64(len(payload))},
					{Name: "framely-0.6.4-linux-amd64.deb", DownloadURL: srv.URL + "/dl/deb", Size: int64(len(payload))},
					{Name: "framely-0.6.4-linux-amd64-portable.tar.gz", DownloadURL: srv.URL + "/dl/tar", Size: int64(len(payload))},
					{Name: "framely-0.6.4-windows-amd64-setup.exe", DownloadURL: srv.URL + "/dl/exe", Size: int64(len(payload))},
					{Name: "framely-0.6.4-darwin-arm64.dmg", DownloadURL: srv.URL + "/dl/dmg", Size: int64(len(payload))},
					{Name: "SHA256SUMS", DownloadURL: srv.URL + "/dl/sums"},
				},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/dl/sums":
			_, _ = w.Write([]byte(
				sumHex + "  framely-0.6.4-1-x86_64.pkg.tar.zst\n" +
					sumHex + "  framely-0.6.4-linux-amd64.deb\n" +
					sumHex + "  framely-0.6.4-linux-amd64-portable.tar.gz\n" +
					sumHex + "  framely-0.6.4-windows-amd64-setup.exe\n" +
					sumHex + "  framely-0.6.4-darwin-arm64.dmg\n",
			))
		default:
			_, _ = w.Write(payload)
		}
	}))
	defer srv.Close()

	prev := LatestReleaseURL
	LatestReleaseURL = srv.URL + "/latest"
	defer func() { LatestReleaseURL = prev }()

	res, err := Check(context.Background(), srv.Client(), "0.6.3")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !res.Available || res.Release == nil || res.Release.Version != "0.6.4" {
		t.Fatalf("unexpected Check result: %+v", res)
	}

	dir := t.TempDir()
	var last Progress
	path, err := Download(context.Background(), srv.Client(), res.Release, dir, func(p Progress) { last = p })
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("downloaded file mismatch: err=%v len=%d", err, len(got))
	}
	if last.Done != int64(len(payload)) {
		t.Fatalf("progress done = %d, want %d", last.Done, len(payload))
	}

	// Tampered checksum must fail and remove the partial file.
	badRel := *res.Release
	badRel.ChecksumAsset = &Asset{Name: "SHA256SUMS", DownloadURL: srv.URL + "/bad-sums"}
	if _, err := Download(context.Background(), srv.Client(), &badRel, t.TempDir(), nil); err == nil {
		t.Fatal("expected download with bad checksum endpoint to fail")
	}

	// Verify InstallCommand helper uses safe POSIX single-quoting.
	if cmd := InstallCommand(filepath.Join(dir, "framely-0.6.4-1-x86_64.pkg.tar.zst")); !strings.Contains(cmd, "pacman -U '") {
		t.Fatalf("unexpected Arch install command: %q", cmd)
	}
}

func TestSecurityHardeningRedirectsMissingSumsURLAndShellQuoting(t *testing.T) {
	// 1. Missing SHA256SUMS must be rejected.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect-evil" {
			http.Redirect(w, r, "https://evil.example.com/payload.deb", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	prev := LatestReleaseURL
	LatestReleaseURL = srv.URL + "/latest"
	defer func() { LatestReleaseURL = prev }()

	noSumRel := &Release{
		TagName: "v0.6.5",
		Asset:   &Asset{Name: "framely-0.6.5-linux-amd64.deb", DownloadURL: srv.URL + "/dl/deb"},
	}
	if _, err := Download(context.Background(), srv.Client(), noSumRel, t.TempDir(), nil); err == nil {
		t.Fatal("expected download without SHA256SUMS to be rejected")
	}

	// 2. Redirect to non-GitHub host must be blocked.
	redirRel := &Release{
		TagName:       "v0.6.5",
		Asset:         &Asset{Name: "framely-0.6.5-linux-amd64.deb", DownloadURL: srv.URL + "/redirect-evil"},
		ChecksumAsset: &Asset{Name: "SHA256SUMS", DownloadURL: srv.URL + "/redirect-evil"},
	}
	if _, err := Download(context.Background(), srv.Client(), redirRel, t.TempDir(), nil); err == nil {
		t.Fatal("expected redirect to non-GitHub domain to be blocked")
	}

	// 3. ValidateReleasePageURL blocks non-HTTPS / non-github.com URLs.
	for _, bad := range []string{"file:///etc/passwd", "javascript:alert(1)", "http://github.com/wildalley/framely", "https://evil.example.com/releases"} {
		if got := ValidateReleasePageURL(bad); got != DefaultReleasesPageURL {
			t.Fatalf("ValidateReleasePageURL(%q) = %q, want fallback", bad, got)
		}
	}
	good := "https://github.com/wildalley/framely/releases/tag/v0.6.5"
	if got := ValidateReleasePageURL(good); got != good {
		t.Fatalf("ValidateReleasePageURL(%q) = %q", good, got)
	}

	// 4. InstallCommand neutralizes shell metacharacters with single quotes.
	cmd := InstallCommand("/tmp/$(id)`whoami`o'clock/framely.deb")
	want := "sudo apt install '/tmp/$(id)`whoami`o'\\''clock/framely.deb'"
	if cmd != want {
		t.Fatalf("InstallCommand = %q, want %q", cmd, want)
	}
}
