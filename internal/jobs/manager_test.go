package jobs

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/colab"
)

type scriptStep struct {
	stderr   string
	exitCode int
	err      error
}

type mockRetryRunner struct {
	mu       sync.Mutex
	calls    int
	lastArgs [][]string
	steps    []scriptStep
}

func (m *mockRetryRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *mockRetryRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (m *mockRetryRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	return m.RunStream(ctx, opts, nil, args...)
}

func (m *mockRetryRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	m.mu.Lock()
	idx := m.calls
	m.calls++
	m.lastArgs = append(m.lastArgs, append([]string(nil), args...))
	var step scriptStep
	if idx < len(m.steps) {
		step = m.steps[idx]
	}
	m.mu.Unlock()

	if step.err != nil {
		if onLine != nil && step.stderr != "" {
			onLine("stderr", step.stderr)
		}
		return colab.RunResult{Stderr: step.stderr, ExitCode: step.exitCode}, &colab.CLIError{
			Command:  "colab new",
			ExitCode: step.exitCode,
			Stderr:   step.stderr,
			Hint:     colab.TranslateError(step.stderr, "", step.exitCode),
			Err:      step.err,
		}
	}
	if onLine != nil {
		onLine("stdout", "[colab] Session READY.")
	}
	return colab.RunResult{Stdout: "[colab] Session READY.\n"}, nil
}

func waitJobTerminal(t *testing.T, mgr *Manager, id string, timeout time.Duration) Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		detail, ok := mgr.Get(id)
		if ok && !IsActiveStatus(detail.Job.Status) {
			return detail.Job
		}
		time.Sleep(15 * time.Millisecond)
	}
	detail, _ := mgr.Get(id)
	t.Fatalf("job %s did not reach terminal state within %s (last status: %+v)", id, timeout, detail.Job)
	return Job{}
}

func TestNewSessionAutoRetrySucceeds(t *testing.T) {
	runner := &mockRetryRunner{
		steps: []scriptStep{
			{stderr: "HTTP 503 Service Unavailable", exitCode: 1, err: errors.New("503")},
			{stderr: "HTTP 502 Bad Gateway", exitCode: 1, err: errors.New("502")},
			{}, // succeeds on 3rd attempt
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	mgr.retryScale = 10 * time.Millisecond

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "gpu-retry",
		GPU:           "T4",
		AutoRetry:     true,
		RetryInterval: 2,
		MaxRetries:    0,
	})
	if err != nil {
		t.Fatal(err)
	}

	done := waitJobTerminal(t, mgr, job.ID, 3*time.Second)
	if done.Status != StatusSucceeded || done.Attempt != 3 {
		t.Fatalf("expected StatusSucceeded on attempt 3, got status=%s attempt=%d", done.Status, done.Attempt)
	}
}

func TestNewSessionRetryNow(t *testing.T) {
	runner := &mockRetryRunner{
		steps: []scriptStep{
			{stderr: "503 Service Unavailable", exitCode: 1, err: errors.New("503")},
			{},
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	// Real 1s scale with 30s interval — RetryNow must wake it immediately!
	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "fast-wake",
		AutoRetry:     true,
		RetryInterval: 30,
	})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		d, _ := mgr.Get(job.ID)
		if d.Status == StatusRetrying {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := mgr.RetryNow(job.ID); err != nil {
		t.Fatalf("RetryNow failed: %v", err)
	}

	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusSucceeded || done.Attempt != 2 {
		t.Fatalf("expected immediate retry success on attempt 2, got %+v", done)
	}
}

func TestNewSessionCancelDuringRetry(t *testing.T) {
	runner := &mockRetryRunner{
		steps: []scriptStep{
			{stderr: "503 Service Unavailable", exitCode: 1, err: errors.New("503")},
			{stderr: "503 Service Unavailable", exitCode: 1, err: errors.New("503")},
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "cancel-me",
		AutoRetry:     true,
		RetryInterval: 30,
	})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		d, _ := mgr.Get(job.ID)
		if d.Status == StatusRetrying {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := mgr.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusCancelled {
		t.Fatalf("expected StatusCancelled, got %s", done.Status)
	}
}

func TestNewSessionFatalAuthNoRetry(t *testing.T) {
	runner := &mockRetryRunner{
		steps: []scriptStep{
			{stderr: "HTTP 401 invalid_token", exitCode: 1, err: errors.New("401")},
			{},
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	mgr.retryScale = 5 * time.Millisecond

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "fatal-auth",
		AutoRetry:     true,
		RetryInterval: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusFailed || done.Attempt != 1 {
		t.Fatalf("expected fail-fast on attempt 1, got status=%s attempt=%d", done.Status, done.Attempt)
	}
}

func TestNewSessionMaxRetries(t *testing.T) {
	runner := &mockRetryRunner{
		steps: []scriptStep{
			{stderr: "503 Service Unavailable", exitCode: 1, err: errors.New("503")},
			{stderr: "503 Service Unavailable", exitCode: 1, err: errors.New("503")},
			{},
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	mgr.retryScale = 10 * time.Millisecond

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "max-retries",
		AutoRetry:     true,
		RetryInterval: 1,
		MaxRetries:    2,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusFailed || done.Attempt != 2 {
		t.Fatalf("expected StatusFailed after 2 attempts, got status=%s attempt=%d", done.Status, done.Attempt)
	}
}

func TestStartExecRejectsMissingSession(t *testing.T) {
	runner := &mockRetryRunner{}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	mgr.SetSessionExistsChecker(func(accountID, name string) bool {
		return name == "g4"
	})

	if _, err := mgr.StartExec(ExecParams{Session: "missing", Code: "print(1)"}); err == nil || !strings.Contains(err.Error(), "不存在或已离线") {
		t.Fatalf("expected missing session error, got %v", err)
	}
	if runner.calls != 0 {
		t.Fatalf("expected 0 runner calls when session is missing, got %d", runner.calls)
	}
}

type blockingExecRunner struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingExecRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *blockingExecRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *blockingExecRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	return r.RunStream(ctx, opts, nil, args...)
}
func (r *blockingExecRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	if len(args) > 0 && args[0] != "new" {
		r.once.Do(func() { close(r.started) })
		select {
		case <-r.release:
		case <-ctx.Done():
			return colab.RunResult{ExitCode: -1}, ctx.Err()
		}
	}
	return colab.RunResult{Stdout: "ok"}, nil
}

func TestActiveSessionActivity(t *testing.T) {
	runner := &blockingExecRunner{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	// JobNew must not mark session as busy for exec/install activity.
	newJob, err := mgr.StartNewSession(colab.CreateSessionRequest{Name: "g4"})
	if err != nil {
		t.Fatal(err)
	}
	waitJobTerminal(t, mgr, newJob.ID, 2*time.Second)
	if busy, _ := mgr.ActiveSessionActivity("g4"); busy {
		t.Fatalf("expected completed JobNew to not mark session busy")
	}

	execJob, err := mgr.StartExec(ExecParams{Session: "g4", Code: "print('hi')"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-runner.started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for exec job to start")
	}

	if busy, label := mgr.ActiveSessionActivity("g4"); !busy || label != "代码执行" {
		t.Fatalf("expected active exec activity '代码执行', got busy=%v label=%q", busy, label)
	}
	acts := mgr.ActiveSessionActivities()
	if acts["g4"] != "代码执行" {
		t.Fatalf("expected ActiveSessionActivities['g4']='代码执行', got %+v", acts)
	}

	close(runner.release)
	waitJobTerminal(t, mgr, execJob.ID, 2*time.Second)
	if busy, label := mgr.ActiveSessionActivity("g4"); busy || label != "" {
		t.Fatalf("expected activity to clear after exec completes, got busy=%v label=%q", busy, label)
	}
}

type mockReconcileRunner struct {
	mu       sync.Mutex
	calls    int
	lastOpts []colab.RunOptions
	stdout   string
	stderr   string
	exitCode int
	err      error
}

func (m *mockReconcileRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *mockReconcileRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (m *mockReconcileRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	return m.RunStream(ctx, opts, nil, args...)
}
func (m *mockReconcileRunner) RunStream(_ context.Context, opts colab.RunOptions, onLine colab.StreamCallback, _ ...string) (colab.RunResult, error) {
	m.mu.Lock()
	m.calls++
	m.lastOpts = append(m.lastOpts, opts)
	out := m.stdout
	errLine := m.stderr
	code := m.exitCode
	retErr := m.err
	m.mu.Unlock()

	if onLine != nil && out != "" {
		for _, l := range strings.Split(out, "\n") {
			if l != "" {
				onLine("stdout", l)
			}
		}
	}
	if onLine != nil && errLine != "" {
		for _, l := range strings.Split(errLine, "\n") {
			if l != "" {
				onLine("stderr", l)
			}
		}
	}
	return colab.RunResult{Stdout: out, Stderr: errLine, ExitCode: code}, retErr
}

type mockProvisionReconciler struct {
	mu          sync.Mutex
	snapCalls   int
	recCalls    int
	adoptAtCall int
	adoptedInfo *colab.SessionInfo
	lastPref    string
}

func (r *mockProvisionReconciler) SnapshotAccountAssignmentEndpoints(_ context.Context, _ string) (map[string]struct{}, error) {
	r.mu.Lock()
	r.snapCalls++
	r.mu.Unlock()
	return map[string]struct{}{"gpu-g4-existing": {}}, nil
}

func (r *mockProvisionReconciler) ReconcileProvisionedSession(
	_ context.Context,
	_ colab.CreateSessionRequest,
	_ map[string]struct{},
	preferredName string,
) (*colab.SessionInfo, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recCalls++
	r.lastPref = preferredName
	if r.adoptAtCall > 0 && r.recCalls >= r.adoptAtCall && r.adoptedInfo != nil {
		return r.adoptedInfo, true, nil
	}
	return nil, false, nil
}

func TestNewSessionAutoAdoptsOrphanAfter412AndStopsRetrying(t *testing.T) {
	runner := &mockReconcileRunner{
		stdout:   "[colab] Creating session 'e14207'...",
		stderr:   "[colab] Allocation refused (precondition failed).",
		exitCode: 1,
		err: &colab.CLIError{
			Command:  "colab new",
			ExitCode: 1,
			Stderr:   "[colab] Allocation refused (precondition failed). 412",
			Hint:     "分配被拒绝 (HTTP 412)",
			Err:      errors.New("412"),
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	mgr.retryScale = 5 * time.Millisecond

	rec := &mockProvisionReconciler{
		adoptAtCall: 1,
		adoptedInfo: &colab.SessionInfo{
			Key:      "acc_4b2dc971::e14207",
			Name:     "e14207",
			Endpoint: "gpu-g4-s-ft-use5c0-2c90iyyu3s28u",
			Hardware: "G4",
		},
	}
	mgr.SetProvisionReconciler(rec)

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		AccountID:     "acc_4b2dc971",
		GPU:           "G4",
		AutoRetry:     true,
		RetryInterval: 2,
		MaxRetries:    0,
	})
	if err != nil {
		t.Fatal(err)
	}

	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusSucceeded {
		t.Fatalf("expected StatusSucceeded after auto-adoption, got status=%s err=%q", done.Status, done.Error)
	}
	if done.Session != "acc_4b2dc971::e14207" {
		t.Fatalf("expected job session 'acc_4b2dc971::e14207', got %q", done.Session)
	}
	if runner.calls != 1 {
		t.Fatalf("expected runner to stop after 1 call, got %d calls", runner.calls)
	}
	if runner.lastOpts[0].EnvOverrides["COLAB_CLI_ASSIGN_RETRIES"] != "0" {
		t.Fatalf("expected COLAB_CLI_ASSIGN_RETRIES=0 when AutoRetry=true, got %+v", runner.lastOpts[0].EnvOverrides)
	}
	if rec.lastPref != "e14207" {
		t.Fatalf("expected preferredName 'e14207' from stdout, got %q", rec.lastPref)
	}
}

func TestNewSessionAutoAdoptsOrphanBeforeNextRetry(t *testing.T) {
	runner := &mockReconcileRunner{
		stdout:   "[colab] Creating session 'a91f02'...",
		stderr:   "503 Service Unavailable",
		exitCode: 1,
		err: &colab.CLIError{
			Command:  "colab new",
			ExitCode: 1,
			Stderr:   "503 Service Unavailable",
			Hint:     "503",
			Err:      errors.New("503"),
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	mgr.retryScale = 5 * time.Millisecond

	rec := &mockProvisionReconciler{
		// Fail post-attempt-1 check, succeed on pre-attempt-2 check.
		adoptAtCall: 2,
		adoptedInfo: &colab.SessionInfo{
			Key:      "acc_4b2dc971::a91f02",
			Name:     "a91f02",
			Endpoint: "gpu-g4-delayed-alloc-999",
			Hardware: "G4",
		},
	}
	mgr.SetProvisionReconciler(rec)

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		AccountID:     "acc_4b2dc971",
		GPU:           "G4",
		AutoRetry:     true,
		RetryInterval: 2,
		MaxRetries:    5,
	})
	if err != nil {
		t.Fatal(err)
	}

	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusSucceeded {
		t.Fatalf("expected StatusSucceeded before 2nd attempt, got status=%s err=%q", done.Status, done.Error)
	}
	if runner.calls != 1 || rec.recCalls != 2 {
		t.Fatalf("expected 1 runner call and 2 reconcile checks, got runner=%d rec=%d", runner.calls, rec.recCalls)
	}
}

type blockingSecondAttemptRunner struct {
	mu              sync.Mutex
	calls           int
	attempt2Hit     chan struct{}
	releaseAttempt2 chan struct{}
}

func (m *blockingSecondAttemptRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *blockingSecondAttemptRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (m *blockingSecondAttemptRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	return m.RunStream(ctx, opts, nil, args...)
}
func (m *blockingSecondAttemptRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	m.mu.Lock()
	m.calls++
	call := m.calls
	m.mu.Unlock()

	if call == 1 {
		stderr := "HTTP 503 Service Unavailable"
		if onLine != nil {
			onLine("stderr", stderr)
		}
		return colab.RunResult{Stderr: stderr, ExitCode: 1}, &colab.CLIError{
			Command:  "colab new",
			ExitCode: 1,
			Stderr:   stderr,
			Hint:     "503",
			Err:      errors.New("503"),
		}
	}

	if call == 2 && m.attempt2Hit != nil {
		select {
		case m.attempt2Hit <- struct{}{}:
		default:
		}
	}
	if m.releaseAttempt2 != nil {
		select {
		case <-m.releaseAttempt2:
		case <-ctx.Done():
			return colab.RunResult{ExitCode: 1}, ctx.Err()
		}
	}
	if onLine != nil {
		onLine("stdout", "[colab] Session READY.")
	}
	return colab.RunResult{Stdout: "[colab] Session READY.\n"}, nil
}

func TestNewSessionRetryNowTransitionsImmediatelyAndNotifiesList(t *testing.T) {
	release := make(chan struct{})
	attempt2Hit := make(chan struct{}, 1)
	runner := &blockingSecondAttemptRunner{
		attempt2Hit:     attempt2Hit,
		releaseAttempt2: release,
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	var hookMu sync.Mutex
	var events []Job
	mgr.SetListChangeHook(func(list []Job) {
		hookMu.Lock()
		defer hookMu.Unlock()
		events = append(events, list...)
	})

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "instant-retry-ui",
		AutoRetry:     true,
		RetryInterval: 30,
	})
	if err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		d, _ := mgr.Get(job.ID)
		if d.Status == StatusRetrying {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := mgr.RetryNow(job.ID); err != nil {
		t.Fatalf("RetryNow failed: %v", err)
	}

	// Immediately after RetryNow returns, status must already be StatusRunning with Attempt=2 and nil NextRetryAt.
	snap, ok := mgr.Get(job.ID)
	if !ok {
		t.Fatalf("expected job %s to exist", job.ID)
	}
	if snap.Status != StatusRunning || snap.Attempt != 2 || snap.NextRetryAt != nil {
		t.Fatalf("expected StatusRunning attempt=2 nil NextRetryAt immediately after RetryNow, got status=%s attempt=%d nextRetryAt=%v", snap.Status, snap.Attempt, snap.NextRetryAt)
	}

	// Duplicate RetryNow while running must be rejected.
	if err := mgr.RetryNow(job.ID); err == nil {
		t.Fatalf("expected duplicate RetryNow to return an error while running")
	}

	hookMu.Lock()
	foundRunningAttempt2 := false
	for _, ev := range events {
		if ev.ID == job.ID && ev.Status == StatusRunning && ev.Attempt == 2 && ev.NextRetryAt == nil {
			foundRunningAttempt2 = true
			break
		}
	}
	hookMu.Unlock()
	if !foundRunningAttempt2 {
		t.Fatalf("expected SetListChangeHook to receive StatusRunning attempt=2 after RetryNow")
	}

	select {
	case <-attempt2Hit:
	case <-time.After(2 * time.Second):
		t.Fatalf("attempt 2 did not start promptly after RetryNow")
	}
	close(release)

	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusSucceeded || done.Attempt != 2 {
		t.Fatalf("expected StatusSucceeded attempt=2, got status=%s attempt=%d", done.Status, done.Attempt)
	}
}

func TestNewSessionAutoRetryBroadcastsRunningOnListChange(t *testing.T) {
	release := make(chan struct{})
	attempt2Hit := make(chan struct{}, 1)
	runner := &blockingSecondAttemptRunner{
		attempt2Hit:     attempt2Hit,
		releaseAttempt2: release,
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	mgr.retryScale = 20 * time.Millisecond

	var hookMu sync.Mutex
	var events []Job
	mgr.SetListChangeHook(func(list []Job) {
		hookMu.Lock()
		defer hookMu.Unlock()
		events = append(events, list...)
	})

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "auto-retry-broadcast",
		AutoRetry:     true,
		RetryInterval: 2,
	})
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-attempt2Hit:
	case <-time.After(2 * time.Second):
		t.Fatalf("attempt 2 did not trigger automatically")
	}

	// While attempt 2 is still running (blocked on release), list hook must have already received StatusRunning attempt=2.
	hookMu.Lock()
	foundRunningAttempt2 := false
	for _, ev := range events {
		if ev.ID == job.ID && ev.Status == StatusRunning && ev.Attempt == 2 && ev.NextRetryAt == nil {
			foundRunningAttempt2 = true
			break
		}
	}
	hookMu.Unlock()
	if !foundRunningAttempt2 {
		t.Fatalf("expected SetListChangeHook to receive StatusRunning attempt=2 when auto-retry started")
	}

	close(release)
	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusSucceeded || done.Attempt != 2 {
		t.Fatalf("expected StatusSucceeded attempt=2, got status=%s attempt=%d", done.Status, done.Attempt)
	}
}

func TestStartNewSessionDefaultNameUsesDeviceTypePrefix(t *testing.T) {
	runner := &mockRetryRunner{}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	cases := []struct {
		name      string
		req       colab.CreateSessionRequest
		hwLabel   string
		nameRegex string
		exactName string
	}{
		{
			name:      "gpu_g4",
			req:       colab.CreateSessionRequest{GPU: "G4"},
			hwLabel:   "G4",
			nameRegex: `^g4-[0-9a-f]{3}$`,
		},
		{
			name:      "gpu_l4",
			req:       colab.CreateSessionRequest{GPU: "L4"},
			hwLabel:   "L4",
			nameRegex: `^l4-[0-9a-f]{3}$`,
		},
		{
			name:      "tpu_v6e1",
			req:       colab.CreateSessionRequest{TPU: "V6E1"},
			hwLabel:   "V6E1",
			nameRegex: `^v6e1-[0-9a-f]{3}$`,
		},
		{
			name:      "cpu_default",
			req:       colab.CreateSessionRequest{},
			hwLabel:   "CPU",
			nameRegex: `^cpu-[0-9a-f]{3}$`,
		},
		{
			name:      "explicit_custom",
			req:       colab.CreateSessionRequest{Name: "custom-box", GPU: "T4"},
			hwLabel:   "T4",
			exactName: "custom-box",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner.mu.Lock()
			prevCalls := len(runner.lastArgs)
			runner.mu.Unlock()

			job, err := mgr.StartNewSession(tc.req)
			if err != nil {
				t.Fatalf("StartNewSession failed: %v", err)
			}
			_ = waitJobTerminal(t, mgr, job.ID, 2*time.Second)

			runner.mu.Lock()
			var invokedArgs []string
			if len(runner.lastArgs) > prevCalls {
				invokedArgs = append([]string(nil), runner.lastArgs[prevCalls]...)
			}
			runner.mu.Unlock()

			passedName := ""
			for i := 0; i+1 < len(invokedArgs); i++ {
				if invokedArgs[i] == "-s" {
					passedName = invokedArgs[i+1]
					break
				}
			}
			if passedName == "" {
				t.Fatalf("expected -s <name> in invoked args %v", invokedArgs)
			}
			if tc.exactName != "" {
				if passedName != tc.exactName {
					t.Fatalf("expected explicit name %q, got %q", tc.exactName, passedName)
				}
			} else {
				re := regexp.MustCompile(tc.nameRegex)
				if !re.MatchString(passedName) {
					t.Fatalf("expected name matching %s, got %q", tc.nameRegex, passedName)
				}
			}
			wantTitle := "创建设备 " + passedName + " (" + tc.hwLabel + ")"
			if job.Title != wantTitle {
				t.Fatalf("expected job title %q, got %q", wantTitle, job.Title)
			}
			if job.Session != passedName {
				t.Fatalf("expected job.Session %q, got %q", passedName, job.Session)
			}
		})
	}
}

func TestNewSessionStopsImmediatelyOn412(t *testing.T) {
	runner := &mockRetryRunner{
		steps: []scriptStep{
			{
				stderr:   "[colab] Allocation refused (precondition failed).\nThis can mean too many active sessions, or a temporary usage or capacity limit for the requested runtime.",
				exitCode: 1,
				err: &colab.CLIError{
					Command:  "colab new",
					ExitCode: 1,
					Stderr:   "[colab] Allocation refused (precondition failed).",
					Hint:     colab.TranslateError("[colab] Allocation refused (precondition failed).", "", 1),
					Err:      errors.New("exit status 1"),
				},
			},
			{}, // must NOT reach 2nd attempt
		},
	}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	mgr.retryScale = 5 * time.Millisecond

	job, err := mgr.StartNewSession(colab.CreateSessionRequest{
		Name:          "g4-fc6",
		GPU:           "G4",
		AutoRetry:     true,
		RetryInterval: 2,
		MaxRetries:    0,
	})
	if err != nil {
		t.Fatal(err)
	}

	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusFailed || done.Attempt != 1 {
		t.Fatalf("expected immediate StatusFailed on attempt 1 for 412, got status=%s attempt=%d err=%q", done.Status, done.Attempt, done.Error)
	}
	detail, ok := mgr.Get(job.ID)
	if !ok {
		t.Fatalf("expected job %s in store", job.ID)
	}
	foundStopLog := false
	for _, l := range detail.Logs {
		if strings.Contains(l.Text, "检测到 HTTP 412") && strings.Contains(l.Text, "自动停止") {
			foundStopLog = true
			break
		}
	}
	if !foundStopLog {
		t.Fatalf("expected scheduler 412 auto-stop log line, got logs=%+v", detail.Logs)
	}
}
