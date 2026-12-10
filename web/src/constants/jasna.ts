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
  const decimals = u === 0 ? 0 : u >= 3 ? 2 : 1;
  return `${val.toFixed(decimals)} ${units[u]}`;
}

export function formatMediaDuration(sec?: number): string {
  if (!sec || !Number.isFinite(sec) || sec <= 0) return '';
  const total = Math.max(1, Math.round(sec));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad2 = (n: number) => String(n).padStart(2, '0');
  if (h > 0) {
    return `${pad2(h)}:${pad2(m)}:${pad2(s)}`;
  }
  return `${pad2(m)}:${pad2(s)}`;
}

export function formatFrameCount(frames?: number): string {
  if (!frames || !Number.isFinite(frames) || frames <= 0) return '';
  return `${Math.round(frames).toLocaleString('en-US')} 帧`;
}

export function formatFPS(fps?: number): string {
  if (!fps || !Number.isFinite(fps) || fps <= 0) return '';
  const rounded = Math.round(fps * 100) / 100;
  const text = Number.isInteger(rounded)
    ? String(rounded)
    : rounded.toFixed(2).replace(/0+$/, '').replace(/\.$/, '');
  return `${text} fps`;
}

export function formatResolution(width?: number, height?: number): string {
  if (!width || !height || !Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) {
    return '';
  }
  return `${Math.round(width)}×${Math.round(height)}`;
}

export function formatBitrate(bps?: number): string {
  if (!bps || !Number.isFinite(bps) || bps <= 0) return '';
  if (bps >= 1_000_000) {
    const mbps = bps / 1_000_000;
    const text = (mbps >= 10 ? mbps.toFixed(1) : mbps.toFixed(2)).replace(/0+$/, '').replace(/\.$/, '');
    return `${text} Mbps`;
  }
  if (bps >= 1_000) {
    return `${Math.round(bps / 1_000)} kbps`;
  }
  return `${Math.round(bps)} bps`;
}

export function formatMediaSummaryParts(meta: {
  file_size_bytes?: number;
  media_duration_sec?: number;
  frame_count?: number;
  fps?: number;
  video_width?: number;
  video_height?: number;
  bitrate_bps?: number;
}): string[] {
  const parts: string[] = [];
  if (meta.file_size_bytes && meta.file_size_bytes > 0) {
    parts.push(formatBytes(meta.file_size_bytes));
  }
  if (meta.media_duration_sec && meta.media_duration_sec > 0) {
    parts.push(formatMediaDuration(meta.media_duration_sec));
  }
  if (meta.frame_count && meta.frame_count > 0) {
    parts.push(formatFrameCount(meta.frame_count));
  }
  if (meta.fps && meta.fps > 0) {
    parts.push(formatFPS(meta.fps));
  }
  if (meta.video_width && meta.video_height && meta.video_width > 0 && meta.video_height > 0) {
    parts.push(formatResolution(meta.video_width, meta.video_height));
  }
  if (meta.bitrate_bps && meta.bitrate_bps > 0) {
    parts.push(formatBitrate(meta.bitrate_bps));
  }
  return parts;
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
      return 'rclone 路径';
    case 'shared_path':
      return '共享路径';
    case 'remote':
      return '节点单视频';
    case 'batch':
      return '节点多视频';
    case 'dir':
      return '节点目录';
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

export interface NodeDropEligibility {
  eligible: boolean;
  alreadyAssigned: boolean;
  reason?: string;
}

export function getNodeDropEligibility(
  node: NodeScheduleCandidate,
  task?: ManagedTask | null,
): NodeDropEligibility {
  if (!task) {
    return { eligible: false, alreadyAssigned: false };
  }
  const modeReady = task.spec.mode === 'trial' ? node.eligible_for_trial : node.eligible_for_run;
  if (!modeReady) {
    const reason =
      node.ineligible_reasons?.[0] ||
      (node.dispatch_disabled
        ? '节点已停用'
        : !node.online
        ? '节点离线'
        : '节点未就绪');
    return { eligible: false, alreadyAssigned: false, reason };
  }
  if (isNodeLocalManagedTask(task)) {
    const origNode = (task.dispatch.target_node || task.assigned_node || '').trim();
    if (origNode && origNode !== node.node_key) {
      return {
        eligible: false,
        alreadyAssigned: false,
        reason: '节点本地文件仅限原节点',
      };
    }
  }
  const alreadyAssigned =
    task.dispatch.mode === 'pinned' &&
    (task.dispatch.target_node || '').trim() === node.node_key;
  return {
    eligible: true,
    alreadyAssigned,
  };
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
    file_size_bytes: mt.file_size_bytes ?? mt.input_item?.file_size_bytes,
    media_duration_sec: mt.media_duration_sec ?? mt.input_item?.media_duration_sec,
    frame_count: mt.frame_count ?? mt.input_item?.frame_count,
    fps: mt.fps ?? mt.input_item?.fps,
    video_width: mt.video_width ?? mt.input_item?.video_width,
    video_height: mt.video_height ?? mt.input_item?.video_height,
    bitrate_bps: mt.bitrate_bps ?? mt.input_item?.bitrate_bps,
    output_media: mt.output_media,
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

export function filterNodeDisplayReasons(reasons?: string[]): string[] {
  if (!reasons || reasons.length === 0) return [];
  return reasons
    .map((r) => String(r || '').trim())
    .filter(
      (r) =>
        r.length > 0 &&
        !r.includes('冷却') &&
        !r.includes('15 分钟') &&
        !r.includes('15分钟') &&
        !r.includes('3 设备') &&
        !r.includes('3设备') &&
        !r.includes('激活码'),
    );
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

const clampNodeSortPercentInt = (v?: number): number => {
  if (typeof v !== 'number' || !Number.isFinite(v)) return 0;
  return Math.round(Math.max(0, Math.min(100, v)));
};

const isUploadOnlyManagedTask = (t: ManagedTask): boolean =>
  t.stage === 'uploading' || (t.stage === 'retrying' && t.last_stage === 'uploading');

const getNodeRank3SubRank = (n: NodeScheduleCandidate): number => {
  if (n.colab_dispatch_blocked && !n.dispatch_disabled && !(n.license_cooldown_until || '').trim()) {
    return 0;
  }
  if (n.dispatch_disabled) return 1;
  return 2;
};

const isNodeOverviewDeploying = (n: NodeScheduleCandidate): boolean =>
  Boolean(n.deploy_busy) || n.deploy_stage === 'queued' || n.deploy_stage === 'deploying';

const getNodeColabRemainingHours = (n: NodeScheduleCandidate): number | null =>
  typeof n.colab_remaining_hours === 'number' && Number.isFinite(n.colab_remaining_hours)
    ? n.colab_remaining_hours
    : null;

export function sortNodeCandidatesForOverview(
  nodes: NodeScheduleCandidate[],
  runningTasks: ManagedTask[] = [],
): NodeScheduleCandidate[] {
  if (nodes.length <= 1) return nodes;
  const runningByNode = new Map<string, number>();
  const maxProgressByNode = new Map<string, number>();
  for (const t of runningTasks) {
    if (
      (t.state === 'running' || t.state === 'dispatching') &&
      t.stage !== 'waiting' &&
      t.assigned_node &&
      !isUploadOnlyManagedTask(t)
    ) {
      runningByNode.set(t.assigned_node, (runningByNode.get(t.assigned_node) || 0) + 1);
      const pct = clampNodeSortPercentInt(t.progress);
      const prev = maxProgressByNode.get(t.assigned_node);
      if (prev === undefined || pct > prev) {
        maxProgressByNode.set(t.assigned_node, pct);
      }
    }
  }
  const getRunningCount = (n: NodeScheduleCandidate) =>
    Math.max(n.running_task_count ?? 0, n.active_slots ?? 0, runningByNode.get(n.node_key) || 0);
  const getMaxProgress = (nodeKey: string): number => maxProgressByNode.get(nodeKey) ?? -1;

  return [...nodes].sort((a, b) => {
    const raCount = getRunningCount(a);
    const rbCount = getRunningCount(b);
    const ra = getNodeOverviewSortRank(a, raCount);
    const rb = getNodeOverviewSortRank(b, rbCount);
    if (ra !== rb) return ra - rb;
    if (ra === 3) {
      const subA = getNodeRank3SubRank(a);
      const subB = getNodeRank3SubRank(b);
      if (subA !== subB) return subA - subB;
    }
    if (ra === 5) {
      const depA = isNodeOverviewDeploying(a);
      const depB = isNodeOverviewDeploying(b);
      if (depA !== depB) return depA ? -1 : 1;
      if (depA) {
        const dpA = clampNodeSortPercentInt(a.deploy_progress);
        const dpB = clampNodeSortPercentInt(b.deploy_progress);
        if (dpA !== dpB) return dpB - dpA;
      }
    }
    if (ra === 0 || ra === 3) {
      const pa = getMaxProgress(a.node_key);
      const pb = getMaxProgress(b.node_key);
      if (pa !== pb) return pb - pa;
    }
    const aRem = getNodeColabRemainingHours(a);
    const bRem = getNodeColabRemainingHours(b);
    if ((aRem !== null) !== (bRem !== null)) {
      return aRem !== null ? -1 : 1;
    }
    if (aRem !== null && bRem !== null && aRem !== bRem) {
      return aRem - bRem;
    }
    if ((ra === 0 || ra === 3) && raCount !== rbCount) return rbCount - raCount;
    if (ra === 1 && (a.free_slots ?? 0) !== (b.free_slots ?? 0)) {
      return (b.free_slots ?? 0) - (a.free_slots ?? 0);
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

export interface JasnaCodecOption {
  value: 'hevc' | 'h264' | 'av1';
  label: string;
  shortLabel: string;
  desc: string;
  maxCq: number;
  recommendedRange: string;
  quickCqs: Array<{ value: number; tag: string }>;
}

export const JASNA_CODEC_OPTIONS: readonly JasnaCodecOption[] = [
  {
    value: 'hevc',
    label: 'HEVC / H.265 (推荐)',
    shortLabel: 'HEVC',
    desc: '体积小画质高，T4 / L4 / G4 均支持 NVENC 硬件编码',
    maxCq: 51,
    recommendedRange: '18–22',
    quickCqs: [
      { value: 18, tag: '精修' },
      { value: 20, tag: '推荐' },
      { value: 22, tag: '均衡' },
    ],
  },
  {
    value: 'h264',
    label: 'H.264 / AVC (高兼容)',
    shortLabel: 'H.264',
    desc: '老设备与网页播放器兼容性最佳，同画质下文件体积比 HEVC 大约 30–50%',
    maxCq: 51,
    recommendedRange: '18–21',
    quickCqs: [
      { value: 18, tag: '精修' },
      { value: 20, tag: '推荐' },
      { value: 22, tag: '省体积' },
    ],
  },
  {
    value: 'av1',
    label: 'AV1 (Ada / Blackwell)',
    shortLabel: 'AV1',
    desc: '压缩率最高，但仅 L4 / G4 / RTX 40·50 支持硬件编码（T4 不支持）',
    maxCq: 63,
    recommendedRange: '24–30',
    quickCqs: [
      { value: 24, tag: '精修' },
      { value: 27, tag: '推荐' },
      { value: 30, tag: '省体积' },
    ],
  },
] as const;

export const JASNA_LTX_OVERLAP_OPTIONS = [
  { value: 17, label: '17 帧（默认 · 最快）', desc: '官方默认，速度快，适合大多数镜头与静止码段' },
  { value: 25, label: '25 帧（轻度增强）', desc: '轻微增加片段过渡帧，适合动作稍快镜头' },
  { value: 33, label: '33 帧（防闪烁推荐）', desc: '提升时间连贯性，减少快切/抖动处边界闪烁，耗时略增' },
  { value: 41, label: '41 帧（高连贯）', desc: '进一步减少高速运动闪烁，推理耗时明显增加' },
  { value: 49, label: '49 帧（最高重叠）', desc: '最高时间平滑度，耗时显著增加，仅剧烈运动长镜头建议' },
] as const;

export const JASNA_LTX_VAE_OPTIONS = [
  {
    value: 'auto',
    label: 'auto（按模型自动）',
    shortLabel: 'auto · 自动',
    desc: 'ltx-basic 自动设为 Enc=half / Dec=max；其余 LTX 默认 Enc=full / Dec=full',
  },
  {
    value: 'full',
    label: 'full（最高锐度 · 最慢）',
    shortLabel: 'full · 最锐利',
    desc: '保留最完整纹理与高频锐度，但编解码耗时最长',
  },
  {
    value: 'half',
    label: 'half（速度画质均衡）',
    shortLabel: 'half · 均衡',
    desc: '比 full 明显提速，通常仅带来极轻微细节差异',
  },
  {
    value: 'max',
    label: 'max（最快速度 · 略柔和）',
    shortLabel: 'max · 最快/柔',
    desc: '注意：max 表示极速/激进模式而非最高画质，画面纹理会略柔和',
  },
] as const;

export const JASNA_UPSCALE_OPTIONS = [
  {
    value: 'none',
    label: 'none（不超分 · 原分辨率）',
    desc: '仅修复原分辨率内容；原片已为 1080p+ 且清晰时建议保持不超分',
  },
  {
    value: 'span',
    label: 'span（快速轻量超分）',
    desc: '速度最快，NVIDIA / AMD 通用，适合老片轻度拉高至 1080p/1440p',
  },
  {
    value: 'realplksr',
    label: 'realplksr（精细纹理超分）',
    desc: '细节还原与去压缩噪点最强但耗时显著更高，建议搭配 L4/G4 与低 CQ',
  },
  {
    value: 'rtx-super-res',
    label: 'rtx-super-res（RTX 硬件超分）',
    desc: '调用 NVIDIA RTX 视频超分硬件加速极快，仅限 RTX 显卡且需较新驱动（Linux ≥ 580 / Win ≥ 610）',
  },
] as const;

export const JASNA_UPSCALE_HEIGHT_OPTIONS = [
  { value: 1080, label: '1080p（FHD · 性价比首选）', desc: '适合 480p–720p 标清老片提升至主流全高清' },
  { value: 1440, label: '1440p（2K · 清晰均衡）', desc: '适合 720p–1080p 片源适度增强观感，体积增幅可控' },
  { value: 2160, label: '2160p（4K · 高耗时高体积）', desc: '超分耗时与输出体积大幅上升，建议配合较低 CQ（18–20）与高配显卡' },
] as const;

export const JASNA_ENCODER_SETTINGS_PRESETS = [
  { label: '默认留空', value: '', hint: '交由 Jasna 默认参数' },
  { label: 'p4 快速', value: 'preset=p4', hint: 'NVENC 较快导出' },
  { label: 'p5 均衡', value: 'preset=p5', hint: 'NVENC 速度/压缩均衡' },
  { label: 'p6 高质量', value: 'preset=p6', hint: 'NVENC 高质量导出（推荐）' },
  { label: 'p7 极限', value: 'preset=p7', hint: 'NVENC 最高压缩效率，导出较慢' },
] as const;

export interface JasnaAdvancedParamValues {
  codec: string;
  cq: number;
  ltx_overlap: number;
  ltx_vae_encoder: string;
  ltx_vae_decoder: string;
  ltx_fast: boolean;
  ltx_large_canvas: boolean;
  upscale: string;
  upscale_height: number;
  encoder_settings: string;
}

export interface JasnaAdvancedCompanionBundle {
  id: string;
  name: string;
  badge: string;
  summary: string;
  companionHint: string;
  params: JasnaAdvancedParamValues;
}

export const JASNA_ADVANCED_COMPANION_BUNDLES: readonly JasnaAdvancedCompanionBundle[] = [
  {
    id: 'balanced',
    name: '日常均衡（默认推荐）',
    badge: '通用',
    summary: 'HEVC · CQ 20 · Ovlp 17 · VAE auto · 不超分',
    companionHint: '配套建议：模型 ltx / ltx-4step · 显卡 T4 / L4 / G4',
    params: {
      codec: 'hevc',
      cq: 20,
      ltx_overlap: 17,
      ltx_vae_encoder: 'auto',
      ltx_vae_decoder: 'auto',
      ltx_fast: false,
      ltx_large_canvas: false,
      upscale: 'none',
      upscale_height: 1080,
      encoder_settings: '',
    },
  },
  {
    id: 'cinema',
    name: '极致画质（特写 / 大码）',
    badge: '高画质',
    summary: 'HEVC · CQ 18 · Ovlp 33 · VAE full · Large Canvas · p6',
    companionHint: '配套建议：模型 ltx-undistilled / ltx-8step · 显卡 L4 (24GB) / G4 (96GB)',
    params: {
      codec: 'hevc',
      cq: 18,
      ltx_overlap: 33,
      ltx_vae_encoder: 'full',
      ltx_vae_decoder: 'full',
      ltx_fast: false,
      ltx_large_canvas: true,
      upscale: 'none',
      upscale_height: 1080,
      encoder_settings: 'preset=p6',
    },
  },
  {
    id: 'blackwell_fast',
    name: 'G4 / RTX 50 极速',
    badge: 'Blackwell',
    summary: 'HEVC · CQ 19 · Ovlp 17 · VAE auto · --ltx-fast · p5',
    companionHint: '配套建议：模型 ltx-undistilled / ltx-8step · 仅限 Blackwell（G4 / RTX 50）',
    params: {
      codec: 'hevc',
      cq: 19,
      ltx_overlap: 17,
      ltx_vae_encoder: 'auto',
      ltx_vae_decoder: 'auto',
      ltx_fast: true,
      ltx_large_canvas: false,
      upscale: 'none',
      upscale_height: 1080,
      encoder_settings: 'preset=p5',
    },
  },
  {
    id: 'upscale_1080',
    name: '老片超分 1080p',
    badge: '超分',
    summary: 'HEVC · CQ 19 · Ovlp 25 · VAE auto · span 1080p · p5',
    companionHint: '配套建议：模型 ltx / ltx-8step · 适合 480p–720p 片源 · 显卡 L4 / G4',
    params: {
      codec: 'hevc',
      cq: 19,
      ltx_overlap: 25,
      ltx_vae_encoder: 'auto',
      ltx_vae_decoder: 'auto',
      ltx_fast: false,
      ltx_large_canvas: false,
      upscale: 'span',
      upscale_height: 1080,
      encoder_settings: 'preset=p5',
    },
  },
  {
    id: 'upscale_4k_pro',
    name: '精修 + 4K 超分',
    badge: '4K',
    summary: 'HEVC · CQ 18 · Ovlp 33 · VAE full · Large · realplksr 4K · p6',
    companionHint: '配套建议：模型 ltx-undistilled · 推荐 G4 / 高配卡（耗时较长）',
    params: {
      codec: 'hevc',
      cq: 18,
      ltx_overlap: 33,
      ltx_vae_encoder: 'full',
      ltx_vae_decoder: 'full',
      ltx_fast: false,
      ltx_large_canvas: true,
      upscale: 'realplksr',
      upscale_height: 2160,
      encoder_settings: 'preset=p6',
    },
  },
  {
    id: 'fast_batch',
    name: '省时批量（T4 推荐）',
    badge: '省时',
    summary: 'HEVC · CQ 22 · Ovlp 17 · VAE half · 不超分 · p4',
    companionHint: '配套建议：模型 ltx / ltx-basic · 适合 T4 省时长队列批量处理',
    params: {
      codec: 'hevc',
      cq: 22,
      ltx_overlap: 17,
      ltx_vae_encoder: 'half',
      ltx_vae_decoder: 'half',
      ltx_fast: false,
      ltx_large_canvas: false,
      upscale: 'none',
      upscale_height: 1080,
      encoder_settings: 'preset=p4',
    },
  },
] as const;

const ENCODER_SETTINGS_SAFE_RE = /^[A-Za-z0-9_=.,:-]{0,128}$/;

export function validateEncoderSettings(raw: string): string | null {
  const s = raw.trim();
  if (!s) return null;
  if (s.length > 128) {
    return '自定义编码参数长度不能超过 128 个字符';
  }
  if (/\s/.test(s)) {
    return '不能包含空格，多个参数请使用英文逗号分隔（如 preset=p6,rc-lookahead=32）';
  }
  if (!ENCODER_SETTINGS_SAFE_RE.test(s)) {
    return '仅支持字母、数字及 _ = . , : - 字符（例如 preset=p5）';
  }
  return null;
}

export function getCqGuidance(
  codec: string,
  cq: number
): { recommendedRange: string; status: 'optimal' | 'high_bitrate' | 'low_quality'; text: string } {
  const norm = (codec || 'hevc').toLowerCase();
  if (norm === 'av1') {
    if (cq < 22) {
      return {
        recommendedRange: '24–30',
        status: 'high_bitrate',
        text: 'AV1 推荐 CQ 24–30；当前偏低，体积显著增大但肉眼提升有限',
      };
    }
    if (cq > 34) {
      return {
        recommendedRange: '24–30',
        status: 'low_quality',
        text: 'AV1 推荐 CQ 24–30；当前偏高，暗部与细节可能出现涂抹/块效应',
      };
    }
    return {
      recommendedRange: '24–30',
      status: 'optimal',
      text: '数值越小画质越好体积越大；AV1 常用甜点区间 24–30（27 为默认均衡）',
    };
  }
  if (norm === 'h264') {
    if (cq < 16) {
      return {
        recommendedRange: '18–21',
        status: 'high_bitrate',
        text: 'H.264 推荐 CQ 18–21；当前偏低，输出文件会明显偏大',
      };
    }
    if (cq > 25) {
      return {
        recommendedRange: '18–21',
        status: 'low_quality',
        text: 'H.264 推荐 CQ 18–21；当前偏高，可能损失修复后的精细纹理',
      };
    }
    return {
      recommendedRange: '18–21',
      status: 'optimal',
      text: '数值越小画质越好体积越大；H.264 推荐 18–21（20 为默认均衡）',
    };
  }
  if (cq < 16) {
    return {
      recommendedRange: '18–22',
      status: 'high_bitrate',
      text: 'HEVC 推荐 CQ 18–22；当前偏低，体积显著增大且收益递减',
    };
  }
  if (cq > 26) {
    return {
      recommendedRange: '18–22',
      status: 'low_quality',
      text: 'HEVC 推荐 CQ 18–22；当前偏高，可能产生压缩模糊或色带',
    };
  }
  return {
    recommendedRange: '18–22',
    status: 'optimal',
    text: '数值越小画质越好体积越大；HEVC 推荐 18–22（18 精修 / 20 均衡）',
  };
}

export function getAutoVaeResolutionText(model: string): string {
  const m = (model || '').toLowerCase();
  if (!m.startsWith('ltx')) {
    return '仅 LTX 系列模型使用 VAE 编解码精度设置';
  }
  if (m === 'ltx-basic') {
    return '当前模型为 ltx-basic：auto 将自动解析为 Encoder=half、Decoder=max';
  }
  return `当前模型 (${model})：auto 将自动解析为 Encoder=full、Decoder=full`;
}

export interface JasnaAdvancedParamTip {
  level: 'warning' | 'info';
  text: string;
}

export function getAdvancedParamTips(
  params: JasnaAdvancedParamValues & { model: string }
): JasnaAdvancedParamTip[] {
  const tips: JasnaAdvancedParamTip[] = [];
  const modelLow = (params.model || '').toLowerCase();
  const isLtx = modelLow.startsWith('ltx');

  if (!isLtx) {
    tips.push({
      level: 'info',
      text: '当前选择 BasicVSR++，所有 LTX 专属参数（Overlap / VAE / --fast / --large-canvas）均不会传递给 Jasna。',
    });
  } else {
    if (params.ltx_fast) {
      tips.push({
        level: 'warning',
        text: '已开启 --ltx-fast（NVFP4）：仅支持 RTX 50 / Blackwell 架构显卡（如 Colab G4），在 T4 / L4 / RTX 40 上运行会报错失败。',
      });
    }
    if (params.ltx_large_canvas) {
      tips.push({
        level: 'info',
        text: '已开启 --ltx-large-canvas：需约 ≥ 9 GB 空闲显存（推荐 L4 24GB / G4 96GB），耗时约增至 2–3×；显存不足的片段会自动回退标准画布。',
      });
    }
    if (params.ltx_vae_encoder === 'max' || params.ltx_vae_decoder === 'max') {
      tips.push({
        level: 'info',
        text: '提示：VAE 中的 max 代表「最快速度模式」（略柔和），而非最高画质；追求最高锐度请选 full 或 auto。',
      });
    }
    if (params.ltx_overlap >= 41) {
      tips.push({
        level: 'info',
        text: `Overlap 设为 ${params.ltx_overlap} 帧会明显增加推理耗时；常规片源通常 17 或 33 帧即可。`,
      });
    }
  }

  if (params.codec === 'av1') {
    tips.push({
      level: 'warning',
      text: 'AV1 硬件编码需要 Ada / Blackwell 显卡（L4 / G4 / RTX 40·50），T4 节点不支持 AV1 NVENC。',
    });
  }

  if (params.upscale === 'rtx-super-res') {
    tips.push({
      level: 'warning',
      text: 'rtx-super-res 仅支持 NVIDIA RTX 显卡且依赖较新驱动（Linux ≥ 580 / Windows ≥ 610），若节点驱动过旧请改用 span 或 realplksr。',
    });
  } else if (params.upscale === 'realplksr' && params.upscale_height >= 2160) {
    tips.push({
      level: 'info',
      text: 'realplksr + 2160p 4K 超分耗时与文件体积均大幅上升，建议配合较低 CQ（18–20）并优先调度到 L4 / G4 节点。',
    });
  }

  return tips;
}

export function formatAdvancedSummary(
  params: JasnaAdvancedParamValues & { model?: string }
): string {
  const codecUpper = (params.codec || 'hevc').toUpperCase();
  const isLtx = !params.model || params.model.toLowerCase().startsWith('ltx');
  const parts: string[] = [`${codecUpper} CQ${params.cq}`];
  if (isLtx) {
    parts.push(`Ovlp ${params.ltx_overlap}`);
    const enc = params.ltx_vae_encoder || 'auto';
    const dec = params.ltx_vae_decoder || 'auto';
    parts.push(enc === dec ? `VAE ${enc}` : `VAE ${enc}/${dec}`);
    if (params.ltx_fast) parts.push('fast');
    if (params.ltx_large_canvas) parts.push('large-canvas');
  }
  if (params.upscale && params.upscale !== 'none') {
    parts.push(`${params.upscale} ${params.upscale_height}p`);
  } else {
    parts.push('不超分');
  }
  if (params.encoder_settings.trim()) {
    parts.push(params.encoder_settings.trim());
  }
  return parts.join(' · ');
}
