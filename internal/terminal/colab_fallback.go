package terminal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"jasna-studio/internal/colab"
	"jasna-studio/internal/nodes"
)

const execShellSentinelPrefix = "__JASNA_CWD__"

type jupyterTerminalCreateResp struct {
	Name string `json:"name"`
}

func (b *Bridge) handleColabSSHFallback(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nk nodes.NodeKey,
	tabID, workDir string,
	cols, rows int,
	writeWSText func(string),
	writeWSBinary func([]byte),
	sendStatus func(string),
	sendErr func(string),
) {
	b.handleColabSSHFallbackWithSpec(ctx, cancel, ws, nk, tabID, workDir, cols, rows, terminalLaunchSpec{}, writeWSText, writeWSBinary, sendStatus, sendErr)
}

func (b *Bridge) handleColabSSHFallbackWithSpec(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nk nodes.NodeKey,
	tabID, workDir string,
	cols, rows int,
	spec terminalLaunchSpec,
	writeWSText func(string),
	writeWSBinary func([]byte),
	sendStatus func(string),
	sendErr func(string),
) {
	if b.tryColabJupyterTerminalWithSpec(ctx, cancel, ws, nk, tabID, workDir, cols, rows, spec, writeWSText, writeWSBinary, sendStatus) {
		return
	}
	if strings.EqualFold(strings.TrimSpace(spec.Mode), "rclone_config") {
		sendErr("当前 Colab 实例无法开启原生 PTY 终端，无法运行交互式 rclone config；请改用「图形化配置」或「高级 INI」完成配置。")
		_ = ws.Close(websocket.StatusNormalClosure, "interactive pty unavailable")
		return
	}
	b.runColabExecFallbackTerminalWithRoot(ctx, cancel, ws, nk, tabID, workDir, spec.JasnaRoot, cols, rows, writeWSText, writeWSBinary, sendStatus, sendErr)
}

func (b *Bridge) buildProxyHTTPClients(accountID, targetURL string, timeout time.Duration) (reqClient *http.Client, wsClient *http.Client) {
	if u, err := url.Parse(strings.TrimSpace(targetURL)); err == nil {
		host := strings.ToLower(u.Hostname())
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			tr := &http.Transport{}
			return &http.Client{Transport: tr, Timeout: timeout}, &http.Client{Transport: tr, Timeout: 0}
		}
	}
	if b.store != nil {
		if c, err := b.store.BuildHTTPClientForAccount(accountID, timeout); err == nil && c != nil {
			wsCopy := &http.Client{
				Transport: c.Transport,
				Timeout:   0,
			}
			return c, wsCopy
		}
	}
	return &http.Client{Timeout: timeout}, &http.Client{Timeout: 0}
}

func buildJupyterTerminalWSURL(proxyURL, termName, token string) (string, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(proxyURL), "/"))
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("invalid proxy URL")
	}
	scheme := "wss"
	if strings.EqualFold(parsed.Scheme, "http") {
		scheme = "ws"
	}
	basePath := strings.TrimRight(parsed.Path, "/")
	q := url.Values{}
	q.Set("colab-runtime-proxy-token", token)
	u := url.URL{
		Scheme:   scheme,
		Host:     parsed.Host,
		Path:     basePath + "/terminals/websocket/" + url.PathEscape(termName),
		RawQuery: q.Encode(),
	}
	return u.String(), nil
}

// tryColabJupyterTerminal attempts Layer-1 fallback via Jupyter Server's native /api/terminals PTY WebSocket.
// Returns true if the Jupyter PTY session connected and ran to completion (caller should return).
func (b *Bridge) tryColabJupyterTerminalWithSpec(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nk nodes.NodeKey,
	tabID, workDir string,
	cols, rows int,
	spec terminalLaunchSpec,
	writeWSText func(string),
	writeWSBinary func([]byte),
	sendStatus func(string),
) bool {
	if b.store == nil {
		return false
	}
	proxyURL, token, ok := colab.GetLocalSessionProxy(b.store.ResolveAccountSessionFilePath(nk.AccountID), nk.ID)
	if !ok {
		return false
	}
	return b.tryColabJupyterTerminalWithProxySpec(ctx, cancel, ws, nk, proxyURL, token, tabID, workDir, cols, rows, spec, writeWSText, writeWSBinary, sendStatus)
}

func (b *Bridge) tryColabJupyterTerminalWithProxy(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nk nodes.NodeKey,
	proxyURL, token, tabID, workDir string,
	cols, rows int,
	writeWSText func(string),
	writeWSBinary func([]byte),
	sendStatus func(string),
) bool {
	return b.tryColabJupyterTerminalWithProxySpec(ctx, cancel, ws, nk, proxyURL, token, tabID, workDir, cols, rows, terminalLaunchSpec{}, writeWSText, writeWSBinary, sendStatus)
}

func (b *Bridge) tryColabJupyterTerminalWithProxySpec(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nk nodes.NodeKey,
	proxyURL, token, tabID, workDir string,
	cols, rows int,
	spec terminalLaunchSpec,
	writeWSText func(string),
	writeWSBinary func([]byte),
	sendStatus func(string),
) bool {
	reqClient, wsClient := b.buildProxyHTTPClients(nk.AccountID, proxyURL, 6*time.Second)

	base := strings.TrimRight(strings.TrimSpace(proxyURL), "/")
	createURL := fmt.Sprintf("%s/api/terminals?colab-runtime-proxy-token=%s", base, url.QueryEscape(token))
	createReq, err := http.NewRequestWithContext(ctx, http.MethodPost, createURL, bytes.NewReader([]byte("{}")))
	if err != nil {
		return false
	}
	createReq.Header.Set("Content-Type", "application/json")
	createReq.Header.Set("X-Colab-Runtime-Proxy-Token", token)
	createReq.Header.Set("X-Colab-Client-Agent", "colab-cli")

	resp, err := reqClient.Do(createReq)
	if err != nil {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return false
	}

	var created jupyterTerminalCreateResp
	if err := json.Unmarshal(body, &created); err != nil || strings.TrimSpace(created.Name) == "" {
		return false
	}

	wsURL, err := buildJupyterTerminalWSURL(proxyURL, created.Name, token)
	if err != nil {
		return false
	}

	hdr := http.Header{}
	hdr.Set("X-Colab-Runtime-Proxy-Token", token)
	hdr.Set("X-Colab-Client-Agent", "colab-cli")

	dialCtx, dialCancel := context.WithTimeout(ctx, 8*time.Second)
	termWS, _, dialErr := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: wsClient,
		HTTPHeader: hdr,
	})
	dialCancel()
	if dialErr != nil {
		return false
	}
	defer termWS.CloseNow()

	var termWriteMu sync.Mutex
	sendTermFrame := func(frame []any) error {
		payload, mErr := json.Marshal(frame)
		if mErr != nil {
			return mErr
		}
		termWriteMu.Lock()
		defer termWriteMu.Unlock()
		wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
		defer wCancel()
		return termWS.Write(wCtx, websocket.MessageText, payload)
	}

	persistName, startCmd := buildTerminalStartCommand(tabID, workDir, cols, rows, true, spec)
	writeWSText(fmt.Sprintf(
		"\r\n\x1b[36m[jasna-studio]\x1b[0m 该 Colab 实例未授权 /colab/ssh (HTTP 403)，已自动切换至 Jupyter 原生 PTY 终端 [会话: %s]\r\n",
		persistName,
	))

	_ = sendTermFrame([]any{"set_size", rows, cols})
	_ = sendTermFrame([]any{"stdin", startCmd + "\r"})

	termDone := make(chan struct{})
	go func() {
		defer close(termDone)
		defer cancel()
		for {
			_, raw, readErr := termWS.Read(ctx)
			if readErr != nil {
				return
			}
			var frame []json.RawMessage
			if json.Unmarshal(raw, &frame) != nil || len(frame) == 0 {
				continue
			}
			var kind string
			if json.Unmarshal(frame[0], &kind) != nil {
				continue
			}
			switch kind {
			case "stdout":
				if len(frame) > 1 {
					var text string
					if json.Unmarshal(frame[1], &text) == nil && text != "" {
						writeWSBinary([]byte(text))
					}
				}
			case "disconnect":
				return
			}
		}
	}()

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
							_ = sendTermFrame([]any{"set_size", ctrl.Rows, ctrl.Cols})
						}
						continue
					case "input":
						if ctrl.Data != "" && sendTermFrame([]any{"stdin", ctrl.Data}) != nil {
							return
						}
						continue
					case "ping":
						continue
					}
				}
			}
			if len(payload) > 0 {
				if sendTermFrame([]any{"stdin", string(payload)}) != nil {
					return
				}
			}
		}
	}()

	select {
	case <-ctx.Done():
		_ = termWS.Close(websocket.StatusNormalClosure, "client closed")
		<-termDone
	case <-termDone:
		sendStatus("Jupyter 终端会话已关闭。")
		cancel()
	}
	_ = ws.Close(websocket.StatusNormalClosure, "session ended")
	return true
}

func buildExecShellScript(cwd, command string) string {
	return buildExecShellScriptWithRoot(cwd, command, "")
}

func buildExecShellScriptWithRoot(cwd, command, jasnaRoot string) string {
	b64Cwd := base64.StdEncoding.EncodeToString([]byte(cwd))
	b64Cmd := base64.StdEncoding.EncodeToString([]byte(command))
	b64Root := base64.StdEncoding.EncodeToString([]byte(strings.TrimSpace(jasnaRoot)))
	return fmt.Sprintf(`import base64, os, shutil, subprocess, sys
_cwd = os.path.expanduser(base64.b64decode(%q).decode("utf-8", "replace") or "/content")
if not os.path.isdir(_cwd):
    _cwd = "/content"
_cmd = base64.b64decode(%q).decode("utf-8", "replace")
_raw_root = base64.b64decode(%q).decode("utf-8", "replace").strip() or "~/jasna-pipeline"
_root = os.path.expanduser(_raw_root)
_cfg = os.path.expanduser(os.environ.get("JASNA_ONLINE_CONFIG_DIR") or "~/.jasna-studio/config-online")
try:
    os.makedirs(_cfg, mode=0o700, exist_ok=True)
    os.chmod(_cfg, 0o700)
except Exception:
    pass
_has_cfg = os.path.isdir(_cfg) and any(True for _, _, _fs in os.walk(_cfg) if _fs)
if not _has_cfg:
    for _cand in (os.path.join(_root, "config-online"), os.path.expanduser("~/jasna-pipeline/config-online")):
        if os.path.isdir(_cand) and any(True for _, _, _fs in os.walk(_cand) if _fs):
            try:
                shutil.copytree(_cand, _cfg, dirs_exist_ok=True)
                break
            except Exception:
                pass
_env = os.environ.copy()
_env["XDG_CONFIG_HOME"] = _cfg
_env["JASNA_ROOT"] = _root
_env["PATH"] = os.path.join(_root, "bin") + ":" + os.path.join(_root, "current") + ":" + _env.get("PATH", "")
_wrap = _cmd + "\n__rc=$?\n_p=\"$(pwd -P 2>/dev/null || pwd)\"\nprintf '\\n%s%%s__%%d__\\n' \"$(printf '%%s' \"$_p\" | base64 -w0 2>/dev/null || printf '%%s' \"$_p\" | base64 | tr -d '\\n')\" \"$__rc\"\nexit $__rc\n"
_proc = subprocess.run(["bash", "-lc", _wrap], cwd=_cwd, env=_env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
if _proc.stdout:
    sys.stdout.write(_proc.stdout.decode("utf-8", "replace"))
`, b64Cwd, b64Cmd, b64Root, execShellSentinelPrefix)
}

func parseExecShellOutput(raw, fallbackCwd string) (output, nextCwd string, exitCode int) {
	nextCwd = fallbackCwd
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, execShellSentinelPrefix) && strings.HasSuffix(trimmed, "__") {
			inner := strings.TrimSuffix(strings.TrimPrefix(trimmed, execShellSentinelPrefix), "__")
			parts := strings.Split(inner, "__")
			if len(parts) == 2 {
				if decoded, err := base64.StdEncoding.DecodeString(parts[0]); err == nil && len(decoded) > 0 {
					nextCwd = string(decoded)
				}
				var rc int
				if _, err := fmt.Sscanf(parts[1], "%d", &rc); err == nil {
					exitCode = rc
				}
				continue
			}
		}
		kept = append(kept, line)
	}
	output = strings.TrimRight(strings.Join(kept, "\n"), "\n")
	return output, nextCwd, exitCode
}

func (b *Bridge) runExecShellCommand(ctx context.Context, accountID, sessionName, cwd, command string) (output, nextCwd string, exitCode int, err error) {
	return b.runExecShellCommandWithRoot(ctx, accountID, sessionName, cwd, command, "")
}

func (b *Bridge) runExecShellCommandWithRoot(ctx context.Context, accountID, sessionName, cwd, command, jasnaRoot string) (output, nextCwd string, exitCode int, err error) {
	script := buildExecShellScriptWithRoot(cwd, command, jasnaRoot)
	execCtx, execCancel := context.WithTimeout(ctx, 125*time.Second)
	defer execCancel()

	res, runErr := b.runner.Run(
		execCtx,
		colab.RunOptions{AccountID: accountID, Stdin: strings.NewReader(script)},
		"exec", "-s", sessionName, "--timeout", "120",
	)
	out, newCwd, rc := parseExecShellOutput(res.Stdout, cwd)
	if runErr != nil {
		detail := strings.TrimSpace(out)
		if detail == "" {
			detail = strings.TrimSpace(res.Stderr)
		}
		if detail == "" {
			detail = runErr.Error()
		}
		return detail, newCwd, rc, runErr
	}
	return out, newCwd, rc, nil
}

// runColabExecFallbackTerminal provides Layer-2 fallback over `colab exec` when both
// `/colab/ssh` (403/404) and Jupyter `/api/terminals` are unavailable on the runtime.
func (b *Bridge) runColabExecFallbackTerminal(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nk nodes.NodeKey,
	tabID, workDir string,
	cols, rows int,
	writeWSText func(string),
	writeWSBinary func([]byte),
	sendStatus func(string),
	sendErr func(string),
) {
	b.runColabExecFallbackTerminalWithRoot(ctx, cancel, ws, nk, tabID, workDir, "", cols, rows, writeWSText, writeWSBinary, sendStatus, sendErr)
}

func (b *Bridge) runColabExecFallbackTerminalWithRoot(
	ctx context.Context,
	cancel context.CancelFunc,
	ws *websocket.Conn,
	nk nodes.NodeKey,
	tabID, workDir, jasnaRoot string,
	_ int, _ int,
	writeWSText func(string),
	_ func([]byte),
	sendStatus func(string),
	sendErr func(string),
) {
	cwd := strings.TrimSpace(workDir)
	if cwd == "" {
		cwd = "/content"
	}

	writeWSText(fmt.Sprintf(
		"\r\n\x1b[36m[jasna-studio]\x1b[0m 当前 Colab 实例未开放 SSH 与 PTY 通道 (HTTP 403)，已自动切换为 \x1b[33mcolab exec 兼容终端模式\x1b[0m\r\n"+
			"\x1b[90m说明: 支持常规 Shell 命令、目录切换(cd)、历史回溯(↑/↓) 与 Ctrl+C 中断；vim/htop 等全屏交互程序需支持 SSH 的实例。\x1b[0m\r\n",
	))

	// For background task/download tabs, fetch a snapshot of the tmux pane immediately.
	isTaskTab := strings.HasPrefix(tabID, "jasna_") || strings.HasPrefix(tabID, "dl_")
	if isTaskTab {
		persistName := "cw_" + sanitizeTabID(tabID)
		snapCmd := fmt.Sprintf("tmux capture-pane -p -S -60 -t %q 2>/dev/null || echo '[提示] 后台会话 %s 尚未启动或已结束'", "="+persistName, persistName)
		if snapOut, _, _, err := b.runExecShellCommandWithRoot(ctx, nk.AccountID, nk.ID, cwd, snapCmd, jasnaRoot); err == nil && strings.TrimSpace(snapOut) != "" {
			writeWSText("\x1b[90m--- 后台任务终端快照 (" + persistName + ") ---\x1b[0m\r\n")
			writeWSText(strings.ReplaceAll(snapOut, "\n", "\r\n") + "\r\n")
			writeWSText("\x1b[90m--- 快照结束 (可继续输入命令检查进度) ---\x1b[0m\r\n")
		}
	}

	var (
		stateMu       sync.Mutex
		lineBuf       []rune
		history       []string
		histIdx       int
		running       bool
		runningCancel context.CancelFunc
	)

	renderPrompt := func() {
		stateMu.Lock()
		curCwd := cwd
		curLine := string(lineBuf)
		stateMu.Unlock()
		writeWSText(fmt.Sprintf("\r\x1b[2K\x1b[32mcolab\x1b[0m:\x1b[34m%s\x1b[0m$ %s", curCwd, curLine))
	}

	writeWSText(fmt.Sprintf("\r\n\x1b[32mcolab\x1b[0m:\x1b[34m%s\x1b[0m$ ", cwd))

	executeCommand := func(rawCmd string) {
		trimmed := strings.TrimSpace(rawCmd)
		if trimmed == "" {
			writeWSText("\r\n")
			renderPrompt()
			return
		}
		if trimmed == "clear" {
			writeWSText("\x1b[2J\x1b[H")
			renderPrompt()
			return
		}
		if trimmed == "exit" || trimmed == "logout" {
			sendStatus("已退出兼容终端。")
			cancel()
			return
		}

		stateMu.Lock()
		if len(history) == 0 || history[len(history)-1] != trimmed {
			history = append(history, trimmed)
		}
		histIdx = len(history)
		running = true
		cmdCtx, cmdCancel := context.WithCancel(ctx)
		runningCancel = cmdCancel
		curCwd := cwd
		stateMu.Unlock()

		writeWSText("\r\n")
		go func() {
			out, nextCwd, _, execErr := b.runExecShellCommandWithRoot(cmdCtx, nk.AccountID, nk.ID, curCwd, trimmed, jasnaRoot)
			wasCancelled := cmdCtx.Err() != nil
			cmdCancel()

			stateMu.Lock()
			running = false
			runningCancel = nil
			if nextCwd != "" {
				cwd = nextCwd
			}
			stateMu.Unlock()

			if wasCancelled && ctx.Err() == nil {
				writeWSText("^C\r\n")
			} else if out != "" {
				writeWSText(strings.ReplaceAll(out, "\n", "\r\n") + "\r\n")
			} else if execErr != nil {
				sendErr(execErr.Error())
			}

			if ctx.Err() == nil {
				renderPrompt()
			}
		}()
	}

	var escState int // 0=normal, 1=seen ESC, 2=seen ESC+[
	handleRawInput := func(raw string) {
		for _, r := range raw {
			if escState == 1 {
				if r == '[' {
					escState = 2
				} else {
					escState = 0
				}
				continue
			}
			if escState == 2 {
				escState = 0
				stateMu.Lock()
				isRunning := running
				if !isRunning {
					switch r {
					case 'A': // Up arrow
						if histIdx > 0 {
							histIdx--
							lineBuf = []rune(history[histIdx])
						}
					case 'B': // Down arrow
						if histIdx < len(history)-1 {
							histIdx++
							lineBuf = []rune(history[histIdx])
						} else {
							histIdx = len(history)
							lineBuf = nil
						}
					}
				}
				stateMu.Unlock()
				if !isRunning && (r == 'A' || r == 'B') {
					renderPrompt()
				}
				continue
			}

			switch r {
			case '\x1b':
				escState = 1
			case '\x03': // Ctrl+C
				stateMu.Lock()
				c := runningCancel
				wasRunning := running
				if !wasRunning {
					lineBuf = nil
				}
				stateMu.Unlock()
				if wasRunning && c != nil {
					c()
				} else {
					writeWSText("^C\r\n")
					renderPrompt()
				}
			case '\x04': // Ctrl+D
				stateMu.Lock()
				empty := len(lineBuf) == 0 && !running
				stateMu.Unlock()
				if empty {
					sendStatus("已退出兼容终端。")
					cancel()
					return
				}
			case '\x0c': // Ctrl+L
				stateMu.Lock()
				isRunning := running
				stateMu.Unlock()
				if !isRunning {
					writeWSText("\x1b[2J\x1b[H")
					renderPrompt()
				}
			case '\r', '\n':
				stateMu.Lock()
				isRunning := running
				var cmdToRun string
				if !isRunning {
					cmdToRun = string(lineBuf)
					lineBuf = nil
				}
				stateMu.Unlock()
				if !isRunning {
					executeCommand(cmdToRun)
				}
			case '\x7f', '\b': // Backspace
				stateMu.Lock()
				if !running && len(lineBuf) > 0 {
					lineBuf = lineBuf[:len(lineBuf)-1]
					stateMu.Unlock()
					renderPrompt()
				} else {
					stateMu.Unlock()
				}
			default:
				if r >= 32 && r != utf8.RuneError {
					stateMu.Lock()
					if !running {
						lineBuf = append(lineBuf, r)
						stateMu.Unlock()
						writeWSText(string(r))
					} else {
						stateMu.Unlock()
					}
				}
			}
		}
	}

	for {
		msgType, payload, readErr := ws.Read(ctx)
		if readErr != nil {
			break
		}
		if msgType == websocket.MessageText && len(payload) > 0 && payload[0] == '{' {
			var ctrl wsControlMsg
			if json.Unmarshal(payload, &ctrl) == nil && ctrl.Type != "" {
				switch ctrl.Type {
				case "input":
					if ctrl.Data != "" {
						handleRawInput(ctrl.Data)
					}
				case "resize", "ping":
				}
				continue
			}
		}
		if len(payload) > 0 {
			handleRawInput(string(payload))
		}
	}

	stateMu.Lock()
	if runningCancel != nil {
		runningCancel()
	}
	stateMu.Unlock()
	_ = ws.Close(websocket.StatusNormalClosure, "session ended")
}
