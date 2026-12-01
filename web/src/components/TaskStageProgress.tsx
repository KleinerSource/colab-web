import React from 'react';
import { CheckCircle2, ChevronRight, Clock, Loader2, XCircle } from 'lucide-react';
import type { JasnaStageStep, JasnaTaskStatus } from '../types';

export interface TaskStageProgressProps {
  task: JasnaTaskStatus;
  compact?: boolean;
  showStepper?: boolean;
  showPercent?: boolean;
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
  processing: {
    bar: 'bg-emerald-500',
    activePill: 'border-emerald-500/40 bg-emerald-500/15 text-emerald-400',
    text: 'text-emerald-400',
  },
  uploading: {
    bar: 'bg-indigo-500',
    activePill: 'border-indigo-500/40 bg-indigo-500/15 text-indigo-400',
    text: 'text-indigo-400',
  },
};

function buildFallbackStages(task: JasnaTaskStatus): JasnaStageStep[] {
  const steps: JasnaStageStep[] = [];
  if (task.input_source === 'url') {
    steps.push({ key: 'downloading', label: '下载视频', status: 'pending', progress: 0 });
  }
  const includeActivating =
    task.mode === 'run' &&
    task.model.startsWith('ltx') &&
    (task.stage === 'activating' || task.last_stage === 'activating');
  if (includeActivating) {
    steps.push({ key: 'activating', label: '在线激活', status: 'pending', progress: 0 });
  }
  steps.push({
    key: 'processing',
    label: task.mode === 'trial' ? '试用测速' : '推理编码',
    status: 'pending',
    progress: 0,
  });
  if (task.auto_upload && task.mode === 'run') {
    steps.push({ key: 'uploading', label: '上传 GD', status: 'pending', progress: 0 });
  }

  if (task.stage === 'succeeded') {
    return steps.map((s) => ({ ...s, status: 'done', progress: 100 }));
  }
  if (task.stage === 'queued') {
    return steps;
  }

  const isFailed = task.stage === 'failed' || task.stage === 'cancelled';
  const curKey = isFailed ? task.last_stage || steps[0]?.key || 'processing' : task.stage;
  let curIdx = steps.findIndex((s) => s.key === curKey);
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

export const TaskStageProgress: React.FC<TaskStageProgressProps> = ({
  task,
  compact = false,
  showStepper = true,
  showPercent = true,
}) => {
  const stages = task.stages && task.stages.length > 0 ? task.stages : buildFallbackStages(task);
  const activeStep =
    stages.find((s) => s.status === 'active') ||
    stages.find((s) => s.status === 'failed') ||
    stages[stages.length - 1];

  const isTerminal = task.stage === 'succeeded' || task.stage === 'failed' || task.stage === 'cancelled';
  const rawPct = task.stage === 'succeeded' ? 100 : activeStep?.progress ?? task.progress ?? 0;
  const clampedPct = Math.max(0, Math.min(100, rawPct));
  const indeterminate = !isTerminal && clampedPct <= 0;

  const themeKey = activeStep?.key || (task.stage in STAGE_THEME ? task.stage : 'processing');
  const theme = STAGE_THEME[themeKey] || STAGE_THEME.processing;

  const barClass =
    task.stage === 'failed'
      ? 'bg-rose-500'
      : task.stage === 'cancelled'
      ? 'bg-slate-500'
      : theme.bar;

  const rawDetailText =
    activeStep?.detail ||
    task.progress_text ||
    (task.stage === 'succeeded'
      ? task.remote_path
        ? `已上传: ${task.remote_path}`
        : '全部阶段已完成'
      : task.stage === 'queued'
      ? '等待后台启动...'
      : '');
  const isProcessingStep = activeStep?.key === 'processing';
  const detailText = isProcessingStep ? parseSubStage(rawDetailText).cleaned : rawDetailText;

  return (
    <div className={compact ? 'space-y-1.5' : 'space-y-2.5'}>
      {/* Stage Stepper */}
      {showStepper && (
        <div className="flex flex-wrap items-center gap-1">
          {stages.map((st, idx) => {
            const stepTheme = STAGE_THEME[st.key] || STAGE_THEME.processing;
            let pillCls = 'border-slate-200 dark:border-slate-800 bg-slate-100/80 dark:bg-slate-900/80 text-slate-400';
            if (st.status === 'done') {
              pillCls = 'border-emerald-500/30 bg-emerald-500/10 text-emerald-500';
            } else if (st.status === 'active') {
              pillCls = `${stepTheme.activePill} font-semibold`;
            } else if (st.status === 'failed') {
              pillCls = 'border-rose-500/40 bg-rose-500/15 text-rose-400 font-semibold';
            }

            const stepDetailSource =
              st.detail || (st.status === 'active' || st.status === 'failed' ? task.progress_text : '');
            const stepSubRatio =
              st.key === 'processing' ? parseSubStage(stepDetailSource).ratio : '';

            return (
              <React.Fragment key={st.key}>
                {idx > 0 && (
                  <ChevronRight
                    className={`${compact ? 'w-3 h-3' : 'w-3.5 h-3.5'} text-slate-400 dark:text-slate-600 shrink-0`}
                  />
                )}
                <span
                  className={`inline-flex items-center gap-1 rounded-lg border ${
                    compact ? 'px-1.5 py-0.5 text-[10px]' : 'px-2 py-0.5 text-[11px]'
                  } ${pillCls}`}
                >
                  {st.status === 'done' && <CheckCircle2 className={compact ? 'w-2.5 h-2.5' : 'w-3 h-3'} />}
                  {st.status === 'active' && (
                    <Loader2 className={`${compact ? 'w-2.5 h-2.5' : 'w-3 h-3'} animate-spin`} />
                  )}
                  {st.status === 'failed' && <XCircle className={compact ? 'w-2.5 h-2.5' : 'w-3 h-3'} />}
                  {st.status === 'pending' && <Clock className={compact ? 'w-2.5 h-2.5' : 'w-3 h-3'} />}
                  <span>{stepSubRatio ? `${st.label}(${stepSubRatio})` : st.label}</span>
                </span>
              </React.Fragment>
            );
          })}
        </div>
      )}

      {/* Progress Bar */}
      <div
        className={`${
          compact ? 'h-1.5' : 'h-2.5'
        } rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden relative`}
      >
        {indeterminate ? (
          <div className={`h-full w-1/3 rounded-full ${barClass} opacity-80 animate-pulse`} />
        ) : (
          <div
            className={`h-full rounded-full transition-all duration-500 ${barClass}`}
            style={{ width: `${Math.max(1.5, clampedPct)}%` }}
          />
        )}
      </div>

      {/* Active Stage Detail */}
      <div
        className={`flex items-start justify-between gap-2 ${
          compact ? 'text-[11px]' : 'text-xs'
        } text-slate-500`}
      >
        <span className="font-mono break-words whitespace-normal leading-relaxed min-w-0 flex-1">
          {activeStep && !isProcessingStep ? `[${activeStep.label}] ` : ''}
          {detailText || (indeterminate ? '执行中...' : '')}
        </span>
        {showPercent && (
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
