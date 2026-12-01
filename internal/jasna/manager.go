package jasna

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"colab-web/internal/colab"
	"colab-web/internal/config"
	"colab-web/internal/notify"
	"colab-web/internal/sshpool"
)

const (
	overviewSentinel  = "__COLAB_WEB_JASNA_OVERVIEW__"
	logsSentinel      = "__COLAB_WEB_JASNA_LOGS__"
	jasnaStateBase    = "/tmp/colab-web-jasna"
	envProbeCacheFile = jasnaStateBase + "/env_probe_cache.json"
	deployTabID       = "jasna_deploy"
	deployTmuxName    = "cw_jasna_deploy"

	renameOutputToBinScript = `rename_output_to_bin() {
  local dir base bin_base bin_file
  dir=$(dirname -- "$OUTPUT_FILE")
  base=$(basename -- "$OUTPUT_FILE")
  if [[ "$base" == .* && "${base#.}" != *.* ]]; then
    bin_base="${base}.bin"
  elif [[ "$base" == *.* ]]; then
    bin_base="${base%.*}.bin"
  else
    bin_base="${base}.bin"
  fi
  bin_file="$dir/$bin_base"
  if [[ "$OUTPUT_FILE" != "$bin_file" ]]; then
    mv -f -- "$OUTPUT_FILE" "$bin_file"
    OUTPUT_FILE="$bin_file"
    echo "[colab-web] 上传 Google Drive 前已重命名后缀为 .bin: $OUTPUT_FILE" | tee -a "$LOG_FILE"
  fi
}`

	copyToDriveMountScript = `copy_to_drive_mount() {
  python3 - "$1" "$2" <<'PY'
import hashlib, os, sys, time
src, dst = sys.argv[1], sys.argv[2]
total = os.path.getsize(src)
h_src = hashlib.sha256()
done = 0
t0 = time.monotonic()
last_emit = 0.0
tmp_dst = dst + ".part"

def emit(force=False):
    global last_emit
    now = time.monotonic()
    if not force and (now - last_emit) < 1.0:
        return
    last_emit = now
    elapsed = max(0.01, now - t0)
    speed = done / elapsed / (1024 * 1024)
    pct = (done * 100.0 / total) if total > 0 else 100.0
    rem = int((total - done) / max(1.0, done / elapsed)) if done > 0 and total > done else 0
    eta = f"{rem}s" if rem < 60 else f"{rem // 60}m{rem % 60}s"
    sys.stderr.write(f"[DRIVE_COPY] {pct:.1f}% | {done / (1024*1024):.1f} MB / {total / (1024*1024):.1f} MB | {speed:.1f} MB/s | ETA {eta}\n")
    sys.stderr.flush()

with open(src, "rb") as rf, open(tmp_dst, "wb") as wf:
    while True:
        chunk = rf.read(16 * 1024 * 1024)
        if not chunk:
            break
        wf.write(chunk)
        h_src.update(chunk)
        done += len(chunk)
        emit(False)
    wf.flush()
    os.fsync(wf.fileno())
emit(True)

h_dst = hashlib.sha256()
with open(tmp_dst, "rb") as vf:
    while True:
        c = vf.read(16 * 1024 * 1024)
        if not c:
            break
        h_dst.update(c)
if h_src.hexdigest() != h_dst.hexdigest():
    try:
        os.remove(tmp_dst)
    except Exception:
        pass
    raise RuntimeError("Drive 拷贝 SHA256 校验失败")
os.replace(tmp_dst, dst)
PY
}`
)

var reTaskID = regexp.MustCompile(`^(?:deploy|jasna_[a-f0-9]{8})$`)

// Manager orchestrates Jasna LTX deployment, job execution, live monitoring, and Telegram alerts.
type Manager struct {
	runner    colab.Runner
	store     *config.Store
	taskStore *TaskStore
	notifier  *notify.TelegramNotifier
	sshPool   *sshpool.Pool
	logger    *slog.Logger

	mu              sync.Mutex
	watchedSessions map[string]struct{}
	notified        map[string]string // session:taskID -> last terminal event notified
	stopCh          chan struct{}
	stopOnce        sync.Once
}

// NewManager initializes a Jasna Manager.
func NewManager(runner colab.Runner, store *config.Store, notifier *notify.TelegramNotifier, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	taskStorePath := ""
	if store != nil {
		if dir := strings.TrimSpace(store.ConfigDir()); dir != "" && dir != "." {
			taskStorePath = filepath.Join(dir, "jasna-tasks.json")
		}
	}
	return &Manager{
		runner:          runner,
		store:           store,
		taskStore:       NewTaskStore(taskStorePath),
		notifier:        notifier,
		logger:          logger,
		watchedSessions: make(map[string]struct{}),
		notified:        make(map[string]string),
		stopCh:          make(chan struct{}),
	}
}

// SetSSHPool attaches the shared single-tunnel SSH pool so probes & logs execute in ~80ms
// without blocking Jupyter kernels or creating duplicate SSH connections.
func (m *Manager) SetSSHPool(pool *sshpool.Pool) {
	m.sshPool = pool
}

// StartWatcher starts a lightweight background poller for sessions with active Jasna tasks
// so Telegram notifications fire even when the browser tab is closed.
func (m *Manager) StartWatcher() {
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.pollWatchedSessions()
			}
		}
	}()
}

// Shutdown stops the background watcher goroutine.
func (m *Manager) Shutdown() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
}

func (m *Manager) watchSession(session string) {
	m.mu.Lock()
	m.watchedSessions[session] = struct{}{}
	m.mu.Unlock()
}

func (m *Manager) pollWatchedSessions() {
	m.mu.Lock()
	targets := make([]string, 0, len(m.watchedSessions))
	for s := range m.watchedSessions {
		targets = append(targets, s)
	}
	m.mu.Unlock()

	for _, sess := range targets {
		if !colab.HasLocalSession(m.store.ResolveSessionFilePath(), sess) {
			m.mu.Lock()
			delete(m.watchedSessions, sess)
			m.mu.Unlock()
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
		ov, err := m.GetOverview(ctx, sess)
		cancel()
		if err != nil {
			continue
		}
		hasActive := ov.ActiveTask != nil || (ov.Deploy != nil && ov.Deploy.Stage == "deploying")
		if !hasActive {
			m.mu.Lock()
			delete(m.watchedSessions, sess)
			m.mu.Unlock()
		}
	}
}

func (m *Manager) requireOnlineSession(session string) error {
	if !colab.IsValidSessionName(session) {
		return errors.New("无效的设备会话名称")
	}
	if !colab.HasLocalSession(m.store.ResolveSessionFilePath(), session) {
		return fmt.Errorf("设备 %q 不存在或已离线，请先在“设备管理”中手动创建并保持在线（禁止自动创建设备）", session)
	}
	return nil
}

func randomHex(bytesLen int) string {
	b := make([]byte, bytesLen)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *Manager) execPython(ctx context.Context, session string, script string, timeoutSec int) (colab.RunResult, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return colab.RunResult{}, err
	}
	// Prefer multiplexed single-tunnel SSH channel when an SSH key is ready; auto-fallback to `colab exec`.
	if m.sshPool != nil && m.store != nil && m.store.InspectSSHKeys().Ready {
		if stdout, stderr, err := m.sshPool.Exec(ctx, session, "python3 -", strings.NewReader(script)); err == nil {
			return colab.RunResult{Stdout: stdout, Stderr: stderr}, nil
		}
	}
	tStr := fmt.Sprintf("%d", timeoutSec)
	return m.runner.Run(ctx, colab.RunOptions{Stdin: strings.NewReader(script)}, "exec", "-s", session, "--timeout", tStr)
}

// buildRemoteFilesMap constructs the script & config files to materialize inside cfg.ScriptDir and rclone config.
func (m *Manager) buildRemoteFilesMap(cfg config.JasnaConfig) (map[string]string, error) {
	files := make(map[string]string, len(AssetNames))
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	if scriptDir == "" {
		scriptDir = "/content/jasna-colab"
	}
	jasnaRoot := strings.TrimRight(cfg.JasnaRoot, "/")
	if jasnaRoot == "" {
		jasnaRoot = "/root/jasna-pipeline"
	}

	for _, name := range AssetNames {
		if name == "drive.conf" || name == "jasna.conf" {
			continue
		}
		txt, err := ReadAsset(name)
		if err != nil {
			return nil, err
		}
		files[scriptDir+"/"+name] = txt
	}

	rclonePath := ""
	if strings.TrimSpace(cfg.RcloneConfig) != "" {
		rclonePath = jasnaRoot + "/config/rclone/rclone.conf"
		files[rclonePath] = strings.ReplaceAll(strings.TrimSpace(cfg.RcloneConfig), "\r\n", "\n") + "\n"
	}

	driveConf := fmt.Sprintf(
		"# Generated by colab-web (do not edit manually).\nDRIVE_DEST=%s\nRCLONE_CONFIG_FILE=%s\nDRIVE_CHUNK_SIZE=%s\nDRIVE_TRANSFERS=%d\n",
		shellQuote(cfg.DriveDest),
		shellQuote(rclonePath),
		shellQuote(cfg.DriveChunkSize),
		cfg.DriveTransfers,
	)
	files[scriptDir+"/drive.conf"] = driveConf

	fastInt := 0
	if cfg.LTXFast {
		fastInt = 1
	}
	largeCanvasInt := 0
	if cfg.LTXLargeCanvas {
		largeCanvasInt = 1
	}
	jasnaConf := fmt.Sprintf(
		"# Generated by colab-web (license code is injected ephemerally at runtime).\n"+
			"INPUT_FILE=''\nOUTPUT_FILE=''\nJASNA_LICENSE_CODE=''\n"+
			"MODEL=%s\nDEVICE='cuda:0'\nCODEC=%s\nCQ=%d\nENCODER_SETTINGS=%s\n"+
			"LTX_FAST=%d\nLTX_LARGE_CANVAS=%d\nLTX_OVERLAP=%d\n"+
			"LTX_VAE_ENCODER=%s\nLTX_VAE_DECODER=%s\nLTX_SEED=%d\n"+
			"UPSCALE=%s\nUPSCALE_HEIGHT=%d\nWORK_DIR=''\n",
		shellQuote(cfg.DefaultModel),
		shellQuote(cfg.Codec),
		cfg.CQ,
		shellQuote(cfg.EncoderSettings),
		fastInt,
		largeCanvasInt,
		cfg.LTXOverlap,
		shellQuote(cfg.LTXVAEEncoder),
		shellQuote(cfg.LTXVAEDecoder),
		cfg.LTXSeed,
		shellQuote(cfg.Upscale),
		cfg.UpscaleHeight,
	)
	files[scriptDir+"/jasna.conf"] = jasnaConf
	return files, nil
}

// pushRemoteFiles writes multiple files cleanly with LF line endings via base64 + Python in one `colab exec` call.
func (m *Manager) pushRemoteFiles(ctx context.Context, session string, files map[string]string, execFiles []string) error {
	payloadMap := make(map[string]string, len(files))
	for p, content := range files {
		payloadMap[p] = base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(content, "\r\n", "\n")))
	}
	rawJSON, err := json.Marshal(payloadMap)
	if err != nil {
		return err
	}
	execJSON, _ := json.Marshal(execFiles)

	py := fmt.Sprintf(`import base64, json, os
_files = json.loads(%q)
_execs = set(json.loads(%q))
for _p, _b64 in _files.items():
    os.makedirs(os.path.dirname(_p), exist_ok=True)
    with open(_p, "wb") as _f:
        _f.write(base64.b64decode(_b64))
    os.chmod(_p, 0o700 if _p in _execs else 0o600)
print("__JASNA_PUSH_OK__")
`, string(rawJSON), string(execJSON))

	res, err := m.execPython(ctx, session, py, 30)
	if err != nil {
		return err
	}
	if !strings.Contains(res.Stdout, "__JASNA_PUSH_OK__") {
		return errors.New("向远端同步 Jasna 脚本失败，未收到成功确认")
	}
	return nil
}

// Deploy uploads the embedded jasna-colab script suite to the VM and starts background install + activation inside tmux.
func (m *Manager) Deploy(ctx context.Context, session string, req DeployRequest) (*DeployStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	ver := strings.TrimSpace(req.Version)
	if ver != "" && !reVersionTag.MatchString(ver) {
		return nil, errors.New("版本号必须符合 vX.Y.Z 格式，例如 v0.12.3")
	}

	taskGuardPy := fmt.Sprintf(`import shutil, subprocess
if shutil.which("tmux"):
    _ls = subprocess.run(["tmux", "list-sessions", "-F", "#{session_name}"], capture_output=True, text=True)
    if _ls.returncode == 0:
        for _row in _ls.stdout.splitlines():
            _s = _row.strip()
            if _s.startswith("cw_jasna_") and _s != %q:
                print("__TASKS_RUNNING__")
                break
`, deployTmuxName)
	if guardRes, err := m.execPython(ctx, session, taskGuardPy, 15); err == nil && strings.Contains(guardRes.Stdout, "__TASKS_RUNNING__") {
		return nil, errors.New("当前设备有正在运行的 Jasna 任务，禁止在任务运行期间更新脚本或版本")
	}

	cfg := m.store.Get().Jasna
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	if ver == "" && cfg.ReleaseVersion != "" && reVersionTag.MatchString(cfg.ReleaseVersion) {
		ver = cfg.ReleaseVersion
	}

	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return nil, err
	}

	deployDir := jasnaStateBase + "/deploy"
	installCmd := shellQuote(scriptDir+"/jasna.sh") + " install"
	if req.Update {
		installCmd += " --update"
	}
	if ver != "" {
		installCmd += " --version " + shellQuote(ver)
	}

	initialStatus := DeployStatus{
		Stage:       "deploying",
		Step:        "准备部署环境",
		TmuxSession: deployTmuxName,
		TabID:       deployTabID,
		StartedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	initJSON, _ := json.Marshal(initialStatus)
	files[deployDir+"/status.json"] = string(initJSON) + "\n"

	testUploadStep := ""
	if cfg.UploadMode == "rclone" && strings.TrimSpace(cfg.RcloneConfig) != "" {
		testUploadStep = fmt.Sprintf(`
set_deploy "deploying" "校验 Google Drive (rclone)" 0 ""
%s test 2>&1 | tee -a %s || true
`, shellQuote(scriptDir+"/upload.sh"), shellQuote(deployDir+"/deploy.log"))
	}

	runDeploySh := fmt.Sprintf(`#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
export JASNA_ROOT=%s
DEPLOY_DIR=%s
LOG_FILE="$DEPLOY_DIR/deploy.log"
STATUS_FILE="$DEPLOY_DIR/status.json"
mkdir -p "$DEPLOY_DIR"
: > "$LOG_FILE"

set_deploy() {
  python3 - "$STATUS_FILE" "$1" "$2" "$3" "$4" <<'PY'
import json, os, sys, datetime
p, stage, step, rc, err = sys.argv[1], sys.argv[2], sys.argv[3], int(sys.argv[4]), sys.argv[5]
data = {}
if os.path.exists(p):
    try:
        with open(p) as f:
            data = json.load(f)
    except Exception:
        data = {}
now = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
data["stage"] = stage
data["step"] = step
data["tmux_session"] = %q
data["tab_id"] = %q
data["exit_code"] = rc
data["error"] = err
data["updated_at"] = now
if stage in ("succeeded", "failed"):
    data["finished_at"] = now
tmp = p + ".tmp"
with open(tmp, "w") as f:
    json.dump(data, f)
os.replace(tmp, p)
PY
}

on_err() {
  local rc=$?
  set_deploy "failed" "部署失败" "$rc" "第 $LINENO 行执行失败 (退出码 $rc)，请查看部署日志"
  exit "$rc"
}
trap on_err ERR

set_deploy "deploying" "安装/检查 Jasna 与 NVIDIA NVENC" 0 ""
%s 2>&1 | tee -a "$LOG_FILE"

set_deploy "deploying" "安装 Google Drive 上传工具 (rclone / jq)" 0 ""
%s install 2>&1 | tee -a "$LOG_FILE"
%s
rm -f -- %s || true
set_deploy "succeeded" "部署完成" 0 ""
echo "[colab-web] Jasna LTX 部署全部就绪！" | tee -a "$LOG_FILE"
`,
		shellQuote(cfg.JasnaRoot),
		shellQuote(deployDir),
		deployTmuxName,
		deployTabID,
		installCmd,
		shellQuote(scriptDir+"/upload.sh"),
		testUploadStep,
		shellQuote(envProbeCacheFile),
	)

	files[deployDir+"/run_deploy.sh"] = runDeploySh

	execFiles := []string{
		scriptDir + "/jasna.sh",
		scriptDir + "/download.sh",
		scriptDir + "/upload.sh",
		deployDir + "/run_deploy.sh",
	}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return nil, err
	}

	launchPy := fmt.Sprintf(`import shutil, subprocess, sys
_tmux = shutil.which("tmux")
if not _tmux:
    subprocess.run(["bash", "-lc", "DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux"], check=True)
_chk = subprocess.run(["tmux", "has-session", "-t", "=%s"])
if _chk.returncode == 0:
    print("__ALREADY_RUNNING__")
    sys.exit(0)
subprocess.run(["tmux", "new-session", "-d", "-s", %q, "-x", "120", "-y", "34", "bash", %q], check=True)
subprocess.run(["tmux", "set-option", "-t", "=%s", "status", "off"], check=False)
subprocess.run(["tmux", "set-option", "-t", "=%s", "history-limit", "50000"], check=False)
subprocess.run(["tmux", "set-option", "-t", "=%s", "mouse", "off"], check=False)
print("__DEPLOY_LAUNCHED__")
`, deployTmuxName, deployTmuxName, deployDir+"/run_deploy.sh", deployTmuxName, deployTmuxName, deployTmuxName)

	res, err := m.execPython(ctx, session, launchPy, 45)
	if err != nil {
		return nil, err
	}
	if strings.Contains(res.Stdout, "__ALREADY_RUNNING__") {
		return nil, errors.New("当前设备已有部署任务正在运行，请查看部署日志或连接终端观察进度")
	}
	m.watchSession(session)
	return &initialStatus, nil
}

// ActivateOnline pushes updated config/scripts if needed and activates Jasna online via ephemeral env file.
func (m *Manager) ActivateOnline(ctx context.Context, session, overrideCode string) (string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return "", err
	}
	cfg := m.store.Get().Jasna
	code := strings.TrimSpace(overrideCode)
	if code == "" {
		return "", errors.New("请输入 Jasna 在线激活码")
	}

	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return "", err
	}
	envPath := jasnaStateBase + "/.activate_" + randomHex(4) + ".env"
	files[envPath] = "export JASNA_LICENSE_CODE=" + shellQuote(code) + "\n"
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	execFiles := []string{scriptDir + "/jasna.sh", scriptDir + "/download.sh", scriptDir + "/upload.sh"}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return "", err
	}

	py := fmt.Sprintf(`import os, subprocess
_env_path = %q
_cmd = f"export JASNA_ROOT=%s; trap 'rm -f -- %s %s' EXIT; source %s; %s activate"
_p = subprocess.run(["bash", "-lc", _cmd], capture_output=True, text=True)
print("__RC__" + str(_p.returncode))
print((_p.stdout or "") + (_p.stderr or ""))
`, envPath, shellQuote(cfg.JasnaRoot), shellQuote(envPath), shellQuote(envProbeCacheFile), shellQuote(envPath), shellQuote(scriptDir+"/jasna.sh"))

	res, err := m.execPython(ctx, session, py, 60)
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(res.Stdout)
	if strings.Contains(out, "__RC__0") {
		return strings.TrimSpace(strings.ReplaceAll(out, "__RC__0", "")), nil
	}
	cleanErr := strings.TrimSpace(regexp.MustCompile(`__RC__\d+`).ReplaceAllString(out, ""))
	if cleanErr == "" {
		cleanErr = "在线激活失败，请检查激活码是否有效或网络连接是否正常"
	}
	return cleanErr, errors.New(cleanErr)
}

// TestUpload checks Google Drive upload readiness (rclone or mounted /content/drive/MyDrive).
func (m *Manager) TestUpload(ctx context.Context, session string) (bool, string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return false, "", err
	}
	cfg := m.store.Get().Jasna
	if cfg.UploadMode == "drive_mount" {
		targetDir := cfg.DriveMountDir
		if targetDir == "" {
			targetDir = "/content/drive/MyDrive/Jasna/output"
		}
		py := fmt.Sprintf(`import os
_d = %q
_mounted = os.path.ismount("/content/drive") or os.path.exists("/content/drive/MyDrive")
if not _mounted:
    print("UNMOUNTED")
else:
    os.makedirs(_d, exist_ok=True)
    print("MOUNTED_OK:" + _d)
`, targetDir)
		res, err := m.execPython(ctx, session, py, 15)
		if err != nil {
			return false, "", err
		}
		if strings.Contains(res.Stdout, "MOUNTED_OK:") {
			return true, "Google Drive 本地挂载目录可用: " + targetDir, nil
		}
		return false, "尚未挂载 /content/drive，请先在 Colab 或“包与自动化”页面挂载 Drive，或切换为 rclone 无头上传模式", nil
	}

	// rclone mode: sync latest drive.conf (+ optional rclone.conf) first, then run upload.sh test
	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return false, "", err
	}
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	execFiles := []string{scriptDir + "/jasna.sh", scriptDir + "/download.sh", scriptDir + "/upload.sh"}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return false, "", err
	}

	py := fmt.Sprintf(`import subprocess
_p = subprocess.run(["bash", "-lc", %q], capture_output=True, text=True)
print("__RC__" + str(_p.returncode))
print((_p.stdout or "") + (_p.stderr or ""))
`, shellQuote(scriptDir+"/upload.sh")+" test")
	res, err := m.execPython(ctx, session, py, 25)
	if err != nil {
		return false, "", err
	}
	out := strings.TrimSpace(regexp.MustCompile(`__RC__\d+`).ReplaceAllString(res.Stdout, ""))
	if strings.Contains(res.Stdout, "__RC__0") {
		return true, out, nil
	}
	if out == "" {
		out = "rclone 连接测试失败"
	}
	return false, out, nil
}

// SubmitTask publishes a Jasna video restoration pipeline into a persistent remote tmux session.
func (m *Manager) SubmitTask(ctx context.Context, session string, req SubmitTaskRequest) (*TaskStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if err := ValidateSubmitRequest(&req); err != nil {
		return nil, err
	}

	cfg := m.store.Get().Jasna
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	maxConc := effectiveMaxConcurrent(cfg)

	// Merge omitted options with stored Jasna defaults.
	outputFormat := strings.ToLower(strings.TrimSpace(req.OutputFormat))
	if outputFormat == "" {
		outputFormat = strings.ToLower(strings.TrimSpace(cfg.OutputFormat))
	}
	if outputFormat != "mp4" && outputFormat != "mkv" {
		outputFormat = "mp4"
	}
	codec := req.Codec
	if codec == "" {
		codec = cfg.Codec
	}
	cq := req.CQ
	if cq == 0 {
		cq = cfg.CQ
	}
	ltxFast := cfg.LTXFast
	if req.LTXFast != nil {
		ltxFast = *req.LTXFast
	}
	ltxLarge := cfg.LTXLargeCanvas
	if req.LTXLargeCanvas != nil {
		ltxLarge = *req.LTXLargeCanvas
	}
	overlap := req.LTXOverlap
	if overlap == 0 {
		overlap = cfg.LTXOverlap
	}
	vaeEnc := req.LTXVAEEncoder
	if vaeEnc == "" {
		vaeEnc = cfg.LTXVAEEncoder
	}
	vaeDec := req.LTXVAEDecoder
	if vaeDec == "" {
		vaeDec = cfg.LTXVAEDecoder
	}
	seed := req.LTXSeed
	if seed == 0 {
		seed = cfg.LTXSeed
	}
	upscale := req.Upscale
	if upscale == "" {
		upscale = cfg.Upscale
	}
	upscaleH := req.UpscaleHeight
	if upscaleH == 0 {
		upscaleH = cfg.UpscaleHeight
	}
	encSettings := req.EncoderSettings
	if encSettings == "" {
		encSettings = cfg.EncoderSettings
	}
	autoUpload := cfg.AutoUpload
	if req.AutoUpload != nil {
		autoUpload = *req.AutoUpload
	}
	if req.Mode == "trial" {
		autoUpload = false
	}
	uploadMode := req.UploadMode
	if uploadMode == "" {
		uploadMode = cfg.UploadMode
	}
	driveDest := strings.TrimSpace(req.DriveDest)
	if driveDest == "" {
		if uploadMode == "drive_mount" {
			driveDest = cfg.DriveMountDir
		} else {
			driveDest = cfg.DriveDest
		}
	}

	taskID := "jasna_" + randomHex(4)
	tmuxName := "cw_" + taskID
	taskDir := jasnaStateBase + "/" + taskID
	jobWorkBase := "/content/jasna-jobs/" + taskID

	downloadName, videoStem := DeriveVideoNames(req.InputSource, req.VideoURL, req.InputPath)
	inputPath := req.InputPath
	if req.InputSource == "url" {
		inputPath = jobWorkBase + "/" + downloadName
	}
	outputPath := req.OutputPath
	if outputPath == "" {
		if req.Mode == "trial" {
			outputPath = fmt.Sprintf("%s/%s-LTX-trial.%s", jobWorkBase, videoStem, outputFormat)
		} else {
			outputPath = fmt.Sprintf("%s/%s-LTX.%s", jobWorkBase, videoStem, outputFormat)
		}
	}

	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return nil, err
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	status := TaskStatus{
		ID:          taskID,
		TabID:       taskID,
		TmuxSession: tmuxName,
		Session:     session,
		Mode:        req.Mode,
		Model:       req.Model,
		ModelLabel:  ModelDisplayName(req.Model),
		Upscale:     upscale,
		InputSource: req.InputSource,
		VideoURL:    req.VideoURL,
		InputPath:   inputPath,
		OutputPath:  outputPath,
		AutoUpload:  autoUpload,
		UploadMode:  uploadMode,
		DriveDest:   driveDest,
		Stage:       "queued",
		CreatedAt:   nowISO,
		StartedAt:   nowISO,
		UpdatedAt:   nowISO,
	}
	statusBytes, _ := json.Marshal(status)
	files[taskDir+"/status.json"] = string(statusBytes) + "\n"

	downloadSection := ""
	if req.InputSource == "url" {
		downloadSection = fmt.Sprintf(`
set_stage "downloading" 0 "" ""
%s %s -o %s 2>&1 | tee -a "$LOG_FILE"
`, shellQuote(scriptDir+"/download.sh"), shellQuote(req.VideoURL), shellQuote(inputPath))
	}

	activateSection := ""
	if req.Mode == "run" && strings.HasPrefix(req.Model, "ltx") {
		jasnaBin := shellQuote(scriptDir + "/jasna.sh")
		activateSection = fmt.Sprintf(`
if %s status >/dev/null 2>&1; then
  export JASNA_ACTIVATION_CHECKED=1
else
  echo "[colab-web] 错误：当前设备尚未完成 Jasna 在线激活，请先在控制台输入激活码完成一次性在线激活" | tee -a "$LOG_FILE"
  exit 1
fi
`, jasnaBin)
	}

	// Build jasna.sh run|trial arguments cleanly.
	jasnaArgs := []string{
		req.Mode,
		inputPath,
		outputPath,
		"--model", req.Model,
		"--codec", codec,
		"--cq", fmt.Sprintf("%d", cq),
		"--work-dir", jobWorkBase + "/.jasna-work",
	}
	if strings.HasPrefix(req.Model, "ltx") {
		if ltxFast {
			jasnaArgs = append(jasnaArgs, "--fast")
		} else {
			jasnaArgs = append(jasnaArgs, "--no-fast")
		}
		if ltxLarge {
			jasnaArgs = append(jasnaArgs, "--large-canvas")
		}
		jasnaArgs = append(jasnaArgs,
			"--overlap", fmt.Sprintf("%d", overlap),
			"--vae-encoder", vaeEnc,
			"--vae-decoder", vaeDec,
			"--seed", fmt.Sprintf("%d", seed),
		)
	}
	if upscale != "" && upscale != "none" {
		jasnaArgs = append(jasnaArgs, "--upscale", upscale, "--height", fmt.Sprintf("%d", upscaleH))
	}
	if encSettings != "" {
		jasnaArgs = append(jasnaArgs, "--encoder-settings", encSettings)
	}
	quotedArgs := make([]string, 0, len(jasnaArgs)+1)
	quotedArgs = append(quotedArgs, shellQuote(scriptDir+"/jasna.sh"))
	for _, a := range jasnaArgs {
		quotedArgs = append(quotedArgs, shellQuote(a))
	}
	jasnaExecLine := strings.Join(quotedArgs, " ")

	uploadSection := ""
	if autoUpload {
		if uploadMode == "drive_mount" {
			uploadSection = fmt.Sprintf(`
rename_output_to_bin
set_stage "uploading" 0 "" "" "$OUTPUT_FILE"
MOUNT_DEST=%s
( [ -d /content/drive/MyDrive ] || [ -d /content/drive ] ) || { echo "[colab-web] 错误：/content/drive 未挂载，无法拷贝到 Google Drive" | tee -a "$LOG_FILE"; exit 1; }
mkdir -p "$MOUNT_DEST"
OUT_TARGET="$MOUNT_DEST/$(basename -- "$OUTPUT_FILE")"
copy_to_drive_mount "$OUTPUT_FILE" "$OUT_TARGET" 2> >(tee -a "$LOG_FILE" >&2)
REMOTE_PATH="$OUT_TARGET"
echo "[colab-web] 已备份到 Google Drive 挂载目录: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(driveDest))
		} else {
			uploadSection = fmt.Sprintf(`
rename_output_to_bin
set_stage "uploading" 0 "" "" "$OUTPUT_FILE"
UPLOAD_OUT=$(%s upload "$OUTPUT_FILE" %s 2> >(tee -a "$LOG_FILE" >&2))
REMOTE_PATH=$(printf '%%s\n' "$UPLOAD_OUT" | tail -n1 | tr -d '\r')
echo "[colab-web] Google Drive 上传完成: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(scriptDir+"/upload.sh"), shellQuote(driveDest))
		}
	}

	runTaskSh := fmt.Sprintf(`#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
export JASNA_ROOT=%s
export JASNA_MAX_CONCURRENT=%d
TASK_DIR=%s
LOG_FILE="$TASK_DIR/task.log"
STATUS_FILE="$TASK_DIR/status.json"
OUTPUT_FILE=%s
REMOTE_PATH=""
mkdir -p "$TASK_DIR" %s
: > "$LOG_FILE"

set_stage() {
  if [[ "$1" =~ ^(downloading|activating|processing|uploading)$ ]]; then
    printf '=== [COLAB_STAGE:%%s] ===\n' "$1" >> "$LOG_FILE"
  fi
  python3 - "$STATUS_FILE" "$1" "$2" "$3" "$4" "${5:-}" <<'PY'
import json, os, sys, datetime
p, stage, rc, err, rpath, outp = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4], sys.argv[5], sys.argv[6]
data = {}
if os.path.exists(p):
    try:
        with open(p) as f:
            data = json.load(f)
    except Exception:
        data = {}
now = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
data["stage"] = stage
if stage in ("downloading", "activating", "processing", "uploading"):
    data["last_stage"] = stage
    if not data.get("started_at"):
        data["started_at"] = now
data["exit_code"] = rc
if err:
    data["error"] = err
if rpath:
    data["remote_path"] = rpath
if outp:
    data["output_path"] = outp
data["updated_at"] = now
if stage in ("succeeded", "failed", "cancelled"):
    data["finished_at"] = now
tmp = p + ".tmp"
with open(tmp, "w") as f:
    json.dump(data, f)
os.replace(tmp, p)
PY
}

%s

%s

on_err() {
  local rc=$?
  local last_err=""
  if [[ -s "$LOG_FILE" ]]; then
    last_err=$(tail -n 6 "$LOG_FILE" | tr '\n' ' ' | sed 's/  */ /g')
  fi
  set_stage "failed" "$rc" "${last_err:-执行失败 (退出码 $rc)}" "$REMOTE_PATH"
  exit "$rc"
}
trap on_err ERR

%s
%s
set_stage "processing" 0 "" ""
%s 2>&1 | tee -a "$LOG_FILE"
%s
set_stage "succeeded" 0 "" "$REMOTE_PATH" "$OUTPUT_FILE"
echo "[colab-web] Jasna 任务完成！输出文件: $OUTPUT_FILE" | tee -a "$LOG_FILE"
`,
		shellQuote(cfg.JasnaRoot),
		maxConc,
		shellQuote(taskDir),
		shellQuote(outputPath),
		shellQuote(jobWorkBase),
		renameOutputToBinScript,
		copyToDriveMountScript,
		downloadSection,
		activateSection,
		jasnaExecLine,
		uploadSection,
	)

	files[taskDir+"/run_task.sh"] = runTaskSh
	execFiles := []string{
		scriptDir + "/jasna.sh",
		scriptDir + "/download.sh",
		scriptDir + "/upload.sh",
		taskDir + "/run_task.sh",
	}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return nil, err
	}

	launchPy := fmt.Sprintf(`import os, shutil, subprocess
_root = %q
if not os.path.exists(os.path.join(_root, "current", "jasna")):
    raise RuntimeError("尚未检测到 Jasna 运行时 (%s/current/jasna)，请先点击「一键部署 Jasna LTX」完成安装")
if not shutil.which("tmux"):
    subprocess.run(["bash", "-lc", "DEBIAN_FRONTEND=noninteractive apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq tmux"], check=True)
_max_conc = %d
_ls = subprocess.run(["tmux", "list-sessions", "-F", "#{session_name}"], capture_output=True, text=True)
if _ls.returncode == 0:
    _running = [s.strip() for s in _ls.stdout.splitlines() if s.strip().startswith("cw_jasna_") and s.strip() != %q]
    if len(_running) >= _max_conc:
        raise RuntimeError(f"当前设备已有 {len(_running)} 个运行中的 Jasna 任务，已达到最高并发上限 ({_max_conc})")
subprocess.run(["tmux", "new-session", "-d", "-s", %q, "-x", "120", "-y", "34", "bash", %q], check=True)
subprocess.run(["tmux", "set-option", "-t", "=%s", "status", "off"], check=False)
subprocess.run(["tmux", "set-option", "-t", "=%s", "history-limit", "50000"], check=False)
subprocess.run(["tmux", "set-option", "-t", "=%s", "mouse", "off"], check=False)
print("__TASK_LAUNCHED__")
`, cfg.JasnaRoot, cfg.JasnaRoot, maxConc, deployTmuxName, tmuxName, taskDir+"/run_task.sh", tmuxName, tmuxName, tmuxName)

	res, err := m.execPython(ctx, session, launchPy, 35)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(res.Stdout, "__TASK_LAUNCHED__") {
		return nil, errors.New("启动远端 Jasna 任务失败")
	}

	if m.taskStore != nil {
		m.taskStore.Upsert(status)
	}
	m.persistTaskDefaults(req, outputFormat, codec, cq, ltxFast, ltxLarge, overlap, vaeEnc, vaeDec, seed, upscale, upscaleH, encSettings, autoUpload, uploadMode, driveDest)
	m.watchSession(session)
	return &status, nil
}

func (m *Manager) persistTaskDefaults(
	req SubmitTaskRequest,
	outputFormat, codec string,
	cq int,
	ltxFast, ltxLarge bool,
	overlap int,
	vaeEnc, vaeDec string,
	seed int64,
	upscale string,
	upscaleH int,
	encSettings string,
	autoUpload bool,
	uploadMode, driveDest string,
) {
	if m.store == nil {
		return
	}
	_, err := m.store.Update(func(c *config.AppConfig) {
		c.Jasna.DefaultMode = req.Mode
		if req.InputSource == "url" || req.InputSource == "remote" {
			// Preserve 'upload' preference when user submitted via upload flow -> remote.
			if !(req.InputSource == "remote" && c.Jasna.InputSource == "upload") {
				c.Jasna.InputSource = req.InputSource
			}
		}
		c.Jasna.DefaultModel = req.Model
		c.Jasna.OutputFormat = outputFormat
		c.Jasna.Codec = codec
		c.Jasna.CQ = cq
		c.Jasna.LTXFast = ltxFast
		c.Jasna.LTXLargeCanvas = ltxLarge
		c.Jasna.LTXOverlap = overlap
		c.Jasna.LTXVAEEncoder = vaeEnc
		c.Jasna.LTXVAEDecoder = vaeDec
		c.Jasna.LTXSeed = seed
		c.Jasna.Upscale = upscale
		c.Jasna.UpscaleHeight = upscaleH
		c.Jasna.EncoderSettings = encSettings
		if req.Mode == "run" {
			c.Jasna.AutoUpload = autoUpload
		}
		if uploadMode == "rclone" || uploadMode == "drive_mount" {
			c.Jasna.UploadMode = uploadMode
		}
		if driveDest != "" {
			if uploadMode == "drive_mount" {
				c.Jasna.DriveMountDir = driveDest
			} else {
				c.Jasna.DriveDest = driveDest
			}
		}
	})
	if err != nil && m.logger != nil {
		m.logger.Warn("failed to persist jasna task defaults", "err", err)
	}
}

// GetOverview probes GPU telemetry, Jasna environment state, deploy state, and all tasks in one `colab exec` call.
func (m *Manager) GetOverview(ctx context.Context, session string) (*DeviceOverview, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.store.Get().Jasna
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	jasnaRoot := strings.TrimRight(cfg.JasnaRoot, "/")

	py := fmt.Sprintf(`import datetime, glob, json, os, shutil, subprocess, time
_script_dir = %q
_root = %q
_state_base = %q

_out = {
    "gpu": None,
    "env": {
        "scripts_ready": all(os.path.isfile(os.path.join(_script_dir, f)) for f in ("jasna.sh", "download.sh", "upload.sh")),
        "jasna_installed": os.path.isfile(os.path.join(_root, "current", "jasna")) and os.access(os.path.join(_root, "current", "jasna"), os.X_OK),
        "jasna_version": "",
        "activated": False,
        "rclone_installed": bool(shutil.which("rclone")),
        "rclone_configured": False,
        "drive_mounted": os.path.ismount("/content/drive") or os.path.exists("/content/drive/MyDrive"),
        "install_locked": False,
        "process_locked": False,
        "disk_free_gb": 0.0,
        "tmux_ready": bool(shutil.which("tmux")),
    },
    "deploy": None,
    "deploy_tail": "",
    "tasks": [],
    "task_tails": {},
    "tmux_sessions": []
}

try:
    _smi = subprocess.run(
        ["nvidia-smi", "--query-gpu=name,driver_version,utilization.gpu,memory.used,memory.total,temperature.gpu,power.draw", "--format=csv,noheader,nounits"],
        capture_output=True, text=True, timeout=4
    )
    if _smi.returncode == 0:
        for _l in _smi.stdout.strip().splitlines():
            _p = [x.strip() for x in _l.split(",")]
            if len(_p) >= 7:
                def _f(v):
                    try: return float(v)
                    except Exception: return 0.0
                _out["gpu"] = {
                    "name": _p[0],
                    "driver_version": _p[1],
                    "util_percent": _f(_p[2]),
                    "mem_used_mb": _f(_p[3]),
                    "mem_total_mb": _f(_p[4]),
                    "temp_c": _f(_p[5]),
                    "power_w": _f(_p[6]),
                }
                break
except Exception:
    pass

try:
    _disk_target = _root if os.path.exists(_root) else "/root"
    _du = shutil.disk_usage(_disk_target)
    _out["env"]["disk_free_gb"] = round(_du.free / (1024**3), 1)
except Exception:
    pass

for _rc_p in (os.path.join(_root, "config", "rclone", "rclone.conf"), os.path.expanduser("~/.config/rclone/rclone.conf")):
    if os.path.isfile(_rc_p) and os.path.getsize(_rc_p) > 0:
        _out["env"]["rclone_configured"] = True
        break

if _out["env"]["jasna_installed"]:
    try:
        _cur_real = os.path.realpath(os.path.join(_root, "current"))
        _cfg_dir = os.path.join(_root, "config-online")
        _cfg_sig = []
        if os.path.isdir(_cfg_dir):
            for _dp, _dns, _fns in os.walk(_cfg_dir):
                for _fn in _fns:
                    _fp_item = os.path.join(_dp, _fn)
                    try:
                        _st = os.stat(_fp_item)
                        _cfg_sig.append([os.path.relpath(_fp_item, _cfg_dir), _st.st_size, int(_st.st_mtime)])
                    except Exception:
                        pass
            _cfg_sig.sort()
        _fp = {"cur": _cur_real, "cfg": _cfg_sig}
        _cache_path = os.path.join(_state_base, "env_probe_cache.json")
        _cache = {}
        if os.path.isfile(_cache_path):
            try:
                with open(_cache_path) as _cf:
                    _cache = json.load(_cf)
            except Exception:
                _cache = {}
        _age = time.time() - float(_cache.get("ts", 0) or 0)
        _fp_match = (_cache.get("fp") == _fp)
        _cache_fresh = _fp_match and ((bool(_cache.get("activated")) and _age < 120) or (not bool(_cache.get("activated")) and _age < 20))
        if _cache_fresh:
            _out["env"]["jasna_version"] = _cache.get("jasna_version", "")
            _out["env"]["activated"] = bool(_cache.get("activated", False))
        else:
            _env = dict(os.environ)
            _env.pop("PYTHONPATH", None)
            _env.pop("PYTHONHOME", None)
            _env.pop("LD_PRELOAD", None)
            _env.pop("JASNA_LICENSE_CODE", None)
            if "/usr/lib64-nvidia" in _env.get("LD_LIBRARY_PATH", "") and (
                os.path.exists("/usr/lib64/nvidia/libcuda.so.1")
                or os.path.exists("/usr/lib/x86_64-linux-gnu/libcuda.so.1")
            ):
                _env.pop("LD_LIBRARY_PATH", None)
            _env["XDG_CONFIG_HOME"] = _cfg_dir
            _ver_str = _cache.get("jasna_version", "") if _fp_match else ""
            _act_val = bool(_cache.get("activated", False)) if _fp_match else False
            _probe_ok = False
            try:
                _vp = subprocess.run([os.path.join(_root, "current", "jasna"), "--version"], cwd=os.path.join(_root, "current"), env=_env, capture_output=True, text=True, timeout=12)
                if _vp.returncode == 0:
                    _lines = (_vp.stdout or _vp.stderr or "").strip().splitlines()
                    if _lines:
                        _ver_str = _lines[0][:64]
            except Exception:
                pass
            try:
                _ap = subprocess.run([os.path.join(_root, "current", "jasna"), "--activation-status"], cwd=os.path.join(_root, "current"), env=_env, capture_output=True, text=True, timeout=12)
                _act_val = (_ap.returncode == 0)
                _probe_ok = True
            except subprocess.TimeoutExpired:
                _probe_ok = False
            except Exception:
                _probe_ok = False
            _out["env"]["jasna_version"] = _ver_str
            _out["env"]["activated"] = _act_val
            if _probe_ok:
                try:
                    os.makedirs(_state_base, exist_ok=True)
                    _ctmp = _cache_path + ".tmp"
                    with open(_ctmp, "w") as _cf:
                        json.dump({"fp": _fp, "ts": time.time(), "jasna_version": _ver_str, "activated": _act_val}, _cf)
                    os.replace(_ctmp, _cache_path)
                except Exception:
                    pass
    except Exception:
        pass

def _tmux_alive(name):
    if not shutil.which("tmux"):
        return False
    return subprocess.run(["tmux", "has-session", "-t", "=" + name], capture_output=True).returncode == 0

def _tail_text(log_path, tmux_name):
    _parts = []
    if log_path and os.path.isfile(log_path):
        try:
            with open(log_path, "rb") as _f:
                _f.seek(0, os.SEEK_END)
                _sz = _f.tell()
                _head_cut = max(0, _sz - 65536)
                if _head_cut > 0:
                    _f.seek(0)
                    _clues = []
                    _pos = 0
                    for _bl in _f:
                        _pos += len(_bl)
                        if _pos > _head_cut:
                            break
                        _ln = _bl.decode("utf-8", "replace").split("\r")[-1].strip()
                        if not _ln:
                            continue
                        _low = _ln.lower()
                        if (
                            "=== [colab_stage:" in _low
                            or "100%%|" in _ln
                            or any(_kw in _low for _kw in ("stage ", "phase ", "step ", "detect", "restor", "upscal", "export", "encod", "mux", "在线激活", "jasna activated"))
                        ):
                            _clues.append(_ln[:200])
                            if len(_clues) >= 200:
                                break
                    if _clues:
                        _parts.append("\n".join(_clues))
                _f.seek(_head_cut)
                _parts.append(_f.read().decode("utf-8", "replace"))
        except Exception:
            pass
    if tmux_name and _tmux_alive(tmux_name):
        try:
            _cap = subprocess.run(["tmux", "capture-pane", "-p", "-t", "=" + tmux_name, "-S", "-30"], capture_output=True, text=True, timeout=2)
            if _cap.returncode == 0 and _cap.stdout:
                _parts.append(_cap.stdout)
        except Exception:
            pass
    return "\n".join(_parts)

_dep_status = os.path.join(_state_base, "deploy", "status.json")
if os.path.isfile(_dep_status):
    try:
        with open(_dep_status) as _f:
            _d = json.load(_f)
        _d["tmux_alive"] = _tmux_alive(_d.get("tmux_session", %q))
        _out["deploy"] = _d
        _out["deploy_tail"] = _tail_text(os.path.join(_state_base, "deploy", "deploy.log"), _d.get("tmux_session", %q))
    except Exception:
        pass

for _st_path in sorted(glob.glob(os.path.join(_state_base, "jasna_*", "status.json")), reverse=True):
    try:
        with open(_st_path) as _f:
            _t = json.load(_f)
        _tid = _t.get("id", "")
        _tname = _t.get("tmux_session", "cw_" + _tid)
        _alive = _tmux_alive(_tname)
        _t["tmux_alive"] = _alive
        if not _alive and _t.get("stage") in ("queued", "downloading", "activating", "processing", "uploading"):
            _t["stage"] = "failed"
            if not _t.get("finished_at"):
                _t["finished_at"] = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
            if not _t.get("error"):
                _t["error"] = "后台 tmux 进程意外退出，请检查处理日志"
        _out["tasks"].append(_t)
        _tdir = os.path.dirname(_st_path)
        _out["task_tails"][_tid] = _tail_text(os.path.join(_tdir, "task.log"), _tname if _alive else "")
    except Exception:
        pass

_out["tasks"].sort(key=lambda x: x.get("created_at", ""), reverse=True)
if shutil.which("tmux"):
    try:
        _ls = subprocess.run(["tmux", "list-sessions", "-F", "#{session_name}|#{pane_current_command}"], capture_output=True, text=True, timeout=2)
        if _ls.returncode == 0:
            for _row in _ls.stdout.strip().splitlines():
                _parts = _row.split("|", 1)
                _sname = _parts[0].strip()
                if not _sname.startswith("cw_"):
                    continue
                _cmd = _parts[1].strip() if len(_parts) > 1 else ""
                _tab_id = _sname[3:]
                _last = ""
                try:
                    _cp = subprocess.run(["tmux", "capture-pane", "-p", "-t", "=" + _sname, "-S", "-12"], capture_output=True, text=True, timeout=2)
                    if _cp.returncode == 0:
                        _nonempty = [ln.strip() for ln in _cp.stdout.splitlines() if ln.strip()]
                        _last = "\n".join(_nonempty[-3:])
                except Exception:
                    pass
                _out["tmux_sessions"].append({
                    "name": _sname,
                    "tab_id": _tab_id,
                    "command": _cmd,
                    "is_jasna": _tab_id.startswith("jasna_"),
                    "last_lines": _last,
                })
    except Exception:
        pass
print(%q + json.dumps(_out))
`, scriptDir, jasnaRoot, jasnaStateBase, deployTmuxName, deployTmuxName, overviewSentinel)

	res, err := m.execPython(ctx, session, py, 25)
	if err != nil {
		return nil, err
	}

	var raw struct {
		GPU          *GPUStatus        `json:"gpu"`
		Env          EnvStatus         `json:"env"`
		Deploy       *DeployStatus     `json:"deploy"`
		DeployTail   string            `json:"deploy_tail"`
		Tasks        []TaskStatus      `json:"tasks"`
		TaskTails    map[string]string `json:"task_tails"`
		TmuxSessions []TmuxSessionInfo `json:"tmux_sessions"`
	}
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, overviewSentinel); idx >= 0 {
			payload := strings.TrimSpace(line[idx+len(overviewSentinel):])
			if err := json.Unmarshal([]byte(payload), &raw); err == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("未收到有效的 Jasna 设备状态响应")
	}

	if raw.Deploy != nil && raw.DeployTail != "" {
		p, d, nc, cp := ParseProgressFromLog(raw.Deploy.Stage, raw.DeployTail)
		raw.Deploy.Progress = p
		raw.Deploy.ProgressText = d
		raw.Deploy.NeedsConfirm = nc
		raw.Deploy.ConfirmPrompt = cp
	}

	for i := range raw.Tasks {
		t := &raw.Tasks[i]
		if t.Model != "" || t.ModelLabel == "" {
			t.ModelLabel = ModelDisplayName(t.Model)
		}
		tail := raw.TaskTails[t.ID]
		if tail != "" {
			p, d, nc, cp := ParseTaskProgressFromLog(t.Stage, t.Mode, t.Upscale, tail)
			t.Progress = p
			t.ProgressText = d
			t.NeedsConfirm = nc
			t.ConfirmPrompt = cp
		} else if t.Stage == "succeeded" {
			t.Progress = 100
		}
		t.Stages = BuildTaskStages(t, tail)
	}

	now := time.Now()
	if m.taskStore != nil {
		raw.Tasks = m.taskStore.MergeSessionTasks(session, raw.Tasks, now)
	} else {
		for i := range raw.Tasks {
			EnrichTaskTiming(&raw.Tasks[i], now)
		}
	}

	var activeTask *TaskStatus
	activeCount := 0
	for i := range raw.Tasks {
		t := &raw.Tasks[i]
		if t.Model != "" {
			t.ModelLabel = ModelDisplayName(t.Model)
		}
		if !t.LocalOnly && isTaskActive(t.Stage) {
			activeCount++
			if activeTask == nil {
				copyT := *t
				activeTask = &copyT
			}
		}
	}

	maxConc := effectiveMaxConcurrent(cfg)
	raw.Env.ProcessLocked = activeCount >= maxConc

	m.checkAndNotifyTransitions(session, raw.Tasks)

	if activeTask != nil || (raw.Deploy != nil && raw.Deploy.Stage == "deploying") {
		m.watchSession(session)
	}

	if raw.Tasks == nil {
		raw.Tasks = []TaskStatus{}
	}
	if raw.TmuxSessions == nil {
		raw.TmuxSessions = []TmuxSessionInfo{}
	}
	var sshActive bool
	var sshChannels int
	if m.sshPool != nil {
		st := m.sshPool.Status(session)
		sshActive = st.Active
		sshChannels = st.ActiveChannels
	}

	return &DeviceOverview{
		Session:         session,
		GPU:             raw.GPU,
		Env:             raw.Env,
		Deploy:          raw.Deploy,
		ActiveTask:      activeTask,
		ActiveTaskCount: activeCount,
		MaxConcurrent:   maxConc,
		Tasks:           raw.Tasks,
		TmuxSessions:    raw.TmuxSessions,
		SSHTunnelActive: sshActive,
		SSHChannels:     sshChannels,
		LicenseSet:      false,
		RcloneSet:       cfg.RcloneConfig != "",
		CollectedAt:     time.Now(),
	}, nil
}

func effectiveMaxConcurrent(cfg config.JasnaConfig) int {
	if cfg.MaxConcurrent <= 0 {
		return 3
	}
	if cfg.MaxConcurrent > 3 {
		return 3
	}
	return cfg.MaxConcurrent
}

func isTaskActive(stage string) bool {
	switch stage {
	case "queued", "downloading", "activating", "processing", "uploading":
		return true
	default:
		return false
	}
}

func (m *Manager) checkAndNotifyTransitions(session string, tasks []TaskStatus) {
	if m.notifier == nil {
		return
	}
	for _, t := range tasks {
		if t.Stage != "succeeded" && t.Stage != "failed" {
			continue
		}
		key := session + ":" + t.ID
		m.mu.Lock()
		prev, seen := m.notified[key]
		if seen && prev == t.Stage {
			m.mu.Unlock()
			continue
		}
		m.notified[key] = t.Stage
		m.mu.Unlock()

		label := t.ModelLabel
		if label == "" {
			label = ModelDisplayName(t.Model)
		}
		if t.Stage == "succeeded" {
			detail := "输出文件: " + t.OutputPath
			if t.DurationSec > 0 {
				detail += "\n总耗时: " + FormatDurationCN(t.DurationSec)
			}
			m.notifier.NotifyJasnaEvent("done", session, t.ID, label, detail)
			if t.AutoUpload && t.RemotePath != "" {
				m.notifier.NotifyJasnaEvent("uploaded", session, t.ID, label, "Google Drive: "+t.RemotePath)
			}
		} else {
			errDetail := t.Error
			if errDetail == "" {
				errDetail = fmt.Sprintf("退出码 %d", t.ExitCode)
			}
			if t.DurationSec > 0 {
				errDetail += " (耗时 " + FormatDurationCN(t.DurationSec) + ")"
			}
			m.notifier.NotifyJasnaEvent("failed", session, t.ID, label, errDetail)
		}
	}
}

// GetTaskLogs returns the latest log tail and live tmux pane screen capture for `deploy` or a `jasna_*` task.
func (m *Manager) GetTaskLogs(ctx context.Context, session, taskID string, tailLines int) (*TaskLogsResponse, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if !reTaskID.MatchString(taskID) {
		return nil, errors.New("无效的任务 ID")
	}
	if tailLines <= 0 || tailLines > 2000 {
		tailLines = 300
	}

	dirName := taskID
	logFile := "task.log"
	tmuxName := "cw_" + taskID
	if taskID == "deploy" {
		logFile = "deploy.log"
		tmuxName = deployTmuxName
	}

	py := fmt.Sprintf(`import json, os, shutil, subprocess
_dir = os.path.join(%q, %q)
_log_p = os.path.join(_dir, %q)
_st_p = os.path.join(_dir, "status.json")
_tmux = %q
_alive = bool(shutil.which("tmux")) and subprocess.run(["tmux", "has-session", "-t", "=" + _tmux], capture_output=True).returncode == 0
_stage = ""
_mode = "run"
_upscale = "none"
if os.path.isfile(_st_p):
    try:
        with open(_st_p) as _f:
            _st_d = json.load(_f)
            _stage = _st_d.get("stage", "")
            _mode = _st_d.get("mode", "run") or "run"
            _upscale = _st_d.get("upscale", "none") or "none"
    except Exception:
        pass
_log_txt = ""
if os.path.isfile(_log_p):
    with open(_log_p, "r", errors="replace") as _f:
        _lines = _f.readlines()
        _log_txt = "".join(_lines[-%d:])
_pane_txt = ""
if _alive:
    _cap = subprocess.run(["tmux", "capture-pane", "-p", "-t", "=" + _tmux, "-S", "-120"], capture_output=True, text=True, timeout=3)
    if _cap.returncode == 0:
        _pane_txt = _cap.stdout
print(%q + json.dumps({"tmux_alive": _alive, "stage": _stage, "mode": _mode, "upscale": _upscale, "log_text": _log_txt, "pane_text": _pane_txt}))
`, jasnaStateBase, dirName, logFile, tmuxName, tailLines, logsSentinel)

	res, err := m.execPython(ctx, session, py, 15)
	if err != nil {
		return nil, err
	}
	var raw struct {
		TmuxAlive bool   `json:"tmux_alive"`
		Stage     string `json:"stage"`
		Mode      string `json:"mode"`
		Upscale   string `json:"upscale"`
		LogText   string `json:"log_text"`
		PaneText  string `json:"pane_text"`
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, logsSentinel); idx >= 0 {
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(logsSentinel):])), &raw); err == nil {
				combined := raw.LogText + "\n" + raw.PaneText
				p, d, nc, cp := ParseTaskProgressFromLog(raw.Stage, raw.Mode, raw.Upscale, combined)
				return &TaskLogsResponse{
					TaskID:        taskID,
					TmuxAlive:     raw.TmuxAlive,
					Stage:         raw.Stage,
					Progress:      p,
					ProgressText:  d,
					NeedsConfirm:  nc,
					ConfirmPrompt: cp,
					LogText:       raw.LogText,
					PaneText:      raw.PaneText,
				}, nil
			}
		}
	}
	return nil, errors.New("获取任务日志失败")
}

// SendConfirm sends an interactive confirmation response (e.g. "y") into the task's live tmux pane.
func (m *Manager) SendConfirm(ctx context.Context, session, taskID, answer string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reTaskID.MatchString(taskID) {
		return errors.New("无效的任务 ID")
	}
	ans := strings.TrimSpace(answer)
	switch ans {
	case "", "y", "yes", "Y", "n", "no", "N", "Enter":
		if ans == "" {
			ans = "y"
		}
	default:
		return errors.New("仅允许发送 y / n / Enter 确认输入")
	}
	tmuxName := "cw_" + taskID
	if taskID == "deploy" {
		tmuxName = deployTmuxName
	}

	var cmdPy string
	if ans == "Enter" {
		cmdPy = fmt.Sprintf(`import subprocess; subprocess.run(["tmux", "send-keys", "-t", "=%s", "Enter"], check=True)`, tmuxName)
	} else {
		cmdPy = fmt.Sprintf(`import subprocess; subprocess.run(["tmux", "send-keys", "-t", "=%s", %q, "Enter"], check=True)`, tmuxName, ans)
	}
	_, err := m.execPython(ctx, session, cmdPy, 15)
	return err
}

// CancelTask kills the remote tmux task session and marks status.json as cancelled.
func (m *Manager) CancelTask(ctx context.Context, session, taskID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return errors.New("无效的取消任务 ID")
	}
	tmuxName := "cw_" + taskID
	stPath := jasnaStateBase + "/" + taskID + "/status.json"
	py := fmt.Sprintf(`import json, os, subprocess, time, datetime
subprocess.run(["tmux", "send-keys", "-t", "=%s", "C-c"], check=False)
time.sleep(0.5)
subprocess.run(["tmux", "kill-session", "-t", "=%s"], check=False)
_p = %q
if os.path.isfile(_p):
    with open(_p) as _f:
        _d = json.load(_f)
    now = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
    _d["stage"] = "cancelled"
    _d["error"] = "用户手动取消"
    _d["updated_at"] = now
    _d["finished_at"] = now
    with open(_p + ".tmp", "w") as _f:
        json.dump(_d, _f)
    os.replace(_p + ".tmp", _p)
print("__CANCEL_OK__")
`, tmuxName, tmuxName, stPath)

	_, err := m.execPython(ctx, session, py, 15)
	if err == nil && m.taskStore != nil {
		m.taskStore.MarkCancelled(session, taskID, time.Now())
	}
	return err
}

// RetryUpload re-runs Google Drive upload for an existing finished output file without re-running LTX inference.
func (m *Manager) RetryUpload(ctx context.Context, session, taskID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return errors.New("无效的任务 ID")
	}

	cfg := m.store.Get().Jasna
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return err
	}
	execFiles := []string{scriptDir + "/jasna.sh", scriptDir + "/download.sh", scriptDir + "/upload.sh"}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return err
	}

	taskDir := jasnaStateBase + "/" + taskID
	tmuxName := "cw_" + taskID
	uploadMode := cfg.UploadMode
	driveDest := cfg.DriveDest
	if uploadMode == "drive_mount" {
		driveDest = cfg.DriveMountDir
	}

	var uploadStep string
	if uploadMode == "drive_mount" {
		uploadStep = fmt.Sprintf(`MOUNT_DEST=%s
[ -d /content/drive/MyDrive ] || [ -d /content/drive ] || { echo "Drive 未挂载"; exit 1; }
mkdir -p "$MOUNT_DEST"
OUT_TARGET="$MOUNT_DEST/$(basename -- "$OUTPUT_FILE")"
copy_to_drive_mount "$OUTPUT_FILE" "$OUT_TARGET" 2> >(tee -a "$LOG_FILE" >&2)
REMOTE_PATH="$OUT_TARGET"`, shellQuote(driveDest))
	} else {
		uploadStep = fmt.Sprintf(`UPLOAD_OUT=$(%s upload "$OUTPUT_FILE" %s 2> >(tee -a "$LOG_FILE" >&2))
REMOTE_PATH=$(printf '%%s\n' "$UPLOAD_OUT" | tail -n1 | tr -d '\r')`, shellQuote(scriptDir+"/upload.sh"), shellQuote(driveDest))
	}

	retryScriptTpl := fmt.Sprintf(`#!/usr/bin/env bash
set -Eeuo pipefail
TASK_DIR=%s
LOG_FILE="$TASK_DIR/task.log"
STATUS_FILE="$TASK_DIR/status.json"
OUTPUT_FILE=__OUTPUT_FILE__
REMOTE_PATH=""
set_stage() {
  if [[ "$1" =~ ^(downloading|activating|processing|uploading)$ ]]; then
    printf '=== [COLAB_STAGE:%%s] ===\n' "$1" >> "$LOG_FILE"
  fi
  python3 - "$STATUS_FILE" "$1" "$2" "$3" "$4" "${5:-}" <<'PY'
import json, os, sys, datetime
p, stage, rc, err, rpath, outp = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4], sys.argv[5], sys.argv[6]
with open(p) as f: d = json.load(f)
now = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
d["stage"] = stage; d["exit_code"] = rc; d["updated_at"] = now
if stage in ("downloading", "activating", "processing", "uploading"): d["last_stage"] = stage
if not d.get("started_at"): d["started_at"] = now
if err: d["error"] = err
elif stage == "uploading":
    d["error"] = ""
    d["finished_at"] = ""
if rpath: d["remote_path"] = rpath
if outp: d["output_path"] = outp
if stage in ("succeeded", "failed"): d["finished_at"] = now
with open(p + ".tmp", "w") as f: json.dump(d, f)
os.replace(p + ".tmp", p)
PY
}
%s
%s
trap 'rc=$?; set_stage "failed" "$rc" "重试上传失败 (退出码 $rc)" "$REMOTE_PATH"; exit "$rc"' ERR
echo "[colab-web] 开始重新上传成品到 Google Drive..." | tee -a "$LOG_FILE"
rename_output_to_bin
set_stage "uploading" 0 "" "" "$OUTPUT_FILE"
%s
set_stage "succeeded" 0 "" "$REMOTE_PATH" "$OUTPUT_FILE"
echo "[colab-web] 重试上传完成: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(taskDir), renameOutputToBinScript, copyToDriveMountScript, uploadStep)

	py := fmt.Sprintf(`import json, os, shlex, subprocess
_tdir = %q
_st_p = os.path.join(_tdir, "status.json")
if not os.path.isfile(_st_p):
    raise RuntimeError("找不到任务状态文件")
with open(_st_p) as _f:
    _st = json.load(_f)
_out = _st.get("output_path", "")
if _out and not os.path.isfile(_out):
    _bin_out = os.path.splitext(_out)[0] + ".bin"
    if os.path.isfile(_bin_out):
        _out = _bin_out
if not _out or not os.path.isfile(_out):
    raise RuntimeError("找不到本地输出视频: " + _out)
if subprocess.run(["tmux", "has-session", "-t", "=%s"], capture_output=True).returncode == 0:
    raise RuntimeError("当前任务仍在运行中")

_sh = %q.replace("__OUTPUT_FILE__", shlex.quote(_out))
_sh_p = os.path.join(_tdir, "retry_upload.sh")
with open(_sh_p, "w") as _f:
    _f.write(_sh)
os.chmod(_sh_p, 0o700)
subprocess.run(["tmux", "new-session", "-d", "-s", %q, "-x", "120", "-y", "34", "bash", _sh_p], check=True)
print("__RETRY_UPLOAD_STARTED__")
`, taskDir, tmuxName, retryScriptTpl, tmuxName)

	res, err := m.execPython(ctx, session, py, 25)
	if err != nil {
		return err
	}
	if !strings.Contains(res.Stdout, "__RETRY_UPLOAD_STARTED__") {
		return errors.New("启动重试上传失败")
	}
	m.watchSession(session)
	return nil
}
