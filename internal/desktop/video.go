package desktop

import (
	"context"
	"errors"
	"fmt"
	"github.com/wildalley/framely/internal/brand"
	"image"
	"log"
	"os"
	"path/filepath"
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/components"
	"github.com/wildalley/framely/internal/editor"
	"github.com/wildalley/framely/internal/recording"
)

type videoWindow struct {
	preview                                          *ui.Bitmap
	app                                              *application
	win                                              *mygo.Window
	ctx                                              context.Context
	cancel                                           context.CancelFunc
	closed, busy, running, paused, ending, exporting bool
	quitAfter                                        bool
	tab                                              int
	fps, quality, countdown                          string
	countdownLeft                                    int
	playback, microphone                             bool
	micOn, micPending, micError                      bool
	notice, path                                     string
	recoveryPath, diagnostic                         string
	errorDetails                                     bool
	openPath                                         func(string) error
	status                                           capture.RecordingStatus
	commands                                         chan string
	gifFPS, gifWidth, gifStart, gifDuration          string
	gifSource, gifResult                             string
	gifLength, gifProgress                           float64
	gifLow, gifHigh                                  float64
	gifErrors                                        map[string]string
	gifFrame                                         gifFramePreview
	choosing                                         bool
	exportCancel                                     context.CancelFunc
	traySecond                                       int64
	// bar is the floating control beside the recorded region, frame is the
	// click-through selection border, and countdownWin is the pre-record badge.
	bar, frame, countdownWin *mygo.Window
	frameHole                ui.Rect
}

const (
	videoTabRecord = 0
	videoTabGIF    = 1
)

func (s *application) RecordWithActivation(token string) {
	if s.ctx.Err() != nil || s.settings != nil && s.settings.recording {
		return
	}
	if s.video != nil && s.video.running {
		s.video.command("finish")
		return
	}
	if s.captureBusy || s.video != nil && (s.video.busy || s.video.exporting) {
		return
	}
	s.openVideo(videoTabRecord)
	if s.video != nil {
		s.video.startRecording(true, token, nil)
	}
}

// showVideoForSelection hands the screenshot region to the recording window.
func (s *application) showVideoForSelection(selection *editor.ScreenSelection) bool {
	if selection == nil {
		s.showVideo()
		return false
	}
	if s.captureBusy || s.video != nil && (s.video.busy || s.video.running || s.video.exporting) {
		return false
	}
	s.openVideo(videoTabRecord)
	if s.video != nil {
		s.video.startRecording(true, "", selection)
		return s.video.busy
	}
	return false
}

// recordDir is where recordings and GIFs go without a dialog.
func (s *application) recordDir() string { return s.recordDirFor(s.cfg.RecordDir) }

func (s *application) recordDirFor(configured string) string {
	if configured != "" {
		return configured
	}
	if videos, err := mygo.App.Path(mygo.PathVideos); err == nil && videos != "" {
		return filepath.Join(videos, brand.Name)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Videos", brand.Name)
}

// chooseRecordDir asks for a folder and saves it as the default at once, so
// the recording window and the settings window agree.
func (s *application) chooseRecordDir(parent *mygo.Window, done func(string)) {
	current := s.recordDir()
	s.worker(func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Title: "选择录屏保存位置", DefaultPath: current, Directory: true, CreateDirectories: true})
		s.dispatch(func() {
			if err != nil || len(paths) == 0 {
				if err != nil {
					s.notify("选择文件夹失败：" + err.Error())
				}
				return
			}
			next := s.cfg
			next.RecordDir = paths[0]
			if err := next.Save(); err != nil {
				s.notify(err.Error())
				return
			}
			s.cfg.RecordDir = paths[0]
			if s.settings != nil {
				s.settings.draft.RecordDir = paths[0]
				s.settings.win.Invalidate()
			}
			if s.video != nil {
				s.video.win.Invalidate()
			}
			if done != nil {
				done(paths[0])
			}
		})
	})
}

func (s *application) showVideo() {
	s.openVideo(videoTabRecord)
	if v := s.video; v != nil && !v.busy && !v.running && !v.exporting && v.path != "" {
		v.prepareRecording()
	}
}

// showGIF opens the GIF tab, asking for a video when none is loaded yet.
func (s *application) showGIF() {
	s.openVideo(videoTabGIF)
	if v := s.video; v != nil && !v.running && !v.busy && !v.exporting && v.gifSource == "" {
		v.chooseVideo()
	}
}

func (s *application) openVideo(tab int) {
	if s.video != nil {
		if !s.video.running && !s.video.busy {
			s.video.tab = tab
		}
		s.video.win.Show()
		s.video.win.Focus()
		s.video.win.Invalidate()
		return
	}
	if tab == videoTabRecord && s.captureBusy {
		s.notify("请先完成当前截图或长截图。")
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	v := newVideoWindow(s, ctx, cancel)
	v.gifFrame.load, v.gifFrame.run, v.gifFrame.later = videoPreviewAt, s.worker, v.later
	v.tab = tab
	v.win = mygo.NewWindow(mygo.WindowOptions{Title: brand.Title("录屏"), Width: 480, Height: 500, MinWidth: 400, MinHeight: 360, UseContentSize: true, AlwaysOnTop: true, Vibrancy: brand.WindowVibrancy(), Content: ui.View(v.view)})
	capture.ExcludeWindow(v.win.NativeHandle())
	s.video = v
	s.operations++
	v.win.OnClose(func(e *mygo.CloseEvent) {
		if v.running || v.busy {
			e.PreventDefault()
			if v.running {
				v.command("finish")
			} else {
				v.cancel()
			}
		}
	})
	v.win.OnClosed(func() {
		v.closed = true
		v.preview = nil
		v.cancelGIFPreview()
		v.gifFrame.bitmap = nil
		v.cancel()
		if v.exportCancel != nil {
			v.exportCancel()
		}
		if s.video == v {
			s.video = nil
		}
		s.operations--
		s.refreshTray()
		s.maybeQuit()
	})
}

func newVideoWindow(s *application, ctx context.Context, cancel context.CancelFunc) *videoWindow {
	setup := s.recordingSetup.normalized()
	return &videoWindow{
		app: s, ctx: ctx, cancel: cancel, fps: setup.FPS, quality: setup.Quality, countdown: countdownLabel(setup.Countdown),
		playback: !setup.MutePlayback, microphone: setup.Microphone,
		gifFPS: "15", gifWidth: "960", gifStart: "0", gifDuration: "10",
		commands: make(chan string, 4), traySecond: -1,
	}
}

func (v *videoWindow) prepareRecording() {
	v.tab = videoTabRecord
	v.path, v.preview, v.status = "", nil, capture.RecordingStatus{}
	v.notice, v.recoveryPath, v.diagnostic, v.errorDetails = "", "", "", false
	v.invalidate()
}

func (v *videoWindow) later(fn func()) {
	v.app.dispatch(func() {
		if !v.closed {
			fn()
			v.invalidate()
		}
	})
}

func (v *videoWindow) invalidate() {
	for _, window := range []*mygo.Window{v.win, v.bar, v.frame, v.countdownWin} {
		if window != nil && !window.IsDestroyed() {
			window.Invalidate()
		}
	}
}

func clock(ms int64) string {
	seconds := ms / 1000
	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}
	return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
}

// trayStatus describes the recording or export under way for the tray, or
// "" when there is none.
func (v *videoWindow) trayStatus() string {
	switch {
	case v == nil || v.closed:
		return ""
	case v.running && v.ending:
		return "正在保存录屏…"
	case v.running && v.paused:
		return "录屏已暂停 · " + clock(v.status.ElapsedMS)
	case v.running:
		return "● 正在录屏 · " + clock(v.status.ElapsedMS)
	case v.countdownLeft > 0:
		return fmt.Sprintf("倒计时 %d 秒…", v.countdownLeft)
	case v.busy:
		return "正在准备录屏…"
	case v.exporting:
		return fmt.Sprintf("正在导出 GIF · %d%%", int(v.gifProgress*100))
	}
	return ""
}

func (v *videoWindow) view(c *ui.Context) {
	panelTheme(c)
	if c.Shortcut(0, ui.KeyEscape) && !v.running && !v.busy && !v.exporting {
		v.win.Close()
		return
	}
	locked := v.running || v.busy
	t := c.Theme()
	if c.Vibrancy() {
		c.Root().Background(ui.Transparent)
	}
	root := ui.Column(c).Fill()
	brand.ApplyPanelBackdrop(c, root)
	root.Children(func() {
		hdr := ui.Column(c.Key("video-header")).FillWidth().Padding(14, 16, 10).Gap(10)
		brand.ApplyGlassBar(c, hdr, false, t.Background, t.Border)
		hdr.Children(func() {
			panelHeader(c, "屏幕录制", "区域录屏 · MP4 · 可转 GIF", func() {
				state := "就绪"
				switch {
				case v.ending:
					state = "正在保存…"
				case v.paused:
					state = "已暂停"
				case v.running:
					state = "录制中"
				case v.busy:
					state = "准备中"
				case v.exporting:
					state = "导出 GIF 中"
				case v.tab == videoTabRecord && v.path != "":
					state = "已保存"
				}
				badge := ui.Badge(c, state).Shrink(0)
				if v.running && !v.paused {
					badge.Background(brand.Signal).TextColor(ui.Hex("#FFFFFF"))
				}
			})
			if !locked {
				previous := v.tab
				ui.Tabs(c, &v.tab, "录制", "转 GIF")
				if previous != v.tab && v.tab == videoTabGIF && v.gifSource == "" && v.path != "" {
					v.useGIFSource(v.path, float64(v.status.ElapsedMS)/1000)
				} else if previous != v.tab {
					if v.tab == videoTabGIF {
						v.requestGIFPreview(v.gifLow)
					} else {
						v.cancelGIFPreview()
					}
				}
			}
		})
		ui.Scroll(c.Key("video-content")).Grow(1).MinHeight(0).FillWidth().Padding(14, 16).Gap(12).Children(func() {
			if locked || v.tab == videoTabRecord {
				v.recordView(c)
			} else {
				v.gifView(c)
			}
			if v.notice != "" {
				ui.Text(c, v.notice).FontSize(12).Selectable()
			}
			if v.recoveryPath != "" {
				ui.Text(c, v.recoveryPath).FontSize(12).MaxLines(2).Tooltip(v.recoveryPath).Selectable()
				ui.Row(c).Wrap().Gap(8).Children(func() {
					if ui.Button(c.Key("record-recovery-open"), "打开保留片段").Clicked() {
						v.openMediaPath(v.recoveryPath)
					}
					if ui.Button(c.Key("record-recovery-folder"), "打开片段文件夹").Clicked() {
						v.openMediaPath(filepath.Dir(v.recoveryPath))
					}
				})
			}
			if v.diagnostic != "" {
				ui.Row(c).Wrap().Gap(8).Children(func() {
					label := "查看错误详情"
					if v.errorDetails {
						label = "收起错误详情"
					}
					if ui.Button(c.Key("video-error-details"), label).Clicked() {
						v.errorDetails = !v.errorDetails
					}
					if v.errorDetails && ui.Button(c.Key("video-copy-error"), "复制错误详情").Clicked() {
						mygo.Clipboard.WriteText(v.diagnostic)
						c.Toast("已复制错误详情")
					}
				})
				if v.errorDetails {
					ui.Text(c, v.diagnostic).FontSize(12).MaxLines(4).Tooltip(v.diagnostic).Selectable()
				}
			}
		})
		footer := ui.Row(c.Key("video-footer")).FillWidth().Padding(10, 16).Gap(8).Justify(ui.End)
		brand.ApplyGlassBar(c, footer, true, t.Background, t.Border)
		footer.Children(func() {
			switch {
			case v.running:
				label := "暂停"
				if v.paused {
					label = "继续"
				}
				if ui.Button(c, label).Disabled(v.busy || v.ending).Clicked() {
					if v.paused {
						v.command("resume")
					} else {
						v.command("pause")
					}
				}
				if ui.PrimaryButton(c, "结束并保存").Disabled(v.busy || v.ending).Clicked() {
					v.command("finish")
				}
			case v.busy:
				if ui.Button(c, "取消").Clicked() {
					v.cancel()
				}
			case v.tab == videoTabGIF:
				if ui.Button(c, "关闭").Disabled(v.exporting).Clicked() {
					v.win.Close()
				}
				if v.exporting {
					if ui.Button(c, "取消导出").Clicked() && v.exportCancel != nil {
						v.exportCancel()
					}
				} else if ui.PrimaryButton(c, "导出 GIF").Disabled(v.gifSource == "" || v.choosing).Clicked() {
					v.exportGIF()
				}
			default:
				if ui.Button(c, "关闭").Disabled(v.exporting).Clicked() {
					v.win.Close()
				}
				if v.path != "" {
					if ui.PrimaryButton(c, "再次录屏").Disabled(v.exporting).Clicked() {
						v.start()
					}
					return
				}
				label := "选择区域并开始…"
				if v.app.recordingSetup.Selection != nil {
					label = "录制上次区域"
					if ui.Button(c, "重新选区…").Disabled(v.exporting).Clicked() {
						v.startRecording(false, "", nil)
					}
				}
				if ui.PrimaryButton(c, label).Disabled(v.exporting).Clicked() {
					v.start()
				}
			}
		})
	})
}

func (v *videoWindow) recordView(c *ui.Context) {
	muted := c.Theme().TextMuted
	if !v.running && !v.busy && v.path == "" {
		ui.Row(c).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "帧率").FontSize(12)
				ui.Select(c, &v.fps, []string{"30", "60"}).Label("录屏帧率").FillWidth().Disabled(v.exporting)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "最大分辨率").FontSize(12)
				ui.Select(c, &v.quality, []string{"720p", "1080p", "1440p", "4K"}).Label("录屏分辨率").FillWidth().Disabled(v.exporting)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, "倒计时").FontSize(12)
				if ui.Select(c, &v.countdown, []string{"无", "3 秒", "5 秒"}).Label("录屏倒计时").FillWidth().Disabled(v.exporting).Changed() {
					setup := v.app.recordingSetup
					setup.Countdown = countdownSeconds(v.countdown)
					if err := saveRecordingSetup(setup); err == nil {
						v.app.recordingSetup = setup
					}
				}
			})
		})
		if capture.RecordingAudioSupported() {
			ui.Column(c).Gap(4).Children(func() {
				ui.Checkbox(c.Key("record-playback"), &v.playback, "录制系统播放声").Disabled(v.exporting)
				ui.Checkbox(c.Key("record-microphone"), &v.microphone, "录制麦克风").Disabled(v.exporting)
				setup := v.app.recordingSetup
				if setup.MutePlayback != !v.playback || setup.Microphone != v.microphone {
					setup.MutePlayback, setup.Microphone = !v.playback, v.microphone
					if err := saveRecordingSetup(setup); err != nil {
						v.playback, v.microphone = !v.app.recordingSetup.MutePlayback, v.app.recordingSetup.Microphone
						c.Toast("无法保存录屏音频设置：" + err.Error())
						return
					}
					v.app.recordingSetup = setup
				}
			})
		}
		ui.Column(c).Gap(5).Children(func() {
			ui.Text(c, "保存位置").FontSize(12)
			dirCard := ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(8, 10).Radius(10)
			brand.ApplyGlassCard(c, dirCard, c.Theme().Surface, c.Theme().Border)
			dirCard.Children(func() {
				where := v.app.recordDir()
				if v.app.cfg.AskRecordPath {
					where = "每次询问（默认 " + where + "）"
				}
				ui.Text(c, where).FontSize(12).MaxLines(2).Grow(1).MinWidth(0).Tooltip(where).Selectable()
				if ui.Button(c.Key("record-dir"), "更改…").Disabled(v.exporting).Clicked() {
					v.app.chooseRecordDir(v.win, nil)
				}
			})
		})
		if selection := v.app.recordingSetup.Selection; selection != nil {
			ui.Text(c, fmt.Sprintf("上次区域 %d × %d · 将沿用同一显示器上的位置", selection.Region.Dx(), selection.Region.Dy())).FontSize(12).TextColor(muted)
		}
		ui.Text(c, "首次框选后自动记住区域，再次录制无需重选。结束后自动保存，也可从托盘暂停或结束。").FontSize(12).TextColor(muted)
	}
	if v.running || v.status.Finished {
		statsCard := ui.Column(c).FillWidth().Padding(10, 12).Gap(4).Radius(10)
		brand.ApplyGlassCard(c, statsCard, c.Theme().Surface, c.Theme().Border)
		statsCard.Children(func() {
			ui.Text(c, clock(v.status.ElapsedMS)).FontSize(32).FontWeight(500).FontFeatures("tnum")
			encoder := v.status.Encoder
			if encoder == "mpeg4" {
				encoder = "MPEG-4 软件编码"
			} else if encoder == "libx264" {
				encoder = "H.264 软件编码"
			} else if encoder != "" {
				encoder = "H.264 硬件编码 · " + encoder
			}
			ui.Text(c, encoder).FontSize(12)
			if v.running && capture.RecordingAudioSupported() {
				v.microphoneButton(c.Key("record-microphone-live"))
			}
			average := float64(0)
			if v.status.ElapsedMS > 0 {
				average = float64(v.status.Frames) * 1000 / float64(v.status.ElapsedMS)
			}
			ui.Text(c, fmt.Sprintf("%d × %d · 目标 %d fps · 编码平均 %.1f fps", v.status.Width, v.status.Height, v.status.FPS, average)).FontSize(12).TextColor(muted)
			ui.Text(c, fmt.Sprintf("已编码 %d 帧 · 复用静止画面 %d 帧 · 延迟丢帧 %d", v.status.Frames, v.status.Repeated, v.status.Missed)).FontSize(12).TextColor(muted)
		})
	}
	if v.path != "" && !v.running && !v.busy {
		savedCard := ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Radius(10)
		brand.ApplyGlassCard(c, savedCard, c.Theme().Surface, c.Theme().Border)
		savedCard.Children(func() {
			ui.Text(c, "视频已保存").FontWeight(600)
			if v.preview != nil {
				ui.Image(c, v.preview).Fit(ui.Contain).FillWidth().Height(140).Label("视频首帧预览")
			}
			ui.Text(c, v.path).FontSize(12).Selectable()
			ui.Row(c).Wrap().Gap(8).Children(func() {
				if ui.Button(c, "播放视频").Clicked() {
					v.openMediaPath(v.path)
				}
				if ui.Button(c, "打开文件夹").Clicked() {
					v.openMediaPath(filepath.Dir(v.path))
				}
				if ui.PrimaryButton(c.Key("to-gif"), "转为 GIF…").Disabled(v.exporting).Clicked() {
					v.useGIFSource(v.path, float64(v.status.ElapsedMS)/1000)
					v.tab = videoTabGIF
				}
			})
		})
	}
}


func (v *videoWindow) command(command string) {
	if !v.running || v.ending || (v.busy && command != "finish") {
		return
	}
	select {
	case v.commands <- command:
		v.busy = true
		if command == "finish" {
			v.ending = true
		}
		v.invalidate()
	default:
	}
}

// Preserve screen coordinates, including negative origins, so the portal can
// restore the grant for the display under the mouse instead of a global grant.
func recordingStreamOptions(display mygo.Display, recording capture.RecordingOptions) capture.StreamOptions {
	b := display.Bounds
	return capture.StreamOptions{
		DisplayBounds: image.Rect(b.X, b.Y, b.X+b.Width, b.Y+b.Height),
		Recording:     &recording,
	}
}

func (v *videoWindow) start() { v.startRecording(true, "", nil) }

func (v *videoWindow) startRecording(reuse bool, token string, selected *editor.ScreenSelection) {
	if v.closed || v.busy || v.running || v.exporting || v.app.captureBusy {
		return
	}
	if _, err := components.Find("framely-record"); err != nil {
		v.notice = err.Error()
		return
	}
	if v.ctx.Err() != nil {
		v.ctx, v.cancel = context.WithCancel(v.app.ctx)
	}
	v.commands = make(chan string, 4)
	setup := v.app.recordingSetup
	if selected != nil {
		setup.Selection = selected
	}
	var selection *editor.ScreenSelection
	if reuse && setup.Selection != nil {
		copy := *setup.Selection
		selection = &copy
	}
	setup.FPS, setup.Quality, setup.Countdown = v.fps, v.quality, countdownSeconds(v.countdown)
	setup.MutePlayback, setup.Microphone = !v.playback, v.microphone
	fps, _ := strconv.Atoi(v.fps)
	request := recordingRequest{
		setup: setup, selection: selection, fps: fps,
		maxEdge: map[string]int{"720p": 1280, "1080p": 1920, "1440p": 2560, "4K": 3840}[v.quality],
		dir:     v.app.recordDir(), ask: v.app.cfg.AskRecordPath, token: token, commands: v.commands,
	}
	v.busy, v.app.captureBusy = true, true
	v.notice = "正在连接共享来源…"
	v.app.refreshTray()
	ctx := v.ctx
	v.app.worker(func() { v.runRecording(ctx, request) })
}


// Copy errors before dispatch: worker locals may change before the UI executes.
func (v *videoWindow) report(err error) {
	if err == nil {
		return
	}
	message := err.Error()
	log.Print("recording: ", message)
	notice, path := recordingFailure(err)
	v.later(func() {
		v.diagnostic, v.errorDetails = message, false
		v.notice = notice
		if path != "" {
			v.recoveryPath = path
		}
		if v.running {
			v.quitAfter = false
		}
	})
}

func recordingFailure(err error) (notice, path string) {
	var recovery *recording.RecoveryError
	if errors.As(err, &recovery) && recovery.Path != "" {
		return "录制未能完成，已保留录制片段，可尝试播放或从文件夹中找回。", recovery.Path
	}
	return "录制未能完成，请重试。", ""
}

func (v *videoWindow) openMediaPath(path string) {
	open := v.openPath
	if open == nil {
		open = func(path string) error { return mygo.Shell.OpenPath(path) }
	}
	if err := open(path); err != nil {
		v.notice, v.diagnostic, v.errorDetails = "无法打开，请确认文件仍存在，并已安装可用的播放器或文件管理器。", err.Error(), false
	}
}

