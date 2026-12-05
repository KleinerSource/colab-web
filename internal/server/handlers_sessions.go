package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/jobs"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/terminal"
)

func isNonColabNodeKey(raw string) bool {
	nk, err := nodes.ParseNodeKey(raw)
	return err == nil && (nk.Provider == nodes.ProviderSSH || nk.Provider == nodes.ProviderLocal)
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	provider := strings.TrimSpace(r.URL.Query().Get("provider"))
	accountID := strings.TrimSpace(r.URL.Query().Get("account"))
	if s.nodeReg != nil {
		list, err := s.nodeReg.ListNodes(r.Context(), force, provider, accountID)
		if err != nil {
			writeCLIError(w, http.StatusBadGateway, err)
			return
		}
		list = s.enrichSessionsWithRcloneQuota(list)
		writeJSON(w, http.StatusOK, map[string]any{
			"sessions": list,
			"nodes":    list,
		})
		return
	}
	if s.colabSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"sessions": []colab.SessionInfo{},
			"nodes":    []colab.SessionInfo{},
		})
		return
	}
	var (
		list []colab.SessionInfo
		err  error
	)
	if accountID != "" && accountID != "all" {
		list, err = s.colabSvc.ListSessionsForAccount(r.Context(), accountID, force)
	} else {
		list, err = s.colabSvc.ListSessionsWithOptions(r.Context(), force)
	}
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	list = s.enrichSessionsWithRcloneQuota(list)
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
	if s.colabSvc != nil {
		accID := strings.TrimSpace(req.AccountID)
		if s.store != nil {
			accID = s.store.ResolveAccount(accID).ID
		}
		var tierInfo colab.AccountTierInfo
		snap := s.colabSvc.CachedAccountSnapshot(accID)
		if snap.Tier != nil {
			tierInfo = *snap.Tier
		} else {
			tCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			if probed, err := s.colabSvc.GetAccountTierForAccount(tCtx, accID, false); err == nil {
				tierInfo = probed
			}
			cancel()
		}
		if err := colab.ValidateCreateSessionForTier(req, tierInfo); err != nil {
			s.recordAccountEvent(eventlog.LevelWarning, eventlog.CategoryDevice, "device.create_blocked_tier", "设备规格受当前账号等级限制", err.Error(), accID, "", "devices")
			writeError(w, http.StatusForbidden, err.Error(), "请改选当前账号支持的硬件规格（如 T4 / CPU），或切换至更高会员等级的 Colab 账号")
			return
		}
	}
	job, err := s.jobs.StartNewSession(req)
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryDevice, "device.create_submit_failed", "提交创建设备任务失败", err.Error(), req.AccountID, "", "devices")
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
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDevice, "device.stop_failed", "停止设备失败", extractErrDetail(err), name, "", "devices")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryDevice, "device.stopped", "已停止并释放设备", msg, name, "", "devices")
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
	accountID := strings.TrimSpace(r.URL.Query().Get("account"))
	if accountID == "all" {
		accountID = ""
	}
	stopped, errs, err := s.colabSvc.StopIdleSessions(r.Context(), accountID)
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryDevice, "device.stop_idle_failed", "批量释放闲置设备失败", extractErrDetail(err), accountID, "", "devices")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	if len(errs) > 0 {
		s.recordAccountEvent(eventlog.LevelWarning, eventlog.CategoryDevice, "device.stop_idle_partial",
			fmt.Sprintf("批量释放闲置设备完成（成功 %d 台，失败 %d 台）", len(stopped), len(errs)),
			strings.Join(errs, "; "), accountID, "", "devices")
	} else if len(stopped) > 0 {
		s.recordAccountEvent(eventlog.LevelSuccess, eventlog.CategoryDevice, "device.stop_idle",
			fmt.Sprintf("已批量释放 %d 台闲置设备", len(stopped)),
			strings.Join(stopped, ", "), accountID, "", "devices")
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
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDevice, "device.restart_kernel_failed", "重启内核失败", extractErrDetail(err), name, "", "devices")
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryDevice, "device.restart_kernel", "已重启设备内核", msg, name, "", "devices")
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
	if s.jasna != nil {
		configured := s.jasna.IsRcloneConfiguredForSession(name)
		cp := *tel
		cp.RcloneConfigured = configured
		if configured {
			if q := s.jasna.CachedRcloneQuota(name); q != nil && q.HasQuota {
				cp.RcloneQuota = q
			} else {
				cp.RcloneQuota = nil
			}
		} else {
			cp.RcloneQuota = nil
		}
		var telDisks []jasna.DiskMountInfo
		if len(tel.Disks) > 0 {
			telDisks = make([]jasna.DiskMountInfo, len(tel.Disks))
			for i, d := range tel.Disks {
				telDisks[i] = jasna.DiskMountInfo{
					MountPoint: d.MountPoint,
					Device:     d.Device,
					FSType:     d.FSType,
					UsedGB:     d.UsedGB,
					TotalGB:    d.TotalGB,
					FreeGB:     d.FreeGB,
					IsPrimary:  d.IsPrimary,
				}
			}
		}
		s.jasna.WarmStorageTargetsAsyncWithForce(name, force)
		cp.StorageTargets = s.jasna.CachedStorageTargets(name, telDisks)
		tel = &cp
	}
	writeJSON(w, http.StatusOK, tel)
}

func (s *Server) handleSessionSSHConfig(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !terminal.ValidateSession(name) {
		writeError(w, http.StatusBadRequest, "无效的节点或会话名称", "")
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
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJob, "job.install_submit_failed", "提交 Python 包安装失败", err.Error(), name, "", "packages")
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job": job,
	})
}

func (s *Server) handleDriveMountGuide(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if isNonColabNodeKey(name) {
		writeError(w, http.StatusBadRequest, "SSH 和本机节点仅支持 rclone，不支持 /content/drive 交互式挂载", "")
		return
	}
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

	ref, _ := colab.ParseSessionRef(name, config.DefaultSystemAccountID)
	authMode := s.store.ResolveAccountAuthMode(ref.AccountID)
	authFlag := ""
	if authMode != "" {
		authFlag = "--auth=" + authMode + " "
	}
	shortName := ref.SessionName
	if shortName == "" {
		shortName = name
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"mounted":          mounted,
		"mount_path":       resolvedPath,
		"check_error":      errStr,
		"cli_command":      fmt.Sprintf("colab %sdrivemount -s %s %s", authFlag, shortName, resolvedPath),
		"vm_auth_command":  fmt.Sprintf("colab %sauth -s %s", authFlag, shortName),
		"notebook_snippet": fmt.Sprintf("from google.colab import drive\ndrive.mount(%q)", resolvedPath),
		"note":             "请勿在浏览器 scratchpad 新网页执行挂载（那会连到另一台临时虚拟机）；可直接点击「一键挂载 Drive」为当前设备完成交互式挂载与凭证透传。",
	})
}

func (s *Server) handleDriveMountStart(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if isNonColabNodeKey(name) {
		writeError(w, http.StatusBadRequest, "SSH 和本机节点仅支持 rclone，不支持 /content/drive 交互式挂载", "")
		return
	}
	var req struct {
		MountPath string `json:"mount_path"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSON(r, &req)
	}
	st, err := s.colabSvc.StartDriveMount(name, req.MountPath, func() {
		if s.jasna != nil {
			s.jasna.RefreshOverview(name)
		}
	})
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDevice, "drive.mount_start_failed", "启动 Google Drive 挂载失败", extractErrDetail(err), name, "", "packages")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) handleDriveMountStatus(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if isNonColabNodeKey(name) {
		writeJSON(w, http.StatusOK, map[string]any{
			"state": colab.DriveMountState{
				Session: name,
				Stage:   "idle",
				Mounted: false,
			},
		})
		return
	}
	st := s.colabSvc.GetDriveMountStatus(name)
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) handleDriveMountConfirm(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if isNonColabNodeKey(name) {
		writeError(w, http.StatusBadRequest, "SSH 和本机节点仅支持 rclone，不支持 /content/drive 交互式挂载", "")
		return
	}
	st, err := s.colabSvc.ConfirmDriveMount(name)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDevice, "drive.mount_confirm_failed", "确认 Google Drive 挂载失败", extractErrDetail(err), name, "", "packages")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryDevice, "drive.mount_confirmed", "已确认 Google Drive 挂载", st.MountPath, name, "", "packages")
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) handleDriveMountCancel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if isNonColabNodeKey(name) {
		writeJSON(w, http.StatusOK, map[string]any{
			"state": colab.DriveMountState{
				Session: name,
				Stage:   "idle",
				Mounted: false,
			},
		})
		return
	}
	st := s.colabSvc.CancelDriveMount(name)
	writeJSON(w, http.StatusOK, map[string]any{"state": st})
}

func (s *Server) handleTerminalWS(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	s.terminal.HandleWS(w, r, name)
}
