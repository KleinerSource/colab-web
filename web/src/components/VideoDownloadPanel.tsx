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
import { LOG_TAIL_OPTIONS, type LogTailOption, formatBytes, formatTaskDuration, formatTaskTime } from '../constants/jasna';
import type { DownloadBatchStatus, DownloadLogsResponse } from '../types';
import { parseUrlLines } from '../utils/urlList';
import { useToast } from './Toast';
import { CardActionButton } from './ui/CardActionButton';
import { useConfirm } from './ui/ConfirmDialog';
import { CHECKBOX_CLASS } from './ui/FormControls';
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
  onClose?: () => void;
}

const DEFAULT_PRESET_DIRS = [
  '~/jasna-work/inputs',
  '/content/inputs',
  '/content/videos',
  '/content/drive/MyDrive/Jasna/input',
];

const DOWNLOAD_PREFS_STORAGE_KEY = 'colab_video_download_prefs_v1';

interface VideoDownloadPrefs {
  lastTargetDir?: string;
  bySession?: Record<string, string>;
  recentDirs?: string[];
  concurrency?: number;
  skipExisting?: boolean;
  ffprobeCheck?: boolean;
}

function isValidRemoteDir(dir?: string): boolean {
  const trimmed = (dir || '').trim();
  return trimmed.startsWith('/') || trimmed.startsWith('~/');
}

function loadDownloadPrefs(): VideoDownloadPrefs {
  try {
    const raw = localStorage.getItem(DOWNLOAD_PREFS_STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as VideoDownloadPrefs;
    return parsed && typeof parsed === 'object' ? parsed : {};
  } catch {
    return {};
  }
}

function saveDownloadPrefs(
  patch: Partial<VideoDownloadPrefs> & {
    sessionKey?: string;
    sessionDir?: string;
    addRecentDir?: string;
  }
): VideoDownloadPrefs {
  const current = loadDownloadPrefs();
  const nextBySession = { ...(current.bySession || {}) };
  if (patch.sessionKey && isValidRemoteDir(patch.sessionDir)) {
    nextBySession[patch.sessionKey] = patch.sessionDir!.trim();
  }
  let nextRecent = Array.isArray(current.recentDirs)
    ? current.recentDirs.filter((d) => isValidRemoteDir(d))
    : [];
  if (isValidRemoteDir(patch.addRecentDir)) {
    const clean = patch.addRecentDir!.trim();
    nextRecent = [clean, ...nextRecent.filter((d) => d !== clean)].slice(0, 4);
  }
  const next: VideoDownloadPrefs = {
    lastTargetDir:
      patch.lastTargetDir !== undefined && isValidRemoteDir(patch.lastTargetDir)
        ? patch.lastTargetDir.trim()
        : current.lastTargetDir,
    bySession: nextBySession,
    recentDirs: nextRecent,
    concurrency:
      typeof patch.concurrency === 'number' && patch.concurrency >= 1 && patch.concurrency <= 4
        ? patch.concurrency
        : current.concurrency,
    skipExisting:
      typeof patch.skipExisting === 'boolean' ? patch.skipExisting : current.skipExisting,
    ffprobeCheck:
      typeof patch.ffprobeCheck === 'boolean' ? patch.ffprobeCheck : current.ffprobeCheck,
  };
  try {
    localStorage.setItem(DOWNLOAD_PREFS_STORAGE_KEY, JSON.stringify(next));
  } catch {
    // ignore storage quota errors
  }
  return next;
}

function resolveInitialTargetDir(
  prefs: VideoDownloadPrefs,
  session: string,
  defaultDir?: string
): string {
  if (session && isValidRemoteDir(prefs.bySession?.[session])) {
    return prefs.bySession![session].trim();
  }
  if (isValidRemoteDir(prefs.lastTargetDir)) {
    return prefs.lastTargetDir!.trim();
  }
  if (isValidRemoteDir(defaultDir)) {
    return defaultDir!.trim();
  }
  return '/content/inputs';
}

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
  variant?: 'card' | 'list';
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
  variant = 'card',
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
  const isList = variant === 'list';

  return (
    <div
      role={isList ? 'button' : undefined}
      tabIndex={isList ? 0 : undefined}
      onClick={isList ? onToggleExpand : undefined}
      onKeyDown={
        isList
          ? (e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                onToggleExpand();
              }
            }
          : undefined
      }
      className={
        isList
          ? 'px-3 py-3 hover:bg-slate-50/70 dark:hover:bg-slate-800/35 cursor-pointer transition-colors text-xs'
          : 'rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 sm:p-4 space-y-2.5 text-xs'
      }
    >
      <div className={`flex flex-wrap ${isList ? 'items-center' : 'items-start'} justify-between gap-2`}>
        <div className={`${isList ? 'space-y-0.5' : 'space-y-1'} min-w-0 flex-1`}>
          <div className="flex flex-wrap items-center gap-2">
            {isList && (
              <>
                <span className="px-1.5 py-0.5 rounded-md border border-sky-500/30 bg-sky-500/10 text-sky-600 dark:text-sky-400 text-[10px] font-semibold">
                  下载
                </span>
                <span className="px-1.5 py-0.5 rounded-md border border-slate-300 dark:border-slate-700 bg-slate-100 dark:bg-slate-800/70 text-slate-600 dark:text-slate-300 text-[10px] font-medium">
                  并发 {b.concurrency}
                </span>
              </>
            )}
            <span className={`font-mono ${isList ? 'font-semibold' : 'font-bold'} text-slate-900 dark:text-slate-100`}>
              {b.id}
            </span>
            <span className={`px-2 py-0.5 rounded-full border ${isList ? 'text-[10px]' : 'text-[11px] font-medium'} ${sm.cls}`}>
              {sm.label}
            </span>
            <span className={`font-mono ${isList ? 'font-medium text-slate-700 dark:text-slate-200' : 'text-slate-500 dark:text-slate-400'}`}>
              {isList ? '' : '已完成 '}
              {b.completed}/{b.total}
              {b.failed > 0 ? ` (失败 ${b.failed})` : ''}
            </span>
            {(!isList || isRunning) && (
              <span className="font-mono font-semibold text-sky-600 dark:text-sky-400">{b.progress.toFixed(1)}%</span>
            )}
            {isList ? (
              <span className="font-mono text-[11px] text-slate-500">
                {formatTaskTime(b.finished_at || b.updated_at || b.created_at)} · {formatTaskDuration(b.duration_sec)}
              </span>
            ) : (
              <span className="inline-flex items-center gap-1 text-[11px] font-mono text-slate-500 dark:text-slate-400">
                <Clock className="w-3 h-3" />
                {formatTaskDuration(b.duration_sec)}
              </span>
            )}
          </div>
          {isList ? (
            <div className="text-[11px] font-mono min-w-0 truncate" title={b.target_dir}>
              <span className="text-slate-500 font-sans">目标目录: </span>
              <span className="text-sky-600 dark:text-sky-400">{b.target_dir}</span>
            </div>
          ) : (
            <div className="text-[11px] font-mono text-slate-500 break-all">
              目标目录: {b.target_dir} | 并发 {b.concurrency}
            </div>
          )}
        </div>

        <div
          className="flex flex-wrap items-center gap-1.5 shrink-0"
          onClick={isList ? (e) => e.stopPropagation() : undefined}
        >
          <CardActionButton
            tone="neutral"
            onClick={onToggleExpand}
            icon={
              expanded ? (
                <ChevronUp className="w-3.5 h-3.5 shrink-0" />
              ) : (
                <ChevronDown className="w-3.5 h-3.5 shrink-0" />
              )
            }
          >
            {isList ? (expanded ? '收起' : `明细 (${b.total})`) : expanded ? '收起明细' : `展开明细 (${b.total})`}
          </CardActionButton>
          <CardActionButton
            tone="sky"
            onClick={onOpenLogs}
            icon={<FileText className="w-3 h-3 shrink-0" />}
          >
            日志
          </CardActionButton>
          {onOpenTerminal && b.tmux_alive && (
            <CardActionButton
              tone="emerald"
              onClick={() => onOpenTerminal(session, b.tab_id, `下载-${b.id.slice(-4)}`)}
              icon={<TerminalSquare className="w-3 h-3 shrink-0" />}
            >
              终端
            </CardActionButton>
          )}
          {!isRunning && hasFailedItems && onRetryFailed && (
            <CardActionButton
              tone="amber"
              onClick={() => onRetryFailed(b)}
              icon={<RotateCcw className="w-3 h-3 shrink-0" />}
            >
              重试失败项
            </CardActionButton>
          )}
          {b.tmux_alive && onCancel && (
            <CardActionButton
              tone="rose"
              onClick={() => onCancel(b)}
              icon={<Square className="w-2.5 h-2.5 fill-current shrink-0" />}
            >
              停止
            </CardActionButton>
          )}
          {!isRunning && !b.tmux_alive && onDelete && (
            <CardActionButton
              tone="rose"
              disabled={deleting}
              onClick={() => onDelete(b)}
              title="删除该条下载记录（不删除已下载视频文件）"
              icon={
                deleting ? (
                  <Loader2 className="w-3 h-3 animate-spin shrink-0" />
                ) : (
                  <Trash2 className="w-3 h-3 shrink-0" />
                )
              }
            >
              删除
            </CardActionButton>
          )}
        </div>
      </div>

      {(!isList || isRunning) && (
        <div className={`${isList ? 'mt-2.5 ' : ''}h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden`}>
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
      )}

      {expanded && (
        <div
          onClick={isList ? (e) => e.stopPropagation() : undefined}
          className={
            isList
              ? 'mt-2.5 rounded-xl border border-slate-200/80 dark:border-slate-800/90 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-1 divide-y divide-slate-200/70 dark:divide-slate-800/80'
              : 'pt-1 divide-y divide-slate-200/70 dark:divide-slate-800/80'
          }
        >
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
  tailLines?: LogTailOption;
  onTailLinesChange?: (lines: LogTailOption) => void;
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
      maxWidth="5xl"
      zIndexClass="z-[60]"
      bodyClassName="p-4 bg-slate-950 font-mono text-xs space-y-4"
      bodyRef={bodyRef}
      onBodyScroll={handleBodyScroll}
      headerExtra={
        <div className="flex flex-wrap items-center justify-end gap-2">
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
              {LOG_TAIL_OPTIONS.map((cnt) => (
                <button
                  key={cnt}
                  type="button"
                  onClick={() => onTailLinesChange(cnt)}
                  className={`px-2 py-0.5 rounded-md font-medium whitespace-nowrap transition-colors cursor-pointer ${
                    tailLines === cnt
                      ? 'bg-sky-500 text-white shadow-xs'
                      : 'text-slate-600 dark:text-slate-400 hover:text-slate-900 dark:hover:text-slate-200'
                  }`}
                >
                  {cnt === -1 ? '全部' : `${cnt}行`}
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
        <div className="text-[11px] text-sky-400 mb-1">
          {tailLines === -1 ? '批次日志（全部）：' : `批次日志尾部（最近 ${tailLines} 行）：`}
        </div>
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
  onClose,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();

  const initialPrefsRef = useRef<VideoDownloadPrefs | null>(null);
  if (!initialPrefsRef.current) {
    initialPrefsRef.current = loadDownloadPrefs();
  }

  const [rawURLs, setRawURLs] = useState('');
  const [targetDir, setTargetDir] = useState(() =>
    resolveInitialTargetDir(initialPrefsRef.current!, session, defaultDir)
  );
  const [recentDirs, setRecentDirs] = useState<string[]>(() =>
    (initialPrefsRef.current!.recentDirs || []).filter((d) => isValidRemoteDir(d))
  );
  const presetDirs = useMemo(() => {
    const set = new Set<string>();
    recentDirs.forEach((d) => {
      if (isValidRemoteDir(d)) set.add(d.trim());
    });
    if (isValidRemoteDir(defaultDir)) set.add(defaultDir!.trim());
    DEFAULT_PRESET_DIRS.forEach((d) => set.add(d));
    return Array.from(set);
  }, [recentDirs, defaultDir]);
  const recentDirSet = useMemo(() => new Set(recentDirs), [recentDirs]);
  const defaultPresetSet = useMemo(() => new Set(DEFAULT_PRESET_DIRS), []);
  const [concurrency, setConcurrency] = useState<number>(() => {
    const saved = initialPrefsRef.current!.concurrency;
    if (typeof saved === 'number' && saved >= 1 && saved <= 4) return saved;
    if (defaultConcurrency && defaultConcurrency >= 1 && defaultConcurrency <= 4) {
      return defaultConcurrency;
    }
    return 2;
  });
  const [skipExisting, setSkipExisting] = useState<boolean>(
    () => initialPrefsRef.current!.skipExisting ?? true
  );
  const [ffprobeCheck, setFfprobeCheck] = useState<boolean>(
    () => initialPrefsRef.current!.ffprobeCheck ?? true
  );

  const [submitting, setSubmitting] = useState(false);
  const [loading, setLoading] = useState(false);
  const [batches, setBatches] = useState<DownloadBatchStatus[]>([]);
  const [expandedMap, setExpandedMap] = useState<Record<string, boolean>>({});
  const [deletingBatchId, setDeletingBatchId] = useState('');

  const [logsBatchId, setLogsBatchId] = useState('');
  const [logsOpen, setLogsOpen] = useState(false);
  const [logsData, setLogsData] = useState<DownloadLogsResponse | null>(null);
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [logTailLines, setLogTailLines] = useState<LogTailOption>(200);

  useEffect(() => {
    const prefs = loadDownloadPrefs();
    setTargetDir(resolveInitialTargetDir(prefs, session, defaultDir));
  }, [session, defaultDir]);

  useEffect(() => {
    const prefs = loadDownloadPrefs();
    if (
      typeof prefs.concurrency !== 'number' &&
      defaultConcurrency &&
      defaultConcurrency >= 1 &&
      defaultConcurrency <= 4
    ) {
      setConcurrency(defaultConcurrency);
    }
  }, [defaultConcurrency]);

  const updateTargetDir = (nextDir: string) => {
    setTargetDir(nextDir);
    if (isValidRemoteDir(nextDir)) {
      saveDownloadPrefs({
        lastTargetDir: nextDir,
        sessionKey: session || undefined,
        sessionDir: nextDir,
      });
    }
  };

  const updateConcurrency = (next: number) => {
    setConcurrency(next);
    saveDownloadPrefs({ concurrency: next });
  };

  const updateSkipExisting = (next: boolean) => {
    setSkipExisting(next);
    saveDownloadPrefs({ skipExisting: next });
  };

  const updateFfprobeCheck = (next: boolean) => {
    setFfprobeCheck(next);
    saveDownloadPrefs({ ffprobeCheck: next });
  };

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
      const updatedPrefs = saveDownloadPrefs({
        lastTargetDir: cleanDir,
        sessionKey: session || undefined,
        sessionDir: cleanDir,
        addRecentDir: cleanDir,
        concurrency,
        skipExisting,
        ffprobeCheck,
      });
      setRecentDirs(updatedPrefs.recentDirs || []);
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
            ? 'space-y-3.5'
            : 'rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-4 shadow-sm'
        }
      >
        {!frameless && (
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

        {effectiveActiveBatchId && (
          <div className="rounded-xl border border-sky-500/30 bg-sky-500/10 px-3 py-2 text-[11px] text-sky-700 dark:text-sky-300">
            当前已有运行中的下载队列 <span className="font-mono font-semibold">{effectiveActiveBatchId}</span>，本次提交的新链接将自动融合进同一队列并严格遵守并发上限。
          </div>
        )}

        {/* Card 1: Video URLs */}
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/40 dark:bg-slate-950/35 p-3.5 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <label className="font-semibold text-slate-700 dark:text-slate-200">
              视频下载链接
              <span className="ml-2 font-normal text-[11px] text-slate-400">
                每行一条，支持 <code className="font-mono text-sky-600 dark:text-sky-400">URL | 自定义文件名.mp4</code>
              </span>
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
            rows={frameless ? 5 : 4}
            value={rawURLs}
            onChange={(e) => setRawURLs(e.target.value)}
            placeholder={
              'https://example.com/clip-01.mp4\nhttps://example.com/raw?id=2 | clip-02.mkv\n支持一次粘贴最多 50 条 HTTP/HTTPS 直链'
            }
            spellCheck={false}
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 p-3 text-xs font-mono leading-relaxed text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-sky-500/40"
          />
        </div>

        {/* Card 2: Directory & Options */}
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/40 dark:bg-slate-950/35 p-3.5 space-y-3.5 text-xs">
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label className="font-semibold text-slate-700 dark:text-slate-200">远端保存目录</label>
              <span className="text-[11px] font-normal text-slate-400">
                支持任意目录 / Google Drive 挂载盘
              </span>
            </div>
            <div className="relative">
              <FolderOpen className="w-4 h-4 text-amber-500 dark:text-amber-400 pointer-events-none absolute left-3 top-1/2 -translate-y-1/2" />
              <input
                value={targetDir}
                onChange={(e) => updateTargetDir(e.target.value)}
                placeholder="/content/inputs"
                required
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 pl-9 pr-3 py-2 font-mono text-xs text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-sky-500/40"
              />
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {presetDirs.map((preset) => {
                const isSelected = targetDir.trim() === preset;
                const isRecentCustom = recentDirSet.has(preset) && !defaultPresetSet.has(preset);
                return (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => updateTargetDir(preset)}
                    className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-lg text-[11px] font-mono border cursor-pointer transition-colors ${
                      isSelected
                        ? 'border-sky-500/50 bg-sky-500/15 text-sky-600 dark:text-sky-300 font-medium'
                        : 'border-slate-200 dark:border-slate-700/80 bg-white/80 dark:bg-slate-900/60 text-slate-500 dark:text-slate-400 hover:border-slate-300 dark:hover:border-slate-600 hover:text-slate-700 dark:hover:text-slate-200'
                    }`}
                  >
                    {isRecentCustom && (
                      <span className="font-sans text-[10px] text-sky-500 dark:text-sky-400">最近</span>
                    )}
                    <span>{preset}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div className="pt-3 border-t border-slate-200/80 dark:border-slate-800/80 flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2">
              <span className="font-medium text-slate-600 dark:text-slate-300">并发线程</span>
              <div className="inline-flex items-center rounded-lg border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-950 p-0.5">
                {[1, 2, 3, 4].map((n) => (
                  <button
                    key={n}
                    type="button"
                    onClick={() => updateConcurrency(n)}
                    className={`px-2.5 py-1 rounded-md text-[11px] font-mono cursor-pointer transition-colors ${
                      concurrency === n
                        ? 'bg-sky-500 text-slate-950 font-semibold shadow-xs'
                        : 'text-slate-500 dark:text-slate-400 hover:text-slate-800 dark:hover:text-slate-200'
                    }`}
                  >
                    {n}x
                  </button>
                ))}
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-4">
              <label className="inline-flex items-center gap-1.5 cursor-pointer text-slate-700 dark:text-slate-200">
                <input
                  type="checkbox"
                  checked={skipExisting}
                  onChange={(e) => updateSkipExisting(e.target.checked)}
                  className={CHECKBOX_CLASS}
                />
                <span>跳过已存在文件</span>
              </label>
              <label className="inline-flex items-center gap-1.5 cursor-pointer text-slate-700 dark:text-slate-200">
                <input
                  type="checkbox"
                  checked={ffprobeCheck}
                  onChange={(e) => updateFfprobeCheck(e.target.checked)}
                  className={CHECKBOX_CLASS}
                />
                <span>校验视频流 (ffprobe)</span>
              </label>
            </div>
          </div>
        </div>

        {/* Bottom Action Row */}
        <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
          <span className="text-[11px] text-slate-400">自动记住保存目录、并发与校验偏好</span>
          <div className="flex items-center gap-2 ml-auto">
            {onClose && (
              <button
                type="button"
                onClick={onClose}
                disabled={submitting}
                className="px-4 py-2 rounded-xl text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
              >
                取消
              </button>
            )}
            <button
              type="submit"
              disabled={!sessionExists || submitting || parsedLines.valid.length === 0 || parsedLines.invalidCount > 0}
              className="inline-flex items-center justify-center gap-1.5 px-4 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 text-slate-950 font-semibold text-xs disabled:opacity-40 cursor-pointer"
            >
              {submitting ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Download className="w-3.5 h-3.5" />}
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
