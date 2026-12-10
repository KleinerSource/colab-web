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

const maxPersistedTasks = 500

type persistedTasksFile struct {
	Version int          `json:"version"`
	Tasks   []TaskStatus `json:"tasks"`
}

// TaskStore persists Jasna task metadata, timestamps, and durations in a local JSON file
// so task history and timing survive Colab VM resets or /tmp cleanup.
type TaskStore struct {
	mu        sync.Mutex
	path      string
	tasks     map[string]TaskStatus // session:taskID -> TaskStatus
	lastBytes []byte
}

// NewTaskStore loads persisted Jasna tasks from filePath (or runs in-memory if filePath is empty).
func NewTaskStore(filePath string) *TaskStore {
	s := &TaskStore{
		path:  strings.TrimSpace(filePath),
		tasks: make(map[string]TaskStatus),
	}
	s.load()
	return s
}

func (s *TaskStore) load() {
	if s.path == "" {
		return
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		return
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return
	}
	var file persistedTasksFile
	if err := json.Unmarshal(data, &file); err != nil {
		return
	}
	now := time.Now()
	for _, t := range file.Tasks {
		if t.ID == "" || t.Session == "" {
			continue
		}
		if !taskHasStagingStage(&t) {
			t.Stages = stripLegacyDownloadingStage(t.Stages)
		}
		EnrichTaskTiming(&t, now)
		s.tasks[taskStoreKey(t.Session, t.ID)] = t
	}
	s.lastBytes = data
}

func stripLegacyDownloadingStage(stages []StageStep) []StageStep {
	if len(stages) == 0 {
		return stages
	}
	out := make([]StageStep, 0, len(stages))
	for _, st := range stages {
		if st.Key == "downloading" {
			continue
		}
		out = append(out, st)
	}
	return out
}

func taskStoreKey(session, taskID string) string {
	return session + ":" + taskID
}

func isTerminalStage(stage string) bool {
	return stage == "succeeded" || stage == "failed" || stage == "cancelled"
}

func parseTaskTimestamp(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts, true
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts, true
	}
	return time.Time{}, false
}

// EnrichTaskTiming backfills missing started_at/finished_at values and calculates duration_sec.
func EnrichTaskTiming(t *TaskStatus, now time.Time) {
	if t == nil {
		return
	}
	if t.Stage == "waiting" {
		t.DurationSec = 0
		return
	}
	if t.StartedAt == "" && t.CreatedAt != "" {
		t.StartedAt = t.CreatedAt
	}
	if t.CreatedAt == "" && t.StartedAt != "" {
		t.CreatedAt = t.StartedAt
	}

	terminal := isTerminalStage(t.Stage)
	if terminal && t.FinishedAt == "" {
		if t.UpdatedAt != "" {
			t.FinishedAt = t.UpdatedAt
		} else {
			t.FinishedAt = now.UTC().Format(time.RFC3339)
		}
	}

	start, okStart := parseTaskTimestamp(t.StartedAt)
	if !okStart {
		start, okStart = parseTaskTimestamp(t.CreatedAt)
	}
	if !okStart {
		t.DurationSec = 0
		return
	}

	end := now
	if terminal {
		if fin, okFin := parseTaskTimestamp(t.FinishedAt); okFin {
			end = fin
		}
	}
	sec := int64(end.Sub(start).Seconds())
	if sec < 0 {
		sec = 0
	}
	t.DurationSec = sec
}

// FormatDurationCN formats seconds into a compact Chinese duration string (e.g. "12分34秒").
func FormatDurationCN(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		return fmt.Sprintf("%d秒", sec)
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d小时%d分%d秒", h, m, s)
	}
	return fmt.Sprintf("%d分%d秒", m, s)
}

// TerminalStages returns a map of "canonicalSession:taskID" -> stage for already-terminal persisted tasks.
func (s *TaskStore) TerminalStages() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string)
	for key, t := range s.tasks {
		if isTerminalStage(t.Stage) {
			normKey := key
			if t.Session != "" && t.ID != "" {
				normKey = canonicalSessionKey(t.Session) + ":" + t.ID
			}
			out[normKey] = t.Stage
		}
	}
	return out
}

// Get returns a locally persisted TaskStatus for (session, taskID) if present.
func (s *TaskStore) Get(session, taskID string) (TaskStatus, bool) {
	if s == nil || session == "" || taskID == "" {
		return TaskStatus{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if t, ok := s.tasks[taskStoreKey(session, taskID)]; ok {
		EnrichTaskTiming(&t, time.Now())
		return t, true
	}
	wantCanon := canonicalSessionKey(session)
	if wantCanon != "" {
		for _, t := range s.tasks {
			if t.ID == taskID && canonicalSessionKey(t.Session) == wantCanon {
				EnrichTaskTiming(&t, time.Now())
				return t, true
			}
		}
	}
	return TaskStatus{}, false
}

// Upsert merges and persists a single Jasna task status record.
func (s *TaskStore) Upsert(task TaskStatus) {
	if task.ID == "" || task.Session == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := taskStoreKey(task.Session, task.ID)
	if prev, ok := s.tasks[key]; ok {
		task = mergePrevTiming(prev, task)
	}
	EnrichTaskTiming(&task, time.Now())
	s.tasks[key] = task
	s.trimAndPersistLocked()
}

// MarkCancelled updates a locally stored task record immediately when cancelled by the user.
func (s *TaskStore) MarkCancelled(session, taskID string, now time.Time) {
	if session == "" || taskID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := taskStoreKey(session, taskID)
	t, ok := s.tasks[key]
	if !ok {
		return
	}
	nowStr := now.UTC().Format(time.RFC3339)
	t.Stage = "cancelled"
	t.TmuxAlive = false
	t.Resumable = !t.LocalOnly
	t.Error = "用户手动取消"
	t.UpdatedAt = nowStr
	t.FinishedAt = nowStr
	for i := range t.Items {
		st := t.Items[i].Stage
		if isProcessingFamilyStage(st) || st == "uploading" {
			t.Items[i].Stage = "cancelled"
			t.Items[i].Error = "用户手动取消"
			t.Items[i].FinishedAt = nowStr
		}
	}
	if len(t.Items) > 0 {
		completed := 0
		failed := 0
		for _, it := range t.Items {
			switch it.Stage {
			case "succeeded":
				completed++
			case "failed", "cancelled":
				failed++
			}
		}
		t.CompletedItems = completed
		t.FailedItems = failed
	}
	EnrichTaskTiming(&t, now)
	s.tasks[key] = t
	s.trimAndPersistLocked()
}

// UpdateWaitingOrders updates persisted queue_order/queue_position for waiting tasks in a session.
func (s *TaskStore) UpdateWaitingOrders(session string, orderMap map[string]int) {
	if session == "" || len(orderMap) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for key, t := range s.tasks {
		if t.Session != session || t.Stage != "waiting" || t.LocalOnly {
			continue
		}
		if ord, ok := orderMap[t.ID]; ok {
			t.QueueOrder = ord
			t.QueuePosition = ord
			s.tasks[key] = t
			changed = true
		}
	}
	if changed {
		s.trimAndPersistLocked()
	}
}

// UpdateTasksUploadConfig updates persisted upload destination metadata for active/waiting tasks in a session.
func (s *TaskStore) UpdateTasksUploadConfig(session string, taskIDs []string, autoUpload bool, uploadMode, driveDest, localCopyDir, uploadSuffix string) {
	if session == "" || len(taskIDs) == 0 {
		return
	}
	idSet := make(map[string]struct{}, len(taskIDs))
	for _, id := range taskIDs {
		if id != "" {
			idSet[id] = struct{}{}
		}
	}
	if len(idSet) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	for id := range idSet {
		key := taskStoreKey(session, id)
		t, ok := s.tasks[key]
		if !ok {
			continue
		}
		t.AutoUpload = autoUpload
		t.UploadMode = uploadMode
		t.DriveDest = driveDest
		t.LocalCopyDir = localCopyDir
		t.UploadSuffix = uploadSuffix
		s.tasks[key] = t
		changed = true
	}
	if changed {
		s.trimAndPersistLocked()
	}
}

type taskPoolLink struct {
	PoolTaskID string
	Session    string
	TaskID     string
}

// PoolTaskLinks returns all persisted session task records that carry a PoolTaskID link.
func (s *TaskStore) PoolTaskLinks() []taskPoolLink {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []taskPoolLink
	for _, t := range s.tasks {
		pid := strings.TrimSpace(t.PoolTaskID)
		sess := strings.TrimSpace(t.Session)
		tid := strings.TrimSpace(t.ID)
		if pid != "" && sess != "" && tid != "" {
			out = append(out, taskPoolLink{
				PoolTaskID: pid,
				Session:    sess,
				TaskID:     tid,
			})
		}
	}
	return out
}

// Delete removes a single task record from persisted local history for a session.
func (s *TaskStore) Delete(session, taskID string) bool {
	if session == "" || taskID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	key := taskStoreKey(session, taskID)
	if _, ok := s.tasks[key]; !ok {
		return false
	}
	delete(s.tasks, key)
	s.trimAndPersistLocked()
	return true
}

// MergeSessionTasks merges live remote tasks with persisted local history for a session.
// Remote tasks missing from the VM (e.g. after VM restart) are retained with local_only=true.
func (s *TaskStore) MergeSessionTasks(session string, remoteTasks []TaskStatus, now time.Time) []TaskStatus {
	s.mu.Lock()
	defer s.mu.Unlock()

	remoteByID := make(map[string]TaskStatus, len(remoteTasks))
	merged := make([]TaskStatus, 0, len(remoteTasks)+8)

	for _, rt := range remoteTasks {
		if rt.ID == "" {
			continue
		}
		if rt.Session == "" {
			rt.Session = session
		}
		rt.LocalOnly = false
		key := taskStoreKey(session, rt.ID)
		if prev, ok := s.tasks[key]; ok {
			rt = mergePrevTiming(prev, rt)
		}
		EnrichTaskTiming(&rt, now)
		s.tasks[key] = rt
		remoteByID[rt.ID] = rt
		merged = append(merged, rt)
	}

	for key, lt := range s.tasks {
		if lt.Session != session {
			continue
		}
		if _, seenRemote := remoteByID[lt.ID]; seenRemote {
			continue
		}
		lt.LocalOnly = true
		lt.TmuxAlive = false
		if !isTerminalStage(lt.Stage) {
			if lt.Stage != "" && lt.LastStage == "" {
				lt.LastStage = lt.Stage
			}
			lt.Stage = "failed"
			if lt.FinishedAt == "" {
				if lt.UpdatedAt != "" {
					lt.FinishedAt = lt.UpdatedAt
				} else {
					lt.FinishedAt = now.UTC().Format(time.RFC3339)
				}
			}
			if lt.Error == "" {
				lt.Error = "远端临时状态已清理（可能已重启设备）"
			}
			lt.Stages = BuildTaskStages(&lt, "")
		} else {
			if !taskHasStagingStage(&lt) {
				lt.Stages = stripLegacyDownloadingStage(lt.Stages)
			}
		}
		EnrichTaskTiming(&lt, now)
		s.tasks[key] = lt
		merged = append(merged, lt)
	}

	sortTasksNewestFirst(merged)
	s.trimAndPersistLocked()
	return merged
}

func mergePrevTiming(prev, next TaskStatus) TaskStatus {
	if next.PoolTaskID == "" {
		next.PoolTaskID = prev.PoolTaskID
	}
	if next.GPUIndex == "" {
		next.GPUIndex = prev.GPUIndex
	}
	if next.CreatedAt == "" {
		next.CreatedAt = prev.CreatedAt
	}
	if next.QueuedAt == "" {
		next.QueuedAt = prev.QueuedAt
	}
	if next.Stage == "waiting" {
		next.StartedAt = ""
	} else if next.StartedAt == "" {
		next.StartedAt = prev.StartedAt
	} else if prev.StartedAt != "" {
		if pts, okP := parseTaskTimestamp(prev.StartedAt); okP {
			if nts, okN := parseTaskTimestamp(next.StartedAt); okN && pts.Before(nts) {
				next.StartedAt = prev.StartedAt
			}
		}
	}
	if next.OutputPath == "" {
		next.OutputPath = prev.OutputPath
	}
	if next.RemotePath == "" {
		next.RemotePath = prev.RemotePath
	}
	if next.Upscale == "" {
		next.Upscale = prev.Upscale
	}
	if next.ModelLabel == "" {
		next.ModelLabel = prev.ModelLabel
	}
	if len(next.InputPaths) == 0 && len(prev.InputPaths) > 0 {
		next.InputPaths = prev.InputPaths
	}
	if next.InputDir == "" {
		next.InputDir = prev.InputDir
	}
	if next.OutputDir == "" {
		next.OutputDir = prev.OutputDir
	}
	if next.OutputPattern == "" {
		next.OutputPattern = prev.OutputPattern
	}
	if next.WorkDir == "" {
		next.WorkDir = prev.WorkDir
	}
	if next.TotalItems == 0 && prev.TotalItems > 0 {
		next.TotalItems = prev.TotalItems
	}
	if len(next.Items) == 0 && len(prev.Items) > 0 {
		next.Items = prev.Items
	} else if len(next.Items) > 0 && len(prev.Items) > 0 {
		next.Items = backfillTaskItemsMedia(prev.Items, next.Items)
	}
	if next.FileSizeBytes <= 0 && prev.FileSizeBytes > 0 {
		next.FileSizeBytes = prev.FileSizeBytes
	}
	if next.MediaDurationSec <= 0 && prev.MediaDurationSec > 0 {
		next.MediaDurationSec = prev.MediaDurationSec
	}
	if next.FrameCount <= 0 && prev.FrameCount > 0 {
		next.FrameCount = prev.FrameCount
	}
	if next.FPS <= 0 && prev.FPS > 0 {
		next.FPS = prev.FPS
	}
	if (next.VideoWidth <= 0 || next.VideoHeight <= 0) && prev.VideoWidth > 0 && prev.VideoHeight > 0 {
		next.VideoWidth = prev.VideoWidth
		next.VideoHeight = prev.VideoHeight
	}
	if next.BitrateBps <= 0 && prev.BitrateBps > 0 {
		next.BitrateBps = prev.BitrateBps
	}
	if prev.OutputMedia != nil {
		mergeOutputMediaInfo(&next.OutputMedia, prev.OutputMedia)
	}
	if next.ResumeCount == 0 && prev.ResumeCount > 0 {
		next.ResumeCount = prev.ResumeCount
	}
	return next
}

func backfillTaskItemsMedia(prev, next []TaskItemStatus) []TaskItemStatus {
	if len(next) == 0 || len(prev) == 0 {
		return next
	}
	byPath := make(map[string]TaskItemStatus, len(prev))
	for _, p := range prev {
		if k := strings.TrimSpace(p.InputPath); k != "" {
			byPath[k] = p
		}
	}
	out := append([]TaskItemStatus(nil), next...)
	for i := range out {
		var matched TaskItemStatus
		var ok bool
		if k := strings.TrimSpace(out[i].InputPath); k != "" {
			matched, ok = byPath[k]
		}
		if !ok && i < len(prev) {
			if out[i].InputPath == "" || prev[i].InputPath == "" || out[i].InputPath == prev[i].InputPath {
				matched = prev[i]
				ok = true
			}
		}
		if !ok {
			continue
		}
		if out[i].FileSizeBytes <= 0 && matched.FileSizeBytes > 0 {
			out[i].FileSizeBytes = matched.FileSizeBytes
		}
		if out[i].MediaDurationSec <= 0 && matched.MediaDurationSec > 0 {
			out[i].MediaDurationSec = matched.MediaDurationSec
		}
		if out[i].FrameCount <= 0 && matched.FrameCount > 0 {
			out[i].FrameCount = matched.FrameCount
		}
		if out[i].FPS <= 0 && matched.FPS > 0 {
			out[i].FPS = matched.FPS
		}
		if (out[i].VideoWidth <= 0 || out[i].VideoHeight <= 0) && matched.VideoWidth > 0 && matched.VideoHeight > 0 {
			out[i].VideoWidth = matched.VideoWidth
			out[i].VideoHeight = matched.VideoHeight
		}
		if out[i].BitrateBps <= 0 && matched.BitrateBps > 0 {
			out[i].BitrateBps = matched.BitrateBps
		}
		if matched.OutputMedia != nil {
			mergeOutputMediaInfo(&out[i].OutputMedia, matched.OutputMedia)
		}
	}
	return out
}

func sortTasksNewestFirst(list []TaskStatus) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].CreatedAt != list[j].CreatedAt {
			return list[i].CreatedAt > list[j].CreatedAt
		}
		return list[i].ID > list[j].ID
	})
}

func (s *TaskStore) trimAndPersistLocked() {
	all := make([]TaskStatus, 0, len(s.tasks))
	for _, t := range s.tasks {
		// Copy without volatile Stages slice before comparing/saving? Actually keeping Stages is helpful for local_only offline display.
		all = append(all, t)
	}
	sortTasksNewestFirst(all)
	if len(all) > maxPersistedTasks {
		for _, drop := range all[maxPersistedTasks:] {
			delete(s.tasks, taskStoreKey(drop.Session, drop.ID))
		}
		all = all[:maxPersistedTasks]
	}
	if s.path == "" {
		return
	}

	// Zero out volatile DurationSec on active tasks when comparing/serializing?
	// Keep computed DurationSec in memory, and only skip disk write if exact payload matches.
	payload, err := json.MarshalIndent(persistedTasksFile{
		Version: 1,
		Tasks:   all,
	}, "", "  ")
	if err != nil {
		return
	}
	payload = append(payload, '\n')
	if bytes.Equal(payload, s.lastBytes) {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return
	}
	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, payload, 0o600); err != nil {
		return
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	s.lastBytes = payload
}
