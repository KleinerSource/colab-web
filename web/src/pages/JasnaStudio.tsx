import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  CloudUpload,
  Copy,
  Download,
  ExternalLink,
  Film,
  GripVertical,
  HardDrive,
  KeyRound,
  ListOrdered,
  Loader2,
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
  DriveMountState,
  HealthInfo,
  ManagedTask,
  TaskPoolSnapshot,
  JasnaConfigResponse,
  JasnaOverview,
  JasnaStreamMode,
  JasnaTaskLogs,
  JasnaTaskStatus,
  NavTab,
  SessionInfo,
  SessionJasnaConfigResponse,
  SessionJasnaConfigUpdate,
  StreamConnectionState,
  WizardSource,
} from '../types';
import { pushRoute } from '../utils/router';
import { getSessionRuntimeStats } from '../utils/runtime';
import { formatStorageCompactGB, formatStorageGB, summarizeDisks } from '../utils/storage';
import { formatSessionOptionLabel, getSessionKey, isAccountReadyForColab, ProviderBadge } from '../components/AccountBadge';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { PreflightPanel } from '../components/PreflightPanel';
import { useToast } from '../components/Toast';
import { VideoDownloadPanel } from '../components/VideoDownloadPanel';
import { JasnaTaskDetailModal } from '../components/JasnaTaskDetailModal';
import { JasnaCreateTaskModal } from '../components/JasnaCreateTaskModal';
import { JasnaTaskCenterPanel } from '../components/JasnaTaskCenterPanel';
import { JasnaBatchDeployModal } from '../components/JasnaBatchDeployModal';
import { TerminalModal, TerminalModalTarget } from '../components/TerminalModal';
import { TaskStageStepper } from '../components/TaskStageProgress';
import {
  ACTIVE_TASK_STAGES,
  formatBytes,
  formatGPUSummary,
  formatPctValue,
  formatTaskDuration,
  formatTaskTime,
  getTaskStageMeta,
  isMultiGPUCapableNode,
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
  taskPool?: TaskPoolSnapshot | null;
  onTaskPoolChange?: (snap: TaskPoolSnapshot) => void;
  onSelectSession?: (session: string) => void;
  onOpenWizard: (source?: WizardSource) => void;
  onOpenCreateColab?: () => void;
  onNavigate: (tab: NavTab) => void;
  onOpenTerminal: (session: string, tabId: string, title: string) => void;
}

const DOWNLOAD_STAGE_META: Record<string, { label: string; cls: string }> = {
  queued: { label: '启动中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  downloading: { label: '下载中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  succeeded: { label: '全部完成', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  partial: { label: '部分失败', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-600/25 text-slate-300 border-slate-600/40' },
};

const DOWNLOAD_ITEM_STAGE_META: Record<string, { label: string; cls: string }> = {
  pending: { label: '排队', cls: 'bg-slate-700/40 text-slate-400 border-slate-700/60' },
  downloading: { label: '下载中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  succeeded: { label: '完成', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-600/25 text-slate-300 border-slate-600/40' },
};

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
  taskPool,
  onTaskPoolChange,
  onSelectSession,
  onOpenWizard,
  onOpenCreateColab,
  onNavigate,
  onOpenTerminal,
}) => {
  const { pushToast } = useToast();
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
  const [autoPoll, setAutoPoll] = useState(true);
  const [streamMode, setStreamMode] = useState<JasnaStreamMode | null>(null);
  const [streamState, setStreamState] = useState<StreamConnectionState>('connecting');

  const [downloadBatches, setDownloadBatches] = useState<DownloadBatchStatus[]>([]);
  const [expandedDownloads, setExpandedDownloads] = useState<Record<string, boolean>>({});
  const [historyFilter, setHistoryFilter] = useState<'all' | 'inference' | 'download'>('all');
  const [tmuxExpanded, setTmuxExpanded] = useState(false);
  const [terminalModalTarget, setTerminalModalTarget] = useState<TerminalModalTarget | null>(null);

  // Modals state
  const [workspaceMode, setWorkspaceMode] = useState<'center' | 'node'>('center');
  const [localTaskPool, setLocalTaskPool] = useState<TaskPoolSnapshot | null>(null);
  const [loadingTaskPool, setLoadingTaskPool] = useState(false);
  const [busyPoolTaskId, setBusyPoolTaskId] = useState('');
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [createModalPresetId, setCreateModalPresetId] = useState<string | null>(null);
  const [createModalGpuIndex, setCreateModalGpuIndex] = useState<string>('');
  const [detailTaskId, setDetailTaskId] = useState<string>('');
  const [detailManagedTaskId, setDetailManagedTaskId] = useState<string>('');
  const [cloneManagedTask, setCloneManagedTask] = useState<ManagedTask | null>(null);
  const [editManagedTask, setEditManagedTask] = useState<ManagedTask | null>(null);
  const [downloadModalOpen, setDownloadModalOpen] = useState(false);
  const [cfgModalOpen, setCfgModalOpen] = useState(false);
  const [batchDeployOpen, setBatchDeployOpen] = useState(false);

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
  const terminalModalSessionExists = Boolean(
    terminalModalTarget && manageableSessions.some((s) => getSessionKey(s) === terminalModalTarget.session)
  );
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
    () => (hasRuntimeLimit ? getSessionRuntimeStats(selectedSessInfo?.created_at, nowMs, runtimeAlertIntervalHours) : null),
    [hasRuntimeLimit, selectedSessInfo?.created_at, nowMs, runtimeAlertIntervalHours]
  );
  const [preflightOpen, setPreflightOpen] = useState(false);
  const lastInitialRef = useRef<string | undefined>(undefined);

  // Task actions & confirmations
  const [deploying, setDeploying] = useState(false);
  const [upgradingWorker, setUpgradingWorker] = useState(false);
  const [confirmUpdateOpen, setConfirmUpdateOpen] = useState(false);
  const [confirmCancelTask, setConfirmCancelTask] = useState<JasnaTaskStatus | null>(null);
  const [cancellingTaskId, setCancellingTaskId] = useState<string>('');
  const [confirmCancelDownload, setConfirmCancelDownload] = useState<DownloadBatchStatus | null>(null);
  const [cancellingDownloadId, setCancellingDownloadId] = useState<string>('');
  const [confirmDeleteRecord, setConfirmDeleteRecord] = useState<
    { kind: 'inference'; task: JasnaTaskStatus } | { kind: 'download'; batch: DownloadBatchStatus } | null
  >(null);
  const [deletingRecordKey, setDeletingRecordKey] = useState<string>('');
  const [resumingTaskId, setResumingTaskId] = useState<string>('');
  const [startingTaskId, setStartingTaskId] = useState<string>('');
  const [activating, setActivating] = useState(false);
  const [inlineLicenseCode, setInlineLicenseCode] = useState('');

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

  const fetchTaskPool = useCallback(
    async (silent = false) => {
      if (!silent) setLoadingTaskPool(true);
      try {
        const snap = await api.listManagedTasks();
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
    if (!visible || taskPool) return;
    void fetchTaskPool(true);
  }, [visible, taskPool, fetchTaskPool]);

  useEffect(() => {
    setOverview(null);
    setSessionCfgMeta(null);
    setDownloadBatches([]);
    setDetailTaskId('');
    setConfirmDeleteRecord(null);
    setExpandedDownloads({});
    setOptimisticQueueOrder(null);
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
    if (!visible || !autoPoll || !session || !sessionExists) {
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
  }, [visible, autoPoll, session, sessionExists]);

  useEffect(() => {
    if (!visible || !autoPoll || !session || !sessionExists || streamState !== 'fallback' || streamMode?.transport === 'poll-fallback') {
      return;
    }
    const timer = window.setInterval(() => {
      if (!dragTaskIdRef.current) {
        void fetchOverview(true);
      }
      void fetchDownloads(true);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [visible, autoPoll, session, sessionExists, streamState, streamMode?.transport, fetchOverview, fetchDownloads]);

  const fetchLogs = useCallback(
    async (
      targetId: string,
      kind: 'task' | 'download' | 'managed' = 'task',
      silent = false
    ) => {
      if (!targetId) return;
      if (kind !== 'managed' && (!session || !sessionExists)) return;
      if (!silent) setLoadingLogs(true);
      try {
        if (kind === 'managed') {
          const res = await api.managedTaskLogs(targetId, 300);
          setLogsData(res);
        } else if (kind === 'download') {
          const res = await api.downloadLogs(session, targetId, 300);
          setLogsData({
            task_id: res.batch_id,
            tmux_alive: res.tmux_alive,
            stage: res.stage,
            progress: 0,
            log_text: res.log_text,
            pane_text: res.pane_text,
          });
        } else {
          const res = await api.jasnaTaskLogs(session, targetId, 300);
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
    [session, sessionExists, pushToast]
  );

  useEffect(() => {
    if (!visible || !logsOpen || !logsTargetId) return;
    if (logsKind === 'managed') {
      setLoadingLogs(true);
      return subscribeManagedTaskLogsStream(logsTargetId, 300, {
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
    const unsub = subscribeJasnaLogsStream(session, logsTargetId, logsKind, 300, {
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
  }, [visible, logsOpen, logsTargetId, logsKind, session, sessionExists]);

  // Derived task lists
  const activeTasks = useMemo(
    () => (overview?.tasks || []).filter((t) => ACTIVE_TASK_STAGES.has(t.stage)),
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
  const isLegacyMigration = Boolean(
    overview?.env.control_mode === 'hybrid' || (overview?.env.legacy_waiting_tasks?.length || 0) > 0
  );
  const workerUpgradeLabel = isLegacyMigration ? '升级为 Worker' : '升级 Worker';
  const anyActiveWork =
    hasRunningTasks ||
    (overview?.env.active_slots || 0) > 0 ||
    overview?.env.install_locked ||
    overview?.deploy?.stage === 'deploying' ||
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

  const currentLogId =
    logsTargetId ||
    overview?.active_task?.id ||
    (overview?.deploy?.stage === 'deploying' ? 'deploy' : overview?.tasks?.[0]?.id || 'deploy');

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
    setLogsKind('task');
    setLogsTargetId(id);
    setLogsOpen(true);
  };

  const openDownloadLogs = (batchId: string) => {
    if (!batchId) return;
    setLogsKind('download');
    setLogsTargetId(batchId);
    setLogsData(null);
    setLogsOpen(true);
  };

  const openManagedLogs = (taskId: string) => {
    if (!taskId) return;
    setLogsKind('managed');
    setLogsTargetId(taskId);
    setLogsData(null);
    setLogsOpen(true);
  };

  const openCreateModal = (presetId: string | null = null, gpuIdx = '') => {
    setCloneManagedTask(null);
    setEditManagedTask(null);
    setCreateModalPresetId(presetId);
    setCreateModalGpuIndex(gpuIdx);
    setCreateModalOpen(true);
  };

  const openCloneManagedModal = (mt: ManagedTask) => {
    setEditManagedTask(null);
    setCloneManagedTask(mt);
    setCreateModalOpen(true);
  };

  const openEditManagedModal = (mt: ManagedTask) => {
    setCloneManagedTask(null);
    setEditManagedTask(mt);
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
    void runManagedAction(
      mt.id,
      '立即派发失败',
      () => api.dispatchNowManagedTask(mt.id, targetNode ? { target_node: targetNode } : {}),
      '已触发派发'
    );
  };

  const handleCancelManagedTask = (mt: ManagedTask) => {
    void runManagedAction(mt.id, '取消/停止任务失败', () => api.cancelManagedTask(mt.id), '已发送取消/停止指令');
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

  const handleDeleteManagedTask = (mt: ManagedTask) => {
    if (!window.confirm(`确认删除任务「${mt.title || mt.id}」的本地记录？`)) return;
    if (detailManagedTaskId === mt.id) {
      setDetailManagedTaskId('');
    }
    void runManagedAction(mt.id, '删除任务记录失败', () => api.deleteManagedTask(mt.id), '已删除记录');
  };

  const handleDeploy = async (update = false) => {
    if (!session || !sessionExists) return;
    if (update && anyActiveWork) {
      pushToast({
        type: 'error',
        title: '无法更新 Jasna 版本',
        detail: '当前设备有正在运行的任务或下载，请等待全部完成后再更新',
      });
      return;
    }
    setDeploying(true);
    try {
      const res = await api.jasnaDeploy(session, { update });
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
      pushToast({
        type: 'success',
        title: update ? '已启动后台更新 Jasna' : '已启动一键部署 Jasna LTX',
        detail: '正在远端持久化 tmux 会话中执行安装、驱动绑定与 NVENC 检测',
      });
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

  const handleUpgradeWorker = async () => {
    if (!session || !sessionExists) return;
    if (anyActiveWork) {
      pushToast({
        type: 'error',
        title: isLegacyMigration ? '无法升级为 Worker 控制' : '无法升级 Worker',
        detail: '当前设备有正在运行的任务，为避免运行中的 Jasna 任务失控或损毁，请等待任务完成后再升级',
      });
      return;
    }
    setUpgradingWorker(true);
    try {
      const res = await api.jasnaUpgradeWorker(session);
      pushToast({
        type: 'success',
        title: isLegacyMigration ? '已安全升级为 Worker 控制' : 'Worker 已升级至最新版本',
        detail: res.message || `Worker v${res.worker_version}`,
      });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: isLegacyMigration ? '升级迁移失败' : '升级 Worker 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setUpgradingWorker(false);
    }
  };

  const handleActivateNow = async () => {
    if (!session || !sessionExists) return;
    const code = inlineLicenseCode.trim();
    if (!code) {
      pushToast({ type: 'error', title: '请输入 Jasna 激活码' });
      return;
    }
    setActivating(true);
    try {
      await api.jasnaActivate(session, code);
      setInlineLicenseCode('');
      pushToast({
        type: 'success',
        title: 'Jasna 在线激活成功',
        detail: '激活状态已保存在目标设备，本地已自动清除激活码',
      });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '在线激活失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setActivating(false);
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

  const handleCancelTask = (task: JasnaTaskStatus) => {
    setConfirmCancelTask(task);
  };

  const executeCancelTask = async (task: JasnaTaskStatus) => {
    if (!session) return;
    setCancellingTaskId(task.id);
    try {
      await api.jasnaCancelTask(session, task.id);
      setConfirmCancelTask(null);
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

  const moveWaitingTaskBy = (taskId: string, delta: -1 | 1) => {
    if (reorderingQueue) return;
    const ids = waitingTasks.map((t) => t.id);
    const idx = ids.indexOf(taskId);
    const target = idx + delta;
    if (idx < 0 || target < 0 || target >= ids.length) return;
    const next = [...ids];
    [next[idx], next[target]] = [next[target], next[idx]];
    void commitWaitingOrder(next);
  };

  const renderWaitingCardContent = (wt: JasnaTaskStatus, idx: number, isOverlay = false) => {
    const targetLabel = summarizeTaskTarget(wt);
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
            <span className="px-1.5 py-0.2 rounded bg-amber-500/20 text-amber-400 font-mono text-[10px] font-bold">
              #{idx + 1}
            </span>
            <span className="font-mono text-[11px] font-semibold text-slate-300 truncate">
              {wt.id}
            </span>
            {supportsMultiGPU && (wt.gpu_index || hasMultiGPU) && (
              <span className="px-1.5 py-0.2 rounded bg-violet-500/15 text-violet-400 border border-violet-500/30 font-mono text-[10px] shrink-0">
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

        <div className="space-y-0.5">
          <div className="text-sm font-bold truncate">{wt.model_label || wt.model}</div>
          <div className="text-[11px] font-mono text-slate-400 truncate" title={targetLabel}>
            {targetLabel}
          </div>
        </div>

        <div className="flex items-center justify-between gap-2 pt-1 border-t border-slate-200/70 dark:border-slate-800/80 text-[11px]">
          <span className="font-mono text-slate-500 truncate">
            入队 {formatTaskTime(wt.queued_at || wt.created_at)}
          </span>
          <div
            className={`flex items-center gap-1 shrink-0 ${isOverlay ? 'pointer-events-none' : ''}`}
            onClick={(e) => e.stopPropagation()}
          >
            {waitingTasks.length > 1 && (
              <>
                <button
                  type="button"
                  disabled={idx === 0 || reorderingQueue}
                  onClick={() => moveWaitingTaskBy(wt.id, -1)}
                  className="p-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-30 cursor-pointer"
                  title="前移一位"
                >
                  <ArrowUp className="w-3 h-3" />
                </button>
                <button
                  type="button"
                  disabled={idx === waitingTasks.length - 1 || reorderingQueue}
                  onClick={() => moveWaitingTaskBy(wt.id, 1)}
                  className="p-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-30 cursor-pointer"
                  title="后移一位"
                >
                  <ArrowDown className="w-3 h-3" />
                </button>
              </>
            )}
            <button
              type="button"
              disabled={startingTaskId === wt.id || concurrencyFull}
              onClick={() => void handleStartTask(wt)}
              title={
                concurrencyFull
                  ? `已达最高并发上限 (${activeTaskCount}/${maxConcurrent})`
                  : '立即并行执行'
              }
              className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer font-semibold"
            >
              {startingTaskId === wt.id ? (
                <Loader2 className="w-3 h-3 animate-spin" />
              ) : (
                <Play className="w-3 h-3 fill-current" />
              )}
              并行
            </button>
            <button
              type="button"
              disabled={cancellingTaskId === wt.id}
              onClick={() => handleCancelTask(wt)}
              className="px-2 py-0.5 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
            >
              取消
            </button>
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

  const executeCancelDownload = async (batch: DownloadBatchStatus) => {
    if (!session) return;
    setCancellingDownloadId(batch.id);
    try {
      await api.cancelDownload(session, batch.id);
      setConfirmCancelDownload(null);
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
        setConfirmDeleteRecord(null);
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
        setConfirmDeleteRecord(null);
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
    <div className="space-y-4 sm:space-y-5 max-w-7xl mx-auto">
      {/* Header Toolbar */}
      <div className="space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="min-w-0">
            <h2 className="text-base sm:text-lg font-bold flex items-center gap-2">
              <Film className="w-5 h-5 text-emerald-400 shrink-0" /> Jasna LTX 视频修复控制台
            </h2>
            <p className="text-xs text-slate-500">
              {workspaceMode === 'center'
                ? '本地持久化中央任务池、智能节点分配与跨设备并行调度'
                : 'GPU 遥测、多卡片并发监控与节点环境管理'}
            </p>
          </div>

          {/* Mode Switcher (pinned on top-right) */}
          <div className="inline-flex shrink-0 ml-auto rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-100/70 dark:bg-slate-900 p-0.5 text-xs">
            <button
              type="button"
              onClick={() => setWorkspaceMode('center')}
              className={`px-3 py-1.5 rounded-lg font-medium cursor-pointer transition-colors ${
                workspaceMode === 'center'
                  ? 'bg-emerald-600 text-white shadow-sm'
                  : 'text-slate-600 dark:text-slate-300 hover:text-slate-900 dark:hover:text-white'
              }`}
            >
              多节点任务中心
            </button>
            <button
              type="button"
              onClick={() => setWorkspaceMode('node')}
              className={`px-3 py-1.5 rounded-lg font-medium cursor-pointer transition-colors ${
                workspaceMode === 'node'
                  ? 'bg-emerald-600 text-white shadow-sm'
                  : 'text-slate-600 dark:text-slate-300 hover:text-slate-900 dark:hover:text-white'
              }`}
            >
              节点环境管理
            </button>
          </div>
        </div>

        {workspaceMode === 'node' && (
          <div className="flex flex-wrap items-center justify-between gap-2">
            {sessionExists && (
              <div className="w-full sm:w-auto flex flex-wrap items-center gap-2">
                <select
                  value={session}
                  onChange={(e) => selectNodeSession(e.target.value)}
                  className="w-full sm:w-auto rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 text-xs"
                >
                  {manageableSessions.map((s) => {
                    const key = getSessionKey(s);
                    return (
                      <option key={key} value={key}>
                        {formatSessionOptionLabel(s, manageableSessions)}
                      </option>
                    );
                  })}
                </select>

                <label className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={autoPoll}
                    onChange={(e) => setAutoPoll(e.target.checked)}
                    className="accent-emerald-500"
                  />
                  <span>自动监听</span>
                </label>
              </div>
            )}

            <div className="flex flex-wrap items-center gap-2 ml-auto">
              {sessionExists && (
                <button
                  type="button"
                  onClick={() => {
                    void fetchOverview(false, true);
                    void fetchDownloads(false, true);
                  }}
                  disabled={loadingOverview}
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
                >
                  <RefreshCw className={`w-3.5 h-3.5 ${loadingOverview ? 'animate-spin' : ''}`} />
                  刷新状态
                </button>
              )}

              <button
                type="button"
                disabled={!sessionExists}
                title={!sessionExists ? '请先选择在线节点' : '配置当前节点的 Jasna、路径与上传凭证'}
                onClick={() => setCfgModalOpen(true)}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-100 cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
              >
                <Settings2 className="w-3.5 h-3.5 text-amber-400" />
                凭证与配置
              </button>

              {sessionExists && (
                <button
                  type="button"
                  onClick={() => setPreflightOpen(true)}
                  className={`inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border cursor-pointer ${
                    preflightOpen
                      ? 'border-sky-500 bg-sky-500/20 text-sky-400'
                      : 'border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-sky-400'
                  }`}
                >
                  <ShieldCheck className="w-3.5 h-3.5" />
                  环境预检
                </button>
              )}

              {sessionExists && (
                <button
                  type="button"
                  onClick={() => setDownloadModalOpen(true)}
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-sky-500/40 bg-sky-500/10 text-sky-400 hover:bg-sky-500/20 cursor-pointer"
                >
                  <Download className="w-3.5 h-3.5" />
                  批量下载
                  {activeDownloadCount > 0 && (
                    <span className="px-1.5 py-0.2 rounded-full bg-sky-500 text-slate-950 text-[10px] font-bold">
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
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs border border-amber-500/40 bg-amber-500/10 text-amber-300 hover:bg-amber-500/20 cursor-pointer"
                >
                  <Unplug className="w-3.5 h-3.5" />
                  SSH 释放 ({overview.ssh_channels})
                </button>
              )}

              {sessionExists && (
                !initialProbing && !jasnaReady && overview?.deploy?.stage !== 'deploying' ? (
                  <>
                    <button
                      type="button"
                      onClick={() => void handleDeploy(false)}
                      disabled={deploying || loadingOverview}
                      className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-bold bg-amber-500 hover:bg-amber-400 text-slate-950 shadow-sm disabled:opacity-50 cursor-pointer"
                    >
                      {deploying ? <Loader2 className="w-4 h-4 animate-spin" /> : <Rocket className="w-4 h-4" />}
                      一键部署 Jasna LTX
                    </button>
                    <button
                      type="button"
                      disabled
                      title="请先在当前节点完成 Jasna LTX 环境部署"
                      className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 text-slate-400 opacity-50 cursor-not-allowed"
                    >
                      <Plus className="w-3.5 h-3.5" />
                      新建任务
                    </button>
                  </>
                ) : (
                  <button
                    type="button"
                    onClick={() => openCreateModal(null)}
                    disabled={initialProbing || !jasnaReady}
                    title={
                      initialProbing
                        ? '正在检测设备环境，请稍候...'
                        : !jasnaReady
                        ? '正在部署或尚未完成 Jasna 环境部署'
                        : undefined
                    }
                    className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-bold bg-emerald-500 hover:bg-emerald-400 text-slate-950 shadow-sm disabled:opacity-50 disabled:cursor-not-allowed cursor-pointer"
                  >
                    <Plus className="w-4 h-4" />
                    新建任务
                  </button>
                )
              )}
            </div>
          </div>
        )}
      </div>

      {workspaceMode === 'center' ? (
        <JasnaTaskCenterPanel
          taskPool={effectiveTaskPool}
          sessions={manageableSessions}
          loading={loadingTaskPool}
          busyTaskId={busyPoolTaskId}
          onRefresh={() => void fetchTaskPool(false)}
          onOpenCreate={() => openCreateModal(null)}
          onOpenBatchDeploy={() => setBatchDeployOpen(true)}
          onOpenNodeManage={(nodeKey) => selectNodeSession(nodeKey, true)}
          onSelectTask={(mt) => setDetailManagedTaskId(mt.id)}
          onOpenLogs={(id) => openManagedLogs(id)}
          onEditTask={openEditManagedModal}
          onCloneTask={openCloneManagedModal}
          onReorderTasks={handleReorderManagedTasks}
          onPauseTask={handlePauseManagedTask}
          onUnpauseTask={handleUnpauseManagedTask}
          onDispatchNow={handleDispatchNowManagedTask}
          onCancelTask={handleCancelManagedTask}
          onRetryTask={handleRetryManagedTask}
          onConfirmTask={handleConfirmManagedTask}
          onDeleteTask={handleDeleteManagedTask}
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
                      : overview?.deploy?.stage === 'deploying'
                      ? 'bg-amber-500/15 text-amber-400'
                      : hasRunningTasks
                      ? 'bg-emerald-500/15 text-emerald-500'
                      : !overview?.env.jasna_installed
                      ? 'bg-rose-500/15 text-rose-400'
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
                  ) : overview?.deploy?.stage === 'deploying' ? (
                    '部署中'
                  ) : hasRunningTasks ? (
                    `运行中 ${activeTaskCount}/${maxConcurrent}`
                  ) : !overview?.env.jasna_installed ? (
                    '未部署 Jasna'
                  ) : !overview?.env.activated ? (
                    '未激活'
                  ) : (
                    '在线就绪'
                  )}
                </span>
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
                <button
                  type="button"
                  onClick={() => onOpenTerminal(session, 'term-1', `终端-${session}`)}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] font-medium cursor-pointer"
                >
                  <TerminalSquare className="w-3 h-3 text-emerald-400" /> 终端
                </button>
                {initialProbing ? (
                  <button
                    type="button"
                    disabled
                    title="正在探测设备是否已安装 Jasna 环境，检测完成前已禁用部署操作"
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium border border-slate-300 dark:border-slate-700 text-slate-400 opacity-60 cursor-not-allowed"
                  >
                    <Loader2 className="w-3 h-3 animate-spin" /> 环境检测中...
                  </button>
                ) : overview?.deploy?.stage === 'deploying' ? (
                  <button
                    type="button"
                    onClick={() => openTaskLogs('deploy')}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium bg-amber-500/15 text-amber-400 cursor-pointer"
                  >
                    <Loader2 className="w-3 h-3 animate-spin" /> 部署日志 ({overview.deploy.step || '安装中'})
                  </button>
                ) : (
                  <>
                    {(overview?.env.worker_upgrade_pending || isLegacyMigration) && (
                      <button
                        type="button"
                        onClick={() => void handleUpgradeWorker()}
                        disabled={upgradingWorker || anyActiveWork || loadingOverview}
                        title={
                          anyActiveWork
                            ? isLegacyMigration
                              ? '当前有任务正在执行，等待全部完成后可安全升级为纯 Worker 控制'
                              : '当前有任务正在执行，等待全部完成后可升级 Worker 至最新版本'
                            : isLegacyMigration
                            ? '在空闲状态下安全迁移遗留脚本任务并升级为纯 Worker 控制模式'
                            : overview?.env.worker_upgrade_blocked_reason || '更新远端 colab-worker 程序至最新版本'
                        }
                        className="inline-flex items-center gap-1 px-2.5 py-1.5 sm:px-2 sm:py-1 rounded-lg text-[11px] font-medium bg-indigo-500/15 text-indigo-400 border border-indigo-500/30 hover:bg-indigo-500/25 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                      >
                        {upgradingWorker && <Loader2 className="w-3 h-3 animate-spin" />}
                        {workerUpgradeLabel}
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
                        onClick={() => setConfirmUpdateOpen(true)}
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
              </div>
            </div>

            {/* Single Unified Compact Metric Strip + Environment Badges */}
            <div className="rounded-xl bg-slate-50 dark:bg-slate-950/70 border border-slate-200 dark:border-slate-800 px-3 py-2 space-y-2">
              <div className={`grid grid-cols-2 sm:grid-cols-3 ${runtimeStats ? 'lg:grid-cols-6' : 'lg:grid-cols-5'} gap-x-3 gap-y-2`}>
                {/* GPU Utilization */}
                <div className="min-w-0 space-y-1">
                  <div className="flex items-center justify-between gap-1 text-[11px]">
                    <span className="text-slate-500 shrink-0">GPU</span>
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
                    <span className="text-slate-500 shrink-0">显存</span>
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
                  title={cpuCores > 0 ? `CPU ${cpuCores} 核 · 当前负载 ${cpuPct}%` : 'CPU 使用率'}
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
                <div
                  className={`min-w-0 space-y-1 ${runtimeStats ? '' : 'col-span-2 sm:col-span-1'}`}
                  title={
                    hasMultiDisk
                      ? diskSummary.disks
                          .map(
                            (d) =>
                              `${d.mount_point}${d.is_primary ? ' (工作盘)' : ''}: 已用 ${formatStorageGB(d.used_gb)} / ${formatStorageGB(d.total_gb)}, 剩 ${formatStorageGB(d.free_gb)}`
                          )
                          .join('\n')
                      : tileDiskTotalGB > 0
                      ? `已用 ${formatStorageGB(tileDiskUsedGB)} / 总计 ${formatStorageGB(tileDiskTotalGB)} · 剩余可用 ${formatStorageGB(tileDiskFreeGB)}`
                      : `剩余可用 ${formatStorageGB(tileDiskFreeGB)}`
                  }
                >
                  <div className="flex items-center justify-between gap-1 text-[11px]">
                    <span className="text-slate-500 shrink-0">
                      {hasMultiDisk ? `硬盘 (${diskSummary.count}块)` : '硬盘'}
                    </span>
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
                </div>

                {/* Remaining Runtime */}
                {runtimeStats && (
                  <div
                    className="min-w-0 space-y-1"
                    title={`剩余可用 ${runtimeStats.remainingText}（预计 ${runtimeStats.expiresAtText} 回收）`}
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

              {hasMultiDisk && (
                <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2 pt-1.5 border-t border-slate-200/60 dark:border-slate-800/70">
                  {diskSummary.disks.map((d) => {
                    const pct = d.total_gb > 0 ? Math.min(100, Math.round((d.used_gb / d.total_gb) * 100)) : 0;
                    const low = pct >= 85 || (d.free_gb > 0 && d.free_gb < 10);
                    return (
                      <div
                        key={d.mount_point}
                        className="min-w-0 space-y-1"
                        title={[d.device, d.fs_type, `已用 ${formatStorageGB(d.used_gb)} / 总计 ${formatStorageGB(d.total_gb)} · 剩 ${formatStorageGB(d.free_gb)}`].filter(Boolean).join(' · ')}
                      >
                        <div className="flex items-center justify-between gap-1.5 text-[11px]">
                          <span className="inline-flex items-center gap-1 min-w-0">
                            <HardDrive className="w-3 h-3 text-slate-400 shrink-0" />
                            <code className="font-mono text-slate-600 dark:text-slate-300 truncate">{d.mount_point}</code>
                            {d.is_primary ? (
                              <span className="px-1 rounded bg-amber-500/15 text-amber-500 text-[10px] shrink-0">工作盘</span>
                            ) : d.mount_point === '/' ? (
                              <span className="px-1 rounded bg-slate-500/15 text-slate-400 text-[10px] shrink-0">系统盘</span>
                            ) : null}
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
                      </div>
                    );
                  })}
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 pt-1.5 border-t border-slate-200/60 dark:border-slate-800/70 text-[11px]">
                <div className="flex flex-wrap items-center gap-1.5">
                  {overview?.env && (
                    <span
                      className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium ${
                        overview.env.worker_upgrade_pending || overview.env.control_mode === 'hybrid'
                          ? 'bg-amber-500/15 text-amber-400'
                          : 'bg-emerald-500/15 text-emerald-400'
                      }`}
                      title={
                        overview.env.worker_upgrade_blocked_reason ||
                        (overview.env.control_mode === 'hybrid'
                          ? '当前设备存在旧脚本任务，正以兼容模式运行，空闲后可升级为纯 Worker'
                          : `原生 Worker 直控模式${overview.env.worker_version ? ` (v${overview.env.worker_version})` : ''}`)
                      }
                    >
                      {overview.env.worker_upgrade_pending
                        ? overview.env.worker_upgrade_mandatory
                          ? 'Worker 需强制升级'
                          : 'Worker 待升级'
                        : overview.env.control_mode === 'hybrid'
                        ? '兼容模式（旧脚本任务）'
                        : overview.env.worker_version
                        ? /^worker\b/i.test(overview.env.worker_version)
                          ? overview.env.worker_version
                          : `Worker ${overview.env.worker_version.replace(/^v/i, '')}`
                        : 'Worker 就绪'}
                    </span>
                  )}
                  <span
                    className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium ${
                      initialProbing
                        ? 'bg-slate-700/40 text-slate-400'
                        : overview?.env.jasna_installed && overview?.env.activated
                        ? 'bg-emerald-500/15 text-emerald-400'
                        : 'bg-amber-500/15 text-amber-400'
                    }`}
                  >
                    {initialProbing ? (
                      <>
                        <Loader2 className="w-3 h-3 animate-spin" />
                        Jasna 检测中...
                      </>
                    ) : overview?.env.jasna_installed ? (
                      (() => {
                        const rawVer = (overview.env.jasna_version || '').trim();
                        const baseLabel = rawVer
                          ? /^jasna\b/i.test(rawVer)
                            ? rawVer
                            : `Jasna ${rawVer}`
                          : 'Jasna 已部署';
                        return overview.env.activated ? (
                          <>
                            <CheckCircle2 className="w-3 h-3" /> {baseLabel} · 已激活
                          </>
                        ) : (
                          <>
                            <KeyRound className="w-3 h-3" /> {baseLabel} · 待激活
                          </>
                        );
                      })()
                    ) : (
                      <>
                        <Download className="w-3 h-3" /> Jasna 未部署
                      </>
                    )}
                  </span>
                  {(() => {
                    const effectiveNodeUploadMode = sessionCfgMeta?.effective.upload_mode || cfgMeta?.config.upload_mode;
                    return (
                      <button
                        type="button"
                        onClick={() => setCfgModalOpen(true)}
                        title={
                          supportsDriveMount
                            ? '点击配置当前 Colab 节点 Jasna 参数、Google Drive (/content/drive) 与 rclone'
                            : '点击配置当前节点 Jasna 参数、目录路径与 rclone 凭证'
                        }
                        className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium cursor-pointer transition-colors ${
                          initialProbing
                            ? 'bg-slate-700/40 text-slate-400 hover:bg-slate-700/60'
                            : overview?.env.rclone_configured ||
                              (supportsDriveMount && overview?.env.drive_mounted) ||
                              effectiveNodeUploadMode === 'none' ||
                              effectiveNodeUploadMode === 'local_dir'
                            ? 'bg-emerald-500/15 text-emerald-400 hover:bg-emerald-500/25'
                            : 'bg-amber-500/15 text-amber-400 hover:bg-amber-500/25'
                        }`}
                      >
                        {initialProbing
                          ? '传输检测中...'
                          : overview?.env.rclone_configured
                          ? 'rclone 就绪'
                          : supportsDriveMount && overview?.env.drive_mounted
                          ? 'Drive 已挂载'
                          : effectiveNodeUploadMode === 'local_dir'
                          ? '本地目录归档'
                          : effectiveNodeUploadMode === 'none'
                          ? '本地保留 (不上传)'
                          : '上传未配置'}
                      </button>
                    );
                  })()}
                </div>
                <div className="flex flex-wrap items-center gap-1.5 ml-auto">
                  {waitingTaskCount > 0 && (
                    <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full leading-4 font-medium font-mono bg-amber-500/15 text-amber-400">
                      等待 {waitingTaskCount}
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
                                className={`px-1.5 py-0.2 rounded-full text-[10px] font-medium shrink-0 ${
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
                              disabled={!overview?.env.jasna_installed}
                              onClick={() => openCreateModal(null, gpuIdxStr)}
                              className="px-1.5 py-0.5 rounded border border-emerald-500/35 text-emerald-400 hover:bg-emerald-500/15 disabled:opacity-40 text-[10px] font-medium shrink-0 cursor-pointer"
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
                              <div className="flex justify-between text-[10px] font-mono">
                                <span className="text-slate-500">负载</span>
                                <span className="text-emerald-400">{cardUtilPct}%</span>
                              </div>
                              <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                                <div className="h-full rounded-full bg-emerald-500" style={{ width: `${cardUtilPct}%` }} />
                              </div>
                            </div>
                            <div className="space-y-0.5">
                              <div className="flex justify-between text-[10px] font-mono">
                                <span className="text-slate-500">显存</span>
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

            {overview?.env.jasna_installed && !overview?.env.activated && (
              <div className="flex items-center gap-1.5">
                <input
                  type="password"
                  value={inlineLicenseCode}
                  onChange={(e) => setInlineLicenseCode(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      void handleActivateNow();
                    }
                  }}
                  placeholder="输入激活码 (--online)"
                  className="flex-1 min-w-0 max-w-xs rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1 text-[11px] font-mono"
                />
                <button
                  type="button"
                  onClick={() => void handleActivateNow()}
                  disabled={activating || !inlineLicenseCode.trim()}
                  className="px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 text-[11px] font-semibold disabled:opacity-40 shrink-0 cursor-pointer"
                >
                  {activating ? '激活中...' : '激活'}
                </button>
              </div>
            )}

            {overview?.deploy?.stage === 'deploying' && (
              <div className="space-y-1 pt-0.5">
                <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                  {(overview.deploy.progress || 0) <= 0 ? (
                    <div className="h-full w-1/3 rounded-full bg-amber-500" />
                  ) : (
                    <div
                      className="h-full rounded-full bg-amber-500 transition-all duration-500"
                      style={{ width: `${Math.min(100, Math.round(overview.deploy.progress))}%` }}
                    />
                  )}
                </div>
                <div className="flex items-center justify-between gap-2 text-[11px] text-slate-500 font-mono">
                  <span className="truncate">{overview.deploy.progress_text || overview.deploy.step || '正在部署...'}</span>
                  <span className="text-amber-500 font-semibold shrink-0">
                    {(overview.deploy.progress || 0) > 0 ? `${Math.round(overview.deploy.progress)}%` : '部署中'}
                  </span>
                </div>
              </div>
            )}

            {overview?.deploy?.needs_confirm && (
              <div className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-2 flex items-center justify-between gap-2 text-xs">
                <span className="text-amber-300 truncate">{overview.deploy.confirm_prompt}</span>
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

          {!initialProbing && !jasnaReady && overview?.deploy?.stage !== 'deploying' && (
            <div className="rounded-2xl border border-amber-500/35 bg-amber-500/10 p-4 flex flex-wrap items-center justify-between gap-3">
              <div className="space-y-1 min-w-0">
                <div className="text-sm font-semibold text-amber-600 dark:text-amber-300 flex items-center gap-2">
                  <Rocket className="w-4 h-4 shrink-0" /> 前置步骤：部署 Jasna LTX 环境
                </div>
                <div className="text-xs text-slate-600 dark:text-slate-300">
                  ① 算力节点已连接 ✓ → ② 环境预检（可选） → ③ 一键部署 Jasna LTX → ④ 在线激活后节点即就绪，可新建推理任务（「批量下载」可提前使用）。
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2 shrink-0">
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
                    const pctText = formatPctValue(t.progress);
                    const pctNum = Math.max(0, Math.min(100, t.progress || 0));
                    const isBatchOrDir =
                      t.input_source === 'batch' || t.input_source === 'dir' || (t.total_items ?? 0) > 1;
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
                              {t.id}
                            </span>
                            {supportsMultiGPU && (t.gpu_index || hasMultiGPU) && (
                              <span className="px-1.5 py-0.2 rounded bg-violet-500/15 text-violet-400 border border-violet-500/30 text-[10px] font-mono shrink-0">
                                {t.gpu_index ? `GPU #${t.gpu_index}` : 'GPU 自动'}
                              </span>
                            )}
                            {isBatchOrDir && (
                              <span className="px-1.5 py-0.2 rounded bg-sky-500/15 text-sky-400 border border-sky-500/30 text-[10px] font-mono shrink-0">
                                {t.completed_items ?? 0}/{t.total_items || t.items?.length || 0}
                              </span>
                            )}
                          </div>
                          <div className="flex items-center gap-1.5 shrink-0">
                            <span
                              title={fullSm.label}
                              className={`px-2 py-0.5 rounded-full border text-[10px] font-medium whitespace-nowrap ${sm.cls}`}
                            >
                              {sm.label}
                            </span>
                            <span className="font-mono text-sm font-bold text-emerald-400">{pctText}</span>
                          </div>
                        </div>

                        <div className="space-y-0.5">
                          <div className="text-sm font-bold truncate">{t.model_label || t.model}</div>
                          <div className="text-[11px] font-mono text-slate-400 truncate" title={summarizeTaskTarget(t)}>
                            {summarizeTaskTarget(t)}
                          </div>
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
                          <div className="text-[11px] font-mono text-slate-500 truncate">
                            {t.progress_text || '执行中...'}
                          </div>
                        </div>

                        <div className="flex items-center justify-between gap-2 pt-1 border-t border-slate-200/70 dark:border-slate-800/80 text-[11px]">
                          <span className="inline-flex items-center gap-1 font-mono text-slate-400">
                            <Clock className="w-3 h-3" />
                            {formatTaskDuration(t.duration_sec)}
                          </span>
                          <div className="flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
                            {t.needs_confirm && (
                              <button
                                type="button"
                                onClick={() => void handleConfirmPrompt(t.id, 'y')}
                                className="px-2 py-0.5 rounded-lg bg-amber-500 text-slate-950 font-semibold cursor-pointer"
                              >
                                确认 y
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => openTaskLogs(t.id)}
                              className="px-2 py-0.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                            >
                              日志
                            </button>
                            <button
                              type="button"
                              onClick={() => onOpenTerminal(session, t.tab_id, `Jasna-${t.id.slice(-4)}`)}
                              className="px-2 py-0.5 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
                            >
                              终端
                            </button>
                            {t.tmux_alive && (
                              <button
                                type="button"
                                disabled={cancellingTaskId === t.id}
                                onClick={() => handleCancelTask(t)}
                                className="px-2 py-0.5 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
                              >
                                {cancellingTaskId === t.id ? '停止中' : '停止'}
                              </button>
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

            {activeTasks.length === 0 && waitingTasks.length === 0 && (
              <div className="rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 bg-white/50 dark:bg-slate-900/40 p-6 flex flex-col sm:flex-row items-center justify-between gap-3">
                <div className="space-y-0.5 text-center sm:text-left">
                  <div className="text-sm font-semibold">当前暂无运行中或排队中的推理任务</div>
                  <div className="text-xs text-slate-500">
                    点击右侧「新建任务」或上方已保存的预设快捷发布视频修复任务
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => openCreateModal(null)}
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
                          : 'text-slate-500 hover:text-slate-200'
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
                    const targetText = t.remote_path ? `GD: ${t.remote_path}` : t.output_path || summarizeTaskTarget(t);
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
                              <span className="px-1.5 py-0.5 rounded-md border border-emerald-500/30 bg-emerald-500/10 text-emerald-400 text-[10px] font-semibold">
                                推理
                              </span>
                              <span className="font-mono font-semibold">{t.id}</span>
                              {supportsMultiGPU && t.gpu_index && (
                                <span className="px-1.5 py-0.2 rounded bg-violet-500/15 text-violet-400 border border-violet-500/30 text-[10px] font-mono">
                                  GPU #{t.gpu_index}
                                </span>
                              )}
                              <span className={`px-2 py-0.5 rounded-full border text-[10px] ${sm.cls}`}>
                                {sm.label}
                              </span>
                              <span className="font-medium text-slate-200 truncate">
                                {t.model_label || t.model}
                              </span>
                              {isBatchOrDir && (
                                <span className="font-mono text-slate-400">
                                  {t.completed_items ?? 0}/{t.total_items || t.items?.length || 0}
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
                            <div className="text-[11px] text-slate-500 font-mono truncate" title={targetText}>
                              {targetText}
                            </div>
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5 shrink-0" onClick={(e) => e.stopPropagation()}>
                            {!t.local_only && (
                              <button
                                type="button"
                                onClick={() => openTaskLogs(t.id)}
                                className="px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                              >
                                日志
                              </button>
                            )}
                            {!t.local_only &&
                              !t.tmux_alive &&
                              (t.resumable || t.stage === 'failed' || t.stage === 'cancelled') && (
                                <button
                                  type="button"
                                  disabled={resumingTaskId === t.id}
                                  onClick={() => void handleResumeTask(t)}
                                  className="px-2 py-1 rounded-lg bg-amber-500/20 text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 cursor-pointer font-medium"
                                >
                                  续传
                                </button>
                              )}
                            {!t.local_only && !t.tmux_alive && t.output_path && t.mode === 'run' && (
                              <button
                                type="button"
                                onClick={() => void handleRetryUpload(t.id)}
                                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-indigo-500/15 text-indigo-400 hover:bg-indigo-500/25 cursor-pointer"
                              >
                                <CloudUpload className="w-3 h-3" /> 传GD
                              </button>
                            )}
                            <button
                              type="button"
                              disabled={isDeletingThis}
                              onClick={() => setConfirmDeleteRecord({ kind: 'inference', task: t })}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-rose-500/30 text-rose-400 hover:bg-rose-500/15 disabled:opacity-40 cursor-pointer"
                              title="删除该条推理记录（不删除输出视频文件）"
                            >
                              {isDeletingThis ? (
                                <Loader2 className="w-3 h-3 animate-spin" />
                              ) : (
                                <Trash2 className="w-3 h-3" />
                              )}
                              删除
                            </button>
                          </div>
                        </div>
                      </div>
                    );
                  }

                  const b = entry.batch;
                  const sm = DOWNLOAD_STAGE_META[b.stage] || DOWNLOAD_STAGE_META.queued;
                  const isRunning = b.stage === 'queued' || b.stage === 'downloading';
                  const hasFailedItems = (b.items || []).some(
                    (it) => it.stage === 'failed' || it.stage === 'cancelled'
                  );
                  const expanded = expandedDownloads[b.id] ?? isRunning;
                  const isDeletingThis = deletingRecordKey === `dl:${b.id}`;
                  return (
                    <div key={`dl-${b.id}`} className="px-3 py-3 space-y-2 text-xs">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="space-y-0.5 min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="px-1.5 py-0.5 rounded-md border border-sky-500/30 bg-sky-500/10 text-sky-400 text-[10px] font-semibold">
                              下载
                            </span>
                            <span className="font-mono font-semibold">{b.id}</span>
                            <span className={`px-2 py-0.5 rounded-full border text-[10px] ${sm.cls}`}>
                              {sm.label}
                            </span>
                            <span className="font-mono text-slate-400">
                              {b.completed}/{b.total}
                              {b.failed > 0 ? ` (失败 ${b.failed})` : ''}
                            </span>
                            <span className="font-mono font-semibold text-sky-400">
                              {formatPctValue(b.progress)}
                            </span>
                            <span className="font-mono text-[11px] text-slate-500">
                              {formatTaskDuration(b.duration_sec)}
                            </span>
                          </div>
                          <div className="text-[11px] text-slate-500 font-mono truncate" title={b.target_dir}>
                            保存目录: {b.target_dir} | {b.concurrency} 线程
                          </div>
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                          <button
                            type="button"
                            onClick={() =>
                              setExpandedDownloads((prev) => ({ ...prev, [b.id]: !expanded }))
                            }
                            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                          >
                            {expanded ? <ChevronUp className="w-3 h-3" /> : <ChevronDown className="w-3 h-3" />}
                            {expanded ? '收起' : `明细 (${b.total})`}
                          </button>
                          <button
                            type="button"
                            onClick={() => openDownloadLogs(b.id)}
                            className="px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                          >
                            日志
                          </button>
                          {b.tmux_alive && (
                            <button
                              type="button"
                              onClick={() => onOpenTerminal(session, b.tab_id, `下载-${b.id.slice(-4)}`)}
                              className="px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
                            >
                              终端
                            </button>
                          )}
                          {!isRunning && hasFailedItems && (
                            <button
                              type="button"
                              onClick={() => void handleRetryFailedDownload(b)}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-amber-500/15 text-amber-400 hover:bg-amber-500/25 cursor-pointer"
                            >
                              <RotateCcw className="w-3 h-3" /> 重试
                            </button>
                          )}
                          {b.tmux_alive && (
                            <button
                              type="button"
                              onClick={() => setConfirmCancelDownload(b)}
                              className="px-2 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                            >
                              停止
                            </button>
                          )}
                          {!isRunning && !b.tmux_alive && (
                            <button
                              type="button"
                              disabled={isDeletingThis}
                              onClick={() => setConfirmDeleteRecord({ kind: 'download', batch: b })}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-rose-500/30 text-rose-400 hover:bg-rose-500/15 disabled:opacity-40 cursor-pointer"
                              title="删除该条下载记录（不删除已下载的视频文件）"
                            >
                              {isDeletingThis ? (
                                <Loader2 className="w-3 h-3 animate-spin" />
                              ) : (
                                <Trash2 className="w-3 h-3" />
                              )}
                              删除
                            </button>
                          )}
                        </div>
                      </div>

                      {/* Overall Download Batch Progress Bar */}
                      <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                        <div
                          className={`h-full rounded-full transition-all duration-500 ${
                            b.stage === 'failed'
                              ? 'bg-rose-500'
                              : b.stage === 'partial'
                              ? 'bg-amber-500'
                              : b.stage === 'succeeded'
                              ? 'bg-emerald-500'
                              : b.stage === 'cancelled'
                              ? 'bg-slate-500'
                              : 'bg-sky-500'
                          }`}
                          style={{
                            width: `${
                              b.stage === 'succeeded'
                                ? 100
                                : isRunning
                                ? Math.max(2, Math.min(100, b.progress || 0))
                                : Math.max(0, Math.min(100, b.progress || 0))
                            }%`,
                          }}
                        />
                      </div>

                      {expanded && (
                        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 divide-y divide-slate-200/70 dark:divide-slate-800/80">
                          {(b.items || []).map((it) => {
                            const im = DOWNLOAD_ITEM_STAGE_META[it.stage] || DOWNLOAD_ITEM_STAGE_META.pending;
                            const itemPct =
                              it.stage === 'succeeded'
                                ? 100
                                : it.stage === 'downloading'
                                ? Math.max(2, Math.min(100, it.progress || 0))
                                : Math.max(0, Math.min(100, it.progress || 0));
                            return (
                              <div key={`${b.id}-${it.index}`} className="py-1.5 space-y-1">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                  <div className="flex flex-wrap items-center gap-2 min-w-0 flex-1">
                                    <span className="font-mono text-[11px] text-slate-400">#{it.index + 1}</span>
                                    <span className="font-mono font-semibold break-all">{it.file_name}</span>
                                    <span className={`px-1.5 py-0.5 rounded-full border text-[10px] ${im.cls}`}>
                                      {im.label}
                                    </span>
                                    <span className="font-mono text-[11px] text-sky-400">
                                      {it.progress.toFixed(1)}%
                                    </span>
                                    {it.size_bytes ? (
                                      <span className="text-[11px] font-mono text-slate-400">
                                        {formatBytes(it.size_bytes)}
                                      </span>
                                    ) : null}
                                  </div>
                                </div>
                                <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                                  <div
                                    className={`h-full rounded-full transition-all duration-300 ${
                                      it.stage === 'succeeded'
                                        ? 'bg-emerald-500'
                                        : it.stage === 'failed'
                                        ? 'bg-rose-500'
                                        : it.stage === 'cancelled'
                                        ? 'bg-slate-500'
                                        : 'bg-sky-500'
                                    }`}
                                    style={{ width: `${itemPct}%` }}
                                  />
                                </div>
                                <div className="text-[11px] font-mono text-slate-500 break-all">
                                  {it.output_path}
                                  {it.detail ? ` | ${it.detail}` : ''}
                                </div>
                                {it.stage === 'failed' && it.error && (
                                  <div className="text-[11px] text-rose-400 break-words">{it.error}</div>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* 5. Collapsible Background tmux Sessions Overview */}
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 overflow-hidden shadow-sm">
            <button
              type="button"
              onClick={() => setTmuxExpanded((v) => !v)}
              className="w-full px-4 py-3 flex items-center justify-between gap-2 text-left hover:bg-slate-50 dark:hover:bg-slate-800/40 cursor-pointer"
            >
              <div className="flex flex-wrap items-center gap-2">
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
              </div>
              {tmuxExpanded ? <ChevronUp className="w-4 h-4 text-slate-400" /> : <ChevronDown className="w-4 h-4 text-slate-400" />}
            </button>

            {tmuxExpanded && (
              <div className="px-4 pb-4 pt-1 border-t border-slate-200 dark:border-slate-800">
                {!overview?.tmux_sessions?.length ? (
                  <div className="text-xs text-slate-500 py-4 text-center">
                    当前设备没有运行中的 cw_* 持久化 tmux 会话
                  </div>
                ) : (
                  <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-2.5 pt-2">
                    {overview.tmux_sessions.map((ts) => {
                      const matchedTask = ts.is_jasna ? taskByTabId.get(ts.tab_id) : undefined;
                      const matchedDownload = !ts.is_jasna ? downloadByTabId.get(ts.tab_id) : undefined;
                      const matchedFullStage = matchedTask ? getTaskStageMeta(matchedTask) : null;
                      const matchedStage = matchedTask ? getTaskStageMeta(matchedTask, true) : null;
                      const dlStage = matchedDownload
                        ? DOWNLOAD_STAGE_META[matchedDownload.stage] || DOWNLOAD_STAGE_META.queued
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
                                  className="text-[11px] px-2 py-0.5 rounded bg-sky-500/15 text-sky-400 hover:bg-sky-500/25 cursor-pointer font-medium"
                                >
                                  详情
                                </button>
                              )}
                              <button
                                type="button"
                                title="在弹窗中打开交互终端（不离开当前页）"
                                onClick={() =>
                                  setTerminalModalTarget({
                                    session,
                                    tabId: ts.tab_id,
                                    title: matchedTask
                                      ? `Jasna-${ts.tab_id.slice(-4)}`
                                      : matchedDownload
                                      ? `下载-${matchedDownload.id.slice(-4)}`
                                      : ts.tab_id,
                                    subtitle: matchedTask
                                      ? summarizeTaskTarget(matchedTask) || matchedTask.model_label || matchedTask.model
                                      : matchedDownload
                                      ? '批量下载后台会话'
                                      : undefined,
                                  })
                                }
                                className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 cursor-pointer font-medium"
                              >
                                <TerminalSquare className="w-3 h-3" />
                                终端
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
        task={detailTask}
        managedTask={detailManagedTask}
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
          onOpenTerminal(sess, tabId, title);
        }}
        onOpenLogs={(taskId) => openTaskLogs(taskId)}
        onConfirmPrompt={(taskId, ans) => void handleConfirmPrompt(taskId, ans)}
        onStartTask={(t) => void handleStartTask(t)}
        onCancelTask={(t) => handleCancelTask(t)}
        onResumeTask={(t) => void handleResumeTask(t)}
        onRetryUpload={(taskId) => void handleRetryUpload(taskId)}
        onDeleteTask={(t) => setConfirmDeleteRecord({ kind: 'inference', task: t })}
        onRetryManaged={handleRetryManagedTask}
        onCancelManaged={handleCancelManagedTask}
        onDeleteManaged={handleDeleteManagedTask}
        onCloneManaged={(mt) => {
          setDetailManagedTaskId('');
          openCloneManagedModal(mt);
        }}
        onEditManaged={(mt) => {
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
        overview={overview}
        cfgMeta={cfgMeta}
        initialPresetId={createModalPresetId}
        initialGpuIndex={createModalGpuIndex}
        initialCloneTask={cloneManagedTask}
        editTask={editManagedTask}
        activeTasks={activeTasks}
        activeTaskCount={activeTaskCount}
        maxConcurrent={maxConcurrent}
        hasRunningTasks={hasRunningTasks}
        onClose={() => {
          setCreateModalOpen(false);
          setCloneManagedTask(null);
          setEditManagedTask(null);
        }}
        onSubmitted={(created) => {
          setDetailTaskId(created.id);
          void fetchOverview(true, true);
        }}
        onPublished={(published) => {
          setCloneManagedTask(null);
          setEditManagedTask(null);
          if (published.length === 1) {
            setDetailManagedTaskId(published[0].id);
          }
          void fetchTaskPool(true);
        }}
        onConfigUpdated={(updated) => setCfgMeta(updated)}
        onRefreshOverview={() => void fetchOverview(true, true)}
      />

      {/* Modal Terminal Drawer for Device Background Sessions */}
      <TerminalModal
        target={terminalModalTarget}
        sessionExists={terminalModalSessionExists}
        onClose={() => setTerminalModalTarget(null)}
        onOpenInFullPage={(sess, tabId, title) => {
          setTerminalModalTarget(null);
          onOpenTerminal(sess, tabId, title);
        }}
      />

      {/* Logs Modal Drawer */}
      {logsOpen && (
        <div className="fixed inset-0 z-[60] flex items-center justify-center bg-black/70 p-2 sm:p-4">
          <div className="w-full max-w-4xl h-[88dvh] sm:h-[80vh] rounded-2xl border border-slate-800 bg-slate-900 flex flex-col shadow-2xl overflow-hidden">
            <div className="px-4 sm:px-5 py-3.5 border-b border-slate-800 flex items-center justify-between gap-3">
              <div className="flex items-center gap-3">
                <Activity className="w-4 h-4 text-sky-400" />
                <div>
                  <div className="text-sm font-semibold">
                    {logsKind === 'download'
                      ? `批量下载日志 (${logsTargetId})`
                      : `处理日志与终端实时输出 (${logsTargetId || currentLogId})`}
                  </div>
                  {logsData && (
                    <div className="text-[11px] text-slate-400">
                      {logsKind === 'download' ? (
                        <>
                          状态: {DOWNLOAD_STAGE_META[logsData.stage || '']?.label || logsData.stage || '-'} /{' '}
                          {logsData.tmux_alive ? '后台运行中' : '已结束'}
                        </>
                      ) : (
                        <>
                          阶段: {logsData.stage || '-'} / 进度: {Math.round(logsData.progress)}%{' '}
                          {logsData.progress_text ? `/ ${logsData.progress_text}` : ''}
                        </>
                      )}
                    </div>
                  )}
                </div>
              </div>
              <div className="flex items-center gap-2">
                {(logsKind === 'task' || logsKind === 'managed') && logsData?.needs_confirm && (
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
                {logsTask?.tmux_alive && (
                  <button
                    type="button"
                    disabled={cancellingTaskId === logsTask.id}
                    onClick={() => handleCancelTask(logsTask)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 text-xs font-medium cursor-pointer"
                  >
                    {cancellingTaskId === logsTask.id ? (
                      <Loader2 className="w-3 h-3 animate-spin" />
                    ) : (
                      <Square className="w-3 h-3 fill-current" />
                    )}
                    {cancellingTaskId === logsTask.id ? '停止中...' : '停止任务'}
                  </button>
                )}
                {logsTask &&
                  !logsTask.local_only &&
                  !logsTask.tmux_alive &&
                  (logsTask.resumable || logsTask.stage === 'failed' || logsTask.stage === 'cancelled') && (
                    <button
                      type="button"
                      disabled={resumingTaskId === logsTask.id || concurrencyFull}
                      onClick={() => void handleResumeTask(logsTask)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/20 text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 text-xs font-medium cursor-pointer"
                    >
                      {resumingTaskId === logsTask.id ? (
                        <Loader2 className="w-3 h-3 animate-spin" />
                      ) : (
                        <RotateCcw className="w-3 h-3" />
                      )}
                      断点续传
                    </button>
                  )}
                <button
                  type="button"
                  onClick={async () => {
                    const text = logsData?.pane_text || logsData?.log_text || '';
                    await navigator.clipboard.writeText(text);
                    pushToast({ type: 'success', title: '已复制日志' });
                  }}
                  className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer"
                  title="复制日志"
                >
                  <Copy className="w-4 h-4" />
                </button>
                <button
                  type="button"
                  onClick={() => void fetchLogs(logsTargetId || currentLogId, logsKind, false)}
                  className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer"
                  title="立即刷新"
                >
                  <RefreshCw className={`w-4 h-4 ${loadingLogs ? 'animate-spin' : ''}`} />
                </button>
                <button
                  type="button"
                  onClick={() => setLogsOpen(false)}
                  className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer"
                >
                  <X className="w-4 h-4" />
                </button>
              </div>
            </div>

            <div className="flex-1 p-4 overflow-y-auto bg-slate-950 font-mono text-xs space-y-4">
              {logsData?.pane_text && (
                <div>
                  <div className="text-[11px] text-emerald-400 mb-1">实时 tmux 终端屏幕快照：</div>
                  <pre className="whitespace-pre-wrap break-words text-emerald-200 bg-slate-900/70 border border-slate-800 rounded-xl p-3">
                    {logsData.pane_text}
                  </pre>
                </div>
              )}
              <div>
                <div className="text-[11px] text-sky-400 mb-1">完整日志尾部：</div>
                <pre className="whitespace-pre-wrap break-words text-slate-200">
                  {logsData?.log_text || (loadingLogs ? '正在读取远端日志...' : '暂无日志输出')}
                </pre>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Batch Video Downloader Modal (save-to-dir only) */}
      {downloadModalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-2 sm:p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) setDownloadModalOpen(false);
          }}
        >
          <div className="w-full max-w-2xl max-h-[90dvh] rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 flex flex-col shadow-2xl overflow-hidden">
            <div className="px-4 sm:px-5 py-3.5 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-3">
              <div className="flex items-center gap-2 text-sm sm:text-base font-bold">
                <Download className="w-4 h-4 text-sky-400" />
                <span>独立批量视频下载（仅保存到指定目录）</span>
              </div>
              <button
                type="button"
                onClick={() => setDownloadModalOpen(false)}
                className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                title="关闭"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto p-4 sm:p-5">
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
                onSubmitted={(batch) => {
                  setDownloadModalOpen(false);
                  setExpandedDownloads((prev) => ({ ...prev, [batch.id]: true }));
                  void fetchDownloads(true);
                  void fetchOverview(true);
                }}
              />
            </div>
          </div>
        </div>
      )}

      {/* Update Scripts / Jasna Confirmation Modal */}
      {confirmUpdateOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-3"
          onClick={(e) => {
            if (e.target === e.currentTarget) setConfirmUpdateOpen(false);
          }}
        >
          <div className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl">
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-xl bg-amber-500/15 text-amber-400 shrink-0">
                <AlertTriangle className="w-5 h-5" />
              </div>
              <div className="space-y-1">
                <h3 className="text-sm font-bold">确认更新 Jasna 版本</h3>
                <p className="text-xs text-slate-500 dark:text-slate-400 leading-relaxed">
                  将先检测当前设备已安装的 Jasna 版本并比对 GitHub 发行版本；若版本一致则直接跳过，仅在发现新版本时执行下载更新（耗时约 1-3 分钟，不会清除在线激活凭证）。更新期间请勿发布新任务，是否继续？
                </p>
              </div>
            </div>
            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={() => setConfirmUpdateOpen(false)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={deploying || anyActiveWork}
                onClick={() => {
                  setConfirmUpdateOpen(false);
                  void handleDeploy(true);
                }}
                className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 disabled:opacity-40 cursor-pointer"
              >
                确认更新
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Cancel Jasna Task Confirmation Modal */}
      {confirmCancelTask && (
        <div
          className="fixed inset-0 z-[70] flex items-center justify-center bg-black/70 p-3"
          onClick={(e) => {
            if (e.target === e.currentTarget && !cancellingTaskId) {
              setConfirmCancelTask(null);
            }
          }}
        >
          <div className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl">
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-xl bg-rose-500/15 text-rose-400 shrink-0">
                <AlertTriangle className="w-5 h-5" />
              </div>
              <div className="space-y-1.5 min-w-0 flex-1">
                <h3 className="text-sm font-bold">
                  {confirmCancelTask.stage === 'waiting' ? '确认取消等待任务' : '确认停止后台任务'}
                </h3>
                <div className="text-xs font-mono text-slate-400 break-all">
                  {confirmCancelTask.id} · {confirmCancelTask.model_label || confirmCancelTask.model}
                </div>
                <div className="text-[11px] text-slate-400">
                  当前阶段: {getTaskStageMeta(confirmCancelTask).label} (
                  {formatPctValue(confirmCancelTask.progress)})
                  {(confirmCancelTask.total_items || 0) > 1 &&
                    ` · 已完成 ${confirmCancelTask.completed_items ?? 0}/${confirmCancelTask.total_items} 部`}
                </div>
                <p className="text-xs text-slate-500 dark:text-slate-400 leading-relaxed pt-1">
                  {confirmCancelTask.stage === 'waiting' ? (
                    '该任务尚在等待队列中，未启动推理也未占用并发槽位，取消后不会产生处理输出。'
                  ) : (
                    <>
                      将发送 <code className="font-mono">Ctrl-C</code> 优雅中断远端进程并保留{' '}
                      <code className="font-mono">.jasna-resume</code> 工作目录与断点缓存，停止后可随时点击「断点续传」原地恢复。
                    </>
                  )}
                </p>
              </div>
            </div>
            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={Boolean(cancellingTaskId)}
                onClick={() => setConfirmCancelTask(null)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
              >
                关闭
              </button>
              <button
                type="button"
                disabled={cancellingTaskId === confirmCancelTask.id}
                onClick={() => void executeCancelTask(confirmCancelTask)}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-rose-500 hover:bg-rose-400 text-white disabled:opacity-50 cursor-pointer"
              >
                {cancellingTaskId === confirmCancelTask.id && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {cancellingTaskId === confirmCancelTask.id
                  ? '处理中...'
                  : confirmCancelTask.stage === 'waiting'
                  ? '确认取消等待'
                  : '确认停止任务'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Cancel Batch Download Confirmation Modal */}
      {confirmCancelDownload && (
        <div
          className="fixed inset-0 z-[70] flex items-center justify-center bg-black/70 p-3"
          onClick={(e) => {
            if (e.target === e.currentTarget && !cancellingDownloadId) {
              setConfirmCancelDownload(null);
            }
          }}
        >
          <div className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl">
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-xl bg-rose-500/15 text-rose-400 shrink-0">
                <AlertTriangle className="w-5 h-5" />
              </div>
              <div className="space-y-1.5 min-w-0 flex-1">
                <h3 className="text-sm font-bold">确认停止批量下载</h3>
                <div className="text-xs font-mono text-slate-400 break-all">
                  {confirmCancelDownload.id} · 已完成 {confirmCancelDownload.completed}/{confirmCancelDownload.total}
                </div>
                <div className="text-[11px] font-mono text-slate-400 break-all">
                  目标目录: {confirmCancelDownload.target_dir}
                </div>
                <p className="text-xs text-slate-500 dark:text-slate-400 leading-relaxed pt-1">
                  停止后已完成的视频和未下完的 <code className="font-mono">.part</code> 临时文件将保留，后续可点击「重试」继续断点下载。
                </p>
              </div>
            </div>
            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={Boolean(cancellingDownloadId)}
                onClick={() => setConfirmCancelDownload(null)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={cancellingDownloadId === confirmCancelDownload.id}
                onClick={() => void executeCancelDownload(confirmCancelDownload)}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-rose-500 hover:bg-rose-400 text-white disabled:opacity-50 cursor-pointer"
              >
                {cancellingDownloadId === confirmCancelDownload.id && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {cancellingDownloadId === confirmCancelDownload.id ? '停止中...' : '确认停止下载'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Delete Single Task / Download Record Confirmation Modal */}
      {confirmDeleteRecord && (
        <div
          className="fixed inset-0 z-[70] flex items-center justify-center bg-black/70 p-3"
          onClick={(e) => {
            if (e.target === e.currentTarget && !deletingRecordKey) {
              setConfirmDeleteRecord(null);
            }
          }}
        >
          <div className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl">
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-xl bg-rose-500/15 text-rose-400 shrink-0">
                <Trash2 className="w-5 h-5" />
              </div>
              <div className="space-y-1.5 min-w-0 flex-1">
                <h3 className="text-sm font-bold">
                  {confirmDeleteRecord.kind === 'inference' ? '确认删除推理记录' : '确认删除下载记录'}
                </h3>
                {confirmDeleteRecord.kind === 'inference' ? (
                  <>
                    <div className="text-xs font-mono text-slate-400 break-all">
                      {confirmDeleteRecord.task.id} ·{' '}
                      {confirmDeleteRecord.task.model_label || confirmDeleteRecord.task.model}
                    </div>
                    {(confirmDeleteRecord.task.remote_path || confirmDeleteRecord.task.output_path) && (
                      <div className="text-[11px] font-mono text-slate-400 break-all">
                        路径: {confirmDeleteRecord.task.remote_path || confirmDeleteRecord.task.output_path}
                      </div>
                    )}
                  </>
                ) : (
                  <>
                    <div className="text-xs font-mono text-slate-400 break-all">
                      {confirmDeleteRecord.batch.id} · {confirmDeleteRecord.batch.completed}/
                      {confirmDeleteRecord.batch.total} 项
                    </div>
                    <div className="text-[11px] font-mono text-slate-400 break-all">
                      保存目录: {confirmDeleteRecord.batch.target_dir}
                    </div>
                  </>
                )}
                <p className="text-xs text-slate-500 dark:text-slate-400 leading-relaxed pt-1">
                  仅删除历史记录与远端状态日志，不会删除磁盘或 Google Drive 上已生成/已下载的视频文件。
                </p>
              </div>
            </div>
            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={Boolean(deletingRecordKey)}
                onClick={() => setConfirmDeleteRecord(null)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={Boolean(deletingRecordKey)}
                onClick={() => void executeDeleteRecord(confirmDeleteRecord)}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-rose-500 hover:bg-rose-400 text-white disabled:opacity-50 cursor-pointer"
              >
                {Boolean(deletingRecordKey) && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {deletingRecordKey ? '删除中...' : '确认删除记录'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Jasna Config Modal (Single-Node 凭证与配置) */}
      {workspaceMode === 'node' && cfgModalOpen && session && sessionExists && (
        <JasnaConfigModal
          key={session}
          session={session}
          sessionExists={sessionExists}
          initialSessionConfig={sessionCfgMeta?.session === session ? sessionCfgMeta : null}
          supportsDriveMount={supportsDriveMount}
          env={overview?.env}
          onOpenTerminal={() => {
            setCfgModalOpen(false);
            if (session && sessionExists) {
              onOpenTerminal(session, 'term-1', `终端-${session}`);
            }
          }}
          onOverviewRefresh={() => void fetchOverview(true, true)}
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
          initialConfig={cfgMeta?.config}
          rcloneConfigSet={cfgMeta?.rclone_config_set}
          onClose={() => setBatchDeployOpen(false)}
          onOpenNodeManage={(nodeKey) => selectNodeSession(nodeKey, true)}
          onDeployed={() => {
            void fetchTaskPool(true);
            void loadConfig();
          }}
        />
      )}

      {/* Node Environment Preflight Modal */}
      {preflightOpen && sessionExists && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center p-2 sm:p-4 bg-black/70 overflow-y-auto"
          onClick={() => setPreflightOpen(false)}
        >
          <div
            className="w-full max-w-4xl max-h-[90vh] flex flex-col rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden my-auto"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="flex items-center justify-between gap-3 px-4 py-3 border-b border-slate-200 dark:border-slate-800 shrink-0">
              <div className="flex items-center gap-2 min-w-0">
                <ShieldCheck className="w-4 h-4 text-sky-400 shrink-0" />
                <span className="text-sm font-semibold truncate">节点环境预检</span>
                <span className="text-xs font-mono px-2 py-0.5 rounded-lg bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300 truncate">
                  {selectedSessInfo?.name || session}
                </span>
              </div>
              <button
                type="button"
                onClick={() => setPreflightOpen(false)}
                aria-label="关闭环境预检"
                className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer shrink-0"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="flex-1 min-h-0 overflow-y-auto p-4">
              <PreflightPanel session={session} />
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

function formatUploadModeLabel(mode?: string): string {
  switch ((mode || '').trim()) {
    case 'none':
      return '仅保留在节点本地';
    case 'local_dir':
      return '归档到节点本地目录';
    case 'rclone':
      return 'Google Drive (rclone)';
    case 'drive_mount':
      return 'Google Drive 挂载盘 (/content/drive)';
    default:
      return '未设置';
  }
}

interface JasnaConfigModalProps {
  session: string;
  sessionExists: boolean;
  initialSessionConfig?: SessionJasnaConfigResponse | null;
  supportsDriveMount?: boolean;
  env?: JasnaOverview['env'];
  onOpenTerminal?: () => void;
  onOverviewRefresh?: () => void;
  onClose: () => void;
  onSaved: (updated: SessionJasnaConfigResponse) => void;
}

const JasnaConfigModal: React.FC<JasnaConfigModalProps> = ({
  session,
  sessionExists,
  initialSessionConfig = null,
  supportsDriveMount = true,
  env,
  onOpenTerminal,
  onOverviewRefresh,
  onClose,
  onSaved,
}) => {
  const { pushToast } = useToast();
  const [nodeCfg, setNodeCfg] = useState<SessionJasnaConfigResponse | null>(initialSessionConfig);
  const [loadingNodeCfg, setLoadingNodeCfg] = useState(!initialSessionConfig);
  const [loadError, setLoadError] = useState('');

  const [workDir, setWorkDir] = useState(initialSessionConfig?.config.work_dir || '');
  const [jasnaRoot, setJasnaRoot] = useState(initialSessionConfig?.config.jasna_root || '');
  const [downloadDir, setDownloadDir] = useState(initialSessionConfig?.config.download_dir || '');
  const [outputDir, setOutputDir] = useState(initialSessionConfig?.config.output_dir || '');
  const [releaseVersion, setReleaseVersion] = useState(initialSessionConfig?.config.release_version || '');
  const [maxConcurrent, setMaxConcurrent] = useState<number>(initialSessionConfig?.config.max_concurrent ?? 0);
  const [gpuIndex, setGpuIndex] = useState(initialSessionConfig?.config.gpu_index || '');
  const [uploadMode, setUploadMode] = useState(initialSessionConfig?.config.upload_mode || '');
  const [localCopyDir, setLocalCopyDir] = useState(initialSessionConfig?.config.local_copy_dir || '');
  const [uploadSuffixOverridden, setUploadSuffixOverridden] = useState(
    Boolean(initialSessionConfig?.config.upload_suffix_overridden)
  );
  const [uploadSuffix, setUploadSuffix] = useState(initialSessionConfig?.config.upload_suffix || '');
  const [driveDest, setDriveDest] = useState(initialSessionConfig?.config.drive_dest || '');
  const [driveMountDir, setDriveMountDir] = useState(initialSessionConfig?.config.drive_mount_dir || '');
  const [driveChunkSize, setDriveChunkSize] = useState(initialSessionConfig?.config.drive_chunk_size || '');
  const [driveTransfers, setDriveTransfers] = useState<number>(initialSessionConfig?.config.drive_transfers ?? 0);

  const [rcloneConfigText, setRcloneConfigText] = useState('');
  const [clearRclone, setClearRclone] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; message: string } | null>(null);
  const [mountState, setMountState] = useState<DriveMountState | null>(null);
  const [mountBusy, setMountBusy] = useState(false);
  const mountPollRef = useRef<number | null>(null);
  const rcloneFileInputRef = useRef<HTMLInputElement | null>(null);

  const applyResponseToForm = useCallback((res: SessionJasnaConfigResponse) => {
    setNodeCfg(res);
    setWorkDir(res.config.work_dir || '');
    setJasnaRoot(res.config.jasna_root || '');
    setDownloadDir(res.config.download_dir || '');
    setOutputDir(res.config.output_dir || '');
    setReleaseVersion(res.config.release_version || '');
    setMaxConcurrent(res.config.max_concurrent ?? 0);
    setGpuIndex(res.config.gpu_index || '');
    setUploadMode(res.config.upload_mode || '');
    setLocalCopyDir(res.config.local_copy_dir || '');
    setUploadSuffixOverridden(Boolean(res.config.upload_suffix_overridden));
    setUploadSuffix(res.config.upload_suffix || '');
    setDriveDest(res.config.drive_dest || '');
    setDriveMountDir(res.supports_drive_mount ? res.config.drive_mount_dir || '' : '');
    setDriveChunkSize(res.config.drive_chunk_size || '');
    setDriveTransfers(res.config.drive_transfers ?? 0);
  }, []);

  const fetchNodeConfig = useCallback(async () => {
    setLoadingNodeCfg(true);
    setLoadError('');
    try {
      const res = await api.getSessionJasnaConfig(session);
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
  const rcloneReady = Boolean(env?.rclone_configured);
  const driveMounted = effectiveSupportsDriveMount && Boolean(env?.drive_mounted || mountState?.mounted);
  const effectiveUploadMode = uploadMode || nodeCfg?.effective.upload_mode || 'none';

  const stopMountPoll = useCallback(() => {
    if (mountPollRef.current !== null) {
      window.clearInterval(mountPollRef.current);
      mountPollRef.current = null;
    }
  }, []);

  useEffect(() => stopMountPoll, [stopMountPoll]);

  const startMountPoll = useCallback(() => {
    if (!session || !sessionExists) return;
    stopMountPoll();
    mountPollRef.current = window.setInterval(async () => {
      try {
        const { state } = await api.getDriveMountStatus(session);
        setMountState(state);
        if (state.stage === 'succeeded') {
          stopMountPoll();
          onOverviewRefresh?.();
          pushToast({ type: 'success', title: `Google Drive 已成功挂载到 ${state.mount_path}` });
        } else if (state.stage === 'failed' || state.stage === 'cancelled' || state.stage === 'idle') {
          stopMountPoll();
          if (state.stage === 'failed' && state.error) {
            pushToast({ type: 'error', title: 'Google Drive 挂载失败', detail: state.error });
          }
        }
      } catch {
        // transient poll error ignored
      }
    }, 1200);
  }, [session, sessionExists, stopMountPoll, onOverviewRefresh, pushToast]);

  const handleStartDriveMount = async () => {
    if (!session || !sessionExists) return;
    setMountBusy(true);
    setTestResult(null);
    try {
      const { state } = await api.startDriveMount(session, '/content/drive');
      setMountState(state);
      if (state.stage === 'succeeded') {
        onOverviewRefresh?.();
        pushToast({ type: 'success', title: `Google Drive 已挂载到 ${state.mount_path}` });
      } else if (state.stage === 'starting' || state.stage === 'awaiting_auth' || state.stage === 'mounting') {
        startMountPoll();
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '启动挂载失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setMountBusy(false);
    }
  };

  const handleConfirmDriveMount = async () => {
    if (!session || !sessionExists) return;
    setMountBusy(true);
    try {
      const { state } = await api.confirmDriveMount(session);
      setMountState(state);
      startMountPoll();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '发送确认失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setMountBusy(false);
    }
  };

  const handleCancelDriveMount = async () => {
    if (!session || !sessionExists) return;
    stopMountPoll();
    try {
      const { state } = await api.cancelDriveMount(session);
      setMountState(state);
    } catch {
      // ignore
    }
  };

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
      setClearRclone(false);
      setTestResult(null);
      pushToast({ type: 'success', title: `已载入 ${file.name}` });
    };
    reader.readAsText(file);
    e.target.value = '';
  };

  const persistNodeConfig = async (): Promise<SessionJasnaConfigResponse | null> => {
    if (!nodeCfg) return null;
    const payload: SessionJasnaConfigUpdate = {
      jasna_root: jasnaRoot.trim(),
      download_dir: downloadDir.trim(),
      output_dir: outputDir.trim(),
      release_version: releaseVersion.trim(),
      max_concurrent: maxConcurrent,
      upload_mode: !effectiveSupportsDriveMount && uploadMode === 'drive_mount' ? '' : uploadMode,
      local_copy_dir: localCopyDir.trim(),
      drive_dest: driveDest.trim(),
      drive_chunk_size: driveChunkSize.trim(),
      drive_transfers: driveTransfers,
      rclone_config: rcloneConfigText,
      clear_rclone_config: clearRclone,
    };
    if (effectiveSupportsWorkDir) {
      payload.work_dir = workDir.trim();
    }
    if (effectiveSupportsGPUIndex) {
      payload.gpu_index = gpuIndex.trim();
    }
    if (effectiveSupportsDriveMount) {
      payload.drive_mount_dir = driveMountDir.trim();
    }
    if (uploadSuffixOverridden) {
      payload.upload_suffix = uploadSuffix.trim();
    } else {
      payload.clear_upload_suffix = true;
    }

    const updated = await api.updateSessionJasnaConfig(session, payload);
    applyResponseToForm(updated);
    setRcloneConfigText('');
    setClearRclone(false);
    return updated;
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!nodeCfg) return;
    setSaving(true);
    try {
      const updated = await persistNodeConfig();
      if (!updated) return;
      const effMode = (updated.effective.upload_mode || 'none').toLowerCase();
      const shouldSyncRclone =
        sessionExists &&
        effMode === 'rclone' &&
        !clearRclone &&
        (rcloneConfigText.trim() !== '' || (updated.rclone_config_set && !rcloneReady));
      if (shouldSyncRclone) {
        try {
          const res = await api.jasnaTestUpload(session, {
            upload_mode: 'rclone',
            drive_dest: updated.effective.drive_dest,
            rclone_config: rcloneConfigText.trim() ? rcloneConfigText : undefined,
          });
          pushToast({
            type: res.ok ? 'success' : 'info',
            title: res.ok ? '节点配置已保存并同步 rclone 凭证' : '节点配置已保存（通道检测提示）',
            detail: res.message,
          });
        } catch (syncErr) {
          pushToast({
            type: 'info',
            title: '节点配置已保存，但同步 rclone 检测失败',
            detail: syncErr instanceof Error ? syncErr.message : String(syncErr),
          });
        }
      } else {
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
    setTesting(true);
    setTestResult(null);
    try {
      const updated = await persistNodeConfig();
      if (!updated) return;
      let testMode = (updated.effective.upload_mode || 'none').toLowerCase();
      if (!updated.supports_drive_mount && testMode === 'drive_mount') {
        testMode = 'rclone';
      }
      if (
        updated.supports_drive_mount &&
        driveMounted &&
        !rcloneReady &&
        !rcloneConfigText.trim() &&
        testMode === 'rclone'
      ) {
        testMode = 'drive_mount';
      }
      const res = await api.jasnaTestUpload(session, {
        upload_mode: testMode,
        drive_dest: updated.effective.drive_dest,
        drive_mount_dir: updated.supports_drive_mount ? updated.effective.drive_mount_dir : undefined,
        local_copy_dir: updated.effective.local_copy_dir,
        rclone_config: !clearRclone && rcloneConfigText.trim() ? rcloneConfigText : undefined,
      });
      setTestResult(res);
      onOverviewRefresh?.();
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
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-2 sm:p-4">
      <form
        onSubmit={handleSave}
        className="w-full max-w-3xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden flex flex-col max-h-[90dvh] sm:max-h-[88vh]"
      >
        <div className="px-4 sm:px-6 py-3.5 sm:py-4 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2.5 min-w-0">
            <KeyRound className="w-5 h-5 text-amber-400 shrink-0" />
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="text-base font-bold truncate">
                  节点凭证与 Jasna 配置 · {nodeCfg?.node_name || session}
                </h3>
                <span className="px-2 py-0.5 rounded-full text-[11px] font-medium bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300">
                  {providerBadgeText}
                </span>
              </div>
              <p className="text-xs text-slate-500">
                {effectiveSupportsDriveMount
                  ? '独立调整当前 Colab 所属账号的 Jasna 目录、并行上限、rclone 与 /content/drive 挂载盘配置（留空项继承部署默认策略）'
                  : '独立调整当前 SSH / 本机节点的 Jasna 目录、工作区、CUDA GPU、本地归档与 rclone 凭证（不支持 /content/drive 挂载）'}
              </p>
            </div>
          </div>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 shrink-0">
            <X className="w-5 h-5" />
          </button>
        </div>

        <div className="p-4 sm:p-6 overflow-y-auto space-y-5 text-xs">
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
                  <span
                    className={`px-2 py-0.5 rounded-full font-medium ${
                      rcloneReady || driveMounted || effectiveUploadMode === 'local_dir' || effectiveUploadMode === 'none'
                        ? 'bg-emerald-500/15 text-emerald-400'
                        : 'bg-amber-500/15 text-amber-400'
                    }`}
                  >
                    {rcloneReady
                      ? 'rclone 已就绪'
                      : driveMounted
                      ? '/content/drive 已挂载'
                      : effectiveUploadMode === 'local_dir'
                      ? '本地目录归档'
                      : effectiveUploadMode === 'none'
                      ? '仅节点本地保留'
                      : '上传凭证未就绪'}
                  </span>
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
                  <span className="text-[11px] text-slate-500">支持 / 绝对路径或 ~/ 用户目录路径；留空则沿用默认配置</span>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  {effectiveSupportsWorkDir ? (
                    <div>
                      <label className="block font-semibold mb-1">节点工作目录 (work_dir)</label>
                      <input
                        value={workDir}
                        onChange={(e) => setWorkDir(e.target.value)}
                        placeholder={nodeCfg?.effective.work_dir || '~/jasna-workspace'}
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
                    <label className="block font-semibold mb-1">Jasna 安装目录 (jasna_root)</label>
                    <input
                      value={jasnaRoot}
                      onChange={(e) => setJasnaRoot(e.target.value)}
                      placeholder={nodeCfg?.effective.jasna_root || '~/jasna-pipeline'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>

                  <div>
                    <label className="block font-semibold mb-1">默认下载 / 输入目录 (download_dir)</label>
                    <input
                      value={downloadDir}
                      onChange={(e) => setDownloadDir(e.target.value)}
                      placeholder={nodeCfg?.effective.download_dir || '~/jasna-workspace/inputs'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>

                  <div>
                    <label className="block font-semibold mb-1">默认输出目录 (output_dir)</label>
                    <input
                      value={outputDir}
                      onChange={(e) => setOutputDir(e.target.value)}
                      placeholder={nodeCfg?.effective.output_dir || '留空跟随任务默认输出目录'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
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
                      <option value={1}>1 个并发槽位</option>
                      <option value={2}>2 个并发槽位</option>
                      <option value={3}>3 个并发槽位</option>
                    </select>
                  </div>

                  {effectiveSupportsGPUIndex && (
                    <div className="sm:col-span-2">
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
              </div>

              {/* Section 2: Upload & Output Suffix */}
              <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-3">
                <div className="font-semibold text-sm">输出归档通道与文件后缀</div>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block font-semibold mb-1">默认上传 / 归档通道 (upload_mode)</label>
                    <select
                      value={uploadMode}
                      onChange={(e) => setUploadMode(e.target.value)}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                    >
                      <option value="">
                        跟随默认（当前生效：{formatUploadModeLabel(nodeCfg?.effective.upload_mode)}）
                      </option>
                      <option value="none">仅保留在节点本地（不自动上传）</option>
                      <option value="local_dir">归档到节点本地目录 (local_dir)</option>
                      <option value="rclone">Google Drive (rclone)</option>
                      {effectiveSupportsDriveMount && (
                        <option value="drive_mount">Google Drive 挂载盘 (/content/drive)</option>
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

                  {(uploadMode === 'local_dir' ||
                    (!uploadMode && nodeCfg?.effective.upload_mode === 'local_dir') ||
                    localCopyDir.trim() !== '') && (
                    <div className="sm:col-span-2">
                      <label className="block font-semibold mb-1">本地归档目录 (local_copy_dir)</label>
                      <input
                        value={localCopyDir}
                        onChange={(e) => setLocalCopyDir(e.target.value)}
                        placeholder={nodeCfg?.effective.local_copy_dir || '~/jasna-archive'}
                        className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                      />
                    </div>
                  )}
                </div>
              </div>

              {/* Section 3: Drive / rclone Channel */}
              <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-3">
                <div className="font-semibold text-sm">
                  {effectiveSupportsDriveMount ? 'Google Drive 与 rclone 通道参数' : 'rclone 远程目标与凭证'}
                </div>

                <div className={`grid grid-cols-1 ${effectiveSupportsDriveMount ? 'sm:grid-cols-2' : ''} gap-3`}>
                  <div>
                    <label className="block font-semibold mb-1">Google Drive 目标路径 (rclone)</label>
                    <input
                      value={driveDest}
                      onChange={(e) => setDriveDest(e.target.value)}
                      placeholder={nodeCfg?.effective.drive_dest || 'gdrive:Jasna/output'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>
                  {effectiveSupportsDriveMount && (
                    <div>
                      <label className="block font-semibold mb-1">Drive 挂载盘目录</label>
                      <input
                        value={driveMountDir}
                        onChange={(e) => setDriveMountDir(e.target.value)}
                        placeholder={nodeCfg?.effective.drive_mount_dir || '/content/drive/MyDrive/Jasna/output'}
                        className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                      />
                    </div>
                  )}
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block font-semibold mb-1">rclone 分块大小 (drive_chunk_size)</label>
                    <input
                      value={driveChunkSize}
                      onChange={(e) => setDriveChunkSize(e.target.value)}
                      placeholder={nodeCfg?.effective.drive_chunk_size || '64M'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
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
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                    <p className="text-[11px] text-slate-500 mt-0.5">
                      0 表示跟随默认（当前生效：{nodeCfg?.effective.drive_transfers || 4}）
                    </p>
                  </div>
                </div>

                <div className="rounded-xl border border-sky-500/25 bg-sky-500/5 p-3 space-y-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="font-semibold text-sky-400">rclone 无头上传配置方法（可独立写入当前节点）</div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => void copySnippet('rclone authorize "drive"', 'rclone authorize 命令')}
                        className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-sky-500/30 text-sky-300 hover:bg-sky-500/15 cursor-pointer"
                      >
                        <Copy className="w-3 h-3" /> 复制授权命令
                      </button>
                      {sessionExists && onOpenTerminal && (
                        <button
                          type="button"
                          onClick={onOpenTerminal}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-700 text-slate-200 hover:bg-slate-800 cursor-pointer"
                        >
                          <TerminalSquare className="w-3 h-3" /> 打开终端运行 rclone config
                        </button>
                      )}
                    </div>
                  </div>
                  <ol className="list-decimal list-inside space-y-1 text-[11px] text-slate-400 leading-relaxed">
                    <li>
                      在有浏览器的本机执行{' '}
                      <code className="px-1 py-0.5 rounded bg-slate-900 text-sky-300 font-mono">
                        rclone authorize "drive"
                      </code>
                      ，或粘贴完整 <code className="font-mono">[gdrive]</code> 配置区块。
                    </li>
                    <li>
                      确保上方「Google Drive 目标路径」冒号前的远程名与配置中的{' '}
                      <code className="font-mono">[section]</code> 一致。
                    </li>
                  </ol>
                </div>

                {effectiveSupportsDriveMount && (
                  <div className="rounded-xl border border-amber-500/25 bg-amber-500/5 p-3 space-y-2.5">
                    <div className="font-semibold text-amber-400">/content/drive 挂载盘直连挂载（仅单节点 Colab）</div>
                    <p className="text-[11px] text-slate-400 leading-relaxed">
                      请直接点击下方按钮，由本控台通过 CLI 将 Google Drive 挂载到当前设备{' '}
                      <span className="font-mono text-slate-200">{session || '当前设备'}</span>（不要在浏览器 Colab scratchpad 网页挂载）：
                    </p>

                    {sessionExists ? (
                      <div className="space-y-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <button
                            type="button"
                            disabled={
                              mountBusy ||
                              mountState?.stage === 'starting' ||
                              mountState?.stage === 'awaiting_auth' ||
                              mountState?.stage === 'mounting'
                            }
                            onClick={() => void handleStartDriveMount()}
                            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                          >
                            {(mountBusy || mountState?.stage === 'starting' || mountState?.stage === 'mounting') && (
                              <Loader2 className="w-3.5 h-3.5 animate-spin" />
                            )}
                            {driveMounted ? '重新验证 / 挂载 /content/drive' : '一键挂载 Drive 到当前设备'}
                          </button>
                          {(mountState?.stage === 'starting' ||
                            mountState?.stage === 'awaiting_auth' ||
                            mountState?.stage === 'mounting') && (
                            <button
                              type="button"
                              onClick={() => void handleCancelDriveMount()}
                              className="px-2.5 py-1.5 rounded-lg border border-slate-700 text-slate-300 hover:bg-slate-800 cursor-pointer"
                            >
                              取消挂载
                            </button>
                          )}
                        </div>

                        {mountState?.stage === 'awaiting_auth' && mountState.auth_url && (
                          <div className="rounded-lg border border-sky-500/35 bg-sky-500/10 p-2.5 space-y-2 text-[11px]">
                            <div className="font-semibold text-sky-300">需要 Google Drive 授权（两步完成）</div>
                            <div className="flex flex-wrap items-center gap-2">
                              <a
                                href={mountState.auth_url}
                                target="_blank"
                                rel="noreferrer"
                                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-sky-500 text-slate-950 font-semibold hover:bg-sky-400"
                              >
                                <ExternalLink className="w-3 h-3" /> 1. 打开 Google Drive 授权页
                              </a>
                              <button
                                type="button"
                                onClick={() => void copySnippet(mountState.auth_url || '', 'Google 授权链接')}
                                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-sky-500/30 text-sky-300 hover:bg-sky-500/15 cursor-pointer"
                              >
                                <Copy className="w-3 h-3" /> 复制授权链接
                              </button>
                              <button
                                type="button"
                                disabled={mountBusy}
                                onClick={() => void handleConfirmDriveMount()}
                                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer"
                              >
                                2. 我已完成授权，继续挂载
                              </button>
                            </div>
                          </div>
                        )}

                        {(mountState?.stage === 'starting' || mountState?.stage === 'mounting') && (
                          <div className="text-[11px] text-sky-300 flex items-center gap-1.5">
                            <Loader2 className="w-3.5 h-3.5 animate-spin" />
                            {mountState.stage === 'starting'
                              ? `正在向设备 ${session} 发起 drive.mount('/content/drive')...`
                              : '正在将 Google Drive 凭证写入当前虚拟机并完成挂载...'}
                          </div>
                        )}

                        {mountState?.stage === 'succeeded' && (
                          <div className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-2.5 py-1.5 text-[11px] text-emerald-300">
                            已成功挂载到 <code className="font-mono">{mountState.mount_path}</code>，现在可直接点击「保存并同步测试」。
                          </div>
                        )}

                        {mountState?.stage === 'failed' && mountState.error && (
                          <div className="rounded-lg border border-rose-500/30 bg-rose-500/10 px-2.5 py-1.5 text-[11px] text-rose-300 whitespace-pre-wrap">
                            挂载失败：{mountState.error}
                          </div>
                        )}
                      </div>
                    ) : (
                      <div className="text-[11px] text-slate-400">
                        请先选择在线设备后再挂载，或执行：<code className="font-mono text-amber-300">colab drivemount -s {'<设备名>'} /content/drive</code>
                      </div>
                    )}
                  </div>
                )}

                <div>
                  <div className="flex flex-wrap items-center justify-between gap-2 mb-1">
                    <label className="font-semibold">rclone.conf 凭证（当前节点独立配置）</label>
                    <div className="flex items-center gap-2">
                      {nodeCfg?.node_rclone_config_set && !clearRclone ? (
                        <span className="text-emerald-400">当前节点已配置独立 rclone.conf</span>
                      ) : nodeCfg?.global_rclone_config_set ? (
                        <span className="text-sky-400">当前继承共享 rclone.conf</span>
                      ) : (
                        <span className="text-slate-500">尚未配置 rclone.conf</span>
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
                        className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                      >
                        <Upload className="w-3 h-3" /> 导入 .conf 文件
                      </button>
                    </div>
                  </div>
                  <textarea
                    rows={4}
                    value={rcloneConfigText}
                    onChange={(e) => {
                      setRcloneConfigText(e.target.value);
                      setClearRclone(false);
                      setTestResult(null);
                    }}
                    placeholder={
                      nodeCfg?.node_rclone_config_set
                        ? '留空表示保留当前节点已存储的 rclone.conf；粘贴新内容将覆盖当前节点配置'
                        : nodeCfg?.global_rclone_config_set
                        ? '当前继承批量部署共享 rclone.conf；如需为本节点单独指定凭证，请粘贴 [gdrive] 区块'
                        : '[gdrive]\ntype = drive\nscope = drive\ntoken = {"access_token":"...","token_type":"Bearer","refresh_token":"...","expiry":"..."}'
                    }
                    spellCheck={false}
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-3 font-mono text-[11px]"
                  />
                  {nodeCfg?.node_rclone_config_set && (
                    <label className="mt-1 inline-flex items-center gap-1.5 text-rose-400 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={clearRclone}
                        onChange={(e) => setClearRclone(e.target.checked)}
                      />
                      清除当前节点的独立 rclone.conf
                    </label>
                  )}
                </div>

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
              </div>
            </>
          )}
        </div>

        <div className="px-4 sm:px-6 py-3.5 sm:py-4 border-t border-slate-200 dark:border-slate-800 flex flex-wrap justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            className="px-4 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 cursor-pointer"
          >
            取消
          </button>
          {sessionExists && (
            <button
              type="button"
              disabled={loadingNodeCfg || !nodeCfg || saving || testing}
              onClick={() => void handleSaveAndTest()}
              className="px-4 py-2 rounded-xl text-xs font-semibold border border-sky-500/40 bg-sky-500/15 hover:bg-sky-500/25 text-sky-300 cursor-pointer disabled:opacity-50"
            >
              {testing ? '同步测试中...' : '保存并同步测试'}
            </button>
          )}
          <button
            type="submit"
            disabled={loadingNodeCfg || !nodeCfg || saving || testing}
            className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
          >
            {saving ? '保存中...' : '保存节点配置'}
          </button>
        </div>
      </form>
    </div>
  );
};
