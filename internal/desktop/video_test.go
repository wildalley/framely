package desktop

import (
	"context"
	"fmt"
	"image"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wildalley/framely/internal/brand"
	"github.com/wildalley/framely/internal/capture"
	"github.com/wildalley/framely/internal/config"
	"github.com/wildalley/framely/internal/recording"
)

func TestRecordingStreamOptionsPreserveDisplayCoordinates(t *testing.T) {
	recording := capture.RecordingOptions{Path: "/tmp/record.mp4", FPS: 60, MaxEdge: 1920}
	for _, bounds := range []mygo.Rectangle{
		{X: -1920, Y: 0, Width: 1920, Height: 1080},
		{X: 0, Y: -1440, Width: 2560, Height: 1440},
		{X: 0, Y: 0, Width: 1920, Height: 1080},
	} {
		options := recordingStreamOptions(mygo.Display{Bounds: bounds}, recording)
		want := image.Rect(bounds.X, bounds.Y, bounds.X+bounds.Width, bounds.Y+bounds.Height)
		if options.DisplayBounds != want || options.Recording == nil || *options.Recording != recording {
			t.Fatalf("recording lost display or encoder options: %+v", options)
		}
	}
}

func TestVideoControlsAtMinimumSize(t *testing.T) {
	for _, size := range [][2]int{{400, 340}, {480, 460}} {
		for _, dark := range []bool{false, true} {
			for _, state := range []string{"ready", "running", "paused", "saved"} {
				t.Run(fmt.Sprintf("%dx%d-%s-dark-%t", size[0], size[1], state, dark), func(t *testing.T) {
					v := newVideoWindow(&application{ctx: context.Background(), cfg: config.Config{RecordDir: "/home/user/Videos/ScreenPin"}}, context.Background(), func() {})
					v.running = state == "running" || state == "paused"
					v.paused = state == "paused"
					if state != "ready" {
						v.status = capture.RecordingStatus{Active: v.running, Paused: v.paused, Finished: state == "saved", Width: 1920, Height: 1080, FPS: 60, Encoder: "mpeg4", ElapsedMS: 10000, Frames: 600, Captured: 580, Repeated: 20}
					}
					if state == "saved" {
						v.path = "/home/user/Videos/录屏 2026-11-10.mp4"
					}
					tt := ui.NewTester(v.view, size[0], size[1])
					tt.SetDark(dark)
					button := "选择区域并开始…"
					if v.running {
						button = "结束并保存"
					} else if state == "saved" {
						button = "再次录屏"
					}
					r, ok := tt.Find(button)
					if !ok || r.Y+r.H > float32(size[1])+.5 || r.X+r.W > float32(size[0])+.5 {
						t.Fatalf("save/start control hidden: %+v", r)
					}
					if state == "ready" {
						if _, ok := tt.Find("/home/user/Videos/ScreenPin"); !ok {
							t.Fatal("default save location hidden")
						}
					}
					if state == "saved" {
						v.useGIFSource(v.path, 10)
						if err := tt.Click("转 GIF"); err != nil {
							t.Fatal(err)
						}
						r, ok := tt.Find("导出 GIF")
						if !ok || r.Y+r.H > float32(size[1])+.5 {
							t.Fatalf("GIF export unreachable: %+v", r)
						}
						saveShortcutPreview(t, tt, fmt.Sprintf("video-gif-%dx%d-dark-%t", size[0], size[1], dark))
					}
					saveShortcutPreview(t, tt, fmt.Sprintf("video-%dx%d-%s-dark-%t", size[0], size[1], state, dark))
				})
			}
		}
	}
}

func TestVideoShortcutIsRecordedIndependently(t *testing.T) {
	v := newShortcutSettings()
	tt := ui.NewTester(v.view, 660, 1100)
	if err := tt.Click("录制录屏快捷键"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Super|ui.Shift, ui.KeyR)
	if v.recording || v.draft.RecordShortcut != config.DefaultRecordShortcut || v.draft.CaptureShortcut != "Ctrl+Alt+A" {
		t.Fatalf("record action: %+v", v.draft)
	}
}

func TestVideoAudioControlsDefaultToPlaybackOnly(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := newVideoWindow(&application{}, context.Background(), func() {})
	if !v.playback || v.microphone {
		t.Fatal("new recordings should start with playback enabled and microphone disabled")
	}
	tt := ui.NewTester(v.view, 480, 460)
	if !capture.RecordingAudioSupported() {
		if _, ok := tt.Find("录制麦克风"); ok {
			t.Fatal("microphone control displayed on an unsupported platform")
		}
		return
	}
	if err := tt.Click("录制麦克风"); err != nil || !v.microphone {
		t.Fatalf("microphone did not enable: %v", err)
	}
	if err := tt.Click("录制系统播放声"); err != nil || v.playback || !v.microphone {
		t.Fatalf("playback did not toggle independently: %v", err)
	}
	if saved := loadRecordingSetup(); !saved.MutePlayback || !saved.Microphone {
		t.Fatal("the recording window did not save the audio defaults")
	}
}

func TestSavedRecordingSeparatesResultFromAudioOptions(t *testing.T) {
	if !capture.RecordingAudioSupported() {
		t.Skip("recording audio is unsupported on this platform")
	}
	v := newVideoWindow(&application{}, context.Background(), func() {})
	v.path = "/home/user/Videos/finished.mp4"
	v.status = capture.RecordingStatus{Finished: true, ElapsedMS: 1000}
	tt := ui.NewTester(v.view, 480, 500)
	if _, ok := tt.Find("录制麦克风"); ok {
		t.Fatal("audio settings appeared on a finished recording")
	}
	if _, ok := tt.Find("播放视频"); !ok {
		t.Fatal("finished recording has no playback action")
	}
	v.prepareRecording()
	tt.Frame()
	if _, ok := tt.Find("录制麦克风"); !ok {
		t.Fatal("new recording did not show audio options")
	}
}

func TestVideoTrayStatusShowsRecordingNotCapture(t *testing.T) {
	v := newVideoWindow(&application{ctx: context.Background()}, context.Background(), func() {})
	if v.trayStatus() != "" || (*videoWindow)(nil).trayStatus() != "" {
		t.Fatal("idle window reports activity")
	}
	v.busy = true
	if got := v.trayStatus(); got != "正在准备录屏…" {
		t.Fatal(got)
	}
	v.busy, v.running = false, true
	v.status.ElapsedMS = 83_400
	if got := v.trayStatus(); got != "● 正在录屏 · 01:23" {
		t.Fatal(got)
	}
	v.paused = true
	if got := v.trayStatus(); got != "录屏已暂停 · 01:23" {
		t.Fatal(got)
	}
	v.ending = true
	if got := v.trayStatus(); got != "正在保存录屏…" {
		t.Fatal(got)
	}
	v.running, v.paused, v.ending, v.exporting, v.gifProgress = false, false, false, true, .426
	if got := v.trayStatus(); got != "正在导出 GIF · 42%" {
		t.Fatal(got)
	}
	if clock(3_723_000) != "1:02:03" {
		t.Fatal(clock(3_723_000))
	}
}

func TestGIFTabValidatesAgainstVideoLength(t *testing.T) {
	v := newVideoWindow(&application{ctx: context.Background()}, context.Background(), func() {})
	v.tab = videoTabGIF
	tt := ui.NewTester(v.view, 400, 360)
	if _, ok := tt.Find("选择视频…"); !ok {
		t.Fatal("video chooser missing")
	}
	v.useGIFSource("/tmp/clip.mp4", 4.5)
	if v.gifDuration != "4.50" || v.gifStart != "0" {
		t.Fatal(v.gifDuration, v.gifStart)
	}
	v.gifStart = "5"
	v.exportGIF()
	if v.exporting || v.notice == "" {
		t.Fatal("start beyond the video accepted")
	}
}

func TestRecordBarStaysOutsideRegionAndShowsControls(t *testing.T) {
	barWidth := recordBarWidth()
	region := ui.Rect{X: 100, Y: 100, W: 1800, H: 1100}
	r, ok := barBeside(region, 2560, 1440, float32(barWidth), recordBarH)
	if !ok || r.Y < region.Y+region.H || r.X+r.W > 2560 || r.Y+r.H > 1440 {
		t.Fatalf("below: %+v %v", r, ok)
	}
	full := ui.Rect{X: 0, Y: 0, W: 2560, H: 1440}
	if _, ok := barBeside(full, 2560, 1440, float32(barWidth), recordBarH); ok {
		t.Fatal("bar placed over a full-screen recording")
	}
	for _, dark := range []bool{false, true} {
		for _, paused := range []bool{false, true} {
			v := newVideoWindow(&application{ctx: context.Background()}, context.Background(), func() {})
			v.running, v.paused, v.status.ElapsedMS = true, paused, 83_000
			tt := ui.NewTester(v.barView, barWidth, recordBarH)
			tt.SetDark(dark)
			for _, label := range []string{"01:23", "结束"} {
				if r, ok := tt.Find(label); !ok || r.X+r.W > float32(barWidth)+.5 {
					t.Fatalf("%s hidden: %+v", label, r)
				}
			}
			want := "暂停"
			if paused {
				want = "继续"
			}
			pauseRect, ok := tt.Find(want)
			if !ok {
				t.Fatalf("missing %s", want)
			}
			img := tt.Image()
			if got := img.RGBAAt(0, 0); got.A != 0 {
				t.Fatalf("bar corner should be transparent, got %+v", got)
			}
			if err := tt.Click(want); err != nil {
				t.Fatal(err)
			}
			after := tt.Image()
			topSample := after.RGBAAt(int(pauseRect.X+pauseRect.W/2), 4)
			bgSample := after.RGBAAt(20, 4)
			if topSample != bgSample {
				t.Fatalf("unexpected tooltip artifact above %s after click: got %+v, want %+v", want, topSample, bgSample)
			}
			saveShortcutPreview(t, tt, fmt.Sprintf("record-bar-paused-%t-dark-%t", paused, dark))
		}
	}
}

func TestRecordBarLongTimerAndSavingState(t *testing.T) {
	barWidth := recordBarWidth()
	for _, dark := range []bool{false, true} {
		v := newVideoWindow(&application{ctx: context.Background()}, context.Background(), func() {})
		v.running, v.status.ElapsedMS = true, 37_425_000
		tt := ui.NewTester(v.barView, barWidth, recordBarH)
		tt.SetDark(dark)
		pauseBefore, _ := tt.Find("暂停")
		for _, saving := range []bool{false, true} {
			v.ending = saving
			tt.Frame()
			state := "录制中"
			if saving {
				state = "正在保存…"
			}
			for _, label := range []string{state, "10:23:45", "暂停", "结束"} {
				r, ok := tt.Find(label)
				if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > float32(barWidth)+.5 || r.Y+r.H > recordBarH+.5 {
					t.Fatalf("%s saving=%v dark=%v hidden: %+v", label, saving, dark, r)
				}
			}
			if r, _ := tt.Find("暂停"); r != pauseBefore {
				t.Fatal("saving state moved actions")
			}
			saveShortcutPreview(t, tt, fmt.Sprintf("record-bar-saving-%t-dark-%t", saving, dark))
		}
	}
}

func TestRecordBarTogglesMicrophoneForCurrentRecording(t *testing.T) {
	if !capture.RecordingAudioSupported() {
		t.Skip("recording audio is unsupported on this platform")
	}
	v := newVideoWindow(&application{}, context.Background(), func() {})
	v.running, v.status.ElapsedMS = true, 37_425_000
	tt := ui.NewTester(v.barView, recordBarWidth(), recordBarH)
	pause, _ := tt.Find("暂停")
	for _, tc := range []struct {
		microphone bool
		paused     bool
		label      string
		control    string
	}{
		{false, false, "麦克风关", "暂停"},
		{true, false, "麦克风开", "暂停"},
		{true, true, "麦克风暂停", "继续"},
	} {
		v.micOn, v.paused = tc.microphone, tc.paused
		tt.Frame()
		label, ok := tt.Find(tc.label)
		if !ok || label.X+label.W > pause.X || label.Y+label.H > recordBarH {
			t.Fatalf("%s overlaps the recording controls: %+v", tc.label, label)
		}
		if action, ok := tt.Find(tc.control); !ok || action != pause {
			t.Fatalf("microphone status moved %s: %+v", tc.control, action)
		}
		if _, ok := tt.Find("10:23:45"); !ok {
			t.Fatal("microphone status hid the timer")
		}
	}
	v.micOn, v.paused = false, false
	tt.Frame()
	if err := tt.Click("麦克风关"); err != nil {
		t.Fatal(err)
	}
	select {
	case command := <-v.commands:
		if command != "mic-on" || !v.micPending || v.micOn {
			t.Fatalf("unexpected microphone request: %s, pending=%t, on=%t", command, v.micPending, v.micOn)
		}
	default:
		t.Fatal("microphone button did not send a command")
	}
	v.applyRecordingUpdate(recording.Update{Command: "mic-on"})
	tt.Frame()
	if err := tt.Click("麦克风开"); err != nil {
		t.Fatal(err)
	}
	select {
	case command := <-v.commands:
		if command != "mic-off" {
			t.Fatalf("unexpected microphone command %s", command)
		}
	default:
		t.Fatal("microphone button did not send a command")
	}
	v.applyRecordingUpdate(recording.Update{Command: "mic-off"})
	if v.micOn || v.micPending || v.microphone || v.app.recordingSetup.Microphone {
		t.Fatal("live microphone change leaked into the recording defaults")
	}
}

func TestRecordRegionFrameKeepsInteriorTransparent(t *testing.T) {
	if _, _, ok := regionFrameRect(ui.Rect{X: 0, Y: 0, W: 1920, H: 1080}, 1920, 1080); ok {
		t.Fatal("full-screen recording should not open a region border frame")
	}
	region := ui.Rect{X: 40, Y: 30, W: 240, H: 160}
	outer, hole, ok := regionFrameRect(region, 1920, 1080)
	if !ok {
		t.Fatal("expected region frame around sub-region")
	}
	v := newVideoWindow(&application{ctx: context.Background()}, context.Background(), func() {})
	v.running, v.frameHole = true, hole
	tt := ui.NewTester(v.frameView, int(outer.W), int(outer.H))
	img := tt.Image()
	if got := img.RGBAAt(1, 1); got.A == 0 {
		t.Fatalf("expected visible corner bracket at outer frame, got %+v", got)
	}
	for y := int(hole.Y); y < int(hole.Y+hole.H); y++ {
		for x := int(hole.X); x < int(hole.X+hole.W); x++ {
			if got := img.RGBAAt(x, y); got.A != 0 {
				t.Fatalf("frame contaminated hole at (%d,%d): %+v", x, y, got)
			}
		}
	}
	saveShortcutPreview(t, tt, "record-region-frame")
}

func TestGlassCountdownBadgeIsNotClippedAtRightOrBottom(t *testing.T) {
	defer brand.SetGlass(false)
	brand.SetGlass(true)

	v := newVideoWindow(&application{ctx: context.Background()}, context.Background(), func() {})
	v.countdownLeft = 3
	size := int(countdownBadgeSize)
	tt := ui.NewTester(v.countdownView, size, size)
	img := tt.Image()
	// Outer 2px border around all four sides must remain transparent (the circle
	// sits inside a 4px inset padding rather than overflowing right/bottom).
	for _, pt := range [][2]int{{size / 2, 1}, {size / 2, size - 2}, {1, size / 2}, {size - 2, size / 2}} {
		if got := img.RGBAAt(pt[0], pt[1]); got.A != 0 {
			t.Fatalf("countdown badge clipped at edge (%d,%d): %+v", pt[0], pt[1], got)
		}
	}
}
