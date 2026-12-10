package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/nodes"
)

func (s *Server) handleListManagedTasks(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	if r.URL.Query().Get("refresh") == "1" {
		if s.nodeReg != nil {
			s.nodeReg.RefreshAsync()
		}
		s.jasna.RefreshAllOnlineOverviewsAsync()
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
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.task_cancelled", fmt.Sprintf("已取消任务 · %s", t.Title), "", t.AssignedNode, id, "jasna")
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
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_resume_failed", fmt.Sprintf("重试/恢复编码任务失败 (%s)", id), extractErrDetail(err), "", id, "jasna")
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
	tail := parseLogTailQuery(r.URL.Query().Get("tail"))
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
	tail := parseLogTailQuery(r.URL.Query().Get("tail"))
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

type setJasnaNodeDispatchStateRequest struct {
	NodeKey  string `json:"node_key"`
	Disabled bool   `json:"disabled"`
}

func (s *Server) handleSetJasnaNodeDispatchState(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	var req setJasnaNodeDispatchStateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点状态更新请求体", "")
		return
	}
	cleanKey := strings.TrimSpace(req.NodeKey)
	if cleanKey == "" {
		writeError(w, http.StatusBadRequest, "节点标识不能为空", "")
		return
	}
	node, snap, err := s.jasna.SetNodeDispatchDisabled(r.Context(), cleanKey, req.Disabled)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	nodeLabel := strings.TrimSpace(node.Name)
	if nodeLabel == "" {
		nodeLabel = cleanKey
	}
	if req.Disabled {
		s.recordEvent(eventlog.LevelWarning, eventlog.CategoryJasna, "jasna.node_dispatch_disabled", fmt.Sprintf("手动停用节点 %s 任务派发", nodeLabel), "已停止向该节点下发新任务（运行中任务不受影响）", cleanKey, "", "jasna")
	} else {
		s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.node_dispatch_enabled", fmt.Sprintf("恢复启用节点 %s 任务派发", nodeLabel), "已恢复向该节点下发新任务", cleanKey, "", "jasna")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"node_key": cleanKey,
		"disabled": req.Disabled,
		"node":     node,
		"snapshot": snap,
	})
}

type batchDeployNodesRequest struct {
	Nodes             []string `json:"nodes"`
	Update            bool     `json:"update,omitempty"`
	ApplyConfig       bool     `json:"apply_config,omitempty"`
	WorkDir           string   `json:"work_dir,omitempty"`
	JasnaRoot         string   `json:"jasna_root,omitempty"`
	DownloadDir       string   `json:"download_dir,omitempty"`
	OutputDir         string   `json:"output_dir,omitempty"`
	UploadMode        string   `json:"upload_mode,omitempty"`
	LocalCopyDir      string   `json:"local_copy_dir,omitempty"`
	ReleaseVersion       string   `json:"release_version,omitempty"`
	MaxConcurrent        int      `json:"max_concurrent,omitempty"`
	AutoUpgradeWorker    *bool    `json:"auto_upgrade_worker,omitempty"`
	DownloadWeights      *bool    `json:"download_weights,omitempty"`
	WeightDownloadMethod string   `json:"weight_download_method,omitempty"`
	SyncRcloneConfig     bool     `json:"sync_rclone_config,omitempty"`
	RcloneConfig         string   `json:"rclone_config,omitempty"`
	AutoActivate         bool     `json:"auto_activate,omitempty"`
	PreferredKeyIDs      []string `json:"preferred_key_ids,omitempty"`
}

type batchDeployNodeResult struct {
	NodeKey string              `json:"node_key"`
	Name    string              `json:"name,omitempty"`
	OK      bool                `json:"ok"`
	Stage   string              `json:"stage,omitempty"`
	Message string              `json:"message,omitempty"`
	Error   string              `json:"error,omitempty"`
	Deploy  *jasna.DeployStatus `json:"deploy,omitempty"`
}

type batchDeployNodesResponse struct {
	Total             int                           `json:"total"`
	Started           int                           `json:"started"`
	Succeeded         int                           `json:"succeeded"`
	Failed            int                           `json:"failed"`
	Queued            bool                          `json:"queued,omitempty"`
	Results           []batchDeployNodeResult       `json:"results"`
	KeyAllocationPlan []jasna.KeyAllocationPlanItem `json:"key_allocation_plan,omitempty"`
}

func validateBatchUnixDir(raw, label string) (string, error) {
	return validateNodeUnixDir(raw, label)
}

func validateBatchSubdirOrUnixDir(raw, label string) (string, error) {
	return validateNodeSubdirOrUnixDir(raw, label)
}

func applyBatchDeployNodeOverride(ov **config.AccountJasnaOverride, uploadMode, localCopyDir string, applyCfg bool) {
	if !applyCfg {
		return
	}
	if uploadMode == "" && localCopyDir == "" {
		return
	}
	if *ov == nil {
		*ov = &config.AccountJasnaOverride{}
	}
	if uploadMode != "" {
		(*ov).UploadMode = uploadMode
	}
	if localCopyDir != "" {
		(*ov).LocalCopyDir = localCopyDir
	}
}

func (s *Server) handleBatchDeployNodes(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	var req batchDeployNodesRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的批量部署请求体", "")
		return
	}

	seen := make(map[string]struct{}, len(req.Nodes))
	selectedKeys := make([]string, 0, len(req.Nodes))
	for _, raw := range req.Nodes {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		selectedKeys = append(selectedKeys, key)
	}
	if len(selectedKeys) == 0 {
		writeError(w, http.StatusBadRequest, "请至少选择一个算力节点", "")
		return
	}

	uploadMode := strings.ToLower(strings.TrimSpace(req.UploadMode))
	switch uploadMode {
	case "", "none", "local_dir", "rclone":
	case "drive_mount":
		writeError(w, http.StatusBadRequest, "Google Drive 挂载目录仅支持在单个节点中独立配置", "")
		return
	default:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("不支持的上传通道 %q，仅支持 none / local_dir / rclone", req.UploadMode), "")
		return
	}

	workDir, err := validateBatchUnixDir(req.WorkDir, "节点工作目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	jasnaRoot, err := validateBatchUnixDir(req.JasnaRoot, "Jasna 安装目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	downloadDir, err := validateBatchSubdirOrUnixDir(req.DownloadDir, "默认下载 / 输入目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	outputDir, err := validateBatchSubdirOrUnixDir(req.OutputDir, "默认输出目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	localCopyDir, err := validateBatchSubdirOrUnixDir(req.LocalCopyDir, "上传 / 归档目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	releaseVersion := strings.TrimSpace(req.ReleaseVersion)
	maxConc := req.MaxConcurrent
	if maxConc > config.MaxNodeConcurrent {
		maxConc = config.MaxNodeConcurrent
	} else if maxConc < 0 {
		maxConc = 0
	}

	inlineRclone := strings.ReplaceAll(strings.TrimSpace(req.RcloneConfig), "\r\n", "\n")
	if req.SyncRcloneConfig || inlineRclone != "" {
		if !req.ApplyConfig || uploadMode != "rclone" {
			writeError(w, http.StatusBadRequest, "仅在同步下发公共配置并将上传通道设为 rclone 时，才允许同步 rclone.conf", "")
			return
		}
		if req.SyncRcloneConfig && inlineRclone == "" {
			writeError(w, http.StatusBadRequest, "请粘贴或导入 rclone.conf 内容", "")
			return
		}
	}
	oneShotRclone := ""
	if req.SyncRcloneConfig {
		oneShotRclone = inlineRclone
	}

	if s.store != nil && req.ApplyConfig {
		selectedSSH := make(map[string]struct{})
		selectedColab := make(map[string]struct{})
		localSelected := false
		for _, k := range selectedKeys {
			if nk, err := nodes.ParseNodeKey(k); err == nil {
				switch nk.Provider {
				case nodes.ProviderLocal:
					localSelected = true
				case nodes.ProviderSSH:
					if nk.ID != "" {
						selectedSSH[nk.ID] = struct{}{}
					}
				case nodes.ProviderColab:
					if ref, refErr := colab.ParseSessionRef(k, config.DefaultSystemAccountID); refErr == nil {
						selectedColab[ref.StorageKey()] = struct{}{}
					}
				}
			}
		}

		if _, err := s.store.Update(func(c *config.AppConfig) {
			if workDir != "" {
				c.Jasna.WorkDir = workDir
			}
			if jasnaRoot != "" {
				c.Jasna.JasnaRoot = jasnaRoot
			}
			if downloadDir != "" {
				c.Jasna.DownloadDir = downloadDir
			}
			if outputDir != "" {
				c.Jasna.OutputDir = outputDir
			}
			// Never persist upload_mode = "rclone" into global defaults so new nodes stay clean unless explicitly configured.
			if uploadMode == "rclone" {
				if c.Jasna.UploadMode == "rclone" {
					c.Jasna.UploadMode = "none"
					c.Jasna.AutoUpload = false
				}
			} else if uploadMode != "" {
				c.Jasna.UploadMode = uploadMode
				c.Jasna.AutoUpload = uploadMode != "none"
			}
			if localCopyDir != "" {
				c.Jasna.LocalCopyDir = localCopyDir
			}
			if releaseVersion != "" {
				c.Jasna.ReleaseVersion = releaseVersion
			}
			if maxConc > 0 {
				c.Jasna.MaxConcurrent = maxConc
			}
			if req.AutoUpgradeWorker != nil {
				c.Jasna.AutoUpgradeWorker = *req.AutoUpgradeWorker
			}
			// Never persist rclone_config into global/node config; it is strictly one-shot per node.
			c.Jasna.RcloneConfig = ""

			if localSelected {
				if workDir != "" {
					c.LocalNode.WorkDir = workDir
				}
				if jasnaRoot != "" {
					c.LocalNode.JasnaRoot = jasnaRoot
				}
				if downloadDir != "" {
					c.LocalNode.DownloadDir = downloadDir
				}
				if outputDir != "" {
					c.LocalNode.OutputDir = outputDir
				}
				if maxConc > 0 {
					c.LocalNode.MaxConcurrent = maxConc
				}
				if uploadMode != "" || localCopyDir != "" {
					applyBatchDeployNodeOverride(&c.LocalNode.JasnaOverride, uploadMode, localCopyDir, true)
				}
			}

			if len(selectedSSH) > 0 {
				for i := range c.SSHNodes {
					if _, ok := selectedSSH[c.SSHNodes[i].ID]; !ok {
						continue
					}
					if workDir != "" {
						c.SSHNodes[i].WorkDir = workDir
					}
					if jasnaRoot != "" {
						c.SSHNodes[i].JasnaRoot = jasnaRoot
					}
					if downloadDir != "" {
						c.SSHNodes[i].DownloadDir = downloadDir
					}
					if outputDir != "" {
						c.SSHNodes[i].OutputDir = outputDir
					}
					if maxConc > 0 {
						c.SSHNodes[i].MaxConcurrent = maxConc
					}
					if uploadMode != "" || localCopyDir != "" {
						applyBatchDeployNodeOverride(&c.SSHNodes[i].JasnaOverride, uploadMode, localCopyDir, true)
					}
				}
			}

			if len(selectedColab) > 0 && (jasnaRoot != "" || downloadDir != "" || outputDir != "" || maxConc > 0 || uploadMode == "rclone" || localCopyDir != "") {
				if c.ColabSessionOverrides == nil {
					c.ColabSessionOverrides = make(map[string]*config.AccountJasnaOverride)
				}
				for sessKey := range selectedColab {
					ov := c.ColabSessionOverrides[sessKey]
					if ov == nil {
						ov = &config.AccountJasnaOverride{}
						c.ColabSessionOverrides[sessKey] = ov
					}
					if jasnaRoot != "" {
						ov.JasnaRoot = jasnaRoot
					}
					if downloadDir != "" {
						ov.DownloadDir = downloadDir
					}
					if outputDir != "" {
						ov.OutputDir = outputDir
					}
					if maxConc > 0 {
						ov.MaxConcurrent = maxConc
					}
					if uploadMode != "" {
						ov.UploadMode = uploadMode
					}
					if localCopyDir != "" {
						ov.LocalCopyDir = localCopyDir
					}
				}
			}
		}); err != nil {
			writeError(w, http.StatusInternalServerError, "保存批量部署配置失败: "+err.Error(), "")
			return
		}

		if workDir != "" || jasnaRoot != "" || downloadDir != "" || outputDir != "" || localCopyDir != "" {
			if localSelected {
				go s.ensureNodeConfiguredDirs(config.LocalNodeKey)
			}
			for id := range selectedSSH {
				go s.ensureNodeConfiguredDirs(nodes.FormatSSHNodeKey(id))
			}
			for key := range selectedColab {
				go s.ensureNodeConfiguredDirs(key)
			}
		}

		if req.AutoUpgradeWorker != nil && s.jasna != nil {
			s.jasna.OnAutoUpgradeWorkerChanged(*req.AutoUpgradeWorker)
		}
		if (uploadMode != "" || localCopyDir != "") && s.jasna != nil {
			for _, key := range selectedKeys {
				s.jasna.SyncActiveTasksUploadConfigAsync(key)
			}
		}
	}

	nameByKey := make(map[string]string, len(selectedKeys))
	if s.store != nil {
		cfg := s.store.Get()
		nameByKey[config.LocalNodeKey] = cfg.LocalNode.Name
		for _, n := range cfg.SSHNodes {
			nameByKey[nodes.FormatSSHNodeKey(n.ID)] = n.Name
		}
	}

	results := make([]batchDeployNodeResult, 0, len(selectedKeys))
	for _, key := range selectedKeys {
		results = append(results, batchDeployNodeResult{
			NodeKey: key,
			Name:    nameByKey[key],
			OK:      true,
			Stage:   "queued",
			Message: "已转入后台下发部署",
		})
		s.jasna.MarkDeployQueued(key, "正在后台下发部署")
	}

	s.recordEvent(
		eventlog.LevelInfo,
		eventlog.CategoryJasna,
		"jasna.batch_deploy_queued",
		fmt.Sprintf("已提交批量部署后台任务（共 %d 台节点）", len(selectedKeys)),
		"",
		"",
		"",
		"jasna",
	)
	s.jasna.EmitTaskPoolSnapshot()

	var keyPlan []jasna.KeyAllocationPlanItem
	planByNode := make(map[string]jasna.KeyAllocationPlanItem)
	if req.AutoActivate && s.jasna != nil {
		keyPlan = s.jasna.AllocateKeysForNodes(selectedKeys, req.PreferredKeyIDs, false)
		for _, item := range keyPlan {
			planByNode[item.NodeKey] = item
		}
	}

	applyConfig := req.ApplyConfig
	doUpdate := req.Update
	downloadWeights := req.DownloadWeights
	weightDownloadMethod := strings.TrimSpace(req.WeightDownloadMethod)
	keysCopy := append([]string(nil), selectedKeys...)
	s.jasna.GoBackground(func(bgCtx context.Context) {
		ctx, cancel := context.WithTimeout(bgCtx, 5*time.Minute)
		defer cancel()

		var (
			wg        sync.WaitGroup
			mu        sync.Mutex
			started   int
			succeeded int
			failed    int
		)
		sem := make(chan struct{}, 4)
		for _, nodeKey := range keysCopy {
			wg.Add(1)
			go func(key string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				if applyConfig {
					s.ensureNodeConfiguredDirs(key)
				}
				st, err := s.jasna.Deploy(ctx, key, jasna.DeployRequest{
					Version:              releaseVersion,
					Update:               doUpdate,
					DownloadWeights:      downloadWeights,
					WeightDownloadMethod: weightDownloadMethod,
					RcloneConfig:         oneShotRclone,
				})
				if err != nil {
					mu.Lock()
					failed++
					mu.Unlock()
					s.jasna.MarkDeployFailed(key, err.Error())
					label := nameByKey[key]
					if label == "" {
						label = key
					}
					s.recordEvent(
						eventlog.LevelError,
						eventlog.CategoryJasna,
						"jasna.batch_deploy_node_failed",
						fmt.Sprintf("节点批量部署下发失败 (%s)", label),
						err.Error(),
						key,
						"",
						"jasna",
					)
					return
				}
				alreadySucceeded := st != nil && st.Stage == "succeeded"
				if planItem, ok := planByNode[key]; ok && planItem.Action == "activate" && planItem.KeyID != "" {
					s.jasna.GoBackground(func(watchCtx context.Context) {
						s.autoActivateNodeAfterDeploy(watchCtx, key, nameByKey[key], planItem, alreadySucceeded)
					})
				}
				if alreadySucceeded {
					mu.Lock()
					succeeded++
					mu.Unlock()
					s.jasna.MarkDeploySucceeded(key, st)
					return
				}
				mu.Lock()
				started++
				mu.Unlock()
				s.jasna.ClearPendingDeploy(key)
				s.jasna.EmitTaskPoolSnapshot()
			}(nodeKey)
		}
		wg.Wait()

		s.jasna.EmitTaskPoolSnapshot()
		lvl := eventlog.LevelInfo
		if failed > 0 && started == 0 && succeeded == 0 {
			lvl = eventlog.LevelError
		} else if failed > 0 {
			lvl = eventlog.LevelWarning
		}
		s.recordEvent(
			lvl,
			eventlog.CategoryJasna,
			"jasna.batch_deploy",
			fmt.Sprintf("批量部署下发完成（共 %d 台，启动 %d，已最新 %d，失败 %d）", len(keysCopy), started, succeeded, failed),
			"",
			"",
			"",
			"jasna",
		)
	})

	resp := batchDeployNodesResponse{
		Total:             len(results),
		Started:           len(results),
		Queued:            true,
		Results:           results,
		KeyAllocationPlan: keyPlan,
	}
	writeJSON(w, http.StatusOK, resp)
}

func isDeployRuntimeReady(ov *jasna.DeviceOverview) bool {
	if ov == nil || !ov.Env.JasnaInstalled {
		return false
	}
	if ov.Deploy == nil || ov.Deploy.Stage == "succeeded" || ov.Deploy.Stage == "idle" {
		return true
	}
	for _, st := range ov.Deploy.Stages {
		if st.Key == "runtime" && st.Status == "done" {
			return true
		}
	}
	return false
}

func (s *Server) autoActivateNodeAfterDeploy(bgCtx context.Context, nodeKey, nodeName string, plan jasna.KeyAllocationPlanItem, alreadySucceeded bool) {
	if s.jasna == nil || plan.KeyID == "" {
		return
	}
	label := strings.TrimSpace(nodeName)
	if label == "" {
		label = nodeKey
	}
	if !alreadySucceeded {
		waitCtx, cancel := context.WithTimeout(bgCtx, 20*time.Minute)
		defer cancel()
		ticker := time.NewTicker(8 * time.Second)
		defer ticker.Stop()

		ready := false
		for !ready {
			pollCtx, pollCancel := context.WithTimeout(waitCtx, 25*time.Second)
			ov, err := s.jasna.GetOverview(pollCtx, nodeKey)
			pollCancel()
			if err == nil && ov != nil {
				if ov.Deploy != nil && ov.Deploy.Stage == "failed" {
					s.recordEvent(
						eventlog.LevelWarning,
						eventlog.CategoryJasna,
						"jasna.auto_activate_skipped",
						fmt.Sprintf("节点部署失败，已取消自动激活 (%s)", label),
						ov.Deploy.Error,
						nodeKey,
						"",
						"jasna",
					)
					return
				}
				for _, activatedID := range ov.Env.ActivatedKeyIDs {
					if activatedID == plan.KeyID {
						return
					}
				}
				if isDeployRuntimeReady(ov) {
					ready = true
					break
				}
			}
			select {
			case <-waitCtx.Done():
				s.recordEvent(
					eventlog.LevelWarning,
					eventlog.CategoryJasna,
					"jasna.auto_activate_timeout",
					fmt.Sprintf("等待节点部署就绪超时，未自动激活 (%s)", label),
					fmt.Sprintf("目标 Key: %s", plan.KeyName),
					nodeKey,
					"",
					"jasna",
				)
				return
			case <-ticker.C:
			}
		}
	}

	actCtx, actCancel := context.WithTimeout(bgCtx, 2*time.Minute)
	defer actCancel()
	res, err := s.jasna.ActivateOnlineWithOptions(actCtx, nodeKey, jasna.ActivateNodeRequest{KeyID: plan.KeyID})
	if err != nil {
		s.recordEvent(
			eventlog.LevelWarning,
			eventlog.CategoryJasna,
			"jasna.auto_activate_failed",
			fmt.Sprintf("部署后自动激活失败 (%s)", label),
			err.Error(),
			nodeKey,
			"",
			"jasna",
		)
		return
	}
	detail := ""
	if res != nil && res.KeyName != "" {
		detail = fmt.Sprintf("Key: %s (%s)", res.KeyName, res.MaskedCode)
	}
	s.jasna.EmitKeysSnapshot()
	s.recordEvent(
		eventlog.LevelSuccess,
		eventlog.CategoryJasna,
		"jasna.auto_activated",
		fmt.Sprintf("部署后自动激活成功 (%s)", label),
		detail,
		nodeKey,
		"",
		"jasna",
	)
}
