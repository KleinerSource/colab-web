package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

// Bridge manages active browser-to-Colab SSH WebSocket terminal sessions over the shared tunnel pool.
type Bridge struct {
	runner colab.Runner
	store  *config.Store
	pool   *sshpool.Pool
}

// NewBridge creates a terminal Bridge sharing the per-device single-tunnel SSH pool.
func NewBridge(runner colab.Runner, store *config.Store, pool *sshpool.Pool) *Bridge {
	if pool == nil {
		pool = sshpool.NewPool(runner, store)
	}
	return &Bridge{
		runner: runner,
		store:  store,
		pool:   pool,
	}
}

type wsControlMsg struct {
	Type string `json:"type"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
	Data string `json:"data,omitempty"`
}

var (
	tabIDRe            = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	safeRcloneRemoteRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

type terminalLaunchSpec struct {
	Mode      string // "" | "rclone_config"
	Action    string // "" | "config" | "reconnect"
	Remote    string
	JasnaRoot string
}

func sanitizeTabID(raw string) string {
	if tabIDRe.MatchString(raw) {
		return raw
	}
	return "main"
}

// buildPersistentShellCommand builds a remote shell bootstrap command that attaches
// to a per-tab tmux (or screen) session so running tasks survive SSH/WebSocket disconnects.
func buildPersistentShellCommand(rawTabID string, cols, rows int) (string, string) {
	return buildPersistentShellCommandForDirAndRoot(rawTabID, "/content", "", cols, rows, true)
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func buildJasnaRootShellInit(jasnaRoot string) string {
	trimmedRoot := strings.TrimSpace(jasnaRoot)
	switch {
	case trimmedRoot == "" || trimmedRoot == "~":
		return `JASNA_ROOT="$HOME/jasna-pipeline"; `
	case strings.HasPrefix(trimmedRoot, "~/"):
		sub := strings.TrimSuffix(strings.TrimPrefix(trimmedRoot, "~/"), "/")
		if sub == "" {
			return `JASNA_ROOT="$HOME"; `
		}
		return fmt.Sprintf(`JASNA_ROOT="$HOME/"%s; `, shellSingleQuote(sub))
	default:
		cleanRoot := strings.TrimRight(trimmedRoot, "/")
		if cleanRoot == "" {
			cleanRoot = "/"
		}
		return fmt.Sprintf(`JASNA_ROOT=%s; `, shellSingleQuote(cleanRoot))
	}
}

func buildJasnaEnvShellInit(jasnaRoot string) string {
	rootInit := buildJasnaRootShellInit(jasnaRoot)
	return rootInit +
		`JASNA_ONLINE_CFG="${JASNA_ONLINE_CONFIG_DIR:-$HOME/.jasna-studio/config-online}"; ` +
		`mkdir -p "$JASNA_ONLINE_CFG" 2>/dev/null || true; ` +
		`chmod 700 "$JASNA_ONLINE_CFG" 2>/dev/null || true; ` +
		`if [ -z "$(ls -A "$JASNA_ONLINE_CFG" 2>/dev/null)" ]; then ` +
		`if [ -d "$JASNA_ROOT/config-online" ] && [ -n "$(ls -A "$JASNA_ROOT/config-online" 2>/dev/null)" ]; then ` +
		`cp -a "$JASNA_ROOT/config-online/." "$JASNA_ONLINE_CFG/" 2>/dev/null || true; ` +
		`elif [ -d "$HOME/jasna-pipeline/config-online" ] && [ -n "$(ls -A "$HOME/jasna-pipeline/config-online" 2>/dev/null)" ]; then ` +
		`cp -a "$HOME/jasna-pipeline/config-online/." "$JASNA_ONLINE_CFG/" 2>/dev/null || true; ` +
		`fi; ` +
		`fi; ` +
		`export JASNA_ROOT; ` +
		`export XDG_CONFIG_HOME="$JASNA_ONLINE_CFG"; ` +
		`export PATH="$JASNA_ROOT/bin:$JASNA_ROOT/current:$HOME/.local/bin:/usr/local/bin:$PATH"; `
}

const tmuxConfigureSessionSnippet = `tmux set-option -t "=$S" status off >/dev/null 2>&1 || true; ` +
	`tmux set-option -t "=$S" history-limit 50000 >/dev/null 2>&1 || true; ` +
	`tmux set-option -t "=$S" mouse on >/dev/null 2>&1 || true; ` +
	`tmux set-option -s set-clipboard on >/dev/null 2>&1 || true; ` +
	`tmux set-environment -t "=$S" XDG_CONFIG_HOME "$XDG_CONFIG_HOME" >/dev/null 2>&1 || true; ` +
	`tmux set-environment -t "=$S" JASNA_ROOT "$JASNA_ROOT" >/dev/null 2>&1 || true; ` +
	`tmux show-options -s terminal-features 2>/dev/null | grep -Fq 'xterm*:clipboard' || tmux set-option -s -a terminal-features ',xterm*:clipboard' >/dev/null 2>&1 || true; `

func buildPersistentShellCommandForDir(rawTabID, workDir string, cols, rows int, autoInstallTmux bool) (string, string) {
	return buildPersistentShellCommandForDirAndRoot(rawTabID, workDir, "", cols, rows, autoInstallTmux)
}

func buildPersistentShellCommandForDirAndRoot(rawTabID, workDir, jasnaRoot string, cols, rows int, autoInstallTmux bool) (string, string) {
	tabID := sanitizeTabID(rawTabID)
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 32
	}
	persistName := "cw_" + tabID
	isTaskTab := strings.HasPrefix(tabID, "jasna_") || strings.HasPrefix(tabID, "dl_")
	jasnaEnvInit := buildJasnaEnvShellInit(jasnaRoot)

	workDir = strings.TrimSpace(workDir)
	var workDirInit string
	switch {
	case workDir == "" || workDir == "~":
		workDirInit = `WORKDIR="$HOME"; `
	case strings.HasPrefix(workDir, "~/"):
		sub := strings.TrimPrefix(workDir, "~/")
		workDirInit = fmt.Sprintf(`WORKDIR="$HOME/"%s; mkdir -p "$WORKDIR" 2>/dev/null || true; [ -d "$WORKDIR" ] || WORKDIR="$HOME"; `, shellSingleQuote(sub))
	default:
		workDirInit = fmt.Sprintf(`WORKDIR=%s; mkdir -p "$WORKDIR" 2>/dev/null || true; [ -d "$WORKDIR" ] || WORKDIR="$HOME"; `, shellSingleQuote(workDir))
	}

	var cmd string
	if isTaskTab {
		// Never resurrect an idle bash tmux session with a task/deploy/download prefix once it finished,
		// otherwise dead task sessions look like active background jobs and block worker upgrades.
		cmd = fmt.Sprintf(
			`%s%scd "$WORKDIR" 2>/dev/null || true; `+
				`S=%q; `+
				`if command -v tmux >/dev/null 2>&1 && tmux has-session -t "=$S" 2>/dev/null; then `+
				`%s`+
				`exec tmux attach-session -d -t "=$S"; `+
				`else `+
				`printf '\033[36m[jasna-studio]\033[0m 后台任务会话 %%s 已结束，已切换到临时交互 Shell。\r\n' "$S"; `+
				`trap '' HUP; shopt -u huponexit 2>/dev/null || true; exec ${SHELL:-/bin/bash} -l; `+
				`fi`,
			jasnaEnvInit, workDirInit, persistName, tmuxConfigureSessionSnippet,
		)
	} else {
		tmuxInstallSnippet := ""
		if autoInstallTmux {
			tmuxInstallSnippet = `if ! command -v tmux >/dev/null 2>&1 && ! command -v screen >/dev/null 2>&1; then ` +
				`if [ "$(id -u)" -eq 0 ] && command -v apt-get >/dev/null 2>&1; then ` +
				`printf '\033[36m[jasna-studio]\033[0m 首次连接，正在安装 tmux 以支持断线任务保活...\r\n'; ` +
				`DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux >/dev/null 2>&1 || true; ` +
				`elif command -v sudo >/dev/null 2>&1 && sudo -n true >/dev/null 2>&1 && command -v apt-get >/dev/null 2>&1; then ` +
				`printf '\033[36m[jasna-studio]\033[0m 首次连接，正在通过 sudo 安装 tmux...\r\n'; ` +
				`sudo -n DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 && sudo -n DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux >/dev/null 2>&1 || true; ` +
				`fi; ` +
				`fi; `
		}
		shellCmd := `env XDG_CONFIG_HOME="$XDG_CONFIG_HOME" JASNA_ROOT="$JASNA_ROOT" PATH="$PATH" "${SHELL:-/bin/bash}" -l`
		cmd = fmt.Sprintf(
			`%s%scd "$WORKDIR" 2>/dev/null || true; `+
				`S=%q; `+
				`%s`+
				`if command -v tmux >/dev/null 2>&1; then `+
				`if ! tmux has-session -t "=$S" 2>/dev/null; then `+
				`tmux start-server \; set-option -g history-limit 50000 \; new-session -d -s "$S" -x %d -y %d -c "$WORKDIR" %q 2>/dev/null || tmux new-session -d -s "$S" -x %d -y %d -c "$WORKDIR" %q; `+
				`fi; `+
				`%s`+
				`exec tmux attach-session -d -t "=$S"; `+
				`elif command -v screen >/dev/null 2>&1; then `+
				`exec screen -D -R "$S"; `+
				`else `+
				`trap '' HUP; shopt -u huponexit 2>/dev/null || true; exec ${SHELL:-/bin/bash} -l; `+
				`fi`,
			jasnaEnvInit, workDirInit, persistName, tmuxInstallSnippet, cols, rows, shellCmd, cols, rows, shellCmd, tmuxConfigureSessionSnippet,
		)
	}
	return persistName, cmd
}

func buildRcloneInteractiveCommand(jasnaRoot, action, remote string) (string, string) {
	rootInit := buildJasnaRootShellInit(jasnaRoot)

	cleanRemote := strings.TrimSuffix(strings.TrimSpace(remote), ":")
	if !safeRcloneRemoteRe.MatchString(cleanRemote) {
		cleanRemote = ""
	}
	label := "rclone-config"
	rcloneCmd := "rclone config"
	if strings.EqualFold(strings.TrimSpace(action), "reconnect") && cleanRemote != "" {
		label = "rclone-reconnect:" + cleanRemote
		rcloneCmd = "rclone config reconnect " + shellSingleQuote(cleanRemote+":")
	}

	cmd := fmt.Sprintf(
		`%s`+
			`export PATH="$JASNA_ROOT/bin:$HOME/.local/bin:/usr/local/bin:$PATH"; `+
			`export RCLONE_CONFIG="$JASNA_ROOT/config/rclone/rclone.conf"; `+
			`mkdir -p "$JASNA_ROOT/config/rclone" 2>/dev/null || true; `+
			`chmod 700 "$JASNA_ROOT/config/rclone" 2>/dev/null || true; `+
			`if [ ! -s "$RCLONE_CONFIG" ] && [ -s "$HOME/.config/rclone/rclone.conf" ]; then cp "$HOME/.config/rclone/rclone.conf" "$RCLONE_CONFIG" 2>/dev/null && chmod 600 "$RCLONE_CONFIG" 2>/dev/null || true; fi; `+
			`if ! command -v rclone >/dev/null 2>&1; then printf '\r\n\033[31m[jasna-studio] 未检测到 rclone 可执行文件，请先点击「一键部署」或重新打开交互式配置安装 rclone。\033[0m\r\n'; exit 1; fi; `+
			`printf '\r\n\033[36m[jasna-studio] 正在启动交互式 rclone 配置向导\033[0m\r\n'; `+
			`printf '\033[90m配置文件: %%s\033[0m\r\n' "$RCLONE_CONFIG"; `+
			`printf '\033[33m提示: 无桌面环境配置 OAuth 网盘时，遇到 "Use web browser..." 请选 n，在本机执行 rclone authorize 后粘贴 Token。\033[0m\r\n\r\n'; `+
			`%s; `+
			`__rc=$?; `+
			`printf '\r\n\033[32m[jasna-studio] rclone 配置向导已退出 (code=%%d)，系统正在自动同步远端列表。\033[0m\r\n' "$__rc"; `+
			`exit "$__rc"`,
		rootInit,
		rcloneCmd,
	)
	return label, cmd
}

func buildTerminalStartCommand(tabID, workDir string, cols, rows int, autoInstallTmux bool, spec terminalLaunchSpec) (string, string) {
	if strings.EqualFold(strings.TrimSpace(spec.Mode), "rclone_config") {
		return buildRcloneInteractiveCommand(spec.JasnaRoot, spec.Action, spec.Remote)
	}
	return buildPersistentShellCommandForDirAndRoot(tabID, workDir, spec.JasnaRoot, cols, rows, autoInstallTmux)
}

// HandleWS upgrades to WebSocket and bridges xterm.js <-> local PTY or SSH multiplexed channel.
func (b *Bridge) HandleWS(w http.ResponseWriter, r *http.Request, sessionName string) {
	nk, nkErr := nodes.ParseNodeKey(sessionName)
	if nkErr != nil {
		http.Error(w, "无效的节点或会话名称", http.StatusBadRequest)
		return
	}
	sessionKey := nk.Raw

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Protected by optional server auth middleware & host checks
	})
	if err != nil {
		slog.Warn("terminal websocket accept failed", "session", sessionName, "err", err)
		return
	}
	defer ws.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	var writeMu sync.Mutex
	writeWSText := func(text string) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.Write(ctx, websocket.MessageText, []byte(text))
	}
	writeWSBinary := func(data []byte) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = ws.Write(ctx, websocket.MessageBinary, data)
	}
	sendStatus := func(msg string) {
		writeWSText("\r\n\x1b[36m[jasna-studio]\x1b[0m " + msg + "\r\n")
	}
	sendErr := func(msg string) {
		writeWSText("\r\n\x1b[31m[错误]\x1b[0m " + msg + "\r\n")
	}

	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 32
	}
	autoKey := r.URL.Query().Get("autoKey") == "1"
	tabID := r.URL.Query().Get("tab")
	launchMode := strings.TrimSpace(r.URL.Query().Get("mode"))
	launchAction := strings.TrimSpace(r.URL.Query().Get("action"))
	launchRemote := strings.TrimSuffix(strings.TrimSpace(r.URL.Query().Get("remote")), ":")

	workDir := "/content"
	jasnaRoot := ""
	bannerLabel := fmt.Sprintf("Colab VM (%s)", sessionName)
	sshSudoActive := false

	switch nk.Provider {
	case nodes.ProviderLocal:
		ln := b.store.GetLocalNode()
		if !ln.Enabled {
			sendErr("本机 GPU 节点未启用，请先在「算力节点」或「系统设置」中启用。")
			_ = ws.Close(websocket.StatusNormalClosure, "local node disabled")
			return
		}
		localWorkDir := ln.WorkDir
		if localWorkDir == "" {
			localWorkDir = config.DefaultNonColabWorkDir
		}
		if b.store != nil {
			jasnaRoot = b.store.ResolveLocalNodeJasnaConfig().JasnaRoot
		}
		spec := terminalLaunchSpec{
			Mode:      launchMode,
			Action:    launchAction,
			Remote:    launchRemote,
			JasnaRoot: jasnaRoot,
		}
		b.handleLocalWS(ctx, cancel, ws, ln.Name, localWorkDir, tabID, cols, rows, spec, writeWSText, writeWSBinary, sendStatus, sendErr)
		return

	case nodes.ProviderSSH:
		node, ok := b.store.GetSSHNode(nk.ID)
		if !ok || !node.Enabled {
			sendErr(fmt.Sprintf("私有服务器节点 '%s' 不存在或已停用。", sessionKey))
			_ = ws.Close(websocket.StatusNormalClosure, "ssh node unavailable")
			return
		}
		workDir = node.WorkDir
		if workDir == "" {
			workDir = config.DefaultNonColabWorkDir
		}
		if b.store != nil {
			jasnaRoot = b.store.ResolveSSHNodeJasnaConfig(nk.ID).JasnaRoot
		}
		if node.EffectiveSudoEnabled() {
			sshSudoActive = true
			bannerLabel = fmt.Sprintf("私有服务器 (%s · %s@%s -> root)", node.Name, node.User, node.Host)
		} else {
			bannerLabel = fmt.Sprintf("私有服务器 (%s · %s@%s)", node.Name, node.User, node.Host)
		}

	default:
		if !colab.HasLocalSession(b.store.ResolveAccountSessionFilePath(nk.AccountID), nk.ID) {
			sendErr(fmt.Sprintf("会话 '%s' 已不存在（可能因闲置被 Google Colab 服务端回收或已被停止）。为防止 colab ssh 自动创建默认 CPU 实例，已拦截本次连接；请先在“算力节点”中重新创建设备。", sessionKey))
			_ = ws.Close(websocket.StatusNormalClosure, "session not found")
			return
		}
		if b.store != nil {
			jasnaRoot = b.store.ResolveColabSessionJasnaConfig(nk.AccountID, sessionKey).JasnaRoot
		}
	}

	spec := terminalLaunchSpec{
		Mode:      launchMode,
		Action:    launchAction,
		Remote:    launchRemote,
		JasnaRoot: jasnaRoot,
	}

	var (
		lease   *sshpool.Lease
		session *ssh.Session
	)
	if nk.Provider == nodes.ProviderSSH {
		sendStatus(fmt.Sprintf("正在连接私有 SSH 节点 %s...", sessionKey))
		lease, session, err = b.pool.OpenTerminalSession(ctx, sessionKey, autoKey)
	} else {
		poolStatus := b.pool.Status(sessionKey)
		if poolStatus.Active {
			sendStatus(fmt.Sprintf("正在复用节点 %s 的共享 SSH 管道（当前已复用 %d 个通道）...", sessionKey, poolStatus.ActiveChannels))
		} else {
			sendStatus(fmt.Sprintf("正在建立节点 %s 共享 SSH 管道...", sessionKey))
		}
		lease, err = b.pool.Acquire(ctx, sessionKey, autoKey)
		if err == nil {
			session, err = lease.Client().NewSession()
			if err != nil {
				lease.Release()
				lease = nil
			}
		}
	}
	if err != nil {
		if lease != nil {
			lease.Release()
		}
		if nk.Provider != nodes.ProviderSSH && nk.Provider != nodes.ProviderLocal &&
			sshpool.IsColabSSHUnavailableError(err) && b.runner != nil {
			b.handleColabSSHFallbackWithSpec(ctx, cancel, ws, nk, tabID, workDir, cols, rows, spec, writeWSText, writeWSBinary, sendStatus, sendErr)
			return
		}
		sendErr(err.Error())
		_ = ws.Close(websocket.StatusNormalClosure, "ssh tunnel failed")
		return
	}
	defer lease.Release()
	defer session.Close()

	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		sendErr("申请 PTY 终端失败: " + err.Error())
		return
	}

	sshIn, err := session.StdinPipe()
	if err != nil {
		sendErr("打开 SSH 输入流失败: " + err.Error())
		return
	}
	sshOut, err := session.StdoutPipe()
	if err != nil {
		sendErr("打开 SSH 输出流失败: " + err.Error())
		return
	}
	sshErr, err := session.StderrPipe()
	if err != nil {
		sendErr("打开 SSH 错误流失败: " + err.Error())
		return
	}

	persistName, startCmd := buildTerminalStartCommand(tabID, workDir, cols, rows, true, spec)
	if sshSudoActive {
		startCmd = b.pool.WrapTerminalCommand(sessionKey, startCmd)
	}
	if err := session.Start(startCmd); err != nil {
		if shellErr := session.Shell(); shellErr != nil {
			sendErr("启动远程 Shell 失败: " + shellErr.Error())
			return
		}
	}

	if strings.EqualFold(spec.Mode, "rclone_config") {
		writeWSText(fmt.Sprintf("\x1b[32m已连接 %s [%s]\x1b[0m\r\n", bannerLabel, persistName))
	} else {
		// Send clear welcome banner noting disconnect-safe persistent session.
		writeWSText(fmt.Sprintf("\x1b[32m已连接 %s [断线保活会话: %s，断开连接不会停止正在运行的任务]\x1b[0m\r\n", bannerLabel, persistName))
	}

	var wg sync.WaitGroup
	pumpOutput := func(r io.Reader) {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, readErr := r.Read(buf)
			if n > 0 {
				writeWSBinary(buf[:n])
			}
			if readErr != nil {
				return
			}
		}
	}

	wg.Add(2)
	go pumpOutput(sshOut)
	go pumpOutput(sshErr)

	// Read browser WebSocket input -> SSH stdin or window resize.
	go func() {
		defer cancel()
		for {
			msgType, payload, readErr := ws.Read(ctx)
			if readErr != nil {
				return
			}
			if msgType == websocket.MessageText && len(payload) > 0 && payload[0] == '{' {
				var ctrl wsControlMsg
				if json.Unmarshal(payload, &ctrl) == nil && ctrl.Type != "" {
					switch ctrl.Type {
					case "resize":
						if ctrl.Cols > 0 && ctrl.Rows > 0 {
							_ = session.WindowChange(ctrl.Rows, ctrl.Cols)
						}
						continue
					case "input":
						if ctrl.Data != "" {
							_, _ = io.WriteString(sshIn, ctrl.Data)
						}
						continue
					case "ping":
						continue
					}
				}
			}
			if len(payload) > 0 {
				if _, wErr := sshIn.Write(payload); wErr != nil {
					return
				}
			}
		}
	}()

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- session.Wait()
	}()

	var exitMsg string
	select {
	case <-ctx.Done():
		_ = session.Close()
		wg.Wait()
	case waitErr := <-waitDone:
		wg.Wait()
		if waitErr != nil && !errors.Is(waitErr, io.EOF) {
			exitMsg = "远程终端已结束: " + waitErr.Error()
		} else {
			exitMsg = "远程终端会话已关闭。"
		}
		if exitMsg != "" {
			sendStatus(exitMsg)
		}
		cancel()
	}

	_ = ws.Close(websocket.StatusNormalClosure, "session ended")
}
