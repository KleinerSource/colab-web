import React, { useState } from 'react';
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Cloud,
  Copy,
  Cpu,
  Edit3,
  Globe,
  HardDrive,
  KeyRound,
  Plus,
  RefreshCw,
  Server,
  ShieldAlert,
  Sparkles,
  Star,
  Trash2,
  Users,
} from 'lucide-react';
import { api } from '../api/client';
import type { AccountSummary, SessionInfo, WizardSource } from '../types';
import type { NavTab } from '../components/Layout';
import {
  formatEligibleHardwareSummary,
  getAccountDotClass,
  isAccountReadyForColab,
  isColabSession,
  SubscriptionTierBadge,
} from '../components/AccountBadge';
import { AddAccountModal } from '../components/AddAccountModal';
import { EditAccountModal } from '../components/EditAccountModal';
import { useToast } from '../components/Toast';
import { useConfirm } from '../components/ui/ConfirmDialog';
import { Modal } from '../components/ui/Modal';

interface AccountsPageProps {
  accounts: AccountSummary[];
  sessions: SessionInfo[];
  onRefreshAccounts: () => Promise<void>;
  onOpenCreateForAccount: (accountId?: string) => void;
  onOpenWizard: (source?: WizardSource) => void;
  onSelectScopeAndNavigate: (scope: string, tab: NavTab) => void;
}

interface IconActionButtonProps {
  label: string;
  onClick: () => void;
  disabled?: boolean;
  className?: string;
  tooltipAlign?: 'center' | 'right';
  children: React.ReactNode;
}

const IconActionButton: React.FC<IconActionButtonProps> = ({
  label,
  onClick,
  disabled,
  className = '',
  tooltipAlign = 'center',
  children,
}) => (
  <div className="relative group inline-flex">
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      aria-label={label}
      className={`inline-flex items-center justify-center w-7 h-7 rounded-lg border transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed ${className}`}
    >
      {children}
    </button>
    <span
      role="tooltip"
      className={`pointer-events-none absolute bottom-full mb-1.5 z-20 px-2 py-1 rounded-md text-[11px] font-medium whitespace-nowrap bg-slate-900 dark:bg-slate-700 text-white shadow-md opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 transition-opacity duration-150 ${
        tooltipAlign === 'right' ? 'right-0' : 'left-1/2 -translate-x-1/2'
      }`}
    >
      {label}
    </span>
  </div>
);

interface AccountErrorBadgeProps {
  error: string;
  unhealthy: boolean;
  onOpenDetail: () => void;
}

const AccountErrorBadge: React.FC<AccountErrorBadgeProps> = ({
  error,
  unhealthy,
  onOpenDetail,
}) => (
  <div className="relative group/err inline-flex">
    <button
      type="button"
      onClick={onOpenDetail}
      aria-label={unhealthy ? '需检查，点击查看错误详情' : '存在最近错误，点击查看详情'}
      className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-medium bg-rose-500/15 text-rose-500 dark:text-rose-400 border border-rose-500/30 hover:bg-rose-500/25 transition-colors cursor-pointer"
    >
      {unhealthy ? (
        <>
          <ShieldAlert className="w-3 h-3 shrink-0" />
          <span>需检查 · 详情</span>
        </>
      ) : (
        <>
          <AlertTriangle className="w-3 h-3 shrink-0" />
          <span>最近异常</span>
        </>
      )}
    </button>
    <div
      role="tooltip"
      className="pointer-events-none absolute top-full left-0 mt-1.5 z-30 w-80 max-w-[calc(100vw-3rem)] rounded-xl border border-rose-500/35 bg-slate-950/95 text-slate-100 p-3 shadow-xl opacity-0 group-hover/err:opacity-100 group-focus-within/err:opacity-100 transition-opacity duration-150"
    >
      <div className="flex items-center justify-between gap-2 mb-1.5 text-[11px]">
        <span className="inline-flex items-center gap-1 font-semibold text-rose-400">
          <AlertTriangle className="w-3.5 h-3.5 shrink-0" /> 诊断异常摘要
        </span>
        <span className="text-[10px] text-slate-400">点击查看全文</span>
      </div>
      <p className="text-[11px] font-mono leading-relaxed text-rose-200/95 break-all line-clamp-4">
        {error}
      </p>
    </div>
  </div>
);

export const AccountsPage: React.FC<AccountsPageProps> = ({
  accounts,
  sessions,
  onRefreshAccounts,
  onOpenCreateForAccount,
  onOpenWizard,
  onSelectScopeAndNavigate,
}) => {
  const { pushToast } = useToast();
  const confirm = useConfirm();
  const [addOpen, setAddOpen] = useState(false);
  const [reauthTarget, setReauthTarget] = useState<AccountSummary | null>(null);
  const [editTarget, setEditTarget] = useState<AccountSummary | null>(null);
  const [errorAccountId, setErrorAccountId] = useState<string | null>(null);
  const [busyId, setBusyId] = useState('');

  const errorAccount = errorAccountId ? accounts.find((a) => a.id === errorAccountId) || null : null;

  const handleCopyError = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      pushToast({ type: 'success', title: '已复制错误信息' });
    } catch {
      pushToast({ type: 'error', title: '复制失败，请手动选中复制' });
    }
  };

  const enabledAccounts = accounts.filter((a) => a.enabled);
  const readyAccounts = accounts.filter(isAccountReadyForColab);
  const healthyCount = enabledAccounts.filter((a) => a.healthy === true).length;
  const totalBalance = enabledAccounts.reduce((acc, a) => acc + (a.balance ?? 0), 0);
  const totalRate = enabledAccounts.reduce((acc, a) => acc + (a.usage_rate_hourly ?? 0), 0);
  const colabSessions = sessions.filter(isColabSession);

  const countSessions = (accId: string) =>
    colabSessions.filter((s) => (s.account_id || 'default') === accId).length;

  const handleSetDefault = async (acc: AccountSummary) => {
    setBusyId(`def:${acc.id}`);
    try {
      await api.setDefaultAccount(acc.id);
      pushToast({ type: 'success', title: `已将 "${acc.name}" 设为默认账号` });
      await onRefreshAccounts();
    } catch (err) {
      pushToast({ type: 'error', title: '设置默认失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyId('');
    }
  };

  const handleRefreshOne = async (acc: AccountSummary) => {
    setBusyId(`ref:${acc.id}`);
    try {
      await api.refreshAccount(acc.id);
      pushToast({ type: 'success', title: `已刷新 "${acc.name}" 诊断与配额` });
      await onRefreshAccounts();
    } catch (err) {
      pushToast({ type: 'error', title: '刷新失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyId('');
    }
  };

  const handleDelete = async (acc: AccountSummary) => {
    const ok = await confirm({
      title: `删除账号 "${acc.name}"？`,
      description:
        '这将断开该账号的 SSH 隧道并清理其本地托管凭据与 sessions.json（不会影响云端 Google 账号本身）。',
      confirmLabel: '确认删除',
      tone: 'danger',
    });
    if (!ok) return;
    setBusyId(`del:${acc.id}`);
    try {
      await api.deleteAccount(acc.id);
      pushToast({ type: 'success', title: `已移除账号 "${acc.name}"` });
      await onRefreshAccounts();
    } catch (err) {
      pushToast({ type: 'error', title: '删除失败', detail: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusyId('');
    }
  };

  return (
    <div className="w-full space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-bold flex items-center gap-2">
            <Users className="w-5 h-5 text-amber-500" />
            Colab 多账户管理中心
          </h2>
          <p className="text-xs text-slate-500 dark:text-slate-400">
            先在此登录并授权 Google 账号，再为账号创建 Colab 设备即可成为可用的算力节点
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {readyAccounts.length > 0 && (
            <button
              type="button"
              onClick={() => onOpenCreateForAccount()}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl border border-emerald-500/40 bg-emerald-500/15 text-emerald-500 hover:bg-emerald-500/25 text-xs font-semibold cursor-pointer"
            >
              <Cloud className="w-4 h-4" />
              创建 Colab 设备
            </button>
          )}
          <button
            type="button"
            onClick={() => {
              setReauthTarget(null);
              setAddOpen(true);
            }}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 text-slate-950 text-xs font-semibold shadow-sm cursor-pointer"
          >
            <Plus className="w-4 h-4" />
            添加 Google 账号
          </button>
        </div>
      </div>

      {readyAccounts.length > 0 && colabSessions.length === 0 && (
        <div className="rounded-2xl border border-emerald-500/35 bg-emerald-500/10 p-4 flex flex-wrap items-center justify-between gap-3">
          <div className="space-y-0.5">
            <div className="text-sm font-semibold text-emerald-600 dark:text-emerald-300 flex items-center gap-1.5">
              <CheckCircle2 className="w-4 h-4" /> Google 账号已就绪 — 下一步请创建 Colab 设备
            </div>
            <div className="text-xs text-slate-600 dark:text-slate-300">
              账号授权完成后还不是算力节点；创建一台 Colab GPU/TPU 设备后即可在「算力节点」和「Jasna 工作室」中使用。
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={() => onOpenCreateForAccount(readyAccounts[0]?.id)}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-slate-950 text-xs font-bold cursor-pointer"
            >
              <Plus className="w-4 h-4" /> 立即创建 Colab 设备
            </button>
            <button
              type="button"
              onClick={() => onOpenWizard('colab')}
              className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer"
            >
              <Sparkles className="w-3.5 h-3.5 text-amber-500" /> 用向导创建
            </button>
          </div>
        </div>
      )}

      {/* Aggregate summary */}
      <div className="grid grid-cols-2 lg:grid-cols-4 gap-4">
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4">
          <div className="text-xs text-slate-500">已配置账号</div>
          <div className="mt-1.5 text-2xl font-bold">{accounts.length}</div>
          <div className="mt-1 text-[11px] text-slate-400">
            启用 {enabledAccounts.length} · 授权健康 {healthyCount}
          </div>
        </div>
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4">
          <div className="text-xs text-slate-500">总计算单元余额</div>
          <div className="mt-1.5 text-2xl font-bold text-amber-500">{totalBalance.toFixed(2)}</div>
          <div className="mt-1 text-[11px] text-slate-400">所有启用账号余额合计</div>
        </div>
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4">
          <div className="text-xs text-slate-500">总消耗速率</div>
          <div className="mt-1.5 text-2xl font-bold">{totalRate.toFixed(2)}/hr</div>
          <div className="mt-1 text-[11px] text-slate-400">实时跨账号汇总速率</div>
        </div>
        <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70 p-4">
          <div className="text-xs text-slate-500">Colab 活跃设备</div>
          <div className="mt-1.5 text-2xl font-bold text-emerald-500">{colabSessions.length}</div>
          <div className="mt-1 text-[11px] text-slate-400">跨账号同屏并发可控</div>
        </div>
      </div>

      {/* Account Cards */}
      <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
        {accounts.map((acc) => {
          const devCount = countSessions(acc.id);
          const hasProxyOverride = Boolean(acc.http_proxy || acc.https_proxy);
          const hasDriveOverride = Boolean(acc.jasna_override || acc.rclone_config_set);
          return (
            <div
              key={acc.id}
              className={`rounded-2xl border p-5 flex flex-col transition-colors ${
                acc.enabled
                  ? 'border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900/70'
                  : 'border-slate-200/70 dark:border-slate-800/60 bg-slate-100/70 dark:bg-slate-900/35 opacity-75'
              }`}
            >
              <div className="space-y-4 flex-1">
                <div className="flex items-start justify-between gap-3">
                  <div className="flex items-start gap-3 min-w-0">
                    <span className={`w-3 h-3 rounded-full mt-1.5 shrink-0 ${getAccountDotClass(acc.color)}`} />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-base font-bold truncate">{acc.name}</span>
                        <SubscriptionTierBadge tier={acc.subscription_tier} source={acc.subscription_tier_source} />
                        {acc.is_default && (
                          <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-semibold bg-amber-500/15 text-amber-500 border border-amber-500/30">
                            <Star className="w-2.5 h-2.5 fill-current" /> 默认
                          </span>
                        )}
                        {!acc.enabled && (
                          <span className="px-2 py-0.5 rounded-full text-[10px] font-semibold bg-slate-500/20 text-slate-400">
                            已停用
                          </span>
                        )}
                        {acc.healthy === true && (
                          <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-medium bg-emerald-500/15 text-emerald-500">
                            <CheckCircle2 className="w-3 h-3" /> 正常
                          </span>
                        )}
                        {acc.healthy === false && (
                          acc.last_error ? (
                            <AccountErrorBadge
                              error={acc.last_error}
                              unhealthy
                              onOpenDetail={() => setErrorAccountId(acc.id)}
                            />
                          ) : (
                            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[10px] font-medium bg-rose-500/15 text-rose-400">
                              <ShieldAlert className="w-3 h-3" /> 需检查
                            </span>
                          )
                        )}
                        {acc.healthy !== false && acc.last_error && (
                          <AccountErrorBadge
                            error={acc.last_error}
                            unhealthy={false}
                            onOpenDetail={() => setErrorAccountId(acc.id)}
                          />
                        )}
                      </div>
                      <div className="text-xs text-slate-500 dark:text-slate-400 truncate mt-0.5">
                        {acc.email || '未识别邮箱（点击刷新诊断获取）'}
                      </div>
                      <div className="text-[11px] text-slate-400 font-mono mt-0.5">
                        {acc.id} ·{' '}
                        {acc.auth_type === 'system_default'
                          ? `系统默认 (${acc.effective_auth_mode})`
                          : acc.auth_type === 'oauth_managed'
                          ? 'OAuth2 独立托管'
                          : 'ADC 凭据文件'}
                      </div>
                    </div>
                  </div>

                  <div className="text-right shrink-0">
                    <div className={`text-lg font-bold font-mono ${acc.low_balance_alert ? 'text-rose-400' : 'text-amber-500'}`}>
                      {acc.balance !== undefined ? `${acc.balance.toFixed(2)}` : '--'}
                    </div>
                    <div className="text-[11px] text-slate-400">
                      {acc.usage_rate_hourly !== undefined ? `${acc.usage_rate_hourly.toFixed(2)}/hr` : '计算单元'}
                    </div>
                  </div>
                </div>

                {/* Meta badges */}
                <div className="flex flex-wrap items-center gap-2 text-[11px]">
                  <span className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300">
                    <Server className="w-3 h-3 text-emerald-500" />
                    活跃设备: <strong>{devCount}</strong>
                  </span>
                  <span className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-slate-100 dark:bg-slate-800/80 text-slate-600 dark:text-slate-300">
                    <Activity className="w-3 h-3 text-amber-500" />
                    预警线: {acc.effective_alert_low_balance}
                  </span>
                  {hasProxyOverride && (
                    <span className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-sky-500/15 text-sky-400">
                      <Globe className="w-3 h-3" /> 独立代理
                    </span>
                  )}
                  {hasDriveOverride && (
                    <span className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-emerald-500/15 text-emerald-400">
                      <HardDrive className="w-3 h-3" /> 独立 Drive
                    </span>
                  )}
                  {((acc.eligible_gpus && acc.eligible_gpus.length > 0) ||
                    (acc.eligible_tpus && acc.eligible_tpus.length > 0)) && (
                    <span
                      title={[
                        formatEligibleHardwareSummary(acc.eligible_gpus, acc.eligible_tpus),
                        acc.ineligible_gpus?.length ? `受限 GPU: ${acc.ineligible_gpus.join(' · ')}` : '',
                        acc.ineligible_tpus?.length ? `受限 TPU: ${acc.ineligible_tpus.join(' · ')}` : '',
                      ]
                        .filter(Boolean)
                        .join(' | ')}
                      className="inline-flex items-center gap-1 px-2 py-1 rounded-lg bg-violet-500/10 text-violet-600 dark:text-violet-300 border border-violet-500/20 font-mono text-[10px]"
                    >
                      <Cpu className="w-3 h-3 shrink-0" />
                      <span className="truncate max-w-[260px]">
                        {formatEligibleHardwareSummary(acc.eligible_gpus, acc.eligible_tpus)}
                      </span>
                    </span>
                  )}
                </div>

                {acc.notes && <div className="text-xs text-slate-500 dark:text-slate-400">备注：{acc.notes}</div>}
              </div>

              {/* Actions */}
              <div className="mt-4 pt-3 border-t border-slate-100 dark:border-slate-800/80 flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5">
                  {acc.enabled && (
                    <button
                      type="button"
                      onClick={() => onOpenCreateForAccount(acc.id)}
                      className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg text-xs font-semibold whitespace-nowrap bg-amber-500/15 text-amber-600 dark:text-amber-500 hover:bg-amber-500/25 transition-colors cursor-pointer"
                    >
                      <Plus className="w-3.5 h-3.5" /> 创建设备
                    </button>
                  )}

                  <button
                    type="button"
                    onClick={() => onSelectScopeAndNavigate(acc.id, 'devices')}
                    title={`查看 "${acc.name}" 下的设备 (${devCount})`}
                    className="inline-flex items-center gap-1 h-7 px-2.5 rounded-lg text-xs font-medium whitespace-nowrap bg-emerald-500/15 text-emerald-600 dark:text-emerald-500 hover:bg-emerald-500/25 transition-colors cursor-pointer"
                  >
                    <Server className="w-3.5 h-3.5" /> 设备 ({devCount})
                  </button>
                </div>

                <div className="flex items-center gap-1 ml-auto">
                  <IconActionButton
                    label="刷新诊断"
                    onClick={() => void handleRefreshOne(acc)}
                    disabled={busyId === `ref:${acc.id}`}
                    className="border-slate-200 dark:border-slate-700/80 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800"
                  >
                    <RefreshCw className={`w-3.5 h-3.5 ${busyId === `ref:${acc.id}` ? 'animate-spin' : ''}`} />
                  </IconActionButton>

                  {!acc.is_default && acc.enabled && (
                    <IconActionButton
                      label="设为默认"
                      onClick={() => void handleSetDefault(acc)}
                      disabled={busyId === `def:${acc.id}`}
                      className="border-slate-200 dark:border-slate-700/80 text-amber-500 hover:bg-amber-500/10 hover:border-amber-500/35"
                    >
                      <Star className="w-3.5 h-3.5" />
                    </IconActionButton>
                  )}

                  {acc.auth_type !== 'system_default' && (
                    <IconActionButton
                      label="重新授权"
                      onClick={() => {
                        setReauthTarget(acc);
                        setAddOpen(true);
                      }}
                      className={`border-sky-500/30 text-sky-500 dark:text-sky-400 hover:bg-sky-500/15 ${
                        acc.healthy === false ? 'bg-sky-500/10' : ''
                      }`}
                    >
                      <KeyRound className="w-3.5 h-3.5" />
                    </IconActionButton>
                  )}

                  <IconActionButton
                    label="编辑账号"
                    onClick={() => setEditTarget(acc)}
                    className="border-slate-200 dark:border-slate-700/80 text-slate-600 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800"
                  >
                    <Edit3 className="w-3.5 h-3.5" />
                  </IconActionButton>

                  {accounts.length > 1 && (
                    <>
                      <span className="h-3.5 w-px bg-slate-200 dark:bg-slate-800 mx-0.5" aria-hidden="true" />
                      <IconActionButton
                        label="删除账号"
                        onClick={() => void handleDelete(acc)}
                        disabled={busyId === `del:${acc.id}`}
                        tooltipAlign="right"
                        className="border-rose-500/30 text-rose-500 dark:text-rose-400 hover:bg-rose-500/15"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </IconActionButton>
                    </>
                  )}
                </div>
              </div>
            </div>
          );
        })}
      </div>

      <AddAccountModal
        open={addOpen}
        reauthAccount={reauthTarget}
        onClose={() => {
          setAddOpen(false);
          setReauthTarget(null);
        }}
        onSaved={() => void onRefreshAccounts()}
      />

      <EditAccountModal
        account={editTarget}
        onClose={() => setEditTarget(null)}
        onSaved={() => void onRefreshAccounts()}
      />

      <Modal
        open={Boolean(errorAccount?.last_error)}
        onClose={() => setErrorAccountId(null)}
        maxWidth="lg"
        title="账号诊断错误详情"
        subtitle={
          errorAccount
            ? `${errorAccount.name}${errorAccount.email ? ` · ${errorAccount.email}` : ''}`
            : undefined
        }
        icon={<AlertTriangle className="w-5 h-5 text-rose-500 dark:text-rose-400" />}
        footer={
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => errorAccount?.last_error && void handleCopyError(errorAccount.last_error)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <Copy className="w-3.5 h-3.5" /> 复制错误信息
              </button>
              {errorAccount && (
                <button
                  type="button"
                  onClick={() => void handleRefreshOne(errorAccount)}
                  disabled={busyId === `ref:${errorAccount.id}`}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium border border-amber-500/35 bg-amber-500/10 text-amber-600 dark:text-amber-400 hover:bg-amber-500/20 disabled:opacity-50 cursor-pointer"
                >
                  <RefreshCw className={`w-3.5 h-3.5 ${busyId === `ref:${errorAccount.id}` ? 'animate-spin' : ''}`} />
                  重新刷新诊断
                </button>
              )}
            </div>
            <button
              type="button"
              onClick={() => setErrorAccountId(null)}
              className="px-3.5 py-1.5 rounded-lg text-xs font-medium bg-slate-200 dark:bg-slate-800 hover:bg-slate-300 dark:hover:bg-slate-700 cursor-pointer"
            >
              关闭
            </button>
          </div>
        }
      >
        <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 p-3.5 max-h-[50vh] overflow-y-auto">
          <pre className="text-xs font-mono leading-relaxed text-rose-700 dark:text-rose-200 whitespace-pre-wrap break-all select-all">
            {errorAccount?.last_error}
          </pre>
        </div>
      </Modal>
    </div>
  );
};
