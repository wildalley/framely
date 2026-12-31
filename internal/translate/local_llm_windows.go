//go:build windows

package translate

import (
	"os/exec"
	"syscall"
)

func configureLocalLLMProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
