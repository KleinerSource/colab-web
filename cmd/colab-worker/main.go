package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	workerVersion = "1.3.0"

	overviewSentinel       = "__COLAB_WEB_JASNA_OVERVIEW__"
	logsSentinel           = "__COLAB_WEB_JASNA_LOGS__"
	submitSentinel         = "__COLAB_WEB_JASNA_SUBMIT__"
	startSentinel          = "__COLAB_WEB_JASNA_START__"
	resumeSentinel         = "__COLAB_WEB_JASNA_RESUME__"
	reorderSentinel        = "__COLAB_WEB_JASNA_REORDER__"
	upgradeSentinel        = "__COLAB_WEB_WORKER_UPGRADE__"
	downloadSubmitSentinel = "__COLAB_WEB_DOWNLOAD_SUBMIT__"
	downloadsListSentinel  = "__COLAB_WEB_DOWNLOADS_LIST__"
	downloadLogsSentinel   = "__COLAB_WEB_DOWNLOAD_LOGS__"

	deployTmuxName = "cw_jasna_deploy"
	deployTabID    = "jasna_deploy"
)

var (
	stateBase         = "/tmp/colab-web-jasna"
	downloadStateBase = "/tmp/colab-web-downloads"
)

func envProbeCachePath() string {
	return filepath.Join(stateBase, "env_probe_cache.json")
}

func queueLockPath() string {
	return filepath.Join(stateBase, "queue.lock")
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: colab-worker <subcommand> [args]")
		os.Exit(2)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "version":
		fmt.Println("colab-worker " + workerVersion)
	case "deploy-start":
		err = cmdDeployStart()
	case "deploy-run":
		err = cmdDeployRun()
	case "activate":
		err = cmdActivate()
	case "test-upload":
		err = cmdTestUpload()
	case "task-submit":
		err = cmdTaskSubmit()
	case "task-run":
		err = cmdTaskRun(args)
	case "post-export-hook":
		err = cmdPostExportHook(args)
	case "queue-start":
		err = cmdQueueStart(args)
	case "queue-resume":
		err = cmdQueueResume(args)
	case "queue-reorder":
		err = cmdQueueReorder()
	case "queue-dispatch":
		err = cmdQueueDispatch(args)
	case "task-cancel":
		err = cmdTaskCancel(args)
	case "task-delete":
		err = cmdTaskDelete(args)
	case "task-logs":
		err = cmdTaskLogs(args)
	case "confirm":
		err = cmdConfirm(args)
	case "overview":
		err = cmdOverview(args)
	case "watch":
		err = cmdWatch(args)
	case "logs-watch":
		err = cmdLogsWatch(args)
	case "upgrade-worker":
		err = cmdUpgradeWorker(args)
	case "retry-upload-start":
		err = cmdRetryUploadStart()
	case "retry-upload-run":
		err = cmdRetryUploadRun(args)
	case "download-submit":
		err = cmdDownloadSubmit()
	case "download-run":
		err = cmdDownloadRun(args)
	case "download-list":
		err = cmdDownloadList()
	case "download-logs":
		err = cmdDownloadLogs(args)
	case "download-cancel":
		err = cmdDownloadCancel(args)
	case "download-delete":
		err = cmdDownloadDelete(args)
	default:
		err = fmt.Errorf("unknown subcommand: %s", sub)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func utcNow() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func clampMaxConc(v int) int {
	if v <= 0 || v > 3 {
		return 3
	}
	return v
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func loadJSON(p string, dst any) error {
	raw, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func writeFileAtomic(p string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp_*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func saveJSONAtomic(p string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return writeFileAtomic(p, append(raw, '\n'), 0o600)
}

func appendLog(logPath, msg string) {
	if logPath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(strings.TrimRight(msg, "\r\n") + "\n")
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isExecFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && (st.Mode()&0o111) != 0
}

func selfExePath() string {
	canonical := filepath.Join(stateBase, "colab-worker")
	if isExecFile(canonical) {
		return canonical
	}
	exe, err := os.Executable()
	if err == nil && exe != "" {
		exe = strings.TrimSuffix(exe, " (deleted)")
		if resolved, err2 := filepath.EvalSymlinks(exe); err2 == nil && resolved != "" {
			return strings.TrimSuffix(resolved, " (deleted)")
		}
		return exe
	}
	return canonical
}

func hasCmd(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func tmuxAlive(name string) bool {
	if name == "" || !hasCmd("tmux") {
		return false
	}
	return exec.Command("tmux", "has-session", "-t", "="+name).Run() == nil
}

func ensureTmux() error {
	if hasCmd("tmux") {
		return nil
	}
	cmd := exec.Command("bash", "-lc", "DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("安装 tmux 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func listRunningJasna(excludeSession string) []string {
	if !hasCmd("tmux") {
		return nil
	}
	out, err := exec.Command("tmux", "list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		return nil
	}
	var res []string
	for _, row := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(row)
		if !strings.HasPrefix(s, "cw_jasna_") || s == deployTmuxName {
			continue
		}
		if excludeSession != "" && s == excludeSession {
			continue
		}
		res = append(res, s)
	}
	return res
}

func listRunningDownloadTmux() []string {
	if !hasCmd("tmux") {
		return nil
	}
	out, err := exec.Command("tmux", "list-sessions", "-F", "#{session_name}").Output()
	if err != nil {
		return nil
	}
	var res []string
	for _, row := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(row)
		if strings.HasPrefix(s, "cw_dl_") {
			res = append(res, s)
		}
	}
	return res
}

func isDeployRunning() bool {
	return tmuxAlive(deployTmuxName)
}

func launchTmux(tmuxName string, historyLimit int, envPairs []string, cmdArgs ...string) error {
	if len(cmdArgs) == 0 {
		return errors.New("launchTmux: empty command")
	}
	tmuxArgs := []string{
		"new-session", "-d", "-s", tmuxName, "-x", "120", "-y", "34",
	}
	if len(envPairs) > 0 {
		tmuxArgs = append(tmuxArgs, "env")
		tmuxArgs = append(tmuxArgs, envPairs...)
	}
	tmuxArgs = append(tmuxArgs, cmdArgs...)
	if out, err := exec.Command("tmux", tmuxArgs...).CombinedOutput(); err != nil {
		return fmt.Errorf("启动 tmux 会话 %s 失败: %v (%s)", tmuxName, err, strings.TrimSpace(string(out)))
	}
	_ = exec.Command("tmux", "set-option", "-t", "="+tmuxName, "status", "off").Run()
	if historyLimit > 0 {
		_ = exec.Command("tmux", "set-option", "-t", "="+tmuxName, "history-limit", fmt.Sprintf("%d", historyLimit)).Run()
	}
	_ = exec.Command("tmux", "set-option", "-t", "="+tmuxName, "mouse", "off").Run()
	return nil
}

func captureTmuxPane(tmuxName string, startLine int) string {
	if !tmuxAlive(tmuxName) {
		return ""
	}
	out, err := exec.Command("tmux", "capture-pane", "-p", "-t", "="+tmuxName, "-S", fmt.Sprintf("%d", startLine)).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func normalizeSuffix(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, ".") {
		return "." + s
	}
	return s
}

func renameFileWithSuffix(filePath, uploadSuffix string, logFn func(string)) (string, error) {
	suf := normalizeSuffix(uploadSuffix)
	if suf == "" {
		return filePath, nil
	}
	dir := filepath.Dir(filePath)
	base := filepath.Base(filePath)
	var renamedBase string
	if base != suf && strings.HasSuffix(base, suf) {
		renamedBase = base
	} else if strings.HasPrefix(base, ".") && !strings.Contains(base[1:], ".") {
		renamedBase = base + suf
	} else if dot := strings.LastIndex(base, "."); dot >= 0 {
		renamedBase = base[:dot] + suf
	} else {
		renamedBase = base + suf
	}
	renamedFile := filepath.Join(dir, renamedBase)
	if filePath != renamedFile {
		if err := os.Rename(filePath, renamedFile); err != nil {
			return filePath, err
		}
		if logFn != nil {
			logFn(fmt.Sprintf("[colab-web] 上传 Google Drive 前已重命名后缀为 %s: %s", suf, renamedFile))
		}
	}
	return renamedFile, nil
}
