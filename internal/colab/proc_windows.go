//go:build windows

package colab

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

func configureSubprocessCancel(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		pid := cmd.Process.Pid
		if pid > 0 {
			killCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			tk := exec.CommandContext(killCtx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
			tk.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
			err := tk.Run()
			cancel()
			if err == nil {
				return nil
			}
		}
		return cmd.Process.Kill()
	}
}

func detachSubprocessTTY(_ *exec.Cmd) {}

func driveMountSubprocessEnvOverrides() map[string]string {
	return nil
}
