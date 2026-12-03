import React, { useEffect, useRef, useState } from 'react';
import { Download, FolderOpen, TerminalSquare } from 'lucide-react';
import type { AccountSummary, HealthInfo, NavTab, SessionInfo, WizardSource } from '../types';
import { AccountBadge, formatSessionOptionLabel, getSessionKey, isAccountReadyForColab, ProviderBadge } from '../components/AccountBadge';
import { FileManagerPanel } from '../components/FileManagerPanel';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { VideoDownloadPanel } from '../components/VideoDownloadPanel';
import { pushRoute } from '../utils/router';

interface FilesProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  health?: HealthInfo | null;
  initialSession?: string;
  visible?: boolean;
  onSelectSession?: (session: string) => void;
  onOpenWizard: (source?: WizardSource) => void;
  onNavigate: (tab: NavTab) => void;
  onOpenTerminalSplit?: (session: string) => void;
  onUploadCountChange?: (activeCount: number) => void;
}

export const Files: React.FC<FilesProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  health,
  initialSession,
  visible = true,
  onSelectSession,
  onOpenWizard,
  onNavigate,
  onOpenTerminalSplit,
  onUploadCountChange,
}) => {
  const activeSessions = sessions.filter((s) => !s.is_orphan);
  const totalActiveNodeCount = (allSessions ?? sessions).filter((s) => !s.is_orphan).length;
  const colabEnabled = Boolean(health?.colab_enabled);
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);
  const [session, setSession] = useState(initialSession || '');
  const [subTab, setSubTab] = useState<'files' | 'downloads'>('files');
  const [activeDownloads, setActiveDownloads] = useState(0);
  const selectedSession = activeSessions.find((s) => getSessionKey(s) === session) || null;
  const sessionExists = Boolean(selectedSession);
  const lastAppliedInitialRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    if (visible && initialSession && initialSession !== lastAppliedInitialRef.current) {
      if (activeSessions.some((s) => getSessionKey(s) === initialSession)) {
        lastAppliedInitialRef.current = initialSession;
        setSession(initialSession);
        return;
      }
    }
    if ((!session || !sessionExists) && activeSessions.length > 0) {
      setSession(getSessionKey(activeSessions[0]));
    }
  }, [visible, initialSession, activeSessions, session, sessionExists]);

  return (
    <div className="space-y-5 max-w-7xl mx-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold">远程文件管理器与在线编辑器</h2>
          <p className="text-xs text-slate-500">管理算力节点文件与批量视频下载（支持进度上传、拖拽上传、在线编辑）</p>
        </div>

        {sessionExists && (
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-900 border border-slate-200 dark:border-slate-800 p-1 text-xs">
              <button
                type="button"
                onClick={() => setSubTab('files')}
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                  subTab === 'files'
                    ? 'bg-amber-500 text-slate-950'
                    : 'text-slate-500 hover:text-slate-300'
                }`}
              >
                <FolderOpen className="w-3.5 h-3.5" /> 文件管理
              </button>
              <button
                type="button"
                onClick={() => setSubTab('downloads')}
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                  subTab === 'downloads'
                    ? 'bg-sky-500 text-slate-950'
                    : 'text-slate-500 hover:text-slate-300'
                }`}
              >
                <Download className="w-3.5 h-3.5" /> 批量下载
                {activeDownloads > 0 && (
                  <span className="px-1.5 py-0.2 rounded-full bg-slate-950/80 text-sky-400 text-[10px] font-bold">
                    {activeDownloads}
                  </span>
                )}
              </button>
            </div>

            <select
              value={session}
              onChange={(e) => {
                const next = e.target.value;
                lastAppliedInitialRef.current = next || undefined;
                setSession(next);
                onSelectSession?.(next);
                pushRoute('files', next || undefined, true);
              }}
              className="rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 text-xs"
            >
              {activeSessions.map((s) => {
                const key = getSessionKey(s);
                return (
                  <option key={key} value={key}>
                    {formatSessionOptionLabel(s, activeSessions)}
                  </option>
                );
              })}
            </select>

            {selectedSession && <ProviderBadge provider={selectedSession.provider} compact />}
            {selectedSession?.account_name && (!selectedSession.provider || selectedSession.provider === 'colab') && (
              <AccountBadge
                name={selectedSession.account_name}
                color={selectedSession.account_color}
                email={selectedSession.account_email}
                compact
              />
            )}

            {onOpenTerminalSplit && (
              <button
                onClick={() => session && onOpenTerminalSplit(session)}
                disabled={!session || !sessionExists}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-semibold bg-emerald-500/15 text-emerald-400 border border-emerald-500/30 hover:bg-emerald-500/25 disabled:opacity-40 cursor-pointer"
              >
                <TerminalSquare className="w-3.5 h-3.5" /> 同屏终端 + 文件
              </button>
            )}
          </div>
        )}
      </div>

      {!sessionExists ? (
        <NodeRequiredEmptyState
          featureTitle="文件管理与批量下载"
          featureDesc="接入至少一台算力节点后，即可浏览远端目录、流式上传/下载大文件、在线编辑代码或并发下载视频直链。"
          totalNodeCount={totalActiveNodeCount}
          accountScope={accountScope}
          colabEnabled={colabEnabled}
          hasReadyColabAccount={hasReadyColabAccount}
          onResetScope={() => onChangeAccountScope?.('all')}
          onOpenWizard={onOpenWizard}
          onNavigate={onNavigate}
        />
      ) : subTab === 'files' ? (
        <FileManagerPanel
          session={session}
          sessionExists={sessionExists}
          defaultPath={selectedSession?.work_dir}
          compact={false}
          onUploadCountChange={onUploadCountChange}
        />
      ) : (
        <VideoDownloadPanel
          session={session}
          sessionExists={sessionExists}
          visible={visible && subTab === 'downloads'}
          defaultDir={selectedSession?.download_dir}
          onActiveCountChange={setActiveDownloads}
        />
      )}
    </div>
  );
};
