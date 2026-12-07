package server

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

func TestSelectIdleColabSessionsForAutoRelease(t *testing.T) {
	now := time.Now()
	lowIdle := now.Add(-3*time.Hour - 15*time.Minute) // Pro 4h -> 0.75h remaining
	plentyIdle := now.Add(-2 * time.Hour)             // Pro 4h -> 2.0h remaining
	g4LowIdle := now.Add(-23*time.Hour - 20*time.Minute)

	sessions := []colab.SessionInfo{
		{
			Key:                     "acc_a::l4-low",
			Name:                    "l4-low",
			Provider:                "colab",
			AccountID:               "acc_a",
			Status:                  "IDLE",
			Accelerator:             "L4",
			CreatedAt:               &lowIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_a::l4-ok",
			Name:                    "l4-ok",
			Provider:                "colab",
			AccountID:               "acc_a",
			Status:                  "IDLE",
			Accelerator:             "L4",
			CreatedAt:               &plentyIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_a::l4-busy",
			Name:                    "l4-busy",
			Provider:                "colab",
			AccountID:               "acc_a",
			Status:                  "BUSY",
			Accelerator:             "L4",
			CreatedAt:               &lowIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_a::g4-kernel-busy",
			Name:                    "g4-kernel-busy",
			Provider:                "colab",
			AccountID:               "acc_a",
			Status:                  "IDLE",
			ColabKernelStatus:       colab.ColabKernelStatusBusy,
			Accelerator:             "G4",
			CreatedAt:               &g4LowIdle,
			MaxRuntimeHours:         24,
			AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		},
		{
			Key:       "ssh::server1",
			Name:      "server1",
			Provider:  "ssh",
			Status:    "ONLINE",
			CreatedAt: &lowIdle,
		},
		{
			Key:       "orphan:acc_a:ep",
			Name:      "orphan",
			Provider:  "colab",
			IsOrphan:  true,
			Status:    "IDLE",
			CreatedAt: &lowIdle,
		},
	}

	disabledCfg := config.DefaultConfig()
	disabledCfg.ColabAutoReleaseIdleEnabled = false
	disabledCfg.ColabAutoReleaseIdleHours = 1.0
	if got := selectIdleColabSessionsForAutoRelease(sessions, disabledCfg, now); len(got) != 0 {
		t.Fatalf("expected no candidates when disabled, got %+v", got)
	}

	enabledCfg := config.DefaultConfig()
	enabledCfg.ColabAutoReleaseIdleEnabled = true
	enabledCfg.ColabAutoReleaseIdleHours = 1.0
	got := selectIdleColabSessionsForAutoRelease(sessions, enabledCfg, now)
	if len(got) != 1 || got[0].TargetKey != "acc_a::l4-low" || got[0].DeviceType != "L4" {
		t.Fatalf("expected only idle low-remaining Colab session acc_a::l4-low (L4), got %+v", got)
	}
}

type autoReleaseStopRecorderRunner struct {
	mu      sync.Mutex
	stopped []string
	doneCh  chan struct{}
}

func (r *autoReleaseStopRecorderRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *autoReleaseStopRecorderRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *autoReleaseStopRecorderRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) >= 3 && args[0] == "stop" && args[1] == "-s" {
		r.mu.Lock()
		r.stopped = append(r.stopped, args[2])
		ch := r.doneCh
		r.doneCh = nil
		r.mu.Unlock()
		if ch != nil {
			close(ch)
		}
		return colab.RunResult{Stdout: "stopped"}, nil
	}
	return colab.RunResult{Stdout: "ok"}, nil
}
func (r *autoReleaseStopRecorderRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestMaybeAutoReleaseIdleColabSessionsStopsEligibleIdleDevice(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		ColabBin:          "nonexistent-colab-binary-for-test",
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *config.AppConfig) {
		c.ColabAutoReleaseIdleEnabled = true
		c.ColabAutoReleaseIdleHours = 1.0
	}); err != nil {
		t.Fatal(err)
	}

	doneCh := make(chan struct{})
	runner := &autoReleaseStopRecorderRunner{doneCh: doneCh}
	svc := colab.NewService(runner, store)
	defer svc.Shutdown()

	srv := New(Options{
		Store:     store,
		ColabSvc:  svc,
		AuthToken: "secret-123",
	})

	createdLow := time.Now().Add(-3*time.Hour - 30*time.Minute) // Pro 4h -> 0.5h remaining
	srv.maybeAutoReleaseIdleColabSessions([]colab.SessionInfo{
		{
			Key:                     "default::idle-expiring",
			Name:                    "idle-expiring",
			Provider:                "colab",
			AccountID:               config.DefaultSystemAccountID,
			Status:                  "IDLE",
			Accelerator:             "T4",
			CreatedAt:               &createdLow,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
	})

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto-release to stop idle expiring session")
	}

	runner.mu.Lock()
	defer runner.mu.Unlock()
	if len(runner.stopped) != 1 || runner.stopped[0] != "idle-expiring" {
		t.Fatalf("expected colab rm idle-expiring, got %+v", runner.stopped)
	}
}
