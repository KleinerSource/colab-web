//go:build !linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func flockFile(_ *os.File, _, _ bool) error {
	return nil
}

func flockWait(_ *os.File, _ bool, _ time.Duration) error {
	return nil
}

func flockWaitCtx(ctx context.Context, _ *os.File, _ bool) error {
	if ctx != nil {
		return ctx.Err()
	}
	return nil
}

func isFileLockHeld(_ string) bool {
	return false
}

func diskFreeBytes(_ string) (uint64, error) {
	return 0, nil
}

func diskUsageBytes(_ string) (total, used, free uint64, err error) {
	return 0, 0, 0, nil
}

func readMountedDisks(_ string) []DiskMountInfo {
	return nil
}

func readMemoryGB() (usedGB, totalGB float64) {
	return 0, 0
}

func readCPUUsage() (cores int, usagePct float64) {
	return 0, 0
}

func readProcStatSample() (cores int, total, idle uint64, ok bool) {
	return 0, 0, 0, false
}

func fileInode(_ os.FileInfo) uint64 {
	return 0
}

func killProcessGroup(_ int, _ syscall.Signal) error {
	return nil
}

func isRootUser() bool {
	return true
}

func fileStatSig(p string) string {
	info, err := os.Stat(p)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().Unix())
}

func isMountPoint(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func fileStatSigJasnaSh(p string) string {
	return fileStatSig(p)
}

func countHeldProcessSlots(_ string) int {
	return 0
}

func isInstallLockHeld(_ string) bool {
	return false
}

func configureProcessGroupKill(_ *exec.Cmd) {}

func detectRunningJasnaProcesses(_ string) []string {
	return nil
}

func launchDetachedWorker(_ string, _ ...string) (int, error) {
	return 0, fmt.Errorf("detached worker unsupported on non-linux")
}

func isProcessAlive(_ int) bool {
	return false
}

func killProcessTree(_ int, _ syscall.Signal) error {
	return nil
}

func ignoreSIGHUP() {}

func isTerminalFile(_ *os.File) bool {
	return false
}

func startProcessPTY(_ *exec.Cmd, _, _ int) (*os.File, error) {
	return nil, fmt.Errorf("pty unsupported on non-linux")
}

func interruptProcessGroup(_ int) {}
