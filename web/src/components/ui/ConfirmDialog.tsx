import React, { createContext, useCallback, useContext, useRef, useState } from 'react';
import { AlertTriangle, Info, ShieldAlert } from 'lucide-react';
import { Modal } from './Modal';

export interface ConfirmOptions {
  title: string;
  description?: React.ReactNode;
  confirmLabel?: string;
  cancelLabel?: string;
  tone?: 'danger' | 'warning' | 'primary';
}

type ConfirmFn = (options: ConfirmOptions) => Promise<boolean>;

const ConfirmContext = createContext<ConfirmFn>(async () => false);

export function useConfirm(): ConfirmFn {
  return useContext(ConfirmContext);
}

interface PendingConfirm {
  options: ConfirmOptions;
  resolve: (value: boolean) => void;
}

export const ConfirmProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [pending, setPending] = useState<PendingConfirm | null>(null);
  const resolverRef = useRef<((value: boolean) => void) | null>(null);

  const confirm = useCallback<ConfirmFn>((options) => {
    return new Promise<boolean>((resolve) => {
      if (resolverRef.current) {
        resolverRef.current(false);
      }
      resolverRef.current = resolve;
      setPending({ options, resolve });
    });
  }, []);

  const settle = (accepted: boolean) => {
    const resolve = resolverRef.current;
    resolverRef.current = null;
    setPending(null);
    resolve?.(accepted);
  };

  const tone = pending?.options.tone ?? 'warning';

  const icon =
    tone === 'danger' ? (
      <ShieldAlert className="w-5 h-5 text-rose-500" />
    ) : tone === 'warning' ? (
      <AlertTriangle className="w-5 h-5 text-amber-500" />
    ) : (
      <Info className="w-5 h-5 text-sky-500" />
    );

  const confirmBtnCls =
    tone === 'danger'
      ? 'bg-rose-600 hover:bg-rose-500 text-white'
      : tone === 'warning'
      ? 'bg-amber-500 hover:bg-amber-400 text-slate-950'
      : 'bg-emerald-500 hover:bg-emerald-400 text-slate-950';

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <Modal
        open={pending !== null}
        onClose={() => settle(false)}
        title={pending?.options.title || '请确认操作'}
        icon={icon}
        maxWidth="md"
        zIndexClass="z-[80]"
        footer={
          <div className="flex items-center justify-end gap-2">
            <button
              type="button"
              onClick={() => settle(false)}
              className="px-4 py-2 rounded-xl border border-slate-300 dark:border-slate-700 text-xs font-medium text-slate-700 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
            >
              {pending?.options.cancelLabel || '取消'}
            </button>
            <button
              type="button"
              autoFocus
              onClick={() => settle(true)}
              className={`px-4 py-2 rounded-xl text-xs font-semibold cursor-pointer ${confirmBtnCls}`}
            >
              {pending?.options.confirmLabel || '确认继续'}
            </button>
          </div>
        }
      >
        {pending?.options.description ? (
          <div className="text-xs leading-relaxed text-slate-600 dark:text-slate-300 whitespace-pre-wrap">
            {pending.options.description}
          </div>
        ) : (
          <div className="text-xs text-slate-500 dark:text-slate-400">请确认是否执行此操作。</div>
        )}
      </Modal>
    </ConfirmContext.Provider>
  );
};
