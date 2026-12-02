//go:build linux

package editor

import (
	"context"
	"encoding/json"
	"image"
	"math"
	"os"
	"os/exec"
	"time"

	"github.com/egoist/mygo"
)

// detectNativeWindows queries visible window geometry in desktop DIPs on
// compositors that expose it (niri, Hyprland). On other desktops it returns nil
// cleanly and visual edge-based region snapping handles detection.
func detectNativeWindows(ctx context.Context, _ []mygo.Display) []image.Rectangle {
	qctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if os.Getenv("NIRI_SOCKET") != "" {
		if rects := detectNiriWindows(qctx); len(rects) > 0 {
			return rects
		}
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		if rects := detectHyprlandWindows(qctx); len(rects) > 0 {
			return rects
		}
	}
	return nil
}

func detectNiriWindows(ctx context.Context) []image.Rectangle {
	winOut, err := exec.CommandContext(ctx, "niri", "msg", "--json", "windows").Output()
	if err != nil {
		return nil
	}
	wsOut, err := exec.CommandContext(ctx, "niri", "msg", "--json", "workspaces").Output()
	if err != nil {
		return nil
	}
	outOut, err := exec.CommandContext(ctx, "niri", "msg", "--json", "outputs").Output()
	if err != nil {
		return nil
	}
	return parseNiriWindowRects(winOut, wsOut, outOut, os.Getpid())
}

func parseNiriWindowRects(winJSON, wsJSON, outJSON []byte, selfPID int) []image.Rectangle {
	type niriOutput struct {
		Logical *struct {
			X      int `json:"x"`
			Y      int `json:"y"`
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"logical"`
	}
	var outputs map[string]niriOutput
	if json.Unmarshal(outJSON, &outputs) != nil {
		return nil
	}
	type niriWorkspace struct {
		ID       uint64 `json:"id"`
		Output   string `json:"output"`
		IsActive bool   `json:"is_active"`
	}
	var workspaces []niriWorkspace
	if json.Unmarshal(wsJSON, &workspaces) != nil {
		return nil
	}
	activeOutput := make(map[uint64]image.Point)
	for _, ws := range workspaces {
		if !ws.IsActive {
			continue
		}
		if o, ok := outputs[ws.Output]; ok && o.Logical != nil {
			activeOutput[ws.ID] = image.Pt(o.Logical.X, o.Logical.Y)
		}
	}
	type niriWindow struct {
		PID         int     `json:"pid"`
		WorkspaceID *uint64 `json:"workspace_id"`
		IsFloating  bool    `json:"is_floating"`
		Layout      struct {
			WindowSize         [2]int      `json:"window_size"`
			TileSize           [2]float64  `json:"tile_size"`
			TilePosInView      *[2]float64 `json:"tile_pos_in_workspace_view"`
			WindowOffsetInTile [2]float64  `json:"window_offset_in_tile"`
		} `json:"layout"`
	}
	var wins []niriWindow
	if json.Unmarshal(winJSON, &wins) != nil {
		return nil
	}
	var rects []image.Rectangle
	for _, w := range wins {
		if w.PID == selfPID || w.WorkspaceID == nil || w.Layout.TilePosInView == nil {
			continue
		}
		origin, ok := activeOutput[*w.WorkspaceID]
		if !ok {
			continue
		}
		x := origin.X + int(math.Round(w.Layout.TilePosInView[0]+w.Layout.WindowOffsetInTile[0]))
		y := origin.Y + int(math.Round(w.Layout.TilePosInView[1]+w.Layout.WindowOffsetInTile[1]))
		ww := w.Layout.WindowSize[0]
		wh := w.Layout.WindowSize[1]
		if ww <= 0 {
			ww = int(math.Round(w.Layout.TileSize[0]))
		}
		if wh <= 0 {
			wh = int(math.Round(w.Layout.TileSize[1]))
		}
		if ww >= 24 && wh >= 24 {
			rects = append(rects, image.Rect(x, y, x+ww, y+wh))
		}
	}
	return rects
}

func detectHyprlandWindows(ctx context.Context) []image.Rectangle {
	clientOut, err := exec.CommandContext(ctx, "hyprctl", "clients", "-j").Output()
	if err != nil {
		return nil
	}
	monOut, err := exec.CommandContext(ctx, "hyprctl", "monitors", "-j").Output()
	if err != nil {
		return nil
	}
	var monitors []struct {
		ActiveWorkspace struct {
			ID int `json:"id"`
		} `json:"activeWorkspace"`
	}
	if json.Unmarshal(monOut, &monitors) != nil {
		return nil
	}
	activeWS := make(map[int]bool, len(monitors))
	for _, m := range monitors {
		activeWS[m.ActiveWorkspace.ID] = true
	}
	var clients []struct {
		At        [2]int `json:"at"`
		Size      [2]int `json:"size"`
		Hidden    bool   `json:"hidden"`
		Mapped    bool   `json:"mapped"`
		PID       int    `json:"pid"`
		Workspace struct {
			ID int `json:"id"`
		} `json:"workspace"`
	}
	if json.Unmarshal(clientOut, &clients) != nil {
		return nil
	}
	selfPID := os.Getpid()
	var rects []image.Rectangle
	for _, cl := range clients {
		if !cl.Mapped || cl.Hidden || cl.PID == selfPID || !activeWS[cl.Workspace.ID] {
			continue
		}
		if cl.Size[0] >= 24 && cl.Size[1] >= 24 {
			rects = append(rects, image.Rect(cl.At[0], cl.At[1], cl.At[0]+cl.Size[0], cl.At[1]+cl.Size[1]))
		}
	}
	return rects
}
