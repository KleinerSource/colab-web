import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowUp,
  ChevronRight,
  Folder,
  FolderPlus,
  Loader2,
  RefreshCw,
} from 'lucide-react';
import { api } from '../api/client';
import type { FileEntry } from '../types';
import { INPUT_SM_CLASS } from './ui/FormControls';

export function normalizeDirPath(p: string): string {
  const trimmed = p.trim();
  if (!trimmed || trimmed === '/') return '/';
  const collapsed = trimmed.replace(/\/+/g, '/').replace(/\/+$/, '');
  return collapsed || '/';
}

function parentDirOf(p: string): string {
  const norm = normalizeDirPath(p);
  if (norm === '/') return '/';
  const idx = norm.lastIndexOf('/');
  if (idx <= 0) return '/';
  return norm.slice(0, idx) || '/';
}

export function isMoveDestInvalid(destDir: string, sources: string[]): boolean {
  const cand = normalizeDirPath(destDir);
  if (!destDir.trim()) return true;
  return sources.some((rawSrc) => {
    const src = normalizeDirPath(rawSrc);
    if (src === '/') return true;
    return cand === src || cand.startsWith(`${src}/`);
  });
}

export interface RemoteDirPickerProps {
  session: string;
  value: string;
  onChange: (nextDir: string) => void;
  excludedPaths?: string[];
  presets?: string[];
  disabled?: boolean;
}

export const RemoteDirPicker: React.FC<RemoteDirPickerProps> = ({
  session,
  value,
  onChange,
  excludedPaths = [],
  presets = [],
  disabled = false,
}) => {
  const [browseDir, setBrowseDir] = useState<string>(() => normalizeDirPath(value || '/'));
  const [dirs, setDirs] = useState<FileEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [showMkdir, setShowMkdir] = useState(false);
  const [mkdirName, setMkdirName] = useState('');
  const [mkdirBusy, setMkdirBusy] = useState(false);
  const [mkdirError, setMkdirError] = useState<string | null>(null);

  const reqSeqRef = useRef(0);

  const fetchSubDirs = useCallback(
    async (targetDir: string) => {
      if (!session) return;
      const reqId = ++reqSeqRef.current;
      const normalized = normalizeDirPath(targetDir);
      setLoading(true);
      setError(null);
      try {
        const res = await api.listFiles(session, normalized, false);
        if (reqId !== reqSeqRef.current) return;
        const resolved = normalizeDirPath(res.path || normalized);
        if (resolved !== browseDir) {
          setBrowseDir(resolved);
        }
        const subDirs = (res.entries || [])
          .filter((e) => e.is_dir)
          .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' }));
        setDirs(subDirs);
      } catch (err) {
        if (reqId !== reqSeqRef.current) return;
        setDirs([]);
        setError(err instanceof Error ? err.message : String(err));
      } finally {
        if (reqId === reqSeqRef.current) {
          setLoading(false);
        }
      }
    },
    [session, browseDir]
  );

  useEffect(() => {
    void fetchSubDirs(browseDir);
  }, [fetchSubDirs, browseDir]);

  const selectAndBrowse = (target: string) => {
    if (disabled) return;
    const normalized = normalizeDirPath(target);
    setShowMkdir(false);
    setMkdirError(null);
    onChange(normalized);
    setBrowseDir(normalized);
  };

  const jumpToInput = () => {
    if (disabled) return;
    const normalized = normalizeDirPath(value || '/');
    onChange(normalized);
    if (normalized === browseDir) {
      void fetchSubDirs(normalized);
    } else {
      setBrowseDir(normalized);
    }
  };

  const handleCreateSubDir = async () => {
    const clean = mkdirName.trim().replace(/^\/+|\/+$/g, '');
    if (!clean || !session || mkdirBusy || disabled) return;
    if (clean.includes('/')) {
      setMkdirError('目录名不能包含 "/"');
      return;
    }
    setMkdirBusy(true);
    setMkdirError(null);
    const target = browseDir === '/' ? `/${clean}` : `${browseDir}/${clean}`;
    try {
      await api.makeDir(session, target);
      setMkdirName('');
      setShowMkdir(false);
      onChange(target);
      setBrowseDir(target);
    } catch (err) {
      setMkdirError(err instanceof Error ? err.message : String(err));
    } finally {
      setMkdirBusy(false);
    }
  };

  const breadcrumbs = useMemo(() => {
    if (browseDir === '/') return [];
    const parts = browseDir.split('/').filter(Boolean);
    return parts.map((seg, idx) => ({
      label: seg,
      path: `/${parts.slice(0, idx + 1).join('/')}`,
    }));
  }, [browseDir]);

  const invalidDest = useMemo(
    () => Boolean(value.trim()) && isMoveDestInvalid(value, excludedPaths),
    [value, excludedPaths]
  );

  const normalizedValue = normalizeDirPath(value || '');

  return (
    <div className="space-y-2.5 text-xs">
      <div>
        <label className="block text-slate-500 dark:text-slate-400 mb-1">
          目标目录（点击下方文件夹进入，或手动输入路径后点定位）
        </label>
        <div className="flex items-center gap-1.5">
          <input
            value={value}
            onChange={(e) => onChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                e.stopPropagation();
                jumpToInput();
              }
            }}
            disabled={disabled}
            placeholder="/content"
            className={`${INPUT_SM_CLASS} font-mono flex-1 min-w-0`}
          />
          <button
            type="button"
            onClick={jumpToInput}
            disabled={disabled || loading}
            title="在下方目录浏览器中定位到输入路径"
            className="px-2.5 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-700 dark:text-slate-200 font-medium shrink-0 cursor-pointer disabled:opacity-50"
          >
            定位
          </button>
        </div>

        {presets.length > 0 && (
          <div className="flex flex-wrap gap-1.5 mt-2">
            {presets.map((preset) => {
              const active = normalizeDirPath(preset) === normalizedValue;
              return (
                <button
                  key={preset}
                  type="button"
                  disabled={disabled}
                  onClick={() => selectAndBrowse(preset)}
                  className={`px-2 py-0.5 rounded font-mono text-[11px] cursor-pointer border transition-colors ${
                    active
                      ? 'border-amber-500/50 bg-amber-500/15 text-amber-700 dark:text-amber-300'
                      : 'border-transparent bg-slate-100 dark:bg-slate-800 text-slate-700 dark:text-slate-300 hover:bg-slate-200 dark:hover:bg-slate-700'
                  }`}
                >
                  {preset}
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* Interactive remote directory browser */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-700/80 bg-slate-50/70 dark:bg-slate-950/60 overflow-hidden">
        <div className="px-2.5 py-2 border-b border-slate-200 dark:border-slate-800 flex items-center gap-1.5 bg-white/70 dark:bg-slate-900/70">
          <button
            type="button"
            disabled={disabled || browseDir === '/'}
            onClick={() => selectAndBrowse(parentDirOf(browseDir))}
            title="返回上级目录"
            className="p-1 rounded-md border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-600 dark:text-slate-300 disabled:opacity-40 cursor-pointer shrink-0"
          >
            <ArrowUp className="w-3.5 h-3.5" />
          </button>

          <div className="flex items-center gap-0.5 min-w-0 flex-1 overflow-x-auto font-mono text-[11px]">
            <button
              type="button"
              disabled={disabled}
              onClick={() => selectAndBrowse('/')}
              className={`px-1.5 py-0.5 rounded hover:bg-slate-200/70 dark:hover:bg-slate-800 cursor-pointer shrink-0 ${
                browseDir === '/'
                  ? 'font-semibold text-amber-600 dark:text-amber-400'
                  : 'text-slate-600 dark:text-slate-300'
              }`}
            >
              /
            </button>
            {breadcrumbs.map((seg, idx) => {
              const isLast = idx === breadcrumbs.length - 1;
              return (
                <React.Fragment key={seg.path}>
                  <ChevronRight className="w-3 h-3 text-slate-400 shrink-0" />
                  <button
                    type="button"
                    disabled={disabled}
                    onClick={() => selectAndBrowse(seg.path)}
                    title={seg.path}
                    className={`px-1.5 py-0.5 rounded hover:bg-slate-200/70 dark:hover:bg-slate-800 cursor-pointer truncate max-w-[120px] ${
                      isLast
                        ? 'font-semibold text-amber-600 dark:text-amber-400'
                        : 'text-slate-600 dark:text-slate-300'
                    }`}
                  >
                    {seg.label}
                  </button>
                </React.Fragment>
              );
            })}
          </div>

          <button
            type="button"
            disabled={disabled}
            onClick={() => {
              setShowMkdir((v) => !v);
              setMkdirError(null);
            }}
            title="在当前目录新建子文件夹"
            className={`p-1 rounded-md hover:bg-slate-200/70 dark:hover:bg-slate-800 cursor-pointer shrink-0 ${
              showMkdir ? 'text-amber-500 bg-amber-500/10' : 'text-slate-500 dark:text-slate-400'
            }`}
          >
            <FolderPlus className="w-3.5 h-3.5" />
          </button>
          <button
            type="button"
            disabled={disabled || loading}
            onClick={() => void fetchSubDirs(browseDir)}
            title="刷新当前目录"
            className="p-1 rounded-md hover:bg-slate-200/70 dark:hover:bg-slate-800 text-slate-500 dark:text-slate-400 cursor-pointer disabled:opacity-40 shrink-0"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          </button>
        </div>

        {showMkdir && (
          <div className="px-2.5 py-2 border-b border-slate-200 dark:border-slate-800 bg-amber-500/5 space-y-1.5">
            <div className="flex items-center gap-1.5">
              <input
                autoFocus
                value={mkdirName}
                onChange={(e) => setMkdirName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    e.stopPropagation();
                    void handleCreateSubDir();
                  } else if (e.key === 'Escape') {
                    e.preventDefault();
                    e.stopPropagation();
                    setShowMkdir(false);
                  }
                }}
                placeholder="输入新文件夹名称..."
                disabled={mkdirBusy || disabled}
                className={`${INPUT_SM_CLASS} font-mono flex-1 min-w-0`}
              />
              <button
                type="button"
                disabled={mkdirBusy || !mkdirName.trim() || disabled}
                onClick={() => void handleCreateSubDir()}
                className="px-2.5 py-1.5 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold shrink-0 cursor-pointer disabled:opacity-50"
              >
                {mkdirBusy ? '创建中...' : '创建'}
              </button>
              <button
                type="button"
                onClick={() => {
                  setShowMkdir(false);
                  setMkdirError(null);
                }}
                className="px-2 py-1.5 rounded-lg text-slate-500 hover:bg-slate-200/70 dark:hover:bg-slate-800 shrink-0 cursor-pointer"
              >
                取消
              </button>
            </div>
            {mkdirError && <div className="text-[11px] text-rose-500">{mkdirError}</div>}
          </div>
        )}

        <div className="max-h-52 min-h-[120px] overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/70">
          {loading && dirs.length === 0 ? (
            <div className="py-9 flex items-center justify-center gap-2 text-slate-400">
              <Loader2 className="w-4 h-4 animate-spin" />
              <span>正在读取目录...</span>
            </div>
          ) : error ? (
            <div className="py-6 px-3 text-center space-y-2">
              <div className="text-rose-500 text-[11px] break-all">{error}</div>
              {browseDir !== '/' && (
                <button
                  type="button"
                  onClick={() => selectAndBrowse(parentDirOf(browseDir))}
                  className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-600 dark:text-slate-300 cursor-pointer"
                >
                  回到上级目录
                </button>
              )}
            </div>
          ) : dirs.length === 0 ? (
            <div className="py-9 px-3 text-center text-slate-400">
              当前目录下没有子文件夹，可直接点击确定移动到此目录
            </div>
          ) : (
            dirs.map((entry) => {
              const blocked = isMoveDestInvalid(entry.path, excludedPaths);
              return (
                <button
                  key={entry.path}
                  type="button"
                  disabled={disabled || blocked}
                  onClick={() => selectAndBrowse(entry.path)}
                  title={blocked ? '不能移动到源文件夹自身或其子目录' : `进入 ${entry.path}`}
                  className={`w-full px-3 py-2 flex items-center justify-between gap-2 text-left transition-colors ${
                    blocked
                      ? 'opacity-45 cursor-not-allowed bg-slate-100/50 dark:bg-slate-900/40'
                      : 'hover:bg-slate-200/60 dark:hover:bg-slate-800/70 cursor-pointer'
                  }`}
                >
                  <div className="flex items-center gap-2 min-w-0 flex-1">
                    <Folder className="w-4 h-4 text-amber-500 shrink-0" />
                    <span className="font-mono truncate text-slate-700 dark:text-slate-200">
                      {entry.name}
                    </span>
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0">
                    {blocked && (
                      <span className="px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-[10px] text-slate-500 dark:text-slate-400">
                        源目录
                      </span>
                    )}
                    <ChevronRight className="w-3.5 h-3.5 text-slate-400" />
                  </div>
                </button>
              );
            })
          )}
        </div>
      </div>

      {invalidDest && (
        <div className="flex items-center gap-1.5 text-[11px] text-rose-500 dark:text-rose-400">
          <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
          <span>不能将文件夹移动到其自身或子目录中，请选择其他目标目录</span>
        </div>
      )}
    </div>
  );
};
