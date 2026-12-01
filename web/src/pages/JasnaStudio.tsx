import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  CloudUpload,
  Copy,
  Download,
  FileText,
  Film,
  FolderOpen,
  KeyRound,
  ListOrdered,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  Rocket,
  RotateCcw,
  Save,
  Settings2,
  Square,
  TerminalSquare,
  Trash2,
  Unplug,
  Upload,
  Video,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  DownloadBatchStatus,
  JasnaConfig,
  JasnaConfigResponse,
  JasnaOverview,
  JasnaTaskLogs,
  JasnaTaskStatus,
  SessionInfo,
} from '../types';
import { pushRoute } from '../utils/router';
import { useToast } from '../components/Toast';
import { RemoteVideoPickerModal } from '../components/RemoteVideoPickerModal';
import { TaskStageProgress } from '../components/TaskStageProgress';
import { VideoDownloadPanel } from '../components/VideoDownloadPanel';

interface JasnaStudioProps {
  sessions: SessionInfo[];
  initialSession?: string;
  visible?: boolean;
  onOpenTerminal: (session: string, tabId: string, title: string) => void;
}

const JASNA_MODELS = [
  { value: 'ltx-undistilled', label: 'LTX Top Quality (ltx-undistilled)', desc: '最高画质未蒸馏模型，约 5x 标准耗时，推荐 G4 / H100' },
  { value: 'ltx-8step', label: 'LTX High Quality (ltx-8step)', desc: '高画质 8 步推理，约 2.5x 标准耗时' },
  { value: 'ltx-4step', label: 'LTX Good Quality (ltx-4step)', desc: '良好画质 4 步推理，约 1.5x 标准耗时' },
  { value: 'ltx', label: 'LTX Standard Quality (ltx)', desc: '官方默认推荐平衡档位' },
  { value: 'ltx-basic', label: 'LTX Basic Quality (ltx-basic)', desc: '基础画质快速模式，约 1.7x 提速' },
  { value: 'basicvsrpp', label: 'BasicVSR++ (basicvsrpp)', desc: '开源快速修复模型，无需 LTX 在线激活' },
];

const STAGE_LABELS: Record<string, { label: string; cls: string }> = {
  waiting: { label: '等待排队', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  queued: { label: '排队启动中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  activating: { label: '在线激活校验', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  scanning: { label: '检测扫描中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  encoding: { label: 'VAE 编码中', cls: 'bg-violet-500/15 text-violet-400 border-violet-500/30' },
  denoising: { label: 'AI 推理修复中', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  processing: { label: '推理修复中', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  upscaling: { label: '超分增强中', cls: 'bg-fuchsia-500/15 text-fuchsia-400 border-fuchsia-500/30' },
  exporting: { label: '合成导出中', cls: 'bg-cyan-500/15 text-cyan-400 border-cyan-500/30' },
  uploading: { label: '上传 Google Drive', cls: 'bg-indigo-500/15 text-indigo-400 border-indigo-500/30' },
  succeeded: { label: '已完成', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-600/25 text-slate-300 border-slate-600/40' },
};

const ACTIVE_TASK_STAGES = new Set([
  'queued',
  'activating',
  'scanning',
  'encoding',
  'denoising',
  'processing',
  'upscaling',
  'exporting',
  'uploading',
]);

function getTaskStageMeta(task: JasnaTaskStatus): { label: string; cls: string } {
  const base = STAGE_LABELS[task.stage] || STAGE_LABELS.queued;
  const isLTX = task.model?.toLowerCase().startsWith('ltx');
  if (task.stage === 'exporting' && !isLTX) {
    return { ...base, label: '编码导出中' };
  }
  if (task.stage === 'denoising' && task.mode === 'trial') {
    return { ...base, label: '试用推理中' };
  }
  if (task.stage === 'processing' && task.mode === 'trial') {
    return { ...base, label: '试用测速中' };
  }
  return base;
}

function getTaskItemStageBadge(stage: string, model?: string): { text: string; cls: string } {
  const isLTX = model?.toLowerCase().startsWith('ltx');
  switch (stage) {
    case 'succeeded':
      return { text: '完成', cls: 'text-emerald-400 bg-emerald-500/15 border-emerald-500/30' };
    case 'scanning':
      return { text: '检测扫描', cls: 'text-sky-400 bg-sky-500/15 border-sky-500/30' };
    case 'encoding':
      return { text: 'VAE 编码', cls: 'text-violet-400 bg-violet-500/15 border-violet-500/30' };
    case 'denoising':
      return { text: 'AI 推理', cls: 'text-emerald-400 bg-emerald-500/15 border-emerald-500/30' };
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

const DOWNLOAD_STAGE_META: Record<string, { label: string; cls: string }> = {
  queued: { label: '启动中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  downloading: { label: '下载中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  succeeded: { label: '全部完成', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  partial: { label: '部分失败', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-600/25 text-slate-300 border-slate-600/40' },
};

const DOWNLOAD_ITEM_STAGE_META: Record<string, { label: string; cls: string }> = {
  pending: { label: '排队', cls: 'bg-slate-700/40 text-slate-400 border-slate-700/60' },
  downloading: { label: '下载中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  succeeded: { label: '完成', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-600/25 text-slate-300 border-slate-600/40' },
};

function formatBytes(bytes?: number): string {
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

function formatPctValue(v?: number): string {
  const clamped = Math.max(0, Math.min(100, Number(v) || 0));
  const rounded = Math.round(clamped * 10) / 10;
  return Number.isInteger(rounded) ? `${rounded}%` : `${rounded.toFixed(1)}%`;
}

function formatTaskTime(iso?: string): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '-';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function formatTaskDuration(sec?: number): string {
  if (sec === undefined || sec === null || sec < 0) return '-';
  const whole = Math.floor(sec);
  if (whole < 60) return `${whole}s`;
  const h = Math.floor(whole / 3600);
  const m = Math.floor((whole % 3600) / 60);
  const s = whole % 60;
  if (h > 0) return `${h}h ${m}m ${s}s`;
  return `${m}m ${s}s`;
}

function deriveStemFromPath(inputPath: string): string {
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

function normalizeUploadSuffix(raw: string): string {
  const s = raw.trim();
  if (!s) return '';
  return s.startsWith('.') ? s : `.${s}`;
}

function validateUploadSuffix(raw: string): string | null {
  const s = raw.trim();
  if (!s) return null;
  const ext = s.startsWith('.') ? s.slice(1) : s;
  if (!ext || ext.includes('..') || ext.endsWith('.') || !/^[A-Za-z0-9][A-Za-z0-9._-]{0,31}$/.test(ext)) {
    return '上传后缀格式无效，支持字母、数字、点、下划线和连字符（1-32位，如 .bin / .dat），留空表示不修改后缀';
  }
  return null;
}

const UPLOAD_SUFFIX_PRESETS: { label: string; value: string }[] = [
  { label: '.bin', value: '.bin' },
  { label: '.dat', value: '.dat' },
  { label: '.zip', value: '.zip' },
  { label: '不修改', value: '' },
];

export const JasnaStudio: React.FC<JasnaStudioProps> = ({
  sessions,
  initialSession,
  visible = true,
  onOpenTerminal,
}) => {
  const { pushToast } = useToast();
  const activeSessions = sessions.filter((s) => !s.is_orphan);

  const [session, setSession] = useState(() => {
    if (initialSession) return initialSession;
    try {
      return localStorage.getItem('jasna_selected_session') || '';
    } catch {
      return '';
    }
  });
  const sessionExists = Boolean(session && activeSessions.some((s) => s.name === session));
  const selectedSessInfo = activeSessions.find((s) => s.name === session) || null;
  const lastInitialRef = useRef<string | undefined>(undefined);

  const [overview, setOverview] = useState<JasnaOverview | null>(null);
  const [cfgMeta, setCfgMeta] = useState<JasnaConfigResponse | null>(null);
  const [loadingOverview, setLoadingOverview] = useState(false);
  const [autoPoll, setAutoPoll] = useState(true);

  // Task submission form state
  const [inputSource, setInputSource] = useState<'remote' | 'batch' | 'dir' | 'upload'>('remote');
  const [inputPath, setInputPath] = useState('/content/input.mp4');
  const [batchPaths, setBatchPaths] = useState<string[]>([]);
  const [batchManualInput, setBatchManualInput] = useState('');
  const [inputDir, setInputDir] = useState('/content/jasna-inputs');
  const [outputDir, setOutputDir] = useState('');
  const [outputPath, setOutputPath] = useState('');
  const [outputFormat, setOutputFormat] = useState<'mp4' | 'mkv'>('mp4');
  const [uploadingFile, setUploadingFile] = useState(false);
  const [uploadPct, setUploadPct] = useState(0);
  const [downloadModalOpen, setDownloadModalOpen] = useState(false);
  const [downloadBatches, setDownloadBatches] = useState<DownloadBatchStatus[]>([]);
  const [expandedDownloads, setExpandedDownloads] = useState<Record<string, boolean>>({});
  const [expandedBatchTasks, setExpandedBatchTasks] = useState<Record<string, boolean>>({});
  const [resumingTaskId, setResumingTaskId] = useState<string>('');
  const [startingTaskId, setStartingTaskId] = useState<string>('');
  const [historyFilter, setHistoryFilter] = useState<'all' | 'inference' | 'download'>('all');
  const formSectionRef = useRef<HTMLFormElement | null>(null);

  const [model, setModel] = useState('ltx-undistilled');
  const [mode, setMode] = useState<'run' | 'trial'>('run');
  const [autoUpload, setAutoUpload] = useState(true);
  const [uploadMode, setUploadMode] = useState<'rclone' | 'drive_mount'>('rclone');
  const [uploadSuffix, setUploadSuffix] = useState('.bin');
  const [driveDest, setDriveDest] = useState('gdrive:Jasna/output');

  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [codec, setCodec] = useState('hevc');
  const [cq, setCq] = useState(20);
  const [ltxFast, setLtxFast] = useState(false);
  const [ltxLargeCanvas, setLtxLargeCanvas] = useState(false);
  const [ltxOverlap, setLtxOverlap] = useState(17);
  const [vaeEncoder, setVaeEncoder] = useState('auto');
  const [vaeDecoder, setVaeDecoder] = useState('auto');
  const [upscale, setUpscale] = useState('none');
  const [upscaleHeight, setUpscaleHeight] = useState(1080);
  const [encoderSettings, setEncoderSettings] = useState('');

  const [submitting, setSubmitting] = useState(false);
  const [deploying, setDeploying] = useState(false);
  const [confirmUpdateOpen, setConfirmUpdateOpen] = useState(false);
  const [confirmCancelTask, setConfirmCancelTask] = useState<JasnaTaskStatus | null>(null);
  const [cancellingTaskId, setCancellingTaskId] = useState<string>('');
  const [confirmCancelDownload, setConfirmCancelDownload] = useState<DownloadBatchStatus | null>(null);
  const [cancellingDownloadId, setCancellingDownloadId] = useState<string>('');
  const [activating, setActivating] = useState(false);
  const [inlineLicenseCode, setInlineLicenseCode] = useState('');
  const [testingUpload, setTestingUpload] = useState(false);
  const [savingFormCfg, setSavingFormCfg] = useState(false);
  const [formJustSaved, setFormJustSaved] = useState(false);

  const cfgMetaRef = useRef<JasnaConfigResponse | null>(null);
  const configHydratedRef = useRef(false);
  const lastSavedFormSigRef = useRef('');
  const savedBadgeTimerRef = useRef<number | null>(null);

  // Logs & Config Modal
  const [logsTargetId, setLogsTargetId] = useState<string>('');
  const [logsKind, setLogsKind] = useState<'task' | 'download'>('task');
  const [logsOpen, setLogsOpen] = useState(false);
  const [logsData, setLogsData] = useState<JasnaTaskLogs | null>(null);
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [cfgModalOpen, setCfgModalOpen] = useState(false);
  const [videoPickerOpen, setVideoPickerOpen] = useState(false);
  const [videoPickerTarget, setVideoPickerTarget] = useState<
    'single-file' | 'batch-multi' | 'batch-append' | 'input-dir' | 'output-dir'
  >('single-file');
  const [focusedTaskId, setFocusedTaskId] = useState<string>('');

  useEffect(() => {
    setFocusedTaskId('');
    setExpandedDownloads({});
    setExpandedBatchTasks({});
  }, [session]);

  useEffect(() => {
    if (!session) return;
    try {
      localStorage.setItem('jasna_selected_session', session);
    } catch {
      // ignore storage errors
    }
  }, [session]);

  useEffect(() => {
    if (visible && initialSession && initialSession !== lastInitialRef.current) {
      if (activeSessions.some((s) => s.name === initialSession)) {
        lastInitialRef.current = initialSession;
        setSession(initialSession);
        return;
      }
    }
    if ((!session || !activeSessions.some((s) => s.name === session)) && activeSessions.length > 0) {
      setSession(activeSessions[0].name);
    }
  }, [visible, initialSession, activeSessions, session]);

  const loadConfig = useCallback(async () => {
    try {
      const res = await api.getJasnaConfig();
      cfgMetaRef.current = res;
      setCfgMeta(res);
      const c = res.config;
      const nextMode: 'run' | 'trial' = c.default_mode === 'trial' ? 'trial' : 'run';
      const nextSource: 'remote' | 'batch' | 'dir' | 'upload' =
        c.input_source === 'upload' || c.input_source === 'batch' || c.input_source === 'dir'
          ? c.input_source
          : 'remote';
      const nextModel = c.default_model || 'ltx-undistilled';
      const nextFmt: 'mp4' | 'mkv' = c.output_format === 'mkv' ? 'mkv' : 'mp4';
      const nextCodec = c.codec || 'hevc';
      const nextCQ = c.cq || 20;
      const nextFast = Boolean(c.ltx_fast);
      const nextLarge = Boolean(c.ltx_large_canvas);
      const nextOverlap = c.ltx_overlap || 17;
      const nextVaeEnc = c.ltx_vae_encoder || 'auto';
      const nextVaeDec = c.ltx_vae_decoder || 'auto';
      const nextUpscale = c.upscale || 'none';
      const nextUpscaleH = c.upscale_height || 1080;
      const nextEncSettings = c.encoder_settings || '';
      const nextAutoUpload = c.auto_upload;
      const nextUploadMode: 'rclone' | 'drive_mount' =
        c.upload_mode === 'drive_mount' ? 'drive_mount' : 'rclone';
      const nextUploadSuffix = c.upload_suffix ?? '.bin';
      const nextDriveDest =
        nextUploadMode === 'drive_mount' ? c.drive_mount_dir : c.drive_dest;

      lastSavedFormSigRef.current = JSON.stringify({
        default_mode: nextMode,
        input_source: nextSource,
        default_model: nextModel,
        output_format: nextFmt,
        codec: nextCodec,
        cq: nextCQ,
        ltx_fast: nextFast,
        ltx_large_canvas: nextLarge,
        ltx_overlap: nextOverlap,
        ltx_vae_encoder: nextVaeEnc,
        ltx_vae_decoder: nextVaeDec,
        upscale: nextUpscale,
        upscale_height: nextUpscaleH,
        encoder_settings: nextEncSettings.trim(),
        auto_upload: nextAutoUpload,
        upload_mode: nextUploadMode,
        upload_suffix: nextUploadSuffix,
        drive_dest: nextDriveDest.trim(),
      });

      setMode(nextMode);
      setInputSource(nextSource);
      setModel(nextModel);
      setOutputFormat(nextFmt);
      setCodec(nextCodec);
      setCq(nextCQ);
      setLtxFast(nextFast);
      setLtxLargeCanvas(nextLarge);
      setLtxOverlap(nextOverlap);
      setVaeEncoder(nextVaeEnc);
      setVaeDecoder(nextVaeDec);
      setUpscale(nextUpscale);
      setUpscaleHeight(nextUpscaleH);
      setEncoderSettings(nextEncSettings);
      setAutoUpload(nextAutoUpload);
      setUploadMode(nextUploadMode);
      setUploadSuffix(nextUploadSuffix);
      setDriveDest(nextDriveDest);
      configHydratedRef.current = true;
    } catch {
      // ignore initial config error
    }
  }, []);

  useEffect(() => {
    loadConfig();
  }, [loadConfig]);

  useEffect(() => {
    return () => {
      if (savedBadgeTimerRef.current !== null) {
        window.clearTimeout(savedBadgeTimerRef.current);
      }
    };
  }, []);

  const uploadSuffixErr = useMemo(() => validateUploadSuffix(uploadSuffix), [uploadSuffix]);
  const effectiveUploadSuffix = useMemo(
    () => (uploadSuffixErr ? '' : normalizeUploadSuffix(uploadSuffix)),
    [uploadSuffix, uploadSuffixErr]
  );

  const persistFormConfig = useCallback(
    async (showToast = false) => {
      const meta = cfgMetaRef.current;
      if (!meta) return;
      if (uploadSuffixErr) {
        if (showToast) {
          pushToast({
            type: 'error',
            title: '上传后缀格式无效',
            detail: uploadSuffixErr,
          });
        }
        return;
      }
      const normUploadSuffix = normalizeUploadSuffix(uploadSuffix);
      const base = meta.config;
      const sigObj = {
        default_mode: mode,
        input_source: inputSource,
        default_model: model,
        output_format: outputFormat,
        codec,
        cq,
        ltx_fast: ltxFast,
        ltx_large_canvas: ltxLargeCanvas,
        ltx_overlap: ltxOverlap,
        ltx_vae_encoder: vaeEncoder,
        ltx_vae_decoder: vaeDecoder,
        upscale,
        upscale_height: upscaleHeight,
        encoder_settings: encoderSettings.trim(),
        auto_upload: autoUpload,
        upload_mode: uploadMode,
        upload_suffix: normUploadSuffix,
        drive_dest: driveDest.trim(),
      };
      const sig = JSON.stringify(sigObj);
      if (!showToast && sig === lastSavedFormSigRef.current) {
        return;
      }

      const payload: JasnaConfig = {
        ...base,
        license_code: '',
        rclone_config: '',
        default_mode: mode,
        input_source: inputSource,
        default_model: model,
        output_format: outputFormat,
        codec,
        cq,
        ltx_fast: ltxFast,
        ltx_large_canvas: ltxLargeCanvas,
        ltx_overlap: ltxOverlap,
        ltx_vae_encoder: vaeEncoder,
        ltx_vae_decoder: vaeDecoder,
        upscale,
        upscale_height: upscaleHeight,
        encoder_settings: encoderSettings.trim(),
        auto_upload: autoUpload,
        upload_mode: uploadMode,
        upload_suffix: normUploadSuffix,
        drive_dest: uploadMode === 'rclone' ? driveDest.trim() || base.drive_dest : base.drive_dest,
        drive_mount_dir:
          uploadMode === 'drive_mount' ? driveDest.trim() || base.drive_mount_dir : base.drive_mount_dir,
      };

      if (showToast) setSavingFormCfg(true);
      try {
        const updated = await api.updateJasnaConfig({
          ...payload,
          clear_license_code: false,
          clear_rclone_config: false,
        });
        lastSavedFormSigRef.current = sig;
        cfgMetaRef.current = updated;
        setCfgMeta(updated);
        setFormJustSaved(true);
        if (savedBadgeTimerRef.current !== null) {
          window.clearTimeout(savedBadgeTimerRef.current);
        }
        savedBadgeTimerRef.current = window.setTimeout(() => {
          setFormJustSaved(false);
        }, 2500);
        if (showToast) {
          pushToast({
            type: 'success',
            title: '已保存新建任务默认参数',
            detail: 'VM 本地路径及自定义输出路径不保存，其余参数下次自动复用',
          });
        }
      } catch (err) {
        if (showToast) {
          pushToast({
            type: 'error',
            title: '保存任务参数失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      } finally {
        if (showToast) setSavingFormCfg(false);
      }
    },
    [
      mode,
      inputSource,
      model,
      outputFormat,
      codec,
      cq,
      ltxFast,
      ltxLargeCanvas,
      ltxOverlap,
      vaeEncoder,
      vaeDecoder,
      upscale,
      upscaleHeight,
      encoderSettings,
      autoUpload,
      uploadMode,
      uploadSuffix,
      uploadSuffixErr,
      driveDest,
      pushToast,
    ]
  );

  useEffect(() => {
    if (!configHydratedRef.current || !cfgMetaRef.current) return;
    const timer = window.setTimeout(() => {
      void persistFormConfig(false);
    }, 600);
    return () => window.clearTimeout(timer);
  }, [persistFormConfig]);

  const fetchOverview = useCallback(
    async (silent = false, force = false) => {
      if (!session || !sessionExists) {
        setOverview(null);
        return;
      }
      if (!silent) setLoadingOverview(true);
      try {
        const data = await api.jasnaOverview(session, force);
        setOverview(data);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '获取 Jasna 状态失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      } finally {
        if (!silent) setLoadingOverview(false);
      }
    },
    [session, sessionExists, pushToast]
  );

  const fetchDownloads = useCallback(
    async (silent = false, force = false) => {
      if (!session || !sessionExists) {
        setDownloadBatches([]);
        return;
      }
      try {
        const res = await api.listDownloads(session, force);
        setDownloadBatches(res.downloads || []);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '获取批量下载列表失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      }
    },
    [session, sessionExists, pushToast]
  );

  const activeDownloadCount = useMemo(
    () => downloadBatches.filter((b) => b.stage === 'queued' || b.stage === 'downloading').length,
    [downloadBatches]
  );

  useEffect(() => {
    if (visible && session && sessionExists) {
      fetchOverview(false);
      void fetchDownloads(true);
    }
  }, [visible, session, sessionExists, fetchOverview, fetchDownloads]);

  useEffect(() => {
    if (!visible || !autoPoll || !session || !sessionExists) return;
    const hasActive = Boolean(
      overview?.active_task ||
        (overview?.waiting_task_count || 0) > 0 ||
        overview?.deploy?.stage === 'deploying' ||
        activeDownloadCount > 0
    );
    const intervalMs = hasActive ? (overview?.ssh_tunnel_active ? 2500 : 3500) : 8000;
    const timer = window.setInterval(() => {
      fetchOverview(true);
      void fetchDownloads(true);
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [
    visible,
    autoPoll,
    session,
    sessionExists,
    overview?.active_task,
    overview?.waiting_task_count,
    overview?.deploy?.stage,
    overview?.ssh_tunnel_active,
    activeDownloadCount,
    fetchOverview,
    fetchDownloads,
  ]);

  const fetchLogs = useCallback(
    async (targetId: string, kind: 'task' | 'download' = 'task', silent = false) => {
      if (!session || !sessionExists || !targetId) return;
      if (!silent) setLoadingLogs(true);
      try {
        if (kind === 'download') {
          const res = await api.downloadLogs(session, targetId, 300);
          setLogsData({
            task_id: res.batch_id,
            tmux_alive: res.tmux_alive,
            stage: res.stage,
            progress: 0,
            log_text: res.log_text,
            pane_text: res.pane_text,
          });
        } else {
          const res = await api.jasnaTaskLogs(session, targetId, 300);
          setLogsData(res);
        }
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: kind === 'download' ? '读取下载日志失败' : '读取处理日志失败',
            detail: err instanceof Error ? err.message : String(err),
          });
        }
      } finally {
        if (!silent) setLoadingLogs(false);
      }
    },
    [session, sessionExists, pushToast]
  );

  useEffect(() => {
    if (!visible || !logsOpen || !logsTargetId || !session || !sessionExists) return;
    fetchLogs(logsTargetId, logsKind, false);
    const timer = window.setInterval(() => {
      fetchLogs(logsTargetId, logsKind, true);
    }, 3500);
    return () => window.clearInterval(timer);
  }, [visible, logsOpen, logsTargetId, logsKind, session, sessionExists, fetchLogs]);

  const handleDeploy = async (update = false) => {
    if (!session || !sessionExists) return;
    if (update && activeTaskCount > 0) {
      pushToast({
        type: 'error',
        title: '无法更新脚本/版本',
        detail: '当前设备有正在运行的任务，请等待全部任务结束后再更新',
      });
      return;
    }
    setDeploying(true);
    try {
      await api.jasnaDeploy(session, { update });
      pushToast({
        type: 'success',
        title: update ? '已启动后台更新 Jasna' : '已启动一键部署 Jasna LTX',
        detail: '正在远端持久化 tmux 会话中执行安装、驱动绑定与 NVENC 检测',
      });
      setLogsKind('task');
      setLogsTargetId('deploy');
      setLogsOpen(true);
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '启动部署失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeploying(false);
    }
  };

  const handleActivateNow = async () => {
    if (!session || !sessionExists) return;
    const code = inlineLicenseCode.trim();
    if (!code) {
      pushToast({ type: 'error', title: '请输入 Jasna 激活码' });
      return;
    }
    setActivating(true);
    try {
      await api.jasnaActivate(session, code);
      setInlineLicenseCode('');
      pushToast({
        type: 'success',
        title: 'Jasna 在线激活成功',
        detail: '激活状态已保存在目标设备，本地已自动清除激活码',
      });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '在线激活失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setActivating(false);
    }
  };

  const handleTestUpload = async () => {
    if (!session || !sessionExists) return;
    setTestingUpload(true);
    try {
      const res = await api.jasnaTestUpload(session);
      pushToast({
        type: res.ok ? 'success' : 'error',
        title: res.ok ? 'Google Drive 上传通道就绪' : 'Google Drive 未就绪',
        detail: res.message,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '测试上传失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setTestingUpload(false);
    }
  };

  const handleLocalVideoUpload = async (files: FileList | null) => {
    if (!files || !files.length || !session || !sessionExists) return;
    const file = files[0];
    setUploadingFile(true);
    setUploadPct(0);
    try {
      const res = await api.uploadFilesWithProgress(session, '/content/jasna-inputs', [file], (pct) => {
        setUploadPct(pct);
      });
      const uploadedPath = res.uploaded?.[0] || `/content/jasna-inputs/${file.name}`;
      setInputPath(uploadedPath);
      setInputSource('remote');
      pushToast({ type: 'success', title: '本地视频已上传到 VM', detail: uploadedPath });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '视频上传失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setUploadingFile(false);
    }
  };

  const addBatchPaths = (paths: string[]) => {
    setBatchPaths((prev) => {
      const next = [...prev];
      for (const raw of paths) {
        const p = raw.trim();
        if (p && !next.includes(p)) next.push(p);
      }
      return next.slice(0, 50);
    });
  };

  const handleAddManualBatchPath = () => {
    const raw = batchManualInput.trim();
    if (!raw) return;
    const lines = raw
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter((s) => s.startsWith('/'));
    if (lines.length === 0) {
      pushToast({ type: 'error', title: '请输入以 / 开头的远端视频路径' });
      return;
    }
    addBatchPaths(lines);
    setBatchManualInput('');
  };

  const moveBatchItem = (idx: number, delta: -1 | 1) => {
    setBatchPaths((prev) => {
      const next = [...prev];
      const target = idx + delta;
      if (target < 0 || target >= next.length) return prev;
      [next[idx], next[target]] = [next[target], next[idx]];
      return next;
    });
  };

  const handleSubmitTask = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!session || !sessionExists) return;
    if (uploadingFile) {
      pushToast({ type: 'error', title: '本地视频仍在上传，请等待上传完成' });
      return;
    }
    if (mode === 'run' && autoUpload && uploadSuffixErr) {
      pushToast({
        type: 'error',
        title: '上传后缀格式无效',
        detail: uploadSuffixErr,
      });
      return;
    }

    let payload: Parameters<typeof api.jasnaSubmitTask>[1];
    if (inputSource === 'batch') {
      const cleanList = batchPaths.map((p) => p.trim()).filter((p) => p.startsWith('/'));
      if (cleanList.length === 0) {
        pushToast({
          type: 'error',
          title: '多视频队列为空',
          detail: '请点击「多选 VM 视频」或从批量下载记录导入要处理的视频',
        });
        return;
      }
      payload = {
        mode,
        input_source: 'batch',
        input_paths: cleanList,
        output_dir: outputDir.trim() || undefined,
        output_format: outputFormat,
        model,
        codec,
        cq,
        ltx_fast: ltxFast,
        ltx_large_canvas: ltxLargeCanvas,
        ltx_overlap: ltxOverlap,
        ltx_vae_encoder: vaeEncoder,
        ltx_vae_decoder: vaeDecoder,
        upscale,
        upscale_height: upscaleHeight,
        encoder_settings: encoderSettings.trim() || undefined,
        auto_upload: mode === 'run' ? autoUpload : false,
        upload_mode: uploadMode,
        upload_suffix: normalizeUploadSuffix(uploadSuffix),
        drive_dest: driveDest.trim() || undefined,
      };
    } else if (inputSource === 'dir') {
      const cleanDir = inputDir.trim();
      if (!cleanDir || !cleanDir.startsWith('/')) {
        pushToast({
          type: 'error',
          title: '请选择或输入有效远端目录路径',
          detail: '目录路径必须以 / 开头，例如 /content/jasna-inputs',
        });
        return;
      }
      payload = {
        mode,
        input_source: 'dir',
        input_dir: cleanDir,
        output_dir: outputDir.trim() || undefined,
        output_format: outputFormat,
        model,
        codec,
        cq,
        ltx_fast: ltxFast,
        ltx_large_canvas: ltxLargeCanvas,
        ltx_overlap: ltxOverlap,
        ltx_vae_encoder: vaeEncoder,
        ltx_vae_decoder: vaeDecoder,
        upscale,
        upscale_height: upscaleHeight,
        encoder_settings: encoderSettings.trim() || undefined,
        auto_upload: mode === 'run' ? autoUpload : false,
        upload_mode: uploadMode,
        upload_suffix: normalizeUploadSuffix(uploadSuffix),
        drive_dest: driveDest.trim() || undefined,
      };
    } else {
      const cleanInputPath = inputPath.trim();
      if (!cleanInputPath || !cleanInputPath.startsWith('/')) {
        pushToast({
          type: 'error',
          title: '请先选择或上传设备上的视频',
          detail: '新建任务仅处理已在设备上的视频，可点击「批量下载」提前下载到设备',
        });
        return;
      }
      payload = {
        mode,
        input_source: 'remote',
        input_path: cleanInputPath,
        output_path: outputPath.trim() || undefined,
        output_format: outputFormat,
        model,
        codec,
        cq,
        ltx_fast: ltxFast,
        ltx_large_canvas: ltxLargeCanvas,
        ltx_overlap: ltxOverlap,
        ltx_vae_encoder: vaeEncoder,
        ltx_vae_decoder: vaeDecoder,
        upscale,
        upscale_height: upscaleHeight,
        encoder_settings: encoderSettings.trim() || undefined,
        auto_upload: mode === 'run' ? autoUpload : false,
        upload_mode: uploadMode,
        upload_suffix: normalizeUploadSuffix(uploadSuffix),
        drive_dest: driveDest.trim() || undefined,
      };
    }

    setSubmitting(true);
    try {
      const res = await api.jasnaSubmitTask(session, payload);
      const countText =
        res.task.total_items && res.task.total_items > 1
          ? `共 ${res.task.total_items} 部视频`
          : res.task.input_source === 'dir'
          ? `目录 ${res.task.input_dir}`
          : '';
      if (res.task.stage === 'waiting') {
        pushToast({
          type: 'info',
          title: `已加入等待队列 ${res.task.model_label}`,
          detail: `${countText ? countText + ' | ' : ''}当前不占用并发槽位，前序任务完成后自动顺位启动，也可手动点击「并行执行」`,
        });
      } else {
        pushToast({
          type: 'success',
          title: `已发布任务 ${res.task.model_label}`,
          detail: `${countText ? countText + ' | ' : ''}持久化会话 ${res.task.tmux_session} 已在后台运行`,
        });
      }
      setFocusedTaskId(res.task.id);
      setLogsTargetId(res.task.id);
      await persistFormConfig(false);
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '发布任务失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSubmitting(false);
    }
  };

  const handleConfirmPrompt = async (taskId: string, answer = 'y') => {
    if (!session) return;
    try {
      await api.jasnaConfirmTask(session, taskId, answer);
      pushToast({ type: 'success', title: `已向任务 ${taskId} 发送确认 "${answer}"` });
      await fetchOverview(true);
      if (logsOpen) await fetchLogs(taskId, 'task', true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '发送确认失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleCancelTask = (task: JasnaTaskStatus) => {
    setConfirmCancelTask(task);
  };

  const executeCancelTask = async (task: JasnaTaskStatus) => {
    if (!session) return;
    setCancellingTaskId(task.id);
    try {
      await api.jasnaCancelTask(session, task.id);
      setConfirmCancelTask(null);
      pushToast({
        type: 'info',
        title: task.stage === 'waiting' ? `已取消等待任务 ${task.id}` : `已停止任务 ${task.id}`,
        detail:
          task.stage === 'waiting'
            ? '已从等待队列移除，未占用并发槽位'
            : '工作目录与断点缓存已保留，可随时点击「断点续传」恢复',
      });
      await fetchOverview(true);
      if (logsOpen && logsKind === 'task' && logsTargetId === task.id) {
        await fetchLogs(task.id, 'task', true);
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '停止任务失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setCancellingTaskId('');
    }
  };

  const handleStartTask = async (task: JasnaTaskStatus) => {
    if (!session || !sessionExists) return;
    setStartingTaskId(task.id);
    try {
      const res = await api.jasnaStartTask(session, task.id);
      setFocusedTaskId(res.task.id);
      pushToast({
        type: 'success',
        title: `已并行启动任务 ${task.id}`,
        detail: `持久化会话 ${res.task.tmux_session} 已占用 1 个并发槽位开始运行`,
      });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '并行启动失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setStartingTaskId('');
    }
  };

  const handleRetryUpload = async (taskId: string) => {
    try {
      await api.jasnaRetryUpload(session, taskId);
      pushToast({ type: 'success', title: `已开始重试上传 ${taskId}` });
      setLogsKind('task');
      setLogsTargetId(taskId);
      setLogsOpen(true);
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '重试上传失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleResumeTask = async (task: JasnaTaskStatus) => {
    if (!session || !sessionExists) return;
    setResumingTaskId(task.id);
    try {
      const res = await api.jasnaResumeTask(session, task.id);
      setFocusedTaskId(res.task.id);
      if (res.task.stage === 'waiting') {
        pushToast({
          type: 'info',
          title: `断点续传已加入等待队列 ${task.id}（第 ${res.task.resume_count || 1} 次续传）`,
          detail: '前序任务完成后将自动复用 .jasna-resume 恢复，也可手动点击「并行执行」',
        });
      } else {
        pushToast({
          type: 'success',
          title: `已恢复任务 ${task.id}（第 ${res.task.resume_count || 1} 次续传）`,
          detail: '将自动复用已有工作目录与 .jasna-resume 断点进度',
        });
      }
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '断点续传失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setResumingTaskId('');
    }
  };

  const handleRetryFailedDownload = async (batch: DownloadBatchStatus) => {
    if (!session || !sessionExists) return;
    const failedItems = (batch.items || []).filter(
      (it) => it.stage === 'failed' || it.stage === 'cancelled'
    );
    if (failedItems.length === 0) return;
    try {
      const res = await api.submitDownload(session, {
        items: failedItems.map((it) => ({ url: it.url, file_name: it.file_name })),
        target_dir: batch.target_dir,
        concurrency: batch.concurrency || cfgMeta?.config.download_concurrency || 2,
        skip_existing: batch.skip_existing,
        skip_probe: batch.skip_probe,
      });
      setExpandedDownloads((prev) => ({ ...prev, [res.batch.id]: true }));
      pushToast({
        type: 'success',
        title: `已重新发起失败项下载 (${res.batch.total} 项)`,
        detail: `支持 .part 断点续传 -> ${res.batch.target_dir}`,
      });
      await Promise.all([fetchDownloads(true), fetchOverview(true)]);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '重试失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleCancelDownload = (batch: DownloadBatchStatus) => {
    if (!session) return;
    setConfirmCancelDownload(batch);
  };

  const executeCancelDownload = async (batch: DownloadBatchStatus) => {
    if (!session) return;
    setCancellingDownloadId(batch.id);
    try {
      await api.cancelDownload(session, batch.id);
      setConfirmCancelDownload(null);
      pushToast({
        type: 'info',
        title: `已停止下载批次 ${batch.id}`,
        detail: '已保留 .part 临时文件，后续可点击「重试失败项」继续下载',
      });
      await Promise.all([fetchDownloads(true), fetchOverview(true)]);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '停止下载失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setCancellingDownloadId('');
    }
  };

  const handleUseDownloadedVideo = (remotePath: string) => {
    setInputSource('remote');
    setInputPath(remotePath);
    pushToast({
      type: 'success',
      title: '已填入修复输入视频路径',
      detail: remotePath,
    });
    formSectionRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  };

  const handleImportDownloadsToQueue = (batch: DownloadBatchStatus) => {
    const succeededPaths = (batch.items || [])
      .filter((it) => it.stage === 'succeeded' && it.output_path)
      .map((it) => it.output_path);
    if (succeededPaths.length === 0) return;
    addBatchPaths(succeededPaths);
    setInputSource('batch');
    pushToast({
      type: 'success',
      title: `已导入 ${succeededPaths.length} 部视频到修复队列`,
      detail: `来源批次 ${batch.id}`,
    });
    formSectionRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  };

  const handleReleaseSharedSSH = async () => {
    if (!session) return;
    try {
      const res = await api.disconnectSSHPool(session);
      pushToast({
        type: 'success',
        title: res.disconnected ? `已释放 ${session} 共享 SSH 管道` : `${session} 当前无活跃 SSH 管道`,
        detail: '后续将自动降级或按需重建管道，远端全部运行中任务不受影响',
      });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '释放 SSH 管道失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const displayTask = useMemo(() => {
    if (!overview) return null;
    if (focusedTaskId) {
      const found = overview.tasks.find((t) => t.id === focusedTaskId);
      if (found) return found;
    }
    return overview.active_task || overview.tasks[0] || null;
  }, [overview, focusedTaskId]);

  const previewOutputName = useMemo(() => {
    if (inputSource === 'batch') {
      const dir = outputDir.trim() || '/content/jasna-jobs/<task>/outputs';
      return `${dir}/{original}-LTX.${outputFormat} (共 ${batchPaths.length} 部)`;
    }
    if (inputSource === 'dir') {
      const dir = outputDir.trim() || '/content/jasna-jobs/<task>/outputs';
      return `${dir}/{original}-LTX.${outputFormat}`;
    }
    const custom = outputPath.trim();
    if (custom) {
      return custom.replace(/\\/g, '/').split('/').pop() || custom;
    }
    const stem = deriveStemFromPath(inputPath);
    return mode === 'trial' ? `${stem}-LTX-trial.${outputFormat}` : `${stem}-LTX.${outputFormat}`;
  }, [inputSource, batchPaths.length, outputDir, outputPath, inputPath, mode, outputFormat]);

  const taskByTabId = useMemo(() => {
    const map = new Map<string, JasnaTaskStatus>();
    for (const t of overview?.tasks || []) {
      if (t.tab_id) map.set(t.tab_id, t);
    }
    return map;
  }, [overview?.tasks]);

  const downloadByTabId = useMemo(() => {
    const map = new Map<string, DownloadBatchStatus>();
    for (const b of downloadBatches) {
      if (b.tab_id) map.set(b.tab_id, b);
    }
    return map;
  }, [downloadBatches]);

  const getHistorySortRank = (kind: 'inference' | 'download', stage: string): number => {
    if (stage === 'succeeded') return 3;
    if (kind === 'inference') {
      if (ACTIVE_TASK_STAGES.has(stage)) return 0;
      if (stage === 'waiting') return 1;
      return 2;
    }
    if (['queued', 'downloading'].includes(stage)) return 0;
    return 2;
  };

  const unifiedHistory = useMemo(() => {
    const inferenceEntries = (overview?.tasks || []).map((t) => ({
      kind: 'inference' as const,
      id: t.id,
      sortRank: getHistorySortRank('inference', t.stage),
      sortTs: Date.parse(t.created_at || t.started_at || t.updated_at || '') || 0,
      task: t,
    }));
    const downloadEntries = downloadBatches.map((b) => ({
      kind: 'download' as const,
      id: b.id,
      sortRank: getHistorySortRank('download', b.stage),
      sortTs: Date.parse(b.created_at || b.started_at || b.updated_at || '') || 0,
      batch: b,
    }));
    return [...inferenceEntries, ...downloadEntries].sort((a, b) => {
      if (a.sortRank !== b.sortRank) return a.sortRank - b.sortRank;
      if (a.sortRank === 1 && a.kind === 'inference' && b.kind === 'inference') {
        const pa = a.task.queue_position || Number.MAX_SAFE_INTEGER;
        const pb = b.task.queue_position || Number.MAX_SAFE_INTEGER;
        if (pa !== pb) return pa - pb;
        const ta = a.task.queued_at || a.task.created_at || '';
        const tb = b.task.queued_at || b.task.created_at || '';
        if (ta !== tb) return ta.localeCompare(tb);
        return a.id.localeCompare(b.id);
      }
      if (b.sortTs !== a.sortTs) return b.sortTs - a.sortTs;
      return b.id.localeCompare(a.id);
    });
  }, [overview?.tasks, downloadBatches]);

  const filteredHistory = useMemo(() => {
    if (historyFilter === 'all') return unifiedHistory;
    return unifiedHistory.filter((item) => item.kind === historyFilter);
  }, [unifiedHistory, historyFilter]);

  const maxConcurrent = overview?.max_concurrent || cfgMeta?.config.max_concurrent || 3;
  const activeTaskCount =
    overview?.active_task_count ??
    (overview?.tasks.filter((t) => ACTIVE_TASK_STAGES.has(t.stage)).length || 0);
  const waitingTasks = useMemo(() => {
    const list = (overview?.tasks || []).filter((t) => !t.local_only && t.stage === 'waiting');
    return [...list].sort((a, b) => {
      const pa = a.queue_position || Number.MAX_SAFE_INTEGER;
      const pb = b.queue_position || Number.MAX_SAFE_INTEGER;
      if (pa !== pb) return pa - pb;
      const ta = a.queued_at || a.created_at || '';
      const tb = b.queued_at || b.created_at || '';
      if (ta !== tb) return ta.localeCompare(tb);
      return a.id.localeCompare(b.id);
    });
  }, [overview?.tasks]);
  const waitingTaskCount = overview?.waiting_task_count ?? waitingTasks.length;
  const concurrencyFull = activeTaskCount >= maxConcurrent;
  const hasRunningTasks = activeTaskCount > 0;

  const gpu = overview?.gpu;
  const memUsedGB = gpu ? gpu.mem_used_mb / 1024 : 0;
  const memTotalGB = gpu ? gpu.mem_total_mb / 1024 : 0;
  const memPct = memTotalGB > 0 ? Math.min(100, Math.round((memUsedGB / memTotalGB) * 100)) : 0;
  const utilPct = gpu ? Math.min(100, Math.round(gpu.util_percent)) : 0;

  const currentLogId =
    logsTargetId ||
    overview?.active_task?.id ||
    (overview?.deploy?.stage === 'deploying' ? 'deploy' : overview?.tasks?.[0]?.id || 'deploy');

  const logsTask = useMemo(() => {
    if (logsKind !== 'task') return null;
    const target = logsTargetId || currentLogId;
    if (!target || target === 'deploy') return null;
    return overview?.tasks.find((t) => t.id === target) || null;
  }, [logsKind, logsTargetId, currentLogId, overview?.tasks]);

  const openTaskTerminal = () => {
    if (!session || !sessionExists) return;
    if (overview?.active_task) {
      onOpenTerminal(session, overview.active_task.tab_id, `Jasna-${overview.active_task.id.slice(-4)}`);
      return;
    }
    if (overview?.deploy?.stage === 'deploying') {
      onOpenTerminal(session, overview.deploy.tab_id, 'Jasna部署');
      return;
    }
    if (overview?.tasks?.[0]) {
      onOpenTerminal(session, overview.tasks[0].tab_id, `Jasna-${overview.tasks[0].id.slice(-4)}`);
      return;
    }
    onOpenTerminal(session, 'term-1', '终端 1');
  };

  const openTaskLogs = (targetId?: string) => {
    const id = targetId || currentLogId;
    if (!id) return;
    setLogsKind('task');
    setLogsTargetId(id);
    setLogsOpen(true);
  };

  const openDownloadLogs = (batchId: string) => {
    if (!batchId) return;
    setLogsKind('download');
    setLogsTargetId(batchId);
    setLogsData(null);
    setLogsOpen(true);
  };

  const stageMeta = displayTask ? getTaskStageMeta(displayTask) : null;
  const taskPctText = displayTask
    ? displayTask.stage === 'succeeded'
      ? '100%'
      : formatPctValue(displayTask.progress)
    : '0%';

  return (
    <div className="space-y-4 sm:space-y-6 max-w-7xl mx-auto">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-base sm:text-lg font-bold flex items-center gap-2">
            <Film className="w-5 h-5 text-emerald-400" /> Jasna LTX 视频修复控制台
          </h2>
          <p className="text-xs text-slate-500">
            封装官方 jasna-colab 脚本（tmux 断线保活、GPU 实时遥测、进度解析与 Google Drive 自动上传）
          </p>
        </div>

        <div className="w-full sm:w-auto flex flex-wrap items-center gap-2">
          <select
            value={session}
            onChange={(e) => {
              const next = e.target.value;
              lastInitialRef.current = next;
              setSession(next);
              pushRoute('jasna', next || undefined, true);
            }}
            className="w-full sm:w-auto rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 text-xs"
          >
            {activeSessions.length === 0 ? (
              <option value="">无可用在线设备</option>
            ) : (
              activeSessions.map((s) => (
                <option key={s.name} value={s.name}>
                  {s.name} ({s.hardware})
                </option>
              ))
            )}
          </select>

          <label className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 cursor-pointer">
            <input
              type="checkbox"
              checked={autoPoll}
              onChange={(e) => setAutoPoll(e.target.checked)}
              className="accent-emerald-500"
            />
            <span>自动监听</span>
          </label>

          <button
            onClick={() => {
              fetchOverview(false, true);
              void fetchDownloads(false, true);
            }}
            disabled={!session || !sessionExists || loadingOverview}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loadingOverview ? 'animate-spin' : ''}`} />
            刷新状态
          </button>

          <button
            onClick={() => setCfgModalOpen(true)}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-medium bg-slate-800 hover:bg-slate-700 text-slate-100 cursor-pointer"
          >
            <Settings2 className="w-3.5 h-3.5 text-amber-400" />
            凭证与默认配置
          </button>

          {sessionExists && (
            <button
              type="button"
              onClick={() => setDownloadModalOpen(true)}
              className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-sky-500/40 bg-sky-500/10 text-sky-400 hover:bg-sky-500/20 cursor-pointer"
            >
              <Download className="w-3.5 h-3.5" />
              批量下载
              {activeDownloadCount > 0 && (
                <span className="px-1.5 py-0.2 rounded-full bg-sky-500 text-slate-950 text-[10px] font-bold">
                  {activeDownloadCount}
                </span>
              )}
            </button>
          )}

          {overview?.ssh_tunnel_active && (
            <button
              onClick={handleReleaseSharedSSH}
              title="释放共享 SSH 管道给 VS Code 使用，远端任务与状态监控不受影响"
              className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs border border-amber-500/40 bg-amber-500/10 text-amber-300 hover:bg-amber-500/20 cursor-pointer"
            >
              <Unplug className="w-3.5 h-3.5" />
              单管道 SSH ({overview.ssh_channels} 通道) 释放
            </button>
          )}
        </div>
      </div>

      {!session || !sessionExists ? (
        <div className="rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 p-12 text-center space-y-2">
          <AlertTriangle className="w-9 h-9 text-amber-400 mx-auto" />
          <div className="text-sm font-semibold">暂无可用的在线 Colab 设备</div>
          <p className="text-xs text-slate-500 max-w-md mx-auto">
            请先前往「设备管理」手动创建并启动一台 GPU 设备（推荐 G4 RTX PRO 6000 Blackwell），再返回此处进行 Jasna 部署与视频任务发布。
          </p>
        </div>
      ) : (
        <div className="grid grid-cols-1 xl:grid-cols-12 gap-4 sm:gap-6">
          {/* Left Column: Live GPU + Task Monitor + Environment Deployment */}
          <div className="xl:col-span-6 space-y-4 sm:space-y-5">
            <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-4 sm:space-y-5 shadow-sm">
              {/* Device Title & Status Pill */}
              <div className="flex items-start justify-between gap-3">
                <div>
                  <div className="flex items-center gap-2.5">
                    <h3 className="text-lg sm:text-xl font-bold tracking-tight">{session}</h3>
                    <span className="text-xs px-2.5 py-0.5 rounded-full font-semibold bg-emerald-500/15 text-emerald-500">
                      {overview?.active_task
                        ? '任务运行中'
                        : overview?.deploy?.stage === 'deploying'
                        ? '部署中'
                        : '运行中'}
                    </span>
                  </div>
                  <div className="text-xs text-slate-500 dark:text-slate-400 mt-1">
                    {gpu
                      ? `${gpu.name} (${Math.round(memTotalGB)}GB显存)`
                      : selectedSessInfo?.hardware || '正在探测 GPU...'}
                    {overview?.env ? ` / 本地剩余磁盘 ${overview.env.disk_free_gb.toFixed(1)} GB` : ''}
                  </div>
                </div>
                {gpu && (
                  <div className="text-right text-[11px] font-mono text-slate-400">
                    <div>{gpu.temp_c.toFixed(0)}°C / {gpu.power_w.toFixed(0)}W</div>
                    {gpu.driver_version && <div>Driver {gpu.driver_version}</div>}
                  </div>
                )}
              </div>

              {/* Dual Large Metrics: GPU Util & VRAM */}
              <div className="grid grid-cols-2 gap-2.5 sm:gap-4">
                <div className="rounded-xl bg-slate-50 dark:bg-slate-950/70 border border-slate-200 dark:border-slate-800 p-3 sm:p-4 space-y-2 sm:space-y-2.5">
                  <div className="text-xs text-slate-500">GPU 利用率</div>
                  <div className="text-2xl sm:text-3xl font-bold text-emerald-500 font-mono">
                    {gpu ? `${utilPct}%` : '--'}
                  </div>
                  <div className="h-2 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full rounded-full bg-emerald-500 transition-all duration-500"
                      style={{ width: `${utilPct}%` }}
                    />
                  </div>
                </div>

                <div className="rounded-xl bg-slate-50 dark:bg-slate-950/70 border border-slate-200 dark:border-slate-800 p-3 sm:p-4 space-y-2 sm:space-y-2.5">
                  <div className="text-xs text-slate-500 flex items-center justify-between gap-1">
                    <span>显存占用</span>
                    {gpu && <span className="font-mono text-[10px] sm:text-[11px]">{Math.round(memTotalGB)} GB</span>}
                  </div>
                  <div className="text-2xl sm:text-3xl font-bold font-mono">
                    {gpu ? `${memUsedGB.toFixed(1)} GB` : '--'}
                  </div>
                  <div className="h-2 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full rounded-full bg-indigo-500 transition-all duration-500"
                      style={{ width: `${memPct}%` }}
                    />
                  </div>
                </div>
              </div>

              {/* Deployment & Environment Readiness Bar */}
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3.5 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2 text-xs">
                    <span
                      className={`px-2 py-0.5 rounded-full font-medium ${
                        overview?.env.jasna_installed
                          ? 'bg-emerald-500/15 text-emerald-400'
                          : 'bg-amber-500/15 text-amber-400'
                      }`}
                    >
                      {overview?.env.jasna_installed
                        ? `Jasna 已部署 ${overview.env.jasna_version || ''}`
                        : 'Jasna 未部署'}
                    </span>
                    {overview?.env.activated && (
                      <span
                        title="已通过 --online 激活，凭证持久化于 config-online"
                        className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full font-medium bg-emerald-500/15 text-emerald-400"
                      >
                        <CheckCircle2 className="w-3 h-3" />
                        已激活
                      </span>
                    )}
                    <span
                      className={`px-2 py-0.5 rounded-full font-medium ${
                        overview?.env.rclone_configured || overview?.env.drive_mounted
                          ? 'bg-emerald-500/15 text-emerald-400'
                          : 'bg-slate-700/40 text-slate-400'
                      }`}
                    >
                      {overview?.env.rclone_configured
                        ? 'rclone Drive 就绪'
                        : overview?.env.drive_mounted
                        ? 'Drive 已挂载'
                        : 'Drive 待配置'}
                    </span>
                  </div>

                  <div className="flex items-center gap-1.5">
                    {overview?.deploy?.stage === 'deploying' ? (
                      <button
                        onClick={() => openTaskLogs('deploy')}
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs font-medium bg-amber-500/15 text-amber-400 cursor-pointer"
                      >
                        <Loader2 className="w-3 h-3 animate-spin" /> 部署中 ({overview.deploy.step || '安装中'})
                      </button>
                    ) : !overview?.env.jasna_installed ? (
                      <button
                        onClick={() => handleDeploy(false)}
                        disabled={deploying}
                        className="inline-flex items-center gap-1 px-3 py-1 rounded-lg text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer"
                      >
                        {deploying ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Rocket className="w-3.5 h-3.5" />}
                        一键部署 Jasna LTX
                      </button>
                    ) : (
                      <button
                        type="button"
                        onClick={() => setConfirmUpdateOpen(true)}
                        disabled={deploying || hasRunningTasks}
                        title={
                          hasRunningTasks
                            ? '当前设备有正在运行的任务，禁止更新脚本/版本'
                            : '重新同步管理脚本并检查更新 Jasna 版本'
                        }
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                      >
                        更新脚本/版本
                      </button>
                    )}
                  </div>
                </div>

                {overview?.deploy?.stage === 'deploying' && (
                  <div className="space-y-1.5 pt-1">
                    <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                      {(overview.deploy.progress || 0) <= 0 ? (
                        <div className="h-full w-1/3 rounded-full bg-amber-500 animate-pulse" />
                      ) : (
                        <div
                          className="h-full rounded-full bg-amber-500 transition-all duration-500"
                          style={{ width: `${Math.min(100, Math.round(overview.deploy.progress))}%` }}
                        />
                      )}
                    </div>
                    <div className="flex items-start justify-between gap-2 text-[11px] text-slate-500 font-mono">
                      <span className="break-words whitespace-normal leading-relaxed min-w-0 flex-1">
                        {overview.deploy.progress_text || overview.deploy.step || '正在部署环境与安装依赖...'}
                      </span>
                      <span className="text-amber-500 font-semibold shrink-0">
                        {(overview.deploy.progress || 0) > 0 ? `${Math.round(overview.deploy.progress)}%` : '部署中'}
                      </span>
                    </div>
                  </div>
                )}

                {overview?.deploy?.needs_confirm && (
                  <div className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-2.5 flex items-center justify-between gap-2 text-xs">
                    <span className="text-amber-300 truncate">{overview.deploy.confirm_prompt}</span>
                    <button
                      onClick={() => handleConfirmPrompt('deploy', 'y')}
                      className="px-2.5 py-1 rounded-lg bg-amber-500 text-slate-950 font-semibold shrink-0 cursor-pointer"
                    >
                      发送 y 确认
                    </button>
                  </div>
                )}
              </div>

              {/* Current Task Monitor Card (matches mockup middle section) */}
              <div className="pt-2 border-t border-slate-200 dark:border-slate-800 space-y-3">
                {displayTask ? (
                  <>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <div className="flex flex-wrap items-center gap-1.5 text-xs text-slate-500">
                          <span>当前任务</span>
                          <span className="font-mono text-[11px] text-slate-400">{displayTask.id}</span>
                          {(displayTask.input_source === 'batch' ||
                            displayTask.input_source === 'dir' ||
                            (displayTask.total_items ?? 0) > 1) && (
                            <span className="px-1.5 py-0.5 rounded-md bg-sky-500/15 text-sky-400 text-[10px] font-semibold border border-sky-500/30">
                              {displayTask.input_source === 'dir' ? '目录批处理' : '顺序队列'}{' '}
                              {displayTask.completed_items ?? 0}/{displayTask.total_items || displayTask.items?.length || 0}
                            </span>
                          )}
                          {(displayTask.resume_count ?? 0) > 0 && (
                            <span className="px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-400 text-[10px] font-semibold border border-amber-500/30">
                              已续传 {displayTask.resume_count} 次
                            </span>
                          )}
                          {displayTask.stage === 'waiting' && (
                            <span className="px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-400 text-[10px] font-semibold border border-amber-500/30">
                              等待队列 #{displayTask.queue_position || 1}
                            </span>
                          )}
                          {!displayTask.tmux_alive &&
                            (displayTask.stage === 'failed' || displayTask.stage === 'cancelled') &&
                            displayTask.has_resume_cache && (
                              <span className="px-1.5 py-0.5 rounded-md bg-emerald-500/15 text-emerald-400 text-[10px] font-medium border border-emerald-500/30">
                                含断点缓存
                              </span>
                            )}
                        </div>
                        <div className="text-base font-bold">{displayTask.model_label}</div>
                      </div>
                      <div className="flex items-center gap-2">
                        {stageMeta && (
                          <span className={`text-xs px-2.5 py-0.5 rounded-full border font-medium ${stageMeta.cls}`}>
                            {stageMeta.label}
                          </span>
                        )}
                        <span
                          className={`text-xl sm:text-2xl font-bold font-mono ${
                            displayTask.stage === 'failed'
                              ? 'text-rose-400'
                              : displayTask.stage === 'cancelled'
                              ? 'text-slate-400'
                              : displayTask.stage === 'waiting'
                              ? 'text-amber-400'
                              : displayTask.stage === 'scanning'
                              ? 'text-sky-400'
                              : displayTask.stage === 'encoding'
                              ? 'text-violet-400'
                              : displayTask.stage === 'upscaling'
                              ? 'text-fuchsia-400'
                              : displayTask.stage === 'exporting'
                              ? 'text-cyan-400'
                              : displayTask.stage === 'activating'
                              ? 'text-amber-400'
                              : displayTask.stage === 'uploading'
                              ? 'text-indigo-400'
                              : 'text-emerald-500'
                          }`}
                        >
                          {taskPctText}
                        </span>
                      </div>
                    </div>

                    <TaskStageProgress task={displayTask} showPercent={false} />

                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] font-mono text-slate-400">
                      <span className="inline-flex items-center gap-1">
                        <Clock className="w-3 h-3 text-slate-500" />
                        {displayTask.stage === 'waiting'
                          ? `入队: ${formatTaskTime(displayTask.queued_at || displayTask.created_at)}`
                          : `开始: ${formatTaskTime(displayTask.started_at || displayTask.created_at)}`}
                      </span>
                      <span>
                        结束:{' '}
                        {displayTask.finished_at
                          ? formatTaskTime(displayTask.finished_at)
                          : ['succeeded', 'failed', 'cancelled'].includes(displayTask.stage)
                          ? formatTaskTime(displayTask.updated_at)
                          : '--'}
                      </span>
                      <span className="text-emerald-400">
                        {displayTask.stage === 'waiting'
                          ? '耗时: 等待中'
                          : `${
                              ['succeeded', 'failed', 'cancelled'].includes(displayTask.stage) ? '总耗时' : '已耗时'
                            }: ${formatTaskDuration(displayTask.duration_sec)}`}
                      </span>
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-500">
                      <span className="font-mono break-all leading-relaxed min-w-0 flex-1">
                        {displayTask.remote_path
                          ? `GD: ${displayTask.remote_path}`
                          : displayTask.output_path || `会话 ${displayTask.tmux_session}`}
                      </span>
                      <div className="flex flex-wrap items-center gap-2">
                        {!displayTask.local_only && displayTask.stage === 'waiting' && (
                          <>
                            <button
                              type="button"
                              disabled={startingTaskId === displayTask.id || concurrencyFull}
                              onClick={() => void handleStartTask(displayTask)}
                              title={
                                concurrencyFull
                                  ? `当前并发已满 (${activeTaskCount}/${maxConcurrent})，单激活码最多支持 3 个在线并发`
                                  : '手动占用 1 个并发槽位立即并行执行该任务'
                              }
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer font-medium"
                            >
                              {startingTaskId === displayTask.id ? (
                                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                              ) : (
                                <Play className="w-3.5 h-3.5 fill-current" />
                              )}
                              {startingTaskId === displayTask.id ? '启动中...' : '并行执行'}
                            </button>
                            <button
                              type="button"
                              disabled={cancellingTaskId === displayTask.id}
                              onClick={() => handleCancelTask(displayTask)}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
                            >
                              <X className="w-3.5 h-3.5" /> 取消等待
                            </button>
                          </>
                        )}
                        {displayTask.tmux_alive && (
                          <button
                            type="button"
                            disabled={cancellingTaskId === displayTask.id}
                            onClick={() => handleCancelTask(displayTask)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
                          >
                            {cancellingTaskId === displayTask.id ? (
                              <Loader2 className="w-3 h-3 animate-spin" />
                            ) : (
                              <Square className="w-3 h-3 fill-current" />
                            )}
                            {cancellingTaskId === displayTask.id ? '停止中...' : '停止任务'}
                          </button>
                        )}
                        {!displayTask.local_only &&
                          !displayTask.tmux_alive &&
                          (displayTask.resumable ||
                            displayTask.stage === 'failed' ||
                            displayTask.stage === 'cancelled') && (
                            <button
                              type="button"
                              disabled={resumingTaskId === displayTask.id}
                              onClick={() => void handleResumeTask(displayTask)}
                              title={
                                hasRunningTasks
                                  ? '当前设备有运行中任务，续传将自动加入等待队列（或稍后点击并行执行）'
                                  : displayTask.has_resume_cache
                                  ? '复用已有 .jasna-resume 工作目录继续未完成部分'
                                  : '在原任务工作目录原地重启任务'
                              }
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/20 text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 cursor-pointer font-medium"
                            >
                              {resumingTaskId === displayTask.id ? (
                                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                              ) : (
                                <RotateCcw className="w-3.5 h-3.5" />
                              )}
                              断点续传
                            </button>
                          )}
                        {!displayTask.local_only && !displayTask.tmux_alive && displayTask.output_path && displayTask.mode === 'run' && (
                          <button
                            onClick={() => handleRetryUpload(displayTask.id)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-indigo-500/15 text-indigo-400 hover:bg-indigo-500/25 cursor-pointer"
                          >
                            <CloudUpload className="w-3.5 h-3.5" /> 重试上传
                          </button>
                        )}
                      </div>
                    </div>

                    {displayTask.items && displayTask.items.length > 0 && (
                      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 overflow-hidden">
                        <button
                          type="button"
                          onClick={() =>
                            setExpandedBatchTasks((prev) => ({
                              ...prev,
                              [displayTask.id]: !(prev[displayTask.id] ?? true),
                            }))
                          }
                          className="w-full px-3 py-2 flex items-center justify-between text-[11px] font-medium text-slate-400 hover:bg-slate-100/60 dark:hover:bg-slate-800/40 cursor-pointer"
                        >
                          <span>
                            多部处理明细（已完成 {displayTask.completed_items ?? 0}/{displayTask.total_items || displayTask.items.length}
                            {(displayTask.failed_items ?? 0) > 0 ? `，失败 ${displayTask.failed_items}` : ''}）
                          </span>
                          {(expandedBatchTasks[displayTask.id] ?? true) ? (
                            <ChevronUp className="w-3.5 h-3.5" />
                          ) : (
                            <ChevronDown className="w-3.5 h-3.5" />
                          )}
                        </button>
                        {(expandedBatchTasks[displayTask.id] ?? true) && (
                          <div className="max-h-48 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/80 border-t border-slate-200 dark:border-slate-800 px-3">
                            {displayTask.items.map((it) => {
                              const itemLabel = getTaskItemStageBadge(it.stage, displayTask.model);
                              const baseName = it.input_path.split('/').pop() || it.input_path;
                              return (
                                <div key={`${displayTask.id}-it-${it.index}`} className="py-1.5 space-y-0.5 text-[11px]">
                                  <div className="flex items-center justify-between gap-2">
                                    <div className="flex items-center gap-1.5 min-w-0 flex-1">
                                      <span className="font-mono text-slate-400">#{it.index + 1}</span>
                                      <span className="font-mono truncate" title={it.input_path}>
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
                                      className={`font-mono text-[10px] truncate ${
                                        it.stage === 'failed' ? 'text-rose-400' : 'text-slate-500'
                                      }`}
                                      title={it.error || it.remote_path || it.detail}
                                    >
                                      {it.error || (it.remote_path ? `GD: ${it.remote_path}` : it.detail)}
                                    </div>
                                  )}
                                </div>
                              );
                            })}
                          </div>
                        )}
                      </div>
                    )}

                    {displayTask.needs_confirm && (
                      <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 flex items-center justify-between gap-2 text-xs">
                        <span className="text-amber-300">
                          检测到等待交互确认：{displayTask.confirm_prompt}
                        </span>
                        <button
                          onClick={() => handleConfirmPrompt(displayTask.id, 'y')}
                          className="px-3 py-1 rounded-lg bg-amber-500 text-slate-950 font-semibold shrink-0 cursor-pointer"
                        >
                          发送 y 确认下载
                        </button>
                      </div>
                    )}

                    {displayTask.error && displayTask.stage === 'failed' && (
                      <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-2.5 text-xs text-rose-300 break-words">
                        {displayTask.error}
                      </div>
                    )}
                    {displayTask.stage === 'cancelled' && !displayTask.local_only && (
                      <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-2.5 text-xs text-amber-300 break-words">
                        任务已手动停止，工作目录与断点缓存已保留，点击上方「断点续传」即可原地恢复。
                      </div>
                    )}
                  </>
                ) : (
                  <div className="py-4 text-center text-xs text-slate-500">
                    当前设备尚无 Jasna 视频任务，请在右侧发布第一个视频修复任务。
                  </div>
                )}
              </div>

              {waitingTasks.length > 0 && (
                <div className="pt-2 border-t border-slate-200 dark:border-slate-800 space-y-2">
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <span className="font-semibold text-amber-400 flex items-center gap-1.5">
                      <ListOrdered className="w-3.5 h-3.5" />
                      等待队列 ({waitingTasks.length})
                    </span>
                    <span className="text-[11px] text-slate-500">
                      默认不占并发名额，前序结束后自动顺位
                    </span>
                  </div>
                  <div className="space-y-1.5 max-h-48 overflow-y-auto">
                    {waitingTasks.map((wt, idx) => {
                      const targetLabel =
                        wt.input_source === 'batch'
                          ? `多视频队列 (${wt.total_items || wt.items?.length || 0} 部)`
                          : wt.input_source === 'dir'
                          ? wt.input_dir || wt.output_dir || '-'
                          : wt.input_path?.split('/').pop() || wt.output_path?.split('/').pop() || wt.id;
                      return (
                        <div
                          key={`wait-${wt.id}`}
                          className="rounded-xl border border-amber-500/25 bg-amber-500/5 px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs"
                        >
                          <div className="min-w-0 flex-1 space-y-0.5">
                            <div className="flex items-center gap-1.5">
                              <span className="px-1.5 py-0.2 rounded bg-amber-500/20 text-amber-400 font-mono text-[10px] font-semibold">
                                #{wt.queue_position || idx + 1}
                              </span>
                              <button
                                type="button"
                                onClick={() => setFocusedTaskId(wt.id)}
                                className="font-mono text-[11px] font-semibold hover:text-amber-400 cursor-pointer"
                              >
                                {wt.id}
                              </button>
                              <span className="text-[11px] font-medium truncate">{wt.model_label}</span>
                            </div>
                            <div className="text-[11px] font-mono text-slate-400 truncate" title={targetLabel}>
                              {targetLabel}
                            </div>
                          </div>
                          <div className="flex items-center gap-1.5 shrink-0">
                            <button
                              type="button"
                              disabled={startingTaskId === wt.id || concurrencyFull}
                              onClick={() => void handleStartTask(wt)}
                              title={
                                concurrencyFull
                                  ? `已达最高并发上限 (${activeTaskCount}/${maxConcurrent})，单激活码最多支持 3 个在线并发`
                                  : '立即手动并行启动该任务'
                              }
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer text-[11px] font-semibold"
                            >
                              {startingTaskId === wt.id ? (
                                <Loader2 className="w-3 h-3 animate-spin" />
                              ) : (
                                <Play className="w-3 h-3 fill-current" />
                              )}
                              并行执行
                            </button>
                            <button
                              type="button"
                              disabled={cancellingTaskId === wt.id}
                              onClick={() => handleCancelTask(wt)}
                              className="px-2 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer text-[11px]"
                            >
                              取消
                            </button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}

              {/* Bottom Dual Quick Actions (matches mockup bottom buttons) */}
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 sm:gap-3 pt-2 border-t border-slate-200 dark:border-slate-800">
                <button
                  onClick={openTaskTerminal}
                  className="flex items-center justify-center gap-2 py-2.5 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-semibold cursor-pointer"
                >
                  <TerminalSquare className="w-4 h-4 text-emerald-400" />
                  远程终端 (断线保活)
                </button>
                <button
                  onClick={() => openTaskLogs()}
                  className="flex items-center justify-center gap-2 py-2.5 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-semibold cursor-pointer"
                >
                  <FileText className="w-4 h-4 text-sky-400" />
                  处理日志
                </button>
              </div>
            </div>
          </div>

          {/* Right Column: Publish Video Task Form (matches mockup bottom form) */}
          <form
            ref={formSectionRef}
            onSubmit={handleSubmitTask}
            className="xl:col-span-6 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-4 shadow-sm"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <h3 className="text-base font-bold">新建视频任务</h3>
                <span
                  title="单激活码最多支持 3 个在线并发槽位；已有任务运行时新任务默认进入等待队列"
                  className={`text-[11px] px-2 py-0.5 rounded-full font-mono font-semibold border ${
                    concurrencyFull
                      ? 'border-amber-500/40 bg-amber-500/15 text-amber-400'
                      : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'
                  }`}
                >
                  并发 {activeTaskCount}/{maxConcurrent}
                </span>
                {waitingTaskCount > 0 && (
                  <span
                    title="等待中任务不占用激活码并发名额，前序任务结束后自动顺位，或手动点击并行执行"
                    className="text-[11px] px-2 py-0.5 rounded-full font-mono font-semibold border border-amber-500/30 bg-amber-500/10 text-amber-400"
                  >
                    等待 {waitingTaskCount}
                  </span>
                )}
                <button
                  type="button"
                  onClick={() => void persistFormConfig(true)}
                  disabled={savingFormCfg || !cfgMeta}
                  title="保存当前任务参数作为默认配置（不保存视频下载 URL、VM 本地路径与自定义输出路径）"
                  className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-400 hover:text-slate-200 disabled:opacity-40 cursor-pointer"
                >
                  {savingFormCfg ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : formJustSaved ? (
                    <CheckCircle2 className="w-3 h-3 text-emerald-400" />
                  ) : (
                    <Save className="w-3 h-3 text-sky-400" />
                  )}
                  <span>{savingFormCfg ? '保存中...' : formJustSaved ? '已保存' : '保存参数'}</span>
                </button>
              </div>
              <div className="flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-950 p-1 text-xs">
                <button
                  type="button"
                  onClick={() => setMode('run')}
                  className={`px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                    mode === 'run' ? 'bg-emerald-500 text-slate-950' : 'text-slate-500'
                  }`}
                >
                  正式修复
                </button>
                <button
                  type="button"
                  onClick={() => setMode('trial')}
                  className={`px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                    mode === 'trial' ? 'bg-amber-500 text-slate-950' : 'text-slate-500'
                  }`}
                >
                  试用测速 (trial)
                </button>
              </div>
            </div>

            {/* Video Source Selector (Single, Sequential Batch, Directory Batch, or Multi-File Upload) */}
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                <div className="flex flex-wrap items-center gap-1.5">
                  {(
                    [
                      { key: 'remote', label: '单视频' },
                      { key: 'batch', label: `多视频队列${batchPaths.length > 0 ? ` (${batchPaths.length})` : ''}` },
                      { key: 'dir', label: '目录批处理' },
                      { key: 'upload', label: '上传本地视频' },
                    ] as const
                  ).map((tab) => (
                    <button
                      key={tab.key}
                      type="button"
                      onClick={() => setInputSource(tab.key)}
                      className={`px-2.5 py-1 rounded-lg border cursor-pointer ${
                        inputSource === tab.key
                          ? 'border-amber-500/50 bg-amber-500/15 text-amber-400 font-medium'
                          : 'border-slate-300 dark:border-slate-700 text-slate-500 hover:text-slate-300'
                      }`}
                    >
                      {tab.label}
                    </button>
                  ))}
                </div>
                <button
                  type="button"
                  onClick={() => setDownloadModalOpen(true)}
                  className="inline-flex items-center gap-1 text-[11px] text-sky-400 hover:underline cursor-pointer"
                >
                  <Download className="w-3 h-3" /> 需要下载链接？使用独立批量下载
                </button>
              </div>

              {inputSource === 'remote' && (
                <div className="space-y-1.5">
                  <div className="flex items-center gap-2">
                    <input
                      value={inputPath}
                      onChange={(e) => setInputPath(e.target.value)}
                      placeholder="/content/input.mp4"
                      required
                      className="flex-1 min-w-0 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3.5 py-2.5 text-xs font-mono"
                    />
                    <button
                      type="button"
                      onClick={() => {
                        setVideoPickerTarget('single-file');
                        setVideoPickerOpen(true);
                      }}
                      disabled={!sessionExists}
                      className="inline-flex items-center gap-1.5 px-3 py-2.5 rounded-xl border border-amber-500/40 bg-amber-500/15 hover:bg-amber-500/25 disabled:opacity-40 text-amber-400 text-xs font-medium shrink-0 cursor-pointer"
                    >
                      <FolderOpen className="w-3.5 h-3.5" />
                      <span>选择视频</span>
                    </button>
                  </div>
                  <p className="text-[11px] text-slate-500">
                    点击「选择视频」浏览 Colab VM 目录并选取视频文件，也可直接手动编辑路径
                  </p>
                </div>
              )}

              {inputSource === 'batch' && (
                <div className="space-y-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-[11px] text-slate-400">
                      按顺序在单个任务槽位依次修复 VM 视频并逐部上传（支持断点续传，单部失败不中断整批）
                    </span>
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => {
                          setVideoPickerTarget('batch-multi');
                          setVideoPickerOpen(true);
                        }}
                        disabled={!sessionExists}
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-amber-500/40 bg-amber-500/15 hover:bg-amber-500/25 disabled:opacity-40 text-amber-400 text-xs font-medium cursor-pointer"
                      >
                        <ListOrdered className="w-3.5 h-3.5" />
                        <span>多选 VM 视频</span>
                      </button>
                      {batchPaths.length > 0 && (
                        <button
                          type="button"
                          onClick={() => setBatchPaths([])}
                          className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-rose-500/30 text-rose-400 hover:bg-rose-500/15 text-[11px] cursor-pointer"
                        >
                          <Trash2 className="w-3 h-3" /> 清空
                        </button>
                      )}
                    </div>
                  </div>

                  {batchPaths.length > 0 ? (
                    <div className="max-h-40 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/80 rounded-lg border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 px-2.5">
                      {batchPaths.map((p, idx) => (
                        <div key={`${p}-${idx}`} className="py-1.5 flex items-center justify-between gap-2 text-[11px]">
                          <div className="flex items-center gap-2 min-w-0 flex-1">
                            <span className="font-mono text-slate-400 shrink-0">#{idx + 1}</span>
                            <span className="font-mono truncate" title={p}>
                              {p}
                            </span>
                          </div>
                          <div className="flex items-center gap-1 shrink-0">
                            <button
                              type="button"
                              disabled={idx === 0}
                              onClick={() => moveBatchItem(idx, -1)}
                              className="p-1 rounded hover:bg-slate-200 dark:hover:bg-slate-800 disabled:opacity-30 cursor-pointer"
                              title="上移"
                            >
                              <ArrowUp className="w-3 h-3" />
                            </button>
                            <button
                              type="button"
                              disabled={idx === batchPaths.length - 1}
                              onClick={() => moveBatchItem(idx, 1)}
                              className="p-1 rounded hover:bg-slate-200 dark:hover:bg-slate-800 disabled:opacity-30 cursor-pointer"
                              title="下移"
                            >
                              <ArrowDown className="w-3 h-3" />
                            </button>
                            <button
                              type="button"
                              onClick={() => setBatchPaths((prev) => prev.filter((_, i) => i !== idx))}
                              className="p-1 rounded text-rose-400 hover:bg-rose-500/15 cursor-pointer"
                              title="移除"
                            >
                              <X className="w-3 h-3" />
                            </button>
                          </div>
                        </div>
                      ))}
                    </div>
                  ) : (
                    <div className="py-3.5 px-3 text-center text-[11px] text-slate-500 border border-slate-200 dark:border-slate-800 bg-white/60 dark:bg-slate-900/40 rounded-lg">
                      暂无队列视频（仅支持已在 VM 上的视频），请点击「多选 VM 视频」、「选择视频」追加，或在下方批量下载记录点击「整批加入修复队列」
                    </div>
                  )}

                  <div className="flex flex-wrap sm:flex-nowrap items-center gap-2">
                    <input
                      value={batchManualInput}
                      onChange={(e) => setBatchManualInput(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          handleAddManualBatchPath();
                        }
                      }}
                      placeholder="手动追加 VM 路径（如 /content/jasna-inputs/a.mp4）"
                      className="flex-1 min-w-[180px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs font-mono"
                    />
                    <button
                      type="button"
                      onClick={() => {
                        setVideoPickerTarget('batch-append');
                        setVideoPickerOpen(true);
                      }}
                      disabled={!sessionExists}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-amber-500/40 bg-amber-500/15 hover:bg-amber-500/25 disabled:opacity-40 text-amber-400 text-xs font-medium shrink-0 cursor-pointer"
                    >
                      <FolderOpen className="w-3.5 h-3.5" /> 选择视频
                    </button>
                    <button
                      type="button"
                      onClick={handleAddManualBatchPath}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs shrink-0 cursor-pointer"
                    >
                      <Plus className="w-3.5 h-3.5" /> 追加
                    </button>
                  </div>

                  <div className="flex items-center gap-2 pt-1">
                    <input
                      value={outputDir}
                      onChange={(e) => setOutputDir(e.target.value)}
                      placeholder="输出目录 (留空自动生成)"
                      className="flex-1 min-w-0 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-[11px] font-mono"
                    />
                    <button
                      type="button"
                      onClick={() => {
                        setVideoPickerTarget('output-dir');
                        setVideoPickerOpen(true);
                      }}
                      disabled={!sessionExists}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 text-[11px] shrink-0 cursor-pointer"
                    >
                      <FolderOpen className="w-3 h-3" /> 选择目录
                    </button>
                  </div>
                </div>
              )}

              {inputSource === 'dir' && (
                <div className="space-y-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3">
                  <div className="flex items-center gap-2">
                    <input
                      value={inputDir}
                      onChange={(e) => setInputDir(e.target.value)}
                      placeholder="/content/jasna-inputs"
                      required
                      className="flex-1 min-w-0 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3.5 py-2 text-xs font-mono"
                    />
                    <button
                      type="button"
                      onClick={() => {
                        setVideoPickerTarget('input-dir');
                        setVideoPickerOpen(true);
                      }}
                      disabled={!sessionExists}
                      className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-amber-500/40 bg-amber-500/15 hover:bg-amber-500/25 disabled:opacity-40 text-amber-400 text-xs font-medium shrink-0 cursor-pointer"
                    >
                      <FolderOpen className="w-3.5 h-3.5" />
                      <span>选择目录</span>
                    </button>
                  </div>
                  <div className="flex items-center gap-2">
                    <input
                      value={outputDir}
                      onChange={(e) => setOutputDir(e.target.value)}
                      placeholder="输出目录 (留空自动生成)"
                      className="flex-1 min-w-0 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3.5 py-2 text-xs font-mono"
                    />
                    <button
                      type="button"
                      onClick={() => {
                        setVideoPickerTarget('output-dir');
                        setVideoPickerOpen(true);
                      }}
                      disabled={!sessionExists}
                      className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 text-xs shrink-0 cursor-pointer"
                    >
                      <FolderOpen className="w-3.5 h-3.5" />
                      <span>选择目录</span>
                    </button>
                  </div>
                  <p className="text-[11px] text-slate-500">
                    调用官方 Jasna CLI 原生目录批处理（仅加载一次 LTX 模型连续推理，每部完成即自动上传并支持目录断点续传）
                  </p>
                </div>
              )}

              {inputSource === 'upload' && (
                <label className="flex items-center justify-center gap-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-amber-500/5 p-4 text-xs cursor-pointer hover:bg-amber-500/10">
                  {uploadingFile ? (
                    <>
                      <Loader2 className="w-4 h-4 animate-spin text-amber-400" />
                      <span>正在上传至 /content/jasna-inputs... {uploadPct}%</span>
                    </>
                  ) : (
                    <>
                      <Upload className="w-4 h-4 text-amber-400" />
                      <span>点击选择本地单个视频文件上传到 VM (/content/jasna-inputs)</span>
                    </>
                  )}
                  <input
                    type="file"
                    accept="video/*,.mkv,.mp4,.mov"
                    className="hidden"
                    onChange={(e) => handleLocalVideoUpload(e.target.files)}
                  />
                </label>
              )}
            </div>

            {/* Key Rows matching mockup: Model / Online Activation / Google Drive Upload */}
            <div className="divide-y divide-slate-200 dark:divide-slate-800 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/50 dark:bg-slate-950/40 px-3 sm:px-4">
              <div className="py-3 flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 sm:gap-3">
                <div className="min-w-0 flex-1">
                  <div className="text-xs font-medium text-slate-500">处理模型</div>
                  <div className="text-[11px] text-slate-400 mt-0.5 break-words leading-relaxed">
                    {JASNA_MODELS.find((m) => m.value === model)?.desc || '官方推理模型'}
                  </div>
                </div>
                <select
                  value={model}
                  onChange={(e) => setModel(e.target.value)}
                  className="w-full sm:w-auto rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 text-xs font-semibold shrink-0"
                >
                  {JASNA_MODELS.map((m) => (
                    <option key={m.value} value={m.value} disabled={mode === 'trial' && !m.value.startsWith('ltx')}>
                      {m.label}
                    </option>
                  ))}
                </select>
              </div>

              <div className="py-3 flex flex-wrap items-center justify-between gap-2 sm:gap-3">
                <div className="min-w-0 flex-1">
                  <div className="text-xs font-medium text-slate-500">输出格式 (后缀)</div>
                  <div className="text-[11px] font-mono text-slate-400 mt-0.5 break-all leading-relaxed" title={previewOutputName}>
                    预计输出: {previewOutputName}
                  </div>
                </div>
                <div className="flex items-center gap-1 rounded-lg bg-slate-200/70 dark:bg-slate-900 p-0.5 text-xs shrink-0">
                  {(['mp4', 'mkv'] as const).map((fmtOpt) => (
                    <button
                      key={fmtOpt}
                      type="button"
                      onClick={() => setOutputFormat(fmtOpt)}
                      className={`px-2.5 py-1 rounded-md font-mono font-semibold cursor-pointer transition-colors ${
                        outputFormat === fmtOpt
                          ? 'bg-emerald-500 text-slate-950'
                          : 'text-slate-500 hover:text-slate-300'
                      }`}
                    >
                      .{fmtOpt}
                    </button>
                  ))}
                </div>
              </div>

              {!overview?.env.activated && (
                <div className="py-2.5 flex flex-col sm:flex-row sm:items-center justify-between gap-2">
                  <span className="text-xs font-medium text-slate-500 shrink-0">在线激活</span>
                  <div className="flex items-center gap-1.5 w-full sm:w-auto sm:flex-1 sm:justify-end min-w-0">
                    <input
                      type="password"
                      value={inlineLicenseCode}
                      onChange={(e) => setInlineLicenseCode(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          void handleActivateNow();
                        }
                      }}
                      placeholder="输入激活码 (--online，激活后自动清除)"
                      className="flex-1 min-w-0 sm:max-w-[230px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs font-mono"
                    />
                    <button
                      type="button"
                      onClick={() => void handleActivateNow()}
                      disabled={
                        activating ||
                        !overview?.env.jasna_installed ||
                        !inlineLicenseCode.trim()
                      }
                      title="使用官方 --online 参数完成在线激活（不占用离线设备名额）"
                      className="text-xs font-semibold px-2.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-slate-950 disabled:opacity-40 shrink-0 cursor-pointer"
                    >
                      {activating ? '激活中...' : '在线激活'}
                    </button>
                  </div>
                </div>
              )}

              <div className="py-3 flex flex-wrap items-center justify-between gap-2 sm:gap-3">
                <div>
                  <div className="text-xs font-medium text-slate-500">自动上传 Google Drive</div>
                  {autoUpload && mode === 'run' && (
                    <div className="space-y-0.5 mt-0.5">
                      <div className="text-[11px] font-mono text-slate-400">
                        {uploadMode === 'drive_mount' ? '挂载盘目录: ' : 'rclone: '}
                        {driveDest}
                      </div>
                      {uploadSuffixErr ? (
                        <div className="text-[11px] text-rose-400">{uploadSuffixErr}</div>
                      ) : effectiveUploadSuffix ? (
                        <div className="text-[11px] text-amber-500/90">
                          上传前自动将文件后缀重命名为 <span className="font-mono">{effectiveUploadSuffix}</span>
                        </div>
                      ) : (
                        <div className="text-[11px] text-slate-400">
                          上传前保留原始文件后缀 (<span className="font-mono">.{outputFormat}</span>)
                        </div>
                      )}
                    </div>
                  )}
                </div>
                <div className="flex items-center gap-2">
                  {mode === 'trial' ? (
                    <span className="text-xs text-slate-500">trial 模式不上传</span>
                  ) : (
                    <>
                      <button
                        type="button"
                        onClick={handleTestUpload}
                        disabled={testingUpload}
                        className="text-[11px] px-2 py-0.5 rounded border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                      >
                        {testingUpload ? '测试中...' : '测试连通'}
                      </button>
                      <button
                        type="button"
                        onClick={() => setAutoUpload((v) => !v)}
                        className={`text-xs font-semibold px-2.5 py-1 rounded-lg cursor-pointer ${
                          autoUpload
                            ? 'bg-emerald-500/15 text-emerald-500'
                            : 'bg-slate-700/30 text-slate-400'
                        }`}
                      >
                        {autoUpload ? '已启用' : '未启用'}
                      </button>
                    </>
                  )}
                </div>
              </div>
            </div>

            {autoUpload && mode === 'run' && (
              <div className="space-y-2">
                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                  <select
                    value={uploadMode}
                    onChange={(e) => {
                      const nextMode = e.target.value as 'rclone' | 'drive_mount';
                      setUploadMode(nextMode);
                      setDriveDest(
                        nextMode === 'drive_mount'
                          ? cfgMeta?.config.drive_mount_dir || '/content/drive/MyDrive/Jasna/output'
                          : cfgMeta?.config.drive_dest || 'gdrive:Jasna/output'
                      );
                    }}
                    className="rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs"
                  >
                    <option value="rclone">rclone 无头上传 (推荐)</option>
                    <option value="drive_mount">/content/drive 挂载拷贝</option>
                  </select>
                  <input
                    value={driveDest}
                    onChange={(e) => setDriveDest(e.target.value)}
                    placeholder={uploadMode === 'drive_mount' ? '/content/drive/MyDrive/Jasna/output' : 'gdrive:Jasna/output'}
                    className="sm:col-span-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                  />
                </div>
                <div className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-2">
                  <span className="text-xs font-medium text-slate-500 shrink-0">上传前修改后缀</span>
                  <input
                    value={uploadSuffix}
                    onChange={(e) => setUploadSuffix(e.target.value)}
                    placeholder="留空不修改，如 .bin / .dat"
                    spellCheck={false}
                    className={`flex-1 min-w-[140px] rounded-lg border bg-white dark:bg-slate-900 px-2.5 py-1 text-xs font-mono ${
                      uploadSuffixErr
                        ? 'border-rose-500/70 focus:outline-none focus:ring-1 focus:ring-rose-500'
                        : 'border-slate-300 dark:border-slate-700'
                    }`}
                  />
                  <div className="flex items-center gap-1 rounded-lg bg-slate-200/70 dark:bg-slate-900 p-0.5 text-[11px] shrink-0">
                    {UPLOAD_SUFFIX_PRESETS.map((preset) => {
                      const active =
                        preset.value === ''
                          ? uploadSuffix.trim() === ''
                          : normalizeUploadSuffix(uploadSuffix) === preset.value;
                      return (
                        <button
                          key={preset.label}
                          type="button"
                          onClick={() => setUploadSuffix(preset.value)}
                          className={`px-2 py-0.5 rounded-md font-mono font-semibold cursor-pointer transition-colors ${
                            active
                              ? 'bg-emerald-500 text-slate-950'
                              : 'text-slate-500 hover:text-slate-300'
                          }`}
                        >
                          {preset.label}
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
            )}

            {/* Collapsible Advanced Options */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 overflow-hidden">
              <button
                type="button"
                onClick={() => setAdvancedOpen((v) => !v)}
                className="w-full px-3.5 py-2 flex items-center justify-between text-xs font-medium text-slate-400 hover:bg-slate-50 dark:hover:bg-slate-800/40 cursor-pointer"
              >
                <span>高级编码 / LTX / 超分参数</span>
                {advancedOpen ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
              </button>
              {advancedOpen && (
                <div className="p-3 sm:p-3.5 border-t border-slate-200 dark:border-slate-800 grid grid-cols-1 sm:grid-cols-3 gap-3 text-xs">
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">视频编码</label>
                    <select
                      value={codec}
                      onChange={(e) => setCodec(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5"
                    >
                      <option value="hevc">hevc</option>
                      <option value="h264">h264</option>
                      <option value="av1">av1</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">CQ 质量 (越低越好)</label>
                    <input
                      type="number"
                      min={1}
                      max={codec === 'av1' ? 63 : 51}
                      value={cq}
                      onChange={(e) => setCq(Number(e.target.value) || 20)}
                      className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5"
                    />
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">Overlap 帧</label>
                    <select
                      value={ltxOverlap}
                      onChange={(e) => setLtxOverlap(Number(e.target.value))}
                      className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5"
                    >
                      {[17, 25, 33, 41, 49].map((v) => (
                        <option key={v} value={v}>
                          {v}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">VAE Encoder / Decoder</label>
                    <div className="flex gap-1">
                      <select
                        value={vaeEncoder}
                        onChange={(e) => setVaeEncoder(e.target.value)}
                        className="w-1/2 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-1.5 py-1.5"
                      >
                        <option value="auto">auto</option>
                        <option value="full">full</option>
                        <option value="half">half</option>
                        <option value="max">max</option>
                      </select>
                      <select
                        value={vaeDecoder}
                        onChange={(e) => setVaeDecoder(e.target.value)}
                        className="w-1/2 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-1.5 py-1.5"
                      >
                        <option value="auto">auto</option>
                        <option value="full">full</option>
                        <option value="half">half</option>
                        <option value="max">max</option>
                      </select>
                    </div>
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">超分算法</label>
                    <select
                      value={upscale}
                      onChange={(e) => setUpscale(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5"
                    >
                      <option value="none">none</option>
                      <option value="span">span</option>
                      <option value="realplksr">realplksr</option>
                      <option value="rtx-super-res">rtx-super-res</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">超分高度</label>
                    <select
                      value={upscaleHeight}
                      onChange={(e) => setUpscaleHeight(Number(e.target.value))}
                      className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5"
                    >
                      <option value={1080}>1080</option>
                      <option value={1440}>1440</option>
                      <option value={2160}>2160</option>
                    </select>
                  </div>
                  <div className="col-span-1 sm:col-span-3 flex flex-wrap gap-4 items-center">
                    <label className="inline-flex items-center gap-1.5 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={ltxFast}
                        onChange={(e) => setLtxFast(e.target.checked)}
                        className="accent-amber-500"
                      />
                      <span>--fast (PRO 6000 建议默认关闭)</span>
                    </label>
                    <label className="inline-flex items-center gap-1.5 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={ltxLargeCanvas}
                        onChange={(e) => setLtxLargeCanvas(e.target.checked)}
                        className="accent-amber-500"
                      />
                      <span>--large-canvas</span>
                    </label>
                  </div>
                  <div className="col-span-1 sm:col-span-3 grid grid-cols-1 sm:grid-cols-2 gap-2">
                    <input
                      value={outputPath}
                      onChange={(e) => setOutputPath(e.target.value)}
                      placeholder="自定义输出路径 (留空自动生成 <原名>-LTX.<后缀>)"
                      className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5 font-mono"
                    />
                    <input
                      value={encoderSettings}
                      onChange={(e) => setEncoderSettings(e.target.value)}
                      placeholder="Encoder Settings (如 preset=p5)"
                      className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5 font-mono"
                    />
                  </div>
                </div>
              )}
            </div>

            <button
              type="submit"
              disabled={submitting || !overview?.env.jasna_installed}
              className={`w-full inline-flex items-center justify-center gap-2 py-3 rounded-xl text-slate-950 text-sm font-bold disabled:opacity-40 cursor-pointer ${
                hasRunningTasks
                  ? 'bg-amber-500 hover:bg-amber-400'
                  : 'bg-emerald-500 hover:bg-emerald-400'
              }`}
            >
              {submitting ? (
                <Loader2 className="w-4 h-4 animate-spin" />
              ) : hasRunningTasks ? (
                <Clock className="w-4 h-4" />
              ) : (
                <Play className="w-4 h-4 fill-current" />
              )}
              {!overview?.env.jasna_installed
                ? '请先在左侧一键部署 Jasna LTX'
                : hasRunningTasks
                ? `加入等待队列（不占用并发槽位）`
                : `发布 ${mode === 'trial' ? '试用测速' : '视频修复'} 任务`}
            </button>
          </form>

          {/* Parallel Running tmux Sessions Overview */}
          <div className="xl:col-span-12 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2.5">
                <h3 className="text-sm font-semibold">
                  设备全部并行后台任务 (tmux 总览 / {overview?.tmux_sessions?.length || 0})
                </h3>
                <span className="text-[11px] px-2 py-0.5 rounded-full bg-slate-800 text-slate-300">
                  {overview?.ssh_tunnel_active
                    ? `单 SSH 管道高速监听 (${overview.ssh_channels} 通道)`
                    : 'Jupyter 通道兼容监听'}
                </span>
              </div>
              <span className="text-xs text-slate-500">
                所有推理、下载任务与终端子标签均在同一台设备的独立 tmux 会话中并行运行，互不抢占 SSH 隧道
              </span>
            </div>

            {!overview?.tmux_sessions?.length ? (
              <div className="text-xs text-slate-500 py-4 text-center">
                当前设备没有运行中的 cw_* 持久化 tmux 会话
              </div>
            ) : (
              <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-2.5">
                {overview.tmux_sessions.map((ts) => {
                  const matchedTask = ts.is_jasna ? taskByTabId.get(ts.tab_id) : undefined;
                  const matchedDownload = !ts.is_jasna ? downloadByTabId.get(ts.tab_id) : undefined;
                  const matchedStage = matchedTask ? getTaskStageMeta(matchedTask) : null;
                  const isFocused = Boolean(matchedTask && displayTask?.id === matchedTask.id);
                  const matchedPctText = matchedTask ? formatPctValue(matchedTask.progress) : '0%';
                  const dlStage = matchedDownload
                    ? DOWNLOAD_STAGE_META[matchedDownload.stage] || DOWNLOAD_STAGE_META.queued
                    : null;
                  return (
                    <div
                      key={ts.name}
                      className={`rounded-xl border px-3 py-2.5 space-y-1.5 text-xs ${
                        isFocused
                          ? 'border-emerald-500/40 bg-emerald-500/5'
                          : 'border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60'
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <div className="min-w-0 flex items-center gap-1.5">
                          <span className="font-mono font-semibold truncate">{ts.tab_id}</span>
                          {matchedTask && matchedStage && (
                            <span className={`text-[10px] px-1.5 py-0.5 rounded-full border shrink-0 ${matchedStage.cls}`}>
                              {matchedStage.label} {matchedPctText}
                            </span>
                          )}
                          {matchedDownload && dlStage && (
                            <span className={`text-[10px] px-1.5 py-0.5 rounded-full border shrink-0 ${dlStage.cls}`}>
                              批量下载 {formatPctValue(matchedDownload.progress)}
                            </span>
                          )}
                        </div>
                        <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                          {matchedTask && !isFocused && (
                            <button
                              type="button"
                              onClick={() => setFocusedTaskId(matchedTask.id)}
                              className="text-[11px] px-2 py-0.5 rounded bg-sky-500/15 text-sky-400 hover:bg-sky-500/25 cursor-pointer font-medium"
                            >
                              聚焦
                            </button>
                          )}
                          <span className="text-[11px] px-1.5 py-0.5 rounded bg-slate-800 text-amber-300 font-mono">
                            {ts.command || 'bash'}
                          </span>
                          <button
                            onClick={() =>
                              onOpenTerminal(
                                session,
                                ts.tab_id,
                                matchedTask
                                  ? `Jasna-${ts.tab_id.slice(-4)}`
                                  : matchedDownload
                                  ? `下载-${matchedDownload.id.slice(-4)}`
                                  : ts.tab_id
                              )
                            }
                            className="text-[11px] px-2 py-0.5 rounded bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 cursor-pointer font-medium"
                          >
                            终端接管
                          </button>
                        </div>
                      </div>
                      {!matchedTask && !matchedDownload && ts.last_lines && (
                        <pre className="text-[11px] font-mono text-slate-400 bg-slate-900/70 rounded-lg px-2 py-1.5 whitespace-pre-wrap break-words max-h-12 overflow-hidden">
                          {ts.last_lines}
                        </pre>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>

          {/* Bottom Row: Unified Task History (Inference + Download Batches) */}
          <div className="xl:col-span-12 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2.5">
                <h3 className="text-sm font-semibold">设备任务历史与状态记录 ({unifiedHistory.length})</h3>
                <div className="inline-flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-950/70 p-0.5 text-[11px] border border-slate-200 dark:border-slate-800">
                  {(
                    [
                      { key: 'all', label: `全部 (${unifiedHistory.length})` },
                      { key: 'inference', label: `推理任务 (${overview?.tasks.length || 0})` },
                      { key: 'download', label: `下载任务 (${downloadBatches.length})` },
                    ] as const
                  ).map((tab) => (
                    <button
                      key={tab.key}
                      type="button"
                      onClick={() => setHistoryFilter(tab.key)}
                      className={`px-2 py-0.5 rounded-lg font-medium cursor-pointer transition-colors ${
                        historyFilter === tab.key
                          ? 'bg-emerald-500 text-slate-950 font-semibold'
                          : 'text-slate-500 hover:text-slate-200'
                      }`}
                    >
                      {tab.label}
                    </button>
                  ))}
                </div>
              </div>
              <span className="text-xs text-slate-500">
                推理与下载任务均在远端独立 tmux 会话中执行，断线不中止 | 状态已持久化至本机
              </span>
            </div>

            {!filteredHistory.length ? (
              <div className="text-xs text-slate-500 py-6 text-center">
                {unifiedHistory.length === 0 ? '当前设备暂无任务记录' : '当前筛选分类下暂无任务记录'}
              </div>
            ) : (
              <div className="divide-y divide-slate-200 dark:divide-slate-800">
                {filteredHistory.map((entry) => {
                  if (entry.kind === 'inference') {
                    const t = entry.task;
                    const sm = getTaskStageMeta(t);
                    const isFocused = displayTask?.id === t.id;
                    const isRunning = ACTIVE_TASK_STAGES.has(t.stage);
                    return (
                      <div key={`inf-${t.id}`} className="py-3 space-y-2 text-xs">
                        <div className="flex flex-wrap items-center justify-between gap-3">
                          <div className="space-y-1 min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="px-1.5 py-0.5 rounded-md border border-emerald-500/30 bg-emerald-500/10 text-emerald-400 text-[10px] font-semibold">
                                推理
                              </span>
                              <button
                                type="button"
                                onClick={() => setFocusedTaskId(t.id)}
                                className="font-mono font-semibold hover:text-amber-400 cursor-pointer"
                                title="点击切换至主卡片查看详情"
                              >
                                {t.id}
                              </button>
                              <span className="font-semibold">{t.model_label}</span>
                              <span className={`px-2 py-0.5 rounded-full border text-[11px] ${sm.cls}`}>
                                {sm.label}
                              </span>
                              {isFocused ? (
                                <span className="px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-400 text-[11px]">
                                  主卡片监控中
                                </span>
                              ) : (
                                (t.progress > 0 || isRunning) && (
                                  <span className="font-mono text-slate-400">{formatPctValue(t.progress)}</span>
                                )
                              )}
                              <span className="text-[11px] text-slate-500">
                                {t.input_source === 'batch'
                                  ? `顺序队列 (${t.completed_items ?? 0}/${t.total_items || t.items?.length || 0})`
                                  : t.input_source === 'dir'
                                  ? `目录批处理 (${t.completed_items ?? 0}/${t.total_items || t.items?.length || 0})`
                                  : t.input_source === 'url'
                                  ? 'URL 下载'
                                  : 'VM 本地'}
                              </span>
                              {(t.resume_count ?? 0) > 0 && (
                                <span className="px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-400 text-[10px]">
                                  续传 {t.resume_count} 次
                                </span>
                              )}
                              {t.stage === 'waiting' && (
                                <span className="px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-400 text-[10px] font-semibold">
                                  队列 #{t.queue_position || 1}
                                </span>
                              )}
                              {!t.tmux_alive &&
                                (t.stage === 'failed' || t.stage === 'cancelled') &&
                                t.has_resume_cache && (
                                  <span className="px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-400 text-[10px]">
                                    含断点缓存
                                  </span>
                                )}
                              {t.local_only && (
                                <span className="px-1.5 py-0.5 rounded bg-slate-700/40 text-slate-400 text-[10px]">
                                  本地存档
                                </span>
                              )}
                            </div>
                            <div className="text-[11px] text-slate-500 font-mono break-all leading-relaxed">
                              输出: {t.output_path || '-'}
                              {t.remote_path ? ` -> Drive: ${t.remote_path}` : ''}
                            </div>
                            <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] font-mono text-slate-400">
                              <span>
                                {t.stage === 'waiting'
                                  ? `入队: ${formatTaskTime(t.queued_at || t.created_at)}`
                                  : `开始: ${formatTaskTime(t.started_at || t.created_at)}`}
                              </span>
                              <span>
                                结束: {t.finished_at ? formatTaskTime(t.finished_at) : isRunning ? '--' : formatTaskTime(t.updated_at)}
                              </span>
                              <span className="text-emerald-400/90">
                                {t.stage === 'waiting'
                                  ? '耗时: 等待中'
                                  : `${isRunning ? '已耗时' : '总耗时'}: ${formatTaskDuration(t.duration_sec)}`}
                              </span>
                            </div>
                            {!isFocused && t.stage === 'failed' && t.error && (
                              <div className="text-[11px] text-rose-400 break-words leading-relaxed">{t.error}</div>
                            )}
                          </div>

                          <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                            {!isFocused && (
                              <button
                                type="button"
                                onClick={() => setFocusedTaskId(t.id)}
                                className="px-2.5 py-1 rounded-lg border border-sky-500/30 bg-sky-500/10 text-sky-400 hover:bg-sky-500/20 cursor-pointer"
                              >
                                查看详情
                              </button>
                            )}
                            {!t.local_only && (
                              <button
                                onClick={() => openTaskLogs(t.id)}
                                className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                              >
                                查看日志
                              </button>
                            )}
                            {!t.local_only && t.stage !== 'waiting' && (
                              <button
                                onClick={() => onOpenTerminal(session, t.tab_id, `Jasna-${t.id.slice(-4)}`)}
                                className="px-2.5 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
                              >
                                终端接管
                              </button>
                            )}
                            {!t.local_only && t.stage === 'waiting' && (
                              <>
                                <button
                                  type="button"
                                  disabled={startingTaskId === t.id || concurrencyFull}
                                  onClick={() => void handleStartTask(t)}
                                  title={
                                    concurrencyFull
                                      ? `当前并发已满 (${activeTaskCount}/${maxConcurrent})，单激活码最多支持 3 个在线并发`
                                      : '手动占用 1 个并发槽位立即并行执行'
                                  }
                                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 disabled:opacity-40 cursor-pointer font-medium"
                                >
                                  {startingTaskId === t.id ? (
                                    <Loader2 className="w-3 h-3 animate-spin" />
                                  ) : (
                                    <Play className="w-3 h-3 fill-current" />
                                  )}
                                  并行执行
                                </button>
                                <button
                                  type="button"
                                  disabled={cancellingTaskId === t.id}
                                  onClick={() => handleCancelTask(t)}
                                  className="px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
                                >
                                  取消等待
                                </button>
                              </>
                            )}
                            {t.tmux_alive && (
                              <button
                                type="button"
                                disabled={cancellingTaskId === t.id}
                                onClick={() => handleCancelTask(t)}
                                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 cursor-pointer"
                              >
                                {cancellingTaskId === t.id && <Loader2 className="w-3 h-3 animate-spin" />}
                                {cancellingTaskId === t.id ? '停止中...' : '停止'}
                              </button>
                            )}
                            {!t.local_only &&
                              !t.tmux_alive &&
                              (t.resumable || t.stage === 'failed' || t.stage === 'cancelled') && (
                                <button
                                  type="button"
                                  disabled={resumingTaskId === t.id}
                                  onClick={() => void handleResumeTask(t)}
                                  title={
                                    hasRunningTasks
                                      ? '当前设备有运行中任务，续传将自动加入等待队列（或稍后点击并行执行）'
                                      : t.has_resume_cache
                                      ? '复用已有 .jasna-resume 工作目录继续未完成部分'
                                      : '在原任务工作目录原地重启任务'
                                  }
                                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/20 text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 cursor-pointer font-medium"
                                >
                                  {resumingTaskId === t.id ? (
                                    <Loader2 className="w-3 h-3 animate-spin" />
                                  ) : (
                                    <RotateCcw className="w-3 h-3" />
                                  )}
                                  断点续传
                                </button>
                              )}
                            {!t.local_only && !t.tmux_alive && t.output_path && t.mode === 'run' && (
                              <button
                                onClick={() => handleRetryUpload(t.id)}
                                className="px-2.5 py-1 rounded-lg bg-indigo-500/15 text-indigo-400 hover:bg-indigo-500/25 cursor-pointer"
                              >
                                重试上传
                              </button>
                            )}
                          </div>
                        </div>

                        {!isFocused && isRunning && <TaskStageProgress task={t} compact showStepper={false} />}
                        {!isFocused && t.items && t.items.length > 0 && (
                          <div className="pt-0.5 text-[11px] font-mono text-slate-500">
                            子任务进度: 已完成 {t.completed_items ?? 0}/{t.total_items || t.items.length}
                            {(t.failed_items ?? 0) > 0 ? ` · 失败 ${t.failed_items}` : ''}
                            {t.current_item_name && isRunning ? ` · 当前: ${t.current_item_name}` : ''}
                          </div>
                        )}
                      </div>
                    );
                  }

                  const b = entry.batch;
                  const sm = DOWNLOAD_STAGE_META[b.stage] || DOWNLOAD_STAGE_META.queued;
                  const isRunning = b.stage === 'queued' || b.stage === 'downloading';
                  const hasFailedItems = (b.items || []).some(
                    (it) => it.stage === 'failed' || it.stage === 'cancelled'
                  );
                  const expanded = expandedDownloads[b.id] ?? isRunning;
                  return (
                    <div key={`dl-${b.id}`} className="py-3 space-y-2 text-xs">
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="space-y-1 min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="px-1.5 py-0.5 rounded-md border border-sky-500/30 bg-sky-500/10 text-sky-400 text-[10px] font-semibold">
                              下载
                            </span>
                            <span className="font-mono font-semibold">{b.id}</span>
                            <span className={`px-2 py-0.5 rounded-full border text-[11px] ${sm.cls}`}>
                              {sm.label}
                            </span>
                            <span className="font-mono text-slate-400">
                              已完成 {b.completed}/{b.total}
                              {b.failed > 0 ? ` (失败 ${b.failed})` : ''}
                            </span>
                            <span className="font-mono font-semibold text-sky-400">
                              {formatPctValue(b.progress)}
                            </span>
                          </div>
                          <div className="text-[11px] text-slate-500 font-mono break-all leading-relaxed">
                            保存目录: {b.target_dir} | 并发 {b.concurrency} 线程
                          </div>
                          <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[11px] font-mono text-slate-400">
                            <span>开始: {formatTaskTime(b.started_at || b.created_at)}</span>
                            <span>
                              结束: {b.finished_at ? formatTaskTime(b.finished_at) : isRunning ? '--' : formatTaskTime(b.updated_at)}
                            </span>
                            <span className="text-sky-400/90">
                              {isRunning ? '已耗时' : '总耗时'}: {formatTaskDuration(b.duration_sec)}
                            </span>
                          </div>
                          {b.stage === 'failed' && b.error && (
                            <div className="text-[11px] text-rose-400 break-words leading-relaxed">{b.error}</div>
                          )}
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5 shrink-0">
                          <button
                            type="button"
                            onClick={() =>
                              setExpandedDownloads((prev) => ({ ...prev, [b.id]: !expanded }))
                            }
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                          >
                            {expanded ? (
                              <ChevronUp className="w-3.5 h-3.5" />
                            ) : (
                              <ChevronDown className="w-3.5 h-3.5" />
                            )}
                            {expanded ? '收起明细' : `展开明细 (${b.total})`}
                          </button>
                          <button
                            type="button"
                            onClick={() => openDownloadLogs(b.id)}
                            className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                          >
                            查看日志
                          </button>
                          {b.tmux_alive && (
                            <button
                              type="button"
                              onClick={() =>
                                onOpenTerminal(session, b.tab_id, `下载-${b.id.slice(-4)}`)
                              }
                              className="px-2.5 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
                            >
                              终端接管
                            </button>
                          )}
                          {!isRunning && (b.items || []).some((it) => it.stage === 'succeeded' && it.output_path) && (
                            <button
                              type="button"
                              onClick={() => handleImportDownloadsToQueue(b)}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500/15 text-emerald-400 hover:bg-emerald-500/25 cursor-pointer font-medium"
                            >
                              <ListOrdered className="w-3.5 h-3.5" /> 整批加入修复队列
                            </button>
                          )}
                          {!isRunning && hasFailedItems && (
                            <button
                              type="button"
                              onClick={() => void handleRetryFailedDownload(b)}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/15 text-amber-400 hover:bg-amber-500/25 cursor-pointer"
                            >
                              <RotateCcw className="w-3.5 h-3.5" /> 重试失败项
                            </button>
                          )}
                          {b.tmux_alive && (
                            <button
                              type="button"
                              onClick={() => void handleCancelDownload(b)}
                              className="px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                            >
                              停止
                            </button>
                          )}
                        </div>
                      </div>

                      {(isRunning || expanded) && (
                        <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                          <div
                            className={`h-full rounded-full transition-all duration-500 ${
                              b.stage === 'failed'
                                ? 'bg-rose-500'
                                : b.stage === 'partial'
                                ? 'bg-amber-500'
                                : b.stage === 'succeeded'
                                ? 'bg-emerald-500'
                                : 'bg-sky-500'
                            }`}
                            style={{
                              width: `${Math.max(isRunning ? 2 : 0, Math.min(100, b.progress))}%`,
                            }}
                          />
                        </div>
                      )}

                      {expanded && (
                        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 divide-y divide-slate-200/70 dark:divide-slate-800/80">
                          {(b.items || []).map((it) => {
                            const im =
                              DOWNLOAD_ITEM_STAGE_META[it.stage] || DOWNLOAD_ITEM_STAGE_META.pending;
                            return (
                              <div key={`${b.id}-${it.index}`} className="py-2 space-y-1">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                  <div className="flex flex-wrap items-center gap-2 min-w-0 flex-1">
                                    <span className="font-mono text-[11px] text-slate-400">
                                      #{it.index + 1}
                                    </span>
                                    <span className="font-mono font-semibold break-all">
                                      {it.file_name}
                                    </span>
                                    <span
                                      className={`px-1.5 py-0.5 rounded-full border text-[10px] ${im.cls}`}
                                    >
                                      {im.label}
                                    </span>
                                    <span className="font-mono text-[11px] text-sky-400">
                                      {it.progress.toFixed(1)}%
                                    </span>
                                    {it.size_bytes ? (
                                      <span className="text-[11px] font-mono text-slate-400">
                                        {formatBytes(it.size_bytes)}
                                      </span>
                                    ) : null}
                                  </div>

                                  {it.stage === 'succeeded' && (
                                    <button
                                      type="button"
                                      onClick={() => handleUseDownloadedVideo(it.output_path)}
                                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg bg-emerald-500/15 text-emerald-400 hover:bg-emerald-500/25 text-[11px] font-medium shrink-0 cursor-pointer"
                                    >
                                      <Video className="w-3 h-3" /> 设为修复输入
                                    </button>
                                  )}
                                </div>

                                {it.stage === 'downloading' && (
                                  <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                                    <div
                                      className="h-full rounded-full bg-sky-500 transition-all duration-300"
                                      style={{
                                        width: `${Math.max(2, Math.min(100, it.progress))}%`,
                                      }}
                                    />
                                  </div>
                                )}

                                <div className="text-[11px] font-mono text-slate-500 break-all">
                                  {it.output_path}
                                  {it.detail ? ` | ${it.detail}` : ''}
                                </div>
                                {it.stage === 'failed' && it.error && (
                                  <div className="text-[11px] text-rose-400 break-words">
                                    {it.error}
                                  </div>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        </div>
      )}

      {/* Logs Modal Drawer */}
      {logsOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-2 sm:p-4">
          <div className="w-full max-w-4xl h-[88dvh] sm:h-[80vh] rounded-2xl border border-slate-800 bg-slate-900 flex flex-col shadow-2xl overflow-hidden">
            <div className="px-4 sm:px-5 py-3.5 border-b border-slate-800 flex items-center justify-between gap-3">
              <div className="flex items-center gap-3">
                <Activity className="w-4 h-4 text-sky-400" />
                <div>
                  <div className="text-sm font-semibold">
                    {logsKind === 'download'
                      ? `批量下载日志 (${logsTargetId})`
                      : `处理日志与终端实时输出 (${logsTargetId || currentLogId})`}
                  </div>
                  {logsData && (
                    <div className="text-[11px] text-slate-400">
                      {logsKind === 'download' ? (
                        <>
                          状态: {DOWNLOAD_STAGE_META[logsData.stage || '']?.label || logsData.stage || '-'} /{' '}
                          {logsData.tmux_alive ? '后台运行中' : '已结束'}
                        </>
                      ) : (
                        <>
                          阶段: {logsData.stage || '-'} / 进度: {Math.round(logsData.progress)}%{' '}
                          {logsData.progress_text ? `/ ${logsData.progress_text}` : ''}
                        </>
                      )}
                    </div>
                  )}
                </div>
              </div>
              <div className="flex items-center gap-2">
                {logsKind === 'task' && logsData?.needs_confirm && (
                  <button
                    onClick={() => handleConfirmPrompt(logsTargetId || currentLogId, 'y')}
                    className="px-3 py-1 rounded-lg bg-amber-500 text-slate-950 text-xs font-semibold cursor-pointer"
                  >
                    发送 y 确认
                  </button>
                )}
                {logsTask?.tmux_alive && (
                  <button
                    type="button"
                    disabled={cancellingTaskId === logsTask.id}
                    onClick={() => handleCancelTask(logsTask)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 disabled:opacity-40 text-xs font-medium cursor-pointer"
                  >
                    {cancellingTaskId === logsTask.id ? (
                      <Loader2 className="w-3 h-3 animate-spin" />
                    ) : (
                      <Square className="w-3 h-3 fill-current" />
                    )}
                    {cancellingTaskId === logsTask.id ? '停止中...' : '停止任务'}
                  </button>
                )}
                {logsTask &&
                  !logsTask.local_only &&
                  !logsTask.tmux_alive &&
                  (logsTask.resumable || logsTask.stage === 'failed' || logsTask.stage === 'cancelled') && (
                    <button
                      type="button"
                      disabled={resumingTaskId === logsTask.id || concurrencyFull}
                      onClick={() => void handleResumeTask(logsTask)}
                      title={
                        concurrencyFull
                          ? '当前并发已满，请先等待或停止其他任务再恢复'
                          : logsTask.has_resume_cache
                          ? '复用已有 .jasna-resume 工作目录继续未完成部分'
                          : '在原任务工作目录原地重启任务'
                      }
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500/20 text-amber-400 hover:bg-amber-500/30 disabled:opacity-40 text-xs font-medium cursor-pointer"
                    >
                      {resumingTaskId === logsTask.id ? (
                        <Loader2 className="w-3 h-3 animate-spin" />
                      ) : (
                        <RotateCcw className="w-3 h-3" />
                      )}
                      断点续传
                    </button>
                  )}
                <button
                  onClick={async () => {
                    const text = logsData?.pane_text || logsData?.log_text || '';
                    await navigator.clipboard.writeText(text);
                    pushToast({ type: 'success', title: '已复制日志' });
                  }}
                  className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer"
                  title="复制日志"
                >
                  <Copy className="w-4 h-4" />
                </button>
                <button
                  onClick={() => fetchLogs(logsTargetId || currentLogId, logsKind, false)}
                  className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer"
                  title="立即刷新"
                >
                  <RefreshCw className={`w-4 h-4 ${loadingLogs ? 'animate-spin' : ''}`} />
                </button>
                <button
                  onClick={() => setLogsOpen(false)}
                  className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer"
                >
                  <X className="w-4 h-4" />
                </button>
              </div>
            </div>

            <div className="flex-1 p-4 overflow-y-auto bg-slate-950 font-mono text-xs space-y-4">
              {logsData?.pane_text && (
                <div>
                  <div className="text-[11px] text-emerald-400 mb-1">实时 tmux 终端屏幕快照：</div>
                  <pre className="whitespace-pre-wrap break-words text-emerald-200 bg-slate-900/70 border border-slate-800 rounded-xl p-3">
                    {logsData.pane_text}
                  </pre>
                </div>
              )}
              <div>
                <div className="text-[11px] text-sky-400 mb-1">完整日志尾部：</div>
                <pre className="whitespace-pre-wrap break-words text-slate-200">
                  {logsData?.log_text || (loadingLogs ? '正在读取远端日志...' : '暂无日志输出')}
                </pre>
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Batch Video Downloader Modal */}
      {downloadModalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-2 sm:p-4"
          onClick={(e) => {
            if (e.target === e.currentTarget) setDownloadModalOpen(false);
          }}
        >
          <div className="w-full max-w-2xl max-h-[90dvh] rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 flex flex-col shadow-2xl overflow-hidden">
            <div className="px-4 sm:px-5 py-3.5 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-3">
              <div className="flex items-center gap-2 text-sm sm:text-base font-bold">
                <Download className="w-4 h-4 text-sky-400" />
                <span>独立批量视频下载（支持自定义目标目录）</span>
              </div>
              <button
                type="button"
                onClick={() => setDownloadModalOpen(false)}
                className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                title="关闭"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto p-4 sm:p-5">
              <VideoDownloadPanel
                session={session}
                sessionExists={sessionExists}
                visible={downloadModalOpen}
                showList={false}
                frameless
                defaultDir={cfgMeta?.config.download_dir}
                defaultConcurrency={cfgMeta?.config.download_concurrency}
                onSubmitted={(batch) => {
                  setDownloadModalOpen(false);
                  setExpandedDownloads((prev) => ({ ...prev, [batch.id]: true }));
                  void fetchDownloads(true);
                  void fetchOverview(true);
                }}
              />
            </div>
          </div>
        </div>
      )}

      {/* Remote Video Picker Modal */}
      <RemoteVideoPickerModal
        open={videoPickerOpen}
        session={session}
        sessionExists={sessionExists}
        mode={
          videoPickerTarget === 'single-file'
            ? 'file'
            : videoPickerTarget === 'input-dir' || videoPickerTarget === 'output-dir'
            ? 'dir'
            : 'multi-file'
        }
        currentPath={
          videoPickerTarget === 'input-dir'
            ? inputDir
            : videoPickerTarget === 'output-dir'
            ? outputDir || inputDir || '/content'
            : videoPickerTarget === 'batch-multi' || videoPickerTarget === 'batch-append'
            ? batchPaths[batchPaths.length - 1] || inputDir || '/content'
            : inputPath
        }
        initialSelectedPaths={videoPickerTarget === 'batch-multi' ? batchPaths : undefined}
        title={
          videoPickerTarget === 'batch-append'
            ? '追加 VM 视频到队列'
            : videoPickerTarget === 'input-dir'
            ? '选择 VM 输入目录（批处理）'
            : videoPickerTarget === 'output-dir'
            ? '选择 VM 输出目录'
            : undefined
        }
        confirmLabel={videoPickerTarget === 'batch-append' ? '确认追加' : undefined}
        onSelect={(selectedPath) => {
          if (videoPickerTarget === 'input-dir') {
            setInputDir(selectedPath);
          } else if (videoPickerTarget === 'output-dir') {
            setOutputDir(selectedPath);
          } else {
            setInputPath(selectedPath);
          }
          setVideoPickerOpen(false);
        }}
        onSelectMultiple={(selectedList) => {
          if (videoPickerTarget === 'batch-append') {
            addBatchPaths(selectedList);
          } else {
            setBatchPaths(selectedList.slice(0, 50));
          }
          setInputSource('batch');
          setVideoPickerOpen(false);
        }}
        onClose={() => setVideoPickerOpen(false)}
      />

      {/* Update Scripts / Jasna Confirmation Modal */}
      {confirmUpdateOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-3"
          onClick={(e) => {
            if (e.target === e.currentTarget) setConfirmUpdateOpen(false);
          }}
        >
          <div className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl">
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-xl bg-amber-500/15 text-amber-400 shrink-0">
                <AlertTriangle className="w-5 h-5" />
              </div>
              <div className="space-y-1">
                <h3 className="text-sm font-bold">确认更新脚本 / 版本</h3>
                <p className="text-xs text-slate-500 dark:text-slate-400 leading-relaxed">
                  将重新同步最新管理脚本并检查更新当前设备上的 Jasna 版本（耗时约 1-3 分钟，不会清除当前设备已有的在线激活凭证）。更新期间请勿发布新任务，是否继续？
                </p>
              </div>
            </div>
            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                onClick={() => setConfirmUpdateOpen(false)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={deploying || hasRunningTasks}
                onClick={() => {
                  setConfirmUpdateOpen(false);
                  void handleDeploy(true);
                }}
                className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 disabled:opacity-40 cursor-pointer"
              >
                确认更新
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Cancel Jasna Task Confirmation Modal */}
      {confirmCancelTask && (
        <div
          className="fixed inset-0 z-[60] flex items-center justify-center bg-black/70 backdrop-blur-sm p-3"
          onClick={(e) => {
            if (e.target === e.currentTarget && !cancellingTaskId) {
              setConfirmCancelTask(null);
            }
          }}
        >
          <div className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl">
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-xl bg-rose-500/15 text-rose-400 shrink-0">
                <AlertTriangle className="w-5 h-5" />
              </div>
              <div className="space-y-1.5 min-w-0 flex-1">
                <h3 className="text-sm font-bold">
                  {confirmCancelTask.stage === 'waiting' ? '确认取消等待任务' : '确认停止后台任务'}
                </h3>
                <div className="text-xs font-mono text-slate-400 break-all">
                  {confirmCancelTask.id} · {confirmCancelTask.model_label || confirmCancelTask.model}
                </div>
                <div className="text-[11px] text-slate-400">
                  当前阶段: {getTaskStageMeta(confirmCancelTask).label} (
                  {formatPctValue(confirmCancelTask.progress)})
                  {(confirmCancelTask.total_items || 0) > 1 &&
                    ` · 已完成 ${confirmCancelTask.completed_items ?? 0}/${confirmCancelTask.total_items} 部`}
                </div>
                <p className="text-xs text-slate-500 dark:text-slate-400 leading-relaxed pt-1">
                  {confirmCancelTask.stage === 'waiting' ? (
                    '该任务尚在等待队列中，未启动推理也未占用并发槽位，取消后不会产生处理输出。'
                  ) : (
                    <>
                      将发送 <code className="font-mono">Ctrl-C</code> 优雅中断远端进程并保留{' '}
                      <code className="font-mono">.jasna-resume</code> 工作目录与断点缓存，停止后可随时点击「断点续传」原地恢复（已完成视频不会重复处理）。
                    </>
                  )}
                </p>
              </div>
            </div>
            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={Boolean(cancellingTaskId)}
                onClick={() => setConfirmCancelTask(null)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
              >
                关闭
              </button>
              <button
                type="button"
                disabled={cancellingTaskId === confirmCancelTask.id}
                onClick={() => void executeCancelTask(confirmCancelTask)}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-rose-500 hover:bg-rose-400 text-white disabled:opacity-50 cursor-pointer"
              >
                {cancellingTaskId === confirmCancelTask.id && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {cancellingTaskId === confirmCancelTask.id
                  ? '处理中...'
                  : confirmCancelTask.stage === 'waiting'
                  ? '确认取消等待'
                  : '确认停止任务'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Cancel Batch Download Confirmation Modal */}
      {confirmCancelDownload && (
        <div
          className="fixed inset-0 z-[60] flex items-center justify-center bg-black/70 backdrop-blur-sm p-3"
          onClick={(e) => {
            if (e.target === e.currentTarget && !cancellingDownloadId) {
              setConfirmCancelDownload(null);
            }
          }}
        >
          <div className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-5 space-y-4 shadow-2xl">
            <div className="flex items-start gap-3">
              <div className="p-2 rounded-xl bg-rose-500/15 text-rose-400 shrink-0">
                <AlertTriangle className="w-5 h-5" />
              </div>
              <div className="space-y-1.5 min-w-0 flex-1">
                <h3 className="text-sm font-bold">确认停止批量下载</h3>
                <div className="text-xs font-mono text-slate-400 break-all">
                  {confirmCancelDownload.id} · 已完成 {confirmCancelDownload.completed}/{confirmCancelDownload.total}
                </div>
                <div className="text-[11px] font-mono text-slate-400 break-all">
                  目标目录: {confirmCancelDownload.target_dir}
                </div>
                <p className="text-xs text-slate-500 dark:text-slate-400 leading-relaxed pt-1">
                  停止后已完成的视频和未下完的 <code className="font-mono">.part</code> 临时文件将保留，后续可点击「重试失败项」继续断点下载。
                </p>
              </div>
            </div>
            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={Boolean(cancellingDownloadId)}
                onClick={() => setConfirmCancelDownload(null)}
                className="px-3.5 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={cancellingDownloadId === confirmCancelDownload.id}
                onClick={() => void executeCancelDownload(confirmCancelDownload)}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-rose-500 hover:bg-rose-400 text-white disabled:opacity-50 cursor-pointer"
              >
                {cancellingDownloadId === confirmCancelDownload.id && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {cancellingDownloadId === confirmCancelDownload.id ? '停止中...' : '确认停止下载'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Jasna Config Modal */}
      {cfgModalOpen && cfgMeta && (
        <JasnaConfigModal
          initialMeta={cfgMeta}
          onClose={() => setCfgModalOpen(false)}
          onSaved={async () => {
            setCfgModalOpen(false);
            await loadConfig();
            await fetchOverview(true);
          }}
        />
      )}
    </div>
  );
};

interface JasnaConfigModalProps {
  initialMeta: JasnaConfigResponse;
  onClose: () => void;
  onSaved: () => void;
}

const JasnaConfigModal: React.FC<JasnaConfigModalProps> = ({ initialMeta, onClose, onSaved }) => {
  const { pushToast } = useToast();
  const [form, setForm] = useState<JasnaConfig>({ ...initialMeta.config, license_code: '', rclone_config: '' });
  const [clearRclone, setClearRclone] = useState(false);
  const [saving, setSaving] = useState(false);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    const suffixErr = validateUploadSuffix(form.upload_suffix ?? '');
    if (suffixErr) {
      pushToast({
        type: 'error',
        title: '默认上传后缀格式无效',
        detail: suffixErr,
      });
      return;
    }
    setSaving(true);
    try {
      await api.updateJasnaConfig({
        ...form,
        upload_suffix: normalizeUploadSuffix(form.upload_suffix ?? ''),
        license_code: '',
        clear_license_code: true,
        clear_rclone_config: clearRclone,
      });
      pushToast({ type: 'success', title: 'Jasna 默认配置与凭证已安全保存' });
      onSaved();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '保存失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 backdrop-blur-sm p-2 sm:p-4">
      <form
        onSubmit={handleSave}
        className="w-full max-w-2xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden flex flex-col max-h-[90dvh] sm:max-h-[88vh]"
      >
        <div className="px-4 sm:px-6 py-3.5 sm:py-4 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <KeyRound className="w-5 h-5 text-amber-400" />
            <div>
              <h3 className="text-base font-bold">Jasna 环境与安全凭证配置</h3>
              <p className="text-xs text-slate-500">rclone.conf 仅存于本机 0600 配置文件，界面不回显明文；Jasna 激活码不保存，激活后状态留存在目标设备</p>
            </div>
          </div>
          <button type="button" onClick={onClose} className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800">
            <X className="w-5 h-5" />
          </button>
        </div>

        <div className="p-4 sm:p-6 overflow-y-auto space-y-4 text-xs">

          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <div>
              <label className="block font-semibold mb-1">远端脚本目录</label>
              <input
                value={form.script_dir}
                onChange={(e) => setForm({ ...form, script_dir: e.target.value })}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
            <div>
              <label className="block font-semibold mb-1">JASNA_ROOT</label>
              <input
                value={form.jasna_root}
                onChange={(e) => setForm({ ...form, jasna_root: e.target.value })}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
            <div>
              <label className="block font-semibold mb-1">指定版本 (留空=最新)</label>
              <input
                value={form.release_version}
                onChange={(e) => setForm({ ...form, release_version: e.target.value })}
                placeholder="例如 v0.12.3"
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
            <div>
              <label className="block font-semibold mb-1">默认输出格式 (后缀)</label>
              <select
                value={form.output_format || 'mp4'}
                onChange={(e) => setForm({ ...form, output_format: e.target.value as 'mp4' | 'mkv' })}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              >
                <option value="mp4">.mp4 (默认推荐)</option>
                <option value="mkv">.mkv</option>
              </select>
            </div>
            <div>
              <label className="block font-semibold mb-1" title="默认单槽位串行排队，仅手动点击「并行执行」时最高开启此数量（单激活码最多 3 个在线并发）">
                手动并行上限 (1-3)
              </label>
              <input
                type="number"
                min={1}
                max={3}
                value={form.max_concurrent || 3}
                onChange={(e) =>
                  setForm({
                    ...form,
                    max_concurrent: Math.max(1, Math.min(3, Number(e.target.value) || 3)),
                  })
                }
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
            <div>
              <label className="block font-semibold mb-1">默认 Google Drive (rclone)</label>
              <input
                value={form.drive_dest}
                onChange={(e) => setForm({ ...form, drive_dest: e.target.value })}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
            <div>
              <label className="block font-semibold mb-1">默认 Drive 挂载盘目录</label>
              <input
                value={form.drive_mount_dir}
                onChange={(e) => setForm({ ...form, drive_mount_dir: e.target.value })}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block font-semibold mb-1">默认上传前修改后缀 (留空不修改)</label>
              <input
                value={form.upload_suffix ?? ''}
                onChange={(e) => setForm({ ...form, upload_suffix: e.target.value })}
                placeholder="如 .bin / .dat（留空不修改）"
                spellCheck={false}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
              />
            </div>
            <div className="flex items-end gap-1.5 pb-1">
              {UPLOAD_SUFFIX_PRESETS.map((preset) => (
                <button
                  key={preset.label}
                  type="button"
                  onClick={() => setForm({ ...form, upload_suffix: preset.value })}
                  className={`px-2.5 py-1.5 rounded-lg text-xs font-mono border cursor-pointer transition-colors ${
                    (preset.value === ''
                      ? (form.upload_suffix ?? '').trim() === ''
                      : normalizeUploadSuffix(form.upload_suffix ?? '') === preset.value)
                      ? 'bg-emerald-500 text-slate-950 border-emerald-500 font-semibold'
                      : 'border-slate-300 dark:border-slate-700 text-slate-400 hover:bg-slate-800'
                  }`}
                >
                  {preset.label}
                </button>
              ))}
            </div>
          </div>

          <div>
            <div className="flex items-center justify-between mb-1">
              <label className="font-semibold">rclone.conf 内容 (可选，部署时自动下发免重新 OAuth)</label>
              {initialMeta.rclone_config_set && !clearRclone && (
                <span className="text-emerald-400">已配置 rclone.conf</span>
              )}
            </div>
            <textarea
              rows={5}
              value={form.rclone_config}
              onChange={(e) => {
                setForm({ ...form, rclone_config: e.target.value });
                setClearRclone(false);
              }}
              placeholder={
                initialMeta.rclone_config_set
                  ? '留空表示保留现有 rclone.conf；如需覆盖请粘贴完整 [gdrive] 配置内容'
                  : '[gdrive]\ntype = drive\ntoken = {...}'
              }
              spellCheck={false}
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-3 font-mono text-[11px]"
            />
            {initialMeta.rclone_config_set && (
              <label className="mt-1 inline-flex items-center gap-1.5 text-rose-400 cursor-pointer">
                <input
                  type="checkbox"
                  checked={clearRclone}
                  onChange={(e) => setClearRclone(e.target.checked)}
                />
                清除已保存的 rclone.conf
              </label>
            )}
          </div>
        </div>

        <div className="px-4 sm:px-6 py-3.5 sm:py-4 border-t border-slate-200 dark:border-slate-800 flex justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            className="px-4 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 cursor-pointer"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={saving}
            className="px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer"
          >
            {saving ? '保存中...' : '保存配置'}
          </button>
        </div>
      </form>
    </div>
  );
};
