import React, { useEffect } from 'react';
import { Cloud, Loader2, Lock, MemoryStick, RefreshCw } from 'lucide-react';
import {
  CREATE_COLAB_BTN_PRIMARY_CLASS,
  CREATE_COLAB_DEVICE_LABEL,
  getHardwarePreset,
  getHardwareRestrictionReason,
  getHighMemRestrictionReason,
  HARDWARE_PRESETS,
  pickAllowedHardwareId,
  type AccountHardwareEligibility,
} from '../constants/hardware';
import type { AccountSummary, UsageInfo } from '../types';
import { AccountBadge, getSubscriptionTierMeta, isAccountReadyForColab } from './AccountBadge';
import { HardwareSelector } from './HardwareSelector';
import { CHECKBOX_CLASS, INPUT_CLASS, SELECT_CLASS } from './ui/FormControls';

export interface ColabDeviceCreateValues {
  accountId: string;
  name: string;
  hardware: string;
  highMem: boolean;
  autoRetry: boolean;
  retryInterval: number;
  maxRetries: number;
}

export const DEFAULT_COLAB_CREATE_VALUES: Omit<ColabDeviceCreateValues, 'accountId'> = {
  name: '',
  hardware: 'T4',
  highMem: false,
  autoRetry: true,
  retryInterval: 15,
  maxRetries: 0,
};

export const COLAB_CREATE_PREFS_STORAGE_KEY = 'colab_create_device_prefs_v1';

type ColabCreatePrefs = Pick<ColabDeviceCreateValues, 'hardware' | 'retryInterval' | 'maxRetries'>;

function clampRetryInterval(value: unknown, fallback: number): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return fallback;
  return Math.max(5, Math.min(300, Math.floor(value)));
}

function clampMaxRetries(value: unknown, fallback: number): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return fallback;
  return Math.max(0, Math.min(100, Math.floor(value)));
}

export function loadColabCreateDefaults(): Omit<ColabDeviceCreateValues, 'accountId'> {
  try {
    const raw = localStorage.getItem(COLAB_CREATE_PREFS_STORAGE_KEY);
    if (!raw) return { ...DEFAULT_COLAB_CREATE_VALUES };
    const parsed = JSON.parse(raw) as Partial<ColabCreatePrefs> | null;
    if (!parsed || typeof parsed !== 'object') return { ...DEFAULT_COLAB_CREATE_VALUES };
    const hardware =
      typeof parsed.hardware === 'string' && HARDWARE_PRESETS.some((p) => p.id === parsed.hardware)
        ? parsed.hardware
        : DEFAULT_COLAB_CREATE_VALUES.hardware;
    const retryInterval = clampRetryInterval(parsed.retryInterval, DEFAULT_COLAB_CREATE_VALUES.retryInterval);
    const maxRetries = clampMaxRetries(parsed.maxRetries, DEFAULT_COLAB_CREATE_VALUES.maxRetries);
    return {
      ...DEFAULT_COLAB_CREATE_VALUES,
      hardware,
      retryInterval,
      maxRetries,
    };
  } catch {
    return { ...DEFAULT_COLAB_CREATE_VALUES };
  }
}

export function saveColabCreatePrefs(prefs: ColabCreatePrefs): void {
  try {
    const hardware =
      typeof prefs.hardware === 'string' && HARDWARE_PRESETS.some((p) => p.id === prefs.hardware)
        ? prefs.hardware
        : DEFAULT_COLAB_CREATE_VALUES.hardware;
    const payload: ColabCreatePrefs = {
      hardware,
      retryInterval: clampRetryInterval(prefs.retryInterval, DEFAULT_COLAB_CREATE_VALUES.retryInterval),
      maxRetries: clampMaxRetries(prefs.maxRetries, DEFAULT_COLAB_CREATE_VALUES.maxRetries),
    };
    localStorage.setItem(COLAB_CREATE_PREFS_STORAGE_KEY, JSON.stringify(payload));
  } catch {
    // Ignore storage quota or private mode errors
  }
}

export interface ColabDeviceCreateFormProps {
  values: ColabDeviceCreateValues;
  onChange: React.Dispatch<React.SetStateAction<ColabDeviceCreateValues>>;
  accounts: AccountSummary[];
  usage?: UsageInfo | null;
  defaultAccountId?: string;
  submitting?: boolean;
  submitLabel?: string;
  submitIcon?: React.ReactNode;
  secondaryActions?: React.ReactNode;
  onSubmit: (e: React.FormEvent) => void;
}

export const ColabDeviceCreateForm: React.FC<ColabDeviceCreateFormProps> = ({
  values,
  onChange,
  accounts,
  usage,
  defaultAccountId = 'default',
  submitting = false,
  submitLabel = CREATE_COLAB_DEVICE_LABEL,
  submitIcon,
  secondaryActions,
  onSubmit,
}) => {
  const readyAccounts = accounts.filter(isAccountReadyForColab);
  const enabledAccounts = accounts.filter((a) => a.enabled);
  const selectableAccounts = readyAccounts.length > 0 ? readyAccounts : enabledAccounts;
  const preset = getHardwarePreset(values.hardware);
  const defaultNamePrefix = (preset.gpu || preset.tpu || 'cpu').toLowerCase();
  const selectedAccount = accounts.find((a) => a.id === values.accountId);
  const matchedAccountUsage = usage?.accounts?.find((item) => item.account_id === values.accountId);
  const effectiveBalance =
    matchedAccountUsage?.balance ?? selectedAccount?.balance ?? usage?.balance;
  const effectiveTier = matchedAccountUsage?.subscription_tier ?? selectedAccount?.subscription_tier;
  const effectiveTierSource =
    matchedAccountUsage?.subscription_tier_source ?? selectedAccount?.subscription_tier_source;
  const effectiveEligibleGpus = matchedAccountUsage?.eligible_gpus ?? selectedAccount?.eligible_gpus;
  const effectiveIneligibleGpus =
    matchedAccountUsage?.ineligible_gpus ?? selectedAccount?.ineligible_gpus;
  const effectiveEligibleTpus = matchedAccountUsage?.eligible_tpus ?? selectedAccount?.eligible_tpus;
  const effectiveIneligibleTpus =
    matchedAccountUsage?.ineligible_tpus ?? selectedAccount?.ineligible_tpus;

  const elig: AccountHardwareEligibility = {
    subscriptionTier: effectiveTier,
    subscriptionTierSource: effectiveTierSource,
    eligibleGpus: effectiveEligibleGpus,
    ineligibleGpus: effectiveIneligibleGpus,
    eligibleTpus: effectiveEligibleTpus,
    ineligibleTpus: effectiveIneligibleTpus,
  };
  const eligSignature = JSON.stringify([
    effectiveTier || '',
    effectiveEligibleGpus || [],
    effectiveIneligibleGpus || [],
    effectiveEligibleTpus || [],
    effectiveIneligibleTpus || [],
  ]);
  const currentHardwareRestriction = getHardwareRestrictionReason(preset, elig);
  const highMemRestriction = getHighMemRestrictionReason(preset, elig);
  const hasAnyRestriction =
    Boolean(highMemRestriction) ||
    HARDWARE_PRESETS.some((p) => Boolean(getHardwareRestrictionReason(p, elig)));

  useEffect(() => {
    const nextHw = pickAllowedHardwareId(values.hardware, elig);
    const nextPreset = getHardwarePreset(nextHw);
    const nextHighMemBlocked = Boolean(getHighMemRestrictionReason(nextPreset, elig));
    const shouldClearHighMem = values.highMem && (nextPreset.singleShape || nextHighMemBlocked);
    if (nextHw !== values.hardware || shouldClearHighMem) {
      onChange((prev) => ({
        ...prev,
        hardware: nextHw,
        highMem: nextPreset.singleShape || nextHighMemBlocked ? false : prev.highMem,
      }));
    }
  }, [values.accountId, values.hardware, values.highMem, eligSignature]);

  return (
    <form onSubmit={onSubmit} className="space-y-4">
      <div className={`grid grid-cols-1 ${accounts.length > 0 ? 'md:grid-cols-2' : ''} gap-3.5 items-start`}>
        {accounts.length > 0 && (
          <div>
            <div className="flex items-center justify-between gap-2 mb-1.5">
              <label className="block text-xs font-medium text-slate-700 dark:text-slate-300">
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
            {selectableAccounts.length === 0 ? (
              <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 px-3.5 py-2.5 text-xs text-rose-600 dark:text-rose-400">
                当前没有可用的 Google 账号，请先添加或启用账号后再创建 Colab 设备。
              </div>
            ) : (
              <select
                value={values.accountId}
                onChange={(e) => onChange((prev) => ({ ...prev, accountId: e.target.value }))}
                disabled={submitting}
                className={SELECT_CLASS}
              >
                {selectableAccounts.map((acc) => {
                  const accUsage = usage?.accounts?.find((u) => u.account_id === acc.id);
                  const bal = accUsage?.balance ?? acc.balance;
                  const tierMeta = getSubscriptionTierMeta(
                    accUsage?.subscription_tier ?? acc.subscription_tier,
                    accUsage?.subscription_tier_source ?? acc.subscription_tier_source,
                  );
                  const parts = [acc.name];
                  if (tierMeta) parts.push(tierMeta.label);
                  if (acc.email) parts.push(acc.email);
                  if (bal !== undefined) parts.push(`${bal.toFixed(1)} CU`);
                  if (acc.is_default || acc.id === defaultAccountId) parts.push('默认');
                  if (!isAccountReadyForColab(acc)) parts.push('待验证');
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
          <label className="block text-xs font-medium text-slate-700 dark:text-slate-300 mb-1.5">
            设备会话名称{' '}
            <span className="font-normal text-slate-400">
              (可选，留空默认 {defaultNamePrefix}-xxx)
            </span>
          </label>
          <input
            type="text"
            value={values.name}
            onChange={(e) => onChange((prev) => ({ ...prev, name: e.target.value }))}
            placeholder={`例如：${defaultNamePrefix}-01（留空自动生成 ${defaultNamePrefix}-xxx）`}
            disabled={submitting}
            className={INPUT_CLASS}
          />
        </div>
      </div>

      {accounts.length > 0 && hasAnyRestriction && (
        <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-[11px] text-amber-700 dark:text-amber-300 flex items-center gap-2">
          <Lock className="w-3.5 h-3.5 shrink-0" />
          <span>
            {effectiveTier === 'free'
              ? '当前账号为免费版，已限制仅可创建允许的设备规格（不支持 High-RAM 与受限高阶 GPU/TPU）。'
              : `已按当前账号权限限制可选设备${effectiveEligibleGpus?.length ? `（可用 GPU：${effectiveEligibleGpus.join(' · ')}）` : ''}。`}
          </span>
        </div>
      )}

      <div>
        <label className="block text-xs font-medium text-slate-700 dark:text-slate-300 mb-2">
          选择加速器规格与参考费率
        </label>
        <HardwareSelector
          selected={values.hardware}
          onSelect={(hw) => {
            saveColabCreatePrefs({
              hardware: hw,
              retryInterval: values.retryInterval,
              maxRetries: values.maxRetries,
            });
            onChange((prev) => ({ ...prev, hardware: hw }));
          }}
          balance={effectiveBalance}
          subscriptionTier={effectiveTier}
          subscriptionTierSource={effectiveTierSource}
          eligibleGpus={effectiveEligibleGpus}
          ineligibleGpus={effectiveIneligibleGpus}
          eligibleTpus={effectiveEligibleTpus}
          ineligibleTpus={effectiveIneligibleTpus}
          disabled={submitting}
        />
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-3 items-stretch">
        <label className="lg:col-span-5 flex items-start justify-between gap-3 p-3.5 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 cursor-pointer">
          <div className="flex items-start gap-2.5">
            <MemoryStick className="w-5 h-5 text-indigo-500 dark:text-indigo-400 shrink-0 mt-0.5" />
            <div>
              <div className="text-xs font-semibold text-slate-900 dark:text-slate-100">高内存规格 (--high-mem)</div>
              <div className={`text-[11px] mt-0.5 ${highMemRestriction ? 'text-amber-600 dark:text-amber-400' : 'text-slate-500 dark:text-slate-400'}`}>
                {preset.singleShape
                  ? `${preset.label} (${preset.realModel}) 仅提供单一内存规格，CLI 将自动忽略此参数`
                  : highMemRestriction || '申请 High-RAM 大内存实例（需要 Colab Pro / Pro+ 权限，费率略高）'}
              </div>
            </div>
          </div>
          <input
            type="checkbox"
            checked={preset.singleShape || Boolean(highMemRestriction) ? false : values.highMem}
            disabled={submitting || preset.singleShape || Boolean(highMemRestriction)}
            onChange={(e) => onChange((prev) => ({ ...prev, highMem: e.target.checked }))}
            className={`${CHECKBOX_CLASS} mt-0.5 disabled:opacity-40`}
          />
        </label>

        <div className="lg:col-span-7 rounded-xl border border-amber-500/30 bg-amber-500/5 p-3.5 space-y-3">
        <label className="flex items-start justify-between gap-3 cursor-pointer">
          <div className="flex items-start gap-2.5">
            <RefreshCw className="w-4 h-4 text-amber-500 mt-0.5 shrink-0" />
            <div>
              <div className="text-xs font-semibold text-slate-900 dark:text-slate-100">
                后台自动重试直到成功 (推荐)
              </div>
              <div className="text-[11px] text-slate-500 dark:text-slate-400">
                遇到 <code className="text-amber-600 dark:text-amber-400">503 Service Unavailable</code>、网关波动或网络抖动时持续排队重试；遇到 <code className="text-rose-500 dark:text-rose-400">HTTP 412</code>（活跃会话/配额上限）时自动停止
              </div>
            </div>
          </div>
          <input
            type="checkbox"
            checked={values.autoRetry}
            disabled={submitting}
            onChange={(e) => onChange((prev) => ({ ...prev, autoRetry: e.target.checked }))}
            className={`${CHECKBOX_CLASS} mt-0.5`}
          />
        </label>

        {values.autoRetry && (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-2 border-t border-amber-500/20 text-xs">
            <div>
              <label className="block text-slate-500 dark:text-slate-400 mb-1.5">重试间隔 (5-300 秒)</label>
              <div className="flex flex-wrap items-center gap-1.5">
                {[10, 15, 30, 60].map((sec) => (
                  <button
                    key={sec}
                    type="button"
                    disabled={submitting}
                    onClick={() => {
                      saveColabCreatePrefs({
                        hardware: values.hardware,
                        retryInterval: sec,
                        maxRetries: values.maxRetries,
                      });
                      onChange((prev) => ({ ...prev, retryInterval: sec }));
                    }}
                    className={`px-2.5 py-1 rounded-lg border font-mono cursor-pointer ${
                      values.retryInterval === sec
                        ? 'border-amber-500 bg-amber-500/20 text-amber-600 dark:text-amber-400 font-semibold'
                        : 'border-slate-300 dark:border-slate-700 text-slate-500 dark:text-slate-400'
                    }`}
                  >
                    {sec}s
                  </button>
                ))}
                <input
                  type="number"
                  min={5}
                  max={300}
                  disabled={submitting}
                  value={values.retryInterval}
                  onChange={(e) => {
                    const num = Math.max(5, Math.min(300, Math.floor(Number(e.target.value) || 15)));
                    saveColabCreatePrefs({
                      hardware: values.hardware,
                      retryInterval: num,
                      maxRetries: values.maxRetries,
                    });
                    onChange((prev) => ({ ...prev, retryInterval: num }));
                  }}
                  className="w-16 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-2 py-1 font-mono focus:outline-none focus:ring-2 focus:ring-amber-500/50"
                />
              </div>
            </div>
            <div>
              <label className="block text-slate-500 dark:text-slate-400 mb-1.5">
                最大重试次数 (0 = 无限重试, 0-100)
              </label>
              <input
                type="number"
                min={0}
                max={100}
                disabled={submitting}
                value={values.maxRetries}
                onChange={(e) => {
                  const num = Math.max(0, Math.min(100, Math.floor(Number(e.target.value) || 0)));
                  saveColabCreatePrefs({
                    hardware: values.hardware,
                    retryInterval: values.retryInterval,
                    maxRetries: num,
                  });
                  onChange((prev) => ({ ...prev, maxRetries: num }));
                }}
                className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-2.5 py-1 font-mono focus:outline-none focus:ring-2 focus:ring-amber-500/50"
              />
            </div>
          </div>
        )}
        </div>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-3 pt-2 border-t border-slate-200 dark:border-slate-800">
        <div>{secondaryActions}</div>
        <button
          type="submit"
          disabled={
            submitting ||
            (accounts.length > 0 && selectableAccounts.length === 0) ||
            Boolean(currentHardwareRestriction) ||
            (values.highMem && Boolean(highMemRestriction))
          }
          className={`inline-flex items-center gap-2 px-5 py-2 rounded-xl text-xs sm:text-sm disabled:opacity-60 ${CREATE_COLAB_BTN_PRIMARY_CLASS}`}
        >
          {submitting ? <Loader2 className="w-4 h-4 animate-spin" /> : submitIcon || <Cloud className="w-4 h-4" />}
          {submitLabel}
        </button>
      </div>
    </form>
  );
};
