package filesvc

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
	"jasna-studio/internal/transport"
)

func TestLocalFileOperations(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	pool := sshpool.NewPool(nil, store)
	defer pool.Shutdown()

	exec := transport.NewExecutor(pool, store)
	reg := nodes.NewRegistry(store, nil)
	svc := NewService(nil, exec, reg, store)

	work := filepath.Join(tmp, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}

	if runtime.GOOS != "linux" {
		// Direct helper test on non-linux platforms
		if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("hello"), 0o644); err != nil {
			t.Fatal(err)
		}
		entries, err := listLocalFiles(work)
		if err != nil || len(entries) != 1 || entries[0].Name != "a.txt" {
			t.Fatalf("listLocalFiles failed: entries=%+v err=%v", entries, err)
		}
		zipOut := filepath.Join(tmp, "out.zip")
		if err := compressLocalZip([]string{filepath.Join(work, "a.txt")}, zipOut); err != nil {
			t.Fatalf("compressLocalZip failed: %v", err)
		}
		exDir := filepath.Join(tmp, "extracted")
		if err := extractLocalZip(zipOut, exDir); err != nil {
			t.Fatalf("extractLocalZip failed: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(exDir, "a.txt"))
		if err != nil || string(raw) != "hello" {
			t.Fatalf("extracted content mismatch: %q err=%v", string(raw), err)
		}
		return
	}

	_, _ = store.UpdateLocalNode(func(l *config.LocalNodeConfig) {
		l.Enabled = true
		l.WorkDir = work
	})
	ctx := context.Background()
	if err := svc.WriteTextFile(ctx, config.LocalNodeKey, filepath.Join(work, "note.txt"), "jasna"); err != nil {
		t.Fatalf("WriteTextFile failed: %v", err)
	}
	txt, err := svc.ReadTextFile(ctx, config.LocalNodeKey, filepath.Join(work, "note.txt"))
	if err != nil || txt != "jasna" {
		t.Fatalf("ReadTextFile mismatch: %q err=%v", txt, err)
	}
}

func TestAutoCreateConfiguredNodeDirectories(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	pool := sshpool.NewPool(nil, store)
	defer pool.Shutdown()

	exec := transport.NewExecutor(pool, store)
	reg := nodes.NewRegistry(store, nil)
	svc := NewService(nil, exec, reg, store)

	missingWork := filepath.Join(tmp, "auto_created", "jasna-work")
	_, _ = store.UpdateLocalNode(func(l *config.LocalNodeConfig) {
		l.Enabled = true
		l.WorkDir = missingWork
	})
	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:      "Auto Dir SSH",
		Enabled:   true,
		Host:      "127.0.0.1",
		WorkDir:   "/mnt/nvme2/pw/jasna-work",
		JasnaRoot: "/opt/jasna-pipeline",
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	sshNK, err := nodes.ParseNodeKey(nodes.FormatSSHNodeKey(node.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !svc.shouldAutoCreateDir(ctx, sshNK, "", "/home/root/jasna-work") {
		t.Fatal("expected empty remotePath to allow auto-creating default workspace dir")
	}
	if !svc.shouldAutoCreateDir(ctx, sshNK, "/opt/jasna-pipeline", "/opt/jasna-pipeline") {
		t.Fatal("expected configured SSH jasna_root to trigger auto-create")
	}
	if !svc.shouldAutoCreateDir(ctx, sshNK, "/mnt/nvme2/pw/jasna-work/outputs", "/mnt/nvme2/pw/jasna-work/outputs") {
		t.Fatal("expected default SSH output_dir under work_dir to trigger auto-create")
	}
	if !svc.shouldAutoCreateDir(ctx, sshNK, "/mnt/nvme2/pw/jasna-work/jasna-archive", "/mnt/nvme2/pw/jasna-work/jasna-archive") {
		t.Fatal("expected default SSH local_copy_dir under work_dir to trigger auto-create")
	}
	colabNK, err := nodes.ParseNodeKey("g_test")
	if err != nil {
		t.Fatal(err)
	}
	if !svc.shouldAutoCreateDir(ctx, colabNK, "/content/outputs", "/content/outputs") {
		t.Fatal("expected Colab default /content/outputs to trigger auto-create")
	}
	if svc.shouldAutoCreateDir(ctx, sshNK, "/etc/random-unconfigured", "/etc/random-unconfigured") {
		t.Fatal("unexpected auto-create for arbitrary unconfigured directory")
	}

	if runtime.GOOS == "linux" {
		entries, err := svc.ListFiles(ctx, config.LocalNodeKey, missingWork, false)
		if err != nil {
			t.Fatalf("expected ListFiles to auto-create configured missing work_dir, got %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected empty entries in newly created dir, got %d", len(entries))
		}
		if st, statErr := os.Stat(missingWork); statErr != nil || !st.IsDir() {
			t.Fatalf("expected %s to exist as directory, statErr=%v", missingWork, statErr)
		}
	}
}

type mockRemoteExec struct {
	calls   []string
	stdins  []string
	handler func(nodeKey, command, stdin string) (string, string, error)
}

func (m *mockRemoteExec) Exec(ctx context.Context, nodeKey, command string, stdin io.Reader) (string, string, error) {
	var stdinText string
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		stdinText = string(b)
	}
	m.calls = append(m.calls, command)
	m.stdins = append(m.stdins, stdinText)
	if m.handler != nil {
		return m.handler(nodeKey, command, stdinText)
	}
	return "", "", nil
}

func (m *mockRemoteExec) OpenReadStream(ctx context.Context, nodeKey, remotePath string) (int64, io.ReadCloser, func(), error) {
	return 0, io.NopCloser(strings.NewReader("")), func() {}, nil
}

func (m *mockRemoteExec) OpenWriteStream(ctx context.Context, nodeKey, remotePath string, r io.Reader) error {
	return nil
}

func TestLocalCopySameDirAndSafety(t *testing.T) {
	tmp := t.TempDir()
	srcFile := filepath.Join(tmp, "a.txt")
	if err := os.WriteFile(srcFile, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Copy into same directory with overwrite=false -> creates a_copy.txt, preserves a.txt
	copied, err := copyLocalPaths([]string{srcFile}, tmp, false)
	if err != nil {
		t.Fatalf("same-dir copyLocalPaths (overwrite=false) failed: %v", err)
	}
	if len(copied) != 1 || filepath.Base(copied[0]) != "a_copy.txt" {
		t.Fatalf("expected a_copy.txt, got %v", copied)
	}
	if raw, err := os.ReadFile(srcFile); err != nil || string(raw) != "original" {
		t.Fatalf("expected original source preserved, got %q err=%v", string(raw), err)
	}

	// 2. Copy into same directory with overwrite=true -> creates a_copy2.txt, does NOT destroy a.txt
	copied2, err := copyLocalPaths([]string{srcFile}, tmp, true)
	if err != nil {
		t.Fatalf("same-dir copyLocalPaths (overwrite=true) failed: %v", err)
	}
	if len(copied2) != 1 || filepath.Base(copied2[0]) != "a_copy2.txt" {
		t.Fatalf("expected a_copy2.txt, got %v", copied2)
	}
	if raw, err := os.ReadFile(srcFile); err != nil || string(raw) != "original" {
		t.Fatalf("expected source intact after same-dir overwrite=true copy, got %q err=%v", string(raw), err)
	}

	// 3. Reject copying/moving a directory into itself or its own subdirectory
	dirA := filepath.Join(tmp, "dirA")
	subDir := filepath.Join(dirA, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := copyLocalPaths([]string{dirA}, dirA, false); err == nil || !strings.Contains(err.Error(), "自身或子目录") {
		t.Fatalf("expected self copy error, got %v", err)
	}
	if _, err := copyLocalPaths([]string{dirA}, subDir, false); err == nil || !strings.Contains(err.Error(), "自身或子目录") {
		t.Fatalf("expected subdir copy error, got %v", err)
	}
	if _, err := moveLocalPaths([]string{dirA}, subDir, "", false); err == nil || !strings.Contains(err.Error(), "自身或子目录") {
		t.Fatalf("expected subdir move error, got %v", err)
	}

	// 4. Renaming a.txt to a.txt with overwrite=true preserves a.txt
	renamed, err := moveLocalPaths([]string{srcFile}, "", "a.txt", true)
	if err != nil || len(renamed) != 1 || renamed[0] != srcFile {
		t.Fatalf("same-name rename failed: renamed=%v err=%v", renamed, err)
	}
	if raw, err := os.ReadFile(srcFile); err != nil || string(raw) != "original" {
		t.Fatalf("expected a.txt preserved after same-name rename, got %q err=%v", string(raw), err)
	}
}

func TestSSHMoveAndCopyViaPythonAndFallback(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "SSH Node",
		Enabled: true,
		Host:    "127.0.0.1",
		WorkDir: "/data/work",
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := nodes.NewRegistry(store, nil)
	svc := NewService(nil, nil, reg, store)
	execMock := &mockRemoteExec{}
	svc.exec = execMock
	sshKey := nodes.FormatSSHNodeKey(node.ID)
	ctx := context.Background()

	// 1. MovePaths & CopyPaths use python3 - and parse __JASNA_FOP__
	execMock.handler = func(_, command, _ string) (string, string, error) {
		if command != "python3 -" {
			t.Fatalf("expected python3 -, got %q", command)
		}
		return `__JASNA_FOP__{"ok":true,"paths":["/data/work/a_copy.txt"]}`, "", nil
	}
	outPaths, err := svc.CopyPaths(ctx, sshKey, []string{"/data/work/a.txt"}, "/data/work", true)
	if err != nil || len(outPaths) != 1 || outPaths[0] != "/data/work/a_copy.txt" {
		t.Fatalf("SSH CopyPaths via python3 failed: paths=%v err=%v", outPaths, err)
	}
	outPaths, err = svc.MovePaths(ctx, sshKey, []string{"/data/work/a.txt"}, "/data/dest", "", false)
	if err != nil || len(outPaths) != 1 {
		t.Fatalf("SSH MovePaths via python3 failed: paths=%v err=%v", outPaths, err)
	}
	if len(execMock.calls) != 2 {
		t.Fatalf("expected 2 python3 calls, got %d", len(execMock.calls))
	}

	// 2. Python structured error propagates directly without running shell fallback
	execMock.calls = nil
	execMock.handler = func(_, _, _ string) (string, string, error) {
		return `__JASNA_FOP__{"ok":false,"error":"目标目录已存在同名项"}`, "", nil
	}
	if _, err := svc.CopyPaths(ctx, sshKey, []string{"/data/work/a.txt"}, "/data/other", false); err == nil || !strings.Contains(err.Error(), "目标目录已存在同名项") {
		t.Fatalf("expected structured python error, got %v", err)
	}
	if len(execMock.calls) != 1 {
		t.Fatalf("expected no fallback call on structured error, got %d calls", len(execMock.calls))
	}

	// 3. When python3 is unavailable and fallback shell fails with empty stderr, error string is never empty
	execMock.calls = nil
	execMock.handler = func(_, command, _ string) (string, string, error) {
		if command == "python3 -" {
			return "", "python3: command not found", errors.New("exit 127")
		}
		return "", "", errors.New("ssh transport lost")
	}
	err = svc.MakeDir(ctx, sshKey, "/data/work/newdir")
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("expected non-empty MakeDir error, got %v", err)
	}
	_, err = svc.MovePaths(ctx, sshKey, []string{"/data/work/a.txt"}, "/data/dest", "", false)
	if err == nil || strings.TrimSpace(err.Error()) == "" {
		t.Fatalf("expected non-empty MovePaths fallback error, got %v", err)
	}
}
