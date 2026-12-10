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

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/jasna"
	"jasna-studio/internal/nodes"
)

func (s *Server) handleGetJasnaConfig(w http.ResponseWriter, r *http.Request) {
	eff := s.store.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"config":            config.Sanitized(eff).Jasna,
		"license_set":       false,
		"license_masked":    "",
		"rclone_config_set": false,
	})
}

func (s *Server) handleUpdateJasnaConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		config.JasnaConfig
		UploadSuffix      *string                   `json:"upload_suffix"`
		TaskPresets       *[]config.JasnaTaskPreset `json:"task_presets"`
		AutoUpgradeWorker *bool                     `json:"auto_upgrade_worker"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 Jasna 配置 JSON", "")
		return
	}

	if normWorkDir, err := validateNodeUnixDir(body.WorkDir, "默认节点工作目录"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	} else {
		body.WorkDir = normWorkDir
	}
	if normJasnaRoot, err := validateNodeUnixDir(body.JasnaRoot, "默认 Jasna 安装目录"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	} else {
		body.JasnaRoot = normJasnaRoot
	}
	if normDownloadDir, err := validateNodeSubdirOrUnixDir(body.DownloadDir, "默认下载 / 输入目录"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	} else {
		body.DownloadDir = normDownloadDir
	}
	if normOutputDir, err := validateNodeSubdirOrUnixDir(body.OutputDir, "默认输出目录"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	} else {
		body.OutputDir = normOutputDir
	}
	if normLocalCopyDir, err := validateNodeSubdirOrUnixDir(body.LocalCopyDir, "默认本地归档目录"); err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	} else {
		body.LocalCopyDir = normLocalCopyDir
	}

	normGPU, err := config.NormalizeGPUIndex(body.GPUIndex)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	body.GPUIndex = normGPU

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
		presets := *body.TaskPresets
		for i := range presets {
			p := &presets[i]
			if strings.TrimSpace(p.Name) == "" {
				continue
			}
			presetGPU, err := config.NormalizeGPUIndex(p.GPUIndex)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error(), "")
				return
			}
			p.GPUIndex = presetGPU
			if _, err := config.NormalizeUploadSuffix(p.UploadSuffix); err != nil {
				writeError(w, http.StatusBadRequest, err.Error(), "")
				return
			}
			inDir := strings.TrimSpace(p.InputDir)
			if inDir != "" {
				if (!strings.HasPrefix(inDir, "/") && !strings.HasPrefix(inDir, "~/")) || strings.ContainsAny(inDir, "\r\n\x00") || path.Clean(inDir) == "/" {
					writeError(w, http.StatusBadRequest, "预设输入目录必须是以 / 或 ~/ 开头的有效节点路径且不能为根目录 /", "")
					return
				}
			}
			outDir := strings.TrimSpace(p.OutputDir)
			if outDir != "" {
				if (!strings.HasPrefix(outDir, "/") && !strings.HasPrefix(outDir, "~/")) || strings.ContainsAny(outDir, "\r\n\x00") || path.Clean(outDir) == "/" {
					writeError(w, http.StatusBadRequest, "预设输出目录必须是以 / 或 ~/ 开头的有效节点路径且不能为根目录 /", "")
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
		prevUploadSuffix := c.Jasna.UploadSuffix
		prevPresets := c.Jasna.TaskPresets
		prevAutoUpgradeWorker := c.Jasna.AutoUpgradeWorker
		c.Jasna = body.JasnaConfig
		c.Jasna.LicenseCode = ""
		// Never store shared global rclone_config; rclone is strictly one-shot per node.
		c.Jasna.RcloneConfig = ""
		if body.AutoUpgradeWorker != nil {
			c.Jasna.AutoUpgradeWorker = *body.AutoUpgradeWorker
		} else {
			c.Jasna.AutoUpgradeWorker = prevAutoUpgradeWorker
		}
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
	})
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.config_save_failed", "保存 Jasna 默认配置失败", err.Error(), "", "", "jasna")
		writeError(w, http.StatusInternalServerError, "保存 Jasna 配置失败: "+err.Error(), "")
		return
	}

	if s.jasna != nil {
		s.jasna.OnAutoUpgradeWorkerChanged(updated.Jasna.AutoUpgradeWorker)
		s.jasna.InvalidateAllRcloneQuotaCache()
		s.jasna.SyncAllOnlineActiveTasksUploadConfigAsync()
		s.broadcastEnrichedSessions()
		s.jasna.NotifyQuotaUpdated()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"config":            config.Sanitized(updated).Jasna,
		"license_set":       false,
		"license_masked":    "",
		"rclone_config_set": false,
	})
}

type sessionJasnaConfigValues struct {
	WorkDir                string `json:"work_dir"`
	JasnaRoot              string `json:"jasna_root"`
	DownloadDir            string `json:"download_dir"`
	OutputDir              string `json:"output_dir"`
	ReleaseVersion         string `json:"release_version"`
	MaxConcurrent          int    `json:"max_concurrent"`
	GPUIndex               string `json:"gpu_index"`
	UploadMode             string `json:"upload_mode"`
	LocalCopyDir           string `json:"local_copy_dir"`
	UploadSuffix           string `json:"upload_suffix"`
	UploadSuffixOverridden bool   `json:"upload_suffix_overridden"`
	DriveDest              string `json:"drive_dest"`
	DriveMountDir          string `json:"drive_mount_dir"`
	DriveChunkSize         string `json:"drive_chunk_size"`
	DriveTransfers         int    `json:"drive_transfers"`
}

type sessionJasnaEffectiveValues struct {
	WorkDir        string `json:"work_dir"`
	JasnaRoot      string `json:"jasna_root"`
	DownloadDir    string `json:"download_dir"`
	OutputDir      string `json:"output_dir"`
	ReleaseVersion string `json:"release_version"`
	MaxConcurrent  int    `json:"max_concurrent"`
	GPUIndex       string `json:"gpu_index"`
	UploadMode     string `json:"upload_mode"`
	LocalCopyDir   string `json:"local_copy_dir"`
	UploadSuffix   string `json:"upload_suffix"`
	DriveDest      string `json:"drive_dest"`
	DriveMountDir  string `json:"drive_mount_dir"`
	DriveChunkSize string `json:"drive_chunk_size"`
	DriveTransfers int    `json:"drive_transfers"`
}

type sessionJasnaConfigResponse struct {
	Session               string                      `json:"session"`
	Provider              string                      `json:"provider"`
	NodeName              string                      `json:"node_name"`
	AccountID             string                      `json:"account_id,omitempty"`
	AccountName           string                      `json:"account_name,omitempty"`
	SupportsDriveMount    bool                        `json:"supports_drive_mount"`
	SupportsGPUIndex      bool                        `json:"supports_gpu_index"`
	SupportsWorkDir       bool                        `json:"supports_work_dir"`
	Config                sessionJasnaConfigValues    `json:"config"`
	Effective             sessionJasnaEffectiveValues `json:"effective"`
	NodeRcloneConfigSet   bool                        `json:"node_rclone_config_set"`
	GlobalRcloneConfigSet bool                        `json:"global_rclone_config_set"`
	RcloneConfigSet       bool                        `json:"rclone_config_set"`
	RcloneRemotes         []string                    `json:"rclone_remotes,omitempty"`
	SyncedTaskIDs         []string                    `json:"synced_task_ids,omitempty"`
}

type sessionJasnaConfigUpdateRequest struct {
	WorkDir           *string `json:"work_dir"`
	JasnaRoot         *string `json:"jasna_root"`
	DownloadDir       *string `json:"download_dir"`
	OutputDir         *string `json:"output_dir"`
	ReleaseVersion    *string `json:"release_version"`
	MaxConcurrent     *int    `json:"max_concurrent"`
	GPUIndex          *string `json:"gpu_index"`
	UploadMode        *string `json:"upload_mode"`
	LocalCopyDir      *string `json:"local_copy_dir"`
	UploadSuffix      *string `json:"upload_suffix"`
	ClearUploadSuffix bool    `json:"clear_upload_suffix"`
	DriveDest         *string `json:"drive_dest"`
	DriveMountDir     *string `json:"drive_mount_dir"`
	DriveChunkSize    *string `json:"drive_chunk_size"`
	DriveTransfers    *int    `json:"drive_transfers"`
	RcloneConfig      *string `json:"rclone_config"`
	ClearRcloneConfig bool    `json:"clear_rclone_config"`
}

func validateNodeUnixDir(raw, label string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("%s 不能包含换行或非法控制字符", label)
	}
	if s == "~" {
		return "~", nil
	}
	if !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "~/") {
		return "", fmt.Errorf("%s 必须是以 / 或 ~/ 开头的有效节点路径且不能为根目录 /", label)
	}
	if strings.HasPrefix(s, "/") && path.Clean(s) == "/" {
		return "", fmt.Errorf("%s 必须是以 / 或 ~/ 开头的有效节点路径且不能为根目录 /", label)
	}
	return s, nil
}

func validateOptionalNodeDir(raw *string, label string) (string, bool, error) {
	if raw == nil {
		return "", false, nil
	}
	cleaned, err := validateNodeUnixDir(*raw, label)
	if err != nil {
		return "", false, err
	}
	return cleaned, true, nil
}

func validateNodeSubdirOrUnixDir(raw, label string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("%s 不能包含换行或非法控制字符", label)
	}
	if s == "~" || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "/") {
		return validateNodeUnixDir(s, label)
	}
	cleaned := config.CleanOptionalSubdirOrUnixDir(s)
	if cleaned == "" {
		return "", fmt.Errorf("%s 必须是相对 work_dir 的合法子目录，或以 / 或 ~/ 开头的有效路径且不能为根目录 /", label)
	}
	return cleaned, nil
}

func validateOptionalNodeSubdirOrUnixDir(raw *string, label string) (string, bool, error) {
	if raw == nil {
		return "", false, nil
	}
	cleaned, err := validateNodeSubdirOrUnixDir(*raw, label)
	if err != nil {
		return "", false, err
	}
	return cleaned, true, nil
}

func populateConfigOverrideValues(cfgVal *sessionJasnaConfigValues, ov *config.AccountJasnaOverride, includeDriveMount bool) {
	if ov == nil {
		return
	}
	cfgVal.ReleaseVersion = ov.ReleaseVersion
	cfgVal.UploadMode = ov.UploadMode
	if !includeDriveMount && strings.EqualFold(cfgVal.UploadMode, "drive_mount") {
		cfgVal.UploadMode = ""
	}
	cfgVal.LocalCopyDir = ov.LocalCopyDir
	cfgVal.DriveDest = ov.DriveDest
	if includeDriveMount {
		cfgVal.DriveMountDir = ov.DriveMountDir
	}
	cfgVal.DriveChunkSize = ov.DriveChunkSize
	cfgVal.DriveTransfers = ov.DriveTransfers
	if ov.UploadSuffix != nil {
		cfgVal.UploadSuffix = *ov.UploadSuffix
		cfgVal.UploadSuffixOverridden = true
	}
}

func makeEffectiveJasnaValues(j config.JasnaConfig, workDir, jasnaRoot, downloadDir, outputDir string, includeDriveMount bool) sessionJasnaEffectiveValues {
	driveMountDir := ""
	if includeDriveMount {
		driveMountDir = j.DriveMountDir
	}
	maxConc := j.MaxConcurrent
	if maxConc <= 0 {
		maxConc = 1
	} else if maxConc > 3 {
		maxConc = 3
	}
	return sessionJasnaEffectiveValues{
		WorkDir:        workDir,
		JasnaRoot:      jasnaRoot,
		DownloadDir:    downloadDir,
		OutputDir:      outputDir,
		ReleaseVersion: j.ReleaseVersion,
		MaxConcurrent:  maxConc,
		GPUIndex:       j.GPUIndex,
		UploadMode:     j.UploadMode,
		LocalCopyDir:   j.LocalCopyDir,
		UploadSuffix:   j.UploadSuffix,
		DriveDest:      j.DriveDest,
		DriveMountDir:  driveMountDir,
		DriveChunkSize: j.DriveChunkSize,
		DriveTransfers: j.DriveTransfers,
	}
}

func (s *Server) buildSessionJasnaConfigResponse(session string) (sessionJasnaConfigResponse, int, error) {
	raw := strings.TrimSpace(session)
	if raw == "" {
		return sessionJasnaConfigResponse{}, http.StatusBadRequest, errors.New("请指定算力节点标识")
	}
	nk, err := nodes.ParseNodeKey(raw)
	if err != nil {
		return sessionJasnaConfigResponse{}, http.StatusBadRequest, err
	}
	resolvePaths := func(effCfg config.JasnaConfig, fallbackWorkDir string) (workDir, jasnaRoot, dlDir, outDir string) {
		if s.nodeReg != nil {
			wd, jr, dl, od := s.nodeReg.ResolveNodePathsFull(nk.Raw)
			if strings.TrimSpace(wd) != "" {
				return wd, jr, dl, od
			}
		}
		return fallbackWorkDir, effCfg.JasnaRoot, effCfg.DownloadDir, strings.TrimSpace(effCfg.OutputDir)
	}

	liveRcloneState := func(sessionKey string) (bool, []string) {
		var ov *jasna.DeviceOverview
		if s.jasna != nil {
			ov = s.jasna.CachedOverview(sessionKey)
		}
		set := ov != nil && ov.Env.RcloneConfigured
		var remotes []string
		if ov != nil && len(ov.Env.RcloneRemotes) > 0 {
			remotes = append(remotes, ov.Env.RcloneRemotes...)
		}
		return set, remotes
	}

	switch nk.Provider {
	case nodes.ProviderLocal:
		ln := s.store.GetLocalNode()
		eff := s.store.ResolveLocalNodeJasnaConfig()
		wdFallback := strings.TrimSpace(ln.WorkDir)
		if wdFallback == "" {
			wdFallback = config.DefaultNonColabWorkDir
		}
		wd, jr, dl, od := resolvePaths(eff, wdFallback)
		cfgVal := sessionJasnaConfigValues{
			WorkDir:       ln.WorkDir,
			JasnaRoot:     ln.JasnaRoot,
			DownloadDir:   ln.DownloadDir,
			OutputDir:     ln.OutputDir,
			MaxConcurrent: ln.MaxConcurrent,
			GPUIndex:      ln.GPUIndex,
		}
		populateConfigOverrideValues(&cfgVal, ln.JasnaOverride, false)
		liveSet, remotes := liveRcloneState(config.LocalNodeKey)
		return sessionJasnaConfigResponse{
			Session:               config.LocalNodeKey,
			Provider:              string(nodes.ProviderLocal),
			NodeName:              ln.Name,
			SupportsDriveMount:    false,
			SupportsGPUIndex:      true,
			SupportsWorkDir:       true,
			Config:                cfgVal,
			Effective:             makeEffectiveJasnaValues(eff, wd, jr, dl, od, false),
			NodeRcloneConfigSet:   liveSet,
			GlobalRcloneConfigSet: false,
			RcloneConfigSet:       liveSet,
			RcloneRemotes:         remotes,
		}, http.StatusOK, nil

	case nodes.ProviderSSH:
		node, ok := s.store.GetSSHNode(nk.ID)
		if !ok {
			return sessionJasnaConfigResponse{}, http.StatusNotFound, fmt.Errorf("SSH 节点 %q 不存在", nk.ID)
		}
		eff := s.store.ResolveSSHNodeJasnaConfig(nk.ID)
		wdFallback := strings.TrimSpace(node.WorkDir)
		if wdFallback == "" {
			wdFallback = config.DefaultNonColabWorkDir
		}
		wd, jr, dl, od := resolvePaths(eff, wdFallback)
		cfgVal := sessionJasnaConfigValues{
			WorkDir:       node.WorkDir,
			JasnaRoot:     node.JasnaRoot,
			DownloadDir:   node.DownloadDir,
			OutputDir:     node.OutputDir,
			MaxConcurrent: node.MaxConcurrent,
			GPUIndex:      node.GPUIndex,
		}
		populateConfigOverrideValues(&cfgVal, node.JasnaOverride, false)
		liveSet, remotes := liveRcloneState(nk.Raw)
		return sessionJasnaConfigResponse{
			Session:               nk.Raw,
			Provider:              string(nodes.ProviderSSH),
			NodeName:              node.Name,
			SupportsDriveMount:    false,
			SupportsGPUIndex:      true,
			SupportsWorkDir:       true,
			Config:                cfgVal,
			Effective:             makeEffectiveJasnaValues(eff, wd, jr, dl, od, false),
			NodeRcloneConfigSet:   liveSet,
			GlobalRcloneConfigSet: false,
			RcloneConfigSet:       liveSet,
			RcloneRemotes:         remotes,
		}, http.StatusOK, nil

	default:
		ref, parseErr := colab.ParseSessionRef(raw, config.DefaultSystemAccountID)
		if parseErr != nil {
			return sessionJasnaConfigResponse{}, http.StatusBadRequest, parseErr
		}
		acc := s.store.ResolveAccount(ref.AccountID)
		sessionKey := ref.StorageKey()
		sessOv := s.store.GetColabSessionJasnaOverride(sessionKey)
		eff := s.store.ResolveColabSessionJasnaConfig(acc.ID, sessionKey)
		wd, jr, dl, od := resolvePaths(eff, "/content")
		cfgVal := sessionJasnaConfigValues{
			WorkDir: "/content",
		}
		if sessOv != nil {
			cfgVal.JasnaRoot = sessOv.JasnaRoot
			cfgVal.DownloadDir = sessOv.DownloadDir
			cfgVal.OutputDir = sessOv.OutputDir
			cfgVal.MaxConcurrent = sessOv.MaxConcurrent
		}
		populateConfigOverrideValues(&cfgVal, sessOv, true)
		liveSet, remotes := liveRcloneState(sessionKey)
		return sessionJasnaConfigResponse{
			Session:               sessionKey,
			Provider:              string(nodes.ProviderColab),
			NodeName:              ref.SessionName,
			AccountID:             acc.ID,
			AccountName:           acc.Name,
			SupportsDriveMount:    true,
			SupportsGPUIndex:      false,
			SupportsWorkDir:       false,
			Config:                cfgVal,
			Effective:             makeEffectiveJasnaValues(eff, wd, jr, dl, od, true),
			NodeRcloneConfigSet:   liveSet,
			GlobalRcloneConfigSet: false,
			RcloneConfigSet:       liveSet,
			RcloneRemotes:         remotes,
		}, http.StatusOK, nil
	}
}

func (s *Server) handleGetSessionJasnaConfig(w http.ResponseWriter, r *http.Request) {
	session := r.PathValue("name")
	resp, status, err := s.buildSessionJasnaConfigResponse(session)
	if err != nil {
		writeError(w, status, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func applyCommonSessionOverrideUpdate(ov *config.AccountJasnaOverride, req sessionJasnaConfigUpdateRequest, normUploadMode string, hasUploadMode bool, normLocalCopyDir string, hasLocalCopyDir bool, normDriveMountDir string, hasDriveMountDir bool, normSuffix string, allowDriveMount bool) {
	if req.ReleaseVersion != nil {
		ov.ReleaseVersion = strings.TrimSpace(*req.ReleaseVersion)
	}
	if hasUploadMode {
		ov.UploadMode = normUploadMode
	}
	if hasLocalCopyDir {
		ov.LocalCopyDir = normLocalCopyDir
	}
	if req.DriveDest != nil {
		ov.DriveDest = strings.TrimSpace(*req.DriveDest)
	}
	if allowDriveMount {
		if hasDriveMountDir {
			ov.DriveMountDir = normDriveMountDir
		}
	} else {
		ov.DriveMountDir = ""
	}
	if req.DriveChunkSize != nil {
		ov.DriveChunkSize = strings.TrimSpace(*req.DriveChunkSize)
	}
	if req.DriveTransfers != nil {
		tr := *req.DriveTransfers
		if tr < 0 {
			tr = 0
		} else if tr > 16 {
			tr = 16
		}
		ov.DriveTransfers = tr
	}
	if req.ClearUploadSuffix {
		ov.UploadSuffix = nil
	} else if req.UploadSuffix != nil {
		v := normSuffix
		ov.UploadSuffix = &v
	}
	ov.RcloneConfig = ""
}

func (s *Server) handleUpdateSessionJasnaConfig(w http.ResponseWriter, r *http.Request) {
	session := strings.TrimSpace(r.PathValue("name"))
	if session == "" {
		writeError(w, http.StatusBadRequest, "请指定算力节点标识", "")
		return
	}
	nk, err := nodes.ParseNodeKey(session)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	var req sessionJasnaConfigUpdateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点配置 JSON", "")
		return
	}

	allowDriveMount := nk.Provider == nodes.ProviderColab

	normUploadMode := ""
	hasUploadMode := req.UploadMode != nil
	if hasUploadMode {
		normUploadMode = strings.ToLower(strings.TrimSpace(*req.UploadMode))
		switch normUploadMode {
		case "", "none", "local_dir", "rclone":
		case "drive_mount":
			if !allowDriveMount {
				writeError(w, http.StatusBadRequest, "SSH 和本机节点仅支持 rclone，不支持 /content/drive 挂载盘", "")
				return
			}
		default:
			writeError(w, http.StatusBadRequest, fmt.Sprintf("不支持的上传通道 %q", *req.UploadMode), "")
			return
		}
	}

	workDir, hasWorkDir, err := validateOptionalNodeDir(req.WorkDir, "工作目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	jasnaRoot, hasJasnaRoot, err := validateOptionalNodeDir(req.JasnaRoot, "Jasna 安装目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	downloadDir, hasDownloadDir, err := validateOptionalNodeSubdirOrUnixDir(req.DownloadDir, "默认下载 / 输入目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	outputDir, hasOutputDir, err := validateOptionalNodeSubdirOrUnixDir(req.OutputDir, "默认输出目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	localCopyDir, hasLocalCopyDir, err := validateOptionalNodeSubdirOrUnixDir(req.LocalCopyDir, "本地归档目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	driveMountDir, hasDriveMountDir, err := validateOptionalNodeDir(req.DriveMountDir, "Drive 挂载盘目录")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	normGPU := ""
	if req.GPUIndex != nil {
		normGPU, err = config.NormalizeGPUIndex(*req.GPUIndex)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
	}

	normSuffix := ""
	if !req.ClearUploadSuffix && req.UploadSuffix != nil {
		normSuffix, err = config.NormalizeUploadSuffix(*req.UploadSuffix)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
	}

	oneShotRclone := ""
	if req.RcloneConfig != nil {
		oneShotRclone = strings.ReplaceAll(strings.TrimSpace(*req.RcloneConfig), "\r\n", "\n")
	}
	clearOneShotRclone := req.ClearRcloneConfig
	if !clearOneShotRclone && oneShotRclone != "" && hasUploadMode && normUploadMode != "" && normUploadMode != "rclone" {
		writeError(w, http.StatusBadRequest, "仅在上传通道配置为 rclone 时才允许同步 rclone.conf", "")
		return
	}
	// Never persist rclone_config into server-side node/session config so it cannot leak or be inherited.
	req.RcloneConfig = nil
	req.ClearRcloneConfig = true

	targetNodeKey := nk.Raw
	switch nk.Provider {
	case nodes.ProviderLocal:
		updated, err := s.store.UpdateLocalNode(func(ln *config.LocalNodeConfig) {
			if hasWorkDir {
				ln.WorkDir = workDir
			}
			if hasJasnaRoot {
				ln.JasnaRoot = jasnaRoot
			}
			if hasDownloadDir {
				ln.DownloadDir = downloadDir
			}
			if hasOutputDir {
				ln.OutputDir = outputDir
			}
			if req.MaxConcurrent != nil {
				mc := *req.MaxConcurrent
				if mc < 0 {
					mc = 0
				} else if mc > config.MaxNodeConcurrent {
					mc = config.MaxNodeConcurrent
				}
				ln.MaxConcurrent = mc
			}
			if req.GPUIndex != nil {
				ln.GPUIndex = normGPU
			}
			if ln.JasnaOverride == nil {
				ln.JasnaOverride = &config.AccountJasnaOverride{}
			}
			applyCommonSessionOverrideUpdate(
				ln.JasnaOverride,
				req,
				normUploadMode, hasUploadMode,
				localCopyDir, hasLocalCopyDir,
				"", false,
				normSuffix,
				false,
			)
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "保存本机节点 Jasna 配置失败: "+err.Error(), "")
			return
		}
		s.invalidateNodeCaches(config.LocalNodeKey)
		if updated.Enabled {
			go s.ensureNodeConfiguredDirs(config.LocalNodeKey)
		}
		s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.node_config_updated", "已更新本机节点 Jasna 与通道配置", updated.Name, config.LocalNodeKey, "", "jasna")

	case nodes.ProviderSSH:
		if _, ok := s.store.GetSSHNode(nk.ID); !ok {
			writeError(w, http.StatusNotFound, fmt.Sprintf("SSH 节点 %q 不存在", nk.ID), "")
			return
		}
		updated, err := s.store.UpdateSSHNode(nk.ID, func(n *config.SSHNodeConfig) {
			if hasWorkDir {
				n.WorkDir = workDir
			}
			if hasJasnaRoot {
				n.JasnaRoot = jasnaRoot
			}
			if hasDownloadDir {
				n.DownloadDir = downloadDir
			}
			if hasOutputDir {
				n.OutputDir = outputDir
			}
			if req.MaxConcurrent != nil {
				mc := *req.MaxConcurrent
				if mc < 0 {
					mc = 0
				} else if mc > config.MaxNodeConcurrent {
					mc = config.MaxNodeConcurrent
				}
				n.MaxConcurrent = mc
			}
			if req.GPUIndex != nil {
				n.GPUIndex = normGPU
			}
			if n.JasnaOverride == nil {
				n.JasnaOverride = &config.AccountJasnaOverride{}
			}
			applyCommonSessionOverrideUpdate(
				n.JasnaOverride,
				req,
				normUploadMode, hasUploadMode,
				localCopyDir, hasLocalCopyDir,
				"", false,
				normSuffix,
				false,
			)
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, "保存 SSH 节点 Jasna 配置失败: "+err.Error(), "")
			return
		}
		s.invalidateNodeCaches(nk.Raw)
		if updated.Enabled {
			go s.ensureNodeConfiguredDirs(nk.Raw)
		}
		s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.node_config_updated", "已更新 SSH 节点 Jasna 与通道配置", updated.Name, nk.Raw, "", "jasna")

	default:
		ref, parseErr := colab.ParseSessionRef(session, config.DefaultSystemAccountID)
		if parseErr != nil {
			writeError(w, http.StatusBadRequest, parseErr.Error(), "")
			return
		}
		sessionKey := ref.StorageKey()
		targetNodeKey = colab.FormatSessionRef(ref.AccountID, ref.SessionName)
		if err := s.store.UpdateColabSessionJasnaOverride(sessionKey, func(ov *config.AccountJasnaOverride) {
			if hasJasnaRoot {
				ov.JasnaRoot = jasnaRoot
			}
			if hasDownloadDir {
				ov.DownloadDir = downloadDir
			}
			if hasOutputDir {
				ov.OutputDir = outputDir
			}
			if req.MaxConcurrent != nil {
				mc := *req.MaxConcurrent
				if mc < 0 {
					mc = 0
				} else if mc > config.MaxNodeConcurrent {
					mc = config.MaxNodeConcurrent
				}
				ov.MaxConcurrent = mc
			}
			applyCommonSessionOverrideUpdate(
				ov,
				req,
				normUploadMode, hasUploadMode,
				localCopyDir, hasLocalCopyDir,
				driveMountDir, hasDriveMountDir,
				normSuffix,
				true,
			)
		}); err != nil {
			writeError(w, http.StatusBadRequest, "保存 Colab 节点 Jasna 配置失败: "+err.Error(), "")
			return
		}
		acc := s.store.ResolveAccount(ref.AccountID)
		go s.ensureNodeConfiguredDirs(sessionKey)
		s.recordAccountEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.node_config_updated", "已更新 Colab 节点 Jasna 与通道配置", ref.SessionName, acc.ID, sessionKey, "jasna")
	}

	effResp, status, err := s.buildSessionJasnaConfigResponse(session)
	if err != nil {
		writeError(w, status, err.Error(), "")
		return
	}
	effUploadMode := strings.ToLower(strings.TrimSpace(effResp.Effective.UploadMode))
	if !clearOneShotRclone && oneShotRclone != "" && effUploadMode != "rclone" {
		writeError(w, http.StatusBadRequest, "仅在上传通道配置为 rclone 时才允许同步 rclone.conf", "")
		return
	}

	var syncedTaskIDs []string
	if s.jasna != nil {
		if clearOneShotRclone {
			_ = s.jasna.ClearNodeRcloneConfig(r.Context(), targetNodeKey)
		} else if oneShotRclone != "" {
			if _, pushErr := s.jasna.SyncNodeRcloneConfig(r.Context(), targetNodeKey, oneShotRclone); pushErr != nil {
				writeError(w, http.StatusBadRequest, "同步 rclone.conf 到节点失败: "+pushErr.Error(), "")
				return
			}
		} else if effUploadMode == "rclone" {
			if installedNow, ensErr := s.jasna.EnsureNodeRcloneInstalled(r.Context(), targetNodeKey); ensErr != nil {
				s.recordEvent(eventlog.LevelWarning, eventlog.CategoryJasna, "rclone.ensure_failed", "自动检测并部署 rclone 环境失败", ensErr.Error(), targetNodeKey, "", "jasna")
			} else if installedNow {
				s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "rclone.installed", "已自动在节点部署 rclone 环境", targetNodeKey, targetNodeKey, "", "jasna")
			}
			s.jasna.InvalidateRcloneQuota(targetNodeKey)
			s.jasna.RefreshOverview(targetNodeKey)
		} else {
			s.jasna.InvalidateRcloneQuota(targetNodeKey)
			s.jasna.RefreshOverview(targetNodeKey)
		}
		var syncErr error
		syncedTaskIDs, syncErr = s.jasna.SyncActiveTasksUploadConfig(r.Context(), targetNodeKey)
		if syncErr != nil {
			s.recordEvent(eventlog.LevelWarning, eventlog.CategoryJasna, "jasna.upload_config_sync_failed", "同步运行中任务上传路径失败", syncErr.Error(), targetNodeKey, "", "jasna")
		} else if len(syncedTaskIDs) > 0 {
			s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.upload_config_synced",
				fmt.Sprintf("已将新上传路径应用到 %d 个运行/等待中任务", len(syncedTaskIDs)),
				strings.Join(syncedTaskIDs, ", "), targetNodeKey, "", "jasna")
		}
		s.broadcastEnrichedSessions()
		s.jasna.NotifyQuotaUpdated()
	}
	resp, status, err := s.buildSessionJasnaConfigResponse(session)
	if err != nil {
		writeError(w, status, err.Error(), "")
		return
	}
	resp.SyncedTaskIDs = syncedTaskIDs
	writeJSON(w, http.StatusOK, resp)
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
	status := http.StatusAccepted
	if st != nil && st.Stage == "succeeded" {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"deploy": st})
}

func (s *Server) handleJasnaCancelDeploy(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	st, remoteReached, err := s.jasna.CancelDeploy(r.Context(), session)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.deploy_cancel_failed", "终止 Jasna 部署失败", extractErrDetail(err), session, "", "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	lvl := eventlog.LevelInfo
	title := "已终止 Jasna 环境部署"
	detail := ""
	if !remoteReached {
		lvl = eventlog.LevelWarning
		title = "远端无响应，已强制重置 Jasna 部署状态"
		detail = "远端节点当前离线或网络断开，本地状态已解除占用"
	}
	s.recordEvent(lvl, eventlog.CategoryJasna, "jasna.deploy_cancelled", title, detail, session, "", "jasna")
	writeJSON(w, http.StatusOK, map[string]any{
		"deploy":         st,
		"remote_reached": remoteReached,
	})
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
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleJasnaActivate(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var body jasna.ActivateNodeRequest
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "无效的激活请求 JSON", "")
			return
		}
	}
	res, err := s.jasna.ActivateOnlineWithOptions(r.Context(), session, body)
	out := ""
	if res != nil {
		out = res.Output
	}
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.activate_failed", "Jasna 在线激活失败", err.Error(), session, "", "jasna")
		writeError(w, http.StatusBadRequest, err.Error(), out)
		return
	}
	detail := ""
	if res != nil && res.KeyName != "" {
		detail = fmt.Sprintf("Key: %s (%s)", res.KeyName, res.MaskedCode)
	}
	s.jasna.EmitKeysSnapshot()
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "jasna.activated", "Jasna 在线激活成功", detail, session, "", "jasna")
	payload := map[string]any{
		"ok":     true,
		"output": out,
	}
	if res != nil {
		if res.KeyID != "" {
			payload["key_id"] = res.KeyID
		}
		if res.KeyName != "" {
			payload["key_name"] = res.KeyName
		}
		if res.MaskedCode != "" {
			payload["masked_code"] = res.MaskedCode
		}
	}
	writeJSON(w, http.StatusOK, payload)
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
	if !ok {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.test_upload", "Jasna Drive 上传测试未通过", msg, session, "", "jasna")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "message": msg})
}

func (s *Server) handleJasnaRcloneConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	cfg, err := s.jasna.ReadNodeRcloneConfig(r.Context(), session)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	if r.URL.Query().Get("sync") == "1" {
		s.jasna.SyncOverviewFromRcloneConfig(session, cfg)
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleEnsureJasnaRclone(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	installedNow, err := s.jasna.EnsureNodeRcloneInstalled(r.Context(), session)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	if installedNow {
		s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "rclone.installed", "已自动安装 rclone 组件", "", session, "", "jasna")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"installed_now": installedNow,
	})
}

func (s *Server) handleRenderJasnaRcloneSection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ExistingContent string            `json:"existing_content"`
		OriginalName    string            `json:"original_name,omitempty"`
		Name            string            `json:"name"`
		Type            string            `json:"type"`
		Provider        string            `json:"provider,omitempty"`
		Fields          map[string]string `json:"fields"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 rclone 图形化渲染参数", "")
		return
	}
	secName, kvPairs, err := jasna.BuildRcloneRemoteSection(jasna.UpsertRcloneRemoteRequest{
		OriginalName: req.OriginalName,
		Name:         req.Name,
		Type:         req.Type,
		Provider:     req.Provider,
		Fields:       req.Fields,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	existing := req.ExistingContent
	if orig := strings.TrimSuffix(strings.TrimSpace(req.OriginalName), ":"); orig != "" && orig != secName {
		existing = jasna.RemoveRcloneINISection(existing, orig)
	}
	merged := jasna.UpsertRcloneINISection(existing, secName, kvPairs)
	details := jasna.ParseRcloneRemoteDetailsFromINI(merged)
	remotes := make([]string, 0, len(details))
	for _, d := range details {
		remotes = append(remotes, strings.TrimSuffix(d.Name, ":"))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"remote":         secName + ":",
		"content":        merged,
		"remotes":        remotes,
		"remote_details": details,
	})
}

func (s *Server) handleSaveJasnaRcloneConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req struct {
		Content string `json:"content"`
		Clear   bool   `json:"clear"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 rclone 配置保存参数", "")
		return
	}
	cfg, err := s.jasna.SaveNodeRcloneConfig(r.Context(), session, req.Content, req.Clear)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "rclone.config_saved", "已更新节点 rclone.conf", strings.Join(cfg.Remotes, ", "), session, "", "files")
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpsertJasnaRcloneRemote(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.UpsertRcloneRemoteRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的云盘远端配置参数", "")
		return
	}
	cfg, remoteName, err := s.jasna.UpsertNodeRcloneRemote(r.Context(), session, req)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "rclone.remote_upserted", "已添加/更新 rclone 云盘远端", remoteName+" ("+req.Type+")", session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"remote": remoteName,
		"config": cfg,
	})
}

func (s *Server) handleDeleteJasnaRcloneRemote(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	remote := r.PathValue("remote")
	cfg, err := s.jasna.DeleteNodeRcloneRemote(r.Context(), session, remote)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "rclone.remote_deleted", "已移除 rclone 云盘远端", remote, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"config": cfg,
	})
}

func (s *Server) handleTestJasnaRcloneRemote(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req struct {
		Target string `json:"target"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "无效的云盘测试参数", "")
			return
		}
	}
	ok, msg, err := s.jasna.TestRcloneRemote(r.Context(), session, req.Target)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      ok,
		"message": msg,
	})
}

func (s *Server) handleStartJasnaRcloneOAuth(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.StartRcloneOAuthRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 OAuth 授权请求参数", "")
		return
	}
	res, err := s.jasna.StartNodeRcloneOAuth(r.Context(), session, req)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCompleteJasnaRcloneOAuth(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.CompleteRcloneOAuthRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 OAuth 完成参数", "")
		return
	}
	res, err := s.jasna.CompleteNodeRcloneOAuth(r.Context(), session, req)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryJasna, "rclone.oauth_configured", "已完成交互式 OAuth 云盘授权", res.Remote+" ("+req.Type+")", session, "", "files")
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCancelJasnaRcloneOAuth(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req struct {
		FlowID string `json:"flow_id"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSON(r, &req)
	}
	_ = s.jasna.CancelNodeRcloneOAuth(r.Context(), session, req.FlowID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleJasnaRcloneAbout(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	remote := strings.TrimSpace(r.URL.Query().Get("remote"))
	force := r.URL.Query().Get("force") == "1"
	quota, err := s.jasna.GetRcloneAbout(r.Context(), session, remote, force)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, quota)
}

func (s *Server) handleJasnaRcloneFiles(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	targetPath := strings.TrimSpace(r.URL.Query().Get("path"))
	includeAbout := r.URL.Query().Get("about") != "0"
	forceAbout := r.URL.Query().Get("force_about") == "1"
	listRes, err := s.jasna.ListRcloneFiles(r.Context(), session, targetPath, includeAbout, forceAbout)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, listRes)
}

func (s *Server) handleJasnaRcloneDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req struct {
		Path  string `json:"path"`
		IsDir bool   `json:"is_dir"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "无效的删除请求参数", "")
			return
		}
	}
	if strings.TrimSpace(req.Path) == "" {
		req.Path = strings.TrimSpace(r.URL.Query().Get("path"))
		if !req.IsDir {
			req.IsDir = r.URL.Query().Get("is_dir") == "1" || r.URL.Query().Get("is_dir") == "true"
		}
	}
	if err := s.jasna.DeleteRcloneEntry(r.Context(), session, req.Path, req.IsDir); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.rclone_deleted", "已删除 rclone 云盘文件", req.Path, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": req.Path})
}

func (s *Server) handleJasnaRcloneMkdir(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的目录创建请求参数", "")
		return
	}
	created, err := s.jasna.MakeRcloneDir(r.Context(), session, req.Path)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryFile, "rclone.mkdir", "已创建 rclone 云盘目录", created, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": created})
}

func (s *Server) handleJasnaRcloneRename(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req struct {
		Source  string `json:"source"`
		Dest    string `json:"dest"`
		NewName string `json:"new_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的重命名请求参数", "")
		return
	}
	dest, err := s.jasna.RenameRcloneEntry(r.Context(), session, req.Source, req.Dest, req.NewName)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryFile, "rclone.renamed", "已重命名/移动 rclone 云盘条目", req.Source+" -> "+dest, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "source": req.Source, "dest": dest})
}

func (s *Server) handleJasnaRcloneBatchDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req struct {
		Items []jasna.RcloneDeleteItem `json:"items"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的批量删除请求参数", "")
		return
	}
	deleted, err := s.jasna.BatchDeleteRcloneEntries(r.Context(), session, req.Items)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryFile, "rclone.batch_deleted", fmt.Sprintf("已批量删除 %d 项 rclone 云盘条目", len(deleted)), strings.Join(deleted, "\n"), session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
}

func (s *Server) handleListRcloneTransfers(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	jobs, err := s.jasna.ListRcloneTransfers(r.Context(), session)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"transfers": jobs})
}

func (s *Server) handleSubmitRcloneTransfer(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	var req jasna.SubmitRcloneTransferRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的传输任务请求参数", "")
		return
	}
	job, err := s.jasna.SubmitRcloneTransfer(r.Context(), session, req)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	dirLabel := "云盘双向传输"
	switch job.Direction {
	case "local_to_rclone":
		dirLabel = "本地 → 云盘"
	case "rclone_to_local":
		dirLabel = "云盘 → 本地"
	case "rclone_to_rclone":
		dirLabel = "云盘 → 云盘"
	}
	opLabel := "复制"
	if job.Op == "move" {
		opLabel = "移动"
	}
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryFile, "rclone.transfer_submitted", fmt.Sprintf("已发起%s%s (%d 项)", dirLabel, opLabel, job.Total), job.SourceDir+" -> "+job.DestDir, session, "", "files")
	writeJSON(w, http.StatusOK, map[string]any{"transfer": job})
}

func (s *Server) handleCancelRcloneTransfer(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	transferID := r.PathValue("transferId")
	if err := s.jasna.CancelRcloneTransfer(r.Context(), session, transferID); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": transferID})
}

func (s *Server) handleDeleteRcloneTransfer(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	transferID := r.PathValue("transferId")
	if err := s.jasna.DeleteRcloneTransfer(r.Context(), session, transferID, false); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": transferID})
}

func (s *Server) handleClearRcloneTransfers(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	if err := s.jasna.DeleteRcloneTransfer(r.Context(), session, "", true); err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func parseLogTailQuery(raw string) int {
	s := strings.TrimSpace(raw)
	if strings.EqualFold(s, "all") {
		return jasna.LogTailAll
	}
	v, _ := strconv.Atoi(s)
	return v
}

func (s *Server) handleRcloneTransferLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	transferID := r.PathValue("transferId")
	tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
	res, err := s.jasna.GetRcloneTransferLogs(r.Context(), session, transferID, tail)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleJasnaTaskLogs(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	taskID := r.PathValue("taskId")
	tail := parseLogTailQuery(r.URL.Query().Get("tail"))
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
	tail := parseLogTailQuery(r.URL.Query().Get("tail"))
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
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryJasna, "jasna.task_cancelled", fmt.Sprintf("已取消 Jasna 任务 (%s)", taskID), "", session, taskID, "jasna")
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
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.task_resume_failed", fmt.Sprintf("恢复编码 Jasna 任务失败 (%s)", taskID), extractErrDetail(err), session, taskID, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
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

func (s *Server) handleJasnaKillTmuxSession(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	tabID := r.PathValue("tabId")
	if err := s.jasna.KillTmuxSession(r.Context(), session, tabID); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryJasna, "jasna.tmux_kill_failed", fmt.Sprintf("关闭后台终端会话失败 (%s)", tabID), extractErrDetail(err), session, tabID, "jasna")
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	s.recordEvent(eventlog.LevelWarning, eventlog.CategoryJasna, "jasna.tmux_killed", fmt.Sprintf("已关闭后台终端会话 (%s)", tabID), "", session, tabID, "jasna")
	writeJSON(w, http.StatusOK, map[string]any{"killed": tabID})
}
