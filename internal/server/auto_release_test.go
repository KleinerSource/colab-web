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
	g4UltraLowIdle := now.Add(-20*time.Hour - 45*time.Minute) // Pro+ 24h -> 3.25h (195m) remaining
	g4ProFreshIdle := now.Add(-5 * time.Minute)               // Pro 4h -> 3h55m (235m) remaining
	l4ProLowIdle := now.Add(-3*time.Hour - 30*time.Minute)    // Pro 4h -> 30m remaining
	l4ProOKIdle := now.Add(-3*time.Hour - 10*time.Minute)     // Pro 4h -> 50m remaining
	t4LowIdle := now.Add(-3*time.Hour - 45*time.Minute)       // Pro 4h -> 15m remaining
	g4KernelBusy := now.Add(-23*time.Hour - 20*time.Minute)

	sessions := []colab.SessionInfo{
		{
			Key:                     "acc_ultra::g4-low",
			Name:                    "g4-low",
			Provider:                "colab",
			AccountID:               "acc_ultra",
			Status:                  "IDLE",
			Accelerator:             "G4",
			CreatedAt:               &g4UltraLowIdle,
			MaxRuntimeHours:         24,
			AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		},
		{
			Key:                     "acc_ultra::g4-from-gpu-name",
			Name:                    "g4-from-gpu-name",
			Provider:                "colab",
			AccountID:               "acc_ultra",
			Status:                  "IDLE",
			Hardware:                "GPU",
			CreatedAt:               &g4UltraLowIdle,
			MaxRuntimeHours:         24,
			AccountSubscriptionTier: colab.SubscriptionTierProPlus,
		},
		{
			Key:                     "acc_pro::g4-fresh",
			Name:                    "g4-fresh",
			Provider:                "colab",
			AccountID:               "acc_pro",
			Status:                  "IDLE",
			Accelerator:             "G4",
			CreatedAt:               &g4ProFreshIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_pro::l4-low",
			Name:                    "l4-low",
			Provider:                "colab",
			AccountID:               "acc_pro",
			Status:                  "IDLE",
			Accelerator:             "L4",
			CreatedAt:               &l4ProLowIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_pro::l4-ok",
			Name:                    "l4-ok",
			Provider:                "colab",
			AccountID:               "acc_pro",
			Status:                  "IDLE",
			Accelerator:             "L4",
			CreatedAt:               &l4ProOKIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_pro::t4-low-no-threshold",
			Name:                    "t4-low-no-threshold",
			Provider:                "colab",
			AccountID:               "acc_pro",
			Status:                  "IDLE",
			Accelerator:             "T4",
			CreatedAt:               &t4LowIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_pro::l4-busy",
			Name:                    "l4-busy",
			Provider:                "colab",
			AccountID:               "acc_pro",
			Status:                  "BUSY",
			Accelerator:             "L4",
			CreatedAt:               &l4ProLowIdle,
			MaxRuntimeHours:         4,
			AccountSubscriptionTier: colab.SubscriptionTierPro,
		},
		{
			Key:                     "acc_ultra::g4-kernel-busy",
			Name:                    "g4-kernel-busy",
			Provider:                "colab",
			AccountID:               "acc_ultra",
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
			CreatedAt: &l4ProLowIdle,
		},
		{
			Key:       "orphan:acc_ultra:ep",
			Name:      "orphan",
			Provider:  "colab",
			IsOrphan:  true,
			Status:    "IDLE",
			CreatedAt: &l4ProLowIdle,
		},
	}

	gpuNamesByKey := map[string][]string{
		"acc_ultra::g4-from-gpu-name": {"NVIDIA RTX PRO 6000 Blackwell Server Edition"},
	}

	disabledCfg := config.DefaultConfig()
	disabledCfg.Accounts = []config.AccountProfile{
		{
			ID:                               "acc_ultra",
			Enabled:                          true,
			ColabDispatchMinRemainingMinutes: map[string]int{"G4": 240},
		},
		{
			ID:                               "acc_pro",
			Enabled:                          true,
			ColabDispatchMinRemainingMinutes: map[string]int{"L4": 45},
		},
	}
	if got := selectIdleColabSessionsForAutoRelease(sessions, disabledCfg, now, gpuNamesByKey); len(got) != 0 {
		t.Fatalf("expected no candidates when no account device auto-release is enabled, got %+v", got)
	}

	// Ultra has G4=240m auto-release ON; Pro has L4=45m auto-release OFF and G4 unset.
	cfgUltraOnly := config.DefaultConfig()
	cfgUltraOnly.Accounts = []config.AccountProfile{
		{
			ID:                               "acc_ultra",
			Enabled:                          true,
			ColabDispatchMinRemainingMinutes: map[string]int{"G4": 240},
			ColabAutoReleaseIdleDevices:      map[string]bool{"G4": true, "T4": true},
		},
		{
			ID:                               "acc_pro",
			Enabled:                          true,
			ColabDispatchMinRemainingMinutes: map[string]int{"L4": 45},
			ColabAutoReleaseIdleDevices:      map[string]bool{"T4": true},
		},
	}
	gotUltra := selectIdleColabSessionsForAutoRelease(sessions, cfgUltraOnly, now, gpuNamesByKey)
	if len(gotUltra) != 2 ||
		gotUltra[0].TargetKey != "acc_ultra::g4-low" || gotUltra[0].DeviceType != "G4" || gotUltra[0].ThresholdMinutes != 240 ||
		gotUltra[1].TargetKey != "acc_ultra::g4-from-gpu-name" || gotUltra[1].DeviceType != "G4" || gotUltra[1].ThresholdMinutes != 240 {
		t.Fatalf("expected only acc_ultra idle G4 sessions with threshold 240m (and acc_pro fresh G4 untouched), got %+v", gotUltra)
	}

	// Enable Pro L4=45m auto-release too; Pro's freshly created G4 (235m left) must still NOT be selected.
	cfgBoth := config.DefaultConfig()
	cfgBoth.Accounts = []config.AccountProfile{
		{
			ID:                               "acc_ultra",
			Enabled:                          true,
			ColabDispatchMinRemainingMinutes: map[string]int{"G4": 240},
			ColabAutoReleaseIdleDevices:      map[string]bool{"G4": true, "T4": true},
		},
		{
			ID:                               "acc_pro",
			Enabled:                          true,
			ColabDispatchMinRemainingMinutes: map[string]int{"L4": 45},
			ColabAutoReleaseIdleDevices:      map[string]bool{"L4": true, "T4": true},
		},
	}
	gotBoth := selectIdleColabSessionsForAutoRelease(sessions, cfgBoth, now, gpuNamesByKey)
	if len(gotBoth) != 3 ||
		gotBoth[2].TargetKey != "acc_pro::l4-low" || gotBoth[2].DeviceType != "L4" || gotBoth[2].ThresholdMinutes != 45 {
		t.Fatalf("expected acc_ultra G4 + acc_pro L4 (45m) low-remaining idle sessions, got %+v", gotBoth)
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

	if _, err := store.UpdateAccount(config.DefaultSystemAccountID, func(a *config.AccountProfile) {
		a.ColabDispatchMinRemainingMinutes = map[string]int{"T4": 45}
		a.ColabAutoReleaseIdleDevices = map[string]bool{"T4": true}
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
