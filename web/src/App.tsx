import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Lock } from 'lucide-react';
import { api, saveToken, subscribeGlobalEvents } from './api/client';
import { getSessionKey, isAccountReadyForColab } from './components/AccountBadge';
import { CreateDeviceModal } from './components/CreateDeviceModal';
import { JasnaCreateTaskModal, type JasnaPrefillFilesInput } from './components/JasnaCreateTaskModal';
import { Layout, type NavTab } from './components/Layout';
import { LogCenterDrawer } from './components/LogCenterDrawer';
import { SetupWizardModal } from './components/SetupWizardModal';
import { ToastProvider, useToast } from './components/Toast';
import { ConfirmProvider } from './components/ui/ConfirmDialog';
import { AccountsPage } from './pages/Accounts';
import { Dashboard } from './pages/Dashboard';
import { Devices } from './pages/Devices';
import { Files, type FilesSubTabRequest } from './pages/Files';
import { HistoryPage } from './pages/History';
import { JasnaStudio } from './pages/JasnaStudio';
import { LogsPage } from './pages/Logs';
import { Packages } from './pages/Packages';
import { SettingsPage } from './pages/Settings';
import { TerminalPage, type TerminalAttachRequest } from './pages/Terminal';
import { Workbench } from './pages/Workbench';
import type { AccountSummary, ActivityLogEntry, HealthInfo, JasnaConfigResponse, JasnaKeysSnapshot, Job, RuntimeAlertEvent, SessionInfo, TaskPoolSnapshot, UsageInfo, WizardSource } from './types';
import {
  COLAB_RUNTIME_HOURS_PRO_PLUS,
  COLAB_RUNTIME_HOURS_STANDARD,
  formatDurationShort,
  formatRuntimeHours,
  type ColabRuntimeLimits,
} from './utils/runtime';
import { isRootPath, parseRouteFromLocation, pushRoute, TAB_TITLES } from './utils/router';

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
    const saved = localStorage.getItem('colab_account_scope') || 'all';
    return saved.startsWith('provider:') ? 'all' : saved;
  });
  const [sessions, setSessions] = useState<SessionInfo[]>([]);
  const [sessionsLoaded, setSessionsLoaded] = useState(false);
  const [usage, setUsage] = useState<UsageInfo | null>(null);
  const [usageError, setUsageError] = useState('');
  const [jobs, setJobs] = useState<Job[]>([]);
  const [refreshing, setRefreshing] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [createInitialAccountId, setCreateInitialAccountId] = useState<string | undefined>(undefined);
  const [wizardOpen, setWizardOpen] = useState(false);
  const [wizardInitialSource, setWizardInitialSource] = useState<WizardSource | null>(null);
  const [wizardAutoOpened, setWizardAutoOpened] = useState(false);
  const wasRootRef = useRef(isRootPath());
  const initialLandingHandledRef = useRef(false);
  const [autoRefreshSec, setAutoRefreshSec] = useState(30);
  const [runtimeAlertIntervalHours, setRuntimeAlertIntervalHours] = useState(6);
  const [colabRuntimeHoursPro, setColabRuntimeHoursPro] = useState(COLAB_RUNTIME_HOURS_STANDARD);
  const [colabRuntimeHoursProPlus, setColabRuntimeHoursProPlus] = useState(COLAB_RUNTIME_HOURS_PRO_PLUS);
  const [colabBlockStopWhenJasnaRunning, setColabBlockStopWhenJasnaRunning] = useState(false);
  const colabRuntimeLimits = useMemo<ColabRuntimeLimits>(
    () => ({ proHours: colabRuntimeHoursPro, proPlusHours: colabRuntimeHoursProPlus }),
    [colabRuntimeHoursPro, colabRuntimeHoursProPlus]
  );
  const [globalStreamConnected, setGlobalStreamConnected] = useState(false);
  const [terminalMounted, setTerminalMounted] = useState(() => initialRoute.tab === 'terminal');
  const [filesMounted, setFilesMounted] = useState(() => initialRoute.tab === 'files');
  const [logsInitialSubTab, setLogsInitialSubTab] = useState<'events' | 'cli'>('events');
  const [terminalConnected, setTerminalConnected] = useState(false);
  const [terminalConnectedCount, setTerminalConnectedCount] = useState(0);
  const [terminalSession, setTerminalSession] = useState('');
  const [terminalUploads, setTerminalUploads] = useState(0);
  const [filesUploads, setFilesUploads] = useState(0);
  const [filesSubTabReq, setFilesSubTabReq] = useState<FilesSubTabRequest | null>(null);
  const [openSplitSignal, setOpenSplitSignal] = useState(0);
  const [attachTabReq, setAttachTabReq] = useState<TerminalAttachRequest | null>(null);
  const [quickCreateTaskReq, setQuickCreateTaskReq] = useState<JasnaPrefillFilesInput | null>(null);
  const [quickJasnaCfgMeta, setQuickJasnaCfgMeta] = useState<JasnaConfigResponse | null>(null);
  const [recentLogs, setRecentLogs] = useState<ActivityLogEntry[]>([]);
  const [taskPool, setTaskPool] = useState<TaskPoolSnapshot | null>(null);
  const [jasnaKeys, setJasnaKeys] = useState<JasnaKeysSnapshot | null>(null);
  const [latestLogSeq, setLatestLogSeq] = useState(0);
  const [lastReadLogSeq, setLastReadLogSeq] = useState<number>(() => {
    const raw = Number(localStorage.getItem('colab_logs_last_read_seq') || '0');
    return Number.isFinite(raw) && raw > 0 ? raw : 0;
  });
  const [readLogSeqs, setReadLogSeqs] = useState<number[]>(() => {
    try {
      const parsed = JSON.parse(localStorage.getItem('colab_logs_read_seqs') || '[]');
      return Array.isArray(parsed)
        ? parsed.filter((x): x is number => typeof x === 'number' && Number.isFinite(x) && x > 0)
        : [];
    } catch {
      return [];
    }
  });
  const [logDrawerOpen, setLogDrawerOpen] = useState(false);
  const [latestLogEntry, setLatestLogEntry] = useState<ActivityLogEntry | null>(null);
  const [logsClearedTick, setLogsClearedTick] = useState(0);
  const prevJobStatusRef = useRef<Record<string, Job['status']>>({});
  const pendingMarkReadSeqRef = useRef<number>(0);
  const pendingSingleReadSeqsRef = useRef<Set<number>>(new Set());
  const postCreateRefreshTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (postCreateRefreshTimerRef.current !== null) {
        window.clearTimeout(postCreateRefreshTimerRef.current);
        postCreateRefreshTimerRef.current = null;
      }
    };
  }, []);

  const syncLatestLogSeq = useCallback((seq: number) => {
    setLatestLogSeq((prev) => (seq > prev ? seq : prev));
  }, []);

  const syncLastReadLogSeq = useCallback((seq?: number, readSeqs?: number[]) => {
    let effectiveLastRead: number | undefined;
    if (typeof seq === 'number' && Number.isFinite(seq) && seq >= 0) {
      let nextVal = seq;
      if (seq >= pendingMarkReadSeqRef.current) {
        pendingMarkReadSeqRef.current = 0;
      } else {
        nextVal = Math.max(seq, pendingMarkReadSeqRef.current);
      }
      effectiveLastRead = nextVal;
      setLastReadLogSeq(nextVal);
      localStorage.setItem('colab_logs_last_read_seq', String(nextVal));
    }

    if (Array.isArray(readSeqs)) {
      const merged = new Set<number>();
      for (const item of readSeqs) {
        if (typeof item === 'number' && Number.isFinite(item) && item > 0) {
          if (effectiveLastRead === undefined || item > effectiveLastRead) {
            merged.add(item);
          }
        }
      }
      for (const p of pendingSingleReadSeqsRef.current) {
        if (effectiveLastRead === undefined || p > effectiveLastRead) {
          merged.add(p);
        } else {
          pendingSingleReadSeqsRef.current.delete(p);
        }
      }
      const nextArr = Array.from(merged).sort((a, b) => a - b);
      setReadLogSeqs(nextArr);
      localStorage.setItem('colab_logs_read_seqs', JSON.stringify(nextArr));
    } else if (effectiveLastRead !== undefined) {
      const watermark = effectiveLastRead;
      setReadLogSeqs((prev) => {
        const filtered = prev.filter((item) => item > watermark);
        if (filtered.length !== prev.length) {
          localStorage.setItem('colab_logs_read_seqs', JSON.stringify(filtered));
          return filtered;
        }
        return prev;
      });
    }
  }, []);

  const markSingleLogRead = useCallback(
    (seq: number) => {
      if (!seq || seq <= lastReadLogSeq) return;
      pendingSingleReadSeqsRef.current.add(seq);
      setReadLogSeqs((prev) => {
        if (prev.includes(seq)) return prev;
        const next = [...prev, seq].sort((a, b) => a - b);
        localStorage.setItem('colab_logs_read_seqs', JSON.stringify(next));
        return next;
      });
      void api
        .markActivityLogsRead(seq, true)
        .then((res) => {
          pendingSingleReadSeqsRef.current.delete(seq);
          syncLastReadLogSeq(res.last_read_seq, res.read_seqs);
          if (res.latest_seq > 0) {
            syncLatestLogSeq(res.latest_seq);
          }
        })
        .catch(() => {
          pendingSingleReadSeqsRef.current.delete(seq);
        });
    },
    [lastReadLogSeq, syncLastReadLogSeq, syncLatestLogSeq]
  );

  const markAllLogsRead = useCallback(() => {
    const target = Math.max(latestLogSeq, recentLogs[0]?.seq || 0);
    if (target > pendingMarkReadSeqRef.current) {
      pendingMarkReadSeqRef.current = target;
    }
    pendingSingleReadSeqsRef.current.clear();
    setReadLogSeqs([]);
    localStorage.removeItem('colab_logs_read_seqs');
    setLastReadLogSeq((prev) => {
      const next = Math.max(prev, target);
      localStorage.setItem('colab_logs_last_read_seq', String(next));
      return next;
    });
    void api
      .markActivityLogsRead(target > 0 ? target : undefined)
      .then((res) => {
        if (pendingMarkReadSeqRef.current <= Math.max(target, res.last_read_seq)) {
          pendingMarkReadSeqRef.current = 0;
        }
        syncLastReadLogSeq(res.last_read_seq, res.read_seqs);
        if (res.latest_seq > 0) {
          syncLatestLogSeq(res.latest_seq);
        }
      })
      .catch(() => {
        if (pendingMarkReadSeqRef.current === target) {
          pendingMarkReadSeqRef.current = 0;
        }
      });
  }, [latestLogSeq, recentLogs, syncLastReadLogSeq, syncLatestLogSeq]);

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
              actionLabel: '查看日志',
              onAction: () => setLogDrawerOpen(true),
            });
            shouldRefreshSessions = true;
          } else if (job.status === 'failed') {
            pushToast({
              type: 'error',
              title: '后台设备创建失败',
              detail: job.hint || job.error || `退出码 ${job.exit_code}`,
              actionLabel: '查看日志',
              onAction: () => setLogDrawerOpen(true),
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

  const refreshSessionsOnly = useCallback(async (force = false) => {
    try {
      const res = await api.listSessions(force);
      const nextList = res.sessions || [];
      setSessions(nextList);
      setSessionsLoaded(true);
      if (force && nextList.some((s) => s.is_orphan)) {
        if (postCreateRefreshTimerRef.current !== null) {
          window.clearTimeout(postCreateRefreshTimerRef.current);
        }
        postCreateRefreshTimerRef.current = window.setTimeout(() => {
          postCreateRefreshTimerRef.current = null;
          void api
            .listSessions(true)
            .then((followRes) => {
              setSessions(followRes.sessions || []);
              setSessionsLoaded(true);
            })
            .catch(() => {
              // ignore background retry error
            });
        }, 2000);
      }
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
    if (
      accountScope !== 'all' &&
      !accountScope.startsWith('provider:') &&
      accounts.length > 0 &&
      !accounts.some((a) => a.id === accountScope)
    ) {
      setAccountScope('all');
    }
  }, [accounts, accountScope]);

  const refreshAll = useCallback(
    async (force = false) => {
      setRefreshing(true);
      try {
        await Promise.allSettled([
          api.health().then((h) => setHealth(h)),
          api.listAccounts().then((a) => {
            setAccounts(a.accounts || []);
            if (a.default_account_id) {
              setDefaultAccountId(a.default_account_id);
            }
          }),
          api.listJobs().then((j) => syncJobsWithNotify(j.jobs || [])),
          api.getSettings().then((cfg) => {
            setAutoRefreshSec(cfg.config.auto_refresh_sec);
            setRuntimeAlertIntervalHours(cfg.config.runtime_alert_interval_hours ?? 6);
            setColabRuntimeHoursPro(cfg.config.colab_runtime_hours_pro || COLAB_RUNTIME_HOURS_STANDARD);
            setColabRuntimeHoursProPlus(cfg.config.colab_runtime_hours_pro_plus || COLAB_RUNTIME_HOURS_PRO_PLUS);
            setColabBlockStopWhenJasnaRunning(Boolean(cfg.config.colab_block_stop_when_jasna_running));
          }),
          api.listSessions(force).then((s) => {
            setSessions(s.sessions || []);
            setSessionsLoaded(true);
          }),
          api.usage(force).then(
            (u) => {
              setUsage(u);
              setUsageError('');
            },
            (err) => {
              setUsageError(err instanceof Error ? err.message : '获取失败');
            }
          ),
          api.listActivityLogs({ limit: 50 }).then((l) => {
            setRecentLogs(l.entries || []);
            if (l.latest_seq > 0) {
              setLatestLogSeq((prev) => Math.max(prev, l.latest_seq));
            }
            syncLastReadLogSeq(l.last_read_seq, l.read_seqs);
          }),
          api.listManagedTasks().then((tp) => setTaskPool(tp)),
          api.listJasnaKeys().then((jk) => setJasnaKeys(jk)),
        ]);
      } finally {
        setRefreshing(false);
      }
    },
    [syncJobsWithNotify, syncLastReadLogSeq]
  );

  const refreshJobsOnly = useCallback(async () => {
    try {
      const j = await api.listJobs();
      syncJobsWithNotify(j.jobs || [], () => void refreshSessionsOnly(true));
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
        setSessionsLoaded(true);
      },
      onJobs: (nextJobs) => {
        syncJobsWithNotify(nextJobs, () => void refreshSessionsOnly(true));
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
        const maxHoursText = formatRuntimeHours(alert.max_runtime_hours || colabRuntimeHoursPro);
        const accPrefix = alert.account_name ? `[${alert.account_name}] ` : '';
        if (alert.alert_kind === 'final_countdown') {
          pushToast({
            type: 'error',
            title: `设备 ${accPrefix}${alert.session_name} 剩余使用时间不足 ${alert.final_lead_minutes || 30} 分钟`,
            detail: `当前剩余 ${remainText}，即将到达 ${maxHoursText}h 强制回收上限，请立即保存数据或迁移任务至新设备。`,
            actionLabel: '查看日志',
            onAction: () => setLogDrawerOpen(true),
          });
          return;
        }
        pushToast({
          type: alert.severity === 'critical' ? 'error' : 'info',
          title: `设备 ${accPrefix}${alert.session_name} 剩余使用时间约 ${remainText}`,
          detail: `距离 ${maxHoursText}h 强制回收上限约剩 ${remainText}，请合理安排长耗时任务。`,
          actionLabel: '查看日志',
          onAction: () => setLogDrawerOpen(true),
        });
      },
      onLogsSnapshot: (snap) => {
        setRecentLogs(snap.entries || []);
        if (snap.latest_seq > 0) {
          setLatestLogSeq((prev) => Math.max(prev, snap.latest_seq));
        }
        syncLastReadLogSeq(snap.last_read_seq, snap.read_seqs);
      },
      onLogEntry: (entry) => {
        setRecentLogs((prev) => {
          if (prev.some((x) => x.id === entry.id)) return prev;
          return [entry, ...prev].slice(0, 100);
        });
        setLatestLogSeq((prev) => (entry.seq > prev ? entry.seq : prev));
        setLatestLogEntry(entry);

        const bgToastActions = new Set([
          'jasna.done',
          'jasna.uploaded',
          'jasna.failed',
          'download.done',
          'download.partial',
          'download.failed',
          'alert.low_balance',
        ]);
        if (entry.action && bgToastActions.has(entry.action)) {
          const scopePrefix = entry.account_name ? `[${entry.account_name}] ` : '';
          pushToast({
            type: entry.level,
            title: `${scopePrefix}${entry.title}`,
            detail: entry.detail,
            actionLabel: '查看日志',
            onAction: () => setLogDrawerOpen(true),
          });
        }
      },
      onLogsCleared: (payload) => {
        setRecentLogs([]);
        if (payload.latest_seq && payload.latest_seq > 0) {
          setLatestLogSeq((prev) => Math.max(prev, payload.latest_seq || 0));
        }
        syncLastReadLogSeq(payload.last_read_seq, payload.read_seqs);
        setLogsClearedTick((n) => n + 1);
      },
      onLogsRead: (payload) => {
        syncLastReadLogSeq(payload.last_read_seq, payload.read_seqs);
        if (payload.latest_seq && payload.latest_seq > 0) {
          syncLatestLogSeq(payload.latest_seq);
        }
      },
      onTaskPool: (snap) => {
        setTaskPool(snap);
      },
      onJasnaKeys: (snap) => {
        setJasnaKeys(snap);
      },
      onStateChange: (connected) => {
        setGlobalStreamConnected(connected);
      },
    });
    return unsub;
  }, [authenticated, syncJobsWithNotify, refreshSessionsOnly, pushToast, syncLastReadLogSeq, syncLatestLogSeq]);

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
    document.title = `${TAB_TITLES[tab]} — Jasna Studio`;
  }, [tab]);

  const openWizard = useCallback((source?: WizardSource) => {
    setWizardAutoOpened(false);
    setWizardInitialSource(source ?? null);
    setWizardOpen(true);
  }, []);

  const openCreateColab = useCallback(
    (accountId?: string) => {
      const hasReadyAccount = accounts.some(isAccountReadyForColab);
      if (!health?.colab_enabled || !health?.colab_found || !hasReadyAccount) {
        openWizard('colab');
        return;
      }
      setCreateInitialAccountId(accountId);
      setCreateOpen(true);
    },
    [accounts, health?.colab_enabled, health?.colab_found, openWizard]
  );

  useEffect(() => {
    if (isRootPath()) {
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

  useEffect(() => {
    if (!authenticated || !sessionsLoaded || health === null || initialLandingHandledRef.current) {
      return;
    }
    initialLandingHandledRef.current = true;
    const hasNodes = sessions.some((s) => !s.is_orphan);
    const hasProvisioning = jobs.some(
      (j) => j.type === 'new' && (j.status === 'pending' || j.status === 'running' || j.status === 'retrying')
    );
    if (!hasNodes && !hasProvisioning) {
      if (wasRootRef.current) {
        setTab('devices');
        pushRoute('devices', undefined, true);
      }
      if (localStorage.getItem('jasna_wizard_auto_dismissed') !== '1') {
        setWizardInitialSource(null);
        setWizardAutoOpened(true);
        setWizardOpen(true);
      }
    }
  }, [authenticated, sessionsLoaded, health, sessions, jobs]);

  const navigate = useCallback((nextTab: NavTab, session?: string) => {
    const nextSess = session !== undefined ? session : targetSession;
    if (session !== undefined) setTargetSession(session);
    if (nextTab === 'files' && session !== undefined && session.trim() !== '') {
      setFilesSubTabReq({ seq: Date.now(), subTab: 'files', session });
    }
    setTab(nextTab);
    pushRoute(nextTab, nextSess);
  }, [targetSession]);

  const openRcloneFiles = useCallback((sess: string) => {
    setFilesSubTabReq({ seq: Date.now(), subTab: 'rclone', session: sess });
    setTargetSession(sess);
    setTab('files');
    pushRoute('files', sess);
  }, []);

  const openCreateJasnaTaskFromFiles = useCallback(
    (req: JasnaPrefillFilesInput) => {
      const cleaned: string[] = [];
      const seen = new Set<string>();
      for (const raw of req.paths) {
        const p = raw.trim();
        if (p && !seen.has(p)) {
          seen.add(p);
          cleaned.push(p);
        }
      }
      if (cleaned.length === 0) return;
      if (cleaned.length > 50) {
        pushToast({ type: 'warning', title: '单批最多支持 50 个视频，已自动选取前 50 个' });
      }
      setQuickCreateTaskReq({ ...req, paths: cleaned.slice(0, 50) });
      if (!quickJasnaCfgMeta) {
        void api
          .getJasnaConfig()
          .then(setQuickJasnaCfgMeta)
          .catch((err) => {
            pushToast({
              type: 'error',
              title: '加载 Jasna 配置失败',
              detail: err instanceof Error ? err.message : String(err),
            });
          });
      }
      if (!taskPool) {
        void api.listManagedTasks().then(setTaskPool).catch(() => {});
      }
    },
    [quickJasnaCfgMeta, taskPool, pushToast]
  );

  const scopedSessions = React.useMemo(() => {
    if (accountScope === 'all') return sessions;
    if (accountScope === 'provider:local') return sessions.filter((s) => s.provider === 'local');
    if (accountScope === 'provider:ssh') return sessions.filter((s) => s.provider === 'ssh');
    if (accountScope === 'provider:colab') {
      return sessions.filter((s) => !s.provider || s.provider === 'colab');
    }
    return sessions.filter(
      (s) => (!s.provider || s.provider === 'colab') && (s.account_id || 'default') === accountScope
    );
  }, [sessions, accountScope]);
  const scopedJobs =
    accountScope === 'all' || accountScope.startsWith('provider:')
      ? jobs
      : jobs.filter((j) => (j.account_id || 'default') === accountScope);
  const scopedUsage: UsageInfo | null = React.useMemo(() => {
    if (!usage) return null;
    if (accountScope === 'all' || accountScope.startsWith('provider:')) return usage;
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
      subscription_tier: matched.subscription_tier,
      subscription_tier_source: matched.subscription_tier_source,
      eligible_gpus: matched.eligible_gpus,
      ineligible_gpus: matched.ineligible_gpus,
      eligible_tpus: matched.eligible_tpus,
      ineligible_tpus: matched.ineligible_tpus,
      accounts: usage.accounts,
    };
  }, [usage, accountScope]);

  const readLogSeqSet = React.useMemo(() => new Set(readLogSeqs), [readLogSeqs]);

  if (!authChecked) {
    return <div className="min-h-screen bg-slate-950 flex items-center justify-center text-sm text-slate-400">正在初始化控制台...</div>;
  }

  if (!authenticated) {
    return (
      <div className="min-h-screen bg-slate-950 flex items-center justify-center p-4">
        <form onSubmit={handleLogin} className="w-full max-w-sm rounded-2xl border border-slate-800 bg-slate-900 p-6 space-y-4 shadow-2xl">
          <div className="flex items-center gap-2.5">
            <Lock className="w-5 h-5 text-amber-400" />
            <h1 className="text-base font-semibold text-slate-100">Jasna Studio 访问验证</h1>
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

  const unreadInRecent = recentLogs.filter((e) => e.seq > lastReadLogSeq && !readLogSeqSet.has(e.seq));
  const hasUnfetchedOlderUnread =
    recentLogs.length >= 50 &&
    recentLogs.every((e) => e.seq > lastReadLogSeq) &&
    unreadInRecent.length > 0;
  const unreadLogCount =
    hasUnfetchedOlderUnread && latestLogSeq > lastReadLogSeq
      ? Math.max(unreadInRecent.length, latestLogSeq - lastReadLogSeq - readLogSeqSet.size)
      : unreadInRecent.length;
  const unreadErrorCount = unreadInRecent.filter((e) => e.level === 'error').length;

  return (
    <>
      <Layout
        activeTab={tab}
        onSelectTab={(t) => navigate(t)}
        onOpenWizard={openWizard}
        sessions={scopedSessions}
        allSessions={sessions}
        accounts={accounts}
        accountScope={accountScope}
        onChangeAccountScope={setAccountScope}
        usage={scopedUsage}
        rawUsage={usage}
        health={health}
        jobs={scopedJobs}
        onJobsChanged={refreshJobsOnly}
        dark={dark}
        onToggleTheme={() => setDark((d) => !d)}
        onRefresh={() => void refreshAll(true)}
        refreshing={refreshing}
        terminalConnected={terminalConnected}
        terminalConnectedCount={terminalConnectedCount}
        terminalSession={terminalSession}
        activeUploadsCount={terminalUploads + filesUploads}
        unreadLogCount={unreadLogCount}
        unreadErrorCount={unreadErrorCount}
        jasnaActiveCount={(taskPool?.summary.running || 0) + (taskPool?.summary.dispatching || 0) + (taskPool?.summary.pending || 0)}
        onOpenLogDrawer={() => setLogDrawerOpen(true)}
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
            taskPool={taskPool}
            colabBlockStopWhenJasnaRunning={colabBlockStopWhenJasnaRunning}
            runtimeAlertIntervalHours={runtimeAlertIntervalHours}
            colabRuntimeLimits={colabRuntimeLimits}
            onNavigate={navigate}
            onOpenCreate={() => openCreateColab()}
            onOpenWizard={openWizard}
            onOpenRcloneFiles={openRcloneFiles}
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
            health={health}
            jobs={scopedJobs}
            taskPool={taskPool}
            colabBlockStopWhenJasnaRunning={colabBlockStopWhenJasnaRunning}
            runtimeAlertIntervalHours={runtimeAlertIntervalHours}
            colabRuntimeLimits={colabRuntimeLimits}
            onRefresh={() => void refreshAll(true)}
            onJobsChanged={refreshJobsOnly}
            onOpenCreate={() => openCreateColab()}
            onOpenWizard={openWizard}
            onOpenRcloneFiles={openRcloneFiles}
            onNavigate={navigate}
          />
        )}
        {tab === 'jasna' && (
          <JasnaStudio
            sessions={scopedSessions}
            allSessions={sessions}
            accounts={accounts}
            accountScope={accountScope}
            onChangeAccountScope={setAccountScope}
            initialSession={targetSession}
            visible={tab === 'jasna'}
            health={health}
            runtimeAlertIntervalHours={runtimeAlertIntervalHours}
            colabRuntimeLimits={colabRuntimeLimits}
            taskPool={taskPool}
            jasnaKeys={jasnaKeys}
            globalStreamConnected={globalStreamConnected}
            onTaskPoolChange={setTaskPool}
            onJasnaKeysChange={setJasnaKeys}
            onSelectSession={(sess) => setTargetSession(sess || undefined)}
            onOpenWizard={openWizard}
            onOpenCreateColab={() => openCreateColab()}
            onNavigate={navigate}
            onOpenRcloneFiles={openRcloneFiles}
            onCreateJasnaTask={openCreateJasnaTaskFromFiles}
            onOpenTerminal={(sess, tabId, title) => {
              setAttachTabReq({ seq: Date.now(), session: sess, tabId, title });
              navigate('terminal', sess);
            }}
          />
        )}
        {tab === 'workbench' && (
          <Workbench
            sessions={scopedSessions}
            allSessions={sessions}
            accounts={accounts}
            accountScope={accountScope}
            onChangeAccountScope={setAccountScope}
            health={health}
            initialSession={targetSession}
            onSelectSession={(sess) => setTargetSession(sess || undefined)}
            onOpenWizard={openWizard}
            onOpenCreateColab={() => openCreateColab()}
            onNavigate={navigate}
          />
        )}
        {filesMounted && (
          <div className={tab === 'files' ? 'block' : 'hidden'}>
            <Files
              sessions={scopedSessions}
              allSessions={sessions}
              accounts={accounts}
              accountScope={accountScope}
              onChangeAccountScope={setAccountScope}
              health={health}
              initialSession={targetSession}
              subTabRequest={filesSubTabReq}
              visible={tab === 'files'}
              onSelectSession={(sess) => setTargetSession(sess || undefined)}
              onOpenWizard={openWizard}
              onNavigate={navigate}
              onUploadCountChange={setFilesUploads}
              onCreateJasnaTask={openCreateJasnaTaskFromFiles}
              managedTasks={taskPool?.tasks}
              onOpenTerminal={(sess, tabId, title) => {
                setAttachTabReq({ seq: Date.now(), session: sess, tabId, title });
                navigate('terminal', sess);
              }}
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
              allSessions={sessions}
              accounts={accounts}
              accountScope={accountScope}
              onChangeAccountScope={setAccountScope}
              health={health}
              sessionsLoaded={sessionsLoaded}
              initialSession={targetSession}
              visible={tab === 'terminal'}
              openSplitSignal={openSplitSignal}
              attachTabRequest={attachTabReq}
              onOpenWizard={openWizard}
              onNavigate={navigate}
              onConnectionChange={handleTerminalConnChange}
              onUploadCountChange={setTerminalUploads}
              onCreateJasnaTask={openCreateJasnaTaskFromFiles}
              managedTasks={taskPool?.tasks}
            />
          </div>
        )}
        {tab === 'packages' && (
          <Packages
            sessions={scopedSessions}
            allSessions={sessions}
            accounts={accounts}
            accountScope={accountScope}
            onChangeAccountScope={setAccountScope}
            health={health}
            initialSession={targetSession}
            onSelectSession={(sess) => setTargetSession(sess || undefined)}
            onOpenWizard={openWizard}
            onOpenCreateColab={() => openCreateColab()}
            onNavigate={navigate}
          />
        )}
        {tab === 'history' && <HistoryPage />}
        {tab === 'logs' && (
          <LogsPage
            accountScope={accountScope}
            lastReadSeq={lastReadLogSeq}
            readSeqs={readLogSeqs}
            unreadCount={unreadLogCount}
            latestLogEntry={latestLogEntry}
            logsClearedTick={logsClearedTick}
            initialSubTab={logsInitialSubTab}
            onMarkSingleRead={markSingleLogRead}
            onMarkAllRead={markAllLogsRead}
            onSyncLatestSeq={syncLatestLogSeq}
            onSyncLastReadSeq={syncLastReadLogSeq}
            onNavigate={navigate}
          />
        )}
        {tab === 'accounts' && (
          <AccountsPage
            accounts={accounts}
            sessions={sessions}
            colabRuntimeLimits={colabRuntimeLimits}
            onRefreshAccounts={refreshAccountsOnly}
            onOpenCreateForAccount={(accId) => openCreateColab(accId)}
            onOpenWizard={openWizard}
            onSelectScopeAndNavigate={(nextScope, nextTab) => {
              setAccountScope(nextScope);
              navigate(nextTab);
            }}
          />
        )}
        {tab === 'settings' && (
          <SettingsPage
            onUpdated={refreshAll}
            onOpenLogs={(subTab = 'events') => {
              setLogsInitialSubTab(subTab);
              navigate('logs');
            }}
          />
        )}
      </Layout>

      <CreateDeviceModal
        open={createOpen}
        usage={usage}
        accounts={accounts}
        defaultAccountId={defaultAccountId}
        initialAccountId={
          createInitialAccountId ||
          (accountScope !== 'all' && !accountScope.startsWith('provider:') ? accountScope : defaultAccountId)
        }
        onClose={() => {
          setCreateOpen(false);
          setCreateInitialAccountId(undefined);
        }}
        onCreated={(createdJob) => {
          prevJobStatusRef.current[createdJob.id] = createdJob.status;
          refreshJobsOnly();
        }}
      />

      <SetupWizardModal
        open={wizardOpen}
        initialSource={wizardInitialSource}
        autoOpened={wizardAutoOpened}
        health={health}
        accounts={accounts}
        defaultAccountId={defaultAccountId}
        sessions={sessions}
        usage={usage}
        onClose={() => {
          setWizardOpen(false);
          setWizardAutoOpened(false);
        }}
        onDismissAutoPopup={(dismissed) => {
          if (dismissed) {
            localStorage.setItem('jasna_wizard_auto_dismissed', '1');
          } else {
            localStorage.removeItem('jasna_wizard_auto_dismissed');
          }
        }}
        onRefreshAll={refreshAll}
        onJobsChanged={refreshJobsOnly}
        onNavigate={navigate}
      />

      <LogCenterDrawer
        open={logDrawerOpen}
        onClose={() => setLogDrawerOpen(false)}
        entries={recentLogs}
        lastReadSeq={lastReadLogSeq}
        readSeqs={readLogSeqs}
        unreadCount={unreadLogCount}
        unreadErrorCount={unreadErrorCount}
        onMarkSingleRead={markSingleLogRead}
        onMarkAllRead={markAllLogsRead}
        onOpenFullCenter={() => navigate('logs')}
        onNavigate={navigate}
      />

      <JasnaCreateTaskModal
        open={quickCreateTaskReq !== null}
        session={quickCreateTaskReq?.session || ''}
        sessionExists={Boolean(
          quickCreateTaskReq && sessions.some((s) => getSessionKey(s) === quickCreateTaskReq.session)
        )}
        selectedNode={
          sessions.find((s) => getSessionKey(s) === quickCreateTaskReq?.session) || null
        }
        allSessions={sessions}
        nodeCandidates={taskPool?.nodes || []}
        cfgMeta={quickJasnaCfgMeta}
        initialFiles={quickCreateTaskReq}
        onClose={() => setQuickCreateTaskReq(null)}
        onPublished={() => {
          void api.listManagedTasks().then(setTaskPool).catch(() => {});
        }}
        onConfigUpdated={(updated) => setQuickJasnaCfgMeta(updated)}
      />
    </>
  );
};

export default function App() {
  return (
    <ToastProvider>
      <ConfirmProvider>
        <AppInner />
      </ConfirmProvider>
    </ToastProvider>
  );
}
