import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  Bookmark,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Cpu,
  FolderOpen,
  Globe,
  HardDrive,
  ListOrdered,
  Loader2,
  Network,
  Play,
  Plus,
  Save,
  Server,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  DispatchMode,
  DispatchPolicy,
  JasnaConfig,
  JasnaConfigResponse,
  JasnaGPUStatus,
  JasnaOverview,
  JasnaTaskPreset,
  JasnaTaskStatus,
  ManagedTask,
  NodeScheduleCandidate,
  PublishTasksRequest,
  SessionInfo,
  SplitMode,
  TaskInputItem,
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
  allSessions?: SessionInfo[];
  nodeCandidates?: NodeScheduleCandidate[];
  gpus?: JasnaGPUStatus[];
  overview: JasnaOverview | null;
  cfgMeta: JasnaConfigResponse | null;
  initialPresetId?: string | null;
  initialGpuIndex?: string;
  initialCloneTask?: ManagedTask | null;
  editTask?: ManagedTask | null;
  activeTasks?: JasnaTaskStatus[];
  activeTaskCount: number;
  maxConcurrent: number;
  hasRunningTasks: boolean;
  onClose: () => void;
  onSubmitted?: (task: JasnaTaskStatus) => void;
  onPublished?: (tasks: ManagedTask[]) => void;
  onConfigUpdated: (updated: JasnaConfigResponse) => void;
  onRefreshOverview: () => void;
  onOpenConfig?: () => void;
}

type PublishInputTab = 'url' | 'rclone' | 'shared_path' | 'remote' | 'batch' | 'dir';

function isValidNodePath(p: string): boolean {
  const s = p.trim();
  return s.startsWith('/') || s.startsWith('~/');
}

function parseUrlLines(rawText: string): TaskInputItem[] {
  const lines = rawText.split(/\r?\n/);
  const items: TaskInputItem[] = [];
  for (const rawLine of lines) {
    const line = rawLine.trim();
    if (!line || line.startsWith('#')) continue;
    const pipeIdx = line.indexOf('|');
    if (pipeIdx >= 0) {
      const url = line.slice(0, pipeIdx).trim();
      const fileName = line.slice(pipeIdx + 1).trim();
      if (url) items.push({ source: 'url', url, file_name: fileName || undefined });
    } else {
      items.push({ source: 'url', url: line });
    }
  }
  return items;
}

function parsePlainLines(rawText: string, source: 'rclone' | 'shared_path'): TaskInputItem[] {
  return rawText
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter((s) => Boolean(s) && !s.startsWith('#'))
    .map((line) => (source === 'rclone' ? { source: 'rclone', rclone_path: line } : { source: 'shared_path', path: line }));
}

export const JasnaCreateTaskModal: React.FC<JasnaCreateTaskModalProps> = ({
  open,
  session,
  sessionExists,
  selectedNode,
  allSessions = [],
  nodeCandidates = [],
  gpus,
  overview: _overview,
  cfgMeta,
  initialPresetId,
  initialGpuIndex,
  initialCloneTask,
  editTask,
  activeTasks = [],
  onClose,
  onPublished,
  onConfigUpdated,
  onRefreshOverview,
  onOpenConfig,
}) => {
  const { pushToast } = useToast();
  const isEditing = Boolean(editTask);

  // Dispatch policy state
  const [dispatchMode, setDispatchMode] = useState<DispatchMode>('auto');
  const [targetNode, setTargetNode] = useState<string>(session || '');
  const [candidateNodes, setCandidateNodes] = useState<string[]>([]);
  const [allowAutoReassign, setAllowAutoReassign] = useState(true);
  const [splitMode, setSplitMode] = useState<SplitMode>('split');
  const [cleanupStagedInput, setCleanupStagedInput] = useState(true);

  const effectiveTargetSessionKey = dispatchMode === 'pinned' && targetNode ? targetNode : session;
  const effectiveTargetNodeObj = useMemo(() => {
    const found = allSessions.find((s) => (s.key || s.name) === effectiveTargetSessionKey);
    return found || selectedNode || null;
  }, [allSessions, effectiveTargetSessionKey, selectedNode]);

  const effectiveCandidateObj = useMemo(
    () => nodeCandidates.find((c) => c.node_key === effectiveTargetSessionKey) || null,
    [nodeCandidates, effectiveTargetSessionKey]
  );

  const nodeDownloadDir =
    effectiveTargetNodeObj?.download_dir ||
    (effectiveTargetNodeObj?.work_dir ? `${effectiveTargetNodeObj.work_dir.replace(/\/+$/, '')}/inputs` : '') ||
    '/content/jasna-inputs';
  const nodeWorkBase = effectiveTargetNodeObj?.work_dir?.replace(/\/+$/, '') || '/content';
  const supportsDriveMount =
    effectiveTargetNodeObj?.capabilities?.supports_drive_mount !== undefined
      ? effectiveTargetNodeObj.capabilities.supports_drive_mount
      : !effectiveTargetNodeObj?.provider || effectiveTargetNodeObj.provider === 'colab';
  const supportsMultiGPU = isMultiGPUCapableNode(effectiveTargetNodeObj);
  const nodeGPUs = useMemo(() => {
    if (!supportsMultiGPU) return [];
    if (effectiveCandidateObj?.gpus && effectiveCandidateObj.gpus.length > 0) {
      return effectiveCandidateObj.gpus;
    }
    return gpus || [];
  }, [supportsMultiGPU, effectiveCandidateObj, gpus]);

  const gpuActiveTaskCounts = useMemo(() => {
    const counts: Record<string, number> = {};
    for (const t of activeTasks) {
      const idx = (t.gpu_index || '0').trim() || '0';
      counts[idx] = (counts[idx] || 0) + 1;
    }
    return counts;
  }, [activeTasks]);

  // Task form state
  const [taskTitle, setTaskTitle] = useState('');
  const [inputSource, setInputSource] = useState<PublishInputTab>('url');
  const [urlLinesText, setUrlLinesText] = useState('');
  const [rcloneLinesText, setRcloneLinesText] = useState('');
  const [sharedPathLinesText, setSharedPathLinesText] = useState('');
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

  const presets = cfgMeta?.config.task_presets || [];
  const uploadSuffixErr = useMemo(() => validateUploadSuffix(uploadSuffix), [uploadSuffix]);
  const effectiveUploadSuffix = useMemo(
    () => (uploadSuffixErr ? '' : normalizeUploadSuffix(uploadSuffix)),
    [uploadSuffix, uploadSuffixErr]
  );

  // Scoped node readiness feedback
  const scopedCandidates = useMemo(() => {
    if (dispatchMode === 'pinned') {
      return nodeCandidates.filter((n) => n.node_key === targetNode);
    }
    if (dispatchMode === 'pool') {
      const set = new Set(candidateNodes);
      return nodeCandidates.filter((n) => set.has(n.node_key));
    }
    return nodeCandidates;
  }, [dispatchMode, targetNode, candidateNodes, nodeCandidates]);

  const readyCount = useMemo(
    () =>
      scopedCandidates.filter((n) =>
        mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run
      ).length,
    [scopedCandidates, mode]
  );

  const freeSlotsInScope = useMemo(
    () =>
      scopedCandidates
        .filter((n) => (mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run))
        .reduce((acc, n) => acc + n.free_slots, 0),
    [scopedCandidates, mode]
  );

  const parsedMultiItems = useMemo(() => {
    if (inputSource === 'url') return parseUrlLines(urlLinesText);
    if (inputSource === 'rclone') return parsePlainLines(rcloneLinesText, 'rclone');
    if (inputSource === 'shared_path') return parsePlainLines(sharedPathLinesText, 'shared_path');
    if (inputSource === 'batch') {
      return batchPaths
        .map((p) => p.trim())
        .filter((p) => isValidNodePath(p))
        .map((p): TaskInputItem => ({ source: 'remote', path: p }));
    }
    return [];
  }, [inputSource, urlLinesText, rcloneLinesText, sharedPathLinesText, batchPaths]);

  const applyPresetFields = useCallback(
    (p: JasnaTaskPreset) => {
      const nextMode: 'run' | 'trial' = p.mode === 'trial' ? 'trial' : 'run';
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
      if (dispatchMode === 'pinned' && (p.input_source === 'remote' || p.input_source === 'batch' || p.input_source === 'dir')) {
        setInputSource(p.input_source);
      }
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
      setAutoUpload(nextUploadMode === 'none' ? false : p.auto_upload ?? true);
      setUploadMode(nextUploadMode);
      setUploadSuffix(p.upload_suffix ?? '');
      setDriveDest(p.drive_dest || fallbackDest);
      setLocalCopyDir(p.local_copy_dir || cfgMeta?.config.local_copy_dir || '');
      setGpuIndex(supportsMultiGPU ? p.gpu_index || cfgMeta?.config.gpu_index || '' : '');
      setSelectedPresetId(p.id);
      setPresetNameInput(p.name);
    },
    [cfgMeta, dispatchMode, nodeDownloadDir, supportsMultiGPU]
  );

  const hydrateFromManagedTask = useCallback(
    (mt: ManagedTask, forEdit: boolean) => {
      setTaskTitle(forEdit ? mt.title : `${mt.title} (副本)`);
      setDispatchMode(mt.dispatch.mode || 'auto');
      setTargetNode(mt.dispatch.target_node || session || nodeCandidates[0]?.node_key || '');
      setCandidateNodes(mt.dispatch.candidate_nodes || []);
      setAllowAutoReassign(mt.dispatch.allow_auto_reassign ?? true);
      setCleanupStagedInput(mt.spec.cleanup_staged_input ?? true);
      setSplitMode(mt.input_source === 'batch' ? 'single_batch' : 'split');

      // Populate inputs
      setUrlLinesText('');
      setRcloneLinesText('');
      setSharedPathLinesText('');
      setBatchPaths([]);
      if (mt.input_source === 'url') {
        setInputSource('url');
        if (mt.input_item?.url) {
          setUrlLinesText(
            mt.input_item.file_name ? `${mt.input_item.url} | ${mt.input_item.file_name}` : mt.input_item.url
          );
        }
      } else if (mt.input_source === 'rclone') {
        setInputSource('rclone');
        setRcloneLinesText(mt.input_item?.rclone_path || '');
      } else if (mt.input_source === 'shared_path') {
        setInputSource('shared_path');
        setSharedPathLinesText(mt.input_item?.path || '');
      } else if (mt.input_source === 'dir') {
        setInputSource('dir');
        setInputDir(mt.input_dir || nodeDownloadDir);
      } else if (mt.input_source === 'batch') {
        const firstSrc = mt.input_items?.[0]?.source || 'remote';
        if (firstSrc === 'url') {
          setInputSource('url');
          setUrlLinesText(
            (mt.input_items || [])
              .map((it) => (it.file_name ? `${it.url || ''} | ${it.file_name}` : it.url || ''))
              .filter(Boolean)
              .join('\n')
          );
        } else if (firstSrc === 'rclone') {
          setInputSource('rclone');
          setRcloneLinesText((mt.input_items || []).map((it) => it.rclone_path || '').filter(Boolean).join('\n'));
        } else if (firstSrc === 'shared_path') {
          setInputSource('shared_path');
          setSharedPathLinesText((mt.input_items || []).map((it) => it.path || '').filter(Boolean).join('\n'));
        } else {
          setInputSource('batch');
          setBatchPaths((mt.input_items || []).map((it) => it.path || '').filter(Boolean));
        }
      } else {
        setInputSource('remote');
        setInputPath(mt.input_item?.path || `${nodeWorkBase}/input.mp4`);
      }

      setMode(mt.spec.mode || 'run');
      setModel(mt.spec.model || 'ltx-undistilled');
      setOutputFormat(mt.spec.output_format === 'mkv' ? 'mkv' : 'mp4');
      setCodec(mt.spec.codec || 'hevc');
      setCq(mt.spec.cq || 20);
      setLtxFast(Boolean(mt.spec.ltx_fast));
      setLtxLargeCanvas(Boolean(mt.spec.ltx_large_canvas));
      setLtxOverlap(mt.spec.ltx_overlap || 17);
      setVaeEncoder(mt.spec.ltx_vae_encoder || 'auto');
      setVaeDecoder(mt.spec.ltx_vae_decoder || 'auto');
      setUpscale(mt.spec.upscale || 'none');
      setUpscaleHeight(mt.spec.upscale_height || 1080);
      setEncoderSettings(mt.spec.encoder_settings || '');
      setAutoUpload(Boolean(mt.spec.auto_upload));
      setUploadMode((mt.spec.upload_mode || 'rclone') as UploadMode);
      setUploadSuffix(mt.spec.upload_suffix ?? '');
      setDriveDest(mt.spec.drive_dest || 'gdrive:Jasna/output');
      setLocalCopyDir(mt.spec.local_copy_dir || '');
      setOutputDir(mt.spec.output_dir || '');
      setOutputPath(mt.spec.output_path || '');
      setGpuIndex(mt.dispatch.target_gpu || mt.spec.gpu_index || '');
      setSelectedPresetId('');
      setPresetNameInput('');
    },
    [session, nodeCandidates, nodeDownloadDir, nodeWorkBase]
  );

  const applyConfigDefaults = useCallback(
    (cfg: JasnaConfig) => {
      const nextMode: 'run' | 'trial' = cfg.default_mode === 'trial' ? 'trial' : 'run';
      const rawUM = (cfg.upload_mode || 'rclone') as UploadMode;
      const nextUploadMode: UploadMode =
        rawUM === 'none' || rawUM === 'local_dir' || rawUM === 'drive_mount' || rawUM === 'rclone' ? rawUM : 'rclone';
      const nextModel = cfg.default_model || 'ltx-undistilled';
      const safeModel = nextMode === 'trial' && !nextModel.startsWith('ltx') ? 'ltx-undistilled' : nextModel;
      const nextCodec = cfg.codec === 'h264' || cfg.codec === 'av1' ? cfg.codec : 'hevc';
      const maxCQ = nextCodec === 'av1' ? 63 : 51;
      const nextCQ = cfg.cq && cfg.cq > 0 ? Math.min(maxCQ, Math.max(1, cfg.cq)) : 20;

      const defDispatch: DispatchMode =
        cfg.default_dispatch_mode === 'pool' || cfg.default_dispatch_mode === 'pinned'
          ? cfg.default_dispatch_mode
          : 'auto';
      setDispatchMode(defDispatch);
      setSplitMode(cfg.default_split_mode === 'single_batch' ? 'single_batch' : 'split');
      setCleanupStagedInput(cfg.cleanup_staged_input ?? true);
      setAllowAutoReassign(true);
      setTargetNode(session || nodeCandidates[0]?.node_key || '');
      setCandidateNodes(nodeCandidates.map((n) => n.node_key));
      setTaskTitle('');
      setUrlLinesText('');
      setRcloneLinesText('');
      setSharedPathLinesText('');
      setBatchPaths([]);
      setInputSource(defDispatch === 'pinned' ? 'remote' : 'url');

      setMode(nextMode);
      setInputDir(cfg.download_dir || nodeDownloadDir);
      setInputPath(`${nodeWorkBase}/input.mp4`);
      setOutputDir('');
      setOutputPath('');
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
    [nodeDownloadDir, nodeWorkBase, supportsMultiGPU, session, nodeCandidates]
  );

  // Enforce pinned-only inputs when switching away from pinned
  useEffect(() => {
    if (dispatchMode !== 'pinned' && (inputSource === 'remote' || inputSource === 'batch' || inputSource === 'dir')) {
      setInputSource('url');
    }
  }, [dispatchMode, inputSource]);

  useEffect(() => {
    if (!open) return;
    if (mode === 'trial' && (inputSource === 'batch' || inputSource === 'dir')) {
      setInputSource(dispatchMode === 'pinned' ? 'remote' : 'url');
    }
  }, [open, mode, inputSource, dispatchMode]);

  useEffect(() => {
    if (!open) {
      hydratedRef.current = false;
      return;
    }
    if (!cfgMeta || hydratedRef.current) return;
    hydratedRef.current = true;

    if (editTask) {
      hydrateFromManagedTask(editTask, true);
      return;
    }
    if (initialCloneTask) {
      hydrateFromManagedTask(initialCloneTask, false);
      return;
    }

    const presetGpu = initialGpuIndex?.trim() || '';
    if (initialPresetId) {
      const target = (cfgMeta.config.task_presets || []).find((p) => p.id === initialPresetId);
      if (target) {
        applyConfigDefaults(cfgMeta.config);
        applyPresetFields(target);
        if (supportsMultiGPU && presetGpu) {
          setGpuIndex(presetGpu);
        }
        return;
      }
    }
    applyConfigDefaults(cfgMeta.config);
    if (supportsMultiGPU && presetGpu) {
      setGpuIndex(presetGpu);
    }
  }, [
    open,
    editTask,
    initialCloneTask,
    initialPresetId,
    initialGpuIndex,
    supportsMultiGPU,
    cfgMeta,
    applyPresetFields,
    applyConfigDefaults,
    hydrateFromManagedTask,
  ]);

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
    if (inputSource === 'batch' || (parsedMultiItems.length > 1 && splitMode === 'single_batch')) {
      const cnt = parsedMultiItems.length;
      const dir = outputDir.trim() || `${nodeWorkBase}/jasna-jobs/<task>/outputs`;
      return `${dir}/{original}-LTX.${outputFormat} (合并批处理 共 ${cnt} 部)`;
    }
    if (parsedMultiItems.length > 1) {
      return `自动拆分为 ${parsedMultiItems.length} 个独立任务 (<原名>-LTX.${outputFormat})`;
    }
    if (inputSource === 'dir') {
      const dir = outputDir.trim() || `${nodeWorkBase}/jasna-jobs/<task>/outputs`;
      return `${dir}/{original}-LTX.${outputFormat}`;
    }
    const custom = outputPath.trim();
    if (custom) {
      return custom.replace(/\\/g, '/').split('/').pop() || custom;
    }
    let stem = 'video';
    if (inputSource === 'remote') stem = deriveStemFromPath(inputPath);
    else if (parsedMultiItems[0]) {
      const first = parsedMultiItems[0];
      stem = deriveStemFromPath(first.file_name || first.url || first.rclone_path || first.path || 'video');
    }
    return mode === 'trial' ? `${stem}-LTX-trial.${outputFormat}` : `${stem}-LTX.${outputFormat}`;
  }, [inputSource, parsedMultiItems, splitMode, outputDir, outputPath, inputPath, mode, outputFormat, nodeWorkBase]);

  if (!open) return null;

  const buildPresetFromForm = (id: string, name: string): JasnaTaskPreset => {
    const safeModel = mode === 'trial' && !model.startsWith('ltx') ? 'ltx-undistilled' : model;
    const maxCQ = codec === 'av1' ? 63 : 51;
    const safeCQ = Math.min(maxCQ, Math.max(1, cq || 20));
    return {
      id,
      name: name.trim(),
      mode,
      input_source: inputSource === 'batch' || inputSource === 'dir' ? inputSource : 'remote',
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
      gpu_index: supportsMultiGPU ? gpuIndex.trim() || undefined : undefined,
    };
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
        if (savedList.some((p) => p.id === nextSelectedId)) resolvedId = nextSelectedId;
        else if (nextSelectedName) {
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
    const name = presetNameInput.trim() || `${model} (${outputFormat})`;
    const id = `p_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 6)}`;
    const nextPresets = [...presets, buildPresetFromForm(id, name)];
    setPresetNameInput(name);
    await persistPresetsList(nextPresets, id, name, `已保存新预设「${name}」`);
  };

  const handleUpdateSelectedPreset = async () => {
    if (!selectedPresetId || uploadSuffixErr) return;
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
    if (!cfgMeta || uploadSuffixErr) return;
    const base = cfgMeta.config;
    const normUploadSuffix = normalizeUploadSuffix(uploadSuffix);
    if (showToast) setSavingDefaultCfg(true);
    try {
      const updated = await api.updateJasnaConfig({
        ...base,
        license_code: '',
        rclone_config: '',
        default_mode: mode,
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
        default_dispatch_mode: dispatchMode,
        default_split_mode: splitMode,
        cleanup_staged_input: cleanupStagedInput,
        task_presets: base.task_presets,
        clear_license_code: false,
        clear_rclone_config: false,
      });
      onConfigUpdated(updated);
      if (showToast) {
        pushToast({ type: 'success', title: '已保存为默认发布参数' });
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
      .filter((s) => isValidNodePath(s));
    if (lines.length === 0) {
      pushToast({ type: 'error', title: '请输入以 / 或 ~/ 开头的远端视频路径' });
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

  const togglePoolCandidate = (nodeKey: string) => {
    setCandidateNodes((prev) =>
      prev.includes(nodeKey) ? prev.filter((k) => k !== nodeKey) : [...prev, nodeKey]
    );
  };

  const handleTestUpload = async () => {
    const testSession = effectiveTargetSessionKey;
    if (!testSession) return;
    setTestingUpload(true);
    try {
      const trimmedDest = driveDest.trim();
      const res = await api.jasnaTestUpload(testSession, {
        upload_mode: uploadMode,
        drive_dest: uploadMode === 'rclone' ? trimmedDest : undefined,
        drive_mount_dir: uploadMode === 'drive_mount' ? trimmedDest : undefined,
        local_copy_dir: uploadMode === 'local_dir' ? localCopyDir.trim() : undefined,
      });
      if (res.ok) onRefreshOverview();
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

    if (mode === 'run' && autoUpload && uploadSuffixErr) {
      pushToast({ type: 'error', title: '上传后缀格式无效', detail: uploadSuffixErr });
      return;
    }
    if (dispatchMode === 'pinned' && !targetNode.trim()) {
      pushToast({ type: 'error', title: '请选择目标算力节点' });
      return;
    }
    if (dispatchMode === 'pool' && candidateNodes.length === 0) {
      pushToast({ type: 'error', title: '请至少选择一个节点池算力节点' });
      return;
    }

    const dispatchPolicy: DispatchPolicy = {
      mode: dispatchMode,
      target_node: dispatchMode === 'pinned' ? targetNode.trim() : undefined,
      target_gpu: dispatchMode === 'pinned' && supportsMultiGPU ? gpuIndex.trim() || undefined : undefined,
      candidate_nodes: dispatchMode === 'pool' ? candidateNodes : undefined,
      allow_auto_reassign: dispatchMode !== 'pinned' ? allowAutoReassign : false,
      max_retries: dispatchMode !== 'pinned' && allowAutoReassign ? 2 : 0,
    };

    // Editing existing pending/paused/failed/cancelled task
    if (editTask) {
      setSubmitting(true);
      try {
        const res = await api.updateManagedTask(editTask.id, {
          title: taskTitle.trim() || editTask.title,
          dispatch: dispatchPolicy,
          spec: {
            ...editTask.spec,
            mode,
            model,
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
            auto_upload: mode === 'run' && uploadMode !== 'none' ? autoUpload : false,
            upload_mode: uploadMode,
            upload_suffix: normalizeUploadSuffix(uploadSuffix),
            drive_dest: driveDest.trim() || undefined,
            local_copy_dir: localCopyDir.trim() || undefined,
            output_dir: outputDir.trim() || undefined,
            output_path: outputPath.trim() || undefined,
            gpu_index: dispatchPolicy.target_gpu,
            cleanup_staged_input: cleanupStagedInput,
          },
        });
        pushToast({ type: 'success', title: '已更新任务配置与节点策略' });
        onPublished?.([res.task]);
        onClose();
      } catch (err) {
        pushToast({
          type: 'error',
          title: '更新任务失败',
          detail: err instanceof Error ? err.message : String(err),
        });
      } finally {
        setSubmitting(false);
      }
      return;
    }

    // Build PublishTasksRequest
    let inputs: TaskInputItem[] = [];
    if (inputSource === 'url' || inputSource === 'rclone' || inputSource === 'shared_path') {
      inputs = parsedMultiItems;
      if (inputs.length === 0) {
        pushToast({
          type: 'error',
          title: '请至少提供 1 条有效视频输入',
          detail:
            inputSource === 'url'
              ? '每行填写一条 https:// 视频直链（支持 URL | 自定义文件名）'
              : inputSource === 'rclone'
              ? '每行填写一条 rclone 路径，例如 gdrive:Jasna/raw/video.mp4'
              : '每行填写一条共享挂载路径，例如 /mnt/nas/video.mp4',
        });
        return;
      }
      if (mode === 'trial' && inputs.length > 1) {
        pushToast({ type: 'error', title: '试用测速仅支持单个视频' });
        return;
      }
    } else if (inputSource === 'batch') {
      inputs = parsedMultiItems;
      if (inputs.length === 0) {
        pushToast({ type: 'error', title: '多视频队列为空' });
        return;
      }
    } else if (inputSource === 'remote') {
      if (!isValidNodePath(inputPath)) {
        pushToast({ type: 'error', title: '请输入有效的节点视频路径（以 / 或 ~/ 开头）' });
        return;
      }
      inputs = [{ source: 'remote', path: inputPath.trim() }];
    } else if (inputSource === 'dir') {
      if (!isValidNodePath(inputDir)) {
        pushToast({ type: 'error', title: '请输入有效的节点输入目录（以 / 或 ~/ 开头）' });
        return;
      }
    }

    const payload: PublishTasksRequest = {
      title: taskTitle.trim() || undefined,
      split_mode: inputs.length > 1 ? splitMode : 'split',
      input_source: inputSource,
      inputs: inputSource !== 'dir' ? inputs : undefined,
      input_dir: inputSource === 'dir' ? inputDir.trim() : undefined,
      output_dir: outputDir.trim() || undefined,
      output_path: outputPath.trim() || undefined,
      mode,
      model,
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
      auto_upload: mode === 'run' && uploadMode !== 'none' ? autoUpload : false,
      upload_mode: uploadMode,
      upload_suffix: normalizeUploadSuffix(uploadSuffix),
      drive_dest: driveDest.trim() || undefined,
      local_copy_dir: localCopyDir.trim() || undefined,
      cleanup_staged_input: cleanupStagedInput,
      dispatch: dispatchPolicy,
    };

    setSubmitting(true);
    try {
      const res = await api.publishManagedTasks(payload);
      const dispatchedCnt = res.tasks.filter((t) => t.state === 'running' || t.state === 'dispatching').length;
      const pendingCnt = res.tasks.length - dispatchedCnt;
      pushToast({
        type: dispatchedCnt > 0 ? 'success' : 'info',
        title: `已发布 ${res.tasks.length} 个任务到本地任务池`,
        detail:
          dispatchedCnt > 0
            ? `${dispatchedCnt} 个已立即分配到算力节点运行${pendingCnt > 0 ? `，${pendingCnt} 个排队等待空闲节点` : ''}`
            : `已保存完整配置并排队等待算力节点就绪（可随时调整节点策略）`,
      });
      onPublished?.(res.tasks);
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
          {/* Header */}
          <div className="px-4 sm:px-5 py-3.5 border-b border-slate-200 dark:border-slate-800 flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-base font-bold">
                {isEditing ? `编辑任务 (${editTask?.id})` : '发布多节点视频任务'}
              </h3>
              <span
                className={`text-[11px] px-2 py-0.5 rounded-full font-mono font-semibold border ${
                  freeSlotsInScope > 0
                    ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-400'
                    : 'border-amber-500/40 bg-amber-500/15 text-amber-400'
                }`}
              >
                就绪节点 {readyCount}/{scopedCandidates.length} · 空闲槽位 {freeSlotsInScope}
              </span>
            </div>

            <div className="flex items-center gap-2">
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
                  onClick={() => {
                    setMode('trial');
                    if (inputSource === 'batch' || inputSource === 'dir') {
                      setInputSource(dispatchMode === 'pinned' ? 'remote' : 'url');
                    }
                    if (!model.startsWith('ltx')) setModel('ltx-undistilled');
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

          {/* Body */}
          <div className="flex-1 overflow-y-auto p-4 sm:p-5 space-y-4">
            {/* Section 1: Dispatch Strategy */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5 space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold flex items-center gap-1.5 text-slate-300">
                  <Network className="w-3.5 h-3.5 text-amber-400" />
                  算力节点分配策略（完整任务配置自动保存在本地）
                </span>
                <div className="flex items-center gap-1 rounded-lg bg-slate-200/70 dark:bg-slate-900 p-0.5 text-xs">
                  {(
                    [
                      { key: 'auto', label: '系统自动分配' },
                      { key: 'pool', label: '自定义节点池' },
                      { key: 'pinned', label: '指定单节点' },
                    ] as const
                  ).map((opt) => (
                    <button
                      key={opt.key}
                      type="button"
                      onClick={() => setDispatchMode(opt.key)}
                      className={`px-2.5 py-1 rounded-md font-medium cursor-pointer transition-colors ${
                        dispatchMode === opt.key
                          ? 'bg-amber-500 text-slate-950 font-semibold'
                          : 'text-slate-500 hover:text-slate-300'
                      }`}
                    >
                      {opt.label}
                    </button>
                  ))}
                </div>
              </div>

              {dispatchMode === 'auto' && (
                <div className="text-[11px] text-slate-400 leading-relaxed">
                  系统自动筛选所有「配置完整」的在线节点，按空闲槽位、GPU 利用率与显存余量综合打分派发；若当前全忙则先保存至本地队列，有节点空闲立即自动启动。
                </div>
              )}

              {dispatchMode === 'pool' && (
                <div className="space-y-2">
                  <div className="flex items-center justify-between text-[11px] text-slate-400">
                    <span>勾选允许参与自动调度的算力节点（{candidateNodes.length}/{nodeCandidates.length}）：</span>
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        onClick={() =>
                          setCandidateNodes(
                            nodeCandidates
                              .filter((n) => (mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run))
                              .map((n) => n.node_key)
                          )
                        }
                        className="text-amber-400 hover:underline cursor-pointer"
                      >
                        仅选就绪节点
                      </button>
                      <button
                        type="button"
                        onClick={() => setCandidateNodes(nodeCandidates.map((n) => n.node_key))}
                        className="text-sky-400 hover:underline cursor-pointer"
                      >
                        全选
                      </button>
                    </div>
                  </div>
                  {nodeCandidates.length === 0 ? (
                    <div className="text-[11px] text-slate-500 py-2">暂无已配置的在线算力节点</div>
                  ) : (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 max-h-36 overflow-y-auto">
                      {nodeCandidates.map((n) => {
                        const checked = candidateNodes.includes(n.node_key);
                        const ready = mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run;
                        return (
                          <label
                            key={n.node_key}
                            className={`flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg border text-xs cursor-pointer ${
                              checked
                                ? 'border-amber-500/50 bg-amber-500/10'
                                : 'border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900'
                            }`}
                          >
                            <span className="flex items-center gap-2 min-w-0">
                              <input
                                type="checkbox"
                                checked={checked}
                                onChange={() => togglePoolCandidate(n.node_key)}
                                className="accent-amber-500"
                              />
                              <span className="truncate font-medium">{n.name}</span>
                            </span>
                            <span
                              className={`text-[10px] px-1.5 py-0.5 rounded font-mono shrink-0 ${
                                ready
                                  ? 'bg-emerald-500/15 text-emerald-400'
                                  : 'bg-slate-700/40 text-slate-400'
                              }`}
                              title={n.ineligible_reasons?.join('；')}
                            >
                              {ready ? `空闲 ${n.free_slots}/${n.auto_dispatch_limit || 1}` : n.ineligible_reasons?.[0] || '未就绪'}
                            </span>
                          </label>
                        );
                      })}
                    </div>
                  )}
                </div>
              )}

              {dispatchMode === 'pinned' && (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 text-xs">
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">目标算力节点</label>
                    <select
                      value={targetNode}
                      onChange={(e) => setTargetNode(e.target.value)}
                      className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs"
                    >
                      <option value="">-- 请选择算力节点 --</option>
                      {nodeCandidates.map((n) => {
                        const ready = mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run;
                        return (
                          <option key={n.node_key} value={n.node_key}>
                            {n.name} · {ready ? `配置完整 (${n.free_slots}/${n.auto_dispatch_limit || 1} 空闲)` : n.ineligible_reasons?.[0] || '未就绪'}
                          </option>
                        );
                      })}
                      {allSessions
                        .filter((s) => !s.is_orphan && !nodeCandidates.some((c) => c.node_key === (s.key || s.name)))
                        .map((s) => {
                          const k = s.key || s.name;
                          return (
                            <option key={k} value={k}>
                              {s.name} ({s.status})
                            </option>
                          );
                        })}
                    </select>
                  </div>
                  {supportsMultiGPU && nodeGPUs.length > 0 && (
                    <div>
                      <label className="block text-[11px] text-slate-500 mb-1">目标 GPU</label>
                      <select
                        value={gpuIndex}
                        onChange={(e) => setGpuIndex(e.target.value)}
                        className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs font-mono"
                      >
                        <option value="">自动选择空闲 GPU</option>
                        {nodeGPUs.map((g, idx) => {
                          const val = String(g.index ?? idx);
                          return (
                            <option key={val} value={val}>
                              {formatGPUOptionLabel(g, idx, gpuActiveTaskCounts[val] || 0)}
                            </option>
                          );
                        })}
                      </select>
                    </div>
                  )}
                </div>
              )}

              {readyCount === 0 && (
                <div className="flex items-start gap-2 rounded-lg border border-amber-500/35 bg-amber-500/10 px-3 py-2 text-[11px] text-amber-300">
                  <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5 text-amber-400" />
                  <span>
                    当前选定范围内暂无「配置完整」且立即可用的节点，任务仍会完整保存到本地任务池并处于「等待调度」，待任意节点部署并激活完成后将自动派发执行。
                  </span>
                </div>
              )}
            </div>

            {/* Presets Bar */}
            {!isEditing && (
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                  <span className="font-semibold flex items-center gap-1.5 text-slate-300">
                    <Bookmark className="w-3.5 h-3.5 text-amber-400" />
                    参数预设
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
                    {presets.map((p) => (
                      <button
                        key={p.id}
                        type="button"
                        onClick={() => applyPresetFields(p)}
                        className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border text-xs cursor-pointer transition-colors ${
                          selectedPresetId === p.id
                            ? 'border-amber-500/60 bg-amber-500/20 text-amber-300 font-semibold'
                            : 'border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 text-slate-300 hover:border-amber-500/40'
                        }`}
                      >
                        <span>{p.name}</span>
                        <span className="text-[10px] font-mono text-slate-400">
                          {p.model} · .{p.output_format}
                        </span>
                      </button>
                    ))}
                  </div>
                )}

                <div className="flex flex-wrap items-center gap-2 text-xs">
                  <input
                    value={presetNameInput}
                    onChange={(e) => setPresetNameInput(e.target.value)}
                    placeholder="输入预设名称（如：LTX 最高画质 + rclone）"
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
                        <CheckCircle2 className="w-3.5 h-3.5" /> 更新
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
            )}

            {/* Section 2: Video Input Sources */}
            {!isEditing && (
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5 text-xs">
                    {(
                      [
                        { key: 'url', label: 'URL 直链', icon: Globe, pinnedOnly: false },
                        { key: 'rclone', label: 'rclone 路径', icon: Server, pinnedOnly: false },
                        { key: 'shared_path', label: '共享路径', icon: HardDrive, pinnedOnly: false },
                        { key: 'remote', label: '节点单视频', icon: FolderOpen, pinnedOnly: true },
                        { key: 'batch', label: `节点队列${batchPaths.length > 0 ? ` (${batchPaths.length})` : ''}`, icon: ListOrdered, pinnedOnly: true },
                        { key: 'dir', label: '节点目录', icon: Cpu, pinnedOnly: true },
                      ] as const
                    )
                      .filter((tab) => !tab.pinnedOnly || dispatchMode === 'pinned')
                      .map((tab) => {
                        const Icon = tab.icon;
                        const tabDisabled = mode === 'trial' && (tab.key === 'batch' || tab.key === 'dir');
                        return (
                          <button
                            key={tab.key}
                            type="button"
                            disabled={tabDisabled}
                            onClick={() => {
                              if (!tabDisabled) setInputSource(tab.key);
                            }}
                            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border cursor-pointer ${
                              inputSource === tab.key
                                ? 'border-amber-500/50 bg-amber-500/15 text-amber-400 font-medium'
                                : 'border-slate-300 dark:border-slate-700 text-slate-500 hover:text-slate-300'
                            } disabled:opacity-40 disabled:cursor-not-allowed`}
                          >
                            <Icon className="w-3 h-3" />
                            {tab.label}
                          </button>
                        );
                      })}
                  </div>
                  <input
                    value={taskTitle}
                    onChange={(e) => setTaskTitle(e.target.value)}
                    placeholder="可选任务名称 / 批次备注"
                    className="w-full sm:w-52 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1 text-xs"
                  />
                </div>

                {inputSource === 'url' && (
                  <div className="space-y-1.5">
                    <textarea
                      rows={3}
                      value={urlLinesText}
                      onChange={(e) => setUrlLinesText(e.target.value)}
                      placeholder={'每行一条视频直链（支持 URL | 自定义文件名.mp4）：\nhttps://example.com/ep01.mp4 | ep01.mp4\nhttps://example.com/ep02.mp4'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                    />
                    <div className="flex items-center justify-between text-[11px] text-slate-500">
                      <span>分配到节点后自动断点续传下载并校验视频流</span>
                      <span className="font-mono text-amber-400">已识别 {parsedMultiItems.length} 条链接</span>
                    </div>
                  </div>
                )}

                {inputSource === 'rclone' && (
                  <div className="space-y-1.5">
                    <textarea
                      rows={3}
                      value={rcloneLinesText}
                      onChange={(e) => setRcloneLinesText(e.target.value)}
                      placeholder={'每行一条 rclone 远程路径：\ngdrive:Jasna/raw/ep01.mp4\ngdrive:Jasna/raw/ep02.mp4'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                    />
                    <div className="flex items-center justify-between text-[11px] text-slate-500">
                      <span>仅会调度到已配置 rclone 的节点上拉取并处理</span>
                      <span className="font-mono text-amber-400">已识别 {parsedMultiItems.length} 项</span>
                    </div>
                  </div>
                )}

                {inputSource === 'shared_path' && (
                  <div className="space-y-1.5">
                    <textarea
                      rows={3}
                      value={sharedPathLinesText}
                      onChange={(e) => setSharedPathLinesText(e.target.value)}
                      placeholder={'每行一条各节点共享存储的绝对路径：\n/mnt/nas/raw/ep01.mp4\n/mnt/nas/raw/ep02.mp4'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                    />
                    <div className="flex items-center justify-between text-[11px] text-slate-500">
                      <span>适合多台主机挂载同一 NAS/NFS 共享目录的场景（绝不删除源文件）</span>
                      <span className="font-mono text-amber-400">已识别 {parsedMultiItems.length} 项</span>
                    </div>
                  </div>
                )}

                {inputSource === 'remote' && (
                  <div className="flex items-center gap-2">
                    <input
                      value={inputPath}
                      onChange={(e) => setInputPath(e.target.value)}
                      placeholder="/content/input.mp4"
                      className="flex-1 min-w-0 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3.5 py-2 text-xs font-mono"
                    />
                    <button
                      type="button"
                      onClick={() => {
                        setVideoPickerTarget('single-file');
                        setVideoPickerOpen(true);
                      }}
                      disabled={!effectiveTargetSessionKey}
                      className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-amber-500/40 bg-amber-500/15 hover:bg-amber-500/25 disabled:opacity-40 text-amber-400 text-xs font-medium shrink-0 cursor-pointer"
                    >
                      <FolderOpen className="w-3.5 h-3.5" /> 选择视频
                    </button>
                  </div>
                )}

                {inputSource === 'batch' && (
                  <div className="space-y-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-[11px] text-slate-400">已选节点视频列表 ({batchPaths.length})</span>
                      <div className="flex items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => {
                            setVideoPickerTarget('batch-multi');
                            setVideoPickerOpen(true);
                          }}
                          disabled={!effectiveTargetSessionKey}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-amber-500/40 bg-amber-500/15 text-amber-400 text-xs font-medium cursor-pointer"
                        >
                          <ListOrdered className="w-3.5 h-3.5" /> 多选视频
                        </button>
                        {batchPaths.length > 0 && (
                          <button
                            type="button"
                            onClick={() => setBatchPaths([])}
                            className="px-2 py-1 rounded-lg border border-rose-500/30 text-rose-400 text-[11px] cursor-pointer"
                          >
                            清空
                          </button>
                        )}
                      </div>
                    </div>
                    {batchPaths.length > 0 && (
                      <div className="max-h-32 overflow-y-auto divide-y divide-slate-200/70 dark:divide-slate-800/80 rounded-lg border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 px-2.5">
                        {batchPaths.map((p, idx) => (
                          <div key={`${p}-${idx}`} className="py-1 flex items-center justify-between gap-2 text-[11px]">
                            <span className="font-mono truncate">
                              #{idx + 1} {p}
                            </span>
                            <div className="flex items-center gap-1 shrink-0">
                              <button type="button" onClick={() => moveBatchItem(idx, -1)} className="p-0.5 cursor-pointer">
                                <ArrowUp className="w-3 h-3" />
                              </button>
                              <button type="button" onClick={() => moveBatchItem(idx, 1)} className="p-0.5 cursor-pointer">
                                <ArrowDown className="w-3 h-3" />
                              </button>
                              <button
                                type="button"
                                onClick={() => setBatchPaths((prev) => prev.filter((_, i) => i !== idx))}
                                className="p-0.5 text-rose-400 cursor-pointer"
                              >
                                <X className="w-3 h-3" />
                              </button>
                            </div>
                          </div>
                        ))}
                      </div>
                    )}
                    <div className="flex items-center gap-2">
                      <input
                        value={batchManualInput}
                        onChange={(e) => setBatchManualInput(e.target.value)}
                        onKeyDown={(e) => {
                          if (e.key === 'Enter') {
                            e.preventDefault();
                            handleAddManualBatchPath();
                          }
                        }}
                        placeholder="手动输入节点视频路径"
                        className="flex-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs font-mono"
                      />
                      <button
                        type="button"
                        onClick={handleAddManualBatchPath}
                        className="px-2.5 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 text-xs cursor-pointer"
                      >
                        追加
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
                        className="flex-1 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 text-xs font-mono"
                      />
                      <button
                        type="button"
                        onClick={() => {
                          setVideoPickerTarget('input-dir');
                          setVideoPickerOpen(true);
                        }}
                        disabled={!effectiveTargetSessionKey}
                        className="inline-flex items-center gap-1 px-3 py-2 rounded-xl border border-amber-500/40 bg-amber-500/15 text-amber-400 text-xs font-medium cursor-pointer"
                      >
                        <FolderOpen className="w-3.5 h-3.5" /> 选择目录
                      </button>
                    </div>
                  </div>
                )}

                {/* Multi-video Split vs Merge selector */}
                {parsedMultiItems.length > 1 && mode === 'run' && (
                  <div className="rounded-xl border border-sky-500/30 bg-sky-500/10 px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="text-sky-300 font-medium">
                      检测到 {parsedMultiItems.length} 部影片，请选择多节点调度方式：
                    </span>
                    <div className="flex items-center gap-1 rounded-lg bg-slate-900/80 p-0.5">
                      <button
                        type="button"
                        onClick={() => setSplitMode('split')}
                        className={`px-2.5 py-1 rounded-md text-[11px] cursor-pointer ${
                          splitMode === 'split' ? 'bg-sky-500 text-slate-950 font-semibold' : 'text-slate-400'
                        }`}
                      >
                        拆分为独立任务（多节点并行）
                      </button>
                      <button
                        type="button"
                        onClick={() => setSplitMode('single_batch')}
                        className={`px-2.5 py-1 rounded-md text-[11px] cursor-pointer ${
                          splitMode === 'single_batch' ? 'bg-sky-500 text-slate-950 font-semibold' : 'text-slate-400'
                        }`}
                      >
                        合并为单节点批处理
                      </button>
                    </div>
                  </div>
                )}
              </div>
            )}

            {/* Model / Format / Upload */}
            <div className="divide-y divide-slate-200 dark:divide-slate-800 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/50 dark:bg-slate-950/40 px-3 sm:px-4">
              <div className="py-3 flex flex-col sm:flex-row sm:items-center sm:justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <div className="text-xs font-medium text-slate-500">处理模型</div>
                  <div className="text-[11px] text-slate-400 mt-0.5">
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

              <div className="py-3 flex flex-wrap items-center justify-between gap-2">
                <div className="min-w-0 flex-1">
                  <div className="text-xs font-medium text-slate-500">输出格式</div>
                  <div className="text-[11px] font-mono text-slate-400 mt-0.5 break-all">{previewOutputName}</div>
                </div>
                <div className="flex items-center gap-1 rounded-lg bg-slate-200/70 dark:bg-slate-900 p-0.5 text-xs shrink-0">
                  {(['mp4', 'mkv'] as const).map((fmtOpt) => (
                    <button
                      key={fmtOpt}
                      type="button"
                      onClick={() => setOutputFormat(fmtOpt)}
                      className={`px-2.5 py-1 rounded-md font-mono font-semibold cursor-pointer ${
                        outputFormat === fmtOpt ? 'bg-emerald-500 text-slate-950' : 'text-slate-500'
                      }`}
                    >
                      .{fmtOpt}
                    </button>
                  ))}
                </div>
              </div>

              <div className="py-3 flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="text-xs font-medium text-slate-500">自动归档 / 上传成品</div>
                  {autoUpload && mode === 'run' && (
                    <div className="text-[11px] font-mono text-slate-400 mt-0.5">
                      {uploadMode === 'drive_mount'
                        ? `挂载盘: ${driveDest}`
                        : uploadMode === 'local_dir'
                        ? `本地目录: ${localCopyDir}`
                        : uploadMode === 'rclone'
                        ? `rclone: ${driveDest}${effectiveUploadSuffix ? ` (后缀 ${effectiveUploadSuffix})` : ''}`
                        : '仅保留节点输出目录'}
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
                      {effectiveTargetSessionKey && (
                        <button
                          type="button"
                          onClick={handleTestUpload}
                          disabled={testingUpload}
                          className="text-[11px] px-2 py-0.5 rounded border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          {testingUpload ? '测试中...' : '测试连通'}
                        </button>
                      )}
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
                      导出视频将保留在任务工作目录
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

                <div className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-2">
                  <span className="text-xs font-medium text-slate-500 shrink-0">上传前修改后缀</span>
                  <input
                    value={uploadSuffix}
                    onChange={(e) => setUploadSuffix(e.target.value)}
                    placeholder="留空不修改，如 .bin / .dat"
                    spellCheck={false}
                    className={`flex-1 min-w-[140px] rounded-lg border bg-white dark:bg-slate-900 px-2.5 py-1 text-xs font-mono ${
                      uploadSuffixErr ? 'border-rose-500/70' : 'border-slate-300 dark:border-slate-700'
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
                          className={`px-2 py-0.5 rounded-md font-mono font-semibold cursor-pointer ${
                            active ? 'bg-emerald-500 text-slate-950' : 'text-slate-500 hover:text-slate-300'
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

            {/* Automation toggles */}
            <div className="flex flex-wrap items-center gap-4 text-xs text-slate-300 px-1">
              <label className="inline-flex items-center gap-1.5 cursor-pointer">
                <input
                  type="checkbox"
                  checked={cleanupStagedInput}
                  onChange={(e) => setCleanupStagedInput(e.target.checked)}
                  className="accent-amber-500"
                />
                <span>完成后自动清理临时拉取的源视频</span>
              </label>
              {dispatchMode !== 'pinned' && (
                <label className="inline-flex items-center gap-1.5 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={allowAutoReassign}
                    onChange={(e) => setAllowAutoReassign(e.target.checked)}
                    className="accent-amber-500"
                  />
                  <span>节点离线或派发失败时自动切换其他节点重试</span>
                </label>
              )}
            </div>

            {/* Advanced Options */}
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
                        if (nextCodec !== 'av1' && cq > 51) setCq(51);
                      }}
                      className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5"
                    >
                      <option value="hevc">hevc</option>
                      <option value="h264">h264</option>
                      <option value="av1">av1</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">CQ 质量</label>
                    <input
                      type="number"
                      min={1}
                      max={codec === 'av1' ? 63 : 51}
                      value={cq}
                      onChange={(e) => {
                        const rawVal = Number(e.target.value);
                        const maxCQ = codec === 'av1' ? 63 : 51;
                        setCq(!Number.isFinite(rawVal) || rawVal <= 0 ? 20 : Math.min(maxCQ, Math.max(1, Math.round(rawVal))));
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
                      <span>--fast</span>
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
                      placeholder="自定义输出路径 (单视频有效)"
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

          {/* Footer */}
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
              disabled={submitting}
              className={`inline-flex items-center justify-center gap-2 px-5 py-2.5 rounded-xl text-slate-950 text-xs sm:text-sm font-bold disabled:opacity-40 cursor-pointer ${
                freeSlotsInScope > 0 ? 'bg-emerald-500 hover:bg-emerald-400' : 'bg-amber-500 hover:bg-amber-400'
              }`}
            >
              {submitting ? <Loader2 className="w-4 h-4 animate-spin" /> : <Play className="w-4 h-4 fill-current" />}
              {isEditing
                ? '保存修改'
                : freeSlotsInScope > 0
                ? '发布并自动调度'
                : '发布到本地队列（等待空闲节点）'}
            </button>
          </div>
        </form>
      </div>

      {effectiveTargetSessionKey && (
        <RemoteVideoPickerModal
          open={videoPickerOpen}
          session={effectiveTargetSessionKey}
          sessionExists={Boolean(effectiveTargetNodeObj || sessionExists)}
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
          onSelect={(selectedPath) => {
            if (videoPickerTarget === 'input-dir') setInputDir(selectedPath);
            else if (videoPickerTarget === 'output-dir') setOutputDir(selectedPath);
            else setInputPath(selectedPath);
            setVideoPickerOpen(false);
          }}
          onSelectMultiple={(selectedList) => {
            if (videoPickerTarget === 'batch-append') addBatchPaths(selectedList);
            else setBatchPaths(selectedList.slice(0, 50));
            setInputSource('batch');
            setVideoPickerOpen(false);
          }}
          onClose={() => setVideoPickerOpen(false)}
        />
      )}
    </>
  );
};
