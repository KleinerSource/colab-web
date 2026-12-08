package terminal

import (
	"fmt"
	"runtime"
	"strings"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
)

// SSHConfigBundle provides ready-to-paste SSH configuration & IDE commands for a compute node.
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
	if nk, err := nodes.ParseNodeKey(rawSession); err == nil {
		switch nk.Provider {
		case nodes.ProviderLocal:
			ln := store.GetLocalNode()
			workDir := ln.WorkDir
			if workDir == "" {
				workDir = config.DefaultNonColabWorkDir
			}
			return SSHConfigBundle{
				Session:        nk.Raw,
				AccountID:      "local",
				AccountName:    "本机",
				HostAlias:      "localhost",
				SSHConfigText:  "# 本机 GPU 节点直接通过本地 PTY / 本地文件系统运行，无需配置 SSH。",
				CLIInteractive: fmt.Sprintf("cd %s", workDir),
				VSCodeCommand:  fmt.Sprintf("code %s", workDir),
				KeyReady:       true,
			}
		case nodes.ProviderSSH:
			node, ok := store.GetSSHNode(nk.ID)
			alias := "jasna-" + nk.ID
			host := "<host>"
			port := 22
			user := "root"
			workDir := config.DefaultNonColabWorkDir
			keyPath := ""
			if ok {
				host = node.Host
				if node.Port > 0 {
					port = node.Port
				}
				if node.User != "" {
					user = node.User
				}
				if node.WorkDir != "" {
					workDir = node.WorkDir
				}
				if node.AuthType == config.SSHAuthKeyFile && node.KeyPath != "" {
					keyPath = config.ExpandPath(node.KeyPath)
				} else if node.AuthType == config.SSHAuthManagedKey {
					keyPath = store.InspectSSHKeys().ActivePath
				}
			}
			idLine := ""
			if keyPath != "" {
				idLine = fmt.Sprintf("    IdentityFile %s\n", keyPath)
			}
			snippet := strings.TrimSpace(fmt.Sprintf(`Host %s
    HostName %s
    Port %d
    User %s
%s    ServerAliveInterval 30
`, alias, host, port, user, idLine))
			cliCmd := fmt.Sprintf("ssh -p %d %s@%s", port, user, host)
			if keyPath != "" {
				cliCmd = fmt.Sprintf("ssh -i %q -p %d %s@%s", keyPath, port, user, host)
			}
			if ok && node.EffectiveSudoEnabled() {
				if keyPath != "" {
					cliCmd = fmt.Sprintf("ssh -t -i %q -p %d %s@%s 'sudo -i'", keyPath, port, user, host)
				} else {
					cliCmd = fmt.Sprintf("ssh -t -p %d %s@%s 'sudo -i'", port, user, host)
				}
			}
			return SSHConfigBundle{
				Session:        nk.Raw,
				AccountID:      "ssh",
				AccountName:    "私有服务器",
				HostAlias:      alias,
				SSHConfigText:  snippet,
				CLIInteractive: cliCmd,
				VSCodeCommand:  fmt.Sprintf("code --remote ssh-remote+%s %s", alias, workDir),
				VSCodeURI:      fmt.Sprintf("vscode://vscode-remote/ssh-remote+%s%s", alias, workDir),
				KeyReady:       true,
				KeyPath:        keyPath,
			}
		}
	}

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
	_, err := nodes.ParseNodeKey(name)
	return err == nil
}
