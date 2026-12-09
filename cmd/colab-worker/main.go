package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	workerVersion       = "2.7.0"
	maxWorkerConcurrent = 24

	overviewSentinel             = "__COLAB_WEB_JASNA_OVERVIEW__"
	logsSentinel                 = "__COLAB_WEB_JASNA_LOGS__"
	submitSentinel               = "__COLAB_WEB_JASNA_SUBMIT__"
	startSentinel                = "__COLAB_WEB_JASNA_START__"
	resumeSentinel               = "__COLAB_WEB_JASNA_RESUME__"
	reorderSentinel              = "__COLAB_WEB_JASNA_REORDER__"
	uploadUpdateSentinel         = "__COLAB_WEB_JASNA_UPLOAD_UPDATED__"
	upgradeSentinel              = "__COLAB_WEB_WORKER_UPGRADE__"
	deployUpToDateSentinel       = "__DEPLOY_UP_TO_DATE__"
	deployCancelSentinel         = "__COLAB_WEB_JASNA_DEPLOY_CANCEL__"
	downloadSubmitSentinel       = "__COLAB_WEB_DOWNLOAD_SUBMIT__"
	downloadsListSentinel        = "__COLAB_WEB_DOWNLOADS_LIST__"
	downloadLogsSentinel         = "__COLAB_WEB_DOWNLOAD_LOGS__"
	rcloneTransferSubmitSentinel = "__COLAB_WEB_RCLONE_TRANSFER_SUBMIT__"
	rcloneTransferListSentinel   = "__COLAB_WEB_RCLONE_TRANSFER_LIST__"
	rcloneTransferLogsSentinel   = "__COLAB_WEB_RCLONE_TRANSFER_LOGS__"

	deployTmuxName = "cw_jasna_deploy"
	deployTabID    = "jasna_deploy"
)

var (
	stateBase         = "/tmp/colab-web-jasna"
	downloadStateBase = "/tmp/colab-web-downloads"
	transferStateBase = "/tmp/colab-web-transfers"
)

func init() {
	if uid := os.Geteuid(); uid > 0 {
		stateBase = fmt.Sprintf("/tmp/jasna-worker-%d/jasna", uid)
		downloadStateBase = fmt.Sprintf("/tmp/jasna-worker-%d/downloads", uid)
		transferStateBase = fmt.Sprintf("/tmp/jasna-worker-%d/transfers", uid)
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
	case "deploy-cancel":
		err = cmdDeployCancel(args)
	case "activate":
		err = cmdActivate()
	case "deactivate-key":
		err = cmdDeactivateKey()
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
	case "rclone-mkdir":
		err = cmdRcloneMkdir()
	case "rclone-rename":
		err = cmdRcloneRename()
	case "rclone-transfer-submit":
		err = cmdRcloneTransferSubmit()
	case "rclone-transfer-run":
		err = cmdRcloneTransferRun(args)
	case "rclone-transfer-list":
		err = cmdRcloneTransferList()
	case "rclone-transfer-cancel":
		err = cmdRcloneTransferCancel()
	case "rclone-transfer-delete":
		err = cmdRcloneTransferDelete()
	case "rclone-transfer-logs":
		err = cmdRcloneTransferLogs()
	case "rclone-oauth-start":
		err = cmdRcloneOAuthStart()
	case "rclone-oauth-daemon":
		err = cmdRcloneOAuthDaemon(args)
	case "rclone-oauth-complete":
		err = cmdRcloneOAuthComplete()
	case "rclone-oauth-cancel":
		err = cmdRcloneOAuthCancel()
	case "task-submit":
		err = cmdTaskSubmit()
	case "task-update-upload":
		err = cmdTaskUpdateUpload()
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
	if v <= 0 {
		return 3
	}
	if v > maxWorkerConcurrent {
		return maxWorkerConcurrent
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

func isDriveMountSubpath(p string) bool {
	norm := strings.TrimRight(path.Clean(filepath.ToSlash(strings.TrimSpace(p))), "/")
	return norm == "/content/drive" || strings.HasPrefix(norm, "/content/drive/")
}

func isGoogleDriveMounted() bool {
	return isMountPoint("/content/drive") || dirExists("/content/drive/MyDrive")
}

func ensureDirReady(raw string, perm os.FileMode) (string, error) {
	dir := expandHomeTilde(raw)
	if dir == "" {
		return "", nil
	}
	if isDriveMountSubpath(dir) && !isGoogleDriveMounted() {
		return "", errors.New("/content/drive 尚未挂载，拒绝在未挂载目录中自动创建路径: " + dir)
	}
	if st, err := os.Stat(dir); err == nil {
		if !st.IsDir() {
			return "", fmt.Errorf("路径已存在但不是目录: %s", dir)
		}
		return dir, nil
	}
	if perm == 0 {
		perm = 0o755
	}
	if err := os.MkdirAll(dir, perm); err != nil {
		return "", err
	}
	return dir, nil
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

func listComputeJasnaSessions(excludeSession string) []string {
	sessions := listRunningJasna(excludeSession)
	if len(sessions) == 0 {
		return nil
	}
	var res []string
	for _, s := range sessions {
		tid := strings.TrimPrefix(s, "cw_")
		var st TaskStatus
		if loadJSON(filepath.Join(stateBase, tid, "status.json"), &st) == nil && !isTaskOccupyingComputeSlot(st) {
			continue
		}
		res = append(res, s)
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
	baseArgs := []string{
		"new-session", "-d", "-s", tmuxName, "-x", "120", "-y", "34",
	}
	if len(envPairs) > 0 {
		baseArgs = append(baseArgs, "env")
		baseArgs = append(baseArgs, envPairs...)
	}
	baseArgs = append(baseArgs, cmdArgs...)

	var out []byte
	var err error
	if historyLimit > 0 {
		chainedArgs := append(
			[]string{"start-server", ";", "set-option", "-g", "history-limit", fmt.Sprintf("%d", historyLimit), ";"},
			baseArgs...,
		)
		out, err = exec.Command("tmux", chainedArgs...).CombinedOutput()
	}
	if historyLimit <= 0 || err != nil {
		out, err = exec.Command("tmux", baseArgs...).CombinedOutput()
	}
	if err != nil {
		return fmt.Errorf("启动 tmux 会话 %s 失败: %v (%s)", tmuxName, err, strings.TrimSpace(string(out)))
	}
	_ = exec.Command("tmux", "set-option", "-t", "="+tmuxName, "status", "off").Run()
	if historyLimit > 0 {
		_ = exec.Command("tmux", "set-option", "-t", "="+tmuxName, "history-limit", fmt.Sprintf("%d", historyLimit)).Run()
	}
	_ = exec.Command("tmux", "set-option", "-t", "="+tmuxName, "mouse", "on").Run()
	_ = exec.Command("tmux", "set-option", "-s", "set-clipboard", "on").Run()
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
	filePath = expandHomeTilde(filePath)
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
		hasNonEmptyTarget := func() bool {
			st, statErr := os.Stat(renamedFile)
			return statErr == nil && !st.IsDir() && st.Size() > 0
		}
		if !fileExists(filePath) && hasNonEmptyTarget() {
			if logFn != nil {
				logFn("[jasna-studio] 检测到目标后缀文件已存在，跳过重复重命名: " + renamedFile)
			}
			return renamedFile, nil
		}
		if err := os.Rename(filePath, renamedFile); err != nil {
			if os.IsNotExist(err) && hasNonEmptyTarget() {
				if logFn != nil {
					logFn("[jasna-studio] 检测到目标后缀文件已存在，跳过重复重命名: " + renamedFile)
				}
				return renamedFile, nil
			}
			return filePath, err
		}
		if logFn != nil {
			logFn(fmt.Sprintf("[jasna-studio] 上传 Google Drive 前已重命名后缀为 %s: %s", suf, renamedFile))
		}
	}
	return renamedFile, nil
}
