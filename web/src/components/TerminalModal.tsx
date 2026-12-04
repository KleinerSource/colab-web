import { useEffect, useRef, useState } from 'react';
import {
  ExternalLink,
  Maximize2,
  Minimize2,
  RefreshCw,
  TerminalSquare,
  X,
} from 'lucide-react';
import { TerminalPane, TerminalPaneHandle, TerminalStatus } from './TerminalPane';

export interface TerminalModalTarget {
  session: string;
  tabId: string;
  title: string;
  subtitle?: string;
}

interface TerminalModalProps {
  target: TerminalModalTarget | null;
  sessionExists: boolean;
  onClose: () => void;
  onOpenInFullPage?: (session: string, tabId: string, title: string) => void;
}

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
  onClose,
  onOpenInFullPage,
}: TerminalModalProps) {
  const paneRef = useRef<TerminalPaneHandle>(null);
  const [status, setStatus] = useState<TerminalStatus>('disconnected');
  const [connectSeq, setConnectSeq] = useState(0);
  const [resizeNonce, setResizeNonce] = useState(0);
  const [maximized, setMaximized] = useState(false);

  const targetSession = target?.session || '';
  const targetTabId = target?.tabId || '';

  useEffect(() => {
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
    return () => cancelAnimationFrame(raf);
  }, [maximized, targetSession]);

  useEffect(() => {
    if (!target) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !document.activeElement?.closest('.xterm')) {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [target, onClose]);

  if (!target) {
    return null;
  }

  const statusMeta = STATUS_META[status];

  return (
    <div
      className="fixed inset-0 z-[70] flex items-center justify-center bg-black/70 p-2 sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) {
          onClose();
        }
      }}
    >
      <div
        className={`rounded-2xl border border-slate-200 dark:border-slate-700/80 bg-white dark:bg-slate-900 text-slate-900 dark:text-slate-100 flex flex-col shadow-2xl overflow-hidden transition-all duration-150 ${
          maximized
            ? 'w-[96vw] max-w-none h-[94dvh]'
            : 'w-full max-w-5xl h-[86dvh] sm:h-[82vh]'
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

        <div className="flex-1 min-h-0 p-2 sm:p-3 flex flex-col bg-slate-950/60">
          <TerminalPane
            ref={paneRef}
            tabId={target.tabId}
            session={target.session}
            sessionExists={sessionExists}
            active={true}
            connectSeq={connectSeq}
            resizeNonce={resizeNonce}
            onStatusChange={setStatus}
            onClose={onClose}
          />
        </div>

        <div className="px-4 py-2 border-t border-slate-800 bg-slate-900/95 text-[11px] text-slate-400 flex flex-wrap items-center justify-between gap-2">
          <span>关闭弹窗仅断开当前终端视图，远端 tmux 后台会话会继续运行</span>
          <span className="hidden sm:inline text-slate-500">支持直接键盘输入、粘贴及使用 Esc / Ctrl+C</span>
        </div>
      </div>
    </div>
  );
}
