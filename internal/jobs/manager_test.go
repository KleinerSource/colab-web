package jobs

import (
	"context"
	"errors"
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
			{stderr: "[colab] Allocation refused (precondition failed) 412", exitCode: 1, err: errors.New("412")},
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
