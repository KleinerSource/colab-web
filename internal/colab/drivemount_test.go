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
