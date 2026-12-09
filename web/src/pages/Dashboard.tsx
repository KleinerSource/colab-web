import React, { useEffect, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Clock,
  Cloud,
  Code2,
  Copy,
  Cpu,
  ExternalLink,
  Film,
  Flame,
  FolderOpen,
  Loader2,
  Play,
  Plus,
  Server,
  ShieldCheck,
  Sparkles,
  Square,
  TerminalSquare,
  Trash2,
} from 'lucide-react';
import { api } from '../api/client';
import type { AccountSummary, HealthInfo, HistorySessionSummary, Job, SessionInfo, TaskPoolSnapshot, UsageInfo, WhoAmIInfo, WizardSource } from '../types';
import {
  AccountBadge,
  getAccountDotClass,
  getColabConnectTooltip,
  getColabConnectURL,
  getSessionKey,
  getSubscriptionTierMeta,
  isAccountReadyForColab,
  isColabSession,
  ProviderBadge,
  SubscriptionTierBadge,
} from '../components/AccountBadge';
import type { NavTab } from '../components/Layout';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { useToast } from '../components/Toast';
import { useConfirm } from '../components/ui/ConfirmDialog';
import { buildJasnaStopWarningDescription, getNodeRunningJasnaInfo } from '../utils/jasnaNodeTasks';
import {
  COLAB_RUNTIME_HOURS_PRO_PLUS,
  COLAB_RUNTIME_HOURS_STANDARD,
  formatRuntimeHours,
  getColabKernelBadgeMeta,
  getSessionRuntimeStats,
  resolveSessionMaxRuntimeHours,
  type ColabRuntimeLimits,
} from '../utils/runtime';
import { CREATE_COLAB_BTN_TINTED_CLASS, CREATE_COLAB_DEVICE_LABEL } from '../constants/hardware';

interface DashboardProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  usage: UsageInfo | null;
  rawUsage?: UsageInfo | null;
  usageError: string;
  health: HealthInfo | null;
  jobs: Job[];
  taskPool?: TaskPoolSnapshot | null;
  colabBlockStopWhenJasnaRunning?: boolean;
  runtimeAlertIntervalHours?: number;
  colabRuntimeLimits?: ColabRuntimeLimits;
  onNavigate: (tab: NavTab, session?: string) => void;
  onOpenCreate: () => void;
  onOpenWizard: (source?: WizardSource) => void;
  onOpenRcloneFiles?: (session: string) => void;
  onRefresh: () => void;
}

const REQUIRED_SCOPES = [
  'openid',
  'https://www.googleapis.com/auth/cloud-platform',
  'https://www.googleapis.com/auth/userinfo.email',
  'https://www.googleapis.com/auth/colaboratory',
];

export const Dashboard: React.FC<DashboardProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  usage,
  rawUsage,
  usageError,
  health,
  jobs,
  taskPool,
  colabBlockStopWhenJasnaRunning = false,
  runtimeAlertIntervalHours = 6,
  colabRuntimeLimits,
  onNavigate,
  onOpenCreate,
  onOpenWizard,
  onRefresh,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [diagAccountId, setDiagAccountId] = useState<string>(() =>
    accountScope !== 'all' ? accountScope : accounts[0]?.id || 'default'
  );
  const [whoami, setWhoami] = useState<WhoAmIInfo | null>(null);
  const [loadingWhoami, setLoadingWhoami] = useState(false);
  const [historyList, setHistoryList] = useState<HistorySessionSummary[]>([]);
  const [busyOrphanKey, setBusyOrphanKey] = useState<string>('');

  const colabEnabled = Boolean(health?.colab_enabled);

  const loadDiagnostics = async (force = false, targetAccountId = diagAccountId) => {
    if (!colabEnabled) return;
    setLoadingWhoami(true);
    try {
      const [w, h] = await Promise.all([
        api.whoami(force, targetAccountId || undefined),
        api.listHistory().catch(() => ({ sessions: [] })),
      ]);
      setWhoami(w);
      setHistoryList(h.sessions || []);
    } finally {
      setLoadingWhoami(false);
    }
  };

  useEffect(() => {
    if (sessions.length === 0) return;
    setNowMs(Date.now());
    const timer = setInterval(() => setNowMs(Date.now()), 30000);
    return () => clearInterval(timer);
  }, [sessions.length]);

  useEffect(() => {
    if (colabEnabled) {
      void loadDiagnostics(false, diagAccountId);
    }
  }, [colabEnabled]);

  useEffect(() => {
    if (!colabEnabled) return;
    const preferred = accountScope !== 'all' && !accountScope.startsWith('provider:') ? accountScope : accounts[0]?.id || 'default';
    if (preferred !== diagAccountId) {
      setDiagAccountId(preferred);
      void loadDiagnostics(false, preferred);
    }
  }, [accountScope, colabEnabled]);

  const handleAdoptOrphan = async (session: SessionInfo) => {
    const key = getSessionKey(session);
    setBusyOrphanKey(`adopt:${key}`);
    try {
      const res = await api.adoptOrphanSession({
        account_id: session.account_id,
        endpoint: session.endpoint,
        key,
      });
      pushToast({
        type: 'success',
        title: `已纳管设备 ${res.session?.name || ''}`.trim(),
        detail: '现在可正常使用、配置与监控该节点',
      });
      onRefresh();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '纳管孤立设备失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyOrphanKey('');
    }
  };

  const handleStopSession = async (session: SessionInfo) => {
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

    if (session.is_orphan) {
      setBusyOrphanKey(`stop:${key}`);
    }
    try {
      if (session.is_orphan) {
        await api.stopOrphanSession({
          account_id: session.account_id,
          endpoint: session.endpoint,
          key,
        });
        pushToast({ type: 'success', title: `已释放孤立实例 ${label}` });
      } else {
        await api.stopSession(key);
        pushToast({ type: 'success', title: `已停止设备 ${label}` });
      }
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: session.is_orphan ? '释放孤立实例失败' : '停止失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      if (session.is_orphan) {
        setBusyOrphanKey('');
      }
    }
  };

  const copyCmd = async (text: string) => {
    await navigator.clipboard.writeText(text);
    pushToast({ type: 'success', title: '已复制到剪贴板' });
  };

  const runtimeAlertItems = sessions
    .filter((s) => !s.provider || s.provider === 'colab')
    .map((s) => ({
      session: s,
      stats: getSessionRuntimeStats(
        s.created_at,
        nowMs,
        runtimeAlertIntervalHours,
        resolveSessionMaxRuntimeHours(s, accounts, colabRuntimeLimits),
        undefined,
        colabRuntimeLimits
      ),
    }))
    .filter(
      (item): item is { session: SessionInfo; stats: NonNullable<ReturnType<typeof getSessionRuntimeStats>> } =>
        Boolean(item.stats && (item.stats.inFinalCountdown || item.stats.milestoneHours > 0))
    );

  const localCount = sessions.filter((s) => s.provider === 'local').length;
  const sshCount = sessions.filter((s) => s.provider === 'ssh').length;
  const colabCount = sessions.filter((s) => !s.provider || s.provider === 'colab').length;

  const hasFinalCountdown = runtimeAlertItems.some((item) => item.stats.inFinalCountdown);
  const hasCriticalRuntime = runtimeAlertItems.some((item) => item.stats.level === 'critical');
  const hasWarningRuntime = runtimeAlertItems.some((item) => item.stats.level === 'warning');
  const totalActiveNodeCount = (allSessions || sessions).filter((s) => !s.is_orphan).length;

  const renderRecentJobsCard = (extraClassName = '') => (
    <div className={`rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 ${extraClassName}`}>
      <div className="flex items-center justify-between mb-3">
        <h2 className="text-base font-semibold">最近任务活动</h2>
        <button
          type="button"
          onClick={() => onNavigate('devices')}
          className="text-xs text-amber-600 dark:text-amber-500 hover:underline cursor-pointer"
        >
          前往设备管理
        </button>
      </div>
      {jobs.length === 0 ? (
        <div className="text-xs text-slate-500 py-4 text-center">本次服务启动后暂无后台任务记录</div>
      ) : (
        <div className="divide-y divide-slate-200 dark:divide-slate-800">
          {jobs.slice(0, 6).map((j) => {
            const matchedAcc = accounts.find((a) => a.id === j.account_id || a.name === j.account_name);
            return (
              <div key={j.id} className="py-2.5 flex items-center justify-between gap-4 text-xs">
                <div className="flex items-center gap-2.5 min-w-0">
                  <span className="px-2 py-0.5 rounded-md font-mono uppercase bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300 shrink-0">
                    {j.type}
                  </span>
                  {j.account_name && <AccountBadge name={j.account_name} color={matchedAcc?.color} compact />}
                  <span className="font-medium truncate">{j.title}</span>
                </div>
                <div className="flex items-center gap-3 shrink-0">
                  <span
                    className={`px-2 py-0.5 rounded-full font-medium ${
                      j.status === 'succeeded'
                        ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                        : j.status === 'failed'
                        ? 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                        : j.status === 'retrying'
                        ? 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
                        : j.status === 'running'
                        ? 'bg-sky-500/15 text-sky-600 dark:text-sky-400'
                        : 'bg-slate-500/15 text-slate-500 dark:text-slate-400'
                    }`}
                  >
                    {j.status === 'retrying' ? `等待重试 (第${j.attempt || 1}次)` : j.status}
                  </span>
                  <span className="text-slate-500 font-mono">{new Date(j.created_at).toLocaleTimeString()}</span>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);

  return (
    <div className="w-full space-y-6">
      {totalActiveNodeCount === 0 && (
        <div className="rounded-2xl border border-amber-500/35 bg-gradient-to-r from-amber-500/10 via-amber-500/5 to-transparent p-5 space-y-3.5">
          <div className="space-y-1.5 min-w-0">
            <div className="inline-flex items-center gap-1.5 text-xs font-semibold text-amber-500">
              <Sparkles className="w-4 h-4" /> 快速开始 · 3 步开启视频修复与远端算力
            </div>
            <h2 className="text-base font-bold text-slate-900 dark:text-slate-100">
              ① 添加算力设备 → ② 成为在线节点 → ③ 部署并使用 Jasna 工作室
            </h2>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              本机 Linux GPU 与私有 SSH 服务器可直接成为算力节点；Google Colab 需先登录账号再创建设备。
            </p>
          </div>
          <div className="flex flex-wrap items-center justify-end gap-2">
            <button
              type="button"
              onClick={() => onOpenWizard()}
              className="inline-flex items-center gap-1.5 px-4 py-2.5 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-bold shadow-sm cursor-pointer"
            >
              <Sparkles className="w-4 h-4" /> 打开创建向导
            </button>
            <button
              type="button"
              onClick={() => onNavigate('devices')}
              className="inline-flex items-center gap-1.5 px-3.5 py-2.5 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer"
            >
              <Server className="w-3.5 h-3.5" /> 算力节点管理
            </button>
          </div>
        </div>
      )}
      {colabEnabled && usage?.low_balance_alert && (
        <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 px-3.5 py-2.5 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5">
          <div className="flex items-start sm:items-center gap-2.5 text-rose-700 dark:text-rose-200 min-w-0 flex-1">
            <AlertTriangle className="w-4 h-4 text-rose-400 shrink-0 mt-0.5 sm:mt-0" />
            <div className="min-w-0 space-y-0.5">
              <div className="text-xs font-semibold">计算单元余额低于预警阈值</div>
              <div className="text-[11px] opacity-80">
                当前剩余 {usage.balance.toFixed(2)} compute units，请及时清理闲置设备或补充算力。
              </div>
            </div>
          </div>
          <a
            href="https://colab.research.google.com/signup"
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-rose-500 hover:bg-rose-400 text-white text-xs font-semibold shrink-0 self-end sm:self-center"
          >
            管理配额 <ExternalLink className="w-3.5 h-3.5" />
          </a>
        </div>
      )}

      {runtimeAlertItems.length > 0 && (
        <div
          className={`rounded-xl border px-3.5 py-2.5 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 ${
            hasFinalCountdown || hasCriticalRuntime
              ? 'border-rose-500/40 bg-rose-500/10 text-rose-800 dark:text-rose-200'
              : hasWarningRuntime
              ? 'border-amber-500/40 bg-amber-500/10 text-amber-800 dark:text-amber-200'
              : 'border-sky-500/40 bg-sky-500/10 text-sky-800 dark:text-sky-200'
          }`}
        >
          <div className="flex items-start sm:items-center gap-2.5 min-w-0 flex-1">
            <Clock
              className={`w-4 h-4 shrink-0 mt-0.5 sm:mt-0 ${
                hasFinalCountdown || hasCriticalRuntime
                  ? 'text-rose-400'
                  : hasWarningRuntime
                  ? 'text-amber-400'
                  : 'text-sky-400'
              }`}
            />
            <div className="space-y-1 min-w-0">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                <span className="text-xs font-semibold">
                  {hasFinalCountdown ? '设备即将到达强制回收上限' : '设备剩余使用时间预警'}
                </span>
                <span className="text-[11px] opacity-75">
                  {hasFinalCountdown
                    ? '剩余使用时间不足 30 分钟'
                    : `Pro+ / Ultra ${formatRuntimeHours(colabRuntimeLimits?.proPlusHours ?? COLAB_RUNTIME_HOURS_PRO_PLUS)}h · Pro 及其他 ${formatRuntimeHours(colabRuntimeLimits?.proHours ?? COLAB_RUNTIME_HOURS_STANDARD)}h`}
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {runtimeAlertItems.map(({ session: s, stats }) => {
                  const name = s.is_orphan ? s.endpoint : s.name;
                  return (
                    <span
                      key={`${getSessionKey(s)}-${s.endpoint}`}
                      title={`上限 ${formatRuntimeHours(stats.maxRuntimeHours)}h`}
                      className="inline-flex flex-wrap items-center gap-x-1.5 px-2 py-0.5 rounded-md border border-current/15 bg-white/50 dark:bg-slate-950/35 text-[11px] font-mono tabular-nums"
                    >
                      <span className="font-semibold">
                        {s.account_name ? `[${s.account_name}] ` : ''}
                        {name}
                      </span>
                      <span>剩 {stats.remainingText}</span>
                      <span className="opacity-75">· 预计 {stats.expiresAtText} 回收</span>
                      {stats.inFinalCountdown && (
                        <span className="font-semibold text-rose-500 dark:text-rose-300">最后30m!</span>
                      )}
                    </span>
                  );
                })}
              </div>
            </div>
          </div>
          <button
            type="button"
            onClick={() => onNavigate('devices')}
            className={`px-3 py-1.5 rounded-lg text-xs font-semibold shrink-0 self-end sm:self-center cursor-pointer ${
              hasFinalCountdown || hasCriticalRuntime
                ? 'bg-rose-500 text-white hover:bg-rose-400'
                : hasWarningRuntime
                ? 'bg-amber-500 text-slate-950 hover:bg-amber-400'
                : 'bg-sky-500 text-slate-950 hover:bg-sky-400'
            }`}
          >
            管理设备
          </button>
        </div>
      )}

      {/* Top Metrics */}
      <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-4">
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>活跃算力节点</span>
            <Server className="w-4 h-4 text-emerald-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">{sessions.length}</div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400 flex items-center justify-between">
            <span>
              {[
                ...(localCount > 0 || health?.local_node_enabled ? [`本机 ${localCount}`] : []),
                `SSH ${sshCount}`,
                ...(colabEnabled ? [`Colab ${colabCount}`] : []),
              ].join(' · ')}
            </span>
            <button type="button" onClick={() => onNavigate('devices')} className="text-sky-500 hover:underline cursor-pointer">
              节点管理
            </button>
          </div>
        </div>

        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>Jasna 工作室</span>
            <Film className="w-4 h-4 text-amber-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">
            {sessions.filter((s) => s.status !== 'OFFLINE' && s.status !== 'ERROR').length} 在线
          </div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400 flex items-center justify-between">
            <span>视频编码修复 / 批量队列</span>
            <button type="button" onClick={() => onNavigate('jasna')} className="text-amber-500 hover:underline cursor-pointer">
              进入工作室
            </button>
          </div>
        </div>

        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>后台任务队列</span>
            <Play className="w-4 h-4 text-sky-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">{jobs.length}</div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            运行中 {jobs.filter((j) => j.status === 'running').length} · 已完成{' '}
            {jobs.filter((j) => j.status === 'succeeded').length}
          </div>
        </div>

        {colabEnabled ? (
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
            <div className="flex items-center justify-between gap-2 text-xs text-slate-500 dark:text-slate-400">
              <span>Colab 计算单元余额</span>
              <Activity className="w-4 h-4 text-amber-500" />
            </div>
            <div className="mt-2 text-2xl font-bold tracking-tight">
              {usage ? usage.balance.toFixed(2) : usageError ? '获取失败' : '--'}
            </div>
            <div className="mt-1 text-xs text-slate-500 dark:text-slate-400 flex items-center justify-between">
              <span>{usage ? `速率 ${usage.usage_rate_hourly.toFixed(2)}/hr · 历史 ${historyList.length}` : usageError || '正在查询...'}</span>
              <a
                href="https://colab.research.google.com/signup"
                target="_blank"
                rel="noreferrer"
                className="text-amber-500 hover:underline inline-flex items-center gap-0.5"
              >
                充值 <ExternalLink className="w-3 h-3" />
              </a>
            </div>
          </div>
        ) : (
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
            <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
              <span>控制面运行状态</span>
              <ShieldCheck className="w-4 h-4 text-violet-500" />
            </div>
            <div className="mt-2 text-2xl font-bold tracking-tight">{health?.product_name || 'Jasna Studio'}</div>
            <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
              {health?.os || '-'} · Go {health?.go_version?.replace('go', '') || '-'}
            </div>
          </div>
        )}
      </div>

      {/* Primary Compute Node Matrix (Full Width) */}
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-base font-semibold">活跃算力节点矩阵</h2>
            <p className="text-xs text-slate-500 dark:text-slate-400">聚合已接入的本机 Linux GPU、私有 SSH 服务器与 Colab 节点</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => onNavigate('devices')}
              className="text-xs px-3 py-1.5 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              节点管理
            </button>
            {colabEnabled && hasReadyColabAccount && (
              <button
                type="button"
                onClick={onOpenCreate}
                className={`inline-flex items-center gap-1.5 text-xs px-3 py-1.5 rounded-lg ${CREATE_COLAB_BTN_TINTED_CLASS}`}
              >
                <Cloud className="w-3.5 h-3.5" /> {CREATE_COLAB_DEVICE_LABEL}
              </button>
            )}
            <button
              type="button"
              onClick={() => onOpenWizard()}
              className="inline-flex items-center gap-1 text-xs px-3 py-1.5 rounded-lg bg-amber-500 text-slate-950 font-semibold hover:bg-amber-400 cursor-pointer"
            >
              <Plus className="w-3.5 h-3.5" /> 添加节点
            </button>
          </div>
        </div>

        {sessions.length === 0 ? (
          <NodeRequiredEmptyState
            featureTitle="算力节点矩阵"
            featureDesc="接入本机 Linux GPU、私有 SSH 服务器或创建 Google Colab 设备后，即可在此统一调度所有算力节点。"
            totalNodeCount={totalActiveNodeCount}
            accountScope={accountScope}
            colabEnabled={colabEnabled}
            hasReadyColabAccount={hasReadyColabAccount}
            onResetScope={() => onChangeAccountScope?.('all')}
            onOpenWizard={onOpenWizard}
            onNavigate={onNavigate}
            onOpenCreateColab={onOpenCreate}
          />
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
            {sessions.map((s) => {
              const sessionKey = getSessionKey(s);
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
              const hwSummary = [s.hardware, s.os_info || s.shape].filter(Boolean).join(' · ') || '-';
              const kernelMeta = getColabKernelBadgeMeta(s, nowMs);
              const colabUrl = getColabConnectURL(s);
              return (
                <div
                  key={`${sessionKey}-${s.endpoint}`}
                  className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-4 flex flex-col gap-3 min-w-0"
                >
                  {/* Row 1: Node Identity + Provider & Status */}
                  <div className="flex items-center justify-between gap-2 min-w-0">
                    <div className="flex items-center gap-2 min-w-0">
                      <div
                        className={`p-2 rounded-lg shrink-0 ${
                          s.variant === 'GPU' || s.provider === 'local' || s.provider === 'ssh'
                            ? 'bg-emerald-500/15 text-emerald-400'
                            : s.variant === 'TPU'
                            ? 'bg-violet-500/15 text-violet-400'
                            : 'bg-sky-500/15 text-sky-400'
                        }`}
                      >
                        {s.variant === 'GPU' || s.provider === 'local' || s.provider === 'ssh' ? (
                          <Flame className="w-4 h-4" />
                        ) : s.variant === 'TPU' ? (
                          <Sparkles className="w-4 h-4" />
                        ) : (
                          <Cpu className="w-4 h-4" />
                        )}
                      </div>
                      {s.provider === 'ssh' && s.account_color && (
                        <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(s.account_color)}`} />
                      )}
                      <span className="font-semibold text-sm truncate" title={s.is_orphan ? '孤立会话 [?]' : s.name}>
                        {s.is_orphan ? '孤立会话 [?]' : s.name}
                      </span>
                    </div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <ProviderBadge provider={s.provider} compact />
                      <span
                        className={`text-[10px] px-1.5 py-0.5 rounded-full font-medium whitespace-nowrap shrink-0 ${
                          s.status === 'OFFLINE' || s.status === 'ERROR'
                            ? 'bg-rose-500/20 text-rose-400'
                            : s.status === 'BUSY'
                            ? 'bg-amber-500/20 text-amber-400'
                            : 'bg-emerald-500/20 text-emerald-400'
                        }`}
                      >
                        {s.status}
                      </span>
                      {kernelMeta &&
                        (kernelMeta.mismatch ||
                          (s.colab_status_source === 'runtime_api' &&
                            (s.colab_kernel_status === 'BUSY' || s.colab_kernel_status === 'STARTING'))) && (
                          <span
                            title={kernelMeta.tooltip}
                            className={`text-[10px] px-1.5 py-0.5 rounded-full font-medium whitespace-nowrap shrink-0 ${kernelMeta.badgeClass}`}
                          >
                            {kernelMeta.compactText}
                          </span>
                        )}
                    </div>
                  </div>

                  {/* Row 2: Endpoint + Colab Account */}
                  <div className="flex items-center justify-between gap-2 text-xs text-slate-500 min-w-0">
                    <span className="font-mono truncate" title={s.endpoint}>
                      {s.endpoint}
                    </span>
                    {isColabSession(s) && (
                      <AccountBadge
                        name={s.account_name}
                        color={s.account_color}
                        email={s.account_email}
                        compact
                      />
                    )}
                  </div>

                  {/* Row 3: Hardware & OS Summary Strip */}
                  <div
                    className="rounded-lg bg-slate-100 dark:bg-slate-900/90 border border-slate-200/70 dark:border-slate-800/80 px-2.5 py-1.5 text-[11px] font-medium text-slate-600 dark:text-slate-300 truncate"
                    title={hwSummary}
                  >
                    {hwSummary}
                  </div>

                  {/* Row 4: Optional Runtime Countdown */}
                  {runtimeStats && (
                    <div className="space-y-1 text-[11px]">
                      <div className="flex items-center justify-between gap-2">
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
                        <span
                          className="font-mono text-slate-400"
                          title={`单次运行时上限 ${formatRuntimeHours(runtimeStats.maxRuntimeHours)}h`}
                        >
                          预计 {runtimeStats.expiresAtText} 回收 · {formatRuntimeHours(runtimeStats.maxRuntimeHours)}h
                        </span>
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

                  {/* Row 5: Quick Actions Footer */}
                  <div className="flex flex-wrap items-center gap-1.5 pt-2 mt-auto border-t border-slate-200/60 dark:border-slate-800/70">
                    {s.is_orphan ? (
                      <>
                        <button
                          type="button"
                          onClick={() => void handleAdoptOrphan(s)}
                          disabled={busyOrphanKey === `adopt:${sessionKey}` || busyOrphanKey === `stop:${sessionKey}`}
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 hover:bg-emerald-500/25 cursor-pointer font-medium disabled:opacity-60"
                        >
                          {busyOrphanKey === `adopt:${sessionKey}` ? (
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
                            className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-orange-500/15 text-orange-600 dark:text-orange-400 hover:bg-orange-500/25 font-medium"
                          >
                            <ExternalLink className="w-3.5 h-3.5" /> 官网
                          </a>
                        )}
                        <button
                          type="button"
                          onClick={() => void handleStopSession(s)}
                          disabled={busyOrphanKey === `stop:${sessionKey}` || busyOrphanKey === `adopt:${sessionKey}`}
                          className="ml-auto inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 cursor-pointer disabled:opacity-60"
                        >
                          {busyOrphanKey === `stop:${sessionKey}` ? (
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
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-amber-500/15 text-amber-600 dark:text-amber-500 hover:bg-amber-500/25 cursor-pointer font-medium"
                        >
                          <Film className="w-3.5 h-3.5" /> Jasna
                        </button>
                        <button
                          type="button"
                          onClick={() => onNavigate('terminal', sessionKey)}
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
                        >
                          <TerminalSquare className="w-3.5 h-3.5 text-emerald-500 dark:text-emerald-400" /> 终端
                        </button>
                        <button
                          type="button"
                          onClick={() => onNavigate('files', sessionKey)}
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
                        >
                          <FolderOpen className="w-3.5 h-3.5 text-amber-500 dark:text-amber-400" /> 文件
                        </button>
                        {(s.capabilities?.supports_restart_kernel ?? s.capabilities?.can_restart_kernel) && (
                          <button
                            type="button"
                            onClick={() => onNavigate('workbench', sessionKey)}
                            className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
                          >
                            <Code2 className="w-3.5 h-3.5 text-sky-500 dark:text-sky-400" /> 工作台
                          </button>
                        )}
                        {colabUrl && (
                          <a
                            href={colabUrl}
                            target="_blank"
                            rel="noopener noreferrer"
                            title={getColabConnectTooltip(s)}
                            className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-orange-500/15 text-orange-600 dark:text-orange-400 hover:bg-orange-500/25 font-medium"
                          >
                            <ExternalLink className="w-3.5 h-3.5" /> 官网
                          </a>
                        )}
                        {(s.capabilities?.supports_stop ?? s.capabilities?.can_stop) && (() => {
                          const stopBlockedByJasna =
                            Boolean(colabBlockStopWhenJasnaRunning) &&
                            getNodeRunningJasnaInfo(s, taskPool).running;
                          return (
                            <button
                              type="button"
                              onClick={() => handleStopSession(s)}
                              disabled={stopBlockedByJasna}
                              title={
                                stopBlockedByJasna
                                  ? '当前有 Jasna 任务正在运行，系统设置已禁止释放设备'
                                  : '停止并释放 Colab 设备'
                              }
                              className="ml-auto inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                            >
                              <Square className="w-3 h-3 fill-current" /> 停止
                            </button>
                          );
                        })()}
                      </>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Secondary Tier: Colab Accounts & Auth Diagnostics (or Activity + Node Mode when Colab disabled) */}
      {colabEnabled ? (
        <>
          <div className="grid grid-cols-1 lg:grid-cols-12 gap-6">
            <div className="lg:col-span-7 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
              <div className="flex items-center justify-between gap-2">
                <div>
                  <h2 className="text-base font-semibold">Colab 多账号配额与设备</h2>
                  <p className="text-xs text-slate-500 dark:text-slate-400">
                    点击账号卡片可按该账号过滤全站设备与配额视图（再次点击恢复全部）
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => onNavigate('accounts')}
                  className="text-xs px-2.5 py-1 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer shrink-0"
                >
                  管理账号
                </button>
              </div>
              {accounts.filter((a) => a.enabled).length === 0 ? (
                <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-800 p-6 text-center space-y-2.5 text-xs">
                  <div className="font-medium text-slate-600 dark:text-slate-300">尚未添加或启用 Google Colab 账号</div>
                  <p className="text-slate-500">请先添加并授权 Google 账号，随后即可按账号独立创建云端算力实例。</p>
                  <button
                    type="button"
                    onClick={() => onOpenWizard('colab')}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer"
                  >
                    <Sparkles className="w-3.5 h-3.5" /> 引导登录账号
                  </button>
                </div>
              ) : (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  {accounts
                    .filter((a) => a.enabled)
                    .map((acc) => {
                      const active = accountScope === acc.id;
                      const usageItem = rawUsage?.accounts?.find((u) => u.account_id === acc.id);
                      const balance = usageItem?.balance ?? acc.balance;
                      const devCount = (allSessions || sessions).filter(
                        (s) => isColabSession(s) && (s.account_id || 'default') === acc.id
                      ).length;
                      return (
                        <button
                          key={acc.id}
                          type="button"
                          onClick={() => onChangeAccountScope?.(active ? 'all' : acc.id)}
                          className={`text-left rounded-xl border p-3 transition-all cursor-pointer ${
                            active
                              ? 'border-amber-500 bg-amber-500/10 shadow-sm'
                              : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-amber-500/40'
                          }`}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <div className="flex items-center gap-1.5 min-w-0">
                              <span className={`w-2.5 h-2.5 rounded-full shrink-0 ${getAccountDotClass(acc.color)}`} />
                              <span className="text-xs font-semibold truncate">{acc.name}</span>
                              <SubscriptionTierBadge
                                tier={usageItem?.subscription_tier ?? acc.subscription_tier}
                                source={usageItem?.subscription_tier_source ?? acc.subscription_tier_source}
                                compact
                              />
                            </div>
                            {acc.low_balance_alert && (
                              <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-rose-500/15 text-rose-400 font-medium shrink-0">
                                低配额
                              </span>
                            )}
                          </div>
                          <div className="text-[11px] text-slate-500 dark:text-slate-400 truncate mt-1">
                            {acc.email || (acc.credentials_set ? '已配置凭据' : '未授权')}
                          </div>
                          <div className="flex items-center justify-between text-xs mt-2 pt-2 border-t border-slate-200/70 dark:border-slate-800/70">
                            <span className="font-mono font-semibold text-amber-500">
                              {balance !== undefined ? `${balance.toFixed(1)} CU` : '--'}
                            </span>
                            <span className="text-slate-500 dark:text-slate-400">{devCount} 台设备</span>
                          </div>
                        </button>
                      );
                    })}
                </div>
              )}
            </div>

            <div className="lg:col-span-5 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="text-base font-semibold">Colab 身份与权限诊断</h2>
                <div className="flex items-center gap-1.5">
                  {accounts.length > 1 && (
                    <select
                      value={diagAccountId}
                      onChange={(e) => {
                        const nextId = e.target.value;
                        setDiagAccountId(nextId);
                        void loadDiagnostics(false, nextId);
                      }}
                      className="text-xs px-2 py-1 rounded-lg border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 max-w-[130px]"
                    >
                      {accounts.map((acc) => (
                        <option key={acc.id} value={acc.id}>
                          {acc.name}
                        </option>
                      ))}
                    </select>
                  )}
                  <button
                    onClick={() => void loadDiagnostics(true, diagAccountId)}
                    disabled={loadingWhoami}
                    className="text-xs px-2.5 py-1 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                  >
                    {loadingWhoami ? '检测中...' : '重新检测'}
                  </button>
                </div>
              </div>

              {whoami ? (
                <div className="space-y-3 text-xs">
                  <div className="flex items-center justify-between py-1 border-b border-slate-200 dark:border-slate-800">
                    <span className="text-slate-500">Auth Provider</span>
                    <span className="font-mono font-semibold uppercase">{whoami.auth_provider || health?.auth_mode}</span>
                  </div>
                  <div className="flex items-center justify-between py-1 border-b border-slate-200 dark:border-slate-800">
                    <span className="text-slate-500">账号邮箱</span>
                    <span className="font-mono truncate max-w-[180px]">{whoami.email || '未知'}</span>
                  </div>
                  <div className="flex items-center justify-between py-1 border-b border-slate-200 dark:border-slate-800">
                    <span className="text-slate-500">Token 有效期</span>
                    <span className="font-mono">{whoami.expires_in || '-'}</span>
                  </div>
                  {(() => {
                    const matchedAcc = accounts.find((a) => a.id === (whoami.account_id || diagAccountId));
                    const tier = whoami.subscription_tier || matchedAcc?.subscription_tier;
                    const source = whoami.subscription_tier_source || matchedAcc?.subscription_tier_source;
                    const tierMeta = getSubscriptionTierMeta(tier, source);
                    return (
                      <div className="flex items-center justify-between gap-2 py-1 border-b border-slate-200 dark:border-slate-800">
                        <span className="text-slate-500">会员等级</span>
                        <div className="flex items-center gap-1.5">
                          {tierMeta ? (
                            <SubscriptionTierBadge tier={tier} source={source} compact />
                          ) : (
                            <span className="text-slate-400">未检测</span>
                          )}
                        </div>
                      </div>
                    );
                  })()}

                  {whoami.error ? (
                    <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 space-y-1.5 text-amber-800 dark:text-amber-200">
                      <div className="font-semibold">tokeninfo 校验请求失败</div>
                      <div className="opacity-80 break-all">{whoami.error}</div>
                      {whoami.hint && <div className="text-amber-700 dark:text-amber-300">{whoami.hint}</div>}
                    </div>
                  ) : (
                    <div className="space-y-1.5">
                      <div className="text-slate-500 font-medium">Colab 必需 OAuth Scope 检查：</div>
                      {REQUIRED_SCOPES.map((sc) => {
                        const ok = whoami.scopes?.includes(sc);
                        const short = sc.split('/').pop() || sc;
                        return (
                          <div key={sc} className="flex items-center justify-between">
                            <span className="font-mono text-[11px] text-slate-400">{short}</span>
                            {ok ? (
                              <span className="inline-flex items-center gap-1 text-emerald-400">
                                <CheckCircle2 className="w-3.5 h-3.5" /> 正常
                              </span>
                            ) : (
                              <span className="text-rose-400 font-medium">缺失</span>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}

                  {!whoami.healthy && whoami.fix_command && (
                    <div className="pt-2 space-y-1.5">
                      <div className="flex items-center justify-between">
                        <span className="text-slate-400">ADC 一键重签命令：</span>
                        <button
                          type="button"
                          onClick={() => copyCmd(whoami.fix_command!)}
                          className="inline-flex items-center gap-1 text-amber-600 dark:text-amber-400 hover:underline cursor-pointer"
                        >
                          <Copy className="w-3 h-3" /> 复制
                        </button>
                      </div>
                      <pre className="p-2.5 rounded-lg bg-slate-950 border border-slate-800 text-[10px] font-mono text-slate-300 overflow-x-auto">
                        {whoami.fix_command}
                      </pre>
                    </div>
                  )}
                </div>
              ) : (
                <div className="text-xs text-slate-400 py-8 text-center">正在检测凭据状态...</div>
              )}
            </div>
          </div>

          {/* Recent Jobs */}
          {renderRecentJobsCard()}
        </>
      ) : (
        <div className="grid grid-cols-1 lg:grid-cols-12 gap-6">
          {/* Recent Jobs */}
          {renderRecentJobsCard('lg:col-span-8')}

          {/* Multi-Node Summary Card */}
          <div className="lg:col-span-4 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
            <h2 className="text-base font-semibold">Jasna Studio 多节点模式</h2>
            <div className="space-y-2.5 text-xs">
              {health?.local_node_enabled && (
                <div className="flex items-center justify-between py-1.5 border-b border-slate-200 dark:border-slate-800">
                  <span className="text-slate-500">本机 Linux GPU</span>
                  <span className="font-medium text-emerald-400">已启用</span>
                </div>
              )}
              <div className="flex items-center justify-between py-1.5 border-b border-slate-200 dark:border-slate-800">
                <span className="text-slate-500">私有 SSH 服务器</span>
                <span className="font-mono text-sky-400">{health?.enabled_ssh_count ?? 0} / {health?.ssh_node_count ?? 0} 已启用</span>
              </div>
              <div className="flex items-center justify-between py-1.5 border-b border-slate-200 dark:border-slate-800">
                <span className="text-slate-500">Google Colab 扩展</span>
                <span className="text-slate-400">已关闭（可在系统设置开启）</span>
              </div>
              <div className="pt-2 flex flex-col gap-2">
                <button
                  type="button"
                  onClick={() => onOpenWizard()}
                  className="w-full py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer inline-flex items-center justify-center gap-1.5"
                >
                  <Sparkles className="w-3.5 h-3.5" /> 打开节点创建向导
                </button>
                <button
                  type="button"
                  onClick={() => onNavigate('devices')}
                  className="w-full py-2 rounded-xl bg-sky-500/15 hover:bg-sky-500/25 text-sky-400 font-semibold cursor-pointer"
                >
                  管理 SSH / 本机算力节点
                </button>
                <button
                  type="button"
                  onClick={() => onOpenWizard('colab')}
                  className="w-full py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-500 dark:text-slate-300 cursor-pointer"
                >
                  接入 Google Colab (登录账号并创建设备)
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
