package terminal

import (
	"fmt"
	"strings"

	"colab-web/internal/colab"
	"colab-web/internal/config"
)

// SSHConfigBundle provides ready-to-paste SSH configuration & IDE commands for a Colab session.
type SSHConfigBundle struct {
	Session       string `json:"session"`
	HostAlias     string `json:"host_alias"`
	SSHConfigText string `json:"ssh_config_text"`
	CLIInteractive string `json:"cli_interactive"`
	VSCodeCommand string `json:"vscode_command"`
	VSCodeURI     string `json:"vscode_uri"`
	KeyReady      bool   `json:"key_ready"`
	KeyPath       string `json:"key_path,omitempty"`
}

// BuildSSHConfig generates ~/.ssh/config snippet and VS Code / Cursor Remote-SSH helpers.
func BuildSSHConfig(store *config.Store, session string) SSHConfigBundle {
	alias := "colab-" + session
	keyStatus := store.InspectSSHKeys()
	keyFlag := ""
	if keyStatus.ActivePath != "" {
		keyFlag = fmt.Sprintf(" -i %q", keyStatus.ActivePath)
	}
	cfg := store.Get()
	globalFlags := ""
	if cfg.AuthMode != "" {
		globalFlags += "--auth=" + cfg.AuthMode + " "
	}
	if cfg.SessionConfigPath != "" {
		globalFlags += fmt.Sprintf("--config %q ", config.ExpandPath(cfg.SessionConfigPath))
	}

	proxyCmd := fmt.Sprintf("colab %sssh --proxy-mode -s %s%s", globalFlags, session, keyFlag)
	identityLine := ""
	if keyStatus.ActivePath != "" {
		identityLine = fmt.Sprintf("    IdentityFile %s\n", keyStatus.ActivePath)
	}

	snippet := strings.TrimSpace(fmt.Sprintf(`# 注意：官方 colab ssh --proxy-mode 在同名会话离线时会自动创建默认 CPU 设备，连接前请确认设备仍在运行
Host %s
    User root
    ProxyCommand %s
%s    StrictHostKeyChecking no
    UserKnownHostsFile /dev/null
    ServerAliveInterval 30
`, alias, proxyCmd, identityLine))

	return SSHConfigBundle{
		Session:        session,
		HostAlias:      alias,
		SSHConfigText:  snippet,
		CLIInteractive: fmt.Sprintf("colab %sssh -s %s%s", globalFlags, session, keyFlag),
		VSCodeCommand:  fmt.Sprintf("code --remote ssh-remote+%s /content", alias),
		VSCodeURI:      fmt.Sprintf("vscode://vscode-remote/ssh-remote+%s/content", alias),
		KeyReady:       keyStatus.Ready,
		KeyPath:        keyStatus.ActivePath,
	}
}

// Ensure valid session usage check helper exported for handlers if needed.
func ValidateSession(name string) bool {
	return colab.IsValidSessionName(name)
}
