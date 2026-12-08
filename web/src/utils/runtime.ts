export const COLAB_RUNTIME_HOURS_STANDARD = 4;
export const COLAB_RUNTIME_HOURS_PRO_PLUS = 24;
export const MIN_COLAB_RUNTIME_HOURS = 0.5;
export const MAX_COLAB_RUNTIME_HOURS = 72;
export const MAX_COLAB_RUNTIME_MINUTES = MAX_COLAB_RUNTIME_HOURS * 60;
export const MAX_COLAB_RUNTIME_MS = COLAB_RUNTIME_HOURS_PRO_PLUS * 60 * 60 * 1000;
export const FINAL_ALERT_LEAD_MS = 30 * 60 * 1000;

export function formatMinutesCN(totalMinutes: number): string {
  const safe = Math.max(0, Math.round(totalMinutes));
  if (safe === 0) return '0 分钟';
  const h = Math.floor(safe / 60);
  const m = safe % 60;
  if (h === 0) return `${m} 分钟`;
  if (m === 0) return `${h} 小时`;
  return `${h} 小时 ${m} 分钟`;
}

export function formatMinutesShort(totalMinutes: number): string {
  const safe = Math.max(0, Math.round(totalMinutes));
  if (safe === 0) return '0m';
  const h = Math.floor(safe / 60);
  const m = safe % 60;
  if (h === 0) return `${m}m`;
  if (m === 0) return `${h}h`;
  return `${h}h ${m}m`;
}

export interface ColabRuntimeLimits {
  proHours?: number;
  proPlusHours?: number;
}

function normalizePositiveHours(v?: number): number | null {
  if (typeof v !== 'number' || !Number.isFinite(v) || v <= 0) return null;
  return Math.round(v * 100) / 100;
}

export function formatRuntimeHours(hours: number): string {
  const norm = normalizePositiveHours(hours);
  if (norm === null) return String(COLAB_RUNTIME_HOURS_STANDARD);
  return String(norm);
}

export interface SessionRuntimeStats {
  maxRuntimeHours: number;
  elapsedMs: number;
  remainingMs: number;
  percent: number;
  remainingPercent: number;
  elapsedText: string;
  remainingText: string;
  remainingCompactText: string;
  expiresAtText: string;
  milestoneHours: number;
  inFinalCountdown: boolean;
  nextAlertLabel: string;
  level: 'normal' | 'warning' | 'critical';
}

export function resolveMaxColabRuntimeHours(
  maxRuntimeHours?: number,
  subscriptionTier?: string,
  limits?: ColabRuntimeLimits
): number {
  const explicit = normalizePositiveHours(maxRuntimeHours);
  if (explicit !== null) {
    return explicit;
  }
  const proPlus = normalizePositiveHours(limits?.proPlusHours) ?? COLAB_RUNTIME_HOURS_PRO_PLUS;
  const pro = normalizePositiveHours(limits?.proHours) ?? COLAB_RUNTIME_HOURS_STANDARD;
  const normalized = (subscriptionTier || '').trim().toLowerCase();
  if (normalized === 'pro_plus' || normalized === 'ultra') {
    return proPlus;
  }
  return pro;
}

export function resolveSessionMaxRuntimeHours(
  session?: { max_runtime_hours?: number; account_subscription_tier?: string; account_id?: string } | null,
  accounts?: Array<{ id: string; subscription_tier?: string }>,
  limits?: ColabRuntimeLimits
): number {
  const explicit = normalizePositiveHours(session?.max_runtime_hours);
  if (explicit !== null) {
    return explicit;
  }
  if (session?.account_subscription_tier) {
    return resolveMaxColabRuntimeHours(undefined, session.account_subscription_tier, limits);
  }
  if (session?.account_id && Array.isArray(accounts)) {
    const acc = accounts.find((a) => a.id === session.account_id);
    if (acc?.subscription_tier) {
      return resolveMaxColabRuntimeHours(undefined, acc.subscription_tier, limits);
    }
  }
  return normalizePositiveHours(limits?.proHours) ?? COLAB_RUNTIME_HOURS_STANDARD;
}

export function formatDurationShort(ms: number): string {
  if (ms <= 0) return '0m';
  if (ms < 60_000) return '< 1m';
  const totalMinutes = Math.floor(ms / 60_000);
  const hours = Math.floor(totalMinutes / 60);
  const minutes = totalMinutes % 60;
  if (hours === 0) return `${minutes}m`;
  return `${hours}h ${minutes}m`;
}

export function formatDurationCompact(ms: number): string {
  if (ms <= 0) return '0m';
  if (ms < 60_000) return '< 1m';
  const totalMinutes = Math.floor(ms / 60_000);
  const hours = Math.floor(totalMinutes / 60);
  const minutes = totalMinutes % 60;
  if (hours === 0) return `${minutes}m`;
  if (hours < 10 && minutes > 0) return `${hours}h ${minutes}m`;
  return `${hours}h`;
}

export function formatLocalShortTime(ms: number): string {
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function getSessionRuntimeStats(
  createdAt?: string,
  nowMs = Date.now(),
  intervalHours = 6,
  maxRuntimeHours?: number,
  subscriptionTier?: string,
  limits?: ColabRuntimeLimits
): SessionRuntimeStats | null {
  if (!createdAt) return null;
  const createdMs = Date.parse(createdAt);
  if (!Number.isFinite(createdMs) || createdMs <= 0) return null;

  const resolvedMaxHours = resolveMaxColabRuntimeHours(maxRuntimeHours, subscriptionTier, limits);
  const maxRuntimeMs = resolvedMaxHours * 3_600_000;

  const elapsedMs = Math.max(0, nowMs - createdMs);
  const expiresAtMs = createdMs + maxRuntimeMs;
  const remainingMs = Math.max(0, expiresAtMs - nowMs);
  const percent = Math.min(100, Math.max(0, (elapsedMs / maxRuntimeMs) * 100));
  const remainingPercent = Math.max(0, Math.min(100, (remainingMs / maxRuntimeMs) * 100));

  const elapsedHours = elapsedMs / 3_600_000;
  const safeInterval = intervalHours > 0 ? Math.floor(intervalHours) : 0;
  const milestoneHours = safeInterval > 0 ? Math.floor(elapsedHours / safeInterval) * safeInterval : 0;
  const inFinalCountdown = remainingMs <= FINAL_ALERT_LEAD_MS;

  let nextAlertLabel = '';
  if (safeInterval > 0) {
    if (inFinalCountdown) {
      nextAlertLabel = '已触发最后 30m 预警';
    } else {
      const nextMilestoneHours = milestoneHours + safeInterval;
      const nextMilestoneMs = nextMilestoneHours * 3_600_000;
      if (nextMilestoneMs >= maxRuntimeMs - FINAL_ALERT_LEAD_MS) {
        nextAlertLabel = '下次预警 剩 30m';
      } else {
        const nextRemainMs = Math.max(60_000, maxRuntimeMs - nextMilestoneMs);
        const exactWholeHours = nextRemainMs >= 3_600_000 && nextRemainMs % 3_600_000 === 0;
        nextAlertLabel = exactWholeHours
          ? `下次预警 剩 ${Math.round(nextRemainMs / 3_600_000)}h`
          : `下次预警 剩 ${formatDurationShort(nextRemainMs)}`;
      }
    }
  }

  let level: SessionRuntimeStats['level'] = 'normal';
  if (remainingMs <= maxRuntimeMs * 0.25) {
    level = 'critical';
  } else if (remainingMs <= maxRuntimeMs * 0.5) {
    level = 'warning';
  }

  return {
    maxRuntimeHours: resolvedMaxHours,
    elapsedMs,
    remainingMs,
    percent,
    remainingPercent,
    elapsedText: formatDurationShort(elapsedMs),
    remainingText: remainingMs > 0 ? formatDurationShort(remainingMs) : '已达上限',
    remainingCompactText: remainingMs > 0 ? formatDurationCompact(remainingMs) : '已达上限',
    expiresAtText: formatLocalShortTime(expiresAtMs),
    milestoneHours,
    inFinalCountdown,
    nextAlertLabel,
    level,
  };
}

export function formatColabKernelIdleText(lastActivityIso?: string, nowMs = Date.now()): string {
  if (!lastActivityIso) return '';
  const actMs = Date.parse(lastActivityIso);
  if (!Number.isFinite(actMs) || actMs <= 0) return '';
  const diffMs = Math.max(0, nowMs - actMs);
  if (diffMs < 60_000) return '已空闲 <1m';
  return `已空闲 ${formatDurationShort(diffMs)}`;
}

export function isColabKernelIdleMismatch(
  session?: {
    provider?: string;
    is_orphan?: boolean;
    status?: string;
    colab_kernel_status?: string;
  } | null
): boolean {
  if (!session) return false;
  if (session.provider && session.provider !== 'colab') return false;
  if (session.is_orphan) return false;
  return (
    session.status === 'BUSY' &&
    (session.colab_kernel_status === 'IDLE' || session.colab_kernel_status === 'NO_KERNEL')
  );
}

export interface ColabKernelBadgeMeta {
  badgeText: string;
  compactText: string;
  badgeClass: string;
  tooltip: string;
  lastActivityLocal?: string;
  idleText?: string;
  connections?: number;
  mismatch: boolean;
}

export function getColabKernelBadgeMeta(
  session: {
    provider?: string;
    is_orphan?: boolean;
    status?: string;
    colab_kernel_status?: string;
    colab_kernel_last_activity?: string;
    colab_kernel_connections?: number;
    colab_status_source?: string;
  },
  nowMs = Date.now()
): ColabKernelBadgeMeta | null {
  if (session.provider && session.provider !== 'colab') return null;
  if (session.is_orphan) return null;
  const kernelStatus = (session.colab_kernel_status || '').trim();
  if (!kernelStatus) return null;

  const source = session.colab_status_source || 'cli_local';
  const mismatch = isColabKernelIdleMismatch(session);
  const idleText = formatColabKernelIdleText(session.colab_kernel_last_activity, nowMs);
  const actMs = session.colab_kernel_last_activity ? Date.parse(session.colab_kernel_last_activity) : NaN;
  const lastActivityLocal = Number.isFinite(actMs) && actMs > 0 ? formatLocalShortTime(actMs) : '';
  const conn = typeof session.colab_kernel_connections === 'number' ? session.colab_kernel_connections : 0;

  const tooltipParts = [
    `Colab 内核状态: ${kernelStatus}`,
    `探测来源: ${source === 'runtime_api' ? 'Jupyter Runtime API (/api/kernels)' : '本地 CLI 状态回退'}`,
  ];
  if (lastActivityLocal) {
    tooltipParts.push(`最近活跃: ${lastActivityLocal}${idleText ? ` (${idleText})` : ''}`);
  }
  if (source === 'runtime_api') {
    tooltipParts.push(`内核连接数: ${conn}`);
  }
  if (mismatch) {
    tooltipParts.push('警告: 当前仅 SSH/tmux 在后台运行，Colab 内核处于闲置状态，Pro 账号存在被空闲回收风险。');
  }

  if (kernelStatus === 'BUSY' || kernelStatus === 'STARTING') {
    const connSuffix = source === 'runtime_api' && conn > 0 ? ` · ${conn} 连接` : '';
    return {
      badgeText: `Colab 内核: ${kernelStatus}${connSuffix}`,
      compactText: `内核 ${kernelStatus}`,
      badgeClass: 'bg-sky-500/15 text-sky-400 border border-sky-500/30',
      tooltip: tooltipParts.join('\n'),
      lastActivityLocal,
      idleText,
      connections: conn,
      mismatch: false,
    };
  }

  if (mismatch) {
    const text =
      kernelStatus === 'NO_KERNEL'
        ? 'Colab 内核: 未启动（回收风险）'
        : 'Colab 内核: IDLE（仅 SSH/tmux · 回收风险）';
    return {
      badgeText: text,
      compactText: kernelStatus === 'NO_KERNEL' ? '内核未启动' : '内核 IDLE',
      badgeClass: 'bg-rose-500/15 text-rose-400 border border-rose-500/35',
      tooltip: tooltipParts.join('\n'),
      lastActivityLocal,
      idleText,
      connections: conn,
      mismatch: true,
    };
  }

  const idleSuffix = source === 'runtime_api' && idleText ? ` · ${idleText.replace(/^已/, '')}` : '';
  const label = kernelStatus === 'NO_KERNEL' ? '未启动' : kernelStatus;
  return {
    badgeText: `Colab 内核: ${label}${idleSuffix}`,
    compactText: `内核 ${label}`,
    badgeClass: 'bg-slate-500/15 text-slate-400 border border-slate-500/25',
    tooltip: tooltipParts.join('\n'),
    lastActivityLocal,
    idleText,
    connections: conn,
    mismatch: false,
  };
}
