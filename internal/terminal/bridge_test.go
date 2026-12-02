package terminal

import (
	"path/filepath"
	"strings"
	"testing"

	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

func TestSanitizeTabID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"term-1", "term-1"},
		{"tab_2", "tab_2"},
		{"A1", "A1"},
		{"", "main"},
		{"a;rm -rf /", "main"},
		{"../escape", "main"},
		{strings.Repeat("x", 33), "main"},
	}
	for _, tc := range cases {
		if got := sanitizeTabID(tc.in); got != tc.want {
			t.Fatalf("sanitizeTabID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildPersistentShellCommand(t *testing.T) {
	name1, cmd1 := buildPersistentShellCommand("term-1", 100, 30)
	if name1 != "cw_term-1" {
		t.Fatalf("expected persistName cw_term-1, got %q", name1)
	}
	for _, needle := range []string{
		`S="cw_term-1"`,
		`tmux has-session -t "=$S"`,
		`tmux new-session -d -s "$S" -x 100 -y 30`,
		`exec tmux attach-session -d -t "=$S"`,
		`status off`,
		`screen -D -R "$S"`,
		`trap '' HUP`,
	} {
		if !strings.Contains(cmd1, needle) {
			t.Fatalf("expected command to contain %q, got:\n%s", needle, cmd1)
		}
	}

	nameBad, cmdBad := buildPersistentShellCommand("; whoami", 0, 0)
	if nameBad != "cw_main" {
		t.Fatalf("expected malicious tabID to sanitize to cw_main, got %q", nameBad)
	}
	if strings.Contains(cmdBad, "whoami") {
		t.Fatalf("malicious tabID leaked into command: %s", cmdBad)
	}

	for _, taskTab := range []string{"jasna_deploy", "jasna_deadbeef", "dl_03769108"} {
		tName, tCmd := buildPersistentShellCommand(taskTab, 120, 32)
		if tName != "cw_"+taskTab {
			t.Fatalf("expected persistName cw_%s, got %q", taskTab, tName)
		}
		if strings.Contains(tCmd, "tmux new-session") {
			t.Fatalf("task tab %q must not create ghost tmux session when dead, got:\n%s", taskTab, tCmd)
		}
		if !strings.Contains(tCmd, `exec tmux attach-session -d -t "=$S"`) {
			t.Fatalf("task tab %q should attach if tmux session still alive, got:\n%s", taskTab, tCmd)
		}
	}
}

func TestBuildPersistentShellCommandForDirAndSSHConfig(t *testing.T) {
	_, cmd := buildPersistentShellCommandForDir("term-2", "~/jasna-workspace", 120, 32, false)
	if !strings.Contains(cmd, `WORKDIR="$HOME/"'jasna-workspace'`) {
		t.Fatalf("expected tilde workDir expansion, got:\n%s", cmd)
	}
	if !strings.Contains(cmd, `mkdir -p "$WORKDIR"`) {
		t.Fatalf("expected command to auto-create missing workDir, got:\n%s", cmd)
	}
	if strings.Contains(cmd, "apt-get") {
		t.Fatalf("expected no apt-get auto-install when autoInstallTmux=false, got:\n%s", cmd)
	}

	tmp := t.TempDir()
	store, err := config.NewStore(filepath.Join(tmp, "config.json"), config.AppOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	node, err := store.AddSSHNode(config.SSHNodeConfig{
		Name:     "Debian Server",
		Enabled:  true,
		Host:     "192.168.10.20",
		Port:     2222,
		User:     "ubuntu",
		AuthType: config.SSHAuthPassword,
		Password: "pw",
		WorkDir:  "/data/videos",
	})
	if err != nil {
		t.Fatal(err)
	}

	key := nodes.FormatSSHNodeKey(node.ID)
	if !ValidateSession(key) || !ValidateSession(config.LocalNodeKey) {
		t.Fatal("ValidateSession should accept ssh and local node keys")
	}
	bundle := BuildSSHConfig(store, key)
	if !strings.Contains(bundle.SSHConfigText, "HostName 192.168.10.20") || !strings.Contains(bundle.SSHConfigText, "Port 2222") {
		t.Fatalf("unexpected SSHConfigText:\n%s", bundle.SSHConfigText)
	}
	if !strings.Contains(bundle.VSCodeCommand, "/data/videos") {
		t.Fatalf("expected VSCodeCommand with /data/videos, got %q", bundle.VSCodeCommand)
	}
}
