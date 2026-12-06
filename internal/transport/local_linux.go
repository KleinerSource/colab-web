//go:build linux

package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
)

type boundedErrBuf struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func (b *boundedErrBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.max <= 0 {
		return len(p), nil
	}
	if b.buf.Len()+len(p) > b.max {
		keep := b.max - len(p)
		if keep <= 0 {
			b.buf.Reset()
			if len(p) > b.max {
				b.buf.Write(p[len(p)-b.max:])
			} else {
				b.buf.Write(p)
			}
			return len(p), nil
		}
		cur := b.buf.Bytes()
		b.buf.Reset()
		b.buf.Write(cur[len(cur)-keep:])
	}
	return b.buf.Write(p)
}

func (b *boundedErrBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func execLocalShell(ctx context.Context, command string, stdin io.Reader) (string, string, error) {
	return execLocalBinary(ctx, "bash", []string{"-lc", command}, stdin)
}

func execLocalBinary(ctx context.Context, binPath string, args []string, stdin io.Reader) (string, string, error) {
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 1 {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if stdin != nil {
		cmd.Stdin = stdin
	}
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func openLocalCommandStream(ctx context.Context, command string) (*sshpool.CommandStream, error) {
	return openLocalExecStream(ctx, "bash", []string{"-lc", command})
}

func openLocalBinaryStream(ctx context.Context, binPath string, args []string) (*sshpool.CommandStream, error) {
	return openLocalExecStream(ctx, binPath, args)
}

func openLocalExecStream(ctx context.Context, name string, args []string) (*sshpool.CommandStream, error) {
	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil && cmd.Process.Pid > 1 {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = 2 * time.Second

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, err
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		procCancel()
		return nil, err
	}
	errBuf := &boundedErrBuf{max: 16 * 1024}
	cmd.Stderr = errBuf

	if err := cmd.Start(); err != nil {
		_ = stdinPipe.Close()
		procCancel()
		return nil, err
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
		close(waitDone)
	}()

	var waitOnce sync.Once
	var waitErr error
	waitFn := func() error {
		waitOnce.Do(func() {
			waitErr = <-waitDone
		})
		return waitErr
	}

	var closeOnce sync.Once
	closeFn := func() {
		closeOnce.Do(func() {
			_ = stdinPipe.Close()
			select {
			case <-waitDone:
			case <-time.After(400 * time.Millisecond):
				if cmd.Process != nil && cmd.Process.Pid > 1 {
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				}
				select {
				case <-waitDone:
				case <-time.After(400 * time.Millisecond):
					procCancel()
				}
			}
			procCancel()
		})
	}

	watchCtx, stopWatch := context.WithCancel(context.Background())
	go func() {
		select {
		case <-ctx.Done():
			closeFn()
		case <-watchCtx.Done():
		}
	}()

	return &sshpool.CommandStream{
		Stdout:         stdoutPipe,
		StderrSnapshot: errBuf.String,
		Wait: func() error {
			err := waitFn()
			stopWatch()
			return err
		},
		Close: func() {
			stopWatch()
			closeFn()
		},
	}, nil
}

type limitedLocalReadCloser struct {
	io.Reader
	f *os.File
}

func (l *limitedLocalReadCloser) Close() error {
	return l.f.Close()
}

func openLocalReadStream(remotePath string) (int64, io.ReadCloser, func(), error) {
	f, err := os.Open(remotePath)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("无法读取本地文件 %s: %w", remotePath, err)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return 0, nil, nil, fmt.Errorf("无法读取本地文件 %s: %w", remotePath, err)
	}
	if st.IsDir() {
		_ = f.Close()
		return 0, nil, nil, errors.New("暂不支持直接下载整个目录，请先使用「打包 ZIP」后下载")
	}

	size := st.Size()
	var rc io.ReadCloser = f
	if st.Mode().IsRegular() && size > 0 {
		rc = &limitedLocalReadCloser{
			Reader: io.LimitReader(f, size),
			f:      f,
		}
	}
	var closeOnce sync.Once
	releaseFn := func() {
		closeOnce.Do(func() {
			_ = rc.Close()
		})
	}
	return size, rc, releaseFn, nil
}

func openLocalWriteStream(ctx context.Context, remotePath string, r io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(remotePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".jasna-upload-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, r); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, remotePath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func probeLocalNode(ctx context.Context) (nodes.ProbeSummary, error) {
	_ = ctx
	sum := probeLocalHostFallback()
	sum.Online = true
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		sum.HomeDir = home
	}
	if raw, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, ln := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			k, v, ok := strings.Cut(ln, "=")
			if !ok {
				continue
			}
			if k == "PRETTY_NAME" {
				sum.OSInfo = strings.Trim(strings.TrimSpace(v), `"`)
				break
			}
		}
	}
	if sum.Arch == "" {
		sum.Arch = runtime.GOARCH
	}
	return sum, nil
}
