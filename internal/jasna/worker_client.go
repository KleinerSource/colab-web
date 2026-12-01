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

func (m *Manager) checkAndDeployWorker(ctx context.Context, session, wantSHA string, forceUpgradeWhenIdle bool) error {
	handleBusy := func() error {
		reason := "检测到运行中任务，已延后升级远端 Worker（任务结束后自动完成，当前任务不受影响）"
		m.setWorkerUpgradeDeferred(session, reason)
		if forceUpgradeWhenIdle {
			return errors.New("当前有任务正在执行中，为避免正在运行的 Jasna 任务失控或损毁，已拒绝热替换远端 Worker；请等待任务完成后再试")
		}
		return nil
	}

	if m.isSSHReady() {
		chkCmd := fmt.Sprintf(
			"P=%s; WANT=%s; "+
				"if [ ! -x \"$P\" ]; then echo %s; "+
				"elif sha256sum \"$P\" 2>/dev/null | grep -q \"^$WANT \"; then echo %s; "+
				"else "+
				"BUSY=0; "+
				"if command -v tmux >/dev/null 2>&1 && tmux list-sessions -F '#{session_name}' 2>/dev/null | grep -qE '^cw_(jasna_|dl_)'; then BUSY=1; fi; "+
				"if [ \"$BUSY\" = 0 ] && pgrep -f 'colab-worker (task-run|deploy-run|download-run|retry-upload-run)' >/dev/null 2>&1; then BUSY=1; fi; "+
				"if [ \"$BUSY\" = 1 ]; then echo %s; else echo %s; fi; "+
				"fi",
			shellQuote(workerRemotePath),
			shellQuote(wantSHA),
			workerMissingSentinel,
			workerReadySentinel,
			workerBusySentinel,
			workerOutdatedSentinel,
		)
		if stdout, _, err := m.sshPool.Exec(ctx, session, chkCmd, nil); err == nil {
			switch {
			case strings.Contains(stdout, workerReadySentinel):
				m.setWorkerCachedReady(session, wantSHA)
				return nil
			case strings.Contains(stdout, workerBusySentinel):
				return handleBusy()
			case strings.Contains(stdout, workerMissingSentinel), strings.Contains(stdout, workerOutdatedSentinel):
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

	// Fallback via `colab exec`: distinguish missing / ok / outdated / busy before replacing an active worker.
	chkPy := fmt.Sprintf(`import hashlib, os, shutil, subprocess
_p = %q
_want = %q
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
        _busy = False
        if shutil.which("tmux"):
            _ls = subprocess.run(["tmux", "list-sessions", "-F", "#{session_name}"], capture_output=True, text=True)
            if _ls.returncode == 0:
                for _row in _ls.stdout.splitlines():
                    _s = _row.strip()
                    if _s.startswith("cw_jasna_") or _s.startswith("cw_dl_"):
                        _busy = True
                        break
        if not _busy and os.path.isdir("/proc"):
            for _ent in os.listdir("/proc"):
                if not _ent.isdigit():
                    continue
                try:
                    with open(f"/proc/{_ent}/cmdline", "rb") as _cf:
                        _cmd = _cf.read().decode("utf-8", errors="ignore").replace("\x00", " ")
                    if "colab-worker " in _cmd and any(_k in _cmd for _k in ("task-run", "deploy-run", "download-run", "retry-upload-run")):
                        _busy = True
                        break
                except Exception:
                    pass
        print(%q if _busy else %q)
`, workerRemotePath, wantSHA, workerMissingSentinel, workerReadySentinel, workerBusySentinel, workerOutdatedSentinel)

	res, err := m.runner.Run(ctx, colab.RunOptions{Stdin: strings.NewReader(chkPy)}, "exec", "-s", session, "--timeout", "20")
	if err != nil {
		return err
	}
	if strings.Contains(res.Stdout, workerReadySentinel) {
		m.setWorkerCachedReady(session, wantSHA)
		return nil
	}
	if strings.Contains(res.Stdout, workerBusySentinel) {
		return handleBusy()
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

	pushRes, err := m.runner.Run(ctx, colab.RunOptions{Stdin: strings.NewReader(pushPy)}, "exec", "-s", session, "--timeout", "60")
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

	tStr := fmt.Sprintf("%d", timeoutSec)
	return m.runner.Run(ctx, colab.RunOptions{Stdin: strings.NewReader(bridgePy)}, "exec", "-s", session, "--timeout", tStr)
}
