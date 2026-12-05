import React, { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, Cpu, Layers, Server, Users } from 'lucide-react';
import type { AccountSummary, SessionInfo } from '../types';
import { getAccountDotClass, SubscriptionTierBadge } from './AccountBadge';

interface AccountSwitcherProps {
  accounts: AccountSummary[];
  sessions: SessionInfo[];
  scope: string; // 'all' | 'provider:local' | 'provider:ssh' | 'provider:colab' | account_id
  colabEnabled?: boolean;
  onChangeScope: (scope: string) => void;
  onOpenManage: () => void;
  onOpenNodes?: () => void;
}

export const AccountSwitcher: React.FC<AccountSwitcherProps> = ({
  accounts,
  sessions,
  scope,
  colabEnabled = false,
  onChangeScope,
  onOpenManage,
  onOpenNodes,
}) => {
  const [open, setOpen] = useState(false);
  const boxRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const onDocClick = (e: MouseEvent) => {
      if (boxRef.current && !boxRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onDocClick);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  const enabledAccounts = accounts.filter((a) => a.enabled);
  const isProviderScope = scope.startsWith('provider:');
  const selectedAcc = scope !== 'all' && !isProviderScope ? accounts.find((a) => a.id === scope) : undefined;
  const localCount = sessions.filter((s) => s.provider === 'local').length;
  const sshCount = sessions.filter((s) => s.provider === 'ssh').length;
  const colabCount = sessions.filter((s) => !s.provider || s.provider === 'colab').length;

  const countForAccount = (id: string) =>
    sessions.filter((s) => (!s.provider || s.provider === 'colab') && (s.account_id || 'default') === id).length;

  const currentLabel = (() => {
    if (scope === 'provider:local') return '仅本机 GPU 节点';
    if (scope === 'provider:ssh') return '私有 SSH 服务器';
    if (scope === 'provider:colab') return 'Google Colab 节点';
    if (selectedAcc) return selectedAcc.name;
    return `全部算力节点 (${sessions.length})`;
  })();

  const currentSubLabel = (() => {
    if (scope === 'provider:local') return `${localCount} 个本机节点`;
    if (scope === 'provider:ssh') return `${sshCount} 台私有服务器`;
    if (scope === 'provider:colab') return `${colabCount} 台 Colab 设备`;
    if (selectedAcc) {
      return (
        selectedAcc.email ||
        (selectedAcc.balance !== undefined ? `${selectedAcc.balance.toFixed(1)} 单元` : '点击切换节点视图')
      );
    }
    const parts: string[] = [];
    if (localCount > 0) parts.push(`本机 ${localCount}`);
    if (sshCount > 0) parts.push(`SSH ${sshCount}`);
    if (colabCount > 0) parts.push(`Colab ${colabCount}`);
    return parts.length > 0 ? parts.join(' / ') : '暂无活跃算力节点';
  })();

  return (
    <div ref={boxRef} className="relative px-3 pt-3 pb-1">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="w-full flex items-center justify-between gap-2 px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/90 dark:bg-slate-950/70 hover:border-amber-500/40 transition-colors cursor-pointer text-left"
      >
        <div className="flex items-center gap-2 min-w-0">
          {selectedAcc ? (
            <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(selectedAcc.color)}`} />
          ) : scope === 'provider:local' ? (
            <Cpu className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
          ) : scope === 'provider:ssh' ? (
            <Server className="w-3.5 h-3.5 text-sky-500 shrink-0" />
          ) : (
            <Layers className="w-3.5 h-3.5 text-amber-500 shrink-0" />
          )}
          <div className="min-w-0">
            <div className="text-xs font-semibold text-slate-800 dark:text-slate-100 truncate">
              {currentLabel}
            </div>
            <div className="text-[10px] text-slate-500 dark:text-slate-400 truncate">
              {currentSubLabel}
            </div>
          </div>
        </div>
        <ChevronDown className={`w-3.5 h-3.5 text-slate-400 shrink-0 transition-transform ${open ? 'rotate-180' : ''}`} />
      </button>

      {open && (
        <div className="absolute left-3 right-3 top-full mt-1 z-40 rounded-xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 shadow-xl overflow-hidden">
          <div className="p-1.5 max-h-72 overflow-y-auto space-y-0.5">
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
                <span className="truncate">全部算力节点</span>
              </span>
              <span className="flex items-center gap-1.5 shrink-0">
                <span className="text-[10px] text-slate-400">{sessions.length}</span>
                {scope === 'all' && <Check className="w-3.5 h-3.5" />}
              </span>
            </button>

            {(localCount > 0 || scope === 'provider:local') && (
              <button
                type="button"
                onClick={() => {
                  onChangeScope('provider:local');
                  setOpen(false);
                }}
                className={`w-full flex items-center justify-between px-2.5 py-2 rounded-lg text-xs cursor-pointer ${
                  scope === 'provider:local'
                    ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-300 font-semibold'
                    : 'text-slate-700 dark:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800'
                }`}
              >
                <span className="flex items-center gap-2 min-w-0">
                  <Cpu className="w-3.5 h-3.5 text-emerald-500 shrink-0" />
                  <span className="truncate">本机 Linux GPU</span>
                </span>
                <span className="flex items-center gap-1.5 shrink-0">
                  <span className="text-[10px] text-slate-400">{localCount}</span>
                  {scope === 'provider:local' && <Check className="w-3.5 h-3.5" />}
                </span>
              </button>
            )}

            {(sshCount > 0 || scope === 'provider:ssh') && (
              <button
                type="button"
                onClick={() => {
                  onChangeScope('provider:ssh');
                  setOpen(false);
                }}
                className={`w-full flex items-center justify-between px-2.5 py-2 rounded-lg text-xs cursor-pointer ${
                  scope === 'provider:ssh'
                    ? 'bg-sky-500/15 text-sky-600 dark:text-sky-300 font-semibold'
                    : 'text-slate-700 dark:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800'
                }`}
              >
                <span className="flex items-center gap-2 min-w-0">
                  <Server className="w-3.5 h-3.5 text-sky-500 shrink-0" />
                  <span className="truncate">私有 SSH 服务器</span>
                </span>
                <span className="flex items-center gap-1.5 shrink-0">
                  <span className="text-[10px] text-slate-400">{sshCount}</span>
                  {scope === 'provider:ssh' && <Check className="w-3.5 h-3.5" />}
                </span>
              </button>
            )}

            {colabEnabled && (
              <>
                <div className="my-1 border-t border-slate-100 dark:border-slate-800" />
                <div className="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-slate-400">
                  Colab 账号 ({enabledAccounts.length})
                </div>
                <button
                  type="button"
                  onClick={() => {
                    onChangeScope('provider:colab');
                    setOpen(false);
                  }}
                  className={`w-full flex items-center justify-between px-2.5 py-1.5 rounded-lg text-xs cursor-pointer ${
                    scope === 'provider:colab'
                      ? 'bg-amber-500/15 text-amber-600 dark:text-amber-300 font-semibold'
                      : 'text-slate-700 dark:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800'
                  }`}
                >
                  <span className="truncate">全部 Colab 设备</span>
                  <span className="flex items-center gap-1.5 shrink-0">
                    <span className="text-[10px] text-slate-400">{colabCount}</span>
                    {scope === 'provider:colab' && <Check className="w-3.5 h-3.5" />}
                  </span>
                </button>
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
                      <div className="flex items-center gap-2 min-w-0 flex-1">
                        <span className={`w-2 h-2 rounded-full shrink-0 ${getAccountDotClass(acc.color)}`} />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1 min-w-0">
                            <span className="truncate">{acc.name}</span>
                            <SubscriptionTierBadge tier={acc.subscription_tier} source={acc.subscription_tier_source} iconOnly />
                            {acc.is_default && (
                              <span className="text-[9px] px-1 py-0.5 rounded bg-slate-200 dark:bg-slate-700 text-slate-600 dark:text-slate-300 shrink-0">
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
                          <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-emerald-500/15 text-emerald-500 font-semibold">
                            {devCount}
                          </span>
                        )}
                        {active && <Check className="w-3.5 h-3.5" />}
                      </div>
                    </button>
                  );
                })}
              </>
            )}
          </div>
          {(onOpenNodes || colabEnabled) && (
            <div className="border-t border-slate-100 dark:border-slate-800 p-1.5 flex flex-col gap-1">
              {onOpenNodes && (
                <button
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    onOpenNodes();
                  }}
                  className="w-full flex items-center justify-center gap-1.5 py-1.5 rounded-lg text-xs font-medium text-sky-600 dark:text-sky-400 hover:bg-sky-500/10 cursor-pointer"
                >
                  <Server className="w-3.5 h-3.5" />
                  管理算力节点
                </button>
              )}
              {colabEnabled && (
                <button
                  type="button"
                  onClick={() => {
                    setOpen(false);
                    onOpenManage();
                  }}
                  className="w-full flex items-center justify-center gap-1.5 py-1.5 rounded-lg text-xs font-medium text-amber-600 dark:text-amber-400 hover:bg-amber-500/10 cursor-pointer"
                >
                  <Users className="w-3.5 h-3.5" />
                  管理 Colab 账号
                </button>
              )}
            </div>
          )}
        </div>
      )}
    </div>
  );
};
