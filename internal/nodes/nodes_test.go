package nodes

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
)

func TestParseNodeKey(t *testing.T) {
	cases := []struct {
		in       string
		provider ProviderKind
		id       string
		acc      string
		raw      string
	}{
		{"local::host", ProviderLocal, "host", "", "local::host"},
		{"LOCAL", ProviderLocal, "host", "", "local::host"},
		{"ssh::srv_12ab34cd", ProviderSSH, "srv_12ab34cd", "", "ssh::srv_12ab34cd"},
		{"default", ProviderColab, "default", "default", "default"},
		{"acc_1234::gpu-t4", ProviderColab, "gpu-t4", "acc_1234", "acc_1234::gpu-t4"},
	}

	for _, tc := range cases {
		got, err := ParseNodeKey(tc.in)
		if err != nil {
			t.Fatalf("ParseNodeKey(%q) unexpected error: %v", tc.in, err)
		}
		if got.Provider != tc.provider || got.ID != tc.id || got.AccountID != tc.acc || got.Raw != tc.raw {
			t.Fatalf("ParseNodeKey(%q) = %+v, want provider=%s id=%s acc=%s raw=%s",
				tc.in, got, tc.provider, tc.id, tc.acc, tc.raw)
		}
	}

	if _, err := ParseNodeKey("ssh::invalid space"); err == nil {
		t.Fatal("expected invalid ssh node ID error")
	}
	if _, err := ParseNodeKey(""); err == nil {
		t.Fatal("expected empty node key error")
	}
}

func TestRegistryListsSSHNodesWithoutColab(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.Update(func(c *config.AppConfig) {
		v := false
		c.ColabEnabled = &v
		c.LocalNode.Enabled = false
	})
	if err != nil {
		t.Fatal(err)
	}

	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:     "Debian LTX",
		Enabled:  true,
		Host:     "192.168.1.50",
		Port:     22,
		User:     "jasna",
		AuthType: config.SSHAuthManagedKey,
		WorkDir:  "/data/jasna",
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry(store, nil)
	reg.SetProbeFunc(func(_ context.Context, key string) (ProbeSummary, error) {
		if key != FormatSSHNodeKey(node.ID) {
			t.Fatalf("unexpected probe key: %s", key)
		}
		return ProbeSummary{
			Online:    true,
			OSInfo:    "Debian GNU/Linux 12 (bookworm)",
			Arch:      "amd64",
			HomeDir:   "/home/jasna",
			GPUNames:  []string{"NVIDIA GeForce RTX 4090", "NVIDIA GeForce RTX 4090"},
			GPUCount:  2,
			DriverVer: "580.65.06",
		}, nil
	})
	reg.SetActivityProvider(func(key string) (bool, string) {
		return true, "Jasna 任务"
	})

	list, err := reg.ListNodes(context.Background(), true, "", "")
	if err != nil {
		t.Fatalf("ListNodes failed: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 node, got %d", len(list))
	}
	item := list[0]
	if item.Provider != string(ProviderSSH) || item.Hardware != "NVIDIA GeForce RTX 4090 ×2" || item.Status != "BUSY" {
		t.Fatalf("unexpected node item: %+v", item)
	}
	if item.Capabilities == nil || item.Capabilities.HasRuntimeLimit || !item.Capabilities.SupportsMultiGPU {
		t.Fatalf("unexpected ssh node capabilities: %+v", item.Capabilities)
	}
	if item.WorkDir != "/data/jasna" || item.JasnaRoot != "/root/jasna-pipeline" ||
		item.DownloadDir != "/data/jasna/inputs" || item.OutputDir != "/data/jasna/outputs" {
		t.Fatalf("unexpected resolved paths: work_dir=%q jasna_root=%q download_dir=%q output_dir=%q", item.WorkDir, item.JasnaRoot, item.DownloadDir, item.OutputDir)
	}

	// Filtering by colab when disabled returns empty list.
	colabOnly, err := reg.ListNodes(context.Background(), false, "colab", "")
	if err != nil || len(colabOnly) != 0 {
		t.Fatalf("expected empty colab list when disabled, got %d err=%v", len(colabOnly), err)
	}
	_ = colab.SessionInfo{}
}

type regColabFallbackRunner struct {
	fail atomic.Bool
}

func (r *regColabFallbackRunner) BuildCommandArgs(args ...string) []string { return args }
func (r *regColabFallbackRunner) BuildCommandArgsForAccount(_ string, args ...string) []string {
	return args
}
func (r *regColabFallbackRunner) Run(_ context.Context, _ colab.RunOptions, args ...string) (colab.RunResult, error) {
	if len(args) > 0 && args[0] == "sessions" {
		if r.fail.Load() {
			return colab.RunResult{}, errors.New("colab cli timeout")
		}
		return colab.RunResult{Stdout: "[g_colab] m-s-colab1 | Hardware: T4 | Shape: Standard | Variant: GPU\n"}, nil
	}
	if len(args) > 0 && args[0] == "status" {
		return colab.RunResult{Stdout: "[g_colab] m-s-colab1 | Hardware: T4 | Shape: Standard | Variant: GPU | Status: IDLE\n"}, nil
	}
	return colab.RunResult{}, nil
}
func (r *regColabFallbackRunner) RunStream(ctx context.Context, opts colab.RunOptions, _ colab.StreamCallback, args ...string) (colab.RunResult, error) {
	return r.Run(ctx, opts, args...)
}

func TestRegistryListNodesAndEmitSnapshotPreserveColabOnErrorAndInvalidation(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	_, err = store.Update(func(c *config.AppConfig) {
		v := true
		c.ColabEnabled = &v
		c.LocalNode.Enabled = false
	})
	if err != nil {
		t.Fatal(err)
	}

	sshNode, err := store.AddSSHNode(config.SSHNodeConfig{
		ID:       "srv_test",
		Name:     "SSH Node",
		Enabled:  true,
		Host:     "10.1.1.1",
		User:     "root",
		AuthType: config.SSHAuthManagedKey,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &regColabFallbackRunner{}
	colabSvc := colab.NewService(runner, store)
	defer colabSvc.Shutdown()

	reg := NewRegistry(store, colabSvc)
	reg.SetProbeFunc(func(_ context.Context, _ string) (ProbeSummary, error) {
		return ProbeSummary{Online: true, HomeDir: "/root"}, nil
	})

	var lastEmitted []colab.SessionInfo
	reg.SetChangeHook(func(list []colab.SessionInfo) {
		lastEmitted = append([]colab.SessionInfo(nil), list...)
	})

	initial, err := reg.ListNodes(context.Background(), true, "", "")
	if err != nil || len(initial) != 2 {
		t.Fatalf("expected 2 initial nodes (ssh + colab), got len=%d err=%v", len(initial), err)
	}

	// 1. InvalidateSessions must not cause EmitSnapshot to drop Colab nodes.
	colabSvc.InvalidateSessions()
	reg.EmitSnapshot()
	hasSSH, hasColab := false, false
	for _, item := range lastEmitted {
		if item.Key == FormatSSHNodeKey(sshNode.ID) {
			hasSSH = true
		}
		if item.Key == "g_colab" && item.Provider == string(ProviderColab) {
			hasColab = true
		}
	}
	if !hasSSH || !hasColab {
		t.Fatalf("EmitSnapshot after InvalidateSessions dropped node: hasSSH=%v hasColab=%v emitted=%+v", hasSSH, hasColab, lastEmitted)
	}

	// 2. Subsequent Colab CLI failure during ListNodes(force=true) must still keep cached Colab node.
	runner.fail.Store(true)
	listAfterErr, err := reg.ListNodes(context.Background(), true, "", "")
	if err != nil {
		t.Fatalf("expected ListNodes to succeed with SSH + cached Colab, got err=%v", err)
	}
	hasColabAfterErr := false
	for _, item := range listAfterErr {
		if item.Key == "g_colab" {
			hasColabAfterErr = true
		}
	}
	if !hasColabAfterErr {
		t.Fatalf("expected ListNodes to fall back to cached Colab session on CLI error, got %+v", listAfterErr)
	}
}

func TestNormalizeColabSessionsBackfillsConnectURL(t *testing.T) {
	explicit := "https://colab.research.google.com/notebooks/empty.ipynb?custom=1"
	got := normalizeColabSessions([]colab.SessionInfo{
		{Name: "gpu-t4", Endpoint: "m-s-abc123", ConnectURL: ""},
		{Name: "gpu-a100", Endpoint: "m-s-xyz789", ConnectURL: explicit},
		{Name: "no-ep", Endpoint: "", ConnectURL: ""},
	})
	if len(got) != 3 {
		t.Fatalf("expected 3 normalized sessions, got %d", len(got))
	}
	wantBackfill := colab.BuildConnectURL("", "m-s-abc123")
	if got[0].ConnectURL != wantBackfill {
		t.Fatalf("expected backfilled ConnectURL %q, got %q", wantBackfill, got[0].ConnectURL)
	}
	if got[1].ConnectURL != explicit {
		t.Fatalf("expected explicit ConnectURL %q preserved, got %q", explicit, got[1].ConnectURL)
	}
	if got[2].ConnectURL != "" {
		t.Fatalf("expected empty ConnectURL when endpoint is empty, got %q", got[2].ConnectURL)
	}
}

func TestResolveNodePathsAndHomeExpandsTildeForColab(t *testing.T) {
	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *config.AppConfig) {
		c.Jasna.JasnaRoot = "~/jasna-pipeline"
		c.Jasna.DownloadDir = "~/jasna-inputs"
		c.Jasna.OutputDir = "~/custom-work/outputs"
	}); err != nil {
		t.Fatal(err)
	}
	addedNode, err := store.AddSSHNode(config.SSHNodeConfig{
		Name: "GPU Node",
		Host: "10.0.0.2",
		User: "ubuntu",
	})
	if err != nil {
		t.Fatal(err)
	}

	reg := NewRegistry(store, nil)

	if home := reg.ResolveNodeHome("acc_a::T4-1"); home != "/root" {
		t.Fatalf("expected Colab home /root, got %q", home)
	}
	if home := reg.ResolveNodeHome(FormatSSHNodeKey(addedNode.ID)); home != "/home/ubuntu" {
		t.Fatalf("expected SSH non-root home /home/ubuntu, got %q", home)
	}
	if home := reg.ResolveNodeHome("local::host"); home == "" {
		t.Fatalf("expected non-empty local node home")
	}

	wd, jr, dl, od := reg.ResolveNodePathsFull("acc_a::T4-1")
	if wd != "/content" || jr != "/root/jasna-pipeline" || dl != "/root/jasna-inputs" || od != "/root/custom-work/outputs" {
		t.Fatalf("expected Colab tilde paths expanded under /root, got wd=%q jr=%q dl=%q od=%q", wd, jr, dl, od)
	}
}
