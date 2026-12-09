import type { ManagedTask, ManagedTaskState } from '../types';

export type FileJasnaTaskStatus = 'running' | 'queued' | 'completed';

export interface FileJasnaTaskMatch {
  status: FileJasnaTaskStatus;
  taskId: string;
  progress?: number;
  assignedNodeName?: string;
  title?: string;
}

export interface FileJasnaTaskIndex {
  localPaths: Map<string, FileJasnaTaskMatch>;
  rclonePaths: Map<string, FileJasnaTaskMatch>;
  driveMountRelPaths: Map<string, FileJasnaTaskMatch>;
  rcloneRelPaths: Map<string, FileJasnaTaskMatch>;
  dirPaths: Map<string, FileJasnaTaskMatch>;
}

const STATUS_RANK: Record<FileJasnaTaskStatus, number> = {
  completed: 1,
  queued: 2,
  running: 3,
};

const TERMINAL_STAGES = new Set(['succeeded', 'failed', 'cancelled']);

export function normalizePosixPath(raw?: string | null): string {
  let s = (raw || '').trim();
  if (!s) return '';
  s = s.replace(/\\/g, '/');
  const isAbs = s.startsWith('/');
  const parts: string[] = [];
  for (const part of s.split('/')) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (parts.length > 0 && parts[parts.length - 1] !== '..') {
        parts.pop();
      } else if (!isAbs) {
        parts.push('..');
      }
      continue;
    }
    parts.push(part);
  }
  const joined = (isAbs ? '/' : '') + parts.join('/');
  return joined || (isAbs ? '/' : '');
}

export function splitNormalizedRclonePath(raw?: string | null): { full: string; rel: string } | null {
  const s = (raw || '').trim();
  if (!s) return null;
  const idx = s.indexOf(':');
  if (idx <= 0) return null;
  const remote = s.slice(0, idx).trim().toLowerCase();
  const subRaw = s.slice(idx + 1).trim().replace(/\\/g, '/').replace(/^\/+/, '');
  const rel = normalizePosixPath(subRaw);
  if (!remote || !rel || rel === '.') return null;
  return {
    full: `${remote}:${rel}`,
    rel,
  };
}

export function extractDriveMountRelPath(posixPath: string): string {
  if (!posixPath) return '';
  const lower = posixPath.toLowerCase();
  const prefixes = ['/content/drive/mydrive/', '/content/drive/my drive/'];
  for (const prefix of prefixes) {
    if (lower.startsWith(prefix)) {
      const rel = posixPath.slice(prefix.length).replace(/^\/+/, '');
      return rel && rel !== '.' ? rel : '';
    }
  }
  return '';
}

function statusFromTaskState(state?: ManagedTaskState | string): FileJasnaTaskStatus | null {
  switch ((state || '').toLowerCase()) {
    case 'running':
    case 'dispatching':
      return 'running';
    case 'pending':
    case 'paused':
      return 'queued';
    case 'succeeded':
      return 'completed';
    default:
      return null;
  }
}

function statusFromItemStage(stage: string | undefined, taskStatus: FileJasnaTaskStatus): FileJasnaTaskStatus | null {
  const st = (stage || '').trim().toLowerCase();
  if (!st) return taskStatus;
  if (st === 'failed' || st === 'cancelled') return null;
  if (st === 'succeeded') return 'completed';
  if (st === 'pending' || st === 'queued' || st === 'waiting') {
    return taskStatus === 'completed' ? 'completed' : 'queued';
  }
  if (!TERMINAL_STAGES.has(st)) {
    return taskStatus === 'queued' ? 'queued' : 'running';
  }
  return taskStatus;
}

function recordMatch(map: Map<string, FileJasnaTaskMatch>, key: string, candidate: FileJasnaTaskMatch): void {
  if (!key) return;
  const prev = map.get(key);
  if (!prev) {
    map.set(key, candidate);
    return;
  }
  const prevRank = STATUS_RANK[prev.status];
  const nextRank = STATUS_RANK[candidate.status];
  if (nextRank > prevRank) {
    map.set(key, candidate);
    return;
  }
  if (nextRank === prevRank && (candidate.progress ?? 0) > (prev.progress ?? 0)) {
    map.set(key, candidate);
  }
}

function pickHigherMatch(
  a: FileJasnaTaskMatch | null | undefined,
  b: FileJasnaTaskMatch | null | undefined
): FileJasnaTaskMatch | null {
  if (!a) return b || null;
  if (!b) return a;
  return STATUS_RANK[b.status] > STATUS_RANK[a.status] ? b : a;
}

export function buildFileJasnaTaskIndex(tasks?: ManagedTask[] | null): FileJasnaTaskIndex {
  const index: FileJasnaTaskIndex = {
    localPaths: new Map(),
    rclonePaths: new Map(),
    driveMountRelPaths: new Map(),
    rcloneRelPaths: new Map(),
    dirPaths: new Map(),
  };
  if (!tasks || tasks.length === 0) return index;

  const addLocal = (rawPath: string | undefined, match: FileJasnaTaskMatch) => {
    const clean = normalizePosixPath(rawPath);
    if (!clean) return;
    recordMatch(index.localPaths, clean, match);
    const driveRel = extractDriveMountRelPath(clean);
    if (driveRel) {
      recordMatch(index.driveMountRelPaths, driveRel, match);
    }
  };

  const addRclone = (rawPath: string | undefined, match: FileJasnaTaskMatch) => {
    const parsed = splitNormalizedRclonePath(rawPath);
    if (!parsed) return;
    recordMatch(index.rclonePaths, parsed.full, match);
    recordMatch(index.rcloneRelPaths, parsed.rel, match);
  };

  for (const t of tasks) {
    const taskStatus = statusFromTaskState(t.state);
    if (!taskStatus) continue;

    const baseMatch: FileJasnaTaskMatch = {
      status: taskStatus,
      taskId: t.id,
      progress: taskStatus === 'running' ? t.progress : undefined,
      assignedNodeName: t.assigned_node_name || t.assigned_node || undefined,
      title: t.title || undefined,
    };

    const isDirTask = (t.input_source || '').trim().toLowerCase() === 'dir';
    if (isDirTask && t.input_dir) {
      const cleanDir = normalizePosixPath(t.input_dir);
      if (cleanDir) {
        recordMatch(index.dirPaths, cleanDir, baseMatch);
      }
    }

    if (t.input_items && t.input_items.length > 0) {
      const aligned = Boolean(t.items && t.items.length === t.input_items.length);
      for (let i = 0; i < t.input_items.length; i++) {
        const inp = t.input_items[i];
        const subStatus = aligned
          ? statusFromItemStage(t.items?.[i]?.stage, taskStatus)
          : taskStatus;
        if (!subStatus) continue;
        const itemMatch: FileJasnaTaskMatch = {
          status: subStatus,
          taskId: t.id,
          progress: subStatus === 'running' ? (t.items?.[i]?.progress ?? t.progress) : undefined,
          assignedNodeName: baseMatch.assignedNodeName,
          title: baseMatch.title,
        };
        if (inp.path) addLocal(inp.path, itemMatch);
        if (inp.rclone_path) addRclone(inp.rclone_path, itemMatch);
      }
    } else if (t.input_item) {
      if (t.input_item.path) addLocal(t.input_item.path, baseMatch);
      if (t.input_item.rclone_path) addRclone(t.input_item.rclone_path, baseMatch);
    }

    if (t.items && t.items.length > 0) {
      for (const sub of t.items) {
        const subStatus = statusFromItemStage(sub.stage, taskStatus);
        if (!subStatus) continue;
        const subMatch: FileJasnaTaskMatch = {
          status: subStatus,
          taskId: t.id,
          progress: subStatus === 'running' ? (sub.progress ?? t.progress) : undefined,
          assignedNodeName: baseMatch.assignedNodeName,
          title: baseMatch.title,
        };
        if (sub.input_path) addLocal(sub.input_path, subMatch);
        if (subStatus === 'running' || subStatus === 'completed') {
          if (sub.output_path) addLocal(sub.output_path, subMatch);
          if (sub.remote_path) addRclone(sub.remote_path, subMatch);
        }
      }
    }

    if (taskStatus === 'running' || taskStatus === 'completed') {
      if (!isDirTask && t.output_path) {
        addLocal(t.output_path, baseMatch);
      }
      if (t.remote_path) {
        addRclone(t.remote_path, baseMatch);
      }
    }
  }

  return index;
}

export function lookupFileJasnaTask(
  index: FileJasnaTaskIndex,
  entry: { path: string; is_dir: boolean },
  kind: 'local' | 'rclone'
): FileJasnaTaskMatch | null {
  if (!entry.path) return null;
  if (kind === 'local') {
    const clean = normalizePosixPath(entry.path);
    if (!clean) return null;
    if (entry.is_dir) {
      return index.dirPaths.get(clean) || null;
    }
    const direct = index.localPaths.get(clean);
    const driveRel = extractDriveMountRelPath(clean);
    const cross = driveRel ? index.rcloneRelPaths.get(driveRel) : undefined;
    return pickHigherMatch(direct, cross);
  }

  if (entry.is_dir) return null;
  const parsed = splitNormalizedRclonePath(entry.path);
  if (!parsed) return null;
  const direct = index.rclonePaths.get(parsed.full);
  const cross = index.driveMountRelPaths.get(parsed.rel);
  return pickHigherMatch(direct, cross);
}

export function formatFileJasnaTaskTooltip(match: FileJasnaTaskMatch): string {
  const nodePart = match.assignedNodeName ? ` · 节点 ${match.assignedNodeName}` : '';
  switch (match.status) {
    case 'running': {
      const pct = match.progress !== undefined && match.progress > 0 && match.progress < 100
        ? ` (${Math.round(match.progress)}%)`
        : '';
      return `Jasna 修复中${pct}${nodePart}`;
    }
    case 'queued':
      return `Jasna 队列中${nodePart || ' · 等待算力节点'}`;
    case 'completed':
      return `Jasna 已完成修复${nodePart}`;
  }
}
