package main

import (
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
