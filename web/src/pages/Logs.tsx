import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  ArrowRight,
  CheckCheck,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  Info,
  Loader2,
  RefreshCw,
  ScrollText,
  Search,
  Terminal,
  Trash2,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  ActivityLogCounts,
  ActivityLogEntry,
  LogLevel,
  NavTab,
} from '../types';
import {
  formatRelativeTimeCN,
  getLogCategoryLabel,
  LOG_CATEGORY_LABELS,
  LOG_LEVEL_META,
  LOG_TARGET_TAB_LABELS,
  resolveLogTargetTab,
} from '../utils/logFormat';
import { AccountBadge } from '../components/AccountBadge';
import { useToast } from '../components/Toast';

interface LogsPageProps {
  accountScope: string;
  lastReadSeq: number;
  unreadCount: number;
  latestLogEntry: ActivityLogEntry | null;
  logsClearedTick: number;
  onMarkAllRead: () => void;
  onSyncLatestSeq: (seq: number) => void;
  onSyncLastReadSeq?: (seq?: number) => void;
  onNavigate: (tab: NavTab, session?: string) => void;
}

const EMPTY_COUNTS: ActivityLogCounts = {
  all: 0,
  success: 0,
  error: 0,
  warning: 0,
  info: 0,
};

const LEVEL_CARDS: {
  id: 'all' | LogLevel;
  label: string;
  activeClass: string;
  textClass: string;
}[] = [
  {
    id: 'all',
    label: '全部日志',
    activeClass: 'border-amber-500 bg-amber-500/10',
    textClass: 'text-slate-900 dark:text-slate-100',
  },
  {
    id: 'success',
    label: '成功',
    activeClass: 'border-emerald-500 bg-emerald-500/10',
    textClass: 'text-emerald-600 dark:text-emerald-400',
  },
  {
    id: 'error',
    label: '失败',
    activeClass: 'border-rose-500 bg-rose-500/10',
    textClass: 'text-rose-600 dark:text-rose-400',
  },
  {
    id: 'warning',
    label: '警告',
    activeClass: 'border-amber-500 bg-amber-500/10',
    textClass: 'text-amber-600 dark:text-amber-400',
  },
  {
    id: 'info',
    label: '信息',
    activeClass: 'border-sky-500 bg-sky-500/10',
    textClass: 'text-sky-600 dark:text-sky-400',
  },
];

const LevelIcon: React.FC<{ level: LogLevel; className?: string }> = ({ level, className = 'w-4 h-4' }) => {
  switch (level) {
    case 'error':
      return <AlertCircle className={className} />;
    case 'success':
      return <CheckCircle2 className={className} />;
    case 'warning':
      return <AlertTriangle className={className} />;
    default:
      return <Info className={className} />;
  }
};

export const LogsPage: React.FC<LogsPageProps> = ({
  accountScope,
  lastReadSeq,
  unreadCount,
  latestLogEntry,
  logsClearedTick,
  onMarkAllRead,
  onSyncLatestSeq,
  onSyncLastReadSeq,
  onNavigate,
}) => {
  const { pushToast } = useToast();
  const [subTab, setSubTab] = useState<'events' | 'cli'>('events');

  // Event logs state
  const [entries, setEntries] = useState<ActivityLogEntry[]>([]);
  const [counts, setCounts] = useState<ActivityLogCounts>(EMPTY_COUNTS);
  const [hasMore, setHasMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);

  // Filters
  const [levelFilter, setLevelFilter] = useState<'all' | LogLevel>('all');
  const [categoryFilter, setCategoryFilter] = useState<string>('all');
  const [searchInput, setSearchInput] = useState('');
  const [debouncedQ, setDebouncedQ] = useState('');
  const [onlyUnread, setOnlyUnread] = useState(false);
  const [followScope, setFollowScope] = useState(true);

  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string>('');
  const [confirmClear, setConfirmClear] = useState(false);
  const [clearing, setClearing] = useState(false);

  // Raw colab.log state
  const [cliLines, setCliLines] = useState<string[]>([]);
  const [cliQuery, setCliQuery] = useState('');
  const [cliLoading, setCliLoading] = useState(false);

  useEffect(() => {
    const t = window.setTimeout(() => setDebouncedQ(searchInput.trim()), 250);
    return () => window.clearTimeout(t);
  }, [searchInput]);

  const effectiveAccount = accountScope !== 'all' && followScope ? accountScope : 'all';

  const loadLogs = useCallback(
    async (beforeSeq?: number) => {
      const append = Boolean(beforeSeq);
      if (append) setLoadingMore(true);
      else setLoading(true);
      try {
        const res = await api.listActivityLogs({
          level: levelFilter,
          category: categoryFilter,
          account: effectiveAccount,
          q: debouncedQ || undefined,
          before_seq: beforeSeq,
          limit: 80,
        });
        if (append) {
          setEntries((prev) => {
            const seen = new Set(prev.map((x) => x.id));
            const next = [...prev];
            for (const item of res.entries || []) {
              if (!seen.has(item.id)) next.push(item);
            }
            return next;
          });
        } else {
          setEntries(res.entries || []);
        }
        setCounts(res.counts || EMPTY_COUNTS);
        setHasMore(Boolean(res.has_more));
        if (res.latest_seq > 0) {
          onSyncLatestSeq(res.latest_seq);
        }
        onSyncLastReadSeq?.(res.last_read_seq);
      } catch (err) {
        pushToast({
          type: 'error',
          title: '读取日志中心失败',
          detail: err instanceof Error ? err.message : String(err),
        });
      } finally {
        setLoading(false);
        setLoadingMore(false);
      }
    },
    [levelFilter, categoryFilter, effectiveAccount, debouncedQ, onSyncLatestSeq, onSyncLastReadSeq, pushToast]
  );

  useEffect(() => {
    if (subTab === 'events') {
      void loadLogs();
    }
  }, [subTab, loadLogs]);

  // Live prepend/update when SSE emits a new entry
  useEffect(() => {
    if (!latestLogEntry || subTab !== 'events') return;
    if (effectiveAccount !== 'all' && (latestLogEntry.account_id || '') !== effectiveAccount) {
      return;
    }
    if (categoryFilter !== 'all' && latestLogEntry.category !== categoryFilter) {
      return;
    }
    if (debouncedQ) {
      const q = debouncedQ.toLowerCase();
      const hay = `${latestLogEntry.title} ${latestLogEntry.detail || ''} ${latestLogEntry.session_name || ''} ${latestLogEntry.account_name || ''} ${latestLogEntry.action || ''}`.toLowerCase();
      if (!hay.includes(q)) return;
    }

    setCounts((prev) => ({
      all: prev.all + 1,
      success: prev.success + (latestLogEntry.level === 'success' ? 1 : 0),
      error: prev.error + (latestLogEntry.level === 'error' ? 1 : 0),
      warning: prev.warning + (latestLogEntry.level === 'warning' ? 1 : 0),
      info: prev.info + (latestLogEntry.level === 'info' ? 1 : 0),
    }));

    if (levelFilter !== 'all' && latestLogEntry.level !== levelFilter) {
      return;
    }

    setEntries((prev) => {
      if (prev.some((x) => x.id === latestLogEntry.id)) return prev;
      return [latestLogEntry, ...prev];
    });
  }, [latestLogEntry, subTab, effectiveAccount, categoryFilter, debouncedQ, levelFilter]);

  useEffect(() => {
    if (logsClearedTick > 0 && subTab === 'events') {
      void loadLogs();
    }
  }, [logsClearedTick, subTab, loadLogs]);

  const loadCliLogs = useCallback(async () => {
    setCliLoading(true);
    try {
      const res = await api.systemLogs(250, cliQuery);
      setCliLines(res.lines || []);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '读取 colab.log 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setCliLoading(false);
    }
  }, [cliQuery, pushToast]);

  useEffect(() => {
    if (subTab === 'cli') {
      void loadCliLogs();
    }
  }, [subTab, loadCliLogs]);

  const displayedEntries = useMemo(() => {
    if (!onlyUnread) return entries;
    return entries.filter((e) => e.seq > lastReadSeq);
  }, [entries, onlyUnread, lastReadSeq]);

  const handleClear = async () => {
    setClearing(true);
    try {
      const res = await api.clearActivityLogs({
        level: levelFilter,
        category: categoryFilter,
        account: effectiveAccount,
      });
      if (res.latest_seq && res.latest_seq > 0) {
        onSyncLatestSeq(res.latest_seq);
      }
      onSyncLastReadSeq?.(res.last_read_seq);
      setConfirmClear(false);
      pushToast({
        type: 'info',
        title: `已清理 ${res.deleted} 条日志`,
        detail: res.remaining > 0 ? `当前仍保留 ${res.remaining} 条其他日志` : '日志列表已清空',
      });
      void loadLogs();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '清空日志失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setClearing(false);
    }
  };

  const copyDetail = async (entry: ActivityLogEntry) => {
    const text = `[${new Date(entry.timestamp).toLocaleString()}] [${entry.level.toUpperCase()}] ${entry.title}${
      entry.detail ? `\n${entry.detail}` : ''
    }`;
    try {
      await navigator.clipboard.writeText(text);
      setCopiedId(entry.id);
      setTimeout(() => setCopiedId((cur) => (cur === entry.id ? '' : cur)), 1800);
    } catch {
      // ignore
    }
  };

  const toggleExpand = (id: string, defaultOpen: boolean) => {
    setExpandedIds((prev) => ({
      ...prev,
      [id]: !(prev[id] ?? defaultOpen),
    }));
  };

  const countByCard = (id: 'all' | LogLevel): number => {
    switch (id) {
      case 'success':
        return counts.success;
      case 'error':
        return counts.error;
      case 'warning':
        return counts.warning;
      case 'info':
        return counts.info;
      default:
        return counts.all;
    }
  };

  return (
    <div className="space-y-5 max-w-7xl mx-auto">
      {/* Header & Sub-tab Switcher */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold flex items-center gap-2">
            <ScrollText className="w-5 h-5 text-amber-500" />
            <span>全局日志中心</span>
          </h2>
          <p className="text-xs text-slate-500 dark:text-slate-400">
            集中记录设备创建/回收、Jasna 任务、批量下载、在线激活与各类异常告警
          </p>
        </div>

        <div className="inline-flex rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-1">
          <button
            type="button"
            onClick={() => setSubTab('events')}
            className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium cursor-pointer transition-colors ${
              subTab === 'events'
                ? 'bg-amber-500 text-slate-950 font-semibold'
                : 'text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
            }`}
          >
            <ScrollText className="w-3.5 h-3.5" />
            <span>操作与事件日志</span>
          </button>
          <button
            type="button"
            onClick={() => setSubTab('cli')}
            className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium cursor-pointer transition-colors ${
              subTab === 'cli'
                ? 'bg-amber-500 text-slate-950 font-semibold'
                : 'text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
            }`}
          >
            <Terminal className="w-3.5 h-3.5" />
            <span>CLI 原始日志 (colab.log)</span>
          </button>
        </div>
      </div>

      {subTab === 'events' ? (
        <>
          {/* Summary KPI Cards */}
          <div className="grid grid-cols-2 sm:grid-cols-5 gap-3">
            {LEVEL_CARDS.map((card) => {
              const active = levelFilter === card.id;
              return (
                <button
                  key={card.id}
                  type="button"
                  onClick={() => setLevelFilter(card.id)}
                  className={`rounded-2xl border p-3.5 text-left transition-all cursor-pointer ${
                    active
                      ? card.activeClass
                      : 'border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 hover:border-slate-300 dark:hover:border-slate-700'
                  }`}
                >
                  <div className="text-[11px] text-slate-500 dark:text-slate-400">{card.label}</div>
                  <div className={`text-xl font-bold font-mono mt-1 ${card.textClass}`}>
                    {countByCard(card.id)}
                  </div>
                </button>
              );
            })}
          </div>

          {/* Filter & Action Toolbar */}
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="flex flex-wrap items-center gap-2 flex-1 min-w-[240px]">
                <select
                  value={categoryFilter}
                  onChange={(e) => setCategoryFilter(e.target.value)}
                  className="rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-1.5 text-xs"
                >
                  <option value="all">全部分类</option>
                  {Object.entries(LOG_CATEGORY_LABELS).map(([key, label]) => (
                    <option key={key} value={key}>
                      {label}
                    </option>
                  ))}
                </select>

                <div className="relative flex-1 min-w-[180px] max-w-xs">
                  <Search className="w-3.5 h-3.5 text-slate-400 absolute left-3 top-2" />
                  <input
                    value={searchInput}
                    onChange={(e) => setSearchInput(e.target.value)}
                    placeholder="搜索标题、错误详情、设备名..."
                    className="w-full pl-8 pr-3 py-1.5 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs"
                  />
                </div>

                <label className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 text-xs cursor-pointer">
                  <input
                    type="checkbox"
                    checked={onlyUnread}
                    onChange={(e) => setOnlyUnread(e.target.checked)}
                    className="accent-amber-500 rounded"
                  />
                  <span>仅看未读</span>
                </label>

                {accountScope !== 'all' && (
                  <label className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-xl border border-amber-500/30 bg-amber-500/10 text-xs text-amber-600 dark:text-amber-300 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={followScope}
                      onChange={(e) => setFollowScope(e.target.checked)}
                      className="accent-amber-500 rounded"
                    />
                    <span>仅当前选中账号</span>
                  </label>
                )}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                {unreadCount > 0 && (
                  <button
                    type="button"
                    onClick={onMarkAllRead}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs font-medium border border-emerald-500/40 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/20 cursor-pointer"
                  >
                    <CheckCheck className="w-3.5 h-3.5" />
                    <span>全部标为已读 ({unreadCount})</span>
                  </button>
                )}

                <a
                  href={api.exportActivityLogsUrl('txt', {
                    level: levelFilter,
                    category: categoryFilter,
                    account: effectiveAccount,
                    q: debouncedQ || undefined,
                  })}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800"
                >
                  <Download className="w-3.5 h-3.5 text-amber-500" />
                  <span>.txt</span>
                </a>

                <a
                  href={api.exportActivityLogsUrl('json', {
                    level: levelFilter,
                    category: categoryFilter,
                    account: effectiveAccount,
                    q: debouncedQ || undefined,
                  })}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800"
                >
                  <Download className="w-3.5 h-3.5 text-amber-500" />
                  <span>.json</span>
                </a>

                <button
                  type="button"
                  onClick={() => void loadLogs()}
                  disabled={loading}
                  title="刷新日志"
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                >
                  <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
                  <span>刷新</span>
                </button>

                {!confirmClear ? (
                  <button
                    type="button"
                    onClick={() => setConfirmClear(true)}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl text-xs font-medium border border-rose-500/35 text-rose-500 hover:bg-rose-500/10 cursor-pointer"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                    <span>清空</span>
                  </button>
                ) : (
                  <div className="inline-flex items-center gap-1.5 bg-rose-500/10 border border-rose-500/40 rounded-xl px-2.5 py-1 text-xs">
                    <span className="text-rose-500 dark:text-rose-300">确认清空当前筛选日志？</span>
                    <button
                      type="button"
                      disabled={clearing}
                      onClick={() => void handleClear()}
                      className="px-2 py-0.5 rounded-lg bg-rose-500 text-white font-semibold hover:bg-rose-400 cursor-pointer disabled:opacity-50"
                    >
                      {clearing ? '清空中...' : '确认'}
                    </button>
                    <button
                      type="button"
                      onClick={() => setConfirmClear(false)}
                      className="px-2 py-0.5 rounded-lg border border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 cursor-pointer"
                    >
                      取消
                    </button>
                  </div>
                )}
              </div>
            </div>
          </div>

          {/* Log Entries List */}
          <div className="space-y-2.5">
            {loading && entries.length === 0 ? (
              <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 py-14 text-center text-xs text-slate-500 flex flex-col items-center gap-2">
                <Loader2 className="w-5 h-5 animate-spin text-amber-500" />
                <span>正在加载日志记录...</span>
              </div>
            ) : displayedEntries.length === 0 ? (
              <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 py-14 text-center space-y-2">
                <ScrollText className="w-8 h-8 text-slate-400/50 mx-auto" />
                <div className="text-sm font-medium text-slate-600 dark:text-slate-300">暂无匹配的日志记录</div>
                <div className="text-xs text-slate-500">
                  设备创建/释放、Jasna 推理与激活、批量下载或异常告警发生后，记录将自动留存于此
                </div>
              </div>
            ) : (
              displayedEntries.map((entry) => {
                const meta = LOG_LEVEL_META[entry.level] || LOG_LEVEL_META.info;
                const isUnread = entry.seq > lastReadSeq;
                const defaultOpen = isUnread && entry.level === 'error';
                const expanded = expandedIds[entry.id] ?? defaultOpen;
                const targetTab = resolveLogTargetTab(entry);
                const targetLabel = targetTab ? LOG_TARGET_TAB_LABELS[targetTab] || '查看关联页' : '';

                return (
                  <div
                    key={entry.id}
                    className={`relative overflow-hidden rounded-2xl border transition-all ${
                      isUnread
                        ? `${meta.cardBorderClass} bg-white dark:bg-slate-900/90 shadow-sm`
                        : 'border-slate-200/70 dark:border-slate-800/70 bg-slate-50/70 dark:bg-slate-950/45 opacity-55 hover:opacity-90'
                    }`}
                  >
                    <div
                      className={`absolute left-0 top-0 bottom-0 w-1 ${
                        isUnread ? meta.accentBarClass : `${meta.accentBarClass} opacity-35`
                      }`}
                    />
                    <div className="p-3.5 pl-4 space-y-2">
                      <div className="flex flex-wrap items-start justify-between gap-2">
                        <div className="flex items-start gap-2.5 min-w-0 flex-1">
                          <div className={`mt-0.5 shrink-0 ${meta.iconClass}`}>
                            <LevelIcon level={entry.level} className="w-4 h-4" />
                          </div>
                          <div className="min-w-0 flex-1 space-y-1">
                            <div className="flex flex-wrap items-center gap-2">
                              {isUnread && (
                                <span
                                  title="未读日志"
                                  className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 text-amber-500 font-semibold"
                                >
                                  未读
                                </span>
                              )}
                              <span
                                className={`text-sm break-words ${
                                  isUnread
                                    ? 'font-semibold text-slate-900 dark:text-slate-100'
                                    : 'font-medium text-slate-600 dark:text-slate-400'
                                }`}
                              >
                                {entry.title}
                              </span>
                            </div>

                            <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
                              <span className={`px-1.5 py-0.5 rounded border font-medium ${meta.pillClass}`}>
                                {meta.label}
                              </span>
                              <span className="px-1.5 py-0.5 rounded bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300">
                                {getLogCategoryLabel(entry.category)}
                              </span>
                              {entry.account_name && (
                                <AccountBadge name={entry.account_name} color={entry.account_color} compact />
                              )}
                              {entry.session_name && (
                                <span className="px-1.5 py-0.5 rounded font-mono bg-slate-100 dark:bg-slate-800 text-slate-700 dark:text-slate-300">
                                  设备: {entry.session_name}
                                </span>
                              )}
                              {entry.action && (
                                <span className="font-mono text-[10px] text-slate-400">
                                  {entry.action}
                                </span>
                              )}
                            </div>
                          </div>
                        </div>

                        <div className="text-right shrink-0 space-y-0.5">
                          <div className="text-xs text-slate-600 dark:text-slate-300 font-medium">
                            {formatRelativeTimeCN(entry.timestamp)}
                          </div>
                          <div className="text-[10px] font-mono text-slate-400">
                            {new Date(entry.timestamp).toLocaleString()}
                          </div>
                        </div>
                      </div>

                      {entry.detail && (
                        <div className="pl-6.5">
                          {expanded ? (
                            <pre className="rounded-xl bg-slate-50 dark:bg-slate-950/90 border border-slate-200 dark:border-slate-800 p-3 text-xs font-mono text-slate-700 dark:text-slate-300 whitespace-pre-wrap break-words max-h-60 overflow-y-auto">
                              {entry.detail}
                            </pre>
                          ) : (
                            <div className="text-xs text-slate-500 dark:text-slate-400 truncate">
                              {entry.detail}
                            </div>
                          )}
                        </div>
                      )}

                      <div className="pl-6.5 flex flex-wrap items-center justify-between gap-2 text-xs">
                        <div className="flex items-center gap-3">
                          {entry.detail && (
                            <button
                              type="button"
                              onClick={() => toggleExpand(entry.id, defaultOpen)}
                              className="inline-flex items-center gap-1 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100 cursor-pointer"
                            >
                              {expanded ? (
                                <>
                                  <ChevronUp className="w-3.5 h-3.5" /> 收起详情
                                </>
                              ) : (
                                <>
                                  <ChevronDown className="w-3.5 h-3.5" /> 展开详情
                                </>
                              )}
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => void copyDetail(entry)}
                            className="inline-flex items-center gap-1 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100 cursor-pointer"
                          >
                            <Copy className="w-3.5 h-3.5" />
                            <span>{copiedId === entry.id ? '已复制' : '复制日志'}</span>
                          </button>
                        </div>

                        {targetTab && targetTab !== 'logs' && (
                          <button
                            type="button"
                            onClick={() => onNavigate(targetTab, entry.session || undefined)}
                            className="inline-flex items-center gap-1 font-medium text-amber-600 dark:text-amber-400 hover:underline cursor-pointer"
                          >
                            <span>{targetLabel}</span>
                            <ArrowRight className="w-3.5 h-3.5" />
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })
            )}

            {hasMore && entries.length > 0 && (
              <div className="pt-2 flex justify-center">
                <button
                  type="button"
                  disabled={loadingMore}
                  onClick={() => void loadLogs(entries[entries.length - 1].seq)}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
                >
                  {loadingMore ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : null}
                  <span>加载更早日志</span>
                </button>
              </div>
            )}
          </div>
        </>
      ) : (
        /* Raw colab.log sub-tab */
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-sm font-semibold flex items-center gap-2">
              <Terminal className="w-4 h-4 text-slate-400" /> Colab CLI 原始系统日志 (colab.log)
            </h3>
            <div className="flex items-center gap-2">
              <div className="relative">
                <Search className="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-2" />
                <input
                  value={cliQuery}
                  onChange={(e) => setCliQuery(e.target.value)}
                  placeholder="过滤日志关键字..."
                  className="pl-8 pr-3 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs"
                />
              </div>
              <button
                type="button"
                onClick={() => void loadCliLogs()}
                disabled={cliLoading}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${cliLoading ? 'animate-spin' : ''}`} />
                <span>刷新</span>
              </button>
            </div>
          </div>
          <pre className="rounded-xl bg-slate-950 border border-slate-800 p-4 text-[11px] font-mono text-slate-300 max-h-[600px] overflow-y-auto whitespace-pre-wrap break-all">
            {cliLines.length > 0 ? cliLines.join('\n') : '暂无 colab.log 日志记录'}
          </pre>
        </div>
      )}
    </div>
  );
};
