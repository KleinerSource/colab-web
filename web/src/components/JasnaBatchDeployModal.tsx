import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ChevronLeft,
  ChevronRight,
  Download,
  Loader2,
  RefreshCw,
  Rocket,
  Server,
  Upload,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  JasnaConfig,
  JasnaKeysSnapshot,
  NodeScheduleCandidate,
} from '../types';
import { useToast } from './Toast';
import { filterNodeDisplayReasons, formatGPUSummary, getNodeReadinessBadge } from '../constants/jasna';
import { Modal } from './ui/Modal';
import { HelpTooltip } from './ui/HelpTooltip';

interface JasnaBatchDeployModalProps {
  nodes: NodeScheduleCandidate[];
  jasnaKeys?: JasnaKeysSnapshot | null;
  initialConfig?: JasnaConfig | null;
  onClose: () => void;
  onDeployed?: () => void;
}

type AllowedBatchUploadMode = 'none' | 'local_dir' | 'rclone';

function normalizeInitialUploadMode(raw?: string): AllowedBatchUploadMode {
  if (raw === 'none' || raw === 'local_dir' || raw === 'rclone') {
    return raw;
  }
  return 'none';
}

function normalizeDefaultSubdirInput(
  raw: string | undefined,
  legacyPaths: string[],
  fallbackSubdir: string
): string {
  const s = (raw || '').trim().replace(/\/+$/, '');
  if (!s || legacyPaths.includes(s)) return fallbackSubdir;
  return s;
}

export const JasnaBatchDeployModal: React.FC<JasnaBatchDeployModalProps> = ({
  nodes,
  jasnaKeys,
  initialConfig,
  onClose,
  onDeployed,
}) => {
  const { pushToast } = useToast();
  const rcloneFileInputRef = useRef<HTMLInputElement | null>(null);

  const [selectedNodes, setSelectedNodes] = useState<string[]>(() => {
    const undeployedOnline = nodes
      .filter((n) => n.online && n.overview_ready && !n.jasna_installed && !n.deploy_busy)
      .map((n) => n.node_key);
    if (undeployedOnline.length > 0) return undeployedOnline;
    return nodes.filter((n) => n.online && !n.deploy_busy).map((n) => n.node_key);
  });

  const [applyConfig, setApplyConfig] = useState(true);
  const [workDir, setWorkDir] = useState(initialConfig?.work_dir || '~/jasna-work');
  const [jasnaRoot, setJasnaRoot] = useState(initialConfig?.jasna_root || '/root/jasna-pipeline');
  const [downloadDir, setDownloadDir] = useState(() =>
    normalizeDefaultSubdirInput(
      initialConfig?.download_dir,
      ['/content/jasna-inputs', '~/jasna-work/inputs', '~/jasna-workspace/inputs'],
      'inputs'
    )
  );
  const [outputDir, setOutputDir] = useState(() =>
    normalizeDefaultSubdirInput(
      initialConfig?.output_dir,
      ['~/jasna-work/outputs', '~/jasna-workspace/outputs'],
      'outputs'
    )
  );
  const [uploadMode, setUploadMode] = useState<AllowedBatchUploadMode>(
    normalizeInitialUploadMode(initialConfig?.upload_mode)
  );
  const [localCopyDir, setLocalCopyDir] = useState(() =>
    normalizeDefaultSubdirInput(
      initialConfig?.local_copy_dir,
      ['~/jasna-archive', '~/jasna-work/jasna-archive', '~/jasna-workspace/jasna-archive'],
      'jasna-archive'
    )
  );
  const [releaseVersion, setReleaseVersion] = useState(initialConfig?.release_version || '');
  const [maxConcurrent, setMaxConcurrent] = useState<number>(
    Math.max(1, Math.min(24, initialConfig?.max_concurrent || 3))
  );
  const [autoActivate, setAutoActivate] = useState(false);
  const [selectedDeployKeyId, setSelectedDeployKeyId] = useState('');

  const [syncRcloneConfig, setSyncRcloneConfig] = useState(false);
  const [rcloneConfig, setRcloneConfig] = useState('');
  const [autoUpgradeWorker, setAutoUpgradeWorker] = useState<boolean>(
    initialConfig?.auto_upgrade_worker ?? true
  );

  useEffect(() => {
    let active = true;
    api
      .getJasnaConfig()
      .then((res) => {
        if (!active || !res?.config) return;
        const c = res.config;
        setWorkDir(c.work_dir?.trim() || '~/jasna-work');
        setJasnaRoot(c.jasna_root?.trim() || '/root/jasna-pipeline');
        setDownloadDir(
          normalizeDefaultSubdirInput(
            c.download_dir,
            ['/content/jasna-inputs', '~/jasna-work/inputs', '~/jasna-workspace/inputs'],
            'inputs'
          )
        );
        setOutputDir(
          normalizeDefaultSubdirInput(
            c.output_dir,
            ['~/jasna-work/outputs', '~/jasna-workspace/outputs'],
            'outputs'
          )
        );
        setUploadMode(normalizeInitialUploadMode(c.upload_mode));
        setLocalCopyDir(
          normalizeDefaultSubdirInput(
            c.local_copy_dir,
            ['~/jasna-archive', '~/jasna-work/jasna-archive', '~/jasna-workspace/jasna-archive'],
            'jasna-archive'
          )
        );
        setReleaseVersion(c.release_version || '');
        setMaxConcurrent(Math.max(1, Math.min(24, c.max_concurrent || 3)));
        setAutoUpgradeWorker(c.auto_upgrade_worker ?? true);
      })
      .catch(() => {
        // fallback to initialConfig
      });
    return () => {
      active = false;
    };
  }, []);
  const [downloadWeights, setDownloadWeights] = useState(true);
  const [weightDownloadMethod, setWeightDownloadMethod] = useState<
    'auto' | 'chunked' | 'aria2c' | 'hf_cli' | 'official'
  >('auto');
  const [updateExisting, setUpdateExisting] = useState(false);

  const [submitting, setSubmitting] = useState(false);
  const [savingDefaults, setSavingDefaults] = useState(false);

  const selectedSet = useMemo(() => new Set(selectedNodes), [selectedNodes]);

  const unactivatedSelectedNodes = useMemo(
    () => nodes.filter((n) => selectedSet.has(n.node_key) && !n.activated),
    [nodes, selectedSet]
  );
  const enabledKeysWithQuota = useMemo(
    () => (jasnaKeys?.keys || []).filter((k) => k.enabled && (k.max_slots ?? 3) > 0),
    [jasnaKeys]
  );
  const totalParallelCapacity = jasnaKeys?.summary.total_process_capacity ?? 0;

  const toggleNode = (key: string) => {
    setSelectedNodes((prev) =>
      prev.includes(key) ? prev.filter((item) => item !== key) : [...prev, key]
    );
  };

  const selectAllOnline = () => {
    setSelectedNodes(nodes.filter((n) => n.online).map((n) => n.node_key));
  };

  const selectUndeployed = () => {
    setSelectedNodes(
      nodes
        .filter((n) => n.online && !n.jasna_installed)
        .map((n) => n.node_key)
    );
  };

  const selectAll = () => {
    setSelectedNodes(nodes.map((n) => n.node_key));
  };

  const handleRcloneFileChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const content = typeof reader.result === 'string' ? reader.result : '';
      if (!content.trim()) {
        pushToast({ type: 'error', title: '所选文件为空' });
        return;
      }
      setRcloneConfig(content);
      setSyncRcloneConfig(true);
      pushToast({ type: 'success', title: `已载入 ${file.name}` });
    };
    reader.readAsText(file);
    e.target.value = '';
  };

  const handleSaveDefaultsOnly = async () => {
    setSavingDefaults(true);
    try {
      const effectiveGlobalUploadMode = uploadMode === 'rclone' ? 'none' : uploadMode;
      const base: JasnaConfig = {
        jasna_root: jasnaRoot.trim() || '/root/jasna-pipeline',
        work_dir: workDir.trim() || '~/jasna-work',
        release_version: releaseVersion.trim(),
        license_code: '',
        default_model: initialConfig?.default_model || 'ltx-undistilled',
        output_format: initialConfig?.output_format === 'mkv' ? 'mkv' : 'mp4',
        codec: initialConfig?.codec || 'hevc',
        cq: initialConfig?.cq ?? 20,
        ltx_fast: initialConfig?.ltx_fast ?? false,
        ltx_large_canvas: initialConfig?.ltx_large_canvas ?? false,
        ltx_overlap: initialConfig?.ltx_overlap ?? 17,
        ltx_vae_encoder: initialConfig?.ltx_vae_encoder || 'auto',
        ltx_vae_decoder: initialConfig?.ltx_vae_decoder || 'auto',
        ltx_seed: initialConfig?.ltx_seed ?? 20260923,
        upscale: initialConfig?.upscale || 'none',
        upscale_height: initialConfig?.upscale_height ?? 1080,
        encoder_settings: initialConfig?.encoder_settings || '',
        auto_upload: effectiveGlobalUploadMode !== 'none',
        upload_mode: effectiveGlobalUploadMode,
        upload_suffix: initialConfig?.upload_suffix ?? '.bin',
        drive_dest: initialConfig?.drive_dest || 'gdrive:Jasna/output',
        drive_mount_dir: initialConfig?.drive_mount_dir || '/content/drive/MyDrive/Jasna/output',
        local_copy_dir: effectiveGlobalUploadMode === 'local_dir' ? localCopyDir.trim() || 'jasna-archive' : '',
        output_dir: outputDir.trim() || 'outputs',
        rclone_config: '',
        drive_chunk_size: initialConfig?.drive_chunk_size || '64M',
        drive_transfers: initialConfig?.drive_transfers ?? 4,
        max_concurrent: maxConcurrent,
        gpu_index: initialConfig?.gpu_index || '',
        download_dir: downloadDir.trim() || 'inputs',
        download_concurrency: initialConfig?.download_concurrency ?? 2,
        auto_upgrade_worker: autoUpgradeWorker,
        default_dispatch_mode: initialConfig?.default_dispatch_mode || 'auto',
        default_split_mode: initialConfig?.default_split_mode || 'split',
        cleanup_staged_input: initialConfig?.cleanup_staged_input ?? true,
        task_presets: initialConfig?.task_presets,
      };
      await api.updateJasnaConfig({
        ...base,
        clear_license_code: false,
        clear_rclone_config: true,
      });
      pushToast({
        type: 'success',
        title: '批量部署默认配置已保存',
      });
      onDeployed?.();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '保存默认配置失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSavingDefaults(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (selectedNodes.length === 0) {
      pushToast({ type: 'error', title: '请至少选择一个算力节点' });
      return;
    }
    const effectiveSyncRclone = applyConfig && uploadMode === 'rclone' && syncRcloneConfig;
    if (effectiveSyncRclone && !rcloneConfig.trim()) {
      pushToast({
        type: 'error',
        title: '请先提供 rclone.conf 内容',
        detail: '请粘贴或导入要同步到所选节点的 rclone.conf',
      });
      return;
    }

    setSubmitting(true);
    try {
      const res = await api.batchDeployJasnaNodes({
        nodes: selectedNodes,
        update: updateExisting,
        apply_config: applyConfig,
        work_dir: applyConfig ? workDir.trim() : undefined,
        jasna_root: applyConfig ? jasnaRoot.trim() : undefined,
        download_dir: applyConfig ? downloadDir.trim() : undefined,
        output_dir: applyConfig ? outputDir.trim() : undefined,
        upload_mode: applyConfig ? uploadMode : undefined,
        local_copy_dir: applyConfig && uploadMode === 'local_dir' ? localCopyDir.trim() || undefined : undefined,
        release_version: applyConfig ? releaseVersion.trim() : undefined,
        max_concurrent: applyConfig ? maxConcurrent : undefined,
        auto_upgrade_worker: applyConfig ? autoUpgradeWorker : undefined,
        download_weights: downloadWeights,
        weight_download_method: downloadWeights ? weightDownloadMethod : undefined,
        sync_rclone_config: effectiveSyncRclone,
        rclone_config: effectiveSyncRclone ? rcloneConfig.trim() : undefined,
        auto_activate: autoActivate,
        preferred_key_ids: autoActivate && selectedDeployKeyId ? [selectedDeployKeyId] : undefined,
      });
      if (res.queued) {
        pushToast({
          type: 'success',
          title: `已在后台下发批量部署（共 ${res.total} 台节点）`,
          detail: '可在多节点任务中心的算力节点卡片实时查看每台节点的部署状态与进度',
        });
      } else {
        pushToast({
          type: res.failed === 0 ? 'success' : res.started + res.succeeded > 0 ? 'info' : 'error',
          title: `批量部署完成：启动 ${res.started}、已最新 ${res.succeeded}、失败 ${res.failed}`,
        });
      }
      onDeployed?.();
      onClose();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '批量部署失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSubmitting(false);
    }
  };

  const deployConfigSidePanel = (
    <div className="space-y-3 text-xs">
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <div>
          <div className="flex items-center gap-1.5 mb-1">
            <label className="font-semibold">节点工作目录 (work_dir)</label>
            <HelpTooltip
              title="work_dir 适用范围"
              content={<p>仅本机与 SSH 节点生效；Colab 节点固定为 /content。</p>}
            />
          </div>
          <input
            value={workDir}
            onChange={(e) => setWorkDir(e.target.value)}
            placeholder="~/jasna-work"
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
          />
        </div>
        <div>
          <label className="block font-semibold mb-1">Jasna 安装目录 (jasna_root)</label>
          <input
            value={jasnaRoot}
            onChange={(e) => setJasnaRoot(e.target.value)}
            placeholder="/root/jasna-pipeline"
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
          />
        </div>
        <div>
          <label className="block font-semibold mb-1">默认下载目录 (download_dir)</label>
          <input
            value={downloadDir}
            onChange={(e) => setDownloadDir(e.target.value)}
            placeholder="inputs (基于节点 work_dir)"
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
          />
        </div>
        <div>
          <label className="block font-semibold mb-1">默认输出目录 (output_dir)</label>
          <input
            value={outputDir}
            onChange={(e) => setOutputDir(e.target.value)}
            placeholder="outputs (基于节点 work_dir)"
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
          />
        </div>
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <div>
          <label className="block font-semibold mb-1">默认上传 / 归档通道</label>
          <select
            value={uploadMode}
            onChange={(e) => {
              const next = e.target.value as AllowedBatchUploadMode;
              setUploadMode(next);
              if (next !== 'rclone') {
                setSyncRcloneConfig(false);
              }
            }}
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2"
          >
            <option value="none">不自动上传（仅保留输出目录）</option>
            <option value="local_dir">本地目录归档 (local_dir)</option>
            <option value="rclone">rclone 无头上传（网盘 / S3）</option>
          </select>
        </div>
        {uploadMode === 'local_dir' && (
          <div>
            <label className="block font-semibold mb-1">本地归档目录 (local_copy_dir)</label>
            <input
              value={localCopyDir}
              onChange={(e) => setLocalCopyDir(e.target.value)}
              placeholder="默认: jasna-archive"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
            />
          </div>
        )}
        <div>
          <label className="block font-semibold mb-1">指定 Jasna 版本 (留空=最新)</label>
          <input
            value={releaseVersion}
            onChange={(e) => setReleaseVersion(e.target.value)}
            placeholder="例如 v0.12.3"
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
          />
        </div>
        <div>
          <label className="block font-semibold mb-1">手动并行上限 (1-24)</label>
          <input
            type="number"
            min={1}
            max={24}
            value={maxConcurrent}
            onChange={(e) =>
              setMaxConcurrent(Math.max(1, Math.min(24, Number(e.target.value) || 3)))
            }
            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
          />
        </div>
      </div>

      <label className="flex items-start gap-2.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3 cursor-pointer">
        <input
          type="checkbox"
          checked={autoUpgradeWorker}
          onChange={(e) => setAutoUpgradeWorker(e.target.checked)}
          className="mt-0.5 rounded border-slate-400 text-sky-500 focus:ring-sky-500"
        />
        <div className="space-y-0.5">
          <div className="font-semibold text-slate-900 dark:text-slate-100">
            自动升级远端 Worker (<span className="font-mono">colab-worker</span>)
          </div>
          <p className="text-[11px] text-slate-500 dark:text-slate-400">
            关闭后，兼容版本的远端 Worker 改为手动升级；低于最低兼容版本或缺失时仍会自动升级。
          </p>
        </div>
      </label>

      {uploadMode === 'rclone' && (
        <div className="rounded-xl border border-sky-500/30 bg-sky-500/5 p-3 space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <label className="flex items-center gap-2 font-semibold text-slate-800 dark:text-slate-200 cursor-pointer">
              <input
                type="checkbox"
                checked={syncRcloneConfig}
                onChange={(e) => setSyncRcloneConfig(e.target.checked)}
                className="accent-amber-500"
              />
              同步 <code className="font-mono">rclone.conf</code> 到所选节点
            </label>
            <div className="flex items-center gap-2">
              <input
                ref={rcloneFileInputRef}
                type="file"
                accept=".conf,.txt,text/plain"
                className="hidden"
                onChange={handleRcloneFileChange}
              />
              <button
                type="button"
                onClick={() => rcloneFileInputRef.current?.click()}
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <Upload className="w-3 h-3" /> 导入 .conf
              </button>
            </div>
          </div>
          <p className="text-[11px] text-slate-500 dark:text-slate-400">
            部署时会自动安装 <code className="font-mono">rclone</code>；勾选可统一下发 <code className="font-mono">rclone.conf</code>，留空可稍后授权配置。
          </p>
          {syncRcloneConfig && (
            <textarea
              rows={3}
              value={rcloneConfig}
              onChange={(e) => {
                setRcloneConfig(e.target.value);
              }}
              placeholder={'[gdrive]\ntype = drive\nscope = drive\ntoken = {"access_token":"..."}'}
              spellCheck={false}
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-2.5 font-mono text-[11px]"
            />
          )}
        </div>
      )}
    </div>
  );

  return (
    <Modal
      open
      onClose={onClose}
      title="批量部署 Jasna 与公共配置"
      subtitle="多选或全选算力节点一键部署并同步公共安装/输出路径配置。"
      icon={<Rocket className="w-5 h-5 text-amber-500" />}
      maxWidth="3xl"
      expandedMaxWidth="7xl"
      sidePanelOpen={applyConfig}
      sidePanelClassName="lg:w-[580px]"
      sidePanelTitle="公共部署参数配置"
      sidePanelSubtitle="将统一下发至左侧勾选的所有节点"
      sidePanelExtra={
        <button
          type="button"
          onClick={() => {
            setApplyConfig(false);
            setSyncRcloneConfig(false);
          }}
          className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-200 dark:border-slate-700 text-[11px] text-slate-500 hover:text-slate-800 dark:hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
        >
          <ChevronLeft className="w-3.5 h-3.5" />
          收起
        </button>
      }
      sidePanel={deployConfigSidePanel}
      busy={submitting || savingDefaults}
      bodyClassName="p-0"
      footer={
        <div className="flex flex-wrap justify-end gap-2">
          <button
            type="button"
            disabled={submitting || savingDefaults}
            onClick={onClose}
            className="px-4 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-40"
          >
            关闭
          </button>
          <button
            type="button"
            disabled={submitting || savingDefaults}
            onClick={() => void handleSaveDefaultsOnly()}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold border border-sky-500/40 bg-sky-500/15 hover:bg-sky-500/25 text-sky-700 dark:text-sky-300 cursor-pointer disabled:opacity-50"
          >
            {savingDefaults && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
            {savingDefaults ? '保存中...' : '仅保存默认配置'}
          </button>
          <button
            type="submit"
            form="jasna-batch-deploy-form"
            disabled={submitting || savingDefaults || selectedNodes.length === 0}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
          >
            {submitting ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Rocket className="w-3.5 h-3.5" />}
            {submitting ? '正在提交后台任务...' : `一键批量部署 (${selectedNodes.length} 台节点)`}
          </button>
        </div>
      }
    >
      <form id="jasna-batch-deploy-form" onSubmit={handleSubmit} className="p-4 sm:p-6 space-y-4 text-xs">
        {/* Quick selection header */}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="font-semibold text-slate-800 dark:text-slate-200 flex items-center gap-1.5">
              <Server className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" />
              选择目标算力节点（已选 {selectedNodes.length}/{nodes.length}）
            </div>
            <div className="flex flex-wrap items-center gap-2 text-[11px]">
                <button
                  type="button"
                  onClick={selectUndeployed}
                  className="text-amber-400 hover:underline cursor-pointer"
                >
                  仅选未部署
                </button>
                <button
                  type="button"
                  onClick={selectAllOnline}
                  className="text-emerald-400 hover:underline cursor-pointer"
                >
                  全选在线
                </button>
                <button
                  type="button"
                  onClick={selectAll}
                  className="text-sky-400 hover:underline cursor-pointer"
                >
                  全选
                </button>
                <button
                  type="button"
                  onClick={() => setSelectedNodes([])}
                  className="text-slate-400 hover:underline cursor-pointer"
                >
                  清空
                </button>
              </div>
            </div>

            {nodes.length === 0 ? (
              <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 p-4 text-slate-500">
                当前暂无已添加的算力节点，请先通过「添加节点向导」接入本机 GPU、SSH 服务器或 Colab 设备。
              </div>
            ) : (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 max-h-72 overflow-y-auto pr-1">
                {nodes.map((n) => {
                  const checked = selectedSet.has(n.node_key);
                  const badge = getNodeReadinessBadge(n);
                  const gpuText = formatGPUSummary(n.gpus);
                  return (
                    <label
                      key={n.node_key}
                      className={`flex items-start gap-2.5 p-2.5 rounded-xl border cursor-pointer transition-colors ${
                        checked
                          ? 'border-amber-500/50 bg-amber-500/10'
                          : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-slate-700'
                      }`}
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        onChange={() => toggleNode(n.node_key)}
                        className="mt-0.5 accent-amber-500"
                      />
                      <div className="min-w-0 flex-1 space-y-1">
                        <div className="flex items-center justify-between gap-1.5">
                          <div className="min-w-0 flex items-center gap-1.5">
                            <span className="text-[10px] font-mono uppercase px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300 shrink-0">
                              {n.provider}
                            </span>
                            <span className="font-semibold truncate">{n.name}</span>
                          </div>
                          <span
                            className={`text-[10px] px-1.5 py-0.5 rounded-full border shrink-0 ${badge.cls}`}
                          >
                            {badge.label}
                          </span>
                        </div>
                        <div className="text-[11px] text-slate-500 dark:text-slate-400 truncate">
                          {gpuText || (filterNodeDisplayReasons(n.ineligible_reasons)[0] ?? '待探测')}
                        </div>
                      </div>
                    </label>
                  );
                })}
              </div>
            )}
          </div>

          {/* Notice on strict isolation */}
          <div className="rounded-xl border border-sky-500/25 bg-sky-500/5 px-3 py-2.5 text-[11px] text-slate-600 dark:text-slate-400 leading-relaxed">
            Google Drive 远端路径（<code className="font-mono text-slate-800 dark:text-slate-200">drive_dest</code>）、GD 挂载目录（<code className="font-mono text-slate-800 dark:text-slate-200">drive_mount_dir</code>）与默认 CUDA GPU 索引仅可在单个算力节点或账号内独立配置，批量部署不会覆盖上述节点独立配置。
          </div>

          {/* Batch apply toggle (expands right side panel) */}
          <label className="flex items-center justify-between gap-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3.5 cursor-pointer hover:border-slate-300 dark:hover:border-slate-700 transition-colors">
            <span className="flex items-center gap-2 font-semibold text-slate-800 dark:text-slate-200">
              <input
                type="checkbox"
                checked={applyConfig}
                onChange={(e) => {
                  const checked = e.target.checked;
                  setApplyConfig(checked);
                  if (!checked) {
                    setSyncRcloneConfig(false);
                  }
                }}
                className="accent-amber-500"
              />
              同步下发公共部署参数到所选节点
            </span>
            <span className="inline-flex items-center gap-1 text-[11px] font-semibold text-amber-600 dark:text-amber-400 shrink-0">
              {applyConfig ? (
                <>
                  已在右侧展开
                  <ChevronLeft className="w-3.5 h-3.5" />
                </>
              ) : (
                <>
                  勾选在右侧展开配置
                  <ChevronRight className="w-3.5 h-3.5" />
                </>
              )}
            </span>
          </label>

          <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 divide-y divide-slate-200/80 dark:divide-slate-800/80 overflow-hidden">
            <div
              className={`px-3.5 py-3 flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 transition-colors ${
                downloadWeights ? 'bg-amber-500/[0.04] dark:bg-amber-500/[0.06]' : ''
              }`}
            >
              <label className="flex items-start gap-2.5 cursor-pointer min-w-0 flex-1">
                <input
                  type="checkbox"
                  checked={downloadWeights}
                  onChange={(e) => setDownloadWeights(e.target.checked)}
                  className="mt-0.5 accent-amber-500 shrink-0"
                />
                <div className="min-w-0 space-y-0.5">
                  <div className="flex items-center gap-1.5 font-medium text-slate-800 dark:text-slate-200">
                    <Download className="w-3.5 h-3.5 text-amber-500 shrink-0" />
                    <span>部署阶段同步预下载 LTX 模型权重</span>
                  </div>
                  <p className="text-[11px] text-slate-500 dark:text-slate-400">
                    支持断点续传与单阶段失败重试，部署完成后即可直接推理
                  </p>
                </div>
              </label>
              {downloadWeights && (
                <div className="flex items-center gap-2 shrink-0 pl-6 sm:pl-0">
                  <span className="text-[11px] text-slate-500 dark:text-slate-400 whitespace-nowrap">
                    下载引擎
                  </span>
                  <select
                    aria-label="模型权重下载方式"
                    value={weightDownloadMethod}
                    onChange={(e) =>
                      setWeightDownloadMethod(
                        e.target.value as 'auto' | 'chunked' | 'aria2c' | 'hf_cli' | 'official'
                      )
                    }
                    className="w-full sm:w-[228px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-[11px] text-slate-800 dark:text-slate-200 hover:border-slate-400 dark:hover:border-slate-600 focus:outline-none focus:ring-1 focus:ring-amber-500/50 focus:border-amber-500 cursor-pointer transition-colors"
                  >
                    <option value="auto">自动加速（并发分段优先 + 官方校验）</option>
                    <option value="chunked">并发分段直连引擎 (防单连接限速)</option>
                    <option value="aria2c">aria2c 多线程 (需节点已安装)</option>
                    <option value="hf_cli">hf-cli / huggingface-cli</option>
                    <option value="official">官方 Jasna 原生下载</option>
                  </select>
                </div>
              )}
            </div>

            <label
              className={`px-3.5 py-3 flex items-center justify-between gap-3 cursor-pointer hover:bg-slate-100/70 dark:hover:bg-slate-900/50 transition-colors ${
                updateExisting ? 'bg-amber-500/[0.04] dark:bg-amber-500/[0.06]' : ''
              }`}
            >
              <span className="flex items-start gap-2.5 min-w-0 flex-1">
                <input
                  type="checkbox"
                  checked={updateExisting}
                  onChange={(e) => setUpdateExisting(e.target.checked)}
                  className="mt-0.5 accent-amber-500 shrink-0"
                />
                <span className="min-w-0 space-y-0.5">
                  <span className="flex items-center gap-1.5 font-medium text-slate-800 dark:text-slate-200">
                    <RefreshCw className="w-3.5 h-3.5 text-sky-500 dark:text-sky-400 shrink-0" />
                    <span>对已部署 Jasna 的所选节点同步检查升级</span>
                  </span>
                  <span className="block text-[11px] text-slate-500 dark:text-slate-400">
                    自动执行 update 检查并更新至目标版本
                  </span>
                </span>
              </span>
              <code
                className={`text-[10px] font-mono px-1.5 py-0.5 rounded border shrink-0 transition-colors ${
                  updateExisting
                    ? 'border-amber-500/40 bg-amber-500/15 text-amber-600 dark:text-amber-300'
                    : 'border-slate-300/80 dark:border-slate-700 bg-slate-100 dark:bg-slate-800/80 text-slate-500 dark:text-slate-400'
                }`}
              >
                update
              </code>
            </label>
          </div>

          <div className="rounded-xl border border-amber-500/30 bg-amber-500/5 p-3 space-y-2">
            <label className="flex items-center justify-between gap-2 text-slate-800 dark:text-slate-200 font-semibold cursor-pointer">
              <span className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={autoActivate}
                  onChange={(e) => setAutoActivate(e.target.checked)}
                  className="accent-amber-500"
                />
                部署完成后自动使用 Key 在线激活未激活节点
              </span>
              {jasnaKeys && (
                <span className="text-[11px] font-mono text-amber-600 dark:text-amber-300 shrink-0">
                  并行总名额 {totalParallelCapacity} · 待激活 {unactivatedSelectedNodes.length} 台
                </span>
              )}
            </label>
            {autoActivate && (
              <div className="pl-5 space-y-2">
                {enabledKeysWithQuota.length > 0 && (
                  <div className="flex flex-wrap items-center gap-2">
                    <label className="text-[11px] text-slate-500 shrink-0">激活使用 Key</label>
                    <select
                      value={selectedDeployKeyId}
                      onChange={(e) => setSelectedDeployKeyId(e.target.value)}
                      className="flex-1 min-w-[200px] rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-xs"
                    >
                      <option value="">自动均衡分配（按已激活设备最少均衡分配 Key 池）</option>
                      {enabledKeysWithQuota.map((k) => (
                        <option key={k.id} value={k.id}>
                          {k.name} ({k.masked_code} · 并行 {k.active_processes}/{k.max_slots ?? 3} · 已激活{' '}
                          {k.active_devices} 台)
                        </option>
                      ))}
                    </select>
                  </div>
                )}
                <p className="text-[11px] text-slate-600 dark:text-slate-400">
                  {unactivatedSelectedNodes.length === 0
                    ? '所选节点均已激活，将自动跳过重复激活。'
                    : enabledKeysWithQuota.length === 0
                    ? '当前暂无可用 Key（需启用且剩余名额 > 0），请先在 Key 管理器添加或调整额度。'
                    : selectedDeployKeyId
                    ? `将使用所选 Key 为 ${unactivatedSelectedNodes.length} 台待激活节点在线激活；同一 Key 可部署到多台设备，运行时共享其并发进程名额。`
                    : `将为 ${unactivatedSelectedNodes.length} 台未激活节点在运行时就绪后自动分配 Key 在线激活（同 Key 可激活多台设备，运行时共享并发进程名额）。`}
                </p>
              </div>
            )}
          </div>
      </form>
    </Modal>
  );
};
