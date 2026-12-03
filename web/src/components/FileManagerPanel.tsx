import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Archive,
  ArrowLeftToLine,
  ArrowUp,
  CheckCircle2,
  ChevronRight,
  ClipboardPaste,
  Copy,
  Download,
  Eye,
  EyeOff,
  FileArchive,
  FileCode2,
  FilePlus,
  Folder,
  FolderInput,
  FolderPlus,
  History,
  Loader2,
  MoreHorizontal,
  Pencil,
  Plus,
  RefreshCw,
  Save,
  Scissors,
  Search,
  ShieldCheck,
  Star,
  Terminal,
  Trash2,
  Upload,
  X,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import type { FileEntry } from '../types';
import { useToast } from './Toast';
import {
  addCustomQuickDir,
  clearDirHistory,
  getBuiltinQuickDirs,
  loadCustomQuickDirs,
  loadDirHistory,
  normalizeQuickDirPath,
  recordDirHistory,
  removeCustomQuickDir,
  removeDirHistoryItem,
  type QuickDirItem,
} from '../utils/quickDirs';

export interface FileManagerPanelProps {
  session: string;
  sessionExists: boolean;
  defaultPath?: string;
  compact?: boolean;
  onSendToTerminal?: (text: string) => void;
  onUploadCountChange?: (activeCount: number) => void;
}

interface UploadTask {
  id: string;
  label: string;
  count: number;
  percent: number;
  phase: 'uploading' | 'syncing' | 'done' | 'error';
  error?: string;
}

type ModalAction =
  | { type: 'rename'; entry: FileEntry; draft: string; overwrite: boolean }
  | { type: 'move'; paths: string[]; destDir: string; overwrite: boolean }
  | { type: 'compress'; paths: string[]; outputZip: string }
  | { type: 'mkdir'; name: string }
  | { type: 'newfile'; name: string };

function shellQuote(p: string): string {
  return "'" + p.replace(/'/g, "'\\''") + "'";
}

function formatSize(bytes?: number): string {
  if (bytes === undefined) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

function isArchiveName(name: string): boolean {
  const low = name.toLowerCase();
  return (
    low.endsWith('.zip') ||
    low.endsWith('.tar') ||
    low.endsWith('.tar.gz') ||
    low.endsWith('.tgz') ||
    low.endsWith('.tar.bz2') ||
    low.endsWith('.tar.xz') ||
    low.endsWith('.tar.zst')
  );
}

function isScriptName(name: string): boolean {
  const low = name.toLowerCase();
  return low.endsWith('.sh') || low.endsWith('.py') || low.endsWith('.bash');
}

function parentDirOf(p: string): string {
  const clean = p.replace(/\/+$/, '');
  if (!clean || clean === '/') return '/';
  const idx = clean.lastIndexOf('/');
  return idx <= 0 ? '/' : clean.slice(0, idx);
}

export const FileManagerPanel: React.FC<FileManagerPanelProps> = ({
  session,
  sessionExists,
  defaultPath,
  compact = false,
  onSendToTerminal,
  onUploadCountChange,
}) => {
  const { pushToast } = useToast();
  const [cwd, setCwd] = useState(defaultPath || '/content');
  const [entries, setEntries] = useState<FileEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [busyOp, setBusyOp] = useState(false);
  const [search, setSearch] = useState('');
  const [showHidden, setShowHidden] = useState(true);
  const [sortBy, setSortBy] = useState<'name' | 'size' | 'time'>('name');
  const [sortAsc, setSortAsc] = useState(true);

  const [selectedPaths, setSelectedPaths] = useState<string[]>([]);
  const [clipboard, setClipboard] = useState<{ op: 'copy' | 'cut'; paths: string[] } | null>(null);
  const [rowMenuPath, setRowMenuPath] = useState<string | null>(null);
  const [modal, setModal] = useState<ModalAction | null>(null);

  const [editingPath, setEditingPath] = useState<string | null>(null);
  const [editorContent, setEditorContent] = useState('');
  const [loadingFile, setLoadingFile] = useState(false);
  const [savingFile, setSavingFile] = useState(false);
  const [downloadingPath, setDownloadingPath] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  const [uploads, setUploads] = useState<UploadTask[]>([]);
  const [customQuickDirs, setCustomQuickDirs] = useState<QuickDirItem[]>(() => loadCustomQuickDirs(session));
  const [dirHistory, setDirHistory] = useState<string[]>(() => loadDirHistory(session));
  const [addingQuickDir, setAddingQuickDir] = useState(false);
  const [newQuickPath, setNewQuickPath] = useState('');
  const [newQuickLabel, setNewQuickLabel] = useState('');
  const builtinQuickDirs = useMemo(() => {
    const extra = defaultPath ? [{ label: '节点目录', path: defaultPath }] : [];
    return getBuiltinQuickDirs(session, extra);
  }, [session, defaultPath]);

  const uploadChangeRef = useRef(onUploadCountChange);
  uploadChangeRef.current = onUploadCountChange;

  useEffect(() => {
    setCustomQuickDirs(loadCustomQuickDirs(session));
    setDirHistory(loadDirHistory(session));
  }, [session]);

  useEffect(() => {
    const active = uploads.filter((u) => u.phase === 'uploading' || u.phase === 'syncing').length;
    uploadChangeRef.current?.(active);
  }, [uploads]);

  useEffect(() => {
    if (!rowMenuPath) return;
    const onDocClick = () => setRowMenuPath(null);
    window.addEventListener('click', onDocClick);
    return () => window.removeEventListener('click', onDocClick);
  }, [rowMenuPath]);

  const loadDir = async (targetSession = session, targetPath = cwd) => {
    if (!targetSession || !sessionExists) return;
    setLoading(true);
    setSelectedPaths([]);
    setRowMenuPath(null);
    try {
      const res = await api.listFiles(targetSession, targetPath, true);
      setCwd(res.path);
      setEntries(res.entries || []);
      setDirHistory(recordDirHistory(targetSession, res.path));
    } catch (err) {
      pushToast({ type: 'error', title: '读取目录失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (session && sessionExists) {
      setEditingPath(null);
      setClipboard(null);
      loadDir(session, defaultPath || '');
    } else {
      setEntries([]);
      setEditingPath(null);
      setSelectedPaths([]);
    }
  }, [session, sessionExists, defaultPath]);

  const openFileEditor = async (remotePath: string) => {
    if (!session || !sessionExists) return;
    setLoadingFile(true);
    setEditingPath(remotePath);
    try {
      const res = await api.readFile(session, remotePath);
      setEditorContent(res.content);
    } catch (err) {
      setEditingPath(null);
      pushToast({ type: 'error', title: '打开文件失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setLoadingFile(false);
    }
  };

  const handleSaveFile = async () => {
    if (!editingPath || !session || !sessionExists) return;
    setSavingFile(true);
    try {
      await api.writeFile(session, editingPath, editorContent);
      pushToast({ type: 'success', title: `已保存 ${editingPath}` });
      loadDir(session, cwd);
    } catch (err) {
      pushToast({ type: 'error', title: '保存失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setSavingFile(false);
    }
  };

  const handleUpload = async (files: FileList | File[]) => {
    const arr = Array.from(files);
    if (!arr.length || !session || !sessionExists) return;

    const targetDir = cwd;
    const taskId = `${Date.now()}-${Math.random().toString(36).slice(2, 7)}`;
    const label = arr.length === 1 ? arr[0].name : `${arr[0].name} 等 ${arr.length} 个文件`;

    setUploads((prev) => [
      { id: taskId, label, count: arr.length, percent: 0, phase: 'uploading' },
      ...prev.slice(0, 9),
    ]);

    try {
      const res = await api.uploadFilesWithProgress(session, targetDir, arr, (pct) => {
        setUploads((prev) =>
          prev.map((u) =>
            u.id === taskId
              ? {
                  ...u,
                  percent: pct,
                  phase: pct >= 100 ? 'syncing' : 'uploading',
                }
              : u
          )
        );
      });
      setUploads((prev) =>
        prev.map((u) => (u.id === taskId ? { ...u, percent: 100, phase: 'done' } : u))
      );
      pushToast({ type: 'success', title: `已上传 ${res.uploaded.length} 个文件到 ${targetDir}` });
      loadDir(session, targetDir);
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setUploads((prev) =>
        prev.map((u) => (u.id === taskId ? { ...u, phase: 'error', error: msg } : u))
      );
      pushToast({ type: 'error', title: '上传失败', detail: msg });
    }
  };

  const handlePasteHere = async () => {
    if (!clipboard || !session || !sessionExists) return;
    setBusyOp(true);
    try {
      if (clipboard.op === 'cut') {
        const res = await api.moveFiles(session, { sources: clipboard.paths, dest_dir: cwd });
        pushToast({ type: 'success', title: `已移动 ${res.paths.length} 项到 ${cwd}` });
        setClipboard(null);
      } else {
        const res = await api.copyFiles(session, { sources: clipboard.paths, dest_dir: cwd });
        pushToast({ type: 'success', title: `已复制 ${res.paths.length} 项到 ${cwd}` });
      }
      await loadDir(session, cwd);
    } catch (err) {
      pushToast({ type: 'error', title: '粘贴失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyOp(false);
    }
  };

  const handleDeletePaths = async (paths: string[]) => {
    if (!paths.length || !session || !sessionExists) return;
    const msg =
      paths.length === 1
        ? `确定删除 "${paths[0]}" 吗？若为非空目录，其内部文件也将一并删除。`
        : `确定删除选中的 ${paths.length} 项吗？非空目录内部文件也将一并删除。`;
    if (!confirm(msg)) return;

    setBusyOp(true);
    try {
      await api.batchDeleteFiles(session, paths);
      pushToast({ type: 'success', title: `已删除 ${paths.length} 项` });
      if (editingPath && paths.some((p) => editingPath === p || editingPath.startsWith(p.replace(/\/$/, '') + '/'))) {
        setEditingPath(null);
      }
      await loadDir(session, cwd);
    } catch (err) {
      pushToast({ type: 'error', title: '删除失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyOp(false);
    }
  };

  const handleExtract = async (entry: FileEntry) => {
    if (!session || !sessionExists) return;
    setBusyOp(true);
    try {
      const res = await api.extractArchive(session, entry.path, cwd);
      pushToast({ type: 'success', title: `已解压 ${entry.name}`, detail: `解压目录: ${res.dest_dir}` });
      await loadDir(session, cwd);
    } catch (err) {
      pushToast({ type: 'error', title: '解压失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyOp(false);
    }
  };

  const handleChmodExec = async (entry: FileEntry) => {
    if (!session || !sessionExists) return;
    setBusyOp(true);
    try {
      await api.chmodFile(session, entry.path, '755');
      pushToast({ type: 'success', title: `已授予执行权限 (chmod 755)`, detail: entry.path });
    } catch (err) {
      pushToast({ type: 'error', title: '修改权限失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyOp(false);
    }
  };

  const handleCopyPath = async (p: string) => {
    try {
      await navigator.clipboard.writeText(p);
      pushToast({ type: 'success', title: '已复制远端路径', detail: p });
    } catch {
      pushToast({ type: 'error', title: '复制失败' });
    }
  };

  const handleDownload = async (item: FileEntry) => {
    if (!session || !sessionExists || downloadingPath) return;
    setDownloadingPath(item.path);
    try {
      const st = await api.statFile(session, item.path);
      if (!st.exists) {
        pushToast({ type: 'error', title: '下载失败', detail: `远端文件不存在: ${item.path}` });
        return;
      }
      if (st.is_dir) {
        pushToast({ type: 'error', title: '暂不支持直接下载文件夹', detail: '请先点 ... -> 打包为 ZIP 后下载' });
        return;
      }
      pushToast({
        type: 'success',
        title: `开始${st.stream_via_ssh ? '流式直连' : ''}下载 ${item.name} (${formatSize(st.size)})`,
        detail: st.stream_via_ssh
          ? '已在浏览器启动直连二进制流下载，请查看浏览器下载栏实时速度与进度'
          : '正在通过标准通道准备下载；大文件建议在设置生成 SSH 密钥以启用秒级流式下载',
      });
      const a = document.createElement('a');
      a.href = api.downloadFileUrl(session, item.path);
      a.download = item.name;
      a.style.display = 'none';
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '下载初始化失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDownloadingPath(null);
    }
  };

  const submitModal = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!modal || !session || !sessionExists) return;
    setBusyOp(true);
    try {
      if (modal.type === 'rename') {
        const res = await api.moveFiles(session, {
          sources: [modal.entry.path],
          new_name: modal.draft.trim(),
          overwrite: modal.overwrite,
        });
        if (editingPath === modal.entry.path && res.paths?.[0]) {
          setEditingPath(res.paths[0]);
        }
        pushToast({ type: 'success', title: `已重命名为 ${modal.draft.trim()}` });
      } else if (modal.type === 'move') {
        const res = await api.moveFiles(session, {
          sources: modal.paths,
          dest_dir: modal.destDir.trim(),
          overwrite: modal.overwrite,
        });
        pushToast({ type: 'success', title: `已移动 ${res.paths.length} 项到 ${modal.destDir.trim()}` });
      } else if (modal.type === 'compress') {
        const out = await api.compressFiles(session, modal.paths, modal.outputZip.trim());
        pushToast({ type: 'success', title: '打包完成', detail: out.output_path });
      } else if (modal.type === 'mkdir') {
        const target = `${cwd.replace(/\/$/, '')}/${modal.name.trim()}`;
        await api.makeDir(session, target);
        pushToast({ type: 'success', title: `已创建目录 ${modal.name.trim()}` });
      } else if (modal.type === 'newfile') {
        const target = `${cwd.replace(/\/$/, '')}/${modal.name.trim()}`;
        await api.writeFile(session, target, '');
        pushToast({ type: 'success', title: `已创建文件 ${modal.name.trim()}` });
        setModal(null);
        await loadDir(session, cwd);
        openFileEditor(target);
        return;
      }
      setModal(null);
      await loadDir(session, cwd);
    } catch (err) {
      pushToast({ type: 'error', title: '操作失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyOp(false);
    }
  };

  const breadcrumbs = cwd.split('/').filter(Boolean);
  const filteredEntries = useMemo(() => {
    const list = entries.filter((e) => {
      if (!showHidden && e.name.startsWith('.')) return false;
      if (search && !e.name.toLowerCase().includes(search.toLowerCase())) return false;
      return true;
    });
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
  }, [entries, showHidden, search, sortBy, sortAsc]);

  const actionsDisabled = !session || !sessionExists;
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

  const openCompressModal = (paths: string[]) => {
    const baseName = paths.length === 1 ? paths[0].split('/').filter(Boolean).pop() || 'archive' : 'bundle';
    setModal({
      type: 'compress',
      paths,
      outputZip: `${cwd.replace(/\/$/, '')}/${baseName}.zip`,
    });
  };

  const browserCard = (
    <div
      onDragOver={(e) => {
        if (actionsDisabled) return;
        e.preventDefault();
        setDragging(true);
      }}
      onDragLeave={() => setDragging(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragging(false);
        if (!actionsDisabled && e.dataTransfer.files.length) {
          handleUpload(e.dataTransfer.files);
        }
      }}
      className={`rounded-2xl border bg-white dark:bg-slate-900/70 flex flex-col min-h-0 transition-colors ${
        compact ? 'h-full p-3 space-y-2' : 'p-4 space-y-3'
      } ${dragging ? 'border-amber-500 bg-amber-500/5' : 'border-slate-200 dark:border-slate-800'}`}
    >
      {/* Top Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-1.5 shrink-0">
        <div className="flex flex-wrap items-center gap-1.5">
          <label
            className={`inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 ${
              actionsDisabled ? 'opacity-40 pointer-events-none' : 'cursor-pointer'
            }`}
          >
            <Upload className="w-3.5 h-3.5" /> 上传
            <input
              type="file"
              multiple
              disabled={actionsDisabled}
              className="hidden"
              onChange={(e) => {
                if (e.target.files?.length) {
                  handleUpload(e.target.files);
                }
                e.target.value = '';
              }}
            />
          </label>
          <button
            onClick={() => setModal({ type: 'mkdir', name: '' })}
            disabled={actionsDisabled}
            title="新建文件夹"
            className="inline-flex items-center gap-1 px-2 py-1.5 rounded-lg text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
          >
            <FolderPlus className="w-3.5 h-3.5" />
            {!compact && <span>新建目录</span>}
          </button>
          <button
            onClick={() => setModal({ type: 'newfile', name: '' })}
            disabled={actionsDisabled}
            title="新建文件"
            className="inline-flex items-center gap-1 px-2 py-1.5 rounded-lg text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
          >
            <FilePlus className="w-3.5 h-3.5" />
            {!compact && <span>新建文件</span>}
          </button>
          {onSendToTerminal && (
            <button
              onClick={() => onSendToTerminal(`cd ${shellQuote(cwd)}\n`)}
              disabled={actionsDisabled}
              title={`在终端执行 cd ${cwd}`}
              className="inline-flex items-center gap-1 px-2 py-1.5 rounded-lg text-xs bg-emerald-500/15 text-emerald-400 border border-emerald-500/30 hover:bg-emerald-500/25 disabled:opacity-40 cursor-pointer"
            >
              <Terminal className="w-3.5 h-3.5" />
              <span>终端 cd</span>
            </button>
          )}
        </div>

        <div className="flex items-center gap-1.5">
          <div className="relative">
            <Search className="w-3 h-3 text-slate-400 absolute left-2 top-2" />
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="过滤..."
              className={`${compact ? 'w-20' : 'w-32'} pl-6 pr-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs`}
            />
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
            <option value="name:asc">名称 ↑</option>
            <option value="name:desc">名称 ↓</option>
            <option value="size:desc">大小 ↓</option>
            <option value="time:desc">时间 ↓</option>
          </select>
          <button
            onClick={() => setShowHidden((v) => !v)}
            title={showHidden ? '隐藏以 . 开头的隐藏文件' : '显示以 . 开头的隐藏文件'}
            className="p-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-400 cursor-pointer"
          >
            {showHidden ? <Eye className="w-3.5 h-3.5" /> : <EyeOff className="w-3.5 h-3.5" />}
          </button>
          <button
            onClick={() => loadDir(session, cwd)}
            disabled={actionsDisabled}
            title="刷新目录"
            className="p-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading || busyOp ? 'animate-spin' : ''}`} />
          </button>
        </div>
      </div>

      {/* Breadcrumbs + Up Button */}
      <div className="flex items-center justify-between gap-2 pb-2 border-b border-slate-200 dark:border-slate-800 shrink-0">
        <div className="flex items-center gap-1 text-xs font-mono flex-wrap min-w-0">
          {cwd !== '/' && (
            <button
              onClick={() => loadDir(session, parentDirOf(cwd))}
              disabled={actionsDisabled}
              title="返回上级目录"
              className="p-1 rounded hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-400 hover:text-slate-200 cursor-pointer"
            >
              <ArrowUp className="w-3.5 h-3.5" />
            </button>
          )}
          <button
            onClick={() => loadDir(session, '/')}
            disabled={actionsDisabled}
            className="px-1.5 py-0.5 rounded hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            /
          </button>
          {breadcrumbs.map((seg, idx) => {
            const full = '/' + breadcrumbs.slice(0, idx + 1).join('/');
            return (
              <React.Fragment key={full}>
                <ChevronRight className="w-3 h-3 text-slate-500 shrink-0" />
                <button
                  onClick={() => loadDir(session, full)}
                  disabled={actionsDisabled}
                  className="px-1.5 py-0.5 rounded hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer truncate max-w-[130px]"
                >
                  {seg}
                </button>
              </React.Fragment>
            );
          })}
        </div>

        <button
          onClick={() => handleCopyPath(cwd)}
          disabled={actionsDisabled}
          title={`复制当前目录路径 ${cwd}`}
          className="text-[11px] px-2 py-0.5 rounded border border-slate-300 dark:border-slate-700 text-slate-400 hover:text-slate-200 shrink-0 cursor-pointer"
        >
          复制路径
        </button>
      </div>

      {/* Quick Directories & Recent History */}
      {!compact && sessionExists && (() => {
        const normCwd = normalizeQuickDirPath(cwd);
        const isCwdPinned = Boolean(normCwd && customQuickDirs.some((q) => q.path === normCwd));
        return (
          <div className="pb-2 border-b border-slate-200 dark:border-slate-800 space-y-1.5 text-[11px] shrink-0">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-slate-500 mr-0.5">快捷目录:</span>
              {builtinQuickDirs.map((q) => (
                <button
                  key={`fm-builtin-${q.path}`}
                  type="button"
                  disabled={actionsDisabled}
                  title={q.path}
                  onClick={() => void loadDir(session, q.path)}
                  className={`px-2 py-0.5 rounded-lg border cursor-pointer disabled:opacity-40 transition-colors ${
                    normCwd === q.path
                      ? 'border-amber-500/50 bg-amber-500/15 text-amber-400'
                      : 'border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
                  }`}
                >
                  {q.label}
                </button>
              ))}
              {customQuickDirs.map((q) => (
                <div
                  key={`fm-custom-${q.path}`}
                  className={`inline-flex items-center rounded-lg border transition-colors ${
                    normCwd === q.path
                      ? 'border-amber-500/60 bg-amber-500/15 text-amber-400'
                      : 'border-sky-500/35 bg-sky-500/10 text-sky-300'
                  }`}
                >
                  <button
                    type="button"
                    disabled={actionsDisabled}
                    title={`自定义快捷目录: ${q.path}`}
                    onClick={() => void loadDir(session, q.path)}
                    className="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 cursor-pointer disabled:opacity-40"
                  >
                    <Star className="w-2.5 h-2.5 fill-current" />
                    <span>{q.label}</span>
                  </button>
                  <button
                    type="button"
                    title={`移除快捷目录 ${q.path}`}
                    onClick={() => setCustomQuickDirs(removeCustomQuickDir(session, q.path))}
                    className="pr-1.5 pl-0.5 py-0.5 text-slate-400 hover:text-rose-400 cursor-pointer"
                  >
                    <X className="w-2.5 h-2.5" />
                  </button>
                </div>
              ))}
              <button
                type="button"
                disabled={actionsDisabled || !normCwd}
                onClick={() => {
                  if (!normCwd) return;
                  if (isCwdPinned) {
                    setCustomQuickDirs(removeCustomQuickDir(session, normCwd));
                  } else {
                    setCustomQuickDirs(addCustomQuickDir(session, normCwd));
                  }
                }}
                title={isCwdPinned ? '从快捷目录移除当前目录' : '收藏当前目录到快捷目录'}
                className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border cursor-pointer disabled:opacity-40 ${
                  isCwdPinned
                    ? 'border-amber-500/50 bg-amber-500/15 text-amber-400'
                    : 'border-slate-300 dark:border-slate-700 text-slate-500 hover:text-amber-400 hover:border-amber-500/40'
                }`}
              >
                <Star className={`w-2.5 h-2.5 ${isCwdPinned ? 'fill-current' : ''}`} />
                {isCwdPinned ? '已收藏' : '收藏当前'}
              </button>
              <button
                type="button"
                onClick={() => {
                  setAddingQuickDir((v) => {
                    const next = !v;
                    if (next) {
                      setNewQuickPath(cwd);
                      setNewQuickLabel('');
                    }
                    return next;
                  });
                }}
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border border-dashed border-slate-400 dark:border-slate-600 text-slate-500 dark:text-slate-300 hover:border-sky-500/50 hover:text-sky-400 cursor-pointer"
              >
                <Plus className="w-2.5 h-2.5" /> 添加目录
              </button>
            </div>

            {addingQuickDir && (
              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  const norm = normalizeQuickDirPath(newQuickPath);
                  if (!norm) {
                    pushToast({ type: 'error', title: '路径必须以 / 或 ~ 开头' });
                    return;
                  }
                  setCustomQuickDirs(addCustomQuickDir(session, norm, newQuickLabel));
                  setAddingQuickDir(false);
                  setNewQuickPath('');
                  setNewQuickLabel('');
                }}
                className="flex flex-wrap items-center gap-1.5"
              >
                <input
                  value={newQuickPath}
                  onChange={(e) => setNewQuickPath(e.target.value)}
                  placeholder="输入目录路径，如 /content/videos 或 ~/work"
                  className="flex-1 min-w-[200px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1 font-mono"
                />
                <input
                  value={newQuickLabel}
                  onChange={(e) => setNewQuickLabel(e.target.value)}
                  placeholder="显示名称（可选）"
                  className="w-32 sm:w-40 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1"
                />
                <button
                  type="submit"
                  className="px-2.5 py-1 rounded-lg bg-sky-500 hover:bg-sky-400 text-slate-950 font-semibold cursor-pointer"
                >
                  保存
                </button>
                <button
                  type="button"
                  onClick={() => setAddingQuickDir(false)}
                  className="px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-slate-400 hover:text-slate-200 cursor-pointer"
                >
                  取消
                </button>
              </form>
            )}

            {dirHistory.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="inline-flex items-center gap-1 text-slate-500 mr-0.5">
                  <History className="w-3 h-3" /> 最近历史:
                </span>
                {dirHistory.map((hp) => {
                  const pinned = customQuickDirs.some((q) => q.path === hp);
                  return (
                    <div
                      key={`fm-hist-${hp}`}
                      className={`inline-flex items-center rounded-lg border font-mono ${
                        normCwd === hp
                          ? 'border-emerald-500/45 bg-emerald-500/10 text-emerald-400'
                          : 'border-slate-300/80 dark:border-slate-800 bg-white/60 dark:bg-slate-900/70 text-slate-500 dark:text-slate-400'
                      }`}
                    >
                      <button
                        type="button"
                        disabled={actionsDisabled}
                        title={hp}
                        onClick={() => void loadDir(session, hp)}
                        className="pl-2 pr-1 py-0.5 max-w-[180px] truncate hover:text-slate-200 cursor-pointer disabled:opacity-40"
                      >
                        {hp}
                      </button>
                      {!pinned && (
                        <button
                          type="button"
                          title={`收藏 ${hp} 到快捷目录`}
                          onClick={() => setCustomQuickDirs(addCustomQuickDir(session, hp))}
                          className="px-0.5 py-0.5 text-slate-500 hover:text-amber-400 cursor-pointer"
                        >
                          <Star className="w-2.5 h-2.5" />
                        </button>
                      )}
                      <button
                        type="button"
                        title={`删除历史记录 ${hp}`}
                        onClick={() => setDirHistory(removeDirHistoryItem(session, hp))}
                        className="pr-1.5 pl-0.5 py-0.5 text-slate-500 hover:text-rose-400 cursor-pointer"
                      >
                        <X className="w-2.5 h-2.5" />
                      </button>
                    </div>
                  );
                })}
                <button
                  type="button"
                  onClick={() => setDirHistory(clearDirHistory(session))}
                  title="清空最近目录历史"
                  className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded text-[10px] text-slate-500 hover:text-rose-400 cursor-pointer ml-auto"
                >
                  <Trash2 className="w-2.5 h-2.5" /> 清空
                </button>
              </div>
            )}
          </div>
        );
      })()}

      {/* Clipboard Bar */}
      {clipboard && (
        <div className="rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-1.5 flex flex-wrap items-center justify-between gap-2 text-xs shrink-0">
          <span className="text-amber-300">
            {clipboard.op === 'cut' ? '已剪切' : '已复制'} {clipboard.paths.length} 项（可切换目录后粘贴）
          </span>
          <div className="flex items-center gap-1.5">
            <button
              onClick={handlePasteHere}
              disabled={busyOp || actionsDisabled}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer"
            >
              <ClipboardPaste className="w-3.5 h-3.5" /> 粘贴到此处
            </button>
            <button
              onClick={() => setClipboard(null)}
              className="px-2 py-1 rounded-lg text-slate-400 hover:text-slate-200 cursor-pointer"
            >
              取消
            </button>
          </div>
        </div>
      )}

      {/* Batch Selection Toolbar */}
      {selectedPaths.length > 0 && (
        <div className="rounded-xl border border-sky-500/35 bg-sky-500/10 px-3 py-1.5 flex flex-wrap items-center justify-between gap-2 text-xs shrink-0">
          <span className="text-sky-300 font-medium">已选 {selectedPaths.length} 项</span>
          <div className="flex flex-wrap items-center gap-1.5">
            <button
              onClick={() => {
                setClipboard({ op: 'copy', paths: selectedPaths });
                pushToast({ type: 'info', title: `已复制 ${selectedPaths.length} 项到剪贴板` });
              }}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
            >
              <Copy className="w-3 h-3" /> 复制
            </button>
            <button
              onClick={() => {
                setClipboard({ op: 'cut', paths: selectedPaths });
                pushToast({ type: 'info', title: `已剪切 ${selectedPaths.length} 项，请切换目标目录后粘贴` });
              }}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
            >
              <Scissors className="w-3 h-3" /> 剪切
            </button>
            <button
              onClick={() => setModal({ type: 'move', paths: selectedPaths, destDir: cwd, overwrite: false })}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
            >
              <FolderInput className="w-3 h-3" /> 移动到
            </button>
            <button
              onClick={() => openCompressModal(selectedPaths)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
            >
              <Archive className="w-3 h-3" /> 打包 ZIP
            </button>
            <button
              onClick={() => handleDeletePaths(selectedPaths)}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-rose-500/20 text-rose-300 hover:bg-rose-500/30 cursor-pointer"
            >
              <Trash2 className="w-3 h-3" /> 删除
            </button>
            <button
              onClick={() => setSelectedPaths([])}
              className="px-2 py-1 rounded-lg text-slate-400 hover:text-slate-200 cursor-pointer"
            >
              取消选择
            </button>
          </div>
        </div>
      )}

      {/* Upload Transfer Queue */}
      {uploads.length > 0 && (
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/70 p-2 space-y-1.5 shrink-0 max-h-28 overflow-y-auto">
          <div className="flex items-center justify-between text-[11px] text-slate-500 px-1">
            <span>上传队列 ({uploads.length})</span>
            {uploads.some((u) => u.phase === 'done' || u.phase === 'error') && (
              <button
                onClick={() => setUploads((prev) => prev.filter((u) => u.phase === 'uploading' || u.phase === 'syncing'))}
                className="text-amber-500 hover:underline cursor-pointer"
              >
                清除已完成
              </button>
            )}
          </div>
          {uploads.map((u) => (
            <div key={u.id} className="text-[11px] px-1 space-y-1">
              <div className="flex items-center justify-between gap-2">
                <span className="truncate font-mono">{u.label}</span>
                <span className="shrink-0 flex items-center gap-1">
                  {u.phase === 'uploading' && <span className="text-amber-400">上传中 {u.percent}%</span>}
                  {u.phase === 'syncing' && (
                    <span className="text-sky-400 inline-flex items-center gap-1">
                      <Loader2 className="w-3 h-3 animate-spin" /> 同步至 VM...
                    </span>
                  )}
                  {u.phase === 'done' && (
                    <span className="text-emerald-400 inline-flex items-center gap-1">
                      <CheckCircle2 className="w-3 h-3" /> 已完成
                    </span>
                  )}
                  {u.phase === 'error' && (
                    <span className="text-rose-400 inline-flex items-center gap-1" title={u.error}>
                      <XCircle className="w-3 h-3" /> 失败
                    </span>
                  )}
                </span>
              </div>
              {(u.phase === 'uploading' || u.phase === 'syncing') && (
                <div className="h-1 w-full rounded-full bg-slate-800 overflow-hidden">
                  <div
                    className={`h-full transition-all ${u.phase === 'syncing' ? 'bg-sky-400' : 'bg-amber-400'}`}
                    style={{ width: `${u.percent}%` }}
                  />
                </div>
              )}
            </div>
          ))}
        </div>
      )}

      {/* Column header / Select All */}
      {!actionsDisabled && filteredEntries.length > 0 && (
        <div className="flex items-center justify-between px-1.5 text-[11px] text-slate-500 shrink-0">
          <label className="inline-flex items-center gap-2 cursor-pointer">
            <input
              type="checkbox"
              checked={allVisibleSelected}
              onChange={toggleSelectAll}
              className="accent-amber-500"
            />
            <span>全选 ({filteredEntries.length} 项)</span>
          </label>
          {!compact && <span>修改时间 (UTC) / 大小 / 操作</span>}
        </div>
      )}

      {/* Entries List */}
      <div className="flex-1 min-h-0 overflow-y-auto">
        {actionsDisabled ? (
          <div className="text-xs text-slate-500 py-10 text-center">请先选择在线设备后再浏览远程文件</div>
        ) : loading ? (
          <div className="text-xs text-slate-400 py-10 text-center flex items-center justify-center gap-2">
            <Loader2 className="w-4 h-4 animate-spin" /> 正在读取远程目录...
          </div>
        ) : filteredEntries.length === 0 ? (
          <div className="text-xs text-slate-500 py-10 text-center px-4">
            目录为空（支持直接拖拽本地文件至此区域异步上传，不中断终端操作）
          </div>
        ) : (
          <div className="divide-y divide-slate-200 dark:divide-slate-800/80">
            {filteredEntries.map((item) => {
              const checked = selectedPaths.includes(item.path);
              const isArchive = !item.is_dir && isArchiveName(item.name);
              const isScript = !item.is_dir && isScriptName(item.name);
              const menuOpen = rowMenuPath === item.path;

              return (
                <div
                  key={item.path}
                  className={`py-2 px-1.5 flex items-center justify-between gap-2 rounded-lg text-xs ${
                    checked ? 'bg-amber-500/10' : 'hover:bg-slate-50 dark:hover:bg-slate-800/40'
                  }`}
                >
                  <div className="flex items-center gap-2 min-w-0 flex-1">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() => toggleRowSelect(item.path)}
                      className="accent-amber-500 shrink-0 cursor-pointer"
                    />
                    <button
                      type="button"
                      onClick={() => (item.is_dir ? loadDir(session, item.path) : openFileEditor(item.path))}
                      className="flex items-center gap-2 min-w-0 text-left flex-1 py-0.5 cursor-pointer"
                    >
                      {item.is_dir ? (
                        <Folder className="w-4 h-4 text-amber-400 shrink-0" />
                      ) : isArchive ? (
                        <FileArchive className="w-4 h-4 text-violet-400 shrink-0" />
                      ) : (
                        <FileCode2 className="w-4 h-4 text-sky-400 shrink-0" />
                      )}
                      <span className="font-mono truncate">{item.name}</span>
                    </button>
                  </div>

                  <div className="flex items-center gap-2 shrink-0 text-slate-500">
                    {!compact && item.mod_time && (
                      <span className="font-mono text-[11px] hidden md:inline">{item.mod_time}</span>
                    )}
                    {!item.is_dir && item.size !== undefined && (
                      <span className="font-mono text-[11px]">{formatSize(item.size)}</span>
                    )}
                    {downloadingPath === item.path && (
                      <Loader2 className="w-3.5 h-3.5 animate-spin text-amber-400 sm:hidden" />
                    )}

                    <div className="flex items-center gap-0.5 relative">
                      {onSendToTerminal && (
                        <button
                          type="button"
                          onClick={() => onSendToTerminal(`${shellQuote(item.path)} `)}
                          title={`插入路径到终端: ${item.path}`}
                          className="hidden sm:inline-flex items-center justify-center p-1 rounded-lg hover:bg-emerald-500/15 text-emerald-400 cursor-pointer"
                        >
                          <ArrowLeftToLine className="w-3.5 h-3.5" />
                        </button>
                      )}

                      {!compact && (
                        <div className="hidden md:flex items-center gap-0.5">
                          <button
                            type="button"
                            onClick={() => setModal({ type: 'rename', entry: item, draft: item.name, overwrite: false })}
                            title="重命名"
                            className="p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-300 cursor-pointer"
                          >
                            <Pencil className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => setModal({ type: 'move', paths: [item.path], destDir: cwd, overwrite: false })}
                            title="移动到..."
                            className="p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-300 cursor-pointer"
                          >
                            <FolderInput className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setClipboard({ op: 'copy', paths: [item.path] });
                              pushToast({ type: 'info', title: `已复制 ${item.name}` });
                            }}
                            title="复制"
                            className="p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-300 cursor-pointer"
                          >
                            <Copy className="w-3.5 h-3.5" />
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setClipboard({ op: 'cut', paths: [item.path] });
                              pushToast({ type: 'info', title: `已剪切 ${item.name}` });
                            }}
                            title="剪切"
                            className="p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-300 cursor-pointer"
                          >
                            <Scissors className="w-3.5 h-3.5" />
                          </button>
                          {isArchive && (
                            <button
                              type="button"
                              onClick={() => handleExtract(item)}
                              title="解压到当前目录"
                              className="p-1 rounded-lg hover:bg-violet-500/20 text-violet-400 cursor-pointer"
                            >
                              <FileArchive className="w-3.5 h-3.5" />
                            </button>
                          )}
                          {isScript && (
                            <button
                              type="button"
                              onClick={() => handleChmodExec(item)}
                              title="授予执行权限 (chmod 755)"
                              className="p-1 rounded-lg hover:bg-emerald-500/20 text-emerald-400 cursor-pointer"
                            >
                              <ShieldCheck className="w-3.5 h-3.5" />
                            </button>
                          )}
                        </div>
                      )}

                      {!item.is_dir && (
                        <button
                          type="button"
                          onClick={() => handleDownload(item)}
                          disabled={downloadingPath === item.path}
                          title="流式下载到本地"
                          className="hidden sm:inline-flex items-center justify-center p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-300 disabled:opacity-50 cursor-pointer"
                        >
                          {downloadingPath === item.path ? (
                            <Loader2 className="w-3.5 h-3.5 animate-spin text-amber-400" />
                          ) : (
                            <Download className="w-3.5 h-3.5" />
                          )}
                        </button>
                      )}

                      <button
                        type="button"
                        onClick={() => handleDeletePaths([item.path])}
                        title="删除"
                        className="hidden sm:inline-flex items-center justify-center p-1 rounded-lg hover:bg-rose-500/20 text-rose-400 cursor-pointer"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>

                      {/* Overflow menu for mobile / compact mode (and extra actions like Copy Path / Compress / Extract) */}
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setRowMenuPath(menuOpen ? null : item.path);
                        }}
                        title="更多操作"
                        className="p-1.5 sm:p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-400 cursor-pointer"
                      >
                        <MoreHorizontal className="w-3.5 h-3.5" />
                      </button>

                      {menuOpen && (
                        <div
                          onClick={(e) => e.stopPropagation()}
                          className="absolute right-0 top-7 z-30 w-44 rounded-xl border border-slate-700 bg-slate-900 shadow-xl py-1 text-xs text-slate-200"
                        >
                          {!item.is_dir && (
                            <button
                              type="button"
                              onClick={() => {
                                setRowMenuPath(null);
                                handleDownload(item);
                              }}
                              disabled={downloadingPath === item.path}
                              className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 disabled:opacity-50 cursor-pointer"
                            >
                              {downloadingPath === item.path ? (
                                <Loader2 className="w-3.5 h-3.5 animate-spin text-amber-400" />
                              ) : (
                                <Download className="w-3.5 h-3.5 text-sky-400" />
                              )}
                              流式下载到本地
                            </button>
                          )}
                          {onSendToTerminal && (
                            <button
                              type="button"
                              onClick={() => {
                                setRowMenuPath(null);
                                onSendToTerminal(`${shellQuote(item.path)} `);
                              }}
                              className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                            >
                              <ArrowLeftToLine className="w-3.5 h-3.5 text-emerald-400" /> 插入路径到终端
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => {
                              setRowMenuPath(null);
                              setModal({ type: 'rename', entry: item, draft: item.name, overwrite: false });
                            }}
                            className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                          >
                            <Pencil className="w-3.5 h-3.5 text-amber-400" /> 重命名
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setRowMenuPath(null);
                              setModal({ type: 'move', paths: [item.path], destDir: cwd, overwrite: false });
                            }}
                            className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                          >
                            <FolderInput className="w-3.5 h-3.5 text-sky-400" /> 移动到...
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setRowMenuPath(null);
                              setClipboard({ op: 'copy', paths: [item.path] });
                              pushToast({ type: 'info', title: `已复制 ${item.name}` });
                            }}
                            className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                          >
                            <Copy className="w-3.5 h-3.5 text-emerald-400" /> 复制
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setRowMenuPath(null);
                              setClipboard({ op: 'cut', paths: [item.path] });
                              pushToast({ type: 'info', title: `已剪切 ${item.name}` });
                            }}
                            className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                          >
                            <Scissors className="w-3.5 h-3.5 text-amber-300" /> 剪切
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setRowMenuPath(null);
                              openCompressModal([item.path]);
                            }}
                            className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                          >
                            <Archive className="w-3.5 h-3.5 text-violet-400" /> 打包为 ZIP
                          </button>
                          {isArchive && (
                            <button
                              type="button"
                              onClick={() => {
                                setRowMenuPath(null);
                                handleExtract(item);
                              }}
                              className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                            >
                              <FileArchive className="w-3.5 h-3.5 text-violet-400" /> 解压到当前目录
                            </button>
                          )}
                          {isScript && (
                            <button
                              type="button"
                              onClick={() => {
                                setRowMenuPath(null);
                                handleChmodExec(item);
                              }}
                              className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                            >
                              <ShieldCheck className="w-3.5 h-3.5 text-emerald-400" /> 设为可执行 (755)
                            </button>
                          )}
                          <button
                            type="button"
                            onClick={() => {
                              setRowMenuPath(null);
                              handleCopyPath(item.path);
                            }}
                            className="w-full text-left px-3 py-1.5 hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                          >
                            <Copy className="w-3.5 h-3.5 text-slate-400" /> 复制绝对路径
                          </button>
                          <div className="my-1 border-t border-slate-800" />
                          <button
                            type="button"
                            onClick={() => {
                              setRowMenuPath(null);
                              handleDeletePaths([item.path]);
                            }}
                            className="w-full text-left px-3 py-1.5 hover:bg-rose-500/15 text-rose-400 flex items-center gap-2 cursor-pointer"
                          >
                            <Trash2 className="w-3.5 h-3.5" /> 删除
                          </button>
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {compact && !actionsDisabled && (
        <div className="text-[11px] text-slate-500 border-t border-slate-200 dark:border-slate-800 pt-1.5 shrink-0">
          支持拖拽上传、多选批量移动/打包、点 "..." 重命名/剪切/复制/解压/授权
        </div>
      )}
    </div>
  );

  const editorPanel = editingPath && (
    <div
      className={
        compact
          ? 'fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4'
          : 'lg:col-span-6'
      }
    >
      <div
        className={`rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 flex flex-col space-y-3 ${
          compact ? 'w-full max-w-3xl h-[75vh] shadow-2xl' : 'h-full'
        }`}
      >
        <div className="flex items-center justify-between gap-2 shrink-0">
          <div className="min-w-0">
            <div className="text-xs text-slate-500">在线编辑</div>
            <div className="text-xs font-mono font-semibold truncate">{editingPath}</div>
          </div>
          <div className="flex items-center gap-2">
            <button
              onClick={handleSaveFile}
              disabled={savingFile || loadingFile}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold bg-emerald-500 hover:bg-emerald-400 text-slate-950 cursor-pointer"
            >
              {savingFile ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
              保存回传
            </button>
            <button
              onClick={() => setEditingPath(null)}
              className="p-1.5 rounded-lg text-xs text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              title="关闭编辑器"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {loadingFile ? (
          <div className="flex-1 flex items-center justify-center text-xs text-slate-400 py-16">
            <Loader2 className="w-4 h-4 animate-spin mr-2" /> 正在下载文件内容...
          </div>
        ) : (
          <textarea
            value={editorContent}
            onChange={(e) => setEditorContent(e.target.value)}
            rows={compact ? undefined : 22}
            spellCheck={false}
            className="w-full flex-1 rounded-xl border border-slate-300 dark:border-slate-800 bg-slate-950 text-slate-100 p-3 font-mono text-xs leading-relaxed resize-none"
          />
        )}
      </div>
    </div>
  );

  const actionModal = modal && (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4">
      <form
        onSubmit={submitModal}
        className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl"
      >
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-bold">
            {modal.type === 'rename' && `重命名: ${modal.entry.name}`}
            {modal.type === 'move' && `移动 ${modal.paths.length} 项到目标目录`}
            {modal.type === 'compress' && `打包 ${modal.paths.length} 项为 ZIP`}
            {modal.type === 'mkdir' && '新建文件夹'}
            {modal.type === 'newfile' && '新建空白文件'}
          </h3>
          <button
            type="button"
            onClick={() => setModal(null)}
            className="p-1 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {modal.type === 'rename' && (
          <div className="space-y-3 text-xs">
            <div>
              <label className="block text-slate-500 mb-1">新名称</label>
              <input
                autoFocus
                required
                value={modal.draft}
                onChange={(e) => setModal({ ...modal, draft: e.target.value })}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={modal.overwrite}
                onChange={(e) => setModal({ ...modal, overwrite: e.target.checked })}
                className="accent-amber-500"
              />
              <span>如目标名称已存在则强制覆盖</span>
            </label>
          </div>
        )}

        {modal.type === 'move' && (
          <div className="space-y-3 text-xs">
            <div>
              <label className="block text-slate-500 mb-1">目标目录绝对路径</label>
              <input
                autoFocus
                required
                value={modal.destDir}
                onChange={(e) => setModal({ ...modal, destDir: e.target.value })}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
              <div className="flex flex-wrap gap-1.5 mt-2">
                {['/content', parentDirOf(cwd), '/content/jasna-colab', '/content/drive/MyDrive'].map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => setModal({ ...modal, destDir: preset })}
                    className="px-2 py-0.5 rounded bg-slate-800 text-slate-300 hover:bg-slate-700 font-mono text-[11px] cursor-pointer"
                  >
                    {preset}
                  </button>
                ))}
              </div>
            </div>
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={modal.overwrite}
                onChange={(e) => setModal({ ...modal, overwrite: e.target.checked })}
                className="accent-amber-500"
              />
              <span>覆盖目标目录中已存在的同名文件</span>
            </label>
          </div>
        )}

        {modal.type === 'compress' && (
          <div className="space-y-2 text-xs">
            <label className="block text-slate-500">输出 ZIP 路径</label>
            <input
              autoFocus
              required
              value={modal.outputZip}
              onChange={(e) => setModal({ ...modal, outputZip: e.target.value })}
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
            />
          </div>
        )}

        {(modal.type === 'mkdir' || modal.type === 'newfile') && (
          <div className="space-y-2 text-xs">
            <label className="block text-slate-500">
              {modal.type === 'mkdir' ? '文件夹名称' : '文件名称（创建后自动打开编辑器）'}
            </label>
            <input
              autoFocus
              required
              value={modal.name}
              onChange={(e) => setModal({ ...modal, name: e.target.value })}
              placeholder={modal.type === 'mkdir' ? '例如 datasets' : '例如 run.sh'}
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
            />
          </div>
        )}

        <div className="flex justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={() => setModal(null)}
            className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 cursor-pointer"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={busyOp}
            className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer"
          >
            {busyOp ? '执行中...' : '确定'}
          </button>
        </div>
      </form>
    </div>
  );

  if (compact) {
    return (
      <>
        {browserCard}
        {editorPanel}
        {actionModal}
      </>
    );
  }

  return (
    <>
      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5">
        <div className={editingPath ? 'lg:col-span-6' : 'lg:col-span-12'}>{browserCard}</div>
        {editorPanel}
      </div>
      {actionModal}
    </>
  );
};
