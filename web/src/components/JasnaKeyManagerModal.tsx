import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  Edit3,
  Eye,
  EyeOff,
  KeyRound,
  Layers,
  Link2,
  Loader2,
  Plus,
  Power,
  RefreshCw,
  Trash2,
  X,
  Zap,
} from 'lucide-react';
import { api } from '../api/client';
import type {
  BatchActivateJasnaKeysResponse,
  CreateJasnaKeyInput,
  JasnaKeyStatus,
  JasnaKeysSnapshot,
  NodeScheduleCandidate,
} from '../types';
import { useToast } from './Toast';
import { useConfirm } from './ui/ConfirmDialog';
import { Modal } from './ui/Modal';

interface JasnaKeyManagerModalProps {
  open: boolean;
  keysSnapshot: JasnaKeysSnapshot | null;
  nodes: NodeScheduleCandidate[];
  onClose: () => void;
  onKeysChange?: (snap: JasnaKeysSnapshot) => void;
  onRefreshNodes?: () => void;
}

function getKeyStatusMeta(status: string, enabled: boolean): { label: string; badgeClass: string } {
  if (!enabled || status === 'disabled') {
    return {
      label: '已禁用',
      badgeClass: 'border-slate-400/30 bg-slate-500/15 text-slate-500 dark:text-slate-400',
    };
  }
  switch (status) {
    case 'full':
      return {
        label: '已满载',
        badgeClass: 'border-rose-500/35 bg-rose-500/15 text-rose-500 dark:text-rose-400',
      };
    case 'cooldown':
      return {
        label: '设备冷却中',
        badgeClass: 'border-amber-500/35 bg-amber-500/15 text-amber-600 dark:text-amber-400',
      };
    case 'busy':
      return {
        label: '运行中',
        badgeClass: 'border-sky-500/35 bg-sky-500/15 text-sky-600 dark:text-sky-400',
      };
    default:
      return {
        label: '可用',
        badgeClass: 'border-emerald-500/35 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400',
      };
  }
}

function parseBatchKeyLines(raw: string): CreateJasnaKeyInput[] {
  const lines = raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0 && !line.startsWith('#'));

  const parseSlotToken = (tok: string): number | undefined => {
    if (/^[0-3]$/.test(tok.trim())) {
      return Number(tok.trim());
    }
    return undefined;
  };

  return lines.map((line) => {
    const parts = line.split(/[,\t]/).map((p) => p.trim());
    if (parts.length >= 3) {
      const slot = parseSlotToken(parts[parts.length - 1]);
      if (slot !== undefined && parts[1]) {
        return { name: parts[0], license_code: parts[1], max_slots: slot };
      }
    }
    if (parts.length === 2) {
      const slot = parseSlotToken(parts[1]);
      if (slot !== undefined && parts[0]) {
        return { license_code: parts[0], max_slots: slot };
      }
      if (parts[1]) {
        return { name: parts[0], license_code: parts[1] };
      }
    }
    return { license_code: line };
  });
}

function formatCooldownShort(iso?: string): string {
  if (!iso) return '';
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return '';
  const diffMin = Math.max(1, Math.ceil((ts - Date.now()) / 60000));
  return `剩余 ${diffMin} 分钟冷却`;
}

export const JasnaKeyManagerModal: React.FC<JasnaKeyManagerModalProps> = ({
  open,
  keysSnapshot,
  nodes,
  onClose,
  onKeysChange,
  onRefreshNodes,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();

  const [loading, setLoading] = useState(false);
  const [addTab, setAddTab] = useState<'none' | 'single' | 'batch'>('none');

  // Single add form
  const [newName, setNewName] = useState('');
  const [newCode, setNewCode] = useState('');
  const [newNotes, setNewNotes] = useState('');
  const [newMaxSlots, setNewMaxSlots] = useState<number>(3);
  const [showNewCode, setShowNewCode] = useState(false);
  const [savingSingle, setSavingSingle] = useState(false);

  // Batch import form
  const [batchText, setBatchText] = useState('');
  const [importingBatch, setImportingBatch] = useState(false);
  const [batchSummary, setBatchSummary] = useState<{
    created: number;
    duplicates: number;
    invalid: number;
  } | null>(null);

  // Inline key edit
  const [editingKeyId, setEditingKeyId] = useState<string | null>(null);
  const [editName, setEditName] = useState('');
  const [editNotes, setEditNotes] = useState('');
  const [editCode, setEditCode] = useState('');
  const [editMaxSlots, setEditMaxSlots] = useState<number>(3);
  const [savingEditId, setSavingEditId] = useState<string | null>(null);

  // Per-key quick bind & busy states
  const [bindExpandKeyId, setBindExpandKeyId] = useState<string | null>(null);
  const [bindTargetByKey, setBindTargetByKey] = useState<Record<string, string>>({});
  const [bindingKeyId, setBindingKeyId] = useState<string | null>(null);
  const [busyKeyActionId, setBusyKeyActionId] = useState<string | null>(null);
  const [unbindingPair, setUnbindingPair] = useState<string | null>(null);

  // One-click batch activate preview/execute
  const [batchPreview, setBatchPreview] = useState<BatchActivateJasnaKeysResponse | null>(null);
  const [previewingBatchActivate, setPreviewingBatchActivate] = useState(false);
  const [runningBatchActivate, setRunningBatchActivate] = useState(false);

  const refreshKeys = async () => {
    setLoading(true);
    try {
      const snap = await api.listJasnaKeys();
      onKeysChange?.(snap);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '加载 Key 列表失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (!open) {
      setBatchPreview(null);
      setEditingKeyId(null);
      setBindExpandKeyId(null);
      return;
    }
    void refreshKeys();
  }, [open]);

  const unactivatedInstalledNodes = useMemo(
    () => nodes.filter((n) => n.online && n.jasna_installed && !n.activated),
    [nodes]
  );

  const keys = keysSnapshot?.keys || [];
  const summary = keysSnapshot?.summary || {
    total_keys: 0,
    enabled_keys: 0,
    total_process_capacity: 0,
    active_processes: 0,
    free_process_slots: 0,
    total_device_capacity: 0,
    active_devices: 0,
    free_device_slots: 0,
    unactivated_online_nodes: unactivatedInstalledNodes.length,
  };

  const handleAddSingle = async (e: React.FormEvent) => {
    e.preventDefault();
    const code = newCode.trim();
    if (!code) {
      pushToast({ type: 'error', title: '请输入 Jasna 激活码' });
      return;
    }
    setSavingSingle(true);
    try {
      const res = await api.createJasnaKey({
        name: newName.trim() || undefined,
        license_code: code,
        max_slots: newMaxSlots,
        notes: newNotes.trim() || undefined,
      });
      if (res.snapshot) {
        onKeysChange?.(res.snapshot);
      }
      setNewName('');
      setNewCode('');
      setNewNotes('');
      setNewMaxSlots(3);
      setAddTab('none');
      pushToast({
        type: 'success',
        title: `已添加 Jasna Key「${res.key?.name || '新 Key'}」`,
        detail: res.key?.masked_code,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '添加 Jasna Key 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSavingSingle(false);
    }
  };

  const handleBatchImport = async (e: React.FormEvent) => {
    e.preventDefault();
    const items = parseBatchKeyLines(batchText);
    if (items.length === 0) {
      pushToast({ type: 'error', title: '请至少输入一行激活码' });
      return;
    }
    setImportingBatch(true);
    try {
      const res = await api.batchCreateJasnaKeys(items);
      if (res.snapshot) {
        onKeysChange?.(res.snapshot);
      }
      setBatchSummary({
        created: res.created,
        duplicates: res.duplicates,
        invalid: res.invalid,
      });
      if (res.created > 0) {
        setBatchText('');
      }
      pushToast({
        type: res.created > 0 ? 'success' : 'info',
        title: `批量导入完成：新增 ${res.created}，重复跳过 ${res.duplicates}，无效 ${res.invalid}`,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '批量导入失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setImportingBatch(false);
    }
  };

  const handleToggleEnabled = async (k: JasnaKeyStatus) => {
    setBusyKeyActionId(k.id);
    try {
      const res = await api.updateJasnaKey(k.id, { enabled: !k.enabled });
      if (res.snapshot) onKeysChange?.(res.snapshot);
      pushToast({
        type: 'info',
        title: `Key「${k.name}」已${!k.enabled ? '启用' : '禁用'}`,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '切换 Key 状态失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyKeyActionId(null);
    }
  };

  const startEditKey = (k: JasnaKeyStatus) => {
    setEditingKeyId(k.id);
    setEditName(k.name);
    setEditNotes(k.notes || '');
    setEditCode('');
    setEditMaxSlots(k.max_slots ?? 3);
  };

  const handleSaveEdit = async (k: JasnaKeyStatus) => {
    const trimmedName = editName.trim();
    if (!trimmedName) {
      pushToast({ type: 'error', title: 'Key 名称不能为空' });
      return;
    }
    setSavingEditId(k.id);
    try {
      const res = await api.updateJasnaKey(k.id, {
        name: trimmedName,
        notes: editNotes.trim(),
        max_slots: editMaxSlots,
        ...(editCode.trim() ? { license_code: editCode.trim() } : {}),
      });
      if (res.snapshot) onKeysChange?.(res.snapshot);
      setEditingKeyId(null);
      setEditCode('');
      pushToast({ type: 'success', title: `已更新 Key「${trimmedName}」` });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '更新 Key 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSavingEditId(null);
    }
  };

  const handleQuickMaxSlotsChange = async (k: JasnaKeyStatus, nextMaxSlots: number) => {
    setBusyKeyActionId(k.id);
    try {
      const res = await api.updateJasnaKey(k.id, { max_slots: nextMaxSlots });
      if (res.snapshot) onKeysChange?.(res.snapshot);
      pushToast({
        type: 'info',
        title: `Key「${k.name}」可用配额已设为 ${nextMaxSlots}/3`,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '更新可用次数失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyKeyActionId(null);
    }
  };

  const handleDeleteKey = async (k: JasnaKeyStatus) => {
    if (k.active_processes > 0 || k.in_flight_slots > 0) {
      pushToast({
        type: 'error',
        title: '无法删除运行中的 Key',
        detail: '请等待该 Key 上的 Jasna 进程或调度任务完成后再删除',
      });
      return;
    }
    const ok = await confirm({
      title: `确认删除 Key「${k.name}」？`,
      description: `将从 Key 管理器移除 ${k.masked_code}${
        k.nodes.length > 0 ? `（当前关联 ${k.nodes.length} 台节点记录）` : ''
      }，删除后需重新添加才可再次分配。`,
      confirmLabel: '确认删除',
      cancelLabel: '取消',
      tone: 'danger',
    });
    if (!ok) return;
    setBusyKeyActionId(k.id);
    try {
      const res = await api.deleteJasnaKey(k.id);
      if (res.snapshot) onKeysChange?.(res.snapshot);
      pushToast({ type: 'info', title: `已删除 Key「${k.name}」` });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '删除 Key 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusyKeyActionId(null);
    }
  };

  const handleUnbindNode = async (keyId: string, nodeKey: string, nodeName: string) => {
    const pair = `${keyId}::${nodeKey}`;
    setUnbindingPair(pair);
    try {
      const res = await api.deactivateNodeJasnaKey(nodeKey, keyId);
      if (res.snapshot) onKeysChange?.(res.snapshot);
      onRefreshNodes?.();
      pushToast({
        type: 'info',
        title: `已从节点「${nodeName || nodeKey}」解绑 Key`,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '解绑 Key 失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setUnbindingPair(null);
    }
  };

  const handleQuickBindNode = async (k: JasnaKeyStatus, nodeKey: string) => {
    if (!nodeKey) return;
    setBindingKeyId(k.id);
    try {
      await api.jasnaActivate(nodeKey, { key_id: k.id });
      const snap = await api.listJasnaKeys();
      onKeysChange?.(snap);
      onRefreshNodes?.();
      setBindTargetByKey((prev) => ({ ...prev, [k.id]: '' }));
      setBindExpandKeyId(null);
      pushToast({
        type: 'success',
        title: `Key「${k.name}」已激活绑定到节点`,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '节点激活绑定失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBindingKeyId(null);
    }
  };

  const handlePreviewBatchActivate = async () => {
    const targetKeys = unactivatedInstalledNodes.map((n) => n.node_key);
    if (targetKeys.length === 0) {
      pushToast({
        type: 'info',
        title: '暂无未激活的在线已部署节点',
      });
      return;
    }
    setPreviewingBatchActivate(true);
    try {
      const resp = await api.batchActivateJasnaKeys({
        nodes: targetKeys,
        dry_run: true,
      });
      setBatchPreview(resp);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '生成批量激活方案失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setPreviewingBatchActivate(false);
    }
  };

  const handleExecuteBatchActivate = async () => {
    const targetKeys = (batchPreview?.plan || [])
      .filter((p) => p.action === 'activate')
      .map((p) => p.node_key);
    if (targetKeys.length === 0) {
      setBatchPreview(null);
      return;
    }
    const assignments: Record<string, string> = {};
    for (const p of batchPreview?.plan || []) {
      if (p.action === 'activate' && p.key_id) {
        assignments[p.node_key] = p.key_id;
      }
    }
    setRunningBatchActivate(true);
    try {
      const resp = await api.batchActivateJasnaKeys({
        nodes: targetKeys,
        assignments,
      });
      if (resp.snapshot) onKeysChange?.(resp.snapshot);
      onRefreshNodes?.();
      setBatchPreview(null);
      pushToast({
        type: resp.failed === 0 ? 'success' : resp.activated > 0 ? 'info' : 'error',
        title: `批量激活完成：成功 ${resp.activated}，跳过 ${resp.skipped}，失败 ${resp.failed}`,
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '批量激活执行失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setRunningBatchActivate(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      maxWidth="4xl"
      icon={<KeyRound className="w-4 h-4 text-amber-500" />}
      title="Jasna Key 池管理中心"
      subtitle="每个 Key 上限 3 进程 / 3 独立设备，可按外部占用单独调整剩余可用次数。"
      headerExtra={
        <button
          type="button"
          onClick={() => void refreshKeys()}
          disabled={loading}
          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-xs text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-40"
        >
          <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
          刷新
        </button>
      }
      bodyClassName="p-3 sm:p-4 space-y-2.5"
      footer={
        <div className="flex justify-end">
          <button
            type="button"
            onClick={onClose}
            className="px-4 py-1.5 rounded-xl bg-slate-900 dark:bg-slate-100 text-white dark:text-slate-900 text-xs font-semibold cursor-pointer"
          >
            完成
          </button>
        </div>
      }
    >
      {/* Compact Summary + Action Toolbar */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs">
        <div className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-[11px] font-mono tabular-nums">
          <span className="text-slate-600 dark:text-slate-300">
            <span className="font-sans text-slate-400 mr-1">启用</span>
            <strong className="text-slate-900 dark:text-slate-100">{summary.enabled_keys}</strong>/{summary.total_keys}
          </span>
          <span className="text-slate-600 dark:text-slate-300">
            <span className="font-sans text-slate-400 mr-1">进程</span>
            <strong className="text-emerald-600 dark:text-emerald-400">{summary.active_processes}</strong>/{summary.total_process_capacity}
            <span className="text-slate-400 ml-0.5">(余{summary.free_process_slots})</span>
          </span>
          <span className="text-slate-600 dark:text-slate-300">
            <span className="font-sans text-slate-400 mr-1">设备</span>
            <strong className="text-sky-600 dark:text-sky-400">{summary.active_devices}</strong>/{summary.total_device_capacity}
            <span className="text-slate-400 ml-0.5">(余{summary.free_device_slots})</span>
          </span>
          <span className="text-slate-600 dark:text-slate-300">
            <span className="font-sans text-slate-400 mr-1">未激活在线</span>
            <strong className={summary.unactivated_online_nodes > 0 ? 'text-amber-500' : 'text-slate-400'}>
              {summary.unactivated_online_nodes}
            </strong>
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-1.5 ml-auto">
          <button
            type="button"
            onClick={() => setAddTab((t) => (t === 'single' ? 'none' : 'single'))}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-lg font-semibold cursor-pointer transition-colors ${
              addTab === 'single'
                ? 'bg-emerald-600 text-white'
                : 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border border-emerald-500/30 hover:bg-emerald-500/25'
            }`}
          >
            <Plus className="w-3 h-3" />
            添加
          </button>

          <button
            type="button"
            onClick={() => {
              setBatchSummary(null);
              setAddTab((t) => (t === 'batch' ? 'none' : 'batch'));
            }}
            className={`inline-flex items-center gap-1 px-2.5 py-1 rounded-lg font-semibold cursor-pointer transition-colors ${
              addTab === 'batch'
                ? 'bg-sky-600 text-white'
                : 'bg-sky-500/15 text-sky-600 dark:text-sky-400 border border-sky-500/30 hover:bg-sky-500/25'
            }`}
          >
            <Layers className="w-3 h-3" />
            批量导入
          </button>

          <button
            type="button"
            disabled={previewingBatchActivate || unactivatedInstalledNodes.length === 0}
            onClick={() => void handlePreviewBatchActivate()}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg font-semibold border border-amber-500/35 bg-amber-500/15 text-amber-700 dark:text-amber-300 hover:bg-amber-500/25 cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
          >
            {previewingBatchActivate ? (
              <Loader2 className="w-3 h-3 animate-spin" />
            ) : (
              <Zap className="w-3 h-3" />
            )}
            一键激活 ({unactivatedInstalledNodes.length})
          </button>
        </div>
      </div>

      {/* Single Add Panel */}
      {addTab === 'single' && (
        <form
          onSubmit={handleAddSingle}
          className="rounded-xl border border-emerald-500/30 bg-emerald-500/5 p-2.5 space-y-2 text-xs"
        >
          <div className="grid grid-cols-1 sm:grid-cols-4 gap-2">
            <input
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="Key 名称 (可选)"
              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5"
            />
            <div className="relative">
              <input
                type={showNewCode ? 'text' : 'password'}
                value={newCode}
                onChange={(e) => setNewCode(e.target.value)}
                placeholder="Jasna 激活码 *"
                className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 pr-8 font-mono"
              />
              <button
                type="button"
                onClick={() => setShowNewCode((v) => !v)}
                className="absolute right-2 top-1/2 -translate-y-1/2 text-slate-400 hover:text-slate-600 cursor-pointer"
              >
                {showNewCode ? <EyeOff className="w-3.5 h-3.5" /> : <Eye className="w-3.5 h-3.5" />}
              </button>
            </div>
            <select
              value={newMaxSlots}
              onChange={(e) => setNewMaxSlots(Number(e.target.value))}
              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2 py-1.5 font-mono"
            >
              <option value={3}>可用 3/3 次 (全新)</option>
              <option value={2}>可用 2/3 次 (外部占 1)</option>
              <option value={1}>可用 1/3 次 (外部占 2)</option>
              <option value={0}>可用 0/3 次 (外部已满)</option>
            </select>
            <input
              value={newNotes}
              onChange={(e) => setNewNotes(e.target.value)}
              placeholder="备注 (可选)"
              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5"
            />
          </div>
          <div className="flex justify-end gap-1.5">
            <button
              type="button"
              onClick={() => setAddTab('none')}
              className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={savingSingle || !newCode.trim()}
              className="inline-flex items-center gap-1 px-3 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-semibold cursor-pointer disabled:opacity-40"
            >
              {savingSingle && <Loader2 className="w-3 h-3 animate-spin" />}
              保存 Key
            </button>
          </div>
        </form>
      )}

      {/* Batch Import Panel */}
      {addTab === 'batch' && (
        <form
          onSubmit={handleBatchImport}
          className="rounded-xl border border-sky-500/30 bg-sky-500/5 p-2.5 space-y-2 text-xs"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="font-semibold text-sky-700 dark:text-sky-300 text-[11px]">
              批量导入（支持 <code className="font-mono">激活码</code>、<code className="font-mono">名称,激活码</code> 或 <code className="font-mono">名称,激活码,2</code>）
            </div>
            {batchSummary && (
              <span className="text-[11px] font-mono text-sky-600 dark:text-sky-300">
                新增 {batchSummary.created} · 重复 {batchSummary.duplicates} · 无效 {batchSummary.invalid}
              </span>
            )}
          </div>
          <textarea
            rows={3}
            value={batchText}
            onChange={(e) => setBatchText(e.target.value)}
            placeholder={'主卡A,JASNA-XXXX-1111,2\nJASNA-YYYY-2222'}
            spellCheck={false}
            className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 p-2 font-mono text-xs"
          />
          <div className="flex justify-end gap-1.5">
            <button
              type="button"
              onClick={() => setAddTab('none')}
              className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 cursor-pointer"
            >
              关闭
            </button>
            <button
              type="submit"
              disabled={importingBatch || !batchText.trim()}
              className="inline-flex items-center gap-1 px-3 py-1 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer disabled:opacity-40"
            >
              {importingBatch && <Loader2 className="w-3 h-3 animate-spin" />}
              执行批量导入
            </button>
          </div>
        </form>
      )}

      {/* Dry-run Batch Activation Preview */}
      {batchPreview && (
        <div className="rounded-xl border border-amber-500/35 bg-amber-500/5 p-2.5 space-y-2 text-xs">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="font-semibold text-amber-700 dark:text-amber-300 flex items-center gap-1.5">
              <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
              批量激活预演（{batchPreview.plan?.filter((p) => p.action === 'activate').length || 0}/
              {batchPreview.plan?.length || 0} 台可分配）
            </div>
            <div className="flex items-center gap-1.5">
              <button
                type="button"
                onClick={() => setBatchPreview(null)}
                className="px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                disabled={
                  runningBatchActivate ||
                  !(batchPreview.plan || []).some((p) => p.action === 'activate')
                }
                onClick={() => void handleExecuteBatchActivate()}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-40"
              >
                {runningBatchActivate && <Loader2 className="w-3 h-3 animate-spin" />}
                确认批量激活
              </button>
            </div>
          </div>
          <div className="max-h-36 overflow-y-auto divide-y divide-amber-500/15 rounded-lg border border-amber-500/20 bg-white/60 dark:bg-slate-950/60">
            {(batchPreview.plan || []).map((item) => (
              <div
                key={item.node_key}
                className="px-2.5 py-1 flex items-center justify-between gap-2 text-[11px]"
              >
                <span className="font-medium text-slate-800 dark:text-slate-200 truncate">
                  {item.node_name || item.node_key}
                </span>
                {item.action === 'activate' ? (
                  <span className="inline-flex items-center gap-1 text-emerald-600 dark:text-emerald-400 font-mono shrink-0">
                    <CheckCircle2 className="w-3 h-3" />
                    分配「{item.key_name || item.key_id}」
                  </span>
                ) : (
                  <span className="text-rose-500 dark:text-rose-400 truncate">
                    跳过：{item.reason || '配额不足'}
                  </span>
                )}
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Compact Key List */}
      {keys.length === 0 ? (
        <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-700 py-6 px-4 text-center text-xs text-slate-500 dark:text-slate-400 space-y-1">
          <div className="font-semibold text-slate-700 dark:text-slate-200">暂无托管 Jasna Key</div>
          <p className="text-[11px]">点击上方「添加」或「批量导入」，支持按外部占用设置每个 Key 的剩余可用次数。</p>
        </div>
      ) : (
        <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/50 dark:bg-slate-950/50 divide-y divide-slate-200/80 dark:divide-slate-800/80">
          {keys.map((k) => {
            const stMeta = getKeyStatusMeta(k.status, k.enabled);
            const maxSlots = k.max_slots ?? 3;
            const externalUsed = k.external_used_slots ?? Math.max(0, 3 - maxSlots);
            const procPct =
              maxSlots > 0
                ? Math.min(100, Math.round((k.active_processes / maxSlots) * 100))
                : 100;
            const devPct =
              maxSlots > 0
                ? Math.min(100, Math.round((k.active_devices / maxSlots) * 100))
                : 100;
            const isEditing = editingKeyId === k.id;
            const isBindExpanded = bindExpandKeyId === k.id;
            const deleteBlocked = k.active_processes > 0 || k.in_flight_slots > 0;
            const boundSet = new Set(k.nodes.map((u) => u.node_key));
            const candidateBindNodes = nodes.filter(
              (n) => n.online && n.jasna_installed && !boundSet.has(n.node_key)
            );
            const canQuickBind = k.enabled && k.free_device_slots > 0 && candidateBindNodes.length > 0;
            const selectedBindTarget = bindTargetByKey[k.id] || '';
            const statusDotClass = !k.enabled
              ? 'bg-slate-400'
              : k.status === 'full'
              ? 'bg-rose-500'
              : k.status === 'cooldown'
              ? 'bg-amber-500'
              : k.status === 'busy'
              ? 'bg-sky-500'
              : 'bg-emerald-500';

            return (
              <div key={k.id} className="px-3 py-2 space-y-1.5 text-xs">
                {/* Compact Primary Line */}
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 min-w-0 flex-1">
                    <span
                      title={stMeta.label}
                      className={`w-2 h-2 rounded-full shrink-0 ${statusDotClass}`}
                    />
                    <span className="font-semibold text-slate-900 dark:text-slate-100 truncate">
                      {k.name}
                    </span>
                    {(!k.enabled || k.status !== 'full') && (
                      <span
                        className={`inline-flex items-center px-1.5 py-0.2 rounded-full border text-[10px] font-medium shrink-0 ${stMeta.badgeClass}`}
                      >
                        {stMeta.label}
                      </span>
                    )}
                    <span className="text-[11px] font-mono text-slate-400 shrink-0">
                      {k.masked_code}
                    </span>
                    {externalUsed > 0 && (
                      <span className="px-1.5 py-0.2 rounded bg-amber-500/15 border border-amber-500/30 text-amber-600 dark:text-amber-300 text-[10px] shrink-0">
                        外占{externalUsed}
                      </span>
                    )}
                    {k.notes && (
                      <span className="text-[11px] text-slate-400 truncate hidden sm:inline">
                        · {k.notes}
                      </span>
                    )}
                  </div>

                  {/* Inline Metrics + Controls */}
                  <div className="flex flex-wrap items-center gap-2 shrink-0 ml-auto">
                    <div className="flex items-center gap-2 text-[11px] font-mono tabular-nums text-slate-600 dark:text-slate-300">
                      <span className="inline-flex items-center gap-1" title="全局并发进程占用">
                        <span className="text-[10px] font-sans text-slate-400">进程</span>
                        <span>
                          {k.active_processes}/{maxSlots}
                          {k.in_flight_slots > 0 && (
                            <span className="text-amber-500">+{k.in_flight_slots}</span>
                          )}
                        </span>
                        <span className="w-7 h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden inline-block">
                          <span
                            className={`block h-full ${
                              k.active_processes >= maxSlots ? 'bg-rose-500' : 'bg-emerald-500'
                            }`}
                            style={{ width: `${procPct}%` }}
                          />
                        </span>
                      </span>
                      <span className="inline-flex items-center gap-1" title="独立绑定设备占用">
                        <span className="text-[10px] font-sans text-slate-400">设备</span>
                        <span>
                          {k.active_devices}/{maxSlots}
                        </span>
                        <span className="w-7 h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden inline-block">
                          <span
                            className={`block h-full ${
                              k.active_devices >= maxSlots ? 'bg-amber-500' : 'bg-sky-500'
                            }`}
                            style={{ width: `${devPct}%` }}
                          />
                        </span>
                      </span>
                    </div>

                    <select
                      value={maxSlots}
                      disabled={busyKeyActionId === k.id}
                      onChange={(e) => void handleQuickMaxSlotsChange(k, Number(e.target.value))}
                      title="设置该 Key 剩余可用次数（扣除已在 Jasna Studio 外激活的设备数）"
                      className="h-6 rounded-md border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-1.5 text-[11px] font-mono text-slate-700 dark:text-slate-200 cursor-pointer disabled:opacity-40"
                    >
                      <option value={3}>额度 3/3</option>
                      <option value={2}>额度 2/3</option>
                      <option value={1}>额度 1/3</option>
                      <option value={0}>额度 0/3</option>
                    </select>

                    {canQuickBind && (
                      <button
                        type="button"
                        onClick={() => setBindExpandKeyId((cur) => (cur === k.id ? null : k.id))}
                        title="绑定到未绑定节点"
                        className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md border text-[11px] cursor-pointer transition-colors ${
                          isBindExpanded
                            ? 'border-amber-500 bg-amber-500/20 text-amber-600 dark:text-amber-300'
                            : 'border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 hover:border-amber-500/50 hover:text-amber-500'
                        }`}
                      >
                        <Link2 className="w-3 h-3" />
                        绑定
                      </button>
                    )}

                    <button
                      type="button"
                      disabled={busyKeyActionId === k.id}
                      onClick={() => void handleToggleEnabled(k)}
                      title={k.enabled ? '禁用该 Key' : '启用该 Key'}
                      className={`p-1 rounded-md border cursor-pointer transition-colors ${
                        k.enabled
                          ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/20'
                          : 'border-slate-300 dark:border-slate-700 text-slate-400 hover:text-slate-700 dark:hover:text-slate-200'
                      }`}
                    >
                      <Power className="w-3 h-3" />
                    </button>

                    <button
                      type="button"
                      onClick={() => (isEditing ? setEditingKeyId(null) : startEditKey(k))}
                      title="编辑 Key 信息"
                      className={`p-1 rounded-md border cursor-pointer ${
                        isEditing
                          ? 'border-sky-500 bg-sky-500/15 text-sky-500'
                          : 'border-slate-300 dark:border-slate-700 text-slate-500 hover:text-slate-800 dark:hover:text-slate-200'
                      }`}
                    >
                      <Edit3 className="w-3 h-3" />
                    </button>

                    <button
                      type="button"
                      disabled={deleteBlocked || busyKeyActionId === k.id}
                      onClick={() => void handleDeleteKey(k)}
                      title={
                        deleteBlocked
                          ? '仍有运行中进程或调度中的任务，暂不可删除'
                          : '删除该 Key'
                      }
                      className="p-1 rounded-md border border-rose-500/30 text-rose-500 hover:bg-rose-500/10 cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed"
                    >
                      <Trash2 className="w-3 h-3" />
                    </button>
                  </div>
                </div>

                {/* Bound Node Chips (rendered only when nodes exist) */}
                {k.nodes.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1.5 pl-4">
                    {k.nodes.map((u) => {
                      const pair = `${k.id}::${u.node_key}`;
                      const cdText = formatCooldownShort(u.cooldown_until);
                      return (
                        <span
                          key={u.node_key}
                          className="inline-flex items-center gap-1 rounded-md bg-white dark:bg-slate-900 border border-slate-200 dark:border-slate-800 px-2 py-0.5 text-[11px]"
                        >
                          <span
                            className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                              u.online ? 'bg-emerald-500' : 'bg-slate-400'
                            }`}
                          />
                          <span className="font-medium text-slate-700 dark:text-slate-200 max-w-[140px] truncate">
                            {u.node_name || u.node_key}
                          </span>
                          {u.active_processes > 0 && (
                            <span className="text-emerald-600 dark:text-emerald-400 font-mono text-[10px]">
                              {u.active_processes}进程
                            </span>
                          )}
                          {cdText && (
                            <span className="text-amber-600 dark:text-amber-400 text-[10px]">
                              {cdText}
                            </span>
                          )}
                          {u.activated_at && (
                            <button
                              type="button"
                              disabled={
                                unbindingPair === pair ||
                                u.active_processes > 0 ||
                                u.in_flight_slots > 0
                              }
                              onClick={() =>
                                void handleUnbindNode(k.id, u.node_key, u.node_name || u.node_key)
                              }
                              title={
                                u.active_processes > 0 || u.in_flight_slots > 0
                                  ? '该节点仍有使用此 Key 的运行中任务'
                                  : '从该节点解绑该 Key'
                              }
                              className="text-slate-400 hover:text-rose-500 cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed ml-0.5"
                            >
                              <X className="w-3 h-3" />
                            </button>
                          )}
                        </span>
                      );
                    })}
                  </div>
                )}

                {/* Collapsible Quick Bind Strip */}
                {canQuickBind && isBindExpanded && (
                  <div className="flex items-center gap-1.5 pl-4 pt-0.5">
                    <select
                      value={selectedBindTarget}
                      onChange={(e) =>
                        setBindTargetByKey((prev) => ({ ...prev, [k.id]: e.target.value }))
                      }
                      className="flex-1 min-w-0 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2 py-1 text-[11px]"
                    >
                      <option value="">选择在线节点进行激活绑定...</option>
                      {candidateBindNodes.map((n) => (
                        <option key={n.node_key} value={n.node_key}>
                          {n.name} ({n.activated ? '追加绑定多卡Key' : '未激活'})
                        </option>
                      ))}
                    </select>
                    <button
                      type="button"
                      disabled={!selectedBindTarget || bindingKeyId === k.id}
                      onClick={() => void handleQuickBindNode(k, selectedBindTarget)}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold text-[11px] cursor-pointer disabled:opacity-40 shrink-0"
                    >
                      {bindingKeyId === k.id && <Loader2 className="w-3 h-3 animate-spin" />}
                      确认激活
                    </button>
                    <button
                      type="button"
                      onClick={() => setBindExpandKeyId(null)}
                      className="px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-[11px] text-slate-500 cursor-pointer shrink-0"
                    >
                      取消
                    </button>
                  </div>
                )}

                {/* Collapsible Inline Edit Form */}
                {isEditing && (
                  <div className="ml-4 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 p-2 space-y-1.5">
                    <div className="grid grid-cols-1 sm:grid-cols-4 gap-1.5">
                      <input
                        value={editName}
                        onChange={(e) => setEditName(e.target.value)}
                        placeholder="Key 名称"
                        className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1 text-xs"
                      />
                      <select
                        value={editMaxSlots}
                        onChange={(e) => setEditMaxSlots(Number(e.target.value))}
                        className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1 text-xs font-mono"
                      >
                        <option value={3}>可用 3/3 次</option>
                        <option value={2}>可用 2/3 次</option>
                        <option value={1}>可用 1/3 次</option>
                        <option value={0}>可用 0/3 次</option>
                      </select>
                      <input
                        value={editNotes}
                        onChange={(e) => setEditNotes(e.target.value)}
                        placeholder="备注"
                        className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1 text-xs"
                      />
                      <input
                        type="password"
                        value={editCode}
                        onChange={(e) => setEditCode(e.target.value)}
                        placeholder="新激活码 (留空不变)"
                        className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-1 text-xs font-mono"
                      />
                    </div>
                    <div className="flex justify-end gap-1.5">
                      <button
                        type="button"
                        onClick={() => setEditingKeyId(null)}
                        className="px-2 py-0.5 rounded border border-slate-300 dark:border-slate-700 text-[11px] cursor-pointer"
                      >
                        取消
                      </button>
                      <button
                        type="button"
                        disabled={savingEditId === k.id}
                        onClick={() => void handleSaveEdit(k)}
                        className="px-2.5 py-0.5 rounded bg-emerald-600 text-white text-[11px] font-semibold cursor-pointer disabled:opacity-40"
                      >
                        保存修改
                      </button>
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </Modal>
  );
};
