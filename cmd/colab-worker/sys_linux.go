//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

func flockFile(f *os.File, exclusive, nonBlocking bool) error {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if nonBlocking {
		how |= syscall.LOCK_NB
	}
	return syscall.Flock(int(f.Fd()), how)
}

func flockWait(f *os.File, exclusive bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := flockFile(f, exclusive, true)
		if err == nil {
			return nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("等待文件锁超时")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func flockWaitCtx(ctx context.Context, f *os.File, exclusive bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := flockFile(f, exclusive, true)
		if err == nil {
			return nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func isFileLockHeld(lockPath string) bool {
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	err = flockFile(f, false, true)
	return err == syscall.EWOULDBLOCK || err == syscall.EAGAIN
}

func diskFreeBytes(p string) (uint64, error) {
	_, _, free, err := diskUsageBytes(p)
	return free, err
}

func diskUsageBytes(p string) (total, used, free uint64, err error) {
	var st syscall.Statfs_t
	if err = syscall.Statfs(p, &st); err != nil {
		return 0, 0, 0, err
	}
	bsize := uint64(st.Bsize)
	total = st.Blocks * bsize
	free = st.Bavail * bsize
	rawFree := st.Bfree * bsize
	if total >= rawFree {
		used = total - rawFree
	}
	return total, used, free, nil
}

func readMountedDisks(primaryTarget string) []DiskMountInfo {
	var raw []byte
	var err error
	for _, mntFile := range []string{"/proc/mounts", "/etc/mtab"} {
		raw, err = os.ReadFile(mntFile)
		if err == nil && len(raw) > 0 {
			break
		}
	}
	entries := parseProcMounts(string(raw))
	statDev := func(p string) (uint64, bool) {
		info, sErr := os.Stat(p)
		if sErr != nil {
			return 0, false
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
			return uint64(st.Dev), true
		}
		return 0, false
	}
	canonDev := func(dev string) string {
		if resolved, rErr := filepath.EvalSymlinks(dev); rErr == nil && resolved != "" {
			return resolved
		}
		return dev
	}
	return collectDiskMounts(entries, primaryTarget, statDev, canonDev, diskUsageBytes)
}

func readMemoryGB() (usedGB, totalGB float64) {
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	return parseMeminfoGB(string(raw))
}

func readCPUUsage() (cores int, usagePct float64) {
	cores = runtime.NumCPU()
	if raw1, err := os.ReadFile("/proc/stat"); err == nil {
		if t1, i1, ok1 := parseProcStatCPU(string(raw1)); ok1 {
			time.Sleep(80 * time.Millisecond)
			if raw2, err2 := os.ReadFile("/proc/stat"); err2 == nil {
				if t2, i2, ok2 := parseProcStatCPU(string(raw2)); ok2 && t2 > t1 {
					return cores, computeCPUDeltaPercent(t1, i1, t2, i2)
				}
			}
		}
	}
	if loadRaw, err := os.ReadFile("/proc/loadavg"); err == nil && cores > 0 {
		fields := strings.Fields(string(loadRaw))
		if len(fields) > 0 {
			if load1m, convErr := strconv.ParseFloat(fields[0], 64); convErr == nil {
				pct := load1m / float64(cores) * 100.0
				if pct < 0 {
					pct = 0
				} else if pct > 100 {
					pct = 100
				}
				return cores, float64(int(pct*10+0.5)) / 10
			}
		}
	}
	return cores, 0
}

func readProcStatSample() (cores int, total, idle uint64, ok bool) {
	cores = runtime.NumCPU()
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cores, 0, 0, false
	}
	total, idle, ok = parseProcStatCPU(string(raw))
	return cores, total, idle, ok
}

func fileInode(info os.FileInfo) uint64 {
	if info == nil {
		return 0
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return st.Ino
	}
	return 0
}

func killProcessGroup(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return nil
	}
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid != pid || pid == syscall.Getpgrp() {
		return nil
	}
	return syscall.Kill(-pid, sig)
}

func isRootUser() bool {
	return os.Geteuid() == 0
}

func fileStatSig(p string) string {
	info, err := os.Stat(p)
	if err != nil {
		return ""
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		return fmt.Sprintf("%d:%d:%d:%d", st.Dev, st.Ino, st.Size, st.Mtim.Sec)
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().Unix())
}

func isMountPoint(p string) bool {
	fi, err := os.Lstat(p)
	if err != nil || !fi.IsDir() {
		return false
	}
	parent := filepath.Dir(p)
	pfi, err := os.Lstat(parent)
	if err != nil {
		return false
	}
	st1, ok1 := fi.Sys().(*syscall.Stat_t)
	st2, ok2 := pfi.Sys().(*syscall.Stat_t)
	if ok1 && ok2 && st1 != nil && st2 != nil {
		return st1.Dev != st2.Dev
	}
	return false
}

func countHeldProcessSlots(jasnaRoot string) int {
	if jasnaRoot == "" {
		return 0
	}
	locksDir := filepath.Join(jasnaRoot, "locks")
	held := 0
	for i := 1; i <= maxWorkerConcurrent; i++ {
		slotPath := filepath.Join(locksDir, fmt.Sprintf("slot-%d.lock", i))
		f, err := os.OpenFile(slotPath, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		lockErr := flockFile(f, true, true)
		if lockErr == syscall.EWOULDBLOCK || lockErr == syscall.EAGAIN {
			held++
		}
		_ = f.Close()
	}
	return held
}

func isKeySlotLockHeld(jasnaRoot, keyID string) bool {
	if jasnaRoot == "" {
		return false
	}
	locksDir := filepath.Join(jasnaRoot, "locks")
	prefix := sanitizeKeySlotLockPrefix(keyID)
	for i := 1; i <= 3; i++ {
		slotPath := filepath.Join(locksDir, fmt.Sprintf("%s-slot-%d.lock", prefix, i))
		f, err := os.OpenFile(slotPath, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		lockErr := flockFile(f, true, true)
		_ = f.Close()
		if lockErr == syscall.EWOULDBLOCK || lockErr == syscall.EAGAIN {
			return true
		}
	}
	return false
}

func isInstallLockHeld(jasnaRoot string) bool {
	if jasnaRoot == "" {
		return false
	}
	lockPath := filepath.Join(jasnaRoot, "install.lock")
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	err = flockFile(f, false, true)
	return err == syscall.EWOULDBLOCK || err == syscall.EAGAIN
}

func configureProcessGroupKill(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 1 {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
}

func detectRunningJasnaProcesses(jasnaRoot string) []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	procs := make(map[int]procSnapshot)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, convErr := strconv.Atoi(e.Name())
		if convErr != nil || pid <= 0 {
			continue
		}
		var state byte
		var ppid int
		if statRaw, sErr := os.ReadFile(filepath.Join("/proc", e.Name(), "stat")); sErr == nil {
			if st, p, ok := parseProcStatMeta(string(statRaw)); ok {
				state = st
				ppid = p
			}
		}
		raw, rErr := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		var parts []string
		if rErr == nil && len(raw) > 0 {
			for _, tok := range strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00") {
				if tok != "" {
					parts = append(parts, tok)
				}
			}
		}
		procs[pid] = procSnapshot{
			PID:   pid,
			PPID:  ppid,
			State: state,
			Parts: parts,
		}
	}
	_ = jasnaRoot
	return detectRunningJasnaFromSnapshots(procs, os.Getpid(), os.Getppid())
}

func launchDetachedWorker(logPath string, args ...string) (int, error) {
	if len(args) == 0 {
		return 0, fmt.Errorf("launchDetachedWorker: empty args")
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return 0, err
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(selfExePath(), args...)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if startErr := cmd.Start(); startErr != nil {
		_ = logFile.Close()
		return 0, startErr
	}
	_ = logFile.Close()
	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
		_ = cmd.Process.Release()
	}
	return pid, nil
}

func isProcessAlive(pid int) bool {
	if pid <= 1 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	if statRaw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if st, _, ok := parseProcStatMeta(string(statRaw)); ok && st == 'Z' {
			return false
		}
	}
	return true
}

func killProcessTree(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return nil
	}
	if err := syscall.Kill(-pid, sig); err == nil || err == syscall.ESRCH {
		return nil
	}
	if err := syscall.Kill(pid, sig); err != nil && err != syscall.ESRCH {
		return err
	}
	return nil
}

func ignoreSIGHUP() {
	signal.Ignore(syscall.SIGHUP)
}

func isTerminalFile(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

func openLinuxPTY(rows, cols int) (*os.File, *os.File, error) {
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = ptmx.Close()
		}
	}()

	var unlock int32
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), unix.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); errno != 0 {
		return nil, nil, errno
	}
	var ptn uint32
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), unix.TIOCGPTN, uintptr(unsafe.Pointer(&ptn))); errno != 0 {
		return nil, nil, errno
	}

	ptsName := "/dev/pts/" + strconv.Itoa(int(ptn))
	pts, err := os.OpenFile(ptsName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	_ = resizeLinuxPTY(ptmx, rows, cols)
	cleanup = false
	return ptmx, pts, nil
}

func resizeLinuxPTY(ptmx *os.File, rows, cols int) error {
	if ptmx == nil || rows <= 0 || cols <= 0 {
		return nil
	}
	ws := unix.Winsize{
		Row: uint16(rows),
		Col: uint16(cols),
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, ptmx.Fd(), unix.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
	if errno != 0 {
		return errno
	}
	return nil
}

func startProcessPTY(cmd *exec.Cmd, rows, cols int) (*os.File, error) {
	ptmx, pts, err := openLinuxPTY(rows, cols)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errPTYUnavailable, err)
	}
	cmd.Stdin = pts
	cmd.Stdout = pts
	cmd.Stderr = pts
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// Setsid creates a new session and process group (pgid == pid), which already satisfies
	// process-group kill (-pid). Combining Setpgid=true with Setsid=true fails with EPERM on Linux.
	cmd.SysProcAttr.Setpgid = false
	cmd.SysProcAttr.Pgid = 0
	cmd.SysProcAttr.Setsid = true
	cmd.SysProcAttr.Setctty = true
	cmd.SysProcAttr.Ctty = 0

	hasTerm := false
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "TERM=") {
			hasTerm = true
			break
		}
	}
	if !hasTerm {
		if cmd.Env == nil {
			cmd.Env = append(os.Environ(), "TERM=xterm-256color")
		} else {
			cmd.Env = append(cmd.Env, "TERM=xterm-256color")
		}
	}

	if err := cmd.Start(); err != nil {
		_ = pts.Close()
		_ = ptmx.Close()
		return nil, err
	}
	_ = pts.Close()
	return ptmx, nil
}

func interruptProcessGroup(pid int) {
	if pid <= 1 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGINT)
	_ = syscall.Kill(pid, syscall.SIGINT)
}
