import React, { useEffect, useRef, useState } from 'react';
import { FileUp, Loader2, Square, Zap } from 'lucide-react';
import { api, subscribeJobStream } from '../api/client';
import { HardwareSelector } from '../components/HardwareSelector';
import { getHardwarePreset } from '../constants/hardware';
import type { Job, LogLine, UsageInfo } from '../types';
import { useToast } from '../components/Toast';

interface EphemeralJobsProps {
  jobs: Job[];
  usage?: UsageInfo | null;
  onJobsChanged: () => void;
}

export const EphemeralJobs: React.FC<EphemeralJobsProps> = ({ jobs, usage, onJobsChanged }) => {
  const { pushToast } = useToast();
  const [selectedHw, setSelectedHw] = useState<string>('CPU');
  const [highMem, setHighMem] = useState(false);
  const [sessionName, setSessionName] = useState('');
  const [timeoutSec, setTimeoutSec] = useState('60');
  const [scriptArgsText, setScriptArgsText] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [code, setCode] = useState(
    `import sys, platform\nprint("Args:", sys.argv[1:])\nprint("Running on:", platform.node())\n`
  );

  const [activeJobId, setActiveJobId] = useState<string>('');
  const [activeJob, setActiveJob] = useState<Job | null>(null);
  const [logs, setLogs] = useState<LogLine[]>([]);
  const unsubRef = useRef<(() => void) | null>(null);

  const preset = getHardwarePreset(selectedHw);
  const runJobs = jobs.filter((j) => j.type === 'run');

  useEffect(() => {
    if (!activeJobId && runJobs.length > 0) {
      selectJob(runJobs[0].id);
    }
    return () => unsubRef.current?.();
  }, []);

  const selectJob = async (id: string) => {
    unsubRef.current?.();
    setActiveJobId(id);
    setLogs([]);
    try {
      const detail = await api.getJob(id);
      setActiveJob(detail);
      setLogs(detail.logs || []);
      if (detail.status === 'running' || detail.status === 'pending' || detail.status === 'retrying') {
        unsubRef.current = subscribeJobStream(
          id,
          (line) => setLogs((prev) => (prev.some((x) => x.seq === line.seq) ? prev : [...prev, line])),
          (done) => {
            setActiveJob(done);
            onJobsChanged();
          },
          undefined,
          (st) => setActiveJob(st)
        );
      }
    } catch {
      // ignore
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    const args = scriptArgsText.trim() ? scriptArgsText.trim().split(/\s+/) : [];
    const effectiveHighMem = preset.singleShape ? false : highMem;

    try {
      let res: { job: Job };
      if (file) {
        const fd = new FormData();
        fd.append('file', file);
        if (sessionName.trim()) fd.append('session', sessionName.trim());
        if (preset.gpu) fd.append('gpu', preset.gpu);
        if (preset.tpu) fd.append('tpu', preset.tpu);
        fd.append('high_mem', effectiveHighMem ? '1' : '0');
        fd.append('keep', '1');
        fd.append('timeout_sec', timeoutSec || '60');
        fd.append('script_args', JSON.stringify(args));
        res = await api.runEphemeral(fd);
      } else {
        res = await api.runEphemeral({
          session: sessionName.trim() || undefined,
          gpu: preset.gpu,
          tpu: preset.tpu,
          high_mem: effectiveHighMem,
          keep: true,
          timeout_sec: Number(timeoutSec || 60),
          code,
          script_args: args,
        });
      }
      pushToast({ type: 'success', title: '一次性任务已启动', detail: res.job.title });
      onJobsChanged();
      selectJob(res.job.id);
    } catch (err) {
      pushToast({ type: 'error', title: '启动失败', detail: err instanceof Error ? err.message : String(err) });
    }
  };

  return (
    <div className="space-y-6 max-w-7xl mx-auto">
      <div>
        <h2 className="text-lg font-bold">一次性算力任务 (colab run)</h2>
        <p className="text-xs text-slate-500">手动创建独立 VM 并执行 Python 脚本（强制启用 --keep：任务结束后保留设备，绝不自动释放）</p>
      </div>

      <div className="grid grid-cols-1 xl:grid-cols-12 gap-6">
        <form
          onSubmit={handleSubmit}
          className="xl:col-span-6 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-5 space-y-4"
        >
          <div>
            <div className="text-xs font-semibold text-slate-600 dark:text-slate-300 mb-2">
              选择硬件规格与查看每小时参考费用
            </div>
            <HardwareSelector
              selected={selectedHw}
              onSelect={setSelectedHw}
              balance={usage?.balance}
              compact
            />
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-[11px] text-slate-500 mb-1">会话名称 (可选)</label>
              <input
                value={sessionName}
                onChange={(e) => setSessionName(e.target.value)}
                placeholder="自动生成"
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-1.5 text-xs"
              />
            </div>
            <div>
              <label className="block text-[11px] text-slate-500 mb-1">超时时间 (秒, 0=不限)</label>
              <input
                type="number"
                value={timeoutSec}
                onChange={(e) => setTimeoutSec(e.target.value)}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-1.5 text-xs"
              />
            </div>
          </div>

          <div>
            <label className="block text-[11px] text-slate-500 mb-1">脚本参数 sys.argv[1:] (空格分隔)</label>
            <input
              value={scriptArgsText}
              onChange={(e) => setScriptArgsText(e.target.value)}
              placeholder="例如：--epochs 10 --lr 0.001"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-1.5 text-xs font-mono"
            />
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <label
              title={preset.singleShape ? `${preset.label} 仅支持单一内存规格` : undefined}
              className={`inline-flex items-center gap-2 ${preset.singleShape ? 'opacity-50 cursor-not-allowed' : 'cursor-pointer'}`}
            >
              <input
                type="checkbox"
                checked={preset.singleShape ? false : highMem}
                disabled={preset.singleShape}
                onChange={(e) => setHighMem(e.target.checked)}
                className="accent-amber-500"
              />
              <span>--high-mem 高内存 {preset.singleShape ? '(当前卡单规格不可选)' : ''}</span>
            </label>
            <span className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-emerald-500/15 text-emerald-400 border border-emerald-500/30 text-[11px] font-medium">
              已强制启用 --keep（任务结束后保留设备，绝不自动释放）
            </span>
          </div>

          <div>
            <div className="flex items-center justify-between mb-1.5">
              <span className="text-xs font-medium">Python 脚本</span>
              <label className="inline-flex items-center gap-1 text-xs text-amber-500 hover:underline cursor-pointer">
                <FileUp className="w-3.5 h-3.5" /> {file ? file.name : '上传 .py 文件'}
                <input type="file" accept=".py" className="hidden" onChange={(e) => setFile(e.target.files?.[0] || null)} />
              </label>
            </div>
            {file ? (
              <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 flex items-center justify-between text-xs">
                <span>{file.name}</span>
                <button type="button" onClick={() => setFile(null)} className="text-rose-400 hover:underline">
                  清除
                </button>
              </div>
            ) : (
              <textarea
                value={code}
                onChange={(e) => setCode(e.target.value)}
                rows={7}
                spellCheck={false}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-800 bg-slate-950 text-slate-100 p-3 font-mono text-xs"
              />
            )}
          </div>

          <button
            type="submit"
            className="w-full inline-flex items-center justify-center gap-2 py-2.5 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-sm font-semibold cursor-pointer"
          >
            <Zap className="w-4 h-4 fill-current" /> 手动创建 {preset.label} ({preset.realModel}) 并运行（执行后保留）
          </button>
        </form>

        {/* Job Queue & Stream */}
        <div className="xl:col-span-6 grid grid-cols-1 md:grid-cols-12 gap-4">
          <div className="md:col-span-5 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3 space-y-2 max-h-[680px] overflow-y-auto">
            <div className="text-xs font-semibold text-slate-500 px-1">一次性任务队列 ({runJobs.length})</div>
            {runJobs.length === 0 ? (
              <div className="text-xs text-slate-500 py-8 text-center">暂无一次性任务</div>
            ) : (
              runJobs.map((j) => (
                <button
                  key={j.id}
                  onClick={() => selectJob(j.id)}
                  className={`w-full text-left p-3 rounded-xl border transition-all cursor-pointer ${
                    activeJobId === j.id
                      ? 'border-amber-500 bg-amber-500/10'
                      : 'border-slate-200 dark:border-slate-800 hover:bg-slate-50 dark:hover:bg-slate-800/40'
                  }`}
                >
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <span className="font-mono uppercase text-[10px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-300">
                      {j.type}
                    </span>
                    <span
                      className={
                        j.status === 'succeeded'
                          ? 'text-emerald-400 font-medium'
                          : j.status === 'failed'
                          ? 'text-rose-400 font-medium'
                          : j.status === 'retrying'
                          ? 'text-amber-400 font-medium'
                          : j.status === 'running'
                          ? 'text-sky-400 font-medium'
                          : 'text-slate-400'
                      }
                    >
                      {j.status === 'retrying' ? `等待重试(${j.attempt || 1})` : j.status}
                    </span>
                  </div>
                  <div className="text-xs font-medium mt-1 truncate">{j.title}</div>
                  <div className="text-[10px] text-slate-500 mt-0.5 font-mono">{new Date(j.created_at).toLocaleTimeString()}</div>
                </button>
              ))
            )}
          </div>

          <div className="md:col-span-7 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4 flex flex-col space-y-3 min-h-[460px]">
            <div className="flex items-center justify-between gap-2">
              <div className="min-w-0">
                <div className="text-sm font-semibold truncate">{activeJob?.title || '任务日志详情'}</div>
                {activeJob && (
                  <div className="text-[11px] text-slate-500 font-mono">
                    ID: {activeJob.id} · 状态: {activeJob.status} · Exit: {activeJob.exit_code}
                  </div>
                )}
              </div>
              {activeJob && (activeJob.status === 'running' || activeJob.status === 'pending' || activeJob.status === 'retrying') && (
                <button
                  onClick={() => api.cancelJob(activeJob.id)}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-rose-500/15 text-rose-400 text-xs font-medium cursor-pointer"
                >
                  <Square className="w-3 h-3 fill-current" /> 取消
                </button>
              )}
            </div>

            <div className="flex-1 rounded-xl bg-slate-950 border border-slate-800 p-3 font-mono text-xs overflow-y-auto max-h-[540px] space-y-0.5">
              {activeJob?.status === 'running' && logs.length === 0 && (
                <div className="text-sky-400 flex items-center gap-2">
                  <Loader2 className="w-3.5 h-3.5 animate-spin" /> 正在执行...
                </div>
              )}
              {logs.map((l) => (
                <div
                  key={l.seq}
                  className={
                    l.stream === 'stderr'
                      ? 'text-amber-300 whitespace-pre-wrap break-words'
                      : l.stream === 'system'
                      ? 'text-slate-500 whitespace-pre-wrap break-words'
                      : 'text-slate-100 whitespace-pre-wrap break-words'
                  }
                >
                  {l.text}
                </div>
              ))}
              {activeJob?.hint && (
                <div className="mt-2 pt-2 border-t border-slate-800 text-rose-400">诊断建议：{activeJob.hint}</div>
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};
