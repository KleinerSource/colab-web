import React from 'react';

export const INPUT_CLASS =
  'w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 text-sm text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-amber-500/50';

export const INPUT_SM_CLASS =
  'w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-1.5 text-xs text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-amber-500/50';

export const SELECT_CLASS =
  'w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-2 text-sm text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-amber-500/50';

export const SELECT_SM_CLASS =
  'w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-950 px-3 py-1.5 text-xs text-slate-900 dark:text-slate-100 focus:outline-none focus:ring-2 focus:ring-amber-500/50';

export const CHECKBOX_CLASS =
  'h-4 w-4 accent-amber-500 rounded border-slate-300 dark:border-slate-700 cursor-pointer shrink-0';

export interface SwitchToggleProps {
  checked: boolean;
  onChange: (next: boolean) => void;
  disabled?: boolean;
  label?: React.ReactNode;
  description?: React.ReactNode;
  color?: 'amber' | 'emerald' | 'sky';
  id?: string;
}

const ACTIVE_TRACK: Record<NonNullable<SwitchToggleProps['color']>, string> = {
  amber: 'bg-amber-500',
  emerald: 'bg-emerald-500',
  sky: 'bg-sky-500',
};

export const SwitchToggle: React.FC<SwitchToggleProps> = ({
  checked,
  onChange,
  disabled = false,
  label,
  description,
  color = 'amber',
  id,
}) => {
  return (
    <div className="inline-flex items-center gap-2.5">
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed focus:outline-none focus:ring-2 focus:ring-amber-500/50 ${
          checked ? ACTIVE_TRACK[color] : 'bg-slate-300 dark:bg-slate-700'
        }`}
      >
        <span
          className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow transition-transform ${
            checked ? 'translate-x-4.5' : 'translate-x-1'
          }`}
        />
      </button>
      {(label || description) && (
        <div
          className={disabled ? 'opacity-60' : 'cursor-pointer'}
          onClick={() => {
            if (!disabled) onChange(!checked);
          }}
        >
          {label && <div className="text-xs font-medium text-slate-800 dark:text-slate-200">{label}</div>}
          {description && <div className="text-[11px] text-slate-500 dark:text-slate-400">{description}</div>}
        </div>
      )}
    </div>
  );
};
