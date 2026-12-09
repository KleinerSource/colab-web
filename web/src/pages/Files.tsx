import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Cloud, Download, FolderOpen, TerminalSquare, X } from 'lucide-react';
import type { AccountSummary, HealthInfo, ManagedTask, NavTab, SessionInfo, WizardSource } from '../types';
import { AccountBadge, getSessionKey, isAccountReadyForColab, isColabSession, ProviderBadge } from '../components/AccountBadge';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { NodeSelect } from '../components/NodeSelect';
import type { JasnaPrefillFilesInput } from '../components/JasnaCreateTaskModal';
import {
  UnifiedFileWorkspace,
  type WorkspaceFocusPaneRequest,
} from '../components/UnifiedFileWorkspace';
import { VideoDownloadPanel } from '../components/VideoDownloadPanel';
import { pushRoute } from '../utils/router';

export interface FilesSubTabRequest {
  seq: number;
  subTab: 'workspace' | 'files' | 'rclone' | 'downloads';
  session?: string;
}

interface FilesProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts?: AccountSummary[];
  accountScope?: string;
  onChangeAccountScope?: (scope: string) => void;
  health?: HealthInfo | null;
  initialSession?: string;
  subTabRequest?: FilesSubTabRequest | null;
  visible?: boolean;
  onSelectSession?: (session: string) => void;
  onOpenWizard: (source?: WizardSource) => void;
  onNavigate: (tab: NavTab) => void;
  onOpenTerminal?: (session: string, tabId: string, title: string) => void;
  onOpenTerminalSplit?: (session: string) => void;
  onUploadCountChange?: (activeCount: number) => void;
  onCreateJasnaTask?: (req: JasnaPrefillFilesInput) => void;
  managedTasks?: ManagedTask[];
}

export const Files: React.FC<FilesProps> = ({
  sessions,
  allSessions,
  accounts = [],
  accountScope = 'all',
  onChangeAccountScope,
  health,
  initialSession,
  subTabRequest,
  visible = true,
  onSelectSession,
  onOpenWizard,
  onNavigate,
  onOpenTerminal,
  onOpenTerminalSplit,
  onUploadCountChange,
  onCreateJasnaTask,
  managedTasks,
}) => {
  const activeSessions = useMemo(() => sessions.filter((s) => !s.is_orphan), [sessions]);
  const totalActiveNodeCount = (allSessions ?? sessions).filter((s) => !s.is_orphan).length;
  const colabEnabled = Boolean(health?.colab_enabled);
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);
  const [session, setSession] = useState('');
  const [selectedNode, setSelectedNode] = useState(initialSession || '');
  const [subTab, setSubTab] = useState<'workspace' | 'downloads'>('workspace');
  const [focusPaneRequest, setFocusPaneRequest] = useState<WorkspaceFocusPaneRequest | null>(null);
  const [activeDownloads, setActiveDownloads] = useState(0);
  const selectedSession = activeSessions.find((s) => getSessionKey(s) === session) || null;
  const selectedNodeObj = activeSessions.find((s) => getSessionKey(s) === selectedNode) || null;
  const sessionExists = Boolean(selectedSession);
  const [rcloneConfigured, setRcloneConfigured] = useState(Boolean(selectedSession?.rclone_configured));
  const [openRcloneSetupSeq, setOpenRcloneSetupSeq] = useState(0);
  const lastAppliedInitialRef = useRef<string | undefined>(undefined);
  const lastSubTabReqSeqRef = useRef<number>(0);

  const openSession = (next: string) => {
    lastAppliedInitialRef.current = next || undefined;
    setSelectedNode(next);
    setSession(next);
    onSelectSession?.(next);
    pushRoute('files', next || undefined, true);
  };

  const closeSession = () => {
    setSession('');
    pushRoute('files', undefined, true);
  };

  useEffect(() => {
    setRcloneConfigured(Boolean(selectedSession?.rclone_configured));
  }, [session, selectedSession?.rclone_configured]);

  useEffect(() => {
    if (!subTabRequest || subTabRequest.seq === lastSubTabReqSeqRef.current) return;
    lastSubTabReqSeqRef.current = subTabRequest.seq;
    if (subTabRequest.subTab === 'downloads') {
      setSubTab('downloads');
    } else {
      setSubTab('workspace');
      if (subTabRequest.subTab === 'rclone') {
        setFocusPaneRequest({ seq: subTabRequest.seq, pane: 'rclone' });
      } else if (subTabRequest.subTab === 'files') {
        setFocusPaneRequest({ seq: subTabRequest.seq, pane: 'local' });
      }
    }
    if (subTabRequest.session && activeSessions.some((s) => getSessionKey(s) === subTabRequest.session)) {
      lastAppliedInitialRef.current = subTabRequest.session;
      setSelectedNode(subTabRequest.session);
      setSession(subTabRequest.session);
    }
  }, [subTabRequest, activeSessions]);

  // Only synchronize the local node picker (`selectedNode`) — never auto-load any device by default.
  useEffect(() => {
    if (visible && initialSession && initialSession !== lastAppliedInitialRef.current) {
      if (activeSessions.some((s) => getSessionKey(s) === initialSession)) {
        lastAppliedInitialRef.current = initialSession;
        setSelectedNode(initialSession);
        return;
      }
    }
    if (!selectedNode || !activeSessions.some((s) => getSessionKey(s) === selectedNode)) {
      setSelectedNode(activeSessions[0] ? getSessionKey(activeSessions[0]) : '');
    }
  }, [visible, initialSession, activeSessions, selectedNode]);

  // Clear loaded session only if that device disappeared or was filtered out; never auto-switch to another device.
  useEffect(() => {
    if (session && !sessionExists) {
      setSession('');
    }
  }, [session, sessionExists]);

  return (
    <div className="w-full space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold">
            {rcloneConfigured ? '文件与 rclone 云盘工作台' : '节点文件工作台'}
          </h2>
          <p className="text-xs text-slate-500">
            {rcloneConfigured
              ? '统一管理节点本地文件与 rclone 云盘目录（支持双栏对照、拖拽/跨栏复制移动、异步队列、在线编辑与批量视频下载）'
              : '统一管理节点本地文件目录（支持上传下载、在线编辑、压缩解压与批量视频下载）'}
          </p>
        </div>

        {sessionExists && (
          <div className="flex flex-wrap items-center gap-2">
            <div className="flex items-center gap-1 rounded-xl bg-slate-100 dark:bg-slate-900 border border-slate-200 dark:border-slate-800 p-1 text-xs">
              <button
                type="button"
                onClick={() => setSubTab('workspace')}
                className={`inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg font-medium cursor-pointer ${
                  subTab === 'workspace'
                    ? 'bg-amber-500 text-slate-950'
                    : 'text-slate-500 hover:text-slate-300'
                }`}
              >
                <FolderOpen className="w-3.5 h-3.5" /> {rcloneConfigured ? '文件与云盘' : '节点文件'}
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
                  <span className="px-1.5 py-0.5 rounded-full bg-slate-950/80 text-sky-400 text-[10px] font-bold">
                    {activeDownloads}
                  </span>
                )}
              </button>
            </div>

            <NodeSelect
              sessions={sessions}
              allSessions={allSessions ?? sessions}
              value={session}
              onChange={(next) => openSession(next)}
            />

            {!rcloneConfigured && subTab === 'workspace' && (
              <button
                type="button"
                onClick={() => setOpenRcloneSetupSeq((v) => v + 1)}
                title="为当前节点配置 rclone 云盘以启用双栏对照与云盘传输"
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <Cloud className="w-3.5 h-3.5 text-emerald-500" /> 关联云盘
              </button>
            )}

            {onOpenTerminalSplit && (
              <button
                type="button"
                onClick={() => session && onOpenTerminalSplit(session)}
                disabled={!session || !sessionExists}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl text-xs font-semibold bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border border-emerald-500/30 hover:bg-emerald-500/25 disabled:opacity-40 cursor-pointer"
              >
                <TerminalSquare className="w-3.5 h-3.5" /> 同屏终端 + 文件
              </button>
            )}

            <button
              type="button"
              onClick={closeSession}
              title="关闭当前设备文件视图"
              className="inline-flex items-center gap-1 px-2.5 py-2 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 text-slate-500 dark:text-slate-400 hover:text-slate-800 dark:hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              <X className="w-3.5 h-3.5" /> 关闭
            </button>
          </div>
        )}
      </div>

      {activeSessions.length === 0 ? (
        <NodeRequiredEmptyState
          featureTitle="文件与云盘工作台"
          featureDesc="接入至少一台算力节点后，即可统一浏览节点本地目录与 rclone 云盘、双向复制/移动大文件、在线编辑代码或并发下载视频直链。"
          totalNodeCount={totalActiveNodeCount}
          accountScope={accountScope}
          colabEnabled={colabEnabled}
          hasReadyColabAccount={hasReadyColabAccount}
          onResetScope={() => onChangeAccountScope?.('all')}
          onOpenWizard={onOpenWizard}
          onNavigate={onNavigate}
        />
      ) : !sessionExists ? (
        <div className="rounded-2xl border border-dashed border-slate-300 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 flex items-center justify-center p-6 min-h-[420px]">
          <div className="w-full max-w-sm rounded-2xl border border-slate-200 dark:border-slate-800 bg-white/90 dark:bg-slate-900/80 p-5 shadow-sm space-y-4">
            <div className="text-center space-y-2">
              <div className="w-11 h-11 rounded-2xl bg-amber-500/10 border border-amber-500/25 flex items-center justify-center text-amber-500 dark:text-amber-400 mx-auto">
                <FolderOpen className="w-5 h-5" />
              </div>
              <div className="space-y-1">
                <h3 className="text-sm font-semibold text-slate-900 dark:text-slate-100">当前未加载节点文件</h3>
                <p className="text-xs text-slate-500 dark:text-slate-400">
                  请先选择目标节点，再点击「打开文件」浏览节点目录与云盘（默认不自动加载设备）
                </p>
              </div>
            </div>
            <div className="space-y-2 pt-3 border-t border-slate-200/80 dark:border-slate-800/80">
              <div className="flex items-center justify-between gap-2 min-h-[20px]">
                <span className="text-[11px] font-medium text-slate-500 dark:text-slate-400">目标节点</span>
                {selectedNodeObj && (
                  <div className="inline-flex items-center gap-1.5 min-w-0">
                    <ProviderBadge provider={selectedNodeObj.provider} compact />
                    {isColabSession(selectedNodeObj) && (
                      <AccountBadge
                        name={selectedNodeObj.account_name}
                        color={selectedNodeObj.account_color}
                        email={selectedNodeObj.account_email}
                        compact
                      />
                    )}
                  </div>
                )}
              </div>
              <div className="flex items-center gap-2">
                <NodeSelect
                  sessions={sessions}
                  allSessions={allSessions ?? sessions}
                  value={selectedNode}
                  onChange={setSelectedNode}
                  showBadges={false}
                  placeholder="无可用活跃设备"
                  wrapperClassName="flex-1 min-w-0"
                  className="w-full"
                />
                <button
                  type="button"
                  onClick={() => openSession(selectedNode)}
                  disabled={!selectedNode}
                  className="inline-flex items-center justify-center gap-1.5 h-9 px-4 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 whitespace-nowrap shrink-0 disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                >
                  <FolderOpen className="w-3.5 h-3.5" /> 打开文件
                </button>
              </div>
            </div>
          </div>
        </div>
      ) : subTab === 'workspace' ? (
        <UnifiedFileWorkspace
          session={session}
          sessionInfo={selectedSession}
          sessionExists={sessionExists}
          visible={visible && subTab === 'workspace'}
          focusPaneRequest={focusPaneRequest}
          openRcloneSetupSeq={openRcloneSetupSeq}
          onRcloneConfiguredChange={setRcloneConfigured}
          onNavigateJasna={() => onNavigate('jasna')}
          onUploadCountChange={onUploadCountChange}
          onCreateJasnaTask={onCreateJasnaTask}
          managedTasks={managedTasks}
        />
      ) : (
        <VideoDownloadPanel
          session={session}
          sessionExists={sessionExists}
          visible={visible && subTab === 'downloads'}
          defaultDir={selectedSession?.download_dir}
          onOpenTerminal={onOpenTerminal}
          onActiveCountChange={setActiveDownloads}
        />
      )}
    </div>
  );
};
