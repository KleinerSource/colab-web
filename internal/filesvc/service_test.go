package filesvc

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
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
	if !svc.shouldAutoCreateDir(ctx, sshNK, "", "/home/root/jasna-workspace") {
		t.Fatal("expected empty remotePath to allow auto-creating default workspace dir")
	}
	if !svc.shouldAutoCreateDir(ctx, sshNK, "/opt/jasna-pipeline", "/opt/jasna-pipeline") {
		t.Fatal("expected configured SSH jasna_root to trigger auto-create")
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
