package colab

import (
	"math"
	"strconv"
	"strings"
	"time"

	"jasna-studio/internal/config"
)

// NodeCapabilities describes supported operations for a compute node (local / ssh / colab).
type NodeCapabilities struct {
	CanExecNotebook       bool `json:"can_exec_notebook"`
	CanDriveMount         bool `json:"can_drive_mount"`
	CanStop               bool `json:"can_stop"`
	CanRestartKernel      bool `json:"can_restart_kernel"`
	CanManagePip          bool `json:"can_manage_pip"`
	SupportsStop          bool `json:"supports_stop"`
	SupportsRestartKernel bool `json:"supports_restart_kernel"`
	SupportsPackages      bool `json:"supports_packages"`
	SupportsDriveMount    bool `json:"supports_drive_mount"`
	SupportsColabURL      bool `json:"supports_colab_url"`
	HasRuntimeLimit       bool `json:"has_runtime_limit"`
	SupportsTerminal      bool `json:"supports_terminal"`
	SupportsFiles         bool `json:"supports_files"`
	SupportsJasna         bool `json:"supports_jasna"`
	SupportsMultiGPU      bool `json:"supports_multi_gpu"`
}

// DefaultCapabilitiesForProvider returns standard capabilities for "local", "ssh", or "colab" nodes.
func DefaultCapabilitiesForProvider(provider string) *NodeCapabilities {
	switch provider {
	case "local", "ssh":
		return &NodeCapabilities{
			CanExecNotebook:       false,
			CanDriveMount:         false,
			CanStop:               false,
			CanRestartKernel:      false,
			CanManagePip:          false,
			SupportsStop:          false,
			SupportsRestartKernel: false,
			SupportsPackages:      false,
			SupportsDriveMount:    false,
			SupportsColabURL:      false,
			HasRuntimeLimit:       false,
			SupportsTerminal:      true,
			SupportsFiles:         true,
			SupportsJasna:         true,
			SupportsMultiGPU:      true,
		}
	default:
		return &NodeCapabilities{
			CanExecNotebook:       true,
			CanDriveMount:         true,
			CanStop:               true,
			CanRestartKernel:      true,
			CanManagePip:          true,
			SupportsStop:          true,
			SupportsRestartKernel: true,
			SupportsPackages:      true,
			SupportsDriveMount:    true,
			SupportsColabURL:      true,
			HasRuntimeLimit:       true,
			SupportsTerminal:      true,
			SupportsFiles:         true,
			SupportsJasna:         true,
			SupportsMultiGPU:      false,
		}
	}
}

// SessionInfo merges server assignment, CLI status, and sanitized local metadata.
// It also acts as the unified compute-node view across local, SSH, and Colab providers.
// Security: never includes runtime_proxy_token or SSH credentials.
type SessionInfo struct {
	Key             string            `json:"key"`
	Provider        string            `json:"provider,omitempty"` // local | ssh | colab
	NodeID          string            `json:"node_id,omitempty"`
	Host            string            `json:"host,omitempty"`
	Port            int               `json:"port,omitempty"`
	User            string            `json:"user,omitempty"`
	OSInfo          string            `json:"os_info,omitempty"`
	Arch            string            `json:"arch,omitempty"`
	WorkDir         string            `json:"work_dir,omitempty"`
	JasnaRoot       string            `json:"jasna_root,omitempty"`
	DownloadDir     string            `json:"download_dir,omitempty"`
	OutputDir       string            `json:"output_dir,omitempty"`
	GPUCount        int               `json:"gpu_count,omitempty"`
	ConnectionError string            `json:"connection_error,omitempty"`
	Capabilities    *NodeCapabilities `json:"capabilities,omitempty"`
	AccountID       string            `json:"account_id"`
	AccountName     string            `json:"account_name"`
	AccountEmail     string            `json:"account_email,omitempty"`
	AccountColor     string            `json:"account_color,omitempty"`
	RcloneConfigured bool                    `json:"rclone_configured,omitempty"`
	RcloneQuota      *RcloneQuota            `json:"rclone_quota,omitempty"`
	StorageTargets   []StorageTargetCapacity `json:"storage_targets,omitempty"`
	Name             string                  `json:"name"`
	Endpoint        string            `json:"endpoint"`
	Hardware        string            `json:"hardware"`
	Accelerator     string            `json:"accelerator"`
	Shape           string            `json:"shape"`
	Variant         string            `json:"variant"`
	Status          string            `json:"status"` // IDLE, BUSY, ACTIVE, ONLINE, OFFLINE, UNKNOWN
	Running         string            `json:"running,omitempty"`
	LastExecution   *LastExecution    `json:"last_execution,omitempty"`
	KernelID                string     `json:"kernel_id,omitempty"`
	SessionID               string     `json:"session_id,omitempty"`
	TokenExpiresAt          *time.Time `json:"token_expires_at,omitempty"`
	ColabKernelStatus       string     `json:"colab_kernel_status,omitempty"`
	ColabKernelLastActivity *time.Time `json:"colab_kernel_last_activity,omitempty"`
	ColabKernelConnections  int        `json:"colab_kernel_connections,omitempty"`
	ColabStatusSource       string     `json:"colab_status_source,omitempty"`
	CreatedAt               *time.Time `json:"created_at,omitempty"`
	AccountSubscriptionTier string     `json:"account_subscription_tier,omitempty"`
	MaxRuntimeHours         float64    `json:"max_runtime_hours,omitempty"`
	IsOrphan                bool       `json:"is_orphan"`
	ConnectURL              string     `json:"connect_url"`
}

// Colab kernel execution state constants and status probe source markers.
const (
	ColabKernelStatusBusy     = "BUSY"
	ColabKernelStatusStarting = "STARTING"
	ColabKernelStatusIdle     = "IDLE"
	ColabKernelStatusNoKernel = "NO_KERNEL"
	ColabKernelStatusUnknown  = "UNKNOWN"

	ColabStatusSourceRuntimeAPI = "runtime_api"
	ColabStatusSourceCLILocal   = "cli_local"
)

// LastExecution describes the most recent code execution recorded in sessions.json / status.
type LastExecution struct {
	File string `json:"file"`
	Cell string `json:"cell,omitempty"`
	Time string `json:"time"`
}

// RcloneQuota describes remote storage capacity and remaining quota reported by `rclone about --json`.
type RcloneQuota struct {
	Remote       string `json:"remote"`
	TotalBytes   int64  `json:"total_bytes"`
	UsedBytes    int64  `json:"used_bytes"`
	FreeBytes    int64  `json:"free_bytes"`
	TrashedBytes int64  `json:"trashed_bytes"`
	OtherBytes   int64  `json:"other_bytes,omitempty"`
	HasQuota     bool   `json:"has_quota"`
	UpdatedAt    string `json:"updated_at,omitempty"`
	Error        string `json:"error,omitempty"`
}

// StorageTargetCapacity describes live capacity and remaining space for a configured upload/archive storage target.
type StorageTargetCapacity struct {
	Kind       string `json:"kind"`                  // "rclone" | "drive_mount" | "local_dir"
	Label      string `json:"label"`                 // "rclone" | "GD 直连" | "本地归档"
	Target     string `json:"target"`                // e.g. "gdrive:" | "/content/drive/MyDrive/Jasna/output" | "/mnt/samsung2tb/output"
	MountPoint string `json:"mount_point,omitempty"` // resolved filesystem mount point (for drive_mount/local_dir)
	TotalBytes int64  `json:"total_bytes"`
	UsedBytes  int64  `json:"used_bytes"`
	FreeBytes  int64  `json:"free_bytes"`
	HasQuota   bool   `json:"has_quota"`
	IsActive   bool   `json:"is_active,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// Subscription tier constants returned by Colab APIs or inferred from ccu-info.
const (
	SubscriptionTierFree    = "free"
	SubscriptionTierPaid    = "paid"
	SubscriptionTierPro     = "pro"
	SubscriptionTierProPlus = "pro_plus"

	TierSourcePublicAPI = "public_api"
	TierSourceGAPI      = "gapi"
	TierSourceCCUInfo   = "ccu_info"

	ColabRuntimeHoursStandard = config.DefaultColabRuntimeHoursPro
	ColabRuntimeHoursProPlus  = config.DefaultColabRuntimeHoursProPlus
)

// MaxRuntimeHoursForTier returns the default per-session Colab runtime limit in hours for a subscription tier.
// Pro+ / Ultra accounts allow 24h by default; Pro, Pay-As-You-Go, and Free accounts allow 4h by default.
// Unknown/empty tiers return 0 so callers can distinguish unprobed tiers from probed ones.
func MaxRuntimeHoursForTier(tier string) float64 {
	return MaxRuntimeHoursForTierWithLimits(tier, ColabRuntimeHoursStandard, ColabRuntimeHoursProPlus)
}

// MaxRuntimeHoursForTierWithLimits returns the per-session Colab runtime limit in hours for a subscription tier
// using the configured limits for Pro/other and Pro+/Ultra tiers.
func MaxRuntimeHoursForTierWithLimits(tier string, proHours, proPlusHours float64) float64 {
	if proHours <= 0 {
		proHours = ColabRuntimeHoursStandard
	}
	if proPlusHours <= 0 {
		proPlusHours = ColabRuntimeHoursProPlus
	}
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case SubscriptionTierProPlus, "ultra":
		return proPlusHours
	case SubscriptionTierPro, SubscriptionTierPaid, SubscriptionTierFree:
		return proHours
	default:
		return 0
	}
}

// FormatRuntimeHours formats a runtime limit in hours cleanly (e.g. 4 -> "4", 3.5 -> "3.5").
func FormatRuntimeHours(hours float64) string {
	rounded := math.Round(hours*100) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

// AccountTierInfo represents a Colab account's subscription tier and eligible hardware accelerators.
type AccountTierInfo struct {
	SubscriptionTier       string   `json:"subscription_tier,omitempty"`        // free | paid | pro | pro_plus
	SubscriptionTierSource string   `json:"subscription_tier_source,omitempty"` // public_api | gapi | ccu_info
	EligibleGPUs           []string `json:"eligible_gpus,omitempty"`
	IneligibleGPUs         []string `json:"ineligible_gpus,omitempty"`
	EligibleTPUs           []string `json:"eligible_tpus,omitempty"`
	IneligibleTPUs         []string `json:"ineligible_tpus,omitempty"`
	UpdatedAt              string   `json:"updated_at,omitempty"`
}

// AccountUsageItem represents compute-unit balance and rate for a single Colab account.
type AccountUsageItem struct {
	AccountID               string   `json:"account_id"`
	AccountName             string   `json:"account_name"`
	AccountEmail            string   `json:"account_email,omitempty"`
	AccountColor            string   `json:"account_color,omitempty"`
	SubscriptionTier        string   `json:"subscription_tier,omitempty"`
	SubscriptionTierSource  string   `json:"subscription_tier_source,omitempty"`
	EligibleGPUs            []string `json:"eligible_gpus,omitempty"`
	IneligibleGPUs          []string `json:"ineligible_gpus,omitempty"`
	EligibleTPUs            []string `json:"eligible_tpus,omitempty"`
	IneligibleTPUs          []string `json:"ineligible_tpus,omitempty"`
	Balance                 float64  `json:"balance"`
	UsageRateHourly         float64  `json:"usage_rate_hourly"`
	ActiveAssignments       int      `json:"active_assignments"`
	EstimatedHoursRemaining *float64 `json:"estimated_hours_remaining,omitempty"`
	LowBalanceAlert         bool     `json:"low_balance_alert"`
	Error                   string   `json:"error,omitempty"`
	UpdatedAt               string   `json:"updated_at,omitempty"`
}

// UsageInfo represents account compute-unit balance and consumption rate (single account or aggregated across enabled accounts).
type UsageInfo struct {
	AccountID               string             `json:"account_id,omitempty"`
	AccountName             string             `json:"account_name,omitempty"`
	AccountEmail            string             `json:"account_email,omitempty"`
	AccountColor            string             `json:"account_color,omitempty"`
	SubscriptionTier        string             `json:"subscription_tier,omitempty"`
	SubscriptionTierSource  string             `json:"subscription_tier_source,omitempty"`
	EligibleGPUs            []string           `json:"eligible_gpus,omitempty"`
	IneligibleGPUs          []string           `json:"ineligible_gpus,omitempty"`
	EligibleTPUs            []string           `json:"eligible_tpus,omitempty"`
	IneligibleTPUs          []string           `json:"ineligible_tpus,omitempty"`
	Balance                 float64            `json:"balance"`
	UsageRateHourly         float64            `json:"usage_rate_hourly"`
	ActiveAssignments       int                `json:"active_assignments"`
	EstimatedHoursRemaining *float64           `json:"estimated_hours_remaining,omitempty"`
	LowBalanceAlert         bool               `json:"low_balance_alert"`
	Raw                     string             `json:"raw,omitempty"`
	Accounts                []AccountUsageItem `json:"accounts,omitempty"`
}

// WhoAmIInfo represents credential identity and Colab scope health.
type WhoAmIInfo struct {
	AccountID              string   `json:"account_id,omitempty"`
	AccountName            string   `json:"account_name,omitempty"`
	AccountColor           string   `json:"account_color,omitempty"`
	SubscriptionTier       string   `json:"subscription_tier,omitempty"`
	SubscriptionTierSource string   `json:"subscription_tier_source,omitempty"`
	EligibleGPUs           []string `json:"eligible_gpus,omitempty"`
	IneligibleGPUs         []string `json:"ineligible_gpus,omitempty"`
	EligibleTPUs           []string `json:"eligible_tpus,omitempty"`
	IneligibleTPUs         []string `json:"ineligible_tpus,omitempty"`
	AuthProvider           string   `json:"auth_provider"`
	Email                  string   `json:"email"`
	Audience               string   `json:"audience"`
	ExpiresIn              string   `json:"expires_in"`
	Scopes                 []string `json:"scopes"`
	MissingScopes          []string `json:"missing_scopes"`
	Healthy                bool     `json:"healthy"`
	Error                  string   `json:"error,omitempty"`
	Hint                   string   `json:"hint,omitempty"`
	FixCommand             string   `json:"fix_command,omitempty"`
}

// FileEntry represents a remote file or directory inside a Colab VM.
type FileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    *int64 `json:"size,omitempty"`
	ModTime string `json:"mod_time,omitempty"`
}

// HistorySessionSummary summarizes a session's local history JSONL log.
type HistorySessionSummary struct {
	Session       string     `json:"session"`
	EventCount    int        `json:"event_count"`
	FirstEventAt  *time.Time `json:"first_event_at,omitempty"`
	LastEventAt   *time.Time `json:"last_event_at,omitempty"`
	Hardware      string     `json:"hardware,omitempty"`
	Variant       string     `json:"variant,omitempty"`
	MachineShape  string     `json:"machine_shape,omitempty"`
	Terminated    bool       `json:"terminated"`
	FileSizeBytes int64      `json:"file_size_bytes"`
}

// HistoryEvent represents a single parsed event from ~/.config/colab-cli/history/<session>.jsonl.
type HistoryEvent struct {
	Timestamp string         `json:"timestamp"`
	EventType string         `json:"event_type"`
	Raw       map[string]any `json:"raw"`
}

// VersionInfo describes the installed CLI version and update metadata.
type VersionInfo struct {
	CLIVersion        string `json:"cli_version"`
	LatestVersion     string `json:"latest_version,omitempty"`
	UpdateAvailable   bool   `json:"update_available"`
	LastCheck         string `json:"last_check,omitempty"`
	EnableUpdateCheck bool   `json:"enable_update_check"`
	Message           string `json:"message,omitempty"`
}

// PackageInfo represents an installed Python package inside a Colab VM.
type PackageInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// CreateSessionRequest specifies parameters for `colab new`.
type CreateSessionRequest struct {
	AccountID     string `json:"account_id,omitempty"`
	Name          string `json:"name"`
	GPU           string `json:"gpu,omitempty"`
	TPU           string `json:"tpu,omitempty"`
	HighMem       bool   `json:"high_mem"`
	AutoRetry     bool   `json:"auto_retry"`
	RetryInterval int    `json:"retry_interval_sec"`
	MaxRetries    int    `json:"max_retries"` // 0 = unlimited until success or cancel
}

// CLIError provides structured error output plus an actionable hint.
type CLIError struct {
	Command  string
	ExitCode int
	Stdout   string
	Stderr   string
	Hint     string
	Err      error
}

func (e *CLIError) Error() string {
	if e.Hint != "" {
		return e.Hint
	}
	if e.Stderr != "" {
		return e.Stderr
	}
	if e.Stdout != "" {
		return e.Stdout
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "colab command failed"
}

func (e *CLIError) Unwrap() error {
	return e.Err
}
