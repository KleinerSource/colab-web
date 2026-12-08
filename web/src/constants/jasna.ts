import type {
  JasnaGPUStatus,
  JasnaTaskStatus,
  ManagedTask,
  NodeScheduleCandidate,
  SessionInfo,
} from '../types';

export type LogTailOption = 200 | 500 | 1000 | -1;

export const LOG_TAIL_OPTIONS: readonly LogTailOption[] = [200, 500, 1000, -1];

export const JASNA_MODELS = [
  { value: 'ltx-undistilled', label: 'LTX Top Quality (ltx-undistilled)', desc: '最高画质未蒸馏模型，约 5x 标准耗时，推荐 G4 / L4' },
  { value: 'ltx-8step', label: 'LTX High Quality (ltx-8step)', desc: '高画质 8 步推理，约 2.5x 标准耗时' },
  { value: 'ltx-4step', label: 'LTX Good Quality (ltx-4step)', desc: '良好画质 4 步推理，约 1.5x 标准耗时' },
  { value: 'ltx', label: 'LTX Standard Quality (ltx)', desc: '官方默认推荐平衡档位' },
  { value: 'ltx-basic', label: 'LTX Basic Quality (ltx-basic)', desc: '基础画质快速模式，约 1.7x 提速' },
  { value: 'basicvsrpp', label: 'BasicVSR++ (basicvsrpp)', desc: '开源快速修复模型，无需 LTX 在线激活' },
];

export const STAGE_LABELS: Record<string, { label: string; cls: string }> = {
  waiting: { label: '等待排队', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  queued: { label: '排队启动中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  downloading: { label: '拉取影片中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  downloading_weights: { label: '下载模型权重', cls: 'bg-cyan-500/15 text-cyan-400 border-cyan-500/30' },
  activating: { label: '在线激活校验', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  scanning: { label: '检测扫描中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  encoding: { label: 'VAE 编码中', cls: 'bg-violet-500/15 text-violet-400 border-violet-500/30' },
  denoising: { label: 'AI 修复中', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  processing: { label: '推理修复中', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  upscaling: { label: '超分增强中', cls: 'bg-fuchsia-500/15 text-fuchsia-400 border-fuchsia-500/30' },
  exporting: { label: '合成导出中', cls: 'bg-cyan-500/15 text-cyan-400 border-cyan-500/30' },
  uploading: { label: '上传影片中', cls: 'bg-indigo-500/15 text-indigo-400 border-indigo-500/30' },
  retrying: { label: '冷却等待重试', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  succeeded: { label: '已完成', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-600/25 text-slate-300 border-slate-600/40' },
};

export const COMPACT_STAGE_LABELS: Record<string, string> = {
  waiting: '排队中',
  queued: '启动中',
  downloading: '拉取中',
  downloading_weights: '权重下载',
  activating: '激活中',
  scanning: '检测中',
  encoding: '编码中',
  denoising: '修复中',
  processing: '修复中',
  upscaling: '超分中',
  exporting: '导出中',
  uploading: '上传中',
  retrying: '等待重试',
  succeeded: '已完成',
  failed: '失败',
  cancelled: '已取消',
};

export const ACTIVE_TASK_STAGES = new Set([
  'queued',
  'downloading',
  'downloading_weights',
  'activating',
  'scanning',
  'encoding',
  'denoising',
  'processing',
  'upscaling',
  'exporting',
  'uploading',
  'retrying',
]);

export function getTaskStageMeta(task: JasnaTaskStatus, compact = false): { label: string; cls: string } {
  const base = STAGE_LABELS[task.stage] || STAGE_LABELS.queued;
  const isLTX = task.model?.toLowerCase().startsWith('ltx');
  const isSpeedTestActive = Boolean(task.stages?.some((s) => s.status === 'active' && s.speed_test));
  const testCls = 'bg-orange-500/15 text-orange-400 border-orange-500/35';

  if (compact) {
    if (task.stage === 'processing' && task.mode === 'trial') {
      return { ...base, label: '测速中' };
    }
    let label = COMPACT_STAGE_LABELS[task.stage] || base.label;
    if (task.stage === 'exporting' && isLTX) {
      label = '合成中';
    }
    return isSpeedTestActive ? { cls: testCls, label } : { ...base, label };
  }

  let label = base.label;
  if (task.stage === 'exporting' && !isLTX) {
    label = '编码导出中';
  } else if (task.stage === 'processing' && task.mode === 'trial') {
    label = '试用测速中';
  }

  if (isSpeedTestActive) {
    switch (task.stage) {
      case 'scanning':
        label = '测速检测中';
        break;
      case 'encoding':
        label = '测速编码中';
        break;
      case 'denoising':
        label = '测速修复中';
        break;
      case 'exporting':
        label = '测速合成中';
        break;
      case 'upscaling':
        label = '测速超分中';
        break;
    }
    return { cls: testCls, label };
  }

  return { ...base, label };
}

export function getTaskItemStageBadge(stage: string, model?: string): { text: string; cls: string } {
  const isLTX = model?.toLowerCase().startsWith('ltx');
  switch (stage) {
    case 'succeeded':
      return { text: '完成', cls: 'text-emerald-400 bg-emerald-500/15 border-emerald-500/30' };
    case 'scanning':
      return { text: '检测扫描', cls: 'text-sky-400 bg-sky-500/15 border-sky-500/30' };
    case 'encoding':
      return { text: 'VAE 编码', cls: 'text-violet-400 bg-violet-500/15 border-violet-500/30' };
    case 'denoising':
      return { text: 'AI 修复', cls: 'text-emerald-400 bg-emerald-500/15 border-emerald-500/30' };
    case 'processing':
      return { text: '推理中', cls: 'text-emerald-400 bg-emerald-500/15 border-emerald-500/30' };
    case 'upscaling':
      return { text: '超分增强', cls: 'text-fuchsia-400 bg-fuchsia-500/15 border-fuchsia-500/30' };
    case 'exporting':
      return { text: isLTX ? '合成导出' : '编码导出', cls: 'text-cyan-400 bg-cyan-500/15 border-cyan-500/30' };
    case 'uploading':
      return { text: '上传中', cls: 'text-indigo-400 bg-indigo-500/15 border-indigo-500/30' };
    case 'failed':
      return { text: '失败', cls: 'text-rose-400 bg-rose-500/15 border-rose-500/30' };
    case 'cancelled':
      return { text: '已取消', cls: 'text-slate-400 bg-slate-600/20 border-slate-600/40' };
    default:
      return { text: '排队', cls: 'text-slate-400 bg-slate-700/30 border-slate-700/60' };
  }
}

export function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let val = bytes;
  let u = 0;
  while (val >= 1024 && u < units.length - 1) {
    val /= 1024;
    u++;
  }
  return `${val.toFixed(u === 0 ? 0 : 1)} ${units[u]}`;
}

export function formatPctValue(v?: number): string {
  const clamped = Math.max(0, Math.min(100, Number(v) || 0));
  const rounded = Math.round(clamped * 10) / 10;
  return Number.isInteger(rounded) ? `${rounded}%` : `${rounded.toFixed(1)}%`;
}

export function formatTaskTime(iso?: string): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '-';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function formatTaskDuration(sec?: number): string {
  if (sec === undefined || sec === null || sec < 0) return '-';
  const whole = Math.floor(sec);
  if (whole < 60) return `${whole}s`;
  const h = Math.floor(whole / 3600);
  const m = Math.floor((whole % 3600) / 60);
  const s = whole % 60;
  if (h > 0) return `${h}h ${m}m ${s}s`;
  return `${m}m ${s}s`;
}

export interface TaskRemainingTimeInfo {
  runRemainingSec?: number;
  stageRemainingSec?: number;
  primarySec: number;
  isWholeRun: boolean;
  primaryDuration: string;
  primaryLabel: string;
  stageLabel?: string;
  tooltip: string;
}

function parseDurationTokenToSec(raw: string): number | undefined {
  const s = raw.trim();
  if (!s) return undefined;

  const colonMatch = s.match(/^(?:(\d+)d\s+)?(\d+):(\d{2})(?::(\d{2}))?$/i);
  if (colonMatch) {
    const days = colonMatch[1] ? Number(colonMatch[1]) : 0;
    const first = Number(colonMatch[2]);
    const second = Number(colonMatch[3]);
    const third = colonMatch[4] !== undefined ? Number(colonMatch[4]) : undefined;
    if (!Number.isFinite(days) || !Number.isFinite(first) || !Number.isFinite(second)) {
      return undefined;
    }
    const total =
      third !== undefined
        ? days * 86400 + first * 3600 + second * 60 + third
        : days * 86400 + first * 60 + second;
    return total > 0 ? total : undefined;
  }

  const unitMatch = s.match(/^(?:(\d+)d)?(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/i);
  if (unitMatch && (unitMatch[1] || unitMatch[2] || unitMatch[3] || unitMatch[4])) {
    const days = unitMatch[1] ? Number(unitMatch[1]) : 0;
    const hours = unitMatch[2] ? Number(unitMatch[2]) : 0;
    const mins = unitMatch[3] ? Number(unitMatch[3]) : 0;
    const secs = unitMatch[4] ? Number(unitMatch[4]) : 0;
    const total = days * 86400 + hours * 3600 + mins * 60 + secs;
    return total > 0 ? total : undefined;
  }

  return undefined;
}

export function formatRemainingDuration(sec?: number): string {
  if (sec === undefined || sec === null || !Number.isFinite(sec) || sec <= 0) return '';
  const total = Math.round(sec);
  if (total >= 3600) {
    const totalMinutes = Math.round(total / 60);
    if (totalMinutes >= 1440) {
      const d = Math.floor(totalMinutes / 1440);
      const remMinutes = totalMinutes % 1440;
      const h = Math.floor(remMinutes / 60);
      const m = remMinutes % 60;
      let res = `${d}天`;
      if (h > 0) res += `${h}小时`;
      if (m > 0) res += `${m}分`;
      return res;
    }
    const h = Math.floor(totalMinutes / 60);
    const m = totalMinutes % 60;
    return m > 0 ? `${h}小时${m}分` : `${h}小时`;
  }
  if (total >= 60) {
    const m = Math.floor(total / 60);
    const s = total % 60;
    return s > 0 ? `${m}分${s}秒` : `${m}分钟`;
  }
  return `${total}秒`;
}

export function parseTaskRemainingTime(
  progressText?: string,
  opts?: { stage?: string; model?: string },
): TaskRemainingTimeInfo | null {
  const text = (progressText || '').trim();
  if (!text) return null;

  const runMatch = text.match(/\brun\s+((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)\s+left\b/i);
  const runRemainingSec = runMatch ? parseDurationTokenToSec(runMatch[1]) : undefined;

  let stageRemainingSec: number | undefined;
  const tqdmMatch = text.match(/<\s*((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)(?=[,\s\]|]|$)/i);
  if (tqdmMatch) {
    stageRemainingSec = parseDurationTokenToSec(tqdmMatch[1]);
  }
  if (stageRemainingSec === undefined) {
    const etaMatch = text.match(
      /(?:\bETA|剩余)\s+((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?|(?:\d+d)?(?:\d+h)?(?:\d+m)?(?:\d+s)?)/i,
    );
    if (etaMatch && etaMatch[1]) {
      stageRemainingSec = parseDurationTokenToSec(etaMatch[1]);
    }
  }

  if (runRemainingSec !== undefined) {
    const primaryDuration = formatRemainingDuration(runRemainingSec);
    if (!primaryDuration) return null;
    const primaryLabel = `剩余 ${primaryDuration}`;
    const tooltip = `整任务预计剩余: ${primaryDuration}`;
    return {
      runRemainingSec,
      stageRemainingSec,
      primarySec: runRemainingSec,
      isWholeRun: true,
      primaryDuration,
      primaryLabel,
      tooltip,
    };
  }

  if (stageRemainingSec !== undefined) {
    const modelLower = (opts?.model || '').toLowerCase();
    const stageLower = (opts?.stage || '').toLowerCase();
    if (
      modelLower.startsWith('ltx') ||
      stageLower === 'downloading' ||
      stageLower === 'scanning' ||
      stageLower === 'uploading'
    ) {
      return null;
    }
    const primaryDuration = formatRemainingDuration(stageRemainingSec);
    if (!primaryDuration) return null;
    const primaryLabel = `剩余 ${primaryDuration}`;
    return {
      stageRemainingSec,
      primarySec: stageRemainingSec,
      isWholeRun: false,
      primaryDuration,
      primaryLabel,
      tooltip: `预计剩余: ${primaryDuration}`,
    };
  }

  return null;
}

export interface TaskProgressMetrics {
  stepRatio?: string;
  speedLabel?: string;
  speedTooltip?: string;
  stageElapsedLabel?: string;
  stageRemainingLabel?: string;
  runRemainingLabel?: string;
  stageRemainingSec?: number;
  runRemainingSec?: number;
  isInferenceRate: boolean;
  isTqdmStyle: boolean;
}

export function parseTaskProgressMetrics(progressText?: string): TaskProgressMetrics | null {
  const text = (progressText || '').trim();
  if (!text) return null;

  let stepRatio: string | undefined;
  const stepMatch = text.match(/(?:^|[|\s])(?:进度|步数|帧)?\s*(\d[\d,]*\s*\/\s*\d[\d,]*)(?=$|[\s|,\]:\]])/);
  if (stepMatch && stepMatch[1]) {
    stepRatio = stepMatch[1].replace(/\s+/g, '');
  }

  let speedLabel: string | undefined;
  let speedTooltip: string | undefined;
  let isInferenceRate = false;
  const rateMatch = text.match(
    /(\d+(?:\.\d+)?)\s*(steps?\/s|s\/steps?|it\/s|s\/it|frames?\/s|fps|f\/s)\b/i,
  );
  if (rateMatch) {
    const numStr = rateMatch[1];
    const unitRaw = rateMatch[2].toLowerCase();
    isInferenceRate = true;
    if (unitRaw === 'step/s' || unitRaw === 'steps/s') {
      speedLabel = `${numStr} step/s`;
      speedTooltip = `当前推理速度 ${numStr} step/s`;
    } else if (unitRaw === 's/step' || unitRaw === 's/steps') {
      speedLabel = `${numStr} s/step`;
      const val = Number(numStr);
      speedTooltip =
        Number.isFinite(val) && val > 0
          ? `每步耗时 ${numStr} 秒（约 ${(1 / val).toFixed(2)} step/s）`
          : `每步耗时 ${numStr} 秒`;
    } else if (unitRaw === 'it/s') {
      speedLabel = `${numStr} it/s`;
      speedTooltip = `当前处理速度 ${numStr} it/s`;
    } else if (unitRaw === 's/it') {
      speedLabel = `${numStr} s/it`;
      speedTooltip = `每次迭代耗时 ${numStr} 秒`;
    } else {
      speedLabel = `${numStr} fps`;
      speedTooltip = `当前处理帧率 ${numStr} fps`;
    }
  } else {
    const xferMatch = text.match(/(\d+(?:\.\d+)?)\s*([KMGTP]i?B\/s)\b/i);
    if (xferMatch) {
      speedLabel = `${xferMatch[1]} ${xferMatch[2]}`;
      speedTooltip = `当前传输速率 ${speedLabel}`;
    }
  }

  let stageElapsedLabel: string | undefined;
  let stageRemainingLabel: string | undefined;
  let stageRemainingSec: number | undefined;
  const tqdmTimeMatch = text.match(
    /((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)\s*<\s*((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)(?=[,\s\]:|]|$)/i,
  );
  if (tqdmTimeMatch) {
    const elapsedSec = parseDurationTokenToSec(tqdmTimeMatch[1]);
    const remSec = parseDurationTokenToSec(tqdmTimeMatch[2]);
    if (typeof remSec === 'number' && remSec > 0) {
      stageRemainingSec = remSec;
    }
    const eFmt = formatRemainingDuration(elapsedSec);
    const rFmt = formatRemainingDuration(remSec);
    if (eFmt) stageElapsedLabel = eFmt;
    if (rFmt) stageRemainingLabel = rFmt;
  }

  let runRemainingLabel: string | undefined;
  let runRemainingSec: number | undefined;
  const runMatch = text.match(/\brun\s+((?:\d+d\s+)?\d+:\d{2}(?::\d{2})?)\s+left\b/i);
  if (runMatch && runMatch[1]) {
    const runSec = parseDurationTokenToSec(runMatch[1]);
    if (typeof runSec === 'number' && runSec > 0) {
      runRemainingSec = runSec;
    }
    const rFmt = formatRemainingDuration(runSec);
    if (rFmt) runRemainingLabel = rFmt;
  }

  if (!stepRatio && !speedLabel && !stageRemainingLabel && !runRemainingLabel) {
    return null;
  }

  const hitCount =
    (stepRatio ? 1 : 0) +
    (speedLabel ? 1 : 0) +
    (stageRemainingLabel ? 1 : 0) +
    (runRemainingLabel ? 1 : 0);
  const isTqdmStyle = hitCount >= 2 || isInferenceRate;

  return {
    stepRatio,
    speedLabel,
    speedTooltip,
    stageElapsedLabel,
    stageRemainingLabel,
    runRemainingLabel,
    stageRemainingSec,
    runRemainingSec,
    isInferenceRate,
    isTqdmStyle,
  };
}

export function formatCompactProgressSummary(metrics: TaskProgressMetrics): string {
  const parts: string[] = [];
  if (metrics.stepRatio) parts.push(`进度 ${metrics.stepRatio}`);
  if (metrics.speedLabel) parts.push(metrics.speedLabel);
  if (metrics.stageElapsedLabel) parts.push(`已用 ${metrics.stageElapsedLabel}`);
  if (metrics.stageRemainingLabel) parts.push(`本阶段剩 ${metrics.stageRemainingLabel}`);
  if (metrics.runRemainingLabel && metrics.runRemainingLabel !== metrics.stageRemainingLabel) {
    parts.push(`总剩 ${metrics.runRemainingLabel}`);
  }
  return parts.join(' · ');
}

export function deriveStemFromPath(inputPath: string): string {
  const parts = inputPath.trim().replace(/\\/g, '/').split('/').filter(Boolean);
  const rawBase = parts.length > 0 ? parts[parts.length - 1] : '';
  const clean = rawBase.replace(/^\.+/, '').trim();
  if (!clean || clean === '.' || clean === '..') return 'video';
  const dot = clean.lastIndexOf('.');
  if (dot > 0 && dot < clean.length - 1 && /^[A-Za-z0-9]{1,8}$/.test(clean.slice(dot + 1))) {
    return clean.slice(0, dot).trim() || 'video';
  }
  return clean;
}

export function normalizeUploadSuffix(raw: string): string {
  const s = raw.trim();
  if (!s) return '';
  return s.startsWith('.') ? s : `.${s}`;
}

export function validateUploadSuffix(raw: string): string | null {
  const s = raw.trim();
  if (!s) return null;
  const ext = s.startsWith('.') ? s.slice(1) : s;
  if (!ext || ext.includes('..') || ext.endsWith('.') || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$/.test(ext)) {
    return '上传后缀格式无效，支持字母、数字、点、下划线和连字符（1-32位，如 .bin / .dat），留空表示不修改后缀';
  }
  return null;
}

export const UPLOAD_SUFFIX_PRESETS: { label: string; value: string }[] = [
  { label: '.bin', value: '.bin' },
  { label: '.dat', value: '.dat' },
  { label: '.zip', value: '.zip' },
  { label: '不修改', value: '' },
];

export function summarizeTaskTarget(task: JasnaTaskStatus): string {
  if (task.input_source === 'batch') {
    const cnt = task.total_items || task.items?.length || task.input_paths?.length || 0;
    return task.current_item_name
      ? `队列 (${cnt} 部) · ${task.current_item_name}`
      : `顺序队列 (${cnt} 部)`;
  }
  if (task.input_source === 'dir') {
    const dir = task.input_dir || task.output_dir || '-';
    return task.current_item_name ? `${dir} · ${task.current_item_name}` : dir;
  }
  const src = task.input_path || task.output_path || '';
  return src ? src.split('/').pop() || src : task.id;
}

export function isMultiGPUCapableNode(node?: SessionInfo | null): boolean {
  if (!node) return false;
  if (node.provider === 'colab') return false;
  if (node.provider === 'local' || node.provider === 'ssh') return true;
  return node.capabilities?.supports_multi_gpu === true;
}

export function formatGPUSummary(gpus?: JasnaGPUStatus[], fallbackGpu?: JasnaGPUStatus): string {
  const list = gpus && gpus.length > 0 ? gpus : fallbackGpu ? [fallbackGpu] : [];
  if (list.length === 0) return '';
  if (list.length === 1) {
    const g = list[0];
    const memGB = Math.round(g.mem_total_mb / 1024);
    return `${g.name} (${memGB}GB)`;
  }
  const uniqueNames = Array.from(new Set(list.map((g) => g.name.trim()).filter(Boolean)));
  if (uniqueNames.length > 1) {
    const shown = uniqueNames.slice(0, 2).join(' + ');
    const suffix = uniqueNames.length > 2 ? ' 等' : '';
    return `${list.length}× GPU (${shown}${suffix})`;
  }
  const memGB = Math.round(list[0].mem_total_mb / 1024);
  return `${list[0].name} ×${list.length} (${memGB}GB)`;
}

export function formatGPUOptionLabel(g: JasnaGPUStatus, idx: number, activeTaskCountOnGpu: number): string {
  const gpuId = String(g.index ?? idx);
  const usedGB = (g.mem_used_mb / 1024).toFixed(1);
  const totalGB = Math.round(g.mem_total_mb / 1024);
  const util = Math.round(g.util_percent || 0);
  const statusText = activeTaskCountOnGpu > 0 ? `运行中 (${activeTaskCountOnGpu} 任务)` : '空闲';
  return `GPU #${gpuId} · ${g.name} · 负载 ${util}% · 显存 ${usedGB}/${totalGB} GB · ${statusText}`;
}

export function formatDispatchModeLabel(mode?: string): string {
  switch (mode) {
    case 'pool':
      return '自定义池';
    case 'pinned':
      return '单节点';
    default:
      return '自动分配';
  }
}

export function formatUploadModeLabel(mode?: string): string {
  switch ((mode || '').trim()) {
    case 'none':
      return '仅保留在节点本地';
    case 'local_dir':
      return '归档到节点本地目录';
    case 'rclone':
      return 'Google Drive (rclone)';
    case 'drive_mount':
      return 'Google Drive 挂载盘 (/content/drive)';
    default:
      return '未设置';
  }
}

export function formatInputSourceLabel(source?: string): string {
  switch (source) {
    case 'url':
      return 'URL 直链';
    case 'rclone':
      return 'rclone 远端';
    case 'shared_path':
      return '共享存储路径';
    case 'remote':
      return '节点本地文件';
    case 'batch':
      return '多文件顺序队列';
    case 'dir':
      return '目录批处理';
    default:
      return source || '-';
  }
}

export function isNodeLocalManagedTask(mt?: ManagedTask | null): boolean {
  if (!mt) return false;
  if (mt.input_source === 'remote' || mt.input_source === 'dir') return true;
  if (mt.input_item?.source === 'remote') return true;
  return Boolean(mt.input_items?.some((it) => it.source === 'remote'));
}

export function managedTaskToJasnaStatus(mt: ManagedTask): JasnaTaskStatus {
  const rawStage =
    mt.stage ||
    (mt.state === 'pending' || mt.state === 'paused'
      ? 'waiting'
      : mt.state === 'dispatching'
      ? 'queued'
      : mt.state === 'succeeded' || mt.state === 'failed' || mt.state === 'cancelled'
      ? mt.state
      : 'scanning');

  const stage = (
    [
      'waiting',
      'queued',
      'downloading',
      'activating',
      'scanning',
      'encoding',
      'denoising',
      'processing',
      'upscaling',
      'exporting',
      'uploading',
      'succeeded',
      'failed',
      'cancelled',
    ].includes(rawStage)
      ? rawStage
      : 'scanning'
  ) as JasnaTaskStatus['stage'];

  const inputSource = (
    ['url', 'rclone', 'shared_path', 'remote', 'batch', 'dir'].includes(mt.input_source)
      ? mt.input_source
      : 'remote'
  ) as JasnaTaskStatus['input_source'];

  return {
    id: mt.remote_task_id || mt.id,
    pool_task_id: mt.id,
    tab_id: '',
    tmux_session: '',
    session: mt.assigned_node || '',
    mode: mt.spec.mode,
    stage,
    last_stage: mt.last_stage,
    stages: mt.stages,
    progress: mt.progress ?? 0,
    progress_text: mt.progress_text,
    needs_confirm: mt.needs_confirm,
    confirm_prompt: mt.confirm_prompt,
    model: mt.spec.model,
    model_label: mt.spec.model_label || mt.spec.model,
    input_source: inputSource,
    video_url: mt.input_item?.url,
    input_rclone_path: mt.input_item?.rclone_path,
    input_path: mt.input_item?.path || mt.input_item?.url || mt.input_item?.rclone_path,
    input_paths: mt.input_items?.map((i) => i.path || i.url || i.rclone_path || '').filter(Boolean),
    input_dir: mt.input_dir,
    output_path: mt.output_path || mt.spec.output_path,
    output_dir: mt.spec.output_dir,
    output_pattern: mt.spec.output_pattern,
    gpu_index: mt.assigned_gpu || mt.spec.gpu_index,
    auto_upload: mt.spec.auto_upload,
    upload_mode: mt.effective_upload_mode || mt.spec.upload_mode,
    local_copy_dir:
      mt.effective_upload_mode === 'local_dir' && mt.effective_upload_dest
        ? mt.effective_upload_dest
        : mt.spec.local_copy_dir,
    upload_suffix: mt.spec.upload_suffix,
    drive_dest:
      (mt.effective_upload_mode === 'rclone' || mt.effective_upload_mode === 'drive_mount') && mt.effective_upload_dest
        ? mt.effective_upload_dest
        : mt.spec.drive_dest,
    remote_path: mt.remote_path,
    total_items: mt.total_items,
    completed_items: mt.completed_items,
    failed_items: mt.failed_items,
    current_item_index: mt.current_item_index,
    current_item_name: mt.current_item_name,
    items: mt.items,
    resumable: mt.resumable,
    has_resume_cache: mt.has_resume_cache,
    resume_count: mt.resume_count,
    tmux_alive: mt.tmux_alive,
    created_at: mt.created_at,
    queued_at: mt.queued_at,
    started_at: mt.started_at || mt.created_at,
    updated_at: mt.updated_at,
    finished_at: mt.finished_at,
    duration_sec: mt.duration_sec,
    exit_code: mt.exit_code,
    error: mt.error,
  };
}

export function getNodeReadinessBadge(node: NodeScheduleCandidate): {
  label: string;
  cls: string;
} {
  if (!node.online) {
    return {
      label: '离线',
      cls: 'border-slate-300 dark:border-slate-600/40 bg-slate-100 dark:bg-slate-800 text-slate-500 dark:text-slate-400',
    };
  }
  if (node.deploy_stage === 'queued') {
    return {
      label: '下发部署中',
      cls: 'border-sky-500/30 bg-sky-500/15 text-sky-600 dark:text-sky-400',
    };
  }
  if (node.deploy_busy || node.deploy_stage === 'deploying') {
    return {
      label: '部署中',
      cls: 'border-sky-500/30 bg-sky-500/15 text-sky-600 dark:text-sky-400',
    };
  }
  if (node.deploy_stage === 'failed' && !node.jasna_installed) {
    return {
      label: '部署失败',
      cls: 'border-rose-500/30 bg-rose-500/15 text-rose-600 dark:text-rose-400',
    };
  }
  if (!node.overview_ready) {
    return {
      label: '环境探测中',
      cls: 'border-sky-500/30 bg-sky-500/15 text-sky-600 dark:text-sky-400',
    };
  }
  if (node.dispatch_disabled) {
    return {
      label: '已停用',
      cls: 'border-rose-500/35 bg-rose-500/15 text-rose-600 dark:text-rose-400',
    };
  }
  if (!node.jasna_installed) {
    return {
      label: '未部署',
      cls: 'border-rose-500/30 bg-rose-500/15 text-rose-600 dark:text-rose-400',
    };
  }
  if (!node.activated) {
    return {
      label: '未激活',
      cls: 'border-amber-500/30 bg-amber-500/15 text-amber-600 dark:text-amber-400',
    };
  }
  if (node.colab_dispatch_blocked && !node.license_cooldown_until) {
    return {
      label: '暂停',
      cls: 'border-amber-500/35 bg-amber-500/15 text-amber-600 dark:text-amber-400',
    };
  }
  if (node.eligible_for_run) {
    if ((node.free_slots ?? 0) <= 0) {
      return {
        label: '满负荷',
        cls: 'border-amber-500/35 bg-amber-500/15 text-amber-600 dark:text-amber-400',
      };
    }
    return {
      label: '已就绪',
      cls: 'border-emerald-500/30 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400',
    };
  }
  return {
    label: '未就绪',
    cls: 'border-rose-500/30 bg-rose-500/15 text-rose-600 dark:text-rose-400',
  };
}

export function getNodeOverviewSortRank(node: NodeScheduleCandidate, runningCount: number): number {
  if (!node.online) return 7;
  const isDeploying =
    Boolean(node.deploy_busy) ||
    node.deploy_stage === 'queued' ||
    node.deploy_stage === 'deploying';
  if (isDeploying || !node.overview_ready) return 5;
  if (!node.jasna_installed) return 6;
  if (node.dispatch_disabled) return 3;
  if (!node.activated) return 4;
  if (!node.eligible_for_run) return 3;
  if (runningCount > 0) return 0;
  return (node.free_slots ?? 0) > 0 ? 1 : 2;
}

export function sortNodeCandidatesForOverview(
  nodes: NodeScheduleCandidate[],
  runningTasks: ManagedTask[] = [],
): NodeScheduleCandidate[] {
  if (nodes.length <= 1) return nodes;
  const runningByNode = new Map<string, number>();
  for (const t of runningTasks) {
    if ((t.state === 'running' || t.state === 'dispatching') && t.stage !== 'waiting' && t.assigned_node) {
      runningByNode.set(t.assigned_node, (runningByNode.get(t.assigned_node) || 0) + 1);
    }
  }
  const getRunningCount = (n: NodeScheduleCandidate) =>
    Math.max(n.running_task_count ?? 0, n.active_slots ?? 0, runningByNode.get(n.node_key) || 0);

  return [...nodes].sort((a, b) => {
    const raCount = getRunningCount(a);
    const rbCount = getRunningCount(b);
    const ra = getNodeOverviewSortRank(a, raCount);
    const rb = getNodeOverviewSortRank(b, rbCount);
    if (ra !== rb) return ra - rb;
    if (ra === 3) {
      const aPaused = Boolean(a.colab_dispatch_blocked && !a.license_cooldown_until);
      const bPaused = Boolean(b.colab_dispatch_blocked && !b.license_cooldown_until);
      if (aPaused !== bPaused) return aPaused ? -1 : 1;
    }
    if ((ra === 0 || ra === 3) && raCount !== rbCount) return rbCount - raCount;
    if (ra === 1 && (a.free_slots ?? 0) !== (b.free_slots ?? 0)) {
      return (b.free_slots ?? 0) - (a.free_slots ?? 0);
    }
    if ((ra === 0 || ra === 1 || ra === 2) && (a.score ?? 0) !== (b.score ?? 0)) {
      return (b.score ?? 0) - (a.score ?? 0);
    }
    const nameCmp = (a.name || '').localeCompare(b.name || '', undefined, {
      numeric: true,
      sensitivity: 'base',
    });
    if (nameCmp !== 0) return nameCmp;
    return (a.node_key || '').localeCompare(b.node_key || '');
  });
}

function compareTaskTimestampAsc(aRaw?: string, bRaw?: string): number {
  const a = (aRaw || '').trim();
  const b = (bRaw || '').trim();
  if (!a && !b) return 0;
  if (!a) return 1;
  if (!b) return -1;
  const msA = Date.parse(a);
  const msB = Date.parse(b);
  if (Number.isFinite(msA) && Number.isFinite(msB)) {
    if (msA !== msB) return msA - msB;
  } else {
    const cmp = a.localeCompare(b);
    if (cmp !== 0) return cmp;
  }
  return 0;
}

export function sortRunningTasksForDisplay<
  T extends { id: string; dispatched_at?: string; started_at?: string; created_at?: string },
>(tasks: T[]): T[] {
  if (tasks.length <= 1) return tasks;
  return [...tasks].sort((a, b) => {
    const aPrimary = a.dispatched_at?.trim() || a.started_at?.trim() || a.created_at?.trim() || '';
    const bPrimary = b.dispatched_at?.trim() || b.started_at?.trim() || b.created_at?.trim() || '';
    const primaryCmp = compareTaskTimestampAsc(aPrimary, bPrimary);
    if (primaryCmp !== 0) return primaryCmp;

    const startedCmp = compareTaskTimestampAsc(a.started_at, b.started_at);
    if (startedCmp !== 0) return startedCmp;

    const createdCmp = compareTaskTimestampAsc(a.created_at, b.created_at);
    if (createdCmp !== 0) return createdCmp;

    return (a.id || '').localeCompare(b.id || '');
  });
}

export function sortActiveStatusTasksForDisplay<
  T extends { id: string; started_at?: string; created_at?: string },
>(tasks: T[]): T[] {
  if (tasks.length <= 1) return tasks;
  return [...tasks].sort((a, b) => {
    const aPrimary = a.started_at?.trim() || a.created_at?.trim() || '';
    const bPrimary = b.started_at?.trim() || b.created_at?.trim() || '';
    const primaryCmp = compareTaskTimestampAsc(aPrimary, bPrimary);
    if (primaryCmp !== 0) return primaryCmp;

    const createdCmp = compareTaskTimestampAsc(a.created_at, b.created_at);
    if (createdCmp !== 0) return createdCmp;

    return (a.id || '').localeCompare(b.id || '');
  });
}

export function formatCompactModelLabel(model?: string, modelLabel?: string): string {
  const raw = (modelLabel || '').trim();
  if (raw) {
    const idx = raw.lastIndexOf(' (');
    if (idx > 0 && raw.endsWith(')')) {
      const prefix = raw.slice(0, idx).trim();
      if (prefix) return prefix;
    }
    return raw;
  }
  const key = (model || '').trim().toLowerCase();
  switch (key) {
    case 'ltx-undistilled':
      return 'LTX Top Quality';
    case 'ltx-8step':
      return 'LTX High Quality';
    case 'ltx-4step':
      return 'LTX Good Quality';
    case 'ltx':
      return 'LTX Standard Quality';
    case 'ltx-basic':
      return 'LTX Basic Quality';
    case 'basicvsrpp':
      return 'BasicVSR++';
    default:
      return (model || '').trim() || 'Jasna';
  }
}

const KNOWN_STAGE_PREFIX_RE =
  /^\[(?:拉取影片|在线激活|检测扫描|VAE\s*编码|试用推理|AI\s*推理|AI\s*修复|推理修复|试用测速|超分增强|合成导出|编码导出|上传\s*GD)\]\s*(?:[:：|·•]\s*)?/;

export function stripStagePrefix(text?: string, stageLabel?: string): string {
  let out = (text || '').trim();
  if (!out) return '';

  const cleanLabel = (stageLabel || '').trim();
  if (cleanLabel) {
    const escaped = cleanLabel.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const customBracketRe = new RegExp(`^\\[${escaped}\\]\\s*(?:[:：|·•]\\s*)?`);
    out = out.replace(customBracketRe, '').trim();
    const customBarRe = new RegExp(`^${escaped}\\s*\\|\\s*`);
    out = out.replace(customBarRe, '').trim();
  }

  out = out.replace(KNOWN_STAGE_PREFIX_RE, '').trim();
  return out;
}
