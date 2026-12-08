import React from 'react';
import { CheckCircle2, ChevronRight, Clock, Loader2, XCircle, Zap } from 'lucide-react';
import type { JasnaStageStep, JasnaTaskStatus } from '../types';
import {
  parseTaskProgressMetrics,
  parseTaskRemainingTime,
  stripStagePrefix,
  type TaskProgressMetrics,
  type TaskRemainingTimeInfo,
} from '../constants/jasna';

export interface TaskProgressMetricsLineProps {
  metrics: TaskProgressMetrics;
  etaInfo?: TaskRemainingTimeInfo | null;
  colabRemainingSec?: number | null;
  colabRemainingText?: string;
  rawTitle?: string;
  prefixLabel?: string;
  className?: string;
}

export const TaskProgressMetricsLine: React.FC<TaskProgressMetricsLineProps> = ({
  metrics,
  etaInfo,
  colabRemainingSec,
  colabRemainingText,
  rawTitle,
  prefixLabel,
  className = '',
}) => {
  const hasDistinctRunRemaining =
    Boolean(metrics.runRemainingLabel) &&
    Boolean(metrics.stageRemainingLabel) &&
    metrics.runRemainingLabel !== metrics.stageRemainingLabel;

  const COLAB_RECLAIM_WARN_MARGIN_SEC = 20 * 60;
  const effectiveRunRemainingSec =
    (metrics.runRemainingSec && metrics.runRemainingSec > 0 ? metrics.runRemainingSec : undefined) ??
    (etaInfo?.runRemainingSec && etaInfo.runRemainingSec > 0 ? etaInfo.runRemainingSec : undefined) ??
    (etaInfo?.isWholeRun && etaInfo.primarySec > 0 ? etaInfo.primarySec : undefined);
  const reclaimMarginSec =
    colabRemainingSec !== undefined &&
    colabRemainingSec !== null &&
    Number.isFinite(colabRemainingSec) &&
    effectiveRunRemainingSec !== undefined
      ? colabRemainingSec - effectiveRunRemainingSec
      : undefined;
  const exceedsColabReclaim = reclaimMarginSec !== undefined && reclaimMarginSec < 0;
  const nearColabReclaim =
    reclaimMarginSec !== undefined &&
    reclaimMarginSec >= 0 &&
    reclaimMarginSec < COLAB_RECLAIM_WARN_MARGIN_SEC;
  const totalRemToneCls = exceedsColabReclaim
    ? 'font-semibold text-rose-600 dark:text-rose-400'
    : nearColabReclaim
      ? 'font-semibold text-amber-600 dark:text-amber-400'
      : 'font-medium text-sky-600 dark:text-sky-400';
  const totalRemTooltip = exceedsColabReclaim
    ? `${etaInfo?.tooltip ? `${etaInfo.tooltip} · ` : ''}超过 Colab 预计回收剩余时间${colabRemainingText ? ` (${colabRemainingText})` : ''}，任务可能在完成前被回收`
    : nearColabReclaim
      ? `${etaInfo?.tooltip ? `${etaInfo.tooltip} · ` : ''}距 Colab 预计回收剩余时间不足 20 分钟${colabRemainingText ? `（节点剩 ${colabRemainingText}）` : ''}，请注意回收风险`
      : etaInfo?.tooltip;

  return (
    <div
      title={rawTitle}
      className={`flex flex-wrap items-center gap-x-2 gap-y-1 font-mono leading-relaxed min-w-0 flex-1 ${className}`.trim()}
    >
      {prefixLabel && (
        <span className="text-slate-600 dark:text-slate-300 whitespace-nowrap">
          [{prefixLabel}]
        </span>
      )}
      {metrics.stepRatio && (
        <span className="text-slate-600 dark:text-slate-300 tabular-nums whitespace-nowrap">
          进度 {metrics.stepRatio}
        </span>
      )}
      {metrics.speedLabel && (
        <span
          title={metrics.speedTooltip}
          className="inline-flex items-center gap-0.5 font-semibold text-emerald-600 dark:text-emerald-400 tabular-nums whitespace-nowrap"
        >
          <Zap className="w-3 h-3 shrink-0" />
          {metrics.speedLabel}
        </span>
      )}
      {metrics.stageElapsedLabel && (
        <span className="tabular-nums whitespace-nowrap">
          已用 {metrics.stageElapsedLabel}
        </span>
      )}
      {hasDistinctRunRemaining ? (
        <>
          <span className="tabular-nums whitespace-nowrap">
            本阶段剩 {metrics.stageRemainingLabel}
          </span>
          <span
            title={totalRemTooltip}
            className={`inline-flex items-center gap-0.5 ${totalRemToneCls} tabular-nums whitespace-nowrap`}
          >
            <Clock className="w-3 h-3 shrink-0" />
            总剩 {metrics.runRemainingLabel}
          </span>
        </>
      ) : metrics.runRemainingLabel ? (
        <span
          title={totalRemTooltip}
          className={`inline-flex items-center gap-0.5 ${totalRemToneCls} tabular-nums whitespace-nowrap`}
        >
          <Clock className="w-3 h-3 shrink-0" />
          剩余 {metrics.runRemainingLabel}
        </span>
      ) : metrics.stageRemainingLabel ? (
        etaInfo?.isWholeRun ? (
          <span
            title={totalRemTooltip}
            className={`inline-flex items-center gap-0.5 ${totalRemToneCls} tabular-nums whitespace-nowrap`}
          >
            <Clock className="w-3 h-3 shrink-0" />
            {etaInfo.primaryLabel}
          </span>
        ) : (
          <span title={etaInfo?.tooltip} className="tabular-nums whitespace-nowrap">
            本阶段剩 {metrics.stageRemainingLabel}
          </span>
        )
      ) : etaInfo ? (
        etaInfo.isWholeRun ? (
          <span
            title={totalRemTooltip}
            className={`inline-flex items-center gap-0.5 ${totalRemToneCls} tabular-nums whitespace-nowrap`}
          >
            <Clock className="w-3 h-3 shrink-0" />
            {etaInfo.primaryLabel}
          </span>
        ) : (
          <span title={etaInfo.tooltip} className="tabular-nums whitespace-nowrap">
            {etaInfo.primaryLabel}
          </span>
        )
      ) : null}
    </div>
  );
};

export interface TaskStageProgressProps {
  task: JasnaTaskStatus;
  compact?: boolean;
  showStepper?: boolean;
  showPercent?: boolean;
  colabRemainingSec?: number | null;
  colabRemainingText?: string;
}

const STAGE_THEME: Record<string, { bar: string; activePill: string; text: string }> = {
  downloading: {
    bar: 'bg-sky-500',
    activePill: 'border-sky-500/40 bg-sky-500/15 text-sky-400',
    text: 'text-sky-400',
  },
  activating: {
    bar: 'bg-amber-500',
    activePill: 'border-amber-500/40 bg-amber-500/15 text-amber-400',
    text: 'text-amber-400',
  },
  scanning: {
    bar: 'bg-sky-500',
    activePill: 'border-sky-500/40 bg-sky-500/15 text-sky-400',
    text: 'text-sky-400',
  },
  encoding: {
    bar: 'bg-violet-500',
    activePill: 'border-violet-500/40 bg-violet-500/15 text-violet-400',
    text: 'text-violet-400',
  },
  denoising: {
    bar: 'bg-emerald-500',
    activePill: 'border-emerald-500/40 bg-emerald-500/15 text-emerald-400',
    text: 'text-emerald-400',
  },
  processing: {
    bar: 'bg-emerald-500',
    activePill: 'border-emerald-500/40 bg-emerald-500/15 text-emerald-400',
    text: 'text-emerald-400',
  },
  upscaling: {
    bar: 'bg-fuchsia-500',
    activePill: 'border-fuchsia-500/40 bg-fuchsia-500/15 text-fuchsia-400',
    text: 'text-fuchsia-400',
  },
  exporting: {
    bar: 'bg-cyan-500',
    activePill: 'border-cyan-500/40 bg-cyan-500/15 text-cyan-400',
    text: 'text-cyan-400',
  },
  uploading: {
    bar: 'bg-indigo-500',
    activePill: 'border-indigo-500/40 bg-indigo-500/15 text-indigo-400',
    text: 'text-indigo-400',
  },
};

const SPEED_TEST_THEME = {
  bar: 'bg-orange-500',
  donePill: 'border-orange-500/35 bg-orange-500/10 text-orange-400',
  activePill: 'border-orange-500/45 bg-orange-500/15 text-orange-400',
  text: 'text-orange-400',
};

function buildFallbackStages(task: JasnaTaskStatus): JasnaStageStep[] {
  const steps: JasnaStageStep[] = [];
  const isLTX = task.model?.toLowerCase().startsWith('ltx');
  const isTrial = task.mode === 'trial';
  const isFailed = task.stage === 'failed' || task.stage === 'cancelled';
  const curKey = isFailed ? task.last_stage || (isLTX ? 'scanning' : 'processing') : task.stage;

  const includeActivating =
    task.mode === 'run' &&
    isLTX &&
    (task.stage === 'activating' || task.last_stage === 'activating');
  if (includeActivating) {
    steps.push({ key: 'activating', label: '在线激活', status: 'pending', progress: 0 });
  }
  if (isLTX) {
    steps.push(
      { key: 'scanning', label: '检测扫描', status: 'pending', progress: 0 },
      { key: 'encoding', label: 'VAE 编码', status: 'pending', progress: 0 },
      { key: 'denoising', label: 'AI 修复', status: 'pending', progress: 0 }
    );
    if (curKey === 'upscaling' || task.stage === 'upscaling' || task.last_stage === 'upscaling') {
      steps.push({ key: 'upscaling', label: '超分增强', status: 'pending', progress: 0 });
    }
    steps.push({ key: 'exporting', label: '合成导出', status: 'pending', progress: 0 });
  } else {
    steps.push({
      key: 'processing',
      label: isTrial ? '试用测速' : '推理修复',
      status: 'pending',
      progress: 0,
    });
    if (curKey === 'upscaling' || task.stage === 'upscaling' || task.last_stage === 'upscaling') {
      steps.push({ key: 'upscaling', label: '超分增强', status: 'pending', progress: 0 });
    }
    if (!isTrial) {
      steps.push({ key: 'exporting', label: '编码导出', status: 'pending', progress: 0 });
    }
  }
  if ((task.auto_upload && task.mode === 'run') || curKey === 'uploading') {
    steps.push({ key: 'uploading', label: '上传影片', status: 'pending', progress: 0 });
  }

  if (task.stage === 'succeeded') {
    return steps.map((s) => ({ ...s, status: 'done', progress: 100 }));
  }
  if (task.stage === 'waiting' || task.stage === 'queued') {
    return steps;
  }

  let targetKey = curKey;
  if (isLTX && targetKey === 'processing') {
    targetKey = 'scanning';
  } else if (!isLTX && ['scanning', 'encoding', 'denoising'].includes(targetKey)) {
    targetKey = 'processing';
  }

  let curIdx = steps.findIndex((s) => s.key === targetKey);
  if (curIdx < 0) curIdx = 0;

  return steps.map((s, idx) => {
    if (idx < curIdx) {
      return { ...s, status: 'done', progress: 100 };
    }
    if (idx === curIdx) {
      return {
        ...s,
        status: isFailed ? 'failed' : 'active',
        progress: task.progress || 0,
        detail: task.progress_text || '',
      };
    }
    return s;
  });
}

const SUB_STAGE_RE = /^子阶段\s*(\d+\/\d+)\s*/;

function parseSubStage(text?: string): { ratio: string; cleaned: string } {
  const raw = (text || '').trim();
  const match = raw.match(SUB_STAGE_RE);
  if (!match) return { ratio: '', cleaned: raw };
  return { ratio: match[1], cleaned: raw.slice(match[0].length).trim() };
}

function formatPct(pct: number): string {
  const clamped = Math.max(0, Math.min(100, pct));
  return Number.isInteger(clamped) ? `${clamped}%` : `${clamped.toFixed(1)}%`;
}

function formatCompactPct(pct: number): string {
  const clamped = Math.max(0, Math.min(100, pct));
  if (clamped >= 1 || clamped === 0) return `${Math.round(clamped)}%`;
  return `${clamped.toFixed(1)}%`;
}

export interface TaskStageStepperProps {
  task: JasnaTaskStatus;
  compact?: boolean;
}

function getCompactStepLabel(st: JasnaStageStep, task: JasnaTaskStatus): string {
  switch (st.key) {
    case 'downloading':
      return '拉取';
    case 'activating':
      return '激活';
    case 'scanning':
      return '检测';
    case 'encoding':
      return '编码';
    case 'denoising':
      return '修复';
    case 'processing':
      return task.mode === 'trial' ? '测速' : '修复';
    case 'upscaling':
      return '超分';
    case 'exporting':
      return task.model?.toLowerCase().startsWith('ltx') ? '合成' : '导出';
    case 'uploading':
      return '上传';
    default:
      return st.label;
  }
}

export const TaskStageStepper: React.FC<TaskStageStepperProps> = ({ task, compact = false }) => {
  const providedStages = task.stages || [];
  const stages = providedStages.length > 0 ? providedStages : buildFallbackStages(task);

  return (
    <div
      className={
        compact
          ? 'flex flex-wrap items-center gap-x-0.5 gap-y-1'
          : 'flex flex-wrap items-center gap-1'
      }
    >
      {stages.map((st, idx) => {
        const stepTheme = STAGE_THEME[st.key] || STAGE_THEME.processing;
        const isSpeedTest = Boolean(st.speed_test);
        let pillCls =
          'border-slate-200 dark:border-slate-800 bg-slate-100/80 dark:bg-slate-900/80 text-slate-400';
        if (st.status === 'done') {
          pillCls = isSpeedTest
            ? SPEED_TEST_THEME.donePill
            : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-500';
        } else if (st.status === 'active') {
          pillCls = `${isSpeedTest ? SPEED_TEST_THEME.activePill : stepTheme.activePill} font-semibold`;
        } else if (st.status === 'failed') {
          pillCls = 'border-rose-500/40 bg-rose-500/15 text-rose-400 font-semibold';
        }

        const stepDetailSource =
          st.detail || (st.status === 'active' || st.status === 'failed' ? task.progress_text : '');
        const stepSubRatio = st.key === 'processing' ? parseSubStage(stepDetailSource).ratio : '';
        const normalizedLabel =
          st.key === 'uploading' && st.label === '上传 GD' ? '上传影片' : st.label;
        const labelText = compact ? getCompactStepLabel(st, task) : normalizedLabel;
        const rawStepPct =
          st.status === 'done'
            ? 100
            : st.status === 'active' || st.status === 'failed'
            ? st.progress && st.progress > 0
              ? st.progress
              : task.progress ?? 0
            : 0;
        const exactPctText =
          st.status === 'active' || (st.status === 'failed' && rawStepPct > 0)
            ? formatPct(rawStepPct)
            : '';
        const stepPctText =
          st.status === 'active' || (st.status === 'failed' && rawStepPct > 0)
            ? compact
              ? formatCompactPct(rawStepPct)
              : formatPct(rawStepPct)
            : '';

        return (
          <React.Fragment key={st.key}>
            {idx > 0 && (
              <ChevronRight
                className={`${compact ? 'w-2.5 h-2.5' : 'w-3.5 h-3.5'} text-slate-400 dark:text-slate-600 shrink-0`}
              />
            )}
            <span
              title={`${isSpeedTest ? '测速 · ' : ''}${normalizedLabel}${exactPctText ? ` · ${exactPctText}` : st.status === 'done' ? ' · 100%' : ''}`}
              className={`inline-flex items-center justify-center whitespace-nowrap rounded-lg border leading-normal shrink-0 ${
                compact ? 'h-[22px] px-1.5 gap-1 text-[11px]' : 'h-6 px-2 gap-1 text-xs'
              } ${pillCls}`}
            >
              {st.status === 'done' && (
                <CheckCircle2 className={`${compact ? 'w-3 h-3' : 'w-3.5 h-3.5'} shrink-0`} />
              )}
              {st.status === 'active' && (
                <Loader2 className={`${compact ? 'w-3 h-3' : 'w-3.5 h-3.5'} animate-spin shrink-0`} />
              )}
              {st.status === 'failed' && (
                <XCircle className={`${compact ? 'w-3 h-3' : 'w-3.5 h-3.5'} shrink-0`} />
              )}
              {st.status === 'pending' && (
                <Clock className={`${compact ? 'w-3 h-3' : 'w-3.5 h-3.5'} shrink-0`} />
              )}
              <span>
                {stepSubRatio ? `${labelText}(${stepSubRatio})` : labelText}
                {stepPctText && <span className="ml-0.5 tabular-nums opacity-90">{stepPctText}</span>}
              </span>
            </span>
          </React.Fragment>
        );
      })}
    </div>
  );
};

export const TaskStageProgress: React.FC<TaskStageProgressProps> = ({
  task,
  compact = false,
  showStepper = true,
  showPercent = false,
  colabRemainingSec,
  colabRemainingText,
}) => {
  const providedStages = task.stages || [];
  const stages = providedStages.length > 0 ? providedStages : buildFallbackStages(task);
  const activeStep =
    stages.find((s) => s.status === 'active') ||
    stages.find((s) => s.status === 'failed') ||
    stages[stages.length - 1];

  const isWaiting = task.stage === 'waiting';
  const isTerminal = task.stage === 'succeeded' || task.stage === 'failed' || task.stage === 'cancelled';
  const rawPct = task.stage === 'succeeded' ? 100 : isWaiting ? 0 : activeStep?.progress ?? task.progress ?? 0;
  const clampedPct = Math.max(0, Math.min(100, rawPct));
  const indeterminate = !isTerminal && !isWaiting && clampedPct <= 0;

  const themeKey = activeStep?.key || (task.stage in STAGE_THEME ? task.stage : 'processing');
  const baseTheme = STAGE_THEME[themeKey] || STAGE_THEME.processing;
  const isSpeedTestActive = Boolean(activeStep?.speed_test) && !isTerminal && !isWaiting;
  const theme = isSpeedTestActive
    ? { bar: SPEED_TEST_THEME.bar, text: SPEED_TEST_THEME.text }
    : baseTheme;

  const barClass =
    task.stage === 'failed'
      ? 'bg-rose-500'
      : task.stage === 'cancelled'
      ? 'bg-slate-500'
      : isWaiting
      ? 'bg-amber-500/70'
      : theme.bar;

  const rawDetailText = isWaiting
    ? '等待前序任务完成（不占用并发槽位），可点击「并行执行」立即启动'
    : activeStep?.detail ||
      task.progress_text ||
      (task.stage === 'succeeded'
        ? task.remote_path
          ? `已上传: ${task.remote_path}`
          : '全部阶段已完成'
        : task.stage === 'queued'
        ? '等待后台启动...'
        : '');
  const isProcessingStep = !isWaiting && activeStep?.key === 'processing';
  const rawStepDetail = isProcessingStep ? parseSubStage(rawDetailText).cleaned : rawDetailText;
  const detailText =
    showStepper && !isWaiting
      ? stripStagePrefix(rawStepDetail, activeStep?.label)
      : rawStepDetail;
  const showStepPrefix =
    !showStepper &&
    !isWaiting &&
    Boolean(activeStep) &&
    !isProcessingStep &&
    !detailText.startsWith(`[${activeStep?.label ?? ''}]`) &&
    !detailText.startsWith(`${activeStep?.label ?? ''} (`);
  const progressMetrics =
    !isWaiting && !isTerminal ? parseTaskProgressMetrics(detailText) : null;
  const etaInfo =
    !isWaiting && !isTerminal
      ? parseTaskRemainingTime(rawDetailText, {
          stage: task.stage,
          model: task.model,
        })
      : null;

  return (
    <div className={compact ? 'space-y-1.5' : 'space-y-2.5'}>
      {/* Stage Stepper */}
      {showStepper && <TaskStageStepper task={task} compact={compact} />}

      {/* Progress Bar */}
      <div
        className={`${
          compact ? 'h-1.5' : 'h-2.5'
        } rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden relative`}
      >
        {indeterminate ? (
          <div className={`h-full w-1/3 rounded-full ${barClass} opacity-80`} />
        ) : (
          <div
            className={`h-full rounded-full transition-all duration-500 ${barClass}`}
            style={{ width: `${isWaiting && clampedPct <= 0 ? 0 : Math.max(1.5, clampedPct)}%` }}
          />
        )}
      </div>

      {/* Active Stage Detail */}
      <div
        className={`flex items-start justify-between gap-2 ${
          compact ? 'text-[11px]' : 'text-xs'
        } text-slate-500`}
      >
        {progressMetrics && progressMetrics.isTqdmStyle ? (
          <TaskProgressMetricsLine
            metrics={progressMetrics}
            etaInfo={etaInfo}
            colabRemainingSec={colabRemainingSec}
            colabRemainingText={colabRemainingText}
            rawTitle={detailText}
            prefixLabel={showStepPrefix && activeStep ? activeStep.label : undefined}
          />
        ) : (
          <span className="font-mono break-words whitespace-normal leading-relaxed min-w-0 flex-1">
            {showStepPrefix && activeStep ? `[${activeStep.label}] ` : ''}
            {detailText || (indeterminate ? '执行中...' : '')}
          </span>
        )}
        {showPercent && !showStepper && (
          <span
            className={`font-mono font-semibold shrink-0 ${
              task.stage === 'failed'
                ? 'text-rose-400'
                : task.stage === 'cancelled'
                ? 'text-slate-400'
                : task.stage === 'succeeded'
                ? 'text-emerald-500'
                : theme.text
            }`}
          >
            {formatPct(clampedPct)}
          </span>
        )}
      </div>
    </div>
  );
};
