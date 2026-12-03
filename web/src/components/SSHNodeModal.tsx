import React, { useEffect, useState } from 'react';
import { CheckCircle2, KeyRound, Loader2, Server, ShieldAlert, Wifi, X } from 'lucide-react';
import { api } from '../api/client';
import type { SSHNodeConfig, SSHTestResult } from '../types';
import { AccountColorPicker } from './AccountBadge';
import { useToast } from './Toast';

export interface SSHNodeFormSavedPayload {
  node: SSHNodeConfig;
  node_key: string;
  auth_type: string;
  password?: string;
}

export interface SSHNodeFormProps {
  editing?: SSHNodeConfig | null;
  onSaved: (saved?: SSHNodeFormSavedPayload) => void;
  onCancel?: () => void;
  cancelLabel?: string;
  submitLabel?: string;
  showEnabledToggle?: boolean;
  scrollable?: boolean;
}

interface SSHNodeModalProps {
  open: boolean;
  editing?: SSHNodeConfig | null;
  onClose: () => void;
  onSaved: () => void;
}

const DEFAULT_FORM: Partial<SSHNodeConfig> = {
  name: '',
  color: 'sky',
  enabled: true,
  host: '',
  port: 22,
  user: 'ubuntu',
  auth_type: 'password',
  key_path: '',
  private_key_pem: '',
  passphrase: '',
  password: '',
  sudo_enabled: false,
  sudo_password: '',
  host_key_policy: 'tofu',
  jasna_root: '~/jasna-pipeline',
  work_dir: '~/jasna-work',
  download_dir: '~/jasna-work/inputs',
  output_dir: '~/jasna-work/outputs',
  http_proxy: '',
  https_proxy: '',
  no_proxy: '',
  max_concurrent: 0,
  gpu_index: '',
  notes: '',
};

export const SSHNodeForm: React.FC<SSHNodeFormProps> = ({
  editing,
  onSaved,
  onCancel,
  cancelLabel = '取消',
  submitLabel = '保存服务器',
  showEnabledToggle = true,
  scrollable = true,
}) => {
  const { pushToast } = useToast();
  const [form, setForm] = useState<Partial<SSHNodeConfig>>(DEFAULT_FORM);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [installingKey, setInstallingKey] = useState(false);
  const [testResult, setTestResult] = useState<SSHTestResult | null>(null);
  const [clearPassword, setClearPassword] = useState(false);
  const [clearSudoPassword, setClearSudoPassword] = useState(false);
  const [clearPrivateKey, setClearPrivateKey] = useState(false);

  useEffect(() => {
    setTestResult(null);
    setClearPassword(false);
    setClearSudoPassword(false);
    setClearPrivateKey(false);
    if (editing) {
      setForm({
        ...DEFAULT_FORM,
        ...editing,
        password: '',
        sudo_password: '',
        private_key_pem: '',
        passphrase: '',
      });
    } else {
      setForm({ ...DEFAULT_FORM });
    }
  }, [editing]);

  const handleTest = async () => {
    if (!form.host?.trim()) {
      pushToast({ type: 'error', title: '请先填写服务器 Host 地址' });
      return;
    }
    setTesting(true);
    setTestResult(null);
    try {
      const res = await api.testSSHNode({
        ...form,
        id: editing?.id,
        port: Number(form.port) || 22,
      });
      setTestResult(res);
      if (res.ok) {
        pushToast({ type: 'success', title: `连接成功 (${res.latency_ms ?? 0}ms)` });
      } else {
        pushToast({ type: 'error', title: res.error || res.message || 'SSH 连接测试失败' });
      }
    } catch (e) {
      const msg = e instanceof Error ? e.message : '测试失败';
      setTestResult({ ok: false, error: msg });
      pushToast({ type: 'error', title: msg });
    } finally {
      setTesting(false);
    }
  };

  const handleInstallKey = async () => {
    if (!editing?.id) return;
    setInstallingKey(true);
    try {
      const res = await api.installSSHNodeKey(editing.id, {
        password: form.password?.trim() || undefined,
        private_key_pem: form.private_key_pem?.trim() || undefined,
        key_path: form.key_path?.trim() || undefined,
        passphrase: form.passphrase?.trim() || undefined,
        switch_to_managed_key: true,
      });
      pushToast({ type: 'success', title: `已写入托管 Ed25519 公钥并切换为托管密钥认证 (${res.node_key})` });
      setForm((prev) => ({ ...prev, auth_type: 'managed_key' }));
      onSaved();
    } catch (e) {
      pushToast({ type: 'error', title: e instanceof Error ? e.message : '推送公钥失败' });
    } finally {
      setInstallingKey(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form.host?.trim()) {
      pushToast({ type: 'error', title: '请填写服务器 IP 或域名' });
      return;
    }
    setSaving(true);
    try {
      const payload = {
        ...form,
        enabled: showEnabledToggle ? (form.enabled ?? true) : true,
        port: Number(form.port) || 22,
        max_concurrent: Number(form.max_concurrent) || 0,
      };
      if (editing?.id) {
        await api.updateSSHNode(editing.id, {
          ...payload,
          clear_password: clearPassword,
          clear_sudo_password: clearSudoPassword,
          clear_private_key: clearPrivateKey,
        });
        pushToast({ type: 'success', title: `已更新私有服务器: ${form.name || form.host}` });
        onSaved();
      } else {
        const res = await api.createSSHNode(payload);
        pushToast({ type: 'success', title: `已添加私有服务器: ${res.node.name || form.host}` });
        onSaved({
          node: res.node,
          node_key: res.node_key,
          auth_type: payload.auth_type || res.node.auth_type || 'password',
          password: form.password,
        });
      }
    } catch (e) {
      pushToast({ type: 'error', title: e instanceof Error ? e.message : '保存失败' });
    } finally {
      setSaving(false);
    }
  };

  return (
    <form
      onSubmit={handleSubmit}
      className={scrollable ? 'p-5 space-y-4 max-h-[80vh] overflow-y-auto text-sm' : 'space-y-4 text-sm'}
    >
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">节点显示名称</label>
              <input
                type="text"
                value={form.name || ''}
                onChange={(e) => setForm((p) => ({ ...p, name: e.target.value }))}
                placeholder="例如：实验室 Ubuntu 4090"
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">标签颜色</label>
              <AccountColorPicker
                value={form.color || 'sky'}
                onChange={(c) => setForm((p) => ({ ...p, color: c }))}
              />
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-4 gap-3">
            <div className="sm:col-span-2">
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">服务器地址 (Host) *</label>
              <input
                type="text"
                required
                value={form.host || ''}
                onChange={(e) => setForm((p) => ({ ...p, host: e.target.value }))}
                placeholder="192.168.1.100 或 gpu.example.com"
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm font-mono"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">SSH 端口</label>
              <input
                type="number"
                min={1}
                max={65535}
                value={form.port ?? 22}
                onChange={(e) => setForm((p) => ({ ...p, port: Number(e.target.value) || 22 }))}
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm font-mono"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">用户名 (User)</label>
              <input
                type="text"
                value={form.user || ''}
                onChange={(e) => setForm((p) => ({ ...p, user: e.target.value }))}
                placeholder="ubuntu / root"
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm font-mono"
              />
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">SSH 认证方式</label>
              <select
                value={form.auth_type || 'password'}
                onChange={(e) => setForm((p) => ({ ...p, auth_type: e.target.value }))}
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm"
              >
                <option value="password">密码认证 (Password)</option>
                <option value="managed_key">托管 Ed25519 密钥</option>
                <option value="key_file">指定私钥文件路径 (Key File)</option>
                <option value="private_key">粘贴私钥 PEM (Inline PEM)</option>
              </select>
            </div>
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">主机指纹策略</label>
              <select
                value={form.host_key_policy || 'tofu'}
                onChange={(e) => setForm((p) => ({ ...p, host_key_policy: e.target.value }))}
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm"
              >
                <option value="tofu">首次连接自动固定指纹 (TOFU · 推荐)</option>
                <option value="insecure">不校验主机密钥 (仅内网测试)</option>
              </select>
            </div>
          </div>

          {form.auth_type === 'password' && (
            <div>
              <div className="flex items-center justify-between mb-1">
                <label className="text-xs font-medium text-slate-500 dark:text-slate-400">
                  SSH 密码 {editing?.has_password && !clearPassword ? '（已保存，留空保持不变）' : ''}
                </label>
                {editing?.has_password && (
                  <label className="flex items-center gap-1 text-xs text-rose-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={clearPassword}
                      onChange={(e) => setClearPassword(e.target.checked)}
                    />
                    清除已保存密码
                  </label>
                )}
              </div>
              <input
                type="password"
                value={form.password || ''}
                onChange={(e) => setForm((p) => ({ ...p, password: e.target.value }))}
                placeholder={editing?.has_password ? '留空沿用已保存密码' : '输入 SSH 登录密码'}
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm"
              />
            </div>
          )}

          {form.auth_type === 'key_file' && (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">本地私钥路径</label>
                <input
                  type="text"
                  value={form.key_path || ''}
                  onChange={(e) => setForm((p) => ({ ...p, key_path: e.target.value }))}
                  placeholder="~/.ssh/id_ed25519"
                  className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm font-mono"
                />
              </div>
              <div>
                <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">私钥口令 (Passphrase，可选)</label>
                <input
                  type="password"
                  value={form.passphrase || ''}
                  onChange={(e) => setForm((p) => ({ ...p, passphrase: e.target.value }))}
                  placeholder={editing?.has_passphrase ? '已保存，留空不变' : '无密码可留空'}
                  className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm"
                />
              </div>
            </div>
          )}

          {form.auth_type === 'private_key' && (
            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <label className="text-xs font-medium text-slate-500 dark:text-slate-400">
                  私钥 PEM 内容 {editing?.has_private_key && !clearPrivateKey ? '（已加密保存，留空不变）' : ''}
                </label>
                {editing?.has_private_key && (
                  <label className="flex items-center gap-1 text-xs text-rose-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={clearPrivateKey}
                      onChange={(e) => setClearPrivateKey(e.target.checked)}
                    />
                    清除已保存私钥
                  </label>
                )}
              </div>
              <textarea
                rows={4}
                value={form.private_key_pem || ''}
                onChange={(e) => setForm((p) => ({ ...p, private_key_pem: e.target.value }))}
                placeholder="-----BEGIN OPENSSH PRIVATE KEY----- ..."
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
              />
              <input
                type="password"
                value={form.passphrase || ''}
                onChange={(e) => setForm((p) => ({ ...p, passphrase: e.target.value }))}
                placeholder={editing?.has_passphrase ? '私钥口令已保存，留空不变' : '私钥口令 (Passphrase，可选)'}
                className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-sm"
              />
            </div>
          )}

          {(form.user || '').trim().toLowerCase() !== 'root' && (
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5 space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <label className="inline-flex items-center gap-2 text-xs font-semibold text-slate-800 dark:text-slate-100 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={Boolean(form.sudo_enabled)}
                    onChange={(e) => setForm((p) => ({ ...p, sudo_enabled: e.target.checked }))}
                    className="accent-amber-500"
                  />
                  <span>使用 sudo -i 提权到 root 权限</span>
                </label>
                {form.sudo_enabled && (
                  <span className="text-[10px] px-2 py-0.5 rounded-full bg-amber-500/15 text-amber-500 font-medium">
                    非 root 用户提权
                  </span>
                )}
              </div>
              <div className="text-[11px] text-slate-500 dark:text-slate-400">
                开启后，命令执行、文件读写、Jasna 部署与交互终端将自动通过 <code className="font-mono">sudo -i</code> 切换为 root 权限。
              </div>

              {form.sudo_enabled && (
                <div>
                  <div className="flex items-center justify-between mb-1">
                    <label className="text-xs font-medium text-slate-500 dark:text-slate-400">
                      sudo 提权密码（可选）
                      {editing?.has_sudo_password && !clearSudoPassword ? '（已保存，留空保持不变）' : ''}
                    </label>
                    {editing?.has_sudo_password && (
                      <label className="flex items-center gap-1 text-xs text-rose-400 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={clearSudoPassword}
                          onChange={(e) => setClearSudoPassword(e.target.checked)}
                        />
                        清除已保存 sudo 密码
                      </label>
                    )}
                  </div>
                  <input
                    type="password"
                    value={form.sudo_password || ''}
                    onChange={(e) => {
                      setClearSudoPassword(false);
                      setForm((p) => ({ ...p, sudo_password: e.target.value }));
                    }}
                    placeholder={
                      editing?.has_sudo_password && !clearSudoPassword
                        ? '留空沿用已保存 sudo 密码'
                        : '留空则优先使用免密 NOPASSWD 或回退到上方 SSH 登录密码'
                    }
                    className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 text-xs"
                  />
                </div>
              )}
            </div>
          )}

          <div className="pt-2 border-t border-slate-200 dark:border-slate-800 space-y-3">
            <div className="text-xs font-semibold text-slate-600 dark:text-slate-300">目录与运行配置（支持 ~/ 相对用户主目录）</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs text-slate-500 mb-1">Jasna 工作根目录 (work_dir)</label>
                <input
                  type="text"
                  value={form.work_dir || ''}
                  onChange={(e) => setForm((p) => ({ ...p, work_dir: e.target.value }))}
                  placeholder="~/jasna-work"
                  className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 mb-1">Jasna 安装目录 (jasna_root)</label>
                <input
                  type="text"
                  value={form.jasna_root || ''}
                  onChange={(e) => setForm((p) => ({ ...p, jasna_root: e.target.value }))}
                  placeholder="~/jasna-pipeline"
                  className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 mb-1">下载输入目录 (download_dir)</label>
                <input
                  type="text"
                  value={form.download_dir || ''}
                  onChange={(e) => setForm((p) => ({ ...p, download_dir: e.target.value }))}
                  placeholder="~/jasna-work/inputs"
                  className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 mb-1">成品输出目录 (output_dir，由节点控制)</label>
                <input
                  type="text"
                  value={form.output_dir || ''}
                  onChange={(e) => setForm((p) => ({ ...p, output_dir: e.target.value }))}
                  placeholder="~/jasna-work/outputs"
                  className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 mb-1">节点出口代理 (http_proxy / https_proxy，可选)</label>
                <input
                  type="text"
                  value={form.https_proxy || form.http_proxy || ''}
                  onChange={(e) =>
                    setForm((p) => ({
                      ...p,
                      http_proxy: e.target.value,
                      https_proxy: e.target.value,
                    }))
                  }
                  placeholder="http://127.0.0.1:7890"
                  className="w-full px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
                />
              </div>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
              {showEnabledToggle ? (
                <label className="flex items-center gap-2 text-xs cursor-pointer">
                  <input
                    type="checkbox"
                    checked={form.enabled ?? true}
                    onChange={(e) => setForm((p) => ({ ...p, enabled: e.target.checked }))}
                  />
                  启用该算力节点
                </label>
              ) : (
                <span className="text-[11px] text-slate-500">保存后将立即启用并接入算力节点</span>
              )}
              <div className="flex flex-wrap items-center gap-3">
                <div className="flex items-center gap-1.5">
                  <span className="text-xs text-slate-500">默认 GPU 索引</span>
                  <input
                    type="text"
                    value={form.gpu_index || ''}
                    onChange={(e) => setForm((p) => ({ ...p, gpu_index: e.target.value }))}
                    placeholder="自动 (如 0/1)"
                    className="w-24 px-2 py-1 rounded-lg border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
                  />
                </div>
                <div className="flex items-center gap-2">
                  <span className="text-xs text-slate-500">并发槽位覆盖 (0=沿用全局)</span>
                  <input
                    type="number"
                    min={0}
                    max={3}
                    value={form.max_concurrent ?? 0}
                    onChange={(e) => setForm((p) => ({ ...p, max_concurrent: Number(e.target.value) || 0 }))}
                    className="w-16 px-2 py-1 rounded-lg border border-slate-200 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs font-mono"
                  />
                </div>
              </div>
            </div>
          </div>

          {testResult && (
            <div
              className={`rounded-xl border p-3 text-xs space-y-1 ${
                testResult.ok
                  ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                  : 'border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-300'
              }`}
            >
              <div className="flex items-center gap-1.5 font-semibold">
                {testResult.ok ? <CheckCircle2 className="w-4 h-4" /> : <ShieldAlert className="w-4 h-4" />}
                {testResult.ok
                  ? `连接测试通过 (${testResult.latency_ms ?? 0}ms)`
                  : `连接测试失败: ${testResult.error || testResult.message}`}
              </div>
              {testResult.ok && (
                <div className="space-y-0.5 text-[11px] opacity-90">
                  <div>
                    系统: {testResult.os_info || '-'} ({testResult.arch || '-'}) · HOME: {testResult.home_dir || '-'}
                    {testResult.sudo_active ? ' · 已通过 sudo -i 提权至 root' : ''}
                  </div>
                  <div>
                    GPU:{' '}
                    {testResult.gpu_names && testResult.gpu_names.length > 0
                      ? testResult.gpu_names.length > 1
                        ? testResult.gpu_names.map((name, idx) => `#${idx}: ${name}`).join(' / ')
                        : testResult.gpu_names[0]
                      : '未检测到 nvidia-smi'}
                    {testResult.driver_ver ? ` · 驱动 ${testResult.driver_ver}` : ''}
                  </div>
                </div>
              )}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 pt-3 border-t border-slate-200 dark:border-slate-800">
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={handleTest}
                disabled={testing}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer disabled:opacity-50"
              >
                {testing ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Wifi className="w-3.5 h-3.5 text-sky-500" />}
                测试连接 & 探测 GPU
              </button>
              {editing?.id && (
                <button
                  type="button"
                  onClick={handleInstallKey}
                  disabled={installingKey}
                  title="将本机托管 Ed25519 公钥写入远端 ~/.ssh/authorized_keys"
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-amber-500/40 bg-amber-500/10 hover:bg-amber-500/20 text-amber-600 dark:text-amber-300 text-xs font-medium cursor-pointer disabled:opacity-50"
                >
                  {installingKey ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <KeyRound className="w-3.5 h-3.5" />}
                  一键推送托管公钥
                </button>
              )}
            </div>

            <div className="flex items-center gap-2">
              {onCancel && (
                <button
                  type="button"
                  onClick={onCancel}
                  className="px-4 py-2 rounded-xl border border-slate-200 dark:border-slate-700 text-xs font-medium hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                >
                  {cancelLabel}
                </button>
              )}
              <button
                type="submit"
                disabled={saving}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
              >
                {saving && <Loader2 className="w-3.5 h-3.5 animate-spin" />}
                {submitLabel}
              </button>
            </div>
          </div>
        </form>
  );
};

export const SSHNodeModal: React.FC<SSHNodeModalProps> = ({ open, editing, onClose, onSaved }) => {
  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-4 bg-black/70 overflow-y-auto">
      <div className="w-full max-w-2xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden my-auto">
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-200 dark:border-slate-800">
          <div className="flex items-center gap-2.5">
            <Server className="w-5 h-5 text-sky-500" />
            <div>
              <h3 className="text-base font-semibold">
                {editing ? `编辑私有 SSH 服务器 (${editing.id})` : '添加私有 Linux GPU 服务器'}
              </h3>
              <p className="text-xs text-slate-500 dark:text-slate-400">
                支持 Ubuntu / Debian 等标准 Linux NVIDIA GPU 主机，免 Colab 直接部署与运行 Jasna
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <SSHNodeForm
          editing={editing}
          onSaved={() => {
            onSaved();
            onClose();
          }}
          onCancel={onClose}
          cancelLabel="取消"
          submitLabel="保存服务器"
          showEnabledToggle
          scrollable
        />
      </div>
    </div>
  );
};
