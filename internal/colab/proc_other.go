//go:build !windows

package colab

import (
	"os/exec"
	"syscall"
)

func configureSubprocessCancel(_ *exec.Cmd) {}

func detachSubprocessTTY(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return
	}
	cmd.SysProcAttr.Setsid = true
}
