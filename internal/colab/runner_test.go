package colab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
