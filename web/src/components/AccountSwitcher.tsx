import React, { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, Layers, Users } from 'lucide-react';
import type { AccountSummary, SessionInfo } from '../types';
import { getAccountDotClass } from './AccountBadge';

interface AccountSwitcherProps {
  accounts: AccountSummary[];
  sessions: SessionInfo[];
  scope: string; // 'all' | account_id
  onChangeScope: (scope: string) => void;
  onOpenManage: () => void;
}

export const AccountSwitcher: React.FC<AccountSwitcherProps> = ({
  accounts,
  sessions,
  scope,
  onChangeScope,
  onOpenManage,
}) => {
  const [open, setOpen] = useState(false);
  const boxRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const onDocClick = (e: MouseEvent) => {
      if (boxRef.current && !boxRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, []);

  const enabledAccounts = accounts.filter((a) => a.enabled);
  const selectedAcc = scope !== 'all' ? accounts.find((a) => a.id === scope) : undefined;
  const totalBalance = enabledAccounts.reduce((acc, item) => acc + (item.balance ?? 0), 0);
  const hasAnyBalance = enabledAccounts.some((a) => a.balance !== undefined);

  const countForAccount = (id: string) =>
    sessions.filter((s) => (s.account_id || 'default') === id).length;

  return (
    <div ref={boxRef} className="relative px-3 pt-3 pb-1">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/90 dark:bg-slate-950/70 hover:border-amber-500/40 transition-colors cursor-pointer text-left"
      >
        <div className="flex items-center gap-2 min-w-0">
          {selectedAcc ? (
            <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(selectedAcc.color)}`} />
          ) : (
            <Layers className="w-3.5 h-3.5 text-amber-500 shrink-0" />
          )}
          <div className="min-w-0">
            <div className="text-xs font-semibold text-slate-800 dark:text-slate-100 truncate">
              {selectedAcc ? selectedAcc.name : `全部账号 (${enabledAccounts.length || 1})`}
            </div>
            <div className="text-[10px] text-slate-500 dark:text-slate-400 truncate">
              {selectedAcc
                ? selectedAcc.email ||
                  (selectedAcc.balance !== undefined ? `${selectedAcc.balance.toFixed(1)} 单元` : '点击切换账号')
                : hasAnyBalance
                ? `总余额 ${totalBalance.toFixed(1)} 单元 · ${sessions.length} 台设备`
                : `${sessions.length} 台活跃设备`}
            </div>
          </div>
        </div>
        <ChevronDown className={`w-3.5 h-3.5 text-slate-400 shrink-0 transition-transform ${open ? 'rotate-180' : ''}`} />
      </button>

      {open && (
        <div className="absolute left-3 right-3 top-full mt-1 z-40 rounded-xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 shadow-xl overflow-hidden">
          <div className="p-1.5 max-h-64 overflow-y-auto space-y-0.5">
            <button
              type="button"
              onClick={() => {
                onChangeScope('all');
                setOpen(false);
              }}
              className={`w-full flex items-center justify-between px-2.5 py-2 rounded-lg text-xs cursor-pointer ${
                scope === 'all'
                  ? 'bg-amber-500/15 text-amber-600 dark:text-amber-300 font-semibold'
                  : 'text-slate-700 dark:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800'
              }`}
            >
              <span className="flex items-center gap-2 min-w-0">
                <Layers className="w-3.5 h-3.5 shrink-0" />
                <span className="truncate">全部启用账号 ({enabledAccounts.length || 1})</span>
              </span>
              <span className="flex items-center gap-1.5 shrink-0">
                <span className="text-[10px] text-slate-400">{sessions.length}</span>
                {scope === 'all' && <Check className="w-3.5 h-3.5" />}
              </span>
            </button>

            <div className="my-1 border-t border-slate-100 dark:border-slate-800" />

            {accounts.map((acc) => {
              const active = scope === acc.id;
              const devCount = countForAccount(acc.id);
              return (
                <button
                  key={acc.id}
                  type="button"
                  onClick={() => {
                    onChangeScope(acc.id);
                    setOpen(false);
                  }}
                  className={`w-full flex items-center justify-between gap-2 px-2.5 py-2 rounded-lg text-xs cursor-pointer text-left ${
                    active
                      ? 'bg-amber-500/15 text-amber-600 dark:text-amber-300 font-semibold'
                      : 'text-slate-700 dark:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800'
                  } ${!acc.enabled ? 'opacity-55' : ''}`}
                >
                  <div className="flex items-center gap-2 min-w-0">
                    <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(acc.color)}`} />
                    <div className="min-w-0">
                      <div className="truncate flex items-center gap-1">
                        <span className="truncate">{acc.name}</span>
                        {acc.is_default && (
                          <span className="text-[9px] px-1 py-0.2 rounded bg-slate-200 dark:bg-slate-700 text-slate-600 dark:text-slate-300">
                            默认
                          </span>
                        )}
                      </div>
                      <div className="text-[10px] text-slate-400 truncate">
                        {acc.email || (acc.enabled ? '未识别邮箱' : '已停用')}
                      </div>
                    </div>
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0">
                    {acc.balance !== undefined && (
                      <span className="text-[10px] font-mono text-amber-500">{acc.balance.toFixed(0)}u</span>
                    )}
                    {devCount > 0 && (
                      <span className="text-[10px] px-1.5 py-0.2 rounded-full bg-emerald-500/15 text-emerald-500 font-semibold">
                        {devCount}
                      </span>
                    )}
                    {active && <Check className="w-3.5 h-3.5" />}
                  </div>
                </button>
              );
            })}
          </div>
          <div className="border-t border-slate-100 dark:border-slate-800 p-1.5">
            <button
              type="button"
              onClick={() => {
                setOpen(false);
                onOpenManage();
              }}
              className="w-full flex items-center justify-center gap-1.5 py-1.5 rounded-lg text-xs font-medium text-amber-600 dark:text-amber-400 hover:bg-amber-500/10 cursor-pointer"
            >
              <Users className="w-3.5 h-3.5" />
              管理 / 添加 Colab 账号
            </button>
          </div>
        </div>
      )}
    </div>
  );
};
