import { forwardRef, useCallback, useEffect, useImperativeHandle, useRef, useState } from 'react';
import { Terminal as XTerm } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { api } from '../api/client';
import { useToast } from './Toast';

export type TerminalStatus = 'connecting' | 'connected' | 'disconnected';

export interface TerminalPaneHandle {
  sendInput: (data: string) => boolean;
  refitAndFocus: (focus?: boolean) => void;
}

export interface TerminalPaneProps {
  tabId: string;
  session: string;
  sessionExists: boolean;
  active: boolean;
  connectSeq: number;
  resizeNonce: number;
  wsParams?: Record<string, string>;
  disableAutoReconnect?: boolean;
  onStatusChange: (status: TerminalStatus) => void;
  onClose?: () => void;
}

export const TerminalPane = forwardRef<TerminalPaneHandle, TerminalPaneProps>(
  (
    {
      tabId,
      session,
      sessionExists,
      active,
      connectSeq,
      resizeNonce,
      wsParams,
      disableAutoReconnect = false,
      onStatusChange,
      onClose,
    },
    ref
  ) => {
    const { pushToast } = useToast();
    const containerRef = useRef<HTMLDivElement>(null);
    const termRef = useRef<XTerm | null>(null);
    const fitAddonRef = useRef<FitAddon | null>(null);
    const wsRef = useRef<WebSocket | null>(null);
    const statusCbRef = useRef(onStatusChange);
    const prevActiveRef = useRef<boolean>(active);
    const activeRef = useRef<boolean>(active);
    activeRef.current = active;
    const autoAttemptsRef = useRef(0);
    const reconnectTimerRef = useRef<number | null>(null);
    const [autoReconnectTick, setAutoReconnectTick] = useState(0);

    statusCbRef.current = onStatusChange;
    const wsParamsKey = wsParams ? JSON.stringify(wsParams) : '';

    useEffect(() => {
      autoAttemptsRef.current = 0;
    }, [session, tabId, connectSeq]);

    const refitAndFocus = useCallback((focus = false) => {
      const el = containerRef.current;
      if (!el || el.clientWidth === 0 || el.clientHeight === 0) return;
      fitAddonRef.current?.fit();
      const ws = wsRef.current;
      const term = termRef.current;
      if (ws && ws.readyState === WebSocket.OPEN && term) {
        ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
      }
      if (focus) {
        term?.focus();
      }
    }, []);

    useImperativeHandle(
      ref,
      () => ({
        sendInput: (data: string) => {
          const ws = wsRef.current;
          if (!ws || ws.readyState !== WebSocket.OPEN) {
            return false;
          }
          ws.send(JSON.stringify({ type: 'input', data }));
          termRef.current?.focus();
          return true;
        },
        refitAndFocus,
      }),
      [refitAndFocus]
    );

    useEffect(() => {
      if (termRef.current) {
        termRef.current.options.cursorBlink = active && !document.hidden;
      }
      if (active) {
        const becameActive = !prevActiveRef.current;
        const raf = requestAnimationFrame(() => {
          refitAndFocus(becameActive);
        });
        prevActiveRef.current = true;
        return () => cancelAnimationFrame(raf);
      }
      prevActiveRef.current = false;
    }, [active, resizeNonce, refitAndFocus]);

    useEffect(() => {
      if (!session || !sessionExists || !containerRef.current) {
        statusCbRef.current('disconnected');
        return;
      }

      let disposed = false;

      const term = new XTerm({
        cursorBlink: activeRef.current && !document.hidden,
        fontSize: 13,
        fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace',
        theme: {
          background: '#020617',
          foreground: '#e2e8f0',
          cursor: '#f59e0b',
          selectionBackground: 'rgba(245, 158, 11, 0.3)',
        },
      });
      const fitAddon = new FitAddon();
      term.loadAddon(fitAddon);
      term.loadAddon(new WebLinksAddon());
      term.open(containerRef.current);
      if (containerRef.current.clientWidth > 0 && containerRef.current.clientHeight > 0) {
        fitAddon.fit();
      }

      termRef.current = term;
      fitAddonRef.current = fitAddon;
      statusCbRef.current('connecting');

      const parsedWsParams = wsParamsKey ? (JSON.parse(wsParamsKey) as Record<string, string>) : undefined;
      const ws = new WebSocket(api.terminalWsUrl(session, term.cols, term.rows, true, tabId, parsedWsParams));
      ws.binaryType = 'arraybuffer';
      wsRef.current = ws;

      ws.onopen = () => {
        if (disposed) return;
        autoAttemptsRef.current = 0;
        statusCbRef.current('connected');
        const el = containerRef.current;
        if (el && el.clientWidth > 0 && el.clientHeight > 0) {
          fitAddon.fit();
          ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        }
        if (prevActiveRef.current) {
          term.focus();
        }
      };

      ws.onmessage = (ev) => {
        if (disposed) return;
        if (typeof ev.data === 'string') {
          term.write(ev.data);
        } else if (ev.data instanceof ArrayBuffer) {
          term.write(new Uint8Array(ev.data));
        }
      };

      ws.onclose = (ev) => {
        if (disposed) return;
        statusCbRef.current('disconnected');
        if (!disableAutoReconnect && ev.code !== 1000 && sessionExists && autoAttemptsRef.current < 3) {
          autoAttemptsRef.current += 1;
          term.writeln(
            `\r\n\x1b[33m[网络波动已断开 (code: ${ev.code})，远端任务仍在后台运行；3 秒后自动重连恢复 (${autoAttemptsRef.current}/3)...]\x1b[0m`
          );
          reconnectTimerRef.current = window.setTimeout(() => {
            setAutoReconnectTick((n) => n + 1);
          }, 3000);
          return;
        }
        const detail = ev.reason ? ` (${ev.code}: ${ev.reason})` : ` (code: ${ev.code})`;
        term.writeln(
          disableAutoReconnect
            ? `\r\n\x1b[36m[交互式会话已结束${detail}]\x1b[0m`
            : `\r\n\x1b[33m[连接已断开${detail}（远端后台任务不受影响，可点击右上角“重新连接”恢复）]\x1b[0m`
        );
      };

      ws.onerror = () => {
        if (disposed) return;
        statusCbRef.current('disconnected');
        pushToast({ type: 'error', title: 'WebSocket 终端连接异常', detail: '请检查设备是否运行中或查看后端终端日志' });
      };

      const dataDisposable = term.onData((data) => {
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'input', data }));
        }
      });

      const handleResize = () => {
        if (disposed) return;
        const el = containerRef.current;
        if (!el || el.clientWidth === 0 || el.clientHeight === 0) return;
        fitAddon.fit();
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        }
      };
      window.addEventListener('resize', handleResize);

      let resizeObserver: ResizeObserver | null = null;
      if (typeof ResizeObserver !== 'undefined' && containerRef.current) {
        resizeObserver = new ResizeObserver(() => handleResize());
        resizeObserver.observe(containerRef.current);
      }

      document.fonts?.ready.then(() => {
        if (!disposed) {
          handleResize();
        }
      });

      const handleVisibilityChange = () => {
        if (!disposed) {
          term.options.cursorBlink = activeRef.current && !document.hidden;
        }
      };
      document.addEventListener('visibilitychange', handleVisibilityChange);

      const keepaliveTimer = window.setInterval(() => {
        if (ws.readyState === WebSocket.OPEN) {
          ws.send(JSON.stringify({ type: 'ping' }));
        }
      }, 25000);

      return () => {
        disposed = true;
        if (reconnectTimerRef.current !== null) {
          window.clearTimeout(reconnectTimerRef.current);
          reconnectTimerRef.current = null;
        }
        window.clearInterval(keepaliveTimer);
        document.removeEventListener('visibilitychange', handleVisibilityChange);
        resizeObserver?.disconnect();
        window.removeEventListener('resize', handleResize);
        dataDisposable.dispose();
        ws.close();
        term.dispose();
        fitAddonRef.current = null;
        termRef.current = null;
        wsRef.current = null;
      };
    }, [session, sessionExists, tabId, connectSeq, autoReconnectTick, wsParamsKey, disableAutoReconnect]);

    if (!session) {
      return (
        <div className="flex-1 rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 flex items-center justify-center text-sm text-slate-500">
          请先在“设备管理”中接入或启动一台节点后再打开交互式终端
        </div>
      );
    }

    if (!sessionExists) {
      return (
        <div className="flex-1 rounded-2xl border border-amber-500/40 bg-amber-500/10 flex flex-col items-center justify-center gap-2 p-6 text-center">
          <div className="text-sm font-semibold text-amber-700 dark:text-amber-300">
            节点 "{session}" 当前未连接或已离线
          </div>
          <p className="text-xs text-amber-700/85 dark:text-amber-200/80 max-w-lg">
            为避免对离线或已释放节点发起无效终端重连，已暂停自动重连。请前往“设备管理”检查或重新连接节点，或在右上角切换到其他在线节点。
          </p>
          {onClose && (
            <button
              type="button"
              onClick={onClose}
              className="mt-2 inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs font-semibold border border-amber-500/40 bg-amber-500/15 text-amber-200 hover:bg-amber-500/25 cursor-pointer"
            >
              关闭该终端
            </button>
          )}
        </div>
      );
    }

    return (
      <div className="flex-1 min-h-0 rounded-2xl border border-slate-800 bg-slate-950 p-3 shadow-inner flex flex-col overflow-hidden">
        <div ref={containerRef} className="flex-1 min-h-0 w-full overflow-hidden" />
      </div>
    );
  }
);

TerminalPane.displayName = 'TerminalPane';
