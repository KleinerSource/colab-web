export const MAX_COLAB_RUNTIME_MS = 24 * 60 * 60 * 1000;
export const FINAL_ALERT_LEAD_MS = 30 * 60 * 1000;

export interface SessionRuntimeStats {
  elapsedMs: number;
  remainingMs: number;
  percent: number;
  remainingPercent: number;
  elapsedText: string;
  remainingText: string;
  expiresAtText: string;
  milestoneHours: number;
  inFinalCountdown: boolean;
  nextAlertLabel: string;
  level: 'normal' | 'warning' | 'critical';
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

export function formatLocalShortTime(ms: number): string {
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function getSessionRuntimeStats(
  createdAt?: string,
  nowMs = Date.now(),
  intervalHours = 6
): SessionRuntimeStats | null {
  if (!createdAt) return null;
  const createdMs = Date.parse(createdAt);
  if (!Number.isFinite(createdMs) || createdMs <= 0) return null;

  const elapsedMs = Math.max(0, nowMs - createdMs);
  const expiresAtMs = createdMs + MAX_COLAB_RUNTIME_MS;
  const remainingMs = Math.max(0, expiresAtMs - nowMs);
  const percent = Math.min(100, Math.max(0, (elapsedMs / MAX_COLAB_RUNTIME_MS) * 100));
  const remainingPercent = Math.max(0, Math.min(100, (remainingMs / MAX_COLAB_RUNTIME_MS) * 100));

  const elapsedHours = elapsedMs / 3_600_000;
  const safeInterval = intervalHours > 0 ? Math.min(24, Math.floor(intervalHours)) : 0;
  const milestoneHours = safeInterval > 0 ? Math.floor(elapsedHours / safeInterval) * safeInterval : 0;
  const inFinalCountdown = remainingMs <= FINAL_ALERT_LEAD_MS;

  let nextAlertLabel = '';
  if (safeInterval > 0) {
    if (inFinalCountdown) {
      nextAlertLabel = '已触发最后 30m 预警';
    } else {
      const nextMilestoneHours = milestoneHours + safeInterval;
      const nextMilestoneMs = nextMilestoneHours * 3_600_000;
      if (nextMilestoneMs >= MAX_COLAB_RUNTIME_MS - FINAL_ALERT_LEAD_MS) {
        nextAlertLabel = '下次预警 剩 30m';
      } else {
        const nextRemainHours = Math.max(1, 24 - nextMilestoneHours);
        nextAlertLabel = `下次预警 剩 ${nextRemainHours}h`;
      }
    }
  }

  let level: SessionRuntimeStats['level'] = 'normal';
  if (remainingMs <= 6 * 3_600_000) {
    level = 'critical';
  } else if (remainingMs <= 12 * 3_600_000) {
    level = 'warning';
  }

  return {
    elapsedMs,
    remainingMs,
    percent,
    remainingPercent,
    elapsedText: formatDurationShort(elapsedMs),
    remainingText: remainingMs > 0 ? formatDurationShort(remainingMs) : '已达上限',
    expiresAtText: formatLocalShortTime(expiresAtMs),
    milestoneHours,
    inFinalCountdown,
    nextAlertLabel,
    level,
  };
}
