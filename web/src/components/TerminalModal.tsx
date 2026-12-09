import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  ExternalLink,
  FolderOpen,
  Maximize2,
  Minimize2,
  RefreshCw,
  TerminalSquare,
  X,
} from 'lucide-react';
import { FileManagerPanel } from './FileManagerPanel';
import { TerminalPane, TerminalPaneHandle, TerminalStatus } from './TerminalPane';
import { useToast } from './Toast';
import { OVERLAY_BACKDROP_CLASS } from './ui/Modal';
import { useScrollLock } from '../utils/useScrollLock';

export interface TerminalModalTarget {
  session: string;
  tabId: string;
  title: string;
  subtitle?: string;
  defaultPath?: string;
}

interface TerminalModalProps {
  target: TerminalModalTarget | null;
  sessionExists: boolean;
  defaultPath?: string;
  onClose: () => void;
  onConnected?: (session: string, tabId: string) => void;
  onOpenInFullPage?: (session: string, tabId: string, title: string) => void;
}

const MODAL_FILES_WIDTH_KEY = 'colab_terminal_modal_files_width';
const clampModalFilesWidth = (w: number) => Math.max(300, Math.min(640, w));

const STATUS_META: Record<TerminalStatus, { label: string; cls: string }> = {
  connected: {
    label: '已连接',
    cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30',
  },
  connecting: {
    label: '连接中...',
    cls: 'bg-amber-500/15 text-amber-300 border-amber-500/30',
  },
  disconnected: {
    label: '已断开',
    cls: 'bg-slate-700/60 text-slate-300 border-slate-600/60',
  },
};

export function TerminalModal({
  target,
  sessionExists,
  defaultPath,
  onClose,
  onConnected,
  onOpenInFullPage,
}: TerminalModalProps) {
  const { pushToast } = useToast();
  useScrollLock(Boolean(target));
  const paneRef = useRef<TerminalPaneHandle>(null);
  const [status, setStatus] = useState<TerminalStatus>('disconnected');
  const [connectSeq, setConnectSeq] = useState(0);
  const [resizeNonce, setResizeNonce] = useState(0);
  const [maximized, setMaximized] = useState(false);
  const [showFilesPane, setShowFilesPane] = useState(true);
  const [filesWidth, setFilesWidth] = useState<number>(() => {
    try {
      const saved = Number(localStorage.getItem(MODAL_FILES_WIDTH_KEY) || '420');
      return Number.isFinite(saved) && saved >= 240 ? clampModalFilesWidth(saved) : 420;
    } catch {
      return 420;
    }
  });

  const targetSession = target?.session || '';
  const targetTabId = target?.tabId || '';
  const onConnectedRef = useRef(onConnected);
  onConnectedRef.current = onConnected;
  const notifiedConnectKeyRef = useRef('');

  useEffect(() => {
    notifiedConnectKeyRef.current = '';
    if (!targetSession) {
      setMaximized(false);
      setStatus('disconnected');
      return;
    }
    const raf = requestAnimationFrame(() => {
      setResizeNonce((n) => n + 1);
      paneRef.current?.refitAndFocus(true);
    });
    return () => cancelAnimationFrame(raf);
  }, [targetSession, targetTabId]);

  useEffect(() => {
    if (!targetSession) return;
    const raf = requestAnimationFrame(() => {
      setResizeNonce((n) => n + 1);
      paneRef.current?.refitAndFocus(false);
    });
    const timer = window.setTimeout(() => {
      setResizeNonce((n) => n + 1);
      paneRef.current?.refitAndFocus(false);
    }, 180);
    return () => {
      cancelAnimationFrame(raf);
      window.clearTimeout(timer);
    };
  }, [maximized, showFilesPane, targetSession]);

  useEffect(() => {
    if (!target) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        e.key === 'Escape' &&
        !document.activeElement?.closest('.xterm, input, textarea, select, [contenteditable="true"]') &&
        document.querySelectorAll('[role="dialog"]').length <= 1
      ) {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [target, onClose]);

  const handleStatusChange = useCallback(
    (nextStatus: TerminalStatus) => {
      setStatus(nextStatus);
      if (nextStatus === 'connected' && targetSession && targetTabId) {
        const key = `${targetSession}::${targetTabId}::${connectSeq}`;
        if (notifiedConnectKeyRef.current !== key) {
          notifiedConnectKeyRef.current = key;
          onConnectedRef.current?.(targetSession, targetTabId);
        }
      }
    },
    [targetSession, targetTabId, connectSeq]
  );

  const handleSendToTerminal = useCallback(
    (text: string) => {
      const ok = paneRef.current?.sendInput(text);
      if (!ok) {
        pushToast({ type: 'warning', title: '终端尚未连接，无法发送指令' });
      }
    },
    [pushToast]
  );

  const startResizeDrag = (downEv: React.MouseEvent<HTMLDivElement>) => {
    downEv.preventDefault();
    const startX = downEv.clientX;
    const startW = filesWidth;
    let latestW = startW;

    const onMove = (moveEv: MouseEvent) => {
      latestW = clampModalFilesWidth(startW + (startX - moveEv.clientX));
      setFilesWidth(latestW);
    };
    const onUp = () => {
      try {
        localStorage.setItem(MODAL_FILES_WIDTH_KEY, String(latestW));
      } catch {
        // ignore storage error
      }
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      setResizeNonce((n) => n + 1);
      paneRef.current?.refitAndFocus(false);
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  if (!target) {
    return null;
  }

  const statusMeta = STATUS_META[status];

  const content = (
    <div
      className={`fixed inset-0 z-[70] flex items-center justify-center ${OVERLAY_BACKDROP_CLASS} p-2 sm:p-4 overscroll-none`}
      role="dialog"
      aria-modal="true"
    >
      <div
        className={`rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 text-slate-900 dark:text-slate-100 flex flex-col shadow-2xl overflow-hidden transition-all duration-150 ${
          maximized
            ? 'w-[98vw] max-w-none h-[95dvh]'
            : showFilesPane
            ? 'w-[95vw] max-w-[1440px] h-[88dvh] sm:h-[85vh]'
            : 'w-full max-w-6xl h-[88dvh] sm:h-[85vh]'
        }`}
      >
        <div className="px-4 py-3 border-b border-slate-200 dark:border-slate-800 flex flex-wrap items-center justify-between gap-2 bg-white dark:bg-slate-900">
          <div className="min-w-0 flex flex-wrap items-center gap-2">
            <TerminalSquare className="w-4 h-4 text-emerald-600 dark:text-emerald-400 shrink-0" />
            <span className="text-sm font-semibold text-slate-900 dark:text-slate-100 truncate max-w-[14rem] sm:max-w-xs">
              {target.title}
            </span>
            <span className="text-[11px] font-mono px-2 py-0.5 rounded bg-slate-100 dark:bg-slate-800 text-slate-700 dark:text-slate-300 border border-slate-200 dark:border-slate-700/80 truncate max-w-[10rem]">
              {target.session}
            </span>
            <span className="text-[11px] font-mono px-2 py-0.5 rounded bg-slate-100 dark:bg-slate-800/80 text-slate-500 dark:text-slate-400 border border-slate-200 dark:border-slate-700/60">
              {target.tabId}
            </span>
            <span className={`text-[10px] px-2 py-0.5 rounded-full border font-medium ${statusMeta.cls}`}>
              {statusMeta.label}
            </span>
            {target.subtitle && (
              <span
                title={target.subtitle}
                className="hidden md:inline-block text-[11px] text-slate-500 dark:text-slate-400 truncate max-w-[16rem]"
              >
                {target.subtitle}
              </span>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-1.5 shrink-0">
            <button
              type="button"
              onClick={() => paneRef.current?.sendInput('\x03')}
              disabled={status !== 'connected'}
              title="向远端会话发送 Ctrl+C 中断信号"
              className="px-2 py-1 rounded-lg text-[11px] font-mono font-medium bg-rose-500/15 text-rose-300 border border-rose-500/30 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
            >
              Ctrl+C
            </button>
            <button
              type="button"
              onClick={() => paneRef.current?.sendInput('y\r')}
              disabled={status !== 'connected'}
              title="发送 y 并回车确认"
              className="px-2 py-1 rounded-lg text-[11px] font-medium bg-amber-500/15 text-amber-300 border border-amber-500/30 hover:bg-amber-500/25 disabled:opacity-40 cursor-pointer"
            >
              发送 y
            </button>
            <button
              type="button"
              onClick={() => paneRef.current?.sendInput('\x0c')}
              disabled={status !== 'connected'}
              title="清空屏幕显示 (Ctrl+L)"
              className="px-2 py-1 rounded-lg text-[11px] font-medium bg-slate-800 text-slate-300 border border-slate-700 hover:bg-slate-700 disabled:opacity-40 cursor-pointer"
            >
              清屏
            </button>
            <button
              type="button"
              onClick={() => setConnectSeq((n) => n + 1)}
              title="重新连接当前终端流"
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg text-[11px] font-medium bg-slate-800 text-slate-200 border border-slate-700 hover:bg-slate-700 cursor-pointer"
            >
              <RefreshCw className="w-3 h-3" />
              重连
            </button>
            <button
              type="button"
              onClick={() => setShowFilesPane((v) => !v)}
              title={showFilesPane ? '隐藏右侧文件管理器' : '并排打开文件管理器'}
              className={`inline-flex items-center gap-1 px-2 py-1 rounded-lg text-[11px] font-medium border cursor-pointer ${
                showFilesPane
                  ? 'bg-amber-500/15 text-amber-300 border-amber-500/35 hover:bg-amber-500/25'
                  : 'bg-slate-800 text-slate-300 border-slate-700 hover:bg-slate-700'
              }`}
            >
              <FolderOpen className="w-3 h-3" />
              <span className="hidden sm:inline">文件管理</span>
            </button>
            <button
              type="button"
              onClick={() => setMaximized((v) => !v)}
              title={maximized ? '还原窗口大小' : '放大终端窗口'}
              className="p-1.5 rounded-lg text-slate-300 hover:bg-slate-800 border border-slate-700/70 cursor-pointer"
            >
              {maximized ? <Minimize2 className="w-3.5 h-3.5" /> : <Maximize2 className="w-3.5 h-3.5" />}
            </button>
            {onOpenInFullPage && (
              <button
                type="button"
                onClick={() => {
                  const sess = target.session;
                  const tid = target.tabId;
                  const title = target.title;
                  onClose();
                  onOpenInFullPage(sess, tid, title);
                }}
                title="切换到独立「实时终端」页面标签"
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg text-[11px] font-medium bg-sky-500/15 text-sky-300 border border-sky-500/30 hover:bg-sky-500/25 cursor-pointer"
              >
                <ExternalLink className="w-3 h-3" />
                <span className="hidden sm:inline">实时终端页</span>
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              aria-label="关闭终端弹窗"
              className="p-1.5 rounded-lg text-slate-400 hover:text-slate-100 hover:bg-slate-800 cursor-pointer"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        <div className="flex-1 min-h-0 p-2 sm:p-3 flex flex-col lg:flex-row gap-2 lg:gap-0 bg-slate-950/60 overflow-hidden">
          <div className="flex-1 min-w-0 min-h-[260px] lg:min-h-0 flex flex-col">
            <TerminalPane
              ref={paneRef}
              tabId={target.tabId}
              session={target.session}
              sessionExists={sessionExists}
              active={true}
              connectSeq={connectSeq}
              resizeNonce={resizeNonce}
              onStatusChange={handleStatusChange}
              onClose={onClose}
            />
          </div>

          {showFilesPane && (
            <>
              <div
                onMouseDown={startResizeDrag}
                title="左右拖拽调整文件管理面板宽度"
                className="hidden lg:flex w-2.5 shrink-0 cursor-col-resize items-center justify-center group select-none"
              >
                <div className="w-1 h-12 rounded-full bg-slate-700 group-hover:bg-amber-400 transition-colors" />
              </div>

              <div
                style={{ '--modal-files-w': `${filesWidth}px` } as React.CSSProperties}
                className="shrink-0 h-[340px] lg:h-full w-full lg:w-[var(--modal-files-w)] flex flex-col min-h-0"
              >
                <FileManagerPanel
                  session={target.session}
                  sessionExists={sessionExists}
                  defaultPath={target.defaultPath || defaultPath}
                  compact
                  modalZIndexClass="z-[75]"
                  onSendToTerminal={handleSendToTerminal}
                />
              </div>
            </>
          )}
        </div>

        <div className="px-4 py-2 border-t border-slate-800 bg-slate-900/95 text-[11px] text-slate-400 flex flex-wrap items-center justify-between gap-2">
          <span>关闭弹窗仅断开当前终端视图，远端 tmux 后台会话会继续运行；点击右上角关闭按钮退出</span>
          <span className="hidden sm:inline text-slate-500">支持滚轮上下滚动历史、框选自动复制（按住 Shift 原生选中）及 Esc / Ctrl+C</span>
        </div>
      </div>
    </div>
  );

  return typeof document !== 'undefined' ? createPortal(content, document.body) : content;
}
