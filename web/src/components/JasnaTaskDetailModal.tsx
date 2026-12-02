import React, { useEffect } from 'react';
import {
  AlertTriangle,
  Clock,
  CloudUpload,
  FileText,
  Film,
  Loader2,
  Play,
  RotateCcw,
  Square,
  TerminalSquare,
  Trash2,
  X,
} from 'lucide-react';
import type { JasnaGPUStatus, JasnaTaskStatus } from '../types';
import { TaskStageProgress } from './TaskStageProgress';
import {
  ACTIVE_TASK_STAGES,
  formatPctValue,
  formatTaskDuration,
  formatTaskTime,
  getTaskItemStageBadge,
  getTaskStageMeta,
} from '../constants/jasna';

interface JasnaTaskDetailModalProps {
  task: JasnaTaskStatus | null;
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
}

export const JasnaTaskDetailModal: React.FC<JasnaTaskDetailModalProps> = ({
  task,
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
}) => {
  useEffect(() => {
    if (!task) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [task, onClose]);

  if (!task) return null;

  const stageMeta = getTaskStageMeta(task);
  const isRunning = ACTIVE_TASK_STAGES.has(task.stage);
  const pctText = task.stage === 'succeeded' ? '100%' : formatPctValue(task.progress);
  const isBatchOrDir =
    task.input_source === 'batch' || task.input_source === 'dir' || (task.total_items ?? 0) > 1;
  const gpuIdxStr = (task.gpu_index || '').trim();
  const matchedGPU =
    supportsMultiGPU && gpuIdxStr
      ? gpus.find((g, idx) => String(g.index ?? idx) === gpuIdxStr)
      : undefined;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-2 sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="w-full max-w-3xl max-h-[90dvh] rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 flex flex-col shadow-2xl overflow-hidden">
        {/* Header */}
        <div className="px-4 sm:px-5 py-3.5 border-b border-slate-200 dark:border-slate-800 flex items-start justify-between gap-3">
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              <Film className="w-4 h-4 text-emerald-400 shrink-0" />
              <span className="font-mono font-semibold text-slate-300">{task.id}</span>
              <span
                className={`px-1.5 py-0.5 rounded-md border text-[10px] font-medium ${
                  task.mode === 'trial'
                    ? 'border-amber-500/30 bg-amber-500/15 text-amber-400'
                    : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'
                }`}
              >
                {task.mode === 'trial' ? '试用测速' : '正式修复'}
              </span>
              {supportsMultiGPU && gpuIdxStr && (
                <span className="px-1.5 py-0.5 rounded-md bg-violet-500/15 text-violet-400 text-[10px] font-mono font-semibold border border-violet-500/30">
                  GPU #{gpuIdxStr}
                </span>
              )}
              {isBatchOrDir && (
                <span className="px-1.5 py-0.5 rounded-md bg-sky-500/15 text-sky-400 text-[10px] font-semibold border border-sky-500/30">
                  {task.input_source === 'dir' ? '目录批处理' : '顺序队列'}{' '}
                  {task.completed_items ?? 0}/{task.total_items || task.items?.length || 0}
                </span>
              )}
              {(task.resume_count ?? 0) > 0 && (
                <span className="px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-400 text-[10px] font-semibold border border-amber-500/30">
                  已续传 {task.resume_count} 次
                </span>
              )}
              {task.stage === 'waiting' && (
                <span className="px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-400 text-[10px] font-semibold border border-amber-500/30">
                  等待队列 #{task.queue_position || 1}
                </span>
              )}
              {!task.tmux_alive &&
                (task.stage === 'failed' || task.stage === 'cancelled') &&
                task.has_resume_cache && (
                  <span className="px-1.5 py-0.5 rounded-md bg-emerald-500/15 text-emerald-400 text-[10px] font-medium border border-emerald-500/30">
                    含断点缓存
                  </span>
                )}
            </div>
            <div className="text-base font-bold truncate">{task.model_label || task.model}</div>
          </div>

          <div className="flex items-center gap-2.5 shrink-0">
            <span className={`text-xs px-2.5 py-0.5 rounded-full border font-medium ${stageMeta.cls}`}>
              {stageMeta.label}
            </span>
            <span
              className={`text-xl font-bold font-mono ${
                task.stage === 'failed'
                  ? 'text-rose-400'
                  : task.stage === 'cancelled'
                  ? 'text-slate-400'
                  : task.stage === 'waiting'
                  ? 'text-amber-400'
                  : 'text-emerald-400'
              }`}
            >
              {pctText}
            </span>
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              title="关闭详情"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-4 sm:p-5 space-y-4">
          <TaskStageProgress task={task} showPercent={false} />

          {/* Timing & Paths */}
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2 text-xs">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] font-mono text-slate-400">
              <span className="inline-flex items-center gap-1">
                <Clock className="w-3 h-3 text-slate-500" />
                {task.stage === 'waiting'
                  ? `入队: ${formatTaskTime(task.queued_at || task.created_at)}`
                  : `开始: ${formatTaskTime(task.started_at || task.created_at)}`}
              </span>
              <span>
                结束:{' '}
                {task.finished_at
                  ? formatTaskTime(task.finished_at)
                  : ['succeeded', 'failed', 'cancelled'].includes(task.stage)
                  ? formatTaskTime(task.updated_at)
                  : '--'}
              </span>
              <span className="text-emerald-400">
                {task.stage === 'waiting'
                  ? '耗时: 等待中'
                  : `${isRunning ? '已耗时' : '总耗时'}: ${formatTaskDuration(task.duration_sec)}`}
              </span>
            </div>

            <div className="space-y-1 text-[11px] font-mono text-slate-400 break-all">
              {task.input_dir && (
                <div>
                  <span className="text-slate-500">输入目录: </span>
                  {task.input_dir}
                </div>
              )}
              {task.input_path && task.input_source !== 'dir' && (
                <div>
                  <span className="text-slate-500">输入视频: </span>
                  {task.input_path}
                </div>
              )}
              {(task.output_dir || task.output_path) && (
                <div>
                  <span className="text-slate-500">输出路径: </span>
                  {task.output_path || task.output_dir}
                </div>
              )}
              {task.remote_path && (
                <div className="text-indigo-400">
                  <span className="text-slate-500">Google Drive: </span>
                  {task.remote_path}
                </div>
              )}
              {!task.local_only && (
                <div>
                  <span className="text-slate-500">tmux 会话: </span>
                  {task.tmux_session} ({task.tmux_alive ? '运行中' : '已退出'})
                </div>
              )}
              {supportsMultiGPU && (gpuIdxStr || gpus.length > 1) && (
                <div>
                  <span className="text-slate-500">计算显卡: </span>
                  {gpuIdxStr
                    ? `GPU #${gpuIdxStr}${matchedGPU ? ` (${matchedGPU.name})` : ''}`
                    : '自动选择空闲 GPU'}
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
                  return (
                    <div key={`${task.id}-detail-it-${it.index}`} className="py-2 space-y-0.5 text-[11px]">
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex items-center gap-1.5 min-w-0 flex-1">
                          <span className="font-mono text-slate-400">#{it.index + 1}</span>
                          <span className="font-mono truncate font-medium" title={it.input_path}>
                            {baseName}
                          </span>
                          <span className={`px-1.5 py-0.2 rounded-full border text-[10px] shrink-0 ${itemLabel.cls}`}>
                            {itemLabel.text}
                          </span>
                        </div>
                        <span className="font-mono text-slate-400 shrink-0">
                          {formatPctValue(it.progress)}
                        </span>
                      </div>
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
              任务已手动停止，工作目录与断点缓存已保留，点击下方「断点续传」即可原地恢复。
            </div>
          )}
        </div>

        {/* Footer Actions */}
        <div className="px-4 sm:px-5 py-3 border-t border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div className="flex flex-wrap items-center gap-2">
            {!task.local_only && (
              <button
                type="button"
                onClick={() => onOpenLogs(task.id)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer font-medium"
              >
                <FileText className="w-3.5 h-3.5 text-sky-400" /> 处理日志
              </button>
            )}
            {!task.local_only && task.stage !== 'waiting' && (
              <button
                type="button"
                onClick={() => onOpenTerminal(session, task.tab_id, `Jasna-${task.id.slice(-4)}`)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer font-medium"
              >
                <TerminalSquare className="w-3.5 h-3.5 text-emerald-400" /> 远程终端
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
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer font-semibold"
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
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-medium"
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
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-semibold"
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
                      ? '当前设备有运行中任务，续传将自动加入等待队列（或稍后点击并行执行）'
                      : task.has_resume_cache
                      ? '复用已有 .jasna-resume 工作目录继续未完成部分'
                      : '在原任务工作目录原地重启任务'
                  }
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-amber-500/20 text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 cursor-pointer font-semibold"
                >
                  {resumingTaskId === task.id ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <RotateCcw className="w-3.5 h-3.5" />
                  )}
                  断点续传
                </button>
              )}

            {!task.local_only && !task.tmux_alive && task.output_path && task.mode === 'run' && (
              <button
                type="button"
                onClick={() => onRetryUpload(task.id)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-indigo-500/15 text-indigo-400 hover:bg-indigo-500/25 cursor-pointer font-medium"
              >
                <CloudUpload className="w-3.5 h-3.5" /> 重试上传
              </button>
            )}

            {!isRunning && task.stage !== 'waiting' && !task.tmux_alive && onDeleteTask && (
              <button
                type="button"
                disabled={deletingTaskId === task.id}
                onClick={() => onDeleteTask(task)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer font-medium"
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
      </div>
    </div>
  );
};
