package server

import (
	"context"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
	"jasna-studio/internal/nodes"
	"jasna-studio/internal/sshpool"
)

func shellQuoteArg(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func formatRemoteMkdirArg(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if p == "~" {
		return `"$HOME"`
	}
	if strings.HasPrefix(p, "~/") {
		sub := strings.TrimPrefix(p, "~/")
		if cleaned := path.Clean(sub); cleaned != "." && cleaned != "" && !strings.HasPrefix(cleaned, "..") {
			return `"$HOME/"` + shellQuoteArg(strings.TrimPrefix(cleaned, "/"))
		}
		return `"$HOME"`
	}
	if strings.HasPrefix(p, "/") {
		return shellQuoteArg(path.Clean(p))
	}
	return ""
}

// ensureNodeConfiguredDirs creates configured node workspace/pipeline directories best-effort
// immediately after enabling/saving a local or SSH compute node.
func (s *Server) ensureNodeConfiguredDirs(nodeKey string) {
	if s == nil || s.store == nil {
		return
	}
	nk, err := nodes.ParseNodeKey(nodeKey)
	if err != nil {
		return
	}

	seen := make(map[string]struct{})
	var rawDirs []string
	addDir := func(d string) {
		trimmed := strings.TrimSpace(d)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		rawDirs = append(rawDirs, trimmed)
	}

	switch nk.Provider {
	case nodes.ProviderLocal:
		if runtime.GOOS != "linux" {
			return
		}
		ln := s.store.GetLocalNode()
		if !ln.Enabled {
			return
		}
		jCfg := s.store.ResolveLocalNodeJasnaConfig()
		addDir(jCfg.WorkDir)
		addDir(jCfg.JasnaRoot)
		addDir(jCfg.DownloadDir)
		addDir(jCfg.OutputDir)
		addDir(jCfg.LocalCopyDir)
		home, _ := os.UserHomeDir()
		if home == "" {
			home = "/root"
		}
		for _, d := range rawDirs {
			if expanded := config.ExpandUnixTilde(d, home); strings.HasPrefix(expanded, "/") {
				_ = os.MkdirAll(expanded, 0o755)
			}
		}

	case nodes.ProviderSSH:
		node, ok := s.store.GetSSHNode(nk.ID)
		if !ok || !node.Enabled || s.transport == nil {
			return
		}
		jCfg := s.store.ResolveSSHNodeJasnaConfig(nk.ID)
		addDir(jCfg.WorkDir)
		addDir(jCfg.JasnaRoot)
		addDir(jCfg.DownloadDir)
		addDir(jCfg.OutputDir)
		addDir(jCfg.LocalCopyDir)
		var args []string
		for _, d := range rawDirs {
			if arg := formatRemoteMkdirArg(d); arg != "" {
				args = append(args, arg)
			}
		}
		if len(args) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := "mkdir -p -- " + strings.Join(args, " ") + " >/dev/null 2>&1 || true"
		_, _, _ = s.transport.Exec(ctx, nk.Raw, cmd, nil)

	case nodes.ProviderColab:
		if s.colabSvc == nil {
			return
		}
		jCfg := s.store.ResolveColabSessionJasnaConfig(nk.AccountID, nk.Raw)
		addDir(jCfg.WorkDir)
		addDir(jCfg.JasnaRoot)
		addDir(jCfg.DownloadDir)
		addDir(jCfg.OutputDir)
		addDir(jCfg.LocalCopyDir)
		addDir(jCfg.DriveMountDir)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = s.colabSvc.EnsureDirs(ctx, nk.Raw, rawDirs)
	}
}

func (s *Server) invalidateNodeCaches(nodeKey string) {
	if s.transport != nil {
		s.transport.Disconnect(nodeKey)
	}
	if s.jasna != nil {
		s.jasna.InvalidateSession(nodeKey)
	}
	if s.telemetry != nil {
		s.telemetry.Invalidate(nodeKey)
	}
	if s.nodeReg != nil {
		s.nodeReg.InvalidateNode(nodeKey)
		s.nodeReg.RefreshAsync()
	}
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	provider := strings.TrimSpace(r.URL.Query().Get("provider"))
	account := strings.TrimSpace(r.URL.Query().Get("account"))

	if s.nodeReg != nil {
		list, err := s.nodeReg.ListNodes(r.Context(), force, provider, account)
		if err != nil {
			writeCLIError(w, http.StatusBadGateway, err)
			return
		}
		list = s.enrichSessionsWithRcloneQuota(list)
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes":    list,
			"sessions": list,
		})
		return
	}

	if s.colabSvc == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes":    []colab.SessionInfo{},
			"sessions": []colab.SessionInfo{},
		})
		return
	}
	var (
		list []colab.SessionInfo
		err  error
	)
	if account != "" && account != "all" {
		list, err = s.colabSvc.ListSessionsForAccount(r.Context(), account, force)
	} else {
		list, err = s.colabSvc.ListSessionsWithOptions(r.Context(), force)
	}
	if err != nil {
		writeCLIError(w, http.StatusBadGateway, err)
		return
	}
	list = s.enrichSessionsWithRcloneQuota(list)
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes":    list,
		"sessions": list,
	})
}

func (s *Server) handleGetLocalNode(w http.ResponseWriter, r *http.Request) {
	ln := s.store.GetLocalNode()
	writeJSON(w, http.StatusOK, map[string]any{
		"node":         ln,
		"supported":    runtime.GOOS == "linux",
		"host_os":      runtime.GOOS,
		"host_arch":    runtime.GOARCH,
		"node_key":     config.LocalNodeKey,
		"resolved_dir": s.resolveLocalDefaultWorkDir(),
	})
}

func (s *Server) resolveLocalDefaultWorkDir() string {
	if s.fileSvc != nil {
		return s.fileSvc.DefaultWorkDir(context.Background(), config.LocalNodeKey)
	}
	if wd := strings.TrimSpace(s.store.GetLocalNode().WorkDir); wd != "" {
		return wd
	}
	return "~/jasna-work"
}

func (s *Server) handleUpdateLocalNode(w http.ResponseWriter, r *http.Request) {
	var body config.LocalNodeConfig
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的本机节点配置 JSON", "")
		return
	}
	if err := config.ValidateProxyURL(body.HTTPProxy); err != nil {
		writeError(w, http.StatusBadRequest, "本机节点 HTTP 代理配置无效: "+err.Error(), "")
		return
	}
	if err := config.ValidateProxyURL(body.HTTPSProxy); err != nil {
		writeError(w, http.StatusBadRequest, "本机节点 HTTPS 代理配置无效: "+err.Error(), "")
		return
	}
	normGPU, err := config.NormalizeGPUIndex(body.GPUIndex)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	body.GPUIndex = normGPU
	if body.JasnaOverride != nil {
		if strings.EqualFold(strings.TrimSpace(body.JasnaOverride.UploadMode), "drive_mount") {
			writeError(w, http.StatusBadRequest, "SSH 和本机节点仅支持 rclone，不支持 /content/drive 挂载盘", "")
			return
		}
		body.JasnaOverride.DriveMountDir = ""
	}

	updated, err := s.store.UpdateLocalNode(func(ln *config.LocalNodeConfig) {
		*ln = body
	})
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategorySystem, "node.local_update_failed", "保存本机节点配置失败", err.Error(), config.LocalNodeKey, "", "devices")
		writeError(w, http.StatusInternalServerError, "保存本机节点配置失败: "+err.Error(), "")
		return
	}
	s.invalidateNodeCaches(config.LocalNodeKey)
	if updated.Enabled {
		go s.ensureNodeConfiguredDirs(config.LocalNodeKey)
		if s.jasna != nil {
			s.jasna.EnsurePersistentWatch(config.LocalNodeKey)
			s.jasna.SyncActiveTasksUploadConfigAsync(config.LocalNodeKey)
		}
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategorySystem, "node.local_updated", "已更新本机 GPU 节点配置", updated.Name, config.LocalNodeKey, "", "devices")
	writeJSON(w, http.StatusOK, map[string]any{
		"node":      updated,
		"supported": runtime.GOOS == "linux",
		"host_os":   runtime.GOOS,
		"node_key":  config.LocalNodeKey,
	})
}

func (s *Server) handleListSSHNodes(w http.ResponseWriter, r *http.Request) {
	raw := s.store.ListSSHNodes()
	sanitized := make([]config.SSHNodeConfig, 0, len(raw))
	for _, n := range raw {
		sanitized = append(sanitized, config.SanitizeSSHNode(n))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"nodes": sanitized,
	})
}

func validateSSHNodeRequest(n config.SSHNodeConfig) string {
	if strings.TrimSpace(n.Host) == "" {
		return "服务器地址 (Host) 不能为空"
	}
	if n.Port < 0 || n.Port > 65535 {
		return "SSH 端口必须在 1-65535 之间"
	}
	if err := config.ValidateProxyURL(n.HTTPProxy); err != nil {
		return "SSH 节点 HTTP 代理配置无效: " + err.Error()
	}
	if err := config.ValidateProxyURL(n.HTTPSProxy); err != nil {
		return "SSH 节点 HTTPS 代理配置无效: " + err.Error()
	}
	if _, err := config.NormalizeGPUIndex(n.GPUIndex); err != nil {
		return err.Error()
	}
	if n.JasnaOverride != nil && strings.EqualFold(strings.TrimSpace(n.JasnaOverride.UploadMode), "drive_mount") {
		return "SSH 和本机节点仅支持 rclone，不支持 /content/drive 挂载盘"
	}
	return ""
}

func (s *Server) handleCreateSSHNode(w http.ResponseWriter, r *http.Request) {
	var body config.SSHNodeConfig
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 SSH 节点配置 JSON", "")
		return
	}
	if msg := validateSSHNodeRequest(body); msg != "" {
		writeError(w, http.StatusBadRequest, msg, "")
		return
	}
	created, err := s.store.AddSSHNode(body)
	if err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDevice, "node.ssh_create_failed", "添加 SSH 节点失败", err.Error(), "", "", "devices")
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	nodeKey := nodes.FormatSSHNodeKey(created.ID)
	s.invalidateNodeCaches(nodeKey)
	if created.Enabled {
		go s.ensureNodeConfiguredDirs(nodeKey)
		if s.jasna != nil {
			s.jasna.EnsurePersistentWatch(nodeKey)
		}
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryDevice, "node.ssh_created", "已添加私有 SSH 服务器", created.Name+" ("+created.Host+")", nodeKey, "", "devices")
	writeJSON(w, http.StatusCreated, map[string]any{
		"node":     config.SanitizeSSHNode(created),
		"node_key": nodeKey,
	})
}

func (s *Server) handleUpdateSSHNode(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if !config.IsValidSSHNodeID(id) {
		writeError(w, http.StatusBadRequest, "无效的 SSH 节点 ID", "")
		return
	}
	var body struct {
		config.SSHNodeConfig
		ClearPassword     bool `json:"clear_password"`
		ClearSudoPassword bool `json:"clear_sudo_password"`
		ClearPrivateKey   bool `json:"clear_private_key"`
		ClearPassphrase   bool `json:"clear_passphrase"`
		ResetHostKey      bool `json:"reset_host_fingerprint"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的 SSH 节点更新 JSON", "")
		return
	}
	if msg := validateSSHNodeRequest(body.SSHNodeConfig); msg != "" {
		writeError(w, http.StatusBadRequest, msg, "")
		return
	}

	updated, err := s.store.UpdateSSHNode(id, func(n *config.SSHNodeConfig) {
		prevPassword := n.Password
		prevSudoPassword := n.SudoPassword
		prevPEM := n.PrivateKeyPEM
		prevPassphrase := n.Passphrase
		prevFingerprint := n.HostFingerprint

		body.SSHNodeConfig.ID = n.ID
		body.SSHNodeConfig.CreatedAt = n.CreatedAt
		*n = body.SSHNodeConfig

		if body.ClearPassword {
			n.Password = ""
		} else if strings.TrimSpace(n.Password) == "" {
			n.Password = prevPassword
		}
		if body.ClearSudoPassword {
			n.SudoPassword = ""
		} else if n.SudoPassword == "" {
			n.SudoPassword = prevSudoPassword
		}
		if body.ClearPrivateKey {
			n.PrivateKeyPEM = ""
		} else if strings.TrimSpace(n.PrivateKeyPEM) == "" {
			n.PrivateKeyPEM = prevPEM
		}
		if body.ClearPassphrase {
			n.Passphrase = ""
		} else if strings.TrimSpace(n.Passphrase) == "" {
			n.Passphrase = prevPassphrase
		}
		if body.ResetHostKey {
			n.HostFingerprint = ""
		} else if strings.TrimSpace(n.HostFingerprint) == "" {
			n.HostFingerprint = prevFingerprint
		}
	})
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "不存在") {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "")
		return
	}
	nodeKey := nodes.FormatSSHNodeKey(updated.ID)
	s.invalidateNodeCaches(nodeKey)
	if updated.Enabled {
		go s.ensureNodeConfiguredDirs(nodeKey)
		if s.jasna != nil {
			s.jasna.EnsurePersistentWatch(nodeKey)
			s.jasna.SyncActiveTasksUploadConfigAsync(nodeKey)
		}
	}
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryDevice, "node.ssh_updated", "已更新私有 SSH 服务器", updated.Name, nodeKey, "", "devices")
	writeJSON(w, http.StatusOK, map[string]any{
		"node":     config.SanitizeSSHNode(updated),
		"node_key": nodeKey,
	})
}

func (s *Server) handleDeleteSSHNode(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if !config.IsValidSSHNodeID(id) {
		writeError(w, http.StatusBadRequest, "无效的 SSH 节点 ID", "")
		return
	}
	nodeKey := nodes.FormatSSHNodeKey(id)
	if _, exists := s.store.GetSSHNode(id); exists && s.jasna != nil {
		syncCtx, syncCancel := context.WithTimeout(r.Context(), 6*time.Second)
		s.jasna.SyncTerminalTaskLogsForNode(syncCtx, nodeKey)
		syncCancel()
	}
	if err := s.store.DeleteSSHNode(id); err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "不存在") {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "")
		return
	}
	s.invalidateNodeCaches(nodeKey)
	s.recordEvent(eventlog.LevelInfo, eventlog.CategoryDevice, "node.ssh_deleted", "已移除私有 SSH 服务器", id, nodeKey, "", "devices")
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":  id,
		"node_key": nodeKey,
	})
}

func (s *Server) runSSHTestAndCache(ctx context.Context, node config.SSHNodeConfig) (*sshpool.SSHTestResult, error) {
	testCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := sshpool.TestSSHConnection(testCtx, node, s.store)
	if res != nil && res.OK && s.nodeReg != nil && node.ID != "" {
		s.nodeReg.UpdateProbeCache(nodes.FormatSSHNodeKey(node.ID), nodes.ProbeSummary{
			Online:      true,
			OSInfo:      res.OSInfo,
			Arch:        res.Arch,
			HomeDir:     res.HomeDir,
			GPUNames:    res.GPUNames,
			GPUCount:    len(res.GPUNames),
			DriverVer:   res.DriverVer,
			ProbedAtSec: time.Now().Unix(),
		})
	}
	return res, err
}

func (s *Server) handleTestSSHNode(w http.ResponseWriter, r *http.Request) {
	var body config.SSHNodeConfig
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的测试参数 JSON", "")
		return
	}
	if body.ID != "" {
		if existing, ok := s.store.GetSSHNode(body.ID); ok {
			if strings.TrimSpace(body.Password) == "" {
				body.Password = existing.Password
			}
			if body.SudoPassword == "" {
				body.SudoPassword = existing.SudoPassword
			}
			if strings.TrimSpace(body.PrivateKeyPEM) == "" {
				body.PrivateKeyPEM = existing.PrivateKeyPEM
			}
			if strings.TrimSpace(body.Passphrase) == "" {
				body.Passphrase = existing.Passphrase
			}
			if strings.TrimSpace(body.HostFingerprint) == "" {
				body.HostFingerprint = existing.HostFingerprint
			}
		}
	}
	if msg := validateSSHNodeRequest(body); msg != "" {
		writeError(w, http.StatusBadRequest, msg, "")
		return
	}
	res, err := s.runSSHTestAndCache(r.Context(), body)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"result": res,
		})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTestSSHNodeByID(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	node, ok := s.store.GetSSHNode(id)
	if !ok {
		writeError(w, http.StatusNotFound, "SSH 节点不存在", "")
		return
	}
	res, err := s.runSSHTestAndCache(r.Context(), node)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"result": res,
		})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleInstallSSHNodeKey(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	node, ok := s.store.GetSSHNode(id)
	if !ok {
		writeError(w, http.StatusNotFound, "SSH 节点不存在", "")
		return
	}
	var body struct {
		Password      string `json:"password"`
		PrivateKeyPEM string `json:"private_key_pem"`
		KeyPath       string `json:"key_path"`
		Passphrase    string `json:"passphrase"`
		SwitchAuth    *bool  `json:"switch_to_managed_key"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = decodeJSON(r, &body)
	}
	if strings.TrimSpace(body.Password) != "" {
		node.Password = body.Password
		node.AuthType = config.SSHAuthPassword
	} else if strings.TrimSpace(body.PrivateKeyPEM) != "" {
		node.PrivateKeyPEM = body.PrivateKeyPEM
		node.AuthType = config.SSHAuthPrivateKey
	} else if strings.TrimSpace(body.KeyPath) != "" {
		node.KeyPath = body.KeyPath
		node.AuthType = config.SSHAuthKeyFile
	}
	if strings.TrimSpace(body.Passphrase) != "" {
		node.Passphrase = body.Passphrase
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if err := sshpool.InstallManagedPublicKey(ctx, node, s.store); err != nil {
		s.recordEvent(eventlog.LevelError, eventlog.CategoryDevice, "node.ssh_install_key_failed", "推送托管公钥失败", err.Error(), nodes.FormatSSHNodeKey(id), "", "devices")
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	switchAuth := body.SwitchAuth == nil || *body.SwitchAuth
	var updated config.SSHNodeConfig
	if switchAuth {
		if u, uErr := s.store.UpdateSSHNode(id, func(n *config.SSHNodeConfig) {
			n.AuthType = config.SSHAuthManagedKey
		}); uErr == nil {
			updated = u
		}
	} else {
		updated = node
	}
	nodeKey := nodes.FormatSSHNodeKey(id)
	s.invalidateNodeCaches(nodeKey)
	s.recordEvent(eventlog.LevelSuccess, eventlog.CategoryDevice, "node.ssh_install_key", "已向 SSH 服务器写入托管 Ed25519 公钥", node.Host, nodeKey, "", "devices")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"node":     config.SanitizeSSHNode(updated),
		"node_key": nodeKey,
	})
}

func (s *Server) handleJasnaPreflight(w http.ResponseWriter, r *http.Request) {
	if !s.requireJasna(w) {
		return
	}
	session := r.PathValue("name")
	force := r.URL.Query().Get("force") == "1"
	report, err := s.jasna.Preflight(r.Context(), session, force)
	if err != nil {
		writeCLIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
