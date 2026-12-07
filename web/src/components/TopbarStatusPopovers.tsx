import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  ChevronDown,
  Clock,
  ExternalLink,
  Loader2,
  Play,
  RefreshCw,
  Square,
  Users,
} from 'lucide-react';
import { api } from '../api/client';
import type { AccountSummary, AccountUsageItem, Job, NavTab, SessionInfo, UsageInfo } from '../types';
import { AccountBadge, getAccountDotClass, isColabSession } from './AccountBadge';
import { useToast } from './Toast';

interface TopbarStatusPopoversProps {
  activeProvisionJobs: Job[];
  accounts: AccountSummary[];
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accountScope: string;
  onChangeAccountScope: (scope: string) => void;
  colabEnabled: boolean;
  usage: UsageInfo | null;
  rawUsage?: UsageInfo | null;
  onSelectTab: (tab: NavTab) => void;
  onJobsChanged?: () => void | Promise<void>;
}

type PopoverKind = 'provision' | 'balance' | null;

function formatRemainingHours(hours?: number): string {
  if (hours === undefined || !Number.isFinite(hours) || hours <= 0) {
    return '--';
  }
  if (hours < 1) {
    return `约 ${Math.max(1, Math.round(hours * 60))} 分钟`;
  }
  if (hours < 24) {
    return `约 ${hours.toFixed(1)} 小时`;
  }
  const days = Math.floor(hours / 24);
  const remHours = hours % 24;
  return remHours >= 1 ? `约 ${days} 天 ${Math.round(remHours)} 小时` : `约 ${days} 天`;
}

function summarizeAccountHardware(accSessions: SessionInfo[]): string {
  if (accSessions.length === 0) return '';
  const counts = new Map<string, number>();
  for (const s of accSessions) {
    const label = (s.accelerator || s.hardware || 'GPU').trim() || 'GPU';
    counts.set(label, (counts.get(label) || 0) + 1);
  }
  return Array.from(counts.entries())
    .map(([hw, count]) => (count > 1 ? `${hw}×${count}` : hw))
    .join(' / ');
}

export const TopbarStatusPopovers: React.FC<TopbarStatusPopoversProps> = ({
  activeProvisionJobs,
  accounts,
  sessions,
  allSessions,
  accountScope,
  onChangeAccountScope,
  colabEnabled,
  usage,
  rawUsage,
  onSelectTab,
  onJobsChanged,
}) => {
  const { pushToast } = useToast();
  const [openPopover, setOpenPopover] = useState<PopoverKind>(null);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [busyJobId, setBusyJobId] = useState<string | null>(null);
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const onDocClick = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpenPopover(null);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpenPopover(null);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onDocClick);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  useEffect(() => {
    if (openPopover === 'provision' && activeProvisionJobs.length === 0) {
      setOpenPopover(null);
    }
  }, [openPopover, activeProvisionJobs.length]);

  const hasRetryingWithCountdown = activeProvisionJobs.some(
    (j) => j.status === 'retrying' && Boolean(j.next_retry_at)
  );

  useEffect(() => {
    if (openPopover !== 'provision' || !hasRetryingWithCountdown) {
      return;
    }
    setNowMs(Date.now());
    const timer = window.setInterval(() => {
      setNowMs(Date.now());
    }, 1000);
    return () => window.clearInterval(timer);
  }, [openPopover, hasRetryingWithCountdown]);

  const summaryUsage = rawUsage || usage;
  const sourceSessions = allSessions ?? sessions;

  const accountRows = useMemo(() => {
    if (!summaryUsage) return [];
    const items: Array<{
      accountId: string;
      name: string;
      color?: string;
      balance?: number;
      rate: number;
      activeAssignments: number;
      estimatedHours?: number;
      lowBalanceAlert: boolean;
      error?: string;
    }> = [];
    const seen = new Set<string>();

    const pushUsageItem = (u: AccountUsageItem) => {
      const matched = accounts.find((a) => a.id === u.account_id || (u.account_name && a.name === u.account_name));
      const id = u.account_id || matched?.id || 'default';
      if (seen.has(id)) return;
      seen.add(id);
      items.push({
        accountId: id,
        name: u.account_name || matched?.name || id,
        color: u.account_color || matched?.color,
        balance: u.balance,
        rate: u.usage_rate_hourly || 0,
        activeAssignments: u.active_assignments || 0,
        estimatedHours: u.estimated_hours_remaining,
        lowBalanceAlert: Boolean(u.low_balance_alert || matched?.low_balance_alert),
        error: u.error || matched?.last_error,
      });
    };

    if (summaryUsage.accounts && summaryUsage.accounts.length > 0) {
      for (const u of summaryUsage.accounts) {
        pushUsageItem(u);
      }
    }

    for (const acc of accounts) {
      if (!acc.enabled || seen.has(acc.id)) continue;
      seen.add(acc.id);
      const rate = acc.usage_rate_hourly ?? 0;
      const balance = acc.balance;
      items.push({
        accountId: acc.id,
        name: acc.name || acc.id,
        color: acc.color,
        balance,
        rate,
        activeAssignments: acc.active_assignments ?? 0,
        estimatedHours: balance !== undefined && rate > 0 ? balance / rate : undefined,
        lowBalanceAlert: Boolean(acc.low_balance_alert),
        error: acc.last_error,
      });
    }

    if (items.length === 0) {
      const rate = summaryUsage.usage_rate_hourly || 0;
      items.push({
        accountId: summaryUsage.account_id || 'default',
        name: summaryUsage.account_name || '默认账号',
        color: summaryUsage.account_color,
        balance: summaryUsage.balance,
        rate,
        activeAssignments: summaryUsage.active_assignments || 0,
        estimatedHours:
          summaryUsage.estimated_hours_remaining ?? (rate > 0 ? summaryUsage.balance / rate : undefined),
        lowBalanceAlert: Boolean(summaryUsage.low_balance_alert),
      });
    }

    return items;
  }, [summaryUsage, accounts]);

  const runningCount = activeProvisionJobs.filter((j) => j.status === 'running').length;
  const retryingCount = activeProvisionJobs.filter((j) => j.status === 'retrying').length;
  const pendingCount = activeProvisionJobs.filter((j) => j.status === 'pending').length;

  const isSingleAccountScope = accountScope !== 'all' && !accountScope.startsWith('provider:');

  const handleRetryNow = async (jobId: string) => {
    setBusyJobId(jobId);
    try {
      await api.retryJobNow(jobId);
      pushToast({ type: 'info', title: '已触发立即重试' });
      await Promise.resolve(onJobsChanged?.());
    } catch (e) {
      pushToast({ type: 'error', title: '触发重试失败', detail: (e as Error).message });
    } finally {
      setBusyJobId(null);
    }
  };

  const handleCancelJob = async (jobId: string) => {
    setBusyJobId(jobId);
    try {
      await api.cancelJob(jobId);
      pushToast({ type: 'info', title: '已取消后台创建任务' });
      onJobsChanged?.();
    } catch (e) {
      pushToast({ type: 'error', title: '取消任务失败', detail: (e as Error).message });
    } finally {
      setBusyJobId(null);
    }
  };

  if (activeProvisionJobs.length === 0 && !(colabEnabled && usage)) {
    return null;
  }

  const totalEstHours =
    summaryUsage && summaryUsage.usage_rate_hourly > 0
      ? summaryUsage.estimated_hours_remaining ?? summaryUsage.balance / summaryUsage.usage_rate_hourly
      : undefined;

  return (
    <div ref={containerRef} className="relative flex items-center gap-1.5 sm:gap-2.5">
      {activeProvisionJobs.length > 0 && (
        <button
          type="button"
          aria-expanded={openPopover === 'provision'}
          onClick={() => setOpenPopover((prev) => (prev === 'provision' ? null : 'provision'))}
          title="点击展开各账号创建进度与重试次数"
          className={`inline-flex items-center gap-1.5 sm:gap-2 px-2 sm:px-3 py-1.5 rounded-full text-[11px] sm:text-xs font-medium border cursor-pointer transition-colors ${
            openPopover === 'provision'
              ? 'border-amber-400 bg-amber-500/25 text-amber-600 dark:text-amber-300 ring-2 ring-amber-500/25'
              : 'border-amber-500/40 bg-amber-500/15 text-amber-600 dark:text-amber-400 hover:bg-amber-500/25'
          }`}
        >
          <RefreshCw className="w-3 h-3 sm:w-3.5 sm:h-3.5 animate-spin shrink-0" />
          <span>
            <span className="hidden sm:inline">后台创建中 </span>({activeProvisionJobs.length})
            {activeProvisionJobs.length === 1 && (
              <span className="hidden sm:inline"> · 第{activeProvisionJobs[0].attempt || 1}次</span>
            )}
          </span>
          <ChevronDown
            className={`w-3 h-3 opacity-80 transition-transform shrink-0 ${
              openPopover === 'provision' ? 'rotate-180' : ''
            }`}
          />
        </button>
      )}

      {colabEnabled && usage && (
        <button
          type="button"
          aria-expanded={openPopover === 'balance'}
          onClick={() => setOpenPopover((prev) => (prev === 'balance' ? null : 'balance'))}
          title="点击查看各账号余额与扣款明细"
          className={`hidden sm:inline-flex items-center gap-2 px-3 py-1.5 rounded-full text-xs font-medium border cursor-pointer transition-colors ${
            usage.low_balance_alert
              ? openPopover === 'balance'
                ? 'bg-rose-500/25 border-rose-400 text-rose-500 dark:text-rose-300 ring-2 ring-rose-500/25'
                : 'bg-rose-500/15 border-rose-500/40 text-rose-500 dark:text-rose-400 hover:bg-rose-500/25'
              : openPopover === 'balance'
              ? 'bg-slate-200/80 dark:bg-slate-800 border-amber-500/50 text-slate-900 dark:text-slate-100 ring-2 ring-amber-500/20'
              : 'bg-slate-100 dark:bg-slate-800/80 border-slate-200 dark:border-slate-700 text-slate-700 dark:text-slate-200 hover:border-amber-500/40'
          }`}
        >
          <Activity className="w-3.5 h-3.5 text-amber-500 shrink-0" />
          <span>余额: {usage.balance.toFixed(2)} 单元</span>
          {usage.usage_rate_hourly > 0 && (
            <span className="text-amber-500 font-mono">({usage.usage_rate_hourly.toFixed(2)}/hr)</span>
          )}
          <ChevronDown
            className={`w-3.5 h-3.5 text-slate-400 transition-transform shrink-0 ${
              openPopover === 'balance' ? 'rotate-180' : ''
            }`}
          />
        </button>
      )}

      {openPopover === 'provision' && activeProvisionJobs.length > 0 && (
        <div className="absolute right-0 top-full mt-2 z-40 w-[360px] sm:w-[440px] max-w-[calc(100vw-1.5rem)] rounded-2xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden">
          <div className="px-4 py-3 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 min-w-0">
              <RefreshCw className="w-4 h-4 text-amber-500 animate-spin shrink-0" />
              <span className="text-xs font-semibold text-slate-800 dark:text-slate-100 truncate">
                后台创建任务 ({activeProvisionJobs.length})
              </span>
            </div>
            <div className="flex items-center gap-1.5 text-[11px] text-slate-500 dark:text-slate-400 shrink-0">
              {runningCount > 0 && <span className="text-sky-500">尝试中 {runningCount}</span>}
              {retryingCount > 0 && <span className="text-amber-500">等待重试 {retryingCount}</span>}
              {pendingCount > 0 && <span>排队中 {pendingCount}</span>}
            </div>
          </div>

          <div className="max-h-80 overflow-y-auto p-2 space-y-1.5">
            {activeProvisionJobs.map((job) => {
              const matchedAcc = accounts.find(
                (a) => a.id === job.account_id || (job.account_name && a.name === job.account_name)
              );
              const accountName = job.account_name || matchedAcc?.name || job.account_id || '默认账号';
              const accountColor = matchedAcc?.color;
              const attempt = job.attempt || 1;
              const remainSec =
                job.status === 'retrying' && job.next_retry_at
                  ? Math.max(0, Math.ceil((new Date(job.next_retry_at).getTime() - nowMs) / 1000))
                  : 0;
              const isBusy = busyJobId === job.id;
              const badgeTitle =
                job.status === 'running'
                  ? `第 ${attempt} 次尝试中`
                  : job.status === 'retrying' && !isBusy
                  ? `等待重试 · ${remainSec}s 后第 ${attempt + 1} 次`
                  : job.status === 'retrying'
                  ? '正在触发重试'
                  : '排队等待分配';

              return (
                <div
                  key={job.id}
                  className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/80 dark:bg-slate-950/60 p-2.5 space-y-1.5"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 min-w-0 flex-1">
                      <AccountBadge name={accountName} color={accountColor} compact />
                      <span
                        className="text-xs font-semibold text-slate-800 dark:text-slate-100 truncate"
                        title={job.title}
                      >
                        {job.title}
                      </span>
                    </div>

                    <div className="flex items-center gap-1 shrink-0">
                      <span
                        title={badgeTitle}
                        className={`h-6 px-2 rounded-full text-[11px] leading-none font-medium inline-flex items-center gap-1 whitespace-nowrap shrink-0 ${
                          job.status === 'retrying'
                            ? 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
                            : 'bg-sky-500/15 text-sky-600 dark:text-sky-400'
                        }`}
                      >
                        {job.status === 'running' && (
                          <>
                            <Loader2 className="w-3 h-3 animate-spin shrink-0" />
                            <span>第 {attempt} 次</span>
                          </>
                        )}
                        {job.status === 'retrying' && !isBusy && (
                          <>
                            <Clock className="w-3 h-3 shrink-0" />
                            <span>
                              {remainSec}s · 第 {attempt + 1} 次
                            </span>
                          </>
                        )}
                        {job.status === 'retrying' && isBusy && (
                          <>
                            <Loader2 className="w-3 h-3 animate-spin shrink-0" />
                            <span>第 {attempt + 1} 次</span>
                          </>
                        )}
                        {job.status === 'pending' && <span>排队中</span>}
                      </span>

                      {job.status === 'retrying' && !isBusy && (
                        <button
                          type="button"
                          disabled={isBusy}
                          title="立即重试"
                          aria-label="立即重试"
                          onClick={() => void handleRetryNow(job.id)}
                          className="w-6 h-6 inline-flex items-center justify-center rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 disabled:opacity-50 cursor-pointer shrink-0 transition-colors"
                        >
                          <Play className="w-3 h-3 fill-current" />
                        </button>
                      )}

                      <button
                        type="button"
                        disabled={isBusy}
                        title="取消任务"
                        aria-label="取消任务"
                        onClick={() => void handleCancelJob(job.id)}
                        className="w-6 h-6 inline-flex items-center justify-center rounded-lg bg-rose-500/15 hover:bg-rose-500/25 text-rose-600 dark:text-rose-400 disabled:opacity-50 cursor-pointer shrink-0 transition-colors"
                      >
                        <Square className="w-2.5 h-2.5 fill-current" />
                      </button>
                    </div>
                  </div>

                  {(job.hint || job.last_error) && (
                    <div className="text-[11px] leading-snug text-amber-800 dark:text-amber-300/90 bg-amber-500/10 border border-amber-500/20 rounded-lg px-2 py-1 line-clamp-2 break-words">
                      {job.hint || job.last_error}
                    </div>
                  )}
                </div>
              );
            })}
          </div>

          <div className="px-3 py-2 border-t border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 flex items-center justify-end">
            <button
              type="button"
              onClick={() => {
                setOpenPopover(null);
                onSelectTab('devices');
              }}
              className="text-xs font-medium text-amber-600 dark:text-amber-400 hover:underline cursor-pointer"
            >
              前往算力节点查看日志与详情 →
            </button>
          </div>
        </div>
      )}

      {openPopover === 'balance' && colabEnabled && summaryUsage && (
        <div className="absolute right-0 top-full mt-2 z-40 w-[340px] sm:w-[400px] max-w-[calc(100vw-1.5rem)] rounded-2xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden">
          <div className="px-4 py-3 border-b border-slate-200 dark:border-slate-800 space-y-1.5">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-slate-800 dark:text-slate-100">
                各账号余额与扣款明细
              </span>
              <span className="text-xs font-mono font-bold text-amber-500">
                合计 {summaryUsage.balance.toFixed(2)} 单元
              </span>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-500 dark:text-slate-400">
              <span>
                总扣款{' '}
                <span
                  className={
                    summaryUsage.usage_rate_hourly > 0
                      ? 'font-mono font-semibold text-amber-500'
                      : 'font-mono'
                  }
                >
                  {summaryUsage.usage_rate_hourly.toFixed(2)}/hr
                </span>{' '}
                · 计费实例 {summaryUsage.active_assignments} 台
              </span>
              {totalEstHours !== undefined && (
                <span>预计可用 {formatRemainingHours(totalEstHours)}</span>
              )}
            </div>
            {isSingleAccountScope && (
              <div className="flex items-center justify-between gap-2 pt-1 text-[11px] text-amber-600 dark:text-amber-400">
                <span>当前顶部胶囊按单账号筛选显示</span>
                <button
                  type="button"
                  onClick={() => {
                    onChangeAccountScope('all');
                    setOpenPopover(null);
                  }}
                  className="font-medium hover:underline cursor-pointer"
                >
                  切换全部
                </button>
              </div>
            )}
          </div>

          <div className="max-h-80 overflow-y-auto p-2 space-y-1.5">
            {accountRows.map((row) => {
              const selected = accountScope === row.accountId;
              const accSessions = sourceSessions.filter(
                (s) => isColabSession(s) && !s.is_orphan && (s.account_id || 'default') === row.accountId
              );
              const hwSummary = summarizeAccountHardware(accSessions);

              return (
                <button
                  key={row.accountId}
                  type="button"
                  onClick={() => {
                    onChangeAccountScope(selected ? 'all' : row.accountId);
                    setOpenPopover(null);
                  }}
                  className={`w-full text-left rounded-xl border p-2.5 transition-colors cursor-pointer space-y-1 ${
                    selected
                      ? 'border-amber-500/60 bg-amber-500/10'
                      : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-amber-500/40'
                  }`}
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 min-w-0">
                      <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(row.color)}`} />
                      <span className="text-xs font-semibold text-slate-800 dark:text-slate-100 truncate">
                        {row.name}
                      </span>
                      {selected && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-600 dark:text-amber-300 font-medium shrink-0">
                          当前
                        </span>
                      )}
                      {row.lowBalanceAlert && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-rose-500/15 text-rose-500 dark:text-rose-400 font-medium shrink-0">
                          低余额
                        </span>
                      )}
                    </div>
                    <span
                      className={`text-xs font-mono font-bold shrink-0 ${
                        row.lowBalanceAlert
                          ? 'text-rose-500 dark:text-rose-400'
                          : 'text-slate-800 dark:text-slate-100'
                      }`}
                    >
                      {row.balance !== undefined ? `${row.balance.toFixed(2)} 单元` : '--'}
                    </span>
                  </div>

                  <div className="flex items-center justify-between gap-2 text-[11px]">
                    {row.error ? (
                      <span className="text-rose-500 dark:text-rose-400 truncate">查询失败: {row.error}</span>
                    ) : row.rate > 0 ? (
                      <span className="text-amber-600 dark:text-amber-400 truncate">
                        扣款 <span className="font-mono font-semibold">{row.rate.toFixed(2)} 单元/时</span> · 计费{' '}
                        {row.activeAssignments} 台{hwSummary ? ` (${hwSummary})` : ''}
                      </span>
                    ) : (
                      <span className="text-slate-500 dark:text-slate-400 truncate">
                        未计费 (0.00/hr){accSessions.length > 0 ? ` · 在线 ${accSessions.length} 台` : ''}
                      </span>
                    )}

                    {!row.error && row.rate > 0 && (
                      <span className="text-slate-500 dark:text-slate-400 shrink-0">
                        余 {formatRemainingHours(row.estimatedHours)}
                      </span>
                    )}
                  </div>
                </button>
              );
            })}
          </div>

          <div className="px-3 py-2 border-t border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 flex items-center justify-between gap-2">
            <button
              type="button"
              onClick={() => {
                setOpenPopover(null);
                onSelectTab('accounts');
              }}
              className="inline-flex items-center gap-1.5 text-xs font-medium text-slate-600 dark:text-slate-300 hover:text-amber-500 cursor-pointer"
            >
              <Users className="w-3.5 h-3.5" /> 管理 Colab 账号
            </button>
            <a
              href="https://colab.research.google.com/signup"
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 text-xs font-medium text-amber-600 dark:text-amber-400 hover:underline"
            >
              充值 <ExternalLink className="w-3 h-3" />
            </a>
          </div>
        </div>
      )}
    </div>
  );
};
