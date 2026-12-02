//go:build windows

package desktop

import "syscall"

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procGetCurrentProcess    = kernel32.NewProc("GetCurrentProcess")
	procGetProcessHeap       = kernel32.NewProc("GetProcessHeap")
	procHeapCompact          = kernel32.NewProc("HeapCompact")
	procSetProcessWorkingSet = kernel32.NewProc("SetProcessWorkingSetSize")
)

// trimNativeMemory compacts the Windows process heap and asks Windows to move
// unused working-set pages to the standby list (passing -1, -1 imposes no
// hard working-set limit so subsequent captures remain instantaneous).
func trimNativeMemory() {
	if heap, _, _ := procGetProcessHeap.Call(); heap != 0 {
		_, _, _ = procHeapCompact.Call(heap, 0)
	}
	if proc, _, _ := procGetCurrentProcess.Call(); proc != 0 {
		all := ^uintptr(0)
		_, _, _ = procSetProcessWorkingSet.Call(proc, all, all)
	}
}
