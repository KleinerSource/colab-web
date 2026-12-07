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
	g4LowIdle := now.Add(-20*time.Hour - 45*time.Minute) // Pro+ 24h -> 3.25h remaining
	lowIdle := now.Add(-3*time.Hour - 15*time.Minute)   // Pro 4h -> 0.75h remaining
	plentyIdle := now.Add(-2 * time.Hour)               // Pro 4h -> 2.0h remaining
	t4LowIdle := now.Add(-3*time.Hour - 45*time.Minute) // Pro 4h -> 0.25h remaining
	g4KernelBusy := now.Add(-23*time.Hour - 20*time.Minute)

	sessions := []colab.SessionInfo{
		{
			Key:                     "acc_a::g4-low",
			Name:                    "g4-low",
			Provider:                "colab",
			AccountID:               "acc_a",
			Status:                  "IDLE",
			Accelerator:             "G4",
			CreatedAt:               &g4LowIdle,
			MaxRuntimeHours:         24,
			AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		},
		{
			Key:                     "acc_a::g4-from-gpu-name",
			Name:                    "g4-from-gpu-name",
			Provider:                "colab",
			AccountID:               "acc_a",
			Status:                  "IDLE",
			Hardware:                "GPU",
			CreatedAt:               &g4LowIdle,
			MaxRuntimeHours:         24,
			AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		},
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
			Key:                     "acc_a::t4-low-no-threshold",
			Name:                    "t4-low-no-threshold",
			Provider:                "colab",
			AccountID:               "acc_a",
			Status:                  "IDLE",
			Accelerator:             "T4",
			CreatedAt:               &t4LowIdle,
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
			CreatedAt:               &g4KernelBusy,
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

	gpuNamesByKey := map[string][]string{
		"acc_a::g4-from-gpu-name": {"NVIDIA RTX PRO 6000 Blackwell Server Edition"},
	}

	disabledCfg := config.DefaultConfig()
	disabledCfg.ColabDispatchMinRemainingHours = map[string]float64{"G4": 4.0, "L4": 1.0}
	if got := selectIdleColabSessionsForAutoRelease(sessions, disabledCfg, now, gpuNamesByKey); len(got) != 0 {
		t.Fatalf("expected no candidates when no device auto-release is enabled, got %+v", got)
	}

	// G4 and T4 enabled, L4 off; T4 has no dispatch threshold so T4 must be skipped.
	cfgG4Only := config.DefaultConfig()
	cfgG4Only.ColabDispatchMinRemainingHours = map[string]float64{"G4": 4.0, "L4": 1.0}
	cfgG4Only.ColabAutoReleaseIdleDevices = map[string]bool{"G4": true, "T4": true}
	gotG4 := selectIdleColabSessionsForAutoRelease(sessions, cfgG4Only, now, gpuNamesByKey)
	if len(gotG4) != 2 ||
		gotG4[0].TargetKey != "acc_a::g4-low" || gotG4[0].DeviceType != "G4" || gotG4[0].ThresholdHours != 4.0 ||
		gotG4[1].TargetKey != "acc_a::g4-from-gpu-name" || gotG4[1].DeviceType != "G4" || gotG4[1].ThresholdHours != 4.0 {
		t.Fatalf("expected only idle G4 sessions with threshold 4.0, got %+v", gotG4)
	}

	// Now enable L4 too.
	cfgG4AndL4 := config.DefaultConfig()
	cfgG4AndL4.ColabDispatchMinRemainingHours = map[string]float64{"G4": 4.0, "L4": 1.0}
	cfgG4AndL4.ColabAutoReleaseIdleDevices = map[string]bool{"G4": true, "L4": true, "T4": true}
	gotBoth := selectIdleColabSessionsForAutoRelease(sessions, cfgG4AndL4, now, gpuNamesByKey)
	if len(gotBoth) != 3 ||
		gotBoth[2].TargetKey != "acc_a::l4-low" || gotBoth[2].DeviceType != "L4" || gotBoth[2].ThresholdHours != 1.0 {
		t.Fatalf("expected G4 + L4 low-remaining idle sessions, got %+v", gotBoth)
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
		c.ColabDispatchMinRemainingHours = map[string]float64{"T4": 1.0}
		c.ColabAutoReleaseIdleDevices = map[string]bool{"T4": true}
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
