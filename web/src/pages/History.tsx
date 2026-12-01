import React, { useEffect, useState } from 'react';
import { Clock, Download, FileText, History as HistoryIcon, Search } from 'lucide-react';
import { api } from '../api/client';
import type { HistoryEvent, HistorySessionSummary } from '../types';
import { useToast } from '../components/Toast';

export const HistoryPage: React.FC = () => {
  const { pushToast } = useToast();
  const [sessions, setSessions] = useState<HistorySessionSummary[]>([]);
  const [selected, setSelected] = useState('');
  const [events, setEvents] = useState<HistoryEvent[]>([]);
  const [eventType, setEventType] = useState('');
  const [search, setSearch] = useState('');

  useEffect(() => {
    api
      .listHistory()
      .then((res) => {
        setSessions(res.sessions || []);
        if (res.sessions?.length) setSelected(res.sessions[0].session);
      })
      .catch((err) => pushToast({ type: 'error', title: '读取历史列表失败', detail: err.message }));
  }, []);

  useEffect(() => {
    if (!selected) return;
    api
      .getHistory(selected, { type: eventType || undefined, q: search || undefined, limit: 300 })
      .then((res) => setEvents(res.events || []))
      .catch((err) => pushToast({ type: 'error', title: '读取历史事件失败', detail: err.message }));
  }, [selected, eventType, search]);

  return (
    <div className="space-y-5 max-w-7xl mx-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold">会话历史日志与导出中心</h2>
          <p className="text-xs text-slate-500">读取 ~/.config/colab-cli/history/*.jsonl 并支持导出为 Jupyter Notebook / Markdown</p>
        </div>

        {selected && (
          <div className="flex flex-wrap items-center gap-2">
            {(['ipynb', 'md', 'txt', 'jsonl'] as const).map((fmt) => (
              <a
                key={fmt}
                href={api.exportHistoryUrl(selected, fmt, eventType || undefined)}
                download={`${selected}.${fmt}`}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800"
              >
                <Download className="w-3.5 h-3.5 text-amber-500" /> 导出 .{fmt}
              </a>
            ))}
          </div>
        )}
      </div>

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5">
        <div className="lg:col-span-4 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-3 space-y-2 max-h-[600px] overflow-y-auto">
          <div className="text-xs font-semibold text-slate-500 px-1">历史会话 ({sessions.length})</div>
          {sessions.length === 0 ? (
            <div className="py-10 text-center text-xs text-slate-500">暂无历史日志</div>
          ) : (
            sessions.map((s) => (
              <button
                key={s.session}
                onClick={() => setSelected(s.session)}
                className={`w-full text-left p-3 rounded-xl border transition-all cursor-pointer ${
                  selected === s.session
                    ? 'border-amber-500 bg-amber-500/10'
                    : 'border-slate-200 dark:border-slate-800 hover:bg-slate-50 dark:hover:bg-slate-800/40'
                }`}
              >
                <div className="flex items-center justify-between text-xs">
                  <span className="font-semibold font-mono">{s.session}</span>
                  <span className="text-[11px] px-1.5 py-0.5 rounded bg-slate-800 text-slate-300">
                    {s.hardware || 'CPU'} · {s.event_count} 条
                  </span>
                </div>
                <div className="text-[11px] text-slate-500 mt-1 flex items-center justify-between">
                  <span>{s.terminated ? '已停止' : '未记录停止'}</span>
                  <span>{s.last_event_at ? new Date(s.last_event_at).toLocaleString() : '-'}</span>
                </div>
              </button>
            ))
          )}
        </div>

        <div className="lg:col-span-8 rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2 pb-2 border-b border-slate-200 dark:border-slate-800">
            <div className="flex items-center gap-2 text-sm font-semibold">
              <HistoryIcon className="w-4 h-4 text-amber-500" />
              <span>{selected ? `${selected} 事件时间线` : '请选择会话'}</span>
            </div>

            <div className="flex items-center gap-2">
              <select
                value={eventType}
                onChange={(e) => setEventType(e.target.value)}
                className="rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-2.5 py-1 text-xs"
              >
                <option value="">全部事件类型</option>
                <option value="session_created">session_created</option>
                <option value="execution">execution</option>
                <option value="file_operation">file_operation</option>
                <option value="automation">automation</option>
                <option value="session_terminated">session_terminated</option>
              </select>
              <div className="relative">
                <Search className="w-3.5 h-3.5 text-slate-400 absolute left-2.5 top-2" />
                <input
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder="搜索代码或内容..."
                  className="pl-8 pr-2.5 py-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 text-xs"
                />
              </div>
            </div>
          </div>

          <div className="space-y-2.5 max-h-[520px] overflow-y-auto">
            {events.length === 0 ? (
              <div className="py-12 text-center text-xs text-slate-500">无匹配事件记录</div>
            ) : (
              events.map((ev, idx) => (
                <div key={idx} className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 p-3 text-xs space-y-1.5">
                  <div className="flex items-center justify-between">
                    <span className="font-mono font-semibold text-amber-500 flex items-center gap-1.5">
                      <FileText className="w-3.5 h-3.5" /> {ev.event_type}
                    </span>
                    <span className="font-mono text-[11px] text-slate-500 flex items-center gap-1">
                      <Clock className="w-3 h-3" /> {ev.timestamp}
                    </span>
                  </div>
                  <pre className="text-[11px] font-mono text-slate-300 bg-slate-950 rounded-lg p-2.5 overflow-x-auto">
                    {JSON.stringify(ev.raw, null, 2)}
                  </pre>
                </div>
              ))
            )}
          </div>
        </div>
      </div>
    </div>
  );
};
