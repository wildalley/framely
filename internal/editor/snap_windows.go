//go:build windows

package editor

import (
	"context"
	"image"
	"math"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

const (
	gwlExStyle              = ^uintptr(19) // -20 (GWL_EXSTYLE)
	wsExToolWindow          = 0x00000080
	dwmwaExtendedFrameBound = 9
	dwmwaCloaked            = 14
)

// detectNativeWindows returns visible top-level window bounds in desktop DIPs
// (Z-order top to bottom), excluding Framely's own windows.
func detectNativeWindows(_ context.Context, displays []mygo.Display) []image.Rectangle {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	user32 := syscall.NewLazyDLL("user32.dll")
	dwmapi := syscall.NewLazyDLL("dwmapi.dll")

	if setThreadDPI := user32.NewProc("SetThreadDpiAwarenessContext"); setThreadDPI.Find() == nil {
		previous, _, _ := setThreadDPI.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
		if previous != 0 {
			defer setThreadDPI.Call(previous)
		}
	}

	enumWindows := user32.NewProc("EnumWindows")
	isVisible := user32.NewProc("IsWindowVisible")
	isIconic := user32.NewProc("IsIconic")
	getWindowRect := user32.NewProc("GetWindowRect")
	getWindowLong := user32.NewProc("GetWindowLongW")
	getWindowPID := user32.NewProc("GetWindowThreadProcessId")
	dwmGetAttr := dwmapi.NewProc("DwmGetWindowAttribute")

	selfPID := uint32(os.Getpid())
	var phys []image.Rectangle

	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		if r, _, _ := isVisible.Call(hwnd); r == 0 {
			return 1
		}
		if r, _, _ := isIconic.Call(hwnd); r != 0 {
			return 1
		}
		var pid uint32
		_, _, _ = getWindowPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		if pid == selfPID {
			return 1
		}
		exStyle, _, _ := getWindowLong.Call(hwnd, gwlExStyle)
		if exStyle&wsExToolWindow != 0 {
			return 1
		}
		var cloaked uint32
		if hr, _, _ := dwmGetAttr.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked)); hr == 0 && cloaked != 0 {
			return 1
		}
		var rc winRect
		hr, _, _ := dwmGetAttr.Call(hwnd, dwmwaExtendedFrameBound, uintptr(unsafe.Pointer(&rc)), unsafe.Sizeof(rc))
		if hr != 0 {
			if ok, _, _ := getWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ok == 0 {
				return 1
			}
		}
		rect := image.Rect(int(rc.Left), int(rc.Top), int(rc.Right), int(rc.Bottom))
		if rect.Dx() >= 24 && rect.Dy() >= 24 {
			phys = append(phys, rect)
		}
		return 1
	})

	_, _, _ = enumWindows.Call(cb, 0)
	if len(phys) == 0 {
		return nil
	}

	// Map physical pixel rectangles into each intersecting display's DIP space
	// so mixed-DPI multi-monitor setups and cross-monitor windows stay aligned.
	out := make([]image.Rectangle, 0, len(phys))
	for _, pr := range phys {
		if len(displays) == 0 {
			out = append(out, pr)
			continue
		}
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
			d := displays[0]
			pd := physicalDisplay(d)
			scale := d.ScaleFactor
			if scale <= 0 {
				scale = 1
			}
			x0 := d.Bounds.X + int(math.Round(float64(pr.Min.X-pd.Min.X)/scale))
			y0 := d.Bounds.Y + int(math.Round(float64(pr.Min.Y-pd.Min.Y)/scale))
			x1 := d.Bounds.X + int(math.Round(float64(pr.Max.X-pd.Min.X)/scale))
			y1 := d.Bounds.Y + int(math.Round(float64(pr.Max.Y-pd.Min.Y)/scale))
			r := image.Rect(x0, y0, x1, y1)
			if r.Dx() >= 24 && r.Dy() >= 24 {
				out = append(out, r)
			}
		}
	}
	return out
}
