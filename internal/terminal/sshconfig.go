package terminal

import (
	"fmt"
	"runtime"
	"strings"

	"colab-web/internal/colab"
	"colab-web/internal/config"
)

// SSHConfigBundle provides ready-to-paste SSH configuration & IDE commands for a Colab session.
type SSHConfigBundle struct {
	Session        string `json:"session"`
	AccountID      string `json:"account_id,omitempty"`
	AccountName    string `json:"account_name,omitempty"`
	HostAlias      string `json:"host_alias"`
	SSHConfigText  string `json:"ssh_config_text"`
	CLIInteractive string `json:"cli_interactive"`
	VSCodeCommand  string `json:"vscode_command"`
	VSCodeURI      string `json:"vscode_uri"`
	KeyReady       bool   `json:"key_ready"`
	KeyPath        string `json:"key_path,omitempty"`
}

// BuildSSHConfig generates ~/.ssh/config snippet and VS Code / Cursor Remote-SSH helpers.
func BuildSSHConfig(store *config.Store, rawSession string) SSHConfigBundle {
	ref, err := colab.ParseSessionRef(rawSession, config.DefaultSystemAccountID)
	if err != nil {
		ref = colab.SessionRef{AccountID: config.DefaultSystemAccountID, SessionName: rawSession}
	}
	acc := store.ResolveAccount(ref.AccountID)

	alias := "colab-" + ref.SessionName
	if !ref.IsDefaultAccount() {
		alias = "colab-" + acc.ID + "-" + ref.SessionName
	}

	keyStatus := store.InspectSSHKeys()
	keyFlag := ""
	if keyStatus.ActivePath != "" {
		keyFlag = fmt.Sprintf(" -i %q", keyStatus.ActivePath)
	}
	cfg := store.Get()
	globalFlags := ""
	credPrefix := ""
	cliInteractivePrefix := ""

	if acc.AuthType == config.AuthTypeSystemDefault {
		if cfg.AuthMode != "" {
			globalFlags += "--auth=" + cfg.AuthMode + " "
		}
		if cfg.SessionConfigPath != "" {
			globalFlags += fmt.Sprintf("--config %q ", config.ExpandPath(cfg.SessionConfigPath))
		}
	} else {
		globalFlags += "--auth=adc "
		if sessPath := store.ResolveAccountSessionFilePath(acc.ID); sessPath != "" {
			globalFlags += fmt.Sprintf("--config %q ", sessPath)
		}
		if credPath := store.ResolveAccountCredentialsPath(acc.ID); credPath != "" {
			if runtime.GOOS == "windows" {
				credPrefix = fmt.Sprintf(`cmd /c "set GOOGLE_APPLICATION_CREDENTIALS=%s && `, credPath)
				cliInteractivePrefix = fmt.Sprintf(`$env:GOOGLE_APPLICATION_CREDENTIALS=%q; `, credPath)
			} else {
				credPrefix = fmt.Sprintf(`env GOOGLE_APPLICATION_CREDENTIALS=%q `, credPath)
				cliInteractivePrefix = credPrefix
			}
		}
	}

	baseProxyCmd := fmt.Sprintf("colab %sssh --proxy-mode -s %s%s", globalFlags, ref.SessionName, keyFlag)
	proxyCmd := baseProxyCmd
	if credPrefix != "" {
		if runtime.GOOS == "windows" {
			proxyCmd = credPrefix + baseProxyCmd + `"`
		} else {
			proxyCmd = credPrefix + baseProxyCmd
		}
	}
	cliInteractive := cliInteractivePrefix + fmt.Sprintf("colab %sssh -s %s%s", globalFlags, ref.SessionName, keyFlag)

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
		Session:        ref.StorageKey(),
		AccountID:      acc.ID,
		AccountName:    acc.Name,
		HostAlias:      alias,
		SSHConfigText:  snippet,
		CLIInteractive: cliInteractive,
		VSCodeCommand:  fmt.Sprintf("code --remote ssh-remote+%s /content", alias),
		VSCodeURI:      fmt.Sprintf("vscode://vscode-remote/ssh-remote+%s/content", alias),
		KeyReady:       keyStatus.Ready,
		KeyPath:        keyStatus.ActivePath,
	}
}

// Ensure valid session usage check helper exported for handlers if needed.
func ValidateSession(name string) bool {
	_, err := colab.ParseSessionRef(name, config.DefaultSystemAccountID)
	return err == nil
}
