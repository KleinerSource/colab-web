package jasna

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/notify"
	"jasna-studio/internal/sshpool"
	"jasna-studio/internal/transport"
	"jasna-studio/internal/workerbin"
)

const (
	overviewSentinel       = "__COLAB_WEB_JASNA_OVERVIEW__"
	preflightSentinel      = "__JASNA_PREFLIGHT__"
	logsSentinel      = "__COLAB_WEB_JASNA_LOGS__"
	submitSentinel    = "__COLAB_WEB_JASNA_SUBMIT__"
	startSentinel     = "__COLAB_WEB_JASNA_START__"
	resumeSentinel    = "__COLAB_WEB_JASNA_RESUME__"
	reorderSentinel        = "__COLAB_WEB_JASNA_REORDER__"
	uploadUpdateSentinel   = "__COLAB_WEB_JASNA_UPLOAD_UPDATED__"
	upgradeSentinel        = "__COLAB_WEB_WORKER_UPGRADE__"
	deployUpToDateSentinel = "__DEPLOY_UP_TO_DATE__"
	deployCancelSentinel   = "__COLAB_WEB_JASNA_DEPLOY_CANCEL__"
	envCompatSentinel      = "__COLAB_ENV_COMPAT__"
	sysMetricsSentinel     = "__COLAB_SYS_METRICS__"
	jasnaStateBase         = "/tmp/colab-web-jasna"
	deployTabID            = "jasna_deploy"
	deployTmuxName         = "cw_jasna_deploy"

	rcloneQuotaFreshTTL        = 60 * time.Second
	rcloneQuotaStaleDisplayTTL = 10 * time.Minute
	rcloneQuotaErrorBackoff    = 3 * time.Minute
	pendingDeployQueuedTTL     = 6 * time.Minute
	serverDeadDeployGrace      = 15 * time.Second
)

var (
	reTaskID           = regexp.MustCompile(`^(?:deploy|jasna_[a-f0-9]{8})$`)
	reTmuxTabID        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	reRcloneRemoteName = regexp.MustCompile(`^[A-Za-z0-9_-]+:$`)
)

type overviewCacheEntry struct {
	data      *DeviceOverview
	fetchedAt time.Time
}

type overviewInflightCall struct {
	done  chan struct{}
	epoch uint64
	res   *DeviceOverview
	err   error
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

type envCompatCacheEntry struct {
	jasnaVersion string
	activated    bool
	fetchedAt    time.Time
}

type sysMetricsCompatCacheEntry struct {
	cpuCores    int
	cpuUsagePct float64
	ramUsedGB   float64
	ramTotalGB  float64
	diskUsedGB  float64
	diskTotalGB float64
	diskFreeGB  float64
	disks       []DiskMountInfo
	fetchedAt   time.Time
}

type preflightCacheEntry struct {
	data      *PreflightReport
	fetchedAt time.Time
}

type rcloneQuotaCacheEntry struct {
	data      *RcloneQuota
	fetchedAt time.Time
}

// SessionActivitySummary summarizes whether a VM is running any Jasna task, deploy, download,
// active cw_* tmux process, or sustained GPU workload.
type SessionActivitySummary struct {
	Busy  bool
	Label string
}

// Manager orchestrates Jasna LTX deployment, job execution, live monitoring, and Telegram alerts
// by deploying and directly invoking the native Linux colab-worker binary over SSH / local shell / colab exec.
type Manager struct {
	runner       colab.Runner
	store        *config.Store
	taskStore       *TaskStore
	poolStore       *TaskPoolStore
	taskLogStore    *TaskLogStore
	keyStore        *JasnaKeyStore
	scheduler       *Scheduler
	notifier        *notify.TelegramNotifier
	eventHook       func(eventlog.Entry)
	activityHook    func(session string)
	rcloneQuotaHook func(session string)
	keysChangeHook  func(JasnaKeysSnapshot)
	sshPool         *sshpool.Pool
	transport    *transport.Executor
	nodeReg      *nodes.Registry
	logger       *slog.Logger

	mu                     sync.Mutex
	watchedSessions        map[string]struct{}
	notified               map[string]string            // session:taskID -> last terminal event notified
	notifiedDownloads      map[string]string            // session:batchID -> last terminal stage notified
	downloadsSeeded        map[string]bool              // session -> initial download state seeded
	workerReady            map[string]string            // session -> deployed worker sha256
	workerPath             map[string]string            // session -> resolved worker binary path
	workerDeploying        map[string]*workerDeployCall // session -> in-flight deploy
	workerUpgradePending   map[string]string            // session -> deferred upgrade reason
	workerUpgradeMandatory map[string]bool              // session -> true when upgrade is required regardless of toggle
	workerManualHeld       map[string]string            // session -> remote version skipped under manual upgrade mode
	envCompatCache         map[string]envCompatCacheEntry
	sysMetricsCompatCache  map[string]sysMetricsCompatCacheEntry
	preflightCache         map[string]preflightCacheEntry
	rcloneQuotaCache       map[string]rcloneQuotaCacheEntry
	rcloneQuotaInflight    map[string]bool
	rcloneQuotaRetryAfter  map[string]time.Time
	pathQuotaCache         map[string]pathQuotaCacheEntry
	pathQuotaInflight      map[string]bool
	pathQuotaRetryAfter    map[string]time.Time
	overviewCache          map[string]overviewCacheEntry
	overviewEpoch          map[string]uint64
	overviewInflight       map[string]*overviewInflightCall
	downloadsCache         map[string]downloadsCacheEntry
	downloadsInflight      map[string]*downloadsInflightCall
	pendingDeploys         map[string]*DeployStatus
	lastActivity           map[string]SessionActivitySummary
	streamHubs             map[string]*sessionStreamHub
	sshWatchPaused         map[string]bool
	taskLogSyncInflight    map[string]*taskLogSyncCall
	taskLogSyncRetryAfter  map[string]time.Time
	taskLogSyncSem         chan struct{}
	openStreamFn          func(ctx context.Context, session, command string) (*sshpool.CommandStream, error)
	idleGraceOverride     time.Duration
	keyAllocMu            sync.Mutex
	keyInFlightDevices    map[string]map[string]struct{}
	bgCtx                 context.Context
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
	taskPoolPath := ""
	taskLogDir := ""
	keyStorePath := ""
	if store != nil {
		if dir := strings.TrimSpace(store.ConfigDir()); dir != "" && dir != "." {
			taskStorePath = filepath.Join(dir, "jasna-tasks.json")
			taskPoolPath = filepath.Join(dir, "jasna-task-pool.json")
			taskLogDir = filepath.Join(dir, "jasna-task-logs")
			keyStorePath = filepath.Join(dir, "jasna_keys.json")
		}
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	ts := NewTaskStore(taskStorePath)
	ps := NewTaskPoolStore(taskPoolPath)
	tls := NewTaskLogStore(taskLogDir)
	ks := NewJasnaKeyStore(keyStorePath)
	ps.SetEvictHook(tls.DeleteManagedBatch)
	mgr := &Manager{
		runner:               runner,
		store:                store,
		taskStore:            ts,
		poolStore:            ps,
		taskLogStore:         tls,
		keyStore:             ks,
		notifier:             notifier,
		logger:               logger,
		watchedSessions:      make(map[string]struct{}),
		notified:             ts.TerminalStages(),
		notifiedDownloads:    make(map[string]string),
		downloadsSeeded:        make(map[string]bool),
		workerReady:            make(map[string]string),
		workerPath:             make(map[string]string),
		workerDeploying:        make(map[string]*workerDeployCall),
		workerUpgradePending:   make(map[string]string),
		workerUpgradeMandatory: make(map[string]bool),
		workerManualHeld:       make(map[string]string),
		envCompatCache:         make(map[string]envCompatCacheEntry),
		sysMetricsCompatCache:  make(map[string]sysMetricsCompatCacheEntry),
		preflightCache:         make(map[string]preflightCacheEntry),
		rcloneQuotaCache:       make(map[string]rcloneQuotaCacheEntry),
		rcloneQuotaInflight:    make(map[string]bool),
		rcloneQuotaRetryAfter:  make(map[string]time.Time),
		pathQuotaCache:         make(map[string]pathQuotaCacheEntry),
		pathQuotaInflight:      make(map[string]bool),
		pathQuotaRetryAfter:    make(map[string]time.Time),
		overviewCache:          make(map[string]overviewCacheEntry),
		overviewEpoch:          make(map[string]uint64),
		overviewInflight:       make(map[string]*overviewInflightCall),
		downloadsCache:         make(map[string]downloadsCacheEntry),
		downloadsInflight:      make(map[string]*downloadsInflightCall),
		pendingDeploys:         make(map[string]*DeployStatus),
		lastActivity:           make(map[string]SessionActivitySummary),
		streamHubs:             make(map[string]*sessionStreamHub),
		sshWatchPaused:         make(map[string]bool),
		taskLogSyncInflight:    make(map[string]*taskLogSyncCall),
		taskLogSyncRetryAfter: make(map[string]time.Time),
		taskLogSyncSem:        make(chan struct{}, 4),
		keyInFlightDevices:    make(map[string]map[string]struct{}),
		bgCtx:                 bgCtx,
		bgCancel:               bgCancel,
		stopCh:                 make(chan struct{}),
	}
	mgr.scheduler = NewScheduler(mgr, ps)
	mgr.deduplicateArchivedTaskLogs()
	return mgr
}

// SetTransport attaches a unified multi-provider transport executor to the manager.
func (m *Manager) SetTransport(t *transport.Executor) {
	m.mu.Lock()
	m.transport = t
	m.mu.Unlock()
}

// SetRegistry attaches a unified node registry to the manager.
func (m *Manager) SetRegistry(r *nodes.Registry) {
	m.mu.Lock()
	m.nodeReg = r
	m.mu.Unlock()
}

// SetEventHook registers a callback invoked when Jasna tasks or download batches reach terminal states.
func (m *Manager) SetEventHook(fn func(eventlog.Entry)) {
	m.mu.Lock()
	m.eventHook = fn
	m.mu.Unlock()
}

// SetActivityHook registers a callback invoked whenever a session's computed busy/idle activity changes.
func (m *Manager) SetActivityHook(fn func(session string)) {
	m.mu.Lock()
	m.activityHook = fn
	m.mu.Unlock()
}

// SetRcloneQuotaHook registers a callback invoked whenever a session's cached rclone quota updates.
func (m *Manager) SetRcloneQuotaHook(fn func(session string)) {
	m.mu.Lock()
	m.rcloneQuotaHook = fn
	m.mu.Unlock()
}

func canonicalSessionKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if nk, err := nodes.ParseNodeKey(trimmed); err == nil {
		if nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH {
			return nk.Raw
		}
	}
	if ref, err := colab.ParseSessionRef(trimmed, config.DefaultSystemAccountID); err == nil {
		return ref.StorageKey()
	}
	return trimmed
}

func isIdleShellCommand(cmd string) bool {
	c := strings.ToLower(strings.TrimSpace(cmd))
	c = strings.TrimPrefix(c, "-")
	switch c {
	case "", "sh", "bash", "dash", "zsh", "ash", "fish", "tmux":
		return true
	default:
		return false
	}
}

func (m *Manager) computeSessionActivityLocked(session string) SessionActivitySummary {
	key := canonicalSessionKey(session)
	if key == "" {
		return SessionActivitySummary{}
	}
	ce, hasOv := m.overviewCache[key]
	if !hasOv && key != session {
		ce, hasOv = m.overviewCache[session]
	}
	de, hasDl := m.downloadsCache[key]
	if !hasDl && key != session {
		de, hasDl = m.downloadsCache[session]
	}

	var labels []string
	seen := make(map[string]struct{}, 6)
	addLabel := func(lbl string) {
		lbl = strings.TrimSpace(lbl)
		if lbl == "" {
			return
		}
		if _, ok := seen[lbl]; ok {
			return
		}
		seen[lbl] = struct{}{}
		labels = append(labels, lbl)
	}

	hasJasnaLabel := false
	hasDeployLabel := false
	hasDownloadLabel := false

	if hasOv && ce.data != nil {
		ov := ce.data
		switch {
		case ov.ActiveTaskCount > 0 && ov.WaitingTaskCount > 0:
			addLabel(fmt.Sprintf("Jasna %d运行/%d排队", ov.ActiveTaskCount, ov.WaitingTaskCount))
			hasJasnaLabel = true
		case ov.ActiveTaskCount == 1:
			addLabel("Jasna 任务")
			hasJasnaLabel = true
		case ov.ActiveTaskCount > 1:
			addLabel(fmt.Sprintf("Jasna %d个任务", ov.ActiveTaskCount))
			hasJasnaLabel = true
		case ov.WaitingTaskCount > 0:
			addLabel(fmt.Sprintf("Jasna %d个排队", ov.WaitingTaskCount))
			hasJasnaLabel = true
		case ov.Env.ActiveSlots > 0:
			addLabel("Jasna 运行中")
			hasJasnaLabel = true
		}

		if (ov.Deploy != nil && ov.Deploy.Stage == "deploying") || ov.Env.InstallLocked {
			addLabel("Jasna 部署")
			hasDeployLabel = true
		}

		if !hasJasnaLabel {
			uploadingCount := 0
			for _, t := range ov.Tasks {
				if !t.LocalOnly && isTaskUploadOnly(t) {
					uploadingCount++
				}
			}
			if uploadingCount == 1 {
				addLabel("Jasna 上传中")
				hasJasnaLabel = true
			} else if uploadingCount > 1 {
				addLabel(fmt.Sprintf("Jasna %d个上传中", uploadingCount))
				hasJasnaLabel = true
			}
		}
	}

	if hasDl {
		activeDL := 0
		for _, b := range de.data {
			if b.Stage == "queued" || b.Stage == "downloading" {
				activeDL++
			}
		}
		if activeDL == 1 {
			addLabel("视频下载")
			hasDownloadLabel = true
		} else if activeDL > 1 {
			addLabel(fmt.Sprintf("视频下载 (%d)", activeDL))
			hasDownloadLabel = true
		}
	}

	if hasOv && ce.data != nil {
		termCmdCount := 0
		for _, ts := range ce.data.TmuxSessions {
			if isIdleShellCommand(ts.Command) {
				continue
			}
			switch {
			case ts.Name == deployTmuxName:
				if !hasDeployLabel {
					addLabel("Jasna 部署")
					hasDeployLabel = true
				}
			case ts.IsJasna:
				if !hasJasnaLabel {
					addLabel("Jasna 任务")
					hasJasnaLabel = true
				}
			case strings.HasPrefix(ts.TabID, "dl_"):
				if !hasDownloadLabel {
					addLabel("视频下载")
					hasDownloadLabel = true
				}
			default:
				if termCmdCount < 2 {
					addLabel("终端: " + strings.TrimSpace(ts.Command))
					termCmdCount++
				}
			}
		}
	}

	if len(labels) == 0 && hasOv && ce.data != nil {
		if !ce.fetchedAt.IsZero() && time.Since(ce.fetchedAt) <= 90*time.Second {
			maxUtil := 0.0
			if len(ce.data.GPUs) > 0 {
				for _, g := range ce.data.GPUs {
					if g.UtilPercent > maxUtil {
						maxUtil = g.UtilPercent
					}
				}
			} else if ce.data.GPU != nil {
				maxUtil = ce.data.GPU.UtilPercent
			}
			if maxUtil >= 15 {
				addLabel(fmt.Sprintf("GPU %.0f%%", maxUtil))
			}
		}
	}

	if len(labels) == 0 {
		return SessionActivitySummary{}
	}
	return SessionActivitySummary{
		Busy:  true,
		Label: strings.Join(labels, " + "),
	}
}

// SessionActivity reports cached remote Jasna/download/tmux/GPU activity for session.
func (m *Manager) SessionActivity(session string) (bool, string) {
	m.mu.Lock()
	summary := m.computeSessionActivityLocked(session)
	m.mu.Unlock()
	return summary.Busy, summary.Label
}

// HasRunningJasnaTaskForNode reports whether session currently has any running or dispatching Jasna task.
func (m *Manager) HasRunningJasnaTaskForNode(session string) (bool, int, []string) {
	key := canonicalSessionKey(session)
	if key == "" {
		return false, 0, nil
	}

	var titles []string
	seen := make(map[string]struct{})
	addTitle := func(title string) {
		trimmed := strings.TrimSpace(title)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		titles = append(titles, trimmed)
	}

	poolCount := 0
	if m.poolStore != nil {
		for _, mt := range m.poolStore.ActiveTasks() {
			if canonicalSessionKey(mt.AssignedNode) == key {
				poolCount++
				addTitle(mt.Title)
			}
		}
	}

	ovCount := 0
	m.mu.Lock()
	if ce, ok := m.overviewCache[key]; ok && ce.data != nil {
		ov := ce.data
		if ov.ActiveTaskCount > ovCount {
			ovCount = ov.ActiveTaskCount
		}
		if ov.WaitingTaskCount > 0 && ov.ActiveTaskCount+ov.WaitingTaskCount > ovCount {
			ovCount = ov.ActiveTaskCount + ov.WaitingTaskCount
		}
		if ov.Env.ActiveSlots > ovCount {
			ovCount = ov.Env.ActiveSlots
		}
		if ovCount == 0 {
			uploading := 0
			for _, t := range ov.Tasks {
				if !t.LocalOnly && isTaskUploadOnly(t) {
					uploading++
					if t.InputPath != "" {
						addTitle(filepath.Base(t.InputPath))
					} else {
						addTitle(t.ID)
					}
				}
			}
			if uploading > ovCount {
				ovCount = uploading
			}
		}
		if ovCount == 0 {
			for _, ts := range ov.TmuxSessions {
				if !isIdleShellCommand(ts.Command) && ts.IsJasna {
					ovCount = 1
					break
				}
			}
		}
	}
	m.mu.Unlock()

	count := poolCount
	if ovCount > count {
		count = ovCount
	}
	return count > 0, count, titles
}

// HasFreshActivityCache reports whether both overview and download caches for session are newer than maxAge.
func (m *Manager) HasFreshActivityCache(session string, maxAge time.Duration) bool {
	key := canonicalSessionKey(session)
	if key == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ce, hasOv := m.overviewCache[key]
	de, hasDl := m.downloadsCache[key]
	if !hasOv || ce.data == nil || ce.fetchedAt.IsZero() || time.Since(ce.fetchedAt) > maxAge {
		return false
	}
	if !hasDl || de.fetchedAt.IsZero() || time.Since(de.fetchedAt) > maxAge {
		return false
	}
	return true
}

func (m *Manager) maybeNotifyActivityChanged(session string) {
	key := canonicalSessionKey(session)
	if key == "" {
		return
	}
	m.mu.Lock()
	if m.lastActivity == nil {
		m.lastActivity = make(map[string]SessionActivitySummary)
	}
	next := m.computeSessionActivityLocked(key)
	prev, existed := m.lastActivity[key]
	changed := (!existed && next.Busy) || (existed && prev != next)
	if !next.Busy {
		delete(m.lastActivity, key)
	} else {
		m.lastActivity[key] = next
	}
	hook := m.activityHook
	m.mu.Unlock()

	if changed && hook != nil {
		hook(key)
	}
}

// SetSSHPool attaches the shared single-tunnel SSH pool so probes & worker invocations execute in ~80ms
// without blocking Jupyter kernels or creating duplicate SSH connections.
func (m *Manager) SetSSHPool(pool *sshpool.Pool) {
	m.sshPool = pool
}

// SetTaskPoolHook registers a callback invoked when the local multi-node task pool changes.
func (m *Manager) SetTaskPoolHook(fn func(TaskPoolSnapshot)) {
	if m.scheduler != nil {
		m.scheduler.SetChangeHook(fn)
	}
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

	if m.scheduler != nil {
		m.scheduler.Start()
	}

	go func() {
		defer m.bgWG.Done()
		select {
		case <-m.stopCh:
			return
		case <-time.After(200 * time.Millisecond):
		}
		m.pollOnlineSessions()

		ticker := time.NewTicker(4 * time.Second)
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
	hubs := make([]*sessionStreamHub, 0, len(m.streamHubs))
	for k, h := range m.streamHubs {
		hubs = append(hubs, h)
		delete(m.streamHubs, k)
	}
	m.mu.Unlock()
	for _, h := range hubs {
		h.stop()
	}
	m.stopOnce.Do(func() {
		close(m.stopCh)
		if m.bgCancel != nil {
			m.bgCancel()
		}
	})
	if m.scheduler != nil {
		m.scheduler.Shutdown()
	}
	m.bgWG.Wait()
}

func (m *Manager) watchSession(session string) {
	m.mu.Lock()
	m.watchedSessions[session] = struct{}{}
	m.mu.Unlock()
}

// GoBackground launches fn inside a managed goroutine tied to Manager lifecycle and Shutdown().
func (m *Manager) GoBackground(fn func(ctx context.Context)) bool {
	if fn == nil {
		return false
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return false
	}
	m.bgWG.Add(1)
	ctx := m.bgCtx
	m.mu.Unlock()

	go func() {
		defer m.bgWG.Done()
		fn(ctx)
	}()
	return true
}

func cloneDeployStatus(src *DeployStatus) *DeployStatus {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.Stages) > 0 {
		cp.Stages = make([]DeployStageStep, len(src.Stages))
		copy(cp.Stages, src.Stages)
	}
	return &cp
}

func markServerDeployInterrupted(d *DeployStatus, stepLabel, errMsg string, now time.Time) {
	if d == nil {
		return
	}
	nowStr := now.UTC().Format(time.RFC3339)
	interruptedKey := strings.TrimSpace(d.CurrentStage)
	if interruptedKey == "" {
		for _, st := range d.Stages {
			if st.Status == "active" {
				interruptedKey = st.Key
				break
			}
		}
	}
	if interruptedKey == "" {
		interruptedKey = strings.TrimSpace(d.FailedStage)
	}
	if interruptedKey == "" {
		for _, st := range d.Stages {
			if st.Status != "done" && st.Status != "skipped" {
				interruptedKey = st.Key
				break
			}
		}
	}
	for i := range d.Stages {
		st := &d.Stages[i]
		if st.Status == "active" || (interruptedKey != "" && st.Key == interruptedKey && st.Status != "done" && st.Status != "skipped") {
			st.Status = "failed"
			st.Retryable = true
			st.Error = errMsg
			st.UpdatedAt = nowStr
		}
	}
	d.Stage = "failed"
	d.TmuxAlive = false
	d.FailedStage = interruptedKey
	d.CurrentStage = ""
	d.Step = stepLabel
	d.Error = errMsg
	d.NeedsConfirm = false
	d.ConfirmPrompt = ""
	d.ExitCode = 1
	d.FinishedAt = nowStr
	d.UpdatedAt = nowStr
}

func reconcileStaleDeployInMemory(d *DeployStatus, envInstallLocked bool, now time.Time) bool {
	if d == nil || d.Stage != "deploying" || d.TmuxAlive || envInstallLocked {
		return false
	}
	tsRaw := strings.TrimSpace(d.UpdatedAt)
	if tsRaw == "" {
		tsRaw = strings.TrimSpace(d.StartedAt)
	}
	if tsRaw == "" {
		return false
	}
	ts, err := time.Parse(time.RFC3339, tsRaw)
	if err != nil {
		ts, err = time.Parse(time.RFC3339Nano, tsRaw)
		if err != nil {
			return false
		}
	}
	if now.Sub(ts) < serverDeadDeployGrace {
		return false
	}
	markServerDeployInterrupted(
		d,
		"部署意外中断",
		"设备重启或后台部署进程意外退出，部署已中断（可从失败阶段继续或重新部署）",
		now,
	)
	return true
}

// MarkDeployQueued marks session as having a background deploy dispatch queued before remote execution starts.
func (m *Manager) MarkDeployQueued(session, step string) {
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	s := strings.TrimSpace(step)
	if s == "" {
		s = "正在后台下发部署"
	}
	m.mu.Lock()
	if m.pendingDeploys == nil {
		m.pendingDeploys = make(map[string]*DeployStatus)
	}
	m.pendingDeploys[session] = &DeployStatus{
		Stage:     "queued",
		Step:      s,
		StartedAt: now,
		UpdatedAt: now,
	}
	m.watchedSessions[session] = struct{}{}
	if ce, ok := m.overviewCache[session]; ok {
		ce.fetchedAt = time.Time{}
		m.overviewCache[session] = ce
	}
	m.mu.Unlock()
}

// MarkDeployFailed records a failed background deploy dispatch for session and pushes an immediate task pool update.
func (m *Manager) MarkDeployFailed(session, errMsg string) {
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	m.mu.Lock()
	if m.pendingDeploys == nil {
		m.pendingDeploys = make(map[string]*DeployStatus)
	}
	m.pendingDeploys[session] = &DeployStatus{
		Stage:      "failed",
		Step:       "下发部署失败",
		Error:      strings.TrimSpace(errMsg),
		UpdatedAt:  now,
		FinishedAt: now,
	}
	m.mu.Unlock()
	m.EmitTaskPoolSnapshot()
}

// MarkDeploySucceeded stores a short-lived completed deploy status for session and pushes an immediate task pool update.
func (m *Manager) MarkDeploySucceeded(session string, st *DeployStatus) {
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	cp := cloneDeployStatus(st)
	if cp == nil {
		cp = &DeployStatus{}
	}
	cp.Stage = "succeeded"
	if cp.Progress == 0 {
		cp.Progress = 100
	}
	if cp.Step == "" {
		cp.Step = "Jasna 已是最新版本"
	}
	if cp.FinishedAt == "" {
		cp.FinishedAt = now
	}
	cp.UpdatedAt = now
	m.mu.Lock()
	if m.pendingDeploys == nil {
		m.pendingDeploys = make(map[string]*DeployStatus)
	}
	m.pendingDeploys[session] = cp
	m.mu.Unlock()
	m.EmitTaskPoolSnapshot()
}

// ClearPendingDeploy removes any optimistic/transient deploy status entry for session.
func (m *Manager) ClearPendingDeploy(session string) {
	session = strings.TrimSpace(session)
	if session == "" {
		return
	}
	m.mu.Lock()
	delete(m.pendingDeploys, session)
	m.mu.Unlock()
}

// GetPendingDeploy returns a copy of any active/transient deploy status for session.
func (m *Manager) GetPendingDeploy(session string) *DeployStatus {
	session = strings.TrimSpace(session)
	if session == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	pd, ok := m.pendingDeploys[session]
	if !ok || pd == nil {
		return nil
	}
	if pd.Stage == "succeeded" && pd.FinishedAt != "" {
		if ts, err := time.Parse(time.RFC3339, pd.FinishedAt); err == nil && time.Since(ts) > 2*time.Minute {
			delete(m.pendingDeploys, session)
			return nil
		}
	}
	if pd.Stage == "queued" {
		tsRaw := strings.TrimSpace(pd.UpdatedAt)
		if tsRaw == "" {
			tsRaw = strings.TrimSpace(pd.StartedAt)
		}
		if tsRaw != "" {
			if ts, err := time.Parse(time.RFC3339, tsRaw); err == nil && time.Since(ts) > pendingDeployQueuedTTL {
				delete(m.pendingDeploys, session)
				return nil
			}
		}
	}
	return cloneDeployStatus(pd)
}

// HasPendingOrActivePoolWork reports whether session has queued/active deployment or task-pool work in flight.
func (m *Manager) HasPendingOrActivePoolWork(session string) bool {
	session = strings.TrimSpace(session)
	if session == "" {
		return false
	}
	canon := canonicalSessionKey(session)
	if pd := m.GetPendingDeploy(session); pd != nil && (pd.Stage == "queued" || pd.Stage == "deploying") {
		return true
	}
	if canon != "" && canon != session {
		if pd := m.GetPendingDeploy(canon); pd != nil && (pd.Stage == "queued" || pd.Stage == "deploying") {
			return true
		}
	}
	sched := m.scheduler
	if sched == nil {
		return false
	}
	targetInFlight := inFlightKey(session)
	sched.mu.Lock()
	for k, cnt := range sched.inFlight {
		if cnt > 0 && inFlightKey(k) == targetInFlight {
			sched.mu.Unlock()
			return true
		}
	}
	sched.mu.Unlock()

	if sched.poolStore != nil {
		for _, mt := range sched.poolStore.ActiveTasks() {
			if inFlightKey(mt.AssignedNode) == targetInFlight {
				return true
			}
		}
	}
	return false
}

func isColabNodeKey(session string) bool {
	nk, err := nodes.ParseNodeKey(session)
	return err == nil && nk.Provider == nodes.ProviderColab
}

func (m *Manager) parseSessionRef(rawSession string) (colab.SessionRef, error) {
	return colab.ParseSessionRef(rawSession, config.DefaultSystemAccountID)
}

func (m *Manager) sessionJasnaConfig(rawSession string) config.JasnaConfig {
	if m.store == nil {
		return config.DefaultConfig().Jasna
	}
	if nk, err := nodes.ParseNodeKey(rawSession); err == nil {
		switch nk.Provider {
		case nodes.ProviderLocal:
			return m.store.ResolveLocalNodeJasnaConfig()
		case nodes.ProviderSSH:
			return m.store.ResolveSSHNodeJasnaConfig(nk.ID)
		}
	}
	if ref, err := m.parseSessionRef(rawSession); err == nil {
		return m.store.ResolveColabSessionJasnaConfig(ref.AccountID, ref.StorageKey())
	}
	return m.store.Get().Jasna
}

func (m *Manager) sessionNodeHome(rawSession string) string {
	if m.nodeReg != nil {
		return m.nodeReg.ResolveNodeHome(rawSession)
	}
	nk, err := nodes.ParseNodeKey(rawSession)
	if err != nil {
		return "/root"
	}
	switch nk.Provider {
	case nodes.ProviderLocal:
		home, _ := os.UserHomeDir()
		if strings.TrimSpace(home) == "" {
			return "/root"
		}
		return strings.TrimRight(strings.TrimSpace(home), "/")
	case nodes.ProviderSSH:
		if m.store != nil {
			if n, ok := m.store.GetSSHNode(nk.ID); ok {
				if n.User == "" || n.User == "root" || n.EffectiveSudoEnabled() {
					return "/root"
				}
				return "/home/" + n.User
			}
		}
		return "/root"
	default:
		return "/root"
	}
}

func (m *Manager) sessionWorkDir(rawSession string) string {
	wd, _, _, _ := m.sessionNodePaths(rawSession)
	return wd
}

func (m *Manager) sessionNodePaths(rawSession string) (workDir, jasnaRoot, downloadDir, outputDir string) {
	if m.nodeReg != nil {
		wd, jr, dl, od := m.nodeReg.ResolveNodePathsFull(rawSession)
		if strings.TrimSpace(wd) != "" {
			return strings.TrimRight(strings.TrimSpace(wd), "/"),
				strings.TrimRight(strings.TrimSpace(jr), "/"),
				strings.TrimRight(strings.TrimSpace(dl), "/"),
				strings.TrimRight(strings.TrimSpace(od), "/")
		}
	}
	home := m.sessionNodeHome(rawSession)
	expand := func(p string) string {
		trimmed := strings.TrimRight(strings.TrimSpace(p), "/")
		if trimmed == "" || home == "" {
			return trimmed
		}
		return strings.TrimRight(config.ExpandUnixTilde(trimmed, home), "/")
	}
	if nk, err := nodes.ParseNodeKey(rawSession); err == nil && m.store != nil {
		switch nk.Provider {
		case nodes.ProviderLocal:
			jCfg := m.store.ResolveLocalNodeJasnaConfig()
			wd := expand(jCfg.WorkDir)
			if wd == "" {
				wd = expand(config.DefaultNonColabWorkDir)
			}
			return wd, expand(jCfg.JasnaRoot), expand(jCfg.DownloadDir), expand(jCfg.OutputDir)
		case nodes.ProviderSSH:
			jCfg := m.store.ResolveSSHNodeJasnaConfig(nk.ID)
			wd := expand(jCfg.WorkDir)
			if wd == "" {
				wd = expand(config.DefaultNonColabWorkDir)
			}
			return wd, expand(jCfg.JasnaRoot), expand(jCfg.DownloadDir), expand(jCfg.OutputDir)
		default:
			jCfg := m.sessionJasnaConfig(rawSession)
			return config.DefaultColabWorkDir, expand(jCfg.JasnaRoot), expand(jCfg.DownloadDir), expand(jCfg.OutputDir)
		}
	}
	return config.DefaultColabWorkDir, config.DefaultJasnaRoot, path.Join(config.DefaultColabWorkDir, config.DefaultDownloadSubdir), path.Join(config.DefaultColabWorkDir, config.DefaultOutputSubdir)
}

func (m *Manager) sessionNodeProxyEnv(rawSession string) (httpProxy, httpsProxy, noProxy string) {
	if m.store == nil {
		return "", "", ""
	}
	nk, err := nodes.ParseNodeKey(rawSession)
	if err != nil {
		return "", "", ""
	}
	switch nk.Provider {
	case nodes.ProviderLocal:
		ln := m.store.GetLocalNode()
		return strings.TrimSpace(ln.HTTPProxy), strings.TrimSpace(ln.HTTPSProxy), strings.TrimSpace(ln.NoProxy)
	case nodes.ProviderSSH:
		if n, ok := m.store.GetSSHNode(nk.ID); ok {
			return strings.TrimSpace(n.HTTPProxy), strings.TrimSpace(n.HTTPSProxy), strings.TrimSpace(n.NoProxy)
		}
	}
	return "", "", ""
}

// InvalidateAccount purges cached Jasna state for all sessions belonging to accountID.
func (m *Manager) InvalidateAccount(accountID string) {
	want := strings.ToLower(strings.TrimSpace(accountID))
	if want == "" {
		want = config.DefaultSystemAccountID
	}
	m.mu.Lock()
	var keys []string
	collect := func(k string) {
		if nk, err := nodes.ParseNodeKey(k); err == nil && nk.Provider != nodes.ProviderColab {
			return
		}
		if ref, err := colab.ParseSessionRef(k, config.DefaultSystemAccountID); err == nil && ref.AccountID == want {
			keys = append(keys, k)
		}
	}
	for k := range m.watchedSessions {
		collect(k)
	}
	for k := range m.overviewCache {
		collect(k)
	}
	for k := range m.downloadsCache {
		collect(k)
	}
	for k := range m.streamHubs {
		collect(k)
	}
	m.mu.Unlock()

	if ks := m.GetKeyStore(); ks != nil {
		for _, b := range ks.ListBindings() {
			collect(b.NodeKey)
		}
	}

	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		m.InvalidateSession(k)
	}
}

// purgeSessionCaches drops cached Jasna state and stops stream hubs for session without calling back into scheduler.
func (m *Manager) purgeSessionCaches(session string) {
	if m == nil {
		return
	}
	canon := canonicalSessionKey(session)

	m.mu.Lock()
	purge := func(key string) {
		if key == "" {
			return
		}
		delete(m.watchedSessions, key)
		delete(m.workerReady, key)
		delete(m.workerPath, key)
		delete(m.workerUpgradePending, key)
		delete(m.workerUpgradeMandatory, key)
		delete(m.workerManualHeld, key)
		delete(m.envCompatCache, key)
		delete(m.sysMetricsCompatCache, key)
		delete(m.preflightCache, key)
		delete(m.overviewCache, key)
		delete(m.downloadsCache, key)
		delete(m.pendingDeploys, key)
		delete(m.lastActivity, canonicalSessionKey(key))
		delete(m.sshWatchPaused, key)
		delete(m.downloadsSeeded, key)
		qPrefix := key + "|"
		for k := range m.rcloneQuotaCache {
			if strings.HasPrefix(k, qPrefix) {
				delete(m.rcloneQuotaCache, k)
			}
		}
		for k := range m.rcloneQuotaRetryAfter {
			if strings.HasPrefix(k, qPrefix) {
				delete(m.rcloneQuotaRetryAfter, k)
			}
		}
		for k := range m.pathQuotaCache {
			if strings.HasPrefix(k, qPrefix) {
				delete(m.pathQuotaCache, k)
			}
		}
		for k := range m.pathQuotaRetryAfter {
			if strings.HasPrefix(k, qPrefix) {
				delete(m.pathQuotaRetryAfter, k)
			}
		}
		prefix := key + ":"
		for k := range m.notifiedDownloads {
			if strings.HasPrefix(k, prefix) {
				delete(m.notifiedDownloads, k)
			}
		}
	}
	purge(session)
	if canon != "" && canon != session {
		purge(canon)
	}
	hub := m.streamHubs[session]
	delete(m.streamHubs, session)
	var canonHub *sessionStreamHub
	if canon != "" && canon != session {
		canonHub = m.streamHubs[canon]
		delete(m.streamHubs, canon)
	}
	m.mu.Unlock()

	if hub != nil {
		hub.stop()
	}
	if canonHub != nil && canonHub != hub {
		canonHub.stop()
	}
}

// InvalidateSession purges cached Jasna overview, downloads, worker readiness, watcher tracking, and released Colab key bindings.
func (m *Manager) InvalidateSession(session string) {
	m.purgeSessionCaches(session)
	m.CleanupReleasedColabKeyBindings(session)
	if m.scheduler != nil {
		m.scheduler.ForgetNodeOverview(session)
		m.scheduler.OnNodeOfflineConfirmed(session, isColabNodeKey(session))
	}
	m.maybeNotifyActivityChanged(session)
}

// RefreshOverview invalidates cached overview state for session and triggers an async refresh over SSE.
func (m *Manager) RefreshOverview(session string) {
	m.markOverviewStaleAndRefresh(session, nil)
}

func (m *Manager) markOverviewStaleAndRefresh(session string, optimisticTask *TaskStatus) {
	if optimisticTask == nil {
		m.markOverviewMutateAndRefresh(session, false, nil)
		return
	}
	m.markOverviewMutateAndRefresh(session, true, func(cloned *DeviceOverview) {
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
			maxConc = effectiveMaxConcurrent(m.sessionJasnaConfig(session))
		}
		recomputeOverviewTaskStats(cloned, maxConc)
	})
}

func (m *Manager) markOverviewEnvAndRefresh(session string, mutateEnv func(*EnvStatus)) {
	m.markOverviewMutateAndRefresh(session, false, func(cloned *DeviceOverview) {
		if mutateEnv != nil {
			mutateEnv(&cloned.Env)
		}
	})
}

func (m *Manager) markOverviewMutateAndRefresh(session string, notifyActivity bool, mutate func(*DeviceOverview)) {
	var broadcastOv *DeviceOverview
	m.mu.Lock()
	if m.overviewEpoch == nil {
		m.overviewEpoch = make(map[string]uint64)
	}
	m.overviewEpoch[session]++
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		ce.fetchedAt = time.Time{}
		if mutate != nil {
			cloned := cloneOverview(ce.data)
			mutate(cloned)
			ce.data = cloned
			broadcastOv = cloneOverview(cloned)
		}
		m.overviewCache[session] = ce
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if hub != nil {
		if broadcastOv != nil {
			hub.broadcast(SessionStreamEvent{Type: "overview", Overview: broadcastOv})
		}
		hub.nudge()
	}
	if notifyActivity {
		m.maybeNotifyActivityChanged(session)
	}
	if broadcastOv != nil && m.scheduler != nil {
		m.scheduler.SyncNodeOverview(session, broadcastOv)
	}

	if m.requireOnlineSession(session) == nil {
		m.refreshOverviewAsync(session)
	}
}

func (m *Manager) collectOnlineSessionKeysWithHealth() (online []string, unreadableColabAccounts map[string]bool) {
	if m.store == nil {
		return nil, nil
	}
	if m.store.GetLocalNode().Enabled && runtime.GOOS == "linux" {
		online = append(online, config.LocalNodeKey)
	}
	for _, n := range m.store.EnabledSSHNodes() {
		online = append(online, nodes.FormatSSHNodeKey(n.ID))
	}
	if m.store.IsColabEnabled() {
		for _, acc := range m.store.EnabledAccounts() {
			sessPath := m.store.ResolveAccountSessionFilePath(acc.ID)
			names, err := colab.ListLocalSessionNamesStrict(sessPath)
			if err != nil {
				if unreadableColabAccounts == nil {
					unreadableColabAccounts = make(map[string]bool)
				}
				unreadableColabAccounts[strings.ToLower(strings.TrimSpace(acc.ID))] = true
				continue
			}
			for _, rawName := range names {
				online = append(online, colab.FormatSessionRef(acc.ID, rawName))
			}
		}
	}
	return online, unreadableColabAccounts
}

func (m *Manager) collectOnlineSessionKeys() []string {
	online, _ := m.collectOnlineSessionKeysWithHealth()
	return online
}

func collectOfflineColabKeys[V any](src map[string]V, isOnlineKey func(string) bool, dst map[string]struct{}) {
	for k := range src {
		if !isOnlineKey(k) && isColabNodeKey(k) {
			dst[k] = struct{}{}
		}
	}
}

func pruneOfflineKeys[V any](src map[string]V, canPrune func(string) bool, markVanished func(string)) {
	for k := range src {
		if canPrune(k) {
			delete(src, k)
			markVanished(k)
		}
	}
}

func (m *Manager) pollOnlineSessions() {
	if m.store == nil {
		return
	}
	online, unreadableColabAccounts := m.collectOnlineSessionKeysWithHealth()
	onlineSet := make(map[string]struct{}, len(online))
	onlineCanonSet := make(map[string]struct{}, len(online))
	for _, s := range online {
		onlineSet[s] = struct{}{}
		if c := canonicalSessionKey(s); c != "" {
			onlineCanonSet[c] = struct{}{}
		}
	}
	isOnlineKey := func(k string) bool {
		if _, ok := onlineSet[k]; ok {
			return true
		}
		if c := canonicalSessionKey(k); c != "" {
			_, ok := onlineCanonSet[c]
			return ok
		}
		return false
	}
	shouldSkipVanishedColab := func(sessionKey string) bool {
		if !isColabNodeKey(sessionKey) {
			return false
		}
		if m.store != nil {
			if ref, err := m.parseSessionRef(sessionKey); err == nil {
				if _, exists := m.store.GetAccount(ref.AccountID); !exists {
					return false
				}
			}
		}
		if len(unreadableColabAccounts) > 0 {
			if ref, err := m.parseSessionRef(sessionKey); err == nil {
				if unreadableColabAccounts[strings.ToLower(strings.TrimSpace(ref.AccountID))] {
					return true
				}
			}
		}
		if m.nodeReg != nil && !m.nodeReg.CanTrustColabRemovalForNode(sessionKey) {
			return true
		}
		return false
	}

	// Collect candidate offline Colab keys under m.mu, then evaluate trust checks
	// outside m.mu so external callbacks (e.g. nodeReg -> colabSvc) never re-enter m.mu.
	candidateVanishedColab := make(map[string]struct{})
	persistedOfflineColabKeys := make(map[string]struct{})
	m.mu.Lock()
	collectOfflineColabKeys(m.streamHubs, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.watchedSessions, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.workerReady, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.workerPath, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.workerUpgradePending, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.workerUpgradeMandatory, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.workerManualHeld, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.envCompatCache, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.sysMetricsCompatCache, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.preflightCache, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.overviewCache, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.downloadsCache, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.pendingDeploys, isOnlineKey, candidateVanishedColab)
	collectOfflineColabKeys(m.lastActivity, isOnlineKey, candidateVanishedColab)
	m.mu.Unlock()

	if ks := m.GetKeyStore(); ks != nil {
		for _, b := range ks.ListBindings() {
			if !isOnlineKey(b.NodeKey) && isColabNodeKey(b.NodeKey) {
				candidateVanishedColab[b.NodeKey] = struct{}{}
				persistedOfflineColabKeys[b.NodeKey] = struct{}{}
			}
		}
	}
	for _, devMap := range m.snapshotKeyInFlightDevices() {
		for dev := range devMap {
			if !isOnlineKey(dev) && isColabNodeKey(dev) {
				candidateVanishedColab[dev] = struct{}{}
				persistedOfflineColabKeys[dev] = struct{}{}
			}
		}
	}
	if m.scheduler != nil {
		rtSnap := m.scheduler.snapshotKeyRuntimeState()
		for bk := range rtSnap.keyNodeCooldown {
			if _, nk, ok := strings.Cut(bk, "|"); ok && !isOnlineKey(nk) && isColabNodeKey(nk) {
				candidateVanishedColab[nk] = struct{}{}
				persistedOfflineColabKeys[nk] = struct{}{}
			}
		}
	}

	trustedColabRemoval := make(map[string]bool, len(candidateVanishedColab))
	for s := range candidateVanishedColab {
		trustedColabRemoval[s] = !shouldSkipVanishedColab(s)
	}
	canPruneKey := func(s string) bool {
		if isOnlineKey(s) {
			return false
		}
		if isColabNodeKey(s) {
			return trustedColabRemoval[s]
		}
		return true
	}

	now := time.Now()
	var refreshOverviews []string
	var refreshDownloads []string
	var ensureWatch []string
	var staleHubs []*sessionStreamHub
	vanishedSet := make(map[string]struct{})
	markVanished := func(s string) {
		if strings.TrimSpace(s) != "" {
			vanishedSet[s] = struct{}{}
		}
	}

	m.mu.Lock()
	for s, hub := range m.streamHubs {
		if canPruneKey(s) {
			if hub != nil {
				staleHubs = append(staleHubs, hub)
			}
			delete(m.streamHubs, s)
			markVanished(s)
		}
	}
	pruneOfflineKeys(m.watchedSessions, canPruneKey, markVanished)
	pruneOfflineKeys(m.workerReady, canPruneKey, markVanished)
	pruneOfflineKeys(m.workerPath, canPruneKey, markVanished)
	pruneOfflineKeys(m.workerUpgradePending, canPruneKey, markVanished)
	pruneOfflineKeys(m.workerUpgradeMandatory, canPruneKey, markVanished)
	pruneOfflineKeys(m.workerManualHeld, canPruneKey, markVanished)
	pruneOfflineKeys(m.envCompatCache, canPruneKey, markVanished)
	pruneOfflineKeys(m.sysMetricsCompatCache, canPruneKey, markVanished)
	pruneOfflineKeys(m.preflightCache, canPruneKey, markVanished)
	pruneOfflineKeys(m.overviewCache, canPruneKey, markVanished)
	pruneOfflineKeys(m.downloadsCache, canPruneKey, markVanished)
	pruneOfflineKeys(m.pendingDeploys, canPruneKey, markVanished)
	pruneOfflineKeys(m.lastActivity, canPruneKey, markVanished)
	for s := range vanishedSet {
		delete(m.sshWatchPaused, s)
		delete(m.downloadsSeeded, s)
		prefix := s + ":"
		for k := range m.notifiedDownloads {
			if strings.HasPrefix(k, prefix) {
				delete(m.notifiedDownloads, k)
			}
		}
	}

	for _, sess := range online {
		hub := m.streamHubs[sess]
		streamHealthy := hub != nil && hub.isStreamingHealthy()
		unrestricted := isUnrestrictedNodeKey(sess)
		if unrestricted && m.canStreamSSHFor(sess) {
			ensureWatch = append(ensureWatch, sess)
		}

		_, watched := m.watchedSessions[sess]
		ce, hasOv := m.overviewCache[sess]
		pd := m.pendingDeploys[sess]
		deploying := (hasOv && ce.data != nil && ((ce.data.Deploy != nil && ce.data.Deploy.Stage == "deploying") || ce.data.Env.InstallLocked)) ||
			(pd != nil && pd.Stage == "queued")
		ovActive := watched ||
			deploying ||
			(hasOv && ce.data != nil && (ce.data.ActiveTask != nil || ce.data.WaitingTaskCount > 0)) ||
			m.computeSessionActivityLocked(sess).Busy
		ovInterval := 25 * time.Second
		if deploying {
			ovInterval = 3 * time.Second
		} else if ovActive {
			ovInterval = 6 * time.Second
		}
		if !streamHealthy && (!hasOv || now.Sub(ce.fetchedAt) >= ovInterval) {
			// Skip extra cold probe on the very tick we launch a persistent stream for an unrestricted node.
			if !(unrestricted && hub == nil && m.canStreamSSHFor(sess)) {
				refreshOverviews = append(refreshOverviews, sess)
			}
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
		if !streamHealthy && (!hasDl || now.Sub(de.fetchedAt) >= dlInterval) {
			if !(unrestricted && hub == nil && m.canStreamSSHFor(sess)) {
				refreshDownloads = append(refreshDownloads, sess)
			}
		}
	}
	m.mu.Unlock()

	for s := range persistedOfflineColabKeys {
		if canPruneKey(s) {
			markVanished(s)
		}
	}

	for _, hub := range staleHubs {
		hub.stop()
	}
	if len(vanishedSet) > 0 {
		vanishedList := make([]string, 0, len(vanishedSet))
		for s := range vanishedSet {
			vanishedList = append(vanishedList, s)
		}
		sort.Strings(vanishedList)
		for _, s := range vanishedList {
			m.CleanupReleasedColabKeyBindings(s)
			if m.scheduler != nil {
				m.scheduler.ForgetNodeOverview(s)
				m.scheduler.OnNodeOfflineConfirmed(s, isColabNodeKey(s))
			}
			m.maybeNotifyActivityChanged(s)
		}
	}
	for _, sess := range ensureWatch {
		m.EnsurePersistentWatch(sess)
	}
	for _, sess := range refreshOverviews {
		m.refreshOverviewAsync(sess)
	}
	for _, sess := range refreshDownloads {
		m.refreshDownloadsAsync(sess)
	}
}

// EnsurePersistentWatch ensures an always-on watch stream hub is running for enabled local/SSH nodes.
func (m *Manager) EnsurePersistentWatch(session string) {
	if !isUnrestrictedNodeKey(session) {
		return
	}
	if !m.canStreamSSHFor(session) || m.requireOnlineSession(session) != nil {
		return
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	hub := m.streamHubs[session]
	if hub == nil || hub.isStopped() {
		hub = newSessionStreamHub(m, session, true)
		m.streamHubs[session] = hub
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	if !hub.isStreamingHealthy() {
		hub.nudge()
	}
}

// IsStreamHealthy reports whether session currently has an active, frame-delivering watch stream.
func (m *Manager) IsStreamHealthy(session string) bool {
	m.mu.Lock()
	hub := m.streamHubs[session]
	m.mu.Unlock()
	return hub != nil && hub.isStreamingHealthy()
}

// FreshOverviewSnapshot returns a cloned cached overview when it was fetched within maxAge.
func (m *Manager) FreshOverviewSnapshot(session string, maxAge time.Duration) (*DeviceOverview, bool) {
	m.mu.Lock()
	ce, ok := m.overviewCache[session]
	m.mu.Unlock()
	if !ok || ce.data == nil {
		return nil, false
	}
	if maxAge > 0 && time.Since(ce.fetchedAt) > maxAge {
		return nil, false
	}
	return cloneOverview(ce.data), true
}

func (m *Manager) syncProbeCacheFromOverview(session string, ov *DeviceOverview) {
	if m.nodeReg == nil || ov == nil || !isUnrestrictedNodeKey(session) {
		return
	}
	gpus := ov.GPUs
	if len(gpus) == 0 && ov.GPU != nil {
		gpus = []GPUStatus{*ov.GPU}
	}
	names := make([]string, 0, len(gpus))
	driverVer := ""
	for _, g := range gpus {
		if name := strings.TrimSpace(g.Name); name != "" {
			names = append(names, name)
		}
		if driverVer == "" && strings.TrimSpace(g.DriverVersion) != "" {
			driverVer = strings.TrimSpace(g.DriverVersion)
		}
	}
	m.nodeReg.MergeLiveProbe(session, nodes.ProbeSummary{
		Online:      true,
		OSInfo:      strings.TrimSpace(ov.Env.OSPrettyName),
		Arch:        strings.TrimSpace(ov.Env.Arch),
		GPUNames:    names,
		GPUCount:    len(names),
		DriverVer:   driverVer,
		ProbedAtSec: time.Now().Unix(),
	})
}

func (m *Manager) requireOnlineSession(session string) error {
	if nk, err := nodes.ParseNodeKey(session); err == nil {
		switch nk.Provider {
		case nodes.ProviderLocal:
			if runtime.GOOS != "linux" {
				return errors.New("当前服务端非 Linux 宿主机，本机算力节点不可用")
			}
			if m.store == nil || !m.store.GetLocalNode().Enabled {
				return errors.New("本机算力节点未启用")
			}
			return nil
		case nodes.ProviderSSH:
			if m.store == nil {
				return errors.New("配置存储未初始化")
			}
			node, ok := m.store.GetSSHNode(nk.ID)
			if !ok {
				return fmt.Errorf("SSH 节点 %q 不存在", nk.Raw)
			}
			if !node.Enabled {
				return fmt.Errorf("SSH 节点 %q 已禁用", nk.Raw)
			}
			return nil
		}
	}
	ref, err := m.parseSessionRef(session)
	if err != nil {
		return errors.New("无效的设备会话名称")
	}
	if m.store == nil || !colab.HasLocalSession(m.store.ResolveAccountSessionFilePath(ref.AccountID), ref.SessionName) {
		return fmt.Errorf("设备 %q 不存在或已离线，请先在“设备管理”中手动创建并保持在线（禁止自动创建设备）", ref.StorageKey())
	}
	return nil
}

func randomHex(bytesLen int) string {
	b := make([]byte, bytesLen)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Deploy deploys the native colab-worker binary to the VM and starts background Jasna + rclone installation inside tmux.
func (m *Manager) Deploy(ctx context.Context, session string, req DeployRequest) (*DeployStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	ver := strings.TrimSpace(req.Version)
	if ver != "" && !reVersionTag.MatchString(ver) {
		return nil, errors.New("版本号必须符合 vX.Y.Z 格式，例如 v0.12.3")
	}
	stageMode := strings.ToLower(strings.TrimSpace(req.Stage))
	switch stageMode {
	case "", "all", "resume", "runtime", "rclone", "weights":
	default:
		return nil, fmt.Errorf("不支持的部署阶段 %q（仅支持 all, resume, runtime, rclone, weights）", req.Stage)
	}

	cfg := m.sessionJasnaConfig(session)
	if ver == "" && cfg.ReleaseVersion != "" && reVersionTag.MatchString(cfg.ReleaseVersion) {
		ver = cfg.ReleaseVersion
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = strings.TrimSpace(cfg.DefaultModel)
	}
	if model == "" {
		model = "ltx-undistilled"
	}
	ltxFast := cfg.LTXFast
	if req.LTXFast != nil {
		ltxFast = *req.LTXFast
	}
	vaeEnc := strings.TrimSpace(req.LTXVAEEncoder)
	if vaeEnc == "" {
		vaeEnc = cfg.LTXVAEEncoder
	}
	vaeDec := strings.TrimSpace(req.LTXVAEDecoder)
	if vaeDec == "" {
		vaeDec = cfg.LTXVAEDecoder
	}
	workDir, nodeJasnaRoot, downloadDir, outputDir := m.sessionNodePaths(session)
	if strings.TrimSpace(nodeJasnaRoot) == "" {
		nodeJasnaRoot = cfg.JasnaRoot
	}
	home := m.sessionNodeHome(session)
	expandNode := func(p string) string {
		trimmed := strings.TrimRight(strings.TrimSpace(p), "/")
		if trimmed == "" || home == "" {
			return trimmed
		}
		return strings.TrimRight(config.ExpandUnixTilde(trimmed, home), "/")
	}
	localCopyDir := expandNode(config.ResolveUnderWorkDir(cfg.LocalCopyDir, workDir, config.DefaultArchiveSubdir))
	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)

	payload := map[string]any{
		"jasna_root":       nodeJasnaRoot,
		"work_dir":         workDir,
		"download_dir":     downloadDir,
		"output_dir":       outputDir,
		"local_copy_dir":   localCopyDir,
		"drive_mount_dir":  strings.TrimSpace(cfg.DriveMountDir),
		"version":          ver,
		"update":           req.Update,
		"stage":            stageMode,
		"model":            model,
		"ltx_fast":         ltxFast,
		"ltx_vae_encoder":  vaeEnc,
		"ltx_vae_decoder":  vaeDec,
		"upload_mode":      cfg.UploadMode,
		"drive_dest":       cfg.DriveDest,
		"rclone_config":    strings.TrimSpace(req.RcloneConfig),
		"drive_chunk_size": cfg.DriveChunkSize,
		"drive_transfers":  cfg.DriveTransfers,
		"http_proxy":       httpProxy,
		"https_proxy":      httpsProxy,
		"no_proxy":         noProxy,
	}
	if req.DownloadWeights != nil {
		payload["download_weights"] = *req.DownloadWeights
	}
	if wm := strings.TrimSpace(req.WeightDownloadMethod); wm != "" {
		payload["weight_download_method"] = wm
	}

	res, err := m.execWorker(ctx, session, []string{"deploy-start"}, payload, 45)
	if err != nil {
		return nil, err
	}
	if strings.Contains(res.Stdout, "__ALREADY_RUNNING__") {
		return nil, errors.New("当前设备已有部署任务正在运行，请查看部署日志或连接终端观察进度")
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, deployUpToDateSentinel); idx >= 0 {
			var upToDateStatus DeployStatus
			payloadStr := strings.TrimSpace(line[idx+len(deployUpToDateSentinel):])
			if err := json.Unmarshal([]byte(payloadStr), &upToDateStatus); err == nil {
				if upToDateStatus.Stage == "" {
					upToDateStatus.Stage = "succeeded"
				}
				if upToDateStatus.TmuxSession == "" {
					upToDateStatus.TmuxSession = deployTmuxName
				}
				if upToDateStatus.TabID == "" {
					upToDateStatus.TabID = deployTabID
				}
				upToDateStatus.TmuxAlive = false
				if upToDateStatus.Progress == 0 {
					upToDateStatus.Progress = 100
				}
				m.mu.Lock()
				delete(m.envCompatCache, session)
				delete(m.pendingDeploys, session)
				delete(m.preflightCache, session)
				m.mu.Unlock()
				m.markOverviewStaleAndRefresh(session, nil)
				return &upToDateStatus, nil
			}
		}
	}
	if !strings.Contains(res.Stdout, "__DEPLOY_LAUNCHED__") {
		return nil, errors.New("启动远端 Jasna 部署任务失败，未收到成功确认")
	}

	initialStep := "准备部署环境"
	switch stageMode {
	case "weights":
		initialStep = "准备预下载 LTX 模型权重"
	case "rclone":
		initialStep = "准备配置远程上传组件 (rclone)"
	case "runtime":
		initialStep = "准备安装/检查 Jasna 运行时"
	case "resume":
		initialStep = "从失败阶段继续部署"
	}
	initialStatus := DeployStatus{
		Stage:       "deploying",
		Step:        initialStep,
		TmuxSession: deployTmuxName,
		TabID:       deployTabID,
		TmuxAlive:   true,
		StartedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	m.mu.Lock()
	delete(m.envCompatCache, session)
	delete(m.pendingDeploys, session)
	delete(m.preflightCache, session)
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		cloned := cloneOverview(ce.data)
		deployCopy := initialStatus
		cloned.Deploy = &deployCopy
		ce.data = cloned
		ce.fetchedAt = time.Time{}
		m.overviewCache[session] = ce
	}
	m.mu.Unlock()
	m.maybeNotifyActivityChanged(session)
	m.watchSession(session)
	m.markOverviewStaleAndRefresh(session, nil)
	return &initialStatus, nil
}

// ActivateOnline activates Jasna online on the remote VM directly via colab-worker without writing activation secrets to disk.
func (m *Manager) ActivateOnline(ctx context.Context, session, overrideCode string) (string, error) {
	res, err := m.ActivateOnlineWithOptions(ctx, session, ActivateNodeRequest{
		LicenseCode: overrideCode,
	})
	if err != nil {
		if res != nil && res.Output != "" {
			return res.Output, err
		}
		return "", err
	}
	return res.Output, nil
}

// TestUploadRequest specifies optional overrides when testing upload/archive readiness.
type TestUploadRequest struct {
	UploadMode    string `json:"upload_mode,omitempty"`
	DriveDest     string `json:"drive_dest,omitempty"`
	DriveMountDir string `json:"drive_mount_dir,omitempty"`
	LocalCopyDir  string `json:"local_copy_dir,omitempty"`
	RcloneConfig  string `json:"rclone_config,omitempty"`
}

// TestUpload checks upload/archive readiness (none, local_dir, rclone, or mounted Google Drive).
func (m *Manager) TestUpload(ctx context.Context, session string, override *TestUploadRequest) (bool, string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return false, "", err
	}
	cfg := m.sessionJasnaConfig(session)
	uploadMode := strings.ToLower(strings.TrimSpace(cfg.UploadMode))
	driveDest := cfg.DriveDest
	driveMountDir := cfg.DriveMountDir
	localCopyDir := cfg.LocalCopyDir
	rcloneConfig := cfg.RcloneConfig
	if override != nil {
		if v := strings.ToLower(strings.TrimSpace(override.UploadMode)); v != "" {
			uploadMode = v
		}
		if v := strings.TrimSpace(override.DriveDest); v != "" {
			driveDest = v
		}
		if v := strings.TrimSpace(override.DriveMountDir); v != "" {
			driveMountDir = v
		}
		if v := strings.TrimSpace(override.LocalCopyDir); v != "" {
			localCopyDir = v
		}
		if strings.TrimSpace(override.RcloneConfig) != "" {
			rcloneConfig = override.RcloneConfig
		}
	}
	switch uploadMode {
	case "none", "local_dir", "drive_mount", "rclone":
	default:
		uploadMode = "rclone"
	}
	if nk, err := nodes.ParseNodeKey(session); err == nil && (nk.Provider == nodes.ProviderSSH || nk.Provider == nodes.ProviderLocal) {
		if uploadMode == "drive_mount" {
			return false, "", errors.New("SSH 和本机节点仅支持 rclone，不支持 /content/drive 挂载盘")
		}
		driveMountDir = ""
	}

	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	payload := map[string]string{
		"jasna_root":      cfg.JasnaRoot,
		"upload_mode":     uploadMode,
		"drive_dest":      driveDest,
		"drive_mount_dir": driveMountDir,
		"local_copy_dir":  localCopyDir,
		"rclone_config":   rcloneConfig,
	}
	if v := strings.TrimSpace(httpProxy); v != "" {
		payload["http_proxy"] = v
	}
	if v := strings.TrimSpace(httpsProxy); v != "" {
		payload["https_proxy"] = v
	}
	if v := strings.TrimSpace(noProxy); v != "" {
		payload["no_proxy"] = v
	}
	res, err := m.execWorker(ctx, session, []string{"test-upload"}, payload, 90)
	if err != nil {
		return false, "", err
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") {
			if jErr := json.Unmarshal([]byte(line), &resp); jErr == nil {
				// Refresh overview cache whenever rclone.conf was synced or upload check completed
				// so Drive readiness badges (rclone_configured / drive_mounted) reflect live VM state immediately.
				if resp.OK && uploadMode == "rclone" {
					m.invalidateRcloneQuotaCacheLockedSafe(session)
					m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
						env.RcloneInstalled = true
						env.RcloneConfigured = true
					})
				} else if resp.OK && uploadMode == "drive_mount" {
					m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
						env.DriveMounted = true
					})
				} else {
					m.markOverviewStaleAndRefresh(session, nil)
				}
				return resp.OK, resp.Message, nil
			}
		}
	}
	return false, "上传通道测试未收到有效响应", nil
}

func (m *Manager) invalidateRcloneQuotaCacheLockedSafe(session string) {
	if m == nil {
		return
	}
	canon := rcloneQuotaCacheSessionKey(session)
	m.mu.Lock()
	for k := range m.rcloneQuotaCache {
		if (session != "" && strings.HasPrefix(k, session+"|")) || (canon != "" && strings.HasPrefix(k, canon+"|")) {
			delete(m.rcloneQuotaCache, k)
		}
	}
	for k := range m.rcloneQuotaRetryAfter {
		if (session != "" && strings.HasPrefix(k, session+"|")) || (canon != "" && strings.HasPrefix(k, canon+"|")) {
			delete(m.rcloneQuotaRetryAfter, k)
		}
	}
	for k := range m.pathQuotaCache {
		if (session != "" && strings.HasPrefix(k, session+"|")) || (canon != "" && strings.HasPrefix(k, canon+"|")) {
			delete(m.pathQuotaCache, k)
		}
	}
	for k := range m.pathQuotaRetryAfter {
		if (session != "" && strings.HasPrefix(k, session+"|")) || (canon != "" && strings.HasPrefix(k, canon+"|")) {
			delete(m.pathQuotaRetryAfter, k)
		}
	}
	m.mu.Unlock()
}

// InvalidateRcloneQuota drops cached rclone quota and retry backoff for session.
func (m *Manager) InvalidateRcloneQuota(session string) {
	m.invalidateRcloneQuotaCacheLockedSafe(session)
}

// InvalidateAllRcloneQuotaCache drops all cached rclone quota entries and backoff timers across all sessions.
func (m *Manager) InvalidateAllRcloneQuotaCache() {
	if m == nil {
		return
	}
	m.mu.Lock()
	clear(m.rcloneQuotaCache)
	clear(m.rcloneQuotaRetryAfter)
	clear(m.pathQuotaCache)
	clear(m.pathQuotaRetryAfter)
	m.mu.Unlock()
}

// NotifyQuotaUpdated asks the task-pool scheduler to push an updated snapshot containing newly cached quota.
func (m *Manager) NotifyQuotaUpdated() {
	if m != nil && m.scheduler != nil {
		m.scheduler.NotifyQuotaUpdated()
	}
}

func extractRcloneRemotesFromINI(raw string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(ln)
		if len(s) < 3 || !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
			continue
		}
		name := strings.TrimSpace(s[1 : len(s)-1])
		if name == "" || strings.ContainsAny(name, " \t:/\\[]") {
			continue
		}
		rem := name + ":"
		if !reRcloneRemoteName.MatchString(rem) {
			continue
		}
		if _, dup := seen[rem]; dup {
			continue
		}
		seen[rem] = struct{}{}
		out = append(out, rem)
	}
	return out
}

func remoteInList(remote string, remotes []string) bool {
	if remote == "" || len(remotes) == 0 {
		return false
	}
	for _, r := range remotes {
		if strings.EqualFold(r, remote) {
			return true
		}
	}
	return false
}

func resolveEffectiveRcloneDest(fallbackDest string, remotes []string) string {
	fb := strings.TrimSpace(fallbackDest)
	if len(remotes) == 0 {
		return fb
	}
	if idx := strings.IndexByte(fb, ':'); idx > 0 {
		fbRemote := fb[:idx+1]
		if remoteInList(fbRemote, remotes) {
			return fb
		}
		return remotes[0]
	}
	return remotes[0]
}

func normalizeRcloneRemoteSpec(rawRemote, fallbackDest string, remotes []string) (string, error) {
	r := strings.TrimSpace(rawRemote)
	if r == "" {
		eff := resolveEffectiveRcloneDest(fallbackDest, remotes)
		if idx := strings.IndexByte(eff, ':'); idx > 0 {
			r = eff[:idx+1]
		}
	}
	if r == "" && len(remotes) > 0 {
		r = remotes[0]
	}
	if r == "" {
		r = "gdrive:"
	}
	if idx := strings.IndexByte(r, ':'); idx > 0 {
		r = r[:idx+1]
	} else {
		r += ":"
	}
	if !reRcloneRemoteName.MatchString(r) {
		return "", fmt.Errorf("无效的 rclone 远端名称: %q", r)
	}
	return r, nil
}

func normalizeRcloneBrowsePath(rawPath, fallbackDest string, remotes []string) (remote, cleanPath string, err error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		p = strings.TrimSpace(fallbackDest)
	}
	if p == "" {
		remote, err = normalizeRcloneRemoteSpec("", "", remotes)
		if err != nil {
			return "", "", err
		}
		return remote, remote, nil
	}
	colonIdx := strings.IndexByte(p, ':')
	if colonIdx <= 0 {
		return "", "", errors.New("rclone 路径必须包含远端名称前缀（如 gdrive:Jasna/output）")
	}
	remote = p[:colonIdx+1]
	if !reRcloneRemoteName.MatchString(remote) {
		return "", "", fmt.Errorf("无效的 rclone 远端名称: %q", remote)
	}
	rawSub := strings.ReplaceAll(p[colonIdx+1:], "\\", "/")
	rawSub = strings.Trim(rawSub, "/")
	var parts []string
	if rawSub != "" {
		for _, seg := range strings.Split(rawSub, "/") {
			if seg == "" {
				continue
			}
			if seg == "." || seg == ".." {
				return "", "", errors.New("rclone 路径不允许包含 . 或 ..")
			}
			parts = append(parts, seg)
		}
	}
	if len(parts) == 0 {
		return remote, remote, nil
	}
	return remote, remote + strings.Join(parts, "/"), nil
}

func formatRcloneWorkerErr(res colab.RunResult, err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "unknown subcommand") || strings.Contains(res.Stderr, "unknown subcommand") {
		return errors.New("当前节点 Worker 版本较旧，暂不支持云盘浏览与空间查询，请先点击「升级 Worker」更新后再试")
	}
	return err
}

func cloneRcloneQuota(q *RcloneQuota) *RcloneQuota {
	if q == nil {
		return nil
	}
	cp := *q
	return &cp
}

func rcloneQuotaCacheSessionKey(session string) string {
	trimmed := strings.TrimSpace(session)
	if trimmed == "" {
		return ""
	}
	if canon := canonicalSessionKey(trimmed); canon != "" {
		return canon
	}
	return trimmed
}

func rcloneQuotaEqual(a, b *RcloneQuota) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Remote == b.Remote &&
		a.TotalBytes == b.TotalBytes &&
		a.UsedBytes == b.UsedBytes &&
		a.FreeBytes == b.FreeBytes &&
		a.TrashedBytes == b.TrashedBytes &&
		a.HasQuota == b.HasQuota
}

func (m *Manager) notifyRcloneQuotaUpdated(session string) {
	if m == nil {
		return
	}
	if m.scheduler != nil {
		m.scheduler.NotifyQuotaUpdated()
	}
	m.mu.Lock()
	hook := m.rcloneQuotaHook
	m.mu.Unlock()
	if hook != nil {
		hook(session)
	}
}

func (m *Manager) sessionRcloneRemotes(session string, cfg config.JasnaConfig, ov *DeviceOverview) []string {
	if ov == nil && m != nil {
		ov = m.cachedOverviewClone(session)
	}
	var out []string
	seen := make(map[string]struct{})
	add := func(list []string) {
		for _, item := range list {
			name := strings.TrimSpace(item)
			if name == "" {
				continue
			}
			if !strings.HasSuffix(name, ":") {
				name += ":"
			}
			if !reRcloneRemoteName.MatchString(name) {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			out = append(out, name)
		}
	}
	if ov != nil {
		add(ov.Env.RcloneRemotes)
	}
	add(extractRcloneRemotesFromINI(cfg.RcloneConfig))
	return out
}

func (m *Manager) cachedRcloneQuotaLocked(session string) *RcloneQuota {
	if len(m.rcloneQuotaCache) == 0 {
		return nil
	}
	canon := rcloneQuotaCacheSessionKey(session)
	if canon == "" {
		return nil
	}
	cfg := m.sessionJasnaConfig(session)
	var ov *DeviceOverview
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		ov = ce.data
	}
	var remotes []string
	if ov != nil && len(ov.Env.RcloneRemotes) > 0 {
		remotes = ov.Env.RcloneRemotes
	} else {
		remotes = extractRcloneRemotesFromINI(cfg.RcloneConfig)
	}
	prefRemote, _ := normalizeRcloneRemoteSpec("", cfg.DriveDest, remotes)
	if prefRemote != "" {
		if ce, ok := m.rcloneQuotaCache[canon+"|"+prefRemote]; ok && ce.data != nil && ce.data.HasQuota && time.Since(ce.fetchedAt) < rcloneQuotaStaleDisplayTTL {
			return cloneRcloneQuota(ce.data)
		}
	}
	prefix := canon + "|"
	var best *rcloneQuotaCacheEntry
	for k, ce := range m.rcloneQuotaCache {
		if !strings.HasPrefix(k, prefix) || ce.data == nil || !ce.data.HasQuota {
			continue
		}
		if time.Since(ce.fetchedAt) >= rcloneQuotaStaleDisplayTTL {
			continue
		}
		if best == nil || ce.fetchedAt.After(best.fetchedAt) {
			copyEntry := ce
			best = &copyEntry
		}
	}
	if best == nil {
		return nil
	}
	return cloneRcloneQuota(best.data)
}

// IsRcloneConfiguredForSession reports whether rclone appears configured on session (without blocking on SSH).
func (m *Manager) IsRcloneConfiguredForSession(session string) bool {
	if m == nil {
		return false
	}
	cfg := m.sessionJasnaConfig(session)
	ov := m.cachedOverviewClone(session)
	return m.isRcloneConfiguredWithOverview(session, cfg.RcloneConfig, ov)
}

// CachedRcloneQuota returns a cached RcloneQuota for session when rclone is configured, or nil if absent/expired.
func (m *Manager) CachedRcloneQuota(session string) *RcloneQuota {
	if !m.IsRcloneConfiguredForSession(session) {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cachedRcloneQuotaLocked(session)
}

// WarmRcloneQuotaAsync triggers a deduplicated background `rclone about` probe if rclone is configured and cache is stale.
func (m *Manager) WarmRcloneQuotaAsync(session string) {
	m.WarmRcloneQuotaAsyncWithForce(session, false)
}

// WarmRcloneQuotaAsyncWithForce triggers a deduplicated background `rclone about` probe (bypassing fresh TTL when force is true).
func (m *Manager) WarmRcloneQuotaAsyncWithForce(session string, force bool) {
	if !m.IsRcloneConfiguredForSession(session) {
		return
	}
	canon := rcloneQuotaCacheSessionKey(session)
	if canon == "" {
		return
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)
	remote, err := normalizeRcloneRemoteSpec("", cfg.DriveDest, remotes)
	if err != nil {
		return
	}
	cacheKey := canon + "|" + remote

	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	if m.rcloneQuotaInflight[cacheKey] {
		m.mu.Unlock()
		return
	}
	if !force {
		if ce, ok := m.rcloneQuotaCache[cacheKey]; ok && ce.data != nil && time.Since(ce.fetchedAt) < rcloneQuotaFreshTTL {
			m.mu.Unlock()
			return
		}
		if retryAt, ok := m.rcloneQuotaRetryAfter[cacheKey]; ok && time.Now().Before(retryAt) {
			m.mu.Unlock()
			return
		}
	}
	if m.rcloneQuotaInflight == nil {
		m.rcloneQuotaInflight = make(map[string]bool)
	}
	m.rcloneQuotaInflight[cacheKey] = true
	m.bgWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.bgWG.Done()
		defer func() {
			m.mu.Lock()
			delete(m.rcloneQuotaInflight, cacheKey)
			m.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(m.bgCtx, 25*time.Second)
		defer cancel()
		q, err := m.GetRcloneAbout(ctx, session, remote, force)
		if err != nil || q == nil || !q.HasQuota {
			m.mu.Lock()
			if m.rcloneQuotaRetryAfter == nil {
				m.rcloneQuotaRetryAfter = make(map[string]time.Time)
			}
			m.rcloneQuotaRetryAfter[cacheKey] = time.Now().Add(rcloneQuotaErrorBackoff)
			m.mu.Unlock()
		}
	}()
}

func (m *Manager) buildRcloneBasePayload(session string, cfg config.JasnaConfig) map[string]string {
	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	payload := map[string]string{
		"jasna_root":    cfg.JasnaRoot,
		"rclone_config": "",
	}
	if v := strings.TrimSpace(httpProxy); v != "" {
		payload["http_proxy"] = v
	}
	if v := strings.TrimSpace(httpsProxy); v != "" {
		payload["https_proxy"] = v
	}
	if v := strings.TrimSpace(noProxy); v != "" {
		payload["no_proxy"] = v
	}
	return payload
}

// SyncNodeRcloneConfig pushes a one-shot rclone.conf directly to session's disk without persisting it into server-side inheritable config.
func (m *Manager) SyncNodeRcloneConfig(ctx context.Context, session, rawConfig string) ([]string, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	trimmed := strings.ReplaceAll(strings.TrimSpace(rawConfig), "\r\n", "\n")
	if trimmed == "" {
		return nil, errors.New("请粘贴或导入需要下发的 rclone.conf 内容")
	}
	cfg := m.sessionJasnaConfig(session)
	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	payload := map[string]any{
		"jasna_root":    cfg.JasnaRoot,
		"rclone_config": trimmed,
	}
	if v := strings.TrimSpace(httpProxy); v != "" {
		payload["http_proxy"] = v
	}
	if v := strings.TrimSpace(httpsProxy); v != "" {
		payload["https_proxy"] = v
	}
	if v := strings.TrimSpace(noProxy); v != "" {
		payload["no_proxy"] = v
	}
	res, err := m.execWorker(ctx, session, []string{"sync-rclone"}, payload, 120)
	if err != nil {
		return nil, formatRcloneWorkerErr(res, err)
	}
	var resp struct {
		OK               bool     `json:"ok"`
		RcloneConfigured bool     `json:"rclone_configured"`
		RcloneRemotes    []string `json:"rclone_remotes"`
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "{") {
			if jErr := json.Unmarshal([]byte(s), &resp); jErr == nil {
				break
			}
		}
	}
	remotes := resp.RcloneRemotes
	if len(remotes) == 0 {
		remotes = extractRcloneRemotesFromINI(trimmed)
	}
	m.invalidateRcloneQuotaCacheLockedSafe(session)
	m.mu.Lock()
	delete(m.preflightCache, session)
	m.mu.Unlock()
	m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
		env.RcloneInstalled = true
		env.RcloneConfigured = resp.RcloneConfigured || true
		env.RcloneRemotes = append([]string(nil), remotes...)
	})
	return remotes, nil
}

// EnsureNodeRcloneInstalled checks and installs the rclone binary on an online node when rclone channel is enabled.
func (m *Manager) EnsureNodeRcloneInstalled(ctx context.Context, session string) (bool, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return false, nil
	}
	cfg := m.sessionJasnaConfig(session)
	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	payload := map[string]any{
		"jasna_root":  cfg.JasnaRoot,
		"ensure_only": true,
	}
	if v := strings.TrimSpace(httpProxy); v != "" {
		payload["http_proxy"] = v
	}
	if v := strings.TrimSpace(httpsProxy); v != "" {
		payload["https_proxy"] = v
	}
	if v := strings.TrimSpace(noProxy); v != "" {
		payload["no_proxy"] = v
	}
	res, err := m.execWorker(ctx, session, []string{"sync-rclone"}, payload, 120)
	if err != nil {
		if strings.Contains(err.Error(), "未提供需要写入的 rclone.conf 内容") ||
			strings.Contains(res.Stderr, "未提供需要写入的 rclone.conf 内容") {
			if _, _, testErr := m.TestUpload(ctx, session, &TestUploadRequest{UploadMode: "rclone"}); testErr != nil {
				return false, testErr
			}
			return false, nil
		}
		return false, formatRcloneWorkerErr(res, err)
	}
	var resp struct {
		OK               bool     `json:"ok"`
		RcloneInstalled  bool     `json:"rclone_installed"`
		InstalledNow     bool     `json:"installed_now"`
		RcloneConfigured bool     `json:"rclone_configured"`
		RcloneRemotes    []string `json:"rclone_remotes"`
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "{") {
			if jErr := json.Unmarshal([]byte(s), &resp); jErr == nil {
				break
			}
		}
	}
	m.mu.Lock()
	delete(m.preflightCache, session)
	m.mu.Unlock()
	m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
		env.RcloneInstalled = true
		if resp.RcloneConfigured {
			env.RcloneConfigured = true
		}
		if len(resp.RcloneRemotes) > 0 {
			env.RcloneRemotes = append([]string(nil), resp.RcloneRemotes...)
		}
	})
	return resp.InstalledNow, nil
}

// ClearNodeRcloneConfig deletes rclone.conf on the remote node's disk and updates live overview state.
func (m *Manager) ClearNodeRcloneConfig(ctx context.Context, session string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	cfg := m.sessionJasnaConfig(session)
	res, err := m.execWorker(ctx, session, []string{"sync-rclone"}, map[string]any{
		"jasna_root": cfg.JasnaRoot,
		"clear":      true,
	}, 30)
	if err != nil {
		return formatRcloneWorkerErr(res, err)
	}
	var resp struct {
		RcloneConfigured bool     `json:"rclone_configured"`
		RcloneRemotes    []string `json:"rclone_remotes"`
	}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "{") {
			if jErr := json.Unmarshal([]byte(s), &resp); jErr == nil {
				break
			}
		}
	}
	m.invalidateRcloneQuotaCacheLockedSafe(session)
	m.mu.Lock()
	delete(m.preflightCache, session)
	m.mu.Unlock()
	m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
		env.RcloneConfigured = resp.RcloneConfigured
		env.RcloneRemotes = append([]string(nil), resp.RcloneRemotes...)
		env.RcloneQuota = nil
	})
	return nil
}

// ReadNodeRcloneConfig reads the live rclone.conf content from the node's disk via worker without persisting it.
func (m *Manager) ReadNodeRcloneConfig(ctx context.Context, session string) (*NodeRcloneConfig, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.sessionJasnaConfig(session)
	res, err := m.execWorker(ctx, session, []string{"read-rclone"}, map[string]any{
		"jasna_root": cfg.JasnaRoot,
	}, 25)
	if err != nil {
		if strings.Contains(err.Error(), "unknown subcommand") || strings.Contains(res.Stderr, "unknown subcommand") {
			return nil, errors.New("当前节点 Worker 版本较旧，暂不支持读取 rclone.conf，请先点击「升级 Worker」更新后再试")
		}
		return nil, formatRcloneWorkerErr(res, err)
	}
	var out NodeRcloneConfig
	parsed := false
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		s := strings.TrimSpace(lines[i])
		if strings.HasPrefix(s, "{") {
			if jErr := json.Unmarshal([]byte(s), &out); jErr == nil {
				parsed = true
				break
			}
		}
	}
	if !parsed {
		return nil, errors.New("未收到有效的 rclone 配置文件读取响应")
	}
	if out.Remotes == nil {
		out.Remotes = []string{}
	}
	if strings.TrimSpace(out.Content) != "" {
		out.RemoteDetails = ParseRcloneRemoteDetailsFromINI(out.Content)
	}
	return &out, nil
}

// SyncOverviewFromRcloneConfig invalidates stale rclone caches and updates live overview state
// from the latest node rclone.conf (e.g., right after an interactive `rclone config` session).
func (m *Manager) SyncOverviewFromRcloneConfig(session string, cfg *NodeRcloneConfig) {
	if m == nil || cfg == nil {
		return
	}
	m.invalidateRcloneQuotaCacheLockedSafe(session)
	m.mu.Lock()
	delete(m.preflightCache, session)
	m.mu.Unlock()
	m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
		env.RcloneInstalled = env.RcloneInstalled || cfg.Exists
		env.RcloneConfigured = cfg.Exists
		env.RcloneRemotes = append([]string(nil), cfg.Remotes...)
		if !cfg.Exists || len(cfg.Remotes) == 0 {
			env.RcloneQuota = nil
		}
	})
}

// GetRcloneAbout returns remote quota details for session via `rclone about --json` (cached 60s unless force).
func (m *Manager) GetRcloneAbout(ctx context.Context, session, rawRemote string, force bool) (*RcloneQuota, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)
	remote, err := normalizeRcloneRemoteSpec(rawRemote, cfg.DriveDest, remotes)
	if err != nil {
		return nil, err
	}

	canon := rcloneQuotaCacheSessionKey(session)
	cacheKey := canon + "|" + remote
	if !force {
		m.mu.Lock()
		if ce, ok := m.rcloneQuotaCache[cacheKey]; ok && ce.data != nil && time.Since(ce.fetchedAt) < rcloneQuotaFreshTTL {
			cp := cloneRcloneQuota(ce.data)
			m.mu.Unlock()
			return cp, nil
		}
		m.mu.Unlock()
	}

	payload := m.buildRcloneBasePayload(session, cfg)
	payload["remote"] = remote
	res, err := m.execWorker(ctx, session, []string{"rclone-about"}, payload, 45)
	if err != nil {
		return nil, formatRcloneWorkerErr(res, err)
	}

	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			var q RcloneQuota
			if jErr := json.Unmarshal([]byte(line), &q); jErr == nil {
				if q.Remote == "" {
					q.Remote = remote
				}
				q.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				m.mu.Lock()
				if m.rcloneQuotaCache == nil {
					m.rcloneQuotaCache = make(map[string]rcloneQuotaCacheEntry)
				}
				prev := m.rcloneQuotaCache[cacheKey].data
				m.rcloneQuotaCache[cacheKey] = rcloneQuotaCacheEntry{
					data:      cloneRcloneQuota(&q),
					fetchedAt: time.Now(),
				}
				if q.HasQuota {
					delete(m.rcloneQuotaRetryAfter, cacheKey)
				}
				changed := q.HasQuota && !rcloneQuotaEqual(prev, &q)
				m.mu.Unlock()
				if changed {
					m.notifyRcloneQuotaUpdated(session)
				}
				return &q, nil
			}
		}
	}
	return nil, errors.New("未收到有效的 rclone 空间查询响应")
}

// ListRcloneFiles lists files and folders at targetPath on session via `rclone lsjson`.
func (m *Manager) ListRcloneFiles(ctx context.Context, session, targetPath string, includeAbout, forceAbout bool) (*RcloneListResult, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)
	effectiveFallback := resolveEffectiveRcloneDest(cfg.DriveDest, remotes)
	_, defaultClean, defErr := normalizeRcloneBrowsePath("", effectiveFallback, remotes)
	if defErr != nil {
		defaultClean = ""
	}
	remote, cleanPath, err := normalizeRcloneBrowsePath(targetPath, effectiveFallback, remotes)
	if err != nil {
		return nil, err
	}

	payload := m.buildRcloneBasePayload(session, cfg)
	payload["path"] = cleanPath
	res, err := m.execWorker(ctx, session, []string{"rclone-list"}, payload, 45)
	if err != nil {
		return nil, formatRcloneWorkerErr(res, err)
	}

	var parsed *RcloneListResult
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			var out RcloneListResult
			if jErr := json.Unmarshal([]byte(line), &out); jErr == nil {
				parsed = &out
				break
			}
		}
	}
	if parsed == nil {
		return nil, errors.New("未收到有效的 rclone 目录列表响应")
	}
	if parsed.Remote == "" {
		parsed.Remote = remote
	}
	if parsed.Path == "" {
		parsed.Path = cleanPath
	}
	if parsed.Entries == nil {
		parsed.Entries = []RcloneEntry{}
	}
	parsed.DefaultPath = defaultClean
	hasRemote := false
	for _, r := range remotes {
		if r == remote {
			hasRemote = true
			break
		}
	}
	if !hasRemote && remote != "" {
		remotes = append([]string{remote}, remotes...)
	}
	parsed.Remotes = remotes
	if len(parsed.RemoteDetails) == 0 && len(remotes) > 0 {
		details := make([]RcloneRemoteDetail, 0, len(remotes))
		for _, r := range remotes {
			details = append(details, RcloneRemoteDetail{
				Name:  r,
				Type:  "",
				Label: rcloneProviderDisplayLabel("", ""),
			})
		}
		parsed.RemoteDetails = details
	}

	if includeAbout {
		q, qErr := m.GetRcloneAbout(ctx, session, remote, forceAbout)
		if qErr == nil && q != nil {
			parsed.Quota = q
		} else if qErr != nil {
			parsed.Quota = &RcloneQuota{
				Remote:   remote,
				HasQuota: false,
				Error:    qErr.Error(),
			}
		}
	}
	return parsed, nil
}

// DeleteRcloneEntry removes a single file or directory (never the remote root) via rclone on session.
func (m *Manager) DeleteRcloneEntry(ctx context.Context, session, targetPath string, isDir bool) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	cfg := m.sessionJasnaConfig(session)
	remotes := m.sessionRcloneRemotes(session, cfg, nil)
	if strings.TrimSpace(targetPath) == "" {
		return errors.New("请指定要删除的 rclone 文件或目录路径")
	}
	remote, cleanPath, err := normalizeRcloneBrowsePath(targetPath, "", remotes)
	if err != nil {
		return err
	}
	if cleanPath == remote {
		return errors.New("禁止删除远端根目录")
	}

	payload := map[string]any{
		"jasna_root":    cfg.JasnaRoot,
		"path":          cleanPath,
		"is_dir":        isDir,
		"rclone_config": "",
	}
	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	if v := strings.TrimSpace(httpProxy); v != "" {
		payload["http_proxy"] = v
	}
	if v := strings.TrimSpace(httpsProxy); v != "" {
		payload["https_proxy"] = v
	}
	if v := strings.TrimSpace(noProxy); v != "" {
		payload["no_proxy"] = v
	}

	res, err := m.execWorker(ctx, session, []string{"rclone-delete"}, payload, 60)
	if err != nil {
		return formatRcloneWorkerErr(res, err)
	}
	lines := strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "{") {
			var resp struct {
				OK bool `json:"ok"`
			}
			if jErr := json.Unmarshal([]byte(line), &resp); jErr == nil && resp.OK {
				m.invalidateRcloneQuotaCacheLockedSafe(session)
				return nil
			}
		}
	}
	return errors.New("删除 rclone 远端条目未收到确认响应")
}

// SubmitTask publishes a Jasna video restoration pipeline into a persistent remote tmux session via colab-worker.
func (m *Manager) SubmitTask(ctx context.Context, session string, req SubmitTaskRequest) (*TaskStatus, error) {
	return m.submitTaskToNode(ctx, session, req)
}

func stageSourceHash(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])[:16]
}

func (m *Manager) submitTaskToNode(ctx context.Context, session string, req SubmitTaskRequest) (*TaskStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if err := ValidateSubmitRequest(&req); err != nil {
		return nil, err
	}
	if req.Mode != "trial" {
		m.mu.Lock()
		ce, hasOv := m.overviewCache[session]
		m.mu.Unlock()
		if hasOv && ce.data != nil && ce.data.Env.JasnaInstalled && !ce.data.Env.Activated {
			return nil, errors.New("当前设备尚未完成 Jasna 在线激活，未激活状态下禁止创建正式修复任务，仅允许创建试用测速 (trial)；请先在主界面完成在线激活")
		}
	}

	cfg := m.sessionJasnaConfig(session)
	maxConc := effectiveMaxConcurrent(cfg)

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
	upscale := strings.ToLower(strings.TrimSpace(req.Upscale))
	if upscale == "" {
		upscale = strings.ToLower(strings.TrimSpace(cfg.Upscale))
	}
	if upscale == "" {
		upscale = "none"
	}
	upscaleH := 0
	if upscale != "none" {
		upscaleH = req.UpscaleHeight
		if upscaleH == 0 {
			upscaleH = cfg.UpscaleHeight
		}
		if upscaleH == 0 {
			upscaleH = 1080
		}
	}
	encSettings := cfg.EncoderSettings
	if req.EncoderSettings != nil {
		encSettings = strings.TrimSpace(*req.EncoderSettings)
	}
	autoUpload := cfg.AutoUpload
	if req.AutoUpload != nil {
		autoUpload = *req.AutoUpload
	}
	if req.Mode == "trial" {
		autoUpload = false
	}
	isNonColab := false
	if nk, err := nodes.ParseNodeKey(session); err == nil && (nk.Provider == nodes.ProviderSSH || nk.Provider == nodes.ProviderLocal) {
		isNonColab = true
	}
	uploadMode := strings.ToLower(strings.TrimSpace(req.UploadMode))
	if !autoUpload {
		uploadMode = "none"
	} else if uploadMode == "" {
		uploadMode = strings.ToLower(strings.TrimSpace(cfg.UploadMode))
	}
	if isNonColab && uploadMode == "drive_mount" {
		if strings.TrimSpace(cfg.RcloneConfig) != "" {
			uploadMode = "rclone"
		} else {
			uploadMode = "none"
		}
	}
	uploadSuffix := cfg.UploadSuffix
	if req.UploadSuffix != nil {
		uploadSuffix = *req.UploadSuffix
	}
	nodeWorkDir, nodeJasnaRoot, nodeDownloadDir, nodeOutputDir := m.sessionNodePaths(session)
	nodeHome := m.sessionNodeHome(session)
	expandNodePath := func(p string) string {
		p = strings.TrimSpace(p)
		if p == "" || nodeHome == "" {
			return p
		}
		return config.ExpandUnixTilde(p, nodeHome)
	}
	nodeWorkDir = strings.TrimRight(expandNodePath(nodeWorkDir), "/")
	nodeOutputDir = strings.TrimRight(expandNodePath(nodeOutputDir), "/")
	if nodeWorkDir == "" {
		nodeWorkDir = "/content"
	}

	driveDest := strings.TrimSpace(req.DriveDest)
	if req.PoolTaskID != "" {
		// Pool tasks never carry upload destination/path overrides; resolve strictly from target node config.
		switch uploadMode {
		case "drive_mount":
			if !isNonColab {
				driveDest = cfg.DriveMountDir
			} else {
				driveDest = ""
			}
		case "rclone":
			driveDest = cfg.DriveDest
		default:
			driveDest = ""
		}
	}
	if driveDest == "" {
		if uploadMode == "drive_mount" && !isNonColab {
			driveDest = cfg.DriveMountDir
		} else if uploadMode == "rclone" {
			driveDest = cfg.DriveDest
		}
	}
	localCopyDir := ""
	if uploadMode == "local_dir" {
		localCopyDir = strings.TrimSpace(cfg.LocalCopyDir)
		if req.PoolTaskID == "" && strings.TrimSpace(req.LocalCopyDir) != "" {
			localCopyDir = strings.TrimSpace(req.LocalCopyDir)
		}
		localCopyDir = expandNodePath(config.ResolveUnderWorkDir(localCopyDir, nodeWorkDir, config.DefaultArchiveSubdir))
	}
	gpuIndex := strings.TrimSpace(req.GPUIndex)
	if gpuIndex == "" {
		gpuIndex = strings.TrimSpace(cfg.GPUIndex)
	}
	if nk, err := nodes.ParseNodeKey(session); err == nil && nk.Provider == nodes.ProviderColab {
		// Colab instances do not expose multi-GPU configurations; never propagate gpu_index to Colab.
		gpuIndex = ""
	} else if gpuIndex != "" {
		if normGPU, err := config.NormalizeGPUIndex(gpuIndex); err == nil {
			gpuIndex = normGPU
		} else {
			return nil, err
		}
	}

	m.mu.Lock()
	ce, hasOv := m.overviewCache[session]
	m.mu.Unlock()
	if hasOv && ce.data != nil {
		if gpuIndex != "" && len(ce.data.GPUs) > 0 {
			matched := false
			avail := make([]string, 0, len(ce.data.GPUs))
			for _, g := range ce.data.GPUs {
				idxStr := fmt.Sprintf("%d", g.Index)
				avail = append(avail, "#"+idxStr)
				if idxStr == gpuIndex {
					matched = true
				}
			}
			if !matched {
				return nil, fmt.Errorf("指定的 GPU #%s 不存在，当前节点可用 GPU: %s", gpuIndex, strings.Join(avail, ", "))
			}
		}
		if gpuErr := checkOverviewGPUHealthForDispatch(ce.data, gpuIndex); gpuErr != nil {
			return nil, gpuErr
		}
	}

	taskID := "jasna_" + randomHex(4)
	tmuxName := "cw_" + taskID
	jobWorkBase := nodeWorkDir + "/jasna-jobs/" + taskID
	workDir := jobWorkBase + "/.jasna-work"
	trimmedDownloadDir := strings.TrimRight(expandNodePath(nodeDownloadDir), "/")
	if trimmedDownloadDir == "" {
		trimmedDownloadDir = strings.TrimRight(expandNodePath(cfg.DownloadDir), "/")
	}
	effectiveJasnaRoot := strings.TrimRight(expandNodePath(nodeJasnaRoot), "/")
	if effectiveJasnaRoot == "" {
		effectiveJasnaRoot = strings.TrimRight(expandNodePath(cfg.JasnaRoot), "/")
	}
	stageDir := ""
	hasStagedInputs := req.PoolTaskID != "" || req.InputSource == "url" || req.InputSource == "rclone"
	if !hasStagedInputs && req.InputSource == "batch" {
		for _, it := range req.InputItems {
			src := strings.ToLower(strings.TrimSpace(it.Source))
			if src == "url" || src == "rclone" {
				hasStagedInputs = true
				break
			}
		}
	}
	if hasStagedInputs {
		stageBase := nodeWorkDir + "/jasna-jobs/.jasna-stage"
		if trimmedDownloadDir != "" {
			stageBase = path.Join(trimmedDownloadDir, ".jasna-stage")
		}
		switch req.InputSource {
		case "url":
			if u := strings.TrimSpace(req.VideoURL); u != "" {
				stageDir = path.Join(stageBase, "cache", stageSourceHash("url:"+u))
			} else {
				stageDir = path.Join(stageBase, taskID)
			}
		case "rclone":
			if rp := strings.TrimSpace(req.InputRclonePath); rp != "" {
				stageDir = path.Join(stageBase, "cache", stageSourceHash("rclone:"+rp))
			} else {
				stageDir = path.Join(stageBase, taskID)
			}
		default:
			stageDir = path.Join(stageBase, taskID)
		}
	}

	cleanupStaged := false
	if req.CleanupStagedInput != nil {
		cleanupStaged = *req.CleanupStagedInput
	}

	assignedKeyID := strings.TrimSpace(req.KeyID)
	assignedKeyName := strings.TrimSpace(req.KeyName)
	if req.Mode != "trial" {
		resolvedKeyID, resolvedKeyName, keyErr := m.resolveKeyForDirectSubmit(session, assignedKeyID, assignedKeyName)
		if keyErr != nil {
			return nil, keyErr
		}
		assignedKeyID = resolvedKeyID
		assignedKeyName = resolvedKeyName
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	status := TaskStatus{
		ID:              taskID,
		PoolTaskID:      req.PoolTaskID,
		TabID:           taskID,
		TmuxSession:     tmuxName,
		Session:         session,
		Mode:            req.Mode,
		Model:           req.Model,
		ModelLabel:      ModelDisplayName(req.Model),
		Upscale:         upscale,
		GPUIndex:        gpuIndex,
		KeyID:           assignedKeyID,
		KeyName:         assignedKeyName,
		InputSource:     req.InputSource,
		VideoURL:        req.VideoURL,
		InputRclonePath: req.InputRclonePath,
		WorkDir:         workDir,
		AutoUpload:      autoUpload,
		UploadMode:      uploadMode,
		UploadSuffix:    uploadSuffix,
		DriveDest:       driveDest,
		LocalCopyDir:    localCopyDir,
		Stage:           "waiting",
		QueuedAt:        nowISO,
		CreatedAt:       nowISO,
		UpdatedAt:       nowISO,
	}

	manifestObj := map[string]any{
		"id":                   taskID,
		"pool_task_id":         req.PoolTaskID,
		"session":              session,
		"mode":                 req.Mode,
		"model":                req.Model,
		"codec":                codec,
		"cq":                   cq,
		"ltx_fast":             ltxFast,
		"ltx_large_canvas":     ltxLarge,
		"ltx_overlap":          overlap,
		"ltx_vae_encoder":      vaeEnc,
		"ltx_vae_decoder":      vaeDec,
		"ltx_seed":             seed,
		"upscale":              upscale,
		"upscale_height":       upscaleH,
		"encoder_settings":     encSettings,
		"gpu_index":            gpuIndex,
		"auto_upload":          autoUpload,
		"upload_mode":          uploadMode,
		"upload_suffix":        uploadSuffix,
		"drive_dest":           driveDest,
		"local_copy_dir":       localCopyDir,
		"rclone_config":        "",
		"drive_chunk_size":     cfg.DriveChunkSize,
		"drive_transfers":      cfg.DriveTransfers,
		"input_source":         req.InputSource,
		"input_url":            req.VideoURL,
		"input_file_name":      req.InputFileName,
		"input_rclone_path":    req.InputRclonePath,
		"work_dir":             workDir,
		"stage_dir":            stageDir,
		"download_dir":         trimmedDownloadDir,
		"jasna_root":           effectiveJasnaRoot,
		"max_concurrent":       maxConc,
		"cleanup_staged_input": cleanupStaged,
		"force_start":          req.ForceStart,
	}

	effectiveOutputDir := strings.TrimRight(expandNodePath(nodeOutputDir), "/")
	if effectiveOutputDir == "" {
		effectiveOutputDir = path.Join(nodeWorkDir, config.DefaultOutputSubdir)
	}
	resolvePoolOutputDir := func() string {
		return path.Join(effectiveOutputDir, taskID)
	}
	resolvePoolOutputFile := func(stem string) string {
		suffix := ""
		if req.Mode == "trial" {
			suffix = "-trial"
		}
		shortID := strings.TrimPrefix(taskID, "jasna_")
		return fmt.Sprintf("%s/%s-LTX%s-%s.%s", effectiveOutputDir, stem, suffix, shortID, outputFormat)
	}

	switch req.InputSource {
	case "batch":
		outDir := ""
		if req.PoolTaskID != "" {
			outDir = resolvePoolOutputDir()
		} else if rawOut := strings.TrimSpace(req.OutputDir); rawOut != "" {
			outDir = expandNodePath(config.ResolveUnderWorkDir(rawOut, nodeWorkDir, config.DefaultOutputSubdir))
		} else {
			outDir = effectiveOutputDir
		}
		outPattern := strings.TrimSpace(req.OutputPattern)
		if outPattern == "" {
			outPattern = DefaultOutputPattern(req.Mode)
		}
		var items []TaskItemStatus
		if len(req.InputItems) > 0 {
			derivedPaths := make([]string, 0, len(req.InputItems))
			for _, it := range req.InputItems {
				fname, _ := DeriveInputItemName(TaskInputItem(it))
				if it.Source == "remote" || it.Source == "shared_path" {
					derivedPaths = append(derivedPaths, it.Path)
				} else {
					derivedPaths = append(derivedPaths, fname)
				}
			}
			items = BuildBatchTaskItems(derivedPaths, outDir, outPattern, outputFormat, req.Mode)
			manifestObj["input_items"] = req.InputItems
			status.InputPaths = derivedPaths
			if len(derivedPaths) > 0 {
				status.InputPath = derivedPaths[0]
			}
		} else {
			items = BuildBatchTaskItems(req.InputPaths, outDir, outPattern, outputFormat, req.Mode)
			status.InputPaths = append([]string(nil), req.InputPaths...)
			status.InputPath = req.InputPaths[0]
			manifestObj["input_paths"] = status.InputPaths
		}
		status.OutputDir = outDir
		status.OutputPath = outDir
		status.OutputPattern = outPattern
		status.TotalItems = len(items)
		status.Items = items
		if len(items) > 0 {
			_, firstStem := DeriveVideoNames("remote", "", items[0].InputPath)
			status.CurrentItemName = firstStem
		}
		manifestObj["output_dir"] = outDir
		manifestObj["output_pattern"] = outPattern
		manifestObj["output_format"] = outputFormat

	case "dir":
		outDir := ""
		if req.PoolTaskID != "" {
			outDir = resolvePoolOutputDir()
			if outDir == req.InputDir {
				outDir = path.Join(outDir, "outputs")
			}
		} else if rawOut := strings.TrimSpace(req.OutputDir); rawOut != "" {
			outDir = expandNodePath(config.ResolveUnderWorkDir(rawOut, nodeWorkDir, config.DefaultOutputSubdir))
		} else {
			outDir = effectiveOutputDir
			if outDir == req.InputDir {
				outDir = path.Join(outDir, "outputs")
			}
		}
		outPattern := strings.TrimSpace(req.OutputPattern)
		if outPattern == "" {
			outPattern = DefaultOutputPattern(req.Mode)
		}
		status.InputDir = req.InputDir
		status.InputPath = req.InputDir
		status.OutputDir = outDir
		status.OutputPath = outDir
		status.OutputPattern = outPattern
		manifestObj["input_dir"] = req.InputDir
		manifestObj["output_dir"] = outDir
		manifestObj["output_pattern"] = outPattern
		manifestObj["output_format"] = outputFormat

	case "url", "rclone":
		_, videoStem := DeriveInputItemName(TaskInputItem{
			Source:     req.InputSource,
			URL:        req.VideoURL,
			FileName:   req.InputFileName,
			RclonePath: req.InputRclonePath,
		})
		outputPath := expandNodePath(req.OutputPath)
		if req.PoolTaskID != "" || outputPath == "" {
			outputPath = resolvePoolOutputFile(videoStem)
		}
		if req.InputSource == "url" {
			status.InputPath = req.VideoURL
		} else {
			status.InputPath = req.InputRclonePath
		}
		status.OutputPath = outputPath
		manifestObj["output_path"] = outputPath
		manifestObj["output_format"] = outputFormat

	default:
		_, videoStem := DeriveVideoNames(req.InputSource, "", req.InputPath)
		inputPath := expandNodePath(req.InputPath)
		outputPath := expandNodePath(req.OutputPath)
		if req.PoolTaskID != "" || outputPath == "" {
			outputPath = resolvePoolOutputFile(videoStem)
		}
		status.InputPath = inputPath
		status.OutputPath = outputPath
		manifestObj["input_path"] = inputPath
		manifestObj["output_path"] = outputPath
		manifestObj["output_format"] = outputFormat
	}

	submitPayload := map[string]any{
		"manifest": manifestObj,
		"status":   status,
	}

	res, err := m.execWorker(ctx, session, []string{"task-submit"}, submitPayload, 35)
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
	skipDrivePersistence := false
	if nk, nErr := nodes.ParseNodeKey(session); nErr == nil && (nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH) {
		skipDrivePersistence = true
	} else if m.store != nil {
		if ref, rErr := m.parseSessionRef(session); rErr == nil {
			skipDrivePersistence = m.store.GetColabSessionJasnaOverride(ref.StorageKey()) != nil
		}
	}
	if req.PoolTaskID == "" {
		m.persistTaskDefaultsWithDriveSkip(req, outputFormat, codec, cq, ltxFast, ltxLarge, overlap, vaeEnc, vaeDec, seed, upscale, upscaleH, encSettings, autoUpload, uploadMode, uploadSuffix, driveDest, skipDrivePersistence)
	}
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
	m.persistTaskDefaultsWithDriveSkip(req, outputFormat, codec, cq, ltxFast, ltxLarge, overlap, vaeEnc, vaeDec, seed, upscale, upscaleH, encSettings, autoUpload, uploadMode, uploadSuffix, driveDest, false)
}

func (m *Manager) persistTaskDefaultsWithDriveSkip(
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
	skipGlobalDriveDefaults bool,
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
		if upscale != "none" && upscaleH > 0 {
			c.Jasna.UpscaleHeight = upscaleH
		}
		c.Jasna.EncoderSettings = encSettings
		if req.Mode == "run" {
			c.Jasna.AutoUpload = autoUpload
			if !skipGlobalDriveDefaults {
				c.Jasna.UploadSuffix = uploadSuffix
			}
		}
		if !skipGlobalDriveDefaults {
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
	if ov.GPUs != nil {
		cp.GPUs = make([]GPUStatus, len(ov.GPUs))
		copy(cp.GPUs, ov.GPUs)
	}
	if ov.Env.Disks != nil {
		cp.Env.Disks = make([]DiskMountInfo, len(ov.Env.Disks))
		copy(cp.Env.Disks, ov.Env.Disks)
	}
	cp.Env.RcloneQuota = cloneRcloneQuota(ov.Env.RcloneQuota)
	if ov.Env.StorageTargets != nil {
		cp.Env.StorageTargets = make([]StorageTargetCapacity, len(ov.Env.StorageTargets))
		copy(cp.Env.StorageTargets, ov.Env.StorageTargets)
	}
	if ov.Deploy != nil {
		d := *ov.Deploy
		if ov.Deploy.Stages != nil {
			d.Stages = append([]DeployStageStep(nil), ov.Deploy.Stages...)
		}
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

func isDeadlineExceededError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) ||
		strings.Contains(strings.ToLower(err.Error()), "context deadline exceeded")
}

func formatOverviewProbeError(err error) error {
	if err == nil {
		return nil
	}
	if isDeadlineExceededError(err) {
		return errors.New("探测远端 Jasna 状态超时，请稍后重试或检查节点连接状态")
	}
	return err
}

func (m *Manager) cloneOverviewWithQuotaLocked(session string, ov *DeviceOverview) *DeviceOverview {
	cloned := cloneOverview(ov)
	if cloned == nil {
		return nil
	}
	if m.isRcloneConfiguredWithOverview(session, m.sessionJasnaConfig(session).RcloneConfig, cloned) {
		if q := m.cachedRcloneQuotaLocked(session); q != nil {
			cloned.Env.RcloneQuota = q
		}
	} else {
		cloned.Env.RcloneQuota = nil
	}
	if cloned.Deploy == nil || cloned.Deploy.Stage == "" || cloned.Deploy.Stage == "idle" {
		pd := m.pendingDeploys[session]
		if pd == nil {
			if canon := canonicalSessionKey(session); canon != "" && canon != session {
				pd = m.pendingDeploys[canon]
			}
		}
		if pd != nil && pd.Stage == "queued" {
			cloned.Deploy = cloneDeployStatus(pd)
		}
	}
	cloned.Env.StorageTargets = m.cachedStorageTargetsLocked(session, cloned)
	return cloned
}

// CachedOverview returns a copy of the cached DeviceOverview for session without blocking on worker RPC.
func (m *Manager) CachedOverview(session string) *DeviceOverview {
	if m == nil {
		return nil
	}
	return m.cachedOverviewClone(session)
}

func (m *Manager) cachedOverviewClone(session string) *DeviceOverview {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		return m.cloneOverviewWithQuotaLocked(session, ce.data)
	}
	return nil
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
	var epoch uint64
	if m.overviewEpoch != nil {
		epoch = m.overviewEpoch[session]
	}
	call := &overviewInflightCall{done: make(chan struct{}), epoch: epoch}
	m.overviewInflight[session] = call
	m.bgWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.bgWG.Done()
		ctx, cancel := context.WithTimeout(m.bgCtx, 55*time.Second)
		defer cancel()
		m.executeAndStoreOverview(ctx, session, call)
	}()
}

func (m *Manager) executeAndStoreOverview(ctx context.Context, session string, call *overviewInflightCall) (*DeviceOverview, error) {
	completed := false
	defer func() {
		if completed {
			return
		}
		m.mu.Lock()
		if cur, ok := m.overviewInflight[session]; ok && cur == call {
			delete(m.overviewInflight, session)
		}
		m.mu.Unlock()
		call.err = errors.New("overview probe aborted")
		close(call.done)
	}()

	res, err := m.probeOverview(ctx, session)

	m.mu.Lock()
	if cur, ok := m.overviewInflight[session]; ok && cur == call {
		delete(m.overviewInflight, session)
	}
	var curEpoch uint64
	if m.overviewEpoch != nil {
		curEpoch = m.overviewEpoch[session]
	}
	isStaleEpoch := curEpoch != call.epoch
	stopped := m.stopped
	if err == nil && res != nil && !isStaleEpoch {
		m.overviewCache[session] = overviewCacheEntry{
			data:      res,
			fetchedAt: time.Now(),
		}
		if pd, ok := m.pendingDeploys[session]; ok && pd != nil {
			if res.Deploy != nil && res.Deploy.Stage == "deploying" {
				delete(m.pendingDeploys, session)
			} else if pd.Stage != "queued" && res.Deploy != nil && (res.Deploy.Stage == "succeeded" || res.Deploy.Stage == "failed") {
				delete(m.pendingDeploys, session)
			}
		}
	}
	var broadcastCopy *DeviceOverview
	if err == nil && res != nil && !isStaleEpoch {
		broadcastCopy = m.cloneOverviewWithQuotaLocked(session, res)
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if broadcastCopy != nil && hub != nil {
		hub.broadcast(SessionStreamEvent{Type: "overview", Overview: broadcastCopy})
	}
	if err == nil && res != nil && !isStaleEpoch {
		m.maybeNotifyActivityChanged(session)
		if m.scheduler != nil {
			m.scheduler.SyncNodeOverview(session, res)
		}
	}

	call.res = res
	call.err = err
	completed = true
	close(call.done)
	if isStaleEpoch && !stopped && m.requireOnlineSession(session) == nil {
		m.refreshOverviewAsync(session)
	}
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

	retried := false
	for {
		m.mu.Lock()
		if force {
			if m.sshWatchPaused != nil && m.sshWatchPaused[session] {
				delete(m.sshWatchPaused, session)
				if hub := m.streamHubs[session]; hub != nil {
					hub.nudge()
				}
			}
		} else {
			streamHealthy := false
			if hub := m.streamHubs[session]; hub != nil && hub.isStreamingHealthy() {
				streamHealthy = true
			}
			if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
				freshTTL := 12 * time.Second
				if streamHealthy {
					freshTTL = 10 * time.Second
				} else if ce.data.ActiveTask != nil || ce.data.WaitingTaskCount > 0 || (ce.data.Deploy != nil && ce.data.Deploy.Stage == "deploying") {
					freshTTL = 1500 * time.Millisecond
				}
				stale := !streamHealthy && time.Since(ce.fetchedAt) >= freshTTL
				if streamHealthy && time.Since(ce.fetchedAt) >= freshTTL {
					stale = true
				}
				cached := m.cloneOverviewWithQuotaLocked(session, ce.data)
				m.mu.Unlock()
				if stale {
					m.refreshOverviewAsync(session)
				}
				return cached, nil
			}
		}
		if call, ok := m.overviewInflight[session]; ok {
			var wantEpoch uint64
			if m.overviewEpoch != nil {
				wantEpoch = m.overviewEpoch[session]
			}
			m.mu.Unlock()
			select {
			case <-call.done:
				if force && call.epoch < wantEpoch && ctx.Err() == nil {
					continue
				}
				if call.err == nil && call.res != nil {
					return cloneOverview(call.res), nil
				}
				if !force {
					if cached := m.cachedOverviewClone(session); cached != nil {
						return cached, nil
					}
				}
				if !retried && ctx.Err() == nil && isDeadlineExceededError(call.err) {
					retried = true
					continue
				}
				return nil, formatOverviewProbeError(call.err)
			case <-ctx.Done():
				if !force && isDeadlineExceededError(ctx.Err()) {
					if cached := m.cachedOverviewClone(session); cached != nil {
						return cached, nil
					}
				}
				return nil, formatOverviewProbeError(ctx.Err())
			}
		}
		var callEpoch uint64
		if m.overviewEpoch != nil {
			callEpoch = m.overviewEpoch[session]
		}
		call := &overviewInflightCall{done: make(chan struct{}), epoch: callEpoch}
		m.overviewInflight[session] = call
		m.mu.Unlock()

		fgCtx, fgCancel := context.WithTimeout(ctx, 45*time.Second)
		res, err := m.executeAndStoreOverview(fgCtx, session, call)
		fgCancel()
		if err != nil {
			if !force && isDeadlineExceededError(err) {
				if cached := m.cachedOverviewClone(session); cached != nil {
					return cached, nil
				}
			}
			return nil, formatOverviewProbeError(err)
		}
		return res, nil
	}
}

type rawOverviewPayload struct {
	GPU          *GPUStatus        `json:"gpu"`
	GPUs         []GPUStatus       `json:"gpus,omitempty"`
	Env          EnvStatus         `json:"env"`
	Deploy       *DeployStatus     `json:"deploy"`
	DeployTail   string            `json:"deploy_tail"`
	Tasks        []TaskStatus      `json:"tasks"`
	TaskTails    map[string]string `json:"task_tails"`
	TmuxSessions []TmuxSessionInfo `json:"tmux_sessions"`
}

func (m *Manager) probeOverview(ctx context.Context, session string) (*DeviceOverview, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.sessionJasnaConfig(session)
	jasnaRoot := strings.TrimRight(cfg.JasnaRoot, "/")
	workDir := m.sessionWorkDir(session)
	maxConc := effectiveMaxConcurrent(cfg)

	res, err := m.execWorker(ctx, session, []string{
		"overview",
		"--jasna-root", jasnaRoot,
		"--work-dir", workDir,
		"--max-conc", fmt.Sprintf("%d", maxConc),
	}, nil, 45)
	if err != nil {
		return nil, err
	}

	var raw rawOverviewPayload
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

	return m.hydrateRawOverview(ctx, session, raw), nil
}

func (m *Manager) hydrateRawOverview(ctx context.Context, session string, raw rawOverviewPayload) *DeviceOverview {
	cfg := m.sessionJasnaConfig(session)
	jasnaRoot := strings.TrimRight(cfg.JasnaRoot, "/")
	maxConc := effectiveMaxConcurrent(cfg)

	if raw.Deploy != nil {
		reconcileStaleDeployInMemory(raw.Deploy, raw.Env.InstallLocked, time.Now().UTC())
		if raw.Deploy.Stage == "deploying" && raw.DeployTail != "" {
			parseStage := raw.Deploy.Stage
			if raw.Deploy.CurrentStage != "" {
				parseStage = "deploy_" + raw.Deploy.CurrentStage
			}
			p, d, nc, cp := ParseProgressFromLog(parseStage, raw.DeployTail)
			if p > 0 {
				raw.Deploy.Progress = p
			}
			if strings.TrimSpace(d) != "" {
				raw.Deploy.ProgressText = d
			}
			raw.Deploy.NeedsConfirm = nc
			raw.Deploy.ConfirmPrompt = cp
			if raw.Deploy.CurrentStage != "" {
				for i := range raw.Deploy.Stages {
					if raw.Deploy.Stages[i].Key == raw.Deploy.CurrentStage && raw.Deploy.Stages[i].Status == "active" {
						if raw.Deploy.Progress > 0 && raw.Deploy.Stages[i].Progress == 0 {
							raw.Deploy.Stages[i].Progress = raw.Deploy.Progress
						}
						if strings.TrimSpace(raw.Deploy.ProgressText) != "" && strings.TrimSpace(raw.Deploy.Stages[i].Detail) == "" {
							raw.Deploy.Stages[i].Detail = raw.Deploy.ProgressText
						}
					}
				}
			}
		} else if raw.Deploy.Stage == "succeeded" {
			raw.Deploy.Progress = 100
		}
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
			t.StageProgress = p
			if t.Stage == "retrying" && d == "" {
				if strings.TrimSpace(t.ProgressText) == "" && strings.TrimSpace(t.Error) != "" {
					t.ProgressText = t.Error
				}
				subDetail = t.ProgressText
			} else {
				t.ProgressText = d
			}
			t.NeedsConfirm = nc
			t.ConfirmPrompt = cp
		} else if t.Stage == "succeeded" {
			t.Progress = 100
			t.StageProgress = 100
		}
		if t.TotalItems > 0 || len(t.Items) > 0 {
			ComputeBatchProgress(t, subPct, subDetail)
		}
		t.Stages = BuildTaskStages(t, tail)
		if t.Stage == "failed" {
			if t.LastStage == "" {
				for _, st := range t.Stages {
					if st.Status == "failed" && st.Key != "" {
						t.LastStage = st.Key
						break
					}
				}
			}
			t.Error = FormatTaskFailureReason(t, tail)
		}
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
		GPUs:         raw.GPUs,
		Env:          raw.Env,
		Deploy:       raw.Deploy,
		Tasks:        raw.Tasks,
		TmuxSessions: raw.TmuxSessions,
		LicenseSet:   false,
		RcloneSet:    cfg.RcloneConfig != "",
		CollectedAt:  time.Now(),
	}
	m.mu.Lock()
	pendingReason := m.workerUpgradePending[session]
	pendingMandatory := m.workerUpgradeMandatory[session]
	m.mu.Unlock()
	if pendingReason != "" {
		ov.Env.WorkerUpgradePending = true
		ov.Env.WorkerUpgradeMandatory = pendingMandatory
		ov.Env.WorkerUpgradeBlockedReason = pendingReason
	}

	rawVerDirty := strings.Contains(strings.ToLower(ov.Env.JasnaVersion), "checking")
	ov.Env.JasnaVersion = sanitizeJasnaVersion(ov.Env.JasnaVersion)
	hasActiveLTXRun := hasActiveLTXRunTask(ov.Tasks)
	if ov.Env.JasnaInstalled &&
		(!ov.Env.Activated || ov.Env.JasnaVersion == "") &&
		(pendingReason != "" || hasActiveLTXRun || rawVerDirty) {
		if compatVer, compatAct, ok := m.probeLegacyEnvCompat(ctx, session, jasnaRoot); ok {
			if compatVer != "" {
				ov.Env.JasnaVersion = compatVer
			}
			if compatAct {
				ov.Env.Activated = true
			}
		}
	}
	if ov.Env.JasnaInstalled && !ov.Env.Activated && hasActiveLTXRun {
		ov.Env.Activated = true
	}

	needCompatSys := ov.Env.RAMTotalGB == 0 && ov.Env.DiskTotalGB == 0
	needCompatDisks := len(ov.Env.Disks) == 0
	if pendingReason != "" && (needCompatSys || needCompatDisks) {
		workDir := m.sessionWorkDir(session)
		if sm, ok := m.probeSysMetricsCompat(ctx, session, jasnaRoot, workDir); ok {
			if needCompatSys {
				ov.Env.CPUCores = sm.cpuCores
				ov.Env.CPUUsagePercent = sm.cpuUsagePct
				ov.Env.RAMUsedGB = sm.ramUsedGB
				ov.Env.RAMTotalGB = sm.ramTotalGB
				ov.Env.DiskUsedGB = sm.diskUsedGB
				ov.Env.DiskTotalGB = sm.diskTotalGB
				if sm.diskFreeGB > 0 {
					ov.Env.DiskFreeGB = sm.diskFreeGB
				}
			}
			if len(sm.disks) > 0 {
				ov.Env.Disks = sm.disks
			}
		}
	}

	recomputeOverviewTaskStats(ov, maxConc)

	m.checkAndNotifyTransitions(session, ov.Tasks)

	for _, t := range ov.Tasks {
		if t.LocalOnly || !isTerminalStage(t.Stage) || t.ID == "" {
			continue
		}
		if !m.hasSyncedCanonicalTaskLog(t.PoolTaskID, session, t.ID) {
			m.SyncTaskLogAsync(t.PoolTaskID, session, t.ID)
		}
	}

	if ov.ActiveTask != nil || ov.WaitingTaskCount > 0 || (ov.Deploy != nil && ov.Deploy.Stage == "deploying") {
		m.watchSession(session)
	}

	if ov.Tasks == nil {
		ov.Tasks = []TaskStatus{}
	}
	if ov.TmuxSessions == nil {
		ov.TmuxSessions = []TmuxSessionInfo{}
	}
	if isColabNodeKey(session) {
		if m.transport != nil {
			st := m.transport.Status(session)
			ov.SSHTunnelActive = st.Active
			ov.SSHChannels = st.ActiveChannels
		} else if m.sshPool != nil {
			st := m.sshPool.Status(session)
			ov.SSHTunnelActive = st.Active
			ov.SSHChannels = st.ActiveChannels
		}
	} else {
		ov.SSHTunnelActive = false
		ov.SSHChannels = 0
	}

	if m.isRcloneConfiguredWithOverview(session, m.sessionJasnaConfig(session).RcloneConfig, ov) {
		ov.Env.RcloneQuota = m.CachedRcloneQuota(session)
	}
	ov.Env.StorageTargets = m.CachedStorageTargets(session, ov.Env.Disks)
	m.WarmStorageTargetsAsync(session)

	return ov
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
	var fallbackUploadTask *TaskStatus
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
		} else if isTaskOccupyingComputeSlot(*t) {
			activeCount++
			if activeTask == nil {
				copyT := *t
				activeTask = &copyT
			}
		} else if isTaskUploadOnly(*t) && fallbackUploadTask == nil {
			copyT := *t
			fallbackUploadTask = &copyT
		}
	}
	if activeTask == nil {
		activeTask = fallbackUploadTask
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
	ov.Env.ProcessLocked = activeCount >= maxConc || ov.Env.ActiveSlots >= maxConc
}

func effectiveMaxConcurrent(cfg config.JasnaConfig) int {
	if cfg.MaxConcurrent <= 0 {
		return 3
	}
	if cfg.MaxConcurrent > config.MaxNodeConcurrent {
		return config.MaxNodeConcurrent
	}
	return cfg.MaxConcurrent
}

func isTaskUploadOnly(t TaskStatus) bool {
	stage := strings.ToLower(strings.TrimSpace(t.Stage))
	if stage != "uploading" && !(stage == "retrying" && strings.EqualFold(strings.TrimSpace(t.LastStage), "uploading")) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(t.InputSource), "dir") && len(t.Items) > 0 {
		for _, it := range t.Items {
			switch strings.ToLower(strings.TrimSpace(it.Stage)) {
			case "pending", "downloading", "processing", "scanning", "encoding", "denoising", "upscaling", "exporting":
				return false
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(t.InputSource), "batch") && len(t.Items) > 1 {
		for i, it := range t.Items {
			if i == t.CurrentItemIndex {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(it.Stage)) {
			case "pending", "downloading", "processing", "scanning", "encoding", "denoising", "upscaling", "exporting":
				return false
			}
		}
	}
	return true
}

func isTaskOccupyingComputeSlot(t TaskStatus) bool {
	if isTaskActive(t.Stage) || (strings.EqualFold(strings.TrimSpace(t.Stage), "retrying") && !strings.EqualFold(strings.TrimSpace(t.LastStage), "uploading")) {
		return !isTaskUploadOnly(t)
	}
	return false
}

func isTaskActive(stage string) bool {
	switch stage {
	case "queued", "downloading", "downloading_weights", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
		return true
	default:
		return false
	}
}

func (m *Manager) checkAndNotifyTransitions(session string, tasks []TaskStatus) {
	m.mu.Lock()
	hook := m.eventHook
	m.mu.Unlock()
	if m.notifier == nil && hook == nil {
		return
	}
	for _, t := range tasks {
		if t.LocalOnly || t.PoolTaskID != "" {
			continue
		}
		if t.Stage != "succeeded" && t.Stage != "failed" {
			continue
		}
		key := canonicalSessionKey(session) + ":" + t.ID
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
		isTrial := strings.EqualFold(strings.TrimSpace(t.Mode), "trial")
		if t.Stage == "succeeded" {
			remotePath := strings.TrimSpace(t.RemotePath)
			isLocalOnly := !isTrial && remotePath == ""
			var detail string
			if isTrial {
				if t.TotalItems > 0 {
					detail = fmt.Sprintf("模式: 试用测速（不生成成品文件）\n完成部数: %d/%d", t.CompletedItems, t.TotalItems)
				} else {
					detail = "模式: 试用测速（不生成成品文件）"
				}
			} else if remotePath != "" {
				if t.TotalItems > 0 {
					detail = fmt.Sprintf("完成部数: %d/%d\n上传目录: %s", t.CompletedItems, t.TotalItems, remotePath)
				} else {
					detail = "上传目录: " + remotePath
				}
			} else {
				if t.TotalItems > 0 {
					detail = fmt.Sprintf("完成部数: %d/%d\n输出目录: %s\n上传目录: 仅保留本地（未上传云端）", t.CompletedItems, t.TotalItems, t.OutputPath)
				} else {
					detail = fmt.Sprintf("输出文件: %s\n上传目录: 仅保留本地（未上传云端）", t.OutputPath)
				}
			}
			if t.DurationSec > 0 {
				detail += "\n总耗时: " + FormatDurationCN(t.DurationSec)
			}
			eventLevel := eventlog.LevelSuccess
			doneTitle := fmt.Sprintf("Jasna 视频修复完成 · %s", label)
			if isTrial {
				doneTitle = fmt.Sprintf("Jasna 试用测速完成 · %s", label)
			} else if isLocalOnly {
				eventLevel = eventlog.LevelWarning
				doneTitle = fmt.Sprintf("⚠️ [仅保留本地] Jasna 视频修复完成 · %s", label)
			}
			if hook != nil {
				hook(eventlog.Entry{
					Level:     eventLevel,
					Category:  eventlog.CategoryJasna,
					Action:    "jasna.done",
					Title:     doneTitle,
					Detail:    detail,
					Session:   session,
					TargetID:  t.ID,
					TargetTab: "jasna",
				})
			}
			if m.notifier != nil {
				doneKind := "done"
				if isTrial {
					doneKind = "trial_done"
				} else if isLocalOnly {
					doneKind = "done_local_only"
				}
				doneSent := m.notifier.NotifyJasnaEvent(doneKind, session, t.ID, label, detail)
				if !isTrial && remotePath != "" && !doneSent {
					m.notifier.NotifyJasnaEvent("uploaded", session, t.ID, label, remotePath)
				}
			}
		} else {
			errDetail := t.Error
			if errDetail == "" {
				errDetail = fmt.Sprintf("退出码 %d", t.ExitCode)
			}
			if t.DurationSec > 0 {
				errDetail += " (耗时 " + FormatDurationCN(t.DurationSec) + ")"
			}
			failTitle := fmt.Sprintf("Jasna 任务失败 · %s", label)
			if isTrial {
				failTitle = fmt.Sprintf("Jasna 试用测速失败 · %s", label)
			}
			if hook != nil {
				hook(eventlog.Entry{
					Level:     eventlog.LevelError,
					Category:  eventlog.CategoryJasna,
					Action:    "jasna.failed",
					Title:     failTitle,
					Detail:    errDetail,
					Session:   session,
					TargetID:  t.ID,
					TargetTab: "jasna",
				})
			}
			if m.notifier != nil {
				failKind := "failed"
				if isTrial {
					failKind = "trial_failed"
				}
				m.notifier.NotifyJasnaEvent(failKind, session, t.ID, label, errDetail)
			}
		}
	}
}

func (m *Manager) fetchRemoteTaskLogs(ctx context.Context, session, taskID string, tailLines int) (*TaskLogsResponse, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if !reTaskID.MatchString(taskID) {
		return nil, errors.New("无效的任务 ID")
	}
	tailLines = NormalizeLogTailLines(tailLines)

	res, err := m.execWorker(ctx, session, []string{
		"task-logs",
		"--task-id", taskID,
		"--tail", fmt.Sprintf("%d", tailLines),
	}, nil, 15)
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
					LogText:       ClampTailLogText(raw.LogText, tailLines),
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

	_, err := m.execWorker(ctx, session, []string{
		"confirm",
		"--task-id", taskID,
		"--answer", ans,
	}, nil, 15)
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

	cfg := m.sessionJasnaConfig(session)
	maxConc := effectiveMaxConcurrent(cfg)
	res, err := m.execWorker(ctx, session, []string{
		"queue-start",
		"--task-id", taskID,
		"--jasna-root", cfg.JasnaRoot,
		"--max-conc", fmt.Sprintf("%d", maxConc),
	}, nil, 30)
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
	poolID := updated.PoolTaskID
	if poolID == "" {
		poolID = m.resolveOwnerPoolTaskID("", session, taskID)
	}
	m.ClearSyncedTaskLog(poolID, session, taskID)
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
	cfg := m.sessionJasnaConfig(session)
	maxConc := effectiveMaxConcurrent(cfg)
	_, err := m.execWorker(ctx, session, []string{
		"task-cancel",
		"--task-id", taskID,
		"--jasna-root", cfg.JasnaRoot,
		"--max-conc", fmt.Sprintf("%d", maxConc),
	}, nil, 25)
	if err == nil {
		if m.taskStore != nil {
			m.taskStore.MarkCancelled(session, taskID, time.Now())
		}
		m.markOverviewStaleAndRefresh(session, nil)
	}
	return err
}

// CancelDeploy terminates an active Jasna deployment on the remote node (or resets local deploy state if unreachable)
// so the node can recover immediately from device reboots or network disconnects.
func (m *Manager) CancelDeploy(ctx context.Context, session string) (*DeployStatus, bool, error) {
	session = strings.TrimSpace(session)
	if session == "" {
		return nil, false, errors.New("节点会话标识不能为空")
	}
	canon := canonicalSessionKey(session)

	m.mu.Lock()
	delete(m.pendingDeploys, session)
	if canon != "" && canon != session {
		delete(m.pendingDeploys, canon)
	}
	m.mu.Unlock()

	applyLocalCancel := func(stepLabel, errMsg string, parsed *DeployStatus) *DeployStatus {
		now := time.Now().UTC()
		var nextDeploy *DeployStatus
		var broadcastOv *DeviceOverview

		m.mu.Lock()
		var existing *DeployStatus
		if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
			existing = ce.data.Deploy
		}
		if parsed != nil {
			nextDeploy = cloneDeployStatus(parsed)
			if len(nextDeploy.Stages) == 0 && existing != nil && len(existing.Stages) > 0 {
				nextDeploy.Stages = cloneDeployStatus(existing).Stages
			}
		} else {
			if existing != nil {
				nextDeploy = cloneDeployStatus(existing)
			} else {
				nextDeploy = &DeployStatus{
					TmuxSession: deployTmuxName,
					TabID:       deployTabID,
				}
			}
			markServerDeployInterrupted(nextDeploy, stepLabel, errMsg, now)
		}
		if nextDeploy.TmuxSession == "" {
			nextDeploy.TmuxSession = deployTmuxName
		}
		if nextDeploy.TabID == "" {
			nextDeploy.TabID = deployTabID
		}
		nextDeploy.TmuxAlive = false

		if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
			cloned := cloneOverview(ce.data)
			cloned.Deploy = cloneDeployStatus(nextDeploy)
			cloned.Env.InstallLocked = false
			ce.data = cloned
			ce.fetchedAt = time.Time{}
			m.overviewCache[session] = ce
			broadcastOv = m.cloneOverviewWithQuotaLocked(session, cloned)
		}
		hub := m.streamHubs[session]
		m.mu.Unlock()

		if hub != nil && broadcastOv != nil {
			hub.broadcast(SessionStreamEvent{Type: "overview", Overview: broadcastOv})
		}
		if m.scheduler != nil && broadcastOv != nil {
			m.scheduler.SyncNodeOverview(session, broadcastOv)
		}
		m.maybeNotifyActivityChanged(session)
		m.EmitTaskPoolSnapshot()
		return cloneDeployStatus(nextDeploy)
	}

	if err := m.requireOnlineSession(session); err != nil {
		st := applyLocalCancel("部署已强制重置", "节点当前离线或网络断开，已强制重置本地部署状态；恢复连接后可重新部署", nil)
		return st, false, nil
	}

	cfg := m.sessionJasnaConfig(session)
	maxConc := effectiveMaxConcurrent(cfg)
	res, err := m.execWorker(ctx, session, []string{
		"deploy-cancel",
		"--jasna-root", cfg.JasnaRoot,
		"--max-conc", fmt.Sprintf("%d", maxConc),
	}, nil, 25)
	if err != nil {
		if strings.Contains(err.Error(), "unknown subcommand") {
			_ = m.KillTmuxSession(ctx, session, deployTabID)
			m.markWorkerUpgradeMandatory(session, "终止部署需要新版 Worker，将在满足条件后自动升级")
			st := applyLocalCancel("部署已手动终止", "已终止旧版 Worker 部署进程并重置部署状态（建议升级 Worker）", nil)
			m.markOverviewStaleAndRefresh(session, nil)
			return st, true, nil
		}
		st := applyLocalCancel("部署已强制重置", "远端节点无响应或网络已断开，已强制重置部署状态；待节点恢复连接后可重新部署", nil)
		return st, false, nil
	}

	var parsed *DeployStatus
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, deployCancelSentinel); idx >= 0 {
			payload := strings.TrimSpace(line[idx+len(deployCancelSentinel):])
			var st DeployStatus
			if json.Unmarshal([]byte(payload), &st) == nil {
				parsed = &st
				break
			}
		}
	}
	st := applyLocalCancel("部署已手动终止", "用户手动终止部署（可从中断阶段继续或重新部署）", parsed)
	m.markOverviewStaleAndRefresh(session, nil)
	return st, true, nil
}

// KillTmuxSession terminates a managed cw_* tmux (or screen) background terminal session on the target node
// and immediately removes it from the cached DeviceOverview / SSE stream.
func (m *Manager) KillTmuxSession(ctx context.Context, session, tabID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	tabID = strings.TrimSpace(tabID)
	if !reTmuxTabID.MatchString(tabID) {
		return errors.New("无效的终端会话 ID")
	}
	tmuxName := "cw_" + tabID

	execCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	if m.isTransportReadyForSession(session) {
		cmd := fmt.Sprintf(
			`S=%q; if command -v tmux >/dev/null 2>&1 && tmux has-session -t "=$S" 2>/dev/null; then tmux kill-session -t "=$S"; fi; if command -v screen >/dev/null 2>&1; then screen -S "$S" -X quit >/dev/null 2>&1 || true; fi`,
			tmuxName,
		)
		_, stderr, err := m.execRemoteShell(execCtx, session, cmd, nil)
		if err != nil {
			msg := strings.TrimSpace(stderr)
			if msg != "" {
				return fmt.Errorf("关闭终端会话 %s 失败: %s: %w", tabID, msg, err)
			}
			return fmt.Errorf("关闭终端会话 %s 失败: %w", tabID, err)
		}
	} else {
		if nk, err := nodes.ParseNodeKey(session); err == nil && (nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH) {
			return fmt.Errorf("节点 %s 传输通道不可用", session)
		}
		if m.runner == nil {
			return errors.New("未配置远端执行通道")
		}
		ref, refErr := m.parseSessionRef(session)
		if refErr != nil {
			return refErr
		}
		pyScript := fmt.Sprintf(`import shutil, subprocess
name = %q
if shutil.which("tmux"):
    chk = subprocess.run(["tmux", "has-session", "-t", "=" + name], capture_output=True)
    if chk.returncode == 0:
        res = subprocess.run(["tmux", "kill-session", "-t", "=" + name], capture_output=True, text=True)
        if res.returncode != 0:
            raise RuntimeError((res.stderr or res.stdout or "").strip() or f"tmux kill-session exited with {res.returncode}")
if shutil.which("screen"):
    subprocess.run(["screen", "-S", name, "-X", "quit"], capture_output=True)
`, tmuxName)
		if _, err := m.runner.Run(execCtx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(pyScript)}, "exec", "-s", ref.SessionName, "--timeout", "15"); err != nil {
			return err
		}
	}

	var broadcastOv *DeviceOverview
	m.mu.Lock()
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		cloned := cloneOverview(ce.data)
		filtered := make([]TmuxSessionInfo, 0, len(cloned.TmuxSessions))
		for _, ts := range cloned.TmuxSessions {
			if ts.TabID == tabID || ts.Name == tmuxName {
				continue
			}
			filtered = append(filtered, ts)
		}
		cloned.TmuxSessions = filtered
		ce.data = cloned
		ce.fetchedAt = time.Time{}
		m.overviewCache[session] = ce
		broadcastOv = cloneOverview(cloned)
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if hub != nil {
		if broadcastOv != nil {
			hub.broadcast(SessionStreamEvent{Type: "overview", Overview: broadcastOv})
		}
		hub.nudge()
	}
	m.markOverviewStaleAndRefresh(session, nil)
	return nil
}

// DeleteTask deletes a finished/cancelled/failed/local_only task record and logs without deleting output video files.
func (m *Manager) DeleteTask(ctx context.Context, session, taskID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return errors.New("无效的任务 ID")
	}

	res, err := m.execWorker(ctx, session, []string{
		"task-delete",
		"--task-id", taskID,
	}, nil, 25)
	if err != nil {
		return err
	}
	if !strings.Contains(res.Stdout, "__TASK_DELETE_OK__") {
		return errors.New("删除任务记录失败，未收到远端确认")
	}

	var broadcastOv *DeviceOverview
	m.mu.Lock()
	delete(m.notified, session+":"+taskID)
	if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
		cloned := cloneOverview(ce.data)
		filtered := make([]TaskStatus, 0, len(cloned.Tasks))
		for _, t := range cloned.Tasks {
			if t.ID != taskID {
				filtered = append(filtered, t)
			}
		}
		cloned.Tasks = filtered
		maxConc := cloned.MaxConcurrent
		if maxConc <= 0 && m.store != nil {
			maxConc = effectiveMaxConcurrent(m.sessionJasnaConfig(session))
		}
		recomputeOverviewTaskStats(cloned, maxConc)
		ce.data = cloned
		ce.fetchedAt = time.Time{}
		m.overviewCache[session] = ce
		broadcastOv = cloneOverview(cloned)
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if m.taskStore != nil {
		m.taskStore.Delete(session, taskID)
	}
	m.ClearSyncedTaskLog("", session, taskID)
	if hub != nil {
		if broadcastOv != nil {
			hub.broadcast(SessionStreamEvent{Type: "overview", Overview: broadcastOv})
		}
		hub.nudge()
	}
	m.refreshOverviewAsync(session)
	return nil
}

// ResumeTask resumes a failed or cancelled Jasna task in-place inside its existing work directory and .jasna-resume cache.
func (m *Manager) ResumeTask(ctx context.Context, session, taskID string) (*TaskStatus, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return nil, errors.New("无效的续传任务 ID")
	}

	cfg := m.sessionJasnaConfig(session)
	maxConc := effectiveMaxConcurrent(cfg)
	res, err := m.execWorker(ctx, session, []string{
		"queue-resume",
		"--task-id", taskID,
		"--jasna-root", cfg.JasnaRoot,
		"--max-conc", fmt.Sprintf("%d", maxConc),
	}, nil, 30)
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
	poolID := updated.PoolTaskID
	if poolID == "" {
		poolID = m.resolveOwnerPoolTaskID("", session, taskID)
	}
	m.ClearSyncedTaskLog(poolID, session, taskID)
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

	res, err := m.execWorker(ctx, session, []string{"queue-reorder"}, cleaned, 30)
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

	var broadcastOv *DeviceOverview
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
			maxConc = effectiveMaxConcurrent(m.sessionJasnaConfig(session))
		}
		recomputeOverviewTaskStats(cloned, maxConc)
		ce.data = cloned
		ce.fetchedAt = time.Time{}
		m.overviewCache[session] = ce
		broadcastOv = cloneOverview(cloned)
	}
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if m.taskStore != nil {
		m.taskStore.UpdateWaitingOrders(session, orderMap)
	}
	if hub != nil {
		if broadcastOv != nil {
			hub.broadcast(SessionStreamEvent{Type: "overview", Overview: broadcastOv})
		}
		hub.nudge()
	}

	m.refreshOverviewAsync(session)
	return ordered, nil
}

type resolvedSessionUpload struct {
	AutoUpload     bool
	UploadMode     string
	DriveDest      string
	LocalCopyDir   string
	UploadSuffix   string
	DriveChunkSize string
	DriveTransfers int
}

func resolveEffectiveSessionUpload(session string, cfg config.JasnaConfig) resolvedSessionUpload {
	isNonColab := false
	if nk, err := nodes.ParseNodeKey(session); err == nil && (nk.Provider == nodes.ProviderSSH || nk.Provider == nodes.ProviderLocal) {
		isNonColab = true
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.UploadMode))
	autoUpload := cfg.AutoUpload
	if !autoUpload || mode == "" || mode == "none" {
		autoUpload = false
		mode = "none"
	}
	if isNonColab && mode == "drive_mount" {
		autoUpload = false
		mode = "none"
	}

	var driveDest, localCopyDir string
	switch mode {
	case "drive_mount":
		driveDest = strings.TrimSpace(cfg.DriveMountDir)
	case "rclone":
		driveDest = strings.TrimSpace(cfg.DriveDest)
	case "local_dir":
		workDir := strings.TrimSpace(cfg.WorkDir)
		if workDir == "" {
			if isNonColab {
				workDir = config.DefaultNonColabWorkDir
			} else {
				workDir = config.DefaultColabWorkDir
			}
		}
		localCopyDir = config.ResolveUnderWorkDir(cfg.LocalCopyDir, workDir, config.DefaultArchiveSubdir)
	default:
		autoUpload = false
		mode = "none"
	}

	return resolvedSessionUpload{
		AutoUpload:     autoUpload,
		UploadMode:     mode,
		DriveDest:      driveDest,
		LocalCopyDir:   localCopyDir,
		UploadSuffix:   strings.TrimSpace(cfg.UploadSuffix),
		DriveChunkSize: strings.TrimSpace(cfg.DriveChunkSize),
		DriveTransfers: cfg.DriveTransfers,
	}
}

// SyncActiveTasksUploadConfig pushes the session's current effective upload target to active/waiting tasks on the node.
func (m *Manager) SyncActiveTasksUploadConfig(ctx context.Context, session string) ([]string, error) {
	if m == nil {
		return nil, nil
	}
	if err := m.requireOnlineSession(session); err != nil {
		return nil, nil
	}
	if nk, err := nodes.ParseNodeKey(session); err == nil && (nk.Provider == nodes.ProviderLocal || nk.Provider == nodes.ProviderSSH) {
		if !m.isTransportReadyForSession(session) {
			return nil, nil
		}
	}

	eff := resolveEffectiveSessionUpload(session, m.sessionJasnaConfig(session))
	payload := map[string]any{
		"auto_upload":      eff.AutoUpload,
		"upload_mode":      eff.UploadMode,
		"drive_dest":       eff.DriveDest,
		"local_copy_dir":   eff.LocalCopyDir,
		"upload_suffix":    eff.UploadSuffix,
		"drive_chunk_size": eff.DriveChunkSize,
		"drive_transfers":  eff.DriveTransfers,
	}

	syncCtx := ctx
	if syncCtx == nil {
		syncCtx = context.Background()
	}
	var cancel context.CancelFunc
	if dl, hasDL := syncCtx.Deadline(); !hasDL || time.Until(dl) > 8*time.Second {
		syncCtx, cancel = context.WithTimeout(syncCtx, 8*time.Second)
		defer cancel()
	}

	res, err := m.execWorker(syncCtx, session, []string{"task-update-upload"}, payload, 15)
	if err != nil {
		return nil, err
	}

	var updatedIDs []string
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, uploadUpdateSentinel); idx >= 0 {
			raw := strings.TrimSpace(line[idx+len(uploadUpdateSentinel):])
			if raw != "" {
				if uErr := json.Unmarshal([]byte(raw), &updatedIDs); uErr == nil {
					break
				}
			}
		}
	}

	if len(updatedIDs) > 0 {
		idSet := make(map[string]struct{}, len(updatedIDs))
		for _, id := range updatedIDs {
			idSet[id] = struct{}{}
		}
		var broadcastOv *DeviceOverview
		m.mu.Lock()
		if ce, ok := m.overviewCache[session]; ok && ce.data != nil {
			cloned := cloneOverview(ce.data)
			changed := false
			for i := range cloned.Tasks {
				if _, hit := idSet[cloned.Tasks[i].ID]; hit {
					cloned.Tasks[i].AutoUpload = eff.AutoUpload
					cloned.Tasks[i].UploadMode = eff.UploadMode
					cloned.Tasks[i].DriveDest = eff.DriveDest
					cloned.Tasks[i].LocalCopyDir = eff.LocalCopyDir
					cloned.Tasks[i].UploadSuffix = eff.UploadSuffix
					changed = true
				}
			}
			if changed {
				ce.data = cloned
				ce.fetchedAt = time.Time{}
				m.overviewCache[session] = ce
				broadcastOv = cloneOverview(cloned)
			}
		}
		hub := m.streamHubs[session]
		m.mu.Unlock()

		if m.taskStore != nil {
			m.taskStore.UpdateTasksUploadConfig(session, updatedIDs, eff.AutoUpload, eff.UploadMode, eff.DriveDest, eff.LocalCopyDir, eff.UploadSuffix)
		}
		if broadcastOv != nil && m.scheduler != nil {
			m.scheduler.SyncNodeOverview(session, broadcastOv)
		}
		if hub != nil {
			if broadcastOv != nil {
				hub.broadcast(SessionStreamEvent{Type: "overview", Overview: broadcastOv})
			}
			hub.nudge()
		}
		m.refreshOverviewAsync(session)
	}
	return updatedIDs, nil
}

// SyncActiveTasksUploadConfigAsync triggers SyncActiveTasksUploadConfig in the background for a single session.
func (m *Manager) SyncActiveTasksUploadConfigAsync(session string) {
	if m == nil || strings.TrimSpace(session) == "" {
		return
	}
	m.GoBackground(func(ctx context.Context) {
		syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := m.SyncActiveTasksUploadConfig(syncCtx, session); err != nil && m.logger != nil {
			m.logger.Warn("sync active tasks upload config failed", "session", session, "err", err)
		}
	})
}

// SyncAllOnlineActiveTasksUploadConfigAsync pushes updated global upload defaults to all online sessions.
func (m *Manager) SyncAllOnlineActiveTasksUploadConfigAsync() {
	if m == nil {
		return
	}
	sessions := m.collectOnlineSessionKeys()
	if len(sessions) == 0 {
		return
	}
	m.GoBackground(func(ctx context.Context) {
		var wg sync.WaitGroup
		for _, sess := range sessions {
			s := sess
			wg.Add(1)
			go func() {
				defer wg.Done()
				syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				if _, err := m.SyncActiveTasksUploadConfig(syncCtx, s); err != nil && m.logger != nil {
					m.logger.Warn("sync active tasks upload config failed", "session", s, "err", err)
				}
			}()
		}
		wg.Wait()
	})
}

// RetryUpload re-runs Google Drive upload for an existing finished output file without re-running LTX inference.
func (m *Manager) RetryUpload(ctx context.Context, session, taskID string) error {
	if err := m.requireOnlineSession(session); err != nil {
		return err
	}
	if !reTaskID.MatchString(taskID) || taskID == "deploy" {
		return errors.New("无效的任务 ID")
	}

	cfg := m.sessionJasnaConfig(session)
	maxConc := effectiveMaxConcurrent(cfg)
	eff := resolveEffectiveSessionUpload(session, cfg)
	nodeHome := m.sessionNodeHome(session)
	jasnaRoot := strings.TrimRight(config.ExpandUnixTilde(strings.TrimSpace(cfg.JasnaRoot), nodeHome), "/")
	localCopyDir := config.ExpandUnixTilde(strings.TrimSpace(eff.LocalCopyDir), nodeHome)

	payload := map[string]any{
		"task_id":          taskID,
		"jasna_root":       jasnaRoot,
		"max_concurrent":   maxConc,
		"upload_mode":      eff.UploadMode,
		"upload_suffix":    eff.UploadSuffix,
		"drive_dest":       eff.DriveDest,
		"local_copy_dir":   localCopyDir,
		"rclone_config":    cfg.RcloneConfig,
		"drive_chunk_size": eff.DriveChunkSize,
		"drive_transfers":  eff.DriveTransfers,
	}

	res, err := m.execWorker(ctx, session, []string{"retry-upload-start"}, payload, 25)
	if err != nil {
		return err
	}
	if !strings.Contains(res.Stdout, "__RETRY_UPLOAD_STARTED__") {
		return errors.New("启动重试上传失败")
	}
	m.ClearSyncedTaskLog(m.findPoolTaskIDForRemote(session, taskID), session, taskID)
	m.watchSession(session)
	m.markOverviewStaleAndRefresh(session, nil)
	return nil
}

// Preflight runs deep environment readiness diagnostics (OS, privileges/sudo, GPU driver >= 580,
// libcuda, NVENC, system dependencies, disk space, GitHub reachability, Jasna installation/activation).
func (m *Manager) Preflight(ctx context.Context, session string, force bool) (*PreflightReport, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	const preflightTTL = 30 * time.Second
	if !force {
		m.mu.Lock()
		ce, ok := m.preflightCache[session]
		m.mu.Unlock()
		if ok && ce.data != nil && time.Since(ce.fetchedAt) < preflightTTL {
			cp := *ce.data
			if ce.data.GPUs != nil {
				cp.GPUs = append([]GPUDeviceInfo(nil), ce.data.GPUs...)
			}
			if ce.data.RcloneRemotes != nil {
				cp.RcloneRemotes = append([]string(nil), ce.data.RcloneRemotes...)
			}
			if ce.data.WeightsPresent != nil {
				cp.WeightsPresent = append([]string(nil), ce.data.WeightsPresent...)
			}
			if ce.data.WeightsMissing != nil {
				cp.WeightsMissing = append([]string(nil), ce.data.WeightsMissing...)
			}
			if ce.data.WeightsPartial != nil {
				cp.WeightsPartial = append([]string(nil), ce.data.WeightsPartial...)
			}
			if ce.data.Checks != nil {
				cp.Checks = append([]PreflightCheck(nil), ce.data.Checks...)
			}
			return &cp, nil
		}
	}

	cfg := m.sessionJasnaConfig(session)
	workDir, jasnaRoot, downloadDir, outputDir := m.sessionNodePaths(session)
	jasnaRoot = strings.TrimRight(jasnaRoot, "/")
	if jasnaRoot == "" {
		jasnaRoot = strings.TrimRight(cfg.JasnaRoot, "/")
	}
	home := m.sessionNodeHome(session)
	expandNode := func(p string) string {
		trimmed := strings.TrimRight(strings.TrimSpace(p), "/")
		if trimmed == "" || home == "" {
			return trimmed
		}
		return strings.TrimRight(config.ExpandUnixTilde(trimmed, home), "/")
	}
	localCopyDir := expandNode(config.ResolveUnderWorkDir(cfg.LocalCopyDir, workDir, config.DefaultArchiveSubdir))
	httpProxy, httpsProxy, noProxy := m.sessionNodeProxyEnv(session)
	model := strings.TrimSpace(cfg.DefaultModel)
	if model == "" {
		model = "ltx-undistilled"
	}
	preflightPayload := map[string]any{
		"jasna_root":      jasnaRoot,
		"work_dir":        workDir,
		"download_dir":    downloadDir,
		"output_dir":      outputDir,
		"local_copy_dir":  localCopyDir,
		"drive_mount_dir": strings.TrimSpace(cfg.DriveMountDir),
		"upload_mode":     strings.TrimSpace(cfg.UploadMode),
		"model":           model,
		"ltx_fast":        cfg.LTXFast,
		"ltx_vae_encoder": strings.TrimSpace(cfg.LTXVAEEncoder),
		"ltx_vae_decoder": strings.TrimSpace(cfg.LTXVAEDecoder),
	}
	if httpProxy != "" {
		preflightPayload["http_proxy"] = httpProxy
	}
	if httpsProxy != "" {
		preflightPayload["https_proxy"] = httpsProxy
	}
	if noProxy != "" {
		preflightPayload["no_proxy"] = noProxy
	}

	args := []string{
		"preflight",
		"--jasna-root", jasnaRoot,
		"--work-dir", workDir,
	}
	res, err := m.execWorker(ctx, session, args, preflightPayload, 35)
	if err != nil {
		return nil, err
	}

	var report PreflightReport
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, preflightSentinel); idx >= 0 {
			rawJSON := strings.TrimSpace(line[idx+len(preflightSentinel):])
			if jErr := json.Unmarshal([]byte(rawJSON), &report); jErr == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("未收到有效的节点环境预检报告")
	}

	report.Session = session
	report.NodeKey = session
	if nk, pErr := nodes.ParseNodeKey(session); pErr == nil {
		report.Provider = string(nk.Provider)
	}
	if report.GPUs == nil {
		report.GPUs = []GPUDeviceInfo{}
	}
	if report.Checks == nil {
		report.Checks = []PreflightCheck{}
	}

	m.mu.Lock()
	if m.preflightCache == nil {
		m.preflightCache = make(map[string]preflightCacheEntry)
	}
	cached := report
	m.preflightCache[session] = preflightCacheEntry{
		data:      &cached,
		fetchedAt: time.Now(),
	}
	m.mu.Unlock()

	return &report, nil
}

// UpgradeWorker atomically updates worker metadata and ensures the latest colab-worker binary is active.
// Running native colab-worker tasks are unaffected by atomic binary replacement and are allowed.
func (m *Manager) UpgradeWorker(ctx context.Context, session string) (*WorkerUpgradeResult, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	if err := m.ensureWorkerWithOptions(ctx, session, true); err != nil {
		return nil, err
	}

	cfg := m.sessionJasnaConfig(session)
	res, err := m.execWorker(ctx, session, []string{
		"upgrade-worker",
		"--jasna-root", cfg.JasnaRoot,
		"--worker-sha", workerbin.SHA256(),
	}, nil, 30)
	if err != nil {
		return nil, err
	}

	var out WorkerUpgradeResult
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, upgradeSentinel); idx >= 0 {
			if jErr := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(upgradeSentinel):])), &out); jErr == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("升级为 Worker 控制失败，未收到远端确认响应")
	}

	m.mu.Lock()
	delete(m.workerUpgradePending, session)
	delete(m.workerUpgradeMandatory, session)
	delete(m.workerManualHeld, session)
	delete(m.envCompatCache, session)
	m.workerReady[session] = workerbin.SHA256()
	hub := m.streamHubs[session]
	m.mu.Unlock()

	if hub != nil {
		hub.interruptStream()
	}
	m.markOverviewStaleAndRefresh(session, nil)
	return &out, nil
}

var reJasnaSemver = regexp.MustCompile(`v?\d+\.\d+\.\d+`)

func sanitizeJasnaVersion(raw string) string {
	var fallback string
	for _, ln := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		clean := strings.TrimSpace(ln)
		if clean == "" {
			continue
		}
		low := strings.ToLower(clean)
		if strings.Contains(low, "checking the installation") || strings.Contains(low, "checking installation") {
			continue
		}
		for _, prefix := range []string{"jasna:", "jasna "} {
			if strings.HasPrefix(strings.ToLower(clean), prefix) {
				clean = strings.TrimSpace(clean[len(prefix):])
				break
			}
		}
		if clean == "" {
			continue
		}
		if len([]rune(clean)) > 64 {
			clean = string([]rune(clean)[:64])
		}
		if reJasnaSemver.MatchString(clean) {
			return clean
		}
		if fallback == "" {
			fallback = clean
		}
	}
	return fallback
}

func hasActiveLTXRunTask(tasks []TaskStatus) bool {
	for _, t := range tasks {
		if !t.TmuxAlive || t.Mode != "run" || !strings.HasPrefix(strings.ToLower(t.Model), "ltx") {
			continue
		}
		switch t.Stage {
		case "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
			return true
		}
	}
	return false
}

// probeLegacyEnvCompat performs a cached, strictly read-only probe of jasna --version and --activation-status
// separating stdout from stderr so pre-upgrade / deferred workers accurately display version and activation state.
func (m *Manager) probeLegacyEnvCompat(ctx context.Context, session, jasnaRoot string) (version string, activated bool, ok bool) {
	if strings.TrimSpace(jasnaRoot) == "" {
		jasnaRoot = "/root/jasna-pipeline"
	}
	m.mu.Lock()
	if ce, exists := m.envCompatCache[session]; exists {
		ttl := 15 * time.Second
		if ce.activated {
			ttl = 60 * time.Second
		}
		if time.Since(ce.fetchedAt) < ttl {
			m.mu.Unlock()
			return ce.jasnaVersion, ce.activated, true
		}
	}
	m.mu.Unlock()

	py := fmt.Sprintf(`import json, os, subprocess
_root = %q
_cur = os.path.join(_root, "current")
_bin = os.path.join(_cur, "jasna")
if not (os.path.isfile(_bin) and os.access(_bin, os.X_OK)):
    print(%q + "{}")
else:
    _env = dict(os.environ)
    for _k in ("PYTHONPATH", "PYTHONHOME", "LD_PRELOAD", "JASNA_LICENSE_CODE"):
        _env.pop(_k, None)
    if "/usr/lib64-nvidia" in _env.get("LD_LIBRARY_PATH", "") and (
        os.path.exists("/usr/lib64/nvidia/libcuda.so.1")
        or os.path.exists("/usr/lib/x86_64-linux-gnu/libcuda.so.1")
    ):
        _env.pop("LD_LIBRARY_PATH", None)
    _canonical_cfg = os.path.expanduser(os.environ.get("JASNA_ONLINE_CONFIG_DIR") or "~/.jasna-studio/config-online")
    _legacy_cfg = os.path.join(_root, "config-online")
    _xdg_default = os.path.expanduser("~/.config")
    _has_canonical = os.path.isdir(_canonical_cfg) and any(True for _, _, _fs in os.walk(_canonical_cfg) if _fs)
    _has_legacy = os.path.isdir(_legacy_cfg) and any(True for _, _, _fs in os.walk(_legacy_cfg) if _fs)
    _has_xdg = os.path.isdir(os.path.join(_xdg_default, "jasna")) and any(True for _, _, _fs in os.walk(os.path.join(_xdg_default, "jasna")) if _fs)
    if _has_canonical:
        _env["XDG_CONFIG_HOME"] = _canonical_cfg
    elif _has_legacy:
        _env["XDG_CONFIG_HOME"] = _legacy_cfg
    elif _has_xdg:
        _env["XDG_CONFIG_HOME"] = _xdg_default
    else:
        _env["XDG_CONFIG_HOME"] = _canonical_cfg
    _ver = ""
    _act = False
    try:
        _vp = subprocess.run([_bin, "--version"], cwd=_cur, env=_env, capture_output=True, text=True, timeout=15)
        for _ln in ((_vp.stdout or "") + "\n" + (_vp.stderr or "")).splitlines():
            _s = _ln.strip()
            if not _s or "checking the installation" in _s.lower() or "checking installation" in _s.lower():
                continue
            _ver = _s[:64]
            break
    except Exception:
        pass
    try:
        _ap = subprocess.run([_bin, "--activation-status"], cwd=_cur, env=_env, capture_output=True, text=True, timeout=25)
        _aout = ((_ap.stdout or "") + "\n" + (_ap.stderr or "")).lower()
        if any(_neg in _aout for _neg in ("not activated", "unactivated", "no license", "invalid license", "license expired")):
            _act = False
        elif any(_pos in _aout for _pos in ("jasna activated", "it checks your license online", "devices in use:", "activated successfully")):
            _act = True
        else:
            _act = (_ap.returncode == 0)
    except Exception:
        pass
    print(%q + json.dumps({"version": _ver, "activated": _act}, ensure_ascii=False))
`, jasnaRoot, envCompatSentinel, envCompatSentinel)

	var stdout string
	var err error
	if m.isSSHReady() {
		stdout, _, err = m.sshPool.Exec(ctx, session, "python3 -", strings.NewReader(py))
	} else if ref, rErr := m.parseSessionRef(session); rErr == nil {
		var res colab.RunResult
		res, err = m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(py)}, "exec", "-s", ref.SessionName, "--timeout", "20")
		stdout = res.Stdout
	} else {
		err = rErr
	}
	if err != nil {
		return "", false, false
	}

	var parsed struct {
		Version   string `json:"version"`
		Activated bool   `json:"activated"`
	}
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, envCompatSentinel); idx >= 0 {
			if jErr := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(envCompatSentinel):])), &parsed); jErr == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return "", false, false
	}
	cleanVer := sanitizeJasnaVersion(parsed.Version)
	m.mu.Lock()
	m.envCompatCache[session] = envCompatCacheEntry{
		jasnaVersion: cleanVer,
		activated:    parsed.Activated,
		fetchedAt:    time.Now(),
	}
	m.mu.Unlock()
	return cleanVer, parsed.Activated, true
}

func (m *Manager) probeSysMetricsCompat(ctx context.Context, session, jasnaRoot, workDir string) (sysMetricsCompatCacheEntry, bool) {
	m.mu.Lock()
	if ce, exists := m.sysMetricsCompatCache[session]; exists && time.Since(ce.fetchedAt) < 5*time.Second {
		m.mu.Unlock()
		return ce, true
	}
	m.mu.Unlock()

	if strings.TrimSpace(jasnaRoot) == "" {
		jasnaRoot = "/root"
	}
	if strings.TrimSpace(workDir) == "" {
		workDir = jasnaRoot
	}
	py := fmt.Sprintf(`import json, os, posixpath, shutil, time
_res = {"cpu_cores": os.cpu_count() or 0, "cpu_usage_percent": 0.0, "ram_used_gb": 0.0, "ram_total_gb": 0.0, "disk_used_gb": 0.0, "disk_total_gb": 0.0, "disk_free_gb": 0.0, "disks": []}
try:
    def _rd():
        with open("/proc/stat") as _f:
            _parts = [int(x) for x in _f.readline().split()[1:]]
        return sum(_parts), (_parts[3] + (_parts[4] if len(_parts) > 4 else 0))
    _t1, _i1 = _rd()
    time.sleep(0.08)
    _t2, _i2 = _rd()
    if _t2 > _t1:
        _res["cpu_usage_percent"] = round(max(0.0, min(100.0, (1.0 - (_i2 - _i1) / (_t2 - _t1)) * 100.0)), 1)
except Exception:
    try:
        if _res["cpu_cores"] > 0:
            _res["cpu_usage_percent"] = round(min(100.0, os.getloadavg()[0] / _res["cpu_cores"] * 100.0), 1)
    except Exception:
        pass
try:
    _mem = {}
    with open("/proc/meminfo") as _f:
        for _l in _f:
            if ":" in _l:
                _k, _v = _l.split(":", 1)
                _mem[_k.strip()] = int(_v.strip().split()[0])
    _tot = _mem.get("MemTotal", 0)
    _avail = _mem.get("MemAvailable", _mem.get("MemFree", 0))
    if _tot > 0:
        _res["ram_total_gb"] = round(_tot / (1024 * 1024), 1)
        _res["ram_used_gb"] = round(max(0, _tot - _avail) / (1024 * 1024), 1)
except Exception:
    pass
try:
    _anchor = "/content" if os.path.exists("/content") else ""
    if not _anchor:
        for _cand in (%q, %q, "/root", "/"):
            _cur = posixpath.normpath(os.path.expanduser(_cand or "/"))
            while _cur and _cur != "/" and not os.path.exists(_cur):
                _cur = posixpath.dirname(_cur)
            if os.path.exists(_cur):
                _anchor = _cur
                if _cur != "/":
                    break
    _tgt = _anchor or "/"
    _du = shutil.disk_usage(_tgt)
    _res["disk_total_gb"] = round(_du.total / (1024**3), 1)
    _res["disk_used_gb"] = round(_du.used / (1024**3), 1)
    _res["disk_free_gb"] = round(_du.free / (1024**3), 1)
    _ignored_fs = {"proc","sysfs","tmpfs","devtmpfs","devpts","cgroup","cgroup2","pstore","securityfs","debugfs","tracefs","configfs","fusectl","mqueue","hugetlbfs","autofs","rpc_pipefs","nfsd","binfmt_misc","bpf","nsfs","efivarfs","squashfs","iso9660","udf","ramfs","swap","fuse.lxcfs","fuse.gvfsd-fuse","fuse.portal","fuse.snapfuse","fuse.vmware-vmblock"}
    _accepted_fs = {"ext2","ext3","ext4","xfs","btrfs","zfs","f2fs","jfs","reiserfs","bcachefs","ntfs","ntfs3","fuseblk","exfat","vfat","nfs","nfs4","cifs","smb3","fuse.sshfs","ceph","glusterfs","lustre","virtiofs","9p"}
    def _unescape(s):
        out = []
        i = 0
        while i < len(s):
            if s[i] == "\\" and i + 3 < len(s) and all(c in "01234567" for c in s[i+1:i+4]):
                out.append(chr(int(s[i+1:i+4], 8)))
                i += 4
            else:
                out.append(s[i])
                i += 1
        return "".join(out)
    def _is_prefix(b, t):
        return t.startswith("/") if b == "/" else (t == b or t.startswith(b + "/"))
    _entries = []
    for _mf in ("/proc/mounts", "/etc/mtab"):
        if os.path.exists(_mf):
            with open(_mf) as _f:
                for _ln in _f:
                    _ps = _ln.strip().split()
                    if len(_ps) >= 3:
                        _entries.append((_unescape(_ps[0]), posixpath.normpath(_unescape(_ps[1])), _ps[2].lower()))
            if _entries:
                break
    _best_hint = ""
    for _, _mp, _ in _entries:
        if _is_prefix(_mp, _tgt) and len(_mp) > len(_best_hint):
            _best_hint = _mp
    _primary_dev = os.stat(_tgt).st_dev
    _dedup = {}
    for _dev, _mp, _fs in _entries:
        _mh = (_best_hint != "" and _mp == _best_hint)
        if _fs in _ignored_fs: continue
        if _fs == "overlay" and _mp not in ("/", "/content") and not _mh: continue
        if any(_dev.startswith(p) for p in ("/dev/loop","/dev/ram","/dev/zram","/dev/sr","/dev/cdrom","/dev/fd")): continue
        if not _mh and (_mp in ("/boot","/snap","/proc","/sys","/dev","/run","/etc/hosts","/etc/hostname","/etc/resolv.conf") or any(_mp.startswith(p) for p in ("/boot/","/snap/","/proc/","/sys/","/dev/","/run/","/var/lib/docker/","/var/lib/containerd/","/var/lib/kubelet/","/var/lib/snapd/","/var/snap/"))): continue
        if not (_dev.startswith("/dev/") or _fs in _accepted_fs or _mp in ("/", "/content") or _mh): continue
        try:
            _mdu = shutil.disk_usage(_mp)
            _mdev = os.stat(_mp).st_dev
        except Exception:
            continue
        if _mdu.total == 0 or (_mdu.total < 100 * 1024 * 1024 and _mdev != _primary_dev and not _mh): continue
        _cdev = os.path.realpath(_dev) if _dev.startswith("/dev/") else _dev
        _key = ("dev:" + _cdev) if _cdev.startswith("/dev/") else (("st_dev:" + str(_mdev)) if _mdev else ("mp:" + _dev + "@" + _mp))
        _item = {"mount_point": _mp, "device": _dev, "fs_type": _fs, "used_gb": round(_mdu.used / (1024**3), 1), "total_gb": round(_mdu.total / (1024**3), 1), "free_gb": round(_mdu.free / (1024**3), 1)}
        _prev = _dedup.get(_key)
        def _prefer(c, e):
            if e is None: return True
            if c == "/" and e != "/": return True
            if e == "/" and c != "/": return False
            cc, ec = _is_prefix(c, _tgt), _is_prefix(e, _tgt)
            if cc != ec: return cc
            return (len(c) < len(e)) if len(c) != len(e) else (c < e)
        if _prev is None or _prefer(_mp, _prev[0]["mount_point"]):
            _dedup[_key] = (_item, _mdev)
    _disks = [v[0] for v in _dedup.values()]
    _pidx = next((i for i, v in enumerate(_dedup.values()) if v[1] == _primary_dev), -1)
    if _pidx < 0:
        _best_l = -1
        for i, d in enumerate(_disks):
            if _is_prefix(d["mount_point"], _tgt) and len(d["mount_point"]) > _best_l:
                _best_l = len(d["mount_point"])
                _pidx = i
    if _pidx >= 0:
        _disks[_pidx]["is_primary"] = True
    elif _du.total > 0:
        _disks.append({"mount_point": _tgt, "used_gb": _res["disk_used_gb"], "total_gb": _res["disk_total_gb"], "free_gb": _res["disk_free_gb"], "is_primary": True})
    _disks.sort(key=lambda d: (0 if d.get("is_primary") else 1, 0 if d["mount_point"] == "/" else 1, d["mount_point"]))
    _res["disks"] = _disks
except Exception:
    pass
print(%q + json.dumps(_res))
`, workDir, jasnaRoot, sysMetricsSentinel)

	var stdout string
	var err error
	if m.isSSHReady() {
		stdout, _, err = m.sshPool.Exec(ctx, session, "python3 -", strings.NewReader(py))
	} else if ref, rErr := m.parseSessionRef(session); rErr == nil {
		var res colab.RunResult
		res, err = m.runner.Run(ctx, colab.RunOptions{AccountID: ref.AccountID, Stdin: strings.NewReader(py)}, "exec", "-s", ref.SessionName, "--timeout", "15")
		stdout = res.Stdout
	} else {
		err = rErr
	}
	if err != nil {
		return sysMetricsCompatCacheEntry{}, false
	}

	var parsed struct {
		CPUCores        int             `json:"cpu_cores"`
		CPUUsagePercent float64         `json:"cpu_usage_percent"`
		RAMUsedGB       float64         `json:"ram_used_gb"`
		RAMTotalGB      float64         `json:"ram_total_gb"`
		DiskUsedGB      float64         `json:"disk_used_gb"`
		DiskTotalGB     float64         `json:"disk_total_gb"`
		DiskFreeGB      float64         `json:"disk_free_gb"`
		Disks           []DiskMountInfo `json:"disks"`
	}
	found := false
	for _, line := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		if idx := strings.Index(line, sysMetricsSentinel); idx >= 0 {
			if jErr := json.Unmarshal([]byte(strings.TrimSpace(line[idx+len(sysMetricsSentinel):])), &parsed); jErr == nil {
				found = true
				break
			}
		}
	}
	if !found {
		return sysMetricsCompatCacheEntry{}, false
	}
	entry := sysMetricsCompatCacheEntry{
		cpuCores:    parsed.CPUCores,
		cpuUsagePct: parsed.CPUUsagePercent,
		ramUsedGB:   parsed.RAMUsedGB,
		ramTotalGB:  parsed.RAMTotalGB,
		diskUsedGB:  parsed.DiskUsedGB,
		diskTotalGB: parsed.DiskTotalGB,
		diskFreeGB:  parsed.DiskFreeGB,
		disks:       parsed.Disks,
		fetchedAt:   time.Now(),
	}
	m.mu.Lock()
	m.sysMetricsCompatCache[session] = entry
	m.mu.Unlock()
	return entry, true
}

func (m *Manager) listKnownSessionKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := make(map[string]struct{})
	var out []string
	for k := range m.overviewCache {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, k)
		}
	}
	for k := range m.watchedSessions {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			out = append(out, k)
		}
	}
	return out
}

// GetTaskPoolSnapshot returns the local multi-node task pool snapshot and node readiness evaluations.
func (m *Manager) GetTaskPoolSnapshot(ctx context.Context) TaskPoolSnapshot {
	if m.scheduler == nil {
		return TaskPoolSnapshot{
			Tasks:     []ManagedTask{},
			Nodes:     []NodeScheduleCandidate{},
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}
	}
	return m.scheduler.BuildSnapshot(ctx)
}

// PublishManagedTasks persists one or more tasks into the local task pool and triggers multi-node dispatch.
func (m *Manager) PublishManagedTasks(ctx context.Context, req PublishTasksRequest) (*PublishTasksResponse, error) {
	if m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.PublishTasks(ctx, req)
}

// GetManagedTask returns a single locally persisted task by ID, falling back to discovered external node tasks.
func (m *Manager) GetManagedTask(id string) (ManagedTask, bool) {
	if m.poolStore != nil {
		if t, ok := m.poolStore.Get(id); ok {
			if m.scheduler != nil {
				m.scheduler.enrichManagedTaskUploadTarget(&t)
			}
			return t, true
		}
	}
	if m.scheduler != nil {
		return m.scheduler.GetExternalTask(id)
	}
	return ManagedTask{}, false
}

// UpdateManagedTask updates mutable fields on a non-running task.
func (m *Manager) UpdateManagedTask(ctx context.Context, id string, req UpdateManagedTaskRequest) (*ManagedTask, error) {
	if m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.UpdateTask(ctx, id, req)
}

// ReorderManagedTasks updates queue order for pending/paused tasks.
func (m *Manager) ReorderManagedTasks(ids []string) ([]string, error) {
	if m.poolStore == nil || m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	ordered, err := m.poolStore.ReorderPending(ids)
	if err != nil {
		return nil, err
	}
	m.scheduler.emitSnapshot(true)
	m.scheduler.Nudge()
	return ordered, nil
}

// PauseManagedTask pauses a pending task in local storage.
func (m *Manager) PauseManagedTask(id string) (*ManagedTask, error) {
	if m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.PauseTask(id)
}

// UnpauseManagedTask resumes a paused task into pending queue.
func (m *Manager) UnpauseManagedTask(id string) (*ManagedTask, error) {
	if m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.UnpauseTask(id)
}

// DispatchNowManagedTask triggers immediate evaluation (and optional node/GPU pinning) for a queued task.
func (m *Manager) DispatchNowManagedTask(ctx context.Context, id string, req DispatchNowRequest) (*ManagedTask, error) {
	if m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.DispatchNow(ctx, id, req)
}

// CancelManagedTask cancels a local pending/paused task or running remote task.
func (m *Manager) CancelManagedTask(ctx context.Context, id string) (*ManagedTask, error) {
	if m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.CancelTask(ctx, id)
}

// RetryManagedTask resumes a failed/cancelled task in-place or re-queues it for multi-node dispatch.
func (m *Manager) RetryManagedTask(ctx context.Context, id string, req RetryManagedTaskRequest) (*ManagedTask, error) {
	if m.scheduler == nil {
		return nil, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.RetryTask(ctx, id, req)
}

// RetryUploadManagedTask proxies retry-upload to the task's assigned node.
func (m *Manager) RetryUploadManagedTask(ctx context.Context, id string) error {
	t, ok := m.GetManagedTask(id)
	if !ok {
		return fmt.Errorf("未找到任务 %q", id)
	}
	if t.AssignedNode == "" || t.RemoteTaskID == "" {
		return errors.New("该任务尚未分配到执行节点")
	}
	return m.RetryUpload(ctx, t.AssignedNode, t.RemoteTaskID)
}

// ConfirmManagedTask sends an interactive confirmation answer to the task's assigned node.
func (m *Manager) ConfirmManagedTask(ctx context.Context, id, answer string) error {
	t, ok := m.GetManagedTask(id)
	if !ok {
		return fmt.Errorf("未找到任务 %q", id)
	}
	if t.AssignedNode == "" || t.RemoteTaskID == "" {
		return errors.New("该任务尚未分配到执行节点")
	}
	return m.SendConfirm(ctx, t.AssignedNode, t.RemoteTaskID, answer)
}

// DeleteManagedTask deletes a finished/failed/cancelled task from local storage.
func (m *Manager) DeleteManagedTask(ctx context.Context, id string) error {
	if m.scheduler == nil {
		return errors.New("多节点调度器未初始化")
	}
	return m.scheduler.DeleteTask(ctx, id)
}

// EvaluateNodeReadiness returns live configuration completeness and overview-sorted readiness across all nodes.
func (m *Manager) EvaluateNodeReadiness(ctx context.Context) []NodeScheduleCandidate {
	if m.scheduler == nil {
		return []NodeScheduleCandidate{}
	}
	return m.scheduler.EvaluateNodesForOverview(ctx)
}

// SetNodeDispatchDisabled toggles whether a compute node accepts new task dispatches.
func (m *Manager) SetNodeDispatchDisabled(ctx context.Context, nodeKey string, disabled bool) (NodeScheduleCandidate, TaskPoolSnapshot, error) {
	if m.scheduler == nil {
		return NodeScheduleCandidate{}, TaskPoolSnapshot{}, errors.New("多节点调度器未初始化")
	}
	return m.scheduler.SetNodeDispatchDisabled(ctx, nodeKey, disabled)
}

// EmitTaskPoolSnapshot immediately pushes an updated multi-node task pool snapshot to SSE subscribers.
func (m *Manager) EmitTaskPoolSnapshot() {
	if m.scheduler != nil {
		m.scheduler.emitSnapshot(true)
	}
}

// NotifyNodesChanged notifies the multi-node scheduler hook that session availability or probe metadata changed.
func (m *Manager) NotifyNodesChanged() {
	if m.scheduler != nil {
		m.scheduler.NotifyNodesChanged()
	}
}

// RefreshAllOnlineOverviewsAsync triggers non-blocking overview refreshes for all enabled online compute nodes.
func (m *Manager) RefreshAllOnlineOverviewsAsync() {
	for _, sess := range m.collectOnlineSessionKeys() {
		if isUnrestrictedNodeKey(sess) && m.canStreamSSHFor(sess) {
			m.EnsurePersistentWatch(sess)
		}
		if !m.IsStreamHealthy(sess) && m.requireOnlineSession(sess) == nil {
			m.refreshOverviewAsync(sess)
		}
	}
}
