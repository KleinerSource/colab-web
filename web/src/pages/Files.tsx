import React, { useEffect, useRef, useState } from 'react';
import { Download, FolderOpen, TerminalSquare } from 'lucide-react';
import type { SessionInfo } from '../types';
import { AccountBadge, formatSessionOptionLabel, getSessionKey } from '../components/AccountBadge';
import { FileManagerPanel } from '../components/FileManagerPanel';
import { VideoDownloadPanel } from '../components/VideoDownloadPanel';
import { pushRoute } from '../utils/router';

interface FilesProps {
  sessions: SessionInfo[];
  initialSession?: string;
  visible?: boolean;
  onOpenTerminalSplit?: (session: string) => void;
  onUploadCountChange?: (activeCount: number) => void;
}

export const Files: React.FC<FilesProps> = ({
  sessions,
  initialSession,
  visible = true,
  onOpenTerminalSplit,
  onUploadCountChange,
}) => {
  const activeSessions = sessions.filter((s) => !s.is_orphan);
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
          <p className="text-xs text-slate-500">管理 VM 文件（支持进度上传、拖拽上传、在线编辑；切换标签页不中断上传）</p>
        </div>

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
              lastAppliedInitialRef.current = next;
              setSession(next);
              pushRoute('files', next || undefined, true);
            }}
            className="rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-3 py-2 text-xs"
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
                      {formatSessionOptionLabel(s)}
                    </option>
                  );
                })}
              </>
            )}
          </select>

          {selectedSession?.account_name && (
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
      </div>

      {subTab === 'files' ? (
        <FileManagerPanel
          session={session}
          sessionExists={sessionExists}
          compact={false}
          onUploadCountChange={onUploadCountChange}
        />
      ) : (
        <VideoDownloadPanel
          session={session}
          sessionExists={sessionExists}
          visible={visible && subTab === 'downloads'}
          onActiveCountChange={setActiveDownloads}
        />
      )}
    </div>
  );
};
