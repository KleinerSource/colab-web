import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  ArrowRight,
  Bell,
  CheckCheck,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Info,
  ScrollText,
  X,
} from 'lucide-react';
import type { ActivityLogEntry, LogLevel, NavTab } from '../types';
import {
  formatRelativeTimeCN,
  getLogCategoryLabel,
  LOG_LEVEL_META,
  LOG_TARGET_TAB_LABELS,
  resolveLogTargetTab,
} from '../utils/logFormat';
import { AccountBadge } from './AccountBadge';

interface LogCenterDrawerProps {
  open: boolean;
  onClose: () => void;
  entries: ActivityLogEntry[];
  lastReadSeq: number;
  unreadCount: number;
  unreadErrorCount: number;
  onMarkAllRead: () => void;
  onOpenFullCenter: () => void;
  onNavigate: (tab: NavTab, session?: string) => void;
}

const QUICK_FILTERS: { id: 'all' | LogLevel; label: string }[] = [
  { id: 'all', label: '全部' },
  { id: 'error', label: '失败' },
  { id: 'success', label: '成功' },
  { id: 'warning', label: '警告' },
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

export const LogCenterDrawer: React.FC<LogCenterDrawerProps> = ({
  open,
  onClose,
  entries,
  lastReadSeq,
  unreadCount,
  unreadErrorCount,
  onMarkAllRead,
  onOpenFullCenter,
  onNavigate,
}) => {
  const [filter, setFilter] = useState<'all' | LogLevel>('all');
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string>('');

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  const unreadEntries = useMemo(
    () => entries.filter((e) => e.seq > lastReadSeq),
    [entries, lastReadSeq]
  );

  const counts = useMemo(() => {
    let err = 0;
    let suc = 0;
    let warn = 0;
    for (const item of unreadEntries) {
      if (item.level === 'error') err++;
      else if (item.level === 'success') suc++;
      else if (item.level === 'warning') warn++;
    }
    return { all: unreadEntries.length, error: err, success: suc, warning: warn };
  }, [unreadEntries]);

  const filtered = useMemo(() => {
    if (filter === 'all') return unreadEntries;
    return unreadEntries.filter((e) => e.level === filter);
  }, [unreadEntries, filter]);

  const toggleExpand = (id: string, defaultOpen: boolean) => {
    setExpandedIds((prev) => ({
      ...prev,
      [id]: !(prev[id] ?? defaultOpen),
    }));
  };

  const copyEntry = async (entry: ActivityLogEntry) => {
    const text = [entry.title, entry.detail].filter(Boolean).join('\n');
    try {
      await navigator.clipboard.writeText(text);
      setCopiedId(entry.id);
      setTimeout(() => setCopiedId((cur) => (cur === entry.id ? '' : cur)), 1800);
    } catch {
      // ignore clipboard errors
    }
  };

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex justify-end">
      <div className="fixed inset-0 bg-black/55 backdrop-blur-xs" onClick={onClose} />
      <aside className="relative z-10 w-full max-w-md h-full bg-white dark:bg-slate-900 border-l border-slate-200 dark:border-slate-800 shadow-2xl flex flex-col">
        {/* Header */}
        <div className="px-4 py-3.5 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            <div
              className={`p-1.5 rounded-lg ${
                unreadErrorCount > 0 ? 'bg-rose-500/15 text-rose-400' : 'bg-amber-500/15 text-amber-500'
              }`}
            >
              <Bell className="w-4 h-4" />
            </div>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <h2 className="text-sm font-semibold truncate">日志通知中心</h2>
                {unreadCount > 0 && (
                  <span
                    className={`text-[10px] px-1.5 py-0.5 rounded-full font-semibold ${
                      unreadErrorCount > 0
                        ? 'bg-rose-500/20 text-rose-400'
                        : 'bg-amber-500/20 text-amber-500'
                    }`}
                  >
                    {unreadCount} 未读
                  </span>
                )}
              </div>
              <p className="text-[11px] text-slate-500 dark:text-slate-400 truncate">
                仅记录设备创建/回收、任务成败、在线激活与异常告警
              </p>
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            {unreadCount > 0 && (
              <button
                type="button"
                onClick={onMarkAllRead}
                title="全部标为已读"
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-[11px] font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-700 dark:text-slate-200 cursor-pointer"
              >
                <CheckCheck className="w-3.5 h-3.5 text-emerald-500" />
                <span>全部已读</span>
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              aria-label="关闭通知抽屉"
              className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Quick Level Filter Tabs */}
        <div className="px-4 py-2.5 border-b border-slate-200 dark:border-slate-800 flex items-center gap-1.5 bg-slate-50/70 dark:bg-slate-950/40">
          {QUICK_FILTERS.map((item) => {
            const active = filter === item.id;
            const count =
              item.id === 'all'
                ? counts.all
                : item.id === 'error'
                ? counts.error
                : item.id === 'success'
                ? counts.success
                : counts.warning;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => setFilter(item.id)}
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg text-xs font-medium transition-colors cursor-pointer ${
                  active
                    ? item.id === 'error'
                      ? 'bg-rose-500/20 text-rose-500 dark:text-rose-300 border border-rose-500/40'
                      : 'bg-amber-500/15 text-amber-600 dark:text-amber-400 border border-amber-500/35'
                    : 'text-slate-600 dark:text-slate-400 hover:bg-slate-200/60 dark:hover:bg-slate-800 border border-transparent'
                }`}
              >
                <span>{item.label}</span>
                <span className="text-[10px] opacity-75 font-mono">{count}</span>
              </button>
            );
          })}
        </div>

        {/* Entries List */}
        <div className="flex-1 overflow-y-auto p-3 space-y-2">
          {filtered.length === 0 ? (
            <div className="py-16 text-center space-y-2 px-4">
              {unreadEntries.length === 0 ? (
                <>
                  <CheckCheck className="w-8 h-8 text-emerald-500/70 mx-auto" />
                  <div className="text-xs font-medium text-slate-600 dark:text-slate-300">暂无未读通知</div>
                  <div className="text-[11px] text-slate-500">
                    已读信息已隐藏，可点击下方按钮打开完整日志中心查看历史记录
                  </div>
                </>
              ) : (
                <>
                  <Bell className="w-8 h-8 text-slate-400/50 mx-auto" />
                  <div className="text-xs text-slate-500">当前筛选条件下暂无未读通知</div>
                </>
              )}
            </div>
          ) : (
            filtered.map((entry) => {
              const meta = LOG_LEVEL_META[entry.level] || LOG_LEVEL_META.info;
              const isUnread = entry.seq > lastReadSeq;
              const defaultExpanded = entry.level === 'error';
              const isExpanded = expandedIds[entry.id] ?? defaultExpanded;
              const targetTab = resolveLogTargetTab(entry);
              const targetLabel = targetTab ? LOG_TARGET_TAB_LABELS[targetTab] || '查看详情' : '';

              return (
                <div
                  key={entry.id}
                  className={`relative rounded-xl border p-3 transition-colors ${
                    isUnread
                      ? `${meta.cardBorderClass} bg-white dark:bg-slate-900 shadow-xs`
                      : 'border-slate-200 dark:border-slate-800/90 bg-slate-50/50 dark:bg-slate-950/40'
                  }`}
                >
                  <div className="flex items-start gap-2.5">
                    <div className={`mt-0.5 shrink-0 ${meta.iconClass}`}>
                      <LevelIcon level={entry.level} className="w-4 h-4" />
                    </div>
                    <div className="flex-1 min-w-0 space-y-1">
                      <div className="flex items-start justify-between gap-2">
                        <div className="text-xs font-semibold text-slate-900 dark:text-slate-100 leading-snug break-words flex items-center gap-1.5">
                          {isUnread && (
                            <span
                              title="未读"
                              className={`inline-block w-1.5 h-1.5 rounded-full shrink-0 ${meta.accentBarClass}`}
                            />
                          )}
                          <span>{entry.title}</span>
                        </div>
                        <span
                          title={new Date(entry.timestamp).toLocaleString()}
                          className="text-[10px] text-slate-500 shrink-0 whitespace-nowrap"
                        >
                          {formatRelativeTimeCN(entry.timestamp)}
                        </span>
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className={`text-[10px] px-1.5 py-0.5 rounded border font-medium ${meta.pillClass}`}>
                          {meta.label}
                        </span>
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200/70 dark:bg-slate-800 text-slate-600 dark:text-slate-300">
                          {getLogCategoryLabel(entry.category)}
                        </span>
                        {entry.account_name && (
                          <AccountBadge name={entry.account_name} color={entry.account_color} compact />
                        )}
                        {entry.session_name && (
                          <span className="text-[10px] px-1.5 py-0.5 rounded font-mono bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300">
                            {entry.session_name}
                          </span>
                        )}
                      </div>

                      {entry.detail && (
                        <div className="pt-0.5">
                          {isExpanded ? (
                            <div className="rounded-lg bg-slate-100 dark:bg-slate-950/90 border border-slate-200 dark:border-slate-800 p-2 text-[11px] font-mono text-slate-700 dark:text-slate-300 whitespace-pre-wrap break-words max-h-36 overflow-y-auto">
                              {entry.detail}
                            </div>
                          ) : (
                            <div className="text-[11px] text-slate-500 dark:text-slate-400 truncate">
                              {entry.detail}
                            </div>
                          )}
                        </div>
                      )}

                      <div className="flex items-center justify-between gap-2 pt-0.5">
                        <div className="flex items-center gap-2">
                          {entry.detail && (
                            <button
                              type="button"
                              onClick={() => toggleExpand(entry.id, defaultExpanded)}
                              className="inline-flex items-center gap-0.5 text-[11px] text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 cursor-pointer"
                            >
                              {isExpanded ? (
                                <>
                                  <ChevronUp className="w-3 h-3" /> 收起
                                </>
                              ) : (
                                <>
                                  <ChevronDown className="w-3 h-3" /> 详情
                                </>
                              )}
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => void copyEntry(entry)}
                            className="inline-flex items-center gap-0.5 text-[11px] text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 cursor-pointer"
                          >
                            <Copy className="w-3 h-3" />
                            <span>{copiedId === entry.id ? '已复制' : '复制'}</span>
                          </button>
                        </div>

                        {targetTab && targetTab !== 'logs' && (
                          <button
                            type="button"
                            onClick={() => {
                              onClose();
                              onNavigate(targetTab, entry.session || undefined);
                            }}
                            className="inline-flex items-center gap-1 text-[11px] font-medium text-amber-600 dark:text-amber-400 hover:underline cursor-pointer"
                          >
                            <span>{targetLabel}</span>
                            <ArrowRight className="w-3 h-3" />
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                </div>
              );
            })
          )}
        </div>

        {/* Footer */}
        <div className="p-3 border-t border-slate-200 dark:border-slate-800 bg-slate-50/80 dark:bg-slate-950/60">
          <button
            type="button"
            onClick={() => {
              onClose();
              onOpenFullCenter();
            }}
            className="w-full py-2 px-3 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold flex items-center justify-center gap-1.5 shadow-sm cursor-pointer"
          >
            <ScrollText className="w-4 h-4" />
            <span>打开完整日志中心</span>
            <ArrowRight className="w-3.5 h-3.5" />
          </button>
        </div>
      </aside>
    </div>
  );
};
