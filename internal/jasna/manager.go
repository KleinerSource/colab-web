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
	"math"
	"path/filepath"
	"regexp"
	"sort"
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
	resumeSentinel    = "__COLAB_WEB_JASNA_RESUME__"
	jasnaStateBase    = "/tmp/colab-web-jasna"
	envProbeCacheFile = jasnaStateBase + "/env_probe_cache.json"
	deployTabID       = "jasna_deploy"
	deployTmuxName    = "cw_jasna_deploy"

	renameOutputSuffixScript = `rename_output_before_upload() {
  local suffix="${1:-}"
  if [[ -z "$suffix" ]]; then
    return 0
  fi
  if [[ "$suffix" != .* ]]; then
    suffix=".$suffix"
  fi
  local dir base renamed_base renamed_file
  dir=$(dirname -- "$OUTPUT_FILE")
  base=$(basename -- "$OUTPUT_FILE")
  if [[ "$base" != "$suffix" && "$base" == *"$suffix" ]]; then
    renamed_base="$base"
  elif [[ "$base" == .* && "${base#.}" != *.* ]]; then
    renamed_base="${base}${suffix}"
  elif [[ "$base" == *.* ]]; then
    renamed_base="${base%.*}${suffix}"
  else
    renamed_base="${base}${suffix}"
  fi
  renamed_file="$dir/$renamed_base"
  if [[ "$OUTPUT_FILE" != "$renamed_file" ]]; then
    mv -f -- "$OUTPUT_FILE" "$renamed_file"
    OUTPUT_FILE="$renamed_file"
    echo "[colab-web] 上传 Google Drive 前已重命名后缀为 ${suffix}: $OUTPUT_FILE" | tee -a "$LOG_FILE"
    python3 - "$STATUS_FILE" "$OUTPUT_FILE" <<'PY' || true
import json, os, sys
p, outp = sys.argv[1], sys.argv[2]
if os.path.exists(p):
    with open(p) as f:
        data = json.load(f)
    data["output_path"] = outp
    tmp = p + ".tmp"
    with open(tmp, "w") as f:
        json.dump(data, f)
    os.replace(tmp, p)
PY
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

type overviewCacheEntry struct {
	data      *DeviceOverview
	fetchedAt time.Time
}

type overviewInflightCall struct {
	done chan struct{}
	res  *DeviceOverview
	err  error
}

type downloadsCacheEntry struct {
	data      []DownloadBatchStatus
	fetchedAt time.Time
}

type downloadsInflightCall struct {
	done chan struct{}
	res  []DownloadBatchStatus
	err  error
}

// Manager orchestrates Jasna LTX deployment, job execution, live monitoring, and Telegram alerts.
type Manager struct {
	runner    colab.Runner
	store     *config.Store
	taskStore *TaskStore
	notifier  *notify.TelegramNotifier
	sshPool   *sshpool.Pool
	logger    *slog.Logger

	mu                sync.Mutex
	watchedSessions   map[string]struct{}
	notified          map[string]string // session:taskID -> last terminal event notified
	overviewCache     map[string]overviewCacheEntry
	overviewInflight  map[string]*overviewInflightCall
	downloadsCache    map[string]downloadsCacheEntry
	downloadsInflight map[string]*downloadsInflightCall
	bgCtx             context.Context
	bgCancel          context.CancelFunc
	bgWG              sync.WaitGroup
	stopped           bool
	stopCh            chan struct{}
	stopOnce          sync.Once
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
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Manager{
		runner:            runner,
		store:             store,
		taskStore:         NewTaskStore(taskStorePath),
		notifier:          notifier,
		logger:            logger,
		watchedSessions:   make(map[string]struct{}),
		notified:          make(map[string]string),
		overviewCache:     make(map[string]overviewCacheEntry),
		overviewInflight:  make(map[string]*overviewInflightCall),
		downloadsCache:    make(map[string]downloadsCacheEntry),
		downloadsInflight: make(map[string]*downloadsInflightCall),
		bgCtx:             bgCtx,
		bgCancel:          bgCancel,
		stopCh:            make(chan struct{}),
	}
}

// SetSSHPool attaches the shared single-tunnel SSH pool so probes & logs execute in ~80ms
// without blocking Jupyter kernels or creating duplicate SSH connections.
func (m *Manager) SetSSHPool(pool *sshpool.Pool) {
	m.sshPool = pool
}

// StartWatcher starts a background poller that warms and refreshes Jasna overview and download
// caches for all online sessions, keeping Telegram alerts and browser refresh instant & active.
func (m *Manager) StartWatcher() {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.bgWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.bgWG.Done()
		select {
		case <-m.stopCh:
			return
		case <-time.After(1 * time.Second):
		}
		m.pollOnlineSessions()

		ticker := time.NewTicker(8 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.pollOnlineSessions()
			}
		}
	}()
}

// Shutdown stops the background watcher and waits for in-flight async refreshes to finish.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.stopped = true
	m.mu.Unlock()
	m.stopOnce.Do(func() {
		close(m.stopCh)
		if m.bgCancel != nil {
			m.bgCancel()
		}
	})
	m.bgWG.Wait()
}

func (m *Manager) watchSession(session string) {
	m.mu.Lock()
	m.watchedSessions[session] = struct{}{}
	m.mu.Unlock()
}

// InvalidateSession purges cached Jasna overview, downloads, and watcher tracking for a stopped session.
func (m *Manager) InvalidateSession(session string) {
	m.mu.Lock()
	delete(m.watchedSessions, session)
	delete(m.overviewCache, session)
	delete(m.downloadsCache, session)
	m.mu.Unlock()
}

func (m *Manager) markOverviewStaleAndRefresh(session string, optimisticTask *TaskStatus) {
	m.mu.Lock()
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		ce.fetchedAt = time.Time{}
		if optimisticTask != nil {
			cloned := cloneOverview(ce.data)
			replaced := false
			for i := range cloned.Tasks {
				if cloned.Tasks[i].ID == optimisticTask.ID {
					cloned.Tasks[i] = *optimisticTask
					replaced = true
					break
				}
			}
			if !replaced {
				cloned.Tasks = append([]TaskStatus{*optimisticTask}, cloned.Tasks...)
			}
			maxConc := cloned.MaxConcurrent
			if maxConc <= 0 && m.store != nil {
				maxConc = effectiveMaxConcurrent(m.store.Get().Jasna)
			}
			recomputeOverviewTaskStats(cloned, maxConc)
			ce.data = cloned
		}
		m.overviewCache[session] = ce
	}
	m.mu.Unlock()

	if colab.HasLocalSession(m.store.ResolveSessionFilePath(), session) {
		m.refreshOverviewAsync(session)
	}
}

func (m *Manager) pollOnlineSessions() {
	if m.store == nil {
		return
	}
	online := colab.ListLocalSessionNames(m.store.ResolveSessionFilePath())
	onlineSet := make(map[string]struct{}, len(online))
	for _, s := range online {
		onlineSet[s] = struct{}{}
	}

	now := time.Now()
	var refreshOverviews []string
	var refreshDownloads []string

	m.mu.Lock()
	for s := range m.watchedSessions {
		if _, ok := onlineSet[s]; !ok {
			delete(m.watchedSessions, s)
		}
	}
	for s := range m.overviewCache {
		if _, ok := onlineSet[s]; !ok {
			delete(m.overviewCache, s)
		}
	}
	for s := range m.downloadsCache {
		if _, ok := onlineSet[s]; !ok {
			delete(m.downloadsCache, s)
		}
	}

	for _, sess := range online {
		_, watched := m.watchedSessions[sess]
		ce, hasOv := m.overviewCache[sess]
		ovActive := watched || (hasOv && ce.data != nil && (ce.data.ActiveTask != nil || ce.data.WaitingTaskCount > 0 || (ce.data.Deploy != nil && ce.data.Deploy.Stage == "deploying")))
		ovInterval := 25 * time.Second
		if ovActive {
			ovInterval = 6 * time.Second
		}
		if !hasOv || now.Sub(ce.fetchedAt) >= ovInterval {
			refreshOverviews = append(refreshOverviews, sess)
		}

		de, hasDl := m.downloadsCache[sess]
		dlActive := false
		if hasDl {
			for _, b := range de.data {
				if b.Stage == "queued" || b.Stage == "downloading" {
					dlActive = true
					break
				}
			}
		}
		dlInterval := 30 * time.Second
		if dlActive {
			dlInterval = 6 * time.Second
		}
		if !hasDl || now.Sub(de.fetchedAt) >= dlInterval {
			refreshDownloads = append(refreshDownloads, sess)
		}
	}
	m.mu.Unlock()

	for _, sess := range refreshOverviews {
		m.refreshOverviewAsync(sess)
	}
	for _, sess := range refreshDownloads {
		m.refreshDownloadsAsync(sess)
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
		"# Generated by colab-web (do not edit manually).\nDRIVE_DEST=%s\nRCLONE_CONFIG_FILE=%s\nDRIVE_CHUNK_SIZE=%s\nDRIVE_TRANSFERS=%d\nUPLOAD_SUFFIX=%s\n",
		shellQuote(cfg.DriveDest),
		shellQuote(rclonePath),
		shellQuote(cfg.DriveChunkSize),
		cfg.DriveTransfers,
		shellQuote(cfg.UploadSuffix),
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

	py := fmt.Sprintf(`import base64, json, os, tempfile
_files = json.loads(%q)
_execs = set(json.loads(%q))
for _p, _b64 in _files.items():
    _dir = os.path.dirname(_p) or "."
    os.makedirs(_dir, exist_ok=True)
    _raw = base64.b64decode(_b64)
    _mode = 0o700 if _p in _execs else 0o600
    _same = False
    if os.path.isfile(_p) and not os.path.islink(_p):
        try:
            with open(_p, "rb") as _rf:
                if _rf.read() == _raw:
                    _same = True
        except Exception:
            _same = False
    if _same:
        os.chmod(_p, _mode)
        continue
    _fd, _tmp = tempfile.mkstemp(prefix=".tmp_", dir=_dir)
    try:
        with os.fdopen(_fd, "wb") as _f:
            _f.write(_raw)
        os.chmod(_tmp, _mode)
        os.replace(_tmp, _p)
    except Exception:
        try:
            os.unlink(_tmp)
        except Exception:
            pass
        raise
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
	m.markOverviewStaleAndRefresh(session, nil)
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
		m.markOverviewStaleAndRefresh(session, nil)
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
	uploadSuffix := cfg.UploadSuffix
	if req.UploadSuffix != nil {
		uploadSuffix = *req.UploadSuffix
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
	workDir := jobWorkBase + "/.jasna-work"

	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return nil, err
	}

	files[queueDispatchPath] = queueDispatchPyScript

	nowISO := time.Now().UTC().Format(time.RFC3339)
	status := TaskStatus{
		ID:           taskID,
		TabID:        taskID,
		TmuxSession:  tmuxName,
		Session:      session,
		Mode:         req.Mode,
		Model:        req.Model,
		ModelLabel:   ModelDisplayName(req.Model),
		Upscale:      upscale,
		InputSource:  req.InputSource,
		VideoURL:     req.VideoURL,
		WorkDir:      workDir,
		AutoUpload:   autoUpload,
		UploadMode:   uploadMode,
		UploadSuffix: uploadSuffix,
		DriveDest:    driveDest,
		Stage:        "waiting",
		QueuedAt:     nowISO,
		CreatedAt:    nowISO,
		UpdatedAt:    nowISO,
	}

	execFiles := []string{
		scriptDir + "/jasna.sh",
		scriptDir + "/download.sh",
		scriptDir + "/upload.sh",
		queueDispatchPath,
		taskDir + "/run_task.sh",
	}

	// Build common jasna.sh flags shared across remote, batch, and dir modes.
	buildCommonFlags := func() []string {
		args := []string{
			"--model", req.Model,
			"--codec", codec,
			"--cq", fmt.Sprintf("%d", cq),
			"--work-dir", workDir,
		}
		if strings.HasPrefix(req.Model, "ltx") {
			if ltxFast {
				args = append(args, "--fast")
			} else {
				args = append(args, "--no-fast")
			}
			if ltxLarge {
				args = append(args, "--large-canvas")
			}
			args = append(args,
				"--overlap", fmt.Sprintf("%d", overlap),
				"--vae-encoder", vaeEnc,
				"--vae-decoder", vaeDec,
				"--seed", fmt.Sprintf("%d", seed),
			)
		}
		if upscale != "" && upscale != "none" {
			args = append(args, "--upscale", upscale, "--height", fmt.Sprintf("%d", upscaleH))
		}
		if encSettings != "" {
			args = append(args, "--encoder-settings", encSettings)
		}
		return args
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

	switch req.InputSource {
	case "batch":
		outDir := strings.TrimSpace(req.OutputDir)
		if outDir == "" {
			outDir = jobWorkBase + "/outputs"
		}
		outPattern := DefaultOutputPattern(req.Mode)
		items := BuildBatchTaskItems(req.InputPaths, outDir, outPattern, outputFormat, req.Mode)
		status.InputPaths = append([]string(nil), req.InputPaths...)
		status.InputPath = req.InputPaths[0]
		status.OutputDir = outDir
		status.OutputPath = outDir
		status.OutputPattern = outPattern
		status.TotalItems = len(items)
		status.Items = items
		if len(items) > 0 {
			_, firstStem := DeriveVideoNames("remote", "", items[0].InputPath)
			status.CurrentItemName = firstStem
		}

		manifestObj := map[string]any{
			"mode":             req.Mode,
			"model":            req.Model,
			"codec":            codec,
			"cq":               cq,
			"ltx_fast":         ltxFast,
			"ltx_large_canvas": ltxLarge,
			"ltx_overlap":      overlap,
			"ltx_vae_encoder":  vaeEnc,
			"ltx_vae_decoder":  vaeDec,
			"ltx_seed":         seed,
			"upscale":          upscale,
			"upscale_height":   upscaleH,
			"encoder_settings": encSettings,
			"auto_upload":      autoUpload,
			"upload_mode":      uploadMode,
			"upload_suffix":    uploadSuffix,
			"drive_dest":       driveDest,
			"output_dir":       outDir,
			"output_pattern":   outPattern,
			"output_format":    outputFormat,
			"work_dir":         workDir,
			"script_dir":       scriptDir,
			"jasna_root":       cfg.JasnaRoot,
			"max_concurrent":   maxConc,
		}
		manifestBytes, _ := json.Marshal(manifestObj)
		files[taskDir+"/manifest.json"] = string(manifestBytes) + "\n"
		files[taskDir+"/run_batch_queue.py"] = runBatchQueuePyScript
		files[taskDir+"/run_task.sh"] = fmt.Sprintf(`#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
mkdir -p %s %s %s
touch %s
exec python3 %s
`, shellQuote(taskDir), shellQuote(workDir), shellQuote(outDir), shellQuote(taskDir+"/task.log"), shellQuote(taskDir+"/run_batch_queue.py"))
		execFiles = append(execFiles, taskDir+"/run_batch_queue.py")

	case "dir":
		outDir := strings.TrimSpace(req.OutputDir)
		if outDir == "" {
			outDir = jobWorkBase + "/outputs"
		}
		outPattern := DefaultOutputPattern(req.Mode)
		status.InputDir = req.InputDir
		status.InputPath = req.InputDir
		status.OutputDir = outDir
		status.OutputPath = outDir
		status.OutputPattern = outPattern

		jasnaArgs := append([]string{req.Mode, req.InputDir, outDir, "--output-pattern", outPattern}, buildCommonFlags()...)
		quotedArgs := make([]string, 0, len(jasnaArgs)+1)
		quotedArgs = append(quotedArgs, shellQuote(scriptDir+"/jasna.sh"))
		for _, a := range jasnaArgs {
			quotedArgs = append(quotedArgs, shellQuote(a))
		}
		jasnaExecLine := strings.Join(quotedArgs, " ")

		var hookUploadBlock string
		if autoUpload {
			if uploadMode == "drive_mount" {
				hookUploadBlock = fmt.Sprintf(`
  python3 "$TASK_DIR/dir_helper.py" item-uploading "$IN_FILE" "$OUT_FILE"
  STAGE_DIR="$TASK_DIR/.upload_stage"
  mkdir -p "$STAGE_DIR"
  STAGE_FILE="$STAGE_DIR/$(basename -- "$OUT_FILE")"
  ln -f -- "$OUT_FILE" "$STAGE_FILE" 2>/dev/null || cp -f -- "$OUT_FILE" "$STAGE_FILE"
  OUTPUT_FILE="$STAGE_FILE"
  _SAVED_STATUS_FILE="$STATUS_FILE"
  STATUS_FILE=""
  rename_output_before_upload %s
  STATUS_FILE="$_SAVED_STATUS_FILE"
  MOUNT_DEST=%s
  ( [ -d /content/drive/MyDrive ] || [ -d /content/drive ] ) || { echo "[colab-web] 错误：/content/drive 未挂载" | tee -a "$LOG_FILE"; rm -f -- "$OUTPUT_FILE"; exit 1; }
  mkdir -p "$MOUNT_DEST"
  OUT_TARGET="$MOUNT_DEST/$(basename -- "$OUTPUT_FILE")"
  copy_to_drive_mount "$OUTPUT_FILE" "$OUT_TARGET" 2> >(tee -a "$LOG_FILE" >&2)
  REMOTE_PATH="$OUT_TARGET"
  rm -f -- "$OUTPUT_FILE"
  echo "[colab-web] 已备份到 Google Drive 挂载目录: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(uploadSuffix), shellQuote(driveDest))
			} else {
				hookUploadBlock = fmt.Sprintf(`
  python3 "$TASK_DIR/dir_helper.py" item-uploading "$IN_FILE" "$OUT_FILE"
  STAGE_DIR="$TASK_DIR/.upload_stage"
  mkdir -p "$STAGE_DIR"
  STAGE_FILE="$STAGE_DIR/$(basename -- "$OUT_FILE")"
  ln -f -- "$OUT_FILE" "$STAGE_FILE" 2>/dev/null || cp -f -- "$OUT_FILE" "$STAGE_FILE"
  OUTPUT_FILE="$STAGE_FILE"
  _SAVED_STATUS_FILE="$STATUS_FILE"
  STATUS_FILE=""
  rename_output_before_upload %s
  STATUS_FILE="$_SAVED_STATUS_FILE"
  UPLOAD_OUT=$(%s upload "$OUTPUT_FILE" %s --no-rename 2> >(tee -a "$LOG_FILE" >&2))
  REMOTE_PATH=$(printf '%%s\n' "$UPLOAD_OUT" | tail -n1 | tr -d '\r')
  rm -f -- "$OUTPUT_FILE"
  echo "[colab-web] Google Drive 上传完成: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(uploadSuffix), shellQuote(scriptDir+"/upload.sh"), shellQuote(driveDest))
			}
		}

		onVideoDoneSh := fmt.Sprintf(`#!/usr/bin/env bash
set -Eeuo pipefail
TASK_DIR=%s
LOG_FILE="$TASK_DIR/task.log"
STATUS_FILE="$TASK_DIR/status.json"
IN_FILE="$1"
OUT_FILE="$2"
REMOTE_PATH=""
if [[ $(python3 "$TASK_DIR/dir_helper.py" is-done "$IN_FILE") == "DONE" ]]; then
  echo "[colab-web] 跳过已完成上传的视频: $IN_FILE" | tee -a "$LOG_FILE"
  exit 0
fi
%s
%s
%s
python3 "$TASK_DIR/dir_helper.py" item-done "$IN_FILE" "$OUT_FILE" "$REMOTE_PATH"
`, shellQuote(taskDir), renameOutputSuffixScript, copyToDriveMountScript, hookUploadBlock)

		files[taskDir+"/dir_helper.py"] = dirHelperPyScript
		files[taskDir+"/on_video_done.sh"] = onVideoDoneSh
		files[taskDir+"/run_task.sh"] = fmt.Sprintf(`#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
export JASNA_ROOT=%s
export JASNA_MAX_CONCURRENT="${JASNA_MAX_CONCURRENT:-%d}"
TASK_DIR=%s
LOG_FILE="$TASK_DIR/task.log"
STATUS_FILE="$TASK_DIR/status.json"
INPUT_DIR=%s
OUTPUT_DIR=%s
REMOTE_PATH=""
mkdir -p "$TASK_DIR" %s "$OUTPUT_DIR"
touch "$LOG_FILE"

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
elif stage in ("queued", "processing", "uploading", "succeeded"):
    data["error"] = ""
if rpath:
    data["remote_path"] = rpath
if outp:
    data["output_path"] = outp
data["updated_at"] = now
if stage in ("succeeded", "failed", "cancelled"):
    data["finished_at"] = now
else:
    data["finished_at"] = ""
tmp = p + ".tmp"
with open(tmp, "w") as f:
    json.dump(data, f)
os.replace(tmp, p)
PY
}

on_err() {
  local rc=$?
  local last_err=""
  if [[ -s "$LOG_FILE" ]]; then
    last_err=$(tail -n 6 "$LOG_FILE" | tr '\n' ' ' | sed 's/  */ /g')
  fi
  set_stage "failed" "$rc" "${last_err:-执行失败 (退出码 $rc)}" "$REMOTE_PATH"
  exit "$rc"
}
on_exit() {
  if [[ -f %s ]]; then
    python3 %s dispatch --exclude-session %s --max-conc "${JASNA_MAX_CONCURRENT:-3}" --jasna-root "$JASNA_ROOT" >/dev/null 2>&1 || true
  fi
}
trap on_err ERR
trap on_exit EXIT

python3 "$TASK_DIR/dir_helper.py" scan "$INPUT_DIR" "$OUTPUT_DIR" %s %s
%s
export JASNA_POST_VIDEO_SCRIPT="$TASK_DIR/on_video_done.sh"
set_stage "processing" 0 "" "" "$OUTPUT_DIR"
%s 2>&1 | tee -a "$LOG_FILE"
python3 "$TASK_DIR/dir_helper.py" finalize
set_stage "succeeded" 0 "" "$REMOTE_PATH" "$OUTPUT_DIR"
echo "[colab-web] 目录批处理任务全部完成！输出目录: $OUTPUT_DIR" | tee -a "$LOG_FILE"
`,
			shellQuote(cfg.JasnaRoot),
			maxConc,
			shellQuote(taskDir),
			shellQuote(req.InputDir),
			shellQuote(outDir),
			shellQuote(workDir),
			shellQuote(queueDispatchPath),
			shellQuote(queueDispatchPath),
			shellQuote(tmuxName),
			shellQuote(outPattern),
			shellQuote(outputFormat),
			activateSection,
			jasnaExecLine,
		)
		execFiles = append(execFiles, taskDir+"/dir_helper.py", taskDir+"/on_video_done.sh")

	default:
		// Single file ("remote")
		_, videoStem := DeriveVideoNames(req.InputSource, "", req.InputPath)
		inputPath := req.InputPath
		outputPath := req.OutputPath
		if outputPath == "" {
			if req.Mode == "trial" {
				outputPath = fmt.Sprintf("%s/%s-LTX-trial.%s", jobWorkBase, videoStem, outputFormat)
			} else {
				outputPath = fmt.Sprintf("%s/%s-LTX.%s", jobWorkBase, videoStem, outputFormat)
			}
		}
		status.InputPath = inputPath
		status.OutputPath = outputPath

		jasnaArgs := append([]string{req.Mode, inputPath, outputPath}, buildCommonFlags()...)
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
set_stage "uploading" 0 "" "" "$OUTPUT_FILE"
rename_output_before_upload %s
MOUNT_DEST=%s
( [ -d /content/drive/MyDrive ] || [ -d /content/drive ] ) || { echo "[colab-web] 错误：/content/drive 未挂载，无法拷贝到 Google Drive" | tee -a "$LOG_FILE"; exit 1; }
mkdir -p "$MOUNT_DEST"
OUT_TARGET="$MOUNT_DEST/$(basename -- "$OUTPUT_FILE")"
copy_to_drive_mount "$OUTPUT_FILE" "$OUT_TARGET" 2> >(tee -a "$LOG_FILE" >&2)
REMOTE_PATH="$OUT_TARGET"
echo "[colab-web] 已备份到 Google Drive 挂载目录: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(uploadSuffix), shellQuote(driveDest))
			} else {
				uploadSection = fmt.Sprintf(`
set_stage "uploading" 0 "" "" "$OUTPUT_FILE"
rename_output_before_upload %s
UPLOAD_OUT=$(%s upload "$OUTPUT_FILE" %s --no-rename 2> >(tee -a "$LOG_FILE" >&2))
REMOTE_PATH=$(printf '%%s\n' "$UPLOAD_OUT" | tail -n1 | tr -d '\r')
echo "[colab-web] Google Drive 上传完成: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(uploadSuffix), shellQuote(scriptDir+"/upload.sh"), shellQuote(driveDest))
			}
		}

		files[taskDir+"/run_task.sh"] = fmt.Sprintf(`#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
export JASNA_ROOT=%s
export JASNA_MAX_CONCURRENT="${JASNA_MAX_CONCURRENT:-%d}"
TASK_DIR=%s
LOG_FILE="$TASK_DIR/task.log"
STATUS_FILE="$TASK_DIR/status.json"
OUTPUT_FILE=%s
REMOTE_PATH=""
mkdir -p "$TASK_DIR" %s
touch "$LOG_FILE"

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
elif stage in ("queued", "processing", "uploading", "succeeded"):
    data["error"] = ""
if rpath:
    data["remote_path"] = rpath
if outp:
    data["output_path"] = outp
data["updated_at"] = now
if stage in ("succeeded", "failed", "cancelled"):
    data["finished_at"] = now
else:
    data["finished_at"] = ""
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
on_exit() {
  if [[ -f %s ]]; then
    python3 %s dispatch --exclude-session %s --max-conc "${JASNA_MAX_CONCURRENT:-3}" --jasna-root "$JASNA_ROOT" >/dev/null 2>&1 || true
  fi
}
trap on_err ERR
trap on_exit EXIT

%s
INFER_DONE_FILE="$TASK_DIR/infer.done"
RESOLVED_OUT=""
if [[ -f "$INFER_DONE_FILE" ]]; then
  if [[ -s "$OUTPUT_FILE" ]]; then
    RESOLVED_OUT="$OUTPUT_FILE"
  else
    _stem="${OUTPUT_FILE%%.*}"
    for _ext in %s .bin; do
      if [[ -n "$_ext" ]]; then
        [[ "$_ext" == .* ]] || _ext=".$_ext"
        if [[ -s "${_stem}${_ext}" ]]; then
          RESOLVED_OUT="${_stem}${_ext}"
          break
        fi
      fi
    done
  fi
fi

if [[ -n "$RESOLVED_OUT" ]]; then
  OUTPUT_FILE="$RESOLVED_OUT"
  echo "[colab-web] 检测到推理已完成，跳过推理直接继续后续阶段: $OUTPUT_FILE" | tee -a "$LOG_FILE"
else
  set_stage "processing" 0 "" ""
  %s 2>&1 | tee -a "$LOG_FILE"
  if [[ %s == "run" ]]; then
    touch "$INFER_DONE_FILE"
  fi
fi
%s
set_stage "succeeded" 0 "" "$REMOTE_PATH" "$OUTPUT_FILE"
echo "[colab-web] Jasna 任务完成！输出文件: $OUTPUT_FILE" | tee -a "$LOG_FILE"
`,
			shellQuote(cfg.JasnaRoot),
			maxConc,
			shellQuote(taskDir),
			shellQuote(outputPath),
			shellQuote(jobWorkBase),
			renameOutputSuffixScript,
			copyToDriveMountScript,
			shellQuote(queueDispatchPath),
			shellQuote(queueDispatchPath),
			shellQuote(tmuxName),
			activateSection,
			shellQuote(uploadSuffix),
			jasnaExecLine,
			shellQuote(req.Mode),
			uploadSection,
		)
	}

	statusBytes, _ := json.Marshal(status)
	files[taskDir+"/status.json"] = string(statusBytes) + "\n"
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return nil, err
	}

	launchPy := fmt.Sprintf(`import subprocess, sys
_p = subprocess.run(["python3", %q, "submit", %q, %q, %q], capture_output=True, text=True)
if _p.stdout:
    sys.stdout.write(_p.stdout)
if _p.returncode != 0:
    msg = (_p.stderr or _p.stdout or "").strip()
    raise RuntimeError(msg or "提交远端 Jasna 任务失败")
`, queueDispatchPath, taskID, cfg.JasnaRoot, fmt.Sprintf("%d", maxConc))

	res, err := m.execPython(ctx, session, launchPy, 35)
	if err != nil {
		return nil, err
	}
	var launched TaskStatus
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, submitSentinel); idx >= 0 {
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(submitSentinel):])), &launched); err == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("提交远端 Jasna 任务失败，未收到任务状态确认")
	}

	if launched.Model != "" || launched.ModelLabel == "" {
		launched.ModelLabel = ModelDisplayName(launched.Model)
	}
	launched.Stages = BuildTaskStages(&launched, "")
	EnrichTaskTiming(&launched, time.Now())

	if m.taskStore != nil {
		m.taskStore.Upsert(launched)
	}
	m.persistTaskDefaults(req, outputFormat, codec, cq, ltxFast, ltxLarge, overlap, vaeEnc, vaeDec, seed, upscale, upscaleH, encSettings, autoUpload, uploadMode, uploadSuffix, driveDest)
	m.watchSession(session)
	m.markOverviewStaleAndRefresh(session, &launched)
	return &launched, nil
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
	uploadMode, uploadSuffix, driveDest string,
) {
	if m.store == nil {
		return
	}
	_, err := m.store.Update(func(c *config.AppConfig) {
		c.Jasna.DefaultMode = req.Mode
		switch req.InputSource {
		case "batch", "dir":
			c.Jasna.InputSource = req.InputSource
		case "remote":
			if c.Jasna.InputSource != "upload" {
				c.Jasna.InputSource = "remote"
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
			c.Jasna.UploadSuffix = uploadSuffix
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

func cloneOverview(ov *DeviceOverview) *DeviceOverview {
	if ov == nil {
		return nil
	}
	cp := *ov
	if ov.GPU != nil {
		g := *ov.GPU
		cp.GPU = &g
	}
	if ov.Deploy != nil {
		d := *ov.Deploy
		cp.Deploy = &d
	}
	if ov.ActiveTask != nil {
		a := *ov.ActiveTask
		cp.ActiveTask = &a
	}
	if ov.Tasks != nil {
		cp.Tasks = make([]TaskStatus, len(ov.Tasks))
		copy(cp.Tasks, ov.Tasks)
	}
	if ov.TmuxSessions != nil {
		cp.TmuxSessions = make([]TmuxSessionInfo, len(ov.TmuxSessions))
		copy(cp.TmuxSessions, ov.TmuxSessions)
	}
	return &cp
}

func (m *Manager) refreshOverviewAsync(session string) {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	if _, ok := m.overviewInflight[session]; ok {
		m.mu.Unlock()
		return
	}
	call := &overviewInflightCall{done: make(chan struct{})}
	m.overviewInflight[session] = call
	m.bgWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.bgWG.Done()
		ctx, cancel := context.WithTimeout(m.bgCtx, 25*time.Second)
		defer cancel()
		m.executeAndStoreOverview(ctx, session, call)
	}()
}

func (m *Manager) executeAndStoreOverview(ctx context.Context, session string, call *overviewInflightCall) (*DeviceOverview, error) {
	res, err := m.probeOverview(ctx, session)

	m.mu.Lock()
	if cur, ok := m.overviewInflight[session]; ok && cur == call {
		delete(m.overviewInflight, session)
	}
	if err == nil && res != nil {
		m.overviewCache[session] = overviewCacheEntry{
			data:      res,
			fetchedAt: time.Now(),
		}
	}
	m.mu.Unlock()

	call.res = res
	call.err = err
	close(call.done)
	if err != nil || res == nil {
		return nil, err
	}
	return cloneOverview(res), nil
}

// GetOverview probes GPU telemetry, Jasna environment state, deploy state, and all tasks (using cache unless stale).
func (m *Manager) GetOverview(ctx context.Context, session string) (*DeviceOverview, error) {
	return m.GetOverviewWithOptions(ctx, session, false)
}

// GetOverviewWithOptions probes or returns cached Jasna device overview, bypassing cache when force is true.
func (m *Manager) GetOverviewWithOptions(ctx context.Context, session string, force bool) (*DeviceOverview, error) {
	if err := m.requireOnlineSession(session); err != nil {
		m.InvalidateSession(session)
		return nil, err
	}

	m.mu.Lock()
	if !force {
		if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
			freshTTL := 12 * time.Second
			if ce.data.ActiveTask != nil || ce.data.WaitingTaskCount > 0 || (ce.data.Deploy != nil && ce.data.Deploy.Stage == "deploying") {
				freshTTL = 4 * time.Second
			}
			stale := time.Since(ce.fetchedAt) >= freshTTL
			cached := cloneOverview(ce.data)
			m.mu.Unlock()
			if stale {
				m.refreshOverviewAsync(session)
			}
			return cached, nil
		}
	}
	if call, ok := m.overviewInflight[session]; ok {
		m.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return cloneOverview(call.res), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &overviewInflightCall{done: make(chan struct{})}
	m.overviewInflight[session] = call
	m.mu.Unlock()

	return m.executeAndStoreOverview(ctx, session, call)
}

func (m *Manager) probeOverview(ctx context.Context, session string) (*DeviceOverview, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.store.Get().Jasna
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	jasnaRoot := strings.TrimRight(cfg.JasnaRoot, "/")
	maxConc := effectiveMaxConcurrent(cfg)

	py := fmt.Sprintf(`import datetime, glob, json, os, shutil, subprocess, sys, time
_script_dir = %q
_root = %q
_state_base = %q
_max_conc = %d
_dispatch_py = %q
_deploy_tmux = %q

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
                            or any(_kw in _low for _kw in ("ltx ", "scan", "denoise", "compose", "stage ", "phase ", "step ", "detect", "restor", "upscal", "export", "encod", "mux", "视频导出完成", "在线激活", "jasna activated"))
                        ):
                            _clues.append(_ln[:200])
                            if len(_clues) > 200:
                                del _clues[0]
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

_running_cnt = 0
_has_waiting = False
for _st_path in sorted(glob.glob(os.path.join(_state_base, "jasna_*", "status.json")), reverse=True):
    try:
        with open(_st_path) as _f:
            _t = json.load(_f)
        _tid = _t.get("id", "")
        _tname = _t.get("tmux_session", "cw_" + _tid)
        _alive = _tmux_alive(_tname)
        _t["tmux_alive"] = _alive
        _tdir = os.path.dirname(_st_path)
        _run_sh_ok = os.path.isfile(os.path.join(_tdir, "run_task.sh"))
        _st_stage = _t.get("stage", "")
        if not _alive and _st_stage == "waiting":
            if not _run_sh_ok:
                _t["stage"] = "failed"
                if not _t.get("finished_at"):
                    _t["finished_at"] = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
                if not _t.get("error"):
                    _t["error"] = "等待任务启动脚本丢失，请重新提交任务"
                try:
                    with open(_st_path + ".tmp", "w", encoding="utf-8") as _wf:
                        json.dump(_t, _wf, ensure_ascii=False)
                    os.replace(_st_path + ".tmp", _st_path)
                except Exception:
                    pass
            else:
                _has_waiting = True
        elif not _alive and _st_stage in ("queued", "downloading", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading"):
            _t["stage"] = "failed"
            if not _t.get("finished_at"):
                _t["finished_at"] = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
            if not _t.get("error"):
                _t["error"] = "后台 tmux 进程意外退出，请检查处理日志"
            try:
                with open(_st_path + ".tmp", "w", encoding="utf-8") as _wf:
                    json.dump(_t, _wf, ensure_ascii=False)
                os.replace(_st_path + ".tmp", _st_path)
            except Exception:
                pass
        if _alive or _t.get("stage") in ("queued", "downloading", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading"):
            _running_cnt += 1
        _wdir = _t.get("work_dir") or os.path.join("/content/jasna-jobs", _tid, ".jasna-work")
        _has_cache = bool(_t.get("completed_items", 0) > 0 or os.path.isfile(os.path.join(_tdir, "infer.done")))
        if not _has_cache:
            try:
                if any(_fn.startswith("infer_done_") for _fn in os.listdir(_tdir)):
                    _has_cache = True
            except Exception:
                pass
        if not _has_cache and os.path.isdir(_wdir):
            for _dp, _dns, _fns in os.walk(_wdir):
                if ".jasna-resume" in _dns or any(_fn.startswith("infer_done_") for _fn in _fns):
                    _has_cache = True
                    break
        _t["has_resume_cache"] = _has_cache
        _t["resumable"] = (not _alive) and (_t.get("stage") in ("failed", "cancelled")) and _run_sh_ok
        _out["tasks"].append(_t)
        _out["task_tails"][_tid] = _tail_text(os.path.join(_tdir, "task.log"), _tname if _alive else "")
    except Exception:
        pass

if _running_cnt == 0 and _has_waiting and not _tmux_alive(_deploy_tmux) and os.path.isfile(_dispatch_py):
    try:
        _dp_res = subprocess.run(
            [sys.executable, _dispatch_py, "dispatch", "--max-conc", str(_max_conc), "--jasna-root", _root],
            capture_output=True, text=True, timeout=15
        )
        if _dp_res.returncode == 0 and "__DISPATCHED__:" in (_dp_res.stdout or ""):
            _dtid = ""
            for _dline in _dp_res.stdout.splitlines():
                if _dline.startswith("__DISPATCHED__:"):
                    _dtid = _dline.split(":", 1)[1].strip()
                    break
            if _dtid:
                _dst_p = os.path.join(_state_base, _dtid, "status.json")
                if os.path.isfile(_dst_p):
                    with open(_dst_p) as _df:
                        _dt = json.load(_df)
                    _dtname = _dt.get("tmux_session", "cw_" + _dtid)
                    _dt["tmux_alive"] = _tmux_alive(_dtname)
                    _dt["resumable"] = False
                    for _idx, _item in enumerate(_out["tasks"]):
                        if _item.get("id") == _dtid:
                            _dt["has_resume_cache"] = _item.get("has_resume_cache", False)
                            _out["tasks"][_idx] = _dt
                            break
                    _out["task_tails"][_dtid] = _tail_text(os.path.join(_state_base, _dtid, "task.log"), _dtname if _dt["tmux_alive"] else "")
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
`, scriptDir, jasnaRoot, jasnaStateBase, maxConc, queueDispatchPath, deployTmuxName, deployTmuxName, deployTmuxName, overviewSentinel)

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
		var subPct float64
		var subDetail string
		if tail != "" {
			parseStage := t.Stage
			if (t.Stage == "failed" || t.Stage == "cancelled") && t.LastStage != "" {
				parseStage = t.LastStage
			}
			effStage, p, d, nc, cp := ParseTaskStageAndProgressForModel(parseStage, t.Mode, t.Model, t.Upscale, tail)
			if t.Stage == "processing" && isProcessingSubStage(effStage) {
				t.Stage = effStage
				t.LastStage = effStage
			} else if (t.Stage == "failed" || t.Stage == "cancelled") && t.LastStage == "processing" && isProcessingSubStage(effStage) {
				t.LastStage = effStage
			}
			subPct = p
			subDetail = d
			t.Progress = p
			t.ProgressText = d
			t.NeedsConfirm = nc
			t.ConfirmPrompt = cp
		} else if t.Stage == "succeeded" {
			t.Progress = 100
		}
		if t.TotalItems > 0 || len(t.Items) > 0 {
			ComputeBatchProgress(t, subPct, subDetail)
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

	for i := range raw.Tasks {
		t := &raw.Tasks[i]
		if t.Model != "" {
			t.ModelLabel = ModelDisplayName(t.Model)
		}
	}

	ov := &DeviceOverview{
		Session:      session,
		GPU:          raw.GPU,
		Env:          raw.Env,
		Deploy:       raw.Deploy,
		Tasks:        raw.Tasks,
		TmuxSessions: raw.TmuxSessions,
		LicenseSet:   false,
		RcloneSet:    cfg.RcloneConfig != "",
		CollectedAt:  time.Now(),
	}
	recomputeOverviewTaskStats(ov, maxConc)

	m.checkAndNotifyTransitions(session, ov.Tasks)

	if ov.ActiveTask != nil || ov.WaitingTaskCount > 0 || (ov.Deploy != nil && ov.Deploy.Stage == "deploying") {
		m.watchSession(session)
	}

	if ov.Tasks == nil {
		ov.Tasks = []TaskStatus{}
	}
	if ov.TmuxSessions == nil {
		ov.TmuxSessions = []TmuxSessionInfo{}
	}
	if m.sshPool != nil {
		st := m.sshPool.Status(session)
		ov.SSHTunnelActive = st.Active
		ov.SSHChannels = st.ActiveChannels
	}

	return ov, nil
}

func recomputeOverviewTaskStats(ov *DeviceOverview, maxConc int) {
	if ov == nil {
		return
	}
	if maxConc <= 0 {
		maxConc = 3
	} else if maxConc > 3 {
		maxConc = 3
	}

	type waitEntry struct {
		idx   int
		order int
		ts    string
		id    string
	}
	var waiting []waitEntry
	var activeTask *TaskStatus
	activeCount := 0

	for i := range ov.Tasks {
		t := &ov.Tasks[i]
		t.QueuePosition = 0
		if t.LocalOnly {
			continue
		}
		if t.Stage == "waiting" {
			ts := t.QueuedAt
			if ts == "" {
				ts = t.CreatedAt
			}
			waiting = append(waiting, waitEntry{idx: i, order: t.QueueOrder, ts: ts, id: t.ID})
		} else if isTaskActive(t.Stage) {
			activeCount++
			if activeTask == nil {
				copyT := *t
				activeTask = &copyT
			}
		}
	}

	sort.SliceStable(waiting, func(a, b int) bool {
		ordA := math.MaxInt
		if waiting[a].order > 0 {
			ordA = waiting[a].order
		}
		ordB := math.MaxInt
		if waiting[b].order > 0 {
			ordB = waiting[b].order
		}
		if ordA != ordB {
			return ordA < ordB
		}
		if waiting[a].ts != waiting[b].ts {
			return waiting[a].ts < waiting[b].ts
		}
		return waiting[a].id < waiting[b].id
	})
	for pos, w := range waiting {
		ov.Tasks[w.idx].QueuePosition = pos + 1
	}

	ov.ActiveTask = activeTask
	ov.ActiveTaskCount = activeCount
	ov.WaitingTaskCount = len(waiting)
	ov.MaxConcurrent = maxConc
	ov.Env.ProcessLocked = activeCount >= maxConc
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
	case "queued", "downloading", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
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
			if t.TotalItems > 0 {
				detail = fmt.Sprintf("完成部数: %d/%d\n输出目录: %s", t.CompletedItems, t.TotalItems, t.OutputPath)
			}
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
_model = ""
_upscale = "none"
if os.path.isfile(_st_p):
    try:
        with open(_st_p) as _f:
            _st_d = json.load(_f)
            _stage = _st_d.get("stage", "")
            _mode = _st_d.get("mode", "run") or "run"
            _model = _st_d.get("model", "") or ""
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
print(%q + json.dumps({"tmux_alive": _alive, "stage": _stage, "mode": _mode, "model": _model, "upscale": _upscale, "log_text": _log_txt, "pane_text": _pane_txt}))
`, jasnaStateBase, dirName, logFile, tmuxName, tailLines, logsSentinel)

	res, err := m.execPython(ctx, session, py, 15)
	if err != nil {
		return nil, err
	}
	var raw struct {
		TmuxAlive bool   `json:"tmux_alive"`
		Stage     string `json:"stage"`
		Mode      string `json:"mode"`
		Model     string `json:"model"`
		Upscale   string `json:"upscale"`
		LogText   string `json:"log_text"`
		PaneText  string `json:"pane_text"`
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, logsSentinel); idx >= 0 {
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(logsSentinel):])), &raw); err == nil {
				combined := raw.LogText + "\n" + raw.PaneText
				effStage, p, d, nc, cp := ParseTaskStageAndProgressForModel(raw.Stage, raw.Mode, raw.Model, raw.Upscale, combined)
				if raw.Stage == "processing" && isProcessingSubStage(effStage) {
					raw.Stage = effStage
				}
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
	if err == nil {
		m.markOverviewStaleAndRefresh(session, nil)
	}
	return err
}

// StartTask manually starts a waiting Jasna task in parallel, provided active tasks are below max_concurrent.
func (m *Manager) StartTask(ctx context.Context, session, taskID string) (*TaskStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return nil, errors.New("无效的启动任务 ID")
	}

	cfg := m.store.Get().Jasna
	maxConc := effectiveMaxConcurrent(cfg)
	if err := m.pushRemoteFiles(ctx, session, map[string]string{
		queueDispatchPath: queueDispatchPyScript,
	}, []string{queueDispatchPath}); err != nil {
		return nil, err
	}

	py := fmt.Sprintf(`import subprocess, sys
_p = subprocess.run(["python3", %q, "start", %q, %q, %q], capture_output=True, text=True)
if _p.stdout:
    sys.stdout.write(_p.stdout)
if _p.returncode != 0:
    msg = (_p.stderr or _p.stdout or "").strip()
    raise RuntimeError(msg or "并行启动任务失败")
`, queueDispatchPath, taskID, cfg.JasnaRoot, fmt.Sprintf("%d", maxConc))

	res, err := m.execPython(ctx, session, py, 30)
	if err != nil {
		return nil, err
	}
	var updated TaskStatus
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, startSentinel); idx >= 0 {
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(startSentinel):])), &updated); err == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("并行启动任务失败，未收到远端任务状态确认")
	}

	m.mu.Lock()
	delete(m.notified, session+":"+taskID)
	m.mu.Unlock()

	if updated.Model != "" || updated.ModelLabel == "" {
		updated.ModelLabel = ModelDisplayName(updated.Model)
	}
	updated.Stages = BuildTaskStages(&updated, "")
	EnrichTaskTiming(&updated, time.Now())
	if m.taskStore != nil {
		m.taskStore.Upsert(updated)
	}
	m.watchSession(session)
	m.markOverviewStaleAndRefresh(session, &updated)
	return &updated, nil
}

// CancelTask gracefully interrupts and terminates the remote tmux task session, marking status.json as cancelled while preserving resume caches.
func (m *Manager) CancelTask(ctx context.Context, session, taskID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return errors.New("无效的取消任务 ID")
	}
	cfg := m.store.Get().Jasna
	maxConc := effectiveMaxConcurrent(cfg)
	tmuxName := "cw_" + taskID
	stPath := jasnaStateBase + "/" + taskID + "/status.json"
	py := fmt.Sprintf(`import datetime, fcntl, json, os, shutil, signal, subprocess, sys, time

_tmux = %q
_pids = []
if shutil.which("tmux") and subprocess.run(["tmux", "has-session", "-t", "=" + _tmux], capture_output=True).returncode == 0:
    _lp = subprocess.run(["tmux", "list-panes", "-t", "=" + _tmux, "-F", "#{pane_pid}"], capture_output=True, text=True)
    if _lp.returncode == 0:
        for _row in _lp.stdout.splitlines():
            _row = _row.strip()
            if _row.isdigit():
                _pids.append(int(_row))
    subprocess.run(["tmux", "send-keys", "-t", "=" + _tmux, "C-c"], check=False)
    for _ in range(20):
        if subprocess.run(["tmux", "has-session", "-t", "=" + _tmux], capture_output=True).returncode != 0:
            break
        time.sleep(0.25)
    if subprocess.run(["tmux", "has-session", "-t", "=" + _tmux], capture_output=True).returncode == 0:
        for _pid in _pids:
            try:
                if _pid > 1 and os.getpgid(_pid) == _pid and _pid != os.getpgrp():
                    os.killpg(_pid, signal.SIGTERM)
            except Exception:
                pass
        for _ in range(8):
            if subprocess.run(["tmux", "has-session", "-t", "=" + _tmux], capture_output=True).returncode != 0:
                break
            time.sleep(0.25)
    if subprocess.run(["tmux", "has-session", "-t", "=" + _tmux], capture_output=True).returncode == 0:
        subprocess.run(["tmux", "kill-session", "-t", "=" + _tmux], check=False)
        for _pid in _pids:
            try:
                if _pid > 1 and os.getpgid(_pid) == _pid and _pid != os.getpgrp():
                    os.killpg(_pid, signal.SIGKILL)
            except Exception:
                pass

_state_base = %q
os.makedirs(_state_base, exist_ok=True)
_lock_p = os.path.join(_state_base, "queue.lock")
_p = %q
with open(_lock_p, "w", encoding="utf-8") as _lf:
    fcntl.flock(_lf, fcntl.LOCK_EX)
    if os.path.isfile(_p):
        with open(_p, "r", encoding="utf-8") as _f:
            _d = json.load(_f)
        now = datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")
        _d["stage"] = "cancelled"
        _d["tmux_alive"] = False
        _d["error"] = "用户手动取消"
        _d["updated_at"] = now
        _d["finished_at"] = now
        _items = _d.get("items", [])
        for _it in _items:
            if _it.get("stage") in ("scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading"):
                _it["stage"] = "cancelled"
                _it["error"] = "用户手动取消"
                _it["finished_at"] = now
        if _items:
            _d["completed_items"] = sum(1 for _it in _items if _it.get("stage") == "succeeded")
            _d["failed_items"] = sum(1 for _it in _items if _it.get("stage") in ("failed", "cancelled"))
        with open(_p + ".tmp", "w", encoding="utf-8") as _f:
            json.dump(_d, _f, ensure_ascii=False)
        os.replace(_p + ".tmp", _p)

_dispatch_py = %q
if os.path.isfile(_dispatch_py):
    subprocess.run([sys.executable, _dispatch_py, "dispatch", "--max-conc", %q, "--jasna-root", %q], capture_output=True)
print("__CANCEL_OK__")
`, tmuxName, jasnaStateBase, stPath, queueDispatchPath, fmt.Sprintf("%d", maxConc), cfg.JasnaRoot)

	_, err := m.execPython(ctx, session, py, 25)
	if err == nil {
		if m.taskStore != nil {
			m.taskStore.MarkCancelled(session, taskID, time.Now())
		}
		m.markOverviewStaleAndRefresh(session, nil)
	}
	return err
}

// ResumeTask resumes a failed or cancelled Jasna task in-place inside its existing work directory and .jasna-resume cache.
func (m *Manager) ResumeTask(ctx context.Context, session, taskID string) (*TaskStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return nil, errors.New("无效的续传任务 ID")
	}

	cfg := m.store.Get().Jasna
	scriptDir := strings.TrimRight(cfg.ScriptDir, "/")
	maxConc := effectiveMaxConcurrent(cfg)
	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return nil, err
	}
	files[queueDispatchPath] = queueDispatchPyScript
	execFiles := []string{scriptDir + "/jasna.sh", scriptDir + "/download.sh", scriptDir + "/upload.sh", queueDispatchPath}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return nil, err
	}

	py := fmt.Sprintf(`import subprocess, sys
_p = subprocess.run(["python3", %q, "resume", %q, %q, %q], capture_output=True, text=True)
if _p.stdout:
    sys.stdout.write(_p.stdout)
if _p.returncode != 0:
    msg = (_p.stderr or _p.stdout or "").strip()
    raise RuntimeError(msg or "启动断点续传失败")
`, queueDispatchPath, taskID, cfg.JasnaRoot, fmt.Sprintf("%d", maxConc))

	res, err := m.execPython(ctx, session, py, 30)
	if err != nil {
		return nil, err
	}
	var updated TaskStatus
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, resumeSentinel); idx >= 0 {
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(resumeSentinel):])), &updated); err == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("启动断点续传失败，未收到远端任务状态确认")
	}

	m.mu.Lock()
	delete(m.notified, session+":"+taskID)
	m.mu.Unlock()

	if updated.Model != "" {
		updated.ModelLabel = ModelDisplayName(updated.Model)
	}
	updated.Stages = BuildTaskStages(&updated, "")
	EnrichTaskTiming(&updated, time.Now())
	if m.taskStore != nil {
		m.taskStore.Upsert(updated)
	}
	m.watchSession(session)
	m.markOverviewStaleAndRefresh(session, &updated)
	return &updated, nil
}

// ReorderWaitingTasks updates the execution order of waiting Jasna tasks on the remote VM.
func (m *Manager) ReorderWaitingTasks(ctx context.Context, session string, taskIDs []string) ([]string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(taskIDs))
	cleaned := make([]string, 0, len(taskIDs))
	for _, raw := range taskIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if !reTaskID.MatchString(id) || id == "deploy" {
			return nil, fmt.Errorf("无效的任务 ID %q", id)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		cleaned = append(cleaned, id)
	}
	if len(cleaned) == 0 {
		return nil, errors.New("请提供至少一个等待中的任务 ID")
	}

	if err := m.pushRemoteFiles(ctx, session, map[string]string{
		queueDispatchPath: queueDispatchPyScript,
	}, []string{queueDispatchPath}); err != nil {
		return nil, err
	}

	idsJSON, err := json.Marshal(cleaned)
	if err != nil {
		return nil, err
	}
	py := fmt.Sprintf(`import subprocess, sys
_p = subprocess.run(["python3", %q, "reorder", "--ids-json", %q], capture_output=True, text=True)
if _p.stdout:
    sys.stdout.write(_p.stdout)
if _p.returncode != 0:
    msg = (_p.stderr or _p.stdout or "").strip()
    raise RuntimeError(msg or "更新等待队列顺序失败")
`, queueDispatchPath, string(idsJSON))

	res, err := m.execPython(ctx, session, py, 30)
	if err != nil {
		return nil, err
	}
	var ordered []string
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, reorderSentinel); idx >= 0 {
			if err := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(reorderSentinel):])), &ordered); err == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("更新等待队列顺序失败，未收到远端确认")
	}

	orderMap := make(map[string]int, len(ordered))
	for i, id := range ordered {
		orderMap[id] = i + 1
	}

	m.mu.Lock()
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		cloned := cloneOverview(ce.data)
		for i := range cloned.Tasks {
			if cloned.Tasks[i].Stage == "waiting" && !cloned.Tasks[i].LocalOnly {
				if ord, ok := orderMap[cloned.Tasks[i].ID]; ok {
					cloned.Tasks[i].QueueOrder = ord
				}
			}
		}
		maxConc := cloned.MaxConcurrent
		if maxConc <= 0 && m.store != nil {
			maxConc = effectiveMaxConcurrent(m.store.Get().Jasna)
		}
		recomputeOverviewTaskStats(cloned, maxConc)
		ce.data = cloned
		ce.fetchedAt = time.Time{}
		m.overviewCache[session] = ce
	}
	m.mu.Unlock()

	if m.taskStore != nil {
		m.taskStore.UpdateWaitingOrders(session, orderMap)
	}

	m.refreshOverviewAsync(session)
	return ordered, nil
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
	maxConc := effectiveMaxConcurrent(cfg)
	files, err := m.buildRemoteFilesMap(cfg)
	if err != nil {
		return err
	}
	files[queueDispatchPath] = queueDispatchPyScript
	execFiles := []string{scriptDir + "/jasna.sh", scriptDir + "/download.sh", scriptDir + "/upload.sh", queueDispatchPath}
	if err := m.pushRemoteFiles(ctx, session, files, execFiles); err != nil {
		return err
	}

	taskDir := jasnaStateBase + "/" + taskID
	tmuxName := "cw_" + taskID
	uploadMode := cfg.UploadMode
	uploadSuffix := cfg.UploadSuffix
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
		uploadStep = fmt.Sprintf(`UPLOAD_OUT=$(%s upload "$OUTPUT_FILE" %s --no-rename 2> >(tee -a "$LOG_FILE" >&2))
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
on_exit() {
  if [[ -f %s ]]; then
    python3 %s dispatch --exclude-session %s --max-conc %d --jasna-root %s >/dev/null 2>&1 || true
  fi
}
trap on_exit EXIT
echo "[colab-web] 开始重新上传成品到 Google Drive..." | tee -a "$LOG_FILE"
set_stage "uploading" 0 "" "" "$OUTPUT_FILE"
rename_output_before_upload %s
%s
set_stage "succeeded" 0 "" "$REMOTE_PATH" "$OUTPUT_FILE"
echo "[colab-web] 重试上传完成: $REMOTE_PATH" | tee -a "$LOG_FILE"
`, shellQuote(taskDir), renameOutputSuffixScript, copyToDriveMountScript, shellQuote(queueDispatchPath), shellQuote(queueDispatchPath), shellQuote(tmuxName), maxConc, shellQuote(cfg.JasnaRoot), shellQuote(uploadSuffix), uploadStep)

	retryBatchPy := fmt.Sprintf(`#!/usr/bin/env python3
import datetime, hashlib, json, os, shutil, subprocess, sys, time

TASK_DIR = %q
STATUS_PATH = os.path.join(TASK_DIR, "status.json")
LOG_PATH = os.path.join(TASK_DIR, "task.log")
UPLOAD_SH = %q
UPLOAD_MODE = %q
UPLOAD_SUFFIX = %q
DRIVE_DEST = %q

def utc_now():
    return datetime.datetime.now(datetime.timezone.utc).strftime("%%Y-%%m-%%dT%%H:%%M:%%SZ")

def log_both(msg):
    if not msg.endswith("\n"):
        msg += "\n"
    sys.stdout.write(msg); sys.stdout.flush()
    with open(LOG_PATH, "a", encoding="utf-8") as lf:
        lf.write(msg)

def norm_suf(s):
    s = (s or "").strip()
    if not s: return ""
    return s if s.startswith(".") else "." + s

def resolve_local_file(p, suf):
    if p and os.path.isfile(p): return p
    if p:
        stem = os.path.splitext(p)[0]
        for ext in (norm_suf(suf), norm_suf(UPLOAD_SUFFIX), ".bin"):
            if ext and os.path.isfile(stem + ext):
                return stem + ext
    return ""

def copy_to_drive(src, dst):
    total = os.path.getsize(src)
    h_src = hashlib.sha256(); done = 0; t0 = time.monotonic(); last = 0.0; tmp = dst + ".part"
    with open(src, "rb") as rf, open(tmp, "wb") as wf:
        while True:
            c = rf.read(16 * 1024 * 1024)
            if not c: break
            wf.write(c); h_src.update(c); done += len(c)
            now = time.monotonic()
            if now - last >= 1.0:
                last = now
                pct = (done * 100.0 / total) if total > 0 else 100.0
                spd = done / max(0.01, now - t0) / (1024 * 1024)
                log_both(f"[DRIVE_COPY] {pct:.1f}%% | {done/(1024*1024):.1f} MB / {total/(1024*1024):.1f} MB | {spd:.1f} MB/s")
        wf.flush(); os.fsync(wf.fileno())
    h_dst = hashlib.sha256()
    with open(tmp, "rb") as vf:
        while True:
            c = vf.read(16 * 1024 * 1024)
            if not c: break
            h_dst.update(c)
    if h_src.hexdigest() != h_dst.hexdigest():
        try: os.remove(tmp)
        except Exception: pass
        raise RuntimeError("Drive 拷贝 SHA256 校验失败")
    os.replace(tmp, dst)

with open(STATUS_PATH, "r", encoding="utf-8") as f:
    st = json.load(f)

suf = st.get("upload_suffix", UPLOAD_SUFFIX)
nsuf = norm_suf(suf)
is_dir_mode = st.get("input_source") == "dir"
st["stage"] = "uploading"; st["last_stage"] = "uploading"; st["error"] = ""; st["finished_at"] = ""; st["updated_at"] = utc_now()
with open(STATUS_PATH + ".tmp", "w", encoding="utf-8") as f: json.dump(st, f, ensure_ascii=False)
os.replace(STATUS_PATH + ".tmp", STATUS_PATH)
log_both("=== [COLAB_STAGE:uploading] ===")
log_both("[colab-web] 开始批量重新上传本地成品到 Google Drive...")

items = st.get("items", [])
uploaded_cnt = 0
failed_cnt = 0
for idx, it in enumerate(items):
    if it.get("remote_path"):
        continue
    loc = resolve_local_file(it.get("output_path", ""), suf)
    if not loc:
        continue
    it["stage"] = "uploading"; it["error"] = ""
    st["current_item_index"] = idx; st["current_item_name"] = os.path.basename(loc); st["updated_at"] = utc_now()
    with open(STATUS_PATH + ".tmp", "w", encoding="utf-8") as f: json.dump(st, f, ensure_ascii=False)
    os.replace(STATUS_PATH + ".tmp", STATUS_PATH)

    stage_tmp = ""
    src_for_up = loc
    try:
        if is_dir_mode:
            sdir = os.path.join(TASK_DIR, ".upload_stage"); os.makedirs(sdir, exist_ok=True)
            stage_tmp = os.path.join(sdir, os.path.basename(loc))
            try:
                if os.path.exists(stage_tmp): os.remove(stage_tmp)
                os.link(loc, stage_tmp)
            except Exception:
                shutil.copy2(loc, stage_tmp)
            src_for_up = stage_tmp
        if nsuf:
            base = os.path.basename(src_for_up)
            if base != nsuf and not base.endswith(nsuf):
                new_base = (os.path.splitext(base)[0] + nsuf) if "." in base and not (base.startswith(".") and "." not in base[1:]) else (base + nsuf)
                renamed = os.path.join(os.path.dirname(src_for_up), new_base)
                os.replace(src_for_up, renamed)
                src_for_up = renamed
                if not is_dir_mode:
                    it["output_path"] = src_for_up
                    stage_tmp = ""
                else:
                    stage_tmp = src_for_up

        if UPLOAD_MODE == "drive_mount":
            if not (os.path.isdir("/content/drive/MyDrive") or os.path.isdir("/content/drive")):
                raise RuntimeError("/content/drive 未挂载")
            os.makedirs(DRIVE_DEST, exist_ok=True)
            dst = os.path.join(DRIVE_DEST, os.path.basename(src_for_up))
            copy_to_drive(src_for_up, dst)
            rpath = dst
        else:
            p = subprocess.run([UPLOAD_SH, "upload", src_for_up, DRIVE_DEST, "--no-rename"], capture_output=True, text=True)
            out_all = (p.stdout or "") + (p.stderr or "")
            if out_all: log_both(out_all)
            if p.returncode != 0:
                raise RuntimeError(f"上传失败 (退出码 {p.returncode})")
            lines = [ln.strip() for ln in (p.stdout or "").splitlines() if ln.strip()]
            rpath = lines[-1] if lines else ""
        it["remote_path"] = rpath; it["stage"] = "succeeded"; it["progress"] = 100.0; it["finished_at"] = utc_now()
        st["remote_path"] = rpath; uploaded_cnt += 1
    except Exception as exc:
        it["stage"] = "failed"; it["error"] = str(exc)[:300]; failed_cnt += 1
        log_both(f"[colab-web] 重试上传失败 ({loc}): {exc}")
    finally:
        if stage_tmp and os.path.exists(stage_tmp):
            try: os.remove(stage_tmp)
            except Exception: pass

st["completed_items"] = sum(1 for x in items if x.get("stage") == "succeeded")
st["failed_items"] = sum(1 for x in items if x.get("stage") in ("failed", "cancelled"))
st["updated_at"] = utc_now(); st["finished_at"] = utc_now()
if failed_cnt == 0 and st["failed_items"] == 0:
    st["stage"] = "succeeded"; st["error"] = ""
    log_both(f"[colab-web] 批量重试上传完成: 本次上传 {uploaded_cnt} 项")
else:
    st["stage"] = "failed"; st["error"] = f"批量重试上传部分失败 (成功 {uploaded_cnt}，失败 {failed_cnt})"
with open(STATUS_PATH + ".tmp", "w", encoding="utf-8") as f: json.dump(st, f, ensure_ascii=False)
os.replace(STATUS_PATH + ".tmp", STATUS_PATH)
if os.path.isfile(%q):
    try:
        subprocess.run([sys.executable, %q, "dispatch", "--exclude-session", %q, "--max-conc", %q, "--jasna-root", %q], capture_output=True)
    except Exception:
        pass
if failed_cnt > 0:
    sys.exit(1)
`, taskDir, scriptDir+"/upload.sh", uploadMode, uploadSuffix, driveDest, queueDispatchPath, queueDispatchPath, tmuxName, fmt.Sprintf("%d", maxConc), cfg.JasnaRoot)

	py := fmt.Sprintf(`import json, os, shlex, subprocess
_tdir = %q
_st_p = os.path.join(_tdir, "status.json")
if not os.path.isfile(_st_p):
    raise RuntimeError("找不到任务状态文件")
with open(_st_p) as _f:
    _st = json.load(_f)
if subprocess.run(["tmux", "has-session", "-t", "=%s"], capture_output=True).returncode == 0:
    raise RuntimeError("当前任务仍在运行中")

_items = _st.get("items") or []
if _items:
    _has_any = False
    for _it in _items:
        _p = _it.get("output_path", "")
        if _p and os.path.isfile(_p):
            _has_any = True; break
        if _p:
            _stem = os.path.splitext(_p)[0]
            for _ext in (_st.get("upload_suffix", ""), %q, ".bin"):
                if _ext:
                    _cand = _stem + (_ext if _ext.startswith(".") else "." + _ext)
                    if os.path.isfile(_cand):
                        _has_any = True; break
    if not _has_any:
        raise RuntimeError("批量任务下未找到任何本地已完成的输出视频文件")
    _sh_p = os.path.join(_tdir, "retry_upload_batch.py")
    with open(_sh_p, "w", encoding="utf-8") as _f:
        _f.write(%q)
    os.chmod(_sh_p, 0o700)
    subprocess.run(["tmux", "new-session", "-d", "-s", %q, "-x", "120", "-y", "34", "python3", _sh_p], check=True)
    print("__RETRY_UPLOAD_STARTED__")
else:
    _out = _st.get("output_path", "")
    if _out and not os.path.isfile(_out):
        _stem = os.path.splitext(_out)[0]
        for _cand_ext in (_st.get("upload_suffix", ""), %q, ".bin"):
            if _cand_ext:
                _cand = _stem + _cand_ext
                if os.path.isfile(_cand):
                    _out = _cand
                    break
    if not _out or not os.path.isfile(_out):
        raise RuntimeError("找不到本地输出视频: " + _out)
    _sh = %q.replace("__OUTPUT_FILE__", shlex.quote(_out))
    _sh_p = os.path.join(_tdir, "retry_upload.sh")
    with open(_sh_p, "w") as _f:
        _f.write(_sh)
    os.chmod(_sh_p, 0o700)
    subprocess.run(["tmux", "new-session", "-d", "-s", %q, "-x", "120", "-y", "34", "bash", _sh_p], check=True)
    print("__RETRY_UPLOAD_STARTED__")
`, taskDir, tmuxName, uploadSuffix, retryBatchPy, tmuxName, uploadSuffix, retryScriptTpl, tmuxName)

	res, err := m.execPython(ctx, session, py, 25)
	if err != nil {
		return err
	}
	if !strings.Contains(res.Stdout, "__RETRY_UPLOAD_STARTED__") {
		return errors.New("启动重试上传失败")
	}
	m.watchSession(session)
	m.markOverviewStaleAndRefresh(session, nil)
	return nil
}
