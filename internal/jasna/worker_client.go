package jasna

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"colab-web/internal/colab"
	"colab-web/internal/workerbin"
)

const (
	workerRemotePath       = jasnaStateBase + "/colab-worker"
	workerReadySentinel    = "__COLAB_WEB_WORKER_OK__"
	workerMissingSentinel  = "__COLAB_WEB_WORKER_MISSING__"
	workerOutdatedSentinel = "__COLAB_WEB_WORKER_OUTDATED__"
	workerBusySentinel     = "__COLAB_WEB_WORKER_BUSY__"
)

type workerDeployCall struct {
	done chan struct{}
	err  error
}

func (m *Manager) isSSHReady() bool {
	return m.sshPool != nil && m.store != nil && m.store.InspectSSHKeys().Ready
}

func (m *Manager) ensureWorker(ctx context.Context, session string) error {
	return m.ensureWorkerWithOptions(ctx, session, false)
}

func (m *Manager) ensureWorkerWithOptions(ctx context.Context, session string, forceUpgradeWhenIdle bool) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	wantSHA := workerbin.SHA256()

	m.mu.Lock()
	cachedSHA := m.workerReady[session]
	if cachedSHA != "" && cachedSHA == wantSHA {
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
			if forceUpgradeWhenIdle {
				m.mu.Lock()
				pending := m.workerUpgradePending[session]
				readyNow := m.workerReady[session] == wantSHA
				m.mu.Unlock()
				if !readyNow && pending != "" {
					return errors.New("当前有正在执行的任务，为避免正在运行的 Jasna 任务失控或损毁，已拒绝热替换远端 Worker；请等待任务完成后再试")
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

	err := m.checkAndDeployWorker(ctx, session, wantSHA, forceUpgradeWhenIdle)

	m.mu.Lock()
	if cur, ok := m.workerDeploying[session]; ok && cur == call {
		delete(m.workerDeploying, session)
	}
	m.mu.Unlock()
	call.err = err
	close(call.done)
	return err
}

func (m *Manager) setWorkerCachedReady(session, sha string) {
	m.mu.Lock()
	m.workerReady[session] = sha
	if m.workerUpgradePending != nil {
		delete(m.workerUpgradePending, session)
	}
	m.mu.Unlock()
}

func (m *Manager) setWorkerUpgradeDeferred(session, reason string) {
	m.mu.Lock()
	delete(m.workerReady, session)
	if m.workerUpgradePending == nil {
		m.workerUpgradePending = make(map[string]string)
	}
	m.workerUpgradePending[session] = reason
	m.mu.Unlock()
}

func extractWorkerBusyDetail(stdout string) (bool, string) {
	for _, ln := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		idx := strings.Index(ln, workerBusySentinel)
		if idx < 0 {
			continue
		}
		rest := ln[idx+len(workerBusySentinel):]
		if strings.HasPrefix(rest, ":") {
			return true, strings.TrimSpace(rest[1:])
		}
		return true, ""
	}
	return false, ""
}

func (m *Manager) checkAndDeployWorker(ctx context.Context, session, wantSHA string, forceUpgradeWhenIdle bool) error {
	handleBusy := func(detail string) error {
		detail = strings.TrimSpace(detail)
		reason := "检测到运行中任务，已延后升级远端 Worker（任务结束后自动完成，当前任务不受影响）"
		errMsg := "当前有任务正在执行中，为避免正在运行的 Jasna 任务失控或损毁，已拒绝热替换远端 Worker；请等待任务完成后再试"
		if detail != "" {
			reason = fmt.Sprintf("检测到运行中任务（%s），已延后升级远端 Worker（任务结束后自动完成，当前任务不受影响）", detail)
			errMsg = fmt.Sprintf("当前有任务正在执行中（%s），为避免正在运行的 Jasna 任务失控或损毁，已拒绝热替换远端 Worker；请等待任务完成后再试", detail)
		}
		m.setWorkerUpgradeDeferred(session, reason)
		if forceUpgradeWhenIdle {
			return errors.New(errMsg)
		}
		return nil
	}

	if m.isSSHReady() {
		chkCmd := fmt.Sprintf(
			"P=%s; WANT=%s; "+
				"if [ ! -x \"$P\" ]; then echo %s; "+
				"elif sha256sum \"$P\" 2>/dev/null | grep -q \"^$WANT \"; then echo %s; "+
				"else "+
				"BUSY_DETAIL=\"\"; "+
				"if [ -d /proc ]; then "+
				"for _cf in /proc/[0-9]*/cmdline; do "+
				"[ -r \"$_cf\" ] || continue; "+
				"_pid=\"${_cf#/proc/}\"; _pid=\"${_pid%%/cmdline}\"; "+
				"[ \"$_pid\" = \"$$\" ] || [ \"$_pid\" = \"$PPID\" ] && continue; "+
				"_cmd=\"$(tr '\\000\\r\\n' '   ' < \"$_cf\" 2>/dev/null)\"; "+
				"[ -z \"$_cmd\" ] && continue; "+
				"case \"$_cmd\" in *%s*) continue ;; esac; "+
				"_arg0=\"${_cmd%% *}\"; _base=\"${_arg0##*/}\"; "+
				"case \"$_base\" in "+
				"tmux|tmux:*) continue ;; "+
				"colab-worker) case \"$_cmd\" in *\" task-run\"*|*\" deploy-run\"*|*\" download-run\"*|*\" retry-upload-run\"*) BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break ;; esac ;; "+
				"jasna) case \"$_cmd\" in *\" run\"*|*\" trial\"*|*\" --input\"*|*\" -i \"*|*\" --output\"*|*\" --online\"*) BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break ;; esac ;; "+
				"sh|bash|dash|zsh|python|python3|python3.*) case \"$_cmd\" in *\"jasna.sh\"*|*\"run_task.sh\"*|*\"run_batch_queue.py\"*|*\"run_download.py\"*) BUSY_DETAIL=\"PID $_pid: $(printf '%%.100s' \"$_cmd\")\"; break ;; esac ;; "+
				"esac; "+
				"done; "+
				"fi; "+
				"if [ -n \"$BUSY_DETAIL\" ]; then printf '%%s:%%s\\n' %s \"$BUSY_DETAIL\"; else echo %s; fi; "+
				"fi",
			shellQuote(workerRemotePath),
			shellQuote(wantSHA),
			workerMissingSentinel,
			workerReadySentinel,
			workerBusySentinel,
			workerBusySentinel,
			workerOutdatedSentinel,
		)
		if stdout, _, err := m.sshPool.Exec(ctx, session, chkCmd, nil); err == nil {
			if strings.Contains(stdout, workerReadySentinel) {
				m.setWorkerCachedReady(session, wantSHA)
				return nil
			}
			if busy, detail := extractWorkerBusyDetail(stdout); busy {
				return handleBusy(detail)
			}
			if strings.Contains(stdout, workerMissingSentinel) || strings.Contains(stdout, workerOutdatedSentinel) {
				installCmd := fmt.Sprintf(
					"set -e; mkdir -p %s; TMP=%s/.colab-worker.tmp.$$; trap 'rm -f -- \"$TMP\"' ERR; gzip -dc > \"$TMP\"; chmod 700 \"$TMP\"; mv -f -- \"$TMP\" %s; echo %s",
					shellQuote(jasnaStateBase),
					shellQuote(jasnaStateBase),
					shellQuote(workerRemotePath),
					workerReadySentinel,
				)
				stOut, stErr, iErr := m.sshPool.Exec(ctx, session, installCmd, bytes.NewReader(workerbin.Compressed()))
				if iErr == nil && strings.Contains(stOut, workerReadySentinel) {
					m.setWorkerCachedReady(session, wantSHA)
					return nil
				}
				if iErr != nil && m.logger != nil {
					m.logger.Warn("SSH worker deploy failed, falling back to colab exec", "session", session, "err", iErr, "stderr", strings.TrimSpace(stErr))
				}
			}
		}
	}

	// Fallback via `colab exec`: distinguish missing / ok / outdated / active-task busy via /proc cmdlines.
	chkPy := fmt.Sprintf(`import hashlib, os
_p = %q
_want = %q
_busy_tag = %q
if not (os.path.isfile(_p) and os.access(_p, os.X_OK)):
    print(%q)
else:
    _h = hashlib.sha256()
    with open(_p, "rb") as _f:
        for _c in iter(lambda: _f.read(65536), b""):
            _h.update(_c)
    if _h.hexdigest() == _want:
        print(%q)
    else:
        _busy_detail = ""
        _self_pids = {str(os.getpid()), str(os.getppid())}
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
                    if _busy_tag in _cmd:
                        continue
                    _base = os.path.basename(_parts[0])
                    if _base == "tmux" or _base.startswith("tmux:"):
                        continue
                    _sub = _parts[1] if len(_parts) > 1 else ""
                    _matched = (
                        (_base == "colab-worker" and _sub in ("task-run", "deploy-run", "download-run", "retry-upload-run"))
                        or (_base == "jasna" and (_sub in ("run", "trial") or any(a in ("--input", "-i", "--output", "-o", "--online") or a.startswith(("--input=", "--output=")) for a in _parts[1:])))
                        or ((_base in ("sh", "bash", "dash", "zsh") or _base.startswith("python")) and any(_k in _cmd for _k in ("jasna.sh", "run_task.sh", "run_batch_queue.py", "run_download.py")))
                    )
                    if _matched:
                        _busy_detail = f"PID {_ent}: {_cmd[:100]}"
                        break
                except Exception:
                    pass
        if _busy_detail:
            print(f"{_busy_tag}:{_busy_detail}")
        else:
            print(%q)
`, workerRemotePath, wantSHA, workerBusySentinel, workerMissingSentinel, workerReadySentinel, workerOutdatedSentinel)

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
	if busy, detail := extractWorkerBusyDetail(res.Stdout); busy {
		return handleBusy(detail)
	}

	b64Gz := base64.StdEncoding.EncodeToString(workerbin.Compressed())
	pushPy := fmt.Sprintf(`import base64, gzip, os, tempfile
_p = %q
_dir = os.path.dirname(_p)
os.makedirs(_dir, exist_ok=True)
_raw = gzip.decompress(base64.b64decode(%q))
_fd, _tmp = tempfile.mkstemp(prefix=".colab-worker.", dir=_dir)
try:
    with os.fdopen(_fd, "wb") as _f:
        _f.write(_raw)
    os.chmod(_tmp, 0o700)
    os.replace(_tmp, _p)
except Exception:
    try:
        os.unlink(_tmp)
    except Exception:
        pass
    raise
print(%q)
`, workerRemotePath, b64Gz, workerReadySentinel)

	pushRes, err := m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(pushPy)}, "exec", "-s", ref.SessionName, "--timeout", "60")
	if err != nil {
		return err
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

	if m.isSSHReady() {
		quoted := make([]string, 0, len(args)+1)
		quoted = append(quoted, shellQuote(workerRemotePath))
		for _, a := range args {
			quoted = append(quoted, shellQuote(a))
		}
		cmdLine := strings.Join(quoted, " ")
		stdout, stderr, err := m.sshPool.Exec(ctx, session, cmdLine, bytes.NewReader(stdinBytes))
		if err != nil && (strings.Contains(stderr, "No such file") || strings.Contains(stderr, "not found") || strings.Contains(err.Error(), "127")) {
			m.mu.Lock()
			delete(m.workerReady, session)
			m.mu.Unlock()
			if reErr := m.ensureWorker(ctx, session); reErr == nil {
				stdout, stderr, err = m.sshPool.Exec(ctx, session, cmdLine, bytes.NewReader(stdinBytes))
			}
		}
		if err != nil {
			msg := strings.TrimSpace(stderr)
			if msg == "" {
				msg = strings.TrimSpace(stdout)
			}
			if msg == "" {
				msg = err.Error()
			}
			return colab.RunResult{Stdout: stdout, Stderr: stderr}, errors.New(msg)
		}
		return colab.RunResult{Stdout: stdout, Stderr: stderr}, nil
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
	return m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(bridgePy)}, "exec", "-s", ref.SessionName, "--timeout", tStr)
}
