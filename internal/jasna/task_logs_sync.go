package jasna

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	taskLogSyncTimeout      = 25 * time.Second
	taskLogSyncErrorBackoff = 60 * time.Second
)

type taskLogSyncCall struct {
	done        chan struct{}
	poolTaskIDs map[string]struct{}
	err         error
}

func taskLogSyncDedupKey(session, remoteTaskID string) string {
	canon := canonicalSessionKey(session)
	if canon == "" {
		canon = strings.TrimSpace(session)
	}
	return canon + ":" + strings.TrimSpace(remoteTaskID)
}

func (m *Manager) hasRemoteExecutionChannel() bool {
	if m == nil {
		return false
	}
	return m.runner != nil || m.sshPool != nil || m.transport != nil
}

// HasSyncedManagedTaskLog reports whether a local log archive exists for managedTaskID.
func (m *Manager) HasSyncedManagedTaskLog(managedTaskID string) bool {
	if m == nil || m.taskLogStore == nil {
		return false
	}
	return m.taskLogStore.HasManaged(managedTaskID)
}

// HasSyncedSessionTaskLog reports whether a local log archive exists for (session, remoteTaskID).
func (m *Manager) HasSyncedSessionTaskLog(session, remoteTaskID string) bool {
	if m == nil || m.taskLogStore == nil {
		return false
	}
	return m.taskLogStore.HasSessionTask(session, remoteTaskID)
}

func (m *Manager) findPoolTaskIDForRemote(session, remoteTaskID string) string {
	if m == nil || m.poolStore == nil || session == "" || remoteTaskID == "" {
		return ""
	}
	if mt, ok := m.poolStore.FindByRemote(session, remoteTaskID); ok {
		return mt.ID
	}
	return ""
}

func (m *Manager) persistSyncedTaskLog(poolTaskID, session, remoteTaskID, rawLog string) {
	if m == nil || m.taskLogStore == nil {
		return
	}
	cleaned, saved := m.taskLogStore.SaveBoth(poolTaskID, session, remoteTaskID, rawLog)
	if !saved || poolTaskID == "" || m.poolStore == nil {
		return
	}
	excerpt := buildManagedLogExcerpt(cleaned)
	if excerpt == "" {
		return
	}
	m.poolStore.UpdateIfExists(poolTaskID, func(t *ManagedTask) bool {
		if !isManagedTerminalState(t.State) {
			return false
		}
		if remoteTaskID != "" && t.RemoteTaskID != "" && t.RemoteTaskID != remoteTaskID {
			return false
		}
		if t.LogExcerpt == excerpt {
			return false
		}
		t.LogExcerpt = excerpt
		return true
	})
}

// ClearSyncedTaskLog removes archived logs and sync backoff state when a task is deleted or retried.
func (m *Manager) ClearSyncedTaskLog(poolTaskID, session, remoteTaskID string) {
	if m == nil {
		return
	}
	if m.taskLogStore != nil {
		if poolTaskID != "" {
			m.taskLogStore.DeleteManaged(poolTaskID)
		}
		if session != "" && remoteTaskID != "" {
			m.taskLogStore.DeleteSessionTask(session, remoteTaskID)
		}
	}
	if session != "" && remoteTaskID != "" {
		dedupKey := taskLogSyncDedupKey(session, remoteTaskID)
		m.mu.Lock()
		delete(m.taskLogSyncRetryAfter, dedupKey)
		m.mu.Unlock()
	}
}

// SyncTaskLogAsync triggers non-blocking local archival of a terminal task's full remote log.
func (m *Manager) SyncTaskLogAsync(poolTaskID, session, remoteTaskID string) {
	_ = m.startTaskLogSync(poolTaskID, session, remoteTaskID, false)
}

func (m *Manager) startTaskLogSync(poolTaskID, session, remoteTaskID string, bypassBackoff bool) *taskLogSyncCall {
	if m == nil || m.taskLogStore == nil {
		return nil
	}
	poolTaskID = strings.TrimSpace(poolTaskID)
	session = strings.TrimSpace(session)
	remoteTaskID = strings.TrimSpace(remoteTaskID)
	if session == "" || remoteTaskID == "" || remoteTaskID == "deploy" || !reTaskID.MatchString(remoteTaskID) {
		return nil
	}

	// Fast local copy path: reuse existing session archive without touching the remote node.
	if poolTaskID != "" && !m.taskLogStore.HasManaged(poolTaskID) && m.taskLogStore.HasSessionTask(session, remoteTaskID) {
		if existing, ok := m.taskLogStore.LoadSessionTask(session, remoteTaskID, LogTailAll); ok {
			m.persistSyncedTaskLog(poolTaskID, "", remoteTaskID, existing)
			return nil
		}
	}

	hasManaged := poolTaskID == "" || m.taskLogStore.HasManaged(poolTaskID)
	hasSession := m.taskLogStore.HasSessionTask(session, remoteTaskID)
	if hasManaged && hasSession {
		return nil
	}

	if !m.hasRemoteExecutionChannel() || m.requireOnlineSession(session) != nil {
		return nil
	}

	dedupKey := taskLogSyncDedupKey(session, remoteTaskID)
	now := time.Now()

	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return nil
	}
	if m.taskLogSyncInflight == nil {
		m.taskLogSyncInflight = make(map[string]*taskLogSyncCall)
	}
	if m.taskLogSyncRetryAfter == nil {
		m.taskLogSyncRetryAfter = make(map[string]time.Time)
	}
	if existing, ok := m.taskLogSyncInflight[dedupKey]; ok {
		if poolTaskID != "" {
			if existing.poolTaskIDs == nil {
				existing.poolTaskIDs = make(map[string]struct{})
			}
			existing.poolTaskIDs[poolTaskID] = struct{}{}
		}
		m.mu.Unlock()
		return existing
	}
	if !bypassBackoff {
		if until, cooling := m.taskLogSyncRetryAfter[dedupKey]; cooling && now.Before(until) {
			m.mu.Unlock()
			return nil
		}
	}
	call := &taskLogSyncCall{
		done:        make(chan struct{}),
		poolTaskIDs: make(map[string]struct{}),
	}
	if poolTaskID != "" {
		call.poolTaskIDs[poolTaskID] = struct{}{}
	}
	m.taskLogSyncInflight[dedupKey] = call
	m.mu.Unlock()

	launched := m.GoBackground(func(bgCtx context.Context) {
		var syncErr error
		defer func() {
			if r := recover(); r != nil {
				syncErr = fmt.Errorf("sync panic: %v", r)
			}
			m.mu.Lock()
			if cur, ok := m.taskLogSyncInflight[dedupKey]; ok && cur == call {
				delete(m.taskLogSyncInflight, dedupKey)
			}
			if syncErr != nil {
				if m.taskLogSyncRetryAfter == nil {
					m.taskLogSyncRetryAfter = make(map[string]time.Time)
				}
				m.taskLogSyncRetryAfter[dedupKey] = time.Now().Add(taskLogSyncErrorBackoff)
			} else {
				delete(m.taskLogSyncRetryAfter, dedupKey)
			}
			call.err = syncErr
			m.mu.Unlock()
			close(call.done)
		}()

		if m.taskLogSyncSem != nil {
			select {
			case m.taskLogSyncSem <- struct{}{}:
				defer func() { <-m.taskLogSyncSem }()
			case <-bgCtx.Done():
				syncErr = bgCtx.Err()
				return
			}
		}

		syncCtx, cancel := context.WithTimeout(bgCtx, taskLogSyncTimeout)
		defer cancel()

		res, err := m.fetchRemoteTaskLogs(syncCtx, session, remoteTaskID, LogTailAll)
		if err != nil {
			syncErr = err
			return
		}
		if res == nil || strings.TrimSpace(res.LogText) == "" {
			syncErr = errors.New("empty remote task log")
			return
		}

		m.mu.Lock()
		poolIDs := make([]string, 0, len(call.poolTaskIDs))
		for pid := range call.poolTaskIDs {
			poolIDs = append(poolIDs, pid)
		}
		m.mu.Unlock()

		if len(poolIDs) == 0 {
			if pid := m.findPoolTaskIDForRemote(session, remoteTaskID); pid != "" {
				poolIDs = append(poolIDs, pid)
			}
		}
		if len(poolIDs) == 0 {
			m.persistSyncedTaskLog("", session, remoteTaskID, res.LogText)
			return
		}
		for idx, pid := range poolIDs {
			sess := ""
			if idx == 0 {
				sess = session
			}
			m.persistSyncedTaskLog(pid, sess, remoteTaskID, res.LogText)
		}
	})
	if !launched {
		m.mu.Lock()
		if cur, ok := m.taskLogSyncInflight[dedupKey]; ok && cur == call {
			delete(m.taskLogSyncInflight, dedupKey)
		}
		call.err = errors.New("Jasna 服务已停止")
		m.mu.Unlock()
		close(call.done)
		return nil
	}
	return call
}

type terminalLogTarget struct {
	poolTaskID   string
	remoteTaskID string
}

// SyncTerminalTaskLogsForNode blocks (up to ctx deadline) to persist unsynced terminal task logs
// for session before the device is stopped, released, or deleted.
func (m *Manager) SyncTerminalTaskLogsForNode(ctx context.Context, session string) {
	if m == nil || m.taskLogStore == nil || session == "" {
		return
	}
	if !m.hasRemoteExecutionChannel() || m.requireOnlineSession(session) != nil {
		return
	}
	wantCanon := canonicalSessionKey(session)
	matchesNode := func(nk string) bool {
		if nk == "" {
			return false
		}
		if nk == session {
			return true
		}
		return wantCanon != "" && canonicalSessionKey(nk) == wantCanon
	}

	seenRemote := make(map[string]struct{})
	var targets []terminalLogTarget

	if m.poolStore != nil {
		for _, mt := range m.poolStore.List() {
			if !isManagedTerminalState(mt.State) || mt.RemoteTaskID == "" || !matchesNode(mt.AssignedNode) {
				continue
			}
			if m.taskLogStore.HasManaged(mt.ID) && m.taskLogStore.HasSessionTask(session, mt.RemoteTaskID) {
				seenRemote[mt.RemoteTaskID] = struct{}{}
				continue
			}
			seenRemote[mt.RemoteTaskID] = struct{}{}
			targets = append(targets, terminalLogTarget{poolTaskID: mt.ID, remoteTaskID: mt.RemoteTaskID})
		}
	}

	if ov := m.cachedOverviewClone(session); ov != nil {
		for _, rt := range ov.Tasks {
			if rt.LocalOnly || !isTerminalStage(rt.Stage) || rt.ID == "" {
				continue
			}
			if _, ok := seenRemote[rt.ID]; ok {
				continue
			}
			if m.taskLogStore.HasSessionTask(session, rt.ID) && (rt.PoolTaskID == "" || m.taskLogStore.HasManaged(rt.PoolTaskID)) {
				continue
			}
			seenRemote[rt.ID] = struct{}{}
			targets = append(targets, terminalLogTarget{poolTaskID: rt.PoolTaskID, remoteTaskID: rt.ID})
		}
	}

	if len(targets) == 0 {
		return
	}

	var calls []*taskLogSyncCall
	for _, tgt := range targets {
		if call := m.startTaskLogSync(tgt.poolTaskID, session, tgt.remoteTaskID, true); call != nil {
			calls = append(calls, call)
		}
	}
	if len(calls) == 0 {
		return
	}

	if ctx == nil {
		ctx = context.Background()
	}
	for _, call := range calls {
		select {
		case <-call.done:
		case <-ctx.Done():
			return
		}
	}
}

// SyncTerminalTaskLogsForAllNodes concurrently syncs unsynced terminal task logs across all known sessions.
func (m *Manager) SyncTerminalTaskLogsForAllNodes(ctx context.Context) {
	if m == nil || m.taskLogStore == nil || !m.hasRemoteExecutionChannel() {
		return
	}
	sessionMap := make(map[string]string) // canon -> preferred session key
	addSess := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		ck := canonicalSessionKey(s)
		if ck == "" {
			ck = s
		}
		if _, exists := sessionMap[ck]; !exists {
			sessionMap[ck] = s
		}
	}

	if m.poolStore != nil {
		for _, mt := range m.poolStore.List() {
			if !isManagedTerminalState(mt.State) || mt.AssignedNode == "" || mt.RemoteTaskID == "" {
				continue
			}
			if m.taskLogStore.HasManaged(mt.ID) && m.taskLogStore.HasSessionTask(mt.AssignedNode, mt.RemoteTaskID) {
				continue
			}
			addSess(mt.AssignedNode)
		}
	}

	m.mu.Lock()
	for sess, ce := range m.overviewCache {
		if ce.data == nil {
			continue
		}
		for _, rt := range ce.data.Tasks {
			if rt.LocalOnly || !isTerminalStage(rt.Stage) || rt.ID == "" {
				continue
			}
			if !m.taskLogStore.HasSessionTask(sess, rt.ID) || (rt.PoolTaskID != "" && !m.taskLogStore.HasManaged(rt.PoolTaskID)) {
				addSess(sess)
				break
			}
		}
	}
	m.mu.Unlock()

	if len(sessionMap) == 0 {
		return
	}

	if ctx == nil {
		ctx = context.Background()
	}
	var wg sync.WaitGroup
	for _, sess := range sessionMap {
		wg.Add(1)
		go func(nodeKey string) {
			defer wg.Done()
			m.SyncTerminalTaskLogsForNode(ctx, nodeKey)
		}(sess)
	}
	wg.Wait()
}

func staticTaskLogsStream(res *TaskLogsResponse) <-chan LogStreamEvent {
	ch := make(chan LogStreamEvent, 1)
	if res != nil {
		ch <- LogStreamEvent{Type: "done", TaskLogs: res}
	}
	close(ch)
	return ch
}

func (m *Manager) isTaskActiveInOverview(session, taskID string) bool {
	if m == nil || session == "" || taskID == "" {
		return false
	}
	ov := m.cachedOverviewClone(session)
	if ov == nil {
		return false
	}
	for _, rt := range ov.Tasks {
		if rt.ID == taskID && !rt.LocalOnly && isRemoteTaskActive(rt) {
			return true
		}
	}
	return false
}

func (m *Manager) loadLocalSessionTaskLogs(session, taskID string, tailLines int) (*TaskLogsResponse, bool) {
	if m == nil || m.taskLogStore == nil || session == "" || taskID == "" || taskID == "deploy" {
		return nil, false
	}
	tailLines = NormalizeLogTailLines(tailLines)

	logText, ok := m.taskLogStore.LoadSessionTask(session, taskID, tailLines)
	var matchedMT *ManagedTask
	if !ok && m.poolStore != nil {
		if mt, found := m.poolStore.FindByRemote(session, taskID); found {
			matchedMT = &mt
			if mtLog, mtOK := m.taskLogStore.LoadManaged(mt.ID, tailLines); mtOK {
				logText = mtLog
				ok = true
			} else if strings.TrimSpace(mt.LogExcerpt) != "" {
				logText = ClampTailLogText(mt.LogExcerpt, tailLines)
				ok = strings.TrimSpace(logText) != ""
			}
		}
	}
	if !ok {
		return nil, false
	}

	res := &TaskLogsResponse{
		TaskID:    taskID,
		TmuxAlive: false,
		LogText:   logText,
	}
	if m.taskStore != nil {
		if ts, tsOK := m.taskStore.Get(session, taskID); tsOK {
			res.Stage = ts.Stage
			res.Progress = ts.Progress
			res.ProgressText = ts.ProgressText
		}
	}
	if res.Stage == "" {
		if matchedMT == nil && m.poolStore != nil {
			if mt, found := m.poolStore.FindByRemote(session, taskID); found {
				matchedMT = &mt
			}
		}
		if matchedMT != nil {
			res.Stage = matchedMT.Stage
			if res.Stage == "" {
				res.Stage = string(matchedMT.State)
			}
			res.Progress = matchedMT.Progress
			res.ProgressText = matchedMT.ProgressText
		}
	}
	if res.Stage == "succeeded" && res.Progress == 0 {
		res.Progress = 100
	}
	return res, true
}

// GetTaskLogs returns the latest log tail and live tmux pane screen capture for `deploy` or a `jasna_*` task,
// automatically serving locally archived logs for terminal tasks when the node is offline or removed.
func (m *Manager) GetTaskLogs(ctx context.Context, session, taskID string, tailLines int) (*TaskLogsResponse, error) {
	if !reTaskID.MatchString(taskID) {
		return nil, errors.New("无效的任务 ID")
	}
	tailLines = NormalizeLogTailLines(tailLines)

	if taskID == "deploy" {
		return m.fetchRemoteTaskLogs(ctx, session, taskID, tailLines)
	}

	onlineErr := m.requireOnlineSession(session)
	if onlineErr != nil {
		if localRes, ok := m.loadLocalSessionTaskLogs(session, taskID, tailLines); ok {
			return localRes, nil
		}
		return nil, onlineErr
	}

	if m.taskStore != nil && m.taskLogStore != nil && !m.isTaskActiveInOverview(session, taskID) {
		if ts, ok := m.taskStore.Get(session, taskID); ok && isTerminalStage(ts.Stage) && m.HasSyncedSessionTaskLog(session, taskID) {
			if localRes, ok := m.loadLocalSessionTaskLogs(session, taskID, tailLines); ok {
				return localRes, nil
			}
		}
	}

	res, err := m.fetchRemoteTaskLogs(ctx, session, taskID, tailLines)
	if err != nil {
		if localRes, ok := m.loadLocalSessionTaskLogs(session, taskID, tailLines); ok {
			return localRes, nil
		}
		return nil, err
	}
	if res != nil && !res.TmuxAlive && isTerminalTaskStage(res.Stage) {
		if strings.TrimSpace(res.LogText) != "" {
			poolTaskID := m.findPoolTaskIDForRemote(session, taskID)
			if tailLines == LogTailAll {
				m.persistSyncedTaskLog(poolTaskID, session, taskID, res.LogText)
			} else {
				m.SyncTaskLogAsync(poolTaskID, session, taskID)
			}
		} else if localRes, ok := m.loadLocalSessionTaskLogs(session, taskID, tailLines); ok {
			if res.Stage != "" {
				localRes.Stage = res.Stage
			}
			if res.Progress > 0 {
				localRes.Progress = res.Progress
			}
			if res.ProgressText != "" {
				localRes.ProgressText = res.ProgressText
			}
			return localRes, nil
		}
	}
	return res, nil
}

func buildManagedFallbackLogsResponse(t ManagedTask, logText string) *TaskLogsResponse {
	stage := t.Stage
	if stage == "" {
		stage = string(t.State)
	}
	progress := t.Progress
	if t.State == StateSucceeded && progress == 0 {
		progress = 100
	}
	return &TaskLogsResponse{
		TaskID:       t.ID,
		TmuxAlive:    false,
		Stage:        stage,
		Progress:     progress,
		ProgressText: t.ProgressText,
		LogText:      logText,
	}
}

// GetManagedTaskLogs fetches logs from the assigned node or from local persistent archives for completed tasks.
func (m *Manager) GetManagedTaskLogs(ctx context.Context, id string, tailLines int) (*TaskLogsResponse, error) {
	tailLines = NormalizeLogTailLines(tailLines)
	t, ok := m.GetManagedTask(id)
	if !ok {
		return nil, fmt.Errorf("未找到任务 %q", id)
	}

	if isManagedTerminalState(t.State) {
		if m.taskLogStore != nil {
			if archived, ok := m.taskLogStore.LoadManaged(t.ID, tailLines); ok {
				return buildManagedFallbackLogsResponse(t, archived), nil
			}
			if t.AssignedNode != "" && t.RemoteTaskID != "" {
				if archived, ok := m.taskLogStore.LoadSessionTask(t.AssignedNode, t.RemoteTaskID, tailLines); ok {
					if full, fullOK := m.taskLogStore.LoadSessionTask(t.AssignedNode, t.RemoteTaskID, LogTailAll); fullOK {
						m.persistSyncedTaskLog(t.ID, "", t.RemoteTaskID, full)
					}
					return buildManagedFallbackLogsResponse(t, archived), nil
				}
			}
		}
		if t.AssignedNode != "" && t.RemoteTaskID != "" && m.requireOnlineSession(t.AssignedNode) == nil {
			res, err := m.fetchRemoteTaskLogs(ctx, t.AssignedNode, t.RemoteTaskID, tailLines)
			if err == nil && res != nil && strings.TrimSpace(res.LogText) != "" {
				if !res.TmuxAlive && isTerminalTaskStage(res.Stage) {
					if tailLines == LogTailAll {
						m.persistSyncedTaskLog(t.ID, t.AssignedNode, t.RemoteTaskID, res.LogText)
					} else {
						m.SyncTaskLogAsync(t.ID, t.AssignedNode, t.RemoteTaskID)
					}
				}
				return res, nil
			}
		}
		logText := ClampTailLogText(t.LogExcerpt, tailLines)
		if strings.TrimSpace(logText) == "" && t.Error != "" {
			logText = "[错误摘要] " + t.Error
		}
		return buildManagedFallbackLogsResponse(t, logText), nil
	}

	if t.AssignedNode != "" && t.RemoteTaskID != "" {
		res, err := m.GetTaskLogs(ctx, t.AssignedNode, t.RemoteTaskID, tailLines)
		if err == nil {
			return res, nil
		}
		if t.State == StateRunning || t.State == StateDispatching {
			return nil, err
		}
	}

	var logText string
	if m.taskLogStore != nil {
		if archived, ok := m.taskLogStore.LoadManaged(t.ID, tailLines); ok {
			logText = archived
		}
	}
	if strings.TrimSpace(logText) == "" {
		logText = ClampTailLogText(t.LogExcerpt, tailLines)
	}
	if strings.TrimSpace(logText) == "" && t.Error != "" {
		logText = "[错误摘要] " + t.Error
	}
	return buildManagedFallbackLogsResponse(t, logText), nil
}

// SubscribeManagedTaskLogs streams live logs from the task's assigned node,
// or immediately emits a terminal `done` event backed by local archives for completed/offline tasks.
func (m *Manager) SubscribeManagedTaskLogs(ctx context.Context, id string, tailLines int) (<-chan LogStreamEvent, error) {
	tailLines = NormalizeLogTailLines(tailLines)
	t, ok := m.GetManagedTask(id)
	if !ok {
		return nil, fmt.Errorf("未找到任务 %q", id)
	}
	if isManagedTerminalState(t.State) ||
		t.AssignedNode == "" ||
		t.RemoteTaskID == "" ||
		((t.State == StatePending || t.State == StatePaused) && m.requireOnlineSession(t.AssignedNode) != nil) {
		res, err := m.GetManagedTaskLogs(ctx, id, tailLines)
		if err != nil {
			return nil, err
		}
		return staticTaskLogsStream(res), nil
	}
	return m.SubscribeTaskLogs(ctx, t.AssignedNode, t.RemoteTaskID, tailLines)
}
