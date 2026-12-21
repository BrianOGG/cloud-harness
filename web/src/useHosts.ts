import { useCallback, useEffect, useRef, useState } from 'react';
import { botApi, botError, hostOrigin, type BotConfig, type BotPatch, type Host } from './botApi';
import { getStored, persist } from './storage';
import { selectApprovalService } from './credentials';

const BOOKMARKS = 'cloud-harness.web-hosts';
const MAIN = 'cloud-harness.main-bot';
const LOCAL_MAIN = 'cloud-harness.local-main-bot';

function bookmarks(): Host[] {
  try {
    const rows = JSON.parse(getStored(BOOKMARKS) || '[]');
    return rows.filter((row: Host) => typeof row.id === 'string' && typeof row.name === 'string' && hostOrigin(row.url));
  } catch { return []; }
}

export function hostChoices(config: BotConfig | undefined, saved: Host[], origin: string) {
  const hosts: Host[] = [{ id: config?.id || '', name: config?.name || new URL(origin).host, url: origin }];
  for (const host of [...config?.peers || [], ...saved]) {
    const url = hostOrigin(host.url);
    if (!url || hosts.some(row => row.url === url || (host.id && row.id === host.id))) continue;
    hosts.push({ id: host.id, name: host.name || new URL(url).host, url });
  }
  return hosts;
}

export function navigateHost(host: Host, bot = false, mainId?: string) {
  const origin = hostOrigin(host.url);
  if (!origin || origin === window.location.origin) return;
  // A fresh document on the target origin owns all auth, drafts and API traffic.
  const link = document.createElement('a');
  const url = new URL('/ui/', origin);
  if (bot) url.hash = 'bot=' + encodeURIComponent(host.id);
  else if (mainId && host.id) url.hash = new URLSearchParams({ work: host.id, main: mainId }).toString();
  link.href = url.href;
  link.rel = 'noreferrer noopener';
  link.click();
}

export function useHosts(revision: number) {
  const [saved, setSaved] = useState(bookmarks);
  const [config, setConfig] = useState<BotConfig>();
  const [fallback, setFallback] = useState(() => getStored(MAIN) || '');
  const [localMain, setLocalMain] = useState(() => getStored(LOCAL_MAIN) || '');
  const [handoff, setHandoff] = useState(() => new URLSearchParams(window.location.hash.slice(1)));
  const [error, setError] = useState('');
  const [loadedRevision, setLoadedRevision] = useState(-1);
  const loading = loadedRevision !== revision;
  const generation = useRef(0);
  const update = useCallback((value: BotConfig) => {
    if (!value?.id || typeof value.enabled !== 'boolean') throw new Error('无效的服务配置');
    selectApprovalService(value.id, (value.peers || []).map(peer => peer.id));
    setConfig({ ...value, peers: value.peers || [] });
    if (value.main_id) {
      setFallback(value.main_id);
      persist(MAIN, value.main_id);
    }
    setError('');
  }, []);
  const refresh = useCallback(async (signal?: AbortSignal) => {
    const request = ++generation.current;
    try {
      const value = await botApi.config(signal);
      if (!signal?.aborted && generation.current === request) update(value);
    } catch (reason) {
      if (!signal?.aborted && generation.current === request) {
        setConfig(undefined);
        setError(botError(reason));
      }
    } finally {
      if (!signal?.aborted && generation.current === request) setLoadedRevision(revision);
    }
  }, [update, revision]);
  useEffect(() => {
    const abort = new AbortController();
    const reconnect = () => { void refresh(abort.signal); };
    reconnect();
    window.addEventListener('online', reconnect);
    window.addEventListener('focus', reconnect);
    return () => {
      abort.abort();
      window.removeEventListener('online', reconnect);
      window.removeEventListener('focus', reconnect);
    };
  }, [refresh, revision]);

  const hosts = hostChoices(config, saved, window.location.origin);
  // Preserve the selected assistant across development-host switches only
  // when both IDs are recognized here. A URL never supplies a host address.
  const incoming = handoff.get('work') === config?.id ? handoff.get('main') : '';
  const mainId = hosts.find(host => host.id === incoming)?.id || localMain || config?.main_id || fallback || config?.id;
  const main = mainId ? hosts.find(host => host.id === mainId) : undefined;
  async function patch(value: BotPatch) {
    if (value.main_id && !hosts.some(host => host.id === value.main_id)) throw new Error('未知的助手主机');
    if (value.main_id && value.main_id !== config?.id && !config?.peers.some(peer => peer.id === value.main_id)) {
      // An unpaired bookmark is a browser preference. Avoid publishing its ID to the service.
      persist(LOCAL_MAIN, value.main_id);
      setLocalMain(value.main_id);
      setHandoff(new URLSearchParams());
      return;
    }
    if (!config) throw new Error('服务连接已断开');
    const request = ++generation.current;
    const next = await botApi.patch(value);
    if (request !== generation.current) return;
    update(next);
    if (value.main_id) {
      persist(LOCAL_MAIN, null);
      setLocalMain('');
      setHandoff(new URLSearchParams());
    }
  }
  function save(rows: Host[]) {
    if (!persist(BOOKMARKS, JSON.stringify(rows))) return false;
    if (localMain && !rows.some(host => host.id === localMain)) {
      persist(LOCAL_MAIN, null);
      setLocalMain('');
    }
    setSaved(rows);
    return true;
  }
  return { config, hosts, main, mainId, saved, save, loading, error, refresh, patch };
}

export type Hosts = ReturnType<typeof useHosts>;
