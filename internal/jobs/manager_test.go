package jobs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"colab-web/internal/colab"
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

func TestStartRunAlwaysKeepsAndRejectsDuplicateSession(t *testing.T) {
	runner := &mockRetryRunner{}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	mgr.SetSessionExistsChecker(func(name string) bool {
		return name == "g4"
	})

	// 1. Existing session name must be rejected without calling runner
	if _, err := mgr.StartRun(RunParams{Session: "g4", Code: "print(1)"}); err == nil || !strings.Contains(err.Error(), "已被现有活跃设备占用") {
		t.Fatalf("expected duplicate session name error, got %v", err)
	}
	if runner.calls != 0 {
		t.Fatalf("expected 0 runner calls on rejected StartRun, got %d", runner.calls)
	}

	// 2. Keep=false must STILL unconditionally pass --keep to `colab run`
	job, err := mgr.StartRun(RunParams{
		Session: "new-job",
		GPU:     "T4",
		Keep:    false,
		Code:    "print('hello')",
	})
	if err != nil {
		t.Fatal(err)
	}
	done := waitJobTerminal(t, mgr, job.ID, 2*time.Second)
	if done.Status != StatusSucceeded {
		t.Fatalf("expected StatusSucceeded, got %+v", done)
	}
	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.lastArgs) != 1 || !slices.Contains(runner.lastArgs[0], "--keep") {
		t.Fatalf("expected --keep in colab run args even with Keep=false, got %v", runner.lastArgs)
	}
}

func TestStartExecRejectsMissingSession(t *testing.T) {
	runner := &mockRetryRunner{}
	mgr, err := NewManager(runner, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	mgr.SetSessionExistsChecker(func(name string) bool {
		return name == "g4"
	})

	if _, err := mgr.StartExec(ExecParams{Session: "missing", Code: "print(1)"}); err == nil || !strings.Contains(err.Error(), "不存在或已离线") {
		t.Fatalf("expected missing session error, got %v", err)
	}
	if runner.calls != 0 {
		t.Fatalf("expected 0 runner calls when session is missing, got %d", runner.calls)
	}
}
