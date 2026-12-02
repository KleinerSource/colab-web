package transport

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
)

func TestExecutorLocalGuardAndStatus(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	pool := sshpool.NewPool(nil, store)
	defer pool.Shutdown()

	exec := NewExecutor(pool, store)
	st := exec.Status(config.LocalNodeKey)
	if st.Session != config.LocalNodeKey {
		t.Fatalf("unexpected local status session: %+v", st)
	}

	if runtime.GOOS != "linux" {
		if exec.IsReady(config.LocalNodeKey) {
			t.Fatal("expected local node not ready on non-linux")
		}
		_, _, err := exec.Exec(context.Background(), config.LocalNodeKey, "echo hi", nil)
		if err == nil {
			t.Fatal("expected error executing local node on non-linux")
		}
	} else {
		_, _ = store.UpdateLocalNode(func(l *config.LocalNodeConfig) {
			l.Enabled = true
		})
		if !exec.IsReady(config.LocalNodeKey) {
			t.Fatal("expected local node ready on linux when enabled")
		}
		out, _, err := exec.Exec(context.Background(), config.LocalNodeKey, "echo ok", nil)
		if err != nil || out == "" {
			t.Fatalf("local exec failed: out=%q err=%v", out, err)
		}
	}
	_ = nodes.ProviderLocal
}
