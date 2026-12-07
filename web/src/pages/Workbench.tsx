import React, { useEffect, useRef, useState } from 'react';
import { Download, ExternalLink, FileUp, Image as ImageIcon, Loader2, Play, Plus, Square, Trash2 } from 'lucide-react';
import { api, subscribeJobStream } from '../api/client';
import type { AccountSummary, HealthInfo, Job, LogLine, NavTab, SessionInfo, WizardSource } from '../types';
import {
  getColabConnectTooltip,
  getColabConnectURL,
  getSessionKey,
  isAccountReadyForColab,
  isColabSession,
} from '../components/AccountBadge';
import { NodeSelect } from '../components/NodeSelect';
import { NodeRequiredEmptyState } from '../components/NodeRequiredEmptyState';
import { pushRoute } from '../utils/router';
import { useToast } from '../components/Toast';

interface WorkbenchProps {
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

const SNIPPETS = [
  {
    label: 'GPU 与 PyTorch 检查',
    code: `import torch, platform
print("Python:", platform.python_version())
print("PyTorch:", torch.__version__, "| CUDA available:", torch.cuda.is_available())
if torch.cuda.is_available():
    print("Device:", torch.cuda.get_device_name(0))
!nvidia-smi`,
  },
  {
    label: 'Matplotlib 绘图测试',
    code: `import matplotlib.pyplot as plt
import numpy as np
x = np.linspace(0, 10, 200)
plt.figure(figsize=(7, 4))
plt.plot(x, np.sin(x), label="sin(x)")
plt.plot(x, np.cos(x), label="cos(x)")
plt.title("Jasna Studio Plot Preview")
plt.legend()
plt.grid(True)
plt.show()`,
  },
  {
    label: '磁盘与内存概览',
    code: `%%bash
df -h /content
free -h`,
  },
];

export const Workbench: React.FC<WorkbenchProps> = ({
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
    (s) => !s.is_orphan && (s.capabilities?.can_exec_notebook ?? isColabSession(s))
  );
  const totalColabNodeCount = (allSessions ?? sessions).filter(
    (s) => !s.is_orphan && (s.capabilities?.can_exec_notebook ?? isColabSession(s))
  ).length;
  const colabEnabled = Boolean(health?.colab_enabled);
  const hasReadyColabAccount = accounts.some(isAccountReadyForColab);
  const [session, setSession] = useState(initialSession || '');
  const [code, setCode] = useState(SNIPPETS[0].code);
  const [uploadedFile, setUploadedFile] = useState<File | null>(null);
  const [timeoutSec, setTimeoutSec] = useState('30');
  const [capturePlot, setCapturePlot] = useState(true);
  const [envPairs, setEnvPairs] = useState<{ key: string; value: string }[]>([]);
  const [runningJob, setRunningJob] = useState<Job | null>(null);
  const [logs, setLogs] = useState<LogLine[]>([]);
  const unsubRef = useRef<(() => void) | null>(null);
  const logEndRef = useRef<HTMLDivElement>(null);

  const selectedSession = activeSessions.find((s) => getSessionKey(s) === session) || null;
  const lastAppliedInitialRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    if (initialSession && initialSession !== lastAppliedInitialRef.current) {
      if (activeSessions.some((s) => getSessionKey(s) === initialSession)) {
        lastAppliedInitialRef.current = initialSession;
        setSession(initialSession);
        return;
      }
    }
    if ((!session || !selectedSession) && activeSessions.length > 0) {
      setSession(getSessionKey(activeSessions[0]));
    }
  }, [initialSession, activeSessions, session, selectedSession]);

  useEffect(() => {
    logEndRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [logs]);

  useEffect(() => () => unsubRef.current?.(), []);

  const handleRun = async () => {
    if (!session) {
      pushToast({ type: 'error', title: '请先选择目标设备' });
      return;
    }
    unsubRef.current?.();
    setLogs([]);
    setRunningJob(null);

    const envMap: Record<string, string> = {};
    for (const pair of envPairs) {
      if (pair.key.trim()) envMap[pair.key.trim()] = pair.value;
    }

    try {
      let res: { job: Job };
      if (uploadedFile) {
        const fd = new FormData();
        fd.append('file', uploadedFile);
        fd.append('timeout_sec', timeoutSec || '30');
        fd.append('capture_plot', capturePlot ? '1' : '0');
        fd.append('env', JSON.stringify(envMap));
        res = await api.execCode(session, fd);
      } else {
        res = await api.execCode(session, {
          code,
          timeout_sec: Number(timeoutSec || 30),
          env: envMap,
          capture_plot: capturePlot,
        });
      }
      setRunningJob(res.job);
      unsubRef.current = subscribeJobStream(
        res.job.id,
        (line) => setLogs((prev) => [...prev, line]),
        (doneJob) => {
          setRunningJob(doneJob);
          if (doneJob.status === 'succeeded') {
            pushToast({ type: 'success', title: '代码执行完成' });
          } else if (doneJob.status !== 'cancelled') {
            pushToast({ type: 'error', title: '执行出错', detail: doneJob.hint || doneJob.error });
          }
        }
      );
    } catch (err) {
      pushToast({ type: 'error', title: '提交执行失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  const handleCancel = async () => {
    if (!runningJob) return;
    await api.cancelJob(runningJob.id);
    pushToast({ type: 'info', title: '已发送取消指令' });
  };

  const isRunning = runningJob?.status === 'running' || runningJob?.status === 'pending';
  const selectedSessionObj = activeSessions.find((s) => getSessionKey(s) === session) || null;
  const colabUrl = getColabConnectURL(selectedSessionObj);

  return (
    <div className="w-full space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold">代码与 Notebook 执行工作台</h2>
          <p className="text-xs text-slate-500">
            内核变量与导入状态跨次执行持久化保持（默认工作目录 <code className="text-amber-500">/content</code>）
          </p>
        </div>

        {activeSessions.length > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            <NodeSelect
              sessions={activeSessions}
              allSessions={allSessions}
              value={session}
              onChange={(next) => {
                lastAppliedInitialRef.current = next || undefined;
                setSession(next);
                onSelectSession?.(next);
                pushRoute('workbench', next || undefined, true);
              }}
            />

            {colabUrl && (
              <a
                href={colabUrl}
                target="_blank"
                rel="noopener noreferrer"
                title={getColabConnectTooltip(selectedSessionObj)}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl text-xs font-medium border border-orange-500/40 bg-orange-500/10 text-orange-600 dark:text-orange-400 hover:bg-orange-500/20"
              >
                <ExternalLink className="w-3.5 h-3.5" /> Colab 官网
              </a>
            )}

            {isRunning ? (
              <button
                onClick={handleCancel}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-rose-500 text-white hover:bg-rose-400 cursor-pointer"
              >
                <Square className="w-3.5 h-3.5 fill-current" /> 中止执行
              </button>
            ) : (
              <button
                onClick={handleRun}
                disabled={!session}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 disabled:opacity-40 cursor-pointer"
              >
                <Play className="w-3.5 h-3.5 fill-current" /> 运行 (Ctrl+Enter)
              </button>
            )}
          </div>
        )}
      </div>

      {activeSessions.length === 0 ? (
        <NodeRequiredEmptyState
          featureTitle="Notebook 工作台"
          featureDesc="在线运行 Python / IPython 代码、上传 .ipynb 并捕获 Matplotlib 图像。"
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
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-5">
        {/* Editor Column */}
        <div className="space-y-4">
          <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-1.5">
                {SNIPPETS.map((sn) => (
                  <button
                    key={sn.label}
                    type="button"
                    onClick={() => {
                      setUploadedFile(null);
                      setCode(sn.code);
                    }}
                    className="text-[11px] px-2.5 py-1 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 cursor-pointer"
                  >
                    {sn.label}
                  </button>
                ))}
              </div>
              <label className="inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer">
                <FileUp className="w-3.5 h-3.5 text-amber-500" />
                <span>{uploadedFile ? uploadedFile.name : '选择 .py / .ipynb'}</span>
                <input
                  type="file"
                  accept=".py,.ipynb"
                  className="hidden"
                  onChange={(e) => setUploadedFile(e.target.files?.[0] || null)}
                />
              </label>
            </div>

            {uploadedFile ? (
              <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-4 flex items-center justify-between text-xs">
                <div>
                  <div className="font-semibold text-amber-300">已挂载本地文件：{uploadedFile.name}</div>
                  <div className="text-slate-400 mt-0.5">
                    {(uploadedFile.size / 1024).toFixed(1)} KB · 若为 .ipynb 将自动生成并供下载 *_output.ipynb
                  </div>
                </div>
                <button onClick={() => setUploadedFile(null)} className="text-rose-400 hover:underline cursor-pointer">
                  改回代码编辑
                </button>
              </div>
            ) : (
              <textarea
                value={code}
                onChange={(e) => setCode(e.target.value)}
                onKeyDown={(e) => {
                  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
                    e.preventDefault();
                    if (!isRunning) handleRun();
                  }
                }}
                rows={15}
                spellCheck={false}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-800 bg-slate-950 text-slate-100 p-3.5 font-mono text-xs leading-relaxed focus:outline-none focus:ring-2 focus:ring-amber-500/50"
              />
            )}

            {/* Options */}
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
              <div>
                <label className="block text-[11px] text-slate-500 mb-1">无输出超时 (--timeout 秒, 0=不限)</label>
                <input
                  type="number"
                  min={0}
                  value={timeoutSec}
                  onChange={(e) => setTimeoutSec(e.target.value)}
                  className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-1.5 text-xs"
                />
              </div>
              <label className="flex items-center gap-2 text-xs pt-4 cursor-pointer">
                <input
                  type="checkbox"
                  checked={capturePlot}
                  onChange={(e) => setCapturePlot(e.target.checked)}
                  className="accent-amber-500"
                />
                <span>捕获并预览 Matplotlib 绘图 (--output-image)</span>
              </label>
            </div>

            {/* Env vars */}
            <div className="space-y-2 pt-2 border-t border-slate-200 dark:border-slate-800">
              <div className="flex items-center justify-between text-xs">
                <span className="text-slate-500 font-medium">远程内核环境变量 (--env KEY=VALUE)</span>
                <button
                  type="button"
                  onClick={() => setEnvPairs((p) => [...p, { key: '', value: '' }])}
                  className="inline-flex items-center gap-1 text-amber-500 hover:underline cursor-pointer"
                >
                  <Plus className="w-3.5 h-3.5" /> 添加变量
                </button>
              </div>
              {envPairs.map((pair, idx) => (
                <div key={idx} className="flex items-center gap-2">
                  <input
                    placeholder="KEY"
                    value={pair.key}
                    onChange={(e) =>
                      setEnvPairs((prev) => prev.map((it, i) => (i === idx ? { ...it, key: e.target.value } : it)))
                    }
                    className="flex-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5 text-xs font-mono"
                  />
                  <input
                    placeholder="VALUE"
                    value={pair.value}
                    onChange={(e) =>
                      setEnvPairs((prev) => prev.map((it, i) => (i === idx ? { ...it, value: e.target.value } : it)))
                    }
                    className="flex-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5 text-xs font-mono"
                  />
                  <button
                    type="button"
                    onClick={() => setEnvPairs((prev) => prev.filter((_, i) => i !== idx))}
                    className="p-1.5 text-rose-400 hover:bg-rose-500/10 rounded-lg"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              ))}
            </div>
          </div>
        </div>

        {/* Output Column */}
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4 flex flex-col space-y-3 min-h-[460px]">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2">
              <span className="text-sm font-semibold">实时输出流</span>
              {isRunning && <Loader2 className="w-4 h-4 animate-spin text-amber-500" />}
              {runningJob && !isRunning && (
                <span
                  className={`text-[11px] px-2 py-0.5 rounded-full font-medium ${
                    runningJob.status === 'succeeded' ? 'bg-emerald-500/20 text-emerald-400' : 'bg-rose-500/20 text-rose-400'
                  }`}
                >
                  {runningJob.status} (exit {runningJob.exit_code})
                </span>
              )}
            </div>
            <button onClick={() => setLogs([])} className="text-xs text-slate-400 hover:text-slate-200 cursor-pointer">
              清空输出
            </button>
          </div>

          <div className="flex-1 rounded-xl bg-slate-950 border border-slate-800 p-3.5 font-mono text-xs overflow-y-auto max-h-[380px] space-y-0.5">
            {logs.length === 0 ? (
              <div className="text-slate-600">等待运行...</div>
            ) : (
              logs.map((l) => (
                <div
                  key={l.seq}
                  className={
                    l.stream === 'stderr'
                      ? 'text-rose-400 whitespace-pre-wrap break-words'
                      : l.stream === 'system'
                      ? 'text-slate-500 whitespace-pre-wrap break-words'
                      : 'text-slate-100 whitespace-pre-wrap break-words'
                  }
                >
                  {l.text}
                </div>
              ))
            )}
            <div ref={logEndRef} />
          </div>

          {runningJob?.artifacts && runningJob.artifacts.length > 0 && (
            <div className="pt-2 border-t border-slate-200 dark:border-slate-800 space-y-2.5">
              <div className="text-xs font-semibold flex items-center gap-1.5">
                <ImageIcon className="w-4 h-4 text-amber-500" /> 输出产物 ({runningJob.artifacts.length})
              </div>
              <div className="grid grid-cols-1 gap-3">
                {runningJob.artifacts.map((art) => (
                  <div key={art.name} className="rounded-xl border border-slate-800 bg-slate-950 p-2.5 space-y-2">
                    <div className="flex items-center justify-between text-xs">
                      <span className="font-mono text-slate-300">{art.name}</span>
                      <a
                        href={api.artifactUrl(art.url, true)}
                        download={art.name}
                        className="inline-flex items-center gap-1 text-amber-400 hover:underline"
                      >
                        <Download className="w-3.5 h-3.5" /> 下载
                      </a>
                    </div>
                    {art.content_type.startsWith('image/') && (
                      <img
                        src={api.artifactUrl(art.url, false)}
                        alt={art.name}
                        className="max-h-72 rounded-lg mx-auto border border-slate-800"
                      />
                    )}
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
      </div>
      )}
    </div>
  );
};
