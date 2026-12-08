import React, { createContext, useCallback, useContext, useState } from 'react';
import { AlertCircle, AlertTriangle, CheckCircle2, Info, X } from 'lucide-react';

export interface ToastItem {
  id: string;
  type: 'success' | 'error' | 'warning' | 'info';
  title: string;
  detail?: string;
  actionLabel?: string;
  onAction?: () => void;
}

interface ToastContextValue {
  pushToast: (item: Omit<ToastItem, 'id'>) => void;
}

const ToastContext = createContext<ToastContextValue>({
  pushToast: () => {},
});

export function useToast() {
  return useContext(ToastContext);
}

export const ToastProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [items, setItems] = useState<ToastItem[]>([]);

  const pushToast = useCallback((item: Omit<ToastItem, 'id'>) => {
    const id = Math.random().toString(36).slice(2, 9);
    const duration = item.type === 'error' ? 6500 : 4800;
    setItems((prev) => [...prev.slice(-4), { ...item, id }]);
    setTimeout(() => {
      setItems((prev) => prev.filter((x) => x.id !== id));
    }, duration);
  }, []);

  const dismiss = (id: string) => {
    setItems((prev) => prev.filter((x) => x.id !== id));
  };

  return (
    <ToastContext.Provider value={{ pushToast }}>
      {children}
      <div className="fixed bottom-16 lg:bottom-4 right-4 z-[90] flex flex-col gap-2 max-w-sm w-full pointer-events-none px-4 sm:px-0">
        {items.map((item) => (
          <div
            key={item.id}
            className={`pointer-events-auto rounded-xl border p-3.5 shadow-xl flex items-start gap-3 transition-all ${
              item.type === 'error'
                ? 'bg-rose-50/95 dark:bg-rose-950/95 border-rose-300 dark:border-rose-700/60 text-rose-950 dark:text-rose-100'
                : item.type === 'warning'
                ? 'bg-amber-50/95 dark:bg-amber-950/95 border-amber-300 dark:border-amber-700/60 text-amber-950 dark:text-amber-100'
                : item.type === 'success'
                ? 'bg-emerald-50/95 dark:bg-emerald-950/95 border-emerald-300 dark:border-emerald-700/60 text-emerald-950 dark:text-emerald-100'
                : 'bg-white/95 dark:bg-slate-900/95 border-slate-200 dark:border-slate-700 text-slate-900 dark:text-slate-100'
            }`}
          >
            {item.type === 'error' && <AlertCircle className="w-5 h-5 text-rose-500 dark:text-rose-400 shrink-0 mt-0.5" />}
            {item.type === 'warning' && <AlertTriangle className="w-5 h-5 text-amber-500 dark:text-amber-400 shrink-0 mt-0.5" />}
            {item.type === 'success' && <CheckCircle2 className="w-5 h-5 text-emerald-500 dark:text-emerald-400 shrink-0 mt-0.5" />}
            {item.type === 'info' && <Info className="w-5 h-5 text-sky-500 dark:text-sky-400 shrink-0 mt-0.5" />}
            <div className="flex-1 min-w-0">
              <div className="text-sm font-medium">{item.title}</div>
              {item.detail && (
                <div className="text-xs opacity-90 mt-0.5 break-words whitespace-pre-line">
                  {item.detail.split(/\r?\n/).map((line, idx, arr) => (
                    <span
                      key={idx}
                      className={line.includes('仅保留本地') ? 'text-rose-600 dark:text-rose-400 font-semibold' : undefined}
                    >
                      {line}
                      {idx < arr.length - 1 ? '\n' : ''}
                    </span>
                  ))}
                </div>
              )}
              {item.actionLabel && item.onAction && (
                <button
                  type="button"
                  onClick={() => {
                    item.onAction?.();
                    dismiss(item.id);
                  }}
                  className="mt-1.5 inline-flex items-center gap-1 text-[11px] font-semibold underline underline-offset-2 opacity-90 hover:opacity-100 cursor-pointer"
                >
                  {item.actionLabel}
                </button>
              )}
            </div>
            <button
              type="button"
              onClick={() => dismiss(item.id)}
              aria-label="关闭通知"
              className="opacity-60 hover:opacity-100 p-0.5 cursor-pointer"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
};
