package config

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// TelegramConfig stores Telegram Bot notification settings and per-event toggles.
type TelegramConfig struct {
	Enabled             bool   `json:"enabled"`
	BotToken            string `json:"bot_token"`
	ChatID              string `json:"chat_id"`
	MessageThreadID     string `json:"message_thread_id"`
	APIBaseURL          string `json:"api_base_url"`
	Silent              bool   `json:"silent"`
	NotifyDeviceReady   bool   `json:"notify_device_ready"`
	NotifyDeviceFail    bool   `json:"notify_device_fail"`
	NotifyRetryProgress bool   `json:"notify_retry_progress"`
	NotifyRunDone       bool   `json:"notify_run_done"`
	NotifyExecDone      bool   `json:"notify_exec_done"`
	NotifyInstallDone   bool   `json:"notify_install_done"`
	NotifyDeviceStop    bool   `json:"notify_device_stop"`
	NotifyLowBalance    bool   `json:"notify_low_balance"`
	NotifyJasnaDone     bool   `json:"notify_jasna_done"`
	NotifyJasnaFailed   bool   `json:"notify_jasna_failed"`
	NotifyJasnaUploaded bool   `json:"notify_jasna_uploaded"`
}

// JasnaConfig stores default deployment, license, inference, and Google Drive upload settings for Jasna LTX.
type JasnaConfig struct {
	ScriptDir       string `json:"script_dir"`
	JasnaRoot       string `json:"jasna_root"`
	ReleaseVersion  string `json:"release_version"`
	LicenseCode     string `json:"-"`
	DefaultMode     string `json:"default_mode"`
	InputSource     string `json:"input_source"`
	DefaultModel    string `json:"default_model"`
	OutputFormat    string `json:"output_format"`
	Codec           string `json:"codec"`
	CQ              int    `json:"cq"`
	LTXFast         bool   `json:"ltx_fast"`
	LTXLargeCanvas  bool   `json:"ltx_large_canvas"`
	LTXOverlap      int    `json:"ltx_overlap"`
	LTXVAEEncoder   string `json:"ltx_vae_encoder"`
	LTXVAEDecoder   string `json:"ltx_vae_decoder"`
	LTXSeed         int64  `json:"ltx_seed"`
	Upscale         string `json:"upscale"`
	UpscaleHeight   int    `json:"upscale_height"`
	EncoderSettings string `json:"encoder_settings"`
	AutoUpload      bool   `json:"auto_upload"`
	UploadMode      string `json:"upload_mode"`
	DriveDest       string `json:"drive_dest"`
	DriveMountDir   string `json:"drive_mount_dir"`
	RcloneConfig    string `json:"rclone_config"`
	DriveChunkSize  string `json:"drive_chunk_size"`
	DriveTransfers  int    `json:"drive_transfers"`
	MaxConcurrent   int    `json:"max_concurrent"`
}

// AppConfig stores user-configurable runtime settings for colab-web.
type AppConfig struct {
	ColabBin          string         `json:"colab_bin"`
	AuthMode          string         `json:"auth_mode"`
	OAuthConfigPath   string         `json:"oauth_config_path"`
	SessionConfigPath string         `json:"session_config_path"`
	SSHIdentityPath   string         `json:"ssh_identity_path"`
	HTTPProxy         string         `json:"http_proxy"`
	HTTPSProxy        string         `json:"https_proxy"`
	NoProxy           string         `json:"no_proxy"`
	AlertLowBalance   float64        `json:"alert_low_balance"`
	AutoRefreshSec    int            `json:"auto_refresh_sec"`
	Language          string         `json:"language"`
	Telegram          TelegramConfig `json:"telegram"`
	Jasna             JasnaConfig    `json:"jasna"`
}

// DefaultConfig returns sensible defaults aligned with google-colab-cli 0.8.0.
func DefaultConfig() AppConfig {
	return AppConfig{
		AuthMode:        "oauth2",
		AlertLowBalance: 50.0,
		AutoRefreshSec:  30,
		Language:        "zh-CN",
		Telegram: TelegramConfig{
			NotifyDeviceReady:   true,
			NotifyDeviceFail:    true,
			NotifyRunDone:       true,
			NotifyDeviceStop:    true,
			NotifyLowBalance:    true,
			NotifyJasnaDone:     true,
			NotifyJasnaFailed:   true,
			NotifyJasnaUploaded: true,
		},
		Jasna: JasnaConfig{
			ScriptDir:      "/content/jasna-colab",
			JasnaRoot:      "/root/jasna-pipeline",
			DefaultMode:    "run",
			InputSource:    "url",
			DefaultModel:   "ltx-undistilled",
			OutputFormat:   "mp4",
			Codec:          "hevc",
			CQ:             20,
			LTXFast:        false,
			LTXLargeCanvas: false,
			LTXOverlap:     17,
			LTXVAEEncoder:  "auto",
			LTXVAEDecoder:  "auto",
			LTXSeed:        20260923,
			Upscale:        "none",
			UpscaleHeight:  1080,
			AutoUpload:     true,
			UploadMode:     "rclone",
			DriveDest:      "gdrive:Jasna/output",
			DriveMountDir:  "/content/drive/MyDrive/Jasna/output",
			DriveChunkSize: "64M",
			DriveTransfers: 1,
			MaxConcurrent:  3,
		},
	}
}

// Store provides thread-safe persistent access to AppConfig.
type Store struct {
	mu       sync.RWMutex
	path     string
	cfg      AppConfig
	override AppOverrides
}

// AppOverrides allows CLI flags to override persisted config values for the current process.
type AppOverrides struct {
	ColabBin          string
	AuthMode          string
	SessionConfigPath string
}

// NewStore loads or initializes AppConfig at ~/.config/colab-web/config.json (or customPath).
func NewStore(customPath string, overrides AppOverrides) (*Store, error) {
	p := customPath
	if p == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		p = filepath.Join(home, ".config", "colab-web", "config.json")
	}

	s := &Store{
		path:     p,
		cfg:      DefaultConfig(),
		override: overrides,
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	cfg := DefaultConfig()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	var legacy struct {
		Jasna struct {
			LicenseCode string `json:"license_code"`
		} `json:"jasna"`
	}
	_ = json.Unmarshal(data, &legacy)
	normalizeConfig(&cfg)
	s.cfg = cfg
	if strings.TrimSpace(legacy.Jasna.LicenseCode) != "" {
		// Automatically purge any legacy stored license code from disk.
		_ = writeConfigFile(s.path, cfg)
	}
	return nil
}

func normalizeConfig(cfg *AppConfig) {
	if cfg.AuthMode != "adc" && cfg.AuthMode != "oauth2" {
		cfg.AuthMode = "oauth2"
	}
	if cfg.AlertLowBalance < 0 {
		cfg.AlertLowBalance = 0
	}
	if cfg.AutoRefreshSec < 0 {
		cfg.AutoRefreshSec = 0
	}
	if cfg.Language == "" {
		cfg.Language = "zh-CN"
	}
	cfg.ColabBin = strings.TrimSpace(cfg.ColabBin)
	cfg.OAuthConfigPath = strings.TrimSpace(cfg.OAuthConfigPath)
	cfg.SessionConfigPath = strings.TrimSpace(cfg.SessionConfigPath)
	cfg.SSHIdentityPath = strings.TrimSpace(cfg.SSHIdentityPath)
	cfg.HTTPProxy = strings.TrimSpace(cfg.HTTPProxy)
	cfg.HTTPSProxy = strings.TrimSpace(cfg.HTTPSProxy)
	cfg.NoProxy = strings.TrimSpace(cfg.NoProxy)
	cfg.Telegram.BotToken = strings.TrimSpace(cfg.Telegram.BotToken)
	cfg.Telegram.ChatID = strings.TrimSpace(cfg.Telegram.ChatID)
	cfg.Telegram.MessageThreadID = strings.TrimSpace(cfg.Telegram.MessageThreadID)
	cfg.Telegram.APIBaseURL = strings.TrimRight(strings.TrimSpace(cfg.Telegram.APIBaseURL), "/")

	j := &cfg.Jasna
	j.ScriptDir = strings.TrimSpace(j.ScriptDir)
	if j.ScriptDir == "" {
		j.ScriptDir = "/content/jasna-colab"
	}
	j.JasnaRoot = strings.TrimSpace(j.JasnaRoot)
	if j.JasnaRoot == "" {
		j.JasnaRoot = "/root/jasna-pipeline"
	}
	j.ReleaseVersion = strings.TrimSpace(j.ReleaseVersion)
	j.LicenseCode = ""
	j.DefaultMode = strings.ToLower(strings.TrimSpace(j.DefaultMode))
	if j.DefaultMode != "run" && j.DefaultMode != "trial" {
		j.DefaultMode = "run"
	}
	j.InputSource = strings.ToLower(strings.TrimSpace(j.InputSource))
	if j.InputSource != "url" && j.InputSource != "remote" && j.InputSource != "upload" {
		j.InputSource = "url"
	}
	j.DefaultModel = strings.TrimSpace(j.DefaultModel)
	if j.DefaultModel == "" {
		j.DefaultModel = "ltx-undistilled"
	}
	j.OutputFormat = strings.ToLower(strings.TrimSpace(j.OutputFormat))
	if j.OutputFormat != "mp4" && j.OutputFormat != "mkv" {
		j.OutputFormat = "mp4"
	}
	j.Codec = strings.TrimSpace(j.Codec)
	if j.Codec == "" {
		j.Codec = "hevc"
	}
	if j.CQ <= 0 {
		j.CQ = 20
	}
	if j.LTXOverlap == 0 {
		j.LTXOverlap = 17
	}
	if j.LTXVAEEncoder == "" {
		j.LTXVAEEncoder = "auto"
	}
	if j.LTXVAEDecoder == "" {
		j.LTXVAEDecoder = "auto"
	}
	if j.LTXSeed <= 0 {
		j.LTXSeed = 20260923
	}
	if j.Upscale == "" {
		j.Upscale = "none"
	}
	if j.UpscaleHeight == 0 {
		j.UpscaleHeight = 1080
	}
	j.EncoderSettings = strings.TrimSpace(j.EncoderSettings)
	j.UploadMode = strings.TrimSpace(j.UploadMode)
	if j.UploadMode != "rclone" && j.UploadMode != "drive_mount" {
		j.UploadMode = "rclone"
	}
	j.DriveDest = strings.TrimSpace(j.DriveDest)
	if j.DriveDest == "" {
		j.DriveDest = "gdrive:Jasna/output"
	}
	j.DriveMountDir = strings.TrimSpace(j.DriveMountDir)
	if j.DriveMountDir == "" {
		j.DriveMountDir = "/content/drive/MyDrive/Jasna/output"
	}
	j.RcloneConfig = strings.ReplaceAll(strings.TrimSpace(j.RcloneConfig), "\r\n", "\n")
	j.DriveChunkSize = strings.TrimSpace(j.DriveChunkSize)
	if j.DriveChunkSize == "" {
		j.DriveChunkSize = "64M"
	}
	if j.DriveTransfers <= 0 {
		j.DriveTransfers = 1
	}
	if j.MaxConcurrent <= 0 {
		j.MaxConcurrent = 3
	} else if j.MaxConcurrent > 3 {
		j.MaxConcurrent = 3
	}
}

// MaskSecret returns a redacted representation of a sensitive token for UI display.
func MaskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 10 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}

// Sanitized returns a copy of AppConfig with sensitive tokens and secrets stripped for API responses.
func Sanitized(cfg AppConfig) AppConfig {
	cfg.Telegram.BotToken = ""
	cfg.Jasna.LicenseCode = ""
	cfg.Jasna.RcloneConfig = ""
	return cfg
}

// Get returns the effective configuration (persisted config merged with CLI overrides).
func (s *Store) Get() AppConfig {
	s.mu.RLock()
	cfg := s.cfg
	ov := s.override
	s.mu.RUnlock()

	if ov.ColabBin != "" {
		cfg.ColabBin = ov.ColabBin
	}
	if ov.AuthMode != "" {
		cfg.AuthMode = ov.AuthMode
	}
	if ov.SessionConfigPath != "" {
		cfg.SessionConfigPath = ov.SessionConfigPath
	}
	normalizeConfig(&cfg)
	return cfg
}

// GetPersisted returns the stored configuration without process-level CLI overrides.
func (s *Store) GetPersisted() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func writeConfigFile(path string, cfg AppConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return os.WriteFile(path, payload, 0o600)
}

// Update validates, updates, and persists the configuration with 0600 permissions.
func (s *Store) Update(fn func(*AppConfig)) (AppConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := s.cfg
	fn(&next)
	normalizeConfig(&next)

	if err := writeConfigFile(s.path, next); err != nil {
		return AppConfig{}, err
	}
	s.cfg = next
	return s.GetLocked(), nil
}

func (s *Store) GetLocked() AppConfig {
	cfg := s.cfg
	if s.override.ColabBin != "" {
		cfg.ColabBin = s.override.ColabBin
	}
	if s.override.AuthMode != "" {
		cfg.AuthMode = s.override.AuthMode
	}
	if s.override.SessionConfigPath != "" {
		cfg.SessionConfigPath = s.override.SessionConfigPath
	}
	normalizeConfig(&cfg)
	return cfg
}

// ConfigDir returns ~/.config/colab-web (parent directory of config.json).
func (s *Store) ConfigDir() string {
	return filepath.Dir(s.path)
}

// ResolveColabBin locates the colab executable path.
func (s *Store) ResolveColabBin() (string, error) {
	cfg := s.Get()
	if cfg.ColabBin != "" {
		if _, err := os.Stat(cfg.ColabBin); err == nil {
			return cfg.ColabBin, nil
		}
		if lp, err := exec.LookPath(cfg.ColabBin); err == nil {
			return lp, nil
		}
		return "", os.ErrNotExist
	}
	if lp, err := exec.LookPath("colab"); err == nil {
		return lp, nil
	}
	// Fallback common user-local paths on Windows/Linux/macOS.
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, ".local", "bin", "colab.exe"),
		filepath.Join(home, ".local", "bin", "colab"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", exec.ErrNotFound
}

// ResolveColabConfigDir returns the google-colab-cli config directory (~/.config/colab-cli).
func (s *Store) ResolveColabConfigDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", ".config", "colab-cli")
	}
	return filepath.Join(home, ".config", "colab-cli")
}

// ResolveSessionFilePath returns the active sessions.json path (custom --config or default).
func (s *Store) ResolveSessionFilePath() string {
	cfg := s.Get()
	if cfg.SessionConfigPath != "" {
		return ExpandPath(cfg.SessionConfigPath)
	}
	return filepath.Join(s.ResolveColabConfigDir(), "sessions.json")
}

// ExpandPath expands a leading ~/ or ~\ into the user's home directory.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// BuildSubprocessEnv constructs a clean UTF-8 environment with optional proxy overrides.
func (s *Store) BuildSubprocessEnv() []string {
	cfg := s.Get()
	env := os.Environ()
	overrides := map[string]string{
		"PYTHONUTF8":       "1",
		"PYTHONIOENCODING": "utf-8",
		"PYTHONUNBUFFERED": "1",
		"NO_COLOR":         "1",
		"TERM":             "dumb",
	}
	if cfg.HTTPProxy != "" {
		overrides["HTTP_PROXY"] = cfg.HTTPProxy
		overrides["http_proxy"] = cfg.HTTPProxy
	}
	if cfg.HTTPSProxy != "" {
		overrides["HTTPS_PROXY"] = cfg.HTTPSProxy
		overrides["https_proxy"] = cfg.HTTPSProxy
	}
	if cfg.NoProxy != "" {
		overrides["NO_PROXY"] = cfg.NoProxy
		overrides["no_proxy"] = cfg.NoProxy
	}

	out := make([]string, 0, len(env)+len(overrides))
	for _, entry := range env {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if _, replaced := overrides[k]; replaced {
			continue
		}
		out = append(out, entry)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}
