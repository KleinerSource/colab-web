import React, { useEffect, useState } from 'react';
import { Loader2, MemoryStick, Plus, RefreshCw, Server, X } from 'lucide-react';
import { api } from '../api/client';
import { getHardwarePreset } from '../constants/hardware';
import type { AccountSummary, Job, UsageInfo } from '../types';
import { AccountBadge } from './AccountBadge';
import { HardwareSelector } from './HardwareSelector';
import { useToast } from './Toast';

interface CreateDeviceModalProps {
  open: boolean;
  usage?: UsageInfo | null;
  accounts?: AccountSummary[];
  defaultAccountId?: string;
  initialAccountId?: string;
  onClose: () => void;
  onCreated: (job: Job) => void;
}

export const CreateDeviceModal: React.FC<CreateDeviceModalProps> = ({
  open,
  usage,
  accounts = [],
  defaultAccountId = 'default',
  initialAccountId,
  onClose,
  onCreated,
}) => {
  const { pushToast } = useToast();
  const enabledAccounts = accounts.filter((a) => a.enabled);
  const resolvePreferredAccount = () => {
    if (initialAccountId && initialAccountId !== 'all' && enabledAccounts.some((a) => a.id === initialAccountId)) {
      return initialAccountId;
    }
    if (enabledAccounts.some((a) => a.id === defaultAccountId)) {
      return defaultAccountId;
    }
    return enabledAccounts[0]?.id || defaultAccountId || 'default';
  };

  const [accountId, setAccountId] = useState<string>(resolvePreferredAccount);
  const [name, setName] = useState('');
  const [selected, setSelected] = useState<string>('CPU');
  const [highMem, setHighMem] = useState(false);
  const [autoRetry, setAutoRetry] = useState(true);
  const [retryInterval, setRetryInterval] = useState(15);
  const [maxRetries, setMaxRetries] = useState(0);
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) {
      setSubmitting(false);
    } else {
      setAccountId(resolvePreferredAccount());
    }
  }, [open, initialAccountId, defaultAccountId]);

  if (!open) return null;

  const preset = getHardwarePreset(selected);
  const selectedAccount = accounts.find((a) => a.id === accountId);
  const matchedAccountUsage = usage?.accounts?.find((item) => item.account_id === accountId);
  const effectiveBalance =
    matchedAccountUsage?.balance ?? selectedAccount?.balance ?? usage?.balance;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (accounts.length > 0 && enabledAccounts.length === 0) {
      pushToast({ type: 'error', title: '无可用启用账号', detail: '请先在“账号管理”中启用至少一个 Colab 账号' });
      return;
    }
    setSubmitting(true);
    try {
      const { job } = await api.createSession({
        account_id: accountId || undefined,
        name: name.trim(),
        gpu: preset.gpu,
        tpu: preset.tpu,
        high_mem: preset.singleShape ? false : highMem,
        auto_retry: autoRetry,
        retry_interval_sec: retryInterval,
        max_retries: maxRetries,
      });
      pushToast({
        type: 'info',
        title: '已加入后台创建调度队列',
        detail: autoRetry
          ? `${job.title} · 遇到 503/资源不足将每 ${retryInterval}s 自动重试直到成功`
          : `${job.title} · 正在后台创建中`,
      });
      setName('');
      onCreated(job);
      onClose();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '提交后台创建任务失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/65 backdrop-blur-sm p-2 sm:p-4">
      <div className="w-full max-w-3xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden">
        <div className="flex items-center justify-between px-4 sm:px-6 py-3.5 sm:py-4 border-b border-slate-200 dark:border-slate-800">
          <div className="flex items-center gap-2.5">
            <div className="p-2 rounded-lg bg-amber-500/15 text-amber-500">
              <Plus className="w-5 h-5" />
            </div>
            <div>
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">后台调度创建 Colab 设备</h2>
              <p className="text-xs text-slate-500 dark:text-slate-400">
                提交后立即关闭弹窗在后台执行，不阻塞您继续操作其他页面
              </p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:text-slate-600 dark:hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <X className="w-5 h-5" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="p-4 sm:p-6 space-y-5 max-h-[90dvh] sm:max-h-[84vh] overflow-y-auto">
          {accounts.length > 0 && (
            <div>
              <div className="flex items-center justify-between gap-2 mb-1.5">
                <label className="block text-sm font-medium text-slate-700 dark:text-slate-300">
                  所属 Google 账号
                </label>
                {selectedAccount && (
                  <AccountBadge
                    name={selectedAccount.name}
                    color={selectedAccount.color}
                    email={selectedAccount.email}
                    compact
                  />
                )}
              </div>
              {enabledAccounts.length === 0 ? (
                <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-400">
                  当前没有启用的账号，请先前往“账号管理”启用账号后再创建设备。
                </div>
              ) : (
                <select
                  value={accountId}
                  onChange={(e) => setAccountId(e.target.value)}
                  disabled={submitting}
                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3.5 py-2.5 text-sm text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-amber-500/50"
                >
                  {enabledAccounts.map((acc) => {
                    const accUsage = usage?.accounts?.find((u) => u.account_id === acc.id);
                    const bal = accUsage?.balance ?? acc.balance;
                    const parts = [acc.name];
                    if (acc.email) parts.push(acc.email);
                    if (bal !== undefined) parts.push(`${bal.toFixed(1)} CU`);
                    if (acc.is_default || acc.id === defaultAccountId) parts.push('默认');
                    return (
                      <option key={acc.id} value={acc.id}>
                        {parts.join(' · ')}
                      </option>
                    );
                  })}
                </select>
              )}
            </div>
          )}

          <div>
            <label className="block text-sm font-medium text-slate-700 dark:text-slate-300 mb-1.5">
              设备会话名称 <span className="text-xs font-normal text-slate-400">(建议指定，留空则由 CLI 随机生成 6 位十六进制名)</span>
            </label>
            <input
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="例如：train-g4、exp-01"
              disabled={submitting}
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3.5 py-2.5 text-sm text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-amber-500/50"
            />
          </div>

          <div>
            <label className="block text-sm font-medium text-slate-700 dark:text-slate-300 mb-2">选择加速器规格与查看参考费率</label>
            <HardwareSelector
              selected={selected}
              onSelect={setSelected}
              balance={effectiveBalance}
              disabled={submitting}
            />
          </div>

          <div className="flex items-center justify-between p-3.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60">
            <div className="flex items-center gap-3">
              <MemoryStick className="w-5 h-5 text-indigo-400" />
              <div>
                <div className="text-sm font-medium text-slate-900 dark:text-slate-100">高内存规格 (--high-mem)</div>
                <div className="text-xs text-slate-500 dark:text-slate-400">
                  {preset.singleShape
                    ? `${preset.label} (${preset.realModel}) 仅提供单一内存规格，CLI 将自动忽略此参数`
                    : '申请 High-RAM 大内存实例（需要 Colab Pro / Pro+ 权限，费率略高）'}
                </div>
              </div>
            </div>
            <input
              type="checkbox"
              checked={preset.singleShape ? false : highMem}
              disabled={submitting || preset.singleShape}
              onChange={(e) => setHighMem(e.target.checked)}
              className="h-4 w-4 accent-amber-500 rounded cursor-pointer disabled:opacity-40"
            />
          </div>

          {/* Background Auto-Retry Policy */}
          <div className="rounded-xl border border-amber-500/30 bg-amber-500/5 p-4 space-y-3">
            <label className="flex items-start justify-between gap-3 cursor-pointer">
              <div className="flex items-start gap-2.5">
                <RefreshCw className="w-4 h-4 text-amber-500 mt-0.5 shrink-0" />
                <div>
                  <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                    后台自动重试直到成功 (推荐)
                  </div>
                  <div className="text-xs text-slate-500 dark:text-slate-400">
                    遇到 <code className="text-amber-400">503 Service Unavailable</code>、算力紧缺 (412) 或网络抖动时，在后台持续排队重试直至分配成功（遇到认证/参数错误会立即停止）
                  </div>
                </div>
              </div>
              <input
                type="checkbox"
                checked={autoRetry}
                onChange={(e) => setAutoRetry(e.target.checked)}
                className="h-4 w-4 accent-amber-500 rounded mt-0.5 cursor-pointer"
              />
            </label>

            {autoRetry && (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-2 border-t border-amber-500/20 text-xs">
                <div>
                  <label className="block text-slate-500 dark:text-slate-400 mb-1.5">重试间隔 (秒)</label>
                  <div className="flex items-center gap-1.5">
                    {[10, 15, 30, 60].map((sec) => (
                      <button
                        key={sec}
                        type="button"
                        onClick={() => setRetryInterval(sec)}
                        className={`px-2.5 py-1 rounded-lg border font-mono cursor-pointer ${
                          retryInterval === sec
                            ? 'border-amber-500 bg-amber-500/20 text-amber-400 font-semibold'
                            : 'border-slate-300 dark:border-slate-700 text-slate-400'
                        }`}
                      >
                        {sec}s
                      </button>
                    ))}
                    <input
                      type="number"
                      min={3}
                      max={600}
                      value={retryInterval}
                      onChange={(e) => setRetryInterval(Math.max(3, Number(e.target.value) || 15))}
                      className="w-16 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1 font-mono"
                    />
                  </div>
                </div>
                <div>
                  <label className="block text-slate-500 dark:text-slate-400 mb-1.5">最大重试次数 (0 = 无限重试直到成功)</label>
                  <input
                    type="number"
                    min={0}
                    value={maxRetries}
                    onChange={(e) => setMaxRetries(Math.max(0, Number(e.target.value) || 0))}
                    className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1 font-mono"
                  />
                </div>
              </div>
            )}
          </div>

          <div className="flex items-center justify-end gap-3 pt-2 border-t border-slate-200 dark:border-slate-800">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2 rounded-xl text-sm font-medium text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={submitting || (accounts.length > 0 && enabledAccounts.length === 0)}
              className="inline-flex items-center gap-2 px-5 py-2 rounded-xl text-sm font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 disabled:opacity-60 transition-colors cursor-pointer"
            >
              {submitting ? <Loader2 className="w-4 h-4 animate-spin" /> : <Server className="w-4 h-4" />}
              提交后台创建
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};
