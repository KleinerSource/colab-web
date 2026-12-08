package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultSystemAccountID identifies the built-in default account backed by global CLI auth & sessions.json.
	DefaultSystemAccountID = "default"

	AuthTypeSystemDefault = "system_default"
	AuthTypeOAuthManaged  = "oauth_managed"
	AuthTypeADCFile       = "adc_file"
)

var (
	reAccountID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

	allowedAccountColors = map[string]struct{}{
		"amber":   {},
		"sky":     {},
		"emerald": {},
		"violet":  {},
		"rose":    {},
		"cyan":    {},
		"indigo":  {},
		"orange":  {},
	}

	accountPaletteOrder = []string{
		"amber", "sky", "emerald", "violet", "rose", "cyan", "indigo", "orange",
	}
)

// AccountJasnaOverride allows a Colab account or compute node to override default Jasna settings.
type AccountJasnaOverride struct {
	JasnaRoot      string  `json:"jasna_root,omitempty"`
	DownloadDir    string  `json:"download_dir,omitempty"`
	OutputDir      string  `json:"output_dir,omitempty"`
	ReleaseVersion string  `json:"release_version,omitempty"`
	MaxConcurrent  int     `json:"max_concurrent,omitempty"`
	UploadMode     string  `json:"upload_mode,omitempty"`
	LocalCopyDir   string  `json:"local_copy_dir,omitempty"`
	DriveDest      string  `json:"drive_dest,omitempty"`
	DriveMountDir  string  `json:"drive_mount_dir,omitempty"`
	RcloneConfig   string  `json:"rclone_config,omitempty"`
	DriveChunkSize string  `json:"drive_chunk_size,omitempty"`
	DriveTransfers int     `json:"drive_transfers,omitempty"`
	UploadSuffix   *string `json:"upload_suffix,omitempty"`
}

// AccountProfile stores identity, auth isolation, proxy override, and Jasna Drive override for one Colab account.
type AccountProfile struct {
	ID                string                `json:"id"`
	Name              string                `json:"name"`
	Color             string                `json:"color"`
	Enabled           bool                  `json:"enabled"`
	AuthType          string                `json:"auth_type"` // system_default | oauth_managed | adc_file
	CredentialsPath   string                `json:"credentials_path,omitempty"`
	SessionConfigPath string                `json:"session_config_path,omitempty"`
	Email             string                `json:"email,omitempty"`
	HTTPProxy         string                `json:"http_proxy,omitempty"`
	HTTPSProxy        string                `json:"https_proxy,omitempty"`
	NoProxy           string                `json:"no_proxy,omitempty"`
	AlertLowBalance                  *float64              `json:"alert_low_balance,omitempty"`
	ColabDispatchMinRemainingMinutes map[string]int        `json:"colab_dispatch_min_remaining_minutes,omitempty"`
	ColabAutoReleaseIdleDevices      map[string]bool       `json:"colab_auto_release_idle_devices,omitempty"`
	JasnaOverride                    *AccountJasnaOverride `json:"jasna_override,omitempty"`
	Notes             string                `json:"notes,omitempty"`
	CreatedAt         time.Time             `json:"created_at,omitempty"`
}

// IsValidAccountID checks that an account ID is safe for URLs, file paths, and SessionRef prefixes.
func IsValidAccountID(id string) bool {
	return reAccountID.MatchString(id)
}

// GenerateAccountID generates a unique account identifier like "acc_1a2b3c4d".
func GenerateAccountID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("acc_%d", time.Now().UnixNano()&0xffffffff)
	}
	return "acc_" + hex.EncodeToString(b[:])
}

// NormalizeAccountColor clamps account badge colors to the supported palette.
func NormalizeAccountColor(raw string, fallbackIndex int) string {
	c := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := allowedAccountColors[c]; ok {
		return c
	}
	if fallbackIndex < 0 {
		fallbackIndex = 0
	}
	return accountPaletteOrder[fallbackIndex%len(accountPaletteOrder)]
}

func defaultSystemAccount() AccountProfile {
	return AccountProfile{
		ID:       DefaultSystemAccountID,
		Name:     "默认账号",
		Color:    "amber",
		Enabled:  true,
		AuthType: AuthTypeSystemDefault,
	}
}

func cloneJasnaOverride(src *AccountJasnaOverride) *AccountJasnaOverride {
	if src == nil {
		return nil
	}
	cp := *src
	if src.UploadSuffix != nil {
		s := *src.UploadSuffix
		cp.UploadSuffix = &s
	}
	return &cp
}

func cloneColabSessionOverrides(src map[string]*AccountJasnaOverride) map[string]*AccountJasnaOverride {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]*AccountJasnaOverride, len(src))
	for k, v := range src {
		if v == nil {
			continue
		}
		out[k] = cloneJasnaOverride(v)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeColabJasnaOverride(raw *AccountJasnaOverride) *AccountJasnaOverride {
	if raw == nil {
		return nil
	}
	ov := cloneJasnaOverride(raw)
	ov.JasnaRoot = cleanOptionalUnixDir(ov.JasnaRoot)
	ov.DownloadDir = cleanOptionalUnixDir(ov.DownloadDir)
	ov.OutputDir = cleanOptionalUnixDir(ov.OutputDir)
	ov.ReleaseVersion = strings.TrimSpace(ov.ReleaseVersion)
	if ov.MaxConcurrent < 0 {
		ov.MaxConcurrent = 0
	} else if ov.MaxConcurrent > 3 {
		ov.MaxConcurrent = 3
	}
	ov.UploadMode = normalizeUploadMode(ov.UploadMode, true)
	ov.LocalCopyDir = strings.TrimSpace(ov.LocalCopyDir)
	ov.DriveDest = strings.TrimSpace(ov.DriveDest)
	ov.DriveMountDir = strings.TrimSpace(ov.DriveMountDir)
	ov.RcloneConfig = ""
	ov.DriveChunkSize = strings.TrimSpace(ov.DriveChunkSize)
	if ov.DriveTransfers < 0 {
		ov.DriveTransfers = 0
	} else if ov.DriveTransfers > 16 {
		ov.DriveTransfers = 16
	}
	if ov.UploadSuffix != nil {
		if norm, err := NormalizeUploadSuffix(*ov.UploadSuffix); err == nil {
			ov.UploadSuffix = &norm
		} else {
			ov.UploadSuffix = nil
		}
	}
	if ov.JasnaRoot == "" &&
		ov.DownloadDir == "" &&
		ov.OutputDir == "" &&
		ov.ReleaseVersion == "" &&
		ov.MaxConcurrent == 0 &&
		ov.UploadMode == "" &&
		ov.LocalCopyDir == "" &&
		ov.DriveDest == "" &&
		ov.DriveMountDir == "" &&
		ov.RcloneConfig == "" &&
		ov.DriveChunkSize == "" &&
		ov.DriveTransfers == 0 &&
		ov.UploadSuffix == nil {
		return nil
	}
	return ov
}

func normalizeColabSessionOverrides(cfg *AppConfig) {
	if len(cfg.ColabSessionOverrides) == 0 {
		cfg.ColabSessionOverrides = nil
		return
	}
	cleaned := make(map[string]*AccountJasnaOverride, len(cfg.ColabSessionOverrides))
	for rawKey, rawOv := range cfg.ColabSessionOverrides {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		if norm := normalizeColabJasnaOverride(rawOv); norm != nil {
			cleaned[key] = norm
		}
	}
	if len(cleaned) == 0 {
		cfg.ColabSessionOverrides = nil
		return
	}
	cfg.ColabSessionOverrides = cleaned
}

func cloneAccount(src AccountProfile) AccountProfile {
	cp := src
	if src.AlertLowBalance != nil {
		v := *src.AlertLowBalance
		cp.AlertLowBalance = &v
	}
	cp.ColabDispatchMinRemainingMinutes = cloneIntMap(src.ColabDispatchMinRemainingMinutes)
	cp.ColabAutoReleaseIdleDevices = cloneBoolMap(src.ColabAutoReleaseIdleDevices)
	cp.JasnaOverride = cloneJasnaOverride(src.JasnaOverride)
	return cp
}

func cloneAccounts(src []AccountProfile) []AccountProfile {
	if src == nil {
		return nil
	}
	out := make([]AccountProfile, len(src))
	for i := range src {
		out[i] = cloneAccount(src[i])
	}
	return out
}

func normalizeAccountProfile(acc AccountProfile, idx int) (AccountProfile, bool) {
	acc.ID = strings.ToLower(strings.TrimSpace(acc.ID))
	if !IsValidAccountID(acc.ID) {
		return AccountProfile{}, false
	}
	acc.Name = strings.TrimSpace(acc.Name)
	if acc.Name == "" {
		if acc.ID == DefaultSystemAccountID {
			acc.Name = "默认账号"
		} else if strings.TrimSpace(acc.Email) != "" {
			acc.Name = strings.TrimSpace(acc.Email)
		} else {
			acc.Name = acc.ID
		}
	}
	acc.Color = NormalizeAccountColor(acc.Color, idx)
	acc.AuthType = strings.ToLower(strings.TrimSpace(acc.AuthType))
	switch acc.AuthType {
	case AuthTypeSystemDefault, AuthTypeOAuthManaged, AuthTypeADCFile:
	default:
		if acc.ID == DefaultSystemAccountID {
			acc.AuthType = AuthTypeSystemDefault
		} else {
			acc.AuthType = AuthTypeADCFile
		}
	}
	acc.CredentialsPath = strings.TrimSpace(acc.CredentialsPath)
	acc.SessionConfigPath = strings.TrimSpace(acc.SessionConfigPath)
	acc.Email = strings.TrimSpace(acc.Email)
	acc.HTTPProxy = strings.TrimSpace(acc.HTTPProxy)
	acc.HTTPSProxy = strings.TrimSpace(acc.HTTPSProxy)
	acc.NoProxy = strings.TrimSpace(acc.NoProxy)
	acc.Notes = strings.TrimSpace(acc.Notes)

	if acc.AlertLowBalance != nil && *acc.AlertLowBalance < 0 {
		v := 0.0
		acc.AlertLowBalance = &v
	}
	acc.ColabDispatchMinRemainingMinutes = NormalizeColabDispatchMinRemainingMinutes(acc.ColabDispatchMinRemainingMinutes)
	acc.ColabAutoReleaseIdleDevices = NormalizeColabAutoReleaseIdleDevices(acc.ColabAutoReleaseIdleDevices)

	acc.JasnaOverride = nil

	return acc, true
}

// ColabDispatchMinRemainingMinutesForDevice returns the per-account dispatch min remaining minutes for deviceType (0 if unrestricted).
func (a AccountProfile) ColabDispatchMinRemainingMinutesForDevice(deviceType string) int {
	key := NormalizeColabDeviceTypeKey(deviceType)
	if key == "" {
		return 0
	}
	mins := a.ColabDispatchMinRemainingMinutes[key]
	if mins <= 0 {
		return 0
	}
	return mins
}

// ColabAutoReleaseThresholdMinutesForDevice returns the remaining-minutes threshold and enabled status for idle auto-release of deviceType.
func (a AccountProfile) ColabAutoReleaseThresholdMinutesForDevice(deviceType string) (int, bool) {
	key := NormalizeColabDeviceTypeKey(deviceType)
	if key == "" || !a.ColabAutoReleaseIdleDevices[key] {
		return 0, false
	}
	mins := a.ColabDispatchMinRemainingMinutes[key]
	if mins <= 0 {
		return 0, false
	}
	return mins, true
}

// HasAnyColabAutoReleaseIdleEnabled reports whether this account has at least one device type with both auto-release enabled and a positive dispatch threshold.
func (a AccountProfile) HasAnyColabAutoReleaseIdleEnabled() bool {
	for key, enabled := range a.ColabAutoReleaseIdleDevices {
		if !enabled {
			continue
		}
		if a.ColabDispatchMinRemainingMinutes[key] > 0 {
			return true
		}
	}
	return false
}

// FindAccountForPolicy performs an exact account lookup by ID (defaulting empty ID to DefaultSystemAccountID) without falling back to other accounts.
func (c AppConfig) FindAccountForPolicy(accountID string) (AccountProfile, bool) {
	id := strings.ToLower(strings.TrimSpace(accountID))
	if id == "" {
		id = DefaultSystemAccountID
	}
	for _, acc := range c.Accounts {
		if acc.ID == id {
			return cloneAccount(acc), true
		}
	}
	return AccountProfile{}, false
}

// ColabDispatchMinRemainingMinutesForAccountDevice returns the configured dispatch min remaining minutes for accountID and deviceType (0 if none).
func (c AppConfig) ColabDispatchMinRemainingMinutesForAccountDevice(accountID, deviceType string) int {
	acc, ok := c.FindAccountForPolicy(accountID)
	if !ok {
		return 0
	}
	return acc.ColabDispatchMinRemainingMinutesForDevice(deviceType)
}

// ColabAutoReleaseThresholdMinutesForAccountDevice returns the idle auto-release threshold in minutes and enabled status for accountID and deviceType.
func (c AppConfig) ColabAutoReleaseThresholdMinutesForAccountDevice(accountID, deviceType string) (int, bool) {
	acc, ok := c.FindAccountForPolicy(accountID)
	if !ok {
		return 0, false
	}
	return acc.ColabAutoReleaseThresholdMinutesForDevice(deviceType)
}

// HasAnyColabAutoReleaseIdleEnabled reports whether any configured account has at least one device type with idle auto-release enabled.
func (c AppConfig) HasAnyColabAutoReleaseIdleEnabled() bool {
	for _, acc := range c.Accounts {
		if acc.HasAnyColabAutoReleaseIdleEnabled() {
			return true
		}
	}
	return false
}

func normalizeAccountsConfig(cfg *AppConfig) {
	cleaned := make([]AccountProfile, 0, len(cfg.Accounts))
	seen := make(map[string]struct{}, len(cfg.Accounts))
	for i, raw := range cfg.Accounts {
		norm, ok := normalizeAccountProfile(raw, i)
		if !ok {
			continue
		}
		if _, dup := seen[norm.ID]; dup {
			continue
		}
		seen[norm.ID] = struct{}{}
		cleaned = append(cleaned, norm)
	}
	if len(cleaned) == 0 {
		cleaned = []AccountProfile{defaultSystemAccount()}
	}
	cfg.Accounts = cleaned

	defID := strings.ToLower(strings.TrimSpace(cfg.DefaultAccountID))
	foundEnabled := false
	foundAny := false
	for _, acc := range cfg.Accounts {
		if acc.ID == defID {
			foundAny = true
			if acc.Enabled {
				foundEnabled = true
			}
			break
		}
	}
	if !foundEnabled {
		if !foundAny {
			defID = ""
		}
		for _, acc := range cfg.Accounts {
			if acc.Enabled {
				defID = acc.ID
				foundEnabled = true
				break
			}
		}
		if !foundEnabled && defID == "" {
			defID = cfg.Accounts[0].ID
		}
	}
	cfg.DefaultAccountID = defID
}

// AccountDir returns the managed per-account storage directory (~/.config/colab-web/accounts/<id>).
func (s *Store) AccountDir(accountID string) string {
	id := strings.ToLower(strings.TrimSpace(accountID))
	if !IsValidAccountID(id) {
		id = DefaultSystemAccountID
	}
	return filepath.Join(s.ConfigDir(), "accounts", id)
}

// ListAccounts returns a deep copy of all configured accounts.
func (s *Store) ListAccounts() []AccountProfile {
	cfg := s.Get()
	return cloneAccounts(cfg.Accounts)
}

// EnabledAccounts returns a deep copy of all enabled accounts.
func (s *Store) EnabledAccounts() []AccountProfile {
	cfg := s.Get()
	out := make([]AccountProfile, 0, len(cfg.Accounts))
	for _, acc := range cfg.Accounts {
		if acc.Enabled {
			out = append(out, cloneAccount(acc))
		}
	}
	return out
}

// GetAccount looks up an account by ID.
func (s *Store) GetAccount(id string) (AccountProfile, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return AccountProfile{}, false
	}
	cfg := s.Get()
	for _, acc := range cfg.Accounts {
		if acc.ID == want {
			return cloneAccount(acc), true
		}
	}
	return AccountProfile{}, false
}

// ResolveAccount returns the requested account or falls back to default_account_id -> "default" -> first enabled.
func (s *Store) ResolveAccount(accountID string) AccountProfile {
	cfg := s.Get()
	return resolveAccountFromConfig(cfg, accountID)
}

func resolveAccountFromConfig(cfg AppConfig, accountID string) AccountProfile {
	want := strings.ToLower(strings.TrimSpace(accountID))
	if want != "" {
		for _, acc := range cfg.Accounts {
			if acc.ID == want {
				return cloneAccount(acc)
			}
		}
	}
	if cfg.DefaultAccountID != "" {
		for _, acc := range cfg.Accounts {
			if acc.ID == cfg.DefaultAccountID {
				return cloneAccount(acc)
			}
		}
	}
	for _, acc := range cfg.Accounts {
		if acc.ID == DefaultSystemAccountID {
			return cloneAccount(acc)
		}
	}
	for _, acc := range cfg.Accounts {
		if acc.Enabled {
			return cloneAccount(acc)
		}
	}
	if len(cfg.Accounts) > 0 {
		return cloneAccount(cfg.Accounts[0])
	}
	return defaultSystemAccount()
}

// AddAccount adds a new account profile and persists config.json.
func (s *Store) AddAccount(acc AccountProfile) (AccountProfile, error) {
	if strings.TrimSpace(acc.ID) == "" {
		acc.ID = GenerateAccountID()
	}
	acc.ID = strings.ToLower(strings.TrimSpace(acc.ID))
	if !IsValidAccountID(acc.ID) {
		return AccountProfile{}, errors.New("账号 ID 格式无效（仅允许小写字母、数字、下划线和连字符，1-32位）")
	}
	if err := ValidateProxyURL(acc.HTTPProxy); err != nil {
		return AccountProfile{}, fmt.Errorf("HTTP 代理无效: %w", err)
	}
	if err := ValidateProxyURL(acc.HTTPSProxy); err != nil {
		return AccountProfile{}, fmt.Errorf("HTTPS 代理无效: %w", err)
	}
	if acc.CreatedAt.IsZero() {
		acc.CreatedAt = time.Now().UTC()
	}

	var created AccountProfile
	var addErr error
	_, err := s.Update(func(c *AppConfig) {
		for _, existing := range c.Accounts {
			if existing.ID == acc.ID {
				addErr = fmt.Errorf("账号 ID %q 已存在", acc.ID)
				return
			}
		}
		norm, ok := normalizeAccountProfile(acc, len(c.Accounts))
		if !ok {
			addErr = errors.New("账号配置无效")
			return
		}
		if norm.AuthType == AuthTypeOAuthManaged && norm.CredentialsPath == "" {
			norm.CredentialsPath = filepath.Join(s.AccountDir(norm.ID), "credentials.json")
		}
		if norm.AuthType != AuthTypeSystemDefault && norm.SessionConfigPath == "" {
			norm.SessionConfigPath = filepath.Join(s.AccountDir(norm.ID), "sessions.json")
		}
		c.Accounts = append(c.Accounts, norm)
		created = cloneAccount(norm)
	})
	if addErr != nil {
		return AccountProfile{}, addErr
	}
	if err != nil {
		return AccountProfile{}, err
	}
	return created, nil
}

// UpdateAccount mutates an existing account profile atomically and persists config.json.
func (s *Store) UpdateAccount(id string, fn func(*AccountProfile)) (AccountProfile, error) {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return AccountProfile{}, errors.New("账号 ID 不能为空")
	}

	var updated AccountProfile
	var updateErr error
	_, err := s.Update(func(c *AppConfig) {
		idx := -1
		for i := range c.Accounts {
			if c.Accounts[i].ID == want {
				idx = i
				break
			}
		}
		if idx < 0 {
			updateErr = fmt.Errorf("账号 %q 不存在", id)
			return
		}
		candidate := cloneAccount(c.Accounts[idx])
		fn(&candidate)
		if !candidate.Enabled {
			otherEnabled := false
			for i := range c.Accounts {
				if i != idx && c.Accounts[i].Enabled {
					otherEnabled = true
					break
				}
			}
			if !otherEnabled {
				updateErr = errors.New("至少保留一个处于启用状态的 Colab 账号")
				return
			}
		}
		if err := ValidateProxyURL(candidate.HTTPProxy); err != nil {
			updateErr = fmt.Errorf("HTTP 代理无效: %w", err)
			return
		}
		if err := ValidateProxyURL(candidate.HTTPSProxy); err != nil {
			updateErr = fmt.Errorf("HTTPS 代理无效: %w", err)
			return
		}
		norm, ok := normalizeAccountProfile(candidate, idx)
		if !ok {
			updateErr = errors.New("账号配置无效")
			return
		}
		c.Accounts[idx] = norm
		updated = cloneAccount(norm)
	})
	if updateErr != nil {
		return AccountProfile{}, updateErr
	}
	if err != nil {
		return AccountProfile{}, err
	}
	return updated, nil
}

// DeleteAccount removes an account and cleans up its managed directory under ~/.config/colab-web/accounts/<id>.
func (s *Store) DeleteAccount(id string) error {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return errors.New("账号 ID 不能为空")
	}

	var delErr error
	var deletedAuthType string
	_, err := s.Update(func(c *AppConfig) {
		if len(c.Accounts) <= 1 {
			delErr = errors.New("至少保留一个 Colab 账号，无法删除最后一个账号")
			return
		}
		idx := -1
		for i := range c.Accounts {
			if c.Accounts[i].ID == want {
				idx = i
				break
			}
		}
		if idx < 0 {
			delErr = fmt.Errorf("账号 %q 不存在", id)
			return
		}
		deletedAuthType = c.Accounts[idx].AuthType
		next := make([]AccountProfile, 0, len(c.Accounts)-1)
		next = append(next, c.Accounts[:idx]...)
		next = append(next, c.Accounts[idx+1:]...)
		c.Accounts = next
		if c.DefaultAccountID == want {
			c.DefaultAccountID = ""
		}
	})
	if delErr != nil {
		return delErr
	}
	if err != nil {
		return err
	}

	if deletedAuthType != AuthTypeSystemDefault {
		managedRoot := filepath.Clean(filepath.Join(s.ConfigDir(), "accounts"))
		targetDir := filepath.Clean(s.AccountDir(want))
		rel, relErr := filepath.Rel(managedRoot, targetDir)
		if relErr == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			_ = os.RemoveAll(targetDir)
		}
	}
	return nil
}

// SetDefaultAccount updates default_account_id to an existing account.
func (s *Store) SetDefaultAccount(id string) error {
	want := strings.ToLower(strings.TrimSpace(id))
	if want == "" {
		return errors.New("账号 ID 不能为空")
	}
	var setErr error
	_, err := s.Update(func(c *AppConfig) {
		for _, acc := range c.Accounts {
			if acc.ID == want {
				if !acc.Enabled {
					setErr = errors.New("无法将已停用的账号设为默认账号")
					return
				}
				c.DefaultAccountID = want
				return
			}
		}
		setErr = fmt.Errorf("账号 %q 不存在", id)
	})
	if setErr != nil {
		return setErr
	}
	return err
}

// ResolveAccountSessionFilePath returns the sessions.json path used by accountID.
func (s *Store) ResolveAccountSessionFilePath(accountID string) string {
	cfg := s.Get()
	acc := resolveAccountFromConfig(cfg, accountID)
	if acc.AuthType == AuthTypeSystemDefault {
		if cfg.SessionConfigPath != "" {
			return ExpandPath(cfg.SessionConfigPath)
		}
		return filepath.Join(s.ResolveColabConfigDir(), "sessions.json")
	}
	if acc.SessionConfigPath != "" {
		return ExpandPath(acc.SessionConfigPath)
	}
	return filepath.Join(s.AccountDir(acc.ID), "sessions.json")
}

// ResolveAccountCredentialsPath returns the credentials JSON path for managed/ADC accounts (empty for system_default).
func (s *Store) ResolveAccountCredentialsPath(accountID string) string {
	cfg := s.Get()
	acc := resolveAccountFromConfig(cfg, accountID)
	if acc.AuthType == AuthTypeSystemDefault {
		return ""
	}
	if acc.CredentialsPath != "" {
		return ExpandPath(acc.CredentialsPath)
	}
	if acc.AuthType == AuthTypeOAuthManaged {
		return filepath.Join(s.AccountDir(acc.ID), "credentials.json")
	}
	return ""
}

// ResolveAccountAuthMode returns the --auth strategy passed to colab CLI for accountID.
func (s *Store) ResolveAccountAuthMode(accountID string) string {
	cfg := s.Get()
	acc := resolveAccountFromConfig(cfg, accountID)
	if acc.AuthType == AuthTypeSystemDefault {
		return cfg.AuthMode
	}
	return "adc"
}

// ResolveAccountProxy returns effective proxy settings for accountID (falling back to global proxy settings).
func (s *Store) ResolveAccountProxy(accountID string) (httpProxy, httpsProxy, noProxy string) {
	cfg := s.Get()
	acc := resolveAccountFromConfig(cfg, accountID)
	httpProxy = cfg.HTTPProxy
	httpsProxy = cfg.HTTPSProxy
	noProxy = cfg.NoProxy
	if acc.HTTPProxy != "" {
		httpProxy = acc.HTTPProxy
	}
	if acc.HTTPSProxy != "" {
		httpsProxy = acc.HTTPSProxy
	}
	if acc.NoProxy != "" {
		noProxy = acc.NoProxy
	}
	return httpProxy, httpsProxy, noProxy
}

// ResolveAccountAlertLowBalance returns the effective low-balance alert threshold for accountID.
func (s *Store) ResolveAccountAlertLowBalance(accountID string) float64 {
	cfg := s.Get()
	acc := resolveAccountFromConfig(cfg, accountID)
	if acc.AlertLowBalance != nil {
		return *acc.AlertLowBalance
	}
	return cfg.AlertLowBalance
}

func applyJasnaOverride(j JasnaConfig, ov *AccountJasnaOverride) JasnaConfig {
	if ov == nil {
		return j
	}
	if ov.JasnaRoot != "" {
		j.JasnaRoot = ov.JasnaRoot
	}
	if ov.DownloadDir != "" {
		j.DownloadDir = ov.DownloadDir
	}
	if ov.OutputDir != "" {
		j.OutputDir = ov.OutputDir
	}
	if ov.ReleaseVersion != "" {
		j.ReleaseVersion = ov.ReleaseVersion
	}
	if ov.MaxConcurrent > 0 {
		j.MaxConcurrent = ov.MaxConcurrent
	}
	if ov.UploadMode != "" {
		j.UploadMode = ov.UploadMode
		j.AutoUpload = ov.UploadMode != "none"
	}
	if ov.LocalCopyDir != "" {
		j.LocalCopyDir = ov.LocalCopyDir
	}
	if ov.DriveDest != "" {
		j.DriveDest = ov.DriveDest
	}
	if ov.DriveMountDir != "" {
		j.DriveMountDir = ov.DriveMountDir
	}
	if ov.RcloneConfig != "" {
		j.RcloneConfig = ov.RcloneConfig
	}
	if ov.DriveChunkSize != "" {
		j.DriveChunkSize = ov.DriveChunkSize
	}
	if ov.DriveTransfers > 0 {
		j.DriveTransfers = ov.DriveTransfers
	}
	if ov.UploadSuffix != nil {
		j.UploadSuffix = *ov.UploadSuffix
	}
	return j
}

// ResolveAccountJasnaConfig returns the global JasnaConfig baseline.
// Colab account-level Jasna/Drive overrides are deprecated; per-node settings use Global -> ColabSessionOverrides.
func (s *Store) ResolveAccountJasnaConfig(accountID string) JasnaConfig {
	_ = accountID
	return s.Get().Jasna
}

// GetColabSessionJasnaOverride returns a deep copy of the per-Colab-session Jasna override, or nil if unset.
func (s *Store) GetColabSessionJasnaOverride(sessionKey string) *AccountJasnaOverride {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return nil
	}
	cfg := s.Get()
	return cloneJasnaOverride(cfg.ColabSessionOverrides[key])
}

// ResolveColabSessionJasnaConfig resolves effective JasnaConfig for a specific Colab session (Global -> Session).
// rclone_config is strictly one-shot per node and is NEVER inherited from global Jasna config.
// Inherited global UploadMode == "rclone" is also downgraded to "none" unless this session explicitly enables it or supplies its own rclone_config.
func (s *Store) ResolveColabSessionJasnaConfig(accountID, sessionKey string) JasnaConfig {
	_ = accountID
	cfg := s.Get()
	j := cfg.Jasna
	j.RcloneConfig = ""
	var sessOv *AccountJasnaOverride
	if key := strings.TrimSpace(sessionKey); key != "" && len(cfg.ColabSessionOverrides) > 0 {
		sessOv = cfg.ColabSessionOverrides[key]
		j = applyJasnaOverride(j, sessOv)
	}
	if (sessOv == nil || sessOv.UploadMode == "") && strings.EqualFold(strings.TrimSpace(j.UploadMode), "rclone") && strings.TrimSpace(j.RcloneConfig) == "" {
		j.UploadMode = "none"
		j.AutoUpload = false
	}
	return j
}

// UpdateColabSessionJasnaOverride updates (or clears if empty after normalization) the per-session override for sessionKey.
func (s *Store) UpdateColabSessionJasnaOverride(sessionKey string, fn func(*AccountJasnaOverride)) error {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return errors.New("Colab 会话标识不能为空")
	}
	_, err := s.Update(func(c *AppConfig) {
		if c.ColabSessionOverrides == nil {
			c.ColabSessionOverrides = make(map[string]*AccountJasnaOverride)
		}
		ov := cloneJasnaOverride(c.ColabSessionOverrides[key])
		if ov == nil {
			ov = &AccountJasnaOverride{}
		}
		if fn != nil {
			fn(ov)
		}
		if norm := normalizeColabJasnaOverride(ov); norm != nil {
			c.ColabSessionOverrides[key] = norm
		} else {
			delete(c.ColabSessionOverrides, key)
		}
	})
	return err
}

// DeleteColabSessionJasnaOverride removes any stored override for sessionKey without writing if absent.
func (s *Store) DeleteColabSessionJasnaOverride(sessionKey string) error {
	key := strings.TrimSpace(sessionKey)
	if key == "" {
		return nil
	}
	if existing := s.GetColabSessionJasnaOverride(key); existing == nil {
		return nil
	}
	_, err := s.Update(func(c *AppConfig) {
		delete(c.ColabSessionOverrides, key)
	})
	return err
}

func (s *Store) collectActiveProxyURLsLocked(cfg AppConfig) []string {
	var list []string
	if cfg.HTTPProxy != "" {
		list = append(list, cfg.HTTPProxy)
	}
	if cfg.HTTPSProxy != "" {
		list = append(list, cfg.HTTPSProxy)
	}
	for _, acc := range cfg.Accounts {
		if !acc.Enabled {
			continue
		}
		if acc.HTTPProxy != "" {
			list = append(list, acc.HTTPProxy)
		}
		if acc.HTTPSProxy != "" {
			list = append(list, acc.HTTPSProxy)
		}
	}
	if cfg.LocalNode.Enabled {
		if cfg.LocalNode.HTTPProxy != "" {
			list = append(list, cfg.LocalNode.HTTPProxy)
		}
		if cfg.LocalNode.HTTPSProxy != "" {
			list = append(list, cfg.LocalNode.HTTPSProxy)
		}
	}
	for _, n := range cfg.SSHNodes {
		if !n.Enabled {
			continue
		}
		if n.HTTPProxy != "" {
			list = append(list, n.HTTPProxy)
		}
		if n.HTTPSProxy != "" {
			list = append(list, n.HTTPSProxy)
		}
	}
	return list
}

// BuildSubprocessEnvForAccount constructs a clean UTF-8 environment with per-account proxy and credential overrides.
func (s *Store) BuildSubprocessEnvForAccount(accountID string) []string {
	cfg := s.Get()
	acc := resolveAccountFromConfig(cfg, accountID)
	accHTTP, accHTTPS, accNoProxy := s.ResolveAccountProxy(acc.ID)

	env := os.Environ()
	overrides := map[string]string{
		"PYTHONUTF8":       "1",
		"PYTHONIOENCODING": "utf-8",
		"PYTHONUNBUFFERED": "1",
		"NO_COLOR":         "1",
		"TERM":             "dumb",
	}
	if lookupEnvCaseInsensitive(env, "COLAB_CLI_REQUEST_TIMEOUT") == "" {
		overrides["COLAB_CLI_REQUEST_TIMEOUT"] = "300"
	}

	if acc.AuthType != AuthTypeSystemDefault {
		if credPath := s.ResolveAccountCredentialsPath(acc.ID); credPath != "" {
			overrides["GOOGLE_APPLICATION_CREDENTIALS"] = credPath
		}
	}

	inhHTTP := lookupEnvCaseInsensitive(env, "http_proxy", "HTTP_PROXY")
	inhHTTPS := lookupEnvCaseInsensitive(env, "https_proxy", "HTTPS_PROXY")
	inhAll := lookupEnvCaseInsensitive(env, "all_proxy", "ALL_PROXY")

	httpProxy := accHTTP
	if httpProxy == "" {
		if isSOCKS5ProxyURL(inhHTTP) {
			httpProxy = inhHTTP
		} else if inhHTTP == "" && isSOCKS5ProxyURL(inhAll) {
			httpProxy = inhAll
		}
	}

	httpsProxy := accHTTPS
	if httpsProxy == "" {
		if isSOCKS5ProxyURL(inhHTTPS) {
			httpsProxy = inhHTTPS
		} else if inhHTTPS == "" && isSOCKS5ProxyURL(inhAll) {
			httpsProxy = inhAll
		}
	}

	bridgedSOCKS := false
	explicitProxy := accHTTP != "" || accHTTPS != ""

	if httpProxy != "" {
		if isSOCKS5ProxyURL(httpProxy) {
			if localURL, err := s.ensureSOCKSBridge(httpProxy); err == nil {
				httpProxy = localURL
				bridgedSOCKS = true
			}
		}
		overrides["HTTP_PROXY"] = httpProxy
		overrides["http_proxy"] = httpProxy
	}
	if httpsProxy != "" {
		if isSOCKS5ProxyURL(httpsProxy) {
			if localURL, err := s.ensureSOCKSBridge(httpsProxy); err == nil {
				httpsProxy = localURL
				bridgedSOCKS = true
			}
		}
		overrides["HTTPS_PROXY"] = httpsProxy
		overrides["https_proxy"] = httpsProxy
	}
	if accNoProxy != "" {
		overrides["NO_PROXY"] = accNoProxy
		overrides["no_proxy"] = accNoProxy
	}

	stripUpper := make(map[string]struct{}, len(overrides)+1)
	for k := range overrides {
		stripUpper[strings.ToUpper(k)] = struct{}{}
	}
	if bridgedSOCKS || explicitProxy {
		stripUpper["ALL_PROXY"] = struct{}{}
	}

	out := make([]string, 0, len(env)+len(overrides))
	for _, entry := range env {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, stripped := stripUpper[strings.ToUpper(k)]; stripped {
			continue
		}
		out = append(out, entry)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func proxyURLBypassingLoopback(parsed *url.URL) func(*http.Request) (*url.URL, error) {
	base := http.ProxyURL(parsed)
	return func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil {
			host := strings.ToLower(req.URL.Hostname())
			if host == "127.0.0.1" || host == "localhost" || host == "::1" {
				return nil, nil
			}
		}
		return base(req)
	}
}

// BuildHTTPClientForProxy constructs an *http.Client honoring explicit HTTP/HTTPS/SOCKS5 proxies (or env fallback).
func (s *Store) BuildHTTPClientForProxy(httpProxy, httpsProxy string, timeout time.Duration) (*http.Client, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	proxyURLStr := strings.TrimSpace(httpsProxy)
	if proxyURLStr == "" {
		proxyURLStr = strings.TrimSpace(httpProxy)
	}
	if proxyURLStr != "" {
		if err := ValidateProxyURL(proxyURLStr); err != nil {
			return nil, err
		}
		if isSOCKS5ProxyURL(proxyURLStr) {
			bridged, err := s.ensureSOCKSBridge(proxyURLStr)
			if err != nil {
				return nil, fmt.Errorf("初始化 SOCKS5 代理桥接失败: %w", err)
			}
			proxyURLStr = bridged
		}
		parsed, err := url.Parse(proxyURLStr)
		if err != nil {
			return nil, err
		}
		return &http.Client{
			Transport: s.getOrCreateHTTPTransport("url:"+proxyURLStr, http.ProxyURL(parsed)),
			Timeout:   timeout,
		}, nil
	}

	// Fallback: check inherited SOCKS5 env vars just like BuildSubprocessEnvForAccount.
	env := os.Environ()
	inhHTTPS := lookupEnvCaseInsensitive(env, "https_proxy", "HTTPS_PROXY")
	inhHTTP := lookupEnvCaseInsensitive(env, "http_proxy", "HTTP_PROXY")
	inhAll := lookupEnvCaseInsensitive(env, "all_proxy", "ALL_PROXY")
	cand := inhHTTPS
	if cand == "" {
		cand = inhHTTP
	}
	if cand == "" {
		cand = inhAll
	}
	if isSOCKS5ProxyURL(cand) {
		if bridged, err := s.ensureSOCKSBridge(cand); err == nil {
			if parsed, pErr := url.Parse(bridged); pErr == nil {
				return &http.Client{
					Transport: s.getOrCreateHTTPTransport("env-socks:"+bridged, proxyURLBypassingLoopback(parsed)),
					Timeout:   timeout,
				}, nil
			}
		}
	}

	return &http.Client{
		Transport: s.getOrCreateHTTPTransport("env", http.ProxyFromEnvironment),
		Timeout:   timeout,
	}, nil
}

// BuildHTTPClientForAccount constructs an *http.Client using the resolved proxy settings for accountID.
func (s *Store) BuildHTTPClientForAccount(accountID string, timeout time.Duration) (*http.Client, error) {
	httpProxy, httpsProxy, _ := s.ResolveAccountProxy(accountID)
	return s.BuildHTTPClientForProxy(httpProxy, httpsProxy, timeout)
}
