export interface QuickDirItem {
  label: string;
  path: string;
}

const CUSTOM_QUICK_DIRS_PREFIX = 'jasna_custom_quick_dirs::';
const DIR_HISTORY_PREFIX = 'jasna_dir_history::';
const MAX_CUSTOM_QUICK_DIRS = 20;
const MAX_DIR_HISTORY = 6;

export function normalizeQuickDirPath(raw: string): string {
  const trimmed = (raw || '').trim().replace(/\/+/g, '/');
  if (!trimmed) return '';
  if (!trimmed.startsWith('/') && !trimmed.startsWith('~')) return '';
  if (trimmed === '/' || trimmed === '~') return trimmed;
  return trimmed.replace(/\/+$/, '') || '/';
}

export function defaultQuickDirLabel(dirPath: string): string {
  const norm = normalizeQuickDirPath(dirPath);
  if (!norm) return '';
  if (norm === '/') return '根目录 /';
  if (norm === '~') return '主目录 ~';
  if (norm === '/content/drive/MyDrive') return 'Google Drive';
  const last = norm.split('/').filter(Boolean).pop();
  return last || norm;
}

export function formatCompactDirPath(rawPath: string, maxLen = 28): string {
  const norm = normalizeQuickDirPath(rawPath);
  if (!norm) return (rawPath || '').trim();
  if (norm.length <= maxLen) return norm;
  const parts = norm.split('/').filter(Boolean);
  if (parts.length >= 2) {
    const tail2 = `…/${parts[parts.length - 2]}/${parts[parts.length - 1]}`;
    if (tail2.length <= maxLen) return tail2;
  }
  if (parts.length >= 1) {
    return `…/${parts[parts.length - 1]}`;
  }
  return norm;
}

function getStorageKey(prefix: string, session: string): string {
  return `${prefix}${(session || '').trim() || 'default'}`;
}

export function loadCustomQuickDirs(session: string): QuickDirItem[] {
  try {
    const raw = localStorage.getItem(getStorageKey(CUSTOM_QUICK_DIRS_PREFIX, session));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const seen = new Set<string>();
    const out: QuickDirItem[] = [];
    for (const item of parsed) {
      if (!item || typeof item !== 'object') continue;
      const p = normalizeQuickDirPath(String((item as QuickDirItem).path || ''));
      if (!p || seen.has(p)) continue;
      seen.add(p);
      const rawLabel = typeof (item as QuickDirItem).label === 'string' ? (item as QuickDirItem).label.trim() : '';
      out.push({ label: rawLabel || defaultQuickDirLabel(p), path: p });
    }
    return out.slice(0, MAX_CUSTOM_QUICK_DIRS);
  } catch {
    return [];
  }
}

function saveCustomQuickDirs(session: string, items: QuickDirItem[]): QuickDirItem[] {
  const normalized = items.slice(0, MAX_CUSTOM_QUICK_DIRS);
  try {
    localStorage.setItem(getStorageKey(CUSTOM_QUICK_DIRS_PREFIX, session), JSON.stringify(normalized));
  } catch {
    // ignore storage errors
  }
  return normalized;
}

export function addCustomQuickDir(session: string, rawPath: string, rawLabel?: string): QuickDirItem[] {
  const path = normalizeQuickDirPath(rawPath);
  if (!path) return loadCustomQuickDirs(session);
  const label = (rawLabel || '').trim() || defaultQuickDirLabel(path);
  const prev = loadCustomQuickDirs(session).filter((item) => item.path !== path);
  return saveCustomQuickDirs(session, [...prev, { label, path }]);
}

export function removeCustomQuickDir(session: string, rawPath: string): QuickDirItem[] {
  const path = normalizeQuickDirPath(rawPath);
  if (!path) return loadCustomQuickDirs(session);
  const next = loadCustomQuickDirs(session).filter((item) => item.path !== path);
  return saveCustomQuickDirs(session, next);
}

export function loadDirHistory(session: string): string[] {
  try {
    const raw = localStorage.getItem(getStorageKey(DIR_HISTORY_PREFIX, session));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const entry of parsed) {
      if (typeof entry !== 'string') continue;
      const norm = normalizeQuickDirPath(entry);
      if (!norm || seen.has(norm)) continue;
      seen.add(norm);
      out.push(norm);
    }
    return out.slice(0, MAX_DIR_HISTORY);
  } catch {
    return [];
  }
}

function saveDirHistory(session: string, list: string[]): string[] {
  const next = list.slice(0, MAX_DIR_HISTORY);
  try {
    localStorage.setItem(getStorageKey(DIR_HISTORY_PREFIX, session), JSON.stringify(next));
  } catch {
    // ignore storage errors
  }
  return next;
}

export function recordDirHistory(session: string, rawPath: string, excludePaths?: string[]): string[] {
  const norm = normalizeQuickDirPath(rawPath);
  if (!norm || norm === '/' || norm === '~') return loadDirHistory(session);
  if (excludePaths && excludePaths.length > 0) {
    const excluded = new Set(
      excludePaths.map((p) => normalizeQuickDirPath(p)).filter(Boolean)
    );
    if (excluded.has(norm)) return loadDirHistory(session);
  }
  const prev = loadDirHistory(session).filter((p) => p !== norm);
  return saveDirHistory(session, [norm, ...prev]);
}

export function removeDirHistoryItem(session: string, rawPath: string): string[] {
  const norm = normalizeQuickDirPath(rawPath);
  if (!norm) return loadDirHistory(session);
  return saveDirHistory(session, loadDirHistory(session).filter((p) => p !== norm));
}

export function clearDirHistory(session: string): string[] {
  return saveDirHistory(session, []);
}

export function getBuiltinQuickDirs(session: string, extraDirs?: QuickDirItem[]): QuickDirItem[] {
  const isNonColab = session.startsWith('ssh::') || session.startsWith('local::');
  const seen = new Set<string>();
  const out: QuickDirItem[] = [];
  const pushItem = (rawLabel: string, rawPath: string) => {
    const path = normalizeQuickDirPath(rawPath);
    if (!path || seen.has(path)) return;
    seen.add(path);
    out.push({ label: rawLabel.trim() || defaultQuickDirLabel(path), path });
  };

  for (const extra of extraDirs || []) {
    pushItem(extra.label, extra.path);
  }

  if (!isNonColab) {
    pushItem('/content', '/content');
    pushItem('/content/inputs', '/content/inputs');
    pushItem('/content/outputs', '/content/outputs');
    pushItem('Google Drive', '/content/drive/MyDrive');
  }
  pushItem('根目录 /', '/');
  return out;
}
