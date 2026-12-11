import React, { useEffect, useState } from 'react';
import {
  AlertTriangle,
  Bell,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Cloud,
  Copy,
  Cpu,
  FolderOpen,
  HelpCircle,
  KeyRound,
  Loader2,
  RefreshCw,
  Save,
  Search,
  Send,
  Shield,
  SlidersHorizontal,
  Terminal,
  Trash2,
} from 'lucide-react';
import { api } from '../api/client';
import { COLAB_DISPATCH_LIMIT_DEVICE_TYPES } from '../constants/hardware';
import type {
  AppConfig,
  DetectedChat,
  LocalNodeConfig,
  NotificationRecord,
  SettingsResponse,
  SSHKeyStatus,
  TelegramConfig,
} from '../types';
import { LocalNodeForm } from '../components/LocalNodeForm';
import { ProxyConfigFields } from '../components/ProxyConfigFields';
import { useToast } from '../components/Toast';
import { CHECKBOX_CLASS, INPUT_CLASS, INPUT_SM_CLASS, SELECT_CLASS, SwitchToggle } from '../components/ui/FormControls';
import {
  buildProxyConfig,
  createEmptyProxyDraft,
  parseProxyConfig,
  type ProxyDraft,
} from '../utils/proxy';
import {
  COLAB_RUNTIME_HOURS_PRO_PLUS,
  COLAB_RUNTIME_HOURS_STANDARD,
  MAX_COLAB_RUNTIME_HOURS,
  MAX_COLAB_RUNTIME_MINUTES,
  MIN_COLAB_RUNTIME_HOURS,
  formatMinutesCN,
  formatMinutesShort,
  formatRuntimeHours,
} from '../utils/runtime';

type SettingsGroup = 'app' | 'ssh' | 'colab';

const HelpTooltip: React.FC<{ content: string; align?: 'left' | 'center' | 'right' }> = ({
  content,
  align = 'center',
}) => {
  const alignClass =
    align === 'left'
      ? 'left-0'
      : align === 'right'
      ? 'right-0'
      : 'left-1/2 -translate-x-1/2';
  return (
    <span className="relative inline-flex items-center group">
      <button
        type="button"
        aria-label={content}
        className="inline-flex items-center justify-center text-slate-400 hover:text-amber-500 focus:text-amber-500 focus:outline-none cursor-help transition-colors"
      >
        <HelpCircle className="w-3.5 h-3.5" />
      </button>
      <span
        role="tooltip"
        className={`absolute bottom-full mb-1.5 ${alignClass} z-30 pointer-events-none opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 transition-opacity duration-150 w-60 max-w-[75vw] rounded-lg border border-slate-200 dark:border-slate-700 bg-slate-900 text-slate-100 dark:bg-slate-800 px-2.5 py-1.5 text-[11px] font-normal leading-relaxed shadow-lg whitespace-normal`}
      >
        {content}
      </span>
    </span>
  );
};

type NotifyToggleItem = {
  key: keyof Pick<
    TelegramConfig,
    | 'notify_device_ready'
    | 'notify_device_fail'
    | 'notify_retry_progress'
    | 'notify_exec_done'
    | 'notify_install_done'
    | 'notify_device_stop'
    | 'notify_low_balance'
    | 'notify_runtime_alert'
    | 'notify_jasna_done'
    | 'notify_jasna_failed'
    | 'notify_jasna_uploaded'
    | 'notify_task_progress'
  >;
  label: string;
  desc: string;
  core?: boolean;
};

const NOTIFY_TYPES: NotifyToggleItem[] = [
  {
    key: 'notify_device_ready',
    label: '设备创建成功',
    desc: '后台抢卡或新建 Colab 设备分配就绪时立即推送',
    core: true,
  },
  {
    key: 'notify_device_fail',
    label: '设备创建失败',
    desc: '遇到认证错误或达到最大重试次数最终失败时提醒',
    core: true,
  },
  {
    key: 'notify_retry_progress',
    label: '后台重试进度心跳',
    desc: '抢卡第 1 次失败及每重试 5 次推送状态更新（防刷屏）',
  },
  {
    key: 'notify_exec_done',
    label: '代码工作台执行完成',
    desc: 'colab exec 执行代码/Notebook 结束或失败时推送',
  },
  {
    key: 'notify_install_done',
    label: 'Python 包安装完成',
    desc: 'colab install 依赖安装结束时推送退出状态',
  },
  {
    key: 'notify_device_stop',
    label: '设备停止与释放',
    desc: '手动停止设备或一键释放全部闲置设备时推送确认',
    core: true,
  },
  {
    key: 'notify_low_balance',
    label: '算力低余额告警',
    desc: '仅对已启用且有设备正在消耗计算单元的账号，在余额低于阈值时推送一次（余额恢复至阈值以上后重置）',
    core: true,
  },
  {
    key: 'notify_runtime_alert',
    label: '设备运行时长预警',
    desc: '设备每持续运行满设定间隔及最后剩余 30 分钟时推送回收倒计时预警（按 Colab 设置中配置的各套餐回收时长计算）',
    core: true,
  },
  {
    key: 'notify_jasna_done',
    label: 'Jasna 视频修复完成',
    desc: 'Jasna LTX 视频推理导出并校验成功后推送结果（已自动上传时直接附带上传目录，不再重复推送上传通知）',
    core: true,
  },
  {
    key: 'notify_jasna_uploaded',
    label: 'Jasna 影片上传完成',
    desc: '关闭「视频修复完成」时作为独立上传通知推送（同时开启时已合并至完成通知，避免重复刷屏）',
  },
  {
    key: 'notify_task_progress',
    label: '导出与上传实时进度看板',
    desc: '任务进入合成导出或成品上传阶段时，发送一条汇总看板并按间隔原地刷新统计与上传百分比',
    core: true,
  },
  {
    key: 'notify_jasna_failed',
    label: 'Jasna 任务失败告警',
    desc: 'Jasna 下载、在线激活、推理或上传发生错误时立即提醒',
    core: true,
  },
];

export const SettingsPage: React.FC<{
  onUpdated: () => void;
  onOpenLogs?: (subTab?: 'events' | 'cli') => void;
}> = ({ onUpdated, onOpenLogs }) => {
  const { pushToast } = useToast();
  const [activeGroup, setActiveGroup] = useState<SettingsGroup>('app');
  const [policyTierTab, setPolicyTierTab] = useState<'pro_plus' | 'pro'>('pro_plus');
  const [meta, setMeta] = useState<SettingsResponse | null>(null);
  const [persistedForm, setPersistedForm] = useState<AppConfig | null>(null);
  const [form, setForm] = useState<AppConfig | null>(null);
  const [clearToken, setClearToken] = useState(false);
  const [sshKeys, setSSHKeys] = useState<SSHKeyStatus | null>(null);
  const [showDisabledColabAdvanced, setShowDisabledColabAdvanced] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testingProxy, setTestingProxy] = useState(false);
  const [proxyResult, setProxyResult] = useState<{ ok: boolean; msg: string } | null>(null);
  const [proxyDraft, setProxyDraft] = useState<ProxyDraft>(() => createEmptyProxyDraft());
  const [proxyAdvancedOpen, setProxyAdvancedOpen] = useState(false);
  const [proxyValidationErr, setProxyValidationErr] = useState<string>('');
  const [updateMsg, setUpdateMsg] = useState<string>('');
  const [localNode, setLocalNode] = useState<LocalNodeConfig | null>(null);
  const [localSupported, setLocalSupported] = useState(false);
  const [hostOS, setHostOS] = useState('');
  const [jasnaDefaults, setJasnaDefaults] = useState({
    work_dir: '~/jasna-work',
    jasna_root: '/root/jasna-pipeline',
    download_dir: 'inputs',
    output_dir: 'outputs',
    local_copy_dir: 'jasna-archive',
  });

  // Telegram states
  const [tgAdvancedOpen, setTgAdvancedOpen] = useState(false);
  const [testingTg, setTestingTg] = useState(false);
  const [detectingChats, setDetectingChats] = useState(false);
  const [detectedChats, setDetectedChats] = useState<DetectedChat[]>([]);
  const [tgFeedback, setTgFeedback] = useState<{ ok: boolean; msg: string } | null>(null);
  const [tgRecords, setTgRecords] = useState<NotificationRecord[]>([]);

  const loadAll = async () => {
    try {
      const [sRes, kRes, recRes, lnRes] = await Promise.all([
        api.getSettings(),
        api.listSSHKeys(),
        api.telegramRecords().catch(() => ({ records: [] })),
        api.getLocalNode().catch(() => null),
      ]);
      setMeta(sRes);
      setPersistedForm(sRes.persisted);
      setForm(sRes.persisted);
      const jDef = sRes.persisted.jasna || sRes.config.jasna;
      if (jDef) {
        setJasnaDefaults({
          work_dir: jDef.work_dir?.trim() || '~/jasna-work',
          jasna_root: jDef.jasna_root?.trim() || '/root/jasna-pipeline',
          download_dir: jDef.download_dir?.trim() || 'inputs',
          output_dir: jDef.output_dir?.trim() || 'outputs',
          local_copy_dir: jDef.local_copy_dir?.trim() || 'jasna-archive',
        });
      }
      if (lnRes) {
        setLocalNode(lnRes.node);
        setLocalSupported(lnRes.supported);
        setHostOS(`${lnRes.host_os}/${lnRes.host_arch}`);
      }
      const parsedProxy = parseProxyConfig(sRes.persisted.http_proxy, sRes.persisted.https_proxy);
      setProxyDraft(parsedProxy.draft);
      setProxyAdvancedOpen((prev) => prev || parsedProxy.shouldOpenAdvanced || Boolean(sRes.persisted.no_proxy));
      setProxyValidationErr('');
      setClearToken(false);
      setSSHKeys(kRes);
      setTgRecords(recRes.records || []);
    } catch (err) {
      pushToast({ type: 'error', title: '加载设置失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  useEffect(() => {
    loadAll();
  }, []);

  const persistSection = async (
    patch: Partial<AppConfig> & {
      jasna_defaults?: {
        work_dir?: string;
        jasna_root?: string;
        download_dir?: string;
        output_dir?: string;
        local_copy_dir?: string;
      };
    },
    options: { shouldClearToken?: boolean; successTitle?: string } = {}
  ) => {
    const base = persistedForm || form;
    if (!base) return;
    setSaving(true);
    try {
      const payload = {
        ...base,
        ...patch,
      };
      await api.updateSettings({
        ...payload,
        clear_telegram_token: Boolean(options.shouldClearToken),
      });
      pushToast({ type: 'success', title: options.successTitle || '设置已保存' });
      await loadAll();
      onUpdated();
    } catch (err) {
      pushToast({ type: 'error', title: '保存失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setSaving(false);
    }
  };

  const handleSaveAppGeneral = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    const builtProxy = buildProxyConfig(proxyDraft);
    if (builtProxy.error) {
      setProxyValidationErr(builtProxy.error);
      pushToast({ type: 'error', title: '代理配置不完整', detail: builtProxy.error });
      return;
    }
    setProxyValidationErr('');
    await persistSection(
      {
        auto_refresh_sec: Math.max(0, Math.floor(Number(form.auto_refresh_sec) || 0)),
        http_proxy: builtProxy.http_proxy,
        https_proxy: builtProxy.https_proxy,
        no_proxy: form.no_proxy,
      },
      { successTitle: '常规与代理配置已保存' }
    );
  };

  const handleSaveJasnaDefaults = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    await persistSection(
      {
        jasna_defaults: {
          work_dir: jasnaDefaults.work_dir.trim() || '~/jasna-work',
          jasna_root: jasnaDefaults.jasna_root.trim() || '/root/jasna-pipeline',
          download_dir: jasnaDefaults.download_dir.trim() || 'inputs',
          output_dir: jasnaDefaults.output_dir.trim() || 'outputs',
          local_copy_dir: jasnaDefaults.local_copy_dir.trim() || 'jasna-archive',
        },
      },
      { successTitle: '默认文件路径配置已保存' }
    );
  };

  const resolvePreviewUnderWorkDir = (baseDir: string, rawVal: string, fallbackSub: string) => {
    const val = (rawVal || '').trim() || fallbackSub;
    if (val === '~' || val.startsWith('~/') || val.startsWith('/')) return val;
    const base = (baseDir || '').trim().replace(/\/+$/, '') || '~/jasna-work';
    return base === '~' ? `~/${val}` : `${base}/${val}`;
  };

  const handleSaveTelegram = async () => {
    if (!form) return;
    const rawInterval = Number(form.telegram.task_progress_interval_sec ?? 15);
    const clampedInterval = Number.isFinite(rawInterval)
      ? Math.max(5, Math.min(300, Math.floor(rawInterval) || 15))
      : 15;
    await persistSection(
      {
        telegram: {
          ...form.telegram,
          task_progress_interval_sec: clampedInterval,
        },
      },
      { shouldClearToken: clearToken, successTitle: 'Telegram 通知配置已保存' }
    );
  };

  const handleSaveColab = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    const threshold = Number(form.alert_low_balance);
    if (!Number.isFinite(threshold) || threshold < 0) {
      pushToast({ type: 'error', title: '低余额告警阈值必须为不小于 0 的数字' });
      return;
    }
    const proPlusHours = Number(form.colab_runtime_hours_pro_plus ?? COLAB_RUNTIME_HOURS_PRO_PLUS);
    if (
      !Number.isFinite(proPlusHours) ||
      proPlusHours < MIN_COLAB_RUNTIME_HOURS ||
      proPlusHours > MAX_COLAB_RUNTIME_HOURS
    ) {
      pushToast({
        type: 'error',
        title: `Pro+ / Ultra 回收时长必须在 ${MIN_COLAB_RUNTIME_HOURS} 到 ${MAX_COLAB_RUNTIME_HOURS} 小时之间`,
      });
      return;
    }
    const proHours = Number(form.colab_runtime_hours_pro ?? COLAB_RUNTIME_HOURS_STANDARD);
    if (!Number.isFinite(proHours) || proHours < MIN_COLAB_RUNTIME_HOURS || proHours > MAX_COLAB_RUNTIME_HOURS) {
      pushToast({
        type: 'error',
        title: `Pro 及其他套餐回收时长必须在 ${MIN_COLAB_RUNTIME_HOURS} 到 ${MAX_COLAB_RUNTIME_HOURS} 小时之间`,
      });
      return;
    }
    const cleanMinuteMap = (src?: Record<string, number>): Record<string, number> => {
      const out: Record<string, number> = {};
      for (const [k, rawVal] of Object.entries(src || {})) {
        const num = Math.floor(Number(rawVal));
        if (Number.isFinite(num) && num > 0) {
          out[k] = Math.min(MAX_COLAB_RUNTIME_MINUTES, num);
        }
      }
      return out;
    };
    const cleanToggleMap = (src: Record<string, boolean> | undefined, limits: Record<string, number>): Record<string, boolean> => {
      const out: Record<string, boolean> = {};
      for (const [k, enabledFlag] of Object.entries(src || {})) {
        if (enabledFlag && limits[k] > 0) {
          out[k] = true;
        }
      }
      return out;
    };
    const cleanDispatchPro = cleanMinuteMap(form.colab_dispatch_min_remaining_minutes_pro);
    const cleanDispatchProPlus = cleanMinuteMap(form.colab_dispatch_min_remaining_minutes_pro_plus);
    const cleanAutoReleasePro = cleanToggleMap(form.colab_auto_release_idle_devices_pro, cleanDispatchPro);
    const cleanAutoReleaseProPlus = cleanToggleMap(form.colab_auto_release_idle_devices_pro_plus, cleanDispatchProPlus);

    await persistSection(
      {
        colab_bin: form.colab_bin,
        auth_mode: form.auth_mode,
        session_config_path: form.session_config_path,
        oauth_config_path: form.oauth_config_path,
        alert_low_balance: threshold,
        runtime_alert_interval_hours: Math.max(0, Math.min(24, Math.floor(Number(form.runtime_alert_interval_hours ?? 6)))),
        colab_runtime_hours_pro: Math.round(proHours * 100) / 100,
        colab_runtime_hours_pro_plus: Math.round(proPlusHours * 100) / 100,
        colab_dispatch_min_remaining_minutes_pro: cleanDispatchPro,
        colab_dispatch_min_remaining_minutes_pro_plus: cleanDispatchProPlus,
        colab_auto_release_idle_devices_pro: cleanAutoReleasePro,
        colab_auto_release_idle_devices_pro_plus: cleanAutoReleaseProPlus,
        colab_block_stop_when_jasna_running: Boolean(form.colab_block_stop_when_jasna_running),
      },
      { successTitle: 'Colab 配置已保存' }
    );
  };

  const handleCopyPublicKey = async (pubKey: string) => {
    try {
      await navigator.clipboard.writeText(pubKey);
      pushToast({ type: 'success', title: '已复制 SSH 公钥' });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '复制公钥失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    }
  };

  const handleGenerateKey = async () => {
    try {
      const res = await api.generateSSHKey(false);
      setSSHKeys(res.status);
      await loadAll();
      pushToast({ type: 'success', title: '已生成托管 Ed25519 SSH 密钥' });
      onUpdated();
    } catch (err) {
      pushToast({ type: 'error', title: '生成密钥失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  const handleTestProxy = async () => {
    const builtProxy = buildProxyConfig(proxyDraft);
    if (builtProxy.error) {
      setProxyValidationErr(builtProxy.error);
      setProxyResult(null);
      return;
    }
    setProxyValidationErr('');
    setTestingProxy(true);
    setProxyResult(null);
    try {
      const res = await api.testProxy({
        http_proxy: builtProxy.http_proxy,
        https_proxy: builtProxy.https_proxy,
      });
      const targetLabel = builtProxy.maskedPreview || '直连 / 系统默认';
      setProxyResult(
        res.ok
          ? { ok: true, msg: `连通成功 (${targetLabel} · HTTP ${res.status}, 延迟 ${res.latency_ms}ms)` }
          : { ok: false, msg: `连接失败 (${targetLabel} · ${res.latency_ms}ms): ${res.error}` }
      );
    } catch (err) {
      setProxyResult({
        ok: false,
        msg: `检测异常: ${err instanceof Error ? err.message : String(err)}`,
      });
    } finally {
      setTestingProxy(false);
    }
  };

  const handleCheckUpdate = async () => {
    try {
      const res = await api.checkUpdate();
      setUpdateMsg(res.message || `当前版本 ${res.cli_version}，最新版本 ${res.latest_version || '-'}`);
    } catch (err) {
      setUpdateMsg(err instanceof Error ? err.message : String(err));
    }
  };

  const handleDetectChats = async () => {
    if (!form) return;
    setDetectingChats(true);
    setTgFeedback(null);
    try {
      const res = await api.detectTelegramChats(form.telegram);
      setDetectedChats(res.chats || []);
      if (!res.chats?.length) {
        setTgFeedback({
          ok: false,
          msg: '未发现最近对话，请先在 Telegram 向你的机器人发送 /start 或任意消息后再点获取。',
        });
      }
    } catch (err) {
      setTgFeedback({
        ok: false,
        msg: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setDetectingChats(false);
    }
  };

  const handleTestTelegram = async () => {
    if (!form) return;
    setTestingTg(true);
    setTgFeedback(null);
    try {
      const res = await api.testTelegram(form.telegram);
      setTgFeedback({ ok: true, msg: res.message });
      const recRes = await api.telegramRecords().catch(() => ({ records: [] }));
      setTgRecords(recRes.records || []);
    } catch (err) {
      setTgFeedback({
        ok: false,
        msg: err instanceof Error ? err.message : String(err),
      });
      const recRes = await api.telegramRecords().catch(() => ({ records: [] }));
      setTgRecords(recRes.records || []);
    } finally {
      setTestingTg(false);
    }
  };

  const applyNotifyPreset = (mode: 'core' | 'all' | 'none') => {
    if (!form) return;
    const nextTg = { ...form.telegram };
    for (const item of NOTIFY_TYPES) {
      if (mode === 'all') nextTg[item.key] = true;
      else if (mode === 'none') nextTg[item.key] = false;
      else nextTg[item.key] = Boolean(item.core);
    }
    setForm({ ...form, telegram: nextTg });
  };

  if (!form || !meta) {
    return <div className="py-12 text-center text-xs text-slate-400">正在加载系统配置...</div>;
  }

  const tg = form.telegram;
  const showLocalSection = localSupported || Boolean(localNode?.enabled);
  const colabEnabled = Boolean(form.colab_enabled);

  const navItems: {
    id: SettingsGroup;
    title: string;
    subtitle: string;
    badge: string;
    badgeTone: string;
    icon: React.ReactNode;
  }[] = [
    {
      id: 'app',
      title: '程序配置',
      subtitle: '轮询 · 全局代理 · Telegram',
      badge: tg.enabled ? '通知已开' : '基础',
      badgeTone: tg.enabled ? 'bg-emerald-500/15 text-emerald-500' : 'bg-slate-200 dark:bg-slate-800 text-slate-500',
      icon: <SlidersHorizontal className="w-4 h-4" />,
    },
    {
      id: 'ssh',
      title: 'SSH 配置',
      subtitle: showLocalSection ? '托管密钥 · 本机 GPU 配置' : 'SSH 托管密钥',
      badge: sshKeys?.ready ? '密钥就绪' : '待生成',
      badgeTone: sshKeys?.ready ? 'bg-emerald-500/15 text-emerald-500' : 'bg-amber-500/15 text-amber-500',
      icon: <KeyRound className="w-4 h-4" />,
    },
    {
      id: 'colab',
      title: 'Colab 配置',
      subtitle: '扩展开关 · CLI · 告警与日志',
      badge: colabEnabled ? '已启用' : '已关闭',
      badgeTone: colabEnabled ? 'bg-amber-500/15 text-amber-500' : 'bg-slate-200 dark:bg-slate-800 text-slate-500',
      icon: <Cloud className="w-4 h-4" />,
    },
  ];

  return (
    <div className="w-full space-y-6">
      {/* Top Page Header */}
      <div>
        <h2 className="text-lg font-bold tracking-tight">系统设置</h2>
        <p className="text-xs text-slate-500 dark:text-slate-400">
          按程序配置、SSH 密钥与 Colab 扩展分组管理运行参数
        </p>
      </div>

      {/* Grouped Navigation + Active Group Content */}
      <div className="flex flex-col lg:flex-row gap-6 items-start">
        {/* Mobile/Tablet 3-Tab Horizontal Bar */}
        <div className="w-full grid grid-cols-3 gap-2 lg:hidden">
          {navItems.map((item) => {
            const active = activeGroup === item.id;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => setActiveGroup(item.id)}
                className={`rounded-xl border px-3 py-2.5 text-left transition-colors cursor-pointer ${
                  active
                    ? 'border-amber-500/50 bg-amber-500/10 text-amber-500'
                    : 'border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 text-slate-600 dark:text-slate-300'
                }`}
              >
                <div className="flex items-center justify-between gap-1">
                  <span className="inline-flex items-center gap-1.5 text-xs font-semibold truncate">
                    {item.icon}
                    {item.title}
                  </span>
                </div>
                <div className="mt-1 flex items-center justify-between gap-1">
                  <span className={`text-[10px] px-1.5 py-0.5 rounded-full font-medium ${item.badgeTone}`}>
                    {item.badge}
                  </span>
                </div>
              </button>
            );
          })}
        </div>

        {/* Desktop Vertical Group Sidebar */}
        <aside className="hidden lg:block lg:w-60 shrink-0 space-y-2 sticky top-20">
          {navItems.map((item) => {
            const active = activeGroup === item.id;
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => setActiveGroup(item.id)}
                className={`w-full rounded-2xl border px-3.5 py-3 text-left transition-colors cursor-pointer ${
                  active
                    ? 'border-amber-500/50 bg-amber-500/10'
                    : 'border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 hover:bg-slate-50 dark:hover:bg-slate-900'
                }`}
              >
                <div className="flex items-center justify-between gap-2">
                  <span
                    className={`inline-flex items-center gap-2 text-sm font-semibold ${
                      active ? 'text-amber-500' : 'text-slate-800 dark:text-slate-100'
                    }`}
                  >
                    {item.icon}
                    {item.title}
                  </span>
                  <span className={`text-[10px] px-2 py-0.5 rounded-full font-medium shrink-0 ${item.badgeTone}`}>
                    {item.badge}
                  </span>
                </div>
                <div className="mt-1 text-[11px] text-slate-500 dark:text-slate-400">{item.subtitle}</div>
              </button>
            );
          })}
        </aside>

        {/* Active Group Panel */}
        <div className="w-full min-w-0 flex-1 space-y-5">
          {activeGroup === 'app' && (
            <>
              {/* Card 1: General Polling & Subprocess Global Proxy */}
              <form
                onSubmit={handleSaveAppGeneral}
                className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 pb-3 border-b border-slate-200 dark:border-slate-800">
                  <div>
                    <h3 className="text-base font-semibold flex items-center gap-2">
                      <SlidersHorizontal className="w-4 h-4 text-amber-500" /> 常规与全局代理
                    </h3>
                    <p className="text-xs text-slate-500 dark:text-slate-400 mt-0.5">
                      管理仪表盘轮询节奏及服务全局子进程网络代理（用于 Telegram 与 Colab；SSH 节点可单独覆盖）
                    </p>
                  </div>
                </div>

                <div className="space-y-4 text-xs">
                  <div className="max-w-sm">
                    <label className="block text-slate-500 dark:text-slate-400 mb-1">仪表盘自动轮询间隔 (秒, 0=关闭)</label>
                    <input
                      type="number"
                      min={0}
                      value={form.auto_refresh_sec}
                      onChange={(e) => setForm({ ...form, auto_refresh_sec: Number(e.target.value) })}
                      className={INPUT_CLASS}
                    />
                  </div>

                  <div className="pt-3 border-t border-slate-200 dark:border-slate-800">
                    <ProxyConfigFields
                      draft={proxyDraft}
                      onDraftChange={setProxyDraft}
                      noProxy={form.no_proxy}
                      onNoProxyChange={(v) => setForm({ ...form, no_proxy: v })}
                      advancedOpen={proxyAdvancedOpen}
                      onAdvancedOpenChange={setProxyAdvancedOpen}
                      validationError={proxyValidationErr}
                      onClearFeedback={() => {
                        setProxyValidationErr('');
                        setProxyResult(null);
                      }}
                      testResult={proxyResult}
                      onTest={handleTestProxy}
                      testing={testingProxy}
                      testButtonVariant="pill"
                      syncNoteSocksAllProxy
                    />
                  </div>
                </div>

                <div className="pt-1">
                  <button
                    type="submit"
                    disabled={saving}
                    className="inline-flex items-center gap-2 px-5 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
                  >
                    {saving ? <Loader2 className="w-4 h-4 animate-spin" /> : <Save className="w-4 h-4" />} 保存程序配置
                  </button>
                </div>
              </form>

              {/* Card 1.5: Global Jasna Default Directories */}
              <form
                onSubmit={handleSaveJasnaDefaults}
                className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4"
              >
                <div className="flex flex-wrap items-center justify-between gap-2 pb-3 border-b border-slate-200 dark:border-slate-800">
                  <div>
                    <h3 className="text-base font-semibold flex items-center gap-2">
                      <FolderOpen className="w-4 h-4 text-sky-500" /> 默认文件路径配置
                    </h3>
                    <p className="text-xs text-slate-500 dark:text-slate-400 mt-0.5">
                      作为所有算力节点与批量部署的默认目录基准。填写相对子目录名（如 <code className="font-mono">inputs</code>、<code className="font-mono">outputs</code>、<code className="font-mono">jasna-archive</code>）时，自动拼接到各节点的 <code className="font-mono">work_dir</code> 下。
                    </p>
                  </div>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3 text-xs">
                  <div>
                    <label className="block text-slate-500 dark:text-slate-400 mb-1">
                      默认节点工作目录 (work_dir)
                    </label>
                    <input
                      value={jasnaDefaults.work_dir}
                      onChange={(e) => setJasnaDefaults({ ...jasnaDefaults, work_dir: e.target.value })}
                      placeholder="~/jasna-work"
                      className={`${INPUT_CLASS} font-mono`}
                    />
                    <p className="mt-1 text-[11px] text-slate-500">本机与 SSH 默认工作区；Colab 固定为 /content</p>
                  </div>
                  <div>
                    <label className="block text-slate-500 dark:text-slate-400 mb-1">
                      Jasna 安装目录 (jasna_root)
                    </label>
                    <input
                      value={jasnaDefaults.jasna_root}
                      onChange={(e) => setJasnaDefaults({ ...jasnaDefaults, jasna_root: e.target.value })}
                      placeholder="/root/jasna-pipeline"
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 dark:text-slate-400 mb-1">
                      默认下载 / 输入目录 (download_dir)
                    </label>
                    <input
                      value={jasnaDefaults.download_dir}
                      onChange={(e) => setJasnaDefaults({ ...jasnaDefaults, download_dir: e.target.value })}
                      placeholder="inputs"
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 dark:text-slate-400 mb-1">
                      默认输出目录 (output_dir)
                    </label>
                    <input
                      value={jasnaDefaults.output_dir}
                      onChange={(e) => setJasnaDefaults({ ...jasnaDefaults, output_dir: e.target.value })}
                      placeholder="outputs"
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </div>
                  <div>
                    <label className="block text-slate-500 dark:text-slate-400 mb-1">
                      默认归档目录 (local_copy_dir)
                    </label>
                    <input
                      value={jasnaDefaults.local_copy_dir}
                      onChange={(e) => setJasnaDefaults({ ...jasnaDefaults, local_copy_dir: e.target.value })}
                      placeholder="jasna-archive"
                      className={`${INPUT_CLASS} font-mono`}
                    />
                  </div>
                </div>

                <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/50 p-3 text-[11px] font-mono space-y-1 text-slate-600 dark:text-slate-300">
                  <div>
                    <span className="text-slate-500">本机 / SSH 实际生效预览：</span>
                    输入 {resolvePreviewUnderWorkDir(jasnaDefaults.work_dir || '~/jasna-work', jasnaDefaults.download_dir, 'inputs')}
                    {' · '}
                    输出 {resolvePreviewUnderWorkDir(jasnaDefaults.work_dir || '~/jasna-work', jasnaDefaults.output_dir, 'outputs')}
                    {' · '}
                    归档 {resolvePreviewUnderWorkDir(jasnaDefaults.work_dir || '~/jasna-work', jasnaDefaults.local_copy_dir, 'jasna-archive')}
                  </div>
                  <div>
                    <span className="text-slate-500">Colab 实际生效预览：</span>
                    输入 {resolvePreviewUnderWorkDir('/content', jasnaDefaults.download_dir, 'inputs')}
                    {' · '}
                    输出 {resolvePreviewUnderWorkDir('/content', jasnaDefaults.output_dir, 'outputs')}
                    {' · '}
                    归档 {resolvePreviewUnderWorkDir('/content', jasnaDefaults.local_copy_dir, 'jasna-archive')}
                  </div>
                </div>

                <div className="pt-1">
                  <button
                    type="submit"
                    disabled={saving}
                    className="inline-flex items-center gap-2 px-5 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
                  >
                    {saving ? <Loader2 className="w-4 h-4 animate-spin" /> : <Save className="w-4 h-4" />} 保存默认路径
                  </button>
                </div>
              </form>

              {/* Card 2: Telegram Notification Card */}
              <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-5">
                <div className="flex flex-wrap items-center justify-between gap-3 pb-3 border-b border-slate-200 dark:border-slate-800">
                  <div className="flex items-center gap-2.5">
                    <div className="p-2 rounded-xl bg-sky-500/15 text-sky-500 dark:text-sky-400">
                      <Bell className="w-5 h-5" />
                    </div>
                    <div>
                      <div className="flex items-center gap-2">
                        <h3 className="text-base font-semibold">Telegram 通知推送</h3>
                        <span
                          className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${
                            tg.enabled
                              ? 'bg-emerald-500/20 text-emerald-700 dark:text-emerald-400'
                              : 'bg-slate-200 dark:bg-slate-700/60 text-slate-600 dark:text-slate-400'
                          }`}
                        >
                          {tg.enabled ? '已开启' : '未开启'}
                        </span>
                      </div>
                      <p className="text-xs text-slate-500 dark:text-slate-400">
                        后台抢卡创建成功、任务完成、设备释放与余额告警实时推送到 Telegram（自动复用上方代理或系统环境代理）
                      </p>
                    </div>
                  </div>

                  <SwitchToggle
                    checked={tg.enabled}
                    onChange={(next) => setForm({ ...form, telegram: { ...tg, enabled: next } })}
                    label="启用 Telegram 通知"
                    color="emerald"
                  />
                </div>

                <div className="grid grid-cols-1 lg:grid-cols-12 gap-5 text-xs">
                  {/* Credentials & Actions */}
                  <div className="lg:col-span-5 space-y-3.5">
                    <div>
                      <div className="flex items-center justify-between mb-1">
                        <label className="text-slate-500">Bot Token (向 @BotFather 申请)</label>
                        {meta.telegram_token_set && !clearToken && (
                          <button
                            type="button"
                            onClick={() => {
                              setClearToken(true);
                              setForm({ ...form, telegram: { ...tg, bot_token: '' } });
                            }}
                            className="inline-flex items-center gap-1 text-[11px] text-rose-400 hover:underline cursor-pointer"
                          >
                            <Trash2 className="w-3 h-3" /> 清除已存 Token
                          </button>
                        )}
                      </div>
                      <input
                        type="password"
                        value={tg.bot_token}
                        onChange={(e) => {
                          setClearToken(false);
                          setForm({ ...form, telegram: { ...tg, bot_token: e.target.value } });
                        }}
                        placeholder={
                          meta.telegram_token_set && !clearToken
                            ? `已安全保存 (${meta.telegram_token_masked})，留空保持不变`
                            : '例如：123456789:AAH...'
                        }
                        className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                      />
                    </div>

                    <div>
                      <div className="flex items-center justify-between mb-1">
                        <label className="text-slate-500">Chat ID (接收通知的个人或群组 ID)</label>
                        <button
                          type="button"
                          onClick={handleDetectChats}
                          disabled={detectingChats}
                          className="inline-flex items-center gap-1 text-sky-400 hover:underline cursor-pointer disabled:opacity-50"
                        >
                          {detectingChats ? <Loader2 className="w-3 h-3 animate-spin" /> : <Search className="w-3 h-3" />}
                          自动获取 Chat ID
                        </button>
                      </div>
                      <input
                        value={tg.chat_id}
                        onChange={(e) => setForm({ ...form, telegram: { ...tg, chat_id: e.target.value } })}
                        placeholder="例如：123456789 或 -1001234567890"
                        className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                      />
                      {detectedChats.length > 0 && (
                        <div className="mt-2 flex flex-wrap gap-1.5">
                          {detectedChats.map((c) => (
                            <button
                              key={c.chat_id}
                              type="button"
                              onClick={() => setForm({ ...form, telegram: { ...tg, chat_id: c.chat_id } })}
                              className="text-[11px] px-2.5 py-1 rounded-lg border border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300 hover:bg-sky-500/20 cursor-pointer"
                            >
                              {c.title || c.username || c.type} ({c.chat_id})
                            </button>
                          ))}
                        </div>
                      )}
                    </div>

                    <div>
                      <button
                        type="button"
                        onClick={() => setTgAdvancedOpen((v) => !v)}
                        className="inline-flex items-center gap-1 text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 cursor-pointer"
                      >
                        {tgAdvancedOpen ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
                        高级选项（群话题 Thread ID / 反代地址 / 静音）
                      </button>

                      {tgAdvancedOpen && (
                        <div className="mt-2.5 p-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 space-y-2.5">
                          <div>
                            <label className="block text-slate-500 dark:text-slate-400 mb-1">Topic Message Thread ID (可选)</label>
                            <input
                              value={tg.message_thread_id}
                              onChange={(e) => setForm({ ...form, telegram: { ...tg, message_thread_id: e.target.value } })}
                              placeholder="超级群话题 ID"
                              className={`${INPUT_SM_CLASS} font-mono`}
                            />
                          </div>
                          <div>
                            <label className="block text-slate-500 dark:text-slate-400 mb-1">自定义 API Base URL (可选反代)</label>
                            <input
                              value={tg.api_base_url}
                              onChange={(e) => setForm({ ...form, telegram: { ...tg, api_base_url: e.target.value } })}
                              placeholder="默认 https://api.telegram.org"
                              className={`${INPUT_SM_CLASS} font-mono`}
                            />
                          </div>
                          <label className="inline-flex items-center gap-2 cursor-pointer">
                            <input
                              type="checkbox"
                              checked={tg.silent}
                              onChange={(e) => setForm({ ...form, telegram: { ...tg, silent: e.target.checked } })}
                              className={CHECKBOX_CLASS}
                            />
                            <span>静音推送 (disable_notification)</span>
                          </label>
                        </div>
                      )}
                    </div>

                    {tgFeedback && (
                      <div
                        className={`rounded-xl border p-2.5 text-xs ${
                          tgFeedback.ok
                            ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                            : 'border-rose-500/40 bg-rose-500/10 text-rose-600 dark:text-rose-300'
                        }`}
                      >
                        {tgFeedback.msg}
                      </div>
                    )}

                    <div className="flex flex-wrap items-center gap-2 pt-1">
                      <button
                        type="button"
                        disabled={saving}
                        onClick={() => void handleSaveTelegram()}
                        className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                      >
                        {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
                        保存通知配置
                      </button>
                      <button
                        type="button"
                        disabled={testingTg}
                        onClick={handleTestTelegram}
                        className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl border border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300 hover:bg-sky-500/20 font-medium cursor-pointer disabled:opacity-50"
                      >
                        {testingTg ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Send className="w-3.5 h-3.5" />}
                        发送测试通知
                      </button>
                    </div>
                  </div>

                  {/* Selectable Notification Types Matrix */}
                  <div className="lg:col-span-7 space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-semibold text-slate-700 dark:text-slate-200">可选通知类型</span>
                      <div className="flex items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => applyNotifyPreset('core')}
                          className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          仅核心
                        </button>
                        <button
                          type="button"
                          onClick={() => applyNotifyPreset('all')}
                          className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          全选
                        </button>
                        <button
                          type="button"
                          onClick={() => applyNotifyPreset('none')}
                          className="px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          全不选
                        </button>
                      </div>
                    </div>

                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                      {NOTIFY_TYPES.map((item) => {
                        const checked = tg[item.key];
                        return (
                          <label
                            key={item.key}
                            className={`flex items-start justify-between gap-3 p-3 rounded-xl border cursor-pointer transition-colors ${
                              checked
                                ? 'border-amber-500/40 bg-amber-500/5'
                                : 'border-slate-200 dark:border-slate-800 bg-slate-50/60 dark:bg-slate-950/50'
                            }`}
                          >
                            <div className="min-w-0">
                              <div className="font-semibold text-slate-900 dark:text-slate-100 flex items-center gap-1.5">
                                <span>{item.label}</span>
                                {item.core && (
                                  <span className="text-[10px] px-1.5 py-0.5 rounded bg-sky-500/15 text-sky-600 dark:text-sky-400">核心</span>
                                )}
                              </div>
                              <div className="text-[11px] text-slate-500 dark:text-slate-400 mt-0.5 leading-snug">
                                {item.desc}
                              </div>
                            </div>
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={(e) =>
                                setForm({
                                  ...form,
                                  telegram: { ...tg, [item.key]: e.target.checked },
                                })
                              }
                              className={`${CHECKBOX_CLASS} mt-0.5`}
                            />
                          </label>
                        );
                      })}
                    </div>

                    <div className="flex flex-wrap items-center justify-between gap-3 p-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60">
                      <div className="min-w-0">
                        <div className="font-semibold text-slate-900 dark:text-slate-100">
                          进度看板刷新间隔（秒）
                        </div>
                        <div className="text-[11px] text-slate-500 dark:text-slate-400 mt-0.5">
                          原地编辑同一条消息防刷屏，建议 10~30 秒（允许 5~300 秒）
                        </div>
                      </div>
                      <input
                        type="number"
                        min={5}
                        max={300}
                        step={1}
                        disabled={!tg.notify_task_progress}
                        value={tg.task_progress_interval_sec ?? 15}
                        onChange={(e) => {
                          const nextVal = e.target.value === '' ? 15 : Number(e.target.value);
                          setForm({
                            ...form,
                            telegram: {
                              ...tg,
                              task_progress_interval_sec: Number.isFinite(nextVal) ? nextVal : 15,
                            },
                          });
                        }}
                        className="w-24 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono text-right disabled:opacity-50"
                      />
                    </div>
                  </div>
                </div>

                {/* Recent Telegram Delivery Records */}
                <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-2">
                  <div className="flex items-center justify-between text-xs">
                    <span className="font-semibold text-slate-500">最近推送审计记录 ({tgRecords.length})</span>
                      <button
                        type="button"
                        onClick={() => api.telegramRecords().then((r) => setTgRecords(r.records || []))}
                        className="text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 inline-flex items-center gap-1 cursor-pointer"
                      >
                        <RefreshCw className="w-3 h-3" /> 刷新
                      </button>
                    </div>
                    {tgRecords.length === 0 ? (
                      <div className="text-[11px] text-slate-500">本次服务启动后暂无推送记录</div>
                    ) : (
                      <div className="divide-y divide-slate-200 dark:divide-slate-800 max-h-40 overflow-y-auto text-[11px]">
                        {tgRecords.map((rec) => (
                          <div key={rec.id} className="py-1.5 flex items-center justify-between gap-3">
                            <div className="flex items-center gap-2 min-w-0">
                              <span
                                className={`px-1.5 py-0.5 rounded font-mono ${
                                  rec.success
                                    ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-400'
                                    : 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                                }`}
                              >
                                {rec.success ? '成功' : '失败'}
                              </span>
                              <span className="font-mono text-slate-500 dark:text-slate-400">{rec.event_type}</span>
                              <span className="truncate text-slate-800 dark:text-slate-200">{rec.title}</span>
                              {rec.error && <span className="text-rose-600 dark:text-rose-400 truncate">({rec.error})</span>}
                            </div>
                          <span className="font-mono text-slate-500 shrink-0">
                            {new Date(rec.sent_at).toLocaleTimeString()}
                          </span>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              </div>
            </>
          )}

          {activeGroup === 'ssh' && (
            <>
              {/* Card 1: SSH Managed Key Manager */}
              <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h3 className="text-base font-semibold flex items-center gap-2">
                    <KeyRound className="w-4 h-4 text-emerald-400" /> SSH 密钥托管 (Web 终端与远程连接)
                  </h3>
                  <button
                    type="button"
                    onClick={handleGenerateKey}
                    className="px-3 py-1.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-xs font-semibold cursor-pointer"
                  >
                    一键生成 Ed25519 密钥
                  </button>
                </div>

                {sshKeys?.warning && (
                  <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-200">
                    {sshKeys.warning}
                  </div>
                )}

                <div className="space-y-2.5 text-xs">
                  {sshKeys?.keys?.map((k) => (
                    <div
                      key={k.path}
                      className={`rounded-xl border p-3 space-y-1.5 ${
                        k.supported ? 'border-emerald-500/30 bg-emerald-500/5' : 'border-rose-500/30 bg-rose-500/5'
                      }`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-mono font-semibold truncate">{k.path}</span>
                        <span className={k.supported ? 'text-emerald-600 dark:text-emerald-400 flex items-center gap-1' : 'text-rose-600 dark:text-rose-400'}>
                          {k.supported && <CheckCircle2 className="w-3.5 h-3.5" />}
                          {k.key_type || '未知'} ({k.source})
                        </span>
                      </div>
                      {k.note && <div className="text-rose-600 dark:text-rose-300">{k.note}</div>}
                      {k.public_key && (
                        <div className="flex items-center justify-between gap-2 pt-0.5">
                          <div className="font-mono text-[10px] text-slate-400 truncate">{k.public_key}</div>
                          <button
                            type="button"
                            onClick={() => void handleCopyPublicKey(k.public_key!)}
                            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-[11px] shrink-0 cursor-pointer"
                          >
                            <Copy className="w-3 h-3" /> 复制公钥
                          </button>
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              </div>

              {/* Card 2: Local Linux GPU Node (always visible when supported or enabled) */}
              {showLocalSection && (
                <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="text-base font-semibold flex items-center gap-2">
                      <Cpu className="w-4 h-4 text-emerald-500" /> 本机 Linux GPU 节点 (local::host)
                    </h3>
                    <span
                      className={`px-2 py-0.5 rounded-full text-[10px] font-medium ${
                        localSupported
                          ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                          : 'bg-slate-200 dark:bg-slate-500/20 text-slate-600 dark:text-slate-400'
                      }`}
                    >
                      {localSupported ? `宿主机就绪 (${hostOS})` : `仅 Linux 宿主机支持（当前 ${hostOS || '非 Linux'}）`}
                    </span>
                  </div>

                  <LocalNodeForm
                    initialNode={localNode}
                    supported={localSupported}
                    hostOS={hostOS}
                    showEnabledToggle={true}
                    onSaved={(saved) => {
                      setLocalNode(saved);
                      onUpdated();
                    }}
                  />
                </div>
              )}
            </>
          )}

          {activeGroup === 'colab' && (
            <>
              {/* Card 1: Google Colab Extension Master Toggle */}
              <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <h3 className="text-base font-semibold flex items-center gap-2">
                      <Cloud className="w-4 h-4 text-amber-500" /> Google Colab 扩展开关
                    </h3>
                    <p className="text-xs text-slate-500 dark:text-slate-400 mt-0.5">
                      开启后将在全站显示 Colab 账号配额、工作台、包管理与会话创建入口；关闭后仅管理本机或私有 SSH GPU 节点
                    </p>
                  </div>

                  <div className="px-3.5 py-2 rounded-xl border border-amber-500/30 bg-amber-500/10">
                    <SwitchToggle
                      checked={colabEnabled}
                      disabled={saving}
                      color="amber"
                      label="启用 Google Colab 扩展"
                      onChange={(next) => {
                        setForm({ ...form, colab_enabled: next });
                        void persistSection(
                          { colab_enabled: next },
                          { successTitle: next ? '已启用 Google Colab 扩展' : '已关闭 Google Colab 扩展' }
                        );
                      }}
                    />
                  </div>
                </div>

                {!colabEnabled && (
                  <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="text-slate-500 dark:text-slate-400">
                      Google Colab 扩展当前已关闭，相关 CLI 与告警配置已默认折叠。
                    </span>
                    <button
                      type="button"
                      onClick={() => setShowDisabledColabAdvanced((v) => !v)}
                      className="inline-flex items-center gap-1 text-amber-600 dark:text-amber-500 hover:underline font-medium cursor-pointer"
                    >
                      {showDisabledColabAdvanced ? (
                        <>
                          <ChevronUp className="w-3.5 h-3.5" /> 收起底层配置
                        </>
                      ) : (
                        <>
                          <ChevronDown className="w-3.5 h-3.5" /> 展开查看底层配置
                        </>
                      )}
                    </button>
                  </div>
                )}
              </div>

              {(colabEnabled || showDisabledColabAdvanced) && (
                <>
                  {/* Card 2: Colab CLI, Auth & Alerts */}
                  <form
                    onSubmit={handleSaveColab}
                    className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 pb-3 border-b border-slate-200 dark:border-slate-800">
                      <h3 className="text-base font-semibold flex items-center gap-2">
                        <Shield className="w-4 h-4 text-amber-500" /> Colab CLI、认证与告警
                      </h3>
                      <button
                        type="button"
                        onClick={handleCheckUpdate}
                        className="text-xs px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                      >
                        检查 CLI 更新
                      </button>
                    </div>
                    {updateMsg && (
                      <div className="text-xs text-sky-700 dark:text-sky-400 bg-sky-500/10 rounded-lg p-2">{updateMsg}</div>
                    )}

                    <div className="space-y-3 text-xs">
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div>
                          <label className="block text-slate-500 dark:text-slate-400 mb-1">
                            colab 可执行文件路径{' '}
                            <span className="font-mono">
                              ({meta.bin_found ? `已解析: ${meta.resolved_bin}` : '未找到'})
                            </span>
                          </label>
                          <input
                            value={form.colab_bin}
                            onChange={(e) => setForm({ ...form, colab_bin: e.target.value })}
                            placeholder="留空自动从 PATH 探测"
                            className={`${INPUT_CLASS} font-mono`}
                          />
                        </div>

                        <div>
                          <label className="block text-slate-500 dark:text-slate-400 mb-1">全局认证方式 (--auth)</label>
                          <select
                            value={form.auth_mode}
                            onChange={(e) => setForm({ ...form, auth_mode: e.target.value as 'oauth2' | 'adc' })}
                            className={SELECT_CLASS}
                          >
                            <option value="oauth2">oauth2 (默认浏览器授权)</option>
                            <option value="adc">adc (gcloud ADC 凭据)</option>
                          </select>
                        </div>
                      </div>

                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div>
                          <label className="block text-slate-500 dark:text-slate-400 mb-1">
                            自定义会话状态文件路径 (--config，留空共享默认 ~/.config/colab-cli/sessions.json)
                          </label>
                          <input
                            value={form.session_config_path}
                            onChange={(e) => setForm({ ...form, session_config_path: e.target.value })}
                            placeholder={meta.session_file_path}
                            className={`${INPUT_CLASS} font-mono`}
                          />
                        </div>

                        <div>
                          <label className="block text-slate-500 dark:text-slate-400 mb-1">自定义 OAuth Client Config (-c, 可选)</label>
                          <input
                            value={form.oauth_config_path}
                            onChange={(e) => setForm({ ...form, oauth_config_path: e.target.value })}
                            placeholder="~/.colab-cli-oauth-config.json"
                            className={`${INPUT_CLASS} font-mono`}
                          />
                        </div>
                      </div>

                      <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-2.5">
                        <div className="flex items-center gap-1.5 font-semibold text-slate-700 dark:text-slate-200">
                          <span>Colab 回收时长与告警阈值</span>
                          <HelpTooltip
                            align="left"
                            content={`回收时长用于计算各套餐 Colab 设备剩余可用时间、回收倒计时与临近回收预警（支持小数，如 3.5 小时）；默认 Pro+ / Ultra 为 ${COLAB_RUNTIME_HOURS_PRO_PLUS} 小时，Pro 及其他为 ${COLAB_RUNTIME_HOURS_STANDARD} 小时。`}
                          />
                        </div>

                        <div className="grid grid-cols-2 lg:grid-cols-4 gap-3">
                          <div>
                            <label className="flex items-center gap-1 text-slate-500 dark:text-slate-400 mb-1">
                              <span>Pro+ / Ultra 回收时长</span>
                              <HelpTooltip
                                align="left"
                                content="Pro+ / Google AI Ultra 套餐单次运行时回收上限（默认 24 小时，支持 0.5h 小数，范围 0.5–72 小时）。"
                              />
                            </label>
                            <div className="relative">
                              <input
                                type="number"
                                min={MIN_COLAB_RUNTIME_HOURS}
                                max={MAX_COLAB_RUNTIME_HOURS}
                                step="0.5"
                                value={form.colab_runtime_hours_pro_plus ?? COLAB_RUNTIME_HOURS_PRO_PLUS}
                                onChange={(e) =>
                                  setForm({
                                    ...form,
                                    colab_runtime_hours_pro_plus: Number(e.target.value),
                                  })
                                }
                                className={`${INPUT_SM_CLASS} font-mono pr-11`}
                              />
                              <span className="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-[11px] text-slate-400">
                                小时
                              </span>
                            </div>
                          </div>

                          <div>
                            <label className="flex items-center gap-1 text-slate-500 dark:text-slate-400 mb-1">
                              <span>Pro 及其他回收时长</span>
                              <HelpTooltip
                                align="center"
                                content="Pro、Pay-As-You-Go 及免费套餐单次运行时回收上限（默认 4 小时，支持小数如 3.5 小时，范围 0.5–72 小时）。"
                              />
                            </label>
                            <div className="relative">
                              <input
                                type="number"
                                min={MIN_COLAB_RUNTIME_HOURS}
                                max={MAX_COLAB_RUNTIME_HOURS}
                                step="0.5"
                                value={form.colab_runtime_hours_pro ?? COLAB_RUNTIME_HOURS_STANDARD}
                                onChange={(e) =>
                                  setForm({
                                    ...form,
                                    colab_runtime_hours_pro: Number(e.target.value),
                                  })
                                }
                                className={`${INPUT_SM_CLASS} font-mono pr-11`}
                              />
                              <span className="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-[11px] text-slate-400">
                                小时
                              </span>
                            </div>
                          </div>

                          <div>
                            <label className="flex items-center gap-1 text-slate-500 dark:text-slate-400 mb-1">
                              <span>低余额告警阈值</span>
                              <HelpTooltip
                                align="center"
                                content="账号剩余计算单元低于该值时触发低余额告警（0 表示关闭，单位 CU）。"
                              />
                            </label>
                            <div className="relative">
                              <input
                                type="number"
                                min={0}
                                step="0.5"
                                value={form.alert_low_balance}
                                onChange={(e) => setForm({ ...form, alert_low_balance: Number(e.target.value) })}
                                className={`${INPUT_SM_CLASS} font-mono pr-10`}
                              />
                              <span className="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-[11px] text-slate-400">
                                CU
                              </span>
                            </div>
                          </div>

                          <div>
                            <label className="flex items-center gap-1 text-slate-500 dark:text-slate-400 mb-1">
                              <span>运行时长预警间隔</span>
                              <HelpTooltip
                                align="right"
                                content={`每运行满设定间隔及最后剩余 30 分钟各预警一次（0 = 关闭，最大 24 小时；当前上限：Pro+ / Ultra ${formatRuntimeHours(form.colab_runtime_hours_pro_plus ?? COLAB_RUNTIME_HOURS_PRO_PLUS)}h，Pro 及其他 ${formatRuntimeHours(form.colab_runtime_hours_pro ?? COLAB_RUNTIME_HOURS_STANDARD)}h）。`}
                              />
                            </label>
                            <div className="relative">
                              <input
                                type="number"
                                min={0}
                                max={24}
                                step={1}
                                value={form.runtime_alert_interval_hours ?? 6}
                                onChange={(e) =>
                                  setForm({
                                    ...form,
                                    runtime_alert_interval_hours: Math.max(
                                      0,
                                      Math.min(24, Math.floor(Number(e.target.value) || 0))
                                    ),
                                  })
                                }
                                className={`${INPUT_SM_CLASS} font-mono pr-11`}
                              />
                              <span className="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 text-[11px] text-slate-400">
                                小时
                              </span>
                            </div>
                          </div>
                        </div>
                      </div>

                      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3">
                        <label className="flex items-start gap-2.5 cursor-pointer text-xs">
                          <input
                            type="checkbox"
                            checked={Boolean(form.colab_block_stop_when_jasna_running)}
                            onChange={(e) =>
                              setForm({
                                ...form,
                                colab_block_stop_when_jasna_running: e.target.checked,
                              })
                            }
                            className="mt-0.5 rounded accent-amber-500 cursor-pointer shrink-0"
                          />
                          <div className="min-w-0">
                            <div className="font-semibold text-slate-800 dark:text-slate-100">
                              运行 Jasna 任务时禁止释放 Colab 设备
                            </div>
                            <div className="text-[11px] text-slate-500 dark:text-slate-400 mt-0.5 leading-relaxed">
                              开启后，当前节点只要存在运行中或调度中的 Jasna 任务，将直接禁止点击「停止并释放 Colab」（后端停止接口同步拦截）；关闭时，点击释放仍会弹出双重高危确认提示。
                            </div>
                          </div>
                        </label>
                      </div>

                      {(() => {
                        const proPlusHoursEff =
                          Number(form.colab_runtime_hours_pro_plus) > 0
                            ? Number(form.colab_runtime_hours_pro_plus)
                            : COLAB_RUNTIME_HOURS_PRO_PLUS;
                        const proHoursEff =
                          Number(form.colab_runtime_hours_pro) > 0
                            ? Number(form.colab_runtime_hours_pro)
                            : COLAB_RUNTIME_HOURS_STANDARD;
                        const isProPlusTab = policyTierTab === 'pro_plus';
                        const activeLimitsKey = isProPlusTab
                          ? 'colab_dispatch_min_remaining_minutes_pro_plus'
                          : 'colab_dispatch_min_remaining_minutes_pro';
                        const activeReleaseKey = isProPlusTab
                          ? 'colab_auto_release_idle_devices_pro_plus'
                          : 'colab_auto_release_idle_devices_pro';
                        const activeLimits = form[activeLimitsKey] || {};
                        const activeRelease = form[activeReleaseKey] || {};
                        const activeTierMaxHours = isProPlusTab ? proPlusHoursEff : proHoursEff;
                        const activeTierMaxMinutes = Math.round(activeTierMaxHours * 60);

                        const proPlusRuleCount = Object.values(
                          form.colab_dispatch_min_remaining_minutes_pro_plus || {}
                        ).filter((m) => m > 0).length;
                        const proRuleCount = Object.values(
                          form.colab_dispatch_min_remaining_minutes_pro || {}
                        ).filter((m) => m > 0).length;

                        const updateTierDeviceMinutes = (deviceId: string, nextHours: number, nextMinutes: number) => {
                          const safeH = Math.max(
                            0,
                            Math.min(MAX_COLAB_RUNTIME_HOURS, Math.floor(Number.isFinite(nextHours) ? nextHours : 0))
                          );
                          const safeM =
                            safeH >= MAX_COLAB_RUNTIME_HOURS
                              ? 0
                              : Math.max(0, Math.min(59, Math.floor(Number.isFinite(nextMinutes) ? nextMinutes : 0)));
                          const total = safeH * 60 + safeM;
                          const nextLimits = { ...(form[activeLimitsKey] || {}) };
                          const nextRelease = { ...(form[activeReleaseKey] || {}) };
                          if (total <= 0) {
                            delete nextLimits[deviceId];
                            delete nextRelease[deviceId];
                          } else {
                            nextLimits[deviceId] = total;
                          }
                          setForm({
                            ...form,
                            [activeLimitsKey]: nextLimits,
                            [activeReleaseKey]: nextRelease,
                          });
                        };

                        const toggleTierAutoRelease = (deviceId: string, enabledFlag: boolean) => {
                          const curTotal = Math.floor(activeLimits[deviceId] || 0);
                          const nextRelease = { ...(form[activeReleaseKey] || {}) };
                          if (enabledFlag && curTotal > 0) {
                            nextRelease[deviceId] = true;
                          } else {
                            delete nextRelease[deviceId];
                          }
                          setForm({
                            ...form,
                            [activeReleaseKey]: nextRelease,
                          });
                        };

                        const clearTierRules = () => {
                          setForm({
                            ...form,
                            [activeLimitsKey]: {},
                            [activeReleaseKey]: {},
                          });
                        };

                        return (
                          <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-3">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <div className="flex items-center gap-1.5 font-semibold text-slate-700 dark:text-slate-200">
                                <span>任务派发下限与空闲自动释放（按账号等级自动识别）</span>
                                <HelpTooltip
                                  align="left"
                                  content="系统会根据设备所属 Colab 账号的订阅等级（Ultra / Pro+ 归入「Pro+ / Ultra 档位」，Pro / Pay-As-You-Go / Free 归入「Pro 及其他档位」）自动匹配对应策略，无需逐个账号重复配置。"
                                />
                              </div>
                              {(isProPlusTab ? proPlusRuleCount : proRuleCount) > 0 && (
                                <button
                                  type="button"
                                  onClick={clearTierRules}
                                  className="text-[11px] text-slate-400 hover:text-rose-500 cursor-pointer"
                                >
                                  清空当前档位限制
                                </button>
                              )}
                            </div>

                            <div className="text-[11px] text-slate-500 dark:text-slate-400 leading-relaxed">
                              按套餐档位 + 机型设置停止派发剩余时长（最小精度 1 分钟，0 时 0 分表示不限制）；开启「空闲自动释放」后，对应档位下完全空闲且剩余时长低于阈值的设备将自动停止释放。
                            </div>

                            {/* Tier Switcher */}
                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                              <button
                                type="button"
                                onClick={() => setPolicyTierTab('pro_plus')}
                                className={`flex items-center justify-between gap-2 px-3 py-2 rounded-xl border text-left transition-colors cursor-pointer ${
                                  isProPlusTab
                                    ? 'border-amber-500/60 bg-amber-500/10 text-amber-700 dark:text-amber-300'
                                    : 'border-slate-200 dark:border-slate-800 bg-slate-50/60 dark:bg-slate-950/40 text-slate-600 dark:text-slate-400 hover:border-slate-300 dark:hover:border-slate-700'
                                }`}
                              >
                                <div className="min-w-0">
                                  <div className="font-semibold text-xs">Pro+ / Ultra 档位</div>
                                  <div className="text-[10px] opacity-80">
                                    参考上限 {formatRuntimeHours(proPlusHoursEff)}h · 适用于 Google AI Ultra / Colab Pro+
                                  </div>
                                </div>
                                <span className="px-2 py-0.5 rounded-full text-[10px] font-mono bg-slate-200/70 dark:bg-slate-800 shrink-0">
                                  {proPlusRuleCount} 条规则
                                </span>
                              </button>

                              <button
                                type="button"
                                onClick={() => setPolicyTierTab('pro')}
                                className={`flex items-center justify-between gap-2 px-3 py-2 rounded-xl border text-left transition-colors cursor-pointer ${
                                  !isProPlusTab
                                    ? 'border-amber-500/60 bg-amber-500/10 text-amber-700 dark:text-amber-300'
                                    : 'border-slate-200 dark:border-slate-800 bg-slate-50/60 dark:bg-slate-950/40 text-slate-600 dark:text-slate-400 hover:border-slate-300 dark:hover:border-slate-700'
                                }`}
                              >
                                <div className="min-w-0">
                                  <div className="font-semibold text-xs">Pro 及其他档位</div>
                                  <div className="text-[10px] opacity-80">
                                    参考上限 {formatRuntimeHours(proHoursEff)}h · 适用于 Pro / PAYG / 免费账号
                                  </div>
                                </div>
                                <span className="px-2 py-0.5 rounded-full text-[10px] font-mono bg-slate-200/70 dark:bg-slate-800 shrink-0">
                                  {proRuleCount} 条规则
                                </span>
                              </button>
                            </div>

                            <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2.5">
                              {COLAB_DISPATCH_LIMIT_DEVICE_TYPES.map((dt) => {
                                const totalMins = Math.max(0, Math.floor(activeLimits[dt.id] || 0));
                                const hoursPart = Math.floor(totalMins / 60);
                                const minsPart = totalMins % 60;
                                const hasLimit = totalMins > 0;
                                const autoReleaseOn = hasLimit && Boolean(activeRelease[dt.id]);
                                const exceedsTierCap = hasLimit && totalMins >= activeTierMaxMinutes;

                                return (
                                  <div
                                    key={dt.id}
                                    className={`rounded-xl border p-2.5 space-y-2 transition-colors ${
                                      exceedsTierCap
                                        ? 'border-rose-500/50 bg-rose-500/5 dark:bg-rose-500/10'
                                        : autoReleaseOn
                                        ? 'border-amber-500/40 bg-amber-500/5 dark:bg-amber-500/10'
                                        : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/40'
                                    }`}
                                  >
                                    <div className="flex items-center justify-between gap-1.5">
                                      <div className="flex items-center gap-1.5 min-w-0">
                                        <span className="font-mono font-semibold text-[11px] text-slate-700 dark:text-slate-200">
                                          {dt.label}
                                        </span>
                                        <span className="text-[10px] text-slate-400 truncate">{dt.hint}</span>
                                      </div>
                                      <div className="flex items-center gap-1.5 shrink-0">
                                        <span className="text-[10px] font-mono text-slate-500 dark:text-slate-400">
                                          {hasLimit ? formatMinutesCN(totalMins) : '不限制'}
                                        </span>
                                        {hasLimit && (
                                          <button
                                            type="button"
                                            onClick={() => updateTierDeviceMinutes(dt.id, 0, 0)}
                                            className="text-[10px] text-slate-400 hover:text-rose-500 cursor-pointer"
                                          >
                                            清空
                                          </button>
                                        )}
                                      </div>
                                    </div>

                                    <div className="flex items-center gap-1.5">
                                      <span className="text-[11px] text-slate-500 dark:text-slate-400 shrink-0">停发</span>
                                      <div className="relative flex-1 min-w-0">
                                        <input
                                          type="number"
                                          min={0}
                                          max={MAX_COLAB_RUNTIME_HOURS}
                                          step={1}
                                          value={hoursPart || ''}
                                          placeholder="0"
                                          onChange={(e) => {
                                            const raw = e.target.value;
                                            const nextH = raw === '' ? 0 : Math.floor(Number(raw) || 0);
                                            updateTierDeviceMinutes(dt.id, nextH, minsPart);
                                          }}
                                          className={`${INPUT_SM_CLASS} font-mono pr-6`}
                                        />
                                        <span className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 text-[10px] text-slate-400">
                                          时
                                        </span>
                                      </div>
                                      <div className="relative flex-1 min-w-0">
                                        <input
                                          type="number"
                                          min={0}
                                          max={hoursPart >= MAX_COLAB_RUNTIME_HOURS ? 0 : 59}
                                          step={1}
                                          disabled={hoursPart >= MAX_COLAB_RUNTIME_HOURS}
                                          value={minsPart || ''}
                                          placeholder="0"
                                          onChange={(e) => {
                                            const raw = e.target.value;
                                            const nextM = raw === '' ? 0 : Math.floor(Number(raw) || 0);
                                            updateTierDeviceMinutes(dt.id, hoursPart, nextM);
                                          }}
                                          className={`${INPUT_SM_CLASS} font-mono pr-6 disabled:opacity-50`}
                                        />
                                        <span className="pointer-events-none absolute right-2 top-1/2 -translate-y-1/2 text-[10px] text-slate-400">
                                          分
                                        </span>
                                      </div>
                                    </div>

                                    {exceedsTierCap && (
                                      <div className="flex items-start gap-1 text-[10px] text-rose-500 dark:text-rose-400 leading-snug">
                                        <AlertTriangle className="w-3 h-3 mt-0.5 shrink-0" />
                                        <span>
                                          已达当前档位回收上限 ({formatMinutesShort(activeTierMaxMinutes)})，设备创建后可能立即不派发
                                          {autoReleaseOn ? '或被自动回收' : ''}
                                        </span>
                                      </div>
                                    )}

                                    <div className="pt-1.5 border-t border-slate-200/70 dark:border-slate-800/70 flex items-center justify-between gap-2">
                                      <div className="min-w-0">
                                        <div className="text-[11px] font-medium text-slate-700 dark:text-slate-200">
                                          空闲自动释放
                                        </div>
                                        <div
                                          className={`text-[10px] truncate ${
                                            autoReleaseOn
                                              ? 'text-amber-600 dark:text-amber-400'
                                              : 'text-slate-400'
                                          }`}
                                        >
                                          {!hasLimit
                                            ? '设时长后可开'
                                            : autoReleaseOn
                                            ? `低于 ${formatMinutesShort(totalMins)} 释放`
                                            : '仅停发不释放'}
                                        </div>
                                      </div>
                                      <SwitchToggle
                                        checked={autoReleaseOn}
                                        disabled={!hasLimit}
                                        onChange={(next) => toggleTierAutoRelease(dt.id, next)}
                                      />
                                    </div>
                                  </div>
                                );
                              })}
                            </div>
                          </div>
                        );
                      })()}
                    </div>

                    <div className="pt-1">
                      <button
                        type="submit"
                        disabled={saving}
                        className="inline-flex items-center gap-2 px-5 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
                      >
                        {saving ? <Loader2 className="w-4 h-4 animate-spin" /> : <Save className="w-4 h-4" />} 保存 Colab 配置
                      </button>
                    </div>
                  </form>

                  {/* Card 3: Shortcut to Unified Log Center CLI Logs */}
                  <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4 space-y-3">
                    <div className="flex items-center gap-2.5 text-xs">
                      <Terminal className="w-4 h-4 text-slate-500 dark:text-slate-400" />
                      <div>
                        <div className="font-semibold text-slate-800 dark:text-slate-200">Colab CLI 原始系统日志 (colab.log)</div>
                        <div className="text-[11px] text-slate-500 dark:text-slate-400">
                          CLI 原始输出已统一收敛至「日志中心」，支持关键字过滤与实时查看
                        </div>
                      </div>
                    </div>
                    {onOpenLogs && (
                      <div className="flex justify-end">
                        <button
                          type="button"
                          onClick={() => onOpenLogs('cli')}
                          className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer"
                        >
                          <Terminal className="w-3.5 h-3.5" /> 前往日志中心查看 CLI 日志
                        </button>
                      </div>
                    )}
                  </div>
                </>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
};
