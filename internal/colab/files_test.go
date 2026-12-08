package colab

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jasna-studio/internal/config"
)

type mockSSHExec struct {
	statOut  string
	streamIn string
	released bool
	written  string
}

func (m *mockSSHExec) Exec(ctx context.Context, session, command string, stdin io.Reader) (string, string, error) {
	return m.statOut, "", nil
}

func (m *mockSSHExec) OpenReadStream(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
	rc := io.NopCloser(strings.NewReader(m.streamIn))
	return int64(len(m.streamIn)), rc, func() { m.released = true }, nil
}

func (m *mockSSHExec) OpenWriteStream(ctx context.Context, session, remotePath string, r io.Reader) error {
	b, _ := io.ReadAll(r)
	m.written = string(b)
	return nil
}

type fileOpMockRunner struct {
	calls [][]string
	reply string
}

func (m *fileOpMockRunner) BuildCommandArgs(args ...string) []string { return args }
func (m *fileOpMockRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (m *fileOpMockRunner) Run(ctx context.Context, opts RunOptions, args ...string) (RunResult, error) {
	m.calls = append(m.calls, append([]string(nil), args...))
	return RunResult{Stdout: m.reply}, nil
}

func (m *fileOpMockRunner) RunStream(ctx context.Context, opts RunOptions, onLine StreamCallback, args ...string) (RunResult, error) {
	return m.Run(ctx, opts, args...)
}

func TestFileOperationsSafetyAndValidation(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &fileOpMockRunner{reply: `__COLAB_WEB_FOP__{"ok":true,"paths":["/content/b.py"]}`}
	svc := NewService(runner, store)

	// 1. Protected paths
	for _, p := range []string{"/", "/content", "/root", "/etc", "/usr"} {
		if !isProtectedPath(p) {
			t.Fatalf("expected %q to be protected", p)
		}
	}
	if isProtectedPath("/content/a.py") {
		t.Fatalf("expected /content/a.py not to be protected")
	}

	// 2. Reject missing session without touching runner
	if _, err := svc.MovePaths(context.Background(), "missing", []string{"/content/a.py"}, "", "b.py", false); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session rejection, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls for missing session, got %v", runner.calls)
	}

	// 3. Reject invalid rename names & protected delete/move
	if _, err := svc.MovePaths(context.Background(), "g4", []string{"/content/a.py"}, "", "../evil", false); err == nil {
		t.Fatalf("expected rename with .. to fail")
	}
	if _, err := svc.DeletePaths(context.Background(), "g4", []string{"/content"}); err == nil {
		t.Fatalf("expected deleting /content to fail")
	}
	if err := svc.ChmodPath(context.Background(), "g4", "/content/run.sh", "999"); err == nil {
		t.Fatalf("expected invalid octal chmod mode to fail")
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls on invalid input validation, got %v", runner.calls)
	}

	// 4. Valid operations call `exec` cleanly
	paths, err := svc.MovePaths(context.Background(), "g4", []string{"/content/a.py"}, "", "b.py", false)
	if err != nil || len(paths) != 1 || paths[0] != "/content/b.py" {
		t.Fatalf("unexpected MovePaths result: paths=%v err=%v", paths, err)
	}
	runner.reply = `__COLAB_WEB_FOP__{"ok":true,"paths":["/content/sub/b.py"]}`
	if _, err := svc.CopyPaths(context.Background(), "g4", []string{"/content/b.py"}, "/content/sub", false); err != nil {
		t.Fatalf("CopyPaths failed: %v", err)
	}
	runner.reply = `__COLAB_WEB_FOP__{"ok":true,"dest_dir":"/content/out"}`
	if dest, err := svc.ExtractArchive(context.Background(), "g4", "/content/a.zip", "/content/out"); err != nil || dest != "/content/out" {
		t.Fatalf("ExtractArchive failed: dest=%q err=%v", dest, err)
	}
	runner.reply = `__COLAB_WEB_FOP__{"ok":true,"output":"/content/pack.zip"}`
	if outZip, err := svc.CompressPaths(context.Background(), "g4", []string{"/content/b.py"}, "/content/pack.zip"); err != nil || outZip != "/content/pack.zip" {
		t.Fatalf("CompressPaths failed: out=%q err=%v", outZip, err)
	}
	runner.reply = `__COLAB_WEB_FOP__{"ok":true}`
	if err := svc.ChmodPath(context.Background(), "g4", "/content/run.sh", "755"); err != nil {
		t.Fatalf("ChmodPath failed: %v", err)
	}
	if len(runner.calls) != 5 {
		t.Fatalf("expected 5 exec calls, got %d", len(runner.calls))
	}

	// 5. Streaming download & upload via mock SSHExecutor (zero CLI calls)
	sshMock := &mockSSHExec{
		statOut:  "FILE|1024",
		streamIn: "STREAMING_VIDEO_BYTES",
	}
	svc.SetSSHExecutor(sshMock)

	// Python fallback when SSH key isn't present in temp dir
	runner.reply = `__COLAB_WEB_FOP__{"ok":true,"exists":true,"is_dir":false,"size":2048}`
	st, err := svc.StatFile(context.Background(), "g4", "/content/video.mkv")
	if err != nil || !st.Exists || st.Size != 2048 {
		t.Fatalf("unexpected StatFile result: %+v err=%v", st, err)
	}

	fn, sz, rc, closeFn, err := svc.OpenDownloadStream(context.Background(), "g4", "/content/video.mkv")
	if err != nil || fn != "video.mkv" || sz != int64(len("STREAMING_VIDEO_BYTES")) {
		t.Fatalf("unexpected OpenDownloadStream result: fn=%q sz=%d err=%v", fn, sz, err)
	}
	gotBytes, _ := io.ReadAll(rc)
	closeFn()
	if string(gotBytes) != "STREAMING_VIDEO_BYTES" || !sshMock.released {
		t.Fatalf("unexpected stream data=%q released=%v", string(gotBytes), sshMock.released)
	}

	if err := svc.UploadFile(context.Background(), "g4", "/content/up.txt", "up.txt", strings.NewReader("FAST_SSH_UPLOAD")); err != nil {
		t.Fatalf("unexpected streaming UploadFile err: %v", err)
	}
	if sshMock.written != "FAST_SSH_UPLOAD" {
		t.Fatalf("expected streaming SSH upload payload, got %q", sshMock.written)
	}
}

func TestListFilesPrefersSSHExecutor(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &fileOpMockRunner{}
	svc := NewService(runner, store)
	sshMock := &mockSSHExec{
		statOut: `__COLAB_WEB_LS__[{"name":"demo.mp4","path":"/content/demo.mp4","is_dir":false,"size":1024}]`,
	}
	svc.SetSSHExecutor(sshMock)

	entries, err := svc.ListFiles(context.Background(), "g4", "/content", true)
	if err != nil {
		t.Fatalf("ListFiles failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "demo.mp4" || entries[0].Size == nil || *entries[0].Size != 1024 {
		t.Fatalf("unexpected ListFiles entries: %+v", entries)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI runner calls when SSH succeeds, got %d (%v)", len(runner.calls), runner.calls)
	}
}

type recordingSSHExec struct {
	calls   []string
	stdins  []string
	handler func(command string, stdin string) (string, string, error)
}

func (m *recordingSSHExec) Exec(ctx context.Context, session, command string, stdin io.Reader) (string, string, error) {
	var stdinText string
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		stdinText = string(b)
	}
	m.calls = append(m.calls, command)
	m.stdins = append(m.stdins, stdinText)
	if m.handler != nil {
		return m.handler(command, stdinText)
	}
	return "", "", nil
}

func (m *recordingSSHExec) OpenReadStream(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
	return 0, io.NopCloser(strings.NewReader("")), func() {}, nil
}

func (m *recordingSSHExec) OpenWriteStream(ctx context.Context, session, remotePath string, r io.Reader) error {
	return nil
}

func TestFileOpsPreferSSHAndFallback(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &fileOpMockRunner{}
	svc := NewService(runner, store)
	sshMock := &recordingSSHExec{}
	svc.SetSSHExecutor(sshMock)

	// 1. MakeDir, MovePaths, CopyPaths, DeletePaths, RemoveFile all succeed via SSH with 0 CLI calls.
	sshMock.handler = func(command, _ string) (string, string, error) {
		if command != "python3 -" {
			t.Fatalf("expected python3 - command, got %q", command)
		}
		return `__COLAB_WEB_FOP__{"ok":true,"paths":["/content/out"],"path":"/content/newdir"}`, "", nil
	}
	if err := svc.MakeDir(context.Background(), "g4", "/content/newdir"); err != nil {
		t.Fatalf("MakeDir via SSH failed: %v", err)
	}
	if paths, err := svc.MovePaths(context.Background(), "g4", []string{"/content/a"}, "/content/out", "", false); err != nil || len(paths) != 1 {
		t.Fatalf("MovePaths via SSH failed: paths=%v err=%v", paths, err)
	}
	if paths, err := svc.CopyPaths(context.Background(), "g4", []string{"/content/a"}, "/content/out", false); err != nil || len(paths) != 1 {
		t.Fatalf("CopyPaths via SSH failed: paths=%v err=%v", paths, err)
	}
	if paths, err := svc.DeletePaths(context.Background(), "g4", []string{"/content/a"}); err != nil || len(paths) != 1 {
		t.Fatalf("DeletePaths via SSH failed: paths=%v err=%v", paths, err)
	}
	if err := svc.RemoveFile(context.Background(), "g4", "/content/a"); err != nil {
		t.Fatalf("RemoveFile via SSH failed: %v", err)
	}
	if len(sshMock.calls) != 5 {
		t.Fatalf("expected 5 SSH calls, got %d", len(sshMock.calls))
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls when SSH handles file ops, got %v", runner.calls)
	}

	// 2. Remote filesystem error returned by SSH must propagate immediately without fallback to CLI.
	sshMock.handler = func(_, _ string) (string, string, error) {
		return `__COLAB_WEB_FOP__{"ok":false,"error":"Permission denied"}`, "", nil
	}
	if err := svc.MakeDir(context.Background(), "g4", "/root/denied"); err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("expected Permission denied error, got %v", err)
	}
	if _, err := svc.CopyPaths(context.Background(), "g4", []string{"/content/a"}, "/root/denied", false); err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("expected Permission denied error from CopyPaths, got %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI fallback calls on remote filesystem errors, got %v", runner.calls)
	}

	// 3. SSH transport error (no sentinel) falls back cleanly to colab exec.
	sshMock.handler = func(_, _ string) (string, string, error) {
		return "", "dial error", errors.New("ssh dial timeout")
	}
	runner.reply = `__COLAB_WEB_FOP__{"ok":true,"path":"/content/fallback_dir","paths":["/content/moved"]}`
	if err := svc.MakeDir(context.Background(), "g4", "/content/fallback_dir"); err != nil {
		t.Fatalf("MakeDir fallback failed: %v", err)
	}
	if paths, err := svc.MovePaths(context.Background(), "g4", []string{"/content/a"}, "/content/dest", "", false); err != nil || len(paths) != 1 || paths[0] != "/content/moved" {
		t.Fatalf("MovePaths fallback failed: paths=%v err=%v", paths, err)
	}
	if len(runner.calls) != 2 {
		t.Fatalf("expected 2 CLI fallback calls after SSH transport failure, got %d", len(runner.calls))
	}
}

func TestEnsureDirsAndListFilesDriveGuard(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"g4":{"name":"g4","endpoint":"gpu-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "cfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	var capturedScripts []string
	sshMock := &recordingSSHExec{
		handler: func(command, stdin string) (string, string, error) {
			capturedScripts = append(capturedScripts, stdin)
			if strings.Contains(stdin, "__COLAB_WEB_LS__") {
				return `__COLAB_WEB_LS__[]`, "", nil
			}
			return `__COLAB_WEB_FOP__{"ok":true,"created":["/content/inputs"]}`, "", nil
		},
	}
	runner := &fileOpMockRunner{}
	svc := NewService(runner, store)
	svc.SetSSHExecutor(sshMock)

	if err := svc.EnsureDirs(context.Background(), "g4", []string{"/content/inputs", "/content/inputs/", "/content/drive/MyDrive/Jasna/output", "/"}); err != nil {
		t.Fatalf("EnsureDirs failed: %v", err)
	}
	if len(capturedScripts) != 1 || !strings.Contains(capturedScripts[0], "_is_drive_mounted()") || strings.Count(capturedScripts[0], "/content/inputs") != 1 {
		t.Fatalf("unexpected EnsureDirs script: %v", capturedScripts)
	}

	if _, err := svc.ListFilesWithAutoCreate(context.Background(), "g4", "/content/drive/MyDrive/Jasna/output", true, true); err != nil {
		t.Fatalf("ListFilesWithAutoCreate failed: %v", err)
	}
	if len(capturedScripts) != 2 || !strings.Contains(capturedScripts[1], "_is_drive_mounted()") || !strings.Contains(capturedScripts[1], "_auto_create = True") {
		t.Fatalf("unexpected ListFilesWithAutoCreate script: %v", capturedScripts)
	}
}
