package colab

import (
	"bufio"
	"context"
	"errors"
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

func TestStartDriveMountAutoDetectsAuthAndCompletes(t *testing.T) {
	svc := newDriveMountTestService(t, true)
	svc.driveAuthPollInterval = 20 * time.Millisecond

	var probeCalls atomic.Int32
	svc.driveAuthProber = func(_ context.Context, _ string, _ string) (bool, error) {
		if probeCalls.Add(1) >= 3 {
			return true, nil
		}
		return false, nil
	}

	var onMountedCalls atomic.Int32
	if _, err := svc.StartDriveMount("g4", "/content/drive", func() {
		onMountedCalls.Add(1)
	}); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "succeeded" {
			if !cur.Mounted || onMountedCalls.Load() != 1 || probeCalls.Load() < 3 {
				t.Fatalf("expected auto-confirmed mount completion, cur=%+v calls=%d probes=%d", cur, onMountedCalls.Load(), probeCalls.Load())
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for auto-detected Drive mount completion, last=%+v probes=%d", svc.GetDriveMountStatus("g4"), probeCalls.Load())
}

type alreadyMountedRunner struct {
	driveMountSpyRunner
}

func (r *alreadyMountedRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	onLine("stdout", "Drive already mounted at /content/drive; to attempt to forcibly remount, call drive.mount(\"/content/drive\", force_remount=True).")
	return RunResult{Stdout: "Drive already mounted at /content/drive; to attempt to forcibly remount, call drive.mount(\"/content/drive\", force_remount=True).\n"}, nil
}

func TestStartDriveMountAlreadyMountedOutput(t *testing.T) {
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
	svc := NewService(&alreadyMountedRunner{}, store)
	t.Cleanup(svc.Shutdown)

	var onMountedCalls atomic.Int32
	if _, err := svc.StartDriveMount("g4", "/content/drive", func() {
		onMountedCalls.Add(1)
	}); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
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
	t.Fatalf("timed out waiting for already-mounted state, last=%+v", svc.GetDriveMountStatus("g4"))
}

func TestProbeDriveCredentialsPropagationHTTP(t *testing.T) {
	var mu sync.Mutex
	var postAttempt int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tun/m/credentials-propagation/m-s-test" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("dryrun") != "true" || q.Get("authtype") != "dfs_ephemeral" || q.Get("propagate") != "true" {
			t.Fatalf("unexpected query params: %s", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "Bearer test-access-tok" {
			t.Fatalf("missing bearer token: %q", r.Header.Get("Authorization"))
		}
		switch r.Method {
		case http.MethodGet:
			_, _ = w.Write([]byte(")]}'\n{\"token\":\"xsrf-123\"}"))
		case http.MethodPost:
			if r.Header.Get("X-Goog-Colab-Token") != "xsrf-123" {
				t.Fatalf("missing xsrf header: %q", r.Header.Get("X-Goog-Colab-Token"))
			}
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Fatalf("ParseMultipartForm failed: %v", err)
			}
			if got := r.FormValue("file_id"); got != "empty.ipynb" {
				t.Fatalf("expected file_id=empty.ipynb, got %q", got)
			}
			mu.Lock()
			postAttempt++
			curAttempt := postAttempt
			mu.Unlock()
			if curAttempt == 1 {
				_, _ = w.Write([]byte(")]}'\n{\"success\":false,\"unauthorized_redirect_uri\":\"https://accounts.google.com/o/oauth2/auth\"}"))
				return
			}
			_, _ = w.Write([]byte(")]}'\n{\"success\":true}"))
		default:
			t.Fatalf("unexpected method: %s", r.Method)
		}
	}))
	defer srv.Close()

	granted1, status1, err := probeDriveCredentialsPropagationHTTP(context.Background(), srv.Client(), srv.URL, "m-s-test", "test-access-tok")
	if err != nil || status1 != http.StatusOK || granted1 {
		t.Fatalf("first probe expected (false, 200, nil), got (%v, %d, %v)", granted1, status1, err)
	}

	granted2, status2, err := probeDriveCredentialsPropagationHTTP(context.Background(), srv.Client(), srv.URL, "m-s-test", "test-access-tok")
	if err != nil || status2 != http.StatusOK || !granted2 {
		t.Fatalf("second probe expected (true, 200, nil), got (%v, %d, %v)", granted2, status2, err)
	}
}

type hangingDriveMountRunner struct {
	hangFirst atomic.Bool
	calls     atomic.Int32
}

func (r *hangingDriveMountRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *hangingDriveMountRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (r *hangingDriveMountRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	return RunResult{}, nil
}

func (r *hangingDriveMountRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	n := r.calls.Add(1)
	if r.hangFirst.Load() && n == 1 {
		onLine("stdout", "[colab] Mounting Google Drive to '/content/drive' on g4...")
		<-ctx.Done()
		return RunResult{ExitCode: -1}, ctx.Err()
	}
	onLine("stdout", "Mounted at /content/drive")
	return RunResult{Stdout: "Mounted at /content/drive\n"}, nil
}

func TestStartDriveMountStartingTimeoutAbortsAndInterruptsKernel(t *testing.T) {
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

	runner := &hangingDriveMountRunner{}
	runner.hangFirst.Store(true)
	svc := NewService(runner, store)
	svc.driveMountStartingTimeout = 80 * time.Millisecond
	var interruptCalls atomic.Int32
	svc.driveMountInterruptHook = func(_ context.Context, ref SessionRef) {
		if ref.SessionName == "g4" {
			interruptCalls.Add(1)
		}
	}
	defer svc.Shutdown()

	if _, err := svc.StartDriveMount("g4", "/content/drive", nil); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	var failed DriveMountState
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "failed" {
			failed = cur
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if failed.Stage != "failed" || !strings.Contains(failed.Error, "超时") {
		t.Fatalf("expected failed timeout state, got %+v", svc.GetDriveMountStatus("g4"))
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && interruptCalls.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if interruptCalls.Load() == 0 {
		t.Fatalf("expected driveMountInterruptHook to be called on starting timeout")
	}

	if _, err := svc.StartDriveMount("g4", "/content/drive", nil); err != nil {
		t.Fatalf("retry StartDriveMount failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "succeeded" && cur.Mounted {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for retry StartDriveMount to succeed, last=%+v", svc.GetDriveMountStatus("g4"))
}

func TestCancelDriveMountInterruptsKernelAndAllowsImmediateRestart(t *testing.T) {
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

	runner := &hangingDriveMountRunner{}
	runner.hangFirst.Store(true)
	svc := NewService(runner, store)
	var interruptCalls atomic.Int32
	svc.driveMountInterruptHook = func(_ context.Context, ref SessionRef) {
		if ref.SessionName == "g4" {
			interruptCalls.Add(1)
		}
	}
	defer svc.Shutdown()

	if _, err := svc.StartDriveMount("g4", "/content/drive", nil); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runner.calls.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}

	st := svc.CancelDriveMount("g4")
	if st.Stage != "cancelled" {
		t.Fatalf("expected immediate cancelled state, got %+v", st)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && interruptCalls.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if interruptCalls.Load() == 0 {
		t.Fatalf("expected driveMountInterruptHook to be called on CancelDriveMount")
	}

	var mounted atomic.Int32
	if _, err := svc.StartDriveMount("g4", "/content/drive", func() { mounted.Add(1) }); err != nil {
		t.Fatalf("restart StartDriveMount failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "succeeded" && cur.Mounted && mounted.Load() == 1 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for immediate restart StartDriveMount to succeed, last=%+v", svc.GetDriveMountStatus("g4"))
}

func TestCancelDriveMountClearsStaleRunningInSessionsJSON(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"g4":{"name":"g4","endpoint":"m-s-test","running":"automation(drivemount)"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	runner := &hangingDriveMountRunner{}
	runner.hangFirst.Store(true)
	svc := NewService(runner, store)
	svc.driveMountInterruptHook = func(_ context.Context, _ SessionRef) {}
	defer svc.Shutdown()

	if _, err := svc.StartDriveMount("g4", "/content/drive", nil); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runner.calls.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}

	st := svc.CancelDriveMount("g4")
	if st.Stage != "cancelled" {
		t.Fatalf("expected cancelled state, got %+v", st)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		m, loadErr := loadLocalSessions(sessionsPath)
		if loadErr == nil && strings.TrimSpace(m["g4"].Running) == "" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	m, _ := loadLocalSessions(sessionsPath)
	t.Fatalf("expected stale running marker cleared from sessions.json, got %q", m["g4"].Running)
}

func TestProbeDriveCredentialsPropagationHTTPCookieAndCommaXSSI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			http.SetCookie(w, &http.Cookie{Name: "colab_xsrf", Value: "cookie-val", Path: "/"})
			_, _ = w.Write([]byte(")]}',\n{\"token\":\"xsrf-123\"}"))
		case http.MethodPost:
			c, err := r.Cookie("colab_xsrf")
			if err != nil || c.Value != "cookie-val" {
				http.Error(w, "missing cookie", http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(")]}',\n{\"success\":true}"))
		default:
			t.Fatalf("unexpected method: %s", r.Method)
		}
	}))
	defer srv.Close()

	baseClient := &http.Client{Transport: srv.Client().Transport, Timeout: 5 * time.Second}
	granted, status, err := probeDriveCredentialsPropagationHTTP(context.Background(), baseClient, srv.URL, "m-s-test", "tok-123")
	if err != nil || status != http.StatusOK || !granted {
		t.Fatalf("expected (true, 200, nil), got (%v, %d, %v)", granted, status, err)
	}
	if baseClient.Jar != nil {
		t.Fatalf("expected caller http.Client.Jar to remain nil")
	}
}

type connectingLineRunner struct {
	connectingEmitted chan struct{}
	emitOAuth         chan struct{}
}

func (r *connectingLineRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *connectingLineRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *connectingLineRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	return RunResult{}, nil
}
func (r *connectingLineRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	onLine("stdout", "[colab] Intercepted Drive Auth Request. Connecting to https://colab.research.google.com...")
	close(r.connectingEmitted)
	select {
	case <-r.emitOAuth:
	case <-ctx.Done():
		return RunResult{ExitCode: -1}, ctx.Err()
	}
	onLine("stdout", "[colab] REQUIRED: Google Drive Authorization needed.")
	onLine("stdout", "Please visit:")
	onLine("stdout", "https://accounts.google.com/o/oauth2/auth?client_id=999")
	if opts.Stdin != nil {
		rd := bufio.NewReader(opts.Stdin)
		_, _ = rd.ReadString('\n')
	}
	onLine("stdout", "Mounted at /content/drive")
	return RunResult{Stdout: "Mounted at /content/drive\n"}, nil
}

func TestDriveMountConnectingLineDoesNotTriggerPrematureAwaitingAuth(t *testing.T) {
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

	runner := &connectingLineRunner{
		connectingEmitted: make(chan struct{}),
		emitOAuth:         make(chan struct{}),
	}
	svc := NewService(runner, store)
	defer svc.Shutdown()

	if _, err := svc.StartDriveMount("g4", "/content/drive", nil); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	<-runner.connectingEmitted
	time.Sleep(30 * time.Millisecond)
	early := svc.GetDriveMountStatus("g4")
	if early.Stage != "starting" || early.AuthURL != "" {
		t.Fatalf("expected stage=starting and empty AuthURL after connecting line, got %+v", early)
	}

	close(runner.emitOAuth)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "awaiting_auth" {
			if !strings.Contains(cur.AuthURL, "accounts.google.com/o/oauth2/auth") {
				t.Fatalf("unexpected AuthURL: %q", cur.AuthURL)
			}
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := svc.GetDriveMountStatus("g4").Stage; got != "awaiting_auth" {
		t.Fatalf("expected awaiting_auth, got %q", got)
	}

	if _, err := svc.ConfirmDriveMount("g4"); err != nil {
		t.Fatalf("ConfirmDriveMount failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if svc.GetDriveMountStatus("g4").Stage == "succeeded" {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for drive mount completion, last=%+v", svc.GetDriveMountStatus("g4"))
}

func TestWatchDriveAuthStatusSurfacesProbeErrorsAndRecovers(t *testing.T) {
	svc := newDriveMountTestService(t, true)
	svc.driveAuthPollInterval = 15 * time.Millisecond

	var calls atomic.Int32
	unblockFourth := make(chan struct{})
	svc.driveAuthProber = func(_ context.Context, _ string, _ string) (bool, error) {
		n := calls.Add(1)
		if n <= 3 {
			return false, errors.New("probe network timeout")
		}
		if n == 4 {
			<-unblockFourth
			return false, nil
		}
		return true, nil
	}

	if _, err := svc.StartDriveMount("g4", "/content/drive", nil); err != nil {
		t.Fatalf("StartDriveMount failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	var sawProbeErr bool
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if strings.Contains(cur.AuthProbeError, "probe network timeout") {
			sawProbeErr = true
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !sawProbeErr {
		close(unblockFourth)
		t.Fatalf("expected AuthProbeError after 3 consecutive probe errors, got %+v", svc.GetDriveMountStatus("g4"))
	}

	close(unblockFourth)

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur := svc.GetDriveMountStatus("g4")
		if cur.Stage == "succeeded" {
			if cur.AuthProbeError != "" || !cur.Mounted {
				t.Fatalf("expected cleared AuthProbeError and Mounted=true, got %+v", cur)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for recovery to succeeded, last=%+v", svc.GetDriveMountStatus("g4"))
}
