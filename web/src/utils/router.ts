import type { NavTab } from '../types';

export const TAB_TO_PATH: Record<NavTab, string> = {
  dashboard: '/dashboard',
  devices: '/devices',
  jasna: '/jasna',
  workbench: '/workbench',
  ephemeral: '/jobs',
  files: '/files',
  terminal: '/terminal',
  packages: '/packages',
  history: '/history',
  settings: '/settings',
};

export const TAB_TITLES: Record<NavTab, string> = {
  dashboard: '总览仪表盘',
  devices: '设备管理',
  jasna: 'Jasna LTX',
  workbench: '代码工作台',
  ephemeral: '一次性任务',
  files: '文件管理',
  terminal: 'Web 终端',
  packages: '包与自动化',
  history: '历史与导出',
  settings: '系统设置',
};

const PATH_TO_TAB: Record<string, NavTab> = {
  '/': 'dashboard',
  '/dashboard': 'dashboard',
  '/devices': 'devices',
  '/jasna': 'jasna',
  '/workbench': 'workbench',
  '/jobs': 'ephemeral',
  '/ephemeral': 'ephemeral',
  '/files': 'files',
  '/terminal': 'terminal',
  '/packages': 'packages',
  '/history': 'history',
  '/settings': 'settings',
};

export function parseRouteFromLocation(): { tab: NavTab; session?: string } {
  const rawPath = window.location.pathname.replace(/\/+$/, '') || '/';
  const tab = PATH_TO_TAB[rawPath] || 'dashboard';
  const params = new URLSearchParams(window.location.search);
  const session = params.get('session')?.trim() || undefined;
  return { tab, session };
}

export function buildRouteUrl(tab: NavTab, session?: string): string {
  const base = TAB_TO_PATH[tab] || '/dashboard';
  if (session && (tab === 'jasna' || tab === 'workbench' || tab === 'files' || tab === 'terminal' || tab === 'packages')) {
    return `${base}?session=${encodeURIComponent(session)}`;
  }
  return base;
}

export function pushRoute(tab: NavTab, session?: string, replace = false): void {
  const nextUrl = buildRouteUrl(tab, session);
  const currentUrl = window.location.pathname + window.location.search;
  if (currentUrl === nextUrl) return;
  if (replace) {
    window.history.replaceState({ tab, session }, '', nextUrl);
  } else {
    window.history.pushState({ tab, session }, '', nextUrl);
  }
}
