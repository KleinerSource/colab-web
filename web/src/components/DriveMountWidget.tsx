import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Check, CheckCircle2, Copy, ExternalLink, HardDrive, Loader2 } from 'lucide-react';
import { api } from '../api/client';
import type { DriveMountState } from '../types';
import { useToast } from './Toast';

export interface DriveMountWidgetProps {
  session: string;
  mountPath?: string;
  mounted?: boolean;
  onMounted?: (mountPath: string) => void;
  buttonLabel?: string;
  compact?: boolean;
}

const isActiveMountStage = (stage?: DriveMountState['stage']): boolean =>
  stage === 'starting' || stage === 'awaiting_auth' || stage === 'mounting';

export const DriveMountWidget: React.FC<DriveMountWidgetProps> = ({
  session,
  mountPath = '/content/drive',
  mounted = false,
  onMounted,
  buttonLabel,
  compact = false,
}) => {
  const { pushToast } = useToast();
  const [mountState, setMountState] = useState<DriveMountState | null>(null);
  const [mountBusy, setMountBusy] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [elapsedSec, setElapsedSec] = useState(0);
  const [copiedAuthUrl, setCopiedAuthUrl] = useState(false);
  const pollRef = useRef<number | null>(null);
  const pollEpochRef = useRef(0);
  const onMountedRef = useRef(onMounted);
  const sessionRef = useRef(session);
  const notifiedJobIdRef = useRef<string | null>(null);
  const unmountedRef = useRef(false);

  const latestOutputLine = useMemo(() => {
    const raw = mountState?.output?.trim();
    if (!raw) return '';
    const lines = raw
      .split(/\r?\n/)
      .map((line) => line.trim())
      .filter(Boolean);
    return lines.length > 0 ? lines[lines.length - 1] : '';
  }, [mountState?.output]);

  useEffect(() => {
    onMountedRef.current = onMounted;
  }, [onMounted]);

  useEffect(() => {
    sessionRef.current = session;
  }, [session]);

  const stopPoll = useCallback(() => {
    pollEpochRef.current += 1;
    if (pollRef.current !== null) {
      window.clearInterval(pollRef.current);
      pollRef.current = null;
    }
  }, []);

  useEffect(() => {
    unmountedRef.current = false;
    return () => {
      unmountedRef.current = true;
      stopPoll();
    };
  }, [stopPoll]);

  const applyPolledState = useCallback(
    (state: DriveMountState, notifyOnSuccess: boolean) => {
      setMountState(state);
      if (state.stage === 'succeeded') {
        stopPoll();
        if (notifyOnSuccess && notifiedJobIdRef.current !== state.id) {
          notifiedJobIdRef.current = state.id;
          pushToast({ type: 'success', title: `Google Drive 已挂载到 ${state.mount_path}` });
          onMountedRef.current?.(state.mount_path);
        }
      } else if (state.stage === 'failed' || state.stage === 'cancelled' || state.stage === 'idle') {
        stopPoll();
        if (state.stage === 'failed' && notifyOnSuccess && state.error) {
          pushToast({ type: 'error', title: '挂载失败', detail: state.error });
        }
      }
    },
    [pushToast, stopPoll]
  );

  const startPoll = useCallback(
    (targetSession: string) => {
      stopPoll();
      if (!targetSession) return;
      const pollEpoch = pollEpochRef.current;
      pollRef.current = window.setInterval(async () => {
        try {
          const res = await api.getDriveMountStatus(targetSession);
          if (
            unmountedRef.current ||
            sessionRef.current !== targetSession ||
            pollEpoch !== pollEpochRef.current
          ) {
            return;
          }
          applyPolledState(res.state, true);
        } catch {
          // ignore transient poll error
        }
      }, 1200);
    },
    [applyPolledState, stopPoll]
  );

  useEffect(() => {
    setMountState(null);
    setCancelling(false);
    setElapsedSec(0);
    notifiedJobIdRef.current = null;
    stopPoll();
    if (!session) return;
    const reqSession = session;
    const reqEpoch = pollEpochRef.current;
    api
      .getDriveMountStatus(reqSession)
      .then((res) => {
        if (
          unmountedRef.current ||
          sessionRef.current !== reqSession ||
          reqEpoch !== pollEpochRef.current ||
          !res.state
        ) {
          return;
        }
        applyPolledState(res.state, false);
        if (isActiveMountStage(res.state.stage)) {
          startPoll(reqSession);
        }
      })
      .catch(() => {});
  }, [session, applyPolledState, startPoll, stopPoll]);

  const isRunning = isActiveMountStage(mountState?.stage);
  const isWaitingStage = mountState?.stage === 'starting' || mountState?.stage === 'mounting';

  useEffect(() => {
    if (!isWaitingStage) {
      setElapsedSec(0);
      return;
    }
    setElapsedSec(0);
    const timerId = window.setInterval(() => {
      setElapsedSec((prev) => prev + 1);
    }, 1000);
    return () => window.clearInterval(timerId);
  }, [isWaitingStage, mountState?.id, mountState?.stage]);

  useEffect(() => {
    if (!mounted || !isRunning || !session || pollRef.current !== null) return;
    const reqSession = session;
    const reqEpoch = pollEpochRef.current;
    api
      .getDriveMountStatus(reqSession)
      .then((res) => {
        if (
          unmountedRef.current ||
          sessionRef.current !== reqSession ||
          reqEpoch !== pollEpochRef.current ||
          !res.state
        ) {
          return;
        }
        applyPolledState(res.state, true);
        if (isActiveMountStage(res.state.stage)) {
          startPoll(reqSession);
        }
      })
      .catch(() => {});
  }, [mounted, isRunning, session, applyPolledState, startPoll]);

  useEffect(() => {
    if (mountState?.stage !== 'awaiting_auth' || !session) return;
    const reqSession = session;
    const triggerImmediateProbe = () => {
      if (unmountedRef.current || sessionRef.current !== reqSession) return;
      const reqEpoch = pollEpochRef.current;
      api
        .getDriveMountStatus(reqSession, true)
        .then((res) => {
          if (
            unmountedRef.current ||
            sessionRef.current !== reqSession ||
            reqEpoch !== pollEpochRef.current ||
            !res.state
          ) {
            return;
          }
          applyPolledState(res.state, true);
        })
        .catch(() => {});
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        triggerImmediateProbe();
      }
    };
    window.addEventListener('focus', triggerImmediateProbe);
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      window.removeEventListener('focus', triggerImmediateProbe);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [mountState?.stage, session, applyPolledState]);

  const handleStart = async () => {
    if (!session) return;
    const reqSession = session;
    pollEpochRef.current += 1;
    const reqEpoch = pollEpochRef.current;
    setMountBusy(true);
    try {
      const { state } = await api.startDriveMount(reqSession, mountPath || '/content/drive');
      if (
        unmountedRef.current ||
        sessionRef.current !== reqSession ||
        reqEpoch !== pollEpochRef.current
      ) {
        return;
      }
      if (state.stage !== 'succeeded') {
        notifiedJobIdRef.current = null;
      }
      applyPolledState(state, true);
      if (isActiveMountStage(state.stage)) {
        startPoll(reqSession);
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '启动挂载失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      if (!unmountedRef.current) {
        setMountBusy(false);
      }
    }
  };

  const handleConfirm = async () => {
    if (!session) return;
    const reqSession = session;
    pollEpochRef.current += 1;
    const reqEpoch = pollEpochRef.current;
    setMountBusy(true);
    try {
      const res = await api.confirmDriveMount(reqSession);
      if (
        unmountedRef.current ||
        sessionRef.current !== reqSession ||
        reqEpoch !== pollEpochRef.current
      ) {
        return;
      }
      applyPolledState(res.state, true);
      if (isActiveMountStage(res.state.stage)) {
        startPoll(reqSession);
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '确认挂载失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      if (!unmountedRef.current) {
        setMountBusy(false);
      }
    }
  };

  const handleCancel = async () => {
    if (cancelling || !session) return;
    const reqSession = session;
    stopPoll();
    const cancelEpoch = pollEpochRef.current;
    setCancelling(true);
    try {
      const res = await api.cancelDriveMount(reqSession);
      if (
        unmountedRef.current ||
        sessionRef.current !== reqSession ||
        cancelEpoch !== pollEpochRef.current
      ) {
        return;
      }
      applyPolledState(res.state, false);
      pushToast({ type: 'info', title: '已取消 Google Drive 挂载' });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '取消挂载失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      if (!unmountedRef.current) {
        setCancelling(false);
      }
    }
  };

  return (
    <div className={compact ? 'space-y-2' : 'space-y-2.5'}>
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          disabled={mountBusy || isRunning}
          onClick={handleStart}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
        >
          {mountBusy || mountState?.stage === 'starting' || mountState?.stage === 'mounting' ? (
            <Loader2 className="w-3.5 h-3.5 animate-spin" />
          ) : (
            <HardDrive className="w-3.5 h-3.5" />
          )}
          {buttonLabel || (mounted ? '重新挂载 / 验证 /content/drive' : '一键挂载 Drive 到当前设备')}
        </button>
        {isRunning && (
          <button
            type="button"
            disabled={cancelling}
            onClick={handleCancel}
            className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl border border-slate-300 dark:border-slate-700 text-xs text-slate-700 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
          >
            {cancelling && <Loader2 className="w-3 h-3 animate-spin" />}
            {cancelling ? '取消中...' : '取消挂载'}
          </button>
        )}
      </div>

      {isWaitingStage && (
        <div className="rounded-xl border border-sky-500/30 bg-sky-500/10 px-2.5 py-1.5 text-[11px] text-sky-700 dark:text-sky-300 space-y-1">
          <div className="flex items-center gap-1.5">
            <Loader2 className="w-3.5 h-3.5 animate-spin shrink-0" />
            <span>
              {mountState?.stage === 'starting'
                ? `正在连接设备并检测 Google Drive 授权状态...${elapsedSec > 0 ? `（${elapsedSec}s）` : ''}`
                : `已检测到授权完成，正在写入凭证并挂载 ${mountState?.mount_path || mountPath}...${elapsedSec > 0 ? `（${elapsedSec}s）` : ''}`}
              {mountState?.stage === 'starting' && elapsedSec >= 20 ? ' · 如长时间无响应，可点击「取消挂载」中止并重试' : ''}
            </span>
          </div>
          {latestOutputLine && (
            <div className="pl-5 text-[10px] font-mono text-sky-700/80 dark:text-sky-300/80 truncate" title={latestOutputLine}>
              最新日志：{latestOutputLine}
            </div>
          )}
        </div>
      )}

      {mountState?.stage === 'awaiting_auth' && mountState.auth_url && (
        <div className="rounded-xl border border-sky-500/35 bg-sky-500/10 p-2.5 space-y-2 text-[11px]">
          <div className="font-semibold text-sky-700 dark:text-sky-300">
            需要 Google Drive 授权（完成后将自动继续挂载）
          </div>
          <div className="flex items-center gap-1.5 text-sky-700/90 dark:text-sky-300/90">
            <Loader2 className="w-3 h-3 animate-spin shrink-0" />
            <span>正在自动监听授权状态，请在浏览器点击「允许」，授权完成后将自动继续挂载并关闭向导</span>
          </div>
          {mountState.auth_probe_error && (
            <div className="rounded-lg border border-amber-500/35 bg-amber-500/10 px-2 py-1 text-[10px] text-amber-700 dark:text-amber-300">
              自动检测暂不可用（{mountState.auth_probe_error}），完成授权后请点击下方「已授权未继续？手动检测」
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <a
              href={mountState.auth_url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-sky-500 text-slate-950 font-semibold hover:bg-sky-400"
            >
              <ExternalLink className="w-3 h-3" /> 打开授权页
            </a>
            <button
              type="button"
              onClick={async () => {
                await navigator.clipboard.writeText(mountState.auth_url || '');
                setCopiedAuthUrl(true);
                pushToast({ type: 'success', title: '已复制 Drive 授权链接' });
                setTimeout(() => setCopiedAuthUrl(false), 1500);
              }}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 text-slate-700 dark:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              {copiedAuthUrl ? <Check className="w-3 h-3 text-emerald-500" /> : <Copy className="w-3 h-3" />}
              复制授权链接
            </button>
            <button
              type="button"
              disabled={mountBusy}
              onClick={handleConfirm}
              className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-white/80 dark:bg-slate-900/80 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
            >
              已授权未继续？手动检测
            </button>
          </div>
        </div>
      )}

      {mountState?.stage === 'succeeded' && (
        <div className="rounded-xl border border-emerald-500/35 bg-emerald-500/10 px-2.5 py-1.5 text-[11px] text-emerald-700 dark:text-emerald-300 inline-flex items-center gap-1.5">
          <CheckCircle2 className="w-3.5 h-3.5 shrink-0" />
          <span>Drive 已挂载就绪：{mountState.mount_path}</span>
        </div>
      )}

      {mountState?.stage === 'cancelled' && (
        <div className="rounded-xl border border-slate-300/80 dark:border-slate-700 bg-slate-100/80 dark:bg-slate-800/60 px-2.5 py-1.5 text-[11px] text-slate-600 dark:text-slate-300">
          已取消挂载，可重新点击上方按钮发起
        </div>
      )}

      {mountState?.stage === 'failed' && mountState.error && (
        <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-2.5 py-1.5 text-[11px] text-rose-600 dark:text-rose-300">
          {mountState.error}
        </div>
      )}
    </div>
  );
};
