package colab

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/config"
)

func TestExecRunnerValidateSafeArgs(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"dev1":{"name":"dev1","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          "nonexistent-colab-binary-for-test",
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	runner := NewExecRunner(store)

	// 1. Bare ssh without -s must be rejected
	if _, err := runner.Run(context.Background(), RunOptions{}, "ssh"); err == nil || !strings.Contains(err.Error(), "无会话名称") {
		t.Fatalf("expected bare colab ssh to be rejected, got err=%v", err)
	}

	// 2. ssh targeting missing session must be rejected
	if _, err := runner.Run(context.Background(), RunOptions{}, "ssh", "-s", "missing"); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session ssh to be rejected, got err=%v", err)
	}

	// 3. ssh with --rm on existing session must be rejected
	if _, err := runner.Run(context.Background(), RunOptions{}, "ssh", "-s", "dev1", "--rm"); err == nil || !strings.Contains(err.Error(), "--rm") {
		t.Fatalf("expected ssh --rm to be rejected, got err=%v", err)
	}

	// 4. colab run must be unconditionally rejected
	if _, err := runner.Run(context.Background(), RunOptions{}, "run", "script.py"); err == nil || !strings.Contains(err.Error(), "已禁止调用 colab run") {
		t.Fatalf("expected colab run without --keep to be rejected, got err=%v", err)
	}
	if err := runner.validateSafeArgs([]string{"run", "--keep", "script.py"}); err == nil || !strings.Contains(err.Error(), "已禁止调用 colab run") {
		t.Fatalf("expected colab run --keep to also be rejected, got %v", err)
	}

	// 6. ssh -s dev1 when dev1 exists in sessions.json passes validation
	if err := runner.validateSafeArgs([]string{"ssh", "--proxy-mode", "-s", "dev1"}); err != nil {
		t.Fatalf("expected ssh for existing local session to pass validateSafeArgs, got %v", err)
	}
}

func TestExecRunnerDefaultTimeoutAndEnvOverrides(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })

	t.Setenv("COLAB_CLI_REQUEST_TIMEOUT", "")
	env := store.BuildSubprocessEnvForAccount("")
	hasDefaultTimeout := false
	for _, entry := range env {
		if entry == "COLAB_CLI_REQUEST_TIMEOUT=300" {
			hasDefaultTimeout = true
			break
		}
	}
	if !hasDefaultTimeout {
		t.Fatalf("expected COLAB_CLI_REQUEST_TIMEOUT=300 in subprocess env when unset")
	}

	merged := mergeSubprocessEnv(env, map[string]string{
		"COLAB_CLI_ASSIGN_RETRIES":  "0",
		"colab_cli_request_timeout": "450",
	})
	var timeoutCount int
	var gotAssignRetries, gotTimeout string
	for _, entry := range merged {
		if k, v, ok := strings.Cut(entry, "="); ok {
			switch strings.ToUpper(k) {
			case "COLAB_CLI_REQUEST_TIMEOUT":
				timeoutCount++
				gotTimeout = v
			case "COLAB_CLI_ASSIGN_RETRIES":
				gotAssignRetries = v
			}
		}
	}
	if timeoutCount != 1 || gotTimeout != "450" || gotAssignRetries != "0" {
		t.Fatalf("unexpected merged env values: timeoutCount=%d timeout=%q assignRetries=%q", timeoutCount, gotTimeout, gotAssignRetries)
	}
}

func init() {
	mode := os.Getenv("GO_WANT_COLAB_RUNNER_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "stream":
		fmt.Println("line-out-1")
		fmt.Fprintln(os.Stderr, "line-err-1")
		os.Exit(0)
	case "hang":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "grandchild":
		time.Sleep(8 * time.Second)
		os.Exit(0)
	case "parent-leak":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		cmd := exec.Command(exe)
		cmd.Env = append(os.Environ(), "GO_WANT_COLAB_RUNNER_HELPER=grandchild")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Printf("parent-done pid=%d\n", cmd.Process.Pid)
		os.Exit(0)
	}
}

func TestExecRunnerRunStreamStreamingCancelAndLeakedPipe(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          exe,
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := NewExecRunner(store)

	t.Run("captures stdout and stderr via RunStream", func(t *testing.T) {
		var mu sync.Mutex
		var lines []string
		res, err := runner.RunStream(
			context.Background(),
			RunOptions{EnvOverrides: map[string]string{"GO_WANT_COLAB_RUNNER_HELPER": "stream"}},
			func(stream, line string) {
				mu.Lock()
				lines = append(lines, stream+":"+line)
				mu.Unlock()
			},
			"helper-stream",
		)
		if err != nil {
			t.Fatalf("RunStream stream failed: %v", err)
		}
		if !strings.Contains(res.Stdout, "line-out-1") || !strings.Contains(res.Stderr, "line-err-1") {
			t.Fatalf("unexpected outputs: stdout=%q stderr=%q", res.Stdout, res.Stderr)
		}
		if len(lines) < 2 {
			t.Fatalf("expected streamed lines from both stdout and stderr, got %v", lines)
		}
	})

	t.Run("unblocks promptly when context cancels hanging child", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		t0 := time.Now()
		_, err := runner.RunStream(
			ctx,
			RunOptions{EnvOverrides: map[string]string{"GO_WANT_COLAB_RUNNER_HELPER": "hang"}},
			nil,
			"helper-hang",
		)
		if err == nil {
			t.Fatal("expected error when hanging command is cancelled")
		}
		if elapsed := time.Since(t0); elapsed > 5*time.Second {
			t.Fatalf("RunStream took too long to unblock after cancel: %v", elapsed)
		}
	})

	t.Run("unblocks within WaitDelay even if grandchild inherits stdout", func(t *testing.T) {
		t0 := time.Now()
		res, err := runner.RunStream(
			context.Background(),
			RunOptions{EnvOverrides: map[string]string{"GO_WANT_COLAB_RUNNER_HELPER": "parent-leak"}},
			nil,
			"helper-leak",
		)
		// WaitDelay error or nil depending on platform timing, but must NOT hang 8s waiting for grandchild.
		_ = err
		if !strings.Contains(res.Stdout, "parent-done") {
			t.Fatalf("expected parent output before WaitDelay, got stdout=%q", res.Stdout)
		}
		for _, field := range strings.Fields(res.Stdout) {
			if pidStr, ok := strings.CutPrefix(field, "pid="); ok {
				if pid, convErr := strconv.Atoi(pidStr); convErr == nil && pid > 0 {
					if proc, findErr := os.FindProcess(pid); findErr == nil {
						_ = proc.Kill()
						_, _ = proc.Wait()
					}
				}
			}
		}
		if elapsed := time.Since(t0); elapsed > 5500*time.Millisecond {
			t.Fatalf("RunStream hung waiting for grandchild pipe handle: %v", elapsed)
		}
	})
}
