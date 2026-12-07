//go:build linux

package desktop

import (
	"sync"

	"github.com/ebitengine/purego"
)

var (
	libcTrimOnce sync.Once
	libcTrimFn   func(uintptr) int32
)

// trimNativeMemory calls glibc malloc_trim(0) via purego so CGO_ENABLED=0
// release builds still return freed GTK3/Cairo/GL C-heap arenas back to Linux.
func trimNativeMemory() {
	libcTrimOnce.Do(func() {
		lib, err := purego.Dlopen("libc.so.6", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		sym, err := purego.Dlsym(lib, "malloc_trim")
		if err != nil || sym == 0 {
			return
		}
		purego.RegisterFunc(&libcTrimFn, sym)
	})
	if libcTrimFn != nil {
		libcTrimFn(0)
	}
}
