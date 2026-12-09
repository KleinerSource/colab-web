import React, { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  ArrowRight,
  Bell,
  CheckCheck,
  ScrollText,
  X,
} from 'lucide-react';
import type { ActivityLogEntry, LogLevel, NavTab } from '../types';
import { formatLogCopyText, LogEntryCard } from './LogEntryCard';
import { OVERLAY_BACKDROP_CLASS } from './ui/Modal';
import { useScrollLock } from '../utils/useScrollLock';

interface LogCenterDrawerProps {
  open: boolean;
  onClose: () => void;
  entries: ActivityLogEntry[];
  lastReadSeq: number;
  readSeqs: number[];
  unreadCount: number;
  unreadErrorCount: number;
  onMarkSingleRead: (seq: number) => void;
  onMarkAllRead: () => void;
  onOpenFullCenter: () => void;
  onNavigate: (tab: NavTab, session?: string) => void;
}

const QUICK_FILTERS: { id: 'all' | LogLevel; label: string }[] = [
  { id: 'all', label: '全部' },
  { id: 'error', label: '失败' },
  { id: 'success', label: '成功' },
  { id: 'warning', label: '警告' },
  { id: 'info', label: '信息' },
];

export const LogCenterDrawer: React.FC<LogCenterDrawerProps> = ({
  open,
  onClose,
  entries,
  lastReadSeq,
  readSeqs,
  unreadCount,
  unreadErrorCount,
  onMarkSingleRead,
  onMarkAllRead,
  onOpenFullCenter,
  onNavigate,
}) => {
  useScrollLock(open);
  const [filter, setFilter] = useState<'all' | LogLevel>('all');
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string>('');

  useEffect(() => {
    if (!open) {
      setExpandedIds({});
      return;
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  const readSeqSet = useMemo(() => new Set(readSeqs), [readSeqs]);

  const unreadEntries = useMemo(
    () => entries.filter((e) => e.seq > lastReadSeq && !readSeqSet.has(e.seq)),
    [entries, lastReadSeq, readSeqSet]
  );

  const counts = useMemo(() => {
    let err = 0;
    let suc = 0;
    let warn = 0;
    let info = 0;
    for (const item of unreadEntries) {
      if (item.level === 'error') err++;
      else if (item.level === 'success') suc++;
      else if (item.level === 'warning') warn++;
      else info++;
    }
    return { all: unreadEntries.length, error: err, success: suc, warning: warn, info };
  }, [unreadEntries]);

  const filtered = useMemo(() => {
    if (filter === 'all') return unreadEntries;
    return unreadEntries.filter((e) => e.level === filter);
  }, [unreadEntries, filter]);

  const hasAnyExpanded = useMemo(
    () => filtered.some((e) => Boolean(expandedIds[e.id])),
    [filtered, expandedIds]
  );

  const toggleExpand = (id: string) => {
    setExpandedIds((prev) => ({
      ...prev,
      [id]: !prev[id],
    }));
  };

  const copyEntry = async (entry: ActivityLogEntry) => {
    const text = formatLogCopyText(entry);
    try {
      await navigator.clipboard.writeText(text);
      setCopiedId(entry.id);
      setTimeout(() => setCopiedId((cur) => (cur === entry.id ? '' : cur)), 1800);
    } catch {
      // ignore clipboard errors
    }
  };

  if (!open) return null;

  const content = (
    <div className="fixed inset-0 z-50 flex justify-end overscroll-none">
      <div className={`fixed inset-0 ${OVERLAY_BACKDROP_CLASS}`} onClick={onClose} />
      <aside className="relative z-10 w-full max-w-xl h-full bg-white dark:bg-slate-900 border-l border-slate-200 dark:border-slate-800 shadow-2xl flex flex-col">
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
                设备变更、任务成败、在线激活与异常告警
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
        <div className="px-4 py-2.5 border-b border-slate-200 dark:border-slate-800 flex flex-wrap items-center gap-1.5 bg-slate-50/70 dark:bg-slate-950/40">
          {QUICK_FILTERS.map((item) => {
            const active = filter === item.id;
            const count =
              item.id === 'all'
                ? counts.all
                : item.id === 'error'
                ? counts.error
                : item.id === 'success'
                ? counts.success
                : item.id === 'warning'
                ? counts.warning
                : counts.info;
            const activeClass =
              item.id === 'error'
                ? 'bg-rose-500/20 text-rose-500 dark:text-rose-300 border border-rose-500/40'
                : item.id === 'success'
                ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border border-emerald-500/35'
                : item.id === 'info'
                ? 'bg-sky-500/15 text-sky-600 dark:text-sky-400 border border-sky-500/35'
                : 'bg-amber-500/15 text-amber-600 dark:text-amber-400 border border-amber-500/35';
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => setFilter(item.id)}
                className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg text-xs font-medium transition-colors cursor-pointer ${
                  active
                    ? activeClass
                    : 'text-slate-600 dark:text-slate-400 hover:bg-slate-200/60 dark:hover:bg-slate-800 border border-transparent'
                }`}
              >
                <span>{item.label}</span>
                <span className="text-[10px] opacity-75 font-mono">{count}</span>
              </button>
            );
          })}

          {hasAnyExpanded && (
            <button
              type="button"
              onClick={() => setExpandedIds({})}
              className="ml-auto text-[11px] text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 cursor-pointer"
            >
              收起全部
            </button>
          )}
        </div>

        {/* Entries List */}
        <div className="flex-1 overflow-y-auto overscroll-contain p-3 space-y-2">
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
              const isUnread = entry.seq > lastReadSeq && !readSeqSet.has(entry.seq);
              const isExpanded = Boolean(expandedIds[entry.id]);

              return (
                <LogEntryCard
                  key={entry.id}
                  entry={entry}
                  isUnread={isUnread}
                  expanded={isExpanded}
                  copied={copiedId === entry.id}
                  compact
                  onToggleExpand={() => toggleExpand(entry.id)}
                  onCopy={() => void copyEntry(entry)}
                  onMarkRead={isUnread ? () => onMarkSingleRead(entry.seq) : undefined}
                  onNavigate={(tab, sess) => {
                    onClose();
                    onNavigate(tab, sess);
                  }}
                />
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

  return typeof document !== 'undefined' ? createPortal(content, document.body) : content;
};
