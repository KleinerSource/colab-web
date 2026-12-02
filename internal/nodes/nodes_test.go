package nodes

import (
	"context"
	"path/filepath"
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
	if item.WorkDir != "/data/jasna" || item.JasnaRoot != "/home/jasna/jasna-pipeline" {
		t.Fatalf("unexpected resolved paths: work_dir=%q jasna_root=%q", item.WorkDir, item.JasnaRoot)
	}

	// Filtering by colab when disabled returns empty list.
	colabOnly, err := reg.ListNodes(context.Background(), false, "colab", "")
	if err != nil || len(colabOnly) != 0 {
		t.Fatalf("expected empty colab list when disabled, got %d err=%v", len(colabOnly), err)
	}
	_ = colab.SessionInfo{}
}
