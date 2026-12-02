import React, { useEffect, useRef, useState } from 'react';
import {
  Activity,
  ChevronDown,
  ChevronUp,
  Clock,
  Code2,
  Cpu,
  ExternalLink,
  FolderOpen,
  HardDrive,
  KeyRound,
  Loader2,
  MemoryStick,
  Play,
  Plus,
  PowerOff,
  RefreshCw,
  RotateCcw,
  Server,
  Square,
  TerminalSquare,
  Thermometer,
  X,
} from 'lucide-react';
import { api, subscribeJobStream } from '../api/client';
import type { AccountSummary, DeviceTelemetry, Job, LogLine, SessionInfo } from '../types';
import { AccountBadge, getAccountDotClass, getSessionKey } from '../components/AccountBadge';
import type { NavTab } from '../components/Layout';
import { SSHConfigModal } from '../components/SSHConfigModal';
import { useToast } from '../components/Toast';
import { getSessionRuntimeStats } from '../utils/runtime';

interface DevicesProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  jobs: Job[];
  runtimeAlertIntervalHours?: number;
  onRefresh: () => void;
  onJobsChanged: () => void;
  onOpenCreate: () => void;
  onNavigate: (tab: NavTab, session?: string) => void;
}

export const Devices: React.FC<DevicesProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  jobs,
  runtimeAlertIntervalHours = 6,
  onRefresh,
  onJobsChanged,
  onOpenCreate,
  onNavigate,
}) => {
  const { pushToast } = useToast();
  const [selectedKey, setSelectedKey] = useState<string>('');
  const [telemetry, setTelemetry] = useState<DeviceTelemetry | null>(null);
  const [loadingTel, setLoadingTel] = useState(false);
  const [busyAction, setBusyAction] = useState<string>('');
  const [sshModalSession, setSshModalSession] = useState<string | null>(null);
  const [dismissedJobIds, setDismissedJobIds] = useState<string[]>([]);
  const [expandedJobId, setExpandedJobId] = useState<string | null>(null);
  const [expandedLogs, setExpandedLogs] = useState<LogLine[]>([]);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const logUnsubRef = useRef<(() => void) | null>(null);

  const provisionJobs = jobs.filter((j) => j.type === 'new' && !dismissedJobIds.includes(j.id));
  const hasRetrying = provisionJobs.some((j) => j.status === 'retrying');

  useEffect(() => {
    if (!hasRetrying && sessions.length === 0) return;
    setNowMs(Date.now());
    const timer = setInterval(() => setNowMs(Date.now()), hasRetrying ? 1000 : 30000);
    return () => clearInterval(timer);
  }, [hasRetrying, sessions.length]);

  useEffect(() => {
    return () => logUnsubRef.current?.();
  }, []);

  const toggleJobLogs = async (job: Job) => {
    logUnsubRef.current?.();
    logUnsubRef.current = null;
    if (expandedJobId === job.id) {
      setExpandedJobId(null);
      setExpandedLogs([]);
      return;
    }
    setExpandedJobId(job.id);
    setExpandedLogs([]);
    try {
      const detail = await api.getJob(job.id);
      setExpandedLogs(detail.logs || []);
      if (detail.status === 'running' || detail.status === 'pending' || detail.status === 'retrying') {
        logUnsubRef.current = subscribeJobStream(
          job.id,
          (line) => setExpandedLogs((prev) => (prev.some((x) => x.seq === line.seq) ? prev : [...prev, line])),
          () => onJobsChanged(),
          undefined,
          () => onJobsChanged()
        );
      }
    } catch {
      // ignore
    }
  };

  const handleRetryNow = async (jobId: string) => {
    try {
      await api.retryJobNow(jobId);
      pushToast({ type: 'info', title: '已触发立即重试' });
      onJobsChanged();
    } catch (err) {
      pushToast({ type: 'error', title: '立即重试失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  const handleCancelJob = async (jobId: string) => {
    try {
      await api.cancelJob(jobId);
      pushToast({ type: 'info', title: '已取消后台创建任务' });
      onJobsChanged();
    } catch (err) {
      pushToast({ type: 'error', title: '取消失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  useEffect(() => {
    if (!selectedKey && sessions.length > 0) {
      const firstManaged = sessions.find((s) => !s.is_orphan) || sessions[0];
      setSelectedKey(getSessionKey(firstManaged));
    } else if (selectedKey && !sessions.some((s) => getSessionKey(s) === selectedKey)) {
      setSelectedKey(sessions[0] ? getSessionKey(sessions[0]) : '');
      setTelemetry(null);
    }
  }, [sessions, selectedKey]);

  const selectedSession = sessions.find((s) => getSessionKey(s) === selectedKey) || null;

  const fetchTelemetry = async (sessionKey: string, force = false) => {
    if (!sessionKey || sessionKey === '?' || sessionKey.endsWith('::?')) return;
    setLoadingTel(true);
    try {
      const data = await api.telemetry(sessionKey, force);
      setTelemetry(data);
    } catch (err) {
      pushToast({
        type: 'error',
        title: `采集 ${sessionKey} 硬件遥测失败`,
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setLoadingTel(false);
    }
  };

  const handleStop = async (session: SessionInfo) => {
    const key = getSessionKey(session);
    const label = session.account_name ? `[${session.account_name}] ${session.name}` : session.name;
    if (!confirm(`确定要停止并释放 Colab 设备 "${label}" 吗？内存与临时数据将被清空。`)) return;
    setBusyAction(`stop:${key}`);
    try {
      await api.stopSession(key);
      pushToast({ type: 'success', title: `设备 ${label} 已停止并释放` });
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '停止设备失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  const handleStopIdle = async () => {
    if (!confirm('确定要停止当前筛选范围内所有处于 IDLE 状态的设备以节省算力吗？')) return;
    setBusyAction('stop-idle');
    try {
      const res = await api.stopIdleSessions(accountScope !== 'all' ? accountScope : undefined);
      pushToast({
        type: 'success',
        title: `已停止 ${res.stopped?.length || 0} 台闲置设备`,
        detail: res.stopped?.join(', ') || undefined,
      });
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '批量停止失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  const handleRestartKernel = async (session: SessionInfo) => {
    const key = getSessionKey(session);
    const label = session.account_name ? `[${session.account_name}] ${session.name}` : session.name;
    setBusyAction(`restart:${key}`);
    try {
      await api.restartKernel(key);
      pushToast({ type: 'success', title: `设备 ${label} 内核已重启` });
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '重启内核失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyAction('');
    }
  };

  return (
    <div className="space-y-6 max-w-7xl mx-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold">设备与运行时管理</h2>
          <p className="text-xs text-slate-500 dark:text-slate-400">
            管理全部活跃 Colab VM（支持 CPU/GPU/TPU、孤立会话识别、实时遥测与内核维护）
          </p>
        </div>
        <div className="flex items-center gap-2">
          <button
            onClick={handleStopIdle}
            disabled={busyAction === 'stop-idle' || sessions.every((s) => s.is_orphan || s.status === 'BUSY')}
            className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-medium border border-rose-500/40 text-rose-400 hover:bg-rose-500/10 disabled:opacity-40 cursor-pointer"
          >
            <PowerOff className="w-3.5 h-3.5" />
            一键释放闲置设备
          </button>
          <button
            onClick={onOpenCreate}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer"
          >
            <Plus className="w-4 h-4" /> 新建设备
          </button>
        </div>
      </div>

      {/* Quick Account Filter Bar */}
      {accounts.length > 1 && (
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => onChangeAccountScope?.('all')}
            className={`px-3 py-1.5 rounded-full text-xs font-medium border transition-colors cursor-pointer ${
              accountScope === 'all'
                ? 'border-amber-500 bg-amber-500/15 text-amber-500'
                : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100'
            }`}
          >
            全部账号 ({(allSessions || sessions).length})
          </button>
          {accounts
            .filter((a) => a.enabled)
            .map((acc) => {
              const cnt = (allSessions || sessions).filter((s) => (s.account_id || 'default') === acc.id).length;
              const active = accountScope === acc.id;
              return (
                <button
                  key={acc.id}
                  type="button"
                  onClick={() => onChangeAccountScope?.(active ? 'all' : acc.id)}
                  className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-full text-xs font-medium border transition-colors cursor-pointer ${
                    active
                      ? 'border-amber-500 bg-amber-500/15 text-amber-500'
                      : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-900 dark:hover:text-slate-100'
                  }`}
                >
                  <span className={`w-2 h-2 rounded-full ${getAccountDotClass(acc.color)}`} />
                  <span>{acc.name}</span>
                  <span className="text-[10px] opacity-75">({cnt})</span>
                </button>
              );
            })}
        </div>
      )}

      <div className="grid grid-cols-1 xl:grid-cols-3 gap-6">
        {/* Background Provisioning Queue */}
        {provisionJobs.length > 0 && (
          <div className="xl:col-span-3 rounded-2xl border border-amber-500/30 bg-white dark:bg-slate-900/70 p-4 space-y-3">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <RefreshCw className={`w-4 h-4 text-amber-500 ${provisionJobs.some((j) => j.status === 'running' || j.status === 'retrying') ? 'animate-spin' : ''}`} />
                <h3 className="text-sm font-semibold">后台设备创建调度队列 ({provisionJobs.length})</h3>
              </div>
              <span className="text-[11px] text-slate-400">
                遇到 503 Service Unavailable / 资源紧缺时将自动在后台排队重试
              </span>
            </div>

            <div className="space-y-2.5">
              {provisionJobs.map((j) => {
                const isActive = j.status === 'pending' || j.status === 'running' || j.status === 'retrying';
                const remainSec =
                  j.status === 'retrying' && j.next_retry_at
                    ? Math.max(0, Math.ceil((new Date(j.next_retry_at).getTime() - nowMs) / 1000))
                    : 0;
                const expanded = expandedJobId === j.id;

                return (
                  <div
                    key={j.id}
                    className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3.5 space-y-2"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2 min-w-0">
                        {j.account_name && <AccountBadge name={j.account_name} compact />}
                        <span className="text-sm font-semibold">{j.title}</span>
                        <span
                          className={`text-[11px] px-2 py-0.5 rounded-full font-medium inline-flex items-center gap-1 ${
                            j.status === 'succeeded'
                              ? 'bg-emerald-500/20 text-emerald-400'
                              : j.status === 'failed'
                              ? 'bg-rose-500/20 text-rose-400'
                              : j.status === 'retrying'
                              ? 'bg-amber-500/20 text-amber-400'
                              : j.status === 'cancelled'
                              ? 'bg-slate-600/30 text-slate-400'
                              : 'bg-sky-500/20 text-sky-400'
                          }`}
                        >
                          {j.status === 'running' && (
                            <>
                              <Loader2 className="w-3 h-3 animate-spin" />
                              第 {j.attempt || 1} 次尝试中
                            </>
                          )}
                          {j.status === 'retrying' && (
                            <>
                              <Clock className="w-3 h-3" />
                              等待重试 · {remainSec}s 后第 {(j.attempt || 1) + 1} 次
                              {j.max_retries ? ` / 共${j.max_retries}次` : ''}
                            </>
                          )}
                          {j.status === 'pending' && '排队中'}
                          {j.status === 'succeeded' && `已成功 (第 ${j.attempt || 1} 次)`}
                          {j.status === 'failed' && `已失败 (共尝试 ${j.attempt || 1} 次)`}
                          {j.status === 'cancelled' && '已取消'}
                        </span>
                      </div>

                      <div className="flex items-center gap-1.5">
                        <button
                          onClick={() => toggleJobLogs(j)}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                        >
                          {expanded ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
                          日志
                        </button>
                        {j.status === 'retrying' && (
                          <button
                            onClick={() => handleRetryNow(j.id)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs bg-amber-500 text-slate-950 font-semibold hover:bg-amber-400 cursor-pointer"
                          >
                            <Play className="w-3 h-3 fill-current" /> 立即重试
                          </button>
                        )}
                        {isActive ? (
                          <button
                            onClick={() => handleCancelJob(j.id)}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-xs bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                          >
                            <Square className="w-3 h-3 fill-current" /> 取消
                          </button>
                        ) : (
                          <button
                            onClick={() => setDismissedJobIds((prev) => [...prev, j.id])}
                            title="隐藏此记录"
                            className="p-1 rounded-lg text-slate-400 hover:text-slate-200 hover:bg-slate-800 cursor-pointer"
                          >
                            <X className="w-3.5 h-3.5" />
                          </button>
                        )}
                      </div>
                    </div>

                    {(j.last_error || j.hint) && j.status !== 'succeeded' && (
                      <div className="text-xs text-amber-300/90 bg-amber-500/10 border border-amber-500/20 rounded-lg px-3 py-1.5 break-words">
                        {j.hint || j.last_error}
                      </div>
                    )}

                    {expanded && (
                      <div className="rounded-lg bg-slate-950 border border-slate-800 p-2.5 font-mono text-[11px] max-h-48 overflow-y-auto space-y-0.5">
                        {expandedLogs.length === 0 ? (
                          <div className="text-slate-500">暂无日志...</div>
                        ) : (
                          expandedLogs.map((l) => (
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
                    )}
                  </div>
                );
              })}
            </div>
          </div>
        )}

        {/* Session Table */}
        <div className="xl:col-span-2 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 overflow-hidden">
          {sessions.length === 0 ? (
            <div className="p-12 text-center space-y-3">
              <Server className="w-10 h-10 text-slate-400 mx-auto" />
              <div className="text-sm font-medium">暂无活跃设备</div>
              <button
                onClick={onOpenCreate}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 text-slate-950 hover:bg-amber-400 cursor-pointer"
              >
                <Plus className="w-4 h-4" /> 创建第一台设备
              </button>
            </div>
          ) : (
            <div className="divide-y divide-slate-200 dark:divide-slate-800">
              {sessions.map((s) => {
                const sessionKey = getSessionKey(s);
                const active = sessionKey === selectedKey && (!s.is_orphan || selectedSession?.endpoint === s.endpoint);
                const runtimeStats = getSessionRuntimeStats(s.created_at, nowMs, runtimeAlertIntervalHours);
                return (
                  <div
                    key={`${sessionKey}-${s.endpoint}`}
                    onClick={() => {
                      setSelectedKey(sessionKey);
                      setTelemetry(null);
                    }}
                    className={`p-4 cursor-pointer transition-colors ${
                      active ? 'bg-amber-500/5 border-l-4 border-l-amber-500' : 'hover:bg-slate-50 dark:hover:bg-slate-800/40'
                    }`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div className="space-y-1 min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-semibold text-sm">
                            {s.is_orphan ? '孤立服务端会话 [?]' : s.name}
                          </span>
                          <AccountBadge
                            name={s.account_name}
                            color={s.account_color}
                            email={s.account_email}
                            compact
                          />
                          <span
                            className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${
                              s.status === 'BUSY'
                                ? 'bg-amber-500/20 text-amber-400'
                                : 'bg-emerald-500/20 text-emerald-400'
                            }`}
                          >
                            {s.status}
                            {s.running ? ` (${s.running})` : ''}
                          </span>
                          <span className="text-[11px] px-2 py-0.5 rounded-md bg-slate-100 dark:bg-slate-800 font-semibold">
                            {s.hardware} · {s.shape}
                          </span>
                        </div>
                        <div className="text-xs text-slate-500 font-mono">
                          Endpoint: {s.endpoint} {s.kernel_id ? `· Kernel: ${s.kernel_id.slice(0, 8)}...` : ''}
                        </div>
                        {runtimeStats && (
                          <div className="pt-1 space-y-1 max-w-md">
                            <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px]">
                              <span className="inline-flex items-center gap-1 text-slate-400">
                                <Clock className="w-3 h-3" />
                                剩余使用时间{' '}
                                <strong
                                  className={`font-mono ${
                                    runtimeStats.inFinalCountdown || runtimeStats.level === 'critical'
                                      ? 'text-rose-400'
                                      : runtimeStats.level === 'warning'
                                      ? 'text-amber-400'
                                      : 'text-emerald-400'
                                  }`}
                                >
                                  {runtimeStats.remainingText}
                                </strong>
                              </span>
                              <span className="font-mono text-slate-400">
                                （预计 {runtimeStats.expiresAtText} 回收）
                              </span>
                              {runtimeStats.nextAlertLabel && (
                                <span className="text-slate-500">· {runtimeStats.nextAlertLabel}</span>
                              )}
                            </div>
                            <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                              <div
                                className={`h-full rounded-full transition-all ${
                                  runtimeStats.inFinalCountdown || runtimeStats.level === 'critical'
                                    ? 'bg-rose-500'
                                    : runtimeStats.level === 'warning'
                                    ? 'bg-amber-500'
                                    : 'bg-emerald-500'
                                }`}
                                style={{ width: `${runtimeStats.remainingPercent}%` }}
                              />
                            </div>
                          </div>
                        )}
                        {s.last_execution && (
                          <div className="text-[11px] text-slate-400">
                            最近执行: <span className="font-mono">{s.last_execution.file}</span>{' '}
                            {s.last_execution.cell && `(${s.last_execution.cell})`} @ {s.last_execution.time}
                          </div>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5" onClick={(e) => e.stopPropagation()}>
                        {!s.is_orphan && (
                          <>
                            <button
                              onClick={() => onNavigate('terminal', sessionKey)}
                              title="打开 Web 终端"
                              className="p-2 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-emerald-400 cursor-pointer"
                            >
                              <TerminalSquare className="w-4 h-4" />
                            </button>
                            <button
                              onClick={() => onNavigate('workbench', sessionKey)}
                              title="在工作台执行代码"
                              className="p-2 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-sky-400 cursor-pointer"
                            >
                              <Code2 className="w-4 h-4" />
                            </button>
                            <button
                              onClick={() => onNavigate('files', sessionKey)}
                              title="管理远程文件"
                              className="p-2 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-amber-400 cursor-pointer"
                            >
                              <FolderOpen className="w-4 h-4" />
                            </button>
                            <button
                              onClick={() => setSshModalSession(sessionKey)}
                              title="SSH 与 VS Code 连接配置"
                              className="p-2 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-violet-400 cursor-pointer"
                            >
                              <KeyRound className="w-4 h-4" />
                            </button>
                            <button
                              onClick={() => handleRestartKernel(s)}
                              disabled={busyAction === `restart:${sessionKey}`}
                              title="重启内核 (保留 VM)"
                              className="p-2 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-slate-300 cursor-pointer"
                            >
                              <RotateCcw className={`w-4 h-4 ${busyAction === `restart:${sessionKey}` ? 'animate-spin' : ''}`} />
                            </button>
                          </>
                        )}
                        {s.connect_url && (
                          <a
                            href={s.connect_url}
                            target="_blank"
                            rel="noreferrer"
                            title="在官方 Google Colab 网页中附着打开"
                            className="p-2 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 text-amber-500"
                          >
                            <ExternalLink className="w-4 h-4" />
                          </a>
                        )}
                        {!s.is_orphan && (
                          <button
                            onClick={() => handleStop(s)}
                            disabled={busyAction === `stop:${sessionKey}`}
                            title="停止并释放设备"
                            className="p-2 rounded-lg bg-rose-500/15 hover:bg-rose-500/25 text-rose-400 cursor-pointer"
                          >
                            <Square className="w-4 h-4 fill-current" />
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        {/* Telemetry Inspector Panel */}
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
          <div className="flex items-center justify-between">
            <div>
              <h3 className="text-base font-semibold">设备硬件遥测</h3>
              <p className="text-xs text-slate-500 flex items-center gap-1.5">
                <span>
                  {selectedSession ? `目标: ${selectedSession.is_orphan ? '[?]' : selectedSession.name}` : '请先在左侧选择设备'}
                </span>
                {selectedSession?.account_name && (
                  <AccountBadge name={selectedSession.account_name} color={selectedSession.account_color} compact />
                )}
              </p>
            </div>
            {selectedSession && !selectedSession.is_orphan && (
              <button
                onClick={() => fetchTelemetry(getSessionKey(selectedSession), true)}
                disabled={loadingTel}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs font-medium bg-amber-500/15 text-amber-500 hover:bg-amber-500/25 cursor-pointer"
              >
                {loadingTel ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
                采集指标
              </button>
            )}
          </div>

          {!selectedSession ? (
            <div className="text-xs text-slate-500 py-10 text-center">选择一台设备后点击“采集指标”查看实时资源占用</div>
          ) : selectedSession.is_orphan ? (
            <div className="rounded-xl bg-amber-500/10 border border-amber-500/30 p-4 text-xs text-amber-200 space-y-2">
              <div className="font-semibold">孤立会话提示</div>
              <p>该设备存在于服务端但本地 sessions.json 无记录（可能由网页端或其他机器创建）。你可以点击右侧链接在浏览器打开接管。</p>
            </div>
          ) : !telemetry ? (
            <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-800 p-8 text-center space-y-3">
              <Activity className="w-8 h-8 text-slate-400 mx-auto" />
              <div className="text-xs text-slate-500">点击右上角“采集指标”实时探查 GPU、显存、CPU、内存与磁盘状态</div>
            </div>
          ) : (
            <div className="space-y-4 text-xs">
              {telemetry.gpus.map((g, idx) => (
                <div key={idx} className="rounded-xl border border-emerald-500/30 bg-emerald-500/5 p-3.5 space-y-2">
                  <div className="flex items-center justify-between font-semibold text-emerald-400">
                    <span>GPU #{idx}: {g.name}</span>
                    <span className="inline-flex items-center gap-1">
                      <Thermometer className="w-3.5 h-3.5" /> {g.temp_c}°C · {g.power_w}W
                    </span>
                  </div>
                  <div>
                    <div className="flex justify-between text-[11px] mb-1">
                      <span>显存占用</span>
                      <span className="font-mono">
                        {g.mem_used_mb.toFixed(0)} / {g.mem_total_mb.toFixed(0)} MB
                      </span>
                    </div>
                    <div className="h-2 rounded-full bg-slate-800 overflow-hidden">
                      <div
                        className="h-full bg-emerald-500 rounded-full"
                        style={{ width: `${g.mem_total_mb > 0 ? Math.min(100, (g.mem_used_mb / g.mem_total_mb) * 100) : 0}%` }}
                      />
                    </div>
                  </div>
                  <div className="flex justify-between text-[11px] text-slate-400">
                    <span>GPU 核心利用率</span>
                    <span className="font-mono">{g.util_percent}%</span>
                  </div>
                </div>
              ))}

              <div className="space-y-3 rounded-xl border border-slate-200 dark:border-slate-800 p-3.5">
                <div>
                  <div className="flex justify-between mb-1">
                    <span className="inline-flex items-center gap-1.5 text-slate-400">
                      <Cpu className="w-3.5 h-3.5" /> CPU ({telemetry.cpu_cores} 核 · Load {telemetry.load_1m})
                    </span>
                    <span className="font-mono">{telemetry.cpu_usage_percent}%</span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div className="h-full bg-sky-500 rounded-full" style={{ width: `${telemetry.cpu_usage_percent}%` }} />
                  </div>
                </div>

                <div>
                  <div className="flex justify-between mb-1">
                    <span className="inline-flex items-center gap-1.5 text-slate-400">
                      <MemoryStick className="w-3.5 h-3.5" /> 内存 (RAM)
                    </span>
                    <span className="font-mono">
                      {(telemetry.ram_used_mb / 1024).toFixed(1)} / {(telemetry.ram_total_mb / 1024).toFixed(1)} GB
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full bg-indigo-500 rounded-full"
                      style={{ width: `${telemetry.ram_total_mb > 0 ? (telemetry.ram_used_mb / telemetry.ram_total_mb) * 100 : 0}%` }}
                    />
                  </div>
                </div>

                <div>
                  <div className="flex justify-between mb-1">
                    <span className="inline-flex items-center gap-1.5 text-slate-400">
                      <HardDrive className="w-3.5 h-3.5" /> /content 磁盘
                    </span>
                    <span className="font-mono">
                      {telemetry.disk_used_gb} / {telemetry.disk_total_gb} GB
                    </span>
                  </div>
                  <div className="h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                    <div
                      className="h-full bg-amber-500 rounded-full"
                      style={{ width: `${telemetry.disk_total_gb > 0 ? (telemetry.disk_used_gb / telemetry.disk_total_gb) * 100 : 0}%` }}
                    />
                  </div>
                </div>
              </div>

              <div className="rounded-xl border border-slate-200 dark:border-slate-800 p-3.5 space-y-1.5 text-[11px]">
                <div className="flex justify-between">
                  <span className="text-slate-500">Python / PyTorch</span>
                  <span className="font-mono">
                    {telemetry.python_version} {telemetry.torch_version ? `· Torch ${telemetry.torch_version}` : ''}
                  </span>
                </div>
                <div className="flex justify-between">
                  <span className="text-slate-500">CUDA 可用性</span>
                  <span className={telemetry.torch_cuda_available ? 'text-emerald-400' : 'text-slate-400'}>
                    {telemetry.torch_cuda_available ? `可用 (${telemetry.cuda_version})` : '不可用'}
                  </span>
                </div>
                <div className="flex justify-between">
                  <span className="text-slate-500">Google Drive 挂载</span>
                  <span className={telemetry.drive_mounted ? 'text-emerald-400' : 'text-slate-400'}>
                    {telemetry.drive_mounted ? '已挂载' : '未挂载'}
                  </span>
                </div>
                <div className="flex justify-between">
                  <span className="text-slate-500">探测通道 / 主机</span>
                  <span className="font-mono">
                    {telemetry.probe_method} · {telemetry.hostname}
                  </span>
                </div>
              </div>
            </div>
          )}
        </div>
      </div>

      <SSHConfigModal session={sshModalSession} onClose={() => setSshModalSession(null)} />
    </div>
  );
};
