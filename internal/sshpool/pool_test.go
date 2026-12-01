package sshpool

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"colab-web/internal/colab"
	"colab-web/internal/config"
	"golang.org/x/crypto/ssh"
)

type noopRunner struct{}

func (n *noopRunner) BuildCommandArgs(args ...string) []string { return args }
func (n *noopRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	return colab.RunResult{}, nil
}
func (n *noopRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return colab.RunResult{}, nil
}

func TestPoolRejectsMissingSessionAndCoalescesDials(t *testing.T) {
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

	pool := NewPool(&noopRunner{}, store)
	pool.idleGrace = 100 * time.Millisecond
	defer pool.Shutdown()

	var dialCount atomic.Int32
	var cleaned atomic.Int32
	pool.dialFn = func(ctx context.Context, session string, autoKey bool) (*ssh.Client, func(), error) {
		dialCount.Add(1)
		time.Sleep(40 * time.Millisecond)
		return nil, func() { cleaned.Add(1) }, nil
	}

	// 1. Missing session must fail fast with 0 dials
	if _, err := pool.Acquire(context.Background(), "missing", false); err == nil || !strings.Contains(err.Error(), "已不存在") {
		t.Fatalf("expected missing session rejection, got %v", err)
	}
	if dialCount.Load() != 0 {
		t.Fatalf("expected 0 dials for missing session, got %d", dialCount.Load())
	}

	// 2. 5 concurrent Acquire calls for "g4" must coalesce into exactly 1 dial
	const n = 5
	leases := make([]*Lease, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(idx int) {
			defer wg.Done()
			l, acqErr := pool.Acquire(context.Background(), "g4", false)
			if acqErr != nil {
				t.Errorf("acquire %d failed: %v", idx, acqErr)
				return
			}
			leases[idx] = l
		}(i)
	}
	wg.Wait()

	if dialCount.Load() != 1 {
		t.Fatalf("expected 5 concurrent Acquire calls to share 1 dial, got %d", dialCount.Load())
	}
	st := pool.Status("g4")
	if !st.Active || st.ActiveChannels != n {
		t.Fatalf("expected Active=true ActiveChannels=%d, got %+v", n, st)
	}

	// 3. Releasing all leases triggers idle cleanup after grace period
	for _, l := range leases {
		l.Release()
	}
	if st2 := pool.Status("g4"); !st2.Active || st2.ActiveChannels != 0 {
		t.Fatalf("expected Active=true ActiveChannels=0 during idle grace, got %+v", st2)
	}

	// Explicit Disconnect tears down immediately
	if !pool.Disconnect("g4") {
		t.Fatalf("expected Disconnect to return true")
	}
	if st3 := pool.Status("g4"); st3.Active {
		t.Fatalf("expected Active=false after Disconnect, got %+v", st3)
	}
	if cleaned.Load() != 1 {
		t.Fatalf("expected cleanup called once, got %d", cleaned.Load())
	}
}
