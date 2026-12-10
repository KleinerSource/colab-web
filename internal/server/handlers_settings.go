package server

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
)

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	bin, binErr := s.store.ResolveColabBin()
	eff := s.store.Get()
	persisted := s.store.GetPersisted()
	token := persisted.Telegram.BotToken

	writeJSON(w, http.StatusOK, map[string]any{
		"config":                config.Sanitized(eff),
		"persisted":             config.Sanitized(persisted),
		"telegram_token_set":    token != "",
		"telegram_token_masked": config.MaskSecret(token),
		"resolved_bin":          bin,
		"bin_found":             binErr == nil,
		"data_dir":              s.store.ConfigDir(),
		"session_file_path":     s.store.ResolveSessionFilePath(),
		"colab_config_dir":      s.store.ResolveColabConfigDir(),
	})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		config.AppConfig
		ColabRuntimeHoursPro                    *float64         `json:"colab_runtime_hours_pro"`
		ColabRuntimeHoursProPlus                *float64         `json:"colab_runtime_hours_pro_plus"`
		ColabDispatchMinRemainingMinutesPro     *map[string]int  `json:"colab_dispatch_min_remaining_minutes_pro"`
		ColabDispatchMinRemainingMinutesProPlus *map[string]int  `json:"colab_dispatch_min_remaining_minutes_pro_plus"`
		ColabAutoReleaseIdleDevicesPro          *map[string]bool `json:"colab_auto_release_idle_devices_pro"`
		ColabAutoReleaseIdleDevicesProPlus      *map[string]bool `json:"colab_auto_release_idle_devices_pro_plus"`
		ColabBlockStopWhenJasnaRunning          *bool            `json:"colab_block_stop_when_jasna_running"`
		ClearTelegramToken                      bool             `json:"clear_telegram_token"`
		JasnaDefaults                           *struct {
			WorkDir      *string `json:"work_dir"`
			JasnaRoot    *string `json:"jasna_root"`
			DownloadDir  *string `json:"download_dir"`
			OutputDir    *string `json:"output_dir"`
			LocalCopyDir *string `json:"local_copy_dir"`
		} `json:"jasna_defaults,omitempty"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的配置 JSON", "")
		return
	}
	if body.ColabRuntimeHoursPro != nil {
		v := *body.ColabRuntimeHoursPro
		if math.IsNaN(v) || math.IsInf(v, 0) || v < config.MinColabRuntimeHours || v > config.MaxColabRuntimeHours {
			writeError(w, http.StatusBadRequest, "Pro 回收时长必须在 0.5 到 72 小时之间", "")
			return
		}
	}
	if body.ColabRuntimeHoursProPlus != nil {
		v := *body.ColabRuntimeHoursProPlus
		if math.IsNaN(v) || math.IsInf(v, 0) || v < config.MinColabRuntimeHours || v > config.MaxColabRuntimeHours {
			writeError(w, http.StatusBadRequest, "Pro+ / Ultra 回收时长必须在 0.5 到 72 小时之间", "")
			return
		}
	}
	var validatedDispatchPro map[string]int
	if body.ColabDispatchMinRemainingMinutesPro != nil {
		var valErr error
		validatedDispatchPro, valErr = config.ValidateColabDispatchMinRemainingMinutes(*body.ColabDispatchMinRemainingMinutesPro)
		if valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
	}
	var validatedDispatchProPlus map[string]int
	if body.ColabDispatchMinRemainingMinutesProPlus != nil {
		var valErr error
		validatedDispatchProPlus, valErr = config.ValidateColabDispatchMinRemainingMinutes(*body.ColabDispatchMinRemainingMinutesProPlus)
		if valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
	}
	var validatedAutoReleasePro map[string]bool
	if body.ColabAutoReleaseIdleDevicesPro != nil {
		var valErr error
		validatedAutoReleasePro, valErr = config.ValidateColabAutoReleaseIdleDevices(*body.ColabAutoReleaseIdleDevicesPro)
		if valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
	}
	var validatedAutoReleaseProPlus map[string]bool
	if body.ColabAutoReleaseIdleDevicesProPlus != nil {
		var valErr error
		validatedAutoReleaseProPlus, valErr = config.ValidateColabAutoReleaseIdleDevices(*body.ColabAutoReleaseIdleDevicesProPlus)
		if valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
	}
	if err := config.ValidateProxyURL(body.HTTPProxy); err != nil {
		writeError(w, http.StatusBadRequest, "HTTP 代理配置无效: "+err.Error(), "")
		return
	}
	if err := config.ValidateProxyURL(body.HTTPSProxy); err != nil {
		writeError(w, http.StatusBadRequest, "HTTPS 代理配置无效: "+err.Error(), "")
		return
	}
	var (
		hasDefWorkDir, hasDefJasnaRoot, hasDefDownloadDir, hasDefOutputDir, hasDefLocalCopyDir bool
		defWorkDir, defJasnaRoot, defDownloadDir, defOutputDir, defLocalCopyDir               string
	)
	if body.JasnaDefaults != nil {
		var valErr error
		if defWorkDir, hasDefWorkDir, valErr = validateOptionalNodeDir(body.JasnaDefaults.WorkDir, "默认节点工作目录"); valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
		if defJasnaRoot, hasDefJasnaRoot, valErr = validateOptionalNodeDir(body.JasnaDefaults.JasnaRoot, "默认 Jasna 安装目录"); valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
		if defDownloadDir, hasDefDownloadDir, valErr = validateOptionalNodeSubdirOrUnixDir(body.JasnaDefaults.DownloadDir, "默认下载 / 输入目录"); valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
		if defOutputDir, hasDefOutputDir, valErr = validateOptionalNodeSubdirOrUnixDir(body.JasnaDefaults.OutputDir, "默认输出目录"); valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
		if defLocalCopyDir, hasDefLocalCopyDir, valErr = validateOptionalNodeSubdirOrUnixDir(body.JasnaDefaults.LocalCopyDir, "默认本地归档目录"); valErr != nil {
			writeError(w, http.StatusBadRequest, valErr.Error(), "")
			return
		}
	}
	updated, err := s.store.Update(func(c *config.AppConfig) {
		if body.ColabEnabled != nil {
			v := *body.ColabEnabled
			c.ColabEnabled = &v
		}
		c.ColabBin = body.ColabBin
		c.AuthMode = body.AuthMode
		c.OAuthConfigPath = body.OAuthConfigPath
		c.SessionConfigPath = body.SessionConfigPath
		c.SSHIdentityPath = body.SSHIdentityPath
		c.HTTPProxy = body.HTTPProxy
		c.HTTPSProxy = body.HTTPSProxy
		c.NoProxy = body.NoProxy
		c.AlertLowBalance = body.AlertLowBalance
		c.RuntimeAlertIntervalHours = body.RuntimeAlertIntervalHours
		if body.ColabRuntimeHoursPro != nil {
			c.ColabRuntimeHoursPro = *body.ColabRuntimeHoursPro
		}
		if body.ColabRuntimeHoursProPlus != nil {
			c.ColabRuntimeHoursProPlus = *body.ColabRuntimeHoursProPlus
		}
		if body.ColabDispatchMinRemainingMinutesPro != nil {
			c.ColabDispatchMinRemainingMinutesPro = validatedDispatchPro
		}
		if body.ColabDispatchMinRemainingMinutesProPlus != nil {
			c.ColabDispatchMinRemainingMinutesProPlus = validatedDispatchProPlus
		}
		if body.ColabAutoReleaseIdleDevicesPro != nil {
			c.ColabAutoReleaseIdleDevicesPro = validatedAutoReleasePro
		}
		if body.ColabAutoReleaseIdleDevicesProPlus != nil {
			c.ColabAutoReleaseIdleDevicesProPlus = validatedAutoReleaseProPlus
		}
		if body.ColabBlockStopWhenJasnaRunning != nil {
			c.ColabBlockStopWhenJasnaRunning = *body.ColabBlockStopWhenJasnaRunning
		}
		c.AutoRefreshSec = body.AutoRefreshSec
		c.Language = body.Language

		prevToken := c.Telegram.BotToken
		c.Telegram = body.Telegram
		if body.ClearTelegramToken {
			c.Telegram.BotToken = ""
		} else if body.Telegram.BotToken == "" {
			c.Telegram.BotToken = prevToken
		}
		// Keep other c.Jasna fields untouched when saving general/Telegram settings; update explicit default paths when provided.
		if body.JasnaDefaults != nil {
			if hasDefWorkDir {
				c.Jasna.WorkDir = defWorkDir
			}
			if hasDefJasnaRoot {
				c.Jasna.JasnaRoot = defJasnaRoot
			}
			if hasDefDownloadDir {
				c.Jasna.DownloadDir = defDownloadDir
			}
			if hasDefOutputDir {
				c.Jasna.OutputDir = defOutputDir
			}
			if hasDefLocalCopyDir {
				c.Jasna.LocalCopyDir = defLocalCopyDir
			}
		}
	})
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategorySystem, "settings.save_failed", "保存系统设置失败", err.Error(), "", "", "settings")
		writeError(w, http.StatusInternalServerError, "保存配置失败: "+err.Error(), "")
		return
	}
	if s.colabSvc != nil {
		s.colabSvc.InvalidateAllCaches()
	}
	if s.nodeReg != nil {
		s.nodeReg.RefreshAsync()
	}
	if s.jasna != nil {
		s.jasna.NotifyNodesChanged()
		if body.JasnaDefaults != nil {
			s.broadcastEnrichedSessions()
		}
	}
	if s.notifier != nil {
		s.notifier.OnConfigUpdated()
	}
	bin, binErr := s.store.ResolveColabBin()
	persisted := s.store.GetPersisted()
	writeJSON(w, http.StatusOK, map[string]any{
		"config":                config.Sanitized(updated),
		"persisted":             config.Sanitized(persisted),
		"telegram_token_set":    persisted.Telegram.BotToken != "",
		"telegram_token_masked": config.MaskSecret(persisted.Telegram.BotToken),
		"resolved_bin":          bin,
		"bin_found":             binErr == nil,
		"session_file_path":     s.store.ResolveSessionFilePath(),
	})
}

func (s *Server) handleListSSHKeys(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.store.InspectSSHKeys())
}

func (s *Server) handleGenerateSSHKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Overwrite bool `json:"overwrite"`
	}
	_ = decodeJSON(r, &body)
	info, err := s.store.GenerateManagedEd25519Key(body.Overwrite)
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategorySystem, "ssh_key.generate_failed", "生成托管 Ed25519 SSH 密钥失败", err.Error(), "", "", "settings")
		writeError(w, http.StatusInternalServerError, "生成 Ed25519 密钥失败: "+err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"generated": info,
		"status":    s.store.InspectSSHKeys(),
	})
}

func (s *Server) handleTestProxy(w http.ResponseWriter, r *http.Request) {
	var override struct {
		HTTPProxy  *string `json:"http_proxy"`
		HTTPSProxy *string `json:"https_proxy"`
	}
	hasOverride := false
	if r.Body != nil {
		err := decodeJSON(r, &override)
		if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "无效的代理测试参数", "")
			return
		}
		if err == nil && (override.HTTPProxy != nil || override.HTTPSProxy != nil) {
			hasOverride = true
		}
	}

	var proxyURLStr string
	if hasOverride {
		if override.HTTPSProxy != nil {
			proxyURLStr = strings.TrimSpace(*override.HTTPSProxy)
		}
		if proxyURLStr == "" && override.HTTPProxy != nil {
			proxyURLStr = strings.TrimSpace(*override.HTTPProxy)
		}
	} else {
		cfg := s.store.Get()
		proxyURLStr = cfg.HTTPSProxy
		if proxyURLStr == "" {
			proxyURLStr = cfg.HTTPProxy
		}
	}

	if proxyURLStr != "" {
		if err := config.ValidateProxyURL(proxyURLStr); err != nil {
			writeError(w, http.StatusBadRequest, "代理地址格式无效: "+err.Error(), "")
			return
		}
	}

	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		IdleConnTimeout:     15 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	defer transport.CloseIdleConnections()
	if proxyURLStr != "" {
		parsed, err := url.Parse(proxyURLStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "代理地址格式无效: "+err.Error(), "")
			return
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   8 * time.Second,
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, "https://colab.research.google.com/", nil)
	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategorySystem, "proxy.test_failed", "全局代理连通性测试失败", redactProxyURL(proxyURLStr)+" · "+err.Error(), "", "", "settings")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": latency,
			"proxy":      proxyURLStr,
			"error":      err.Error(),
		})
		return
	}
	resp.Body.Close()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"status":     resp.StatusCode,
		"latency_ms": latency,
		"proxy":      proxyURLStr,
	})
}

func (s *Server) handleTestTelegram(w http.ResponseWriter, r *http.Request) {
	if s.notifier == nil {
		writeError(w, http.StatusServiceUnavailable, "通知服务未启用", "")
		return
	}
	var override config.TelegramConfig
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &override); err != nil {
			writeError(w, http.StatusBadRequest, "无效的 Telegram 参数", "")
			return
		}
	}
	if err := s.notifier.SendTest(r.Context(), &override); err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "请确认 Bot Token、Chat ID 是否正确，以及代理/反代网络是否可达 api.telegram.org")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "测试通知发送成功，请在 Telegram 查看消息。",
	})
}

func (s *Server) handleDetectTelegramChats(w http.ResponseWriter, r *http.Request) {
	if s.notifier == nil {
		writeError(w, http.StatusServiceUnavailable, "通知服务未启用", "")
		return
	}
	var override config.TelegramConfig
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &override); err != nil {
			writeError(w, http.StatusBadRequest, "无效的请求体", "")
			return
		}
	}
	chats, err := s.notifier.DetectChats(r.Context(), &override)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"chats": chats,
	})
}

func (s *Server) handleTelegramRecords(w http.ResponseWriter, r *http.Request) {
	if s.notifier == nil {
		writeJSON(w, http.StatusOK, map[string]any{"records": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"records": s.notifier.Records(),
	})
}
