package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var reUploadSuffixExt = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$`)

const (
	DefaultColabRuntimeHoursPro            = 4.0
	DefaultColabRuntimeHoursProPlus        = 24.0
	MinColabRuntimeHours                   = 0.5
	MaxColabRuntimeHours                   = 72.0
	MaxColabRuntimeMinutes                 = int(MaxColabRuntimeHours * 60)
	DefaultTelegramTaskProgressIntervalSec = 15
	MinTelegramTaskProgressIntervalSec     = 5
	MaxTelegramTaskProgressIntervalSec     = 300
	MaxNodeConcurrent                      = 24
)

var reColabDeviceTypeKey = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{0,23}$`)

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
	NotifyExecDone      bool   `json:"notify_exec_done"`
	NotifyInstallDone   bool   `json:"notify_install_done"`
	NotifyDeviceStop    bool   `json:"notify_device_stop"`
	NotifyLowBalance    bool   `json:"notify_low_balance"`
	NotifyRuntimeAlert  bool   `json:"notify_runtime_alert"`
	NotifyJasnaDone         bool   `json:"notify_jasna_done"`
	NotifyJasnaFailed       bool   `json:"notify_jasna_failed"`
	NotifyJasnaUploaded     bool   `json:"notify_jasna_uploaded"`
	NotifyTaskProgress      bool   `json:"notify_task_progress"`
	TaskProgressIntervalSec int    `json:"task_progress_interval_sec"`
}

// JasnaTaskPreset stores a user-named reusable preset for Jasna LTX video tasks (excluding one-off VM input/output file paths).
type JasnaTaskPreset struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Mode            string `json:"mode"`
	InputSource     string `json:"input_source"`
	InputDir        string `json:"input_dir,omitempty"`
	OutputDir       string `json:"output_dir,omitempty"`
	Model           string `json:"model"`
	OutputFormat    string `json:"output_format"`
	Codec           string `json:"codec"`
	CQ              int    `json:"cq"`
	LTXFast         bool   `json:"ltx_fast"`
	LTXLargeCanvas  bool   `json:"ltx_large_canvas"`
	LTXOverlap      int    `json:"ltx_overlap"`
	LTXVAEEncoder   string `json:"ltx_vae_encoder"`
	LTXVAEDecoder   string `json:"ltx_vae_decoder"`
	Upscale         string `json:"upscale"`
	UpscaleHeight   int    `json:"upscale_height"`
	EncoderSettings string `json:"encoder_settings"`
	AutoUpload      bool   `json:"auto_upload"`
	UploadMode      string `json:"upload_mode"`
	LocalCopyDir    string `json:"local_copy_dir,omitempty"`
	UploadSuffix    string `json:"upload_suffix"`
	DriveDest       string `json:"drive_dest"`
	GPUIndex        string `json:"gpu_index,omitempty"`
}

// JasnaConfig stores default deployment, license, inference, and Google Drive upload settings for Jasna LTX.
type JasnaConfig struct {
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
	AutoUpload          bool              `json:"auto_upload"`
	UploadMode          string            `json:"upload_mode"`
	LocalCopyDir        string            `json:"local_copy_dir,omitempty"`
	WorkDir             string            `json:"work_dir,omitempty"`
	OutputDir           string            `json:"output_dir,omitempty"`
	UploadSuffix        string            `json:"upload_suffix"`
	DriveDest           string            `json:"drive_dest"`
	DriveMountDir       string            `json:"drive_mount_dir"`
	RcloneConfig        string            `json:"-"`
	DriveChunkSize      string            `json:"drive_chunk_size"`
	DriveTransfers      int               `json:"drive_transfers"`
	MaxConcurrent       int               `json:"max_concurrent"`
	DownloadDir         string            `json:"download_dir"`
	DownloadConcurrency int               `json:"download_concurrency"`
	GPUIndex            string            `json:"gpu_index,omitempty"`
	AutoUpgradeWorker   bool              `json:"auto_upgrade_worker"`
	DefaultDispatchMode string            `json:"default_dispatch_mode,omitempty"`
	DefaultSplitMode    string            `json:"default_split_mode,omitempty"`
	CleanupStagedInput  *bool             `json:"cleanup_staged_input,omitempty"`
	TaskPresets         []JasnaTaskPreset `json:"task_presets,omitempty"`
}

// AppConfig stores user-configurable runtime settings for Jasna Studio / colab-web.
type AppConfig struct {
	ColabEnabled              *bool            `json:"colab_enabled,omitempty"`
	ColabBin                  string           `json:"colab_bin"`
	AuthMode                  string           `json:"auth_mode"`
	OAuthConfigPath           string           `json:"oauth_config_path"`
	SessionConfigPath         string           `json:"session_config_path"`
	SSHIdentityPath           string           `json:"ssh_identity_path"`
	HTTPProxy                 string           `json:"http_proxy"`
	HTTPSProxy                string           `json:"https_proxy"`
	NoProxy                   string           `json:"no_proxy"`
	AlertLowBalance           float64          `json:"alert_low_balance"`
	RuntimeAlertIntervalHours int              `json:"runtime_alert_interval_hours"`
	ColabRuntimeHoursPro                    float64         `json:"colab_runtime_hours_pro"`
	ColabRuntimeHoursProPlus                float64         `json:"colab_runtime_hours_pro_plus"`
	ColabDispatchMinRemainingMinutesPro     map[string]int  `json:"colab_dispatch_min_remaining_minutes_pro,omitempty"`
	ColabDispatchMinRemainingMinutesProPlus map[string]int  `json:"colab_dispatch_min_remaining_minutes_pro_plus,omitempty"`
	ColabAutoReleaseIdleDevicesPro          map[string]bool `json:"colab_auto_release_idle_devices_pro,omitempty"`
	ColabAutoReleaseIdleDevicesProPlus      map[string]bool `json:"colab_auto_release_idle_devices_pro_plus,omitempty"`
	ColabBlockStopWhenJasnaRunning          bool            `json:"colab_block_stop_when_jasna_running"`
	AutoRefreshSec                          int             `json:"auto_refresh_sec"`
	Language                  string           `json:"language"`
	DefaultAccountID          string                           `json:"default_account_id,omitempty"`
	Accounts                  []AccountProfile                 `json:"accounts,omitempty"`
	ColabSessionOverrides     map[string]*AccountJasnaOverride `json:"colab_session_overrides,omitempty"`
	LocalNode                 LocalNodeConfig                  `json:"local_node"`
	SSHNodes                  []SSHNodeConfig  `json:"ssh_nodes,omitempty"`
	Telegram                  TelegramConfig   `json:"telegram"`
	Jasna                     JasnaConfig      `json:"jasna"`
}

// DefaultConfig returns sensible defaults aligned with multi-node Jasna Studio and google-colab-cli 0.8.0.
func DefaultConfig() AppConfig {
	return AppConfig{
		AuthMode:                  "oauth2",
		AlertLowBalance:           50.0,
		RuntimeAlertIntervalHours: 6,
		ColabRuntimeHoursPro:     DefaultColabRuntimeHoursPro,
		ColabRuntimeHoursProPlus: DefaultColabRuntimeHoursProPlus,
		AutoRefreshSec:           30,
		Language:                  "zh-CN",
		DefaultAccountID:          DefaultSystemAccountID,
		Accounts:                  []AccountProfile{defaultSystemAccount()},
		LocalNode:                 defaultLocalNodeConfig(),
		Telegram: TelegramConfig{
			NotifyDeviceReady:   true,
			NotifyDeviceFail:    true,
			NotifyDeviceStop:    true,
			NotifyLowBalance:    true,
			NotifyRuntimeAlert:  true,
			NotifyJasnaDone:         true,
			NotifyJasnaFailed:       true,
			NotifyJasnaUploaded:     true,
			NotifyTaskProgress:      true,
			TaskProgressIntervalSec: DefaultTelegramTaskProgressIntervalSec,
		},
		Jasna: JasnaConfig{
			JasnaRoot:           DefaultJasnaRoot,
			DefaultMode:         "run",
			InputSource:         "remote",
			DefaultModel:        "ltx-undistilled",
			OutputFormat:        "mp4",
			Codec:               "hevc",
			CQ:                  20,
			LTXFast:             false,
			LTXLargeCanvas:      false,
			LTXOverlap:          17,
			LTXVAEEncoder:       "auto",
			LTXVAEDecoder:       "auto",
			LTXSeed:             20260923,
			Upscale:             "none",
			UpscaleHeight:       1080,
			AutoUpload:          true,
			UploadMode:          "rclone",
			LocalCopyDir:        DefaultArchiveSubdir,
			UploadSuffix:        ".bin",
			DriveDest:           "gdrive:Jasna/output",
			DriveMountDir:       "/content/drive/MyDrive/Jasna/output",
			DriveChunkSize:      "64M",
			DriveTransfers:      1,
			MaxConcurrent:       3,
			DownloadDir:         DefaultDownloadSubdir,
			OutputDir:           DefaultOutputSubdir,
			DownloadConcurrency: 2,
			AutoUpgradeWorker:   true,
			DefaultDispatchMode: "auto",
			DefaultSplitMode:    "split",
			CleanupStagedInput:  boolPtr(true),
		},
	}
}

// Store provides thread-safe persistent access to AppConfig.
type Store struct {
	mu       sync.RWMutex
	path     string
	cfg      AppConfig
	override AppOverrides

	bridgeMu       sync.Mutex
	socksBridges   map[string]*socksHTTPBridge
	httpTransports map[string]*http.Transport
	bridgeClosed   bool
}

// AppOverrides allows CLI flags to override persisted config values for the current process.
type AppOverrides struct {
	ColabBin          string
	AuthMode          string
	SessionConfigPath string
}

// NewStore loads or initializes AppConfig at <project-or-binary>/data/config.json (or customPath).
func NewStore(customPath string, overrides AppOverrides) (*Store, error) {
	p := customPath
	if p == "" {
		dataDir, err := DefaultDataDir()
		if err != nil {
			return nil, err
		}
		p = filepath.Join(dataDir, "config.json")
	}

	s := &Store{
		path:           p,
		cfg:            DefaultConfig(),
		override:       overrides,
		socksBridges:   make(map[string]*socksHTTPBridge),
		httpTransports: make(map[string]*http.Transport),
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func isGoTempExecutable(exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return true
	}
	norm := filepath.ToSlash(strings.ToLower(filepath.Clean(exePath)))
	base := path.Base(norm)
	if strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe") {
		return true
	}
	if strings.Contains(norm, "/go-build") {
		return true
	}
	if tmpDir := strings.TrimSpace(os.TempDir()); tmpDir != "" {
		tmpNorm := strings.TrimRight(filepath.ToSlash(strings.ToLower(filepath.Clean(tmpDir))), "/")
		if tmpNorm != "" && strings.HasPrefix(norm, tmpNorm+"/") {
			return true
		}
	}
	return false
}

// DefaultDataDir returns the local persistent storage directory for Jasna Studio:
// JASNA_STUDIO_DATA_DIR env if set, <binary-dir>/data for compiled binaries, or <project-root>/data for go run/test.
func DefaultDataDir() (string, error) {
	if envDir := strings.TrimSpace(os.Getenv("JASNA_STUDIO_DATA_DIR")); envDir != "" {
		return filepath.Abs(ExpandPath(envDir))
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		if resolved, rErr := filepath.EvalSymlinks(exe); rErr == nil && strings.TrimSpace(resolved) != "" {
			exe = resolved
		}
		if !isGoTempExecutable(exe) {
			return filepath.Abs(filepath.Join(filepath.Dir(exe), "data"))
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root := wd
	dir := wd
	for {
		if st, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil && !st.IsDir() {
			root = dir
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return filepath.Abs(filepath.Join(root, "data"))
}

// rebaseLegacyManagedPath rewrites historical ~/.config/colab-web/... paths inside manually copied config.json
// onto targetDataDir without reading or migrating the legacy directory.
func rebaseLegacyManagedPath(rawPath, targetDataDir string) string {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || strings.TrimSpace(targetDataDir) == "" {
		return rawPath
	}
	norm := strings.ReplaceAll(trimmed, `\`, "/")
	low := strings.ToLower(norm)
	const marker = "/.config/colab-web/"
	idx := strings.Index(low, marker)
	if idx < 0 {
		return rawPath
	}
	rawRel := strings.TrimLeft(norm[idx+len(marker):], "/")
	cleaned := path.Clean(rawRel)
	if cleaned == "" || cleaned == "." {
		return filepath.Clean(targetDataDir)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return rawPath
	}
	return filepath.Join(targetDataDir, filepath.FromSlash(cleaned))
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
			LicenseCode  string `json:"license_code"`
			RcloneConfig string `json:"rclone_config"`
		} `json:"jasna"`
		Accounts []struct {
			JasnaOverride *struct {
				RcloneConfig string `json:"rclone_config"`
			} `json:"jasna_override"`
		} `json:"accounts"`
		LocalNode struct {
			JasnaOverride *struct {
				RcloneConfig string `json:"rclone_config"`
			} `json:"jasna_override"`
		} `json:"local_node"`
		SSHNodes []struct {
			JasnaOverride *struct {
				RcloneConfig string `json:"rclone_config"`
			} `json:"jasna_override"`
		} `json:"ssh_nodes"`
		ColabSessionOverrides map[string]*struct {
			RcloneConfig string `json:"rclone_config"`
		} `json:"colab_session_overrides"`
	}
	_ = json.Unmarshal(data, &legacy)
	normalizeConfig(&cfg)
	dataDir := s.ConfigDir()
	cfg.SSHIdentityPath = rebaseLegacyManagedPath(cfg.SSHIdentityPath, dataDir)
	for i := range cfg.Accounts {
		cfg.Accounts[i].CredentialsPath = rebaseLegacyManagedPath(cfg.Accounts[i].CredentialsPath, dataDir)
		cfg.Accounts[i].SessionConfigPath = rebaseLegacyManagedPath(cfg.Accounts[i].SessionConfigPath, dataDir)
	}
	for i := range cfg.SSHNodes {
		cfg.SSHNodes[i].KeyPath = rebaseLegacyManagedPath(cfg.SSHNodes[i].KeyPath, dataDir)
	}
	s.cfg = cfg
	hasLegacySecrets := strings.TrimSpace(legacy.Jasna.LicenseCode) != "" ||
		strings.TrimSpace(legacy.Jasna.RcloneConfig) != "" ||
		(legacy.LocalNode.JasnaOverride != nil && strings.TrimSpace(legacy.LocalNode.JasnaOverride.RcloneConfig) != "")
	if !hasLegacySecrets {
		for _, a := range legacy.Accounts {
			if a.JasnaOverride != nil {
				hasLegacySecrets = true
				break
			}
		}
	}
	if !hasLegacySecrets {
		for _, n := range legacy.SSHNodes {
			if n.JasnaOverride != nil && strings.TrimSpace(n.JasnaOverride.RcloneConfig) != "" {
				hasLegacySecrets = true
				break
			}
		}
	}
	if !hasLegacySecrets {
		for _, ov := range legacy.ColabSessionOverrides {
			if ov != nil && strings.TrimSpace(ov.RcloneConfig) != "" {
				hasLegacySecrets = true
				break
			}
		}
	}
	if hasLegacySecrets {
		// Automatically purge any legacy stored license_code / rclone_config secrets from disk.
		_ = writeConfigFile(s.path, cfg)
	}
	return nil
}

// ValidateProxyURL checks that an optional proxy URL uses a supported scheme, host, and valid port.
func ValidateProxyURL(raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return errors.New("代理地址格式无效，请勿包含空格或换行")
	}
	u, err := url.Parse(s)
	if err != nil {
		return errors.New("代理地址格式无效，请检查类型、主机与端口")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" && scheme != "socks5" && scheme != "socks5h" {
		return errors.New("代理类型仅支持 http、https、socks5 或 socks5h（例如 http://127.0.0.1:7890）")
	}
	if u.Host == "" || u.Hostname() == "" {
		return errors.New("代理地址缺少服务器 IP 或域名")
	}
	if portStr := u.Port(); portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return errors.New("代理端口必须为 1-65535 之间的整数")
		}
	}
	if u.Path != "" && u.Path != "/" {
		return errors.New("代理地址不应包含路径，请仅填写主机与端口")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("代理地址不应包含查询参数或锚点")
	}
	return nil
}

// NormalizeUploadSuffix validates and normalizes a pre-upload file suffix.
// Empty string means keep the original output file suffix without renaming.
func NormalizeUploadSuffix(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	ext := strings.TrimPrefix(s, ".")
	if ext == "" || strings.Contains(ext, "..") || strings.HasSuffix(ext, ".") || !reUploadSuffixExt.MatchString(ext) {
		return "", errors.New("上传后缀格式无效，支持字母、数字、点、下划线和连字符（1-32位，如 .bin / .dat），留空表示不修改后缀")
	}
	return "." + ext, nil
}

// NormalizeGPUIndex validates and normalizes an optional single CUDA GPU index.
// Empty or "auto" normalizes to "" (automatic selection).
func NormalizeGPUIndex(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "auto") {
		return "", nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return "", errors.New("GPU 索引必须留空/auto 或填写单个非负整数（如 0、1）")
	}
	return strconv.Itoa(n), nil
}

func cleanPresetRemoteDir(raw string, allowRoot bool) string {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.HasPrefix(s, "/") || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	cleaned := path.Clean(s)
	if !allowRoot && cleaned == "/" {
		return ""
	}
	return cleaned
}

func normalizeUploadMode(raw string, allowEmpty bool) string {
	m := strings.ToLower(strings.TrimSpace(raw))
	switch m {
	case "none", "local_dir", "rclone", "drive_mount":
		return m
	case "":
		if allowEmpty {
			return ""
		}
		return "rclone"
	default:
		if allowEmpty {
			return ""
		}
		return "rclone"
	}
}

// NormalizeColabRuntimeHours validates and normalizes a Colab session runtime cap in hours.
// Non-positive or non-finite values fall back to the provided default; valid values are clamped to [0.5, 72] and rounded to 2 decimal places.
func NormalizeColabRuntimeHours(v, fallback float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return fallback
	}
	if v < MinColabRuntimeHours {
		v = MinColabRuntimeHours
	} else if v > MaxColabRuntimeHours {
		v = MaxColabRuntimeHours
	}
	return math.Round(v*100) / 100
}

func matchKnownColabDeviceType(s string) string {
	switch s {
	case "G4", "PRO6000", "PRO_6000", "RTX_PRO_6000", "BLACKWELL":
		return "G4"
	case "H100":
		return "H100"
	case "A100":
		return "A100"
	case "L4":
		return "L4"
	case "T4":
		return "T4"
	case "V100":
		return "V100"
	case "V6E1", "V6E-1", "V6E":
		return "V6E1"
	case "V5E1", "V5E-1", "V5E":
		return "V5E1"
	case "CPU", "NONE":
		return "CPU"
	}
	switch {
	case strings.Contains(s, "PRO 6000") || strings.Contains(s, "BLACKWELL"):
		return "G4"
	case strings.Contains(s, "H100"):
		return "H100"
	case strings.Contains(s, "A100"):
		return "A100"
	case strings.Contains(s, "L4"):
		return "L4"
	case strings.Contains(s, "T4"):
		return "T4"
	case strings.Contains(s, "V100"):
		return "V100"
	case strings.Contains(s, "V6E"):
		return "V6E1"
	case strings.Contains(s, "V5E"):
		return "V5E1"
	}
	return ""
}

// NormalizeColabDeviceTypeKey normalizes user-configured or API accelerator strings into canonical uppercase device keys.
func NormalizeColabDeviceTypeKey(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if known := matchKnownColabDeviceType(s); known != "" {
		return known
	}
	if reColabDeviceTypeKey.MatchString(s) {
		return s
	}
	return ""
}

// ResolveColabDeviceType determines the canonical Colab device type key (such as G4, L4, T4, A100, H100, V100) from session and GPU telemetry metadata.
func ResolveColabDeviceType(accelerator, hardware, variant string, gpuNames ...string) string {
	for _, raw := range append([]string{accelerator, hardware}, append(gpuNames, variant)...) {
		s := strings.ToUpper(strings.TrimSpace(raw))
		if s == "" {
			continue
		}
		if known := matchKnownColabDeviceType(s); known != "" && known != "CPU" {
			return known
		}
	}
	if acc := NormalizeColabDeviceTypeKey(accelerator); acc != "" && acc != "GPU" && acc != "TPU" && acc != "DEFAULT" && acc != "STANDARD" && acc != "HIGHMEM" {
		return acc
	}
	for _, raw := range []string{accelerator, hardware, variant} {
		if known := matchKnownColabDeviceType(strings.ToUpper(strings.TrimSpace(raw))); known != "" {
			return known
		}
	}
	if len(gpuNames) > 0 {
		return "GPU"
	}
	return "CPU"
}

// Colab subscription policy tier keys used for dispatch minimum remaining & idle auto-release rules.
const (
	ColabTierPro     = "pro"
	ColabTierProPlus = "pro_plus"
)

// ResolveColabPolicyTier maps a Colab account subscription tier string to the canonical policy bucket ("pro_plus" for Ultra/Pro+, "pro" for Pro/Pay-As-You-Go/Free/unknown).
func ResolveColabPolicyTier(subscriptionTier string) string {
	switch strings.ToLower(strings.TrimSpace(subscriptionTier)) {
	case ColabTierProPlus, "pro+", "proplus", "ultra", "google_ai_ultra":
		return ColabTierProPlus
	default:
		return ColabTierPro
	}
}

// ColabDispatchMinRemainingMinutesForTierDevice returns the configured dispatch min remaining minutes for subscriptionTier and deviceType (0 if unrestricted).
func (c AppConfig) ColabDispatchMinRemainingMinutesForTierDevice(subscriptionTier, deviceType string) int {
	key := NormalizeColabDeviceTypeKey(deviceType)
	if key == "" {
		return 0
	}
	var src map[string]int
	if ResolveColabPolicyTier(subscriptionTier) == ColabTierProPlus {
		src = c.ColabDispatchMinRemainingMinutesProPlus
	} else {
		src = c.ColabDispatchMinRemainingMinutesPro
	}
	mins := src[key]
	if mins <= 0 {
		return 0
	}
	return mins
}

// ColabAutoReleaseThresholdMinutesForTierDevice returns the idle auto-release threshold in minutes and enabled status for subscriptionTier and deviceType.
func (c AppConfig) ColabAutoReleaseThresholdMinutesForTierDevice(subscriptionTier, deviceType string) (int, bool) {
	key := NormalizeColabDeviceTypeKey(deviceType)
	if key == "" {
		return 0, false
	}
	var toggles map[string]bool
	var limits map[string]int
	if ResolveColabPolicyTier(subscriptionTier) == ColabTierProPlus {
		toggles = c.ColabAutoReleaseIdleDevicesProPlus
		limits = c.ColabDispatchMinRemainingMinutesProPlus
	} else {
		toggles = c.ColabAutoReleaseIdleDevicesPro
		limits = c.ColabDispatchMinRemainingMinutesPro
	}
	if !toggles[key] {
		return 0, false
	}
	mins := limits[key]
	if mins <= 0 {
		return 0, false
	}
	return mins, true
}

// HasAnyColabAutoReleaseIdleEnabled reports whether either policy tier has at least one device type with idle auto-release enabled and a positive threshold.
func (c AppConfig) HasAnyColabAutoReleaseIdleEnabled() bool {
	hasEnabled := func(toggles map[string]bool, limits map[string]int) bool {
		for rawKey, enabled := range toggles {
			if !enabled {
				continue
			}
			key := NormalizeColabDeviceTypeKey(rawKey)
			if key == "" {
				continue
			}
			if limits[key] > 0 {
				return true
			}
		}
		return false
	}
	return hasEnabled(c.ColabAutoReleaseIdleDevicesPro, c.ColabDispatchMinRemainingMinutesPro) ||
		hasEnabled(c.ColabAutoReleaseIdleDevicesProPlus, c.ColabDispatchMinRemainingMinutesProPlus)
}

func cloneIntMap(src map[string]int) map[string]int {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]int, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// NormalizeColabDispatchMinRemainingMinutes sanitizes per-device-type minimum remaining minute thresholds.
// Non-positive entries are removed; positive entries are clamped to MaxColabRuntimeMinutes.
func NormalizeColabDispatchMinRemainingMinutes(raw map[string]int) map[string]int {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]int, len(raw))
	for rawKey, v := range raw {
		key := NormalizeColabDeviceTypeKey(rawKey)
		if key == "" || v <= 0 {
			continue
		}
		if v > MaxColabRuntimeMinutes {
			v = MaxColabRuntimeMinutes
		}
		if prev, ok := out[key]; !ok || v > prev {
			out[key] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ValidateColabDispatchMinRemainingMinutes validates user-submitted per-device-type dispatch thresholds (in minutes).
func ValidateColabDispatchMinRemainingMinutes(raw map[string]int) (map[string]int, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]int, len(raw))
	for rawKey, v := range raw {
		key := NormalizeColabDeviceTypeKey(rawKey)
		if key == "" {
			return nil, fmt.Errorf("无效的 Colab 设备类型 %q", rawKey)
		}
		if v < 0 || v > MaxColabRuntimeMinutes {
			return nil, fmt.Errorf("%s 停止派发剩余时长必须在 0 到 %d 分钟（%.0f 小时）之间", key, MaxColabRuntimeMinutes, MaxColabRuntimeHours)
		}
		if v == 0 {
			continue
		}
		if prev, ok := out[key]; !ok || v > prev {
			out[key] = v
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// FormatColabDurationMinutesCN formats a minute count into a concise Chinese duration label.
func FormatColabDurationMinutesCN(minutes int) string {
	if minutes <= 0 {
		return "0 分钟"
	}
	if minutes < 60 {
		return fmt.Sprintf("%d 分钟", minutes)
	}
	h := minutes / 60
	m := minutes % 60
	if m == 0 {
		return fmt.Sprintf("%d 小时", h)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", h, m)
}

// NormalizeColabAutoReleaseIdleDevices sanitizes per-device-type auto-release toggles, preserving enabled canonical device types.
func NormalizeColabAutoReleaseIdleDevices(raw map[string]bool) map[string]bool {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]bool, len(raw))
	for rawKey, enabled := range raw {
		if !enabled {
			continue
		}
		key := NormalizeColabDeviceTypeKey(rawKey)
		if key == "" {
			continue
		}
		out[key] = true
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ValidateColabAutoReleaseIdleDevices validates user-submitted per-device-type idle auto-release toggles.
func ValidateColabAutoReleaseIdleDevices(raw map[string]bool) (map[string]bool, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make(map[string]bool, len(raw))
	for rawKey, enabled := range raw {
		key := NormalizeColabDeviceTypeKey(rawKey)
		if key == "" {
			return nil, fmt.Errorf("无效的 Colab 设备类型 %q", rawKey)
		}
		if !enabled {
			continue
		}
		out[key] = true
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func normalizeConfig(cfg *AppConfig) {
	if cfg.AuthMode != "adc" && cfg.AuthMode != "oauth2" {
		cfg.AuthMode = "oauth2"
	}
	if cfg.AlertLowBalance < 0 {
		cfg.AlertLowBalance = 0
	}
	if cfg.RuntimeAlertIntervalHours < 0 {
		cfg.RuntimeAlertIntervalHours = 0
	} else if cfg.RuntimeAlertIntervalHours > 24 {
		cfg.RuntimeAlertIntervalHours = 24
	}
	cfg.ColabRuntimeHoursPro = NormalizeColabRuntimeHours(cfg.ColabRuntimeHoursPro, DefaultColabRuntimeHoursPro)
	cfg.ColabRuntimeHoursProPlus = NormalizeColabRuntimeHours(cfg.ColabRuntimeHoursProPlus, DefaultColabRuntimeHoursProPlus)
	cfg.ColabDispatchMinRemainingMinutesPro = NormalizeColabDispatchMinRemainingMinutes(cfg.ColabDispatchMinRemainingMinutesPro)
	cfg.ColabDispatchMinRemainingMinutesProPlus = NormalizeColabDispatchMinRemainingMinutes(cfg.ColabDispatchMinRemainingMinutesProPlus)
	cfg.ColabAutoReleaseIdleDevicesPro = NormalizeColabAutoReleaseIdleDevices(cfg.ColabAutoReleaseIdleDevicesPro)
	cfg.ColabAutoReleaseIdleDevicesProPlus = NormalizeColabAutoReleaseIdleDevices(cfg.ColabAutoReleaseIdleDevicesProPlus)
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
	if cfg.Telegram.TaskProgressIntervalSec <= 0 {
		cfg.Telegram.TaskProgressIntervalSec = DefaultTelegramTaskProgressIntervalSec
	} else if cfg.Telegram.TaskProgressIntervalSec < MinTelegramTaskProgressIntervalSec {
		cfg.Telegram.TaskProgressIntervalSec = MinTelegramTaskProgressIntervalSec
	} else if cfg.Telegram.TaskProgressIntervalSec > MaxTelegramTaskProgressIntervalSec {
		cfg.Telegram.TaskProgressIntervalSec = MaxTelegramTaskProgressIntervalSec
	}

	j := &cfg.Jasna
	j.JasnaRoot = cleanOptionalUnixDir(j.JasnaRoot)
	if j.JasnaRoot == "" {
		j.JasnaRoot = DefaultJasnaRoot
	}
	j.ReleaseVersion = strings.TrimSpace(j.ReleaseVersion)
	j.LicenseCode = ""
	j.DefaultMode = strings.ToLower(strings.TrimSpace(j.DefaultMode))
	if j.DefaultMode != "run" && j.DefaultMode != "trial" {
		j.DefaultMode = "run"
	}
	j.InputSource = strings.ToLower(strings.TrimSpace(j.InputSource))
	if j.InputSource != "remote" && j.InputSource != "batch" && j.InputSource != "dir" {
		j.InputSource = "remote"
	}
	j.WorkDir = cleanOptionalUnixDir(j.WorkDir)
	j.OutputDir = CleanOptionalSubdirOrUnixDir(j.OutputDir)
	if j.OutputDir == "" || isLegacyDefaultOutputDir(j.OutputDir) {
		j.OutputDir = DefaultOutputSubdir
	}
	j.DownloadDir = CleanOptionalSubdirOrUnixDir(j.DownloadDir)
	if j.DownloadDir == "" || isLegacyDefaultDownloadDir(j.DownloadDir) {
		j.DownloadDir = DefaultDownloadSubdir
	}
	if j.DownloadConcurrency <= 0 {
		j.DownloadConcurrency = 2
	} else if j.DownloadConcurrency > 4 {
		j.DownloadConcurrency = 4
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
	j.UploadMode = normalizeUploadMode(j.UploadMode, false)
	j.LocalCopyDir = CleanOptionalSubdirOrUnixDir(j.LocalCopyDir)
	if j.LocalCopyDir == "" || isLegacyDefaultArchiveDir(j.LocalCopyDir) {
		j.LocalCopyDir = DefaultArchiveSubdir
	}
	if normGPU, err := NormalizeGPUIndex(j.GPUIndex); err == nil {
		j.GPUIndex = normGPU
	} else {
		j.GPUIndex = ""
	}
	if norm, err := NormalizeUploadSuffix(j.UploadSuffix); err == nil {
		j.UploadSuffix = norm
	} else {
		j.UploadSuffix = ".bin"
	}
	j.DriveDest = strings.TrimSpace(j.DriveDest)
	if j.DriveDest == "" {
		j.DriveDest = "gdrive:Jasna/output"
	}
	j.DriveMountDir = strings.TrimSpace(j.DriveMountDir)
	if j.DriveMountDir == "" {
		j.DriveMountDir = "/content/drive/MyDrive/Jasna/output"
	}
	j.RcloneConfig = ""
	j.DriveChunkSize = strings.TrimSpace(j.DriveChunkSize)
	if j.DriveChunkSize == "" {
		j.DriveChunkSize = "64M"
	}
	if j.DriveTransfers <= 0 {
		j.DriveTransfers = 1
	}
	if j.MaxConcurrent <= 0 {
		j.MaxConcurrent = 3
	} else if j.MaxConcurrent > MaxNodeConcurrent {
		j.MaxConcurrent = MaxNodeConcurrent
	}
	j.DefaultDispatchMode = strings.ToLower(strings.TrimSpace(j.DefaultDispatchMode))
	switch j.DefaultDispatchMode {
	case "auto", "pool", "pinned":
	default:
		j.DefaultDispatchMode = "auto"
	}
	j.DefaultSplitMode = strings.ToLower(strings.TrimSpace(j.DefaultSplitMode))
	switch j.DefaultSplitMode {
	case "split", "single_batch":
	default:
		j.DefaultSplitMode = "split"
	}
	if j.CleanupStagedInput == nil {
		j.CleanupStagedInput = boolPtr(true)
	}
	if len(j.TaskPresets) > 0 {
		cleaned := make([]JasnaTaskPreset, 0, len(j.TaskPresets))
		seenIDs := make(map[string]struct{}, len(j.TaskPresets))
		for _, raw := range j.TaskPresets {
			raw.Name = strings.TrimSpace(raw.Name)
			if raw.Name == "" {
				continue
			}
			raw.ID = strings.TrimSpace(raw.ID)
			if raw.ID == "" {
				raw.ID = fmt.Sprintf("preset_%d", len(cleaned)+1)
			}
			if _, dup := seenIDs[raw.ID]; dup {
				raw.ID = fmt.Sprintf("preset_%d", len(cleaned)+1)
			}
			for _, exists := seenIDs[raw.ID]; exists; _, exists = seenIDs[raw.ID] {
				raw.ID += "_x"
			}
			seenIDs[raw.ID] = struct{}{}

			raw.Mode = strings.ToLower(strings.TrimSpace(raw.Mode))
			if raw.Mode != "run" && raw.Mode != "trial" {
				raw.Mode = "run"
			}
			raw.InputSource = strings.ToLower(strings.TrimSpace(raw.InputSource))
			if raw.InputSource != "remote" && raw.InputSource != "batch" && raw.InputSource != "dir" {
				raw.InputSource = "remote"
			}
			raw.InputDir = cleanPresetRemoteDir(raw.InputDir, false)
			raw.OutputDir = cleanPresetRemoteDir(raw.OutputDir, false)
			if raw.InputSource == "dir" && raw.InputDir != "" && raw.OutputDir == raw.InputDir {
				raw.OutputDir = ""
			}
			raw.Model = strings.TrimSpace(raw.Model)
			switch raw.Model {
			case "ltx", "ltx-basic", "ltx-4step", "ltx-8step", "ltx-undistilled", "basicvsrpp":
			default:
				raw.Model = "ltx-undistilled"
			}
			if raw.Mode == "trial" && !strings.HasPrefix(raw.Model, "ltx") {
				raw.Model = "ltx-undistilled"
			}
			raw.OutputFormat = strings.ToLower(strings.TrimSpace(raw.OutputFormat))
			if raw.OutputFormat != "mp4" && raw.OutputFormat != "mkv" {
				raw.OutputFormat = "mp4"
			}
			raw.Codec = strings.ToLower(strings.TrimSpace(raw.Codec))
			if raw.Codec != "hevc" && raw.Codec != "h264" && raw.Codec != "av1" {
				raw.Codec = "hevc"
			}
			maxCQ := 51
			if raw.Codec == "av1" {
				maxCQ = 63
			}
			if raw.CQ <= 0 {
				raw.CQ = 20
			} else if raw.CQ > maxCQ {
				raw.CQ = maxCQ
			}
			switch raw.LTXOverlap {
			case 17, 25, 33, 41, 49:
			default:
				raw.LTXOverlap = 17
			}
			raw.LTXVAEEncoder = strings.ToLower(strings.TrimSpace(raw.LTXVAEEncoder))
			switch raw.LTXVAEEncoder {
			case "auto", "full", "half", "max":
			default:
				raw.LTXVAEEncoder = "auto"
			}
			raw.LTXVAEDecoder = strings.ToLower(strings.TrimSpace(raw.LTXVAEDecoder))
			switch raw.LTXVAEDecoder {
			case "auto", "full", "half", "max":
			default:
				raw.LTXVAEDecoder = "auto"
			}
			raw.Upscale = strings.ToLower(strings.TrimSpace(raw.Upscale))
			switch raw.Upscale {
			case "none", "span", "realplksr", "rtx-super-res":
			default:
				raw.Upscale = "none"
			}
			switch raw.UpscaleHeight {
			case 1080, 1440, 2160:
			default:
				raw.UpscaleHeight = 1080
			}
			raw.EncoderSettings = strings.TrimSpace(raw.EncoderSettings)
			raw.UploadMode = normalizeUploadMode(raw.UploadMode, false)
			raw.LocalCopyDir = strings.TrimSpace(raw.LocalCopyDir)
			if normGPU, err := NormalizeGPUIndex(raw.GPUIndex); err == nil {
				raw.GPUIndex = normGPU
			} else {
				raw.GPUIndex = ""
			}
			if norm, err := NormalizeUploadSuffix(raw.UploadSuffix); err == nil {
				raw.UploadSuffix = norm
			} else {
				raw.UploadSuffix = ""
			}
			raw.DriveDest = strings.TrimSpace(raw.DriveDest)
			cleaned = append(cleaned, raw)
			if len(cleaned) >= 30 {
				break
			}
		}
		j.TaskPresets = cleaned
	}

	normalizeAccountsConfig(cfg)
	normalizeColabSessionOverrides(cfg)
	normalizeSSHNodesConfig(cfg)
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
	if cfg.Jasna.TaskPresets != nil {
		presets := make([]JasnaTaskPreset, len(cfg.Jasna.TaskPresets))
		copy(presets, cfg.Jasna.TaskPresets)
		cfg.Jasna.TaskPresets = presets
	}
	cfg.ColabDispatchMinRemainingMinutesPro = cloneIntMap(cfg.ColabDispatchMinRemainingMinutesPro)
	cfg.ColabDispatchMinRemainingMinutesProPlus = cloneIntMap(cfg.ColabDispatchMinRemainingMinutesProPlus)
	cfg.ColabAutoReleaseIdleDevicesPro = cloneBoolMap(cfg.ColabAutoReleaseIdleDevicesPro)
	cfg.ColabAutoReleaseIdleDevicesProPlus = cloneBoolMap(cfg.ColabAutoReleaseIdleDevicesProPlus)
	if cfg.Accounts != nil {
		accs := cloneAccounts(cfg.Accounts)
		for i := range accs {
			if accs[i].JasnaOverride != nil {
				accs[i].JasnaOverride.RcloneConfig = ""
			}
		}
		cfg.Accounts = accs
	}
	if cfg.ColabSessionOverrides != nil {
		ovMap := cloneColabSessionOverrides(cfg.ColabSessionOverrides)
		for k, ov := range ovMap {
			if ov != nil {
				ov.RcloneConfig = ""
			}
			ovMap[k] = ov
		}
		cfg.ColabSessionOverrides = ovMap
	}
	if cfg.LocalNode.JasnaOverride != nil {
		ov := cloneJasnaOverride(cfg.LocalNode.JasnaOverride)
		ov.RcloneConfig = ""
		cfg.LocalNode.JasnaOverride = ov
	}
	if cfg.SSHNodes != nil {
		nodes := cloneSSHNodes(cfg.SSHNodes)
		for i := range nodes {
			nodes[i] = SanitizeSSHNode(nodes[i])
		}
		cfg.SSHNodes = nodes
	}
	return cfg
}

func boolPtr(v bool) *bool {
	return &v
}

func cloneAppConfig(cfg AppConfig) AppConfig {
	if cfg.ColabEnabled != nil {
		v := *cfg.ColabEnabled
		cfg.ColabEnabled = &v
	}
	if cfg.Jasna.CleanupStagedInput != nil {
		v := *cfg.Jasna.CleanupStagedInput
		cfg.Jasna.CleanupStagedInput = &v
	}
	if cfg.Jasna.TaskPresets != nil {
		presets := make([]JasnaTaskPreset, len(cfg.Jasna.TaskPresets))
		copy(presets, cfg.Jasna.TaskPresets)
		cfg.Jasna.TaskPresets = presets
	}
	cfg.ColabDispatchMinRemainingMinutesPro = cloneIntMap(cfg.ColabDispatchMinRemainingMinutesPro)
	cfg.ColabDispatchMinRemainingMinutesProPlus = cloneIntMap(cfg.ColabDispatchMinRemainingMinutesProPlus)
	cfg.ColabAutoReleaseIdleDevicesPro = cloneBoolMap(cfg.ColabAutoReleaseIdleDevicesPro)
	cfg.ColabAutoReleaseIdleDevicesProPlus = cloneBoolMap(cfg.ColabAutoReleaseIdleDevicesProPlus)
	cfg.Accounts = cloneAccounts(cfg.Accounts)
	cfg.ColabSessionOverrides = cloneColabSessionOverrides(cfg.ColabSessionOverrides)
	cfg.LocalNode.JasnaOverride = cloneJasnaOverride(cfg.LocalNode.JasnaOverride)
	cfg.SSHNodes = cloneSSHNodes(cfg.SSHNodes)
	return cfg
}

// Get returns the effective configuration (persisted config merged with CLI overrides).
func (s *Store) Get() AppConfig {
	s.mu.RLock()
	cfg := cloneAppConfig(s.cfg)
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
	return cloneAppConfig(s.cfg)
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
	var (
		prevProxies []string
		nextProxies []string
		res         AppConfig
		writeErr    error
	)
	func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		prevProxies = s.collectActiveProxyURLsLocked(s.cfg)

		next := cloneAppConfig(s.cfg)
		fn(&next)
		normalizeConfig(&next)

		if err := writeConfigFile(s.path, next); err != nil {
			writeErr = err
			return
		}
		s.cfg = next
		nextProxies = s.collectActiveProxyURLsLocked(next)
		res = s.GetLocked()
	}()
	if writeErr != nil {
		return AppConfig{}, writeErr
	}

	if !stringSlicesEqual(prevProxies, nextProxies) {
		s.pruneUnusedSOCKSBridges(nextProxies...)
	}
	return res, nil
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *Store) GetLocked() AppConfig {
	cfg := cloneAppConfig(s.cfg)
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

// ConfigDir returns the local persistent data directory (parent directory of config.json).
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

func (s *Store) ensureSOCKSBridge(upstream string) (string, error) {
	key := strings.TrimSpace(upstream)
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()

	if s.bridgeClosed {
		return "", errors.New("config store is closed")
	}
	if s.socksBridges == nil {
		s.socksBridges = make(map[string]*socksHTTPBridge)
	}
	if b, ok := s.socksBridges[key]; ok {
		return b.URL(), nil
	}
	b, err := newSOCKSHTTPBridge(key)
	if err != nil {
		return "", err
	}
	s.socksBridges[key] = b
	return b.URL(), nil
}

func newBoundedHTTPTransport(proxyFn func(*http.Request) (*url.URL, error)) *http.Transport {
	return &http.Transport{
		Proxy:                 proxyFn,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func (s *Store) getOrCreateHTTPTransport(key string, proxyFn func(*http.Request) (*url.URL, error)) *http.Transport {
	s.bridgeMu.Lock()
	defer s.bridgeMu.Unlock()
	if s.bridgeClosed {
		return newBoundedHTTPTransport(proxyFn)
	}
	if s.httpTransports == nil {
		s.httpTransports = make(map[string]*http.Transport)
	}
	if tr, ok := s.httpTransports[key]; ok && tr != nil {
		return tr
	}
	tr := newBoundedHTTPTransport(proxyFn)
	s.httpTransports[key] = tr
	return tr
}

func (s *Store) pruneUnusedSOCKSBridges(keep ...string) {
	keepSet := make(map[string]struct{}, len(keep))
	for _, raw := range keep {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			keepSet[trimmed] = struct{}{}
		}
	}

	s.bridgeMu.Lock()
	var toClose []*socksHTTPBridge
	var removedBridgeURLs []string
	for k, b := range s.socksBridges {
		if _, ok := keepSet[k]; !ok {
			toClose = append(toClose, b)
			removedBridgeURLs = append(removedBridgeURLs, b.URL())
			delete(s.socksBridges, k)
		}
	}
	var transportsToClose []*http.Transport
	for _, bu := range removedBridgeURLs {
		for _, prefix := range []string{"url:", "env-socks:"} {
			trKey := prefix + bu
			if tr, ok := s.httpTransports[trKey]; ok && tr != nil {
				transportsToClose = append(transportsToClose, tr)
				delete(s.httpTransports, trKey)
			}
		}
	}
	for trKey, tr := range s.httpTransports {
		if !strings.HasPrefix(trKey, "url:") {
			continue
		}
		rawProxy := strings.TrimPrefix(trKey, "url:")
		if isSOCKS5ProxyURL(rawProxy) {
			continue
		}
		if _, ok := keepSet[rawProxy]; !ok {
			isBridge := false
			for _, b := range s.socksBridges {
				if b.URL() == rawProxy {
					isBridge = true
					break
				}
			}
			if !isBridge && tr != nil {
				transportsToClose = append(transportsToClose, tr)
				delete(s.httpTransports, trKey)
			}
		}
	}
	s.bridgeMu.Unlock()

	for _, tr := range transportsToClose {
		tr.CloseIdleConnections()
	}
	for _, b := range toClose {
		_ = b.Close()
	}
}

// Close shuts down any local HTTP-to-SOCKS5 proxy bridges managed by this Store.
func (s *Store) Close() error {
	s.bridgeMu.Lock()
	s.bridgeClosed = true
	toClose := make([]*socksHTTPBridge, 0, len(s.socksBridges))
	for k, b := range s.socksBridges {
		toClose = append(toClose, b)
		delete(s.socksBridges, k)
	}
	transportsToClose := make([]*http.Transport, 0, len(s.httpTransports))
	for k, tr := range s.httpTransports {
		if tr != nil {
			transportsToClose = append(transportsToClose, tr)
		}
		delete(s.httpTransports, k)
	}
	s.bridgeMu.Unlock()

	for _, tr := range transportsToClose {
		tr.CloseIdleConnections()
	}
	var firstErr error
	for _, b := range toClose {
		if err := b.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func lookupEnvCaseInsensitive(env []string, keys ...string) string {
	for _, want := range keys {
		for _, entry := range env {
			k, v, ok := strings.Cut(entry, "=")
			if ok && strings.EqualFold(k, want) && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// BuildSubprocessEnv constructs a clean UTF-8 environment with optional proxy overrides for the default account.
func (s *Store) BuildSubprocessEnv() []string {
	return s.BuildSubprocessEnvForAccount("")
}
