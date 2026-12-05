import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ArrowLeft,
  ChevronRight,
  Cloud,
  Copy,
  FileArchive,
  FileText,
  Film,
  Folder,
  FolderOpen,
  HardDrive,
  Loader2,
  RefreshCw,
  Search,
  Settings,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { RcloneEntry, RcloneListResult, RcloneQuota } from '../types';
import { useToast } from './Toast';
import { useConfirm } from './ui/ConfirmDialog';

export function formatBytesHuman(bytes: number, decimals = 1): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  if (safe === 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const idx = Math.min(units.length - 1, Math.floor(Math.log(safe) / Math.log(1024)));
  const val = safe / Math.pow(1024, idx);
  return `${val.toFixed(idx <= 1 ? 0 : decimals)} ${units[idx]}`;
}

export function formatBytesCompact(bytes: number): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  const tb = 1024 * 1024 * 1024 * 1024;
  const gb = 1024 * 1024 * 1024;
  const mb = 1024 * 1024;
  const kb = 1024;
  if (safe >= tb) return `${(safe / tb).toFixed(1)}T`;
  if (safe >= gb) {
    const val = safe / gb;
    return `${val >= 10 ? Math.round(val) : val.toFixed(1)}G`;
  }
  if (safe >= mb) return `${Math.round(safe / mb)}M`;
  if (safe >= kb) return `${Math.round(safe / kb)}K`;
  return `${Math.round(safe)}B`;
}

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

function formatModTime(raw?: string): string {
  if (!raw) return '—';
  const ts = Date.parse(raw);
  if (Number.isNaN(ts)) return raw;
  const d = new Date(ts);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export interface RcloneFilesPanelProps {
  session: string;
  sessionExists: boolean;
  visible?: boolean;
  initialPath?: string;
  onQuotaUpdated?: (quota: RcloneQuota) => void;
  onNavigateJasna?: () => void;
}

export const RcloneFilesPanel: React.FC<RcloneFilesPanelProps> = ({
  session,
  sessionExists,
  visible = true,
  initialPath,
  onQuotaUpdated,
  onNavigateJasna,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();

  const [currentPath, setCurrentPath] = useState(initialPath || '');
  const [result, setResult] = useState<RcloneListResult | null>(null);
  const [loading, setLoading] = useState(false);
  const [refreshingQuota, setRefreshingQuota] = useState(false);
  const [deletingPath, setDeletingPath] = useState('');
  const [errorMsg, setErrorMsg] = useState('');
  const [searchQuery, setSearchQuery] = useState('');

  const loadDirectory = useCallback(
    async (targetPath: string, forceAbout = false) => {
      if (!session || !sessionExists) return;
      setLoading(true);
      setErrorMsg('');
      try {
        const res = await api.jasnaRcloneFiles(session, targetPath, {
          includeAbout: true,
          forceAbout,
        });
        setResult(res);
        setCurrentPath(res.path);
        if (res.quota && res.quota.has_quota) {
          onQuotaUpdated?.(res.quota);
        }
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setErrorMsg(msg);
      } finally {
        setLoading(false);
      }
    },
    [session, sessionExists, onQuotaUpdated]
  );

  useEffect(() => {
    setResult(null);
    setCurrentPath(initialPath || '');
    setErrorMsg('');
    setSearchQuery('');
  }, [session, initialPath]);

  useEffect(() => {
    if (!visible || !session || !sessionExists) return;
    void loadDirectory(initialPath || '', false);
  }, [visible, session, sessionExists, initialPath, loadDirectory]);

  const handleRefreshQuota = async () => {
    if (!session || !sessionExists) return;
    const remote = result?.remote || splitRcloneBreadcrumbs(currentPath || initialPath || '').remote;
    setRefreshingQuota(true);
    try {
      const q = await api.jasnaRcloneAbout(session, remote, true);
      setResult((prev) => (prev ? { ...prev, quota: q } : prev));
      if (q.has_quota) {
        onQuotaUpdated?.(q);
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

  const handleCopyPath = async (entryPath: string) => {
    try {
      await navigator.clipboard.writeText(entryPath);
      pushToast({ type: 'success', title: '已复制 rclone 路径', detail: entryPath });
    } catch {
      pushToast({ type: 'info', title: '路径如下（请手动复制）', detail: entryPath });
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
      await loadDirectory(currentPath, true);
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

  const breadcrumbs = useMemo(() => splitRcloneBreadcrumbs(result?.path || currentPath), [result?.path, currentPath]);
  const parentPath = useMemo(() => {
    if (breadcrumbs.segments.length === 0) return '';
    if (breadcrumbs.segments.length === 1) return breadcrumbs.remote;
    return breadcrumbs.segments[breadcrumbs.segments.length - 2].path;
  }, [breadcrumbs]);

  const filteredEntries = useMemo(() => {
    const list = result?.entries || [];
    const q = searchQuery.trim().toLowerCase();
    if (!q) return list;
    return list.filter((it) => it.name.toLowerCase().includes(q));
  }, [result?.entries, searchQuery]);

  const quota = result?.quota;
  const quotaPct = useMemo(() => {
    if (!quota || !quota.has_quota || quota.total_bytes <= 0) return 0;
    return Math.min(100, Math.max(0, Math.round((quota.used_bytes / quota.total_bytes) * 100)));
  }, [quota]);

  return (
    <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 space-y-3">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 text-sm font-semibold">
          <Cloud className="w-4 h-4 text-emerald-500" />
          <span>rclone 云盘文件与空间</span>
          <span className="font-mono text-[11px] px-2 py-0.5 rounded-lg bg-emerald-500/10 text-emerald-600 dark:text-emerald-400">
            {breadcrumbs.remote}
          </span>
        </div>
        {onNavigateJasna && (
          <button
            type="button"
            onClick={onNavigateJasna}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] font-medium cursor-pointer"
          >
            <Settings className="w-3 h-3" />
            <span>rclone 凭证与目标路径</span>
          </button>
        )}
      </div>

      {/* Quota card */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-xs font-semibold">
            <HardDrive className="w-3.5 h-3.5 text-emerald-500" />
            <span>远端存储空间</span>
            <span className="font-mono px-1.5 py-0.5 rounded bg-slate-200/70 dark:bg-slate-800 text-[11px]">
              {quota?.remote || breadcrumbs.remote}
            </span>
          </div>
          <button
            type="button"
            disabled={loading || refreshingQuota}
            onClick={() => void handleRefreshQuota()}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] font-medium cursor-pointer disabled:opacity-50"
          >
            <RefreshCw className={`w-3 h-3 ${refreshingQuota ? 'animate-spin' : ''}`} />
            <span>刷新空间</span>
          </button>
        </div>

        {quota?.has_quota ? (
          <div className="space-y-1.5">
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div className="flex flex-wrap items-center gap-3 font-mono">
                <span className="text-emerald-600 dark:text-emerald-400 font-semibold">
                  剩余 {formatBytesHuman(quota.free_bytes)}
                </span>
                <span className="text-slate-600 dark:text-slate-300">
                  已用 {formatBytesHuman(quota.used_bytes)}
                  {quota.total_bytes > 0 ? ` / 共 ${formatBytesHuman(quota.total_bytes)}` : ''}
                </span>
                {quota.trashed_bytes > 0 && (
                  <span className="text-slate-400 text-[11px]">回收站 {formatBytesHuman(quota.trashed_bytes)}</span>
                )}
              </div>
              {quota.total_bytes > 0 && <span className="font-mono text-[11px] text-slate-400">{quotaPct}%</span>}
            </div>
            {quota.total_bytes > 0 && (
              <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                <div
                  className={`h-full rounded-full transition-all ${
                    quotaPct >= 90 ? 'bg-rose-500' : quotaPct >= 75 ? 'bg-amber-500' : 'bg-emerald-500'
                  }`}
                  style={{ width: `${quotaPct}%` }}
                />
              </div>
            )}
          </div>
        ) : (
          <div className="text-[11px] text-slate-500 dark:text-slate-400">
            {quota?.error
              ? `容量查询提示：${quota.error}`
              : loading
              ? '正在读取云盘容量...'
              : '该远端存储未返回固定总容量或暂不支持容量查询'}
          </div>
        )}
      </div>

      {/* Navigation bar */}
      <div className="flex flex-wrap items-center gap-2">
        {result?.remotes && result.remotes.length > 1 && (
          <select
            value={breadcrumbs.remote}
            onChange={(e) => void loadDirectory(e.target.value, true)}
            className="rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs font-mono"
          >
            {result.remotes.map((r) => (
              <option key={r} value={r}>
                {r}
              </option>
            ))}
          </select>
        )}

        <button
          type="button"
          disabled={!parentPath || loading}
          onClick={() => parentPath && void loadDirectory(parentPath)}
          title="返回上级目录"
          className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer disabled:opacity-40"
        >
          <ArrowLeft className="w-3.5 h-3.5" />
          <span>上级</span>
        </button>

        <button
          type="button"
          disabled={loading}
          onClick={() => void loadDirectory(breadcrumbs.remote)}
          className="px-2.5 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer disabled:opacity-50"
        >
          根目录
        </button>

        {result?.default_path && result.default_path !== breadcrumbs.remote && (
          <button
            type="button"
            disabled={loading || result.default_path === currentPath}
            onClick={() => result.default_path && void loadDirectory(result.default_path)}
            className="px-2.5 py-1.5 rounded-lg border border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 hover:bg-emerald-500/20 text-xs font-medium cursor-pointer disabled:opacity-40"
          >
            默认输出目录
          </button>
        )}

        <div className="relative flex-1 min-w-[160px]">
          <Search className="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
          <input
            type="text"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder="过滤当前目录文件名..."
            className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 pl-8 pr-7 py-1.5 text-xs"
          />
          {searchQuery && (
            <button
              type="button"
              onClick={() => setSearchQuery('')}
              className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-slate-600 cursor-pointer"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          )}
        </div>

        <button
          type="button"
          disabled={loading}
          onClick={() => void loadDirectory(currentPath || breadcrumbs.remote, false)}
          className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-slate-900 dark:bg-slate-800 hover:bg-slate-800 dark:hover:bg-slate-700 text-white text-xs font-medium cursor-pointer disabled:opacity-50"
        >
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          <span>刷新</span>
        </button>
      </div>

      {/* Breadcrumbs */}
      <div className="flex flex-wrap items-center gap-1 rounded-lg bg-slate-100/80 dark:bg-slate-900/70 px-2.5 py-1.5 text-xs font-mono">
        <button
          type="button"
          onClick={() => void loadDirectory(breadcrumbs.remote)}
          className="text-sky-600 dark:text-sky-400 hover:underline cursor-pointer font-semibold"
        >
          {breadcrumbs.remote}
        </button>
        {breadcrumbs.segments.map((seg, idx) => (
          <React.Fragment key={seg.path}>
            <ChevronRight className="w-3 h-3 text-slate-400 shrink-0" />
            <button
              type="button"
              onClick={() => void loadDirectory(seg.path)}
              className={`hover:underline cursor-pointer ${
                idx === breadcrumbs.segments.length - 1
                  ? 'text-slate-900 dark:text-slate-100 font-semibold'
                  : 'text-sky-600 dark:text-sky-400'
              }`}
            >
              {seg.label}
            </button>
          </React.Fragment>
        ))}
        <button
          type="button"
          onClick={() => void handleCopyPath(result?.path || currentPath || breadcrumbs.remote)}
          title="复制当前 rclone 目录路径"
          className="ml-auto inline-flex items-center gap-1 px-1.5 py-0.5 rounded hover:bg-slate-200 dark:hover:bg-slate-800 text-slate-500 text-[11px] font-sans cursor-pointer"
        >
          <Copy className="w-3 h-3" />
          <span>复制路径</span>
        </button>
      </div>

      {/* File listing */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 overflow-hidden bg-white dark:bg-slate-950/40 min-h-[280px] max-h-[60vh] overflow-y-auto">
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
                onClick={() => void loadDirectory(currentPath || breadcrumbs.remote, true)}
                className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer"
              >
                重新加载
              </button>
              {onNavigateJasna && (
                <button
                  type="button"
                  onClick={onNavigateJasna}
                  className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer"
                >
                  前往 Jasna 工作室配置 rclone
                </button>
              )}
            </div>
          </div>
        ) : result && !result.exists ? (
          <div className="p-8 text-center space-y-2.5">
            <FolderOpen className="w-8 h-8 text-slate-400 mx-auto" />
            <div className="text-xs font-semibold text-slate-700 dark:text-slate-200">
              目录 <span className="font-mono">{result.path}</span> 尚未创建
            </div>
            <p className="text-[11px] text-slate-500">
              首次自动上传修复视频时 rclone 会自动创建该目录；你也可以先返回远端根目录查看已有文件。
            </p>
            <button
              type="button"
              onClick={() => void loadDirectory(breadcrumbs.remote)}
              className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-medium cursor-pointer"
            >
              前往 {breadcrumbs.remote} 根目录
            </button>
          </div>
        ) : filteredEntries.length === 0 ? (
          <div className="py-16 text-center text-xs text-slate-500">
            {searchQuery ? '未找到匹配的文件或目录' : '当前目录为空'}
          </div>
        ) : (
          <div className="divide-y divide-slate-200/70 dark:divide-slate-800/70">
            {filteredEntries.map((entry) => {
              const lowerName = entry.name.toLowerCase();
              const isVideo = /\.(mp4|mkv|mov|webm|avi)$/i.test(lowerName) || (entry.mime_type || '').startsWith('video/');
              const isArchive = /\.(zip|tar|gz|7z|rar)$/i.test(lowerName);
              const busyDelete = deletingPath === entry.path;

              return (
                <div
                  key={entry.path}
                  className="flex items-center gap-3 px-3 py-2 text-xs hover:bg-slate-50 dark:hover:bg-slate-900/60 transition-colors"
                >
                  <button
                    type="button"
                    onClick={() => {
                      if (entry.is_dir) {
                        void loadDirectory(entry.path);
                      } else {
                        void handleCopyPath(entry.path);
                      }
                    }}
                    className="flex items-center gap-2.5 min-w-0 flex-1 text-left cursor-pointer"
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
                    <span className={`truncate font-mono ${entry.is_dir ? 'font-semibold text-slate-800 dark:text-slate-100 hover:underline' : 'text-slate-700 dark:text-slate-200'}`}>
                      {entry.name}
                    </span>
                  </button>

                  <span className="w-20 text-right font-mono text-[11px] text-slate-500 shrink-0">
                    {entry.is_dir ? '目录' : formatBytesHuman(entry.size)}
                  </span>
                  <span className="hidden sm:block w-32 text-right font-mono text-[11px] text-slate-400 shrink-0">
                    {formatModTime(entry.mod_time)}
                  </span>

                  <div className="flex items-center gap-1 shrink-0">
                    <button
                      type="button"
                      title="复制 rclone 路径"
                      onClick={() => void handleCopyPath(entry.path)}
                      className="p-1.5 rounded-lg hover:bg-slate-200/70 dark:hover:bg-slate-800 text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 cursor-pointer"
                    >
                      <Copy className="w-3.5 h-3.5" />
                    </button>
                    <button
                      type="button"
                      disabled={busyDelete}
                      title={entry.is_dir ? '删除文件夹' : '删除文件'}
                      onClick={() => void handleDeleteEntry(entry)}
                      className="p-1.5 rounded-lg hover:bg-rose-500/15 text-slate-500 hover:text-rose-500 cursor-pointer disabled:opacity-40"
                    >
                      {busyDelete ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Trash2 className="w-3.5 h-3.5" />}
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
};
