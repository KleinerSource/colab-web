package jasna

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/workerbin"
)

const (
	workerRemotePath          = jasnaStateBase + "/colab-worker"
	workerReadySentinel       = "__COLAB_WEB_WORKER_OK__"
	workerMissingSentinel     = "__COLAB_WEB_WORKER_MISSING__"
	workerOutdatedSentinel    = "__COLAB_WEB_WORKER_OUTDATED__"
	workerBusySentinel        = "__COLAB_WEB_WORKER_BUSY__"
	workerInstallBusySentinel = "__COLAB_WEB_WORKER_INSTALL_BUSY__"
	workerRemoteVerSentinel   = "__COLAB_WEB_WORKER_VER__"
	workerPathSentinel        = "__COLAB_WEB_WORKER_PATH__"
)

var (
	minRequiredWorkerVersion   = "1.3.0"
	minWorkerVersionForStaging = "2.2.0"
)

type workerEnsurePolicy int

const (
	workerEnsureAuto workerEnsurePolicy = iota
	workerEnsureMandatory
	workerEnsureManual
)

type workerDeployCall struct {
	done chan struct{}
	err  error
}

func parseWorkerSemver(raw string) ([3]int, bool) {
	var zero [3]int
	s := strings.TrimSpace(raw)
	if s == "" {
		return zero, false
	}
	fields := strings.Fields(s)
	tok := ""
	for i := len(fields) - 1; i >= 0; i-- {
		cand := strings.TrimPrefix(strings.TrimPrefix(fields[i], "v"), "V")
		if cand != "" && cand[0] >= '0' && cand[0] <= '9' && strings.Contains(cand, ".") {
			tok = cand
			break
		}
	}
	if tok == "" {
		return zero, false
	}
	if idx := strings.IndexAny(tok, "-+"); idx >= 0 {
		tok = tok[:idx]
	}
	parts := strings.Split(tok, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return zero, false
	}
	var out [3]int
	for i := 0; i < len(parts); i++ {
		if parts[i] == "" {
			return zero, false
		}
		v, err := strconv.Atoi(parts[i])
		if err != nil || v < 0 {
			return zero, false
		}
		out[i] = v
	}
	return out, true
}

func isWorkerVersionCompatible(remoteVer, minVer string) bool {
	r, rOK := parseWorkerSemver(remoteVer)
	m, mOK := parseWorkerSemver(minVer)
	if !rOK || !mOK {
		return false
	}
	for i := 0; i < 3; i++ {
		if r[i] > m[i] {
			return true
		}
		if r[i] < m[i] {
			return false
		}
	}
	return true
}

func extractWorkerRemoteVersion(stdout string) string {
	for _, ln := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		idx := strings.Index(ln, workerRemoteVerSentinel)
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(ln[idx+len(workerRemoteVerSentinel):])
		rest = strings.TrimSpace(strings.TrimPrefix(rest, ":"))
		if rest == "" {
			return ""
		}
		if v, ok := parseWorkerSemver(rest); ok {
			return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
		}
		return strings.TrimSpace(strings.TrimPrefix(rest, "colab-worker"))
	}
	return ""
}

func isUnknownSubcommandResult(res colab.RunResult, err error) bool {
	if err == nil {
		return false
	}
	combined := strings.ToLower(res.Stderr + "\n" + res.Stdout + "\n" + err.Error())
	return strings.Contains(combined, "unknown subcommand")
}

func (m *Manager) isSSHReady() bool {
	return m.sshPool != nil && m.store != nil && m.store.InspectSSHKeys().Ready
}

func (m *Manager) isTransportReadyForSession(session string) bool {
	nk, err := nodes.ParseNodeKey(session)
	if err == nil {
		switch nk.Provider {
		case nodes.ProviderLocal:
			return m.transport != nil && runtime.GOOS == "linux"
		case nodes.ProviderSSH:
			if m.transport != nil && m.transport.IsReady(session) {
				return true
			}
			if m.sshPool != nil && m.store != nil {
				if _, ok := m.store.GetSSHNode(nk.ID); ok {
					return true
				}
			}
			return false
		}
	}
	if m.transport != nil && m.transport.IsReady(session) {
		return true
	}
	return m.isSSHReady()
}

func (m *Manager) execRemoteShell(ctx context.Context, session, command string, stdin io.Reader) (string, string, error) {
	if m.transport != nil {
		return m.transport.Exec(ctx, session, command, stdin)
	}
	if m.sshPool != nil {
		return m.sshPool.Exec(ctx, session, command, stdin)
	}
	return "", "", errors.New("未配置远端执行传输通道")
}

func localWorkerStateBase() string {
	if os.Geteuid() == 0 {
		return jasnaStateBase
	}
	return fmt.Sprintf("/tmp/jasna-worker-%d/jasna", os.Getuid())
}

func (m *Manager) workerPathForSession(session string) string {
	if nk, err := nodes.ParseNodeKey(session); err == nil && nk.Provider == nodes.ProviderLocal {
		return localWorkerStateBase() + "/colab-worker"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.workerPath != nil {
		if p := strings.TrimSpace(m.workerPath[session]); p != "" {
			return p
		}
	}
	return workerRemotePath
}

func (m *Manager) setWorkerPathForSession(session, p string) {
	p = strings.TrimSpace(p)
	if p == "" {
		return
	}
	m.mu.Lock()
	if m.workerPath == nil {
		m.workerPath = make(map[string]string)
	}
	m.workerPath[session] = p
	m.mu.Unlock()
}

func (m *Manager) isAutoUpgradeWorkerEnabled() bool {
	if m.store == nil {
		return true
	}
	return m.store.Get().Jasna.AutoUpgradeWorker
}

func (m *Manager) isWorkerUpgradeMandatory(session string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workerUpgradeMandatory[session]
}

func (m *Manager) isWorkerCachedReady(session string) bool {
	wantSHA := workerbin.SHA256()
	m.mu.Lock()
	defer m.mu.Unlock()
	return wantSHA != "" && m.workerReady[session] == wantSHA
}

func (m *Manager) markWorkerUpgradeMandatory(session, reason string) {
	m.mu.Lock()
	delete(m.workerReady, session)
	if m.workerManualHeld != nil {
		delete(m.workerManualHeld, session)
	}
	if m.workerUpgradeMandatory == nil {
		m.workerUpgradeMandatory = make(map[string]bool)
	}
	m.workerUpgradeMandatory[session] = true
	if reason != "" {
		if m.workerUpgradePending == nil {
			m.workerUpgradePending = make(map[string]string)
		}
		m.workerUpgradePending[session] = reason
	}
	m.mu.Unlock()
}

// OnAutoUpgradeWorkerChanged clears manual-hold state and wakes active stream hubs
// so idle sessions can upgrade automatically once auto_upgrade_worker is re-enabled.
func (m *Manager) OnAutoUpgradeWorkerChanged(enabled bool) {
	m.mu.Lock()
	m.workerManualHeld = make(map[string]string)
	var hubs []*sessionStreamHub
	if enabled {
		for _, h := range m.streamHubs {
			if h != nil {
				hubs = append(hubs, h)
			}
		}
	}
	m.mu.Unlock()
	for _, h := range hubs {
		h.nudge()
	}
}

func (m *Manager) ensureWorker(ctx context.Context, session string) error {
	return m.ensureWorkerWithPolicy(ctx, session, workerEnsureAuto)
}

func (m *Manager) ensureWorkerWithOptions(ctx context.Context, session string, forceUpgradeWhenIdle bool) error {
	if forceUpgradeWhenIdle {
		return m.ensureWorkerWithPolicy(ctx, session, workerEnsureManual)
	}
	return m.ensureWorkerWithPolicy(ctx, session, workerEnsureAuto)
}

func (m *Manager) ensureWorkerWithPolicy(ctx context.Context, session string, policy workerEnsurePolicy) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	wantSHA := workerbin.SHA256()

	for {
		autoUpgrade := m.isAutoUpgradeWorkerEnabled()
		m.mu.Lock()
		cachedSHA := m.workerReady[session]
		if cachedSHA != "" && cachedSHA == wantSHA {
			m.mu.Unlock()
			return nil
		}
		if policy == workerEnsureAuto && !autoUpgrade && !m.workerUpgradeMandatory[session] && m.workerManualHeld[session] != "" {
			m.mu.Unlock()
			return nil
		}
		if m.workerDeploying == nil {
			m.workerDeploying = make(map[string]*workerDeployCall)
		}
		if call, ok := m.workerDeploying[session]; ok {
			m.mu.Unlock()
			select {
			case <-call.done:
				if call.err != nil {
					return call.err
				}
				m.mu.Lock()
				pending := m.workerUpgradePending[session]
				held := m.workerManualHeld[session]
				readyNow := m.workerReady[session] == wantSHA
				m.mu.Unlock()
				if !readyNow {
					if policy != workerEnsureAuto && held != "" {
						continue
					}
					if policy == workerEnsureManual && pending != "" {
						return errors.New("当前有旧脚本遗留任务正在执行或队列锁繁忙，已保护性延后替换远端 Worker；请等待遗留任务完成后再试")
					}
				}
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		call := &workerDeployCall{done: make(chan struct{})}
		m.workerDeploying[session] = call
		m.mu.Unlock()

		err := m.checkAndDeployWorker(ctx, session, wantSHA, policy)

		m.mu.Lock()
		if cur, ok := m.workerDeploying[session]; ok && cur == call {
			delete(m.workerDeploying, session)
		}
		m.mu.Unlock()
		call.err = err
		close(call.done)
		return err
	}
}

func (m *Manager) setWorkerCachedReady(session, sha string) {
	m.mu.Lock()
	m.workerReady[session] = sha
	if m.workerUpgradePending != nil {
		delete(m.workerUpgradePending, session)
	}
	if m.workerUpgradeMandatory != nil {
		delete(m.workerUpgradeMandatory, session)
	}
	if m.workerManualHeld != nil {
		delete(m.workerManualHeld, session)
	}
	m.mu.Unlock()
}

func (m *Manager) setWorkerUpgradeDeferred(session, reason string, mandatory bool) {
	m.mu.Lock()
	delete(m.workerReady, session)
	if m.workerManualHeld != nil {
		delete(m.workerManualHeld, session)
	}
	if m.workerUpgradePending == nil {
		m.workerUpgradePending = make(map[string]string)
	}
	if m.workerUpgradeMandatory == nil {
		m.workerUpgradeMandatory = make(map[string]bool)
	}
	m.workerUpgradePending[session] = reason
	m.workerUpgradeMandatory[session] = mandatory
	m.mu.Unlock()
}

func (m *Manager) setWorkerManualHold(session, remoteVer string) {
	verLabel := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(remoteVer), "v"), "V")
	reason := "检测到新版 Worker，当前已关闭自动升级（可随时手动点击「升级 Worker」，运行中的原生任务不受影响）"
	if verLabel != "" {
		reason = fmt.Sprintf("检测到新版 Worker，当前已关闭自动升级（远端 v%s，可随时手动点击「升级 Worker」，运行中的原生任务不受影响）", verLabel)
	} else {
		verLabel = "compatible"
	}
	m.mu.Lock()
	delete(m.workerReady, session)
	if m.workerUpgradePending == nil {
		m.workerUpgradePending = make(map[string]string)
	}
	if m.workerUpgradeMandatory == nil {
		m.workerUpgradeMandatory = make(map[string]bool)
	}
	if m.workerManualHeld == nil {
		m.workerManualHeld = make(map[string]string)
	}
	m.workerUpgradePending[session] = reason
	m.workerUpgradeMandatory[session] = false
	m.workerManualHeld[session] = verLabel
	m.mu.Unlock()
}

func extractWorkerBusyDetail(stdout string) (bool, string) {
	for _, ln := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		for _, tag := range []string{workerBusySentinel, workerInstallBusySentinel} {
			idx := strings.Index(ln, tag)
			if idx < 0 {
				continue
			}
			rest := ln[idx+len(tag):]
			if strings.HasPrefix(rest, ":") {
				return true, strings.TrimSpace(rest[1:])
			}
			return true, ""
		}
	}
	return false, ""
}

func normalizeJasnaRootOrDefault(raw string) string {
	root := strings.TrimRight(strings.TrimSpace(raw), "/")
	if root == "" {
		return "/root/jasna-pipeline"
	}
	return root
}

func buildSSHWorkerBusyDetectSnippet(jasnaRoot string, checkQueueLock bool) string {
	_ = jasnaRoot
	queueLockCheck := ""
	if checkQueueLock {
		qLock := shellQuote(jasnaStateBase + "/queue.lock")
		queueLockCheck = fmt.Sprintf(
			"; if [ -z \"$BUSY_DETAIL\" ] && command -v flock >/dev/null 2>&1 && [ -f %s ] && ! flock -n %s true 2>/dev/null; then BUSY_DETAIL=\"queue.lock held\"; fi",
			qLock, qLock,
		)
	}
	return fmt.Sprintf(
		"if [ -d /proc ]; then "+
			"for _cf in /proc/[0-9]*/cmdline; do "+
			"[ -r \"$_cf\" ] || continue; "+
			"_pid=\"${_cf#/proc/}\"; _pid=\"${_pid%%/cmdline}\"; "+
			"[ \"$_pid\" = \"$$\" ] || [ \"$_pid\" = \"$PPID\" ] && continue; "+
			"_cmd=\"$(tr '\\000\\r\\n' '   ' < \"$_cf\" 2>/dev/null)\"; "+
			"[ -z \"$_cmd\" ] && continue; "+
			"case \"$_cmd\" in *%s*|*%s*) continue ;; esac; "+
			"set -f; set -- $_cmd; set +f; "+
			"if [ $# -gt 0 ] && [ \"${1##*/}\" = \"env\" ]; then "+
			"shift; "+
			"while [ $# -gt 0 ]; do "+
			"case \"$1\" in "+
			"--) shift; break ;; "+
			"-u|--unset|-C|--chdir|-S|--split-string) shift 2 2>/dev/null || break ;; "+
			"-*) shift ;; "+
			"*=*) case \"$1\" in /*|.*) break ;; *) shift ;; esac ;; "+
			"*) break ;; "+
			"esac; "+
			"done; "+
			"fi; "+
			"[ $# -gt 0 ] || continue; "+
			"_base=\"${1##*/}\"; "+
			"shift; "+
			"case \"$_base\" in "+
			"tmux|tmux:*) continue ;; "+
			"jasna.sh) "+
			"_jro=0; _jact=0; "+
			"for _arg in \"$@\"; do "+
			"case \"$_arg\" in "+
			"run|trial|install|activate) _jact=1; break ;; "+
			"status|-h|--help) _jro=1 ;; "+
			"esac; "+
			"done; "+
			"if [ \"$_jact\" -eq 1 ] || [ \"$_jro\" -eq 0 ]; then BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break; fi ;; "+
			"run_task.sh|run_batch_queue.py|run_download.py|run_deploy.sh) "+
			"BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break ;; "+
			"sh|bash|dash|zsh|ash|python|python3|python3.*) "+
			"_match=0; "+
			"while [ $# -gt 0 ]; do "+
			"_tok=\"${1##*/}\"; shift; "+
			"case \"$_tok\" in "+
			"run_task.sh|run_batch_queue.py|run_download.py|run_deploy.sh) _match=1; break ;; "+
			"jasna.sh) "+
			"_jro=0; _jact=0; "+
			"for _arg in \"$@\"; do "+
			"case \"$_arg\" in "+
			"run|trial|install|activate) _jact=1; break ;; "+
			"status|-h|--help) _jro=1 ;; "+
			"esac; "+
			"done; "+
			"if [ \"$_jact\" -eq 1 ] || [ \"$_jro\" -eq 0 ]; then _match=1; fi; "+
			"break ;; "+
			"esac; "+
			"done; "+
			"if [ \"$_match\" -eq 1 ]; then BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break; fi ;; "+
			"esac; "+
			"done; "+
			"fi%s",
		workerBusySentinel,
		workerInstallBusySentinel,
		queueLockCheck,
	)
}

func buildSSHWorkerCheckCmd(wantSHA, jasnaRoot string) string {
	return fmt.Sprintf(
		"P=%s; WANT=%s; "+
			"if [ ! -x \"$P\" ]; then echo %s; "+
			"elif sha256sum \"$P\" 2>/dev/null | grep -q \"^$WANT \"; then echo %s; "+
			"else "+
			"_rver=\"$(\"$P\" version 2>/dev/null | head -n 1 || true)\"; "+
			"printf '%%s:%%s\\n' %s \"$_rver\"; "+
			"BUSY_DETAIL=\"\"; "+
			"%s; "+
			"if [ -n \"$BUSY_DETAIL\" ]; then printf '%%s:%%s\\n' %s \"$BUSY_DETAIL\"; else echo %s; fi; "+
			"fi",
		shellQuote(workerRemotePath),
		shellQuote(wantSHA),
		workerMissingSentinel,
		workerReadySentinel,
		workerRemoteVerSentinel,
		buildSSHWorkerBusyDetectSnippet(jasnaRoot, false),
		workerBusySentinel,
		workerOutdatedSentinel,
	)
}

func buildSSHWorkerInstallCmd(jasnaRoot string) string {
	qLock := shellQuote(jasnaStateBase + "/queue.lock")
	return fmt.Sprintf(
		"set -e; mkdir -p %s; TMP=%s/.colab-worker.tmp.$$; trap 'rm -f -- \"$TMP\"' EXIT; "+
			"gzip -dc > \"$TMP\"; chmod 700 \"$TMP\"; P=%s; "+
			"if [ -x \"$P\" ]; then "+
			"if command -v flock >/dev/null 2>&1; then "+
			"exec 9>>%s; "+
			"if ! flock -w 5 9; then printf '%%s:%%s\\n' %s \"queue.lock held\"; exit 0; fi; "+
			"fi; "+
			"BUSY_DETAIL=\"\"; "+
			"%s; "+
			"if [ -n \"$BUSY_DETAIL\" ]; then printf '%%s:%%s\\n' %s \"$BUSY_DETAIL\"; exit 0; fi; "+
			"fi; "+
			"mv -f -- \"$TMP\" \"$P\"; echo %s",
		shellQuote(jasnaStateBase),
		shellQuote(jasnaStateBase),
		shellQuote(workerRemotePath),
		qLock,
		workerInstallBusySentinel,
		buildSSHWorkerBusyDetectSnippet(jasnaRoot, false),
		workerInstallBusySentinel,
		workerReadySentinel,
	)
}

func extractWorkerPath(stdout string) string {
	for _, ln := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		idx := strings.Index(ln, workerPathSentinel+":")
		if idx >= 0 {
			p := strings.TrimSpace(ln[idx+len(workerPathSentinel)+1:])
			if p != "" {
				return p
			}
		}
	}
	return ""
}

func resolveShellJasnaRootExpr(jasnaRoot string) string {
	jasnaRoot = normalizeJasnaRootOrDefault(jasnaRoot)
	if jasnaRoot == "~" {
		return "\"$HOME\""
	}
	if strings.HasPrefix(jasnaRoot, "~/") {
		return "\"$HOME/" + strings.TrimPrefix(jasnaRoot, "~/") + "\""
	}
	return shellQuote(jasnaRoot)
}

func buildDynamicStateBaseSnippet() string {
	return `SB=/tmp/colab-web-jasna; if [ "$(id -u 2>/dev/null || echo 0)" -ne 0 ]; then SB="/tmp/jasna-worker-$(id -u)/jasna"; fi`
}

func buildSSHWorkerBusyDetectDynamic(jasnaRoot string, checkQueueLock bool) string {
	_ = jasnaRoot
	queueLockCheck := ""
	if checkQueueLock {
		queueLockCheck = `; if [ -z "$BUSY_DETAIL" ] && command -v flock >/dev/null 2>&1 && [ -f "$SB/queue.lock" ] && ! flock -n "$SB/queue.lock" true 2>/dev/null; then BUSY_DETAIL="queue.lock held"; fi`
	}
	return fmt.Sprintf(
		"if [ -d /proc ]; then "+
			"for _cf in /proc/[0-9]*/cmdline; do "+
			"[ -r \"$_cf\" ] || continue; "+
			"_pid=\"${_cf#/proc/}\"; _pid=\"${_pid%%/cmdline}\"; "+
			"[ \"$_pid\" = \"$$\" ] || [ \"$_pid\" = \"$PPID\" ] && continue; "+
			"_cmd=\"$(tr '\\000\\r\\n' '   ' < \"$_cf\" 2>/dev/null)\"; "+
			"[ -z \"$_cmd\" ] && continue; "+
			"case \"$_cmd\" in *%s*|*%s*) continue ;; esac; "+
			"set -f; set -- $_cmd; set +f; "+
			"if [ $# -gt 0 ] && [ \"${1##*/}\" = \"env\" ]; then "+
			"shift; "+
			"while [ $# -gt 0 ]; do "+
			"case \"$1\" in "+
			"--) shift; break ;; "+
			"-u|--unset|-C|--chdir|-S|--split-string) shift 2 2>/dev/null || break ;; "+
			"-*) shift ;; "+
			"*=*) case \"$1\" in /*|.*) break ;; *) shift ;; esac ;; "+
			"*) break ;; "+
			"esac; "+
			"done; "+
			"fi; "+
			"[ $# -gt 0 ] || continue; "+
			"_base=\"${1##*/}\"; "+
			"shift; "+
			"case \"$_base\" in "+
			"tmux|tmux:*) continue ;; "+
			"jasna.sh) "+
			"_jro=0; _jact=0; "+
			"for _arg in \"$@\"; do "+
			"case \"$_arg\" in "+
			"run|trial|install|activate) _jact=1; break ;; "+
			"status|-h|--help) _jro=1 ;; "+
			"esac; "+
			"done; "+
			"if [ \"$_jact\" -eq 1 ] || [ \"$_jro\" -eq 0 ]; then BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break; fi ;; "+
			"run_task.sh|run_batch_queue.py|run_download.py|run_deploy.sh) "+
			"BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break ;; "+
			"sh|bash|dash|zsh|ash|python|python3|python3.*) "+
			"_match=0; "+
			"while [ $# -gt 0 ]; do "+
			"_tok=\"${1##*/}\"; shift; "+
			"case \"$_tok\" in "+
			"run_task.sh|run_batch_queue.py|run_download.py|run_deploy.sh) _match=1; break ;; "+
			"jasna.sh) "+
			"_jro=0; _jact=0; "+
			"for _arg in \"$@\"; do "+
			"case \"$_arg\" in "+
			"run|trial|install|activate) _jact=1; break ;; "+
			"status|-h|--help) _jro=1 ;; "+
			"esac; "+
			"done; "+
			"if [ \"$_jact\" -eq 1 ] || [ \"$_jro\" -eq 0 ]; then _match=1; fi; "+
			"break ;; "+
			"esac; "+
			"done; "+
			"if [ \"$_match\" -eq 1 ]; then BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break; fi ;; "+
			"esac; "+
			"done; "+
			"fi%s",
		workerBusySentinel,
		workerInstallBusySentinel,
		queueLockCheck,
	)
}

func buildSSHWorkerCheckCmdDynamic(wantSHA, jasnaRoot string) string {
	return fmt.Sprintf(
		"%s; P=\"$SB/colab-worker\"; WANT=%s; printf '%%s:%%s\\n' %s \"$P\"; "+
			"if [ ! -x \"$P\" ]; then echo %s; "+
			"elif sha256sum \"$P\" 2>/dev/null | grep -q \"^$WANT \"; then echo %s; "+
			"else "+
			"_rver=\"$(\"$P\" version 2>/dev/null | head -n 1 || true)\"; "+
			"printf '%%s:%%s\\n' %s \"$_rver\"; "+
			"BUSY_DETAIL=\"\"; "+
			"%s; "+
			"if [ -n \"$BUSY_DETAIL\" ]; then printf '%%s:%%s\\n' %s \"$BUSY_DETAIL\"; else echo %s; fi; "+
			"fi",
		buildDynamicStateBaseSnippet(),
		shellQuote(wantSHA),
		workerPathSentinel,
		workerMissingSentinel,
		workerReadySentinel,
		workerRemoteVerSentinel,
		buildSSHWorkerBusyDetectDynamic(jasnaRoot, false),
		workerBusySentinel,
		workerOutdatedSentinel,
	)
}

func buildSSHWorkerInstallCmdDynamic(jasnaRoot string) string {
	return fmt.Sprintf(
		"set -e; %s; mkdir -p \"$SB\"; TMP=\"$SB/.colab-worker.tmp.$$\"; trap 'rm -f -- \"$TMP\"' EXIT; "+
			"gzip -dc > \"$TMP\"; chmod 700 \"$TMP\"; P=\"$SB/colab-worker\"; printf '%%s:%%s\\n' %s \"$P\"; "+
			"if [ -x \"$P\" ]; then "+
			"if command -v flock >/dev/null 2>&1; then "+
			"exec 9>>\"$SB/queue.lock\"; "+
			"if ! flock -w 5 9; then printf '%%s:%%s\\n' %s \"queue.lock held\"; exit 0; fi; "+
			"fi; "+
			"BUSY_DETAIL=\"\"; "+
			"%s; "+
			"if [ -n \"$BUSY_DETAIL\" ]; then printf '%%s:%%s\\n' %s \"$BUSY_DETAIL\"; exit 0; fi; "+
			"fi; "+
			"mv -f -- \"$TMP\" \"$P\"; echo %s",
		buildDynamicStateBaseSnippet(),
		workerPathSentinel,
		workerInstallBusySentinel,
		buildSSHWorkerBusyDetectDynamic(jasnaRoot, false),
		workerInstallBusySentinel,
		workerReadySentinel,
	)
}

func fileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func buildLocalWorkerCheckCmd(stateBase, jasnaRoot string) string {
	return fmt.Sprintf("SB=%s; BUSY_DETAIL=\"\"; %s; if [ -n \"$BUSY_DETAIL\" ]; then printf '%%s:%%s\\n' %s \"$BUSY_DETAIL\"; fi",
		shellQuote(stateBase), buildSSHWorkerBusyDetectDynamic(jasnaRoot, false), workerBusySentinel)
}

func buildLocalWorkerSwapCmd(stateBase, workerPath, tmpPath, jasnaRoot string) string {
	return fmt.Sprintf(
		"set -e; SB=%s; P=%s; TMP=%s; "+
			"if [ -x \"$P\" ]; then "+
			"if command -v flock >/dev/null 2>&1; then "+
			"exec 9>>\"$SB/queue.lock\"; "+
			"if ! flock -w 5 9; then printf '%%s:%%s\\n' %s \"queue.lock held\"; exit 0; fi; "+
			"fi; "+
			"BUSY_DETAIL=\"\"; "+
			"%s; "+
			"if [ -n \"$BUSY_DETAIL\" ]; then printf '%%s:%%s\\n' %s \"$BUSY_DETAIL\"; exit 0; fi; "+
			"fi; "+
			"mv -f -- \"$TMP\" \"$P\"; echo %s",
		shellQuote(stateBase),
		shellQuote(workerPath),
		shellQuote(tmpPath),
		workerInstallBusySentinel,
		buildSSHWorkerBusyDetectDynamic(jasnaRoot, false),
		workerInstallBusySentinel,
		workerReadySentinel,
	)
}

func (m *Manager) ensureLocalWorker(ctx context.Context, session, wantSHA, jasnaRoot string, policy workerEnsurePolicy, alreadyMandatory bool, handleBusy func(string, bool) error) error {
	if runtime.GOOS != "linux" {
		return errors.New("本机计算节点仅支持 Linux 系统")
	}
	stateBase := localWorkerStateBase()
	workerPath := filepath.Join(stateBase, "colab-worker")
	m.setWorkerPathForSession(session, workerPath)

	info, statErr := os.Stat(workerPath)
	isMissing := statErr != nil || info.IsDir()
	autoUpgrade := m.isAutoUpgradeWorkerEnabled()

	needsMandatory := policy == workerEnsureMandatory || alreadyMandatory
	if !isMissing {
		if gotSHA, err := fileSHA256Hex(workerPath); err == nil && gotSHA == wantSHA {
			if info.Mode()&0111 == 0 {
				_ = os.Chmod(workerPath, 0700)
			}
			m.setWorkerCachedReady(session, wantSHA)
			return nil
		}
		remoteVer := ""
		if verOut, _, verErr := m.execRemoteShell(ctx, session, shellQuote(workerPath)+" version 2>/dev/null | head -n 1 || true", nil); verErr == nil {
			remoteVer = strings.TrimSpace(strings.SplitN(verOut, "\n", 2)[0])
		}
		needsMandatory = needsMandatory || !isWorkerVersionCompatible(remoteVer, minRequiredWorkerVersion)
		chkCmd := buildLocalWorkerCheckCmd(stateBase, jasnaRoot)
		if chkOut, _, _ := m.execRemoteShell(ctx, session, chkCmd, nil); chkOut != "" {
			if busy, detail := extractWorkerBusyDetail(chkOut); busy {
				return handleBusy(detail, needsMandatory)
			}
		}
		if policy == workerEnsureAuto && !autoUpgrade && !needsMandatory {
			m.setWorkerManualHold(session, remoteVer)
			return nil
		}
	}

	if err := os.MkdirAll(stateBase, 0755); err != nil {
		return fmt.Errorf("创建本机 worker 目录失败: %w", err)
	}
	gzReader, err := gzip.NewReader(bytes.NewReader(workerbin.Compressed()))
	if err != nil {
		return fmt.Errorf("解压内嵌 worker 失败: %w", err)
	}
	defer gzReader.Close()

	tmpFile, err := os.CreateTemp(stateBase, ".colab-worker.tmp.*")
	if err != nil {
		return fmt.Errorf("创建本机 worker 临时文件失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmpFile, gzReader); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("写入本机 worker 失败: %w", err)
	}
	if err := tmpFile.Chmod(0700); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("设置本机 worker 权限失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	if !isMissing {
		swapCmd := buildLocalWorkerSwapCmd(stateBase, workerPath, tmpPath, jasnaRoot)
		stOut, stErr, iErr := m.execRemoteShell(ctx, session, swapCmd, nil)
		if iErr != nil {
			msg := strings.TrimSpace(stErr)
			if msg == "" {
				msg = strings.TrimSpace(stOut)
			}
			if msg != "" {
				return fmt.Errorf("安装本机 worker 失败 (%s): %w", msg, iErr)
			}
			return fmt.Errorf("安装本机 worker 失败: %w", iErr)
		}
		if busy, detail := extractWorkerBusyDetail(stOut); busy {
			return handleBusy(detail, needsMandatory)
		}
		if !strings.Contains(stOut, workerReadySentinel) {
			return errors.New("安装本机 worker 失败")
		}
		cleanupTmp = false
		m.setWorkerCachedReady(session, wantSHA)
		return nil
	}

	if err := os.Rename(tmpPath, workerPath); err != nil {
		return fmt.Errorf("安装本机 worker 失败: %w", err)
	}
	cleanupTmp = false
	m.setWorkerCachedReady(session, wantSHA)
	return nil
}

func buildPyWorkerDetectHelper(jasnaRoot, busyTag string, checkQueueLock bool) string {
	_ = jasnaRoot
	return fmt.Sprintf(`_busy_tag = %q
_queue_lock = %q
def _unwrap_env(_parts):
    if not _parts or os.path.basename(_parts[0]) != "env":
        return _parts
    _i = 1
    while _i < len(_parts):
        _a = _parts[_i]
        if not _a:
            _i += 1
            continue
        if _a == "--":
            _i += 1
            break
        if _a.startswith("-"):
            _i += 2 if _a in ("-u", "--unset", "-C", "--chdir", "-S", "--split-string") else 1
            continue
        if "=" in _a and not _a.startswith(("/", ".")):
            _i += 1
            continue
        break
    return _parts[_i:] if _i < len(_parts) else _parts

def _is_locked(_lp):
    if not os.path.isfile(_lp):
        return False
    try:
        with open(_lp, "rb") as _lf:
            try:
                fcntl.flock(_lf.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
                fcntl.flock(_lf.fileno(), fcntl.LOCK_UN)
                return False
            except (BlockingIOError, OSError):
                return True
    except Exception:
        return False

def _is_legacy_jasna_sh_busy(_args):
    _ro = False
    for _a in _args:
        if _a in ("run", "trial", "install", "activate"):
            return True
        if _a in ("status", "-h", "--help"):
            _ro = True
    return not _ro

def _detect_busy(_skip_extra=""):
    _self_pids = {str(os.getpid()), str(os.getppid())}
    _legacy_scripts = ("run_task.sh", "run_batch_queue.py", "run_download.py", "run_deploy.sh")
    if os.path.isdir("/proc"):
        for _ent in os.listdir("/proc"):
            if not _ent.isdigit() or _ent in _self_pids:
                continue
            try:
                with open(f"/proc/{_ent}/cmdline", "rb") as _cf:
                    _raw = _cf.read()
                _parts = [x.decode("utf-8", errors="ignore") for x in _raw.rstrip(b"\x00").split(b"\x00") if x]
                if not _parts:
                    continue
                _cmd = " ".join(_parts).strip()
                if _busy_tag in _cmd or (_skip_extra and _skip_extra in _cmd):
                    continue
                _exe = _unwrap_env(_parts)
                if not _exe:
                    continue
                _base = os.path.basename(_exe[0])
                if _base == "tmux" or _base.startswith("tmux:"):
                    continue
                _matched = False
                if _base in _legacy_scripts:
                    _matched = True
                elif _base == "jasna.sh":
                    _matched = _is_legacy_jasna_sh_busy(_exe[1:])
                elif _base in ("sh", "bash", "dash", "zsh", "ash") or _base.startswith("python"):
                    for _idx, _tok in enumerate(_exe[1:], start=1):
                        _tb = os.path.basename(_tok)
                        if _tb in _legacy_scripts:
                            _matched = True
                            break
                        if _tb == "jasna.sh":
                            _matched = _is_legacy_jasna_sh_busy(_exe[_idx + 1:])
                            break
                if _matched:
                    return f"PID {_ent}: {_cmd[:100]}"
            except Exception:
                pass
    if %s and _is_locked(_queue_lock):
        return "queue.lock held"
    return ""
`, busyTag, jasnaStateBase+"/queue.lock", map[bool]string{true: "True", false: "False"}[checkQueueLock])
}

func buildPyWorkerCheckScript(wantSHA, jasnaRoot string) string {
	return fmt.Sprintf(`import fcntl, hashlib, os, subprocess
_p = %q
_want = %q
_ver_tag = %q
`, workerRemotePath, wantSHA, workerRemoteVerSentinel) +
		buildPyWorkerDetectHelper(jasnaRoot, workerBusySentinel, false) +
		fmt.Sprintf(`if not (os.path.isfile(_p) and os.access(_p, os.X_OK)):
    print(%q)
else:
    _h = hashlib.sha256()
    with open(_p, "rb") as _f:
        for _c in iter(lambda: _f.read(65536), b""):
            _h.update(_c)
    if _h.hexdigest() == _want:
        print(%q)
    else:
        _rver = ""
        try:
            _vp = subprocess.run([_p, "version"], capture_output=True, text=True, timeout=3)
            if _vp.returncode == 0 and _vp.stdout:
                _rver = _vp.stdout.strip().splitlines()[0]
        except Exception:
            pass
        print(f"{_ver_tag}:{_rver}")
        _busy_detail = _detect_busy(%q)
        if _busy_detail:
            print(f"{_busy_tag}:{_busy_detail}")
        else:
            print(%q)
`, workerMissingSentinel, workerReadySentinel, workerInstallBusySentinel, workerOutdatedSentinel)
}

func buildPyWorkerPushScript(b64Gz, jasnaRoot string) string {
	return fmt.Sprintf(`import base64, fcntl, gzip, os, tempfile, time
_p = %q
`, workerRemotePath) +
		buildPyWorkerDetectHelper(jasnaRoot, workerInstallBusySentinel, false) +
		fmt.Sprintf(`_dir = os.path.dirname(_p)
os.makedirs(_dir, exist_ok=True)
_raw = gzip.decompress(base64.b64decode(%q))
_fd, _tmp = tempfile.mkstemp(prefix=".colab-worker.", dir=_dir)
_lock_f = None
try:
    with os.fdopen(_fd, "wb") as _f:
        _f.write(_raw)
    os.chmod(_tmp, 0o700)
    if os.path.isfile(_p) and os.access(_p, os.X_OK):
        _lock_f = open(_queue_lock, "a+")
        _deadline = time.monotonic() + 5.0
        _locked = False
        while True:
            try:
                fcntl.flock(_lock_f.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
                _locked = True
                break
            except (BlockingIOError, OSError):
                if time.monotonic() >= _deadline:
                    break
                time.sleep(0.1)
        if not _locked:
            try:
                os.unlink(_tmp)
            except Exception:
                pass
            print(f"{_busy_tag}:queue.lock held")
            raise SystemExit(0)
        _busy_detail = _detect_busy("")
        if _busy_detail:
            try:
                os.unlink(_tmp)
            except Exception:
                pass
            print(f"{_busy_tag}:{_busy_detail}")
            raise SystemExit(0)
    os.replace(_tmp, _p)
except SystemExit:
    raise
except Exception:
    try:
        os.unlink(_tmp)
    except Exception:
        pass
    raise
finally:
    if _lock_f is not None:
        try:
            fcntl.flock(_lock_f.fileno(), fcntl.LOCK_UN)
            _lock_f.close()
        except Exception:
            pass
print(%q)
`, b64Gz, workerReadySentinel)
}

func (m *Manager) checkAndDeployWorker(ctx context.Context, session, wantSHA string, policy workerEnsurePolicy) error {
	handleBusy := func(detail string, mandatory bool) error {
		detail = strings.TrimSpace(detail)
		reason := "检测到旧脚本遗留任务或队列锁繁忙，已保护性延后升级远端 Worker（待条件满足后自动完成，原生运行中任务不受影响）"
		errMsg := "当前检测到旧脚本遗留任务正在运行或队列锁繁忙，为避免迁移遗留脚本时影响任务执行，已延后热替换远端 Worker；请稍后再试"
		if mandatory {
			reason = "检测到旧脚本遗留任务或队列锁繁忙，功能/最低版本强制升级已延后至条件满足后自动完成（原生运行中任务不受影响）"
		}
		if detail != "" {
			if mandatory {
				reason = fmt.Sprintf("检测到旧脚本遗留任务或队列锁繁忙（%s），功能/最低版本强制升级已延后至条件满足后自动完成（原生运行中任务不受影响）", detail)
			} else {
				reason = fmt.Sprintf("检测到旧脚本遗留任务或队列锁繁忙（%s），已保护性延后升级远端 Worker（待条件满足后自动完成）", detail)
			}
			errMsg = fmt.Sprintf("当前检测到旧脚本遗留任务正在运行或队列锁繁忙（%s），为避免影响任务执行，已拒绝热替换远端 Worker；请稍后再试", detail)
		}
		m.setWorkerUpgradeDeferred(session, reason, mandatory)
		if policy == workerEnsureManual {
			return errors.New(errMsg)
		}
		return nil
	}

	jasnaRoot := m.sessionJasnaConfig(session).JasnaRoot
	autoUpgrade := m.isAutoUpgradeWorkerEnabled()
	alreadyMandatory := m.isWorkerUpgradeMandatory(session)

	nk, nkErr := nodes.ParseNodeKey(session)
	if nkErr == nil && nk.Provider == nodes.ProviderLocal {
		return m.ensureLocalWorker(ctx, session, wantSHA, jasnaRoot, policy, alreadyMandatory, handleBusy)
	}
	if nkErr == nil && nk.Provider == nodes.ProviderSSH {
		if !m.isTransportReadyForSession(session) {
			return fmt.Errorf("SSH 节点 %s 的传输通道未就绪", session)
		}
		chkCmd := buildSSHWorkerCheckCmdDynamic(wantSHA, jasnaRoot)
		stdout, stderr, err := m.execRemoteShell(ctx, session, chkCmd, nil)
		if err != nil {
			msg := strings.TrimSpace(stderr)
			if msg == "" {
				msg = strings.TrimSpace(stdout)
			}
			if msg != "" {
				return fmt.Errorf("检查 SSH 节点 Worker 失败 (%s): %w", msg, err)
			}
			return fmt.Errorf("检查 SSH 节点 Worker 失败: %w", err)
		}
		if rp := extractWorkerPath(stdout); rp != "" {
			m.setWorkerPathForSession(session, rp)
		}
		if strings.Contains(stdout, workerReadySentinel) {
			m.setWorkerCachedReady(session, wantSHA)
			return nil
		}
		isMissing := strings.Contains(stdout, workerMissingSentinel)
		remoteVer := extractWorkerRemoteVersion(stdout)
		needsMandatory := policy == workerEnsureMandatory || isMissing || alreadyMandatory || !isWorkerVersionCompatible(remoteVer, minRequiredWorkerVersion)
		if busy, detail := extractWorkerBusyDetail(stdout); busy {
			return handleBusy(detail, needsMandatory)
		}
		if !isMissing && policy == workerEnsureAuto && !autoUpgrade && !needsMandatory {
			m.setWorkerManualHold(session, remoteVer)
			return nil
		}
		installCmd := buildSSHWorkerInstallCmdDynamic(jasnaRoot)
		stOut, stErr, iErr := m.execRemoteShell(ctx, session, installCmd, bytes.NewReader(workerbin.Compressed()))
		if rp := extractWorkerPath(stOut); rp != "" {
			m.setWorkerPathForSession(session, rp)
		}
		if iErr != nil {
			msg := strings.TrimSpace(stErr)
			if msg == "" {
				msg = strings.TrimSpace(stOut)
			}
			if msg != "" {
				return fmt.Errorf("部署远端 Worker 失败 (%s): %w", msg, iErr)
			}
			return fmt.Errorf("部署远端 Worker 失败: %w", iErr)
		}
		if busy, detail := extractWorkerBusyDetail(stOut); busy {
			return handleBusy(detail, needsMandatory)
		}
		if strings.Contains(stOut, workerReadySentinel) {
			m.setWorkerCachedReady(session, wantSHA)
			return nil
		}
		return errors.New("向 SSH 节点部署原生控制程序 colab-worker 失败")
	}

	if m.isTransportReadyForSession(session) {
		chkCmd := buildSSHWorkerCheckCmd(wantSHA, jasnaRoot)
		if stdout, _, err := m.execRemoteShell(ctx, session, chkCmd, nil); err == nil {
			if strings.Contains(stdout, workerReadySentinel) {
				m.setWorkerCachedReady(session, wantSHA)
				return nil
			}
			isMissing := strings.Contains(stdout, workerMissingSentinel)
			remoteVer := extractWorkerRemoteVersion(stdout)
			needsMandatory := policy == workerEnsureMandatory || isMissing || alreadyMandatory || !isWorkerVersionCompatible(remoteVer, minRequiredWorkerVersion)
			if busy, detail := extractWorkerBusyDetail(stdout); busy {
				return handleBusy(detail, needsMandatory)
			}
			if isMissing || strings.Contains(stdout, workerOutdatedSentinel) {
				if policy == workerEnsureAuto && !autoUpgrade && !needsMandatory {
					m.setWorkerManualHold(session, remoteVer)
					return nil
				}
				installCmd := buildSSHWorkerInstallCmd(jasnaRoot)
				stOut, stErr, iErr := m.execRemoteShell(ctx, session, installCmd, bytes.NewReader(workerbin.Compressed()))
				if iErr == nil {
					if busy, detail := extractWorkerBusyDetail(stOut); busy {
						return handleBusy(detail, needsMandatory)
					}
					if strings.Contains(stOut, workerReadySentinel) {
						m.setWorkerCachedReady(session, wantSHA)
						return nil
					}
				}
				if iErr != nil && m.logger != nil {
					m.logger.Warn("SSH worker deploy failed, falling back to colab exec", "session", session, "err", iErr, "stderr", strings.TrimSpace(stErr))
				}
			}
		}
	}

	// Fallback via `colab exec`: distinguish missing / ok / outdated / active-task busy via /proc cmdlines + flock locks.
	chkPy := buildPyWorkerCheckScript(wantSHA, jasnaRoot)

	ref, refErr := m.parseSessionRef(session)
	if refErr != nil {
		return refErr
	}
	res, err := m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(chkPy)}, "exec", "-s", ref.SessionName, "--timeout", "20")
	if err != nil {
		return err
	}
	if strings.Contains(res.Stdout, workerReadySentinel) {
		m.setWorkerCachedReady(session, wantSHA)
		return nil
	}
	isMissing := strings.Contains(res.Stdout, workerMissingSentinel)
	remoteVer := extractWorkerRemoteVersion(res.Stdout)
	needsMandatory := policy == workerEnsureMandatory || isMissing || alreadyMandatory || !isWorkerVersionCompatible(remoteVer, minRequiredWorkerVersion)
	if busy, detail := extractWorkerBusyDetail(res.Stdout); busy {
		return handleBusy(detail, needsMandatory)
	}
	if !isMissing && policy == workerEnsureAuto && !autoUpgrade && !needsMandatory {
		m.setWorkerManualHold(session, remoteVer)
		return nil
	}

	b64Gz := base64.StdEncoding.EncodeToString(workerbin.Compressed())
	pushPy := buildPyWorkerPushScript(b64Gz, jasnaRoot)

	pushRes, err := m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(pushPy)}, "exec", "-s", ref.SessionName, "--timeout", "60")
	if err != nil {
		return err
	}
	if busy, detail := extractWorkerBusyDetail(pushRes.Stdout); busy {
		return handleBusy(detail, needsMandatory)
	}
	if !strings.Contains(pushRes.Stdout, workerReadySentinel) {
		return errors.New("向远端部署原生控制程序 colab-worker 失败")
	}
	m.setWorkerCachedReady(session, wantSHA)
	return nil
}

func (m *Manager) execWorker(ctx context.Context, session string, args []string, stdinPayload any, timeoutSec int) (colab.RunResult, error) {
	if err := m.ensureWorker(ctx, session); err != nil {
		return colab.RunResult{}, err
	}

	var stdinBytes []byte
	if stdinPayload != nil {
		switch v := stdinPayload.(type) {
		case []byte:
			stdinBytes = v
		case string:
			stdinBytes = []byte(v)
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				return colab.RunResult{}, err
			}
			stdinBytes = raw
		}
	}

	buildCmdLine := func() string {
		wp := m.workerPathForSession(session)
		quoted := make([]string, 0, len(args)+1)
		quoted = append(quoted, shellQuote(wp))
		for _, a := range args {
			quoted = append(quoted, shellQuote(a))
		}
		return strings.Join(quoted, " ")
	}

	if m.isTransportReadyForSession(session) {
		execCtx := ctx
		var cancel context.CancelFunc
		if timeoutSec > 0 {
			execCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
			defer cancel()
		}
		var (
			stdout, stderr string
			err            error
		)
		nk, nkErr := nodes.ParseNodeKey(session)
		isLocal := nkErr == nil && nk.Provider == nodes.ProviderLocal
		isColab := nkErr != nil || (nk.Provider != nodes.ProviderLocal && nk.Provider != nodes.ProviderSSH)
		runWorkerCmd := func() (string, string, error) {
			if isLocal && m.transport != nil {
				return m.transport.ExecBinary(execCtx, session, m.workerPathForSession(session), args, bytes.NewReader(stdinBytes))
			}
			return m.execRemoteShell(execCtx, session, buildCmdLine(), bytes.NewReader(stdinBytes))
		}
		stdout, stderr, err = runWorkerCmd()
		if err != nil && isUnknownSubcommandResult(colab.RunResult{Stdout: stdout, Stderr: stderr}, err) {
			m.markWorkerUpgradeMandatory(session, "当前操作需要新版 Worker，将在运行中任务结束后自动强制升级")
			upErr := m.ensureWorkerWithPolicy(execCtx, session, workerEnsureMandatory)
			if upErr == nil && m.isWorkerCachedReady(session) {
				stdout, stderr, err = runWorkerCmd()
			} else if upErr == nil && m.isWorkerUpgradeMandatory(session) {
				return colab.RunResult{Stdout: stdout, Stderr: stderr}, errors.New("当前功能需要新版 colab-worker，因检测到旧脚本遗留任务或队列锁繁忙已保护性延后，将在条件满足后自动强制升级（现有任务不受影响）")
			}
		} else if err != nil && (strings.Contains(stderr, "No such file") || strings.Contains(stderr, "not found") || strings.Contains(err.Error(), "127")) {
			m.mu.Lock()
			delete(m.workerReady, session)
			m.mu.Unlock()
			if reErr := m.ensureWorkerWithPolicy(execCtx, session, workerEnsureMandatory); reErr == nil {
				stdout, stderr, err = runWorkerCmd()
			}
		}
		if err == nil {
			return colab.RunResult{Stdout: stdout, Stderr: stderr}, nil
		}
		if isColab && ctx.Err() == nil && strings.TrimSpace(stdout) == "" && strings.TrimSpace(stderr) == "" && m.runner != nil {
			if m.logger != nil {
				m.logger.Warn("SSH execWorker failed, falling back to colab exec", "session", session, "err", err)
			}
		} else {
			msg := strings.TrimSpace(stderr)
			if msg == "" {
				msg = strings.TrimSpace(stdout)
			}
			if msg == "" {
				return colab.RunResult{Stdout: stdout, Stderr: stderr}, err
			}
			return colab.RunResult{Stdout: stdout, Stderr: stderr}, fmt.Errorf("%s: %w", msg, err)
		}
	}

	if nk, err := nodes.ParseNodeKey(session); err == nil && (nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH) {
		return colab.RunResult{}, fmt.Errorf("节点 %s 传输通道不可用", session)
	}

	// Fallback via `colab exec`: run worker binary directly via subprocess.
	cmdSlice := append([]string{workerRemotePath}, args...)
	cmdJSON, _ := json.Marshal(cmdSlice)
	stdinB64 := base64.StdEncoding.EncodeToString(stdinBytes)
	bridgePy := fmt.Sprintf(`import base64, json, subprocess, sys
_cmd = json.loads(%q)
_in = base64.b64decode(%q)
_p = subprocess.run(_cmd, input=_in, capture_output=True)
if _p.stdout:
    sys.stdout.write(_p.stdout.decode("utf-8", errors="replace"))
if _p.returncode != 0:
    msg = (_p.stderr or _p.stdout or b"").decode("utf-8", errors="replace").strip()
    raise RuntimeError(msg or f"colab-worker exited with {_p.returncode}")
`, string(cmdJSON), stdinB64)

	ref, refErr := m.parseSessionRef(session)
	if refErr != nil {
		return colab.RunResult{}, refErr
	}
	tStr := fmt.Sprintf("%d", timeoutSec)
	res, err := m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(bridgePy)}, "exec", "-s", ref.SessionName, "--timeout", tStr)
	if err != nil && isUnknownSubcommandResult(res, err) {
		m.markWorkerUpgradeMandatory(session, "当前操作需要新版 Worker，将在运行中任务结束后自动强制升级")
		upErr := m.ensureWorkerWithPolicy(ctx, session, workerEnsureMandatory)
		if upErr == nil && m.isWorkerCachedReady(session) {
			return m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(bridgePy)}, "exec", "-s", ref.SessionName, "--timeout", tStr)
		}
		if upErr == nil && m.isWorkerUpgradeMandatory(session) {
			return res, errors.New("当前功能需要新版 colab-worker，因检测到旧脚本遗留任务或队列锁繁忙已保护性延后，将在条件满足后自动强制升级（现有任务不受影响）")
		}
	}
	return res, err
}
