package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"colab-web/internal/colab"
	"colab-web/internal/jobs"
	"colab-web/internal/terminal"
)

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	list, err := s.colabSvc.ListSessionsWithOptions(r.Context(), force)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": list,
	})
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req colab.CreateSessionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的创建设备参数", "")
		return
	}
	job, err := s.jobs.StartNewSession(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job": job,
	})
}

func (s *Server) handleSessionStatus(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	info, err := s.colabSvc.GetSessionStatus(r.Context(), name)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	msg, err := s.colabSvc.StopSession(r.Context(), name)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	if s.telemetry != nil {
		s.telemetry.Invalidate(name)
	}
	if s.jasna != nil {
		s.jasna.InvalidateSession(name)
	}
	if s.notifier != nil {
		s.notifier.NotifyDeviceStopped([]string{name}, false)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = s.colabSvc.ListSessionsWithOptions(ctx, true)
	}()
	writeJSON(w, http.StatusOK, map[string]any{
		"stopped": name,
		"message": msg,
	})
}

func (s *Server) handleStopIdleSessions(w http.ResponseWriter, r *http.Request) {
	stopped, errs, err := s.colabSvc.StopIdleSessions(r.Context())
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	for _, name := range stopped {
		if s.telemetry != nil {
			s.telemetry.Invalidate(name)
		}
		if s.jasna != nil {
			s.jasna.InvalidateSession(name)
		}
	}
	if s.notifier != nil && len(stopped) > 0 {
		s.notifier.NotifyDeviceStopped(stopped, true)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = s.colabSvc.ListSessionsWithOptions(ctx, true)
	}()
	writeJSON(w, http.StatusOK, map[string]any{
		"stopped": stopped,
		"errors":  errs,
	})
}

func (s *Server) handleRestartKernel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	msg, err := s.colabSvc.RestartKernel(r.Context(), name)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"restarted": name,
		"message":   msg,
	})
}

func (s *Server) handleSessionURL(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	host := r.URL.Query().Get("host")
	urlStr, err := s.colabSvc.GetSessionURL(r.Context(), name, host)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url": urlStr,
	})
}

func (s *Server) handleSessionTelemetry(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	force := r.URL.Query().Get("force") == "1"
	tel, err := s.telemetry.Collect(r.Context(), name, force)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, tel)
}

func (s *Server) handleSessionSSHConfig(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !colab.IsValidSessionName(name) {
		writeError(w, http.StatusBadRequest, "无效的会话名称", "")
		return
	}
	bundle := terminal.BuildSSHConfig(s.store, name)
	writeJSON(w, http.StatusOK, bundle)
}

func (s *Server) handleListPackages(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	pkgs, err := s.colabSvc.ListInstalledPackages(r.Context(), name)
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"packages": pkgs,
	})
}

func (s *Server) handleInstallPackages(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Packages        []string `json:"packages"`
		RequirementsTxt string   `json:"requirements_txt"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的安装参数", "")
		return
	}
	job, err := s.jobs.StartInstall(jobs.InstallParams{
		Session:         name,
		Packages:        req.Packages,
		RequirementsTxt: req.RequirementsTxt,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job": job,
	})
}

func (s *Server) handleDriveMountGuide(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		MountPath string `json:"mount_path"`
	}
	_ = decodeJSON(r, &req)
	mountPath := strings.TrimSpace(req.MountPath)
	if mountPath == "" {
		mountPath = "/content/drive"
	}

	mounted, resolvedPath, err := s.colabSvc.CheckDriveStatus(r.Context(), name, mountPath)
	errStr := ""
	if err != nil {
		errStr = err.Error()
	}

	cfg := s.store.Get()
	authFlag := ""
	if cfg.AuthMode != "" {
		authFlag = "--auth=" + cfg.AuthMode + " "
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"mounted":          mounted,
		"mount_path":       resolvedPath,
		"check_error":      errStr,
		"cli_command":      fmt.Sprintf("colab %sdrivemount -s %s %s", authFlag, name, resolvedPath),
		"vm_auth_command":  fmt.Sprintf("colab %sauth -s %s", authFlag, name),
		"notebook_snippet": fmt.Sprintf("from google.colab import drive\ndrive.mount(%q)", resolvedPath),
		"note":             "colab drivemount 与 colab auth 需要交互式浏览器授权提示，可通过上方命令在本机终端或浏览器附着官方 Colab 页完成授权后在本面板检测挂载状态。",
	})
}

func (s *Server) handleTerminalWS(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.terminal.HandleWS(w, r, name)
}
