package colab

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"colab-web/internal/config"
)

type cacheMockRunner struct {
	sessionsCalls atomic.Int32
	usageCalls    atomic.Int32
}

func (r *cacheMockRunner) BuildCommandArgs(args ...string) []string { return args }

func (r *cacheMockRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 {
		switch args[0] {
		case "sessions":
			r.sessionsCalls.Add(1)
			return RunResult{Stdout: "[g4] m-s-abc123 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
		case "status":
			return RunResult{Stdout: "[g4] m-s-abc123 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
		case "usage":
			r.usageCalls.Add(1)
			return RunResult{Stdout: "Current balance: 100.0 compute units\nUsage rate: 2.00/hr\nActive assignments: 1\n"}, nil
		case "stop":
			return RunResult{Stdout: "stopped"}, nil
		}
	}
	return RunResult{}, nil
}

func (r *cacheMockRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestListLocalSessionNamesAndServiceCache(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"b":{"name":"b"},"a":{"name":"a"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	names := ListLocalSessionNames(sessFile)
	if len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("expected sorted session names [a b], got %v", names)
	}
	if missing := ListLocalSessionNames(filepath.Join(tmp, "missing.json")); len(missing) != 0 {
		t.Fatalf("expected empty list for missing file, got %v", missing)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &cacheMockRunner{}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	ctx := context.Background()
	s1, err := svc.ListSessions(ctx)
	if err != nil || len(s1) != 1 || s1[0].Name != "g4" {
		t.Fatalf("unexpected first ListSessions result: len=%d err=%v", len(s1), err)
	}
	if got := runner.sessionsCalls.Load(); got != 1 {
		t.Fatalf("expected 1 sessions CLI call, got %d", got)
	}

	// Mutating returned slice must not poison cache, and repeat read within TTL must hit cache.
	s1[0].Name = "mutated"
	s2, err := svc.ListSessions(ctx)
	if err != nil || len(s2) != 1 || s2[0].Name != "g4" {
		t.Fatalf("expected cached defensive copy, got %+v err=%v", s2, err)
	}
	if got := runner.sessionsCalls.Load(); got != 1 {
		t.Fatalf("expected repeat ListSessions to hit cache (calls=1), got %d", got)
	}

	// force=true must bypass cache and re-probe CLI.
	if _, err := svc.ListSessionsWithOptions(ctx, true); err != nil {
		t.Fatalf("unexpected force ListSessions error: %v", err)
	}
	if got := runner.sessionsCalls.Load(); got != 2 {
		t.Fatalf("expected force=true to trigger second CLI call, got %d", got)
	}

	// StopSession invalidates cache so subsequent read hits CLI again.
	if _, err := svc.StopSession(ctx, "g4"); err != nil {
		t.Fatalf("unexpected StopSession error: %v", err)
	}
	if _, err := svc.ListSessions(ctx); err != nil {
		t.Fatalf("unexpected ListSessions after stop: %v", err)
	}
	if got := runner.sessionsCalls.Load(); got != 3 {
		t.Fatalf("expected cache invalidation after StopSession (calls=3), got %d", got)
	}

	// Usage caching
	if _, err := svc.GetUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if got := runner.usageCalls.Load(); got != 1 {
		t.Fatalf("expected GetUsage to hit cache on second read, got %d calls", got)
	}
	if _, err := svc.GetUsageWithOptions(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := runner.usageCalls.Load(); got != 2 {
		t.Fatalf("expected forced GetUsage to bypass cache, got %d calls", got)
	}
}
