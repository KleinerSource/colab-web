import React from 'react';
import { ArrowRight, CheckCircle2, Cloud, Cpu, FilterX, Layers, Server, Sparkles, Users } from 'lucide-react';
import { CREATE_COLAB_BTN_PRIMARY_CLASS, CREATE_COLAB_DEVICE_LABEL } from '../constants/hardware';
import type { NavTab, WizardSource } from '../types';

interface NodeRequiredEmptyStateProps {
  featureTitle: string;
  featureDesc: string;
  variant?: 'any' | 'colab';
  totalNodeCount: number;
  accountScope?: string;
  colabEnabled?: boolean;
  hasReadyColabAccount?: boolean;
  onResetScope?: () => void;
  onOpenWizard: (source?: WizardSource) => void;
  onNavigate: (tab: NavTab) => void;
  onOpenCreateColab?: () => void;
}

export const NodeRequiredEmptyState: React.FC<NodeRequiredEmptyStateProps> = ({
  featureTitle,
  featureDesc,
  variant = 'any',
  totalNodeCount,
  accountScope = 'all',
  colabEnabled = false,
  hasReadyColabAccount = false,
  onResetScope,
  onOpenWizard,
  onNavigate,
  onOpenCreateColab,
}) => {
  // Case A: Filtered scope has 0 nodes, while other providers/accounts have active nodes
  if (variant === 'any' && totalNodeCount > 0 && accountScope !== 'all') {
    return (
      <div className="rounded-2xl border border-dashed border-amber-500/40 bg-amber-500/5 p-8 sm:p-10 text-center space-y-4">
        <div className="w-12 h-12 rounded-2xl bg-amber-500/15 text-amber-500 flex items-center justify-center mx-auto">
          <Layers className="w-6 h-6" />
        </div>
        <div className="space-y-1.5">
          <h3 className="text-base font-semibold text-slate-900 dark:text-slate-100">
            当前筛选范围下暂无算力节点
          </h3>
          <p className="text-xs text-slate-500 dark:text-slate-400 max-w-lg mx-auto">
            全部算力范围内当前共有 <strong className="text-amber-500">{totalNodeCount}</strong> 台在线节点可用；你可以恢复显示全部节点，或继续通过向导接入新节点。
          </p>
        </div>
        <div className="flex flex-wrap items-center justify-center gap-2.5 pt-1">
          {onResetScope && (
            <button
              type="button"
              onClick={onResetScope}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer"
            >
              <FilterX className="w-4 h-4" />
              切换为全部算力节点 ({totalNodeCount})
            </button>
          )}
          <button
            type="button"
            onClick={() => onOpenWizard()}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <Sparkles className="w-3.5 h-3.5 text-amber-500" />
            打开创建向导
          </button>
        </div>
      </div>
    );
  }

  // Case C: Colab-only feature (Workbench / Packages)
  if (variant === 'colab') {
    return (
      <div className="rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 bg-white dark:bg-slate-900/50 p-8 sm:p-10 text-center space-y-5">
        <div className="w-12 h-12 rounded-2xl bg-amber-500/15 text-amber-500 flex items-center justify-center mx-auto">
          <Cloud className="w-6 h-6" />
        </div>
        <div className="space-y-1.5">
          <h3 className="text-base font-semibold text-slate-900 dark:text-slate-100">
            {featureTitle}需要 Google Colab 算力节点
          </h3>
          <p className="text-xs text-slate-500 dark:text-slate-400 max-w-lg mx-auto">
            {featureDesc}（本机 GPU 与私有 SSH 服务器请使用「Jasna 工作室」「文件管理」与「实时终端」）。
          </p>
        </div>

        <div className="max-w-lg mx-auto grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-left text-xs">
          <div
            className={`rounded-xl border p-3 ${
              colabEnabled && hasReadyColabAccount
                ? 'border-emerald-500/30 bg-emerald-500/5'
                : 'border-amber-500/30 bg-amber-500/5'
            }`}
          >
            <div className="flex items-center justify-between font-semibold">
              <span>1. 登录 Colab 账号</span>
              {colabEnabled && hasReadyColabAccount ? (
                <CheckCircle2 className="w-4 h-4 text-emerald-500" />
              ) : (
                <span className="text-[10px] px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-500">待完成</span>
              )}
            </div>
            <p className="text-[11px] text-slate-500 mt-1">
              {colabEnabled && hasReadyColabAccount
                ? '已具备可用的 Google Colab 授权账号'
                : '开启 Colab 扩展并完成至少一个 Google 账号授权'}
            </p>
          </div>
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3">
            <div className="flex items-center justify-between font-semibold">
              <span>2. 创建 Colab 设备</span>
              <span className="text-[10px] px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-500">
                成为算力节点
              </span>
            </div>
            <p className="text-[11px] text-slate-500 mt-1">
              选择 CPU / GPU / TPU 规格并创建云端运行时后即可使用本功能
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-center gap-2.5">
          {colabEnabled && hasReadyColabAccount ? (
            <button
              type="button"
              onClick={() => (onOpenCreateColab ? onOpenCreateColab() : onOpenWizard('colab'))}
              className={`inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs ${CREATE_COLAB_BTN_PRIMARY_CLASS}`}
            >
              <Cloud className="w-4 h-4" />
              {CREATE_COLAB_DEVICE_LABEL}
            </button>
          ) : (
            <button
              type="button"
              onClick={() => onOpenWizard('colab')}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer"
            >
              <Sparkles className="w-4 h-4" />
              通过向导登录 Colab 账号并创建设备
            </button>
          )}
          {colabEnabled && (
            <button
              type="button"
              onClick={() => onNavigate('accounts')}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <Users className="w-3.5 h-3.5" />
              前往 Colab 账号管理
            </button>
          )}
        </div>
      </div>
    );
  }

  // Case B: Global 0 compute nodes
  return (
    <div className="rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 bg-white dark:bg-slate-900/50 p-7 sm:p-10 text-center space-y-5">
      <div className="w-12 h-12 rounded-2xl bg-amber-500/15 text-amber-500 flex items-center justify-center mx-auto">
        <Server className="w-6 h-6" />
      </div>
      <div className="space-y-1.5">
        <h3 className="text-base font-semibold text-slate-900 dark:text-slate-100">
          请先添加算力节点，再使用「{featureTitle}」
        </h3>
        <p className="text-xs text-slate-500 dark:text-slate-400 max-w-xl mx-auto">
          {featureDesc}
        </p>
      </div>

      <div className="max-w-2xl mx-auto grid grid-cols-1 sm:grid-cols-3 gap-2.5 text-left text-xs">
        <div className="rounded-xl border border-amber-500/30 bg-amber-500/5 p-3 space-y-1">
          <div className="font-semibold text-amber-600 dark:text-amber-400 flex items-center gap-1.5">
            <Cpu className="w-3.5 h-3.5" /> ① 添加算力设备
          </div>
          <p className="text-[11px] text-slate-500 dark:text-slate-400">
            本机 Linux GPU 或 SSH 服务器可直接接入；Colab 需先登录账号再创建设备。
          </p>
        </div>
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3 space-y-1">
          <div className="font-semibold text-slate-700 dark:text-slate-200 flex items-center gap-1.5">
            <CheckCircle2 className="w-3.5 h-3.5 text-emerald-500" /> ② 成为算力节点
          </div>
          <p className="text-[11px] text-slate-500 dark:text-slate-400">
            节点在线后可进行硬件遥测、环境预检、文件上传与批量视频下载。
          </p>
        </div>
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3 space-y-1">
          <div className="font-semibold text-slate-700 dark:text-slate-200 flex items-center gap-1.5">
            <ArrowRight className="w-3.5 h-3.5 text-sky-500" /> ③ 部署与运行 Jasna
          </div>
          <p className="text-[11px] text-slate-500 dark:text-slate-400">
            在「Jasna 工作室」一键部署并激活后，即可发布视频修复并发任务。
          </p>
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-center gap-2.5 pt-1">
        <button
          type="button"
          onClick={() => onOpenWizard()}
          className="inline-flex items-center gap-1.5 px-5 py-2.5 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 shadow-sm cursor-pointer"
        >
          <Sparkles className="w-4 h-4" />
          打开创建向导
        </button>
        <button
          type="button"
          onClick={() => onNavigate('devices')}
          className="inline-flex items-center gap-1.5 px-4 py-2.5 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
        >
          <Server className="w-3.5 h-3.5" />
          前往算力节点管理
        </button>
      </div>
    </div>
  );
};
