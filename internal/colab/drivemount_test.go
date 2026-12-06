package colab

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/config"
)

type driveMountSpyRunner struct {
	interactive bool
}

func (r *driveMountSpyRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *driveMountSpyRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *driveMountSpyRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	return RunResult{}, nil
}

func (r *driveMountSpyRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	if !r.interactive {
		onLine("stdout", "[colab] Mounting Google Drive to '/content/drive' on g4...")
		onLine("stdout", "Mounted at /content/drive")
		return RunResult{Stdout: "Mounted at /content/drive\n"}, nil
	}
	onLine("stdout", "[colab] REQUIRED: Google Drive Authorization needed.")
	onLine("stdout", "Please visit:")
	onLine("stdout", "https://accounts.google.com/o/oauth2/auth?client_id=123")
	if opts.Stdin != nil {
		rd := bufio.NewReader(opts.Stdin)
		_, _ = rd.ReadString('\n')
	}
	onLine("stdout", "[colab] Authorizing VM...")
	onLine("stdout", "[colab] Credentials propagated. Resuming mount...")
	onLine("stdout", "Mounted at /content/drive")
	return RunResult{Stdout: "Mounted at /content/drive\n"}, nil
}

func newDriveMountTestService(t *testing.T, interactive bool) *Service {
	t.Helper()
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(&driveMountSpyRunner{interactive: interactive}, store)
	t.Cleanup(svc.Shutdown)
	return svc
}

func TestStartDriveMountAutoSucceeds(t *testing.T) {
	svc := newDriveMountTestService(t, false)
	var onMountedCalls atomic.Int32

	st, err := svc.StartDriveMount("g4", "/content/drive", func() {
		onMountedCalls.Add(1)
	})
	if err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}
	if st.ID == "" || st.MountPath != "/content/drive" {
		t.Fatalf("unexpected initial state: %+v", st)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "succeeded" {
			if !cur.Mounted || onMountedCalls.Load() != 1 {
				t.Fatalf("expected Mounted=true and onMounted called once, cur=%+v calls=%d", cur, onMountedCalls.Load())
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for auto drive mount, last=%+v", svc.GetDriveMountStatus("g4"))
}

func TestStartDriveMountInteractiveAuthAndConfirm(t *testing.T) {
	svc := newDriveMountTestService(t, true)
	var onMountedCalls atomic.Int32

	if _, err := svc.StartDriveMount("g4", "", func() {
		onMountedCalls.Add(1)
	}); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	var awaiting DriveMountState
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "awaiting_auth" {
			awaiting = cur
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if awaiting.Stage != "awaiting_auth" || !strings.Contains(awaiting.AuthURL, "accounts.google.com/o/oauth2/auth") {
		t.Fatalf("expected awaiting_auth with Google auth URL, got %+v", svc.GetDriveMountStatus("g4"))
	}

	if _, err := svc.ConfirmDriveMount("g4"); err != nil {
		t.Fatalf("ConfirmDriveMount failed: %v", err)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "succeeded" {
			if !cur.Mounted || onMountedCalls.Load() != 1 {
				t.Fatalf("expected Mounted=true and onMounted=1, got %+v calls=%d", cur, onMountedCalls.Load())
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for confirmed drive mount, last=%+v", svc.GetDriveMountStatus("g4"))
}

func TestDriveMountExpiredDeadlineDoesNotBlockActivityOrRestart(t *testing.T) {
	svc := newDriveMountTestService(t, false)

	svc.driveMu.Lock()
	if svc.driveMounts == nil {
		svc.driveMounts = make(map[string]*activeDriveMount)
	}
	svc.driveMounts["g4"] = &activeDriveMount{
		state: DriveMountState{
			ID:        "dm_stale",
			Session:   "g4",
			MountPath: "/content/drive",
			Stage:     "awaiting_auth",
		},
		deadline: time.Now().Add(-1 * time.Minute),
		done:     make(chan struct{}),
	}
	svc.driveMu.Unlock()

	if lbl := svc.activeDriveMountLabel("g4"); lbl != "" {
		t.Fatalf("expected expired drive mount not to report active label, got %q", lbl)
	}

	st, err := svc.StartDriveMount("g4", "/content/drive", nil)
	if err != nil {
		t.Fatalf("StartDriveMount after expired mount failed: %v", err)
	}
	if st.ID == "" || st.ID == "dm_stale" {
		t.Fatalf("expected a new drive mount job to replace expired one, got %+v", st)
	}
}

type driveMountBridgeRunner struct {
	driveMountSpyRunner
	execStarted chan []string
}

func (r *driveMountBridgeRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	if len(args) > 0 && args[0] == "exec" {
		cp := append([]string(nil), args...)
		select {
		case r.execStarted <- cp:
		default:
		}
		<-ctx.Done()
		return RunResult{ExitCode: -1}, ctx.Err()
	}
	return r.driveMountSpyRunner.RunStream(ctx, opts, onLine, args...)
}

func TestCancelDriveMountClearsYieldAndResumesBridge(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &driveMountBridgeRunner{
		driveMountSpyRunner: driveMountSpyRunner{interactive: true},
		execStarted:         make(chan []string, 4),
	}
	svc := NewService(runner, store)
	svc.SetKernelBridgeEnabled(true)
	svc.SetKernelBridgeCallbacks(func(key string) bool { return key == "g4" }, nil)
	defer svc.Shutdown()

	if _, err := svc.StartDriveMount("g4", "", nil); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if svc.GetDriveMountStatus("g4").Stage == "awaiting_auth" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := svc.GetDriveMountStatus("g4").Stage; got != "awaiting_auth" {
		t.Fatalf("expected awaiting_auth, got %q", got)
	}

	select {
	case args := <-runner.execStarted:
		t.Fatalf("bridge should not start while drive mount is awaiting_auth, got %v", args)
	case <-time.After(100 * time.Millisecond):
	}

	st := svc.CancelDriveMount("g4")
	if st.Stage != "cancelled" {
		t.Fatalf("expected cancelled state, got %+v", st)
	}

	select {
	case args := <-runner.execStarted:
		if !strings.Contains(strings.Join(args, " "), KernelBridgeScriptName) {
			t.Fatalf("expected bridge exec after CancelDriveMount, got %v", args)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for kernel bridge to resume after CancelDriveMount")
	}
}
