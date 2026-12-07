package colab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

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

type blockingOrphanRunner struct {
	callCount atomic.Int32
	slowGate  chan struct{}
	slowStart chan struct{}
}

func (r *blockingOrphanRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *blockingOrphanRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *blockingOrphanRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 && args[0] == "sessions" {
		n := r.callCount.Add(1)
		if n == 1 {
			close(r.slowStart)
			select {
			case <-r.slowGate:
			case <-ctx.Done():
				return RunResult{}, ctx.Err()
			}
			return RunResult{Stdout: "[?] m-s-new999 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
		}
		return RunResult{Stdout: "[gpu1] m-s-new999 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
	}
	if len(args) > 0 && args[0] == "status" {
		return RunResult{Stdout: "[gpu1] m-s-new999 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	}
	return RunResult{}, nil
}

func (r *blockingOrphanRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestCachedSlotInvalidateDiscardsStaleInflightAndForceStartsFresh(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &blockingOrphanRunner{
		slowGate:  make(chan struct{}),
		slowStart: make(chan struct{}),
	}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	// Start a stale fetch that will return [?] orphan once released.
	staleDone := make(chan struct{})
	go func() {
		_, _ = svc.ListSessionsWithOptions(context.Background(), false)
		close(staleDone)
	}()

	select {
	case <-runner.slowStart:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slow fetch start")
	}

	// Simulate JobNew succeeding & invalidating sessions, then forcing a fresh probe.
	if err := os.WriteFile(sessFile, []byte(`{"gpu1":{"name":"gpu1","endpoint":"m-s-new999"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	svc.InvalidateSessions()
	fresh, err := svc.ListSessionsWithOptions(context.Background(), true)
	if err != nil {
		t.Fatalf("force ListSessionsWithOptions failed: %v", err)
	}
	if len(fresh) != 1 || fresh[0].Name != "gpu1" || fresh[0].IsOrphan {
		t.Fatalf("expected fresh named session gpu1 (non-orphan), got %+v", fresh)
	}

	// Release slow inflight; cache must NOT be overwritten by stale [?] orphan result.
	close(runner.slowGate)
	select {
	case <-staleDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for stale fetch to finish")
	}

	cached, ok := svc.CachedSessions()
	if !ok || len(cached) != 1 || cached[0].Name != "gpu1" || cached[0].IsOrphan {
		t.Fatalf("expected cache to keep gpu1 (not stale [?]), got ok=%v cached=%+v", ok, cached)
	}
}

type orphanReconcileRunner struct{}

func (r *orphanReconcileRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *orphanReconcileRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *orphanReconcileRunner) Run(_ context.Context, _ RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 && args[0] == "sessions" {
		return RunResult{Stdout: "[?] m-s-ep777 | Hardware: L4 | Shape: Standard | Variant: GPU\n"}, nil
	}
	if len(args) > 0 && args[0] == "status" {
		return RunResult{Stdout: "[g_reconciled] m-s-ep777 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	}
	return RunResult{}, nil
}
func (r *orphanReconcileRunner) RunStream(ctx context.Context, opts RunOptions, _ StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestFetchSessionsReconcilesOrphanByLocalEndpoint(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g_reconciled":{"name":"g_reconciled","endpoint":"m-s-ep777"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	svc := NewService(&orphanReconcileRunner{}, store)
	defer svc.Shutdown()

	list, err := svc.ListSessionsWithOptions(context.Background(), true)
	if err != nil {
		t.Fatalf("ListSessionsWithOptions failed: %v", err)
	}
	if len(list) != 1 || list[0].Name != "g_reconciled" || list[0].IsOrphan || list[0].Key != "g_reconciled" {
		t.Fatalf("expected endpoint match to reconcile orphan to g_reconciled, got %+v", list)
	}
}

func TestInvalidatePreservesCachedSessionsUntilFreshFetch(t *testing.T) {
	store, err := config.NewStore(filepath.Join(t.TempDir(), "webcfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &cacheMockRunner{}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	list, err := svc.ListSessionsWithOptions(context.Background(), false)
	if err != nil || len(list) != 1 {
		t.Fatalf("initial ListSessionsWithOptions failed: len=%d err=%v", len(list), err)
	}
	beforeCalls := runner.sessionsCalls.Load()

	// InvalidateSessions marks caches stale without dropping the last-known snapshot from CachedSessions.
	svc.InvalidateSessions()

	cached, ok := svc.CachedSessions()
	if !ok || len(cached) != 1 || cached[0].Name != "g4" {
		t.Fatalf("expected CachedSessions to preserve g4 during invalidation window, got ok=%v cached=%+v", ok, cached)
	}
	if _, okAcc := svc.CachedSessionsForAccount(config.DefaultSystemAccountID); !okAcc {
		t.Fatal("expected CachedSessionsForAccount to preserve fallback after invalidation")
	}

	// Non-forced ListSessionsWithOptions must still refetch because slot/agg caches were marked stale.
	list2, err := svc.ListSessionsWithOptions(context.Background(), false)
	if err != nil || len(list2) != 1 {
		t.Fatalf("refetch ListSessionsWithOptions failed: len=%d err=%v", len(list2), err)
	}
	if runner.sessionsCalls.Load() <= beforeCalls {
		t.Fatalf("expected ListSessionsWithOptions after InvalidateSessions to trigger CLI fetch (calls=%d before=%d)",
			runner.sessionsCalls.Load(), beforeCalls)
	}
}

type partialAccountFailRunner struct {
	failAcc2 atomic.Bool
}

func (r *partialAccountFailRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *partialAccountFailRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *partialAccountFailRunner) Run(_ context.Context, opts RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 && args[0] == "sessions" {
		if opts.AccountID == "acc_two" {
			if r.failAcc2.Load() {
				return RunResult{}, errors.New("temporary colab api timeout")
			}
			return RunResult{Stdout: "[g_acc2] m-s-acc2 | Hardware: L4 | Shape: Standard | Variant: GPU\n"}, nil
		}
		return RunResult{Stdout: "[g_def] m-s-def | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
	}
	if len(args) > 0 && args[0] == "status" {
		if opts.AccountID == "acc_two" {
			return RunResult{Stdout: "[g_acc2] m-s-acc2 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
		}
		return RunResult{Stdout: "[g_def] m-s-def | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	}
	return RunResult{}, nil
}
func (r *partialAccountFailRunner) RunStream(ctx context.Context, opts RunOptions, _ StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestListSessionsPartialAccountFailurePreservesFailedAccountCache(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddAccount(config.AccountProfile{
		ID:              "acc_two",
		Name:            "Account Two",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: "/tmp/creds.json",
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &partialAccountFailRunner{}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	initial, err := svc.ListSessionsWithOptions(context.Background(), true)
	if err != nil || len(initial) != 2 {
		t.Fatalf("expected 2 initial sessions across both accounts, got len=%d err=%v (%+v)", len(initial), err, initial)
	}

	// Simulate transient failure on acc_two while default account succeeds.
	runner.failAcc2.Store(true)
	partial, err := svc.ListSessionsWithOptions(context.Background(), true)
	if err != nil {
		t.Fatalf("expected partial refresh to succeed using fallback for acc_two, got err=%v", err)
	}
	if len(partial) != 2 {
		t.Fatalf("expected both accounts' sessions preserved on partial failure, got len=%d (%+v)", len(partial), partial)
	}
	foundAcc2 := false
	for _, s := range partial {
		if s.Key == "acc_two::g_acc2" {
			foundAcc2 = true
		}
	}
	if !foundAcc2 {
		t.Fatalf("expected fallback session acc_two::g_acc2 to be preserved, got %+v", partial)
	}
}

func TestListSessionsColdPartialAccountFailureMarksStaleAndError(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.AddAccount(config.AccountProfile{
		ID:              "acc_two",
		Name:            "Account Two",
		Enabled:         true,
		AuthType:        config.AuthTypeADCFile,
		CredentialsPath: "/tmp/creds.json",
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &partialAccountFailRunner{}
	runner.failAcc2.Store(true)
	svc := NewService(runner, store)
	defer svc.Shutdown()

	first, err := svc.ListSessionsWithOptions(context.Background(), true)
	if err != nil {
		t.Fatalf("expected cold partial refresh to succeed for acc1, got err=%v", err)
	}
	if len(first) != 1 || first[0].Name != "g_def" {
		t.Fatalf("expected only g_def when acc_two cold fails, got %+v", first)
	}

	snap := svc.CachedAccountSnapshot("acc_two")
	if snap.HasSessions {
		t.Fatalf("expected failed cold acc_two NOT to mark HasSessions=true, got %+v", snap)
	}
	if snap.SessionError == "" {
		t.Fatalf("expected failed cold acc_two to record SessionError, got %+v", snap)
	}

	// Once acc_two recovers, non-forced ListSessionsWithOptions must retry because aggSessionsStale was set true.
	runner.failAcc2.Store(false)
	recovered, err := svc.ListSessionsWithOptions(context.Background(), false)
	if err != nil {
		t.Fatalf("expected non-forced recovery refresh to succeed, got err=%v", err)
	}
	if len(recovered) != 2 {
		t.Fatalf("expected both accounts' sessions after recovery, got len=%d (%+v)", len(recovered), recovered)
	}
	snapAfter := svc.CachedAccountSnapshot("acc_two")
	if !snapAfter.HasSessions || snapAfter.SessionError != "" {
		t.Fatalf("expected recovered acc_two snapshot to have HasSessions=true and empty SessionError, got %+v", snapAfter)
	}
}

type emptySessionsStatusErrorRunner struct {
	returnEmptyWithErr atomic.Bool
}

func (r *emptySessionsStatusErrorRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *emptySessionsStatusErrorRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *emptySessionsStatusErrorRunner) Run(_ context.Context, _ RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 && args[0] == "sessions" {
		if r.returnEmptyWithErr.Load() {
			return RunResult{Stdout: ""}, nil
		}
		return RunResult{Stdout: "[g_live] m-s-live | Hardware: L4 | Shape: Standard | Variant: GPU\n"}, nil
	}
	if len(args) > 0 && args[0] == "status" {
		if r.returnEmptyWithErr.Load() {
			return RunResult{}, errors.New("status rpc timeout")
		}
		return RunResult{Stdout: "[g_live] m-s-live | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	}
	return RunResult{}, nil
}
func (r *emptySessionsStatusErrorRunner) RunStream(ctx context.Context, opts RunOptions, _ StreamCallback, args ...string) (RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestFetchSessionsEmptyOutputWithStatusErrorPreservesCache(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g_live":{"name":"g_live","endpoint":"m-s-live"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &emptySessionsStatusErrorRunner{}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	warm, err := svc.ListSessionsWithOptions(context.Background(), true)
	if err != nil || len(warm) != 1 {
		t.Fatalf("expected warm g_live session, got len=%d err=%v", len(warm), err)
	}

	// Simulate transient flake: `sessions` exits 0 with empty stdout while `status` errors and sessions.json still exists.
	runner.returnEmptyWithErr.Store(true)
	if _, err := svc.ListSessionsWithOptions(context.Background(), true); err == nil {
		t.Fatal("expected error when sessions is empty, status fails, and local sessions.json is non-empty")
	}

	cached, ok := svc.CachedSessions()
	if !ok || len(cached) != 1 || cached[0].Name != "g_live" {
		t.Fatalf("expected cached g_live to remain intact instead of overwritten with [], got ok=%v cached=%+v", ok, cached)
	}
	snap := svc.CachedAccountSnapshot(config.DefaultSystemAccountID)
	if snap.SessionError == "" {
		t.Fatalf("expected SessionError recorded on empty-output status-error flake, got %+v", snap)
	}
}

func TestHasCachedSessionsDoesNotInvokeActivityProvider(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-g4"}}`), 0o600); err != nil {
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

	var activityCalls atomic.Int32
	svc.SetActivityProvider(func(string) (bool, string) {
		activityCalls.Add(1)
		return true, "busy"
	})

	if svc.HasCachedSessions() {
		t.Fatal("expected HasCachedSessions=false before initial fetch")
	}
	if _, err := svc.ListSessionsWithOptions(context.Background(), true); err != nil {
		t.Fatalf("ListSessionsWithOptions failed: %v", err)
	}
	callsBefore := activityCalls.Load()
	if !svc.HasCachedSessions() {
		t.Fatal("expected HasCachedSessions=true after fetch")
	}
	if callsAfter := activityCalls.Load(); callsAfter != callsBefore {
		t.Fatalf("expected HasCachedSessions not to invoke activityProvider (before=%d after=%d)", callsBefore, callsAfter)
	}
}

func TestListLocalSessionNamesStrictReturnsValidNames(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"b":{"name":"b","endpoint":"ep2"},"a":{"name":"a","endpoint":"ep1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	names, err := ListLocalSessionNamesStrict(sessFile)
	if err != nil {
		t.Fatalf("ListLocalSessionNamesStrict failed: %v", err)
	}
	if len(names) != 2 || names[0] != "a" || names[1] != "b" {
		t.Fatalf("expected [a b], got %v", names)
	}

	// Empty file after retry returns nil, nil without error.
	emptyFile := filepath.Join(tmp, "empty.json")
	if err := os.WriteFile(emptyFile, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	emptyNames, err := ListLocalSessionNamesStrict(emptyFile)
	if err != nil || len(emptyNames) != 0 {
		t.Fatalf("expected nil, nil for empty file, got names=%v err=%v", emptyNames, err)
	}
}

func TestListSessionsSingleflightRecoversAndUnblocksOnPanic(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-abc123"}}`), 0o600); err != nil {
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

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	var panicOnce atomic.Bool
	panicOnce.Store(true)
	svc.SetActivityProvider(func(string) (bool, string) {
		if panicOnce.CompareAndSwap(true, false) {
			panic("simulated leader panic in activityProvider")
		}
		return false, ""
	})

	func() {
		defer func() {
			_ = recover()
		}()
		_, _ = svc.ListSessionsWithOptions(ctx, true)
	}()

	list, err := svc.ListSessionsWithOptions(ctx, false)
	if err != nil {
		t.Fatalf("second ListSessionsWithOptions after panic failed: %v", err)
	}
	if len(list) != 1 || list[0].Name != "g4" {
		t.Fatalf("unexpected sessions after recovery: %+v", list)
	}
}
