package jasna

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/nodes"
)

const (
	schedulerFallbackTick   = 3 * time.Second
	progressPushThrottle    = 800 * time.Millisecond
	maxColabReclaimRequeues = 20
)

// Scheduler orchestrates local-first ManagedTasks across all eligible compute nodes.
type Scheduler struct {
	mgr       *Manager
	poolStore *TaskPoolStore

	mu                sync.Mutex
	inFlight          map[string]int // nodeKey -> reserved dispatching slots
	nodeOfflineStreak map[string]int
	seenOverview      map[string]bool
	externalTasks     map[string]ManagedTask
	lastExternalSig   map[string]string
	onChange          func(TaskPoolSnapshot)
	lastProgressPush  time.Time
	progressTimer     *time.Timer

	nudgeCh  chan struct{}
	stopCh   chan struct{}
	stopOnce sync.Once
	started  bool
	wg       sync.WaitGroup
}

// NewScheduler constructs a multi-node scheduler backed by poolStore.
func NewScheduler(mgr *Manager, poolStore *TaskPoolStore) *Scheduler {
	return &Scheduler{
		mgr:               mgr,
		poolStore:         poolStore,
		inFlight:          make(map[string]int),
		nodeOfflineStreak: make(map[string]int),
		seenOverview:      make(map[string]bool),
		externalTasks:     make(map[string]ManagedTask),
		lastExternalSig:   make(map[string]string),
		nudgeCh:           make(chan struct{}, 1),
		stopCh:            make(chan struct{}),
	}
}

// SetChangeHook registers a callback emitted whenever the task pool snapshot changes.
func (s *Scheduler) SetChangeHook(fn func(TaskPoolSnapshot)) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// Start launches the event-driven and fallback periodic scheduling loop.
func (s *Scheduler) Start() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		select {
		case <-s.stopCh:
			return
		case <-time.After(1200 * time.Millisecond):
		}
		s.runDispatchCycle()

		ticker := time.NewTicker(schedulerFallbackTick)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case <-s.nudgeCh:
				s.runDispatchCycle()
			case <-ticker.C:
				s.runDispatchCycle()
			}
		}
	}()
}

// Shutdown stops the scheduling loop and waits for exit.
func (s *Scheduler) Shutdown() {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		if s.progressTimer != nil {
			s.progressTimer.Stop()
			s.progressTimer = nil
		}
		s.mu.Unlock()
		close(s.stopCh)
	})
	s.wg.Wait()
}

// Nudge wakes up the scheduler immediately to evaluate pending tasks.
func (s *Scheduler) Nudge() {
	select {
	case s.nudgeCh <- struct{}{}:
	default:
	}
}

// ForgetNodeOverview resets first-overview tracking so the next probe for nodeKey pushes an immediate snapshot.
func (s *Scheduler) ForgetNodeOverview(nodeKey string) {
	canon := canonicalSessionKey(nodeKey)
	s.mu.Lock()
	delete(s.seenOverview, nodeKey)
	delete(s.lastExternalSig, nodeKey)
	if canon != "" && canon != nodeKey {
		delete(s.seenOverview, canon)
		delete(s.lastExternalSig, canon)
	}
	s.mu.Unlock()
}

// NotifyNodesChanged triggers a debounced task_pool snapshot broadcast and wakes the scheduler when session availability updates.
func (s *Scheduler) NotifyNodesChanged() {
	s.Nudge()
	s.emitSnapshot(false)
}

func (s *Scheduler) emitSnapshot(immediate bool) {
	s.mu.Lock()
	fn := s.onChange
	if fn == nil {
		s.mu.Unlock()
		return
	}
	if !immediate {
		elapsed := time.Since(s.lastProgressPush)
		if elapsed < progressPushThrottle {
			if s.progressTimer == nil {
				wait := progressPushThrottle - elapsed
				s.progressTimer = time.AfterFunc(wait, func() {
					s.mu.Lock()
					s.progressTimer = nil
					hook := s.onChange
					s.lastProgressPush = time.Now()
					s.mu.Unlock()
					if hook != nil {
						hook(s.BuildSnapshot(context.Background()))
					}
				})
			}
			s.mu.Unlock()
			return
		}
	}
	if s.progressTimer != nil {
		s.progressTimer.Stop()
		s.progressTimer = nil
	}
	s.lastProgressPush = time.Now()
	s.mu.Unlock()

	fn(s.BuildSnapshot(context.Background()))
}

// EvaluateNodes computes current readiness, configuration completeness, slots, and load scores across all nodes.
func (s *Scheduler) EvaluateNodes(ctx context.Context) []NodeScheduleCandidate {
	if s.mgr == nil {
		return []NodeScheduleCandidate{}
	}
	if ctx == nil {
		ctx = context.Background()
	}

	var sessions []colab.SessionInfo
	if s.mgr.nodeReg != nil {
		sessions = s.mgr.nodeReg.CachedNodes()
		s.mgr.nodeReg.EnsureWarmAsync()
	} else {
		for _, key := range s.mgr.listKnownSessionKeys() {
			sessions = append(sessions, colab.SessionInfo{
				Key:    key,
				Name:   key,
				Status: "IDLE",
			})
		}
	}

	// Filter out orphan sessions which cannot be dispatched cleanly.
	activeSessions := make([]colab.SessionInfo, 0, len(sessions))
	for _, sess := range sessions {
		if sess.IsOrphan {
			continue
		}
		activeSessions = append(activeSessions, sess)
	}

	s.mu.Lock()
	inFlightCopy := make(map[string]int, len(s.inFlight))
	for k, v := range s.inFlight {
		inFlightCopy[k] = v
	}
	s.mu.Unlock()

	out := make([]NodeScheduleCandidate, 0, len(activeSessions))
	var needRefresh []string

	for _, sess := range activeSessions {
		nodeKey := strings.TrimSpace(sess.Key)
		if nodeKey == "" {
			nodeKey = sess.Name
		}
		provider := strings.ToLower(strings.TrimSpace(sess.Provider))
		if provider == "" {
			if nk, err := nodes.ParseNodeKey(nodeKey); err == nil {
				provider = string(nk.Provider)
			} else {
				provider = "colab"
			}
		}

		statusUpper := strings.ToUpper(strings.TrimSpace(sess.Status))
		online := statusUpper != "OFFLINE" && statusUpper != "ERROR" && statusUpper != "STOPPED"

		nodeCfg := s.mgr.sessionJasnaConfig(nodeKey)
		nodeWorkDir, _, nodeDownloadDir, nodeOutputDir := s.mgr.sessionNodePaths(nodeKey)
		maxConc := effectiveMaxConcurrent(nodeCfg)
		ov := s.mgr.cachedOverviewClone(nodeKey)

		cand := NodeScheduleCandidate{
			NodeKey:       nodeKey,
			Name:          sess.Name,
			Provider:      provider,
			AccountID:     sess.AccountID,
			AccountName:   sess.AccountName,
			AccountColor:  sess.AccountColor,
			Status:        sess.Status,
			Online:        online,
			WorkDir:       nodeWorkDir,
			DownloadDir:   nodeDownloadDir,
			OutputDir:     nodeOutputDir,
			MaxConcurrent: maxConc,
			InFlightSlots: inFlightCopy[nodeKey],
			GPUCount:      sess.GPUCount,
		}
		if cand.Name == "" {
			cand.Name = nodeKey
		}

		if !online {
			cand.IneligibleReasons = append(cand.IneligibleReasons, "节点离线")
			out = append(out, cand)
			continue
		}

		pendingDeploy := s.mgr.GetPendingDeploy(nodeKey)
		var ovDeploy *DeployStatus
		if ov != nil {
			ovDeploy = ov.Deploy
		}
		effDeploy := resolveEffectiveDeployStatus(pendingDeploy, ovDeploy)
		if effDeploy != nil {
			cand.DeployStage = effDeploy.Stage
			cand.DeployStep = effDeploy.Step
			cand.DeployProgress = effDeploy.Progress
			cand.DeployProgressText = effDeploy.ProgressText
			cand.DeployError = effDeploy.Error
			cand.DeployNeedsConfirm = effDeploy.NeedsConfirm
			cand.DeployBusy = effDeploy.Stage == "queued" || effDeploy.Stage == "deploying"
		}

		if ov == nil {
			cand.OverviewReady = false
			if cand.DeployBusy {
				reason := cand.DeployStep
				if reason == "" {
					reason = "正在后台下发部署"
				}
				cand.IneligibleReasons = append(cand.IneligibleReasons, reason)
			} else if cand.DeployStage == "failed" {
				cand.IneligibleReasons = append(cand.IneligibleReasons, "部署下发失败")
			} else {
				cand.IneligibleReasons = append(cand.IneligibleReasons, "正在探测节点环境")
			}
			needRefresh = append(needRefresh, nodeKey)
			out = append(out, cand)
			continue
		}

		cand.OverviewReady = true
		cand.JasnaInstalled = ov.Env.JasnaInstalled
		cand.JasnaVersion = ov.Env.JasnaVersion
		cand.Activated = ov.Env.Activated
		cand.WorkerVersion = ov.Env.WorkerVersion
		cand.DeployBusy = cand.DeployBusy || ov.Env.InstallLocked
		if ov.Env.InstallLocked && cand.DeployStage == "" {
			cand.DeployStage = "deploying"
		}
		cand.RcloneInstalled = ov.Env.RcloneInstalled
		cand.RcloneReady = ov.Env.RcloneInstalled && (ov.Env.RcloneConfigured || strings.TrimSpace(nodeCfg.RcloneConfig) != "")
		cand.DriveMounted = ov.Env.DriveMounted
		cand.DiskUsedGB = ov.Env.DiskUsedGB
		cand.DiskTotalGB = ov.Env.DiskTotalGB
		cand.DiskFreeGB = ov.Env.DiskFreeGB
		if len(ov.Env.Disks) > 0 {
			cand.Disks = make([]DiskMountInfo, len(ov.Env.Disks))
			copy(cand.Disks, ov.Env.Disks)
		}

		autoUpgrade := false
		if s.mgr.store != nil {
			autoUpgrade = s.mgr.store.Get().Jasna.AutoUpgradeWorker
		}
		cand.SupportsStaging = isWorkerVersionCompatible(ov.Env.WorkerVersion, minWorkerVersionForStaging) || autoUpgrade

		gpus := ov.GPUs
		if len(gpus) == 0 && ov.GPU != nil {
			gpus = []GPUStatus{*ov.GPU}
		}
		cand.GPUs = gpus
		if len(gpus) > 0 {
			cand.GPUCount = len(gpus)
		}
		if cand.GPUCount <= 0 {
			cand.GPUCount = 1
		}

		autoLimit := min(maxConc, max(1, cand.GPUCount))
		cand.AutoDispatchLimit = autoLimit

		activeWorkerCount := 0
		activeWorkerRun := 0
		activeWorkerTrial := 0
		for _, rt := range ov.Tasks {
			if rt.LocalOnly || !isRemoteTaskActive(rt) {
				continue
			}
			activeWorkerCount++
			if strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
				activeWorkerTrial++
			} else {
				activeWorkerRun++
			}
		}

		remoteActive := ov.ActiveTaskCount
		if activeWorkerCount > remoteActive {
			remoteActive = activeWorkerCount
		}
		if ov.Env.ActiveSlots > remoteActive {
			remoteActive = ov.Env.ActiveSlots
		}
		if len(ov.Env.LegacyRunningTasks) > remoteActive {
			remoteActive = len(ov.Env.LegacyRunningTasks)
		}
		cand.ActiveSlots = remoteActive + cand.InFlightSlots
		cand.RunningTaskCount = cand.ActiveSlots
		if cand.RunningTaskCount > 0 {
			baseLabel := "修复中"
			if activeWorkerTrial > 0 && activeWorkerRun == 0 && activeWorkerTrial == cand.RunningTaskCount {
				baseLabel = "测速中"
			}
			if cand.RunningTaskCount > 1 {
				cand.RunningTaskLabel = fmt.Sprintf("%s (%d)", baseLabel, cand.RunningTaskCount)
			} else {
				cand.RunningTaskLabel = baseLabel
			}
		}

		// Base completeness checks
		var trialReasons []string
		if !cand.JasnaInstalled {
			trialReasons = append(trialReasons, "未部署 Jasna")
		}
		if cand.DeployBusy {
			trialReasons = append(trialReasons, "正在部署中")
		}
		cand.EligibleForTrial = cand.Online && cand.OverviewReady && cand.JasnaInstalled && !cand.DeployBusy && len(trialReasons) == 0

		runReasons := append([]string(nil), trialReasons...)
		if cand.JasnaInstalled && !cand.Activated {
			runReasons = append(runReasons, "未在线激活")
		}
		cand.IneligibleReasons = runReasons
		cand.EligibleForRun = cand.Online && cand.OverviewReady && cand.JasnaInstalled && cand.Activated && !cand.DeployBusy && len(runReasons) == 0

		if !cand.JasnaInstalled || cand.DeployBusy {
			cand.FreeSlots = 0
		} else {
			cand.FreeSlots = max(0, autoLimit-cand.ActiveSlots)
		}
		if cand.EligibleForRun && cand.FreeSlots == 0 {
			cand.IneligibleReasons = append(cand.IneligibleReasons, fmt.Sprintf("算力槽位已满 (%d/%d)", cand.ActiveSlots, autoLimit))
		}

		cand.Score = scoreNodeCandidate(cand)
		out = append(out, cand)
	}

	for _, key := range needRefresh {
		if isUnrestrictedNodeKey(key) && s.mgr.canStreamSSHFor(key) {
			s.mgr.EnsurePersistentWatch(key)
		}
		if !s.mgr.IsStreamHealthy(key) && s.mgr.requireOnlineSession(key) == nil {
			s.mgr.refreshOverviewAsync(key)
		}
	}

	return out
}

func scoreNodeCandidate(c NodeScheduleCandidate) float64 {
	if !c.Online || !c.OverviewReady || !c.JasnaInstalled || c.DeployBusy {
		return -1
	}
	bestFreeVRAMGB := 0.0
	bestUtil := 50.0
	if len(c.GPUs) > 0 {
		first := true
		for _, g := range c.GPUs {
			freeGB := max(0, g.MemTotalMB-g.MemUsedMB) / 1024.0
			if first || freeGB > bestFreeVRAMGB || (freeGB == bestFreeVRAMGB && g.UtilPercent < bestUtil) {
				bestFreeVRAMGB = freeGB
				bestUtil = g.UtilPercent
				first = false
			}
		}
	}
	limit := max(1, c.AutoDispatchLimit)
	freeRatio := float64(c.FreeSlots) / float64(limit)
	return float64(c.FreeSlots)*1000.0 + freeRatio*300.0 + bestFreeVRAMGB*5.0 - bestUtil*2.0 - float64(c.ActiveSlots)*150.0
}

func taskRequiresStaging(task ManagedTask) bool {
	if task.InputSource == "url" || task.InputSource == "rclone" {
		return true
	}
	if task.InputItem != nil && (task.InputItem.Source == "url" || task.InputItem.Source == "rclone") {
		return true
	}
	for _, it := range task.InputItems {
		if it.Source == "url" || it.Source == "rclone" {
			return true
		}
	}
	return false
}

func taskUsesNodeLocalInput(task ManagedTask) bool {
	if task.InputSource == "remote" || task.InputSource == "dir" {
		return true
	}
	if task.InputItem != nil && strings.ToLower(strings.TrimSpace(task.InputItem.Source)) == "remote" {
		return true
	}
	for _, it := range task.InputItems {
		if strings.ToLower(strings.TrimSpace(it.Source)) == "remote" {
			return true
		}
	}
	return false
}

func taskRequiresRcloneInput(task ManagedTask) bool {
	if task.InputSource == "rclone" {
		return true
	}
	if task.InputItem != nil && task.InputItem.Source == "rclone" {
		return true
	}
	for _, it := range task.InputItems {
		if it.Source == "rclone" {
			return true
		}
	}
	return false
}

func checkNodeEligibleForTask(cand NodeScheduleCandidate, task ManagedTask, nodeCfg config.JasnaConfig) (bool, string) {
	if !cand.Online {
		return false, "节点离线"
	}
	if !cand.OverviewReady {
		return false, "正在探测节点环境"
	}
	if !cand.JasnaInstalled {
		return false, "未部署 Jasna"
	}
	if cand.DeployBusy {
		return false, "正在部署中"
	}
	if task.Spec.Mode != "trial" && !cand.Activated {
		return false, "未在线激活"
	}
	if taskUsesNodeLocalInput(task) && (task.Dispatch.Mode != DispatchModePinned || cand.NodeKey != task.Dispatch.TargetNode) {
		return false, "节点本地文件/目录任务仅限原指定节点执行"
	}
	if cand.DiskFreeGB > 0 && cand.DiskFreeGB < 5.0 {
		return false, fmt.Sprintf("磁盘空间不足 (%.1f GB)", cand.DiskFreeGB)
	}
	if taskRequiresStaging(task) && !cand.SupportsStaging {
		return false, fmt.Sprintf("需升级 Worker (>= %s)", minWorkerVersionForStaging)
	}
	if taskRequiresRcloneInput(task) && !cand.RcloneReady {
		return false, "rclone 未配置"
	}

	// Resolve effective upload mode for this task on this candidate node.
	effUploadMode := strings.ToLower(strings.TrimSpace(task.Spec.UploadMode))
	if effUploadMode == "" && task.Spec.AutoUpload && task.Spec.Mode == "run" {
		effUploadMode = strings.ToLower(strings.TrimSpace(nodeCfg.UploadMode))
	}
	effAutoUpload := task.Spec.AutoUpload && task.Spec.Mode == "run" && effUploadMode != "" && effUploadMode != "none"
	if effAutoUpload {
		switch effUploadMode {
		case "rclone":
			if !cand.RcloneReady && strings.TrimSpace(nodeCfg.RcloneConfig) == "" {
				return false, "rclone 上传通道未配置"
			}
		case "drive_mount":
			if !cand.DriveMounted {
				return false, "Google Drive 未挂载"
			}
		case "local_dir":
			if strings.TrimSpace(nodeCfg.LocalCopyDir) == "" && strings.TrimSpace(cand.OutputDir) == "" && strings.TrimSpace(nodeCfg.OutputDir) == "" {
				return false, "节点未配置本地输出/归档目录"
			}
		}
	}

	if task.Dispatch.Mode == DispatchModePinned && task.Dispatch.TargetGPU != "" && len(cand.GPUs) > 0 {
		matched := false
		for _, g := range cand.GPUs {
			if fmt.Sprintf("%d", g.Index) == task.Dispatch.TargetGPU {
				matched = true
				break
			}
		}
		if !matched {
			return false, fmt.Sprintf("目标 GPU #%s 不存在", task.Dispatch.TargetGPU)
		}
	}

	if cand.FreeSlots <= 0 {
		return false, fmt.Sprintf("算力槽位已满 (%d/%d)", cand.ActiveSlots, max(1, cand.AutoDispatchLimit))
	}
	return true, ""
}

func filterCandidatesByPolicy(all []NodeScheduleCandidate, policy DispatchPolicy) []NodeScheduleCandidate {
	switch policy.Mode {
	case DispatchModePinned:
		for _, c := range all {
			if c.NodeKey == policy.TargetNode {
				return []NodeScheduleCandidate{c}
			}
		}
		return nil
	case DispatchModePool:
		allowed := make(map[string]struct{}, len(policy.CandidateNodes))
		for _, k := range policy.CandidateNodes {
			allowed[k] = struct{}{}
		}
		var out []NodeScheduleCandidate
		for _, c := range all {
			if _, ok := allowed[c.NodeKey]; ok {
				out = append(out, c)
			}
		}
		return out
	default:
		return all
	}
}

func (s *Scheduler) selectBestNodeForTask(all []NodeScheduleCandidate, task ManagedTask) (chosen *NodeScheduleCandidate, waitReason string) {
	scoped := filterCandidatesByPolicy(all, task.Dispatch)
	if len(scoped) == 0 {
		switch task.Dispatch.Mode {
		case DispatchModePinned:
			return nil, fmt.Sprintf("指定的节点 %q 当前未在线或不存在", task.Dispatch.TargetNode)
		case DispatchModePool:
			return nil, "自定义节点池中的节点均未在线或不存在"
		default:
			return nil, "当前没有可用的在线算力节点，请先接入节点"
		}
	}

	var eligible []NodeScheduleCandidate
	var reasons []string
	allBusyOnly := true

	for _, c := range scoped {
		nodeCfg := s.mgr.sessionJasnaConfig(c.NodeKey)
		ok, reason := checkNodeEligibleForTask(c, task, nodeCfg)
		if ok {
			eligible = append(eligible, c)
		} else {
			if !strings.Contains(reason, "槽位已满") && !strings.Contains(reason, "正在探测") {
				allBusyOnly = false
			}
			reasons = append(reasons, fmt.Sprintf("%s: %s", c.Name, reason))
		}
	}

	if len(eligible) == 0 {
		if allBusyOnly && len(scoped) > 0 {
			return nil, fmt.Sprintf("等待空闲算力槽位（%d 台配置完整节点均在运行中）", len(scoped))
		}
		return nil, "暂无可用节点：" + strings.Join(reasons, "；")
	}

	sort.SliceStable(eligible, func(i, j int) bool {
		if eligible[i].Score != eligible[j].Score {
			return eligible[i].Score > eligible[j].Score
		}
		if eligible[i].ActiveSlots != eligible[j].ActiveSlots {
			return eligible[i].ActiveSlots < eligible[j].ActiveSlots
		}
		// Prefer non-ephemeral nodes when scores tie exactly
		if (eligible[i].Provider != "colab") != (eligible[j].Provider != "colab") {
			return eligible[i].Provider != "colab"
		}
		return eligible[i].NodeKey < eligible[j].NodeKey
	})

	picked := eligible[0]
	return &picked, ""
}

func (s *Scheduler) runDispatchCycle() {
	if s.mgr == nil || s.poolStore == nil {
		return
	}
	active := s.poolStore.ActiveTasks()
	pending := s.poolStore.PendingTasksOrdered()
	if len(pending) == 0 && len(active) == 0 {
		return
	}

	nodesSnapshot := s.EvaluateNodes(context.Background())
	if len(active) > 0 && s.reconcileActiveTasksWithNodes(nodesSnapshot, active) {
		pending = s.poolStore.PendingTasksOrdered()
		nodesSnapshot = s.EvaluateNodes(context.Background())
	}
	if len(pending) == 0 {
		return
	}
	changed := false

	type dispatchJob struct {
		taskID   string
		nodeKey  string
		nodeName string
		provider string
	}
	var toLaunch []dispatchJob

	for _, task := range pending {
		picked, reason := s.selectBestNodeForTask(nodesSnapshot, task)
		if picked == nil {
			if task.WaitReason != reason {
				if _, ok := s.poolStore.UpdateIfExists(task.ID, func(t *ManagedTask) bool {
					if t.State != StatePending || t.WaitReason == reason {
						return false
					}
					t.WaitReason = reason
					return true
				}); ok {
					changed = true
				}
			}
			continue
		}

		// Reserve slot atomically under s.mu before marking dispatching
		s.mu.Lock()
		s.inFlight[picked.NodeKey]++
		s.mu.Unlock()

		nowISO := time.Now().UTC().Format(time.RFC3339)
		_, err := s.poolStore.Update(task.ID, func(t *ManagedTask) error {
			if t.State != StatePending {
				return errors.New("task is no longer pending")
			}
			t.State = StateDispatching
			t.WaitReason = ""
			t.AssignedNode = picked.NodeKey
			t.AssignedNodeName = picked.Name
			t.AssignedProvider = picked.Provider
			t.AssignedGPU = t.Dispatch.TargetGPU
			t.Stage = "queued"
			t.Progress = 0
			t.ProgressText = "正在派发到节点 " + picked.Name + "..."
			t.Error = ""
			t.DispatchedAt = nowISO
			t.UpdatedAt = nowISO
			return nil
		})
		if err != nil {
			s.mu.Lock()
			if s.inFlight[picked.NodeKey] > 0 {
				s.inFlight[picked.NodeKey]--
			}
			s.mu.Unlock()
			continue
		}

		// Update local snapshot slot count so next pending task in the same cycle sees accurate remaining capacity
		for i := range nodesSnapshot {
			if nodesSnapshot[i].NodeKey == picked.NodeKey {
				nodesSnapshot[i].InFlightSlots++
				nodesSnapshot[i].ActiveSlots++
				nodesSnapshot[i].FreeSlots = max(0, nodesSnapshot[i].AutoDispatchLimit-nodesSnapshot[i].ActiveSlots)
				nodesSnapshot[i].Score = scoreNodeCandidate(nodesSnapshot[i])
				break
			}
		}

		changed = true
		toLaunch = append(toLaunch, dispatchJob{
			taskID:   task.ID,
			nodeKey:  picked.NodeKey,
			nodeName: picked.Name,
			provider: picked.Provider,
		})
	}

	if changed {
		s.emitSnapshot(true)
	}

	for _, dj := range toLaunch {
		s.wg.Add(1)
		go func(job dispatchJob) {
			defer s.wg.Done()
			s.executeDispatch(job.taskID, job.nodeKey, job.nodeName, job.provider)
		}(dj)
	}
}

func (s *Scheduler) executeDispatch(taskID, nodeKey, nodeName, provider string) {
	defer func() {
		s.mu.Lock()
		if s.inFlight[nodeKey] > 0 {
			s.inFlight[nodeKey]--
		}
		s.mu.Unlock()
	}()

	task, ok := s.poolStore.Get(taskID)
	if !ok || task.State != StateDispatching {
		return
	}

	req := buildSubmitTaskRequestFromManaged(task)
	ctx, cancel := context.WithTimeout(s.mgr.bgCtx, 50*time.Second)
	defer cancel()

	launched, err := s.mgr.submitTaskToNode(ctx, nodeKey, req)
	nowISO := time.Now().UTC().Format(time.RFC3339)

	if err != nil {
		errMsg := err.Error()
		var terminalFailed bool
		var colabRequeuedNode string
		_, _ = s.poolStore.UpdateIfExists(taskID, func(t *ManagedTask) bool {
			canonKey := canonicalSessionKey(nodeKey)
			if t.State != StateDispatching || (canonKey != "" && canonicalSessionKey(t.AssignedNode) != canonKey) {
				return false
			}
			t.Attempts = append(t.Attempts, TaskAttempt{
				Attempt:    len(t.Attempts) + 1,
				NodeKey:    nodeKey,
				NodeName:   nodeName,
				Provider:   provider,
				GPUIndex:   req.GPUIndex,
				StartedAt:  nowISO,
				FinishedAt: nowISO,
				Status:     "failed",
				Error:      errMsg,
			})
			isColabTask := isColabNodeKey(nodeKey) || strings.EqualFold(provider, "colab")
			if !taskUsesNodeLocalInput(*t) && isColabTask && s.mgr != nil && s.mgr.requireOnlineSession(nodeKey) != nil && t.RetryCount < maxColabReclaimRequeues {
				t.RetryCount++
				adjustDispatchPolicyForReclaimedColab(t, canonKey)
				resetManagedTaskForRequeue(t, nowISO, fmt.Sprintf("原 Colab 设备 %s 已被回收，已自动回到队列等待新设备", nodeName))
				colabRequeuedNode = nodeKey
				return true
			}
			if !taskUsesNodeLocalInput(*t) && t.Dispatch.AllowAutoReassign && t.Dispatch.Mode != DispatchModePinned && t.RetryCount < t.Dispatch.MaxRetries {
				t.RetryCount++
				resetManagedTaskForRequeue(t, nowISO, fmt.Sprintf("节点 %s 派发失败（%s），等待重派 (%d/%d)", nodeName, errMsg, t.RetryCount, t.Dispatch.MaxRetries))
				return true
			}
			terminalFailed = true
			t.State = StateFailed
			t.Stage = "failed"
			t.WaitReason = ""
			t.Error = fmt.Sprintf("派发到节点 %s 失败: %s", nodeName, errMsg)
			t.ProgressText = t.Error
			t.FinishedAt = nowISO
			t.UpdatedAt = nowISO
			return true
		})
		if colabRequeuedNode != "" {
			s.mgr.purgeSessionCaches(colabRequeuedNode)
			s.recordPoolEvent(eventlog.LevelWarning, "jasna.requeued",
				fmt.Sprintf("Colab 设备已回收，任务已回到队列 · %s", task.Title),
				fmt.Sprintf("原节点 %s 已回收或离线（%s），任务已回到等待队列并等待新设备就绪后重派。", nodeName, errMsg),
				colabRequeuedNode, taskID)
		}
		if terminalFailed {
			s.recordPoolEvent(eventlog.LevelError, "jasna.failed", fmt.Sprintf("Jasna 任务派发失败 · %s", task.Title), errMsg, nodeKey, taskID)
		}
		s.emitSnapshot(true)
		s.Nudge()
		return
	}

	_, _ = s.poolStore.UpdateIfExists(taskID, func(t *ManagedTask) bool {
		canonKey := canonicalSessionKey(nodeKey)
		if t.State != StateDispatching || (canonKey != "" && canonicalSessionKey(t.AssignedNode) != canonKey) {
			return false
		}
		t.State = StateRunning
		t.RemoteTaskID = launched.ID
		t.AssignedGPU = launched.GPUIndex
		t.Stage = launched.Stage
		t.LastStage = launched.LastStage
		t.Stages = append([]StageStep(nil), launched.Stages...)
		t.Progress = launched.Progress
		t.ProgressText = launched.ProgressText
		t.TmuxAlive = launched.TmuxAlive
		t.OutputPath = launched.OutputPath
		t.TotalItems = launched.TotalItems
		t.Items = append([]TaskItemStatus(nil), launched.Items...)
		t.CurrentItemIndex = launched.CurrentItemIndex
		t.CurrentItemName = launched.CurrentItemName
		t.StartedAt = launched.StartedAt
		if t.StartedAt == "" {
			t.StartedAt = nowISO
		}
		t.UpdatedAt = nowISO
		t.Attempts = append(t.Attempts, TaskAttempt{
			Attempt:      len(t.Attempts) + 1,
			NodeKey:      nodeKey,
			NodeName:     nodeName,
			Provider:     provider,
			GPUIndex:     launched.GPUIndex,
			RemoteTaskID: launched.ID,
			StartedAt:    t.StartedAt,
			Status:       "running",
		})
		return true
	})

	s.recordPoolEvent(eventlog.LevelInfo, "jasna.dispatched",
		fmt.Sprintf("已自动派发任务到 %s · %s", nodeName, task.Title),
		fmt.Sprintf("调度模式: %s | 远端任务: %s", task.Dispatch.Mode, launched.ID),
		nodeKey, taskID)

	s.emitSnapshot(true)
}

func resolveEffectiveDeployStatus(pendingDeploy, ovDeploy *DeployStatus) *DeployStatus {
	if pendingDeploy != nil && pendingDeploy.Stage == "queued" {
		return pendingDeploy
	}
	if ovDeploy != nil && ovDeploy.Stage != "" && ovDeploy.Stage != "idle" {
		return ovDeploy
	}
	if pendingDeploy != nil && pendingDeploy.Stage != "" && pendingDeploy.Stage != "idle" {
		return pendingDeploy
	}
	return nil
}

// SyncNodeOverview reconciles remote TaskStatus entries from a node's DeviceOverview into local ManagedTask records.
func (s *Scheduler) SyncNodeOverview(nodeKey string, ov *DeviceOverview) {
	if s.poolStore == nil || ov == nil {
		return
	}
	s.mu.Lock()
	delete(s.nodeOfflineStreak, nodeKey)
	firstOverview := !s.seenOverview[nodeKey]
	s.seenOverview[nodeKey] = true
	s.mu.Unlock()

	deploying := (ov.Deploy != nil && ov.Deploy.Stage == "deploying") || ov.Env.InstallLocked
	running := s.poolStore.RunningTasksForNode(nodeKey)

	remoteByID := make(map[string]TaskStatus, len(ov.Tasks))
	remoteByPoolID := make(map[string]TaskStatus, len(ov.Tasks))
	for _, rt := range ov.Tasks {
		remoteByID[rt.ID] = rt
		if rt.PoolTaskID != "" {
			remoteByPoolID[rt.PoolTaskID] = rt
		}
	}

	stateChanged := false
	progressChanged := deploying || (ov.Deploy != nil && (ov.Deploy.Stage == "failed" || ov.Deploy.Stage == "succeeded"))
	freedSlot := false
	now := time.Now()
	nowISO := now.UTC().Format(time.RFC3339)

	// Reconcile pool tasks resumed directly on the node back into StateRunning.
	for _, rt := range ov.Tasks {
		if rt.LocalOnly || !isRemoteTaskActive(rt) {
			continue
		}
		var targetID string
		if rt.PoolTaskID != "" {
			if mt, ok := s.poolStore.Get(rt.PoolTaskID); ok && isManagedTerminalState(mt.State) {
				targetID = mt.ID
			}
		} else if mt, ok := s.poolStore.FindByRemote(nodeKey, rt.ID); ok && isManagedTerminalState(mt.State) {
			targetID = mt.ID
		}
		if targetID == "" {
			continue
		}
		_, updatedOK := s.poolStore.UpdateIfExists(targetID, func(t *ManagedTask) bool {
			if !isManagedTerminalState(t.State) {
				return false
			}
			t.State = StateRunning
			t.AssignedNode = nodeKey
			if t.RemoteTaskID == "" {
				t.RemoteTaskID = rt.ID
			}
			t.Stage = rt.Stage
			t.LastStage = rt.LastStage
			t.Stages = append([]StageStep(nil), rt.Stages...)
			t.Progress = rt.Progress
			t.ProgressText = rt.ProgressText
			t.NeedsConfirm = rt.NeedsConfirm
			t.ConfirmPrompt = rt.ConfirmPrompt
			t.TmuxAlive = rt.TmuxAlive
			t.ResumeCount = rt.ResumeCount
			t.Resumable = rt.Resumable
			t.HasResumeCache = rt.HasResumeCache
			t.Error = ""
			t.ExitCode = 0
			t.FinishedAt = ""
			if rt.UpdatedAt != "" {
				t.UpdatedAt = rt.UpdatedAt
			} else {
				t.UpdatedAt = nowISO
			}
			return true
		})
		if updatedOK {
			stateChanged = true
		}
	}

	for _, mt := range running {
		if mt.State == StateDispatching && mt.RemoteTaskID == "" {
			if rt, ok := remoteByPoolID[mt.ID]; ok {
				mt.RemoteTaskID = rt.ID
			} else {
				continue
			}
		}
		rt, found := remoteByID[mt.RemoteTaskID]
		if !found {
			rt, found = remoteByPoolID[mt.ID]
		}
		if !found {
			continue
		}

		// Ignore stale dispatching transition before remote state catches up
		if mt.State == StateRunning && rt.LocalOnly {
			// Remote VM lost /tmp state -> treat as node-lost failure or auto-reassign
			var updated ManagedTask
			_, ok := s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
				t.TmuxAlive = false
				finishLatestAttempt(t, "failed", "远端节点任务状态丢失（可能已重启或重置）", nowISO)
				if t.Dispatch.AllowAutoReassign && t.Dispatch.Mode != DispatchModePinned && t.RetryCount < t.Dispatch.MaxRetries {
					t.RetryCount++
					t.State = StatePending
					t.AssignedNode = ""
					t.AssignedNodeName = ""
					t.AssignedProvider = ""
					t.AssignedGPU = ""
					t.RemoteTaskID = ""
					t.Stage = ""
					t.Progress = 0
					t.ProgressText = ""
					t.WaitReason = fmt.Sprintf("原节点 %s 状态丢失，自动重新排队 (%d/%d)", mt.AssignedNodeName, t.RetryCount, t.Dispatch.MaxRetries)
					t.UpdatedAt = nowISO
					return true
				}
				t.State = StateFailed
				t.Stage = "failed"
				t.Error = rt.Error
				if t.Error == "" {
					t.Error = "远端节点任务状态已清理（可能已重启或回收）"
				}
				t.FinishedAt = nowISO
				t.UpdatedAt = nowISO
				return true
			})
			if ok {
				updated, _ = s.poolStore.Get(mt.ID)
				if updated.State == StateFailed {
					s.notifyManagedTerminal(updated)
				}
				stateChanged = true
				freedSlot = true
			}
			continue
		}

		var notifyTask *ManagedTask
		_, ok := s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
			prevState := t.State
			prevStage := t.Stage
			prevProgress := t.Progress
			prevText := t.ProgressText

			if t.RemoteTaskID == "" {
				t.RemoteTaskID = rt.ID
			}
			if rt.GPUIndex != "" {
				t.AssignedGPU = rt.GPUIndex
			}
			t.Stage = rt.Stage
			t.LastStage = rt.LastStage
			t.Stages = append([]StageStep(nil), rt.Stages...)
			t.Progress = rt.Progress
			t.ProgressText = rt.ProgressText
			t.NeedsConfirm = rt.NeedsConfirm
			t.ConfirmPrompt = rt.ConfirmPrompt
			t.TmuxAlive = rt.TmuxAlive
			if rt.OutputPath != "" {
				t.OutputPath = rt.OutputPath
			}
			if rt.RemotePath != "" {
				t.RemotePath = rt.RemotePath
			}
			t.TotalItems = rt.TotalItems
			t.CompletedItems = rt.CompletedItems
			t.FailedItems = rt.FailedItems
			t.CurrentItemIndex = rt.CurrentItemIndex
			t.CurrentItemName = rt.CurrentItemName
			if len(rt.Items) > 0 {
				t.Items = append([]TaskItemStatus(nil), rt.Items...)
			}
			t.Resumable = rt.Resumable
			t.HasResumeCache = rt.HasResumeCache
			t.ResumeCount = rt.ResumeCount
			t.ExitCode = rt.ExitCode
			t.Error = rt.Error
			if rt.StartedAt != "" {
				t.StartedAt = rt.StartedAt
			}
			if rt.UpdatedAt != "" {
				t.UpdatedAt = rt.UpdatedAt
			}

			switch rt.Stage {
			case "succeeded":
				t.State = StateSucceeded
				t.Progress = 100
				if rt.FinishedAt != "" {
					t.FinishedAt = rt.FinishedAt
				} else {
					t.FinishedAt = nowISO
				}
				finishLatestAttempt(t, "succeeded", "", t.FinishedAt)
			case "failed":
				finishLatestAttempt(t, "failed", rt.Error, nowISO)
				t.State = StateFailed
				if rt.FinishedAt != "" {
					t.FinishedAt = rt.FinishedAt
				} else {
					t.FinishedAt = nowISO
				}
			case "cancelled":
				finishLatestAttempt(t, "cancelled", rt.Error, nowISO)
				t.State = StateCancelled
				if rt.FinishedAt != "" {
					t.FinishedAt = rt.FinishedAt
				} else {
					t.FinishedAt = nowISO
				}
			default:
				t.State = StateRunning
				t.FinishedAt = ""
			}

			if t.State != prevState {
				stateChanged = true
				if isManagedTerminalState(t.State) {
					freedSlot = true
					cp := cloneManagedTask(*t)
					notifyTask = &cp
				}
				return true
			}
			if t.Stage != prevStage || math.Abs(t.Progress-prevProgress) >= 0.1 || t.ProgressText != prevText {
				progressChanged = true
				return true
			}
			return false
		})
		_ = ok
		if notifyTask != nil {
			s.notifyManagedTerminal(*notifyTask)
		}
	}

	// Detect state/progress transitions for standalone (non-pool) node tasks on this node.
	poolTasks := s.poolStore.List()
	poolByID, poolByNodeRemote := buildPoolTaskLookup(poolTasks)
	canonNode := canonicalSessionKey(nodeKey)
	var sigParts []string
	var activeExtCount int
	for _, rt := range ov.Tasks {
		if rt.LocalOnly {
			continue
		}
		if rt.PoolTaskID != "" {
			if _, ok := poolByID[rt.PoolTaskID]; ok {
				continue
			}
		}
		if _, ok := poolByNodeRemote[nodeRemotePair{node: canonNode, remoteID: rt.ID}]; ok {
			continue
		}
		if isRemoteTaskActive(rt) {
			activeExtCount++
		}
		pctBucket := int(rt.Progress * 10)
		sigParts = append(sigParts, fmt.Sprintf("%s:%s:%d:%s:%v", rt.ID, rt.Stage, pctBucket, rt.ProgressText, rt.NeedsConfirm))
	}
	for _, legacyID := range ov.Env.LegacyRunningTasks {
		if _, exists := remoteByID[legacyID]; !exists {
			activeExtCount++
			sigParts = append(sigParts, "legacy:"+legacyID)
		}
	}
	if ov.Env.ActiveSlots > activeExtCount {
		// Include raw external slot signature if unaccounted slots exist.
		sigParts = append(sigParts, fmt.Sprintf("slots:%d", ov.Env.ActiveSlots))
	}
	sort.Strings(sigParts)
	newExtSig := fmt.Sprintf("act=%d|%s", activeExtCount, strings.Join(sigParts, "|"))

	s.mu.Lock()
	prevExtSig, hadPrevExt := s.lastExternalSig[nodeKey]
	if newExtSig != prevExtSig {
		s.lastExternalSig[nodeKey] = newExtSig
	}
	s.mu.Unlock()
	if hadPrevExt && newExtSig != prevExtSig {
		prevAct := parseExtActivePrefix(prevExtSig)
		if prevAct != activeExtCount {
			stateChanged = true
			if prevAct > activeExtCount {
				freedSlot = true
			}
		} else if stripExtProgressSig(prevExtSig) != stripExtProgressSig(newExtSig) {
			stateChanged = true
		} else {
			progressChanged = true
		}
	} else if !hadPrevExt && activeExtCount > 0 {
		stateChanged = true
	}

	if ov.Env.JasnaInstalled && !deploying && len(s.poolStore.PendingTasksOrdered()) > 0 {
		s.Nudge()
	}

	if stateChanged || firstOverview {
		s.emitSnapshot(true)
	} else if progressChanged {
		s.emitSnapshot(false)
	}
	if freedSlot {
		s.Nudge()
	}
}

// OnNodeOffline handles a node transitioning offline or being removed (debounced for probe hiccups).
func (s *Scheduler) OnNodeOffline(nodeKey string) {
	s.handleNodeOffline(nodeKey, false, isColabNodeKey(nodeKey))
}

// OnNodeOfflineConfirmed immediately reconciles running/dispatching tasks for a node confirmed gone/stopped.
func (s *Scheduler) OnNodeOfflineConfirmed(nodeKey string, colabReclaimed bool) {
	s.handleNodeOffline(nodeKey, true, colabReclaimed)
}

func resetManagedTaskForRequeue(t *ManagedTask, nowISO, waitReason string) {
	t.State = StatePending
	t.AssignedNode = ""
	t.AssignedNodeName = ""
	t.AssignedProvider = ""
	t.AssignedGPU = ""
	t.RemoteTaskID = ""
	t.Stage = ""
	t.LastStage = ""
	t.Stages = nil
	t.Progress = 0
	t.ProgressText = ""
	t.NeedsConfirm = false
	t.ConfirmPrompt = ""
	t.TmuxAlive = false
	t.OutputPath = ""
	t.RemotePath = ""
	t.CompletedItems = 0
	t.FailedItems = 0
	t.CurrentItemIndex = 0
	t.CurrentItemName = ""
	t.Items = nil
	t.Resumable = false
	t.HasResumeCache = false
	t.Error = ""
	t.ExitCode = 0
	t.LogExcerpt = ""
	t.DispatchedAt = ""
	t.StartedAt = ""
	t.FinishedAt = ""
	t.DurationSec = 0
	t.QueuedAt = nowISO
	t.UpdatedAt = nowISO
	t.WaitReason = waitReason
}

func adjustDispatchPolicyForReclaimedColab(t *ManagedTask, canonNodeKey string) {
	switch t.Dispatch.Mode {
	case DispatchModePinned:
		targetCanon := canonicalSessionKey(t.Dispatch.TargetNode)
		if targetCanon == "" || targetCanon == canonNodeKey {
			t.Dispatch.Mode = DispatchModeAuto
			t.Dispatch.TargetNode = ""
			t.Dispatch.TargetGPU = ""
			t.Spec.GPUIndex = ""
		}
	case DispatchModePool:
		if len(t.Dispatch.CandidateNodes) > 0 {
			remaining := make([]string, 0, len(t.Dispatch.CandidateNodes))
			for _, k := range t.Dispatch.CandidateNodes {
				if canonicalSessionKey(k) == canonNodeKey {
					continue
				}
				remaining = append(remaining, k)
			}
			t.Dispatch.CandidateNodes = remaining
		}
		if len(t.Dispatch.CandidateNodes) == 0 {
			t.Dispatch.Mode = DispatchModeAuto
			t.Dispatch.CandidateNodes = nil
		}
	}
}

func (s *Scheduler) reconcileActiveTasksWithNodes(nodesSnapshot []NodeScheduleCandidate, active []ManagedTask) bool {
	if s.poolStore == nil || len(active) == 0 {
		return false
	}
	liveNodes := make(map[string]NodeScheduleCandidate, len(nodesSnapshot))
	for _, c := range nodesSnapshot {
		ck := canonicalSessionKey(c.NodeKey)
		if ck == "" {
			ck = c.NodeKey
		}
		liveNodes[ck] = c
	}

	s.mu.Lock()
	for ck, cand := range liveNodes {
		if cand.Online {
			delete(s.nodeOfflineStreak, ck)
		}
	}
	s.mu.Unlock()

	type assignedNodeInfo struct {
		rawKey   string
		provider string
	}
	assignedByCanon := make(map[string]assignedNodeInfo)
	assignedOrder := make([]string, 0, len(active))
	for _, mt := range active {
		rawKey := strings.TrimSpace(mt.AssignedNode)
		if rawKey == "" {
			continue
		}
		ck := canonicalSessionKey(rawKey)
		if ck == "" {
			ck = rawKey
		}
		if _, seen := assignedByCanon[ck]; !seen {
			assignedByCanon[ck] = assignedNodeInfo{
				rawKey:   rawKey,
				provider: mt.AssignedProvider,
			}
			assignedOrder = append(assignedOrder, ck)
		}
	}

	changed := false
	hasNodeReg := s.mgr != nil && s.mgr.nodeReg != nil
	colabWarm := !hasNodeReg || s.mgr.nodeReg.HasWarmColabSnapshot()

	for _, ck := range assignedOrder {
		info := assignedByCanon[ck]
		cand, exists := liveNodes[ck]
		if exists && cand.Online {
			continue
		}
		isColab := isColabNodeKey(info.rawKey) || strings.EqualFold(strings.TrimSpace(info.provider), "colab")
		if hasNodeReg {
			if isColab && !colabWarm {
				continue
			}
			if !exists {
				s.mgr.purgeSessionCaches(info.rawKey)
				if s.handleNodeOffline(info.rawKey, true, isColab) {
					changed = true
				}
			} else {
				if s.handleNodeOffline(info.rawKey, false, isColab) {
					changed = true
				}
			}
		} else if s.mgr != nil && s.mgr.store != nil {
			if s.mgr.requireOnlineSession(info.rawKey) != nil {
				s.mgr.purgeSessionCaches(info.rawKey)
				if s.handleNodeOffline(info.rawKey, true, isColab) {
					changed = true
				}
			}
		}
	}
	return changed
}

func (s *Scheduler) handleNodeOffline(nodeKey string, confirmed bool, colabReclaimed bool) bool {
	canonKey := canonicalSessionKey(nodeKey)
	if canonKey == "" {
		canonKey = nodeKey
	}

	s.mu.Lock()
	delete(s.seenOverview, nodeKey)
	delete(s.lastExternalSig, nodeKey)
	if canonKey != nodeKey {
		delete(s.seenOverview, canonKey)
		delete(s.lastExternalSig, canonKey)
	}
	s.mu.Unlock()

	if s.poolStore == nil {
		return false
	}
	running := s.poolStore.RunningTasksForNode(nodeKey)
	if len(running) == 0 {
		s.mu.Lock()
		delete(s.nodeOfflineStreak, canonKey)
		s.mu.Unlock()
		if confirmed {
			s.emitSnapshot(false)
		}
		return false
	}

	s.mu.Lock()
	if !confirmed {
		s.nodeOfflineStreak[canonKey]++
		streak := s.nodeOfflineStreak[canonKey]
		s.mu.Unlock()
		if streak < 2 {
			return false
		}
		s.mu.Lock()
		delete(s.nodeOfflineStreak, canonKey)
		s.mu.Unlock()
	} else {
		delete(s.nodeOfflineStreak, canonKey)
		s.mu.Unlock()
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	changed := false
	for _, mt := range running {
		if mt.State != StateRunning && mt.State != StateDispatching {
			continue
		}
		var notifyTask *ManagedTask
		var requeueEventTitle string
		var requeueEventDetail string
		nodeLabel := strings.TrimSpace(mt.AssignedNodeName)
		if nodeLabel == "" {
			nodeLabel = mt.AssignedNode
		}
		if nodeLabel == "" {
			nodeLabel = nodeKey
		}

		_, ok := s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
			if t.State != StateRunning && t.State != StateDispatching {
				return false
			}
			tCanon := canonicalSessionKey(t.AssignedNode)
			if tCanon != "" && tCanon != canonKey {
				return false
			}
			isColabTask := colabReclaimed || isColabNodeKey(nodeKey) || strings.EqualFold(strings.TrimSpace(t.AssignedProvider), "colab")
			attemptReason := "算力节点已离线或断开连接"
			if isColabTask {
				attemptReason = "Colab 设备已被回收或离线"
			}
			finishLatestAttempt(t, "failed", attemptReason, nowISO)

			nodeLocal := taskUsesNodeLocalInput(*t)
			if !nodeLocal && isColabTask && t.RetryCount < maxColabReclaimRequeues {
				t.RetryCount++
				adjustDispatchPolicyForReclaimedColab(t, canonKey)
				waitReason := fmt.Sprintf("原 Colab 设备 %s 已被回收，已自动回到队列等待新设备", nodeLabel)
				resetManagedTaskForRequeue(t, nowISO, waitReason)
				requeueEventTitle = fmt.Sprintf("Colab 设备已回收，任务已回到队列 · %s", t.Title)
				requeueEventDetail = fmt.Sprintf("原节点 %s 已被异常或提前回收，任务已自动重回调度队列等待新设备就绪。", nodeLabel)
				return true
			}
			if !nodeLocal && t.Dispatch.AllowAutoReassign && t.Dispatch.Mode != DispatchModePinned && t.RetryCount < t.Dispatch.MaxRetries {
				t.RetryCount++
				waitReason := fmt.Sprintf("原节点 %s 已离线，自动重新排队 (%d/%d)", nodeLabel, t.RetryCount, t.Dispatch.MaxRetries)
				resetManagedTaskForRequeue(t, nowISO, waitReason)
				requeueEventTitle = fmt.Sprintf("节点离线，任务已重新排队 · %s", t.Title)
				requeueEventDetail = fmt.Sprintf("原节点 %s 已离线或断开连接，任务已自动返回队列等待调度 (%d/%d)。", nodeLabel, t.RetryCount, t.Dispatch.MaxRetries)
				return true
			}

			errMsg := "算力节点已离线或断开连接"
			if nodeLocal {
				errMsg = fmt.Sprintf("原节点 %s 已离线或被回收，节点本地文件任务无法迁移至其他节点", nodeLabel)
			} else if isColabTask {
				errMsg = fmt.Sprintf("Colab 设备 %s 已被回收或离线", nodeLabel)
			}
			t.State = StateFailed
			t.Stage = "failed"
			t.TmuxAlive = false
			t.WaitReason = ""
			t.Error = errMsg
			t.ProgressText = errMsg
			t.FinishedAt = nowISO
			t.UpdatedAt = nowISO
			cp := cloneManagedTask(*t)
			notifyTask = &cp
			return true
		})
		if ok {
			changed = true
			if requeueEventTitle != "" {
				s.recordPoolEvent(eventlog.LevelWarning, "jasna.requeued", requeueEventTitle, requeueEventDetail, nodeKey, mt.ID)
			}
			if notifyTask != nil {
				s.notifyManagedTerminal(*notifyTask)
			}
		}
	}
	if changed {
		s.emitSnapshot(true)
		s.Nudge()
	}
	return changed
}

func finishLatestAttempt(t *ManagedTask, status, errMsg, finishedAt string) {
	if len(t.Attempts) == 0 {
		return
	}
	last := &t.Attempts[len(t.Attempts)-1]
	if last.Status != "running" {
		return
	}
	last.Status = status
	last.Error = errMsg
	last.FinishedAt = finishedAt
	if st, ok1 := parseTaskTimestamp(last.StartedAt); ok1 {
		if fin, ok2 := parseTaskTimestamp(finishedAt); ok2 && !fin.Before(st) {
			last.DurationSec = int64(fin.Sub(st).Seconds())
		}
	}
}

func (s *Scheduler) notifyManagedTerminal(t ManagedTask) {
	label := t.Spec.ModelLabel
	if label == "" {
		label = ModelDisplayName(t.Spec.Model)
	}
	switch t.State {
	case StateSucceeded:
		detail := "节点: " + t.AssignedNodeName + "\n输出文件: " + t.OutputPath
		if t.TotalItems > 0 {
			detail = fmt.Sprintf("节点: %s\n完成部数: %d/%d\n输出目录: %s", t.AssignedNodeName, t.CompletedItems, t.TotalItems, t.OutputPath)
		}
		if t.DurationSec > 0 {
			detail += "\n总耗时: " + FormatDurationCN(t.DurationSec)
		}
		s.recordPoolEvent(eventlog.LevelSuccess, "jasna.done",
			fmt.Sprintf("Jasna 视频修复完成 · %s (%s)", t.Title, label), detail, t.AssignedNode, t.ID)
		if t.Spec.AutoUpload && t.RemotePath != "" {
			s.recordPoolEvent(eventlog.LevelSuccess, "jasna.uploaded",
				fmt.Sprintf("Jasna 成品已上传 · %s", t.Title), "目标路径: "+t.RemotePath, t.AssignedNode, t.ID)
		}
		if s.mgr.notifier != nil {
			s.mgr.notifier.NotifyJasnaEvent("done", t.AssignedNode, t.ID, label+" · "+t.Title, detail)
			if t.Spec.AutoUpload && t.RemotePath != "" {
				s.mgr.notifier.NotifyJasnaEvent("uploaded", t.AssignedNode, t.ID, label+" · "+t.Title, t.RemotePath)
			}
		}
	case StateFailed:
		errDetail := t.Error
		if errDetail == "" {
			errDetail = fmt.Sprintf("退出码 %d", t.ExitCode)
		}
		if t.AssignedNodeName != "" {
			errDetail = fmt.Sprintf("节点 %s: %s", t.AssignedNodeName, errDetail)
		}
		if t.DurationSec > 0 {
			errDetail += " (耗时 " + FormatDurationCN(t.DurationSec) + ")"
		}
		s.recordPoolEvent(eventlog.LevelError, "jasna.failed",
			fmt.Sprintf("Jasna 任务失败 · %s (%s)", t.Title, label), errDetail, t.AssignedNode, t.ID)
		if s.mgr.notifier != nil {
			s.mgr.notifier.NotifyJasnaEvent("failed", t.AssignedNode, t.ID, label+" · "+t.Title, errDetail)
		}
	}
}

func (s *Scheduler) recordPoolEvent(level eventlog.Level, action, title, detail, session, targetID string) {
	if s.mgr == nil {
		return
	}
	s.mgr.mu.Lock()
	hook := s.mgr.eventHook
	s.mgr.mu.Unlock()
	if hook != nil {
		hook(eventlog.Entry{
			Level:     level,
			Category:  eventlog.CategoryJasna,
			Action:    action,
			Title:     title,
			Detail:    detail,
			Session:   session,
			TargetID:  targetID,
			TargetTab: "jasna",
		})
	}
}

type nodeRemotePair struct {
	node     string
	remoteID string
}

func parseExtActivePrefix(sig string) int {
	if !strings.HasPrefix(sig, "act=") {
		return 0
	}
	rest := strings.TrimPrefix(sig, "act=")
	if idx := strings.IndexByte(rest, '|'); idx >= 0 {
		rest = rest[:idx]
	}
	var n int
	_, _ = fmt.Sscanf(rest, "%d", &n)
	return n
}

func stripExtProgressSig(sig string) string {
	parts := strings.Split(sig, "|")
	for i := range parts {
		segs := strings.Split(parts[i], ":")
		if len(segs) >= 4 {
			parts[i] = segs[0] + ":" + segs[1] + ":" + segs[len(segs)-1]
		}
	}
	return strings.Join(parts, "|")
}

func isRemoteTaskActive(rt TaskStatus) bool {
	if rt.TmuxAlive {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(rt.Stage)) {
	case "queued", "downloading", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading":
		return true
	default:
		return false
	}
}

func externalNodeTaskID(nodeKey, remoteID string) string {
	sum := sha256.Sum256([]byte(canonicalSessionKey(nodeKey) + "\x00" + remoteID))
	return "node_" + hex.EncodeToString(sum[:])[:12]
}

func deriveStandaloneTaskTitle(rt TaskStatus) string {
	switch strings.ToLower(strings.TrimSpace(rt.InputSource)) {
	case "dir":
		if strings.TrimSpace(rt.InputDir) != "" {
			return "目录批处理: " + path.Base(strings.TrimRight(strings.TrimSpace(rt.InputDir), "/"))
		}
	case "batch":
		if len(rt.InputPaths) > 0 {
			_, stem := DeriveVideoNames("remote", "", rt.InputPaths[0])
			if len(rt.InputPaths) == 1 {
				return path.Base(rt.InputPaths[0])
			}
			return fmt.Sprintf("批量 %d 部 · %s 等", len(rt.InputPaths), stem)
		}
	}
	if strings.TrimSpace(rt.InputPath) != "" && !strings.HasPrefix(rt.InputPath, "http://") && !strings.HasPrefix(rt.InputPath, "https://") {
		if base := path.Base(strings.TrimSpace(rt.InputPath)); base != "" && base != "." && base != "/" {
			return base
		}
	}
	if strings.TrimSpace(rt.VideoURL) != "" {
		fn, _ := DeriveVideoNames("url", rt.VideoURL, "")
		if fn != "" {
			return fn
		}
	}
	if strings.TrimSpace(rt.InputRclonePath) != "" {
		fn, _ := DeriveVideoNames("rclone", "", rt.InputRclonePath)
		if fn != "" {
			return fn
		}
	}
	if strings.TrimSpace(rt.OutputPath) != "" {
		if base := path.Base(strings.TrimSpace(rt.OutputPath)); base != "" && base != "." && base != "/" {
			return base
		}
	}
	return rt.ID
}

func buildPoolTaskLookup(poolTasks []ManagedTask) (map[string]struct{}, map[nodeRemotePair]struct{}) {
	byID := make(map[string]struct{}, len(poolTasks))
	byNodeRemote := make(map[nodeRemotePair]struct{}, len(poolTasks)*2)
	for _, mt := range poolTasks {
		byID[mt.ID] = struct{}{}
		if mt.AssignedNode != "" && mt.RemoteTaskID != "" {
			byNodeRemote[nodeRemotePair{node: canonicalSessionKey(mt.AssignedNode), remoteID: mt.RemoteTaskID}] = struct{}{}
		}
		for _, att := range mt.Attempts {
			if att.NodeKey != "" && att.RemoteTaskID != "" {
				byNodeRemote[nodeRemotePair{node: canonicalSessionKey(att.NodeKey), remoteID: att.RemoteTaskID}] = struct{}{}
			}
		}
	}
	return byID, byNodeRemote
}

func buildExternalManagedTask(node NodeScheduleCandidate, rt TaskStatus) ManagedTask {
	stageLower := strings.ToLower(strings.TrimSpace(rt.Stage))
	var state ManagedTaskState
	switch stageLower {
	case "succeeded":
		state = StateSucceeded
	case "failed":
		state = StateFailed
	case "cancelled":
		state = StateCancelled
	default:
		state = StateRunning
	}

	progressText := rt.ProgressText
	if stageLower == "waiting" && strings.TrimSpace(progressText) == "" {
		progressText = "节点排队等待中"
	}

	srcType := strings.ToLower(strings.TrimSpace(rt.InputSource))
	if srcType == "" {
		srcType = "remote"
	}
	var inputItem *TaskInputItem
	var inputItems []TaskInputItem
	switch srcType {
	case "url":
		inputItem = &TaskInputItem{Source: "url", URL: rt.VideoURL}
	case "rclone":
		inputItem = &TaskInputItem{Source: "rclone", RclonePath: rt.InputRclonePath}
	case "batch":
		for _, p := range rt.InputPaths {
			inputItems = append(inputItems, TaskInputItem{Source: "remote", Path: p})
		}
	case "dir":
	default:
		if strings.TrimSpace(rt.InputPath) != "" {
			inputItem = &TaskInputItem{Source: "remote", Path: rt.InputPath}
		}
	}

	mode := strings.TrimSpace(rt.Mode)
	if mode == "" {
		mode = "run"
	}
	modelLabel := rt.ModelLabel
	if modelLabel == "" && rt.Model != "" {
		modelLabel = ModelDisplayName(rt.Model)
	}
	outPath := rt.OutputPath
	if outPath == "" {
		outPath = rt.OutputDir
	}

	mt := ManagedTask{
		ID:               externalNodeTaskID(node.NodeKey, rt.ID),
		Title:            deriveStandaloneTaskTitle(rt),
		InputSource:      srcType,
		InputItem:        inputItem,
		InputItems:       inputItems,
		InputDir:         rt.InputDir,
		Spec: TaskSpec{
			Mode:          mode,
			Model:         rt.Model,
			ModelLabel:    modelLabel,
			Upscale:       rt.Upscale,
			AutoUpload:    rt.AutoUpload,
			UploadMode:    rt.UploadMode,
			LocalCopyDir:  rt.LocalCopyDir,
			UploadSuffix:  rt.UploadSuffix,
			DriveDest:     rt.DriveDest,
			OutputPath:    rt.OutputPath,
			OutputDir:     rt.OutputDir,
			OutputPattern: rt.OutputPattern,
			GPUIndex:      rt.GPUIndex,
		},
		Dispatch: DispatchPolicy{
			Mode:       DispatchModePinned,
			TargetNode: node.NodeKey,
			TargetGPU:  rt.GPUIndex,
		},
		State:            state,
		AssignedNode:     node.NodeKey,
		AssignedNodeName: node.Name,
		AssignedProvider: node.Provider,
		AssignedGPU:      rt.GPUIndex,
		RemoteTaskID:     rt.ID,
		Stage:            rt.Stage,
		LastStage:        rt.LastStage,
		Stages:           append([]StageStep(nil), rt.Stages...),
		Progress:         rt.Progress,
		ProgressText:     progressText,
		NeedsConfirm:     rt.NeedsConfirm,
		ConfirmPrompt:    rt.ConfirmPrompt,
		TmuxAlive:        rt.TmuxAlive,
		OutputPath:       outPath,
		RemotePath:       rt.RemotePath,
		TotalItems:       rt.TotalItems,
		CompletedItems:   rt.CompletedItems,
		FailedItems:      rt.FailedItems,
		CurrentItemIndex: rt.CurrentItemIndex,
		CurrentItemName:  rt.CurrentItemName,
		Items:            append([]TaskItemStatus(nil), rt.Items...),
		Resumable:        rt.Resumable,
		HasResumeCache:   rt.HasResumeCache,
		ResumeCount:      rt.ResumeCount,
		Error:            rt.Error,
		ExitCode:         rt.ExitCode,
		External:         true,
		CreatedAt:        rt.CreatedAt,
		QueuedAt:         rt.QueuedAt,
		StartedAt:        rt.StartedAt,
		UpdatedAt:        rt.UpdatedAt,
		FinishedAt:       rt.FinishedAt,
		DurationSec:      rt.DurationSec,
	}
	if mt.CreatedAt == "" {
		mt.CreatedAt = mt.StartedAt
	}
	if mt.CreatedAt == "" {
		mt.CreatedAt = mt.UpdatedAt
	}
	if mt.CreatedAt == "" {
		mt.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if mt.UpdatedAt == "" {
		mt.UpdatedAt = mt.CreatedAt
	}
	if mt.State == StateSucceeded {
		mt.Progress = 100
	}
	enrichManagedTaskTiming(&mt, time.Now())
	return mt
}

func buildExternalLegacyManagedTask(node NodeScheduleCandidate, tag, title, remoteTaskID string) ManagedTask {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	return ManagedTask{
		ID:               externalNodeTaskID(node.NodeKey, tag),
		Title:            title,
		InputSource:      "remote",
		Spec: TaskSpec{
			Mode:       "run",
			Model:      "ltx-undistilled",
			ModelLabel: ModelDisplayName("ltx-undistilled"),
		},
		Dispatch: DispatchPolicy{
			Mode:       DispatchModePinned,
			TargetNode: node.NodeKey,
		},
		State:            StateRunning,
		AssignedNode:     node.NodeKey,
		AssignedNodeName: node.Name,
		AssignedProvider: node.Provider,
		RemoteTaskID:     remoteTaskID,
		Stage:            "processing",
		ProgressText:     "节点正在执行独立修复进程",
		TmuxAlive:        true,
		External:         true,
		CreatedAt:        nowISO,
		StartedAt:        nowISO,
		UpdatedAt:        nowISO,
	}
}

func (s *Scheduler) collectExternalTasks(nodesList []NodeScheduleCandidate, poolTasks []ManagedTask) []ManagedTask {
	if s.mgr == nil {
		return nil
	}
	poolByID, poolByNodeRemote := buildPoolTaskLookup(poolTasks)
	var out []ManagedTask
	extMap := make(map[string]ManagedTask)

	for _, node := range nodesList {
		if !node.Online {
			continue
		}
		ov := s.mgr.cachedOverviewClone(node.NodeKey)
		if ov == nil {
			continue
		}
		canonNode := canonicalSessionKey(node.NodeKey)
		seenRemote := make(map[string]struct{}, len(ov.Tasks))
		activeAccounted := 0

		for _, rt := range ov.Tasks {
			seenRemote[rt.ID] = struct{}{}
			if rt.LocalOnly {
				continue
			}
			active := isRemoteTaskActive(rt)
			if active {
				activeAccounted++
			}
			if rt.PoolTaskID != "" {
				if _, ok := poolByID[rt.PoolTaskID]; ok {
					continue
				}
			}
			if _, ok := poolByNodeRemote[nodeRemotePair{node: canonNode, remoteID: rt.ID}]; ok {
				continue
			}
			ext := buildExternalManagedTask(node, rt)
			extMap[ext.ID] = ext
			out = append(out, ext)
		}

		for _, legacyID := range ov.Env.LegacyRunningTasks {
			if _, exists := seenRemote[legacyID]; exists {
				continue
			}
			activeAccounted++
			if _, ok := poolByNodeRemote[nodeRemotePair{node: canonNode, remoteID: legacyID}]; ok {
				continue
			}
			ext := buildExternalLegacyManagedTask(node, "legacy:"+legacyID, "节点外部任务 "+legacyID, legacyID)
			extMap[ext.ID] = ext
			out = append(out, ext)
		}

		if ov.Env.ActiveSlots > activeAccounted {
			extra := ov.Env.ActiveSlots - activeAccounted
			for i := 1; i <= extra; i++ {
				tag := fmt.Sprintf("slot_%d", i)
				title := "节点外部修复进程"
				if extra > 1 {
					title = fmt.Sprintf("节点外部修复进程 #%d", i)
				}
				ext := buildExternalLegacyManagedTask(node, tag, title, "")
				extMap[ext.ID] = ext
				out = append(out, ext)
			}
		}
	}

	s.mu.Lock()
	s.externalTasks = extMap
	s.mu.Unlock()
	return out
}

// GetExternalTask returns a cached standalone node task by its synthesized external ID.
func (s *Scheduler) GetExternalTask(id string) (ManagedTask, bool) {
	s.mu.Lock()
	t, ok := s.externalTasks[id]
	s.mu.Unlock()
	if ok {
		return cloneManagedTask(t), true
	}
	if strings.HasPrefix(id, "node_") && s.poolStore != nil && s.mgr != nil {
		nodesList := s.EvaluateNodes(context.Background())
		_ = s.collectExternalTasks(nodesList, s.poolStore.List())
		s.mu.Lock()
		t, ok = s.externalTasks[id]
		s.mu.Unlock()
		if ok {
			return cloneManagedTask(t), true
		}
	}
	return ManagedTask{}, false
}

// BuildSnapshot returns the full current TaskPoolSnapshot (tasks + summary + node readiness).
func (s *Scheduler) BuildSnapshot(ctx context.Context) TaskPoolSnapshot {
	var poolTasks []ManagedTask
	if s.poolStore != nil {
		poolTasks = s.poolStore.List()
	}
	nodesList := s.EvaluateNodes(ctx)
	extTasks := s.collectExternalTasks(nodesList, poolTasks)

	tasks := make([]ManagedTask, 0, len(poolTasks)+len(extTasks))
	tasks = append(tasks, poolTasks...)
	tasks = append(tasks, extTasks...)
	sortManagedTasksForList(tasks)

	var sum TaskPoolSummary
	sum.Total = len(tasks)
	for _, t := range tasks {
		switch t.State {
		case StatePending:
			sum.Pending++
		case StatePaused:
			sum.Paused++
		case StateDispatching:
			sum.Dispatching++
		case StateRunning:
			sum.Running++
		case StateSucceeded:
			sum.Succeeded++
		case StateFailed:
			sum.Failed++
		case StateCancelled:
			sum.Cancelled++
		}
	}
	sum.TotalNodes = len(nodesList)
	for _, n := range nodesList {
		if n.EligibleForRun {
			sum.ReadyNodes++
			sum.FreeSlots += n.FreeSlots
		}
	}
	return TaskPoolSnapshot{
		Tasks:     tasks,
		Summary:   sum,
		Nodes:     nodesList,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
}

func buildSubmitTaskRequestFromManaged(task ManagedTask) SubmitTaskRequest {
	ltxFast := task.Spec.LTXFast
	ltxLarge := task.Spec.LTXLargeCanvas
	autoUpload := task.Spec.AutoUpload
	cleanup := task.Spec.CleanupStagedInput
	encSettings := task.Spec.EncoderSettings
	uploadSuffix := task.Spec.UploadSuffix

	gpuIdx := strings.TrimSpace(task.Spec.GPUIndex)
	if task.Dispatch.Mode == DispatchModePinned && strings.TrimSpace(task.Dispatch.TargetGPU) != "" {
		gpuIdx = strings.TrimSpace(task.Dispatch.TargetGPU)
	}

	uploadMode := strings.ToLower(strings.TrimSpace(task.Spec.UploadMode))
	if uploadMode == "drive_mount" {
		uploadMode = ""
	}

	req := SubmitTaskRequest{
		PoolTaskID:         task.ID,
		Mode:               task.Spec.Mode,
		InputSource:        task.InputSource,
		InputDir:           task.InputDir,
		OutputPattern:      task.Spec.OutputPattern,
		OutputFormat:       task.Spec.OutputFormat,
		Model:              task.Spec.Model,
		Codec:              task.Spec.Codec,
		CQ:                 task.Spec.CQ,
		LTXFast:            &ltxFast,
		LTXLargeCanvas:     &ltxLarge,
		LTXOverlap:         task.Spec.LTXOverlap,
		LTXVAEEncoder:      task.Spec.LTXVAEEncoder,
		LTXVAEDecoder:      task.Spec.LTXVAEDecoder,
		LTXSeed:            task.Spec.LTXSeed,
		Upscale:            task.Spec.Upscale,
		UpscaleHeight:      task.Spec.UpscaleHeight,
		EncoderSettings:    &encSettings,
		AutoUpload:         &autoUpload,
		UploadMode:         uploadMode,
		UploadSuffix:       &uploadSuffix,
		DriveDest:          "",
		GPUIndex:           gpuIdx,
		CleanupStagedInput: &cleanup,
		ForceStart:         true,
	}

	if task.InputSource == "batch" {
		if len(task.InputItems) > 0 {
			manifestItems := make([]TaskInputManifestItem, 0, len(task.InputItems))
			for _, it := range task.InputItems {
				manifestItems = append(manifestItems, TaskInputManifestItem(it))
				if it.Source == "remote" || it.Source == "shared_path" {
					req.InputPaths = append(req.InputPaths, it.Path)
				}
			}
			req.InputItems = manifestItems
		}
		return req
	}

	if task.InputSource == "dir" {
		return req
	}

	if task.InputItem != nil {
		req.InputSource = task.InputItem.Source
		switch task.InputItem.Source {
		case "url":
			req.VideoURL = task.InputItem.URL
			req.InputFileName = task.InputItem.FileName
		case "rclone":
			req.InputRclonePath = task.InputItem.RclonePath
			req.InputFileName = task.InputItem.FileName
		case "shared_path", "remote":
			req.InputPath = task.InputItem.Path
		}
	}
	return req
}

// PublishTasks creates 1 or N ManagedTasks in local storage and triggers immediate scheduling.
func (s *Scheduler) PublishTasks(ctx context.Context, req PublishTasksRequest) (*PublishTasksResponse, error) {
	if err := ValidatePublishRequest(&req); err != nil {
		return nil, err
	}
	var baseCfg config.JasnaConfig
	if s.mgr != nil && s.mgr.store != nil {
		baseCfg = s.mgr.store.Get().Jasna
	} else {
		baseCfg = config.DefaultConfig().Jasna
	}

	outFmt := strings.ToLower(strings.TrimSpace(req.OutputFormat))
	if outFmt == "" {
		outFmt = baseCfg.OutputFormat
	}
	if outFmt != "mp4" && outFmt != "mkv" {
		outFmt = "mp4"
	}
	codec := strings.TrimSpace(req.Codec)
	if codec == "" {
		codec = baseCfg.Codec
	}
	cq := req.CQ
	if cq == 0 {
		cq = baseCfg.CQ
	}
	ltxFast := baseCfg.LTXFast
	if req.LTXFast != nil {
		ltxFast = *req.LTXFast
	}
	ltxLarge := baseCfg.LTXLargeCanvas
	if req.LTXLargeCanvas != nil {
		ltxLarge = *req.LTXLargeCanvas
	}
	overlap := req.LTXOverlap
	if overlap == 0 {
		overlap = baseCfg.LTXOverlap
	}
	vaeEnc := req.LTXVAEEncoder
	if vaeEnc == "" {
		vaeEnc = baseCfg.LTXVAEEncoder
	}
	vaeDec := req.LTXVAEDecoder
	if vaeDec == "" {
		vaeDec = baseCfg.LTXVAEDecoder
	}
	seed := req.LTXSeed
	if seed == 0 {
		seed = baseCfg.LTXSeed
	}
	upscale := req.Upscale
	if upscale == "" {
		upscale = baseCfg.Upscale
	}
	upscaleH := req.UpscaleHeight
	if upscaleH == 0 {
		upscaleH = baseCfg.UpscaleHeight
	}
	encSettings := baseCfg.EncoderSettings
	if req.EncoderSettings != nil {
		encSettings = strings.TrimSpace(*req.EncoderSettings)
	}
	autoUpload := baseCfg.AutoUpload
	if req.AutoUpload != nil {
		autoUpload = *req.AutoUpload
	}
	if req.Mode == "trial" {
		autoUpload = false
	}
	uploadMode := strings.ToLower(strings.TrimSpace(req.UploadMode))
	if !autoUpload || req.Mode == "trial" {
		uploadMode = "none"
	} else if uploadMode == "drive_mount" {
		uploadMode = ""
	}
	uploadSuffix := baseCfg.UploadSuffix
	if req.UploadSuffix != nil {
		uploadSuffix = *req.UploadSuffix
	}
	driveDest := ""
	cleanupStaged := true
	if baseCfg.CleanupStagedInput != nil {
		cleanupStaged = *baseCfg.CleanupStagedInput
	}
	if req.CleanupStagedInput != nil {
		cleanupStaged = *req.CleanupStagedInput
	}
	outPattern := strings.TrimSpace(req.OutputPattern)
	if outPattern == "" {
		outPattern = DefaultOutputPattern(req.Mode)
	}

	spec := TaskSpec{
		Mode:               req.Mode,
		Model:              req.Model,
		ModelLabel:         ModelDisplayName(req.Model),
		OutputFormat:       outFmt,
		Codec:              codec,
		CQ:                 cq,
		LTXFast:            ltxFast,
		LTXLargeCanvas:     ltxLarge,
		LTXOverlap:         overlap,
		LTXVAEEncoder:      vaeEnc,
		LTXVAEDecoder:      vaeDec,
		LTXSeed:            seed,
		Upscale:            upscale,
		UpscaleHeight:      upscaleH,
		EncoderSettings:    encSettings,
		AutoUpload:         autoUpload,
		UploadMode:         uploadMode,
		UploadSuffix:       uploadSuffix,
		DriveDest:          driveDest,
		OutputPattern:      outPattern,
		GPUIndex:           req.Dispatch.TargetGPU,
		CleanupStagedInput: cleanupStaged,
	}

	dispatch := req.Dispatch
	if dispatch.MaxRetries == 0 && dispatch.AllowAutoReassign && dispatch.Mode != DispatchModePinned {
		dispatch.MaxRetries = 2
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	var toCreate []ManagedTask
	batchID := ""

	if req.InputSource == "dir" {
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = "目录批处理: " + path.Base(req.InputDir)
		}
		toCreate = append(toCreate, ManagedTask{
			ID:          "mt_" + randomHex(4),
			Title:       title,
			InputSource: "dir",
			InputDir:    req.InputDir,
			Spec:        spec,
			Dispatch:    dispatch,
			State:       StatePending,
			WaitReason:  "等待调度器评估可用节点...",
			CreatedAt:   nowISO,
			QueuedAt:    nowISO,
			UpdatedAt:   nowISO,
		})
	} else if len(req.Inputs) > 1 && req.SplitMode == SplitModeSingleBatch {
		batchID = "batch_" + randomHex(4)
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = strings.TrimSpace(req.BatchName)
		}
		if title == "" {
			_, firstStem := DeriveInputItemName(req.Inputs[0])
			title = fmt.Sprintf("批量 %d 部 · %s 等", len(req.Inputs), firstStem)
		}
		toCreate = append(toCreate, ManagedTask{
			ID:          "mt_" + randomHex(4),
			Title:       title,
			BatchID:     batchID,
			BatchName:   strings.TrimSpace(req.BatchName),
			BatchIndex:  1,
			BatchTotal:  1,
			InputSource: "batch",
			InputItems:  append([]TaskInputItem(nil), req.Inputs...),
			TotalItems:  len(req.Inputs),
			Spec:        spec,
			Dispatch:    dispatch,
			State:       StatePending,
			WaitReason:  "等待调度器评估可用节点...",
			CreatedAt:   nowISO,
			QueuedAt:    nowISO,
			UpdatedAt:   nowISO,
		})
	} else {
		total := len(req.Inputs)
		if total > 1 {
			batchID = "batch_" + randomHex(4)
		}
		for idx, item := range req.Inputs {
			itemCopy := item
			fileName, stem := DeriveInputItemName(item)
			title := strings.TrimSpace(req.Title)
			if title == "" || total > 1 {
				if fileName != "" {
					title = fileName
				} else {
					title = stem
				}
			}
			specCopy := spec
			if total > 1 {
				specCopy.OutputPath = ""
			}
			toCreate = append(toCreate, ManagedTask{
				ID:          "mt_" + randomHex(4),
				Title:       title,
				BatchID:     batchID,
				BatchName:   strings.TrimSpace(req.BatchName),
				BatchIndex:  idx + 1,
				BatchTotal:  total,
				InputSource: item.Source,
				InputItem:   &itemCopy,
				Spec:        specCopy,
				Dispatch:    dispatch,
				State:       StatePending,
				WaitReason:  "等待调度器评估可用节点...",
				CreatedAt:   nowISO,
				QueuedAt:    nowISO,
				UpdatedAt:   nowISO,
			})
		}
	}

	created := s.poolStore.AddBatch(toCreate)

	// Persist task-form preferences locally without overwriting batch-deploy or per-node defaults
	if s.mgr != nil && s.mgr.store != nil {
		_, _ = s.mgr.store.Update(func(c *config.AppConfig) {
			c.Jasna.DefaultMode = spec.Mode
			c.Jasna.DefaultModel = spec.Model
			c.Jasna.OutputFormat = spec.OutputFormat
			c.Jasna.Codec = spec.Codec
			c.Jasna.CQ = spec.CQ
			c.Jasna.LTXFast = spec.LTXFast
			c.Jasna.LTXLargeCanvas = spec.LTXLargeCanvas
			c.Jasna.LTXOverlap = spec.LTXOverlap
			c.Jasna.LTXVAEEncoder = spec.LTXVAEEncoder
			c.Jasna.LTXVAEDecoder = spec.LTXVAEDecoder
			c.Jasna.LTXSeed = spec.LTXSeed
			c.Jasna.Upscale = spec.Upscale
			c.Jasna.UpscaleHeight = spec.UpscaleHeight
			c.Jasna.EncoderSettings = spec.EncoderSettings
			if spec.Mode == "run" {
				c.Jasna.AutoUpload = spec.AutoUpload
				c.Jasna.UploadSuffix = spec.UploadSuffix
				c.Jasna.DefaultSplitMode = string(req.SplitMode)
			}
			c.Jasna.DefaultDispatchMode = string(dispatch.Mode)
			v := spec.CleanupStagedInput
			c.Jasna.CleanupStagedInput = &v
		})
	}

	s.recordPoolEvent(eventlog.LevelInfo, "jasna.pool_published",
		fmt.Sprintf("已发布 %d 个任务到本地调度池", len(created)),
		fmt.Sprintf("模式: %s | 调度策略: %s | 来源: %s", spec.Mode, dispatch.Mode, req.InputSource),
		dispatch.TargetNode, batchID)

	// Trigger immediate synchronous evaluation once, then async nudge for any remaining items.
	s.runDispatchCycle()
	s.emitSnapshot(true)

	// Re-read created items with post-dispatch state
	refreshedCreated := make([]ManagedTask, 0, len(created))
	for _, c := range created {
		if latest, ok := s.poolStore.Get(c.ID); ok {
			refreshedCreated = append(refreshedCreated, latest)
		} else {
			refreshedCreated = append(refreshedCreated, c)
		}
	}

	return &PublishTasksResponse{
		Tasks:    refreshedCreated,
		BatchID:  batchID,
		Snapshot: s.BuildSnapshot(ctx),
	}, nil
}

// UpdateTask updates mutable scheduling/spec fields on a non-running ManagedTask.
func (s *Scheduler) UpdateTask(ctx context.Context, id string, req UpdateManagedTaskRequest) (*ManagedTask, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	updated, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if t.State == StateRunning || t.State == StateDispatching {
			return errors.New("运行中或正在派发的任务不支持直接修改配置，请先取消后再编辑重派")
		}
		if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
			t.Title = strings.TrimSpace(*req.Title)
		}
		if req.Priority != nil {
			t.Priority = *req.Priority
		}
		if req.Dispatch != nil {
			dp := *req.Dispatch
			dp.Mode = DispatchMode(strings.ToLower(strings.TrimSpace(string(dp.Mode))))
			if dp.Mode == "" {
				dp.Mode = DispatchModeAuto
			}
			switch dp.Mode {
			case DispatchModeAuto, DispatchModePool, DispatchModePinned:
			default:
				return errors.New("无效的调度模式")
			}
			dp.TargetNode = strings.TrimSpace(dp.TargetNode)
			if dp.TargetGPU != "" {
				norm, err := config.NormalizeGPUIndex(dp.TargetGPU)
				if err != nil {
					return err
				}
				dp.TargetGPU = norm
			}
			if dp.Mode == DispatchModePinned && dp.TargetNode == "" {
				return errors.New("指定节点模式下必须选择目标算力节点")
			}
			if dp.Mode == DispatchModePool && len(dp.CandidateNodes) == 0 {
				return errors.New("自定义节点池模式下请至少选择一个候选节点")
			}
			if taskUsesNodeLocalInput(*t) {
				if dp.Mode != DispatchModePinned {
					return errors.New("节点本地文件/目录任务仅支持指定单节点调度")
				}
				origNode := strings.TrimSpace(t.Dispatch.TargetNode)
				if origNode == "" {
					origNode = strings.TrimSpace(t.AssignedNode)
				}
				if origNode != "" && dp.TargetNode != origNode {
					return errors.New("节点本地文件/目录任务不可更换执行节点，如需换节点请改用 URL / rclone / 共享路径重新发布")
				}
			}
			t.Dispatch = dp
			t.Spec.GPUIndex = dp.TargetGPU
		}
		if req.Spec != nil {
			sp := *req.Spec
			if strings.EqualFold(strings.TrimSpace(sp.UploadMode), "drive_mount") {
				return errors.New("发布任务不支持 Google Drive 挂载拷贝，请由执行节点独立配置")
			}
			if sp.Model != "" {
				sp.ModelLabel = ModelDisplayName(sp.Model)
			}
			sp.UploadMode = strings.ToLower(strings.TrimSpace(sp.UploadMode))
			if !sp.AutoUpload || sp.Mode == "trial" {
				sp.UploadMode = "none"
			}
			sp.OutputPath = ""
			sp.OutputDir = ""
			sp.LocalCopyDir = ""
			sp.DriveDest = ""
			t.Spec = sp
		}
		t.UpdatedAt = nowISO
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.emitSnapshot(true)
	if updated.State == StatePending {
		s.Nudge()
	}
	return &updated, nil
}

// PauseTask pauses a pending task so it stays in local storage without being dispatched.
func (s *Scheduler) PauseTask(id string) (*ManagedTask, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	updated, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if t.State != StatePending {
			return errors.New("仅支持暂停等待调度中的任务")
		}
		t.State = StatePaused
		t.WaitReason = "已手动暂停调度"
		t.UpdatedAt = nowISO
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.emitSnapshot(true)
	return &updated, nil
}

// UnpauseTask resumes a paused task back into pending state and nudges the scheduler.
func (s *Scheduler) UnpauseTask(id string) (*ManagedTask, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	updated, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if t.State != StatePaused {
			return errors.New("仅支持恢复已暂停的任务")
		}
		t.State = StatePending
		t.WaitReason = "恢复排队，等待调度器分配..."
		t.UpdatedAt = nowISO
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.emitSnapshot(true)
	s.Nudge()
	return &updated, nil
}

// DispatchNow optionally updates target node/GPU and triggers immediate scheduling.
func (s *Scheduler) DispatchNow(ctx context.Context, id string, req DispatchNowRequest) (*ManagedTask, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	targetNode := strings.TrimSpace(req.TargetNode)
	targetGPU := strings.TrimSpace(req.TargetGPU)
	if targetGPU != "" {
		norm, err := config.NormalizeGPUIndex(targetGPU)
		if err != nil {
			return nil, err
		}
		targetGPU = norm
	}

	_, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if t.State != StatePending && t.State != StatePaused {
			return errors.New("仅支持对排队中或已暂停的任务触发立即调度")
		}
		t.State = StatePending
		t.Priority = max(t.Priority, 10)
		if targetNode != "" {
			if taskUsesNodeLocalInput(*t) {
				origNode := strings.TrimSpace(t.Dispatch.TargetNode)
				if origNode == "" {
					origNode = strings.TrimSpace(t.AssignedNode)
				}
				if origNode != "" && targetNode != origNode {
					return errors.New("节点本地文件/目录任务不可派发至其他节点")
				}
			}
			t.Dispatch.Mode = DispatchModePinned
			t.Dispatch.TargetNode = targetNode
			t.Dispatch.TargetGPU = targetGPU
			t.Spec.GPUIndex = targetGPU
		}
		t.WaitReason = "已触发立即调度..."
		t.UpdatedAt = nowISO
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.runDispatchCycle()
	s.emitSnapshot(true)
	cur, _ := s.poolStore.Get(id)
	return &cur, nil
}

// CancelTask cancels either a local pending/paused task, an active remote task, or an external node task.
func (s *Scheduler) CancelTask(ctx context.Context, id string) (*ManagedTask, error) {
	cur, ok := s.poolStore.Get(id)
	if !ok {
		ext, extOK := s.GetExternalTask(id)
		if !extOK {
			return nil, fmt.Errorf("未找到任务 %q", id)
		}
		if ext.AssignedNode == "" || ext.RemoteTaskID == "" {
			return nil, errors.New("节点外部进程请进入该节点终端手动停止")
		}
		if err := s.mgr.CancelTask(ctx, ext.AssignedNode, ext.RemoteTaskID); err != nil {
			return nil, err
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		ext.State = StateCancelled
		ext.Stage = "cancelled"
		ext.TmuxAlive = false
		ext.Error = "用户手动取消"
		ext.FinishedAt = nowISO
		ext.UpdatedAt = nowISO
		s.mu.Lock()
		if s.externalTasks == nil {
			s.externalTasks = make(map[string]ManagedTask)
		}
		s.externalTasks[ext.ID] = cloneManagedTask(ext)
		s.mu.Unlock()
		s.emitSnapshot(true)
		s.Nudge()
		return &ext, nil
	}
	if cur.State == StateRunning || cur.State == StateDispatching {
		if cur.AssignedNode != "" && cur.RemoteTaskID != "" {
			if s.mgr.requireOnlineSession(cur.AssignedNode) == nil {
				if err := s.mgr.CancelTask(ctx, cur.AssignedNode, cur.RemoteTaskID); err != nil {
					return nil, err
				}
			} else {
				s.mgr.purgeSessionCaches(cur.AssignedNode)
			}
		}
	}
	nowISO := time.Now().UTC().Format(time.RFC3339)
	updated, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if isManagedTerminalState(t.State) && t.State != StateCancelled {
			return errors.New("任务已处于终态")
		}
		t.State = StateCancelled
		t.Stage = "cancelled"
		t.TmuxAlive = false
		t.WaitReason = ""
		t.Error = "用户手动取消"
		t.FinishedAt = nowISO
		t.UpdatedAt = nowISO
		finishLatestAttempt(t, "cancelled", "用户手动取消", nowISO)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.emitSnapshot(true)
	s.Nudge()
	return &updated, nil
}

// RetryTask either resumes in-place on the original node or re-queues for multi-node dispatch.
func (s *Scheduler) RetryTask(ctx context.Context, id string, req RetryManagedTaskRequest) (*ManagedTask, error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "redispatch"
	}
	cur, ok := s.poolStore.Get(id)
	if !ok {
		ext, extOK := s.GetExternalTask(id)
		if !extOK {
			return nil, fmt.Errorf("未找到任务 %q", id)
		}
		if mode != "resume_in_place" {
			return nil, errors.New("节点独立任务仅支持原节点续传，如需跨节点重跑请点击「复用配置」重新发布")
		}
		if ext.AssignedNode == "" || ext.RemoteTaskID == "" {
			return nil, errors.New("该节点独立任务缺少远端任务记录，无法原节点续传")
		}
		resumed, err := s.mgr.ResumeTask(ctx, ext.AssignedNode, ext.RemoteTaskID)
		if err != nil {
			return nil, err
		}
		nowISO := time.Now().UTC().Format(time.RFC3339)
		ext.State = StateRunning
		ext.Stage = resumed.Stage
		ext.Stages = append([]StageStep(nil), resumed.Stages...)
		ext.Error = ""
		ext.FinishedAt = ""
		ext.UpdatedAt = nowISO
		ext.ResumeCount = resumed.ResumeCount
		ext.TmuxAlive = resumed.TmuxAlive
		s.mu.Lock()
		if s.externalTasks == nil {
			s.externalTasks = make(map[string]ManagedTask)
		}
		s.externalTasks[ext.ID] = cloneManagedTask(ext)
		s.mu.Unlock()
		s.emitSnapshot(true)
		return &ext, nil
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	if mode == "resume_in_place" {
		if cur.AssignedNode == "" || cur.RemoteTaskID == "" {
			return nil, errors.New("该任务尚无原节点执行记录，请使用重新派发模式")
		}
		resumed, err := s.mgr.ResumeTask(ctx, cur.AssignedNode, cur.RemoteTaskID)
		if err != nil {
			return nil, err
		}
		updated, err := s.poolStore.Update(id, func(t *ManagedTask) error {
			t.State = StateRunning
			t.Stage = resumed.Stage
			t.Stages = append([]StageStep(nil), resumed.Stages...)
			t.Error = ""
			t.FinishedAt = ""
			t.UpdatedAt = nowISO
			t.ResumeCount = resumed.ResumeCount
			t.Attempts = append(t.Attempts, TaskAttempt{
				Attempt:      len(t.Attempts) + 1,
				NodeKey:      cur.AssignedNode,
				NodeName:     cur.AssignedNodeName,
				Provider:     cur.AssignedProvider,
				GPUIndex:     resumed.GPUIndex,
				RemoteTaskID: resumed.ID,
				StartedAt:    nowISO,
				Status:       "running",
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.emitSnapshot(true)
		return &updated, nil
	}

	nextOrder := s.poolStore.NextQueueOrder()
	_, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if t.State == StateRunning || t.State == StateDispatching {
			return errors.New("运行中的任务无法重新派发，请先取消")
		}
		if req.Dispatch != nil {
			dp := *req.Dispatch
			dp.Mode = DispatchMode(strings.ToLower(strings.TrimSpace(string(dp.Mode))))
			if dp.Mode == "" {
				dp.Mode = DispatchModeAuto
			}
			dp.TargetNode = strings.TrimSpace(dp.TargetNode)
			if dp.TargetGPU != "" {
				norm, gErr := config.NormalizeGPUIndex(dp.TargetGPU)
				if gErr != nil {
					return gErr
				}
				dp.TargetGPU = norm
			}
			if dp.Mode == DispatchModePinned && dp.TargetNode == "" {
				return errors.New("指定节点模式下必须选择目标算力节点")
			}
			if dp.Mode == DispatchModePool && len(dp.CandidateNodes) == 0 {
				return errors.New("自定义节点池模式下请至少选择一个候选节点")
			}
			if taskUsesNodeLocalInput(*t) {
				if dp.Mode != DispatchModePinned {
					return errors.New("节点本地文件/目录任务仅支持在原指定节点重跑")
				}
				origNode := strings.TrimSpace(t.Dispatch.TargetNode)
				if origNode == "" {
					origNode = strings.TrimSpace(t.AssignedNode)
				}
				if origNode != "" && dp.TargetNode != origNode {
					return errors.New("节点本地文件/目录任务不可换节点重跑，如需换节点请改用 URL / rclone / 共享路径重新发布")
				}
			}
			t.Dispatch = dp
			t.Spec.GPUIndex = dp.TargetGPU
		} else if taskUsesNodeLocalInput(*t) {
			origNode := strings.TrimSpace(t.Dispatch.TargetNode)
			if origNode == "" {
				origNode = strings.TrimSpace(t.AssignedNode)
			}
			if origNode != "" {
				t.Dispatch.Mode = DispatchModePinned
				t.Dispatch.TargetNode = origNode
			}
		}
		t.State = StatePending
		t.QueueOrder = nextOrder
		t.AssignedNode = ""
		t.AssignedNodeName = ""
		t.AssignedProvider = ""
		t.AssignedGPU = ""
		t.RemoteTaskID = ""
		t.Stage = ""
		t.LastStage = ""
		t.Stages = nil
		t.Progress = 0
		t.ProgressText = ""
		t.NeedsConfirm = false
		t.ConfirmPrompt = ""
		t.TmuxAlive = false
		t.Resumable = false
		t.HasResumeCache = false
		t.Error = ""
		t.ExitCode = 0
		t.FinishedAt = ""
		t.DispatchedAt = ""
		t.StartedAt = ""
		t.DurationSec = 0
		t.QueuedAt = nowISO
		t.UpdatedAt = nowISO
		t.WaitReason = "已重新排队，等待调度器分配节点..."
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.runDispatchCycle()
	s.emitSnapshot(true)
	res, _ := s.poolStore.Get(id)
	return &res, nil
}

// DeleteTask deletes a non-active ManagedTask from local storage (and attempts remote record cleanup if present).
func (s *Scheduler) DeleteTask(ctx context.Context, id string) error {
	cur, ok := s.poolStore.Get(id)
	if !ok {
		ext, extOK := s.GetExternalTask(id)
		if !extOK {
			return fmt.Errorf("未找到任务 %q", id)
		}
		if ext.State == StateRunning || ext.State == StateDispatching || ext.State == StatePending || ext.State == StatePaused {
			return errors.New("仅支持删除已完成、失败或已取消的任务记录，请先停止运行中任务")
		}
		if ext.AssignedNode != "" && ext.RemoteTaskID != "" {
			if err := s.mgr.DeleteTask(ctx, ext.AssignedNode, ext.RemoteTaskID); err != nil {
				return err
			}
		}
		s.mu.Lock()
		delete(s.externalTasks, id)
		s.mu.Unlock()
		s.emitSnapshot(true)
		return nil
	}
	if cur.State == StateRunning || cur.State == StateDispatching || cur.State == StatePending || cur.State == StatePaused {
		return errors.New("仅支持删除已完成、失败或已取消的任务记录，请先取消排队或停止运行中任务")
	}
	if cur.AssignedNode != "" && cur.RemoteTaskID != "" {
		_ = s.mgr.DeleteTask(ctx, cur.AssignedNode, cur.RemoteTaskID)
	}
	s.poolStore.Delete(id)
	s.emitSnapshot(true)
	return nil
}
