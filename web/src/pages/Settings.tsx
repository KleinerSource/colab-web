import React, { useEffect, useState } from 'react';
import {
  Bell,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Cloud,
  Copy,
  Cpu,
  Globe,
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
import type {
  AppConfig,
  DetectedChat,
  LocalNodeConfig,
  NotificationRecord,
  SettingsResponse,
  SSHKeyStatus,
  TelegramConfig,
} from '../types';
import { useToast } from '../components/Toast';
import {
  buildProxyConfig,
  createEmptyProxyDraft,
  parseProxyConfig,
  tryParsePastedProxyInput,
  type ProxyDraft,
  type ProxyType,
} from '../utils/proxy';

type SettingsGroup = 'app' | 'ssh' | 'colab';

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
    desc: '计算单元低于预设预警阈值时推送（60 分钟冷却防重）',
    core: true,
  },
  {
    key: 'notify_runtime_alert',
    label: '设备运行时长预警',
    desc: '设备每持续运行满设定间隔（默认 6h / 12h / 18h）及最后剩余 30 分钟时推送 24h 回收倒计时预警',
    core: true,
  },
  {
    key: 'notify_jasna_done',
    label: 'Jasna 视频修复完成',
    desc: 'Jasna LTX 视频推理导出并校验成功后推送结果与输出路径',
    core: true,
  },
  {
    key: 'notify_jasna_uploaded',
    label: 'Jasna Drive 上传完成',
    desc: 'Jasna 成品自动上传 Google Drive 并完成哈希校验后推送',
  },
  {
    key: 'notify_jasna_failed',
    label: 'Jasna 任务失败告警',
    desc: 'Jasna 下载、在线激活、推理或上传发生错误时立即提醒',
    core: true,
  },
];

export const SettingsPage: React.FC<{ onUpdated: () => void }> = ({
  onUpdated,
}) => {
  const { pushToast } = useToast();
  const [activeGroup, setActiveGroup] = useState<SettingsGroup>('app');
  const [meta, setMeta] = useState<SettingsResponse | null>(null);
  const [form, setForm] = useState<AppConfig | null>(null);
  const [clearToken, setClearToken] = useState(false);
  const [sshKeys, setSSHKeys] = useState<SSHKeyStatus | null>(null);
  const [showDisabledColabAdvanced, setShowDisabledColabAdvanced] = useState(false);
  const [logs, setLogs] = useState<string[]>([]);
  const [logQuery, setLogQuery] = useState('');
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
  const [savingLocal, setSavingLocal] = useState(false);

  // Telegram states
  const [tgAdvancedOpen, setTgAdvancedOpen] = useState(false);
  const [testingTg, setTestingTg] = useState(false);
  const [detectingChats, setDetectingChats] = useState(false);
  const [detectedChats, setDetectedChats] = useState<DetectedChat[]>([]);
  const [tgFeedback, setTgFeedback] = useState<{ ok: boolean; msg: string } | null>(null);
  const [tgRecords, setTgRecords] = useState<NotificationRecord[]>([]);

  const loadAll = async () => {
    try {
      const [sRes, kRes, lRes, recRes, lnRes] = await Promise.all([
        api.getSettings(),
        api.listSSHKeys(),
        api.systemLogs(150, logQuery),
        api.telegramRecords().catch(() => ({ records: [] })),
        api.getLocalNode().catch(() => null),
      ]);
      setMeta(sRes);
      setForm(sRes.persisted);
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
      setLogs(lRes.lines || []);
      setTgRecords(recRes.records || []);
    } catch (err) {
      pushToast({ type: 'error', title: '加载设置失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  useEffect(() => {
    loadAll();
  }, []);

  const persistForm = async (nextForm: AppConfig, shouldClearToken = clearToken) => {
    const builtProxy = buildProxyConfig(proxyDraft);
    if (builtProxy.error) {
      setProxyValidationErr(builtProxy.error);
      pushToast({ type: 'error', title: '代理配置不完整', detail: builtProxy.error });
      return;
    }
    setProxyValidationErr('');
    setSaving(true);
    try {
      const payload: AppConfig = {
        ...nextForm,
        http_proxy: builtProxy.http_proxy,
        https_proxy: builtProxy.https_proxy,
      };
      await api.updateSettings({ ...payload, clear_telegram_token: shouldClearToken });
      pushToast({ type: 'success', title: '设置已保存' });
      await loadAll();
      onUpdated();
    } catch (err) {
      pushToast({ type: 'error', title: '保存失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setSaving(false);
    }
  };

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    await persistForm(form);
  };

  const handleSaveLocalNode = async () => {
    if (!localNode) return;
    setSavingLocal(true);
    try {
      const res = await api.updateLocalNode(localNode);
      setLocalNode(res.node);
      pushToast({ type: 'success', title: '本机 GPU 节点配置已保存' });
      onUpdated();
    } catch (err) {
      pushToast({ type: 'error', title: '保存本机节点失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setSavingLocal(false);
    }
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
  const showLocalSection = Boolean(localNode?.enabled);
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
    <div className="space-y-6 max-w-6xl mx-auto">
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
                onSubmit={handleSave}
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
                    <label className="block text-slate-500 mb-1">仪表盘自动轮询间隔 (秒, 0=关闭)</label>
                    <input
                      type="number"
                      min={0}
                      value={form.auto_refresh_sec}
                      onChange={(e) => setForm({ ...form, auto_refresh_sec: Number(e.target.value) })}
                      className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                    />
                  </div>

                  <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-2.5">
                    <div className="flex items-center justify-between">
                      <span className="font-semibold flex items-center gap-1.5">
                        <Globe className="w-3.5 h-3.5 text-sky-400" /> 子进程代理配置
                      </span>
                      <button
                        type="button"
                        onClick={handleTestProxy}
                        disabled={testingProxy}
                        className="text-amber-500 hover:underline cursor-pointer disabled:opacity-50"
                      >
                        {testingProxy ? '测试中...' : '测试代理连通性'}
                      </button>
                    </div>

                    {proxyDraft.mode === 'structured' ? (
                      <div className="space-y-2">
                        <div className="grid grid-cols-1 sm:grid-cols-12 gap-2">
                          <div className={proxyDraft.type === 'none' ? 'sm:col-span-5' : 'sm:col-span-4'}>
                            <label className="block text-slate-500 mb-1">代理类型</label>
                            <select
                              value={proxyDraft.type}
                              onChange={(e) => {
                                const nextType = e.target.value as ProxyType;
                                setProxyValidationErr('');
                                setProxyResult(null);
                                setProxyDraft((prev) => ({
                                  ...prev,
                                  type: nextType,
                                  host: nextType !== 'none' && !prev.host.trim() ? '127.0.0.1' : prev.host,
                                }));
                              }}
                              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                            >
                              <option value="none">不使用代理（直连 / 系统默认）</option>
                              <option value="http">HTTP (http://)</option>
                              <option value="https">HTTPS (https://)</option>
                              <option value="socks5">SOCKS5 (socks5://)</option>
                              <option value="socks5h">SOCKS5H (socks5h://)</option>
                            </select>
                          </div>

                          {proxyDraft.type !== 'none' ? (
                            <>
                              <div className="sm:col-span-5">
                                <label className="block text-slate-500 mb-1">IP / 域名</label>
                                <input
                                  value={proxyDraft.host}
                                  onChange={(e) => {
                                    const val = e.target.value;
                                    setProxyValidationErr('');
                                    setProxyResult(null);
                                    const pasted = tryParsePastedProxyInput(val);
                                    if (pasted) {
                                      setProxyDraft((prev) => ({
                                        ...prev,
                                        type: pasted.type ?? prev.type,
                                        host: pasted.host ?? prev.host,
                                        port: pasted.port ?? prev.port,
                                        username: pasted.username ?? prev.username,
                                        password: pasted.password ?? prev.password,
                                      }));
                                      return;
                                    }
                                    setProxyDraft((prev) => ({ ...prev, host: val }));
                                  }}
                                  placeholder="127.0.0.1"
                                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                                />
                              </div>
                              <div className="sm:col-span-3">
                                <label className="block text-slate-500 mb-1">端口</label>
                                <input
                                  type="text"
                                  inputMode="numeric"
                                  maxLength={5}
                                  value={proxyDraft.port}
                                  onChange={(e) => {
                                    const digits = e.target.value.replace(/\D/g, '');
                                    setProxyValidationErr('');
                                    setProxyResult(null);
                                    setProxyDraft((prev) => ({ ...prev, port: digits }));
                                  }}
                                  placeholder="7890"
                                  className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                                />
                              </div>
                            </>
                          ) : (
                            <div className="sm:col-span-7 flex items-end pb-2 text-[11px] text-slate-500 dark:text-slate-400">
                              未启用独立代理，子进程与 Telegram 通知将直连或沿用系统环境变量。
                            </div>
                          )}
                        </div>

                        {proxyDraft.type !== 'none' &&
                          (() => {
                            const preview = buildProxyConfig(proxyDraft);
                            if (!preview.maskedPreview) return null;
                            const isSocks = proxyDraft.type === 'socks5' || proxyDraft.type === 'socks5h';
                            return (
                              <div className="text-[11px] text-slate-500 dark:text-slate-400 flex flex-wrap items-center gap-1.5">
                                <span>生效地址:</span>
                                <code className="font-mono text-sky-400 bg-sky-500/10 px-1.5 py-0.5 rounded">
                                  {preview.maskedPreview}
                                </code>
                                <span>
                                  （同步写入 HTTP_PROXY / HTTPS_PROXY{isSocks ? ' / ALL_PROXY' : ''}）
                                </span>
                              </div>
                            );
                          })()}
                      </div>
                    ) : null}

                    {proxyValidationErr && (
                      <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 p-2 text-[11px] text-rose-300">
                        {proxyValidationErr}
                      </div>
                    )}

                    {proxyResult && (
                      <div
                        className={`rounded-xl border p-2 text-[11px] font-mono ${
                          proxyResult.ok
                            ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-300'
                            : 'border-rose-500/40 bg-rose-500/10 text-rose-300'
                        }`}
                      >
                        {proxyResult.msg}
                      </div>
                    )}

                    <div>
                      <button
                        type="button"
                        onClick={() => setProxyAdvancedOpen((v) => !v)}
                        className="inline-flex items-center gap-1 text-slate-400 hover:text-slate-200 cursor-pointer"
                      >
                        {proxyAdvancedOpen ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
                        高级选项（鉴权 / NO_PROXY / 分别设置）
                      </button>

                      {proxyAdvancedOpen && (
                        <div className="mt-2 p-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 space-y-2.5">
                          <label className="inline-flex items-center gap-2 cursor-pointer">
                            <input
                              type="checkbox"
                              checked={proxyDraft.mode === 'custom'}
                              onChange={(e) => {
                                const useCustom = e.target.checked;
                                setProxyValidationErr('');
                                setProxyResult(null);
                                if (useCustom) {
                                  const built = buildProxyConfig(proxyDraft);
                                  setProxyDraft((prev) => ({
                                    ...prev,
                                    mode: 'custom',
                                    customHttpProxy: prev.customHttpProxy || built.http_proxy,
                                    customHttpsProxy: prev.customHttpsProxy || built.https_proxy,
                                  }));
                                } else {
                                  const reparsed = parseProxyConfig(
                                    proxyDraft.customHttpProxy,
                                    proxyDraft.customHttpsProxy
                                  );
                                  setProxyDraft({
                                    ...reparsed.draft,
                                    mode: 'structured',
                                  });
                                }
                              }}
                              className="accent-amber-500"
                            />
                            <span>分别手动填写 HTTP_PROXY 与 HTTPS_PROXY</span>
                          </label>

                          {proxyDraft.mode === 'structured' && proxyDraft.type !== 'none' && (
                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                              <div>
                                <label className="block text-slate-500 mb-1">用户名 (可选)</label>
                                <input
                                  value={proxyDraft.username}
                                  onChange={(e) => {
                                    setProxyValidationErr('');
                                    setProxyResult(null);
                                    setProxyDraft((prev) => ({ ...prev, username: e.target.value }));
                                  }}
                                  placeholder="proxy user"
                                  className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                                />
                              </div>
                              <div>
                                <label className="block text-slate-500 mb-1">密码 (可选)</label>
                                <input
                                  type="password"
                                  value={proxyDraft.password}
                                  onChange={(e) => {
                                    setProxyValidationErr('');
                                    setProxyResult(null);
                                    setProxyDraft((prev) => ({ ...prev, password: e.target.value }));
                                  }}
                                  placeholder="proxy password"
                                  className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                                />
                              </div>
                            </div>
                          )}

                          {proxyDraft.mode === 'custom' && (
                            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                              <div>
                                <label className="block text-slate-500 mb-1">HTTP_PROXY</label>
                                <input
                                  value={proxyDraft.customHttpProxy}
                                  onChange={(e) => {
                                    setProxyValidationErr('');
                                    setProxyResult(null);
                                    setProxyDraft((prev) => ({ ...prev, customHttpProxy: e.target.value }));
                                  }}
                                  placeholder="http://127.0.0.1:7890"
                                  className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                                />
                              </div>
                              <div>
                                <label className="block text-slate-500 mb-1">HTTPS_PROXY</label>
                                <input
                                  value={proxyDraft.customHttpsProxy}
                                  onChange={(e) => {
                                    setProxyValidationErr('');
                                    setProxyResult(null);
                                    setProxyDraft((prev) => ({ ...prev, customHttpsProxy: e.target.value }));
                                  }}
                                  placeholder="http://127.0.0.1:7890"
                                  className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                                />
                              </div>
                            </div>
                          )}

                          <div>
                            <label className="block text-slate-500 mb-1">NO_PROXY 忽略列表 (可选)</label>
                            <input
                              value={form.no_proxy}
                              onChange={(e) => setForm({ ...form, no_proxy: e.target.value })}
                              placeholder="例如：localhost,127.0.0.1,::1"
                              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                            />
                          </div>
                        </div>
                      )}
                    </div>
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

              {/* Card 2: Telegram Notification Card */}
              <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-5">
                <div className="flex flex-wrap items-center justify-between gap-3 pb-3 border-b border-slate-200 dark:border-slate-800">
                  <div className="flex items-center gap-2.5">
                    <div className="p-2 rounded-xl bg-sky-500/15 text-sky-400">
                      <Bell className="w-5 h-5" />
                    </div>
                    <div>
                      <div className="flex items-center gap-2">
                        <h3 className="text-base font-semibold">Telegram 通知推送</h3>
                        <span
                          className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${
                            tg.enabled ? 'bg-emerald-500/20 text-emerald-400' : 'bg-slate-700/60 text-slate-400'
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

                  <label className="inline-flex items-center gap-2 text-xs font-semibold cursor-pointer">
                    <input
                      type="checkbox"
                      checked={tg.enabled}
                      onChange={(e) => setForm({ ...form, telegram: { ...tg, enabled: e.target.checked } })}
                      className="h-4 w-4 accent-amber-500 rounded"
                    />
                    启用 Telegram 通知
                  </label>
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
                              className="text-[11px] px-2.5 py-1 rounded-lg border border-sky-500/40 bg-sky-500/10 text-sky-300 hover:bg-sky-500/20 cursor-pointer"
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
                        className="inline-flex items-center gap-1 text-slate-400 hover:text-slate-200 cursor-pointer"
                      >
                        {tgAdvancedOpen ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
                        高级选项（群话题 Thread ID / 反代地址 / 静音）
                      </button>

                      {tgAdvancedOpen && (
                        <div className="mt-2.5 p-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 space-y-2.5">
                          <div>
                            <label className="block text-slate-500 mb-1">Topic Message Thread ID (可选)</label>
                            <input
                              value={tg.message_thread_id}
                              onChange={(e) => setForm({ ...form, telegram: { ...tg, message_thread_id: e.target.value } })}
                              placeholder="超级群话题 ID"
                              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                            />
                          </div>
                          <div>
                            <label className="block text-slate-500 mb-1">自定义 API Base URL (可选反代)</label>
                            <input
                              value={tg.api_base_url}
                              onChange={(e) => setForm({ ...form, telegram: { ...tg, api_base_url: e.target.value } })}
                              placeholder="默认 https://api.telegram.org"
                              className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                            />
                          </div>
                          <label className="inline-flex items-center gap-2 cursor-pointer">
                            <input
                              type="checkbox"
                              checked={tg.silent}
                              onChange={(e) => setForm({ ...form, telegram: { ...tg, silent: e.target.checked } })}
                              className="accent-amber-500"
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
                            ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-300'
                            : 'border-rose-500/40 bg-rose-500/10 text-rose-300'
                        }`}
                      >
                        {tgFeedback.msg}
                      </div>
                    )}

                    <div className="flex flex-wrap items-center gap-2 pt-1">
                      <button
                        type="button"
                        disabled={saving}
                        onClick={() => persistForm(form)}
                        className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                      >
                        {saving ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
                        保存通知配置
                      </button>
                      <button
                        type="button"
                        disabled={testingTg}
                        onClick={handleTestTelegram}
                        className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl border border-sky-500/40 bg-sky-500/10 text-sky-300 hover:bg-sky-500/20 font-medium cursor-pointer disabled:opacity-50"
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
                                  <span className="text-[10px] px-1.5 py-0.2 rounded bg-sky-500/15 text-sky-400">核心</span>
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
                              className="h-4 w-4 accent-amber-500 rounded mt-0.5 shrink-0"
                            />
                          </label>
                        );
                      })}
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
                      className="text-slate-400 hover:text-slate-200 inline-flex items-center gap-1 cursor-pointer"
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
                                rec.success ? 'bg-emerald-500/15 text-emerald-400' : 'bg-rose-500/15 text-rose-400'
                              }`}
                            >
                              {rec.success ? '成功' : '失败'}
                            </span>
                            <span className="font-mono text-slate-400">{rec.event_type}</span>
                            <span className="truncate text-slate-200">{rec.title}</span>
                            {rec.error && <span className="text-rose-400 truncate">({rec.error})</span>}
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
                  <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-200">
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
                        <span className={k.supported ? 'text-emerald-400 flex items-center gap-1' : 'text-rose-400'}>
                          {k.supported && <CheckCircle2 className="w-3.5 h-3.5" />}
                          {k.key_type || '未知'} ({k.source})
                        </span>
                      </div>
                      {k.note && <div className="text-rose-300">{k.note}</div>}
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

              {/* Card 2: Enabled Local Linux GPU Node */}
              {showLocalSection && localNode && (
                <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="text-base font-semibold flex items-center gap-2">
                      <Cpu className="w-4 h-4 text-emerald-500" /> 本机 Linux GPU 节点 (local::host)
                    </h3>
                    <span
                      className={`px-2 py-0.5 rounded-full text-[10px] font-medium ${
                        localSupported ? 'bg-emerald-500/15 text-emerald-500' : 'bg-slate-500/20 text-slate-400'
                      }`}
                    >
                      {localSupported ? `宿主机就绪 (${hostOS})` : `仅 Linux 宿主机支持（当前 ${hostOS || '非 Linux'}）`}
                    </span>
                  </div>

                  <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-4 space-y-3 text-xs">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="text-[11px] text-slate-500">
                          直接在运行本服务的 Linux NVIDIA GPU 主机上执行 Jasna 推理、预检、文件与终端操作
                        </div>
                        <label className="inline-flex items-center gap-2 font-medium cursor-pointer">
                          <input
                            type="checkbox"
                            checked={localNode.enabled}
                            disabled={!localSupported}
                            onChange={(e) => setLocalNode({ ...localNode, enabled: e.target.checked })}
                          />
                          启用本机节点
                        </label>
                      </div>

                      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
                        <div>
                          <label className="block text-slate-500 mb-1">显示名称</label>
                          <input
                            value={localNode.name}
                            onChange={(e) => setLocalNode({ ...localNode, name: e.target.value })}
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5"
                          />
                        </div>
                        <div>
                          <label className="block text-slate-500 mb-1">工作目录 (work_dir)</label>
                          <input
                            value={localNode.work_dir || ''}
                            onChange={(e) => setLocalNode({ ...localNode, work_dir: e.target.value })}
                            placeholder="~/jasna-work"
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 font-mono"
                          />
                        </div>
                        <div>
                          <label className="block text-slate-500 mb-1">Jasna 路径 (jasna_root)</label>
                          <input
                            value={localNode.jasna_root || ''}
                            onChange={(e) => setLocalNode({ ...localNode, jasna_root: e.target.value })}
                            placeholder="~/jasna-pipeline"
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 font-mono"
                          />
                        </div>
                        <div>
                          <label className="block text-slate-500 mb-1">下载输入目录 (download_dir)</label>
                          <input
                            value={localNode.download_dir || ''}
                            onChange={(e) => setLocalNode({ ...localNode, download_dir: e.target.value })}
                            placeholder="~/jasna-work/inputs"
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 font-mono"
                          />
                        </div>
                        <div>
                          <label className="block text-slate-500 mb-1">成品输出目录 (output_dir，由节点控制)</label>
                          <input
                            value={localNode.output_dir || ''}
                            onChange={(e) => setLocalNode({ ...localNode, output_dir: e.target.value })}
                            placeholder="~/jasna-work/outputs"
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 font-mono"
                          />
                        </div>
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
                        <div className="flex flex-wrap items-center gap-3 flex-1">
                          <div className="flex items-center gap-2 flex-1 min-w-[200px] max-w-md">
                            <span className="text-slate-500 shrink-0">节点出口代理:</span>
                            <input
                              value={localNode.https_proxy || localNode.http_proxy || ''}
                              onChange={(e) =>
                                setLocalNode({ ...localNode, http_proxy: e.target.value, https_proxy: e.target.value })
                              }
                              placeholder="http://127.0.0.1:7890"
                              className="flex-1 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1 font-mono"
                            />
                          </div>
                          <div className="flex items-center gap-2">
                            <span className="text-slate-500 shrink-0">默认 GPU 索引:</span>
                            <input
                              value={localNode.gpu_index || ''}
                              onChange={(e) => setLocalNode({ ...localNode, gpu_index: e.target.value })}
                              placeholder="自动 (如 0/1)"
                              className="w-28 rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1 font-mono"
                            />
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={handleSaveLocalNode}
                          disabled={savingLocal}
                          className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 font-semibold cursor-pointer disabled:opacity-50"
                        >
                          {savingLocal ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Save className="w-3.5 h-3.5" />}
                          保存本机节点配置
                        </button>
                      </div>
                    </div>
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

                  <label className="inline-flex items-center gap-2 text-xs font-semibold cursor-pointer px-3.5 py-2 rounded-xl border border-amber-500/30 bg-amber-500/10 text-amber-500">
                    <input
                      type="checkbox"
                      checked={colabEnabled}
                      onChange={(e) => {
                        const next = { ...form, colab_enabled: e.target.checked };
                        setForm(next);
                        void persistForm(next);
                      }}
                    />
                    启用 Google Colab 扩展
                  </label>
                </div>

                {!colabEnabled && (
                  <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2 text-xs">
                    <span className="text-slate-500 dark:text-slate-400">
                      Google Colab 扩展当前已关闭，相关 CLI 与告警配置已默认折叠。
                    </span>
                    <button
                      type="button"
                      onClick={() => setShowDisabledColabAdvanced((v) => !v)}
                      className="inline-flex items-center gap-1 text-amber-500 hover:underline font-medium cursor-pointer"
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
                    onSubmit={handleSave}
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
                    {updateMsg && <div className="text-xs text-sky-400 bg-sky-500/10 rounded-lg p-2">{updateMsg}</div>}

                    <div className="space-y-3 text-xs">
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div>
                          <label className="block text-slate-500 mb-1">
                            colab 可执行文件路径{' '}
                            <span className="font-mono">
                              ({meta.bin_found ? `已解析: ${meta.resolved_bin}` : '未找到'})
                            </span>
                          </label>
                          <input
                            value={form.colab_bin}
                            onChange={(e) => setForm({ ...form, colab_bin: e.target.value })}
                            placeholder="留空自动从 PATH 探测"
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                          />
                        </div>

                        <div>
                          <label className="block text-slate-500 mb-1">全局认证方式 (--auth)</label>
                          <select
                            value={form.auth_mode}
                            onChange={(e) => setForm({ ...form, auth_mode: e.target.value as 'oauth2' | 'adc' })}
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                          >
                            <option value="oauth2">oauth2 (默认浏览器授权)</option>
                            <option value="adc">adc (gcloud ADC 凭据)</option>
                          </select>
                        </div>
                      </div>

                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div>
                          <label className="block text-slate-500 mb-1">
                            自定义会话状态文件路径 (--config，留空共享默认 ~/.config/colab-cli/sessions.json)
                          </label>
                          <input
                            value={form.session_config_path}
                            onChange={(e) => setForm({ ...form, session_config_path: e.target.value })}
                            placeholder={meta.session_file_path}
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                          />
                        </div>

                        <div>
                          <label className="block text-slate-500 mb-1">自定义 OAuth Client Config (-c, 可选)</label>
                          <input
                            value={form.oauth_config_path}
                            onChange={(e) => setForm({ ...form, oauth_config_path: e.target.value })}
                            placeholder="~/.colab-cli-oauth-config.json"
                            className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                          />
                        </div>
                      </div>

                      <div className="pt-3 border-t border-slate-200 dark:border-slate-800 space-y-3">
                        <div className="font-semibold text-slate-700 dark:text-slate-200">Colab 告警阈值</div>
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                          <div>
                            <label className="block text-slate-500 mb-1">算力低余额告警阈值</label>
                            <input
                              type="number"
                              step="1"
                              value={form.alert_low_balance}
                              onChange={(e) => setForm({ ...form, alert_low_balance: Number(e.target.value) })}
                              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                            />
                          </div>

                          <div>
                            <label className="block text-slate-500 mb-1">
                              设备运行时长预警间隔 (小时, 0=关闭, 最大 24)
                            </label>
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
                              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
                            />
                            <div className="mt-1 text-[11px] text-slate-500 dark:text-slate-400">
                              Colab 单次运行时上限约 24 小时，默认每过 6 小时及最后剩余 30 分钟各预警一次
                            </div>
                          </div>
                        </div>
                      </div>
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

                  {/* Card 3: colab.log viewer */}
                  <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <h3 className="text-sm font-semibold flex items-center gap-2">
                        <Terminal className="w-4 h-4 text-slate-400" /> Colab CLI 原始系统日志 (colab.log)
                      </h3>
                      <div className="flex items-center gap-2">
                        <input
                          value={logQuery}
                          onChange={(e) => setLogQuery(e.target.value)}
                          placeholder="过滤日志关键字..."
                          className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-1 text-xs"
                        />
                        <button
                          type="button"
                          onClick={() => api.systemLogs(150, logQuery).then((r) => setLogs(r.lines || []))}
                          className="p-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          <RefreshCw className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>
                    <pre className="rounded-xl bg-slate-950 border border-slate-800 p-3.5 text-[11px] font-mono text-slate-300 max-h-72 overflow-y-auto whitespace-pre-wrap break-all">
                      {logs.length > 0 ? logs.join('\n') : '暂无日志记录'}
                    </pre>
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
