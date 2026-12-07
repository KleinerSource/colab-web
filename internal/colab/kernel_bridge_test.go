package colab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/config"
)

type bridgeMockRunner struct {
	mu            sync.Mutex
	execCalls     [][]string
	statusRunning atomic.Value
	startedCh     chan []string
	cancelledCh   chan struct{}
}

func newBridgeMockRunner() *bridgeMockRunner {
	r := &bridgeMockRunner{
		startedCh:   make(chan []string, 8),
		cancelledCh: make(chan struct{}, 8),
	}
	r.statusRunning.Store("")
	return r
}

func (r *bridgeMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *bridgeMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *bridgeMockRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	if len(args) > 0 {
		switch args[0] {
		case "sessions":
			return RunResult{Stdout: "[g4] m-s-abc123 | Hardware: L4 | Shape: Standard | Variant: GPU\n"}, nil
		case "status":
			running, _ := r.statusRunning.Load().(string)
			if running != "" {
				return RunResult{Stdout: "[g4] m-s-abc123 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: BUSY (" + running + ")\n"}, nil
			}
			return RunResult{Stdout: "[g4] m-s-abc123 | Hardware: L4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
		}
	}
	return RunResult{}, nil
}

func (r *bridgeMockRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	cp := append([]string(nil), args...)
	r.mu.Lock()
	r.execCalls = append(r.execCalls, cp)
	r.mu.Unlock()
	select {
	case r.startedCh <- cp:
	default:
	}

	<-ctx.Done()
	select {
	case r.cancelledCh <- struct{}{}:
	default:
	}
	return RunResult{ExitCode: -1}, ctx.Err()
}

func (r *bridgeMockRunner) execCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.execCalls)
}

func setupBridgeTestService(t *testing.T, serverURL string, runner *bridgeMockRunner) (*Service, func()) {
	t.Helper()
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	data, err := json.Marshal(map[string]any{
		"g4": map[string]any{
			"name":        "g4",
			"endpoint":    "m-s-abc123",
			"accelerator": "L4",
			"variant":     "GPU",
			"kernel_id":   "kernel-123",
			"url":         serverURL,
			"token":       "bridge-token",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessFile, data, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc := NewService(runner, store)
	svc.SetKernelBridgeEnabled(true)
	return svc, func() {
		svc.Shutdown()
		store.Close()
	}
}

func TestKernelBridgeLifecycleAndYield(t *testing.T) {
	var (
		kernelState    atomic.Value
		interruptCalls atomic.Int32
	)
	kernelState.Store("idle")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/kernels":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"kernel-123","name":"python3","execution_state":"` + kernelState.Load().(string) + `","last_activity":"2026-12-06T14:39:19Z","connections":1}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/kernels/kernel-123/interrupt":
			interruptCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	runner := newBridgeMockRunner()
	svc, cleanup := setupBridgeTestService(t, srv.URL, runner)
	defer cleanup()

	var hasTask atomic.Bool
	var directOp atomic.Bool
	svc.SetKernelBridgeCallbacks(
		func(key string) bool { return key == "g4" && hasTask.Load() },
		func(key string) bool { return key == "g4" && directOp.Load() },
	)

	// 1. No background task -> never launches colab exec
	svc.SyncKernelBridge("g4")
	time.Sleep(120 * time.Millisecond)
	if cnt := runner.execCount(); cnt != 0 {
		t.Fatalf("expected 0 exec calls without active background task, got %d", cnt)
	}

	// 2. Background task starts -> launches `exec -s g4 --timeout 0 -f ...jasna_task_bridge.py`
	hasTask.Store(true)
	svc.SyncKernelBridge("g4")
	var firstArgs []string
	select {
	case firstArgs = <-runner.startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for kernel bridge exec to start")
	}
	joined := strings.Join(firstArgs, " ")
	if !strings.Contains(joined, "exec -s g4 --timeout 0 -f ") || !strings.Contains(joined, KernelBridgeScriptName) {
		t.Fatalf("unexpected bridge exec args: %v", firstArgs)
	}

	// Task finishes -> immediately cancels exec and sends /interrupt
	hasTask.Store(false)
	svc.SyncKernelBridge("g4")
	select {
	case <-runner.cancelledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for bridge exec cancellation when task finished")
	}
	if interruptCalls.Load() < 1 {
		t.Fatalf("expected remote /interrupt when stopping bridge, got %d", interruptCalls.Load())
	}

	// 3. YieldKernelBridge stops bridge and blocks immediate restart inside hold window
	prevInterrupts := interruptCalls.Load()
	hasTask.Store(true)
	svc.SyncKernelBridge("g4")
	select {
	case <-runner.startedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second bridge start")
	}
	countBeforeYield := runner.execCount()
	svc.YieldKernelBridge(context.Background(), "g4", 5*time.Second)
	select {
	case <-runner.cancelledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for YieldKernelBridge cancellation")
	}
	if interruptCalls.Load() <= prevInterrupts {
		t.Fatalf("expected YieldKernelBridge to send kernel interrupt")
	}
	svc.SyncKernelBridge("g4")
	time.Sleep(120 * time.Millisecond)
	if runner.execCount() != countBeforeYield {
		t.Fatalf("expected bridge not to restart during yield window, before=%d after=%d", countBeforeYield, runner.execCount())
	}
}

func TestKernelBridgeSkipsWhenExternalKernelAlreadyBusy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/kernels" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"kernel-123","name":"python3","execution_state":"busy","last_activity":"2026-12-06T14:39:19Z","connections":1}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	runner := newBridgeMockRunner()
	svc, cleanup := setupBridgeTestService(t, srv.URL, runner)
	defer cleanup()

	svc.SetKernelBridgeCallbacks(
		func(key string) bool { return key == "g4" },
		nil,
	)
	svc.SyncKernelBridge("g4")
	time.Sleep(150 * time.Millisecond)
	if cnt := runner.execCount(); cnt != 0 {
		t.Fatalf("expected bridge not to launch when external kernel is already busy, got %d calls", cnt)
	}
}

func TestKernelBridgeLabelDeduplication(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/kernels" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"kernel-123","name":"python3","execution_state":"busy","last_activity":"2026-12-06T14:39:19Z","connections":1}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	runner := newBridgeMockRunner()
	runner.statusRunning.Store(KernelBridgeScriptName)
	svc, cleanup := setupBridgeTestService(t, srv.URL, runner)
	defer cleanup()

	var jasnaBusy atomic.Bool
	jasnaBusy.Store(true)
	svc.SetActivityProvider(func(sessionKey string) (bool, string) {
		if sessionKey == "g4" && jasnaBusy.Load() {
			return true, "Jasna 任务"
		}
		return false, ""
	})

	ctx := context.Background()
	st1, err := svc.GetSessionStatus(ctx, "g4")
	if err != nil {
		t.Fatalf("GetSessionStatus failed: %v", err)
	}
	if st1.Status != "BUSY" || st1.Running != "Jasna 任务" {
		t.Fatalf("expected Running='Jasna 任务' without duplicate bridge label, got Status=%q Running=%q", st1.Status, st1.Running)
	}

	// If no other label is present, bridge running falls back to "Jasna 内核桥接" instead of raw filename.
	jasnaBusy.Store(false)
	st2, err := svc.GetSessionStatus(ctx, "g4")
	if err != nil {
		t.Fatalf("GetSessionStatus failed: %v", err)
	}
	if st2.Status != "BUSY" || st2.Running != "Jasna 内核桥接" {
		t.Fatalf("expected fallback Running='Jasna 内核桥接', got Status=%q Running=%q", st2.Status, st2.Running)
	}
}

func TestKernelBridgeCrossProcessYield(t *testing.T) {
	var interruptCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/kernels":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"kernel-123","name":"python3","execution_state":"busy","last_activity":"2026-12-06T14:39:19Z","connections":1}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/kernels/kernel-123/interrupt":
			interruptCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	writeSessions := func(t *testing.T, sessFile string, lastExecFile string) {
		t.Helper()
		data, err := json.Marshal(map[string]any{
			"g4": map[string]any{
				"name":           "g4",
				"endpoint":       "m-s-abc123",
				"accelerator":    "L4",
				"variant":        "GPU",
				"kernel_id":      "kernel-123",
				"url":            srv.URL,
				"token":          "bridge-token",
				"last_execution": []any{lastExecFile, "", "2026-12-06 23:35:00"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sessFile, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("interrupts leftover bridge execution after restart", func(t *testing.T) {
		interruptCalls.Store(0)
		tmp := t.TempDir()
		sessFile := filepath.Join(tmp, "sessions.json")
		writeSessions(t, sessFile, KernelBridgeScriptName)

		store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
			SessionConfigPath: sessFile,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()

		svc := NewService(newBridgeMockRunner(), store)
		svc.SetKernelBridgeEnabled(true)
		defer svc.Shutdown()

		svc.YieldKernelBridge(context.Background(), "g4", 10*time.Second)
		if got := interruptCalls.Load(); got != 1 {
			t.Fatalf("expected 1 interrupt call for leftover bridge after restart, got %d", got)
		}
	})

	t.Run("does not interrupt non-bridge user execution after restart", func(t *testing.T) {
		interruptCalls.Store(0)
		tmp := t.TempDir()
		sessFile := filepath.Join(tmp, "sessions.json")
		writeSessions(t, sessFile, "train.py")

		store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
			SessionConfigPath: sessFile,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()

		svc := NewService(newBridgeMockRunner(), store)
		svc.SetKernelBridgeEnabled(true)
		defer svc.Shutdown()

		svc.YieldKernelBridge(context.Background(), "g4", 10*time.Second)
		if got := interruptCalls.Load(); got != 0 {
			t.Fatalf("expected 0 interrupt calls for user train.py execution, got %d", got)
		}
	})
}

type failingStreamBridgeRunner struct {
	bridgeMockRunner
	calls atomic.Int32
}

func (r *failingStreamBridgeRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	r.calls.Add(1)
	return RunResult{ExitCode: 1}, context.DeadlineExceeded
}

func TestKernelBridgeDoesNotHoldLockInHasBackgroundTask(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/kernels" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"kernel-123","name":"python3","execution_state":"idle","last_activity":"2026-12-06T14:39:19Z","connections":0}]`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"m-s-abc123","url":"`+srv.URL+`","token":"tok"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &failingStreamBridgeRunner{}
	svc := NewService(runner, store)
	svc.SetKernelBridgeEnabled(true)
	defer svc.Shutdown()

	checkedDone := make(chan struct{})
	var checkedOnce sync.Once
	var hasTaskCalls atomic.Int32

	svc.SetKernelBridgeCallbacks(func(sessionKey string) bool {
		if hasTaskCalls.Add(1) >= 2 {
			// Second call comes from runBridgeExec retry scheduling; acquiring b.mu
			// here must not deadlock now that b.mu is released before hasTaskFn(key).
			svc.bridge.mu.Lock()
			svc.bridge.mu.Unlock()
			checkedOnce.Do(func() { close(checkedDone) })
			return false
		}
		return true
	}, func(string) bool { return false })

	// Launch bridge once; RunStream fails immediately so runBridgeExec enters retry evaluation.
	svc.SyncKernelBridge("g4")
	select {
	case <-checkedDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for non-deadlocking hasBackgroundTask check inside runBridgeExec")
	}
	if runner.calls.Load() != 1 {
		t.Fatalf("expected 1 RunStream call, got %d", runner.calls.Load())
	}
}
