package desktop

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/updater"
)

type updateState struct {
	checking       bool
	downloading    bool
	available      bool
	checked        bool
	release        *updater.Release
	status         string
	errText        string
	progress       updater.Progress
	downloadedPath string
	downloadCancel context.CancelFunc
}

func (s *application) isUpdateSkipped(version string) bool {
	skipped := updater.NormalizeVersion(s.cfg.SkippedUpdateVersion)
	return skipped != "" && updater.CompareVersion(version, skipped) == 0
}

func (s *application) hasActiveUpdateNotice() bool {
	return s.update.available && s.update.release != nil && !s.isUpdateSkipped(s.update.release.Version)
}

func (s *application) scheduleAutoUpdateCheck() {
	if s.cfg.DisableAutoUpdateCheck {
		return
	}
	s.worker(func() {
		timer := time.NewTimer(8 * time.Second)
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
			return
		case <-timer.C:
		}
		s.dispatch(func() {
			if !s.cfg.DisableAutoUpdateCheck && !s.update.checked && !s.update.checking {
				s.checkForUpdates(false)
			}
		})
	})
}

func (s *application) checkForUpdates(manual bool) {
	if s.update.checking {
		return
	}
	s.update.checking = true
	s.update.errText = ""
	if manual {
		s.update.status = "正在检查 GitHub 最新版本…"
	}
	if s.settings != nil {
		s.settings.win.Invalidate()
	}
	s.worker(func() {
		ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
		defer cancel()
		res, err := updater.Check(ctx, nil, Version)
		s.dispatch(func() {
			s.update.checking = false
			s.update.checked = true
			if err != nil {
				if manual {
					s.update.errText = err.Error()
					s.update.status = ""
				} else {
					log.Printf("%s: auto update check skipped: %v", brand.Name, err)
				}
				return
			}
			s.update.errText = ""
			s.update.available = res.Available
			s.update.release = res.Release
			if res.Available && res.Release != nil {
				if s.update.downloadedPath != "" && !strings.Contains(s.update.downloadedPath, res.Release.TagName) {
					s.update.downloadedPath = ""
				}
				s.update.status = fmt.Sprintf("发现新版本 v%s（当前 v%s）", res.Release.Version, updater.NormalizeVersion(Version))
			} else if manual {
				s.update.status = fmt.Sprintf("当前已是最新版本（v%s）", updater.NormalizeVersion(Version))
			} else {
				s.update.status = ""
			}
			s.refreshTray()
		})
	})
}

func updateCacheDir() string {
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "framely", "updates")
	}
	if dir, err := os.MkdirTemp("", "framely-updates-*"); err == nil {
		return dir
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("framely-updates-%d", os.Getuid()))
}

func (s *application) startUpdateDownload() {
	if s.update.downloading || s.update.release == nil {
		return
	}
	rel := s.update.release
	if rel.Asset == nil {
		s.openUpdateReleasePage()
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.update.downloading = true
	s.update.downloadCancel = cancel
	s.update.errText = ""
	s.update.progress = updater.Progress{Total: rel.Asset.Size}
	s.update.status = "正在下载 " + rel.Asset.Name + "…"
	if s.settings != nil {
		s.settings.win.Invalidate()
	}
	s.worker(func() {
		defer cancel()
		path, err := updater.Download(ctx, nil, rel, updateCacheDir(), func(p updater.Progress) {
			s.dispatch(func() {
				if s.update.downloading {
					s.update.progress = p
				}
			})
		})
		s.dispatch(func() {
			s.update.downloading = false
			s.update.downloadCancel = nil
			if err != nil {
				if ctx.Err() != nil {
					s.update.status = "已取消下载"
					s.update.errText = ""
				} else {
					s.update.errText = err.Error()
					s.update.status = ""
				}
				return
			}
			s.update.downloadedPath = path
			s.update.errText = ""
			s.update.status = "下载完成并通过 SHA-256 校验：" + filepath.Base(path)
		})
	})
}

func (s *application) cancelUpdateDownload() {
	if s.update.downloadCancel != nil {
		s.update.downloadCancel()
	}
}

func (s *application) skipAvailableUpdate() {
	if s.update.release == nil {
		return
	}
	version := s.update.release.Version
	s.cfg.SkippedUpdateVersion = version
	if s.settings != nil {
		s.settings.draft.SkippedUpdateVersion = version
	}
	s.update.status = fmt.Sprintf("已忽略 v%s，后续仍可随时手动检查更新。", version)
	s.refreshTray()
	cfg := s.cfg
	s.worker(func() {
		if err := cfg.Save(); err != nil {
			log.Printf("%s: save skipped update version: %v", brand.Name, err)
		}
	})
}

func (s *application) openUpdateReleasePage() {
	target := updater.DefaultReleasesPageURL
	if s.update.release != nil && s.update.release.HTMLURL != "" {
		target = updater.ValidateReleasePageURL(s.update.release.HTMLURL)
	}
	if err := mygo.Shell.OpenExternal(target); err != nil {
		s.update.errText = "无法打开浏览器：" + err.Error()
		if s.settings != nil {
			s.settings.win.Invalidate()
		}
	}
}

func (s *application) openDownloadedUpdate() {
	path := s.update.downloadedPath
	if path == "" {
		return
	}
	lower := strings.ToLower(path)
	if runtime.GOOS == "windows" && strings.HasSuffix(lower, ".exe") {
		if err := exec.Command(path).Start(); err != nil {
			s.update.errText = "启动安装程序失败：" + err.Error()
			return
		}
		s.update.status = "已启动安装程序，请按向导完成更新。"
		return
	}
	if runtime.GOOS == "darwin" && strings.HasSuffix(lower, ".dmg") {
		if err := mygo.Shell.OpenPath(path); err != nil {
			s.update.errText = "打开镜像失败：" + err.Error()
			return
		}
		s.update.status = "已打开 DMG 镜像，请拖入「应用程序」完成替换。"
		return
	}
	mygo.Shell.ShowItemInFolder(path)
}

func (s *application) copyUpdateInstallCommand() {
	cmd := updater.InstallCommand(s.update.downloadedPath)
	if cmd == "" {
		return
	}
	mygo.Clipboard.WriteText(cmd)
	s.update.status = "已复制安装命令到剪贴板，在终端粘贴执行即可更新。"
}

func (v *settingsWindow) updateCard(c *ui.Context) {
	s := v.app
	t := c.Theme()
	settingCard(c, func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "软件更新").FontWeight(600)
			ui.Text(c, "当前 v"+updater.NormalizeVersion(Version)).FontSize(11).TextColor(t.TextMuted).FontFeatures("tnum")
		})
		autoCheck := !v.draft.DisableAutoUpdateCheck
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.Switch(c.Key("auto-update-check"), &autoCheck).Label("启动时自动检查 GitHub 新版本").Disabled(v.saving).Changed() {
				v.draft.DisableAutoUpdateCheck = !autoCheck
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "启动时自动检查 GitHub 新版本").FontWeight(600)
				ui.Text(c, "非强制更新：仅在有新版时温和提示，不会自动安装或打断截图。").FontSize(12).TextColor(t.TextMuted)
			})
		})

		u := &s.update
		if u.status != "" {
			color := t.TextMuted
			switch {
			case strings.Contains(u.status, "校验"), strings.Contains(u.status, "最新版本"):
				color = brand.Success(t.Dark)
			case u.available:
				color = brand.Ink(c)
			}
			ui.Text(c, u.status).FontSize(12).TextColor(color)
		}
		if u.errText != "" {
			ui.Text(c, u.errText).FontSize(12).TextColor(t.Danger)
		}
		if u.available && u.release != nil {
			if summary := updater.SummaryLines(u.release.Body, 4); summary != "" {
				ui.Text(c, summary).FontSize(12).TextColor(t.TextMuted).MaxLines(4)
			}
		}
		if u.downloading {
			pct := float64(0)
			if u.progress.Total > 0 {
				pct = float64(u.progress.Done) / float64(u.progress.Total)
				if pct > 1 {
					pct = 1
				}
			}
			ui.Progress(c.Key("update-progress"), pct).FillWidth()
			if u.progress.Total > 0 {
				ui.Text(c, fmt.Sprintf("已下载 %.1f / %.1f MB（%.0f%%）",
					float64(u.progress.Done)/(1024*1024),
					float64(u.progress.Total)/(1024*1024),
					pct*100)).FontSize(11).TextColor(t.TextMuted).FontFeatures("tnum")
			}
		}

		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			checkLabel := "检查更新"
			if u.checking {
				checkLabel = "检查中…"
			}
			if brand.GlassButton(c, ui.Button(c.Key("check-updates"), checkLabel)).Disabled(u.checking || u.downloading).Clicked() {
				s.checkForUpdates(true)
			}
			if u.available && u.release != nil {
				if u.downloading {
					if brand.GlassButton(c, ui.Button(c.Key("cancel-update-dl"), "取消下载")).Clicked() {
						s.cancelUpdateDownload()
					}
				} else if u.downloadedPath != "" {
					if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
						if ui.PrimaryButton(c.Key("run-update-installer"), "运行安装程序").Clicked() {
							s.openDownloadedUpdate()
						}
					} else if updater.InstallCommand(u.downloadedPath) != "" {
						if ui.PrimaryButton(c.Key("copy-update-cmd"), "复制安装命令").Clicked() {
							s.copyUpdateInstallCommand()
						}
					}
					if brand.GlassButton(c, ui.Button(c.Key("reveal-update-file"), "打开所在文件夹")).Clicked() {
						mygo.Shell.ShowItemInFolder(u.downloadedPath)
					}
				} else if u.release.Asset != nil {
					if ui.PrimaryButton(c.Key("download-update"), "下载安装包").Clicked() {
						s.startUpdateDownload()
					}
				}
				if brand.GlassButton(c, ui.Button(c.Key("open-release-page"), "查看发布页")).Clicked() {
					s.openUpdateReleasePage()
				}
				if !s.isUpdateSkipped(u.release.Version) {
					if brand.GlassButton(c, ui.Button(c.Key("skip-update"), "忽略此版本")).Clicked() {
						s.skipAvailableUpdate()
					}
				}
			}
		})
	})
}
