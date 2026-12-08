import React, { useEffect, useState } from 'react';
import { AlertTriangle, Loader2, Save, Shield, UserCog } from 'lucide-react';
import { api } from '../api/client';
import { COLAB_DISPATCH_LIMIT_DEVICE_TYPES } from '../constants/hardware';
import type { AccountColor, AccountSummary } from '../types';
import {
  buildProxyConfig,
  createEmptyProxyDraft,
  parseProxyConfig,
  type ProxyDraft,
} from '../utils/proxy';
import {
  MAX_COLAB_RUNTIME_HOURS,
  MAX_COLAB_RUNTIME_MINUTES,
  formatMinutesCN,
  formatMinutesShort,
  resolveMaxColabRuntimeHours,
  type ColabRuntimeLimits,
} from '../utils/runtime';
import { AccountColorPicker, SubscriptionTierBadge } from './AccountBadge';
import { ProxyConfigFields } from './ProxyConfigFields';
import { useToast } from './Toast';
import { CHECKBOX_CLASS, INPUT_CLASS, INPUT_SM_CLASS, SwitchToggle } from './ui/FormControls';
import { Modal } from './ui/Modal';

interface EditAccountModalProps {
  account: AccountSummary | null;
  colabRuntimeLimits?: ColabRuntimeLimits;
  onClose: () => void;
  onSaved: (acc: AccountSummary) => void;
}

export const EditAccountModal: React.FC<EditAccountModalProps> = ({
  account,
  colabRuntimeLimits,
  onClose,
  onSaved,
}) => {
  const { pushToast } = useToast();
  const [name, setName] = useState('');
  const [color, setColor] = useState<AccountColor>('amber');
  const [enabled, setEnabled] = useState(true);
  const [notes, setNotes] = useState('');
  const [proxyDraft, setProxyDraft] = useState<ProxyDraft>(() => createEmptyProxyDraft());
  const [proxyAdvancedOpen, setProxyAdvancedOpen] = useState(false);
  const [proxyValidationErr, setProxyValidationErr] = useState('');
  const [proxyResult, setProxyResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [noProxy, setNoProxy] = useState('');
  const [lowBalanceStr, setLowBalanceStr] = useState('');
  const [dispatchMinMinutes, setDispatchMinMinutes] = useState<Record<string, number>>({});
  const [autoReleaseDevices, setAutoReleaseDevices] = useState<Record<string, boolean>>({});

  const [saving, setSaving] = useState(false);
  const [testingProxy, setTestingProxy] = useState(false);

  useEffect(() => {
    if (!account) return;
    setName(account.name || '');
    setColor((account.color as AccountColor) || 'amber');
    setEnabled(account.enabled);
    setNotes(account.notes || '');
    const parsedProxy = parseProxyConfig(account.http_proxy || '', account.https_proxy || '');
    setProxyDraft(parsedProxy.draft);
    setProxyAdvancedOpen(parsedProxy.shouldOpenAdvanced || Boolean(account.no_proxy));
    setProxyValidationErr('');
    setProxyResult(null);
    setNoProxy(account.no_proxy || '');
    setLowBalanceStr(
      account.alert_low_balance !== null && account.alert_low_balance !== undefined
        ? String(account.alert_low_balance)
        : ''
    );
    setDispatchMinMinutes({ ...(account.colab_dispatch_min_remaining_minutes || {}) });
    setAutoReleaseDevices({ ...(account.colab_auto_release_idle_devices || {}) });
  }, [account]);

  if (!account) return null;

  const accountMaxRuntimeHours = resolveMaxColabRuntimeHours(
    undefined,
    account.subscription_tier,
    colabRuntimeLimits
  );
  const accountMaxRuntimeMinutes = Math.round(accountMaxRuntimeHours * 60);

  const updateDeviceMinutes = (deviceId: string, nextHours: number, nextMinutes: number) => {
    const safeH = Math.max(
      0,
      Math.min(MAX_COLAB_RUNTIME_HOURS, Math.floor(Number.isFinite(nextHours) ? nextHours : 0))
    );
    const safeM =
      safeH >= MAX_COLAB_RUNTIME_HOURS
        ? 0
        : Math.max(0, Math.min(59, Math.floor(Number.isFinite(nextMinutes) ? nextMinutes : 0)));
    const total = safeH * 60 + safeM;
    setDispatchMinMinutes((prev) => {
      const next = { ...prev };
      if (total <= 0) {
        delete next[deviceId];
      } else {
        next[deviceId] = total;
      }
      return next;
    });
    if (total <= 0) {
      setAutoReleaseDevices((prev) => {
        if (!prev[deviceId]) return prev;
        const next = { ...prev };
        delete next[deviceId];
        return next;
      });
    }
  };

  const handleTestProxy = async () => {
    const built = buildProxyConfig(proxyDraft);
    if (built.error) {
      setProxyValidationErr(built.error);
      setProxyResult(null);
      return;
    }
    setProxyValidationErr('');
    setProxyResult(null);
    setTestingProxy(true);
    try {
      const res = await api.testAccountProxy(account.id, {
        http_proxy: built.http_proxy,
        https_proxy: built.https_proxy,
      });
      const targetLabel = built.maskedPreview || res.proxy || '继承全局 / 直连';
      if (res.ok) {
        setProxyResult({
          ok: true,
          msg: `连通成功 (${targetLabel} · HTTP ${res.status}, 延迟 ${res.latency_ms}ms)`,
        });
        pushToast({
          type: 'success',
          title: `代理连通正常 (HTTP ${res.status}, ${res.latency_ms}ms)`,
          detail: res.proxy ? `使用代理: ${res.proxy}` : '直连 / 继承环境变量',
        });
      } else {
        setProxyResult({
          ok: false,
          msg: `连接失败 (${targetLabel} · ${res.latency_ms}ms): ${res.error || '无法访问 colab.research.google.com'}`,
        });
        pushToast({
          type: 'error',
          title: '代理连接失败',
          detail: res.error || '无法访问 colab.research.google.com',
        });
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setProxyResult({ ok: false, msg: `检测异常: ${msg}` });
      pushToast({
        type: 'error',
        title: '测试代理出错',
        detail: msg,
      });
    } finally {
      setTestingProxy(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const builtProxy = buildProxyConfig(proxyDraft);
    if (builtProxy.error) {
      setProxyValidationErr(builtProxy.error);
      pushToast({ type: 'error', title: '代理配置不完整', detail: builtProxy.error });
      return;
    }
    setProxyValidationErr('');
    setSaving(true);
    try {
      const trimmedBal = lowBalanceStr.trim();
      const parsedBal = trimmedBal === '' ? null : Number(trimmedBal);
      if (parsedBal !== null && (!Number.isFinite(parsedBal) || parsedBal < 0)) {
        pushToast({ type: 'error', title: '低余额预警阈值必须为非负数字' });
        setSaving(false);
        return;
      }

      const cleanDispatchLimits: Record<string, number> = {};
      for (const [k, rawVal] of Object.entries(dispatchMinMinutes)) {
        const num = Math.floor(Number(rawVal));
        if (Number.isFinite(num) && num > 0) {
          cleanDispatchLimits[k] = Math.min(MAX_COLAB_RUNTIME_MINUTES, num);
        }
      }
      const cleanAutoReleaseDevices: Record<string, boolean> = {};
      for (const [k, enabledFlag] of Object.entries(autoReleaseDevices)) {
        if (enabledFlag && cleanDispatchLimits[k] > 0) {
          cleanAutoReleaseDevices[k] = true;
        }
      }

      const res = await api.updateAccount(account.id, {
        name: name.trim(),
        color,
        enabled,
        notes: notes.trim(),
        http_proxy: builtProxy.http_proxy,
        https_proxy: builtProxy.https_proxy,
        no_proxy: noProxy.trim(),
        alert_low_balance: parsedBal === null ? undefined : parsedBal,
        clear_alert_low_balance: parsedBal === null,
        colab_dispatch_min_remaining_minutes: cleanDispatchLimits,
        colab_auto_release_idle_devices: cleanAutoReleaseDevices,
        clear_jasna_override: true,
        clear_rclone_config: true,
      });

      pushToast({ type: 'success', title: `已保存账号 "${res.account.name}" 配置` });
      onSaved(res.account);
      onClose();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '保存账号配置失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={account !== null}
      onClose={onClose}
      title={`编辑账号配置：${account.name}`}
      subtitle={
        <span>
          ID: <code className="font-mono">{account.id}</code> · {account.email || account.auth_type}
        </span>
      }
      icon={<UserCog className="w-5 h-5 text-amber-500" />}
      maxWidth="2xl"
    >
      <form onSubmit={handleSubmit} className="space-y-5">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">显示名称</label>
              <input
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
                className={INPUT_CLASS}
              />
            </div>

            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">标签色标</label>
              <AccountColorPicker value={color} onChange={setColor} />
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 items-center">
            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                低余额预警阈值 <span className="text-slate-400">(留空继承全局)</span>
              </label>
              <input
                type="number"
                step="0.5"
                min="0"
                value={lowBalanceStr}
                onChange={(e) => setLowBalanceStr(e.target.value)}
                placeholder="留空继承全局阈值"
                className={`${INPUT_CLASS} font-mono`}
              />
            </div>

            <label className="flex items-center justify-between p-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 cursor-pointer mt-3 sm:mt-0">
              <div>
                <div className="text-xs font-semibold">启用该账号</div>
                <div className="text-[11px] text-slate-500">停用后停止后台轮询并释放 SSH 隧道</div>
              </div>
              <input
                type="checkbox"
                checked={enabled}
                onChange={(e) => setEnabled(e.target.checked)}
                className={CHECKBOX_CLASS}
              />
            </label>
          </div>

          {/* Per-account Dispatch Min Remaining & Idle Auto-Release */}
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 p-4 space-y-3 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 font-semibold text-slate-800 dark:text-slate-100">
                <Shield className="w-3.5 h-3.5 text-amber-500" />
                <span>任务派发下限与空闲自动释放</span>
                <SubscriptionTierBadge
                  tier={account.subscription_tier}
                  source={account.subscription_tier_source}
                  compact
                />
              </div>
              <span className="text-[11px] text-slate-500 dark:text-slate-400">
                当前账号参考回收上限：<span className="font-mono font-semibold text-slate-700 dark:text-slate-200">{formatMinutesCN(accountMaxRuntimeMinutes)}</span>
              </span>
            </div>
            <p className="text-[11px] text-slate-500 dark:text-slate-400 leading-relaxed">
              按机型设置停止派发剩余时长（最小精度 1 分钟，0 时 0 分表示不限制）；开启「空闲自动释放」后，仅该账号下完全空闲且低于阈值的设备会被自动释放。
            </p>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              {COLAB_DISPATCH_LIMIT_DEVICE_TYPES.map((dt) => {
                const totalMins = Math.max(0, Math.floor(dispatchMinMinutes[dt.id] || 0));
                const hoursPart = Math.floor(totalMins / 60);
                const minsPart = totalMins % 60;
                const hasLimit = totalMins > 0;
                const autoReleaseOn = hasLimit && Boolean(autoReleaseDevices[dt.id]);
                const exceedsAccountCap = hasLimit && totalMins >= accountMaxRuntimeMinutes;
                const isIneligible = account.ineligible_gpus?.some(
                  (g) => g.toUpperCase() === dt.id.toUpperCase()
                );

                return (
                  <div
                    key={dt.id}
                    className={`rounded-xl border p-2.5 space-y-2 transition-colors ${
                      exceedsAccountCap
                        ? 'border-rose-500/50 bg-rose-500/5 dark:bg-rose-500/10'
                        : autoReleaseOn
                        ? 'border-amber-500/40 bg-amber-500/5 dark:bg-amber-500/10'
                        : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/40'
                    }`}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <div className="flex items-center gap-1.5 min-w-0">
                        <span className="font-mono font-semibold text-[11px] text-slate-700 dark:text-slate-200">
                          {dt.label}
                        </span>
                        <span className="text-[10px] text-slate-400 truncate">{dt.hint}</span>
                        {isIneligible && (
                          <span className="px-1 py-0.5 rounded text-[9px] bg-slate-200/80 dark:bg-slate-800 text-slate-500 dark:text-slate-400 shrink-0">
                            套餐不支持
                          </span>
                        )}
                      </div>
                      {hasLimit && (
                        <button
                          type="button"
                          onClick={() => updateDeviceMinutes(dt.id, 0, 0)}
                          className="text-[10px] text-slate-400 hover:text-rose-500 cursor-pointer shrink-0"
                        >
                          清空
                        </button>
                      )}
                    </div>

                    <div className="flex items-center gap-1.5">
                      <span className="text-[11px] text-slate-500 dark:text-slate-400 shrink-0">停发</span>
                      <div className="relative flex-1 min-w-0">
                        <input
                          type="number"
                          min={0}
                          max={MAX_COLAB_RUNTIME_HOURS}
                          step={1}
                          value={hoursPart || ''}
                          placeholder="0"
                          onChange={(e) => {
                            const raw = e.target.value;
                            const nextH = raw === '' ? 0 : Math.floor(Number(raw) || 0);
                            updateDeviceMinutes(dt.id, nextH, minsPart);
                          }}
                          className={`${INPUT_SM_CLASS} font-mono pr-6`}
                        />
                        <span className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 text-[10px] text-slate-400">
                          时
                        </span>
                      </div>
                      <div className="relative flex-1 min-w-0">
                        <input
                          type="number"
                          min={0}
                          max={hoursPart >= MAX_COLAB_RUNTIME_HOURS ? 0 : 59}
                          step={1}
                          disabled={hoursPart >= MAX_COLAB_RUNTIME_HOURS}
                          value={minsPart || ''}
                          placeholder="0"
                          onChange={(e) => {
                            const raw = e.target.value;
                            const nextM = raw === '' ? 0 : Math.floor(Number(raw) || 0);
                            updateDeviceMinutes(dt.id, hoursPart, nextM);
                          }}
                          className={`${INPUT_SM_CLASS} font-mono pr-6 disabled:opacity-50`}
                        />
                        <span className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 text-[10px] text-slate-400">
                          分
                        </span>
                      </div>
                    </div>

                    {exceedsAccountCap && (
                      <div className="flex items-start gap-1 text-[10px] text-rose-500 dark:text-rose-400 leading-snug">
                        <AlertTriangle className="w-3 h-3 mt-0.5 shrink-0" />
                        <span>
                          已达该账号回收上限 ({formatMinutesShort(accountMaxRuntimeMinutes)})，新设备将立即停发
                          {autoReleaseOn ? '并被自动释放' : ''}
                        </span>
                      </div>
                    )}

                    <div className="pt-1.5 border-t border-slate-200/70 dark:border-slate-800/70 flex items-center justify-between gap-2">
                      <div className="min-w-0">
                        <div className="text-[11px] font-medium text-slate-700 dark:text-slate-200">
                          空闲自动释放
                        </div>
                        <div
                          className={`text-[10px] truncate ${
                            autoReleaseOn
                              ? 'text-amber-600 dark:text-amber-400'
                              : 'text-slate-400'
                          }`}
                        >
                          {!hasLimit
                            ? '设时长后可开'
                            : autoReleaseOn
                            ? `低于 ${formatMinutesShort(totalMins)} 释放`
                            : '仅停发不释放'}
                        </div>
                      </div>
                      <SwitchToggle
                        checked={autoReleaseOn}
                        disabled={!hasLimit}
                        onChange={(next) => {
                          setAutoReleaseDevices((prev) => {
                            const updated = { ...prev };
                            if (next && hasLimit) {
                              updated[dt.id] = true;
                            } else {
                              delete updated[dt.id];
                            }
                            return updated;
                          });
                        }}
                      />
                    </div>
                  </div>
                );
              })}
            </div>
          </div>

          {/* Per-account Proxy Override */}
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 p-4 text-xs">
            <ProxyConfigFields
              draft={proxyDraft}
              onDraftChange={setProxyDraft}
              noProxy={noProxy}
              onNoProxyChange={setNoProxy}
              advancedOpen={proxyAdvancedOpen}
              onAdvancedOpenChange={setProxyAdvancedOpen}
              validationError={proxyValidationErr}
              onClearFeedback={() => {
                setProxyValidationErr('');
                setProxyResult(null);
              }}
              testResult={proxyResult}
              title="独立代理覆盖"
              noneLabel="继承全局代理"
              noneDescription="未设置独立代理，该账号将沿用系统全局代理或环境变量。"
              onTest={handleTestProxy}
              testing={testingProxy}
              testLabel="测试连通性"
              testButtonVariant="pill"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">备注</label>
            <input
              type="text"
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
              placeholder="可选：记录套餐类型、到期日或用途"
              className={INPUT_SM_CLASS}
            />
          </div>

          <div className="flex items-center justify-end gap-2 pt-2 border-t border-slate-200 dark:border-slate-800">
            <button
              type="button"
              onClick={onClose}
              className="px-4 py-2 rounded-xl text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
            >
              {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
              保存配置
            </button>
          </div>
      </form>
    </Modal>
  );
};
