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
	"strconv"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/nodes"
)

const (
	schedulerFallbackTick      = 3 * time.Second
	progressPushThrottle       = 800 * time.Millisecond
	maxColabReclaimRequeues    = 20
	defaultAutoErrorMaxRetries = 3
	jasnaLicenseCooldown       = 15 * time.Minute
	maxNodeHardConcurrent      = config.MaxNodeConcurrent
	maxKeyConcurrent           = MaxSlotsPerJasnaKey
	gpuOverloadUtilThreshold   = 80.0
	gpuMinFreeVRAMMB           = 8.0 * 1024.0
	colabMissingConfirmStreak  = 3
	colabMissingConfirmGrace   = 90 * time.Second
)

var errGPUOverloadedLowVRAM = errors.New("GPU 负载过高且剩余显存不足")

type gpuOverloadError struct {
	reason string
}

func (e *gpuOverloadError) Error() string {
	return e.reason
}

func (e *gpuOverloadError) Unwrap() error {
	return errGPUOverloadedLowVRAM
}

type nodeCooldownLease struct {
	TaskID string
	Until  time.Time
	Reason string
}

// Scheduler orchestrates local-first ManagedTasks across all eligible compute nodes.
type Scheduler struct {
	mgr       *Manager
	poolStore *TaskPoolStore

	mu                   sync.Mutex
	publishMu            sync.Mutex
	dispatchMu           sync.Mutex
	inFlight             map[string]int // nodeKey -> reserved dispatching slots
	inFlightByKey        map[string]int // keyID -> reserved dispatching slots across cluster
	inFlightByKeyNode    map[string]int // keyID|nodeKey -> reserved dispatching slots
	nodeOfflineStreak    map[string]int
	nodeMissingSince     map[string]time.Time
	missingConfirmStreak int
	missingConfirmGrace  time.Duration
	nowFn                  func() time.Time
	nodeLicenseCooldown    map[string][]nodeCooldownLease
	keyNodeCooldown        map[string][]nodeCooldownLease // keyID|nodeKey -> residual 15m leases
	keyLimitBlocked        map[string]nodeCooldownLease   // keyID -> 15m protection block on runtime limit error
	nodeLimitBlocked       map[string]nodeCooldownLease   // legacy nodeKey -> 15m protection block
	seenLicenseLimitEvents map[string]time.Time           // evKey -> first detected timestamp
	seenOverview           map[string]bool
	seenActivated         map[string]bool
	externalTasks         map[string]ManagedTask
	lastExternalSig       map[string]string
	notifiedTerminal      map[string]struct{}
	mediaProbeInFlight    map[string]bool
	mediaProbeLastAttempt map[string]time.Time
	probeMediaFn          func(ctx context.Context, session string, paths []string, dir string) ([]MediaProbeItem, error)
	onChange              func(TaskPoolSnapshot)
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
		mgr:                 mgr,
		poolStore:           poolStore,
		inFlight:             make(map[string]int),
		inFlightByKey:        make(map[string]int),
		inFlightByKeyNode:    make(map[string]int),
		nodeOfflineStreak:    make(map[string]int),
		nodeMissingSince:     make(map[string]time.Time),
		missingConfirmStreak: colabMissingConfirmStreak,
		missingConfirmGrace:  colabMissingConfirmGrace,
		nowFn:                  time.Now,
		nodeLicenseCooldown:    make(map[string][]nodeCooldownLease),
		keyNodeCooldown:        make(map[string][]nodeCooldownLease),
		keyLimitBlocked:        make(map[string]nodeCooldownLease),
		nodeLimitBlocked:       make(map[string]nodeCooldownLease),
		seenLicenseLimitEvents: make(map[string]time.Time),
		seenOverview:           make(map[string]bool),
		seenActivated:         make(map[string]bool),
		externalTasks:         make(map[string]ManagedTask),
		lastExternalSig:       make(map[string]string),
		notifiedTerminal:      make(map[string]struct{}),
		mediaProbeInFlight:    make(map[string]bool),
		mediaProbeLastAttempt: make(map[string]time.Time),
		nudgeCh:               make(chan struct{}, 1),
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
	delete(s.seenActivated, nodeKey)
	delete(s.lastExternalSig, nodeKey)
	delete(s.nodeOfflineStreak, nodeKey)
	delete(s.nodeMissingSince, nodeKey)
	if canon != "" && canon != nodeKey {
		delete(s.seenOverview, canon)
		delete(s.seenActivated, canon)
		delete(s.lastExternalSig, canon)
		delete(s.nodeOfflineStreak, canon)
		delete(s.nodeMissingSince, canon)
	}
	s.mu.Unlock()
}

// NotifyNodesChanged triggers a debounced task_pool snapshot broadcast and wakes the scheduler when session availability updates.
func (s *Scheduler) NotifyNodesChanged() {
	s.Nudge()
	s.emitSnapshot(false)
}

// NotifyQuotaUpdated triggers a debounced task_pool snapshot broadcast without waking a dispatch cycle.
func (s *Scheduler) NotifyQuotaUpdated() {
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

func inFlightKey(nodeKey string) string {
	if canon := canonicalSessionKey(nodeKey); canon != "" {
		return canon
	}
	return strings.TrimSpace(nodeKey)
}

func normalizeGPUIndexKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "auto") {
		return ""
	}
	return s
}

func gpuFreeVRAMMB(g GPUStatus) float64 {
	if g.MemTotalMB <= 0 {
		return 0
	}
	return max(0, g.MemTotalMB-g.MemUsedMB)
}

func isGPUOverloadedAndLowVRAM(g GPUStatus) bool {
	if g.MemTotalMB <= 0 {
		return false
	}
	return g.UtilPercent > gpuOverloadUtilThreshold && gpuFreeVRAMMB(g) < gpuMinFreeVRAMMB
}

func formatGPUOverloadReason(g GPUStatus, includeIndex bool) string {
	freeGB := gpuFreeVRAMMB(g) / 1024.0
	if includeIndex {
		return fmt.Sprintf("GPU #%d 负载过高且剩余显存不足（负载 %.0f%% > 80%%，剩余显存 %.1f GB < 8 GB）", g.Index, g.UtilPercent, freeGB)
	}
	return fmt.Sprintf("GPU 负载过高且剩余显存不足（负载 %.0f%% > 80%%，剩余显存 %.1f GB < 8 GB）", g.UtilPercent, freeGB)
}

func checkGPUHealthForDispatch(gpus []GPUStatus, targetGPU string, busyGPUs []string, allowShare bool) (bool, string) {
	if len(gpus) == 0 {
		return true, ""
	}
	target := normalizeGPUIndexKey(targetGPU)
	if target != "" {
		for _, g := range gpus {
			if strconv.Itoa(g.Index) == target {
				if isGPUOverloadedAndLowVRAM(g) {
					return false, formatGPUOverloadReason(g, len(gpus) > 1)
				}
				return true, ""
			}
		}
		return true, ""
	}
	if len(gpus) == 1 {
		if isGPUOverloadedAndLowVRAM(gpus[0]) {
			return false, formatGPUOverloadReason(gpus[0], false)
		}
		return true, ""
	}

	busySet := make(map[string]bool, len(busyGPUs))
	if !allowShare {
		for _, bg := range busyGPUs {
			if nb := normalizeGPUIndexKey(bg); nb != "" {
				busySet[nb] = true
			}
		}
	}

	var overloaded []GPUStatus
	for _, g := range gpus {
		if !allowShare && busySet[strconv.Itoa(g.Index)] {
			continue
		}
		if !isGPUOverloadedAndLowVRAM(g) {
			return true, ""
		}
		overloaded = append(overloaded, g)
	}
	if len(overloaded) > 0 {
		sort.SliceStable(overloaded, func(i, j int) bool {
			return overloaded[i].Index < overloaded[j].Index
		})
		if len(overloaded) == 1 {
			return false, formatGPUOverloadReason(overloaded[0], true)
		}
		blocked := overloaded[0]
		return false, fmt.Sprintf("所有可用 GPU 均负载过高且剩余显存不足（如 GPU #%d 负载 %.0f%% > 80%%，剩余显存 %.1f GB < 8 GB）",
			blocked.Index, blocked.UtilPercent, gpuFreeVRAMMB(blocked)/1024.0)
	}
	return true, ""
}

func checkOverviewGPUHealthForDispatch(ov *DeviceOverview, targetGPU string) error {
	if ov == nil {
		return nil
	}
	gpus := ov.GPUs
	if len(gpus) == 0 && ov.GPU != nil {
		gpus = []GPUStatus{*ov.GPU}
	}
	if ok, reason := checkGPUHealthForDispatch(gpus, targetGPU, nil, true); !ok {
		return &gpuOverloadError{reason: reason}
	}
	return nil
}

func pickFreeGPUForNode(cand NodeScheduleCandidate, busyCounts map[string]int, requestedGPU string, allowShare bool) (string, bool) {
	if strings.EqualFold(strings.TrimSpace(cand.Provider), "colab") || len(cand.GPUs) <= 1 {
		return "", true
	}
	reqGPU := normalizeGPUIndexKey(requestedGPU)
	if reqGPU != "" {
		found := false
		var matchedGPU GPUStatus
		for _, g := range cand.GPUs {
			if strconv.Itoa(g.Index) == reqGPU {
				found = true
				matchedGPU = g
				break
			}
		}
		if !found {
			return "", false
		}
		if isGPUOverloadedAndLowVRAM(matchedGPU) {
			return "", false
		}
		if !allowShare && busyCounts[reqGPU] > 0 {
			return "", false
		}
		return reqGPU, true
	}

	freeGPUs := make([]GPUStatus, 0, len(cand.GPUs))
	for _, g := range cand.GPUs {
		if busyCounts[strconv.Itoa(g.Index)] == 0 && !isGPUOverloadedAndLowVRAM(g) {
			freeGPUs = append(freeGPUs, g)
		}
	}
	if len(freeGPUs) > 0 {
		sort.SliceStable(freeGPUs, func(i, j int) bool {
			freeI := gpuFreeVRAMMB(freeGPUs[i])
			freeJ := gpuFreeVRAMMB(freeGPUs[j])
			if freeI != freeJ {
				return freeI > freeJ
			}
			if freeGPUs[i].UtilPercent != freeGPUs[j].UtilPercent {
				return freeGPUs[i].UtilPercent < freeGPUs[j].UtilPercent
			}
			return freeGPUs[i].Index < freeGPUs[j].Index
		})
		return strconv.Itoa(freeGPUs[0].Index), true
	}
	if !allowShare {
		return "", false
	}

	healthyGPUs := make([]GPUStatus, 0, len(cand.GPUs))
	for _, g := range cand.GPUs {
		if !isGPUOverloadedAndLowVRAM(g) {
			healthyGPUs = append(healthyGPUs, g)
		}
	}
	if len(healthyGPUs) == 0 {
		return "", false
	}
	sort.SliceStable(healthyGPUs, func(i, j int) bool {
		bI := busyCounts[strconv.Itoa(healthyGPUs[i].Index)]
		bJ := busyCounts[strconv.Itoa(healthyGPUs[j].Index)]
		if bI != bJ {
			return bI < bJ
		}
		freeI := gpuFreeVRAMMB(healthyGPUs[i])
		freeJ := gpuFreeVRAMMB(healthyGPUs[j])
		if freeI != freeJ {
			return freeI > freeJ
		}
		if healthyGPUs[i].UtilPercent != healthyGPUs[j].UtilPercent {
			return healthyGPUs[i].UtilPercent < healthyGPUs[j].UtilPercent
		}
		return healthyGPUs[i].Index < healthyGPUs[j].Index
	})
	return strconv.Itoa(healthyGPUs[0].Index), true
}

// EvaluateNodes computes current readiness, configuration completeness, slots, and load scores across all nodes.
func (s *Scheduler) EvaluateNodes(ctx context.Context) []NodeScheduleCandidate {
	if s.mgr == nil {
		return []NodeScheduleCandidate{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now()
	appCfg := config.DefaultConfig()
	if s.mgr.store != nil {
		appCfg = s.mgr.store.Get()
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
		if ck := inFlightKey(k); ck != "" {
			inFlightCopy[ck] += v
		}
	}
	inFlightKeyCopy := make(map[string]int, len(s.inFlightByKey))
	for k, v := range s.inFlightByKey {
		if v > 0 {
			inFlightKeyCopy[k] = v
		}
	}
	inFlightKeyNodeCopy := make(map[string]int, len(s.inFlightByKeyNode))
	for k, v := range s.inFlightByKeyNode {
		if v > 0 {
			inFlightKeyNodeCopy[k] = v
		}
	}
	keyNodeCDCopy := make(map[string][]nodeCooldownLease, len(s.keyNodeCooldown))
	for k, leases := range s.keyNodeCooldown {
		if active := mergeCooldownLeases(now, leases); len(active) > 0 {
			keyNodeCDCopy[k] = active
		}
	}
	keyLimitBlockedCopy := make(map[string]nodeCooldownLease, len(s.keyLimitBlocked))
	for k, info := range s.keyLimitBlocked {
		if info.Until.After(now) {
			keyLimitBlockedCopy[k] = info
		}
	}
	s.mu.Unlock()

	poolActiveByNode := make(map[string][]ManagedTask)
	if s.poolStore != nil {
		for _, mt := range s.poolStore.ActiveTasks() {
			if nk := inFlightKey(mt.AssignedNode); nk != "" {
				poolActiveByNode[nk] = append(poolActiveByNode[nk], mt)
			}
		}
	}

	globalKeyUsage := s.buildGlobalKeyRuntimeUsage(now, activeSessions, poolActiveByNode, inFlightKeyCopy, inFlightKeyNodeCopy, keyNodeCDCopy, keyLimitBlockedCopy)

	out := make([]NodeScheduleCandidate, 0, len(activeSessions))
	var needRefresh []string

	for _, sess := range activeSessions {
		nodeKey := strings.TrimSpace(sess.Key)
		if nodeKey == "" {
			nodeKey = sess.Name
		}
		nkKey := inFlightKey(nodeKey)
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
		effUploadMode := strings.ToLower(strings.TrimSpace(nodeCfg.UploadMode))
		if effUploadMode == "" {
			effUploadMode = "none"
		}
		effAutoUpload := nodeCfg.AutoUpload && effUploadMode != "none"
		nodeWorkDir, _, nodeDownloadDir, nodeOutputDir := s.mgr.sessionNodePaths(nodeKey)
		hardMaxConc := min(maxNodeHardConcurrent, max(1, effectiveMaxConcurrent(nodeCfg)))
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
			AutoUpload:    effAutoUpload,
			UploadMode:    effUploadMode,
			WorkDir:       nodeWorkDir,
			DownloadDir:   nodeDownloadDir,
			OutputDir:     nodeOutputDir,
			MaxConcurrent: hardMaxConc,
			InFlightSlots:    inFlightCopy[nkKey],
			GPUCount:         sess.GPUCount,
			DispatchDisabled: s.poolStore != nil && s.poolStore.IsNodeDispatchDisabled(nodeKey),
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
		mergedKeySet := make(map[string]struct{})
		for _, kid := range s.mgr.boundKeyIDsForNode(nkKey) {
			mergedKeySet[kid] = struct{}{}
		}
		if ov.Env.Activated {
			for _, kid := range ov.Env.ActivatedKeyIDs {
				if trimmed := strings.TrimSpace(kid); trimmed != "" {
					mergedKeySet[trimmed] = struct{}{}
				}
			}
		}
		if len(mergedKeySet) > 0 {
			mergedKeys := make([]string, 0, len(mergedKeySet))
			for kid := range mergedKeySet {
				mergedKeys = append(mergedKeys, kid)
			}
			sort.Strings(mergedKeys)
			cand.ActivatedKeyIDs = mergedKeys
			cand.ActivatedKeyNames = make([]string, 0, len(mergedKeys))
			for _, kid := range mergedKeys {
				kname := s.mgr.lookupKeyName(kid)
				if kname == "" {
					kname = kid
				}
				cand.ActivatedKeyNames = append(cand.ActivatedKeyNames, kname)
			}
		}
		cand.LegacyActivated = ov.Env.Activated && len(cand.ActivatedKeyIDs) == 0
		cand.WorkerVersion = ov.Env.WorkerVersion
		cand.DeployBusy = cand.DeployBusy || ov.Env.InstallLocked
		if ov.Env.InstallLocked && cand.DeployStage == "" {
			cand.DeployStage = "deploying"
		}
		cand.RcloneInstalled = ov.Env.RcloneInstalled
		cand.RcloneReady = ov.Env.RcloneInstalled && (ov.Env.RcloneConfigured || (!cand.DeployBusy && strings.TrimSpace(nodeCfg.RcloneConfig) != ""))
		if cand.RcloneReady {
			cand.RcloneQuota = s.mgr.CachedRcloneQuota(nodeKey)
		}
		cand.DriveMounted = ov.Env.DriveMounted
		cand.DiskUsedGB = ov.Env.DiskUsedGB
		cand.DiskTotalGB = ov.Env.DiskTotalGB
		cand.DiskFreeGB = ov.Env.DiskFreeGB
		if len(ov.Env.Disks) > 0 {
			cand.Disks = make([]DiskMountInfo, len(ov.Env.Disks))
			copy(cand.Disks, ov.Env.Disks)
		}
		cand.StorageTargets = s.mgr.CachedStorageTargets(nodeKey, cand.Disks)
		s.mgr.WarmStorageTargetsAsync(nodeKey)

		autoUpgrade := false
		if s.mgr.store != nil {
			autoUpgrade = s.mgr.store.Get().Jasna.AutoUpgradeWorker
		}
		canAutoUpgradeNow := autoUpgrade
		cand.SupportsStaging = isWorkerVersionCompatible(ov.Env.WorkerVersion, minWorkerVersionForStaging) || canAutoUpgradeNow

		gpus := ov.GPUs
		if len(gpus) == 0 && ov.GPU != nil {
			gpus = []GPUStatus{*ov.GPU}
		}
		if strings.EqualFold(provider, "colab") {
			if len(gpus) > 1 {
				gpus = gpus[:1]
			}
			cand.GPUs = gpus
			cand.GPUCount = 1
		} else {
			cand.GPUs = gpus
			if len(gpus) > 0 {
				cand.GPUCount = len(gpus)
			}
			if cand.GPUCount <= 0 {
				cand.GPUCount = 1
			}
		}

		autoLimit := min(hardMaxConc, max(1, cand.GPUCount))
		cand.AutoDispatchLimit = autoLimit

		activeWorkerCount := 0
		uploadOnlyWorkerCount := 0
		activeWorkerRun := 0
		activeWorkerTrial := 0
		activeRemoteIDs := make(map[string]struct{}, len(ov.Tasks))
		activePoolIDs := make(map[string]struct{}, len(ov.Tasks))
		uploadOnlyRemoteIDs := make(map[string]struct{})
		uploadOnlyPoolIDs := make(map[string]struct{})
		remoteGPUByID := make(map[string]string, len(ov.Tasks))
		remoteGPUByPoolID := make(map[string]string, len(ov.Tasks))
		busyGPUCounts := make(map[string]int, len(gpus))
		unknownGPUSlots := 0

		for _, rt := range ov.Tasks {
			if rt.LocalOnly || !isRemoteTaskActive(rt) {
				continue
			}
			activeRemoteIDs[rt.ID] = struct{}{}
			if rt.PoolTaskID != "" {
				activePoolIDs[rt.PoolTaskID] = struct{}{}
			}
			if !isRemoteTaskOccupyingComputeSlot(rt) {
				if isTaskUploadOnly(rt) {
					uploadOnlyWorkerCount++
					uploadOnlyRemoteIDs[rt.ID] = struct{}{}
					if rt.PoolTaskID != "" {
						uploadOnlyPoolIDs[rt.PoolTaskID] = struct{}{}
					}
				}
				continue
			}
			activeWorkerCount++
			if strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
				activeWorkerTrial++
			} else {
				activeWorkerRun++
			}
			g := normalizeGPUIndexKey(rt.GPUIndex)
			remoteGPUByID[rt.ID] = g
			if rt.PoolTaskID != "" {
				remoteGPUByPoolID[rt.PoolTaskID] = g
			}
			if g != "" {
				busyGPUCounts[g]++
			} else if len(gpus) > 1 {
				unknownGPUSlots++
			}
		}

		unreflectedRunning := 0
		unreflectedDispatching := 0
		for _, mt := range poolActiveByNode[nkKey] {
			_, seenRemote := activeRemoteIDs[mt.RemoteTaskID]
			_, seenPool := activePoolIDs[mt.ID]
			reflected := (mt.RemoteTaskID != "" && seenRemote) || seenPool
			if reflected {
				_, isRemoteUploadOnly := uploadOnlyRemoteIDs[mt.RemoteTaskID]
				_, isPoolUploadOnly := uploadOnlyPoolIDs[mt.ID]
				if len(gpus) > 1 && !isManagedTaskUploadOnly(mt) && !isRemoteUploadOnly && !isPoolUploadOnly {
					remGPU := remoteGPUByID[mt.RemoteTaskID]
					if remGPU == "" {
						remGPU = remoteGPUByPoolID[mt.ID]
					}
					if remGPU == "" {
						if mg := normalizeGPUIndexKey(mt.AssignedGPU); mg != "" {
							busyGPUCounts[mg]++
							if unknownGPUSlots > 0 {
								unknownGPUSlots--
							}
						}
					}
				}
				continue
			}
			if isManagedTaskUploadOnly(mt) {
				continue
			}
			if mt.State == StateDispatching {
				unreflectedDispatching++
			} else {
				unreflectedRunning++
				if strings.EqualFold(strings.TrimSpace(mt.Spec.Mode), "trial") {
					activeWorkerTrial++
				} else {
					activeWorkerRun++
				}
			}
			if mg := normalizeGPUIndexKey(mt.AssignedGPU); mg != "" {
				busyGPUCounts[mg]++
			} else if len(gpus) > 1 {
				unknownGPUSlots++
			}
		}

		remoteActive := activeWorkerCount
		adjustedOvActive := ov.ActiveTaskCount - uploadOnlyWorkerCount
		if adjustedOvActive > remoteActive {
			remoteActive = adjustedOvActive
		}
		if ov.Env.ActiveSlots > remoteActive {
			remoteActive = ov.Env.ActiveSlots
		}
		if len(gpus) > 1 && remoteActive > activeWorkerCount {
			unknownGPUSlots += remoteActive - activeWorkerCount
		}

		dispatchingSlots := max(inFlightCopy[nkKey], unreflectedDispatching)
		cand.InFlightSlots = dispatchingSlots
		cand.ActiveSlots = remoteActive + unreflectedRunning + dispatchingSlots

		if len(busyGPUCounts) > 0 {
			busyList := make([]string, 0, len(busyGPUCounts))
			for g, cnt := range busyGPUCounts {
				if cnt > 0 {
					busyList = append(busyList, g)
				}
			}
			sort.Strings(busyList)
			cand.BusyGPUs = busyList
		}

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

		cand.LicenseCooldownUntil = ""
		cand.KeyBlockedReason = ""

		// Base completeness checks
		var trialReasons []string
		if cand.DispatchDisabled {
			trialReasons = append(trialReasons, manualNodeDispatchDisabledReason)
		}
		if !cand.JasnaInstalled {
			trialReasons = append(trialReasons, "未部署 Jasna")
		}
		if cand.DeployBusy {
			trialReasons = append(trialReasons, "正在部署中")
		}

		// Legacy/unkeyed 15-minute cooldown check (slot-level against maxKeyConcurrent=3)
		var legacyTaskLeases []nodeCooldownLease
		for _, rt := range ov.Tasks {
			// Only attribute non-keyed failed/cancelled tasks (or when node has no managed keys) to legacy node cooldown
			if strings.TrimSpace(rt.KeyID) != "" && len(cand.ActivatedKeyIDs) > 0 {
				continue
			}
			if lease, ok := remoteTaskCooldownLease(rt, now); ok {
				legacyTaskLeases = append(legacyTaskLeases, lease)
			}
		}
		legacyLeases := mergeCooldownLeases(now, s.activeNodeLicenseCooldownLeases(nodeKey, now), legacyTaskLeases)
		legacyCooldownSlots := len(legacyLeases)
		legacyLimitBlock, hasLegacyLimitBlock := s.activeNodeLimitBlock(nodeKey, now)

		// Per-key global 3-process / 3-device quota including lingering 15-minute cooldown slots
		managedPermittedSlots := 0
		legacyPermittedSlots := 0
		if cand.LegacyActivated && !hasLegacyLimitBlock {
			legacyPermittedSlots = max(0, maxKeyConcurrent-cand.ActiveSlots-legacyCooldownSlots)
		}
		legacyBlockedByCooldown := (legacyCooldownSlots > 0 || hasLegacyLimitBlock) && legacyPermittedSlots == 0

		var earliestManagedCD time.Time
		var managedBlockReasons []string
		hasManagedCooldown := false

		for _, kid := range cand.ActivatedKeyIDs {
			kst, ok := globalKeyUsage[kid]
			if !ok {
				// Key record might have been deleted from manager while still cached on node
				managedBlockReasons = append(managedBlockReasons, fmt.Sprintf("绑定 Key (%s) 已从管理器移除", kid))
				continue
			}
			if !kst.Enabled {
				managedBlockReasons = append(managedBlockReasons, fmt.Sprintf("绑定 Key「%s」已停用", kst.Name))
				continue
			}
			if !kst.LimitBlockedUntil.IsZero() && kst.LimitBlockedUntil.After(now) {
				hasManagedCooldown = true
				if earliestManagedCD.IsZero() || kst.LimitBlockedUntil.Before(earliestManagedCD) {
					earliestManagedCD = kst.LimitBlockedUntil
				}
				managedBlockReasons = append(managedBlockReasons, fmt.Sprintf("Key「%s」15 分钟限制（至 %s）", kst.Name, kst.LimitBlockedUntil.Local().Format("15:04:05")))
				continue
			}
			if kst.MaxSlots <= 0 {
				managedBlockReasons = append(managedBlockReasons, fmt.Sprintf("Key「%s」可用名额为 0", kst.Name))
				continue
			}
			freeKeyProcs := max(0, kst.MaxSlots-kst.ActiveProcs)
			if freeKeyProcs == 0 {
				if kst.CooldownSlots > 0 && !kst.EarliestCooldownUntil.IsZero() && kst.EarliestCooldownUntil.After(now) {
					hasManagedCooldown = true
					if earliestManagedCD.IsZero() || kst.EarliestCooldownUntil.Before(earliestManagedCD) {
						earliestManagedCD = kst.EarliestCooldownUntil
					}
					managedBlockReasons = append(managedBlockReasons, fmt.Sprintf("Key「%s」名额已满（%d/%d，含 %d 冷却）", kst.Name, kst.ActiveProcs, kst.MaxSlots, kst.CooldownSlots))
				} else {
					managedBlockReasons = append(managedBlockReasons, fmt.Sprintf("Key「%s」名额已满（%d/%d）", kst.Name, kst.ActiveProcs, kst.MaxSlots))
				}
				continue
			}
			managedPermittedSlots += freeKeyProcs
		}

		totalKeyPermittedSlots := managedPermittedSlots + legacyPermittedSlots

		inLicenseCooldown := false
		var cdUntil time.Time
		if totalKeyPermittedSlots == 0 {
			if len(cand.ActivatedKeyIDs) == 0 && legacyBlockedByCooldown {
				if hasLegacyLimitBlock {
					inLicenseCooldown = true
					cdUntil = legacyLimitBlock.Until
				} else if len(legacyLeases) > 0 {
					inLicenseCooldown = true
					cdUntil = legacyLeases[0].Until
				}
			} else if len(cand.ActivatedKeyIDs) > 0 && hasManagedCooldown && !earliestManagedCD.IsZero() {
				inLicenseCooldown = true
				cdUntil = earliestManagedCD
			}
		}

		var licenseCooldownReason string
		if inLicenseCooldown && !cdUntil.IsZero() && cdUntil.After(now) {
			cand.LicenseCooldownUntil = cdUntil.UTC().Format(time.RFC3339)
			rem := cdUntil.Sub(now)
			licenseCooldownReason = fmt.Sprintf("激活码冷却中（剩 %s）",
				FormatDurationCN(int64(math.Ceil(rem.Seconds()))))
		}

		// Compute base available compute slots before applying idle-only Colab remaining time pause.
		baseFreeSlots := 0
		if cand.JasnaInstalled && !cand.DeployBusy && !inLicenseCooldown {
			baseFreeSlots = max(0, autoLimit-cand.ActiveSlots)
			if len(gpus) == 1 {
				if isGPUOverloadedAndLowVRAM(gpus[0]) {
					baseFreeSlots = 0
				}
			} else if len(gpus) > 1 {
				idleGPUs := 0
				for _, g := range gpus {
					if busyGPUCounts[strconv.Itoa(g.Index)] == 0 && !isGPUOverloadedAndLowVRAM(g) {
						idleGPUs++
					}
				}
				availGPUs := max(0, idleGPUs-unknownGPUSlots)
				if availGPUs < baseFreeSlots {
					baseFreeSlots = availGPUs
				}
			}
			if cand.Activated && (len(cand.ActivatedKeyIDs) > 0 || cand.LegacyActivated) {
				if totalKeyPermittedSlots == 0 {
					baseFreeSlots = 0
					if len(managedBlockReasons) > 0 {
						cand.KeyBlockedReason = strings.Join(managedBlockReasons, "；")
					}
				} else if totalKeyPermittedSlots < baseFreeSlots {
					baseFreeSlots = totalKeyPermittedSlots
				}
			}
		}

		if strings.EqualFold(provider, "colab") {
			gpuNames := make([]string, 0, len(cand.GPUs))
			for _, g := range cand.GPUs {
				if strings.TrimSpace(g.Name) != "" {
					gpuNames = append(gpuNames, g.Name)
				}
			}
			deviceType := config.ResolveColabDeviceType(sess.Accelerator, sess.Hardware, sess.Variant, gpuNames...)
			cand.ColabDeviceType = deviceType
			if remHours, _, ok := resolveColabRemainingHours(sess, appCfg, now); ok {
				remRounded := math.Round(remHours*3600) / 3600
				cand.ColabRemainingHours = &remRounded
				if minMins := appCfg.ColabDispatchMinRemainingMinutesForTierDevice(sess.AccountSubscriptionTier, deviceType); minMins > 0 && remHours*60.0 < float64(minMins) {
					cand.ColabDispatchMinMinutes = minMins
					cand.ColabDispatchMinHours = math.Round((float64(minMins)/60.0)*100) / 100
					// Only mark idle, unblocked, and non-overloaded Colab nodes as paused due to low remaining time.
					// Running or overloaded nodes remain eligible_for_run with free_slots=0 so UI displays 满负荷 instead of 暂停/未就绪.
					if cand.Online && cand.OverviewReady && cand.JasnaInstalled && !cand.DeployBusy && !inLicenseCooldown && !cand.DispatchDisabled && cand.ActiveSlots == 0 && baseFreeSlots > 0 {
						cand.ColabDispatchBlocked = true
						cand.ColabDispatchBlockReason = fmt.Sprintf(
							"%s 剩余时间不足（剩 %s < 派发下限 %s），暂停派发新任务",
							deviceType,
							formatRemainingHoursCN(remHours),
							config.FormatColabDurationMinutesCN(minMins),
						)
					}
				}
			}
		}

		if cand.ColabDispatchBlocked && cand.ColabDispatchBlockReason != "" {
			trialReasons = append(trialReasons, cand.ColabDispatchBlockReason)
		}

		cand.EligibleForTrial = cand.Online && cand.OverviewReady && cand.JasnaInstalled && !cand.DeployBusy && !cand.DispatchDisabled && !cand.ColabDispatchBlocked && len(trialReasons) == 0

		runReasons := append([]string(nil), trialReasons...)
		if licenseCooldownReason != "" {
			runReasons = append(runReasons, licenseCooldownReason)
		}
		if cand.JasnaInstalled && !cand.Activated {
			runReasons = append(runReasons, "未在线激活")
		}
		cand.IneligibleReasons = runReasons
		cand.EligibleForRun = cand.Online && cand.OverviewReady && cand.JasnaInstalled && cand.Activated && !cand.DeployBusy && !inLicenseCooldown && !cand.DispatchDisabled && !cand.ColabDispatchBlocked && len(runReasons) == 0

		if cand.DispatchDisabled || cand.ColabDispatchBlocked {
			cand.FreeSlots = 0
		} else {
			cand.FreeSlots = baseFreeSlots
		}
		if cand.EligibleForRun && cand.FreeSlots == 0 {
			if cand.KeyBlockedReason != "" {
				cand.IneligibleReasons = append(cand.IneligibleReasons, cand.KeyBlockedReason)
			} else if ok, gpuReason := checkGPUHealthForDispatch(gpus, "", cand.BusyGPUs, false); !ok {
				cand.IneligibleReasons = append(cand.IneligibleReasons, gpuReason)
			} else {
				cand.IneligibleReasons = append(cand.IneligibleReasons, fmt.Sprintf("算力槽位已满 (%d/%d)", cand.ActiveSlots, autoLimit))
			}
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
	if !c.Online || !c.OverviewReady || !c.JasnaInstalled || c.DeployBusy || c.DispatchDisabled {
		return -1
	}
	bestFreeVRAMGB := 0.0
	bestUtil := 50.0
	if len(c.GPUs) > 0 {
		first := true
		for _, g := range c.GPUs {
			if isGPUOverloadedAndLowVRAM(g) {
				continue
			}
			freeGB := gpuFreeVRAMMB(g) / 1024.0
			if first || freeGB > bestFreeVRAMGB || (freeGB == bestFreeVRAMGB && g.UtilPercent < bestUtil) {
				bestFreeVRAMGB = freeGB
				bestUtil = g.UtilPercent
				first = false
			}
		}
		if first {
			for _, g := range c.GPUs {
				freeGB := gpuFreeVRAMMB(g) / 1024.0
				if first || freeGB > bestFreeVRAMGB || (freeGB == bestFreeVRAMGB && g.UtilPercent < bestUtil) {
					bestFreeVRAMGB = freeGB
					bestUtil = g.UtilPercent
					first = false
				}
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

func resolveColabRemainingHours(sess colab.SessionInfo, appCfg config.AppConfig, now time.Time) (remainingHours float64, maxHours float64, ok bool) {
	if sess.CreatedAt == nil || sess.CreatedAt.IsZero() {
		return 0, 0, false
	}
	maxHours = sess.MaxRuntimeHours
	if maxHours <= 0 {
		maxHours = colab.MaxRuntimeHoursForTierWithLimits(
			sess.AccountSubscriptionTier,
			appCfg.ColabRuntimeHoursPro,
			appCfg.ColabRuntimeHoursProPlus,
		)
	}
	if maxHours <= 0 {
		return 0, 0, false
	}
	remainingHours = maxHours - now.Sub(*sess.CreatedAt).Hours()
	return remainingHours, maxHours, true
}

func formatRemainingHoursCN(hours float64) string {
	if hours <= 0 {
		return "0分钟"
	}
	secs := int64(math.Round(hours * 3600))
	if secs < 60 {
		secs = 60
	}
	return FormatDurationCN(secs)
}

func formatCompactFloat(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	return strings.TrimRight(s, ".")
}

func checkNodeEligibleForTask(cand NodeScheduleCandidate, task ManagedTask, nodeCfg config.JasnaConfig) (bool, string) {
	return checkNodeEligibleForTaskWithForce(cand, task, nodeCfg, false)
}

func checkNodeEligibleForTaskWithForce(cand NodeScheduleCandidate, task ManagedTask, nodeCfg config.JasnaConfig, allowManualExceedAuto bool) (bool, string) {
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
	if cand.DispatchDisabled {
		return false, manualNodeDispatchDisabledReason
	}
	if task.Spec.Mode != "trial" && cand.LicenseCooldownUntil != "" {
		if until, ok := parseTaskTimestamp(cand.LicenseCooldownUntil); ok {
			now := time.Now()
			if now.Before(until) {
				rem := until.Sub(now)
				return false, fmt.Sprintf("激活码冷却中（剩 %s）",
					FormatDurationCN(int64(math.Ceil(rem.Seconds()))))
			}
		}
	}
	if cand.ColabDispatchBlocked {
		reason := strings.TrimSpace(cand.ColabDispatchBlockReason)
		if reason == "" {
			reason = "Colab 剩余时间不足"
		}
		return false, reason
	}
	if cand.ColabDispatchMinMinutes > 0 {
		deviceType := strings.TrimSpace(cand.ColabDeviceType)
		if deviceType == "" {
			deviceType = "Colab"
		}
		remText := "0分钟"
		if cand.ColabRemainingHours != nil {
			remText = formatRemainingHoursCN(*cand.ColabRemainingHours)
		}
		return false, fmt.Sprintf(
			"%s 剩余时间不足（剩 %s < %s）",
			deviceType,
			remText,
			config.FormatColabDurationMinutesCN(cand.ColabDispatchMinMinutes),
		)
	} else if cand.ColabDispatchMinHours > 0 && cand.ColabRemainingHours != nil && *cand.ColabRemainingHours < cand.ColabDispatchMinHours {
		deviceType := strings.TrimSpace(cand.ColabDeviceType)
		if deviceType == "" {
			deviceType = "Colab"
		}
		return false, fmt.Sprintf(
			"%s 剩余时间不足（剩 %s < 派发下限 %sh），暂停派发新任务",
			deviceType,
			formatRemainingHoursCN(*cand.ColabRemainingHours),
			formatCompactFloat(cand.ColabDispatchMinHours),
		)
	}
	if task.Spec.Mode != "trial" && !cand.Activated {
		return false, "未在线激活"
	}
	if task.Spec.Mode != "trial" {
		if targetKeyID := strings.TrimSpace(task.Dispatch.TargetKeyID); targetKeyID != "" {
			boundTarget := false
			for _, kid := range cand.ActivatedKeyIDs {
				if kid == targetKeyID {
					boundTarget = true
					break
				}
			}
			if !boundTarget {
				return false, fmt.Sprintf("节点未绑定指定 Key (%s)", targetKeyID)
			}
		}
		if cand.KeyBlockedReason != "" {
			return false, cand.KeyBlockedReason
		}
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
			if strings.TrimSpace(nodeCfg.LocalCopyDir) == "" {
				return false, "节点未配置本地归档目录 (local_copy_dir)"
			}
		}
	}

	targetGPU := normalizeGPUIndexKey(task.Dispatch.TargetGPU)
	if task.Dispatch.Mode == DispatchModePinned && targetGPU != "" && len(cand.GPUs) > 0 {
		matched := false
		for _, g := range cand.GPUs {
			if fmt.Sprintf("%d", g.Index) == targetGPU {
				matched = true
				break
			}
		}
		if !matched {
			return false, fmt.Sprintf("目标 GPU #%s 不存在", targetGPU)
		}
		if !allowManualExceedAuto && len(cand.GPUs) > 1 {
			for _, busyG := range cand.BusyGPUs {
				if busyG == targetGPU {
					return false, fmt.Sprintf("目标 GPU #%s 正在执行任务", targetGPU)
				}
			}
		}
	}

	healthTargetGPU := ""
	if task.Dispatch.Mode == DispatchModePinned && targetGPU != "" {
		healthTargetGPU = targetGPU
	}
	if ok, gpuReason := checkGPUHealthForDispatch(cand.GPUs, healthTargetGPU, cand.BusyGPUs, allowManualExceedAuto); !ok {
		return false, gpuReason
	}

	if allowManualExceedAuto {
		hardLimit := min(maxNodeHardConcurrent, max(1, cand.MaxConcurrent))
		if cand.ActiveSlots >= hardLimit {
			return false, fmt.Sprintf("节点并发已达最大上限 (%d/%d)", cand.ActiveSlots, hardLimit)
		}
		return true, ""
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
	picked, _, _, reason := s.selectBestNodeAndKeyForTask(all, task, nil, time.Now())
	return picked, reason
}

func isKeyQuotaFullWaitReason(reason string) bool {
	if reason == "" {
		return false
	}
	if strings.Contains(reason, "冷却") || strings.Contains(reason, "15 分钟限制") {
		return false
	}
	return strings.Contains(reason, "名额已满") ||
		strings.Contains(reason, "已达全局并行上限") ||
		strings.Contains(reason, "可用名额为 0") ||
		strings.Contains(reason, "暂无可用 Jasna Key 配额")
}

func (s *Scheduler) selectBestNodeAndKeyForTask(all []NodeScheduleCandidate, task ManagedTask, keyUsage map[string]*globalKeyRuntimeState, now time.Time) (chosen *NodeScheduleCandidate, chosenKeyID, chosenKeyName, waitReason string) {
	scoped := filterCandidatesByPolicy(all, task.Dispatch)
	if len(scoped) == 0 {
		switch task.Dispatch.Mode {
		case DispatchModePinned:
			return nil, "", "", fmt.Sprintf("指定的节点 %q 当前未在线或不存在", task.Dispatch.TargetNode)
		case DispatchModePool:
			return nil, "", "", "自定义节点池中的节点均未在线或不存在"
		default:
			return nil, "", "", "当前没有可用的在线算力节点，请先接入节点"
		}
	}

	type candPick struct {
		cand    NodeScheduleCandidate
		keyID   string
		keyName string
	}
	var eligible []candPick
	var reasons []string
	allBusyOnly := true

	for _, c := range scoped {
		var nodeCfg config.JasnaConfig
		if s.mgr != nil {
			nodeCfg = s.mgr.sessionJasnaConfig(c.NodeKey)
		}
		ok, reason := checkNodeEligibleForTask(c, task, nodeCfg)
		var kid, kname string
		if ok && task.Spec.Mode != "trial" && keyUsage != nil {
			var kOK bool
			var kReason string
			kid, kname, kOK, kReason = s.pickBestKeyForNode(c, task, keyUsage, now)
			if !kOK {
				ok = false
				reason = kReason
			}
		}
		if ok {
			eligible = append(eligible, candPick{cand: c, keyID: kid, keyName: kname})
		} else {
			if isKeyQuotaFullWaitReason(reason) {
				continue
			}
			if !strings.Contains(reason, "槽位已满") && !strings.Contains(reason, "正在探测") && !strings.Contains(reason, "全局上限") {
				allBusyOnly = false
			}
			reasons = append(reasons, fmt.Sprintf("%s: %s", c.Name, reason))
		}
	}

	if len(eligible) == 0 {
		if allBusyOnly && len(scoped) > 0 {
			return nil, "", "", fmt.Sprintf("等待空闲算力槽位（%d 台配置完整节点均在运行中）", len(scoped))
		}
		if len(reasons) == 0 {
			return nil, "", "", "等待空闲算力槽位"
		}
		return nil, "", "", "暂无可用节点：" + strings.Join(reasons, "；")
	}

	sort.SliceStable(eligible, func(i, j int) bool {
		scoreI := eligible[i].cand.Score - float64(countFailedAttemptsOnNode(task.Attempts, eligible[i].cand.NodeKey))*500.0
		scoreJ := eligible[j].cand.Score - float64(countFailedAttemptsOnNode(task.Attempts, eligible[j].cand.NodeKey))*500.0
		if scoreI != scoreJ {
			return scoreI > scoreJ
		}
		if eligible[i].cand.ActiveSlots != eligible[j].cand.ActiveSlots {
			return eligible[i].cand.ActiveSlots < eligible[j].cand.ActiveSlots
		}
		// Prefer non-ephemeral nodes when scores tie exactly
		if (eligible[i].cand.Provider != "colab") != (eligible[j].cand.Provider != "colab") {
			return eligible[i].cand.Provider != "colab"
		}
		return eligible[i].cand.NodeKey < eligible[j].cand.NodeKey
	})

	picked := eligible[0].cand
	return &picked, eligible[0].keyID, eligible[0].keyName, ""
}

func (s *Scheduler) runDispatchCycle() {
	if s.mgr == nil || s.poolStore == nil {
		return
	}

	type dispatchJob struct {
		taskID   string
		nodeKey  string
		nodeName string
		provider string
		keyID    string
	}
	var toLaunch []dispatchJob
	changed := false

	func() {
		s.dispatchMu.Lock()
		defer s.dispatchMu.Unlock()

		active := s.poolStore.ActiveTasks()
		pending := s.poolStore.PendingTasksOrdered()
		if len(pending) == 0 && len(active) == 0 {
			return
		}

		colabWarmBeforeEval := s.mgr.nodeReg == nil || s.mgr.nodeReg.HasWarmColabSnapshot()
		nodesSnapshot := s.EvaluateNodes(context.Background())
		if len(active) > 0 && s.reconcileActiveTasksWithNodes(nodesSnapshot, active, colabWarmBeforeEval) {
			pending = s.poolStore.PendingTasksOrdered()
			nodesSnapshot = s.EvaluateNodes(context.Background())
		}
		if s.reconcileCachedActiveRemoteTasks(nodesSnapshot) {
			changed = true
			pending = s.poolStore.PendingTasksOrdered()
			nodesSnapshot = s.EvaluateNodes(context.Background())
		}

		now := time.Now()
		cycleKeyUsage := s.buildCurrentGlobalKeyUsage(now)
		// First re-dispatch any running tasks parked in Stage=="retrying" on their assigned node once cooldown/backoff expires.
		activeNow := s.poolStore.ActiveTasks()
		for _, task := range activeNow {
			if task.State != StateRunning || !strings.EqualFold(strings.TrimSpace(task.Stage), "retrying") {
				continue
			}
			// Worker-side in-place retries (upload retry / Jasna cooldown sleep inside tmux) keep
			// RemoteTaskID populated and TmuxAlive == true; only re-dispatch scheduler-parked retries.
			if strings.TrimSpace(task.RemoteTaskID) != "" || task.TmuxAlive {
				continue
			}
			assignedKey := strings.TrimSpace(task.AssignedNode)
			if assignedKey == "" {
				continue
			}
			if task.RetryAfter != "" {
				if ra, ok := parseTaskTimestamp(task.RetryAfter); ok && now.Before(ra) {
					continue
				}
			}
			canonAssigned := canonicalSessionKey(assignedKey)
			nodeIdx := -1
			for i := range nodesSnapshot {
				if canonicalSessionKey(nodesSnapshot[i].NodeKey) == canonAssigned || inFlightKey(nodesSnapshot[i].NodeKey) == inFlightKey(assignedKey) {
					nodeIdx = i
					break
				}
			}
			if nodeIdx < 0 {
				continue
			}
			nd := nodesSnapshot[nodeIdx]
			if !nd.Online || !nd.OverviewReady || !nd.JasnaInstalled || nd.DeployBusy {
				continue
			}
			if ov := s.mgr.cachedOverviewClone(nd.NodeKey); ov != nil {
				hasLiveRemote := false
				for _, rt := range ov.Tasks {
					if !rt.LocalOnly && isRemoteTaskActive(rt) && rt.PoolTaskID == task.ID && !isSupersededPriorAttempt(task, nd.NodeKey, rt.ID) {
						hasLiveRemote = true
						break
					}
				}
				if hasLiveRemote {
					continue
				}
			}
			if task.Spec.Mode != "trial" && nd.LicenseCooldownUntil != "" {
				if until, ok := parseTaskTimestamp(nd.LicenseCooldownUntil); ok && now.Before(until) {
					continue
				}
			}
			if task.Spec.Mode != "trial" && !nd.Activated {
				continue
			}
			if nd.InFlightSlots > 0 {
				continue
			}
			if task.Spec.Mode != "trial" && nd.KeyBlockedReason != "" {
				continue
			}
			// Parked retrying task counts for 1 ActiveSlot of its own when RemoteTaskID==""
			if nd.ActiveSlots > 1 {
				continue
			}
			flightKey := inFlightKey(nd.NodeKey)
			retryKeyID := strings.TrimSpace(task.AssignedKeyID)
			if task.Spec.Mode != "trial" && retryKeyID != "" {
				if kst := cycleKeyUsage[retryKeyID]; kst != nil && (!kst.Enabled || (!kst.LimitBlockedUntil.IsZero() && kst.LimitBlockedUntil.After(now)) || kst.MaxSlots-kst.ActiveProcs <= 0) {
					continue
				}
			}
			s.mu.Lock()
			s.inFlight[flightKey]++
			if task.Spec.Mode != "trial" && retryKeyID != "" {
				s.inFlightByKey[retryKeyID]++
				s.inFlightByKeyNode[retryKeyID+"|"+flightKey]++
			}
			s.mu.Unlock()

			nowISO := now.UTC().Format(time.RFC3339)
			_, updErr := s.poolStore.Update(task.ID, func(t *ManagedTask) error {
				if t.State != StateRunning || !strings.EqualFold(strings.TrimSpace(t.Stage), "retrying") || strings.TrimSpace(t.RemoteTaskID) != "" || t.TmuxAlive {
					return errors.New("task is no longer retrying")
				}
				t.State = StateDispatching
				t.Stage = "queued"
				t.RemoteTaskID = ""
				t.WaitReason = ""
				t.RetryAfter = ""
				t.Error = ""
				t.ProgressText = "正在原节点 " + nd.Name + " 自动重试..."
				t.DispatchedAt = nowISO
				t.UpdatedAt = nowISO
				return nil
			})
			if updErr != nil {
				s.mu.Lock()
				if s.inFlight[flightKey] > 0 {
					s.inFlight[flightKey]--
				}
				if task.Spec.Mode != "trial" && retryKeyID != "" {
					if s.inFlightByKey[retryKeyID] > 0 {
						s.inFlightByKey[retryKeyID]--
					}
					if s.inFlightByKeyNode[retryKeyID+"|"+flightKey] > 0 {
						s.inFlightByKeyNode[retryKeyID+"|"+flightKey]--
					}
				}
				s.mu.Unlock()
				continue
			}
			if task.Spec.Mode != "trial" && retryKeyID != "" {
				if kst := cycleKeyUsage[retryKeyID]; kst != nil {
					kst.RunningProcs++
					kst.ActiveProcs++
					kst.ProcsByNode[flightKey]++
					kst.ActiveDevices[flightKey] = struct{}{}
				}
			}
			nodesSnapshot[nodeIdx].InFlightSlots++
			nodesSnapshot[nodeIdx].FreeSlots = 0
			changed = true
			toLaunch = append(toLaunch, dispatchJob{
				taskID:   task.ID,
				nodeKey:  nd.NodeKey,
				nodeName: nd.Name,
				provider: nd.Provider,
				keyID:    retryKeyID,
			})
		}

		if len(pending) == 0 {
			return
		}

		busyGPUByNode := make(map[string]map[string]int, len(nodesSnapshot))
		for _, nd := range nodesSnapshot {
			m := make(map[string]int, len(nd.BusyGPUs))
			for _, g := range nd.BusyGPUs {
				if ng := normalizeGPUIndexKey(g); ng != "" {
					m[ng]++
				}
			}
			busyGPUByNode[nd.NodeKey] = m
		}
		for _, task := range pending {
			if task.RetryAfter != "" {
				if ra, ok := parseTaskTimestamp(task.RetryAfter); ok && now.Before(ra) {
					continue
				}
			}
			picked, chosenKeyID, chosenKeyName, reason := s.selectBestNodeAndKeyForTask(nodesSnapshot, task, cycleKeyUsage, now)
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

			assignedGPU := normalizeGPUIndexKey(task.Dispatch.TargetGPU)
			if !strings.EqualFold(picked.Provider, "colab") && len(picked.GPUs) > 1 {
				chosenGPU, gpuOK := pickFreeGPUForNode(*picked, busyGPUByNode[picked.NodeKey], task.Dispatch.TargetGPU, false)
				if !gpuOK {
					noGPURsn := "目标节点暂无空闲独立 GPU"
					if okHealth, gpuHealthRsn := checkGPUHealthForDispatch(picked.GPUs, task.Dispatch.TargetGPU, picked.BusyGPUs, false); !okHealth && gpuHealthRsn != "" {
						noGPURsn = gpuHealthRsn
					}
					if task.WaitReason != noGPURsn {
						if _, ok := s.poolStore.UpdateIfExists(task.ID, func(t *ManagedTask) bool {
							if t.State != StatePending || t.WaitReason == noGPURsn {
								return false
							}
							t.WaitReason = noGPURsn
							return true
						}); ok {
							changed = true
						}
					}
					continue
				}
				assignedGPU = chosenGPU
			}

			// Reserve node and key slots atomically under s.mu before marking dispatching
			flightKey := inFlightKey(picked.NodeKey)
			s.mu.Lock()
			s.inFlight[flightKey]++
			if task.Spec.Mode != "trial" && chosenKeyID != "" {
				s.inFlightByKey[chosenKeyID]++
				s.inFlightByKeyNode[chosenKeyID+"|"+flightKey]++
			}
			s.mu.Unlock()

			nowISO := time.Now().UTC().Format(time.RFC3339)
			_, err := s.poolStore.Update(task.ID, func(t *ManagedTask) error {
				if t.State != StatePending {
					return errors.New("task is no longer pending")
				}
				t.State = StateDispatching
				t.WaitReason = ""
				t.RetryAfter = ""
				t.AssignedNode = picked.NodeKey
				t.AssignedNodeName = picked.Name
				t.AssignedProvider = picked.Provider
				t.AssignedGPU = assignedGPU
				if task.Spec.Mode != "trial" {
					t.AssignedKeyID = chosenKeyID
					t.AssignedKeyName = chosenKeyName
				}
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
				if s.inFlight[flightKey] > 0 {
					s.inFlight[flightKey]--
				}
				if task.Spec.Mode != "trial" && chosenKeyID != "" {
					if s.inFlightByKey[chosenKeyID] > 0 {
						s.inFlightByKey[chosenKeyID]--
					}
					if s.inFlightByKeyNode[chosenKeyID+"|"+flightKey] > 0 {
						s.inFlightByKeyNode[chosenKeyID+"|"+flightKey]--
					}
				}
				s.mu.Unlock()
				continue
			}

			if task.Spec.Mode != "trial" && chosenKeyID != "" {
				if kst := cycleKeyUsage[chosenKeyID]; kst != nil {
					kst.RunningProcs++
					kst.ActiveProcs++
					kst.ProcsByNode[flightKey]++
					kst.ActiveDevices[flightKey] = struct{}{}
				}
			}

			// Update local snapshot slot & GPU counts so next pending task in the same cycle sees accurate remaining capacity
			for i := range nodesSnapshot {
				if nodesSnapshot[i].NodeKey == picked.NodeKey {
					nodesSnapshot[i].InFlightSlots++
					nodesSnapshot[i].ActiveSlots++
					if assignedGPU != "" {
						if busyGPUByNode[picked.NodeKey] == nil {
							busyGPUByNode[picked.NodeKey] = make(map[string]int)
						}
						busyGPUByNode[picked.NodeKey][assignedGPU]++
						alreadyInBusy := false
						for _, bg := range nodesSnapshot[i].BusyGPUs {
							if bg == assignedGPU {
								alreadyInBusy = true
								break
							}
						}
						if !alreadyInBusy {
							nodesSnapshot[i].BusyGPUs = append(nodesSnapshot[i].BusyGPUs, assignedGPU)
						}
					}
					freeSlots := max(0, nodesSnapshot[i].AutoDispatchLimit-nodesSnapshot[i].ActiveSlots)
					if len(nodesSnapshot[i].GPUs) > 1 {
						idleGPUs := 0
						for _, g := range nodesSnapshot[i].GPUs {
							if busyGPUByNode[picked.NodeKey][strconv.Itoa(g.Index)] == 0 && !isGPUOverloadedAndLowVRAM(g) {
								idleGPUs++
							}
						}
						if idleGPUs < freeSlots {
							freeSlots = idleGPUs
						}
					}
					nodesSnapshot[i].FreeSlots = freeSlots
					if task.Spec.Mode != "trial" && (len(nodesSnapshot[i].ActivatedKeyIDs) > 0 || nodesSnapshot[i].LegacyActivated) {
						remKeySlots := 0
						if nodesSnapshot[i].LegacyActivated {
							if _, hasLB := s.activeNodeLimitBlock(nodesSnapshot[i].NodeKey, now); !hasLB {
								legacyLeases := s.mergedLegacyCooldownLeases(nodesSnapshot[i].NodeKey, s.mgr.cachedOverviewClone(nodesSnapshot[i].NodeKey), now)
								remKeySlots += max(0, maxKeyConcurrent-nodesSnapshot[i].ActiveSlots-len(legacyLeases))
							}
						}
						for _, kid := range nodesSnapshot[i].ActivatedKeyIDs {
							kst := cycleKeyUsage[kid]
							if kst == nil || !kst.Enabled || kst.MaxSlots <= 0 || (!kst.LimitBlockedUntil.IsZero() && kst.LimitBlockedUntil.After(now)) {
								continue
							}
							remKeySlots += max(0, kst.MaxSlots-kst.ActiveProcs)
						}
						if remKeySlots == 0 {
							nodesSnapshot[i].FreeSlots = 0
						} else if remKeySlots < nodesSnapshot[i].FreeSlots {
							nodesSnapshot[i].FreeSlots = remKeySlots
						}
					}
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
				keyID:    chosenKeyID,
			})
		}
	}()

	if changed {
		s.emitSnapshot(true)
		if s.mgr != nil {
			s.mgr.EmitKeysSnapshot()
		}
	}

	for _, dj := range toLaunch {
		s.wg.Add(1)
		go func(job dispatchJob) {
			defer s.wg.Done()
			s.executeDispatch(job.taskID, job.nodeKey, job.nodeName, job.provider, job.keyID)
		}(dj)
	}
}

func (s *Scheduler) executeDispatch(taskID, nodeKey, nodeName, provider, keyID string) {
	flightKey := inFlightKey(nodeKey)
	kid := strings.TrimSpace(keyID)
	defer func() {
		s.mu.Lock()
		if s.inFlight[flightKey] > 0 {
			s.inFlight[flightKey]--
		}
		if kid != "" {
			if s.inFlightByKey[kid] > 0 {
				s.inFlightByKey[kid]--
			}
			if s.inFlightByKeyNode[kid+"|"+flightKey] > 0 {
				s.inFlightByKeyNode[kid+"|"+flightKey]--
			}
		}
		s.mu.Unlock()
		if s.mgr != nil && kid != "" {
			s.mgr.EmitKeysSnapshot()
		}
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
		if errors.Is(err, errGPUOverloadedLowVRAM) {
			waitReason := fmt.Sprintf("目标节点 %s %s，暂不派发，等待显存/负载释放", nodeName, strings.TrimSpace(err.Error()))
			nextOrder := s.poolStore.NextQueueOrder()
			_, _ = s.poolStore.UpdateIfExists(taskID, func(t *ManagedTask) bool {
				canonKey := canonicalSessionKey(nodeKey)
				if t.State != StateDispatching || (canonKey != "" && canonicalSessionKey(t.AssignedNode) != canonKey) {
					return false
				}
				resetManagedTaskForRequeue(t, nowISO, waitReason)
				t.QueueOrder = nextOrder
				return true
			})
			s.emitSnapshot(true)
			return
		}
		errMsg := strings.TrimSpace(err.Error())
		detailedErr := errMsg
		if !strings.HasPrefix(detailedErr, "派发阶段") {
			detailedErr = fmt.Sprintf("派发阶段报错（节点 %s）：%s", nodeName, errMsg)
		}
		nodeDeleted := s.mgr != nil && s.mgr.requireOnlineSession(nodeKey) != nil
		nextOrder := s.poolStore.NextQueueOrder()
		var terminalNotify bool
		var colabRequeuedNode string
		var parkRetryEventTitle, parkRetryEventDetail string
		updated, ok := s.poolStore.UpdateIfExists(taskID, func(t *ManagedTask) bool {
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
				KeyID:      req.KeyID,
				KeyName:    req.KeyName,
				StartedAt:  nowISO,
				FinishedAt: nowISO,
				Status:     "failed",
				Error:      detailedErr,
			})
			isColabTask := isColabNodeKey(nodeKey) || strings.EqualFold(provider, "colab")
			if nodeDeleted {
				if taskUsesNodeLocalInput(*t) {
					terminalNotify = true
					t.State = StateFailed
					t.Stage = "failed"
					t.WaitReason = ""
					t.Error = fmt.Sprintf("原设备 %s 已删除或到期移除，节点本地文件任务无法迁移至其他设备", nodeName)
					t.ProgressText = t.Error
					t.FinishedAt = nowISO
					t.UpdatedAt = nowISO
					return true
				}
				t.RetryCount++
				if isColabTask {
					adjustDispatchPolicyForReclaimedColab(t, canonKey)
				}
				resetManagedTaskForRequeue(t, nowISO, fmt.Sprintf("原设备 %s 已删除或到期移除，已自动回到等待队列", nodeName))
				t.QueueOrder = nextOrder
				colabRequeuedNode = nodeKey
				return true
			}
			// Node still exists: keep task bound to this device and retry in place without returning to Waiting Queue
			t.RetryCount++
			t.State = StateRunning
			t.Stage = "retrying"
			t.RemoteTaskID = ""
			t.TmuxAlive = false
			t.Error = detailedErr
			t.RetryAfter = time.Now().UTC().Add(15 * time.Second).Format(time.RFC3339)
			t.WaitReason = fmt.Sprintf("%s，保留当前设备并将在 15 秒后原地重试（第 %d 次）", detailedErr, t.RetryCount)
			t.ProgressText = t.WaitReason
			t.FinishedAt = ""
			t.UpdatedAt = nowISO
			parkRetryEventTitle = fmt.Sprintf("派发瞬时报错，保留设备原地重试（第 %d 次）· %s", t.RetryCount, t.Title)
			parkRetryEventDetail = detailedErr
			return true
		})
		if colabRequeuedNode != "" {
			s.mgr.purgeSessionCaches(colabRequeuedNode)
			s.pruneExpiredNodeLicenseCooldown(colabRequeuedNode, time.Now().UTC())
			s.recordPoolEvent(eventlog.LevelWarning, "jasna.requeued",
				fmt.Sprintf("设备已移除，任务已回到队列 · %s", task.Title),
				fmt.Sprintf("原节点 %s 已删除或到期移除（%s），任务已回到等待队列等待新设备调度。", nodeName, errMsg),
				colabRequeuedNode, taskID)
		} else if parkRetryEventTitle != "" {
			s.recordPoolEvent(eventlog.LevelWarning, "jasna.retrying", parkRetryEventTitle, parkRetryEventDetail, nodeKey, taskID)
		}
		if ok && terminalNotify {
			s.notifyManagedTerminal(updated)
		}
		s.emitSnapshot(true)
		if colabRequeuedNode != "" {
			s.Nudge()
		}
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
		applyEffectiveUploadFromTaskStatus(t, *launched)
		mergeTaskMediaMetadata(t, *launched)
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
			KeyID:        launched.KeyID,
			KeyName:      launched.KeyName,
			RemoteTaskID: launched.ID,
			StartedAt:    t.StartedAt,
			Status:       "running",
		})
		return true
	})

	s.recordPoolEvent(eventlog.LevelInfo, "jasna.dispatched",
		fmt.Sprintf("已自动派发任务到 %s · %s", nodeName, task.Title),
		fmt.Sprintf("执行模式: %s | 调度模式: %s | 远端任务: %s", task.Spec.Mode, task.Dispatch.Mode, launched.ID),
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

func isLaterTimestamp(a, b string) bool {
	ta, okA := parseTaskTimestamp(a)
	tb, okB := parseTaskTimestamp(b)
	if okA && okB {
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
		return false
	}
	return strings.TrimSpace(a) > strings.TrimSpace(b)
}

func selectBestRemoteTaskForPool(list []TaskStatus) (TaskStatus, bool) {
	if len(list) == 0 {
		return TaskStatus{}, false
	}
	best := list[0]
	for _, cand := range list[1:] {
		if !cand.LocalOnly && best.LocalOnly {
			best = cand
			continue
		}
		if cand.LocalOnly && !best.LocalOnly {
			continue
		}
		candActive := isRemoteTaskActive(cand)
		bestActive := isRemoteTaskActive(best)
		if candActive && !bestActive {
			best = cand
			continue
		}
		if !candActive && bestActive {
			continue
		}
		if isLaterTimestamp(cand.CreatedAt, best.CreatedAt) {
			best = cand
			continue
		}
		if isLaterTimestamp(best.CreatedAt, cand.CreatedAt) {
			continue
		}
		if isLaterTimestamp(cand.UpdatedAt, best.UpdatedAt) {
			best = cand
			continue
		}
		if isLaterTimestamp(best.UpdatedAt, cand.UpdatedAt) {
			continue
		}
		if cand.ID > best.ID {
			best = cand
		}
	}
	return best, true
}

func isSupersededPriorAttempt(mt ManagedTask, nodeKey, remoteID string) bool {
	if remoteID == "" || remoteID == mt.RemoteTaskID {
		return false
	}
	canonNode := canonicalSessionKey(nodeKey)
	for _, att := range mt.Attempts {
		if att.RemoteTaskID != remoteID || att.Status == "running" {
			continue
		}
		if att.NodeKey == "" || canonicalSessionKey(att.NodeKey) == canonNode {
			return true
		}
	}
	return false
}

func isFreshDispatchGrace(mt ManagedTask, now time.Time) bool {
	ref := mt.DispatchedAt
	if ref == "" {
		ref = mt.StartedAt
	}
	ts, ok := parseTaskTimestamp(ref)
	if !ok {
		return false
	}
	d := now.Sub(ts)
	return d >= 0 && d < 15*time.Second
}

func isOfflineDisconnectAttemptError(errMsg string) bool {
	return strings.Contains(errMsg, "离线") || strings.Contains(errMsg, "回收") || strings.Contains(errMsg, "断开")
}

func (s *Scheduler) resolveNodeDisplayMeta(nodeKey string) (name, provider string) {
	trimmed := strings.TrimSpace(nodeKey)
	if trimmed == "" {
		return "", ""
	}
	canon := canonicalSessionKey(trimmed)
	if s.mgr != nil && s.mgr.nodeReg != nil {
		for _, nd := range s.mgr.nodeReg.CachedNodes() {
			if nd.Key == trimmed || (canon != "" && canonicalSessionKey(nd.Key) == canon) {
				name = strings.TrimSpace(nd.Name)
				provider = strings.ToLower(strings.TrimSpace(nd.Provider))
				break
			}
		}
	}
	if nk, err := nodes.ParseNodeKey(trimmed); err == nil {
		if provider == "" {
			provider = strings.ToLower(strings.TrimSpace(string(nk.Provider)))
		}
		if name == "" {
			switch nk.Provider {
			case nodes.ProviderSSH:
				if s.mgr != nil && s.mgr.store != nil {
					if sshNode, ok := s.mgr.store.GetSSHNode(nk.ID); ok && strings.TrimSpace(sshNode.Name) != "" {
						name = strings.TrimSpace(sshNode.Name)
					}
				}
				if name == "" {
					name = nk.ID
				}
			case nodes.ProviderLocal:
				name = "本机节点"
			case nodes.ProviderColab:
				if ref, refErr := colab.ParseSessionRef(trimmed, config.DefaultSystemAccountID); refErr == nil && strings.TrimSpace(ref.SessionName) != "" {
					name = strings.TrimSpace(ref.SessionName)
				}
			}
		}
	} else if name == "" {
		if ref, refErr := colab.ParseSessionRef(trimmed, config.DefaultSystemAccountID); refErr == nil && strings.TrimSpace(ref.SessionName) != "" {
			name = strings.TrimSpace(ref.SessionName)
		}
	}
	if provider == "" {
		provider = "colab"
	}
	if name == "" {
		name = trimmed
	}
	return name, provider
}

func normalizeTaskMode(raw string) string {
	m := strings.ToLower(strings.TrimSpace(raw))
	if m == "" {
		return "run"
	}
	return m
}

func remoteTaskModeMatchesSpec(specMode, remoteMode string) bool {
	rm := strings.ToLower(strings.TrimSpace(remoteMode))
	if rm == "" {
		return true
	}
	return normalizeTaskMode(specMode) == rm
}

func taskExecutionSpecChanged(prev, next TaskSpec) bool {
	prevUpscale := strings.ToLower(strings.TrimSpace(prev.Upscale))
	if prevUpscale == "" {
		prevUpscale = "none"
	}
	nextUpscale := strings.ToLower(strings.TrimSpace(next.Upscale))
	if nextUpscale == "" {
		nextUpscale = "none"
	}
	upscaleChanged := prevUpscale != nextUpscale || (prevUpscale != "none" && prev.UpscaleHeight != next.UpscaleHeight)
	return normalizeTaskMode(prev.Mode) != normalizeTaskMode(next.Mode) ||
		strings.TrimSpace(prev.Model) != strings.TrimSpace(next.Model) ||
		strings.ToLower(strings.TrimSpace(prev.OutputFormat)) != strings.ToLower(strings.TrimSpace(next.OutputFormat)) ||
		strings.TrimSpace(prev.Codec) != strings.TrimSpace(next.Codec) ||
		prev.CQ != next.CQ ||
		prev.LTXFast != next.LTXFast ||
		prev.LTXLargeCanvas != next.LTXLargeCanvas ||
		prev.LTXOverlap != next.LTXOverlap ||
		strings.TrimSpace(prev.LTXVAEEncoder) != strings.TrimSpace(next.LTXVAEEncoder) ||
		strings.TrimSpace(prev.LTXVAEDecoder) != strings.TrimSpace(next.LTXVAEDecoder) ||
		prev.LTXSeed != next.LTXSeed ||
		upscaleChanged ||
		strings.TrimSpace(prev.EncoderSettings) != strings.TrimSpace(next.EncoderSettings) ||
		strings.TrimSpace(prev.OutputPattern) != strings.TrimSpace(next.OutputPattern)
}

func canAdoptActiveRemoteAttempt(mt ManagedTask, nodeKey string, rt TaskStatus, ovCollectedAt, now time.Time) bool {
	switch mt.State {
	case StatePending, StatePaused, StateFailed, StateCancelled:
	default:
		return false
	}
	if !remoteTaskModeMatchesSpec(mt.Spec.Mode, rt.Mode) {
		return false
	}

	if mt.State == StateCancelled && mt.RemoteTaskID == rt.ID && rt.ResumeCount <= mt.ResumeCount {
		if fin, okFin := parseTaskTimestamp(mt.FinishedAt); okFin && now.Sub(fin) < 5*time.Second {
			if upd, okUpd := parseTaskTimestamp(rt.UpdatedAt); !okUpd || !upd.After(fin) {
				return false
			}
		}
	}

	canonNode := canonicalSessionKey(nodeKey)
	var latestAttempt *TaskAttempt
	for i := len(mt.Attempts) - 1; i >= 0; i-- {
		att := mt.Attempts[i]
		if att.RemoteTaskID != rt.ID || att.Status == "running" {
			continue
		}
		if att.NodeKey == "" || (canonNode != "" && canonicalSessionKey(att.NodeKey) == canonNode) || att.NodeKey == nodeKey {
			cp := att
			latestAttempt = &cp
			break
		}
	}
	if latestAttempt == nil {
		return true
	}

	if rt.ResumeCount > mt.ResumeCount {
		return true
	}
	if (mt.State == StateFailed || mt.State == StateCancelled) && canonNode != "" && canonicalSessionKey(mt.AssignedNode) == canonNode && rt.ResumeCount > 0 {
		return true
	}
	if (mt.State == StatePending || mt.State == StatePaused) && rt.TmuxAlive {
		if isOfflineDisconnectAttemptError(latestAttempt.Error) {
			if !ovCollectedAt.IsZero() {
				if fin, okFin := parseTaskTimestamp(latestAttempt.FinishedAt); okFin && !ovCollectedAt.After(fin) {
					return false
				}
			}
			return true
		}
		if fin, okFin := parseTaskTimestamp(latestAttempt.FinishedAt); okFin {
			if upd, okUpd := parseTaskTimestamp(rt.UpdatedAt); okUpd && upd.After(fin) {
				return true
			}
		}
	}
	return false
}

func reconcileAdoptedTaskAttempt(t *ManagedTask, nodeKey, nodeName, provider, gpuIndex, remoteID, startedAt string, prevResumeCount int, rtResumeCount int) {
	canonNode := canonicalSessionKey(nodeKey)
	matchesAtt := func(att TaskAttempt) bool {
		if att.RemoteTaskID != remoteID {
			return false
		}
		if att.NodeKey == "" || att.NodeKey == nodeKey {
			return true
		}
		return canonNode != "" && canonicalSessionKey(att.NodeKey) == canonNode
	}

	for i := len(t.Attempts) - 1; i >= 0; i-- {
		if t.Attempts[i].Status == "running" && matchesAtt(t.Attempts[i]) {
			if nodeName != "" {
				t.Attempts[i].NodeName = nodeName
			}
			if provider != "" {
				t.Attempts[i].Provider = provider
			}
			if gpuIndex != "" {
				t.Attempts[i].GPUIndex = gpuIndex
			}
			return
		}
	}

	if n := len(t.Attempts); n > 0 && matchesAtt(t.Attempts[n-1]) && rtResumeCount <= prevResumeCount {
		t.Attempts[n-1].Status = "running"
		t.Attempts[n-1].FinishedAt = ""
		t.Attempts[n-1].Error = ""
		if nodeName != "" {
			t.Attempts[n-1].NodeName = nodeName
		}
		if provider != "" {
			t.Attempts[n-1].Provider = provider
		}
		if gpuIndex != "" {
			t.Attempts[n-1].GPUIndex = gpuIndex
		}
		return
	}

	t.Attempts = append(t.Attempts, TaskAttempt{
		Attempt:      len(t.Attempts) + 1,
		NodeKey:      nodeKey,
		NodeName:     nodeName,
		Provider:     provider,
		GPUIndex:     gpuIndex,
		RemoteTaskID: remoteID,
		StartedAt:    startedAt,
		Status:       "running",
	})
}

func canAdoptSucceededRemoteAttempt(mt ManagedTask, nodeKey string, rt TaskStatus) bool {
	if rt.LocalOnly || !strings.EqualFold(strings.TrimSpace(rt.Stage), "succeeded") {
		return false
	}
	switch mt.State {
	case StatePending, StatePaused, StateFailed, StateRunning, StateDispatching:
	default:
		return false
	}
	if !remoteTaskModeMatchesSpec(mt.Spec.Mode, rt.Mode) {
		return false
	}
	if mt.RemoteTaskID != "" && mt.RemoteTaskID == rt.ID {
		return true
	}

	canonNode := canonicalSessionKey(nodeKey)
	matchIdx := -1
	for i := len(mt.Attempts) - 1; i >= 0; i-- {
		att := mt.Attempts[i]
		if att.RemoteTaskID != rt.ID {
			continue
		}
		if att.NodeKey == "" || att.NodeKey == nodeKey || (canonNode != "" && canonicalSessionKey(att.NodeKey) == canonNode) {
			matchIdx = i
			break
		}
	}
	if matchIdx >= 0 {
		att := mt.Attempts[matchIdx]
		if att.Status == "succeeded" || att.Status == "cancelled" {
			return false
		}
		if matchIdx < len(mt.Attempts)-1 {
			return false
		}
		if att.Status == "running" {
			return true
		}
		if att.Status == "failed" {
			if isOfflineDisconnectAttemptError(att.Error) {
				return true
			}
			fin := strings.TrimSpace(rt.FinishedAt)
			if fin == "" {
				return true
			}
			if att.FinishedAt == "" || !isLaterTimestamp(att.FinishedAt, fin) {
				return true
			}
			return mt.State != StatePending || !isLaterTimestamp(mt.QueuedAt, fin)
		}
		return false
	}

	if len(mt.Attempts) == 0 {
		return true
	}
	if mt.QueuedAt == "" || rt.CreatedAt == "" {
		return true
	}
	return !isLaterTimestamp(mt.QueuedAt, rt.CreatedAt)
}

func reconcileSucceededTaskAttempt(t *ManagedTask, nodeKey, nodeName, provider, gpuIndex, remoteID, startedAt, finishedAt string) {
	canonNode := canonicalSessionKey(nodeKey)
	matchesAtt := func(att TaskAttempt) bool {
		if att.RemoteTaskID != remoteID {
			return false
		}
		if att.NodeKey == "" || att.NodeKey == nodeKey {
			return true
		}
		return canonNode != "" && canonicalSessionKey(att.NodeKey) == canonNode
	}

	for i := len(t.Attempts) - 1; i >= 0; i-- {
		if !matchesAtt(t.Attempts[i]) {
			continue
		}
		t.Attempts[i].Status = "succeeded"
		t.Attempts[i].Error = ""
		t.Attempts[i].FinishedAt = finishedAt
		if nodeName != "" {
			t.Attempts[i].NodeName = nodeName
		}
		if provider != "" {
			t.Attempts[i].Provider = provider
		}
		if gpuIndex != "" {
			t.Attempts[i].GPUIndex = gpuIndex
		}
		if t.Attempts[i].StartedAt == "" && startedAt != "" {
			t.Attempts[i].StartedAt = startedAt
		}
		if st, ok1 := parseTaskTimestamp(t.Attempts[i].StartedAt); ok1 {
			if fin, ok2 := parseTaskTimestamp(finishedAt); ok2 && !fin.Before(st) {
				t.Attempts[i].DurationSec = int64(fin.Sub(st).Seconds())
			}
		}
		return
	}

	att := TaskAttempt{
		Attempt:      len(t.Attempts) + 1,
		NodeKey:      nodeKey,
		NodeName:     nodeName,
		Provider:     provider,
		GPUIndex:     gpuIndex,
		RemoteTaskID: remoteID,
		StartedAt:    startedAt,
		FinishedAt:   finishedAt,
		Status:       "succeeded",
	}
	if st, ok1 := parseTaskTimestamp(startedAt); ok1 {
		if fin, ok2 := parseTaskTimestamp(finishedAt); ok2 && !fin.Before(st) {
			att.DurationSec = int64(fin.Sub(st).Seconds())
		}
	}
	t.Attempts = append(t.Attempts, att)
}

func (s *Scheduler) reconcileSucceededRemoteTasksForNode(nodeKey string, ov *DeviceOverview, now time.Time) bool {
	if s.poolStore == nil || ov == nil {
		return false
	}
	nowISO := now.UTC().Format(time.RFC3339)
	canonNode := canonicalSessionKey(nodeKey)
	changed := false
	metaResolved := false
	var nodeName, nodeProvider string

	for _, rt := range ov.Tasks {
		if rt.LocalOnly || !strings.EqualFold(strings.TrimSpace(rt.Stage), "succeeded") {
			continue
		}
		var mt ManagedTask
		var found bool
		if rt.PoolTaskID != "" {
			mt, found = s.poolStore.Get(rt.PoolTaskID)
		}
		if !found {
			mt, found = s.poolStore.FindByRemote(nodeKey, rt.ID)
		}
		if !found {
			continue
		}
		switch mt.State {
		case StatePending, StatePaused, StateFailed, StateRunning, StateDispatching:
		default:
			continue
		}
		if !metaResolved {
			nodeName, nodeProvider = s.resolveNodeDisplayMeta(nodeKey)
			metaResolved = true
		}

		adopted := false
		updated, updatedOK := s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
			if !canAdoptSucceededRemoteAttempt(*t, nodeKey, rt) {
				return false
			}
			adopted = true
			prevNode := t.AssignedNode

			t.State = StateSucceeded
			t.Stage = "succeeded"
			if rt.LastStage != "" {
				t.LastStage = rt.LastStage
			}
			t.Stages = append([]StageStep(nil), rt.Stages...)
			t.Progress = 100
			t.ProgressText = rt.ProgressText
			t.NeedsConfirm = false
			t.ConfirmPrompt = ""
			t.TmuxAlive = false
			t.WaitReason = ""
			t.RetryAfter = ""
			t.Error = ""
			t.ExitCode = 0
			t.AssignedNode = nodeKey
			if nodeName != "" && (t.AssignedNodeName == "" || t.AssignedNodeName == prevNode || t.AssignedNodeName == nodeKey || canonicalSessionKey(prevNode) != canonNode) {
				t.AssignedNodeName = nodeName
			} else if t.AssignedNodeName == "" {
				t.AssignedNodeName = nodeKey
			}
			if nodeProvider != "" {
				t.AssignedProvider = nodeProvider
			}
			if g := normalizeGPUIndexKey(rt.GPUIndex); g != "" {
				t.AssignedGPU = g
			}
			t.RemoteTaskID = rt.ID
			if rt.OutputPath != "" {
				t.OutputPath = rt.OutputPath
			}
			if rt.RemotePath != "" {
				t.RemotePath = rt.RemotePath
			}
			applyEffectiveUploadFromTaskStatus(t, rt)
			if rt.TotalItems > 0 {
				t.TotalItems = rt.TotalItems
				t.CompletedItems = rt.CompletedItems
				t.FailedItems = rt.FailedItems
			}
			mergeTaskMediaMetadata(t, rt)
			if rt.StartedAt != "" {
				t.StartedAt = rt.StartedAt
			} else if t.StartedAt == "" {
				t.StartedAt = nowISO
			}
			if rt.JasnaStartedAt != "" {
				t.JasnaStartedAt = rt.JasnaStartedAt
			}
			finAt := strings.TrimSpace(rt.FinishedAt)
			if finAt == "" {
				finAt = nowISO
			}
			t.FinishedAt = finAt
			t.UpdatedAt = nowISO
			reconcileSucceededTaskAttempt(t, nodeKey, t.AssignedNodeName, t.AssignedProvider, t.AssignedGPU, rt.ID, t.StartedAt, finAt)
			return true
		})
		if updatedOK && adopted {
			changed = true
			s.notifyManagedTerminal(updated)
			if s.mgr != nil {
				s.mgr.SyncTaskLogAsync(updated.ID, updated.AssignedNode, updated.RemoteTaskID)
			}
		}
	}
	return changed
}

func (s *Scheduler) reconcileActiveRemoteTasksForNode(nodeKey string, ov *DeviceOverview, now time.Time) bool {
	if s.poolStore == nil || ov == nil {
		return false
	}
	nowISO := now.UTC().Format(time.RFC3339)
	canonNode := canonicalSessionKey(nodeKey)
	changed := false
	metaResolved := false
	var nodeName, nodeProvider string

	for _, rt := range ov.Tasks {
		if rt.LocalOnly || !isRemoteTaskActive(rt) {
			continue
		}
		var mt ManagedTask
		var found bool
		if rt.PoolTaskID != "" {
			mt, found = s.poolStore.Get(rt.PoolTaskID)
		}
		if !found {
			mt, found = s.poolStore.FindByRemote(nodeKey, rt.ID)
		}
		if !found {
			continue
		}
		switch mt.State {
		case StatePending, StatePaused, StateFailed, StateCancelled:
		default:
			continue
		}
		if !metaResolved {
			nodeName, nodeProvider = s.resolveNodeDisplayMeta(nodeKey)
			metaResolved = true
		}

		adopted := false
		updatedOK := false
		_, updatedOK = s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
			if !canAdoptActiveRemoteAttempt(*t, nodeKey, rt, ov.CollectedAt, now) {
				return false
			}
			adopted = true
			prevNode := t.AssignedNode
			prevResumeCount := t.ResumeCount

			t.State = StateRunning
			t.WaitReason = ""
			t.RetryAfter = ""
			t.AssignedNode = nodeKey
			if nodeName != "" && (t.AssignedNodeName == "" || t.AssignedNodeName == prevNode || t.AssignedNodeName == nodeKey || canonicalSessionKey(prevNode) != canonNode) {
				t.AssignedNodeName = nodeName
			} else if t.AssignedNodeName == "" {
				t.AssignedNodeName = nodeKey
			}
			if nodeProvider != "" {
				t.AssignedProvider = nodeProvider
			}
			if g := normalizeGPUIndexKey(rt.GPUIndex); g != "" {
				t.AssignedGPU = g
			}
			t.RemoteTaskID = rt.ID
			t.Stage = rt.Stage
			t.LastStage = rt.LastStage
			t.Stages = append([]StageStep(nil), rt.Stages...)
			t.Progress = rt.Progress
			t.StageProgress = rt.StageProgress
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
			applyEffectiveUploadFromTaskStatus(t, rt)
			mergeTaskMediaMetadata(t, rt)
			t.ResumeCount = rt.ResumeCount
			t.Resumable = rt.Resumable
			t.HasResumeCache = rt.HasResumeCache
			t.Error = ""
			t.ExitCode = 0
			t.FinishedAt = ""
			if rt.StartedAt != "" {
				t.StartedAt = rt.StartedAt
			} else if t.StartedAt == "" {
				t.StartedAt = nowISO
			}
			if rt.JasnaStartedAt != "" {
				t.JasnaStartedAt = rt.JasnaStartedAt
			}
			if rt.UpdatedAt != "" {
				t.UpdatedAt = rt.UpdatedAt
			} else {
				t.UpdatedAt = nowISO
			}
			reconcileAdoptedTaskAttempt(t, nodeKey, t.AssignedNodeName, t.AssignedProvider, t.AssignedGPU, rt.ID, t.StartedAt, prevResumeCount, rt.ResumeCount)
			return true
		})
		if updatedOK && adopted {
			changed = true
		}
	}
	return changed
}

func (s *Scheduler) reconcileCachedActiveRemoteTasks(nodesList []NodeScheduleCandidate) bool {
	if s.mgr == nil || s.poolStore == nil {
		return false
	}
	now := time.Now()
	changed := false
	for _, nd := range nodesList {
		if !nd.Online {
			continue
		}
		ov := s.mgr.cachedOverviewClone(nd.NodeKey)
		if ov == nil {
			continue
		}
		if s.reconcileSucceededRemoteTasksForNode(nd.NodeKey, ov, now) {
			changed = true
		}
		if s.reconcileActiveRemoteTasksForNode(nd.NodeKey, ov, now) {
			changed = true
		}
	}
	return changed
}

// SyncNodeOverview reconciles remote TaskStatus entries from a node's DeviceOverview into local ManagedTask records.
func (s *Scheduler) SyncNodeOverview(nodeKey string, ov *DeviceOverview) {
	if s.poolStore == nil || ov == nil {
		return
	}
	s.mu.Lock()
	delete(s.nodeOfflineStreak, nodeKey)
	delete(s.nodeMissingSince, nodeKey)
	if canon := canonicalSessionKey(nodeKey); canon != "" && canon != nodeKey {
		delete(s.nodeOfflineStreak, canon)
		delete(s.nodeMissingSince, canon)
	}
	firstOverview := !s.seenOverview[nodeKey]
	s.seenOverview[nodeKey] = true
	if s.seenActivated == nil {
		s.seenActivated = make(map[string]bool)
	}
	prevAct, hasPrevAct := s.seenActivated[nodeKey]
	activatedChanged := hasPrevAct && prevAct != ov.Env.Activated
	s.seenActivated[nodeKey] = ov.Env.Activated
	s.mu.Unlock()

	deploying := (ov.Deploy != nil && ov.Deploy.Stage == "deploying") || ov.Env.InstallLocked

	remoteByID := make(map[string]TaskStatus, len(ov.Tasks))
	remoteListByPoolID := make(map[string][]TaskStatus, len(ov.Tasks))
	for _, rt := range ov.Tasks {
		remoteByID[rt.ID] = rt
		if rt.PoolTaskID != "" {
			remoteListByPoolID[rt.PoolTaskID] = append(remoteListByPoolID[rt.PoolTaskID], rt)
		}
	}
	remoteByPoolID := make(map[string]TaskStatus, len(remoteListByPoolID))
	for poolID, list := range remoteListByPoolID {
		if best, ok := selectBestRemoteTaskForPool(list); ok {
			remoteByPoolID[poolID] = best
		}
	}

	stateChanged := activatedChanged
	progressChanged := deploying || (ov.Deploy != nil && (ov.Deploy.Stage == "failed" || ov.Deploy.Stage == "succeeded"))
	freedSlot := false
	now := time.Now()
	nowISO := now.UTC().Format(time.RFC3339)
	canonNode := canonicalSessionKey(nodeKey)

	// Reconcile completed remote tasks (even if previously transiently requeued) before active reconciliation.
	if s.reconcileSucceededRemoteTasksForNode(nodeKey, ov, now) {
		stateChanged = true
		freedSlot = true
	}

	// Reconcile locally pending/paused/failed/cancelled pool tasks whose remote task is actively running on this node.
	if s.reconcileActiveRemoteTasksForNode(nodeKey, ov, now) {
		stateChanged = true
	}

	running := s.poolStore.RunningTasksForNode(nodeKey)
	anyLimitTriggered := false

	for _, mt := range running {
		if mt.State == StateDispatching && mt.RemoteTaskID == "" {
			continue
		}
		if mt.State == StateRunning && strings.EqualFold(strings.TrimSpace(mt.Stage), "retrying") && mt.RemoteTaskID == "" {
			continue
		}
		var rt TaskStatus
		var found bool
		if mt.RemoteTaskID != "" {
			rt, found = remoteByID[mt.RemoteTaskID]
		} else {
			rt, found = remoteByPoolID[mt.ID]
			if found && (rt.LocalOnly || isSupersededPriorAttempt(mt, nodeKey, rt.ID)) {
				found = false
			}
		}
		if !found {
			continue
		}

		// Ignore stale dispatching transition before remote state catches up
		if mt.State == StateRunning && rt.LocalOnly {
			if isFreshDispatchGrace(mt, now) {
				continue
			}
			rawLostErr := strings.TrimSpace(rt.Error)
			if rawLostErr == "" {
				rawLostErr = "远端节点任务状态已清理（可能已重启或回收）"
			}
			lostStageKey := resolveFailedStageKey(rt.LastStage, rt.Stages, "", mt.Spec.Mode, mt.Spec.Model, mt.Spec.Upscale)
			if lostStageKey == "" {
				lostStageKey = mt.LastStage
			}
			if lostStageKey == "" && mt.Stage != "failed" && mt.Stage != "cancelled" {
				lostStageKey = mt.Stage
			}
			detailedLostErr := FormatManagedFailureReason(rawLostErr, lostStageKey, rt.Stages, mt.Spec.Mode, rt.ExitCode)
			var requeueEventTitle, requeueEventDetail string
			var lostCooldownStop time.Time
			var lostCooldownUntil time.Time
			var lostCooldownTaskID string
			var lostCooldownReason string
			var lostCooldownNeedSlotCheck bool
			shouldNotifyLost := false
			// Remote VM lost /tmp state while node is still alive:
			// downloading failure -> immediately abandon to history & free device;
			// runtime/Jasna loss -> keep on this device & retry in place (honoring 15m residual lease).
			updated, ok := s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
				if t.State != StateRunning || (t.RemoteTaskID != "" && t.RemoteTaskID != rt.ID) {
					return false
				}
				t.TmuxAlive = false
				finishLatestAttempt(t, "failed", detailedLostErr, nowISO)
				if lostStageKey == "downloading" {
					abandonManagedTaskDownloadFailure(t, nowISO, detailedLostErr)
					shouldNotifyLost = true
					return true
				}
				var retryAfter time.Time
				var elapsed time.Duration
				var needsCooldown bool
				isTrial := strings.EqualFold(strings.TrimSpace(t.Spec.Mode), "trial")
				if !isTrial {
					until, startT, elap, needCD := computeJasnaLicenseCooldownUntil(lostStageKey, t.JasnaStartedAt, t.StartedAt, t.DispatchedAt, nowISO, now)
					elapsed = elap
					if needCD {
						needsCooldown = true
						retryAfter = until
						lostCooldownStop = startT
						lostCooldownUntil = until
						lostCooldownTaskID = firstNonEmptyTrimmed(rt.ID, t.RemoteTaskID, t.ID)
						lostCooldownReason = detailedLostErr
						lostCooldownNeedSlotCheck = true
					}
				}
				if !needsCooldown && !isJasnaLicenseCooldownStage(lostStageKey) {
					retryAfter = now.Add(15 * time.Second)
				}
				nodeName := strings.TrimSpace(t.AssignedNodeName)
				if nodeName == "" {
					nodeName = nodeKey
				}
				parkManagedTaskForSameNodeRetry(t, nodeKey, nowISO, detailedLostErr, retryAfter, elapsed, needsCooldown, !isTrial && isJasnaLicenseCooldownStage(lostStageKey))
				requeueEventTitle = fmt.Sprintf("远端状态丢失，保留设备原地自动重试（第 %d 次）· %s", t.RetryCount, t.Title)
				requeueEventDetail = fmt.Sprintf("节点 %s: %s", nodeName, t.WaitReason)
				return true
			})
			if ok {
				if !lostCooldownStop.IsZero() {
					s.recordKeyNodeCooldownLease(updated.AssignedKeyID, nodeKey, lostCooldownTaskID, lostCooldownStop, lostCooldownReason)
					if lostCooldownNeedSlotCheck {
						freeSlots, earliestUntil := s.hasFreeLicenseSlotAfterCooldown(updated.AssignedKeyID, nodeKey, now)
						if refreshed, okUpd := s.applyCooldownSlotRetrySchedule(mt.ID, lostCooldownUntil, freeSlots, earliestUntil, now); okUpd {
							updated = refreshed
							nodeName := strings.TrimSpace(updated.AssignedNodeName)
							if nodeName == "" {
								nodeName = nodeKey
							}
							requeueEventTitle = fmt.Sprintf("远端状态丢失，保留设备原地自动重试（第 %d 次）· %s", updated.RetryCount, updated.Title)
							requeueEventDetail = fmt.Sprintf("节点 %s: %s", nodeName, updated.WaitReason)
						}
					}
				}
				if requeueEventTitle != "" {
					s.recordPoolEvent(eventlog.LevelWarning, "jasna.retrying", requeueEventTitle, requeueEventDetail, nodeKey, mt.ID)
				}
				if shouldNotifyLost {
					s.notifyManagedTerminal(updated)
					if s.mgr != nil {
						s.mgr.SyncTaskLogAsync(updated.ID, updated.AssignedNode, updated.RemoteTaskID)
					}
					freedSlot = true
				}
				stateChanged = true
			}
			continue
		}

		if !rt.LocalOnly {
			if trig, _, _, _ := s.observeRemoteLicenseLimitError(nodeKey, rt, mt.AssignedKeyID, now); trig {
				anyLimitTriggered = true
				stateChanged = true
			}
		}

		isRuntimeLimitErr := IsJasnaLicenseLimitError(rt.Error)
		shouldNotifyTerminal := false
		var requeueEventTitle, requeueEventDetail string
		var nodeCooldownStop time.Time
		var nodeCooldownUntil time.Time
		var nodeCooldownTaskID string
		var nodeCooldownReason string
		var nodeCooldownForRetry bool
		updated, ok := s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
			if isManagedTerminalState(t.State) {
				return false
			}
			if t.RemoteTaskID != "" && t.RemoteTaskID != rt.ID {
				return false
			}
			prevState := t.State
			prevMode := t.Spec.Mode
			prevStage := t.Stage
			prevLastStage := t.LastStage
			prevWasUploadOnly := isManagedTaskUploadOnly(*t)
			prevUploadMode := t.EffectiveUploadMode
			prevUploadDest := t.EffectiveUploadDest
			prevUploadSuffix := t.EffectiveUploadSuffix
			prevFileSizeBytes := t.FileSizeBytes
			prevMediaDurationSec := t.MediaDurationSec
			prevFrameCount := t.FrameCount
			prevFPS := t.FPS
			prevVideoWidth := t.VideoWidth
			prevVideoHeight := t.VideoHeight
			prevBitrateBps := t.BitrateBps
			var prevOutputMedia OutputMediaInfo
			hadPrevOutputMedia := t.OutputMedia != nil
			if hadPrevOutputMedia {
				prevOutputMedia = *t.OutputMedia
			}
			prevStartedAt := t.StartedAt
			prevDispatchedAt := t.DispatchedAt
			prevJasnaStartedAt := t.JasnaStartedAt
			prevProgress := t.Progress
			prevStageProgress := t.StageProgress
			prevText := t.ProgressText

			if rm := strings.ToLower(strings.TrimSpace(rt.Mode)); rm == "run" || rm == "trial" {
				if t.Spec.Mode != rm {
					t.Spec.Mode = rm
					if rm == "trial" {
						t.Spec.AutoUpload = false
						t.Spec.UploadMode = "none"
					}
				}
			}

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
			t.StageProgress = rt.StageProgress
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
			applyEffectiveUploadFromTaskStatus(t, rt)
			mergeTaskMediaMetadata(t, rt)
			t.Resumable = rt.Resumable
			t.HasResumeCache = rt.HasResumeCache
			t.ResumeCount = rt.ResumeCount
			t.ExitCode = rt.ExitCode
			t.Error = rt.Error
			if rt.StartedAt != "" {
				t.StartedAt = rt.StartedAt
			}
			if rt.JasnaStartedAt != "" {
				t.JasnaStartedAt = rt.JasnaStartedAt
			}
			if rt.UpdatedAt != "" {
				t.UpdatedAt = rt.UpdatedAt
			}

			effectiveStarted := strings.TrimSpace(rt.StartedAt)
			if effectiveStarted == "" {
				effectiveStarted = prevStartedAt
			}
			effectiveJasnaStarted := strings.TrimSpace(rt.JasnaStartedAt)
			if effectiveJasnaStarted == "" {
				effectiveJasnaStarted = prevJasnaStartedAt
			}

			switch rt.Stage {
			case "succeeded":
				t.State = StateSucceeded
				t.Progress = 100
				t.StageProgress = 100
				if rt.FinishedAt != "" {
					t.FinishedAt = rt.FinishedAt
				} else {
					t.FinishedAt = nowISO
				}
				finishLatestAttempt(t, "succeeded", "", t.FinishedAt)
			case "failed":
				failedStageKey := resolveFailedStageKey(rt.LastStage, rt.Stages, "", t.Spec.Mode, t.Spec.Model, t.Spec.Upscale)
				if failedStageKey == "" {
					failedStageKey = prevLastStage
				}
				if failedStageKey == "" && prevStage != "" && prevStage != "failed" && prevStage != "cancelled" {
					failedStageKey = prevStage
				}
				if t.LastStage == "" && failedStageKey != "" {
					t.LastStage = failedStageKey
				}
				detailedErr := FormatManagedFailureReason(rt.Error, failedStageKey, rt.Stages, t.Spec.Mode, rt.ExitCode)
				t.Error = detailedErr
				finAt := rt.FinishedAt
				if finAt == "" {
					finAt = nowISO
				}
				finishLatestAttempt(t, "failed", detailedErr, finAt)
				if failedStageKey == "downloading" {
					// Only video download failure abandons the task into persisted history and frees the device.
					abandonManagedTaskDownloadFailure(t, finAt, detailedErr)
					t.UpdatedAt = nowISO
					stateChanged = true
					freedSlot = true
					shouldNotifyTerminal = true
					return true
				}
				// Jasna/runtime failure never abandons the task and never returns to Waiting Queue while device exists.
				var retryAfter time.Time
				var elapsed time.Duration
				var needsCooldown bool
				isTrial := strings.EqualFold(strings.TrimSpace(t.Spec.Mode), "trial")
				if !isTrial {
					until, startT, elap, needCD := computeJasnaLicenseCooldownUntil(failedStageKey, effectiveJasnaStarted, effectiveStarted, prevDispatchedAt, finAt, now)
					elapsed = elap
					if needCD {
						needsCooldown = true
						retryAfter = until
						nodeCooldownStop = startT
						nodeCooldownUntil = until
						nodeCooldownTaskID = firstNonEmptyTrimmed(rt.ID, t.RemoteTaskID, t.ID)
						nodeCooldownReason = detailedErr
						nodeCooldownForRetry = true
					}
				}
				if !needsCooldown && !isJasnaLicenseCooldownStage(failedStageKey) {
					retryAfter = now.Add(15 * time.Second)
				}
				parkManagedTaskForSameNodeRetry(t, nodeKey, nowISO, detailedErr, retryAfter, elapsed, needsCooldown, !isTrial && isJasnaLicenseCooldownStage(failedStageKey))
				requeueEventTitle = fmt.Sprintf("Jasna 运行异常，保留设备原地自动重试（第 %d 次）· %s", t.RetryCount, t.Title)
				requeueEventDetail = fmt.Sprintf("节点 %s: %s", mt.AssignedNodeName, t.WaitReason)
				stateChanged = true
				return true
			case "cancelled":
				finishLatestAttempt(t, "cancelled", rt.Error, nowISO)
				t.State = StateCancelled
				if rt.FinishedAt != "" {
					t.FinishedAt = rt.FinishedAt
				} else {
					t.FinishedAt = nowISO
				}
				if !strings.EqualFold(strings.TrimSpace(t.Spec.Mode), "trial") {
					cancelStage := resolveFailedStageKey(rt.LastStage, rt.Stages, prevLastStage, t.Spec.Mode, t.Spec.Model, t.Spec.Upscale)
					if cancelStage == "" && prevStage != "" && prevStage != "cancelled" {
						cancelStage = prevStage
					}
					if until, startT, _, needCD := computeJasnaLicenseCooldownUntil(cancelStage, effectiveJasnaStarted, effectiveStarted, prevDispatchedAt, t.FinishedAt, now); needCD {
						nodeCooldownStop = startT
						nodeCooldownUntil = until
						nodeCooldownTaskID = firstNonEmptyTrimmed(rt.ID, t.RemoteTaskID, t.ID)
						nodeCooldownReason = "任务已取消"
					}
				}
			default:
				t.State = StateRunning
				t.FinishedAt = ""
			}

			if t.State != prevState || t.Spec.Mode != prevMode {
				stateChanged = true
				if isManagedTerminalState(t.State) {
					freedSlot = true
					shouldNotifyTerminal = true
				}
				return true
			}
			outputChanged := (t.OutputMedia != nil) != hadPrevOutputMedia ||
				(t.OutputMedia != nil && *t.OutputMedia != prevOutputMedia)
			if t.Stage != prevStage || math.Abs(t.Progress-prevProgress) >= 0.1 || math.Abs(t.StageProgress-prevStageProgress) >= 0.1 || t.ProgressText != prevText ||
				t.EffectiveUploadMode != prevUploadMode || t.EffectiveUploadDest != prevUploadDest ||
				!equalStringPtr(t.EffectiveUploadSuffix, prevUploadSuffix) ||
				t.FileSizeBytes != prevFileSizeBytes || t.MediaDurationSec != prevMediaDurationSec ||
				t.FrameCount != prevFrameCount || t.FPS != prevFPS ||
				t.VideoWidth != prevVideoWidth || t.VideoHeight != prevVideoHeight ||
				t.BitrateBps != prevBitrateBps || outputChanged {
				if t.State == StateRunning && !prevWasUploadOnly && isManagedTaskUploadOnly(*t) {
					stateChanged = true
					freedSlot = true
				} else if t.EffectiveUploadMode != prevUploadMode || t.EffectiveUploadDest != prevUploadDest ||
					!equalStringPtr(t.EffectiveUploadSuffix, prevUploadSuffix) {
					stateChanged = true
				} else {
					progressChanged = true
				}
				return true
			}
			return false
		})
		if ok {
			cdKeyID := strings.TrimSpace(updated.AssignedKeyID)
			if cdKeyID == "" {
				cdKeyID = strings.TrimSpace(rt.KeyID)
			}
			if !nodeCooldownStop.IsZero() {
				s.recordKeyNodeCooldownLease(cdKeyID, nodeKey, nodeCooldownTaskID, nodeCooldownStop, nodeCooldownReason)
				if nodeCooldownForRetry {
					freeSlots, earliestUntil := s.hasFreeLicenseSlotAfterCooldown(cdKeyID, nodeKey, now)
					if refreshed, okUpd := s.applyCooldownSlotRetrySchedule(mt.ID, nodeCooldownUntil, freeSlots, earliestUntil, now); okUpd {
						updated = refreshed
						requeueEventDetail = fmt.Sprintf("节点 %s: %s", mt.AssignedNodeName, updated.WaitReason)
					}
				}
			} else if isRuntimeLimitErr && strings.EqualFold(strings.TrimSpace(updated.Stage), "retrying") {
				freeSlots, earliestUntil := s.hasFreeLicenseSlotAfterCooldown(cdKeyID, nodeKey, now)
				if freeSlots == 0 && !earliestUntil.IsZero() {
					if refreshed, okUpd := s.applyCooldownSlotRetrySchedule(mt.ID, earliestUntil, 0, earliestUntil, now); okUpd {
						updated = refreshed
						requeueEventDetail = fmt.Sprintf("节点 %s: %s", mt.AssignedNodeName, updated.WaitReason)
					}
				}
			}
			if requeueEventTitle != "" {
				s.recordPoolEvent(eventlog.LevelWarning, "jasna.retrying", requeueEventTitle, requeueEventDetail, nodeKey, mt.ID)
			}
			if shouldNotifyTerminal {
				s.notifyManagedTerminal(updated)
				if s.mgr != nil {
					s.mgr.SyncTaskLogAsync(updated.ID, updated.AssignedNode, updated.RemoteTaskID)
				}
				if updated.State == StateSucceeded && len(outputProbePathsForManagedTask(updated)) > 0 {
					s.probeCompletedTaskOutputAsync(updated)
				}
			}
		}
	}

	// Detect state/progress transitions for standalone (non-pool) node tasks on this node.
	poolTasks := s.poolStore.List()
	poolByID, poolByNodeRemote := buildPoolTaskLookup(poolTasks)
	var terminalPoolByID map[string]string
	var terminalPoolByRemote map[string]string
	if s.mgr != nil {
		for _, mt := range poolTasks {
			if !isManagedTerminalState(mt.State) {
				continue
			}
			if terminalPoolByID == nil {
				terminalPoolByID = make(map[string]string)
			}
			terminalPoolByID[mt.ID] = mt.ID
			if mt.RemoteTaskID != "" && canonicalSessionKey(mt.AssignedNode) == canonNode {
				if terminalPoolByRemote == nil {
					terminalPoolByRemote = make(map[string]string)
				}
				terminalPoolByRemote[mt.RemoteTaskID] = mt.ID
			}
		}
	}
	var sigParts []string
	var activeExtCount int
	var activeExtComputeCount int
	for _, rt := range ov.Tasks {
		if rt.LocalOnly {
			continue
		}
		matchedPool := false
		if rt.PoolTaskID != "" {
			if _, ok := poolByID[rt.PoolTaskID]; ok {
				matchedPool = true
			}
		}
		if !matchedPool {
			if _, ok := poolByNodeRemote[nodeRemotePair{node: canonNode, remoteID: rt.ID}]; ok {
				matchedPool = true
			}
		}
		if matchedPool {
			if isTerminalStage(rt.Stage) && s.mgr != nil {
				poolID := terminalPoolByID[rt.PoolTaskID]
				if poolID == "" {
					poolID = terminalPoolByRemote[rt.ID]
				}
				if poolID != "" && !s.mgr.HasSyncedManagedTaskLog(poolID) {
					s.mgr.SyncTaskLogAsync(poolID, nodeKey, rt.ID)
				}
			}
			continue
		}
		if !rt.LocalOnly {
			if trig, _, _, _ := s.observeRemoteLicenseLimitError(nodeKey, rt, "", now); trig {
				anyLimitTriggered = true
				stateChanged = true
			}
		}
		if isRemoteTaskActive(rt) {
			activeExtCount++
		}
		if isRemoteTaskOccupyingComputeSlot(rt) {
			activeExtComputeCount++
		}
		pctBucket := int(rt.Progress * 10)
		sigParts = append(sigParts, fmt.Sprintf("%s:%s:%d:%s:%v", rt.ID, rt.Stage, pctBucket, rt.ProgressText, rt.NeedsConfirm))
	}
	if ov.Env.ActiveSlots > activeExtComputeCount {
		// Include raw external slot signature if unaccounted slots exist.
		sigParts = append(sigParts, fmt.Sprintf("slots:%d", ov.Env.ActiveSlots))
	}
	sort.Strings(sigParts)
	newExtSig := fmt.Sprintf("act=%d|%s", activeExtComputeCount, strings.Join(sigParts, "|"))

	s.mu.Lock()
	prevExtSig, hadPrevExt := s.lastExternalSig[nodeKey]
	if newExtSig != prevExtSig {
		s.lastExternalSig[nodeKey] = newExtSig
	}
	s.mu.Unlock()
	if hadPrevExt && newExtSig != prevExtSig {
		prevAct := parseExtActivePrefix(prevExtSig)
		if prevAct != activeExtComputeCount {
			stateChanged = true
			if prevAct > activeExtComputeCount {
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
	if !deploying {
		s.probeIncompletePoolMediaAsync()
	}

	if anyLimitTriggered && s.mgr != nil {
		s.mgr.EmitKeysSnapshot()
	}

	if stateChanged || firstOverview {
		s.emitSnapshot(true)
	} else if progressChanged {
		s.emitSnapshot(false)
	}
	if freedSlot {
		s.Nudge()
	}
	if (stateChanged || freedSlot || activatedChanged) && s.mgr != nil {
		s.mgr.EmitKeysSnapshot()
	}
}

// OnNodeOfflineConfirmed immediately reconciles running/dispatching tasks for a node confirmed gone/stopped.
func (s *Scheduler) OnNodeOfflineConfirmed(nodeKey string, colabReclaimed bool) {
	s.handleNodeOffline(nodeKey, true, colabReclaimed)
}

func effectiveErrorRetryLimit(t ManagedTask) int {
	if taskUsesNodeLocalInput(t) {
		return 0
	}
	if t.Dispatch.Mode == DispatchModePinned {
		if t.Dispatch.MaxRetries > 0 {
			if t.Dispatch.MaxRetries > defaultAutoErrorMaxRetries {
				return defaultAutoErrorMaxRetries
			}
			return t.Dispatch.MaxRetries
		}
		return 0
	}
	if !t.Dispatch.AllowAutoReassign {
		return 0
	}
	if t.Dispatch.MaxRetries > 0 {
		if t.Dispatch.MaxRetries > defaultAutoErrorMaxRetries {
			return defaultAutoErrorMaxRetries
		}
		return t.Dispatch.MaxRetries
	}
	return defaultAutoErrorMaxRetries
}

func firstNonEmptyTrimmed(vals ...string) string {
	for _, v := range vals {
		if tr := strings.TrimSpace(v); tr != "" {
			return tr
		}
	}
	return ""
}

func mergeCooldownLeases(now time.Time, groups ...[]nodeCooldownLease) []nodeCooldownLease {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	byKey := make(map[string]nodeCooldownLease)
	for _, g := range groups {
		for _, l := range g {
			if !l.Until.After(now) {
				continue
			}
			tid := strings.TrimSpace(l.TaskID)
			dedupKey := "anon:" + l.Until.UTC().Truncate(time.Second).Format(time.RFC3339)
			if tid != "" {
				dedupKey = "task:" + tid
			}
			if cur, exists := byKey[dedupKey]; !exists || l.Until.After(cur.Until) {
				byKey[dedupKey] = nodeCooldownLease{
					TaskID: tid,
					Until:  l.Until,
					Reason: strings.TrimSpace(l.Reason),
				}
			}
		}
	}
	if len(byKey) == 0 {
		return nil
	}
	out := make([]nodeCooldownLease, 0, len(byKey))
	for _, l := range byKey {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Until.Equal(out[j].Until) {
			return out[i].Until.Before(out[j].Until)
		}
		return out[i].TaskID < out[j].TaskID
	})
	if len(out) > maxKeyConcurrent*2 {
		out = out[len(out)-maxKeyConcurrent*2:]
	}
	return out
}

func remoteTaskCooldownLease(rt TaskStatus, now time.Time) (nodeCooldownLease, bool) {
	if rt.LocalOnly || isRemoteTaskActive(rt) || strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
		return nodeCooldownLease{}, false
	}
	if rt.Stage != "failed" && rt.Stage != "cancelled" {
		return nodeCooldownLease{}, false
	}
	stageKey := resolveFailedStageKey(rt.LastStage, rt.Stages, "", rt.Mode, rt.Model, rt.Upscale)
	if strings.TrimSpace(rt.JasnaStartedAt) == "" && !isJasnaLicenseCooldownStage(stageKey) {
		return nodeCooldownLease{}, false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	startTime, okStart := parseTaskTimestamp(rt.JasnaStartedAt)
	if !okStart && isJasnaLicenseCooldownStage(stageKey) {
		startTime, okStart = parseTaskTimestamp(rt.StartedAt)
	}
	if !okStart {
		startTime, okStart = parseTaskTimestamp(rt.FinishedAt)
	}
	if !okStart {
		startTime, okStart = parseTaskTimestamp(rt.UpdatedAt)
	}
	if !okStart {
		return nodeCooldownLease{}, false
	}
	if startTime.After(now.Add(1 * time.Minute)) {
		startTime = now
	}
	until := startTime.Add(jasnaLicenseCooldown)
	if !until.After(now) {
		return nodeCooldownLease{}, false
	}
	return nodeCooldownLease{
		TaskID: firstNonEmptyTrimmed(rt.ID, rt.PoolTaskID),
		Until:  until,
		Reason: "激活码 15 分钟冷却占位中",
	}, true
}

// computeJasnaLicenseCooldownUntil computes the residual 15-minute online license cooldown anchored at jasnaStartedAt.
func computeJasnaLicenseCooldownUntil(stageKey, jasnaStartedAt, startedAt, dispatchedAt, finishedAt string, now time.Time) (until time.Time, startTime time.Time, elapsed time.Duration, needsCooldown bool) {
	if strings.TrimSpace(jasnaStartedAt) == "" && !isJasnaLicenseCooldownStage(stageKey) {
		return time.Time{}, time.Time{}, 0, false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var okStart bool
	if strings.TrimSpace(jasnaStartedAt) != "" {
		startTime, okStart = parseTaskTimestamp(jasnaStartedAt)
	}
	if !okStart {
		startTime, okStart = parseTaskTimestamp(startedAt)
	}
	if !okStart {
		startTime, okStart = parseTaskTimestamp(dispatchedAt)
	}
	if !okStart {
		startTime = now
	} else if startTime.After(now.Add(1 * time.Minute)) {
		startTime = now
	}

	stopTime, okStop := parseTaskTimestamp(finishedAt)
	if !okStop {
		stopTime = now
	} else if stopTime.Before(startTime) {
		stopTime = startTime
	}
	elapsed = stopTime.Sub(startTime)
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed >= jasnaLicenseCooldown {
		return time.Time{}, startTime, elapsed, false
	}
	until = startTime.Add(jasnaLicenseCooldown)
	if !until.After(now) {
		if remElapsed := now.Sub(startTime); remElapsed > elapsed {
			elapsed = remElapsed
		}
		return time.Time{}, startTime, elapsed, false
	}
	return until, startTime, elapsed, true
}

func (s *Scheduler) recordNodeLicenseCooldown(nodeKey string, stopTime time.Time, reason string) {
	s.recordNodeLicenseCooldownLease(nodeKey, "", stopTime, reason)
}

func (s *Scheduler) recordNodeLicenseCooldownLease(nodeKey, taskID string, stopTime time.Time, reason string) {
	nk := inFlightKey(nodeKey)
	if nk == "" || stopTime.IsZero() {
		return
	}
	now := time.Now().UTC()
	until := stopTime.Add(jasnaLicenseCooldown)
	if !until.After(now) {
		return
	}
	s.mu.Lock()
	if s.nodeLicenseCooldown == nil {
		s.nodeLicenseCooldown = make(map[string][]nodeCooldownLease)
	}
	s.nodeLicenseCooldown[nk] = mergeCooldownLeases(now, s.nodeLicenseCooldown[nk], []nodeCooldownLease{{
		TaskID: strings.TrimSpace(taskID),
		Until:  until,
		Reason: reason,
	}})
	s.mu.Unlock()
}

func (s *Scheduler) activeNodeLicenseCooldownLeases(nodeKey string, now time.Time) []nodeCooldownLease {
	nk := inFlightKey(nodeKey)
	if nk == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	active := mergeCooldownLeases(now, s.nodeLicenseCooldown[nk])
	if len(active) == 0 {
		delete(s.nodeLicenseCooldown, nk)
		return nil
	}
	s.nodeLicenseCooldown[nk] = active
	return active
}

func (s *Scheduler) mergedLegacyCooldownLeases(nodeKey string, ov *DeviceOverview, now time.Time) []nodeCooldownLease {
	var taskLeases []nodeCooldownLease
	if ov != nil {
		for _, rt := range ov.Tasks {
			if lease, ok := remoteTaskCooldownLease(rt, now); ok {
				taskLeases = append(taskLeases, lease)
			}
		}
	}
	return mergeCooldownLeases(now, s.activeNodeLicenseCooldownLeases(nodeKey, now), taskLeases)
}

func (s *Scheduler) pruneExpiredNodeLicenseCooldown(nodeKey string, now time.Time) {
	nk := inFlightKey(nodeKey)
	if nk == "" {
		return
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s.mu.Lock()
	active := mergeCooldownLeases(now, s.nodeLicenseCooldown[nk])
	if len(active) == 0 {
		delete(s.nodeLicenseCooldown, nk)
	} else {
		s.nodeLicenseCooldown[nk] = active
	}
	s.mu.Unlock()
}

func (s *Scheduler) clearNodeLicenseCooldown(nodeKey string) {
	nk := inFlightKey(nodeKey)
	if nk == "" {
		return
	}
	s.mu.Lock()
	delete(s.nodeLicenseCooldown, nk)
	s.mu.Unlock()
}

func (s *Scheduler) activeNodeLimitBlock(nodeKey string, now time.Time) (nodeCooldownLease, bool) {
	nk := inFlightKey(nodeKey)
	if nk == "" {
		return nodeCooldownLease{}, false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	info, ok := s.nodeLimitBlocked[nk]
	if !ok {
		return nodeCooldownLease{}, false
	}
	if !info.Until.After(now) {
		delete(s.nodeLimitBlocked, nk)
		return nodeCooldownLease{}, false
	}
	return info, true
}

func (s *Scheduler) clearKeyLimitBlock(keyID string) {
	kid := strings.TrimSpace(keyID)
	if kid == "" {
		return
	}
	s.mu.Lock()
	delete(s.keyLimitBlocked, kid)
	s.mu.Unlock()
	if s.mgr != nil {
		if ks := s.mgr.GetKeyStore(); ks != nil {
			ks.ClearKeyLimitBlock(kid)
		}
	}
}

func (s *Scheduler) clearNodeLimitBlock(nodeKey string) {
	nk := inFlightKey(nodeKey)
	if nk == "" {
		return
	}
	s.mu.Lock()
	delete(s.nodeLimitBlocked, nk)
	s.mu.Unlock()
}

func (s *Scheduler) observeRemoteLicenseLimitError(nodeKey string, rt TaskStatus, preferredKeyID string, now time.Time) (triggered bool, until time.Time, keyID string, keyName string) {
	if rt.LocalOnly || strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
		return false, time.Time{}, "", ""
	}
	stageLow := strings.ToLower(strings.TrimSpace(rt.Stage))
	if stageLow != "failed" && stageLow != "retrying" {
		return false, time.Time{}, "", ""
	}
	if !IsJasnaLicenseLimitError(rt.Error) && !IsJasnaLicenseLimitError(rt.ProgressText) {
		return false, time.Time{}, "", ""
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	detectedAt := now
	if stageLow == "failed" {
		if fin, okFin := parseTaskTimestamp(rt.FinishedAt); okFin && !fin.After(now.Add(1*time.Minute)) {
			detectedAt = fin
		}
	}
	until = detectedAt.Add(jasnaLicenseCooldown)
	if !until.After(now) {
		return false, time.Time{}, "", ""
	}

	kid := firstNonEmptyTrimmed(preferredKeyID, rt.KeyID)
	var ks *JasnaKeyStore
	if s.mgr != nil {
		ks = s.mgr.GetKeyStore()
	}
	if (kid == "" || kid == "legacy") && ks != nil {
		if bound := ks.KeyIDsForNode(nodeKey); len(bound) == 1 {
			kid = bound[0]
		}
	}
	if kid == "legacy" {
		kid = ""
	}

	nk := inFlightKey(nodeKey)
	if nk == "" {
		nk = strings.TrimSpace(nodeKey)
	}
	keyScope := kid
	if keyScope == "" {
		keyScope = "legacy:" + nk
	}
	evKey := fmt.Sprintf("%s|%s|%s|%s",
		keyScope,
		firstNonEmptyTrimmed(rt.ID, rt.PoolTaskID, "unknown"),
		stageLow,
		firstNonEmptyTrimmed(rt.JasnaStartedAt, rt.FinishedAt, rt.StartedAt))

	s.mu.Lock()
	if s.seenLicenseLimitEvents == nil {
		s.seenLicenseLimitEvents = make(map[string]time.Time)
	}
	for k, seenAt := range s.seenLicenseLimitEvents {
		if now.Sub(seenAt) > 2*time.Hour {
			delete(s.seenLicenseLimitEvents, k)
		}
	}
	if _, alreadySeen := s.seenLicenseLimitEvents[evKey]; alreadySeen {
		s.mu.Unlock()
		return false, time.Time{}, kid, ""
	}
	s.seenLicenseLimitEvents[evKey] = now

	reason := "运行中触发 Jasna 3 设备 / 15 分钟限制（可能在其他未登记设备使用）"
	if kid != "" {
		if s.keyLimitBlocked == nil {
			s.keyLimitBlocked = make(map[string]nodeCooldownLease)
		}
		if cur, ok := s.keyLimitBlocked[kid]; !ok || until.After(cur.Until) {
			s.keyLimitBlocked[kid] = nodeCooldownLease{
				TaskID: firstNonEmptyTrimmed(rt.ID, rt.PoolTaskID),
				Until:  until,
				Reason: reason,
			}
		} else {
			until = cur.Until
		}
	} else if nk != "" {
		if s.nodeLimitBlocked == nil {
			s.nodeLimitBlocked = make(map[string]nodeCooldownLease)
		}
		if cur, ok := s.nodeLimitBlocked[nk]; !ok || until.After(cur.Until) {
			s.nodeLimitBlocked[nk] = nodeCooldownLease{
				TaskID: firstNonEmptyTrimmed(rt.ID, rt.PoolTaskID),
				Until:  until,
				Reason: reason,
			}
		} else {
			until = cur.Until
		}
	}
	s.mu.Unlock()

	nodeName := nk
	if s.mgr != nil {
		namesMap, _ := s.mgr.sessionDisplayNameMap()
		if dn := strings.TrimSpace(namesMap[nk]); dn != "" {
			nodeName = dn
		}
	}

	if kid != "" {
		if ks != nil {
			if persistedUntil, _ := ks.RecordKeyLimitBlock(kid, nodeName, reason, detectedAt, jasnaLicenseCooldown); !persistedUntil.IsZero() && persistedUntil.After(until) {
				until = persistedUntil
			}
		}
		if s.mgr != nil {
			keyName = s.mgr.lookupKeyName(kid)
		}
		displayKey := firstNonEmptyTrimmed(keyName, kid)
		s.recordPoolEvent(
			eventlog.LevelWarning,
			"jasna.key_license_limit",
			fmt.Sprintf("Key「%s」触发 15 分钟授权限制，已暂停新任务派发", displayKey),
			fmt.Sprintf("节点 %s 运行任务时触发 Jasna 3 设备 / 15 分钟限制（可能在其他未登记设备占用），已自动保护该 Key 至 %s（约 15 分钟）后恢复派发。", nodeName, until.Local().Format("15:04:05")),
			nodeKey,
			firstNonEmptyTrimmed(rt.PoolTaskID, rt.ID),
		)
	} else {
		s.recordPoolEvent(
			eventlog.LevelWarning,
			"jasna.node_license_limit",
			fmt.Sprintf("节点 %s 触发 15 分钟授权限制，已暂停新任务派发", nodeName),
			fmt.Sprintf("节点 %s 运行任务时触发 Jasna 3 设备 / 15 分钟限制（可能在其他未登记设备占用），已自动保护至 %s（约 15 分钟）后恢复派发。", nodeName, until.Local().Format("15:04:05")),
			nodeKey,
			firstNonEmptyTrimmed(rt.PoolTaskID, rt.ID),
		)
	}
	return true, until, kid, keyName
}

type globalKeyRuntimeState struct {
	ID                    string
	Name                  string
	Enabled               bool
	MaxSlots              int
	RunningProcs          int
	CooldownSlots         int
	ActiveProcs           int
	ProcsByNode           map[string]int
	CooldownSlotsByNode   map[string]int
	ActiveDevices         map[string]struct{}
	CoolingUntilByNode    map[string]time.Time
	EarliestCooldownUntil time.Time
	LimitBlockedUntil     time.Time
	LimitBlockedReason    string
}

func (s *Scheduler) snapshotKeyRuntimeState() schedulerKeyRuntimeSnapshot {
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	byKey := make(map[string]int, len(s.inFlightByKey))
	for k, v := range s.inFlightByKey {
		if v > 0 {
			byKey[k] = v
		}
	}
	byKeyNode := make(map[string]int, len(s.inFlightByKeyNode))
	for k, v := range s.inFlightByKeyNode {
		if v > 0 {
			byKeyNode[k] = v
		}
	}
	cd := make(map[string][]nodeCooldownLease, len(s.keyNodeCooldown))
	for k, leases := range s.keyNodeCooldown {
		if active := mergeCooldownLeases(now, leases); len(active) > 0 {
			cd[k] = active
			s.keyNodeCooldown[k] = active
		} else {
			delete(s.keyNodeCooldown, k)
		}
	}
	lb := make(map[string]nodeCooldownLease, len(s.keyLimitBlocked))
	for k, info := range s.keyLimitBlocked {
		if info.Until.After(now) {
			lb[k] = info
		} else {
			delete(s.keyLimitBlocked, k)
		}
	}
	return schedulerKeyRuntimeSnapshot{
		inFlightByKey:     byKey,
		inFlightByKeyNode: byKeyNode,
		keyNodeCooldown:   cd,
		keyLimitBlocked:   lb,
	}
}

func (s *Scheduler) pruneExpiredKeyNodeCooldownForNode(nodeKey string, now time.Time) bool {
	canon := canonicalSessionKey(nodeKey)
	if canon == "" {
		canon = strings.TrimSpace(nodeKey)
	}
	if canon == "" && strings.TrimSpace(nodeKey) == "" {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	removed := false
	s.mu.Lock()
	for bk, leases := range s.keyNodeCooldown {
		if _, nk, ok := strings.Cut(bk, "|"); ok {
			if nk == canon || nk == nodeKey || canonicalSessionKey(nk) == canon {
				active := mergeCooldownLeases(now, leases)
				if len(active) != len(leases) {
					removed = true
				}
				if len(active) == 0 {
					delete(s.keyNodeCooldown, bk)
				} else {
					s.keyNodeCooldown[bk] = active
				}
			}
		}
	}
	s.mu.Unlock()
	return removed
}

func (s *Scheduler) recordKeyNodeCooldown(keyID, nodeKey string, stopTime time.Time, reason string) {
	s.recordKeyNodeCooldownLease(keyID, nodeKey, "", stopTime, reason)
}

func (s *Scheduler) recordKeyNodeCooldownLease(keyID, nodeKey, taskID string, stopTime time.Time, reason string) {
	kid := strings.TrimSpace(keyID)
	if (kid == "" || kid == "legacy") && s.mgr != nil {
		if ks := s.mgr.GetKeyStore(); ks != nil {
			if bound := ks.KeyIDsForNode(nodeKey); len(bound) == 1 {
				kid = bound[0]
			}
		}
	}
	if kid == "" || kid == "legacy" {
		s.recordNodeLicenseCooldownLease(nodeKey, taskID, stopTime, reason)
		return
	}
	nk := inFlightKey(nodeKey)
	if nk == "" || stopTime.IsZero() {
		return
	}
	now := time.Now().UTC()
	until := stopTime.Add(jasnaLicenseCooldown)
	if !until.After(now) {
		return
	}
	bk := kid + "|" + nk
	tid := strings.TrimSpace(taskID)
	s.mu.Lock()
	if s.keyNodeCooldown == nil {
		s.keyNodeCooldown = make(map[string][]nodeCooldownLease)
	}
	s.keyNodeCooldown[bk] = mergeCooldownLeases(now, s.keyNodeCooldown[bk], []nodeCooldownLease{{
		TaskID: tid,
		Until:  until,
		Reason: reason,
	}})
	s.mu.Unlock()

	if s.mgr != nil {
		if ks := s.mgr.GetKeyStore(); ks != nil {
			namesMap, _ := s.mgr.sessionDisplayNameMap()
			ks.RecordCooldownLease(kid, nk, namesMap[nk], tid, stopTime, jasnaLicenseCooldown, reason)
		}
	}
}

func (s *Scheduler) hasFreeLicenseSlotAfterCooldown(keyID, nodeKey string, now time.Time) (freeSlots int, earliestCooldownUntil time.Time) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	kid := strings.TrimSpace(keyID)
	var ks *JasnaKeyStore
	if s.mgr != nil {
		ks = s.mgr.GetKeyStore()
	}
	if kid == "" && ks != nil {
		if ids := ks.KeyIDsForNode(nodeKey); len(ids) > 0 {
			usage := s.buildCurrentGlobalKeyUsage(now)
			totalFree := 0
			for _, id := range ids {
				if kst := usage[id]; kst != nil && kst.Enabled {
					if !kst.LimitBlockedUntil.IsZero() && kst.LimitBlockedUntil.After(now) {
						if earliestCooldownUntil.IsZero() || kst.LimitBlockedUntil.Before(earliestCooldownUntil) {
							earliestCooldownUntil = kst.LimitBlockedUntil
						}
						continue
					}
					if kst.MaxSlots <= 0 {
						continue
					}
					rem := max(0, kst.MaxSlots-kst.ActiveProcs)
					totalFree += rem
					if rem == 0 && kst.CooldownSlots > 0 && !kst.EarliestCooldownUntil.IsZero() {
						if earliestCooldownUntil.IsZero() || kst.EarliestCooldownUntil.Before(earliestCooldownUntil) {
							earliestCooldownUntil = kst.EarliestCooldownUntil
						}
					}
				}
			}
			return totalFree, earliestCooldownUntil
		}
	}
	if kid != "" && kid != "legacy" {
		usage := s.buildCurrentGlobalKeyUsage(now)
		if kst := usage[kid]; kst != nil {
			if !kst.Enabled {
				return 0, kst.EarliestCooldownUntil
			}
			if !kst.LimitBlockedUntil.IsZero() && kst.LimitBlockedUntil.After(now) {
				return 0, kst.LimitBlockedUntil
			}
			if kst.MaxSlots <= 0 {
				return 0, kst.EarliestCooldownUntil
			}
			return max(0, kst.MaxSlots-kst.ActiveProcs), kst.EarliestCooldownUntil
		}
	}

	if lb, hasLB := s.activeNodeLimitBlock(nodeKey, now); hasLB {
		return 0, lb.Until
	}

	var ov *DeviceOverview
	if s.mgr != nil {
		ov = s.mgr.cachedOverviewClone(nodeKey)
	}
	legacyLeases := s.mergedLegacyCooldownLeases(nodeKey, ov, now)
	activeWorkerSlots := 0
	if ov != nil {
		for _, rt := range ov.Tasks {
			if !rt.LocalOnly && isRemoteTaskOccupyingComputeSlot(rt) && !strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
				activeWorkerSlots++
			}
		}
	}
	if len(legacyLeases) > 0 {
		earliestCooldownUntil = legacyLeases[0].Until
	}
	return max(0, maxKeyConcurrent-activeWorkerSlots-len(legacyLeases)), earliestCooldownUntil
}

func (s *Scheduler) applyCooldownSlotRetrySchedule(taskID string, ownLeaseUntil time.Time, freeSlots int, earliestCooldownUntil time.Time, now time.Time) (ManagedTask, bool) {
	if s.poolStore == nil {
		return ManagedTask{}, false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return s.poolStore.UpdateIfExists(taskID, func(t *ManagedTask) bool {
		if t.State != StateRunning || !strings.EqualFold(strings.TrimSpace(t.Stage), "retrying") {
			return false
		}
		detail := strings.TrimSpace(t.Error)
		if freeSlots > 0 {
			retryAfter := now.Add(15 * time.Second)
			t.RetryAfter = retryAfter.UTC().Format(time.RFC3339)
			t.WaitReason = fmt.Sprintf("%s，原进程占用 1 个 15 分钟冷却名额（当前激活码仍有 %d 个可用名额），将在 15 秒后原地自动重试（第 %d 次）",
				detail, freeSlots, t.RetryCount)
		} else {
			targetUntil := earliestCooldownUntil
			if targetUntil.IsZero() || !targetUntil.After(now) {
				targetUntil = ownLeaseUntil
			}
			if targetUntil.IsZero() || !targetUntil.After(now) {
				retryAfter := now.Add(15 * time.Second)
				t.RetryAfter = retryAfter.UTC().Format(time.RFC3339)
				t.WaitReason = fmt.Sprintf("%s，保留当前设备并将在 15 秒后原地自动重试（第 %d 次）", detail, t.RetryCount)
			} else {
				rem := targetUntil.Sub(now)
				t.RetryAfter = targetUntil.UTC().Format(time.RFC3339)
				t.WaitReason = fmt.Sprintf("%s，当前激活码名额已满（含 15 分钟冷却占位），保留当前设备并将在 %s（约 %s 后）释放名额后原地自动重试（第 %d 次）",
					detail, targetUntil.Local().Format("15:04:05"), FormatDurationCN(int64(math.Ceil(rem.Seconds()))), t.RetryCount)
			}
		}
		t.ProgressText = t.WaitReason
		return true
	})
}

func (s *Scheduler) buildCurrentGlobalKeyUsage(now time.Time) map[string]*globalKeyRuntimeState {
	if s.mgr == nil {
		return nil
	}
	var sessions []colab.SessionInfo
	if s.mgr.nodeReg != nil {
		sessions = s.mgr.nodeReg.CachedNodes()
	} else {
		for _, k := range s.mgr.listKnownSessionKeys() {
			sessions = append(sessions, colab.SessionInfo{Key: k, Name: k, Status: "IDLE"})
		}
	}
	activeSessions := make([]colab.SessionInfo, 0, len(sessions))
	for _, sess := range sessions {
		if !sess.IsOrphan {
			activeSessions = append(activeSessions, sess)
		}
	}
	poolActiveByNode := make(map[string][]ManagedTask)
	if s.poolStore != nil {
		for _, mt := range s.poolStore.ActiveTasks() {
			if nk := inFlightKey(mt.AssignedNode); nk != "" {
				poolActiveByNode[nk] = append(poolActiveByNode[nk], mt)
			}
		}
	}
	rtSnap := s.snapshotKeyRuntimeState()
	return s.buildGlobalKeyRuntimeUsage(now, activeSessions, poolActiveByNode, rtSnap.inFlightByKey, rtSnap.inFlightByKeyNode, rtSnap.keyNodeCooldown, rtSnap.keyLimitBlocked)
}

func (s *Scheduler) buildGlobalKeyRuntimeUsage(
	now time.Time,
	activeSessions []colab.SessionInfo,
	poolActiveByNode map[string][]ManagedTask,
	inFlightByKey map[string]int,
	inFlightByKeyNode map[string]int,
	keyNodeCD map[string][]nodeCooldownLease,
	keyLimitBlocked map[string]nodeCooldownLease,
) map[string]*globalKeyRuntimeState {
	res := make(map[string]*globalKeyRuntimeState)
	if s.mgr == nil {
		return res
	}
	ks := s.mgr.GetKeyStore()
	if ks == nil {
		return res
	}

	records := ks.List()
	if len(records) == 0 {
		return res
	}
	for _, rec := range records {
		st := &globalKeyRuntimeState{
			ID:                  rec.ID,
			Name:                rec.Name,
			Enabled:             rec.Enabled,
			MaxSlots:            rec.EffectiveMaxSlots(),
			ProcsByNode:         make(map[string]int),
			CooldownSlotsByNode: make(map[string]int),
			ActiveDevices:       make(map[string]struct{}),
			CoolingUntilByNode:  make(map[string]time.Time),
		}
		if until, okTS := parseTaskTimestamp(rec.LimitBlockedUntil); okTS && until.After(now) {
			st.LimitBlockedUntil = until
			st.LimitBlockedReason = rec.LimitBlockedReason
		}
		if memLB, okMem := keyLimitBlocked[rec.ID]; okMem && memLB.Until.After(now) && memLB.Until.After(st.LimitBlockedUntil) {
			st.LimitBlockedUntil = memLB.Until
			if strings.TrimSpace(memLB.Reason) != "" {
				st.LimitBlockedReason = memLB.Reason
			}
		}
		res[rec.ID] = st
	}

	rawLeasesByKeyNode := make(map[string][]nodeCooldownLease)
	appendLease := func(kid, nk string, l nodeCooldownLease) {
		bk := kid + "|" + nk
		rawLeasesByKeyNode[bk] = append(rawLeasesByKeyNode[bk], l)
	}

	// Apply persisted bindings & cooldown leases
	boundKeyByNode := make(map[string]string)
	boundAtByNode := make(map[string]string)
	for _, b := range ks.ListBindings() {
		st := res[b.KeyID]
		if st == nil {
			continue
		}
		nk := inFlightKey(b.NodeKey)
		if nk == "" {
			continue
		}
		if b.ActivatedAt != "" {
			if prevAt, has := boundAtByNode[nk]; !has || b.ActivatedAt > prevAt {
				boundKeyByNode[nk] = b.KeyID
				boundAtByNode[nk] = b.ActivatedAt
			}
		}
		for _, bl := range activeBindingCooldownLeases(b, now) {
			if until, ok := parseTaskTimestamp(bl.Until); ok && until.After(now) {
				appendLease(b.KeyID, nk, nodeCooldownLease{
					TaskID: bl.TaskID,
					Until:  until,
					Reason: bl.Reason,
				})
			}
		}
	}

	// Apply scheduler in-memory cooldowns and in-flight reservations
	for bk, leases := range keyNodeCD {
		kid, nk, ok := strings.Cut(bk, "|")
		if !ok || res[kid] == nil {
			continue
		}
		for _, l := range leases {
			if l.Until.After(now) {
				appendLease(kid, nk, l)
			}
		}
	}
	for kid, cnt := range inFlightByKey {
		if cnt > 0 {
			if st := res[kid]; st != nil {
				st.RunningProcs += cnt
			}
		}
	}
	for bk, cnt := range inFlightByKeyNode {
		if cnt <= 0 {
			continue
		}
		kid, nk, ok := strings.Cut(bk, "|")
		if !ok {
			continue
		}
		if st := res[kid]; st != nil {
			st.ProcsByNode[nk] += cnt
			st.ActiveDevices[nk] = struct{}{}
		}
	}

	// Apply concurrent activation reservations
	for kid, devMap := range s.mgr.snapshotKeyInFlightDevices() {
		if st := res[kid]; st != nil {
			for dev := range devMap {
				if nk := inFlightKey(dev); nk != "" {
					st.ActiveDevices[nk] = struct{}{}
				}
			}
		}
	}

	// Inspect all active sessions' overviews and unreflected pool tasks
	seenCanon := make(map[string]struct{}, len(activeSessions))
	for _, sess := range activeSessions {
		nodeKey := strings.TrimSpace(sess.Key)
		if nodeKey == "" {
			nodeKey = sess.Name
		}
		nk := inFlightKey(nodeKey)
		if nk == "" {
			continue
		}
		if _, dup := seenCanon[nk]; dup {
			continue
		}
		seenCanon[nk] = struct{}{}

		online := isSessionStatusOnline(sess.Status)
		ov := s.mgr.cachedOverviewClone(nodeKey)
		activeRemoteIDs := make(map[string]struct{})
		activePoolIDs := make(map[string]struct{})
		nodeBoundKey := boundKeyByNode[nk]
		if nodeBoundKey == "" && ov != nil && len(ov.Env.ActivatedKeyIDs) == 1 && res[ov.Env.ActivatedKeyIDs[0]] != nil {
			nodeBoundKey = ov.Env.ActivatedKeyIDs[0]
		}
		if online && nodeBoundKey != "" {
			if st := res[nodeBoundKey]; st != nil {
				st.ActiveDevices[nk] = struct{}{}
			}
		}

		if ov != nil {
			if online {
				for _, kid := range ov.Env.ActivatedKeyIDs {
					if st := res[kid]; st != nil {
						st.ActiveDevices[nk] = struct{}{}
					}
				}
			}
			for _, rt := range ov.Tasks {
				if rt.LocalOnly {
					continue
				}
				if isRemoteTaskActive(rt) {
					activeRemoteIDs[rt.ID] = struct{}{}
					if rt.PoolTaskID != "" {
						activePoolIDs[rt.PoolTaskID] = struct{}{}
					}
				}
				if strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
					continue
				}
				kid := strings.TrimSpace(rt.KeyID)
				if kid == "" || res[kid] == nil {
					kid = nodeBoundKey
				}
				if kid == "" {
					continue
				}
				st := res[kid]
				if isRemoteTaskOccupyingComputeSlot(rt) {
					st.RunningProcs++
					st.ProcsByNode[nk]++
					st.ActiveDevices[nk] = struct{}{}
				} else if lease, ok := remoteTaskCooldownLease(rt, now); ok {
					appendLease(kid, nk, lease)
				}
			}
		}

		for _, mt := range poolActiveByNode[nk] {
			if mt.State == StateDispatching || strings.EqualFold(strings.TrimSpace(mt.Spec.Mode), "trial") || isManagedTaskUploadOnly(mt) ||
				(strings.EqualFold(strings.TrimSpace(mt.Stage), "retrying") && strings.TrimSpace(mt.RemoteTaskID) == "" && !mt.TmuxAlive) {
				continue
			}
			_, seenRem := activeRemoteIDs[mt.RemoteTaskID]
			_, seenPool := activePoolIDs[mt.ID]
			if (mt.RemoteTaskID != "" && seenRem) || seenPool {
				continue
			}
			kid := strings.TrimSpace(mt.AssignedKeyID)
			if kid == "" || res[kid] == nil {
				kid = nodeBoundKey
			}
			if kid != "" {
				if st := res[kid]; st != nil {
					st.RunningProcs++
					st.ProcsByNode[nk]++
					st.ActiveDevices[nk] = struct{}{}
				}
			}
		}
	}

	for bk, leases := range rawLeasesByKeyNode {
		kid, nk, ok := strings.Cut(bk, "|")
		if !ok {
			continue
		}
		st := res[kid]
		if st == nil {
			continue
		}
		merged := mergeCooldownLeases(now, leases)
		if len(merged) == 0 {
			continue
		}
		st.CooldownSlots += len(merged)
		st.CooldownSlotsByNode[nk] = len(merged)
		st.CoolingUntilByNode[nk] = merged[len(merged)-1].Until
		if st.EarliestCooldownUntil.IsZero() || merged[0].Until.Before(st.EarliestCooldownUntil) {
			st.EarliestCooldownUntil = merged[0].Until
		}
		st.ActiveDevices[nk] = struct{}{}
	}
	for _, st := range res {
		st.ActiveProcs = st.RunningProcs + st.CooldownSlots
	}

	return res
}

func (s *Scheduler) pickBestKeyForNode(cand NodeScheduleCandidate, task ManagedTask, keyUsage map[string]*globalKeyRuntimeState, now time.Time) (keyID string, keyName string, ok bool, reason string) {
	if strings.EqualFold(strings.TrimSpace(task.Spec.Mode), "trial") {
		return "", "", true, ""
	}
	nk := inFlightKey(cand.NodeKey)
	targetKeyID := strings.TrimSpace(task.Dispatch.TargetKeyID)

	evalManagedKey := func(kid string) (keyName string, freeProcs int, procsHere int, activeDevs int, usable bool, blockReason string) {
		kst := keyUsage[kid]
		if kst == nil {
			return kid, 0, 0, 0, false, fmt.Sprintf("绑定 Key (%s) 不存在或已删除", kid)
		}
		if !kst.Enabled {
			return kst.Name, 0, 0, 0, false, fmt.Sprintf("绑定 Key「%s」已停用", kst.Name)
		}
		if !kst.LimitBlockedUntil.IsZero() && kst.LimitBlockedUntil.After(now) {
			return kst.Name, 0, 0, 0, false, fmt.Sprintf("Key「%s」触发 3 设备 / 15 分钟限制，暂停派发至 %s", kst.Name, kst.LimitBlockedUntil.Local().Format("15:04:05"))
		}
		if kst.MaxSlots <= 0 {
			return kst.Name, 0, 0, 0, false, fmt.Sprintf("绑定 Key「%s」剩余可用次数为 0（已在外部设备占满）", kst.Name)
		}
		procsHere = kst.ProcsByNode[nk]
		activeDevs = len(kst.ActiveDevices)
		freeProcs = max(0, kst.MaxSlots-kst.ActiveProcs)
		if freeProcs == 0 {
			if kst.CooldownSlots > 0 {
				return kst.Name, 0, procsHere, activeDevs, false, fmt.Sprintf("Key「%s」已达全局并行上限 (%d/%d，含 %d 个 15 分钟冷却占位)", kst.Name, kst.ActiveProcs, kst.MaxSlots, kst.CooldownSlots)
			}
			return kst.Name, 0, procsHere, activeDevs, false, fmt.Sprintf("Key「%s」已达全局并行上限 (%d/%d 名额)", kst.Name, kst.ActiveProcs, kst.MaxSlots)
		}
		return kst.Name, freeProcs, procsHere, activeDevs, true, ""
	}

	if targetKeyID != "" {
		bound := false
		for _, kid := range cand.ActivatedKeyIDs {
			if kid == targetKeyID {
				bound = true
				break
			}
		}
		if !bound {
			return "", "", false, fmt.Sprintf("节点未绑定指定 Key (%s)", targetKeyID)
		}
		kname, _, _, _, usable, blockRsn := evalManagedKey(targetKeyID)
		if !usable {
			return "", "", false, blockRsn
		}
		return targetKeyID, kname, true, ""
	}

	type keyCand struct {
		id         string
		name       string
		freeProcs  int
		procsHere  int
		activeDevs int
	}
	var usableList []keyCand
	var failReasons []string

	for _, kid := range cand.ActivatedKeyIDs {
		kname, freeProcs, procsHere, activeDevs, usable, blockRsn := evalManagedKey(kid)
		if usable {
			usableList = append(usableList, keyCand{
				id:         kid,
				name:       kname,
				freeProcs:  freeProcs,
				procsHere:  procsHere,
				activeDevs: activeDevs,
			})
		} else if blockRsn != "" {
			failReasons = append(failReasons, blockRsn)
		}
	}

	if len(usableList) > 0 {
		sort.SliceStable(usableList, func(i, j int) bool {
			// 1. Prefer a key already running on this node (packs processes onto existing device)
			hereI := usableList[i].procsHere > 0
			hereJ := usableList[j].procsHere > 0
			if hereI != hereJ {
				return hereI
			}
			// 2. Prefer higher remaining global process slots
			if usableList[i].freeProcs != usableList[j].freeProcs {
				return usableList[i].freeProcs > usableList[j].freeProcs
			}
			// 3. Prefer fewer active devices
			if usableList[i].activeDevs != usableList[j].activeDevs {
				return usableList[i].activeDevs < usableList[j].activeDevs
			}
			return usableList[i].id < usableList[j].id
		})
		return usableList[0].id, usableList[0].name, true, ""
	}

	if cand.LegacyActivated && cand.LicenseCooldownUntil == "" && cand.FreeSlots > 0 {
		return "", "", true, ""
	}
	if len(failReasons) > 0 {
		return "", "", false, strings.Join(failReasons, "；")
	}
	if cand.KeyBlockedReason != "" {
		return "", "", false, cand.KeyBlockedReason
	}
	return "", "", false, "暂无可用 Jasna Key 配额"
}

func countFailedAttemptsOnNode(attempts []TaskAttempt, nodeKey string) int {
	want := canonicalSessionKey(nodeKey)
	if want == "" {
		want = nodeKey
	}
	cnt := 0
	for _, att := range attempts {
		if att.Status != "failed" {
			continue
		}
		ak := canonicalSessionKey(att.NodeKey)
		if ak == "" {
			ak = att.NodeKey
		}
		if ak == want {
			cnt++
		}
	}
	return cnt
}

func computeJasnaLicenseRetryAfter(stageKey, startedAt, dispatchedAt, finishedAt string, now time.Time) (retryAfter time.Time, elapsed time.Duration, needsCooldown bool) {
	return computeJasnaLicenseRetryAfterWithJasnaStart(stageKey, "", startedAt, dispatchedAt, finishedAt, now)
}

func computeJasnaLicenseRetryAfterWithJasnaStart(stageKey, jasnaStartedAt, startedAt, dispatchedAt, finishedAt string, now time.Time) (retryAfter time.Time, elapsed time.Duration, needsCooldown bool) {
	until, _, elapsed, needCD := computeJasnaLicenseCooldownUntil(stageKey, jasnaStartedAt, startedAt, dispatchedAt, finishedAt, now)
	return until, elapsed, needCD
}

func abandonManagedTaskDownloadFailure(t *ManagedTask, finAt, detailedErr string) {
	t.State = StateFailed
	t.Stage = "failed"
	t.TmuxAlive = false
	t.RetryAfter = ""
	t.WaitReason = ""
	t.Error = detailedErr
	t.ProgressText = detailedErr
	t.FinishedAt = finAt
	t.UpdatedAt = finAt
}

func parkManagedTaskForSameNodeRetry(t *ManagedTask, nodeKey, nowISO, detailedErr string, retryAfter time.Time, elapsed time.Duration, needsCooldown, isCooldownStage bool) {
	now := time.Now()
	t.State = StateRunning
	t.Stage = "retrying"
	t.AssignedNode = nodeKey
	t.RemoteTaskID = ""
	t.TmuxAlive = false
	t.FinishedAt = ""
	t.Error = detailedErr
	t.RetryCount++
	switch {
	case needsCooldown && !retryAfter.IsZero():
		remaining := retryAfter.Sub(now)
		t.RetryAfter = retryAfter.UTC().Format(time.RFC3339)
		if elapsed > 0 {
			t.WaitReason = fmt.Sprintf("%s，任务已运行 %s（未满 15 分钟），原进程占用 1 个 15 分钟冷却名额，保留当前设备并将在 %s（约 %s 后）原地自动重试（第 %d 次）",
				detailedErr, FormatDurationCN(int64(elapsed.Seconds())),
				retryAfter.Local().Format("15:04:05"), FormatDurationCN(int64(math.Ceil(remaining.Seconds()))), t.RetryCount)
		} else {
			t.WaitReason = fmt.Sprintf("%s，原进程占用 1 个 15 分钟冷却名额，保留当前设备并将在 %s（约 %s 后）原地自动重试（第 %d 次）",
				detailedErr,
				retryAfter.Local().Format("15:04:05"), FormatDurationCN(int64(math.Ceil(remaining.Seconds()))), t.RetryCount)
		}
	case isCooldownStage:
		t.RetryAfter = ""
		t.WaitReason = fmt.Sprintf("%s（已运行满 15 分钟），保留当前设备并立即原地自动重试（第 %d 次）", detailedErr, t.RetryCount)
	default:
		if retryAfter.IsZero() {
			retryAfter = now.Add(15 * time.Second)
		}
		t.RetryAfter = retryAfter.UTC().Format(time.RFC3339)
		t.WaitReason = fmt.Sprintf("%s，保留当前设备并将在 %s 后原地自动重试（第 %d 次）",
			detailedErr, FormatDurationCN(int64(math.Ceil(retryAfter.Sub(now).Seconds()))), t.RetryCount)
	}
	t.ProgressText = t.WaitReason
	t.UpdatedAt = nowISO
}

func pauseManagedTaskNonRetryable(t *ManagedTask, nowISO, detailedErr string) {
	t.State = StatePaused
	t.Stage = "failed"
	t.TmuxAlive = false
	t.RetryAfter = ""
	t.Error = detailedErr
	t.ProgressText = detailedErr
	t.WaitReason = fmt.Sprintf("遇到不可重试错误，已直接停止下发：%s", detailedErr)
	t.FinishedAt = nowISO
	t.UpdatedAt = nowISO
}

func pauseManagedTaskAfterRetries(t *ManagedTask, nowISO, detailedErr string, retriesUsed, maxRetries int) {
	t.State = StatePaused
	t.Stage = "failed"
	t.TmuxAlive = false
	t.RetryAfter = ""
	t.Error = detailedErr
	t.ProgressText = detailedErr
	t.WaitReason = fmt.Sprintf("连续重试 %d/%d 次后仍报错，已自动暂停下发：%s", retriesUsed, maxRetries, detailedErr)
	t.FinishedAt = nowISO
	t.UpdatedAt = nowISO
}

func resetManagedTaskForRequeue(t *ManagedTask, nowISO, waitReason string) {
	t.State = StatePending
	t.Priority = 0
	t.RetryAfter = ""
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
	t.EffectiveUploadMode = ""
	t.EffectiveUploadDest = ""
	t.EffectiveUploadSuffix = nil
	t.CompletedItems = 0
	t.FailedItems = 0
	t.CurrentItemIndex = 0
	t.CurrentItemName = ""
	if strings.EqualFold(strings.TrimSpace(t.InputSource), "dir") && len(t.Items) > 0 {
		for i := range t.Items {
			t.Items[i].Stage = "pending"
			t.Items[i].Progress = 0
			t.Items[i].Error = ""
			t.Items[i].Detail = ""
			t.Items[i].OutputPath = ""
			t.Items[i].RemotePath = ""
			t.Items[i].StartedAt = ""
			t.Items[i].FinishedAt = ""
		}
	} else {
		t.Items = nil
	}
	t.Resumable = false
	t.HasResumeCache = false
	t.Error = ""
	t.ExitCode = 0
	t.LogExcerpt = ""
	t.DispatchedAt = ""
	t.StartedAt = ""
	t.JasnaStartedAt = ""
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

func (s *Scheduler) reconcileActiveTasksWithNodes(nodesSnapshot []NodeScheduleCandidate, active []ManagedTask, colabWarmBeforeEval bool) bool {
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
	for ck := range liveNodes {
		delete(s.nodeOfflineStreak, ck)
		delete(s.nodeMissingSince, ck)
	}
	confirmStreak := s.missingConfirmStreak
	if confirmStreak <= 0 {
		confirmStreak = colabMissingConfirmStreak
	}
	confirmGrace := s.missingConfirmGrace
	if confirmGrace <= 0 {
		confirmGrace = colabMissingConfirmGrace
	}
	nowFn := s.nowFn
	s.mu.Unlock()
	if nowFn == nil {
		nowFn = time.Now
	}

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
	colabWarm := !hasNodeReg || colabWarmBeforeEval

	for _, ck := range assignedOrder {
		info := assignedByCanon[ck]
		_, exists := liveNodes[ck]
		if exists {
			// Existing node (even if temporarily offline) keeps its assigned task bound;
			// only deleted/expired/removed nodes return unfinished tasks to Waiting Queue.
			continue
		}
		isColab := isColabNodeKey(info.rawKey) || strings.EqualFold(strings.TrimSpace(info.provider), "colab")
		if hasNodeReg {
			if isColab {
				if !colabWarm || !s.mgr.nodeReg.CanTrustColabRemovalForNode(info.rawKey) {
					continue
				}
				if s.mgr != nil && s.mgr.IsStreamHealthy(info.rawKey) {
					s.mu.Lock()
					delete(s.nodeOfflineStreak, ck)
					delete(s.nodeMissingSince, ck)
					s.mu.Unlock()
					continue
				}
				localExists := s.mgr != nil && s.mgr.store != nil && s.mgr.requireOnlineSession(info.rawKey) == nil
				if localExists {
					now := nowFn()
					s.mu.Lock()
					if s.nodeOfflineStreak == nil {
						s.nodeOfflineStreak = make(map[string]int)
					}
					if s.nodeMissingSince == nil {
						s.nodeMissingSince = make(map[string]time.Time)
					}
					s.nodeOfflineStreak[ck]++
					streak := s.nodeOfflineStreak[ck]
					firstSeen, seen := s.nodeMissingSince[ck]
					if !seen || firstSeen.IsZero() {
						firstSeen = now
						s.nodeMissingSince[ck] = firstSeen
					}
					s.mu.Unlock()
					if streak < confirmStreak || now.Sub(firstSeen) < confirmGrace {
						continue
					}
				}
			}
			s.mgr.purgeSessionCaches(info.rawKey)
			if s.handleNodeOffline(info.rawKey, true, isColab) {
				changed = true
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
	if !confirmed {
		// Only device deletion/expiration/removal returns unfinished tasks to Waiting Queue;
		// temporary offline blips leave tasks bound to their device.
		return false
	}
	canonKey := canonicalSessionKey(nodeKey)
	if canonKey == "" {
		canonKey = nodeKey
	}

	s.mu.Lock()
	delete(s.seenOverview, nodeKey)
	delete(s.seenActivated, nodeKey)
	delete(s.lastExternalSig, nodeKey)
	delete(s.nodeOfflineStreak, canonKey)
	delete(s.nodeMissingSince, canonKey)
	if canonKey != nodeKey {
		delete(s.seenOverview, canonKey)
		delete(s.seenActivated, canonKey)
		delete(s.lastExternalSig, canonKey)
		delete(s.nodeOfflineStreak, nodeKey)
		delete(s.nodeMissingSince, nodeKey)
	}
	s.mu.Unlock()
	now := time.Now().UTC()
	var running []ManagedTask
	if s.poolStore != nil {
		running = s.poolStore.RunningTasksForNode(nodeKey)
	}
	var fallbackKeyID string
	if s.mgr != nil {
		if ks := s.mgr.GetKeyStore(); ks != nil {
			if bound := ks.KeyIDsForNode(nodeKey); len(bound) == 1 {
				fallbackKeyID = bound[0]
			}
		}
	}
	for _, mt := range running {
		if mt.State != StateRunning || strings.EqualFold(strings.TrimSpace(mt.Spec.Mode), "trial") {
			continue
		}
		stageKey := firstNonEmptyTrimmed(mt.Stage, mt.LastStage)
		if _, startT, _, needCD := computeJasnaLicenseCooldownUntil(stageKey, mt.JasnaStartedAt, mt.StartedAt, mt.DispatchedAt, now.Format(time.RFC3339), now); needCD {
			kid := firstNonEmptyTrimmed(mt.AssignedKeyID, fallbackKeyID)
			s.recordKeyNodeCooldownLease(kid, nodeKey, firstNonEmptyTrimmed(mt.RemoteTaskID, mt.ID), startT, "节点离线/回收")
		}
	}

	s.pruneExpiredNodeLicenseCooldown(nodeKey, now)
	if colabReclaimed || isColabNodeKey(nodeKey) {
		s.pruneExpiredKeyNodeCooldownForNode(nodeKey, now)
		if s.mgr != nil {
			s.mgr.CleanupReleasedColabKeyBindings(nodeKey)
		}
	}

	if s.poolStore == nil {
		return false
	}
	if len(running) == 0 {
		s.emitSnapshot(false)
		return false
	}
	if s.mgr != nil {
		s.mgr.purgeSessionCaches(nodeKey)
	}

	sort.SliceStable(running, func(i, j int) bool {
		oi := running[i].QueueOrder
		if oi <= 0 {
			oi = int(^uint(0) >> 1)
		}
		oj := running[j].QueueOrder
		if oj <= 0 {
			oj = int(^uint(0) >> 1)
		}
		if oi != oj {
			return oi < oj
		}
		if running[i].CreatedAt != running[j].CreatedAt {
			return running[i].CreatedAt < running[j].CreatedAt
		}
		return running[i].ID < running[j].ID
	})

	nowISO := time.Now().UTC().Format(time.RFC3339)
	changed := false
	for _, mt := range running {
		if mt.State != StateRunning && mt.State != StateDispatching {
			continue
		}

		shouldNotifyTerminal := false
		var requeueEventTitle string
		var requeueEventDetail string
		nodeLabel := strings.TrimSpace(mt.AssignedNodeName)
		if nodeLabel == "" {
			nodeLabel = mt.AssignedNode
		}
		if nodeLabel == "" {
			nodeLabel = nodeKey
		}

		nextOrder := s.poolStore.NextQueueOrder()
		updated, ok := s.poolStore.UpdateIfExists(mt.ID, func(t *ManagedTask) bool {
			if t.State != StateRunning && t.State != StateDispatching {
				return false
			}
			tCanon := canonicalSessionKey(t.AssignedNode)
			if tCanon != "" && tCanon != canonKey {
				return false
			}
			isColabTask := colabReclaimed || isColabNodeKey(nodeKey) || strings.EqualFold(strings.TrimSpace(t.AssignedProvider), "colab")
			attemptReason := "设备已被删除或移除"
			if isColabTask {
				attemptReason = "设备已到期或被回收移除"
			}
			finishLatestAttempt(t, "failed", attemptReason, nowISO)

			nodeLocal := taskUsesNodeLocalInput(*t)
			if !nodeLocal {
				adjustDispatchPolicyForReclaimedColab(t, canonKey)
				waitReason := fmt.Sprintf("原设备 %s 已被删除或到期移除，已自动回到等待队列等待新设备", nodeLabel)
				resetManagedTaskForRequeue(t, nowISO, waitReason)
				t.QueueOrder = nextOrder
				requeueEventTitle = fmt.Sprintf("设备已移除，未完成任务已回到队列 · %s", t.Title)
				requeueEventDetail = fmt.Sprintf("原节点 %s 已被删除或到期移除，未完成任务已自动返回等待队列。", nodeLabel)
				return true
			}

			errMsg := fmt.Sprintf("设备移除报错：原设备 %s 已被删除或到期移除，节点本地文件任务无法迁移至其他设备", nodeLabel)
			t.State = StateFailed
			t.Stage = "failed"
			t.TmuxAlive = false
			t.WaitReason = ""
			t.Error = errMsg
			t.ProgressText = errMsg
			t.FinishedAt = nowISO
			t.UpdatedAt = nowISO
			shouldNotifyTerminal = true
			return true
		})
		if ok {
			changed = true
			if requeueEventTitle != "" {
				s.recordPoolEvent(eventlog.LevelWarning, "jasna.requeued", requeueEventTitle, requeueEventDetail, nodeKey, mt.ID)
			}
			if shouldNotifyTerminal {
				s.notifyManagedTerminal(updated)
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
	isErrorPaused := t.State == StatePaused && strings.TrimSpace(t.Error) != ""
	if !isManagedTerminalState(t.State) && !isErrorPaused {
		return
	}
	dedupKey := fmt.Sprintf("%s|%s|%s|%d|%d|%d|%s", t.ID, canonicalSessionKey(t.AssignedNode), t.RemoteTaskID, t.ResumeCount, len(t.Attempts), t.RetryCount, t.State)
	s.mu.Lock()
	if s.notifiedTerminal == nil {
		s.notifiedTerminal = make(map[string]struct{})
	}
	if _, seen := s.notifiedTerminal[dedupKey]; seen {
		s.mu.Unlock()
		return
	}
	if len(s.notifiedTerminal) >= 4096 {
		s.notifiedTerminal = make(map[string]struct{})
	}
	s.notifiedTerminal[dedupKey] = struct{}{}
	s.mu.Unlock()

	label := t.Spec.ModelLabel
	if label == "" {
		label = ModelDisplayName(t.Spec.Model)
	}
	isTrial := strings.EqualFold(strings.TrimSpace(t.Spec.Mode), "trial")
	switch t.State {
	case StateSucceeded:
		remotePath := strings.TrimSpace(t.RemotePath)
		isLocalOnly := !isTrial && remotePath == ""
		var detail string
		if isTrial {
			if t.TotalItems > 0 {
				detail = fmt.Sprintf("节点: %s\n模式: 试用测速（不生成成品文件）\n完成部数: %d/%d", t.AssignedNodeName, t.CompletedItems, t.TotalItems)
			} else {
				detail = fmt.Sprintf("节点: %s\n模式: 试用测速（不生成成品文件）", t.AssignedNodeName)
			}
		} else if remotePath != "" {
			if t.TotalItems > 0 {
				detail = fmt.Sprintf("节点: %s\n完成部数: %d/%d\n上传目录: %s", t.AssignedNodeName, t.CompletedItems, t.TotalItems, remotePath)
			} else {
				detail = fmt.Sprintf("节点: %s\n上传目录: %s", t.AssignedNodeName, remotePath)
			}
		} else {
			if t.TotalItems > 0 {
				detail = fmt.Sprintf("节点: %s\n完成部数: %d/%d\n输出目录: %s\n上传目录: 仅保留本地（未上传云端）", t.AssignedNodeName, t.CompletedItems, t.TotalItems, t.OutputPath)
			} else {
				detail = fmt.Sprintf("节点: %s\n输出文件: %s\n上传目录: 仅保留本地（未上传云端）", t.AssignedNodeName, t.OutputPath)
			}
		}
		if t.DurationSec > 0 {
			detail += "\n总耗时: " + FormatDurationCN(t.DurationSec)
		}
		eventLevel := eventlog.LevelSuccess
		doneTitle := fmt.Sprintf("Jasna 视频修复完成 · %s (%s)", t.Title, label)
		if isTrial {
			doneTitle = fmt.Sprintf("Jasna 试用测速完成 · %s (%s)", t.Title, label)
		} else if isLocalOnly {
			eventLevel = eventlog.LevelWarning
			doneTitle = fmt.Sprintf("⚠️ [仅保留本地] Jasna 视频修复完成 · %s (%s)", t.Title, label)
		}
		s.recordPoolEvent(eventLevel, "jasna.done",
			doneTitle, detail, t.AssignedNode, t.ID)
		if s.mgr.notifier != nil {
			doneKind := "done"
			if isTrial {
				doneKind = "trial_done"
			} else if isLocalOnly {
				doneKind = "done_local_only"
			}
			doneSent := s.mgr.notifier.NotifyJasnaEvent(doneKind, t.AssignedNode, t.ID, label+" · "+t.Title, detail)
			if !isTrial && remotePath != "" && !doneSent {
				s.mgr.notifier.NotifyJasnaEvent("uploaded", t.AssignedNode, t.ID, label+" · "+t.Title, remotePath)
			}
		}
	case StateFailed, StatePaused:
		errDetail := t.Error
		if errDetail == "" {
			errDetail = fmt.Sprintf("执行阶段报错：进程异常退出 (退出码 %d)", t.ExitCode)
		}
		if t.AssignedNodeName != "" && !strings.Contains(errDetail, t.AssignedNodeName) {
			errDetail = fmt.Sprintf("节点 %s: %s", t.AssignedNodeName, errDetail)
		}
		if isErrorPaused {
			if t.RetryCount == 0 {
				errDetail += "（不可重试错误，已直接停止下发）"
			} else {
				errDetail += fmt.Sprintf("（连续重试 %d 次后仍失败，已自动暂停下发）", t.RetryCount)
			}
		}
		if t.DurationSec > 0 {
			errDetail += " (耗时 " + FormatDurationCN(t.DurationSec) + ")"
		}
		taskKind := "任务"
		if isTrial {
			taskKind = "试用测速"
		}
		eventTitle := fmt.Sprintf("Jasna %s失败 · %s (%s)", taskKind, t.Title, label)
		if isErrorPaused {
			if t.RetryCount == 0 {
				eventTitle = fmt.Sprintf("Jasna %s遇到不可重试错误已暂停 · %s (%s)", taskKind, t.Title, label)
			} else {
				eventTitle = fmt.Sprintf("Jasna %s重试失败已暂停 · %s (%s)", taskKind, t.Title, label)
			}
		}
		s.recordPoolEvent(eventlog.LevelError, "jasna.failed", eventTitle, errDetail, t.AssignedNode, t.ID)
		if s.mgr.notifier != nil {
			failKind := "failed"
			if isTrial {
				failKind = "trial_failed"
			}
			s.mgr.notifier.NotifyJasnaEvent(failKind, t.AssignedNode, t.ID, label+" · "+t.Title, errDetail)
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
	switch strings.ToLower(strings.TrimSpace(rt.Stage)) {
	case "succeeded", "failed", "cancelled":
		return false
	case "queued", "downloading", "downloading_weights", "activating", "scanning", "encoding", "denoising", "processing", "upscaling", "exporting", "uploading", "retrying":
		return true
	default:
		return rt.TmuxAlive
	}
}

func isRemoteTaskOccupyingComputeSlot(rt TaskStatus) bool {
	if !isRemoteTaskActive(rt) {
		return false
	}
	return !isTaskUploadOnly(rt)
}

func isManagedTaskUploadOnly(mt ManagedTask) bool {
	if mt.State != StateRunning {
		return false
	}
	stage := strings.ToLower(strings.TrimSpace(mt.Stage))
	if stage != "uploading" && !(stage == "retrying" && strings.EqualFold(strings.TrimSpace(mt.LastStage), "uploading")) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(mt.InputSource), "dir") && len(mt.Items) > 0 {
		for _, it := range mt.Items {
			switch strings.ToLower(strings.TrimSpace(it.Stage)) {
			case "pending", "downloading", "processing", "scanning", "encoding", "denoising", "upscaling", "exporting":
				return false
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(mt.InputSource), "batch") && len(mt.Items) > 1 {
		for i, it := range mt.Items {
			if i == mt.CurrentItemIndex {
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
		inputItem = &TaskInputItem{Source: "url", URL: rt.VideoURL, FileSizeBytes: rt.FileSizeBytes, MediaDurationSec: rt.MediaDurationSec, FrameCount: rt.FrameCount, FPS: rt.FPS, VideoWidth: rt.VideoWidth, VideoHeight: rt.VideoHeight, BitrateBps: rt.BitrateBps}
	case "rclone":
		inputItem = &TaskInputItem{Source: "rclone", RclonePath: rt.InputRclonePath, FileSizeBytes: rt.FileSizeBytes, MediaDurationSec: rt.MediaDurationSec, FrameCount: rt.FrameCount, FPS: rt.FPS, VideoWidth: rt.VideoWidth, VideoHeight: rt.VideoHeight, BitrateBps: rt.BitrateBps}
	case "batch":
		for i, p := range rt.InputPaths {
			inp := TaskInputItem{Source: "remote", Path: p}
			if i < len(rt.Items) {
				inp.FileSizeBytes = rt.Items[i].FileSizeBytes
				inp.MediaDurationSec = rt.Items[i].MediaDurationSec
				inp.FrameCount = rt.Items[i].FrameCount
				inp.FPS = rt.Items[i].FPS
				inp.VideoWidth = rt.Items[i].VideoWidth
				inp.VideoHeight = rt.Items[i].VideoHeight
				inp.BitrateBps = rt.Items[i].BitrateBps
			}
			inputItems = append(inputItems, inp)
		}
	case "dir":
	default:
		if strings.TrimSpace(rt.InputPath) != "" {
			inputItem = &TaskInputItem{Source: "remote", Path: rt.InputPath, FileSizeBytes: rt.FileSizeBytes, MediaDurationSec: rt.MediaDurationSec, FrameCount: rt.FrameCount, FPS: rt.FPS, VideoWidth: rt.VideoWidth, VideoHeight: rt.VideoHeight, BitrateBps: rt.BitrateBps}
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
	extUploadMode, extUploadDest := effectiveUploadFromTaskStatus(rt)
	var extUploadSuffix *string
	if extUploadMode != "none" {
		s := strings.TrimSpace(rt.UploadSuffix)
		extUploadSuffix = &s
	}

	mt := ManagedTask{
		ID:               externalNodeTaskID(node.NodeKey, rt.ID),
		Title:            deriveStandaloneTaskTitle(rt),
		InputSource:      srcType,
		InputItem:        inputItem,
		InputItems:       inputItems,
		InputDir:         rt.InputDir,
		FileSizeBytes:    rt.FileSizeBytes,
		MediaDurationSec: rt.MediaDurationSec,
		FrameCount:       rt.FrameCount,
		FPS:              rt.FPS,
		VideoWidth:       rt.VideoWidth,
		VideoHeight:      rt.VideoHeight,
		BitrateBps:       rt.BitrateBps,
		OutputMedia:      rt.OutputMedia,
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
		StageProgress:    rt.StageProgress,
		ProgressText:     progressText,
		NeedsConfirm:     rt.NeedsConfirm,
		ConfirmPrompt:    rt.ConfirmPrompt,
		TmuxAlive:           rt.TmuxAlive,
		OutputPath:          outPath,
		RemotePath:          rt.RemotePath,
		EffectiveUploadMode:   extUploadMode,
		EffectiveUploadDest:   extUploadDest,
		EffectiveUploadSuffix: extUploadSuffix,
		TotalItems:          rt.TotalItems,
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
		JasnaStartedAt:   rt.JasnaStartedAt,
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
		mt.StageProgress = 100
	}
	enrichManagedTaskTiming(&mt, time.Now())
	return mt
}

func buildExternalSlotManagedTask(node NodeScheduleCandidate, tag, title, remoteTaskID string) ManagedTask {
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

		if ov.Env.ActiveSlots > activeAccounted {
			extra := ov.Env.ActiveSlots - activeAccounted
			for i := 1; i <= extra; i++ {
				tag := fmt.Sprintf("slot_%d", i)
				title := "节点外部修复进程"
				if extra > 1 {
					title = fmt.Sprintf("节点外部修复进程 #%d", i)
				}
				ext := buildExternalSlotManagedTask(node, tag, title, "")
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
	if s.reconcileCachedActiveRemoteTasks(nodesList) {
		if s.poolStore != nil {
			poolTasks = s.poolStore.List()
		}
		nodesList = s.EvaluateNodes(ctx)
	}
	extTasks := s.collectExternalTasks(nodesList, poolTasks)

	tasks := make([]ManagedTask, 0, len(poolTasks)+len(extTasks))
	tasks = append(tasks, poolTasks...)
	tasks = append(tasks, extTasks...)
	for i := range tasks {
		s.enrichManagedTaskUploadTarget(&tasks[i])
	}
	sortManagedTasksForList(tasks)
	sortNodeCandidatesForOverview(nodesList, tasks)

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

// EvaluateNodesForOverview returns live node candidates sorted identically to BuildSnapshot's overview list.
func (s *Scheduler) EvaluateNodesForOverview(ctx context.Context) []NodeScheduleCandidate {
	var poolTasks []ManagedTask
	if s.poolStore != nil {
		poolTasks = s.poolStore.List()
	}
	nodesList := s.EvaluateNodes(ctx)
	extTasks := s.collectExternalTasks(nodesList, poolTasks)

	tasks := make([]ManagedTask, 0, len(poolTasks)+len(extTasks))
	tasks = append(tasks, poolTasks...)
	tasks = append(tasks, extTasks...)
	sortNodeCandidatesForOverview(nodesList, tasks)
	return nodesList
}

func nodeOverviewRunningCount(n NodeScheduleCandidate, runningByNode map[string]int) int {
	cnt := n.RunningTaskCount
	if n.ActiveSlots > cnt {
		cnt = n.ActiveSlots
	}
	if n.NodeKey != "" && runningByNode[n.NodeKey] > cnt {
		cnt = runningByNode[n.NodeKey]
	}
	return cnt
}

func nodeOverviewSortRank(n NodeScheduleCandidate, runningCount int) int {
	if !n.Online {
		return 7
	}
	isDeploying := n.DeployBusy || n.DeployStage == "queued" || n.DeployStage == "deploying"
	if isDeploying || !n.OverviewReady {
		return 5
	}
	if !n.JasnaInstalled {
		return 6
	}
	if n.DispatchDisabled {
		return 3
	}
	if !n.Activated {
		return 4
	}
	if !n.EligibleForRun {
		return 3
	}
	if runningCount > 0 {
		return 0
	}
	if n.FreeSlots > 0 {
		return 1
	}
	return 2
}

func clampPercentInt(v float64) int {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return int(math.Round(v))
}

func isNodeOverviewDeploying(n NodeScheduleCandidate) bool {
	return n.DeployBusy || n.DeployStage == "queued" || n.DeployStage == "deploying"
}

func nodeOverviewRank3SubRank(n NodeScheduleCandidate) int {
	if n.ColabDispatchBlocked && !n.DispatchDisabled && strings.TrimSpace(n.LicenseCooldownUntil) == "" {
		return 0
	}
	if n.DispatchDisabled {
		return 1
	}
	return 2
}

func nodeColabRemainingHours(n NodeScheduleCandidate) (float64, bool) {
	if n.ColabRemainingHours == nil {
		return 0, false
	}
	v := *n.ColabRemainingHours
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func compareNodeNameNatural(a, b string) int {
	sa := strings.ToLower(strings.TrimSpace(a))
	sb := strings.ToLower(strings.TrimSpace(b))
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	ia, ib := 0, 0
	for ia < len(sa) && ib < len(sb) {
		if isDigit(sa[ia]) && isDigit(sb[ib]) {
			ja := ia
			for ja < len(sa) && isDigit(sa[ja]) {
				ja++
			}
			jb := ib
			for jb < len(sb) && isDigit(sb[jb]) {
				jb++
			}
			ta := strings.TrimLeft(sa[ia:ja], "0")
			tb := strings.TrimLeft(sb[ib:jb], "0")
			if len(ta) != len(tb) {
				if len(ta) < len(tb) {
					return -1
				}
				return 1
			}
			if ta != tb {
				if ta < tb {
					return -1
				}
				return 1
			}
			if (ja - ia) != (jb - ib) {
				if (ja - ia) < (jb - ib) {
					return -1
				}
				return 1
			}
			ia, ib = ja, jb
			continue
		}
		if sa[ia] != sb[ib] {
			if sa[ia] < sb[ib] {
				return -1
			}
			return 1
		}
		ia++
		ib++
	}
	if ia == len(sa) && ib == len(sb) {
		return 0
	}
	if ia == len(sa) {
		return -1
	}
	return 1
}

func sortNodeCandidatesForOverview(nodesList []NodeScheduleCandidate, tasks []ManagedTask) {
	if len(nodesList) <= 1 {
		return
	}
	runningByNode := make(map[string]int)
	maxProgressByNode := make(map[string]int)
	for _, t := range tasks {
		if (t.State == StateRunning || t.State == StateDispatching) && t.Stage != "waiting" && t.AssignedNode != "" && !isManagedTaskUploadOnly(t) {
			runningByNode[t.AssignedNode]++
			pct := clampPercentInt(t.Progress)
			if prev, exists := maxProgressByNode[t.AssignedNode]; !exists || pct > prev {
				maxProgressByNode[t.AssignedNode] = pct
			}
		}
	}
	maxProgressForNode := func(nodeKey string) int {
		if nodeKey == "" {
			return -1
		}
		if pct, ok := maxProgressByNode[nodeKey]; ok {
			return pct
		}
		return -1
	}
	sort.SliceStable(nodesList, func(i, j int) bool {
		a, b := nodesList[i], nodesList[j]
		raCount := nodeOverviewRunningCount(a, runningByNode)
		rbCount := nodeOverviewRunningCount(b, runningByNode)
		ra := nodeOverviewSortRank(a, raCount)
		rb := nodeOverviewSortRank(b, rbCount)
		if ra != rb {
			return ra < rb
		}
		if ra == 3 {
			subA := nodeOverviewRank3SubRank(a)
			subB := nodeOverviewRank3SubRank(b)
			if subA != subB {
				return subA < subB
			}
		}
		if ra == 5 {
			depA := isNodeOverviewDeploying(a)
			depB := isNodeOverviewDeploying(b)
			if depA != depB {
				return depA
			}
			if depA {
				dpA := clampPercentInt(a.DeployProgress)
				dpB := clampPercentInt(b.DeployProgress)
				if dpA != dpB {
					return dpA > dpB
				}
			}
		}
		if ra == 0 || ra == 3 {
			pa := maxProgressForNode(a.NodeKey)
			pb := maxProgressForNode(b.NodeKey)
			if pa != pb {
				return pa > pb
			}
		}
		aRem, aHasColab := nodeColabRemainingHours(a)
		bRem, bHasColab := nodeColabRemainingHours(b)
		if aHasColab != bHasColab {
			return aHasColab
		}
		if aHasColab && aRem != bRem {
			return aRem < bRem
		}
		if (ra == 0 || ra == 3) && raCount != rbCount {
			return raCount > rbCount
		}
		if ra == 1 && a.FreeSlots != b.FreeSlots {
			return a.FreeSlots > b.FreeSlots
		}
		if cmp := compareNodeNameNatural(a.Name, b.Name); cmp != 0 {
			return cmp < 0
		}
		return a.NodeKey < b.NodeKey
	})
}

func buildSubmitTaskRequestFromManaged(task ManagedTask) SubmitTaskRequest {
	ltxFast := task.Spec.LTXFast
	ltxLarge := task.Spec.LTXLargeCanvas
	autoUpload := task.Spec.AutoUpload
	cleanup := task.Spec.CleanupStagedInput
	encSettings := task.Spec.EncoderSettings
	uploadSuffix := task.Spec.UploadSuffix

	gpuIdx := normalizeGPUIndexKey(task.AssignedGPU)
	if gpuIdx == "" && task.Dispatch.Mode == DispatchModePinned {
		gpuIdx = normalizeGPUIndexKey(task.Dispatch.TargetGPU)
	}
	if gpuIdx == "" {
		gpuIdx = normalizeGPUIndexKey(task.Spec.GPUIndex)
	}

	uploadMode := strings.ToLower(strings.TrimSpace(task.Spec.UploadMode))
	if uploadMode == "drive_mount" {
		uploadMode = ""
	}

	keyID := strings.TrimSpace(task.AssignedKeyID)
	if keyID == "" {
		keyID = strings.TrimSpace(task.Dispatch.TargetKeyID)
	}
	keyName := strings.TrimSpace(task.AssignedKeyName)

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
		KeyID:              keyID,
		KeyName:            keyName,
		CleanupStagedInput: &cleanup,
		ForceStart:         true,
	}

	if task.InputSource == "batch" {
		if len(task.InputItems) > 0 {
			manifestItems := make([]TaskInputManifestItem, 0, len(task.InputItems))
			for _, it := range task.InputItems {
				manifestItems = append(manifestItems, TaskInputManifestItem{
					Source:     it.Source,
					URL:        it.URL,
					FileName:   it.FileName,
					RclonePath: it.RclonePath,
					Path:       it.Path,
				})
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

func (s *Scheduler) collectActiveTasksForDedupe() []ManagedTask {
	var active []ManagedTask
	if s.poolStore != nil {
		for _, t := range s.poolStore.List() {
			if isManagedTaskActiveForDedupe(t.State) {
				active = append(active, t)
			}
		}
	}
	s.mu.Lock()
	for _, t := range s.externalTasks {
		if isManagedTaskActiveForDedupe(t.State) {
			active = append(active, cloneManagedTask(t))
		}
	}
	s.mu.Unlock()
	return active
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
	upscale := strings.ToLower(strings.TrimSpace(req.Upscale))
	if upscale == "" {
		upscale = strings.ToLower(strings.TrimSpace(baseCfg.Upscale))
	}
	if upscale == "" {
		upscale = "none"
	}
	upscaleH := 0
	if upscale != "none" {
		upscaleH = req.UpscaleHeight
		if upscaleH == 0 {
			upscaleH = baseCfg.UpscaleHeight
		}
		if upscaleH == 0 {
			upscaleH = 1080
		}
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
	if dispatch.MaxRetries > defaultAutoErrorMaxRetries {
		dispatch.MaxRetries = defaultAutoErrorMaxRetries
	}
	if dispatch.MaxRetries == 0 && dispatch.AllowAutoReassign && dispatch.Mode != DispatchModePinned {
		dispatch.MaxRetries = defaultAutoErrorMaxRetries
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	var toCreate []ManagedTask
	var created []ManagedTask
	var skippedItems []SkippedDuplicateItem
	batchID := ""

	s.publishMu.Lock()
	var skipDir bool
	skippedItems, skipDir = filterDuplicatePublishRequest(&req, s.collectActiveTasksForDedupe())

	if req.InputSource == "dir" {
		if !skipDir {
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
		}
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
	} else if len(req.Inputs) > 0 {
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

	if len(toCreate) > 0 {
		created = s.poolStore.AddBatch(toCreate)
	}
	s.publishMu.Unlock()

	if len(created) == 0 {
		if len(skippedItems) > 0 {
			s.recordPoolEvent(eventlog.LevelInfo, "jasna.pool_publish_skipped",
				fmt.Sprintf("已自动忽略 %d 个重复任务", len(skippedItems)),
				fmt.Sprintf("来源: %s | 调度策略: %s", req.InputSource, dispatch.Mode),
				dispatch.TargetNode, "")
		}
		return &PublishTasksResponse{
			Tasks:             []ManagedTask{},
			SkippedDuplicates: len(skippedItems),
			SkippedItems:      skippedItems,
			Snapshot:          s.BuildSnapshot(ctx),
		}, nil
	}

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
			if spec.Upscale != "" && spec.Upscale != "none" && spec.UpscaleHeight > 0 {
				c.Jasna.UpscaleHeight = spec.UpscaleHeight
			}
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

	eventTitle := fmt.Sprintf("已发布 %d 个任务到本地调度池", len(created))
	if len(skippedItems) > 0 {
		eventTitle = fmt.Sprintf("已发布 %d 个任务到本地调度池（自动忽略 %d 个重复）", len(created), len(skippedItems))
	}
	s.recordPoolEvent(eventlog.LevelInfo, "jasna.pool_published",
		eventTitle,
		fmt.Sprintf("模式: %s | 调度策略: %s | 来源: %s", spec.Mode, dispatch.Mode, req.InputSource),
		dispatch.TargetNode, batchID)

	// Trigger immediate synchronous evaluation once, then async nudge & media probing.
	s.runDispatchCycle()
	s.emitSnapshot(true)
	s.probeMediaForManagedTasksAsync(created)

	// Re-read created items with post-dispatch state
	refreshedCreated := make([]ManagedTask, 0, len(created))
	for _, c := range created {
		if latest, ok := s.poolStore.Get(c.ID); ok {
			s.enrichManagedTaskUploadTarget(&latest)
			refreshedCreated = append(refreshedCreated, latest)
		} else {
			s.enrichManagedTaskUploadTarget(&c)
			refreshedCreated = append(refreshedCreated, c)
		}
	}

	return &PublishTasksResponse{
		Tasks:             refreshedCreated,
		BatchID:           batchID,
		SkippedDuplicates: len(skippedItems),
		SkippedItems:      skippedItems,
		Snapshot:          s.BuildSnapshot(ctx),
	}, nil
}

// UpdateTask updates mutable scheduling/spec fields on a non-running ManagedTask.
func (s *Scheduler) UpdateTask(ctx context.Context, id string, req UpdateManagedTaskRequest) (*ManagedTask, error) {
	nowISO := time.Now().UTC().Format(time.RFC3339)
	updated, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if t.State == StateRunning || t.State == StateDispatching {
			return errors.New("运行中或正在派发的任务不支持直接修改配置，请先取消后再编辑重派")
		}
		prevSpec := t.Spec
		prevDispatch := t.Dispatch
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
			sp.Mode = normalizeTaskMode(sp.Mode)
			if sp.Mode != "run" && sp.Mode != "trial" {
				return errors.New("运行模式仅支持 run（正式修复）或 trial（测速试用）")
			}
			sp.Model = strings.TrimSpace(sp.Model)
			if sp.Model == "" {
				sp.Model = strings.TrimSpace(prevSpec.Model)
			}
			if sp.Model == "" {
				sp.Model = "ltx-undistilled"
			}
			switch sp.Model {
			case "ltx", "ltx-basic", "ltx-4step", "ltx-8step", "ltx-undistilled", "basicvsrpp":
			default:
				return fmt.Errorf("不支持的处理模型 %q", sp.Model)
			}
			if sp.Mode == "trial" {
				if !strings.HasPrefix(sp.Model, "ltx") {
					return errors.New("试用测速模式 (trial) 仅支持 LTX 系列模型")
				}
				if t.InputSource == "batch" || t.InputSource == "dir" {
					return errors.New("试用测速模式 (trial) 仅支持单个视频，不支持多视频队列或目录批处理")
				}
			}
			sp.ModelLabel = ModelDisplayName(sp.Model)

			if strings.EqualFold(strings.TrimSpace(sp.UploadMode), "drive_mount") {
				return errors.New("发布任务不支持 Google Drive 挂载拷贝，请由执行节点独立配置")
			}
			sp.UploadMode = strings.ToLower(strings.TrimSpace(sp.UploadMode))
			if sp.Mode == "trial" {
				sp.AutoUpload = false
				sp.UploadMode = "none"
			} else if !sp.AutoUpload {
				sp.UploadMode = "none"
			} else if sp.UploadMode != "" && sp.UploadMode != "none" && sp.UploadMode != "local_dir" && sp.UploadMode != "rclone" {
				return errors.New("输出方式仅支持 none、local_dir 或 rclone")
			}

			outFmt := strings.ToLower(strings.TrimSpace(sp.OutputFormat))
			if outFmt == "" {
				outFmt = strings.ToLower(strings.TrimSpace(prevSpec.OutputFormat))
			}
			if outFmt == "" {
				outFmt = "mp4"
			}
			if outFmt != "mp4" && outFmt != "mkv" {
				return errors.New("输出文件后缀仅支持 mp4 或 mkv")
			}
			sp.OutputFormat = outFmt
			if strings.TrimSpace(sp.OutputPattern) == "" {
				sp.OutputPattern = DefaultOutputPattern(sp.Mode)
			}

			upscaleNorm := strings.ToLower(strings.TrimSpace(sp.Upscale))
			if upscaleNorm == "" {
				upscaleNorm = "none"
			}
			switch upscaleNorm {
			case "none", "span", "realplksr", "rtx-super-res":
			default:
				return errors.New("超分算法仅支持 none、span、realplksr 或 rtx-super-res")
			}
			sp.Upscale = upscaleNorm
			if upscaleNorm == "none" {
				sp.UpscaleHeight = 0
			} else {
				if sp.UpscaleHeight == 0 {
					sp.UpscaleHeight = 1080
				}
				if sp.UpscaleHeight != 1080 && sp.UpscaleHeight != 1440 && sp.UpscaleHeight != 2160 {
					return errors.New("超分目标高度仅支持 1080、1440 或 2160")
				}
			}

			sp.OutputPath = ""
			sp.OutputDir = ""
			sp.LocalCopyDir = ""
			sp.DriveDest = ""
			if req.Dispatch != nil {
				sp.GPUIndex = t.Dispatch.TargetGPU
			}
			t.Spec = sp

			if taskExecutionSpecChanged(prevSpec, sp) {
				t.RemoteTaskID = ""
				t.Resumable = false
				t.HasResumeCache = false
				t.ResumeCount = 0
				t.Stage = ""
				t.LastStage = ""
				t.Stages = nil
				t.Progress = 0
				t.ProgressText = ""
				t.OutputPath = ""
				t.RemotePath = ""
				t.EffectiveUploadMode = ""
				t.EffectiveUploadDest = ""
				t.EffectiveUploadSuffix = nil
				if t.State == StatePending || t.State == StatePaused {
					t.AssignedNode = ""
					t.AssignedNodeName = ""
					t.AssignedProvider = ""
					t.AssignedGPU = ""
				}
			}
		}
		uploadOrDispatchChanged := prevSpec.AutoUpload != t.Spec.AutoUpload ||
			strings.TrimSpace(prevSpec.UploadMode) != strings.TrimSpace(t.Spec.UploadMode) ||
			strings.TrimSpace(prevSpec.UploadSuffix) != strings.TrimSpace(t.Spec.UploadSuffix) ||
			prevDispatch.Mode != t.Dispatch.Mode ||
			strings.TrimSpace(prevDispatch.TargetNode) != strings.TrimSpace(t.Dispatch.TargetNode)
		if t.State == StatePending || t.State == StatePaused || uploadOrDispatchChanged {
			t.EffectiveUploadMode = ""
			t.EffectiveUploadDest = ""
			t.EffectiveUploadSuffix = nil
		}
		t.UpdatedAt = nowISO
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.enrichManagedTaskUploadTarget(&updated)
	s.emitSnapshot(true)
	if updated.State == StatePending {
		s.Nudge()
	}
	return &updated, nil
}

func effectiveUploadFromTaskStatus(rt TaskStatus) (string, string) {
	if strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
		return "none", ""
	}
	mode := strings.ToLower(strings.TrimSpace(rt.UploadMode))
	if !rt.AutoUpload || mode == "" || mode == "none" {
		return "none", ""
	}
	switch mode {
	case "local_dir":
		return "local_dir", strings.TrimSpace(rt.LocalCopyDir)
	case "rclone", "drive_mount":
		return mode, strings.TrimSpace(rt.DriveDest)
	default:
		return "none", ""
	}
}

func equalStringPtr(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func applyEffectiveUploadFromTaskStatus(t *ManagedTask, rt TaskStatus) {
	if t == nil {
		return
	}
	mode, dest := effectiveUploadFromTaskStatus(rt)
	t.EffectiveUploadMode = mode
	t.EffectiveUploadDest = dest
	if mode != "none" {
		suf := strings.TrimSpace(rt.UploadSuffix)
		t.EffectiveUploadSuffix = &suf
	} else {
		t.EffectiveUploadSuffix = nil
	}
}

func (s *Scheduler) enrichManagedTaskUploadTarget(t *ManagedTask) {
	if t == nil {
		return
	}
	if strings.EqualFold(strings.TrimSpace(t.Spec.Mode), "trial") {
		t.EffectiveUploadMode = "none"
		t.EffectiveUploadDest = ""
		t.EffectiveUploadSuffix = nil
		return
	}
	specMode := strings.ToLower(strings.TrimSpace(t.Spec.UploadMode))
	if !t.Spec.AutoUpload || specMode == "none" {
		t.EffectiveUploadMode = "none"
		t.EffectiveUploadDest = ""
		t.EffectiveUploadSuffix = nil
		return
	}
	if strings.TrimSpace(t.AssignedNode) != "" && strings.TrimSpace(t.EffectiveUploadMode) != "" && strings.TrimSpace(t.EffectiveUploadDest) != "" {
		if t.EffectiveUploadSuffix == nil {
			suf := strings.TrimSpace(t.Spec.UploadSuffix)
			t.EffectiveUploadSuffix = &suf
		}
		return
	}

	targetNode := strings.TrimSpace(t.AssignedNode)
	if targetNode == "" && t.Dispatch.Mode == DispatchModePinned {
		targetNode = strings.TrimSpace(t.Dispatch.TargetNode)
	}
	if targetNode == "" && specMode == "" {
		t.EffectiveUploadMode = ""
		t.EffectiveUploadDest = ""
		if suf := strings.TrimSpace(t.Spec.UploadSuffix); suf != "" {
			t.EffectiveUploadSuffix = &suf
		} else {
			t.EffectiveUploadSuffix = nil
		}
		return
	}

	var cfg config.JasnaConfig
	if s != nil && s.mgr != nil {
		if targetNode != "" {
			cfg = s.mgr.sessionJasnaConfig(targetNode)
		} else if s.mgr.store != nil {
			cfg = s.mgr.store.Get().Jasna
		}
	}

	cfg.AutoUpload = t.Spec.AutoUpload
	if specMode != "" {
		cfg.UploadMode = specMode
	}
	if dd := strings.TrimSpace(t.Spec.DriveDest); dd != "" {
		if strings.EqualFold(strings.TrimSpace(cfg.UploadMode), "drive_mount") {
			cfg.DriveMountDir = dd
		} else {
			cfg.DriveDest = dd
		}
	}
	if ld := strings.TrimSpace(t.Spec.LocalCopyDir); ld != "" {
		cfg.LocalCopyDir = ld
	}

	eff := resolveEffectiveSessionUpload(targetNode, cfg)
	t.EffectiveUploadMode = eff.UploadMode
	switch eff.UploadMode {
	case "local_dir":
		t.EffectiveUploadDest = eff.LocalCopyDir
	case "rclone", "drive_mount":
		t.EffectiveUploadDest = eff.DriveDest
	default:
		t.EffectiveUploadDest = ""
	}
	if eff.UploadMode != "none" {
		suf := strings.TrimSpace(eff.UploadSuffix)
		if t.Spec.UploadSuffix != "" {
			suf = strings.TrimSpace(t.Spec.UploadSuffix)
		}
		t.EffectiveUploadSuffix = &suf
	} else {
		t.EffectiveUploadSuffix = nil
	}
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
	nextOrder := s.poolStore.NextQueueOrder()
	updated, err := s.poolStore.Update(id, func(t *ManagedTask) error {
		if t.State != StatePaused {
			return errors.New("仅支持恢复已暂停的任务")
		}
		if t.RetryCount > 0 || strings.TrimSpace(t.Error) != "" || t.Stage == "failed" {
			t.RetryCount = 0
			resetManagedTaskForRequeue(t, nowISO, "已手动恢复排队，等待调度器分配...")
			t.QueueOrder = nextOrder
		} else {
			t.State = StatePending
			t.RetryAfter = ""
			t.WaitReason = "恢复排队，等待调度器分配..."
			t.UpdatedAt = nowISO
		}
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
// When manually targeting a node, allows concurrent execution up to the node hard limit (max 3),
// while automatic selection strictly obeys per-GPU limits (1 per single-GPU node).
func (s *Scheduler) DispatchNow(ctx context.Context, id string, req DispatchNowRequest) (*ManagedTask, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cur, ok := s.poolStore.Get(id)
	if !ok {
		return nil, fmt.Errorf("未找到任务 %q", id)
	}

	explicitTargetNode := strings.TrimSpace(req.TargetNode)
	targetGPU := strings.TrimSpace(req.TargetGPU)
	if targetGPU != "" {
		norm, err := config.NormalizeGPUIndex(targetGPU)
		if err != nil {
			return nil, err
		}
		targetGPU = norm
	}

	manualNode := explicitTargetNode
	if manualNode == "" && cur.Dispatch.Mode == DispatchModePinned && strings.TrimSpace(cur.Dispatch.TargetNode) != "" {
		manualNode = strings.TrimSpace(cur.Dispatch.TargetNode)
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)

	if manualNode == "" {
		_, err := s.poolStore.Update(id, func(t *ManagedTask) error {
			if t.State != StatePending && t.State != StatePaused {
				return errors.New("仅支持对排队中或已暂停的任务触发立即调度")
			}
			if t.State == StatePaused && (t.RetryCount > 0 || strings.TrimSpace(t.Error) != "" || t.Stage == "failed") {
				t.RetryCount = 0
				resetManagedTaskForRequeue(t, nowISO, "已触发立即调度...")
			} else {
				t.State = StatePending
				t.RetryAfter = ""
				t.WaitReason = "已触发立即调度..."
			}
			t.Priority = max(t.Priority, 10)
			t.UpdatedAt = nowISO
			return nil
		})
		if err != nil {
			return nil, err
		}

		s.runDispatchCycle()
		s.emitSnapshot(true)
		latest, _ := s.poolStore.Get(id)
		return &latest, nil
	}

	var (
		launchNodeKey  string
		launchNodeName string
		launchProvider string
		launchKeyID    string
		updatedTask    ManagedTask
	)
	err := func() error {
		s.dispatchMu.Lock()
		defer s.dispatchMu.Unlock()

		latest, exists := s.poolStore.Get(id)
		if !exists {
			return fmt.Errorf("未找到任务 %q", id)
		}
		if latest.State != StatePending && latest.State != StatePaused {
			return errors.New("仅支持对排队中或已暂停的任务触发立即调度")
		}
		if explicitTargetNode != "" && taskUsesNodeLocalInput(latest) {
			origNode := strings.TrimSpace(latest.Dispatch.TargetNode)
			if origNode == "" {
				origNode = strings.TrimSpace(latest.AssignedNode)
			}
			if origNode != "" && inFlightKey(explicitTargetNode) != inFlightKey(origNode) {
				return errors.New("节点本地文件/目录任务不可派发至其他节点")
			}
		}

		nodesSnapshot := s.EvaluateNodes(ctx)
		wantNodeKey := inFlightKey(manualNode)
		var cand *NodeScheduleCandidate
		for i := range nodesSnapshot {
			if inFlightKey(nodesSnapshot[i].NodeKey) == wantNodeKey {
				c := nodesSnapshot[i]
				cand = &c
				break
			}
		}
		if cand == nil {
			return fmt.Errorf("指定的节点 %q 当前未在线或不存在", manualNode)
		}

		effectiveTargetGPU := targetGPU
		if effectiveTargetGPU == "" && explicitTargetNode == "" {
			effectiveTargetGPU = normalizeGPUIndexKey(latest.Dispatch.TargetGPU)
		}

		candTask := cloneManagedTask(latest)
		candTask.Dispatch.Mode = DispatchModePinned
		candTask.Dispatch.TargetNode = cand.NodeKey
		candTask.Dispatch.TargetGPU = effectiveTargetGPU
		candTask.Spec.GPUIndex = effectiveTargetGPU

		if eligible, reason := checkNodeEligibleForTaskWithForce(*cand, candTask, s.mgr.sessionJasnaConfig(cand.NodeKey), true); !eligible {
			return fmt.Errorf("无法派发到节点 %s：%s", cand.Name, reason)
		}

		nowTime := time.Now()
		keyUsage := s.buildCurrentGlobalKeyUsage(nowTime)
		chosenKeyID, chosenKeyName, keyOK, keyRsn := s.pickBestKeyForNode(*cand, candTask, keyUsage, nowTime)
		if !keyOK {
			return fmt.Errorf("无法派发到节点 %s：%s", cand.Name, keyRsn)
		}

		busyMap := make(map[string]int, len(cand.BusyGPUs))
		for _, g := range cand.BusyGPUs {
			if ng := normalizeGPUIndexKey(g); ng != "" {
				busyMap[ng]++
			}
		}
		pickedGPU, gpuOK := pickFreeGPUForNode(*cand, busyMap, effectiveTargetGPU, true)
		if !gpuOK {
			if effectiveTargetGPU != "" {
				return fmt.Errorf("无法派发到节点 %s：指定的 GPU #%s 不可用", cand.Name, effectiveTargetGPU)
			}
			return fmt.Errorf("无法派发到节点 %s：暂无可用 GPU", cand.Name)
		}

		flightKey := inFlightKey(cand.NodeKey)
		s.mu.Lock()
		s.inFlight[flightKey]++
		if candTask.Spec.Mode != "trial" && chosenKeyID != "" {
			s.inFlightByKey[chosenKeyID]++
			s.inFlightByKeyNode[chosenKeyID+"|"+flightKey]++
		}
		s.mu.Unlock()

		mutated, updateErr := s.poolStore.Update(id, func(t *ManagedTask) error {
			if t.State != StatePending && t.State != StatePaused {
				return errors.New("仅支持对排队中或已暂停的任务触发立即调度")
			}
			if t.State == StatePaused && (t.RetryCount > 0 || strings.TrimSpace(t.Error) != "" || t.Stage == "failed") {
				t.RetryCount = 0
				resetManagedTaskForRequeue(t, nowISO, "")
			}
			if explicitTargetNode != "" {
				t.Dispatch.Mode = DispatchModePinned
				t.Dispatch.TargetNode = cand.NodeKey
				t.Dispatch.TargetGPU = targetGPU
				t.Spec.GPUIndex = targetGPU
			}
			t.State = StateDispatching
			t.WaitReason = ""
			t.RetryAfter = ""
			t.AssignedNode = cand.NodeKey
			t.AssignedNodeName = cand.Name
			t.AssignedProvider = cand.Provider
			t.AssignedGPU = pickedGPU
			if t.Spec.Mode != "trial" {
				t.AssignedKeyID = chosenKeyID
				t.AssignedKeyName = chosenKeyName
			}
			t.Stage = "queued"
			t.Progress = 0
			t.ProgressText = "正在手动派发到节点 " + cand.Name + "..."
			t.Error = ""
			t.DispatchedAt = nowISO
			t.UpdatedAt = nowISO
			return nil
		})
		if updateErr != nil {
			s.mu.Lock()
			if s.inFlight[flightKey] > 0 {
				s.inFlight[flightKey]--
			}
			if candTask.Spec.Mode != "trial" && chosenKeyID != "" {
				if s.inFlightByKey[chosenKeyID] > 0 {
					s.inFlightByKey[chosenKeyID]--
				}
				if s.inFlightByKeyNode[chosenKeyID+"|"+flightKey] > 0 {
					s.inFlightByKeyNode[chosenKeyID+"|"+flightKey]--
				}
			}
			s.mu.Unlock()
			return updateErr
		}

		updatedTask = mutated
		launchNodeKey = cand.NodeKey
		launchNodeName = cand.Name
		launchProvider = cand.Provider
		launchKeyID = chosenKeyID
		return nil
	}()
	if err != nil {
		return nil, err
	}

	s.emitSnapshot(true)
	if s.mgr != nil && launchKeyID != "" {
		s.mgr.EmitKeysSnapshot()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.executeDispatch(id, launchNodeKey, launchNodeName, launchProvider, launchKeyID)
	}()

	return &updatedTask, nil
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
		if s.mgr != nil {
			s.mgr.SyncTaskLogAsync("", ext.AssignedNode, ext.RemoteTaskID)
		}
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
	if s.mgr != nil && cur.AssignedNode != "" && cur.RemoteTaskID != "" {
		s.mgr.SyncTaskLogAsync(updated.ID, cur.AssignedNode, cur.RemoteTaskID)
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
			return nil, errors.New("节点独立任务仅支持原节点恢复编码，如需跨节点重跑请点击「复用配置」重新发布")
		}
		if ext.AssignedNode == "" || ext.RemoteTaskID == "" {
			return nil, errors.New("该节点独立任务缺少远端任务记录，无法原节点恢复编码")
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
		if s.mgr != nil {
			s.mgr.ClearSyncedTaskLog("", ext.AssignedNode, ext.RemoteTaskID)
		}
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
		if s.mgr != nil {
			s.mgr.ClearSyncedTaskLog(id, cur.AssignedNode, cur.RemoteTaskID)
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
		t.RetryCount = 0
		t.RetryAfter = ""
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
		t.LogExcerpt = ""
		t.FinishedAt = ""
		t.DispatchedAt = ""
		t.StartedAt = ""
		t.JasnaStartedAt = ""
		t.DurationSec = 0
		t.QueuedAt = nowISO
		t.UpdatedAt = nowISO
		t.WaitReason = "已重新排队，等待调度器分配节点..."
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.mgr != nil {
		s.mgr.ClearSyncedTaskLog(id, cur.AssignedNode, cur.RemoteTaskID)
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
		if s.mgr != nil {
			s.mgr.ClearSyncedTaskLog("", ext.AssignedNode, ext.RemoteTaskID)
		}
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
	if s.mgr != nil {
		s.mgr.ClearSyncedTaskLog(id, cur.AssignedNode, cur.RemoteTaskID)
	}
	s.emitSnapshot(true)
	return nil
}

const manualNodeDispatchDisabledReason = "节点已手动停用（停止接收新任务）"

// SetNodeDispatchDisabled toggles whether a compute node accepts new task dispatches and persists the state.
func (s *Scheduler) SetNodeDispatchDisabled(ctx context.Context, nodeKey string, disabled bool) (NodeScheduleCandidate, TaskPoolSnapshot, error) {
	cleanKey := strings.TrimSpace(nodeKey)
	if cleanKey == "" {
		return NodeScheduleCandidate{}, TaskPoolSnapshot{}, errors.New("节点标识不能为空")
	}
	if s.poolStore != nil {
		s.poolStore.SetNodeDispatchDisabled(cleanKey, disabled)
	}
	s.emitSnapshot(true)
	if !disabled {
		s.Nudge()
	}
	if ctx == nil {
		ctx = context.Background()
	}
	snap := s.BuildSnapshot(ctx)
	wantKey := inFlightKey(cleanKey)
	for _, n := range snap.Nodes {
		if inFlightKey(n.NodeKey) == wantKey {
			return n, snap, nil
		}
	}
	return NodeScheduleCandidate{
		NodeKey:          cleanKey,
		DispatchDisabled: disabled,
	}, snap, nil
}
