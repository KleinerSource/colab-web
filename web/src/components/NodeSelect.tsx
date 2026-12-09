import React from 'react';
import type { SessionInfo } from '../types';
import { AccountBadge, formatSessionOptionLabel, getSessionKey, isColabSession, ProviderBadge } from './AccountBadge';

export interface NodeSelectProps {
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  value: string;
  onChange: (nextSessionKey: string) => void;
  capability?: 'all' | 'packages' | 'workbench';
  showBadges?: boolean;
  placeholder?: string;
  disabled?: boolean;
  size?: 'sm' | 'md';
  className?: string;
  wrapperClassName?: string;
}

export function filterSessionsByCapability(
  sessions: SessionInfo[],
  capability: 'all' | 'packages' | 'workbench' = 'all'
): SessionInfo[] {
  const nonOrphan = sessions.filter((s) => !s.is_orphan);
  if (capability === 'packages') {
    return nonOrphan.filter((s) => s.capabilities?.supports_packages ?? isColabSession(s));
  }
  if (capability === 'workbench') {
    return nonOrphan.filter((s) => s.capabilities?.can_exec_notebook ?? isColabSession(s));
  }
  return nonOrphan;
}

export const NodeSelect: React.FC<NodeSelectProps> = ({
  sessions,
  allSessions,
  value,
  onChange,
  capability = 'all',
  showBadges = true,
  placeholder = '选择算力节点...',
  disabled = false,
  size = 'md',
  className = '',
  wrapperClassName = '',
}) => {
  const options = filterSessionsByCapability(sessions, capability);
  const labelSource = allSessions && allSessions.length > 0 ? allSessions : options;
  const current = options.find((s) => getSessionKey(s) === value);
  const sizeClass =
    size === 'sm'
      ? 'h-8 rounded-lg px-2.5 text-xs leading-normal'
      : 'h-9 rounded-xl px-3 text-xs leading-normal';

  return (
    <div className={`inline-flex flex-wrap items-center gap-2 ${wrapperClassName}`}>
      <select
        value={value}
        disabled={disabled || options.length === 0}
        onChange={(e) => onChange(e.target.value)}
        className={`${sizeClass} border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 font-medium text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-amber-500/50 disabled:opacity-50 ${className}`}
      >
        {options.length === 0 ? (
          <option value="">{placeholder}</option>
        ) : (
          options.map((s) => {
            const key = getSessionKey(s);
            return (
              <option key={key} value={key}>
                {formatSessionOptionLabel(s, labelSource)}
              </option>
            );
          })
        )}
      </select>
      {showBadges && current && (
        <div className="inline-flex items-center gap-1.5">
          <ProviderBadge provider={current.provider} />
          {isColabSession(current) && (
            <AccountBadge
              name={current.account_name}
              color={current.account_color}
              email={current.account_email}
              compact
            />
          )}
        </div>
      )}
    </div>
  );
};
