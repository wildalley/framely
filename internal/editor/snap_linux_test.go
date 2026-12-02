//go:build linux

package editor

import (
	"image"
	"testing"
)

func TestParseNiriWindowRectsFiltersActiveWorkspacesAndSelf(t *testing.T) {
	outputs := []byte(`{"DP-1":{"logical":{"x":1920,"y":0,"width":2560,"height":1440}}}`)
	workspaces := []byte(`[
		{"id":1,"output":"DP-1","is_active":true},
		{"id":2,"output":"DP-1","is_active":false}
	]`)
	windows := []byte(`[
		{"pid":100,"workspace_id":1,"layout":{"window_size":[1200,900],"tile_pos_in_workspace_view":[40.0,60.0],"window_offset_in_tile":[0,0]}},
		{"pid":999,"workspace_id":1,"layout":{"window_size":[500,400],"tile_pos_in_workspace_view":[10.0,10.0]}},
		{"pid":200,"workspace_id":2,"layout":{"window_size":[800,600],"tile_pos_in_workspace_view":[0,0]}}
	]`)
	got := parseNiriWindowRects(windows, workspaces, outputs, 999)
	if len(got) != 1 {
		t.Fatalf("got %d windows (%v), want 1", len(got), got)
	}
	want := image.Rect(1960, 60, 3160, 960)
	if got[0] != want {
		t.Fatalf("got %v, want %v", got[0], want)
	}
}
