package telemetry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

type spyRunner struct {
	mu    sync.Mutex
	calls [][]string
}

func (s *spyRunner) BuildCommandArgs(args ...string) []string { return args }
func (s *spyRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (s *spyRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, append([]string(nil), args...))
	s.mu.Unlock()
	return colab.RunResult{
		Stdout: sentinel + `{"hostname":"colab-vm","os_info":"Linux 6.1","python_version":"3.11.0","cpu_cores":8,"load_1m":0.5,"cpu_usage_percent":6.2,"ram_used_mb":1024,"ram_total_mb":12288,"disk_used_gb":20,"disk_total_gb":100,"uptime_sec":300,"drive_mounted":false,"gpus":[]}` + "\n",
	}, nil
}

func (s *spyRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return s.Run(ctx, opts, args...)
}

func TestCollectorNeverAutoCreatesOrCallsSSH(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"active1":{"name":"active1","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{}
	collector := NewCollector(runner, store)

	// 1. Missing session must be rejected without touching the runner
	if _, err := collector.Collect(context.Background(), "missing-g4", true); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session to be rejected, got err=%v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls for missing session, got %v", runner.calls)
	}

	// 2. Existing session must probe ONLY via `colab exec` and never invoke `colab ssh`
	tel, err := collector.Collect(context.Background(), "active1", true)
	if err != nil {
		t.Fatalf("unexpected Collect error: %v", err)
	}
	if tel.ProbeMethod != "exec" || len(runner.calls) != 1 || runner.calls[0][0] != "exec" {
		t.Fatalf("expected exclusive `colab exec` telemetry probe, got method=%q calls=%v", tel.ProbeMethod, runner.calls)
	}
}

func TestCollectorStaleWhileRevalidateAndInvalidate(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"active1":{"name":"active1","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{}
	collector := NewCollector(runner, store)
	collector.ttl = 20 * time.Millisecond
	defer collector.Shutdown()

	ctx := context.Background()
	if _, err := collector.Collect(ctx, "active1", false); err != nil {
		t.Fatal(err)
	}

	// Let cache expire so next non-force Collect returns stale snapshot immediately and refreshes asynchronously.
	time.Sleep(35 * time.Millisecond)
	staleTel, err := collector.Collect(ctx, "active1", false)
	if err != nil || staleTel == nil {
		t.Fatalf("expected immediate stale telemetry hit, got err=%v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runner.mu.Lock()
		n := len(runner.calls)
		runner.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	runner.mu.Lock()
	totalCalls := len(runner.calls)
	runner.mu.Unlock()
	if totalCalls < 2 {
		t.Fatalf("expected background refresh after stale hit, got calls=%d", totalCalls)
	}

	collector.Invalidate("active1")
	if _, err := collector.Collect(ctx, "active1", false); err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	afterInvalidate := len(runner.calls)
	runner.mu.Unlock()
	if afterInvalidate <= totalCalls {
		t.Fatalf("expected Collect after Invalidate to trigger fresh probe (prev=%d, after=%d)", totalCalls, afterInvalidate)
	}
}
