import React, { useEffect, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Code2,
  Copy,
  Cpu,
  ExternalLink,
  Flame,
  Play,
  Plus,
  Server,
  ShieldCheck,
  Sparkles,
  Square,
  TerminalSquare,
} from 'lucide-react';
import { api } from '../api/client';
import type { HealthInfo, HistorySessionSummary, Job, SessionInfo, UsageInfo, WhoAmIInfo } from '../types';
import type { NavTab } from '../components/Layout';
import { useToast } from '../components/Toast';

interface DashboardProps {
  sessions: SessionInfo[];
  usage: UsageInfo | null;
  usageError: string;
  health: HealthInfo | null;
  jobs: Job[];
  onNavigate: (tab: NavTab, session?: string) => void;
  onOpenCreate: () => void;
  onRefresh: () => void;
}

const REQUIRED_SCOPES = [
  'openid',
  'https://www.googleapis.com/auth/cloud-platform',
  'https://www.googleapis.com/auth/userinfo.email',
  'https://www.googleapis.com/auth/colaboratory',
];

export const Dashboard: React.FC<DashboardProps> = ({
  sessions,
  usage,
  usageError,
  health,
  jobs,
  onNavigate,
  onOpenCreate,
  onRefresh,
}) => {
  const { pushToast } = useToast();
  const [whoami, setWhoami] = useState<WhoAmIInfo | null>(null);
  const [loadingWhoami, setLoadingWhoami] = useState(false);
  const [historyList, setHistoryList] = useState<HistorySessionSummary[]>([]);

  const loadDiagnostics = async (force = false) => {
    setLoadingWhoami(true);
    try {
      const [w, h] = await Promise.all([api.whoami(force), api.listHistory().catch(() => ({ sessions: [] }))]);
      setWhoami(w);
      setHistoryList(h.sessions || []);
    } finally {
      setLoadingWhoami(false);
    }
  };

  useEffect(() => {
    loadDiagnostics(false);
  }, []);

  const handleStopSession = async (name: string) => {
    if (!confirm(`确定要手动停止并释放设备 "${name}" 吗？`)) return;
    try {
      await api.stopSession(name);
      pushToast({ type: 'success', title: `已停止设备 ${name}` });
      onRefresh();
    } catch (err) {
      pushToast({ type: 'error', title: '停止失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  const copyCmd = async (text: string) => {
    await navigator.clipboard.writeText(text);
    pushToast({ type: 'success', title: '已复制到剪贴板' });
  };

  return (
    <div className="space-y-6 max-w-7xl mx-auto">
      {usage?.low_balance_alert && (
        <div className="rounded-2xl border border-rose-500/40 bg-rose-500/10 p-4 flex items-center justify-between gap-4">
          <div className="flex items-center gap-3 text-rose-300">
            <AlertTriangle className="w-5 h-5 text-rose-400 shrink-0" />
            <div>
              <div className="text-sm font-semibold">计算单元余额低于预警阈值</div>
              <div className="text-xs opacity-80">
                当前剩余 {usage.balance.toFixed(2)} compute units，请及时清理闲置设备或补充算力。
              </div>
            </div>
          </div>
          <a
            href="https://colab.research.google.com/signup"
            target="_blank"
            rel="noreferrer"
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-rose-500 text-white text-xs font-semibold shrink-0"
          >
            管理配额 <ExternalLink className="w-3.5 h-3.5" />
          </a>
        </div>
      )}

      {/* Top Metrics */}
      <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 gap-4">
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>计算单元余额</span>
            <Activity className="w-4 h-4 text-amber-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">
            {usage ? usage.balance.toFixed(2) : usageError ? '获取失败' : '--'}
          </div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400 flex items-center justify-between">
            <span>{usage ? `消耗速率: ${usage.usage_rate_hourly.toFixed(2)}/hr` : usageError || '正在查询...'}</span>
            <a
              href="https://colab.research.google.com/signup"
              target="_blank"
              rel="noreferrer"
              className="text-amber-500 hover:underline inline-flex items-center gap-0.5"
            >
              充值 <ExternalLink className="w-3 h-3" />
            </a>
          </div>
        </div>

        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>活跃 Colab 设备</span>
            <Server className="w-4 h-4 text-emerald-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">{sessions.length}</div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            {usage?.estimated_hours_remaining
              ? `按当前速率预计可用 ${usage.estimated_hours_remaining.toFixed(1)} 小时`
              : `服务端活跃分配: ${usage?.active_assignments ?? 0}`}
          </div>
        </div>

        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>后台与一次性任务</span>
            <Play className="w-4 h-4 text-sky-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">{jobs.length}</div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            运行中 {jobs.filter((j) => j.status === 'running').length} · 已完成{' '}
            {jobs.filter((j) => j.status === 'succeeded').length}
          </div>
        </div>

        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
          <div className="flex items-center justify-between text-xs text-slate-500 dark:text-slate-400">
            <span>历史归档会话</span>
            <ShieldCheck className="w-4 h-4 text-violet-500" />
          </div>
          <div className="mt-2 text-2xl font-bold tracking-tight">{historyList.length}</div>
          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
            CLI 版本 {health?.cli_version || '-'} · Go {health?.go_version?.replace('go', '') || '-'}
          </div>
        </div>
      </div>

      {/* Active Devices + Identity Diagnostics */}
      <div className="grid grid-cols-1 lg:grid-cols-3 gap-6">
        <div className="lg:col-span-2 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
          <div className="flex items-center justify-between">
            <div>
              <h2 className="text-base font-semibold">活跃设备矩阵</h2>
              <p className="text-xs text-slate-500 dark:text-slate-400">实时同步自 Colab 服务端与本地 sessions.json</p>
            </div>
            <div className="flex items-center gap-2">
              <button
                onClick={() => onNavigate('devices')}
                className="text-xs px-3 py-1.5 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                全部管理
              </button>
              <button
                onClick={onOpenCreate}
                className="inline-flex items-center gap-1 text-xs px-3 py-1.5 rounded-lg bg-amber-500 text-slate-950 font-semibold hover:bg-amber-400 cursor-pointer"
              >
                <Plus className="w-3.5 h-3.5" /> 创建
              </button>
            </div>
          </div>

          {sessions.length === 0 ? (
            <div className="rounded-xl border border-dashed border-slate-300 dark:border-slate-800 p-10 text-center space-y-3">
              <Server className="w-9 h-9 text-slate-400 mx-auto" />
              <div className="text-sm font-medium text-slate-600 dark:text-slate-300">当前没有运行中的 Colab 设备</div>
              <p className="text-xs text-slate-500 max-w-md mx-auto">
                点击“新建设备”启动一台常驻 CPU / GPU / TPU 运行时，或前往“一次性任务”用 colab run 手动创建设备运行脚本（执行后保留设备，绝不自动释放）。
              </p>
            </div>
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-2 gap-3.5">
              {sessions.map((s) => (
                <div
                  key={`${s.name}-${s.endpoint}`}
                  className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-4 space-y-3"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <div
                        className={`p-2 rounded-lg ${
                          s.variant === 'GPU'
                            ? 'bg-emerald-500/15 text-emerald-400'
                            : s.variant === 'TPU'
                            ? 'bg-violet-500/15 text-violet-400'
                            : 'bg-sky-500/15 text-sky-400'
                        }`}
                      >
                        {s.variant === 'GPU' ? (
                          <Flame className="w-4 h-4" />
                        ) : s.variant === 'TPU' ? (
                          <Sparkles className="w-4 h-4" />
                        ) : (
                          <Cpu className="w-4 h-4" />
                        )}
                      </div>
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="font-semibold text-sm truncate">
                            {s.is_orphan ? '孤立会话 [?]' : s.name}
                          </span>
                          <span
                            className={`text-[10px] px-1.5 py-0.5 rounded-full font-medium ${
                              s.status === 'BUSY'
                                ? 'bg-amber-500/20 text-amber-400'
                                : 'bg-emerald-500/20 text-emerald-400'
                            }`}
                          >
                            {s.status}
                          </span>
                        </div>
                        <div className="text-xs text-slate-500 font-mono truncate">{s.endpoint}</div>
                      </div>
                    </div>
                    <span className="text-xs font-semibold px-2 py-0.5 rounded-md bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-200 shrink-0">
                      {s.hardware} · {s.shape}
                    </span>
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5 pt-1">
                    {!s.is_orphan && (
                      <>
                        <button
                          onClick={() => onNavigate('terminal', s.name)}
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
                        >
                          <TerminalSquare className="w-3.5 h-3.5 text-emerald-400" /> 终端
                        </button>
                        <button
                          onClick={() => onNavigate('workbench', s.name)}
                          className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
                        >
                          <Code2 className="w-3.5 h-3.5 text-sky-400" /> 执行
                        </button>
                      </>
                    )}
                    {s.connect_url && (
                      <a
                        href={s.connect_url}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700"
                      >
                        <ExternalLink className="w-3.5 h-3.5 text-amber-400" /> 官方网页
                      </a>
                    )}
                    {!s.is_orphan && (
                      <button
                        onClick={() => handleStopSession(s.name)}
                        className="ml-auto inline-flex items-center gap-1 text-xs px-2.5 py-1.5 rounded-lg bg-rose-500/15 text-rose-400 hover:bg-rose-500/25 cursor-pointer"
                      >
                        <Square className="w-3 h-3 fill-current" /> 停止
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        {/* Auth & Scope Health Card */}
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
          <div className="flex items-center justify-between">
            <h2 className="text-base font-semibold">身份与权限诊断</h2>
            <button
              onClick={() => void loadDiagnostics(true)}
              disabled={loadingWhoami}
              className="text-xs px-2.5 py-1 rounded-lg border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              {loadingWhoami ? '检测中...' : '重新检测'}
            </button>
          </div>

          {whoami ? (
            <div className="space-y-3 text-xs">
              <div className="flex items-center justify-between py-1 border-b border-slate-200 dark:border-slate-800">
                <span className="text-slate-500">Auth Provider</span>
                <span className="font-mono font-semibold uppercase">{whoami.auth_provider || health?.auth_mode}</span>
              </div>
              <div className="flex items-center justify-between py-1 border-b border-slate-200 dark:border-slate-800">
                <span className="text-slate-500">账号邮箱</span>
                <span className="font-mono truncate max-w-[180px]">{whoami.email || '未知'}</span>
              </div>
              <div className="flex items-center justify-between py-1 border-b border-slate-200 dark:border-slate-800">
                <span className="text-slate-500">Token 有效期</span>
                <span className="font-mono">{whoami.expires_in || '-'}</span>
              </div>

              {whoami.error ? (
                <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 space-y-1.5 text-amber-200">
                  <div className="font-semibold">tokeninfo 校验请求失败</div>
                  <div className="opacity-80 break-all">{whoami.error}</div>
                  {whoami.hint && <div className="text-amber-300">{whoami.hint}</div>}
                </div>
              ) : (
                <div className="space-y-1.5">
                  <div className="text-slate-500 font-medium">Colab 必需 OAuth Scope 检查：</div>
                  {REQUIRED_SCOPES.map((sc) => {
                    const ok = whoami.scopes?.includes(sc);
                    const short = sc.split('/').pop() || sc;
                    return (
                      <div key={sc} className="flex items-center justify-between">
                        <span className="font-mono text-[11px] text-slate-400">{short}</span>
                        {ok ? (
                          <span className="inline-flex items-center gap-1 text-emerald-400">
                            <CheckCircle2 className="w-3.5 h-3.5" /> 正常
                          </span>
                        ) : (
                          <span className="text-rose-400 font-medium">缺失</span>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              {!whoami.healthy && whoami.fix_command && (
                <div className="pt-2 space-y-1.5">
                  <div className="flex items-center justify-between">
                    <span className="text-slate-400">ADC 一键重签命令：</span>
                    <button
                      onClick={() => copyCmd(whoami.fix_command!)}
                      className="inline-flex items-center gap-1 text-amber-400 hover:underline cursor-pointer"
                    >
                      <Copy className="w-3 h-3" /> 复制
                    </button>
                  </div>
                  <pre className="p-2.5 rounded-lg bg-slate-950 border border-slate-800 text-[10px] font-mono text-slate-300 overflow-x-auto">
                    {whoami.fix_command}
                  </pre>
                </div>
              )}
            </div>
          ) : (
            <div className="text-xs text-slate-400 py-8 text-center">正在检测凭据状态...</div>
          )}
        </div>
      </div>

      {/* Recent Jobs */}
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5">
        <div className="flex items-center justify-between mb-3">
          <h2 className="text-base font-semibold">最近任务活动</h2>
          <button
            onClick={() => onNavigate('ephemeral')}
            className="text-xs text-amber-500 hover:underline cursor-pointer"
          >
            前往任务队列
          </button>
        </div>
        {jobs.length === 0 ? (
          <div className="text-xs text-slate-500 py-4 text-center">本次服务启动后暂无后台任务记录</div>
        ) : (
          <div className="divide-y divide-slate-200 dark:divide-slate-800">
            {jobs.slice(0, 6).map((j) => (
              <div key={j.id} className="py-2.5 flex items-center justify-between gap-4 text-xs">
                <div className="flex items-center gap-3 min-w-0">
                  <span className="px-2 py-0.5 rounded-md font-mono uppercase bg-slate-100 dark:bg-slate-800 text-slate-600 dark:text-slate-300">
                    {j.type}
                  </span>
                  <span className="font-medium truncate">{j.title}</span>
                </div>
                <div className="flex items-center gap-3 shrink-0">
                  <span
                    className={`px-2 py-0.5 rounded-full font-medium ${
                      j.status === 'succeeded'
                        ? 'bg-emerald-500/15 text-emerald-400'
                        : j.status === 'failed'
                        ? 'bg-rose-500/15 text-rose-400'
                        : j.status === 'retrying'
                        ? 'bg-amber-500/15 text-amber-400'
                        : j.status === 'running'
                        ? 'bg-sky-500/15 text-sky-400'
                        : 'bg-slate-500/15 text-slate-400'
                    }`}
                  >
                    {j.status === 'retrying' ? `等待重试 (第${j.attempt || 1}次)` : j.status}
                  </span>
                  <span className="text-slate-500 font-mono">{new Date(j.created_at).toLocaleTimeString()}</span>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};
