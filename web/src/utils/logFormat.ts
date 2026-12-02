import type { ActivityLogEntry, LogLevel, NavTab } from '../types';

export const LOG_LEVEL_META: Record<
  LogLevel,
  {
    label: string;
    pillClass: string;
    accentBarClass: string;
    iconClass: string;
    cardBorderClass: string;
  }
> = {
  success: {
    label: '成功',
    pillClass: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/30',
    accentBarClass: 'bg-emerald-500',
    iconClass: 'text-emerald-500 dark:text-emerald-400',
    cardBorderClass: 'border-emerald-500/30',
  },
  error: {
    label: '失败',
    pillClass: 'bg-rose-500/15 text-rose-600 dark:text-rose-400 border-rose-500/30',
    accentBarClass: 'bg-rose-500',
    iconClass: 'text-rose-500 dark:text-rose-400',
    cardBorderClass: 'border-rose-500/35 bg-rose-500/[0.03]',
  },
  warning: {
    label: '警告',
    pillClass: 'bg-amber-500/15 text-amber-600 dark:text-amber-400 border-amber-500/30',
    accentBarClass: 'bg-amber-500',
    iconClass: 'text-amber-500 dark:text-amber-400',
    cardBorderClass: 'border-amber-500/30',
  },
  info: {
    label: '信息',
    pillClass: 'bg-sky-500/15 text-sky-600 dark:text-sky-400 border-sky-500/30',
    accentBarClass: 'bg-sky-500',
    iconClass: 'text-sky-500 dark:text-sky-400',
    cardBorderClass: 'border-sky-500/25',
  },
};

export const LOG_CATEGORY_LABELS: Record<string, string> = {
  device: '设备管理',
  jasna: 'Jasna LTX',
  download: '批量下载',
  job: '后台任务',
  file: '文件操作',
  account: '账号管理',
  alert: '预警告警',
  telegram: 'Telegram',
  system: '系统设置',
};

export const LOG_TARGET_TAB_LABELS: Record<string, string> = {
  dashboard: '前往总览',
  devices: '前往设备',
  jasna: '前往 Jasna',
  workbench: '前往工作台',
  files: '前往文件',
  terminal: '前往终端',
  packages: '前往包管理',
  accounts: '前往账号',
  settings: '前往设置',
  logs: '日志中心',
};

export function getLogCategoryLabel(category: string): string {
  return LOG_CATEGORY_LABELS[category] || category || '系统';
}

export function formatRelativeTimeCN(iso: string): string {
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return '-';
  const diffSec = Math.floor((Date.now() - ts) / 1000);
  if (diffSec < 10) return '刚刚';
  if (diffSec < 60) return `${diffSec} 秒前`;
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin} 分钟前`;
  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24) return `${diffHour} 小时前`;
  const diffDay = Math.floor(diffHour / 24);
  if (diffDay < 7) return `${diffDay} 天前`;
  return new Date(ts).toLocaleString();
}

export function resolveLogTargetTab(entry: ActivityLogEntry): NavTab | null {
  const raw = entry.target_tab;
  if (!raw) return null;
  if (
    raw === 'dashboard' ||
    raw === 'devices' ||
    raw === 'accounts' ||
    raw === 'jasna' ||
    raw === 'workbench' ||
    raw === 'files' ||
    raw === 'terminal' ||
    raw === 'packages' ||
    raw === 'history' ||
    raw === 'logs' ||
    raw === 'settings'
  ) {
    return raw;
  }
  return null;
}
