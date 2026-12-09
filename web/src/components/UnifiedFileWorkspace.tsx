import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeftRight,
  Cloud,
  Columns2,
  Folder,
  HardDrive,
  Loader2,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  ManagedTask,
  RcloneTransferDirection,
  RcloneTransferJob,
  RcloneTransferOp,
  SessionInfo,
  SharedFileClipboard,
} from '../types';
import { FileManagerPanel } from './FileManagerPanel';
import type { JasnaPrefillFilesInput } from './JasnaCreateTaskModal';
import { RcloneFilesPanel } from './RcloneFilesPanel';
import { RcloneRemoteManagerModal } from './RcloneRemoteManagerModal';
import { TransferQueuePanel } from './TransferQueuePanel';
import { useToast } from './Toast';
import { CHECKBOX_CLASS, INPUT_SM_CLASS } from './ui/FormControls';
import { Modal } from './ui/Modal';

export interface WorkspaceFocusPaneRequest {
  seq: number;
  pane: 'local' | 'rclone';
}

export interface UnifiedFileWorkspaceProps {
  session: string;
  sessionInfo: SessionInfo | null;
  sessionExists: boolean;
  visible?: boolean;
  focusPaneRequest?: WorkspaceFocusPaneRequest | null;
  openRcloneSetupSeq?: number;
  onRcloneConfiguredChange?: (configured: boolean) => void;
  onNavigateJasna?: () => void;
  onUploadCountChange?: (activeCount: number) => void;
  onCreateJasnaTask?: (req: JasnaPrefillFilesInput) => void;
  managedTasks?: ManagedTask[];
}

type WorkspaceLayoutMode = 'local' | 'split' | 'rclone';

interface TransferDialogState {
  direction: RcloneTransferDirection;
  op: RcloneTransferOp;
  overwrite: boolean;
  sourceDir: string;
  destDir: string;
  items: { path: string; name: string; is_dir: boolean }[];
}

export const UnifiedFileWorkspace: React.FC<UnifiedFileWorkspaceProps> = ({
  session,
  sessionInfo,
  sessionExists,
  visible = true,
  focusPaneRequest,
  openRcloneSetupSeq = 0,
  onRcloneConfiguredChange,
  onNavigateJasna,
  onUploadCountChange,
  onCreateJasnaTask,
  managedTasks,
}) => {
  const { pushToast } = useToast();

  const [rcloneProbeState, setRcloneProbeState] = useState<'unknown' | 'configured' | 'unconfigured'>(() =>
    sessionInfo?.rclone_configured ? 'configured' : 'unknown'
  );
  const [setupModalOpen, setSetupModalOpen] = useState(false);
  const [layout, setLayout] = useState<WorkspaceLayoutMode>(() =>
    sessionInfo?.rclone_configured ? 'split' : 'local'
  );
  const [localCwd, setLocalCwd] = useState(sessionInfo?.work_dir || '/content');
  const [rcloneCwd, setRcloneCwd] = useState('');
  const [rcloneRemote, setRcloneRemote] = useState('');
  const [rcloneRemotes, setRcloneRemotes] = useState<string[]>([]);
  const [rcloneDefaultPath, setRcloneDefaultPath] = useState('');

  const [localRefreshToken, setLocalRefreshToken] = useState(0);
  const [rcloneRefreshToken, setRcloneRefreshToken] = useState(0);

  const [sharedClipboard, setSharedClipboard] = useState<SharedFileClipboard | null>(null);
  const [transferDialog, setTransferDialog] = useState<TransferDialogState | null>(null);
  const [submittingTransfer, setSubmittingTransfer] = useState(false);

  const [transfers, setTransfers] = useState<RcloneTransferJob[]>([]);
  const [loadingTransfers, setLoadingTransfers] = useState(false);
  const [queueCollapsed, setQueueCollapsed] = useState(false);

  const prevStagesRef = useRef<Record<string, string>>({});
  const lastFocusSeqRef = useRef<number>(0);
  const lastSetupSeqRef = useRef<number>(0);
  const userPickedLayoutRef = useRef(false);
  const probeSeqRef = useRef(0);
  const initialSessionRcloneRef = useRef(Boolean(sessionInfo?.rclone_configured));
  initialSessionRcloneRef.current = Boolean(sessionInfo?.rclone_configured);

  const rcloneConfigured =
    rcloneProbeState === 'configured' ||
    (rcloneProbeState === 'unknown' && Boolean(sessionInfo?.rclone_configured));
  const effectiveLayout: WorkspaceLayoutMode = rcloneConfigured ? layout : 'local';

  useEffect(() => {
    userPickedLayoutRef.current = false;
    const initReady = initialSessionRcloneRef.current;
    setRcloneProbeState(initReady ? 'configured' : 'unknown');
    setLayout(initReady ? 'split' : 'local');
    setSetupModalOpen(false);
    setRcloneCwd('');
    setRcloneRemote('');
    setRcloneRemotes([]);
    setRcloneDefaultPath('');
    setSharedClipboard(null);
    setTransferDialog(null);
    setTransfers([]);
    prevStagesRef.current = {};
  }, [session]);

  useEffect(() => {
    setLocalCwd(sessionInfo?.work_dir || '/content');
  }, [session, sessionInfo?.work_dir]);

  useEffect(() => {
    if (sessionInfo?.rclone_configured) {
      setRcloneProbeState('configured');
      if (!userPickedLayoutRef.current) {
        setLayout('split');
      }
    }
  }, [sessionInfo?.rclone_configured]);

  useEffect(() => {
    if (!visible || !session || !sessionExists) return;
    const seq = ++probeSeqRef.current;
    void api
      .jasnaRcloneConfig(session)
      .then((cfg) => {
        if (seq !== probeSeqRef.current) return;
        const remotes = cfg.remotes || [];
        const configured = Boolean(cfg.exists && remotes.length > 0);
        if (configured) {
          setRcloneProbeState('configured');
          setRcloneRemotes(remotes);
          if (!userPickedLayoutRef.current) {
            setLayout('split');
          }
        } else {
          setRcloneProbeState('unconfigured');
          setRcloneRemotes([]);
          setRcloneCwd('');
          setRcloneRemote('');
          setRcloneDefaultPath('');
          setLayout('local');
        }
      })
      .catch(() => {
        if (seq !== probeSeqRef.current) return;
        if (initialSessionRcloneRef.current) {
          setRcloneProbeState('configured');
        } else {
          setRcloneProbeState('unconfigured');
          setLayout('local');
        }
      });
  }, [visible, session, sessionExists]);

  useEffect(() => {
    onRcloneConfiguredChange?.(rcloneConfigured);
  }, [rcloneConfigured, onRcloneConfiguredChange]);

  useEffect(() => {
    if (openRcloneSetupSeq && openRcloneSetupSeq !== lastSetupSeqRef.current) {
      lastSetupSeqRef.current = openRcloneSetupSeq;
      setSetupModalOpen(true);
    }
  }, [openRcloneSetupSeq]);

  useEffect(() => {
    if (!focusPaneRequest || focusPaneRequest.seq === lastFocusSeqRef.current) return;
    lastFocusSeqRef.current = focusPaneRequest.seq;
    if (focusPaneRequest.pane === 'rclone') {
      if (!rcloneConfigured) {
        setSetupModalOpen(true);
        return;
      }
      userPickedLayoutRef.current = true;
      setLayout((prev) => {
        if (typeof window !== 'undefined' && window.innerWidth < 1024) {
          return 'rclone';
        }
        return prev === 'local' ? 'split' : prev;
      });
    } else if (focusPaneRequest.pane === 'local') {
      userPickedLayoutRef.current = true;
      setLayout((prev) => {
        if (typeof window !== 'undefined' && window.innerWidth < 1024) {
          return 'local';
        }
        return prev === 'rclone' ? 'split' : prev;
      });
    }
  }, [focusPaneRequest, rcloneConfigured]);

  const fetchTransfers = useCallback(
    async (silent = false) => {
      if (!session || !sessionExists) return;
      if (!silent) setLoadingTransfers(true);
      try {
        const res = await api.jasnaRcloneTransfers(session);
        const list = res.transfers || [];
        setTransfers(list);

        const prevMap = prevStagesRef.current;
        const nextMap: Record<string, string> = {};
        let shouldRefreshLocal = false;
        let shouldRefreshRclone = false;

        for (const job of list) {
          nextMap[job.id] = job.stage;
          const prevStage = prevMap[job.id];
          const wasActive = prevStage === 'queued' || prevStage === 'running';
          const isTerminal =
            job.stage === 'succeeded' ||
            job.stage === 'partial' ||
            job.stage === 'failed' ||
            job.stage === 'cancelled';

          if (wasActive && isTerminal) {
            if (job.stage === 'succeeded' || job.stage === 'partial') {
              if (job.direction === 'local_to_rclone') {
                shouldRefreshRclone = true;
                if (job.op === 'move') shouldRefreshLocal = true;
              } else if (job.direction === 'rclone_to_local') {
                shouldRefreshLocal = true;
                if (job.op === 'move') shouldRefreshRclone = true;
              } else if (job.direction === 'rclone_to_rclone') {
                shouldRefreshRclone = true;
              }
            }
            if (job.stage === 'succeeded') {
              pushToast({
                type: 'success',
                title: `传输完成 (${job.completed}/${job.total})`,
                detail: `目标路径: ${job.dest_dir}`,
              });
            } else if (job.stage === 'partial') {
              pushToast({
                type: 'info',
                title: `传输部分完成 (${job.completed}/${job.total})`,
                detail: job.error || `目标路径: ${job.dest_dir}`,
              });
            } else if (job.stage === 'failed') {
              pushToast({
                type: 'error',
                title: '传输失败',
                detail: job.error || job.dest_dir,
              });
            }
          }
        }
        prevStagesRef.current = nextMap;

        if (shouldRefreshLocal) {
          setLocalRefreshToken((v) => v + 1);
        }
        if (shouldRefreshRclone) {
          setRcloneRefreshToken((v) => v + 1);
        }
      } catch {
        // Ignore silent errors when worker has not yet initialized or rclone is unconfigured.
      } finally {
        if (!silent) setLoadingTransfers(false);
      }
    },
    [session, sessionExists, pushToast]
  );

  useEffect(() => {
    if (!visible || !session || !sessionExists || !rcloneConfigured) return;
    void fetchTransfers(true);
  }, [visible, session, sessionExists, rcloneConfigured, fetchTransfers]);

  const hasActiveTransfers = useMemo(
    () => transfers.some((t) => t.stage === 'queued' || t.stage === 'running'),
    [transfers]
  );

  useEffect(() => {
    if (!visible || !session || !sessionExists || !rcloneConfigured || !hasActiveTransfers) return;
    const timer = window.setInterval(() => {
      void fetchTransfers(true);
    }, 1500);
    return () => window.clearInterval(timer);
  }, [visible, session, sessionExists, rcloneConfigured, hasActiveTransfers, fetchTransfers]);

  const submitTransfer = async (params: {
    direction: RcloneTransferDirection;
    op: RcloneTransferOp;
    overwrite: boolean;
    sourceDir: string;
    destDir: string;
    items: { path: string; name: string; is_dir: boolean }[];
  }) => {
    if (!session || !sessionExists || !params.items.length) return;
    setSubmittingTransfer(true);
    try {
      const res = await api.jasnaSubmitRcloneTransfer(session, {
        direction: params.direction,
        op: params.op,
        overwrite: params.overwrite,
        source_dir: params.sourceDir,
        dest_dir: params.destDir,
        sources: params.items.map((it) => ({ path: it.path, is_dir: it.is_dir, name: it.name })),
      });
      const job = res.transfer;
      prevStagesRef.current[job.id] = job.stage;
      setTransfers((prev) => [job, ...prev.filter((x) => x.id !== job.id)]);
      setQueueCollapsed(false);
      setTransferDialog(null);
      pushToast({
        type: 'success',
        title: `已提交后台传输 (${job.total} 项)`,
        detail: `${params.op === 'move' ? '移动' : '复制'}至 ${job.dest_dir}`,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '提交传输任务失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSubmittingTransfer(false);
    }
  };

  const handleRequestTransferToRclone = (
    items: { path: string; name: string; is_dir: boolean }[],
    mode: 'quick_copy' | 'dialog'
  ) => {
    if (!items.length) return;
    const targetRclone = rcloneCwd || rcloneDefaultPath || rcloneRemote || rcloneRemotes[0] || 'gdrive:';
    if (mode === 'quick_copy' && rcloneCwd) {
      void submitTransfer({
        direction: 'local_to_rclone',
        op: 'copy',
        overwrite: false,
        sourceDir: localCwd,
        destDir: targetRclone,
        items,
      });
      return;
    }
    setTransferDialog({
      direction: 'local_to_rclone',
      op: 'copy',
      overwrite: false,
      sourceDir: localCwd,
      destDir: targetRclone,
      items,
    });
  };

  const handleRequestTransferToLocal = (
    items: { path: string; name: string; is_dir: boolean }[],
    mode: 'quick_copy' | 'dialog'
  ) => {
    if (!items.length) return;
    const targetLocal = localCwd || sessionInfo?.work_dir || '/content';
    if (mode === 'quick_copy' && localCwd) {
      void submitTransfer({
        direction: 'rclone_to_local',
        op: 'copy',
        overwrite: false,
        sourceDir: rcloneCwd,
        destDir: targetLocal,
        items,
      });
      return;
    }
    setTransferDialog({
      direction: 'rclone_to_local',
      op: 'copy',
      overwrite: false,
      sourceDir: rcloneCwd,
      destDir: targetLocal,
      items,
    });
  };

  const handleCancelTransfer = async (transferId: string) => {
    try {
      await api.jasnaCancelRcloneTransfer(session, transferId);
      pushToast({ type: 'info', title: '已发送取消指令' });
      await fetchTransfers(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '取消传输失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleDeleteTransfer = async (transferId: string) => {
    try {
      await api.jasnaDeleteRcloneTransfer(session, transferId);
      setTransfers((prev) => prev.filter((t) => t.id !== transferId));
    } catch (err) {
      pushToast({
        type: 'error',
        title: '删除记录失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleClearCompleted = async () => {
    try {
      await api.jasnaClearRcloneTransfers(session);
      setTransfers((prev) => prev.filter((t) => t.stage === 'queued' || t.stage === 'running'));
    } catch (err) {
      pushToast({
        type: 'error',
        title: '清理记录失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleRetryTransfer = (job: RcloneTransferJob) => {
    const failedItems = job.items.filter((it) => it.stage !== 'succeeded');
    const retrySources = (failedItems.length > 0 ? failedItems : job.items).map((it) => ({
      path: it.source_path,
      name: it.name,
      is_dir: it.is_dir,
    }));
    void submitTransfer({
      direction: job.direction,
      op: job.op,
      overwrite: job.overwrite,
      sourceDir: job.source_dir || '',
      destDir: job.dest_dir,
      items: retrySources,
    });
  };

  const activeCount = transfers.filter((t) => t.stage === 'queued' || t.stage === 'running').length;

  const presetDestDirs = useMemo(() => {
    if (!transferDialog) return [];
    if (transferDialog.direction === 'rclone_to_local') {
      return Array.from(
        new Set(
          [
            localCwd,
            sessionInfo?.work_dir,
            sessionInfo?.download_dir,
            sessionInfo?.output_dir,
            '/content',
          ].filter((v): v is string => Boolean(v && v.trim()))
        )
      );
    }
    return Array.from(
      new Set(
        [
          rcloneCwd,
          rcloneDefaultPath,
          rcloneRemote,
          ...rcloneRemotes,
        ].filter((v): v is string => Boolean(v && v.trim()))
      )
    );
  }, [transferDialog, localCwd, rcloneCwd, rcloneDefaultPath, rcloneRemote, rcloneRemotes, sessionInfo]);

  return (
    <div className="space-y-4">
      {/* Unified Workspace Bridge Bar (only when rclone is configured) */}
      {rcloneConfigured && (
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/75 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-950 border border-slate-200 dark:border-slate-800 p-1 text-xs">
            <button
              type="button"
              onClick={() => {
                userPickedLayoutRef.current = true;
                setLayout('local');
              }}
              className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                effectiveLayout === 'local'
                  ? 'bg-amber-500 text-slate-950'
                  : 'text-slate-500 hover:text-slate-300'
              }`}
            >
              <HardDrive className="w-3.5 h-3.5" />
              <span>仅节点本地</span>
            </button>
            <button
              type="button"
              onClick={() => {
                userPickedLayoutRef.current = true;
                setLayout('split');
              }}
              className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                effectiveLayout === 'split'
                  ? 'bg-sky-500 text-slate-950'
                  : 'text-slate-500 hover:text-slate-300'
              }`}
            >
              <Columns2 className="w-3.5 h-3.5" />
              <span>双栏对照</span>
            </button>
            <button
              type="button"
              onClick={() => {
                userPickedLayoutRef.current = true;
                setLayout('rclone');
              }}
              className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                effectiveLayout === 'rclone'
                  ? 'bg-emerald-500 text-slate-950'
                  : 'text-slate-500 hover:text-slate-300'
              }`}
            >
              <Cloud className="w-3.5 h-3.5" />
              <span>仅 rclone 云盘</span>
            </button>
          </div>

          <div className="flex flex-wrap items-center gap-2 text-xs min-w-0">
            <div className="hidden md:flex items-center gap-1.5 px-2.5 py-1 rounded-xl bg-slate-100/80 dark:bg-slate-950/70 border border-slate-200/80 dark:border-slate-800 font-mono text-[11px] max-w-[520px]">
              <span className="text-amber-600 dark:text-amber-300 truncate max-w-[200px]" title={localCwd}>
                {localCwd}
              </span>
              <ArrowLeftRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
              <span className="text-emerald-600 dark:text-emerald-400 truncate max-w-[220px]" title={rcloneCwd || '未加载'}>
                {rcloneCwd || '云盘目录待加载'}
              </span>
            </div>

            <button
              type="button"
              onClick={() => setQueueCollapsed((v) => !v)}
              className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-xl border text-[11px] font-medium cursor-pointer ${
                activeCount > 0
                  ? 'border-amber-500/40 bg-amber-500/15 text-amber-600 dark:text-amber-300'
                  : 'border-slate-200 dark:border-slate-800 bg-slate-100/80 dark:bg-slate-950/70 text-slate-600 dark:text-slate-300'
              }`}
            >
              {activeCount > 0 ? (
                <Loader2 className="w-3.5 h-3.5 animate-spin" />
              ) : (
                <ArrowLeftRight className="w-3.5 h-3.5" />
              )}
              <span>{activeCount > 0 ? `传输中 ${activeCount}` : `传输队列 (${transfers.length})`}</span>
            </button>
          </div>
        </div>
      )}

      {/* Dual or Single Pane Area */}
      <div
        className={
          effectiveLayout === 'split'
            ? 'grid grid-cols-1 lg:grid-cols-2 gap-4 items-stretch'
            : 'grid grid-cols-1 gap-4'
        }
      >
        {(effectiveLayout === 'local' || effectiveLayout === 'split') && (
          <FileManagerPanel
            session={session}
            sessionExists={sessionExists}
            defaultPath={sessionInfo?.work_dir}
            compact={false}
            splitMode={effectiveLayout === 'split'}
            externalRefreshToken={localRefreshToken}
            onCwdChange={setLocalCwd}
            rcloneTargetDir={rcloneConfigured ? rcloneCwd || undefined : undefined}
            onUploadCountChange={onUploadCountChange}
            onRequestTransferToRclone={rcloneConfigured ? handleRequestTransferToRclone : undefined}
            onCreateJasnaTask={
              onCreateJasnaTask ? (paths) => onCreateJasnaTask({ source: 'node', session, paths }) : undefined
            }
            managedTasks={managedTasks}
            sharedClipboard={rcloneConfigured ? sharedClipboard : null}
            onSetSharedClipboard={rcloneConfigured ? setSharedClipboard : undefined}
            onPasteFromRclone={
              rcloneConfigured
                ? (destLocalDir) => {
                    if (!sharedClipboard || sharedClipboard.source !== 'rclone') return;
                    const op: RcloneTransferOp = sharedClipboard.op === 'cut' ? 'move' : 'copy';
                    void submitTransfer({
                      direction: 'rclone_to_local',
                      op,
                      overwrite: false,
                      sourceDir: sharedClipboard.sourceDir,
                      destDir: destLocalDir,
                      items: sharedClipboard.items,
                    });
                    if (sharedClipboard.op === 'cut') {
                      setSharedClipboard(null);
                    }
                  }
                : undefined
            }
            onDropFromRclone={
              rcloneConfigured
                ? (items, destLocalDir) => {
                    void submitTransfer({
                      direction: 'rclone_to_local',
                      op: 'copy',
                      overwrite: false,
                      sourceDir: rcloneCwd,
                      destDir: destLocalDir,
                      items,
                    });
                  }
                : undefined
            }
          />
        )}

        {rcloneConfigured && (effectiveLayout === 'rclone' || effectiveLayout === 'split') && (
          <RcloneFilesPanel
            session={session}
            sessionExists={sessionExists}
            visible={visible}
            splitMode={effectiveLayout === 'split'}
            externalRefreshToken={rcloneRefreshToken}
            localTargetDir={localCwd || undefined}
            onCwdChange={(p, remote, remotes, defaultPath) => {
              setRcloneCwd(p);
              if (remote) setRcloneRemote(remote);
              if (remotes) setRcloneRemotes(remotes);
              if (defaultPath) setRcloneDefaultPath(defaultPath);
            }}
            onConfigChanged={(configured, remotes) => {
              if (!configured) {
                setRcloneProbeState('unconfigured');
                setLayout('local');
                setRcloneCwd('');
                setRcloneRemote('');
                setRcloneRemotes([]);
                setRcloneDefaultPath('');
                setSharedClipboard(null);
                setTransferDialog(null);
              } else {
                setRcloneProbeState('configured');
                setRcloneRemotes(remotes);
              }
            }}
            onNavigateJasna={onNavigateJasna}
            onRequestTransferToLocal={handleRequestTransferToLocal}
            managedTasks={managedTasks}
            onCreateJasnaTask={
              onCreateJasnaTask ? (paths) => onCreateJasnaTask({ source: 'rclone', session, paths }) : undefined
            }
            sharedClipboard={sharedClipboard}
            onSetSharedClipboard={setSharedClipboard}
            onPasteFromLocal={(destRcloneDir) => {
              if (!sharedClipboard || sharedClipboard.source !== 'local') return;
              const op: RcloneTransferOp = sharedClipboard.op === 'cut' ? 'move' : 'copy';
              void submitTransfer({
                direction: 'local_to_rclone',
                op,
                overwrite: false,
                sourceDir: sharedClipboard.sourceDir,
                destDir: destRcloneDir,
                items: sharedClipboard.items,
              });
              if (sharedClipboard.op === 'cut') {
                setSharedClipboard(null);
              }
            }}
            onPasteFromRclone={(destRcloneDir) => {
              if (!sharedClipboard || sharedClipboard.source !== 'rclone') return;
              const op: RcloneTransferOp = sharedClipboard.op === 'cut' ? 'move' : 'copy';
              void submitTransfer({
                direction: 'rclone_to_rclone',
                op,
                overwrite: false,
                sourceDir: sharedClipboard.sourceDir,
                destDir: destRcloneDir,
                items: sharedClipboard.items,
              });
              if (sharedClipboard.op === 'cut') {
                setSharedClipboard(null);
              }
            }}
            onDropFromLocal={(items, destRcloneDir) => {
              void submitTransfer({
                direction: 'local_to_rclone',
                op: 'copy',
                overwrite: false,
                sourceDir: localCwd,
                destDir: destRcloneDir,
                items,
              });
            }}
          />
        )}
      </div>

      {/* Docked Transfer Queue */}
      {(rcloneConfigured || transfers.length > 0) && (
        <TransferQueuePanel
          session={session}
          transfers={transfers}
          loading={loadingTransfers}
          collapsed={queueCollapsed}
          onToggleCollapse={() => setQueueCollapsed((v) => !v)}
          onRefresh={() => void fetchTransfers(false)}
          onCancel={(id) => void handleCancelTransfer(id)}
          onDelete={(id) => void handleDeleteTransfer(id)}
          onClearCompleted={() => void handleClearCompleted()}
          onRetry={handleRetryTransfer}
        />
      )}

      {/* On-demand rclone Setup Modal for unconfigured nodes */}
      <RcloneRemoteManagerModal
        open={setupModalOpen}
        session={session}
        initialTab="add"
        onClose={() => setSetupModalOpen(false)}
        onUpdated={(updatedCfg) => {
          const nextRemotes = updatedCfg.remotes || [];
          const configured = Boolean(updatedCfg.exists && nextRemotes.length > 0);
          if (configured) {
            setRcloneProbeState('configured');
            setRcloneRemotes(nextRemotes);
            setLayout('split');
            setRcloneRefreshToken((v) => v + 1);
            setSetupModalOpen(false);
          } else {
            setRcloneProbeState('unconfigured');
            setRcloneRemotes([]);
            setLayout('local');
          }
        }}
      />

      {/* Transfer Confirmation / Options Modal */}
      <Modal
        open={transferDialog !== null}
        onClose={() => setTransferDialog(null)}
        busy={submittingTransfer}
        maxWidth="xl"
        title={
          transferDialog?.direction === 'local_to_rclone'
            ? '复制 / 移动本地文件到 rclone 云盘'
            : transferDialog?.direction === 'rclone_to_local'
            ? '复制 / 移动云盘文件到节点本地'
            : '云盘间复制 / 移动'
        }
      >
        {transferDialog && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void submitTransfer({
                direction: transferDialog.direction,
                op: transferDialog.op,
                overwrite: transferDialog.overwrite,
                sourceDir: transferDialog.sourceDir,
                destDir: transferDialog.destDir.trim(),
                items: transferDialog.items,
              });
            }}
            className="space-y-4 text-xs"
          >
            {/* Selected items summary */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 p-2.5 space-y-1">
              <div className="text-[11px] font-semibold text-slate-500">
                已选择 {transferDialog.items.length} 项
              </div>
              <div className="space-y-1 max-h-28 overflow-y-auto">
                {transferDialog.items.slice(0, 6).map((it) => (
                  <div key={it.path} className="flex items-center gap-1.5 font-mono text-[11px] text-slate-700 dark:text-slate-200">
                    <Folder className={`w-3.5 h-3.5 shrink-0 ${it.is_dir ? 'text-amber-500' : 'text-sky-400'}`} />
                    <span className="truncate">{it.name}</span>
                  </div>
                ))}
                {transferDialog.items.length > 6 && (
                  <div className="text-[11px] text-slate-400">
                    另有 {transferDialog.items.length - 6} 项...
                  </div>
                )}
              </div>
            </div>

            {/* Destination Directory */}
            <div>
              <label className="block text-slate-500 dark:text-slate-400 mb-1">
                {transferDialog.direction === 'rclone_to_local' ? '本地目标目录路径' : 'rclone 云盘目标目录（如 gdrive:Jasna/inputs）'}
              </label>
              <input
                autoFocus
                required
                value={transferDialog.destDir}
                onChange={(e) => setTransferDialog({ ...transferDialog, destDir: e.target.value })}
                className={`${INPUT_SM_CLASS} font-mono`}
              />
              {presetDestDirs.length > 0 && (
                <div className="flex flex-wrap gap-1.5 mt-2">
                  {presetDestDirs.map((preset) => (
                    <button
                      key={preset}
                      type="button"
                      onClick={() => setTransferDialog({ ...transferDialog, destDir: preset })}
                      className="px-2 py-0.5 rounded bg-slate-100 dark:bg-slate-800 text-slate-700 dark:text-slate-300 hover:bg-slate-200 dark:hover:bg-slate-700 font-mono text-[11px] cursor-pointer"
                    >
                      {preset}
                    </button>
                  ))}
                </div>
              )}
            </div>

            {/* Operation Mode */}
            <div className="space-y-1.5">
              <label className="block text-slate-500 dark:text-slate-400">传输方式</label>
              <div className="grid grid-cols-2 gap-2">
                <button
                  type="button"
                  onClick={() => setTransferDialog({ ...transferDialog, op: 'copy' })}
                  className={`px-3 py-2 rounded-xl border text-left cursor-pointer ${
                    transferDialog.op === 'copy'
                      ? 'border-emerald-500 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 font-semibold'
                      : 'border-slate-200 dark:border-slate-800 hover:bg-slate-50 dark:hover:bg-slate-800/50'
                  }`}
                >
                  <div>复制 (Copy)</div>
                  <div className="text-[10px] text-slate-400 font-normal">保留源文件，安全拷贝</div>
                </button>
                <button
                  type="button"
                  onClick={() => setTransferDialog({ ...transferDialog, op: 'move' })}
                  className={`px-3 py-2 rounded-xl border text-left cursor-pointer ${
                    transferDialog.op === 'move'
                      ? 'border-amber-500 bg-amber-500/10 text-amber-700 dark:text-amber-300 font-semibold'
                      : 'border-slate-200 dark:border-slate-800 hover:bg-slate-50 dark:hover:bg-slate-800/50'
                  }`}
                >
                  <div>移动 (Move)</div>
                  <div className="text-[10px] text-slate-400 font-normal">传输成功后删除源文件</div>
                </button>
              </div>
            </div>

            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={transferDialog.overwrite}
                onChange={(e) => setTransferDialog({ ...transferDialog, overwrite: e.target.checked })}
                className={CHECKBOX_CLASS}
              />
              <span>覆盖目标目录中已存在的同名文件</span>
            </label>

            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={() => setTransferDialog(null)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                取消
              </button>
              <button
                type="submit"
                disabled={submittingTransfer}
                className="px-4 py-2 rounded-xl text-xs font-semibold bg-emerald-500 hover:bg-emerald-400 text-slate-950 cursor-pointer disabled:opacity-50"
              >
                {submittingTransfer ? '提交中...' : '开始传输'}
              </button>
            </div>
          </form>
        )}
      </Modal>
    </div>
  );
};
