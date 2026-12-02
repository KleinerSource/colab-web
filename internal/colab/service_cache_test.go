package colab

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"jasna-studio/internal/config"
)

type cacheMockRunner struct {
	sessionsCalls atomic.Int32
	usageCalls    atomic.Int32
}

func (r *cacheMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *cacheMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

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

type multiAccountMockRunner struct{}

func (r *multiAccountMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *multiAccountMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *multiAccountMockRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	if len(args) == 0 {
		return RunResult{}, nil
	}
	switch args[0] {
	case "sessions":
		if opts.AccountID == "acc_b" {
			return RunResult{Stdout: "[shared] m-s-b1 | Hardware: L4 | Shape: Standard | Variant: GPU\n"}, nil
		}
		return RunResult{Stdout: "[shared] m-s-a1 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
	case "status":
		if opts.AccountID == "acc_b" {
			return RunResult{Stdout: "[shared] m-s-b1 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: BUSY (train.py)\n"}, nil
		}
		return RunResult{Stdout: "[shared] m-s-a1 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	case "usage":
		if opts.AccountID == "acc_b" {
			return RunResult{Stdout: "Current balance: 20.0 compute units\nUsage rate: 3.00/hr\nActive assignments: 1\n"}, nil
		}
		return RunResult{Stdout: "Current balance: 80.0 compute units\nUsage rate: 1.00/hr\nActive assignments: 1\n"}, nil
	case "whoami":
		if opts.AccountID == "acc_b" {
			return RunResult{Stdout: "Auth provider: adc\nEmail: second@example.com\nAudience: aud\nExpires in: 59m\nScopes:\n  - openid\n  - https://www.googleapis.com/auth/cloud-platform\n  - https://www.googleapis.com/auth/userinfo.email\n  - https://www.googleapis.com/auth/colaboratory\n"}, nil
		}
		return RunResult{Stdout: "Auth provider: oauth2\nEmail: first@example.com\nAudience: aud\nExpires in: 59m\nScopes:\n  - openid\n  - https://www.googleapis.com/auth/cloud-platform\n  - https://www.googleapis.com/auth/userinfo.email\n  - https://www.googleapis.com/auth/colaboratory\n"}, nil
	}
	return RunResult{}, nil
}

func (r *multiAccountMockRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestMultiAccountAggregationAndSameNameSessions(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "default_sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddAccount(config.AccountProfile{
		ID:       "acc_b",
		Name:     "备用账号",
		Color:    "sky",
		Enabled:  true,
		AuthType: config.AuthTypeOAuthManaged,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := NewService(&multiAccountMockRunner{}, store)
	defer svc.Shutdown()
	ctx := context.Background()

	sessions, err := svc.ListSessionsWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("ListSessionsWithOptions failed: %v", err)
	}
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions across 2 accounts, got %d", len(sessions))
	}
	if sessions[0].Key != "shared" || sessions[0].AccountID != "default" {
		t.Fatalf("unexpected default session: %+v", sessions[0])
	}
	if sessions[1].Key != "acc_b::shared" || sessions[1].AccountID != "acc_b" || sessions[1].Hardware != "L4" {
		t.Fatalf("unexpected second account session: %+v", sessions[1])
	}

	usage, err := svc.GetUsageWithOptions(ctx, true)
	if err != nil {
		t.Fatalf("GetUsageWithOptions failed: %v", err)
	}
	if usage.Balance != 100.0 || usage.UsageRateHourly != 4.0 || usage.ActiveAssignments != 2 {
		t.Fatalf("unexpected aggregated usage: %+v", usage)
	}
	if !usage.LowBalanceAlert || len(usage.Accounts) != 2 {
		t.Fatalf("expected low balance alert from acc_b (20 < 50) and 2 account usage items, got %+v", usage)
	}

	who := svc.WhoAmIForAccount(ctx, "acc_b", true)
	if who.Email != "second@example.com" || !who.Healthy {
		t.Fatalf("unexpected whoami for acc_b: %+v", who)
	}
	if acc, ok := store.GetAccount("acc_b"); !ok || acc.Email != "second@example.com" {
		t.Fatalf("expected whoami to backfill account email, got %+v", acc)
	}
}

type stopTrackRunner struct {
	stopCalls atomic.Int32
}

func (r *stopTrackRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *stopTrackRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *stopTrackRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 {
		switch args[0] {
		case "sessions":
			return RunResult{Stdout: "[g4] m-s-abc123 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
		case "status":
			return RunResult{Stdout: "[g4] m-s-abc123 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
		case "stop":
			r.stopCalls.Add(1)
			return RunResult{Stdout: "stopped"}, nil
		}
	}
	return RunResult{}, nil
}

func (r *stopTrackRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestServiceActivityOverlayAndStopIdleProtection(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-abc123","accelerator":"T4","variant":"GPU"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &stopTrackRunner{}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	var busy atomic.Bool
	busy.Store(true)
	svc.SetActivityProvider(func(sessionKey string) (bool, string) {
		if sessionKey == "g4" && busy.Load() {
			return true, "Jasna 任务"
		}
		return false, ""
	})

	ctx := context.Background()
	list, err := svc.ListSessionsWithOptions(ctx, true)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListSessionsWithOptions failed: err=%v list=%+v", err, list)
	}
	if list[0].Status != "BUSY" || list[0].Running != "Jasna 任务" {
		t.Fatalf("expected BUSY (Jasna 任务), got %+v", list[0])
	}

	byAcc, err := svc.ListSessionsForAccount(ctx, "default", false)
	if err != nil || len(byAcc) != 1 || byAcc[0].Status != "BUSY" {
		t.Fatalf("expected ListSessionsForAccount to overlay BUSY, got err=%v list=%+v", err, byAcc)
	}

	st, err := svc.GetSessionStatus(ctx, "g4")
	if err != nil || st.Status != "BUSY" || st.Running != "Jasna 任务" {
		t.Fatalf("expected GetSessionStatus to overlay BUSY, got err=%v st=%+v", err, st)
	}

	// Once task finishes, CachedSessions immediately reverts to IDLE without requiring a CLI refresh.
	busy.Store(false)
	cached, ok := svc.CachedSessions()
	if !ok || len(cached) != 1 || cached[0].Status != "IDLE" || cached[0].Running != "" {
		t.Fatalf("expected CachedSessions to immediately revert to IDLE, got ok=%v cached=%+v", ok, cached)
	}

	// StopIdleSessions must skip g4 while busy via activityProvider.
	busy.Store(true)
	stopped, errs, err := svc.StopIdleSessions(ctx, "")
	if err != nil || len(errs) != 0 || len(stopped) != 0 || runner.stopCalls.Load() != 0 {
		t.Fatalf("expected StopIdleSessions to skip busy session, got stopped=%v errs=%v err=%v stopCalls=%d", stopped, errs, err, runner.stopCalls.Load())
	}

	// Even if activityProvider says IDLE, preStopBusyCheck must still block stopping when remote probe finds active work.
	busy.Store(false)
	var preStopCalled atomic.Int32
	svc.SetPreStopBusyChecker(func(_ context.Context, sessionKey string) (bool, string) {
		preStopCalled.Add(1)
		if sessionKey == "g4" {
			return true, "视频下载"
		}
		return false, ""
	})
	stopped, errs, err = svc.StopIdleSessions(ctx, "")
	if err != nil || len(errs) != 0 || len(stopped) != 0 || runner.stopCalls.Load() != 0 || preStopCalled.Load() != 1 {
		t.Fatalf("expected preStopBusyCheck to protect session, got stopped=%v stopCalls=%d preStopCalled=%d", stopped, runner.stopCalls.Load(), preStopCalled.Load())
	}
}
