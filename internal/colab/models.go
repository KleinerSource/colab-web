package colab

import "time"

// SessionInfo merges server assignment, CLI status, and sanitized local metadata.
// Security: never includes runtime_proxy_token.
type SessionInfo struct {
	Key            string         `json:"key"`
	AccountID      string         `json:"account_id"`
	AccountName    string         `json:"account_name"`
	AccountEmail   string         `json:"account_email,omitempty"`
	AccountColor   string         `json:"account_color,omitempty"`
	Name           string         `json:"name"`
	Endpoint       string         `json:"endpoint"`
	Hardware       string         `json:"hardware"`
	Accelerator    string         `json:"accelerator"`
	Shape          string         `json:"shape"`
	Variant        string         `json:"variant"`
	Status         string         `json:"status"` // IDLE, BUSY, ACTIVE, UNKNOWN
	Running        string         `json:"running,omitempty"`
	LastExecution  *LastExecution `json:"last_execution,omitempty"`
	KernelID       string         `json:"kernel_id,omitempty"`
	SessionID      string         `json:"session_id,omitempty"`
	TokenExpiresAt *time.Time     `json:"token_expires_at,omitempty"`
	CreatedAt      *time.Time     `json:"created_at,omitempty"`
	IsOrphan       bool           `json:"is_orphan"`
	ConnectURL     string         `json:"connect_url"`
}

// LastExecution describes the most recent code execution recorded in sessions.json / status.
type LastExecution struct {
	File string `json:"file"`
	Cell string `json:"cell,omitempty"`
	Time string `json:"time"`
}

// AccountUsageItem represents compute-unit balance and rate for a single Colab account.
type AccountUsageItem struct {
	AccountID               string   `json:"account_id"`
	AccountName             string   `json:"account_name"`
	AccountEmail            string   `json:"account_email,omitempty"`
	AccountColor            string   `json:"account_color,omitempty"`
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
	AccountID     string   `json:"account_id,omitempty"`
	AccountName   string   `json:"account_name,omitempty"`
	AccountColor  string   `json:"account_color,omitempty"`
	AuthProvider  string   `json:"auth_provider"`
	Email         string   `json:"email"`
	Audience      string   `json:"audience"`
	ExpiresIn     string   `json:"expires_in"`
	Scopes        []string `json:"scopes"`
	MissingScopes []string `json:"missing_scopes"`
	Healthy       bool     `json:"healthy"`
	Error         string   `json:"error,omitempty"`
	Hint          string   `json:"hint,omitempty"`
	FixCommand    string   `json:"fix_command,omitempty"`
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
