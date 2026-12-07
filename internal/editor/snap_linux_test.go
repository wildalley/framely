//go:build linux

package editor

import (
	"bufio"
	"context"
	"image"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestParseNiriWindowRectsFiltersActiveWorkspacesAndOrdersFloatingFirst(t *testing.T) {
	outputs := []byte(`{"DP-1":{"logical":{"x":1920,"y":0,"width":2560,"height":1440}}}`)
	workspaces := []byte(`[
		{"id":1,"output":"DP-1","is_active":true},
		{"id":2,"output":"DP-1","is_active":false}
	]`)
	windows := []byte(`[
		{"pid":100,"workspace_id":1,"is_floating":false,"layout":{"window_size":[1200,900],"tile_pos_in_workspace_view":[40.0,60.0],"window_offset_in_tile":[0,0]}},
		{"pid":101,"workspace_id":1,"is_floating":true,"is_focused":true,"layout":{"window_size":[400,300],"tile_pos_in_workspace_view":[200.0,150.0],"window_offset_in_tile":[0,0]}},
		{"pid":999,"workspace_id":1,"layout":{"window_size":[500,400],"tile_pos_in_workspace_view":[10.0,10.0]}},
		{"pid":200,"workspace_id":2,"layout":{"window_size":[800,600],"tile_pos_in_workspace_view":[0,0]}}
	]`)
	got := parseNiriWindowRects(windows, workspaces, outputs, 999)
	if len(got) != 2 {
		t.Fatalf("got %d windows (%v), want 2", len(got), got)
	}
	wantFloating := image.Rect(2120, 150, 2520, 450)
	wantTiled := image.Rect(1960, 60, 3160, 960)
	if got[0] != wantFloating || got[1] != wantTiled {
		t.Fatalf("got %v, want [%v %v]", got, wantFloating, wantTiled)
	}
}

func TestNiriSocketRequestReadsDirectIPC(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "niri.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		if line == "\"Windows\"\n" {
			_, _ = conn.Write([]byte(`{"Ok":{"Windows":[{"pid":42}]}}` + "\n"))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := niriSocketRequest(ctx, sock, "Windows")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `[{"pid":42}]` {
		t.Fatalf("got %s", string(got))
	}
}

func TestParseSwayTreeRectsFiltersActiveWorkspacesAndOrdersFloatingFirst(t *testing.T) {
	tree := []byte(`{
		"type":"root",
		"nodes":[
			{"type":"output","name":"__i3","nodes":[{"type":"workspace","name":"__i3_scratch","nodes":[{"type":"con","pid":50,"app_id":"hidden","visible":true,"rect":{"x":0,"y":0,"width":200,"height":200}}]}]},
			{"type":"output","name":"DP-1","current_workspace":"1","nodes":[
				{"type":"workspace","name":"1","visible":true,"nodes":[
					{"type":"con","pid":100,"app_id":"firefox","visible":true,"rect":{"x":0,"y":30,"width":1000,"height":800}},
					{"type":"con","pid":999,"app_id":"framely","visible":true,"rect":{"x":50,"y":50,"width":400,"height":300}}
				],"floating_nodes":[
					{"type":"floating_con","pid":101,"app_id":"dialog","visible":true,"rect":{"x":300,"y":200,"width":360,"height":240}}
				]},
				{"type":"workspace","name":"2","visible":false,"nodes":[
					{"type":"con","pid":102,"app_id":"term","visible":true,"rect":{"x":0,"y":30,"width":800,"height":600}}
				]}
			]}
		]
	}`)
	got := parseSwayTreeRects(tree, 999)
	if len(got) != 2 {
		t.Fatalf("got %d windows (%v), want 2", len(got), got)
	}
	wantFloating := image.Rect(300, 200, 660, 440)
	wantTiled := image.Rect(0, 30, 1000, 830)
	if got[0] != wantFloating || got[1] != wantTiled {
		t.Fatalf("got %v, want [%v %v]", got, wantFloating, wantTiled)
	}
}

func TestMapX11RectsToDIPsMixedDPI(t *testing.T) {
	displays := []mygo.Display{
		{Bounds: mygo.Rectangle{X: 0, Y: 0, Width: 1280, Height: 720}, ScaleFactor: 2},
		{Bounds: mygo.Rectangle{X: 1280, Y: 0, Width: 1920, Height: 1080}, ScaleFactor: 1},
	}
	// Physical rect inside display 0 (2x): [200, 100, 1000, 700] -> DIP [100, 50, 500, 350].
	got := mapX11RectsToDIPs([]image.Rectangle{image.Rect(200, 100, 1000, 700)}, displays)
	if len(got) != 1 || got[0] != image.Rect(100, 50, 500, 350) {
		t.Fatalf("got %v, want [(100,50)-(500,350)]", got)
	}
}
