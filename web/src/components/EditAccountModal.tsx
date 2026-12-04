import React, { useEffect, useState } from 'react';
import { HardDrive, Loader2, Save, X } from 'lucide-react';
import { api } from '../api/client';
import type { AccountColor, AccountJasnaOverride, AccountSummary } from '../types';
import {
  buildProxyConfig,
  createEmptyProxyDraft,
  parseProxyConfig,
  type ProxyDraft,
} from '../utils/proxy';
import { AccountColorPicker } from './AccountBadge';
import { ProxyConfigFields } from './ProxyConfigFields';
import { useToast } from './Toast';

interface EditAccountModalProps {
  account: AccountSummary | null;
  onClose: () => void;
  onSaved: (acc: AccountSummary) => void;
}

export const EditAccountModal: React.FC<EditAccountModalProps> = ({ account, onClose, onSaved }) => {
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

  const [overrideDrive, setOverrideDrive] = useState(false);
  const [uploadMode, setUploadMode] = useState<'rclone' | 'drive_mount' | ''>('');
  const [driveDest, setDriveDest] = useState('');
  const [driveMountDir, setDriveMountDir] = useState('');
  const [overrideSuffix, setOverrideSuffix] = useState(false);
  const [uploadSuffix, setUploadSuffix] = useState('');
  const [rcloneConfig, setRcloneConfig] = useState('');
  const [clearRclone, setClearRclone] = useState(false);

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

    const ov = account.jasna_override;
    const hasOv = Boolean(ov || account.rclone_config_set);
    setOverrideDrive(hasOv);
    setUploadMode((ov?.upload_mode as 'rclone' | 'drive_mount' | '') || '');
    setDriveDest(ov?.drive_dest || '');
    setDriveMountDir(ov?.drive_mount_dir || '');
    setOverrideSuffix(ov?.upload_suffix !== undefined && ov?.upload_suffix !== null);
    setUploadSuffix(ov?.upload_suffix ?? '');
    setRcloneConfig('');
    setClearRclone(false);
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

      let jasnaOv: AccountJasnaOverride | undefined;
      if (overrideDrive) {
        jasnaOv = {
          upload_mode: uploadMode || undefined,
          drive_dest: driveDest.trim() || undefined,
          drive_mount_dir: driveMountDir.trim() || undefined,
          rclone_config: rcloneConfig.trim() || undefined,
          upload_suffix: overrideSuffix ? uploadSuffix.trim() : null,
        };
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
        jasna_override: jasnaOv,
        clear_jasna_override: !overrideDrive,
        clear_rclone_config: clearRclone,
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
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-2 sm:p-4">
      <div className="w-full max-w-2xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-200 dark:border-slate-800">
          <div>
            <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">编辑账号配置：{account.name}</h2>
            <p className="text-xs text-slate-500 dark:text-slate-400">
              ID: <code className="font-mono">{account.id}</code> · {account.email || account.auth_type}
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <X className="w-5 h-5" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="p-5 space-y-5 max-h-[85vh] overflow-y-auto">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">显示名称</label>
              <input
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                required
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-sm"
              />
            </div>

            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">色标</label>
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
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-sm font-mono"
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
                className="h-4 w-4 accent-amber-500 rounded cursor-pointer"
              />
            </label>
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

          {/* Per-account Jasna Drive Override */}
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 p-4 space-y-3">
            <label className="flex items-center justify-between cursor-pointer">
              <div className="flex items-center gap-2 text-xs font-semibold">
                <HardDrive className="w-4 h-4 text-emerald-400" />
                独立 Jasna Google Drive 上传覆盖
              </div>
              <input
                type="checkbox"
                checked={overrideDrive}
                onChange={(e) => setOverrideDrive(e.target.checked)}
                className="h-4 w-4 accent-amber-500 rounded cursor-pointer"
              />
            </label>

            {overrideDrive && (
              <div className="space-y-3 pt-1">
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">上传模式</label>
                    <select
                      value={uploadMode}
                      onChange={(e) => setUploadMode(e.target.value as 'rclone' | 'drive_mount' | '')}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs"
                    >
                      <option value="">继承全局模式</option>
                      <option value="rclone">rclone 独立上传</option>
                      <option value="drive_mount">Drive 挂载盘拷贝</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">Drive 目标 (rclone)</label>
                    <input
                      type="text"
                      value={driveDest}
                      onChange={(e) => setDriveDest(e.target.value)}
                      placeholder="留空继承全局，例如 gdrive2:Jasna/output"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                    />
                  </div>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  <div>
                    <label className="block text-[11px] text-slate-500 mb-1">Drive 挂载目录</label>
                    <input
                      type="text"
                      value={driveMountDir}
                      onChange={(e) => setDriveMountDir(e.target.value)}
                      placeholder="留空继承全局"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
                    />
                  </div>
                  <div>
                    <div className="flex items-center justify-between mb-1">
                      <label className="text-[11px] text-slate-500">独立上传后缀重命名</label>
                      <label className="flex items-center gap-1 text-[11px] text-slate-400 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={overrideSuffix}
                          onChange={(e) => setOverrideSuffix(e.target.checked)}
                          className="accent-amber-500"
                        />
                        覆盖后缀
                      </label>
                    </div>
                    <input
                      type="text"
                      value={uploadSuffix}
                      disabled={!overrideSuffix}
                      onChange={(e) => setUploadSuffix(e.target.value)}
                      placeholder={overrideSuffix ? '.bin（留空表示保留原后缀）' : '继承全局后缀设置'}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono disabled:opacity-50"
                    />
                  </div>
                </div>

                <div>
                  <div className="flex items-center justify-between mb-1">
                    <label className="text-[11px] text-slate-500">
                      独立 rclone.conf {account.rclone_config_set && <span className="text-emerald-400">（已配置，留空保持不变）</span>}
                    </label>
                    {account.rclone_config_set && (
                      <label className="flex items-center gap-1 text-[11px] text-rose-400 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={clearRclone}
                          onChange={(e) => setClearRclone(e.target.checked)}
                          className="accent-rose-500"
                        />
                        清空独立 rclone.conf
                      </label>
                    )}
                  </div>
                  <textarea
                    rows={3}
                    value={rcloneConfig}
                    onChange={(e) => setRcloneConfig(e.target.value)}
                    placeholder="留空继承全局或保持现有独立配置..."
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 p-2.5 text-xs font-mono"
                  />
                </div>
              </div>
            )}
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">备注</label>
            <input
              type="text"
              value={notes}
              onChange={(e) => setNotes(e.target.value)}
              placeholder="可选：记录套餐类型、到期日或用途"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs"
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
      </div>
    </div>
  );
};
