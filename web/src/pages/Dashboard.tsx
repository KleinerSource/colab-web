import React, { useEffect, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Clock,
  Code2,
  Copy,
  Cpu,
  ExternalLink,
  Flame,
  Play,
  Plus,
  Server,
  ShieldCheck,
  Sparkles,
  Square,
  TerminalSquare,
} from 'lucide-react';
import { api } from '../api/client';
import type { AccountSummary, HealthInfo, HistorySessionSummary, Job, SessionInfo, UsageInfo, WhoAmIInfo } from '../types';
import { AccountBadge, getAccountDotClass, getSessionKey } from '../components/AccountBadge';
import type { NavTab } from '../components/Layout';
import { useToast } from '../components/Toast';
import { getSessionRuntimeStats } from '../utils/runtime';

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
  runtimeAlertIntervalHours?: number;
  onNavigate: (tab: NavTab, session?: string) => void;
  onOpenCreate: () => void;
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
  runtimeAlertIntervalHours = 6,
  onNavigate,
  onOpenCreate,
  onRefresh,
}) => {
  const { pushToast } = useToast();
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [diagAccountId, setDiagAccountId] = useState<string>(() =>
    accountScope !== 'all' ? accountScope : accounts[0]?.id || 'default'
  );
  const [whoami, setWhoami] = useState<WhoAmIInfo | null>(null);
  const [loadingWhoami, setLoadingWhoami] = useState(false);
  const [historyList, setHistoryList] = useState<HistorySessionSummary[]>([]);

  const loadDiagnostics = async (force = false, targetAccountId = diagAccountId) => {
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
    loadDiagnostics(false, diagAccountId);
  }, []);

  useEffect(() => {
    const preferred = accountScope !== 'all' ? accountScope : accounts[0]?.id || 'default';
    if (preferred !== diagAccountId) {
      setDiagAccountId(preferred);
      void loadDiagnostics(false, preferred);
    }
  }, [accountScope]);

  const handleStopSession = async (session: SessionInfo) => {
    const key = getSessionKey(session);
    const label = session.account_name ? `[${session.account_name}] ${session.name}` : session.name;
    if (!confirm(`确定要手动停止并释放设备 "${label}" 吗？`)) return;
    try {
      await api.stopSession(key);
      pushToast({ type: 'success', title: `已停止设备 ${label}` });
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '停止失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  const copyCmd = async (text: string) => {
    await navigator.clipboard.writeText(text);
    pushToast({ type: 'success', title: '已复制到剪贴板' });
  };

  const runtimeAlertItems = sessions
    .map((s) => ({
      session: s,
      stats: getSessionRuntimeStats(s.created_at, nowMs, runtimeAlertIntervalHours),
    }))
    .filter(
      (item): item is { session: SessionInfo; stats: NonNullable<ReturnType<typeof getSessionRuntimeStats>> } =>
        Boolean(item.stats && (item.stats.inFinalCountdown || item.stats.milestoneHours > 0))
    );

  const hasFinalCountdown = runtimeAlertItems.some((item) => item.stats.inFinalCountdown);
  const hasCriticalRuntime = runtimeAlertItems.some((item) => item.stats.level === 'critical');
  const hasWarningRuntime = runtimeAlertItems.some((item) => item.stats.level === 'warning');

  return (
    <div className="space-y-6 max-w-7xl mx-auto">
      {usage?.low_balance_alert && (
        <div className="rounded-2xl border border-rose-500/40 bg-rose-500/10 p-4 flex items-center justify-between gap-4">
          <div className="flex items-center gap-3 text-rose-300">
            <AlertTriangle className="w-5 h-5 text-rose-400 shrink-0" />
            <div>
              <div className="text-sm font-semibold">计算单元余额低于预警阈值</div>
              <div className="text-xs opacity-80">
                当前剩余 {usage.balance.toFixed(2)} compute units，请及时清理闲置设备或补充算力。
              </div>
            </div>
          </div>
          <a
            href="https://colab.research.google.com/signup"
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500 text-white text-xs font-semibold shrink-0"
          >
            管理配额 <ExternalLink className="w-3.5 h-3.5" />
          </a>
        </div>
      )}

      {runtimeAlertItems.length > 0 && (
        <div
          className={`rounded-2xl border p-4 flex flex-wrap items-center justify-between gap-4 ${
            hasFinalCountdown || hasCriticalRuntime
              ? 'border-rose-500/40 bg-rose-500/10 text-rose-200'
              : hasWarningRuntime
              ? 'border-amber-500/40 bg-amber-500/10 text-amber-200'
              : 'border-sky-500/40 bg-sky-500/10 text-sky-200'
          }`}
        >
          <div className="flex items-start gap-3 min-w-0">
            <Clock
              className={`w-5 h-5 shrink-0 mt-0.5 ${
                hasFinalCountdown || hasCriticalRuntime
                  ? 'text-rose-400'
                  : hasWarningRuntime
                  ? 'text-amber-400'
                  : 'text-sky-400'
              }`}
            />
            <div className="space-y-1 min-w-0">
              <div className="text-sm font-semibold">
                {hasFinalCountdown
                  ? '设备即将到达 24h 强制回收上限（剩余使用时间不足 30 分钟）'
                  : '设备剩余使用时间预警（Colab 单次运行时上限约 24 小时）'}
              </div>
              <div className="text-xs opacity-90 flex flex-wrap gap-x-3 gap-y-1">
                {runtimeAlertItems.map(({ session: s, stats }) => {
                  const name = s.is_orphan ? s.endpoint : s.name;
                  return (
                    <span key={`${getSessionKey(s)}-${s.endpoint}`} className="font-mono">
                      {s.account_name ? `[${s.account_name}] ` : ''}
                      {name}: 剩余使用时间 {stats.remainingText}（预计 {stats.expiresAtText} 回收）
                      {stats.inFinalCountdown ? ' (最后30m!)' : ''}
                    </span>
                  );
                })}
              </div>
            </div>
          </div>
          <button
            type="button"
            onClick={() => onNavigate('devices')}
            className={`px-3 py-1.5 rounded-xl text-xs font-semibold shrink-0 cursor-pointer ${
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
            <span>计算单元余额</span>
            <Activity className="w-4 h-4 text-amber-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">
            {usage ? usage.balance.toFixed(2) : usageError ? '获取失败' : '--'}
          </div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400 flex items-center justify-between">
            <span>{usage ? `消耗速率: ${usage.usage_rate_hourly.toFixed(2)}/hr` : usageError || '正在查询...'}</span>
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

        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>活跃 Colab 设备</span>
            <Server className="w-4 h-4 text-emerald-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">{sessions.length}</div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            {usage?.estimated_hours_remaining
              ? `按当前速率预计可用 ${usage.estimated_hours_remaining.toFixed(1)} 小时`
              : `服务端活跃分配: ${usage?.active_assignments ?? 0}`}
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

        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>历史归档会话</span>
            <ShieldCheck className="w-4 h-4 text-violet-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">{historyList.length}</div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            CLI 版本 {health?.cli_version || '-'} · Go {health?.go_version?.replace('go', '') || '-'}
          </div>
        </div>
      </div>

      {/* Multi-Account Quota & Status Strip */}
      {accounts.length > 1 && (
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4 space-y-3">
          <div className="flex items-center justify-between gap-2">
            <div>
              <h2 className="text-sm font-semibold">多账号配额与设备总览</h2>
              <p className="text-[11px] text-slate-500 dark:text-slate-400">
                点击账号卡片可按该账号过滤全站设备与配额视图（再次点击恢复全部）
              </p>
            </div>
            <button
              onClick={() => onNavigate('accounts')}
              className="text-xs px-2.5 py-1 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer shrink-0"
            >
              管理账号
            </button>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
            {accounts
              .filter((a) => a.enabled)
              .map((acc) => {
                const active = accountScope === acc.id;
                const usageItem = rawUsage?.accounts?.find((u) => u.account_id === acc.id);
                const balance = usageItem?.balance ?? acc.balance;
                const devCount = (allSessions || sessions).filter(
                  (s) => (s.account_id || 'default') === acc.id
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
                      <div className="flex items-center gap-2 min-w-0">
                        <span className={`w-2.5 h-2.5 rounded-full shrink-0 ${getAccountDotClass(acc.color)}`} />
                        <span className="text-xs font-semibold truncate">{acc.name}</span>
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
        </div>
      )}

      {/* Active Devices + Identity Diagnostics */}
      <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
        <div className="lg:col-span-2 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
          <div className="flex items-center justify-between">
            <div>
              <h2 className="text-base font-semibold">活跃设备矩阵</h2>
              <p className="text-xs text-slate-500 dark:text-slate-400">实时同步自 Colab 服务端与本地 sessions.json</p>
            </div>
            <div className="flex items-center gap-2">
              <button
                onClick={() => onNavigate('devices')}
                className="text-xs px-3 py-1.5 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                全部管理
              </button>
              <button
                onClick={onOpenCreate}
                className="inline-flex items-center gap-1 text-xs px-3 py-1.5 rounded-lg bg-amber-500 text-slate-950 font-semibold hover:bg-amber-400 cursor-pointer"
              >
                <Plus className="w-3.5 h-3.5" /> 创建
              </button>
            </div>
          </div>

          {sessions.length === 0 ? (
            <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-800 p-10 text-center space-y-3">
              <Server className="w-9 h-9 text-slate-400 mx-auto" />
              <div className="text-sm font-medium text-slate-600 dark:text-slate-300">当前没有运行中的 Colab 设备</div>
              <p className="text-xs text-slate-500 max-w-md mx-auto">
                点击“新建设备”启动一台常驻 CPU / GPU / TPU 运行时以运行终端、工作台代码与视频任务。
              </p>
            </div>
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-2 gap-3.5">
              {sessions.map((s) => {
                const sessionKey = getSessionKey(s);
                const runtimeStats = getSessionRuntimeStats(s.created_at, nowMs, runtimeAlertIntervalHours);
                return (
                <div
                  key={`${sessionKey}-${s.endpoint}`}
                  className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-4 space-y-3"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <div
                        className={`p-2 rounded-lg ${
                          s.variant === 'GPU'
                            ? 'bg-emerald-500/15 text-emerald-400'
                            : s.variant === 'TPU'
                            ? 'bg-violet-500/15 text-violet-400'
                            : 'bg-sky-500/15 text-sky-400'
                        }`}
                      >
                        {s.variant === 'GPU' ? (
                          <Flame className="w-4 h-4" />
                        ) : s.variant === 'TPU' ? (
                          <Sparkles className="w-4 h-4" />
                        ) : (
                          <Cpu className="w-4 h-4" />
                        )}
                      </div>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-semibold text-sm truncate">
                            {s.is_orphan ? '孤立会话 [?]' : s.name}
                          </span>
                          <AccountBadge
                            name={s.account_name}
                            color={s.account_color}
                            email={s.account_email}
                            compact
                          />
                          <span
                            className={`text-[10px] px-1.5 py-0.5 rounded-full font-medium ${
                              s.status === 'BUSY'
                                ? 'bg-amber-500/20 text-amber-400'
                                : 'bg-emerald-500/20 text-emerald-400'
                            }`}
                          >
                            {s.status}
                          </span>
                        </div>
                        <div className="text-xs text-slate-500 font-mono truncate">{s.endpoint}</div>
                      </div>
                    </div>
                    <span className="text-xs font-semibold px-2 py-0.5 rounded-md bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-200 shrink-0">
                      {s.hardware} · {s.shape}
                    </span>
                  </div>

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
                        <span className="font-mono text-slate-400">
                          预计 {runtimeStats.expiresAtText} 回收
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

                  <div className="flex flex-wrap items-center gap-1.5 pt-1">
                    {!s.is_orphan && (
                      <>
                        <button
                          onClick={() => onNavigate('terminal', sessionKey)}
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
                        >
                          <TerminalSquare className="w-3.5 h-3.5 text-emerald-400" /> 终端
                        </button>
                        <button
                          onClick={() => onNavigate('workbench', sessionKey)}
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
                        >
                          <Code2 className="w-3.5 h-3.5 text-sky-400" /> 执行
                        </button>
                      </>
                    )}
                    {s.connect_url && (
                      <a
                        href={s.connect_url}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700"
                      >
                        <ExternalLink className="w-3.5 h-3.5 text-amber-400" /> 官方网页
                      </a>
                    )}
                    {!s.is_orphan && (
                      <button
                        onClick={() => handleStopSession(s)}
                        className="ml-auto inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                      >
                        <Square className="w-3 h-3 fill-current" /> 停止
                      </button>
                    )}
                  </div>
                </div>
                );
              })}
            </div>
          )}
        </div>

        {/* Auth & Scope Health Card */}
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-base font-semibold">身份与权限诊断</h2>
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

              {whoami.error ? (
                <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 space-y-1.5 text-amber-200">
                  <div className="font-semibold">tokeninfo 校验请求失败</div>
                  <div className="opacity-80 break-all">{whoami.error}</div>
                  {whoami.hint && <div className="text-amber-300">{whoami.hint}</div>}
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
                      onClick={() => copyCmd(whoami.fix_command!)}
                      className="inline-flex items-center gap-1 text-amber-400 hover:underline cursor-pointer"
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
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
        <div className="flex items-center justify-between mb-3">
          <h2 className="text-base font-semibold">最近任务活动</h2>
          <button
            onClick={() => onNavigate('devices')}
            className="text-xs text-amber-500 hover:underline cursor-pointer"
          >
            前往设备管理
          </button>
        </div>
        {jobs.length === 0 ? (
          <div className="text-xs text-slate-500 py-4 text-center">本次服务启动后暂无后台任务记录</div>
        ) : (
          <div className="divide-y divide-slate-200 dark:divide-slate-800">
            {jobs.slice(0, 6).map((j) => (
              <div key={j.id} className="py-2.5 flex items-center justify-between gap-4 text-xs">
                <div className="flex items-center gap-2.5 min-w-0">
                  <span className="px-2 py-0.5 rounded-md font-mono uppercase bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300 shrink-0">
                    {j.type}
                  </span>
                  {j.account_name && <AccountBadge name={j.account_name} compact />}
                  <span className="font-medium truncate">{j.title}</span>
                </div>
                <div className="flex items-center gap-3 shrink-0">
                  <span
                    className={`px-2 py-0.5 rounded-full font-medium ${
                      j.status === 'succeeded'
                        ? 'bg-emerald-500/15 text-emerald-400'
                        : j.status === 'failed'
                        ? 'bg-rose-500/15 text-rose-400'
                        : j.status === 'retrying'
                        ? 'bg-amber-500/15 text-amber-400'
                        : j.status === 'running'
                        ? 'bg-sky-500/15 text-sky-400'
                        : 'bg-slate-500/15 text-slate-400'
                    }`}
                  >
                    {j.status === 'retrying' ? `等待重试 (第${j.attempt || 1}次)` : j.status}
                  </span>
                  <span className="text-slate-500 font-mono">{new Date(j.created_at).toLocaleTimeString()}</span>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};
