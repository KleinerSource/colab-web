package jasna

// DispatchMode controls how the multi-node scheduler assigns a managed task to compute nodes.
type DispatchMode string

const (
	DispatchModeAuto   DispatchMode = "auto"
	DispatchModePool   DispatchMode = "pool"
	DispatchModePinned DispatchMode = "pinned"
)

// SplitMode controls how multiple videos in a single publish request are turned into tasks.
type SplitMode string

const (
	SplitModeSplit       SplitMode = "split"
	SplitModeSingleBatch SplitMode = "single_batch"
)

// ManagedTaskState represents the local task pool lifecycle state.
type ManagedTaskState string

const (
	StatePending     ManagedTaskState = "pending"
	StatePaused      ManagedTaskState = "paused"
	StateDispatching ManagedTaskState = "dispatching"
	StateRunning     ManagedTaskState = "running"
	StateSucceeded   ManagedTaskState = "succeeded"
	StateFailed      ManagedTaskState = "failed"
	StateCancelled   ManagedTaskState = "cancelled"
)

// TaskInputItem describes a single video input item stored locally in the central task pool.
type TaskInputItem struct {
	Source           string  `json:"source"` // url | rclone | shared_path | remote
	URL              string  `json:"url,omitempty"`
	FileName         string  `json:"file_name,omitempty"`
	RclonePath       string  `json:"rclone_path,omitempty"`
	Path             string  `json:"path,omitempty"`
	FileSizeBytes    int64   `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64 `json:"media_duration_sec,omitempty"`
	FrameCount       int64   `json:"frame_count,omitempty"`
	FPS              float64 `json:"fps,omitempty"`
	VideoWidth       int     `json:"video_width,omitempty"`
	VideoHeight      int     `json:"video_height,omitempty"`
	BitrateBps       int64   `json:"bitrate_bps,omitempty"`
}

// TaskSpec preserves the full Jasna inference, encoding, upscale, and upload configuration locally.
type TaskSpec struct {
	Mode               string `json:"mode"` // run | trial
	Model              string `json:"model"`
	ModelLabel         string `json:"model_label,omitempty"`
	OutputFormat       string `json:"output_format"`
	Codec              string `json:"codec"`
	CQ                 int    `json:"cq"`
	LTXFast            bool   `json:"ltx_fast"`
	LTXLargeCanvas     bool   `json:"ltx_large_canvas"`
	LTXOverlap         int    `json:"ltx_overlap"`
	LTXVAEEncoder      string `json:"ltx_vae_encoder"`
	LTXVAEDecoder      string `json:"ltx_vae_decoder"`
	LTXSeed            int64  `json:"ltx_seed"`
	Upscale            string `json:"upscale"`
	UpscaleHeight      int    `json:"upscale_height"`
	EncoderSettings    string `json:"encoder_settings,omitempty"`
	AutoUpload         bool   `json:"auto_upload"`
	UploadMode         string `json:"upload_mode"`
	LocalCopyDir       string `json:"local_copy_dir,omitempty"`
	UploadSuffix       string `json:"upload_suffix,omitempty"`
	DriveDest          string `json:"drive_dest,omitempty"`
	OutputPath         string `json:"output_path,omitempty"`
	OutputDir          string `json:"output_dir,omitempty"`
	OutputPattern      string `json:"output_pattern,omitempty"`
	GPUIndex           string `json:"gpu_index,omitempty"`
	CleanupStagedInput bool   `json:"cleanup_staged_input"`
}

// DispatchPolicy defines node selection constraints and automatic failover behavior.
type DispatchPolicy struct {
	Mode              DispatchMode `json:"mode"` // auto | pool | pinned
	TargetNode        string       `json:"target_node,omitempty"`
	TargetGPU         string       `json:"target_gpu,omitempty"`
	TargetKeyID       string       `json:"target_key_id,omitempty"`
	CandidateNodes    []string     `json:"candidate_nodes,omitempty"`
	AllowAutoReassign bool         `json:"allow_auto_reassign"`
	MaxRetries        int          `json:"max_retries"`
}

// TaskAttempt records one execution attempt of a ManagedTask on a specific compute node.
type TaskAttempt struct {
	Attempt      int    `json:"attempt"`
	NodeKey      string `json:"node_key"`
	NodeName     string `json:"node_name,omitempty"`
	Provider     string `json:"provider,omitempty"`
	GPUIndex     string `json:"gpu_index,omitempty"`
	KeyID        string `json:"key_id,omitempty"`
	KeyName      string `json:"key_name,omitempty"`
	RemoteTaskID string `json:"remote_task_id,omitempty"`
	StartedAt    string `json:"started_at"`
	FinishedAt   string `json:"finished_at,omitempty"`
	Status       string `json:"status"` // running | succeeded | failed | cancelled
	Error        string `json:"error,omitempty"`
	DurationSec  int64  `json:"duration_sec"`
}

// ManagedTask is the locally persisted source of truth for a published Jasna video task.
type ManagedTask struct {
	ID               string           `json:"id"`
	Title            string           `json:"title"`
	BatchID          string           `json:"batch_id,omitempty"`
	BatchName        string           `json:"batch_name,omitempty"`
	BatchIndex       int              `json:"batch_index,omitempty"`
	BatchTotal       int              `json:"batch_total,omitempty"`
	InputSource      string           `json:"input_source"` // url | rclone | shared_path | remote | batch | dir
	InputItem        *TaskInputItem   `json:"input_item,omitempty"`
	InputItems       []TaskInputItem  `json:"input_items,omitempty"`
	InputDir         string           `json:"input_dir,omitempty"`
	FileSizeBytes    int64            `json:"file_size_bytes,omitempty"`
	MediaDurationSec float64          `json:"media_duration_sec,omitempty"`
	FrameCount       int64            `json:"frame_count,omitempty"`
	FPS              float64          `json:"fps,omitempty"`
	VideoWidth       int              `json:"video_width,omitempty"`
	VideoHeight      int              `json:"video_height,omitempty"`
	BitrateBps       int64            `json:"bitrate_bps,omitempty"`
	OutputMedia      *OutputMediaInfo `json:"output_media,omitempty"`
	Spec             TaskSpec         `json:"spec"`
	Dispatch         DispatchPolicy   `json:"dispatch"`
	State            ManagedTaskState `json:"state"`
	QueueOrder       int              `json:"queue_order"`
	Priority         int              `json:"priority,omitempty"`
	WaitReason       string           `json:"wait_reason,omitempty"`
	AssignedNode     string           `json:"assigned_node,omitempty"`
	AssignedNodeName string           `json:"assigned_node_name,omitempty"`
	AssignedProvider string           `json:"assigned_provider,omitempty"`
	AssignedGPU      string           `json:"assigned_gpu,omitempty"`
	AssignedKeyID    string           `json:"assigned_key_id,omitempty"`
	AssignedKeyName  string           `json:"assigned_key_name,omitempty"`
	RemoteTaskID     string           `json:"remote_task_id,omitempty"`
	Stage            string           `json:"stage,omitempty"`
	LastStage        string           `json:"last_stage,omitempty"`
	Stages           []StageStep      `json:"stages,omitempty"`
	Progress         float64          `json:"progress"`
	StageProgress    float64          `json:"stage_progress,omitempty"`
	ProgressText     string           `json:"progress_text,omitempty"`
	NeedsConfirm     bool             `json:"needs_confirm,omitempty"`
	ConfirmPrompt    string           `json:"confirm_prompt,omitempty"`
	TmuxAlive        bool             `json:"tmux_alive"`
	OutputPath          string `json:"output_path,omitempty"`
	RemotePath          string `json:"remote_path,omitempty"`
	EffectiveUploadMode   string  `json:"effective_upload_mode,omitempty"`
	EffectiveUploadDest   string  `json:"effective_upload_dest,omitempty"`
	EffectiveUploadSuffix *string `json:"effective_upload_suffix,omitempty"`
	TotalItems          int    `json:"total_items,omitempty"`
	CompletedItems   int              `json:"completed_items,omitempty"`
	FailedItems      int              `json:"failed_items,omitempty"`
	CurrentItemIndex int              `json:"current_item_index,omitempty"`
	CurrentItemName  string           `json:"current_item_name,omitempty"`
	Items            []TaskItemStatus `json:"items,omitempty"`
	Resumable        bool             `json:"resumable,omitempty"`
	HasResumeCache   bool             `json:"has_resume_cache,omitempty"`
	ResumeCount      int              `json:"resume_count,omitempty"`
	RetryCount       int              `json:"retry_count,omitempty"`
	RetryAfter       string           `json:"retry_after,omitempty"`
	Error            string           `json:"error,omitempty"`
	ExitCode         int              `json:"exit_code"`
	LogExcerpt       string           `json:"log_excerpt,omitempty"`
	Attempts         []TaskAttempt    `json:"attempts,omitempty"`
	External         bool             `json:"external,omitempty"`
	CreatedAt        string           `json:"created_at"`
	QueuedAt         string           `json:"queued_at,omitempty"`
	DispatchedAt     string           `json:"dispatched_at,omitempty"`
	StartedAt        string           `json:"started_at,omitempty"`
	JasnaStartedAt   string           `json:"jasna_started_at,omitempty"`
	UpdatedAt        string           `json:"updated_at"`
	FinishedAt       string           `json:"finished_at,omitempty"`
	DurationSec      int64            `json:"duration_sec"`
}

// NodeScheduleCandidate describes live readiness, configuration completeness, slot availability, and score for a compute node.
type NodeScheduleCandidate struct {
	NodeKey           string      `json:"node_key"`
	Name              string      `json:"name"`
	Provider          string      `json:"provider"`
	AccountID         string      `json:"account_id,omitempty"`
	AccountName       string      `json:"account_name,omitempty"`
	AccountColor      string      `json:"account_color,omitempty"`
	Status            string      `json:"status"`
	Online            bool        `json:"online"`
	OverviewReady     bool        `json:"overview_ready"`
	JasnaInstalled    bool        `json:"jasna_installed"`
	JasnaVersion      string      `json:"jasna_version,omitempty"`
	Activated         bool        `json:"activated"`
	ActivatedKeyIDs   []string    `json:"activated_key_ids,omitempty"`
	ActivatedKeyNames []string    `json:"activated_key_names,omitempty"`
	LegacyActivated   bool        `json:"legacy_activated,omitempty"`
	KeyBlockedReason  string      `json:"key_blocked_reason,omitempty"`
	WorkerVersion     string      `json:"worker_version,omitempty"`
	SupportsStaging    bool        `json:"supports_staging"`
	DeployBusy         bool        `json:"deploy_busy"`
	DeployStage        string      `json:"deploy_stage,omitempty"`
	DeployStep         string      `json:"deploy_step,omitempty"`
	DeployProgress     float64     `json:"deploy_progress,omitempty"`
	DeployProgressText string      `json:"deploy_progress_text,omitempty"`
	DeployError        string      `json:"deploy_error,omitempty"`
	DeployNeedsConfirm bool        `json:"deploy_needs_confirm,omitempty"`
	RcloneInstalled    bool                    `json:"rclone_installed"`
	RcloneReady        bool                    `json:"rclone_ready"`
	RcloneQuota        *RcloneQuota            `json:"rclone_quota,omitempty"`
	StorageTargets     []StorageTargetCapacity `json:"storage_targets,omitempty"`
	DriveMounted       bool                    `json:"drive_mounted"`
	AutoUpload         bool                    `json:"auto_upload"`
	UploadMode         string                  `json:"upload_mode,omitempty"`
	DiskUsedGB        float64         `json:"disk_used_gb,omitempty"`
	DiskTotalGB       float64         `json:"disk_total_gb,omitempty"`
	DiskFreeGB        float64         `json:"disk_free_gb"`
	Disks             []DiskMountInfo `json:"disks,omitempty"`
	WorkDir           string          `json:"work_dir,omitempty"`
	DownloadDir       string      `json:"download_dir,omitempty"`
	OutputDir         string      `json:"output_dir,omitempty"`
	GPUCount          int         `json:"gpu_count"`
	GPUs              []GPUStatus `json:"gpus,omitempty"`
	BusyGPUs          []string    `json:"busy_gpus,omitempty"`
	ActiveSlots       int         `json:"active_slots"`
	InFlightSlots     int         `json:"in_flight_slots"`
	AutoDispatchLimit int         `json:"auto_dispatch_limit"`
	MaxConcurrent     int         `json:"max_concurrent"`
	FreeSlots         int         `json:"free_slots"`
	RunningTaskCount  int         `json:"running_task_count,omitempty"`
	RunningTaskLabel  string      `json:"running_task_label,omitempty"`
	EligibleForRun           bool     `json:"eligible_for_run"`
	EligibleForTrial         bool     `json:"eligible_for_trial"`
	DispatchDisabled         bool     `json:"dispatch_disabled,omitempty"`
	IneligibleReasons        []string `json:"ineligible_reasons,omitempty"`
	LicenseCooldownUntil     string   `json:"license_cooldown_until,omitempty"`
	ColabDeviceType          string   `json:"colab_device_type,omitempty"`
	ColabRemainingHours      *float64 `json:"colab_remaining_hours,omitempty"`
	ColabDispatchMinHours    float64  `json:"colab_dispatch_min_hours,omitempty"`
	ColabDispatchMinMinutes  int      `json:"colab_dispatch_min_minutes,omitempty"`
	ColabDispatchBlocked     bool     `json:"colab_dispatch_blocked,omitempty"`
	ColabDispatchBlockReason string   `json:"colab_dispatch_block_reason,omitempty"`
	Score                    float64  `json:"score"`
}

// TaskPoolSummary aggregates counts across the local task pool and online compute nodes.
type TaskPoolSummary struct {
	Total       int `json:"total"`
	Pending     int `json:"pending"`
	Paused      int `json:"paused"`
	Dispatching int `json:"dispatching"`
	Running     int `json:"running"`
	Succeeded   int `json:"succeeded"`
	Failed      int `json:"failed"`
	Cancelled   int `json:"cancelled"`
	ReadyNodes  int `json:"ready_nodes"`
	TotalNodes  int `json:"total_nodes"`
	FreeSlots   int `json:"free_slots"`
}

// TaskPoolSnapshot is returned by GET /api/jasna/tasks and pushed via global SSE `task_pool`.
type TaskPoolSnapshot struct {
	Tasks     []ManagedTask           `json:"tasks"`
	Summary   TaskPoolSummary         `json:"summary"`
	Nodes     []NodeScheduleCandidate `json:"nodes"`
	UpdatedAt string                  `json:"updated_at"`
}

// PublishTasksRequest creates one or more locally persisted tasks with node dispatch rules.
type PublishTasksRequest struct {
	Title              string          `json:"title,omitempty"`
	BatchName          string          `json:"batch_name,omitempty"`
	SplitMode          SplitMode       `json:"split_mode,omitempty"` // split | single_batch
	InputSource        string          `json:"input_source"`         // url | rclone | shared_path | remote | batch | dir
	URLs               []string        `json:"urls,omitempty"`
	Inputs             []TaskInputItem `json:"inputs,omitempty"`
	InputPath          string          `json:"input_path,omitempty"`
	InputPaths         []string        `json:"input_paths,omitempty"`
	InputDir           string          `json:"input_dir,omitempty"`
	Mode               string          `json:"mode"`
	Model              string          `json:"model"`
	OutputFormat       string          `json:"output_format,omitempty"`
	Codec              string          `json:"codec,omitempty"`
	CQ                 int             `json:"cq,omitempty"`
	LTXFast            *bool           `json:"ltx_fast,omitempty"`
	LTXLargeCanvas     *bool           `json:"ltx_large_canvas,omitempty"`
	LTXOverlap         int             `json:"ltx_overlap,omitempty"`
	LTXVAEEncoder      string          `json:"ltx_vae_encoder,omitempty"`
	LTXVAEDecoder      string          `json:"ltx_vae_decoder,omitempty"`
	LTXSeed            int64           `json:"ltx_seed,omitempty"`
	Upscale            string          `json:"upscale,omitempty"`
	UpscaleHeight      int             `json:"upscale_height,omitempty"`
	EncoderSettings    *string         `json:"encoder_settings,omitempty"`
	AutoUpload         *bool           `json:"auto_upload,omitempty"`
	UploadMode         string          `json:"upload_mode,omitempty"`
	LocalCopyDir       string          `json:"local_copy_dir,omitempty"`
	UploadSuffix       *string         `json:"upload_suffix,omitempty"`
	DriveDest          string          `json:"drive_dest,omitempty"`
	OutputPath         string          `json:"output_path,omitempty"`
	OutputDir          string          `json:"output_dir,omitempty"`
	OutputPattern      string          `json:"output_pattern,omitempty"`
	CleanupStagedInput *bool           `json:"cleanup_staged_input,omitempty"`
	Dispatch           DispatchPolicy  `json:"dispatch"`
}

// SkippedDuplicateItem describes a single requested video/directory skipped during task publish because an identical active task or duplicate input already existed.
type SkippedDuplicateItem struct {
	Name           string `json:"name"`
	Source         string `json:"source"`
	Input          string `json:"input"`
	Reason         string `json:"reason"`
	ExistingTaskID string `json:"existing_task_id,omitempty"`
	ExistingState  string `json:"existing_state,omitempty"`
}

// PublishTasksResponse returns the newly created ManagedTask records and current pool snapshot.
type PublishTasksResponse struct {
	Tasks             []ManagedTask          `json:"tasks"`
	BatchID           string                 `json:"batch_id,omitempty"`
	SkippedDuplicates int                    `json:"skipped_duplicates,omitempty"`
	SkippedItems      []SkippedDuplicateItem `json:"skipped_items,omitempty"`
	Snapshot          TaskPoolSnapshot       `json:"snapshot"`
}

// UpdateManagedTaskRequest edits mutable scheduling/spec fields on a non-active task.
type UpdateManagedTaskRequest struct {
	Title    *string         `json:"title,omitempty"`
	Priority *int            `json:"priority,omitempty"`
	Dispatch *DispatchPolicy `json:"dispatch,omitempty"`
	Spec     *TaskSpec       `json:"spec,omitempty"`
}

// RetryManagedTaskRequest either resumes in-place on the original node or re-queues for multi-node dispatch.
type RetryManagedTaskRequest struct {
	Mode     string          `json:"mode,omitempty"` // redispatch | resume_in_place
	Dispatch *DispatchPolicy `json:"dispatch,omitempty"`
}

// DispatchNowRequest optionally pins a target node/GPU before forcing immediate scheduling evaluation.
type DispatchNowRequest struct {
	TargetNode string `json:"target_node,omitempty"`
	TargetGPU  string `json:"target_gpu,omitempty"`
}
