package jasna

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// ActivateNodeRequest configures how a compute node is activated online.
type ActivateNodeRequest struct {
	KeyID         string `json:"key_id,omitempty"` // "" | "auto" | managed key ID
	LicenseCode   string `json:"license_code,omitempty"`
	SaveToManager bool   `json:"save_to_manager,omitempty"`
	KeyName       string `json:"key_name,omitempty"`
	KeyMaxSlots   *int   `json:"key_max_slots,omitempty"`
}

// ActivateNodeResult describes the result of activating a compute node.
type ActivateNodeResult struct {
	OK         bool   `json:"ok"`
	Output     string `json:"output"`
	KeyID      string `json:"key_id,omitempty"`
	KeyName    string `json:"key_name,omitempty"`
	MaskedCode string `json:"masked_code,omitempty"`
}

// KeyAllocationPlanItem describes a planned or skipped key assignment for one node.
type KeyAllocationPlanItem struct {
	NodeKey  string `json:"node_key"`
	NodeName string `json:"node_name"`
	KeyID    string `json:"key_id,omitempty"`
	KeyName  string `json:"key_name,omitempty"`
	Action   string `json:"action"` // activate | skip_already_activated | skip_quota_exceeded
	Reason   string `json:"reason,omitempty"`
}

// BatchActivateKeysRequest triggers batch online activation across selected nodes using managed keys.
type BatchActivateKeysRequest struct {
	Nodes                   []string          `json:"nodes"`
	PreferredKeyIDs         []string          `json:"preferred_key_ids,omitempty"`
	Assignments             map[string]string `json:"assignments,omitempty"`
	IncludeAlreadyActivated bool              `json:"include_already_activated,omitempty"`
	DryRun                  bool              `json:"dry_run,omitempty"`
}

// BatchActivateKeysNodeResult describes the outcome of activating a single node in a batch request.
type BatchActivateKeysNodeResult struct {
	NodeKey    string `json:"node_key"`
	NodeName   string `json:"node_name"`
	KeyID      string `json:"key_id,omitempty"`
	KeyName    string `json:"key_name,omitempty"`
	MaskedCode string `json:"masked_code,omitempty"`
	Status     string `json:"status"` // activated | skipped | failed
	Message    string `json:"message,omitempty"`
}

// BatchActivateKeysResponse summarizes a batch activation execution or dry-run plan.
type BatchActivateKeysResponse struct {
	Total     int                           `json:"total"`
	Activated int                           `json:"activated"`
	Skipped   int                           `json:"skipped"`
	Failed    int                           `json:"failed"`
	Plan      []KeyAllocationPlanItem       `json:"plan,omitempty"`
	Results   []BatchActivateKeysNodeResult `json:"results"`
	Snapshot  JasnaKeysSnapshot             `json:"snapshot"`
}

type schedulerKeyRuntimeSnapshot struct {
	inFlightByKey     map[string]int
	inFlightByKeyNode map[string]int
	keyNodeCooldown   map[string]nodeCooldownInfo
}

// SetKeyStore injects a custom JasnaKeyStore (primarily for isolated tests).
func (m *Manager) SetKeyStore(ks *JasnaKeyStore) {
	m.mu.Lock()
	m.keyStore = ks
	m.mu.Unlock()
}

// GetKeyStore returns the manager's JasnaKeyStore instance.
func (m *Manager) GetKeyStore() *JasnaKeyStore {
	m.mu.Lock()
	ks := m.keyStore
	m.mu.Unlock()
	return ks
}

// SetKeysChangeHook registers a callback emitted whenever managed keys or key occupancy changes.
func (m *Manager) SetKeysChangeHook(fn func(JasnaKeysSnapshot)) {
	m.mu.Lock()
	m.keysChangeHook = fn
	m.mu.Unlock()
}

// EmitKeysSnapshot broadcasts the current JasnaKeysSnapshot if a hook is registered.
func (m *Manager) EmitKeysSnapshot() {
	m.mu.Lock()
	fn := m.keysChangeHook
	m.mu.Unlock()
	if fn != nil {
		fn(m.GetKeyPoolSnapshot())
	}
}

func (m *Manager) lookupKeyName(keyID string) string {
	ks := m.GetKeyStore()
	if ks == nil || strings.TrimSpace(keyID) == "" {
		return ""
	}
	if rec, ok := ks.Get(keyID); ok {
		return rec.Name
	}
	return ""
}

func (m *Manager) boundKeyIDsForNode(nodeKey string) []string {
	ks := m.GetKeyStore()
	if ks == nil {
		return nil
	}
	return ks.KeyIDsForNode(nodeKey)
}

func redactSecretFromOutput(out, secret string) string {
	if out == "" {
		return ""
	}
	masked := MaskLicenseCode(secret)
	if masked == "" {
		masked = "***"
	}
	trimmed := strings.TrimSpace(secret)
	res := out
	if secret != "" {
		res = strings.ReplaceAll(res, secret, masked)
	}
	if trimmed != "" && trimmed != secret {
		res = strings.ReplaceAll(res, trimmed, masked)
	}
	return res
}

// CleanupReleasedColabKeyBindings removes all server-side key bindings, in-flight reservations,
// and key-node cooldowns for a released or reclaimed Colab device, returning true if anything was cleared.
func (m *Manager) CleanupReleasedColabKeyBindings(session string) bool {
	if m == nil || !isColabNodeKey(session) {
		return false
	}
	canon := canonicalSessionKey(session)
	if canon == "" {
		canon = strings.TrimSpace(session)
	}
	if canon == "" {
		return false
	}

	removedInFlight := false
	m.keyAllocMu.Lock()
	for kid, devMap := range m.keyInFlightDevices {
		if devMap == nil {
			continue
		}
		if _, ok := devMap[canon]; ok {
			delete(devMap, canon)
			removedInFlight = true
		}
		if _, ok := devMap[session]; ok {
			delete(devMap, session)
			removedInFlight = true
		}
		if len(devMap) == 0 {
			delete(m.keyInFlightDevices, kid)
		}
	}
	m.keyAllocMu.Unlock()

	removedCD := false
	if m.scheduler != nil {
		removedCD = m.scheduler.clearKeyNodeCooldownForNode(canon)
	}

	removedBindings := 0
	if ks := m.GetKeyStore(); ks != nil {
		removedBindings = ks.RemoveBindingsForNode(canon)
	}

	if removedInFlight || removedCD || removedBindings > 0 {
		m.EmitKeysSnapshot()
		return true
	}
	return false
}

func (m *Manager) sessionDisplayNameMap() (names map[string]string, onlineMap map[string]bool) {
	names = make(map[string]string)
	onlineMap = make(map[string]bool)

	m.mu.Lock()
	reg := m.nodeReg
	m.mu.Unlock()

	if reg != nil {
		for _, sess := range reg.CachedNodes() {
			canon := canonicalSessionKey(sess.Key)
			if canon == "" {
				canon = canonicalSessionKey(sess.Name)
			}
			if canon == "" {
				continue
			}
			name := strings.TrimSpace(sess.Name)
			if name == "" {
				name = canon
			}
			names[canon] = name
			onlineMap[canon] = !sess.IsOrphan && isSessionStatusOnline(sess.Status)
		}
	} else {
		for _, k := range m.listKnownSessionKeys() {
			canon := canonicalSessionKey(k)
			if canon == "" {
				continue
			}
			names[canon] = canon
			onlineMap[canon] = m.requireOnlineSession(k) == nil
		}
	}
	return names, onlineMap
}

func isSessionStatusOnline(status string) bool {
	up := strings.ToUpper(strings.TrimSpace(status))
	switch up {
	case "", "OFFLINE", "STOPPED", "ERROR", "DELETED", "DISCONNECTED":
		return false
	default:
		return true
	}
}

// SeedOverviewForTest seeds cached node overview and scheduler state for integration tests.
func (m *Manager) SeedOverviewForTest(session string, ov *DeviceOverview) {
	canon := canonicalSessionKey(session)
	if canon == "" || ov == nil {
		return
	}
	m.mu.Lock()
	m.overviewCache[canon] = overviewCacheEntry{
		fetchedAt: time.Now(),
		data:      ov,
	}
	m.mu.Unlock()
	if m.scheduler != nil {
		m.scheduler.SyncNodeOverview(canon, ov)
	}
}

func (m *Manager) snapshotOverviewsLockedCopy() map[string]*DeviceOverview {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]*DeviceOverview, len(m.overviewCache))
	for k, ce := range m.overviewCache {
		if ce.data == nil {
			continue
		}
		canon := canonicalSessionKey(k)
		if canon == "" {
			canon = k
		}
		if _, exists := out[canon]; !exists || k == canon {
			out[canon] = ce.data
		}
	}
	return out
}

func (m *Manager) snapshotKeyInFlightDevices() map[string]map[string]struct{} {
	m.keyAllocMu.Lock()
	defer m.keyAllocMu.Unlock()
	out := make(map[string]map[string]struct{}, len(m.keyInFlightDevices))
	for kid, nodesMap := range m.keyInFlightDevices {
		cp := make(map[string]struct{}, len(nodesMap))
		for nk := range nodesMap {
			cp[nk] = struct{}{}
		}
		out[kid] = cp
	}
	return out
}

func (m *Manager) releaseKeyDeviceInFlight(keyID, canonNode string) {
	m.keyAllocMu.Lock()
	defer m.keyAllocMu.Unlock()
	if m.keyInFlightDevices[keyID] != nil {
		delete(m.keyInFlightDevices[keyID], canonNode)
		if len(m.keyInFlightDevices[keyID]) == 0 {
			delete(m.keyInFlightDevices, keyID)
		}
	}
}

// GetKeyPoolSnapshot computes the live occupancy, device bindings, cooldown leases, and remaining quotas for all managed keys.
func (m *Manager) GetKeyPoolSnapshot() JasnaKeysSnapshot {
	return m.GetKeyPoolSnapshotAt(time.Now())
}

// GetKeyPoolSnapshotAt computes the key pool snapshot relative to a caller-supplied timestamp (for deterministic testing).
func (m *Manager) GetKeyPoolSnapshotAt(now time.Time) JasnaKeysSnapshot {
	return m.buildKeyPoolSnapshotWithInFlight(now, m.snapshotKeyInFlightDevices())
}

func (m *Manager) ensureMultiKeyWorkerReady(ctx context.Context, session string) error {
	m.mu.Lock()
	ce, hasOv := m.overviewCache[session]
	m.mu.Unlock()
	if !hasOv || ce.data == nil {
		return nil
	}
	ver := strings.TrimSpace(ce.data.Env.WorkerVersion)
	if ver == "" || isWorkerVersionCompatible(ver, MinWorkerVersionForMultiKey) {
		return nil
	}
	cfg := m.sessionJasnaConfig(session)
	if cfg.AutoUpgradeWorker {
		if _, err := m.UpgradeWorker(ctx, session); err != nil {
			return fmt.Errorf("自动升级节点 Worker 至 %s 失败: %w", MinWorkerVersionForMultiKey, err)
		}
		return nil
	}
	return fmt.Errorf("当前节点 colab-worker 版本 (%s) 低于 %s，无法使用多 Key 隔离激活；请先升级节点 Worker 或开启自动升级", ver, MinWorkerVersionForMultiKey)
}

// ActivateOnlineWithOptions activates Jasna online on session using a managed key (explicit or auto-allocated) or a one-off plaintext code.
func (m *Manager) ActivateOnlineWithOptions(ctx context.Context, session string, req ActivateNodeRequest) (*ActivateNodeResult, error) {
	if err := m.requireOnlineSession(session); err != nil {
		return nil, err
	}
	cfg := m.sessionJasnaConfig(session)
	canonSession := canonicalSessionKey(session)
	if canonSession == "" {
		canonSession = session
	}
	namesMap, _ := m.sessionDisplayNameMap()
	nodeName := namesMap[canonSession]
	if nodeName == "" {
		nodeName = session
	}

	reqKeyID := strings.TrimSpace(req.KeyID)
	rawCode := strings.TrimSpace(req.LicenseCode)
	ks := m.GetKeyStore()

	// If plaintext code is provided with SaveToManager=true, persist/reuse in JasnaKeyStore first.
	if reqKeyID == "" && rawCode != "" && req.SaveToManager && ks != nil {
		fp := ComputeKeyFingerprint(rawCode)
		if existing, ok := ks.FindByFingerprint(fp); ok {
			reqKeyID = existing.ID
		} else {
			created, addErr := ks.Add(CreateJasnaKeyInput{
				Name:        strings.TrimSpace(req.KeyName),
				LicenseCode: rawCode,
				MaxSlots:    req.KeyMaxSlots,
			})
			if addErr != nil {
				return nil, addErr
			}
			reqKeyID = created.ID
		}
	}

	// One-off legacy activation (no managed key)
	if reqKeyID == "" {
		if rawCode == "" {
			return nil, errors.New("请输入 Jasna 在线激活码或从 Key 管理器中选择一个 Key")
		}
		payload := map[string]string{
			"jasna_root":   cfg.JasnaRoot,
			"license_code": rawCode,
		}
		res, err := m.execWorker(ctx, session, []string{"activate"}, payload, 120)
		out := redactSecretFromOutput(strings.TrimSpace(res.Stdout), rawCode)
		if err != nil {
			cleanErr := redactSecretFromOutput(formatActivateWorkerError(err, out), rawCode)
			return &ActivateNodeResult{OK: false, Output: out}, errors.New(cleanErr)
		}
		var boundRec *JasnaKeyRecord
		if ks != nil {
			if existing, ok := ks.FindByFingerprint(ComputeKeyFingerprint(rawCode)); ok {
				ks.SetNodeBinding(existing.ID, canonSession, nodeName, time.Now())
				boundRec = &existing
			} else {
				ks.RemoveBindingsForNode(canonSession)
			}
		}
		m.mu.Lock()
		delete(m.envCompatCache, session)
		m.mu.Unlock()
		m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
			env.Activated = true
			env.LegacyActivated = true
			env.ActivatedKeyIDs = nil
		})
		m.EmitKeysSnapshot()
		if m.scheduler != nil {
			m.scheduler.Nudge()
		}
		result := &ActivateNodeResult{
			OK:         true,
			Output:     out,
			MaskedCode: MaskLicenseCode(rawCode),
		}
		if boundRec != nil {
			result.KeyID = boundRec.ID
			result.KeyName = boundRec.Name
		}
		return result, nil
	}

	if ks == nil {
		return nil, errors.New("Jasna Key 管理器未初始化")
	}

	// Managed key path: reserve device slot atomically under keyAllocMu.
	var chosenRec JasnaKeyRecord
	m.keyAllocMu.Lock()
	snap := m.GetKeyPoolSnapshotLockedSafe()
	if strings.EqualFold(reqKeyID, "auto") {
		var best *JasnaKeyStatus
		for i := range snap.Keys {
			k := &snap.Keys[i]
			if !k.Enabled || k.MaxSlots <= 0 {
				continue
			}
			alreadyOnNode := false
			for _, u := range k.Nodes {
				if u.NodeKey == canonSession {
					alreadyOnNode = true
					break
				}
			}
			if alreadyOnNode {
				continue
			}
			// Balance across keys by fewest bound devices per available process capacity ratio,
			// then fewest running processes, then oldest key.
			if best == nil ||
				(k.ActiveDevices*best.MaxSlots < best.ActiveDevices*k.MaxSlots) ||
				(k.ActiveDevices*best.MaxSlots == best.ActiveDevices*k.MaxSlots && k.ActiveDevices < best.ActiveDevices) ||
				(k.ActiveDevices*best.MaxSlots == best.ActiveDevices*k.MaxSlots && k.ActiveDevices == best.ActiveDevices && k.ActiveProcesses < best.ActiveProcesses) ||
				(k.ActiveDevices*best.MaxSlots == best.ActiveDevices*k.MaxSlots && k.ActiveDevices == best.ActiveDevices && k.ActiveProcesses == best.ActiveProcesses && k.CreatedAt < best.CreatedAt) {
				best = k
			}
		}
		if best == nil {
			m.keyAllocMu.Unlock()
			return nil, errors.New("当前没有可用配额的 Jasna Key（所有启用 Key 可用名额为 0，或已全部绑定到该节点）")
		}
		rec, ok := ks.Get(best.ID)
		if !ok {
			m.keyAllocMu.Unlock()
			return nil, errors.New("所选 Jasna Key 不存在")
		}
		chosenRec = rec
	} else {
		rec, ok := ks.Get(reqKeyID)
		if !ok {
			m.keyAllocMu.Unlock()
			return nil, fmt.Errorf("Jasna Key %q 不存在", reqKeyID)
		}
		if !rec.Enabled {
			m.keyAllocMu.Unlock()
			return nil, fmt.Errorf("Jasna Key「%s」已停用，请先启用后再激活", rec.Name)
		}
		chosenRec = rec
	}

	if m.keyInFlightDevices[chosenRec.ID] == nil {
		m.keyInFlightDevices[chosenRec.ID] = make(map[string]struct{})
	}
	m.keyInFlightDevices[chosenRec.ID][canonSession] = struct{}{}
	m.keyAllocMu.Unlock()

	defer func() {
		m.releaseKeyDeviceInFlight(chosenRec.ID, canonSession)
		m.EmitKeysSnapshot()
	}()

	payload := map[string]string{
		"jasna_root":   cfg.JasnaRoot,
		"license_code": chosenRec.LicenseCode,
	}
	res, err := m.execWorker(ctx, session, []string{"activate"}, payload, 120)
	out := redactSecretFromOutput(strings.TrimSpace(res.Stdout), chosenRec.LicenseCode)
	if err != nil {
		cleanErr := redactSecretFromOutput(formatActivateWorkerError(err, out), chosenRec.LicenseCode)
		return &ActivateNodeResult{
			OK:      false,
			Output:  out,
			KeyID:   chosenRec.ID,
			KeyName: chosenRec.Name,
		}, errors.New(cleanErr)
	}

	ks.SetNodeBinding(chosenRec.ID, canonSession, nodeName, time.Now())
	m.mu.Lock()
	delete(m.envCompatCache, session)
	m.mu.Unlock()
	m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
		env.Activated = true
		env.LegacyActivated = true
		env.ActivatedKeyIDs = nil
	})
	if m.scheduler != nil {
		m.scheduler.Nudge()
	}
	return &ActivateNodeResult{
		OK:         true,
		Output:     out,
		KeyID:      chosenRec.ID,
		KeyName:    chosenRec.Name,
		MaskedCode: MaskLicenseCode(chosenRec.LicenseCode),
	}, nil
}

// GetKeyPoolSnapshotLockedSafe is called while keyAllocMu IS held; it avoids re-acquiring keyAllocMu.
func (m *Manager) GetKeyPoolSnapshotLockedSafe() JasnaKeysSnapshot {
	// Temporarily read keyInFlightDevices directly since caller holds keyAllocMu.
	inFlightCopy := make(map[string]map[string]struct{}, len(m.keyInFlightDevices))
	for kid, nodesMap := range m.keyInFlightDevices {
		cp := make(map[string]struct{}, len(nodesMap))
		for nk := range nodesMap {
			cp[nk] = struct{}{}
		}
		inFlightCopy[kid] = cp
	}
	return m.buildKeyPoolSnapshotWithInFlight(time.Now(), inFlightCopy)
}

func (m *Manager) buildKeyPoolSnapshotWithInFlight(now time.Time, inFlightAct map[string]map[string]struct{}) JasnaKeysSnapshot {
	if now.IsZero() {
		now = time.Now()
	}
	ks := m.GetKeyStore()
	if ks == nil {
		return JasnaKeysSnapshot{
			Keys:      []JasnaKeyStatus{},
			UpdatedAt: now.UTC().Format(time.RFC3339),
		}
	}
	records := ks.List()
	persistedBindings := ks.ListBindings()
	namesMap, onlineMap := m.sessionDisplayNameMap()
	overviews := m.snapshotOverviewsLockedCopy()

	var schedSnap schedulerKeyRuntimeSnapshot
	if m.scheduler != nil {
		schedSnap = m.scheduler.snapshotKeyRuntimeState()
	}

	bindingByKeyNode := make(map[string]KeyNodeBinding, len(persistedBindings))
	boundKeyByNode := make(map[string]string)
	boundAtByNode := make(map[string]string)
	keyExists := make(map[string]bool, len(records))
	for _, rec := range records {
		keyExists[rec.ID] = true
	}
	for _, b := range persistedBindings {
		bindingByKeyNode[keyBindingMapKey(b.KeyID, b.NodeKey)] = b
		if b.ActivatedAt != "" && keyExists[b.KeyID] {
			canon := canonicalSessionKey(b.NodeKey)
			if canon == "" {
				canon = b.NodeKey
			}
			if prevAt, has := boundAtByNode[canon]; !has || b.ActivatedAt > prevAt {
				boundKeyByNode[canon] = b.KeyID
				boundAtByNode[canon] = b.ActivatedAt
			}
		}
	}

	activeProcsByKeyNode := make(map[string]int)
	activeKeySetByNode := make(map[string]map[string]struct{})
	taskCooldownByKeyNode := make(map[string]time.Time)
	activeRemoteGlobal := make(map[string]struct{})
	activePoolGlobal := make(map[string]struct{})

	for canonNode, ov := range overviews {
		if ov == nil {
			continue
		}
		nodeBoundKey := boundKeyByNode[canonNode]
		if nodeBoundKey == "" && len(ov.Env.ActivatedKeyIDs) == 1 && keyExists[ov.Env.ActivatedKeyIDs[0]] {
			nodeBoundKey = ov.Env.ActivatedKeyIDs[0]
		}
		isOnline := onlineMap[canonNode]
		if !isOnline && (len(ov.Env.ActivatedKeyIDs) > 0 || nodeBoundKey != "") && len(namesMap) == 0 {
			isOnline = true
		}
		if isOnline {
			if nodeBoundKey != "" {
				if activeKeySetByNode[canonNode] == nil {
					activeKeySetByNode[canonNode] = make(map[string]struct{})
				}
				activeKeySetByNode[canonNode][nodeBoundKey] = struct{}{}
			}
			for _, kid := range ov.Env.ActivatedKeyIDs {
				if activeKeySetByNode[canonNode] == nil {
					activeKeySetByNode[canonNode] = make(map[string]struct{})
				}
				activeKeySetByNode[canonNode][kid] = struct{}{}
			}
		}
		for _, rt := range ov.Tasks {
			if rt.LocalOnly {
				continue
			}
			if isRemoteTaskActive(rt) {
				activeRemoteGlobal[rt.ID] = struct{}{}
				if rt.PoolTaskID != "" {
					activePoolGlobal[rt.PoolTaskID] = struct{}{}
				}
			}
			if strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
				continue
			}
			kid := strings.TrimSpace(rt.KeyID)
			if kid == "" || !keyExists[kid] {
				kid = nodeBoundKey
			}
			if kid == "" {
				continue
			}
			if isRemoteTaskOccupyingComputeSlot(rt) {
				activeProcsByKeyNode[keyBindingMapKey(kid, canonNode)]++
			} else if (rt.Stage == "failed" || rt.Stage == "cancelled") && strings.TrimSpace(rt.JasnaStartedAt) != "" {
				if js, ok := parseTaskTimestamp(rt.JasnaStartedAt); ok {
					until := js.Add(jasnaLicenseCooldown)
					if until.After(now) {
						bk := keyBindingMapKey(kid, canonNode)
						if existing, okEx := taskCooldownByKeyNode[bk]; !okEx || until.After(existing) {
							taskCooldownByKeyNode[bk] = until
						}
					}
				}
			}
		}
	}

	if m.scheduler != nil && m.scheduler.poolStore != nil {
		for _, mt := range m.scheduler.poolStore.ActiveTasks() {
			if mt.State == StateDispatching || strings.EqualFold(strings.TrimSpace(mt.Spec.Mode), "trial") || isManagedTaskUploadOnly(mt) {
				continue
			}
			_, seenRem := activeRemoteGlobal[mt.RemoteTaskID]
			_, seenPool := activePoolGlobal[mt.ID]
			if (mt.RemoteTaskID != "" && seenRem) || seenPool {
				continue
			}
			canonNode := canonicalSessionKey(mt.AssignedNode)
			if canonNode == "" {
				continue
			}
			kid := strings.TrimSpace(mt.AssignedKeyID)
			if kid == "" || !keyExists[kid] {
				kid = boundKeyByNode[canonNode]
				if kid == "" {
					if ov := overviews[canonNode]; ov != nil && len(ov.Env.ActivatedKeyIDs) == 1 && keyExists[ov.Env.ActivatedKeyIDs[0]] {
						kid = ov.Env.ActivatedKeyIDs[0]
					}
				}
			}
			if kid != "" {
				activeProcsByKeyNode[keyBindingMapKey(kid, canonNode)]++
			}
		}
	}

	unactivatedOnline := 0
	for canonNode, ov := range overviews {
		if ov == nil || !onlineMap[canonNode] {
			continue
		}
		if ov.Env.JasnaInstalled && !ov.Env.Activated && (ov.Deploy == nil || ov.Deploy.Stage != "deploying") {
			unactivatedOnline++
		}
	}

	statuses := make([]JasnaKeyStatus, 0, len(records))
	var summary JasnaKeyPoolSummary
	summary.TotalKeys = len(records)
	summary.UnactivatedOnlineNode = unactivatedOnline

	for _, rec := range records {
		nodeSet := make(map[string]struct{})
		for canonNode, kset := range activeKeySetByNode {
			if _, ok := kset[rec.ID]; ok {
				nodeSet[canonNode] = struct{}{}
			}
		}
		for bk, cnt := range activeProcsByKeyNode {
			if cnt > 0 && strings.HasPrefix(bk, rec.ID+"|") {
				nodeSet[strings.TrimPrefix(bk, rec.ID+"|")] = struct{}{}
			}
		}
		for bk, cnt := range schedSnap.inFlightByKeyNode {
			if cnt > 0 && strings.HasPrefix(bk, rec.ID+"|") {
				nodeSet[strings.TrimPrefix(bk, rec.ID+"|")] = struct{}{}
			}
		}
		for canonNode := range inFlightAct[rec.ID] {
			nodeSet[canonNode] = struct{}{}
		}
		for bk, cd := range schedSnap.keyNodeCooldown {
			if cd.Until.After(now) && strings.HasPrefix(bk, rec.ID+"|") {
				nodeSet[strings.TrimPrefix(bk, rec.ID+"|")] = struct{}{}
			}
		}
		for bk, until := range taskCooldownByKeyNode {
			if until.After(now) && strings.HasPrefix(bk, rec.ID+"|") {
				nodeSet[strings.TrimPrefix(bk, rec.ID+"|")] = struct{}{}
			}
		}
		for _, b := range bindingByKeyNode {
			if b.KeyID != rec.ID {
				continue
			}
			isOnline := onlineMap[b.NodeKey]
			hasCooldown := false
			if until, okTS := parseTaskTimestamp(b.CooldownUntil); okTS && until.After(now) {
				hasCooldown = true
			}
			if isOnline || hasCooldown {
				nodeSet[b.NodeKey] = struct{}{}
			}
		}

		sortedNodes := make([]string, 0, len(nodeSet))
		for nk := range nodeSet {
			sortedNodes = append(sortedNodes, nk)
		}
		sort.Strings(sortedNodes)

		nodesList := make([]JasnaKeyNodeUsage, 0, len(sortedNodes))
		totalProcs := 0
		totalInFlight := schedSnap.inFlightByKey[rec.ID]
		activeDevices := 0
		anyCooling := false

		for _, canonNode := range sortedNodes {
			bk := keyBindingMapKey(rec.ID, canonNode)
			nodeName := namesMap[canonNode]
			if nodeName == "" {
				if b, ok := bindingByKeyNode[bk]; ok && b.NodeName != "" {
					nodeName = b.NodeName
				} else {
					nodeName = canonNode
				}
			}
			isOnline := onlineMap[canonNode]
			procs := activeProcsByKeyNode[bk]
			inFlight := schedSnap.inFlightByKeyNode[bk]
			totalProcs += procs

			var cdUntil time.Time
			if cd, ok := schedSnap.keyNodeCooldown[bk]; ok && cd.Until.After(now) {
				cdUntil = cd.Until
			}
			if tCD, ok := taskCooldownByKeyNode[bk]; ok && tCD.After(now) && tCD.After(cdUntil) {
				cdUntil = tCD
			}
			if b, ok := bindingByKeyNode[bk]; ok {
				if bCD, okTS := parseTaskTimestamp(b.CooldownUntil); okTS && bCD.After(now) && bCD.After(cdUntil) {
					cdUntil = bCD
				}
			}

			_, isBoundOnNode := activeKeySetByNode[canonNode][rec.ID]
			_, isActivatingHere := inFlightAct[rec.ID][canonNode]
			inCooldown := !cdUntil.IsZero() && cdUntil.After(now) && procs == 0
			if inCooldown {
				anyCooling = true
			}

			countsTowardDevice := isBoundOnNode || isActivatingHere || procs > 0 || inFlight > 0 || !cdUntil.IsZero()
			if !countsTowardDevice {
				if b, ok := bindingByKeyNode[bk]; ok && b.ActivatedAt != "" && isOnline {
					countsTowardDevice = true
				}
			}
			if countsTowardDevice {
				activeDevices++
			}

			usage := JasnaKeyNodeUsage{
				NodeKey:         canonNode,
				NodeName:        nodeName,
				Online:          isOnline,
				ActiveProcesses: procs,
				InFlightSlots:   inFlight,
				ActivatedAt:     bindingByKeyNode[bk].ActivatedAt,
			}
			if !cdUntil.IsZero() && cdUntil.After(now) {
				usage.CooldownUntil = cdUntil.UTC().Format(time.RFC3339)
			}
			nodesList = append(nodesList, usage)
		}

		limit := rec.EffectiveMaxSlots()
		effectiveProcs := totalProcs + totalInFlight
		freeProcs := max(0, limit-effectiveProcs)
		freeDevices := limit

		statusStr := "available"
		if !rec.Enabled {
			statusStr = "disabled"
			freeProcs = 0
			freeDevices = 0
		} else if limit == 0 || effectiveProcs >= limit {
			statusStr = "full"
		} else if effectiveProcs > 0 {
			statusStr = "busy"
		} else if anyCooling {
			statusStr = "cooldown"
		}

		if rec.Enabled {
			summary.EnabledKeys++
			summary.TotalProcessCapacity += limit
			summary.ActiveProcesses += min(limit, effectiveProcs)
			summary.FreeProcessSlots += freeProcs
			summary.TotalDeviceCapacity += limit
			summary.ActiveDevices += activeDevices
			summary.FreeDeviceSlots += freeDevices
		}

		statuses = append(statuses, JasnaKeyStatus{
			ID:                rec.ID,
			Name:              rec.Name,
			MaskedCode:        MaskLicenseCode(rec.LicenseCode),
			CodeFingerprint:   rec.CodeFingerprint,
			Enabled:           rec.Enabled,
			Notes:             rec.Notes,
			MaxSlots:          limit,
			ExternalUsedSlots: MaxSlotsPerJasnaKey - limit,
			ActiveProcesses:   effectiveProcs,
			InFlightSlots:     totalInFlight,
			ActiveDevices:     activeDevices,
			FreeProcessSlots:  freeProcs,
			FreeDeviceSlots:   freeDevices,
			Status:            statusStr,
			Nodes:             nodesList,
			CreatedAt:         rec.CreatedAt,
			UpdatedAt:         rec.UpdatedAt,
			LastUsedAt:        rec.LastUsedAt,
		})
	}

	return JasnaKeysSnapshot{
		Keys:      statuses,
		Summary:   summary,
		UpdatedAt: now.UTC().Format(time.RFC3339),
	}
}

func formatActivateWorkerError(err error, out string) string {
	cleanErr := strings.TrimSpace(err.Error())
	if out != "" {
		if isDeadlineExceededError(err) {
			return "在线激活超时（远端 Jasna 未在规定时间内返回结果）：\n" + out
		}
		return out
	}
	if isDeadlineExceededError(err) {
		return "在线激活超时（远端 Jasna 未在规定时间内返回结果），请检查设备 SSH 连接与远端网络后重试"
	}
	if cleanErr == "" {
		return "在线激活失败，请检查激活码是否有效或网络连接是否正常"
	}
	return cleanErr
}

// DeactivateNodeKey removes standard Jasna online activation from a compute node and clears its server-side binding.
func (m *Manager) DeactivateNodeKey(ctx context.Context, session, keyID string) error {
	kid := strings.TrimSpace(keyID)
	if kid == "" {
		return errors.New("key_id 不能为空")
	}
	if kid != "legacy" && !IsValidJasnaKeyID(kid) {
		return fmt.Errorf("无效的 Key ID: %q", kid)
	}

	online := m.requireOnlineSession(session) == nil
	ks := m.GetKeyStore()
	if online {
		m.mu.Lock()
		ce, hasOv := m.overviewCache[session]
		m.mu.Unlock()
		if hasOv && ce.data != nil {
			var boundSingle string
			if ks != nil {
				if bound := ks.KeyIDsForNode(session); len(bound) == 1 {
					boundSingle = bound[0]
				}
			}
			for _, rt := range ce.data.Tasks {
				if !isRemoteTaskOccupyingComputeSlot(rt) || strings.EqualFold(strings.TrimSpace(rt.Mode), "trial") {
					continue
				}
				rtKey := strings.TrimSpace(rt.KeyID)
				if rtKey == "" {
					if boundSingle != "" {
						rtKey = boundSingle
					} else {
						rtKey = "legacy"
					}
				}
				if rtKey == kid || kid == "legacy" {
					return errors.New("该 Key 当前仍有运行中的 Jasna 任务，请先等待任务完成或取消后再解绑")
				}
			}
		}

		cfg := m.sessionJasnaConfig(session)
		if _, err := m.execWorker(ctx, session, []string{"deactivate-key"}, map[string]string{
			"jasna_root": cfg.JasnaRoot,
			"key_id":     "legacy",
		}, 30); err != nil {
			return err
		}
	}

	if ks != nil {
		if kid != "legacy" {
			ks.RemoveBinding(kid, session, time.Now())
		}
		if !online {
			ks.RemoveBindingsForNode(session)
		}
	}
	m.mu.Lock()
	delete(m.envCompatCache, session)
	m.mu.Unlock()
	m.markOverviewEnvAndRefresh(session, func(env *EnvStatus) {
		env.LegacyActivated = false
		env.ActivatedKeyIDs = nil
		env.Activated = false
	})
	m.EmitKeysSnapshot()
	if m.scheduler != nil {
		m.scheduler.Nudge()
	}
	return nil
}

// AllocateKeysForNodes computes a balanced node-to-key allocation respecting the 3-device limit per key.
func (m *Manager) AllocateKeysForNodes(nodeKeys []string, preferredKeyIDs []string, includeAlreadyActivated bool) []KeyAllocationPlanItem {
	snap := m.GetKeyPoolSnapshot()
	namesMap, _ := m.sessionDisplayNameMap()
	overviews := m.snapshotOverviewsLockedCopy()

	prefSet := make(map[string]struct{}, len(preferredKeyIDs))
	for _, pk := range preferredKeyIDs {
		if trimmed := strings.TrimSpace(pk); trimmed != "" {
			prefSet[trimmed] = struct{}{}
		}
	}

	type simKey struct {
		status        JasnaKeyStatus
		activeDevices int
		boundNodes    map[string]struct{}
	}
	candidates := make([]*simKey, 0, len(snap.Keys))
	for _, k := range snap.Keys {
		if !k.Enabled {
			continue
		}
		if len(prefSet) > 0 {
			if _, ok := prefSet[k.ID]; !ok {
				continue
			}
		}
		bound := make(map[string]struct{}, len(k.Nodes))
		for _, u := range k.Nodes {
			bound[u.NodeKey] = struct{}{}
		}
		candidates = append(candidates, &simKey{
			status:        k,
			activeDevices: k.ActiveDevices,
			boundNodes:    bound,
		})
	}

	seenNodes := make(map[string]struct{}, len(nodeKeys))
	plan := make([]KeyAllocationPlanItem, 0, len(nodeKeys))

	for _, rawKey := range nodeKeys {
		trimmed := strings.TrimSpace(rawKey)
		canon := canonicalSessionKey(trimmed)
		if canon == "" {
			continue
		}
		if _, dup := seenNodes[canon]; dup {
			continue
		}
		seenNodes[canon] = struct{}{}

		nodeName := namesMap[canon]
		if nodeName == "" {
			nodeName = trimmed
		}

		ov := overviews[canon]
		if !includeAlreadyActivated && ov != nil && ov.Env.Activated {
			plan = append(plan, KeyAllocationPlanItem{
				NodeKey:  trimmed,
				NodeName: nodeName,
				Action:   "skip_already_activated",
				Reason:   "节点已完成在线激活",
			})
			continue
		}

		var best *simKey
		for _, c := range candidates {
			if c.status.MaxSlots <= 0 {
				continue
			}
			if _, already := c.boundNodes[canon]; already {
				continue
			}
			if best == nil ||
				(c.activeDevices*best.status.MaxSlots < best.activeDevices*c.status.MaxSlots) ||
				(c.activeDevices*best.status.MaxSlots == best.activeDevices*c.status.MaxSlots && c.activeDevices < best.activeDevices) ||
				(c.activeDevices*best.status.MaxSlots == best.activeDevices*c.status.MaxSlots && c.activeDevices == best.activeDevices && c.status.ActiveProcesses < best.status.ActiveProcesses) ||
				(c.activeDevices*best.status.MaxSlots == best.activeDevices*c.status.MaxSlots && c.activeDevices == best.activeDevices && c.status.ActiveProcesses == best.status.ActiveProcesses && c.status.CreatedAt < best.status.CreatedAt) {
				best = c
			}
		}

		if best == nil {
			plan = append(plan, KeyAllocationPlanItem{
				NodeKey:  trimmed,
				NodeName: nodeName,
				Action:   "skip_quota_exceeded",
				Reason:   "当前没有可用名额的 Jasna Key（未配置可用 Key 或可用次数为 0）",
			})
			continue
		}

		best.activeDevices++
		best.boundNodes[canon] = struct{}{}
		plan = append(plan, KeyAllocationPlanItem{
			NodeKey:  trimmed,
			NodeName: nodeName,
			KeyID:    best.status.ID,
			KeyName:  best.status.Name,
			Action:   "activate",
		})
	}
	return plan
}

// BatchActivateNodes executes automatic or explicit multi-node online activation using managed keys.
func (m *Manager) BatchActivateNodes(ctx context.Context, req BatchActivateKeysRequest) (*BatchActivateKeysResponse, error) {
	nodeList := make([]string, 0, len(req.Nodes))
	seen := make(map[string]struct{}, len(req.Nodes))
	for _, raw := range req.Nodes {
		k := strings.TrimSpace(raw)
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		nodeList = append(nodeList, k)
	}
	if len(nodeList) == 0 {
		namesMap, onlineMap := m.sessionDisplayNameMap()
		overviews := m.snapshotOverviewsLockedCopy()
		for canon, isOnline := range onlineMap {
			if !isOnline {
				continue
			}
			if ov := overviews[canon]; ov != nil && ov.Env.JasnaInstalled && !ov.Env.Activated {
				nodeList = append(nodeList, canon)
			}
		}
		sort.Slice(nodeList, func(i, j int) bool {
			return namesMap[nodeList[i]] < namesMap[nodeList[j]]
		})
	}

	var plan []KeyAllocationPlanItem
	if len(req.Assignments) > 0 {
		namesMap, _ := m.sessionDisplayNameMap()
		ks := m.GetKeyStore()
		for _, nk := range nodeList {
			canon := canonicalSessionKey(nk)
			nodeName := namesMap[canon]
			if nodeName == "" {
				nodeName = nk
			}
			kid := strings.TrimSpace(req.Assignments[nk])
			if kid == "" {
				kid = strings.TrimSpace(req.Assignments[canon])
			}
			if kid == "" {
				plan = append(plan, KeyAllocationPlanItem{
					NodeKey:  nk,
					NodeName: nodeName,
					Action:   "skip_quota_exceeded",
					Reason:   "未分配 Key",
				})
				continue
			}
			kname := kid
			if ks != nil {
				if rec, ok := ks.Get(kid); ok {
					kname = rec.Name
				}
			}
			plan = append(plan, KeyAllocationPlanItem{
				NodeKey:  nk,
				NodeName: nodeName,
				KeyID:    kid,
				KeyName:  kname,
				Action:   "activate",
			})
		}
	} else {
		plan = m.AllocateKeysForNodes(nodeList, req.PreferredKeyIDs, req.IncludeAlreadyActivated)
	}

	resp := &BatchActivateKeysResponse{
		Total:   len(plan),
		Plan:    plan,
		Results: make([]BatchActivateKeysNodeResult, len(plan)),
	}

	if req.DryRun {
		for i, item := range plan {
			status := "skipped"
			if item.Action == "activate" {
				status = "activated"
				resp.Activated++
			} else {
				resp.Skipped++
			}
			resp.Results[i] = BatchActivateKeysNodeResult{
				NodeKey:  item.NodeKey,
				NodeName: item.NodeName,
				KeyID:    item.KeyID,
				KeyName:  item.KeyName,
				Status:   status,
				Message:  item.Reason,
			}
		}
		resp.Snapshot = m.GetKeyPoolSnapshot()
		return resp, nil
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var resMu sync.Mutex

	for i, item := range plan {
		if item.Action != "activate" {
			resMu.Lock()
			resp.Skipped++
			resp.Results[i] = BatchActivateKeysNodeResult{
				NodeKey:  item.NodeKey,
				NodeName: item.NodeName,
				KeyID:    item.KeyID,
				KeyName:  item.KeyName,
				Status:   "skipped",
				Message:  item.Reason,
			}
			resMu.Unlock()
			continue
		}

		wg.Add(1)
		go func(idx int, p KeyAllocationPlanItem) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			actRes, actErr := m.ActivateOnlineWithOptions(ctx, p.NodeKey, ActivateNodeRequest{
				KeyID: p.KeyID,
			})
			resMu.Lock()
			defer resMu.Unlock()
			if actErr != nil {
				resp.Failed++
				resp.Results[idx] = BatchActivateKeysNodeResult{
					NodeKey:  p.NodeKey,
					NodeName: p.NodeName,
					KeyID:    p.KeyID,
					KeyName:  p.KeyName,
					Status:   "failed",
					Message:  actErr.Error(),
				}
				return
			}
			resp.Activated++
			masked := ""
			if actRes != nil {
				masked = actRes.MaskedCode
			}
			resp.Results[idx] = BatchActivateKeysNodeResult{
				NodeKey:    p.NodeKey,
				NodeName:   p.NodeName,
				KeyID:      p.KeyID,
				KeyName:    p.KeyName,
				MaskedCode: masked,
				Status:     "activated",
				Message:    "在线激活成功",
			}
		}(i, item)
	}
	wg.Wait()
	resp.Snapshot = m.GetKeyPoolSnapshot()
	return resp, nil
}

func (m *Manager) resolveKeyForDirectSubmit(session, requestedKeyID, requestedKeyName string) (string, string, error) {
	kid := strings.TrimSpace(requestedKeyID)
	kname := strings.TrimSpace(requestedKeyName)
	ks := m.GetKeyStore()

	if kid != "" {
		if ks != nil {
			if rec, ok := ks.Get(kid); ok {
				if kname == "" {
					kname = rec.Name
				}
				if rec.EffectiveMaxSlots() <= 0 {
					return "", "", fmt.Errorf("Jasna Key「%s」剩余可用次数为 0，无法启动任务", rec.Name)
				}
			}
		}
		return kid, kname, nil
	}

	// No explicit key specified: inspect server-side node key bindings first, then fall back to overview keys.
	var boundIDs []string
	if ks != nil {
		boundIDs = ks.KeyIDsForNode(session)
	}
	m.mu.Lock()
	ce, hasOv := m.overviewCache[session]
	m.mu.Unlock()
	if len(boundIDs) == 0 && hasOv && ce.data != nil {
		boundIDs = ce.data.Env.ActivatedKeyIDs
	}
	if len(boundIDs) == 0 {
		return "", "", nil
	}

	snap := m.GetKeyPoolSnapshot()
	statusByID := make(map[string]JasnaKeyStatus, len(snap.Keys))
	for _, k := range snap.Keys {
		statusByID[k.ID] = k
	}

	var best *JasnaKeyStatus
	for _, activatedID := range boundIDs {
		st, ok := statusByID[activatedID]
		if !ok || !st.Enabled || st.FreeProcessSlots <= 0 {
			continue
		}
		if best == nil || st.FreeProcessSlots > best.FreeProcessSlots {
			copySt := st
			best = &copySt
		}
	}
	if best == nil {
		return "", "", errors.New("当前节点绑定的 Jasna Key 可用进程名额已用尽，请等待任务完成、提高 Key 剩余配额或更换可用 Key")
	}
	return best.ID, best.Name, nil
}

// IsNodeKeySupported checks whether a compute node's worker version supports multi-key isolation (>= 2.7.0).
func (m *Manager) IsNodeKeySupported(session string) bool {
	m.mu.Lock()
	ce, hasOv := m.overviewCache[session]
	m.mu.Unlock()
	if !hasOv || ce.data == nil || strings.TrimSpace(ce.data.Env.WorkerVersion) == "" {
		return true
	}
	return isWorkerVersionCompatible(ce.data.Env.WorkerVersion, MinWorkerVersionForMultiKey)
}
