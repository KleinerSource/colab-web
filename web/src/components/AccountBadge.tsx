import React from 'react';
import type { AccountColor, SessionInfo } from '../types';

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

export function formatSessionOptionLabel(s: SessionInfo): string {
  const acct = s.account_name ? `[${s.account_name}] ` : '';
  return `${acct}${s.name} (${s.hardware} · ${s.status})`;
}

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
