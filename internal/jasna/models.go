package jasna

import (
	"time"

	"jasna-studio/internal/colab"
)

// GPUStatus holds live NVIDIA GPU utilization and memory statistics for a compute node.
type GPUStatus struct {
	Index         int     `json:"index"`
	Name          string  `json:"name"`
	DriverVersion string  `json:"driver_version,omitempty"`
	UtilPercent   float64 `json:"util_percent"`
	MemUsedMB     float64 `json:"mem_used_mb"`
	MemTotalMB    float64 `json:"mem_total_mb"`
	TempC         float64 `json:"temp_c"`
	PowerW        float64 `json:"power_w"`
}

// EnvStatus describes remote Jasna deployment, online activation, OS/driver health, and upload readiness.
type EnvStatus struct {
	WorkerReady                bool     `json:"worker_ready,omitempty"`
	WorkerVersion              string   `json:"worker_version,omitempty"`
	ActiveSlots                int      `json:"active_slots,omitempty"`
	WorkerUpgradePending       bool     `json:"worker_upgrade_pending,omitempty"`
	WorkerUpgradeMandatory     bool     `json:"worker_upgrade_mandatory,omitempty"`
	WorkerUpgradeBlockedReason string   `json:"worker_upgrade_blocked_reason,omitempty"`
	OSID                       string   `json:"os_id,omitempty"`
	OSPrettyName               string   `json:"os_pretty_name,omitempty"`
	Arch                       string   `json:"arch,omitempty"`
	Username                   string   `json:"username,omitempty"`
	IsRoot                     bool     `json:"is_root,omitempty"`
	IsColab                    bool     `json:"is_colab,omitempty"`
	WorkDir                    string   `json:"work_dir,omitempty"`
	JasnaRoot                  string   `json:"jasna_root,omitempty"`
	DriverMajor                int      `json:"driver_major,omitempty"`
	DriverOK                   bool     `json:"driver_ok,omitempty"`
	LibCUDAOK                  bool     `json:"libcuda_ok,omitempty"`
	JasnaInstalled             bool     `json:"jasna_installed"`
	JasnaVersion               string   `json:"jasna_version,omitempty"`
	Activated                  bool     `json:"activated"`
	ActivatedKeyIDs            []string `json:"activated_key_ids,omitempty"`
	LegacyActivated            bool     `json:"legacy_activated,omitempty"`
	RcloneInstalled            bool     `json:"rclone_installed"`
	RcloneConfigured           bool     `json:"rclone_configured"`
	RcloneRemotes              []string `json:"rclone_remotes,omitempty"`
	RcloneQuota                *RcloneQuota            `json:"rclone_quota,omitempty"`
	StorageTargets             []StorageTargetCapacity `json:"storage_targets,omitempty"`
	DriveMounted               bool                    `json:"drive_mounted"`
	InstallLocked              bool     `json:"install_locked"`
	ProcessLocked              bool     `json:"process_locked"`
	CPUCores                   int      `json:"cpu_cores,omitempty"`
	CPUUsagePercent            float64  `json:"cpu_usage_percent,omitempty"`
	RAMUsedGB                  float64  `json:"ram_used_gb,omitempty"`
	RAMTotalGB                 float64  `json:"ram_total_gb,omitempty"`
	DiskUsedGB                 float64         `json:"disk_used_gb,omitempty"`
	DiskTotalGB                float64         `json:"disk_total_gb,omitempty"`
	DiskFreeGB                 float64         `json:"disk_free_gb"`
	Disks                      []DiskMountInfo `json:"disks,omitempty"`
	TmuxReady                  bool            `json:"tmux_ready"`
}

// DiskMountInfo describes one mounted storage volume reported in EnvStatus.
type DiskMountInfo struct {
	MountPoint string  `json:"mount_point"`
	Device     string  `json:"device,omitempty"`
	FSType     string  `json:"fs_type,omitempty"`
	UsedGB     float64 `json:"used_gb"`
	TotalGB    float64 `json:"total_gb"`
	FreeGB     float64 `json:"free_gb"`
	IsPrimary  bool    `json:"is_primary,omitempty"`
}

// PreflightCheck describes a single diagnostic check item from `preflight`.
type PreflightCheck struct {
	Key            string `json:"key"`
	Label          string `json:"label"`
	Status         string `json:"status"` // pass | warn | fail
	Summary        string `json:"summary"`
	Detail         string `json:"detail,omitempty"`
	RemediationCmd string `json:"remediation_cmd,omitempty"`
	RemediationDoc string `json:"remediation_doc,omitempty"`
}

// GPUDeviceInfo describes an NVIDIA GPU device reported by preflight diagnostics.
type GPUDeviceInfo struct {
	Index         int     `json:"index"`
	Name          string  `json:"name"`
	DriverVersion string  `json:"driver_version"`
	MemUsedMB     float64 `json:"mem_used_mb"`
	MemTotalMB    float64 `json:"mem_total_mb"`
	UtilPercent   float64 `json:"util_percent"`
	TempC         float64 `json:"temp_c"`
	PowerW        float64 `json:"power_w"`
}

// PreflightReport summarizes OS, privilege, NVIDIA driver, NVENC, dependency, disk, network, and Jasna readiness.
type PreflightReport struct {
	Session           string           `json:"session,omitempty"`
	NodeKey           string           `json:"node_key,omitempty"`
	Provider          string           `json:"provider,omitempty"`
	OSID              string           `json:"os_id"`
	OSVersion         string           `json:"os_version"`
	OSPrettyName      string           `json:"os_pretty_name"`
	Kernel            string           `json:"kernel"`
	Arch              string           `json:"arch"`
	IsColab           bool             `json:"is_colab"`
	IsContainer       bool             `json:"is_container"`
	PackageManager    string           `json:"package_manager"`
	Username          string           `json:"username"`
	IsRoot            bool             `json:"is_root"`
	HasSudo           bool             `json:"has_sudo"`
	PasswordlessSudo  bool             `json:"passwordless_sudo"`
	CanAutoInstallDep bool             `json:"can_auto_install_dep"`
	GPUs              []GPUDeviceInfo  `json:"gpus"`
	DriverVersion     string           `json:"driver_version,omitempty"`
	DriverMajor       int              `json:"driver_major"`
	LibCUDAOK         bool             `json:"libcuda_ok"`
	NVENCCodecs       []string         `json:"nvenc_codecs,omitempty"`
	MissingDeps       []string         `json:"missing_deps,omitempty"`
	JasnaRoot         string           `json:"jasna_root"`
	WorkDir           string           `json:"work_dir"`
	DiskFreeGB        float64          `json:"disk_free_gb"`
	DiskTotalGB       float64          `json:"disk_total_gb"`
	GitHubReachable   bool             `json:"github_reachable"`
	LatestReleaseTag  string           `json:"latest_release_tag,omitempty"`
	JasnaInstalled    bool             `json:"jasna_installed"`
	JasnaVersion      string           `json:"jasna_version,omitempty"`
	Activated         bool             `json:"activated"`
	WeightsModel      string           `json:"weights_model,omitempty"`
	WeightsBranch     string           `json:"weights_branch,omitempty"`
	WeightsReady      bool             `json:"weights_ready"`
	WeightsPresent    []string         `json:"weights_present,omitempty"`
	WeightsMissing    []string         `json:"weights_missing,omitempty"`
	WeightsPartial    []string         `json:"weights_partial,omitempty"`
	RcloneInstalled   bool             `json:"rclone_installed"`
	RcloneVersion     string           `json:"rclone_version,omitempty"`
	RcloneBinPath     string           `json:"rclone_bin_path,omitempty"`
	RcloneConfigured  bool             `json:"rclone_configured"`
	RcloneRemotes     []string         `json:"rclone_remotes,omitempty"`
	ReadyToDeploy     bool             `json:"ready_to_deploy"`
	ReadyToRun        bool             `json:"ready_to_run"`
	Checks            []PreflightCheck `json:"checks"`
	CheckedAt         string           `json:"checked_at"`
}

// WorkerUpgradeResult describes the outcome of upgrading colab-worker on a compute node.
type WorkerUpgradeResult struct {
	Upgraded      bool   `json:"upgraded"`
	WorkerVersion string `json:"worker_version"`
	Message       string `json:"message"`
}

// DeployStageStep describes a single stage inside a staged Jasna deployment pipeline.
type DeployStageStep struct {
	Key       string  `json:"key"`    // runtime | rclone | weights
	Label     string  `json:"label"`  // Jasna 运行时 | 远程上传组件 (rclone) | LTX 模型权重
	Status    string  `json:"status"` // pending | active | done | skipped | failed
	Progress  float64 `json:"progress"`
	Detail    string  `json:"detail,omitempty"`
	Error     string  `json:"error,omitempty"`
	Retryable bool    `json:"retryable,omitempty"`
	UpdatedAt string  `json:"updated_at,omitempty"`
}

// DeployStatus represents the state of the background Jasna + rclone + weights deploy tmux job.
type DeployStatus struct {
	Stage         string            `json:"stage"` // idle, deploying, succeeded, failed
	Step          string            `json:"step,omitempty"`
	CurrentStage  string            `json:"current_stage,omitempty"`
	FailedStage   string            `json:"failed_stage,omitempty"`
	Stages        []DeployStageStep `json:"stages,omitempty"`
	TmuxSession   string            `json:"tmux_session"`
	TabID         string            `json:"tab_id"`
	TmuxAlive     bool              `json:"tmux_alive"`
	Progress      float64           `json:"progress"`
	ProgressText  string            `json:"progress_text,omitempty"`
	NeedsConfirm  bool              `json:"needs_confirm,omitempty"`
	ConfirmPrompt string            `json:"confirm_prompt,omitempty"`
	Error         string            `json:"error,omitempty"`
	StartedAt     string            `json:"started_at,omitempty"`
	UpdatedAt     string            `json:"updated_at,omitempty"`
	FinishedAt    string            `json:"finished_at,omitempty"`
	ExitCode      int               `json:"exit_code"`
}

// StageStep describes one logical phase of a Jasna task pipeline
// (activating, scanning, encoding, denoising, processing, upscaling, exporting, uploading).
type StageStep struct {
	Key       string  `json:"key"`        // activating | scanning | encoding | denoising | processing | upscaling | exporting | uploading
	Label     string  `json:"label"`      // 在线激活 | 检测扫描 | VAE 编码 | AI 修复 | 推理修复 | 超分增强 | 合成导出/编码导出 | 上传影片
	Status    string  `json:"status"`     // pending | active | done | failed
	Progress  float64 `json:"progress"`   // 0 - 100
	Detail    string  `json:"detail,omitempty"`
	SpeedTest bool    `json:"speed_test,omitempty"`
}

// TaskItemStatus tracks per-video progress inside a batch or directory Jasna task.
type OutputMediaInfo struct {
	FileSizeBytes    int64   `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64 `json:"media_duration_sec,omitempty"`
	FrameCount       int64   `json:"frame_count,omitempty"`
	FPS              float64 `json:"fps,omitempty"`
	VideoWidth       int     `json:"video_width,omitempty"`
	VideoHeight      int     `json:"video_height,omitempty"`
	BitrateBps       int64   `json:"bitrate_bps,omitempty"`
}

type TaskItemStatus struct {
	Index            int              `json:"index"`
	InputPath        string           `json:"input_path"`
	OutputPath       string           `json:"output_path,omitempty"`
	RemotePath       string           `json:"remote_path,omitempty"`
	FileSizeBytes    int64            `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64          `json:"media_duration_sec,omitempty"`
	FrameCount       int64            `json:"frame_count,omitempty"`
	FPS              float64          `json:"fps,omitempty"`
	VideoWidth       int              `json:"video_width,omitempty"`
	VideoHeight      int              `json:"video_height,omitempty"`
	BitrateBps       int64            `json:"bitrate_bps,omitempty"`
	OutputMedia      *OutputMediaInfo `json:"output_media,omitempty"`
	Stage            string           `json:"stage"` // pending | scanning | encoding | denoising | processing | upscaling | exporting | uploading | succeeded | failed | cancelled
	Progress         float64 `json:"progress"`
	Detail           string  `json:"detail,omitempty"`
	Error            string  `json:"error,omitempty"`
	StartedAt        string  `json:"started_at,omitempty"`
	FinishedAt       string  `json:"finished_at,omitempty"`
}

// TaskStatus represents a published Jasna video processing task tracked on the remote VM.
type TaskStatus struct {
	ID               string           `json:"id"`
	PoolTaskID       string           `json:"pool_task_id,omitempty"`
	TabID            string           `json:"tab_id"`
	TmuxSession      string           `json:"tmux_session"`
	Session          string           `json:"session"`
	Mode             string           `json:"mode"` // run | trial
	Model            string           `json:"model"`
	ModelLabel       string           `json:"model_label"`
	Upscale          string           `json:"upscale,omitempty"`
	InputSource      string           `json:"input_source"` // remote | batch | dir | url | rclone | shared_path
	VideoURL         string           `json:"video_url,omitempty"`
	InputRclonePath  string           `json:"input_rclone_path,omitempty"`
	InputPath        string           `json:"input_path,omitempty"`
	InputPaths       []string         `json:"input_paths,omitempty"`
	InputDir         string           `json:"input_dir,omitempty"`
	FileSizeBytes    int64            `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64          `json:"media_duration_sec,omitempty"`
	FrameCount       int64            `json:"frame_count,omitempty"`
	FPS              float64          `json:"fps,omitempty"`
	VideoWidth       int              `json:"video_width,omitempty"`
	VideoHeight      int              `json:"video_height,omitempty"`
	BitrateBps       int64            `json:"bitrate_bps,omitempty"`
	OutputMedia      *OutputMediaInfo `json:"output_media,omitempty"`
	OutputPath       string           `json:"output_path,omitempty"`
	OutputDir        string           `json:"output_dir,omitempty"`
	OutputPattern    string           `json:"output_pattern,omitempty"`
	WorkDir          string           `json:"work_dir,omitempty"`
	AutoUpload       bool             `json:"auto_upload"`
	UploadMode       string           `json:"upload_mode"`
	LocalCopyDir     string           `json:"local_copy_dir,omitempty"`
	UploadSuffix     string           `json:"upload_suffix,omitempty"`
	DriveDest        string           `json:"drive_dest,omitempty"`
	RemotePath       string           `json:"remote_path,omitempty"`
	GPUIndex         string           `json:"gpu_index,omitempty"`
	KeyID            string           `json:"key_id,omitempty"`
	KeyName          string           `json:"key_name,omitempty"`
	Stage            string           `json:"stage"` // waiting | queued | activating | scanning | encoding | denoising | processing | upscaling | exporting | uploading | succeeded | failed | cancelled
	LastStage        string           `json:"last_stage,omitempty"`
	Stages           []StageStep      `json:"stages,omitempty"`
	Progress         float64          `json:"progress"`
	StageProgress    float64          `json:"stage_progress,omitempty"`
	ProgressText     string           `json:"progress_text,omitempty"`
	NeedsConfirm     bool             `json:"needs_confirm,omitempty"`
	ConfirmPrompt    string           `json:"confirm_prompt,omitempty"`
	TmuxAlive        bool             `json:"tmux_alive"`
	LocalOnly        bool             `json:"local_only,omitempty"`
	TotalItems       int              `json:"total_items,omitempty"`
	CompletedItems   int              `json:"completed_items,omitempty"`
	FailedItems      int              `json:"failed_items,omitempty"`
	CurrentItemIndex int              `json:"current_item_index,omitempty"`
	CurrentItemName  string           `json:"current_item_name,omitempty"`
	Items            []TaskItemStatus `json:"items,omitempty"`
	ResumeCount      int              `json:"resume_count,omitempty"`
	Resumable        bool             `json:"resumable,omitempty"`
	HasResumeCache   bool             `json:"has_resume_cache,omitempty"`
	QueuedAt         string           `json:"queued_at,omitempty"`
	QueueOrder       int              `json:"queue_order,omitempty"`
	QueuePosition    int              `json:"queue_position,omitempty"`
	CreatedAt        string           `json:"created_at,omitempty"`
	StartedAt        string           `json:"started_at,omitempty"`
	JasnaStartedAt   string           `json:"jasna_started_at,omitempty"`
	UpdatedAt        string           `json:"updated_at,omitempty"`
	FinishedAt       string           `json:"finished_at,omitempty"`
	DurationSec      int64            `json:"duration_sec"`
	ExitCode         int              `json:"exit_code"`
	Error            string           `json:"error,omitempty"`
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
	GPUs            []GPUStatus       `json:"gpus,omitempty"`
	Env             EnvStatus         `json:"env"`
	Deploy          *DeployStatus     `json:"deploy,omitempty"`
	ActiveTask       *TaskStatus       `json:"active_task,omitempty"`
	ActiveTaskCount  int               `json:"active_task_count"`
	WaitingTaskCount int               `json:"waiting_task_count"`
	MaxConcurrent    int               `json:"max_concurrent"`
	Tasks           []TaskStatus      `json:"tasks"`
	TmuxSessions    []TmuxSessionInfo `json:"tmux_sessions"`
	SSHTunnelActive bool              `json:"ssh_tunnel_active"`
	SSHChannels     int               `json:"ssh_channels"`
	LicenseSet      bool              `json:"license_set"`
	RcloneSet       bool              `json:"rclone_set"`
	CollectedAt     time.Time         `json:"collected_at"`
}

// DeployRequest triggers remote worker deployment + Jasna & optional one-shot rclone sync / weight pre-download.
type DeployRequest struct {
	Version         string `json:"version,omitempty"`
	Update          bool   `json:"update,omitempty"`
	Stage           string `json:"stage,omitempty"` // "" | all | resume | runtime | rclone | weights
	Model           string `json:"model,omitempty"`
	LTXFast         *bool  `json:"ltx_fast,omitempty"`
	LTXVAEEncoder   string `json:"ltx_vae_encoder,omitempty"`
	LTXVAEDecoder        string `json:"ltx_vae_decoder,omitempty"`
	DownloadWeights      *bool  `json:"download_weights,omitempty"`
	WeightDownloadMethod string `json:"weight_download_method,omitempty"`
	RcloneConfig         string `json:"rclone_config,omitempty"`
}

// NodeRcloneConfig holds the live rclone.conf contents read from a node's disk.
type NodeRcloneConfig struct {
	Exists        bool                 `json:"exists"`
	Path          string               `json:"path,omitempty"`
	Content       string               `json:"content"`
	Remotes       []string             `json:"remotes,omitempty"`
	RemoteDetails []RcloneRemoteDetail `json:"remote_details,omitempty"`
}

// RcloneRemoteDetail describes one configured remote section inside rclone.conf.
type RcloneRemoteDetail struct {
	Name     string            `json:"name"`
	Type     string            `json:"type"`
	Provider string            `json:"provider,omitempty"`
	Label    string            `json:"label"`
	Fields   map[string]string `json:"fields,omitempty"`
}

// UpsertRcloneRemoteRequest creates or updates a named remote section in a node's rclone.conf.
type UpsertRcloneRemoteRequest struct {
	OriginalName string            `json:"original_name,omitempty"`
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	Provider     string            `json:"provider,omitempty"`
	Fields       map[string]string `json:"fields"`
}

// StartRcloneOAuthRequest launches a node-side rclone OAuth authorization flow.
type StartRcloneOAuthRequest struct {
	Type         string `json:"type"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	Scope        string `json:"scope,omitempty"`
	Hostname     string `json:"hostname,omitempty"`
}

// StartRcloneOAuthResponse returns the official OAuth login URL generated by the node.
type StartRcloneOAuthResponse struct {
	OK           bool   `json:"ok"`
	FlowID       string `json:"flow_id"`
	Type         string `json:"type"`
	AuthURL      string `json:"auth_url"`
	LocalAuthURL string `json:"local_auth_url,omitempty"`
	State        string `json:"state,omitempty"`
	ExpiresInSec int    `json:"expires_in_sec"`
}

// CompleteRcloneOAuthRequest finishes a node-side OAuth flow and writes the remote to rclone.conf.
type CompleteRcloneOAuthRequest struct {
	FlowID       string            `json:"flow_id"`
	CallbackURL  string            `json:"callback_url,omitempty"`
	OriginalName string            `json:"original_name,omitempty"`
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	Provider     string            `json:"provider,omitempty"`
	Fields       map[string]string `json:"fields,omitempty"`
	Test         bool              `json:"test"`
}

// CompleteRcloneOAuthResponse describes the saved remote and optional connectivity test result.
type CompleteRcloneOAuthResponse struct {
	OK          bool              `json:"ok"`
	Remote      string            `json:"remote"`
	Config      *NodeRcloneConfig `json:"config"`
	TestOK      bool              `json:"test_ok"`
	TestMessage string            `json:"test_message,omitempty"`
}

// TaskInputManifestItem describes a single input source item passed to colab-worker.
type TaskInputManifestItem struct {
	Source     string `json:"source"` // url | rclone | shared_path | remote
	URL        string `json:"url,omitempty"`
	FileName   string `json:"file_name,omitempty"`
	RclonePath string `json:"rclone_path,omitempty"`
	Path       string `json:"path,omitempty"`
}

// SubmitTaskRequest specifies parameters to publish a Jasna video processing job.
type SubmitTaskRequest struct {
	PoolTaskID          string                  `json:"pool_task_id,omitempty"`
	Mode                string                  `json:"mode"`         // run | trial
	InputSource         string                  `json:"input_source"` // remote | batch | dir | url | rclone | shared_path
	VideoURL            string                  `json:"video_url,omitempty"`
	InputFileName       string                  `json:"input_file_name,omitempty"`
	InputRclonePath     string                  `json:"input_rclone_path,omitempty"`
	InputPath           string                  `json:"input_path,omitempty"`
	InputPaths          []string                `json:"input_paths,omitempty"`
	InputItems          []TaskInputManifestItem `json:"input_items,omitempty"`
	InputDir            string                  `json:"input_dir,omitempty"`
	OutputPath          string                  `json:"output_path,omitempty"`
	OutputDir           string                  `json:"output_dir,omitempty"`
	OutputPattern       string                  `json:"output_pattern,omitempty"`
	OutputFormat        string                  `json:"output_format,omitempty"`
	Model               string                  `json:"model"`
	Codec               string                  `json:"codec,omitempty"`
	CQ                  int                     `json:"cq,omitempty"`
	LTXFast             *bool                   `json:"ltx_fast,omitempty"`
	LTXLargeCanvas      *bool                   `json:"ltx_large_canvas,omitempty"`
	LTXOverlap          int                     `json:"ltx_overlap,omitempty"`
	LTXVAEEncoder       string                  `json:"ltx_vae_encoder,omitempty"`
	LTXVAEDecoder       string                  `json:"ltx_vae_decoder,omitempty"`
	LTXSeed             int64                   `json:"ltx_seed,omitempty"`
	Upscale             string                  `json:"upscale,omitempty"`
	UpscaleHeight       int                     `json:"upscale_height,omitempty"`
	EncoderSettings     *string                 `json:"encoder_settings,omitempty"`
	AllowUnsupportedLTX *bool                   `json:"allow_unsupported_ltx,omitempty"`
	AutoUpload          *bool                   `json:"auto_upload,omitempty"`
	UploadMode          string                  `json:"upload_mode,omitempty"`
	LocalCopyDir        string                  `json:"local_copy_dir,omitempty"`
	UploadSuffix        *string                 `json:"upload_suffix,omitempty"`
	DriveDest           string                  `json:"drive_dest,omitempty"`
	GPUIndex            string                  `json:"gpu_index,omitempty"`
	KeyID               string                  `json:"key_id,omitempty"`
	KeyName             string                  `json:"key_name,omitempty"`
	CleanupStagedInput  *bool                   `json:"cleanup_staged_input,omitempty"`
	ForceStart          bool                    `json:"force_start,omitempty"`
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

// DownloadItemInput represents one video URL (with optional target file name) in a batch download request.
type DownloadItemInput struct {
	URL      string `json:"url"`
	FileName string `json:"file_name,omitempty"`
}

// SubmitDownloadRequest launches an independent background batch download into TargetDir.
type SubmitDownloadRequest struct {
	Items        []DownloadItemInput `json:"items,omitempty"`
	URLs         []string            `json:"urls,omitempty"`
	TargetDir    string              `json:"target_dir"`
	Concurrency  int                 `json:"concurrency,omitempty"`
	SkipExisting *bool               `json:"skip_existing,omitempty"`
	SkipProbe    *bool               `json:"skip_probe,omitempty"`
}

// DownloadItemStatus tracks per-video progress inside a DownloadBatchStatus.
type DownloadItemStatus struct {
	Index        int     `json:"index"`
	URL          string  `json:"url"`
	FileName     string  `json:"file_name"`
	OutputPath   string  `json:"output_path"`
	Stage        string  `json:"stage"` // pending | downloading | succeeded | failed | cancelled
	Progress     float64 `json:"progress"`
	Detail       string  `json:"detail,omitempty"`
	SizeBytes    int64   `json:"size_bytes,omitempty"`
	Error        string  `json:"error,omitempty"`
	SkipExisting *bool   `json:"skip_existing,omitempty"`
	SkipProbe    *bool   `json:"skip_probe,omitempty"`
}

// DownloadSubmitResult describes the outcome of submitting a batch download, including whether it merged into an active queue.
type DownloadSubmitResult struct {
	Batch             DownloadBatchStatus `json:"batch"`
	Merged            bool                `json:"merged,omitempty"`
	AddedCount        int                 `json:"added_count"`
	SkippedDuplicates int                 `json:"skipped_duplicates,omitempty"`
}

// DownloadBatchStatus describes an independent remote tmux batch video download job.
type DownloadBatchStatus struct {
	ID           string               `json:"id"`
	TabID        string               `json:"tab_id"`
	TmuxSession  string               `json:"tmux_session"`
	Session      string               `json:"session"`
	TargetDir    string               `json:"target_dir"`
	Concurrency  int                  `json:"concurrency"`
	SkipExisting bool                 `json:"skip_existing"`
	SkipProbe    bool                 `json:"skip_probe"`
	Stage        string               `json:"stage"` // queued | downloading | succeeded | partial | failed | cancelled
	Total        int                  `json:"total"`
	Completed    int                  `json:"completed"`
	Failed       int                  `json:"failed"`
	Running      int                  `json:"running"`
	Progress     float64              `json:"progress"`
	TmuxAlive    bool                 `json:"tmux_alive"`
	CreatedAt    string               `json:"created_at,omitempty"`
	StartedAt    string               `json:"started_at,omitempty"`
	UpdatedAt    string               `json:"updated_at,omitempty"`
	FinishedAt   string               `json:"finished_at,omitempty"`
	DurationSec  int64                `json:"duration_sec"`
	Error        string               `json:"error,omitempty"`
	Items        []DownloadItemStatus `json:"items"`
}

// DownloadLogsResponse returns combined batch log tail and live tmux pane capture for a download batch.
type DownloadLogsResponse struct {
	BatchID   string `json:"batch_id"`
	TmuxAlive bool   `json:"tmux_alive"`
	Stage     string `json:"stage,omitempty"`
	LogText   string `json:"log_text"`
	PaneText  string `json:"pane_text,omitempty"`
}

// RcloneQuota describes remote storage capacity and remaining quota reported by `rclone about --json`.
type RcloneQuota = colab.RcloneQuota

// StorageTargetCapacity describes live capacity for a configured upload/archive storage target.
type StorageTargetCapacity = colab.StorageTargetCapacity

// RcloneEntry represents a remote file or directory returned by `rclone lsjson`.
type RcloneEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	ModTime  string `json:"mod_time,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

// RcloneListResult summarizes remote files in an rclone directory alongside available remotes and quota.
type RcloneListResult struct {
	Remote        string               `json:"remote"`
	Path          string               `json:"path"`
	DefaultPath   string               `json:"default_path,omitempty"`
	Remotes       []string             `json:"remotes,omitempty"`
	RemoteDetails []RcloneRemoteDetail `json:"remote_details,omitempty"`
	Exists        bool                 `json:"exists"`
	Entries       []RcloneEntry        `json:"entries"`
	Quota         *RcloneQuota         `json:"quota,omitempty"`
}

// RcloneDeleteItem identifies a single rclone file or directory for batch deletion.
type RcloneDeleteItem struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
}

// RcloneTransferSourceInput describes one source item for a cross-pane transfer job.
type RcloneTransferSourceInput struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Name  string `json:"name,omitempty"`
}

// SubmitRcloneTransferRequest launches an asynchronous transfer between node local filesystem and rclone remotes.
type SubmitRcloneTransferRequest struct {
	Direction string                      `json:"direction"` // local_to_rclone | rclone_to_local | rclone_to_rclone
	Op        string                      `json:"op,omitempty"`
	Overwrite bool                        `json:"overwrite,omitempty"`
	SourceDir string                      `json:"source_dir,omitempty"`
	DestDir   string                      `json:"dest_dir"`
	Sources   []RcloneTransferSourceInput `json:"sources"`
}

// RcloneTransferItem tracks per-entry progress inside an RcloneTransferJob.
type RcloneTransferItem struct {
	Index           int     `json:"index"`
	Name            string  `json:"name"`
	SourcePath      string  `json:"source_path"`
	DestPath        string  `json:"dest_path"`
	IsDir           bool    `json:"is_dir"`
	SizeBytes       int64   `json:"size_bytes,omitempty"`
	Stage           string  `json:"stage"` // pending | running | succeeded | failed | cancelled
	Progress        float64 `json:"progress"`
	TransferredText string  `json:"transferred_text,omitempty"`
	SpeedText       string  `json:"speed_text,omitempty"`
	ETAText         string  `json:"eta_text,omitempty"`
	Detail          string  `json:"detail,omitempty"`
	Error           string  `json:"error,omitempty"`
}

// RcloneTransferJob describes a detached node-side rclone transfer job.
type RcloneTransferJob struct {
	ID          string               `json:"id"`
	Session     string               `json:"session"`
	Direction   string               `json:"direction"`
	Op          string               `json:"op"`
	Overwrite   bool                 `json:"overwrite"`
	SourceDir   string               `json:"source_dir,omitempty"`
	DestDir     string               `json:"dest_dir"`
	Stage       string               `json:"stage"` // queued | running | succeeded | partial | failed | cancelled
	Total       int                  `json:"total"`
	Completed   int                  `json:"completed"`
	Failed      int                  `json:"failed"`
	Progress    float64              `json:"progress"`
	SpeedText   string               `json:"speed_text,omitempty"`
	ETAText     string               `json:"eta_text,omitempty"`
	CurrentItem string               `json:"current_item,omitempty"`
	PID         int                  `json:"pid,omitempty"`
	CreatedAt   string               `json:"created_at,omitempty"`
	StartedAt   string               `json:"started_at,omitempty"`
	UpdatedAt   string               `json:"updated_at,omitempty"`
	FinishedAt  string               `json:"finished_at,omitempty"`
	DurationSec int64                `json:"duration_sec"`
	Error       string               `json:"error,omitempty"`
	Items       []RcloneTransferItem `json:"items"`
}

// RcloneTransferLogsResult holds the tail log lines for a transfer job.
type RcloneTransferLogsResult struct {
	ID    string   `json:"id"`
	Lines []string `json:"lines"`
}
