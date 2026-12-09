import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  Bookmark,
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Cpu,
  FolderOpen,
  Globe,
  HardDrive,
  Info,
  ListOrdered,
  Loader2,
  Network,
  Play,
  Plus,
  Server,
  Sparkles,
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
  JasnaKeysSnapshot,
  JasnaTaskPreset,
  JasnaTaskStatus,
  ManagedTask,
  NodeScheduleCandidate,
  PublishTasksRequest,
  SessionInfo,
  SplitMode,
  TaskInputItem,
} from '../types';
import { parseUrlLines as parseHttpUrlLines } from '../utils/urlList';
import { useToast } from './Toast';
import { RemoteVideoPickerModal } from './RemoteVideoPickerModal';
import { HelpTooltip } from './ui/HelpTooltip';
import { Modal } from './ui/Modal';
import {
  deriveStemFromPath,
  formatAdvancedSummary,
  formatGPUOptionLabel,
  getAdvancedParamTips,
  getAutoVaeResolutionText,
  getCqGuidance,
  isMultiGPUCapableNode,
  isNodeLocalManagedTask,
  JASNA_ADVANCED_COMPANION_BUNDLES,
  JASNA_CODEC_OPTIONS,
  JASNA_ENCODER_SETTINGS_PRESETS,
  JASNA_LTX_OVERLAP_OPTIONS,
  JASNA_LTX_VAE_OPTIONS,
  JASNA_MODELS,
  JASNA_UPSCALE_HEIGHT_OPTIONS,
  JASNA_UPSCALE_OPTIONS,
  type JasnaAdvancedCompanionBundle,
  normalizeUploadSuffix,
  UPLOAD_SUFFIX_PRESETS,
  validateEncoderSettings,
  validateUploadSuffix,
} from '../constants/jasna';

export interface JasnaPrefillFilesInput {
  source: 'node' | 'rclone';
  session: string;
  paths: string[];
}

interface JasnaCreateTaskModalProps {
  open: boolean;
  session: string;
  sessionExists: boolean;
  selectedNode?: SessionInfo | null;
  allSessions?: SessionInfo[];
  nodeCandidates?: NodeScheduleCandidate[];
  jasnaKeys?: JasnaKeysSnapshot | null;
  gpus?: JasnaGPUStatus[];
  cfgMeta: JasnaConfigResponse | null;
  initialPresetId?: string | null;
  initialGpuIndex?: string;
  initialCloneTask?: ManagedTask | null;
  initialFiles?: JasnaPrefillFilesInput | null;
  editTask?: ManagedTask | null;
  lockedToNode?: boolean;
  activeTasks?: JasnaTaskStatus[];
  onClose: () => void;
  onPublished?: (tasks: ManagedTask[]) => void;
  onConfigUpdated: (updated: JasnaConfigResponse) => void;
}

type PublishInputTab = 'url' | 'rclone' | 'shared_path' | 'remote' | 'batch' | 'dir';

function isValidNodePath(p: string): boolean {
  const s = p.trim();
  return s.startsWith('/') || s.startsWith('~/');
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
  jasnaKeys = null,
  gpus,
  cfgMeta,
  initialPresetId,
  initialGpuIndex,
  initialCloneTask,
  initialFiles,
  editTask,
  lockedToNode = false,
  activeTasks = [],
  onClose,
  onPublished,
  onConfigUpdated,
}) => {
  const { pushToast } = useToast();
  const isEditing = Boolean(editTask);
  const isLockedToNode = Boolean(lockedToNode) && !isEditing;
  const editingNodeLocal = isEditing && isNodeLocalManagedTask(editTask);

  // Dispatch policy state
  const [dispatchMode, setDispatchMode] = useState<DispatchMode>('auto');
  const [targetNode, setTargetNode] = useState<string>(session || '');
  const [targetKeyId, setTargetKeyId] = useState<string>('');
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

  const nodeWorkBase =
    effectiveCandidateObj?.work_dir?.replace(/\/+$/, '') ||
    effectiveTargetNodeObj?.work_dir?.replace(/\/+$/, '') ||
    '/content';
  const nodeDownloadDir =
    effectiveCandidateObj?.download_dir ||
    effectiveTargetNodeObj?.download_dir ||
    `${nodeWorkBase}/inputs`;
  const nodeOutputDir =
    effectiveCandidateObj?.output_dir ||
    effectiveTargetNodeObj?.output_dir ||
    '';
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
      if (t.stage === 'uploading' || (t.stage === 'retrying' && t.last_stage === 'uploading')) {
        continue;
      }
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
  const [outputFormat, setOutputFormat] = useState<'mp4' | 'mkv'>('mp4');

  const [model, setModel] = useState('ltx-undistilled');
  const [mode, setMode] = useState<'run' | 'trial'>('run');
  const [autoUpload, setAutoUpload] = useState(true);
  const [uploadSuffix, setUploadSuffix] = useState('.bin');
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
  const hydratedRef = useRef(false);

  // Submission & helper state
  const [submitting, setSubmitting] = useState(false);
  const [videoPickerOpen, setVideoPickerOpen] = useState(false);
  const [videoPickerTarget, setVideoPickerTarget] = useState<
    'single-file' | 'batch-multi' | 'batch-append' | 'input-dir'
  >('single-file');

  const presets = cfgMeta?.config.task_presets || [];
  const uploadSuffixErr = useMemo(() => validateUploadSuffix(uploadSuffix), [uploadSuffix]);
  const encoderSettingsErr = useMemo(() => validateEncoderSettings(encoderSettings), [encoderSettings]);

  const currentAdvancedValues = useMemo(
    () => ({
      codec,
      cq,
      ltx_overlap: ltxOverlap,
      ltx_vae_encoder: vaeEncoder,
      ltx_vae_decoder: vaeDecoder,
      ltx_fast: ltxFast,
      ltx_large_canvas: ltxLargeCanvas,
      upscale,
      upscale_height: upscaleHeight,
      encoder_settings: encoderSettings.trim(),
    }),
    [codec, cq, ltxOverlap, vaeEncoder, vaeDecoder, ltxFast, ltxLargeCanvas, upscale, upscaleHeight, encoderSettings]
  );

  const activeCompanionBundleId = useMemo(() => {
    const matched = JASNA_ADVANCED_COMPANION_BUNDLES.find((b) => {
      const p = b.params;
      return (
        p.codec === currentAdvancedValues.codec &&
        p.cq === currentAdvancedValues.cq &&
        p.ltx_overlap === currentAdvancedValues.ltx_overlap &&
        p.ltx_vae_encoder === currentAdvancedValues.ltx_vae_encoder &&
        p.ltx_vae_decoder === currentAdvancedValues.ltx_vae_decoder &&
        p.ltx_fast === currentAdvancedValues.ltx_fast &&
        p.ltx_large_canvas === currentAdvancedValues.ltx_large_canvas &&
        p.upscale === currentAdvancedValues.upscale &&
        (p.upscale === 'none' || p.upscale_height === currentAdvancedValues.upscale_height) &&
        p.encoder_settings === currentAdvancedValues.encoder_settings
      );
    });
    return matched?.id || '';
  }, [currentAdvancedValues]);

  const advancedTips = useMemo(
    () => getAdvancedParamTips({ ...currentAdvancedValues, model }),
    [currentAdvancedValues, model]
  );

  const advancedSummaryText = useMemo(
    () => formatAdvancedSummary({ ...currentAdvancedValues, model }),
    [currentAdvancedValues, model]
  );

  const cqGuidance = useMemo(() => getCqGuidance(codec, cq), [codec, cq]);
  const selectedCodecMeta = useMemo(
    () => JASNA_CODEC_OPTIONS.find((c) => c.value === codec) || JASNA_CODEC_OPTIONS[0],
    [codec]
  );
  const selectedOverlapMeta = useMemo(
    () => JASNA_LTX_OVERLAP_OPTIONS.find((o) => o.value === ltxOverlap) || JASNA_LTX_OVERLAP_OPTIONS[0],
    [ltxOverlap]
  );
  const selectedUpscaleMeta = useMemo(
    () => JASNA_UPSCALE_OPTIONS.find((u) => u.value === upscale) || JASNA_UPSCALE_OPTIONS[0],
    [upscale]
  );
  const selectedUpscaleHeightMeta = useMemo(
    () => JASNA_UPSCALE_HEIGHT_OPTIONS.find((h) => h.value === upscaleHeight) || JASNA_UPSCALE_HEIGHT_OPTIONS[0],
    [upscaleHeight]
  );
  const autoVaeText = useMemo(() => getAutoVaeResolutionText(model), [model]);
  const isLtxModel = model.toLowerCase().startsWith('ltx');

  const applyCompanionBundle = (bundle: JasnaAdvancedCompanionBundle) => {
    const p = bundle.params;
    setCodec(p.codec);
    setCq(p.cq);
    setLtxOverlap(p.ltx_overlap);
    setVaeEncoder(p.ltx_vae_encoder);
    setVaeDecoder(p.ltx_vae_decoder);
    setLtxFast(p.ltx_fast);
    setLtxLargeCanvas(p.ltx_large_canvas);
    setUpscale(p.upscale);
    setUpscaleHeight(p.upscale_height);
    setEncoderSettings(p.encoder_settings);
  };

  // Sort nodes: ready first, then installed (unactivated/busy/offline), then undeployed at the bottom.
  const sortedNodeCandidates = useMemo(() => {
    const rank = (n: NodeScheduleCandidate): number => {
      const ready = mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run;
      if (ready) return 0;
      if (n.jasna_installed) return 1;
      return 2;
    };
    return [...nodeCandidates].sort((a, b) => {
      const ra = rank(a);
      const rb = rank(b);
      if (ra !== rb) return ra - rb;
      if (a.online !== b.online) return a.online ? -1 : 1;
      if (a.free_slots !== b.free_slots) return b.free_slots - a.free_slots;
      return (a.name || a.node_key).localeCompare(b.name || b.node_key);
    });
  }, [nodeCandidates, mode]);

  const installedNodeCandidates = useMemo(
    () => sortedNodeCandidates.filter((n) => n.jasna_installed),
    [sortedNodeCandidates]
  );

  const installedNodeKeySet = useMemo(
    () => new Set(installedNodeCandidates.map((n) => n.node_key)),
    [installedNodeCandidates]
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

  const parsedUrlResult = useMemo(() => parseHttpUrlLines(urlLinesText, 50), [urlLinesText]);

  const parsedMultiItems = useMemo(() => {
    if (inputSource === 'url') {
      return parsedUrlResult.valid.map(
        (item): TaskInputItem => ({
          source: 'url',
          url: item.url,
          ...(item.file_name ? { file_name: item.file_name } : {}),
        })
      );
    }
    if (inputSource === 'rclone') return parsePlainLines(rcloneLinesText, 'rclone');
    if (inputSource === 'shared_path') return parsePlainLines(sharedPathLinesText, 'shared_path');
    if (inputSource === 'batch') {
      return batchPaths
        .map((p) => p.trim())
        .filter((p) => isValidNodePath(p))
        .map((p): TaskInputItem => ({ source: 'remote', path: p }));
    }
    return [];
  }, [inputSource, parsedUrlResult, rcloneLinesText, sharedPathLinesText, batchPaths]);

  const applyPresetFields = useCallback(
    (p: JasnaTaskPreset) => {
      const nextMode: 'run' | 'trial' = p.mode === 'trial' ? 'trial' : 'run';
      const nextModel = p.model || 'ltx-undistilled';
      const safeModel = nextMode === 'trial' && !nextModel.startsWith('ltx') ? 'ltx-undistilled' : nextModel;
      const nextCodec = p.codec === 'h264' || p.codec === 'av1' ? p.codec : 'hevc';
      const maxCQ = nextCodec === 'av1' ? 63 : 51;
      const nextCQ = p.cq && p.cq > 0 ? Math.min(maxCQ, Math.max(1, p.cq)) : 20;

      setMode(nextMode);
      if (nextMode === 'trial') {
        setSplitMode('split');
      }
      if (
        dispatchMode === 'pinned' &&
        (p.input_source === 'remote' || p.input_source === 'batch' || (p.input_source === 'dir' && nextMode !== 'trial'))
      ) {
        setInputSource(p.input_source);
      }
      if (dispatchMode === 'pinned' && p.input_dir?.trim()) {
        setInputDir(p.input_dir.trim());
      }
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
      setAutoUpload(p.upload_mode === 'none' ? false : p.auto_upload ?? true);
      setUploadSuffix(p.upload_suffix ?? '');
      setSelectedPresetId(p.id);
      setPresetNameInput(p.name);
    },
    [dispatchMode]
  );

  const hydrateFromManagedTask = useCallback(
    (mt: ManagedTask, forEdit: boolean) => {
      const lockedNodeLocal = forEdit && isNodeLocalManagedTask(mt);
      setTaskTitle(forEdit ? mt.title : `${mt.title} (副本)`);
      setDispatchMode(lockedNodeLocal ? 'pinned' : mt.dispatch.mode || 'auto');
      const preferredTarget = mt.dispatch.target_node || mt.assigned_node || session || '';
      const keepPinnedEditTarget = forEdit && mt.dispatch.mode === 'pinned';
      const safeTarget =
        lockedNodeLocal || keepPinnedEditTarget || !preferredTarget || installedNodeKeySet.has(preferredTarget) || nodeCandidates.length === 0
          ? preferredTarget || installedNodeCandidates[0]?.node_key || ''
          : installedNodeCandidates[0]?.node_key || '';
      setTargetNode(safeTarget);
      const savedPool = (mt.dispatch.candidate_nodes || []).filter(
        (k) => nodeCandidates.length === 0 || installedNodeKeySet.has(k)
      );
      setCandidateNodes(savedPool);
      setAllowAutoReassign(lockedNodeLocal ? false : mt.dispatch.allow_auto_reassign ?? true);
      setCleanupStagedInput(mt.spec.cleanup_staged_input ?? true);
      setSplitMode(mt.spec.mode === 'trial' ? 'split' : mt.input_source === 'batch' ? 'single_batch' : 'split');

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
      setAutoUpload(
        mt.spec.mode === 'trial'
          ? Boolean(cfgMeta?.config.auto_upload ?? true)
          : mt.spec.upload_mode === 'none'
          ? false
          : Boolean(mt.spec.auto_upload)
      );
      setUploadSuffix(mt.spec.upload_suffix ?? '');
      setGpuIndex(mt.dispatch.target_gpu || mt.spec.gpu_index || '');
      setTargetKeyId(mt.dispatch.target_key_id || '');
      setSelectedPresetId('');
      setPresetNameInput('');
    },
    [session, nodeCandidates, installedNodeCandidates, installedNodeKeySet, nodeDownloadDir, nodeWorkBase, cfgMeta]
  );

  const applyConfigDefaults = useCallback(
    (cfg: JasnaConfig) => {
      const nextMode: 'run' | 'trial' = cfg.default_mode === 'trial' ? 'trial' : 'run';
      const nextModel = cfg.default_model || 'ltx-undistilled';
      const safeModel = nextMode === 'trial' && !nextModel.startsWith('ltx') ? 'ltx-undistilled' : nextModel;
      const nextCodec = cfg.codec === 'h264' || cfg.codec === 'av1' ? cfg.codec : 'hevc';
      const maxCQ = nextCodec === 'av1' ? 63 : 51;
      const nextCQ = cfg.cq && cfg.cq > 0 ? Math.min(maxCQ, Math.max(1, cfg.cq)) : 20;

      const defDispatch: DispatchMode = isLockedToNode
        ? 'pinned'
        : cfg.default_dispatch_mode === 'pool' || cfg.default_dispatch_mode === 'pinned'
        ? cfg.default_dispatch_mode
        : 'auto';
      setDispatchMode(defDispatch);
      setSplitMode(nextMode === 'trial' ? 'split' : cfg.default_split_mode === 'single_batch' ? 'single_batch' : 'split');
      setCleanupStagedInput(cfg.cleanup_staged_input ?? true);
      setAllowAutoReassign(isLockedToNode ? false : true);
      const preferredTarget = isLockedToNode
        ? session
        : session && (nodeCandidates.length === 0 || installedNodeKeySet.has(session))
        ? session
        : installedNodeCandidates[0]?.node_key || '';
      setTargetNode(preferredTarget);
      setTargetKeyId('');
      setCandidateNodes(installedNodeCandidates.map((n) => n.node_key));
      setTaskTitle('');
      setUrlLinesText('');
      setRcloneLinesText('');
      setSharedPathLinesText('');
      setBatchPaths([]);
      setInputSource(defDispatch === 'pinned' ? 'remote' : 'url');

      setMode(nextMode);
      setInputDir(nodeDownloadDir);
      setInputPath(`${nodeWorkBase}/input.mp4`);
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
      setAutoUpload(cfg.auto_upload);
      setUploadSuffix(cfg.upload_suffix ?? '.bin');
      setGpuIndex('');
      setSelectedPresetId('');
      setPresetNameInput('');
    },
    [nodeDownloadDir, nodeWorkBase, session, nodeCandidates, installedNodeCandidates, installedNodeKeySet, isLockedToNode]
  );

  // Continuously strip undeployed nodes from active selections
  useEffect(() => {
    const editingPinnedTarget =
      isEditing && editTask?.dispatch.mode === 'pinned' && targetNode === editTask.dispatch.target_node;
    const prefillPinnedTarget =
      initialFiles?.source === 'node' && Boolean(initialFiles.session) && targetNode === initialFiles.session;
    if (!open || editingNodeLocal || isLockedToNode || editingPinnedTarget || prefillPinnedTarget || nodeCandidates.length === 0) return;
    setCandidateNodes((prev) => {
      const next = prev.filter((k) => installedNodeKeySet.has(k));
      return next.length === prev.length ? prev : next;
    });
    if (targetNode && !installedNodeKeySet.has(targetNode)) {
      const matched = nodeCandidates.find((n) => n.node_key === targetNode);
      if (matched && !matched.jasna_installed) {
        setTargetNode(installedNodeCandidates[0]?.node_key || '');
      }
    }
  }, [open, editingNodeLocal, isLockedToNode, isEditing, editTask, initialFiles, nodeCandidates, installedNodeCandidates, installedNodeKeySet, targetNode]);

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
    if (initialFiles && initialFiles.paths.length > 0) {
      const limited = initialFiles.paths.slice(0, 50);
      if (initialFiles.source === 'rclone') {
        setInputSource('rclone');
        setRcloneLinesText(limited.join('\n'));
      } else {
        setDispatchMode('pinned');
        if (initialFiles.session) {
          setTargetNode(initialFiles.session);
        }
        if (limited.length === 1) {
          setInputSource('remote');
          setInputPath(limited[0]);
        } else {
          setMode('run');
          setInputSource('batch');
          setBatchPaths(limited);
        }
      }
    }
  }, [
    open,
    editTask,
    initialCloneTask,
    initialFiles,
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
    const baseDir =
      dispatchMode === 'pinned'
        ? nodeOutputDir || `${nodeWorkBase}/jasna-jobs/<task>`
        : '<执行节点 output_dir / work_dir>';
    const effectiveSplitMode: SplitMode = mode === 'trial' ? 'split' : splitMode;
    const suffix = mode === 'trial' ? '-LTX-trial' : '-LTX';
    if (parsedMultiItems.length > 1 && effectiveSplitMode === 'single_batch') {
      const cnt = parsedMultiItems.length;
      return `${baseDir}/{original}${suffix}.${outputFormat} (合并批处理 共 ${cnt} 部)`;
    }
    if (parsedMultiItems.length > 1) {
      return `自动拆分为 ${parsedMultiItems.length} 个独立任务 (${baseDir}/<原名>${suffix}.${outputFormat})`;
    }
    if (inputSource === 'dir') {
      return `${baseDir}/{original}-LTX.${outputFormat}`;
    }
    let stem = 'video';
    if (inputSource === 'remote') stem = deriveStemFromPath(inputPath);
    else if (parsedMultiItems[0]) {
      const first = parsedMultiItems[0];
      stem = deriveStemFromPath(first.file_name || first.url || first.rclone_path || first.path || 'video');
    }
    return `${baseDir}/${stem}${suffix}.${outputFormat}`;
  }, [dispatchMode, nodeOutputDir, nodeWorkBase, inputSource, parsedMultiItems, splitMode, inputPath, mode, outputFormat]);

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
      upload_mode: autoUpload ? '' : 'none',
      upload_suffix: normalizeUploadSuffix(uploadSuffix),
      drive_dest: '',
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
    if (nodeCandidates.length > 0 && !installedNodeKeySet.has(nodeKey)) return;
    setCandidateNodes((prev) =>
      prev.includes(nodeKey) ? prev.filter((k) => k !== nodeKey) : [...prev, nodeKey]
    );
  };

  const handleSubmitTask = async (e: React.FormEvent) => {
    e.preventDefault();

    if (mode === 'run' && autoUpload && uploadSuffixErr) {
      pushToast({ type: 'error', title: '上传后缀格式无效', detail: uploadSuffixErr });
      return;
    }
    if (encoderSettingsErr) {
      setAdvancedOpen(true);
      pushToast({ type: 'error', title: '自定义编码参数格式无效', detail: encoderSettingsErr });
      return;
    }
    const effectiveDispatchMode: DispatchMode = isLockedToNode ? 'pinned' : dispatchMode;
    const effectiveTargetNode = isLockedToNode ? session.trim() : targetNode.trim();

    if (effectiveDispatchMode === 'pinned') {
      if (!effectiveTargetNode) {
        pushToast({ type: 'error', title: '请选择目标算力节点' });
        return;
      }
      const targetCand = nodeCandidates.find((n) => n.node_key === effectiveTargetNode);
      const allowUndeployedTarget =
        isLockedToNode ||
        (isEditing && editTask?.dispatch.mode === 'pinned' && editTask?.dispatch.target_node === effectiveTargetNode);
      if (!allowUndeployedTarget && targetCand && !targetCand.jasna_installed) {
        pushToast({ type: 'error', title: '该节点尚未部署 Jasna，禁止选择' });
        return;
      }
    }
    const validPoolNodes =
      nodeCandidates.length > 0
        ? candidateNodes.filter((k) => installedNodeKeySet.has(k))
        : candidateNodes;
    if (effectiveDispatchMode === 'pool' && validPoolNodes.length === 0) {
      pushToast({ type: 'error', title: '请至少选择一个已部署 Jasna 的算力节点' });
      return;
    }

    const isNodeLocalInput =
      effectiveDispatchMode === 'pinned' &&
      (inputSource === 'remote' || inputSource === 'batch' || inputSource === 'dir');
    const dispatchPolicy: DispatchPolicy = {
      mode: effectiveDispatchMode,
      target_node: effectiveDispatchMode === 'pinned' ? effectiveTargetNode : undefined,
      target_gpu: effectiveDispatchMode === 'pinned' && supportsMultiGPU ? gpuIndex.trim() || undefined : undefined,
      target_key_id: targetKeyId.trim() || undefined,
      candidate_nodes: effectiveDispatchMode === 'pool' ? validPoolNodes : undefined,
      allow_auto_reassign: effectiveDispatchMode !== 'pinned' ? allowAutoReassign : false,
      max_retries:
        effectiveDispatchMode === 'pinned'
          ? isNodeLocalInput
            ? 0
            : 3
          : allowAutoReassign
          ? 3
          : 0,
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
            upscale_height: upscale === 'none' ? 0 : upscaleHeight,
            encoder_settings: encoderSettings.trim(),
            auto_upload: mode === 'run' && autoUpload,
            upload_mode: mode === 'run' && autoUpload ? '' : 'none',
            upload_suffix: normalizeUploadSuffix(uploadSuffix),
            drive_dest: undefined,
            local_copy_dir: undefined,
            output_dir: undefined,
            output_path: undefined,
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

    const effectiveSplitMode: SplitMode = mode === 'trial' ? 'split' : splitMode;

    const payload: PublishTasksRequest = {
      title: taskTitle.trim() || undefined,
      split_mode: inputs.length > 1 ? effectiveSplitMode : 'split',
      input_source: inputSource,
      inputs: inputSource !== 'dir' ? inputs : undefined,
      input_dir: inputSource === 'dir' ? inputDir.trim() : undefined,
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
      upscale_height: upscale === 'none' ? 0 : upscaleHeight,
      encoder_settings: encoderSettings.trim(),
      auto_upload: mode === 'run' && autoUpload,
      upload_mode: mode === 'run' && autoUpload ? '' : 'none',
      upload_suffix: normalizeUploadSuffix(uploadSuffix),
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
        title: isLockedToNode
          ? `已创建 ${res.tasks.length} 个任务`
          : `已发布 ${res.tasks.length} 个任务到本地任务池`,
        detail: isLockedToNode
          ? dispatchedCnt > 0
            ? `${dispatchedCnt} 个已立即在当前节点启动${pendingCnt > 0 ? `，${pendingCnt} 个排队等待当前节点空闲` : ''}`
            : '已加入当前节点任务队列，待空闲槽位后自动执行'
          : dispatchedCnt > 0
          ? `${dispatchedCnt} 个已立即分配到算力节点运行${pendingCnt > 0 ? `，${pendingCnt} 个排队等待空闲节点` : ''}`
          : '已保存完整配置并排队等待算力节点就绪（可随时调整节点策略）',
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

  const advancedSidePanelContent = (
    <div className="space-y-3.5 text-xs">
      {/* A. Companion Bundles (Cards: 2 cols in 560px side panel) */}
      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-1">
          <div className="flex items-center gap-1.5 font-semibold text-slate-800 dark:text-slate-200">
            <Sparkles className="w-3.5 h-3.5 text-amber-500" />
            <span>推荐配套参数方案（点击套用）</span>
          </div>
          <span className="text-[10px] text-slate-500 dark:text-slate-400">
            不改动模型与输入源
          </span>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          {JASNA_ADVANCED_COMPANION_BUNDLES.map((bundle) => {
            const isActive = activeCompanionBundleId === bundle.id;
            return (
              <button
                key={bundle.id}
                type="button"
                onClick={() => applyCompanionBundle(bundle)}
                className={`flex flex-col justify-between h-full text-left rounded-xl border p-2.5 transition-colors cursor-pointer ${
                  isActive
                    ? 'border-amber-500/70 bg-amber-500/10 ring-1 ring-amber-500/30'
                    : 'border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 hover:border-slate-300 dark:hover:border-slate-700'
                }`}
              >
                <div>
                  <div className="flex items-center justify-between gap-1.5">
                    <span className="font-semibold text-slate-900 dark:text-slate-100 truncate">
                      {bundle.name}
                    </span>
                    <span
                      className={`text-[10px] px-1.5 py-0.5 rounded-full font-semibold shrink-0 whitespace-nowrap ${
                        isActive
                          ? 'bg-amber-500 text-slate-950'
                          : 'bg-slate-200/80 dark:bg-slate-800 text-slate-600 dark:text-slate-300'
                      }`}
                    >
                      {isActive ? '已应用' : bundle.badge}
                    </span>
                  </div>
                  <div className="text-[11px] font-mono text-slate-600 dark:text-slate-300 mt-1 leading-snug">
                    {bundle.summary}
                  </div>
                </div>
                <div className="text-[10px] text-slate-500 dark:text-slate-400 mt-1.5 leading-snug">
                  {bundle.companionHint}
                </div>
              </button>
            );
          })}
        </div>
      </div>

      {/* B. Dynamic Tips */}
      {advancedTips.length > 0 && (
        <div className="space-y-1.5">
          {advancedTips.map((tip, idx) => (
            <div
              key={`${tip.level}-${idx}`}
              className={`flex items-start gap-2 rounded-lg border px-2.5 py-2 text-[11px] leading-relaxed ${
                tip.level === 'warning'
                  ? 'border-amber-500/40 bg-amber-500/10 text-amber-800 dark:text-amber-300'
                  : 'border-sky-500/30 bg-sky-500/5 text-sky-800 dark:text-sky-300'
              }`}
            >
              {tip.level === 'warning' ? (
                <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
              ) : (
                <Info className="w-3.5 h-3.5 shrink-0 mt-0.5" />
              )}
              <span>{tip.text}</span>
            </div>
          ))}
        </div>
      )}

      {/* C. Group 1: Video Encoding & Quality */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-white/80 dark:bg-slate-900/60 p-3 space-y-2.5">
        <div className="flex items-center justify-between gap-2 border-b border-slate-200/70 dark:border-slate-800 pb-1.5">
          <span className="font-semibold text-slate-800 dark:text-slate-200">1. 视频编码与画质</span>
          <span className="text-[10px] text-slate-500 dark:text-slate-400">成片导出压缩设置</span>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-12 gap-2.5 items-start">
          <div className="sm:col-span-5 space-y-1">
            <div className="flex items-center gap-1.5">
              <label className="block text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                视频编码 (--codec)
              </label>
              <HelpTooltip
                title="视频编码 (--codec)"
                tone={codec === 'av1' ? 'warning' : 'default'}
                content={
                  <>
                    <p>{selectedCodecMeta.desc}</p>
                    <p className="text-slate-400">
                      对比：HEVC 均衡省体积（全卡通用）；H.264 兼容性最佳但文件大 30–50%；AV1 压缩率最高但仅 L4 / G4 / RTX 40·50 支持。
                    </p>
                  </>
                }
              />
            </div>
            <select
              value={codec}
              onChange={(e) => {
                const nextCodec = e.target.value;
                setCodec(nextCodec);
                if (nextCodec !== 'av1' && cq > 51) setCq(51);
              }}
              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1.5"
            >
              {JASNA_CODEC_OPTIONS.map((c) => (
                <option key={c.value} value={c.value}>
                  {c.label}
                </option>
              ))}
            </select>
          </div>

          <div className="sm:col-span-7 space-y-1">
            <div className="flex items-center justify-between gap-1.5">
              <div className="flex items-center gap-1.5 min-w-0">
                <label className="text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                  CQ 质量 (1–{selectedCodecMeta.maxCq})
                </label>
                <HelpTooltip
                  title={`CQ 质量（推荐 ${cqGuidance.recommendedRange}）`}
                  tone={cqGuidance.status === 'optimal' ? 'default' : 'warning'}
                  content={
                    <>
                      <p>{cqGuidance.text}</p>
                      <p className="text-slate-400">
                        各编码参考区间：HEVC 18–22（18 精修 / 20 均衡）、H.264 18–21、AV1 24–30。
                      </p>
                    </>
                  }
                />
              </div>
              <span className="text-[10px] text-slate-500 dark:text-slate-400 whitespace-nowrap">
                推荐 {cqGuidance.recommendedRange}
              </span>
            </div>
            <div className="flex items-center gap-1">
              <input
                type="number"
                min={1}
                max={selectedCodecMeta.maxCq}
                value={cq}
                onChange={(e) => {
                  const rawVal = Number(e.target.value);
                  const maxCQ = selectedCodecMeta.maxCq;
                  setCq(!Number.isFinite(rawVal) || rawVal <= 0 ? 20 : Math.min(maxCQ, Math.max(1, Math.round(rawVal))));
                }}
                className="w-14 shrink-0 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-1.5 py-1.5 font-mono text-center"
              />
              <div className="flex-1 min-w-0 grid grid-cols-3 gap-1">
                {selectedCodecMeta.quickCqs.map((q) => (
                  <button
                    key={q.value}
                    type="button"
                    onClick={() => setCq(q.value)}
                    className={`px-1 py-1.5 rounded-lg text-[11px] font-mono whitespace-nowrap text-center cursor-pointer border transition-colors ${
                      cq === q.value
                        ? 'bg-emerald-500/15 border-emerald-500/50 text-emerald-600 dark:text-emerald-400 font-semibold'
                        : 'border-slate-200 dark:border-slate-800 bg-slate-100/80 dark:bg-slate-950 text-slate-600 dark:text-slate-400 hover:border-slate-300 dark:hover:border-slate-700'
                    }`}
                  >
                    {q.value} {q.tag}
                  </button>
                ))}
              </div>
            </div>
          </div>
        </div>

        <div className="space-y-1">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 min-w-0">
              <label className="text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                自定义编码参数 (--encoder-settings)
              </label>
              <HelpTooltip
                title="自定义编码参数 (--encoder-settings)"
                tone={encoderSettingsErr ? 'warning' : 'default'}
                content={
                  <>
                    <p>
                      透传给底层编码器（如 NVENC）：p1 最快 → p7 压缩效率最高，日常推荐{' '}
                      <span className="font-mono text-amber-300">preset=p5</span> 或{' '}
                      <span className="font-mono text-amber-300">preset=p6</span>。
                    </p>
                    <p className="text-slate-400">
                      多个参数请用英文逗号分隔且严禁含空格，例如 preset=p6,rc-lookahead=32。
                    </p>
                  </>
                }
              />
            </div>
            <div className="flex items-center gap-1 shrink-0">
              {JASNA_ENCODER_SETTINGS_PRESETS.map((p) => {
                const active = encoderSettings.trim() === p.value;
                const shortBtn = p.value === '' ? '默认' : p.value.replace('preset=', '');
                return (
                  <button
                    key={p.label}
                    type="button"
                    title={p.hint}
                    onClick={() => setEncoderSettings(p.value)}
                    className={`px-1.5 py-0.5 rounded-md text-[10px] font-mono whitespace-nowrap cursor-pointer border transition-colors ${
                      active
                        ? 'bg-amber-500/15 border-amber-500/50 text-amber-700 dark:text-amber-300 font-semibold'
                        : 'border-slate-200 dark:border-slate-800 bg-slate-100/80 dark:bg-slate-950 text-slate-600 dark:text-slate-400 hover:border-slate-300 dark:hover:border-slate-700'
                    }`}
                  >
                    {shortBtn}
                  </button>
                );
              })}
            </div>
          </div>
          <input
            value={encoderSettings}
            onChange={(e) => setEncoderSettings(e.target.value)}
            placeholder="留空默认；如 preset=p6,rc-lookahead=32（勿含空格）"
            spellCheck={false}
            className={`w-full rounded-lg border bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5 font-mono ${
              encoderSettingsErr ? 'border-rose-500/80 focus:outline-none ring-1 ring-rose-500/30' : 'border-slate-300 dark:border-slate-700'
            }`}
          />
          {encoderSettingsErr && <p className="text-[11px] text-rose-500">{encoderSettingsErr}</p>}
        </div>
      </div>

      {/* D. Group 2: LTX Inference Details */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-white/80 dark:bg-slate-900/60 p-3 space-y-2.5">
        <div className="flex items-center justify-between gap-2 border-b border-slate-200/70 dark:border-slate-800 pb-1.5">
          <span className="font-semibold text-slate-800 dark:text-slate-200">2. LTX 推理细节</span>
          <span className="text-[10px] text-slate-500 dark:text-slate-400">
            {isLtxModel ? '仅对 LTX 模型生效' : 'BasicVSR++ 不生效'}
          </span>
        </div>

        <div className={`space-y-2.5 ${!isLtxModel ? 'opacity-60' : ''}`}>
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
            <div className="space-y-1">
              <div className="flex items-center gap-1">
                <label className="block text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                  Overlap 帧
                </label>
                <HelpTooltip
                  title="Overlap 重叠帧 (--ltx-overlap)"
                  content={
                    <>
                      <p>{selectedOverlapMeta.desc}</p>
                      <p className="text-slate-400">
                        17 帧为官方默认且最快；快切或高速动作镜头若边界闪烁可升至 33 帧；41/49 帧耗时明显上升。
                      </p>
                    </>
                  }
                />
              </div>
              <select
                value={ltxOverlap}
                onChange={(e) => setLtxOverlap(Number(e.target.value))}
                className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1.5"
              >
                {JASNA_LTX_OVERLAP_OPTIONS.map((o) => (
                  <option key={o.value} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </select>
            </div>

            <div className="space-y-1">
              <div className="flex items-center gap-1">
                <label className="block text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                  VAE 编码器
                </label>
                <HelpTooltip
                  title="VAE 编码器 (Encoder)"
                  tone={vaeEncoder === 'max' ? 'warning' : 'default'}
                  content={
                    <>
                      <p>{autoVaeText}</p>
                      <p className="text-slate-400">
                        full 最锐利最慢；half 速度与画质均衡；max 表示最快速度模式（略柔和），并非最高画质。
                      </p>
                    </>
                  }
                />
              </div>
              <select
                value={vaeEncoder}
                onChange={(e) => setVaeEncoder(e.target.value)}
                className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1.5"
              >
                {JASNA_LTX_VAE_OPTIONS.map((v) => (
                  <option key={v.value} value={v.value}>
                    {v.shortLabel}
                  </option>
                ))}
              </select>
            </div>

            <div className="space-y-1">
              <div className="flex items-center gap-1">
                <label className="block text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                  VAE 解码器
                </label>
                <HelpTooltip
                  title="VAE 解码器 (Decoder)"
                  tone={vaeDecoder === 'max' ? 'warning' : 'default'}
                  content={
                    <>
                      <p>{autoVaeText}</p>
                      <p className="text-slate-400">
                        full 最锐利最慢；half 速度与画质均衡；max 表示最快速度模式（略柔和），并非最高画质。
                      </p>
                    </>
                  }
                />
              </div>
              <select
                value={vaeDecoder}
                onChange={(e) => setVaeDecoder(e.target.value)}
                className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1.5"
              >
                {JASNA_LTX_VAE_OPTIONS.map((v) => (
                  <option key={v.value} value={v.value}>
                    {v.shortLabel}
                  </option>
                ))}
              </select>
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            <label
              className={`flex items-center justify-between gap-2 rounded-xl border px-2.5 py-2 cursor-pointer transition-colors ${
                ltxFast
                  ? 'border-amber-500/50 bg-amber-500/10'
                  : 'border-slate-200 dark:border-slate-800 bg-slate-50/80 dark:bg-slate-950/60 hover:border-slate-300 dark:hover:border-slate-700'
              }`}
            >
              <div className="flex items-center gap-2 min-w-0">
                <input
                  type="checkbox"
                  checked={ltxFast}
                  onChange={(e) => setLtxFast(e.target.checked)}
                  className="accent-amber-500 shrink-0"
                />
                <span className="font-semibold text-slate-800 dark:text-slate-200 truncate font-mono">
                  --ltx-fast
                </span>
              </div>
              <HelpTooltip
                title="--ltx-fast（NVFP4 极速量化）"
                tone={ltxFast ? 'warning' : 'default'}
                content={
                  <>
                    <p>推理步提速约 1.4×（整体约快 10%），细节略有妥协。</p>
                    <p className="text-amber-300">
                      硬件限制：仅支持 RTX 50 / Blackwell（如 Colab G4），T4 / L4 / RTX 40 开启会报错失败。
                    </p>
                  </>
                }
              />
            </label>

            <label
              className={`flex items-center justify-between gap-2 rounded-xl border px-2.5 py-2 cursor-pointer transition-colors ${
                ltxLargeCanvas
                  ? 'border-sky-500/50 bg-sky-500/10'
                  : 'border-slate-200 dark:border-slate-800 bg-slate-50/80 dark:bg-slate-950/60 hover:border-slate-300 dark:hover:border-slate-700'
              }`}
            >
              <div className="flex items-center gap-2 min-w-0">
                <input
                  type="checkbox"
                  checked={ltxLargeCanvas}
                  onChange={(e) => setLtxLargeCanvas(e.target.checked)}
                  className="accent-amber-500 shrink-0"
                />
                <span className="font-semibold text-slate-800 dark:text-slate-200 truncate font-mono">
                  --ltx-large-canvas
                </span>
              </div>
              <HelpTooltip
                title="--ltx-large-canvas（大画幅上下文）"
                content={
                  <>
                    <p>显著增强特写/大面积遮挡与 4K 画面细节，但耗时约增至 2–3×。</p>
                    <p className="text-slate-400">
                      显存要求：需约 ≥ 9 GB 空闲显存（推荐 L4 24GB / G4 96GB），显存不足片段会自动回退标准画布。
                    </p>
                  </>
                }
              />
            </label>
          </div>
        </div>
      </div>

      {/* E. Group 3: Super-Resolution Upscale */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-white/80 dark:bg-slate-900/60 p-3 space-y-2.5">
        <div className="flex items-center justify-between gap-2 border-b border-slate-200/70 dark:border-slate-800 pb-1.5">
          <span className="font-semibold text-slate-800 dark:text-slate-200">3. 超分增强参数</span>
          <span className="text-[10px] text-slate-500 dark:text-slate-400">原片已清晰可保持不超分</span>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
          <div className="space-y-1">
            <div className="flex items-center gap-1.5">
              <label className="block text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                超分算法 (--upscale)
              </label>
              <HelpTooltip
                title="超分算法 (--upscale)"
                tone={upscale === 'rtx-super-res' ? 'warning' : 'default'}
                content={
                  <>
                    <p>{selectedUpscaleMeta.desc}</p>
                    <p className="text-slate-400">
                      选型建议：原片 1080p+ 保持 none；追求速度选 span；追求精细纹理选 realplksr（建议 L4/G4 + 低 CQ）；rtx-super-res 需较新驱动。
                    </p>
                  </>
                }
              />
            </div>
            <select
              value={upscale}
              onChange={(e) => setUpscale(e.target.value)}
              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1.5"
            >
              {JASNA_UPSCALE_OPTIONS.map((u) => (
                <option key={u.value} value={u.value}>
                  {u.label}
                </option>
              ))}
            </select>
          </div>

          <div className="space-y-1">
            <div className="flex items-center gap-1.5">
              <label className="block text-[11px] font-medium text-slate-600 dark:text-slate-300 whitespace-nowrap">
                目标高度 (--upscale-height)
              </label>
              <HelpTooltip
                title="超分目标高度 (--upscale-height)"
                content={
                  <p>
                    {upscale === 'none'
                      ? '当前未开启超分（none），此项不会下发；选择 span / realplksr / rtx-super-res 后生效。'
                      : selectedUpscaleHeightMeta.desc}
                  </p>
                }
              />
            </div>
            <select
              value={upscale === 'none' ? '' : upscaleHeight}
              disabled={upscale === 'none'}
              onChange={(e) => setUpscaleHeight(Number(e.target.value))}
              className={`w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1.5 ${
                upscale === 'none' ? 'opacity-50 cursor-not-allowed' : ''
              }`}
            >
              {upscale === 'none' ? (
                <option value="">保持原分辨率（未启用超分）</option>
              ) : (
                JASNA_UPSCALE_HEIGHT_OPTIONS.map((h) => (
                  <option key={h.value} value={h.value}>
                    {h.label}
                  </option>
                ))
              )}
            </select>
          </div>
        </div>
      </div>
    </div>
  );

  return (
    <>
      <Modal
        open={open}
        onClose={onClose}
        maxWidth="3xl"
        expandedMaxWidth="7xl"
        sidePanelOpen={advancedOpen}
        sidePanelClassName="lg:w-[560px]"
        sidePanelTitle="高级编码 / LTX / 超分参数"
        sidePanelSubtitle={advancedSummaryText}
        sidePanelExtra={
          <button
            type="button"
            onClick={() => setAdvancedOpen(false)}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-200 dark:border-slate-700 text-[11px] text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <ChevronLeft className="w-3.5 h-3.5" />
            收起
          </button>
        }
        sidePanel={advancedSidePanelContent}
        busy={submitting}
        closeOnBackdrop={!videoPickerOpen}
        closeOnEsc={!videoPickerOpen}
        bodyClassName="p-0"
        title={
          <div className="flex flex-wrap items-center gap-2">
            <span>{isEditing ? `编辑任务 (${editTask?.id})` : isLockedToNode ? '新建视频任务' : '发布多节点视频任务'}</span>
            {isLockedToNode ? (
              (effectiveTargetNodeObj?.name || effectiveCandidateObj?.name || session) && (
                <span className="text-[11px] px-2 py-0.5 rounded-full font-mono font-semibold border border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400">
                  {effectiveTargetNodeObj?.name || effectiveCandidateObj?.name || session}
                </span>
              )
            ) : (
              <span
                className={`text-[11px] px-2 py-0.5 rounded-full font-mono font-semibold border ${
                  freeSlotsInScope > 0
                    ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
                    : 'border-amber-500/40 bg-amber-500/15 text-amber-700 dark:text-amber-400'
                }`}
              >
                就绪节点 {readyCount}/{scopedCandidates.length}
              </span>
            )}
          </div>
        }
        headerExtra={
          <div className="flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-950 p-1 text-xs">
            <button
              type="button"
              onClick={() => setMode('run')}
              className={`px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                mode === 'run' ? 'bg-emerald-500 text-slate-950' : 'text-slate-600 dark:text-slate-400'
              }`}
            >
              正式修复
            </button>
            <button
              type="button"
              onClick={() => {
                setMode('trial');
                setSplitMode('split');
                if (inputSource === 'dir') {
                  setInputSource(dispatchMode === 'pinned' ? 'remote' : 'url');
                }
                if (!model.startsWith('ltx')) setModel('ltx-undistilled');
              }}
              className={`px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                mode === 'trial' ? 'bg-amber-500 text-slate-950' : 'text-slate-600 dark:text-slate-400'
              }`}
            >
              试用测速 (trial)
            </button>
          </div>
        }
        footer={
          <div className="flex items-center justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2.5 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              form="jasna-create-task-form"
              disabled={submitting}
              className={`inline-flex items-center justify-center gap-2 px-5 py-2.5 rounded-xl text-slate-950 text-xs sm:text-sm font-bold disabled:opacity-40 cursor-pointer ${
                freeSlotsInScope > 0 ? 'bg-emerald-500 hover:bg-emerald-400' : 'bg-amber-500 hover:bg-amber-400'
              }`}
            >
              {submitting ? <Loader2 className="w-4 h-4 animate-spin" /> : <Play className="w-4 h-4 fill-current" />}
              {isEditing
                ? '保存修改'
                : isLockedToNode
                ? freeSlotsInScope > 0
                  ? '创建并启动任务'
                  : '加入当前节点队列'
                : freeSlotsInScope > 0
                ? '发布并自动调度'
                : '发布到本地队列（等待空闲节点）'}
            </button>
          </div>
        }
      >
        <form id="jasna-create-task-form" onSubmit={handleSubmitTask} className="p-4 sm:p-5 space-y-4">
          {/* Section 1: Dispatch Strategy */}
          {!isLockedToNode && (
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-semibold flex items-center gap-1.5 text-slate-700 dark:text-slate-300">
                <Network className="w-3.5 h-3.5 text-amber-600 dark:text-amber-400" />
                算力节点分配策略（完整任务配置自动保存在本地）
              </span>
              <div className="flex items-center gap-1 rounded-lg bg-slate-200/70 dark:bg-slate-900 p-0.5 text-xs">
                {(
                  [
                    { key: 'auto', label: '自动分配' },
                    { key: 'pool', label: '自定义池' },
                    { key: 'pinned', label: '单节点' },
                  ] as const
                ).map((opt) => {
                  const lockedOut = editingNodeLocal && opt.key !== 'pinned';
                  return (
                    <button
                      key={opt.key}
                      type="button"
                      disabled={lockedOut}
                      title={lockedOut ? '节点本地文件/目录任务仅限原指定节点执行' : undefined}
                      onClick={() => {
                        if (!lockedOut) setDispatchMode(opt.key);
                      }}
                      className={`px-2.5 py-1 rounded-md font-medium cursor-pointer transition-colors disabled:opacity-40 disabled:cursor-not-allowed ${
                        dispatchMode === opt.key
                          ? 'bg-amber-500 text-slate-950 font-semibold'
                          : 'text-slate-600 dark:text-slate-400 hover:text-slate-900 dark:hover:text-slate-200'
                      }`}
                    >
                      {opt.label}
                    </button>
                  );
                })}
              </div>
            </div>

            {editingNodeLocal && (
              <div className="text-[11px] text-amber-700 dark:text-amber-300 rounded-lg border border-amber-500/30 bg-amber-500/10 px-2.5 py-1.5">
                当前任务引用了节点本地文件或目录，已锁定为「指定原节点」执行；如需切换其他节点，请复用参数后改用 URL 直链、rclone 或共享路径重新发布。
              </div>
            )}

            {dispatchMode === 'auto' && (
              <div className="text-[11px] text-slate-600 dark:text-slate-400 leading-relaxed">
                系统自动筛选所有「配置完整」的在线节点，按 GPU 负载与显存余量综合打分派发；工作目录、暂存目录与成品输出路径由实际执行节点自身配置控制。
              </div>
            )}

            {(jasnaKeys?.keys || []).some((k) => k.enabled) && (
              <div className="flex flex-wrap items-center gap-2 pt-1">
                <label className="text-[11px] text-slate-500 shrink-0">指定 Jasna Key（可选）</label>
                <select
                  value={targetKeyId}
                  onChange={(e) => setTargetKeyId(e.target.value)}
                  className="flex-1 min-w-[200px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs"
                >
                  <option value="">自动选择（按 Key 空闲进程与绑定节点均衡调度）</option>
                  {(jasnaKeys?.keys || [])
                    .filter((k) => k.enabled)
                    .map((k) => (
                      <option key={k.id} value={k.id}>
                        {k.name} ({k.masked_code} · 进程 {k.active_processes}/{k.max_slots ?? 3} · 设备{' '}
                        {k.active_devices}/{k.max_slots ?? 3})
                      </option>
                    ))}
                </select>
              </div>
            )}

            {dispatchMode === 'pool' && (
              <div className="space-y-2">
                <div className="flex items-center justify-between text-[11px] text-slate-600 dark:text-slate-400">
                  <span>
                    勾选允许参与自动调度的算力节点（{candidateNodes.length}/{installedNodeCandidates.length}）：
                  </span>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() =>
                        setCandidateNodes(
                          sortedNodeCandidates
                            .filter((n) => (mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run))
                            .map((n) => n.node_key)
                        )
                      }
                      className="text-amber-600 dark:text-amber-400 hover:underline cursor-pointer"
                    >
                      仅选就绪节点
                    </button>
                    <button
                      type="button"
                      onClick={() => setCandidateNodes(installedNodeCandidates.map((n) => n.node_key))}
                      className="text-sky-600 dark:text-sky-400 hover:underline cursor-pointer"
                    >
                      全选已部署
                    </button>
                  </div>
                </div>
                  {sortedNodeCandidates.length === 0 ? (
                    <div className="text-[11px] text-slate-500 py-2">暂无已配置的在线算力节点</div>
                  ) : (
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 max-h-36 overflow-y-auto">
                      {sortedNodeCandidates.map((n) => {
                        const disabled = !n.jasna_installed;
                        const checked = !disabled && candidateNodes.includes(n.node_key);
                        const ready = mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run;
                        const statusBadge = disabled
                          ? n.deploy_busy
                            ? '部署中 (不可选)'
                            : !n.overview_ready && n.online
                            ? '探测中 (不可选)'
                            : '未部署 Jasna (不可选)'
                          : n.dispatch_disabled
                          ? '已停用'
                          : n.eligible_for_run
                          ? (n.free_slots ?? 0) > 0
                            ? '已就绪'
                            : '满负荷'
                          : mode === 'trial' && n.eligible_for_trial && !n.activated
                          ? '未激活 (仅试用)'
                          : n.ineligible_reasons?.[0] || '未就绪';
                        return (
                          <label
                            key={n.node_key}
                            className={`flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg border text-xs ${
                              disabled
                                ? 'opacity-50 cursor-not-allowed border-slate-200 dark:border-slate-800 bg-slate-100/60 dark:bg-slate-950/40'
                                : checked
                                ? 'cursor-pointer border-amber-500/50 bg-amber-500/10'
                                : 'cursor-pointer border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900'
                            }`}
                          >
                            <span className="flex items-center gap-2 min-w-0">
                              <input
                                type="checkbox"
                                disabled={disabled}
                                checked={checked}
                                onChange={() => !disabled && togglePoolCandidate(n.node_key)}
                                className="accent-amber-500 disabled:cursor-not-allowed"
                              />
                              <span className="truncate font-medium">{n.name}</span>
                            </span>
                            <span
                              className={`text-[10px] px-1.5 py-0.5 rounded font-mono shrink-0 ${
                                ready
                                  ? n.eligible_for_run && (n.free_slots ?? 0) <= 0
                                    ? 'bg-amber-500/15 text-amber-400'
                                    : 'bg-emerald-500/15 text-emerald-400'
                                  : 'bg-slate-700/40 text-slate-400'
                              }`}
                              title={n.ineligible_reasons?.join('；')}
                            >
                              {statusBadge}
                            </span>
                          </label>
                        );
                      })}
                    </div>
                  )}
                </div>
              )}

              {dispatchMode === 'pinned' && (
                <div className="space-y-2 text-xs">
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                    <div>
                      <label className="block text-[11px] text-slate-500 mb-1">目标算力节点</label>
                      <select
                        value={targetNode}
                        disabled={editingNodeLocal}
                        onChange={(e) => setTargetNode(e.target.value)}
                        className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs disabled:opacity-60"
                      >
                        <option value="">-- 请选择算力节点 --</option>
                        {sortedNodeCandidates.map((n) => {
                          const disabled =
                            !n.jasna_installed &&
                            !(isEditing && editTask?.dispatch.mode === 'pinned' && n.node_key === editTask.dispatch.target_node);
                          const statusText = disabled
                            ? n.deploy_busy
                              ? '部署中 (不可选)'
                              : !n.overview_ready && n.online
                              ? '探测中 (不可选)'
                              : '未部署 Jasna (不可选)'
                            : n.dispatch_disabled
                            ? '已停用'
                            : n.eligible_for_run
                            ? (n.free_slots ?? 0) > 0
                              ? '已就绪'
                              : `满负荷 (${n.ineligible_reasons?.[0] || '暂无可用算力'})`
                            : mode === 'trial' && n.eligible_for_trial && !n.activated
                            ? '未激活 (仅试用)'
                            : n.ineligible_reasons?.[0] || '未就绪';
                          return (
                            <option key={n.node_key} value={n.node_key} disabled={disabled}>
                              {n.name} - {statusText}
                            </option>
                          );
                        })}
                        {allSessions
                          .filter((s) => !s.is_orphan && !nodeCandidates.some((c) => c.node_key === (s.key || s.name)))
                          .map((s) => {
                            const k = s.key || s.name;
                            return (
                              <option key={k} value={k} disabled={nodeCandidates.length > 0}>
                                {s.name} ({s.status}{nodeCandidates.length > 0 ? ' / 未部署 Jasna 不可选' : ''})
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
                  {effectiveTargetSessionKey && (
                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-2 rounded-lg border border-slate-200 dark:border-slate-800 bg-white/70 dark:bg-slate-900/60 px-2.5 py-1.5 text-[11px] font-mono text-slate-400">
                      <div className="truncate" title={nodeWorkBase}>工作目录: {nodeWorkBase}</div>
                      <div className="truncate" title={nodeDownloadDir}>暂存目录: {nodeDownloadDir}</div>
                      <div className="truncate" title={nodeOutputDir || `${nodeWorkBase}/jasna-jobs/<task>`}>
                        输出目录: {nodeOutputDir || `${nodeWorkBase}/jasna-jobs/<task>`}
                      </div>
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
          )}

          {isLockedToNode && effectiveCandidateObj && !effectiveCandidateObj.jasna_installed && (
            <div className="flex items-start gap-2 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-2 text-[11px] text-amber-700 dark:text-amber-300">
              <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5 text-amber-500 dark:text-amber-400" />
              <span>
                当前节点尚未完成 Jasna 部署，创建后的任务将暂存在本节点队列中，待部署并激活完成后自动启动执行。
              </span>
            </div>
          )}

            {/* Presets Bar */}
            {!isEditing && (
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-2.5">
                <div className="flex flex-col lg:flex-row lg:items-center gap-2 text-xs">
                  <div className="lg:w-[40%] flex items-center gap-2 min-w-0">
                    <span className="font-semibold flex items-center gap-1.5 text-slate-700 dark:text-slate-300 shrink-0 whitespace-nowrap">
                      <Bookmark className="w-3.5 h-3.5 text-amber-600 dark:text-amber-400" />
                      参数预设
                    </span>
                    <select
                      value={selectedPresetId}
                      disabled={presets.length === 0}
                      onChange={(e) => {
                        const nextId = e.target.value;
                        if (!nextId) {
                          setSelectedPresetId('');
                          setPresetNameInput('');
                          return;
                        }
                        const target = presets.find((p) => p.id === nextId);
                        if (target) applyPresetFields(target);
                      }}
                      className={`flex-1 min-w-0 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs ${
                        presets.length === 0 ? 'opacity-60 cursor-not-allowed text-slate-400' : 'text-slate-800 dark:text-slate-200'
                      }`}
                    >
                      <option value="">
                        {presets.length > 0 ? '选择已保存预设（不套用）' : '暂无已保存预设'}
                      </option>
                      {presets.map((p) => (
                        <option key={p.id} value={p.id}>
                          {p.name} ({p.model} · .{p.output_format})
                        </option>
                      ))}
                    </select>
                  </div>

                  <div className="lg:flex-1 flex flex-wrap items-center gap-1.5 min-w-0">
                    <input
                      value={presetNameInput}
                      onChange={(e) => setPresetNameInput(e.target.value)}
                      placeholder="输入预设名称（如：LTX 最高画质 + rclone）"
                      className="flex-1 min-w-[96px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs"
                    />
                    <button
                      type="button"
                      disabled={savingPreset || !cfgMeta}
                      onClick={() => void handleSaveNewPreset()}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-amber-500/20 text-amber-700 dark:text-amber-300 hover:bg-amber-500/30 border border-amber-500/30 text-xs font-medium disabled:opacity-40 cursor-pointer whitespace-nowrap shrink-0"
                    >
                      {savingPreset ? <Loader2 className="w-3 h-3 animate-spin" /> : <Plus className="w-3.5 h-3.5" />}
                      保存新预设
                    </button>
                    {selectedPresetId && (
                      <>
                        <button
                          type="button"
                          disabled={savingPreset || !cfgMeta}
                          onClick={() => void handleUpdateSelectedPreset()}
                          className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-sky-500/15 text-sky-600 dark:text-sky-400 hover:bg-sky-500/25 border border-sky-500/30 text-xs font-medium disabled:opacity-40 cursor-pointer whitespace-nowrap shrink-0"
                        >
                          <CheckCircle2 className="w-3.5 h-3.5" /> 更新
                        </button>
                        <button
                          type="button"
                          disabled={savingPreset || !cfgMeta}
                          onClick={() => void handleDeleteSelectedPreset()}
                          className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-rose-500/15 text-rose-600 dark:text-rose-400 hover:bg-rose-500/25 border border-rose-500/30 text-xs font-medium disabled:opacity-40 cursor-pointer whitespace-nowrap shrink-0"
                        >
                          <Trash2 className="w-3.5 h-3.5" /> 删除
                        </button>
                      </>
                    )}
                  </div>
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
                        const tabDisabled = mode === 'trial' && tab.key === 'dir';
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
                    <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-500">
                      <span>分配到节点后自动断点续传下载并校验视频流（单次最多 50 条）</span>
                      <div className="flex flex-wrap items-center gap-2 font-mono">
                        {parsedUrlResult.invalid.length > 0 && (
                          <span className="text-rose-600 dark:text-rose-400">
                            忽略 {parsedUrlResult.invalid.length} 条无效链接
                          </span>
                        )}
                        {parsedUrlResult.truncated > 0 && (
                          <span className="text-amber-600 dark:text-amber-400">
                            已截断超出 {parsedUrlResult.truncated} 条
                          </span>
                        )}
                        <span className="text-amber-600 dark:text-amber-400">
                          已识别 {parsedMultiItems.length} 条链接
                        </span>
                      </div>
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
                      <span className="font-mono text-amber-600 dark:text-amber-400">已识别 {parsedMultiItems.length} 项</span>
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
                      <span className="font-mono text-amber-600 dark:text-amber-400">已识别 {parsedMultiItems.length} 项</span>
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
                        placeholder="/content/inputs"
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
                {parsedMultiItems.length > 1 && (
                  <div className="rounded-xl border border-sky-500/30 bg-sky-500/10 px-3 py-2 space-y-2 text-xs">
                    <div className="text-sky-300 font-medium">
                      {mode === 'trial'
                        ? isLockedToNode
                          ? `检测到 ${parsedMultiItems.length} 部影片，试用测速将拆分为独立任务依次执行：`
                          : `检测到 ${parsedMultiItems.length} 部影片，试用测速将拆分为独立任务并行分发：`
                        : isLockedToNode
                        ? `检测到 ${parsedMultiItems.length} 部影片，请选择任务处理方式：`
                        : `检测到 ${parsedMultiItems.length} 部影片，请选择多节点调度方式：`}
                    </div>
                    <div className="flex flex-wrap justify-end">
                      <div className="flex items-center gap-1 rounded-lg bg-slate-900/80 p-0.5">
                        <button
                          type="button"
                          onClick={() => setSplitMode('split')}
                          className={`px-2.5 py-1 rounded-md text-[11px] cursor-pointer ${
                            (mode === 'trial' ? 'split' : splitMode) === 'split'
                              ? 'bg-sky-500 text-slate-950 font-semibold'
                              : 'text-slate-400'
                          }`}
                        >
                          {isLockedToNode ? '拆分为独立任务' : '拆分为独立任务（多节点并行）'}
                        </button>
                        <button
                          type="button"
                          disabled={mode === 'trial'}
                          title={mode === 'trial' ? '试用测速模式不支持合并批处理，仅支持拆分为独立任务' : undefined}
                          onClick={() => setSplitMode('single_batch')}
                          className={`px-2.5 py-1 rounded-md text-[11px] cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed ${
                            (mode === 'trial' ? 'split' : splitMode) === 'single_batch'
                              ? 'bg-sky-500 text-slate-950 font-semibold'
                              : 'text-slate-400'
                          }`}
                        >
                          {isLockedToNode ? '合并为批处理任务' : '合并为单节点批处理'}
                        </button>
                      </div>
                    </div>
                  </div>
                )}
              </div>
            )}

            {/* Model / Format / Upload & Automation */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/50 dark:bg-slate-950/40 p-3.5 space-y-3">
              {isLockedToNode && supportsMultiGPU && (nodeGPUs.length > 1 || Boolean(gpuIndex)) && (
                <div className="flex flex-wrap items-center gap-2 pb-2 border-b border-slate-200/70 dark:border-slate-800 text-xs">
                  <span className="font-medium text-slate-600 dark:text-slate-300 shrink-0">目标 GPU</span>
                  <select
                    value={gpuIndex}
                    onChange={(e) => setGpuIndex(e.target.value)}
                    className="flex-1 min-w-[200px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs font-mono"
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
              <div className="grid grid-cols-1 md:grid-cols-12 gap-3 items-start">
                <div className="md:col-span-5 space-y-1">
                  <div className="flex items-center gap-1.5">
                    <span className="text-xs font-medium text-slate-600 dark:text-slate-300">处理模型</span>
                    <HelpTooltip
                      title="处理模型说明"
                      content={
                        <p>
                          {JASNA_MODELS.find((m) => m.value === model)?.desc || '官方推理模型'}
                        </p>
                      }
                    />
                  </div>
                  <select
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                    className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 text-xs font-semibold"
                  >
                    {JASNA_MODELS.map((m) => (
                      <option key={m.value} value={m.value} disabled={mode === 'trial' && !m.value.startsWith('ltx')}>
                        {m.label}
                      </option>
                    ))}
                  </select>
                </div>

                <div className="md:col-span-3 space-y-1">
                  <div className="flex items-center gap-1.5">
                    <span className="text-xs font-medium text-slate-600 dark:text-slate-300">输出格式</span>
                    <HelpTooltip
                      title="输出文件名预览"
                      content={<p className="font-mono break-all">{previewOutputName}</p>}
                    />
                  </div>
                  <div className="grid grid-cols-2 gap-1 rounded-lg bg-slate-200/70 dark:bg-slate-900 p-0.5 text-xs">
                    {(['mp4', 'mkv'] as const).map((fmtOpt) => (
                      <button
                        key={fmtOpt}
                        type="button"
                        onClick={() => setOutputFormat(fmtOpt)}
                        className={`px-2.5 py-1.5 rounded-md font-mono font-semibold cursor-pointer text-center ${
                          outputFormat === fmtOpt ? 'bg-emerald-500 text-slate-950' : 'text-slate-500'
                        }`}
                      >
                        .{fmtOpt}
                      </button>
                    ))}
                  </div>
                </div>

                <div className="md:col-span-4 space-y-1">
                  <div className="flex items-center gap-1.5">
                    <span className="text-xs font-medium text-slate-600 dark:text-slate-300">自动归档 / 上传成品</span>
                    <HelpTooltip
                      title="成品上传与归档策略"
                      content={
                        <p>
                          {mode === 'trial'
                            ? 'trial 试用测速模式仅做短暂测速校验，不上传或归档。'
                            : autoUpload
                            ? '按执行节点自身配置的上传 / 归档通道与目录执行（不在任务中配置路径或 Drive 挂载）。'
                            : '关闭后导出成品仅保留在执行节点自身的输出目录。'}
                        </p>
                      }
                    />
                  </div>
                  {mode === 'trial' ? (
                    <div className="rounded-lg border border-slate-200 dark:border-slate-800 bg-slate-100/70 dark:bg-slate-900/60 px-3 py-1.5 text-xs text-slate-500 text-center">
                      trial 模式不上传
                    </div>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setAutoUpload((v) => !v)}
                      className={`w-full text-xs font-semibold px-3 py-1.5 rounded-lg cursor-pointer border transition-colors truncate ${
                        autoUpload
                          ? 'bg-emerald-500/15 border-emerald-500/40 text-emerald-600 dark:text-emerald-400'
                          : 'bg-slate-200/60 dark:bg-slate-900 border-slate-300 dark:border-slate-700 text-slate-500 dark:text-slate-400'
                      }`}
                    >
                      {autoUpload ? '已启用 · 按节点配置' : '未启用 · 仅本地'}
                    </button>
                  )}
                </div>
              </div>

              <div className="space-y-2.5 pt-2.5 border-t border-slate-200 dark:border-slate-800">
                {autoUpload && mode === 'run' && (
                  <div className="space-y-1">
                    <div className="flex flex-wrap sm:flex-nowrap items-center gap-1.5">
                      <span className="text-xs font-medium text-slate-500 shrink-0 whitespace-nowrap">上传前修改后缀</span>
                      <input
                        value={uploadSuffix}
                        onChange={(e) => setUploadSuffix(e.target.value)}
                        placeholder="留空不修改，如 .bin"
                        spellCheck={false}
                        className={`flex-1 min-w-[100px] rounded-lg border bg-white dark:bg-slate-900 px-2.5 py-1 text-xs font-mono ${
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
                              className={`px-2 py-0.5 rounded-md font-mono font-semibold cursor-pointer whitespace-nowrap ${
                                active ? 'bg-emerald-500 text-slate-950' : 'text-slate-500 hover:text-slate-300'
                              }`}
                            >
                              {preset.label}
                            </button>
                          );
                        })}
                      </div>
                    </div>
                    {uploadSuffixErr && (
                      <p className="text-[11px] text-rose-500">{uploadSuffixErr}</p>
                    )}
                  </div>
                )}

                <div className="flex flex-wrap items-center gap-x-5 gap-y-1.5 text-xs text-slate-600 dark:text-slate-300">
                  <label className="inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap">
                    <input
                      type="checkbox"
                      checked={cleanupStagedInput}
                      onChange={(e) => setCleanupStagedInput(e.target.checked)}
                      className="accent-amber-500"
                    />
                    <span>完成后自动清理暂存源视频</span>
                  </label>
                  {dispatchMode !== 'pinned' && (
                    <label className="inline-flex items-center gap-1.5 cursor-pointer whitespace-nowrap">
                      <input
                        type="checkbox"
                        checked={allowAutoReassign}
                        onChange={(e) => setAllowAutoReassign(e.target.checked)}
                        className="accent-amber-500"
                      />
                      <span>节点故障时自动改派重试</span>
                    </label>
                  )}
                </div>
              </div>
            </div>

            {/* Advanced Options Trigger */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 overflow-hidden">
              <button
                type="button"
                onClick={() => setAdvancedOpen((v) => !v)}
                className="w-full px-3.5 py-2.5 flex items-center justify-between gap-2 text-xs font-medium text-slate-600 dark:text-slate-300 hover:bg-slate-50 dark:hover:bg-slate-800/40 cursor-pointer"
              >
                <div className="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
                  <span className="font-semibold shrink-0 whitespace-nowrap">高级编码 / LTX / 超分参数</span>
                  <span
                    title={advancedSummaryText}
                    className="min-w-0 truncate text-[11px] font-mono font-normal text-slate-500 dark:text-slate-400 bg-slate-100 dark:bg-slate-900/90 border border-slate-200/80 dark:border-slate-800 rounded-md px-2 py-0.5"
                  >
                    {advancedSummaryText}
                  </span>
                  {(encoderSettingsErr || advancedTips.some((t) => t.level === 'warning')) && (
                    <span className="inline-flex items-center gap-1 text-[10px] font-semibold text-amber-600 dark:text-amber-400 bg-amber-500/10 border border-amber-500/30 rounded-full px-1.5 py-0.5 shrink-0 whitespace-nowrap">
                      <AlertTriangle className="w-3 h-3" />
                      注意配套
                    </span>
                  )}
                </div>
                <span className="inline-flex items-center gap-1 text-[11px] text-amber-600 dark:text-amber-400 font-semibold shrink-0 whitespace-nowrap">
                  {advancedOpen ? (
                    <>
                      收起右侧
                      <ChevronLeft className="w-4 h-4" />
                    </>
                  ) : (
                    <>
                      右侧展开
                      <ChevronRight className="w-4 h-4" />
                    </>
                  )}
                </span>
              </button>
            </div>

        </form>
      </Modal>

      {effectiveTargetSessionKey && (
        <RemoteVideoPickerModal
          open={videoPickerOpen}
          session={effectiveTargetSessionKey}
          sessionExists={Boolean(effectiveTargetNodeObj || sessionExists)}
          mode={
            videoPickerTarget === 'single-file'
              ? 'file'
              : videoPickerTarget === 'input-dir'
              ? 'dir'
              : 'multi-file'
          }
          currentPath={
            videoPickerTarget === 'input-dir'
              ? inputDir
              : videoPickerTarget === 'batch-multi' || videoPickerTarget === 'batch-append'
              ? batchPaths[batchPaths.length - 1] || inputDir || nodeWorkBase
              : inputPath
          }
          nodeQuickDirs={[
            ...(nodeWorkBase ? [{ label: '工作目录', path: nodeWorkBase }] : []),
            ...(nodeDownloadDir ? [{ label: '输入目录', path: nodeDownloadDir }] : []),
            ...(nodeOutputDir ? [{ label: '输出目录', path: nodeOutputDir }] : []),
          ]}
          initialSelectedPaths={videoPickerTarget === 'batch-multi' ? batchPaths : undefined}
          onSelect={(selectedPath) => {
            if (videoPickerTarget === 'input-dir') setInputDir(selectedPath);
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
