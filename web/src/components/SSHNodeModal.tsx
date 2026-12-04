import React, { useEffect, useState } from 'react';
import { CheckCircle2, KeyRound, Loader2, Server, ShieldAlert, Wifi } from 'lucide-react';
import { api } from '../api/client';
import type { SSHNodeConfig, SSHTestResult } from '../types';
import { buildProxyConfig, parseProxyConfig, type ProxyDraft } from '../utils/proxy';
import { AccountColorPicker } from './AccountBadge';
import { ProxyConfigFields } from './ProxyConfigFields';
import { useToast } from './Toast';
import { CHECKBOX_CLASS, INPUT_CLASS, INPUT_SM_CLASS, SELECT_CLASS, SELECT_SM_CLASS } from './ui/FormControls';
import { Modal } from './ui/Modal';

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
  const [proxyDraft, setProxyDraft] = useState<ProxyDraft>(() => parseProxyConfig('', '').draft);
  const [proxyAdvancedOpen, setProxyAdvancedOpen] = useState(false);
  const [proxyValidationErr, setProxyValidationErr] = useState('');
  const [proxyTesting, setProxyTesting] = useState(false);
  const [proxyTestResult, setProxyTestResult] = useState<{ ok: boolean; msg: string } | null>(null);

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
      const parsed = parseProxyConfig(editing.http_proxy || '', editing.https_proxy || '');
      setProxyDraft(parsed.draft);
      setProxyAdvancedOpen(parsed.shouldOpenAdvanced || Boolean(editing.no_proxy?.trim()));
    } else {
      setForm({ ...DEFAULT_FORM });
      const parsed = parseProxyConfig('', '');
      setProxyDraft(parsed.draft);
      setProxyAdvancedOpen(false);
    }
    setProxyValidationErr('');
    setProxyTestResult(null);
  }, [editing]);

  const handleTestProxy = async () => {
    const built = buildProxyConfig(proxyDraft);
    if (built.error) {
      setProxyValidationErr(built.error);
      return;
    }
    setProxyValidationErr('');
    setProxyTesting(true);
    setProxyTestResult(null);
    try {
      const res = await api.testProxy({
        http_proxy: built.http_proxy,
        https_proxy: built.https_proxy,
      });
      setProxyTestResult({
        ok: res.ok,
        msg: res.ok
          ? `连接成功 (${res.latency_ms}ms) ${res.proxy ? `· via ${res.proxy}` : '· 直连'}`
          : res.error || `HTTP ${res.status}`,
      });
    } catch (e) {
      setProxyTestResult({ ok: false, msg: e instanceof Error ? e.message : String(e) });
    } finally {
      setProxyTesting(false);
    }
  };

  const handleTest = async () => {
    if (!form.host?.trim()) {
      pushToast({ type: 'error', title: '请先填写服务器 Host 地址' });
      return;
    }
    const builtProxy = buildProxyConfig(proxyDraft);
    if (builtProxy.error) {
      setProxyValidationErr(builtProxy.error);
      pushToast({ type: 'error', title: '节点代理格式有误', detail: builtProxy.error });
      return;
    }
    setTesting(true);
    setTestResult(null);
    try {
      const res = await api.testSSHNode({
        ...form,
        http_proxy: builtProxy.http_proxy,
        https_proxy: builtProxy.https_proxy,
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
    const builtProxy = buildProxyConfig(proxyDraft);
    if (builtProxy.error) {
      setProxyValidationErr(builtProxy.error);
      pushToast({ type: 'error', title: '节点代理格式有误', detail: builtProxy.error });
      return;
    }
    setSaving(true);
    try {
      const payload = {
        ...form,
        enabled: showEnabledToggle ? (form.enabled ?? true) : true,
        port: Number(form.port) || 22,
        max_concurrent: Math.max(0, Math.min(3, Number(form.max_concurrent) || 0)),
        http_proxy: builtProxy.http_proxy,
        https_proxy: builtProxy.https_proxy,
        no_proxy: (form.no_proxy || '').trim(),
        notes: (form.notes || '').trim(),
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
      className={scrollable ? 'space-y-4 max-h-[75vh] overflow-y-auto text-sm' : 'space-y-4 text-sm'}
    >
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">显示名称</label>
              <input
                type="text"
                value={form.name || ''}
                onChange={(e) => setForm((p) => ({ ...p, name: e.target.value }))}
                placeholder="例如：实验室 Ubuntu 4090"
                className={INPUT_CLASS}
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">标签色标</label>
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
                className={`${INPUT_CLASS} font-mono`}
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
                className={`${INPUT_CLASS} font-mono`}
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">用户名 (User)</label>
              <input
                type="text"
                value={form.user || ''}
                onChange={(e) => setForm((p) => ({ ...p, user: e.target.value }))}
                placeholder="ubuntu（默认，或 root）"
                className={`${INPUT_CLASS} font-mono`}
              />
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">SSH 认证方式</label>
              <select
                value={form.auth_type || 'password'}
                onChange={(e) => setForm((p) => ({ ...p, auth_type: e.target.value }))}
                className={SELECT_CLASS}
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
                className={SELECT_CLASS}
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
                  <label className="flex items-center gap-1.5 text-xs text-rose-600 dark:text-rose-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={clearPassword}
                      onChange={(e) => setClearPassword(e.target.checked)}
                      className={CHECKBOX_CLASS}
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
                className={INPUT_CLASS}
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
                  className={`${INPUT_CLASS} font-mono`}
                />
              </div>
              <div>
                <label className="block text-xs font-medium text-slate-500 dark:text-slate-400 mb-1">私钥口令 (Passphrase，可选)</label>
                <input
                  type="password"
                  value={form.passphrase || ''}
                  onChange={(e) => setForm((p) => ({ ...p, passphrase: e.target.value }))}
                  placeholder={editing?.has_passphrase ? '已保存，留空不变' : '无密码可留空'}
                  className={INPUT_CLASS}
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
                  <label className="flex items-center gap-1.5 text-xs text-rose-600 dark:text-rose-400 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={clearPrivateKey}
                      onChange={(e) => setClearPrivateKey(e.target.checked)}
                      className={CHECKBOX_CLASS}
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
                className={`${INPUT_SM_CLASS} font-mono`}
              />
              <input
                type="password"
                value={form.passphrase || ''}
                onChange={(e) => setForm((p) => ({ ...p, passphrase: e.target.value }))}
                placeholder={editing?.has_passphrase ? '私钥口令已保存，留空不变' : '私钥口令 (Passphrase，可选)'}
                className={INPUT_CLASS}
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
                    className={CHECKBOX_CLASS}
                  />
                  <span>使用 sudo -i 提权到 root 权限</span>
                </label>
                {form.sudo_enabled && (
                  <span className="text-[10px] px-2 py-0.5 rounded-full bg-amber-500/15 text-amber-600 dark:text-amber-400 font-medium">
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
                      <label className="flex items-center gap-1.5 text-xs text-rose-600 dark:text-rose-400 cursor-pointer">
                        <input
                          type="checkbox"
                          checked={clearSudoPassword}
                          onChange={(e) => setClearSudoPassword(e.target.checked)}
                          className={CHECKBOX_CLASS}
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
                    className={INPUT_SM_CLASS}
                  />
                </div>
              )}
            </div>
          )}

          <div className="pt-2 border-t border-slate-200 dark:border-slate-800 space-y-3">
            <div className="text-xs font-semibold text-slate-600 dark:text-slate-300">目录与运行配置（支持 ~/ 相对用户主目录）</div>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs text-slate-500 dark:text-slate-400 mb-1">Jasna 工作根目录 (work_dir)</label>
                <input
                  type="text"
                  value={form.work_dir || ''}
                  onChange={(e) => setForm((p) => ({ ...p, work_dir: e.target.value }))}
                  placeholder="~/jasna-work"
                  className={`${INPUT_SM_CLASS} font-mono`}
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 dark:text-slate-400 mb-1">Jasna 安装目录 (jasna_root)</label>
                <input
                  type="text"
                  value={form.jasna_root || ''}
                  onChange={(e) => setForm((p) => ({ ...p, jasna_root: e.target.value }))}
                  placeholder="~/jasna-pipeline"
                  className={`${INPUT_SM_CLASS} font-mono`}
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 dark:text-slate-400 mb-1">下载输入目录 (download_dir)</label>
                <input
                  type="text"
                  value={form.download_dir || ''}
                  onChange={(e) => setForm((p) => ({ ...p, download_dir: e.target.value }))}
                  placeholder="~/jasna-work/inputs"
                  className={`${INPUT_SM_CLASS} font-mono`}
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 dark:text-slate-400 mb-1">成品输出目录 (output_dir，由节点控制)</label>
                <input
                  type="text"
                  value={form.output_dir || ''}
                  onChange={(e) => setForm((p) => ({ ...p, output_dir: e.target.value }))}
                  placeholder="~/jasna-work/outputs"
                  className={`${INPUT_SM_CLASS} font-mono`}
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 dark:text-slate-400 mb-1">默认 GPU 索引 (可选)</label>
                <input
                  type="text"
                  value={form.gpu_index || ''}
                  onChange={(e) => setForm((p) => ({ ...p, gpu_index: e.target.value }))}
                  placeholder="自动 (如 0 或 0,1)"
                  className={`${INPUT_SM_CLASS} font-mono`}
                />
              </div>
              <div>
                <label className="block text-xs text-slate-500 dark:text-slate-400 mb-1">手动并行上限</label>
                <select
                  value={form.max_concurrent ?? 0}
                  onChange={(e) => setForm((p) => ({ ...p, max_concurrent: Number(e.target.value) }))}
                  className={SELECT_SM_CLASS}
                >
                  <option value={0}>跟随全局默认</option>
                  <option value={1}>1 个并发槽位</option>
                  <option value={2}>2 个并发槽位</option>
                  <option value={3}>3 个并发槽位</option>
                </select>
              </div>
            </div>

            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5 text-xs">
              <ProxyConfigFields
                draft={proxyDraft}
                onDraftChange={setProxyDraft}
                noProxy={form.no_proxy || ''}
                onNoProxyChange={(v) => setForm((p) => ({ ...p, no_proxy: v }))}
                advancedOpen={proxyAdvancedOpen}
                onAdvancedOpenChange={setProxyAdvancedOpen}
                validationError={proxyValidationErr}
                onClearFeedback={() => {
                  setProxyValidationErr('');
                  setProxyTestResult(null);
                }}
                testResult={proxyTestResult}
                title="节点出口代理（可选）"
                noneLabel="继承全局代理 / 不使用独立代理"
                noneDescription="未配置独立代理时将沿用服务端或系统代理环境变量。"
                onTest={handleTestProxy}
                testing={proxyTesting}
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 items-center">
              <div>
                <label className="block text-xs text-slate-500 dark:text-slate-400 mb-1">备注说明 (可选)</label>
                <input
                  type="text"
                  value={form.notes || ''}
                  onChange={(e) => setForm((p) => ({ ...p, notes: e.target.value }))}
                  placeholder="机房位置、卡型说明等"
                  className={INPUT_SM_CLASS}
                />
              </div>
              <div className="pt-4">
                {showEnabledToggle ? (
                  <label className="flex items-center gap-2 text-xs text-slate-700 dark:text-slate-200 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={form.enabled ?? true}
                      onChange={(e) => setForm((p) => ({ ...p, enabled: e.target.checked }))}
                      className={CHECKBOX_CLASS}
                    />
                    启用该算力节点
                  </label>
                ) : (
                  <span className="text-[11px] text-slate-500 dark:text-slate-400">保存后将立即启用并接入算力节点</span>
                )}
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
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={editing ? `编辑私有 SSH 服务器 (${editing.id})` : '添加私有 Linux GPU 服务器'}
      subtitle="支持 Ubuntu / Debian 等标准 Linux NVIDIA GPU 主机，免 Colab 直接部署与运行 Jasna"
      icon={<Server className="w-5 h-5 text-sky-500" />}
      maxWidth="2xl"
    >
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
        scrollable={false}
      />
    </Modal>
  );
};
