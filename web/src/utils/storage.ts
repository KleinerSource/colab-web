import type { DiskMountInfo, RcloneQuota, StorageTargetCapacity } from '../types';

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

export function formatBytesHuman(bytes: number, decimals = 1): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  if (safe === 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const idx = Math.min(units.length - 1, Math.floor(Math.log(safe) / Math.log(1024)));
  const val = safe / Math.pow(1024, idx);
  return `${val.toFixed(idx <= 1 ? 0 : decimals)} ${units[idx]}`;
}

export function formatBytesCompact(bytes: number): string {
  const safe = Math.max(0, Number.isFinite(bytes) ? bytes : 0);
  const tb = 1024 * 1024 * 1024 * 1024;
  const gb = 1024 * 1024 * 1024;
  const mb = 1024 * 1024;
  const kb = 1024;
  if (safe >= tb) return `${(safe / tb).toFixed(1)}T`;
  if (safe >= gb) {
    const val = safe / gb;
    return `${val >= 10 ? Math.round(val) : val.toFixed(1)}G`;
  }
  if (safe >= mb) return `${Math.round(safe / mb)}M`;
  if (safe >= kb) return `${Math.round(safe / kb)}K`;
  return `${Math.round(safe)}B`;
}

export interface StorageTargetSummary {
  key: string;
  kind: 'rclone' | 'drive_mount' | 'local_dir' | string;
  kindLabel: string;
  badgeLabel: '上传盘';
  target: string;
  displayTarget: string;
  mountPoint?: string;
  total: number;
  used: number;
  free: number;
  pct: number;
  isCritical: boolean;
  isLow: boolean;
  isActive: boolean;
  isCloud: boolean;
  valueText: string;
  tooltipText: string;
}

export function cleanMountPath(raw?: string | null): string {
  const s = (raw || '').trim();
  if (!s) return '';
  if (s === '/') return '/';
  return s.replace(/\/+$/, '');
}

export function isSameMountPoint(a?: string | null, b?: string | null): boolean {
  const ca = cleanMountPath(a);
  const cb = cleanMountPath(b);
  return Boolean(ca && cb && ca === cb);
}

export function resolveOutputDiskMount(
  outputDir?: string | null,
  disks?: Array<Pick<DiskMountInfo, 'mount_point'>> | null,
  username?: string | null,
): string | undefined {
  let raw = (outputDir || '').trim();
  if (!raw || !Array.isArray(disks) || disks.length === 0) {
    return undefined;
  }
  if (raw === '~' || raw.startsWith('~/')) {
    const user = (username || '').trim();
    if (!user) return undefined;
    const home = user === 'root' ? '/root' : `/home/${user}`;
    raw = raw === '~' ? home : `${home}/${raw.slice(2)}`;
  }
  if (!raw.startsWith('/')) {
    return undefined;
  }
  const cleaned = cleanMountPath(raw) || '/';
  let bestMount: string | undefined;
  let bestLen = -1;
  for (const d of disks) {
    const mp = cleanMountPath(d?.mount_point);
    if (!mp) continue;
    const matched = mp === '/' ? cleaned.startsWith('/') : cleaned === mp || cleaned.startsWith(`${mp}/`);
    if (matched && mp.length > bestLen) {
      bestMount = mp;
      bestLen = mp.length;
    }
  }
  return bestMount;
}

function formatStorageTargetDisplay(kind: string, target: string, mountPoint?: string): string {
  const t = (target || '').trim();
  const mp = cleanMountPath(mountPoint);
  if (kind === 'drive_mount') {
    if (t.startsWith('/content/drive/MyDrive')) {
      const sub = t.slice('/content/drive/MyDrive'.length).replace(/^\/+/, '');
      return sub ? `GD:/MyDrive/${sub}` : 'GD:/MyDrive';
    }
    if (t.startsWith('/content/drive')) {
      const sub = t.slice('/content/drive'.length).replace(/^\/+/, '');
      return sub ? `GD:/${sub}` : 'GD:/content/drive';
    }
    return t || 'GD:/MyDrive';
  }
  if (kind === 'local_dir') {
    if (mp && mp !== '/') {
      return mp;
    }
    return t || mp || '/';
  }
  return t || 'gdrive:';
}

function resolveStorageKindLabel(kind: string, fallback?: string): string {
  if (kind === 'drive_mount') return 'GD 直连';
  if (kind === 'rclone') return 'rclone';
  if (kind === 'local_dir') return '本地归档';
  return (fallback || '').trim() || '上传盘';
}

export function summarizeStorageTargets(
  targets?: StorageTargetCapacity[] | null,
  fallbackRclone?: RcloneQuota | null,
): StorageTargetSummary[] {
  const list: StorageTargetCapacity[] = Array.isArray(targets)
    ? targets.filter((t) => Boolean(t && t.has_quota))
    : [];

  if (list.length === 0 && fallbackRclone && fallbackRclone.has_quota) {
    list.push({
      kind: 'rclone',
      label: 'rclone',
      target: (fallbackRclone.remote || '').trim() || 'gdrive:',
      total_bytes: fallbackRclone.total_bytes,
      used_bytes: fallbackRclone.used_bytes,
      free_bytes: fallbackRclone.free_bytes,
      has_quota: true,
      updated_at: fallbackRclone.updated_at,
    });
  }

  return list.map((item, idx) => {
    const kind = (item.kind || 'rclone').trim();
    const target = (item.target || '').trim() || (kind === 'rclone' ? 'gdrive:' : '/');
    const mp = cleanMountPath(item.mount_point);
    const total = Math.max(0, item.total_bytes || 0);
    const used = Math.max(0, item.used_bytes || 0);
    const free = Math.max(0, item.free_bytes || 0);
    const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
    const isCritical = pct >= 95;
    const isLow = pct >= 85 || (free > 0 && free < 10 * 1024 * 1024 * 1024);
    const valueText =
      total > 0
        ? `${formatBytesCompact(used)}/${formatBytesCompact(total)} (剩${formatBytesCompact(free)})`
        : `已用 ${formatBytesCompact(used)}${free > 0 ? ` (剩${formatBytesCompact(free)})` : ''}`;
    const kindLabel = resolveStorageKindLabel(kind, item.label);
    const displayTarget = formatStorageTargetDisplay(kind, target, mp);
    const mpSuffix = mp && mp !== target ? ` [${mp}]` : '';
    const tooltipText = `上传盘 (${kindLabel}) · ${target}${mpSuffix} · 已用 ${formatBytesHuman(used)}${
      total > 0 ? ` / 总计 ${formatBytesHuman(total)}` : ''
    } · 剩余 ${formatBytesHuman(free)}`;

    return {
      key: `${kind}:${target}:${idx}`,
      kind,
      kindLabel,
      badgeLabel: '上传盘',
      target,
      displayTarget,
      mountPoint: mp || undefined,
      total,
      used,
      free,
      pct,
      isCritical,
      isLow,
      isActive: Boolean(item.is_active),
      isCloud: kind === 'rclone' || kind === 'drive_mount',
      valueText,
      tooltipText,
    };
  });
}

export function isDiskStorageTarget(
  mountPoint: string,
  targets: StorageTargetSummary[],
): StorageTargetSummary | undefined {
  const mp = cleanMountPath(mountPoint);
  if (!mp) return undefined;
  return targets.find((t) => t.kind === 'local_dir' && cleanMountPath(t.mountPoint) === mp);
}

export interface LocalStorageDiskSummary {
  displayTarget: string;
  mountPoint?: string;
  used: number;
  total: number;
  free: number;
  pct: number;
  isCritical: boolean;
  isLow: boolean;
  valueText: string;
  tooltipText: string;
}

export function resolveStorageDiskSummary(
  diskSummary: DiskSummary,
  outputDiskMount?: string,
  outputDir?: string,
): LocalStorageDiskSummary | null {
  const matchedDisk =
    (outputDiskMount
      ? diskSummary.disks.find((d) => isSameMountPoint(d.mount_point, outputDiskMount))
      : undefined) || diskSummary.primaryDisk;

  const used = matchedDisk ? Math.max(0, matchedDisk.used_gb || 0) : Math.max(0, diskSummary.totalUsedGB || 0);
  const total = matchedDisk ? Math.max(0, matchedDisk.total_gb || 0) : Math.max(0, diskSummary.totalSizeGB || 0);
  const free = matchedDisk ? Math.max(0, matchedDisk.free_gb || 0) : Math.max(0, diskSummary.totalFreeGB || 0);

  if (total <= 0 && free <= 0) {
    return null;
  }

  const mp = cleanMountPath(matchedDisk?.mount_point || outputDiskMount);
  const trimmedOutput = (outputDir || '').trim();
  const displayTarget = mp && mp !== '/' ? mp : trimmedOutput || mp || '/';
  const pct = total > 0 ? Math.min(100, Math.round((used / total) * 100)) : 0;
  const isCritical = pct >= 95;
  const isLow = pct >= 85 || (free > 0 && free < 10);
  const valueText =
    total > 0
      ? `${formatStorageCompactGB(used)}/${formatStorageCompactGB(total)} (剩${formatStorageCompactGB(free)})`
      : `剩${formatStorageCompactGB(free)}`;
  const mpSuffix = mp && mp !== displayTarget ? ` [${mp}]` : '';
  const tooltipText = `存储盘 · ${displayTarget}${mpSuffix} · 已用 ${formatStorageGB(used)}${
    total > 0 ? ` / 总计 ${formatStorageGB(total)}` : ''
  } · 剩余可用 ${formatStorageGB(free)}`;

  return {
    displayTarget,
    mountPoint: mp || undefined,
    used,
    total,
    free,
    pct,
    isCritical,
    isLow,
    valueText,
    tooltipText,
  };
}
