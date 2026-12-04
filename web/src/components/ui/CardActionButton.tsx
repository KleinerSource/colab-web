import React from 'react';

export type CardActionTone = 'sky' | 'emerald' | 'amber' | 'indigo' | 'rose' | 'neutral';

export interface CardActionButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  tone?: CardActionTone;
  icon?: React.ReactNode;
  iconOnly?: boolean;
  size?: 'sm' | 'xs';
}

const TONE_CLASSES: Record<CardActionTone, string> = {
  sky: 'border-sky-500/30 bg-sky-500/10 text-sky-600 dark:text-sky-300 hover:bg-sky-500/20 hover:border-sky-500/45',
  emerald:
    'border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-300 hover:bg-emerald-500/20 hover:border-emerald-500/45',
  amber:
    'border-amber-500/35 bg-amber-500/12 text-amber-700 dark:text-amber-300 hover:bg-amber-500/22 hover:border-amber-500/50',
  indigo:
    'border-indigo-500/30 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300 hover:bg-indigo-500/20 hover:border-indigo-500/45',
  rose: 'border-rose-500/30 bg-rose-500/12 text-rose-600 dark:text-rose-300 hover:bg-rose-500/22 hover:border-rose-500/45',
  neutral:
    'border-slate-300/80 dark:border-slate-700 bg-slate-100/80 dark:bg-slate-800/70 text-slate-700 dark:text-slate-200 hover:bg-slate-200/80 dark:hover:bg-slate-700/80',
};

/**
 * Shared compact action button used across task, node, and download cards
 * so icon buttons and labeled mini-buttons share identical height, borders, and semantic colors.
 */
export const CardActionButton: React.FC<CardActionButtonProps> = ({
  tone = 'neutral',
  icon,
  iconOnly,
  size = 'sm',
  type = 'button',
  className = '',
  children,
  ...rest
}) => {
  const isIconOnly = iconOnly ?? !children;
  const sizeCls =
    size === 'xs'
      ? isIconOnly
        ? 'w-6 h-6 p-0'
        : 'h-6 px-1.5 gap-1 text-[10px]'
      : isIconOnly
      ? 'w-7 h-7 p-0'
      : 'h-7 px-2 gap-1 text-[11px]';

  return (
    <button
      type={type}
      className={`inline-flex items-center justify-center rounded-lg border font-medium leading-none whitespace-nowrap shrink-0 cursor-pointer transition-colors disabled:opacity-40 disabled:cursor-not-allowed ${sizeCls} ${TONE_CLASSES[tone]} ${className}`}
      {...rest}
    >
      {icon}
      {children}
    </button>
  );
};
