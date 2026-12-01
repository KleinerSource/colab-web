package jasna

import "time"

// GPUStatus holds live NVIDIA GPU utilization and memory statistics for a Colab device.
type GPUStatus struct {
	Name          string  `json:"name"`
	DriverVersion string  `json:"driver_version,omitempty"`
	UtilPercent   float64 `json:"util_percent"`
	MemUsedMB     float64 `json:"mem_used_mb"`
	MemTotalMB    float64 `json:"mem_total_mb"`
	TempC         float64 `json:"temp_c"`
	PowerW        float64 `json:"power_w"`
}

// EnvStatus describes remote Jasna deployment, online activation, and Google Drive readiness.
type EnvStatus struct {
	ScriptsReady     bool    `json:"scripts_ready"`
	JasnaInstalled   bool    `json:"jasna_installed"`
	JasnaVersion     string  `json:"jasna_version,omitempty"`
	Activated        bool    `json:"activated"`
	RcloneInstalled  bool    `json:"rclone_installed"`
	RcloneConfigured bool    `json:"rclone_configured"`
	DriveMounted     bool    `json:"drive_mounted"`
	InstallLocked    bool    `json:"install_locked"`
	ProcessLocked    bool    `json:"process_locked"`
	DiskFreeGB       float64 `json:"disk_free_gb"`
	TmuxReady        bool    `json:"tmux_ready"`
}

// DeployStatus represents the state of the background `jasna.sh install` + `upload.sh install` tmux job.
type DeployStatus struct {
	Stage         string `json:"stage"` // idle, deploying, succeeded, failed
	Step          string `json:"step,omitempty"`
	TmuxSession   string `json:"tmux_session"`
	TabID         string `json:"tab_id"`
	TmuxAlive     bool   `json:"tmux_alive"`
	Progress      float64 `json:"progress"`
	ProgressText  string `json:"progress_text,omitempty"`
	NeedsConfirm  bool   `json:"needs_confirm,omitempty"`
	ConfirmPrompt string `json:"confirm_prompt,omitempty"`
	Error         string `json:"error,omitempty"`
	StartedAt     string `json:"started_at,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
	FinishedAt    string `json:"finished_at,omitempty"`
	ExitCode      int    `json:"exit_code"`
}

// StageStep describes one logical phase of a Jasna task pipeline (downloading, activating, processing, uploading).
type StageStep struct {
	Key      string  `json:"key"`      // downloading | activating | processing | uploading
	Label    string  `json:"label"`    // 下载视频 | 在线激活 | 推理编码 | 上传 GD
	Status   string  `json:"status"`   // pending | active | done | failed
	Progress float64 `json:"progress"` // 0 - 100
	Detail   string  `json:"detail,omitempty"`
}

// TaskStatus represents a published Jasna video processing task tracked on the remote VM.
type TaskStatus struct {
	ID            string      `json:"id"`
	TabID         string      `json:"tab_id"`
	TmuxSession   string      `json:"tmux_session"`
	Session       string      `json:"session"`
	Mode          string      `json:"mode"` // run | trial
	Model         string      `json:"model"`
	ModelLabel    string      `json:"model_label"`
	Upscale       string      `json:"upscale,omitempty"`
	InputSource   string      `json:"input_source"` // url | remote
	VideoURL      string      `json:"video_url,omitempty"`
	InputPath     string      `json:"input_path,omitempty"`
	OutputPath    string      `json:"output_path,omitempty"`
	AutoUpload    bool        `json:"auto_upload"`
	UploadMode    string      `json:"upload_mode"`
	DriveDest     string      `json:"drive_dest,omitempty"`
	RemotePath    string      `json:"remote_path,omitempty"`
	Stage         string      `json:"stage"` // queued | downloading | activating | processing | uploading | succeeded | failed | cancelled
	LastStage     string      `json:"last_stage,omitempty"`
	Stages        []StageStep `json:"stages,omitempty"`
	Progress      float64     `json:"progress"`
	ProgressText  string      `json:"progress_text,omitempty"`
	NeedsConfirm  bool        `json:"needs_confirm,omitempty"`
	ConfirmPrompt string      `json:"confirm_prompt,omitempty"`
	TmuxAlive     bool        `json:"tmux_alive"`
	LocalOnly     bool        `json:"local_only,omitempty"`
	CreatedAt     string      `json:"created_at,omitempty"`
	StartedAt     string      `json:"started_at,omitempty"`
	UpdatedAt     string      `json:"updated_at,omitempty"`
	FinishedAt    string      `json:"finished_at,omitempty"`
	DurationSec   int64       `json:"duration_sec"`
	ExitCode      int         `json:"exit_code"`
	Error         string      `json:"error,omitempty"`
}

// TmuxSessionInfo describes any active `cw_*` persistent tmux session on the VM
// (both Jasna jobs and parallel Web Terminal sub-tabs).
type TmuxSessionInfo struct {
	Name      string `json:"name"`
	TabID     string `json:"tab_id"`
	Command   string `json:"command"`
	IsJasna   bool   `json:"is_jasna"`
	LastLines string `json:"last_lines,omitempty"`
}

// DeviceOverview is returned by GET /api/sessions/{name}/jasna/overview.
type DeviceOverview struct {
	Session         string            `json:"session"`
	GPU             *GPUStatus        `json:"gpu,omitempty"`
	Env             EnvStatus         `json:"env"`
	Deploy          *DeployStatus     `json:"deploy,omitempty"`
	ActiveTask      *TaskStatus       `json:"active_task,omitempty"`
	ActiveTaskCount int               `json:"active_task_count"`
	MaxConcurrent   int               `json:"max_concurrent"`
	Tasks           []TaskStatus      `json:"tasks"`
	TmuxSessions    []TmuxSessionInfo `json:"tmux_sessions"`
	SSHTunnelActive bool              `json:"ssh_tunnel_active"`
	SSHChannels     int               `json:"ssh_channels"`
	LicenseSet      bool              `json:"license_set"`
	RcloneSet       bool              `json:"rclone_set"`
	CollectedAt     time.Time         `json:"collected_at"`
}

// DeployRequest triggers remote script sync + `./jasna.sh install` + `./upload.sh install`.
type DeployRequest struct {
	Version string `json:"version,omitempty"`
	Update  bool   `json:"update,omitempty"`
}

// SubmitTaskRequest specifies parameters to publish a Jasna video processing job.
type SubmitTaskRequest struct {
	Mode                string `json:"mode"` // run | trial
	InputSource         string `json:"input_source"` // url | remote
	VideoURL            string `json:"video_url,omitempty"`
	InputPath           string `json:"input_path,omitempty"`
	OutputPath          string `json:"output_path,omitempty"`
	OutputFormat        string `json:"output_format,omitempty"`
	Model               string `json:"model"`
	Codec               string `json:"codec,omitempty"`
	CQ                  int    `json:"cq,omitempty"`
	LTXFast             *bool  `json:"ltx_fast,omitempty"`
	LTXLargeCanvas      *bool  `json:"ltx_large_canvas,omitempty"`
	LTXOverlap          int    `json:"ltx_overlap,omitempty"`
	LTXVAEEncoder       string `json:"ltx_vae_encoder,omitempty"`
	LTXVAEDecoder       string `json:"ltx_vae_decoder,omitempty"`
	LTXSeed             int64  `json:"ltx_seed,omitempty"`
	Upscale             string `json:"upscale,omitempty"`
	UpscaleHeight       int    `json:"upscale_height,omitempty"`
	EncoderSettings     string `json:"encoder_settings,omitempty"`
	AllowUnsupportedLTX *bool  `json:"allow_unsupported_ltx,omitempty"`
	AutoUpload          *bool  `json:"auto_upload,omitempty"`
	UploadMode          string `json:"upload_mode,omitempty"`
	DriveDest           string `json:"drive_dest,omitempty"`
}

// TaskLogsResponse returns combined log file tail + live tmux screen capture.
type TaskLogsResponse struct {
	TaskID        string  `json:"task_id"`
	TmuxAlive     bool    `json:"tmux_alive"`
	Stage         string  `json:"stage,omitempty"`
	Progress      float64 `json:"progress"`
	ProgressText  string  `json:"progress_text,omitempty"`
	NeedsConfirm  bool    `json:"needs_confirm,omitempty"`
	ConfirmPrompt string  `json:"confirm_prompt,omitempty"`
	LogText       string  `json:"log_text"`
	PaneText      string  `json:"pane_text,omitempty"`
}
