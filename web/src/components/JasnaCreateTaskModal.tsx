import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowDown,
  ArrowUp,
  Bookmark,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  FolderOpen,
  ListOrdered,
  Loader2,
  Play,
  Plus,
  Save,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  JasnaConfig,
  JasnaConfigResponse,
  JasnaGPUStatus,
  JasnaOverview,
  JasnaTaskPreset,
  JasnaTaskStatus,
  SessionInfo,
  UploadMode,
} from '../types';
import { useToast } from './Toast';
import { RemoteVideoPickerModal } from './RemoteVideoPickerModal';
import {
  deriveStemFromPath,
  formatGPUOptionLabel,
  isMultiGPUCapableNode,
  JASNA_MODELS,
  normalizeUploadSuffix,
  UPLOAD_SUFFIX_PRESETS,
  validateUploadSuffix,
} from '../constants/jasna';

interface JasnaCreateTaskModalProps {
  open: boolean;
  session: string;
  sessionExists: boolean;
  selectedNode?: SessionInfo | null;
  gpus?: JasnaGPUStatus[];
  overview: JasnaOverview | null;
  cfgMeta: JasnaConfigResponse | null;
  initialPresetId?: string | null;
  initialGpuIndex?: string;
  activeTasks?: JasnaTaskStatus[];
  activeTaskCount: number;
  maxConcurrent: number;
  hasRunningTasks: boolean;
  onClose: () => void;
  onSubmitted: (task: JasnaTaskStatus) => void;
  onConfigUpdated: (updated: JasnaConfigResponse) => void;
  onRefreshOverview: () => void;
  onOpenConfig?: () => void;
}

function isValidNodePath(p: string): boolean {
  const s = p.trim();
  return s.startsWith('/') || s.startsWith('~/');
}

export const JasnaCreateTaskModal: React.FC<JasnaCreateTaskModalProps> = ({
  open,
  session,
  sessionExists,
  selectedNode,
  gpus,
  overview,
  cfgMeta,
  initialPresetId,
  initialGpuIndex,
  activeTasks = [],
  activeTaskCount,
  maxConcurrent,
  hasRunningTasks,
  onClose,
  onSubmitted,
  onConfigUpdated,
  onRefreshOverview,
  onOpenConfig,
}) => {
  const { pushToast } = useToast();
  const nodeDownloadDir =
    selectedNode?.download_dir ||
    (selectedNode?.work_dir ? `${selectedNode.work_dir.replace(/\/+$/, '')}/inputs` : '') ||
    '/content/jasna-inputs';
  const nodeWorkBase = selectedNode?.work_dir?.replace(/\/+$/, '') || '/content';
  const supportsDriveMount =
    selectedNode?.capabilities?.supports_drive_mount !== undefined
      ? selectedNode.capabilities.supports_drive_mount
      : !selectedNode?.provider || selectedNode.provider === 'colab';
  const supportsMultiGPU = isMultiGPUCapableNode(selectedNode);
  const nodeGPUs = useMemo(() => (supportsMultiGPU ? gpus || [] : []), [supportsMultiGPU, gpus]);
  const gpuActiveTaskCounts = useMemo(() => {
    const counts: Record<string, number> = {};
    for (const t of activeTasks) {
      const idx = (t.gpu_index || '0').trim() || '0';
      counts[idx] = (counts[idx] || 0) + 1;
    }
    return counts;
  }, [activeTasks]);

  // Task form state
  const [inputSource, setInputSource] = useState<'remote' | 'batch' | 'dir'>('remote');
  const [inputPath, setInputPath] = useState(`${nodeWorkBase}/input.mp4`);
  const [batchPaths, setBatchPaths] = useState<string[]>([]);
  const [batchManualInput, setBatchManualInput] = useState('');
  const [inputDir, setInputDir] = useState(nodeDownloadDir);
  const [outputDir, setOutputDir] = useState('');
  const [outputPath, setOutputPath] = useState('');
  const [outputFormat, setOutputFormat] = useState<'mp4' | 'mkv'>('mp4');

  const [model, setModel] = useState('ltx-undistilled');
  const [mode, setMode] = useState<'run' | 'trial'>('run');
  const [autoUpload, setAutoUpload] = useState(true);
  const [uploadMode, setUploadMode] = useState<UploadMode>('rclone');
  const [uploadSuffix, setUploadSuffix] = useState('.bin');
  const [driveDest, setDriveDest] = useState('gdrive:Jasna/output');
  const [localCopyDir, setLocalCopyDir] = useState('');
  const [gpuIndex, setGpuIndex] = useState('');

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

  // Preset management state
  const [selectedPresetId, setSelectedPresetId] = useState<string>('');
  const [presetNameInput, setPresetNameInput] = useState('');
  const [savingPreset, setSavingPreset] = useState(false);
  const [savingDefaultCfg, setSavingDefaultCfg] = useState(false);
  const hydratedRef = useRef(false);

  // Submission & helper state
  const [submitting, setSubmitting] = useState(false);
  const [testingUpload, setTestingUpload] = useState(false);
  const [videoPickerOpen, setVideoPickerOpen] = useState(false);
  const [videoPickerTarget, setVideoPickerTarget] = useState<
    'single-file' | 'batch-multi' | 'batch-append' | 'input-dir' | 'output-dir'
  >('single-file');

  const isActivated = Boolean(overview?.env.activated);
  const presets = cfgMeta?.config.task_presets || [];
  const uploadSuffixErr = useMemo(() => validateUploadSuffix(uploadSuffix), [uploadSuffix]);
  const effectiveUploadSuffix = useMemo(
    () => (uploadSuffixErr ? '' : normalizeUploadSuffix(uploadSuffix)),
    [uploadSuffix, uploadSuffixErr]
  );

  const applyPresetFields = useCallback(
    (p: JasnaTaskPreset) => {
      const nextMode: 'run' | 'trial' = !isActivated ? 'trial' : p.mode === 'trial' ? 'trial' : 'run';
      const nextSource: 'remote' | 'batch' | 'dir' =
        nextMode === 'trial'
          ? 'remote'
          : p.input_source === 'batch' || p.input_source === 'dir'
          ? p.input_source
          : 'remote';
      const rawUM = (p.upload_mode || 'rclone') as UploadMode;
      const nextUploadMode: UploadMode =
        rawUM === 'none' || rawUM === 'local_dir' || rawUM === 'drive_mount' || rawUM === 'rclone' ? rawUM : 'rclone';
      const fallbackDest =
        nextUploadMode === 'drive_mount'
          ? cfgMeta?.config.drive_mount_dir || '/content/drive/MyDrive/Jasna/output'
          : cfgMeta?.config.drive_dest || 'gdrive:Jasna/output';
      const nextModel = p.model || 'ltx-undistilled';
      const safeModel = nextMode === 'trial' && !nextModel.startsWith('ltx') ? 'ltx-undistilled' : nextModel;
      const nextCodec = p.codec === 'h264' || p.codec === 'av1' ? p.codec : 'hevc';
      const maxCQ = nextCodec === 'av1' ? 63 : 51;
      const nextCQ = p.cq && p.cq > 0 ? Math.min(maxCQ, Math.max(1, p.cq)) : 20;

      setMode(nextMode);
      setInputSource(nextSource);
      setInputDir(p.input_dir?.trim() || cfgMeta?.config.download_dir || nodeDownloadDir);
      setOutputDir(p.output_dir?.trim() || '');
      setModel(safeModel);
      setOutputFormat(p.output_format === 'mkv' ? 'mkv' : 'mp4');
      setCodec(nextCodec);
      setCq(nextCQ);
      setLtxFast(Boolean(p.ltx_fast));
      setLtxLargeCanvas(Boolean(p.ltx_large_canvas));
      setLtxOverlap(p.ltx_overlap || 17);
      setVaeEncoder(p.ltx_vae_encoder || 'auto');
      setVaeDecoder(p.ltx_vae_decoder || 'auto');
      setUpscale(p.upscale || 'none');
      setUpscaleHeight(p.upscale_height || 1080);
      setEncoderSettings(p.encoder_settings || '');
      setAutoUpload(nextUploadMode === 'none' ? false : (p.auto_upload ?? true));
      setUploadMode(nextUploadMode);
      setUploadSuffix(p.upload_suffix ?? '');
      setDriveDest(p.drive_dest || fallbackDest);
      setLocalCopyDir(p.local_copy_dir || cfgMeta?.config.local_copy_dir || '');
      setGpuIndex(supportsMultiGPU ? p.gpu_index || cfgMeta?.config.gpu_index || '' : '');
      setSelectedPresetId(p.id);
      setPresetNameInput(p.name);
    },
    [cfgMeta, isActivated, nodeDownloadDir, supportsMultiGPU]
  );

  const applyConfigDefaults = useCallback(
    (cfg: JasnaConfig) => {
      const nextMode: 'run' | 'trial' = !isActivated ? 'trial' : cfg.default_mode === 'trial' ? 'trial' : 'run';
      const nextSource: 'remote' | 'batch' | 'dir' =
        nextMode === 'trial'
          ? 'remote'
          : cfg.input_source === 'batch' || cfg.input_source === 'dir'
          ? cfg.input_source
          : 'remote';
    const rawUM = (cfg.upload_mode || 'rclone') as UploadMode;
    const nextUploadMode: UploadMode =
      rawUM === 'none' || rawUM === 'local_dir' || rawUM === 'drive_mount' || rawUM === 'rclone' ? rawUM : 'rclone';
    const nextModel = cfg.default_model || 'ltx-undistilled';
    const safeModel = nextMode === 'trial' && !nextModel.startsWith('ltx') ? 'ltx-undistilled' : nextModel;
    const nextCodec = cfg.codec === 'h264' || cfg.codec === 'av1' ? cfg.codec : 'hevc';
    const maxCQ = nextCodec === 'av1' ? 63 : 51;
    const nextCQ = cfg.cq && cfg.cq > 0 ? Math.min(maxCQ, Math.max(1, cfg.cq)) : 20;

    setMode(nextMode);
    setInputSource(nextSource);
    setInputDir(cfg.download_dir || nodeDownloadDir);
    setInputPath(`${nodeWorkBase}/input.mp4`);
    setOutputDir('');
    setModel(safeModel);
    setOutputFormat(cfg.output_format === 'mkv' ? 'mkv' : 'mp4');
    setCodec(nextCodec);
    setCq(nextCQ);
    setLtxFast(Boolean(cfg.ltx_fast));
    setLtxLargeCanvas(Boolean(cfg.ltx_large_canvas));
    setLtxOverlap(cfg.ltx_overlap || 17);
    setVaeEncoder(cfg.ltx_vae_encoder || 'auto');
    setVaeDecoder(cfg.ltx_vae_decoder || 'auto');
    setUpscale(cfg.upscale || 'none');
    setUpscaleHeight(cfg.upscale_height || 1080);
    setEncoderSettings(cfg.encoder_settings || '');
    setAutoUpload(nextUploadMode === 'none' ? false : cfg.auto_upload);
    setUploadMode(nextUploadMode);
    setUploadSuffix(cfg.upload_suffix ?? '.bin');
    setDriveDest(nextUploadMode === 'drive_mount' ? cfg.drive_mount_dir : cfg.drive_dest);
    setLocalCopyDir(cfg.local_copy_dir || '');
    setGpuIndex(supportsMultiGPU ? cfg.gpu_index || '' : '');
    setSelectedPresetId('');
    setPresetNameInput('');
    },
    [isActivated, nodeDownloadDir, nodeWorkBase, supportsMultiGPU]
  );

  useEffect(() => {
    if (!open) return;
    if (!isActivated) {
      if (mode !== 'trial') {
        setMode('trial');
      }
      if (!model.startsWith('ltx')) {
        setModel('ltx-undistilled');
      }
    }
    if (mode === 'trial' && inputSource !== 'remote') {
      setInputSource('remote');
    }
  }, [open, isActivated, mode, model, inputSource]);

  useEffect(() => {
    if (!open) {
      hydratedRef.current = false;
      return;
    }
    if (!cfgMeta || hydratedRef.current) return;
    hydratedRef.current = true;
    const presetGpu = initialGpuIndex?.trim() || '';
    if (initialPresetId) {
      const target = (cfgMeta.config.task_presets || []).find((p) => p.id === initialPresetId);
      if (target) {
        applyPresetFields(target);
        if (supportsMultiGPU && presetGpu) {
          setGpuIndex(presetGpu);
        } else if (!supportsMultiGPU) {
          setGpuIndex('');
        }
        return;
      }
    }
    applyConfigDefaults(cfgMeta.config);
    if (supportsMultiGPU && presetGpu) {
      setGpuIndex(presetGpu);
    } else if (!supportsMultiGPU) {
      setGpuIndex('');
    }
  }, [open, initialPresetId, initialGpuIndex, supportsMultiGPU, cfgMeta, applyPresetFields, applyConfigDefaults]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !videoPickerOpen) {
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, videoPickerOpen, onClose]);

  const previewOutputName = useMemo(() => {
    if (inputSource === 'batch') {
      const dir = outputDir.trim() || `${nodeWorkBase}/jasna-jobs/<task>/outputs`;
      return `${dir}/{original}-LTX.${outputFormat} (共 ${batchPaths.length} 部)`;
    }
    if (inputSource === 'dir') {
      const dir = outputDir.trim() || `${nodeWorkBase}/jasna-jobs/<task>/outputs`;
      return `${dir}/{original}-LTX.${outputFormat}`;
    }
    const custom = outputPath.trim();
    if (custom) {
      return custom.replace(/\\/g, '/').split('/').pop() || custom;
    }
    const stem = deriveStemFromPath(inputPath);
    return mode === 'trial' ? `${stem}-LTX-trial.${outputFormat}` : `${stem}-LTX.${outputFormat}`;
  }, [inputSource, batchPaths.length, outputDir, outputPath, inputPath, mode, outputFormat, nodeWorkBase]);

  if (!open) return null;

  const buildPresetFromForm = (id: string, name: string): JasnaTaskPreset => {
    const safeModel = mode === 'trial' && !model.startsWith('ltx') ? 'ltx-undistilled' : model;
    const maxCQ = codec === 'av1' ? 63 : 51;
    const safeCQ = Math.min(maxCQ, Math.max(1, cq || 20));
    return {
      id,
      name: name.trim(),
      mode,
      input_source: inputSource,
      input_dir: inputSource === 'dir' ? inputDir.trim() : '',
      output_dir: inputSource === 'dir' || inputSource === 'batch' ? outputDir.trim() : '',
      model: safeModel,
      output_format: outputFormat,
      codec,
      cq: safeCQ,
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
      upload_suffix: normalizeUploadSuffix(uploadSuffix),
      drive_dest: driveDest.trim(),
      local_copy_dir: localCopyDir.trim() || undefined,
      gpu_index: supportsMultiGPU
        ? gpuIndex.trim() || undefined
        : selectedPresetId
        ? presets.find((p) => p.id === selectedPresetId)?.gpu_index
        : undefined,
    };
  };

  const validatePresetDirs = (): string | null => {
    const trimIn = inputDir.trim();
    const trimOut = outputDir.trim();
    const normTrim = (s: string) => (s.length > 1 ? s.replace(/\/+$/, '') : s);
    if (inputSource === 'dir' && trimIn) {
      if (!isValidNodePath(trimIn) || normTrim(trimIn) === '/') {
        return '输入目录必须是以 / 或 ~/ 开头的有效节点路径且不能为根目录 /';
      }
    }
    if ((inputSource === 'dir' || inputSource === 'batch') && trimOut) {
      if (!isValidNodePath(trimOut) || normTrim(trimOut) === '/') {
        return '输出目录必须是以 / 或 ~/ 开头的有效节点路径且不能为根目录 /';
      }
    }
    if (inputSource === 'dir' && trimIn && trimOut && normTrim(trimIn) === normTrim(trimOut)) {
      return '输出目录不能与输入目录相同';
    }
    return null;
  };

  const persistPresetsList = async (
    nextPresets: JasnaTaskPreset[],
    nextSelectedId: string,
    nextSelectedName: string,
    toastTitle: string
  ) => {
    if (!cfgMeta) return;
    setSavingPreset(true);
    try {
      const updated = await api.updateJasnaConfig({
        ...cfgMeta.config,
        license_code: '',
        rclone_config: '',
        task_presets: nextPresets,
        clear_license_code: false,
        clear_rclone_config: false,
      });
      onConfigUpdated(updated);
      const savedList = updated.config.task_presets || [];
      let resolvedId = '';
      if (nextSelectedId) {
        if (savedList.some((p) => p.id === nextSelectedId)) {
          resolvedId = nextSelectedId;
        } else if (nextSelectedName) {
          const matched = [...savedList].reverse().find((p) => p.name === nextSelectedName.trim());
          resolvedId = matched?.id || '';
        }
      }
      setSelectedPresetId(resolvedId);
      pushToast({ type: 'success', title: toastTitle });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '保存预设失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSavingPreset(false);
    }
  };

  const handleSaveNewPreset = async () => {
    if (uploadSuffixErr) {
      pushToast({ type: 'error', title: '上传后缀格式无效', detail: uploadSuffixErr });
      return;
    }
    const dirErr = validatePresetDirs();
    if (dirErr) {
      pushToast({ type: 'error', title: '预设目录无效', detail: dirErr });
      return;
    }
    const name = presetNameInput.trim() || `${model} (${outputFormat})`;
    const id = `p_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
    const nextPresets = [...presets, buildPresetFromForm(id, name)];
    setPresetNameInput(name);
    await persistPresetsList(nextPresets, id, name, `已保存新预设「${name}」`);
  };

  const handleUpdateSelectedPreset = async () => {
    if (!selectedPresetId) return;
    if (uploadSuffixErr) {
      pushToast({ type: 'error', title: '上传后缀格式无效', detail: uploadSuffixErr });
      return;
    }
    const dirErr = validatePresetDirs();
    if (dirErr) {
      pushToast({ type: 'error', title: '预设目录无效', detail: dirErr });
      return;
    }
    const existing = presets.find((p) => p.id === selectedPresetId);
    const name = presetNameInput.trim() || existing?.name || `${model} (${outputFormat})`;
    const nextPresets = presets.map((p) =>
      p.id === selectedPresetId ? buildPresetFromForm(selectedPresetId, name) : p
    );
    setPresetNameInput(name);
    await persistPresetsList(nextPresets, selectedPresetId, name, `已更新预设「${name}」`);
  };

  const handleDeleteSelectedPreset = async () => {
    if (!selectedPresetId) return;
    const target = presets.find((p) => p.id === selectedPresetId);
    const nextPresets = presets.filter((p) => p.id !== selectedPresetId);
    setPresetNameInput('');
    await persistPresetsList(nextPresets, '', '', `已删除预设「${target?.name || selectedPresetId}」`);
  };

  const saveFormAsDefaults = async (showToast = false) => {
    if (!cfgMeta || uploadSuffixErr) {
      if (showToast && uploadSuffixErr) {
        pushToast({ type: 'error', title: '上传后缀格式无效', detail: uploadSuffixErr });
      }
      return;
    }
    const base = cfgMeta.config;
    const normUploadSuffix = normalizeUploadSuffix(uploadSuffix);
    if (showToast) setSavingDefaultCfg(true);
    try {
      const updated = await api.updateJasnaConfig({
        ...base,
        license_code: '',
        rclone_config: '',
        default_mode: !isActivated && !showToast ? base.default_mode : mode,
        input_source: mode === 'trial' && !showToast ? base.input_source : inputSource,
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
        task_presets: base.task_presets,
        clear_license_code: false,
        clear_rclone_config: false,
      });
      onConfigUpdated(updated);
      if (showToast) {
        pushToast({
          type: 'success',
          title: '已保存为默认任务参数',
          detail: 'VM 路径不保存，其余模型与编码参数下次打开自动复用',
        });
      }
    } catch (err) {
      if (showToast) {
        pushToast({
          type: 'error',
          title: '保存默认参数失败',
          detail: err instanceof Error ? err.message : String(err),
        });
      }
    } finally {
      if (showToast) setSavingDefaultCfg(false);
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

  const handleTestUpload = async () => {
    if (!session || !sessionExists) return;
    setTestingUpload(true);
    try {
      const trimmedDest = driveDest.trim();
      const res = await api.jasnaTestUpload(session, {
        upload_mode: uploadMode,
        drive_dest: uploadMode === 'rclone' ? trimmedDest : undefined,
        drive_mount_dir: uploadMode === 'drive_mount' ? trimmedDest : undefined,
        local_copy_dir: uploadMode === 'local_dir' ? localCopyDir.trim() : undefined,
      });
      if (res.ok) {
        onRefreshOverview();
      }
      pushToast({
        type: res.ok ? 'success' : 'error',
        title: res.ok ? '输出归档 / 上传通道就绪' : '输出通道未就绪',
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

  const handleSubmitTask = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!session || !sessionExists) return;
    if (!isActivated && mode !== 'trial') {
      pushToast({
        type: 'error',
        title: '当前设备尚未完成在线激活',
        detail: '未激活状态下禁止创建正式修复任务，仅允许创建试用测速 (trial)，请先在主界面完成在线激活',
      });
      return;
    }
    if (mode === 'trial' && inputSource !== 'remote') {
      pushToast({
        type: 'error',
        title: '试用测速仅支持单个视频',
        detail: '测试任务仅跑单个视频，不支持多视频队列或目录批处理',
      });
      return;
    }
    if (mode === 'run' && autoUpload && uploadSuffixErr) {
      pushToast({ type: 'error', title: '上传后缀格式无效', detail: uploadSuffixErr });
      return;
    }

    let payload: Parameters<typeof api.jasnaSubmitTask>[1];
    if (inputSource === 'batch') {
      const cleanList = batchPaths.map((p) => p.trim()).filter((p) => p.startsWith('/'));
      if (cleanList.length === 0) {
        pushToast({
          type: 'error',
          title: '多视频队列为空',
          detail: '请点击「多选 VM 视频」、「选择视频」或手动输入已在设备上的视频路径',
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
        encoder_settings: encoderSettings.trim(),
        auto_upload: mode === 'run' && uploadMode !== 'none' ? autoUpload : false,
        upload_mode: uploadMode,
        upload_suffix: normalizeUploadSuffix(uploadSuffix),
        drive_dest: driveDest.trim() || undefined,
        local_copy_dir: localCopyDir.trim() || undefined,
        gpu_index: supportsMultiGPU ? gpuIndex.trim() || undefined : undefined,
      };
    } else if (inputSource === 'dir') {
      const cleanDir = inputDir.trim();
      if (!cleanDir || !isValidNodePath(cleanDir)) {
        pushToast({
          type: 'error',
          title: '请选择或输入有效节点目录路径',
          detail: '目录路径必须以 / 或 ~/ 开头，例如 /content/jasna-inputs 或 ~/jasna-work/inputs',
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
        encoder_settings: encoderSettings.trim(),
        auto_upload: mode === 'run' && uploadMode !== 'none' ? autoUpload : false,
        upload_mode: uploadMode,
        upload_suffix: normalizeUploadSuffix(uploadSuffix),
        drive_dest: driveDest.trim() || undefined,
        local_copy_dir: localCopyDir.trim() || undefined,
        gpu_index: supportsMultiGPU ? gpuIndex.trim() || undefined : undefined,
      };
    } else {
      const cleanInputPath = inputPath.trim();
      if (!cleanInputPath || !isValidNodePath(cleanInputPath)) {
        pushToast({
          type: 'error',
          title: '请先选择节点上的视频',
          detail: '路径必须以 / 或 ~/ 开头，可通过「文件管理」上传或「批量下载」保存到指定目录',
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
        encoder_settings: encoderSettings.trim(),
        auto_upload: mode === 'run' && uploadMode !== 'none' ? autoUpload : false,
        upload_mode: uploadMode,
        upload_suffix: normalizeUploadSuffix(uploadSuffix),
        drive_dest: driveDest.trim() || undefined,
        local_copy_dir: localCopyDir.trim() || undefined,
        gpu_index: supportsMultiGPU ? gpuIndex.trim() || undefined : undefined,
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
          detail: `${countText ? countText + ' | ' : ''}当前不占用并发槽位，前序任务完成后自动顺位启动，也可拖拽调整顺序`,
        });
      } else {
        pushToast({
          type: 'success',
          title: `已发布任务 ${res.task.model_label}`,
          detail: `${countText ? countText + ' | ' : ''}持久化会话 ${res.task.tmux_session} 已在后台运行`,
        });
      }
      await saveFormAsDefaults(false);
      onSubmitted(res.task);
      onClose();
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

  return (
    <>
      <div
        className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-2 sm:p-4"
        onClick={(e) => {
          if (e.target === e.currentTarget && !videoPickerOpen) onClose();
        }}
      >
        <form
          onSubmit={handleSubmitTask}
          className="w-full max-w-3xl max-h-[92dvh] rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 flex flex-col shadow-2xl overflow-hidden"
        >
          {/* Modal Header */}
          <div className="px-4 sm:px-5 py-3.5 border-b border-slate-200 dark:border-slate-800 flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-base font-bold">新建 Jasna 视频任务</h3>
              <span
                className={`text-[11px] px-2 py-0.5 rounded-full font-mono font-semibold border ${
                  activeTaskCount >= maxConcurrent
                    ? 'border-amber-500/40 bg-amber-500/15 text-amber-400'
                    : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'
                }`}
              >
                并发 {activeTaskCount}/{maxConcurrent}
              </span>
            </div>

            <div className="flex items-center gap-2">
              <div className="flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-950 p-1 text-xs">
                <button
                  type="button"
                  disabled={!isActivated}
                  title={!isActivated ? '当前设备尚未完成在线激活，请先在主界面激活后再创建正式修复任务' : undefined}
                  onClick={() => {
                    if (isActivated) setMode('run');
                  }}
                  className={`px-2.5 py-1 rounded-lg font-medium ${
                    mode === 'run' ? 'bg-emerald-500 text-slate-950' : 'text-slate-500'
                  } disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer`}
                >
                  正式修复
                </button>
                <button
                  type="button"
                  onClick={() => {
                    setMode('trial');
                    setInputSource('remote');
                    if (!model.startsWith('ltx')) {
                      setModel('ltx-undistilled');
                    }
                  }}
                  className={`px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                    mode === 'trial' ? 'bg-amber-500 text-slate-950' : 'text-slate-500'
                  }`}
                >
                  试用测速 (trial)
                </button>
              </div>
              <button
                type="button"
                onClick={onClose}
                className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                title="关闭"
              >
                <X className="w-4 h-4" />
              </button>
            </div>
          </div>

          {/* Scrollable Body */}
          <div className="flex-1 overflow-y-auto p-4 sm:p-5 space-y-4">
            {!isActivated && (
              <div className="rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-2 text-xs text-amber-300 leading-relaxed">
                当前设备尚未完成在线激活，未激活状态下仅允许创建「试用测速 (trial)」任务；如需「正式修复」，请先在主界面完成在线激活。
              </div>
            )}
            {/* Presets Bar */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                <span className="font-semibold flex items-center gap-1.5 text-slate-300">
                  <Bookmark className="w-3.5 h-3.5 text-amber-400" />
                  任务预设（保存模式、目录、模型、编码与上传参数，不含单次视频文件）
                </span>
                <button
                  type="button"
                  onClick={() => void saveFormAsDefaults(true)}
                  disabled={savingDefaultCfg || !cfgMeta}
                  className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-400 hover:text-slate-200 disabled:opacity-40 cursor-pointer"
                >
                  {savingDefaultCfg ? (
                    <Loader2 className="w-3 h-3 animate-spin" />
                  ) : (
                    <Save className="w-3 h-3 text-sky-400" />
                  )}
                  设为默认参数
                </button>
              </div>

              {presets.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                  {presets.map((p) => {
                    const active = selectedPresetId === p.id;
                    const tooltipParts = [
                      p.input_dir ? `输入目录: ${p.input_dir}` : '',
                      p.output_dir ? `输出目录: ${p.output_dir}` : '',
                      p.drive_dest ? `上传目录: ${p.drive_dest}` : '',
                    ].filter(Boolean);
                    return (
                      <button
                        key={p.id}
                        type="button"
                        onClick={() => applyPresetFields(p)}
                        title={tooltipParts.length > 0 ? tooltipParts.join(' | ') : undefined}
                        className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border text-xs cursor-pointer transition-colors ${
                          active
                            ? 'border-amber-500/60 bg-amber-500/20 text-amber-300 font-semibold'
                            : 'border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 text-slate-300 hover:border-amber-500/40'
                        }`}
                      >
                        <span>{p.name}</span>
                        <span className="text-[10px] font-mono text-slate-400">
                          {p.model} · .{p.output_format}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}

              <div className="flex flex-wrap items-center gap-2 text-xs">
                <input
                  value={presetNameInput}
                  onChange={(e) => setPresetNameInput(e.target.value)}
                  placeholder="输入预设名称（如：G4 高画质 + .zip）"
                  className="flex-1 min-w-[180px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs"
                />
                <button
                  type="button"
                  disabled={savingPreset || !cfgMeta}
                  onClick={() => void handleSaveNewPreset()}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-amber-500/20 text-amber-300 hover:bg-amber-500/30 border border-amber-500/30 text-xs font-medium disabled:opacity-40 cursor-pointer"
                >
                  {savingPreset ? <Loader2 className="w-3 h-3 animate-spin" /> : <Plus className="w-3.5 h-3.5" />}
                  保存为新预设
                </button>
                {selectedPresetId && (
                  <>
                    <button
                      type="button"
                      disabled={savingPreset || !cfgMeta}
                      onClick={() => void handleUpdateSelectedPreset()}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-sky-500/15 text-sky-400 hover:bg-sky-500/25 border border-sky-500/30 text-xs font-medium disabled:opacity-40 cursor-pointer"
                    >
                      <CheckCircle2 className="w-3.5 h-3.5" /> 更新此预设
                    </button>
                    <button
                      type="button"
                      disabled={savingPreset || !cfgMeta}
                      onClick={() => void handleDeleteSelectedPreset()}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 border border-rose-500/30 text-xs font-medium disabled:opacity-40 cursor-pointer"
                    >
                      <Trash2 className="w-3.5 h-3.5" /> 删除
                    </button>
                  </>
                )}
              </div>
            </div>

            {/* Video Source Selector (Single, Sequential Batch, or Directory Batch) */}
            <div className="space-y-2">
              <div className="flex flex-wrap items-center gap-1.5 text-xs">
                {(
                  [
                    { key: 'remote', label: '单视频' },
                    { key: 'batch', label: `多视频队列${batchPaths.length > 0 ? ` (${batchPaths.length})` : ''}` },
                    { key: 'dir', label: '目录批处理' },
                  ] as const
                ).map((tab) => {
                  const tabDisabled = mode === 'trial' && tab.key !== 'remote';
                  return (
                    <button
                      key={tab.key}
                      type="button"
                      disabled={tabDisabled}
                      title={tabDisabled ? '试用测速模式仅支持单个视频' : undefined}
                      onClick={() => {
                        if (tabDisabled) return;
                        setInputSource(tab.key);
                      }}
                      className={`px-2.5 py-1 rounded-lg border ${
                        inputSource === tab.key
                          ? 'border-amber-500/50 bg-amber-500/15 text-amber-400 font-medium'
                          : 'border-slate-300 dark:border-slate-700 text-slate-500 hover:text-slate-300'
                      } disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer`}
                    >
                      {tab.label}
                    </button>
                  );
                })}
              </div>
              {mode === 'trial' && (
                <p className="text-[11px] text-amber-400/90">
                  试用测速模式 (trial) 仅支持单个视频，不支持多视频队列或目录批处理。
                </p>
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
                    仅选择已在 Colab VM 上的视频（可通过「文件管理」上传或「批量下载」保存到指定目录）
                  </p>
                </div>
              )}

              {inputSource === 'batch' && (
                <div className="space-y-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-[11px] text-slate-400">
                      按顺序在单个任务槽位依次修复 VM 视频并逐部上传（支持断点续传）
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
                    <div className="max-h-36 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/80 rounded-lg border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 px-2.5">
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
                    <div className="py-3 px-3 text-center text-[11px] text-slate-500 border border-slate-200 dark:border-slate-800 bg-white/60 dark:bg-slate-900/40 rounded-lg">
                      暂无队列视频（仅支持已在 VM 上的视频），请点击「多选 VM 视频」或「选择视频」加入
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
            </div>

            {/* Model / Output Format / Auto Upload */}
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
                      {onOpenConfig && (
                        <button
                          type="button"
                          onClick={onOpenConfig}
                          className="text-[11px] px-2 py-0.5 rounded border border-amber-500/40 text-amber-400 hover:bg-amber-500/15 cursor-pointer"
                        >
                          配置 Drive / rclone
                        </button>
                      )}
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
                          autoUpload ? 'bg-emerald-500/15 text-emerald-500' : 'bg-slate-700/30 text-slate-400'
                        }`}
                      >
                        {autoUpload ? '已启用' : '未启用'}
                      </button>
                    </>
                  )}
                </div>
              </div>

              {supportsMultiGPU && nodeGPUs.length > 1 && (
                <div className="py-3 space-y-1.5">
                  <div className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2 sm:gap-3">
                    <div className="min-w-0">
                      <div className="text-xs font-medium text-slate-500">CUDA GPU 选择</div>
                      <div className="text-[11px] text-slate-400">
                        检测到 {nodeGPUs.length} 张 GPU（单任务使用单卡，多任务可分别分配不同卡并行）
                      </div>
                    </div>
                    <select
                      value={gpuIndex}
                      onChange={(e) => setGpuIndex(e.target.value)}
                      className="w-full sm:w-auto sm:min-w-[290px] max-w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 text-xs font-mono"
                    >
                      <option value="">自动选择空闲 GPU（按任务数与剩余显存自动分配）</option>
                      {nodeGPUs.map((g, idx) => {
                        const val = String(g.index ?? idx);
                        const busyCnt = gpuActiveTaskCounts[val] || 0;
                        return (
                          <option key={val} value={val}>
                            {formatGPUOptionLabel(g, idx, busyCnt)}
                          </option>
                        );
                      })}
                    </select>
                  </div>
                  {gpuIndex.trim() !== '' && (gpuActiveTaskCounts[gpuIndex.trim()] || 0) > 0 && (
                    <div className="text-[11px] text-amber-400">
                      提示：GPU #{gpuIndex.trim()} 当前已有 {gpuActiveTaskCounts[gpuIndex.trim()]} 个运行中任务，请注意显存余量或改为「自动选择空闲 GPU」。
                    </div>
                  )}
                </div>
              )}
            </div>

            {autoUpload && mode === 'run' && (
              <div className="space-y-2">
                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                  <select
                    value={uploadMode}
                    onChange={(e) => {
                      const nextMode = e.target.value as UploadMode;
                      setUploadMode(nextMode);
                      if (nextMode === 'drive_mount' || nextMode === 'rclone') {
                        setDriveDest(
                          nextMode === 'drive_mount'
                            ? cfgMeta?.config.drive_mount_dir || '/content/drive/MyDrive/Jasna/output'
                            : cfgMeta?.config.drive_dest || 'gdrive:Jasna/output'
                        );
                      }
                    }}
                    className="rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs"
                  >
                    <option value="none">不自动上传（仅保留输出文件）</option>
                    <option value="local_dir">本地目录归档 (local_dir)</option>
                    <option value="rclone">rclone 无头上传</option>
                    {(supportsDriveMount || uploadMode === 'drive_mount') && (
                      <option value="drive_mount">/content/drive 挂载拷贝</option>
                    )}
                  </select>
                  {uploadMode === 'local_dir' ? (
                    <input
                      value={localCopyDir}
                      onChange={(e) => setLocalCopyDir(e.target.value)}
                      placeholder="~/jasna-archive 或 /mnt/nas/output"
                      className="sm:col-span-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                    />
                  ) : uploadMode === 'none' ? (
                    <div className="sm:col-span-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-2 text-xs text-slate-400">
                      导出视频将保留在任务工作目录，跳过远端上传
                    </div>
                  ) : (
                    <input
                      value={driveDest}
                      onChange={(e) => setDriveDest(e.target.value)}
                      placeholder={uploadMode === 'drive_mount' ? '/content/drive/MyDrive/Jasna/output' : 'gdrive:Jasna/output'}
                      className="sm:col-span-2 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                    />
                  )}
                </div>
                {((uploadMode === 'rclone' && !overview?.env.rclone_configured) ||
                  (uploadMode === 'drive_mount' && !overview?.env.drive_mounted)) && (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-[11px] text-amber-300">
                    <span>
                      {uploadMode === 'rclone'
                        ? '当前设备尚未检测到 rclone.conf；请先点击「配置 Drive / rclone」填入并同步测试。'
                        : '当前设备尚未挂载 /content/drive；请在 Colab 网页运行 drive.mount(\'/content/drive\') 或切换为 rclone 无头模式。'}
                    </span>
                    {onOpenConfig && (
                      <button
                        type="button"
                        onClick={onOpenConfig}
                        className="px-2 py-0.5 rounded-lg bg-amber-500 text-slate-950 font-semibold shrink-0 cursor-pointer"
                      >
                        去配置
                      </button>
                    )}
                  </div>
                )}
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
                      onChange={(e) => {
                        const nextCodec = e.target.value;
                        setCodec(nextCodec);
                        if (nextCodec !== 'av1' && cq > 51) {
                          setCq(51);
                        }
                      }}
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
                      onChange={(e) => {
                        const rawVal = Number(e.target.value);
                        const maxCQ = codec === 'av1' ? 63 : 51;
                        if (!Number.isFinite(rawVal) || rawVal <= 0) {
                          setCq(20);
                        } else {
                          setCq(Math.min(maxCQ, Math.max(1, Math.round(rawVal))));
                        }
                      }}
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
          </div>

          {/* Modal Footer */}
          <div className="px-4 sm:px-5 py-3.5 border-t border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 flex items-center justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2.5 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={submitting || !overview?.env.jasna_installed || (!isActivated && mode !== 'trial')}
              className={`inline-flex items-center justify-center gap-2 px-5 py-2.5 rounded-xl text-slate-950 text-xs sm:text-sm font-bold disabled:opacity-40 cursor-pointer ${
                hasRunningTasks ? 'bg-amber-500 hover:bg-amber-400' : 'bg-emerald-500 hover:bg-emerald-400'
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
                ? '请先一键部署 Jasna LTX'
                : !isActivated && mode !== 'trial'
                ? '请先在主界面完成在线激活'
                : hasRunningTasks
                ? '加入等待队列（不占用并发槽位）'
                : `发布 ${mode === 'trial' ? '试用测速' : '视频修复'} 任务`}
            </button>
          </div>
        </form>
      </div>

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
            ? outputDir || inputDir || nodeWorkBase
            : videoPickerTarget === 'batch-multi' || videoPickerTarget === 'batch-append'
            ? batchPaths[batchPaths.length - 1] || inputDir || nodeWorkBase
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
    </>
  );
};
