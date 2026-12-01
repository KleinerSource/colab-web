import React, { useEffect, useState } from 'react';
import { Globe, HardDrive, Loader2, Save, Wifi, X } from 'lucide-react';
import { api } from '../api/client';
import type { AccountColor, AccountJasnaOverride, AccountSummary } from '../types';
import { ACCOUNT_COLOR_OPTIONS } from './AccountBadge';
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
  const [httpProxy, setHttpProxy] = useState('');
  const [httpsProxy, setHttpsProxy] = useState('');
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
    setHttpProxy(account.http_proxy || '');
    setHttpsProxy(account.https_proxy || '');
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
    setTestingProxy(true);
    try {
      const res = await api.testAccountProxy(account.id, {
        http_proxy: httpProxy.trim(),
        https_proxy: httpsProxy.trim(),
      });
      if (res.ok) {
        pushToast({
          type: 'success',
          title: `代理连通正常 (HTTP ${res.status}, ${res.latency_ms}ms)`,
          detail: res.proxy ? `使用代理: ${res.proxy}` : '直连 / 继承环境变量',
        });
      } else {
        pushToast({
          type: 'error',
          title: '代理连接失败',
          detail: res.error || '无法访问 colab.research.google.com',
        });
      }
    } catch (err) {
      pushToast({
        type: 'error',
        title: '测试代理出错',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setTestingProxy(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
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
        http_proxy: httpProxy.trim(),
        https_proxy: httpsProxy.trim(),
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
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/65 backdrop-blur-sm p-2 sm:p-4">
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
              <div className="flex flex-wrap items-center gap-2 pt-1.5">
                {ACCOUNT_COLOR_OPTIONS.map((c) => (
                  <button
                    key={c.id}
                    type="button"
                    title={c.label}
                    onClick={() => setColor(c.id)}
                    className={`w-6 h-6 rounded-full ${c.dotClass} cursor-pointer transition-transform ${
                      color === c.id ? 'ring-2 ring-offset-2 ring-amber-500 dark:ring-offset-slate-900 scale-110' : 'opacity-70 hover:opacity-100'
                    }`}
                  />
                ))}
              </div>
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
          <div className="rounded-xl border border-slate-200 dark:border-slate-800 p-4 space-y-3">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2 text-xs font-semibold">
                <Globe className="w-4 h-4 text-sky-400" />
                独立代理覆盖（留空则继承全局代理）
              </div>
              <button
                type="button"
                onClick={handleTestProxy}
                disabled={testingProxy}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-sky-500/40 bg-sky-500/10 text-sky-400 text-[11px] font-medium hover:bg-sky-500/20 cursor-pointer"
              >
                {testingProxy ? <Loader2 className="w-3 h-3 animate-spin" /> : <Wifi className="w-3 h-3" />}
                测试连通性
              </button>
            </div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <input
                type="text"
                value={httpsProxy}
                onChange={(e) => setHttpsProxy(e.target.value)}
                placeholder="HTTPS_PROXY (如 socks5://127.0.0.1:7890)"
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
              />
              <input
                type="text"
                value={httpProxy}
                onChange={(e) => setHttpProxy(e.target.value)}
                placeholder="HTTP_PROXY (如 http://127.0.0.1:7890)"
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
              />
            </div>
            <input
              type="text"
              value={noProxy}
              onChange={(e) => setNoProxy(e.target.value)}
              placeholder="NO_PROXY (可选，例如 localhost,127.0.0.1)"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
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
