import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Lock } from 'lucide-react';
import { api, saveToken, subscribeGlobalEvents } from './api/client';
import { CreateDeviceModal } from './components/CreateDeviceModal';
import { Layout, type NavTab } from './components/Layout';
import { ToastProvider, useToast } from './components/Toast';
import { Dashboard } from './pages/Dashboard';
import { Devices } from './pages/Devices';
import { EphemeralJobs } from './pages/EphemeralJobs';
import { Files } from './pages/Files';
import { HistoryPage } from './pages/History';
import { JasnaStudio } from './pages/JasnaStudio';
import { Packages } from './pages/Packages';
import { SettingsPage } from './pages/Settings';
import { TerminalPage, type TerminalAttachRequest } from './pages/Terminal';
import { Workbench } from './pages/Workbench';
import type { HealthInfo, Job, SessionInfo, UsageInfo } from './types';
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
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [usage, setUsage] = useState<UsageInfo | null>(null);
  const [usageError, setUsageError] = useState('');
  const [jobs, setJobs] = useState<Job[]>([]);
  const [refreshing, setRefreshing] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [autoRefreshSec, setAutoRefreshSec] = useState(30);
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

  const refreshAll = useCallback(
    async (force = false) => {
      setRefreshing(true);
      try {
        const [hRes, jRes, cfgRes, sRes, uRes] = await Promise.allSettled([
          api.health(),
          api.listJobs(),
          api.getSettings(),
          api.listSessions(force),
          api.usage(force),
        ]);
        if (hRes.status === 'fulfilled') setHealth(hRes.value);
        if (jRes.status === 'fulfilled') syncJobsWithNotify(jRes.value.jobs || []);
        if (cfgRes.status === 'fulfilled') setAutoRefreshSec(cfgRes.value.config.auto_refresh_sec);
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
      onStateChange: (connected) => {
        setGlobalStreamConnected(connected);
      },
    });
    return unsub;
  }, [authenticated, syncJobsWithNotify, refreshSessionsOnly]);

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
        sessions={sessions}
        usage={usage}
        health={health}
        jobs={jobs}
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
            sessions={sessions}
            usage={usage}
            usageError={usageError}
            health={health}
            jobs={jobs}
            onNavigate={navigate}
            onOpenCreate={() => setCreateOpen(true)}
            onRefresh={() => void refreshAll(true)}
          />
        )}
        {tab === 'devices' && (
          <Devices
            sessions={sessions}
            jobs={jobs}
            onRefresh={() => void refreshAll(true)}
            onJobsChanged={refreshJobsOnly}
            onOpenCreate={() => setCreateOpen(true)}
            onNavigate={navigate}
          />
        )}
        {tab === 'jasna' && (
          <JasnaStudio
            sessions={sessions}
            initialSession={targetSession}
            visible={tab === 'jasna'}
            onOpenTerminal={(sess, tabId, title) => {
              setAttachTabReq({ seq: Date.now(), session: sess, tabId, title });
              navigate('terminal', sess);
            }}
          />
        )}
        {tab === 'workbench' && <Workbench sessions={sessions} initialSession={targetSession} />}
        {tab === 'ephemeral' && <EphemeralJobs jobs={jobs} usage={usage} onJobsChanged={refreshAll} />}
        {filesMounted && (
          <div className={tab === 'files' ? 'block' : 'hidden'}>
            <Files
              sessions={sessions}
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
              sessions={sessions}
              initialSession={targetSession}
              visible={tab === 'terminal'}
              openSplitSignal={openSplitSignal}
              attachTabRequest={attachTabReq}
              onConnectionChange={handleTerminalConnChange}
              onUploadCountChange={setTerminalUploads}
            />
          </div>
        )}
        {tab === 'packages' && <Packages sessions={sessions} initialSession={targetSession} />}
        {tab === 'history' && <HistoryPage />}
        {tab === 'settings' && <SettingsPage onUpdated={refreshAll} />}
      </Layout>

      <CreateDeviceModal
        open={createOpen}
        usage={usage}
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
