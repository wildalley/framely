package capture

import (
	"bytes"
	"encoding/binary"
	"io"
	"path/filepath"
	"slices"
	"testing"
)

func TestRecordingStatusProtocol(t *testing.T) {
	for _, tc := range []struct {
		json  string
		valid bool
	}{
		{`{"finished":true,"elapsedMs":2000,"frames":120,"captured":100,"repeated":20,"fps":60,"width":1920,"height":1080,"encoder":"mpeg4"}`, true},
		{`{"fps":60,"frames":1,"repeated":2}`, false},
		{`{"fps":60,"captured":-1}`, false},
		{`{"fps":999}`, false},
		{`{"fps":60,"width":999999999}`, false},
		{`{"fps":60,"audioReceived":4}`, false},
		{`{`, false},
	} {
		header := make([]byte, 16)
		copy(header, "SPR1")
		binary.LittleEndian.PutUint32(header[4:], uint32(len(tc.json)))
		frame, reply, err := readStreamPacket(io.MultiReader(bytes.NewReader(header), bytes.NewBufferString(tc.json)))
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.json, err)
		}
		if tc.valid && (reply != nil || frame.pixels != nil || frame.status == nil || !frame.status.Finished) {
			t.Fatal("status treated as pixels")
		}
	}
}
func TestRecordingOptions(t *testing.T) {
	o := RecordingOptions{Path: filepath.Join(t.TempDir(), "video.mp4"), FPS: 60, MaxEdge: 1920}
	args, err := o.Arguments()
	if err != nil || slices.Contains(args, "--audio") {
		t.Fatalf("video-only options: %v, %v", args, err)
	}
	o.Audio = RecordingPlayback | RecordingMicrophone
	args, err = o.Arguments()
	if RecordingAudioSupported() {
		if err != nil || !slices.Equal(args[len(args)-2:], []string{"--audio", "3"}) {
			t.Fatalf("mixed audio options: %v, %v", args, err)
		}
	} else if err == nil {
		t.Fatal("audio enabled on an unsupported platform")
	}
	o.Audio = 4
	if _, err := o.Arguments(); err == nil {
		t.Fatal("unknown audio source")
	}
	o.Audio = 0
	o.LiveMicrophone = true
	args, err = o.Arguments()
	if RecordingAudioSupported() && (err != nil || !slices.Equal(args[len(args)-2:], []string{"--audio", "4"})) {
		t.Fatalf("live microphone with initial audio off: %v, %v", args, err)
	}
	o.LiveMicrophone = false
	o.FPS = 120
	if _, err := o.Arguments(); err == nil {
		t.Fatal("unbounded frame rate")
	}
}
