package terminal

import (
	"strings"
	"testing"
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
