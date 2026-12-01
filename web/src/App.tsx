import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Lock } from 'lucide-react';
import { api, saveToken, subscribeGlobalEvents } from './api/client';
import { CreateDeviceModal } from './components/CreateDeviceModal';
import { Layout, type NavTab } from './components/Layout';
import { ToastProvider, useToast } from './components/Toast';
import { AccountsPage } from './pages/Accounts';
import { Dashboard } from './pages/Dashboard';
import { Devices } from './pages/Devices';
import { Files } from './pages/Files';
import { HistoryPage } from './pages/History';
import { JasnaStudio } from './pages/JasnaStudio';
import { Packages } from './pages/Packages';
import { SettingsPage } from './pages/Settings';
import { TerminalPage, type TerminalAttachRequest } from './pages/Terminal';
import { Workbench } from './pages/Workbench';
import type { AccountSummary, HealthInfo, Job, RuntimeAlertEvent, SessionInfo, UsageInfo } from './types';
import { formatDurationShort } from './utils/runtime';
import { parseRouteFromLocation, pushRoute, TAB_TITLES } from './utils/router';

const AppInner: React.FC = () => {
  const { pushToast } = useToast();
  const [authChecked, setAuthChecked] = useState(false);
  const [authenticated, setAuthenticated] = useState(true);
  const [tokenInput, setTokenInput] = useState('');

  const initialRoute = parseRouteFromLocation();
  const [tab, setTab] = useState<NavTab>(initialRoute.tab);
  const [targetSession, setTargetSession] = useState<string | undefined>(initialRoute.session);
  const [dark, setDark] = useState(() => localStorage.getItem('colab_theme') !== 'light');

  const [health, setHealth] = useState<HealthInfo | null>(null);
  const [accounts, setAccounts] = useState<AccountSummary[]>([]);
  const [defaultAccountId, setDefaultAccountId] = useState<string>('default');
  const [accountScope, setAccountScope] = useState<string>(() => {
    return localStorage.getItem('colab_account_scope') || 'all';
  });
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [usage, setUsage] = useState<UsageInfo | null>(null);
  const [usageError, setUsageError] = useState('');
  const [jobs, setJobs] = useState<Job[]>([]);
  const [refreshing, setRefreshing] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [autoRefreshSec, setAutoRefreshSec] = useState(30);
  const [runtimeAlertIntervalHours, setRuntimeAlertIntervalHours] = useState(6);
  const [globalStreamConnected, setGlobalStreamConnected] = useState(false);
  const [terminalMounted, setTerminalMounted] = useState(() => initialRoute.tab === 'terminal');
  const [filesMounted, setFilesMounted] = useState(() => initialRoute.tab === 'files');
  const [terminalConnected, setTerminalConnected] = useState(false);
  const [terminalConnectedCount, setTerminalConnectedCount] = useState(0);
  const [terminalSession, setTerminalSession] = useState('');
  const [terminalUploads, setTerminalUploads] = useState(0);
  const [filesUploads, setFilesUploads] = useState(0);
  const [openSplitSignal, setOpenSplitSignal] = useState(0);
  const [attachTabReq, setAttachTabReq] = useState<TerminalAttachRequest | null>(null);
  const prevJobStatusRef = useRef<Record<string, Job['status']>>({});

  useEffect(() => {
    if (tab === 'terminal') setTerminalMounted(true);
    if (tab === 'files') setFilesMounted(true);
  }, [tab]);

  const handleTerminalConnChange = useCallback((conn: boolean, sess: string, count = 0) => {
    setTerminalConnected(conn);
    setTerminalSession(sess);
    setTerminalConnectedCount(count);
  }, []);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark);
    localStorage.setItem('colab_theme', dark ? 'dark' : 'light');
  }, [dark]);

  const syncJobsWithNotify = useCallback(
    (nextJobs: Job[], triggerSessionRefresh?: () => void) => {
      const prevMap = prevJobStatusRef.current;
      let shouldRefreshSessions = false;
      for (const job of nextJobs) {
        const prev = prevMap[job.id];
        if (job.type === 'new' && prev && prev !== job.status) {
          if (job.status === 'succeeded') {
            pushToast({
              type: 'success',
              title: '后台设备创建成功',
              detail: `${job.title}（共尝试 ${job.attempt || 1} 次）`,
            });
            shouldRefreshSessions = true;
          } else if (job.status === 'failed') {
            pushToast({
              type: 'error',
              title: '后台设备创建失败',
              detail: job.hint || job.error || `退出码 ${job.exit_code}`,
            });
          }
        }
        prevMap[job.id] = job.status;
      }
      setJobs(nextJobs);
      if (shouldRefreshSessions && triggerSessionRefresh) {
        triggerSessionRefresh();
      }
    },
    [pushToast]
  );

  const refreshSessionsOnly = useCallback(async () => {
    try {
      const res = await api.listSessions();
      setSessions(res.sessions || []);
    } catch {
      // ignore background refresh error
    }
  }, []);

  const refreshAccountsOnly = useCallback(async () => {
    try {
      const res = await api.listAccounts();
      setAccounts(res.accounts || []);
      if (res.default_account_id) {
        setDefaultAccountId(res.default_account_id);
      }
    } catch {
      // ignore background refresh error
    }
  }, []);

  useEffect(() => {
    localStorage.setItem('colab_account_scope', accountScope);
  }, [accountScope]);

  useEffect(() => {
    if (accountScope !== 'all' && accounts.length > 0 && !accounts.some((a) => a.id === accountScope)) {
      setAccountScope('all');
    }
  }, [accounts, accountScope]);

  const refreshAll = useCallback(
    async (force = false) => {
      setRefreshing(true);
      try {
        const [hRes, aRes, jRes, cfgRes, sRes, uRes] = await Promise.allSettled([
          api.health(),
          api.listAccounts(),
          api.listJobs(),
          api.getSettings(),
          api.listSessions(force),
          api.usage(force),
        ]);
        if (hRes.status === 'fulfilled') setHealth(hRes.value);
        if (aRes.status === 'fulfilled') {
          setAccounts(aRes.value.accounts || []);
          if (aRes.value.default_account_id) {
            setDefaultAccountId(aRes.value.default_account_id);
          }
        }
        if (jRes.status === 'fulfilled') syncJobsWithNotify(jRes.value.jobs || []);
        if (cfgRes.status === 'fulfilled') {
          setAutoRefreshSec(cfgRes.value.config.auto_refresh_sec);
          setRuntimeAlertIntervalHours(cfgRes.value.config.runtime_alert_interval_hours ?? 6);
        }
        if (sRes.status === 'fulfilled') {
          setSessions(sRes.value.sessions || []);
        }
        if (uRes.status === 'fulfilled') {
          setUsage(uRes.value);
          setUsageError('');
        } else {
          setUsageError(uRes.reason instanceof Error ? uRes.reason.message : '获取失败');
        }
      } finally {
        setRefreshing(false);
      }
    },
    [syncJobsWithNotify]
  );

  const refreshJobsOnly = useCallback(async () => {
    try {
      const j = await api.listJobs();
      syncJobsWithNotify(j.jobs || [], refreshSessionsOnly);
    } catch {
      // ignore
    }
  }, [syncJobsWithNotify, refreshSessionsOnly]);

  useEffect(() => {
    api
      .authStatus()
      .then((res) => {
        setAuthenticated(!res.required || res.authenticated);
        setAuthChecked(true);
        if (!res.required || res.authenticated) {
          refreshAll();
        }
      })
      .catch(() => {
        setAuthChecked(true);
        refreshAll();
      });
  }, [refreshAll]);

  useEffect(() => {
    if (!authenticated) {
      setGlobalStreamConnected(false);
      return;
    }
    const unsub = subscribeGlobalEvents({
      onSessions: (nextSessions) => {
        setSessions(nextSessions);
      },
      onJobs: (nextJobs) => {
        syncJobsWithNotify(nextJobs, refreshSessionsOnly);
      },
      onUsage: (nextUsage) => {
        setUsage(nextUsage);
        setUsageError('');
      },
      onAccounts: (payload) => {
        setAccounts(payload.accounts || []);
        if (payload.default_account_id) {
          setDefaultAccountId(payload.default_account_id);
        }
      },
      onRuntimeAlert: (alert: RuntimeAlertEvent) => {
        const remainText =
          alert.remaining_sec > 0 ? formatDurationShort(alert.remaining_sec * 1000) : '已达上限';
        const accPrefix = alert.account_name ? `[${alert.account_name}] ` : '';
        if (alert.alert_kind === 'final_countdown') {
          pushToast({
            type: 'error',
            title: `设备 ${accPrefix}${alert.session_name} 即将强制回收（剩余不足 ${alert.final_lead_minutes || 30} 分钟）`,
            detail: `距 24h 上限仅剩 ${remainText}，请立即保存数据或迁移任务至新设备。`,
          });
          return;
        }
        pushToast({
          type: alert.severity === 'critical' ? 'error' : 'info',
          title: `设备 ${accPrefix}${alert.session_name} 已运行满 ${alert.milestone_hours} 小时`,
          detail: `距 24h 强制回收上限约剩 ${remainText}，请合理安排长耗时任务。`,
        });
      },
      onStateChange: (connected) => {
        setGlobalStreamConnected(connected);
      },
    });
    return unsub;
  }, [authenticated, syncJobsWithNotify, refreshSessionsOnly, pushToast]);

  useEffect(() => {
    if (!authenticated || autoRefreshSec <= 0 || globalStreamConnected) return;
    const timer = setInterval(() => {
      refreshAll();
    }, autoRefreshSec * 1000);
    return () => clearInterval(timer);
  }, [authenticated, autoRefreshSec, globalStreamConnected, refreshAll]);

  const hasActiveJobs = jobs.some(
    (j) => j.status === 'pending' || j.status === 'running' || j.status === 'retrying'
  );

  useEffect(() => {
    if (!authenticated || !hasActiveJobs || globalStreamConnected) return;
    const fastTimer = setInterval(() => {
      refreshJobsOnly();
    }, 3000);
    return () => clearInterval(fastTimer);
  }, [authenticated, hasActiveJobs, globalStreamConnected, refreshJobsOnly]);

  const handleLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api.authVerify(tokenInput);
      saveToken(tokenInput);
      setAuthenticated(true);
      refreshAll();
    } catch (err) {
      pushToast({ type: 'error', title: '令牌验证失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  useEffect(() => {
    document.title = `${TAB_TITLES[tab]} — Colab Web 控制台`;
  }, [tab]);

  useEffect(() => {
    if (window.location.pathname === '/' || window.location.pathname === '') {
      pushRoute('dashboard', undefined, true);
    }
    const onPopState = () => {
      const next = parseRouteFromLocation();
      setTab(next.tab);
      setTargetSession(next.session);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, []);

  const navigate = (nextTab: NavTab, session?: string) => {
    const nextSess = session !== undefined ? session : targetSession;
    if (session !== undefined) setTargetSession(session);
    setTab(nextTab);
    pushRoute(nextTab, nextSess);
  };

  const scopedSessions =
    accountScope === 'all'
      ? sessions
      : sessions.filter((s) => (s.account_id || 'default') === accountScope);
  const scopedJobs =
    accountScope === 'all'
      ? jobs
      : jobs.filter((j) => (j.account_id || 'default') === accountScope);
  const scopedUsage: UsageInfo | null = React.useMemo(() => {
    if (!usage) return null;
    if (accountScope === 'all') return usage;
    const matched = usage.accounts?.find((item) => item.account_id === accountScope);
    if (!matched) return usage;
    return {
      balance: matched.balance,
      usage_rate_hourly: matched.usage_rate_hourly,
      active_assignments: matched.active_assignments,
      estimated_hours_remaining: matched.estimated_hours_remaining,
      low_balance_alert: matched.low_balance_alert,
      account_id: matched.account_id,
      account_name: matched.account_name,
      account_email: matched.account_email,
      account_color: matched.account_color,
      accounts: usage.accounts,
    };
  }, [usage, accountScope]);

  if (!authChecked) {
    return <div className="min-h-screen bg-slate-950 flex items-center justify-center text-sm text-slate-400">正在初始化控制台...</div>;
  }

  if (!authenticated) {
    return (
      <div className="min-h-screen bg-slate-950 flex items-center justify-center p-4">
        <form onSubmit={handleLogin} className="w-full max-w-sm rounded-2xl border border-slate-800 bg-slate-900 p-6 space-y-4 shadow-2xl">
          <div className="flex items-center gap-2.5">
            <Lock className="w-5 h-5 text-amber-400" />
            <h1 className="text-base font-semibold text-slate-100">Colab Web 访问验证</h1>
          </div>
          <p className="text-xs text-slate-400">服务端已启用 --token 安全认证，请输入访问令牌以继续。</p>
          <input
            type="password"
            value={tokenInput}
            onChange={(e) => setTokenInput(e.target.value)}
            placeholder="输入访问令牌..."
            className="w-full rounded-xl border border-slate-700 bg-slate-950 px-3.5 py-2.5 text-sm text-slate-100"
          />
          <button type="submit" className="w-full py-2.5 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-sm font-semibold cursor-pointer">
            验证进入
          </button>
        </form>
      </div>
    );
  }

  return (
    <>
      <Layout
        activeTab={tab}
        onSelectTab={(t) => navigate(t)}
        sessions={scopedSessions}
        allSessions={sessions}
        accounts={accounts}
        accountScope={accountScope}
        onChangeAccountScope={setAccountScope}
        usage={scopedUsage}
        health={health}
        jobs={scopedJobs}
        dark={dark}
        onToggleTheme={() => setDark((d) => !d)}
        onRefresh={() => void refreshAll(true)}
        refreshing={refreshing}
        onOpenCreate={() => setCreateOpen(true)}
        terminalConnected={terminalConnected}
        terminalConnectedCount={terminalConnectedCount}
        terminalSession={terminalSession}
        activeUploadsCount={terminalUploads + filesUploads}
      >
        {tab === 'dashboard' && (
          <Dashboard
            sessions={scopedSessions}
            allSessions={sessions}
            accounts={accounts}
            accountScope={accountScope}
            onChangeAccountScope={setAccountScope}
            usage={scopedUsage}
            rawUsage={usage}
            usageError={usageError}
            health={health}
            jobs={scopedJobs}
            runtimeAlertIntervalHours={runtimeAlertIntervalHours}
            onNavigate={navigate}
            onOpenCreate={() => setCreateOpen(true)}
            onRefresh={() => void refreshAll(true)}
          />
        )}
        {tab === 'devices' && (
          <Devices
            sessions={scopedSessions}
            allSessions={sessions}
            accounts={accounts}
            accountScope={accountScope}
            onChangeAccountScope={setAccountScope}
            jobs={scopedJobs}
            runtimeAlertIntervalHours={runtimeAlertIntervalHours}
            onRefresh={() => void refreshAll(true)}
            onJobsChanged={refreshJobsOnly}
            onOpenCreate={() => setCreateOpen(true)}
            onNavigate={navigate}
          />
        )}
        {tab === 'jasna' && (
          <JasnaStudio
            sessions={scopedSessions}
            initialSession={targetSession}
            visible={tab === 'jasna'}
            onOpenTerminal={(sess, tabId, title) => {
              setAttachTabReq({ seq: Date.now(), session: sess, tabId, title });
              navigate('terminal', sess);
            }}
          />
        )}
        {tab === 'workbench' && <Workbench sessions={scopedSessions} initialSession={targetSession} />}
        {filesMounted && (
          <div className={tab === 'files' ? 'block' : 'hidden'}>
            <Files
              sessions={scopedSessions}
              initialSession={targetSession}
              visible={tab === 'files'}
              onUploadCountChange={setFilesUploads}
              onOpenTerminalSplit={(sess) => {
                setOpenSplitSignal((n) => n + 1);
                navigate('terminal', sess);
              }}
            />
          </div>
        )}
        {terminalMounted && (
          <div className={tab === 'terminal' ? 'h-full' : 'hidden'}>
            <TerminalPage
              sessions={scopedSessions}
              initialSession={targetSession}
              visible={tab === 'terminal'}
              openSplitSignal={openSplitSignal}
              attachTabRequest={attachTabReq}
              onConnectionChange={handleTerminalConnChange}
              onUploadCountChange={setTerminalUploads}
            />
          </div>
        )}
        {tab === 'packages' && <Packages sessions={scopedSessions} initialSession={targetSession} />}
        {tab === 'history' && <HistoryPage />}
        {tab === 'accounts' && (
          <AccountsPage
            accounts={accounts}
            sessions={sessions}
            onRefreshAccounts={refreshAccountsOnly}
            onSelectScopeAndNavigate={(nextScope, nextTab) => {
              setAccountScope(nextScope);
              navigate(nextTab);
            }}
          />
        )}
        {tab === 'settings' && <SettingsPage onUpdated={refreshAll} />}
      </Layout>

      <CreateDeviceModal
        open={createOpen}
        usage={usage}
        accounts={accounts}
        defaultAccountId={defaultAccountId}
        initialAccountId={accountScope !== 'all' ? accountScope : defaultAccountId}
        onClose={() => setCreateOpen(false)}
        onCreated={(createdJob) => {
          prevJobStatusRef.current[createdJob.id] = createdJob.status;
          refreshJobsOnly();
        }}
      />
    </>
  );
};

export default function App() {
  return (
    <ToastProvider>
      <AppInner />
    </ToastProvider>
  );
}
