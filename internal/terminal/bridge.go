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

	"colab-web/internal/colab"
	"colab-web/internal/config"
	"colab-web/internal/sshpool"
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

var tabIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func sanitizeTabID(raw string) string {
	if tabIDRe.MatchString(raw) {
		return raw
	}
	return "main"
}

// buildPersistentShellCommand builds a remote shell bootstrap command that attaches
// to a per-tab tmux (or screen) session so running tasks survive SSH/WebSocket disconnects.
func buildPersistentShellCommand(rawTabID string, cols, rows int) (string, string) {
	tabID := sanitizeTabID(rawTabID)
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 32
	}
	persistName := "cw_" + tabID
	isTaskTab := strings.HasPrefix(tabID, "jasna_") || strings.HasPrefix(tabID, "dl_")
	var cmd string
	if isTaskTab {
		// Never resurrect an idle bash tmux session with a task/deploy/download prefix once it finished,
		// otherwise dead task sessions look like active background jobs and block worker upgrades.
		cmd = fmt.Sprintf(
			`WORKDIR=/content; [ -d "$WORKDIR" ] || WORKDIR="$HOME"; cd "$WORKDIR" 2>/dev/null || true; `+
				`S=%q; `+
				`if command -v tmux >/dev/null 2>&1 && tmux has-session -t "=$S" 2>/dev/null; then `+
				`exec tmux attach-session -d -t "=$S"; `+
				`else `+
				`printf '\033[36m[colab-web]\033[0m 后台任务会话 %%s 已结束，已切换到临时交互 Shell。\r\n' "$S"; `+
				`trap '' HUP; shopt -u huponexit 2>/dev/null || true; exec ${SHELL:-/bin/bash} -l; `+
				`fi`,
			persistName,
		)
	} else {
		cmd = fmt.Sprintf(
			`WORKDIR=/content; [ -d "$WORKDIR" ] || WORKDIR="$HOME"; cd "$WORKDIR" 2>/dev/null || true; `+
				`S=%q; `+
				`if ! command -v tmux >/dev/null 2>&1 && ! command -v screen >/dev/null 2>&1; then `+
				`printf '\033[36m[colab-web]\033[0m 首次连接，正在安装 tmux 以支持断线任务保活...\r\n'; `+
				`DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux >/dev/null 2>&1 || true; `+
				`fi; `+
				`if command -v tmux >/dev/null 2>&1; then `+
				`if ! tmux has-session -t "=$S" 2>/dev/null; then `+
				`tmux new-session -d -s "$S" -x %d -y %d -c "$WORKDIR" "${SHELL:-/bin/bash} -l"; `+
				`tmux set-option -t "=$S" status off >/dev/null 2>&1 || true; `+
				`tmux set-option -t "=$S" history-limit 50000 >/dev/null 2>&1 || true; `+
				`tmux set-option -t "=$S" mouse off >/dev/null 2>&1 || true; `+
				`fi; `+
				`exec tmux attach-session -d -t "=$S"; `+
				`elif command -v screen >/dev/null 2>&1; then `+
				`exec screen -D -R "$S"; `+
				`else `+
				`trap '' HUP; shopt -u huponexit 2>/dev/null || true; exec ${SHELL:-/bin/bash} -l; `+
				`fi`,
			persistName, cols, rows,
		)
	}
	return persistName, cmd
}

// HandleWS upgrades to WebSocket and bridges xterm.js <-> x/crypto/ssh <-> `colab ssh --proxy-mode`.
func (b *Bridge) HandleWS(w http.ResponseWriter, r *http.Request, sessionName string) {
	ref, refErr := colab.ParseSessionRef(sessionName, config.DefaultSystemAccountID)
	if refErr != nil {
		http.Error(w, "无效的会话名称", http.StatusBadRequest)
		return
	}
	sessionKey := ref.StorageKey()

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
		writeWSText("\r\n\x1b[36m[colab-web]\x1b[0m " + msg + "\r\n")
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

	if !colab.HasLocalSession(b.store.ResolveAccountSessionFilePath(ref.AccountID), ref.SessionName) {
		sendErr(fmt.Sprintf("会话 '%s' 已不存在（可能因闲置被 Google Colab 服务端回收或已被停止）。为防止 colab ssh 自动创建默认 CPU 实例，已拦截本次连接；请先在“设备管理”中重新创建所需规格的设备。", sessionKey))
		_ = ws.Close(websocket.StatusNormalClosure, "session not found")
		return
	}

	poolStatus := b.pool.Status(sessionKey)
	if poolStatus.Active {
		sendStatus(fmt.Sprintf("正在复用设备 %s 的共享 SSH 管道（当前已复用 %d 个通道）...", sessionKey, poolStatus.ActiveChannels))
	} else {
		sendStatus(fmt.Sprintf("正在通过 Ed25519/ECDSA 建立设备 %s 共享 SSH 管道...", sessionKey))
	}

	lease, err := b.pool.Acquire(ctx, sessionKey, autoKey)
	if err != nil {
		sendErr(err.Error())
		_ = ws.Close(websocket.StatusNormalClosure, "ssh tunnel failed")
		return
	}
	defer lease.Release()

	session, err := lease.Client().NewSession()
	if err != nil {
		sendErr("复用 SSH 通道失败: " + err.Error())
		return
	}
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

	// Start or re-attach persistent per-tab tmux session landed in /content so tasks survive disconnects.
	persistName, startCmd := buildPersistentShellCommand(tabID, cols, rows)
	if err := session.Start(startCmd); err != nil {
		if shellErr := session.Shell(); shellErr != nil {
			sendErr("启动远程 Shell 失败: " + shellErr.Error())
			return
		}
	}

	// Send clear welcome banner noting disconnect-safe persistent session.
	writeWSText(fmt.Sprintf("\x1b[32m已连接 Colab VM (%s) [断线保活会话: %s，断开连接不会停止正在运行的任务]\x1b[0m\r\n", sessionName, persistName))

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
