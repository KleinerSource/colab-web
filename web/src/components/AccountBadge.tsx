import React from 'react';
import { Cloud, Crown, Monitor, Server, Sparkles, User, Zap } from 'lucide-react';
import type { AccountColor, AccountSummary, SessionInfo } from '../types';

export const ACCOUNT_COLOR_OPTIONS: { id: AccountColor; label: string; dotClass: string }[] = [
  { id: 'amber', label: '琥珀金', dotClass: 'bg-amber-400' },
  { id: 'sky', label: '晴空蓝', dotClass: 'bg-sky-400' },
  { id: 'emerald', label: '翡翠绿', dotClass: 'bg-emerald-400' },
  { id: 'violet', label: '紫罗兰', dotClass: 'bg-violet-400' },
  { id: 'rose', label: '玫瑰红', dotClass: 'bg-rose-400' },
  { id: 'cyan', label: '青碧色', dotClass: 'bg-cyan-400' },
  { id: 'indigo', label: '靛青蓝', dotClass: 'bg-indigo-400' },
  { id: 'orange', label: '活力橙', dotClass: 'bg-orange-400' },
];

interface AccountColorPickerProps {
  value?: string;
  onChange: (color: AccountColor) => void;
  className?: string;
}

export const AccountColorPicker: React.FC<AccountColorPickerProps> = ({ value, onChange, className }) => {
  const activeColor = value || 'amber';
  return (
    <div className={`flex flex-wrap items-center gap-2 pt-1.5 ${className || ''}`}>
      {ACCOUNT_COLOR_OPTIONS.map((c) => {
        const selected = activeColor === c.id;
        return (
          <button
            key={c.id}
            type="button"
            title={c.label}
            aria-label={c.label}
            aria-pressed={selected}
            onClick={() => onChange(c.id)}
            className={`w-6 h-6 rounded-full ${c.dotClass} cursor-pointer transition-transform ${
              selected
                ? 'ring-2 ring-offset-2 ring-amber-500 dark:ring-offset-slate-900 scale-110'
                : 'opacity-70 hover:opacity-100'
            }`}
          />
        );
      })}
    </div>
  );
};

const BADGE_STYLES: Record<string, string> = {
  amber: 'bg-amber-500/15 text-amber-600 dark:text-amber-300 border-amber-500/30',
  sky: 'bg-sky-500/15 text-sky-600 dark:text-sky-300 border-sky-500/30',
  emerald: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-300 border-emerald-500/30',
  violet: 'bg-violet-500/15 text-violet-600 dark:text-violet-300 border-violet-500/30',
  rose: 'bg-rose-500/15 text-rose-600 dark:text-rose-300 border-rose-500/30',
  cyan: 'bg-cyan-500/15 text-cyan-600 dark:text-cyan-300 border-cyan-500/30',
  indigo: 'bg-indigo-500/15 text-indigo-600 dark:text-indigo-300 border-indigo-500/30',
  orange: 'bg-orange-500/15 text-orange-600 dark:text-orange-300 border-orange-500/30',
};

const DOT_STYLES: Record<string, string> = {
  amber: 'bg-amber-400',
  sky: 'bg-sky-400',
  emerald: 'bg-emerald-400',
  violet: 'bg-violet-400',
  rose: 'bg-rose-400',
  cyan: 'bg-cyan-400',
  indigo: 'bg-indigo-400',
  orange: 'bg-orange-400',
};

export function getAccountDotClass(color?: string): string {
  return DOT_STYLES[color || 'amber'] || DOT_STYLES.amber;
}

export function getSessionKey(s: Pick<SessionInfo, 'key' | 'name'>): string {
  return s.key || s.name;
}

export function isColabSession(s: Pick<SessionInfo, 'provider'>): boolean {
  return !s.provider || s.provider === 'colab';
}

export function getColabConnectURL(
  s?: Pick<SessionInfo, 'provider' | 'endpoint' | 'connect_url' | 'capabilities'> | null
): string {
  if (!s) return '';
  if (s.capabilities?.supports_colab_url === false) return '';
  if (!isColabSession(s)) return '';
  const direct = s.connect_url?.trim();
  if (direct) return direct;
  const ep = s.endpoint?.trim();
  if (!ep) return '';
  const backendPath = `/tun/m/${ep}`;
  return `https://colab.research.google.com/notebooks/empty.ipynb?dbu=${encodeURIComponent(backendPath)}#datalabBackendUrl=https://colab.research.google.com${backendPath}`;
}

export function getColabConnectTooltip(
  s?: Pick<SessionInfo, 'account_email' | 'account_name'> | null
): string {
  const acctSuffix = s?.account_email
    ? `（${s.account_email}）`
    : s?.account_name
    ? `（${s.account_name}）`
    : '';
  return `在 Google Colab 官网直达当前实例${acctSuffix}`;
}

export function isAccountReadyForColab(acc: AccountSummary): boolean {
  if (!acc.enabled) return false;
  if (acc.healthy === true) return true;
  if (acc.auth_type !== 'system_default' && acc.credentials_set) return true;
  if (acc.auth_type === 'system_default' && acc.credentials_set && !acc.last_error) return true;
  if (Boolean(acc.email) && !acc.last_error) return true;
  return false;
}

export function getProviderLabel(provider?: string): string {
  switch ((provider || '').toLowerCase()) {
    case 'local':
      return '本机 GPU';
    case 'ssh':
      return '私有 SSH';
    case 'colab':
      return 'Colab';
    default:
      return 'Colab';
  }
}

export function formatSessionOptionLabel(
  s: SessionInfo,
  allSessions?: ReadonlyArray<Pick<SessionInfo, 'name'>>,
): string {
  const hasDupName = !!allSessions && allSessions.filter((x) => x.name === s.name).length > 1;
  if (hasDupName) {
    const disambiguator = s.account_name || getProviderLabel(s.provider);
    return disambiguator ? `${s.name} (${disambiguator})` : s.name;
  }
  return s.name;
}

export const ProviderBadge: React.FC<{ provider?: string; compact?: boolean }> = ({ provider, compact = false }) => {
  const p = (provider || 'colab').toLowerCase();
  const styles: Record<string, string> = {
    local: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-300 border-emerald-500/30',
    ssh: 'bg-cyan-500/15 text-cyan-600 dark:text-cyan-300 border-cyan-500/30',
    colab: 'bg-amber-500/15 text-amber-600 dark:text-amber-300 border-amber-500/30',
  };
  const label = p === 'ssh' ? 'SSH' : getProviderLabel(p);
  const icon =
    p === 'local' ? (
      <Monitor className="w-2.5 h-2.5 shrink-0" />
    ) : p === 'ssh' ? (
      <Server className="w-2.5 h-2.5 shrink-0" />
    ) : (
      <Cloud className="w-2.5 h-2.5 shrink-0" />
    );
  return (
    <span
      className={`inline-flex items-center gap-1 rounded-full border font-medium whitespace-nowrap shrink-0 ${
        compact ? 'px-1.5 py-0.5 text-[10px]' : 'px-2 py-0.5 text-[10px]'
      } ${styles[p] || styles.colab}`}
    >
      {icon}
      <span>{label}</span>
    </span>
  );
};

interface AccountBadgeProps {
  name?: string;
  color?: string;
  email?: string;
  compact?: boolean;
}

export const AccountBadge: React.FC<AccountBadgeProps> = ({ name, color, email, compact = false }) => {
  if (!name) return null;
  const style = BADGE_STYLES[color || 'amber'] || BADGE_STYLES.amber;
  const dot = getAccountDotClass(color);
  return (
    <span
      title={email ? `${name} (${email})` : name}
      className={`inline-flex items-center gap-1.5 rounded-full border font-medium max-w-[160px] ${
        compact ? 'px-1.5 py-0.5 text-[10px]' : 'px-2 py-0.5 text-[11px]'
      } ${style}`}
    >
      <span className={`w-1.5 h-1.5 rounded-full shrink-0 ${dot}`} />
      <span className="truncate">{name}</span>
    </span>
  );
};

export interface SubscriptionTierMeta {
  kind: 'pro_plus' | 'pro' | 'paid' | 'free';
  label: string;
  shortLabel: string;
  sourceLabel: string;
  tooltip: string;
  className: string;
}

export function getSubscriptionTierMeta(tier?: string, source?: string): SubscriptionTierMeta | null {
  const norm = (tier || '').trim().toLowerCase();
  if (!norm) return null;
  const isOfficial = source === 'public_api' || source === 'gapi';
  const sourceLabel = source === 'public_api' ? 'Colab API' : source === 'gapi' ? 'Colab GAPI' : 'ccu-info 推断';
  switch (norm) {
    case 'pro_plus':
      return {
        kind: 'pro_plus',
        label: isOfficial ? 'Colab Pro+' : 'Pro+ / Ultra',
        shortLabel: isOfficial ? 'Pro+' : 'Pro+ / Ultra',
        sourceLabel,
        tooltip: isOfficial
          ? `Colab Pro+ 会员（来源：${sourceLabel}）`
          : '根据 /tun/m/ccu-info 开放 H100 旗舰权限推断为 Colab Pro+ / Google AI Ultra 级套餐',
        className: 'bg-violet-500/15 text-violet-600 dark:text-violet-300 border-violet-500/35',
      };
    case 'pro':
      return {
        kind: 'pro',
        label: isOfficial ? 'Colab Pro' : 'Pro / 付费',
        shortLabel: isOfficial ? 'Pro' : 'Pro / 付费',
        sourceLabel,
        tooltip: isOfficial
          ? `Colab Pro 会员（来源：${sourceLabel}）`
          : '根据 /tun/m/ccu-info 具备付费算力（不含 H100）推断为 Colab Pro / Google AI Pro 或按量付费套餐',
        className: 'bg-amber-500/15 text-amber-600 dark:text-amber-300 border-amber-500/35',
      };
    case 'paid':
      return {
        kind: 'paid',
        label: '付费算力',
        shortLabel: '付费',
        sourceLabel,
        tooltip: '根据 /tun/m/ccu-info 余额推断为付费算力账号（未获取到细粒度 GPU 权限）',
        className: 'bg-orange-500/15 text-orange-600 dark:text-orange-300 border-orange-500/35',
      };
    case 'free':
      return {
        kind: 'free',
        label: isOfficial ? 'Free' : '免费版',
        shortLabel: 'Free',
        sourceLabel,
        tooltip: isOfficial ? `Colab 免费版（来源：${sourceLabel}）` : '根据 /tun/m/ccu-info 推断当前无有效付费算力/会员配额',
        className: 'bg-slate-500/15 text-slate-600 dark:text-slate-300 border-slate-400/30',
      };
    default:
      return null;
  }
}

export const SubscriptionTierBadge: React.FC<{
  tier?: string;
  source?: string;
  compact?: boolean;
  iconOnly?: boolean;
}> = ({ tier, source, compact = false, iconOnly = false }) => {
  const meta = getSubscriptionTierMeta(tier, source);
  if (!meta) return null;
  const Icon =
    meta.kind === 'pro_plus'
      ? Crown
      : meta.kind === 'pro'
      ? Sparkles
      : meta.kind === 'paid'
      ? Zap
      : User;
  if (iconOnly) {
    return (
      <span
        title={`${meta.label} · ${meta.tooltip}`}
        aria-label={meta.label}
        className={`inline-flex items-center justify-center w-4 h-4 rounded-full border shrink-0 ${meta.className}`}
      >
        <Icon className="w-2.5 h-2.5 shrink-0" />
      </span>
    );
  }
  return (
    <span
      title={meta.tooltip}
      className={`inline-flex items-center gap-1 rounded-full border font-semibold whitespace-nowrap shrink-0 ${
        compact ? 'px-1.5 py-0.5 text-[10px]' : 'px-2 py-0.5 text-[10px]'
      } ${meta.className}`}
    >
      <Icon className="w-2.5 h-2.5 shrink-0" />
      <span>{meta.label}</span>
    </span>
  );
};
