export function getStored(key: string) {
  try { return localStorage.getItem(key); } catch { return null; }
}

export function persist(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
    return true;
  } catch {
    return false;
  }
}

// Only change keys edited in this tab. Older clients use the same JSON table.
export function mergeTable<T>(key: string, previous: Record<string, T>, current: Record<string, T>) {
  const changed = Object.keys(current).filter(id => previous[id] !== current[id]);
  const removed = Object.keys(previous).filter(id => !Object.hasOwn(current, id));
  if (!changed.length && !removed.length) return;
  let latest: Record<string, T> = {};
  try {
    const saved = JSON.parse(getStored(key) || '{}');
    if (saved && typeof saved === 'object' && !Array.isArray(saved)) latest = saved;
  } catch { /* Replace invalid storage on the next edit. */ }
  for (const id of removed) delete latest[id];
  for (const id of changed) latest[id] = current[id];
  persist(key, JSON.stringify(latest));
}
