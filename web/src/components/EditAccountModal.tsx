import React, { useEffect, useState } from 'react';
import { Loader2, Save, SlidersHorizontal, UserCog } from 'lucide-react';
import { api } from '../api/client';
import type { AccountColor, AccountSummary } from '../types';
import {
  buildProxyConfig,
  createEmptyProxyDraft,
  parseProxyConfig,
  type ProxyDraft,
} from '../utils/proxy';
import type { ColabRuntimeLimits } from '../utils/runtime';
import { AccountBadge, AccountColorPicker } from './AccountBadge';
import { ProxyConfigFields } from './ProxyConfigFields';
import { useToast } from './Toast';
import { INPUT_CLASS, SwitchToggle } from './ui/FormControls';
import { Modal } from './ui/Modal';

interface EditAccountModalProps {
  account: AccountSummary | null;
  colabRuntimeLimits?: ColabRuntimeLimits;
  onClose: () => void;
  onSaved: (acc: AccountSummary) => void;
}

export const EditAccountModal: React.FC<EditAccountModalProps> = ({
  account,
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
  }, [account]);

  if (!account) return null;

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
      busy={saving}
      footer={
        <div className="flex items-center justify-end gap-2">
          <button
            type="button"
            onClick={onClose}
            disabled={saving}
            className="px-4 py-2 rounded-xl text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
          >
            取消
          </button>
          <button
            type="submit"
            form="edit-account-form"
            disabled={saving}
            className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
          >
            {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
            保存配置
          </button>
        </div>
      }
    >
      <form id="edit-account-form" onSubmit={handleSubmit} className="space-y-4">
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/40 dark:bg-slate-950/35 p-4 space-y-3.5">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-slate-800 dark:text-slate-100 flex items-center gap-1.5">
              <SlidersHorizontal className="w-3.5 h-3.5 text-amber-500" />
              基础信息
            </span>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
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
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                低余额预警阈值 <span className="text-slate-400 font-normal">（留空继承全局）</span>
              </label>
              <div className="relative">
                <input
                  type="number"
                  step="0.5"
                  min="0"
                  value={lowBalanceStr}
                  onChange={(e) => setLowBalanceStr(e.target.value)}
                  placeholder="留空继承全局阈值"
                  className={`${INPUT_CLASS} font-mono pr-10`}
                />
                <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-[11px] font-mono text-slate-400">
                  CU
                </span>
              </div>
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1.5">标签色标</label>
            <div className="flex flex-wrap items-center justify-between gap-3 px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-950">
              <AccountColorPicker value={color} onChange={setColor} className="!pt-0" />
              <div className="flex items-center gap-1.5 shrink-0">
                <span className="text-[11px] text-slate-400">预览</span>
                <AccountBadge name={name.trim() || account.name} color={color} />
              </div>
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">备注</label>
            <input
              type="text"
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
              placeholder="可选：记录套餐类型、到期日或用途"
              className={INPUT_CLASS}
            />
          </div>

          <div className="pt-3 border-t border-slate-200/80 dark:border-slate-800/80 flex items-center justify-between gap-4">
            <div className="min-w-0 cursor-pointer" onClick={() => setEnabled((v) => !v)}>
              <div className="flex items-center gap-2">
                <span className="text-xs font-semibold text-slate-800 dark:text-slate-100">启用该账号</span>
                <span
                  className={`inline-flex items-center px-1.5 py-0.5 rounded-full text-[10px] font-medium ${
                    enabled
                      ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-300'
                      : 'bg-slate-500/15 text-slate-500 dark:text-slate-400'
                  }`}
                >
                  {enabled ? '已启用' : '已停用'}
                </span>
              </div>
              <div className="text-[11px] text-slate-500 dark:text-slate-400 mt-0.5">
                停用后停止轮询并释放 SSH 隧道
              </div>
            </div>
            <SwitchToggle id="edit-account-enabled" checked={enabled} onChange={setEnabled} color="emerald" />
          </div>
        </div>

        {/* Per-account Proxy Override */}
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/40 dark:bg-slate-950/35 p-4 text-xs">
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
      </form>
    </Modal>
  );
};
