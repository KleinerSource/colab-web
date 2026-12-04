import React, { useEffect, useState } from 'react';
import { Cpu, Loader2, Save } from 'lucide-react';
import { api } from '../api/client';
import type { LocalNodeConfig } from '../types';
import { buildProxyConfig, parseProxyConfig, type ProxyDraft } from '../utils/proxy';
import { ProxyConfigFields } from './ProxyConfigFields';
import { useToast } from './Toast';
import { INPUT_SM_CLASS, SELECT_SM_CLASS, SwitchToggle } from './ui/FormControls';
import { Modal } from './ui/Modal';

export const DEFAULT_LOCAL_NODE_FORM: LocalNodeConfig = {
  enabled: true,
  name: 'local-gpu',
  jasna_root: '~/jasna-pipeline',
  work_dir: '~/jasna-work',
  download_dir: '~/jasna-work/inputs',
  output_dir: '~/jasna-work/outputs',
  http_proxy: '',
  https_proxy: '',
  no_proxy: '',
  max_concurrent: 0,
  gpu_index: '',
};

export interface LocalNodeFormProps {
  initialNode?: LocalNodeConfig | null;
  supported?: boolean;
  hostOS?: string;
  showEnabledToggle?: boolean;
  forceEnabledOnSave?: boolean;
  submitLabel?: string;
  cancelLabel?: string;
  onCancel?: () => void;
  onSaved?: (saved: LocalNodeConfig, nodeKey?: string) => void;
}

export const LocalNodeForm: React.FC<LocalNodeFormProps> = ({
  initialNode,
  supported = true,
  hostOS,
  showEnabledToggle = true,
  forceEnabledOnSave = false,
  submitLabel = '保存本机节点配置',
  cancelLabel = '取消',
  onCancel,
  onSaved,
}) => {
  const { pushToast } = useToast();
  const [form, setForm] = useState<LocalNodeConfig>(DEFAULT_LOCAL_NODE_FORM);
  const [proxyDraft, setProxyDraft] = useState<ProxyDraft>(() => parseProxyConfig('', '').draft);
  const [proxyAdvancedOpen, setProxyAdvancedOpen] = useState(false);
  const [proxyValidationErr, setProxyValidationErr] = useState('');
  const [proxyTesting, setProxyTesting] = useState(false);
  const [proxyTestResult, setProxyTestResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [saving, setSaving] = useState(false);

  const applyInitial = (node?: LocalNodeConfig | null) => {
    const merged: LocalNodeConfig = {
      ...DEFAULT_LOCAL_NODE_FORM,
      ...(node || {}),
      name: node?.name?.trim() ? node.name : 'local-gpu',
      work_dir: node?.work_dir || '~/jasna-work',
      jasna_root: node?.jasna_root || '~/jasna-pipeline',
      download_dir: node?.download_dir || '~/jasna-work/inputs',
      output_dir: node?.output_dir || '~/jasna-work/outputs',
      max_concurrent: node?.max_concurrent ?? 0,
      enabled: forceEnabledOnSave ? true : Boolean(node?.enabled),
    };
    setForm(merged);
    const parsed = parseProxyConfig(merged.http_proxy || '', merged.https_proxy || '');
    setProxyDraft(parsed.draft);
    setProxyAdvancedOpen(parsed.shouldOpenAdvanced || Boolean(merged.no_proxy?.trim()));
    setProxyValidationErr('');
    setProxyTestResult(null);
  };

  useEffect(() => {
    if (initialNode) {
      applyInitial(initialNode);
      return;
    }
    let cancelled = false;
    api
      .getLocalNode()
      .then((res) => {
        if (!cancelled) applyInitial(res.node);
      })
      .catch(() => {
        if (!cancelled) applyInitial(null);
      });
    return () => {
      cancelled = true;
    };
  }, [initialNode, forceEnabledOnSave]);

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
    } catch (err) {
      setProxyTestResult({ ok: false, msg: err instanceof Error ? err.message : String(err) });
    } finally {
      setProxyTesting(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const built = buildProxyConfig(proxyDraft);
    if (built.error) {
      setProxyValidationErr(built.error);
      pushToast({ type: 'error', title: '本机代理格式有误', detail: built.error });
      return;
    }
    setSaving(true);
    try {
      const payload: LocalNodeConfig = {
        ...form,
        enabled: forceEnabledOnSave ? true : form.enabled,
        name: form.name.trim() || 'local-gpu',
        work_dir: (form.work_dir || '').trim() || '~/jasna-work',
        jasna_root: (form.jasna_root || '').trim() || '~/jasna-pipeline',
        download_dir: (form.download_dir || '').trim() || '~/jasna-work/inputs',
        output_dir: (form.output_dir || '').trim() || '~/jasna-work/outputs',
        gpu_index: (form.gpu_index || '').trim(),
        max_concurrent: Math.max(0, Math.min(3, Number(form.max_concurrent || 0))),
        http_proxy: built.http_proxy,
        https_proxy: built.https_proxy,
        no_proxy: (form.no_proxy || '').trim(),
      };
      const res = await api.updateLocalNode(payload);
      pushToast({
        type: 'success',
        title: res.node.enabled ? '本机 GPU 节点配置已保存' : '已停用本机 GPU 节点',
      });
      onSaved?.(res.node, res.node_key);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '保存本机节点配置失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <form onSubmit={handleSubmit} className="space-y-4 text-xs">
      {showEnabledToggle && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3">
          <div>
            <div className="text-xs font-medium text-slate-800 dark:text-slate-200">启用本机 Linux GPU 节点</div>
            <div className="text-[11px] text-slate-500 dark:text-slate-400">
              {supported
                ? `宿主机已就绪${hostOS ? ` (${hostOS})` : ''}，直接在宿主机执行 Jasna 推理、文件与终端操作`
                : `仅 Linux 宿主机支持本机 GPU 节点${hostOS ? `（当前 ${hostOS}）` : ''}`}
            </div>
          </div>
          <SwitchToggle
            checked={form.enabled}
            disabled={!supported}
            color="emerald"
            onChange={(next) => setForm((prev) => ({ ...prev, enabled: next }))}
          />
        </div>
      )}

      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
        <div>
          <label className="block text-slate-500 dark:text-slate-400 mb-1">显示名称</label>
          <input
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
            placeholder="local-gpu"
            className={INPUT_SM_CLASS}
          />
        </div>
        <div>
          <label className="block text-slate-500 dark:text-slate-400 mb-1">默认 GPU 索引 (可选)</label>
          <input
            value={form.gpu_index || ''}
            onChange={(e) => setForm({ ...form, gpu_index: e.target.value })}
            placeholder="自动 (如 0 或 0,1)"
            className={`${INPUT_SM_CLASS} font-mono`}
          />
        </div>
        <div>
          <label className="block text-slate-500 dark:text-slate-400 mb-1">手动并行上限</label>
          <select
            value={form.max_concurrent ?? 0}
            onChange={(e) => setForm({ ...form, max_concurrent: Number(e.target.value) })}
            className={SELECT_SM_CLASS}
          >
            <option value={0}>跟随全局默认</option>
            <option value={1}>1 个并发槽位</option>
            <option value={2}>2 个并发槽位</option>
            <option value={3}>3 个并发槽位</option>
          </select>
        </div>
        <div>
          <label className="block text-slate-500 dark:text-slate-400 mb-1">工作目录 (work_dir)</label>
          <input
            value={form.work_dir || ''}
            onChange={(e) => setForm({ ...form, work_dir: e.target.value })}
            placeholder="~/jasna-work"
            className={`${INPUT_SM_CLASS} font-mono`}
          />
        </div>
        <div>
          <label className="block text-slate-500 dark:text-slate-400 mb-1">Jasna 安装目录 (jasna_root)</label>
          <input
            value={form.jasna_root || ''}
            onChange={(e) => setForm({ ...form, jasna_root: e.target.value })}
            placeholder="~/jasna-pipeline"
            className={`${INPUT_SM_CLASS} font-mono`}
          />
        </div>
        <div>
          <label className="block text-slate-500 dark:text-slate-400 mb-1">下载输入目录 (download_dir)</label>
          <input
            value={form.download_dir || ''}
            onChange={(e) => setForm({ ...form, download_dir: e.target.value })}
            placeholder="~/jasna-work/inputs"
            className={`${INPUT_SM_CLASS} font-mono`}
          />
        </div>
        <div className="sm:col-span-2 lg:col-span-3">
          <label className="block text-slate-500 dark:text-slate-400 mb-1">成品输出目录 (output_dir，由节点控制)</label>
          <input
            value={form.output_dir || ''}
            onChange={(e) => setForm({ ...form, output_dir: e.target.value })}
            placeholder="~/jasna-work/outputs"
            className={`${INPUT_SM_CLASS} font-mono`}
          />
        </div>
      </div>

      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5">
        <ProxyConfigFields
          draft={proxyDraft}
          onDraftChange={setProxyDraft}
          noProxy={form.no_proxy || ''}
          onNoProxyChange={(v) => setForm((prev) => ({ ...prev, no_proxy: v }))}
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
          noneDescription="留空将继承系统设置中的全局代理或直连环境变量。"
          onTest={handleTestProxy}
          testing={proxyTesting}
        />
      </div>

      <div className="flex flex-wrap items-center justify-end gap-2 pt-1">
        {onCancel && (
          <button
            type="button"
            onClick={onCancel}
            className="px-4 py-2 rounded-xl border border-slate-300 dark:border-slate-700 text-xs text-slate-700 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            {cancelLabel}
          </button>
        )}
        <button
          type="submit"
          disabled={saving || (!supported && form.enabled)}
          className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
        >
          {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
          {submitLabel}
        </button>
      </div>
    </form>
  );
};

export interface LocalNodeModalProps {
  open: boolean;
  initialNode?: LocalNodeConfig | null;
  supported?: boolean;
  hostOS?: string;
  onClose: () => void;
  onSaved?: (saved: LocalNodeConfig) => void;
}

export const LocalNodeModal: React.FC<LocalNodeModalProps> = ({
  open,
  initialNode,
  supported = true,
  hostOS,
  onClose,
  onSaved,
}) => {
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="配置本机 Linux GPU 节点 (local::host)"
      subtitle="配置宿主机工作目录、Jasna 路径、GPU 索引与独立出口代理"
      icon={<Cpu className="w-5 h-5 text-emerald-500" />}
      maxWidth="2xl"
    >
      <LocalNodeForm
        initialNode={initialNode}
        supported={supported}
        hostOS={hostOS}
        showEnabledToggle={true}
        onCancel={onClose}
        onSaved={(saved) => {
          onSaved?.(saved);
          onClose();
        }}
      />
    </Modal>
  );
};
