// Typed, corruption-safe preference storage (theme, recent searches, favorites) in the renderer's localStorage.
// Anything that fails to parse or validate is discarded (a copy is kept under a ".corrupt" key) and defaults are used.
export interface Target {
  kind: 'ncbi_gene' | 'uniprot';
  id: string;
}

export interface PrefEntry {
  target: Target;
  label: string;
  sub: string;
  at: number;
}

export interface Prefs {
  version: 1;
  theme: 'light' | 'dark' | 'system';
  recents: PrefEntry[];
  favorites: PrefEntry[];
}

/** A plain object (not null, not an array). */
function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}

/** Checks a stored target; returns a clean copy (unknown keys dropped) or null. */
export function parseTarget(v: unknown): Target | null {
  if (!isRecord(v) || (v.kind !== 'ncbi_gene' && v.kind !== 'uniprot')) return null;
  if (typeof v.id !== 'string' || v.id.length < 1 || v.id.length > 30) return null;
  return { kind: v.kind, id: v.id };
}

/** Checks a stored recent or favorite entry. */
function parseEntry(v: unknown): PrefEntry | null {
  if (!isRecord(v)) return null;
  const target = parseTarget(v.target);
  if (!target || typeof v.label !== 'string' || v.label.length > 80) return null;
  if (typeof v.sub !== 'string' || v.sub.length > 160) return null;
  if (typeof v.at !== 'number' || !Number.isFinite(v.at)) return null;
  return { target, label: v.label, sub: v.sub, at: v.at };
}

/** Checks a list of entries; one bad entry rejects the list (as the stored file is then not ours). */
function parseEntries(v: unknown, max: number): PrefEntry[] | null {
  if (!Array.isArray(v) || v.length > max) return null;
  const out: PrefEntry[] = [];
  for (const x of v) {
    const e = parseEntry(x);
    if (!e) return null;
    out.push(e);
  }
  return out;
}

/** Checks stored preferences; returns a clean copy or null when anything is off. */
export function parsePrefs(v: unknown): Prefs | null {
  if (!isRecord(v) || v.version !== 1) return null;
  if (v.theme !== 'light' && v.theme !== 'dark' && v.theme !== 'system') return null;
  const recents = parseEntries(v.recents, 20);
  const favorites = parseEntries(v.favorites, 200);
  if (!recents || !favorites) return null;
  return { version: 1, theme: v.theme, recents, favorites };
}

const KEY = 'geneexplorer.prefs.v1';
export const DEFAULT_PREFS: Prefs = { version: 1, theme: 'system', recents: [], favorites: [] };

/** Result of loading: the prefs plus whether stored data had to be discarded. */
export interface LoadedPrefs {
  prefs: Prefs;
  recovered: boolean;
}

/** Reads preferences; invalid or unreadable data falls back to defaults and is reported as recovered. */
export function loadPrefs(storage: Pick<Storage, 'getItem' | 'setItem'> = safeStorage()): LoadedPrefs {
  let raw: string | null;
  try {
    raw = storage.getItem(KEY);
  } catch {
    return { prefs: structuredClone(DEFAULT_PREFS), recovered: false };
  }
  if (raw === null) return { prefs: structuredClone(DEFAULT_PREFS), recovered: false };
  try {
    const parsed = parsePrefs(JSON.parse(raw));
    if (parsed) return { prefs: parsed, recovered: false };
  } catch {
    // fall through to recovery
  }
  try {
    storage.setItem(`${KEY}.corrupt`, raw);
  } catch {
    // ignore: storage may be full or blocked
  }
  return { prefs: structuredClone(DEFAULT_PREFS), recovered: true };
}

/** Writes preferences; returns false if storage refused (the app keeps working in memory). */
export function savePrefs(
  prefs: Prefs,
  storage: Pick<Storage, 'getItem' | 'setItem'> = safeStorage(),
): boolean {
  try {
    storage.setItem(KEY, JSON.stringify(prefs));
    return true;
  } catch {
    return false;
  }
}

/** Storage that never throws on access (private mode, quota). */
function safeStorage(): Pick<Storage, 'getItem' | 'setItem'> {
  try {
    return window.localStorage;
  } catch {
    const mem = new Map<string, string>();
    return { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => void mem.set(k, v) };
  }
}

/** Identity key of an entry, used to avoid duplicates. */
export function entryKey(t: Target): string {
  return `${t.kind}:${t.id}`;
}

/** Adds an entry to the front of recents (deduplicated, capped at 20). */
export function addRecent(prefs: Prefs, entry: PrefEntry): Prefs {
  const rest = prefs.recents.filter((r) => entryKey(r.target) !== entryKey(entry.target));
  return { ...prefs, recents: [entry, ...rest].slice(0, 20) };
}

/** Adds or removes a favorite. */
export function toggleFavorite(prefs: Prefs, entry: PrefEntry): Prefs {
  const has = prefs.favorites.some((f) => entryKey(f.target) === entryKey(entry.target));
  return {
    ...prefs,
    favorites: has
      ? prefs.favorites.filter((f) => entryKey(f.target) !== entryKey(entry.target))
      : [entry, ...prefs.favorites].slice(0, 200),
  };
}
