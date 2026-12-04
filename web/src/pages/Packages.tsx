import React, { useEffect, useRef, useState } from 'react';
import { Check, Copy, HardDrive, Loader2, Package, RefreshCw, Search } from 'lucide-react';
import { api, subscribeJobStream } from '../api/client';
import type { AccountSummary, DriveGuide, HealthInfo, Job, LogLine, NavTab, PackageInfo, SessionInfo, WizardSource } from '../types';
import { getSessionKey, isAccountReadyForColab, isColabSession } from '../components/AccountBadge';
import { DriveMountWidget } from '../components/DriveMountWidget';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { NodeSelect } from '../components/NodeSelect';
import { pushRoute } from '../utils/router';
import { useToast } from '../components/Toast';

interface PackagesProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  health?: HealthInfo | null;
  initialSession?: string;
  onSelectSession?: (session: string) => void;
  onOpenWizard: (source?: WizardSource) => void;
  onOpenCreateColab?: () => void;
  onNavigate: (tab: NavTab) => void;
}

const POPULAR_PACKAGES = [
  'transformers',
  'datasets',
  'accelerate',
  'peft',
  'bitsandbytes',
  'vllm',
  'fastapi',
  'uvicorn',
  'gradio',
  'wandb',
];

export const Packages: React.FC<PackagesProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  health,
  initialSession,
  onSelectSession,
  onOpenWizard,
  onOpenCreateColab,
  onNavigate,
}) => {
  const { pushToast } = useToast();
  const activeSessions = sessions.filter(
    (s) => !s.is_orphan && (s.capabilities?.supports_packages ?? isColabSession(s))
  );
  const totalColabNodeCount = (allSessions ?? sessions).filter(
    (s) => !s.is_orphan && (s.capabilities?.supports_packages ?? isColabSession(s))
  ).length;
  const colabEnabled = Boolean(health?.colab_enabled);
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);
  const [session, setSession] = useState(initialSession || '');
  const [pkgInput, setPkgInput] = useState('');
  const [reqTxt, setReqTxt] = useState('');
  const [installingJob, setInstallingJob] = useState<Job | null>(null);
  const [logs, setLogs] = useState<LogLine[]>([]);
  const [installed, setInstalled] = useState<PackageInfo[]>([]);
  const [loadingPkgs, setLoadingPkgs] = useState(false);
  const [pkgSearch, setPkgSearch] = useState('');
  const [driveGuide, setDriveGuide] = useState<DriveGuide | null>(null);
  const [copiedCmd, setCopiedCmd] = useState(false);
  const unsubRef = useRef<(() => void) | null>(null);

  const selectedSession = activeSessions.find((s) => getSessionKey(s) === session) || null;
  const lastAppliedInitialRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    let applied = false;
    if (initialSession && initialSession !== lastAppliedInitialRef.current) {
      if (activeSessions.some((s) => getSessionKey(s) === initialSession)) {
        lastAppliedInitialRef.current = initialSession;
        setSession(initialSession);
        applied = true;
      }
    }
    if (!applied && (!session || !selectedSession) && activeSessions.length > 0) {
      setSession(getSessionKey(activeSessions[0]));
    }
    return () => unsubRef.current?.();
  }, [initialSession, activeSessions, session, selectedSession]);

  const loadEnvInfo = async (target = session) => {
    if (!target) return;
    setLoadingPkgs(true);
    try {
      const [pkgRes, drvRes] = await Promise.all([
        api.listPackages(target).catch(() => ({ packages: [] })),
        api.driveGuide(target).catch(() => null),
      ]);
      setInstalled(pkgRes.packages || []);
      setDriveGuide(drvRes);
    } finally {
      setLoadingPkgs(false);
    }
  };

  useEffect(() => {
    if (session) loadEnvInfo(session);
  }, [session]);

  const handleInstall = async (packagesOverride?: string[]) => {
    if (!session) return;
    const list =
      packagesOverride ||
      pkgInput
        .split(/[\s,]+/)
        .map((s) => s.trim())
        .filter(Boolean);

    if (list.length === 0 && !reqTxt.trim()) {
      pushToast({ type: 'error', title: '请输入包名或粘贴 requirements.txt' });
      return;
    }

    unsubRef.current?.();
    setLogs([]);
    try {
      const { job } = await api.installPackages(session, {
        packages: list,
        requirements_txt: reqTxt.trim() || undefined,
      });
      setInstallingJob(job);
      unsubRef.current = subscribeJobStream(
        job.id,
        (line) => setLogs((prev) => [...prev, line]),
        (done) => {
          setInstallingJob(done);
          if (done.status === 'succeeded') {
            pushToast({ type: 'success', title: 'Python 依赖安装完成' });
            loadEnvInfo(session);
          } else {
            pushToast({ type: 'error', title: '安装失败', detail: done.hint || done.error });
          }
        }
      );
    } catch (err) {
      pushToast({ type: 'error', title: '安装启动失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  const filteredPkgs = installed.filter((p) => p.name.toLowerCase().includes(pkgSearch.toLowerCase()));

  return (
    <div className="space-y-6 max-w-7xl mx-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold">Python 包管理与环境自动化</h2>
          <p className="text-xs text-slate-500">使用 colab install (uv / pip) 安装依赖，并检测 Google Drive / VM 凭据状态</p>
        </div>

        {activeSessions.length > 0 && (
          <NodeSelect
            sessions={sessions}
            allSessions={allSessions ?? sessions}
            value={session}
            capability="packages"
            onChange={(next) => {
              lastAppliedInitialRef.current = next || undefined;
              setSession(next);
              onSelectSession?.(next);
              pushRoute('packages', next || undefined, true);
            }}
          />
        )}
      </div>

      {activeSessions.length === 0 ? (
        <NodeRequiredEmptyState
          featureTitle="Python 包与 Drive"
          featureDesc="使用 colab install 安装 Python 依赖并管理 Google Drive 挂载。"
          variant={totalColabNodeCount > 0 && accountScope !== 'all' ? 'any' : 'colab'}
          totalNodeCount={totalColabNodeCount}
          accountScope={accountScope}
          colabEnabled={colabEnabled}
          hasReadyColabAccount={hasReadyColabAccount}
          onResetScope={() => onChangeAccountScope?.('all')}
          onOpenWizard={onOpenWizard}
          onNavigate={onNavigate}
          onOpenCreateColab={onOpenCreateColab}
        />
      ) : (
      <div className="grid grid-cols-1 lg:grid-cols-12 gap-6">
        {/* Install Form + Stream */}
        <div className="lg:col-span-6 space-y-5">
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4">
            <div className="text-sm font-semibold flex items-center gap-2">
              <Package className="w-4 h-4 text-amber-500" /> 快速安装软件包
            </div>

            <div className="flex flex-wrap gap-1.5">
              {POPULAR_PACKAGES.map((pkg) => (
                <button
                  key={pkg}
                  type="button"
                  onClick={() => setPkgInput((prev) => (prev ? `${prev} ${pkg}` : pkg))}
                  className="text-[11px] font-mono px-2.5 py-1 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 cursor-pointer"
                >
                  + {pkg}
                </button>
              ))}
            </div>

            <div className="flex gap-2">
              <input
                value={pkgInput}
                onChange={(e) => setPkgInput(e.target.value)}
                placeholder="输入包名（空格分隔），例如：transformers accelerate"
                className="flex-1 rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
              />
              <button
                onClick={() => handleInstall()}
                disabled={!session || installingJob?.status === 'running'}
                className="px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold disabled:opacity-50 cursor-pointer"
              >
                安装
              </button>
            </div>

            <div>
              <label className="block text-[11px] text-slate-500 mb-1">或粘贴 requirements.txt 内容 (-r)</label>
              <textarea
                value={reqTxt}
                onChange={(e) => setReqTxt(e.target.value)}
                rows={4}
                placeholder={'numpy>=1.26\ntorchinfo'}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-800 bg-slate-950 text-slate-100 p-3 font-mono text-xs"
              />
            </div>

            {logs.length > 0 && (
              <div className="rounded-xl bg-slate-950 border border-slate-800 p-3 font-mono text-xs max-h-52 overflow-y-auto space-y-0.5">
                {logs.map((l) => (
                  <div key={l.seq} className={l.stream === 'stderr' ? 'text-amber-300' : 'text-slate-200'}>
                    {l.text}
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Drive & VM Auth Card */}
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-3">
            <div className="flex items-center justify-between">
              <div className="text-sm font-semibold flex items-center gap-2">
                <HardDrive className="w-4 h-4 text-sky-400" /> Google Drive 挂载与 VM GCP 授权
              </div>
              {driveGuide && (
                <span
                  className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${
                    driveGuide.mounted ? 'bg-emerald-500/20 text-emerald-400' : 'bg-slate-700 text-slate-300'
                  }`}
                >
                  {driveGuide.mounted ? `已挂载 (${driveGuide.mount_path})` : '未挂载'}
                </span>
              )}
            </div>
            {driveGuide && (
              <div className="space-y-2.5 text-xs">
                <p className="text-slate-500 dark:text-slate-400">{driveGuide.note}</p>
                {!driveGuide.mounted && session && (
                  <DriveMountWidget
                    session={session}
                    mountPath={driveGuide.mount_path || '/content/drive'}
                    mounted={driveGuide.mounted}
                    onMounted={() => {
                      void loadEnvInfo(session);
                    }}
                  />
                )}
                <div className="flex items-center justify-between bg-slate-950 border border-slate-800 rounded-xl px-3 py-2 font-mono text-emerald-300">
                  <span className="truncate">{driveGuide.cli_command}</span>
                  <button
                    type="button"
                    onClick={async () => {
                      await navigator.clipboard.writeText(driveGuide.cli_command);
                      setCopiedCmd(true);
                      setTimeout(() => setCopiedCmd(false), 1500);
                    }}
                    className="ml-2 shrink-0 text-slate-400 hover:text-white cursor-pointer"
                  >
                    {copiedCmd ? <Check className="w-3.5 h-3.5 text-emerald-400" /> : <Copy className="w-3.5 h-3.5" />}
                  </button>
                </div>
                <div className="text-[11px] text-slate-500 font-mono">VM GCP 授权: {driveGuide.vm_auth_command}</div>
              </div>
            )}
          </div>
        </div>

        {/* Installed Packages */}
        <div className="lg:col-span-6 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 flex flex-col space-y-3">
          <div className="flex items-center justify-between gap-2">
            <span className="text-sm font-semibold">已安装包列表 ({installed.length})</span>
            <div className="flex items-center gap-2">
              <div className="relative">
                <Search className="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-2" />
                <input
                  value={pkgSearch}
                  onChange={(e) => setPkgSearch(e.target.value)}
                  placeholder="搜索包名..."
                  className="pl-8 pr-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs"
                />
              </div>
              <button
                onClick={() => loadEnvInfo(session)}
                className="p-1.5 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <RefreshCw className={`w-3.5 h-3.5 ${loadingPkgs ? 'animate-spin' : ''}`} />
              </button>
            </div>
          </div>

          <div className="flex-1 overflow-y-auto max-h-[520px] divide-y divide-slate-200 dark:divide-slate-800 text-xs">
            {loadingPkgs ? (
              <div className="py-12 text-center text-slate-400 flex items-center justify-center gap-2">
                <Loader2 className="w-4 h-4 animate-spin" /> 正在查询 pip list...
              </div>
            ) : filteredPkgs.length === 0 ? (
              <div className="py-12 text-center text-slate-500">暂无数据（请先选择活跃设备）</div>
            ) : (
              filteredPkgs.map((p) => (
                <div key={p.name} className="py-2 flex items-center justify-between px-1">
                  <span className="font-mono font-medium">{p.name}</span>
                  <span className="font-mono text-slate-400">{p.version}</span>
                </div>
              ))
            )}
          </div>
        </div>
      </div>
      )}
    </div>
  );
};
