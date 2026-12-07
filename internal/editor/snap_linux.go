//go:build linux

package editor

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"sort"
	"time"

	"github.com/egoist/mygo"
)

// detectNativeWindows queries visible window geometry in desktop DIPs
// (Z-order top to bottom) on compositors and display servers that expose it
// (niri, Hyprland, Sway, and pure X11). On other Wayland desktops it returns
// nil cleanly and visual edge-based region snapping handles detection.
func detectNativeWindows(ctx context.Context, displays []mygo.Display) []image.Rectangle {
	qctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if sock := os.Getenv("NIRI_SOCKET"); sock != "" {
		if rects := detectNiriWindows(qctx, sock); len(rects) > 0 {
			return rects
		}
	}
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		if rects := detectHyprlandWindows(qctx); len(rects) > 0 {
			return rects
		}
	}
	if sock := os.Getenv("SWAYSOCK"); sock != "" {
		if rects := detectSwayWindows(qctx, sock); len(rects) > 0 {
			return rects
		}
	}
	if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("DISPLAY") != "" {
		if rects := detectX11Windows(displays); len(rects) > 0 {
			return rects
		}
	}
	return nil
}

func niriSocketRequest(ctx context.Context, sock, req string) ([]byte, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write([]byte(`"` + req + `"` + "\n")); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, err
	}
	var env struct {
		Ok map[string]json.RawMessage `json:"Ok"`
	}
	if err := json.Unmarshal(line, &env); err != nil {
		return nil, err
	}
	payload, ok := env.Ok[req]
	if !ok {
		return nil, io.ErrUnexpectedEOF
	}
	return payload, nil
}

func detectNiriWindows(ctx context.Context, sock string) []image.Rectangle {
	winOut, err1 := niriSocketRequest(ctx, sock, "Windows")
	wsOut, err2 := niriSocketRequest(ctx, sock, "Workspaces")
	outOut, err3 := niriSocketRequest(ctx, sock, "Outputs")
	if err1 != nil || err2 != nil || err3 != nil {
		var err error
		if winOut, err = exec.CommandContext(ctx, "niri", "msg", "--json", "windows").Output(); err != nil {
			return nil
		}
		if wsOut, err = exec.CommandContext(ctx, "niri", "msg", "--json", "workspaces").Output(); err != nil {
			return nil
		}
		if outOut, err = exec.CommandContext(ctx, "niri", "msg", "--json", "outputs").Output(); err != nil {
			return nil
		}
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
		IsFocused   bool    `json:"is_focused"`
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
	// Floating windows render above tiled windows; focused floating windows sit on top.
	sort.SliceStable(wins, func(i, j int) bool {
		if wins[i].IsFloating != wins[j].IsFloating {
			return wins[i].IsFloating
		}
		if wins[i].IsFocused != wins[j].IsFocused {
			return wins[i].IsFocused
		}
		return false
	})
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
		At             [2]int `json:"at"`
		Size           [2]int `json:"size"`
		Floating       bool   `json:"floating"`
		Pinned         bool   `json:"pinned"`
		FocusHistoryID int    `json:"focusHistoryID"`
		Hidden         bool   `json:"hidden"`
		Mapped         bool   `json:"mapped"`
		PID            int    `json:"pid"`
		Workspace      struct {
			ID int `json:"id"`
		} `json:"workspace"`
	}
	if json.Unmarshal(clientOut, &clients) != nil {
		return nil
	}
	sort.SliceStable(clients, func(i, j int) bool {
		if clients[i].Pinned != clients[j].Pinned {
			return clients[i].Pinned
		}
		if clients[i].Floating != clients[j].Floating {
			return clients[i].Floating
		}
		return clients[i].FocusHistoryID < clients[j].FocusHistoryID
	})
	selfPID := os.Getpid()
	var rects []image.Rectangle
	for _, cl := range clients {
		if !cl.Mapped || cl.Hidden || cl.PID == selfPID || (!cl.Pinned && !activeWS[cl.Workspace.ID]) {
			continue
		}
		if cl.Size[0] >= 24 && cl.Size[1] >= 24 {
			rects = append(rects, image.Rect(cl.At[0], cl.At[1], cl.At[0]+cl.Size[0], cl.At[1]+cl.Size[1]))
		}
	}
	return rects
}

func detectSwayWindows(ctx context.Context, sock string) []image.Rectangle {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", sock)
	if err != nil {
		return nil
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	// i3/Sway IPC header: "i3-ipc" + uint32 payloadLen(0) + uint32 msgType(4 = GET_TREE).
	var req [14]byte
	copy(req[:6], "i3-ipc")
	binary.LittleEndian.PutUint32(req[6:10], 0)
	binary.LittleEndian.PutUint32(req[10:14], 4)
	if _, err := conn.Write(req[:]); err != nil {
		return nil
	}
	var hdr [14]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil || string(hdr[:6]) != "i3-ipc" {
		return nil
	}
	n := binary.LittleEndian.Uint32(hdr[6:10])
	if n == 0 || n > 8<<20 {
		return nil
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return nil
	}
	return parseSwayTreeRects(payload, os.Getpid())
}

type swayNode struct {
	Type          string     `json:"type"`
	Name          string     `json:"name"`
	PID           int        `json:"pid"`
	AppID         *string    `json:"app_id"`
	Window        *int       `json:"window"`
	Visible       bool       `json:"visible"`
	Focused       bool       `json:"focused"`
	CurrentWS     string     `json:"current_workspace"`
	Rect          swayRect   `json:"rect"`
	Nodes         []swayNode `json:"nodes"`
	FloatingNodes []swayNode `json:"floating_nodes"`
}

type swayRect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

func parseSwayTreeRects(treeJSON []byte, selfPID int) []image.Rectangle {
	var root swayNode
	if json.Unmarshal(treeJSON, &root) != nil {
		return nil
	}
	var floating, tiled []image.Rectangle
	var walk func(n *swayNode, inActiveWS bool, isFloating bool)
	walk = func(n *swayNode, inActiveWS bool, isFloating bool) {
		switch n.Type {
		case "output":
			if n.Name == "__i3" {
				return
			}
			for i := range n.Nodes {
				ws := &n.Nodes[i]
				if ws.Type == "workspace" {
					if ws.Name == n.CurrentWS || ws.Visible || ws.Focused {
						walk(ws, true, false)
					}
				} else {
					walk(ws, inActiveWS, false)
				}
			}
			return
		case "workspace":
			if !inActiveWS && !n.Visible && !n.Focused {
				return
			}
			inActiveWS = true
		}
		if inActiveWS && (n.Type == "con" || n.Type == "floating_con") && len(n.Nodes) == 0 && len(n.FloatingNodes) == 0 {
			isWindow := (n.AppID != nil && *n.AppID != "") || (n.Window != nil && *n.Window != 0)
			if isWindow && n.Visible && n.PID != selfPID && n.Rect.Width >= 24 && n.Rect.Height >= 24 {
				r := image.Rect(n.Rect.X, n.Rect.Y, n.Rect.X+n.Rect.Width, n.Rect.Y+n.Rect.Height)
				if isFloating || n.Type == "floating_con" {
					floating = append(floating, r)
				} else {
					tiled = append(tiled, r)
				}
			}
			return
		}
		for i := range n.FloatingNodes {
			walk(&n.FloatingNodes[i], inActiveWS, true)
		}
		for i := range n.Nodes {
			walk(&n.Nodes[i], inActiveWS, isFloating)
		}
	}
	walk(&root, false, false)
	return append(floating, tiled...)
}
