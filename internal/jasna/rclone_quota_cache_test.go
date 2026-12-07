package jasna

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/workerbin"
)

func newRcloneTestEnv(t *testing.T) (*config.Store, *spyRunner, *Manager) {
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
	t.Cleanup(func() { _ = store.Close() })

	runner := &spyRunner{}
	mgr := NewManager(runner, store, nil, nil)
	t.Cleanup(mgr.Shutdown)
	mgr.mu.Lock()
	mgr.workerReady["g4"] = workerbin.SHA256()
	mgr.mu.Unlock()
	return store, runner, mgr
}

func TestIsRcloneConfiguredForSession(t *testing.T) {
	store, _, mgr := newRcloneTestEnv(t)

	// Unconfigured store and no overview cache -> false.
	if mgr.IsRcloneConfiguredForSession("g4") {
		t.Fatal("expected unconfigured node to return false")
	}

	// Overview says rclone installed & configured -> true.
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env: EnvStatus{
				RcloneInstalled:  true,
				RcloneConfigured: true,
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()
	if !mgr.IsRcloneConfiguredForSession("g4") {
		t.Fatal("expected overview rclone_configured=true to return true")
	}

	// If rclone binary itself is missing on remote host -> false even if config exists.
	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n"
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env: EnvStatus{
				RcloneInstalled:  false,
				RcloneConfigured: false,
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()
	if mgr.IsRcloneConfiguredForSession("g4") {
		t.Fatal("expected missing rclone binary to return false")
	}

	// With no overview cache yet, even if a caller passes global RcloneConfig, return false (strictly per-node, never inherited).
	mgr.mu.Lock()
	delete(mgr.overviewCache, "g4")
	mgr.mu.Unlock()
	if mgr.IsRcloneConfiguredForSession("g4") {
		t.Fatal("expected unknown overview to return false instead of inheriting global config")
	}
}

func TestCachedRcloneQuotaCanonicalAndStaleness(t *testing.T) {
	store, _, mgr := newRcloneTestEnv(t)
	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.DriveDest = "gdrive:Jasna/output"
	})
	if err != nil {
		t.Fatal(err)
	}

	canonG4 := rcloneQuotaCacheSessionKey("g4")
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env: EnvStatus{
				RcloneInstalled:  true,
				RcloneConfigured: true,
				RcloneRemotes:    []string{"gdrive"},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.overviewCache["default::g4"] = mgr.overviewCache["g4"]
	mgr.rcloneQuotaCache[canonG4+"|gdrive:"] = rcloneQuotaCacheEntry{
		data: &RcloneQuota{
			Remote:     "gdrive:",
			TotalBytes: 2000,
			UsedBytes:  500,
			FreeBytes:  1500,
			HasQuota:   true,
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	q := mgr.CachedRcloneQuota("default::g4")
	if q == nil || !q.HasQuota || q.TotalBytes != 2000 || q.Remote != "gdrive:" {
		t.Fatalf("expected canonical cache hit for default::g4 -> %s, got %+v", canonG4, q)
	}

	// Clearing live node rclone configuration hides cached quota immediately.
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data:      &DeviceOverview{Session: "g4", Env: EnvStatus{RcloneInstalled: true, RcloneConfigured: false}},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()
	if hidden := mgr.CachedRcloneQuota("g4"); hidden != nil {
		t.Fatalf("expected nil when rclone is no longer configured on node, got %+v", hidden)
	}

	// Re-enable on node and simulate stale (> rcloneQuotaStaleDisplayTTL) entry -> hidden.
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data:      &DeviceOverview{Session: "g4", Env: EnvStatus{RcloneInstalled: true, RcloneConfigured: true, RcloneRemotes: []string{"gdrive"}}},
		fetchedAt: time.Now(),
	}
	mgr.rcloneQuotaCache[canonG4+"|gdrive:"] = rcloneQuotaCacheEntry{
		data: &RcloneQuota{
			Remote:     "gdrive:",
			TotalBytes: 2000,
			UsedBytes:  500,
			FreeBytes:  1500,
			HasQuota:   true,
		},
		fetchedAt: time.Now().Add(-15 * time.Minute),
	}
	mgr.mu.Unlock()
	if stale := mgr.CachedRcloneQuota("g4"); stale != nil {
		t.Fatalf("expected stale cache entry to return nil, got %+v", stale)
	}
}

func TestWarmRcloneQuotaAsyncDeduplicationBackoffAndHook(t *testing.T) {
	store, runner, mgr := newRcloneTestEnv(t)

	// Unconfigured: WarmRcloneQuotaAsync must be a no-op.
	mgr.WarmRcloneQuotaAsync("g4")
	time.Sleep(30 * time.Millisecond)
	if len(runner.snapshotScripts()) != 0 {
		t.Fatalf("expected zero commands when unconfigured, got %d", len(runner.snapshotScripts()))
	}

	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.DriveDest = "gdrive:Jasna/output"
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.overviewCache["g4"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "g4",
			Env: EnvStatus{
				RcloneInstalled:  true,
				RcloneConfigured: true,
				RcloneRemotes:    []string{"gdrive"},
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	var calls atomic.Int32
	var failNext atomic.Bool
	failNext.Store(true)
	gate := make(chan struct{})
	var closeGateOnce sync.Once
	runner.onRun = func(args []string, script string) (colab.RunResult, error) {
		n := calls.Add(1)
		if n == 1 {
			<-gate
		}
		if failNext.Load() {
			return colab.RunResult{}, errors.New("temporary rclone error")
		}
		return colab.RunResult{
			Stdout: `{"remote":"gdrive:","total_bytes":1099511627776,"used_bytes":219902325555,"free_bytes":879609302221,"trashed_bytes":0,"has_quota":true}` + "\n",
		}, nil
	}

	var hookFired atomic.Int32
	hookDone := make(chan struct{}, 1)
	mgr.SetRcloneQuotaHook(func(session string) {
		hookFired.Add(1)
		select {
		case hookDone <- struct{}{}:
		default:
		}
	})

	// Concurrent warms must deduplicate while in-flight.
	mgr.WarmRcloneQuotaAsync("g4")
	mgr.WarmRcloneQuotaAsync("g4")
	time.Sleep(40 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("expected deduplicated single in-flight probe, got %d", calls.Load())
	}
	closeGateOnce.Do(func() { close(gate) })
	time.Sleep(50 * time.Millisecond)

	// After error, non-forced warm obeys backoff and does NOT hammer worker.
	failNext.Store(false)
	mgr.WarmRcloneQuotaAsync("g4")
	time.Sleep(40 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("expected error backoff to skip second warm, got %d calls", calls.Load())
	}

	// Invalidating quota clears backoff and allows warm to succeed and trigger hook.
	mgr.InvalidateRcloneQuota("g4")
	mgr.WarmRcloneQuotaAsync("g4")
	select {
	case <-hookDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for rcloneQuotaHook after warm success")
	}
	if hookFired.Load() < 1 {
		t.Fatalf("expected rcloneQuotaHook to fire, count=%d", hookFired.Load())
	}
	q := mgr.CachedRcloneQuota("g4")
	if q == nil || !q.HasQuota || q.TotalBytes != 1099511627776 {
		t.Fatalf("expected warmed quota in cache, got %+v", q)
	}
}

func TestEvaluateNodesIncludesRcloneQuota(t *testing.T) {
	store, _, mgr := newRcloneTestEnv(t)
	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n"
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:      "gpu1",
		Name:    "GPU-1",
		Host:    "10.0.0.1",
		User:    "root",
		Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	reg := nodes.NewRegistry(store, nil)
	t.Cleanup(reg.Shutdown)
	mgr.SetRegistry(reg)

	mgr.mu.Lock()
	mgr.overviewCache["ssh::gpu1"] = overviewCacheEntry{
		data: &DeviceOverview{
			Session: "ssh::gpu1",
			Env: EnvStatus{
				JasnaInstalled:   true,
				Activated:        true,
				RcloneInstalled:  true,
				RcloneConfigured: true,
				DiskFreeGB:       50,
			},
		},
		fetchedAt: time.Now(),
	}
	mgr.rcloneQuotaCache["ssh::gpu1|gdrive:"] = rcloneQuotaCacheEntry{
		data: &RcloneQuota{
			Remote:     "gdrive:",
			TotalBytes: 2048,
			UsedBytes:  512,
			FreeBytes:  1536,
			HasQuota:   true,
		},
		fetchedAt: time.Now(),
	}
	mgr.mu.Unlock()

	cands := mgr.scheduler.EvaluateNodes(context.Background())
	if len(cands) != 1 {
		t.Fatalf("expected 1 candidate, got %d", len(cands))
	}
	raw, err := json.Marshal(cands[0])
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["rclone_quota"]; !ok {
		t.Fatalf("expected NodeScheduleCandidate JSON to include rclone_quota, got %s", string(raw))
	}

	// Verify omitempty when absent.
	cands[0].RcloneQuota = nil
	rawEmpty, _ := json.Marshal(cands[0])
	var decodedEmpty map[string]any
	_ = json.Unmarshal(rawEmpty, &decodedEmpty)
	if _, ok := decodedEmpty["rclone_quota"]; ok {
		t.Fatalf("expected rclone_quota to be omitted when nil, got %s", string(rawEmpty))
	}
}

func TestEvaluateNodesPropagatesUploadConfig(t *testing.T) {
	store, _, mgr := newRcloneTestEnv(t)
	_, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.AutoUpload = true
		c.Jasna.UploadMode = "rclone"
		c.Jasna.RcloneConfig = "[gdrive]\ntype = drive\n"
		c.SSHNodes = []config.SSHNodeConfig{
			{
				ID:      "ssh-upload",
				Name:    "SSH-Upload",
				Host:    "10.0.0.1",
				User:    "root",
				Enabled: true,
				JasnaOverride: &config.AccountJasnaOverride{
					UploadMode:   "rclone",
					RcloneConfig: "[gdrive]\ntype = drive\n",
				},
			},
			{
				ID:      "ssh-no-upload",
				Name:    "SSH-NoUpload",
				Host:    "10.0.0.2",
				User:    "root",
				Enabled: true,
				JasnaOverride: &config.AccountJasnaOverride{
					UploadMode: "none",
				},
			},
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := nodes.NewRegistry(store, nil)
	t.Cleanup(reg.Shutdown)
	mgr.SetRegistry(reg)

	cands := mgr.scheduler.EvaluateNodes(context.Background())
	if len(cands) != 2 {
		t.Fatalf("expected 2 candidates, got %d", len(cands))
	}
	byID := map[string]NodeScheduleCandidate{}
	for _, c := range cands {
		byID[c.NodeKey] = c
	}

	up, ok := byID["ssh::ssh-upload"]
	if !ok {
		t.Fatalf("missing ssh::ssh-upload in %+v", cands)
	}
	if !up.AutoUpload || up.UploadMode != "rclone" {
		t.Fatalf("expected ssh::ssh-upload AutoUpload=true UploadMode=rclone, got AutoUpload=%v UploadMode=%q", up.AutoUpload, up.UploadMode)
	}

	noUp, ok := byID["ssh::ssh-no-upload"]
	if !ok {
		t.Fatalf("missing ssh::ssh-no-upload in %+v", cands)
	}
	if noUp.AutoUpload || noUp.UploadMode != "none" {
		t.Fatalf("expected ssh::ssh-no-upload AutoUpload=false UploadMode=none, got AutoUpload=%v UploadMode=%q", noUp.AutoUpload, noUp.UploadMode)
	}

	raw, err := json.Marshal(noUp)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	val, exists := decoded["auto_upload"]
	if !exists || val != false {
		t.Fatalf("expected explicit auto_upload=false in JSON, got %s", string(raw))
	}
}
