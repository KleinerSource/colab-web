import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  Cloud,
  Copy,
  FileCode2,
  FolderOpen,
  Loader2,
  Plus,
  RefreshCw,
  Trash2,
  Upload,
  Wifi,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import {
  RCLONE_PROVIDER_CATEGORIES,
  RCLONE_PROVIDER_PRESETS,
  type RcloneProviderCategory,
  type RcloneProviderPreset,
} from '../constants/rcloneProviders';
import type { NodeRcloneConfigResponse, RcloneRemoteDetail } from '../types';
import { useToast } from './Toast';
import { useConfirm } from './ui/ConfirmDialog';
import { INPUT_SM_CLASS } from './ui/FormControls';
import { Modal } from './ui/Modal';

export interface RcloneRemoteManagerModalProps {
  open: boolean;
  session: string;
  initialTab?: 'list' | 'add' | 'raw';
  onClose: () => void;
  onUpdated?: (cfg: NodeRcloneConfigResponse, focusRemote?: string) => void;
  onSelectRemote?: (remote: string) => void;
}

type ManagerTab = 'list' | 'add' | 'raw';

export const RcloneRemoteManagerModal: React.FC<RcloneRemoteManagerModalProps> = ({
  open,
  session,
  initialTab = 'list',
  onClose,
  onUpdated,
  onSelectRemote,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();

  const [tab, setTab] = useState<ManagerTab>(initialTab);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [cfg, setCfg] = useState<NodeRcloneConfigResponse | null>(null);

  // List tab test state
  const [testingRemote, setTestingRemote] = useState('');
  const [testFeedback, setTestFeedback] = useState<Record<string, { ok: boolean; msg: string }>>({});
  const [deletingRemote, setDeletingRemote] = useState('');

  // Add tab state
  const [category, setCategory] = useState<RcloneProviderCategory>('oauth');
  const [selectedPresetId, setSelectedPresetId] = useState<string>('onedrive');
  const [remoteName, setRemoteName] = useState('onedrive');
  const [fieldValues, setFieldValues] = useState<Record<string, string>>({});
  const [addTestResult, setAddTestResult] = useState<{ ok: boolean; msg: string } | null>(null);

  // Raw INI tab state
  const [rawText, setRawText] = useState('');
  const [clearAll, setClearAll] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const preset: RcloneProviderPreset = useMemo(
    () => RCLONE_PROVIDER_PRESETS.find((p) => p.id === selectedPresetId) || RCLONE_PROVIDER_PRESETS[0],
    [selectedPresetId]
  );

  const selectPreset = (next: RcloneProviderPreset, existingNames: string[]) => {
    setSelectedPresetId(next.id);
    setAddTestResult(null);
    const cleanExisting = new Set(existingNames.map((n) => n.replace(/:+$/, '').toLowerCase()));
    let candidate = next.defaultName;
    if (cleanExisting.has(candidate.toLowerCase())) {
      let idx = 2;
      while (cleanExisting.has(`${next.defaultName}${idx}`.toLowerCase())) {
        idx++;
      }
      candidate = `${next.defaultName}${idx}`;
    }
    setRemoteName(candidate);
    const defaults: Record<string, string> = {};
    for (const f of next.fields) {
      if (f.defaultValue !== undefined) {
        defaults[f.key] = f.defaultValue;
      }
    }
    setFieldValues(defaults);
  };

  const loadConfig = async () => {
    if (!session) return;
    setLoading(true);
    try {
      const res = await api.jasnaRcloneConfig(session);
      setCfg(res);
      setRawText(res.content || '');
      setClearAll(false);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '读取节点 rclone.conf 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!open) return;
    setTab(initialTab);
    setTestFeedback({});
    setAddTestResult(null);
    void loadConfig();
  }, [open, session, initialTab]);

  useEffect(() => {
    if (!open) return;
    const initialPreset = RCLONE_PROVIDER_PRESETS.find((p) => p.id === selectedPresetId) || RCLONE_PROVIDER_PRESETS[0];
    const defaults: Record<string, string> = {};
    for (const f of initialPreset.fields) {
      if (f.defaultValue !== undefined) {
        defaults[f.key] = f.defaultValue;
      }
    }
    setFieldValues((prev) => (Object.keys(prev).length === 0 ? defaults : prev));
  }, [open, selectedPresetId]);

  const remoteDetails: RcloneRemoteDetail[] = useMemo(() => {
    if (cfg?.remote_details && cfg.remote_details.length > 0) {
      return cfg.remote_details;
    }
    return (cfg?.remotes || []).map((r) => ({
      name: r.endsWith(':') ? r : `${r}:`,
      type: '',
      label: 'rclone 云盘',
    }));
  }, [cfg]);

  const categoryPresets = useMemo(
    () => RCLONE_PROVIDER_PRESETS.filter((p) => p.category === category),
    [category]
  );

  const handleCopy = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      pushToast({ type: 'success', title: `已复制${label}` });
    } catch {
      pushToast({ type: 'info', title: `请手动复制${label}`, detail: text });
    }
  };

  const handleTestRemote = async (remote: string) => {
    setTestingRemote(remote);
    try {
      const res = await api.jasnaTestRcloneRemote(session, remote);
      setTestFeedback((prev) => ({
        ...prev,
        [remote]: { ok: res.ok, msg: res.message },
      }));
    } catch (err) {
      setTestFeedback((prev) => ({
        ...prev,
        [remote]: { ok: false, msg: err instanceof Error ? err.message : String(err) },
      }));
    } finally {
      setTestingRemote('');
    }
  };

  const handleDeleteRemote = async (remote: string) => {
    const ok = await confirm({
      title: `移除云盘远端 ${remote}？`,
      description: `将从节点磁盘的 rclone.conf 中删除 [${remote.replace(/:+$/, '')}] 配置区块，不会删除云盘内的实际文件。`,
      confirmLabel: '确认移除',
      tone: 'danger',
    });
    if (!ok) return;

    setDeletingRemote(remote);
    try {
      const res = await api.jasnaDeleteRcloneRemote(session, remote);
      setCfg(res.config);
      setRawText(res.config.content || '');
      onUpdated?.(res.config);
      pushToast({ type: 'success', title: `已移除远端 ${remote}` });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '移除远端失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDeletingRemote('');
    }
  };

  const handleSubmitAdd = async (andTest: boolean) => {
    const cleanName = remoteName.trim().replace(/:+$/, '');
    if (!cleanName) {
      pushToast({ type: 'error', title: '请输入远端名称' });
      return;
    }
    setSaving(true);
    setAddTestResult(null);
    try {
      const res = await api.jasnaUpsertRcloneRemote(session, {
        name: cleanName,
        type: preset.type,
        provider: preset.provider,
        fields: fieldValues,
      });
      setCfg(res.config);
      setRawText(res.config.content || '');
      onUpdated?.(res.config, res.remote);
      pushToast({ type: 'success', title: `已保存云盘 ${res.remote}`, detail: preset.label });

      if (andTest) {
        const testRes = await api.jasnaTestRcloneRemote(session, res.remote);
        setAddTestResult({ ok: testRes.ok, msg: testRes.message });
        setTestFeedback((prev) => ({
          ...prev,
          [res.remote]: { ok: testRes.ok, msg: testRes.message },
        }));
      } else {
        setTab('list');
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setAddTestResult({ ok: false, msg });
      pushToast({ type: 'error', title: '添加云盘失败', detail: msg });
    } finally {
      setSaving(false);
    }
  };

  const handleSaveRaw = async () => {
    setSaving(true);
    try {
      const res = await api.jasnaSaveRcloneConfig(session, {
        content: clearAll ? '' : rawText,
        clear: clearAll,
      });
      setCfg(res);
      setRawText(res.content || '');
      setClearAll(false);
      onUpdated?.(res, res.remotes?.[0]);
      pushToast({ type: 'success', title: clearAll ? '已清空节点 rclone.conf' : '已保存 rclone.conf 至节点' });
      setTab('list');
    } catch (err) {
      pushToast({
        type: 'error',
        title: '保存 rclone.conf 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSaving(false);
    }
  };

  const handleImportFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const txt = await file.text();
      setRawText(txt);
      setClearAll(false);
      pushToast({ type: 'info', title: `已导入 ${file.name}，请确认后保存` });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '读取文件失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      maxWidth="3xl"
      zIndexClass="z-[65]"
      closeOnBackdrop={false}
      icon={<Cloud className="w-5 h-5 text-emerald-500" />}
      title="多云盘连接管理 (rclone)"
      subtitle="支持 Google Drive、OneDrive、Dropbox、Cloudflare R2、阿里云 OSS、腾讯云 COS、S3、WebDAV/AList、B2、SFTP、FTP、SMB、MEGA、PikPak 等"
      headerExtra={
        <div className="flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-950 border border-slate-200 dark:border-slate-800 p-1 text-xs">
          <button
            type="button"
            onClick={() => setTab('list')}
            className={`px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
              tab === 'list' ? 'bg-emerald-500 text-slate-950' : 'text-slate-500 hover:text-slate-300'
            }`}
          >
            已配置 ({remoteDetails.length})
          </button>
          <button
            type="button"
            onClick={() => setTab('add')}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
              tab === 'add' ? 'bg-sky-500 text-slate-950' : 'text-slate-500 hover:text-slate-300'
            }`}
          >
            <Plus className="w-3.5 h-3.5" /> 添加云盘
          </button>
          <button
            type="button"
            onClick={() => setTab('raw')}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
              tab === 'raw' ? 'bg-amber-500 text-slate-950' : 'text-slate-500 hover:text-slate-300'
            }`}
          >
            <FileCode2 className="w-3.5 h-3.5" /> 高级 INI
          </button>
        </div>
      }
    >
      <div className="space-y-4 text-xs">
        {tab === 'list' && (
          <div className="space-y-3">
            <div className="flex items-center justify-between gap-2">
              <span className="text-slate-500 dark:text-slate-400">
                {cfg?.path ? (
                  <span className="font-mono text-[11px]">节点配置文件：{cfg.path}</span>
                ) : (
                  '管理当前节点磁盘上的 rclone 远端列表'
                )}
              </span>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  disabled={loading}
                  onClick={() => void loadConfig()}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
                >
                  <RefreshCw className={`w-3 h-3 ${loading ? 'animate-spin' : ''}`} /> 刷新
                </button>
                <button
                  type="button"
                  onClick={() => setTab('add')}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer"
                >
                  <Plus className="w-3.5 h-3.5" /> 添加云盘
                </button>
              </div>
            </div>

            {loading && !cfg ? (
              <div className="py-12 text-center text-slate-500 flex items-center justify-center gap-2">
                <Loader2 className="w-4 h-4 animate-spin text-emerald-500" /> 正在读取节点云盘列表...
              </div>
            ) : remoteDetails.length === 0 ? (
              <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-700 p-8 text-center space-y-3">
                <Cloud className="w-8 h-8 text-slate-400 mx-auto" />
                <div className="font-semibold text-slate-700 dark:text-slate-200">当前节点尚未配置任何云盘</div>
                <p className="text-[11px] text-slate-500">
                  点击下方按钮，可视化添加 OneDrive、Google Drive、Cloudflare R2、阿里云 OSS、WebDAV/AList、SFTP 等。
                </p>
                <button
                  type="button"
                  onClick={() => setTab('add')}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer"
                >
                  <Plus className="w-4 h-4" /> 添加第一个云盘
                </button>
              </div>
            ) : (
              <div className="space-y-2">
                {remoteDetails.map((rem) => {
                  const fb = testFeedback[rem.name];
                  const isTesting = testingRemote === rem.name;
                  const isDeleting = deletingRemote === rem.name;
                  return (
                    <div
                      key={rem.name}
                      className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-mono font-bold text-sm text-emerald-600 dark:text-emerald-400">
                            {rem.name}
                          </span>
                          <span className="px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 text-[11px] font-medium">
                            {rem.label}
                          </span>
                          {rem.type && (
                            <span className="font-mono text-[11px] text-slate-400">type={rem.type}</span>
                          )}
                        </div>
                        <div className="flex items-center gap-1.5">
                          {onSelectRemote && (
                            <button
                              type="button"
                              onClick={() => {
                                onSelectRemote(rem.name);
                                onClose();
                              }}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-sky-500/15 text-sky-600 dark:text-sky-300 border border-sky-500/30 hover:bg-sky-500/25 cursor-pointer"
                            >
                              <FolderOpen className="w-3.5 h-3.5" /> 浏览目录
                            </button>
                          )}
                          <button
                            type="button"
                            disabled={isTesting}
                            onClick={() => void handleTestRemote(rem.name)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-50"
                          >
                            {isTesting ? (
                              <Loader2 className="w-3.5 h-3.5 animate-spin" />
                            ) : (
                              <Wifi className="w-3.5 h-3.5 text-emerald-500" />
                            )}
                            测试连接
                          </button>
                          <button
                            type="button"
                            disabled={isDeleting}
                            onClick={() => void handleDeleteRemote(rem.name)}
                            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg hover:bg-rose-500/15 text-rose-500 cursor-pointer disabled:opacity-50"
                            title="移除此远端"
                          >
                            {isDeleting ? (
                              <Loader2 className="w-3.5 h-3.5 animate-spin" />
                            ) : (
                              <Trash2 className="w-3.5 h-3.5" />
                            )}
                          </button>
                        </div>
                      </div>

                      {fb && (
                        <div
                          className={`rounded-lg px-2.5 py-1.5 text-[11px] flex items-start gap-1.5 whitespace-pre-wrap break-all ${
                            fb.ok
                              ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-300 border border-emerald-500/25'
                              : 'bg-rose-500/10 text-rose-500 border border-rose-500/25'
                          }`}
                        >
                          {fb.ok ? (
                            <CheckCircle2 className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                          ) : (
                            <XCircle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                          )}
                          <span>{fb.msg}</span>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </div>
        )}

        {tab === 'add' && (
          <div className="space-y-4">
            {/* Category Switcher */}
            <div className="flex flex-wrap gap-1.5">
              {RCLONE_PROVIDER_CATEGORIES.map((cat) => (
                <button
                  key={cat.id}
                  type="button"
                  onClick={() => {
                    setCategory(cat.id);
                    const first = RCLONE_PROVIDER_PRESETS.find((p) => p.category === cat.id);
                    if (first) {
                      selectPreset(first, remoteDetails.map((d) => d.name));
                    }
                  }}
                  className={`px-3 py-1.5 rounded-xl border text-xs font-medium cursor-pointer ${
                    category === cat.id
                      ? 'border-sky-500 bg-sky-500/15 text-sky-600 dark:text-sky-300'
                      : 'border-slate-200 dark:border-slate-800 hover:bg-slate-100 dark:hover:bg-slate-800/60 text-slate-500'
                  }`}
                >
                  {cat.label}
                </button>
              ))}
            </div>

            {/* Provider Cards */}
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-2">
              {categoryPresets.map((p) => (
                <button
                  key={p.id}
                  type="button"
                  onClick={() => selectPreset(p, remoteDetails.map((d) => d.name))}
                  className={`rounded-xl border p-2.5 text-left transition-colors cursor-pointer ${
                    preset.id === p.id
                      ? 'border-emerald-500 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                      : 'border-slate-200 dark:border-slate-800 hover:bg-slate-50 dark:hover:bg-slate-800/40'
                  }`}
                >
                  <div className="font-semibold text-xs">{p.label}</div>
                  <div className="text-[10px] font-mono text-slate-400 mt-0.5">
                    type={p.type}
                    {p.provider ? ` · ${p.provider}` : ''}
                  </div>
                </button>
              ))}
            </div>

            {/* Selected Provider Form */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5 space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="font-semibold text-slate-800 dark:text-slate-100">{preset.label}</div>
                  <div className="text-[11px] text-slate-500">{preset.description}</div>
                </div>
                {preset.authorizeCmd && (
                  <button
                    type="button"
                    onClick={() => void handleCopy(preset.authorizeCmd!, '授权命令')}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-sky-500/35 bg-sky-500/10 text-sky-600 dark:text-sky-300 hover:bg-sky-500/20 text-[11px] font-mono cursor-pointer"
                  >
                    <Copy className="w-3 h-3" /> {preset.authorizeCmd}
                  </button>
                )}
              </div>

              <div>
                <label className="block text-slate-500 dark:text-slate-400 mb-1">
                  远端别名（不能包含冒号，如 onedrive、r2、alist）
                </label>
                <input
                  value={remoteName}
                  onChange={(e) => setRemoteName(e.target.value)}
                  placeholder={preset.defaultName}
                  className={`${INPUT_SM_CLASS} font-mono`}
                />
              </div>

              {preset.fields.map((field) => (
                <div key={field.key}>
                  <label className="block text-slate-500 dark:text-slate-400 mb-1">
                    {field.label}
                    {field.required && <span className="text-rose-500 ml-1">*</span>}
                  </label>
                  {field.inputType === 'textarea' ? (
                    <textarea
                      rows={4}
                      value={fieldValues[field.key] || ''}
                      onChange={(e) => setFieldValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
                      placeholder={field.placeholder}
                      spellCheck={false}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-2.5 font-mono text-[11px]"
                    />
                  ) : field.inputType === 'select' ? (
                    <select
                      value={fieldValues[field.key] ?? field.defaultValue ?? ''}
                      onChange={(e) => setFieldValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
                      className={`${INPUT_SM_CLASS}`}
                    >
                      {(field.options || []).map((opt) => (
                        <option key={opt.value} value={opt.value}>
                          {opt.label}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <input
                      type={field.inputType === 'password' ? 'password' : 'text'}
                      value={fieldValues[field.key] ?? field.defaultValue ?? ''}
                      onChange={(e) => setFieldValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
                      placeholder={field.placeholder}
                      className={`${INPUT_SM_CLASS} font-mono`}
                    />
                  )}
                </div>
              ))}

              {addTestResult && (
                <div
                  className={`rounded-lg px-3 py-2 text-[11px] flex items-start gap-2 whitespace-pre-wrap break-all ${
                    addTestResult.ok
                      ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-300 border border-emerald-500/30'
                      : 'bg-rose-500/10 text-rose-500 border border-rose-500/30'
                  }`}
                >
                  {addTestResult.ok ? (
                    <CheckCircle2 className="w-4 h-4 shrink-0 mt-0.5" />
                  ) : (
                    <XCircle className="w-4 h-4 shrink-0 mt-0.5" />
                  )}
                  <span>{addTestResult.msg}</span>
                </div>
              )}

              <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleSubmitAdd(false)}
                  className="px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer disabled:opacity-50"
                >
                  {saving ? '保存中...' : '保存并同步到节点'}
                </button>
                <button
                  type="button"
                  disabled={saving}
                  onClick={() => void handleSubmitAdd(true)}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
                >
                  {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Wifi className="w-3.5 h-3.5" />}
                  <span>保存并测试连接</span>
                </button>
              </div>
            </div>
          </div>
        )}

        {tab === 'raw' && (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[11px] text-slate-500">
                支持粘贴任意 rclone 支持的后端（如 115 / AliYunDrive / Crypt / Union / Google Cloud Storage 等）完整 INI 配置。
              </span>
              <div className="flex items-center gap-1.5">
                <input
                  ref={fileInputRef}
                  type="file"
                  accept=".conf,.txt,text/plain"
                  className="hidden"
                  onChange={handleImportFile}
                />
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                >
                  <Upload className="w-3 h-3" /> 导入 .conf
                </button>
                {rawText.trim() !== '' && (
                  <button
                    type="button"
                    onClick={() => void handleCopy(rawText, 'rclone.conf')}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-sky-500/30 text-sky-500 hover:bg-sky-500/10 cursor-pointer"
                  >
                    <Copy className="w-3 h-3" /> 复制
                  </button>
                )}
              </div>
            </div>

            <textarea
              rows={11}
              value={rawText}
              onChange={(e) => {
                setRawText(e.target.value);
                setClearAll(false);
              }}
              placeholder={`[onedrive]\ntype = onedrive\ndrive_type = personal\ntoken = {...}\n\n[r2]\ntype = s3\nprovider = Cloudflare\naccess_key_id = ...\nsecret_access_key = ...\nendpoint = https://<account_id>.r2.cloudflarestorage.com`}
              spellCheck={false}
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-3 font-mono text-[11px]"
            />

            <div className="flex flex-wrap items-center justify-between gap-2">
              <label className="inline-flex items-center gap-1.5 text-rose-400 cursor-pointer">
                <input
                  type="checkbox"
                  checked={clearAll}
                  onChange={(e) => setClearAll(e.target.checked)}
                />
                清空当前节点磁盘上的 rclone.conf
              </label>

              <button
                type="button"
                disabled={saving}
                onClick={() => void handleSaveRaw()}
                className="px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
              >
                {saving ? '保存中...' : '保存到节点'}
              </button>
            </div>
          </div>
        )}
      </div>
    </Modal>
  );
};
