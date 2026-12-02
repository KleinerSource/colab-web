import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Activity,
  KeyRound,
  PanelRightClose,
  PanelRightOpen,
  Plus,
  RefreshCw,
  TerminalSquare,
  Unplug,
  Wifi,
  WifiOff,
  X,
} from 'lucide-react';
import { api, subscribeJasnaStream } from '../api/client';
import type { AccountSummary, HealthInfo, JasnaOverview, NavTab, SessionInfo, SSHTunnelStatus, WizardSource } from '../types';
import { AccountBadge, formatSessionOptionLabel, getSessionKey, isAccountReadyForColab, ProviderBadge } from '../components/AccountBadge';
import { FileManagerPanel } from '../components/FileManagerPanel';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { SSHConfigModal } from '../components/SSHConfigModal';
import { TerminalPane, type TerminalPaneHandle, type TerminalStatus } from '../components/TerminalPane';
import { pushRoute } from '../utils/router';
import { useToast } from '../components/Toast';

export interface TerminalAttachRequest {
  seq: number;
  session: string;
  tabId: string;
  title: string;
}

interface TerminalPageProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  health?: HealthInfo | null;
  sessionsLoaded?: boolean;
  initialSession?: string;
  visible?: boolean;
  openSplitSignal?: number;
  attachTabRequest?: TerminalAttachRequest | null;
  onOpenWizard: (source?: WizardSource) => void;
  onNavigate: (tab: NavTab) => void;
  onConnectionChange?: (connected: boolean, session: string, connectedCount: number) => void;
  onUploadCountChange?: (activeCount: number) => void;
}

interface TerminalTab {
  id: string;
  title: string;
  session: string;
  status: TerminalStatus;
  connectSeq: number;
}

const QUICK_CMDS = [
  { label: 'nvidia-smi', cmd: 'nvidia-smi\n' },
  { label: 'df -h', cmd: 'df -h\n' },
  { label: 'free -h', cmd: 'free -h\n' },
  { label: 'ls -la', cmd: 'ls -la\n' },
  { label: 'python3 --version', cmd: 'python3 --version\n' },
];

const SPLIT_STORAGE_KEY = 'colab_terminal_split_files';
const WIDTH_STORAGE_KEY = 'colab_terminal_files_width';
const TABS_STORAGE_KEY = 'colab_terminal_tabs_v1';

interface PersistedTab {
  id: string;
  title: string;
  session: string;
}

function loadSavedTerminalState(initialSession?: string): {
  tabs: TerminalTab[];
  activeTabId: string;
  maxSeq: number;
} {
  try {
    const raw = localStorage.getItem(TABS_STORAGE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as { tabs?: PersistedTab[]; activeTabId?: string };
      if (Array.isArray(parsed.tabs) && parsed.tabs.length > 0) {
        let maxSeq = 1;
        const restored: TerminalTab[] = parsed.tabs
          .filter((t) => t && typeof t.id === 'string' && typeof t.title === 'string')
          .map((t) => {
            const m = /^term-(\d+)$/.exec(t.id);
            if (m) maxSeq = Math.max(maxSeq, Number(m[1]));
            return {
              id: t.id,
              title: t.title,
              session: typeof t.session === 'string' ? t.session : '',
              status: 'disconnected' as TerminalStatus,
              connectSeq: 0,
            };
          });
        if (restored.length > 0) {
          const activeId =
            parsed.activeTabId && restored.some((t) => t.id === parsed.activeTabId)
              ? parsed.activeTabId
              : restored[0].id;
          return { tabs: restored, activeTabId: activeId, maxSeq };
        }
      }
    }
  } catch {
    // ignore malformed saved tabs
  }
  return {
    tabs: [
      {
        id: 'term-1',
        title: '终端 1',
        session: initialSession || '',
        status: 'disconnected',
        connectSeq: 0,
      },
    ],
    activeTabId: 'term-1',
    maxSeq: 1,
  };
}

function clampFilesWidth(w: number): number {
  if (!Number.isFinite(w)) return 440;
  return Math.max(300, Math.min(760, Math.round(w)));
}

export const TerminalPage: React.FC<TerminalPageProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  health,
  sessionsLoaded = false,
  initialSession,
  visible = true,
  openSplitSignal = 0,
  attachTabRequest,
  onOpenWizard,
  onNavigate,
  onConnectionChange,
  onUploadCountChange,
}) => {
  const { pushToast } = useToast();
  const activeSessions = useMemo(() => sessions.filter((s) => !s.is_orphan), [sessions]);
  const allActiveSessions = useMemo(
    () => (allSessions ?? sessions).filter((s) => !s.is_orphan),
    [allSessions, sessions]
  );
  const colabEnabled = Boolean(health?.colab_enabled);
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);

  const initialSavedRef = useRef<ReturnType<typeof loadSavedTerminalState> | null>(null);
  if (!initialSavedRef.current) {
    initialSavedRef.current = loadSavedTerminalState(initialSession);
  }

  const [tabs, setTabs] = useState<TerminalTab[]>(() => initialSavedRef.current!.tabs);
  const [activeTabId, setActiveTabId] = useState<string>(() => initialSavedRef.current!.activeTabId);
  const [renamingTabId, setRenamingTabId] = useState<string | null>(null);
  const [renameDraft, setRenameDraft] = useState('');
  const [sshModalSession, setSshModalSession] = useState<string | null>(null);
  const [resizeNonce, setResizeNonce] = useState(0);
  const [poolStatus, setPoolStatus] = useState<SSHTunnelStatus | null>(null);
  const [showMonitorBar, setShowMonitorBar] = useState(false);
  const [monitorOverview, setMonitorOverview] = useState<JasnaOverview | null>(null);
  const [loadingMonitor, setLoadingMonitor] = useState(false);

  const [showFilesPane, setShowFilesPane] = useState<boolean>(() => {
    const saved = localStorage.getItem(SPLIT_STORAGE_KEY);
    if (saved === '1') return true;
    if (saved === '0') return false;
    return typeof window !== 'undefined' ? window.innerWidth >= 1024 : true;
  });
  const [filesWidth, setFilesWidth] = useState<number>(() => {
    const raw = Number(localStorage.getItem(WIDTH_STORAGE_KEY));
    return clampFilesWidth(raw || 440);
  });

  const tabSeqRef = useRef(initialSavedRef.current!.maxSeq);
  const paneRefs = useRef<Record<string, TerminalPaneHandle | null>>({});
  const lastAppliedInitialRef = useRef<string | undefined>(undefined);
  const lastAttachSeqRef = useRef(0);
  const connCbRef = useRef(onConnectionChange);
  connCbRef.current = onConnectionChange;

  useEffect(() => {
    if (!attachTabRequest || attachTabRequest.seq === lastAttachSeqRef.current) {
      return;
    }
    lastAttachSeqRef.current = attachTabRequest.seq;
    lastAppliedInitialRef.current = attachTabRequest.session;
    setTabs((prev) => {
      const idx = prev.findIndex((t) => t.id === attachTabRequest.tabId);
      if (idx >= 0) {
        return prev.map((t, i) =>
          i === idx ? { ...t, session: attachTabRequest.session, title: attachTabRequest.title, connectSeq: t.connectSeq + 1 } : t
        );
      }
      return [
        ...prev,
        {
          id: attachTabRequest.tabId,
          title: attachTabRequest.title,
          session: attachTabRequest.session,
          status: 'disconnected',
          connectSeq: 0,
        },
      ];
    });
    setActiveTabId(attachTabRequest.tabId);
  }, [attachTabRequest]);

  const activeTab = tabs.find((t) => t.id === activeTabId) || tabs[0];
  const session = activeTab.session;
  const activeSessionObj = activeSessions.find((s) => getSessionKey(s) === session) || null;
  const sessionExists = Boolean(activeSessionObj);
  const connected = activeTab.status === 'connected';
  const connecting = activeTab.status === 'connecting';

  useEffect(() => {
    if (openSplitSignal > 0) {
      setShowFilesPane(true);
      localStorage.setItem(SPLIT_STORAGE_KEY, '1');
      setResizeNonce((n) => n + 1);
    }
  }, [openSplitSignal]);

  useEffect(() => {
    if (visible && initialSession && initialSession !== lastAppliedInitialRef.current) {
      if (activeSessions.some((s) => getSessionKey(s) === initialSession)) {
        lastAppliedInitialRef.current = initialSession;
        const matched = tabs.find((t) => t.session === initialSession);
        if (matched) {
          setActiveTabId(matched.id);
        } else if (tabs.length === 1 && !tabs[0].session) {
          setTabs((prev) =>
            prev.map((t, idx) => (idx === 0 ? { ...t, session: initialSession } : t))
          );
        } else {
          tabSeqRef.current += 1;
          const nextId = `term-${tabSeqRef.current}`;
          setTabs((prev) => [
            ...prev,
            {
              id: nextId,
              title: `终端 ${tabSeqRef.current}`,
              session: initialSession,
              status: 'disconnected',
              connectSeq: 0,
            },
          ]);
          setActiveTabId(nextId);
        }
        return;
      }
    }
    if (!activeTab.session && activeSessions.length > 0) {
      const fallback = getSessionKey(activeSessions[0]);
      setTabs((prev) =>
        prev.map((t) => (t.id === activeTab.id && !t.session ? { ...t, session: fallback } : t))
      );
    }
  }, [visible, initialSession, activeSessions, tabs, activeTab.id, activeTab.session]);

  useEffect(() => {
    if (!sessionsLoaded) return;
    const validKeySet = new Set(allActiveSessions.map((s) => getSessionKey(s)));
    const hasDeletedTab = tabs.some((t) => Boolean(t.session) && !validKeySet.has(t.session));
    if (!hasDeletedTab) return;

    const remaining = tabs.filter((t) => !t.session || validKeySet.has(t.session));
    if (remaining.length > 0) {
      setTabs(remaining);
      if (!remaining.some((t) => t.id === activeTabId)) {
        const next = remaining[0];
        setActiveTabId(next.id);
        if (visible) {
          pushRoute('terminal', next.session || undefined, true);
        }
      }
      return;
    }

    const fallback = activeSessions[0] ? getSessionKey(activeSessions[0]) : '';
    tabSeqRef.current = 1;
    setTabs([
      {
        id: 'term-1',
        title: '终端 1',
        session: fallback,
        status: 'disconnected',
        connectSeq: 0,
      },
    ]);
    setActiveTabId('term-1');
    if (visible) {
      pushRoute('terminal', fallback || undefined, true);
    }
  }, [sessionsLoaded, allActiveSessions, activeSessions, tabs, activeTabId, visible]);

  useEffect(() => {
    const connectedCount = tabs.filter((t) => t.status === 'connected').length;
    connCbRef.current?.(connectedCount > 0, activeTab.session, connectedCount);
  }, [tabs, activeTab.session]);

  useEffect(() => {
    try {
      const payload = {
        tabs: tabs.map(({ id, title, session: s }) => ({ id, title, session: s })),
        activeTabId,
      };
      localStorage.setItem(TABS_STORAGE_KEY, JSON.stringify(payload));
    } catch {
      // ignore storage quota errors
    }
  }, [tabs, activeTabId]);

  useEffect(() => {
    if (visible) {
      setResizeNonce((n) => n + 1);
    }
  }, [visible, showFilesPane, filesWidth, showMonitorBar]);

  useEffect(() => {
    if (!visible || !session || !sessionExists) {
      setPoolStatus(null);
      return;
    }
    let cancelled = false;
    const loadPool = async () => {
      try {
        const st = await api.sshPoolStatus(session);
        if (!cancelled) setPoolStatus(st);
      } catch {
        // ignore
      }
    };
    loadPool();
    const timer = window.setInterval(loadPool, 5000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [visible, session, sessionExists]);

  const refreshMonitor = useCallback(
    async (silent = false) => {
      if (!session || !sessionExists) return;
      if (!silent) setLoadingMonitor(true);
      try {
        const ov = await api.jasnaOverview(session);
        setMonitorOverview(ov);
      } catch {
        // ignore monitor poll failure
      } finally {
        if (!silent) setLoadingMonitor(false);
      }
    },
    [session, sessionExists]
  );

  useEffect(() => {
    if (!visible || !showMonitorBar || !session || !sessionExists) return;
    void refreshMonitor(false);
    const unsub = subscribeJasnaStream(session, {
      onOverview: (ov) => {
        setMonitorOverview(ov);
        setLoadingMonitor(false);
        setPoolStatus((prev) =>
          prev
            ? { ...prev, active: ov.ssh_tunnel_active, active_channels: ov.ssh_channels }
            : { session, active: ov.ssh_tunnel_active, active_channels: ov.ssh_channels, idle_timeout_sec: 90 }
        );
      },
    });
    return unsub;
  }, [visible, showMonitorBar, session, sessionExists, refreshMonitor]);

  const handleReleaseSharedSSH = async () => {
    if (!session) return;
    try {
      const res = await api.disconnectSSHPool(session);
      const st = await api.sshPoolStatus(session).catch(() => null);
      if (st) setPoolStatus(st);
      pushToast({
        type: 'success',
        title: res.disconnected ? `已释放 ${session} 共享 SSH 管道` : `${session} 当前无活跃 SSH 管道`,
        detail: '远端 tmux 中运行的任务不会停止，现在可直接从本机 VS Code 连接或稍后重连',
      });
    } catch (err) {
      pushToast({ type: 'error', title: '释放失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  const attachOrSwitchRemoteTab = (tabId: string, title: string) => {
    setTabs((prev) => {
      const exists = prev.some((t) => t.id === tabId);
      if (exists) return prev;
      return [
        ...prev,
        {
          id: tabId,
          title,
          session,
          status: 'disconnected',
          connectSeq: 0,
        },
      ];
    });
    setActiveTabId(tabId);
  };

  const updateTabStatus = useCallback((tabId: string, status: TerminalStatus) => {
    setTabs((prev) => prev.map((t) => (t.id === tabId ? { ...t, status } : t)));
  }, []);

  const createNewTab = (targetSession?: string) => {
    const chosenSession =
      targetSession ?? ((sessionExists ? activeTab.session : '') || (activeSessions[0] ? getSessionKey(activeSessions[0]) : ''));
    tabSeqRef.current += 1;
    const nextId = `term-${tabSeqRef.current}`;
    setTabs((prev) => [
      ...prev,
      {
        id: nextId,
        title: `终端 ${tabSeqRef.current}`,
        session: chosenSession,
        status: 'disconnected',
        connectSeq: 0,
      },
    ]);
    setActiveTabId(nextId);
  };

  const closeTab = (tabId: string) => {
    const target = tabs.find((t) => t.id === tabId);
    if (!target) return;
    const targetSessExists = Boolean(target.session && activeSessions.some((s) => getSessionKey(s) === target.session));
    if (
      targetSessExists &&
      (target.status === 'connected' || target.status === 'connecting') &&
      !confirm(`关闭子标签 "${target.title}" 仅断开界面显示，远端 tmux 会话中正在运行的任务不会被终止。确定关闭吗？`)
    ) {
      return;
    }

    if (tabs.length <= 1) {
      if (!target.session) return;
      tabSeqRef.current = 1;
      setTabs([
        {
          id: 'term-1',
          title: '终端 1',
          session: '',
          status: 'disconnected',
          connectSeq: 0,
        },
      ]);
      setActiveTabId('term-1');
      pushRoute('terminal', undefined, true);
      return;
    }

    const idx = tabs.findIndex((t) => t.id === tabId);
    const remaining = tabs.filter((t) => t.id !== tabId);
    setTabs(remaining);
    if (activeTabId === tabId) {
      const next = remaining[Math.max(0, idx - 1)] || remaining[0];
      setActiveTabId(next.id);
      pushRoute('terminal', next.session || undefined, true);
    }
  };

  const commitRename = (tabId: string) => {
    const trimmed = renameDraft.trim();
    if (trimmed) {
      setTabs((prev) => prev.map((t) => (t.id === tabId ? { ...t, title: trimmed } : t)));
    }
    setRenamingTabId(null);
    setRenameDraft('');
  };

  const sendToTerminal = useCallback(
    (data: string) => {
      const ok = paneRefs.current[activeTab.id]?.sendInput(data);
      if (!ok) {
        pushToast({ type: 'error', title: '当前子终端未连接，请等待连接后再发送' });
      }
    },
    [activeTab.id, pushToast]
  );

  const toggleFilesPane = () => {
    setShowFilesPane((prev) => {
      const next = !prev;
      localStorage.setItem(SPLIT_STORAGE_KEY, next ? '1' : '0');
      return next;
    });
  };

  const startResizeDrag = (downEv: React.MouseEvent<HTMLDivElement>) => {
    downEv.preventDefault();
    const startX = downEv.clientX;
    const startW = filesWidth;
    let latestW = startW;

    const onMove = (moveEv: MouseEvent) => {
      latestW = clampFilesWidth(startW + (startX - moveEv.clientX));
      setFilesWidth(latestW);
    };
    const onUp = () => {
      localStorage.setItem(WIDTH_STORAGE_KEY, String(latestW));
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      setResizeNonce((n) => n + 1);
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  if (activeSessions.length === 0) {
    return (
      <div className="max-w-7xl mx-auto space-y-5">
        <div className="flex items-center justify-between">
          <div>
            <h2 className="text-lg font-bold flex items-center gap-2">
              <TerminalSquare className="w-5 h-5 text-emerald-400" /> 实时交互终端
            </h2>
            <p className="text-xs text-slate-500">支持本机 PTY 与 SSH 多标签断线保活、快捷指令及同屏文件分屏</p>
          </div>
        </div>
        <NodeRequiredEmptyState
          featureTitle="实时交互终端"
          featureDesc="接入至少一台算力节点后，即可在浏览器中直接连接节点 Shell、查看 tmux 后台任务并同屏管理文件。"
          totalNodeCount={allActiveSessions.length}
          accountScope={accountScope}
          colabEnabled={colabEnabled}
          hasReadyColabAccount={hasReadyColabAccount}
          onResetScope={() => onChangeAccountScope?.('all')}
          onOpenWizard={onOpenWizard}
          onNavigate={onNavigate}
        />
      </div>
    );
  }

  return (
    <div className="w-full space-y-3 h-[calc(100dvh-9.5rem)] lg:h-[calc(100vh-7.25rem)] flex flex-col min-h-0">
      <div className="flex flex-wrap items-center justify-between gap-3 shrink-0">
        <div className="flex items-center gap-3">
          <h2 className="text-lg font-bold flex items-center gap-2">
            <TerminalSquare className="w-5 h-5 text-emerald-400" /> 实时交互终端
          </h2>
          <span
            className={`inline-flex items-center gap-1 text-xs px-2.5 py-0.5 rounded-full font-medium ${
              connected
                ? 'bg-emerald-500/15 text-emerald-400'
                : connecting
                ? 'bg-amber-500/15 text-amber-400'
                : 'bg-slate-700 text-slate-300'
            }`}
          >
            {connected ? <Wifi className="w-3 h-3" /> : <WifiOff className="w-3 h-3" />}
            {connected ? '已连接 (断线保活)' : connecting ? '连接中...' : '未连接'}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <select
            value={session}
            onChange={(e) => {
              const next = e.target.value;
              lastAppliedInitialRef.current = next;
              setTabs((prev) => prev.map((t) => (t.id === activeTab.id ? { ...t, session: next } : t)));
              pushRoute('terminal', next || undefined, true);
            }}
            className="rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-1.5 text-xs"
          >
            {activeSessions.length === 0 ? (
              <option value="">无可用活跃设备</option>
            ) : (
              <>
                {session && !sessionExists && (
                  <option value={session} disabled>
                    {session} (已离线 / 被回收)
                  </option>
                )}
                {activeSessions.map((s) => {
                  const key = getSessionKey(s);
                  return (
                    <option key={key} value={key}>
                      {formatSessionOptionLabel(s, activeSessions)}
                    </option>
                  );
                })}
              </>
            )}
          </select>

          {activeSessionObj && <ProviderBadge provider={activeSessionObj.provider} compact />}
          {activeSessionObj?.account_name && (!activeSessionObj.provider || activeSessionObj.provider === 'colab') && (
            <AccountBadge
              name={activeSessionObj.account_name}
              color={activeSessionObj.account_color}
              email={activeSessionObj.account_email}
              compact
            />
          )}

          <button
            onClick={() => setShowMonitorBar((v) => !v)}
            disabled={!session || !sessionExists}
            title="实时监控该设备全部运行中的 Jasna 与 tmux 并行任务"
            className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs font-medium border cursor-pointer disabled:opacity-40 ${
              showMonitorBar
                ? 'bg-emerald-500/15 border-emerald-500/40 text-emerald-400'
                : 'border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800'
            }`}
          >
            <Activity className="w-3.5 h-3.5" />
            多任务总览{monitorOverview?.tmux_sessions?.length ? ` (${monitorOverview.tmux_sessions.length})` : ''}
          </button>

          {poolStatus?.active && activeSessionObj?.provider !== 'local' && (
            <button
              onClick={handleReleaseSharedSSH}
              title={`共享 SSH 单管道已复用 ${poolStatus.active_channels} 个通道；点击释放给 VS Code 使用（远端 tmux 任务不停止）`}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs border border-amber-500/40 bg-amber-500/10 text-amber-300 hover:bg-amber-500/20 cursor-pointer"
            >
              <Unplug className="w-3.5 h-3.5" />
              单管道复用 ({poolStatus.active_channels}) 释放
            </button>
          )}

          <button
            onClick={toggleFilesPane}
            title="同屏显示/隐藏远程文件管理器"
            className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs font-medium border cursor-pointer ${
              showFilesPane
                ? 'bg-amber-500/15 border-amber-500/40 text-amber-400'
                : 'border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800'
            }`}
          >
            {showFilesPane ? <PanelRightClose className="w-3.5 h-3.5" /> : <PanelRightOpen className="w-3.5 h-3.5" />}
            文件分屏
          </button>

          <button
            onClick={() =>
              setTabs((prev) =>
                prev.map((t) => (t.id === activeTab.id ? { ...t, connectSeq: t.connectSeq + 1 } : t))
              )
            }
            disabled={!session || !sessionExists}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
          >
            <RefreshCw className="w-3.5 h-3.5" /> 重新连接
          </button>

          {activeSessionObj?.provider !== 'local' && (
            <button
              onClick={() => session && setSshModalSession(session)}
              disabled={!session || !sessionExists}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs bg-slate-800 text-slate-200 hover:bg-slate-700 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
            >
              <KeyRound className="w-3.5 h-3.5 text-amber-400" /> 本地 SSH / VS Code
            </button>
          )}
        </div>
      </div>

      {/* Quick command bar */}
      <div className="flex flex-wrap items-center gap-1.5 shrink-0">
        <span className="text-xs text-slate-500 mr-1">快捷指令:</span>
        {QUICK_CMDS.map((q) => (
          <button
            key={q.label}
            onClick={() => sendToTerminal(q.cmd)}
            className="text-[11px] font-mono px-2.5 py-1 rounded-lg bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
          >
            {q.label}
          </button>
        ))}
      </div>

      {/* Live Multi-Task Monitor Strip */}
      {showMonitorBar && sessionExists && (
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/75 p-3 space-y-2 shrink-0">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex flex-wrap items-center gap-3">
              <span className="font-semibold text-emerald-400">
                并行任务实时总览 ({session})
              </span>
              {monitorOverview?.gpu && (
                <span className="font-mono text-[11px] text-slate-400">
                  GPU {Math.round(monitorOverview.gpu.util_percent)}% | 显存{' '}
                  {(monitorOverview.gpu.mem_used_mb / 1024).toFixed(1)}/
                  {Math.round(monitorOverview.gpu.mem_total_mb / 1024)} GB
                </span>
              )}
              {monitorOverview?.active_task && (
                <span className="text-[11px] px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-400 font-medium">
                  {monitorOverview.active_task.model_label} {Math.round(monitorOverview.active_task.progress || 0)}%
                </span>
              )}
            </div>
            <button
              onClick={() => refreshMonitor(false)}
              disabled={loadingMonitor}
              className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-slate-300 dark:border-slate-700 text-[11px] cursor-pointer"
            >
              <RefreshCw className={`w-3 h-3 ${loadingMonitor ? 'animate-spin' : ''}`} /> 刷新状态
            </button>
          </div>

          {!monitorOverview?.tmux_sessions?.length ? (
            <div className="text-[11px] text-slate-500">当前设备暂无运行中的持久化 tmux 任务</div>
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-2 max-h-36 overflow-y-auto">
              {monitorOverview.tmux_sessions.map((ts) => (
                <div
                  key={ts.name}
                  className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/70 p-2 text-[11px] flex flex-col justify-between gap-1"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-mono font-semibold truncate text-slate-200">
                      {ts.tab_id}
                    </span>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <span className="px-1.5 py-0.5 rounded bg-slate-800 text-amber-300 font-mono text-[10px]">
                        {ts.command || 'bash'}
                      </span>
                      <button
                        onClick={() => attachOrSwitchRemoteTab(ts.tab_id, ts.is_jasna ? `Jasna-${ts.tab_id.slice(-4)}` : ts.tab_id)}
                        className="px-2 py-0.5 rounded bg-emerald-500/20 text-emerald-400 hover:bg-emerald-500/30 cursor-pointer font-medium"
                      >
                        切换查看
                      </button>
                    </div>
                  </div>
                  {ts.last_lines && (
                    <pre className="text-[10px] font-mono text-slate-400 truncate whitespace-pre-wrap line-clamp-2">
                      {ts.last_lines}
                    </pre>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Main Split Area: Multi-tab Terminal + Resizable File Manager */}
      <div className="flex-1 min-h-0 flex flex-col lg:flex-row gap-3 lg:gap-0 overflow-hidden">
        <div className="flex-1 min-w-0 min-h-[300px] lg:min-h-0 flex flex-col gap-2">
          {/* Sub-tab bar */}
          <div className="flex items-center gap-1.5 overflow-x-auto pb-0.5 shrink-0">
            {tabs.map((tab) => {
              const isActive = tab.id === activeTab.id;
              const isRenaming = renamingTabId === tab.id;
              return (
                <div
                  key={tab.id}
                  onClick={() => {
                    if (!isRenaming) {
                      setActiveTabId(tab.id);
                      if (tab.session) {
                        pushRoute('terminal', tab.session, true);
                      }
                    }
                  }}
                  title="单击切换子终端，双击名称重命名"
                  className={`group flex items-center gap-1.5 px-2.5 py-1.5 rounded-xl border text-xs shrink-0 transition-colors cursor-pointer ${
                    isActive
                      ? 'border-amber-500/50 bg-amber-500/15 text-amber-300 font-medium'
                      : 'border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 text-slate-500 dark:text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800'
                  }`}
                >
                  <span
                    className={`w-2 h-2 rounded-full shrink-0 ${
                      tab.status === 'connected'
                        ? 'bg-emerald-400'
                        : tab.status === 'connecting'
                        ? 'bg-amber-400'
                        : 'bg-slate-500'
                    }`}
                  />
                  {isRenaming ? (
                    <input
                      autoFocus
                      value={renameDraft}
                      onChange={(e) => setRenameDraft(e.target.value)}
                      onClick={(e) => e.stopPropagation()}
                      onBlur={() => commitRename(tab.id)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') commitRename(tab.id);
                        if (e.key === 'Escape') {
                          setRenamingTabId(null);
                          setRenameDraft('');
                        }
                      }}
                      className="w-24 bg-slate-950 border border-amber-500 rounded px-1.5 py-0 text-xs text-slate-100 outline-none"
                    />
                  ) : (
                    <span
                      onDoubleClick={(e) => {
                        e.stopPropagation();
                        setRenamingTabId(tab.id);
                        setRenameDraft(tab.title);
                      }}
                      className="truncate max-w-[120px]"
                    >
                      {tab.title}
                    </span>
                  )}
                  {tab.session && (
                    <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-800/80 text-slate-300">
                      {tab.session}
                    </span>
                  )}
                  {(tabs.length > 1 || Boolean(tab.session)) && (
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        closeTab(tab.id);
                      }}
                      title="关闭该子终端"
                      className="p-0.5 rounded hover:bg-rose-500/20 text-slate-400 hover:text-rose-400 cursor-pointer"
                    >
                      <X className="w-3 h-3" />
                    </button>
                  )}
                </div>
              );
            })}

            <button
              onClick={() => createNewTab()}
              title="新建并行子终端"
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-xl border border-dashed border-slate-300 dark:border-slate-700 text-xs text-slate-500 dark:text-slate-300 hover:border-amber-500 hover:text-amber-400 shrink-0 cursor-pointer"
            >
              <Plus className="w-3.5 h-3.5" /> 新建终端
            </button>
          </div>

          {/* All terminal sub-tabs mounted concurrently so switching preserves running processes */}
          {tabs.map((tab) => {
            const tabSessExists = Boolean(tab.session && activeSessions.some((s) => getSessionKey(s) === tab.session));
            const isTabActive = visible && tab.id === activeTab.id;
            return (
              <div
                key={tab.id}
                className={tab.id === activeTab.id ? 'flex-1 min-h-0 flex flex-col' : 'hidden'}
              >
                <TerminalPane
                  ref={(el) => {
                    paneRefs.current[tab.id] = el;
                  }}
                  tabId={tab.id}
                  session={tab.session}
                  sessionExists={tabSessExists}
                  active={isTabActive}
                  connectSeq={tab.connectSeq}
                  resizeNonce={resizeNonce}
                  onStatusChange={(st) => updateTabStatus(tab.id, st)}
                  onClose={() => closeTab(tab.id)}
                />
              </div>
            );
          })}
        </div>

        {showFilesPane && (
          <>
            <div
              onMouseDown={startResizeDrag}
              title="左右拖拽调整文件分屏宽度"
              className="hidden lg:flex w-2.5 shrink-0 cursor-col-resize items-center justify-center group"
            >
              <div className="w-1 h-12 rounded-full bg-slate-700 group-hover:bg-amber-400 transition-colors" />
            </div>

            <div
              style={{ '--files-pane-w': `${filesWidth}px` } as React.CSSProperties}
              className="shrink-0 h-[360px] lg:h-full w-full lg:w-[var(--files-pane-w)] flex flex-col min-h-0"
            >
              <FileManagerPanel
                session={session}
                sessionExists={sessionExists}
                defaultPath={activeSessionObj?.work_dir}
                compact
                onSendToTerminal={sendToTerminal}
                onUploadCountChange={onUploadCountChange}
              />
            </div>
          </>
        )}
      </div>

      <SSHConfigModal session={sshModalSession} onClose={() => setSshModalSession(null)} />
    </div>
  );
};
