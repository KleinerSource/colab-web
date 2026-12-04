import React, { useMemo, useRef, useState } from 'react';
import {
  Loader2,
  Rocket,
  Server,
  Upload,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  JasnaConfig,
  NodeScheduleCandidate,
} from '../types';
import { useToast } from './Toast';
import { formatGPUSummary } from '../constants/jasna';

interface JasnaBatchDeployModalProps {
  nodes: NodeScheduleCandidate[];
  initialConfig?: JasnaConfig | null;
  rcloneConfigSet?: boolean;
  onClose: () => void;
  onOpenNodeManage?: (nodeKey: string) => void;
  onDeployed?: () => void;
}

type AllowedBatchUploadMode = 'none' | 'local_dir' | 'rclone';

function normalizeInitialUploadMode(raw?: string): AllowedBatchUploadMode {
  if (raw === 'none' || raw === 'local_dir' || raw === 'rclone') {
    return raw;
  }
  return 'none';
}

function getNodeBadge(node: NodeScheduleCandidate): { label: string; cls: string } {
  if (!node.online) {
    return {
      label: '离线',
      cls: 'border-slate-600/40 bg-slate-800 text-slate-400',
    };
  }
  if (node.deploy_busy) {
    return {
      label: '部署中',
      cls: 'border-sky-500/30 bg-sky-500/15 text-sky-400',
    };
  }
  if (!node.overview_ready) {
    return {
      label: '环境探测中',
      cls: 'border-sky-500/30 bg-sky-500/15 text-sky-400',
    };
  }
  if (!node.jasna_installed) {
    return {
      label: '未部署 Jasna',
      cls: 'border-rose-500/30 bg-rose-500/15 text-rose-400',
    };
  }
  if (!node.activated) {
    return {
      label: '未激活',
      cls: 'border-amber-500/30 bg-amber-500/15 text-amber-400',
    };
  }
  if (node.eligible_for_run) {
    return {
      label: '已就绪',
      cls: 'border-emerald-500/30 bg-emerald-500/15 text-emerald-400',
    };
  }
  return {
    label: '未就绪',
    cls: 'border-rose-500/30 bg-rose-500/15 text-rose-400',
  };
}

export const JasnaBatchDeployModal: React.FC<JasnaBatchDeployModalProps> = ({
  nodes,
  initialConfig,
  rcloneConfigSet = false,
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
  const [jasnaRoot, setJasnaRoot] = useState(initialConfig?.jasna_root || '~/jasna-pipeline');
  const [downloadDir, setDownloadDir] = useState(
    initialConfig?.download_dir && initialConfig.download_dir !== '/content/jasna-inputs'
      ? initialConfig.download_dir
      : '~/jasna-work/inputs'
  );
  const [outputDir, setOutputDir] = useState(initialConfig?.output_dir || '~/jasna-work/outputs');
  const [uploadMode, setUploadMode] = useState<AllowedBatchUploadMode>(
    normalizeInitialUploadMode(initialConfig?.upload_mode)
  );
  const [localCopyDir, setLocalCopyDir] = useState(
    initialConfig?.local_copy_dir || '~/jasna-archive'
  );
  const [releaseVersion, setReleaseVersion] = useState(initialConfig?.release_version || '');
  const [maxConcurrent, setMaxConcurrent] = useState<number>(
    Math.max(1, Math.min(3, initialConfig?.max_concurrent || 3))
  );

  const [syncRcloneConfig, setSyncRcloneConfig] = useState(Boolean(rcloneConfigSet));
  const [rcloneConfig, setRcloneConfig] = useState('');
  const [clearRclone, setClearRclone] = useState(false);
  const [autoUpgradeWorker, setAutoUpgradeWorker] = useState<boolean>(
    initialConfig?.auto_upgrade_worker ?? true
  );
  const [updateExisting, setUpdateExisting] = useState(false);

  const [submitting, setSubmitting] = useState(false);
  const [savingDefaults, setSavingDefaults] = useState(false);

  const selectedSet = useMemo(() => new Set(selectedNodes), [selectedNodes]);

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
      setClearRclone(false);
      setSyncRcloneConfig(true);
      pushToast({ type: 'success', title: `已载入 ${file.name}` });
    };
    reader.readAsText(file);
    e.target.value = '';
  };

  const handleSaveDefaultsOnly = async () => {
    setSavingDefaults(true);
    try {
      const base: JasnaConfig = {
        jasna_root: jasnaRoot.trim() || '~/jasna-pipeline',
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
        auto_upload: uploadMode !== 'none',
        upload_mode: uploadMode,
        upload_suffix: initialConfig?.upload_suffix ?? '.bin',
        drive_dest: initialConfig?.drive_dest || 'gdrive:Jasna/output',
        drive_mount_dir: initialConfig?.drive_mount_dir || '/content/drive/MyDrive/Jasna/output',
        local_copy_dir: localCopyDir.trim(),
        output_dir: outputDir.trim(),
        rclone_config: clearRclone ? '' : rcloneConfig.trim(),
        drive_chunk_size: initialConfig?.drive_chunk_size || '64M',
        drive_transfers: initialConfig?.drive_transfers ?? 4,
        max_concurrent: maxConcurrent,
        gpu_index: '',
        download_dir: downloadDir.trim() || '~/jasna-work/inputs',
        download_concurrency: initialConfig?.download_concurrency ?? 2,
        auto_upgrade_worker: autoUpgradeWorker,
        default_dispatch_mode: initialConfig?.default_dispatch_mode || 'auto',
        default_split_mode: initialConfig?.default_split_mode || 'split',
        cleanup_staged_input: initialConfig?.cleanup_staged_input ?? true,
        task_presets: initialConfig?.task_presets,
      };
      await api.updateJasnaConfig({
        ...base,
        clear_license_code: true,
        clear_rclone_config: clearRclone,
      });
      pushToast({ type: 'success', title: '批量部署默认配置已保存' });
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
    if (syncRcloneConfig && !rcloneConfig.trim() && (!rcloneConfigSet || clearRclone)) {
      pushToast({
        type: 'error',
        title: '尚未提供共享 rclone.conf 凭证',
        detail: '请粘贴或导入 rclone.conf 内容，或取消勾选「统一下发共享 rclone.conf 凭证」',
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
        local_copy_dir: applyConfig ? localCopyDir.trim() : undefined,
        release_version: applyConfig ? releaseVersion.trim() : undefined,
        max_concurrent: applyConfig ? maxConcurrent : undefined,
        auto_upgrade_worker: applyConfig ? autoUpgradeWorker : undefined,
        sync_rclone_config: syncRcloneConfig,
        rclone_config: clearRclone ? '' : rcloneConfig.trim() || undefined,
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

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-2 sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget && !submitting) {
          onClose();
        }
      }}
    >
      <form
        onSubmit={handleSubmit}
        className="w-full max-w-3xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden flex flex-col max-h-[90dvh] sm:max-h-[88vh]"
      >
        <div className="px-4 sm:px-6 py-3.5 sm:py-4 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Rocket className="w-5 h-5 text-amber-400" />
            <div>
              <h3 className="text-base font-bold">批量部署 Jasna 与公共配置</h3>
              <p className="text-xs text-slate-500">
                多选或全选算力节点一键部署，并统一管理公共安装/输出路径与共享 rclone.conf 凭证（任务级参数可在发布任务时调整）
              </p>
            </div>
          </div>
          <button
            type="button"
            disabled={submitting}
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-800 cursor-pointer disabled:opacity-40"
          >
            <X className="w-5 h-5" />
          </button>
        </div>

        <div className="p-4 sm:p-6 overflow-y-auto space-y-4 text-xs">
          {/* Quick selection header */}
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="font-semibold text-slate-200 flex items-center gap-1.5">
                <Server className="w-3.5 h-3.5 text-emerald-400" />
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
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 max-h-52 overflow-y-auto pr-1">
                {nodes.map((n) => {
                  const checked = selectedSet.has(n.node_key);
                  const badge = getNodeBadge(n);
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
                            <span className="text-[10px] font-mono uppercase px-1.5 py-0.5 rounded bg-slate-800 text-slate-300 shrink-0">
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
                        <div className="text-[11px] text-slate-400 truncate">
                          {gpuText || (n.ineligible_reasons?.[0] ?? '待探测')}
                        </div>
                      </div>
                    </label>
                  );
                })}
              </div>
            )}
          </div>

          {/* Notice on strict isolation */}
          <div className="rounded-xl border border-sky-500/25 bg-sky-500/5 px-3 py-2.5 text-[11px] text-slate-400 leading-relaxed">
            Google Drive 远端路径（<code className="font-mono text-slate-200">drive_dest</code>）、GD 挂载目录（<code className="font-mono text-slate-200">drive_mount_dir</code>）与默认 CUDA GPU 索引仅可在单个算力节点或账号内独立配置，批量部署不会覆盖上述节点独立配置。
          </div>

          {/* Batch apply allowed common fields */}
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3.5 space-y-3">
            <label className="flex items-center gap-2 font-semibold text-slate-200 cursor-pointer">
              <input
                type="checkbox"
                checked={applyConfig}
                onChange={(e) => setApplyConfig(e.target.checked)}
                className="accent-amber-500"
              />
              同步下发公共部署参数到所选节点
            </label>

            {applyConfig && (
              <div className="space-y-3 pt-1">
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block font-semibold mb-1">
                      节点工作目录 (work_dir)
                    </label>
                    <input
                      value={workDir}
                      onChange={(e) => setWorkDir(e.target.value)}
                      placeholder="~/jasna-work"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                    />
                    <p className="mt-1 text-[10px] text-slate-500">
                      本机与 SSH 节点生效，Colab 固定为 /content
                    </p>
                  </div>
                  <div>
                    <label className="block font-semibold mb-1">Jasna 安装目录 (jasna_root)</label>
                    <input
                      value={jasnaRoot}
                      onChange={(e) => setJasnaRoot(e.target.value)}
                      placeholder="~/jasna-pipeline"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                    />
                  </div>
                  <div>
                    <label className="block font-semibold mb-1">
                      默认下载 / 输入目录 (download_dir)
                    </label>
                    <input
                      value={downloadDir}
                      onChange={(e) => setDownloadDir(e.target.value)}
                      placeholder="~/jasna-work/inputs"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                    />
                  </div>
                  <div>
                    <label className="block font-semibold mb-1">默认输出目录 (output_dir)</label>
                    <input
                      value={outputDir}
                      onChange={(e) => setOutputDir(e.target.value)}
                      placeholder="~/jasna-work/outputs"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                    />
                  </div>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block font-semibold mb-1">默认上传 / 归档通道</label>
                    <select
                      value={uploadMode}
                      onChange={(e) => setUploadMode(e.target.value as AllowedBatchUploadMode)}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2"
                    >
                      <option value="none">不自动上传（仅保留到节点输出目录）</option>
                      <option value="local_dir">本地目录归档 (local_dir)</option>
                      <option value="rclone">rclone 无头上传（网盘 / S3）</option>
                    </select>
                  </div>
                  <div>
                    <label className="block font-semibold mb-1">上传 / 归档目录 (local_copy_dir)</label>
                    <input
                      value={localCopyDir}
                      onChange={(e) => setLocalCopyDir(e.target.value)}
                      placeholder="~/jasna-archive 或 /mnt/nas/output"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                    />
                  </div>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block font-semibold mb-1">指定 Jasna 版本号 (留空=最新)</label>
                    <input
                      value={releaseVersion}
                      onChange={(e) => setReleaseVersion(e.target.value)}
                      placeholder="例如 v0.12.3"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                    />
                  </div>
                  <div>
                    <label className="block font-semibold mb-1">手动并行上限 (1-3)</label>
                    <input
                      type="number"
                      min={1}
                      max={3}
                      value={maxConcurrent}
                      onChange={(e) =>
                        setMaxConcurrent(Math.max(1, Math.min(3, Number(e.target.value) || 3)))
                      }
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 font-mono"
                    />
                  </div>
                </div>

                <label className="flex items-start gap-2.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-2.5 cursor-pointer">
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
              </div>
            )}
          </div>

          {/* Shared rclone.conf uniform push */}
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3.5 space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <label className="flex items-center gap-2 font-semibold text-slate-200 cursor-pointer">
                <input
                  type="checkbox"
                  checked={syncRcloneConfig}
                  onChange={(e) => setSyncRcloneConfig(e.target.checked)}
                  className="accent-amber-500"
                />
                统一下发共享 <code className="font-mono">rclone.conf</code> 凭证到所选节点
              </label>
              <div className="flex items-center gap-2">
                {rcloneConfigSet && (
                  <span className="text-[11px] text-emerald-400">本机已存共享 rclone.conf</span>
                )}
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

            {syncRcloneConfig && (
              <>
                <textarea
                  rows={3}
                  value={rcloneConfig}
                  onChange={(e) => {
                    setRcloneConfig(e.target.value);
                    setClearRclone(false);
                  }}
                  placeholder={
                    rcloneConfigSet && !clearRclone
                      ? '留空将直接下发本机已保存的共享 rclone.conf；如需更换可在此粘贴新配置'
                      : '[gdrive]\ntype = drive\nscope = drive\ntoken = {"access_token":"..."}'
                  }
                  spellCheck={false}
                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-2.5 font-mono text-[11px]"
                />
                {rcloneConfigSet && (
                  <label className="inline-flex items-center gap-1.5 text-[11px] text-rose-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={clearRclone}
                      onChange={(e) => setClearRclone(e.target.checked)}
                    />
                    保存默认配置时清除已存储的共享 rclone.conf
                  </label>
                )}
              </>
            )}
          </div>

          <label className="flex items-center gap-2 text-slate-300 cursor-pointer">
            <input
              type="checkbox"
              checked={updateExisting}
              onChange={(e) => setUpdateExisting(e.target.checked)}
              className="accent-amber-500"
            />
            对已部署 Jasna 的所选节点同步检查升级 (<code className="font-mono">update</code>)
          </label>
        </div>

        <div className="px-4 sm:px-6 py-3.5 sm:py-4 border-t border-slate-200 dark:border-slate-800 flex flex-wrap justify-end gap-2">
          <button
            type="button"
            disabled={submitting || savingDefaults}
            onClick={onClose}
            className="px-4 py-2 rounded-xl text-xs border border-slate-300 dark:border-slate-700 cursor-pointer disabled:opacity-40"
          >
            关闭
          </button>
          <button
            type="button"
            disabled={submitting || savingDefaults}
            onClick={() => void handleSaveDefaultsOnly()}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold border border-sky-500/40 bg-sky-500/15 hover:bg-sky-500/25 text-sky-300 cursor-pointer disabled:opacity-50"
          >
            {savingDefaults && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
            {savingDefaults ? '保存中...' : '仅保存默认配置'}
          </button>
          <button
            type="submit"
            disabled={submitting || savingDefaults || selectedNodes.length === 0}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
          >
            {submitting ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Rocket className="w-3.5 h-3.5" />}
            {submitting ? '正在提交后台任务...' : `一键批量部署 (${selectedNodes.length} 台节点)`}
          </button>
        </div>
      </form>
    </div>
  );
};
