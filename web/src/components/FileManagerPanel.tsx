import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Archive,
  ArrowLeftToLine,
  ArrowUp,
  CheckCircle2,
  ChevronRight,
  ClipboardCopy,
  ClipboardPaste,
  CloudUpload,
  Copy,
  Download,
  Eye,
  EyeOff,
  File as FileIcon,
  FileArchive,
  FileCode2,
  FilePlus,
  Film,
  Folder,
  FolderInput,
  FolderPlus,
  HardDrive,
  Loader2,
  MoreHorizontal,
  Pencil,
  RefreshCw,
  Save,
  Scissors,
  Search,
  ShieldCheck,
  Terminal,
  Trash2,
  Upload,
  X,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import { formatBytes } from '../constants/jasna';
import type { FileEntry, ManagedTask, SharedFileClipboard } from '../types';
import {
  buildFileJasnaTaskIndex,
  formatFileJasnaTaskTooltip,
  lookupFileJasnaTask,
  type FileJasnaTaskMatch,
} from '../utils/fileTaskMatch';
import { QuickDirBar } from './QuickDirBar';
import { useToast } from './Toast';
import { useConfirm } from './ui/ConfirmDialog';
import { FloatingMenu } from './ui/FloatingMenu';
import { CHECKBOX_CLASS, INPUT_SM_CLASS } from './ui/FormControls';
import { Modal } from './ui/Modal';
import { RemoteDirPicker, isMoveDestInvalid } from './RemoteDirPicker';
import {
  getBuiltinQuickDirs,
  loadCustomQuickDirs,
  loadDirHistory,
  recordDirHistory,
  type QuickDirItem,
} from '../utils/quickDirs';

export interface FileManagerPanelProps {
  session: string;
  sessionExists: boolean;
  defaultPath?: string;
  compact?: boolean;
  splitMode?: boolean;
  modalZIndexClass?: string;
  onSendToTerminal?: (text: string) => void;
  onUploadCountChange?: (activeCount: number) => void;
  externalRefreshToken?: number;
  onCwdChange?: (cwd: string) => void;
  rcloneTargetDir?: string;
  onRequestTransferToRclone?: (
    items: { path: string; name: string; is_dir: boolean }[],
    mode: 'quick_copy' | 'dialog'
  ) => void;
  sharedClipboard?: SharedFileClipboard | null;
  onSetSharedClipboard?: (clip: SharedFileClipboard | null) => void;
  onPasteFromRclone?: (destLocalDir: string) => void;
  onDropFromRclone?: (items: { path: string; name: string; is_dir: boolean }[], destLocalDir: string) => void;
  onCreateJasnaTask?: (paths: string[]) => void;
  managedTasks?: ManagedTask[];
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
  if (bytes === undefined || bytes === null) return '';
  return formatBytes(bytes);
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

function isVideoName(name: string): boolean {
  const low = name.toLowerCase();
  return (
    low.endsWith('.mp4') ||
    low.endsWith('.mkv') ||
    low.endsWith('.mov') ||
    low.endsWith('.avi') ||
    low.endsWith('.webm') ||
    low.endsWith('.ts') ||
    low.endsWith('.flv') ||
    low.endsWith('.m4v') ||
    low.endsWith('.wmv')
  );
}

const EDITABLE_TEXT_EXACT_NAMES = new Set([
  'readme',
  'license',
  'makefile',
  'dockerfile',
  '.env',
  '.gitignore',
  '.dockerignore',
  '.bashrc',
  '.zshrc',
  '.profile',
]);

const EDITABLE_TEXT_EXTS = new Set([
  'txt',
  'json',
  'jsonl',
  'ndjson',
  'jsonc',
  'srt',
  'ass',
  'ssa',
  'vtt',
  'lrc',
  'md',
  'markdown',
  'log',
  'csv',
  'tsv',
  'yaml',
  'yml',
  'toml',
  'ini',
  'conf',
  'cfg',
  'env',
  'properties',
  'xml',
  'sh',
  'bash',
  'zsh',
  'py',
  'js',
  'mjs',
  'cjs',
  'jsx',
  'tsx',
  'css',
  'html',
  'htm',
  'sql',
  'go',
  'rs',
  'swift',
  'c',
  'h',
  'cpp',
  'hpp',
  'java',
  'rb',
  'php',
]);

function isEditableTextFileName(name: string): boolean {
  const base = (name.split('/').pop() || name).trim().toLowerCase();
  if (!base) return false;
  if (EDITABLE_TEXT_EXACT_NAMES.has(base) || base.startsWith('.env.')) {
    return true;
  }
  const dotIdx = base.lastIndexOf('.');
  if (dotIdx < 0 || dotIdx === base.length - 1) return false;
  const ext = base.slice(dotIdx + 1);
  return EDITABLE_TEXT_EXTS.has(ext);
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
  splitMode = false,
  modalZIndexClass = 'z-50',
  onSendToTerminal,
  onUploadCountChange,
  externalRefreshToken = 0,
  onCwdChange,
  rcloneTargetDir,
  onRequestTransferToRclone,
  sharedClipboard,
  onSetSharedClipboard,
  onPasteFromRclone,
  onDropFromRclone,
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
        !compact && match.progress !== undefined && match.progress > 0 && match.progress < 100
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
  const [rowMenu, setRowMenu] = useState<{ item: FileEntry; anchorEl: HTMLButtonElement } | null>(null);
  const [modal, setModal] = useState<ModalAction | null>(null);

  const [editingPath, setEditingPath] = useState<string | null>(null);
  const [editorContent, setEditorContent] = useState('');
  const [loadingFile, setLoadingFile] = useState(false);
  const [savingFile, setSavingFile] = useState(false);
  const [downloadingPath, setDownloadingPath] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  const [draggingFromRclone, setDraggingFromRclone] = useState(false);
  const [uploads, setUploads] = useState<UploadTask[]>([]);
  const [customQuickDirs, setCustomQuickDirs] = useState<QuickDirItem[]>(() => loadCustomQuickDirs(session));
  const [dirHistory, setDirHistory] = useState<string[]>(() => loadDirHistory(session));
  const builtinQuickDirs = useMemo(() => {
    const extra = defaultPath ? [{ label: '节点目录', path: defaultPath }] : [];
    return getBuiltinQuickDirs(session, extra);
  }, [session, defaultPath]);

  const uploadChangeRef = useRef(onUploadCountChange);
  uploadChangeRef.current = onUploadCountChange;
  const onCwdChangeRef = useRef(onCwdChange);
  onCwdChangeRef.current = onCwdChange;
  const lastRefreshTokenRef = useRef(externalRefreshToken);

  useEffect(() => {
    setCustomQuickDirs(loadCustomQuickDirs(session));
    setDirHistory(loadDirHistory(session));
  }, [session]);

  useEffect(() => {
    const active = uploads.filter((u) => u.phase === 'uploading' || u.phase === 'syncing').length;
    uploadChangeRef.current?.(active);
  }, [uploads]);

  const rememberWorkingDir = (dirPath: string) => {
    if (!session || !dirPath) return;
    const excluded = [
      ...builtinQuickDirs.map((d) => d.path),
      ...customQuickDirs.map((d) => d.path),
    ];
    setDirHistory(recordDirHistory(session, dirPath, excluded));
  };

  const loadDir = async (targetSession = session, targetPath = cwd) => {
    if (!targetSession || !sessionExists) return;
    setLoading(true);
    setSelectedPaths([]);
    setRowMenu(null);
    try {
      const res = await api.listFiles(targetSession, targetPath, true);
      setCwd(res.path);
      onCwdChangeRef.current?.(res.path);
      setEntries(res.entries || []);
    } catch (err) {
      const detail = err instanceof Error ? err.message : String(err);
      if (targetPath && targetPath !== '/' && /not a directory|不是目录|ENOTDIR/i.test(detail)) {
        const parent = parentDirOf(targetPath);
        try {
          const fallbackRes = await api.listFiles(targetSession, parent, true);
          setCwd(fallbackRes.path);
          onCwdChangeRef.current?.(fallbackRes.path);
          setEntries(fallbackRes.entries || []);
          pushToast({
            type: 'info',
            title: '目标为挂载文件，已定位至上级目录',
            detail: `${targetPath} → ${fallbackRes.path}`,
          });
          return;
        } catch (fallbackErr) {
          pushToast({
            type: 'error',
            title: '读取目录失败',
            detail: fallbackErr instanceof Error ? fallbackErr.message : String(fallbackErr),
          });
          return;
        }
      }
      pushToast({ type: 'error', title: '读取目录失败', detail });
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

  useEffect(() => {
    if (externalRefreshToken !== lastRefreshTokenRef.current) {
      lastRefreshTokenRef.current = externalRefreshToken;
      if (session && sessionExists) {
        void loadDir(session, cwd);
      }
    }
  }, [externalRefreshToken, session, sessionExists, cwd]);

  const openFileEditor = async (remotePath: string) => {
    if (!session || !sessionExists) return;
    const fileName = remotePath.split('/').pop() || remotePath;
    if (!isEditableTextFileName(fileName)) {
      pushToast({
        type: 'info',
        title: '该文件不支持在线打开',
        detail: '仅支持 txt / json / srt 等常见文本格式在线编辑，请使用下载功能获取文件。',
      });
      return;
    }
    setLoadingFile(true);
    setEditingPath(remotePath);
    try {
      const res = await api.readFile(session, remotePath);
      setEditorContent(res.content);
      rememberWorkingDir(parentDirOf(remotePath));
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
      rememberWorkingDir(targetDir);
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
      rememberWorkingDir(cwd);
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
    const ok = await confirm({
      title: paths.length === 1 ? '删除远程文件 / 目录' : `批量删除 ${paths.length} 项`,
      description: msg,
      confirmLabel: '确认删除',
      tone: 'danger',
    });
    if (!ok) return;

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
      rememberWorkingDir(cwd);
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

  const handleCopyPath = async (p: string) => {
    const ok = await copyTextToClipboard(p);
    if (ok) {
      rememberWorkingDir(cwd);
      pushToast({ type: 'success', title: '已复制远端路径', detail: p });
    } else {
      pushToast({ type: 'error', title: '复制失败' });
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
      rememberWorkingDir(cwd);
      if (orderedPaths.length === 1) {
        pushToast({ type: 'success', title: '已复制远端路径', detail: orderedPaths[0] });
      } else {
        pushToast({
          type: 'success',
          title: `已复制 ${orderedPaths.length} 条远端路径`,
          detail: `${orderedPaths[0]} 等 ${orderedPaths.length} 项（换行分隔）`,
        });
      }
    } else {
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
      rememberWorkingDir(cwd);
      const isDirArchive = st.is_dir || item.is_dir;
      const downloadName = isDirArchive ? `${item.name}.zip` : item.name;
      if (isDirArchive) {
        pushToast({
          type: 'success',
          title: `正在打包并下载 ${downloadName}`,
          detail: '已在后台临时打包 ZIP 并开始流式下载，完成后将自动清理临时文件',
        });
      } else {
        pushToast({
          type: 'success',
          title: `开始${st.stream_via_ssh ? '流式直连' : ''}下载 ${item.name} (${formatSize(st.size)})`,
          detail: st.stream_via_ssh
            ? '已在浏览器启动直连二进制流下载，请查看浏览器下载栏实时速度与进度'
            : '正在通过标准通道准备下载；大文件建议在设置生成 SSH 密钥以启用秒级流式下载',
        });
      }
      const a = document.createElement('a');
      a.href = api.downloadFileUrl(session, item.path, isDirArchive);
      a.download = downloadName;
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
        rememberWorkingDir(cwd);
        pushToast({ type: 'success', title: `已重命名为 ${modal.draft.trim()}` });
      } else if (modal.type === 'move') {
        const dest = modal.destDir.trim();
        if (!dest || isMoveDestInvalid(dest, modal.paths)) {
          pushToast({ type: 'error', title: '目标目录无效', detail: '不能将文件夹移动到其自身或子目录中' });
          setBusyOp(false);
          return;
        }
        const res = await api.moveFiles(session, {
          sources: modal.paths,
          dest_dir: dest,
          overwrite: modal.overwrite,
        });
        rememberWorkingDir(dest);
        pushToast({ type: 'success', title: `已移动 ${res.paths.length} 项到 ${dest}` });
      } else if (modal.type === 'compress') {
        const out = await api.compressFiles(session, modal.paths, modal.outputZip.trim());
        rememberWorkingDir(cwd);
        pushToast({ type: 'success', title: '打包完成', detail: out.output_path });
      } else if (modal.type === 'mkdir') {
        const target = `${cwd.replace(/\/$/, '')}/${modal.name.trim()}`;
        await api.makeDir(session, target);
        rememberWorkingDir(cwd);
        pushToast({ type: 'success', title: `已创建目录 ${modal.name.trim()}` });
      } else if (modal.type === 'newfile') {
        const target = `${cwd.replace(/\/$/, '')}/${modal.name.trim()}`;
        await api.writeFile(session, target, '');
        rememberWorkingDir(cwd);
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

  const selectedItemsForTransfer = useMemo(
    () =>
      entries
        .filter((e) => selectedPaths.includes(e.path))
        .map((e) => ({ path: e.path, name: e.name, is_dir: e.is_dir })),
    [entries, selectedPaths]
  );

  const selectedVideoPaths = useMemo(() => {
    if (selectedPaths.length === 0) return [];
    const selectedSet = new Set(selectedPaths);
    const ordered: string[] = [];
    const seen = new Set<string>();
    for (const e of filteredEntries) {
      if (!e.is_dir && isVideoName(e.name) && selectedSet.has(e.path) && !seen.has(e.path)) {
        seen.add(e.path);
        ordered.push(e.path);
      }
    }
    for (const e of entries) {
      if (!e.is_dir && isVideoName(e.name) && selectedSet.has(e.path) && !seen.has(e.path)) {
        seen.add(e.path);
        ordered.push(e.path);
      }
    }
    return ordered;
  }, [filteredEntries, entries, selectedPaths]);

  const setLocalClipboardItems = (op: 'copy' | 'cut', items: FileEntry[]) => {
    const paths = items.map((e) => e.path);
    setClipboard({ op, paths });
    onSetSharedClipboard?.({
      source: 'local',
      op,
      sourceDir: cwd,
      items: items.map((e) => ({ path: e.path, name: e.name, is_dir: e.is_dir })),
    });
  };

  const browserCard = (
    <div
      onDragOver={(e) => {
        if (actionsDisabled) return;
        const hasCrossPane = e.dataTransfer.types.includes('application/x-jasna-transfer');
        if (hasCrossPane && onDropFromRclone) {
          e.preventDefault();
          e.dataTransfer.dropEffect = 'copy';
          setDraggingFromRclone(true);
          setDragging(false);
          return;
        }
        e.preventDefault();
        setDragging(true);
        setDraggingFromRclone(false);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setDragging(false);
          setDraggingFromRclone(false);
        }
      }}
      onDrop={(e) => {
        e.preventDefault();
        setDragging(false);
        setDraggingFromRclone(false);
        if (actionsDisabled) return;
        const rawTransfer = e.dataTransfer.getData('application/x-jasna-transfer');
        if (rawTransfer && onDropFromRclone) {
          try {
            const parsed = JSON.parse(rawTransfer) as {
              source?: string;
              items?: { path: string; name: string; is_dir: boolean }[];
            };
            if (parsed.source === 'rclone' && Array.isArray(parsed.items) && parsed.items.length > 0) {
              rememberWorkingDir(cwd);
              onDropFromRclone(parsed.items, cwd);
              return;
            }
          } catch {
            // ignore invalid payload
          }
        }
        if (e.dataTransfer.files.length) {
          handleUpload(e.dataTransfer.files);
        }
      }}
      className={`rounded-2xl border bg-white dark:bg-slate-900/70 flex flex-col min-h-0 transition-colors ${
        compact ? 'h-full p-3 space-y-2' : splitMode ? 'p-3.5 space-y-2.5 h-full' : 'p-4 space-y-3'
      } ${
        draggingFromRclone
          ? 'border-sky-500 ring-2 ring-sky-500/25 bg-sky-500/5'
          : dragging
          ? 'border-amber-500 bg-amber-500/5'
          : 'border-slate-200 dark:border-slate-800'
      }`}
    >
      {!compact && onRequestTransferToRclone && (
        <div className="flex flex-wrap items-center justify-between gap-2 pb-2 border-b border-slate-200/80 dark:border-slate-800/80 shrink-0">
          <div className="flex items-center gap-2 text-xs font-semibold">
            <HardDrive className="w-4 h-4 text-amber-500" />
            <span>节点本地文件</span>
            <span className="font-mono text-[11px] px-1.5 py-0.5 rounded bg-amber-500/10 text-amber-600 dark:text-amber-300 truncate max-w-[200px]">
              {cwd}
            </span>
          </div>
          {rcloneTargetDir && (
            <span className="text-[11px] text-slate-400 font-mono truncate max-w-[220px]" title={`对侧云盘目录: ${rcloneTargetDir}`}>
              对侧云盘: {rcloneTargetDir}
            </span>
          )}
        </div>
      )}

      {draggingFromRclone && (
        <div className="rounded-xl border border-dashed border-sky-500 bg-sky-500/10 px-3 py-2 text-xs text-sky-600 dark:text-sky-300 font-medium text-center shrink-0">
          释放以从云盘复制到本地目录 <span className="font-mono">{cwd}</span>
        </div>
      )}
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
              onClick={() => {
                rememberWorkingDir(cwd);
                onSendToTerminal(`cd ${shellQuote(cwd)}\n`);
              }}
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
      {!compact && sessionExists && (
        <div className="pb-2 border-b border-slate-200 dark:border-slate-800 shrink-0">
          <QuickDirBar
            session={session}
            currentPath={cwd}
            builtinDirs={builtinQuickDirs}
            customDirs={customQuickDirs}
            onCustomDirsChange={setCustomQuickDirs}
            dirHistory={dirHistory}
            onDirHistoryChange={setDirHistory}
            onSelectDir={(path) => void loadDir(session, path)}
            disabled={actionsDisabled}
          />
        </div>
      )}

      {/* Clipboard Bar (local or cross-pane from rclone) */}
      {sharedClipboard && sharedClipboard.source === 'rclone' && onPasteFromRclone && (
        <div className="rounded-xl border border-sky-500/35 bg-sky-500/10 px-3 py-1.5 flex flex-wrap items-center justify-between gap-2 text-xs shrink-0">
          <span className="text-sky-700 dark:text-sky-300">
            已从云盘{sharedClipboard.op === 'cut' ? '剪切' : '复制'} {sharedClipboard.items.length} 项 → 可直接粘贴到此本地目录
          </span>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => {
                rememberWorkingDir(cwd);
                onPasteFromRclone(cwd);
              }}
              disabled={busyOp || actionsDisabled}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-sky-500 hover:bg-sky-400 text-slate-950 font-semibold cursor-pointer"
            >
              <ClipboardPaste className="w-3.5 h-3.5" /> 粘贴到此处
            </button>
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

      {clipboard && (
        <div className="rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-1.5 flex flex-wrap items-center justify-between gap-2 text-xs shrink-0">
          <span className="text-amber-700 dark:text-amber-300">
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
              onClick={() => {
                setClipboard(null);
                if (sharedClipboard?.source === 'local') {
                  onSetSharedClipboard?.(null);
                }
              }}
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
          <span className="text-sky-600 dark:text-sky-300 font-medium">已选 {selectedPaths.length} 项</span>
          <div className="flex flex-wrap items-center gap-1.5">
            {onCreateJasnaTask && selectedVideoPaths.length > 0 && (
              <button
                type="button"
                onClick={() => onCreateJasnaTask(selectedVideoPaths)}
                title="使用已选视频文件创建 Jasna 修复任务"
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer"
              >
                <Film className="w-3 h-3" /> 创建任务 ({selectedVideoPaths.length})
              </button>
            )}
            {onRequestTransferToRclone && (
              <>
                <button
                  type="button"
                  onClick={() => {
                    rememberWorkingDir(cwd);
                    onRequestTransferToRclone(
                      selectedItemsForTransfer,
                      rcloneTargetDir ? 'quick_copy' : 'dialog'
                    );
                  }}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer"
                >
                  <CloudUpload className="w-3 h-3" /> 复制到云盘
                </button>
                <button
                  type="button"
                  onClick={() => {
                    rememberWorkingDir(cwd);
                    onRequestTransferToRclone(selectedItemsForTransfer, 'dialog');
                  }}
                  className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30 hover:bg-emerald-500/25 cursor-pointer"
                >
                  传云盘选项...
                </button>
              </>
            )}
            <button
              type="button"
              onClick={() => void handleCopySelectedPaths()}
              title="复制已选路径（多选换行分隔）"
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-sky-500/15 text-sky-700 dark:text-sky-300 border border-sky-500/30 hover:bg-sky-500/25 cursor-pointer"
            >
              <ClipboardCopy className="w-3 h-3" /> 复制路径
            </button>
            <button
              onClick={() => {
                const picked = entries.filter((e) => selectedPaths.includes(e.path));
                setLocalClipboardItems('copy', picked);
                pushToast({ type: 'info', title: `已复制 ${selectedPaths.length} 项到剪贴板` });
              }}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
            >
              <Copy className="w-3 h-3" /> 复制
            </button>
            <button
              onClick={() => {
                const picked = entries.filter((e) => selectedPaths.includes(e.path));
                setLocalClipboardItems('cut', picked);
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
      <div className={`flex-1 min-h-0 overflow-y-auto ${splitMode ? 'max-h-[56vh]' : ''}`}>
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
              const isVideo = !item.is_dir && isVideoName(item.name);
              const canOpenText = !item.is_dir && isEditableTextFileName(item.name);
              const menuOpen = rowMenu?.item.path === item.path;
              const taskMatch = lookupFileJasnaTask(taskIndex, item, 'local');
              const isTaskLocked = taskMatch?.status === 'running' || taskMatch?.status === 'queued';

              return (
                <div
                  key={item.path}
                  draggable={!actionsDisabled && Boolean(onRequestTransferToRclone)}
                  onDragStart={(e) => {
                    const dragItems =
                      checked && selectedItemsForTransfer.length > 0
                        ? selectedItemsForTransfer
                        : [{ path: item.path, name: item.name, is_dir: item.is_dir }];
                    e.dataTransfer.setData(
                      'application/x-jasna-transfer',
                      JSON.stringify({ source: 'local', items: dragItems })
                    );
                    e.dataTransfer.effectAllowed = 'copy';
                  }}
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
                    {item.is_dir || canOpenText ? (
                      <button
                        type="button"
                        onClick={() => (item.is_dir ? loadDir(session, item.path) : openFileEditor(item.path))}
                        title={item.is_dir ? '进入目录' : '点击在线查看/编辑文本'}
                        className="flex items-center gap-2 min-w-0 text-left flex-1 py-0.5 cursor-pointer"
                      >
                        {item.is_dir ? (
                          <Folder className="w-4 h-4 text-amber-400 shrink-0" />
                        ) : (
                          <FileCode2 className="w-4 h-4 text-sky-400 shrink-0" />
                        )}
                        <span className="font-mono truncate">{item.name}</span>
                        {renderTaskStatusBadge(taskMatch)}
                      </button>
                    ) : (
                      <div
                        title="仅支持常见文本格式在线打开，请点击右侧下载按钮下载"
                        className="flex items-center gap-2 min-w-0 text-left flex-1 py-0.5 cursor-default select-text"
                      >
                        {isArchive ? (
                          <FileArchive className="w-4 h-4 text-violet-400 shrink-0" />
                        ) : isVideo ? (
                          <Film className="w-4 h-4 text-emerald-400 shrink-0" />
                        ) : (
                          <FileIcon className="w-4 h-4 text-slate-400 shrink-0" />
                        )}
                        <span className="font-mono truncate">{item.name}</span>
                        {renderTaskStatusBadge(taskMatch)}
                      </div>
                    )}
                  </div>

                  <div className="flex items-center gap-2 shrink-0 text-slate-500">
                    {!compact && item.mod_time && (
                      <span className="font-mono text-[11px] hidden md:inline">{item.mod_time}</span>
                    )}
                    {!item.is_dir && item.size !== undefined && (
                      <span className="font-mono text-[11px]">{formatSize(item.size)}</span>
                    )}

                    <div className="flex items-center gap-0.5">
                      {onCreateJasnaTask && isVideo && (
                        <button
                          type="button"
                          disabled={isTaskLocked}
                          onClick={() => onCreateJasnaTask([item.path])}
                          title={
                            taskMatch?.status === 'running'
                              ? '当前视频正在修复中，无需重复创建'
                              : taskMatch?.status === 'queued'
                              ? '当前视频已在等待队列中，无需重复创建'
                              : taskMatch?.status === 'completed'
                              ? '此视频已完成修复，点击可重新创建 Jasna 任务'
                              : '使用此视频创建 Jasna 任务'
                          }
                          className={`inline-flex items-center justify-center p-1 rounded-lg ${
                            isTaskLocked
                              ? 'text-slate-400 dark:text-slate-600 opacity-40 cursor-not-allowed'
                              : 'hover:bg-amber-500/15 text-amber-500 cursor-pointer'
                          }`}
                        >
                          <Film className="w-3.5 h-3.5" />
                        </button>
                      )}
                      {onRequestTransferToRclone && (
                        <button
                          type="button"
                          onClick={() => {
                            rememberWorkingDir(cwd);
                            onRequestTransferToRclone(
                              [{ path: item.path, name: item.name, is_dir: item.is_dir }],
                              rcloneTargetDir ? 'quick_copy' : 'dialog'
                            );
                          }}
                          title={rcloneTargetDir ? `复制到云盘 (${rcloneTargetDir})` : '复制到 rclone 云盘...'}
                          className="p-1 rounded-lg hover:bg-emerald-500/15 text-emerald-500 cursor-pointer"
                        >
                          <CloudUpload className="w-3.5 h-3.5" />
                        </button>
                      )}
                      {onSendToTerminal && (
                        <button
                          type="button"
                          onClick={() => onSendToTerminal(`${shellQuote(item.path)} `)}
                          title={`插入路径到终端: ${item.path}`}
                          className="inline-flex items-center justify-center p-1 rounded-lg hover:bg-emerald-500/15 text-emerald-400 cursor-pointer"
                        >
                          <ArrowLeftToLine className="w-3.5 h-3.5" />
                        </button>
                      )}

                      <button
                        type="button"
                        onClick={() => handleDownload(item)}
                        disabled={downloadingPath === item.path}
                        title={
                          item.is_dir
                            ? '打包为 ZIP 并下载'
                            : canOpenText
                            ? '流式下载到本地'
                            : '该文件不支持在线打开，点击下载到本地'
                        }
                        className="inline-flex items-center justify-center p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-600 dark:text-slate-300 disabled:opacity-50 cursor-pointer"
                      >
                        {downloadingPath === item.path ? (
                          <Loader2 className="w-3.5 h-3.5 animate-spin text-amber-400" />
                        ) : (
                          <Download className="w-3.5 h-3.5" />
                        )}
                      </button>

                      <button
                        type="button"
                        onClick={() => void handleCopyPath(item.path)}
                        title="复制路径"
                        className="inline-flex items-center justify-center p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-600 dark:text-slate-300 cursor-pointer"
                      >
                        <ClipboardCopy className="w-3.5 h-3.5" />
                      </button>

                      <button
                        type="button"
                        onClick={() => handleDeletePaths([item.path])}
                        title="删除"
                        className="inline-flex items-center justify-center p-1 rounded-lg hover:bg-rose-500/20 text-rose-400 cursor-pointer"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>

                      <button
                        type="button"
                        aria-haspopup="menu"
                        aria-expanded={menuOpen}
                        onClick={(e) => {
                          e.stopPropagation();
                          const btn = e.currentTarget;
                          setRowMenu((prev) =>
                            prev?.item.path === item.path ? null : { item, anchorEl: btn }
                          );
                        }}
                        title="更多操作"
                        className={`p-1 rounded-lg hover:bg-slate-200 dark:hover:bg-slate-700 cursor-pointer ${
                          menuOpen ? 'bg-slate-200 dark:bg-slate-700 text-slate-800 dark:text-slate-100' : 'text-slate-400'
                        }`}
                      >
                        <MoreHorizontal className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      <FloatingMenu
        open={rowMenu !== null}
        anchorEl={rowMenu?.anchorEl ?? null}
        onClose={() => setRowMenu(null)}
        widthClass="w-48"
        zIndexClass="z-[95]"
      >
        {rowMenu && (() => {
          const item = rowMenu.item;
          const isArchive = !item.is_dir && isArchiveName(item.name);
          const isScript = !item.is_dir && isScriptName(item.name);
          return (
            <>
              {onRequestTransferToRclone && rcloneTargetDir && (
                <button
                  type="button"
                  onClick={() => {
                    setRowMenu(null);
                    rememberWorkingDir(cwd);
                    onRequestTransferToRclone(
                      [{ path: item.path, name: item.name, is_dir: item.is_dir }],
                      'dialog'
                    );
                  }}
                  className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                >
                  <CloudUpload className="w-3.5 h-3.5 text-emerald-500 dark:text-emerald-400" /> 选择目标传输到云盘...
                </button>
              )}
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  setModal({ type: 'rename', entry: item, draft: item.name, overwrite: false });
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <Pencil className="w-3.5 h-3.5 text-amber-500 dark:text-amber-400" /> 重命名
              </button>
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  setModal({ type: 'move', paths: [item.path], destDir: cwd, overwrite: false });
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <FolderInput className="w-3.5 h-3.5 text-sky-500 dark:text-sky-400" /> 移动到...
              </button>
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  setLocalClipboardItems('copy', [item]);
                  pushToast({ type: 'info', title: `已复制 ${item.name}` });
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <Copy className="w-3.5 h-3.5 text-emerald-500 dark:text-emerald-400" /> 复制
              </button>
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  setLocalClipboardItems('cut', [item]);
                  pushToast({ type: 'info', title: `已剪切 ${item.name}` });
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <Scissors className="w-3.5 h-3.5 text-amber-500 dark:text-amber-300" /> 剪切
              </button>
              <button
                type="button"
                onClick={() => {
                  setRowMenu(null);
                  openCompressModal([item.path]);
                }}
                className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
              >
                <Archive className="w-3.5 h-3.5 text-violet-500 dark:text-violet-400" /> 打包为 ZIP（远程）
              </button>
              {isArchive && (
                <button
                  type="button"
                  onClick={() => {
                    setRowMenu(null);
                    handleExtract(item);
                  }}
                  className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                >
                  <FileArchive className="w-3.5 h-3.5 text-violet-500 dark:text-violet-400" /> 解压到当前目录
                </button>
              )}
              {isScript && (
                <button
                  type="button"
                  onClick={() => {
                    setRowMenu(null);
                    handleChmodExec(item);
                  }}
                  className="w-full text-left px-3 py-1.5 hover:bg-slate-100 dark:hover:bg-slate-800 flex items-center gap-2 cursor-pointer"
                >
                  <ShieldCheck className="w-3.5 h-3.5 text-emerald-500 dark:text-emerald-400" /> 设为可执行 (755)
                </button>
              )}
            </>
          );
        })()}
      </FloatingMenu>

      {compact && !actionsDisabled && (
        <div className="text-[11px] text-slate-500 border-t border-slate-200 dark:border-slate-800 pt-1.5 shrink-0">
          支持拖拽上传、多选批量移动/打包、点 "..." 重命名/剪切/复制/解压/授权
        </div>
      )}
    </div>
  );

  const editorContentBody = (
    <>
      {loadingFile ? (
        <div className="flex-1 flex items-center justify-center text-xs text-slate-400 py-16">
          <Loader2 className="w-4 h-4 animate-spin mr-2" /> 正在下载文件内容...
        </div>
      ) : (
        <textarea
          value={editorContent}
          onChange={(e) => setEditorContent(e.target.value)}
          rows={compact ? 18 : 22}
          spellCheck={false}
          className="w-full flex-1 rounded-xl border border-slate-300 dark:border-slate-800 bg-slate-950 text-slate-100 p-3 font-mono text-xs leading-relaxed resize-none"
        />
      )}
    </>
  );

  const editorPanel = editingPath && (
    compact || splitMode ? (
      <Modal
        open={Boolean(editingPath)}
        onClose={() => setEditingPath(null)}
        title="在线编辑"
        subtitle={<span className="font-mono">{editingPath}</span>}
        maxWidth="6xl"
        zIndexClass={modalZIndexClass}
        headerExtra={
          <button
            type="button"
            onClick={handleSaveFile}
            disabled={savingFile || loadingFile}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold bg-emerald-500 hover:bg-emerald-400 text-slate-950 cursor-pointer disabled:opacity-50"
          >
            {savingFile ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
            保存回传
          </button>
        }
      >
        {editorContentBody}
      </Modal>
    ) : (
      <div className="lg:col-span-6">
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 flex flex-col space-y-3 h-full">
          <div className="flex items-center justify-between gap-2 shrink-0">
            <div className="min-w-0">
              <div className="text-xs text-slate-500">在线编辑</div>
              <div className="text-xs font-mono font-semibold truncate">{editingPath}</div>
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={handleSaveFile}
                disabled={savingFile || loadingFile}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold bg-emerald-500 hover:bg-emerald-400 text-slate-950 cursor-pointer disabled:opacity-50"
              >
                {savingFile ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
                保存回传
              </button>
              <button
                type="button"
                onClick={() => setEditingPath(null)}
                className="p-1.5 rounded-lg text-xs text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                title="关闭编辑器"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
          </div>
          {editorContentBody}
        </div>
      </div>
    )
  );

  const movePresets = Array.from(
    new Set([cwd, parentDirOf(cwd), ...builtinQuickDirs.map((q) => q.path), ...customQuickDirs.map((q) => q.path)].filter(Boolean))
  ).slice(0, 6);

  const actionModal = (
    <Modal
      open={modal !== null}
      onClose={() => setModal(null)}
      busy={busyOp}
      maxWidth={modal?.type === 'move' ? 'xl' : 'lg'}
      zIndexClass={modalZIndexClass}
      title={
        modal?.type === 'rename'
          ? `重命名: ${modal.entry.name}`
          : modal?.type === 'move'
          ? `移动 ${modal.paths.length} 项到目标目录`
          : modal?.type === 'compress'
          ? `打包 ${modal.paths.length} 项为 ZIP`
          : modal?.type === 'mkdir'
          ? '新建文件夹'
          : '新建空白文件'
      }
    >
      {modal && (
        <form onSubmit={submitModal} className="space-y-4">
          {modal.type === 'rename' && (
            <div className="space-y-3 text-xs">
              <div>
                <label className="block text-slate-500 dark:text-slate-400 mb-1">新名称</label>
                <input
                  autoFocus
                  required
                  value={modal.draft}
                  onChange={(e) => setModal({ ...modal, draft: e.target.value })}
                  className={`${INPUT_SM_CLASS} font-mono`}
                />
              </div>
              <label className="inline-flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  checked={modal.overwrite}
                  onChange={(e) => setModal({ ...modal, overwrite: e.target.checked })}
                  className={CHECKBOX_CLASS}
                />
                <span>如目标名称已存在则强制覆盖</span>
              </label>
            </div>
          )}

          {modal.type === 'move' && (
            <div className="space-y-3 text-xs">
              <RemoteDirPicker
                session={session}
                value={modal.destDir}
                onChange={(nextDir) =>
                  setModal((prev) => (prev && prev.type === 'move' ? { ...prev, destDir: nextDir } : prev))
                }
                excludedPaths={modal.paths}
                presets={movePresets}
                disabled={busyOp}
              />
              <label className="inline-flex items-center gap-2 cursor-pointer">
                <input
                  type="checkbox"
                  checked={modal.overwrite}
                  onChange={(e) => setModal({ ...modal, overwrite: e.target.checked })}
                  className={CHECKBOX_CLASS}
                />
                <span>覆盖目标目录中已存在的同名文件</span>
              </label>
            </div>
          )}

          {modal.type === 'compress' && (
            <div className="space-y-2 text-xs">
              <label className="block text-slate-500 dark:text-slate-400">输出 ZIP 路径</label>
              <input
                autoFocus
                required
                value={modal.outputZip}
                onChange={(e) => setModal({ ...modal, outputZip: e.target.value })}
                className={`${INPUT_SM_CLASS} font-mono`}
              />
            </div>
          )}

          {(modal.type === 'mkdir' || modal.type === 'newfile') && (
            <div className="space-y-2 text-xs">
              <label className="block text-slate-500 dark:text-slate-400">
                {modal.type === 'mkdir' ? '文件夹名称' : '文件名称（创建后自动打开编辑器）'}
              </label>
              <input
                autoFocus
                required
                value={modal.name}
                onChange={(e) => setModal({ ...modal, name: e.target.value })}
                placeholder={modal.type === 'mkdir' ? '例如 datasets' : '例如 run.sh'}
                className={`${INPUT_SM_CLASS} font-mono`}
              />
            </div>
          )}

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
              disabled={
                busyOp ||
                (modal.type === 'move' &&
                  (!modal.destDir.trim() || isMoveDestInvalid(modal.destDir, modal.paths)))
              }
              className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
            >
              {busyOp ? '执行中...' : '确定'}
            </button>
          </div>
        </form>
      )}
    </Modal>
  );

  if (compact || splitMode) {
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
