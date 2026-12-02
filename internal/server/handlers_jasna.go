package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"colab-web/internal/config"
	"colab-web/internal/eventlog"
	"colab-web/internal/jasna"
)

func (s *Server) handleGetJasnaConfig(w http.ResponseWriter, r *http.Request) {
	eff := s.store.Get()
	persisted := s.store.GetPersisted()
	writeJSON(w, http.StatusOK, map[string]any{
		"config":            config.Sanitized(eff).Jasna,
		"license_set":       false,
		"license_masked":    "",
		"rclone_config_set": persisted.Jasna.RcloneConfig != "",
	})
}

func (s *Server) handleUpdateJasnaConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		config.JasnaConfig
		UploadSuffix      *string                  `json:"upload_suffix"`
		TaskPresets       *[]config.JasnaTaskPreset `json:"task_presets"`
		ClearLicenseCode  bool                     `json:"clear_license_code"`
		ClearRcloneConfig bool                     `json:"clear_rclone_config"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 Jasna 配置 JSON", "")
		return
	}

	var normSuffix string
	if body.UploadSuffix != nil {
		var err error
		normSuffix, err = config.NormalizeUploadSuffix(*body.UploadSuffix)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
	}

	if body.TaskPresets != nil {
		for _, p := range *body.TaskPresets {
			if strings.TrimSpace(p.Name) == "" {
				continue
			}
			if _, err := config.NormalizeUploadSuffix(p.UploadSuffix); err != nil {
				writeError(w, http.StatusBadRequest, err.Error(), "")
				return
			}
			inDir := strings.TrimSpace(p.InputDir)
			if inDir != "" {
				if !strings.HasPrefix(inDir, "/") || strings.ContainsAny(inDir, "\r\n\x00") || path.Clean(inDir) == "/" {
					writeError(w, http.StatusBadRequest, "预设输入目录必须是以 / 开头的有效远端路径且不能为根目录 /", "")
					return
				}
			}
			outDir := strings.TrimSpace(p.OutputDir)
			if outDir != "" {
				if !strings.HasPrefix(outDir, "/") || strings.ContainsAny(outDir, "\r\n\x00") || path.Clean(outDir) == "/" {
					writeError(w, http.StatusBadRequest, "预设输出目录必须是以 / 开头的有效远端路径且不能为根目录 /", "")
					return
				}
			}
			if strings.ToLower(strings.TrimSpace(p.InputSource)) == "dir" && inDir != "" && outDir != "" && path.Clean(inDir) == path.Clean(outDir) {
				writeError(w, http.StatusBadRequest, "预设的输出目录不能与输入目录相同", "")
				return
			}
		}
	}

	updated, err := s.store.Update(func(c *config.AppConfig) {
		prevRclone := c.Jasna.RcloneConfig
		prevUploadSuffix := c.Jasna.UploadSuffix
		prevPresets := c.Jasna.TaskPresets
		c.Jasna = body.JasnaConfig
		c.Jasna.LicenseCode = ""
		if body.UploadSuffix != nil {
			c.Jasna.UploadSuffix = normSuffix
		} else {
			c.Jasna.UploadSuffix = prevUploadSuffix
		}
		if body.TaskPresets != nil {
			c.Jasna.TaskPresets = *body.TaskPresets
		} else {
			c.Jasna.TaskPresets = prevPresets
		}
		if body.ClearRcloneConfig {
			c.Jasna.RcloneConfig = ""
		} else if c.Jasna.RcloneConfig == "" {
			c.Jasna.RcloneConfig = prevRclone
		}
	})
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.config_save_failed", "保存 Jasna 默认配置失败", err.Error(), "", "", "jasna")
		writeError(w, http.StatusInternalServerError, "保存 Jasna 配置失败: "+err.Error(), "")
		return
	}
	s.recordAccountEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.config_saved", "Jasna 默认配置已保存", "默认模型: "+updated.Jasna.DefaultModel, "", "", "jasna")

	persisted := s.store.GetPersisted()
	writeJSON(w, http.StatusOK, map[string]any{
		"config":            config.Sanitized(updated).Jasna,
		"license_set":       false,
		"license_masked":    "",
		"rclone_config_set": persisted.Jasna.RcloneConfig != "",
	})
}

func (s *Server) requireJasna(w http.ResponseWriter) bool {
	if s.jasna == nil {
		writeError(w, http.StatusServiceUnavailable, "Jasna 管理服务未初始化", "")
		return false
	}
	return true
}

func (s *Server) handleJasnaOverview(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	force := r.URL.Query().Get("force") == "1"
	ov, err := s.jasna.GetOverviewWithOptions(r.Context(), session, force)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleJasnaStream(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	sub, err := s.jasna.SubscribeSession(r.Context(), session)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	defer sub.Unsub()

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
		case evt, open := <-sub.Events:
			if !open {
				return
			}
			var payload any
			switch evt.Type {
			case "overview":
				payload = evt.Overview
			case "downloads":
				payload = map[string]any{"downloads": evt.Downloads}
			case "mode":
				payload = evt.Mode
			case "error":
				payload = map[string]string{"error": evt.Error}
			default:
				continue
			}
			if !writeSSEEvent(w, flusher, evt.Type, payload) {
				return
			}
		case <-pingTicker.C:
			if !writeSSEPing(w, flusher) {
				return
			}
		}
	}
}

func (s *Server) handleJasnaDeploy(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.DeployRequest
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "无效的部署请求体", "")
			return
		}
	}
	st, err := s.jasna.Deploy(r.Context(), session, req)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.deploy_failed", "启动 Jasna 环境部署失败", extractErrDetail(err), session, "", "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.deploy_started", "已启动 Jasna LTX 环境部署", "阶段: "+st.Stage, session, "deploy", "jasna")
	writeJSON(w, http.StatusAccepted, map[string]any{"deploy": st})
}

func (s *Server) handleJasnaUpgradeWorker(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	res, err := s.jasna.UpgradeWorker(r.Context(), session)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.upgrade_worker_failed", "升级远端 colab-worker 失败", extractErrDetail(err), session, "", "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.upgrade_worker", "远端 colab-worker 已升级", res.Message, session, "", "jasna")
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleJasnaActivate(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var body struct {
		LicenseCode string `json:"license_code"`
	}
	if r.ContentLength > 0 {
		_ = decodeJSON(r, &body)
	}
	out, err := s.jasna.ActivateOnline(r.Context(), session, body.LicenseCode)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.activate_failed", "Jasna 在线激活失败", err.Error(), session, "", "jasna")
		writeError(w, http.StatusBadRequest, err.Error(), out)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.activated", "Jasna 在线激活成功", "", session, "", "jasna")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleJasnaTestUpload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.TestUploadRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "无效的上传测试参数", "")
			return
		}
	}
	ok, msg, err := s.jasna.TestUpload(r.Context(), session, &req)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.test_upload_failed", "Jasna Drive 上传测试失败", extractErrDetail(err), session, "", "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	lvl := eventlog.LevelSuccess
	title := "Jasna Drive 上传测试成功"
	if !ok {
		lvl = eventlog.LevelError
		title = "Jasna Drive 上传测试未通过"
	}
	s.recordEvent(lvl, eventlog.CategoryJasna, "jasna.test_upload", title, msg, session, "", "jasna")
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "message": msg})
}

func (s *Server) handleJasnaSubmitTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.SubmitTaskRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 Jasna 任务请求体", "")
		return
	}
	task, err := s.jasna.SubmitTask(r.Context(), session, req)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_submit_failed", "提交 Jasna 任务失败", extractErrDetail(err), session, "", "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	label := task.ModelLabel
	if label == "" {
		label = jasna.ModelDisplayName(task.Model)
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.task_submitted", fmt.Sprintf("已提交 Jasna 任务 · %s", label), fmt.Sprintf("任务 ID: %s (%s)", task.ID, task.Stage), session, task.ID, "jasna")
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task})
}

func (s *Server) handleJasnaTaskLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	res, err := s.jasna.GetTaskLogs(r.Context(), session, taskID, tail)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleJasnaTaskLogsStream(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	ch, err := s.jasna.SubscribeTaskLogs(r.Context(), session, taskID, tail)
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

func (s *Server) handleJasnaConfirmTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	var body struct {
		Answer string `json:"answer"`
	}
	if r.ContentLength > 0 {
		_ = decodeJSON(r, &body)
	}
	if err := s.jasna.SendConfirm(r.Context(), session, taskID, body.Answer); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleJasnaStartTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	task, err := s.jasna.StartTask(r.Context(), session, taskID)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_start_failed", fmt.Sprintf("立即启动 Jasna 任务失败 (%s)", taskID), extractErrDetail(err), session, taskID, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.task_started", fmt.Sprintf("已启动 Jasna 任务 (%s)", taskID), "", session, taskID, "jasna")
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task, "started": taskID})
}

func (s *Server) handleJasnaCancelTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	if err := s.jasna.CancelTask(r.Context(), session, taskID); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_cancel_failed", fmt.Sprintf("取消 Jasna 任务失败 (%s)", taskID), extractErrDetail(err), session, taskID, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelWarning, eventlog.CategoryJasna, "jasna.task_cancelled", fmt.Sprintf("已取消 Jasna 任务 (%s)", taskID), "", session, taskID, "jasna")
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": taskID})
}

func (s *Server) handleJasnaDeleteTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	if err := s.jasna.DeleteTask(r.Context(), session, taskID); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_delete_failed", fmt.Sprintf("删除 Jasna 任务记录失败 (%s)", taskID), extractErrDetail(err), session, taskID, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.task_deleted", fmt.Sprintf("已删除 Jasna 任务记录 (%s)", taskID), "", session, taskID, "jasna")
	writeJSON(w, http.StatusOK, map[string]any{"deleted": taskID})
}

func (s *Server) handleJasnaResumeTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	task, err := s.jasna.ResumeTask(r.Context(), session, taskID)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_resume_failed", fmt.Sprintf("断点续传 Jasna 任务失败 (%s)", taskID), extractErrDetail(err), session, taskID, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.task_resumed", fmt.Sprintf("已启动断点续传 (%s)", taskID), "", session, taskID, "jasna")
	writeJSON(w, http.StatusAccepted, map[string]any{"task": task, "resumed": taskID})
}

func (s *Server) handleJasnaRetryUpload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	if err := s.jasna.RetryUpload(r.Context(), session, taskID); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.retry_upload_failed", fmt.Sprintf("重试 Drive 上传失败 (%s)", taskID), extractErrDetail(err), session, taskID, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.retry_upload", fmt.Sprintf("已发起重试 Drive 上传 (%s)", taskID), "", session, taskID, "jasna")
	writeJSON(w, http.StatusAccepted, map[string]any{"retrying": taskID})
}

func (s *Server) handleJasnaReorderTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var body struct {
		TaskIDs []string `json:"task_ids"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的队列排序请求体", "")
		return
	}
	ordered, err := s.jasna.ReorderWaitingTasks(r.Context(), session, body.TaskIDs)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task_ids": ordered})
}
