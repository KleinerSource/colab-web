package server

import (
	"net/http"
	"strconv"

	"colab-web/internal/config"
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
		ClearLicenseCode  bool `json:"clear_license_code"`
		ClearRcloneConfig bool `json:"clear_rclone_config"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 Jasna 配置 JSON", "")
		return
	}

	updated, err := s.store.Update(func(c *config.AppConfig) {
		prevRclone := c.Jasna.RcloneConfig
		c.Jasna = body.JasnaConfig
		c.Jasna.LicenseCode = ""
		if body.ClearRcloneConfig {
			c.Jasna.RcloneConfig = ""
		} else if c.Jasna.RcloneConfig == "" {
			c.Jasna.RcloneConfig = prevRclone
		}
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "保存 Jasna 配置失败: "+err.Error(), "")
		return
	}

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
	ov, err := s.jasna.GetOverview(r.Context(), session)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, ov)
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
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"deploy": st})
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
		writeError(w, http.StatusBadRequest, err.Error(), out)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

func (s *Server) handleJasnaTestUpload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	ok, msg, err := s.jasna.TestUpload(r.Context(), session)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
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
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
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

func (s *Server) handleJasnaCancelTask(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	if err := s.jasna.CancelTask(r.Context(), session, taskID); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": taskID})
}

func (s *Server) handleJasnaRetryUpload(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	if err := s.jasna.RetryUpload(r.Context(), session, taskID); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"retrying": taskID})
}
