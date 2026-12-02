//go:build !windows && !(linux && cgo)

package desktop

func trimNativeMemory() {}
