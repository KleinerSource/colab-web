package jasna

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxPersistedPoolTasks = 1000

type persistedTaskPoolFile struct {
	Version       int           `json:"version"`
	Tasks         []ManagedTask `json:"tasks"`
	DisabledNodes []string      `json:"disabled_nodes,omitempty"`
}

// TaskPoolStore persists all ManagedTask configurations, dispatch policies, queue order, and attempt history locally.
type TaskPoolStore struct {
	mu            sync.Mutex
	path          string
	tasks         map[string]ManagedTask
	disabledNodes map[string]bool
	lastBytes     []byte
	onEvict       func([]string)
}

// SetEvictHook registers a callback invoked (outside the store lock) when terminal tasks are evicted.
func (s *TaskPoolStore) SetEvictHook(fn func([]string)) {
	s.mu.Lock()
	s.onEvict = fn
	s.mu.Unlock()
}

// NewTaskPoolStore loads persisted tasks from filePath (or runs in-memory when filePath is empty).
func NewTaskPoolStore(filePath string) *TaskPoolStore {
	s := &TaskPoolStore{
		path:          strings.TrimSpace(filePath),
		tasks:         make(map[string]ManagedTask),
		disabledNodes: make(map[string]bool),
	}
	s.load()
	return s
}

func isManagedTerminalState(st ManagedTaskState) bool {
	return st == StateSucceeded || st == StateFailed || st == StateCancelled
}

func cloneManagedTask(src ManagedTask) ManagedTask {
	cp := src
	if src.InputItem != nil {
		itemCopy := *src.InputItem
		cp.InputItem = &itemCopy
	}
	if src.InputItems != nil {
		cp.InputItems = append([]TaskInputItem(nil), src.InputItems...)
	}
	if src.Dispatch.CandidateNodes != nil {
		cp.Dispatch.CandidateNodes = append([]string(nil), src.Dispatch.CandidateNodes...)
	}
	if src.Stages != nil {
		cp.Stages = append([]StageStep(nil), src.Stages...)
	}
	if src.Items != nil {
		cp.Items = append([]TaskItemStatus(nil), src.Items...)
		for i := range cp.Items {
			if cp.Items[i].OutputMedia != nil {
				omCopy := *cp.Items[i].OutputMedia
				cp.Items[i].OutputMedia = &omCopy
			}
		}
	}
	if src.OutputMedia != nil {
		omCopy := *src.OutputMedia
		cp.OutputMedia = &omCopy
	}
	if src.Attempts != nil {
		cp.Attempts = append([]TaskAttempt(nil), src.Attempts...)
	}
	if src.EffectiveUploadSuffix != nil {
		sufCopy := *src.EffectiveUploadSuffix
		cp.EffectiveUploadSuffix = &sufCopy
	}
	return cp
}

func enrichManagedTaskTiming(t *ManagedTask, now time.Time) {
	if t == nil {
		return
	}
	if t.Spec.Model != "" && t.Spec.ModelLabel == "" {
		t.Spec.ModelLabel = ModelDisplayName(t.Spec.Model)
	}
	if t.State == StatePending || t.State == StatePaused {
		if t.StartedAt == "" {
			t.DurationSec = 0
			return
		}
	}
	start, okStart := parseTaskTimestamp(t.StartedAt)
	if !okStart {
		if t.State == StateRunning {
			start, okStart = parseTaskTimestamp(t.DispatchedAt)
		}
	}
	if !okStart {
		t.DurationSec = 0
		return
	}
	end := now
	if isManagedTerminalState(t.State) {
		if fin, okFin := parseTaskTimestamp(t.FinishedAt); okFin {
			end = fin
		} else if upd, okUpd := parseTaskTimestamp(t.UpdatedAt); okUpd {
			end = upd
		}
	}
	sec := int64(end.Sub(start).Seconds())
	if sec < 0 {
		sec = 0
	}
	t.DurationSec = sec
}

func (s *TaskPoolStore) load() {
	if s.path == "" {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return
	}
	var file persistedTaskPoolFile
	if err := json.Unmarshal(data, &file); err != nil {
		return
	}
	for _, rawKey := range file.DisabledNodes {
		if nk := inFlightKey(rawKey); nk != "" {
			s.disabledNodes[nk] = true
		}
	}
	now := time.Now()
	nowISO := now.UTC().Format(time.RFC3339)
	recovered := false
	for _, t := range file.Tasks {
		if strings.TrimSpace(t.ID) == "" {
			continue
		}
		if t.State == StateDispatching {
			recovered = true
			if t.RemoteTaskID != "" && t.AssignedNode != "" {
				t.State = StateRunning
			} else {
				t.State = StatePending
				t.AssignedNode = ""
				t.AssignedNodeName = ""
				t.AssignedProvider = ""
				t.AssignedGPU = ""
				t.RemoteTaskID = ""
				t.DispatchedAt = ""
				t.WaitReason = "服务重启后重新排队"
				t.UpdatedAt = nowISO
			}
		}
		enrichManagedTaskTiming(&t, now)
		s.tasks[t.ID] = t
	}
	s.lastBytes = data
	if recovered {
		evicted, hook := s.trimAndPersistLocked()
		if hook != nil && len(evicted) > 0 {
			hook(evicted)
		}
	}
}

// List returns a snapshot copy of all ManagedTasks sorted newest first.
func (s *TaskPoolStore) List() []ManagedTask {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	out := make([]ManagedTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		cp := cloneManagedTask(t)
		enrichManagedTaskTiming(&cp, now)
		out = append(out, cp)
	}
	sortManagedTasksForList(out)
	return out
}

// Get returns a copy of a single ManagedTask by ID.
func (s *TaskPoolStore) Get(id string) (ManagedTask, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return ManagedTask{}, false
	}
	cp := cloneManagedTask(t)
	enrichManagedTaskTiming(&cp, time.Now())
	return cp, true
}

// AddBatch inserts one or more new ManagedTasks, assigning sequential QueueOrders.
func (s *TaskPoolStore) AddBatch(tasks []ManagedTask) []ManagedTask {
	s.mu.Lock()

	maxOrder := 0
	for _, existing := range s.tasks {
		if (existing.State == StatePending || existing.State == StatePaused) && existing.QueueOrder > maxOrder {
			maxOrder = existing.QueueOrder
		}
	}

	now := time.Now()
	out := make([]ManagedTask, 0, len(tasks))
	for i := range tasks {
		t := cloneManagedTask(tasks[i])
		if t.QueueOrder <= 0 {
			maxOrder++
			t.QueueOrder = maxOrder
		} else if t.QueueOrder > maxOrder {
			maxOrder = t.QueueOrder
		}
		enrichManagedTaskTiming(&t, now)
		s.tasks[t.ID] = t
		out = append(out, cloneManagedTask(t))
	}
	evicted, hook := s.trimAndPersistLocked()
	s.mu.Unlock()
	if hook != nil && len(evicted) > 0 {
		hook(evicted)
	}
	return out
}

// Update atomically mutates a single ManagedTask by ID and persists changes.
func (s *TaskPoolStore) Update(id string, fn func(*ManagedTask) error) (ManagedTask, error) {
	s.mu.Lock()

	cur, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return ManagedTask{}, fmt.Errorf("未找到任务 %q", id)
	}
	cand := cloneManagedTask(cur)
	if err := fn(&cand); err != nil {
		s.mu.Unlock()
		return ManagedTask{}, err
	}
	enrichManagedTaskTiming(&cand, time.Now())
	s.tasks[id] = cand
	evicted, hook := s.trimAndPersistLocked()
	res := cloneManagedTask(cand)
	s.mu.Unlock()
	if hook != nil && len(evicted) > 0 {
		hook(evicted)
	}
	return res, nil
}

// UpdateIfExists mutates a task if present; returns (task, true) if found.
func (s *TaskPoolStore) UpdateIfExists(id string, fn func(*ManagedTask) bool) (ManagedTask, bool) {
	s.mu.Lock()

	cur, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return ManagedTask{}, false
	}
	cand := cloneManagedTask(cur)
	changed := fn(&cand)
	if !changed {
		enrichManagedTaskTiming(&cand, time.Now())
		s.mu.Unlock()
		return cand, true
	}
	enrichManagedTaskTiming(&cand, time.Now())
	s.tasks[id] = cand
	evicted, hook := s.trimAndPersistLocked()
	res := cloneManagedTask(cand)
	s.mu.Unlock()
	if hook != nil && len(evicted) > 0 {
		hook(evicted)
	}
	return res, true
}

// Delete removes a ManagedTask from local storage.
func (s *TaskPoolStore) Delete(id string) (ManagedTask, bool) {
	s.mu.Lock()
	cur, ok := s.tasks[id]
	if !ok {
		s.mu.Unlock()
		return ManagedTask{}, false
	}
	delete(s.tasks, id)
	evicted, hook := s.trimAndPersistLocked()
	res := cloneManagedTask(cur)
	s.mu.Unlock()
	if hook != nil && len(evicted) > 0 {
		hook(evicted)
	}
	return res, true
}

// ReorderPending applies an explicit queue ordering for pending/paused tasks.
func (s *TaskPoolStore) ReorderPending(taskIDs []string) ([]string, error) {
	s.mu.Lock()

	var pending []ManagedTask
	pendingMap := make(map[string]ManagedTask)
	for _, t := range s.tasks {
		if t.State == StatePending || t.State == StatePaused {
			pending = append(pending, t)
			pendingMap[t.ID] = t
		}
	}
	if len(pending) == 0 {
		s.mu.Unlock()
		return []string{}, nil
	}
	sortPendingQueue(pending)

	seen := make(map[string]struct{}, len(pending))
	ordered := make([]string, 0, len(pending))
	for _, id := range taskIDs {
		id = strings.TrimSpace(id)
		if _, ok := pendingMap[id]; !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ordered = append(ordered, id)
	}
	for _, t := range pending {
		if _, ok := seen[t.ID]; !ok {
			ordered = append(ordered, t.ID)
		}
	}

	nowISO := time.Now().UTC().Format(time.RFC3339)
	for idx, id := range ordered {
		t := s.tasks[id]
		t.QueueOrder = idx + 1
		t.UpdatedAt = nowISO
		s.tasks[id] = t
	}
	evicted, hook := s.trimAndPersistLocked()
	s.mu.Unlock()
	if hook != nil && len(evicted) > 0 {
		hook(evicted)
	}
	return ordered, nil
}

// PendingTasksOrdered returns pending tasks sorted by priority & QueueOrder.
func (s *TaskPoolStore) PendingTasksOrdered() []ManagedTask {
	s.mu.Lock()
	defer s.mu.Unlock()

	var out []ManagedTask
	for _, t := range s.tasks {
		if t.State == StatePending {
			out = append(out, cloneManagedTask(t))
		}
	}
	sortPendingQueue(out)
	return out
}

// ActiveTasks returns all running or dispatching ManagedTasks across all nodes.
func (s *TaskPoolStore) ActiveTasks() []ManagedTask {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	var out []ManagedTask
	for _, t := range s.tasks {
		if t.State == StateRunning || t.State == StateDispatching {
			cp := cloneManagedTask(t)
			enrichManagedTaskTiming(&cp, now)
			out = append(out, cp)
		}
	}
	return out
}

// RunningTasksForNode returns all running or dispatching tasks currently assigned to nodeKey.
func (s *TaskPoolStore) RunningTasksForNode(nodeKey string) []ManagedTask {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	want := canonicalSessionKey(nodeKey)
	var out []ManagedTask
	for _, t := range s.tasks {
		if t.State != StateRunning && t.State != StateDispatching {
			continue
		}
		if t.AssignedNode == nodeKey || (want != "" && canonicalSessionKey(t.AssignedNode) == want) {
			cp := cloneManagedTask(t)
			enrichManagedTaskTiming(&cp, now)
			out = append(out, cp)
		}
	}
	return out
}

// FindByRemote locates a ManagedTask assigned to nodeKey with matching remoteTaskID.
func (s *TaskPoolStore) FindByRemote(nodeKey, remoteTaskID string) (ManagedTask, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	want := canonicalSessionKey(nodeKey)
	matchesNode := func(nk string) bool {
		if nk == "" {
			return false
		}
		return nk == nodeKey || (want != "" && canonicalSessionKey(nk) == want)
	}

	for _, t := range s.tasks {
		if matchesNode(t.AssignedNode) && t.RemoteTaskID == remoteTaskID && (t.State == StateRunning || t.State == StateDispatching) {
			return cloneManagedTask(t), true
		}
	}
	for _, t := range s.tasks {
		if matchesNode(t.AssignedNode) && t.RemoteTaskID == remoteTaskID {
			return cloneManagedTask(t), true
		}
	}
	for _, t := range s.tasks {
		if t.State == StateSucceeded {
			continue
		}
		for _, att := range t.Attempts {
			if att.RemoteTaskID == remoteTaskID && matchesNode(att.NodeKey) {
				return cloneManagedTask(t), true
			}
		}
	}
	return ManagedTask{}, false
}

// NextQueueOrder returns the next queue order number beyond all currently pending/paused tasks.
func (s *TaskPoolStore) NextQueueOrder() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	maxOrder := 0
	for _, t := range s.tasks {
		if (t.State == StatePending || t.State == StatePaused) && t.QueueOrder > maxOrder {
			maxOrder = t.QueueOrder
		}
	}
	return maxOrder + 1
}

func sortPendingQueue(list []ManagedTask) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Priority != list[j].Priority {
			return list[i].Priority > list[j].Priority
		}
		oi := list[i].QueueOrder
		if oi <= 0 {
			oi = int(^uint(0) >> 1)
		}
		oj := list[j].QueueOrder
		if oj <= 0 {
			oj = int(^uint(0) >> 1)
		}
		if oi != oj {
			return oi < oj
		}
		ti := list[i].QueuedAt
		if ti == "" {
			ti = list[i].CreatedAt
		}
		tj := list[j].QueuedAt
		if tj == "" {
			tj = list[j].CreatedAt
		}
		if ti != tj {
			return ti < tj
		}
		return list[i].ID < list[j].ID
	})
}

func sortManagedTasksForList(list []ManagedTask) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].CreatedAt != list[j].CreatedAt {
			return list[i].CreatedAt > list[j].CreatedAt
		}
		return list[i].ID > list[j].ID
	})
}

func (s *TaskPoolStore) trimAndPersistLocked() ([]string, func([]string)) {
	var evicted []string
	if len(s.tasks) > maxPersistedPoolTasks {
		var terminal []ManagedTask
		for _, t := range s.tasks {
			if isManagedTerminalState(t.State) {
				terminal = append(terminal, t)
			}
		}
		// Evict oldest terminal tasks first
		sort.SliceStable(terminal, func(i, j int) bool {
			if terminal[i].CreatedAt != terminal[j].CreatedAt {
				return terminal[i].CreatedAt < terminal[j].CreatedAt
			}
			return terminal[i].ID < terminal[j].ID
		})
		excess := len(s.tasks) - maxPersistedPoolTasks
		for i := 0; i < len(terminal) && excess > 0; i++ {
			delete(s.tasks, terminal[i].ID)
			evicted = append(evicted, terminal[i].ID)
			excess--
		}
	}
	hook := s.onEvict

	all := make([]ManagedTask, 0, len(s.tasks))
	for _, t := range s.tasks {
		all = append(all, t)
	}
	sortManagedTasksForList(all)

	var disabledList []string
	if len(s.disabledNodes) > 0 {
		disabledList = make([]string, 0, len(s.disabledNodes))
		for k, v := range s.disabledNodes {
			if v {
				disabledList = append(disabledList, k)
			}
		}
		sort.Strings(disabledList)
	}

	if s.path == "" {
		return evicted, hook
	}
	payload, err := json.MarshalIndent(persistedTaskPoolFile{
		Version:       1,
		Tasks:         all,
		DisabledNodes: disabledList,
	}, "", "  ")
	if err != nil {
		return evicted, hook
	}
	payload = append(payload, '\n')
	if bytes.Equal(payload, s.lastBytes) {
		return evicted, hook
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return evicted, hook
	}
	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		return evicted, hook
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return evicted, hook
	}
	s.lastBytes = payload
	return evicted, hook
}

// IsNodeDispatchDisabled returns true if the canonical node key is manually disabled from receiving dispatches.
func (s *TaskPoolStore) IsNodeDispatchDisabled(nodeKey string) bool {
	if s == nil {
		return false
	}
	nk := inFlightKey(nodeKey)
	if nk == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.disabledNodes[nk]
}

// SetNodeDispatchDisabled marks or unmarks a node key as manually disabled from receiving dispatches and persists the state.
func (s *TaskPoolStore) SetNodeDispatchDisabled(nodeKey string, disabled bool) bool {
	if s == nil {
		return false
	}
	nk := inFlightKey(nodeKey)
	if nk == "" {
		return false
	}
	s.mu.Lock()
	if s.disabledNodes == nil {
		s.disabledNodes = make(map[string]bool)
	}
	cur := s.disabledNodes[nk]
	if cur == disabled {
		s.mu.Unlock()
		return false
	}
	if disabled {
		s.disabledNodes[nk] = true
	} else {
		delete(s.disabledNodes, nk)
	}
	evicted, hook := s.trimAndPersistLocked()
	s.mu.Unlock()
	if hook != nil && len(evicted) > 0 {
		hook(evicted)
	}
	return true
}

// ListDisabledNodes returns a sorted list of canonical node keys currently disabled from receiving dispatches.
func (s *TaskPoolStore) ListDisabledNodes() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.disabledNodes) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.disabledNodes))
	for k, v := range s.disabledNodes {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// ClearLastBytesForTest resets cached payload bytes (used in unit tests).
var _ = errors.New
