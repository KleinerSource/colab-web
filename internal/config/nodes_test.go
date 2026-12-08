package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSSHNodeCRUDAndSanitization(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	store, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	node, err := store.AddSSHNode(SSHNodeConfig{
		Name:     "Ubuntu 4090 Node",
		Enabled:  true,
		Host:     "10.0.0.12",
		Port:     2222,
		User:     "ubuntu",
		AuthType: SSHAuthPassword,
		Password: "super-secret-password",
		WorkDir:  "~/videos/work",
		JasnaOverride: &AccountJasnaOverride{
			UploadMode:   "rclone",
			RcloneConfig: "[gdrive]\ntype = drive\n",
		},
	})
	if err != nil {
		t.Fatalf("AddSSHNode failed: %v", err)
	}
	if node.ID == "" {
		t.Fatal("expected generated SSH node ID")
	}

	got, ok := store.GetSSHNode(node.ID)
	if !ok {
		t.Fatalf("GetSSHNode(%q) returned false", node.ID)
	}
	if got.Password != "super-secret-password" {
		t.Fatalf("expected persisted password, got %q", got.Password)
	}

	// RcloneConfig is never persisted to disk, so HasRcloneConfig stays false and RcloneConfig is cleared.
	san := Sanitized(store.Get())
	if len(san.SSHNodes) != 1 {
		t.Fatalf("expected 1 ssh node in sanitized config, got %d", len(san.SSHNodes))
	}
	sn := san.SSHNodes[0]
	if sn.Password != "" || !sn.HasPassword {
		t.Fatalf("expected password stripped and HasPassword=true, got password=%q has=%v", sn.Password, sn.HasPassword)
	}
	if sn.HasRcloneConfig || (sn.JasnaOverride != nil && sn.JasnaOverride.RcloneConfig != "") {
		t.Fatalf("expected rclone_config never stored and HasRcloneConfig=false, got has=%v ov=%+v", sn.HasRcloneConfig, sn.JasnaOverride)
	}

	updated, err := store.UpdateSSHNode(node.ID, func(n *SSHNodeConfig) {
		n.Name = "Debian A100"
		n.AuthType = SSHAuthManagedKey
		n.Password = ""
	})
	if err != nil {
		t.Fatalf("UpdateSSHNode failed: %v", err)
	}
	if updated.Name != "Debian A100" || updated.AuthType != SSHAuthManagedKey {
		t.Fatalf("unexpected updated node: %+v", updated)
	}

	// Non-colab defaults should prefer "none" upload mode when rclone is unconfigured.
	resolved := store.ResolveSSHNodeJasnaConfig(node.ID)
	if resolved.JasnaRoot != "/root/jasna-pipeline" {
		t.Fatalf("expected default /root/jasna-pipeline for non-colab node, got %q", resolved.JasnaRoot)
	}
	if resolved.DownloadDir != "~/videos/work/inputs" {
		t.Fatalf("expected download_dir derived from work_dir, got %q", resolved.DownloadDir)
	}
	if resolved.OutputDir != "~/videos/work/outputs" {
		t.Fatalf("expected output_dir derived from work_dir, got %q", resolved.OutputDir)
	}
	if resolved.LocalCopyDir != "~/videos/work/jasna-archive" {
		t.Fatalf("expected local_copy_dir derived from work_dir, got %q", resolved.LocalCopyDir)
	}

	if err := store.DeleteSSHNode(node.ID); err != nil {
		t.Fatalf("DeleteSSHNode failed: %v", err)
	}
	if len(store.ListSSHNodes()) != 0 {
		t.Fatal("expected 0 ssh nodes after delete")
	}
}

func TestDefaultSubdirResolutionAnchoredUnderWorkDir(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// 1. Default SSH node with empty WorkDir gets ~/jasna-work hierarchy.
	nDefault, err := store.AddSSHNode(SSHNodeConfig{Name: "DefaultWork", Host: "10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	effDefault := store.ResolveSSHNodeJasnaConfig(nDefault.ID)
	if effDefault.JasnaRoot != "/root/jasna-pipeline" || effDefault.WorkDir != "~/jasna-work" ||
		effDefault.DownloadDir != "~/jasna-work/inputs" || effDefault.OutputDir != "~/jasna-work/outputs" ||
		effDefault.LocalCopyDir != "~/jasna-work/jasna-archive" {
		t.Fatalf("unexpected default SSH hierarchy: %+v", effDefault)
	}

	// 2. Custom WorkDir anchors default subdirs automatically.
	nMount, err := store.AddSSHNode(SSHNodeConfig{Name: "MountWork", Host: "10.0.0.6", WorkDir: "/mnt/jasna-work"})
	if err != nil {
		t.Fatal(err)
	}
	effMount := store.ResolveSSHNodeJasnaConfig(nMount.ID)
	if effMount.WorkDir != "/mnt/jasna-work" || effMount.DownloadDir != "/mnt/jasna-work/inputs" ||
		effMount.OutputDir != "/mnt/jasna-work/outputs" || effMount.LocalCopyDir != "/mnt/jasna-work/jasna-archive" {
		t.Fatalf("unexpected /mnt/jasna-work hierarchy: %+v", effMount)
	}

	// 3. Relative subdir names resolve under node WorkDir, while traversal is dropped.
	nSubdir, err := store.AddSSHNode(SSHNodeConfig{
		Name:          "Subdirs",
		Host:          "10.0.0.7",
		WorkDir:       "/mnt/nvme",
		DownloadDir:   "raw_in",
		OutputDir:     "done_out",
		JasnaOverride: &AccountJasnaOverride{LocalCopyDir: "bak"},
	})
	if err != nil {
		t.Fatal(err)
	}
	effSub := store.ResolveSSHNodeJasnaConfig(nSubdir.ID)
	if effSub.DownloadDir != "/mnt/nvme/raw_in" || effSub.OutputDir != "/mnt/nvme/done_out" || effSub.LocalCopyDir != "/mnt/nvme/bak" {
		t.Fatalf("unexpected relative subdir resolution: %+v", effSub)
	}
	if got := CleanOptionalSubdirOrUnixDir("../etc"); got != "" {
		t.Fatalf("expected traversal subdir to be rejected, got %q", got)
	}

	// 4. Colab sessions anchor under /content.
	effColab := store.ResolveColabSessionJasnaConfig("default", "T4-1")
	if effColab.JasnaRoot != "/root/jasna-pipeline" || effColab.WorkDir != "/content" ||
		effColab.DownloadDir != "/content/inputs" || effColab.OutputDir != "/content/outputs" ||
		effColab.LocalCopyDir != "/content/jasna-archive" {
		t.Fatalf("unexpected Colab default hierarchy: %+v", effColab)
	}
}

func TestSSHNodeSudoConfigHelpersAndRedaction(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// Non-root user with sudo_enabled and explicit sudo password (including leading/trailing space).
	nonRoot, err := store.AddSSHNode(SSHNodeConfig{
		Name:         "NonRoot Sudo",
		Enabled:      true,
		Host:         "10.0.0.20",
		Port:         22,
		User:         "ubuntu",
		AuthType:     SSHAuthManagedKey,
		SudoEnabled:  true,
		SudoPassword: " sudo-pass ",
	})
	if err != nil {
		t.Fatalf("AddSSHNode failed: %v", err)
	}
	if !nonRoot.EffectiveSudoEnabled() {
		t.Fatal("expected EffectiveSudoEnabled=true for ubuntu user with sudo_enabled")
	}
	if nonRoot.EffectiveSudoPassword() != " sudo-pass " {
		t.Fatalf("expected verbatim sudo_password preserved, got %q", nonRoot.EffectiveSudoPassword())
	}

	san := SanitizeSSHNode(nonRoot)
	if !san.HasSudoPassword || san.SudoPassword != "" || !san.SudoEnabled {
		t.Fatalf("unexpected sanitized sudo fields: %+v", san)
	}

	// Fallback to SSH login password when sudo_password is empty.
	fallbackNode := SSHNodeConfig{
		User:        "ubuntu",
		SudoEnabled: true,
		Password:    "ssh-login-pass",
	}
	if fallbackNode.EffectiveSudoPassword() != "ssh-login-pass" {
		t.Fatalf("expected fallback to ssh password, got %q", fallbackNode.EffectiveSudoPassword())
	}

	// Root user never needs sudo wrapping even if sudo_enabled=true.
	rootNode := SSHNodeConfig{
		User:        "ROOT",
		SudoEnabled: true,
	}
	if rootNode.EffectiveSudoEnabled() {
		t.Fatal("expected EffectiveSudoEnabled=false when SSH user is root")
	}
}

func TestDefaultLocalNodeDisabled(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if store.GetLocalNode().Enabled {
		t.Fatal("expected fresh store default local_node.enabled to be false")
	}
}

func TestLocalNodeAndLegacyColabToggle(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"auth_mode":"oauth2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(cfgPath, AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if !store.IsColabEnabled() {
		t.Fatal("expected existing persisted config without colab_enabled to default to true")
	}

	_, err = store.Update(func(c *AppConfig) {
		v := false
		c.ColabEnabled = &v
	})
	if err != nil {
		t.Fatal(err)
	}
	if store.IsColabEnabled() {
		t.Fatal("expected ColabEnabled=false to disable Colab provider")
	}

	ln, err := store.UpdateLocalNode(func(l *LocalNodeConfig) {
		l.Enabled = true
		l.Name = "My Local Rig"
		l.WorkDir = "/data/jasna"
	})
	if err != nil {
		t.Fatal(err)
	}
	if !ln.Enabled || ln.WorkDir != "/data/jasna" {
		t.Fatalf("unexpected local node config: %+v", ln)
	}
	j := store.ResolveLocalNodeJasnaConfig()
	if j.DownloadDir != "/data/jasna/inputs" {
		t.Fatalf("expected download dir /data/jasna/inputs, got %q", j.DownloadDir)
	}
	if j.UploadMode != "none" || j.AutoUpload {
		t.Fatalf("expected local node default upload mode none, got %q auto=%v", j.UploadMode, j.AutoUpload)
	}
}

func TestNodeGPUIndexOverridesGlobal(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.json")
	store, err := NewStore(cfgPath, AppOverrides{
		SessionConfigPath: filepath.Join(tmp, "sessions.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.Update(func(c *AppConfig) {
		c.Jasna.GPUIndex = "0"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateLocalNode(func(l *LocalNodeConfig) {
		l.Enabled = true
		l.GPUIndex = "1"
	}); err != nil {
		t.Fatal(err)
	}
	localCfg := store.ResolveLocalNodeJasnaConfig()
	if localCfg.GPUIndex != "1" {
		t.Fatalf("expected local node gpu_index 1 to override global 0, got %q", localCfg.GPUIndex)
	}

	sshNode, err := store.AddSSHNode(SSHNodeConfig{
		Name:     "Multi GPU Box",
		Enabled:  true,
		Host:     "10.0.0.99",
		User:     "root",
		GPUIndex: "2",
	})
	if err != nil {
		t.Fatal(err)
	}
	sshCfg := store.ResolveSSHNodeJasnaConfig(sshNode.ID)
	if sshCfg.GPUIndex != "2" {
		t.Fatalf("expected ssh node gpu_index 2 to override global 0, got %q", sshCfg.GPUIndex)
	}

	// Invalid legacy gpu_index (e.g. "0,1") gets normalized to empty string.
	sshNode2, err := store.AddSSHNode(SSHNodeConfig{
		Name:     "Legacy Multi",
		Enabled:  true,
		Host:     "10.0.0.100",
		User:     "root",
		GPUIndex: "0,1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sshNode2.GPUIndex != "" {
		t.Fatalf("expected invalid gpu_index '0,1' normalized to empty, got %q", sshNode2.GPUIndex)
	}

	// Empty per-node GPUIndex must NOT inherit global cfg.Jasna.GPUIndex ("0"),
	// and empty node OutputDir must fall back to global cfg.Jasna.OutputDir.
	if _, err := store.Update(func(c *AppConfig) {
		c.Jasna.OutputDir = "~/pool-outputs"
	}); err != nil {
		t.Fatal(err)
	}
	sshAutoGPU, err := store.AddSSHNode(SSHNodeConfig{
		Name:    "Auto GPU Box",
		Enabled: true,
		Host:    "10.0.0.101",
		User:    "root",
	})
	if err != nil {
		t.Fatal(err)
	}
	autoCfg := store.ResolveSSHNodeJasnaConfig(sshAutoGPU.ID)
	if autoCfg.GPUIndex != "" {
		t.Fatalf("expected node without gpu_index to remain empty (auto), not inherit global %q, got %q", "0", autoCfg.GPUIndex)
	}
	if autoCfg.OutputDir != "~/pool-outputs" {
		t.Fatalf("expected fallback OutputDir=~/pool-outputs, got %q", autoCfg.OutputDir)
	}

	// LocalNode.JasnaOverride.RcloneConfig must never be stored/persisted or leaked.
	if _, err := store.UpdateLocalNode(func(l *LocalNodeConfig) {
		l.JasnaOverride = &AccountJasnaOverride{
			UploadMode:   "rclone",
			RcloneConfig: "[gdrive]\ntoken = SECRET",
		}
	}); err != nil {
		t.Fatal(err)
	}
	sanCfg := Sanitized(store.Get())
	if sanCfg.LocalNode.JasnaOverride == nil || sanCfg.LocalNode.JasnaOverride.RcloneConfig != "" || store.ResolveLocalNodeJasnaConfig().RcloneConfig != "" {
		t.Fatalf("expected LocalNode.JasnaOverride.RcloneConfig never stored or inherited, got %+v", sanCfg.LocalNode.JasnaOverride)
	}

	// SSH & Local nodes must never keep drive_mount or drive_mount_dir even if inherited from global Jasna defaults.
	if _, err := store.Update(func(c *AppConfig) {
		c.Jasna.UploadMode = "drive_mount"
		c.Jasna.DriveMountDir = "/content/drive/MyDrive/Jasna/out"
	}); err != nil {
		t.Fatal(err)
	}
	sshNode3, err := store.AddSSHNode(SSHNodeConfig{
		Name:    "SSH Rclone Only",
		Enabled: true,
		Host:    "10.0.0.102",
		User:    "root",
		JasnaOverride: &AccountJasnaOverride{
			UploadMode:    "drive_mount",
			DriveMountDir: "/content/drive/MyDrive/hijack",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	resolvedSSH := store.ResolveSSHNodeJasnaConfig(sshNode3.ID)
	if resolvedSSH.UploadMode == "drive_mount" || resolvedSSH.DriveMountDir != "" {
		t.Fatalf("expected SSH node to disallow drive_mount and clear DriveMountDir, got mode=%q mountDir=%q", resolvedSSH.UploadMode, resolvedSSH.DriveMountDir)
	}
	resolvedLocal := store.ResolveLocalNodeJasnaConfig()
	if resolvedLocal.UploadMode == "drive_mount" || resolvedLocal.DriveMountDir != "" {
		t.Fatalf("expected Local node to disallow drive_mount and clear DriveMountDir, got mode=%q mountDir=%q", resolvedLocal.UploadMode, resolvedLocal.DriveMountDir)
	}
}

func TestLegacyDefaultFullPathsNormalizeToRelativeSubdirs(t *testing.T) {
	tmp := t.TempDir()
	store, err := NewStore(filepath.Join(tmp, "config.json"), AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	updated, err := store.Update(func(c *AppConfig) {
		c.Jasna.DownloadDir = "~/jasna-work/inputs"
		c.Jasna.OutputDir = "~/jasna-work/outputs"
		c.Jasna.LocalCopyDir = "~/jasna-archive"
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Jasna.DownloadDir != "inputs" || updated.Jasna.OutputDir != "outputs" || updated.Jasna.LocalCopyDir != "jasna-archive" {
		t.Fatalf("expected legacy global defaults to normalize to relative subdirs, got %+v", updated.Jasna)
	}

	// Changing node work_dir inherits global relative subdirs cleanly, and Colab uses /content/<subdir>.
	effColab := store.ResolveColabSessionJasnaConfig("default", "T4-1")
	if effColab.DownloadDir != "/content/inputs" || effColab.OutputDir != "/content/outputs" || effColab.LocalCopyDir != "/content/jasna-archive" {
		t.Fatalf("expected Colab to resolve under /content, got %+v", effColab)
	}

	// Custom explicit paths remain preserved untouched.
	customNode, err := store.AddSSHNode(SSHNodeConfig{
		Name:          "CustomPaths",
		Host:          "10.0.0.88",
		WorkDir:       "/mnt/jasna-work",
		DownloadDir:   "/data/in",
		OutputDir:     "~/custom/out",
		JasnaOverride: &AccountJasnaOverride{LocalCopyDir: "~/jasna-archive"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if customNode.DownloadDir != "/data/in" || customNode.OutputDir != "~/custom/out" || customNode.JasnaOverride != nil {
		t.Fatalf("expected custom paths kept and legacy node archive cleared, got %+v", customNode)
	}
}
