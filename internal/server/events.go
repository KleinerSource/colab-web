package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/jobs"
	"jasna-studio/internal/notify"
)

type globalEvent struct {
	Event string
	Data  any
}

type globalEventHub struct {
	mu   sync.Mutex
	subs map[chan globalEvent]struct{}
}

func newGlobalEventHub() *globalEventHub {
	return &globalEventHub{
		subs: make(map[chan globalEvent]struct{}),
	}
}

func (h *globalEventHub) subscribe() (<-chan globalEvent, func()) {
	ch := make(chan globalEvent, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, ch)
			h.mu.Unlock()
		})
	}
	return ch, unsub
}

func (h *globalEventHub) publish(event string, data any) {
	if h == nil {
		return
	}
	h.mu.Lock()
	targets := make([]chan globalEvent, 0, len(h.subs))
	for ch := range h.subs {
		targets = append(targets, ch)
	}
	h.mu.Unlock()

	evt := globalEvent{Event: event, Data: data}
	for _, ch := range targets {
		select {
		case ch <- evt:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- evt:
			default:
			}
		}
	}
}

func (s *Server) enrichSessionsWithRcloneQuota(list []colab.SessionInfo) []colab.SessionInfo {
	if s == nil || s.jasna == nil || len(list) == 0 {
		return list
	}
	out := make([]colab.SessionInfo, len(list))
	copy(out, list)
	for i := range out {
		if out[i].IsOrphan {
			continue
		}
		statusUpper := strings.ToUpper(strings.TrimSpace(out[i].Status))
		if statusUpper == "OFFLINE" || statusUpper == "ERROR" || statusUpper == "STOPPED" {
			continue
		}
		key := strings.TrimSpace(out[i].Key)
		if key == "" {
			key = out[i].Name
		}
		configured := s.jasna.IsRcloneConfiguredForSession(key)
		out[i].RcloneConfigured = configured
		if configured {
			if q := s.jasna.CachedRcloneQuota(key); q != nil && q.HasQuota {
				out[i].RcloneQuota = q
			}
		} else {
			out[i].RcloneQuota = nil
		}
		if strings.TrimSpace(out[i].OutputDir) == "" && s.nodeReg != nil {
			_, _, _, outDir := s.nodeReg.ResolveNodePathsFull(key)
			if strings.TrimSpace(outDir) != "" {
				out[i].OutputDir = outDir
			}
		}
		out[i].StorageTargets = s.jasna.CachedStorageTargets(key)
		s.jasna.WarmStorageTargetsAsync(key)
	}
	return out
}

func (s *Server) broadcastEnrichedSessions() {
	if s == nil || s.eventsHub == nil {
		return
	}
	if s.nodeReg != nil {
		s.eventsHub.publish("sessions", map[string]any{"sessions": s.enrichSessionsWithRcloneQuota(s.nodeReg.CachedNodes())})
		return
	}
	if s.colabSvc != nil {
		if list, has := s.colabSvc.CachedSessions(); has {
			s.eventsHub.publish("sessions", map[string]any{"sessions": s.enrichSessionsWithRcloneQuota(list)})
		}
	}
}

func (s *Server) emitSessionsUpdate() {
	if s.nodeReg != nil {
		s.nodeReg.EmitSnapshot()
		return
	}
	if s.colabSvc != nil {
		s.colabSvc.EmitSessionsSnapshot()
	}
}

func (s *Server) bindEventHooks() {
	if s.nodeReg != nil {
		s.nodeReg.SetActivityProvider(s.resolveSessionActivity)
		s.nodeReg.SetChangeHook(func(list []colab.SessionInfo) {
			s.eventsHub.publish("sessions", map[string]any{"sessions": s.enrichSessionsWithRcloneQuota(list)})
			if s.notifier != nil {
				for _, alert := range s.notifier.CheckSessionRuntimes(list) {
					s.eventsHub.publish("runtime_alert", alert)
					s.recordRuntimeAlert(alert)
				}
			}
			s.maybeAutoReleaseIdleColabSessions(list)
			if s.store != nil {
				s.broadcastAccountsChanged()
			}
			if s.jasna != nil {
				s.jasna.NotifyNodesChanged()
			}
		})
	}
	if s.colabSvc != nil {
		s.colabSvc.SetActivityProvider(s.resolveSessionActivity)
		s.colabSvc.SetPreStopBusyChecker(s.preStopCheckSessionBusy)
		s.colabSvc.SetKernelBridgeCallbacks(
			func(sessionKey string) bool {
				if s.jasna == nil {
					return false
				}
				busy, _ := s.jasna.SessionActivity(sessionKey)
				return busy
			},
			func(sessionKey string) bool {
				if s.jobs == nil {
					return false
				}
				busy, _ := s.jobs.ActiveSessionActivity(sessionKey)
				return busy
			},
		)
		s.colabSvc.SetChangeHooks(
			func(list []colab.SessionInfo) {
				if s.nodeReg != nil {
					s.nodeReg.EmitSnapshotWithColab(list)
					return
				}
				s.eventsHub.publish("sessions", map[string]any{"sessions": s.enrichSessionsWithRcloneQuota(list)})
				if s.notifier != nil {
					for _, alert := range s.notifier.CheckSessionRuntimes(list) {
						s.eventsHub.publish("runtime_alert", alert)
						s.recordRuntimeAlert(alert)
					}
				}
				s.maybeAutoReleaseIdleColabSessions(list)
				if s.store != nil {
					s.broadcastAccountsChanged()
				}
				if s.jasna != nil {
					s.jasna.NotifyNodesChanged()
				}
			},
			func(u colab.UsageInfo) {
				s.eventsHub.publish("usage", u)
				if s.store != nil {
					s.broadcastAccountsChanged()
				}
				if s.jasna != nil {
					s.jasna.NotifyNodesChanged()
				}
			},
		)
		s.colabSvc.SetAccountUsageHook(func(accountID string, u colab.UsageInfo) {
			if s.notifier != nil {
				s.notifier.CheckLowBalanceForAccount(accountID, u)
			}
		})
	}
	if s.jasna != nil {
		s.jasna.SetActivityHook(func(sessionKey string) {
			s.emitSessionsUpdate()
			if s.colabSvc != nil {
				s.colabSvc.SyncKernelBridge(sessionKey)
			}
		})
		s.jasna.SetRcloneQuotaHook(func(_ string) {
			s.broadcastEnrichedSessions()
		})
		s.jasna.SetTaskPoolHook(func(snap jasna.TaskPoolSnapshot) {
			s.eventsHub.publish("task_pool", snap)
			if s.notifier != nil {
				s.notifier.UpdateTaskProgress(buildTaskProgressSnapshot(snap))
			}
		})
		s.jasna.SetKeysChangeHook(func(snap jasna.JasnaKeysSnapshot) {
			s.eventsHub.publish("jasna_keys", snap)
		})
	}
	if s.telemetry != nil {
		s.telemetry.SetGPUActivityHook(func(_ string) {
			s.emitSessionsUpdate()
		})
		s.telemetry.SetUptimeHook(func(session string, uptimeSec float64, collectedAt time.Time) {
			if s.colabSvc != nil && s.colabSvc.BackfillSessionCreatedAtFromUptime(session, uptimeSec, collectedAt) {
				s.emitSessionsUpdate()
			}
		})
	}
	if s.jobs != nil {
		s.syncJobActivityChange()
		s.jobs.SetListChangeHook(func(list []jobs.Job) {
			s.eventsHub.publish("jobs", map[string]any{"jobs": list})
			if s.syncJobActivityChange() {
				s.emitSessionsUpdate()
				if s.colabSvc != nil {
					s.colabSvc.SyncAllKernelBridges()
				}
			}
		})
	}
	if s.eventLog != nil {
		s.eventLog.SetHooks(
			func(entry eventlog.Entry) {
				s.eventsHub.publish("log_entry", entry)
			},
			func() {
				s.eventsHub.publish("logs_cleared", map[string]any{
					"latest_seq":    s.eventLog.LatestSeq(),
					"last_read_seq": s.eventLog.LastReadSeq(),
					"read_seqs":     s.eventLog.ReadSeqs(),
				})
			},
		)
		s.eventLog.SetReadHook(func(lastReadSeq int64, readSeqs []int64) {
			s.eventsHub.publish("logs_read", map[string]any{
				"last_read_seq": lastReadSeq,
				"latest_seq":    s.eventLog.LatestSeq(),
				"read_seqs":     readSeqs,
			})
		})
	}
}

func (s *Server) recordRuntimeAlert(alert notify.RuntimeAlertEvent) {
	if s.eventLog == nil {
		return
	}
	maxHours := alert.MaxRuntimeHours
	if maxHours <= 0 {
		if s.store != nil {
			if configured := s.store.Get().ColabRuntimeHoursPro; configured > 0 {
				maxHours = configured
			}
		}
		if maxHours <= 0 {
			maxHours = colab.ColabRuntimeHoursStandard
		}
	}
	maxHoursLabel := colab.FormatRuntimeHours(maxHours)
	remainText := fmt.Sprintf("已达 %sh 上限", maxHoursLabel)
	if alert.RemainingSec > 0 {
		remainText = fmt.Sprintf("%dm", max(1, int(alert.RemainingSec/60)))
		if alert.RemainingSec >= 3600 {
			remainText = fmt.Sprintf("%dh %dm", alert.RemainingSec/3600, (alert.RemainingSec%3600)/60)
		}
	}
	var (
		lvl    eventlog.Level
		action string
		title  string
		detail string
	)
	if alert.AlertKind == "final_countdown" {
		lvl = eventlog.LevelError
		action = "alert.runtime_final"
		title = fmt.Sprintf("设备 %s 即将强制回收（剩余不足 %d 分钟）", alert.SessionName, max(1, alert.FinalLeadMinutes))
		detail = fmt.Sprintf("剩余使用时间约 %s（%sh 上限），请立即保存数据或迁移任务。", remainText, maxHoursLabel)
	} else {
		action = "alert.runtime_milestone"
		switch alert.Severity {
		case "critical":
			lvl = eventlog.LevelError
		case "warning":
			lvl = eventlog.LevelWarning
		default:
			lvl = eventlog.LevelInfo
		}
		if alert.RemainingSec > 0 {
			title = fmt.Sprintf("设备 %s 剩余使用时间约 %s", alert.SessionName, remainText)
		} else {
			title = fmt.Sprintf("设备 %s 剩余使用时间已耗尽", alert.SessionName)
		}
		detail = fmt.Sprintf("预计 %s 达到 %sh 强制回收上限，请注意安排长耗时任务。", alert.ExpiresAt.Local().Format("01-02 15:04"), maxHoursLabel)
	}

	var accColor string
	if s.store != nil && alert.AccountID != "" {
		accColor = s.store.ResolveAccount(alert.AccountID).Color
	}
	s.eventLog.Add(eventlog.Entry{
		Level:        lvl,
		Category:     eventlog.CategoryAlert,
		Action:       action,
		Title:        title,
		Detail:       detail,
		AccountID:    alert.AccountID,
		AccountName:  alert.AccountName,
		AccountColor: accColor,
		Session:      alert.SessionKey,
		SessionName:  alert.SessionName,
		TargetTab:    "devices",
	})
}

func initSSEWriter(w http.ResponseWriter) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前响应不支持流式推送", "")
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	return flusher, true
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, payload any) bool {
	b, err := json.Marshal(payload)
	if err != nil {
		return true
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func writeSSEPing(w http.ResponseWriter, flusher http.Flusher) bool {
	if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

func (s *Server) handleGlobalEventsStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := initSSEWriter(w)
	if !ok {
		return
	}

	ch, unsub := s.eventsHub.subscribe()
	defer unsub()

	// Immediately push available cached snapshots (zero blocking).
	if s.nodeReg != nil {
		if !writeSSEEvent(w, flusher, "sessions", map[string]any{"sessions": s.enrichSessionsWithRcloneQuota(s.nodeReg.CachedNodes())}) {
			return
		}
		if s.colabSvc != nil && (s.store == nil || s.store.IsColabEnabled()) {
			if !s.colabSvc.HasCachedSessions() {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					_, _ = s.colabSvc.ListSessionsWithOptions(ctx, false)
				}()
			}
		}
	} else if s.colabSvc != nil {
		if list, has := s.colabSvc.CachedSessions(); has {
			if !writeSSEEvent(w, flusher, "sessions", map[string]any{"sessions": s.enrichSessionsWithRcloneQuota(list)}) {
				return
			}
		} else {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, _ = s.colabSvc.ListSessionsWithOptions(ctx, false)
			}()
		}
	}
	if s.colabSvc != nil && (s.store == nil || s.store.IsColabEnabled()) {
		if usage, has := s.colabSvc.CachedUsage(); has {
			if !writeSSEEvent(w, flusher, "usage", usage) {
				return
			}
		} else if s.store == nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, _ = s.colabSvc.GetUsageWithOptions(ctx, false)
			}()
		} else if _, binErr := s.store.ResolveColabBin(); binErr == nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				_, _ = s.colabSvc.GetUsageWithOptions(ctx, false)
			}()
		}
	}
	if s.jobs != nil {
		if !writeSSEEvent(w, flusher, "jobs", map[string]any{"jobs": s.jobs.List()}) {
			return
		}
	}
	if s.store != nil {
		if !writeSSEEvent(w, flusher, "accounts", s.buildAccountsPayload()) {
			return
		}
	}
	if s.eventLog != nil {
		snap := s.eventLog.Query(eventlog.QueryFilter{Limit: 50})
		if snap.Entries == nil {
			snap.Entries = []eventlog.Entry{}
		}
		if !writeSSEEvent(w, flusher, "logs_snapshot", snap) {
			return
		}
	}
	if s.jasna != nil {
		snap := s.jasna.GetTaskPoolSnapshot(r.Context())
		if !writeSSEEvent(w, flusher, "task_pool", snap) {
			return
		}
		keySnap := s.jasna.GetKeyPoolSnapshot()
		if !writeSSEEvent(w, flusher, "jasna_keys", keySnap) {
			return
		}
	}

	pingTicker := time.NewTicker(15 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt := <-ch:
			if !writeSSEEvent(w, flusher, evt.Event, evt.Data) {
				return
			}
		case <-pingTicker.C:
			if !writeSSEPing(w, flusher) {
				return
			}
		}
	}
}

func buildTaskProgressSnapshot(snap jasna.TaskPoolSnapshot) notify.TaskProgressSnapshot {
	sum := notify.TaskProgressSummary{
		Total:       snap.Summary.Total,
		Running:     snap.Summary.Running,
		Pending:     snap.Summary.Pending,
		Paused:      snap.Summary.Paused,
		Dispatching: snap.Summary.Dispatching,
		Succeeded:   snap.Summary.Succeeded,
		Failed:      snap.Summary.Failed,
		Cancelled:   snap.Summary.Cancelled,
	}

	var items []notify.TaskProgressItem
	for _, t := range snap.Tasks {
		if t.State != jasna.StateRunning {
			continue
		}
		stage := strings.ToLower(strings.TrimSpace(t.Stage))
		lastStage := strings.ToLower(strings.TrimSpace(t.LastStage))
		isExporting := stage == "exporting"
		isUploading := stage == "uploading" || (stage == "retrying" && lastStage == "uploading")
		if !isExporting && !isUploading {
			continue
		}
		if isExporting {
			sum.Exporting++
		}
		if isUploading {
			sum.Uploading++
		}

		uploadMode := strings.TrimSpace(t.EffectiveUploadMode)
		if uploadMode == "" {
			uploadMode = strings.TrimSpace(t.Spec.UploadMode)
		}
		uploadDest := strings.TrimSpace(t.EffectiveUploadDest)
		if uploadDest == "" {
			if strings.EqualFold(uploadMode, "local_dir") {
				uploadDest = strings.TrimSpace(t.Spec.LocalCopyDir)
			} else {
				uploadDest = strings.TrimSpace(t.Spec.DriveDest)
			}
		}

		stagePct := t.StageProgress
		if stagePct <= 0 && t.TotalItems <= 1 {
			stagePct = t.Progress
		}

		items = append(items, notify.TaskProgressItem{
			ID:               t.ID,
			Title:            t.Title,
			NodeSession:      t.AssignedNode,
			NodeName:         t.AssignedNodeName,
			Stage:            stage,
			LastStage:        lastStage,
			StageProgress:    stagePct,
			BatchProgress:    t.Progress,
			ProgressText:     t.ProgressText,
			UploadMode:       uploadMode,
			UploadDest:       uploadDest,
			TotalItems:       t.TotalItems,
			CompletedItems:   t.CompletedItems,
			CurrentItemIndex: t.CurrentItemIndex,
			CurrentItemName:  t.CurrentItemName,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		pi := taskProgressSortRank(items[i].Stage)
		pj := taskProgressSortRank(items[j].Stage)
		if pi != pj {
			return pi < pj
		}
		if items[i].StageProgress != items[j].StageProgress {
			return items[i].StageProgress > items[j].StageProgress
		}
		return items[i].ID < items[j].ID
	})

	return notify.TaskProgressSnapshot{
		Summary: sum,
		Items:   items,
	}
}

func taskProgressSortRank(stage string) int {
	switch stage {
	case "uploading":
		return 0
	case "retrying":
		return 1
	case "exporting":
		return 2
	default:
		return 3
	}
}
