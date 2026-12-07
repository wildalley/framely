//go:build linux

package editor

import (
	"image"
	"math"
	"os"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo"
)

var (
	xcbOnce sync.Once
	xcbOK   bool

	xcbConnect                   func(displayName uintptr, screenp *int32) unsafe.Pointer
	xcbConnectionHasError        func(conn unsafe.Pointer) int32
	xcbDisconnect                func(conn unsafe.Pointer)
	xcbGetSetup                  func(conn unsafe.Pointer) unsafe.Pointer
	xcbInternAtom                func(conn unsafe.Pointer, onlyIfExists uint8, nameLen uint16, name string) uint32
	xcbInternAtomReply           func(conn unsafe.Pointer, cookie uint32, errPtr *unsafe.Pointer) unsafe.Pointer
	xcbGetProperty               func(conn unsafe.Pointer, del uint8, win, prop, typ, longOff, longLen uint32) uint32
	xcbGetPropertyReply          func(conn unsafe.Pointer, cookie uint32, errPtr *unsafe.Pointer) unsafe.Pointer
	xcbGetPropertyValue          func(reply unsafe.Pointer) unsafe.Pointer
	xcbGetPropertyValueLength    func(reply unsafe.Pointer) int32
	xcbGetGeometry               func(conn unsafe.Pointer, drawable uint32) uint32
	xcbGetGeometryReply          func(conn unsafe.Pointer, cookie uint32, errPtr *unsafe.Pointer) unsafe.Pointer
	xcbTranslateCoordinates      func(conn unsafe.Pointer, srcWin, dstWin uint32, srcX, srcY int16) uint32
	xcbTranslateCoordinatesReply func(conn unsafe.Pointer, cookie uint32, errPtr *unsafe.Pointer) unsafe.Pointer
	xcbFree                      func(ptr unsafe.Pointer)
)

func loadXCB() bool {
	xcbOnce.Do(func() {
		xcb, err := purego.Dlopen("libxcb.so.1", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		libc, err := purego.Dlopen("libc.so.6", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		freeSym, err := purego.Dlsym(libc, "free")
		if err != nil || freeSym == 0 {
			return
		}
		purego.RegisterFunc(&xcbFree, freeSym)
		bind := func(fn any, name string) bool {
			sym, err := purego.Dlsym(xcb, name)
			if err != nil || sym == 0 {
				return false
			}
			purego.RegisterFunc(fn, sym)
			return true
		}
		if !bind(&xcbConnect, "xcb_connect") ||
			!bind(&xcbConnectionHasError, "xcb_connection_has_error") ||
			!bind(&xcbDisconnect, "xcb_disconnect") ||
			!bind(&xcbGetSetup, "xcb_get_setup") ||
			!bind(&xcbInternAtom, "xcb_intern_atom") ||
			!bind(&xcbInternAtomReply, "xcb_intern_atom_reply") ||
			!bind(&xcbGetProperty, "xcb_get_property") ||
			!bind(&xcbGetPropertyReply, "xcb_get_property_reply") ||
			!bind(&xcbGetPropertyValue, "xcb_get_property_value") ||
			!bind(&xcbGetPropertyValueLength, "xcb_get_property_value_length") ||
			!bind(&xcbGetGeometry, "xcb_get_geometry") ||
			!bind(&xcbGetGeometryReply, "xcb_get_geometry_reply") ||
			!bind(&xcbTranslateCoordinates, "xcb_translate_coordinates") ||
			!bind(&xcbTranslateCoordinatesReply, "xcb_translate_coordinates_reply") {
			return
		}
		xcbOK = true
	})
	return xcbOK
}

// detectX11Windows queries EWMH _NET_CLIENT_LIST_STACKING over an isolated XCB
// connection (zero subprocesses, thread-safe, never triggers Xlib error exits)
// and returns visible top-level windows in top-to-bottom Z-order in DIPs.
func detectX11Windows(displays []mygo.Display) []image.Rectangle {
	if !loadXCB() {
		return nil
	}
	var screenNum int32
	conn := xcbConnect(0, &screenNum)
	if conn == nil {
		return nil
	}
	defer xcbDisconnect(conn)
	if xcbConnectionHasError(conn) != 0 {
		return nil
	}
	root := xcbRootWindow(conn)
	if root == 0 {
		return nil
	}
	intern := func(name string) uint32 {
		cookie := xcbInternAtom(conn, 1, uint16(len(name)), name)
		reply := xcbInternAtomReply(conn, cookie, nil)
		if reply == nil {
			return 0
		}
		defer xcbFree(reply)
		return *(*uint32)(unsafe.Add(reply, 8))
	}
	propU32s := func(win, atom uint32, maxWords uint32) []uint32 {
		if atom == 0 {
			return nil
		}
		cookie := xcbGetProperty(conn, 0, win, atom, 0, 0, maxWords)
		reply := xcbGetPropertyReply(conn, cookie, nil)
		if reply == nil {
			return nil
		}
		defer xcbFree(reply)
		nBytes := int(xcbGetPropertyValueLength(reply))
		if nBytes < 4 {
			return nil
		}
		valPtr := xcbGetPropertyValue(reply)
		if valPtr == nil {
			return nil
		}
		n := nBytes / 4
		src := unsafe.Slice((*uint32)(valPtr), n)
		out := make([]uint32, n)
		copy(out, src)
		return out
	}

	atomStacking := intern("_NET_CLIENT_LIST_STACKING")
	atomCurDesktop := intern("_NET_CURRENT_DESKTOP")
	atomWMDesktop := intern("_NET_WM_DESKTOP")
	atomWMPID := intern("_NET_WM_PID")
	atomWMState := intern("_NET_WM_STATE")
	atomHidden := intern("_NET_WM_STATE_HIDDEN")
	atomFrameExtents := intern("_NET_FRAME_EXTENTS")

	clients := propU32s(root, atomStacking, 256)
	if len(clients) == 0 {
		return nil
	}
	var curDesktop uint32
	hasCurDesktop := false
	if cur := propU32s(root, atomCurDesktop, 1); len(cur) == 1 {
		curDesktop = cur[0]
		hasCurDesktop = true
	}
	selfPID := uint32(os.Getpid())

	// _NET_CLIENT_LIST_STACKING is bottom-to-top; iterate in reverse for top-to-bottom Z-order.
	var phys []image.Rectangle
	for i := len(clients) - 1; i >= 0; i-- {
		w := clients[i]
		if w == 0 {
			continue
		}
		if pids := propU32s(w, atomWMPID, 1); len(pids) == 1 && pids[0] == selfPID {
			continue
		}
		if hasCurDesktop {
			if desk := propU32s(w, atomWMDesktop, 1); len(desk) == 1 && desk[0] != 0xffffffff && desk[0] != curDesktop {
				continue
			}
		}
		if atomHidden != 0 {
			hidden := false
			for _, st := range propU32s(w, atomWMState, 16) {
				if st == atomHidden {
					hidden = true
					break
				}
			}
			if hidden {
				continue
			}
		}
		geoCookie := xcbGetGeometry(conn, w)
		geoReply := xcbGetGeometryReply(conn, geoCookie, nil)
		if geoReply == nil {
			continue
		}
		gw := int(*(*uint16)(unsafe.Add(geoReply, 16)))
		gh := int(*(*uint16)(unsafe.Add(geoReply, 18)))
		xcbFree(geoReply)
		if gw < 24 || gh < 24 {
			continue
		}
		trCookie := xcbTranslateCoordinates(conn, w, root, 0, 0)
		trReply := xcbTranslateCoordinatesReply(conn, trCookie, nil)
		if trReply == nil {
			continue
		}
		rx := int(*(*int16)(unsafe.Add(trReply, 12)))
		ry := int(*(*int16)(unsafe.Add(trReply, 14)))
		xcbFree(trReply)

		// Include window-manager decorations when reported via _NET_FRAME_EXTENTS
		// (left, right, top, bottom).
		x0, y0, x1, y1 := rx, ry, rx+gw, ry+gh
		if ext := propU32s(w, atomFrameExtents, 4); len(ext) == 4 {
			x0 -= int(ext[0])
			x1 += int(ext[1])
			y0 -= int(ext[2])
			y1 += int(ext[3])
		}
		if x1-x0 >= 24 && y1-y0 >= 24 {
			phys = append(phys, image.Rect(x0, y0, x1, y1))
		}
	}
	return mapX11RectsToDIPs(phys, displays)
}

func xcbRootWindow(conn unsafe.Pointer) uint32 {
	setup := xcbGetSetup(conn)
	if setup == nil {
		return 0
	}
	vendorLen := uintptr(*(*uint16)(unsafe.Add(setup, 24)))
	rootsLen := *(*uint8)(unsafe.Add(setup, 28))
	formatsLen := uintptr(*(*uint8)(unsafe.Add(setup, 29)))
	if rootsLen == 0 {
		return 0
	}
	vendorPad := (vendorLen + 3) &^ 3
	firstScreen := unsafe.Add(setup, 40+vendorPad+formatsLen*8)
	return *(*uint32)(firstScreen)
}

func mapX11RectsToDIPs(phys []image.Rectangle, displays []mygo.Display) []image.Rectangle {
	if len(phys) == 0 || len(displays) == 0 {
		return phys
	}
	out := make([]image.Rectangle, 0, len(phys))
	for _, pr := range phys {
		mapped := false
		for _, d := range displays {
			pd := physicalDisplay(d)
			clip := pr.Intersect(pd)
			if clip.Dx() < 24 || clip.Dy() < 24 {
				continue
			}
			scale := d.ScaleFactor
			if scale <= 0 {
				scale = 1
			}
			x0 := d.Bounds.X + int(math.Round(float64(clip.Min.X-pd.Min.X)/scale))
			y0 := d.Bounds.Y + int(math.Round(float64(clip.Min.Y-pd.Min.Y)/scale))
			x1 := d.Bounds.X + int(math.Round(float64(clip.Max.X-pd.Min.X)/scale))
			y1 := d.Bounds.Y + int(math.Round(float64(clip.Max.Y-pd.Min.Y)/scale))
			r := image.Rect(x0, y0, x1, y1)
			if r.Dx() >= 24 && r.Dy() >= 24 {
				out = append(out, r)
				mapped = true
			}
		}
		if !mapped {
			out = append(out, pr)
		}
	}
	return out
}
