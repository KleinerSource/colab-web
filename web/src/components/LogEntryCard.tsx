import React from 'react';
import {
  AlertCircle,
  AlertTriangle,
  ArrowRight,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Info,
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

export const LevelIcon: React.FC<{ level: LogLevel; className?: string }> = ({
  level,
  className = 'w-4 h-4',
}) => {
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

export function formatLogCopyText(entry: ActivityLogEntry): string {
  return [
    `[${new Date(entry.timestamp).toLocaleString()}] [${entry.level.toUpperCase()}] ${entry.title}`,
    entry.session_name ? `设备: ${entry.session_name}` : '',
    entry.account_name ? `账号: ${entry.account_name}` : '',
    entry.detail || '',
  ]
    .filter(Boolean)
    .join('\n');
}

function isDetailExpandable(detail: string, compact: boolean): boolean {
  const trimmed = detail.trim();
  if (!trimmed) return false;
  if (trimmed.includes('\n')) return true;
  let weightedLen = 0;
  for (const ch of trimmed) {
    weightedLen += ch.charCodeAt(0) > 255 ? 2 : 1;
  }
  return weightedLen > (compact ? 44 : 96);
}

function getDetailLineCount(detail: string): number {
  const trimmed = detail.trim();
  if (!trimmed) return 0;
  return trimmed.split(/\r?\n/).length;
}

function isLocalOnlyHighlight(text: string): boolean {
  return text.includes('仅保留本地');
}

function renderHighlightedDetail(detail: string): React.ReactNode {
  const lines = detail.split(/\r?\n/);
  return lines.map((line, idx) => {
    const isLast = idx === lines.length - 1;
    if (isLocalOnlyHighlight(line)) {
      return (
        <span key={idx} className="text-rose-600 dark:text-rose-400 font-semibold">
          {line}
          {!isLast ? '\n' : ''}
        </span>
      );
    }
    return (
      <React.Fragment key={idx}>
        {line}
        {!isLast ? '\n' : ''}
      </React.Fragment>
    );
  });
}

export interface LogEntryCardProps {
  entry: ActivityLogEntry;
  isUnread: boolean;
  expanded: boolean;
  copied: boolean;
  compact?: boolean;
  onToggleExpand: () => void;
  onCopy: () => void;
  onMarkRead?: () => void;
  onNavigate: (tab: NavTab, session?: string) => void;
}

export const LogEntryCard: React.FC<LogEntryCardProps> = ({
  entry,
  isUnread,
  expanded,
  copied,
  compact = false,
  onToggleExpand,
  onCopy,
  onMarkRead,
  onNavigate,
}) => {
  const meta = LOG_LEVEL_META[entry.level] || LOG_LEVEL_META.info;
  const targetTab = resolveLogTargetTab(entry);
  const targetLabel = targetTab
    ? LOG_TARGET_TAB_LABELS[targetTab] || (compact ? '查看详情' : '查看关联页')
    : '';
  const detailText = entry.detail?.trim() || '';
  const isLocalOnlyNotice = isLocalOnlyHighlight(entry.title) || isLocalOnlyHighlight(detailText);
  const canExpand = isDetailExpandable(detailText, compact);
  const lineCount = getDetailLineCount(detailText);

  if (compact) {
    return (
      <div
        className={`relative rounded-xl border p-3 transition-colors ${
          isUnread
            ? `${meta.cardBorderClass} bg-white dark:bg-slate-900 shadow-xs`
            : 'border-slate-200 dark:border-slate-800/90 bg-slate-50/50 dark:bg-slate-950/40'
        }`}
      >
        <div className="flex items-start gap-2.5">
          <div className={`mt-0.5 shrink-0 ${meta.iconClass}`} title={meta.label} aria-label={meta.label}>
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
              <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200/70 dark:bg-slate-800 text-slate-600 dark:text-slate-300">
                {getLogCategoryLabel(entry.category)}
              </span>
              {isLocalOnlyNotice && (
                <span className="text-[10px] px-1.5 py-0.5 rounded border border-rose-500/35 bg-rose-500/12 text-rose-600 dark:text-rose-400 font-semibold">
                  仅保留本地
                </span>
              )}
              {entry.account_name && (
                <AccountBadge name={entry.account_name} color={entry.account_color} compact />
              )}
              {entry.session_name && (
                <span className="text-[10px] px-1.5 py-0.5 rounded font-mono bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300">
                  {entry.session_name}
                </span>
              )}
            </div>

            {detailText && (
              <div className="pt-0.5">
                {expanded && canExpand ? (
                  <div className="rounded-lg bg-slate-100 dark:bg-slate-950/90 border border-slate-200 dark:border-slate-800 p-2 text-[11px] font-mono text-slate-700 dark:text-slate-300 whitespace-pre-wrap [overflow-wrap:anywhere] max-h-52 overflow-y-auto select-text">
                    {renderHighlightedDetail(detailText)}
                  </div>
                ) : canExpand ? (
                  <button
                    type="button"
                    onClick={onToggleExpand}
                    title="点击展开详情"
                    className={`w-full text-left flex items-center justify-between gap-2 text-[11px] transition-colors cursor-pointer group ${
                      isLocalOnlyNotice
                        ? 'text-rose-600 dark:text-rose-400 font-medium hover:text-rose-700 dark:hover:text-rose-300'
                        : 'text-slate-500 dark:text-slate-400 hover:text-slate-700 dark:hover:text-slate-200'
                    }`}
                  >
                    <span className="truncate">{detailText}</span>
                    {lineCount > 1 && (
                      <span className="shrink-0 text-[10px] font-mono text-slate-400 dark:text-slate-500 group-hover:text-slate-600 dark:group-hover:text-slate-300">
                        {lineCount} 行
                      </span>
                    )}
                  </button>
                ) : (
                  <div
                    className={`text-[11px] truncate ${
                      isLocalOnlyHighlight(detailText)
                        ? 'text-rose-600 dark:text-rose-400 font-semibold'
                        : 'text-slate-500 dark:text-slate-400'
                    }`}
                  >
                    {detailText}
                  </div>
                )}
              </div>
            )}

            <div className="flex items-center justify-between gap-2 pt-0.5">
              <div className="flex items-center gap-2">
                {canExpand && (
                  <button
                    type="button"
                    onClick={onToggleExpand}
                    className="inline-flex items-center gap-0.5 text-[11px] text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 cursor-pointer"
                  >
                    {expanded ? (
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
                  onClick={onCopy}
                  className="inline-flex items-center gap-0.5 text-[11px] text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 cursor-pointer"
                >
                  <Copy className="w-3 h-3" />
                  <span>{copied ? '已复制' : '复制'}</span>
                </button>
                {isUnread && onMarkRead && (
                  <button
                    type="button"
                    onClick={onMarkRead}
                    className="inline-flex items-center gap-0.5 text-[11px] text-emerald-600 dark:text-emerald-400 hover:text-emerald-700 dark:hover:text-emerald-300 font-medium cursor-pointer"
                  >
                    <Check className="w-3 h-3" />
                    <span>已读</span>
                  </button>
                )}
              </div>

              {targetTab && targetTab !== 'logs' && (
                <button
                  type="button"
                  onClick={() => onNavigate(targetTab, entry.session || undefined)}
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
  }

  return (
    <div
      className={`relative overflow-hidden rounded-2xl border transition-all ${
        isUnread
          ? `${meta.cardBorderClass} bg-white dark:bg-slate-900/90 shadow-sm`
          : 'border-slate-200/70 dark:border-slate-800/70 bg-slate-50/70 dark:bg-slate-950/45 opacity-65 hover:opacity-95'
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
            <div className={`mt-0.5 shrink-0 ${meta.iconClass}`} title={meta.label} aria-label={meta.label}>
              <LevelIcon level={entry.level} className="w-4 h-4" />
            </div>
            <div className="min-w-0 flex-1 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                {isUnread && (
                  <span
                    title="未读日志"
                    className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 text-amber-700 dark:text-amber-400 font-semibold"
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
                <span className="px-1.5 py-0.5 rounded bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300">
                  {getLogCategoryLabel(entry.category)}
                </span>
                {isLocalOnlyNotice && (
                  <span className="px-1.5 py-0.5 rounded border border-rose-500/35 bg-rose-500/12 text-rose-600 dark:text-rose-400 font-semibold">
                    仅保留本地
                  </span>
                )}
                {entry.account_name && (
                  <AccountBadge name={entry.account_name} color={entry.account_color} compact />
                )}
                {entry.session_name && (
                  <span className="px-1.5 py-0.5 rounded font-mono bg-slate-100 dark:bg-slate-800 text-slate-700 dark:text-slate-300">
                    设备: {entry.session_name}
                  </span>
                )}
                {entry.action && (
                  <span className="font-mono text-[10px] text-slate-500 dark:text-slate-400">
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
            <div className="text-[10px] font-mono text-slate-500 dark:text-slate-400">
              {new Date(entry.timestamp).toLocaleString()}
            </div>
          </div>
        </div>

        {detailText && (
          <div className="pl-7">
            {expanded && canExpand ? (
              <pre className="rounded-xl bg-slate-50 dark:bg-slate-950/90 border border-slate-200 dark:border-slate-800 p-3 text-xs font-mono text-slate-700 dark:text-slate-300 whitespace-pre-wrap [overflow-wrap:anywhere] max-h-60 overflow-y-auto select-text">
                {renderHighlightedDetail(detailText)}
              </pre>
            ) : canExpand ? (
              <button
                type="button"
                onClick={onToggleExpand}
                title="点击展开详情"
                className={`w-full text-left flex items-center justify-between gap-2 text-xs transition-colors cursor-pointer group ${
                  isLocalOnlyNotice
                    ? 'text-rose-600 dark:text-rose-400 font-medium hover:text-rose-700 dark:hover:text-rose-300'
                    : 'text-slate-500 dark:text-slate-400 hover:text-slate-700 dark:hover:text-slate-200'
                }`}
              >
                <span className="truncate">{detailText}</span>
                {lineCount > 1 && (
                  <span className="shrink-0 text-[11px] font-mono text-slate-400 dark:text-slate-500 group-hover:text-slate-600 dark:group-hover:text-slate-300">
                    {lineCount} 行
                  </span>
                )}
              </button>
            ) : (
              <div
                className={`text-xs truncate ${
                  isLocalOnlyHighlight(detailText)
                    ? 'text-rose-600 dark:text-rose-400 font-semibold'
                    : 'text-slate-500 dark:text-slate-400'
                }`}
              >
                {detailText}
              </div>
            )}
          </div>
        )}

        <div className="pl-7 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex items-center gap-3">
            {canExpand && (
              <button
                type="button"
                onClick={onToggleExpand}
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
              onClick={onCopy}
              className="inline-flex items-center gap-1 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100 cursor-pointer"
            >
              <Copy className="w-3.5 h-3.5" />
              <span>{copied ? '已复制' : '复制日志'}</span>
            </button>
            {isUnread && onMarkRead && (
              <button
                type="button"
                onClick={onMarkRead}
                className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400 hover:text-emerald-700 dark:hover:text-emerald-300 font-medium cursor-pointer"
              >
                <Check className="w-3.5 h-3.5" />
                <span>标为已读</span>
              </button>
            )}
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
};
