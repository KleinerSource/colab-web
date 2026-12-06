import React, { useState } from 'react';
import { History, Plus, Star, Trash2, X } from 'lucide-react';
import {
  addCustomQuickDir,
  clearDirHistory,
  formatCompactDirPath,
  normalizeQuickDirPath,
  removeCustomQuickDir,
  removeDirHistoryItem,
  type QuickDirItem,
} from '../utils/quickDirs';
import { useToast } from './Toast';

export interface QuickDirBarProps {
  session: string;
  currentPath: string;
  draftPath?: string;
  builtinDirs: QuickDirItem[];
  customDirs: QuickDirItem[];
  onCustomDirsChange: (next: QuickDirItem[]) => void;
  dirHistory: string[];
  onDirHistoryChange: (next: string[]) => void;
  onSelectDir: (path: string) => void;
  disabled?: boolean;
}

export const QuickDirBar: React.FC<QuickDirBarProps> = ({
  session,
  currentPath,
  draftPath,
  builtinDirs,
  customDirs,
  onCustomDirsChange,
  dirHistory,
  onDirHistoryChange,
  onSelectDir,
  disabled = false,
}) => {
  const { pushToast } = useToast();
  const [addingQuickDir, setAddingQuickDir] = useState(false);
  const [newQuickPath, setNewQuickPath] = useState('');
  const [newQuickLabel, setNewQuickLabel] = useState('');

  const normalizedCwd = normalizeQuickDirPath(currentPath);
  const isCurrentPinned = Boolean(normalizedCwd && customDirs.some((q) => q.path === normalizedCwd));

  const excludedHistoryPaths = new Set<string>(['/', '~']);
  for (const d of builtinDirs) {
    const n = normalizeQuickDirPath(d.path);
    if (n) excludedHistoryPaths.add(n);
  }
  for (const d of customDirs) {
    const n = normalizeQuickDirPath(d.path);
    if (n) excludedHistoryPaths.add(n);
  }
  const visibleHistory = dirHistory.filter((hp) => {
    const n = normalizeQuickDirPath(hp);
    return Boolean(n && !excludedHistoryPaths.has(n));
  });

  const handleTogglePinCurrent = () => {
    if (!normalizedCwd) return;
    if (isCurrentPinned) {
      onCustomDirsChange(removeCustomQuickDir(session, normalizedCwd));
    } else {
      onCustomDirsChange(addCustomQuickDir(session, normalizedCwd));
    }
  };

  const handleAddSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const norm = normalizeQuickDirPath(newQuickPath);
    if (!norm) {
      pushToast({ type: 'error', title: '路径必须以 / 或 ~ 开头' });
      return;
    }
    onCustomDirsChange(addCustomQuickDir(session, norm, newQuickLabel));
    setAddingQuickDir(false);
    setNewQuickPath('');
    setNewQuickLabel('');
  };

  return (
    <div className="space-y-1.5 text-[11px]">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-slate-500 dark:text-slate-400 mr-0.5">快捷目录:</span>
        {builtinDirs.map((q) => (
          <button
            key={`builtin-${q.path}`}
            type="button"
            disabled={disabled}
            title={q.path}
            onClick={() => onSelectDir(q.path)}
            className={`px-2 py-0.5 rounded-lg border cursor-pointer disabled:opacity-40 transition-colors ${
              normalizedCwd === q.path
                ? 'border-amber-500/50 bg-amber-500/15 text-amber-600 dark:text-amber-400 font-medium'
                : 'border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800'
            }`}
          >
            {q.label}
          </button>
        ))}

        {customDirs.map((q) => (
          <div
            key={`custom-${q.path}`}
            className={`inline-flex items-center rounded-lg border transition-colors ${
              normalizedCwd === q.path
                ? 'border-amber-500/60 bg-amber-500/15 text-amber-600 dark:text-amber-400'
                : 'border-sky-500/35 bg-sky-500/10 text-sky-700 dark:text-sky-300'
            }`}
          >
            <button
              type="button"
              disabled={disabled}
              title={`自定义快捷目录: ${q.path}`}
              onClick={() => onSelectDir(q.path)}
              className="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 cursor-pointer disabled:opacity-40"
            >
              <Star className="w-2.5 h-2.5 fill-current" />
              <span>{q.label}</span>
            </button>
            <button
              type="button"
              title={`移除快捷目录 ${q.path}`}
              onClick={() => onCustomDirsChange(removeCustomQuickDir(session, q.path))}
              className="pr-1.5 pl-0.5 py-0.5 text-slate-400 hover:text-rose-500 cursor-pointer"
            >
              <X className="w-2.5 h-2.5" />
            </button>
          </div>
        ))}

        <button
          type="button"
          disabled={disabled || !normalizedCwd}
          onClick={handleTogglePinCurrent}
          title={isCurrentPinned ? '从快捷目录移除当前目录' : '收藏当前目录到快捷目录'}
          className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border cursor-pointer disabled:opacity-40 ${
            isCurrentPinned
              ? 'border-amber-500/50 bg-amber-500/15 text-amber-600 dark:text-amber-400'
              : 'border-slate-300 dark:border-slate-700 text-slate-500 hover:text-amber-600 dark:hover:text-amber-400 hover:border-amber-500/40'
          }`}
        >
          <Star className={`w-2.5 h-2.5 ${isCurrentPinned ? 'fill-current' : ''}`} />
          {isCurrentPinned ? '已收藏' : '收藏当前'}
        </button>

        <button
          type="button"
          onClick={() => {
            setAddingQuickDir((v) => {
              const next = !v;
              if (next) {
                setNewQuickPath(draftPath || currentPath);
                setNewQuickLabel('');
              }
              return next;
            });
          }}
          className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border border-dashed border-slate-400 dark:border-slate-600 text-slate-600 dark:text-slate-300 hover:border-sky-500/50 hover:text-sky-600 dark:hover:text-sky-400 cursor-pointer"
        >
          <Plus className="w-2.5 h-2.5" /> 添加目录
        </button>
      </div>

      {addingQuickDir && (
        <form onSubmit={handleAddSubmit} className="flex flex-wrap items-center gap-1.5">
          <input
            value={newQuickPath}
            onChange={(e) => setNewQuickPath(e.target.value)}
            placeholder="输入目录路径，如 /content/videos 或 ~/work"
            className="flex-1 min-w-[200px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1 font-mono focus:outline-none focus:ring-2 focus:ring-amber-500/50"
          />
          <input
            value={newQuickLabel}
            onChange={(e) => setNewQuickLabel(e.target.value)}
            placeholder="显示名称（可选）"
            className="w-32 sm:w-40 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1 focus:outline-none focus:ring-2 focus:ring-amber-500/50"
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
            className="px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 cursor-pointer"
          >
            取消
          </button>
        </form>
      )}

      {visibleHistory.length > 0 && (
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="inline-flex items-center gap-1 text-slate-500 dark:text-slate-400 mr-0.5">
            <History className="w-3 h-3" /> 最近历史:
          </span>
          {visibleHistory.map((hp) => {
            const pinned = customDirs.some((q) => q.path === hp);
            return (
              <div
                key={`hist-${hp}`}
                className={`inline-flex items-center rounded-lg border font-mono ${
                  normalizedCwd === hp
                    ? 'border-emerald-500/45 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400'
                    : 'border-slate-300/80 dark:border-slate-800 bg-white/60 dark:bg-slate-900/70 text-slate-600 dark:text-slate-400'
                }`}
              >
                <button
                  type="button"
                  disabled={disabled}
                  title={hp}
                  onClick={() => onSelectDir(hp)}
                  className="pl-2 pr-1 py-0.5 max-w-[200px] truncate hover:text-slate-900 dark:hover:text-slate-200 cursor-pointer disabled:opacity-40"
                >
                  {formatCompactDirPath(hp)}
                </button>
                {!pinned && (
                  <button
                    type="button"
                    title={`收藏 ${hp} 到快捷目录`}
                    onClick={() => {
                      onCustomDirsChange(addCustomQuickDir(session, hp));
                      onDirHistoryChange(removeDirHistoryItem(session, hp));
                    }}
                    className="px-0.5 py-0.5 text-slate-400 hover:text-amber-500 cursor-pointer"
                  >
                    <Star className="w-2.5 h-2.5" />
                  </button>
                )}
                <button
                  type="button"
                  title={`删除历史记录 ${hp}`}
                  onClick={() => onDirHistoryChange(removeDirHistoryItem(session, hp))}
                  className="pr-1.5 pl-0.5 py-0.5 text-slate-400 hover:text-rose-500 cursor-pointer"
                >
                  <X className="w-2.5 h-2.5" />
                </button>
              </div>
            );
          })}
          <button
            type="button"
            onClick={() => onDirHistoryChange(clearDirHistory(session))}
            title="清空最近目录历史"
            className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded text-[10px] text-slate-500 hover:text-rose-500 cursor-pointer ml-auto"
          >
            <Trash2 className="w-2.5 h-2.5" /> 清空
          </button>
        </div>
      )}
    </div>
  );
};
