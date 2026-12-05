package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	workerVersion = "2.3.8"

	overviewSentinel       = "__COLAB_WEB_JASNA_OVERVIEW__"
	logsSentinel           = "__COLAB_WEB_JASNA_LOGS__"
	submitSentinel         = "__COLAB_WEB_JASNA_SUBMIT__"
	startSentinel          = "__COLAB_WEB_JASNA_START__"
	resumeSentinel         = "__COLAB_WEB_JASNA_RESUME__"
	reorderSentinel        = "__COLAB_WEB_JASNA_REORDER__"
	upgradeSentinel        = "__COLAB_WEB_WORKER_UPGRADE__"
	deployUpToDateSentinel = "__DEPLOY_UP_TO_DATE__"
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

func init() {
	if uid := os.Geteuid(); uid > 0 {
		stateBase = fmt.Sprintf("/tmp/jasna-worker-%d/jasna", uid)
		downloadStateBase = fmt.Sprintf("/tmp/jasna-worker-%d/downloads", uid)
	}
}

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
	case "preflight":
		err = cmdPreflight()
	case "deploy-start":
		err = cmdDeployStart()
	case "deploy-run":
		err = cmdDeployRun()
	case "activate":
		err = cmdActivate()
	case "test-upload":
		err = cmdTestUpload()
	case "sync-rclone":
		err = cmdSyncRclone()
	case "read-rclone":
		err = cmdReadRclone()
	case "rclone-about":
		err = cmdRcloneAbout()
	case "rclone-list":
		err = cmdRcloneList()
	case "rclone-delete":
		err = cmdRcloneDelete()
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
	pm := detectPackageManager()
	installCmd := buildPkgInstallCommand(pm, []string{"tmux"}, !isRootUser())
	if !isRootUser() {
		if !hasCmd("sudo") || exec.Command("sudo", "-n", "true").Run() != nil {
			return fmt.Errorf("未检测到 tmux，且当前非 root 用户无免密 sudo 权限。请在服务器执行: %s", installCmd)
		}
		if pm == "apt-get" {
			installCmd = "sudo -n apt-get update -qq && sudo -n DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux"
		} else {
			installCmd = strings.Replace(installCmd, "sudo ", "sudo -n ", -1)
		}
	} else if pm == "apt-get" {
		installCmd = "DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux"
	}
	if pm == "none" {
		return errors.New("未检测到 tmux 且无法识别系统包管理器，请手动安装 tmux")
	}
	cmd := exec.Command("bash", "-lc", installCmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("安装 tmux 失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func hasChildProcess(pid int) bool {
	if pid <= 0 {
		return false
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, ent := range entries {
		name := ent.Name()
		if !ent.IsDir() || len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		raw, err := os.ReadFile("/proc/" + name + "/stat")
		if err != nil {
			continue
		}
		st := string(raw)
		rp := strings.LastIndex(st, ")")
		if rp < 0 || rp+2 >= len(st) {
			continue
		}
		fields := strings.Fields(st[rp+2:])
		if len(fields) >= 2 {
			if ppid, err := strconv.Atoi(fields[1]); err == nil && ppid == pid {
				return true
			}
		}
	}
	return false
}

func parsePaneBusyLine(line string, hasChildren func(int) bool) bool {
	parts := strings.Split(strings.TrimSpace(line), "|")
	if len(parts) < 3 {
		return true
	}
	if parts[0] == "1" {
		return false
	}
	cmd := strings.TrimPrefix(strings.TrimSpace(parts[1]), "-")
	switch cmd {
	case "", "bash", "sh", "dash", "zsh", "fish", "ash":
		if pid, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && hasChildren != nil {
			return hasChildren(pid)
		}
		return false
	default:
		return true
	}
}

func isTaskCmdline(cmdline string) bool {
	fields := strings.Fields(cmdline)
	if len(fields) == 0 {
		return false
	}
	base := filepath.Base(fields[0])
	if base == "tmux" || strings.HasPrefix(base, "tmux:") {
		return false
	}
	sub := ""
	if len(fields) > 1 {
		sub = fields[1]
	}
	switch {
	case base == "colab-worker":
		return sub == "task-run" || sub == "deploy-run" || sub == "download-run" || sub == "retry-upload-run"
	case base == "jasna":
		return !isReadOnlyJasnaProbeArgs(fields[1:])
	case base == "sh" || base == "bash" || base == "dash" || base == "zsh" || strings.HasPrefix(base, "python"):
		for _, pat := range []string{"jasna.sh", "run_task.sh", "run_batch_queue.py", "run_download.py", "run_deploy.sh"} {
			if strings.Contains(cmdline, pat) {
				return true
			}
		}
	}
	return false
}

func paneTreeHasTaskProcess(rootPID int) bool {
	if rootPID <= 0 {
		return false
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	children := make(map[int][]int)
	cmdlines := make(map[int]string)
	for _, ent := range entries {
		name := ent.Name()
		if !ent.IsDir() || len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		pid, convErr := strconv.Atoi(name)
		if convErr != nil || pid <= 0 {
			continue
		}
		if raw, sErr := os.ReadFile("/proc/" + name + "/stat"); sErr == nil {
			st := string(raw)
			if rp := strings.LastIndex(st, ")"); rp >= 0 && rp+2 < len(st) {
				fields := strings.Fields(st[rp+2:])
				if len(fields) >= 2 {
					if ppid, pErr := strconv.Atoi(fields[1]); pErr == nil && ppid > 0 {
						children[ppid] = append(children[ppid], pid)
					}
				}
			}
		}
		if rawCmd, cErr := os.ReadFile("/proc/" + name + "/cmdline"); cErr == nil && len(rawCmd) > 0 {
			cmdlines[pid] = strings.ReplaceAll(strings.TrimRight(string(rawCmd), "\x00"), "\x00", " ")
		}
	}
	visited := map[int]bool{rootPID: true}
	queue := []int{rootPID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if isTaskCmdline(cmdlines[cur]) {
			return true
		}
		for _, ch := range children[cur] {
			if !visited[ch] {
				visited[ch] = true
				queue = append(queue, ch)
			}
		}
	}
	return false
}

func isTmuxSessionRunningTask(sessionName string) bool {
	if !tmuxAlive(sessionName) {
		return false
	}
	out, err := exec.Command("tmux", "list-panes", "-t", "="+sessionName, "-F", "#{pane_dead}|#{pane_current_command}|#{pane_pid}").Output()
	if err != nil {
		return false
	}
	for _, ln := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		parts := strings.Split(strings.TrimSpace(ln), "|")
		if len(parts) < 3 || parts[0] == "1" {
			continue
		}
		if pid, pErr := strconv.Atoi(strings.TrimSpace(parts[2])); pErr == nil && paneTreeHasTaskProcess(pid) {
			return true
		}
	}
	return false
}

func isTmuxSessionBusy(sessionName string) bool {
	if !tmuxAlive(sessionName) {
		return false
	}
	out, err := exec.Command("tmux", "list-panes", "-t", "="+sessionName, "-F", "#{pane_dead}|#{pane_current_command}|#{pane_pid}").Output()
	if err != nil {
		return true
	}
	for _, ln := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		if parsePaneBusyLine(ln, hasChildProcess) {
			return true
		}
	}
	return false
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
		if !isTmuxSessionBusy(s) {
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
		if strings.HasPrefix(s, "cw_dl_") && isTmuxSessionBusy(s) {
			res = append(res, s)
		}
	}
	return res
}

func isDeployRunning() bool {
	return isTmuxSessionBusy(deployTmuxName)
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
	out, err := exec.Command("tmux", "capture-pane", "-p", "-J", "-t", "="+tmuxName, "-S", fmt.Sprintf("%d", startLine)).Output()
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
			logFn(fmt.Sprintf("[jasna-studio] 上传 Google Drive 前已重命名后缀为 %s: %s", suf, renamedFile))
		}
	}
	return renamedFile, nil
}
