import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowLeft,
  ArrowRight,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Cloud,
  Copy,
  Cpu,
  Film,
  KeyRound,
  Loader2,
  MemoryStick,
  Plus,
  RefreshCw,
  Server,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  TerminalSquare,
  UserPlus,
  X,
} from 'lucide-react';
import { api, subscribeJobStream } from '../api/client';
import { getHardwarePreset } from '../constants/hardware';
import type {
  AccountSummary,
  HealthInfo,
  Job,
  LocalNodeConfig,
  LogLine,
  NavTab,
  SessionInfo,
  UsageInfo,
  WizardSource,
} from '../types';
import {
  AccountBadge,
  getAccountDotClass,
  getSessionKey,
  isAccountReadyForColab,
  isColabSession,
  ProviderBadge,
} from './AccountBadge';
import { AccountAuthForm } from './AddAccountModal';
import { HardwareSelector } from './HardwareSelector';
import { PreflightPanel } from './PreflightPanel';
import { SSHNodeForm } from './SSHNodeModal';
import { useToast } from './Toast';

type WizardStep = 'source' | 'local_config' | 'ssh_config' | 'colab_auth' | 'colab_create' | 'ready';

interface SetupWizardModalProps {
  open: boolean;
  initialSource?: WizardSource | null;
  autoOpened?: boolean;
  health: HealthInfo | null;
  accounts: AccountSummary[];
  defaultAccountId: string;
  sessions: SessionInfo[];
  usage: UsageInfo | null;
  onClose: () => void;
  onDismissAutoPopup?: (dismissed: boolean) => void;
  onRefreshAll: (force?: boolean) => Promise<void> | void;
  onJobsChanged: () => void;
  onNavigate: (tab: NavTab, session?: string) => void;
}

export const SetupWizardModal: React.FC<SetupWizardModalProps> = ({
  open,
  initialSource = null,
  autoOpened = false,
  health,
  accounts,
  defaultAccountId,
  sessions,
  usage,
  onClose,
  onDismissAutoPopup,
  onRefreshAll,
  onJobsChanged,
  onNavigate,
}) => {
  const { pushToast } = useToast();

  const [source, setSource] = useState<WizardSource | null>(initialSource);
  const [step, setStep] = useState<WizardStep>('source');
  const [dontAutoOpen, setDontAutoOpen] = useState(false);

  // Local Linux GPU state
  const [localForm, setLocalForm] = useState<LocalNodeConfig>({
    enabled: true,
    name: '本机 GPU 服务器',
    work_dir: '~/jasna-work',
    jasna_root: '~/jasna-pipeline',
    download_dir: '~/jasna-work/inputs',
    output_dir: '~/jasna-work/outputs',
  });
  const [loadingLocal, setLoadingLocal] = useState(false);
  const [savingLocal, setSavingLocal] = useState(false);

  // Private SSH created state (used in Ready step)
  const [createdSSHId, setCreatedSSHId] = useState('');
  const [createdSSHAuthType, setCreatedSSHAuthType] = useState('');
  const [createdSSHPassword, setCreatedSSHPassword] = useState('');
  const [pushingKey, setPushingKey] = useState(false);

  // Colab Auth step state
  const [enablingColab, setEnablingColab] = useState(false);
  const [checkingHealth, setCheckingHealth] = useState(false);
  const [selectedColabAccId, setSelectedColabAccId] = useState('');
  const [showInlineAuth, setShowInlineAuth] = useState(false);
  const [refreshingAccId, setRefreshingAccId] = useState('');

  // Colab Create step state
  const [colabDevName, setColabDevName] = useState('');
  const [colabHardware, setColabHardware] = useState('T4');
  const [colabHighMem, setColabHighMem] = useState(false);
  const [colabAutoRetry, setColabAutoRetry] = useState(true);
  const [colabRetryInterval, setColabRetryInterval] = useState(15);
  const [colabMaxRetries, setColabMaxRetries] = useState(0);
  const [creatingColab, setCreatingColab] = useState(false);
  const [activeJob, setActiveJob] = useState<Job | null>(null);
  const [jobLogs, setJobLogs] = useState<LogLine[]>([]);
  const jobUnsubRef = useRef<(() => void) | null>(null);

  // Ready step state
  const [readyNodeKey, setReadyNodeKey] = useState('');
  const [readyNodeLabel, setReadyNodeLabel] = useState('');
  const [readyProvider, setReadyProvider] = useState<WizardSource>('ssh');
  const [showPreflight, setShowPreflight] = useState(false);

  const colabEnabled = Boolean(health?.colab_enabled);
  const colabFound = Boolean(health?.colab_found);
  const localSupported = Boolean(health?.local_node_supported);
  const localEnabled = Boolean(health?.local_node_enabled);

  const readyAccounts = useMemo(() => accounts.filter(isAccountReadyForColab), [accounts]);
  const sshSessions = useMemo(() => sessions.filter((s) => s.provider === 'ssh'), [sessions]);
  const colabSessions = useMemo(() => sessions.filter((s) => !s.is_orphan && isColabSession(s)), [sessions]);

  const stopJobStream = () => {
    jobUnsubRef.current?.();
    jobUnsubRef.current = null;
  };

  useEffect(() => {
    return () => stopJobStream();
  }, []);

  // Reset / initialize whenever opened
  useEffect(() => {
    if (!open) {
      stopJobStream();
      return;
    }
    setDontAutoOpen(false);
    setCreatedSSHId('');
    setCreatedSSHAuthType('');
    setCreatedSSHPassword('');
    setActiveJob(null);
    setJobLogs([]);
    setCreatingColab(false);
    setReadyNodeKey('');
    setReadyNodeLabel('');
    setShowPreflight(false);
    setColabDevName('');
    setColabHardware('T4');
    setColabHighMem(false);

    if (initialSource === 'local') {
      setSource('local');
      setStep('local_config');
    } else if (initialSource === 'ssh') {
      setSource('ssh');
      setStep('ssh_config');
    } else if (initialSource === 'colab') {
      setSource('colab');
      setStep('colab_auth');
    } else {
      setSource(null);
      setStep('source');
    }
  }, [open, initialSource]);

  // Keep selectedColabAccId valid
  useEffect(() => {
    if (!open) return;
    if (selectedColabAccId && readyAccounts.some((a) => a.id === selectedColabAccId)) return;
    const def = readyAccounts.find((a) => a.id === defaultAccountId) || readyAccounts[0];
    setSelectedColabAccId(def?.id || '');
  }, [open, readyAccounts, defaultAccountId, selectedColabAccId]);

  // Auto-open inline auth form in Colab Auth step if no ready account exists
  useEffect(() => {
    if (step === 'colab_auth' && colabEnabled && readyAccounts.length === 0) {
      setShowInlineAuth(true);
    }
  }, [step, colabEnabled, readyAccounts.length]);

  // Load local node config when entering local_config step
  useEffect(() => {
    if (!open || step !== 'local_config') return;
    let cancelled = false;
    setLoadingLocal(true);
    api
      .getLocalNode()
      .then((res) => {
        if (!cancelled) {
          setLocalForm({
            ...res.node,
            name: res.node.name || '本机 GPU 服务器',
            work_dir: res.node.work_dir || '~/jasna-work',
            jasna_root: res.node.jasna_root || '~/jasna-pipeline',
            download_dir: res.node.download_dir || '~/jasna-work/inputs',
            output_dir: res.node.output_dir || '~/jasna-work/outputs',
          });
        }
      })
      .catch(() => {
        // fallback defaults
      })
      .finally(() => {
        if (!cancelled) setLoadingLocal(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, step]);

  if (!open) return null;

  const handleClose = () => {
    if (autoOpened && dontAutoOpen) {
      onDismissAutoPopup?.(true);
    }
    stopJobStream();
    onClose();
  };

  const stepMetaList: { id: WizardStep; label: string }[] =
    source === 'colab'
      ? [
          { id: 'source', label: '选择算力来源' },
          { id: 'colab_auth', label: '开启并登录账号' },
          { id: 'colab_create', label: '创建 Colab 设备' },
          { id: 'ready', label: '节点已接入' },
        ]
      : [
          { id: 'source', label: '选择算力来源' },
          { id: source === 'local' ? 'local_config' : 'ssh_config', label: '配置并接入节点' },
          { id: 'ready', label: '节点已接入' },
        ];

  const currentStepIdx = Math.max(0, stepMetaList.findIndex((s) => s.id === step));

  // Handlers: Local Linux GPU
  const handleSaveLocal = async (e: React.FormEvent) => {
    e.preventDefault();
    setSavingLocal(true);
    try {
      const res = await api.updateLocalNode({ ...localForm, enabled: true });
      await onRefreshAll(true);
      pushToast({ type: 'success', title: '本机 Linux GPU 已接入为算力节点' });
      setReadyProvider('local');
      setReadyNodeKey(res.node_key || 'local::host');
      setReadyNodeLabel(res.node.name || '本机 GPU 服务器');
      setStep('ready');
    } catch (err) {
      pushToast({
        type: 'error',
        title: '启用本机节点失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSavingLocal(false);
    }
  };

  const handlePushManagedKeyAfterCreate = async () => {
    if (!createdSSHId) return;
    setPushingKey(true);
    try {
      await api.installSSHNodeKey(createdSSHId, {
        password: createdSSHPassword.trim() || undefined,
        switch_to_managed_key: true,
      });
      setCreatedSSHAuthType('managed_key');
      pushToast({ type: 'success', title: '已推送托管 Ed25519 公钥并切换为密钥免密认证' });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '推送公钥失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setPushingKey(false);
    }
  };

  // Handlers: Colab extension & account
  const handleEnableColabExtension = async () => {
    setEnablingColab(true);
    try {
      const settings = await api.getSettings();
      await api.updateSettings({ ...settings.persisted, colab_enabled: true });
      await onRefreshAll(true);
      pushToast({ type: 'success', title: '已开启 Google Colab 扩展' });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '开启 Colab 扩展失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setEnablingColab(false);
    }
  };

  const handleRecheckHealth = async () => {
    setCheckingHealth(true);
    try {
      await onRefreshAll(true);
    } finally {
      setCheckingHealth(false);
    }
  };

  const handleRefreshAccount = async (id: string) => {
    setRefreshingAccId(id);
    try {
      await api.refreshAccount(id);
      await onRefreshAll(true);
      pushToast({ type: 'success', title: '已完成账号凭据检测' });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '刷新账号状态失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setRefreshingAccId('');
    }
  };

  // Handlers: Create Colab device inside wizard
  const handleCreateColabDevice = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedColabAccId) {
      pushToast({ type: 'error', title: '请先选择或登录一个可用的 Google 账号' });
      return;
    }
    const preset = getHardwarePreset(colabHardware);
    setCreatingColab(true);
    setJobLogs([]);
    stopJobStream();
    try {
      const { job } = await api.createSession({
        account_id: selectedColabAccId,
        name: colabDevName.trim(),
        gpu: preset.gpu,
        tpu: preset.tpu,
        high_mem: preset.singleShape ? false : colabHighMem,
        auto_retry: colabAutoRetry,
        retry_interval_sec: colabRetryInterval,
        max_retries: colabMaxRetries,
      });
      setActiveJob(job);
      onJobsChanged();

      jobUnsubRef.current = subscribeJobStream(
        job.id,
        (line) => {
          setJobLogs((prev) => (prev.some((x) => x.seq === line.seq) ? prev : [...prev, line].slice(-120)));
        },
        async (doneJob) => {
          setActiveJob(doneJob);
          onJobsChanged();
          if (doneJob.status === 'succeeded') {
            await onRefreshAll(true);
            let resolvedKey = doneJob.session || '';
            try {
              const latest = await api.listSessions(true);
              const matched = latest.sessions.find(
                (s) =>
                  !s.is_orphan &&
                  isColabSession(s) &&
                  (s.account_id || 'default') === selectedColabAccId &&
                  (doneJob.session ? s.name === doneJob.session || getSessionKey(s) === doneJob.session : true)
              );
              if (matched) {
                resolvedKey = getSessionKey(matched);
              }
            } catch {
              // ignore lookup failure
            }
            setCreatingColab(false);
            setReadyProvider('colab');
            setReadyNodeKey(resolvedKey);
            setReadyNodeLabel(doneJob.session || doneJob.title);
            setStep('ready');
          } else if (doneJob.status === 'failed' || doneJob.status === 'cancelled') {
            setCreatingColab(false);
          }
        },
        undefined,
        () => {
          api.getJob(job.id).then((d) => setActiveJob(d)).catch(() => {});
        }
      );
    } catch (err) {
      setCreatingColab(false);
      pushToast({
        type: 'error',
        title: '提交创建 Colab 设备失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const selectedColabAccount = accounts.find((a) => a.id === selectedColabAccId);
  const selectedColabBalance =
    usage?.accounts?.find((u) => u.account_id === selectedColabAccId)?.balance ??
    selectedColabAccount?.balance ??
    usage?.balance;
  const colabPreset = getHardwarePreset(colabHardware);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-2 sm:p-4">
      <div className="w-full max-w-3xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden flex flex-col max-h-[92dvh]">
        {/* Header */}
        <div className="px-4 sm:px-6 py-4 border-b border-slate-200 dark:border-slate-800 flex items-center justify-between gap-3 shrink-0">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="p-2 rounded-xl bg-amber-500/15 text-amber-500 shrink-0">
              <Sparkles className="w-5 h-5" />
            </div>
            <div className="min-w-0">
              <h2 className="text-base font-bold text-slate-900 dark:text-slate-100 truncate">
                算力节点创建向导
              </h2>
              <p className="text-xs text-slate-500 dark:text-slate-400 truncate">
                先添加算力节点（本机/SSH 直连，或 Colab 先登账号再建设备），随后即可部署与使用 Jasna
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={handleClose}
            aria-label="关闭向导"
            className="p-1.5 rounded-lg text-slate-400 hover:text-slate-600 dark:hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer shrink-0"
          >
            <X className="w-5 h-5" />
          </button>
        </div>

        {/* Dynamic Stepper */}
        <div className="px-4 sm:px-6 py-2.5 bg-slate-50 dark:bg-slate-950/60 border-b border-slate-200 dark:border-slate-800 shrink-0 overflow-x-auto">
          <div className="flex items-center gap-2 min-w-max text-xs">
            {stepMetaList.map((item, idx) => {
              const active = idx === currentStepIdx;
              const done = idx < currentStepIdx || step === 'ready';
              return (
                <React.Fragment key={item.id}>
                  <div
                    className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full font-medium ${
                      active
                        ? 'bg-amber-500 text-slate-950 font-semibold'
                        : done
                        ? 'bg-emerald-500/15 text-emerald-500'
                        : 'bg-slate-200/70 dark:bg-slate-800 text-slate-500'
                    }`}
                  >
                    <span className="w-4 h-4 rounded-full bg-black/15 flex items-center justify-center text-[10px] font-bold">
                      {done && !active ? '✓' : idx + 1}
                    </span>
                    <span>{item.label}</span>
                  </div>
                  {idx < stepMetaList.length - 1 && (
                    <ArrowRight className="w-3.5 h-3.5 text-slate-400 shrink-0" />
                  )}
                </React.Fragment>
              );
            })}
          </div>
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-4 sm:p-6 space-y-5">
          {/* STEP 1: Choose Source */}
          {step === 'source' && (
            <div className="space-y-4">
              <div className="text-xs text-slate-500 dark:text-slate-400">
                请选择要接入的算力来源。完成后即可在「Jasna 工作室」「文件管理」「实时终端」中使用该节点：
              </div>

              <div className="grid grid-cols-1 md:grid-cols-3 gap-3.5">
                {/* Card 1: Local Linux GPU */}
                <button
                  type="button"
                  disabled={!localSupported}
                  onClick={() => {
                    if (!localSupported) return;
                    setSource('local');
                    if (localEnabled) {
                      setReadyProvider('local');
                      setReadyNodeKey('local::host');
                      setReadyNodeLabel('本机 GPU 服务器');
                      setStep('ready');
                    } else {
                      setStep('local_config');
                    }
                  }}
                  className={`text-left rounded-2xl border p-4 space-y-3 transition-all ${
                    !localSupported
                      ? 'border-slate-200 dark:border-slate-800/70 bg-slate-100/60 dark:bg-slate-950/40 opacity-60 cursor-not-allowed'
                      : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-emerald-500/60 hover:bg-emerald-500/5 cursor-pointer'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="p-2.5 rounded-xl bg-emerald-500/15 text-emerald-500">
                      <Cpu className="w-5 h-5" />
                    </div>
                    <span
                      className={`text-[10px] px-2 py-0.5 rounded-full font-semibold ${
                        !localSupported
                          ? 'bg-slate-200 dark:bg-slate-800 text-slate-500'
                          : localEnabled
                          ? 'bg-emerald-500/20 text-emerald-500'
                          : 'bg-emerald-500/15 text-emerald-500'
                      }`}
                    >
                      {!localSupported ? '仅支持 Linux' : localEnabled ? '已启用 · 直连' : '直连 · 一步接入'}
                    </span>
                  </div>
                  <div>
                    <div className="font-semibold text-sm text-slate-900 dark:text-slate-100">本机 Linux GPU</div>
                    <p className="text-xs text-slate-500 dark:text-slate-400 mt-1 leading-relaxed">
                      {localSupported
                        ? '直接将当前运行服务的 Linux 主机作为算力节点，无需 SSH 隧道，即开即用。'
                        : `当前服务端系统为 ${health?.os || '非 Linux'}，暂不支持本机直连节点，请选择 SSH 服务器或 Google Colab。`}
                    </p>
                  </div>
                  {localSupported && (
                    <div className="text-[11px] font-medium text-emerald-500 flex items-center gap-1 pt-1">
                      {localEnabled ? '查看就绪状态 / 部署 Jasna' : '配置并启用本机节点'} <ArrowRight className="w-3 h-3" />
                    </div>
                  )}
                </button>

                {/* Card 2: Private SSH Server */}
                <button
                  type="button"
                  onClick={() => {
                    setSource('ssh');
                    setStep('ssh_config');
                  }}
                  className="text-left rounded-2xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-sky-500/60 hover:bg-sky-500/5 p-4 space-y-3 transition-all cursor-pointer"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="p-2.5 rounded-xl bg-sky-500/15 text-sky-500">
                      <Server className="w-5 h-5" />
                    </div>
                    <span className="text-[10px] px-2 py-0.5 rounded-full font-semibold bg-sky-500/15 text-sky-500">
                      直连 · 一步接入
                    </span>
                  </div>
                  <div>
                    <div className="font-semibold text-sm text-slate-900 dark:text-slate-100">私有 SSH 服务器</div>
                    <p className="text-xs text-slate-500 dark:text-slate-400 mt-1 leading-relaxed">
                      连接 Ubuntu / Debian 私有显卡服务器或租用算力机，保存后直接成为算力节点。
                    </p>
                  </div>
                  <div className="flex items-center justify-between text-[11px] pt-1">
                    <span className="text-slate-400">当前已接 {sshSessions.length} 台</span>
                    <span className="font-medium text-sky-500 flex items-center gap-1">
                      添加 SSH 节点 <ArrowRight className="w-3 h-3" />
                    </span>
                  </div>
                </button>

                {/* Card 3: Google Colab */}
                <button
                  type="button"
                  onClick={() => {
                    setSource('colab');
                    setStep('colab_auth');
                  }}
                  className="text-left rounded-2xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-amber-500/60 hover:bg-amber-500/5 p-4 space-y-3 transition-all cursor-pointer"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="p-2.5 rounded-xl bg-amber-500/15 text-amber-500">
                      <Cloud className="w-5 h-5" />
                    </div>
                    <span className="text-[10px] px-2 py-0.5 rounded-full font-semibold bg-amber-500/15 text-amber-500">
                      两步 · 账号 → 设备
                    </span>
                  </div>
                  <div>
                    <div className="font-semibold text-sm text-slate-900 dark:text-slate-100">Google Colab 云端算力</div>
                    <p className="text-xs text-slate-500 dark:text-slate-400 mt-1 leading-relaxed">
                      需先开启扩展并登录 Google 账号，再创建 GPU/TPU 设备，设备启动后成为算力节点。
                    </p>
                  </div>
                  <div className="flex items-center justify-between text-[11px] pt-1">
                    <span className="text-slate-400">
                      {!colabEnabled
                        ? '扩展未开启'
                        : `账号 ${readyAccounts.length} 就绪 · 设备 ${colabSessions.length}`}
                    </span>
                    <span className="font-medium text-amber-500 flex items-center gap-1">
                      {colabEnabled && readyAccounts.length > 0 ? '登录 / 创建设备' : '开始接入'}{' '}
                      <ArrowRight className="w-3 h-3" />
                    </span>
                  </div>
                </button>
              </div>
            </div>
          )}

          {/* STEP 2A: Local Linux GPU */}
          {step === 'local_config' && (
            <form onSubmit={handleSaveLocal} className="space-y-4 text-xs">
              <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/5 p-3.5 text-emerald-700 dark:text-emerald-300">
                本机 Linux GPU 节点启用后将直接出现在算力节点列表中，可直接部署与运行 Jasna LTX。
              </div>

              {loadingLocal ? (
                <div className="py-10 text-center text-slate-400 flex items-center justify-center gap-2">
                  <Loader2 className="w-4 h-4 animate-spin" /> 正在读取本机节点配置...
                </div>
              ) : (
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                  <div>
                    <label className="block text-slate-500 mb-1">节点显示名称</label>
                    <input
                      value={localForm.name}
                      onChange={(e) => setLocalForm((p) => ({ ...p, name: e.target.value }))}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-sm"
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 mb-1">默认 GPU 索引 (留空自动)</label>
                    <input
                      value={localForm.gpu_index || ''}
                      onChange={(e) => setLocalForm((p) => ({ ...p, gpu_index: e.target.value }))}
                      placeholder="例如 0"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-sm font-mono"
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 mb-1">工作目录 (work_dir)</label>
                    <input
                      value={localForm.work_dir || ''}
                      onChange={(e) => setLocalForm((p) => ({ ...p, work_dir: e.target.value }))}
                      placeholder="~/jasna-work"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 mb-1">Jasna 安装目录 (jasna_root)</label>
                    <input
                      value={localForm.jasna_root || ''}
                      onChange={(e) => setLocalForm((p) => ({ ...p, jasna_root: e.target.value }))}
                      placeholder="~/jasna-pipeline"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 mb-1">下载输入目录 (download_dir)</label>
                    <input
                      value={localForm.download_dir || ''}
                      onChange={(e) => setLocalForm((p) => ({ ...p, download_dir: e.target.value }))}
                      placeholder="~/jasna-work/inputs"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 mb-1">成品输出目录 (output_dir)</label>
                    <input
                      value={localForm.output_dir || ''}
                      onChange={(e) => setLocalForm((p) => ({ ...p, output_dir: e.target.value }))}
                      placeholder="~/jasna-work/outputs"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 mb-1">节点出口代理 (可选)</label>
                    <input
                      value={localForm.https_proxy || localForm.http_proxy || ''}
                      onChange={(e) =>
                        setLocalForm((p) => ({ ...p, http_proxy: e.target.value, https_proxy: e.target.value }))
                      }
                      placeholder="http://127.0.0.1:7890"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                    />
                  </div>
                </div>
              )}

              <div className="flex items-center justify-between pt-3 border-t border-slate-200 dark:border-slate-800">
                <button
                  type="button"
                  onClick={() => setStep('source')}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                >
                  <ArrowLeft className="w-3.5 h-3.5" /> 上一步
                </button>
                <button
                  type="submit"
                  disabled={savingLocal || loadingLocal}
                  className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                >
                  {savingLocal ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <CheckCircle2 className="w-3.5 h-3.5" />}
                  启用并接入为算力节点
                </button>
              </div>
            </form>
          )}

          {/* STEP 2B: Private SSH Server */}
          {step === 'ssh_config' && (
            <SSHNodeForm
              showEnabledToggle={false}
              scrollable={false}
              cancelLabel="上一步"
              submitLabel="保存并接入为算力节点"
              onCancel={() => setStep('source')}
              onSaved={async (saved) => {
                await onRefreshAll(true);
                if (saved) {
                  setCreatedSSHId(saved.node.id);
                  setCreatedSSHAuthType(saved.auth_type || saved.node.auth_type || '');
                  setCreatedSSHPassword(saved.password || '');
                  setReadyProvider('ssh');
                  setReadyNodeKey(saved.node_key || `ssh::${saved.node.id}`);
                  setReadyNodeLabel(`${saved.node.name} (${saved.node.user}@${saved.node.host})`);
                }
                setStep('ready');
              }}
            />
          )}

          {/* STEP 2C: Colab Extension + Google Account Sign-In */}
          {step === 'colab_auth' && (
            <div className="space-y-4 text-xs">
              {/* Gate 1: Colab Extension Disabled */}
              {!colabEnabled ? (
                <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 space-y-3">
                  <div className="flex items-start gap-2.5">
                    <AlertTriangle className="w-5 h-5 text-amber-500 shrink-0 mt-0.5" />
                    <div className="space-y-1">
                      <div className="text-sm font-semibold text-amber-600 dark:text-amber-300">
                        Google Colab 扩展尚未开启
                      </div>
                      <p className="text-slate-600 dark:text-slate-300">
                        开启后将解锁「Colab 账号」「Notebook 工作台」「包与 Drive」菜单，并支持在此向导中登录 Google 账号与创建云端 GPU/TPU 设备。
                      </p>
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={handleEnableColabExtension}
                    disabled={enablingColab}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                  >
                    {enablingColab ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Cloud className="w-3.5 h-3.5" />}
                    一键开启 Google Colab 扩展
                  </button>
                </div>
              ) : (
                <>
                  {/* Gate 2: colab-cli check */}
                  {!colabFound && (
                    <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 p-4 space-y-2.5">
                      <div className="flex items-start gap-2.5">
                        <ShieldAlert className="w-5 h-5 text-rose-400 shrink-0 mt-0.5" />
                        <div className="space-y-1">
                          <div className="text-sm font-semibold text-rose-400">
                            未检测到 google-colab-cli (`colab` 命令)
                          </div>
                          <p className="text-slate-600 dark:text-slate-300">
                            请先在运行本服务的机器上安装 <code className="px-1.5 py-0.5 rounded bg-slate-950/60 font-mono">google-colab-cli</code>（或在「系统设置」指定可执行文件路径）：
                          </p>
                          <div className="flex items-center gap-2 pt-1">
                            <code className="px-2.5 py-1 rounded-lg bg-slate-950 text-emerald-300 font-mono">
                              pip install google-colab-cli
                            </code>
                            <button
                              type="button"
                              onClick={async () => {
                                await navigator.clipboard.writeText('pip install google-colab-cli');
                                pushToast({ type: 'success', title: '已复制安装命令' });
                              }}
                              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-700 hover:bg-slate-800 cursor-pointer"
                            >
                              <Copy className="w-3 h-3" /> 复制
                            </button>
                          </div>
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-2 pt-1">
                        <button
                          type="button"
                          onClick={handleRecheckHealth}
                          disabled={checkingHealth}
                          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-rose-500 text-white font-semibold hover:bg-rose-400 cursor-pointer"
                        >
                          {checkingHealth ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
                          重新检测 CLI
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            handleClose();
                            onNavigate('settings');
                          }}
                          className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          前往系统设置配置路径
                        </button>
                      </div>
                    </div>
                  )}

                  {/* Gate 3: Account selection & inline login */}
                  <div className="space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <div className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                          第 1 步：选择或登录 Google Colab 账号
                        </div>
                        <div className="text-[11px] text-slate-500">
                          Colab 需先有已授权的 Google 账号，下一步才能创建云端算力设备
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => setShowInlineAuth((v) => !v)}
                        className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-amber-500/40 bg-amber-500/10 text-amber-500 font-semibold hover:bg-amber-500/20 cursor-pointer"
                      >
                        <UserPlus className="w-3.5 h-3.5" />
                        {showInlineAuth ? '收起登录表单' : '登录新 Google 账号'}
                      </button>
                    </div>

                    {accounts.length > 0 && (
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                        {accounts.map((acc) => {
                          const ready = isAccountReadyForColab(acc);
                          const selected = selectedColabAccId === acc.id;
                          return (
                            <div
                              key={acc.id}
                              onClick={() => {
                                if (ready) setSelectedColabAccId(acc.id);
                              }}
                              className={`rounded-xl border p-3 transition-all ${
                                !ready
                                  ? 'border-slate-200 dark:border-slate-800 opacity-75 bg-slate-50/50 dark:bg-slate-950/40'
                                  : selected
                                  ? 'border-amber-500 bg-amber-500/10 shadow-xs cursor-pointer'
                                  : 'border-slate-200 dark:border-slate-800 hover:border-amber-500/40 cursor-pointer'
                              }`}
                            >
                              <div className="flex items-start justify-between gap-2">
                                <div className="flex items-center gap-2 min-w-0">
                                  <span className={`w-2.5 h-2.5 rounded-full shrink-0 ${getAccountDotClass(acc.color)}`} />
                                  <div className="min-w-0">
                                    <div className="font-semibold truncate flex items-center gap-1.5">
                                      <span className="truncate">{acc.name}</span>
                                      {acc.is_default && (
                                        <span className="text-[10px] px-1.5 rounded bg-amber-500/15 text-amber-500">默认</span>
                                      )}
                                    </div>
                                    <div className="text-[11px] text-slate-500 truncate">
                                      {acc.email || (acc.credentials_set ? '凭据已配置' : '尚未登录授权')}
                                    </div>
                                  </div>
                                </div>
                                <span
                                  className={`text-[10px] px-2 py-0.5 rounded-full font-medium shrink-0 ${
                                    ready
                                      ? 'bg-emerald-500/15 text-emerald-500'
                                      : 'bg-rose-500/15 text-rose-400'
                                  }`}
                                >
                                  {ready ? '已就绪' : acc.enabled ? '需授权' : '已停用'}
                                </span>
                              </div>
                              <div className="flex items-center justify-between gap-2 mt-2 pt-2 border-t border-slate-200/60 dark:border-slate-800/70">
                                <span className="font-mono text-[11px] text-amber-500">
                                  {acc.balance !== undefined ? `${acc.balance.toFixed(1)} CU` : acc.auth_type}
                                </span>
                                <button
                                  type="button"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    void handleRefreshAccount(acc.id);
                                  }}
                                  disabled={refreshingAccId === acc.id}
                                  className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] cursor-pointer"
                                >
                                  <RefreshCw className={`w-3 h-3 ${refreshingAccId === acc.id ? 'animate-spin' : ''}`} />
                                  刷新验证
                                </button>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    )}

                    {showInlineAuth && (
                      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-4 space-y-2">
                        <div className="font-semibold text-slate-800 dark:text-slate-200">
                          添加 / 授权 Google Colab 账号
                        </div>
                        <AccountAuthForm
                          compact
                          defaultSetAsDefault={readyAccounts.length === 0}
                          onCancel={readyAccounts.length > 0 ? () => setShowInlineAuth(false) : undefined}
                          onSaved={async (acc) => {
                            await onRefreshAll(true);
                            setSelectedColabAccId(acc.id);
                            setShowInlineAuth(false);
                          }}
                        />
                      </div>
                    )}
                  </div>
                </>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 pt-3 border-t border-slate-200 dark:border-slate-800">
                <button
                  type="button"
                  onClick={() => setStep('source')}
                  className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                >
                  <ArrowLeft className="w-3.5 h-3.5" /> 上一步
                </button>
                <div className="flex items-center gap-2">
                  {colabEnabled && !selectedColabAccId && (
                    <span className="text-[11px] text-amber-500">请先完成至少一个可用账号登录</span>
                  )}
                  <button
                    type="button"
                    disabled={!colabEnabled || !colabFound || !selectedColabAccId}
                    onClick={() => setStep('colab_create')}
                    className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold disabled:opacity-40 cursor-pointer"
                  >
                    下一步：创建 Colab 设备 <ArrowRight className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>
            </div>
          )}

          {/* STEP 3C: Create Colab Device */}
          {step === 'colab_create' && (
            <div className="space-y-4">
              {activeJob ? (
                <div className="space-y-3 text-xs">
                  <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-4 flex flex-wrap items-center justify-between gap-3">
                    <div className="flex items-center gap-2.5">
                      {activeJob.status === 'failed' || activeJob.status === 'cancelled' ? (
                        <ShieldAlert className="w-5 h-5 text-rose-400 shrink-0" />
                      ) : (
                        <Loader2 className="w-5 h-5 text-amber-500 animate-spin shrink-0" />
                      )}
                      <div>
                        <div className="text-sm font-semibold">{activeJob.title}</div>
                        <div className="text-slate-500 dark:text-slate-300 mt-0.5">
                          状态：{activeJob.status}
                          {activeJob.attempt ? ` · 第 ${activeJob.attempt} 次尝试` : ''}
                          {activeJob.hint ? ` · ${activeJob.hint}` : ''}
                        </div>
                      </div>
                    </div>
                    {activeJob.status === 'retrying' && (
                      <button
                        type="button"
                        onClick={() => void api.retryJobNow(activeJob.id)}
                        className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-amber-500 text-slate-950 font-semibold cursor-pointer"
                      >
                        <RefreshCw className="w-3 h-3" /> 立即重试
                      </button>
                    )}
                  </div>

                  <div className="rounded-xl bg-slate-950 border border-slate-800 p-3 font-mono text-[11px] max-h-52 overflow-y-auto space-y-0.5">
                    {jobLogs.length === 0 ? (
                      <div className="text-slate-500 flex items-center gap-2">
                        <Clock className="w-3.5 h-3.5" /> 正在向 Google Colab 申请分配算力实例...
                      </div>
                    ) : (
                      jobLogs.map((l) => (
                        <div
                          key={l.seq}
                          className={
                            l.stream === 'stderr'
                              ? 'text-rose-400 whitespace-pre-wrap break-all'
                              : l.stream === 'system'
                              ? 'text-sky-400 whitespace-pre-wrap break-all'
                              : 'text-emerald-300 whitespace-pre-wrap break-all'
                          }
                        >
                          {l.text}
                        </div>
                      ))
                    )}
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-200 dark:border-slate-800">
                    {activeJob.status === 'failed' || activeJob.status === 'cancelled' ? (
                      <button
                        type="button"
                        onClick={() => {
                          setActiveJob(null);
                          setCreatingColab(false);
                        }}
                        className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl border border-slate-300 dark:border-slate-700 cursor-pointer"
                      >
                        <ArrowLeft className="w-3.5 h-3.5" /> 修改规格重新创建
                      </button>
                    ) : (
                      <span className="text-slate-400">可随时转入后台继续创建，不阻塞其他操作</span>
                    )}
                    <button
                      type="button"
                      onClick={() => {
                        onJobsChanged();
                        handleClose();
                        onNavigate('devices');
                      }}
                      className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer"
                    >
                      转入后台继续创建并查看节点
                    </button>
                  </div>
                </div>
              ) : (
                <form onSubmit={handleCreateColabDevice} className="space-y-4">
                  {readyAccounts.length > 0 && (
                    <div>
                      <div className="flex items-center justify-between gap-2 mb-1.5">
                        <label className="text-xs font-medium text-slate-600 dark:text-slate-300">所属 Google 账号</label>
                        {selectedColabAccount && (
                          <AccountBadge
                            name={selectedColabAccount.name}
                            color={selectedColabAccount.color}
                            email={selectedColabAccount.email}
                            compact
                          />
                        )}
                      </div>
                      <select
                        value={selectedColabAccId}
                        onChange={(e) => setSelectedColabAccId(e.target.value)}
                        className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs"
                      >
                        {readyAccounts.map((acc) => (
                          <option key={acc.id} value={acc.id}>
                            {acc.name} {acc.email ? `(${acc.email})` : ''}
                          </option>
                        ))}
                      </select>
                    </div>
                  )}

                  <div>
                    <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                      设备名称 <span className="text-slate-400">(建议填写，留空随机生成)</span>
                    </label>
                    <input
                      type="text"
                      value={colabDevName}
                      onChange={(e) => setColabDevName(e.target.value)}
                      placeholder="例如：jasna-g4、gpu-01"
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-sm"
                    />
                  </div>

                  <div>
                    <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-2">
                      选择加速器规格
                    </label>
                    <HardwareSelector
                      selected={colabHardware}
                      onSelect={setColabHardware}
                      balance={selectedColabBalance}
                    />
                  </div>

                  <div className="flex items-center justify-between p-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 text-xs">
                    <div className="flex items-center gap-2.5">
                      <MemoryStick className="w-4 h-4 text-indigo-400" />
                      <div>
                        <div className="font-medium">高内存规格 (--high-mem)</div>
                        <div className="text-[11px] text-slate-500">
                          {colabPreset.singleShape ? '当前规格为固定单内存配置' : '申请 High-RAM 大内存实例'}
                        </div>
                      </div>
                    </div>
                    <input
                      type="checkbox"
                      checked={colabPreset.singleShape ? false : colabHighMem}
                      disabled={colabPreset.singleShape}
                      onChange={(e) => setColabHighMem(e.target.checked)}
                      className="h-4 w-4 accent-amber-500"
                    />
                  </div>

                  <div className="rounded-xl border border-amber-500/30 bg-amber-500/5 p-3 text-xs space-y-2">
                    <label className="flex items-center justify-between gap-2 cursor-pointer">
                      <span className="font-medium">遇到 503 / 资源紧缺时自动排队重试</span>
                      <input
                        type="checkbox"
                        checked={colabAutoRetry}
                        onChange={(e) => setColabAutoRetry(e.target.checked)}
                        className="h-4 w-4 accent-amber-500"
                      />
                    </label>
                    {colabAutoRetry && (
                      <div className="flex flex-wrap items-center gap-3 pt-1 text-[11px] text-slate-500">
                        <label className="flex items-center gap-1.5">
                          间隔(秒):
                          <input
                            type="number"
                            min={3}
                            max={600}
                            value={colabRetryInterval}
                            onChange={(e) => setColabRetryInterval(Math.max(3, Number(e.target.value) || 15))}
                            className="w-16 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-0.5 font-mono"
                          />
                        </label>
                        <label className="flex items-center gap-1.5">
                          最大次数(0=无限):
                          <input
                            type="number"
                            min={0}
                            value={colabMaxRetries}
                            onChange={(e) => setColabMaxRetries(Math.max(0, Number(e.target.value) || 0))}
                            className="w-16 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2 py-0.5 font-mono"
                          />
                        </label>
                      </div>
                    )}
                  </div>

                  <div className="flex items-center justify-between pt-3 border-t border-slate-200 dark:border-slate-800 text-xs">
                    <button
                      type="button"
                      onClick={() => setStep('colab_auth')}
                      className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                    >
                      <ArrowLeft className="w-3.5 h-3.5" /> 返回账号选择
                    </button>
                    <button
                      type="submit"
                      disabled={creatingColab}
                      className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                    >
                      {creatingColab ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Plus className="w-3.5 h-3.5" />}
                      创建 Colab 设备
                    </button>
                  </div>
                </form>
              )}
            </div>
          )}

          {/* FINAL STEP: Ready & Next to Jasna */}
          {step === 'ready' && (
            <div className="space-y-4 text-xs">
              <div className="rounded-2xl border border-emerald-500/30 bg-emerald-500/10 p-5 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2.5">
                    <CheckCircle2 className="w-6 h-6 text-emerald-500 shrink-0" />
                    <div>
                      <div className="text-base font-bold text-slate-900 dark:text-slate-100">
                        算力节点已接入（待部署 Jasna）
                      </div>
                      <div className="text-xs text-slate-500 dark:text-slate-300 flex items-center gap-2 mt-0.5">
                        <ProviderBadge provider={readyProvider} compact />
                        <span className="font-mono font-semibold">{readyNodeLabel || readyNodeKey}</span>
                      </div>
                    </div>
                  </div>
                  {readyProvider === 'ssh' && createdSSHId && createdSSHAuthType === 'password' && (
                    <button
                      type="button"
                      onClick={handlePushManagedKeyAfterCreate}
                      disabled={pushingKey}
                      className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-amber-500/40 bg-amber-500/15 text-amber-500 font-semibold hover:bg-amber-500/25 cursor-pointer"
                    >
                      {pushingKey ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <KeyRound className="w-3.5 h-3.5" />}
                      一键推送托管公钥 (推荐)
                    </button>
                  )}
                </div>
                <p className="text-slate-600 dark:text-slate-300 leading-relaxed">
                  下一步请前往「Jasna 工作室」执行 <strong>一键部署 Jasna LTX</strong> 并完成在线激活，随后即可提交视频修复推理任务；你也可以随时使用文件管理、批量下载和实时终端。
                </p>
              </div>

              {readyNodeKey && (
                <div className="rounded-xl border border-slate-200 dark:border-slate-800 overflow-hidden">
                  <button
                    type="button"
                    onClick={() => setShowPreflight((v) => !v)}
                    className="w-full px-4 py-2.5 flex items-center justify-between bg-slate-50 dark:bg-slate-950/50 hover:bg-slate-100 dark:hover:bg-slate-800/60 font-medium cursor-pointer"
                  >
                    <span className="flex items-center gap-1.5">
                      <ShieldCheck className="w-4 h-4 text-sky-400" />
                      运行环境预检（检查驱动、CUDA、FFmpeg 与磁盘空间）
                    </span>
                    {showPreflight ? <ChevronUp className="w-4 h-4" /> : <ChevronDown className="w-4 h-4" />}
                  </button>
                  {showPreflight && (
                    <div className="p-3 border-t border-slate-200 dark:border-slate-800">
                      <PreflightPanel session={readyNodeKey} />
                    </div>
                  )}
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-200 dark:border-slate-800">
                <div className="flex flex-wrap items-center gap-2">
                  <button
                    type="button"
                    onClick={() => {
                      setSource(null);
                      setStep('source');
                    }}
                    className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                  >
                    <Plus className="w-3.5 h-3.5" /> 继续添加其他节点
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      handleClose();
                      onNavigate('devices');
                    }}
                    className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                  >
                    <Server className="w-3.5 h-3.5" /> 查看算力节点
                  </button>
                  {readyNodeKey && (
                    <button
                      type="button"
                      onClick={() => {
                        handleClose();
                        onNavigate('terminal', readyNodeKey);
                      }}
                      className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                    >
                      <TerminalSquare className="w-3.5 h-3.5 text-emerald-400" /> 打开实时终端
                    </button>
                  )}
                </div>

                <button
                  type="button"
                  onClick={() => {
                    handleClose();
                    onNavigate('jasna', readyNodeKey || undefined);
                  }}
                  className="inline-flex items-center gap-1.5 px-5 py-2.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-bold cursor-pointer shadow-sm"
                >
                  <Film className="w-4 h-4" /> 前往 Jasna 工作室部署环境
                </button>
              </div>
            </div>
          )}
        </div>

        {/* Footer */}
        {autoOpened && step !== 'ready' && (
          <div className="px-4 sm:px-6 py-2.5 border-t border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 flex items-center justify-between text-xs text-slate-500 shrink-0">
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={dontAutoOpen}
                onChange={(e) => setDontAutoOpen(e.target.checked)}
                className="accent-amber-500 rounded"
              />
              <span>下次启动若无节点不再自动弹出向导（可随时从侧边栏或顶栏重开）</span>
            </label>
            <button type="button" onClick={handleClose} className="text-slate-400 hover:text-slate-200 cursor-pointer">
              稍后配置
            </button>
          </div>
        )}
      </div>
    </div>
  );
};
