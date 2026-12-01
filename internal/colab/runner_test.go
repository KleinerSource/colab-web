package colab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"colab-web/internal/config"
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

	// 4. colab run without --keep must be rejected
	if _, err := runner.Run(context.Background(), RunOptions{}, "run", "script.py"); err == nil || !strings.Contains(err.Error(), "--keep") {
		t.Fatalf("expected colab run without --keep to be rejected, got err=%v", err)
	}

	// 5. colab run with --keep passes validation (only fails later on nonexistent binary)
	if err := runner.validateSafeArgs([]string{"run", "--keep", "script.py"}); err != nil {
		t.Fatalf("expected colab run --keep to pass validateSafeArgs, got %v", err)
	}

	// 6. ssh -s dev1 when dev1 exists in sessions.json passes validation
	if err := runner.validateSafeArgs([]string{"ssh", "--proxy-mode", "-s", "dev1"}); err != nil {
		t.Fatalf("expected ssh for existing local session to pass validateSafeArgs, got %v", err)
	}
}
