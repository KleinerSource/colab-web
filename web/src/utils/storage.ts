import type { DiskMountInfo } from '../types';

/**
 * Formats a GiB value cleanly (switches to TB at >= 1024 GB).
 */
export function formatStorageGB(gb: number, decimals = 1): string {
  const safe = Math.max(0, Number.isFinite(gb) ? gb : 0);
  if (safe >= 1024) {
    return `${(safe / 1024).toFixed(decimals === 0 ? 1 : decimals)} TB`;
  }
  return `${safe.toFixed(decimals)} GB`;
}

export function formatStorageCompactGB(gb: number): string {
  const safe = Math.max(0, Number.isFinite(gb) ? gb : 0);
  if (safe >= 1024) {
    return `${(safe / 1024).toFixed(1)}T`;
  }
  return `${Math.round(safe)}G`;
}

export interface DiskSummary {
  disks: DiskMountInfo[];
  count: number;
  totalUsedGB: number;
  totalSizeGB: number;
  totalFreeGB: number;
  totalPct: number;
  primaryDisk?: DiskMountInfo;
}

export function summarizeDisks(
  disks: DiskMountInfo[] | undefined,
  fallbackUsedGB: number,
  fallbackTotalGB: number,
  fallbackFreeGB: number
): DiskSummary {
  const list = Array.isArray(disks) ? disks.filter((d) => d && d.total_gb > 0) : [];
  if (list.length === 0) {
    const total = Math.max(0, fallbackTotalGB || 0);
    const free = Math.max(0, fallbackFreeGB || 0);
    const used = Math.max(0, fallbackUsedGB || (total > 0 ? Math.max(0, total - free) : 0));
    const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
    return {
      disks: [],
      count: 0,
      totalUsedGB: used,
      totalSizeGB: total,
      totalFreeGB: free,
      totalPct: pct,
    };
  }
  let totalUsed = 0;
  let totalSize = 0;
  let totalFree = 0;
  let primary: DiskMountInfo | undefined;
  for (const d of list) {
    totalUsed += Math.max(0, d.used_gb || 0);
    totalSize += Math.max(0, d.total_gb || 0);
    totalFree += Math.max(0, d.free_gb || 0);
    if (d.is_primary && !primary) {
      primary = d;
    }
  }
  const totalPct = totalSize > 0 ? Math.min(100, Math.round((totalUsed / totalSize) * 100)) : 0;
  return {
    disks: list,
    count: list.length,
    totalUsedGB: totalUsed,
    totalSizeGB: totalSize,
    totalFreeGB: totalFree,
    totalPct,
    primaryDisk: primary || list[0],
  };
}
