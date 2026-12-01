import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  CloudUpload,
  Copy,
  FileText,
  Film,
  FolderOpen,
  KeyRound,
  Loader2,
  Play,
  RefreshCw,
  Rocket,
  Save,
  Settings2,
  Square,
  TerminalSquare,
  Unplug,
  Upload,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type {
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
  queued: { label: '排队启动中', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  downloading: { label: '下载输入视频', cls: 'bg-sky-500/15 text-sky-400 border-sky-500/30' },
  activating: { label: '在线激活校验', cls: 'bg-amber-500/15 text-amber-400 border-amber-500/30' },
  processing: { label: 'LTX 推理修复中', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  uploading: { label: '上传 Google Drive', cls: 'bg-indigo-500/15 text-indigo-400 border-indigo-500/30' },
  succeeded: { label: '已完成', cls: 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30' },
  failed: { label: '失败', cls: 'bg-rose-500/15 text-rose-400 border-rose-500/30' },
  cancelled: { label: '已取消', cls: 'bg-slate-600/25 text-slate-300 border-slate-600/40' },
};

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

function deriveStemFromSource(
  inputSource: 'url' | 'remote' | 'upload',
  videoURL: string,
  inputPath: string
): string {
  let rawBase = '';
  if (inputSource === 'url') {
    try {
      const u = new URL(videoURL.trim());
      const parts = u.pathname.split('/').filter(Boolean);
      if (parts.length > 0) {
        rawBase = decodeURIComponent(parts[parts.length - 1]);
      }
    } catch {
      const noQuery = videoURL.trim().split(/[?#]/)[0];
      const parts = noQuery.split('/').filter(Boolean);
      if (parts.length > 0) rawBase = parts[parts.length - 1];
    }
  } else {
    const parts = inputPath.trim().replace(/\\/g, '/').split('/').filter(Boolean);
    if (parts.length > 0) rawBase = parts[parts.length - 1];
  }
  const clean = rawBase.replace(/^\.+/, '').trim();
  if (!clean || clean === '.' || clean === '..') return 'video';
  const dot = clean.lastIndexOf('.');
  if (dot > 0 && dot < clean.length - 1 && /^[A-Za-z0-9]{1,8}$/.test(clean.slice(dot + 1))) {
    return clean.slice(0, dot).trim() || 'video';
  }
  return clean;
}

export const JasnaStudio: React.FC<JasnaStudioProps> = ({
  sessions,
  initialSession,
  visible = true,
  onOpenTerminal,
}) => {
  const { pushToast } = useToast();
  const activeSessions = sessions.filter((s) => !s.is_orphan);

  const [session, setSession] = useState(initialSession || '');
  const sessionExists = Boolean(session && activeSessions.some((s) => s.name === session));
  const selectedSessInfo = activeSessions.find((s) => s.name === session) || null;
  const lastInitialRef = useRef<string | undefined>(undefined);

  const [overview, setOverview] = useState<JasnaOverview | null>(null);
  const [cfgMeta, setCfgMeta] = useState<JasnaConfigResponse | null>(null);
  const [loadingOverview, setLoadingOverview] = useState(false);
  const [autoPoll, setAutoPoll] = useState(true);

  // Task submission form state
  const [inputSource, setInputSource] = useState<'url' | 'remote' | 'upload'>('url');
  const [videoURL, setVideoURL] = useState('');
  const [inputPath, setInputPath] = useState('/content/input.mp4');
  const [outputPath, setOutputPath] = useState('');
  const [outputFormat, setOutputFormat] = useState<'mp4' | 'mkv'>('mp4');
  const [uploadingFile, setUploadingFile] = useState(false);
  const [uploadPct, setUploadPct] = useState(0);

  const [model, setModel] = useState('ltx-undistilled');
  const [mode, setMode] = useState<'run' | 'trial'>('run');
  const [autoUpload, setAutoUpload] = useState(true);
  const [uploadMode, setUploadMode] = useState<'rclone' | 'drive_mount'>('rclone');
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
  const [logsOpen, setLogsOpen] = useState(false);
  const [logsData, setLogsData] = useState<JasnaTaskLogs | null>(null);
  const [loadingLogs, setLoadingLogs] = useState(false);
  const [cfgModalOpen, setCfgModalOpen] = useState(false);
  const [videoPickerOpen, setVideoPickerOpen] = useState(false);
  const [focusedTaskId, setFocusedTaskId] = useState<string>('');

  useEffect(() => {
    setFocusedTaskId('');
  }, [session]);

  useEffect(() => {
    if (visible && initialSession && initialSession !== lastInitialRef.current) {
      if (activeSessions.some((s) => s.name === initialSession)) {
        lastInitialRef.current = initialSession;
        setSession(initialSession);
        return;
      }
    }
    if (!session && activeSessions.length > 0) {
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
      const nextSource: 'url' | 'remote' | 'upload' =
        c.input_source === 'remote' || c.input_source === 'upload' ? c.input_source : 'url';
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

  const persistFormConfig = useCallback(
    async (showToast = false) => {
      const meta = cfgMetaRef.current;
      if (!meta) return;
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
            detail: '视频下载 URL、VM 本地路径及自定义输出路径不保存，其余参数下次自动复用',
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
    async (silent = false) => {
      if (!session || !sessionExists) {
        setOverview(null);
        return;
      }
      if (!silent) setLoadingOverview(true);
      try {
        const data = await api.jasnaOverview(session);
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

  useEffect(() => {
    if (visible && session && sessionExists) {
      fetchOverview(false);
    }
  }, [visible, session, sessionExists, fetchOverview]);

  useEffect(() => {
    if (!visible || !autoPoll || !session || !sessionExists) return;
    const hasActive = Boolean(overview?.active_task || overview?.deploy?.stage === 'deploying');
    const intervalMs = hasActive ? (overview?.ssh_tunnel_active ? 2500 : 3500) : 8000;
    const timer = window.setInterval(() => {
      fetchOverview(true);
    }, intervalMs);
    return () => window.clearInterval(timer);
  }, [visible, autoPoll, session, sessionExists, overview?.active_task, overview?.deploy?.stage, overview?.ssh_tunnel_active, fetchOverview]);

  const fetchLogs = useCallback(
    async (targetId: string, silent = false) => {
      if (!session || !sessionExists || !targetId) return;
      if (!silent) setLoadingLogs(true);
      try {
        const res = await api.jasnaTaskLogs(session, targetId, 300);
        setLogsData(res);
      } catch (err) {
        if (!silent) {
          pushToast({
            type: 'error',
            title: '读取处理日志失败',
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
    fetchLogs(logsTargetId, false);
    const timer = window.setInterval(() => {
      fetchLogs(logsTargetId, true);
    }, 3500);
    return () => window.clearInterval(timer);
  }, [visible, logsOpen, logsTargetId, session, sessionExists, fetchLogs]);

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
    const f = files[0];
    setUploadingFile(true);
    setUploadPct(0);
    try {
      const res = await api.uploadFilesWithProgress(session, '/content/jasna-inputs', [f], (pct) => {
        setUploadPct(pct);
      });
      const remote = res.uploaded?.[0] || `/content/jasna-inputs/${f.name}`;
      setInputPath(remote);
      setInputSource('remote');
      pushToast({ type: 'success', title: '本地视频已上传到 Colab', detail: remote });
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

  const handleSubmitTask = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!session || !sessionExists) return;
    setSubmitting(true);
    try {
      const effectiveSource = inputSource === 'upload' ? 'remote' : inputSource;
      const res = await api.jasnaSubmitTask(session, {
        mode,
        input_source: effectiveSource,
        video_url: effectiveSource === 'url' ? videoURL.trim() : undefined,
        input_path: effectiveSource === 'remote' ? inputPath.trim() : undefined,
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
        drive_dest: driveDest.trim() || undefined,
      });
      pushToast({
        type: 'success',
        title: `已发布任务 ${res.task.model_label}`,
        detail: `持久化会话 ${res.task.tmux_session} 已在后台运行（断线不中断）`,
      });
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
      if (logsOpen) await fetchLogs(taskId, true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '发送确认失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleCancelTask = async (task: JasnaTaskStatus) => {
    if (!confirm(`确定要手动终止后台任务 ${task.id} (${task.model_label}) 吗？`)) return;
    try {
      await api.jasnaCancelTask(session, task.id);
      pushToast({ type: 'info', title: `已取消任务 ${task.id}` });
      await fetchOverview(true);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '取消失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleRetryUpload = async (taskId: string) => {
    try {
      await api.jasnaRetryUpload(session, taskId);
      pushToast({ type: 'success', title: `已开始重试上传 ${taskId}` });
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
    const custom = outputPath.trim();
    if (custom) {
      return custom.replace(/\\/g, '/').split('/').pop() || custom;
    }
    const stem = deriveStemFromSource(inputSource, videoURL, inputPath);
    return mode === 'trial' ? `${stem}-LTX-trial.${outputFormat}` : `${stem}-LTX.${outputFormat}`;
  }, [outputPath, inputSource, videoURL, inputPath, mode, outputFormat]);

  const taskByTabId = useMemo(() => {
    const map = new Map<string, JasnaTaskStatus>();
    for (const t of overview?.tasks || []) {
      if (t.tab_id) map.set(t.tab_id, t);
    }
    return map;
  }, [overview?.tasks]);

  const maxConcurrent = overview?.max_concurrent || cfgMeta?.config.max_concurrent || 3;
  const activeTaskCount =
    overview?.active_task_count ??
    (overview?.tasks.filter((t) =>
      ['queued', 'downloading', 'activating', 'processing', 'uploading'].includes(t.stage)
    ).length || 0);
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
    setLogsTargetId(id);
    setLogsOpen(true);
  };

  const stageMeta = displayTask ? STAGE_LABELS[displayTask.stage] || STAGE_LABELS.queued : null;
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
            onClick={() => fetchOverview(false)}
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
                        <div className="flex items-center gap-2 text-xs text-slate-500">
                          <span>当前任务</span>
                          <span className="font-mono text-[11px] text-slate-400">{displayTask.id}</span>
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
                              : displayTask.stage === 'downloading'
                              ? 'text-sky-400'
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
                        开始: {formatTaskTime(displayTask.started_at || displayTask.created_at)}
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
                        {['succeeded', 'failed', 'cancelled'].includes(displayTask.stage) ? '总耗时' : '已耗时'}:{' '}
                        {formatTaskDuration(displayTask.duration_sec)}
                      </span>
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-slate-500">
                      <span className="font-mono break-all leading-relaxed min-w-0 flex-1">
                        {displayTask.remote_path
                          ? `GD: ${displayTask.remote_path}`
                          : displayTask.output_path || `会话 ${displayTask.tmux_session}`}
                      </span>
                      <div className="flex items-center gap-2">
                        {displayTask.tmux_alive && (
                          <button
                            onClick={() => handleCancelTask(displayTask)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                          >
                            <Square className="w-3 h-3 fill-current" /> 停止任务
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
                  </>
                ) : (
                  <div className="py-4 text-center text-xs text-slate-500">
                    当前设备尚无 Jasna 视频任务，请在右侧发布第一个视频修复任务。
                  </div>
                )}
              </div>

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
            onSubmit={handleSubmitTask}
            className="xl:col-span-6 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-4 shadow-sm"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <h3 className="text-base font-bold">新建视频任务</h3>
                <span
                  className={`text-[11px] px-2 py-0.5 rounded-full font-mono font-semibold border ${
                    concurrencyFull
                      ? 'border-amber-500/40 bg-amber-500/15 text-amber-400'
                      : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'
                  }`}
                >
                  并发 {activeTaskCount}/{maxConcurrent}
                </span>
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

            {/* Video Source Selector */}
            <div className="space-y-2">
              <div className="flex items-center gap-1.5 text-xs">
                <button
                  type="button"
                  onClick={() => setInputSource('url')}
                  className={`px-2.5 py-1 rounded-lg border cursor-pointer ${
                    inputSource === 'url'
                      ? 'border-amber-500/50 bg-amber-500/15 text-amber-400 font-medium'
                      : 'border-slate-300 dark:border-slate-700 text-slate-500'
                  }`}
                >
                  视频下载 URL
                </button>
                <button
                  type="button"
                  onClick={() => setInputSource('remote')}
                  className={`px-2.5 py-1 rounded-lg border cursor-pointer ${
                    inputSource === 'remote'
                      ? 'border-amber-500/50 bg-amber-500/15 text-amber-400 font-medium'
                      : 'border-slate-300 dark:border-slate-700 text-slate-500'
                  }`}
                >
                  VM 本地路径
                </button>
                <button
                  type="button"
                  onClick={() => setInputSource('upload')}
                  className={`px-2.5 py-1 rounded-lg border cursor-pointer ${
                    inputSource === 'upload'
                      ? 'border-amber-500/50 bg-amber-500/15 text-amber-400 font-medium'
                      : 'border-slate-300 dark:border-slate-700 text-slate-500'
                  }`}
                >
                  上传本地视频
                </button>
              </div>

              {inputSource === 'url' && (
                <input
                  value={videoURL}
                  onChange={(e) => setVideoURL(e.target.value)}
                  placeholder="输入视频下载 URL (支持 HTTP/HTTPS 直链，通过 download.sh 断点续传)"
                  required
                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3.5 py-2.5 text-xs"
                />
              )}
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
                      onClick={() => setVideoPickerOpen(true)}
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
              {inputSource === 'upload' && (
                <label className="flex items-center justify-center gap-2 rounded-xl border border-dashed border-amber-500/40 bg-amber-500/5 p-4 text-xs cursor-pointer hover:bg-amber-500/10">
                  {uploadingFile ? (
                    <>
                      <Loader2 className="w-4 h-4 animate-spin text-amber-400" />
                      <span>正在上传至 /content/jasna-inputs... {uploadPct}%</span>
                    </>
                  ) : (
                    <>
                      <Upload className="w-4 h-4 text-amber-400" />
                      <span>点击选择本地视频文件 (.mp4/.mkv/.mov)</span>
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
                      <div className="text-[11px] text-amber-500/90">
                        上传前自动将文件后缀重命名为 .bin
                      </div>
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
              disabled={submitting || !overview?.env.jasna_installed || concurrencyFull}
              className="w-full inline-flex items-center justify-center gap-2 py-3 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-sm font-bold disabled:opacity-40 cursor-pointer"
            >
              {submitting ? <Loader2 className="w-4 h-4 animate-spin" /> : <Play className="w-4 h-4 fill-current" />}
              {!overview?.env.jasna_installed
                ? '请先在左侧一键部署 Jasna LTX'
                : concurrencyFull
                ? `并发任务已满 (${activeTaskCount}/${maxConcurrent})，等待释放槽位`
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
                所有 Jasna 任务与终端子标签均在同一台设备的独立 tmux 会话中并行运行，互不抢占 SSH 隧道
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
                  const matchedStage = matchedTask ? STAGE_LABELS[matchedTask.stage] || STAGE_LABELS.queued : null;
                  const isFocused = Boolean(matchedTask && displayTask?.id === matchedTask.id);
                  const matchedPctText = matchedTask ? formatPctValue(matchedTask.progress) : '0%';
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
                            onClick={() => onOpenTerminal(session, ts.tab_id, ts.is_jasna ? `Jasna-${ts.tab_id.slice(-4)}` : ts.tab_id)}
                            className="text-[11px] px-2 py-0.5 rounded bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 cursor-pointer font-medium"
                          >
                            终端接管
                          </button>
                        </div>
                      </div>
                      {!matchedTask && ts.last_lines && (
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

          {/* Bottom Row: Task History Table */}
          <div className="xl:col-span-12 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3.5 sm:p-5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="text-sm font-semibold">设备任务历史与状态记录 ({overview?.tasks.length || 0})</h3>
              <span className="text-xs text-slate-500">所有任务在远端独立 tmux 会话中执行，断线不中止 | 状态已持久化至本机</span>
            </div>

            {!overview?.tasks.length ? (
              <div className="text-xs text-slate-500 py-6 text-center">当前设备暂无 Jasna 任务记录</div>
            ) : (
              <div className="divide-y divide-slate-200 dark:divide-slate-800">
                {overview.tasks.map((t) => {
                  const sm = STAGE_LABELS[t.stage] || STAGE_LABELS.queued;
                  const isFocused = displayTask?.id === t.id;
                  const isRunning =
                    t.stage === 'queued' ||
                    t.stage === 'downloading' ||
                    t.stage === 'activating' ||
                    t.stage === 'processing' ||
                    t.stage === 'uploading';
                  return (
                    <div key={t.id} className="py-3 space-y-2 text-xs">
                      <div className="flex flex-wrap items-center justify-between gap-3">
                        <div className="space-y-1 min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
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
                              {t.input_source === 'url' ? 'URL 下载' : 'VM 本地'}
                            </span>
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
                            <span>开始: {formatTaskTime(t.started_at || t.created_at)}</span>
                            <span>
                              结束: {t.finished_at ? formatTaskTime(t.finished_at) : isRunning ? '--' : formatTaskTime(t.updated_at)}
                            </span>
                            <span className="text-emerald-400/90">
                              {isRunning ? '已耗时' : '总耗时'}: {formatTaskDuration(t.duration_sec)}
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
                          {!t.local_only && (
                            <button
                              onClick={() => onOpenTerminal(session, t.tab_id, `Jasna-${t.id.slice(-4)}`)}
                              className="px-2.5 py-1 rounded-lg bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer"
                            >
                              终端接管
                            </button>
                          )}
                          {t.tmux_alive && (
                            <button
                              onClick={() => handleCancelTask(t)}
                              className="px-2.5 py-1 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                            >
                              停止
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
                    处理日志与终端实时输出 ({logsTargetId || currentLogId})
                  </div>
                  {logsData && (
                    <div className="text-[11px] text-slate-400">
                      阶段: {logsData.stage || '-'} / 进度: {Math.round(logsData.progress)}%{' '}
                      {logsData.progress_text ? `/ ${logsData.progress_text}` : ''}
                    </div>
                  )}
                </div>
              </div>
              <div className="flex items-center gap-2">
                {logsData?.needs_confirm && (
                  <button
                    onClick={() => handleConfirmPrompt(logsTargetId || currentLogId, 'y')}
                    className="px-3 py-1 rounded-lg bg-amber-500 text-slate-950 text-xs font-semibold cursor-pointer"
                  >
                    发送 y 确认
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
                  onClick={() => fetchLogs(logsTargetId || currentLogId, false)}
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

      {/* Remote Video Picker Modal */}
      <RemoteVideoPickerModal
        open={videoPickerOpen}
        session={session}
        sessionExists={sessionExists}
        currentPath={inputPath}
        onSelect={(selectedPath) => {
          setInputPath(selectedPath);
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
    setSaving(true);
    try {
      await api.updateJasnaConfig({
        ...form,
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
              <label className="block font-semibold mb-1">最大并发任务数 (1-3)</label>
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
