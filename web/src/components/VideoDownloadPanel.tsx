import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Copy,
  Download,
  FileText,
  FolderOpen,
  Loader2,
  RefreshCw,
  RotateCcw,
  Square,
  TerminalSquare,
  Trash2,
} from 'lucide-react';
import { api, subscribeJasnaLogsStream, subscribeJasnaStream } from '../api/client';
import { formatBytes, formatTaskDuration } from '../constants/jasna';
import type { DownloadBatchStatus, DownloadLogsResponse } from '../types';
import { parseUrlLines } from '../utils/urlList';
import { useToast } from './Toast';
import { useConfirm } from './ui/ConfirmDialog';
import { CHECKBOX_CLASS, SELECT_SM_CLASS } from './ui/FormControls';
import { Modal } from './ui/Modal';

interface VideoDownloadPanelProps {
  session: string;
  sessionExists: boolean;
  visible?: boolean;
  showList?: boolean;
  frameless?: boolean;
  externalBatches?: DownloadBatchStatus[];
  defaultDir?: string;
  defaultConcurrency?: number;
  activeBatchId?: string;
  onOpenTerminal?: (session: string, tabId: string, title: string) => void;
  onActiveCountChange?: (count: number) => void;
  onSubmitted?: (batch: DownloadBatchStatus) => void;
}

const DEFAULT_PRESET_DIRS = [
  '~/jasna-work/inputs',
  '/content/jasna-inputs',
  '/content/videos',
  '/content/drive/MyDrive/Jasna/input',
];

export const DOWNLOAD_BATCH_STAGE_META: Record<string, { label: string; cls: string }> = {
  queued: { label: '启动中', cls: 'bg-sky-500/15 text-sky-600 dark:text-sky-400 border-sky-500/30' },
  downloading: { label: '下载中', cls: 'bg-sky-500/15 text-sky-600 dark:text-sky-400 border-sky-500/30' },
  succeeded: { label: '全部完成', cls: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/30' },
  partial: { label: '部分失败', cls: 'bg-amber-500/15 text-amber-600 dark:text-amber-400 border-amber-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-600 dark:text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-200 dark:bg-slate-600/25 text-slate-600 dark:text-slate-300 border-slate-300 dark:border-slate-600/40' },
};

export const DOWNLOAD_ITEM_STAGE_META: Record<string, { label: string; cls: string }> = {
  pending: { label: '排队', cls: 'bg-slate-200 dark:bg-slate-700/40 text-slate-600 dark:text-slate-400 border-slate-300 dark:border-slate-700/60' },
  downloading: { label: '下载中', cls: 'bg-sky-500/15 text-sky-600 dark:text-sky-400 border-sky-500/30' },
  succeeded: { label: '完成', cls: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-600 dark:text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-200 dark:bg-slate-600/25 text-slate-600 dark:text-slate-300 border-slate-300 dark:border-slate-600/40' },
};

export interface DownloadBatchRowProps {
  batch: DownloadBatchStatus;
  session: string;
  expanded: boolean;
  deleting?: boolean;
  onToggleExpand: () => void;
  onOpenLogs: () => void;
  onOpenTerminal?: (session: string, tabId: string, title: string) => void;
  onRetryFailed?: (batch: DownloadBatchStatus) => void;
  onCancel?: (batch: DownloadBatchStatus) => void;
  onDelete?: (batch: DownloadBatchStatus) => void;
}

export const DownloadBatchRow: React.FC<DownloadBatchRowProps> = ({
  batch: b,
  session,
  expanded,
  deleting = false,
  onToggleExpand,
  onOpenLogs,
  onOpenTerminal,
  onRetryFailed,
  onCancel,
  onDelete,
}) => {
  const sm = DOWNLOAD_BATCH_STAGE_META[b.stage] || DOWNLOAD_BATCH_STAGE_META.queued;
  const isRunning = b.stage === 'queued' || b.stage === 'downloading';
  const hasFailedItems = (b.items || []).some((it) => it.stage === 'failed' || it.stage === 'cancelled');

  return (
    <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 sm:p-4 space-y-2.5 text-xs">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="space-y-1 min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono font-bold text-slate-900 dark:text-slate-100">{b.id}</span>
            <span className={`px-2 py-0.5 rounded-full border text-[11px] font-medium ${sm.cls}`}>
              {sm.label}
            </span>
            <span className="font-mono text-slate-500 dark:text-slate-400">
              已完成 {b.completed}/{b.total}
              {b.failed > 0 ? ` (失败 ${b.failed})` : ''}
            </span>
            <span className="font-mono font-semibold text-sky-600 dark:text-sky-400">{b.progress.toFixed(1)}%</span>
            <span className="inline-flex items-center gap-1 text-[11px] font-mono text-slate-500 dark:text-slate-400">
              <Clock className="w-3 h-3" />
              {formatTaskDuration(b.duration_sec)}
            </span>
          </div>
          <div className="text-[11px] font-mono text-slate-500 break-all">
            目标目录: {b.target_dir} | 并发 {b.concurrency}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5 shrink-0">
          <button
            type="button"
            onClick={onToggleExpand}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            {expanded ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
            {expanded ? '收起明细' : `展开明细 (${b.total})`}
          </button>
          <button
            type="button"
            onClick={onOpenLogs}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <FileText className="w-3.5 h-3.5 text-sky-500 dark:text-sky-400" /> 日志
          </button>
          {onOpenTerminal && b.tmux_alive && (
            <button
              type="button"
              onClick={() => onOpenTerminal(session, b.tab_id, `下载-${b.id.slice(-4)}`)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-100 dark:bg-slate-800 text-slate-700 dark:text-slate-200 hover:bg-slate-200 dark:hover:bg-slate-700 cursor-pointer"
            >
              <TerminalSquare className="w-3.5 h-3.5 text-emerald-500 dark:text-emerald-400" /> 终端
            </button>
          )}
          {!isRunning && hasFailedItems && onRetryFailed && (
            <button
              type="button"
              onClick={() => onRetryFailed(b)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-amber-500/15 text-amber-600 dark:text-amber-400 hover:bg-amber-500/25 cursor-pointer"
            >
              <RotateCcw className="w-3.5 h-3.5" /> 重试失败项
            </button>
          )}
          {b.tmux_alive && onCancel && (
            <button
              type="button"
              onClick={() => onCancel(b)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 cursor-pointer"
            >
              <Square className="w-3 h-3 fill-current" /> 停止
            </button>
          )}
          {!isRunning && !b.tmux_alive && onDelete && (
            <button
              type="button"
              disabled={deleting}
              onClick={() => onDelete(b)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-rose-500/30 text-rose-600 dark:text-rose-400 hover:bg-rose-500/15 disabled:opacity-40 cursor-pointer"
              title="删除该条下载记录（不删除已下载视频文件）"
            >
              {deleting ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Trash2 className="w-3.5 h-3.5" />}
              删除
            </button>
          )}
        </div>
      </div>

      <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
        <div
          className={`h-full rounded-full transition-all duration-500 ${
            b.stage === 'failed'
              ? 'bg-rose-500'
              : b.stage === 'partial'
              ? 'bg-amber-500'
              : b.stage === 'succeeded'
              ? 'bg-emerald-500'
              : 'bg-sky-500'
          }`}
          style={{ width: `${Math.max(isRunning ? 2 : 0, Math.min(100, b.progress))}%` }}
        />
      </div>

      {expanded && (
        <div className="pt-1 divide-y divide-slate-200/70 dark:divide-slate-800/80">
          {(b.items || []).map((it) => {
            const im = DOWNLOAD_ITEM_STAGE_META[it.stage] || DOWNLOAD_ITEM_STAGE_META.pending;
            return (
              <div key={`${b.id}-${it.index}`} className="py-2 space-y-1">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2 min-w-0 flex-1">
                    <span className="font-mono text-[11px] text-slate-400">#{it.index + 1}</span>
                    <span className="font-mono font-semibold break-all">{it.file_name}</span>
                    <span className={`px-1.5 py-0.5 rounded-full border text-[10px] ${im.cls}`}>{im.label}</span>
                    <span className="font-mono text-[11px] text-sky-600 dark:text-sky-400">{it.progress.toFixed(1)}%</span>
                    {it.size_bytes ? (
                      <span className="text-[11px] font-mono text-slate-500 dark:text-slate-400">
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
                    style={{
                      width: `${
                        it.stage === 'succeeded'
                          ? 100
                          : it.stage === 'downloading'
                          ? Math.max(2, Math.min(100, it.progress))
                          : Math.max(0, Math.min(100, it.progress))
                      }%`,
                    }}
                  />
                </div>

                <div className="text-[11px] font-mono text-slate-500 break-all">
                  {it.output_path}
                  {it.detail ? ` | ${it.detail}` : ''}
                </div>
                {it.stage === 'failed' && it.error && (
                  <div className="text-[11px] text-rose-600 dark:text-rose-400 break-words">{it.error}</div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
};

export interface DownloadLogsModalProps {
  open: boolean;
  batchId: string;
  logsData:
    | DownloadLogsResponse
    | {
        stage?: string;
        tmux_alive?: boolean;
        pane_text?: string;
        log_text?: string;
      }
    | null;
  loading: boolean;
  tailLines?: 200 | 500 | 1000;
  onTailLinesChange?: (lines: 200 | 500 | 1000) => void;
  onRefresh: () => void;
  onClose: () => void;
}

export const DownloadLogsModal: React.FC<DownloadLogsModalProps> = ({
  open,
  batchId,
  logsData,
  loading,
  tailLines = 200,
  onTailLinesChange,
  onRefresh,
  onClose,
}) => {
  const { pushToast } = useToast();
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const followBottomRef = useRef(true);
  const programmaticScrollRef = useRef(false);
  const [atBottom, setAtBottom] = useState(true);

  const scrollToBottom = useCallback(() => {
    followBottomRef.current = true;
    setAtBottom(true);
    window.requestAnimationFrame(() => {
      const el = bodyRef.current;
      if (!el) return;
      programmaticScrollRef.current = true;
      el.scrollTop = el.scrollHeight;
      window.requestAnimationFrame(() => {
        programmaticScrollRef.current = false;
      });
    });
  }, []);

  const handleBodyScroll = useCallback((e: React.UIEvent<HTMLDivElement>) => {
    if (programmaticScrollRef.current) return;
    const el = e.currentTarget;
    const nextAtBottom = el.scrollHeight - el.scrollTop - el.clientHeight <= 40;
    followBottomRef.current = nextAtBottom;
    setAtBottom(nextAtBottom);
  }, []);

  useEffect(() => {
    if (!open) return;
    followBottomRef.current = true;
    setAtBottom(true);
  }, [open, batchId, tailLines]);

  useEffect(() => {
    if (!open || !followBottomRef.current) return;
    scrollToBottom();
  }, [open, logsData?.log_text, logsData?.pane_text, tailLines, scrollToBottom]);

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={`批量下载日志 (${batchId})`}
      subtitle={
        logsData
          ? `状态: ${logsData.stage || '-'} / ${logsData.tmux_alive ? '后台运行中' : '已结束'}`
          : undefined
      }
      icon={<CheckCircle2 className="w-4 h-4 text-sky-500" />}
      maxWidth="4xl"
      zIndexClass="z-[60]"
      bodyClassName="p-4 bg-slate-950 font-mono text-xs space-y-4"
      bodyRef={bodyRef}
      onBodyScroll={handleBodyScroll}
      headerExtra={
        <div className="flex items-center gap-2">
          {!atBottom && (
            <button
              type="button"
              onClick={scrollToBottom}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-sky-500/40 bg-sky-500/15 text-sky-400 hover:bg-sky-500/25 text-[11px] font-medium cursor-pointer"
              title="跳转至最新日志（底部）"
            >
              <ChevronDown className="w-3 h-3" />
              最新
            </button>
          )}
          {onTailLinesChange && (
            <div className="inline-flex items-center rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-100/80 dark:bg-slate-900 p-0.5 text-[11px]">
              {([200, 500, 1000] as const).map((cnt) => (
                <button
                  key={cnt}
                  type="button"
                  onClick={() => onTailLinesChange(cnt)}
                  className={`px-2 py-0.5 rounded-md font-medium transition-colors cursor-pointer ${
                    tailLines === cnt
                      ? 'bg-sky-500 text-white shadow-xs'
                      : 'text-slate-600 dark:text-slate-400 hover:text-slate-900 dark:hover:text-slate-200'
                  }`}
                >
                  {cnt}行
                </button>
              ))}
            </div>
          )}
          <div className="flex items-center gap-1">
            <button
              type="button"
              onClick={async () => {
                const text = logsData?.log_text || logsData?.pane_text || '';
                await navigator.clipboard.writeText(text);
                pushToast({ type: 'success', title: '已复制下载日志' });
              }}
              className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              title="复制日志"
            >
              <Copy className="w-4 h-4" />
            </button>
            <button
              type="button"
              onClick={onRefresh}
              className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              title="立即刷新"
            >
              <RefreshCw className={`w-4 h-4 ${loading ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>
      }
    >
      {logsData?.pane_text && (
        <div>
          <div className="text-[11px] text-emerald-400 mb-1">实时 tmux 输出：</div>
          <pre className="whitespace-pre-wrap break-words text-emerald-200 bg-slate-900/70 border border-slate-800 rounded-xl p-3">
            {logsData.pane_text}
          </pre>
        </div>
      )}
      <div>
        <div className="text-[11px] text-sky-400 mb-1">批次日志尾部（最近 {tailLines} 行）：</div>
        <pre className="whitespace-pre-wrap break-words text-slate-200">
          {logsData?.log_text || (loading ? '正在读取下载日志...' : '暂无日志输出')}
        </pre>
      </div>
    </Modal>
  );
};

export const VideoDownloadPanel: React.FC<VideoDownloadPanelProps> = ({
  session,
  sessionExists,
  visible = true,
  showList = true,
  frameless = false,
  externalBatches,
  defaultDir,
  defaultConcurrency,
  activeBatchId,
  onOpenTerminal,
  onActiveCountChange,
  onSubmitted,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();

  const [rawURLs, setRawURLs] = useState('');
  const [targetDir, setTargetDir] = useState(defaultDir || '/content/jasna-inputs');
  const presetDirs = useMemo(() => {
    const set = new Set<string>();
    if (defaultDir?.trim()) set.add(defaultDir.trim());
    DEFAULT_PRESET_DIRS.forEach((d) => set.add(d));
    return Array.from(set);
  }, [defaultDir]);
  const [concurrency, setConcurrency] = useState<number>(defaultConcurrency || 2);
  const [skipExisting, setSkipExisting] = useState(true);
  const [ffprobeCheck, setFfprobeCheck] = useState(true);

  const [submitting, setSubmitting] = useState(false);
  const [loading, setLoading] = useState(false);
  const [batches, setBatches] = useState<DownloadBatchStatus[]>([]);
  const [expandedMap, setExpandedMap] = useState<Record<string, boolean>>({});
  const [deletingBatchId, setDeletingBatchId] = useState('');

  const [logsBatchId, setLogsBatchId] = useState('');
  const [logsOpen, setLogsOpen] = useState(false);
  const [logsData, setLogsData] = useState<DownloadLogsResponse | null>(null);
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [logTailLines, setLogTailLines] = useState<200 | 500 | 1000>(200);

  useEffect(() => {
    if (defaultDir && defaultDir.trim()) {
      setTargetDir(defaultDir.trim());
    }
  }, [defaultDir]);

  useEffect(() => {
    if (defaultConcurrency && defaultConcurrency >= 1 && defaultConcurrency <= 4) {
      setConcurrency(defaultConcurrency);
    }
  }, [defaultConcurrency]);

  const parsedLines = useMemo(() => {
    const res = parseUrlLines(rawURLs, 50);
    return { valid: res.valid, invalidCount: res.invalid.length, truncated: res.truncated };
  }, [rawURLs]);

  const activeBatchCount = useMemo(
    () => batches.filter((b) => b.stage === 'queued' || b.stage === 'downloading').length,
    [batches]
  );

  const effectiveActiveBatchId = useMemo(
    () => activeBatchId || batches.find((b) => b.stage === 'queued' || b.stage === 'downloading')?.id || '',
    [activeBatchId, batches]
  );

  useEffect(() => {
    if (showList) {
      onActiveCountChange?.(activeBatchCount);
    }
  }, [showList, activeBatchCount, onActiveCountChange]);

  const fetchBatches = useCallback(
    async (silent = false) => {
      if (!session || !sessionExists) {
        setBatches([]);
        return;
      }
      if (!silent) setLoading(true);
      try {
        const res = await api.listDownloads(session);
        setBatches(res.downloads || []);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '获取批量下载列表失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [session, sessionExists, pushToast]
  );

  useEffect(() => {
    if (externalBatches) {
      setBatches(externalBatches);
    }
  }, [externalBatches]);

  useEffect(() => {
    if (!showList || !visible || !session || !sessionExists || externalBatches) return;
    void fetchBatches(false);
    const unsub = subscribeJasnaStream(session, {
      onOverview: () => {},
      onDownloads: (list) => {
        setBatches(list);
        setLoading(false);
      },
    });
    return unsub;
  }, [showList, visible, session, sessionExists, externalBatches, fetchBatches]);

  const fetchLogs = useCallback(
    async (batchId: string, silent = false) => {
      if (!session || !sessionExists || !batchId) return;
      if (!silent) setLoadingLogs(true);
      try {
        const res = await api.downloadLogs(session, batchId, logTailLines);
        setLogsData(res);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '读取下载日志失败',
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
    if (!showList || !visible || !logsOpen || !logsBatchId || !session || !sessionExists) return;
    setLoadingLogs(true);
    const unsub = subscribeJasnaLogsStream(session, logsBatchId, 'download', logTailLines, {
      onDownloadLogs: (res) => {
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
    return unsub;
  }, [showList, visible, logsOpen, logsBatchId, logTailLines, session, sessionExists]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!session || !sessionExists) return;
    if (parsedLines.valid.length === 0) {
      pushToast({ type: 'error', title: '请输入至少一条有效的 HTTP/HTTPS 视频直链' });
      return;
    }
    if (parsedLines.invalidCount > 0) {
      pushToast({
        type: 'error',
        title: `存在 ${parsedLines.invalidCount} 条格式无效的链接`,
        detail: '请检查每行是否以 http:// 或 https:// 开头且不含空格',
      });
      return;
    }
    if (parsedLines.truncated > 0) {
      pushToast({ type: 'error', title: '单批最多支持 50 条视频链接', detail: `当前超出 ${parsedLines.truncated} 条` });
      return;
    }
    const cleanDir = targetDir.trim();
    if (!cleanDir.startsWith('/') && !cleanDir.startsWith('~/')) {
      pushToast({ type: 'error', title: '保存目录必须是以 / 或 ~/ 开头的远端路径' });
      return;
    }

    setSubmitting(true);
    try {
      const res = await api.submitDownload(session, {
        items: parsedLines.valid,
        target_dir: cleanDir,
        concurrency,
        skip_existing: skipExisting,
        skip_probe: !ffprobeCheck,
      });
      setRawURLs('');
      setExpandedMap((prev) => ({ ...prev, [res.batch.id]: true }));
      if (res.merged) {
        const added = res.added_count ?? parsedLines.valid.length;
        const skipped = res.skipped_duplicates ?? 0;
        if (added === 0) {
          pushToast({
            type: 'info',
            title: `链接已在当前下载队列 ${res.batch.id} 中`,
            detail: `已跳过 ${skipped || parsedLines.valid.length} 条重复链接`,
          });
        } else {
          pushToast({
            type: 'success',
            title: `已并入当前下载队列 ${res.batch.id}（新增 ${added} 项，队列共 ${res.batch.total} 项）`,
            detail:
              skipped > 0
                ? `已去重 ${skipped} 项 | 当前严格并发 ${res.batch.concurrency} 线程`
                : `当前严格并发 ${res.batch.concurrency} 线程 | 会话 ${res.batch.tmux_session}`,
          });
        }
      } else {
        pushToast({
          type: 'success',
          title: `已启动批量下载 (${res.batch.total} 个文件)`,
          detail: `目标目录: ${res.batch.target_dir} | 会话 ${res.batch.tmux_session}`,
        });
      }
      onSubmitted?.(res.batch);
      if (showList) {
        await fetchBatches(true);
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '启动批量下载失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSubmitting(false);
    }
  };

  const handleRetryFailed = async (batch: DownloadBatchStatus) => {
    const failedItems = (batch.items || []).filter((it) => it.stage === 'failed' || it.stage === 'cancelled');
    if (failedItems.length === 0) return;
    try {
      const res = await api.submitDownload(session, {
        items: failedItems.map((it) => ({ url: it.url, file_name: it.file_name })),
        target_dir: batch.target_dir,
        concurrency: batch.concurrency || concurrency,
        skip_existing: batch.skip_existing,
        skip_probe: batch.skip_probe,
      });
      setExpandedMap((prev) => ({ ...prev, [res.batch.id]: true }));
      const added = res.added_count ?? failedItems.length;
      pushToast({
        type: 'success',
        title: res.merged
          ? `已将失败项并入当前队列 ${res.batch.id}（新增 ${added} 项）`
          : `已重新发起失败项下载 (${res.batch.total} 项)`,
        detail: `支持 .part 断点续传 -> ${res.batch.target_dir}`,
      });
      await fetchBatches(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '重试失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleCancelBatch = async (batch: DownloadBatchStatus) => {
    const ok = await confirm({
      title: `取消批量下载 ${batch.id}？`,
      description: '正在下载的队列将被中断。',
      confirmLabel: '确认取消',
      tone: 'warning',
    });
    if (!ok) return;
    try {
      await api.cancelDownload(session, batch.id);
      pushToast({ type: 'info', title: `已取消下载批次 ${batch.id}` });
      await fetchBatches(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '取消失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleDeleteBatch = async (batch: DownloadBatchStatus) => {
    const ok = await confirm({
      title: `删除下载记录 ${batch.id}？`,
      description: '仅删除记录与日志，目标目录中已下载的视频文件会保留。',
      confirmLabel: '确认删除',
      tone: 'danger',
    });
    if (!ok) return;
    setDeletingBatchId(batch.id);
    try {
      await api.deleteDownload(session, batch.id);
      pushToast({
        type: 'info',
        title: `已删除下载记录 ${batch.id}`,
        detail: '仅删除记录与日志，目标目录中的视频文件未受影响',
      });
      await fetchBatches(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '删除记录失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeletingBatchId('');
    }
  };

  return (
    <div className="space-y-4">
      {/* Batch Download Creator Card */}
      <form
        onSubmit={handleSubmit}
        className={
          frameless
            ? 'space-y-4'
            : 'rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-4 shadow-sm'
        }
      >
        {frameless ? (
          <p className="text-xs text-slate-500">
            仅将直链下载保存到指定远端目录（独立 tmux 会话，不关联推理任务队列，支持断点续传）
          </p>
        ) : (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <h3 className="text-sm sm:text-base font-bold flex items-center gap-2">
                <Download className="w-4 h-4 text-sky-400" />
                独立批量视频下载（支持自定义目标目录）
              </h3>
              <p className="text-xs text-slate-500 mt-0.5">
                仅将直链下载保存到指定远端目录（独立 tmux 会话，不关联推理任务队列，支持断点续传）
              </p>
            </div>
            {showList && (
              <div className="flex items-center gap-2">
                {activeBatchCount > 0 && (
                  <span className="text-[11px] px-2.5 py-0.5 rounded-full bg-sky-500/15 text-sky-400 border border-sky-500/30 font-semibold">
                    进行中 {activeBatchCount} 批
                  </span>
                )}
                <button
                  type="button"
                  onClick={() => void fetchBatches(false)}
                  disabled={!sessionExists || loading}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
                >
                  <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
                  刷新列表
                </button>
              </div>
            )}
          </div>
        )}

        <div className="space-y-1.5">
          {effectiveActiveBatchId && (
            <div className="rounded-xl border border-sky-500/30 bg-sky-500/10 px-3 py-2 text-[11px] text-sky-700 dark:text-sky-300">
              当前已有运行中的下载队列 <span className="font-mono font-semibold">{effectiveActiveBatchId}</span>，本次提交的新链接将自动融合进同一队列并严格遵守并发上限。
            </div>
          )}
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <label className="font-medium text-slate-600 dark:text-slate-400">
              视频下载链接（每行一条，支持 <code className="font-mono text-sky-600 dark:text-sky-400">URL | 自定义文件名.mp4</code>）
            </label>
            <div className="flex items-center gap-2">
              <span className="text-[11px] font-mono text-slate-500 dark:text-slate-400">
                有效 {parsedLines.valid.length} 条
                {parsedLines.invalidCount > 0 && (
                  <span className="text-rose-600 dark:text-rose-400 ml-1.5">/ 无效 {parsedLines.invalidCount} 条</span>
                )}
                {parsedLines.truncated > 0 && (
                  <span className="text-amber-600 dark:text-amber-400 ml-1.5">/ 超出 {parsedLines.truncated} 条</span>
                )}
              </span>
              {rawURLs.trim() && (
                <button
                  type="button"
                  onClick={() => setRawURLs('')}
                  className="inline-flex items-center gap-1 text-[11px] text-slate-400 hover:text-rose-400 cursor-pointer"
                >
                  <Trash2 className="w-3 h-3" /> 清空
                </button>
              )}
            </div>
          </div>
          <textarea
            rows={4}
            value={rawURLs}
            onChange={(e) => setRawURLs(e.target.value)}
            placeholder={
              'https://example.com/clip-01.mp4\nhttps://example.com/raw?id=2 | clip-02.mkv\n支持一次粘贴最多 50 条 HTTP/HTTPS 直链'
            }
            spellCheck={false}
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 p-3 text-xs font-mono leading-relaxed"
          />
        </div>

        <div className="grid grid-cols-1 lg:grid-cols-12 gap-3 text-xs">
          <div className="lg:col-span-6 space-y-1.5">
            <label className="block font-medium text-slate-500">远端保存目录（支持任意目录 / Google Drive 挂载盘）</label>
            <div className="flex items-center gap-2">
              <FolderOpen className="w-4 h-4 text-amber-400 shrink-0" />
              <input
                value={targetDir}
                onChange={(e) => setTargetDir(e.target.value)}
                placeholder="/content/jasna-inputs"
                required
                className="flex-1 min-w-0 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono text-xs"
              />
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {presetDirs.map((preset) => (
                <button
                  key={preset}
                  type="button"
                  onClick={() => setTargetDir(preset)}
                  className={`px-2 py-0.5 rounded-lg text-[11px] font-mono border cursor-pointer ${
                    targetDir === preset
                      ? 'border-sky-500/40 bg-sky-500/15 text-sky-400'
                      : 'border-slate-300 dark:border-slate-700 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800'
                  }`}
                >
                  {preset}
                </button>
              ))}
            </div>
          </div>

          <div className="lg:col-span-6 flex flex-wrap items-end justify-between gap-3">
            <div className="space-y-1.5">
              <label className="block font-medium text-slate-500">并发下载数</label>
              <select
                value={concurrency}
                onChange={(e) => setConcurrency(Number(e.target.value) || 2)}
                className={`${SELECT_SM_CLASS} font-mono w-auto`}
              >
                {[1, 2, 3, 4].map((n) => (
                  <option key={n} value={n}>
                    {n} 线程并发
                  </option>
                ))}
              </select>
            </div>

            <div className="flex flex-wrap items-center gap-4 pb-1.5">
              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={skipExisting}
                  onChange={(e) => setSkipExisting(e.target.checked)}
                  className={CHECKBOX_CLASS}
                />
                <span>跳过已存在文件</span>
              </label>
              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={ffprobeCheck}
                  onChange={(e) => setFfprobeCheck(e.target.checked)}
                  className={CHECKBOX_CLASS}
                />
                <span>校验视频流 (ffprobe)</span>
              </label>
            </div>

            <button
              type="submit"
              disabled={!sessionExists || submitting || parsedLines.valid.length === 0 || parsedLines.invalidCount > 0}
              className="w-full sm:w-auto inline-flex items-center justify-center gap-2 px-4 py-2.5 rounded-xl bg-sky-500 hover:bg-sky-400 text-slate-950 font-bold text-xs disabled:opacity-40 cursor-pointer"
            >
              {submitting ? <Loader2 className="w-4 h-4 animate-spin" /> : <Download className="w-4 h-4" />}
              开始批量下载 ({parsedLines.valid.length} 条)
            </button>
          </div>
        </div>
      </form>

      {/* Download Batches Status List */}
      {showList && (
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-3 shadow-sm">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h4 className="text-sm font-semibold">批量下载任务记录 ({batches.length})</h4>
            <span className="text-[11px] text-slate-500">仅下载保存到指定远端目录，支持多链接进度追踪、日志查看与失败项重试</span>
          </div>

          {!session || !sessionExists ? (
            <div className="py-6 text-center text-xs text-slate-500">请先选择一台在线算力节点</div>
          ) : batches.length === 0 ? (
            <div className="py-6 text-center text-xs text-slate-500">
              当前节点暂无批量下载任务，可在上方输入多条视频直链并指定保存目录。
            </div>
          ) : (
            <div className="space-y-3">
              {batches.map((b, bIdx) => {
                const isRunning = b.stage === 'queued' || b.stage === 'downloading';
                const expanded = expandedMap[b.id] ?? (isRunning || bIdx === 0);
                return (
                  <DownloadBatchRow
                    key={b.id}
                    batch={b}
                    session={session}
                    expanded={expanded}
                    deleting={deletingBatchId === b.id}
                    onToggleExpand={() => setExpandedMap((prev) => ({ ...prev, [b.id]: !expanded }))}
                    onOpenLogs={() => {
                      setLogTailLines(200);
                      setLogsBatchId(b.id);
                      setLogsOpen(true);
                    }}
                    onOpenTerminal={onOpenTerminal}
                    onRetryFailed={(batch) => void handleRetryFailed(batch)}
                    onCancel={(batch) => void handleCancelBatch(batch)}
                    onDelete={(batch) => void handleDeleteBatch(batch)}
                  />
                );
              })}
            </div>
          )}
        </div>
      )}

      {/* Download Logs Modal */}
      {showList && (
        <DownloadLogsModal
          open={logsOpen}
          batchId={logsBatchId}
          logsData={logsData}
          loading={loadingLogs}
          tailLines={logTailLines}
          onTailLinesChange={setLogTailLines}
          onRefresh={() => void fetchLogs(logsBatchId, false)}
          onClose={() => setLogsOpen(false)}
        />
      )}
    </div>
  );
};
