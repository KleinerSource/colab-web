import React, { useState } from 'react';
import {
  Activity,
  Bell,
  Code2,
  Film,
  FolderOpen,
  History,
  LayoutDashboard,
  Menu,
  Moon,
  MoreHorizontal,
  Package,
  RefreshCw,
  ScrollText,
  Server,
  Settings,
  Sparkles,
  Sun,
  TerminalSquare,
  Users,
  X,
  Zap,
} from 'lucide-react';
import type { AccountSummary, HealthInfo, Job, NavTab, SessionInfo, UsageInfo, WizardSource } from '../types';
import { TAB_TO_PATH } from '../utils/router';
import { AccountSwitcher } from './AccountSwitcher';
import { OVERLAY_BACKDROP_CLASS } from './ui/Modal';

export type { NavTab };

interface LayoutProps {
  activeTab: NavTab;
  onSelectTab: (tab: NavTab) => void;
  onOpenWizard: (source?: WizardSource) => void;
  sessions: SessionInfo[];
  allSessions?: SessionInfo[];
  accounts: AccountSummary[];
  accountScope: string;
  onChangeAccountScope: (scope: string) => void;
  usage: UsageInfo | null;
  health: HealthInfo | null;
  jobs: Job[];
  dark: boolean;
  onToggleTheme: () => void;
  onRefresh: () => void;
  refreshing: boolean;
  terminalConnected?: boolean;
  terminalConnectedCount?: number;
  terminalSession?: string;
  activeUploadsCount?: number;
  unreadLogCount?: number;
  unreadErrorCount?: number;
  jasnaActiveCount?: number;
  onOpenLogDrawer?: () => void;
  children: React.ReactNode;
}

interface NavItemDef {
  id: NavTab;
  label: string;
  shortLabel: string;
  icon: React.ComponentType<{ className?: string }>;
}

const PRIMARY_MOBILE_TABS: NavTab[] = ['devices', 'jasna', 'files', 'terminal'];

const OVERVIEW_COMPUTE_ITEMS: NavItemDef[] = [
  { id: 'dashboard', label: '系统总览', shortLabel: '总览', icon: LayoutDashboard },
  { id: 'devices', label: '算力节点', shortLabel: '节点', icon: Server },
];

const ACCOUNTS_NAV_ITEM: NavItemDef = {
  id: 'accounts',
  label: 'Colab 账号',
  shortLabel: '账号',
  icon: Users,
};

const WORKSPACE_NAV_ITEMS: NavItemDef[] = [
  { id: 'jasna', label: 'Jasna 工作室', shortLabel: 'Jasna', icon: Film },
  { id: 'files', label: '文件管理', shortLabel: '文件', icon: FolderOpen },
  { id: 'terminal', label: '实时终端', shortLabel: '终端', icon: TerminalSquare },
];

const COLAB_ADVANCED_ITEMS: NavItemDef[] = [
  { id: 'workbench', label: 'Notebook 工作台', shortLabel: '工作台', icon: Code2 },
  { id: 'packages', label: '包与 Drive', shortLabel: '包管理', icon: Package },
  { id: 'history', label: 'Colab 历史', shortLabel: '历史', icon: History },
];

const SYSTEM_NAV_ITEMS: NavItemDef[] = [
  { id: 'logs', label: '日志中心', shortLabel: '日志', icon: ScrollText },
  { id: 'settings', label: '系统设置', shortLabel: '设置', icon: Settings },
];

const NAV_ITEMS: NavItemDef[] = [
  ...OVERVIEW_COMPUTE_ITEMS,
  ACCOUNTS_NAV_ITEM,
  ...WORKSPACE_NAV_ITEMS,
  ...COLAB_ADVANCED_ITEMS,
  ...SYSTEM_NAV_ITEMS,
];

export const Layout: React.FC<LayoutProps> = ({
  activeTab,
  onSelectTab,
  onOpenWizard,
  sessions,
  allSessions,
  accounts,
  accountScope,
  onChangeAccountScope,
  usage,
  health,
  jobs,
  dark,
  onToggleTheme,
  onRefresh,
  refreshing,
  terminalConnected,
  terminalConnectedCount,
  terminalSession,
  activeUploadsCount,
  unreadLogCount = 0,
  unreadErrorCount = 0,
  jasnaActiveCount = 0,
  onOpenLogDrawer,
  children,
}) => {
  const [mobileNavOpen, setMobileNavOpen] = useState(false);

  const activeProvisionJobs = jobs.filter(
    (j) => j.type === 'new' && (j.status === 'running' || j.status === 'pending' || j.status === 'retrying')
  );
  const moreTabActive = !PRIMARY_MOBILE_TABS.includes(activeTab);

  const colabEnabled = Boolean(health?.colab_enabled);
  const totalNodes = allSessions ?? sessions;
  const zeroNodesGlobal = totalNodes.filter((s) => !s.is_orphan).length === 0;

  const renderNavItem = (item: NavItemDef, closeOnSelect = false) => {
    const Icon = item.icon;
    const active = activeTab === item.id;
    const isWorkspaceItem = item.id === 'jasna' || item.id === 'files' || item.id === 'terminal';

    return (
      <a
        key={item.id}
        href={TAB_TO_PATH[item.id]}
        onClick={(e) => {
          if (!e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) {
            e.preventDefault();
            onSelectTab(item.id);
            if (closeOnSelect) setMobileNavOpen(false);
          }
        }}
        className={`w-full flex items-center justify-between px-3 py-2 rounded-xl text-sm font-medium transition-all cursor-pointer ${
          active
            ? 'bg-amber-500/15 text-amber-600 dark:text-amber-400 border border-amber-500/30'
            : 'text-slate-600 dark:text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800/70 hover:text-slate-900 dark:hover:text-slate-100 border border-transparent'
        }`}
      >
        <span className="flex items-center gap-2.5 min-w-0">
          <Icon className="w-4 h-4 shrink-0" />
          <span className="truncate">{item.label}</span>
        </span>
        {item.id === 'devices' && (sessions.length > 0 || activeProvisionJobs.length > 0) && (
          <span className="flex items-center gap-1 shrink-0">
            {activeProvisionJobs.length > 0 && (
              <span
                title="后台正在调度创建设备"
                className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 text-amber-400 font-semibold"
              >
                +{activeProvisionJobs.length}
              </span>
            )}
            {sessions.length > 0 && (
              <span className="text-[11px] px-1.5 py-0.5 rounded-full bg-emerald-500/20 text-emerald-600 dark:text-emerald-400 font-semibold">
                {sessions.length}
              </span>
            )}
          </span>
        )}
        {item.id === 'accounts' && accounts.length > 0 && (
          <span className="text-[11px] px-1.5 py-0.5 rounded-full bg-slate-200 dark:bg-slate-800 text-slate-600 dark:text-slate-300 font-semibold shrink-0">
            {accounts.filter((a) => a.enabled).length}/{accounts.length}
          </span>
        )}
        {item.id === 'jasna' && jasnaActiveCount > 0 && (
          <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 text-amber-500 dark:text-amber-400 font-semibold shrink-0">
            {jasnaActiveCount}
          </span>
        )}
        {isWorkspaceItem && zeroNodesGlobal && !(item.id === 'jasna' && jasnaActiveCount > 0) && !(item.id === 'terminal' && terminalConnected) && !(item.id === 'files' && (activeUploadsCount || 0) > 0) && (
          <span
            title="请先在「算力节点」接入设备或运行创建向导"
            className="text-[10px] px-1.5 py-0.5 rounded-full bg-slate-200/80 dark:bg-slate-800/90 text-slate-500 dark:text-slate-400 font-medium shrink-0"
          >
            待接入
          </span>
        )}
        {item.id === 'terminal' && terminalConnected && (
          <span
            title={terminalSession ? `终端保持连接中: ${terminalSession}` : '终端保持连接中'}
            className="text-[10px] px-1.5 py-0.5 rounded-full bg-emerald-500/20 text-emerald-400 font-semibold shrink-0"
          >
            {terminalConnectedCount && terminalConnectedCount > 1 ? `在线 ${terminalConnectedCount}` : '在线'}
          </span>
        )}
        {item.id === 'files' && (activeUploadsCount || 0) > 0 && (
          <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 text-amber-400 font-semibold shrink-0">
            上传 {activeUploadsCount}
          </span>
        )}
        {item.id === 'logs' && unreadLogCount > 0 && (
          <span
            title={unreadErrorCount > 0 ? `${unreadErrorCount} 条失败 / ${unreadLogCount} 条未读` : `${unreadLogCount} 条未读日志`}
            className={`text-[10px] px-1.5 py-0.5 rounded-full font-semibold shrink-0 ${
              unreadErrorCount > 0
                ? 'bg-rose-500/20 text-rose-500 dark:text-rose-400'
                : 'bg-amber-500/20 text-amber-600 dark:text-amber-400'
            }`}
          >
            {unreadLogCount > 99 ? '99+' : unreadLogCount}
          </span>
        )}
      </a>
    );
  };

  const renderNavLinks = (closeOnSelect = false) => (
    <div className="space-y-4">
      <div className="space-y-1">
        <div className="px-3 text-[10px] font-semibold uppercase tracking-wider text-slate-400">
          概览与算力
        </div>
        {OVERVIEW_COMPUTE_ITEMS.map((item) => renderNavItem(item, closeOnSelect))}
        {colabEnabled && renderNavItem(ACCOUNTS_NAV_ITEM, closeOnSelect)}
      </div>

      <div className="pt-2 border-t border-slate-200/80 dark:border-slate-800/80 space-y-1">
        <div className="px-3 flex items-center justify-between text-[10px] font-semibold uppercase tracking-wider text-slate-400">
          <span>工作台</span>
          {zeroNodesGlobal && <span className="text-amber-500 normal-case font-medium">需先有节点</span>}
        </div>
        {WORKSPACE_NAV_ITEMS.map((item) => renderNavItem(item, closeOnSelect))}
      </div>

      {colabEnabled && (
        <div className="pt-2 border-t border-slate-200/80 dark:border-slate-800/80 space-y-1">
          <div className="px-3 text-[10px] font-semibold uppercase tracking-wider text-slate-400">
            Colab 进阶
          </div>
          {COLAB_ADVANCED_ITEMS.map((item) => renderNavItem(item, closeOnSelect))}
        </div>
      )}

      <div className="pt-2 border-t border-slate-200/80 dark:border-slate-800/80 space-y-1">
        <div className="px-3 text-[10px] font-semibold uppercase tracking-wider text-slate-400">
          系统
        </div>
        {SYSTEM_NAV_ITEMS.map((item) => renderNavItem(item, closeOnSelect))}
      </div>
    </div>
  );

  const renderStatusFooter = (showUsage = false) => (
    <div className="p-3 border-t border-slate-200 dark:border-slate-800/80 text-xs text-slate-500 dark:text-slate-400 space-y-1.5">
      {showUsage && colabEnabled && usage && (
        <div className="flex items-center justify-between pb-1 border-b border-slate-200/70 dark:border-slate-800/70">
          <span>Colab 余额</span>
          <span className={`font-mono font-semibold ${usage.low_balance_alert ? 'text-rose-400' : 'text-amber-500'}`}>
            {usage.balance.toFixed(2)} 单元
          </span>
        </div>
      )}
      <div className="flex items-center justify-between">
        <span>活跃节点</span>
        <span className="font-mono text-slate-700 dark:text-slate-200">
          {totalNodes.length} 台
        </span>
      </div>
      <div className="flex items-center justify-between">
        <span>托管密钥</span>
        <span className={health?.ssh_ready ? 'text-emerald-500 font-medium' : 'text-slate-400 font-medium'}>
          {health?.ssh_ready ? '已就绪' : '未生成'}
        </span>
      </div>
      <div className="flex items-center justify-between">
        <span>Telegram 通知</span>
        <span className={health?.telegram_enabled ? 'text-emerald-500 font-medium' : 'text-slate-400'}>
          {health?.telegram_enabled ? '已启用' : '未开启'}
        </span>
      </div>
    </div>
  );

  const brandBlock = (
    <div className="flex items-center gap-3 min-w-0">
      <div className="w-9 h-9 rounded-xl bg-gradient-to-br from-amber-400 to-orange-500 flex items-center justify-center text-slate-950 shadow-md shadow-amber-500/20 shrink-0">
        <Zap className="w-5 h-5 fill-current" />
      </div>
      <div className="min-w-0">
        <div className="flex items-center gap-1.5">
          <span className="font-bold text-sm tracking-tight truncate">{health?.product_name || 'Jasna Studio'}</span>
          <span className="text-[10px] px-1.5 py-0.5 rounded-md font-mono font-semibold bg-amber-500/15 text-amber-500 shrink-0">
            v{health?.app_version || __APP_VERSION__}
          </span>
        </div>
        <div className="text-[11px] text-slate-500 dark:text-slate-400 truncate">
          {colabEnabled ? (health?.cli_version ? `多节点 · Colab v${health.cli_version}` : '多节点 · Colab 已启用') : '视频修复多节点控制台'}
        </div>
      </div>
    </div>
  );

  return (
    <div className="min-h-screen flex bg-slate-50 text-slate-900 dark:bg-slate-950 dark:text-slate-100">
      {/* Desktop Sidebar */}
      <aside className="hidden lg:flex w-60 shrink-0 border-r border-slate-200 dark:border-slate-800/80 bg-white dark:bg-slate-900/60 flex-col sticky top-0 h-screen">
        <div className="h-16 px-4 flex items-center border-b border-slate-200 dark:border-slate-800/80">
          {brandBlock}
        </div>
        <AccountSwitcher
          accounts={accounts}
          sessions={totalNodes}
          scope={accountScope}
          colabEnabled={colabEnabled}
          onChangeScope={onChangeAccountScope}
          onOpenManage={() => onSelectTab('accounts')}
          onOpenNodes={() => onSelectTab('devices')}
        />
        <nav className="flex-1 p-3 overflow-y-auto">{renderNavLinks(false)}</nav>
        {renderStatusFooter(false)}
      </aside>

      {/* Mobile Slide-Over Drawer */}
      {mobileNavOpen && (
        <div className="fixed inset-0 z-50 lg:hidden flex">
          <div
            className={`fixed inset-0 ${OVERLAY_BACKDROP_CLASS}`}
            onClick={() => setMobileNavOpen(false)}
          />
          <aside className="relative z-10 w-72 max-w-[82vw] h-full bg-white dark:bg-slate-900 border-r border-slate-200 dark:border-slate-800 flex flex-col shadow-2xl">
            <div className="h-14 px-4 flex items-center justify-between gap-2 border-b border-slate-200 dark:border-slate-800">
              {brandBlock}
              <button
                type="button"
                onClick={() => setMobileNavOpen(false)}
                aria-label="关闭菜单"
                className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                <X className="w-5 h-5" />
              </button>
            </div>
            <AccountSwitcher
              accounts={accounts}
              sessions={totalNodes}
              scope={accountScope}
              colabEnabled={colabEnabled}
              onChangeScope={(nextScope) => {
                onChangeAccountScope(nextScope);
                setMobileNavOpen(false);
              }}
              onOpenManage={() => {
                onSelectTab('accounts');
                setMobileNavOpen(false);
              }}
              onOpenNodes={() => {
                onSelectTab('devices');
                setMobileNavOpen(false);
              }}
            />
            <nav className="flex-1 p-3 overflow-y-auto">{renderNavLinks(true)}</nav>
            {renderStatusFooter(true)}
          </aside>
        </div>
      )}

      {/* Main Content */}
      <div className="flex-1 flex flex-col min-w-0">
        {/* Topbar */}
        <header className="h-14 sm:h-16 px-3 sm:px-6 border-b border-slate-200 dark:border-slate-800/80 bg-white dark:bg-slate-900 flex items-center justify-between gap-2 sm:gap-4 sticky top-0 z-30">
          <div className="flex items-center gap-2 sm:gap-3 min-w-0">
            <button
              type="button"
              onClick={() => setMobileNavOpen(true)}
              aria-label="打开导航菜单"
              className="lg:hidden p-2 -ml-1 rounded-xl border border-slate-200 dark:border-slate-800 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-600 dark:text-slate-300 cursor-pointer shrink-0"
            >
              <Menu className="w-4 h-4" />
            </button>
            <h1 className="text-sm sm:text-base font-semibold truncate">
              {NAV_ITEMS.find((i) => i.id === activeTab)?.label}
            </h1>
            {colabEnabled && !health?.colab_found && health && (
              <span className="hidden sm:inline-block text-xs px-2.5 py-1 rounded-full bg-amber-500/15 text-amber-400 border border-amber-500/30 shrink-0">
                Colab CLI 未配置（仅使用本机/SSH 节点）
              </span>
            )}
          </div>

          <div className="flex items-center gap-1.5 sm:gap-2.5 shrink-0">
            {activeProvisionJobs.length > 0 && (
              <button
                type="button"
                onClick={() => onSelectTab('devices')}
                title="点击查看后台设备创建队列"
                className="inline-flex items-center gap-1.5 sm:gap-2 px-2 sm:px-3 py-1.5 rounded-full text-[11px] sm:text-xs font-medium border border-amber-500/40 bg-amber-500/15 text-amber-400 hover:bg-amber-500/25 cursor-pointer"
              >
                <RefreshCw className="w-3 h-3 sm:w-3.5 sm:h-3.5 animate-spin" />
                <span>
                  <span className="hidden sm:inline">后台创建中 </span>({activeProvisionJobs.length})
                  {activeProvisionJobs[0]?.attempt ? (
                    <span className="hidden sm:inline"> / 第{activeProvisionJobs[0].attempt}次</span>
                  ) : null}
                </span>
              </button>
            )}

            {colabEnabled && usage && (
              <div
                title={`消耗速率: ${usage.usage_rate_hourly.toFixed(2)}/hr | 活跃分配: ${usage.active_assignments}`}
                className={`hidden sm:flex items-center gap-2 px-3 py-1.5 rounded-full text-xs font-medium border ${
                  usage.low_balance_alert
                    ? 'bg-rose-500/15 border-rose-500/40 text-rose-400'
                    : 'bg-slate-100 dark:bg-slate-800/80 border-slate-200 dark:border-slate-700 text-slate-700 dark:text-slate-200'
                }`}
              >
                <Activity className="w-3.5 h-3.5 text-amber-500" />
                <span>余额: {usage.balance.toFixed(2)} 单元</span>
                {usage.usage_rate_hourly > 0 && (
                  <span className="text-amber-500 font-mono">({usage.usage_rate_hourly.toFixed(2)}/hr)</span>
                )}
              </div>
            )}

            <button
              type="button"
              onClick={() => onOpenWizard()}
              title="打开算力节点创建向导"
              className={`inline-flex items-center gap-1.5 px-2.5 sm:px-3 py-1.5 rounded-xl text-xs font-semibold transition-colors cursor-pointer ${
                zeroNodesGlobal
                  ? 'bg-amber-500 hover:bg-amber-400 text-slate-950'
                  : 'border border-amber-500/35 bg-amber-500/10 text-amber-600 dark:text-amber-400 hover:bg-amber-500/20'
              }`}
            >
              <Sparkles className="w-3.5 h-3.5" />
              <span className="hidden sm:inline">创建向导</span>
            </button>

            {onOpenLogDrawer && (
              <button
                type="button"
                onClick={onOpenLogDrawer}
                title={
                  unreadErrorCount > 0
                    ? `日志通知中心（${unreadErrorCount} 条失败 / ${unreadLogCount} 条未读）`
                    : unreadLogCount > 0
                    ? `日志通知中心（${unreadLogCount} 条未读）`
                    : '打开日志通知中心'
                }
                aria-label="打开日志通知中心"
                className={`relative p-1.5 sm:p-2 rounded-xl border transition-colors cursor-pointer ${
                  unreadErrorCount > 0
                    ? 'border-rose-500/50 bg-rose-500/10 text-rose-500 dark:text-rose-400 hover:bg-rose-500/20'
                    : unreadLogCount > 0
                    ? 'border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-400 hover:bg-amber-500/20'
                    : 'border-slate-200 dark:border-slate-800 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-600 dark:text-slate-300'
                }`}
              >
                <Bell className="w-4 h-4" />
                {unreadLogCount > 0 && (
                  <span
                    className={`absolute -top-1.5 -right-1.5 min-w-[18px] h-[18px] px-1 rounded-full text-[10px] font-bold flex items-center justify-center text-white shadow-sm ${
                      unreadErrorCount > 0 ? 'bg-rose-500' : 'bg-amber-500 text-slate-950'
                    }`}
                  >
                    {unreadLogCount > 99 ? '99+' : unreadLogCount}
                  </span>
                )}
              </button>
            )}

            <button
              type="button"
              onClick={onRefresh}
              disabled={refreshing}
              title="刷新全部状态"
              className="p-1.5 sm:p-2 rounded-xl border border-slate-200 dark:border-slate-800 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-600 dark:text-slate-300 cursor-pointer"
            >
              <RefreshCw className={`w-4 h-4 ${refreshing ? 'animate-spin' : ''}`} />
            </button>

            <button
              type="button"
              onClick={onToggleTheme}
              title="切换深色/浅色主题"
              className="p-1.5 sm:p-2 rounded-xl border border-slate-200 dark:border-slate-800 hover:bg-slate-100 dark:hover:bg-slate-800 text-slate-600 dark:text-slate-300 cursor-pointer"
            >
              {dark ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
            </button>
          </div>
        </header>

        <main className="flex-1 p-3 sm:p-5 lg:p-6 pb-20 lg:pb-6 overflow-y-auto min-w-0">{children}</main>
      </div>

      {/* Mobile Bottom Navigation Bar */}
      <nav
        aria-label="移动端快捷导航"
        className="lg:hidden fixed bottom-0 inset-x-0 z-30 border-t border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-950 pb-[env(safe-area-inset-bottom)]"
      >
        <div className="grid grid-cols-5 h-14">
          {PRIMARY_MOBILE_TABS.map((tabId) => {
            const item = NAV_ITEMS.find((n) => n.id === tabId)!;
            const Icon = item.icon;
            const active = activeTab === item.id;
            const showDot =
              (item.id === 'devices' && (sessions.length > 0 || activeProvisionJobs.length > 0)) ||
              (item.id === 'terminal' && terminalConnected);
            return (
              <button
                key={item.id}
                type="button"
                onClick={() => onSelectTab(item.id)}
                className={`relative flex flex-col items-center justify-center gap-0.5 text-[10px] font-medium cursor-pointer ${
                  active ? 'text-amber-500' : 'text-slate-500 dark:text-slate-400'
                }`}
              >
                <div className="relative">
                  <Icon className="w-4 h-4" />
                  {showDot && (
                    <span className="absolute -top-0.5 -right-1 w-1.5 h-1.5 rounded-full bg-emerald-400" />
                  )}
                </div>
                <span className="truncate max-w-full px-1">{item.shortLabel}</span>
              </button>
            );
          })}
          <button
            type="button"
            onClick={() => setMobileNavOpen(true)}
            className={`relative flex flex-col items-center justify-center gap-0.5 text-[10px] font-medium cursor-pointer ${
              moreTabActive ? 'text-amber-500' : 'text-slate-500 dark:text-slate-400'
            }`}
          >
            <MoreHorizontal className="w-4 h-4" />
            <span>更多</span>
          </button>
        </div>
      </nav>
    </div>
  );
};
