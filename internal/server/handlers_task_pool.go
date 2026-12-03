package server

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
)

func (s *Server) handleListManagedTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	snap := s.jasna.GetTaskPoolSnapshot(r.Context())

	stateFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("state")))
	nodeFilter := strings.TrimSpace(r.URL.Query().Get("node"))
	batchFilter := strings.TrimSpace(r.URL.Query().Get("batch_id"))

	if stateFilter != "" || nodeFilter != "" || batchFilter != "" {
		filtered := make([]jasna.ManagedTask, 0, len(snap.Tasks))
		for _, t := range snap.Tasks {
			if stateFilter != "" && stateFilter != "all" && string(t.State) != stateFilter {
				continue
			}
			if nodeFilter != "" && t.AssignedNode != nodeFilter {
				continue
			}
			if batchFilter != "" && t.BatchID != batchFilter {
				continue
			}
			filtered = append(filtered, t)
		}
		snap.Tasks = filtered
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handlePublishManagedTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	var req jasna.PublishTasksRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的任务发布请求体", "")
		return
	}
	res, err := s.jasna.PublishManagedTasks(r.Context(), req)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.pool_publish_failed", "发布多节点 Jasna 任务失败", extractErrDetail(err), req.Dispatch.TargetNode, "", "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, res)
}

func (s *Server) handleGetManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	t, ok := s.jasna.GetManagedTask(id)
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("未找到任务 %q", id), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t})
}

func (s *Server) handleUpdateManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req jasna.UpdateManagedTaskRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的任务更新请求体", "")
		return
	}
	t, err := s.jasna.UpdateManagedTask(r.Context(), id, req)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t})
}

func (s *Server) handleReorderManagedTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	var body struct {
		TaskIDs []string `json:"task_ids"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的队列排序请求体", "")
		return
	}
	ordered, err := s.jasna.ReorderManagedTasks(body.TaskIDs)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task_ids": ordered})
}

func (s *Server) handlePauseManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := s.jasna.PauseManagedTask(id)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t})
}

func (s *Server) handleUnpauseManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := s.jasna.UnpauseManagedTask(id)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t})
}

func (s *Server) handleDispatchNowManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req jasna.DispatchNowRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil && err != io.EOF {
			writeError(w, http.StatusBadRequest, "无效的调度参数", "")
			return
		}
	}
	t, err := s.jasna.DispatchNowManagedTask(r.Context(), id, req)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task": t})
}

func (s *Server) handleCancelManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	t, err := s.jasna.CancelManagedTask(r.Context(), id)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_cancel_failed", fmt.Sprintf("取消任务失败 (%s)", id), extractErrDetail(err), "", id, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelWarning, eventlog.CategoryJasna, "jasna.task_cancelled", fmt.Sprintf("已取消任务 · %s", t.Title), "", t.AssignedNode, id, "jasna")
	writeJSON(w, http.StatusOK, map[string]any{"task": t, "cancelled": id})
}

func (s *Server) handleRetryManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var req jasna.RetryManagedTaskRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil && err != io.EOF {
			writeError(w, http.StatusBadRequest, "无效的重试请求体", "")
			return
		}
	}
	t, err := s.jasna.RetryManagedTask(r.Context(), id, req)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_resume_failed", fmt.Sprintf("重试/续传任务失败 (%s)", id), extractErrDetail(err), "", id, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"task": t})
}

func (s *Server) handleRetryUploadManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.jasna.RetryUploadManagedTask(r.Context(), id); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"retrying": id})
}

func (s *Server) handleConfirmManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Answer string `json:"answer"`
	}
	if r.ContentLength > 0 {
		_ = decodeJSON(r, &body)
	}
	if err := s.jasna.ConfirmManagedTask(r.Context(), id, body.Answer); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleManagedTaskLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	res, err := s.jasna.GetManagedTaskLogs(r.Context(), id, tail)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleManagedTaskLogsStream(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	ch, err := s.jasna.SubscribeManagedTaskLogs(r.Context(), id, tail)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}

	flusher, ok := initSSEWriter(w)
	if !ok {
		return
	}

	pingTicker := time.NewTicker(15 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case evt, open := <-ch:
			if !open {
				return
			}
			switch evt.Type {
			case "logs":
				if evt.TaskLogs != nil {
					if !writeSSEEvent(w, flusher, "logs", evt.TaskLogs) {
						return
					}
				}
			case "done":
				if evt.TaskLogs != nil {
					_ = writeSSEEvent(w, flusher, "done", evt.TaskLogs)
				}
				return
			case "error":
				if !writeSSEEvent(w, flusher, "error", map[string]string{"error": evt.Error}) {
					return
				}
			}
		case <-pingTicker.C:
			if !writeSSEPing(w, flusher) {
				return
			}
		}
	}
}

func (s *Server) handleDeleteManagedTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if err := s.jasna.DeleteManagedTask(r.Context(), id); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleJasnaNodesReadiness(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	nodesList := s.jasna.EvaluateNodeReadiness(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes":      nodesList,
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	})
}
