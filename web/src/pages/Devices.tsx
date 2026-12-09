import React, { useEffect, useRef, useState } from 'react';
import {
  Activity,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Cloud,
  Code2,
  Copy,
  Cpu,
  Edit3,
  ExternalLink,
  Film,
  FolderOpen,
  HardDrive,
  KeyRound,
  Loader2,
  MemoryStick,
  Play,
  Plus,
  Power,
  PowerOff,
  RefreshCw,
  RotateCcw,
  Server,
  ShieldCheck,
  Sparkles,
  Square,
  TerminalSquare,
  Thermometer,
  Trash2,
  Users,
  Wifi,
  X,
} from 'lucide-react';
import { api, subscribeJobStream } from '../api/client';
import type {
  AccountSummary,
  DeviceTelemetry,
  HealthInfo,
  Job,
  LocalNodeConfig,
  LogLine,
  RcloneQuota,
  SessionInfo,
  SSHNodeConfig,
  TaskPoolSnapshot,
  WizardSource,
} from '../types';
import {
  AccountBadge,
  getAccountDotClass,
  getColabConnectTooltip,
  getColabConnectURL,
  getSessionKey,
  isAccountReadyForColab,
  isColabSession,
  ProviderBadge,
} from '../components/AccountBadge';
import type { NavTab } from '../components/Layout';
import { LocalNodeModal } from '../components/LocalNodeForm';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { PreflightPanel } from '../components/PreflightPanel';
import { SSHConfigModal } from '../components/SSHConfigModal';
import { SSHNodeModal } from '../components/SSHNodeModal';
import { useToast } from '../components/Toast';
import { useConfirm } from '../components/ui/ConfirmDialog';
import { Modal } from '../components/ui/Modal';
import { CREATE_COLAB_BTN_TINTED_CLASS, CREATE_COLAB_DEVICE_LABEL } from '../constants/hardware';
import { buildJasnaStopWarningDescription, getNodeRunningJasnaInfo } from '../utils/jasnaNodeTasks';
import {
  formatRuntimeHours,
  getColabKernelBadgeMeta,
  getSessionRuntimeStats,
  resolveSessionMaxRuntimeHours,
  type ColabRuntimeLimits,
} from '../utils/runtime';
import {
  formatStorageGB,
  isDiskStorageTarget,
  isSameMountPoint,
  resolveOutputDiskMount,
  summarizeDisks,
  summarizeStorageTargets,
} from '../utils/storage';

interface DevicesProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  health?: HealthInfo | null;
  jobs: Job[];
  taskPool?: TaskPoolSnapshot | null;
  colabBlockStopWhenJasnaRunning?: boolean;
  runtimeAlertIntervalHours?: number;
  colabRuntimeLimits?: ColabRuntimeLimits;
  onRefresh: () => void;
  onJobsChanged: () => void | Promise<void>;
  onOpenCreate: () => void;
  onOpenWizard: (source?: WizardSource) => void;
  onOpenRcloneFiles?: (session: string) => void;
  onNavigate: (tab: NavTab, session?: string) => void;
}

export const Devices: React.FC<DevicesProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  health,
  jobs,
  taskPool,
  colabBlockStopWhenJasnaRunning = false,
  runtimeAlertIntervalHours = 6,
  colabRuntimeLimits,
  onRefresh,
  onJobsChanged,
  onOpenCreate,
  onOpenWizard,
  onOpenRcloneFiles,
  onNavigate,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();
  const [selectedKey, setSelectedKey] = useState<string>('');
  const [telemetry, setTelemetry] = useState<DeviceTelemetry | null>(null);
  const [rcloneQuota, setRcloneQuota] = useState<RcloneQuota | null>(null);
  const [loadingTel, setLoadingTel] = useState(false);
  const [busyAction, setBusyAction] = useState<string>('');
  const [sshModalSession, setSshModalSession] = useState<string | null>(null);
  const [sshNodeModalOpen, setSshNodeModalOpen] = useState(false);
  const [editingSSHNode, setEditingSSHNode] = useState<SSHNodeConfig | null>(null);
  const [localNodeModalOpen, setLocalNodeModalOpen] = useState(false);
  const [preflightSession, setPreflightSession] = useState<string | null>(null);
  const [adoptNameInput, setAdoptNameInput] = useState<string>('');
  const [localNodeState, setLocalNodeState] = useState<{
    node: LocalNodeConfig;
    supported: boolean;
    host_os: string;
  } | null>(null);
  const [sshNodes, setSshNodes] = useState<SSHNodeConfig[]>([]);
  const [dismissedJobIds, setDismissedJobIds] = useState<string[]>(() => {
    try {
      const raw = sessionStorage.getItem('colab_dismissed_provision_jobs');
      const parsed = raw ? JSON.parse(raw) : [];
      return Array.isArray(parsed) ? parsed.filter((x): x is string => typeof x === 'string') : [];
    } catch {
      return [];
    }
  });
  const [expandedJobId, setExpandedJobId] = useState<string | null>(null);
  const [expandedLogs, setExpandedLogs] = useState<LogLine[]>([]);
  const [retryingJobIds, setRetryingJobIds] = useState<string[]>([]);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const logUnsubRef = useRef<(() => void) | null>(null);
  const telemetryReqIdRef = useRef(0);

  const provisionJobs = jobs.filter(
    (j) =>
      j.type === 'new' &&
      j.status !== 'succeeded' &&
      j.status !== 'cancelled' &&
      !dismissedJobIds.includes(j.id)
  );
  const hasRetrying = provisionJobs.some((j) => j.status === 'retrying');

  useEffect(() => {
    try {
      sessionStorage.setItem('colab_dismissed_provision_jobs', JSON.stringify(dismissedJobIds));
    } catch {
      // ignore storage error
    }
  }, [dismissedJobIds]);

  useEffect(() => {
    if (expandedJobId && !provisionJobs.some((j) => j.id === expandedJobId)) {
      logUnsubRef.current?.();
      logUnsubRef.current = null;
      setExpandedJobId(null);
      setExpandedLogs([]);
    }
  }, [expandedJobId, provisionJobs]);

  useEffect(() => {
    if (!hasRetrying && sessions.length === 0) return;
    setNowMs(Date.now());
    const timer = setInterval(() => setNowMs(Date.now()), hasRetrying ? 1000 : 30000);
    return () => clearInterval(timer);
  }, [hasRetrying, sessions.length]);

  useEffect(() => {
    return () => logUnsubRef.current?.();
  }, []);

  const loadNodeConfigs = React.useCallback(async () => {
    try {
      const [lnRes, sshRes] = await Promise.all([api.getLocalNode(), api.listSSHNodes()]);
      setLocalNodeState({
        node: lnRes.node,
        supported: lnRes.supported,
        host_os: lnRes.host_os,
      });
      setSshNodes(sshRes.nodes || []);
    } catch {
      // ignore transient error
    }
  }, []);

  useEffect(() => {
    void loadNodeConfigs();
  }, [loadNodeConfigs]);

  const handleTestSSHNode = async (id: string) => {
    setBusyAction(`test-ssh:${id}`);
    try {
      const res = await api.testSSHNodeById(id);
      if (res.ok) {
        pushToast({
          type: 'success',
          title: `SSH 节点 ${id} 连通正常 (${res.latency_ms ?? 0}ms)`,
          detail: `${res.os_info || ''} · ${res.gpu_names?.join(', ') || '未检测到 GPU'}`,
        });
        onRefresh();
      } else {
        pushToast({ type: 'error', title: `SSH 节点 ${id} 测试失败`, detail: res.error || res.message });
      }
    } catch (err) {
      pushToast({ type: 'error', title: '测试 SSH 节点失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  const handleDeleteSSHNode = async (node: SSHNodeConfig) => {
    const ok = await confirm({
      title: `移除私有 SSH 服务器 "${node.name}"？`,
      description: `主机地址：${node.host}（仅移除托管节点记录，不会修改远端服务器数据）`,
      confirmLabel: '确认移除',
      tone: 'danger',
    });
    if (!ok) return;
    setBusyAction(`del-ssh:${node.id}`);
    try {
      await api.deleteSSHNode(node.id);
      pushToast({ type: 'success', title: `已移除 SSH 节点 ${node.name}` });
      await loadNodeConfigs();
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '移除 SSH 节点失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  const toggleJobLogs = async (job: Job) => {
    logUnsubRef.current?.();
    logUnsubRef.current = null;
    if (expandedJobId === job.id) {
      setExpandedJobId(null);
      setExpandedLogs([]);
      return;
    }
    setExpandedJobId(job.id);
    setExpandedLogs([]);
    try {
      const detail = await api.getJob(job.id);
      setExpandedLogs(detail.logs || []);
      if (detail.status === 'running' || detail.status === 'pending' || detail.status === 'retrying') {
        logUnsubRef.current = subscribeJobStream(
          job.id,
          (line) => setExpandedLogs((prev) => (prev.some((x) => x.seq === line.seq) ? prev : [...prev, line])),
          () => onJobsChanged(),
          undefined,
          () => onJobsChanged()
        );
      }
    } catch {
      // ignore
    }
  };

  const handleRetryNow = async (jobId: string) => {
    if (retryingJobIds.includes(jobId)) return;
    setRetryingJobIds((prev) => (prev.includes(jobId) ? prev : [...prev, jobId]));
    try {
      await api.retryJobNow(jobId);
      pushToast({ type: 'info', title: '已触发立即重试' });
      await Promise.resolve(onJobsChanged());
    } catch (err) {
      pushToast({ type: 'error', title: '立即重试失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setRetryingJobIds((prev) => prev.filter((id) => id !== jobId));
    }
  };

  const handleCancelJob = async (jobId: string) => {
    try {
      await api.cancelJob(jobId);
      pushToast({ type: 'info', title: '已取消后台创建任务' });
      onJobsChanged();
    } catch (err) {
      pushToast({ type: 'error', title: '取消失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  useEffect(() => {
    if (sessions.length === 0) return;
    if (!selectedKey) {
      const firstManaged = sessions.find((s) => !s.is_orphan) || sessions[0];
      setSelectedKey(getSessionKey(firstManaged));
      return;
    }
    const cur = sessions.find((s) => getSessionKey(s) === selectedKey);
    if (!cur) {
      // If selected orphan key disappeared after sessions.json reconciliation, match by endpoint or pick first non-orphan.
      let prevEndpoint = '';
      if (selectedKey.includes('::?::')) {
        prevEndpoint = selectedKey.split('::?::')[1] || '';
      } else if (selectedKey.includes('::orphan::')) {
        prevEndpoint = selectedKey.split('::orphan::')[1] || '';
      }
      const matched =
        (prevEndpoint && sessions.find((s) => !s.is_orphan && s.endpoint === prevEndpoint)) ||
        sessions.find((s) => !s.is_orphan) ||
        sessions[0];
      setSelectedKey(matched ? getSessionKey(matched) : '');
      setTelemetry(null);
      return;
    }
    if (cur.is_orphan) {
      const sameEndpointManaged = cur.endpoint
        ? sessions.find((s) => !s.is_orphan && s.endpoint === cur.endpoint)
        : undefined;
      if (sameEndpointManaged) {
        setSelectedKey(getSessionKey(sameEndpointManaged));
        setTelemetry(null);
      }
    }
  }, [sessions, selectedKey]);

  const selectedSession = sessions.find((s) => getSessionKey(s) === selectedKey) || null;

  const fetchTelemetry = async (sessionKey: string, force = false) => {
    if (!sessionKey || sessionKey === '?' || sessionKey.endsWith('::?')) return;
    const reqId = ++telemetryReqIdRef.current;
    setLoadingTel(true);
    try {
      const data = await api.telemetry(sessionKey, force);
      if (telemetryReqIdRef.current !== reqId) return;
      setTelemetry(data);
      if (data.rclone_quota?.has_quota) {
        setRcloneQuota(data.rclone_quota);
      }
      const sessObj = sessions.find((s) => getSessionKey(s) === sessionKey);
      const configured = Boolean(data.rclone_configured ?? sessObj?.rclone_configured);
      if (configured && (force || !data.rclone_quota?.has_quota)) {
        void api
          .jasnaRcloneAbout(sessionKey, undefined, force)
          .then((q) => {
            if (telemetryReqIdRef.current === reqId && q?.has_quota) {
              setRcloneQuota(q);
            }
          })
          .catch(() => {
            // ignore silent cloud quota error
          });
      }
    } catch (err) {
      if (telemetryReqIdRef.current !== reqId) return;
      pushToast({
        type: 'error',
        title: `采集 ${sessionKey} 硬件遥测失败`,
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      if (telemetryReqIdRef.current === reqId) {
        setLoadingTel(false);
      }
    }
  };

  useEffect(() => {
    setAdoptNameInput('');
    if (!selectedKey || !selectedSession || selectedSession.is_orphan) {
      telemetryReqIdRef.current += 1;
      setTelemetry(null);
      setRcloneQuota(null);
      setLoadingTel(false);
      return;
    }
    setTelemetry(null);
    setRcloneQuota(selectedSession.rclone_quota?.has_quota ? selectedSession.rclone_quota : null);
    void fetchTelemetry(selectedKey, false);
  }, [selectedKey, selectedSession?.is_orphan]);

  const handleAdoptOrphan = async (session: SessionInfo, customName?: string) => {
    const key = getSessionKey(session);
    const trimmedName = customName?.trim() || undefined;
    setBusyAction(`adopt:${key}`);
    try {
      const res = await api.adoptOrphanSession({
        account_id: session.account_id,
        endpoint: session.endpoint,
        name: trimmedName,
        key,
      });
      setAdoptNameInput('');
      pushToast({
        type: 'success',
        title: `已纳管设备 ${res.session?.name || ''}`.trim(),
        detail: '现在可以配置节点、采集遥测、打开终端/文件或运行 Jasna 任务',
      });
      if (res.key || res.session) {
        setSelectedKey(res.key || getSessionKey(res.session));
      }
      onRefresh();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '纳管孤立设备失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyAction('');
    }
  };

  const handleStop = async (session: SessionInfo) => {
    const key = getSessionKey(session);
    const displayName = session.is_orphan ? session.endpoint : session.name;
    const label = session.account_name ? `[${session.account_name}] ${displayName}` : displayName;
    const jasnaInfo = getNodeRunningJasnaInfo(session, taskPool);
    if (colabBlockStopWhenJasnaRunning && jasnaInfo.running) {
      pushToast({
        type: 'warning',
        title: `已禁止释放设备 ${label}`,
        detail: `当前有 ${jasnaInfo.count} 个 Jasna 任务正在运行，系统设置已开启「运行 Jasna 任务时禁止释放 Colab 设备」。`,
      });
      return;
    }

    const ok = await confirm({
      title: session.is_orphan ? `释放并删除孤立 Colab 实例 "${label}"？` : `停止并释放 Colab 设备 "${label}"？`,
      description: '内存与临时数据将被清空，但持久化任务记录仍会保留。',
      confirmLabel: session.is_orphan ? '确认释放' : '确认停止',
      tone: 'danger',
    });
    if (!ok) return;

    if (jasnaInfo.running) {
      const forceOk = await confirm({
        title: `二次确认：设备 "${label}" 正在运行 Jasna 任务！`,
        description: buildJasnaStopWarningDescription(jasnaInfo),
        confirmLabel: '强制停止并释放',
        cancelLabel: '暂不释放',
        tone: 'danger',
      });
      if (!forceOk) return;
    }

    setBusyAction(`stop:${key}`);
    try {
      if (session.is_orphan) {
        await api.stopOrphanSession({
          account_id: session.account_id,
          endpoint: session.endpoint,
          key,
        });
        pushToast({ type: 'success', title: `孤立实例 ${label} 已释放` });
      } else {
        await api.stopSession(key);
        pushToast({ type: 'success', title: `设备 ${label} 已停止并释放` });
      }
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: session.is_orphan ? '释放孤立实例失败' : '停止设备失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  const handleStopIdle = async () => {
    const ok = await confirm({
      title: '释放全部闲置 Colab 设备？',
      description: '将停止当前筛选范围内所有处于 IDLE 状态的 Colab 设备以节省算力。',
      confirmLabel: '全部释放',
      tone: 'warning',
    });
    if (!ok) return;
    setBusyAction('stop-idle');
    try {
      const res = await api.stopIdleSessions(accountScope !== 'all' ? accountScope : undefined);
      pushToast({
        type: 'success',
        title: `已停止 ${res.stopped?.length || 0} 台闲置设备`,
        detail: res.stopped?.join(', ') || undefined,
      });
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '批量停止失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  const handleRestartKernel = async (session: SessionInfo) => {
    const key = getSessionKey(session);
    const label = session.account_name ? `[${session.account_name}] ${session.name}` : session.name;
    const ok = await confirm({
      title: `重启设备 "${label}" 的内核？`,
      description: '内核内存变量会被重置，VM 本身保持在线。',
      confirmLabel: '确认重启',
      tone: 'warning',
    });
    if (!ok) return;
    setBusyAction(`restart:${key}`);
    try {
      await api.restartKernel(key);
      pushToast({ type: 'success', title: `设备 ${label} 内核已重启` });
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '重启内核失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  const colabEnabled = Boolean(health?.colab_enabled);
  const sourceSessions = allSessions || sessions;
  const totalActiveNodeCount = sourceSessions.filter((s) => !s.is_orphan).length;
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);
  const localGroupCount = sourceSessions.filter((s) => s.provider === 'local').length;
  const sshGroupCount = sourceSessions.filter((s) => s.provider === 'ssh').length;
  const colabGroupCount = sourceSessions.filter((s) => !s.provider || s.provider === 'colab').length;
  const showLocalGroup = localGroupCount > 0 || Boolean(localNodeState?.node.enabled) || accountScope === 'provider:local';
  const showSSHGroup = sshGroupCount > 0 || sshNodes.length > 0 || accountScope === 'provider:ssh';
  const showColabGroup = colabEnabled || colabGroupCount > 0 || accountScope === 'provider:colab';
  const enabledColabAccounts = colabEnabled ? accounts.filter((a) => a.enabled) : [];
  const showGroupTabs = (showLocalGroup ? 1 : 0) + (showSSHGroup ? 1 : 0) + (showColabGroup ? 1 : 0) + enabledColabAccounts.length >= 1;

  return (
    <div className="w-full space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold">算力节点管理</h2>
          <p className="text-xs text-slate-500 dark:text-slate-400">
            先添加设备成为算力节点（本机/SSH 直连，或 Colab 先登账号再建设备），随后即可部署与运行 Jasna
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => onOpenWizard()}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 shadow-sm cursor-pointer"
          >
            <Sparkles className="w-4 h-4" /> 添加节点向导
          </button>
          {localNodeState?.supported &&
            (localNodeState.node.enabled ? (
              <button
                type="button"
                onClick={() => setLocalNodeModalOpen(true)}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-emerald-500/40 bg-emerald-500/10 text-emerald-600 dark:text-emerald-500 hover:bg-emerald-500/20 cursor-pointer"
              >
                <Power className="w-3.5 h-3.5" />
                配置本机 GPU
              </button>
            ) : (
              <button
                type="button"
                onClick={() => onOpenWizard('local')}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-semibold border border-emerald-500/40 bg-emerald-500/10 text-emerald-600 dark:text-emerald-500 hover:bg-emerald-500/20 cursor-pointer"
              >
                <Plus className="w-3.5 h-3.5" /> 添加本机 GPU
              </button>
            ))}
          <button
            type="button"
            onClick={() => {
              setEditingSSHNode(null);
              setSshNodeModalOpen(true);
            }}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-semibold border border-sky-500/40 bg-sky-500/10 text-sky-500 hover:bg-sky-500/20 cursor-pointer"
          >
            <Plus className="w-3.5 h-3.5" /> 添加 SSH 服务器
          </button>
          {colabEnabled ? (
            <>
              <button
                type="button"
                onClick={() => onNavigate('accounts')}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <Users className="w-3.5 h-3.5 text-amber-500" /> Colab 账号
              </button>
              <button
                type="button"
                onClick={onOpenCreate}
                className={`inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs ${CREATE_COLAB_BTN_TINTED_CLASS}`}
              >
                <Cloud className="w-3.5 h-3.5" /> {CREATE_COLAB_DEVICE_LABEL}
              </button>
              <button
                type="button"
                onClick={handleStopIdle}
                disabled={busyAction === 'stop-idle' || sessions.every((s) => s.is_orphan || s.status === 'BUSY' || (s.provider && s.provider !== 'colab'))}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-rose-500/40 text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 disabled:opacity-40 cursor-pointer"
              >
                <PowerOff className="w-3.5 h-3.5" />
                释放闲置 Colab
              </button>
            </>
          ) : (
            <button
              type="button"
              onClick={() => onOpenWizard('colab')}
              className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <Cloud className="w-3.5 h-3.5 text-amber-500" /> 接入 Google Colab
            </button>
          )}
        </div>
      </div>

      {/* Configured Private SSH Servers & Local Node Bar */}
      {sshNodes.length > 0 && (
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/60 p-4 space-y-2.5">
          <div className="flex items-center justify-between">
            <div className="text-xs font-semibold text-slate-600 dark:text-slate-300 flex items-center gap-1.5">
              <Server className="w-3.5 h-3.5 text-sky-500" />
              已配置私有 SSH 服务器 ({sshNodes.length})
            </div>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5">
            {sshNodes.map((n) => (
              <div
                key={n.id}
                className={`rounded-xl border p-3 flex items-center justify-between gap-2 text-xs ${
                  n.enabled
                    ? 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60'
                    : 'border-slate-200/60 dark:border-slate-800/50 opacity-60'
                }`}
              >
                <div className="min-w-0">
                  <div className="font-semibold truncate flex items-center gap-1.5">
                    <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(n.color || 'sky')}`} />
                    <span className="truncate">{n.name}</span>
                    {!n.enabled && <span className="text-[10px] px-1.5 rounded bg-slate-700 text-slate-300 shrink-0">已禁用</span>}
                    {n.sudo_enabled && (n.user || '').trim().toLowerCase() !== 'root' && (
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-500 font-medium shrink-0">
                        sudo -&gt; root
                      </span>
                    )}
                  </div>
                  <div className="text-[11px] text-slate-500 font-mono truncate">
                    {n.user}@{n.host}:{n.port} ({n.auth_type})
                  </div>
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  <button
                    type="button"
                    onClick={() => void handleTestSSHNode(n.id)}
                    disabled={busyAction === `test-ssh:${n.id}`}
                    title="测试 SSH 连通性与 GPU"
                    className="p-1.5 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-800 text-sky-500 cursor-pointer"
                  >
                    {busyAction === `test-ssh:${n.id}` ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Wifi className="w-3.5 h-3.5" />}
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setEditingSSHNode(n);
                      setSshNodeModalOpen(true);
                    }}
                    title="编辑 SSH 节点配置"
                    className="p-1.5 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-800 text-slate-400 cursor-pointer"
                  >
                    <Edit3 className="w-3.5 h-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDeleteSSHNode(n)}
                    disabled={busyAction === `del-ssh:${n.id}`}
                    title="删除 SSH 节点"
                    className="p-1.5 rounded-lg hover:bg-rose-500/15 text-rose-400 cursor-pointer"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Group & Account Filter Bar */}
      {showGroupTabs && (
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => onChangeAccountScope?.('all')}
            className={`px-3 py-1.5 rounded-full text-xs font-medium border transition-colors cursor-pointer ${
              accountScope === 'all'
                ? 'border-amber-500 bg-amber-500/15 text-amber-500'
                : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100'
            }`}
          >
            全部分组 ({sourceSessions.length})
          </button>
          {showLocalGroup && (
            <button
              type="button"
              onClick={() => onChangeAccountScope?.(accountScope === 'provider:local' ? 'all' : 'provider:local')}
              className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-full text-xs font-medium border transition-colors cursor-pointer ${
                accountScope === 'provider:local'
                  ? 'border-emerald-500 bg-emerald-500/15 text-emerald-500'
                  : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100'
              }`}
            >
              <Cpu className="w-3.5 h-3.5 text-emerald-500" />
              <span>本机 GPU</span>
              <span className="text-[10px] opacity-75">({localGroupCount})</span>
            </button>
          )}
          {showSSHGroup && (
            <button
              type="button"
              onClick={() => onChangeAccountScope?.(accountScope === 'provider:ssh' ? 'all' : 'provider:ssh')}
              className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-full text-xs font-medium border transition-colors cursor-pointer ${
                accountScope === 'provider:ssh'
                  ? 'border-cyan-500 bg-cyan-500/15 text-cyan-700 dark:text-cyan-300'
                  : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100'
              }`}
            >
              <Server className="w-3.5 h-3.5 text-cyan-500" />
              <span>私有 SSH</span>
              <span className="text-[10px] opacity-75">({sshGroupCount})</span>
            </button>
          )}
          {showColabGroup && (
            <button
              type="button"
              onClick={() => onChangeAccountScope?.(accountScope === 'provider:colab' ? 'all' : 'provider:colab')}
              className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-full text-xs font-medium border transition-colors cursor-pointer ${
                accountScope === 'provider:colab'
                  ? 'border-amber-500 bg-amber-500/15 text-amber-600 dark:text-amber-400'
                  : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100'
              }`}
            >
              <Cloud className="w-3.5 h-3.5 text-amber-500" />
              <span>Colab</span>
              <span className="text-[10px] opacity-75">({colabGroupCount})</span>
            </button>
          )}
          {enabledColabAccounts.map((acc) => {
            const cnt = sourceSessions.filter(
              (s) => isColabSession(s) && (s.account_id || 'default') === acc.id
            ).length;
            const active = accountScope === acc.id;
            return (
              <button
                key={acc.id}
                type="button"
                onClick={() => onChangeAccountScope?.(active ? 'all' : acc.id)}
                className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-full text-xs font-medium border transition-colors cursor-pointer ${
                  active
                    ? 'border-amber-500 bg-amber-500/15 text-amber-500'
                    : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100'
                }`}
              >
                <span className={`w-2 h-2 rounded-full ${getAccountDotClass(acc.color)}`} />
                <span>{acc.name}</span>
                <span className="text-[10px] opacity-75">({cnt})</span>
              </button>
            );
          })}
        </div>
      )}

      <div className="grid grid-cols-1 xl:grid-cols-3 gap-6">
        {/* Background Provisioning Queue */}
        {provisionJobs.length > 0 && (
          <div className="xl:col-span-3 rounded-2xl border border-amber-500/30 bg-white dark:bg-slate-900/70 p-4 space-y-3">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <RefreshCw className={`w-4 h-4 text-amber-500 ${provisionJobs.some((j) => j.status === 'running' || j.status === 'retrying') ? 'animate-spin' : ''}`} />
                <h3 className="text-sm font-semibold">后台设备创建调度队列 ({provisionJobs.length})</h3>
              </div>
              <span className="text-[11px] text-slate-400">
                遇到 503 Service Unavailable / 资源紧缺时将自动在后台排队重试
              </span>
            </div>

            <div className="space-y-2.5">
              {provisionJobs.map((j) => {
                const isActive = j.status === 'pending' || j.status === 'running' || j.status === 'retrying';
                const remainSec =
                  j.status === 'retrying' && j.next_retry_at
                    ? Math.max(0, Math.ceil((new Date(j.next_retry_at).getTime() - nowMs) / 1000))
                    : 0;
                const expanded = expandedJobId === j.id;

                return (
                  <div
                    key={j.id}
                    className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5 space-y-2"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2 min-w-0">
                        {j.account_name && (
                          <AccountBadge
                            name={j.account_name}
                            color={accounts.find((a) => a.id === j.account_id || a.name === j.account_name)?.color}
                            compact
                          />
                        )}
                        <span className="text-sm font-semibold">{j.title}</span>
                        <span
                          className={`text-[11px] px-2 py-0.5 rounded-full font-medium inline-flex items-center gap-1 ${
                            j.status === 'succeeded'
                              ? 'bg-emerald-500/20 text-emerald-400'
                              : j.status === 'failed'
                              ? 'bg-rose-500/20 text-rose-400'
                              : j.status === 'retrying'
                              ? 'bg-amber-500/20 text-amber-400'
                              : j.status === 'cancelled'
                              ? 'bg-slate-600/30 text-slate-400'
                              : 'bg-sky-500/20 text-sky-400'
                          }`}
                        >
                          {j.status === 'running' && (
                            <>
                              <Loader2 className="w-3 h-3 animate-spin" />
                              第 {j.attempt || 1} 次尝试中
                            </>
                          )}
                          {j.status === 'retrying' && !retryingJobIds.includes(j.id) && (
                            <>
                              <Clock className="w-3 h-3" />
                              等待重试 · {remainSec}s 后第 {(j.attempt || 1) + 1} 次
                              {j.max_retries ? ` / 共${j.max_retries}次` : ''}
                            </>
                          )}
                          {j.status === 'pending' && '排队中'}
                          {j.status === 'succeeded' && `已成功 (第 ${j.attempt || 1} 次)`}
                          {j.status === 'failed' && `已失败 (共尝试 ${j.attempt || 1} 次)`}
                          {j.status === 'cancelled' && '已取消'}
                        </span>
                      </div>

                      <div className="flex items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => toggleJobLogs(j)}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          {expanded ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
                          日志
                        </button>
                        {j.status === 'retrying' && !retryingJobIds.includes(j.id) && (
                          <button
                            type="button"
                            onClick={() => handleRetryNow(j.id)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs bg-amber-500 text-slate-950 font-semibold hover:bg-amber-400 cursor-pointer"
                          >
                            <Play className="w-3 h-3 fill-current" /> 立即重试
                          </button>
                        )}
                        {isActive ? (
                          <button
                            type="button"
                            onClick={() => handleCancelJob(j.id)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                          >
                            <Square className="w-3 h-3 fill-current" /> 取消
                          </button>
                        ) : (
                          <button
                            type="button"
                            onClick={() => setDismissedJobIds((prev) => [...prev, j.id])}
                            title="隐藏此记录"
                            className="p-1 rounded-lg text-slate-400 hover:text-slate-700 dark:hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                          >
                            <X className="w-3.5 h-3.5" />
                          </button>
                        )}
                      </div>
                    </div>

                    {(j.last_error || j.hint) && j.status !== 'succeeded' && (
                      <div className="text-xs text-amber-800 dark:text-amber-300/90 bg-amber-500/10 border border-amber-500/20 rounded-lg px-3 py-1.5 break-words">
                        {j.hint || j.last_error}
                      </div>
                    )}

                    {expanded && (
                      <div className="rounded-lg bg-slate-950 border border-slate-800 p-2.5 font-mono text-[11px] max-h-48 overflow-y-auto space-y-0.5">
                        {expandedLogs.length === 0 ? (
                          <div className="text-slate-500">暂无日志...</div>
                        ) : (
                          expandedLogs.map((l) => (
                            <div
                              key={l.seq}
                              className={
                                l.stream === 'stderr'
                                  ? 'text-rose-400 whitespace-pre-wrap break-all'
                                  : l.stream === 'system'
                                  ? 'text-sky-400 whitespace-pre-wrap break-all'
                                  : 'text-emerald-300 whitespace-pre-wrap break-all'
                              }
                            >
                              {l.text}
                            </div>
                          ))
                        )}
                      </div>
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {/* Session Table */}
        <div className="xl:col-span-2 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 overflow-hidden">
          {sessions.length === 0 ? (
            totalActiveNodeCount > 0 && accountScope !== 'all' ? (
              <div className="p-4">
                <NodeRequiredEmptyState
                  featureTitle="算力节点列表"
                  featureDesc="切换为全部算力节点或通过向导继续接入新设备。"
                  totalNodeCount={totalActiveNodeCount}
                  accountScope={accountScope}
                  colabEnabled={colabEnabled}
                  hasReadyColabAccount={hasReadyColabAccount}
                  onResetScope={() => onChangeAccountScope?.('all')}
                  onOpenWizard={onOpenWizard}
                  onNavigate={onNavigate}
                  onOpenCreateColab={onOpenCreate}
                />
              </div>
            ) : (
              <div className="p-7 sm:p-10 text-center space-y-5">
                <Server className="w-10 h-10 text-amber-500 mx-auto" />
                <div className="space-y-1">
                  <div className="text-base font-semibold">添加第一台设备作为算力节点</div>
                  <p className="text-xs text-slate-500 dark:text-slate-400 max-w-lg mx-auto">
                    需先接入至少一台在线算力节点，随后即可前往「Jasna 工作室」「文件管理」「实时终端」部署与运行任务。
                  </p>
                </div>

                <div className={`grid grid-cols-1 ${localNodeState?.supported ? 'md:grid-cols-3' : 'md:grid-cols-2'} gap-3 text-left text-xs`}>
                  {localNodeState?.supported && (
                    <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3.5 space-y-2">
                      <div className="flex items-center justify-between font-semibold">
                        <span className="flex items-center gap-1.5">
                          <Cpu className="w-3.5 h-3.5 text-emerald-500" /> 本机 Linux GPU
                        </span>
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-500">直连节点</span>
                      </div>
                      <p className="text-[11px] text-slate-500">
                        手动添加并启用当前 Linux 主机作为算力节点。
                      </p>
                      <button
                        type="button"
                        onClick={() => onOpenWizard('local')}
                        className="text-[11px] font-semibold text-emerald-500 hover:underline cursor-pointer"
                      >
                        前往添加 →
                      </button>
                    </div>
                  )}

                  <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3.5 space-y-2">
                    <div className="flex items-center justify-between font-semibold">
                      <span className="flex items-center gap-1.5">
                        <Server className="w-3.5 h-3.5 text-sky-500" /> 私有 SSH 服务器
                      </span>
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-sky-500/15 text-sky-500">直连节点</span>
                    </div>
                    <p className="text-[11px] text-slate-500">
                      Ubuntu / Debian GPU 主机保存并连通后即成为算力节点。
                    </p>
                    <button
                      type="button"
                      onClick={() => onOpenWizard('ssh')}
                      className="text-[11px] font-semibold text-sky-500 hover:underline cursor-pointer"
                    >
                      接入 SSH →
                    </button>
                  </div>

                  <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3.5 space-y-2">
                    <div className="flex items-center justify-between font-semibold">
                      <span className="flex items-center gap-1.5">
                        <Cloud className="w-3.5 h-3.5 text-amber-500" /> Google Colab
                      </span>
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-500">先账号再设备</span>
                    </div>
                    <p className="text-[11px] text-slate-500">
                      先登录 Google 账号，再创建 GPU/TPU 设备成为算力节点。
                    </p>
                    <button
                      type="button"
                      onClick={() => onOpenWizard('colab')}
                      className="text-[11px] font-semibold text-amber-500 hover:underline cursor-pointer"
                    >
                      引导接入 →
                    </button>
                  </div>
                </div>

                <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
                  <button
                    type="button"
                    onClick={() => onOpenWizard()}
                    className="inline-flex items-center gap-1.5 px-5 py-2.5 rounded-xl text-xs font-semibold bg-amber-500 text-slate-950 hover:bg-amber-400 cursor-pointer"
                  >
                    <Sparkles className="w-4 h-4" /> 启动创建向导
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setEditingSSHNode(null);
                      setSshNodeModalOpen(true);
                    }}
                    className="inline-flex items-center gap-1.5 px-4 py-2.5 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                  >
                    <Plus className="w-3.5 h-3.5" /> 直接添加 SSH 服务器
                  </button>
                </div>
              </div>
            )
          ) : (
            <div className="divide-y divide-slate-200 dark:divide-slate-800">
              {sessions.map((s) => {
                const sessionKey = getSessionKey(s);
                const active = sessionKey === selectedKey && (!s.is_orphan || selectedSession?.endpoint === s.endpoint);
                const hasLimit =
                  s.capabilities?.has_runtime_limit !== undefined
                    ? s.capabilities.has_runtime_limit
                    : !s.provider || s.provider === 'colab';
                const runtimeStats = hasLimit
                  ? getSessionRuntimeStats(
                      s.created_at,
                      nowMs,
                      runtimeAlertIntervalHours,
                      resolveSessionMaxRuntimeHours(s, accounts, colabRuntimeLimits),
                      undefined,
                      colabRuntimeLimits
                    )
                  : null;
                const kernelMeta = getColabKernelBadgeMeta(s, nowMs);
                const colabUrl = getColabConnectURL(s);
                return (
                  <div
                    key={`${sessionKey}-${s.endpoint}`}
                    onClick={() => setSelectedKey(sessionKey)}
                    className={`p-4 cursor-pointer transition-colors ${
                      active ? 'bg-amber-500/5 border-l-4 border-l-amber-500' : 'hover:bg-slate-50 dark:hover:bg-slate-800/40'
                    }`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div className="space-y-1 min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          {s.provider === 'ssh' && s.account_color && (
                            <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(s.account_color)}`} />
                          )}
                          <span className="font-semibold text-sm">
                            {s.is_orphan ? '孤立服务端会话 [?]' : s.name}
                          </span>
                          <ProviderBadge provider={s.provider} compact />
                          {(!s.provider || s.provider === 'colab') && (
                            <AccountBadge
                              name={s.account_name}
                              color={s.account_color}
                              email={s.account_email}
                              compact
                            />
                          )}
                          <span
                            className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${
                              s.status === 'OFFLINE' || s.status === 'ERROR'
                                ? 'bg-rose-500/20 text-rose-400'
                                : s.status === 'BUSY'
                                ? 'bg-amber-500/20 text-amber-400'
                                : 'bg-emerald-500/20 text-emerald-400'
                            }`}
                          >
                            {s.status}
                            {s.running ? ` (${s.running})` : ''}
                          </span>
                          {kernelMeta && (
                            <span
                              title={kernelMeta.tooltip}
                              className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${kernelMeta.badgeClass}`}
                            >
                              {kernelMeta.badgeText}
                            </span>
                          )}
                          {(s.hardware || s.os_info) && (
                            <span className="text-[11px] px-2 py-0.5 rounded-md bg-slate-100 dark:bg-slate-800 font-semibold">
                              {[s.hardware, s.os_info || s.shape].filter(Boolean).join(' · ')}
                            </span>
                          )}
                        </div>
                        <div className="text-xs text-slate-500 font-mono">
                          Endpoint: {s.endpoint}
                          {s.work_dir ? ` · WorkDir: ${s.work_dir}` : ''}
                          {s.kernel_id ? ` · Kernel: ${s.kernel_id.slice(0, 8)}...` : ''}
                        </div>
                        {s.colab_status_source === 'runtime_api' && kernelMeta?.lastActivityLocal && (
                          <div className="text-[11px] text-slate-400">
                            Colab 内核最近活跃: <span className="font-mono">{kernelMeta.lastActivityLocal}</span>
                            {kernelMeta.idleText ? `（${kernelMeta.idleText}）` : ''} · 连接数:{' '}
                            <span className="font-mono">{kernelMeta.connections ?? 0}</span>
                          </div>
                        )}
                        {s.connection_error && (
                          <div className="text-xs text-rose-400">
                            连接异常: {s.connection_error}
                          </div>
                        )}
                        {runtimeStats && (
                          <div className="pt-1 space-y-1 max-w-md">
                            <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px]">
                              <span className="inline-flex items-center gap-1 text-slate-400">
                                <Clock className="w-3 h-3" />
                                剩余使用时间{' '}
                                <strong
                                  className={`font-mono ${
                                    runtimeStats.inFinalCountdown || runtimeStats.level === 'critical'
                                      ? 'text-rose-400'
                                      : runtimeStats.level === 'warning'
                                      ? 'text-amber-400'
                                      : 'text-emerald-400'
                                  }`}
                                >
                                  {runtimeStats.remainingText}
                                </strong>
                              </span>
                              <span className="font-mono text-slate-400">
                                （预计 {runtimeStats.expiresAtText} 回收 · 上限 {formatRuntimeHours(runtimeStats.maxRuntimeHours)}h）
                              </span>
                              {runtimeStats.nextAlertLabel && (
                                <span className="text-slate-500">· {runtimeStats.nextAlertLabel}</span>
                              )}
                            </div>
                            <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                              <div
                                className={`h-full rounded-full transition-all ${
                                  runtimeStats.inFinalCountdown || runtimeStats.level === 'critical'
                                    ? 'bg-rose-500'
                                    : runtimeStats.level === 'warning'
                                    ? 'bg-amber-500'
                                    : 'bg-emerald-500'
                                }`}
                                style={{ width: `${runtimeStats.remainingPercent}%` }}
                              />
                            </div>
                          </div>
                        )}
                        {s.last_execution && (
                          <div className="text-[11px] text-slate-400">
                            最近执行: <span className="font-mono">{s.last_execution.file}</span>{' '}
                            {s.last_execution.cell && `(${s.last_execution.cell})`} @ {s.last_execution.time}
                          </div>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
                        {s.is_orphan ? (
                          <>
                            <button
                              type="button"
                              onClick={() => void handleAdoptOrphan(s)}
                              disabled={busyAction === `adopt:${sessionKey}` || busyAction === `stop:${sessionKey}`}
                              title="写入本地会话索引，使其可直接配置、使用与管理"
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-emerald-500/15 hover:bg-emerald-500/25 text-emerald-700 dark:text-emerald-300 text-xs font-medium cursor-pointer disabled:opacity-60"
                            >
                              {busyAction === `adopt:${sessionKey}` ? (
                                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                              ) : (
                                <CheckCircle2 className="w-3.5 h-3.5" />
                              )}
                              纳管启用
                            </button>
                            {colabUrl && (
                              <a
                                href={colabUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                title={getColabConnectTooltip(s)}
                                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-orange-500/15 hover:bg-orange-500/25 text-orange-600 dark:text-orange-400 text-xs font-medium"
                              >
                                <ExternalLink className="w-3.5 h-3.5" /> Colab 官网
                              </a>
                            )}
                            <button
                              type="button"
                              onClick={() => void handleStop(s)}
                              disabled={busyAction === `stop:${sessionKey}` || busyAction === `adopt:${sessionKey}`}
                              title="直接释放并删除此孤立 Colab 实例"
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-rose-500/15 hover:bg-rose-500/25 text-rose-600 dark:text-rose-400 text-xs font-medium cursor-pointer disabled:opacity-60"
                            >
                              {busyAction === `stop:${sessionKey}` ? (
                                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                              ) : (
                                <Trash2 className="w-3.5 h-3.5" />
                              )}
                              释放
                            </button>
                          </>
                        ) : (
                          <>
                            <button
                              type="button"
                              onClick={() => onNavigate('jasna', sessionKey)}
                              title="在 Jasna 工作室中使用该节点"
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-amber-500/15 hover:bg-amber-500/25 text-amber-600 dark:text-amber-500 text-xs font-medium cursor-pointer"
                            >
                              <Film className="w-3.5 h-3.5" /> Jasna
                            </button>
                            <button
                              type="button"
                              onClick={() => onNavigate('terminal', sessionKey)}
                              title="打开实时终端"
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-emerald-600 dark:text-emerald-400 text-xs font-medium cursor-pointer"
                            >
                              <TerminalSquare className="w-3.5 h-3.5" /> 终端
                            </button>
                            <button
                              type="button"
                              onClick={() => onNavigate('files', sessionKey)}
                              title="管理节点文件"
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-amber-600 dark:text-amber-400 text-xs font-medium cursor-pointer"
                            >
                              <FolderOpen className="w-3.5 h-3.5" /> 文件
                            </button>
                            <button
                              type="button"
                              onClick={() => setPreflightSession(sessionKey)}
                              title="运行 Ubuntu/Debian/GPU 环境预检"
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-sky-600 dark:text-sky-400 text-xs font-medium cursor-pointer"
                            >
                              <ShieldCheck className="w-3.5 h-3.5" /> 预检
                            </button>
                            {colabUrl && (
                              <a
                                href={colabUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                title={getColabConnectTooltip(s)}
                                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-orange-500/15 hover:bg-orange-500/25 text-orange-600 dark:text-orange-400 text-xs font-medium"
                              >
                                <ExternalLink className="w-3.5 h-3.5" /> Colab 官网
                              </a>
                            )}
                            {((s.capabilities?.supports_restart_kernel ?? s.capabilities?.can_restart_kernel) ||
                              s.provider !== 'local' ||
                              (s.capabilities?.supports_stop ?? s.capabilities?.can_stop)) && (
                              <span className="h-4 w-px bg-slate-200 dark:bg-slate-800 mx-0.5 hidden sm:inline-block" />
                            )}
                            {(s.capabilities?.supports_restart_kernel ?? s.capabilities?.can_restart_kernel) && (
                              <button
                                type="button"
                                onClick={() => onNavigate('workbench', sessionKey)}
                                title="在 Notebook 工作台执行代码"
                                className="p-1.5 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-sky-600 dark:text-sky-400 cursor-pointer"
                              >
                                <Code2 className="w-4 h-4" />
                              </button>
                            )}
                            {s.provider !== 'local' && (
                              <button
                                type="button"
                                onClick={() => setSshModalSession(sessionKey)}
                                title="SSH 与 VS Code 连接配置"
                                className="p-1.5 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-violet-600 dark:text-violet-400 cursor-pointer"
                              >
                                <KeyRound className="w-4 h-4" />
                              </button>
                            )}
                            {(s.capabilities?.supports_restart_kernel ?? s.capabilities?.can_restart_kernel) && (
                              <button
                                type="button"
                                onClick={() => handleRestartKernel(s)}
                                disabled={busyAction === `restart:${sessionKey}`}
                                title="重启内核 (保留 VM)"
                                className="p-1.5 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-600 dark:text-slate-300 cursor-pointer"
                              >
                                <RotateCcw className={`w-4 h-4 ${busyAction === `restart:${sessionKey}` ? 'animate-spin' : ''}`} />
                              </button>
                            )}
                            {(s.capabilities?.supports_stop ?? s.capabilities?.can_stop) && (() => {
                              const stopBlockedByJasna =
                                Boolean(colabBlockStopWhenJasnaRunning) &&
                                getNodeRunningJasnaInfo(s, taskPool).running;
                              return (
                                <button
                                  type="button"
                                  onClick={() => handleStop(s)}
                                  disabled={busyAction === `stop:${sessionKey}` || stopBlockedByJasna}
                                  title={
                                    stopBlockedByJasna
                                      ? '当前有 Jasna 任务正在运行，系统设置已禁止释放设备'
                                      : '停止并释放 Colab 设备'
                                  }
                                  className="p-1.5 rounded-lg bg-rose-500/15 hover:bg-rose-500/25 text-rose-600 dark:text-rose-400 cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                                >
                                  {busyAction === `stop:${sessionKey}` ? (
                                    <Loader2 className="w-4 h-4 animate-spin" />
                                  ) : (
                                    <Square className="w-4 h-4 fill-current" />
                                  )}
                                </button>
                              );
                            })()}
                          </>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        {/* Telemetry Inspector Panel */}
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
          <div className="flex items-center justify-between">
            <div>
              <h3 className="text-base font-semibold">设备硬件遥测</h3>
              <p className="text-xs text-slate-500 flex items-center gap-1.5">
                <span>
                  {selectedSession ? `目标: ${selectedSession.is_orphan ? '[?]' : selectedSession.name}` : '请先在左侧选择设备'}
                </span>
                {selectedSession?.account_name && (
                  <AccountBadge name={selectedSession.account_name} color={selectedSession.account_color} compact />
                )}
              </p>
            </div>
            {selectedSession && !selectedSession.is_orphan && (
              <button
                type="button"
                onClick={() => fetchTelemetry(getSessionKey(selectedSession), true)}
                disabled={loadingTel}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs font-medium bg-amber-500/15 text-amber-600 dark:text-amber-500 hover:bg-amber-500/25 cursor-pointer"
              >
                {loadingTel ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
                采集指标
              </button>
            )}
          </div>

          {(() => {
            const selectedColabUrl = getColabConnectURL(selectedSession);
            if (!selectedSession || !selectedColabUrl) return null;
            const subLabel = selectedSession.account_email || selectedSession.endpoint;
            return (
              <div className="rounded-xl border border-orange-500/25 bg-orange-500/5 px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs">
                <div className="min-w-0">
                  <div className="font-semibold text-orange-600 dark:text-orange-400">Colab 官网直达</div>
                  {subLabel && (
                    <div className="text-[11px] text-slate-500 dark:text-slate-400 font-mono truncate" title={subLabel}>
                      {subLabel}
                    </div>
                  )}
                </div>
                <div className="flex items-center gap-1.5 shrink-0">
                  <button
                    type="button"
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(selectedColabUrl);
                        pushToast({ type: 'success', title: '已复制 Colab 官网直达地址' });
                      } catch (err) {
                        pushToast({
                          type: 'error',
                          title: '复制地址失败',
                          detail: err instanceof Error ? err.message : String(err),
                        });
                      }
                    }}
                    title="复制 Colab 官网直达地址"
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-600 dark:text-slate-300 font-medium cursor-pointer"
                  >
                    <Copy className="w-3.5 h-3.5" /> 复制地址
                  </button>
                  <a
                    href={selectedColabUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    title={getColabConnectTooltip(selectedSession)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-orange-500/15 hover:bg-orange-500/25 text-orange-600 dark:text-orange-400 font-semibold"
                  >
                    <ExternalLink className="w-3.5 h-3.5" /> 打开官网
                  </a>
                </div>
              </div>
            );
          })()}

          {!selectedSession ? (
            <div className="text-xs text-slate-500 py-10 text-center">选择一台算力节点后将自动获取硬件遥测信息</div>
          ) : selectedSession.is_orphan ? (
            <div className="rounded-xl bg-amber-500/10 border border-amber-500/30 p-4 text-xs space-y-3">
              <div className="space-y-1 text-amber-900 dark:text-amber-200">
                <div className="font-semibold text-sm">孤立服务端会话 [?]</div>
                <p className="text-amber-800/90 dark:text-amber-200/80">
                  该实例在 Google Colab 服务端运行，但当前账号本地 <span className="font-mono">sessions.json</span> 缺少代理凭证记录（可能由网页端或其他机器创建）。
                </p>
              </div>
              <div className="rounded-lg bg-white/70 dark:bg-slate-950/60 border border-amber-500/20 p-2.5 space-y-1 text-[11px] font-mono text-slate-600 dark:text-slate-300">
                <div>Endpoint: {selectedSession.endpoint}</div>
                <div>规格: {[selectedSession.hardware, selectedSession.shape].filter(Boolean).join(' · ') || 'Colab VM'}</div>
              </div>
              <div className="space-y-1.5">
                <label className="block text-[11px] font-medium text-slate-600 dark:text-slate-300">
                  自定义设备名（可选，留空将自动命名）
                </label>
                <input
                  type="text"
                  value={adoptNameInput}
                  onChange={(e) => setAdoptNameInput(e.target.value)}
                  placeholder="例如: t4-c3rbwh（留空自动生成）"
                  className="w-full px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 text-xs font-mono focus:outline-none focus:ring-2 focus:ring-emerald-500/40"
                />
              </div>
              <div className="flex flex-wrap items-center gap-2 pt-1">
                <button
                  type="button"
                  onClick={() => void handleAdoptOrphan(selectedSession, adoptNameInput)}
                  disabled={busyAction === `adopt:${selectedKey}` || busyAction === `stop:${selectedKey}`}
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg bg-emerald-500 text-slate-950 font-semibold hover:bg-emerald-400 cursor-pointer disabled:opacity-60"
                >
                  {busyAction === `adopt:${selectedKey}` ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <CheckCircle2 className="w-3.5 h-3.5" />
                  )}
                  纳管并启用设备
                </button>
                <button
                  type="button"
                  onClick={() => void handleStop(selectedSession)}
                  disabled={busyAction === `stop:${selectedKey}` || busyAction === `adopt:${selectedKey}`}
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 font-medium cursor-pointer disabled:opacity-60"
                >
                  {busyAction === `stop:${selectedKey}` ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <Trash2 className="w-3.5 h-3.5" />
                  )}
                  释放并删除实例
                </button>
              </div>
            </div>
          ) : !telemetry ? (
            loadingTel ? (
              <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-800 p-8 text-center space-y-3">
                <Loader2 className="w-6 h-6 animate-spin text-amber-500 mx-auto" />
                <div className="text-xs text-slate-500">正在获取设备硬件遥测信息...</div>
              </div>
            ) : (
              <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-800 p-8 text-center space-y-3">
                <Activity className="w-8 h-8 text-slate-400 mx-auto" />
                <div className="text-xs text-slate-500">未能获取硬件遥测，可点击右上角“采集指标”重试</div>
              </div>
            )
          ) : (
            <div className="space-y-2.5 text-xs">
              {telemetry.gpus.length > 0 && (
                <div className="space-y-2">
                  {telemetry.gpus.map((g, idx) => (
                    <div key={idx} className="rounded-xl border border-emerald-500/25 bg-emerald-500/5 px-3 py-2.5 space-y-2">
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-semibold text-emerald-400 truncate" title={`GPU #${idx}: ${g.name}`}>
                          GPU #{idx}: {g.name}
                        </span>
                        <span
                          className={`shrink-0 inline-flex items-center gap-1 text-[11px] font-mono tabular-nums ${
                            g.temp_c >= 80 ? 'text-rose-400' : 'text-emerald-300/90'
                          }`}
                        >
                          <Thermometer className="w-3 h-3" /> {Math.round(g.temp_c)}°C · {g.power_w.toFixed(0)}W
                        </span>
                      </div>
                      <div className="grid grid-cols-2 gap-2.5">
                        <div className="space-y-1">
                          <div className="flex justify-between text-[11px]">
                            <span className="text-slate-400">负载</span>
                            <span className="font-mono tabular-nums text-emerald-400">{Math.round(g.util_percent)}%</span>
                          </div>
                          <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                            <div
                              className="h-full bg-emerald-500 rounded-full transition-all duration-300"
                              style={{ width: `${Math.min(100, Math.max(0, g.util_percent))}%` }}
                            />
                          </div>
                        </div>
                        <div className="space-y-1" title={`${g.mem_used_mb.toFixed(0)} / ${g.mem_total_mb.toFixed(0)} MB`}>
                          <div className="flex justify-between text-[11px]">
                            <span className="text-slate-400">显存</span>
                            <span className="font-mono tabular-nums text-indigo-300">
                              {(g.mem_used_mb / 1024).toFixed(1)}/{(g.mem_total_mb / 1024).toFixed(0)}G
                            </span>
                          </div>
                          <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                            <div
                              className="h-full bg-indigo-500 rounded-full transition-all duration-300"
                              style={{ width: `${g.mem_total_mb > 0 ? Math.min(100, (g.mem_used_mb / g.mem_total_mb) * 100) : 0}%` }}
                            />
                          </div>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              )}

              <div className="space-y-2.5 rounded-xl border border-slate-200 dark:border-slate-800 px-3 py-2.5">
                <div>
                  <div className="flex justify-between mb-1">
                    <span className="inline-flex items-center gap-1.5 text-slate-400">
                      <Cpu className="w-3.5 h-3.5" /> CPU ({telemetry.cpu_cores} 核 · Load {telemetry.load_1m})
                    </span>
                    <span className="font-mono">{telemetry.cpu_usage_percent}%</span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div className="h-full bg-sky-500 rounded-full" style={{ width: `${telemetry.cpu_usage_percent}%` }} />
                  </div>
                </div>

                <div>
                  <div className="flex justify-between mb-1">
                    <span className="inline-flex items-center gap-1.5 text-slate-400">
                      <MemoryStick className="w-3.5 h-3.5" /> 内存 (RAM)
                    </span>
                    <span className="font-mono">
                      {(telemetry.ram_used_mb / 1024).toFixed(1)} / {(telemetry.ram_total_mb / 1024).toFixed(1)} GB
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full bg-indigo-500 rounded-full"
                      style={{ width: `${telemetry.ram_total_mb > 0 ? (telemetry.ram_used_mb / telemetry.ram_total_mb) * 100 : 0}%` }}
                    />
                  </div>
                </div>

                {(() => {
                  const diskSummary = summarizeDisks(
                    telemetry.disks,
                    telemetry.disk_used_gb,
                    telemetry.disk_total_gb,
                    Math.max(0, telemetry.disk_total_gb - telemetry.disk_used_gb)
                  );
                  const activeCloudQuota = telemetry.rclone_quota?.has_quota
                    ? telemetry.rclone_quota
                    : rcloneQuota?.has_quota
                    ? rcloneQuota
                    : selectedSession.rclone_quota;
                  const detailTargets = summarizeStorageTargets(
                    telemetry.storage_targets && telemetry.storage_targets.length > 0
                      ? telemetry.storage_targets
                      : selectedSession.storage_targets,
                    activeCloudQuota,
                  );
                  const singleLabel =
                    diskSummary.disks[0]?.mount_point || selectedSession.work_dir || '/content';
                  const outputDiskMount = resolveOutputDiskMount(
                    selectedSession.output_dir,
                    diskSummary.disks.length > 0 ? diskSummary.disks : [{ mount_point: singleLabel }],
                    selectedSession.user,
                  );
                  const displayedLocalMounts =
                    diskSummary.count > 1
                      ? diskSummary.disks.map((d) => d.mount_point)
                      : [singleLabel];
                  const extraTargets = detailTargets.filter(
                    (st) =>
                      st.kind !== 'local_dir' ||
                      !st.mountPoint ||
                      !displayedLocalMounts.some((mp) => mp === st.mountPoint),
                  );
                  const singleMatchedOutput = isSameMountPoint(singleLabel, outputDiskMount);
                  const singleMatchedStorage =
                    diskSummary.count <= 1
                      ? isDiskStorageTarget(singleLabel, detailTargets)
                      : undefined;

                  return (
                    <>
                      {diskSummary.count > 1 ? (
                        <div className="space-y-2">
                          <div>
                            <div
                              className="flex justify-between mb-1"
                              title={`共 ${diskSummary.count} 块挂载磁盘 · 总可用 ${formatStorageGB(diskSummary.totalFreeGB)}`}
                            >
                              <span className="inline-flex items-center gap-1.5 text-slate-400">
                                <HardDrive className="w-3.5 h-3.5" /> 磁盘总计 ({diskSummary.count} 块)
                              </span>
                              <span className="font-mono">
                                {formatStorageGB(diskSummary.totalUsedGB)} / {formatStorageGB(diskSummary.totalSizeGB)}
                              </span>
                            </div>
                            <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                              <div
                                className="h-full bg-amber-500 rounded-full"
                                style={{ width: `${diskSummary.totalPct}%` }}
                              />
                            </div>
                          </div>
                          <div className="space-y-1 pl-2 border-l border-slate-200 dark:border-slate-800">
                            {diskSummary.disks.map((d) => {
                              const pct = d.total_gb > 0 ? Math.min(100, Math.round((d.used_gb / d.total_gb) * 100)) : 0;
                              const isOutputStorage = isSameMountPoint(d.mount_point, outputDiskMount);
                              const matchedStorage = isDiskStorageTarget(d.mount_point, detailTargets);
                              return (
                                <div
                                  key={d.mount_point}
                                  title={[
                                    d.device,
                                    d.fs_type,
                                    isOutputStorage && selectedSession.output_dir ? `存储盘: ${selectedSession.output_dir}` : '',
                                    matchedStorage ? `上传盘: ${matchedStorage.target}` : '',
                                    `可用 ${formatStorageGB(d.free_gb)}`,
                                  ]
                                    .filter(Boolean)
                                    .join(' · ')}
                                >
                                  <div className="flex items-center justify-between gap-2 text-[11px] mb-0.5">
                                    <span className="inline-flex items-center gap-1 min-w-0">
                                      <code className="font-mono text-slate-600 dark:text-slate-300 truncate">{d.mount_point}</code>
                                      {d.is_primary ? (
                                        <span className="px-1 py-0.5 rounded bg-amber-500/15 text-amber-600 dark:text-amber-500 text-[10px] shrink-0">工作盘</span>
                                      ) : d.mount_point === '/' ? (
                                        <span className="px-1 py-0.5 rounded bg-slate-500/15 text-slate-500 dark:text-slate-400 text-[10px] shrink-0">系统盘</span>
                                      ) : null}
                                      {isOutputStorage && (
                                        <span className="px-1 py-0.5 rounded bg-cyan-500/15 text-cyan-600 dark:text-cyan-400 text-[10px] shrink-0">存储盘</span>
                                      )}
                                      {matchedStorage && (
                                        <span className="px-1 py-0.5 rounded bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 text-[10px] shrink-0">上传盘</span>
                                      )}
                                    </span>
                                    <span className="font-mono text-slate-500 dark:text-slate-400 shrink-0">
                                      {formatStorageGB(d.used_gb)} / {formatStorageGB(d.total_gb)} (剩 {formatStorageGB(d.free_gb)})
                                    </span>
                                  </div>
                                  <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                                    <div
                                      className={`h-full rounded-full ${pct >= 85 || d.free_gb < 10 ? 'bg-amber-500' : 'bg-cyan-500'}`}
                                      style={{ width: `${pct}%` }}
                                    />
                                  </div>
                                </div>
                              );
                            })}
                          </div>
                        </div>
                      ) : (
                        <div
                          title={
                            [
                              singleMatchedOutput && selectedSession.output_dir ? `存储盘: ${selectedSession.output_dir}` : '',
                              singleMatchedStorage ? `上传盘: ${singleMatchedStorage.target}` : '',
                            ]
                              .filter(Boolean)
                              .join(' · ') || undefined
                          }
                        >
                          <div className="flex justify-between mb-1">
                            <span className="inline-flex items-center gap-1.5 text-slate-400">
                              <HardDrive className="w-3.5 h-3.5" /> {singleLabel} 磁盘
                              {singleMatchedOutput && (
                                <span className="px-1 py-0.5 rounded bg-cyan-500/15 text-cyan-600 dark:text-cyan-400 text-[10px] shrink-0">存储盘</span>
                              )}
                              {singleMatchedStorage && (
                                <span className="px-1 py-0.5 rounded bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 text-[10px] shrink-0">上传盘</span>
                              )}
                            </span>
                            <span className="font-mono">
                              {formatStorageGB(diskSummary.totalUsedGB)} / {formatStorageGB(diskSummary.totalSizeGB)}
                            </span>
                          </div>
                          <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                            <div
                              className="h-full bg-amber-500 rounded-full"
                              style={{ width: `${diskSummary.totalPct}%` }}
                            />
                          </div>
                        </div>
                      )}

                      {extraTargets.map((st) => {
                        const isClickableRclone = st.kind === 'rclone' && Boolean(onOpenRcloneFiles);
                        const sessKey = getSessionKey(selectedSession);
                        const iconCls =
                          st.kind === 'drive_mount'
                            ? 'text-sky-400'
                            : st.kind === 'local_dir'
                            ? 'text-violet-400'
                            : 'text-emerald-400';
                        const valCls = st.isCritical
                          ? 'text-rose-400'
                          : st.isLow
                          ? 'text-amber-400'
                          : st.kind === 'drive_mount'
                          ? 'text-sky-400'
                          : st.kind === 'local_dir'
                          ? 'text-violet-400'
                          : 'text-emerald-400';
                        const barCls = st.isCritical
                          ? 'bg-rose-500'
                          : st.isLow
                          ? 'bg-amber-500'
                          : st.kind === 'drive_mount'
                          ? 'bg-sky-500'
                          : st.kind === 'local_dir'
                          ? 'bg-violet-500'
                          : 'bg-emerald-500';
                        const body = (
                          <>
                            <div className="flex items-center justify-between gap-2 mb-1">
                              <span className="inline-flex items-center gap-1.5 min-w-0 text-slate-400">
                                {st.isCloud ? (
                                  <Cloud className={`w-3.5 h-3.5 shrink-0 ${iconCls}`} />
                                ) : (
                                  <HardDrive className={`w-3.5 h-3.5 shrink-0 ${iconCls}`} />
                                )}
                                <code className="font-mono text-slate-600 dark:text-slate-300 truncate">{st.displayTarget}</code>
                                <span className="px-1 py-0.5 rounded bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 text-[10px] shrink-0">
                                  {st.badgeLabel}
                                </span>
                              </span>
                              <span className={`font-mono tabular-nums shrink-0 ${valCls}`}>
                                {st.valueText}
                              </span>
                            </div>
                            <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                              <div
                                className={`h-full rounded-full transition-all duration-500 ${barCls}`}
                                style={{ width: `${st.pct}%` }}
                              />
                            </div>
                          </>
                        );
                        if (isClickableRclone) {
                          return (
                            <button
                              key={st.key}
                              type="button"
                              onClick={() => onOpenRcloneFiles?.(sessKey)}
                              title={`${st.tooltipText}（点击前往文件管理器查看）`}
                              className="w-full text-left rounded-lg -mx-1 px-1 py-1 hover:bg-slate-100/70 dark:hover:bg-slate-800/50 transition-colors cursor-pointer"
                            >
                              {body}
                            </button>
                          );
                        }
                        return (
                          <div key={st.key} title={st.tooltipText} className="w-full text-left py-0.5">
                            {body}
                          </div>
                        );
                      })}
                    </>
                  );
                })()}
              </div>

              <div className="rounded-xl border border-slate-200 dark:border-slate-800 px-3 py-2.5 space-y-1 text-[11px]">
                <div className="flex justify-between gap-2">
                  <span className="text-slate-500 shrink-0">Python / PyTorch</span>
                  <span className="font-mono text-right truncate">
                    {telemetry.python_version} {telemetry.torch_version ? `· Torch ${telemetry.torch_version}` : ''}
                  </span>
                </div>
                {(() => {
                  const cudaReady = Boolean(telemetry.cuda_available || telemetry.torch_cuda_available);
                  return (
                    <div className="flex justify-between gap-2">
                      <span className="text-slate-500 shrink-0">CUDA 可用性</span>
                      {telemetry.torch_cuda_available ? (
                        <span className="text-emerald-400 text-right">
                          {telemetry.cuda_version ? `可用 (${telemetry.cuda_version})` : '可用'}
                        </span>
                      ) : cudaReady ? (
                        <span
                          className="text-emerald-400 text-right"
                          title="系统 libcuda / NVIDIA 驱动已就绪；Jasna 使用独立内置运行时，无需在系统 Python 安装 PyTorch"
                        >
                          驱动就绪{telemetry.cuda_version ? ` (${telemetry.cuda_version})` : ''} · 未装系统 PyTorch
                        </span>
                      ) : (
                        <span className="text-slate-400 text-right">不可用</span>
                      )}
                    </div>
                  );
                })()}
                {(!selectedSession.provider || selectedSession.provider === 'colab') && (
                  <div className="flex justify-between">
                    <span className="text-slate-500">Google Drive 挂载</span>
                    <span className={telemetry.drive_mounted ? 'text-emerald-400' : 'text-slate-400'}>
                      {telemetry.drive_mounted ? '已挂载' : '未挂载'}
                    </span>
                  </div>
                )}
                <div className="flex justify-between">
                  <span className="text-slate-500">探测通道 / 主机</span>
                  <span className="font-mono">
                    {telemetry.probe_method} · {telemetry.hostname}
                  </span>
                </div>
              </div>
            </div>
          )}
        </div>
      </div>

      <Modal
        open={Boolean(preflightSession)}
        onClose={() => setPreflightSession(null)}
        title={`节点环境预检 — ${preflightSession || ''}`}
        icon={<ShieldCheck className="w-5 h-5 text-sky-500" />}
        maxWidth="5xl"
      >
        {preflightSession && <PreflightPanel session={preflightSession} />}
      </Modal>

      <LocalNodeModal
        open={localNodeModalOpen}
        initialNode={localNodeState?.node}
        supported={Boolean(localNodeState?.supported)}
        hostOS={localNodeState?.host_os}
        onClose={() => setLocalNodeModalOpen(false)}
        onSaved={(saved) => {
          setLocalNodeState((prev) => (prev ? { ...prev, node: saved } : prev));
          onRefresh();
        }}
      />

      <SSHNodeModal
        open={sshNodeModalOpen}
        editing={editingSSHNode}
        onClose={() => {
          setSshNodeModalOpen(false);
          setEditingSSHNode(null);
        }}
        onSaved={() => {
          void loadNodeConfigs();
          onRefresh();
        }}
      />
      <SSHConfigModal session={sshModalSession} onClose={() => setSshModalSession(null)} />
    </div>
  );
};
