package sshpool

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestWrapSudoCommandPasswordlessNonInteractive(t *testing.T) {
	rawCmd := "echo 'hi'\nstat -c '%s' /tmp/a"
	wrapped := WrapSudoCommand(rawCmd, "", false)

	expectedB64 := base64.StdEncoding.EncodeToString([]byte(rawCmd))
	if !strings.Contains(wrapped, expectedB64) {
		t.Fatalf("expected base64 payload %q in wrapped command %q", expectedB64, wrapped)
	}
	if !strings.Contains(wrapped, "sudo -n -i -- bash -c") {
		t.Fatalf("expected non-interactive sudo -n -i in %q", wrapped)
	}
	if strings.Contains(wrapped, "SUDO_ASKPASS") {
		t.Fatalf("did not expect SUDO_ASKPASS when no sudo password is provided: %q", wrapped)
	}
}

func TestWrapSudoCommandInteractiveFallback(t *testing.T) {
	wrapped := WrapSudoCommand("bash -l", "", true)
	if !strings.Contains(wrapped, "sudo -n -i -- bash -c") || !strings.Contains(wrapped, "exec sudo -i -- bash -c") {
		t.Fatalf("expected interactive sudo -i fallback in %q", wrapped)
	}
}

func TestWrapSudoCommandAskpassWithSpecialChars(t *testing.T) {
	pw := " p@ss'w\"ord$123 "
	wrapped := WrapSudoCommand("whoami", pw, false)

	if !strings.Contains(wrapped, "SUDO_ASKPASS=\"$_ap\" sudo -A -i -- bash -c") {
		t.Fatalf("expected SUDO_ASKPASS sudo -A -i in %q", wrapped)
	}
	if !strings.Contains(wrapped, "rm -f \"$0\"") {
		t.Fatalf("expected self-deleting askpass helper in %q", wrapped)
	}
	// Ensure base64 decodes back to the exact original command.
	marker := "printf %s "
	idx := strings.Index(wrapped, marker)
	if idx < 0 {
		t.Fatalf("missing printf %%s marker in %q", wrapped)
	}
	rest := wrapped[idx+len(marker):]
	end := strings.Index(rest, " | base64 -d")
	if end < 0 {
		t.Fatalf("missing base64 -d marker in %q", wrapped)
	}
	decoded, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil || string(decoded) != "whoami" {
		t.Fatalf("expected decoded command 'whoami', got %q (err=%v)", string(decoded), err)
	}
	// Ensure exact askpass script (including surrounding spaces and escaped single quote in password) is embedded safely.
	wantAskpass := shellQuote("#!/bin/sh\nrm -f \"$0\"\nprintf '%s\\n' " + shellQuote(pw) + "\n")
	if !strings.Contains(wrapped, wantAskpass) {
		t.Fatalf("expected quoted askpass script %q in wrapped command, got %q", wantAskpass, wrapped)
	}
}

func TestFriendlySudoError(t *testing.T) {
	cases := []struct {
		stderr string
		want   string
	}{
		{"sudo: a password is required", "sudo 提权需要密码"},
		{"Sorry, try again.\nsudo: 1 incorrect password attempt", "sudo 提权密码错误"},
		{"ubuntu is not in the sudoers file.", "不在 sudoers 名单中"},
		{"bash: sudo: command not found", "未安装 sudo"},
	}
	for _, tc := range cases {
		err := FriendlySudoError(tc.stderr, errors.New("exit status 1"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("FriendlySudoError(%q) = %v, want substring %q", tc.stderr, err, tc.want)
		}
	}

	fallback := errors.New("fallback err")
	if err := FriendlySudoError("", fallback); !errors.Is(err, fallback) {
		t.Fatalf("expected fallback error when stderr is empty, got %v", err)
	}
}
