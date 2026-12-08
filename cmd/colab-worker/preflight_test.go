package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseOSRelease(t *testing.T) {
	ubuntu := `NAME="Ubuntu"
VERSION_ID="24.04"
ID=ubuntu
ID_LIKE=debian
PRETTY_NAME="Ubuntu 24.04.1 LTS"
`
	u := parseOSRelease(ubuntu)
	if u.ID != "ubuntu" || u.VersionID != "24.04" || u.PrettyName != "Ubuntu 24.04.1 LTS" || u.IDLike != "debian" {
		t.Fatalf("unexpected ubuntu os-release parse: %+v", u)
	}

	debian := `PRETTY_NAME="Debian GNU/Linux 12 (bookworm)"
ID=debian
VERSION_ID="12"
`
	d := parseOSRelease(debian)
	if d.ID != "debian" || d.VersionID != "12" || !strings.Contains(d.PrettyName, "Debian") {
		t.Fatalf("unexpected debian os-release parse: %+v", d)
	}
}

func TestBuildDriverRemediationUbuntuAndDebian(t *testing.T) {
	cmdU, docU := buildDriverRemediation("ubuntu", "24.04", "debian", false)
	if !strings.Contains(cmdU, "nvidia-driver-580-open") || !strings.Contains(docU, "ubuntu 24.04") {
		t.Fatalf("unexpected ubuntu remediation: cmd=%q doc=%q", cmdU, docU)
	}

	cmdD12, _ := buildDriverRemediation("debian", "12", "", false)
	if !strings.Contains(cmdD12, "debian12") || !strings.Contains(cmdD12, "nvidia-open") {
		t.Fatalf("unexpected debian 12 remediation: %q", cmdD12)
	}

	cmdD13, _ := buildDriverRemediation("debian", "13", "", false)
	if !strings.Contains(cmdD13, "debian13") {
		t.Fatalf("unexpected debian 13 remediation: %q", cmdD13)
	}

	cmdColab, docColab := buildDriverRemediation("ubuntu", "22.04", "debian", true)
	if cmdColab != "" || !strings.Contains(docColab, "Colab") {
		t.Fatalf("expected empty cmd and Colab doc, got cmd=%q doc=%q", cmdColab, docColab)
	}
}

func TestBuildPkgInstallCommand(t *testing.T) {
	c1 := buildPkgInstallCommand("apt-get", []string{"tmux", "zstd", "ffmpeg"}, true)
	if !strings.HasPrefix(c1, "sudo apt-get update") || !strings.Contains(c1, "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y tmux zstd ffmpeg ca-certificates") {
		t.Fatalf("unexpected sudo apt-get cmd: %q", c1)
	}

	c2 := buildPkgInstallCommand("apt-get", []string{"tmux"}, false)
	if strings.Contains(c2, "sudo") {
		t.Fatalf("expected no sudo for root cmd: %q", c2)
	}

	c3 := buildPkgInstallCommand("dnf", []string{"tmux", "zstd"}, true)
	if !strings.Contains(c3, "sudo dnf install -y tmux zstd") {
		t.Fatalf("unexpected dnf cmd: %q", c3)
	}
}

func TestParseDriverMajor(t *testing.T) {
	if got := parseDriverMajor("580.65.06"); got != 580 {
		t.Fatalf("expected 580, got %d", got)
	}
	if got := parseDriverMajor("550.120"); got != 550 {
		t.Fatalf("expected 550, got %d", got)
	}
	if got := parseDriverMajor(""); got != 0 {
		t.Fatalf("expected 0, got %d", got)
	}
}

func TestBuildRclonePreflightCheck(t *testing.T) {
	// 1. Installed and configured with remotes
	chkOK := buildRclonePreflightCheck("/opt/jasna/bin/rclone", "rclone v1.69.1", "/opt/jasna/config/rclone/rclone.conf", []string{"gdrive", "r2"}, "rclone", "apt-get", true)
	if chkOK.Key != "rclone" || chkOK.Status != "pass" || !strings.Contains(chkOK.Summary, "gdrive, r2") || !strings.Contains(chkOK.Detail, "/opt/jasna/bin/rclone") {
		t.Fatalf("unexpected pass rclone check: %+v", chkOK)
	}

	// 2. Installed + upload_mode=rclone + no rclone.conf -> warn
	chkNeedCfg := buildRclonePreflightCheck("/usr/bin/rclone", "rclone v1.68.0", "", nil, "rclone", "apt-get", true)
	if chkNeedCfg.Status != "warn" || !strings.Contains(chkNeedCfg.Summary, "尚未下发 rclone.conf") {
		t.Fatalf("unexpected warn unconfigured check: %+v", chkNeedCfg)
	}

	// 3. Installed + upload_mode=none + no rclone.conf -> pass (ready on demand)
	chkReady := buildRclonePreflightCheck("/opt/jasna/bin/rclone", "rclone v1.69.1", "", nil, "none", "apt-get", true)
	if chkReady.Status != "pass" {
		t.Fatalf("expected pass when rclone is installed even in local mode, got %+v", chkReady)
	}

	// 4. Not installed -> warn with remediation command
	chkMissing := buildRclonePreflightCheck("", "", "", nil, "none", "apt-get", false)
	if chkMissing.Status != "warn" || !strings.Contains(chkMissing.Summary, "一键部署 Jasna 时将自动下载安装") || !strings.Contains(chkMissing.RemediationCmd, "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y rclone ca-certificates") {
		t.Fatalf("unexpected missing rclone check: %+v", chkMissing)
	}
}

func TestBuildWeightsPreflightCheck(t *testing.T) {
	// 1. Non-LTX model -> pass
	chkBasic := buildWeightsPreflightCheck(LTXWeightInspectResult{
		Model:    "basicvsrpp",
		Required: false,
		Ready:    true,
	}, false)
	if chkBasic.Key != "weights" || chkBasic.Status != "pass" {
		t.Fatalf("expected pass for non-LTX model, got %+v", chkBasic)
	}

	// 2. All LTX weights cached -> pass
	chkReady := buildWeightsPreflightCheck(LTXWeightInspectResult{
		Model:         "ltx-undistilled",
		Branch:        "0.13.0",
		Required:      true,
		Ready:         true,
		RequiredFiles: []string{"a.safetensors.enc", "vae.safetensors.enc"},
		PresentFiles:  []string{"a.safetensors.enc", "vae.safetensors.enc"},
		TotalBytes:    2 * 1024 * 1024 * 1024,
	}, false)
	if chkReady.Status != "pass" || !strings.Contains(chkReady.Summary, "已就绪 2 个权重文件") {
		t.Fatalf("expected pass for ready weights, got %+v", chkReady)
	}

	// 3. Partial / resumable -> warn
	chkPartial := buildWeightsPreflightCheck(LTXWeightInspectResult{
		Model:         "ltx",
		Branch:        "0.13.0",
		Required:      true,
		Ready:         false,
		RequiredFiles: []string{"a.safetensors.enc", "b.safetensors.enc", "c.safetensors.enc"},
		PresentFiles:  []string{"a.safetensors.enc"},
		MissingFiles:  []string{"b.safetensors.enc", "c.safetensors.enc"},
		PartialFiles:  []string{"b.safetensors.enc"},
	}, true)
	if chkPartial.Status != "warn" || !strings.Contains(chkPartial.Summary, "断点分片可续传") || !strings.Contains(chkPartial.Detail, "b.safetensors.enc") {
		t.Fatalf("expected warn with resumable partial summary, got %+v", chkPartial)
	}

	// 4. None cached & Jasna installed -> warn mentioning pre-download without activation
	chkNone := buildWeightsPreflightCheck(LTXWeightInspectResult{
		Model:         "ltx-undistilled",
		Branch:        "0.13.0",
		Required:      true,
		Ready:         false,
		RequiredFiles: []string{"a.safetensors.enc"},
		MissingFiles:  []string{"a.safetensors.enc"},
	}, true)
	if chkNone.Status != "warn" || !strings.Contains(chkNone.Summary, "未激活状态单独预下载") {
		t.Fatalf("expected warn mentioning unactivated pre-download, got %+v", chkNone)
	}
}

func TestEnsureDirReadyAndCheckDirWritable(t *testing.T) {
	tmp := t.TempDir()
	nested := filepath.Join(tmp, "a", "b", "outputs")
	created, err := ensureDirReady(nested, 0o755)
	if err != nil || created != nested {
		t.Fatalf("ensureDirReady(%q) failed: created=%q err=%v", nested, created, err)
	}
	if !dirExists(nested) || !checkDirWritable(nested) {
		t.Fatalf("expected %q to exist and be writable", nested)
	}

	regularFile := filepath.Join(tmp, "not_a_dir")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureDirReady(regularFile, 0o755); err == nil {
		t.Fatalf("expected ensureDirReady to reject regular file %q", regularFile)
	}
	if checkDirWritable(regularFile) {
		t.Fatalf("expected checkDirWritable(%q) to return false for regular file", regularFile)
	}
	if _, err := ensureDirReady("/content/drive/MyDrive/Jasna/output", 0o755); err == nil {
		t.Fatalf("expected unmounted /content/drive subpath creation to be rejected")
	}
	if checkDirWritable("/content/drive/MyDrive/Jasna/output") {
		t.Fatalf("expected checkDirWritable on unmounted /content/drive subpath to return false")
	}
}
