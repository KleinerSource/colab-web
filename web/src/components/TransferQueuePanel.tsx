import React, { useState } from 'react';
import {
  ArrowLeftRight,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  FileText,
  Folder,
  Loader2,
  RefreshCw,
  RotateCcw,
  Square,
  Trash2,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import type { RcloneTransferJob } from '../types';
import { formatBytesHuman } from '../utils/storage';
import { useToast } from './Toast';
import { Modal } from './ui/Modal';

export interface TransferQueuePanelProps {
  session: string;
  transfers: RcloneTransferJob[];
  loading?: boolean;
  collapsed: boolean;
  onToggleCollapse: () => void;
  onRefresh: () => void;
  onCancel: (transferId: string) => void;
  onDelete: (transferId: string) => void;
  onClearCompleted: () => void;
  onRetry: (job: RcloneTransferJob) => void;
}

function directionBadge(dir: RcloneTransferJob['direction']): { label: string; cls: string } {
  switch (dir) {
    case 'local_to_rclone':
      return {
        label: '本地 → 云盘',
        cls: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border-emerald-500/30',
      };
    case 'rclone_to_local':
      return {
        label: '云盘 → 本地',
        cls: 'bg-sky-500/15 text-sky-700 dark:text-sky-300 border-sky-500/30',
      };
    default:
      return {
        label: '云盘 → 云盘',
        cls: 'bg-violet-500/15 text-violet-700 dark:text-violet-300 border-violet-500/30',
      };
  }
}

function stageBadge(stage: RcloneTransferJob['stage']): { label: string; cls: string; spin?: boolean } {
  switch (stage) {
    case 'queued':
      return { label: '排队中', cls: 'bg-slate-500/15 text-slate-500 dark:text-slate-300 border-slate-500/30' };
    case 'running':
      return { label: '传输中', cls: 'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30', spin: true };
    case 'succeeded':
      return { label: '已完成', cls: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border-emerald-500/30' };
    case 'partial':
      return { label: '部分完成', cls: 'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30' };
    case 'cancelled':
      return { label: '已取消', cls: 'bg-slate-500/15 text-slate-500 dark:text-slate-400 border-slate-500/30' };
    default:
      return { label: '失败', cls: 'bg-rose-500/15 text-rose-700 dark:text-rose-300 border-rose-500/30' };
  }
}

function formatDuration(sec?: number): string {
  if (!sec || sec <= 0) return '';
  if (sec < 60) return `${sec}s`;
  const m = Math.floor(sec / 60);
  const s = sec % 60;
  if (m < 60) return `${m}m${s}s`;
  const h = Math.floor(m / 60);
  return `${h}h${m % 60}m`;
}

export const TransferQueuePanel: React.FC<TransferQueuePanelProps> = ({
  session,
  transfers,
  loading = false,
  collapsed,
  onToggleCollapse,
  onRefresh,
  onCancel,
  onDelete,
  onClearCompleted,
  onRetry,
}) => {
  const { pushToast } = useToast();
  const [expandedJobs, setExpandedJobs] = useState<Record<string, boolean>>({});
  const [logModalJob, setLogModalJob] = useState<RcloneTransferJob | null>(null);
  const [logLines, setLogLines] = useState<string[]>([]);
  const [loadingLogs, setLoadingLogs] = useState(false);

  const activeCount = transfers.filter((t) => t.stage === 'queued' || t.stage === 'running').length;
  const terminalCount = transfers.length - activeCount;

  const toggleExpand = (id: string) => {
    setExpandedJobs((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const openLogs = async (job: RcloneTransferJob) => {
    setLogModalJob(job);
    setLoadingLogs(true);
    try {
      const res = await api.jasnaRcloneTransferLogs(session, job.id, 300);
      setLogLines(res.lines || []);
    } catch (err) {
      setLogLines([]);
      pushToast({
        type: 'error',
        title: '读取传输日志失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setLoadingLogs(false);
    }
  };

  return (
    <>
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/75 overflow-hidden">
        {/* Header Bar */}
        <div
          onClick={onToggleCollapse}
          className="px-4 py-2.5 flex flex-wrap items-center justify-between gap-2 bg-slate-50/80 dark:bg-slate-950/60 border-b border-slate-200/80 dark:border-slate-800 cursor-pointer select-none"
        >
          <div className="flex items-center gap-2 text-xs font-semibold">
            <ArrowLeftRight className="w-4 h-4 text-emerald-500" />
            <span>双向传输队列</span>
            {activeCount > 0 ? (
              <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-amber-500/15 text-amber-600 dark:text-amber-300 border border-amber-500/30 text-[11px] font-semibold">
                <Loader2 className="w-3 h-3 animate-spin" />
                进行中 {activeCount}
              </span>
            ) : (
              <span className="px-2 py-0.5 rounded-full bg-slate-200/70 dark:bg-slate-800 text-slate-500 dark:text-slate-400 text-[11px] font-medium">
                共 {transfers.length} 条
              </span>
            )}
          </div>

          <div className="flex items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
            <button
              type="button"
              onClick={onRefresh}
              disabled={loading}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] text-slate-600 dark:text-slate-300 cursor-pointer disabled:opacity-50"
            >
              <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} />
              <span>刷新</span>
            </button>
            {terminalCount > 0 && (
              <button
                type="button"
                onClick={onClearCompleted}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] text-amber-600 dark:text-amber-400 cursor-pointer"
              >
                <Trash2 className="w-3 h-3" />
                <span>清除已结束</span>
              </button>
            )}
            <button
              type="button"
              onClick={onToggleCollapse}
              title={collapsed ? '展开传输队列' : '收起传输队列'}
              className="p-1 rounded-lg hover:bg-slate-200/70 dark:hover:bg-slate-800 text-slate-500 cursor-pointer"
            >
              {collapsed ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
            </button>
          </div>
        </div>

        {/* Body */}
        {!collapsed && (
          <div className="p-3 space-y-2 max-h-72 overflow-y-auto">
            {transfers.length === 0 ? (
              <div className="py-5 text-center text-xs text-slate-500">
                暂无本地 ↔ 云盘传输记录；可在上方任一面板勾选或拖拽文件直接复制到对侧目录。
              </div>
            ) : (
              transfers.map((job) => {
                const dirMeta = directionBadge(job.direction);
                const stMeta = stageBadge(job.stage);
                const isActive = job.stage === 'queued' || job.stage === 'running';
                const canRetry = job.stage === 'failed' || job.stage === 'partial' || job.stage === 'cancelled';
                const expanded = Boolean(expandedJobs[job.id]);
                const primaryName =
                  job.items && job.items.length > 0
                    ? job.items.length === 1
                      ? job.items[0].name
                      : `${job.items[0].name} 等 ${job.items.length} 项`
                    : `${job.total} 项`;
                const dur = formatDuration(job.duration_sec);

                return (
                  <div
                    key={job.id}
                    className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/60 dark:bg-slate-950/50 p-2.5 space-y-2"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                        <span className={`px-1.5 py-0.5 rounded-md border text-[10px] font-semibold ${dirMeta.cls}`}>
                          {dirMeta.label}
                        </span>
                        <span className="px-1.5 py-0.5 rounded-md bg-slate-200/80 dark:bg-slate-800 text-[10px] font-medium text-slate-600 dark:text-slate-300">
                          {job.op === 'move' ? '移动' : '复制'}
                        </span>
                        <span
                          className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md border text-[10px] font-semibold ${stMeta.cls}`}
                        >
                          {stMeta.spin && <Loader2 className="w-2.5 h-2.5 animate-spin" />}
                          {stMeta.label}
                        </span>
                        <span className="text-xs font-mono font-semibold truncate max-w-[260px]" title={primaryName}>
                          {primaryName}
                        </span>
                      </div>

                      <div className="flex items-center gap-1 shrink-0 text-[11px]">
                        <span className="font-mono text-slate-500 dark:text-slate-400 mr-1">
                          {job.completed}/{job.total}
                          {dur ? ` · ${dur}` : ''}
                        </span>
                        <button
                          type="button"
                          onClick={() => void openLogs(job)}
                          title="查看传输日志"
                          className="p-1 rounded-lg hover:bg-slate-200/70 dark:hover:bg-slate-800 text-slate-500 hover:text-slate-200 cursor-pointer"
                        >
                          <FileText className="w-3.5 h-3.5" />
                        </button>
                        {isActive ? (
                          <button
                            type="button"
                            onClick={() => onCancel(job.id)}
                            title="取消传输"
                            className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg bg-rose-500/15 text-rose-500 hover:bg-rose-500/25 cursor-pointer"
                          >
                            <Square className="w-3 h-3" />
                            <span>取消</span>
                          </button>
                        ) : (
                          <>
                            {canRetry && (
                              <button
                                type="button"
                                onClick={() => onRetry(job)}
                                title="重试传输"
                                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg bg-amber-500/15 text-amber-600 dark:text-amber-400 hover:bg-amber-500/25 cursor-pointer"
                              >
                                <RotateCcw className="w-3 h-3" />
                                <span>重试</span>
                              </button>
                            )}
                            <button
                              type="button"
                              onClick={() => onDelete(job.id)}
                              title="删除记录"
                              className="p-1 rounded-lg hover:bg-rose-500/15 text-slate-400 hover:text-rose-400 cursor-pointer"
                            >
                              <Trash2 className="w-3.5 h-3.5" />
                            </button>
                          </>
                        )}
                      </div>
                    </div>

                    {/* Path Summary & Progress */}
                    <div className="space-y-1">
                      <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] font-mono text-slate-500 dark:text-slate-400">
                        <span className="truncate">
                          {job.source_dir ? `${job.source_dir} → ` : '→ '}
                          <span className="text-slate-700 dark:text-slate-200">{job.dest_dir}</span>
                        </span>
                        <span className="shrink-0 flex items-center gap-2">
                          {isActive && job.current_item && (
                            <span className="text-slate-400 truncate max-w-[140px]">{job.current_item}</span>
                          )}
                          {isActive && job.speed_text && <span className="text-emerald-500">{job.speed_text}</span>}
                          {isActive && job.eta_text && (
                            <span className="inline-flex items-center gap-0.5 text-slate-400">
                              <Clock className="w-3 h-3" />
                              {job.eta_text}
                            </span>
                          )}
                          <span className="font-semibold text-slate-700 dark:text-slate-200">
                            {Math.round(job.progress)}%
                          </span>
                        </span>
                      </div>
                      <div className="h-1.5 w-full rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                        <div
                          className={`h-full transition-all ${
                            job.stage === 'failed'
                              ? 'bg-rose-500'
                              : job.stage === 'succeeded'
                              ? 'bg-emerald-500'
                              : job.stage === 'partial'
                              ? 'bg-amber-500'
                              : job.stage === 'cancelled'
                              ? 'bg-slate-500'
                              : 'bg-sky-500'
                          }`}
                          style={{ width: `${Math.min(100, Math.max(0, job.progress))}%` }}
                        />
                      </div>
                      {job.error && (
                        <div className="text-[11px] text-rose-500 break-all">{job.error}</div>
                      )}
                    </div>

                    {/* Item Details Toggle */}
                    {job.items && job.items.length > 0 && (
                      <div>
                        <button
                          type="button"
                          onClick={() => toggleExpand(job.id)}
                          className="text-[11px] text-slate-500 hover:text-slate-300 cursor-pointer inline-flex items-center gap-1"
                        >
                          {expanded ? <ChevronUp className="w-3 h-3" /> : <ChevronDown className="w-3 h-3" />}
                          <span>{expanded ? '收起文件明细' : `查看 ${job.items.length} 项明细`}</span>
                        </button>
                        {expanded && (
                          <div className="mt-1.5 space-y-1 pl-2 border-l-2 border-slate-200 dark:border-slate-800">
                            {job.items.map((it) => (
                              <div
                                key={`${job.id}-${it.index}`}
                                className="flex items-center justify-between gap-2 text-[11px]"
                              >
                                <div className="flex items-center gap-1.5 min-w-0">
                                  {it.stage === 'succeeded' ? (
                                    <CheckCircle2 className="w-3 h-3 text-emerald-500 shrink-0" />
                                  ) : it.stage === 'failed' || it.stage === 'cancelled' ? (
                                    <XCircle className="w-3 h-3 text-rose-500 shrink-0" />
                                  ) : it.stage === 'running' ? (
                                    <Loader2 className="w-3 h-3 animate-spin text-amber-500 shrink-0" />
                                  ) : (
                                    <Folder className="w-3 h-3 text-slate-400 shrink-0" />
                                  )}
                                  <span className="font-mono truncate">{it.name}</span>
                                  {!it.is_dir && it.size_bytes ? (
                                    <span className="text-slate-400 shrink-0">
                                      ({formatBytesHuman(it.size_bytes)})
                                    </span>
                                  ) : null}
                                </div>
                                <span className="font-mono text-slate-500 shrink-0 truncate max-w-[220px]">
                                  {it.error || it.detail || `${Math.round(it.progress)}%`}
                                </span>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                );
              })
            )}
          </div>
        )}
      </div>

      {/* Log Viewer Modal */}
      <Modal
        open={Boolean(logModalJob)}
        onClose={() => setLogModalJob(null)}
        title="rclone 传输日志"
        subtitle={
          logModalJob ? (
            <span className="font-mono text-[11px]">
              {logModalJob.id} · {logModalJob.dest_dir}
            </span>
          ) : undefined
        }
        maxWidth="5xl"
        headerExtra={
          logModalJob && (
            <button
              type="button"
              onClick={() => void openLogs(logModalJob)}
              disabled={loadingLogs}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loadingLogs ? 'animate-spin' : ''}`} />
              刷新日志
            </button>
          )
        }
      >
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-950 text-slate-200 p-3 font-mono text-[11px] leading-relaxed max-h-[60vh] overflow-y-auto whitespace-pre-wrap break-all">
          {loadingLogs && logLines.length === 0 ? (
            <div className="py-10 text-center text-slate-400">正在读取日志...</div>
          ) : logLines.length === 0 ? (
            <div className="py-10 text-center text-slate-500">暂无日志输出</div>
          ) : (
            logLines.join('\n')
          )}
        </div>
      </Modal>
    </>
  );
};
