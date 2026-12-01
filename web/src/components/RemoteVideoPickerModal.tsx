import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  Check,
  ChevronRight,
  Eye,
  EyeOff,
  File,
  Film,
  Folder,
  FolderOpen,
  Loader2,
  RefreshCw,
  Search,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { FileEntry } from '../types';

export interface RemoteVideoPickerModalProps {
  open: boolean;
  session: string;
  sessionExists: boolean;
  mode?: 'file' | 'multi-file' | 'dir';
  currentPath?: string;
  initialSelectedPaths?: string[];
  title?: string;
  confirmLabel?: string;
  onSelect: (path: string) => void;
  onSelectMultiple?: (paths: string[]) => void;
  onClose: () => void;
}

const VIDEO_EXTENSIONS = new Set([
  '.mp4',
  '.mkv',
  '.mov',
  '.avi',
  '.webm',
  '.flv',
  '.m4v',
  '.ts',
  '.m2ts',
  '.wmv',
  '.mpg',
  '.mpeg',
  '.3gp',
  '.ogv',
  '.rmvb',
  '.vob',
]);

const QUICK_DIRS = [
  { label: '/content', path: '/content' },
  { label: '/content/jasna-inputs', path: '/content/jasna-inputs' },
  { label: 'Google Drive', path: '/content/drive/MyDrive' },
  { label: '根目录 /', path: '/' },
];

function getFileExt(name: string): string {
  const dot = name.lastIndexOf('.');
  if (dot <= 0 || dot === name.length - 1) return '';
  return name.slice(dot).toLowerCase();
}

function isVideoFile(name: string): boolean {
  const ext = getFileExt(name);
  return Boolean(ext && VIDEO_EXTENSIONS.has(ext));
}

function formatSize(bytes?: number): string {
  if (bytes === undefined || bytes === null) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

function parentDir(p: string): string {
  const clean = p.replace(/\/+$/, '') || '/';
  if (clean === '/') return '/';
  const idx = clean.lastIndexOf('/');
  return idx <= 0 ? '/' : clean.slice(0, idx);
}

function inferInitialDir(currentPath?: string, mode: 'file' | 'multi-file' | 'dir' = 'file'): string {
  const trimmed = (currentPath || '').trim();
  if (!trimmed.startsWith('/')) return '/content';
  const clean = trimmed.replace(/\/+$/, '') || '/';
  if (mode === 'dir') {
    return clean;
  }
  if (clean === '/') return '/';
  const lastSegment = clean.slice(clean.lastIndexOf('/') + 1);
  if (lastSegment.includes('.')) {
    return parentDir(clean);
  }
  return clean;
}

export const RemoteVideoPickerModal: React.FC<RemoteVideoPickerModalProps> = ({
  open,
  session,
  sessionExists,
  mode = 'file',
  currentPath,
  initialSelectedPaths,
  title,
  confirmLabel,
  onSelect,
  onSelectMultiple,
  onClose,
}) => {
  const [cwd, setCwd] = useState('/content');
  const [pathDraft, setPathDraft] = useState('/content');
  const [entries, setEntries] = useState<FileEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [searchQuery, setSearchQuery] = useState('');
  const [videoOnly, setVideoOnly] = useState(true);
  const [selectedPath, setSelectedPath] = useState('');
  const [selectedPaths, setSelectedPaths] = useState<string[]>([]);
  const reqSeqRef = useRef(0);
  const wasOpenRef = useRef(false);
  const currentPathRef = useRef(currentPath);
  const initialSelectedPathsRef = useRef(initialSelectedPaths);
  const modeRef = useRef(mode);

  currentPathRef.current = currentPath;
  initialSelectedPathsRef.current = initialSelectedPaths;
  modeRef.current = mode;

  const loadDirectory = useCallback(
    async (targetDir: string, allowFallback = false) => {
      if (!session || !sessionExists) {
        setError('当前设备未运行，无法浏览远端文件');
        setEntries([]);
        return;
      }
      const normalized = targetDir.trim() || '/content';
      const seq = ++reqSeqRef.current;
      setLoading(true);
      setError('');
      setNotice('');
      try {
        const res = await api.listFiles(session, normalized, true);
        if (seq !== reqSeqRef.current) return;
        const resolved = res.path || normalized;
        setCwd(resolved);
        setPathDraft(resolved);
        setEntries(res.entries || []);
      } catch (err) {
        if (seq !== reqSeqRef.current) return;
        const msg = err instanceof Error ? err.message : String(err);
        if (allowFallback && normalized !== '/content') {
          setNotice(`目录 ${normalized} 不可访问，已自动切换至 /content`);
          try {
            const fallbackRes = await api.listFiles(session, '/content', true);
            if (seq !== reqSeqRef.current) return;
            const resolved = fallbackRes.path || '/content';
            setCwd(resolved);
            setPathDraft(resolved);
            setEntries(fallbackRes.entries || []);
            return;
          } catch (fallbackErr) {
            if (seq !== reqSeqRef.current) return;
            setError(fallbackErr instanceof Error ? fallbackErr.message : String(fallbackErr));
            setEntries([]);
            return;
          }
        }
        setError(msg);
        setEntries([]);
      } finally {
        if (seq === reqSeqRef.current) {
          setLoading(false);
        }
      }
    },
    [session, sessionExists]
  );

  useEffect(() => {
    if (!open) {
      wasOpenRef.current = false;
      return;
    }
    const isOpening = !wasOpenRef.current;
    wasOpenRef.current = true;
    if (!isOpening) {
      return;
    }
    const activeMode = modeRef.current;
    const rawPath = (currentPathRef.current || '').trim();
    const initDir = inferInitialDir(rawPath, activeMode);
    setSelectedPath(activeMode === 'file' && rawPath.startsWith('/') ? rawPath : '');
    const initMulti = Array.isArray(initialSelectedPathsRef.current)
      ? initialSelectedPathsRef.current.filter((p) => typeof p === 'string' && p.startsWith('/')).slice(0, 50)
      : [];
    setSelectedPaths(initMulti);
    setSearchQuery('');
    setNotice('');
    void loadDirectory(initDir, true);
  }, [open, loadDirectory]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  const breadcrumbs = useMemo(() => {
    const clean = cwd.replace(/\/+$/, '') || '/';
    const parts = clean.split('/').filter(Boolean);
    const items: { label: string; path: string }[] = [{ label: '/', path: '/' }];
    let acc = '';
    for (const part of parts) {
      acc += `/${part}`;
      items.push({ label: part, path: acc });
    }
    return items;
  }, [cwd]);

  const { filteredEntries, dirCount, videoCount, otherFileCount } = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    let dirs = 0;
    let videos = 0;
    let others = 0;

    const sorted = [...entries].sort((a, b) => {
      if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1;
      return a.name.localeCompare(b.name);
    });

    const visible: FileEntry[] = [];
    for (const entry of sorted) {
      if (entry.is_dir) {
        dirs++;
        if (!q || entry.name.toLowerCase().includes(q)) {
          visible.push(entry);
        }
        continue;
      }
      const isVid = isVideoFile(entry.name);
      if (isVid) {
        videos++;
      } else {
        others++;
      }
      if (videoOnly && !isVid) continue;
      if (q && !entry.name.toLowerCase().includes(q)) continue;
      visible.push(entry);
    }

    return {
      filteredEntries: visible,
      dirCount: dirs,
      videoCount: videos,
      otherFileCount: others,
    };
  }, [entries, searchQuery, videoOnly]);

  const currentDirVideoPaths = useMemo(
    () => filteredEntries.filter((e) => !e.is_dir && isVideoFile(e.name)).map((e) => e.path),
    [filteredEntries]
  );

  if (!open) return null;

  const handleJumpSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    void loadDirectory(pathDraft, false);
  };

  const handleConfirm = () => {
    if (mode === 'dir') {
      onSelect(cwd);
      return;
    }
    if (mode === 'multi-file') {
      if (selectedPaths.length === 0) return;
      if (onSelectMultiple) {
        onSelectMultiple(selectedPaths);
      } else {
        onSelect(selectedPaths[0]);
      }
      return;
    }
    if (!selectedPath) return;
    onSelect(selectedPath);
  };

  const toggleMultiPath = (path: string) => {
    setSelectedPaths((prev) => {
      if (prev.includes(path)) {
        return prev.filter((item) => item !== path);
      }
      if (prev.length >= 50) {
        setNotice('多视频队列单次最多选择 50 个视频');
        return prev;
      }
      return [...prev, path];
    });
  };

  const allCurrentSelected =
    currentDirVideoPaths.length > 0 && currentDirVideoPaths.every((p) => selectedPaths.includes(p));

  const toggleSelectAllCurrentVideos = () => {
    if (allCurrentSelected) {
      setSelectedPaths((prev) => prev.filter((p) => !currentDirVideoPaths.includes(p)));
    } else {
      setSelectedPaths((prev) => {
        const next = [...prev];
        let truncated = false;
        for (const p of currentDirVideoPaths) {
          if (next.includes(p)) continue;
          if (next.length >= 50) {
            truncated = true;
            break;
          }
          next.push(p);
        }
        if (truncated) {
          setNotice('已达到单次队列上限 50 个视频');
        }
        return next;
      });
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-2 sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <div className="w-full max-w-3xl max-h-[90dvh] sm:max-h-[86vh] flex flex-col rounded-2xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden">
        {/* Header */}
        <div className="flex items-center justify-between px-4 sm:px-5 py-3.5 border-b border-slate-200 dark:border-slate-800">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="p-2 rounded-xl bg-amber-500/15 text-amber-500">
              <FolderOpen className="w-4 h-4" />
            </div>
            <div className="min-w-0">
              <h3 className="text-sm font-bold text-slate-900 dark:text-slate-100">
                {title ||
                  (mode === 'dir'
                    ? '选择 VM 视频目录（批处理）'
                    : mode === 'multi-file'
                    ? '多选 VM 本地视频（顺序队列）'
                    : '选择 VM 本地视频文件')}
              </h3>
              <p className="text-[11px] text-slate-500 truncate">
                当前设备: <span className="font-mono">{session || '未选择'}</span>
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            title="关闭"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Quick directories & Path input */}
        <div className="px-5 py-3 border-b border-slate-200 dark:border-slate-800 space-y-2.5 bg-slate-50/70 dark:bg-slate-950/50">
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] text-slate-500 mr-1">快捷目录:</span>
            {QUICK_DIRS.map((q) => (
              <button
                key={q.path}
                type="button"
                onClick={() => void loadDirectory(q.path, false)}
                className={`px-2.5 py-1 rounded-lg text-[11px] font-medium border cursor-pointer transition-colors ${
                  cwd === q.path
                    ? 'border-amber-500/50 bg-amber-500/15 text-amber-500'
                    : 'border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
                }`}
              >
                {q.label}
              </button>
            ))}
          </div>

          <form onSubmit={handleJumpSubmit} className="flex items-center gap-2">
            <button
              type="button"
              onClick={() => void loadDirectory(parentDir(cwd), false)}
              disabled={cwd === '/' || loading}
              className="p-2 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
              title="返回上级目录"
            >
              <ArrowUp className="w-3.5 h-3.5" />
            </button>
            <input
              value={pathDraft}
              onChange={(e) => setPathDraft(e.target.value)}
              placeholder="输入远端目录路径按回车跳转，如 /content"
              className="flex-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 text-xs font-mono"
            />
            <button
              type="submit"
              disabled={loading}
              className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer"
            >
              跳转
            </button>
            <button
              type="button"
              onClick={() => void loadDirectory(cwd, false)}
              disabled={loading}
              className="p-2 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              title="刷新目录"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            </button>
          </form>

          {/* Breadcrumbs */}
          <div className="flex items-center gap-1 flex-wrap text-[11px] text-slate-500">
            {breadcrumbs.map((b, idx) => (
              <React.Fragment key={b.path}>
                {idx > 0 && <ChevronRight className="w-3 h-3 text-slate-400 shrink-0" />}
                <button
                  type="button"
                  onClick={() => void loadDirectory(b.path, false)}
                  className={`px-1.5 py-0.5 rounded hover:bg-slate-200 dark:hover:bg-slate-800 cursor-pointer font-mono ${
                    b.path === cwd ? 'text-amber-500 font-semibold' : ''
                  }`}
                >
                  {b.label}
                </button>
              </React.Fragment>
            ))}
          </div>
        </div>

        {/* Search & Filter Toolbar */}
        <div className="px-5 py-2.5 border-b border-slate-200 dark:border-slate-800 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="relative flex-1 min-w-[180px]">
            <Search className="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-1/2 -translate-y-1/2" />
            <input
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              placeholder="搜索当前目录文件名..."
              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 pl-8 pr-3 py-1.5 text-xs"
            />
          </div>

          <div className="flex items-center gap-2">
            {mode === 'multi-file' && currentDirVideoPaths.length > 0 && (
              <button
                type="button"
                onClick={toggleSelectAllCurrentVideos}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-emerald-500/40 bg-emerald-500/15 text-emerald-400 hover:bg-emerald-500/25 font-medium cursor-pointer"
              >
                <Check className="w-3.5 h-3.5" />
                <span>{allCurrentSelected ? '取消全选' : `全选本目录 (${currentDirVideoPaths.length})`}</span>
              </button>
            )}
            <button
              type="button"
              onClick={() => setVideoOnly((v) => !v)}
              className={`inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border cursor-pointer ${
                videoOnly
                  ? 'border-amber-500/40 bg-amber-500/15 text-amber-500 font-medium'
                  : 'border-slate-300 dark:border-slate-700 text-slate-500 hover:bg-slate-100 dark:hover:bg-slate-800'
              }`}
            >
              {videoOnly ? <Eye className="w-3.5 h-3.5" /> : <EyeOff className="w-3.5 h-3.5" />}
              <span>{videoOnly ? '仅显示视频文件' : '显示全部文件'}</span>
            </button>
            <span className="text-[11px] text-slate-500 whitespace-nowrap">
              文件夹 {dirCount} | 视频 {videoCount}
            </span>
          </div>
        </div>

        {/* Notice / Error banner */}
        {notice && (
          <div className="px-5 py-2 bg-amber-500/10 border-b border-amber-500/20 text-[11px] text-amber-500">
            {notice}
          </div>
        )}
        {error && (
          <div className="px-5 py-2.5 bg-rose-500/10 border-b border-rose-500/20 text-xs text-rose-400">
            读取目录失败: {error}
          </div>
        )}

        {/* Directory Listing */}
        <div className="flex-1 overflow-y-auto divide-y divide-slate-100 dark:divide-slate-800/80 min-h-[260px]">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-16 text-xs text-slate-400">
              <Loader2 className="w-4 h-4 animate-spin text-amber-500" />
              <span>正在读取目录 {cwd}...</span>
            </div>
          ) : filteredEntries.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 py-14 px-4 text-center text-xs text-slate-500">
              <Film className="w-7 h-7 text-slate-400/60" />
              <p>
                {entries.length === 0
                  ? '当前目录为空'
                  : videoOnly && otherFileCount > 0
                  ? `当前目录下无匹配的视频文件 (另有 ${otherFileCount} 个非视频文件)`
                  : '没有匹配搜索条件的文件或文件夹'}
              </p>
              {videoOnly && otherFileCount > 0 && (
                <button
                  type="button"
                  onClick={() => setVideoOnly(false)}
                  className="px-3 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs text-amber-500 cursor-pointer"
                >
                  显示全部文件 ({otherFileCount})
                </button>
              )}
            </div>
          ) : (
            filteredEntries.map((entry) => {
              const isSelected =
                !entry.is_dir &&
                (mode === 'multi-file'
                  ? selectedPaths.includes(entry.path)
                  : mode === 'file' && selectedPath === entry.path);
              const isVid = !entry.is_dir && isVideoFile(entry.name);
              const ext = !entry.is_dir ? getFileExt(entry.name).replace(/^\./, '').toUpperCase() : '';

              if (mode === 'dir') {
                if (entry.is_dir) {
                  return (
                    <div
                      key={entry.path}
                      className="px-5 py-2.5 flex items-center justify-between gap-3 hover:bg-slate-50 dark:hover:bg-slate-800/60 transition-colors"
                    >
                      <button
                        type="button"
                        onClick={() => void loadDirectory(entry.path, false)}
                        className="flex-1 min-w-0 flex items-center gap-2.5 text-left cursor-pointer"
                      >
                        <Folder className="w-4 h-4 text-sky-400 shrink-0" />
                        <span className="text-xs font-medium truncate">{entry.name}</span>
                        <ChevronRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                      </button>
                      <button
                        type="button"
                        onClick={() => onSelect(entry.path)}
                        className="px-2.5 py-1 rounded-lg border border-amber-500/40 bg-amber-500/15 hover:bg-amber-500/25 text-amber-400 text-[11px] font-medium shrink-0 cursor-pointer"
                      >
                        选定此目录
                      </button>
                    </div>
                  );
                }
                return (
                  <div
                    key={entry.path}
                    className="w-full px-5 py-2 flex items-center justify-between gap-3 text-left opacity-65 select-none"
                  >
                    <div className="flex items-center gap-2.5 min-w-0">
                      {isVid ? (
                        <Film className="w-4 h-4 text-amber-400 shrink-0" />
                      ) : (
                        <File className="w-4 h-4 text-slate-400 shrink-0" />
                      )}
                      <span className="text-xs truncate">{entry.name}</span>
                      {ext && (
                        <span
                          className={`text-[10px] px-1.5 py-0.5 rounded font-mono shrink-0 ${
                            isVid
                              ? 'bg-amber-500/15 text-amber-400 border border-amber-500/30'
                              : 'bg-slate-200/70 dark:bg-slate-800 text-slate-500'
                          }`}
                        >
                          {ext}
                        </span>
                      )}
                    </div>
                    <div className="flex items-center gap-3 text-[11px] text-slate-500 shrink-0">
                      {entry.size !== undefined && <span className="font-mono">{formatSize(entry.size)}</span>}
                    </div>
                  </div>
                );
              }

              return (
                <button
                  key={entry.path}
                  type="button"
                  onClick={() => {
                    if (entry.is_dir) {
                      void loadDirectory(entry.path, false);
                    } else if (mode === 'multi-file') {
                      toggleMultiPath(entry.path);
                    } else if (mode === 'file') {
                      setSelectedPath(entry.path);
                    }
                  }}
                  onDoubleClick={() => {
                    if (!entry.is_dir && mode === 'file') {
                      onSelect(entry.path);
                    }
                  }}
                  className={`w-full px-5 py-2.5 flex items-center justify-between gap-3 text-left transition-colors cursor-pointer ${
                    isSelected
                      ? 'bg-amber-500/15 text-amber-400'
                      : 'hover:bg-slate-50 dark:hover:bg-slate-800/60'
                  }`}
                >
                  <div className="flex items-center gap-2.5 min-w-0">
                    {!entry.is_dir && mode === 'multi-file' && (
                      <span
                        className={`w-4 h-4 rounded border flex items-center justify-center shrink-0 ${
                          isSelected
                            ? 'border-amber-500 bg-amber-500 text-slate-950'
                            : 'border-slate-400 dark:border-slate-600'
                        }`}
                      >
                        {isSelected && <Check className="w-3 h-3 stroke-[3]" />}
                      </span>
                    )}
                    {entry.is_dir ? (
                      <Folder className="w-4 h-4 text-sky-400 shrink-0" />
                    ) : isVid ? (
                      <Film className="w-4 h-4 text-amber-400 shrink-0" />
                    ) : (
                      <File className="w-4 h-4 text-slate-400 shrink-0" />
                    )}
                    <span className="text-xs font-medium truncate">{entry.name}</span>
                    {ext && (
                      <span
                        className={`text-[10px] px-1.5 py-0.5 rounded font-mono shrink-0 ${
                          isVid
                            ? 'bg-amber-500/15 text-amber-400 border border-amber-500/30'
                            : 'bg-slate-200/70 dark:bg-slate-800 text-slate-500'
                        }`}
                      >
                        {ext}
                      </span>
                    )}
                  </div>

                  <div className="flex items-center gap-3 text-[11px] text-slate-500 shrink-0">
                    {!entry.is_dir && entry.size !== undefined && (
                      <span className="font-mono">{formatSize(entry.size)}</span>
                    )}
                    {!entry.is_dir && entry.mod_time && (
                      <span className="hidden sm:inline font-mono">{entry.mod_time}</span>
                    )}
                    {entry.is_dir && <ChevronRight className="w-3.5 h-3.5 text-slate-400" />}
                  </div>
                </button>
              );
            })
          )}
        </div>

        {/* Footer */}
        <div className="px-5 py-3.5 border-t border-slate-200 dark:border-slate-800 flex items-center justify-between gap-3 bg-slate-50/70 dark:bg-slate-950/50">
          <div className="min-w-0 flex-1 text-xs">
            {mode === 'dir' ? (
              <>
                <span className="text-slate-500 mr-1.5">当前目录:</span>
                <span className="font-mono text-slate-800 dark:text-slate-200 truncate inline-block max-w-[calc(100%-90px)] align-bottom">
                  {cwd} ({videoCount} 个视频)
                </span>
              </>
            ) : mode === 'multi-file' ? (
              <div className="flex items-center gap-2.5 flex-wrap">
                <span className="text-slate-600 dark:text-slate-300">
                  已选择 <span className="font-mono font-bold text-amber-400">{selectedPaths.length}</span> / 50 个视频文件
                </span>
                {selectedPaths.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setSelectedPaths([])}
                    className="text-[11px] text-rose-400 hover:underline cursor-pointer"
                  >
                    清空已选
                  </button>
                )}
              </div>
            ) : (
              <>
                <span className="text-slate-500 mr-1.5">已选路径:</span>
                <span
                  className="font-mono text-slate-800 dark:text-slate-200 truncate inline-block max-w-[calc(100%-70px)] align-bottom"
                  title={selectedPath || '尚未选择文件'}
                >
                  {selectedPath || '尚未选择文件（单击选中，双击直接确认）'}
                </span>
              </>
            )}
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <button
              type="button"
              onClick={onClose}
              className="px-3.5 py-1.5 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            <button
              type="button"
              onClick={handleConfirm}
              disabled={
                mode === 'dir'
                  ? !cwd || cwd === '/' || loading
                  : mode === 'multi-file'
                  ? selectedPaths.length === 0
                  : !selectedPath
              }
              className="px-4 py-1.5 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 disabled:opacity-40 text-slate-950 cursor-pointer"
            >
              {confirmLabel ||
                (mode === 'dir'
                  ? '选择当前目录'
                  : mode === 'multi-file'
                  ? `确认加入 (${selectedPaths.length})`
                  : '确认选择')}
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
