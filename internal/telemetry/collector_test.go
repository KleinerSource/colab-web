package telemetry

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

type spyRunner struct {
	mu    sync.Mutex
	calls [][]string
}

func (s *spyRunner) BuildCommandArgs(args ...string) []string { return args }
func (s *spyRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}

func (s *spyRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, append([]string(nil), args...))
	s.mu.Unlock()
	return colab.RunResult{
		Stdout: sentinel + `{"hostname":"colab-vm","os_info":"Linux 6.1","python_version":"3.11.0","cpu_cores":8,"load_1m":0.5,"cpu_usage_percent":6.2,"ram_used_mb":1024,"ram_total_mb":12288,"disk_used_gb":20,"disk_total_gb":100,"uptime_sec":300,"drive_mounted":false,"gpus":[]}` + "\n",
	}, nil
}

func (s *spyRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return s.Run(ctx, opts, args...)
}

func TestCollectorNeverAutoCreatesOrCallsSSH(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"active1":{"name":"active1","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{}
	collector := NewCollector(runner, store)

	// 1. Missing session must be rejected without touching the runner
	if _, err := collector.Collect(context.Background(), "missing-g4", true); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("expected missing session to be rejected, got err=%v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("expected 0 CLI calls for missing session, got %v", runner.calls)
	}

	// 2. Existing session must probe ONLY via `colab exec` and never invoke `colab ssh`
	tel, err := collector.Collect(context.Background(), "active1", true)
	if err != nil {
		t.Fatalf("unexpected Collect error: %v", err)
	}
	if tel.ProbeMethod != "exec" || len(runner.calls) != 1 || runner.calls[0][0] != "exec" {
		t.Fatalf("expected exclusive `colab exec` telemetry probe, got method=%q calls=%v", tel.ProbeMethod, runner.calls)
	}
}

func TestCollectorStaleWhileRevalidateAndInvalidate(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"active1":{"name":"active1","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &spyRunner{}
	collector := NewCollector(runner, store)
	collector.ttl = 20 * time.Millisecond
	defer collector.Shutdown()

	ctx := context.Background()
	if _, err := collector.Collect(ctx, "active1", false); err != nil {
		t.Fatal(err)
	}

	// Let cache expire so next non-force Collect returns stale snapshot immediately and refreshes asynchronously.
	time.Sleep(35 * time.Millisecond)
	staleTel, err := collector.Collect(ctx, "active1", false)
	if err != nil || staleTel == nil {
		t.Fatalf("expected immediate stale telemetry hit, got err=%v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runner.mu.Lock()
		n := len(runner.calls)
		runner.mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	runner.mu.Lock()
	totalCalls := len(runner.calls)
	runner.mu.Unlock()
	if totalCalls < 2 {
		t.Fatalf("expected background refresh after stale hit, got calls=%d", totalCalls)
	}

	collector.Invalidate("active1")
	if _, err := collector.Collect(ctx, "active1", false); err != nil {
		t.Fatal(err)
	}
	runner.mu.Lock()
	afterInvalidate := len(runner.calls)
	runner.mu.Unlock()
	if afterInvalidate <= totalCalls {
		t.Fatalf("expected Collect after Invalidate to trigger fresh probe (prev=%d, after=%d)", totalCalls, afterInvalidate)
	}
}

type spySSHExecutor struct {
	mu      sync.Mutex
	scripts []string
}

func (s *spySSHExecutor) Exec(ctx context.Context, session, command string, stdin io.Reader) (string, string, error) {
	var body string
	if stdin != nil {
		b, _ := io.ReadAll(stdin)
		body = string(b)
	}
	s.mu.Lock()
	s.scripts = append(s.scripts, body)
	s.mu.Unlock()
	return sentinel + `{"hostname":"gpu-node","os_info":"Ubuntu 24.04","python_version":"3.11.9","cuda_version":"12.4","torch_version":"2.5.1","torch_cuda_available":true,"cpu_cores":16,"load_1m":1.2,"cpu_usage_percent":7.5,"ram_used_mb":2048,"ram_total_mb":65536,"disk_used_gb":50,"disk_total_gb":500,"uptime_sec":1200,"drive_mounted":false,"gpus":[{"name":"RTX 4090","util_percent":10,"mem_used_mb":512,"mem_total_mb":24576,"temp_c":38,"power_w":45}]}` + "\n", "", nil
}

func (s *spySSHExecutor) OpenReadStream(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
	return 0, nil, nil, nil
}

func (s *spySSHExecutor) OpenWriteStream(ctx context.Context, session, remotePath string, r io.Reader) error {
	return nil
}

func TestCollectorSynthesizesFromLiveSnapshotAndSplitsTorchProbe(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"active1":{"name":"active1","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	sshNode, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "ssh-fast",
		Host:    "10.0.0.9",
		User:    "ubuntu",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sshKey := nodes.FormatSSHNodeKey(sshNode.ID)

	sshExec := &spySSHExecutor{}
	runner := &spyRunner{}
	collector := NewCollector(runner, store)
	collector.SetSSHExecutor(sshExec)
	collector.ttl = 20 * time.Millisecond
	defer collector.Shutdown()

	collector.SetLiveSnapshotProvider(func(session string, maxAge time.Duration) (*LiveNodeSnapshot, bool) {
		if session != sshKey {
			return nil, false
		}
		return &LiveNodeSnapshot{
			Session:         sshKey,
			Streaming:       true,
			CollectedAt:     time.Now(),
			OSInfo:          "Ubuntu 24.04",
			CPUCores:        16,
			CPUUsagePercent: 18.5,
			RAMUsedGB:       8.0,
			RAMTotalGB:      64.0,
			DiskUsedGB:      100.0,
			DiskTotalGB:     500.0,
			Disks: []DiskMountInfo{
				{MountPoint: "/mnt/nvme2", Device: "/dev/nvme2n1", FSType: "xfs", UsedGB: 100.0, TotalGB: 500.0, FreeGB: 400.0, IsPrimary: true},
				{MountPoint: "/", Device: "/dev/nvme0n1p2", FSType: "ext4", UsedGB: 40.0, TotalGB: 200.0, FreeGB: 160.0},
			},
			LibCUDAOK:       true,
			GPUs:            []GPUInfo{{Name: "RTX 4090", UtilPercent: 42.0, MemUsedMB: 6000, MemTotalMB: 24576}},
		}, true
	})

	// 1. CachedBusyGPU reads directly from LiveSnapshotProvider even before any Collect calls.
	if util, busy := collector.CachedBusyGPU(sshKey, 5*time.Second); !busy || util != 42.0 {
		t.Fatalf("expected CachedBusyGPU to synthesize busy=true util=42 from live snapshot, got busy=%v util=%.1f", busy, util)
	}

	// 2. Force probe once warms staticEnvCache via fullProbeScript (contains import torch).
	ctx := context.Background()
	if _, err := collector.Collect(ctx, sshKey, true); err != nil {
		t.Fatalf("Collect(force=true) failed: %v", err)
	}
	sshExec.mu.Lock()
	if len(sshExec.scripts) != 1 || !strings.Contains(sshExec.scripts[0], `import torch`) {
		sshExec.mu.Unlock()
		t.Fatalf("expected force probe to execute fullProbeScript with torch")
	}
	sshExec.mu.Unlock()

	// 3. Subsequent non-force Collect and pollOnlineSessions synthesize from live snapshot with 0 additional probes.
	tel, err := collector.Collect(ctx, sshKey, false)
	if err != nil {
		t.Fatalf("Collect(force=false) failed: %v", err)
	}
	if tel.ProbeMethod != "watch" || tel.TorchVersion != "2.5.1" || len(tel.GPUs) != 1 || tel.GPUs[0].UtilPercent != 42.0 {
		t.Fatalf("unexpected synthesized telemetry: %+v", tel)
	}
	if len(tel.Disks) != 2 || tel.Disks[0].MountPoint != "/mnt/nvme2" || !tel.Disks[0].IsPrimary || tel.Disks[1].MountPoint != "/" {
		t.Fatalf("expected multi-disk telemetry synthesized from live snapshot, got %+v", tel.Disks)
	}
	if !tel.CUDAAvailable {
		t.Fatalf("expected CUDAAvailable=true synthesized from live snapshot LibCUDAOK=true")
	}
	collector.pollOnlineSessions()
	sshExec.mu.Lock()
	afterPollCount := len(sshExec.scripts)
	sshExec.mu.Unlock()
	if afterPollCount != 1 {
		t.Fatalf("expected 0 extra SSH probes on streaming node during Collect/pollOnlineSessions, got %d", afterPollCount)
	}

	// 4. For non-streaming Colab session, stale background refresh uses fastProbeScript (omits import torch) while staticEnvCache is warm.
	var colabScripts []string
	var colabMu sync.Mutex
	collector.runner = &scriptCaptureRunner{
		inner: runner,
		onRun: func(stdin string) {
			colabMu.Lock()
			colabScripts = append(colabScripts, stdin)
			colabMu.Unlock()
		},
	}
	if _, err := collector.Collect(ctx, "active1", true); err != nil {
		t.Fatalf("colab Collect(force=true) failed: %v", err)
	}
	time.Sleep(35 * time.Millisecond)
	collector.pollOnlineSessions()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		colabMu.Lock()
		n := len(colabScripts)
		colabMu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	colabMu.Lock()
	defer colabMu.Unlock()
	if len(colabScripts) < 2 {
		t.Fatalf("expected 2 colab probes (initial force + stale background refresh), got %d", len(colabScripts))
	}
	if !strings.Contains(colabScripts[0], "import torch") {
		t.Fatalf("expected initial forced probe to include torch")
	}
	if strings.Contains(colabScripts[1], "import torch") {
		t.Fatalf("expected stale background refresh to use fastProbeScript without import torch")
	}
}

type scriptCaptureRunner struct {
	inner colab.Runner
	onRun func(stdin string)
}

func (r *scriptCaptureRunner) BuildCommandArgs(args ...string) []string {
	return r.inner.BuildCommandArgs(args...)
}
func (r *scriptCaptureRunner) BuildCommandArgsForAccount(a string, args ...string) []string {
	return r.inner.BuildCommandArgsForAccount(a, args...)
}
func (r *scriptCaptureRunner) Run(ctx context.Context, opts colab.RunOptions, args ...string) (colab.RunResult, error) {
	if r.onRun != nil {
		var s string
		if opts.Stdin != nil {
			b, _ := io.ReadAll(opts.Stdin)
			s = string(b)
		}
		r.onRun(s)
	}
	return r.inner.Run(ctx, opts, args...)
}
func (r *scriptCaptureRunner) RunStream(ctx context.Context, opts colab.RunOptions, onLine colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.inner.RunStream(ctx, opts, onLine, args...)
}

func TestProbeTelemetryDriverCUDAWithoutSystemTorch(t *testing.T) {
	tmp := t.TempDir()
	sessionsPath := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessionsPath, []byte(`{"active1":{"name":"active1","endpoint":"m-s-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{
		SessionConfigPath: sessionsPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sshNode, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:    "Pro6000",
		Host:    "10.0.0.10",
		User:    "root",
		Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	sshKey := nodes.FormatSSHNodeKey(sshNode.ID)

	sshExec := &driverCUDAOnlySSH{
		stdout: sentinel + `{"hostname":"pro6000","os_info":"Linux 6.8","python_version":"3.12.3","cuda_version":"12.8","cuda_available":true,"torch_version":"","torch_cuda_available":false,"cpu_cores":48,"load_1m":0.0,"cpu_usage_percent":6.2,"ram_used_mb":78643,"ram_total_mb":128307,"disk_used_gb":777.8,"disk_total_gb":1843.2,"uptime_sec":900,"drive_mounted":false,"gpus":[{"name":"NVIDIA RTX PRO 6000","util_percent":17,"mem_used_mb":70684,"mem_total_mb":97887,"temp_c":47,"power_w":47.5}]}` + "\n",
	}

	collector := NewCollector(&spyRunner{}, store)
	collector.SetSSHExecutor(sshExec)
	defer collector.Shutdown()

	tel, err := collector.Collect(context.Background(), sshKey, true)
	if err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if !tel.CUDAAvailable || tel.CUDAVersion != "12.8" || tel.TorchCUDAAvailable {
		t.Fatalf("expected driver-level cuda_available=true cuda_version=12.8 torch_cuda_available=false, got %+v", tel)
	}

	// Subsequent watch synthesis without LibCUDAOK still preserves static cudaAvailable/cudaVersion.
	collector.SetLiveSnapshotProvider(func(session string, maxAge time.Duration) (*LiveNodeSnapshot, bool) {
		return &LiveNodeSnapshot{
			Session:     sshKey,
			Streaming:   true,
			CollectedAt: time.Now(),
			GPUs:        []GPUInfo{{Name: "NVIDIA RTX PRO 6000", UtilPercent: 17}},
		}, true
	})
	tel2, err := collector.Collect(context.Background(), sshKey, false)
	if err != nil {
		t.Fatalf("Collect from watch failed: %v", err)
	}
	if !tel2.CUDAAvailable || tel2.CUDAVersion != "12.8" {
		t.Fatalf("expected staticEnvCache to preserve cuda_available=true and cuda_version=12.8, got %+v", tel2)
	}
}

type driverCUDAOnlySSH struct {
	stdout string
}

func (s *driverCUDAOnlySSH) Exec(ctx context.Context, session, command string, stdin io.Reader) (string, string, error) {
	return s.stdout, "", nil
}

func (s *driverCUDAOnlySSH) OpenReadStream(ctx context.Context, session, remotePath string) (int64, io.ReadCloser, func(), error) {
	return 0, nil, nil, nil
}

func (s *driverCUDAOnlySSH) OpenWriteStream(ctx context.Context, session, remotePath string, r io.Reader) error {
	return nil
}

func TestCollectorSetUptimeHook(t *testing.T) {
	tmp := t.TempDir()
	sessFile := filepath.Join(tmp, "sessions.json")
	if err := os.WriteFile(sessFile, []byte(`{"active1":{"name":"active1","endpoint":"m-s-1"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := config.NewStore(filepath.Join(tmp, "webcfg.json"), config.AppOverrides{
		SessionConfigPath: sessFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	collector := NewCollector(&spyRunner{}, store)
	defer collector.Shutdown()

	var (
		mu          sync.Mutex
		gotSession  string
		gotUptime   float64
		gotObserved time.Time
		calls       int
	)
	collector.SetUptimeHook(func(session string, uptimeSec float64, collectedAt time.Time) {
		mu.Lock()
		gotSession = session
		gotUptime = uptimeSec
		gotObserved = collectedAt
		calls++
		mu.Unlock()
	})

	if _, err := collector.Collect(context.Background(), "active1", true); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 || gotSession != "active1" || gotUptime != 300 || gotObserved.IsZero() {
		t.Fatalf("unexpected uptime hook invocation: calls=%d session=%q uptime=%v observed=%v", calls, gotSession, gotUptime, gotObserved)
	}
}
