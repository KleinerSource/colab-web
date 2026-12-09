import type {
  AccountJasnaOverride,
  AccountSummary,
  ActivityLogEntry,
  ActivityLogsResponse,
  AppConfig,
  BatchActivateJasnaKeysRequest,
  BatchActivateJasnaKeysResponse,
  BatchCreateJasnaKeysResponse,
  BatchDeployRequest,
  BatchDeployResponse,
  CreateJasnaKeyInput,
  DetectedChat,
  DeviceTelemetry,
  DispatchPolicy,
  DriveGuide,
  DriveMountState,
  DownloadBatchStatus,
  DownloadLogsResponse,
  FileEntry,
  FileStat,
  HealthInfo,
  HistoryEvent,
  HistorySessionSummary,
  JasnaActivateRequest,
  JasnaActivateResponse,
  JasnaConfig,
  JasnaConfigResponse,
  JasnaDeployStatus,
  JasnaKeyStatus,
  JasnaKeysSnapshot,
  JasnaOverview,
  JasnaStreamMode,
  JasnaWorkerUpgradeResult,
  JasnaTaskLogs,
  JasnaTaskStatus,
  UpdateJasnaKeyInput,
  Job,
  JobDetail,
  LocalNodeConfig,
  LogLine,
  ManagedTask,
  NodeRcloneConfigResponse,
  NodeScheduleCandidate,
  NotificationRecord,
  OAuthExchangeResponse,
  OAuthStartResponse,
  PackageInfo,
  PreflightReport,
  PublishTasksRequest,
  PublishTasksResponse,
  RcloneListResult,
  CompleteRcloneOAuthRequest,
  CompleteRcloneOAuthResponse,
  RcloneQuota,
  RcloneTransferJob,
  RcloneTransferLogs,
  RenderRcloneSectionRequest,
  RenderRcloneSectionResponse,
  RuntimeAlertEvent,
  StartRcloneOAuthRequest,
  StartRcloneOAuthResponse,
  SessionInfo,
  SessionJasnaConfigResponse,
  SessionJasnaConfigUpdate,
  SettingsResponse,
  SSHConfigBundle,
  SSHKeyStatus,
  SSHNodeConfig,
  SSHTestResult,
  SSHTunnelStatus,
  StreamConnectionState,
  SubmitRcloneTransferRequest,
  TaskPoolSnapshot,
  TaskSpec,
  TelegramConfig,
  UploadMode,
  UpsertRcloneRemoteRequest,
  UsageInfo,
  WhoAmIInfo,
} from '../types';

export class ApiError extends Error {
  status: number;
  hint?: string;
  constructor(message: string, status: number, hint?: string) {
    super(message);
    this.status = status;
    this.hint = hint;
  }
}

const TOKEN_STORAGE_KEY = 'colab_web_token';

function getSavedToken(): string {
  return localStorage.getItem(TOKEN_STORAGE_KEY) || '';
}

export function saveToken(token: string): void {
  if (token) {
    localStorage.setItem(TOKEN_STORAGE_KEY, token);
  } else {
    localStorage.removeItem(TOKEN_STORAGE_KEY);
  }
}

function buildHeaders(extra?: HeadersInit): Headers {
  const h = new Headers(extra);
  const token = getSavedToken();
  if (token) {
    h.set('Authorization', `Bearer ${token}`);
  }
  return h;
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    ...init,
    headers: buildHeaders(init?.headers),
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    let hint: string | undefined;
    try {
      const body = await res.json();
      if (body.error) msg = body.error;
      if (body.hint) hint = body.hint;
    } catch {
      // ignore non-json error
    }
    throw new ApiError(msg, res.status, hint);
  }
  return res.json() as Promise<T>;
}

export const api = {
  authStatus: () => request<{ required: boolean; authenticated: boolean }>('/api/auth/status'),
  authVerify: (token: string) =>
    request<{ authenticated: boolean }>('/api/auth/verify', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    }),

  health: () => request<HealthInfo>('/api/health'),
  usage: (force = false, account?: string) => {
    const qs = new URLSearchParams();
    if (force) qs.set('force', '1');
    if (account && account !== 'all') qs.set('account', account);
    const suffix = qs.toString();
    return request<UsageInfo>(`/api/usage${suffix ? `?${suffix}` : ''}`);
  },
  whoami: (force = false, account?: string) => {
    const qs = new URLSearchParams();
    if (force) qs.set('force', '1');
    if (account && account !== 'all') qs.set('account', account);
    const suffix = qs.toString();
    return request<WhoAmIInfo>(`/api/whoami${suffix ? `?${suffix}` : ''}`);
  },
  checkUpdate: () => request<{ cli_version: string; latest_version?: string; update_available: boolean; message?: string }>('/api/update/check', { method: 'POST' }),
  systemLogs: (lines = 200, q = '') =>
    request<{ lines: string[]; count: number }>(`/api/system/logs?lines=${lines}&q=${encodeURIComponent(q)}`),
  listActivityLogs: (params?: {
    level?: string;
    category?: string;
    account?: string;
    session?: string;
    q?: string;
    before_seq?: number;
    limit?: number;
  }) => {
    const qs = new URLSearchParams();
    if (params?.level && params.level !== 'all') qs.set('level', params.level);
    if (params?.category && params.category !== 'all') qs.set('category', params.category);
    if (params?.account && params.account !== 'all') qs.set('account', params.account);
    if (params?.session) qs.set('session', params.session);
    if (params?.q) qs.set('q', params.q);
    if (params?.before_seq) qs.set('before_seq', String(params.before_seq));
    if (params?.limit) qs.set('limit', String(params.limit));
    const suffix = qs.toString();
    return request<ActivityLogsResponse>(`/api/logs${suffix ? `?${suffix}` : ''}`);
  },
  clearActivityLogs: (params?: { level?: string; category?: string; account?: string }) => {
    const qs = new URLSearchParams();
    if (params?.level && params.level !== 'all') qs.set('level', params.level);
    if (params?.category && params.category !== 'all') qs.set('category', params.category);
    if (params?.account && params.account !== 'all') qs.set('account', params.account);
    const suffix = qs.toString();
    return request<{
      deleted: number;
      remaining: number;
      latest_seq?: number;
      last_read_seq?: number;
      read_seqs?: number[];
    }>(
      `/api/logs${suffix ? `?${suffix}` : ''}`,
      {
        method: 'DELETE',
      }
    );
  },
  markActivityLogsRead: (seq?: number, single?: boolean) => {
    const payload =
      single && seq && seq > 0
        ? { seq, single: true }
        : seq && seq > 0
        ? { seq }
        : {};
    return request<{ last_read_seq: number; latest_seq: number; read_seqs?: number[] }>('/api/logs/read', {
      method: 'POST',
      body: JSON.stringify(payload),
    });
  },
  exportActivityLogsUrl: (
    format: 'txt' | 'json',
    params?: { level?: string; category?: string; account?: string; q?: string }
  ) => {
    const qs = new URLSearchParams({ format });
    if (params?.level && params.level !== 'all') qs.set('level', params.level);
    if (params?.category && params.category !== 'all') qs.set('category', params.category);
    if (params?.account && params.account !== 'all') qs.set('account', params.account);
    if (params?.q) qs.set('q', params.q);
    const token = getSavedToken();
    if (token) qs.set('token', token);
    return `/api/logs/export?${qs.toString()}`;
  },

  listAccounts: () =>
    request<{ accounts: AccountSummary[]; default_account_id: string }>('/api/accounts'),
  createAccount: (payload: {
    name: string;
    color?: string;
    auth_type?: 'adc_file';
    credentials_json?: string;
    credentials_path?: string;
    email?: string;
    http_proxy?: string;
    https_proxy?: string;
    no_proxy?: string;
    alert_low_balance?: number | null;
    jasna_override?: AccountJasnaOverride | null;
    notes?: string;
    set_default?: boolean;
  }) =>
    request<{ account: AccountSummary }>('/api/accounts', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  updateAccount: (
    id: string,
    payload: {
      name?: string;
      color?: string;
      enabled?: boolean;
      email?: string;
      http_proxy?: string;
      https_proxy?: string;
      no_proxy?: string;
      alert_low_balance?: number | null;
      clear_alert_low_balance?: boolean;
      jasna_override?: AccountJasnaOverride | null;
      clear_jasna_override?: boolean;
      clear_rclone_config?: boolean;
      notes?: string;
      credentials_json?: string;
      credentials_path?: string;
    }
  ) =>
    request<{ account: AccountSummary }>(`/api/accounts/${encodeURIComponent(id)}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deleteAccount: (id: string) =>
    request<{ deleted: string; default_account_id: string }>(`/api/accounts/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  setDefaultAccount: (id: string) =>
    request<{ default_account_id: string }>(`/api/accounts/${encodeURIComponent(id)}/default`, {
      method: 'POST',
    }),
  refreshAccount: (id: string) =>
    request<{ account: AccountSummary }>(`/api/accounts/${encodeURIComponent(id)}/refresh`, {
      method: 'POST',
    }),
  startAccountOAuth: (payload?: { account_id?: string; http_proxy?: string; https_proxy?: string }) =>
    request<OAuthStartResponse>('/api/accounts/oauth/start', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload || {}),
    }),
  exchangeAccountOAuth: (payload: {
    flow_id: string;
    code: string;
    account_id?: string;
    name?: string;
    color?: string;
    http_proxy?: string;
    https_proxy?: string;
    no_proxy?: string;
    alert_low_balance?: number | null;
    jasna_override?: AccountJasnaOverride | null;
    notes?: string;
    set_default?: boolean;
  }) =>
    request<OAuthExchangeResponse>('/api/accounts/oauth/exchange', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  testAccountProxy: (id: string, override?: { http_proxy?: string; https_proxy?: string }) =>
    request<{ ok: boolean; status?: number; latency_ms: number; proxy?: string; error?: string }>(
      `/api/accounts/${encodeURIComponent(id)}/test-proxy`,
      {
        method: 'POST',
        ...(override
          ? {
              headers: { 'Content-Type': 'application/json' },
              body: JSON.stringify(override),
            }
          : {}),
      }
    ),

  getLocalNode: () =>
    request<{
      node: LocalNodeConfig;
      supported: boolean;
      host_os: string;
      host_arch: string;
      node_key: string;
      resolved_dir?: string;
    }>('/api/nodes/local'),
  updateLocalNode: (cfg: LocalNodeConfig) =>
    request<{ node: LocalNodeConfig; supported: boolean; host_os: string; node_key: string }>('/api/nodes/local', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(cfg),
    }),
  listSSHNodes: () => request<{ nodes: SSHNodeConfig[] }>('/api/nodes/ssh'),
  createSSHNode: (node: Partial<SSHNodeConfig>) =>
    request<{ node: SSHNodeConfig; node_key: string }>('/api/nodes/ssh', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(node),
    }),
  updateSSHNode: (
    id: string,
    node: Partial<SSHNodeConfig> & {
      clear_password?: boolean;
      clear_sudo_password?: boolean;
      clear_private_key?: boolean;
      clear_passphrase?: boolean;
      clear_rclone_config?: boolean;
      reset_host_fingerprint?: boolean;
    }
  ) =>
    request<{ node: SSHNodeConfig; node_key: string }>(`/api/nodes/ssh/${encodeURIComponent(id)}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(node),
    }),
  deleteSSHNode: (id: string) =>
    request<{ deleted: string; node_key: string }>(`/api/nodes/ssh/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  testSSHNode: (node: Partial<SSHNodeConfig>) =>
    request<SSHTestResult>('/api/nodes/ssh/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(node),
    }),
  testSSHNodeById: (id: string) =>
    request<SSHTestResult>(`/api/nodes/ssh/${encodeURIComponent(id)}/test`, {
      method: 'POST',
    }),
  installSSHNodeKey: (
    id: string,
    payload?: {
      password?: string;
      private_key_pem?: string;
      key_path?: string;
      passphrase?: string;
      switch_to_managed_key?: boolean;
    }
  ) =>
    request<{ ok: boolean; node: SSHNodeConfig; node_key: string }>(
      `/api/nodes/ssh/${encodeURIComponent(id)}/install-key`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload || {}),
      }
    ),

  listSessions: (force = false, account?: string, provider?: string) => {
    const qs = new URLSearchParams();
    if (force) qs.set('force', '1');
    if (provider && provider !== 'all') qs.set('provider', provider);
    if (account && account !== 'all') qs.set('account', account);
    const suffix = qs.toString();
    return request<{ sessions: SessionInfo[] }>(`/api/sessions${suffix ? `?${suffix}` : ''}`);
  },
  createSession: (payload: {
    account_id?: string;
    name: string;
    gpu?: string;
    tpu?: string;
    high_mem: boolean;
    auto_retry?: boolean;
    retry_interval_sec?: number;
    max_retries?: number;
  }) =>
    request<{ job: Job }>('/api/sessions', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  stopSession: (name: string) =>
    request<{ stopped: string; message: string }>(`/api/sessions/${encodeURIComponent(name)}/stop`, { method: 'POST' }),
  adoptOrphanSession: (payload: { account_id?: string; endpoint: string; name?: string; key?: string }) =>
    request<{ session: SessionInfo; key: string; message: string }>('/api/sessions/orphan/adopt', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  stopOrphanSession: (payload: { account_id?: string; endpoint: string; key?: string }) =>
    request<{ stopped: string; endpoint: string; message: string }>('/api/sessions/orphan/stop', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  stopIdleSessions: (account?: string) => {
    const qs = account && account !== 'all' ? `?account=${encodeURIComponent(account)}` : '';
    return request<{ stopped: string[]; errors: string[] }>(`/api/sessions/stop-idle${qs}`, { method: 'POST' });
  },
  restartKernel: (name: string) =>
    request<{ restarted: string; message: string }>(`/api/sessions/${encodeURIComponent(name)}/restart-kernel`, { method: 'POST' }),
  telemetry: (name: string, force = false) =>
    request<DeviceTelemetry>(`/api/sessions/${encodeURIComponent(name)}/telemetry${force ? '?force=1' : ''}`),
  sshConfig: (name: string) =>
    request<SSHConfigBundle>(`/api/sessions/${encodeURIComponent(name)}/ssh-config`),
  sshPoolStatus: (name: string) =>
    request<SSHTunnelStatus>(`/api/sessions/${encodeURIComponent(name)}/ssh-pool`),
  disconnectSSHPool: (name: string) =>
    request<{ session: string; disconnected: boolean }>(`/api/sessions/${encodeURIComponent(name)}/ssh-pool/disconnect`, {
      method: 'POST',
    }),

  execCode: (session: string, formOrJson: FormData | { code: string; timeout_sec: number; env?: Record<string, string>; capture_plot: boolean }) => {
    const url = `/api/sessions/${encodeURIComponent(session)}/exec`;
    if (formOrJson instanceof FormData) {
      return request<{ job: Job }>(url, { method: 'POST', body: formOrJson });
    }
    return request<{ job: Job }>(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(formOrJson),
    });
  },

  listJobs: () => request<{ jobs: Job[] }>('/api/jobs'),
  getJob: (id: string) => request<JobDetail>(`/api/jobs/${encodeURIComponent(id)}`),
  cancelJob: (id: string) => request<{ cancelled: string }>(`/api/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  retryJobNow: (id: string) => request<{ retried: string }>(`/api/jobs/${encodeURIComponent(id)}/retry-now`, { method: 'POST' }),

  listFiles: (session: string, path: string, detail = true) =>
    request<{ path: string; entries: FileEntry[] }>(
      `/api/sessions/${encodeURIComponent(session)}/files?path=${encodeURIComponent(path)}&detail=${detail ? '1' : '0'}`
    ),
  readFile: (session: string, path: string) =>
    request<{ path: string; content: string }>(
      `/api/sessions/${encodeURIComponent(session)}/files/content?path=${encodeURIComponent(path)}`
    ),
  writeFile: (session: string, path: string, content: string) =>
    request<{ saved: string }>(`/api/sessions/${encodeURIComponent(session)}/files/content`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, content }),
    }),
  uploadFilesWithProgress: (
    session: string,
    dir: string,
    files: File[],
    onProgress?: (percent: number, loaded: number, total: number) => void
  ): Promise<{ uploaded: string[] }> =>
    new Promise((resolve, reject) => {
      const fd = new FormData();
      fd.append('dir', dir);
      for (const f of files) {
        fd.append('files', f);
      }
      const xhr = new XMLHttpRequest();
      xhr.open('POST', `/api/sessions/${encodeURIComponent(session)}/files/upload`);
      const token = getSavedToken();
      if (token) {
        xhr.setRequestHeader('Authorization', `Bearer ${token}`);
      }
      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable && ev.total > 0) {
          onProgress?.(Math.min(100, Math.round((ev.loaded / ev.total) * 100)), ev.loaded, ev.total);
        }
      };
      xhr.onload = () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          try {
            resolve(JSON.parse(xhr.responseText) as { uploaded: string[] });
          } catch {
            resolve({ uploaded: [] });
          }
          return;
        }
        let msg = `HTTP ${xhr.status}`;
        let hint: string | undefined;
        try {
          const body = JSON.parse(xhr.responseText);
          if (body.error) msg = body.error;
          if (body.hint) hint = body.hint;
        } catch {
          // ignore
        }
        reject(new ApiError(msg, xhr.status, hint));
      };
      xhr.onerror = () => reject(new ApiError('网络错误，上传失败', 0));
      xhr.onabort = () => reject(new ApiError('上传已取消', 0));
      xhr.send(fd);
    }),
  makeDir: (session: string, path: string) =>
    request<{ created: string }>(`/api/sessions/${encodeURIComponent(session)}/files/mkdir`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path }),
    }),
  moveFiles: (
    session: string,
    payload: { sources?: string[]; source?: string; dest_dir?: string; new_name?: string; overwrite?: boolean }
  ) =>
    request<{ paths: string[] }>(`/api/sessions/${encodeURIComponent(session)}/files/move`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  copyFiles: (
    session: string,
    payload: { sources?: string[]; source?: string; dest_dir: string; overwrite?: boolean }
  ) =>
    request<{ paths: string[] }>(`/api/sessions/${encodeURIComponent(session)}/files/copy`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  batchDeleteFiles: (session: string, paths: string[]) =>
    request<{ deleted: string[] }>(`/api/sessions/${encodeURIComponent(session)}/files/delete`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths }),
    }),
  extractArchive: (session: string, path: string, destDir?: string) =>
    request<{ dest_dir: string }>(`/api/sessions/${encodeURIComponent(session)}/files/extract`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, dest_dir: destDir }),
    }),
  compressFiles: (session: string, paths: string[], outputPath: string) =>
    request<{ output_path: string }>(`/api/sessions/${encodeURIComponent(session)}/files/compress`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ paths, output_path: outputPath }),
    }),
  chmodFile: (session: string, path: string, mode: string) =>
    request<{ ok: boolean }>(`/api/sessions/${encodeURIComponent(session)}/files/chmod`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, mode }),
    }),
  downloadFileUrl: (session: string, path: string, archiveZip = false) => {
    const token = getSavedToken();
    const qs = new URLSearchParams({ path });
    if (archiveZip) qs.set('archive', 'zip');
    if (token) qs.set('token', token);
    return `/api/sessions/${encodeURIComponent(session)}/files/download?${qs.toString()}`;
  },
  statFile: (session: string, path: string) =>
    request<FileStat>(`/api/sessions/${encodeURIComponent(session)}/files/stat?path=${encodeURIComponent(path)}`),

  listPackages: (session: string) =>
    request<{ packages: PackageInfo[] }>(`/api/sessions/${encodeURIComponent(session)}/packages`),
  installPackages: (session: string, payload: { packages?: string[]; requirements_txt?: string }) =>
    request<{ job: Job }>(`/api/sessions/${encodeURIComponent(session)}/packages/install`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  driveGuide: (session: string, mountPath = '/content/drive') =>
    request<DriveGuide>(`/api/sessions/${encodeURIComponent(session)}/drivemount-guide`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mount_path: mountPath }),
    }),
  startDriveMount: (session: string, mountPath = '/content/drive') =>
    request<{ state: DriveMountState }>(`/api/sessions/${encodeURIComponent(session)}/drivemount/start`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ mount_path: mountPath }),
    }),
  getDriveMountStatus: (session: string) =>
    request<{ state: DriveMountState }>(`/api/sessions/${encodeURIComponent(session)}/drivemount/status`),
  confirmDriveMount: (session: string) =>
    request<{ state: DriveMountState }>(`/api/sessions/${encodeURIComponent(session)}/drivemount/confirm`, {
      method: 'POST',
    }),
  cancelDriveMount: (session: string) =>
    request<{ state: DriveMountState }>(`/api/sessions/${encodeURIComponent(session)}/drivemount/cancel`, {
      method: 'POST',
    }),

  listHistory: () => request<{ sessions: HistorySessionSummary[] }>('/api/history'),
  getHistory: (name: string, params?: { type?: string; q?: string; limit?: number }) => {
    const qs = new URLSearchParams();
    if (params?.type) qs.set('type', params.type);
    if (params?.q) qs.set('q', params.q);
    if (params?.limit) qs.set('limit', String(params.limit));
    return request<{ session: string; events: HistoryEvent[] }>(
      `/api/history/${encodeURIComponent(name)}?${qs.toString()}`
    );
  },
  exportHistoryUrl: (name: string, format: 'ipynb' | 'md' | 'txt' | 'jsonl', eventType?: string) => {
    const qs = new URLSearchParams({ format });
    if (eventType) qs.set('type', eventType);
    const token = getSavedToken();
    if (token) qs.set('token', token);
    return `/api/history/${encodeURIComponent(name)}/export?${qs.toString()}`;
  },

  getSettings: () => request<SettingsResponse>('/api/settings'),
  updateSettings: (
    cfg: AppConfig & {
      clear_telegram_token?: boolean;
      jasna_defaults?: {
        work_dir?: string;
        jasna_root?: string;
        download_dir?: string;
        output_dir?: string;
        local_copy_dir?: string;
      };
    }
  ) =>
    request<{
      config: AppConfig;
      persisted: AppConfig;
      telegram_token_set: boolean;
      telegram_token_masked: string;
      resolved_bin: string;
      bin_found: boolean;
      session_file_path: string;
    }>('/api/settings', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(cfg),
    }),
  listSSHKeys: () => request<SSHKeyStatus>('/api/settings/ssh-keys'),
  generateSSHKey: (overwrite = false) =>
    request<{ status: SSHKeyStatus }>('/api/settings/ssh-keys/generate', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ overwrite }),
    }),
  testProxy: (override?: { http_proxy?: string; https_proxy?: string }) =>
    request<{ ok: boolean; status?: number; latency_ms: number; proxy?: string; error?: string }>('/api/settings/test-proxy', {
      method: 'POST',
      ...(override
        ? {
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(override),
          }
        : {}),
    }),
  testTelegram: (tg?: Partial<TelegramConfig>) =>
    request<{ ok: boolean; message: string }>('/api/settings/telegram/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(tg || {}),
    }),
  detectTelegramChats: (tg?: Partial<TelegramConfig>) =>
    request<{ chats: DetectedChat[] }>('/api/settings/telegram/detect-chats', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(tg || {}),
    }),
  telegramRecords: () => request<{ records: NotificationRecord[] }>('/api/settings/telegram/records'),

  artifactUrl: (url: string, download = false) => {
    const token = getSavedToken();
    const qs = new URLSearchParams();
    if (download) qs.set('download', '1');
    if (token) qs.set('token', token);
    const suffix = qs.toString();
    return suffix ? `${url}?${suffix}` : url;
  },

  terminalWsUrl: (
    session: string,
    cols: number,
    rows: number,
    autoKey = true,
    tabId = 'main',
    extraParams?: Record<string, string>
  ) => {
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const qs = new URLSearchParams({
      cols: String(cols),
      rows: String(rows),
      autoKey: autoKey ? '1' : '0',
      tab: tabId || 'main',
    });
    if (extraParams) {
      for (const [k, v] of Object.entries(extraParams)) {
        if (v !== undefined && v !== '') {
          qs.set(k, v);
        }
      }
    }
    const token = getSavedToken();
    if (token) qs.set('token', token);
    return `${proto}//${window.location.host}/ws/terminal/${encodeURIComponent(session)}?${qs.toString()}`;
  },

  getJasnaConfig: () => request<JasnaConfigResponse>('/api/jasna/config'),
  updateJasnaConfig: (cfg: JasnaConfig & { clear_license_code?: boolean; clear_rclone_config?: boolean }) =>
    request<JasnaConfigResponse>('/api/jasna/config', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(cfg),
    }),
  getSessionJasnaConfig: (session: string) =>
    request<SessionJasnaConfigResponse>(`/api/sessions/${encodeURIComponent(session)}/jasna/config`),
  updateSessionJasnaConfig: (session: string, body: SessionJasnaConfigUpdate) =>
    request<SessionJasnaConfigResponse>(`/api/sessions/${encodeURIComponent(session)}/jasna/config`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    }),
  jasnaOverview: (session: string, force = false) =>
    request<JasnaOverview>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/overview${force ? '?force=1' : ''}`
    ),
  jasnaPreflight: (session: string, force = false) =>
    request<PreflightReport>(
      `/api/nodes/${encodeURIComponent(session)}/jasna/preflight${force ? '?force=1' : ''}`
    ),
  jasnaDeploy: (
    session: string,
    payload?: {
      version?: string;
      update?: boolean;
      stage?: 'all' | 'resume' | 'runtime' | 'rclone' | 'weights';
      download_weights?: boolean;
      weight_download_method?: 'auto' | 'chunked' | 'aria2c' | 'hf_cli' | 'official';
      model?: string;
    }
  ) =>
    request<{ deploy: JasnaDeployStatus }>(`/api/sessions/${encodeURIComponent(session)}/jasna/deploy`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload || {}),
    }),
  jasnaCancelDeploy: (session: string) =>
    request<{ deploy: JasnaDeployStatus; remote_reached: boolean }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/deploy/cancel`,
      { method: 'POST' }
    ),
  jasnaUpgradeWorker: (session: string) =>
    request<JasnaWorkerUpgradeResult>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/upgrade-worker`,
      { method: 'POST' }
    ),
  jasnaActivate: (session: string, payload?: string | JasnaActivateRequest) => {
    const body: JasnaActivateRequest =
      typeof payload === 'string'
        ? payload
          ? { license_code: payload }
          : {}
        : payload || {};
    return request<JasnaActivateResponse>(`/api/sessions/${encodeURIComponent(session)}/jasna/activate`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
  },
  listJasnaKeys: () => request<JasnaKeysSnapshot>('/api/jasna/keys'),
  createJasnaKey: (payload: CreateJasnaKeyInput) =>
    request<{ key?: JasnaKeyStatus; snapshot: JasnaKeysSnapshot }>('/api/jasna/keys', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  batchCreateJasnaKeys: (items: CreateJasnaKeyInput[]) =>
    request<BatchCreateJasnaKeysResponse>('/api/jasna/keys', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ items }),
    }),
  updateJasnaKey: (id: string, payload: UpdateJasnaKeyInput) =>
    request<{ key?: JasnaKeyStatus; snapshot: JasnaKeysSnapshot }>(`/api/jasna/keys/${encodeURIComponent(id)}`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deleteJasnaKey: (id: string) =>
    request<{ ok: boolean; snapshot: JasnaKeysSnapshot }>(`/api/jasna/keys/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  batchActivateJasnaKeys: (payload: BatchActivateJasnaKeysRequest) =>
    request<BatchActivateJasnaKeysResponse>('/api/jasna/keys/batch-activate', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  deactivateNodeJasnaKey: (session: string, keyId: string) =>
    request<{ ok: boolean; snapshot: JasnaKeysSnapshot }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/keys/${encodeURIComponent(keyId)}`,
      { method: 'DELETE' }
    ),
  jasnaTestUpload: (
    session: string,
    payload?: {
      upload_mode?: UploadMode | string;
      drive_dest?: string;
      drive_mount_dir?: string;
      local_copy_dir?: string;
      rclone_config?: string;
    }
  ) =>
    request<{ ok: boolean; message: string }>(`/api/sessions/${encodeURIComponent(session)}/jasna/test-upload`, {
      method: 'POST',
      ...(payload
        ? {
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload),
          }
        : {}),
    }),
  jasnaRcloneConfig: (session: string, sync = false) =>
    request<NodeRcloneConfigResponse>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/config${sync ? '?sync=1' : ''}`
    ),
  jasnaEnsureRclone: (session: string) =>
    request<{ ok: boolean; installed_now: boolean }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/ensure`,
      { method: 'POST' }
    ),
  jasnaRenderRcloneSection: (payload: RenderRcloneSectionRequest) =>
    request<RenderRcloneSectionResponse>('/api/jasna/rclone/render-section', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  jasnaStartRcloneOAuth: (session: string, payload: StartRcloneOAuthRequest) =>
    request<StartRcloneOAuthResponse>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/oauth/start`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  jasnaCompleteRcloneOAuth: (session: string, payload: CompleteRcloneOAuthRequest) =>
    request<CompleteRcloneOAuthResponse>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/oauth/complete`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  jasnaCancelRcloneOAuth: (session: string, flowId?: string) =>
    request<{ ok: boolean }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/oauth/cancel`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ flow_id: flowId || '' }),
      }
    ),
  jasnaSaveRcloneConfig: (session: string, payload: { content?: string; clear?: boolean }) =>
    request<NodeRcloneConfigResponse>(`/api/sessions/${encodeURIComponent(session)}/jasna/rclone/config`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  jasnaUpsertRcloneRemote: (session: string, payload: UpsertRcloneRemoteRequest) =>
    request<{ ok: boolean; remote: string; config: NodeRcloneConfigResponse }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/remotes`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  jasnaDeleteRcloneRemote: (session: string, remote: string) =>
    request<{ ok: boolean; config: NodeRcloneConfigResponse }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/remotes/${encodeURIComponent(remote.replace(/:+$/, ''))}`,
      { method: 'DELETE' }
    ),
  jasnaTestRcloneRemote: (session: string, target: string) =>
    request<{ ok: boolean; message: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/test`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ target }),
      }
    ),
  jasnaRcloneAbout: (session: string, remote?: string, force = false) => {
    const qs = new URLSearchParams();
    if (remote) qs.set('remote', remote);
    if (force) qs.set('force', '1');
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<RcloneQuota>(`/api/sessions/${encodeURIComponent(session)}/jasna/rclone/about${suffix}`);
  },
  jasnaRcloneFiles: (
    session: string,
    path?: string,
    options?: { includeAbout?: boolean; forceAbout?: boolean }
  ) => {
    const qs = new URLSearchParams();
    if (path) qs.set('path', path);
    if (options?.includeAbout === false) qs.set('about', '0');
    if (options?.forceAbout) qs.set('force_about', '1');
    const suffix = qs.toString() ? `?${qs.toString()}` : '';
    return request<RcloneListResult>(`/api/sessions/${encodeURIComponent(session)}/jasna/rclone/files${suffix}`);
  },
  jasnaRcloneDelete: (session: string, path: string, isDir = false) =>
    request<{ ok: boolean; path: string }>(`/api/sessions/${encodeURIComponent(session)}/jasna/rclone/files`, {
      method: 'DELETE',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path, is_dir: isDir }),
    }),
  jasnaRcloneMkdir: (session: string, path: string) =>
    request<{ ok: boolean; path: string }>(`/api/sessions/${encodeURIComponent(session)}/jasna/rclone/mkdir`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path }),
    }),
  jasnaRcloneRename: (session: string, payload: { source: string; dest?: string; new_name?: string }) =>
    request<{ ok: boolean; source: string; dest: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/rename`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  jasnaRcloneBatchDelete: (session: string, items: { path: string; is_dir: boolean }[]) =>
    request<{ ok: boolean; deleted: string[] }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/delete`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ items }),
      }
    ),
  jasnaRcloneTransfers: (session: string) =>
    request<{ transfers: RcloneTransferJob[] }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/transfers`
    ),
  jasnaSubmitRcloneTransfer: (session: string, payload: SubmitRcloneTransferRequest) =>
    request<{ transfer: RcloneTransferJob }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/transfers`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(payload),
      }
    ),
  jasnaCancelRcloneTransfer: (session: string, transferId: string) =>
    request<{ ok: boolean; id: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/transfers/${encodeURIComponent(transferId)}/cancel`,
      { method: 'POST' }
    ),
  jasnaDeleteRcloneTransfer: (session: string, transferId: string) =>
    request<{ ok: boolean; id: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/transfers/${encodeURIComponent(transferId)}`,
      { method: 'DELETE' }
    ),
  jasnaClearRcloneTransfers: (session: string) =>
    request<{ ok: boolean }>(`/api/sessions/${encodeURIComponent(session)}/jasna/rclone/transfers`, {
      method: 'DELETE',
    }),
  jasnaRcloneTransferLogs: (session: string, transferId: string, tail = 200) =>
    request<RcloneTransferLogs>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/rclone/transfers/${encodeURIComponent(transferId)}/logs?tail=${tail}`
    ),
  jasnaTaskLogs: (session: string, taskId: string, tail = 200) =>
    request<JasnaTaskLogs>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(taskId)}/logs?tail=${tail}`
    ),
  jasnaConfirmTask: (session: string, taskId: string, answer = 'y') =>
    request<{ ok: boolean }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(taskId)}/confirm`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ answer }),
      }
    ),
  jasnaCancelTask: (session: string, taskId: string) =>
    request<{ cancelled: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(taskId)}/cancel`,
      { method: 'POST' }
    ),
  jasnaStartTask: (session: string, taskId: string) =>
    request<{ task: JasnaTaskStatus; started: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(taskId)}/start`,
      { method: 'POST' }
    ),
  jasnaReorderTasks: (session: string, taskIds: string[]) =>
    request<{ task_ids: string[] }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/reorder`,
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ task_ids: taskIds }),
      }
    ),
  jasnaResumeTask: (session: string, taskId: string) =>
    request<{ task: JasnaTaskStatus; resumed: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(taskId)}/resume`,
      { method: 'POST' }
    ),
  jasnaRetryUpload: (session: string, taskId: string) =>
    request<{ retrying: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(taskId)}/retry-upload`,
      { method: 'POST' }
    ),
  jasnaDeleteTask: (session: string, taskId: string) =>
    request<{ deleted: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(taskId)}`,
      { method: 'DELETE' }
    ),
  jasnaKillTmuxSession: (session: string, tabId: string) =>
    request<{ killed: string }>(
      `/api/sessions/${encodeURIComponent(session)}/jasna/tmux/${encodeURIComponent(tabId)}`,
      { method: 'DELETE' }
    ),
  listDownloads: (session: string, force = false) =>
    request<{ downloads: DownloadBatchStatus[] }>(
      `/api/sessions/${encodeURIComponent(session)}/downloads${force ? '?force=1' : ''}`
    ),
  submitDownload: (
    session: string,
    payload: {
      items?: { url: string; file_name?: string }[];
      urls?: string[];
      target_dir: string;
      concurrency?: number;
      skip_existing?: boolean;
      skip_probe?: boolean;
    }
  ) =>
    request<{
      batch: DownloadBatchStatus;
      merged?: boolean;
      added_count?: number;
      skipped_duplicates?: number;
    }>(`/api/sessions/${encodeURIComponent(session)}/downloads`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  downloadLogs: (session: string, batchId: string, tail = 200) =>
    request<DownloadLogsResponse>(
      `/api/sessions/${encodeURIComponent(session)}/downloads/${encodeURIComponent(batchId)}/logs?tail=${tail}`
    ),
  cancelDownload: (session: string, batchId: string) =>
    request<{ cancelled: string }>(
      `/api/sessions/${encodeURIComponent(session)}/downloads/${encodeURIComponent(batchId)}/cancel`,
      { method: 'POST' }
    ),
  deleteDownload: (session: string, batchId: string) =>
    request<{ deleted: string }>(
      `/api/sessions/${encodeURIComponent(session)}/downloads/${encodeURIComponent(batchId)}`,
      { method: 'DELETE' }
    ),

  // Multi-node central task pool & intelligent scheduler APIs
  listManagedTasks: (params?: { state?: string; node?: string; batch_id?: string; refresh?: boolean }) => {
    const qs = new URLSearchParams();
    if (params?.state && params.state !== 'all') qs.set('state', params.state);
    if (params?.node) qs.set('node', params.node);
    if (params?.batch_id) qs.set('batch_id', params.batch_id);
    if (params?.refresh) qs.set('refresh', '1');
    const suffix = qs.toString();
    return request<TaskPoolSnapshot>(`/api/jasna/tasks${suffix ? `?${suffix}` : ''}`);
  },
  publishManagedTasks: (payload: PublishTasksRequest) =>
    request<PublishTasksResponse>('/api/jasna/tasks', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  updateManagedTask: (
    id: string,
    payload: { title?: string; priority?: number; dispatch?: DispatchPolicy; spec?: TaskSpec }
  ) =>
    request<{ task: ManagedTask }>(`/api/jasna/tasks/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  reorderManagedTasks: (taskIds: string[]) =>
    request<{ task_ids: string[] }>('/api/jasna/tasks/reorder', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ task_ids: taskIds }),
    }),
  pauseManagedTask: (id: string) =>
    request<{ task: ManagedTask }>(`/api/jasna/tasks/${encodeURIComponent(id)}/pause`, {
      method: 'POST',
    }),
  unpauseManagedTask: (id: string) =>
    request<{ task: ManagedTask }>(`/api/jasna/tasks/${encodeURIComponent(id)}/resume-queue`, {
      method: 'POST',
    }),
  dispatchNowManagedTask: (id: string, payload?: { target_node?: string; target_gpu?: string }) =>
    request<{ task: ManagedTask }>(`/api/jasna/tasks/${encodeURIComponent(id)}/dispatch-now`, {
      method: 'POST',
      ...(payload
        ? {
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload),
          }
        : {}),
    }),
  cancelManagedTask: (id: string) =>
    request<{ task: ManagedTask; cancelled: string }>(`/api/jasna/tasks/${encodeURIComponent(id)}/cancel`, {
      method: 'POST',
    }),
  retryManagedTask: (id: string, payload?: { mode?: 'redispatch' | 'resume_in_place'; dispatch?: DispatchPolicy }) =>
    request<{ task: ManagedTask }>(`/api/jasna/tasks/${encodeURIComponent(id)}/retry`, {
      method: 'POST',
      ...(payload
        ? {
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload),
          }
        : {}),
    }),
  retryUploadManagedTask: (id: string) =>
    request<{ retrying: string }>(`/api/jasna/tasks/${encodeURIComponent(id)}/retry-upload`, {
      method: 'POST',
    }),
  confirmManagedTask: (id: string, answer = 'y') =>
    request<{ ok: boolean }>(`/api/jasna/tasks/${encodeURIComponent(id)}/confirm`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ answer }),
    }),
  managedTaskLogs: (id: string, tail = 200) =>
    request<JasnaTaskLogs>(`/api/jasna/tasks/${encodeURIComponent(id)}/logs?tail=${tail}`),
  deleteManagedTask: (id: string) =>
    request<{ deleted: string }>(`/api/jasna/tasks/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  batchDeployJasnaNodes: (payload: BatchDeployRequest) =>
    request<BatchDeployResponse>('/api/jasna/nodes/batch-deploy', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    }),
  setJasnaNodeDispatchState: (nodeKey: string, disabled: boolean) =>
    request<{
      node_key: string;
      disabled: boolean;
      node: NodeScheduleCandidate;
      snapshot: TaskPoolSnapshot;
    }>('/api/jasna/nodes/dispatch-state', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ node_key: nodeKey, disabled }),
    }),
};

export function subscribeJobStream(
  jobId: string,
  onLog: (line: LogLine) => void,
  onDone: (job: Job) => void,
  onError?: (err: unknown) => void,
  onStatus?: (job: Job) => void
): () => void {
  const token = getSavedToken();
  const qs = token ? `?token=${encodeURIComponent(token)}` : '';
  const es = new EventSource(`/api/jobs/${encodeURIComponent(jobId)}/stream${qs}`);

  es.addEventListener('log', (ev) => {
    try {
      const parsed = JSON.parse((ev as MessageEvent).data) as LogLine;
      onLog(parsed);
    } catch {
      // ignore
    }
  });

  es.addEventListener('status', (ev) => {
    if (!onStatus) return;
    try {
      const parsed = JSON.parse((ev as MessageEvent).data) as Job;
      onStatus(parsed);
    } catch {
      // ignore
    }
  });

  es.addEventListener('done', (ev) => {
    try {
      const parsed = JSON.parse((ev as MessageEvent).data) as Job;
      onDone(parsed);
    } finally {
      es.close();
    }
  });

  es.onerror = (err) => {
    if (onError) onError(err);
    es.close();
  };

  return () => es.close();
}

function buildStreamUrl(path: string): string {
  const token = getSavedToken();
  if (!token) return path;
  const sep = path.includes('?') ? '&' : '?';
  return `${path}${sep}token=${encodeURIComponent(token)}`;
}

export function subscribeJasnaStream(
  session: string,
  handlers: {
    onOverview: (ov: JasnaOverview) => void;
    onDownloads?: (batches: DownloadBatchStatus[]) => void;
    onMode?: (mode: JasnaStreamMode) => void;
    onStateChange?: (state: StreamConnectionState) => void;
    onError?: (msg: string) => void;
  }
): () => void {
  let closed = false;
  let es: EventSource | null = null;
  let retryTimer: number | null = null;
  let retryMs = 1000;
  let failures = 0;

  const connect = () => {
    if (closed) return;
    handlers.onStateChange?.(failures > 0 ? 'reconnecting' : 'connecting');
    const url = buildStreamUrl(`/api/sessions/${encodeURIComponent(session)}/jasna/stream`);
    es = new EventSource(url);

    es.onopen = () => {
      failures = 0;
      retryMs = 1000;
      handlers.onStateChange?.('live');
    };

    es.addEventListener('overview', (ev) => {
      try {
        const ov = JSON.parse((ev as MessageEvent).data) as JasnaOverview;
        handlers.onOverview(ov);
      } catch {
        // ignore malformed event
      }
    });

    es.addEventListener('downloads', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as { downloads?: DownloadBatchStatus[] };
        if (Array.isArray(parsed.downloads)) {
          handlers.onDownloads?.(parsed.downloads);
        }
      } catch {
        // ignore malformed event
      }
    });

    es.addEventListener('mode', (ev) => {
      try {
        const mode = JSON.parse((ev as MessageEvent).data) as JasnaStreamMode;
        handlers.onMode?.(mode);
        if (mode.transport === 'ssh-paused') {
          handlers.onStateChange?.('paused');
        } else if (mode.transport === 'poll-fallback') {
          handlers.onStateChange?.('fallback');
        } else {
          handlers.onStateChange?.('live');
        }
      } catch {
        // ignore malformed event
      }
    });

    es.addEventListener('error', (ev) => {
      const data = (ev as MessageEvent).data;
      if (typeof data === 'string' && data.trim()) {
        try {
          const parsed = JSON.parse(data) as { error?: string };
          if (parsed.error) handlers.onError?.(parsed.error);
        } catch {
          // ignore non-JSON browser error event
        }
      }
    });

    es.onerror = () => {
      if (closed) return;
      es?.close();
      es = null;
      failures += 1;
      handlers.onStateChange?.(failures >= 3 ? 'fallback' : 'reconnecting');
      const delay = retryMs;
      retryMs = Math.min(8000, retryMs * 2);
      retryTimer = window.setTimeout(connect, delay);
    };
  };

  connect();

  return () => {
    closed = true;
    if (retryTimer !== null) {
      window.clearTimeout(retryTimer);
      retryTimer = null;
    }
    es?.close();
    es = null;
  };
}

export function subscribeJasnaLogsStream(
  session: string,
  targetId: string,
  kind: 'task' | 'download',
  tail = 200,
  handlers: {
    onTaskLogs?: (logs: JasnaTaskLogs) => void;
    onDownloadLogs?: (logs: DownloadLogsResponse) => void;
    onDone?: () => void;
    onError?: (msg: string) => void;
  }
): () => void {
  let closed = false;
  let es: EventSource | null = null;
  let retryTimer: number | null = null;
  let retryMs = 1000;

  const basePath =
    kind === 'download'
      ? `/api/sessions/${encodeURIComponent(session)}/downloads/${encodeURIComponent(targetId)}/logs/stream?tail=${tail}`
      : `/api/sessions/${encodeURIComponent(session)}/jasna/tasks/${encodeURIComponent(targetId)}/logs/stream?tail=${tail}`;

  const handlePayload = (raw: string) => {
    const parsed = JSON.parse(raw);
    if (kind === 'download') {
      handlers.onDownloadLogs?.(parsed as DownloadLogsResponse);
    } else {
      handlers.onTaskLogs?.(parsed as JasnaTaskLogs);
    }
  };

  const connect = () => {
    if (closed) return;
    es = new EventSource(buildStreamUrl(basePath));

    es.onopen = () => {
      retryMs = 1000;
    };

    es.addEventListener('logs', (ev) => {
      try {
        handlePayload((ev as MessageEvent).data);
      } catch {
        // ignore
      }
    });

    es.addEventListener('done', (ev) => {
      try {
        handlePayload((ev as MessageEvent).data);
      } catch {
        // ignore
      } finally {
        closed = true;
        es?.close();
        es = null;
        handlers.onDone?.();
      }
    });

    es.addEventListener('error', (ev) => {
      const data = (ev as MessageEvent).data;
      if (typeof data === 'string' && data.trim()) {
        try {
          const parsed = JSON.parse(data) as { error?: string };
          if (parsed.error) handlers.onError?.(parsed.error);
        } catch {
          // ignore
        }
      }
    });

    es.onerror = () => {
      if (closed) return;
      es?.close();
      es = null;
      const delay = retryMs;
      retryMs = Math.min(8000, retryMs * 2);
      retryTimer = window.setTimeout(connect, delay);
    };
  };

  connect();

  return () => {
    closed = true;
    if (retryTimer !== null) {
      window.clearTimeout(retryTimer);
      retryTimer = null;
    }
    es?.close();
    es = null;
  };
}

export function subscribeManagedTaskLogsStream(
  taskId: string,
  tail = 200,
  handlers: {
    onTaskLogs?: (logs: JasnaTaskLogs) => void;
    onDone?: () => void;
    onError?: (msg: string) => void;
  }
): () => void {
  let closed = false;
  let es: EventSource | null = null;
  let retryTimer: number | null = null;
  let retryMs = 1000;

  const basePath = `/api/jasna/tasks/${encodeURIComponent(taskId)}/logs/stream?tail=${tail}`;
  const connect = () => {
    if (closed) return;
    es = new EventSource(buildStreamUrl(basePath));
    es.onopen = () => {
      retryMs = 1000;
    };
    es.addEventListener('logs', (ev) => {
      try {
        handlers.onTaskLogs?.(JSON.parse((ev as MessageEvent).data) as JasnaTaskLogs);
      } catch {
        // ignore
      }
    });
    es.addEventListener('done', (ev) => {
      try {
        handlers.onTaskLogs?.(JSON.parse((ev as MessageEvent).data) as JasnaTaskLogs);
      } catch {
        // ignore
      } finally {
        closed = true;
        es?.close();
        es = null;
        handlers.onDone?.();
      }
    });
    es.addEventListener('error', (ev) => {
      const data = (ev as MessageEvent).data;
      if (typeof data === 'string' && data.trim()) {
        try {
          const parsed = JSON.parse(data) as { error?: string };
          if (parsed.error) handlers.onError?.(parsed.error);
        } catch {
          // ignore
        }
      }
    });
    es.onerror = () => {
      if (closed) return;
      es?.close();
      es = null;
      const delay = retryMs;
      retryMs = Math.min(8000, retryMs * 2);
      retryTimer = window.setTimeout(connect, delay);
    };
  };
  connect();
  return () => {
    closed = true;
    if (retryTimer !== null) {
      window.clearTimeout(retryTimer);
      retryTimer = null;
    }
    es?.close();
    es = null;
  };
}

export function subscribeGlobalEvents(handlers: {
  onSessions?: (sessions: SessionInfo[]) => void;
  onJobs?: (jobs: Job[]) => void;
  onUsage?: (usage: UsageInfo) => void;
  onAccounts?: (payload: { accounts: AccountSummary[]; default_account_id: string }) => void;
  onRuntimeAlert?: (alert: RuntimeAlertEvent) => void;
  onLogsSnapshot?: (snapshot: ActivityLogsResponse) => void;
  onLogEntry?: (entry: ActivityLogEntry) => void;
  onLogsCleared?: (payload: { latest_seq?: number; last_read_seq?: number; read_seqs?: number[] }) => void;
  onLogsRead?: (payload: { last_read_seq: number; latest_seq?: number; read_seqs?: number[] }) => void;
  onTaskPool?: (snapshot: TaskPoolSnapshot) => void;
  onJasnaKeys?: (snapshot: JasnaKeysSnapshot) => void;
  onStateChange?: (connected: boolean) => void;
}): () => void {
  let closed = false;
  let es: EventSource | null = null;
  let retryTimer: number | null = null;
  let retryMs = 1500;

  const connect = () => {
    if (closed) return;
    es = new EventSource(buildStreamUrl('/api/events/stream'));

    es.onopen = () => {
      retryMs = 1500;
      handlers.onStateChange?.(true);
    };

    es.addEventListener('sessions', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as { sessions?: SessionInfo[] };
        if (Array.isArray(parsed.sessions)) {
          handlers.onSessions?.(parsed.sessions);
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('jobs', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as { jobs?: Job[] };
        if (Array.isArray(parsed.jobs)) {
          handlers.onJobs?.(parsed.jobs);
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('usage', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as UsageInfo;
        handlers.onUsage?.(parsed);
      } catch {
        // ignore
      }
    });

    es.addEventListener('accounts', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as {
          accounts?: AccountSummary[];
          default_account_id?: string;
        };
        if (Array.isArray(parsed.accounts)) {
          handlers.onAccounts?.({
            accounts: parsed.accounts,
            default_account_id: parsed.default_account_id || '',
          });
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('runtime_alert', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as RuntimeAlertEvent;
        if (parsed && parsed.session_name) {
          handlers.onRuntimeAlert?.(parsed);
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('logs_snapshot', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as ActivityLogsResponse;
        if (parsed && Array.isArray(parsed.entries)) {
          handlers.onLogsSnapshot?.(parsed);
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('log_entry', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as ActivityLogEntry;
        if (parsed && parsed.id) {
          handlers.onLogEntry?.(parsed);
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('logs_cleared', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as {
          latest_seq?: number;
          last_read_seq?: number;
          read_seqs?: number[];
        };
        handlers.onLogsCleared?.(parsed || {});
      } catch {
        handlers.onLogsCleared?.({});
      }
    });

    es.addEventListener('logs_read', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as {
          last_read_seq?: number;
          latest_seq?: number;
          read_seqs?: number[];
        };
        if (typeof parsed?.last_read_seq === 'number') {
          handlers.onLogsRead?.({
            last_read_seq: parsed.last_read_seq,
            latest_seq: parsed.latest_seq,
            read_seqs: Array.isArray(parsed.read_seqs) ? parsed.read_seqs : undefined,
          });
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('task_pool', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as TaskPoolSnapshot;
        if (parsed && Array.isArray(parsed.tasks)) {
          handlers.onTaskPool?.(parsed);
        }
      } catch {
        // ignore
      }
    });

    es.addEventListener('jasna_keys', (ev) => {
      try {
        const parsed = JSON.parse((ev as MessageEvent).data) as JasnaKeysSnapshot;
        if (parsed && Array.isArray(parsed.keys)) {
          handlers.onJasnaKeys?.(parsed);
        }
      } catch {
        // ignore
      }
    });

    es.onerror = () => {
      if (closed) return;
      handlers.onStateChange?.(false);
      es?.close();
      es = null;
      const delay = retryMs;
      retryMs = Math.min(10000, retryMs * 2);
      retryTimer = window.setTimeout(connect, delay);
    };
  };

  connect();

  return () => {
    closed = true;
    if (retryTimer !== null) {
      window.clearTimeout(retryTimer);
      retryTimer = null;
    }
    es?.close();
    es = null;
  };
}
