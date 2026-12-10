export type NavTab =
  | 'dashboard'
  | 'devices'
  | 'accounts'
  | 'jasna'
  | 'workbench'
  | 'files'
  | 'terminal'
  | 'packages'
  | 'history'
  | 'logs'
  | 'settings';

export type AccountColor = 'amber' | 'sky' | 'emerald' | 'violet' | 'rose' | 'cyan' | 'indigo' | 'orange';

export type SubscriptionTier = 'free' | 'paid' | 'pro' | 'pro_plus' | string;

export type SubscriptionTierSource = 'public_api' | 'gapi' | 'ccu_info' | string;

export type NodeProvider = 'local' | 'ssh' | 'colab';

export type WizardSource = 'local' | 'ssh' | 'colab';

export type UploadMode = 'none' | 'local_dir' | 'rclone' | 'drive_mount';

export interface NodeCapabilities {
  can_exec_notebook?: boolean;
  can_stop?: boolean;
  can_restart_kernel?: boolean;
  supports_terminal: boolean;
  supports_files: boolean;
  supports_jasna: boolean;
  supports_multi_gpu?: boolean;
  supports_stop: boolean;
  supports_restart_kernel: boolean;
  supports_packages: boolean;
  supports_drive_mount: boolean;
  supports_colab_url: boolean;
  has_runtime_limit: boolean;
}

export interface LocalNodeConfig {
  enabled: boolean;
  name: string;
  jasna_root?: string;
  work_dir?: string;
  download_dir?: string;
  output_dir?: string;
  http_proxy?: string;
  https_proxy?: string;
  no_proxy?: string;
  max_concurrent?: number;
  gpu_index?: string;
}

export interface SSHNodeConfig {
  id: string;
  name: string;
  color: AccountColor | string;
  enabled: boolean;
  host: string;
  port: number;
  user: string;
  auth_type: 'managed_key' | 'key_file' | 'private_key' | 'password' | string;
  key_path?: string;
  private_key_pem?: string;
  passphrase?: string;
  password?: string;
  host_key_policy?: 'tofu' | 'insecure' | string;
  host_fingerprint?: string;
  sudo_enabled?: boolean;
  sudo_password?: string;
  jasna_root?: string;
  work_dir?: string;
  download_dir?: string;
  output_dir?: string;
  http_proxy?: string;
  https_proxy?: string;
  no_proxy?: string;
  max_concurrent?: number;
  gpu_index?: string;
  jasna_override?: AccountJasnaOverride | null;
  notes?: string;
  created_at?: string;
  has_password?: boolean;
  has_sudo_password?: boolean;
  has_private_key?: boolean;
  has_passphrase?: boolean;
  has_rclone_config?: boolean;
}

export interface SSHTestResult {
  ok: boolean;
  host?: string;
  port?: number;
  user?: string;
  effective_user?: string;
  sudo_active?: boolean;
  os_info?: string;
  arch?: string;
  home_dir?: string;
  gpu_names?: string[];
  driver_ver?: string;
  host_fingerprint?: string;
  latency_ms?: number;
  message?: string;
  error?: string;
}

export interface PreflightCheck {
  key: string;
  label: string;
  status: 'pass' | 'warn' | 'fail' | string;
  summary: string;
  detail?: string;
  remediation_cmd?: string;
  remediation_doc?: string;
}

export interface GPUDeviceInfo {
  index: number;
  name: string;
  driver_version: string;
  mem_used_mb: number;
  mem_total_mb: number;
  util_percent: number;
  temp_c: number;
  power_w: number;
}

export interface PreflightReport {
  session?: string;
  node_key?: string;
  provider?: string;
  os_id: string;
  os_version: string;
  os_pretty_name: string;
  kernel: string;
  arch: string;
  is_colab: boolean;
  is_container: boolean;
  package_manager: string;
  username: string;
  is_root: boolean;
  has_sudo: boolean;
  passwordless_sudo: boolean;
  can_auto_install_dep: boolean;
  gpus: GPUDeviceInfo[];
  driver_version?: string;
  driver_major: number;
  libcuda_ok: boolean;
  nvenc_codecs?: string[];
  missing_deps?: string[];
  jasna_root: string;
  work_dir: string;
  disk_free_gb: number;
  disk_total_gb: number;
  github_reachable: boolean;
  latest_release_tag?: string;
  jasna_installed: boolean;
  jasna_version?: string;
  activated: boolean;
  weights_model?: string;
  weights_branch?: string;
  weights_ready?: boolean;
  weights_present?: string[];
  weights_missing?: string[];
  weights_partial?: string[];
  rclone_installed?: boolean;
  rclone_version?: string;
  rclone_bin_path?: string;
  rclone_configured?: boolean;
  rclone_remotes?: string[];
  ready_to_deploy: boolean;
  ready_to_run: boolean;
  checks: PreflightCheck[];
  checked_at: string;
}

export interface AccountJasnaOverride {
  upload_mode?: UploadMode | '';
  drive_dest?: string;
  drive_mount_dir?: string;
  local_copy_dir?: string;
  rclone_config?: string;
  upload_suffix?: string | null;
}

export interface AccountSummary {
  id: string;
  name: string;
  color: AccountColor | string;
  enabled: boolean;
  auth_type: 'system_default' | 'oauth_managed' | 'adc_file' | string;
  credentials_path?: string;
  session_config_path?: string;
  email?: string;
  http_proxy?: string;
  https_proxy?: string;
  no_proxy?: string;
  alert_low_balance?: number | null;
  jasna_override?: AccountJasnaOverride | null;
  notes?: string;
  created_at?: string;
  is_default: boolean;
  effective_auth_mode: string;
  session_file_path: string;
  credentials_set: boolean;
  rclone_config_set: boolean;
  effective_alert_low_balance: number;
  healthy?: boolean;
  missing_scopes?: string[];
  subscription_tier?: SubscriptionTier;
  subscription_tier_source?: SubscriptionTierSource;
  eligible_gpus?: string[];
  ineligible_gpus?: string[];
  eligible_tpus?: string[];
  ineligible_tpus?: string[];
  balance?: number;
  usage_rate_hourly?: number;
  active_assignments?: number;
  low_balance_alert?: boolean;
  session_count: number;
  last_error?: string;
  last_updated_at?: string;
}

export interface AccountUsageItem {
  account_id: string;
  account_name: string;
  account_email?: string;
  account_color?: string;
  subscription_tier?: SubscriptionTier;
  subscription_tier_source?: SubscriptionTierSource;
  eligible_gpus?: string[];
  ineligible_gpus?: string[];
  eligible_tpus?: string[];
  ineligible_tpus?: string[];
  balance: number;
  usage_rate_hourly: number;
  active_assignments: number;
  estimated_hours_remaining?: number;
  low_balance_alert: boolean;
  error?: string;
  updated_at?: string;
}

export interface OAuthStartResponse {
  flow_id: string;
  auth_url: string;
  redirect_uri: string;
  scopes: string[];
  expires_at: string;
}

export interface OAuthExchangeResponse {
  account: AccountSummary;
  oauth: {
    email: string;
    scopes: string[];
    missing_scopes: string[];
    healthy: boolean;
  };
}

export interface LastExecution {
  file: string;
  cell?: string;
  time: string;
}

export interface SessionInfo {
  key?: string;
  provider?: NodeProvider | string;
  node_id?: string;
  host?: string;
  port?: number;
  user?: string;
  os_info?: string;
  arch?: string;
  work_dir?: string;
  jasna_root?: string;
  download_dir?: string;
  output_dir?: string;
  gpu_count?: number;
  connection_error?: string;
  capabilities?: NodeCapabilities;
  account_id?: string;
  account_name?: string;
  account_email?: string;
  account_color?: string;
  rclone_configured?: boolean;
  rclone_quota?: RcloneQuota;
  storage_targets?: StorageTargetCapacity[];
  name: string;
  endpoint: string;
  hardware: string;
  accelerator: string;
  shape: string;
  variant: string;
  status: string;
  running?: string;
  last_execution?: LastExecution;
  kernel_id?: string;
  session_id?: string;
  token_expires_at?: string;
  colab_kernel_status?: 'BUSY' | 'STARTING' | 'IDLE' | 'NO_KERNEL' | 'UNKNOWN' | string;
  colab_kernel_last_activity?: string;
  colab_kernel_connections?: number;
  colab_status_source?: 'runtime_api' | 'cli_local' | string;
  created_at?: string;
  account_subscription_tier?: SubscriptionTier;
  max_runtime_hours?: number;
  is_orphan: boolean;
  connect_url: string;
}

export interface UsageInfo {
  account_id?: string;
  account_name?: string;
  account_email?: string;
  account_color?: string;
  subscription_tier?: SubscriptionTier;
  subscription_tier_source?: SubscriptionTierSource;
  eligible_gpus?: string[];
  ineligible_gpus?: string[];
  eligible_tpus?: string[];
  ineligible_tpus?: string[];
  balance: number;
  usage_rate_hourly: number;
  active_assignments: number;
  estimated_hours_remaining?: number;
  low_balance_alert: boolean;
  raw?: string;
  accounts?: AccountUsageItem[];
}

export interface WhoAmIInfo {
  account_id?: string;
  account_name?: string;
  account_color?: string;
  subscription_tier?: SubscriptionTier;
  subscription_tier_source?: SubscriptionTierSource;
  eligible_gpus?: string[];
  ineligible_gpus?: string[];
  eligible_tpus?: string[];
  ineligible_tpus?: string[];
  auth_provider: string;
  email: string;
  audience: string;
  expires_in: string;
  scopes: string[];
  missing_scopes: string[];
  healthy: boolean;
  error?: string;
  hint?: string;
  fix_command?: string;
}

export interface HealthInfo {
  status: string;
  product_name?: string;
  app_version?: string;
  go_version: string;
  os: string;
  colab_enabled?: boolean;
  colab_found: boolean;
  colab_bin: string;
  cli_version: string;
  latest_version?: string;
  local_node_enabled?: boolean;
  local_node_supported?: boolean;
  ssh_node_count?: number;
  enabled_ssh_count?: number;
  auth_mode: string;
  ssh_ready: boolean;
  telegram_enabled?: boolean;
  account_count?: number;
  enabled_account_count?: number;
  colab_ready_account_count?: number;
  default_account_id?: string;
  time: string;
}

export interface GPUInfo {
  name: string;
  util_percent: number;
  mem_used_mb: number;
  mem_total_mb: number;
  temp_c: number;
  power_w: number;
}

export interface DiskMountInfo {
  mount_point: string;
  device?: string;
  fs_type?: string;
  used_gb: number;
  total_gb: number;
  free_gb: number;
  is_primary?: boolean;
}

export interface DeviceTelemetry {
  session: string;
  hostname: string;
  os_info: string;
  uptime_sec: number;
  cpu_cores: number;
  load_1m: number;
  cpu_usage_percent: number;
  ram_used_mb: number;
  ram_total_mb: number;
  disk_used_gb: number;
  disk_total_gb: number;
  disks?: DiskMountInfo[];
  python_version: string;
  cuda_version: string;
  cuda_available?: boolean;
  torch_version: string;
  torch_cuda_available: boolean;
  drive_mounted: boolean;
  rclone_configured?: boolean;
  rclone_quota?: RcloneQuota;
  storage_targets?: StorageTargetCapacity[];
  gpus: GPUInfo[];
  probe_method: string;
  collected_at: string;
}

export interface LogLine {
  seq: number;
  stream: 'stdout' | 'stderr' | 'system';
  text: string;
  timestamp: string;
}

export interface Artifact {
  name: string;
  content_type: string;
  size: number;
  url: string;
}

export interface Job {
  id: string;
  type: 'new' | 'exec' | 'install';
  account_id?: string;
  account_name?: string;
  session?: string;
  title: string;
  status: 'pending' | 'running' | 'retrying' | 'succeeded' | 'failed' | 'cancelled';
  exit_code: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  error?: string;
  hint?: string;
  artifacts: Artifact[];
  line_count: number;
  attempt?: number;
  max_retries?: number;
  auto_retry?: boolean;
  retry_interval_sec?: number;
  next_retry_at?: string;
  last_error?: string;
}

export interface JobDetail extends Job {
  logs: LogLine[];
}

export interface FileEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size?: number;
  mod_time?: string;
}

export interface FileStat {
  path: string;
  name: string;
  exists: boolean;
  is_dir: boolean;
  size: number;
  stream_via_ssh: boolean;
}

export interface SSHTunnelStatus {
  session: string;
  active: boolean;
  active_channels: number;
  connected_at?: string;
  idle_timeout_sec: number;
}

export interface PackageInfo {
  name: string;
  version: string;
}

export interface HistorySessionSummary {
  session: string;
  event_count: number;
  first_event_at?: string;
  last_event_at?: string;
  hardware?: string;
  variant?: string;
  machine_shape?: string;
  terminated: boolean;
  file_size_bytes: number;
}

export interface HistoryEvent {
  timestamp: string;
  event_type: string;
  raw: Record<string, unknown>;
}

export interface TelegramConfig {
  enabled: boolean;
  bot_token: string;
  chat_id: string;
  message_thread_id: string;
  api_base_url: string;
  silent: boolean;
  notify_device_ready: boolean;
  notify_device_fail: boolean;
  notify_retry_progress: boolean;
  notify_exec_done: boolean;
  notify_install_done: boolean;
  notify_device_stop: boolean;
  notify_low_balance: boolean;
  notify_runtime_alert: boolean;
  notify_jasna_done: boolean;
  notify_jasna_failed: boolean;
  notify_jasna_uploaded: boolean;
  notify_task_progress: boolean;
  task_progress_interval_sec?: number;
}

export interface JasnaTaskPreset {
  id: string;
  name: string;
  mode: 'run' | 'trial';
  input_source: 'remote' | 'batch' | 'dir';
  input_dir?: string;
  output_dir?: string;
  model: string;
  output_format: 'mp4' | 'mkv';
  codec: string;
  cq: number;
  ltx_fast: boolean;
  ltx_large_canvas: boolean;
  ltx_overlap: number;
  ltx_vae_encoder: string;
  ltx_vae_decoder: string;
  upscale: string;
  upscale_height: number;
  encoder_settings: string;
  auto_upload: boolean;
  upload_mode: UploadMode | string;
  upload_suffix: string;
  drive_dest: string;
  local_copy_dir?: string;
  gpu_index?: string;
}

export interface JasnaConfig {
  jasna_root: string;
  release_version: string;
  license_code: string;
  default_mode?: 'run' | 'trial';
  input_source?: 'remote' | 'batch' | 'dir';
  default_model: string;
  output_format: 'mp4' | 'mkv';
  codec: string;
  cq: number;
  ltx_fast: boolean;
  ltx_large_canvas: boolean;
  ltx_overlap: number;
  ltx_vae_encoder: string;
  ltx_vae_decoder: string;
  ltx_seed: number;
  upscale: string;
  upscale_height: number;
  encoder_settings: string;
  auto_upload: boolean;
  upload_mode: UploadMode | string;
  upload_suffix: string;
  drive_dest: string;
  drive_mount_dir: string;
  local_copy_dir?: string;
  work_dir?: string;
  output_dir?: string;
  rclone_config: string;
  drive_chunk_size: string;
  drive_transfers: number;
  max_concurrent: number;
  gpu_index?: string;
  download_dir?: string;
  download_concurrency?: number;
  auto_upgrade_worker?: boolean;
  default_dispatch_mode?: DispatchMode;
  default_split_mode?: SplitMode;
  cleanup_staged_input?: boolean;
  task_presets?: JasnaTaskPreset[];
}

export interface JasnaConfigResponse {
  config: JasnaConfig;
  license_set: boolean;
  license_masked: string;
  rclone_config_set: boolean;
}

export interface SessionJasnaConfigValues {
  work_dir: string;
  jasna_root: string;
  download_dir: string;
  output_dir: string;
  release_version: string;
  max_concurrent: number;
  gpu_index: string;
  upload_mode: string;
  local_copy_dir: string;
  upload_suffix: string;
  upload_suffix_overridden: boolean;
  drive_dest: string;
  drive_mount_dir: string;
  drive_chunk_size: string;
  drive_transfers: number;
}

export interface SessionJasnaEffectiveValues {
  work_dir: string;
  jasna_root: string;
  download_dir: string;
  output_dir: string;
  release_version: string;
  max_concurrent: number;
  gpu_index: string;
  upload_mode: string;
  local_copy_dir: string;
  upload_suffix: string;
  drive_dest: string;
  drive_mount_dir: string;
  drive_chunk_size: string;
  drive_transfers: number;
}

export interface SessionJasnaConfigResponse {
  session: string;
  provider: string;
  node_name: string;
  account_id?: string;
  account_name?: string;
  supports_drive_mount: boolean;
  supports_gpu_index: boolean;
  supports_work_dir: boolean;
  config: SessionJasnaConfigValues;
  effective: SessionJasnaEffectiveValues;
  node_rclone_config_set: boolean;
  global_rclone_config_set: boolean;
  rclone_config_set: boolean;
  rclone_remotes?: string[];
}

export interface SessionJasnaConfigUpdate {
  work_dir?: string;
  jasna_root?: string;
  download_dir?: string;
  output_dir?: string;
  release_version?: string;
  max_concurrent?: number;
  gpu_index?: string;
  upload_mode?: string;
  local_copy_dir?: string;
  upload_suffix?: string;
  clear_upload_suffix?: boolean;
  drive_dest?: string;
  drive_mount_dir?: string;
  drive_chunk_size?: string;
  drive_transfers?: number;
  rclone_config?: string;
  clear_rclone_config?: boolean;
}

export interface JasnaGPUStatus {
  index?: number;
  name: string;
  driver_version?: string;
  util_percent: number;
  mem_used_mb: number;
  mem_total_mb: number;
  temp_c: number;
  power_w: number;
}

export interface JasnaEnvStatus {
  worker_version?: string;
  active_slots?: number;
  worker_upgrade_pending?: boolean;
  worker_upgrade_mandatory?: boolean;
  worker_upgrade_blocked_reason?: string;
  os_id?: string;
  os_pretty_name?: string;
  arch?: string;
  username?: string;
  is_root?: boolean;
  is_colab?: boolean;
  work_dir?: string;
  jasna_root?: string;
  driver_major?: number;
  driver_ok?: boolean;
  libcuda_ok?: boolean;
  jasna_installed: boolean;
  jasna_version?: string;
  activated: boolean;
  activated_key_ids?: string[];
  legacy_activated?: boolean;
  rclone_installed: boolean;
  rclone_configured: boolean;
  rclone_remotes?: string[];
  rclone_quota?: RcloneQuota;
  storage_targets?: StorageTargetCapacity[];
  drive_mounted: boolean;
  install_locked: boolean;
  process_locked: boolean;
  cpu_cores?: number;
  cpu_usage_percent?: number;
  ram_used_gb?: number;
  ram_total_gb?: number;
  disk_used_gb?: number;
  disk_total_gb?: number;
  disk_free_gb: number;
  disks?: DiskMountInfo[];
  tmux_ready: boolean;
}

export interface JasnaStreamMode {
  transport: 'ssh-stream' | 'poll-fallback' | 'ssh-paused';
  interval_ms: number;
  reason?: string;
}

export type StreamConnectionState = 'connecting' | 'live' | 'reconnecting' | 'fallback' | 'paused';

export interface JasnaWorkerUpgradeResult {
  upgraded: boolean;
  worker_version: string;
  message: string;
}

export type DeployStageKey = 'runtime' | 'rclone' | 'weights';

export type WeightDownloadMethod = 'auto' | 'chunked' | 'aria2c' | 'hf_cli' | 'official';

export interface JasnaDeployStageStep {
  key: DeployStageKey | string;
  label: string;
  status: 'pending' | 'active' | 'done' | 'skipped' | 'failed';
  progress: number;
  detail?: string;
  error?: string;
  retryable?: boolean;
  updated_at?: string;
}

export interface JasnaDeployStatus {
  stage: string;
  step?: string;
  current_stage?: DeployStageKey | string;
  failed_stage?: DeployStageKey | string;
  stages?: JasnaDeployStageStep[];
  tmux_session: string;
  tab_id: string;
  tmux_alive: boolean;
  progress: number;
  progress_text?: string;
  needs_confirm?: boolean;
  confirm_prompt?: string;
  error?: string;
  started_at?: string;
  updated_at?: string;
  finished_at?: string;
  exit_code: number;
}

export interface JasnaStageStep {
  key:
    | 'downloading'
    | 'activating'
    | 'scanning'
    | 'encoding'
    | 'denoising'
    | 'processing'
    | 'upscaling'
    | 'exporting'
    | 'uploading'
    | string;
  label: string;
  status: 'pending' | 'active' | 'done' | 'failed';
  progress: number;
  detail?: string;
  speed_test?: boolean;
}

export interface OutputMediaInfo {
  file_size_bytes?: number;
  media_duration_sec?: number;
  frame_count?: number;
  fps?: number;
  video_width?: number;
  video_height?: number;
  bitrate_bps?: number;
}

export interface JasnaTaskItemStatus {
  index: number;
  input_path: string;
  output_path?: string;
  remote_path?: string;
  file_size_bytes?: number;
  media_duration_sec?: number;
  frame_count?: number;
  fps?: number;
  video_width?: number;
  video_height?: number;
  bitrate_bps?: number;
  output_media?: OutputMediaInfo;
  stage:
    | 'pending'
    | 'scanning'
    | 'encoding'
    | 'denoising'
    | 'processing'
    | 'upscaling'
    | 'exporting'
    | 'uploading'
    | 'retrying'
    | 'succeeded'
    | 'failed'
    | 'cancelled'
    | string;
  progress: number;
  detail?: string;
  error?: string;
  started_at?: string;
  finished_at?: string;
}

export interface JasnaTaskStatus {
  id: string;
  pool_task_id?: string;
  tab_id: string;
  tmux_session: string;
  session: string;
  mode: 'run' | 'trial';
  model: string;
  model_label: string;
  input_source: 'url' | 'rclone' | 'shared_path' | 'remote' | 'batch' | 'dir';
  video_url?: string;
  input_rclone_path?: string;
  input_path?: string;
  input_paths?: string[];
  input_dir?: string;
  file_size_bytes?: number;
  media_duration_sec?: number;
  frame_count?: number;
  fps?: number;
  video_width?: number;
  video_height?: number;
  bitrate_bps?: number;
  output_media?: OutputMediaInfo;
  output_path?: string;
  output_dir?: string;
  output_pattern?: string;
  work_dir?: string;
  gpu_index?: string;
  auto_upload: boolean;
  upload_mode: UploadMode | string;
  upload_suffix?: string;
  drive_dest?: string;
  local_copy_dir?: string;
  remote_path?: string;
  stage:
    | 'waiting'
    | 'queued'
    | 'downloading'
    | 'activating'
    | 'scanning'
    | 'encoding'
    | 'denoising'
    | 'processing'
    | 'upscaling'
    | 'exporting'
    | 'uploading'
    | 'retrying'
    | 'succeeded'
    | 'failed'
    | 'cancelled';
  last_stage?: string;
  stages?: JasnaStageStep[];
  progress: number;
  progress_text?: string;
  needs_confirm?: boolean;
  confirm_prompt?: string;
  tmux_alive: boolean;
  local_only?: boolean;
  total_items?: number;
  completed_items?: number;
  failed_items?: number;
  current_item_index?: number;
  current_item_name?: string;
  items?: JasnaTaskItemStatus[];
  resume_count?: number;
  resumable?: boolean;
  has_resume_cache?: boolean;
  queued_at?: string;
  queue_order?: number;
  queue_position?: number;
  key_id?: string;
  key_name?: string;
  created_at?: string;
  started_at?: string;
  updated_at?: string;
  finished_at?: string;
  duration_sec?: number;
  exit_code: number;
  error?: string;
}

export interface JasnaTmuxSession {
  name: string;
  tab_id: string;
  command: string;
  is_jasna: boolean;
  last_lines?: string;
}

export interface JasnaOverview {
  session: string;
  gpu?: JasnaGPUStatus;
  gpus?: JasnaGPUStatus[];
  env: JasnaEnvStatus;
  deploy?: JasnaDeployStatus;
  active_task?: JasnaTaskStatus;
  active_task_count?: number;
  waiting_task_count?: number;
  max_concurrent?: number;
  tasks: JasnaTaskStatus[];
  tmux_sessions: JasnaTmuxSession[];
  ssh_tunnel_active: boolean;
  ssh_channels: number;
  license_set: boolean;
  rclone_set: boolean;
  collected_at: string;
}

export interface JasnaTaskLogs {
  task_id: string;
  tmux_alive: boolean;
  stage?: string;
  progress: number;
  progress_text?: string;
  needs_confirm?: boolean;
  confirm_prompt?: string;
  log_text: string;
  pane_text?: string;
}

export interface DownloadItemStatus {
  index: number;
  url: string;
  file_name: string;
  output_path: string;
  stage: 'pending' | 'downloading' | 'succeeded' | 'failed' | 'cancelled' | string;
  progress: number;
  detail?: string;
  size_bytes?: number;
  error?: string;
}

export interface DownloadBatchStatus {
  id: string;
  tab_id: string;
  tmux_session: string;
  session: string;
  target_dir: string;
  concurrency: number;
  skip_existing: boolean;
  skip_probe: boolean;
  stage: 'queued' | 'downloading' | 'succeeded' | 'partial' | 'failed' | 'cancelled' | string;
  total: number;
  completed: number;
  failed: number;
  running: number;
  progress: number;
  tmux_alive: boolean;
  created_at?: string;
  started_at?: string;
  updated_at?: string;
  finished_at?: string;
  duration_sec: number;
  error?: string;
  items: DownloadItemStatus[];
}

export interface DownloadLogsResponse {
  batch_id: string;
  tmux_alive: boolean;
  stage?: string;
  log_text: string;
  pane_text?: string;
}

export interface NotificationRecord {
  id: string;
  event_type: string;
  title: string;
  success: boolean;
  error?: string;
  sent_at: string;
}

export interface DetectedChat {
  chat_id: string;
  type: string;
  title: string;
  username?: string;
}

export interface RuntimeAlertEvent {
  session_key: string;
  session_name: string;
  account_id: string;
  account_name: string;
  account_email?: string;
  endpoint: string;
  hardware: string;
  alert_kind: 'milestone' | 'final_countdown';
  final_lead_minutes?: number;
  milestone_hours: number;
  elapsed_sec: number;
  remaining_sec: number;
  interval_hours: number;
  max_runtime_hours?: number;
  created_at: string;
  expires_at: string;
  severity: 'info' | 'warning' | 'critical';
  triggered_at: string;
}

export interface AppConfig {
  colab_enabled?: boolean;
  colab_bin: string;
  auth_mode: 'oauth2' | 'adc';
  oauth_config_path: string;
  session_config_path: string;
  ssh_identity_path: string;
  http_proxy: string;
  https_proxy: string;
  no_proxy: string;
  alert_low_balance: number;
  runtime_alert_interval_hours: number;
  colab_runtime_hours_pro: number;
  colab_runtime_hours_pro_plus: number;
  colab_dispatch_min_remaining_minutes_pro?: Record<string, number>;
  colab_dispatch_min_remaining_minutes_pro_plus?: Record<string, number>;
  colab_auto_release_idle_devices_pro?: Record<string, boolean>;
  colab_auto_release_idle_devices_pro_plus?: Record<string, boolean>;
  colab_block_stop_when_jasna_running?: boolean;
  auto_refresh_sec: number;
  language: string;
  telegram: TelegramConfig;
  jasna?: JasnaConfig;
  local_node?: LocalNodeConfig;
  ssh_nodes?: SSHNodeConfig[];
}

export interface SettingsResponse {
  config: AppConfig;
  persisted: AppConfig;
  telegram_token_set: boolean;
  telegram_token_masked: string;
  resolved_bin: string;
  bin_found: boolean;
  session_file_path: string;
  colab_config_dir: string;
}

export interface SSHKeyInfo {
  path: string;
  pub_path: string;
  key_type: string;
  public_key: string;
  source: string;
  supported: boolean;
  note?: string;
}

export interface SSHKeyStatus {
  ready: boolean;
  active_path?: string;
  active_type?: string;
  managed_path: string;
  keys: SSHKeyInfo[];
  warning?: string;
}

export interface SSHConfigBundle {
  session: string;
  account_id?: string;
  account_name?: string;
  host_alias: string;
  ssh_config_text: string;
  cli_interactive: string;
  vscode_command: string;
  vscode_uri: string;
  key_ready: boolean;
  key_path?: string;
}

export interface DriveGuide {
  mounted: boolean;
  mount_path: string;
  check_error?: string;
  cli_command: string;
  vm_auth_command: string;
  notebook_snippet: string;
  note: string;
}

export interface DriveMountState {
  id: string;
  session: string;
  mount_path: string;
  stage: 'idle' | 'starting' | 'awaiting_auth' | 'mounting' | 'succeeded' | 'failed' | 'cancelled';
  auth_url?: string;
  output?: string;
  error?: string;
  mounted: boolean;
  updated_at: string;
}

export type LogLevel = 'success' | 'error' | 'warning' | 'info';

export type LogCategory =
  | 'device'
  | 'jasna'
  | 'download'
  | 'job'
  | 'file'
  | 'account'
  | 'alert'
  | 'telegram'
  | 'system';

export interface ActivityLogEntry {
  id: string;
  seq: number;
  timestamp: string;
  level: LogLevel;
  category: LogCategory | string;
  action?: string;
  title: string;
  detail?: string;
  account_id?: string;
  account_name?: string;
  account_color?: string;
  session?: string;
  session_name?: string;
  target_id?: string;
  target_tab?: string;
}

export interface ActivityLogCounts {
  all: number;
  success: number;
  error: number;
  warning: number;
  info: number;
}

export interface ActivityLogsResponse {
  entries: ActivityLogEntry[];
  total: number;
  has_more: boolean;
  latest_seq: number;
  last_read_seq?: number;
  read_seqs?: number[];
  counts: ActivityLogCounts;
}

export type DispatchMode = 'auto' | 'pool' | 'pinned';
export type SplitMode = 'split' | 'single_batch';
export type ManagedTaskState =
  | 'pending'
  | 'paused'
  | 'dispatching'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'cancelled';

export interface TaskInputItem {
  source: 'url' | 'rclone' | 'shared_path' | 'remote' | string;
  url?: string;
  file_name?: string;
  rclone_path?: string;
  path?: string;
  file_size_bytes?: number;
  media_duration_sec?: number;
  frame_count?: number;
  fps?: number;
  video_width?: number;
  video_height?: number;
  bitrate_bps?: number;
}

export interface TaskSpec {
  mode: 'run' | 'trial';
  model: string;
  model_label?: string;
  output_format: 'mp4' | 'mkv' | string;
  codec: string;
  cq: number;
  ltx_fast: boolean;
  ltx_large_canvas: boolean;
  ltx_overlap: number;
  ltx_vae_encoder: string;
  ltx_vae_decoder: string;
  ltx_seed: number;
  upscale: string;
  upscale_height: number;
  encoder_settings?: string;
  auto_upload: boolean;
  upload_mode: UploadMode | string;
  local_copy_dir?: string;
  upload_suffix?: string;
  drive_dest?: string;
  output_path?: string;
  output_dir?: string;
  output_pattern?: string;
  gpu_index?: string;
  cleanup_staged_input: boolean;
}

export interface DispatchPolicy {
  mode: DispatchMode;
  target_node?: string;
  target_gpu?: string;
  target_key_id?: string;
  candidate_nodes?: string[];
  allow_auto_reassign: boolean;
  max_retries: number;
}

export interface TaskAttempt {
  attempt: number;
  node_key: string;
  node_name?: string;
  provider?: string;
  gpu_index?: string;
  assigned_key_id?: string;
  assigned_key_name?: string;
  remote_task_id?: string;
  started_at: string;
  finished_at?: string;
  status: 'running' | 'succeeded' | 'failed' | 'cancelled' | string;
  error?: string;
  duration_sec: number;
}

export interface ManagedTask {
  id: string;
  title: string;
  batch_id?: string;
  batch_name?: string;
  batch_index?: number;
  batch_total?: number;
  input_source: 'url' | 'rclone' | 'shared_path' | 'remote' | 'batch' | 'dir' | string;
  input_item?: TaskInputItem;
  input_items?: TaskInputItem[];
  input_dir?: string;
  file_size_bytes?: number;
  media_duration_sec?: number;
  frame_count?: number;
  fps?: number;
  video_width?: number;
  video_height?: number;
  bitrate_bps?: number;
  output_media?: OutputMediaInfo;
  spec: TaskSpec;
  dispatch: DispatchPolicy;
  state: ManagedTaskState;
  queue_order: number;
  priority?: number;
  wait_reason?: string;
  assigned_node?: string;
  assigned_node_name?: string;
  assigned_provider?: string;
  assigned_gpu?: string;
  assigned_key_id?: string;
  assigned_key_name?: string;
  remote_task_id?: string;
  stage?: string;
  last_stage?: string;
  stages?: JasnaStageStep[];
  progress: number;
  progress_text?: string;
  needs_confirm?: boolean;
  confirm_prompt?: string;
  tmux_alive: boolean;
  output_path?: string;
  remote_path?: string;
  effective_upload_mode?: 'rclone' | 'drive_mount' | 'local_dir' | 'none' | '';
  effective_upload_dest?: string;
  effective_upload_suffix?: string;
  total_items?: number;
  completed_items?: number;
  failed_items?: number;
  current_item_index?: number;
  current_item_name?: string;
  items?: JasnaTaskItemStatus[];
  resumable?: boolean;
  has_resume_cache?: boolean;
  resume_count?: number;
  retry_count?: number;
  retry_after?: string;
  error?: string;
  exit_code: number;
  log_excerpt?: string;
  attempts?: TaskAttempt[];
  external?: boolean;
  created_at: string;
  queued_at?: string;
  dispatched_at?: string;
  started_at?: string;
  updated_at: string;
  finished_at?: string;
  duration_sec: number;
}

export interface NodeScheduleCandidate {
  node_key: string;
  name: string;
  provider: string;
  account_id?: string;
  account_name?: string;
  account_color?: string;
  status: string;
  online: boolean;
  overview_ready: boolean;
  jasna_installed: boolean;
  jasna_version?: string;
  activated: boolean;
  activated_key_ids?: string[];
  activated_key_names?: string[];
  legacy_activated?: boolean;
  key_blocked_reason?: string;
  worker_version?: string;
  supports_staging: boolean;
  deploy_busy: boolean;
  deploy_stage?: 'idle' | 'queued' | 'deploying' | 'succeeded' | 'failed' | string;
  deploy_step?: string;
  deploy_progress?: number;
  deploy_progress_text?: string;
  deploy_error?: string;
  deploy_needs_confirm?: boolean;
  rclone_installed: boolean;
  rclone_ready: boolean;
  rclone_quota?: RcloneQuota;
  storage_targets?: StorageTargetCapacity[];
  drive_mounted: boolean;
  auto_upload?: boolean;
  upload_mode?: string;
  disk_used_gb?: number;
  disk_total_gb?: number;
  disk_free_gb: number;
  disks?: DiskMountInfo[];
  work_dir?: string;
  download_dir?: string;
  output_dir?: string;
  gpu_count: number;
  gpus?: JasnaGPUStatus[];
  busy_gpus?: string[];
  active_slots: number;
  in_flight_slots: number;
  auto_dispatch_limit: number;
  max_concurrent: number;
  free_slots: number;
  running_task_count?: number;
  running_task_label?: string;
  eligible_for_run: boolean;
  eligible_for_trial: boolean;
  dispatch_disabled?: boolean;
  ineligible_reasons?: string[];
  license_cooldown_until?: string;
  colab_device_type?: string;
  colab_remaining_hours?: number;
  colab_dispatch_min_hours?: number;
  colab_dispatch_min_minutes?: number;
  colab_dispatch_blocked?: boolean;
  colab_dispatch_block_reason?: string;
  score: number;
}

export interface TaskPoolSummary {
  total: number;
  pending: number;
  paused: number;
  dispatching: number;
  running: number;
  succeeded: number;
  failed: number;
  cancelled: number;
  ready_nodes: number;
  total_nodes: number;
  free_slots: number;
}

export interface TaskPoolSnapshot {
  tasks: ManagedTask[];
  summary: TaskPoolSummary;
  nodes: NodeScheduleCandidate[];
  updated_at: string;
}

export interface PublishTasksRequest {
  title?: string;
  batch_name?: string;
  split_mode?: SplitMode;
  input_source: 'url' | 'rclone' | 'shared_path' | 'remote' | 'batch' | 'dir';
  urls?: string[];
  inputs?: TaskInputItem[];
  input_path?: string;
  input_paths?: string[];
  input_dir?: string;
  mode: 'run' | 'trial';
  model: string;
  output_format?: 'mp4' | 'mkv';
  codec?: string;
  cq?: number;
  ltx_fast?: boolean;
  ltx_large_canvas?: boolean;
  ltx_overlap?: number;
  ltx_vae_encoder?: string;
  ltx_vae_decoder?: string;
  ltx_seed?: number;
  upscale?: string;
  upscale_height?: number;
  encoder_settings?: string;
  auto_upload?: boolean;
  upload_mode?: UploadMode | string;
  local_copy_dir?: string;
  upload_suffix?: string;
  drive_dest?: string;
  output_path?: string;
  output_dir?: string;
  output_pattern?: string;
  cleanup_staged_input?: boolean;
  dispatch: DispatchPolicy;
}

export interface SkippedDuplicateItem {
  name: string;
  source: string;
  input: string;
  reason: string;
  existing_task_id?: string;
  existing_state?: string;
}

export interface PublishTasksResponse {
  tasks: ManagedTask[];
  batch_id?: string;
  skipped_duplicates?: number;
  skipped_items?: SkippedDuplicateItem[];
  snapshot: TaskPoolSnapshot;
}

export interface BatchDeployRequest {
  nodes: string[];
  update?: boolean;
  apply_config?: boolean;
  work_dir?: string;
  jasna_root?: string;
  download_dir?: string;
  output_dir?: string;
  upload_mode?: 'none' | 'local_dir' | 'rclone' | '';
  local_copy_dir?: string;
  release_version?: string;
  max_concurrent?: number;
  auto_upgrade_worker?: boolean;
  download_weights?: boolean;
  weight_download_method?: WeightDownloadMethod;
  sync_rclone_config?: boolean;
  rclone_config?: string;
  auto_activate?: boolean;
  preferred_key_ids?: string[];
}

export interface BatchDeployNodeResult {
  node_key: string;
  name?: string;
  ok: boolean;
  stage?: string;
  message?: string;
  error?: string;
}

export interface BatchDeployResponse {
  total: number;
  started: number;
  succeeded: number;
  failed: number;
  queued?: boolean;
  results: BatchDeployNodeResult[];
  key_allocation_plan?: JasnaKeyAllocationPlanItem[];
}

export interface RcloneQuota {
  remote: string;
  total_bytes: number;
  used_bytes: number;
  free_bytes: number;
  trashed_bytes: number;
  other_bytes?: number;
  has_quota: boolean;
  updated_at?: string;
  error?: string;
}

export interface StorageTargetCapacity {
  kind: 'rclone' | 'drive_mount' | 'local_dir' | string;
  label: string;
  target: string;
  mount_point?: string;
  total_bytes: number;
  used_bytes: number;
  free_bytes: number;
  has_quota: boolean;
  is_active?: boolean;
  updated_at?: string;
}

export interface RcloneEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  mod_time?: string;
  mime_type?: string;
}

export interface RcloneRemoteDetail {
  name: string;
  type: string;
  provider?: string;
  label: string;
  fields?: Record<string, string>;
}

export interface UpsertRcloneRemoteRequest {
  original_name?: string;
  name: string;
  type: string;
  provider?: string;
  fields: Record<string, string>;
}

export interface RenderRcloneSectionRequest {
  existing_content?: string;
  original_name?: string;
  name: string;
  type: string;
  provider?: string;
  fields: Record<string, string>;
}

export interface RenderRcloneSectionResponse {
  ok: boolean;
  remote: string;
  content: string;
  remotes: string[];
  remote_details: RcloneRemoteDetail[];
}

export interface StartRcloneOAuthRequest {
  type: string;
  client_id?: string;
  client_secret?: string;
  scope?: string;
  hostname?: string;
}

export interface StartRcloneOAuthResponse {
  ok: boolean;
  flow_id: string;
  type: string;
  auth_url: string;
  local_auth_url?: string;
  state?: string;
  expires_in_sec: number;
}

export interface CompleteRcloneOAuthRequest {
  flow_id: string;
  callback_url?: string;
  original_name?: string;
  name: string;
  type: string;
  provider?: string;
  fields?: Record<string, string>;
  test?: boolean;
}

export interface CompleteRcloneOAuthResponse {
  ok: boolean;
  remote: string;
  config: NodeRcloneConfigResponse;
  test_ok: boolean;
  test_message?: string;
}

export interface RcloneListResult {
  remote: string;
  path: string;
  default_path?: string;
  remotes?: string[];
  remote_details?: RcloneRemoteDetail[];
  exists: boolean;
  entries: RcloneEntry[];
  quota?: RcloneQuota;
}

export interface NodeRcloneConfigResponse {
  exists: boolean;
  path?: string;
  content: string;
  remotes?: string[];
  remote_details?: RcloneRemoteDetail[];
}

export type RcloneTransferDirection = 'local_to_rclone' | 'rclone_to_local' | 'rclone_to_rclone';
export type RcloneTransferOp = 'copy' | 'move';
export type RcloneTransferStage = 'queued' | 'running' | 'succeeded' | 'partial' | 'failed' | 'cancelled';

export interface RcloneTransferSourceInput {
  path: string;
  is_dir: boolean;
  name?: string;
}

export interface SubmitRcloneTransferRequest {
  direction: RcloneTransferDirection;
  op?: RcloneTransferOp;
  overwrite?: boolean;
  source_dir?: string;
  dest_dir: string;
  sources: RcloneTransferSourceInput[];
}

export interface RcloneTransferItem {
  index: number;
  name: string;
  source_path: string;
  dest_path: string;
  is_dir: boolean;
  size_bytes?: number;
  stage: 'pending' | 'running' | 'succeeded' | 'failed' | 'cancelled';
  progress: number;
  transferred_text?: string;
  speed_text?: string;
  eta_text?: string;
  detail?: string;
  error?: string;
}

export interface RcloneTransferJob {
  id: string;
  session: string;
  direction: RcloneTransferDirection;
  op: RcloneTransferOp;
  overwrite: boolean;
  source_dir?: string;
  dest_dir: string;
  stage: RcloneTransferStage;
  total: number;
  completed: number;
  failed: number;
  progress: number;
  speed_text?: string;
  eta_text?: string;
  current_item?: string;
  pid?: number;
  created_at?: string;
  started_at?: string;
  updated_at?: string;
  finished_at?: string;
  duration_sec: number;
  error?: string;
  items: RcloneTransferItem[];
}

export interface RcloneTransferLogs {
  id: string;
  lines: string[];
}

export interface SharedFileClipboard {
  source: 'local' | 'rclone';
  op: 'copy' | 'cut';
  sourceDir: string;
  items: { path: string; name: string; is_dir: boolean }[];
}

export interface JasnaKeyNodeUsage {
  node_key: string;
  node_name: string;
  online: boolean;
  active_processes: number;
  in_flight_slots: number;
  cooldown_slots?: number;
  cooldown_until?: string;
  activated_at?: string;
}

export type JasnaKeyState = 'available' | 'busy' | 'full' | 'cooldown' | 'disabled' | string;

export interface JasnaKeyStatus {
  id: string;
  name: string;
  masked_code: string;
  code_fingerprint: string;
  enabled: boolean;
  notes?: string;
  max_slots: number;
  external_used_slots?: number;
  active_processes: number;
  in_flight_slots: number;
  cooldown_slots?: number;
  cooldown_until?: string;
  limit_blocked_until?: string;
  limit_blocked_reason?: string;
  active_devices: number;
  free_process_slots: number;
  free_device_slots: number;
  status: JasnaKeyState;
  nodes: JasnaKeyNodeUsage[];
  created_at: string;
  updated_at: string;
  last_used_at?: string;
}

export interface JasnaKeyPoolSummary {
  total_keys: number;
  enabled_keys: number;
  total_process_capacity: number;
  active_processes: number;
  free_process_slots: number;
  total_device_capacity: number;
  active_devices: number;
  free_device_slots: number;
  unactivated_online_nodes: number;
}

export interface JasnaKeysSnapshot {
  keys: JasnaKeyStatus[];
  summary: JasnaKeyPoolSummary;
  updated_at: string;
}

export interface CreateJasnaKeyInput {
  name?: string;
  license_code: string;
  enabled?: boolean;
  max_slots?: number;
  notes?: string;
}

export interface UpdateJasnaKeyInput {
  name?: string;
  license_code?: string;
  enabled?: boolean;
  max_slots?: number;
  notes?: string;
}

export interface BatchCreateJasnaKeysItemResult {
  index: number;
  name: string;
  status: 'created' | 'duplicate' | 'invalid' | string;
  message?: string;
  key?: JasnaKeyStatus;
}

export interface BatchCreateJasnaKeysResponse {
  created: number;
  duplicates: number;
  invalid: number;
  results: BatchCreateJasnaKeysItemResult[];
  snapshot: JasnaKeysSnapshot;
}

export interface JasnaActivateRequest {
  key_id?: string;
  license_code?: string;
  save_to_manager?: boolean;
  key_name?: string;
  key_max_slots?: number;
}

export interface JasnaActivateResponse {
  ok: boolean;
  output: string;
  key_id?: string;
  key_name?: string;
  masked_code?: string;
}

export interface JasnaKeyAllocationPlanItem {
  node_key: string;
  node_name: string;
  key_id?: string;
  key_name?: string;
  action: 'activate' | 'skip_already_activated' | 'skip_quota_exceeded' | string;
  reason?: string;
}

export interface BatchActivateJasnaKeysRequest {
  nodes: string[];
  preferred_key_ids?: string[];
  assignments?: Record<string, string>;
  include_already_activated?: boolean;
  dry_run?: boolean;
}

export interface BatchActivateJasnaKeysNodeResult {
  node_key: string;
  node_name: string;
  key_id?: string;
  key_name?: string;
  masked_code?: string;
  status: 'activated' | 'skipped' | 'failed' | string;
  message?: string;
}

export interface BatchActivateJasnaKeysResponse {
  total: number;
  activated: number;
  skipped: number;
  failed: number;
  plan?: JasnaKeyAllocationPlanItem[];
  results: BatchActivateJasnaKeysNodeResult[];
  snapshot: JasnaKeysSnapshot;
}
