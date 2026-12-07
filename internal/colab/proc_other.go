//go:build !windows

package colab

import "os/exec"

func configureSubprocessCancel(_ *exec.Cmd) {}
