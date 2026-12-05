package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"jasna-studio/internal/colab"
	"jasna-studio/internal/config"
	"jasna-studio/internal/eventlog"
)

// AccountSummary combines sanitized AccountProfile config with live non-blocking cached state.
type AccountSummary struct {
	config.AccountProfile
	IsDefault           bool     `json:"is_default"`
	EffectiveAuthMode   string   `json:"effective_auth_mode"`
	SessionFilePath     string   `json:"session_file_path"`
	CredentialsSet      bool     `json:"credentials_set"`
	RcloneConfigSet     bool     `json:"rclone_config_set"`
	EffectiveLowBalance float64  `json:"effective_alert_low_balance"`
	Healthy             *bool    `json:"healthy,omitempty"`
	MissingScopes       []string `json:"missing_scopes,omitempty"`
	SubscriptionTier       string   `json:"subscription_tier,omitempty"`
	SubscriptionTierSource string   `json:"subscription_tier_source,omitempty"`
	EligibleGPUs           []string `json:"eligible_gpus,omitempty"`
	IneligibleGPUs         []string `json:"ineligible_gpus,omitempty"`
	EligibleTPUs           []string `json:"eligible_tpus,omitempty"`
	IneligibleTPUs         []string `json:"ineligible_tpus,omitempty"`
	Balance             *float64 `json:"balance,omitempty"`
	UsageRateHourly     *float64 `json:"usage_rate_hourly,omitempty"`
	ActiveAssignments   int      `json:"active_assignments,omitempty"`
	LowBalanceAlert     bool     `json:"low_balance_alert,omitempty"`
	SessionCount        int      `json:"session_count"`
	LastError           string   `json:"last_error,omitempty"`
	LastUpdatedAt       string   `json:"last_updated_at,omitempty"`
}

func isNonEmptyFile(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Size() > 0
}

func (s *Server) hasSystemDefaultCredentials() bool {
	if s == nil || s.store == nil {
		return false
	}
	cfg := s.store.Get()
	if cfg.OAuthConfigPath != "" && isNonEmptyFile(config.ExpandPath(cfg.OAuthConfigPath)) {
		return true
	}
	cliDir := s.store.ResolveColabConfigDir()
	for _, name := range []string{"credentials.json", "oauth_credentials.json", "token.json"} {
		if isNonEmptyFile(filepath.Join(cliDir, name)) {
			return true
		}
	}
	if envCred := strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")); envCred != "" {
		if isNonEmptyFile(config.ExpandPath(envCred)) {
			return true
		}
	}
	if runtime.GOOS == "windows" {
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			if isNonEmptyFile(filepath.Join(appData, "gcloud", "application_default_credentials.json")) {
				return true
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if isNonEmptyFile(filepath.Join(home, ".config", "gcloud", "application_default_credentials.json")) {
			return true
		}
	}
	return false
}

func (s *Server) buildAccountSummary(acc config.AccountProfile, defaultID string) AccountSummary {
	rcloneSet := acc.JasnaOverride != nil && strings.TrimSpace(acc.JasnaOverride.RcloneConfig) != ""

	sanitizedAcc := acc
	if sanitizedAcc.JasnaOverride != nil {
		ovCopy := *sanitizedAcc.JasnaOverride
		ovCopy.RcloneConfig = ""
		sanitizedAcc.JasnaOverride = &ovCopy
	}

	credSet := false
	if acc.AuthType == config.AuthTypeSystemDefault {
		credSet = s.hasSystemDefaultCredentials()
	} else {
		if credPath := s.store.ResolveAccountCredentialsPath(acc.ID); credPath != "" {
			credSet = isNonEmptyFile(credPath)
		}
	}

	sum := AccountSummary{
		AccountProfile:      sanitizedAcc,
		IsDefault:           acc.ID == defaultID,
		EffectiveAuthMode:   s.store.ResolveAccountAuthMode(acc.ID),
		SessionFilePath:     s.store.ResolveAccountSessionFilePath(acc.ID),
		CredentialsSet:      credSet,
		RcloneConfigSet:     rcloneSet,
		EffectiveLowBalance: s.store.ResolveAccountAlertLowBalance(acc.ID),
	}

	if s.colabSvc != nil {
		snap := s.colabSvc.CachedAccountSnapshot(acc.ID)
		if snap.HasSessions {
			sum.SessionCount = snap.SessionCount
		} else if sessPath := sum.SessionFilePath; sessPath != "" {
			sum.SessionCount = len(colab.ListLocalSessionNames(sessPath))
		}
		if snap.WhoAmI != nil {
			h := snap.WhoAmI.Healthy
			sum.Healthy = &h
			if h {
				sum.CredentialsSet = true
			}
			if len(snap.WhoAmI.MissingScopes) > 0 {
				sum.MissingScopes = append([]string(nil), snap.WhoAmI.MissingScopes...)
			}
			if sum.Email == "" && snap.WhoAmI.Email != "" && !strings.HasPrefix(snap.WhoAmI.Email, "<") {
				sum.Email = snap.WhoAmI.Email
			}
			if snap.WhoAmI.Error != "" {
				sum.LastError = snap.WhoAmI.Error
			}
		}
		if snap.Usage != nil {
			bal := snap.Usage.Balance
			rate := snap.Usage.UsageRateHourly
			sum.Balance = &bal
			sum.UsageRateHourly = &rate
			sum.ActiveAssignments = snap.Usage.ActiveAssignments
			sum.LowBalanceAlert = snap.Usage.LowBalanceAlert
		}
		if snap.Tier != nil {
			sum.SubscriptionTier = snap.Tier.SubscriptionTier
			sum.SubscriptionTierSource = snap.Tier.SubscriptionTierSource
			if len(snap.Tier.EligibleGPUs) > 0 {
				sum.EligibleGPUs = append([]string(nil), snap.Tier.EligibleGPUs...)
			}
			if len(snap.Tier.IneligibleGPUs) > 0 {
				sum.IneligibleGPUs = append([]string(nil), snap.Tier.IneligibleGPUs...)
			}
			if len(snap.Tier.EligibleTPUs) > 0 {
				sum.EligibleTPUs = append([]string(nil), snap.Tier.EligibleTPUs...)
			}
			if len(snap.Tier.IneligibleTPUs) > 0 {
				sum.IneligibleTPUs = append([]string(nil), snap.Tier.IneligibleTPUs...)
			}
		} else if snap.Usage != nil {
			sum.SubscriptionTier = snap.Usage.SubscriptionTier
			sum.SubscriptionTierSource = snap.Usage.SubscriptionTierSource
			if len(snap.Usage.EligibleGPUs) > 0 {
				sum.EligibleGPUs = append([]string(nil), snap.Usage.EligibleGPUs...)
			}
			if len(snap.Usage.IneligibleGPUs) > 0 {
				sum.IneligibleGPUs = append([]string(nil), snap.Usage.IneligibleGPUs...)
			}
			if len(snap.Usage.EligibleTPUs) > 0 {
				sum.EligibleTPUs = append([]string(nil), snap.Usage.EligibleTPUs...)
			}
			if len(snap.Usage.IneligibleTPUs) > 0 {
				sum.IneligibleTPUs = append([]string(nil), snap.Usage.IneligibleTPUs...)
			}
		}
		if !snap.UsageAt.IsZero() {
			sum.LastUpdatedAt = snap.UsageAt.Format(time.RFC3339)
		}
		if sum.LastError == "" {
			if snap.UsageError != "" {
				sum.LastError = snap.UsageError
			} else if snap.SessionError != "" {
				sum.LastError = snap.SessionError
			}
		}
	}
	return sum
}

func (s *Server) countReadyColabAccounts() int {
	if s == nil || s.store == nil {
		return 0
	}
	cfg := s.store.Get()
	ready := 0
	for _, acc := range cfg.Accounts {
		if !acc.Enabled {
			continue
		}
		rawAcc := s.store.ResolveAccount(acc.ID)
		sum := s.buildAccountSummary(rawAcc, cfg.DefaultAccountID)
		if (sum.Healthy != nil && *sum.Healthy) ||
			(sum.AuthType != config.AuthTypeSystemDefault && sum.CredentialsSet) ||
			(sum.AuthType == config.AuthTypeSystemDefault && sum.CredentialsSet && sum.LastError == "") {
			ready++
		}
	}
	return ready
}

func (s *Server) buildAccountsPayload() map[string]any {
	cfg := config.Sanitized(s.store.Get())
	items := make([]AccountSummary, 0, len(cfg.Accounts))
	for _, acc := range cfg.Accounts {
		// Re-read raw account from store to check RcloneConfig presence accurately before sanitization.
		rawAcc := s.store.ResolveAccount(acc.ID)
		items = append(items, s.buildAccountSummary(rawAcc, cfg.DefaultAccountID))
	}
	return map[string]any{
		"accounts":           items,
		"default_account_id": cfg.DefaultAccountID,
	}
}

func (s *Server) broadcastAccountsChanged() {
	if s.eventsHub != nil {
		s.eventsHub.publish("accounts", s.buildAccountsPayload())
	}
}

func (s *Server) refreshAccountAndBroadcast(ctx context.Context, accountID string) {
	if s.colabSvc == nil {
		return
	}
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		_ = s.colabSvc.WhoAmIForAccount(ctx, accountID, true)
	}()
	go func() {
		defer wg.Done()
		_, _ = s.colabSvc.GetUsageForAccount(ctx, accountID, true)
	}()
	go func() {
		defer wg.Done()
		_, _ = s.colabSvc.ListSessionsForAccount(ctx, accountID, true)
	}()
	go func() {
		defer wg.Done()
		_, _ = s.colabSvc.GetAccountTierForAccount(ctx, accountID, true)
	}()
	wg.Wait()

	// Refresh aggregated views so SSE & /api/sessions reflect the latest state.
	_, _ = s.colabSvc.ListSessionsWithOptions(ctx, false)
	_, _ = s.colabSvc.GetUsageWithOptions(ctx, false)
	s.broadcastAccountsChanged()
}

func sanitizeAccountJasnaOverrideInput(ov *config.AccountJasnaOverride) (*config.AccountJasnaOverride, error) {
	if ov == nil {
		return nil, nil
	}
	cp := *ov
	var err error
	if cp.JasnaRoot, err = validateNodeUnixDir(cp.JasnaRoot, "Jasna 安装目录"); err != nil {
		return nil, err
	}
	if cp.DownloadDir, err = validateNodeUnixDir(cp.DownloadDir, "默认下载 / 输入目录"); err != nil {
		return nil, err
	}
	if cp.OutputDir, err = validateNodeUnixDir(cp.OutputDir, "默认输出目录"); err != nil {
		return nil, err
	}
	if cp.LocalCopyDir, err = validateNodeUnixDir(cp.LocalCopyDir, "本地归档目录"); err != nil {
		return nil, err
	}
	if cp.DriveMountDir, err = validateNodeUnixDir(cp.DriveMountDir, "Drive 挂载盘目录"); err != nil {
		return nil, err
	}
	if cp.UploadSuffix != nil {
		norm, err := config.NormalizeUploadSuffix(*cp.UploadSuffix)
		if err != nil {
			return nil, err
		}
		cp.UploadSuffix = &norm
	}
	return &cp, nil
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildAccountsPayload())
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID              string                       `json:"id"`
		Name            string                       `json:"name"`
		Color           string                       `json:"color"`
		Enabled         *bool                        `json:"enabled"`
		AuthType        string                       `json:"auth_type"`
		CredentialsJSON string                       `json:"credentials_json"`
		CredentialsPath string                       `json:"credentials_path"`
		Email           string                       `json:"email"`
		HTTPProxy       string                       `json:"http_proxy"`
		HTTPSProxy      string                       `json:"https_proxy"`
		NoProxy         string                       `json:"no_proxy"`
		AlertLowBalance *float64                     `json:"alert_low_balance"`
		JasnaOverride   *config.AccountJasnaOverride `json:"jasna_override"`
		Notes           string                       `json:"notes"`
		SetDefault      bool                         `json:"set_default"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的账号请求 JSON", "")
		return
	}

	if err := config.ValidateProxyURL(body.HTTPProxy); err != nil {
		writeError(w, http.StatusBadRequest, "HTTP 代理配置无效: "+err.Error(), "")
		return
	}
	if err := config.ValidateProxyURL(body.HTTPSProxy); err != nil {
		writeError(w, http.StatusBadRequest, "HTTPS 代理配置无效: "+err.Error(), "")
		return
	}
	jasnaOv, err := sanitizeAccountJasnaOverrideInput(body.JasnaOverride)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	accID := strings.ToLower(strings.TrimSpace(body.ID))
	if accID == "" {
		accID = config.GenerateAccountID()
	}
	if !config.IsValidAccountID(accID) {
		writeError(w, http.StatusBadRequest, "账号 ID 格式无效（仅允许小写字母、数字、下划线和连字符，1-32位）", "")
		return
	}

	authType := strings.ToLower(strings.TrimSpace(body.AuthType))
	if authType == "" {
		authType = config.AuthTypeADCFile
	}
	if authType != config.AuthTypeADCFile {
		writeError(w, http.StatusBadRequest, "手动创建仅支持 adc_file 类型；OAuth2 登录请使用 Google 引导授权流程", "")
		return
	}

	credPath := strings.TrimSpace(body.CredentialsPath)
	rawCreds := strings.TrimSpace(body.CredentialsJSON)
	if rawCreds != "" {
		if _, vErr := colab.ValidateCredentialsJSON([]byte(rawCreds)); vErr != nil {
			writeError(w, http.StatusBadRequest, vErr.Error(), "")
			return
		}
		credPath = filepath.Join(s.store.AccountDir(accID), "credentials.json")
		if wErr := colab.WriteCredentialsFile(credPath, []byte(rawCreds+"\n")); wErr != nil {
			writeError(w, http.StatusInternalServerError, "写入凭据文件失败: "+wErr.Error(), "")
			return
		}
	} else if credPath != "" {
		expanded := config.ExpandPath(credPath)
		data, rErr := os.ReadFile(expanded)
		if rErr != nil {
			writeError(w, http.StatusBadRequest, "无法读取指定的凭据文件: "+rErr.Error(), "")
			return
		}
		if _, vErr := colab.ValidateCredentialsJSON(data); vErr != nil {
			writeError(w, http.StatusBadRequest, "凭据文件内容无效: "+vErr.Error(), "")
			return
		}
	} else {
		writeError(w, http.StatusBadRequest, "请上传/粘贴 Google ADC 凭据 JSON，或填写有效的本地凭据文件路径", "")
		return
	}

	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}

	created, err := s.store.AddAccount(config.AccountProfile{
		ID:                accID,
		Name:              strings.TrimSpace(body.Name),
		Color:             body.Color,
		Enabled:           enabled,
		AuthType:          config.AuthTypeADCFile,
		CredentialsPath:   credPath,
		SessionConfigPath: filepath.Join(s.store.AccountDir(accID), "sessions.json"),
		Email:             strings.TrimSpace(body.Email),
		HTTPProxy:         strings.TrimSpace(body.HTTPProxy),
		HTTPSProxy:        strings.TrimSpace(body.HTTPSProxy),
		NoProxy:           strings.TrimSpace(body.NoProxy),
		AlertLowBalance:   body.AlertLowBalance,
		JasnaOverride:     jasnaOv,
		Notes:             strings.TrimSpace(body.Notes),
	})
	if err != nil {
		if rawCreds != "" {
			_ = os.RemoveAll(s.store.AccountDir(accID))
		}
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	if body.SetDefault && created.Enabled {
		_ = s.store.SetDefaultAccount(created.ID)
	}

	if s.colabSvc != nil {
		s.colabSvc.InvalidateAccount(created.ID)
		if created.Enabled {
			probeCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
			s.refreshAccountAndBroadcast(probeCtx, created.ID)
			cancel()
		} else {
			s.broadcastAccountsChanged()
		}
	} else {
		s.broadcastAccountsChanged()
	}

	latest := s.store.ResolveAccount(created.ID)
	defID := s.store.Get().DefaultAccountID
	writeJSON(w, http.StatusCreated, map[string]any{
		"account": s.buildAccountSummary(latest, defID),
	})
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if _, ok := s.store.GetAccount(id); !ok {
		writeError(w, http.StatusNotFound, "账号不存在", "")
		return
	}

	var body struct {
		Name                 *string                      `json:"name"`
		Color                *string                      `json:"color"`
		Enabled              *bool                        `json:"enabled"`
		Email                *string                      `json:"email"`
		HTTPProxy            *string                      `json:"http_proxy"`
		HTTPSProxy           *string                      `json:"https_proxy"`
		NoProxy              *string                      `json:"no_proxy"`
		AlertLowBalance      *float64                     `json:"alert_low_balance"`
		ClearAlertLowBalance bool                         `json:"clear_alert_low_balance"`
		JasnaOverride        *config.AccountJasnaOverride `json:"jasna_override"`
		ClearJasnaOverride   bool                         `json:"clear_jasna_override"`
		ClearRcloneConfig    bool                         `json:"clear_rclone_config"`
		Notes                *string                      `json:"notes"`
		CredentialsJSON      string                       `json:"credentials_json"`
		CredentialsPath      *string                      `json:"credentials_path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的更新请求 JSON", "")
		return
	}

	if body.HTTPProxy != nil {
		if err := config.ValidateProxyURL(*body.HTTPProxy); err != nil {
			writeError(w, http.StatusBadRequest, "HTTP 代理配置无效: "+err.Error(), "")
			return
		}
	}
	if body.HTTPSProxy != nil {
		if err := config.ValidateProxyURL(*body.HTTPSProxy); err != nil {
			writeError(w, http.StatusBadRequest, "HTTPS 代理配置无效: "+err.Error(), "")
			return
		}
	}
	var sanitizedOv *config.AccountJasnaOverride
	if body.JasnaOverride != nil {
		var err error
		sanitizedOv, err = sanitizeAccountJasnaOverrideInput(body.JasnaOverride)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
	}

	var newCredPath string
	if rawCreds := strings.TrimSpace(body.CredentialsJSON); rawCreds != "" {
		if _, err := colab.ValidateCredentialsJSON([]byte(rawCreds)); err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
		newCredPath = filepath.Join(s.store.AccountDir(id), "credentials.json")
		if err := colab.WriteCredentialsFile(newCredPath, []byte(rawCreds+"\n")); err != nil {
			writeError(w, http.StatusInternalServerError, "写入凭据文件失败: "+err.Error(), "")
			return
		}
	} else if body.CredentialsPath != nil && strings.TrimSpace(*body.CredentialsPath) != "" {
		expanded := config.ExpandPath(*body.CredentialsPath)
		data, err := os.ReadFile(expanded)
		if err != nil {
			writeError(w, http.StatusBadRequest, "无法读取指定的凭据文件: "+err.Error(), "")
			return
		}
		if _, err := colab.ValidateCredentialsJSON(data); err != nil {
			writeError(w, http.StatusBadRequest, "凭据文件内容无效: "+err.Error(), "")
			return
		}
		newCredPath = strings.TrimSpace(*body.CredentialsPath)
	}

	var updateErr error
	updated, err := s.store.UpdateAccount(id, func(acc *config.AccountProfile) {
		if body.Name != nil {
			acc.Name = strings.TrimSpace(*body.Name)
		}
		if body.Color != nil {
			acc.Color = *body.Color
		}
		if body.Enabled != nil {
			if !*body.Enabled {
				// Prevent disabling the last enabled account.
				enabledCount := 0
				for _, other := range s.store.EnabledAccounts() {
					if other.ID != id {
						enabledCount++
					}
				}
				if enabledCount == 0 {
					updateErr = errors.New("至少保留一个处于启用状态的 Colab 账号")
					return
				}
			}
			acc.Enabled = *body.Enabled
		}
		if body.Email != nil {
			acc.Email = strings.TrimSpace(*body.Email)
		}
		if body.HTTPProxy != nil {
			acc.HTTPProxy = strings.TrimSpace(*body.HTTPProxy)
		}
		if body.HTTPSProxy != nil {
			acc.HTTPSProxy = strings.TrimSpace(*body.HTTPSProxy)
		}
		if body.NoProxy != nil {
			acc.NoProxy = strings.TrimSpace(*body.NoProxy)
		}
		if body.ClearAlertLowBalance {
			acc.AlertLowBalance = nil
		} else if body.AlertLowBalance != nil {
			v := *body.AlertLowBalance
			acc.AlertLowBalance = &v
		}
		if body.ClearJasnaOverride {
			acc.JasnaOverride = nil
		} else if sanitizedOv != nil {
			prevRclone := ""
			if acc.JasnaOverride != nil {
				prevRclone = acc.JasnaOverride.RcloneConfig
			}
			nextOv := *sanitizedOv
			if body.ClearRcloneConfig {
				nextOv.RcloneConfig = ""
			} else if strings.TrimSpace(nextOv.RcloneConfig) == "" {
				nextOv.RcloneConfig = prevRclone
			}
			acc.JasnaOverride = &nextOv
		} else if body.ClearRcloneConfig && acc.JasnaOverride != nil {
			acc.JasnaOverride.RcloneConfig = ""
		}
		if body.Notes != nil {
			acc.Notes = strings.TrimSpace(*body.Notes)
		}
		if newCredPath != "" && acc.AuthType != config.AuthTypeSystemDefault {
			acc.CredentialsPath = newCredPath
		}
	})
	if updateErr != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryAccount, "account.update_failed", "更新账号配置失败", updateErr.Error(), id, id, "accounts")
		writeError(w, http.StatusBadRequest, updateErr.Error(), "")
		return
	}
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryAccount, "account.update_failed", "更新账号配置失败", err.Error(), id, id, "accounts")
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	if !updated.Enabled {
		if s.sshPool != nil {
			s.sshPool.DisconnectAccount(updated.ID)
		}
		if s.telemetry != nil {
			s.telemetry.InvalidateAccount(updated.ID)
		}
		if s.jasna != nil {
			s.jasna.InvalidateAccount(updated.ID)
		}
	}
	if s.colabSvc != nil {
		s.colabSvc.InvalidateAccount(updated.ID)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, _ = s.colabSvc.ListSessionsWithOptions(ctx, false)
			_, _ = s.colabSvc.GetUsageWithOptions(ctx, false)
		}()
	}
	s.broadcastAccountsChanged()

	defID := s.store.Get().DefaultAccountID
	writeJSON(w, http.StatusOK, map[string]any{
		"account": s.buildAccountSummary(updated, defID),
	})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	accProfile, ok := s.store.GetAccount(id)
	if !ok {
		writeError(w, http.StatusNotFound, "账号不存在", "")
		return
	}

	if s.sshPool != nil {
		s.sshPool.DisconnectAccount(id)
	}
	if s.telemetry != nil {
		s.telemetry.InvalidateAccount(id)
	}
	if s.jasna != nil {
		s.jasna.InvalidateAccount(id)
	}

	if err := s.store.DeleteAccount(id); err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryAccount, "account.delete_failed", "删除账号失败: "+accProfile.Name, err.Error(), id, id, "accounts")
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	if s.colabSvc != nil {
		s.colabSvc.RemoveAccountState(id)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, _ = s.colabSvc.ListSessionsWithOptions(ctx, false)
			_, _ = s.colabSvc.GetUsageWithOptions(ctx, false)
		}()
	}
	s.broadcastAccountsChanged()

	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":            id,
		"default_account_id": s.store.Get().DefaultAccountID,
	})
}

func (s *Server) handleSetDefaultAccount(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if err := s.store.SetDefaultAccount(id); err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryAccount, "account.set_default_failed", "切换默认账号失败", err.Error(), id, id, "accounts")
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	s.broadcastAccountsChanged()
	writeJSON(w, http.StatusOK, map[string]any{
		"default_account_id": id,
	})
}

func (s *Server) handleRefreshAccount(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	acc, ok := s.store.GetAccount(id)
	if !ok {
		writeError(w, http.StatusNotFound, "账号不存在", "")
		return
	}
	if s.colabSvc != nil {
		s.colabSvc.InvalidateAccount(acc.ID)
		s.refreshAccountAndBroadcast(r.Context(), acc.ID)
	}
	latest := s.store.ResolveAccount(acc.ID)
	defID := s.store.Get().DefaultAccountID
	summary := s.buildAccountSummary(latest, defID)
	if summary.LastError != "" {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryAccount, "account.refresh_failed", "刷新账号状态异常: "+latest.Name, summary.LastError, latest.ID, latest.ID, "accounts")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": summary,
	})
}

func (s *Server) handleStartAccountOAuth(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writeError(w, http.StatusServiceUnavailable, "OAuth 授权服务未初始化", "")
		return
	}
	var body struct {
		AccountID  string `json:"account_id"`
		HTTPProxy  string `json:"http_proxy"`
		HTTPSProxy string `json:"https_proxy"`
	}
	if r.Body != nil {
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "无效的请求体", "")
			return
		}
	}
	httpProxy := strings.TrimSpace(body.HTTPProxy)
	httpsProxy := strings.TrimSpace(body.HTTPSProxy)
	if body.AccountID != "" && httpProxy == "" && httpsProxy == "" {
		httpProxy, httpsProxy, _ = s.store.ResolveAccountProxy(body.AccountID)
	}

	res, err := s.oauth.StartFlow(httpProxy, httpsProxy)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleExchangeAccountOAuth(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writeError(w, http.StatusServiceUnavailable, "OAuth 授权服务未初始化", "")
		return
	}
	var body struct {
		FlowID          string                       `json:"flow_id"`
		Code            string                       `json:"code"`
		AccountID       string                       `json:"account_id"`
		Name            string                       `json:"name"`
		Color           string                       `json:"color"`
		HTTPProxy       string                       `json:"http_proxy"`
		HTTPSProxy      string                       `json:"https_proxy"`
		NoProxy         string                       `json:"no_proxy"`
		AlertLowBalance *float64                     `json:"alert_low_balance"`
		JasnaOverride   *config.AccountJasnaOverride `json:"jasna_override"`
		Notes           string                       `json:"notes"`
		SetDefault      bool                         `json:"set_default"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "无效的授权提交 JSON", "")
		return
	}
	if err := config.ValidateProxyURL(body.HTTPProxy); err != nil {
		writeError(w, http.StatusBadRequest, "HTTP 代理配置无效: "+err.Error(), "")
		return
	}
	if err := config.ValidateProxyURL(body.HTTPSProxy); err != nil {
		writeError(w, http.StatusBadRequest, "HTTPS 代理配置无效: "+err.Error(), "")
		return
	}
	jasnaOv, err := sanitizeAccountJasnaOverrideInput(body.JasnaOverride)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "")
		return
	}

	targetID := strings.ToLower(strings.TrimSpace(body.AccountID))
	httpProxy := strings.TrimSpace(body.HTTPProxy)
	httpsProxy := strings.TrimSpace(body.HTTPSProxy)
	if targetID != "" && httpProxy == "" && httpsProxy == "" {
		httpProxy, httpsProxy, _ = s.store.ResolveAccountProxy(targetID)
	}

	exchRes, err := s.oauth.ExchangeCode(r.Context(), body.FlowID, body.Code, httpProxy, httpsProxy)
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryAccount, "account.oauth_failed", "Google OAuth 授权换取凭据失败", err.Error(), targetID, targetID, "accounts")
		writeError(w, http.StatusBadGateway, err.Error(), "请确认授权码完整粘贴、未过期，且当前代理可访问 oauth2.googleapis.com")
		return
	}

	if targetID != "" {
		existing, ok := s.store.GetAccount(targetID)
		if !ok {
			writeError(w, http.StatusNotFound, "目标账号不存在", "")
			return
		}
		if existing.AuthType == config.AuthTypeSystemDefault {
			writeError(w, http.StatusBadRequest, "系统默认账号使用 CLI 凭据，请直接添加新的独立托管账号或通过 colab 命令重新登录", "")
			return
		}
		credPath := s.store.ResolveAccountCredentialsPath(targetID)
		if credPath == "" {
			credPath = filepath.Join(s.store.AccountDir(targetID), "credentials.json")
		}
		if err := colab.WriteCredentialsFile(credPath, exchRes.CredentialsJSON); err != nil {
			writeError(w, http.StatusInternalServerError, "保存凭据文件失败: "+err.Error(), "")
			return
		}
		if _, err := s.store.UpdateAccount(targetID, func(acc *config.AccountProfile) {
			acc.AuthType = config.AuthTypeOAuthManaged
			acc.CredentialsPath = credPath
			if acc.SessionConfigPath == "" {
				acc.SessionConfigPath = filepath.Join(s.store.AccountDir(targetID), "sessions.json")
			}
			if exchRes.Email != "" {
				acc.Email = exchRes.Email
			}
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error(), "")
			return
		}
		if s.sshPool != nil {
			s.sshPool.DisconnectAccount(targetID)
		}
	} else {
		targetID = config.GenerateAccountID()
		credPath := filepath.Join(s.store.AccountDir(targetID), "credentials.json")
		if err := colab.WriteCredentialsFile(credPath, exchRes.CredentialsJSON); err != nil {
			writeError(w, http.StatusInternalServerError, "保存凭据文件失败: "+err.Error(), "")
			return
		}
		accName := strings.TrimSpace(body.Name)
		if accName == "" {
			accName = exchRes.Email
		}
		created, err := s.store.AddAccount(config.AccountProfile{
			ID:                targetID,
			Name:              accName,
			Color:             body.Color,
			Enabled:           true,
			AuthType:          config.AuthTypeOAuthManaged,
			CredentialsPath:   credPath,
			SessionConfigPath: filepath.Join(s.store.AccountDir(targetID), "sessions.json"),
			Email:             exchRes.Email,
			HTTPProxy:         httpProxy,
			HTTPSProxy:        httpsProxy,
			NoProxy:           strings.TrimSpace(body.NoProxy),
			AlertLowBalance:   body.AlertLowBalance,
			JasnaOverride:     jasnaOv,
			Notes:             strings.TrimSpace(body.Notes),
		})
		if err != nil {
			_ = os.RemoveAll(s.store.AccountDir(targetID))
			writeError(w, http.StatusBadRequest, err.Error(), "")
			return
		}
		targetID = created.ID
		if body.SetDefault {
			_ = s.store.SetDefaultAccount(targetID)
		}
	}

	if s.colabSvc != nil {
		s.colabSvc.InvalidateAccount(targetID)
		probeCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		s.refreshAccountAndBroadcast(probeCtx, targetID)
		cancel()
	} else {
		s.broadcastAccountsChanged()
	}

	latest := s.store.ResolveAccount(targetID)
	defID := s.store.Get().DefaultAccountID
	writeJSON(w, http.StatusOK, map[string]any{
		"account": s.buildAccountSummary(latest, defID),
		"oauth": map[string]any{
			"email":          exchRes.Email,
			"scopes":         exchRes.Scopes,
			"missing_scopes": exchRes.MissingScopes,
			"healthy":        exchRes.Healthy,
		},
	})
}

func (s *Server) handleTestAccountProxy(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	if _, ok := s.store.GetAccount(id); !ok {
		writeError(w, http.StatusNotFound, "账号不存在", "")
		return
	}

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

	accHTTP, accHTTPS, _ := s.store.ResolveAccountProxy(id)
	if hasOverride {
		if override.HTTPProxy != nil {
			accHTTP = strings.TrimSpace(*override.HTTPProxy)
		}
		if override.HTTPSProxy != nil {
			accHTTPS = strings.TrimSpace(*override.HTTPSProxy)
		}
		// If overridden to empty, fall back to global proxy just like ResolveAccountProxy.
		globalCfg := s.store.Get()
		if accHTTP == "" {
			accHTTP = globalCfg.HTTPProxy
		}
		if accHTTPS == "" {
			accHTTPS = globalCfg.HTTPSProxy
		}
	}

	client, err := s.store.BuildHTTPClientForProxy(accHTTP, accHTTPS, 8*time.Second)
	if err != nil {
		writeError(w, http.StatusBadRequest, "代理地址格式无效: "+err.Error(), "")
		return
	}

	effectiveProxy := accHTTPS
	if effectiveProxy == "" {
		effectiveProxy = accHTTP
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, "https://colab.research.google.com/", nil)
	start := time.Now()
	resp, err := client.Do(req)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		s.recordAccountEvent(eventlog.LevelError, eventlog.CategoryAccount, "account.proxy_test_failed", "账号代理连通性测试失败", redactProxyURL(effectiveProxy)+" · "+err.Error(), id, id, "accounts")
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         false,
			"latency_ms": latency,
			"proxy":      effectiveProxy,
			"error":      err.Error(),
		})
		return
	}
	resp.Body.Close()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"status":     resp.StatusCode,
		"latency_ms": latency,
		"proxy":      effectiveProxy,
	})
}
