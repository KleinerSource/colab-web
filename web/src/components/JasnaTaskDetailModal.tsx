import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  Check,
  Clock,
  CloudUpload,
  Copy,
  Edit3,
  FileText,
  Film,
  KeyRound,
  Loader2,
  Play,
  RotateCcw,
  Send,
  Server,
  Square,
  TerminalSquare,
  Trash2,
  X,
} from 'lucide-react';
import type {
  JasnaGPUStatus,
  JasnaTaskStatus,
  ManagedTask,
  NodeScheduleCandidate,
  OutputMediaInfo,
} from '../types';
import { TaskStageProgress } from './TaskStageProgress';
import { Modal } from './ui/Modal';
import {
  ACTIVE_TASK_STAGES,
  formatBitrate,
  formatBytes,
  formatCompactModelLabel,
  formatDispatchModeLabel,
  formatFPS,
  formatFrameCount,
  formatInputSourceLabel,
  formatMediaDuration,
  formatMediaSummaryParts,
  formatPctValue,
  formatResolution,
  formatTaskDuration,
  formatTaskTime,
  formatUploadModeLabel,
  getTaskItemStageBadge,
  getTaskStageMeta,
  isNodeLocalManagedTask,
  managedTaskToJasnaStatus,
  parseTaskRemainingTime,
} from '../constants/jasna';

interface JasnaTaskDetailModalProps {
  task: JasnaTaskStatus | null;
  managedTask?: ManagedTask | null;
  nodeCandidates?: NodeScheduleCandidate[];
  session: string;
  gpus?: JasnaGPUStatus[];
  supportsMultiGPU?: boolean;
  concurrencyFull: boolean;
  activeTaskCount: number;
  maxConcurrent: number;
  hasRunningTasks: boolean;
  startingTaskId: string;
  cancellingTaskId: string;
  resumingTaskId: string;
  deletingTaskId?: string;
  onClose: () => void;
  onOpenTerminal: (session: string, tabId: string, title: string) => void;
  onOpenLogs: (taskId: string) => void;
  onConfirmPrompt: (taskId: string, answer?: string) => void;
  onStartTask: (task: JasnaTaskStatus) => void;
  onCancelTask: (task: JasnaTaskStatus) => void;
  onResumeTask: (task: JasnaTaskStatus) => void;
  onRetryUpload: (taskId: string) => void;
  onDeleteTask?: (task: JasnaTaskStatus) => void;
  onRetryManaged?: (
    task: ManagedTask,
    mode: 'redispatch' | 'resume_in_place',
    targetNode?: string,
  ) => void;
  onCancelManaged?: (task: ManagedTask) => void;
  onDeleteManaged?: (task: ManagedTask) => void;
  onCloneManaged?: (task: ManagedTask) => void;
  onEditManaged?: (task: ManagedTask) => void;
  onRetryUploadManaged?: (id: string) => void;
  onConfirmManaged?: (id: string, answer?: string) => void;
  onOpenManagedLogs?: (id: string) => void;
}

export function resolveUploadTargetDisplayPath(
  destDir: string,
  outputPath: string,
  uploadSuffix: string,
  inputSource?: string,
  outputDir?: string,
): string {
  const cleanDest = destDir.trim().replace(/\/+$/, '');
  if (!cleanDest) return '';
  if (inputSource === 'batch' || inputSource === 'dir') {
    return cleanDest;
  }
  const cleanOut = outputPath.trim().replace(/[\\/]+$/, '');
  const cleanOutDir = (outputDir || '').trim().replace(/[\\/]+$/, '');
  if (!cleanOut || (cleanOutDir && cleanOut === cleanOutDir)) {
    return cleanDest;
  }
  const lastSep = Math.max(cleanOut.lastIndexOf('/'), cleanOut.lastIndexOf('\\'));
  const baseName = lastSep >= 0 ? cleanOut.slice(lastSep + 1) : cleanOut;
  if (!baseName || baseName === '.' || baseName === '..') {
    return cleanDest;
  }

  let uploadName = baseName;
  const rawSuf = uploadSuffix.trim();
  if (rawSuf) {
    const suf = rawSuf.startsWith('.') ? rawSuf : `.${rawSuf}`;
    if (baseName !== suf && baseName.endsWith(suf)) {
      uploadName = baseName;
    } else if (baseName.startsWith('.') && !baseName.slice(1).includes('.')) {
      uploadName = `${baseName}${suf}`;
    } else {
      const dot = baseName.lastIndexOf('.');
      uploadName = dot >= 0 ? `${baseName.slice(0, dot)}${suf}` : `${baseName}${suf}`;
    }
  }

  if (cleanDest.endsWith(`/${uploadName}`) || cleanDest.endsWith(`:${uploadName}`)) {
    return cleanDest;
  }
  if (cleanDest.endsWith(':')) {
    return `${cleanDest}${uploadName}`;
  }
  return `${cleanDest}/${uploadName}`;
}

interface ResolvedMediaSummary {
  file_size_bytes: number;
  media_duration_sec: number;
  frame_count: number;
  fps: number;
  video_width: number;
  video_height: number;
  bitrate_bps: number;
  videoCount: number;
  isMulti: boolean;
}

interface MediaMetricLike {
  file_size_bytes?: number;
  media_duration_sec?: number;
  frame_count?: number;
  fps?: number;
  video_width?: number;
  video_height?: number;
  bitrate_bps?: number;
}

function resolveAggregateMediaSummary(params: {
  inputSource: string;
  fileSizeBytes?: number;
  mediaDurationSec?: number;
  frameCount?: number;
  fps?: number;
  videoWidth?: number;
  videoHeight?: number;
  bitrateBps?: number;
  inputItem?: MediaMetricLike;
  inputItems?: MediaMetricLike[];
  items?: MediaMetricLike[];
  totalItems?: number;
}): ResolvedMediaSummary {
  const isMulti = params.inputSource === 'batch' || params.inputSource === 'dir';
  const list =
    params.items && params.items.length > 0
      ? params.items
      : params.inputItems && params.inputItems.length > 0
        ? params.inputItems
        : [];
  let sumSize = 0;
  let sumDur = 0;
  let sumFrames = 0;
  let commonFPS = 0;
  let fpsUniform = true;
  let commonW = 0;
  let commonH = 0;
  let resUniform = true;
  let brWeightedSum = 0;
  let brDurWeight = 0;
  let brSimpleSum = 0;
  let brCount = 0;

  for (const it of list) {
    if ((it.file_size_bytes || 0) > 0) sumSize += it.file_size_bytes!;
    if ((it.media_duration_sec || 0) > 0) sumDur += it.media_duration_sec!;
    if ((it.frame_count || 0) > 0) sumFrames += it.frame_count!;
    if ((it.fps || 0) > 0) {
      if (commonFPS === 0) {
        commonFPS = it.fps!;
      } else if (Math.abs(it.fps! - commonFPS) > 0.01) {
        fpsUniform = false;
      }
    }
    if ((it.video_width || 0) > 0 && (it.video_height || 0) > 0) {
      if (commonW === 0) {
        commonW = it.video_width!;
        commonH = it.video_height!;
      } else if (it.video_width !== commonW || it.video_height !== commonH) {
        resUniform = false;
      }
    }
    if ((it.bitrate_bps || 0) > 0) {
      if ((it.media_duration_sec || 0) > 0) {
        brWeightedSum += it.bitrate_bps! * it.media_duration_sec!;
        brDurWeight += it.media_duration_sec!;
      }
      brSimpleSum += it.bitrate_bps!;
      brCount += 1;
    }
  }

  const finalSize = sumSize || params.fileSizeBytes || params.inputItem?.file_size_bytes || 0;
  const finalDur = sumDur || params.mediaDurationSec || params.inputItem?.media_duration_sec || 0;
  const resolvedW =
    (list.length > 0 ? (resUniform ? commonW : 0) : 0) ||
    params.videoWidth ||
    params.inputItem?.video_width ||
    0;
  const resolvedH =
    (list.length > 0 ? (resUniform ? commonH : 0) : 0) ||
    params.videoHeight ||
    params.inputItem?.video_height ||
    0;
  const computedBitrate =
    (brDurWeight > 0
      ? Math.round(brWeightedSum / brDurWeight)
      : brCount > 0
        ? Math.round(brSimpleSum / brCount)
        : 0) ||
    params.bitrateBps ||
    params.inputItem?.bitrate_bps ||
    (finalSize > 0 && finalDur > 0 ? Math.round((finalSize * 8) / finalDur) : 0);

  return {
    file_size_bytes: finalSize,
    media_duration_sec: finalDur,
    frame_count: sumFrames || params.frameCount || params.inputItem?.frame_count || 0,
    fps:
      (list.length > 0 ? (fpsUniform ? commonFPS : 0) : 0) ||
      params.fps ||
      params.inputItem?.fps ||
      0,
    video_width: resolvedW > 0 && resolvedH > 0 ? resolvedW : 0,
    video_height: resolvedW > 0 && resolvedH > 0 ? resolvedH : 0,
    bitrate_bps: computedBitrate,
    videoCount: Math.max(params.totalItems || 0, list.length),
    isMulti,
  };
}

function resolveOutputMediaSummary(params: {
  inputSource: string;
  outputMedia?: OutputMediaInfo;
  items?: Array<{ output_media?: OutputMediaInfo }>;
}): ResolvedMediaSummary {
  const outputItems = (params.items || [])
    .map((it) => it.output_media)
    .filter((om): om is OutputMediaInfo => Boolean(om));
  return resolveAggregateMediaSummary({
    inputSource: params.inputSource,
    fileSizeBytes: params.outputMedia?.file_size_bytes,
    mediaDurationSec: params.outputMedia?.media_duration_sec,
    frameCount: params.outputMedia?.frame_count,
    fps: params.outputMedia?.fps,
    videoWidth: params.outputMedia?.video_width,
    videoHeight: params.outputMedia?.video_height,
    bitrateBps: params.outputMedia?.bitrate_bps,
    items: outputItems,
    totalItems: outputItems.length,
  });
}

function renderMediaBadgeStrip(
  label: string,
  summary: ResolvedMediaSummary,
  opts?: { accentLabel?: boolean },
) {
  const parts = formatMediaSummaryParts(summary);
  if (parts.length === 0) return null;
  const resText = formatResolution(summary.video_width, summary.video_height);
  const brText = formatBitrate(summary.bitrate_bps);
  return (
    <div className="flex flex-col sm:flex-row sm:items-center gap-1.5">
      <span
        className={`sm:w-20 shrink-0 text-[11px] font-medium select-none ${
          opts?.accentLabel
            ? 'text-emerald-600 dark:text-emerald-400'
            : 'text-slate-500 dark:text-slate-400'
        }`}
      >
        {label}
      </span>
      <div className="flex flex-wrap items-center gap-1.5 min-w-0 flex-1 text-[11px] font-mono">
        {summary.isMulti && summary.videoCount > 0 && (
          <span className="px-1.5 py-0.5 rounded bg-slate-200/70 dark:bg-slate-800 text-slate-700 dark:text-slate-200">
            共 {summary.videoCount} 部
          </span>
        )}
        {formatBytes(summary.file_size_bytes) && (
          <span className="px-1.5 py-0.5 rounded bg-sky-500/10 border border-sky-500/20 text-sky-600 dark:text-sky-300">
            大小 {formatBytes(summary.file_size_bytes)}
          </span>
        )}
        {formatMediaDuration(summary.media_duration_sec) && (
          <span className="px-1.5 py-0.5 rounded bg-emerald-500/10 border border-emerald-500/20 text-emerald-600 dark:text-emerald-300">
            时长 {formatMediaDuration(summary.media_duration_sec)}
          </span>
        )}
        {formatFrameCount(summary.frame_count) && (
          <span className="px-1.5 py-0.5 rounded bg-violet-500/10 border border-violet-500/20 text-violet-600 dark:text-violet-300">
            帧数 {formatFrameCount(summary.frame_count)}
          </span>
        )}
        {formatFPS(summary.fps) && (
          <span className="px-1.5 py-0.5 rounded bg-amber-500/10 border border-amber-500/20 text-amber-600 dark:text-amber-300">
            {formatFPS(summary.fps)}
          </span>
        )}
        {resText && (
          <span className="px-1.5 py-0.5 rounded bg-indigo-500/10 border border-indigo-500/20 text-indigo-600 dark:text-indigo-300">
            分辨率 {resText}
          </span>
        )}
        {brText && (
          <span className="px-1.5 py-0.5 rounded bg-teal-500/10 border border-teal-500/20 text-teal-600 dark:text-teal-300">
            码率 {brText}
          </span>
        )}
      </div>
    </div>
  );
}

export const JasnaTaskDetailModal: React.FC<JasnaTaskDetailModalProps> = ({
  task,
  managedTask = null,
  nodeCandidates = [],
  session,
  gpus = [],
  supportsMultiGPU = false,
  concurrencyFull,
  activeTaskCount,
  maxConcurrent,
  hasRunningTasks,
  startingTaskId,
  cancellingTaskId,
  resumingTaskId,
  deletingTaskId,
  onClose,
  onOpenTerminal,
  onOpenLogs,
  onConfirmPrompt,
  onStartTask,
  onCancelTask,
  onResumeTask,
  onRetryUpload,
  onDeleteTask,
  onRetryManaged,
  onCancelManaged,
  onDeleteManaged,
  onCloneManaged,
  onEditManaged,
  onRetryUploadManaged,
  onConfirmManaged,
  onOpenManagedLogs,
}) => {
  const [reassignNode, setReassignNode] = useState('');
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  useEffect(() => {
    setReassignNode('');
    setCopiedKey(null);
  }, [managedTask?.id, task?.id]);

  const handleCopyPath = (key: string, text: string) => {
    if (!text) return;
    try {
      void navigator.clipboard?.writeText(text);
    } catch {
      // Ignore clipboard permission errors
    }
    setCopiedKey(key);
    window.setTimeout(() => {
      setCopiedKey((prev) => (prev === key ? null : prev));
    }, 1500);
  };

  const renderPathRow = (
    key: string,
    label: string,
    value: React.ReactNode,
    opts?: { valueClassName?: string; copyText?: string },
  ) => (
    <div
      key={key}
      className="flex items-start gap-2 rounded-lg bg-white/80 dark:bg-slate-900/50 border border-slate-200/80 dark:border-slate-800/80 px-2.5 py-1.5 text-[11px]"
    >
      <span className="w-24 sm:w-28 shrink-0 text-slate-500 select-none leading-5">{label}</span>
      <span
        className={`min-w-0 flex-1 font-mono break-all leading-5 ${
          opts?.valueClassName || 'text-slate-700 dark:text-slate-300'
        }`}
      >
        {value}
      </span>
      {opts?.copyText && (
        <button
          type="button"
          onClick={() => handleCopyPath(key, opts.copyText!)}
          title="复制路径"
          aria-label={`复制${label}`}
          className="shrink-0 p-1 rounded text-slate-400 hover:text-slate-700 dark:hover:text-slate-200 hover:bg-slate-200/60 dark:hover:bg-slate-800 cursor-pointer"
        >
          {copiedKey === key ? (
            <Check className="w-3.5 h-3.5 text-emerald-500" />
          ) : (
            <Copy className="w-3.5 h-3.5" />
          )}
        </button>
      )}
    </div>
  );

  useEffect(() => {
    if (!task && !managedTask) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [task, managedTask, onClose]);

  const adaptedManaged = useMemo(
    () => (managedTask ? managedTaskToJasnaStatus(managedTask) : null),
    [managedTask],
  );

  if (managedTask && adaptedManaged) {
    const liveDisplayTask = task || adaptedManaged;
    const stageMeta = getTaskStageMeta(liveDisplayTask);
    const isRunning = managedTask.state === 'running' || managedTask.state === 'dispatching';
    const isQueued = managedTask.state === 'pending' || managedTask.state === 'paused';
    const isTerminal =
      managedTask.state === 'succeeded' ||
      managedTask.state === 'failed' ||
      managedTask.state === 'cancelled';
    const isStuckUploadRetry =
      (liveDisplayTask.stage === 'retrying' && liveDisplayTask.last_stage === 'uploading') ||
      (managedTask.stage === 'retrying' && managedTask.last_stage === 'uploading');
    const displayDurationSec = Math.max(task?.duration_sec || 0, managedTask.duration_sec || 0);
    const readyCandidates = nodeCandidates.filter((n) =>
      managedTask.spec.mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run,
    );
    const selectableNodes =
      readyCandidates.length > 0
        ? readyCandidates
        : nodeCandidates.filter((n) => n.online && n.jasna_installed);
    const spec = managedTask.spec;
    const gpuIdxStr = (task?.gpu_index || managedTask.assigned_gpu || '').trim();
    const matchedGPU =
      supportsMultiGPU && gpuIdxStr
        ? gpus.find((g, idx) => String(g.index ?? idx) === gpuIdxStr)
        : undefined;
    const sourceDisplay =
      managedTask.input_item?.url ||
      managedTask.input_item?.rclone_path ||
      managedTask.input_item?.path ||
      managedTask.input_dir ||
      (managedTask.input_items && managedTask.input_items.length > 0
        ? `${managedTask.input_items.length} 个输入 (${managedTask.input_items
            .slice(0, 2)
            .map((i) => i.file_name || i.path || i.rclone_path || i.url)
            .filter(Boolean)
            .join(', ')})`
        : '-');
    const managedMediaSummary = resolveAggregateMediaSummary({
      inputSource: managedTask.input_source,
      fileSizeBytes: managedTask.file_size_bytes || task?.file_size_bytes,
      mediaDurationSec: managedTask.media_duration_sec || task?.media_duration_sec,
      frameCount: managedTask.frame_count || task?.frame_count,
      fps: managedTask.fps || task?.fps,
      videoWidth: managedTask.video_width || task?.video_width,
      videoHeight: managedTask.video_height || task?.video_height,
      bitrateBps: managedTask.bitrate_bps || task?.bitrate_bps,
      inputItem: managedTask.input_item,
      inputItems: managedTask.input_items,
      items:
        managedTask.items && managedTask.items.length > 0
          ? managedTask.items
          : task?.items,
      totalItems: managedTask.total_items || task?.total_items,
    });
    const managedOutputMediaSummary = resolveOutputMediaSummary({
      inputSource: managedTask.input_source,
      outputMedia: managedTask.output_media || task?.output_media,
      items:
        managedTask.items && managedTask.items.length > 0
          ? managedTask.items
          : task?.items,
    });
    const hasManagedOutputMedia = formatMediaSummaryParts(managedOutputMediaSummary).length > 0;
    const resolvedOutputPath = task?.output_path || managedTask.output_path || task?.output_dir || '';
    const resolvedRemotePath = task?.remote_path || managedTask.remote_path || '';
    const effectiveUploadMode = (
      task?.upload_mode ||
      managedTask.effective_upload_mode ||
      spec.upload_mode ||
      ''
    ).toLowerCase();
    const effectiveAutoUpload =
      spec.mode === 'run' &&
      (task ? task.auto_upload : spec.auto_upload) &&
      effectiveUploadMode !== 'none';
    const effectiveUploadDest =
      (task && task.mode === 'run' && task.auto_upload
        ? task.upload_mode === 'local_dir'
          ? task.local_copy_dir
          : task.drive_dest
        : '') ||
      managedTask.effective_upload_dest ||
      (effectiveUploadMode === 'local_dir' ? spec.local_copy_dir : spec.drive_dest) ||
      '';
    const effectiveUploadSuffix = task
      ? task.upload_suffix ?? ''
      : managedTask.effective_upload_suffix !== undefined
        ? managedTask.effective_upload_suffix
        : spec.upload_suffix ?? '';
    const effectiveUploadDisplayPath = resolveUploadTargetDisplayPath(
      effectiveUploadDest,
      resolvedOutputPath,
      effectiveUploadSuffix,
      managedTask.input_source,
      task?.output_dir,
    );
    const uploadChannelLabel =
      effectiveUploadMode && effectiveUploadMode !== 'none'
        ? formatUploadModeLabel(effectiveUploadMode)
        : '';
    const isPendingDynamicNodeUpload =
      !task &&
      !managedTask.assigned_node &&
      managedTask.dispatch.mode !== 'pinned' &&
      effectiveAutoUpload &&
      !effectiveUploadMode &&
      !effectiveUploadDisplayPath;
    const activeStepDetail =
      (liveDisplayTask.stages || []).find((s) => s.status === 'active')?.detail ||
      liveDisplayTask.progress_text;
    const etaInfo = isRunning
      ? parseTaskRemainingTime(activeStepDetail, {
          stage: liveDisplayTask.stage,
          model: liveDisplayTask.model,
        })
      : null;

    const assignedNodeCand = managedTask.assigned_node
      ? nodeCandidates.find((n) => n.node_key === managedTask.assigned_node)
      : undefined;
    const detailColabRemSec =
      assignedNodeCand?.colab_remaining_hours !== undefined &&
      assignedNodeCand.colab_remaining_hours !== null
        ? assignedNodeCand.colab_remaining_hours * 3600
        : undefined;

    return (
      <Modal
        open
        onClose={onClose}
        maxWidth="5xl"
        bodyClassName="p-4 sm:p-5 space-y-4"
        icon={<Film className="w-4 h-4 text-emerald-600 dark:text-emerald-400" />}
        title={managedTask.title || formatCompactModelLabel(spec.model, spec.model_label)}
        subtitle={
          <div className="flex flex-wrap items-center gap-1.5 text-xs pt-0.5">
            <span className="font-mono font-semibold text-slate-700 dark:text-slate-300">{managedTask.id}</span>
            <span
              className={`inline-flex items-center justify-center h-5 px-1.5 rounded-md border text-[10px] leading-none font-medium whitespace-nowrap ${
                spec.mode === 'trial'
                  ? 'border-amber-500/30 bg-amber-500/15 text-amber-700 dark:text-amber-400'
                  : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
              }`}
            >
              {spec.mode === 'trial' ? '试用测速' : '正式修复'}
            </span>
            <span className="inline-flex items-center justify-center h-5 px-1.5 rounded-md border border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-400 text-[10px] leading-none font-medium whitespace-nowrap">
              {formatDispatchModeLabel(managedTask.dispatch.mode)}
            </span>
            <span className="inline-flex items-center justify-center h-5 px-1.5 rounded-md border border-slate-300 dark:border-slate-600/40 bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300 text-[10px] leading-none whitespace-nowrap">
              {formatInputSourceLabel(managedTask.input_source)}
            </span>
            {managedTask.assigned_node && (
              <span className="inline-flex items-center justify-center gap-1 h-5 px-1.5 rounded-md bg-emerald-500/15 text-emerald-700 dark:text-emerald-400 text-[10px] leading-none font-mono border border-emerald-500/30 whitespace-nowrap">
                <Server className="w-3 h-3 shrink-0" />
                {managedTask.assigned_node_name || managedTask.assigned_node}
              </span>
            )}
            {etaInfo && (
              <span
                title={etaInfo.tooltip}
                className="inline-flex items-center justify-center gap-1 h-5 px-1.5 rounded-md bg-sky-500/10 text-sky-700 dark:text-sky-300 text-[10px] leading-none font-medium border border-sky-500/30 whitespace-nowrap"
              >
                <Clock className="w-2.5 h-2.5 shrink-0" />
                <span>{etaInfo.primaryLabel}</span>
              </span>
            )}
            {managedTask.assigned_gpu && (
              <span className="inline-flex items-center justify-center h-5 px-1.5 rounded-md bg-violet-500/15 text-violet-700 dark:text-violet-400 text-[10px] leading-none font-mono font-semibold border border-violet-500/30 whitespace-nowrap">
                GPU #{managedTask.assigned_gpu}
              </span>
            )}
            {managedTask.external && (
              <span className="inline-flex items-center justify-center h-5 px-1.5 rounded-md bg-amber-500/15 text-amber-700 dark:text-amber-400 text-[10px] leading-none font-medium border border-amber-500/30 whitespace-nowrap">
                节点独立
              </span>
            )}
            {(managedTask.resume_count ?? 0) > 0 && (
              <span className="inline-flex items-center justify-center h-5 px-1.5 rounded-md bg-amber-500/15 text-amber-700 dark:text-amber-400 text-[10px] leading-none font-semibold border border-amber-500/30 whitespace-nowrap">
                已恢复 {managedTask.resume_count} 次
              </span>
            )}
          </div>
        }
        headerExtra={
          <span
            className={`inline-flex items-center justify-center h-6 px-2.5 rounded-full border text-xs leading-none font-medium whitespace-nowrap ${
              managedTask.state === 'paused'
                ? 'bg-slate-200 dark:bg-slate-600/25 text-slate-700 dark:text-slate-300 border-slate-300 dark:border-slate-600/40'
                : stageMeta.cls
            }`}
          >
            {managedTask.state === 'paused' ? '已暂停' : stageMeta.label}
          </span>
        }
        footer={
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              {managedTask.remote_task_id && onOpenManagedLogs && (
                <button
                  type="button"
                  onClick={() => onOpenManagedLogs(managedTask.id)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer font-medium"
                >
                  <FileText className="w-3.5 h-3.5 text-sky-600 dark:text-sky-400" /> 处理日志
                </button>
              )}
              {managedTask.assigned_node && (
                <button
                  type="button"
                  onClick={() =>
                    onOpenTerminal(
                      managedTask.assigned_node!,
                      task?.tab_id || '',
                      `Jasna-${managedTask.id.slice(-4)}`,
                    )
                  }
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-slate-200 dark:bg-slate-800 text-slate-800 dark:text-slate-200 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer font-medium"
                >
                  <TerminalSquare className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" /> 远程终端
                </button>
              )}
              {onCloneManaged && (
                <button
                  type="button"
                  onClick={() => onCloneManaged(managedTask)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer font-medium"
                >
                  <Copy className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" /> 复用配置
                </button>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {task && !task.local_only && task.stage === 'waiting' && (
                <button
                  type="button"
                  disabled={startingTaskId === task.id || concurrencyFull}
                  onClick={() => onStartTask(task)}
                  title={
                    concurrencyFull
                      ? `当前并发已满 (${activeTaskCount}/${maxConcurrent})，单激活码最多支持 3 个在线并发`
                      : '手动占用 1 个并发槽位立即并行执行该任务'
                  }
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-emerald-500/20 text-emerald-700 dark:text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer font-semibold"
                >
                  {startingTaskId === task.id ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <Play className="w-3.5 h-3.5 fill-current" />
                  )}
                  {startingTaskId === task.id ? '启动中...' : '并行执行'}
                </button>
              )}

              {isQueued && !managedTask.external && onEditManaged && (
                <button
                  type="button"
                  onClick={() => onEditManaged(managedTask)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-sky-500/15 text-sky-700 dark:text-sky-400 hover:bg-sky-500/25 cursor-pointer font-medium"
                >
                  <Edit3 className="w-3.5 h-3.5" /> 编辑策略
                </button>
              )}

              {(isQueued || isRunning) && (!managedTask.external || Boolean(managedTask.remote_task_id)) && onCancelManaged && (
                <button
                  type="button"
                  disabled={cancellingTaskId === managedTask.id}
                  onClick={() => onCancelManaged(managedTask)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-semibold"
                >
                  {cancellingTaskId === managedTask.id ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <Square className="w-3.5 h-3.5 fill-current" />
                  )}
                  {isQueued ? '取消等待' : '停止任务'}
                </button>
              )}

              {isTerminal && onRetryManaged && (
                <>
                  {(managedTask.resumable ||
                    ((managedTask.state === 'failed' || managedTask.state === 'cancelled') &&
                      !!managedTask.assigned_node &&
                      !!managedTask.remote_task_id)) && (
                    <button
                      type="button"
                      disabled={resumingTaskId === managedTask.id}
                      onClick={() => onRetryManaged(managedTask, 'resume_in_place')}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-amber-500/20 text-amber-700 dark:text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 cursor-pointer font-semibold"
                    >
                      <RotateCcw className="w-3.5 h-3.5" /> 恢复编码
                    </button>
                  )}

                  {!managedTask.external && (
                    <button
                      type="button"
                      disabled={resumingTaskId === managedTask.id}
                      onClick={() => onRetryManaged(managedTask, 'redispatch')}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-emerald-500/20 text-emerald-700 dark:text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer font-semibold"
                    >
                      <Send className="w-3.5 h-3.5" />{' '}
                      {isNodeLocalManagedTask(managedTask) ? '原节点重跑' : '自动重派'}
                    </button>
                  )}

                  {!managedTask.external && !isNodeLocalManagedTask(managedTask) && selectableNodes.length > 0 && (
                    <div className="inline-flex items-center gap-1 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900/70 px-1.5 py-0.5">
                      <select
                        value={reassignNode}
                        onChange={(e) => setReassignNode(e.target.value)}
                        className="bg-white dark:bg-slate-900 text-[11px] text-slate-800 dark:text-slate-200 focus:outline-none max-w-[140px] rounded px-1"
                      >
                        <option value="">选择节点...</option>
                        {selectableNodes.map((n) => (
                          <option key={n.node_key} value={n.node_key}>
                            {n.name}
                          </option>
                        ))}
                      </select>
                      <button
                        type="button"
                        disabled={!reassignNode || resumingTaskId === managedTask.id}
                        onClick={() => onRetryManaged(managedTask, 'redispatch', reassignNode)}
                        className="px-2 py-1 rounded-lg bg-sky-500/20 text-sky-700 dark:text-sky-400 hover:bg-sky-500/30 disabled:opacity-40 cursor-pointer text-[11px] font-medium"
                      >
                        换节点重跑
                      </button>
                    </div>
                  )}
                </>
              )}

              {(managedTask.state === 'succeeded' ||
                (managedTask.state === 'failed' && managedTask.last_stage === 'uploading') ||
                isStuckUploadRetry) &&
                managedTask.assigned_node &&
                Boolean(resolvedOutputPath || managedTask.output_path) &&
                spec.mode === 'run' &&
                onRetryUploadManaged && (
                  <button
                    type="button"
                    onClick={() => onRetryUploadManaged(managedTask.id)}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-indigo-500/15 text-indigo-700 dark:text-indigo-400 hover:bg-indigo-500/25 cursor-pointer font-medium"
                  >
                    <CloudUpload className="w-3.5 h-3.5" /> 重试上传
                  </button>
                )}

              {isTerminal && onDeleteManaged && (
                <button
                  type="button"
                  disabled={deletingTaskId === managedTask.id}
                  onClick={() => onDeleteManaged(managedTask)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-medium"
                >
                  {deletingTaskId === managedTask.id ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <Trash2 className="w-3.5 h-3.5" />
                  )}
                  删除记录
                </button>
              )}
            </div>
          </div>
        }
      >
        <TaskStageProgress
          task={liveDisplayTask}
          showPercent={false}
          colabRemainingSec={detailColabRemSec}
        />

        {managedTask.wait_reason && isQueued && (
          <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
            调度状态：{managedTask.wait_reason}
          </div>
        )}

        {/* Timing & Paths */}
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2.5 text-xs">
          {/* Zone 1: Timing overview tiles */}
          <div className="grid grid-cols-2 sm:grid-cols-4 gap-2 text-[11px]">
            <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
              <div className="text-slate-500">创建时间</div>
              <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                {formatTaskTime(managedTask.created_at)}
              </div>
            </div>
            <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
              <div className="text-slate-500">派发时间</div>
              <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                {managedTask.dispatched_at ? formatTaskTime(managedTask.dispatched_at) : '--'}
              </div>
            </div>
            <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
              <div className="text-slate-500">结束时间</div>
              <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                {managedTask.finished_at ? formatTaskTime(managedTask.finished_at) : '--'}
              </div>
            </div>
            <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
              <div className="text-slate-500">
                {isQueued ? '耗时' : isRunning ? '已耗时' : '总耗时'}
              </div>
              <div
                className={`font-mono font-semibold truncate ${
                  isQueued ? 'text-slate-500 dark:text-slate-400' : 'text-emerald-600 dark:text-emerald-400'
                }`}
              >
                {isQueued ? '待调度' : formatTaskDuration(displayDurationSec)}
              </div>
            </div>
          </div>

          {/* Zone 2: Source & encoded video metric pills */}
          {(formatMediaSummaryParts(managedMediaSummary).length > 0 || hasManagedOutputMedia) && (
            <div className="border-t border-slate-200/80 dark:border-slate-800/80 pt-2.5 space-y-2">
              {renderMediaBadgeStrip(
                `${hasManagedOutputMedia ? '源' : ''}${managedMediaSummary.isMulti ? '视频统计' : '视频信息'}`,
                managedMediaSummary,
              )}
              {renderMediaBadgeStrip(
                managedOutputMediaSummary.isMulti ? '编码后统计' : '编码后视频',
                managedOutputMediaSummary,
                { accentLabel: true },
              )}
            </div>
          )}

          {/* Zone 3: Structured path rows */}
          <div className="border-t border-slate-200/80 dark:border-slate-800/80 pt-2.5 space-y-1.5">
            {renderPathRow('managed-source', '输入来源', sourceDisplay, {
              copyText: sourceDisplay !== '-' ? sourceDisplay : undefined,
            })}
            {task?.input_path &&
              task.input_source !== 'dir' &&
              task.input_path !== sourceDisplay &&
              renderPathRow('managed-input-video', '输入视频', task.input_path, {
                copyText: task.input_path,
              })}
            {resolvedOutputPath &&
              renderPathRow('managed-output', '输出路径', resolvedOutputPath, {
                copyText: resolvedOutputPath,
              })}
            {resolvedRemotePath
              ? renderPathRow('managed-remote', '上传目录 (已上传)', resolvedRemotePath, {
                  valueClassName: 'text-indigo-600 dark:text-indigo-400',
                  copyText: resolvedRemotePath,
                })
              : spec.mode === 'run'
              ? effectiveAutoUpload && managedTask.state !== 'succeeded'
                ? isPendingDynamicNodeUpload
                  ? renderPathRow(
                      'managed-upload-policy',
                      '上传策略',
                      '按执行节点配置（派发后随分配设备生效）',
                      { valueClassName: 'text-sky-600 dark:text-sky-400 font-sans' },
                    )
                  : renderPathRow(
                      'managed-upload-target',
                      '当前上传路径',
                      `${effectiveUploadDisplayPath || '未配置路径'}${
                        uploadChannelLabel ? ` (${uploadChannelLabel})` : ''
                      }${
                        !managedTask.assigned_node && managedTask.dispatch.mode !== 'pinned'
                          ? ' · 派发后按执行节点生效'
                          : ''
                      }`,
                      {
                        valueClassName: 'text-sky-600 dark:text-sky-400',
                        copyText: effectiveUploadDisplayPath || undefined,
                      },
                    )
                : renderPathRow('managed-local-only', '上传目录', '仅保留本地（未上传云端）', {
                    valueClassName: 'text-rose-600 dark:text-rose-400 font-semibold font-sans',
                  })
              : null}
          </div>

          {/* Zone 4: Compact runtime metadata footer */}
          {((task && !task.local_only) ||
            (supportsMultiGPU && (gpuIdxStr || gpus.length > 1)) ||
            Boolean(managedTask.remote_task_id)) && (
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 pt-2 border-t border-slate-200/70 dark:border-slate-800/70 text-[11px] font-mono text-slate-500">
              {task && !task.local_only && (
                <span className="inline-flex items-center gap-1.5">
                  <span>tmux:</span>
                  <span className="text-slate-700 dark:text-slate-300">{task.tmux_session}</span>
                  <span
                    className={`px-1.5 py-0.5 rounded text-[10px] leading-none font-sans ${
                      task.tmux_alive
                        ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                        : 'bg-slate-200/80 dark:bg-slate-800 text-slate-500'
                    }`}
                  >
                    {task.tmux_alive ? '运行中' : '已退出'}
                  </span>
                </span>
              )}
              {supportsMultiGPU && (gpuIdxStr || gpus.length > 1) && (
                <span>
                  显卡:{' '}
                  <span className="text-slate-700 dark:text-slate-300">
                    {gpuIdxStr
                      ? `GPU #${gpuIdxStr}${matchedGPU ? ` (${matchedGPU.name})` : ''}`
                      : '自动选择空闲 GPU'}
                  </span>
                </span>
              )}
              {managedTask.remote_task_id && (
                <span>
                  远端 ID: <span className="text-slate-700 dark:text-slate-300">{managedTask.remote_task_id}</span>
                </span>
              )}
            </div>
          )}
        </div>

            {/* Full Local TaskSpec Parameter Grid */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2">
              <div className="text-xs font-semibold text-slate-700 dark:text-slate-300">本地持久化任务参数 (TaskSpec)</div>
              <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 gap-2 text-[11px]">
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">模型</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200 truncate">{spec.model}</div>
                </div>
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">封装 / 编码 / CQ</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200">
                    {spec.output_format || 'mp4'} · {spec.codec || 'hevc'} · CQ {spec.cq ?? 20}
                  </div>
                </div>
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">超分设定</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200">
                    {(() => {
                      const upscaleMode = (spec.upscale || 'none').trim().toLowerCase();
                      if (!upscaleMode || upscaleMode === 'none') {
                        return 'none (原分辨率)';
                      }
                      return `${spec.upscale}${spec.upscale_height ? ` (${spec.upscale_height}p)` : ''}`;
                    })()}
                  </div>
                </div>
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">LTX 选项</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200">
                    {spec.ltx_fast ? 'fast ' : ''}
                    {spec.ltx_large_canvas ? 'large ' : ''}
                    ovlp={spec.ltx_overlap ?? 17} seed={spec.ltx_seed ?? 0}
                  </div>
                </div>
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">VAE (Enc / Dec)</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                    {spec.ltx_vae_encoder || 'default'} / {spec.ltx_vae_decoder || 'default'}
                  </div>
                </div>
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">上传 & 清理</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                    {!spec.auto_upload || effectiveUploadMode === 'none' ? (
                      <span className="text-rose-600 dark:text-rose-400 font-semibold">仅保留本地</span>
                    ) : (
                      spec.upload_mode || '按节点配置'
                    )}{' '}
                    · {spec.cleanup_staged_input ? '清理暂存' : '保留暂存'}
                  </div>
                </div>
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">路径策略</div>
                  <div className="text-slate-700 dark:text-slate-300 truncate">由执行节点配置决定</div>
                </div>
              </div>
              <div className="flex flex-wrap gap-2 text-[11px] text-slate-500 dark:text-slate-400">
                <span>
                  故障重派:{' '}
                  <strong className="text-slate-800 dark:text-slate-200">
                    {managedTask.dispatch.allow_auto_reassign ? '允许' : '禁用'}
                  </strong>
                </span>
                {spec.upload_suffix && (
                  <span className="font-mono">后缀: {spec.upload_suffix}</span>
                )}
                {managedTask.dispatch.candidate_nodes &&
                  managedTask.dispatch.candidate_nodes.length > 0 && (
                    <span className="font-mono">
                      节点池: {managedTask.dispatch.candidate_nodes.join(', ')}
                    </span>
                  )}
              </div>
            </div>

            {managedTask.needs_confirm && (
              <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 flex items-center justify-between gap-2 text-xs">
                <span className="text-amber-300">检测到等待交互确认：{managedTask.confirm_prompt}</span>
                {onConfirmManaged && (
                  <button
                    type="button"
                    onClick={() => onConfirmManaged(managedTask.id, 'y')}
                    className="px-3 py-1 rounded-lg bg-amber-500 text-slate-950 font-semibold shrink-0 cursor-pointer"
                  >
                    发送 y 确认
                  </button>
                )}
              </div>
            )}

            {/* Batch / Dir Items Breakdown */}
            {managedTask.items && managedTask.items.length > 0 ? (
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 overflow-hidden">
                <div className="px-3.5 py-2 border-b border-slate-200 dark:border-slate-800 text-xs font-medium text-slate-400">
                  多部处理明细（已完成 {managedTask.completed_items ?? 0}/
                  {managedTask.total_items || managedTask.items.length}
                  {(managedTask.failed_items ?? 0) > 0 ? `，失败 ${managedTask.failed_items}` : ''}）
                </div>
                <div className="max-h-56 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/80 px-3.5">
                  {managedTask.items.map((it) => {
                    const itemLabel = getTaskItemStageBadge(it.stage, spec.model);
                    const baseName = it.input_path.split('/').pop() || it.input_path;
                    const fallbackInput =
                      managedTask.input_items?.find((inp) => inp.path === it.input_path) ||
                      managedTask.input_items?.[it.index];
                    const itemMetaParts = formatMediaSummaryParts({
                      file_size_bytes: it.file_size_bytes || fallbackInput?.file_size_bytes,
                      media_duration_sec: it.media_duration_sec || fallbackInput?.media_duration_sec,
                      frame_count: it.frame_count || fallbackInput?.frame_count,
                      fps: it.fps || fallbackInput?.fps,
                      video_width: it.video_width || fallbackInput?.video_width,
                      video_height: it.video_height || fallbackInput?.video_height,
                      bitrate_bps: it.bitrate_bps || fallbackInput?.bitrate_bps,
                    });
                    const itemOutputParts = it.output_media ? formatMediaSummaryParts(it.output_media) : [];
                    return (
                      <div key={`${managedTask.id}-it-${it.index}`} className="py-2 space-y-0.5 text-[11px]">
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5 min-w-0 flex-1">
                            <span className="font-mono text-slate-400">#{it.index + 1}</span>
                            <span className="font-mono truncate font-medium" title={it.input_path}>
                              {baseName}
                            </span>
                            <span className={`px-1.5 py-0.5 rounded-full border text-[10px] shrink-0 ${itemLabel.cls}`}>
                              {itemLabel.text}
                            </span>
                          </div>
                          <span className="font-mono text-slate-400 shrink-0">
                            {formatPctValue(it.progress)}
                          </span>
                        </div>
                        {itemMetaParts.length > 0 && (
                          <div className="font-mono text-[10px] text-cyan-600 dark:text-cyan-400">
                            {itemOutputParts.length > 0 ? '源: ' : ''}
                            {itemMetaParts.join(' · ')}
                          </div>
                        )}
                        {itemOutputParts.length > 0 && (
                          <div className="font-mono text-[10px] text-emerald-600 dark:text-emerald-400">
                            编码后: {itemOutputParts.join(' · ')}
                          </div>
                        )}
                        {(it.remote_path || it.error || it.detail) && (
                          <div
                            className={`font-mono text-[10px] break-all ${
                              it.stage === 'failed' ? 'text-rose-400' : 'text-slate-500'
                            }`}
                          >
                            {it.error || (it.remote_path ? `GD: ${it.remote_path}` : it.detail)}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            ) : managedTask.input_items && managedTask.input_items.length > 0 ? (
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 overflow-hidden">
                <div className="px-3.5 py-2 border-b border-slate-200 dark:border-slate-800 text-xs font-medium text-slate-400">
                  队列视频明细（共 {managedTask.input_items.length} 部）
                </div>
                <div className="max-h-56 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/80 px-3.5">
                  {managedTask.input_items.map((inp, idx) => {
                    const rawPath = inp.path || inp.rclone_path || inp.url || inp.file_name || '';
                    const baseName = inp.file_name || rawPath.split('/').pop() || rawPath || `video_${idx + 1}`;
                    const itemMetaParts = formatMediaSummaryParts(inp);
                    return (
                      <div key={`${managedTask.id}-inp-${idx}`} className="py-2 space-y-0.5 text-[11px]">
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-1.5 min-w-0 flex-1">
                            <span className="font-mono text-slate-400">#{idx + 1}</span>
                            <span className="font-mono truncate font-medium" title={rawPath}>
                              {baseName}
                            </span>
                            <span className="px-1.5 py-0.5 rounded-full border text-[10px] shrink-0 text-slate-400 bg-slate-700/30 border-slate-700/60">
                              排队
                            </span>
                          </div>
                        </div>
                        {itemMetaParts.length > 0 && (
                          <div className="font-mono text-[10px] text-cyan-600 dark:text-cyan-400">
                            {itemMetaParts.join(' · ')}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            ) : null}

            {/* Attempts Timeline */}
            {managedTask.attempts && managedTask.attempts.length > 0 && (
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 overflow-hidden">
                <div className="px-3.5 py-2 border-b border-slate-200 dark:border-slate-800 text-xs font-medium text-slate-400">
                  调度执行记录（共 {managedTask.attempts.length} 次尝试）
                </div>
                <div className="divide-y divide-slate-200/70 dark:divide-slate-800/80 px-3.5">
                  {managedTask.attempts.map((att) => (
                    <div
                      key={`${managedTask.id}-att-${att.attempt}`}
                      className="py-2 flex flex-col sm:flex-row sm:items-center justify-between gap-1 text-[11px]"
                    >
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="font-mono text-slate-500 dark:text-slate-400">#{att.attempt}</span>
                        <span className="font-mono font-semibold text-slate-800 dark:text-slate-200">
                          {att.node_name || att.node_key}
                        </span>
                        {att.gpu_index && (
                          <span className="font-mono text-violet-400">GPU #{att.gpu_index}</span>
                        )}
                        {(att.assigned_key_name || att.assigned_key_id) && (
                          <span className="inline-flex items-center gap-0.5 font-mono text-amber-600 dark:text-amber-300">
                            <KeyRound className="w-2.5 h-2.5 shrink-0" />
                            {att.assigned_key_name || att.assigned_key_id}
                          </span>
                        )}
                        <span
                          className={`px-1.5 py-0.5 rounded border text-[10px] ${
                            att.status === 'succeeded'
                              ? 'border-emerald-500/30 bg-emerald-500/15 text-emerald-400'
                              : att.status === 'failed'
                              ? 'border-rose-500/30 bg-rose-500/15 text-rose-400'
                              : att.status === 'cancelled'
                              ? 'border-slate-600/40 bg-slate-800 text-slate-300'
                              : 'border-sky-500/30 bg-sky-500/15 text-sky-400'
                          }`}
                        >
                          {att.status}
                        </span>
                      </div>
                      <div className="font-mono text-[10px] text-slate-500">
                        {formatTaskTime(att.started_at)}
                        {att.duration_sec > 0 ? ` · ${formatTaskDuration(att.duration_sec)}` : ''}
                      </div>
                      {att.error && (
                        <div className="text-[10px] text-rose-400 break-all sm:col-span-2">
                          {att.error}
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}

            {managedTask.error && (managedTask.state === 'failed' || isQueued) && (
              <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3 text-xs text-rose-300 break-words flex items-start gap-2">
                <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5 text-rose-400" />
                <span>{managedTask.error}</span>
              </div>
            )}

      </Modal>
    );
  }

  if (!task) return null;

  const stageMeta = getTaskStageMeta(task);
  const isRunning = ACTIVE_TASK_STAGES.has(task.stage);
  const isBatchOrDir =
    task.input_source === 'batch' || task.input_source === 'dir' || (task.total_items ?? 0) > 1;
  const gpuIdxStr = (task.gpu_index || '').trim();
  const matchedGPU =
    supportsMultiGPU && gpuIdxStr
      ? gpus.find((g, idx) => String(g.index ?? idx) === gpuIdxStr)
      : undefined;

  return (
    <Modal
      open
      onClose={onClose}
      maxWidth="5xl"
      bodyClassName="p-4 sm:p-5 space-y-4"
      icon={<Film className="w-4 h-4 text-emerald-600 dark:text-emerald-400" />}
      title={formatCompactModelLabel(task.model, task.model_label)}
      subtitle={
        <div className="flex flex-wrap items-center gap-1.5 text-xs pt-0.5">
          <span className="font-mono font-semibold text-slate-700 dark:text-slate-300">{task.id}</span>
          <span
            className={`px-1.5 py-0.5 rounded-md border text-[10px] font-medium ${
              task.mode === 'trial'
                ? 'border-amber-500/30 bg-amber-500/15 text-amber-700 dark:text-amber-400'
                : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
            }`}
          >
            {task.mode === 'trial' ? '试用测速' : '正式修复'}
          </span>
          <span className="px-1.5 py-0.5 rounded-md border border-slate-300 dark:border-slate-600/40 bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300 text-[10px]">
            {formatInputSourceLabel(task.input_source)}
          </span>
          {session && (
            <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md bg-emerald-500/15 text-emerald-700 dark:text-emerald-400 text-[10px] font-mono border border-emerald-500/30">
              <Server className="w-3 h-3" />
              {session}
            </span>
          )}
          {supportsMultiGPU && gpuIdxStr && (
            <span className="px-1.5 py-0.5 rounded-md bg-violet-500/15 text-violet-700 dark:text-violet-400 text-[10px] font-mono font-semibold border border-violet-500/30">
              GPU #{gpuIdxStr}
            </span>
          )}
          {isBatchOrDir && (
            <span className="px-1.5 py-0.5 rounded-md bg-sky-500/15 text-sky-700 dark:text-sky-400 text-[10px] font-semibold border border-sky-500/30">
              {task.input_source === 'dir' ? '目录批处理' : '顺序队列'}{' '}
              {task.completed_items ?? 0}/{task.total_items || task.items?.length || 0}
            </span>
          )}
          {(task.resume_count ?? 0) > 0 && (
            <span className="px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-700 dark:text-amber-400 text-[10px] font-semibold border border-amber-500/30">
              已恢复 {task.resume_count} 次
            </span>
          )}
          {task.stage === 'waiting' && (
            <span className="px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-700 dark:text-amber-400 text-[10px] font-semibold border border-amber-500/30">
              等待队列 #{task.queue_position || 1}
            </span>
          )}
          {!task.tmux_alive &&
            (task.stage === 'failed' || task.stage === 'cancelled') &&
            task.has_resume_cache && (
              <span className="px-1.5 py-0.5 rounded-md bg-emerald-500/15 text-emerald-700 dark:text-emerald-400 text-[10px] font-medium border border-emerald-500/30">
                含断点缓存
              </span>
            )}
        </div>
      }
      headerExtra={
        <span
          className={`inline-flex items-center justify-center h-6 px-2.5 rounded-full border text-xs leading-none font-medium whitespace-nowrap ${stageMeta.cls}`}
        >
          {stageMeta.label}
        </span>
      }
      footer={
        <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            {!task.local_only && (
              <button
                type="button"
                onClick={() => onOpenLogs(task.id)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer font-medium"
              >
                <FileText className="w-3.5 h-3.5 text-sky-600 dark:text-sky-400" /> 处理日志
              </button>
            )}
            {!task.local_only && task.stage !== 'waiting' && (
              <button
                type="button"
                onClick={() => onOpenTerminal(session, task.tab_id, `Jasna-${task.id.slice(-4)}`)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-slate-200 dark:bg-slate-800 text-slate-800 dark:text-slate-200 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer font-medium"
              >
                <TerminalSquare className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" /> 远程终端
              </button>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {!task.local_only && task.stage === 'waiting' && (
              <>
                <button
                  type="button"
                  disabled={startingTaskId === task.id || concurrencyFull}
                  onClick={() => onStartTask(task)}
                  title={
                    concurrencyFull
                      ? `当前并发已满 (${activeTaskCount}/${maxConcurrent})，单激活码最多支持 3 个在线并发`
                      : '手动占用 1 个并发槽位立即并行执行该任务'
                  }
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-emerald-500/20 text-emerald-700 dark:text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer font-semibold"
                >
                  {startingTaskId === task.id ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <Play className="w-3.5 h-3.5 fill-current" />
                  )}
                  {startingTaskId === task.id ? '启动中...' : '并行执行'}
                </button>
                <button
                  type="button"
                  disabled={cancellingTaskId === task.id}
                  onClick={() => onCancelTask(task)}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-medium"
                >
                  <X className="w-3.5 h-3.5" /> 取消等待
                </button>
              </>
            )}

            {task.tmux_alive && (
              <button
                type="button"
                disabled={cancellingTaskId === task.id}
                onClick={() => onCancelTask(task)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-semibold"
              >
                {cancellingTaskId === task.id ? (
                  <Loader2 className="w-3.5 h-3.5 animate-spin" />
                ) : (
                  <Square className="w-3.5 h-3.5 fill-current" />
                )}
                {cancellingTaskId === task.id ? '停止中...' : '停止任务'}
              </button>
            )}

            {!task.local_only &&
              !task.tmux_alive &&
              (task.resumable || task.stage === 'failed' || task.stage === 'cancelled') && (
                <button
                  type="button"
                  disabled={resumingTaskId === task.id}
                  onClick={() => onResumeTask(task)}
                  title={
                    hasRunningTasks
                      ? '当前设备有运行中任务，恢复编码将自动加入等待队列（或稍后点击并行执行）'
                      : task.has_resume_cache
                      ? '复用已有 .jasna-resume 工作目录继续未完成部分'
                      : '在原任务工作目录原地重启任务'
                  }
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-amber-500/20 text-amber-700 dark:text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 cursor-pointer font-semibold"
                >
                  {resumingTaskId === task.id ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <RotateCcw className="w-3.5 h-3.5" />
                  )}
                  恢复编码
                </button>
              )}

            {!task.local_only &&
              task.output_path &&
              task.mode === 'run' &&
              ((!task.tmux_alive && (task.stage === 'succeeded' || (task.stage === 'failed' && task.last_stage === 'uploading'))) ||
                (task.stage === 'retrying' && task.last_stage === 'uploading')) && (
              <button
                type="button"
                onClick={() => onRetryUpload(task.id)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-indigo-500/15 text-indigo-700 dark:text-indigo-400 hover:bg-indigo-500/25 cursor-pointer font-medium"
              >
                <CloudUpload className="w-3.5 h-3.5" /> 重试上传
              </button>
            )}

            {!isRunning && task.stage !== 'waiting' && !task.tmux_alive && onDeleteTask && (
              <button
                type="button"
                disabled={deletingTaskId === task.id}
                onClick={() => onDeleteTask(task)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-medium"
              >
                {deletingTaskId === task.id ? (
                  <Loader2 className="w-3.5 h-3.5 animate-spin" />
                ) : (
                  <Trash2 className="w-3.5 h-3.5" />
                )}
                删除记录
              </button>
            )}
          </div>
        </div>
      }
    >
      <TaskStageProgress task={task} showPercent={false} />

      {/* Timing & Paths */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2.5 text-xs">
        <div className="grid grid-cols-2 sm:grid-cols-3 gap-2 text-[11px]">
          <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
            <div className="text-slate-500">{task.stage === 'waiting' ? '入队时间' : '开始时间'}</div>
            <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
              {task.stage === 'waiting'
                ? formatTaskTime(task.queued_at || task.created_at)
                : formatTaskTime(task.started_at || task.created_at)}
            </div>
          </div>
          <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
            <div className="text-slate-500">结束时间</div>
            <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
              {task.finished_at
                ? formatTaskTime(task.finished_at)
                : ['succeeded', 'failed', 'cancelled'].includes(task.stage)
                ? formatTaskTime(task.updated_at)
                : '--'}
            </div>
          </div>
          <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
            <div className="text-slate-500">
              {task.stage === 'waiting' ? '耗时' : isRunning ? '已耗时' : '总耗时'}
            </div>
            <div
              className={`font-mono font-semibold truncate ${
                task.stage === 'waiting'
                  ? 'text-slate-500 dark:text-slate-400'
                  : 'text-emerald-600 dark:text-emerald-400'
              }`}
            >
              {task.stage === 'waiting' ? '等待中' : formatTaskDuration(task.duration_sec)}
            </div>
          </div>
        </div>

        {(() => {
          const taskMediaSummary = resolveAggregateMediaSummary({
            inputSource: task.input_source,
            fileSizeBytes: task.file_size_bytes,
            mediaDurationSec: task.media_duration_sec,
            frameCount: task.frame_count,
            fps: task.fps,
            videoWidth: task.video_width,
            videoHeight: task.video_height,
            bitrateBps: task.bitrate_bps,
            items: task.items,
            totalItems: task.total_items,
          });
          const taskOutputSummary = resolveOutputMediaSummary({
            inputSource: task.input_source,
            outputMedia: task.output_media,
            items: task.items,
          });
          const hasSourceMedia = formatMediaSummaryParts(taskMediaSummary).length > 0;
          const hasOutputMedia = formatMediaSummaryParts(taskOutputSummary).length > 0;
          if (!hasSourceMedia && !hasOutputMedia) return null;
          return (
            <div className="border-t border-slate-200/80 dark:border-slate-800/80 pt-2.5 space-y-2">
              {renderMediaBadgeStrip(
                `${hasOutputMedia ? '源' : ''}${taskMediaSummary.isMulti ? '视频统计' : '视频信息'}`,
                taskMediaSummary,
              )}
              {renderMediaBadgeStrip(
                taskOutputSummary.isMulti ? '编码后统计' : '编码后视频',
                taskOutputSummary,
                { accentLabel: true },
              )}
            </div>
          );
        })()}

        <div className="border-t border-slate-200/80 dark:border-slate-800/80 pt-2.5 space-y-1.5">
          {(task.video_url || task.input_rclone_path) &&
            renderPathRow('standalone-src', '输入来源', task.video_url || task.input_rclone_path, {
              copyText: task.video_url || task.input_rclone_path,
            })}
          {task.input_dir &&
            renderPathRow('standalone-dir', '输入目录', task.input_dir, {
              copyText: task.input_dir,
            })}
          {task.input_path &&
            task.input_source !== 'dir' &&
            renderPathRow('standalone-input', '输入视频', task.input_path, {
              copyText: task.input_path,
            })}
          {(task.output_dir || task.output_path) &&
            renderPathRow('standalone-output', '输出路径', task.output_path || task.output_dir, {
              copyText: task.output_path || task.output_dir,
            })}
          {task.remote_path
            ? renderPathRow('standalone-remote', '上传目录 (已上传)', task.remote_path, {
                valueClassName: 'text-indigo-600 dark:text-indigo-400',
                copyText: task.remote_path,
              })
            : task.mode === 'run'
            ? task.auto_upload && task.upload_mode && task.upload_mode !== 'none' && task.stage !== 'succeeded'
              ? (() => {
                  const uploadTarget = resolveUploadTargetDisplayPath(
                    (task.upload_mode === 'local_dir' ? task.local_copy_dir : task.drive_dest) || '',
                    task.output_path || '',
                    task.upload_suffix || '',
                    task.input_source,
                    task.output_dir,
                  );
                  return renderPathRow(
                    'standalone-upload',
                    '当前上传路径',
                    `${uploadTarget || '未配置路径'} (${formatUploadModeLabel(task.upload_mode)})`,
                    {
                      valueClassName: 'text-sky-600 dark:text-sky-400',
                      copyText: uploadTarget || undefined,
                    },
                  );
                })()
              : renderPathRow('standalone-local-only', '上传目录', '仅保留本地（未上传云端）', {
                  valueClassName: 'text-rose-600 dark:text-rose-400 font-semibold font-sans',
                })
            : null}
        </div>

        {(!task.local_only || (supportsMultiGPU && (gpuIdxStr || gpus.length > 1))) && (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 pt-2 border-t border-slate-200/70 dark:border-slate-800/70 text-[11px] font-mono text-slate-500">
            {!task.local_only && (
              <span className="inline-flex items-center gap-1.5">
                <span>tmux:</span>
                <span className="text-slate-700 dark:text-slate-300">{task.tmux_session}</span>
                <span
                  className={`px-1.5 py-0.5 rounded text-[10px] leading-none font-sans ${
                    task.tmux_alive
                      ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                      : 'bg-slate-200/80 dark:bg-slate-800 text-slate-500'
                  }`}
                >
                  {task.tmux_alive ? '运行中' : '已退出'}
                </span>
              </span>
            )}
            {supportsMultiGPU && (gpuIdxStr || gpus.length > 1) && (
              <span>
                显卡:{' '}
                <span className="text-slate-700 dark:text-slate-300">
                  {gpuIdxStr
                    ? `GPU #${gpuIdxStr}${matchedGPU ? ` (${matchedGPU.name})` : ''}`
                    : '自动选择空闲 GPU'}
                </span>
              </span>
            )}
          </div>
        )}
      </div>

          {/* Runtime Task Parameters Grid */}
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2">
            <div className="text-xs font-semibold text-slate-700 dark:text-slate-300">任务运行参数</div>
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-2 text-[11px]">
              <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                <div className="text-slate-500">模型</div>
                <div className="font-mono text-slate-800 dark:text-slate-200 truncate" title={task.model}>
                  {task.model}
                </div>
              </div>
              <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                <div className="text-slate-500">运行模式</div>
                <div className="font-mono text-slate-800 dark:text-slate-200">
                  {task.mode === 'trial' ? '试用测速 (trial)' : '正式修复 (run)'}
                </div>
              </div>
              <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                <div className="text-slate-500">输入来源</div>
                <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                  {formatInputSourceLabel(task.input_source)}
                </div>
              </div>
              <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                <div className="text-slate-500">上传通道</div>
                <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                  {!task.auto_upload || (task.upload_mode || '').toLowerCase() === 'none' ? (
                    <span className="text-rose-600 dark:text-rose-400 font-semibold">仅保留本地</span>
                  ) : (
                    formatUploadModeLabel(task.upload_mode)
                  )}
                </div>
              </div>
              <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                <div className="text-slate-500">输出后缀</div>
                <div className="font-mono text-slate-800 dark:text-slate-200 truncate">
                  {task.upload_suffix || '默认/无后缀'}
                </div>
              </div>
              <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                <div className="text-slate-500">目标目录</div>
                <div
                  className="font-mono text-slate-800 dark:text-slate-200 truncate"
                  title={task.drive_dest || task.local_copy_dir || task.output_dir || '-'}
                >
                  {task.drive_dest || task.local_copy_dir || task.output_dir || '-'}
                </div>
              </div>
              {task.work_dir && (
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">工作目录</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200 truncate" title={task.work_dir}>
                    {task.work_dir}
                  </div>
                </div>
              )}
              {task.output_pattern && (
                <div className="rounded-lg bg-white dark:bg-slate-900/60 border border-slate-200 dark:border-slate-800 px-2.5 py-1.5">
                  <div className="text-slate-500">输出规则</div>
                  <div className="font-mono text-slate-800 dark:text-slate-200 truncate" title={task.output_pattern}>
                    {task.output_pattern}
                  </div>
                </div>
              )}
            </div>
          </div>

          {task.needs_confirm && (
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 flex items-center justify-between gap-2 text-xs">
              <span className="text-amber-300">检测到等待交互确认：{task.confirm_prompt}</span>
              <button
                type="button"
                onClick={() => onConfirmPrompt(task.id, 'y')}
                className="px-3 py-1 rounded-lg bg-amber-500 text-slate-950 font-semibold shrink-0 cursor-pointer"
              >
                发送 y 确认
              </button>
            </div>
          )}

          {/* Batch / Dir Items Breakdown */}
          {task.items && task.items.length > 0 && (
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 overflow-hidden">
              <div className="px-3.5 py-2 border-b border-slate-200 dark:border-slate-800 text-xs font-medium text-slate-400 flex items-center justify-between">
                <span>
                  多部处理明细（已完成 {task.completed_items ?? 0}/
                  {task.total_items || task.items.length}
                  {(task.failed_items ?? 0) > 0 ? `，失败 ${task.failed_items}` : ''}）
                </span>
              </div>
              <div className="max-h-64 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/80 px-3.5">
                {task.items.map((it) => {
                  const itemLabel = getTaskItemStageBadge(it.stage, task.model);
                  const baseName = it.input_path.split('/').pop() || it.input_path;
                  const itemMetaParts = formatMediaSummaryParts(it);
                  const itemOutputParts = it.output_media ? formatMediaSummaryParts(it.output_media) : [];
                  return (
                    <div key={`${task.id}-detail-it-${it.index}`} className="py-2 space-y-0.5 text-[11px]">
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex items-center gap-1.5 min-w-0 flex-1">
                          <span className="font-mono text-slate-400">#{it.index + 1}</span>
                          <span className="font-mono truncate font-medium" title={it.input_path}>
                            {baseName}
                          </span>
                          <span className={`px-1.5 py-0.5 rounded-full border text-[10px] shrink-0 ${itemLabel.cls}`}>
                            {itemLabel.text}
                          </span>
                        </div>
                        <span className="font-mono text-slate-400 shrink-0">
                          {formatPctValue(it.progress)}
                        </span>
                      </div>
                      {itemMetaParts.length > 0 && (
                        <div className="font-mono text-[10px] text-cyan-600 dark:text-cyan-400">
                          {itemOutputParts.length > 0 ? '源: ' : ''}
                          {itemMetaParts.join(' · ')}
                        </div>
                      )}
                      {itemOutputParts.length > 0 && (
                        <div className="font-mono text-[10px] text-emerald-600 dark:text-emerald-400">
                          编码后: {itemOutputParts.join(' · ')}
                        </div>
                      )}
                      {(it.remote_path || it.error || it.detail) && (
                        <div
                          className={`font-mono text-[10px] break-all ${
                            it.stage === 'failed' ? 'text-rose-400' : 'text-slate-500'
                          }`}
                        >
                          {it.error || (it.remote_path ? `GD: ${it.remote_path}` : it.detail)}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {task.error && task.stage === 'failed' && (
            <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3 text-xs text-rose-300 break-words flex items-start gap-2">
              <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5 text-rose-400" />
              <span>{task.error}</span>
            </div>
          )}

          {task.stage === 'cancelled' && !task.local_only && (
            <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-300 break-words">
              任务已手动停止，工作目录与断点缓存已保留，点击下方「恢复编码」即可原地恢复。
            </div>
          )}

    </Modal>
  );
};
