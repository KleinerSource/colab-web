import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeft,
  ChevronRight,
  ClipboardCopy,
  ClipboardPaste,
  Cloud,
  Copy,
  Download,
  FileArchive,
  FileText,
  Film,
  Folder,
  FolderOpen,
  FolderPlus,
  HardDrive,
  Loader2,
  MoreHorizontal,
  Pencil,
  RefreshCw,
  Scissors,
  Search,
  Settings,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { ManagedTask, RcloneEntry, RcloneListResult, RcloneQuota, SharedFileClipboard } from '../types';
import {
  buildFileJasnaTaskIndex,
  formatFileJasnaTaskTooltip,
  lookupFileJasnaTask,
  type FileJasnaTaskMatch,
} from '../utils/fileTaskMatch';
import { formatBytesCompact, formatBytesHuman } from '../utils/storage';
import { RcloneRemoteManagerModal } from './RcloneRemoteManagerModal';
import { useToast } from './Toast';
import { useConfirm } from './ui/ConfirmDialog';
import { FloatingMenu } from './ui/FloatingMenu';
import { INPUT_SM_CLASS } from './ui/FormControls';
import { Modal } from './ui/Modal';

export { formatBytesCompact, formatBytesHuman };

function splitRcloneBreadcrumbs(fullPath: string): { remote: string; segments: { label: string; path: string }[] } {
  const trimmed = fullPath.trim();
  const idx = trimmed.indexOf(':');
  if (idx <= 0) {
    return { remote: 'gdrive:', segments: [] };
  }
  const remote = trimmed.slice(0, idx + 1);
  const sub = trimmed.slice(idx + 1).replace(/^\/+|\/+$/g, '');
  if (!sub) {
    return { remote, segments: [] };
  }
  const parts = sub.split('/').filter(Boolean);
  const segments: { label: string; path: string }[] = [];
  for (let i = 0; i < parts.length; i++) {
    segments.push({
      label: parts[i],
      path: `${remote}${parts.slice(0, i + 1).join('/')}`,
    });
  }
  return { remote, segments };
}

function joinRclonePath(dir: string, name: string): string {
  const cleanDir = dir.trim().replace(/\/+$/, '');
  const cleanName = name.trim().replace(/^\/+|\/+$/g, '');
  if (!cleanDir) return cleanName;
  if (!cleanName) return cleanDir;
  return cleanDir.endsWith(':') ? `${cleanDir}${cleanName}` : `${cleanDir}/${cleanName}`;
}

function formatModTime(raw?: string): string {
  if (!raw) return '—';
  const ts = Date.parse(raw);
  if (Number.isNaN(ts)) return raw;
  const d = new Date(ts);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function isRcloneVideo(entry: RcloneEntry): boolean {
  if (entry.is_dir) return false;
  const lowerName = entry.name.toLowerCase();
  return (
    /\.(mp4|mkv|mov|avi|webm|ts|flv|m4v|wmv)$/i.test(lowerName) ||
    (entry.mime_type || '').startsWith('video/')
  );
}

type RcloneModalAction =
  | { type: 'mkdir'; name: string }
  | { type: 'rename'; entry: RcloneEntry; draft: string };

export interface RcloneFilesPanelProps {
  session: string;
  sessionExists: boolean;
  visible?: boolean;
  initialPath?: string;
  splitMode?: boolean;
  modalZIndexClass?: string;
  externalRefreshToken?: number;
  localTargetDir?: string;
  onCwdChange?: (path: string, remote: string, remotes: string[], defaultPath?: string) => void;
  onConfigChanged?: (configured: boolean, remotes: string[]) => void;
  onQuotaUpdated?: (quota: RcloneQuota) => void;
  onNavigateJasna?: () => void;
  onRequestTransferToLocal?: (
    items: { path: string; name: string; is_dir: boolean }[],
    mode: 'quick_copy' | 'dialog'
  ) => void;
  sharedClipboard?: SharedFileClipboard | null;
  onSetSharedClipboard?: (clip: SharedFileClipboard | null) => void;
  onPasteFromLocal?: (destRcloneDir: string) => void;
  onPasteFromRclone?: (destRcloneDir: string) => void;
  onDropFromLocal?: (items: { path: string; name: string; is_dir: boolean }[], destRcloneDir: string) => void;
  onCreateJasnaTask?: (paths: string[]) => void;
  managedTasks?: ManagedTask[];
}

export const RcloneFilesPanel: React.FC<RcloneFilesPanelProps> = ({
  session,
  sessionExists,
  visible = true,
  initialPath,
  splitMode = false,
  modalZIndexClass = 'z-50',
  externalRefreshToken = 0,
  localTargetDir,
  onCwdChange,
  onConfigChanged,
  onQuotaUpdated,
  onNavigateJasna,
  onRequestTransferToLocal,
  sharedClipboard,
  onSetSharedClipboard,
  onPasteFromLocal,
  onPasteFromRclone,
  onDropFromLocal,
  onCreateJasnaTask,
  managedTasks,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();
  const taskIndex = useMemo(() => buildFileJasnaTaskIndex(managedTasks), [managedTasks]);

  const renderTaskStatusBadge = (match: FileJasnaTaskMatch | null) => {
    if (!match) return null;
    if (match.status === 'running') {
      const pct =
        !splitMode && match.progress !== undefined && match.progress > 0 && match.progress < 100
          ? ` ${Math.round(match.progress)}%`
          : '';
      return (
        <span
          title={formatFileJasnaTaskTooltip(match)}
          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10px] font-medium shrink-0 bg-sky-500/15 text-sky-600 dark:text-sky-300 border border-sky-500/30"
        >
          <span className="w-1.5 h-1.5 rounded-full bg-sky-500 animate-pulse" />
          修复中{pct}
        </span>
      );
    }
    if (match.status === 'queued') {
      return (
        <span
          title={formatFileJasnaTaskTooltip(match)}
          className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10px] font-medium shrink-0 bg-amber-500/15 text-amber-600 dark:text-amber-300 border border-amber-500/30"
        >
          队列中
        </span>
      );
    }
    return (
      <span
        title={formatFileJasnaTaskTooltip(match)}
        className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10px] font-medium shrink-0 bg-emerald-500/15 text-emerald-600 dark:text-emerald-300 border border-emerald-500/30"
      >
        已完成
      </span>
    );
  };

  const [currentPath, setCurrentPath] = useState(initialPath || '');
  const [result, setResult] = useState<RcloneListResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [busyOp, setBusyOp] = useState(false);
  const [refreshingQuota, setRefreshingQuota] = useState(false);
  const [deletingPath, setDeletingPath] = useState('');
  const [errorMsg, setErrorMsg] = useState('');
  const [searchQuery, setSearchQuery] = useState('');
  const [sortBy, setSortBy] = useState<'name' | 'size' | 'time'>('time');
  const [sortAsc, setSortAsc] = useState(false);

  const [selectedPaths, setSelectedPaths] = useState<string[]>([]);
  const [rowMenu, setRowMenu] = useState<{ entry: RcloneEntry; anchorEl: HTMLButtonElement } | null>(null);
  const [modal, setModal] = useState<RcloneModalAction | null>(null);
  const [draggingFromLocal, setDraggingFromLocal] = useState(false);
  const [remoteManagerOpen, setRemoteManagerOpen] = useState(false);
  const [remoteManagerInitialTab, setRemoteManagerInitialTab] = useState<'list' | 'add' | 'raw'>('list');

  const onCwdChangeRef = useRef(onCwdChange);
  onCwdChangeRef.current = onCwdChange;
  const onConfigChangedRef = useRef(onConfigChanged);
  onConfigChangedRef.current = onConfigChanged;
  const onQuotaUpdatedRef = useRef(onQuotaUpdated);
  onQuotaUpdatedRef.current = onQuotaUpdated;
  const lastRefreshTokenRef = useRef(externalRefreshToken);
  const currentPathRef = useRef(currentPath);
  currentPathRef.current = currentPath;

  const loadDirectory = useCallback(
    async (targetPath: string, forceAbout = false) => {
      if (!session || !sessionExists) return;
      setLoading(true);
      setErrorMsg('');
      setSelectedPaths([]);
      setRowMenu(null);
      try {
        const res = await api.jasnaRcloneFiles(session, targetPath, {
          includeAbout: true,
          forceAbout,
        });
        setResult(res);
        setCurrentPath(res.path);
        onCwdChangeRef.current?.(res.path, res.remote, res.remotes || [], res.default_path);
        if (res.quota && res.quota.has_quota) {
          onQuotaUpdatedRef.current?.(res.quota);
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setErrorMsg(msg);
      } finally {
        setLoading(false);
      }
    },
    [session, sessionExists]
  );

  useEffect(() => {
    setResult(null);
    setCurrentPath(initialPath || '');
    setErrorMsg('');
    setSearchQuery('');
    setSelectedPaths([]);
    setRowMenu(null);
  }, [session, initialPath]);

  useEffect(() => {
    if (!visible || !session || !sessionExists) return;
    void loadDirectory(initialPath || '', false);
  }, [visible, session, sessionExists, initialPath, loadDirectory]);

  useEffect(() => {
    if (externalRefreshToken !== lastRefreshTokenRef.current) {
      lastRefreshTokenRef.current = externalRefreshToken;
      if (visible && session && sessionExists) {
        void loadDirectory(currentPathRef.current || initialPath || '', true);
      }
    }
  }, [externalRefreshToken, visible, session, sessionExists, initialPath, loadDirectory]);

  const breadcrumbs = useMemo(() => splitRcloneBreadcrumbs(result?.path || currentPath), [result?.path, currentPath]);
  const activeDirPath = result?.path || currentPath || breadcrumbs.remote;

  const parentPath = useMemo(() => {
    if (breadcrumbs.segments.length === 0) return '';
    if (breadcrumbs.segments.length === 1) return breadcrumbs.remote;
    return breadcrumbs.segments[breadcrumbs.segments.length - 2].path;
  }, [breadcrumbs]);

  const filteredEntries = useMemo(() => {
    const raw = result?.entries || [];
    const q = searchQuery.trim().toLowerCase();
    const list = q ? raw.filter((it) => it.name.toLowerCase().includes(q)) : [...raw];
    list.sort((a, b) => {
      if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1;
      let cmp = 0;
      if (sortBy === 'size') {
        cmp = (a.size || 0) - (b.size || 0);
      } else if (sortBy === 'time') {
        cmp = (a.mod_time || '').localeCompare(b.mod_time || '');
      } else {
        cmp = a.name.toLowerCase().localeCompare(b.name.toLowerCase());
      }
      return sortAsc ? cmp : -cmp;
    });
    return list;
  }, [result?.entries, searchQuery, sortBy, sortAsc]);

  const selectedEntries = useMemo(
    () => (result?.entries || []).filter((e) => selectedPaths.includes(e.path)),
    [result?.entries, selectedPaths]
  );

  const selectedTransferItems = useMemo(
    () => selectedEntries.map((e) => ({ path: e.path, name: e.name, is_dir: e.is_dir })),
    [selectedEntries]
  );

  const selectedVideoPaths = useMemo(() => {
    if (selectedPaths.length === 0) return [];
    const selectedSet = new Set(selectedPaths);
    const ordered: string[] = [];
    const seen = new Set<string>();
    for (const e of filteredEntries) {
      if (isRcloneVideo(e) && selectedSet.has(e.path) && !seen.has(e.path)) {
        seen.add(e.path);
        ordered.push(e.path);
      }
    }
    for (const e of result?.entries || []) {
      if (isRcloneVideo(e) && selectedSet.has(e.path) && !seen.has(e.path)) {
        seen.add(e.path);
        ordered.push(e.path);
      }
    }
    return ordered;
  }, [filteredEntries, result?.entries, selectedPaths]);

  const allVisibleSelected =
    filteredEntries.length > 0 && filteredEntries.every((e) => selectedPaths.includes(e.path));

  const toggleSelectAll = () => {
    if (allVisibleSelected) {
      setSelectedPaths([]);
    } else {
      setSelectedPaths(filteredEntries.map((e) => e.path));
    }
  };

  const toggleRowSelect = (p: string) => {
    setSelectedPaths((prev) => (prev.includes(p) ? prev.filter((x) => x !== p) : [...prev, p]));
  };

  const handleRefreshQuota = async () => {
    if (!session || !sessionExists) return;
    const remote = result?.remote || breadcrumbs.remote;
    setRefreshingQuota(true);
    try {
      const q = await api.jasnaRcloneAbout(session, remote, true);
      setResult((prev) => (prev ? { ...prev, quota: q } : prev));
      if (q.has_quota) {
        onQuotaUpdatedRef.current?.(q);
      }
      pushToast({ type: 'success', title: `${q.remote} 空间信息已刷新` });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '刷新云盘空间失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setRefreshingQuota(false);
    }
  };

  const copyTextToClipboard = async (text: string): Promise<boolean> => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        return true;
      }
    } catch {
      // Fallback below for non-HTTPS origins.
    }
    try {
      const textarea = document.createElement('textarea');
      textarea.value = text;
      textarea.setAttribute('readonly', 'true');
      textarea.style.position = 'fixed';
      textarea.style.opacity = '0';
      document.body.appendChild(textarea);
      textarea.select();
      const copied = document.execCommand('copy');
      document.body.removeChild(textarea);
      return copied;
    } catch {
      return false;
    }
  };

  const handleCopyPath = async (entryPath: string) => {
    const ok = await copyTextToClipboard(entryPath);
    if (ok) {
      pushToast({ type: 'success', title: '已复制 rclone 路径', detail: entryPath });
    } else {
      pushToast({ type: 'info', title: '路径如下（请手动复制）', detail: entryPath });
    }
  };

  const handleCopySelectedPaths = async () => {
    if (selectedPaths.length === 0) return;
    const selectedSet = new Set(selectedPaths);
    const orderedPaths = filteredEntries.filter((e) => selectedSet.has(e.path)).map((e) => e.path);
    const seen = new Set(orderedPaths);
    for (const p of selectedPaths) {
      if (!seen.has(p)) {
        seen.add(p);
        orderedPaths.push(p);
      }
    }
    if (orderedPaths.length === 0) return;
    const ok = await copyTextToClipboard(orderedPaths.join('\n'));
    if (ok) {
      if (orderedPaths.length === 1) {
        pushToast({ type: 'success', title: '已复制 rclone 路径', detail: orderedPaths[0] });
      } else {
        pushToast({
          type: 'success',
          title: `已复制 ${orderedPaths.length} 条 rclone 路径`,
          detail: `${orderedPaths[0]} 等 ${orderedPaths.length} 项（换行分隔）`,
        });
      }
    } else {
      pushToast({ type: 'error', title: '复制失败' });
    }
  };

  const handleDeleteEntry = async (entry: RcloneEntry) => {
    const confirmed = await confirm({
      title: entry.is_dir ? '确认删除云盘文件夹？' : '确认删除云盘文件？',
      description: `将永久删除 ${entry.path}${entry.is_dir ? ' 及其内部所有文件' : ''}（删除后无法恢复）。`,
      confirmLabel: '确认删除',
      tone: 'danger',
    });
    if (!confirmed) return;

    setDeletingPath(entry.path);
    try {
      await api.jasnaRcloneDelete(session, entry.path, entry.is_dir);
      pushToast({ type: 'success', title: '已删除远端条目', detail: entry.name });
      await loadDirectory(activeDirPath, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '删除失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeletingPath('');
    }
  };

  const handleBatchDelete = async () => {
    if (selectedEntries.length === 0) return;
    if (selectedEntries.length === 1) {
      await handleDeleteEntry(selectedEntries[0]);
      return;
    }
    const confirmed = await confirm({
      title: `确认批量删除 ${selectedEntries.length} 项云盘条目？`,
      description: `将永久删除选中的 ${selectedEntries.length} 个云盘文件/目录（包含子目录内所有文件），删除后无法恢复。`,
      confirmLabel: '确认删除',
      tone: 'danger',
    });
    if (!confirmed) return;

    setBusyOp(true);
    try {
      await api.jasnaRcloneBatchDelete(
        session,
        selectedEntries.map((e) => ({ path: e.path, is_dir: e.is_dir }))
      );
      pushToast({ type: 'success', title: `已删除 ${selectedEntries.length} 项云盘条目` });
      await loadDirectory(activeDirPath, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '批量删除失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyOp(false);
    }
  };

  const handleCreateCurrentDir = async () => {
    if (!activeDirPath || activeDirPath === breadcrumbs.remote) return;
    setBusyOp(true);
    try {
      const res = await api.jasnaRcloneMkdir(session, activeDirPath);
      pushToast({ type: 'success', title: '已创建云盘目录', detail: res.path });
      await loadDirectory(res.path, false);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '创建云盘目录失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyOp(false);
    }
  };

  const submitModal = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!modal || !session || !sessionExists) return;
    setBusyOp(true);
    try {
      if (modal.type === 'mkdir') {
        const name = modal.name.trim().replace(/^\/+|\/+$/g, '');
        if (!name) return;
        const target = joinRclonePath(activeDirPath, name);
        const res = await api.jasnaRcloneMkdir(session, target);
        pushToast({ type: 'success', title: '已创建云盘目录', detail: res.path });
      } else if (modal.type === 'rename') {
        const draft = modal.draft.trim();
        if (!draft) return;
        const res = await api.jasnaRcloneRename(session, {
          source: modal.entry.path,
          new_name: draft,
        });
        pushToast({ type: 'success', title: `已重命名为 ${draft}`, detail: res.dest });
      }
      setModal(null);
      await loadDirectory(activeDirPath, false);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '操作失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyOp(false);
    }
  };

  const setRcloneClipboard = (op: 'copy' | 'cut', items: RcloneEntry[]) => {
    onSetSharedClipboard?.({
      source: 'rclone',
      op,
      sourceDir: activeDirPath,
      items: items.map((e) => ({ path: e.path, name: e.name, is_dir: e.is_dir })),
    });
    pushToast({
      type: 'info',
      title: `已${op === 'cut' ? '剪切' : '复制'} ${items.length} 项云盘条目`,
      detail: '可在本地或云盘目标目录点击「粘贴到此处」',
    });
  };

  const quota = result?.quota;
  const activeRemoteDetail = useMemo(
    () => (result?.remote_details || []).find((d) => d.name === breadcrumbs.remote),
    [result?.remote_details, breadcrumbs.remote]
  );
  const quotaPct = useMemo(() => {
    if (!quota || !quota.has_quota || quota.total_bytes <= 0) return 0;
    return Math.min(100, Math.max(0, Math.round((quota.used_bytes / quota.total_bytes) * 100)));
  }, [quota]);

  return (
    <>
      <div
        onDragOver={(e) => {
          if (!session || !sessionExists) return;
          if (e.dataTransfer.types.includes('application/x-jasna-transfer') && onDropFromLocal) {
            e.preventDefault();
            e.dataTransfer.dropEffect = 'copy';
            setDraggingFromLocal(true);
          }
        }}
        onDragLeave={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
            setDraggingFromLocal(false);
          }
        }}
        onDrop={(e) => {
          setDraggingFromLocal(false);
          if (!session || !sessionExists || !onDropFromLocal) return;
          const raw = e.dataTransfer.getData('application/x-jasna-transfer');
          if (!raw) return;
          try {
            const parsed = JSON.parse(raw) as {
              source?: string;
              items?: { path: string; name: string; is_dir: boolean }[];
            };
            if (parsed.source === 'local' && Array.isArray(parsed.items) && parsed.items.length > 0) {
              e.preventDefault();
              onDropFromLocal(parsed.items, activeDirPath);
            }
          } catch {
            // ignore
          }
        }}
        className={`rounded-2xl border bg-white dark:bg-slate-900/70 flex flex-col min-h-0 transition-colors ${
          splitMode ? 'p-3.5 space-y-2.5 h-full' : 'p-4 space-y-3'
        } ${
          draggingFromLocal
            ? 'border-emerald-500 ring-2 ring-emerald-500/25 bg-emerald-500/5'
            : 'border-slate-200 dark:border-slate-800'
        }`}
      >
        {/* Header */}
        <div className="flex flex-wrap items-center justify-between gap-2 pb-2 border-b border-slate-200/80 dark:border-slate-800/80 shrink-0">
          <div className="flex items-center gap-2 text-xs font-semibold">
            <Cloud className="w-4 h-4 text-emerald-500" />
            <span>rclone 云盘目录</span>
            <span className="font-mono text-[11px] px-1.5 py-0.5 rounded bg-emerald-500/10 text-emerald-600 dark:text-emerald-400">
              {breadcrumbs.remote}
            </span>
            {activeRemoteDetail?.label && activeRemoteDetail.label !== 'rclone 云盘' && (
              <span className="px-1.5 py-0.5 rounded bg-sky-500/10 text-sky-600 dark:text-sky-300 text-[10px] font-medium">
                {activeRemoteDetail.label}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            {localTargetDir && (
              <span
                className="hidden xl:inline text-[11px] text-slate-400 font-mono truncate max-w-[180px]"
                title={`对侧本地目录: ${localTargetDir}`}
              >
                对侧本地: {localTargetDir}
              </span>
            )}
            <button
              type="button"
              disabled={!sessionExists}
              onClick={() => {
                setRemoteManagerInitialTab('list');
                setRemoteManagerOpen(true);
              }}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-emerald-500/35 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 hover:bg-emerald-500/20 text-[11px] font-medium cursor-pointer disabled:opacity-40"
            >
              <Cloud className="w-3 h-3" />
              <span>管理云盘</span>
            </button>
            {onNavigateJasna && (
              <button
                type="button"
                onClick={onNavigateJasna}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] font-medium cursor-pointer"
              >
                <Settings className="w-3 h-3" />
                <span>目标路径</span>
              </button>
            )}
          </div>
        </div>

        {/* Compact Quota Bar */}
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-2 space-y-1.5 shrink-0">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              <HardDrive className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
              {result?.remotes && result.remotes.length > 1 ? (
                <select
                  value={breadcrumbs.remote}
                  onChange={(e) => void loadDirectory(e.target.value, true)}
                  className="rounded-md border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-1.5 py-0.5 text-[11px] font-mono"
                >
                  {result.remotes.map((r) => (
                    <option key={r} value={r}>
                      {r}
                    </option>
                  ))}
                </select>
              ) : (
                <span className="font-mono px-1.5 py-0.5 rounded bg-slate-200/70 dark:bg-slate-800 text-[11px]">
                  {quota?.remote || breadcrumbs.remote}
                </span>
              )}

              {quota?.has_quota ? (
                <div className="flex flex-wrap items-center gap-2 font-mono text-[11px]">
                  <span className="text-emerald-600 dark:text-emerald-400 font-semibold">
                    剩余 {formatBytesHuman(quota.free_bytes)}
                  </span>
                  <span className="text-slate-500 dark:text-slate-400">
                    已用 {formatBytesHuman(quota.used_bytes)}
                    {quota.total_bytes > 0 ? ` / ${formatBytesHuman(quota.total_bytes)}` : ''}
                  </span>
                  {quota.total_bytes > 0 && <span className="text-slate-400">({quotaPct}%)</span>}
                </div>
              ) : (
                <span className="text-[11px] text-slate-500 dark:text-slate-400 truncate max-w-[260px]">
                  {quota?.error ? quota.error : loading ? '读取容量中...' : '未返回固定总容量'}
                </span>
              )}
            </div>

            <button
              type="button"
              disabled={loading || refreshingQuota}
              onClick={() => void handleRefreshQuota()}
              className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] font-medium cursor-pointer disabled:opacity-50"
            >
              <RefreshCw className={`w-3 h-3 ${refreshingQuota ? 'animate-spin' : ''}`} />
              <span>刷新空间</span>
            </button>
          </div>

          {quota?.has_quota && quota.total_bytes > 0 && (
            <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
              <div
                className={`h-full rounded-full transition-all ${
                  quotaPct >= 90 ? 'bg-rose-500' : quotaPct >= 75 ? 'bg-amber-500' : 'bg-emerald-500'
                }`}
                style={{ width: `${quotaPct}%` }}
              />
            </div>
          )}
        </div>

        {/* Toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-1.5 shrink-0">
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              disabled={loading || busyOp || !sessionExists}
              onClick={() => setModal({ type: 'mkdir', name: '' })}
              title="新建云盘文件夹"
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs font-semibold bg-emerald-500 hover:bg-emerald-400 text-slate-950 cursor-pointer disabled:opacity-40"
            >
              <FolderPlus className="w-3.5 h-3.5" />
              <span>新建目录</span>
            </button>
            <button
              type="button"
              disabled={!parentPath || loading}
              onClick={() => parentPath && void loadDirectory(parentPath)}
              title="返回上级目录"
              className="inline-flex items-center gap-1 px-2 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer disabled:opacity-40"
            >
              <ArrowLeft className="w-3.5 h-3.5" />
              <span>上级</span>
            </button>
            <button
              type="button"
              disabled={loading}
              onClick={() => void loadDirectory(breadcrumbs.remote)}
              className="px-2 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer disabled:opacity-50"
            >
              根目录
            </button>
            {result?.default_path && result.default_path !== breadcrumbs.remote && (
              <button
                type="button"
                disabled={loading || result.default_path === currentPath}
                onClick={() => result.default_path && void loadDirectory(result.default_path)}
                className="px-2 py-1.5 rounded-lg border border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 hover:bg-emerald-500/20 text-xs font-medium cursor-pointer disabled:opacity-40"
              >
                默认输出
              </button>
            )}
          </div>

          <div className="flex items-center gap-1.5">
            <div className="relative">
              <Search className="w-3 h-3 text-slate-400 absolute left-2 top-2" />
              <input
                type="text"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder="过滤..."
                className={`${splitMode ? 'w-24' : 'w-32'} pl-6 pr-6 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs`}
              />
              {searchQuery && (
                <button
                  type="button"
                  onClick={() => setSearchQuery('')}
                  className="absolute right-1.5 top-1/2 -translate-y-1/2 text-slate-400 hover:text-slate-600 cursor-pointer"
                >
                  <X className="w-3 h-3" />
                </button>
              )}
            </div>
            <select
              value={`${sortBy}:${sortAsc ? 'asc' : 'desc'}`}
              onChange={(e) => {
                const [sb, dir] = e.target.value.split(':') as ['name' | 'size' | 'time', 'asc' | 'desc'];
                setSortBy(sb);
                setSortAsc(dir === 'asc');
              }}
              title="排序方式"
              className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-1.5 py-1 text-[11px]"
            >
              <option value="time:desc">时间 ↓</option>
              <option value="name:asc">名称 ↑</option>
              <option value="name:desc">名称 ↓</option>
              <option value="size:desc">大小 ↓</option>
            </select>
            <button
              type="button"
              disabled={loading || busyOp}
              onClick={() => void loadDirectory(activeDirPath, false)}
              title="刷新目录"
              className="p-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-50 cursor-pointer"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading || busyOp ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>

        {/* Breadcrumbs */}
        <div className="flex flex-wrap items-center gap-1 rounded-lg bg-slate-100/80 dark:bg-slate-900/70 px-2.5 py-1.5 text-xs font-mono shrink-0">
          <button
            type="button"
            onClick={() => void loadDirectory(breadcrumbs.remote)}
            className="text-emerald-600 dark:text-emerald-400 hover:underline cursor-pointer font-semibold"
          >
            {breadcrumbs.remote}
          </button>
          {breadcrumbs.segments.map((seg, idx) => (
            <React.Fragment key={seg.path}>
              <ChevronRight className="w-3 h-3 text-slate-400 shrink-0" />
              <button
                type="button"
                onClick={() => void loadDirectory(seg.path)}
                className={`hover:underline cursor-pointer truncate max-w-[130px] ${
                  idx === breadcrumbs.segments.length - 1
                    ? 'text-slate-900 dark:text-slate-100 font-semibold'
                    : 'text-emerald-600 dark:text-emerald-400'
                }`}
              >
                {seg.label}
              </button>
            </React.Fragment>
          ))}
          <button
            type="button"
            onClick={() => void handleCopyPath(activeDirPath)}
            title="复制当前 rclone 目录路径"
            className="ml-auto inline-flex items-center gap-1 px-1.5 py-0.5 rounded hover:bg-slate-200 dark:hover:bg-slate-800 text-slate-500 text-[11px] font-sans cursor-pointer"
          >
            <Copy className="w-3 h-3" />
            <span>复制路径</span>
          </button>
        </div>

        {draggingFromLocal && (
          <div className="rounded-xl border border-dashed border-emerald-500 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-600 dark:text-emerald-300 font-medium text-center shrink-0">
            释放以从本地复制到云盘目录 <span className="font-mono">{activeDirPath}</span>
          </div>
        )}

        {/* Cross-pane / Same-pane Clipboard Banner */}
        {sharedClipboard && (
          <div
            className={`rounded-xl border px-3 py-1.5 flex flex-wrap items-center justify-between gap-2 text-xs shrink-0 ${
              sharedClipboard.source === 'local'
                ? 'border-emerald-500/35 bg-emerald-500/10'
                : 'border-violet-500/35 bg-violet-500/10'
            }`}
          >
            <span
              className={
                sharedClipboard.source === 'local'
                  ? 'text-emerald-700 dark:text-emerald-300'
                  : 'text-violet-700 dark:text-violet-300'
              }
            >
              已从{sharedClipboard.source === 'local' ? '本地' : '云盘'}
              {sharedClipboard.op === 'cut' ? '剪切' : '复制'} {sharedClipboard.items.length} 项 → 可粘贴到此云盘目录
            </span>
            <div className="flex items-center gap-1.5">
              {sharedClipboard.source === 'local' && onPasteFromLocal && (
                <button
                  type="button"
                  onClick={() => onPasteFromLocal(activeDirPath)}
                  disabled={busyOp}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer"
                >
                  <ClipboardPaste className="w-3.5 h-3.5" /> 粘贴到此处
                </button>
              )}
              {sharedClipboard.source === 'rclone' && onPasteFromRclone && (
                <button
                  type="button"
                  onClick={() => onPasteFromRclone(activeDirPath)}
                  disabled={busyOp}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-violet-500 hover:bg-violet-400 text-white font-semibold cursor-pointer"
                >
                  <ClipboardPaste className="w-3.5 h-3.5" /> 粘贴到此处
                </button>
              )}
              <button
                type="button"
                onClick={() => onSetSharedClipboard?.(null)}
                className="px-2 py-1 rounded-lg text-slate-400 hover:text-slate-200 cursor-pointer"
              >
                取消
              </button>
            </div>
          </div>
        )}

        {/* Batch Selection Toolbar */}
        {selectedPaths.length > 0 && (
          <div className="rounded-xl border border-emerald-500/35 bg-emerald-500/10 px-3 py-1.5 flex flex-wrap items-center justify-between gap-2 text-xs shrink-0">
            <span className="text-emerald-700 dark:text-emerald-300 font-medium">已选 {selectedPaths.length} 项</span>
            <div className="flex flex-wrap items-center gap-1.5">
              {onCreateJasnaTask && selectedVideoPaths.length > 0 && (
                <button
                  type="button"
                  onClick={() => onCreateJasnaTask(selectedVideoPaths)}
                  title="使用已选云盘视频创建 Jasna 修复任务"
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer"
                >
                  <Film className="w-3 h-3" /> 创建任务 ({selectedVideoPaths.length})
                </button>
              )}
              {onRequestTransferToLocal && (
                <>
                  <button
                    type="button"
                    onClick={() =>
                      onRequestTransferToLocal(
                        selectedTransferItems,
                        localTargetDir ? 'quick_copy' : 'dialog'
                      )
                    }
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-sky-500 hover:bg-sky-400 text-slate-950 font-semibold cursor-pointer"
                  >
                    <Download className="w-3 h-3" /> 复制到本地
                  </button>
                  <button
                    type="button"
                    onClick={() => onRequestTransferToLocal(selectedTransferItems, 'dialog')}
                    className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-sky-500/15 text-sky-700 dark:text-sky-300 border border-sky-500/30 hover:bg-sky-500/25 cursor-pointer"
                  >
                    传本地选项...
                  </button>
                </>
              )}
              <button
                type="button"
                onClick={() => void handleCopySelectedPaths()}
                title="复制已选 rclone 路径（多选换行分隔）"
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30 hover:bg-emerald-500/25 cursor-pointer"
              >
                <ClipboardCopy className="w-3 h-3" /> 复制路径
              </button>
              <button
                type="button"
                onClick={() => setRcloneClipboard('copy', selectedEntries)}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
              >
                <Copy className="w-3 h-3" /> 复制
              </button>
              <button
                type="button"
                onClick={() => setRcloneClipboard('cut', selectedEntries)}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
              >
                <Scissors className="w-3 h-3" /> 剪切
              </button>
              <button
                type="button"
                disabled={busyOp}
                onClick={() => void handleBatchDelete()}
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-rose-500/20 text-rose-500 dark:text-rose-300 hover:bg-rose-500/30 cursor-pointer disabled:opacity-50"
              >
                <Trash2 className="w-3 h-3" /> 删除
              </button>
              <button
                type="button"
                onClick={() => setSelectedPaths([])}
                className="px-2 py-1 rounded-lg text-slate-400 hover:text-slate-200 cursor-pointer"
              >
                取消选择
              </button>
            </div>
          </div>
        )}

        {/* Select All Bar */}
        {!errorMsg && (!result || result.exists) && filteredEntries.length > 0 && (
          <div className="flex items-center justify-between px-1.5 text-[11px] text-slate-500 shrink-0">
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={allVisibleSelected}
                onChange={toggleSelectAll}
                className="accent-emerald-500"
              />
              <span>全选 ({filteredEntries.length} 项)</span>
            </label>
            <span>大小 / 修改时间 / 操作</span>
          </div>
        )}

        {/* File listing */}
        <div
          className={`rounded-xl border border-slate-200 dark:border-slate-800 overflow-hidden bg-white dark:bg-slate-950/40 flex-1 min-h-[260px] ${
            splitMode ? 'max-h-[56vh]' : 'max-h-[60vh]'
          } overflow-y-auto`}
        >
          {loading && !result ? (
            <div className="flex items-center justify-center gap-2 py-16 text-xs text-slate-500">
              <Loader2 className="w-4 h-4 animate-spin text-emerald-500" />
              <span>正在加载云盘目录（首次缺省时会自动部署 rclone）...</span>
            </div>
          ) : errorMsg ? (
            <div className="p-6 text-center space-y-3">
              <div className="text-xs text-rose-500 whitespace-pre-wrap break-all">{errorMsg}</div>
              <div className="flex flex-wrap items-center justify-center gap-2">
                <button
                  type="button"
                  onClick={() => {
                    setRemoteManagerInitialTab('add');
                    setRemoteManagerOpen(true);
                  }}
                  className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer"
                >
                  添加 / 管理云盘
                </button>
                <button
                  type="button"
                  onClick={() => void loadDirectory(currentPath || breadcrumbs.remote, true)}
                  className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer"
                >
                  重新加载
                </button>
                {onNavigateJasna && (
                  <button
                    type="button"
                    onClick={onNavigateJasna}
                    className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer"
                  >
                    前往 Jasna 工作室
                  </button>
                )}
              </div>
            </div>
          ) : result && !result.exists ? (
            <div className="p-8 text-center space-y-3">
              <FolderOpen className="w-8 h-8 text-slate-400 mx-auto" />
              <div className="text-xs font-semibold text-slate-700 dark:text-slate-200">
                目录 <span className="font-mono">{result.path}</span> 尚未创建
              </div>
              <p className="text-[11px] text-slate-500">
                可直接创建此目录以便将本地文件复制到此处，或先返回远端根目录查看已有文件。
              </p>
              <div className="flex flex-wrap items-center justify-center gap-2">
                {result.path !== breadcrumbs.remote && (
                  <button
                    type="button"
                    disabled={busyOp}
                    onClick={() => void handleCreateCurrentDir()}
                    className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer disabled:opacity-50"
                  >
                    立即创建此目录
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => void loadDirectory(breadcrumbs.remote)}
                  className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer"
                >
                  前往 {breadcrumbs.remote} 根目录
                </button>
              </div>
            </div>
          ) : filteredEntries.length === 0 ? (
            <div className="py-16 text-center text-xs text-slate-500">
              {searchQuery ? '未找到匹配的文件或目录' : '当前目录为空（可从左侧本地目录直接拖拽复制到此）'}
            </div>
          ) : (
            <div className="divide-y divide-slate-200/70 dark:divide-slate-800/70">
              {filteredEntries.map((entry) => {
                const lowerName = entry.name.toLowerCase();
                const isVideo = isRcloneVideo(entry);
                const isArchive = /\.(zip|tar|gz|7z|rar)$/i.test(lowerName);
                const busyDelete = deletingPath === entry.path;
                const checked = selectedPaths.includes(entry.path);
                const menuOpen = rowMenu?.entry.path === entry.path;
                const taskMatch = lookupFileJasnaTask(taskIndex, entry, 'rclone');
                const isTaskLocked = taskMatch?.status === 'running' || taskMatch?.status === 'queued';

                return (
                  <div
                    key={entry.path}
                    draggable={Boolean(onRequestTransferToLocal)}
                    onDragStart={(e) => {
                      const dragItems =
                        checked && selectedTransferItems.length > 0
                          ? selectedTransferItems
                          : [{ path: entry.path, name: entry.name, is_dir: entry.is_dir }];
                      e.dataTransfer.setData(
                        'application/x-jasna-transfer',
                        JSON.stringify({ source: 'rclone', items: dragItems })
                      );
                      e.dataTransfer.effectAllowed = 'copy';
                    }}
                    className={`flex items-center gap-2 px-2.5 py-2 text-xs transition-colors ${
                      checked ? 'bg-emerald-500/10' : 'hover:bg-slate-50 dark:hover:bg-slate-900/60'
                    }`}
                  >
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => toggleRowSelect(entry.path)}
                      className="accent-emerald-500 shrink-0 cursor-pointer"
                    />
                    <button
                      type="button"
                      onClick={() => {
                        if (entry.is_dir) {
                          void loadDirectory(entry.path);
                        } else {
                          void handleCopyPath(entry.path);
                        }
                      }}
                      className="flex items-center gap-2 min-w-0 flex-1 text-left cursor-pointer"
                    >
                      {entry.is_dir ? (
                        <Folder className="w-4 h-4 text-amber-500 shrink-0" />
                      ) : isVideo ? (
                        <Film className="w-4 h-4 text-emerald-500 shrink-0" />
                      ) : isArchive ? (
                        <FileArchive className="w-4 h-4 text-sky-500 shrink-0" />
                      ) : (
                        <FileText className="w-4 h-4 text-slate-400 shrink-0" />
                      )}
                      <span
                        className={`truncate font-mono ${
                          entry.is_dir
                            ? 'font-semibold text-slate-800 dark:text-slate-100 hover:underline'
                            : 'text-slate-700 dark:text-slate-200'
                        }`}
                      >
                        {entry.name}
                      </span>
                      {renderTaskStatusBadge(taskMatch)}
                    </button>

                    <span className="w-16 text-right font-mono text-[11px] text-slate-500 shrink-0">
                      {entry.is_dir ? '目录' : formatBytesHuman(entry.size)}
                    </span>
                    {!splitMode && (
                      <span className="hidden md:block w-32 text-right font-mono text-[11px] text-slate-400 shrink-0">
                        {formatModTime(entry.mod_time)}
                      </span>
                    )}

                    <div className="flex items-center gap-0.5 shrink-0">
                      {onCreateJasnaTask && isVideo && (
                        <button
                          type="button"
                          disabled={isTaskLocked}
                          title={
                            taskMatch?.status === 'running'
                              ? '当前云盘视频正在修复中，无需重复创建'
                              : taskMatch?.status === 'queued'
                              ? '当前云盘视频已在等待队列中，无需重复创建'
                              : taskMatch?.status === 'completed'
                              ? '此云盘视频已完成修复，点击可重新创建 Jasna 任务'
                              : '使用此云盘视频创建 Jasna 任务'
                          }
                          onClick={() => onCreateJasnaTask([entry.path])}
                          className={`inline-flex items-center justify-center p-1 rounded-lg ${
                            isTaskLocked
                              ? 'text-slate-400 dark:text-slate-600 opacity-40 cursor-not-allowed'
                              : 'hover:bg-amber-500/15 text-amber-500 cursor-pointer'
                          }`}
                        >
                          <Film className="w-3.5 h-3.5" />
                        </button>
                      )}
                      {onRequestTransferToLocal && (
                        <button
                          type="button"
                          title={localTargetDir ? `复制到本地 (${localTargetDir})` : '复制到节点本地...'}
                          onClick={() =>
                            onRequestTransferToLocal(
                              [{ path: entry.path, name: entry.name, is_dir: entry.is_dir }],
                              localTargetDir ? 'quick_copy' : 'dialog'
                            )
                          }
                          className="p-1 rounded-lg hover:bg-sky-500/15 text-sky-500 cursor-pointer"
                        >
                          <Download className="w-3.5 h-3.5" />
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => void handleCopyPath(entry.path)}
                        title="复制 rclone 路径"
                        className="inline-flex items-center justify-center p-1 rounded-lg hover:bg-slate-200/70 dark:hover:bg-slate-800 text-slate-500 dark:text-slate-300 cursor-pointer"
                      >
                        <ClipboardCopy className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        disabled={busyDelete}
                        title={entry.is_dir ? '删除文件夹' : '删除文件'}
                        onClick={() => void handleDeleteEntry(entry)}
                        className="inline-flex p-1 rounded-lg hover:bg-rose-500/15 text-slate-500 hover:text-rose-500 cursor-pointer disabled:opacity-40"
                      >
                        {busyDelete ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Trash2 className="w-3.5 h-3.5" />}
                      </button>

                      <button
                        type="button"
                        aria-haspopup="menu"
                        aria-expanded={menuOpen}
                        onClick={(e) => {
                          e.stopPropagation();
                          const btn = e.currentTarget;
                          setRowMenu((prev) =>
                            prev?.entry.path === entry.path ? null : { entry, anchorEl: btn }
                          );
                        }}
                        title="更多操作"
                        className={`p-1 rounded-lg hover:bg-slate-200/70 dark:hover:bg-slate-800 cursor-pointer ${
                          menuOpen ? 'bg-slate-200/70 dark:bg-slate-800 text-slate-800 dark:text-slate-100' : 'text-slate-400'
                        }`}
                      >
                        <MoreHorizontal className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>

      <FloatingMenu
        open={rowMenu !== null}
        anchorEl={rowMenu?.anchorEl ?? null}
        onClose={() => setRowMenu(null)}
        widthClass="w-48"
        zIndexClass="z-[95]"
      >
        {rowMenu && (() => {
          const entry = rowMenu.entry;
          return (
            <>
              {onRequestTransferToLocal && localTargetDir && (
                <button
                  type="button"
                  onClick={() => {
                    setRowMenu(null);
                    onRequestTransferToLocal(
                      [{ path: entry.path, name: entry.name, is_dir: entry.is_dir }],
                      'dialog'
                    );
                  }}
                  className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                >
                  <Download className="w-3.5 h-3.5 text-sky-500 dark:text-sky-400" /> 选择目录传输到本地...
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  setModal({ type: 'rename', entry, draft: entry.name });
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <Pencil className="w-3.5 h-3.5 text-amber-500 dark:text-amber-400" /> 重命名
              </button>
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  setRcloneClipboard('copy', [entry]);
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <Copy className="w-3.5 h-3.5 text-emerald-500 dark:text-emerald-400" /> 复制
              </button>
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  setRcloneClipboard('cut', [entry]);
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <Scissors className="w-3.5 h-3.5 text-amber-500 dark:text-amber-300" /> 剪切
              </button>
            </>
          );
        })()}
      </FloatingMenu>

      {/* Mkdir / Rename Modal */}
      <Modal
        open={modal !== null}
        onClose={() => setModal(null)}
        busy={busyOp}
        maxWidth="lg"
        zIndexClass={modalZIndexClass}
        title={modal?.type === 'mkdir' ? '新建云盘文件夹' : `重命名云盘条目: ${modal?.entry.name || ''}`}
      >
        {modal && (
          <form onSubmit={submitModal} className="space-y-4">
            <div className="space-y-2 text-xs">
              <label className="block text-slate-500 dark:text-slate-400">
                {modal.type === 'mkdir' ? `目录名称（将在 ${activeDirPath} 下创建）` : '新名称'}
              </label>
              <input
                autoFocus
                required
                value={modal.type === 'mkdir' ? modal.name : modal.draft}
                onChange={(e) =>
                  setModal(
                    modal.type === 'mkdir'
                      ? { ...modal, name: e.target.value }
                      : { ...modal, draft: e.target.value }
                  )
                }
                placeholder={modal.type === 'mkdir' ? '例如 inputs' : '输入新文件名或目录名'}
                className={`${INPUT_SM_CLASS} font-mono`}
              />
            </div>

            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={() => setModal(null)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={busyOp}
                className="px-4 py-2 rounded-xl text-xs font-semibold bg-emerald-500 hover:bg-emerald-400 text-slate-950 cursor-pointer disabled:opacity-50"
              >
                {busyOp ? '执行中...' : '确定'}
              </button>
            </div>
          </form>
        )}
      </Modal>

      <RcloneRemoteManagerModal
        open={remoteManagerOpen}
        session={session}
        initialTab={remoteManagerInitialTab}
        onClose={() => setRemoteManagerOpen(false)}
        onSelectRemote={(remote) => {
          void loadDirectory(remote, true);
        }}
        onUpdated={(updatedCfg, focusRemote) => {
          const nextRemotes = updatedCfg.remotes || [];
          const configured = Boolean(updatedCfg.exists && nextRemotes.length > 0);
          onConfigChangedRef.current?.(configured, nextRemotes);
          if (!configured) {
            setResult(null);
            setCurrentPath('');
            setErrorMsg('');
            return;
          }
          const nextPath = focusRemote || nextRemotes[0] || activeDirPath;
          if (nextPath) {
            void loadDirectory(nextPath, true);
          }
        }}
      />
    </>
  );
};
