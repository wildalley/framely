//go:build linux && cgo

package desktop

/*
#ifdef __GLIBC__
#include <malloc.h>
#endif

static void framely_trim_c_heap(void) {
#ifdef __GLIBC__
	malloc_trim(0);
#endif
}
*/
import "C"

func trimNativeMemory() {
	C.framely_trim_c_heap()
}
