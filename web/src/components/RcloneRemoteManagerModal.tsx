import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Cloud,
  Copy,
  ExternalLink,
  FileCode2,
  FolderOpen,
  KeyRound,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
  Upload,
  Wifi,
  XCircle,
} from 'lucide-react';
import { api } from '../api/client';
import {
  isOAuthRemoteType,
  matchRcloneProviderPreset,
  RCLONE_PROVIDER_CATEGORIES,
  RCLONE_PROVIDER_PRESETS,
  type RcloneProviderCategory,
  type RcloneProviderPreset,
} from '../constants/rcloneProviders';
import type {
  NodeRcloneConfigResponse,
  RcloneRemoteDetail,
  StartRcloneOAuthResponse,
} from '../types';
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

const SAFE_SUMMARY_KEYS = [
  'provider',
  'vendor',
  'scope',
  'drive_type',
  'endpoint',
  'region',
  'url',
  'host',
  'port',
  'user',
  'root_folder_id',
  'team_drive',
];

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

  // Add / Edit tab state
  const [editingOriginalName, setEditingOriginalName] = useState('');
  const [category, setCategory] = useState<RcloneProviderCategory>('oauth');
  const [selectedPresetId, setSelectedPresetId] = useState<string>('drive');
  const [remoteName, setRemoteName] = useState('gdrive');
  const [fieldValues, setFieldValues] = useState<Record<string, string>>({ scope: 'drive' });
  const [existingObscuredPass, setExistingObscuredPass] = useState('');
  const [extraFields, setExtraFields] = useState<Record<string, string>>({});
  const [addTestResult, setAddTestResult] = useState<{ ok: boolean; msg: string } | null>(null);

  // Interactive OAuth state (for category === 'oauth')
  const [oauthStarting, setOauthStarting] = useState(false);
  const [oauthCompleting, setOauthCompleting] = useState(false);
  const [oauthFlow, setOauthFlow] = useState<StartRcloneOAuthResponse | null>(null);
  const oauthFlowRef = useRef<StartRcloneOAuthResponse | null>(null);
  const [oauthCallbackUrl, setOauthCallbackUrl] = useState('');
  const [showAdvancedOAuth, setShowAdvancedOAuth] = useState(false);
  const [showManualTokenPaste, setShowManualTokenPaste] = useState(false);

  useEffect(() => {
    oauthFlowRef.current = oauthFlow;
  }, [oauthFlow]);

  // Raw INI tab state
  const [rawText, setRawText] = useState('');
  const [clearAll, setClearAll] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const preset: RcloneProviderPreset = useMemo(
    () => RCLONE_PROVIDER_PRESETS.find((p) => p.id === selectedPresetId) || RCLONE_PROVIDER_PRESETS[0],
    [selectedPresetId]
  );

  const cancelActiveOAuth = useCallback(
    (flowId?: string) => {
      const idToCancel = flowId || oauthFlowRef.current?.flow_id;
      if (session && idToCancel) {
        void api.jasnaCancelRcloneOAuth(session, idToCancel).catch(() => {});
      }
      oauthFlowRef.current = null;
      setOauthFlow(null);
      setOauthCallbackUrl('');
    },
    [session]
  );

  const selectPreset = useCallback(
    (next: RcloneProviderPreset, existingNames: string[]) => {
      cancelActiveOAuth();
      setEditingOriginalName('');
      setCategory(next.category);
      setSelectedPresetId(next.id);
      setExistingObscuredPass('');
      setExtraFields({});
      setShowAdvancedOAuth(false);
      setShowManualTokenPaste(false);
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
    },
    [cancelActiveOAuth]
  );

  const loadConfig = useCallback(async () => {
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
  }, [session, pushToast]);

  useEffect(() => {
    if (!open) {
      const activeId = oauthFlowRef.current?.flow_id;
      if (activeId && session) {
        void api.jasnaCancelRcloneOAuth(session, activeId).catch(() => {});
      }
      oauthFlowRef.current = null;
      setOauthFlow(null);
      setOauthCallbackUrl('');
      return;
    }
    setTab(initialTab);
    setTestFeedback({});
    setAddTestResult(null);
    setEditingOriginalName('');
    setExistingObscuredPass('');
    setExtraFields({});
    setOauthFlow(null);
    setOauthCallbackUrl('');
    setShowAdvancedOAuth(false);
    setShowManualTokenPaste(false);
    void loadConfig();
  }, [open, session, initialTab, loadConfig]);

  useEffect(() => {
    if (!open || editingOriginalName) return;
    const initialPreset = RCLONE_PROVIDER_PRESETS.find((p) => p.id === selectedPresetId) || RCLONE_PROVIDER_PRESETS[0];
    const defaults: Record<string, string> = {};
    for (const f of initialPreset.fields) {
      if (f.defaultValue !== undefined) {
        defaults[f.key] = f.defaultValue;
      }
    }
    setFieldValues((prev) => (Object.keys(prev).length === 0 ? defaults : prev));
  }, [open, selectedPresetId, editingOriginalName]);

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

  const handleStartOAuthFlow = async (
    targetPreset: RcloneProviderPreset = preset,
    overrideFields: Record<string, string> = fieldValues
  ) => {
    if (!session) return;
    setOauthStarting(true);
    setAddTestResult(null);
    setOauthCallbackUrl('');
    try {
      const res = await api.jasnaStartRcloneOAuth(session, {
        type: targetPreset.type,
        client_id: (overrideFields.client_id || '').trim() || undefined,
        client_secret: (overrideFields.client_secret || '').trim() || undefined,
        scope: (overrideFields.scope || '').trim() || undefined,
        hostname: (overrideFields.hostname || '').trim() || undefined,
      });
      setOauthFlow(res);
      pushToast({
        type: 'success',
        title: `已生成 ${targetPreset.label} 官方授权链接`,
        detail: '请点击「打开官方授权页登录」，授权后复制回调网址粘贴回来即可。',
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setAddTestResult({ ok: false, msg });
      pushToast({ type: 'error', title: '获取官方授权链接失败', detail: msg });
    } finally {
      setOauthStarting(false);
    }
  };

  const startEditRemote = (rem: RcloneRemoteDetail, autoStartOAuth = false) => {
    const cleanName = rem.name.replace(/:+$/, '');
    const rawFields = rem.fields || {};
    const matched = matchRcloneProviderPreset(rem.type, rem.provider || rawFields.provider);

    if (!matched) {
      setRawText(cfg?.content || '');
      setTab('raw');
      pushToast({
        type: 'info',
        title: `远端 ${rem.name} 为自定义后端 (${rem.type || 'unknown'})`,
        detail: '已为你定位到 INI 编辑模式',
      });
      return;
    }

    cancelActiveOAuth();
    setEditingOriginalName(cleanName);
    setCategory(matched.category);
    setSelectedPresetId(matched.id);
    setRemoteName(cleanName);
    setAddTestResult(null);

    const knownKeys = new Set(matched.fields.map((f) => f.key));
    const nextValues: Record<string, string> = {};
    for (const f of matched.fields) {
      if (f.key === 'pass') {
        nextValues.pass = '';
      } else if (rawFields[f.key] !== undefined) {
        nextValues[f.key] = rawFields[f.key];
      } else if (f.defaultValue !== undefined) {
        nextValues[f.key] = f.defaultValue;
      }
    }
    setFieldValues(nextValues);
    setExistingObscuredPass(rawFields.pass || '');
    setShowAdvancedOAuth(Boolean(rawFields.client_id || rawFields.client_secret));
    setShowManualTokenPaste(false);

    const nextExtra: Record<string, string> = {};
    for (const [k, v] of Object.entries(rawFields)) {
      if (k === 'type' || k === 'pass' || knownKeys.has(k)) continue;
      if (matched.provider && k === 'provider') continue;
      nextExtra[k] = v;
    }
    setExtraFields(nextExtra);
    setTab('add');

    if (autoStartOAuth && matched.category === 'oauth') {
      void handleStartOAuthFlow(matched, nextValues);
    }
  };

  const handleCompleteOAuthFlow = async (callbackOverride?: string) => {
    const cleanName = remoteName.trim().replace(/:+$/, '');
    if (!cleanName) {
      pushToast({ type: 'error', title: '请输入远端名称' });
      return;
    }
    if (!oauthFlow?.flow_id) {
      pushToast({ type: 'error', title: '请先获取官方授权链接' });
      return;
    }

    const cbText = callbackOverride !== undefined ? callbackOverride : oauthCallbackUrl.trim();
    const mergedFields: Record<string, string> = { ...extraFields };
    for (const [k, v] of Object.entries(fieldValues)) {
      if (k === 'token') continue;
      if (v !== undefined && v.trim() !== '') {
        mergedFields[k] = v.trim();
      }
    }

    setOauthCompleting(true);
    setAddTestResult(null);
    try {
      const res = await api.jasnaCompleteRcloneOAuth(session, {
        flow_id: oauthFlow.flow_id,
        callback_url: cbText,
        original_name: editingOriginalName || undefined,
        name: cleanName,
        type: preset.type,
        provider: preset.provider,
        fields: mergedFields,
        test: true,
      });
      setCfg(res.config);
      setRawText(res.config.content || '');
      oauthFlowRef.current = null;
      setOauthFlow(null);
      setOauthCallbackUrl('');
      setEditingOriginalName('');
      setExtraFields({});
      onUpdated?.(res.config, res.remote);
      setAddTestResult({
        ok: res.test_ok,
        msg: res.test_message || (res.test_ok ? 'OAuth 授权并连通验证通过！' : '已保存配置，请检查连通状态'),
      });
      setTestFeedback((prev) => ({
        ...prev,
        [res.remote]: {
          ok: res.test_ok,
          msg: res.test_message || (res.test_ok ? '连接成功' : '连接测试未通过'),
        },
      }));
      pushToast({
        type: res.test_ok ? 'success' : 'warning',
        title: res.test_ok ? `${res.remote} 授权完成并验证可用` : `${res.remote} 已保存，连通性待确认`,
        detail: res.test_message,
      });
      if (res.test_ok) {
        onClose();
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setAddTestResult({ ok: false, msg });
      pushToast({ type: 'error', title: '完成 OAuth 授权失败', detail: msg });
    } finally {
      setOauthCompleting(false);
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
    const mergedFields: Record<string, string> = { ...extraFields };
    for (const [k, v] of Object.entries(fieldValues)) {
      if (v !== undefined && v.trim() !== '') {
        mergedFields[k] = v;
      }
    }
    if (existingObscuredPass && !mergedFields.pass) {
      mergedFields.pass = existingObscuredPass;
      mergedFields._pass_is_obscured = 'true';
    }

    setSaving(true);
    setAddTestResult(null);
    try {
      const res = await api.jasnaUpsertRcloneRemote(session, {
        original_name: editingOriginalName || undefined,
        name: cleanName,
        type: preset.type,
        provider: preset.provider,
        fields: mergedFields,
      });
      const wasEditing = Boolean(editingOriginalName);
      setCfg(res.config);
      setRawText(res.config.content || '');
      setEditingOriginalName('');
      setExistingObscuredPass('');
      setExtraFields({});
      onUpdated?.(res.config, res.remote);

      if (andTest) {
        const testRes = await api.jasnaTestRcloneRemote(session, res.remote);
        setAddTestResult({ ok: testRes.ok, msg: testRes.message });
        setTestFeedback((prev) => ({
          ...prev,
          [res.remote]: { ok: testRes.ok, msg: testRes.message },
        }));
        pushToast({
          type: testRes.ok ? 'success' : 'warning',
          title: testRes.ok
            ? `${wasEditing ? '已更新' : '已保存'}云盘 ${res.remote} 并验证可用`
            : `${res.remote} 已保存，连通性待确认`,
          detail: testRes.message || preset.label,
        });
        if (testRes.ok) {
          onClose();
        }
      } else {
        pushToast({
          type: 'success',
          title: wasEditing ? `已更新云盘 ${res.remote}` : `已保存云盘 ${res.remote}`,
          detail: preset.label,
        });
        onClose();
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      setAddTestResult({ ok: false, msg });
      pushToast({ type: 'error', title: editingOriginalName ? '更新云盘失败' : '添加云盘失败', detail: msg });
    } finally {
      setSaving(false);
    }
  };

  const handleSaveRaw = async () => {
    const wasClearAll = clearAll;
    setSaving(true);
    try {
      const res = await api.jasnaSaveRcloneConfig(session, {
        content: wasClearAll ? '' : rawText,
        clear: wasClearAll,
      });
      setCfg(res);
      setRawText(res.content || '');
      setClearAll(false);
      onUpdated?.(res, res.remotes?.[0]);
      pushToast({ type: 'success', title: wasClearAll ? '已清空节点 rclone.conf' : '已保存 rclone.conf 至节点' });
      if (!wasClearAll) {
        onClose();
      } else {
        setTab('list');
      }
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

  const standardFields = useMemo(
    () =>
      preset.fields.filter(
        (f) => !f.advanced && !(preset.category === 'oauth' && f.key === 'token')
      ),
    [preset]
  );
  const advancedFields = useMemo(
    () => preset.fields.filter((f) => f.advanced),
    [preset]
  );
  const tokenField = useMemo(
    () => preset.fields.find((f) => f.key === 'token'),
    [preset]
  );

  return (
    <Modal
      open={open}
      onClose={onClose}
      maxWidth="3xl"
      zIndexClass="z-[65]"
      closeOnBackdrop={false}
      icon={<Cloud className="w-5 h-5 text-emerald-500" />}
      title="多云盘连接管理 (rclone)"
      subtitle="主流网盘支持浏览器交互式授权登录；对象存储与 WebDAV/SFTP 支持图形化配置"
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
            <Plus className="w-3.5 h-3.5" /> {editingOriginalName ? '编辑云盘' : '添加云盘'}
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
                  onClick={() => {
                    selectPreset(preset, remoteDetails.map((d) => d.name));
                    setTab('add');
                  }}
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
                  Google Drive、OneDrive、Dropbox 等网盘可直接在网页交互登录授权；Cloudflare R2、阿里云 OSS、WebDAV/AList、SFTP 等直接图形化填写参数。
                </p>
                <button
                  type="button"
                  onClick={() => {
                    selectPreset(preset, remoteDetails.map((d) => d.name));
                    setTab('add');
                  }}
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
                  const oauthCapable = isOAuthRemoteType(rem.type);
                  const summaryItems = SAFE_SUMMARY_KEYS.map((k) => ({
                    k,
                    v: rem.fields?.[k],
                  })).filter((item) => Boolean(item.v));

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
                        <div className="flex flex-wrap items-center gap-1.5">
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
                            onClick={() => startEditRemote(rem, false)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                          >
                            <Pencil className="w-3 h-3 text-sky-400" /> 编辑
                          </button>
                          {oauthCapable && (
                            <button
                              type="button"
                              onClick={() => startEditRemote(rem, true)}
                              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-sky-500/35 bg-sky-500/10 text-sky-500 dark:text-sky-300 hover:bg-sky-500/20 cursor-pointer"
                            >
                              <KeyRound className="w-3 h-3" /> 重新授权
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

                      {summaryItems.length > 0 && (
                        <div className="flex flex-wrap gap-1.5 text-[10px]">
                          {summaryItems.map((item) => (
                            <span
                              key={item.k}
                              className="px-2 py-0.5 rounded bg-slate-200/70 dark:bg-slate-900 border border-slate-300/60 dark:border-slate-800 text-slate-600 dark:text-slate-400 font-mono truncate max-w-xs"
                            >
                              {item.k}={item.v}
                            </span>
                          ))}
                        </div>
                      )}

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
          <div className="space-y-3">
            {editingOriginalName && (
              <div className="rounded-xl border border-sky-500/35 bg-sky-500/10 px-3 py-1.5 flex flex-wrap items-center justify-between gap-2">
                <span className="text-[11px] text-sky-400">
                  正在编辑已配置远端 <code className="font-mono font-bold">[{editingOriginalName}]</code>
                </span>
                <button
                  type="button"
                  onClick={() => selectPreset(preset, remoteDetails.map((d) => d.name))}
                  className="ml-auto shrink-0 px-2.5 py-0.5 rounded-lg border border-sky-500/40 text-sky-400 hover:bg-sky-500/20 text-[11px] cursor-pointer"
                >
                  取消编辑并新建
                </button>
              </div>
            )}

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
                  className={`px-3 py-1 rounded-xl border text-xs font-medium cursor-pointer ${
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
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-1.5">
              {categoryPresets.map((p) => (
                <button
                  key={p.id}
                  type="button"
                  onClick={() => selectPreset(p, remoteDetails.map((d) => d.name))}
                  className={`rounded-xl border px-2.5 py-2 text-left transition-colors cursor-pointer ${
                    preset.id === p.id
                      ? 'border-emerald-500 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                      : 'border-slate-200 dark:border-slate-800 hover:bg-slate-50 dark:hover:bg-slate-800/40'
                  }`}
                >
                  <div className="font-semibold text-xs leading-tight">{p.label}</div>
                  <div className="text-[10px] font-mono text-slate-400 mt-0.5 truncate">
                    type={p.type}
                    {p.provider ? ` · ${p.provider}` : ''}
                  </div>
                </button>
              ))}
            </div>

            {/* Selected Provider Form */}
            <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 space-y-2.5">
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
                <div className="font-semibold text-slate-800 dark:text-slate-100">{preset.label}</div>
                <div className="text-[11px] text-slate-500">{preset.description}</div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <div>
                  <label
                    className="block text-[11px] text-slate-500 dark:text-slate-400 mb-1 truncate"
                    title="不能包含冒号，如 onedrive、r2、alist"
                  >
                    远端别名 <span className="text-slate-400 font-normal">（无冒号，如 {preset.defaultName}）</span>
                  </label>
                  <input
                    value={remoteName}
                    onChange={(e) => setRemoteName(e.target.value)}
                    placeholder={preset.defaultName}
                    className={`${INPUT_SM_CLASS} font-mono`}
                  />
                </div>

                {standardFields.map((field) => {
                  const isMaskedPassEdit = Boolean(editingOriginalName && field.key === 'pass' && existingObscuredPass);
                  const fullSpan = field.inputType === 'textarea' || field.key === 'url';
                  return (
                    <div key={field.key} className={fullSpan ? 'sm:col-span-2' : ''}>
                      <label className="block text-[11px] text-slate-500 dark:text-slate-400 mb-1 truncate">
                        {field.label}
                        {field.required && !isMaskedPassEdit && <span className="text-rose-500 ml-1">*</span>}
                      </label>
                      {field.inputType === 'textarea' ? (
                        <textarea
                          rows={3}
                          value={fieldValues[field.key] || ''}
                          onChange={(e) => setFieldValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
                          placeholder={field.placeholder}
                          spellCheck={false}
                          className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-2 font-mono text-[11px]"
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
                          placeholder={
                            isMaskedPassEdit ? '已加密保存（留空保持原密码，输入新密码则覆盖）' : field.placeholder
                          }
                          className={`${INPUT_SM_CLASS} font-mono`}
                        />
                      )}
                    </div>
                  );
                })}
              </div>

              {/* Interactive OAuth Flow for category === 'oauth' */}
              {preset.category === 'oauth' ? (
                <div className="space-y-2.5 pt-0.5">
                  {advancedFields.length > 0 && (
                    <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-white/60 dark:bg-slate-900/40 px-2.5 py-2 space-y-2">
                      <button
                        type="button"
                        onClick={() => setShowAdvancedOAuth((v) => !v)}
                        className="inline-flex items-center gap-1 text-[11px] font-medium text-slate-500 hover:text-sky-400 cursor-pointer"
                      >
                        {showAdvancedOAuth ? <ChevronDown className="w-3.5 h-3.5" /> : <ChevronRight className="w-3.5 h-3.5" />}
                        高级选项：自定义 Client ID / Client Secret（可选，建议 Google Drive 填写以避免共享配额限制）
                      </button>
                      {showAdvancedOAuth && (
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5 pt-1">
                          {advancedFields.map((field) => (
                            <div key={field.key}>
                              <label className="block text-[11px] text-slate-500 dark:text-slate-400 mb-1">
                                {field.label}
                              </label>
                              <input
                                type={field.inputType === 'password' ? 'password' : 'text'}
                                value={fieldValues[field.key] ?? ''}
                                onChange={(e) => setFieldValues((prev) => ({ ...prev, [field.key]: e.target.value }))}
                                placeholder={field.placeholder}
                                className={`${INPUT_SM_CLASS} font-mono`}
                              />
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}

                  {/* 3-step interactive OAuth authorization panel */}
                  <div className="rounded-xl border border-sky-500/35 bg-sky-500/5 p-3 space-y-2.5">
                    <div className="space-y-2.5">
                      <div>
                        <div className="font-semibold text-sky-400">交互式浏览器登录授权（无需手动获取 JSON Token）</div>
                        <div className="text-[11px] text-slate-500 dark:text-slate-400 mt-0.5">
                          点击获取授权链接后登录 {preset.label} 账号，再将浏览器跳转地址粘贴回来即可自动完成配置。
                        </div>
                      </div>
                      {!oauthFlow && (
                        <div className="flex flex-wrap items-center justify-end gap-2 pt-0.5">
                          <button
                            type="button"
                            disabled={oauthStarting}
                            onClick={() => void handleStartOAuthFlow()}
                            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                          >
                            {oauthStarting ? (
                              <Loader2 className="w-3.5 h-3.5 animate-spin" />
                            ) : (
                              <KeyRound className="w-3.5 h-3.5" />
                            )}
                            <span>{oauthStarting ? '正在生成链接...' : '第 1 步：获取官方登录授权链接'}</span>
                          </button>
                        </div>
                      )}
                    </div>

                    {oauthFlow && (
                      <div className="space-y-3 pt-1 border-t border-sky-500/20">
                        {/* Step 2: Open Auth URL */}
                        <div className="space-y-2">
                          <div className="text-[11px] font-semibold text-slate-700 dark:text-slate-200">
                            第 2 步：在浏览器中打开官方授权页并登录允许访问
                          </div>
                          <p className="text-[11px] text-slate-500 dark:text-slate-400 leading-relaxed">
                            授权确认后浏览器会跳转到一个无法打开的{' '}
                            <code className="font-mono text-amber-400">http://127.0.0.1:53682/?code=...</code>{' '}
                            页面——<strong>这属于正常现象</strong>！请直接全选复制浏览器地址栏中的整串网址。
                          </p>
                          <div className="flex flex-wrap items-center justify-end gap-2 pt-0.5">
                            <button
                              type="button"
                              disabled={oauthStarting}
                              onClick={() => void handleStartOAuthFlow()}
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl border border-sky-500/35 text-sky-400 hover:bg-sky-500/10 cursor-pointer disabled:opacity-50"
                            >
                              <RefreshCw className={`w-3 h-3 ${oauthStarting ? 'animate-spin' : ''}`} /> 重新获取
                            </button>
                            <button
                              type="button"
                              onClick={() => void handleCopy(oauthFlow.auth_url, '官方授权链接')}
                              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                            >
                              <Copy className="w-3.5 h-3.5" /> 复制链接
                            </button>
                            <button
                              type="button"
                              onClick={() => window.open(oauthFlow.auth_url, '_blank', 'noopener,noreferrer')}
                              className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer"
                            >
                              <ExternalLink className="w-3.5 h-3.5" /> 打开 {preset.label} 官方授权页
                            </button>
                          </div>
                        </div>

                        {/* Step 3: Paste callback URL */}
                        <div className="space-y-2">
                          <label className="block text-[11px] font-semibold text-slate-700 dark:text-slate-200">
                            第 3 步：粘贴浏览器跳转后的回调网址
                          </label>
                          <div className="flex flex-col sm:flex-row gap-2">
                            <input
                              value={oauthCallbackUrl}
                              onChange={(e) => setOauthCallbackUrl(e.target.value)}
                              placeholder="http://127.0.0.1:53682/?code=4%2F0A...&state=..."
                              spellCheck={false}
                              className={`${INPUT_SM_CLASS} font-mono flex-1`}
                            />
                            <button
                              type="button"
                              disabled={oauthCompleting || !oauthCallbackUrl.trim()}
                              onClick={() => void handleCompleteOAuthFlow()}
                              className="inline-flex items-center justify-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer shrink-0 disabled:opacity-50"
                            >
                              {oauthCompleting ? (
                                <Loader2 className="w-3.5 h-3.5 animate-spin" />
                              ) : (
                                <Wifi className="w-3.5 h-3.5" />
                              )}
                              <span>{oauthCompleting ? '正在授权保存...' : '完成授权并保存测试'}</span>
                            </button>
                          </div>
                          <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-500">
                            <button
                              type="button"
                              disabled={oauthCompleting}
                              onClick={() => void handleCompleteOAuthFlow('')}
                              className="text-sky-400 hover:underline cursor-pointer disabled:opacity-50"
                            >
                              如果当前电脑就是算力节点本身（页面显示 Success!），点此直接完成保存
                            </button>
                            <button
                              type="button"
                              onClick={() => cancelActiveOAuth()}
                              className="ml-auto shrink-0 text-slate-400 hover:text-slate-200 cursor-pointer"
                            >
                              取消本次授权
                            </button>
                          </div>
                        </div>
                      </div>
                    )}
                  </div>

                  {editingOriginalName && fieldValues.token && (
                    <div className="flex items-center justify-end">
                      <button
                        type="button"
                        disabled={saving}
                        onClick={() => void handleSubmitAdd(true)}
                        className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer disabled:opacity-50"
                      >
                        {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Wifi className="w-3.5 h-3.5 text-emerald-500" />}
                        <span>仅保存参数修改（保留现有授权）</span>
                      </button>
                    </div>
                  )}

                  {tokenField && (
                    <div className="pt-1">
                      <button
                        type="button"
                        onClick={() => setShowManualTokenPaste((v) => !v)}
                        className="inline-flex items-center gap-1 text-[11px] text-slate-500 hover:text-slate-300 cursor-pointer"
                      >
                        {showManualTokenPaste ? <ChevronDown className="w-3 h-3" /> : <ChevronRight className="w-3 h-3" />}
                        已有现成 Token JSON？点此手动粘贴
                      </button>
                      {showManualTokenPaste && (
                        <div className="mt-2 space-y-2">
                          <textarea
                            rows={3}
                            value={fieldValues.token || ''}
                            onChange={(e) => setFieldValues((prev) => ({ ...prev, token: e.target.value }))}
                            placeholder={tokenField.placeholder}
                            spellCheck={false}
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-950 text-slate-100 p-2.5 font-mono text-[11px]"
                          />
                          <div className="flex justify-end gap-2">
                            <button
                              type="button"
                              disabled={saving}
                              onClick={() => void handleSubmitAdd(false)}
                              className="px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs cursor-pointer disabled:opacity-50"
                            >
                              保存 Token 到节点
                            </button>
                            <button
                              type="button"
                              disabled={saving}
                              onClick={() => void handleSubmitAdd(true)}
                              className="px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
                            >
                              保存并测试连接
                            </button>
                          </div>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              ) : (
                <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => void handleSubmitAdd(false)}
                    className="px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer disabled:opacity-50"
                  >
                    {saving ? '保存中...' : editingOriginalName ? '保存修改到节点' : '保存并同步到节点'}
                  </button>
                  <button
                    type="button"
                    disabled={saving}
                    onClick={() => void handleSubmitAdd(true)}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
                  >
                    {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Wifi className="w-3.5 h-3.5" />}
                    <span>{editingOriginalName ? '保存修改并测试' : '保存并测试连接'}</span>
                  </button>
                </div>
              )}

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
            </div>
          </div>
        )}

        {tab === 'raw' && (
          <div className="space-y-3">
            <div className="space-y-2">
              <span className="block text-[11px] text-slate-500">
                支持粘贴任意 rclone 支持的后端（如 115 / AliYunDrive / Crypt / Union / Google Cloud Storage 等）完整 INI 配置。
              </span>
              <div className="flex flex-wrap items-center justify-end gap-1.5">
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
                className="ml-auto shrink-0 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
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
