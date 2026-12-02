package sshpool

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"jasna-studio/internal/nodes"
)

// WrapSudoCommand wraps command so a non-root SSH session escalates via `sudo -i`
// while keeping stdin, stdout, and stderr intact for binary streams and worker JSON payloads.
func WrapSudoCommand(command, sudoPassword string, allowInteractiveFallback bool) string {
	b64 := base64.StdEncoding.EncodeToString([]byte(command))
	inner := fmt.Sprintf("eval \"$(printf %%s %s | base64 -d)\"", b64)
	quotedInner := shellQuote(inner)

	if sudoPassword != "" {
		askpassBody := "#!/bin/sh\nrm -f \"$0\"\nprintf '%s\\n' " + shellQuote(sudoPassword) + "\n"
		return fmt.Sprintf(
			`if [ "$(id -u)" -eq 0 ]; then exec bash -c %s; fi; `+
				`if sudo -n true 2>/dev/null; then exec sudo -n -i -- bash -c %s; fi; `+
				`_ap=$(mktemp /tmp/.cw_ap.XXXXXX) || exit 1; `+
				`trap 'rm -f "$_ap"' EXIT; `+
				`chmod 700 "$_ap"; `+
				`printf '%%s' %s > "$_ap"; `+
				`SUDO_ASKPASS="$_ap" sudo -A -i -- bash -c %s`,
			quotedInner, quotedInner, shellQuote(askpassBody), quotedInner,
		)
	}

	if allowInteractiveFallback {
		return fmt.Sprintf(
			`if [ "$(id -u)" -eq 0 ]; then exec bash -c %s; fi; `+
				`if sudo -n true 2>/dev/null; then exec sudo -n -i -- bash -c %s; fi; `+
				`exec sudo -i -- bash -c %s`,
			quotedInner, quotedInner, quotedInner,
		)
	}

	return fmt.Sprintf(
		`if [ "$(id -u)" -eq 0 ]; then exec bash -c %s; fi; `+
			`exec sudo -n -i -- bash -c %s`,
		quotedInner, quotedInner,
	)
}

func (p *Pool) wrapNodeCommand(session, command string) string {
	if p == nil || p.store == nil {
		return command
	}
	nk, err := nodes.ParseNodeKey(session)
	if err != nil || nk.Provider != nodes.ProviderSSH {
		return command
	}
	node, ok := p.store.GetSSHNode(nk.ID)
	if !ok || !node.EffectiveSudoEnabled() {
		return command
	}
	return WrapSudoCommand(command, node.EffectiveSudoPassword(), false)
}

// WrapTerminalCommand wraps an interactive PTY shell command with `sudo -i` when the target SSH node has escalation enabled.
func (p *Pool) WrapTerminalCommand(session, command string) string {
	if p == nil || p.store == nil {
		return command
	}
	nk, err := nodes.ParseNodeKey(session)
	if err != nil || nk.Provider != nodes.ProviderSSH {
		return command
	}
	node, ok := p.store.GetSSHNode(nk.ID)
	if !ok || !node.EffectiveSudoEnabled() {
		return command
	}
	return WrapSudoCommand(command, node.EffectiveSudoPassword(), true)
}

// FriendlySudoError converts common remote sudo stderr messages into clear Chinese diagnostics.
func FriendlySudoError(stderr string, fallback error) error {
	trimmed := strings.TrimSpace(stderr)
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "password is required") || strings.Contains(lower, "no password was provided"):
		return errors.New("sudo 提权需要密码：该非 root 用户未配置免密 sudo，请在 SSH 节点中填写「sudo 提权密码」或开启 NOPASSWD")
	case strings.Contains(lower, "incorrect password") ||
		strings.Contains(lower, "authentication failure") ||
		strings.Contains(lower, "sorry, try again"):
		return errors.New("sudo 提权密码错误，请检查 SSH 节点的「sudo 提权密码」或登录密码")
	case strings.Contains(lower, "not in the sudoers"):
		return errors.New("当前 SSH 用户不在 sudoers 名单中，无法使用 sudo -i 提权至 root")
	case strings.Contains(lower, "sudo: not found") ||
		(strings.Contains(lower, "sudo") && strings.Contains(lower, "command not found")):
		return errors.New("远端主机未安装 sudo，请以 root 登录或先在宿主机安装 sudo")
	}
	if trimmed != "" {
		return errors.New(trimmed)
	}
	return fallback
}
