//go:build !windows

package translate

import "os/exec"

func configureLocalLLMProcess(*exec.Cmd) {}
