import React, { useCallback, useEffect, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  ClipboardCopy,
  Cpu,
  Download,
  HardDrive,
  Loader2,
  RefreshCw,
  ShieldCheck,
  Terminal,
  XCircle,
} from 'lucide-react';
import { ApiError, api } from '../api/client';
import type { PreflightReport } from '../types';
import { useToast } from './Toast';
import { formatGPUSummary } from '../constants/jasna';

interface PreflightPanelProps {
  session: string;
  autoLoad?: boolean;
  onReportLoaded?: (report: PreflightReport) => void;
  onDownloadWeights?: () => void;
}

export const PreflightPanel: React.FC<PreflightPanelProps> = ({
  session,
  autoLoad = true,
  onReportLoaded,
  onDownloadWeights,
}) => {
  const { pushToast } = useToast();
  const [report, setReport] = useState<PreflightReport | null>(null);
  const [loading, setLoading] = useState(false);
  const [downloadingWeights, setDownloadingWeights] = useState(false);
  const [error, setError] = useState('');

  const runCheck = useCallback(
    async (force = false) => {
      if (!session) return;
      setLoading(true);
      setError('');
      try {
        const res = await api.jasnaPreflight(session, force);
        setReport(res);
        onReportLoaded?.(res);
      } catch (e) {
        const msg =
          e instanceof ApiError && e.hint
            ? e.hint
            : e instanceof Error
            ? e.message
            : '环境预检失败';
        setError(msg);
      } finally {
        setLoading(false);
      }
    },
    [session, onReportLoaded]
  );

  useEffect(() => {
    if (autoLoad && session) {
      void runCheck(false);
    }
  }, [autoLoad, session, runCheck]);

  const copyCmd = async (cmd: string) => {
    try {
      await navigator.clipboard.writeText(cmd);
      pushToast({ type: 'success', title: '已复制修复命令到剪贴板' });
    } catch {
      pushToast({ type: 'error', title: '复制失败' });
    }
  };

  const handleDownloadWeights = async () => {
    if (onDownloadWeights) {
      onDownloadWeights();
      return;
    }
    if (!session) return;
    setDownloadingWeights(true);
    try {
      await api.jasnaDeploy(session, { stage: 'weights' });
      pushToast({
        type: 'success',
        title: '已启动 LTX 模型权重预下载',
        detail: '正在后台断点续传拉取模型权重（不占用激活码）',
      });
    } catch (e) {
      pushToast({
        type: 'error',
        title: '启动权重下载失败',
        detail: e instanceof Error ? e.message : String(e),
      });
    } finally {
      setDownloadingWeights(false);
    }
  };

  return (
    <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/60 p-4 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <ShieldCheck className="w-4 h-4 text-sky-500" />
          <h4 className="text-sm font-semibold">节点环境预检（OS / GPU 驱动 / CUDA / NVENC / 依赖 / rclone 与模型权重）</h4>
        </div>
        <button
          type="button"
          onClick={() => void runCheck(true)}
          disabled={loading}
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer disabled:opacity-50"
        >
          {loading ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
          {loading ? '检测中...' : '重新检测'}
        </button>
      </div>

      {error && (
        <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3 text-xs text-rose-400">
          {error}
        </div>
      )}

      {!report && loading && (
        <div className="py-6 flex items-center justify-center gap-2 text-xs text-slate-400">
          <Loader2 className="w-4 h-4 animate-spin" />
          正在连接节点运行 Ubuntu / Debian / GPU 预检探针...
        </div>
      )}

      {report && (
        <>
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2.5 text-xs">
            <div className="rounded-xl border border-slate-200/80 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-2.5">
              <div className="text-[11px] text-slate-500">操作系统 / 内核</div>
              <div className="font-medium truncate mt-0.5" title={`${report.os_pretty_name} (${report.kernel})`}>
                {report.os_pretty_name || `${report.os_id} ${report.os_version}`}
              </div>
              <div className="text-[11px] text-slate-400 font-mono">
                {report.arch} · pkg: {report.package_manager || 'unknown'}
                {report.is_container ? ' · 容器' : ''}
              </div>
            </div>

            <div className="rounded-xl border border-slate-200/80 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-2.5">
              <div className="text-[11px] text-slate-500">权限与自动装依赖</div>
              <div className="font-medium mt-0.5 flex items-center gap-1.5">
                <Terminal className="w-3.5 h-3.5 text-slate-400" />
                <span>{report.username || '-'}</span>
                <span
                  className={`text-[10px] px-1.5 py-0.5 rounded ${
                    report.can_auto_install_dep
                      ? 'bg-emerald-500/15 text-emerald-500'
                      : 'bg-amber-500/15 text-amber-500'
                  }`}
                >
                  {report.is_root
                    ? 'root'
                    : report.passwordless_sudo
                    ? 'sudo 免密'
                    : report.has_sudo
                    ? 'sudo 需密码'
                    : '无 sudo'}
                </span>
              </div>
              <div className="text-[11px] text-slate-400">
                {report.can_auto_install_dep ? '支持自动安装系统依赖' : '缺失系统依赖需手动提权安装'}
              </div>
            </div>

            <div className="rounded-xl border border-slate-200/80 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-2.5">
              <div className="text-[11px] text-slate-500 flex items-center gap-1">
                <Cpu className="w-3 h-3" /> GPU / Driver (&gt;=580)
              </div>
              <div className="font-medium mt-0.5 truncate" title={formatGPUSummary(report.gpus)}>
                {report.gpus.length > 0
                  ? formatGPUSummary(report.gpus)
                  : '未检测到 NVIDIA GPU'}
              </div>
              <div className="text-[11px] text-slate-400">
                Driver {report.driver_version || '-'} · CUDA {report.libcuda_ok ? 'OK' : '缺失'} · NVENC{' '}
                {report.nvenc_codecs?.length ? report.nvenc_codecs.join('/') : '未启用'}
              </div>
            </div>

            <div className="rounded-xl border border-slate-200/80 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-2.5">
              <div className="text-[11px] text-slate-500 flex items-center gap-1">
                <HardDrive className="w-3 h-3" /> 磁盘与就绪度
              </div>
              <div className="font-medium mt-0.5">
                可用 {report.disk_free_gb.toFixed(1)} GB / {report.disk_total_gb.toFixed(1)} GB
              </div>
              <div className="text-[11px] flex items-center gap-2 mt-0.5">
                <span className={report.ready_to_deploy ? 'text-emerald-500 font-medium' : 'text-amber-500'}>
                  部署: {report.ready_to_deploy ? '就绪' : '需处理'}
                </span>
                <span className={report.ready_to_run ? 'text-emerald-500 font-medium' : 'text-slate-400'}>
                  运行: {report.ready_to_run ? '就绪' : '未就绪'}
                </span>
              </div>
            </div>
          </div>

          {report.provider !== 'colab' && report.gpus.length > 1 && (
            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-2">
              {report.gpus.map((g, idx) => (
                <div
                  key={`pf-gpu-${g.index ?? idx}`}
                  className="rounded-xl border border-emerald-500/25 bg-emerald-500/5 px-3 py-2 text-[11px] space-y-0.5"
                >
                  <div className="font-semibold text-emerald-400 flex items-center justify-between gap-2">
                    <span>GPU #{g.index ?? idx}</span>
                    <span className="font-mono text-slate-400">{Math.round(g.mem_total_mb / 1024)} GB</span>
                  </div>
                  <div className="truncate text-slate-300" title={g.name}>
                    {g.name}
                  </div>
                  <div className="font-mono text-[10px] text-slate-400">
                    负载 {Math.round(g.util_percent)}% · 显存 {(g.mem_used_mb / 1024).toFixed(1)}G · {g.temp_c.toFixed(0)}°C
                  </div>
                </div>
              ))}
            </div>
          )}

          <div className="space-y-2">
            {report.checks.map((chk) => {
              const isPass = chk.status === 'pass';
              const isWarn = chk.status === 'warn';
              return (
                <div
                  key={chk.key}
                  className={`rounded-xl border px-3 py-2 text-xs ${
                    isPass
                      ? 'border-slate-200/70 dark:border-slate-800/80 bg-slate-50/40 dark:bg-slate-950/40'
                      : isWarn
                      ? 'border-amber-500/30 bg-amber-500/10'
                      : 'border-rose-500/30 bg-rose-500/10'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-start gap-2 min-w-0">
                      {isPass ? (
                        <CheckCircle2 className="w-4 h-4 text-emerald-500 shrink-0 mt-0.5" />
                      ) : isWarn ? (
                        <AlertTriangle className="w-4 h-4 text-amber-500 shrink-0 mt-0.5" />
                      ) : (
                        <XCircle className="w-4 h-4 text-rose-500 shrink-0 mt-0.5" />
                      )}
                      <div className="min-w-0">
                        <div className="font-medium flex flex-wrap items-center gap-2">
                          <span>{chk.label}</span>
                          <span className="text-[11px] font-normal text-slate-500 dark:text-slate-400">
                            {chk.summary}
                          </span>
                        </div>
                        {chk.detail && <div className="text-[11px] text-slate-500 dark:text-slate-400 mt-0.5">{chk.detail}</div>}
                      </div>
                    </div>
                    {chk.key === 'weights' && chk.status !== 'pass' && (
                      <button
                        type="button"
                        disabled={downloadingWeights}
                        onClick={() => void handleDownloadWeights()}
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 text-[11px] font-semibold shrink-0 cursor-pointer disabled:opacity-50"
                      >
                        {downloadingWeights ? (
                          <Loader2 className="w-3 h-3 animate-spin" />
                        ) : (
                          <Download className="w-3 h-3" />
                        )}
                        {report.weights_partial?.length ? '续传下载权重' : '单独下载权重'}
                      </button>
                    )}
                  </div>
                  {chk.remediation_cmd && (
                    <div className="mt-2 flex items-center justify-between gap-2 rounded-lg bg-slate-950/90 text-slate-200 px-2.5 py-1.5 font-mono text-[11px]">
                      <code className="overflow-x-auto whitespace-pre-wrap break-all">{chk.remediation_cmd}</code>
                      <button
                        type="button"
                        onClick={() => void copyCmd(chk.remediation_cmd!)}
                        className="inline-flex items-center gap-1 px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[10px] shrink-0 cursor-pointer"
                      >
                        <ClipboardCopy className="w-3 h-3" />
                        复制
                      </button>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </>
      )}
    </div>
  );
};
