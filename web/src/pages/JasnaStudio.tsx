import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  ArrowDownCircle,
  ArrowUpCircle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Cloud,
  CloudUpload,
  Copy,
  Download,
  FileText,
  Film,
  Folder,
  Gauge,
  GripVertical,
  HardDrive,
  KeyRound,
  ListOrdered,
  Loader2,
  MemoryStick,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Rocket,
  RotateCcw,
  Settings2,
  ShieldCheck,
  Square,
  TerminalSquare,
  Thermometer,
  Trash2,
  Unplug,
  Upload,
  X,
  Zap,
} from 'lucide-react';
import {
  api,
  subscribeJasnaLogsStream,
  subscribeJasnaStream,
  subscribeManagedTaskLogsStream,
} from '../api/client';
import type {
  AccountSummary,
  DownloadBatchStatus,
  HealthInfo,
  ManagedTask,
  TaskPoolSnapshot,
  JasnaConfig,
  JasnaConfigResponse,
  JasnaKeysSnapshot,
  JasnaOverview,
  JasnaStreamMode,
  JasnaTaskLogs,
  JasnaTaskStatus,
  NavTab,
  RcloneQuota,
  SessionInfo,
  SessionJasnaConfigResponse,
  SessionJasnaConfigUpdate,
  StreamConnectionState,
  WizardSource,
} from '../types';
import { pushRoute } from '../utils/router';
import {
  formatRuntimeHours,
  getSessionRuntimeStats,
  resolveSessionMaxRuntimeHours,
  type ColabRuntimeLimits,
} from '../utils/runtime';
import {
  formatStorageCompactGB,
  formatStorageGB,
  isDiskStorageTarget,
  isSameMountPoint,
  resolveOutputDiskMount,
  summarizeDisks,
  summarizeStorageTargets,
} from '../utils/storage';
import { getSessionKey, isAccountReadyForColab, ProviderBadge } from '../components/AccountBadge';
import { RcloneRemoteManagerModal } from '../components/RcloneRemoteManagerModal';
import { RCLONE_OAUTH_AUTH_SNIPPETS } from '../constants/rcloneProviders';
import { DriveMountWidget } from '../components/DriveMountWidget';
import { NodeSelect } from '../components/NodeSelect';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { PreflightPanel } from '../components/PreflightPanel';
import { FileManagerPanel } from '../components/FileManagerPanel';
import { RcloneFilesPanel } from '../components/RcloneFilesPanel';
import { useToast } from '../components/Toast';
import { CardActionButton } from '../components/ui/CardActionButton';
import { useConfirm } from '../components/ui/ConfirmDialog';
import { Modal } from '../components/ui/Modal';
import {
  DOWNLOAD_BATCH_STAGE_META,
  DownloadBatchRow,
  DownloadLogsModal,
  VideoDownloadPanel,
} from '../components/VideoDownloadPanel';
import { JasnaTaskDetailModal } from '../components/JasnaTaskDetailModal';
import { JasnaCreateTaskModal, type JasnaPrefillFilesInput } from '../components/JasnaCreateTaskModal';
import { JasnaTaskCenterPanel } from '../components/JasnaTaskCenterPanel';
import { JasnaBatchDeployModal } from '../components/JasnaBatchDeployModal';
import { JasnaKeyManagerModal } from '../components/JasnaKeyManagerModal';
import { TerminalModal, TerminalModalTarget } from '../components/TerminalModal';
import { TaskProgressMetricsLine, TaskStageStepper } from '../components/TaskStageProgress';
import {
  ACTIVE_TASK_STAGES,
  LOG_TAIL_OPTIONS,
  type LogTailOption,
  formatCompactModelLabel,
  formatGPUSummary,
  formatInputSourceLabel,
  formatPctValue,
  formatTaskDuration,
  formatTaskTime,
  formatUploadModeLabel,
  getTaskStageMeta,
  isMultiGPUCapableNode,
  parseTaskProgressMetrics,
  parseTaskRemainingTime,
  sortActiveStatusTasksForDisplay,
  stripStagePrefix,
  summarizeTaskTarget,
} from '../constants/jasna';

interface JasnaStudioProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  initialSession?: string;
  visible?: boolean;
  health?: HealthInfo | null;
  runtimeAlertIntervalHours?: number;
  colabRuntimeLimits?: ColabRuntimeLimits;
  taskPool?: TaskPoolSnapshot | null;
  jasnaKeys?: JasnaKeysSnapshot | null;
  globalStreamConnected?: boolean;
  onTaskPoolChange?: (snap: TaskPoolSnapshot) => void;
  onJasnaKeysChange?: (snap: JasnaKeysSnapshot) => void;
  onSelectSession?: (session: string) => void;
  onOpenWizard: (source?: WizardSource) => void;
  onOpenCreateColab?: () => void;
  onNavigate: (tab: NavTab) => void;
  onOpenRcloneFiles?: (session: string) => void;
  onOpenTerminal: (session: string, tabId: string, title: string) => void;
  onCreateJasnaTask?: (req: JasnaPrefillFilesInput) => void;
}

function getProgressBarColor(stage: string): string {
  switch (stage) {
    case 'failed':
      return 'bg-rose-500';
    case 'cancelled':
      return 'bg-slate-500';
    case 'waiting':
    case 'activating':
      return 'bg-amber-500';
    case 'scanning':
    case 'queued':
      return 'bg-sky-500';
    case 'encoding':
      return 'bg-violet-500';
    case 'upscaling':
      return 'bg-fuchsia-500';
    case 'exporting':
      return 'bg-cyan-500';
    case 'uploading':
      return 'bg-indigo-500';
    default:
      return 'bg-emerald-500';
  }
}

const globalActivatingSessions = new Set<string>();
const activatingListeners = new Set<() => void>();

function notifyActivatingSessions() {
  activatingListeners.forEach((fn) => fn());
}

export const JasnaStudio: React.FC<JasnaStudioProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  initialSession,
  visible = true,
  health,
  runtimeAlertIntervalHours = 6,
  colabRuntimeLimits,
  taskPool,
  jasnaKeys,
  globalStreamConnected = true,
  onTaskPoolChange,
  onJasnaKeysChange,
  onSelectSession,
  onOpenWizard,
  onOpenCreateColab,
  onNavigate,
  onOpenRcloneFiles,
  onOpenTerminal,
  onCreateJasnaTask,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();
  const activeSessions = useMemo(() => sessions.filter((s) => !s.is_orphan), [sessions]);
  const allActiveSessions = useMemo(
    () => (allSessions ?? sessions).filter((s) => !s.is_orphan),
    [allSessions, sessions]
  );
  const colabEnabled = Boolean(health?.colab_enabled);
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);

  const [nowMs, setNowMs] = useState(() => Date.now());
  const [overview, setOverview] = useState<JasnaOverview | null>(null);
  const [cfgMeta, setCfgMeta] = useState<JasnaConfigResponse | null>(null);
  const [sessionCfgMeta, setSessionCfgMeta] = useState<SessionJasnaConfigResponse | null>(null);
  const [loadingOverview, setLoadingOverview] = useState(false);
  const [streamMode, setStreamMode] = useState<JasnaStreamMode | null>(null);
  const [streamState, setStreamState] = useState<StreamConnectionState>('connecting');

  const [downloadBatches, setDownloadBatches] = useState<DownloadBatchStatus[]>([]);
  const [expandedDownloads, setExpandedDownloads] = useState<Record<string, boolean>>({});
  const [historyFilter, setHistoryFilter] = useState<'all' | 'inference' | 'download'>('all');
  const [tmuxExpanded, setTmuxExpanded] = useState(false);
  const [terminalModalTarget, setTerminalModalTarget] = useState<TerminalModalTarget | null>(null);
  const [killingTmuxTabId, setKillingTmuxTabId] = useState<string>('');

  // Modals state
  const [workspaceMode, setWorkspaceMode] = useState<'center' | 'node'>('center');
  const [localTaskPool, setLocalTaskPool] = useState<TaskPoolSnapshot | null>(null);
  const [loadingTaskPool, setLoadingTaskPool] = useState(false);
  const [busyPoolTaskId, setBusyPoolTaskId] = useState('');
  const [togglingNodeKey, setTogglingNodeKey] = useState<string | null>(null);
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [createModalPresetId, setCreateModalPresetId] = useState<string | null>(null);
  const [createModalGpuIndex, setCreateModalGpuIndex] = useState<string>('');
  const [createModalLockedToNode, setCreateModalLockedToNode] = useState(false);
  const [detailTaskId, setDetailTaskId] = useState<string>('');
  const [detailManagedTaskId, setDetailManagedTaskId] = useState<string>('');
  const [cloneManagedTask, setCloneManagedTask] = useState<ManagedTask | null>(null);
  const [editManagedTask, setEditManagedTask] = useState<ManagedTask | null>(null);
  const [downloadModalOpen, setDownloadModalOpen] = useState(false);
  const [cfgModalOpen, setCfgModalOpen] = useState(false);
  const [batchDeployOpen, setBatchDeployOpen] = useState(false);
  const [rcloneQuota, setRcloneQuota] = useState<RcloneQuota | null>(null);
  const [diskFileModal, setDiskFileModal] = useState<{
    session: string;
    kind: 'local' | 'rclone';
    path: string;
    title: string;
    badge?: string;
  } | null>(null);

  const effectiveTaskPool = taskPool ?? localTaskPool;

  // Keep node-management selector aligned with Task Center node overview across account scopes and SSE updates.
  const manageableSessions = useMemo<SessionInfo[]>(() => {
    const seen = new Set<string>();
    const list: SessionInfo[] = [];
    const appendSession = (s: SessionInfo) => {
      const key = getSessionKey(s);
      if (!key || seen.has(key)) return;
      seen.add(key);
      list.push(s);
    };
    for (const s of activeSessions) appendSession(s);
    for (const s of allActiveSessions) appendSession(s);
    for (const n of effectiveTaskPool?.nodes || []) {
      const key = (n.node_key || '').trim();
      if (!key || seen.has(key)) continue;
      seen.add(key);
      const prov = n.provider || (key.startsWith('local::') ? 'local' : key.startsWith('ssh::') ? 'ssh' : 'colab');
      const isColab = prov === 'colab';
      const firstGpu = n.gpus && n.gpus.length > 0 ? n.gpus[0].name : '';
      list.push({
        key,
        provider: prov,
        account_id: n.account_id || (isColab ? 'default' : prov),
        account_name: n.account_name || (prov === 'local' ? '本机' : prov === 'ssh' ? '私有服务器' : 'Colab'),
        account_color: n.account_color || 'amber',
        name: n.name || key,
        endpoint: '',
        hardware: firstGpu,
        accelerator: firstGpu,
        shape: '',
        variant: '',
        status: n.status || (n.online ? 'IDLE' : 'OFFLINE'),
        work_dir: n.work_dir,
        download_dir: n.download_dir,
        output_dir: n.output_dir,
        gpu_count: n.gpu_count,
        is_orphan: false,
        connect_url: '',
        capabilities: {
          supports_terminal: true,
          supports_files: true,
          supports_jasna: true,
          supports_stop: isColab,
          supports_restart_kernel: isColab,
          supports_packages: true,
          supports_drive_mount: isColab,
          supports_colab_url: isColab,
          has_runtime_limit: isColab,
        },
      });
    }
    return list;
  }, [activeSessions, allActiveSessions, effectiveTaskPool?.nodes]);

  const totalActiveNodeCount = manageableSessions.length;

  const hasRuntimeTracking = manageableSessions.some(
    (s) => Boolean(s.created_at) && (!s.provider || s.provider === 'colab')
  );
  useEffect(() => {
    if (!visible || !hasRuntimeTracking) return;
    setNowMs(Date.now());
    const timer = window.setInterval(() => setNowMs(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, [visible, hasRuntimeTracking]);

  const [session, setSession] = useState(() => {
    if (initialSession) return initialSession;
    try {
      return localStorage.getItem('jasna_selected_session') || '';
    } catch {
      return '';
    }
  });
  const sessionExists = Boolean(session && manageableSessions.some((s) => getSessionKey(s) === session));
  const selectedSessInfo = manageableSessions.find((s) => getSessionKey(s) === session) || null;
  const currentNodeCandidate = useMemo(
    () => effectiveTaskPool?.nodes?.find((n) => n.node_key === session) ?? null,
    [effectiveTaskPool, session]
  );
  const currentNodeDispatchDisabled = Boolean(currentNodeCandidate?.dispatch_disabled);
  const terminalModalSessionInfo = terminalModalTarget
    ? manageableSessions.find((s) => getSessionKey(s) === terminalModalTarget.session) || null
    : null;
  const terminalModalSessionExists = Boolean(terminalModalSessionInfo);

  const openTerminalModal = (
    sess: string,
    tabId: string,
    title: string,
    subtitle?: string,
    defaultPath?: string
  ) => {
    if (!sess) return;
    const normalizedTabId = (tabId || '').trim() || 'term-1';
    setTerminalModalTarget({
      session: sess,
      tabId: normalizedTabId,
      title: title || normalizedTabId,
      subtitle,
      defaultPath,
    });
  };
  const isNonColabKey = session.startsWith('ssh::') || session.startsWith('local::');
  const isColabNode = !isNonColabKey && (!selectedSessInfo?.provider || selectedSessInfo.provider === 'colab');
  const hasRuntimeLimit = isNonColabKey
    ? false
    : selectedSessInfo?.capabilities?.has_runtime_limit !== undefined
    ? selectedSessInfo.capabilities.has_runtime_limit
    : !selectedSessInfo?.provider || selectedSessInfo.provider === 'colab';
  const supportsDriveMount = isNonColabKey
    ? false
    : selectedSessInfo?.capabilities?.supports_drive_mount !== undefined
    ? selectedSessInfo.capabilities.supports_drive_mount
    : !selectedSessInfo?.provider || selectedSessInfo.provider === 'colab';
  const supportsMultiGPU = isMultiGPUCapableNode(selectedSessInfo);
  const runtimeStats = useMemo(
    () =>
      hasRuntimeLimit
        ? getSessionRuntimeStats(
            selectedSessInfo?.created_at,
            nowMs,
            runtimeAlertIntervalHours,
            resolveSessionMaxRuntimeHours(selectedSessInfo, accounts, colabRuntimeLimits),
            undefined,
            colabRuntimeLimits
          )
        : null,
    [
      hasRuntimeLimit,
      selectedSessInfo?.created_at,
      selectedSessInfo?.max_runtime_hours,
      selectedSessInfo?.account_subscription_tier,
      selectedSessInfo?.account_id,
      accounts,
      nowMs,
      runtimeAlertIntervalHours,
      colabRuntimeLimits,
    ]
  );
  const [preflightOpen, setPreflightOpen] = useState(false);
  const lastInitialRef = useRef<string | undefined>(undefined);

  // Task actions & confirmations
  const [deploying, setDeploying] = useState(false);
  const [cancellingDeploy, setCancellingDeploy] = useState(false);
  const [cancellingDeployNodeKey, setCancellingDeployNodeKey] = useState<string | null>(null);
  const [weightDownloadMethod, setWeightDownloadMethod] = useState<
    'auto' | 'chunked' | 'aria2c' | 'hf_cli' | 'official'
  >('auto');
  const [upgradingWorker, setUpgradingWorker] = useState(false);
  const [cancellingTaskId, setCancellingTaskId] = useState<string>('');
  const [cancellingDownloadId, setCancellingDownloadId] = useState<string>('');
  const [deletingRecordKey, setDeletingRecordKey] = useState<string>('');
  const [resumingTaskId, setResumingTaskId] = useState<string>('');
  const [startingTaskId, setStartingTaskId] = useState<string>('');
  const [, setActivatingSessionsVersion] = useState(0);
  const activating = Boolean(session && globalActivatingSessions.has(session));
  const mountedRef = useRef(true);
  const currentSessionRef = useRef(session);
  currentSessionRef.current = session;
  useEffect(() => {
    mountedRef.current = true;
    const onUpdate = () => setActivatingSessionsVersion((v) => v + 1);
    activatingListeners.add(onUpdate);
    return () => {
      mountedRef.current = false;
      activatingListeners.delete(onUpdate);
    };
  }, []);
  const [inlineLicenseCode, setInlineLicenseCode] = useState('');
  const [activateModalOpen, setActivateModalOpen] = useState(false);
  const [keyManagerOpen, setKeyManagerOpen] = useState(false);
  const [activateMode, setActivateMode] = useState<'manager' | 'manual'>('manager');
  const [selectedActivateKeyId, setSelectedActivateKeyId] = useState<string>('auto');
  const [saveManualToManager, setSaveManualToManager] = useState(true);
  const [manualKeyName, setManualKeyName] = useState('');
  const [manualKeyMaxSlots, setManualKeyMaxSlots] = useState<number>(3);
  const [unbindingNodeKeyId, setUnbindingNodeKeyId] = useState<string | null>(null);

  // Waiting queue drag-and-drop state (ONLY waiting tasks are draggable/reorderable)
  const [optimisticQueueOrder, setOptimisticQueueOrder] = useState<string[] | null>(null);
  const [dragTaskId, setDragTaskId] = useState<string | null>(null);
  const [dragDraftOrder, setDragDraftOrder] = useState<string[] | null>(null);
  const [dragPointerPos, setDragPointerPos] = useState<{ x: number; y: number } | null>(null);
  const [dragBoxSize, setDragBoxSize] = useState<{
    width: number;
    height: number;
    offsetX: number;
    offsetY: number;
  } | null>(null);
  const [reorderingQueue, setReorderingQueue] = useState(false);
  const dragTaskIdRef = useRef<string | null>(null);
  useEffect(() => {
    dragTaskIdRef.current = dragTaskId;
  }, [dragTaskId]);
  const waitingCardRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const dragSessionRef = useRef<{
    taskId: string;
    initialOrder: string[];
    draftOrder: string[];
    startX: number;
    startY: number;
    offsetX: number;
    offsetY: number;
    width: number;
    height: number;
    active: boolean;
    startedFromHandle: boolean;
  } | null>(null);
  const suppressCardClickRef = useRef(false);
  const cleanupDragListenersRef = useRef<(() => void) | null>(null);

  // Logs modal state
  const [logsTargetId, setLogsTargetId] = useState<string>('');
  const [logsKind, setLogsKind] = useState<'task' | 'download' | 'managed'>('task');
  const [logsOpen, setLogsOpen] = useState(false);
  const [logsData, setLogsData] = useState<JasnaTaskLogs | null>(null);
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [logTailLines, setLogTailLines] = useState<LogTailOption>(200);
  const logsBodyRef = useRef<HTMLDivElement | null>(null);
  const logsFollowBottomRef = useRef(true);
  const logsProgrammaticScrollRef = useRef(false);
  const [logsAtBottom, setLogsAtBottom] = useState(true);

  const scrollLogsToBottom = useCallback(() => {
    logsFollowBottomRef.current = true;
    setLogsAtBottom(true);
    window.requestAnimationFrame(() => {
      const el = logsBodyRef.current;
      if (!el) return;
      logsProgrammaticScrollRef.current = true;
      el.scrollTop = el.scrollHeight;
      window.requestAnimationFrame(() => {
        logsProgrammaticScrollRef.current = false;
      });
    });
  }, []);

  const handleLogsBodyScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    if (logsProgrammaticScrollRef.current) return;
    const el = e.currentTarget;
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= 40;
    logsFollowBottomRef.current = atBottom;
    setLogsAtBottom(atBottom);
  }, []);

  const fetchTaskPool = useCallback(
    async (silent = false, refresh = false) => {
      if (!silent) setLoadingTaskPool(true);
      try {
        const snap = await api.listManagedTasks(refresh ? { refresh: true } : undefined);
        setLocalTaskPool(snap);
        onTaskPoolChange?.(snap);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '读取多节点任务池失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      } finally {
        if (!silent) setLoadingTaskPool(false);
      }
    },
    [onTaskPoolChange, pushToast]
  );

  useEffect(() => {
    if (!visible || workspaceMode !== 'center') return;
    void fetchTaskPool(true);
  }, [visible, workspaceMode, fetchTaskPool]);

  const needsNodeWarmup = useMemo(() => {
    if (!effectiveTaskPool) return true;
    if (effectiveTaskPool.nodes.length === 0 && allActiveSessions.length > 0) return true;
    return effectiveTaskPool.nodes.some((n) => n.online && !n.overview_ready);
  }, [effectiveTaskPool, allActiveSessions.length]);

  useEffect(() => {
    if (!visible || workspaceMode !== 'center') return;
    const onVisibilityChange = () => {
      if (!document.hidden) {
        void fetchTaskPool(true);
      }
    };
    document.addEventListener('visibilitychange', onVisibilityChange);
    let timer: ReturnType<typeof setInterval> | null = null;
    if (needsNodeWarmup || !globalStreamConnected) {
      const intervalMs = needsNodeWarmup ? 2500 : 5000;
      timer = setInterval(() => {
        void fetchTaskPool(true);
      }, intervalMs);
    }
    return () => {
      document.removeEventListener('visibilitychange', onVisibilityChange);
      if (timer) clearInterval(timer);
    };
  }, [visible, workspaceMode, needsNodeWarmup, globalStreamConnected, fetchTaskPool]);

  useEffect(() => {
    setOverview(null);
    setSessionCfgMeta(null);
    setDownloadBatches([]);
    setDetailTaskId('');
    setExpandedDownloads({});
    setOptimisticQueueOrder(null);
    setInlineLicenseCode('');
    setActivateModalOpen(false);
    cleanupDragListenersRef.current?.();
    cleanupDragListenersRef.current = null;
    dragSessionRef.current = null;
    suppressCardClickRef.current = false;
    setDragTaskId(null);
    setDragDraftOrder(null);
    setDragPointerPos(null);
    setDragBoxSize(null);
    document.body.style.userSelect = '';
  }, [session]);

  useEffect(() => {
    if (!sessionExists) {
      setPreflightOpen(false);
      setActivateModalOpen(false);
    }
  }, [sessionExists]);

  useEffect(() => {
    if (!preflightOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setPreflightOpen(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [preflightOpen]);

  useEffect(() => {
    return () => {
      cleanupDragListenersRef.current?.();
      cleanupDragListenersRef.current = null;
      document.body.style.userSelect = '';
    };
  }, []);

  useEffect(() => {
    if (!session) return;
    try {
      localStorage.setItem('jasna_selected_session', session);
    } catch {
      // ignore storage errors
    }
  }, [session]);

  useEffect(() => {
    if (visible && initialSession && initialSession !== lastInitialRef.current) {
      if (manageableSessions.some((s) => getSessionKey(s) === initialSession)) {
        lastInitialRef.current = initialSession;
        setSession(initialSession);
        return;
      }
    }
    if ((!session || !manageableSessions.some((s) => getSessionKey(s) === session)) && manageableSessions.length > 0) {
      setSession(getSessionKey(manageableSessions[0]));
    }
  }, [visible, initialSession, manageableSessions, session]);

  const selectNodeSession = useCallback(
    (nextKey: string, switchToNodeMode = false) => {
      if (
        nextKey &&
        !activeSessions.some((s) => getSessionKey(s) === nextKey) &&
        allActiveSessions.some((s) => getSessionKey(s) === nextKey)
      ) {
        onChangeAccountScope?.('all');
      }
      setSession(nextKey);
      if (switchToNodeMode) {
        setWorkspaceMode('node');
      }
      onSelectSession?.(nextKey);
      pushRoute('jasna', nextKey || undefined, true);
    },
    [activeSessions, allActiveSessions, onChangeAccountScope, onSelectSession]
  );

  const loadConfig = useCallback(async () => {
    try {
      const res = await api.getJasnaConfig();
      setCfgMeta(res);
    } catch {
      // ignore initial config error
    }
  }, []);

  const loadSessionConfig = useCallback(async () => {
    if (!session || !sessionExists) {
      setSessionCfgMeta(null);
      return;
    }
    try {
      const res = await api.getSessionJasnaConfig(session);
      setSessionCfgMeta(res);
    } catch {
      // ignore session config preload error
    }
  }, [session, sessionExists]);

  useEffect(() => {
    void loadConfig();
  }, [loadConfig]);

  useEffect(() => {
    if (visible && workspaceMode === 'node' && session && sessionExists) {
      void loadSessionConfig();
    }
  }, [visible, workspaceMode, session, sessionExists, loadSessionConfig]);

  useEffect(() => {
    setRcloneQuota(null);
  }, [session]);

  const fetchRcloneQuota = useCallback(
    async (force = false) => {
      if (!session || !sessionExists) {
        setRcloneQuota(null);
        return;
      }
      try {
        const q = await api.jasnaRcloneAbout(session, undefined, force);
        setRcloneQuota(q);
      } catch {
        // ignore silent quota probe error
      }
    },
    [session, sessionExists]
  );

  useEffect(() => {
    if (
      visible &&
      workspaceMode === 'node' &&
      session &&
      sessionExists &&
      (overview?.env.rclone_configured ||
        ((sessionCfgMeta?.effective.upload_mode || '').toLowerCase() === 'rclone' && sessionCfgMeta?.rclone_config_set))
    ) {
      void fetchRcloneQuota(false);
    }
  }, [
    visible,
    workspaceMode,
    session,
    sessionExists,
    overview?.env.rclone_configured,
    sessionCfgMeta?.effective.upload_mode,
    sessionCfgMeta?.rclone_config_set,
    fetchRcloneQuota,
  ]);

  const fetchOverview = useCallback(
    async (silent = false, force = false) => {
      if (!session || !sessionExists) {
        setOverview(null);
        return;
      }
      if (!silent) setLoadingOverview(true);
      try {
        const data = await api.jasnaOverview(session, force);
        setOverview(data);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '获取 Jasna 状态失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      } finally {
        if (!silent) setLoadingOverview(false);
      }
    },
    [session, sessionExists, pushToast]
  );

  const fetchDownloads = useCallback(
    async (silent = false, force = false) => {
      if (!session || !sessionExists) {
        setDownloadBatches([]);
        return;
      }
      try {
        const res = await api.listDownloads(session, force);
        setDownloadBatches(res.downloads || []);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '获取批量下载列表失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      }
    },
    [session, sessionExists, pushToast]
  );

  const activeDownloadCount = useMemo(
    () => downloadBatches.filter((b) => b.stage === 'queued' || b.stage === 'downloading').length,
    [downloadBatches]
  );

  useEffect(() => {
    if (visible && session && sessionExists) {
      void fetchOverview(false);
      void fetchDownloads(true);
    }
  }, [visible, session, sessionExists, fetchOverview, fetchDownloads]);

  useEffect(() => {
    if (!visible || !session || !sessionExists) {
      setStreamMode(null);
      return;
    }
    const unsub = subscribeJasnaStream(session, {
      onOverview: (ov) => {
        if (!dragTaskIdRef.current) {
          setOverview(ov);
        }
        setLoadingOverview(false);
      },
      onDownloads: (batches) => {
        setDownloadBatches(batches);
      },
      onMode: (mode) => {
        setStreamMode(mode);
      },
      onStateChange: (st) => {
        setStreamState(st);
      },
    });
    return unsub;
  }, [visible, session, sessionExists]);

  useEffect(() => {
    if (!visible || !session || !sessionExists || streamState !== 'fallback' || streamMode?.transport === 'poll-fallback') {
      return;
    }
    const timer = window.setInterval(() => {
      if (!dragTaskIdRef.current) {
        void fetchOverview(true);
      }
      void fetchDownloads(true);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [visible, session, sessionExists, streamState, streamMode?.transport, fetchOverview, fetchDownloads]);

  const fetchLogs = useCallback(
    async (
      targetId: string,
      kind: 'task' | 'download' | 'managed' = 'task',
      silent = false,
      tailOverride?: number
    ) => {
      if (!targetId) return;
      if (kind !== 'managed' && (!session || !sessionExists)) return;
      const tail = tailOverride ?? logTailLines;
      if (!silent) setLoadingLogs(true);
      try {
        if (kind === 'managed') {
          const res = await api.managedTaskLogs(targetId, tail);
          setLogsData(res);
        } else if (kind === 'download') {
          const res = await api.downloadLogs(session, targetId, tail);
          setLogsData({
            task_id: res.batch_id,
            tmux_alive: res.tmux_alive,
            stage: res.stage,
            progress: 0,
            log_text: res.log_text,
            pane_text: res.pane_text,
          });
        } else {
          const res = await api.jasnaTaskLogs(session, targetId, tail);
          setLogsData(res);
        }
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: kind === 'download' ? '读取下载日志失败' : '读取处理日志失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      } finally {
        if (!silent) setLoadingLogs(false);
      }
    },
    [session, sessionExists, logTailLines, pushToast]
  );

  useEffect(() => {
    if (!visible || !logsOpen || !logsTargetId) return;
    if (logsKind === 'managed') {
      setLoadingLogs(true);
      return subscribeManagedTaskLogsStream(logsTargetId, logTailLines, {
        onTaskLogs: (res) => {
          setLogsData(res);
          setLoadingLogs(false);
        },
        onDone: () => {
          setLoadingLogs(false);
        },
        onError: () => {
          setLoadingLogs(false);
        },
      });
    }
    if (!session || !sessionExists) return;
    setLoadingLogs(true);
    const unsub = subscribeJasnaLogsStream(session, logsTargetId, logsKind, logTailLines, {
      onTaskLogs: (res) => {
        setLogsData(res);
        setLoadingLogs(false);
      },
      onDownloadLogs: (res) => {
        setLogsData({
          task_id: res.batch_id,
          tmux_alive: res.tmux_alive,
          stage: res.stage,
          progress: 0,
          log_text: res.log_text,
          pane_text: res.pane_text,
        });
        setLoadingLogs(false);
      },
      onDone: () => {
        setLoadingLogs(false);
      },
      onError: () => {
        setLoadingLogs(false);
      },
    });
    return unsub;
  }, [visible, logsOpen, logsTargetId, logsKind, logTailLines, session, sessionExists]);

  useEffect(() => {
    if (!logsOpen) return;
    logsFollowBottomRef.current = true;
    setLogsAtBottom(true);
  }, [logsOpen, logsTargetId, logsKind, logTailLines]);

  useEffect(() => {
    if (!logsOpen || logsKind === 'download' || !logsFollowBottomRef.current) return;
    scrollLogsToBottom();
  }, [logsOpen, logsKind, logsData?.log_text, logsData?.pane_text, logTailLines, scrollLogsToBottom]);

  // Derived task lists
  const activeTasks = useMemo(
    () =>
      sortActiveStatusTasksForDisplay(
        (overview?.tasks || []).filter((t) => ACTIVE_TASK_STAGES.has(t.stage)),
      ),
    [overview?.tasks]
  );

  const serverWaitingTasks = useMemo(() => {
    const list = (overview?.tasks || []).filter((t) => !t.local_only && t.stage === 'waiting');
    return [...list].sort((a, b) => {
      const oa = a.queue_order && a.queue_order > 0 ? a.queue_order : Number.MAX_SAFE_INTEGER;
      const ob = b.queue_order && b.queue_order > 0 ? b.queue_order : Number.MAX_SAFE_INTEGER;
      if (oa !== ob) return oa - ob;
      const pa = a.queue_position || Number.MAX_SAFE_INTEGER;
      const pb = b.queue_position || Number.MAX_SAFE_INTEGER;
      if (pa !== pb) return pa - pb;
      const ta = a.queued_at || a.created_at || '';
      const tb = b.queued_at || b.created_at || '';
      if (ta !== tb) return ta.localeCompare(tb);
      return a.id.localeCompare(b.id);
    });
  }, [overview?.tasks]);

  const effectiveQueueOrder = dragDraftOrder ?? optimisticQueueOrder;
  const waitingTasks = useMemo(() => {
    if (!effectiveQueueOrder || effectiveQueueOrder.length === 0) return serverWaitingTasks;
    const rank = new Map<string, number>();
    effectiveQueueOrder.forEach((id, idx) => rank.set(id, idx));
    return [...serverWaitingTasks].sort((a, b) => {
      const ra = rank.get(a.id) ?? Number.MAX_SAFE_INTEGER;
      const rb = rank.get(b.id) ?? Number.MAX_SAFE_INTEGER;
      if (ra !== rb) return ra - rb;
      return a.id.localeCompare(b.id);
    });
  }, [serverWaitingTasks, effectiveQueueOrder]);

  const nodePendingPoolTasks = useMemo(() => {
    const poolTasks = effectiveTaskPool?.tasks || [];
    const seenRemoteIds = new Set<string>();
    for (const t of activeTasks) {
      if (t.id) seenRemoteIds.add(t.id);
    }
    for (const t of waitingTasks) {
      if (t.id) seenRemoteIds.add(t.id);
    }
    return poolTasks.filter((mt) => {
      if (mt.state !== 'pending' && mt.state !== 'paused') return false;
      if (mt.dispatch.mode !== 'pinned' || mt.dispatch.target_node !== session) return false;
      if (mt.remote_task_id && seenRemoteIds.has(mt.remote_task_id)) return false;
      return true;
    });
  }, [effectiveTaskPool?.tasks, session, activeTasks, waitingTasks]);

  const finishedInferenceTasks = useMemo(() => {
    const list = (overview?.tasks || []).filter(
      (t) => !ACTIVE_TASK_STAGES.has(t.stage) && t.stage !== 'waiting'
    );
    return [...list].sort((a, b) => {
      const ta = Date.parse(a.finished_at || a.updated_at || a.created_at || '') || 0;
      const tb = Date.parse(b.finished_at || b.updated_at || b.created_at || '') || 0;
      if (tb !== ta) return tb - ta;
      return b.id.localeCompare(a.id);
    });
  }, [overview?.tasks]);

  const maxConcurrent = overview?.max_concurrent || cfgMeta?.config.max_concurrent || 3;
  const activeTaskCount = overview?.active_task_count ?? activeTasks.length;
  const waitingTaskCount = overview?.waiting_task_count ?? waitingTasks.length;
  const concurrencyFull = activeTaskCount >= maxConcurrent;
  const hasRunningTasks = activeTaskCount > 0;
  const initialProbing = sessionExists && !overview;
  const jasnaReady = Boolean(overview?.env.jasna_installed);
  const isDeployActive =
    overview?.deploy?.stage === 'deploying' || overview?.deploy?.stage === 'queued';
  const anyActiveWork =
    hasRunningTasks ||
    activeTasks.length > 0 ||
    (overview?.env.active_slots || 0) > 0 ||
    overview?.env.install_locked ||
    isDeployActive ||
    activeDownloadCount > 0;

  const detailTask = useMemo(
    () => (detailTaskId ? overview?.tasks.find((t) => t.id === detailTaskId) ?? null : null),
    [detailTaskId, overview?.tasks]
  );

  const detailManagedTask = useMemo(
    () =>
      detailManagedTaskId
        ? effectiveTaskPool?.tasks.find((t) => t.id === detailManagedTaskId) ?? null
        : null,
    [detailManagedTaskId, effectiveTaskPool?.tasks]
  );

  const findLinkedManagedTask = useCallback(
    (t: JasnaTaskStatus): ManagedTask | null => {
      const poolTasks = effectiveTaskPool?.tasks || [];
      if (t.pool_task_id) {
        const byPoolId = poolTasks.find((mt) => mt.id === t.pool_task_id);
        if (byPoolId) return byPoolId;
      }
      return (
        poolTasks.find(
          (mt) => mt.remote_task_id === t.id && (!mt.assigned_node || mt.assigned_node === session)
        ) ?? null
      );
    },
    [effectiveTaskPool?.tasks, session]
  );

  const linkedManagedTaskForDetail = useMemo(
    () => (detailTask ? findLinkedManagedTask(detailTask) : null),
    [detailTask, findLinkedManagedTask]
  );

  const liveNodeTaskForManagedDetail = useMemo(() => {
    if (
      !detailManagedTask ||
      detailTask ||
      !detailManagedTask.remote_task_id ||
      detailManagedTask.assigned_node !== session
    ) {
      return null;
    }
    return overview?.tasks.find((t) => t.id === detailManagedTask.remote_task_id) ?? null;
  }, [detailManagedTask, detailTask, overview?.tasks, session]);

  const currentLogId =
    logsTargetId ||
    overview?.active_task?.id ||
    (isDeployActive ? 'deploy' : overview?.tasks?.[0]?.id || 'deploy');

  const logsTask = useMemo(() => {
    if (logsKind !== 'task') return null;
    const target = logsTargetId || currentLogId;
    if (!target || target === 'deploy') return null;
    return overview?.tasks.find((t) => t.id === target) || null;
  }, [logsKind, logsTargetId, currentLogId, overview?.tasks]);

  const taskByTabId = useMemo(() => {
    const map = new Map<string, JasnaTaskStatus>();
    for (const t of overview?.tasks || []) {
      if (t.tab_id) map.set(t.tab_id, t);
    }
    return map;
  }, [overview?.tasks]);

  const downloadByTabId = useMemo(() => {
    const map = new Map<string, DownloadBatchStatus>();
    for (const b of downloadBatches) {
      if (b.tab_id) map.set(b.tab_id, b);
    }
    return map;
  }, [downloadBatches]);

  const nextInteractiveTabId = useMemo(() => {
    const used = new Set((overview?.tmux_sessions || []).map((ts) => ts.tab_id));
    for (let i = 1; i <= 99; i++) {
      const candidate = `term-${i}`;
      if (!used.has(candidate)) {
        return candidate;
      }
    }
    return `term-${Date.now().toString(36).slice(-4)}`;
  }, [overview?.tmux_sessions]);

  // Unified history for bottom panel (finished inference + download batches)
  const unifiedHistory = useMemo(() => {
    const infEntries = finishedInferenceTasks.map((t) => ({
      kind: 'inference' as const,
      id: t.id,
      sortRank: t.stage === 'succeeded' ? 2 : 1,
      sortTs: Date.parse(t.finished_at || t.updated_at || t.created_at || '') || 0,
      task: t,
    }));
    const dlEntries = downloadBatches.map((b) => ({
      kind: 'download' as const,
      id: b.id,
      sortRank: b.stage === 'queued' || b.stage === 'downloading' ? 0 : b.stage === 'succeeded' ? 2 : 1,
      sortTs: Date.parse(b.created_at || b.started_at || b.updated_at || '') || 0,
      batch: b,
    }));
    return [...infEntries, ...dlEntries].sort((a, b) => {
      if (a.sortRank !== b.sortRank) return a.sortRank - b.sortRank;
      if (b.sortTs !== a.sortTs) return b.sortTs - a.sortTs;
      return b.id.localeCompare(a.id);
    });
  }, [finishedInferenceTasks, downloadBatches]);

  const filteredHistory = useMemo(() => {
    if (historyFilter === 'all') return unifiedHistory;
    return unifiedHistory.filter((item) => item.kind === historyFilter);
  }, [unifiedHistory, historyFilter]);

  const openTaskLogs = (targetId?: string) => {
    const id = targetId || currentLogId;
    if (!id) return;
    setLogTailLines(200);
    setLogsKind('task');
    setLogsTargetId(id);
    setLogsOpen(true);
  };

  const openDownloadLogs = (batchId: string) => {
    if (!batchId) return;
    setLogTailLines(200);
    setLogsKind('download');
    setLogsTargetId(batchId);
    setLogsData(null);
    setLogsOpen(true);
  };

  const openManagedLogs = (taskId: string) => {
    if (!taskId) return;
    setLogTailLines(200);
    setLogsKind('managed');
    setLogsTargetId(taskId);
    setLogsData(null);
    setLogsOpen(true);
  };

  const openCreateModal = (presetId: string | null = null, gpuIdx = '', lockToCurrentNode = false) => {
    setCloneManagedTask(null);
    setEditManagedTask(null);
    setCreateModalPresetId(presetId);
    setCreateModalGpuIndex(gpuIdx);
    setCreateModalLockedToNode(lockToCurrentNode);
    setCreateModalOpen(true);
  };

  const openCloneManagedModal = (mt: ManagedTask) => {
    setEditManagedTask(null);
    setCloneManagedTask(mt);
    setCreateModalLockedToNode(false);
    setCreateModalOpen(true);
  };

  const openEditManagedModal = (mt: ManagedTask) => {
    setDetailManagedTaskId('');
    setCloneManagedTask(null);
    setEditManagedTask(mt);
    setCreateModalLockedToNode(false);
    setCreateModalOpen(true);
  };

  const runManagedAction = useCallback(
    async (taskId: string, errTitle: string, fn: () => Promise<unknown>, okTitle?: string) => {
      setBusyPoolTaskId(taskId);
      try {
        await fn();
        if (okTitle) {
          pushToast({ type: 'success', title: okTitle });
        }
        await fetchTaskPool(true);
      } catch (err) {
        pushToast({
          type: 'error',
          title: errTitle,
          detail: err instanceof Error ? err.message : String(err),
        });
      } finally {
        setBusyPoolTaskId('');
      }
    },
    [fetchTaskPool, pushToast]
  );

  const handleReorderManagedTasks = (taskIds: string[]) => {
    void runManagedAction(taskIds[0] || 'reorder', '调整队列顺序失败', () =>
      api.reorderManagedTasks(taskIds)
    );
  };

  const handlePauseManagedTask = (mt: ManagedTask) => {
    void runManagedAction(mt.id, '暂停任务失败', () => api.pauseManagedTask(mt.id), '任务已暂停');
  };

  const handleUnpauseManagedTask = (mt: ManagedTask) => {
    void runManagedAction(mt.id, '恢复调度失败', () => api.unpauseManagedTask(mt.id), '已恢复自动调度');
  };

  const handleDispatchNowManagedTask = (mt: ManagedTask, targetNode?: string) => {
    const nodeName = targetNode
      ? effectiveTaskPool?.nodes?.find((n) => n.node_key === targetNode)?.name || targetNode
      : '';
    void runManagedAction(
      mt.id,
      '立即派发失败',
      () => api.dispatchNowManagedTask(mt.id, targetNode ? { target_node: targetNode } : {}),
      targetNode ? `已触发派发到节点 ${nodeName}` : '已触发派发'
    );
  };

  const handleAssignManagedTaskNode = (mt: ManagedTask, targetNode: string) => {
    const nodeName =
      effectiveTaskPool?.nodes?.find((n) => n.node_key === targetNode)?.name || targetNode;
    void runManagedAction(
      mt.id,
      '分配节点失败',
      () =>
        api.updateManagedTask(mt.id, {
          dispatch: {
            ...mt.dispatch,
            mode: 'pinned',
            target_node: targetNode,
            candidate_nodes: [],
            target_gpu: mt.dispatch.target_node === targetNode ? mt.dispatch.target_gpu : '',
          },
        }),
      `已将任务分配至节点 ${nodeName}`
    );
  };

  const handleToggleNodeDispatch = useCallback(
    async (nodeKey: string, disabled: boolean) => {
      if (!nodeKey) return;
      setTogglingNodeKey(nodeKey);
      try {
        const res = await api.setJasnaNodeDispatchState(nodeKey, disabled);
        if (res.snapshot) {
          setLocalTaskPool(res.snapshot);
          onTaskPoolChange?.(res.snapshot);
        }
        const label =
          res.node?.name ||
          effectiveTaskPool?.nodes?.find((n) => n.node_key === nodeKey)?.name ||
          nodeKey;
        pushToast({
          type: 'success',
          title: disabled ? `已停用节点「${label}」` : `已启用节点「${label}」`,
          detail: disabled
            ? '已停止向该节点下发新任务，正在运行的任务不受影响'
            : '已恢复向该节点下发新任务',
        });
      } catch (err) {
        pushToast({
          type: 'error',
          title: disabled ? '停用节点失败' : '启用节点失败',
          detail: err instanceof Error ? err.message : String(err),
        });
      } finally {
        setTogglingNodeKey(null);
      }
    },
    [effectiveTaskPool?.nodes, onTaskPoolChange, pushToast]
  );

  const handleCancelManagedTask = async (mt: ManagedTask) => {
    const isQueued = mt.state === 'pending' || mt.state === 'paused';
    const ok = await confirm({
      title: isQueued ? '确认取消等待任务' : '确认停止运行中的任务',
      description: isQueued
        ? `${mt.title || mt.id} (${mt.id})\n将把该任务从本地待调度队列移出并标记为已取消，取消后可随时在历史记录中重新派发。`
        : `${mt.title || mt.id} (${mt.id})${
            mt.assigned_node ? `\n执行节点: ${mt.assigned_node_name || mt.assigned_node}` : ''
          }\n将中断远端正在执行的任务进程并保留断点缓存，停止后可随时在历史记录中点击「原节点续传」。`,
      confirmLabel: isQueued ? '确认取消等待' : '确认停止任务',
      tone: 'danger',
    });
    if (!ok) return;
    void runManagedAction(
      mt.id,
      '取消/停止任务失败',
      () => api.cancelManagedTask(mt.id),
      isQueued ? '已取消等待任务' : '已发送停止指令'
    );
  };

  const handleRetryManagedTask = (
    mt: ManagedTask,
    mode: 'redispatch' | 'resume_in_place',
    targetNode?: string
  ) => {
    void runManagedAction(
      mt.id,
      mode === 'resume_in_place' ? '原节点续传失败' : '重派任务失败',
      () =>
        api.retryManagedTask(mt.id, {
          mode,
          ...(targetNode
            ? {
                dispatch: {
                  ...mt.dispatch,
                  mode: 'pinned',
                  target_node: targetNode,
                },
              }
            : {}),
        }),
      mode === 'resume_in_place' ? '已发起原节点续传' : targetNode ? '已指定节点重跑' : '已加入重派队列'
    );
  };

  const handleRetryUploadManagedTask = (id: string) => {
    void runManagedAction(id, '重试上传失败', () => api.retryUploadManagedTask(id), '已触发重试上传');
  };

  const handleConfirmManagedTask = (id: string, answer = 'y') => {
    void runManagedAction(id, '发送交互确认失败', () => api.confirmManagedTask(id, answer), '已发送确认');
  };

  const handleDeleteManagedTask = async (mt: ManagedTask) => {
    const ok = await confirm({
      title: '删除本地任务记录',
      description: `确认删除任务「${mt.title || mt.id}」的本地记录？`,
      confirmLabel: '删除记录',
      tone: 'danger',
    });
    if (!ok) return;
    if (detailManagedTaskId === mt.id) {
      setDetailManagedTaskId('');
    }
    if (detailTask && (detailTask.pool_task_id === mt.id || mt.remote_task_id === detailTask.id)) {
      setDetailTaskId('');
    }
    void runManagedAction(mt.id, '删除任务记录失败', () => api.deleteManagedTask(mt.id), '已删除记录');
  };

  const handleDeploy = async (
    opts:
      | boolean
      | {
          update?: boolean;
          stage?: 'all' | 'resume' | 'runtime' | 'rclone' | 'weights';
          download_weights?: boolean;
          weight_download_method?: 'auto' | 'chunked' | 'aria2c' | 'hf_cli' | 'official';
        } = false
  ) => {
    if (!session || !sessionExists) return;
    const normalized = typeof opts === 'boolean' ? { update: opts } : opts;
    const update = Boolean(normalized.update);
    const stage = normalized.stage;
    const touchesRuntime = update || !stage || stage === 'all' || stage === 'runtime';
    if (touchesRuntime && anyActiveWork) {
      pushToast({
        type: 'error',
        title: update ? '无法更新 Jasna 版本' : '无法执行运行时部署',
        detail: '当前设备有正在运行的任务或下载，请等待全部完成后再操作',
      });
      return;
    }
    setDeploying(true);
    try {
      const res = await api.jasnaDeploy(session, {
        update,
        stage,
        download_weights: normalized.download_weights,
        weight_download_method: normalized.weight_download_method ?? weightDownloadMethod,
      });
      if (res.deploy?.stage === 'succeeded') {
        pushToast({
          type: 'success',
          title: res.deploy.step || 'Jasna 已是最新版本',
          detail:
            res.deploy.progress_text ||
            '当前已安装版本与 GitHub 发行版本一致，已跳过重复更新。',
        });
        await fetchOverview(true);
        return;
      }
      let toastTitle = update ? '已启动后台更新 Jasna' : '已启动一键部署 Jasna LTX';
      let toastDetail = '将依次执行 Jasna 运行时、rclone 组件与 LTX 模型权重预下载';
      switch (stage) {
        case 'weights':
          toastTitle = '已启动 LTX 模型权重预下载';
          toastDetail = '仅执行模型权重断点续传下载（不重装 Jasna）';
          break;
        case 'rclone':
          toastTitle = '已启动 rclone 组件配置';
          toastDetail = '仅重新检查并配置远程上传组件，保留已完成阶段';
          break;
        case 'runtime':
          toastTitle = '已启动 Jasna 运行时重试';
          toastDetail = '仅重新安装/检查 Jasna 运行时与驱动绑定';
          break;
        case 'resume':
          toastTitle = '已从失败阶段继续部署';
          toastDetail = '跳过已完成阶段，继续执行未完成部署步骤';
          break;
      }
      pushToast({
        type: 'success',
        title: toastTitle,
        detail: toastDetail,
      });
      setLogTailLines(200);
      setLogsKind('task');
      setLogsTargetId('deploy');
      setLogsOpen(true);
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '启动部署失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeploying(false);
    }
  };

  const handleCancelDeploy = async (targetSession?: string) => {
    const target = (targetSession || session || '').trim();
    if (!target) return;
    if (target === session) {
      setCancellingDeploy(true);
    } else {
      setCancellingDeployNodeKey(target);
    }
    try {
      const res = await api.jasnaCancelDeploy(target);
      if (res.remote_reached) {
        pushToast({
          type: 'success',
          title: '已终止 Jasna 部署',
          detail: '已停止远端部署进程，可从中断阶段继续或重新部署',
        });
      } else {
        pushToast({
          type: 'info',
          title: '已强制重置本地部署状态',
          detail: '远端节点当前离线或网络断开，恢复连接后可重新部署',
        });
      }
      if (target === session && res.deploy) {
        setOverview((prev) =>
          prev
            ? {
                ...prev,
                deploy: res.deploy,
                env: { ...prev.env, install_locked: false },
              }
            : prev
        );
        await fetchOverview(true, true);
      }
      await fetchTaskPool(true, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '停止部署失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      if (target === session) {
        setCancellingDeploy(false);
      } else {
        setCancellingDeployNodeKey(null);
      }
    }
  };

  const handleUpgradeWorker = async () => {
    if (!session || !sessionExists) return;
    setUpgradingWorker(true);
    try {
      const res = await api.jasnaUpgradeWorker(session);
      pushToast({
        type: 'success',
        title: 'Worker 已升级至最新版本',
        detail: res.message || `Worker v${res.worker_version}`,
      });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '升级 Worker 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setUpgradingWorker(false);
    }
  };

  const openActivateModalForCurrentNode = () => {
    const enabledKeysWithQuota = (jasnaKeys?.keys || []).filter(
      (k) => k.enabled && (k.max_slots ?? 3) > 0
    );
    setActivateMode(enabledKeysWithQuota.length > 0 ? 'manager' : 'manual');
    setSelectedActivateKeyId('auto');
    setInlineLicenseCode('');
    setSaveManualToManager(true);
    setManualKeyName('');
    setManualKeyMaxSlots(3);
    setActivateModalOpen(true);
  };

  const handleActivateNow = async () => {
    if (!session || !sessionExists) return;
    const targetSession = session;
    const targetLabel = selectedSessInfo?.name || targetSession;
    if (globalActivatingSessions.has(targetSession)) return;

    if (activateMode === 'manager') {
      const kid = selectedActivateKeyId.trim() || 'auto';
      setActivateModalOpen(false);
      globalActivatingSessions.add(targetSession);
      notifyActivatingSessions();
      pushToast({
        type: 'info',
        title: `已提交后台激活（${targetLabel}）`,
        detail: kid === 'auto' ? '正在从 Key 管理器自动分配最优 Key 并校验' : '正在使用所选托管 Key 进行在线激活',
      });
      try {
        const res = await api.jasnaActivate(targetSession, { key_id: kid });
        globalActivatingSessions.delete(targetSession);
        notifyActivatingSessions();
        pushToast({
          type: 'success',
          title: `Jasna 在线激活成功（${targetLabel}）`,
          detail: res.key_name ? `已绑定 Key：${res.key_name} (${res.masked_code || ''})` : undefined,
        });
        api.listJasnaKeys().then((snap) => onJasnaKeysChange?.(snap)).catch(() => {});
        if (mountedRef.current && currentSessionRef.current === targetSession) {
          setOverview((prev) =>
            prev
              ? {
                  ...prev,
                  env: {
                    ...prev.env,
                    activated: true,
                    activated_key_ids: res.key_id
                      ? Array.from(new Set([...(prev.env.activated_key_ids || []), res.key_id]))
                      : prev.env.activated_key_ids,
                  },
                }
              : prev
          );
          void fetchOverview(true, true);
        }
      } catch (err) {
        globalActivatingSessions.delete(targetSession);
        notifyActivatingSessions();
        pushToast({
          type: 'error',
          title: `在线激活失败（${targetLabel}）`,
          detail: err instanceof Error ? err.message : String(err),
        });
      }
      return;
    }

    const code = inlineLicenseCode.trim();
    if (!code) {
      pushToast({ type: 'error', title: '请输入 Jasna 激活码' });
      return;
    }

    const wantSave = saveManualToManager;
    const nameInput = manualKeyName.trim();
    const maxSlotsInput = manualKeyMaxSlots;
    setInlineLicenseCode('');
    setManualKeyName('');
    setManualKeyMaxSlots(3);
    setActivateModalOpen(false);
    globalActivatingSessions.add(targetSession);
    notifyActivatingSessions();
    pushToast({
      type: 'info',
      title: `已提交后台激活（${targetLabel}）`,
      detail: '正在远端校验激活码，完成后自动通知，可继续其他操作',
    });

    try {
      const res = await api.jasnaActivate(targetSession, {
        license_code: code,
        save_to_manager: wantSave,
        key_name: wantSave && nameInput ? nameInput : undefined,
        key_max_slots: wantSave ? maxSlotsInput : undefined,
      });
      globalActivatingSessions.delete(targetSession);
      notifyActivatingSessions();
      pushToast({
        type: 'success',
        title: `Jasna 在线激活成功（${targetLabel}）`,
        detail: res.key_name
          ? `已保存并绑定 Key：${res.key_name} (${res.masked_code || ''})`
          : '激活状态已保存在目标设备，本地已自动清除激活码',
      });
      if (wantSave) {
        api.listJasnaKeys().then((snap) => onJasnaKeysChange?.(snap)).catch(() => {});
      }
      if (mountedRef.current && currentSessionRef.current === targetSession) {
        setOverview((prev) =>
          prev
            ? {
                ...prev,
                env: {
                  ...prev.env,
                  activated: true,
                  activated_key_ids: res.key_id
                    ? Array.from(new Set([...(prev.env.activated_key_ids || []), res.key_id]))
                    : prev.env.activated_key_ids,
                },
              }
            : prev
        );
        void fetchOverview(true, true);
      }
    } catch (err) {
      globalActivatingSessions.delete(targetSession);
      notifyActivatingSessions();
      pushToast({
        type: 'error',
        title: `在线激活失败（${targetLabel}）`,
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleDeactivateCurrentNodeKey = async (keyId: string, keyLabel: string) => {
    if (!session || !keyId) return;
    setUnbindingNodeKeyId(keyId);
    try {
      const res = await api.deactivateNodeJasnaKey(session, keyId);
      if (res.snapshot) {
        onJasnaKeysChange?.(res.snapshot);
      }
      pushToast({
        type: 'info',
        title: `已解绑节点 Key「${keyLabel}」`,
      });
      void fetchOverview(true, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '解绑 Key 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setUnbindingNodeKeyId(null);
    }
  };

  const handleConfirmPrompt = async (taskId: string, answer = 'y') => {
    if (!session) return;
    try {
      await api.jasnaConfirmTask(session, taskId, answer);
      pushToast({ type: 'success', title: `已向任务 ${taskId} 发送确认 "${answer}"` });
      await fetchOverview(true);
      if (logsOpen) await fetchLogs(taskId, 'task', true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '发送确认失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleConfirmUpdateJasna = async () => {
    const ok = await confirm({
      title: '确认更新 Jasna 版本',
      description:
        '将先检测当前设备已安装的 Jasna 版本并比对 GitHub 发行版本；若版本一致则直接跳过，仅在发现新版本时执行下载更新（耗时约 1-3 分钟，不会清除在线激活凭证）。更新期间请勿发布新任务，是否继续？',
      confirmLabel: '确认更新',
      tone: 'warning',
    });
    if (ok) {
      void handleDeploy(true);
    }
  };

  const handleCancelTask = async (task: JasnaTaskStatus) => {
    const isWaiting = task.stage === 'waiting';
    const descParts = [
      `${task.id} · ${formatCompactModelLabel(task.model, task.model_label)}`,
      `当前阶段: ${getTaskStageMeta(task).label} (${formatPctValue(task.progress)})${
        (task.total_items || 0) > 1
          ? ` · 已完成 ${task.completed_items ?? 0}/${task.total_items} 部`
          : ''
      }`,
      isWaiting
        ? '该任务尚在等待队列中，未启动推理也未占用并发槽位，取消后不会产生处理输出。'
        : '将发送 Ctrl-C 优雅中断远端进程并保留 .jasna-resume 工作目录与断点缓存，停止后可随时点击「断点续传」原地恢复。',
    ];
    const ok = await confirm({
      title: isWaiting ? '确认取消等待任务' : '确认停止后台任务',
      description: descParts.join('\n'),
      confirmLabel: isWaiting ? '确认取消等待' : '确认停止任务',
      tone: 'danger',
    });
    if (ok) {
      await executeCancelTask(task);
    }
  };

  const executeCancelTask = async (task: JasnaTaskStatus) => {
    if (!session) return;
    setCancellingTaskId(task.id);
    try {
      await api.jasnaCancelTask(session, task.id);
      pushToast({
        type: 'info',
        title: task.stage === 'waiting' ? `已取消等待任务 ${task.id}` : `已停止任务 ${task.id}`,
        detail:
          task.stage === 'waiting'
            ? '已从等待队列移除，未占用并发槽位'
            : '工作目录与断点缓存已保留，可随时点击「断点续传」恢复',
      });
      await fetchOverview(true, true);
      if (logsOpen && logsKind === 'task' && logsTargetId === task.id) {
        await fetchLogs(task.id, 'task', true);
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '停止任务失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setCancellingTaskId('');
    }
  };

  const handleStartTask = async (task: JasnaTaskStatus) => {
    if (!session || !sessionExists) return;
    setStartingTaskId(task.id);
    try {
      const res = await api.jasnaStartTask(session, task.id);
      pushToast({
        type: 'success',
        title: `已并行启动任务 ${task.id}`,
        detail: `持久化会话 ${res.task.tmux_session} 已占用 1 个并发槽位开始运行`,
      });
      await fetchOverview(true, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '并行启动失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setStartingTaskId('');
    }
  };

  const handleRetryUpload = async (taskId: string) => {
    try {
      await api.jasnaRetryUpload(session, taskId);
      pushToast({ type: 'success', title: `已开始重试上传 ${taskId}` });
      setLogTailLines(200);
      setLogsKind('task');
      setLogsTargetId(taskId);
      setLogsOpen(true);
      await fetchOverview(true, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '重试上传失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleResumeTask = async (task: JasnaTaskStatus) => {
    if (!session || !sessionExists) return;
    setResumingTaskId(task.id);
    try {
      const res = await api.jasnaResumeTask(session, task.id);
      if (res.task.stage === 'waiting') {
        pushToast({
          type: 'info',
          title: `断点续传已加入等待队列 ${task.id}（第 ${res.task.resume_count || 1} 次续传）`,
          detail: '前序任务完成后将自动复用 .jasna-resume 恢复，也可拖拽调序或点击「并行执行」',
        });
      } else {
        pushToast({
          type: 'success',
          title: `已恢复任务 ${task.id}（第 ${res.task.resume_count || 1} 次续传）`,
          detail: '将自动复用已有工作目录与 .jasna-resume 断点进度',
        });
      }
      await fetchOverview(true, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '断点续传失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setResumingTaskId('');
    }
  };

  // Waiting queue drag-and-drop / arrow reorder persistence
  const commitWaitingOrder = useCallback(
    async (nextIds: string[]) => {
      if (!session || !sessionExists || nextIds.length < 2) return;
      setOptimisticQueueOrder(nextIds);
      setReorderingQueue(true);
      try {
        await api.jasnaReorderTasks(session, nextIds);
        await fetchOverview(true, true);
      } catch (err) {
        pushToast({
          type: 'error',
          title: '调整队列顺序失败',
          detail: err instanceof Error ? err.message : String(err),
        });
      } finally {
        setOptimisticQueueOrder(null);
        setReorderingQueue(false);
      }
    },
    [session, sessionExists, fetchOverview, pushToast]
  );

  const commitWaitingOrderRef = useRef(commitWaitingOrder);
  commitWaitingOrderRef.current = commitWaitingOrder;

  const findHoveredWaitingTaskId = (x: number, y: number, order: string[]): string | null => {
    for (const id of order) {
      const el = waitingCardRefs.current[id];
      if (!el) continue;
      const rect = el.getBoundingClientRect();
      if (x >= rect.left - 6 && x <= rect.right + 6 && y >= rect.top - 6 && y <= rect.bottom + 6) {
        return id;
      }
    }
    return null;
  };

  const startWaitingPointerDrag = (
    e: React.PointerEvent,
    taskId: string,
    fromHandle: boolean
  ) => {
    if ((e.pointerType === 'mouse' && e.button !== 0) || waitingTasks.length < 2 || reorderingQueue) {
      return;
    }
    if (!fromHandle) {
      const targetEl = e.target as HTMLElement | null;
      if (targetEl?.closest('button, a, input, select, textarea, [data-no-drag="true"]')) {
        return;
      }
    }
    const cardEl = waitingCardRefs.current[taskId];
    if (!cardEl) return;

    cleanupDragListenersRef.current?.();
    cleanupDragListenersRef.current = null;

    const rect = cardEl.getBoundingClientRect();
    const initialOrder = waitingTasks.map((t) => t.id);
    const offsetX = e.clientX - rect.left;
    const offsetY = e.clientY - rect.top;

    if (fromHandle) {
      e.preventDefault();
      e.stopPropagation();
    }

    const sess = {
      taskId,
      initialOrder,
      draftOrder: initialOrder,
      startX: e.clientX,
      startY: e.clientY,
      offsetX,
      offsetY,
      width: rect.width,
      height: rect.height,
      active: fromHandle,
      startedFromHandle: fromHandle,
    };
    dragSessionRef.current = sess;

    if (fromHandle) {
      suppressCardClickRef.current = true;
      document.body.style.userSelect = 'none';
      setDragTaskId(taskId);
      setDragDraftOrder(initialOrder);
      setDragPointerPos({ x: e.clientX, y: e.clientY });
      setDragBoxSize({ width: rect.width, height: rect.height, offsetX, offsetY });
    }

    const finishDrag = (cancelled: boolean) => {
      const current = dragSessionRef.current;
      cleanupDragListenersRef.current?.();
      cleanupDragListenersRef.current = null;
      dragSessionRef.current = null;
      document.body.style.userSelect = '';
      setDragTaskId(null);
      setDragPointerPos(null);
      setDragBoxSize(null);

      if (!current || !current.active) {
        setDragDraftOrder(null);
        suppressCardClickRef.current = false;
        return;
      }

      window.setTimeout(() => {
        suppressCardClickRef.current = false;
      }, 0);

      const changed =
        !cancelled && current.draftOrder.some((id, i) => id !== current.initialOrder[i]);
      if (changed) {
        setOptimisticQueueOrder(current.draftOrder);
        setDragDraftOrder(null);
        void commitWaitingOrderRef.current(current.draftOrder);
      } else {
        setDragDraftOrder(null);
      }
    };

    const onPointerMove = (ev: PointerEvent) => {
      const current = dragSessionRef.current;
      if (!current) return;
      if (!current.active) {
        if (Math.hypot(ev.clientX - current.startX, ev.clientY - current.startY) < 6) {
          return;
        }
        current.active = true;
        suppressCardClickRef.current = true;
        document.body.style.userSelect = 'none';
        setDragTaskId(current.taskId);
        setDragDraftOrder(current.draftOrder);
        setDragBoxSize({
          width: current.width,
          height: current.height,
          offsetX: current.offsetX,
          offsetY: current.offsetY,
        });
      }

      setDragPointerPos({ x: ev.clientX, y: ev.clientY });

      const hoveredId = findHoveredWaitingTaskId(ev.clientX, ev.clientY, current.draftOrder);
      if (hoveredId && hoveredId !== current.taskId) {
        const fromIdx = current.draftOrder.indexOf(current.taskId);
        const toIdx = current.draftOrder.indexOf(hoveredId);
        if (fromIdx >= 0 && toIdx >= 0 && fromIdx !== toIdx) {
          const next = [...current.draftOrder];
          const [moved] = next.splice(fromIdx, 1);
          next.splice(toIdx, 0, moved);
          current.draftOrder = next;
          setDragDraftOrder(next);
        }
      }
    };

    const onPointerUp = () => finishDrag(false);
    const onPointerCancel = () => finishDrag(true);
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        finishDrag(true);
      }
    };

    window.addEventListener('pointermove', onPointerMove, { passive: true });
    window.addEventListener('pointerup', onPointerUp);
    window.addEventListener('pointercancel', onPointerCancel);
    window.addEventListener('keydown', onKeyDown);

    cleanupDragListenersRef.current = () => {
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', onPointerUp);
      window.removeEventListener('pointercancel', onPointerCancel);
      window.removeEventListener('keydown', onKeyDown);
    };
  };

  const renderWaitingCardContent = (wt: JasnaTaskStatus, idx: number, isOverlay = false) => {
    const targetLabel = summarizeTaskTarget(wt);
    const linkedMt = findLinkedManagedTask(wt);
    const compactModel = formatCompactModelLabel(wt.model, wt.model_label);
    const primaryTitle = linkedMt?.title || compactModel;
    const showTargetLine =
      Boolean(targetLabel) &&
      targetLabel.trim().toLowerCase() !== primaryTitle.trim().toLowerCase();
    return (
      <>
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 min-w-0">
            {waitingTasks.length > 1 && (
              <span
                role="button"
                aria-label="拖拽调整等待队列顺序"
                data-drag-handle="true"
                title="按住拖拽调整等待队列顺序，松手确认"
                onPointerDown={
                  isOverlay ? undefined : (e) => startWaitingPointerDrag(e, wt.id, true)
                }
                onClick={(e) => e.stopPropagation()}
                className={`p-1 -ml-1 rounded-md touch-none select-none transition-colors ${
                  isOverlay
                    ? 'text-amber-400 cursor-grabbing'
                    : 'text-slate-400 hover:text-amber-400 hover:bg-amber-500/10 cursor-grab active:cursor-grabbing'
                }`}
              >
                <GripVertical className="w-4 h-4" />
              </span>
            )}
            <span className="px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-400 font-mono text-[10px] font-bold">
              #{idx + 1}
            </span>
            <span className="font-mono text-[11px] font-semibold text-slate-300 truncate">
              {linkedMt ? linkedMt.id : wt.id}
            </span>
            {supportsMultiGPU && (wt.gpu_index || hasMultiGPU) && (
              <span className="px-1.5 py-0.5 rounded bg-violet-500/15 text-violet-400 border border-violet-500/30 font-mono text-[10px] shrink-0">
                {wt.gpu_index ? `GPU #${wt.gpu_index}` : 'GPU 自动'}
              </span>
            )}
          </div>
          <span
            title={getTaskStageMeta(wt).label}
            className="px-2 py-0.5 rounded-full border border-amber-500/30 bg-amber-500/15 text-amber-400 text-[10px] font-medium whitespace-nowrap shrink-0"
          >
            {getTaskStageMeta(wt, true).label}
          </span>
        </div>

        <div className="space-y-1">
          <div className="flex items-center gap-1.5 min-w-0">
            <span className="text-sm font-bold truncate" title={primaryTitle}>
              {primaryTitle}
            </span>
            <span className="px-1.5 py-0.5 rounded border border-slate-300 dark:border-slate-700 bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300 text-[10px] shrink-0">
              {formatInputSourceLabel(linkedMt?.input_source || wt.input_source)}
            </span>
            {linkedMt && (
              <span className="px-1.5 py-0.5 rounded border border-slate-300 dark:border-slate-700 bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300 text-[10px] shrink-0">
                {compactModel}
              </span>
            )}
          </div>
          {showTargetLine && (
            <div className="text-[11px] font-mono text-slate-400 truncate" title={targetLabel}>
              {targetLabel}
            </div>
          )}
        </div>

        <div className="flex items-center justify-between gap-2 pt-1 border-t border-slate-200/70 dark:border-slate-800/80 text-[11px]">
          <span className="font-mono text-slate-500 truncate">
            入队 {formatTaskTime(wt.queued_at || wt.created_at)}
          </span>
          <div
            className={`flex items-center gap-1 shrink-0 ${isOverlay ? 'pointer-events-none' : ''}`}
            onClick={(e) => e.stopPropagation()}
          >
            <CardActionButton
              tone="emerald"
              disabled={startingTaskId === wt.id || concurrencyFull}
              onClick={() => void handleStartTask(wt)}
              title={
                concurrencyFull
                  ? `已达最高并发上限 (${activeTaskCount}/${maxConcurrent})`
                  : '立即并行执行'
              }
              icon={
                startingTaskId === wt.id ? (
                  <Loader2 className="w-3 h-3 animate-spin shrink-0" />
                ) : (
                  <Play className="w-3 h-3 fill-current shrink-0" />
                )
              }
            >
              并行
            </CardActionButton>
            <CardActionButton
              tone="rose"
              disabled={cancellingTaskId === wt.id}
              onClick={() => handleCancelTask(wt)}
              icon={<X className="w-3 h-3 shrink-0" />}
            >
              取消
            </CardActionButton>
          </div>
        </div>
      </>
    );
  };

  const handleRetryFailedDownload = async (batch: DownloadBatchStatus) => {
    if (!session || !sessionExists) return;
    const failedItems = (batch.items || []).filter(
      (it) => it.stage === 'failed' || it.stage === 'cancelled'
    );
    if (failedItems.length === 0) return;
    try {
      const res = await api.submitDownload(session, {
        items: failedItems.map((it) => ({ url: it.url, file_name: it.file_name })),
        target_dir: batch.target_dir,
        concurrency: batch.concurrency || cfgMeta?.config.download_concurrency || 2,
        skip_existing: batch.skip_existing,
        skip_probe: batch.skip_probe,
      });
      setExpandedDownloads((prev) => ({ ...prev, [res.batch.id]: true }));
      const added = res.added_count ?? failedItems.length;
      pushToast({
        type: 'success',
        title: res.merged
          ? `已将失败项并入当前队列 ${res.batch.id}（新增 ${added} 项）`
          : `已重新发起失败项下载 (${res.batch.total} 项)`,
        detail: `支持 .part 断点续传 -> ${res.batch.target_dir}`,
      });
      await Promise.all([fetchDownloads(true), fetchOverview(true)]);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '重试失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleConfirmCancelDownload = async (batch: DownloadBatchStatus) => {
    const ok = await confirm({
      title: '确认停止批量下载',
      description: `${batch.id} · 已完成 ${batch.completed}/${batch.total}\n目标目录: ${batch.target_dir}\n停止后已完成的视频和未下完的 .part 临时文件将保留，后续可点击「重试」继续断点下载。`,
      confirmLabel: '确认停止下载',
      tone: 'danger',
    });
    if (ok) {
      await executeCancelDownload(batch);
    }
  };

  const executeCancelDownload = async (batch: DownloadBatchStatus) => {
    if (!session) return;
    setCancellingDownloadId(batch.id);
    try {
      await api.cancelDownload(session, batch.id);
      pushToast({
        type: 'info',
        title: `已停止下载批次 ${batch.id}`,
        detail: '已保留 .part 临时文件，后续可点击「重试失败项」继续下载',
      });
      await Promise.all([fetchDownloads(true), fetchOverview(true)]);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '停止下载失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setCancellingDownloadId('');
    }
  };

  const handleCloseTmuxSession = async (
    ts: { name: string; tab_id: string },
    matchedTask?: JasnaTaskStatus,
    matchedDownload?: DownloadBatchStatus
  ) => {
    if (!session || !sessionExists) return;
    if (matchedTask) {
      await handleCancelTask(matchedTask);
      return;
    }
    if (matchedDownload) {
      await handleConfirmCancelDownload(matchedDownload);
      return;
    }
    const ok = await confirm({
      title: `关闭并结束终端会话 "${ts.tab_id}"？`,
      description: '将直接终止该远端 tmux 后台会话及其内部正在运行的进程，此操作不可恢复。',
      confirmLabel: '确认关闭会话',
      tone: 'danger',
    });
    if (!ok) return;
    setKillingTmuxTabId(ts.tab_id);
    try {
      await api.jasnaKillTmuxSession(session, ts.tab_id);
      if (terminalModalTarget?.session === session && terminalModalTarget?.tabId === ts.tab_id) {
        setTerminalModalTarget(null);
      }
      pushToast({ type: 'success', title: `已关闭终端会话 ${ts.tab_id}` });
      await fetchOverview(true, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '关闭终端会话失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setKillingTmuxTabId('');
    }
  };

  const handleConfirmDeleteRecord = async (
    target: { kind: 'inference'; task: JasnaTaskStatus } | { kind: 'download'; batch: DownloadBatchStatus }
  ) => {
    const detail =
      target.kind === 'inference'
        ? `${target.task.id} · ${formatCompactModelLabel(target.task.model, target.task.model_label)}${
            target.task.remote_path || target.task.output_path
              ? `\n路径: ${target.task.remote_path || target.task.output_path}`
              : ''
          }`
        : `${target.batch.id} · ${target.batch.completed}/${target.batch.total} 项\n保存目录: ${target.batch.target_dir}`;
    const ok = await confirm({
      title: target.kind === 'inference' ? '确认删除推理记录' : '确认删除下载记录',
      description: `${detail}\n仅删除历史记录与远端状态日志，不会删除磁盘或 Google Drive 上已生成/已下载的视频文件。`,
      confirmLabel: '确认删除记录',
      tone: 'danger',
    });
    if (ok) {
      await executeDeleteRecord(target);
    }
  };

  const executeDeleteRecord = async (
    target: { kind: 'inference'; task: JasnaTaskStatus } | { kind: 'download'; batch: DownloadBatchStatus }
  ) => {
    if (!session) return;
    const key = target.kind === 'inference' ? `inf:${target.task.id}` : `dl:${target.batch.id}`;
    setDeletingRecordKey(key);
    try {
      if (target.kind === 'inference') {
        await api.jasnaDeleteTask(session, target.task.id);
        if (detailTaskId === target.task.id) {
          setDetailTaskId('');
        }
        if (logsOpen && logsKind === 'task' && logsTargetId === target.task.id) {
          setLogsOpen(false);
        }
        pushToast({
          type: 'info',
          title: `已删除推理记录 ${target.task.id}`,
          detail: '仅删除记录与日志，输出视频文件未受影响',
        });
        await fetchOverview(true, true);
      } else {
        await api.deleteDownload(session, target.batch.id);
        if (logsOpen && logsKind === 'download' && logsTargetId === target.batch.id) {
          setLogsOpen(false);
        }
        pushToast({
          type: 'info',
          title: `已删除下载记录 ${target.batch.id}`,
          detail: '仅删除记录与日志，已下载的视频文件未受影响',
        });
        await fetchDownloads(true, true);
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '删除记录失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeletingRecordKey('');
    }
  };

  const handleReleaseSharedSSH = async () => {
    if (!session) return;
    try {
      const res = await api.disconnectSSHPool(session);
      pushToast({
        type: 'success',
        title: res.disconnected ? `已释放 ${session} 共享 SSH 管道` : `${session} 当前无活跃 SSH 管道`,
        detail: '后续将自动降级或按需重建管道，远端全部运行中任务不受影响',
      });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '释放 SSH 管道失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const gpu = overview?.gpu;
  const nodeGPUs = supportsMultiGPU ? overview?.gpus || [] : [];
  const hasMultiGPU = supportsMultiGPU && nodeGPUs.length > 1;
  const env = overview?.env;
  const memUsedGB = gpu ? gpu.mem_used_mb / 1024 : 0;
  const memTotalGB = gpu ? gpu.mem_total_mb / 1024 : 0;
  const memPct = memTotalGB > 0 ? Math.min(100, Math.round((memUsedGB / memTotalGB) * 100)) : 0;
  const utilPct = gpu ? Math.min(100, Math.round(gpu.util_percent)) : 0;
  const cpuCores = env?.cpu_cores || 0;
  const hasCPU = cpuCores > 0 || (env?.cpu_usage_percent || 0) > 0;
  const cpuPct = Math.min(100, Math.round(env?.cpu_usage_percent || 0));
  const ramUsedGB = env?.ram_used_gb || 0;
  const ramTotalGB = env?.ram_total_gb || 0;
  const ramPct = ramTotalGB > 0 ? Math.min(100, Math.round((ramUsedGB / ramTotalGB) * 100)) : 0;
  const diskTotalGB = env?.disk_total_gb || 0;
  const diskFreeGB = env?.disk_free_gb || 0;
  const diskUsedGB = env?.disk_used_gb ?? Math.max(0, diskTotalGB - diskFreeGB);
  const diskPct = diskTotalGB > 0 ? Math.min(100, Math.round((diskUsedGB / diskTotalGB) * 100)) : 0;
  const diskSummary = summarizeDisks(env?.disks, diskUsedGB, diskTotalGB, diskFreeGB);
  const hasMultiDisk = diskSummary.count > 1;
  const tileDiskUsedGB = hasMultiDisk ? diskSummary.totalUsedGB : diskUsedGB;
  const tileDiskTotalGB = hasMultiDisk ? diskSummary.totalSizeGB : diskTotalGB;
  const tileDiskFreeGB = hasMultiDisk ? diskSummary.totalFreeGB : diskFreeGB;
  const tileDiskPct = hasMultiDisk ? diskSummary.totalPct : diskPct;
  const isDiskLow = diskPct >= 85 || (diskFreeGB > 0 && diskFreeGB < 10) || (hasMultiDisk && diskSummary.totalPct >= 85);

  return (
    <div className="w-full space-y-4 sm:space-y-5">
      {/* Header Toolbar */}
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0">
            <h2 className="text-base sm:text-lg font-bold flex items-center gap-2">
              <Film className="w-5 h-5 text-emerald-500 dark:text-emerald-400 shrink-0" />
              <span>Jasna LTX 视频修复控制台</span>
            </h2>
            <p className="text-xs text-slate-500 mt-0.5">
              {workspaceMode === 'center'
                ? '本地持久化中央任务池、智能节点分配与跨设备并行调度'
                : 'GPU 遥测、多卡片并发监控与节点环境管理'}
            </p>
          </div>

          {/* Top-right actions: Key Manager + Mode Switcher */}
          <div className="flex items-center gap-2 shrink-0 ml-auto flex-wrap">
            <button
              type="button"
              onClick={() => setKeyManagerOpen(true)}
              className="inline-flex items-center justify-center gap-1.5 h-9 px-3 rounded-xl border border-amber-500/35 bg-amber-500/10 hover:bg-amber-500/15 text-amber-700 dark:text-amber-300 text-xs leading-none font-semibold cursor-pointer transition-colors"
            >
              <KeyRound className="w-3.5 h-3.5 text-amber-500 shrink-0" />
              <span className="leading-none">Key 管理</span>
              {jasnaKeys && (
                <span className="inline-flex items-center justify-center h-[18px] px-1.5 rounded-md bg-amber-500/20 font-mono text-[10px] leading-none tabular-nums">
                  {jasnaKeys.summary.enabled_keys} Key · {jasnaKeys.summary.active_processes}/
                  {jasnaKeys.summary.total_process_capacity}
                </span>
              )}
            </button>
            <div className="inline-flex items-center h-9 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-100/80 dark:bg-slate-900 p-1 text-xs">
              <button
                type="button"
                onClick={() => setWorkspaceMode('center')}
                className={`inline-flex items-center justify-center h-7 px-3 rounded-lg font-medium cursor-pointer transition-colors ${
                  workspaceMode === 'center'
                    ? 'bg-emerald-600 text-white shadow-xs'
                    : 'text-slate-600 dark:text-slate-300 hover:text-slate-900 dark:hover:text-white'
                }`}
              >
                多节点任务中心
              </button>
              <button
                type="button"
                onClick={() => setWorkspaceMode('node')}
                className={`inline-flex items-center justify-center h-7 px-3 rounded-lg font-medium cursor-pointer transition-colors ${
                  workspaceMode === 'node'
                    ? 'bg-emerald-600 text-white shadow-xs'
                    : 'text-slate-600 dark:text-slate-300 hover:text-slate-900 dark:hover:text-white'
                }`}
              >
                节点环境管理
              </button>
            </div>
          </div>
        </div>

        {workspaceMode === 'node' && (
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2.5">
            {sessionExists && (
              <div className="w-full sm:w-auto flex flex-wrap items-center gap-2">
                <NodeSelect
                  size="sm"
                  sessions={manageableSessions}
                  value={session}
                  onChange={(next) => selectNodeSession(next)}
                />
              </div>
            )}

            <div className="flex flex-wrap items-center gap-1.5 ml-auto">
              {sessionExists && (
                <button
                  type="button"
                  onClick={() => {
                    void fetchOverview(false, true);
                    void fetchDownloads(false, true);
                  }}
                  disabled={loadingOverview}
                  title="刷新节点状态"
                  className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-slate-200 dark:border-slate-700/80 bg-slate-50/70 dark:bg-slate-950/60 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-700 dark:text-slate-200 text-xs font-medium cursor-pointer transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
                >
                  <RefreshCw className={`w-3.5 h-3.5 text-slate-500 dark:text-slate-400 ${loadingOverview ? 'animate-spin' : ''}`} />
                  <span>刷新</span>
                </button>
              )}

              <button
                type="button"
                disabled={!sessionExists}
                title={!sessionExists ? '请先选择在线节点' : '配置当前节点的 Jasna、路径与上传凭证'}
                onClick={() => setCfgModalOpen(true)}
                className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-slate-200 dark:border-slate-700/80 bg-slate-50/70 dark:bg-slate-950/60 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-700 dark:text-slate-200 text-xs font-medium cursor-pointer transition-colors disabled:opacity-40 disabled:cursor-not-allowed"
              >
                <Settings2 className="w-3.5 h-3.5 text-amber-500 dark:text-amber-400" />
                <span>凭证与配置</span>
              </button>

              {sessionExists && (
                <button
                  type="button"
                  onClick={() => setPreflightOpen(true)}
                  className={`inline-flex items-center gap-1.5 h-8 px-2.5 rounded-lg border text-xs font-medium cursor-pointer transition-colors ${
                    preflightOpen
                      ? 'border-sky-500/50 bg-sky-500/10 text-sky-600 dark:text-sky-300'
                      : 'border-slate-200 dark:border-slate-700/80 bg-slate-50/70 dark:bg-slate-950/60 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-700 dark:text-slate-200'
                  }`}
                >
                  <ShieldCheck className="w-3.5 h-3.5 text-sky-500 dark:text-sky-400" />
                  <span>环境预检</span>
                </button>
              )}

              {sessionExists && (
                <button
                  type="button"
                  onClick={() => setDownloadModalOpen(true)}
                  className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-slate-200 dark:border-slate-700/80 bg-slate-50/70 dark:bg-slate-950/60 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-700 dark:text-slate-200 text-xs font-medium cursor-pointer transition-colors"
                >
                  <Download className="w-3.5 h-3.5 text-sky-500 dark:text-sky-400" />
                  <span>批量下载</span>
                  {activeDownloadCount > 0 && (
                    <span className="px-1.5 py-0.5 rounded-full bg-sky-500 text-slate-950 text-[10px] leading-none font-bold tabular-nums">
                      {activeDownloadCount}
                    </span>
                  )}
                </button>
              )}

              {isColabNode && overview?.ssh_tunnel_active && (
                <button
                  type="button"
                  onClick={handleReleaseSharedSSH}
                  title="释放共享 SSH 管道给 VS Code 使用，远端任务与状态监控不受影响"
                  className="inline-flex items-center gap-1.5 h-8 px-2.5 rounded-lg border border-slate-200 dark:border-slate-700/80 bg-slate-50/70 dark:bg-slate-950/60 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-700 dark:text-slate-200 text-xs font-medium cursor-pointer transition-colors"
                >
                  <Unplug className="w-3.5 h-3.5 text-amber-500 dark:text-amber-400" />
                  <span>SSH 释放 ({overview.ssh_channels})</span>
                </button>
              )}

              {sessionExists && (
                <>
                  <span className="hidden sm:block w-px h-4 bg-slate-200 dark:bg-slate-800 mx-0.5" />
                  {!initialProbing && !jasnaReady && !isDeployActive ? (
                    <>
                      <button
                        type="button"
                        onClick={() => void handleDeploy(false)}
                        disabled={deploying || loadingOverview}
                        className="inline-flex items-center gap-1.5 h-8 px-3 rounded-lg text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 shadow-xs disabled:opacity-50 cursor-pointer transition-colors"
                      >
                        {deploying ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Rocket className="w-3.5 h-3.5" />}
                        <span>一键部署 Jasna LTX</span>
                      </button>
                      <button
                        type="button"
                        onClick={() => openCreateModal(null, '', true)}
                        title="当前节点尚未部署 Jasna，新建任务将暂存在本节点队列中，待部署激活完成后自动启动"
                        className="inline-flex items-center gap-1.5 h-8 px-3.5 rounded-lg text-xs font-semibold bg-emerald-600 hover:bg-emerald-500 text-white shadow-xs cursor-pointer transition-colors"
                      >
                        <Plus className="w-3.5 h-3.5" />
                        <span>新建任务</span>
                      </button>
                    </>
                  ) : (
                    <button
                      type="button"
                      onClick={() => openCreateModal(null, '', true)}
                      disabled={initialProbing}
                      title={
                        initialProbing
                          ? '正在检测设备环境，请稍候...'
                          : !jasnaReady
                          ? '当前节点正在部署或尚未完成部署，新建任务将暂存在本节点队列中，待就绪后自动启动'
                          : undefined
                      }
                      className="inline-flex items-center gap-1.5 h-8 px-3.5 rounded-lg text-xs font-semibold bg-emerald-600 hover:bg-emerald-500 text-white shadow-xs disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer transition-colors"
                    >
                      <Plus className="w-3.5 h-3.5" />
                      <span>新建任务</span>
                    </button>
                  )}
                </>
              )}
            </div>
          </div>
        )}
      </div>

      {workspaceMode === 'center' ? (
        <JasnaTaskCenterPanel
          taskPool={effectiveTaskPool}
          sessions={manageableSessions}
          accounts={accounts}
          colabRuntimeLimits={colabRuntimeLimits}
          loading={loadingTaskPool}
          busyTaskId={busyPoolTaskId}
          togglingNodeKey={togglingNodeKey}
          cancellingDeployNodeKey={cancellingDeployNodeKey}
          onRefresh={() => void fetchTaskPool(false, true)}
          onOpenCreate={() => openCreateModal(null, '', false)}
          onOpenBatchDeploy={() => setBatchDeployOpen(true)}
          onOpenNodeManage={(nodeKey) => selectNodeSession(nodeKey, true)}
          onToggleNodeDispatch={handleToggleNodeDispatch}
          onCancelNodeDeploy={(nodeKey) => void handleCancelDeploy(nodeKey)}
          onSelectTask={(mt) => setDetailManagedTaskId(mt.id)}
          onOpenLogs={(id) => openManagedLogs(id)}
          onEditTask={openEditManagedModal}
          onCloneTask={openCloneManagedModal}
          onReorderTasks={handleReorderManagedTasks}
          onPauseTask={handlePauseManagedTask}
          onUnpauseTask={handleUnpauseManagedTask}
          onDispatchNow={handleDispatchNowManagedTask}
          onAssignTaskNode={handleAssignManagedTaskNode}
          onCancelTask={handleCancelManagedTask}
          onRetryTask={handleRetryManagedTask}
          onConfirmTask={handleConfirmManagedTask}
          onDeleteTask={handleDeleteManagedTask}
          onOpenRcloneFiles={onOpenRcloneFiles}
        />
      ) : !session || !sessionExists ? (
        <NodeRequiredEmptyState
          featureTitle="Jasna LTX 视频修复控制台"
          featureDesc="请先接入一台算力节点（本机 Linux GPU、私有 SSH 服务器，或登录 Colab 账号后创建云端设备），随后即可在此一键部署 Jasna LTX 并运行推理任务。"
          totalNodeCount={totalActiveNodeCount}
          accountScope={accountScope}
          colabEnabled={colabEnabled}
          hasReadyColabAccount={hasReadyColabAccount}
          onResetScope={() => onChangeAccountScope?.('all')}
          onOpenWizard={onOpenWizard}
          onNavigate={onNavigate}
          onOpenCreateColab={onOpenCreateColab}
        />
      ) : (
        <>
          {/* 1. Unified Compact GPU, System Telemetry & Environment Card */}
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-2.5 sm:p-3 space-y-2 shadow-sm">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0 flex flex-wrap items-center gap-x-2 gap-y-0.5 flex-1">
                <h3 className="text-sm sm:text-base font-bold tracking-tight shrink-0">
                  {selectedSessInfo?.name || session}
                </h3>
                <span
                  className={`text-[10px] px-2 py-0.5 rounded-full font-semibold shrink-0 inline-flex items-center gap-1 ${
                    initialProbing
                      ? 'bg-sky-500/15 text-sky-400'
                      : isDeployActive
                      ? 'bg-amber-500/15 text-amber-400'
                      : hasRunningTasks
                      ? 'bg-emerald-500/15 text-emerald-500'
                      : !overview?.env.jasna_installed
                      ? 'bg-rose-500/15 text-rose-400'
                      : !overview?.env.activated && activating
                      ? 'bg-sky-500/15 text-sky-400'
                      : !overview?.env.activated
                      ? 'bg-amber-500/15 text-amber-400'
                      : 'bg-emerald-500/15 text-emerald-500'
                  }`}
                >
                  {initialProbing ? (
                    <>
                      <Loader2 className="w-2.5 h-2.5 animate-spin" />
                      环境检测中...
                    </>
                  ) : isDeployActive ? (
                    '部署中'
                  ) : hasRunningTasks ? (
                    `运行中 ${activeTaskCount}/${maxConcurrent}`
                  ) : !overview?.env.jasna_installed ? (
                    '未部署 Jasna'
                  ) : !overview?.env.activated && activating ? (
                    <>
                      <Loader2 className="w-2.5 h-2.5 animate-spin" />
                      激活中...
                    </>
                  ) : !overview?.env.activated ? (
                    '未激活'
                  ) : (
                    '在线就绪'
                  )}
                </span>
                {currentNodeDispatchDisabled && (
                  <span className="inline-flex items-center gap-1 text-[10px] px-2 py-0.5 rounded-full border border-rose-500/35 bg-rose-500/15 text-rose-600 dark:text-rose-400 font-semibold shrink-0">
                    <Pause className="w-2.5 h-2.5 shrink-0" />
                    已停用派发
                  </span>
                )}
                {isColabNode && runtimeStats && (
                  <span
                    title={`剩余 ${runtimeStats.remainingText} · 预计 ${runtimeStats.expiresAtText} 回收（上限 ${formatRuntimeHours(runtimeStats.maxRuntimeHours)}h）`}
                    className={`inline-flex items-center gap-1 text-[10px] px-2 py-0.5 rounded-full border font-mono tabular-nums shrink-0 ${
                      runtimeStats.inFinalCountdown || runtimeStats.level === 'critical'
                        ? 'border-rose-500/35 bg-rose-500/15 text-rose-400'
                        : runtimeStats.level === 'warning'
                        ? 'border-amber-500/35 bg-amber-500/15 text-amber-400'
                        : 'border-slate-300 dark:border-slate-700 bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300'
                    }`}
                  >
                    <Trash2 className="w-2.5 h-2.5 shrink-0" />
                    <span>{runtimeStats.remainingCompactText}</span>
                  </span>
                )}
                <span
                  className="text-[11px] text-slate-400 font-mono truncate max-w-full flex items-center gap-1.5"
                  title={
                    gpu
                      ? hasMultiGPU
                        ? `${formatGPUSummary(nodeGPUs, gpu)}${gpu.driver_version ? ` / Driver ${gpu.driver_version}` : ''}`
                        : `${gpu.name} (${Math.round(memTotalGB)}GB) ${gpu.temp_c.toFixed(0)}°C ${gpu.power_w.toFixed(0)}W${gpu.driver_version ? ` / Driver ${gpu.driver_version}` : ''}`
                      : selectedSessInfo?.hardware || ''
                  }
                >
                  {selectedSessInfo && <ProviderBadge provider={selectedSessInfo.provider} compact />}
                  <span>
                    {gpu
                      ? hasMultiGPU
                        ? formatGPUSummary(nodeGPUs, gpu)
                        : `${gpu.name} (${Math.round(memTotalGB)}GB) ${gpu.temp_c.toFixed(0)}°C ${gpu.power_w.toFixed(0)}W`
                      : selectedSessInfo?.hardware || '正在探测设备状态...'}
                    {overview?.env.os_pretty_name ? ` / ${overview.env.os_pretty_name}` : ''}
                  </span>
                </span>
              </div>

              <div className="flex flex-wrap items-center gap-1.5 w-full sm:w-auto justify-end">
                {initialProbing ? (
                  <button
                    type="button"
                    disabled
                    title="正在探测设备是否已安装 Jasna 环境，检测完成前已禁用部署操作"
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium border border-slate-300 dark:border-slate-700 text-slate-400 opacity-60 cursor-not-allowed"
                  >
                    <Loader2 className="w-3 h-3 animate-spin" /> 环境检测中...
                  </button>
                ) : isDeployActive ? (
                  <>
                    <button
                      type="button"
                      onClick={() => openTaskLogs('deploy')}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium bg-amber-500/15 text-amber-400 cursor-pointer"
                    >
                      <Loader2 className="w-3 h-3 animate-spin" /> 部署日志 ({overview?.deploy?.step || '安装中'})
                    </button>
                    <button
                      type="button"
                      disabled={cancellingDeploy}
                      onClick={() => void handleCancelDeploy(session)}
                      title="终止当前部署或重置卡死状态，方便重新部署或从失败阶段继续"
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium border border-rose-500/35 bg-rose-500/15 hover:bg-rose-500/25 text-rose-400 disabled:opacity-50 cursor-pointer"
                    >
                      {cancellingDeploy ? (
                        <Loader2 className="w-3 h-3 animate-spin" />
                      ) : (
                        <Square className="w-3 h-3" />
                      )}
                      停止部署
                    </button>
                  </>
                ) : (
                  <>
                    {overview?.env.worker_upgrade_pending && (
                      <button
                        type="button"
                        onClick={() => void handleUpgradeWorker()}
                        disabled={upgradingWorker || loadingOverview}
                        title={
                          overview?.env.worker_upgrade_blocked_reason || '更新远端 colab-worker 程序至最新版本（原生运行中任务不受影响）'
                        }
                        className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium bg-indigo-500/15 text-indigo-400 border border-indigo-500/30 hover:bg-indigo-500/25 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                      >
                        {upgradingWorker && <Loader2 className="w-3 h-3 animate-spin" />}
                        升级 Worker
                      </button>
                    )}
                    {!overview?.env.jasna_installed ? (
                      <button
                        type="button"
                        onClick={() => void handleDeploy(false)}
                        disabled={deploying || loadingOverview}
                        className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:py-1 rounded-lg text-[11px] font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                      >
                        {deploying ? <Loader2 className="w-3 h-3 animate-spin" /> : <Rocket className="w-3 h-3" />}
                        一键部署 Jasna LTX
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={() => void handleConfirmUpdateJasna()}
                        disabled={deploying || anyActiveWork || loadingOverview}
                        title={
                          anyActiveWork
                            ? '当前设备有正在运行的任务或下载，禁止更新 Jasna 版本'
                            : '检查并更新设备上的 Jasna 版本'
                        }
                        className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                      >
                        更新 Jasna 版本
                      </button>
                    )}
                  </>
                )}
                <button
                  type="button"
                  onClick={() => void handleToggleNodeDispatch(session, !currentNodeDispatchDisabled)}
                  disabled={togglingNodeKey === session}
                  title={
                    currentNodeDispatchDisabled
                      ? '启用该节点，恢复自动与手动任务下发'
                      : '停用后停止向该节点下发新任务，正在运行的任务不受影响'
                  }
                  className={`inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium border cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed ${
                    currentNodeDispatchDisabled
                      ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/25'
                      : 'border-rose-500/35 bg-rose-500/10 text-rose-600 dark:text-rose-400 hover:bg-rose-500/20'
                  }`}
                >
                  {togglingNodeKey === session ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : currentNodeDispatchDisabled ? (
                    <Play className="w-3 h-3 fill-current" />
                  ) : (
                    <Pause className="w-3 h-3" />
                  )}
                  {currentNodeDispatchDisabled ? '启用节点' : '停用节点'}
                </button>
              </div>
            </div>

            {currentNodeDispatchDisabled && (
              <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-1.5 text-xs text-rose-600 dark:text-rose-300 flex flex-wrap items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 min-w-0">
                  <AlertTriangle className="w-3.5 h-3.5 shrink-0 text-rose-500 dark:text-rose-400" />
                  <span>该节点已手动停用，暂停接收新任务下发（当前运行中的任务不受影响）</span>
                </span>
                <button
                  type="button"
                  disabled={togglingNodeKey === session}
                  onClick={() => void handleToggleNodeDispatch(session, false)}
                  className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border border-emerald-500/40 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/25 text-[11px] font-semibold cursor-pointer disabled:opacity-50 shrink-0"
                >
                  <Play className="w-2.5 h-2.5 fill-current" />
                  立即启用
                </button>
              </div>
            )}

            {/* Single Unified Compact Metric Strip + Environment Badges */}
            <div className="rounded-xl bg-slate-50 dark:bg-slate-950/70 border border-slate-200 dark:border-slate-800 px-3 py-2 space-y-2">
              <div className={`grid grid-cols-2 sm:grid-cols-3 ${runtimeStats ? 'lg:grid-cols-6' : 'lg:grid-cols-5'} gap-x-3 gap-y-2`}>
                {/* GPU Utilization */}
                <div className="min-w-0 space-y-1">
                  <div className="flex items-center justify-between gap-1 text-[11px]">
                    <span className="inline-flex items-center gap-1 text-slate-500 shrink-0">
                      <Gauge className="w-3 h-3 shrink-0 text-emerald-500/80 dark:text-emerald-400/80" />
                      <span>GPU 负载</span>
                    </span>
                    <span className="font-mono font-semibold text-emerald-400 tabular-nums truncate">
                      {gpu ? `${utilPct}%` : '--'}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full rounded-full bg-emerald-500 transition-all duration-500"
                      style={{ width: `${utilPct}%` }}
                    />
                  </div>
                </div>

                {/* VRAM */}
                <div className="min-w-0 space-y-1">
                  <div className="flex items-center justify-between gap-1 text-[11px]">
                    <span className="inline-flex items-center gap-1 text-slate-500 shrink-0">
                      <MemoryStick className="w-3 h-3 shrink-0 text-indigo-500/80 dark:text-indigo-400/80" />
                      <span>显存</span>
                    </span>
                    <span className="font-mono font-semibold text-indigo-400 tabular-nums truncate">
                      {gpu ? `${memUsedGB.toFixed(1)}/${Math.round(memTotalGB)}G` : '--'}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full rounded-full bg-indigo-500 transition-all duration-500"
                      style={{ width: `${memPct}%` }}
                    />
                  </div>
                </div>

                {/* CPU */}
                <div
                  className="min-w-0 space-y-1"
                  title={cpuCores > 0 ? `CPU ${cpuCores} 核 · 当前负载 ${cpuPct}%` : 'CPU 负载'}
                >
                  <div className="flex items-center justify-between gap-1 text-[11px]">
                    <span className="text-slate-500 shrink-0">
                      CPU{cpuCores > 0 ? ` (${cpuCores}C)` : ''}
                    </span>
                    <span className="font-mono font-semibold text-sky-400 tabular-nums truncate">
                      {hasCPU ? `${cpuPct}%` : '--'}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full rounded-full bg-sky-500 transition-all duration-500"
                      style={{ width: `${cpuPct}%` }}
                    />
                  </div>
                </div>

                {/* System RAM */}
                <div className="min-w-0 space-y-1">
                  <div className="flex items-center justify-between gap-1 text-[11px]">
                    <span className="text-slate-500 shrink-0">内存</span>
                    <span className="font-mono font-semibold text-violet-400 tabular-nums truncate">
                      {ramTotalGB > 0 ? `${ramUsedGB.toFixed(1)}/${Math.round(ramTotalGB)}G` : '--'}
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full rounded-full bg-violet-500 transition-all duration-500"
                      style={{ width: `${ramPct}%` }}
                    />
                  </div>
                </div>

                {/* Disk Storage */}
                {(() => {
                  const canOpenDiskModal = Boolean(session && sessionExists);
                  const singleDiskTargetPath =
                    diskSummary.primaryDisk?.mount_point || selectedSessInfo?.work_dir || '/';
                  const diskTileTooltip = hasMultiDisk
                    ? (() => {
                        const stripTargets = summarizeStorageTargets(
                          overview?.env.storage_targets,
                          rcloneQuota ?? overview?.env.rclone_quota ?? null,
                        );
                        const effectiveOutputDir =
                          (sessionCfgMeta?.session === session ? sessionCfgMeta.effective.output_dir : '') ||
                          selectedSessInfo?.output_dir ||
                          '';
                        const outputDiskMount = resolveOutputDiskMount(
                          effectiveOutputDir,
                          diskSummary.disks,
                          overview?.env.username || selectedSessInfo?.user,
                        );
                        return diskSummary.disks
                          .map((d) => {
                            const matchedUpload = isDiskStorageTarget(d.mount_point, stripTargets);
                            const isOutputStorage = isSameMountPoint(d.mount_point, outputDiskMount);
                            const tags: string[] = [];
                            if (d.is_primary) tags.push('工作盘');
                            else if (d.mount_point === '/') tags.push('系统盘');
                            if (isOutputStorage) tags.push('存储盘');
                            if (matchedUpload) tags.push('上传盘');
                            const tagText = tags.length > 0 ? ` (${tags.join(' · ')})` : '';
                            return `${d.mount_point}${tagText}: 已用 ${formatStorageGB(d.used_gb)} / ${formatStorageGB(d.total_gb)}, 剩 ${formatStorageGB(d.free_gb)}`;
                          })
                          .join('\n');
                      })()
                    : tileDiskTotalGB > 0
                    ? `已用 ${formatStorageGB(tileDiskUsedGB)} / 总计 ${formatStorageGB(tileDiskTotalGB)} · 剩余可用 ${formatStorageGB(tileDiskFreeGB)}`
                    : `剩余可用 ${formatStorageGB(tileDiskFreeGB)}`;
                  const diskTileContent = (
                    <>
                      <div className="flex items-center justify-between gap-1 text-[11px]">
                        <span className="text-slate-500 shrink-0">硬盘</span>
                        <span
                          className={`font-mono font-semibold tabular-nums truncate ${
                            isDiskLow ? 'text-amber-400' : 'text-cyan-400'
                          }`}
                        >
                          {tileDiskTotalGB > 0
                            ? `${formatStorageCompactGB(tileDiskUsedGB)}/${formatStorageCompactGB(tileDiskTotalGB)} (剩${formatStorageCompactGB(tileDiskFreeGB)})`
                            : env
                            ? `剩 ${formatStorageGB(tileDiskFreeGB)}`
                            : '--'}
                        </span>
                      </div>
                      <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                        <div
                          className={`h-full rounded-full transition-all duration-500 ${
                            isDiskLow ? 'bg-amber-500' : 'bg-cyan-500'
                          }`}
                          style={{ width: `${tileDiskPct}%` }}
                        />
                      </div>
                    </>
                  );
                  if (canOpenDiskModal) {
                    return (
                      <button
                        type="button"
                        onClick={() =>
                          setDiskFileModal({
                            session,
                            kind: 'local',
                            path: singleDiskTargetPath,
                            title: singleDiskTargetPath,
                            badge: '磁盘',
                          })
                        }
                        title={`${diskTileTooltip}\n（点击弹出文件管理器）`}
                        className={`min-w-0 space-y-1 text-left rounded-md -mx-1 px-1 py-0.5 hover:bg-slate-200/40 dark:hover:bg-slate-800/40 transition-colors cursor-pointer ${
                          runtimeStats ? '' : 'col-span-2 sm:col-span-1'
                        }`}
                      >
                        {diskTileContent}
                      </button>
                    );
                  }
                  return (
                    <div
                      className={`min-w-0 space-y-1 ${runtimeStats ? '' : 'col-span-2 sm:col-span-1'}`}
                      title={diskTileTooltip}
                    >
                      {diskTileContent}
                    </div>
                  );
                })()}

                {/* Remaining Runtime */}
                {runtimeStats && (
                  <div
                    className="min-w-0 space-y-1"
                    title={`剩余可用 ${runtimeStats.remainingText}（预计 ${runtimeStats.expiresAtText} 回收 · 上限 ${formatRuntimeHours(runtimeStats.maxRuntimeHours)}h）`}
                  >
                    <div className="flex items-center justify-between gap-1 text-[11px]">
                      <span className="text-slate-500 shrink-0">剩余时长</span>
                      <span
                        className={`font-mono font-semibold tabular-nums truncate ${
                          runtimeStats.inFinalCountdown || runtimeStats.level === 'critical'
                            ? 'text-rose-400'
                            : runtimeStats.level === 'warning'
                            ? 'text-amber-400'
                            : 'text-emerald-400'
                        }`}
                      >
                        {runtimeStats.remainingText}
                      </span>
                    </div>
                    <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                      <div
                        className={`h-full rounded-full transition-all duration-500 ${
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
              </div>

              {(() => {
                const activeQuota = rcloneQuota ?? overview?.env.rclone_quota ?? null;
                const storageTargets = summarizeStorageTargets(overview?.env.storage_targets, activeQuota);
                const showStorageStrip = hasMultiDisk || storageTargets.length > 0;
                if (!showStorageStrip) return null;
                const localDisks = diskSummary.disks.length > 0
                  ? diskSummary.disks
                  : env
                  ? [
                      {
                        mount_point: selectedSessInfo?.work_dir || '/',
                        total_gb: tileDiskTotalGB,
                        used_gb: tileDiskUsedGB,
                        free_gb: tileDiskFreeGB,
                        is_primary: true,
                      },
                    ]
                  : [];
                const extraTargets = storageTargets.filter(
                  (st) =>
                    st.kind !== 'local_dir' ||
                    !st.mountPoint ||
                    !localDisks.some((d) => d.mount_point === st.mountPoint),
                );
                const effectiveOutputDir =
                  (sessionCfgMeta?.session === session ? sessionCfgMeta.effective.output_dir : '') ||
                  selectedSessInfo?.output_dir ||
                  '';
                const outputDiskMount = resolveOutputDiskMount(
                  effectiveOutputDir,
                  localDisks,
                  overview?.env.username || selectedSessInfo?.user,
                );
                const storageTileCount = localDisks.length + extraTargets.length;
                const gridColsClass = storageTileCount >= 4 ? 'lg:grid-cols-4' : 'lg:grid-cols-3';

                const canOpenDiskModal = Boolean(session && sessionExists);

                return (
                  <div className={`grid grid-cols-1 sm:grid-cols-2 ${gridColsClass} gap-2 pt-1.5 border-t border-slate-200/60 dark:border-slate-800/70`}>
                    {localDisks.map((d) => {
                      const pct = d.total_gb > 0 ? Math.min(100, Math.round((d.used_gb / d.total_gb) * 100)) : 0;
                      const low = pct >= 85 || (d.free_gb > 0 && d.free_gb < 10);
                      const isOutputStorage = isSameMountPoint(d.mount_point, outputDiskMount);
                      const matchedStorage = isDiskStorageTarget(d.mount_point, storageTargets);
                      const baseTooltip = [
                        'device' in d ? d.device : '',
                        'fs_type' in d ? d.fs_type : '',
                        isOutputStorage && effectiveOutputDir ? `存储盘: ${effectiveOutputDir}` : '',
                        matchedStorage ? `上传盘: ${matchedStorage.target}` : '',
                        `已用 ${formatStorageGB(d.used_gb)} / 总计 ${formatStorageGB(d.total_gb)} · 剩 ${formatStorageGB(d.free_gb)}`,
                      ]
                        .filter(Boolean)
                        .join(' · ');
                      const diskBadge = matchedStorage
                        ? '上传盘'
                        : isOutputStorage
                        ? '存储盘'
                        : d.is_primary
                        ? '工作盘'
                        : d.mount_point === '/'
                        ? '系统盘'
                        : '磁盘';
                      const inner = (
                        <>
                          <div className="flex items-center justify-between gap-1.5 text-[11px]">
                            <span className="inline-flex items-center gap-1 min-w-0">
                              <HardDrive className="w-3 h-3 text-slate-400 group-hover:text-cyan-400 transition-colors shrink-0" />
                              <code className="font-mono text-slate-600 dark:text-slate-300 group-hover:text-slate-900 dark:group-hover:text-white transition-colors truncate">{d.mount_point}</code>
                              {d.is_primary ? (
                                <span className="px-1 rounded bg-amber-500/15 text-amber-500 text-[10px] shrink-0">工作盘</span>
                              ) : d.mount_point === '/' ? (
                                <span className="px-1 rounded bg-slate-500/15 text-slate-400 text-[10px] shrink-0">系统盘</span>
                              ) : null}
                              {isOutputStorage && (
                                <span className="px-1 rounded bg-cyan-500/15 text-cyan-600 dark:text-cyan-400 text-[10px] shrink-0">存储盘</span>
                              )}
                              {matchedStorage && (
                                <span className="px-1 rounded bg-emerald-500/15 text-emerald-500 dark:text-emerald-400 text-[10px] shrink-0">上传盘</span>
                              )}
                            </span>
                            <span className={`font-mono font-medium tabular-nums shrink-0 ${low ? 'text-amber-400' : 'text-cyan-400'}`}>
                              {formatStorageCompactGB(d.used_gb)}/{formatStorageCompactGB(d.total_gb)} (剩{formatStorageCompactGB(d.free_gb)})
                            </span>
                          </div>
                          <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                            <div
                              className={`h-full rounded-full transition-all duration-500 ${low ? 'bg-amber-500' : 'bg-cyan-500'}`}
                              style={{ width: `${pct}%` }}
                            />
                          </div>
                        </>
                      );
                      if (canOpenDiskModal) {
                        return (
                          <button
                            key={d.mount_point}
                            type="button"
                            onClick={() =>
                              setDiskFileModal({
                                session,
                                kind: 'local',
                                path: d.mount_point || '/',
                                title: d.mount_point || '/',
                                badge: diskBadge,
                              })
                            }
                            title={`${baseTooltip}（点击弹出文件管理器）`}
                            className="group w-full min-w-0 space-y-1 text-left rounded-md -mx-1 px-1.5 py-1 hover:bg-slate-200/60 dark:hover:bg-slate-800/60 transition-colors cursor-pointer"
                          >
                            {inner}
                          </button>
                        );
                      }
                      return (
                        <div key={d.mount_point} className="min-w-0 space-y-1 py-1" title={baseTooltip}>
                          {inner}
                        </div>
                      );
                    })}

                    {extraTargets.map((st) => {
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
                      const inner = (
                        <>
                          <div className="flex items-center justify-between gap-1.5 text-[11px]">
                            <span className="inline-flex items-center gap-1 min-w-0">
                              {st.isCloud ? (
                                <Cloud className={`w-3 h-3 shrink-0 ${iconCls}`} />
                              ) : (
                                <HardDrive className={`w-3 h-3 shrink-0 ${iconCls}`} />
                              )}
                              <code className="font-mono text-slate-600 dark:text-slate-300 group-hover:text-slate-900 dark:group-hover:text-white transition-colors truncate">
                                {st.displayTarget}
                              </code>
                              <span className="px-1 rounded bg-emerald-500/15 text-emerald-500 dark:text-emerald-400 text-[10px] shrink-0">
                                {st.badgeLabel}
                              </span>
                            </span>
                            <span className={`font-mono font-medium tabular-nums shrink-0 ${valCls}`}>
                              {st.valueText}
                            </span>
                          </div>
                          <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                            <div
                              className={`h-full rounded-full transition-all duration-500 ${barCls}`}
                              style={{ width: `${st.pct}%` }}
                            />
                          </div>
                        </>
                      );
                      if (canOpenDiskModal) {
                        const targetKind: 'local' | 'rclone' = st.kind === 'rclone' ? 'rclone' : 'local';
                        const targetPath =
                          st.kind === 'rclone'
                            ? st.target || ''
                            : st.kind === 'drive_mount'
                            ? st.target || '/content/drive/MyDrive'
                            : st.target || st.mountPoint || '/';
                        return (
                          <button
                            key={st.key}
                            type="button"
                            onClick={() =>
                              setDiskFileModal({
                                session,
                                kind: targetKind,
                                path: targetPath,
                                title: st.displayTarget,
                                badge: st.badgeLabel,
                              })
                            }
                            title={`${st.tooltipText}（点击弹出文件管理器）`}
                            className="group w-full min-w-0 space-y-1 text-left rounded-md -mx-1 px-1.5 py-1 hover:bg-slate-200/60 dark:hover:bg-slate-800/60 transition-colors cursor-pointer"
                          >
                            {inner}
                          </button>
                        );
                      }
                      return (
                        <div key={st.key} title={st.tooltipText} className="min-w-0 space-y-1 text-left py-1">
                          {inner}
                        </div>
                      );
                    })}
                  </div>
                );
              })()}

              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 pt-1.5 border-t border-slate-200/60 dark:border-slate-800/70 text-[11px]">
                <div className="flex flex-wrap items-center gap-1.5">
                  {overview?.env && (
                    <span
                      className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium ${
                        overview.env.worker_upgrade_pending
                          ? 'bg-amber-500/15 text-amber-400'
                          : 'bg-emerald-500/15 text-emerald-400'
                      }`}
                      title={
                        overview.env.worker_upgrade_blocked_reason ||
                        `原生 Worker 直控模式${overview.env.worker_version ? ` (v${overview.env.worker_version})` : ''}`
                      }
                    >
                      {overview.env.worker_upgrade_pending ? (
                        <ArrowUpCircle className="w-3 h-3 shrink-0" />
                      ) : (
                        <Zap className="w-3 h-3 shrink-0" />
                      )}
                      <span>
                        {overview.env.worker_upgrade_pending
                          ? overview.env.worker_upgrade_mandatory
                            ? 'Worker 需强制升级'
                            : 'Worker 待升级'
                          : overview.env.worker_version
                          ? /^worker\b/i.test(overview.env.worker_version)
                            ? overview.env.worker_version
                            : `Worker ${overview.env.worker_version.replace(/^v/i, '')}`
                          : 'Worker 就绪'}
                      </span>
                    </span>
                  )}
                  {(() => {
                    if (initialProbing) {
                      return (
                        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium bg-slate-700/40 text-slate-400">
                          <Loader2 className="w-3 h-3 animate-spin" />
                          Jasna 检测中...
                        </span>
                      );
                    }
                    if (!overview?.env.jasna_installed) {
                      return (
                        <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium bg-amber-500/15 text-amber-400">
                          <ArrowDownCircle className="w-3 h-3 shrink-0" /> Jasna 未部署
                        </span>
                      );
                    }
                    const rawVer = (overview.env.jasna_version || '').trim();
                    const baseLabel = rawVer
                      ? /^jasna\b/i.test(rawVer)
                        ? rawVer
                        : `Jasna ${rawVer}`
                      : 'Jasna 已部署';
                    if (overview.env.activated) {
                      const boundIDs = overview.env.activated_key_ids || [];
                      return (
                        <div className="inline-flex flex-wrap items-center gap-1">
                          <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium bg-emerald-500/15 text-emerald-400">
                            <CheckCircle2 className="w-3 h-3" /> {baseLabel} · 已激活
                          </span>
                          {boundIDs.map((kid) => {
                            const matchedKey = jasnaKeys?.keys.find((k) => k.id === kid);
                            const label = matchedKey?.name || kid;
                            return (
                              <span
                                key={kid}
                                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 border border-amber-500/35 bg-amber-500/10 text-amber-600 dark:text-amber-300 font-mono text-[10px]"
                              >
                                <KeyRound className="w-2.5 h-2.5 shrink-0" />
                                {label}
                                <button
                                  type="button"
                                  disabled={unbindingNodeKeyId === kid}
                                  onClick={() => void handleDeactivateCurrentNodeKey(kid, label)}
                                  title={`解绑 Key「${label}」`}
                                  className="ml-0.5 hover:text-rose-500 cursor-pointer disabled:opacity-40"
                                >
                                  <X className="w-2.5 h-2.5" />
                                </button>
                              </span>
                            );
                          })}
                        </div>
                      );
                    }
                    if (activating) {
                      return (
                        <span
                          title="正在后台校验激活码，完成后自动更新状态"
                          className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium bg-sky-500/15 text-sky-400"
                        >
                          <Loader2 className="w-3 h-3 animate-spin" /> {baseLabel} · 激活中...
                        </span>
                      );
                    }
                    return (
                      <button
                        type="button"
                        onClick={openActivateModalForCurrentNode}
                        title="点击从 Key 管理器分配或手动输入激活码"
                        className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium bg-amber-500/15 text-amber-400 hover:bg-amber-500/25 border border-amber-500/50 hover:border-amber-400/80 cursor-pointer transition-colors"
                      >
                        <KeyRound className="w-3 h-3" /> {baseLabel} · 待激活
                      </button>
                    );
                  })()}
                  {(() => {
                    const effectiveNodeUploadMode = (
                      sessionCfgMeta?.effective.upload_mode ||
                      cfgMeta?.config.upload_mode ||
                      'none'
                    ).toLowerCase();
                    const nodeDriveMounted = Boolean(supportsDriveMount && overview?.env.drive_mounted);
                    const badge = resolveUploadBadgeMeta(
                      effectiveNodeUploadMode,
                      Boolean(overview?.env.rclone_installed && overview?.env.rclone_configured),
                      nodeDriveMounted,
                      true
                    );
                    return (
                      <button
                        type="button"
                        onClick={() => setCfgModalOpen(true)}
                        title={
                          supportsDriveMount
                            ? '点击配置当前 Colab 节点 Jasna 参数、Google Drive (/content/drive) 与 rclone'
                            : '点击配置当前节点 Jasna 参数、目录路径与 rclone 凭证'
                        }
                        className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium border cursor-pointer transition-colors ${
                          initialProbing
                            ? 'border-slate-500/45 hover:border-slate-400/70 bg-slate-700/40 text-slate-400 hover:bg-slate-700/60'
                            : badge.tone === 'rose'
                            ? 'border-rose-500/50 hover:border-rose-400/80 bg-rose-500/15 text-rose-500 dark:text-rose-400 hover:bg-rose-500/25'
                            : badge.tone === 'emerald'
                            ? 'border-emerald-500/50 hover:border-emerald-400/80 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/25'
                            : 'border-amber-500/50 hover:border-amber-400/80 bg-amber-500/15 text-amber-600 dark:text-amber-400 hover:bg-amber-500/25'
                        }`}
                      >
                        {initialProbing ? (
                          <>
                            <Loader2 className="w-3 h-3 animate-spin shrink-0" />
                            <span>传输检测中...</span>
                          </>
                        ) : (
                          <>
                            {effectiveNodeUploadMode === 'none' ? (
                              <HardDrive className="w-3 h-3 shrink-0" />
                            ) : effectiveNodeUploadMode === 'local_dir' ? (
                              <Folder className="w-3 h-3 shrink-0" />
                            ) : effectiveNodeUploadMode === 'drive_mount' ? (
                              badge.ready ? (
                                <HardDrive className="w-3 h-3 shrink-0" />
                              ) : (
                                <AlertTriangle className="w-3 h-3 shrink-0" />
                              )
                            ) : badge.ready ? (
                              <CloudUpload className="w-3 h-3 shrink-0" />
                            ) : (
                              <AlertTriangle className="w-3 h-3 shrink-0" />
                            )}
                            <span>{badge.text}</span>
                          </>
                        )}
                      </button>
                    );
                  })()}
                </div>
                <div className="flex flex-wrap items-center gap-1.5 ml-auto">
                  {waitingTaskCount > 0 && (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium font-mono bg-amber-500/15 text-amber-400">
                      <Clock className="w-3 h-3 shrink-0" />
                      <span>等待 {waitingTaskCount}</span>
                    </span>
                  )}
                  <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium font-mono bg-slate-200/80 dark:bg-slate-800/70 text-slate-700 dark:text-slate-300">
                    并发 {activeTaskCount}/{maxConcurrent}
                  </span>
                </div>
              </div>

              {hasMultiGPU && (
                <div className="pt-2 border-t border-slate-200/60 dark:border-slate-800/70 space-y-1.5">
                  <div className="flex items-center justify-between gap-2 text-[11px]">
                    <span className="font-medium text-slate-400">
                      多 GPU 设备状态（共识别 {nodeGPUs.length} 张 · 单任务绑定单卡，多任务可跨卡并行）
                    </span>
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-2">
                    {nodeGPUs.map((g, idx) => {
                      const gpuIdxStr = String(g.index ?? idx);
                      const tasksOnCard = activeTasks.filter((t) => ((t.gpu_index || '0').trim() || '0') === gpuIdxStr);
                      const cardMemUsed = g.mem_used_mb / 1024;
                      const cardMemTotal = g.mem_total_mb / 1024;
                      const cardMemPct = cardMemTotal > 0 ? Math.min(100, Math.round((cardMemUsed / cardMemTotal) * 100)) : 0;
                      const cardUtilPct = Math.min(100, Math.round(g.util_percent || 0));
                      return (
                        <div
                          key={`multi-gpu-card-${gpuIdxStr}`}
                          className={`rounded-lg border px-2.5 py-2 space-y-1.5 text-[11px] ${
                            tasksOnCard.length > 0
                              ? 'border-emerald-500/35 bg-emerald-500/5'
                              : 'border-slate-200 dark:border-slate-800 bg-white/60 dark:bg-slate-900/50'
                          }`}
                        >
                          <div className="flex items-center justify-between gap-1.5">
                            <div className="flex items-center gap-1.5 min-w-0">
                              <span className="font-mono font-bold text-emerald-400 shrink-0">GPU #{gpuIdxStr}</span>
                              <span
                                className={`px-1.5 py-0.5 rounded-full text-[10px] font-medium shrink-0 ${
                                  tasksOnCard.length > 0
                                    ? 'bg-emerald-500/15 text-emerald-400'
                                    : 'bg-slate-700/40 text-slate-400'
                                }`}
                                title={tasksOnCard.map((t) => t.id).join(', ')}
                              >
                                {tasksOnCard.length > 0 ? `运行中 (${tasksOnCard.length})` : '空闲'}
                              </span>
                            </div>
                            <button
                              type="button"
                              onClick={() => openCreateModal(null, gpuIdxStr, true)}
                              className="px-1.5 py-0.5 rounded border border-emerald-500/35 text-emerald-400 hover:bg-emerald-500/15 text-[10px] font-medium shrink-0 cursor-pointer"
                              title={`使用 GPU #${gpuIdxStr} 创建新任务`}
                            >
                              用此卡创建
                            </button>
                          </div>
                          <div className="flex items-center justify-between gap-2 text-[10px] font-mono">
                            <span className="min-w-0 flex-1 truncate text-slate-400" title={g.name}>
                              {g.name}
                            </span>
                            <span className="shrink-0 inline-flex items-center gap-1.5 tabular-nums">
                              <span
                                className={`inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-slate-200/70 dark:bg-slate-800/80 ${
                                  g.temp_c >= 80 ? 'text-rose-400 font-semibold' : 'text-amber-500 dark:text-amber-300'
                                }`}
                                title="GPU 温度"
                              >
                                <Thermometer className="w-2.5 h-2.5" />
                                {Math.round(g.temp_c)}°C
                              </span>
                              <span
                                className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-slate-200/70 dark:bg-slate-800/80 text-sky-500 dark:text-sky-300"
                                title="GPU 功耗"
                              >
                                <Zap className="w-2.5 h-2.5" />
                                {Math.round(g.power_w)}W
                              </span>
                            </span>
                          </div>
                          <div className="grid grid-cols-2 gap-2">
                            <div className="space-y-0.5">
                              <div className="flex items-center justify-between text-[10px] font-mono">
                                <span className="inline-flex items-center gap-1 text-slate-500">
                                  <Gauge className="w-3 h-3 shrink-0 text-emerald-500/80 dark:text-emerald-400/80" />
                                  <span>负载</span>
                                </span>
                                <span className="text-emerald-400">{cardUtilPct}%</span>
                              </div>
                              <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                                <div className="h-full rounded-full bg-emerald-500" style={{ width: `${cardUtilPct}%` }} />
                              </div>
                            </div>
                            <div className="space-y-0.5">
                              <div className="flex items-center justify-between text-[10px] font-mono">
                                <span className="inline-flex items-center gap-1 text-slate-500">
                                  <MemoryStick className="w-3 h-3 shrink-0 text-indigo-500/80 dark:text-indigo-400/80" />
                                  <span>显存</span>
                                </span>
                                <span className="text-indigo-400">
                                  {cardMemUsed.toFixed(1)}/{Math.round(cardMemTotal)}G
                                </span>
                              </div>
                              <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                                <div className="h-full rounded-full bg-indigo-500" style={{ width: `${cardMemPct}%` }} />
                              </div>
                            </div>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>

            {overview?.deploy &&
              (overview.deploy.stage === 'deploying' ||
                overview.deploy.stage === 'queued' ||
                overview.deploy.stage === 'failed' ||
                overview.deploy.needs_confirm) &&
              (() => {
                const deploy = overview.deploy;
                const deployStages = deploy.stages || [];
                const deployDoneCount = deployStages.filter(
                  (s) => s.status === 'done' || s.status === 'skipped'
                ).length;
                const deployActiveIdx = deployStages.findIndex((s) => s.status === 'active');
                const deployFailedIdx = deployStages.findIndex((s) => s.status === 'failed');
                const deployStepIndex =
                  deployActiveIdx >= 0
                    ? deployActiveIdx + 1
                    : deployFailedIdx >= 0
                    ? deployFailedIdx + 1
                    : deployDoneCount;
                const deployStepRatio =
                  deployStages.length > 0 ? `${deployStepIndex}/${deployStages.length}` : null;

                return (
                  <div
                    className={`rounded-xl border px-2.5 py-2 space-y-1.5 ${
                      deploy.stage === 'failed'
                        ? 'border-rose-500/35 bg-rose-500/10'
                        : 'border-amber-500/25 bg-amber-500/5'
                    }`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 text-[11px]">
                      <div className="flex items-center gap-2 min-w-0 flex-1">
                        {deploy.stage === 'failed' ? (
                          <AlertTriangle className="w-3.5 h-3.5 text-rose-400 shrink-0" />
                        ) : (
                          <Loader2 className="w-3.5 h-3.5 text-amber-400 animate-spin shrink-0" />
                        )}
                        <span
                          className={`shrink-0 font-medium ${
                            deploy.stage === 'failed' ? 'text-rose-300' : 'text-amber-300'
                          }`}
                        >
                          {deploy.stage === 'failed' ? '部署失败' : '正在部署'}
                        </span>
                        {deployStepRatio && (
                          <span
                            className={`shrink-0 font-mono text-[10px] font-semibold px-1.5 py-0.5 rounded ${
                              deploy.stage === 'failed'
                                ? 'bg-rose-500/20 text-rose-300'
                                : 'bg-amber-500/15 text-amber-300'
                            }`}
                          >
                            {deployStepRatio}
                          </span>
                        )}
                        {(deploy.stage === 'deploying' || deploy.stage === 'queued') && deploy.progress_text && (
                          <span className="text-[11px] text-slate-500 dark:text-slate-400 font-mono truncate min-w-0">
                            {deploy.progress_text}
                          </span>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                        {(deploy.stage === 'deploying' || deploy.stage === 'queued') && (
                          <>
                            <span className="font-mono font-semibold text-amber-400">
                              {(deploy.progress || 0) > 0
                                ? `${Math.round(deploy.progress)}%`
                                : deploy.stage === 'queued'
                                ? '下发中'
                                : '进行中'}
                            </span>
                            <button
                              type="button"
                              onClick={() => openTaskLogs('deploy')}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-300 cursor-pointer"
                            >
                              <FileText className="w-3 h-3" /> 日志
                            </button>
                            <button
                              type="button"
                              disabled={cancellingDeploy}
                              onClick={() => void handleCancelDeploy(session)}
                              title="终止卡住或进行中的部署，恢复节点可操作状态"
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-rose-500/40 bg-rose-500/15 hover:bg-rose-500/25 text-rose-300 font-medium cursor-pointer disabled:opacity-50"
                            >
                              {cancellingDeploy ? (
                                <Loader2 className="w-3 h-3 animate-spin" />
                              ) : (
                                <Square className="w-3 h-3" />
                              )}
                              停止部署
                            </button>
                          </>
                        )}
                        {deploy.stage === 'failed' && (
                          <>
                            <select
                              aria-label="模型权重下载方式"
                              value={weightDownloadMethod}
                              disabled={deploying}
                              onChange={(e) =>
                                setWeightDownloadMethod(
                                  e.target.value as 'auto' | 'chunked' | 'aria2c' | 'hf_cli' | 'official'
                                )
                              }
                              className="px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 text-[11px] text-slate-700 dark:text-slate-200 cursor-pointer disabled:opacity-50"
                              title="切换模型权重预下载引擎（若官方单连接被限速或卡住，推荐使用自动加速或并发分段引擎）"
                            >
                              <option value="auto">自动加速 (并发分段)</option>
                              <option value="chunked">并发分段 (防限速)</option>
                              <option value="aria2c">aria2c 多线程</option>
                              <option value="hf_cli">hf-cli (HuggingFace)</option>
                              <option value="official">官方 Jasna 原生</option>
                            </select>
                            {deploy.failed_stage === 'weights' ? (
                              <button
                                type="button"
                                disabled={deploying}
                                onClick={() => void handleDeploy({ stage: 'weights' })}
                                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                              >
                                <RotateCcw className="w-3 h-3" /> 仅重试权重下载
                              </button>
                            ) : (
                              <>
                                <button
                                  type="button"
                                  disabled={deploying}
                                  onClick={() => void handleDeploy({ stage: 'resume' })}
                                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                                >
                                  <RotateCcw className="w-3 h-3" /> 从失败阶段继续
                                </button>
                                {deploy.failed_stage && (
                                  <button
                                    type="button"
                                    disabled={deploying}
                                    onClick={() =>
                                      void handleDeploy({
                                        stage: deploy.failed_stage as
                                          | 'runtime'
                                          | 'rclone'
                                          | 'weights',
                                      })
                                    }
                                    className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-amber-500/40 bg-amber-500/15 hover:bg-amber-500/25 text-amber-300 font-medium cursor-pointer disabled:opacity-50"
                                  >
                                    仅重试当前阶段
                                  </button>
                                )}
                              </>
                            )}
                            <button
                              type="button"
                              onClick={() => openTaskLogs('deploy')}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-300 cursor-pointer"
                            >
                              <FileText className="w-3 h-3" /> 日志
                            </button>
                          </>
                        )}
                      </div>
                    </div>

                    {(deploy.stage === 'deploying' || deploy.stage === 'queued') && (
                      <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                        {(deploy.progress || 0) <= 0 ? (
                          <div className="h-full w-1/3 rounded-full bg-amber-500" />
                        ) : (
                          <div
                            className="h-full rounded-full bg-amber-500 transition-all duration-500"
                            style={{ width: `${Math.min(100, Math.round(deploy.progress))}%` }}
                          />
                        )}
                      </div>
                    )}

                    {deploy.stage === 'failed' && deploy.error && (
                      <div className="text-[11px] text-rose-300/90 font-mono break-all">
                        {deploy.error}
                      </div>
                    )}

                    {deploy.needs_confirm && (
                      <div className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-2 flex items-center justify-between gap-2 text-xs">
                        <span className="text-amber-300 truncate">{deploy.confirm_prompt}</span>
                        <button
                          type="button"
                          onClick={() => void handleConfirmPrompt('deploy', 'y')}
                          className="px-2.5 py-1 rounded-lg bg-amber-500 text-slate-950 font-semibold shrink-0 cursor-pointer"
                        >
                          发送 y 确认
                        </button>
                      </div>
                    )}
                  </div>
                );
              })()}
          </div>

          {!initialProbing && !jasnaReady && !isDeployActive && (
            <div className="rounded-2xl border border-amber-500/35 bg-amber-500/10 p-4 space-y-3">
              <div className="space-y-1 min-w-0">
                <div className="text-sm font-semibold text-amber-600 dark:text-amber-300 flex items-center gap-2">
                  <Rocket className="w-4 h-4 shrink-0" /> 前置步骤：部署 Jasna LTX 环境
                </div>
                <div className="text-xs text-slate-600 dark:text-slate-300">
                  ① 算力节点已连接 ✓ → ② 环境预检（可选） → ③ 一键部署 Jasna LTX → ④ 在线激活后将自动启动已排队任务（可提前「新建任务」或「批量下载」）。
                </div>
              </div>
              <div className="flex flex-wrap items-center justify-end gap-2">
                <button
                  type="button"
                  onClick={() => setPreflightOpen(true)}
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-sky-500/40 bg-sky-500/10 text-sky-400 hover:bg-sky-500/20 cursor-pointer"
                >
                  <ShieldCheck className="w-3.5 h-3.5" /> 环境预检
                </button>
                <button
                  type="button"
                  onClick={() => void handleDeploy(false)}
                  disabled={deploying || loadingOverview}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-bold bg-amber-500 hover:bg-amber-400 text-slate-950 disabled:opacity-50 cursor-pointer"
                >
                  {deploying ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Rocket className="w-3.5 h-3.5" />}
                  一键部署 Jasna LTX
                </button>
              </div>
            </div>
          )}

          {/* 2. Running Tasks & Draggable Waiting Queue (Compact Cards -> Click for Detail Modal) */}
          <div className="space-y-4">
            {/* Running Tasks (NOT draggable / NOT reorderable) */}
            {activeTasks.length > 0 && (
              <div className="space-y-2.5">
                <div className="flex items-center justify-between gap-2">
                  <h3 className="text-sm font-semibold flex items-center gap-2">
                    <Activity className="w-4 h-4 text-emerald-400" />
                    运行中任务 ({activeTasks.length})
                  </h3>
                  <span className="text-[11px] text-slate-500">点击卡片查看完整阶段、子任务明细与日志</span>
                </div>

                <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
                  {activeTasks.map((t) => {
                    const fullSm = getTaskStageMeta(t);
                    const sm = getTaskStageMeta(t, true);
                    const pctNum = Math.max(0, Math.min(100, t.progress || 0));
                    const isBatchOrDir =
                      t.input_source === 'batch' || t.input_source === 'dir' || (t.total_items ?? 0) > 1;
                    const linkedMt = findLinkedManagedTask(t);
                    const compactModel = formatCompactModelLabel(t.model, t.model_label);
                    const primaryTitle = linkedMt?.title || compactModel;
                    const targetSummary = summarizeTaskTarget(t);
                    const showTargetSummary =
                      Boolean(targetSummary) &&
                      targetSummary.trim().toLowerCase() !== primaryTitle.trim().toLowerCase();
                    const activeStepDetail =
                      (t.stages || []).find((s) => s.status === 'active')?.detail || t.progress_text;
                    const etaInfo = parseTaskRemainingTime(activeStepDetail, {
                      stage: t.stage,
                      model: t.model,
                    });
                    const progressMetrics = parseTaskProgressMetrics(activeStepDetail || t.progress_text);
                    const fallbackProgressLine = stripStagePrefix(t.progress_text, fullSm.label);
                    return (
                      <div
                        key={t.id}
                        role="button"
                        tabIndex={0}
                        onClick={() => setDetailTaskId(t.id)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            setDetailTaskId(t.id);
                          }
                        }}
                        className="rounded-2xl border border-emerald-500/30 bg-white dark:bg-slate-900/75 hover:border-emerald-400/60 p-3.5 space-y-2.5 shadow-sm cursor-pointer transition-colors text-left"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5 min-w-0">
                            <span className="font-mono text-[11px] font-semibold text-slate-400 truncate">
                              {linkedMt ? linkedMt.id : t.id}
                            </span>
                            {supportsMultiGPU && (t.gpu_index || hasMultiGPU) && (
                              <span className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-violet-500/15 text-violet-400 border border-violet-500/30 text-[10px] leading-none font-mono whitespace-nowrap shrink-0">
                                {t.gpu_index ? `GPU #${t.gpu_index}` : 'GPU 自动'}
                              </span>
                            )}
                            {isBatchOrDir && (
                              <span className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-sky-500/15 text-sky-400 border border-sky-500/30 text-[10px] leading-none font-mono whitespace-nowrap shrink-0">
                                {t.completed_items ?? 0}/{t.total_items || t.items?.length || 0}
                              </span>
                            )}
                          </div>
                          <span
                            title={fullSm.label}
                            className={`inline-flex items-center justify-center h-5 px-2 rounded-full border text-[10px] leading-none font-medium whitespace-nowrap shrink-0 ${sm.cls}`}
                          >
                            {sm.label}
                          </span>
                        </div>

                        <div className="space-y-1">
                          <div className="text-sm font-bold leading-5 truncate" title={primaryTitle}>
                            {primaryTitle}
                          </div>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="inline-flex items-center justify-center h-[22px] px-1.5 rounded border border-slate-300 dark:border-slate-700 bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300 text-[10px] leading-normal whitespace-nowrap">
                              {formatInputSourceLabel(linkedMt?.input_source || t.input_source)}
                            </span>
                            {compactModel && compactModel !== primaryTitle && (
                              <span className="inline-flex items-center justify-center h-[22px] px-1.5 rounded border border-indigo-500/30 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300 text-[10px] leading-normal whitespace-nowrap">
                                {compactModel}
                              </span>
                            )}
                          </div>
                          {showTargetSummary && (
                            <div
                              className="text-[11px] font-mono text-slate-400 truncate"
                              title={targetSummary}
                            >
                              {targetSummary}
                            </div>
                          )}
                        </div>

                        <TaskStageStepper task={t} compact />

                        <div className="space-y-1">
                          <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                            {pctNum <= 0 ? (
                              <div className={`h-full w-1/3 rounded-full ${getProgressBarColor(t.stage)}`} />
                            ) : (
                              <div
                                className={`h-full rounded-full transition-all duration-500 ${getProgressBarColor(t.stage)}`}
                                style={{ width: `${Math.max(2, pctNum)}%` }}
                              />
                            )}
                          </div>
                          {progressMetrics && progressMetrics.isTqdmStyle ? (
                            <TaskProgressMetricsLine
                              metrics={progressMetrics}
                              etaInfo={etaInfo}
                              colabRemainingSec={
                                isColabNode && runtimeStats ? runtimeStats.remainingMs / 1000 : undefined
                              }
                              colabRemainingText={isColabNode ? runtimeStats?.remainingText : undefined}
                              rawTitle={t.progress_text || undefined}
                              className="text-[11px] text-slate-500"
                            />
                          ) : (
                            <div
                              className="text-[11px] font-mono text-slate-500 truncate"
                              title={t.progress_text || undefined}
                            >
                              {fallbackProgressLine || '执行中...'}
                            </div>
                          )}
                        </div>

                        <div className="flex items-center justify-between gap-2 pt-1.5 border-t border-slate-200/70 dark:border-slate-800/80 text-[11px]">
                          <div className="flex items-center gap-2.5 min-w-0">
                            <span className="inline-flex items-center gap-1 font-mono text-slate-400 whitespace-nowrap shrink-0">
                              <Clock className="w-3 h-3 shrink-0" />
                              {formatTaskDuration(t.duration_sec)}
                            </span>
                            {isColabNode && runtimeStats && (
                              <span
                                title={`剩余 ${runtimeStats.remainingText} · 预计 ${runtimeStats.expiresAtText} 回收（上限 ${formatRuntimeHours(runtimeStats.maxRuntimeHours)}h）`}
                                className={`inline-flex items-center gap-1 font-mono tabular-nums whitespace-nowrap shrink-0 ${
                                  runtimeStats.inFinalCountdown || runtimeStats.level === 'critical'
                                    ? 'text-rose-400'
                                    : runtimeStats.level === 'warning'
                                    ? 'text-amber-400'
                                    : 'text-slate-400'
                                }`}
                              >
                                <Trash2 className="w-3 h-3 shrink-0" />
                                <span>{runtimeStats.remainingCompactText}</span>
                              </span>
                            )}
                          </div>
                          <div className="flex items-center gap-1.5 shrink-0" onClick={(e) => e.stopPropagation()}>
                            {t.needs_confirm && (
                              <CardActionButton
                                tone="amber"
                                onClick={() => void handleConfirmPrompt(t.id, 'y')}
                                icon={<CheckCircle2 className="w-3 h-3 shrink-0" />}
                              >
                                确认 y
                              </CardActionButton>
                            )}
                            <CardActionButton
                              tone="sky"
                              onClick={() => openTaskLogs(t.id)}
                              icon={<FileText className="w-3 h-3 shrink-0" />}
                            >
                              日志
                            </CardActionButton>
                            <CardActionButton
                              tone="emerald"
                              title="在弹窗中打开交互终端与文件管理器"
                              onClick={() =>
                                openTerminalModal(
                                  session,
                                  t.tab_id,
                                  `Jasna-${t.id.slice(-4)}`,
                                  summarizeTaskTarget(t) || formatCompactModelLabel(t.model, t.model_label)
                                )
                              }
                              icon={<TerminalSquare className="w-3 h-3 shrink-0" />}
                            >
                              终端
                            </CardActionButton>
                            {t.tmux_alive && (
                              <CardActionButton
                                tone="rose"
                                disabled={cancellingTaskId === t.id}
                                onClick={() => handleCancelTask(t)}
                                icon={<Square className="w-2.5 h-2.5 fill-current shrink-0" />}
                              >
                                {cancellingTaskId === t.id ? '停止中' : '停止'}
                              </CardActionButton>
                            )}
                          </div>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            {/* Waiting Queue (ONLY waiting queue tasks can be dragged & reordered) */}
            {waitingTasks.length > 0 && (
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h3 className="text-sm font-semibold text-amber-400 flex items-center gap-2">
                    <ListOrdered className="w-4 h-4" />
                    等待队列 ({waitingTasks.length})
                    {reorderingQueue && <Loader2 className="w-3.5 h-3.5 animate-spin text-amber-400" />}
                  </h3>
                  <span className="text-[11px] text-slate-500">
                    {waitingTasks.length > 1
                      ? '按住拉手或卡片拖拽调整顺序，松手确认（Esc 取消）· 点击卡片查看详情'
                      : '仅等待队列支持调序（队列达到 2 个及以上任务时可拖拽排序）· 点击卡片查看详情'}
                  </span>
                </div>

                <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
                  {waitingTasks.map((wt, idx) => {
                    const isDragging = dragTaskId === wt.id;
                    const canReorder = waitingTasks.length > 1 && !reorderingQueue;
                    return (
                      <div
                        key={wt.id}
                        ref={(el) => {
                          waitingCardRefs.current[wt.id] = el;
                        }}
                        onPointerDown={(e) => startWaitingPointerDrag(e, wt.id, false)}
                        onClick={() => {
                          if (suppressCardClickRef.current) return;
                          setDetailTaskId(wt.id);
                        }}
                        className={`rounded-2xl border bg-white dark:bg-slate-900/75 p-3.5 space-y-2.5 shadow-sm transition-colors ${
                          canReorder ? 'cursor-pointer select-none' : 'cursor-pointer'
                        } ${
                          isDragging
                            ? 'border-dashed border-amber-400/80 bg-amber-500/10 opacity-45'
                            : 'border-amber-500/25 hover:border-amber-400/60'
                        }`}
                      >
                        {renderWaitingCardContent(wt, idx, false)}
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            {dragTaskId && dragPointerPos && dragBoxSize && (() => {
              const overlayIdx = waitingTasks.findIndex((t) => t.id === dragTaskId);
              const overlayTask = overlayIdx >= 0 ? waitingTasks[overlayIdx] : null;
              if (!overlayTask) return null;
              return (
                <div
                  className="fixed pointer-events-none z-50 rounded-2xl border border-amber-400 bg-white/95 dark:bg-slate-900/95 p-3.5 space-y-2.5 shadow-2xl ring-2 ring-amber-400/60 scale-[1.02]"
                  style={{
                    left: dragPointerPos.x - dragBoxSize.offsetX,
                    top: dragPointerPos.y - dragBoxSize.offsetY,
                    width: dragBoxSize.width,
                  }}
                >
                  {renderWaitingCardContent(overlayTask, overlayIdx, true)}
                </div>
              );
            })()}

            {nodePendingPoolTasks.length > 0 && (
              <div className="space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <h3 className="text-sm font-semibold flex items-center gap-2">
                    <Clock className="w-4 h-4 text-amber-400" />
                    本节点待派发队列 ({nodePendingPoolTasks.length})
                  </h3>
                  <span className="text-[11px] text-slate-500">节点就绪后自动按序派发</span>
                </div>
                <div className="grid grid-cols-1 md:grid-cols-2 gap-2.5">
                  {nodePendingPoolTasks.map((mt) => {
                    const isPaused = mt.state === 'paused';
                    return (
                      <div
                        key={mt.id}
                        role="button"
                        tabIndex={0}
                        onClick={() => setDetailManagedTaskId(mt.id)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            setDetailManagedTaskId(mt.id);
                          }
                        }}
                        className="rounded-xl border border-amber-500/25 bg-white dark:bg-slate-900/70 hover:border-amber-500/50 p-3 space-y-1.5 cursor-pointer transition-colors"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <div className="min-w-0 flex items-center gap-2">
                            <span className="text-xs font-semibold truncate">{mt.title || mt.id}</span>
                            <span
                              className={`shrink-0 text-[10px] px-1.5 py-0.5 rounded font-medium ${
                                mt.spec.mode === 'trial'
                                  ? 'bg-sky-500/15 text-sky-400'
                                  : 'bg-emerald-500/15 text-emerald-400'
                              }`}
                            >
                              {mt.spec.mode === 'trial' ? '试用测速' : '正式修复'}
                            </span>
                          </div>
                          <span
                            className={`shrink-0 text-[10px] px-1.5 py-0.5 rounded font-medium ${
                              isPaused
                                ? 'bg-slate-500/20 text-slate-400'
                                : 'bg-amber-500/15 text-amber-400'
                            }`}
                          >
                            {isPaused ? '已暂停' : '排队等待'}
                          </span>
                        </div>
                        <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] font-mono text-slate-500">
                          <span>{mt.spec.model}</span>
                          <span>·</span>
                          <span>.{mt.spec.output_format || 'mp4'}</span>
                          {mt.dispatch.target_gpu && (
                            <>
                              <span>·</span>
                              <span>GPU #{mt.dispatch.target_gpu}</span>
                            </>
                          )}
                        </div>
                        {mt.wait_reason && (
                          <div className="text-[11px] text-amber-500 dark:text-amber-300 truncate" title={mt.wait_reason}>
                            {mt.wait_reason}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            )}

            {activeTasks.length === 0 && waitingTasks.length === 0 && nodePendingPoolTasks.length === 0 && (
              <div className="rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 bg-white/50 dark:bg-slate-900/40 p-6 flex flex-col sm:flex-row items-center justify-between gap-3">
                <div className="space-y-0.5 text-center sm:text-left">
                  <div className="text-sm font-semibold">当前暂无运行中或排队中的推理任务</div>
                  <div className="text-xs text-slate-500">
                    点击右上角「新建任务」（支持选择已保存的参数预设）快捷发布视频修复任务
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => openCreateModal(null, '', true)}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-xs font-bold shrink-0 cursor-pointer"
                >
                  <Plus className="w-4 h-4" /> 新建任务
                </button>
              </div>
            )}
          </div>

          {/* 4. Task History & Independent Download Batches */}
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-4 space-y-3 shadow-sm">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2.5">
                <h3 className="text-sm font-semibold">历史推理与下载记录 ({unifiedHistory.length})</h3>
                <div className="inline-flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-950/70 p-0.5 text-[11px] border border-slate-200 dark:border-slate-800">
                  {(
                    [
                      { key: 'all', label: `全部 (${unifiedHistory.length})` },
                      { key: 'inference', label: `历史推理 (${finishedInferenceTasks.length})` },
                      { key: 'download', label: `下载任务 (${downloadBatches.length})` },
                    ] as const
                  ).map((tab) => (
                    <button
                      key={tab.key}
                      type="button"
                      onClick={() => setHistoryFilter(tab.key)}
                      className={`px-2 py-0.5 rounded-lg font-medium cursor-pointer transition-colors ${
                        historyFilter === tab.key
                          ? 'bg-emerald-500 text-slate-950 font-semibold'
                          : 'text-slate-500 hover:text-slate-800 dark:hover:text-slate-200'
                      }`}
                    >
                      {tab.label}
                    </button>
                  ))}
                </div>
              </div>
              <span className="text-[11px] text-slate-500">
                点击任意历史推理记录查看完整详情 · 支持删除单条已结束记录（不删除视频文件）
              </span>
            </div>

            {!filteredHistory.length ? (
              <div className="text-xs text-slate-500 py-5 text-center">
                {unifiedHistory.length === 0 ? '当前设备暂无历史记录' : '当前筛选分类下暂无记录'}
              </div>
            ) : (
              <div className="divide-y divide-slate-200 dark:divide-slate-800 rounded-xl border border-slate-200 dark:border-slate-800 overflow-hidden">
                {filteredHistory.map((entry) => {
                  if (entry.kind === 'inference') {
                    const t = entry.task;
                    const sm = getTaskStageMeta(t);
                    const uploadPath = (t.remote_path || '').trim();
                    const outputPath = (t.output_path || '').trim();
                    const isLocalOnly =
                      t.mode === 'run' &&
                      !uploadPath &&
                      (t.stage === 'succeeded' ||
                        !t.auto_upload ||
                        (t.upload_mode || '').toLowerCase() === 'none');
                    const targetText = uploadPath
                      ? `上传目录: ${uploadPath}`
                      : outputPath
                      ? `输出路径: ${outputPath}`
                      : isLocalOnly
                      ? '上传目录: 仅保留本地（未上传云端）'
                      : summarizeTaskTarget(t);
                    const isBatchOrDir =
                      t.input_source === 'batch' || t.input_source === 'dir' || (t.total_items ?? 0) > 1;
                    const isDeletingThis = deletingRecordKey === `inf:${t.id}`;
                    return (
                      <div
                        key={`hist-inf-${t.id}`}
                        role="button"
                        tabIndex={0}
                        onClick={() => setDetailTaskId(t.id)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter' || e.key === ' ') {
                            e.preventDefault();
                            setDetailTaskId(t.id);
                          }
                        }}
                        className="px-3 py-3 hover:bg-slate-50/70 dark:hover:bg-slate-800/35 cursor-pointer transition-colors text-xs"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="space-y-0.5 min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="px-1.5 py-0.5 rounded-md border border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 text-[10px] font-semibold">
                                推理
                              </span>
                              <span
                                className={`px-1.5 py-0.5 rounded-md border text-[10px] font-medium ${
                                  t.mode === 'trial'
                                    ? 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400'
                                    : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                                }`}
                              >
                                {t.mode === 'trial' ? '试用测速' : '正式修复'}
                              </span>
                              <span className="font-mono font-semibold text-slate-900 dark:text-slate-100">{t.id}</span>
                              {supportsMultiGPU && t.gpu_index && (
                                <span className="px-1.5 py-0.5 rounded bg-violet-500/15 text-violet-600 dark:text-violet-400 border border-violet-500/30 text-[10px] font-mono">
                                  GPU #{t.gpu_index}
                                </span>
                              )}
                              <span className={`px-2 py-0.5 rounded-full border text-[10px] ${sm.cls}`}>
                                {sm.label}
                              </span>
                              <span className="font-medium text-slate-700 dark:text-slate-200 truncate">
                                {formatCompactModelLabel(t.model, t.model_label)}
                              </span>
                              {isBatchOrDir && (
                                <span className="font-mono text-slate-400">
                                  {t.completed_items ?? 0}/{t.total_items || t.items?.length || 0}
                                </span>
                              )}
                              {isLocalOnly && (
                                <span className="px-1.5 py-0.5 rounded border border-rose-500/35 bg-rose-500/12 text-rose-600 dark:text-rose-400 text-[10px] font-semibold">
                                  仅保留本地
                                </span>
                              )}
                              {t.local_only && (
                                <span className="px-1.5 py-0.5 rounded bg-slate-700/40 text-slate-400 text-[10px]">
                                  本地存档
                                </span>
                              )}
                              <span className="font-mono text-[11px] text-slate-500">
                                {formatTaskTime(t.finished_at || t.updated_at || t.created_at)} ·{' '}
                                {formatTaskDuration(t.duration_sec)}
                              </span>
                            </div>
                            <div className="space-y-0.5 text-[11px] font-mono min-w-0">
                              {uploadPath ? (
                                <div className="truncate" title={uploadPath}>
                                  <span className="text-slate-500 font-sans">上传目录: </span>
                                  <span className="text-indigo-500 dark:text-indigo-400">{uploadPath}</span>
                                </div>
                              ) : outputPath ? (
                                <div className="truncate text-slate-500" title={outputPath}>
                                  <span className="font-sans">输出路径: </span>
                                  {outputPath}
                                </div>
                              ) : isLocalOnly ? (
                                <div className="truncate" title={targetText}>
                                  <span className="text-slate-500 font-sans">上传目录: </span>
                                  <span className="text-rose-600 dark:text-rose-400 font-semibold font-sans">
                                    仅保留本地（未上传云端）
                                  </span>
                                </div>
                              ) : (
                                <div className="truncate text-slate-500" title={targetText}>
                                  {targetText}
                                </div>
                              )}
                            </div>
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5 shrink-0" onClick={(e) => e.stopPropagation()}>
                            {!t.local_only && (
                              <CardActionButton
                                tone="sky"
                                onClick={() => openTaskLogs(t.id)}
                                icon={<FileText className="w-3 h-3 shrink-0" />}
                              >
                                日志
                              </CardActionButton>
                            )}
                            {!t.local_only &&
                              !t.tmux_alive &&
                              (t.resumable || t.stage === 'failed' || t.stage === 'cancelled') && (
                                <CardActionButton
                                  tone="amber"
                                  disabled={resumingTaskId === t.id}
                                  onClick={() => void handleResumeTask(t)}
                                  icon={<RotateCcw className="w-3 h-3 shrink-0" />}
                                >
                                  续传
                                </CardActionButton>
                              )}
                            {!t.local_only && !t.tmux_alive && t.output_path && t.mode === 'run' && (
                              <CardActionButton
                                tone="indigo"
                                onClick={() => void handleRetryUpload(t.id)}
                                icon={<CloudUpload className="w-3 h-3 shrink-0" />}
                              >
                                传GD
                              </CardActionButton>
                            )}
                            <CardActionButton
                              tone="rose"
                              disabled={isDeletingThis}
                              onClick={() => void handleConfirmDeleteRecord({ kind: 'inference', task: t })}
                              title="删除该条推理记录（不删除输出视频文件）"
                              icon={
                                isDeletingThis ? (
                                  <Loader2 className="w-3 h-3 animate-spin shrink-0" />
                                ) : (
                                  <Trash2 className="w-3 h-3 shrink-0" />
                                )
                              }
                            >
                              删除
                            </CardActionButton>
                          </div>
                        </div>
                      </div>
                    );
                  }

                  const b = entry.batch;
                  const isRunning = b.stage === 'queued' || b.stage === 'downloading';
                  const expanded = expandedDownloads[b.id] ?? isRunning;
                  const isDeletingThis = deletingRecordKey === `dl:${b.id}`;
                  return (
                    <DownloadBatchRow
                      key={`dl-${b.id}`}
                      variant="list"
                      batch={b}
                      session={session}
                      expanded={expanded}
                      deleting={isDeletingThis || cancellingDownloadId === b.id}
                      onToggleExpand={() =>
                        setExpandedDownloads((prev) => ({ ...prev, [b.id]: !expanded }))
                      }
                      onOpenLogs={() => openDownloadLogs(b.id)}
                      onOpenTerminal={(sess, tabId, title) =>
                        openTerminalModal(sess, tabId, title, '批量下载后台会话')
                      }
                      onRetryFailed={(batch) => void handleRetryFailedDownload(batch)}
                      onCancel={(batch) => void handleConfirmCancelDownload(batch)}
                      onDelete={(batch) =>
                        void handleConfirmDeleteRecord({ kind: 'download', batch })
                      }
                    />
                  );
                })}
              </div>
            )}
          </div>

          {/* 5. Collapsible Background tmux Sessions Overview */}
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 overflow-hidden shadow-sm">
            <div className="px-4 py-3 flex flex-wrap items-center justify-between gap-2 hover:bg-slate-50 dark:hover:bg-slate-800/40 transition-colors">
              <button
                type="button"
                onClick={() => setTmuxExpanded((v) => !v)}
                className="flex flex-wrap items-center gap-2 text-left flex-1 min-w-0 cursor-pointer"
              >
                <span className="text-sm font-semibold">
                  设备并行后台会话 (tmux / {overview?.tmux_sessions?.length || 0})
                </span>
                <span className="text-[11px] px-2 py-0.5 rounded-full bg-slate-800 text-slate-300">
                  {selectedSessInfo?.provider === 'local'
                    ? '本机直连'
                    : selectedSessInfo?.provider === 'ssh'
                    ? 'SSH 直连（并发不受限）'
                    : overview?.ssh_tunnel_active
                    ? `单 SSH 管道 (${overview.ssh_channels} 通道)`
                    : 'Jupyter 通道'}
                </span>
              </button>

              <div className="flex items-center gap-2 shrink-0">
                <button
                  type="button"
                  disabled={!session || !sessionExists}
                  onClick={() => {
                    setTmuxExpanded(true);
                    openTerminalModal(
                      session,
                      nextInteractiveTabId,
                      nextInteractiveTabId,
                      selectedSessInfo?.hardware || undefined
                    );
                  }}
                  title="在该设备上新建交互式终端会话（同时打开文件管理器）"
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-[11px] font-semibold bg-emerald-500/15 text-emerald-500 dark:text-emerald-400 border border-emerald-500/30 hover:bg-emerald-500/25 disabled:opacity-40 cursor-pointer"
                >
                  <Plus className="w-3 h-3" /> 新建终端
                </button>
                <button
                  type="button"
                  onClick={() => setTmuxExpanded((v) => !v)}
                  aria-label={tmuxExpanded ? '收起后台会话列表' : '展开后台会话列表'}
                  className="p-1 rounded-lg text-slate-400 hover:text-slate-200 hover:bg-slate-200/50 dark:hover:bg-slate-800 cursor-pointer"
                >
                  {tmuxExpanded ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
                </button>
              </div>
            </div>

            {tmuxExpanded && (
              <div className="px-4 pb-4 pt-1 border-t border-slate-200 dark:border-slate-800">
                {!overview?.tmux_sessions?.length ? (
                  <div className="text-xs text-slate-500 py-4 text-center">
                    当前设备没有运行中的 cw_* 持久化 tmux 会话，可点击右上角「新建终端」开启
                  </div>
                ) : (
                  <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-2.5 pt-2">
                    {overview.tmux_sessions.map((ts) => {
                      const matchedTask = ts.is_jasna ? taskByTabId.get(ts.tab_id) : undefined;
                      const matchedDownload = !ts.is_jasna ? downloadByTabId.get(ts.tab_id) : undefined;
                      const matchedFullStage = matchedTask ? getTaskStageMeta(matchedTask) : null;
                      const matchedStage = matchedTask ? getTaskStageMeta(matchedTask, true) : null;
                      const dlStage = matchedDownload
                        ? DOWNLOAD_BATCH_STAGE_META[matchedDownload.stage] || DOWNLOAD_BATCH_STAGE_META.queued
                        : null;
                      return (
                        <div
                          key={ts.name}
                          className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 px-3 py-2.5 space-y-1.5 text-xs"
                        >
                          <div className="flex items-center justify-between gap-2">
                            <div className="min-w-0 flex items-center gap-1.5">
                              <span className="font-mono font-semibold truncate">{ts.tab_id}</span>
                              {matchedTask && matchedStage && (
                                <span
                                  title={matchedFullStage?.label}
                                  className={`text-[10px] px-1.5 py-0.5 rounded-full border whitespace-nowrap shrink-0 ${matchedStage.cls}`}
                                >
                                  {matchedStage.label} {formatPctValue(matchedTask.progress)}
                                </span>
                              )}
                              {matchedDownload && dlStage && (
                                <span className={`text-[10px] px-1.5 py-0.5 rounded-full border shrink-0 ${dlStage.cls}`}>
                                  批量下载 {formatPctValue(matchedDownload.progress)}
                                </span>
                              )}
                            </div>
                            <div className="flex items-center gap-1.5 shrink-0">
                              {matchedTask && (
                                <button
                                  type="button"
                                  onClick={() => setDetailTaskId(matchedTask.id)}
                                  className="inline-flex items-center h-[22px] text-[11px] leading-none px-2 rounded bg-sky-500/15 text-sky-400 hover:bg-sky-500/25 cursor-pointer font-medium"
                                >
                                  详情
                                </button>
                              )}
                              <button
                                type="button"
                                title="在弹窗中打开交互终端与文件管理器"
                                onClick={() =>
                                  openTerminalModal(
                                    session,
                                    ts.tab_id,
                                    matchedTask
                                      ? `Jasna-${ts.tab_id.slice(-4)}`
                                      : matchedDownload
                                      ? `下载-${matchedDownload.id.slice(-4)}`
                                      : ts.tab_id,
                                    matchedTask
                                      ? summarizeTaskTarget(matchedTask) || formatCompactModelLabel(matchedTask.model, matchedTask.model_label)
                                      : matchedDownload
                                      ? '批量下载后台会话'
                                      : undefined
                                  )
                                }
                                className="inline-flex items-center gap-1 h-[22px] text-[11px] leading-none px-2 rounded bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 cursor-pointer font-medium"
                              >
                                <TerminalSquare className="w-3 h-3" />
                                终端
                              </button>
                              <button
                                type="button"
                                disabled={
                                  killingTmuxTabId === ts.tab_id ||
                                  (matchedTask ? cancellingTaskId === matchedTask.id : false) ||
                                  (matchedDownload ? cancellingDownloadId === matchedDownload.id : false)
                                }
                                title={
                                  matchedTask
                                    ? '停止该 Jasna 任务并关闭会话（需二次确认）'
                                    : matchedDownload
                                    ? '取消该下载任务并关闭会话（需二次确认）'
                                    : '关闭并结束该远端终端会话（需二次确认）'
                                }
                                aria-label={
                                  matchedTask
                                    ? '停止该 Jasna 任务并关闭会话'
                                    : matchedDownload
                                    ? '取消该下载任务并关闭会话'
                                    : '关闭并结束该远端终端会话'
                                }
                                onClick={() => void handleCloseTmuxSession(ts, matchedTask, matchedDownload)}
                                className="inline-flex items-center justify-center w-[22px] h-[22px] rounded bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
                              >
                                {killingTmuxTabId === ts.tab_id ? (
                                  <Loader2 className="w-3 h-3 animate-spin" />
                                ) : (
                                  <X className="w-3 h-3" />
                                )}
                              </button>
                            </div>
                          </div>
                          {!matchedTask && !matchedDownload && ts.last_lines && (
                            <pre className="text-[11px] font-mono text-slate-400 bg-slate-900/70 rounded-lg px-2 py-1.5 whitespace-pre-wrap break-words max-h-12 overflow-hidden">
                              {ts.last_lines}
                            </pre>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            )}
          </div>
        </>
      )}

      {/* Task Detail Modal (opened on clicking any running/waiting/history inference card) */}
      <JasnaTaskDetailModal
        task={detailTask ?? liveNodeTaskForManagedDetail}
        managedTask={detailManagedTask ?? linkedManagedTaskForDetail}
        nodeCandidates={effectiveTaskPool?.nodes || []}
        session={session}
        gpus={nodeGPUs}
        supportsMultiGPU={supportsMultiGPU}
        concurrencyFull={concurrencyFull}
        activeTaskCount={activeTaskCount}
        maxConcurrent={maxConcurrent}
        hasRunningTasks={hasRunningTasks}
        startingTaskId={startingTaskId}
        cancellingTaskId={cancellingTaskId || busyPoolTaskId}
        resumingTaskId={resumingTaskId || busyPoolTaskId}
        deletingTaskId={
          deletingRecordKey.startsWith('inf:')
            ? deletingRecordKey.slice(4)
            : busyPoolTaskId
        }
        onClose={() => {
          setDetailTaskId('');
          setDetailManagedTaskId('');
        }}
        onOpenTerminal={(sess, tabId, title) => {
          setDetailTaskId('');
          setDetailManagedTaskId('');
          openTerminalModal(sess, tabId || 'term-1', title);
        }}
        onOpenLogs={(taskId) => openTaskLogs(taskId)}
        onConfirmPrompt={(taskId, ans) => void handleConfirmPrompt(taskId, ans)}
        onStartTask={(t) => void handleStartTask(t)}
        onCancelTask={(t) => void handleCancelTask(t)}
        onResumeTask={(t) => void handleResumeTask(t)}
        onRetryUpload={(taskId) => void handleRetryUpload(taskId)}
        onDeleteTask={(t) => void handleConfirmDeleteRecord({ kind: 'inference', task: t })}
        onRetryManaged={handleRetryManagedTask}
        onCancelManaged={handleCancelManagedTask}
        onDeleteManaged={handleDeleteManagedTask}
        onCloneManaged={(mt) => {
          setDetailTaskId('');
          setDetailManagedTaskId('');
          openCloneManagedModal(mt);
        }}
        onEditManaged={(mt) => {
          setDetailTaskId('');
          setDetailManagedTaskId('');
          openEditManagedModal(mt);
        }}
        onRetryUploadManaged={handleRetryUploadManagedTask}
        onConfirmManaged={handleConfirmManagedTask}
        onOpenManagedLogs={(id) => openManagedLogs(id)}
      />

      {/* Create Task + Presets Modal */}
      <JasnaCreateTaskModal
        open={createModalOpen}
        session={session}
        sessionExists={sessionExists}
        selectedNode={selectedSessInfo}
        allSessions={manageableSessions}
        nodeCandidates={effectiveTaskPool?.nodes || []}
        gpus={nodeGPUs}
        cfgMeta={cfgMeta}
        initialPresetId={createModalPresetId}
        initialGpuIndex={createModalGpuIndex}
        initialCloneTask={cloneManagedTask}
        editTask={editManagedTask}
        lockedToNode={createModalLockedToNode}
        activeTasks={activeTasks}
        onClose={() => {
          setCreateModalOpen(false);
          setCreateModalLockedToNode(false);
          setCloneManagedTask(null);
          setEditManagedTask(null);
        }}
        onPublished={(published) => {
          const wasEditing = Boolean(editManagedTask);
          setCloneManagedTask(null);
          setEditManagedTask(null);
          if (!wasEditing && published.length === 1) {
            setDetailManagedTaskId(published[0].id);
          }
          void fetchTaskPool(true);
        }}
        onConfigUpdated={(updated) => setCfgMeta(updated)}
      />

      {/* Modal Terminal Drawer for Device Background Sessions */}
      <TerminalModal
        target={terminalModalTarget}
        sessionExists={terminalModalSessionExists}
        defaultPath={terminalModalSessionInfo?.work_dir}
        onClose={() => setTerminalModalTarget(null)}
        onConnected={() => {
          if (terminalModalTarget?.session === session) {
            void fetchOverview(true, true);
          }
        }}
        onOpenInFullPage={(sess, tabId, title) => {
          setTerminalModalTarget(null);
          onOpenTerminal(sess, tabId, title);
        }}
      />

      {/* Download Logs Modal */}
      <DownloadLogsModal
        open={logsOpen && logsKind === 'download'}
        batchId={logsTargetId}
        logsData={logsData}
        loading={loadingLogs}
        tailLines={logTailLines}
        onTailLinesChange={setLogTailLines}
        onRefresh={() => void fetchLogs(logsTargetId, 'download', false)}
        onClose={() => setLogsOpen(false)}
      />

      {/* Task Logs Modal Drawer */}
      <Modal
        open={logsOpen && logsKind !== 'download'}
        onClose={() => setLogsOpen(false)}
        zIndexClass="z-[60]"
        maxWidth="6xl"
        icon={<Activity className="w-4 h-4 text-sky-500" />}
        title={`处理日志与终端实时输出 (${logsTargetId || currentLogId})`}
        subtitle={
          logsData
            ? `阶段: ${logsData.stage || '-'} / 进度: ${Math.round(logsData.progress)}% ${
                logsData.progress_text ? `/ ${logsData.progress_text}` : ''
              }`
            : undefined
        }
        bodyClassName="p-4 bg-slate-950 font-mono text-xs space-y-4 min-h-[55vh]"
        bodyRef={logsBodyRef}
        onBodyScroll={handleLogsBodyScroll}
        headerExtra={
          <div className="flex flex-wrap items-center justify-end gap-2">
            {!logsAtBottom && (
              <button
                type="button"
                onClick={scrollLogsToBottom}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-sky-500/40 bg-sky-500/15 text-sky-400 hover:bg-sky-500/25 text-[11px] font-medium cursor-pointer"
                title="跳转至最新日志（底部）"
              >
                <ChevronDown className="w-3 h-3" />
                最新
              </button>
            )}
            {logsData?.needs_confirm && (
              <button
                type="button"
                onClick={() => {
                  if (logsKind === 'managed') {
                    handleConfirmManagedTask(logsTargetId, 'y');
                  } else {
                    void handleConfirmPrompt(logsTargetId || currentLogId, 'y');
                  }
                }}
                className="px-3 py-1 rounded-lg bg-amber-500 text-slate-950 text-xs font-semibold cursor-pointer"
              >
                发送 y 确认
              </button>
            )}
            {logsKind === 'task' &&
              logsTargetId === 'deploy' &&
              (logsData?.stage === 'deploying' ||
                logsData?.stage === 'queued' ||
                isDeployActive) && (
                <button
                  type="button"
                  disabled={cancellingDeploy}
                  onClick={() => void handleCancelDeploy(session)}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-rose-500/40 bg-rose-500/15 hover:bg-rose-500/25 text-rose-300 text-xs font-medium disabled:opacity-50 cursor-pointer"
                >
                  {cancellingDeploy ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : (
                    <Square className="w-3 h-3" />
                  )}
                  停止部署
                </button>
              )}
            {logsTask &&
              !logsTask.local_only &&
              !logsTask.tmux_alive &&
              (logsTask.resumable || logsTask.stage === 'failed' || logsTask.stage === 'cancelled') && (
                <button
                  type="button"
                  disabled={resumingTaskId === logsTask.id}
                  onClick={() => void handleResumeTask(logsTask)}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/20 text-amber-600 dark:text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 text-xs font-medium cursor-pointer"
                >
                  {resumingTaskId === logsTask.id ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : (
                    <RotateCcw className="w-3 h-3" />
                  )}
                  断点续传
                </button>
              )}
            <div className="inline-flex items-center rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-100/80 dark:bg-slate-900 p-0.5 text-[11px]">
              {LOG_TAIL_OPTIONS.map((cnt) => (
                <button
                  key={cnt}
                  type="button"
                  onClick={() => setLogTailLines(cnt)}
                  className={`px-2 py-0.5 rounded-md font-medium whitespace-nowrap transition-colors cursor-pointer ${
                    logTailLines === cnt
                      ? 'bg-sky-500 text-white shadow-xs'
                      : 'text-slate-600 dark:text-slate-400 hover:text-slate-900 dark:hover:text-slate-200'
                  }`}
                >
                  {cnt === -1 ? '全部' : `${cnt}行`}
                </button>
              ))}
            </div>
            <button
              type="button"
              onClick={async () => {
                const text = logsData?.pane_text || logsData?.log_text || '';
                await navigator.clipboard.writeText(text);
                pushToast({ type: 'success', title: '已复制日志' });
              }}
              className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              title="复制日志"
            >
              <Copy className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={() => void fetchLogs(logsTargetId || currentLogId, logsKind, false)}
              className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              title="立即刷新"
            >
              <RefreshCw className={`w-4 h-4 ${loadingLogs ? 'animate-spin' : ''}`} />
            </button>
          </div>
        }
      >
        {logsData?.pane_text && (
          <div>
            <div className="text-[11px] text-emerald-400 mb-1">实时 tmux 终端屏幕快照：</div>
            <pre className="whitespace-pre-wrap break-words text-emerald-200 bg-slate-900/70 border border-slate-800 rounded-xl p-3">
              {logsData.pane_text}
            </pre>
          </div>
        )}
        <div>
          <div className="text-[11px] text-sky-400 mb-1">
            {logTailLines === -1 ? '完整日志（全部）：' : `完整日志尾部（最近 ${logTailLines} 行）：`}
          </div>
          <pre className="whitespace-pre-wrap break-words text-slate-200">
            {logsData?.log_text || (loadingLogs ? '正在读取远端日志...' : '暂无日志输出')}
          </pre>
        </div>
      </Modal>

      {/* Batch Video Downloader Modal (save-to-dir only) */}
      <Modal
        open={downloadModalOpen}
        onClose={() => setDownloadModalOpen(false)}
        maxWidth="2xl"
        title="独立批量视频下载（仅保存到指定目录）"
        subtitle="仅将直链下载保存到指定远端目录（独立 tmux 会话，不关联推理任务队列，支持断点续传）"
        icon={<Download className="w-4 h-4 text-sky-500" />}
        bodyClassName="p-4 sm:p-5"
      >
        <VideoDownloadPanel
          session={session}
          sessionExists={sessionExists}
          visible={downloadModalOpen}
          showList={false}
          frameless
          externalBatches={downloadBatches}
          defaultDir={selectedSessInfo?.download_dir || cfgMeta?.config.download_dir}
          defaultConcurrency={cfgMeta?.config.download_concurrency}
          activeBatchId={
            downloadBatches.find((b) => b.stage === 'queued' || b.stage === 'downloading')?.id
          }
          onClose={() => setDownloadModalOpen(false)}
          onSubmitted={(batch) => {
            setDownloadModalOpen(false);
            setExpandedDownloads((prev) => ({ ...prev, [batch.id]: true }));
            void fetchDownloads(true);
            void fetchOverview(true);
          }}
        />
      </Modal>

      {/* Jasna Config Modal (Single-Node 凭证与配置) */}
      {workspaceMode === 'node' && cfgModalOpen && session && sessionExists && (
        <JasnaConfigModal
          key={session}
          session={session}
          sessionExists={sessionExists}
          globalConfig={cfgMeta?.config}
          initialSessionConfig={sessionCfgMeta?.session === session ? sessionCfgMeta : null}
          supportsDriveMount={supportsDriveMount}
          env={overview?.env}
          onOpenTerminal={() => {
            setCfgModalOpen(false);
            if (session && sessionExists) {
              openTerminalModal(session, 'term-1', `终端-${session}`, '运行 rclone config');
            }
          }}
          onOverviewRefresh={() => void fetchOverview(true, true)}
          onUploadSynced={(syncedMode, ok) => {
            if (!ok) return;
            setOverview((prev) => {
              if (!prev) return prev;
              const nextEnv = { ...prev.env };
              if (syncedMode === 'rclone') {
                nextEnv.rclone_installed = true;
                nextEnv.rclone_configured = true;
              } else if (syncedMode === 'drive_mount') {
                nextEnv.drive_mounted = true;
              }
              return { ...prev, env: nextEnv };
            });
            if (syncedMode === 'rclone') {
              void fetchRcloneQuota(true);
            }
          }}
          onOpenRcloneFiles={
            onOpenRcloneFiles && session
              ? () => {
                  setCfgModalOpen(false);
                  onOpenRcloneFiles(session);
                }
              : undefined
          }
          onConfigPersisted={(updatedSessionCfg) => {
            setSessionCfgMeta(updatedSessionCfg);
            void Promise.allSettled([fetchTaskPool(true), loadConfig()]);
          }}
          onClose={() => setCfgModalOpen(false)}
          onSaved={async (updatedSessionCfg) => {
            setSessionCfgMeta(updatedSessionCfg);
            setCfgModalOpen(false);
            await Promise.allSettled([fetchOverview(true, true), fetchTaskPool(true), loadConfig()]);
          }}
        />
      )}

      {batchDeployOpen && (
        <JasnaBatchDeployModal
          nodes={effectiveTaskPool?.nodes || []}
          jasnaKeys={jasnaKeys}
          initialConfig={cfgMeta?.config}
          onClose={() => setBatchDeployOpen(false)}
          onDeployed={() => {
            void fetchTaskPool(true);
            void loadConfig();
            api.listJasnaKeys().then((snap) => onJasnaKeysChange?.(snap)).catch(() => {});
          }}
        />
      )}

      <JasnaKeyManagerModal
        open={keyManagerOpen}
        keysSnapshot={jasnaKeys || null}
        nodes={effectiveTaskPool?.nodes || []}
        onClose={() => setKeyManagerOpen(false)}
        onKeysChange={(snap) => onJasnaKeysChange?.(snap)}
        onRefreshNodes={() => {
          void fetchTaskPool(true);
          if (sessionExists) {
            void fetchOverview(true, true);
          }
        }}
      />

      {/* Node Environment Preflight Modal */}
      <Modal
        open={preflightOpen && sessionExists}
        onClose={() => setPreflightOpen(false)}
        maxWidth="5xl"
        icon={<ShieldCheck className="w-4 h-4 text-sky-500" />}
        title={
          <div className="flex items-center gap-2 min-w-0">
            <span className="truncate">节点环境预检</span>
            <span className="text-xs font-mono px-2 py-0.5 rounded-lg bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300 truncate">
              {selectedSessInfo?.name || session}
            </span>
          </div>
        }
        bodyClassName="p-4"
      >
        <PreflightPanel
          session={session}
          onDownloadWeights={() => {
            setPreflightOpen(false);
            void handleDeploy({ stage: 'weights' });
          }}
        />
      </Modal>

      {/* Node Online Activation Modal */}
      <Modal
        open={activateModalOpen && sessionExists}
        onClose={() => {
          setActivateModalOpen(false);
          setInlineLicenseCode('');
          setManualKeyName('');
        }}
        maxWidth="lg"
        icon={<KeyRound className="w-4 h-4 text-amber-500" />}
        title={
          <div className="flex items-center gap-2 min-w-0">
            <span className="truncate">Jasna 在线激活</span>
            <span className="text-xs font-mono px-2 py-0.5 rounded-lg bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300 truncate">
              {selectedSessInfo?.name || session}
            </span>
          </div>
        }
        bodyClassName="p-4"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void handleActivateNow();
          }}
          className="space-y-4 text-xs"
        >
          <div className="inline-flex rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-100 dark:bg-slate-900 p-0.5 w-full">
            <button
              type="button"
              onClick={() => setActivateMode('manager')}
              className={`flex-1 py-1.5 rounded-lg font-semibold cursor-pointer transition-colors ${
                activateMode === 'manager'
                  ? 'bg-amber-500 text-slate-950 shadow-sm'
                  : 'text-slate-600 dark:text-slate-300'
              }`}
            >
              从 Key 管理器选择
            </button>
            <button
              type="button"
              onClick={() => setActivateMode('manual')}
              className={`flex-1 py-1.5 rounded-lg font-semibold cursor-pointer transition-colors ${
                activateMode === 'manual'
                  ? 'bg-amber-500 text-slate-950 shadow-sm'
                  : 'text-slate-600 dark:text-slate-300'
              }`}
            >
              手动输入激活码
            </button>
          </div>

          {activateMode === 'manager' ? (
            <div className="space-y-2.5">
              {(jasnaKeys?.keys || []).filter((k) => k.enabled).length === 0 ? (
                <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-700 p-4 text-center text-slate-500 space-y-2">
                  <p>Key 管理器暂无已启用的 Key</p>
                  <button
                    type="button"
                    onClick={() => {
                      setActivateModalOpen(false);
                      setKeyManagerOpen(true);
                    }}
                    className="inline-flex items-center gap-1 px-3 py-1 rounded-lg bg-amber-500/15 text-amber-600 dark:text-amber-300 font-semibold cursor-pointer"
                  >
                    打开 Key 管理器添加
                  </button>
                </div>
              ) : (
                <div className="space-y-1.5 max-h-60 overflow-y-auto pr-0.5">
                  <label className="flex items-start gap-2.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-2.5 cursor-pointer hover:border-amber-500/40">
                    <input
                      type="radio"
                      name="activate_key"
                      value="auto"
                      checked={selectedActivateKeyId === 'auto'}
                      onChange={() => setSelectedActivateKeyId('auto')}
                      className="mt-0.5 accent-amber-500"
                    />
                    <div className="space-y-0.5">
                      <div className="font-semibold text-slate-800 dark:text-slate-100">
                        智能自动分配最优 Key (auto)
                      </div>
                      <div className="text-[11px] text-slate-500">
                        优先挑选已激活设备更少、当前并行名额充足的可用 Key（同 Key 可跨多台设备激活）。
                      </div>
                    </div>
                  </label>
                  {(jasnaKeys?.keys || [])
                    .filter((k) => k.enabled)
                    .map((k) => {
                      const alreadyBound = (overview?.env.activated_key_ids || []).includes(k.id);
                      const maxSlots = k.max_slots ?? 3;
                      const disabled = maxSlots <= 0;
                      return (
                        <label
                          key={k.id}
                          className={`flex items-start gap-2.5 rounded-xl border p-2.5 transition-colors ${
                            disabled
                              ? 'opacity-50 cursor-not-allowed border-slate-200 dark:border-slate-800 bg-slate-100/40 dark:bg-slate-900/30'
                              : 'cursor-pointer border-slate-200 dark:border-slate-800 bg-white/70 dark:bg-slate-900/60 hover:border-amber-500/40'
                          }`}
                        >
                          <input
                            type="radio"
                            name="activate_key"
                            value={k.id}
                            disabled={disabled}
                            checked={selectedActivateKeyId === k.id}
                            onChange={() => setSelectedActivateKeyId(k.id)}
                            className="mt-0.5 accent-amber-500"
                          />
                          <div className="flex-1 min-w-0">
                            <div className="flex items-center justify-between gap-2">
                              <span className="font-semibold truncate text-slate-800 dark:text-slate-100">
                                {k.name}
                              </span>
                              <span className="font-mono text-[10px] text-slate-500 shrink-0">
                                并行 {k.active_processes}/{maxSlots} · 已激活 {k.active_devices} 台
                              </span>
                            </div>
                            <div className="flex items-center gap-2 text-[11px] text-slate-500 font-mono">
                              <span>{k.masked_code}</span>
                              {(k.external_used_slots ?? Math.max(0, 3 - maxSlots)) > 0 && (
                                <span className="text-amber-600 dark:text-amber-400 font-sans">
                                  · 外部已占 {k.external_used_slots ?? Math.max(0, 3 - maxSlots)}
                                </span>
                              )}
                              {alreadyBound && (
                                <span className="text-emerald-600 dark:text-emerald-400 font-sans">
                                  · 本节点已绑定
                                </span>
                              )}
                              {disabled && (
                                <span className="text-rose-500 font-sans">· 本机额度为 0</span>
                              )}
                            </div>
                          </div>
                        </label>
                      );
                    })}
                </div>
              )}
            </div>
          ) : (
            <div className="space-y-3">
              <div className="space-y-1.5">
                <label className="block font-semibold text-slate-700 dark:text-slate-200">
                  Jasna 激活码
                </label>
                <input
                  type="password"
                  autoFocus
                  value={inlineLicenseCode}
                  onChange={(e) => setInlineLicenseCode(e.target.value)}
                  placeholder="输入 Jasna 激活码 (--online)"
                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                />
              </div>
              <label className="flex items-center gap-2 text-slate-700 dark:text-slate-300 cursor-pointer">
                <input
                  type="checkbox"
                  checked={saveManualToManager}
                  onChange={(e) => setSaveManualToManager(e.target.checked)}
                  className="accent-amber-500"
                />
                <span>同时保存到 Key 管理器（共享 3 并发进程名额，可跨多台设备激活）</span>
              </label>
              {saveManualToManager && (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                  <input
                    value={manualKeyName}
                    onChange={(e) => setManualKeyName(e.target.value)}
                    placeholder="Key 别名（可选，留空自动生成）"
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-1.5 text-xs"
                  />
                  <select
                    value={manualKeyMaxSlots}
                    onChange={(e) => setManualKeyMaxSlots(Number(e.target.value))}
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-1.5 text-xs font-mono"
                  >
                    <option value={3}>可用 3 次 (全新 / 外部 0 占用)</option>
                    <option value={2}>可用 2 次 (外部已用 1 次)</option>
                    <option value={1}>可用 1 次 (外部已用 2 次)</option>
                  </select>
                </div>
              )}
              <p className="text-[11px] text-slate-500 dark:text-slate-400">
                提交后将自动关闭弹窗并在后台完成激活校验，不影响继续操作。
              </p>
            </div>
          )}

          <div className="flex justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={() => {
                setActivateModalOpen(false);
                setInlineLicenseCode('');
                setManualKeyName('');
              }}
              className="px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={
                activateMode === 'manager'
                  ? (jasnaKeys?.keys || []).filter((k) => k.enabled).length === 0
                  : !inlineLicenseCode.trim()
              }
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-40"
            >
              在线激活
            </button>
          </div>
        </form>
      </Modal>
      {/* Node Disk File Manager Modal */}
      <Modal
        open={diskFileModal !== null}
        onClose={() => setDiskFileModal(null)}
        maxWidth="6xl"
        zIndexClass="z-50"
        bodyClassName="p-3 sm:p-4"
        icon={
          diskFileModal?.kind === 'rclone' ? (
            <Cloud className="w-5 h-5 text-emerald-400" />
          ) : (
            <HardDrive className="w-5 h-5 text-cyan-400" />
          )
        }
        title={
          <div className="flex items-center gap-2 min-w-0">
            <span className="truncate">
              文件管理器 · {selectedSessInfo?.name || diskFileModal?.session || session}
            </span>
          </div>
        }
        subtitle={
          diskFileModal && (
            <div className="flex flex-wrap items-center gap-1.5">
              {diskFileModal.badge && (
                <span className="px-1.5 py-0.5 rounded bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300 text-[10px] font-medium">
                  {diskFileModal.badge}
                </span>
              )}
              <code className="font-mono text-[11px] text-slate-500 dark:text-slate-400 break-all">
                {diskFileModal.title}
              </code>
            </div>
          )
        }
        headerExtra={
          diskFileModal?.kind === 'rclone' && onOpenRcloneFiles ? (
            <button
              type="button"
              onClick={() => {
                const targetSess = diskFileModal.session;
                setDiskFileModal(null);
                onOpenRcloneFiles(targetSess);
              }}
              className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs text-slate-600 dark:text-slate-300 cursor-pointer"
            >
              完整文件页
            </button>
          ) : undefined
        }
      >
        {diskFileModal &&
          (diskFileModal.kind === 'rclone' ? (
            <RcloneFilesPanel
              key={`${diskFileModal.session}:rclone:${diskFileModal.path}`}
              session={diskFileModal.session}
              sessionExists={Boolean(
                manageableSessions.some((s) => getSessionKey(s) === diskFileModal.session)
              )}
              visible
              initialPath={diskFileModal.path}
              modalZIndexClass="z-[60]"
              managedTasks={taskPool?.tasks}
              onCreateJasnaTask={
                onCreateJasnaTask
                  ? (paths) => {
                      const targetSess = diskFileModal.session;
                      setDiskFileModal(null);
                      onCreateJasnaTask({ source: 'rclone', session: targetSess, paths });
                    }
                  : undefined
              }
            />
          ) : (
            <FileManagerPanel
              key={`${diskFileModal.session}:local:${diskFileModal.path}`}
              session={diskFileModal.session}
              sessionExists={Boolean(
                manageableSessions.some((s) => getSessionKey(s) === diskFileModal.session)
              )}
              defaultPath={diskFileModal.path}
              compact
              modalZIndexClass="z-[60]"
              managedTasks={taskPool?.tasks}
              onCreateJasnaTask={
                onCreateJasnaTask
                  ? (paths) => {
                      const targetSess = diskFileModal.session;
                      setDiskFileModal(null);
                      onCreateJasnaTask({ source: 'node', session: targetSess, paths });
                    }
                  : undefined
              }
            />
          ))}
      </Modal>
    </div>
  );
};

function resolveUploadBadgeMeta(
  uploadMode: string | undefined,
  rcloneReady: boolean,
  driveMounted: boolean,
  compact = false
): { text: string; ready: boolean; tone: 'emerald' | 'amber' | 'rose' } {
  const mode = (uploadMode || '').trim().toLowerCase();
  switch (mode) {
    case 'none':
      return { text: compact ? '本地保留 (不上传)' : '仅节点本地保留', ready: true, tone: 'rose' };
    case 'local_dir':
      return { text: '本地目录归档', ready: true, tone: 'emerald' };
    case 'rclone':
      return rcloneReady
        ? { text: compact ? 'rclone 就绪' : 'rclone 已就绪', ready: true, tone: 'emerald' }
        : { text: compact ? 'rclone 未配置' : 'rclone 凭证未就绪', ready: false, tone: 'amber' };
    case 'drive_mount':
      return driveMounted
        ? { text: compact ? 'Drive 已挂载' : '/content/drive 已挂载', ready: true, tone: 'emerald' }
        : { text: compact ? 'Drive 未挂载' : 'Drive 未挂载（需先完成直连挂载）', ready: false, tone: 'amber' };
    default:
      if (rcloneReady) return { text: compact ? 'rclone 就绪' : 'rclone 已就绪', ready: true, tone: 'emerald' };
      if (driveMounted) return { text: compact ? 'Drive 已挂载' : '/content/drive 已挂载', ready: true, tone: 'emerald' };
      return { text: compact ? '上传未配置' : '上传凭证未就绪', ready: false, tone: 'amber' };
  }
}

const DRIVE_MOUNT_ROOT = '/content/drive';
const RCLONE_PATH_PRESETS = ['Jasna/output', 'Jasna', 'Video/Jasna'];
const DRIVE_MOUNT_SUBPATH_PRESETS = ['/MyDrive/Jasna/output', '/MyDrive/Jasna'];

function extractRcloneRemotes(raw: string): string[] {
  const out: string[] = [];
  const seen = new Set<string>();
  for (const line of raw.replace(/\r\n/g, '\n').split('\n')) {
    const s = line.trim();
    if (s.length < 3 || !s.startsWith('[') || !s.endsWith(']')) continue;
    const name = s.slice(1, -1).trim();
    if (!name || /[\s:/\\[\]]/.test(name) || seen.has(name)) continue;
    seen.add(name);
    out.push(name);
  }
  return out;
}

function splitRcloneDest(dest: string): { remote: string; subpath: string } {
  const trimmed = dest.trim();
  if (!trimmed) return { remote: '', subpath: '' };
  const idx = trimmed.indexOf(':');
  if (idx <= 0) return { remote: '', subpath: trimmed.replace(/^\/+/, '') };
  return {
    remote: trimmed.slice(0, idx).trim(),
    subpath: trimmed.slice(idx + 1).replace(/^\/+/, ''),
  };
}

function joinRcloneDest(remote: string, subpath: string): string {
  const cleanRemote = remote.trim().replace(/:+$/, '');
  const cleanSub = subpath.trim().replace(/^\/+/, '');
  if (!cleanRemote && !cleanSub) return '';
  if (!cleanRemote) return cleanSub;
  return `${cleanRemote}:${cleanSub}`;
}

function extractDriveMountSubpath(fullPath: string): string {
  const s = fullPath.trim();
  if (!s) return '';
  if (s === DRIVE_MOUNT_ROOT) return '';
  let rest = s;
  if (s.startsWith(`${DRIVE_MOUNT_ROOT}/`)) {
    rest = s.slice(DRIVE_MOUNT_ROOT.length);
  }
  const normalized = rest.replace(/^\/+/, '').replace(/\/+$/, '');
  return normalized ? `/${normalized}` : '';
}

function buildDriveMountFullPath(subpath: string): string {
  let s = subpath.trim();
  if (!s) return '';
  if (s === DRIVE_MOUNT_ROOT) return '';
  if (s.startsWith(`${DRIVE_MOUNT_ROOT}/`)) {
    s = s.slice(DRIVE_MOUNT_ROOT.length);
  }
  const segments = s
    .split('/')
    .map((seg) => seg.trim())
    .filter((seg) => seg !== '' && seg !== '.');
  if (segments.length === 0 || segments.some((seg) => seg === '..')) {
    return '';
  }
  return `${DRIVE_MOUNT_ROOT}/${segments.join('/')}`;
}

function joinPreviewWorkDir(workBase: string, subdir: string): string {
  const base = (workBase || '').trim().replace(/\/+$/, '');
  if (!base) return subdir;
  return base === '~' ? `~/${subdir}` : `${base}/${subdir}`;
}

function resolveGlobalPathUnderWorkDir(
  workBase: string,
  rawGlobal: string | undefined,
  fallbackSubdir: string
): string {
  const val = (rawGlobal || '').trim() || fallbackSubdir;
  if (val === '~' || val.startsWith('~/') || val.startsWith('/')) return val;
  return joinPreviewWorkDir(workBase, val);
}

interface JasnaConfigModalProps {
  session: string;
  sessionExists: boolean;
  globalConfig?: JasnaConfig | null;
  initialSessionConfig?: SessionJasnaConfigResponse | null;
  supportsDriveMount?: boolean;
  env?: JasnaOverview['env'];
  onOpenTerminal?: () => void;
  onOverviewRefresh?: () => void;
  onUploadSynced?: (uploadMode: string, ok: boolean) => void;
  onOpenRcloneFiles?: () => void;
  onConfigPersisted?: (updated: SessionJasnaConfigResponse) => void;
  onClose: () => void;
  onSaved: (updated: SessionJasnaConfigResponse) => void;
}

const JasnaConfigModal: React.FC<JasnaConfigModalProps> = ({
  session,
  sessionExists,
  globalConfig = null,
  initialSessionConfig = null,
  supportsDriveMount = true,
  env,
  onOpenTerminal,
  onOverviewRefresh,
  onUploadSynced,
  onOpenRcloneFiles,
  onConfigPersisted,
  onClose,
  onSaved,
}) => {
  const { pushToast } = useToast();
  const [globalCfg, setGlobalCfg] = useState<JasnaConfig | null>(globalConfig ?? null);
  const [nodeCfg, setNodeCfg] = useState<SessionJasnaConfigResponse | null>(initialSessionConfig);
  const [loadingNodeCfg, setLoadingNodeCfg] = useState(!initialSessionConfig);
  const [loadError, setLoadError] = useState('');

  const [workDir, setWorkDir] = useState(
    initialSessionConfig?.config.work_dir || initialSessionConfig?.effective.work_dir || ''
  );
  const [jasnaRoot, setJasnaRoot] = useState(
    initialSessionConfig?.config.jasna_root || initialSessionConfig?.effective.jasna_root || ''
  );
  const [downloadDir, setDownloadDir] = useState(
    initialSessionConfig?.config.download_dir || initialSessionConfig?.effective.download_dir || ''
  );
  const [outputDir, setOutputDir] = useState(
    initialSessionConfig?.config.output_dir || initialSessionConfig?.effective.output_dir || ''
  );
  const [workDirCustom, setWorkDirCustom] = useState(Boolean(initialSessionConfig?.config.work_dir));
  const [jasnaRootCustom, setJasnaRootCustom] = useState(Boolean(initialSessionConfig?.config.jasna_root));
  const [downloadDirCustom, setDownloadDirCustom] = useState(Boolean(initialSessionConfig?.config.download_dir));
  const [outputDirCustom, setOutputDirCustom] = useState(Boolean(initialSessionConfig?.config.output_dir));
  const [releaseVersion, setReleaseVersion] = useState(initialSessionConfig?.config.release_version || '');
  const [maxConcurrent, setMaxConcurrent] = useState<number>(initialSessionConfig?.config.max_concurrent ?? 0);
  const [gpuIndex, setGpuIndex] = useState(initialSessionConfig?.config.gpu_index || '');
  const [uploadMode, setUploadMode] = useState(initialSessionConfig?.config.upload_mode || '');
  const [localCopyDir, setLocalCopyDir] = useState(
    initialSessionConfig?.config.local_copy_dir || initialSessionConfig?.effective.local_copy_dir || ''
  );
  const [localCopyDirCustom, setLocalCopyDirCustom] = useState(
    Boolean(initialSessionConfig?.config.local_copy_dir)
  );
  const [uploadSuffixOverridden, setUploadSuffixOverridden] = useState(
    Boolean(initialSessionConfig?.config.upload_suffix_overridden)
  );
  const [uploadSuffix, setUploadSuffix] = useState(initialSessionConfig?.config.upload_suffix || '');
  const [driveDest, setDriveDest] = useState(
    initialSessionConfig?.config.drive_dest || initialSessionConfig?.effective.drive_dest || ''
  );
  const [driveDestCustom, setDriveDestCustom] = useState(Boolean(initialSessionConfig?.config.drive_dest));
  const [driveMountSubpath, setDriveMountSubpath] = useState(
    initialSessionConfig?.supports_drive_mount
      ? extractDriveMountSubpath(
          initialSessionConfig?.config.drive_mount_dir ||
            initialSessionConfig?.effective.drive_mount_dir ||
            ''
        )
      : ''
  );
  const [driveMountSubpathCustom, setDriveMountSubpathCustom] = useState(
    Boolean(initialSessionConfig?.config.drive_mount_dir)
  );
  const [driveChunkSize, setDriveChunkSize] = useState(
    initialSessionConfig?.config.drive_chunk_size || initialSessionConfig?.effective.drive_chunk_size || ''
  );
  const [driveChunkSizeCustom, setDriveChunkSizeCustom] = useState(
    Boolean(initialSessionConfig?.config.drive_chunk_size)
  );
  const [driveTransfers, setDriveTransfers] = useState<number>(initialSessionConfig?.config.drive_transfers ?? 0);

  const [rcloneConfigText, setRcloneConfigText] = useState('');
  const [rcloneConfigDirty, setRcloneConfigDirty] = useState(false);
  const [rcloneConfigLoaded, setRcloneConfigLoaded] = useState(false);
  const [rcloneConfigPath, setRcloneConfigPath] = useState('');
  const [loadingRcloneConfig, setLoadingRcloneConfig] = useState(false);
  const [rcloneConfigLoadErr, setRcloneConfigLoadErr] = useState('');
  const [clearRclone, setClearRclone] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; message: string } | null>(null);
  const [mountedInModal, setMountedInModal] = useState(false);
  const [activeWizard, setActiveWizard] = useState<'rclone' | 'drive_mount' | null>(null);
  const driveWizardOpenedUnmountedRef = useRef(false);
  const driveWizardAutoCloseTimerRef = useRef<number | null>(null);
  const [remoteManagerOpen, setRemoteManagerOpen] = useState(false);
  const [remoteManagerInitialTab, setRemoteManagerInitialTab] = useState<'list' | 'add' | 'raw'>('add');
  const openRcloneConfigUI = (preferredTab: 'list' | 'add' | 'raw' = 'add') => {
    if (sessionExists) {
      setRemoteManagerInitialTab(preferredTab);
      setRemoteManagerOpen(true);
    } else {
      setActiveWizard('rclone');
    }
  };
  const [oauthAuthProvider, setOauthAuthProvider] = useState('drive');
  const rcloneFileInputRef = useRef<HTMLInputElement | null>(null);

  const clearDriveWizardAutoClose = useCallback(() => {
    if (driveWizardAutoCloseTimerRef.current !== null) {
      window.clearTimeout(driveWizardAutoCloseTimerRef.current);
      driveWizardAutoCloseTimerRef.current = null;
    }
  }, []);

  const scheduleDriveWizardAutoClose = useCallback(() => {
    clearDriveWizardAutoClose();
    driveWizardAutoCloseTimerRef.current = window.setTimeout(() => {
      driveWizardAutoCloseTimerRef.current = null;
      setActiveWizard((cur) => (cur === 'drive_mount' ? null : cur));
    }, 650);
  }, [clearDriveWizardAutoClose]);

  useEffect(() => {
    clearDriveWizardAutoClose();
    setMountedInModal(false);
    setActiveWizard(null);
    setRcloneConfigText('');
    setRcloneConfigDirty(false);
    setRcloneConfigLoaded(false);
    setRcloneConfigPath('');
    setRcloneConfigLoadErr('');
    setClearRclone(false);
  }, [session, clearDriveWizardAutoClose]);

  const applyResponseToForm = useCallback((res: SessionJasnaConfigResponse) => {
    setNodeCfg(res);
    setWorkDir(res.config.work_dir || res.effective.work_dir || '');
    setWorkDirCustom(Boolean(res.config.work_dir));
    setJasnaRoot(res.config.jasna_root || res.effective.jasna_root || '');
    setJasnaRootCustom(Boolean(res.config.jasna_root));
    setDownloadDir(res.config.download_dir || res.effective.download_dir || '');
    setDownloadDirCustom(Boolean(res.config.download_dir));
    setOutputDir(res.config.output_dir || res.effective.output_dir || '');
    setOutputDirCustom(Boolean(res.config.output_dir));
    setReleaseVersion(res.config.release_version || '');
    setMaxConcurrent(res.config.max_concurrent ?? 0);
    setGpuIndex(res.config.gpu_index || '');
    setUploadMode(res.config.upload_mode || '');
    setLocalCopyDir(res.config.local_copy_dir || res.effective.local_copy_dir || '');
    setLocalCopyDirCustom(Boolean(res.config.local_copy_dir));
    setUploadSuffixOverridden(Boolean(res.config.upload_suffix_overridden));
    setUploadSuffix(res.config.upload_suffix || '');
    setDriveDest(res.config.drive_dest || res.effective.drive_dest || '');
    setDriveDestCustom(Boolean(res.config.drive_dest));
    setDriveMountSubpath(
      res.supports_drive_mount
        ? extractDriveMountSubpath(res.config.drive_mount_dir || res.effective.drive_mount_dir || '')
        : ''
    );
    setDriveMountSubpathCustom(Boolean(res.config.drive_mount_dir));
    setDriveChunkSize(res.config.drive_chunk_size || res.effective.drive_chunk_size || '');
    setDriveChunkSizeCustom(Boolean(res.config.drive_chunk_size));
    setDriveTransfers(res.config.drive_transfers ?? 0);
  }, []);

  const fetchNodeConfig = useCallback(async () => {
    setLoadingNodeCfg(true);
    setLoadError('');
    try {
      const [res, gRes] = await Promise.all([
        api.getSessionJasnaConfig(session),
        api.getJasnaConfig().catch(() => null),
      ]);
      if (gRes?.config) {
        setGlobalCfg(gRes.config);
      }
      applyResponseToForm(res);
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingNodeCfg(false);
    }
  }, [session, applyResponseToForm]);

  useEffect(() => {
    void fetchNodeConfig();
  }, [fetchNodeConfig]);

  const effectiveSupportsDriveMount = nodeCfg ? nodeCfg.supports_drive_mount : supportsDriveMount;
  const effectiveSupportsGPUIndex = nodeCfg ? nodeCfg.supports_gpu_index : false;
  const effectiveSupportsWorkDir = nodeCfg ? nodeCfg.supports_work_dir : false;
  const sysDefaultWorkDir = effectiveSupportsWorkDir
    ? globalCfg?.work_dir?.trim() || '~/jasna-work'
    : '/content';
  const sysDefaultJasnaRoot = globalCfg?.jasna_root?.trim() || '/root/jasna-pipeline';
  const activeWorkDirBase = effectiveSupportsWorkDir
    ? (workDirCustom ? workDir.trim() : workDir.trim() || sysDefaultWorkDir) || sysDefaultWorkDir
    : '/content';
  const sysDefaultDownloadDir = (base: string) =>
    resolveGlobalPathUnderWorkDir(base, globalCfg?.download_dir, 'inputs');
  const sysDefaultOutputDir = (base: string) =>
    resolveGlobalPathUnderWorkDir(base, globalCfg?.output_dir, 'outputs');
  const sysDefaultLocalCopyDir = (base: string) =>
    resolveGlobalPathUnderWorkDir(base, globalCfg?.local_copy_dir, 'jasna-archive');
  const sysDefaultDriveDest = globalCfg?.drive_dest?.trim() || 'gdrive:Jasna/output';
  const sysDefaultDriveMountSubpath =
    extractDriveMountSubpath(globalCfg?.drive_mount_dir || '') || '/MyDrive/Jasna/output';
  const sysDefaultDriveChunkSize = globalCfg?.drive_chunk_size?.trim() || '64M';
  const rcloneInstalled = Boolean(env?.rclone_installed);
  const rcloneReady = Boolean(env?.rclone_configured);
  const rcloneConfiguredNow = Boolean(
    ((rcloneReady || nodeCfg?.node_rclone_config_set) && !clearRclone) ||
      rcloneConfigText.trim() !== ''
  );
  const driveMounted = effectiveSupportsDriveMount && (Boolean(env?.drive_mounted) || mountedInModal);
  const effectiveUploadMode = (uploadMode || nodeCfg?.effective.upload_mode || 'none').toLowerCase();
  const driveMountBlocked = effectiveSupportsDriveMount && !driveMounted && effectiveUploadMode === 'drive_mount';
  const rcloneGateBlocked = effectiveUploadMode === 'rclone' && !rcloneConfiguredNow;
  const channelGateBlocked = driveMountBlocked || rcloneGateBlocked;

  useEffect(() => {
    if (activeWizard === 'drive_mount') {
      driveWizardOpenedUnmountedRef.current = !driveMounted;
    } else {
      driveWizardOpenedUnmountedRef.current = false;
      clearDriveWizardAutoClose();
    }
    return () => {
      clearDriveWizardAutoClose();
    };
    // Intentionally capture initial mounted state only when activeWizard transitions to drive_mount.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeWizard, clearDriveWizardAutoClose]);

  useEffect(() => {
    if (activeWizard === 'drive_mount' && driveMounted && driveWizardOpenedUnmountedRef.current) {
      scheduleDriveWizardAutoClose();
    }
  }, [activeWizard, driveMounted, scheduleDriveWizardAutoClose]);

  const availableRcloneRemotes = useMemo(() => {
    const pasted = extractRcloneRemotes(rcloneConfigText);
    const serverRemotes = clearRclone ? [] : nodeCfg?.rclone_remotes || [];
    const fromCurrent = splitRcloneDest(driveDest).remote;
    const fromEffective = splitRcloneDest(nodeCfg?.effective.drive_dest || '').remote;
    const merged: string[] = [];
    for (const r of [...pasted, ...serverRemotes, fromCurrent, fromEffective]) {
      const clean = (r || '').trim();
      if (clean && !merged.includes(clean)) {
        merged.push(clean);
      }
    }
    if (merged.length === 0 && rcloneConfiguredNow) {
      merged.push('gdrive');
    }
    return merged;
  }, [rcloneConfigText, clearRclone, nodeCfg?.rclone_remotes, nodeCfg?.effective.drive_dest, driveDest, rcloneConfiguredNow]);

  const parsedRcloneDest = splitRcloneDest(driveDest);
  const effectiveRcloneDestParts = splitRcloneDest(nodeCfg?.effective.drive_dest || '');
  const activeRcloneRemote =
    parsedRcloneDest.remote || effectiveRcloneDestParts.remote || availableRcloneRemotes[0] || '';
  const activeRcloneSubpathPlaceholder = effectiveRcloneDestParts.subpath || 'Jasna/output';
  const effectiveDriveMountSubpath = extractDriveMountSubpath(nodeCfg?.effective.drive_mount_dir || '');
  const resolvedDriveMountPreview =
    buildDriveMountFullPath(driveMountSubpath) ||
    buildDriveMountFullPath(effectiveDriveMountSubpath) ||
    `${DRIVE_MOUNT_ROOT}/MyDrive/Jasna/output`;

  const copySnippet = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      pushToast({ type: 'success', title: `已复制 ${label}` });
    } catch {
      pushToast({ type: 'info', title: '请手动复制内容', detail: text });
    }
  };

  const handleRcloneFileChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const content = typeof reader.result === 'string' ? reader.result : '';
      if (!content.trim()) {
        pushToast({ type: 'error', title: '所选文件为空' });
        return;
      }
      setRcloneConfigText(content);
      setRcloneConfigDirty(true);
      setClearRclone(false);
      setTestResult(null);
      pushToast({ type: 'success', title: `已载入 ${file.name}` });
    };
    reader.readAsText(file);
    e.target.value = '';
  };

  const loadNodeRcloneConfig = useCallback(
    async (force = false) => {
      if (!sessionExists || !session) return;
      if (!force && rcloneConfigLoaded) return;
      setLoadingRcloneConfig(true);
      setRcloneConfigLoadErr('');
      try {
        const res = await api.jasnaRcloneConfig(session);
        setRcloneConfigPath(res.path || '');
        setRcloneConfigLoaded(true);
        if (force || !rcloneConfigDirty) {
          setRcloneConfigText(res.content || '');
          setRcloneConfigDirty(false);
          setClearRclone(false);
        }
      } catch (err) {
        setRcloneConfigLoadErr(err instanceof Error ? err.message : String(err));
      } finally {
        setLoadingRcloneConfig(false);
      }
    },
    [sessionExists, session, rcloneConfigLoaded, rcloneConfigDirty]
  );

  useEffect(() => {
    if (
      activeWizard === 'rclone' &&
      sessionExists &&
      (rcloneReady || nodeCfg?.node_rclone_config_set) &&
      !rcloneConfigLoaded
    ) {
      void loadNodeRcloneConfig(false);
    }
  }, [activeWizard, sessionExists, rcloneReady, nodeCfg?.node_rclone_config_set, rcloneConfigLoaded, loadNodeRcloneConfig]);

  const persistNodeConfig = async (): Promise<SessionJasnaConfigResponse | null> => {
    if (!nodeCfg) return null;
    const resolvedUploadMode = !effectiveSupportsDriveMount && uploadMode === 'drive_mount' ? '' : uploadMode;
    const effModeAfterSave = (resolvedUploadMode || nodeCfg.effective.upload_mode || '').toLowerCase();
    const payload: SessionJasnaConfigUpdate = {
      jasna_root: jasnaRootCustom ? jasnaRoot.trim() : '',
      download_dir: downloadDirCustom ? downloadDir.trim() : '',
      output_dir: outputDirCustom ? outputDir.trim() : '',
      release_version: releaseVersion.trim(),
      max_concurrent: maxConcurrent,
      upload_mode: resolvedUploadMode,
      local_copy_dir: localCopyDirCustom ? localCopyDir.trim() : '',
      drive_dest: driveDestCustom ? driveDest.trim() : '',
      drive_chunk_size: driveChunkSizeCustom ? driveChunkSize.trim() : '',
      drive_transfers: driveTransfers,
      rclone_config: effModeAfterSave === 'rclone' && rcloneConfigDirty ? rcloneConfigText : '',
      clear_rclone_config: clearRclone,
    };
    if (effectiveSupportsWorkDir) {
      payload.work_dir = workDirCustom ? workDir.trim() : '';
    }
    if (effectiveSupportsGPUIndex) {
      payload.gpu_index = gpuIndex.trim();
    }
    if (effectiveSupportsDriveMount) {
      if (
        driveMountSubpathCustom &&
        driveMountSubpath.trim() !== '' &&
        buildDriveMountFullPath(driveMountSubpath) === ''
      ) {
        throw new Error('Drive 挂载盘扩展目录格式无效（禁止包含 .. 路径）');
      }
      payload.drive_mount_dir = driveMountSubpathCustom ? buildDriveMountFullPath(driveMountSubpath) : '';
    }
    if (uploadSuffixOverridden) {
      payload.upload_suffix = uploadSuffix.trim();
    } else {
      payload.clear_upload_suffix = true;
    }

    const updated = await api.updateSessionJasnaConfig(session, payload);
    applyResponseToForm(updated);
    setRcloneConfigText('');
    setRcloneConfigDirty(false);
    setRcloneConfigLoaded(false);
    setClearRclone(false);
    return updated;
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!nodeCfg) return;
    if (driveMountBlocked) {
      pushToast({
        type: 'warning',
        title: '请先完成 /content/drive 直连挂载',
        detail: '当前设备尚未完成挂载盘直连挂载，已为您打开直连挂载向导。',
      });
      setActiveWizard('drive_mount');
      return;
    }
    if (rcloneGateBlocked) {
      pushToast({
        type: 'warning',
        title: '请先完成 rclone 凭证配置',
        detail: '当前设备尚未配置 rclone.conf 凭证，已为您打开 rclone 配置向导。',
      });
      setActiveWizard('rclone');
      return;
    }
    setSaving(true);
    try {
      const pastedRclone = rcloneConfigDirty ? rcloneConfigText.trim() : '';
      const updated = await persistNodeConfig();
      if (!updated) return;
      const effMode = (updated.effective.upload_mode || 'none').toLowerCase();
      const shouldTestRclone =
        sessionExists &&
        effMode === 'rclone' &&
        !clearRclone &&
        (pastedRclone !== '' || !rcloneInstalled || (updated.rclone_config_set && !rcloneReady));
      if (shouldTestRclone) {
        try {
          const res = await api.jasnaTestUpload(session, {
            upload_mode: 'rclone',
            drive_dest: updated.effective.drive_dest,
          });
          if (res.ok) {
            onUploadSynced?.('rclone', true);
          }
          onOverviewRefresh?.();
          pushToast({
            type: res.ok ? 'success' : 'info',
            title: res.ok ? '节点配置已保存并部署检测 rclone 就绪' : '节点配置已保存（通道检测提示）',
            detail: res.message,
          });
        } catch (syncErr) {
          onOverviewRefresh?.();
          pushToast({
            type: 'info',
            title: '节点配置已保存，但同步 rclone 检测失败',
            detail: syncErr instanceof Error ? syncErr.message : String(syncErr),
          });
        }
      } else {
        if (effMode === 'rclone') {
          onOverviewRefresh?.();
        }
        pushToast({
          type: 'success',
          title: '节点 Jasna 与通道配置已保存',
        });
      }
      onSaved(updated);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '保存失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSaving(false);
    }
  };

  const handleSaveAndTest = async () => {
    if (!sessionExists || !session || !nodeCfg) return;
    if (driveMountBlocked) {
      pushToast({
        type: 'warning',
        title: '请先完成 /content/drive 直连挂载',
        detail: '当前设备尚未完成挂载盘直连挂载，已为您打开直连挂载向导。',
      });
      setActiveWizard('drive_mount');
      return;
    }
    if (rcloneGateBlocked) {
      pushToast({
        type: 'warning',
        title: '请先完成 rclone 凭证配置',
        detail: '当前设备尚未配置 rclone.conf 凭证，已为您打开 rclone 配置向导。',
      });
      setActiveWizard('rclone');
      return;
    }
    setTesting(true);
    setTestResult(null);
    let didPersist = false;
    try {
      const editedRclone = rcloneConfigDirty ? rcloneConfigText.trim() : '';
      const updated = await persistNodeConfig();
      if (!updated) return;
      didPersist = true;
      onConfigPersisted?.(updated);
      let testMode = (updated.effective.upload_mode || 'none').toLowerCase();
      if (!updated.supports_drive_mount && testMode === 'drive_mount') {
        testMode = 'rclone';
      }
      if (
        updated.supports_drive_mount &&
        driveMounted &&
        !rcloneReady &&
        !editedRclone &&
        testMode === 'rclone'
      ) {
        testMode = 'drive_mount';
      }
      const res = await api.jasnaTestUpload(session, {
        upload_mode: testMode,
        drive_dest: updated.effective.drive_dest,
        drive_mount_dir: updated.supports_drive_mount ? updated.effective.drive_mount_dir : undefined,
        local_copy_dir: updated.effective.local_copy_dir,
        rclone_config: !clearRclone && editedRclone ? editedRclone : undefined,
      });
      if (res.ok) {
        onUploadSynced?.(testMode, true);
      }
      setTestResult(res);
      pushToast({
        type: res.ok ? 'success' : 'error',
        title: res.ok ? '配置已保存且输出通道就绪' : '配置已保存，但通道检测未就绪',
        detail: res.message,
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setTestResult({ ok: false, message: msg });
      pushToast({ type: 'error', title: '保存并检测失败', detail: msg });
    } finally {
      if (didPersist) {
        onOverviewRefresh?.();
      }
      setTesting(false);
    }
  };

  const providerBadgeText =
    nodeCfg?.provider === 'local'
      ? '本机 GPU 节点'
      : nodeCfg?.provider === 'ssh'
      ? 'SSH 节点'
      : nodeCfg?.account_name
      ? `Colab 账号 · ${nodeCfg.account_name}`
      : 'Colab 节点';

  return (
    <>
      <Modal
        open
        onClose={onClose}
        maxWidth="5xl"
        busy={saving || testing}
        closeOnEsc={!activeWizard}
        icon={<KeyRound className="w-5 h-5 text-amber-500" />}
      title={
        <div className="flex flex-wrap items-center gap-2">
          <span className="truncate">节点凭证与 Jasna 配置 · {nodeCfg?.node_name || session}</span>
          <span className="px-2 py-0.5 rounded-full text-[11px] font-medium bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300">
            {providerBadgeText}
          </span>
        </div>
      }
      subtitle={
        effectiveSupportsDriveMount
          ? '独立调整当前 Colab 所属账号的 Jasna 目录、并行上限、rclone 与 /content/drive 挂载盘配置（留空项继承部署默认策略）'
          : '独立调整当前 SSH / 本机节点的 Jasna 目录、工作区、CUDA GPU、本地归档与 rclone 凭证（不支持 /content/drive 挂载）'
      }
      bodyClassName="p-0"
      footer={
        <div className="flex flex-wrap items-center justify-between gap-2">
          {driveMountBlocked ? (
            <span className="text-[11px] text-amber-500 dark:text-amber-400 font-medium">
              未完成 /content/drive 直连挂载，暂不可保存为挂载盘通道
            </span>
          ) : rcloneGateBlocked ? (
            <span className="text-[11px] text-amber-500 dark:text-amber-400 font-medium">
              未配置 rclone.conf 凭证，暂不可保存为 rclone 通道
            </span>
          ) : (
            <div />
          )}
          <div className="flex flex-wrap items-center justify-end gap-2 ml-auto">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            {sessionExists && (
              <button
                type="button"
                disabled={loadingNodeCfg || !nodeCfg || saving || testing || channelGateBlocked}
                title={
                  driveMountBlocked
                    ? '请先完成 /content/drive 直连挂载或更换上传通道'
                    : rcloneGateBlocked
                    ? '请先配置 rclone.conf 凭证或更换上传通道'
                    : undefined
                }
                onClick={() => void handleSaveAndTest()}
                className="px-4 py-2 rounded-xl text-xs font-semibold border border-sky-500/40 bg-sky-500/15 hover:bg-sky-500/25 text-sky-700 dark:text-sky-300 cursor-pointer disabled:opacity-50"
              >
                {testing ? '同步测试中...' : '保存并同步测试'}
              </button>
            )}
            <button
              type="submit"
              form="jasna-config-form"
              disabled={loadingNodeCfg || !nodeCfg || saving || testing || channelGateBlocked}
              title={
                driveMountBlocked
                  ? '请先完成 /content/drive 直连挂载或更换上传通道'
                  : rcloneGateBlocked
                  ? '请先配置 rclone.conf 凭证或更换上传通道'
                  : undefined
              }
              className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
            >
              {saving ? '保存中...' : '保存节点配置'}
            </button>
          </div>
        </div>
      }
    >
      <form id="jasna-config-form" onSubmit={handleSave} className="p-4 sm:p-6 space-y-5 text-xs">
          {loadingNodeCfg && !nodeCfg ? (
            <div className="py-12 flex items-center justify-center gap-2 text-slate-400">
              <Loader2 className="w-4 h-4 animate-spin text-amber-400" />
              正在读取节点独立配置...
            </div>
          ) : loadError && !nodeCfg ? (
            <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-4 space-y-2 text-rose-300">
              <div className="font-semibold">读取节点配置失败：{loadError}</div>
              <button
                type="button"
                onClick={() => void fetchNodeConfig()}
                className="px-3 py-1.5 rounded-lg border border-rose-500/40 hover:bg-rose-500/20 cursor-pointer"
              >
                重试读取
              </button>
            </div>
          ) : (
            <>
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 px-3 py-2.5 flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-slate-500 font-mono">{session}</span>
                  {(() => {
                    const modalStatusBadge = resolveUploadBadgeMeta(
                      effectiveUploadMode,
                      rcloneConfiguredNow,
                      driveMounted,
                      false
                    );
                    return (
                      <span
                        className={`px-2 py-0.5 rounded-full font-medium ${
                          modalStatusBadge.tone === 'rose'
                            ? 'bg-rose-500/15 text-rose-500 dark:text-rose-400'
                            : modalStatusBadge.tone === 'emerald'
                            ? 'bg-emerald-500/15 text-emerald-400'
                            : 'bg-amber-500/15 text-amber-400'
                        }`}
                      >
                        {modalStatusBadge.text}
                      </span>
                    );
                  })()}
                </div>
                {nodeCfg && (
                  <span className="text-[11px] text-slate-500 font-mono truncate max-w-full">
                    当前生效路径：{nodeCfg.effective.jasna_root}
                    {nodeCfg.effective.output_dir ? ` · 输出 ${nodeCfg.effective.output_dir}` : ''}
                  </span>
                )}
              </div>

              {/* Section 1: Jasna & Path Params */}
              <div className="space-y-3">
                <div className="flex items-center justify-between gap-2">
                  <div className="font-semibold text-sm">Jasna 环境与文件路径</div>
                  <span className="text-[11px] text-slate-500">支持相对子目录（自动继承 work_dir）、/ 绝对路径或 ~/ 路径；留空沿用系统设置默认值</span>
                </div>

                {(() => {
                  const previewWorkDir = activeWorkDirBase;
                  const handleWorkDirChange = (nextVal: string) => {
                    const trimmed = nextVal.trim();
                    const isCustom =
                      trimmed !== '' &&
                      (Boolean(nodeCfg?.config.work_dir) || trimmed !== sysDefaultWorkDir);
                    setWorkDir(nextVal);
                    setWorkDirCustom(isCustom);
                    const nextBase = trimmed || sysDefaultWorkDir;
                    if (!downloadDirCustom) {
                      setDownloadDir(sysDefaultDownloadDir(nextBase));
                    }
                    if (!outputDirCustom) {
                      setOutputDir(sysDefaultOutputDir(nextBase));
                    }
                    if (!localCopyDirCustom) {
                      setLocalCopyDir(sysDefaultLocalCopyDir(nextBase));
                    }
                  };
                  const renderPathBadge = (isCustom: boolean, onReset: () => void) =>
                    isCustom ? (
                      <button
                        type="button"
                        onClick={onReset}
                        className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-500 hover:bg-amber-500/25 cursor-pointer"
                        title="点击恢复继承系统默认"
                      >
                        已自定义 · 恢复默认
                      </button>
                    ) : (
                      <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-500">
                        默认
                      </span>
                    );
                  const renderRelativePreview = (typed: string, isCustom: boolean) => {
                    if (!isCustom) return null;
                    const s = (typed || '').trim();
                    if (!s || s === '~' || s.startsWith('~/') || s.startsWith('/')) return null;
                    return (
                      <div className="mt-1 text-[10px] font-mono text-sky-600 dark:text-sky-400">
                        生效路径：{joinPreviewWorkDir(previewWorkDir, s)}
                      </div>
                    );
                  };
                  return (
                    <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
                      {effectiveSupportsWorkDir ? (
                        <div>
                          <div className="flex items-center justify-between gap-2 mb-1">
                            <label className="font-semibold">节点工作目录 (work_dir)</label>
                            {renderPathBadge(workDirCustom, () => {
                              setWorkDirCustom(false);
                              setWorkDir(sysDefaultWorkDir);
                              if (!downloadDirCustom) {
                                setDownloadDir(sysDefaultDownloadDir(sysDefaultWorkDir));
                              }
                              if (!outputDirCustom) {
                                setOutputDir(sysDefaultOutputDir(sysDefaultWorkDir));
                              }
                              if (!localCopyDirCustom) {
                                setLocalCopyDir(sysDefaultLocalCopyDir(sysDefaultWorkDir));
                              }
                            })}
                          </div>
                          <input
                            value={workDir}
                            onChange={(e) => handleWorkDirChange(e.target.value)}
                            placeholder={sysDefaultWorkDir}
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                          />
                        </div>
                      ) : (
                        <div>
                          <label className="block font-semibold mb-1">节点工作目录 (work_dir)</label>
                          <div className="w-full rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-100/70 dark:bg-slate-950/60 px-3 py-2 font-mono text-slate-500">
                            /content（Colab 固定工作目录）
                          </div>
                        </div>
                      )}

                      <div>
                        <div className="flex items-center justify-between gap-2 mb-1">
                          <label className="font-semibold">Jasna 安装目录 (jasna_root)</label>
                          {renderPathBadge(jasnaRootCustom, () => {
                            setJasnaRootCustom(false);
                            setJasnaRoot(sysDefaultJasnaRoot);
                          })}
                        </div>
                        <input
                          value={jasnaRoot}
                          onChange={(e) => {
                            const val = e.target.value;
                            setJasnaRoot(val);
                            setJasnaRootCustom(val.trim() !== '');
                          }}
                          placeholder={sysDefaultJasnaRoot}
                          className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                        />
                      </div>

                      <div>
                        <div className="flex items-center justify-between gap-2 mb-1">
                          <label className="font-semibold">默认下载 / 输入目录 (download_dir)</label>
                          {renderPathBadge(downloadDirCustom, () => {
                            setDownloadDirCustom(false);
                            setDownloadDir(sysDefaultDownloadDir(activeWorkDirBase));
                          })}
                        </div>
                        <input
                          value={downloadDir}
                          onChange={(e) => {
                            const val = e.target.value;
                            setDownloadDir(val);
                            setDownloadDirCustom(val.trim() !== '');
                          }}
                          placeholder={sysDefaultDownloadDir(previewWorkDir)}
                          className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                        />
                        {renderRelativePreview(downloadDir, downloadDirCustom)}
                      </div>

                      <div>
                        <div className="flex items-center justify-between gap-2 mb-1">
                          <label className="font-semibold">默认输出目录 (output_dir)</label>
                          {renderPathBadge(outputDirCustom, () => {
                            setOutputDirCustom(false);
                            setOutputDir(sysDefaultOutputDir(activeWorkDirBase));
                          })}
                        </div>
                        <input
                          value={outputDir}
                          onChange={(e) => {
                            const val = e.target.value;
                            setOutputDir(val);
                            setOutputDirCustom(val.trim() !== '');
                          }}
                          placeholder={sysDefaultOutputDir(previewWorkDir)}
                          className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                        />
                        {renderRelativePreview(outputDir, outputDirCustom)}
                      </div>

                      <div>
                        <label className="block font-semibold mb-1">指定 Jasna 版本 (release_version)</label>
                        <input
                          value={releaseVersion}
                          onChange={(e) => setReleaseVersion(e.target.value)}
                          placeholder={nodeCfg?.effective.release_version || '留空跟随全局或最新 Release，如 v2.3.0'}
                          className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                        />
                      </div>

                      <div>
                        <label className="block font-semibold mb-1">单节点手动并行上限 (max_concurrent)</label>
                        <select
                          value={maxConcurrent}
                          onChange={(e) => setMaxConcurrent(Number(e.target.value))}
                          className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                        >
                          <option value={0}>跟随默认 / 自动 (当前生效：{nodeCfg?.effective.max_concurrent || 1})</option>
                          {[1, 2, 3, 4, 6, 8, 9, 12, 16, 24].map((cnt) => (
                            <option key={cnt} value={cnt}>
                              {cnt} 个并发槽位
                            </option>
                          ))}
                        </select>
                        <p className="mt-1 text-[10px] text-slate-500 dark:text-slate-400">
                          单个 Jasna Key 最多同时运行 3 个进程；多卡高并发请在上方为节点绑定多个不同 Key。
                        </p>
                      </div>

                      {effectiveSupportsGPUIndex && (
                        <div>
                          <label className="block font-semibold mb-1">默认 CUDA GPU (gpu_index，仅当前节点生效)</label>
                          <input
                            value={gpuIndex}
                            onChange={(e) => setGpuIndex(e.target.value)}
                            placeholder="留空 = 自动挑选显存最充裕空闲卡；多卡可填 0 或 1"
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                          />
                        </div>
                      )}
                    </div>
                  );
                })()}
              </div>

              {/* Section 2: Upload & Output Suffix */}
              <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-3">
                <div className="font-semibold text-sm">输出归档通道与文件后缀</div>
                <div
                  className={`grid grid-cols-1 sm:grid-cols-2 ${
                    effectiveUploadMode === 'local_dir' ? 'lg:grid-cols-3' : ''
                  } gap-3`}
                >
                  <div>
                    <div className="flex items-center justify-between gap-2 mb-1">
                      <label className="font-semibold">默认上传 / 归档通道 (upload_mode)</label>
                      {effectiveUploadMode === 'drive_mount' &&
                        effectiveSupportsDriveMount &&
                        (driveMounted ? (
                          <span className="text-[11px] font-medium text-emerald-500 dark:text-emerald-400">
                            已挂载 /content/drive
                          </span>
                        ) : (
                          <button
                            type="button"
                            onClick={() => setActiveWizard('drive_mount')}
                            className="text-[11px] font-medium text-amber-500 dark:text-amber-400 hover:underline cursor-pointer"
                          >
                            未挂载 · 打开挂载向导
                          </button>
                        ))}
                      {effectiveUploadMode === 'rclone' &&
                        (rcloneConfiguredNow ? (
                          <span className="text-[11px] font-medium text-emerald-500 dark:text-emerald-400">
                            rclone 凭证已配置
                          </span>
                        ) : (
                          <button
                            type="button"
                            onClick={() => openRcloneConfigUI('add')}
                            className="text-[11px] font-medium text-amber-500 dark:text-amber-400 hover:underline cursor-pointer"
                          >
                            未配置 · 添加云盘配置
                          </button>
                        ))}
                    </div>
                    <select
                      value={uploadMode}
                      onChange={(e) => {
                        const nextVal = e.target.value;
                        setUploadMode(nextVal);
                        setTestResult(null);
                        const nextEff = (nextVal || nodeCfg?.effective.upload_mode || 'none').toLowerCase();
                        if (nextEff === 'rclone' && !rcloneConfiguredNow) {
                          openRcloneConfigUI('add');
                        } else if (nextEff === 'drive_mount' && effectiveSupportsDriveMount && !driveMounted) {
                          setActiveWizard('drive_mount');
                        }
                      }}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                    >
                      <option value="">
                        跟随默认（当前生效：{formatUploadModeLabel(nodeCfg?.effective.upload_mode)}
                        {effectiveSupportsDriveMount && !driveMounted && nodeCfg?.effective.upload_mode === 'drive_mount'
                          ? ' · 未挂载'
                          : ''}
                        ）
                      </option>
                      <option value="none">仅保留在节点本地（不自动上传）</option>
                      <option value="local_dir">归档到节点本地目录 (local_dir)</option>
                      <option value="rclone">Google Drive (rclone)</option>
                      {effectiveSupportsDriveMount && (
                        <option value="drive_mount">
                          {driveMounted
                            ? 'Google Drive 挂载盘 (/content/drive)（已挂载）'
                            : 'Google Drive 挂载盘 (/content/drive)（需先完成直连挂载）'}
                        </option>
                      )}
                    </select>
                  </div>

                  <div>
                    <div className="flex items-center justify-between gap-2 mb-1">
                      <label className="font-semibold">输出文件后缀 (upload_suffix)</label>
                      <label className="inline-flex items-center gap-1 text-[11px] text-slate-400 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={!uploadSuffixOverridden}
                          onChange={(e) => {
                            const inherit = e.target.checked;
                            setUploadSuffixOverridden(!inherit);
                            if (!inherit && uploadSuffix === '') {
                              setUploadSuffix(nodeCfg?.effective.upload_suffix || '');
                            }
                          }}
                        />
                        继承默认
                      </label>
                    </div>
                    <input
                      value={uploadSuffixOverridden ? uploadSuffix : ''}
                      disabled={!uploadSuffixOverridden}
                      onChange={(e) => setUploadSuffix(e.target.value)}
                      placeholder={
                        uploadSuffixOverridden
                          ? '留空表示不追加后缀'
                          : `继承默认：${nodeCfg?.effective.upload_suffix || '(无后缀)'}`
                      }
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono disabled:opacity-50"
                    />
                  </div>

                  {effectiveUploadMode === 'local_dir' && (
                    <div className="space-y-1.5">
                      <div className="flex items-center justify-between gap-2">
                        <label className="font-semibold">本地归档目录 (local_copy_dir)</label>
                        {localCopyDirCustom ? (
                          <button
                            type="button"
                            onClick={() => {
                              setLocalCopyDirCustom(false);
                              setLocalCopyDir(sysDefaultLocalCopyDir(activeWorkDirBase));
                            }}
                            className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-500 hover:bg-amber-500/25 cursor-pointer"
                          >
                            已自定义 · 恢复默认
                          </button>
                        ) : (
                          <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-500">
                            默认
                          </span>
                        )}
                      </div>
                      <input
                        value={localCopyDir}
                        onChange={(e) => {
                          const val = e.target.value;
                          setLocalCopyDir(val);
                          setLocalCopyDirCustom(val.trim() !== '');
                        }}
                        placeholder={nodeCfg?.effective.local_copy_dir || 'jasna-archive'}
                        className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                      />
                      <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                        <span className="text-slate-500">常用预设：</span>
                        {(effectiveSupportsDriveMount
                          ? ['/content/jasna-archive', 'jasna-archive']
                          : ['jasna-archive', '~/jasna-work/jasna-archive']
                        ).map((preset) => (
                          <button
                            key={preset}
                            type="button"
                            onClick={() => {
                              setLocalCopyDir(preset);
                              setLocalCopyDirCustom(true);
                            }}
                            className={`px-2 py-0.5 rounded-md font-mono border cursor-pointer ${
                              localCopyDir.trim() === preset
                                ? 'border-amber-500/50 bg-amber-500/15 text-amber-400'
                                : 'border-slate-200 dark:border-slate-700 text-slate-500 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
                            }`}
                          >
                            {preset}
                          </button>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              </div>

              {/* Section 3: Channel-specific remote parameters */}
              {effectiveUploadMode === 'rclone' && (
                <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="font-semibold text-sm">Google Drive (rclone) 通道配置</div>
                    <span
                      className={`text-[10px] px-2 py-0.5 rounded-full font-medium ${
                        rcloneConfiguredNow
                          ? 'bg-emerald-500/15 text-emerald-500 dark:text-emerald-400'
                          : 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
                      }`}
                    >
                      {rcloneConfiguredNow ? '凭证已就绪 · 可配置目标路径' : '未配置 · 需先完成向导'}
                    </span>
                  </div>

                  {!rcloneConfiguredNow ? (
                    <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3.5 space-y-3">
                      <div className="space-y-1 min-w-0">
                        <div className="font-semibold text-amber-700 dark:text-amber-300">
                          需先配置 <code className="font-mono">rclone.conf</code> 凭证
                        </div>
                        <p className="text-[11px] text-amber-700/90 dark:text-amber-200/80">
                          Google Drive / OneDrive 等主流网盘支持在弹窗内交互式登录授权；对象存储 / WebDAV 支持图形化填写参数。
                        </p>
                      </div>
                      <div className="flex flex-wrap items-center justify-end gap-2">
                        <button
                          type="button"
                          onClick={() => openRcloneConfigUI('add')}
                          className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer shrink-0"
                        >
                          打开 rclone 配置向导
                        </button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/5 px-3 py-2.5 space-y-2.5">
                        <div className="flex flex-wrap items-center gap-2 text-[11px]">
                          <span className="font-semibold text-emerald-600 dark:text-emerald-400">
                            {rcloneConfigDirty && rcloneConfigText.trim()
                              ? '已修改待保存的 rclone.conf'
                              : '当前节点已配置 rclone.conf'}
                          </span>
                          <span className="text-slate-500 dark:text-slate-400 font-mono">
                            已识别远端：{availableRcloneRemotes.map((r) => `${r}:`).join(', ') || 'gdrive:'}
                          </span>
                        </div>
                        <div className="flex flex-wrap items-center justify-end gap-2">
                          {sessionExists && onOpenRcloneFiles && (
                            <button
                              type="button"
                              onClick={onOpenRcloneFiles}
                              className="px-2.5 py-1 rounded-lg border border-emerald-500/40 bg-emerald-500/10 hover:bg-emerald-500/20 text-emerald-700 dark:text-emerald-300 text-[11px] font-medium cursor-pointer shrink-0"
                            >
                              在文件管理器查看云盘
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => openRcloneConfigUI('list')}
                            className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] font-medium cursor-pointer shrink-0"
                          >
                            管理多云盘配置
                          </button>
                        </div>
                      </div>

                      <div className="space-y-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3">
                        <div className="font-semibold">远端目标路径与传输参数</div>

                        <div className="space-y-1.5">
                          <div className="flex items-center justify-between gap-2">
                            <label className="font-semibold">Google Drive 目标路径 (选择远端 + 目录)</label>
                            {driveDestCustom ? (
                              <button
                                type="button"
                                onClick={() => {
                                  setDriveDestCustom(false);
                                  setDriveDest(sysDefaultDriveDest);
                                }}
                                className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-500 hover:bg-amber-500/25 cursor-pointer"
                              >
                                已自定义 · 恢复默认
                              </button>
                            ) : (
                              <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-500">
                                默认
                              </span>
                            )}
                          </div>
                          <div className="flex flex-col sm:flex-row gap-2">
                            <select
                              value={activeRcloneRemote}
                              onChange={(e) => {
                                const nextRemote = e.target.value;
                                const sub = parsedRcloneDest.subpath || activeRcloneSubpathPlaceholder;
                                setDriveDest(joinRcloneDest(nextRemote, sub));
                                setDriveDestCustom(true);
                              }}
                              className="sm:w-44 shrink-0 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                            >
                              {availableRcloneRemotes.map((rem) => (
                                <option key={rem} value={rem}>
                                  {rem}:
                                </option>
                              ))}
                            </select>
                            <input
                              value={parsedRcloneDest.subpath}
                              onChange={(e) => {
                                const nextSub = e.target.value;
                                if (nextSub.trim() === '' && !parsedRcloneDest.remote) {
                                  setDriveDest('');
                                  setDriveDestCustom(false);
                                } else {
                                  setDriveDest(joinRcloneDest(activeRcloneRemote, nextSub));
                                  setDriveDestCustom(true);
                                }
                              }}
                              placeholder={`子目录，留空默认 ${activeRcloneSubpathPlaceholder}`}
                              className="flex-1 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 font-mono"
                            />
                          </div>
                          <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                            <span className="text-slate-500">快捷目录：</span>
                            {RCLONE_PATH_PRESETS.map((preset) => (
                              <button
                                key={preset}
                                type="button"
                                onClick={() => {
                                  setDriveDest(joinRcloneDest(activeRcloneRemote || 'gdrive', preset));
                                  setDriveDestCustom(true);
                                }}
                                className={`px-2 py-0.5 rounded-md font-mono border cursor-pointer ${
                                  parsedRcloneDest.subpath === preset
                                    ? 'border-amber-500/50 bg-amber-500/15 text-amber-400'
                                    : 'border-slate-200 dark:border-slate-700 text-slate-500 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
                                }`}
                              >
                                {preset}
                              </button>
                            ))}
                            <span className="text-slate-400 ml-auto font-mono">
                              生效目标：{driveDest.trim() || nodeCfg?.effective.drive_dest || joinRcloneDest(activeRcloneRemote || 'gdrive', activeRcloneSubpathPlaceholder)}
                            </span>
                          </div>
                        </div>

                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                          <div>
                            <div className="flex items-center justify-between gap-2 mb-1">
                              <label className="font-semibold">rclone 分块大小 (drive_chunk_size)</label>
                              {driveChunkSizeCustom ? (
                                <button
                                  type="button"
                                  onClick={() => {
                                    setDriveChunkSizeCustom(false);
                                    setDriveChunkSize(sysDefaultDriveChunkSize);
                                  }}
                                  className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-500 hover:bg-amber-500/25 cursor-pointer"
                                >
                                  已自定义 · 恢复默认
                                </button>
                              ) : (
                                <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-500">
                                  默认
                                </span>
                              )}
                            </div>
                            <input
                              value={driveChunkSize}
                              onChange={(e) => {
                                const val = e.target.value;
                                setDriveChunkSize(val);
                                setDriveChunkSizeCustom(val.trim() !== '');
                              }}
                              placeholder={nodeCfg?.effective.drive_chunk_size || '64M'}
                              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 font-mono"
                            />
                          </div>
                          <div>
                            <label className="block font-semibold mb-1">rclone 并发传输数 (drive_transfers)</label>
                            <input
                              type="number"
                              min={0}
                              max={16}
                              value={driveTransfers}
                              onChange={(e) => {
                                const raw = Number(e.target.value);
                                setDriveTransfers(Number.isFinite(raw) ? Math.max(0, Math.min(16, raw)) : 0);
                              }}
                              placeholder={`0=跟随默认(${nodeCfg?.effective.drive_transfers || 4})`}
                              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 font-mono"
                            />
                            <p className="text-[11px] text-slate-500 mt-0.5">
                              0 表示跟随默认（当前生效：{nodeCfg?.effective.drive_transfers || 4}）
                            </p>
                          </div>
                        </div>
                      </div>
                    </>
                  )}
                </div>
              )}

              {effectiveUploadMode === 'drive_mount' && effectiveSupportsDriveMount && (
                <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="font-semibold text-sm">Google Drive 挂载盘 (/content/drive) 通道配置</div>
                    <span
                      className={`text-[10px] px-2 py-0.5 rounded-full font-medium ${
                        driveMounted
                          ? 'bg-emerald-500/15 text-emerald-500 dark:text-emerald-400'
                          : 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
                      }`}
                    >
                      {driveMounted ? '已挂载就绪' : '未挂载 · 需先完成向导'}
                    </span>
                  </div>

                  {!driveMounted ? (
                    <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3.5 space-y-3">
                      <div className="space-y-1 min-w-0">
                        <div className="font-semibold text-amber-700 dark:text-amber-300">
                          需先完成 <code className="font-mono">/content/drive</code> 挂载盘直连挂载
                        </div>
                        <p className="text-[11px] text-amber-700/90 dark:text-amber-200/80">
                          通过直连挂载向导完成授权后，即可配置 <code className="font-mono">/content/drive</code> 后的扩展输出目录。
                        </p>
                      </div>
                      <div className="flex flex-wrap items-center justify-end gap-2">
                        <button
                          type="button"
                          onClick={() => setActiveWizard('drive_mount')}
                          className="px-3.5 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer shrink-0"
                        >
                          打开直连挂载向导
                        </button>
                      </div>
                    </div>
                  ) : (
                    <>
                      <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/5 px-3 py-2 flex items-center justify-between gap-2">
                        <div className="text-[11px] font-semibold text-emerald-600 dark:text-emerald-400 truncate min-w-0">
                          /content/drive 挂载盘直连挂载已就绪
                        </div>
                        <button
                          type="button"
                          onClick={() => setActiveWizard('drive_mount')}
                          className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] font-medium cursor-pointer shrink-0 whitespace-nowrap"
                        >
                          查看 / 重新挂载
                        </button>
                      </div>

                      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3 space-y-2">
                        <div className="flex items-center justify-between gap-2">
                          <label className="font-semibold">挂载盘扩展输出目录（固定根路径 {DRIVE_MOUNT_ROOT}）</label>
                          {driveMountSubpathCustom ? (
                            <button
                              type="button"
                              onClick={() => {
                                setDriveMountSubpathCustom(false);
                                setDriveMountSubpath(sysDefaultDriveMountSubpath);
                              }}
                              className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-500 hover:bg-amber-500/25 cursor-pointer"
                            >
                              已自定义 · 恢复默认
                            </button>
                          ) : (
                            <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-500">
                              默认
                            </span>
                          )}
                        </div>
                        <div className="flex items-stretch rounded-xl border border-slate-300 dark:border-slate-700 overflow-hidden bg-white dark:bg-slate-950">
                          <span className="inline-flex items-center px-3 py-2 bg-slate-100 dark:bg-slate-800/90 text-slate-600 dark:text-slate-300 font-mono border-r border-slate-300 dark:border-slate-700 select-none shrink-0">
                            {DRIVE_MOUNT_ROOT}
                          </span>
                          <input
                            value={driveMountSubpath}
                            onChange={(e) => {
                              const val = e.target.value;
                              setDriveMountSubpath(val);
                              setDriveMountSubpathCustom(val.trim() !== '');
                            }}
                            placeholder={effectiveDriveMountSubpath || '/MyDrive/Jasna/output'}
                            className="flex-1 min-w-0 bg-transparent px-3 py-2 font-mono outline-none"
                          />
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                          <span className="text-slate-500">快捷扩展目录：</span>
                          {DRIVE_MOUNT_SUBPATH_PRESETS.map((preset) => (
                            <button
                              key={preset}
                              type="button"
                              onClick={() => {
                                setDriveMountSubpath(preset);
                                setDriveMountSubpathCustom(true);
                              }}
                              className={`px-2 py-0.5 rounded-md font-mono border cursor-pointer ${
                                driveMountSubpath.trim() === preset
                                  ? 'border-amber-500/50 bg-amber-500/15 text-amber-400'
                                  : 'border-slate-200 dark:border-slate-700 text-slate-500 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
                              }`}
                            >
                              {preset}
                            </button>
                          ))}
                          <span className="text-emerald-500/90 ml-auto font-mono">
                            完整路径：{resolvedDriveMountPreview}
                          </span>
                        </div>
                      </div>
                    </>
                  )}
                </div>
              )}

              {testResult && (
                <div
                  className={`rounded-xl border px-3 py-2.5 text-[11px] whitespace-pre-wrap leading-relaxed ${
                    testResult.ok
                      ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-300'
                      : 'border-rose-500/30 bg-rose-500/10 text-rose-300'
                  }`}
                >
                  <div className="font-semibold mb-0.5">
                    {testResult.ok ? '输出通道连通正常' : '输出通道测试未通过'}
                  </div>
                  {testResult.message}
                </div>
              )}
            </>
          )}
      </form>
    </Modal>

    {/* rclone 配置向导弹窗 */}
    <Modal
      open={activeWizard === 'rclone'}
      onClose={() => setActiveWizard(null)}
      maxWidth="4xl"
      zIndexClass="z-[65]"
      closeOnBackdrop={false}
      icon={<CloudUpload className="w-5 h-5 text-sky-400" />}
      title={`rclone 配置向导 · ${nodeCfg?.node_name || session}`}
      subtitle="配置当前节点的 rclone.conf 凭证，完成后自动识别远端并解锁目标路径"
      footer={
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={`text-[11px] font-medium ${
              rcloneConfiguredNow ? 'text-emerald-500 dark:text-emerald-400' : 'text-amber-500 dark:text-amber-400'
            }`}
          >
            {rcloneConfiguredNow
              ? `已就绪 · 识别到远端：${availableRcloneRemotes.map((r) => `${r}:`).join(', ') || 'gdrive:'}`
              : '请先导入或粘贴 rclone.conf 配置区块'}
          </span>
          <div className="flex items-center gap-2 ml-auto">
            <button
              type="button"
              onClick={() => setActiveWizard(null)}
              className="px-4 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              关闭
            </button>
            <button
              type="button"
              disabled={!rcloneConfiguredNow}
              onClick={() => {
                if (driveDest.trim() === '' && availableRcloneRemotes[0]) {
                  setDriveDest(joinRcloneDest(availableRcloneRemotes[0], activeRcloneSubpathPlaceholder));
                }
                setActiveWizard(null);
              }}
              className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
            >
              完成并配置路径
            </button>
          </div>
        </div>
      }
    >
      <div className="space-y-4 text-xs">
        <div className="rounded-xl border border-sky-500/25 bg-sky-500/5 p-3 space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="font-semibold text-sky-400">第 1 步：可视化添加多云盘或获取 OAuth 授权</div>
            <div className="flex flex-wrap items-center gap-1.5">
              {sessionExists && (
                <button
                  type="button"
                  onClick={() => openRcloneConfigUI('add')}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer"
                >
                  <Cloud className="w-3 h-3" /> 添加云盘 (交互式 OAuth / 图形化)
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  const found = RCLONE_OAUTH_AUTH_SNIPPETS.find((s) => s.id === oauthAuthProvider);
                  void copySnippet(found?.cmd || 'rclone authorize "drive"', 'rclone authorize 命令');
                }}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-sky-500/30 text-sky-400 hover:bg-sky-500/15 cursor-pointer"
              >
                <Copy className="w-3 h-3" /> 复制授权命令
              </button>
              {sessionExists && onOpenTerminal && (
                <button
                  type="button"
                  onClick={() => {
                    setActiveWizard(null);
                    onOpenTerminal();
                  }}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                >
                  <TerminalSquare className="w-3 h-3" /> 打开终端运行 rclone config
                </button>
              )}
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] text-slate-500">OAuth 授权指令快捷选择：</span>
            {RCLONE_OAUTH_AUTH_SNIPPETS.map((item) => (
              <button
                key={item.id}
                type="button"
                onClick={() => setOauthAuthProvider(item.id)}
                className={`px-2 py-0.5 rounded-md text-[11px] cursor-pointer ${
                  oauthAuthProvider === item.id
                    ? 'bg-sky-500/20 text-sky-400 font-semibold border border-sky-500/40'
                    : 'bg-slate-200/60 dark:bg-slate-800 text-slate-500 hover:text-slate-300'
                }`}
              >
                {item.label}
              </button>
            ))}
          </div>
          <p className="text-[11px] text-slate-600 dark:text-slate-400 leading-relaxed">
            推荐点击「可视化添加云盘」直接填写 OneDrive、Cloudflare R2、阿里云 OSS、腾讯云 COS、WebDAV / AList、B2、SFTP、MEGA、PikPak 等配置；或执行{' '}
            <code className="px-1 py-0.5 rounded bg-slate-900 text-sky-300 font-mono">
              {RCLONE_OAUTH_AUTH_SNIPPETS.find((s) => s.id === oauthAuthProvider)?.cmd || 'rclone authorize "drive"'}
            </code>
            ，再粘贴完整的 <code className="font-mono">[remote]</code> INI 配置区块。
          </p>
        </div>

        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label className="font-semibold">第 2 步：查看或编辑 rclone.conf</label>
            <div className="flex flex-wrap items-center gap-2">
              {(rcloneReady || nodeCfg?.node_rclone_config_set) && !clearRclone ? (
                <span className="text-emerald-400">当前节点已配置 rclone.conf</span>
              ) : (
                <span className="text-amber-400">当前节点尚未配置 rclone.conf</span>
              )}
              {sessionExists && (
                <button
                  type="button"
                  disabled={loadingRcloneConfig}
                  onClick={() => void loadNodeRcloneConfig(true)}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
                >
                  <RefreshCw className={`w-3 h-3 ${loadingRcloneConfig ? 'animate-spin' : ''}`} /> 重新读取
                </button>
              )}
              {rcloneConfigText.trim() !== '' && (
                <button
                  type="button"
                  onClick={() => void copySnippet(rcloneConfigText, 'rclone.conf 配置')}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-sky-500/30 text-sky-400 hover:bg-sky-500/15 cursor-pointer"
                >
                  <Copy className="w-3 h-3" /> 复制配置
                </button>
              )}
              <input
                ref={rcloneFileInputRef}
                type="file"
                accept=".conf,.txt,text/plain"
                className="hidden"
                onChange={handleRcloneFileChange}
              />
              <button
                type="button"
                onClick={() => rcloneFileInputRef.current?.click()}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <Upload className="w-3 h-3" /> 导入 .conf 文件
              </button>
            </div>
          </div>

          {loadingRcloneConfig && (
            <div className="rounded-lg border border-sky-500/30 bg-sky-500/10 px-3 py-1.5 text-[11px] text-sky-400 flex items-center gap-1.5">
              <Loader2 className="w-3.5 h-3.5 animate-spin" />
              正在从节点读取 rclone.conf...
            </div>
          )}
          {rcloneConfigLoadErr && (
            <div className="rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-1.5 text-[11px] text-amber-400">
              读取节点 rclone.conf 失败：{rcloneConfigLoadErr}
            </div>
          )}
          {rcloneConfigPath && (
            <div className="text-[11px] text-slate-500 dark:text-slate-400 font-mono truncate">
              文件路径：{rcloneConfigPath}
            </div>
          )}

          <textarea
            rows={10}
            value={rcloneConfigText}
            onChange={(e) => {
              const txt = e.target.value;
              setRcloneConfigText(txt);
              setRcloneConfigDirty(true);
              setClearRclone(false);
              setTestResult(null);
              const remotes = extractRcloneRemotes(txt);
              if (remotes.length > 0 && !driveDest.trim()) {
                setDriveDest(joinRcloneDest(remotes[0], activeRcloneSubpathPlaceholder));
              }
            }}
            placeholder={
              (rcloneReady || nodeCfg?.node_rclone_config_set)
                ? '正在加载节点 rclone.conf；也可以直接粘贴或修改完整配置内容'
                : '[onedrive]\ntype = onedrive\ndrive_type = personal\ntoken = {...}\n\n# 或 [gdrive] / [r2] / [alist] / [sftp] 等任意 rclone 远端配置'
            }
            spellCheck={false}
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-3 font-mono text-[11px]"
          />

          {rcloneConfigText.trim() !== '' && (
            extractRcloneRemotes(rcloneConfigText).length > 0 ? (
              <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                <span className="text-slate-500">已从粘贴内容识别远端：</span>
                {extractRcloneRemotes(rcloneConfigText).map((rem) => (
                  <span
                    key={rem}
                    className="px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-400 font-mono"
                  >
                    {rem}:
                  </span>
                ))}
              </div>
            ) : (
              <p className="text-[11px] text-amber-400">
                未识别到标准 [remote] 区块头，请确认粘贴了完整的 rclone.conf 配置（包含如 [gdrive]）。
              </p>
            )
          )}

          {(rcloneReady || nodeCfg?.node_rclone_config_set) && (
            <label className="mt-1 inline-flex items-center gap-1.5 text-rose-400 cursor-pointer">
              <input
                type="checkbox"
                checked={clearRclone}
                onChange={(e) => setClearRclone(e.target.checked)}
              />
              清除当前节点磁盘上的 rclone.conf
            </label>
          )}
        </div>
      </div>
    </Modal>

    {/* Google Drive 直连挂载向导弹窗 */}
    <Modal
      open={activeWizard === 'drive_mount' && effectiveSupportsDriveMount}
      onClose={() => setActiveWizard(null)}
      maxWidth="3xl"
      zIndexClass="z-[65]"
      closeOnBackdrop={false}
      icon={<HardDrive className="w-5 h-5 text-amber-400" />}
      title={`Google Drive 直连挂载向导 · ${nodeCfg?.node_name || session}`}
      subtitle={`将 Google Drive 直连挂载至固定根目录 ${DRIVE_MOUNT_ROOT}，完成后即可配置扩展输出目录`}
      footer={
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span
            className={`text-[11px] font-medium ${
              driveMounted ? 'text-emerald-500 dark:text-emerald-400' : 'text-amber-500 dark:text-amber-400'
            }`}
          >
            {driveMounted ? `${DRIVE_MOUNT_ROOT} 已挂载就绪` : `请先完成 ${DRIVE_MOUNT_ROOT} 直连挂载`}
          </span>
          <div className="flex items-center gap-2 ml-auto">
            <button
              type="button"
              onClick={() => setActiveWizard(null)}
              className="px-4 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              关闭
            </button>
            <button
              type="button"
              disabled={!driveMounted}
              onClick={() => setActiveWizard(null)}
              className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
            >
              完成并配置扩展目录
            </button>
          </div>
        </div>
      }
    >
      <div className="space-y-4 text-xs">
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-2.5 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <span className="text-slate-500">目标挂载根目录：</span>
            <code className="px-2 py-0.5 rounded bg-slate-200 dark:bg-slate-800 font-mono font-semibold">
              {DRIVE_MOUNT_ROOT}
            </code>
          </div>
          <span
            className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${
              driveMounted
                ? 'bg-emerald-500/15 text-emerald-500 dark:text-emerald-400'
                : 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
            }`}
          >
            {driveMounted ? '已挂载就绪' : '未挂载'}
          </span>
        </div>

        <p className="text-[11px] text-slate-600 dark:text-slate-400 leading-relaxed">
          请直接点击下方按钮，由本控台通过 CLI 将 Google Drive 挂载到当前设备{' '}
          <span className="font-mono text-slate-800 dark:text-slate-200">{session || '当前设备'}</span>
          （不要在浏览器 Colab scratchpad 网页手动挂载）。
        </p>

        {sessionExists ? (
          <DriveMountWidget
            session={session}
            mountPath={DRIVE_MOUNT_ROOT}
            mounted={driveMounted}
            onMounted={() => {
              setMountedInModal(true);
              onOverviewRefresh?.();
              scheduleDriveWizardAutoClose();
            }}
          />
        ) : (
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 p-3 text-[11px] text-slate-500 dark:text-slate-400">
            请先选择在线设备后再挂载，或执行：<code className="font-mono text-amber-700 dark:text-amber-300">colab drivemount -s {'<设备名>'} /content/drive</code>
          </div>
        )}

        {driveMounted && (
          <div className="rounded-xl border border-emerald-500/35 bg-emerald-500/10 p-3 text-[11px] text-emerald-600 dark:text-emerald-300">
            {DRIVE_MOUNT_ROOT} 已挂载就绪！正在自动返回节点配置卡片以配置扩展目录（例如 <code className="font-mono">/MyDrive/Jasna/output</code>）...
          </div>
        )}
      </div>
    </Modal>

    <RcloneRemoteManagerModal
      open={remoteManagerOpen}
      session={session}
      initialTab={remoteManagerInitialTab}
      onClose={() => setRemoteManagerOpen(false)}
      onUpdated={(updatedCfg, focusRemote) => {
        setRcloneConfigText(updatedCfg.content || '');
        setRcloneConfigDirty(false);
        setRcloneConfigLoaded(true);
        setClearRclone(false);
        const nextRemotes = (updatedCfg.remotes || []).map((r) => r.replace(/:+$/, ''));
        setNodeCfg((prev) =>
          prev
            ? {
                ...prev,
                node_rclone_config_set: nextRemotes.length > 0,
                rclone_config_set: nextRemotes.length > 0,
                rclone_remotes: nextRemotes,
              }
            : prev
        );
        if (focusRemote) {
          const clean = focusRemote.replace(/:+$/, '');
          setDriveDest(joinRcloneDest(clean, activeRcloneSubpathPlaceholder));
        } else if (!driveDest.trim() && nextRemotes[0]) {
          setDriveDest(joinRcloneDest(nextRemotes[0], activeRcloneSubpathPlaceholder));
        }
        onOverviewRefresh?.();
      }}
    />
    </>
  );
};
