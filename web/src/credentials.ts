import { getStored, persist } from './storage';

// Only used to migrate previous releases. New credentials never go into Web Storage.
export const HTTP_TOKEN_KEY = 'cloud-harness.http-token';
let bearer = '';
const approvalTokens = new Map<string, string>();
let service = '';

export function clientToken() {
  return bearer || getStored(HTTP_TOKEN_KEY) || '';
}

interface Ciphertext { iv: Uint8Array<ArrayBuffer>; data: ArrayBuffer }
interface SealedToken extends Ciphertext { key: CryptoKey; approvals?: Ciphertext }

// Store a structured-cloned, non-exportable browser key and ciphertext atomically.
// Private browsing or an insecure context may allow only in-memory credentials.
function credentialStore(operation: 'get' | 'put' | 'delete' | 'approvals', value?: SealedToken) {
  return new Promise<SealedToken | undefined>((resolve, reject) => {
    const open = indexedDB.open('cloud-harness.credentials', 1);
    open.onupgradeneeded = () => open.result.createObjectStore('tokens');
    open.onerror = () => reject(open.error);
    open.onblocked = () => reject(new Error('凭据存储已被占用'));
    open.onsuccess = () => {
      const db = open.result;
      try {
        const tx = db.transaction('tokens', operation === 'get' ? 'readonly' : 'readwrite');
        const store = tx.objectStore('tokens');
        const read = operation === 'get' || operation === 'approvals' ? store.get('client') : undefined;
        if (operation === 'approvals' && read && value) {
          // A different tab may already have cleared or replaced this login.
          read.onsuccess = () => {
            const current = read.result as SealedToken | undefined;
            if (current && current.iv.every((byte, i) => byte === value.iv[i])) {
              store.put({ ...current, approvals: value.approvals }, 'client');
            }
          };
        }
        if (operation === 'put') store.put(value, 'client');
        if (operation === 'delete') store.delete('client');
        tx.oncomplete = () => resolve(read?.result);
        tx.onabort = () => reject(tx.error);
      } catch (reason) {
        // Some browsers cannot structured-clone a CryptoKey.
        reject(reason);
      } finally {
        db.close();
      }
    };
  });
}

let login: SealedToken | undefined;

export function selectApprovalService(id: string, peers: string[]) {
  if (service !== id) approvalTokens.clear();
  service = id;
  for (const host of approvalTokens.keys()) {
    if (!peers.includes(host)) approvalTokens.delete(host);
  }
}

export function approvalToken(host: string) {
  return approvalTokens.get(host);
}

export async function rememberApproval(host: string, token?: string) {
  if (token) approvalTokens.set(host, token);
  else approvalTokens.delete(host);
  const active = login;
  if (!active || !service) return;
  try {
    const iv = crypto.getRandomValues(new Uint8Array(12));
    const payload = JSON.stringify({ service, tokens: [...approvalTokens] });
    const data = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, active.key, new TextEncoder().encode(payload));
    await credentialStore('approvals', { ...active, approvals: { iv, data } });
  } catch { /* The decision was already submitted. Keep this page's verified credential. */ }
}

export async function setClientToken(token: string) {
  approvalTokens.clear();
  login = undefined;
  service = '';
  bearer = token;
  persist(HTTP_TOKEN_KEY, null);
  if (!globalThis.indexedDB) return false;
  if (!token) {
    await credentialStore('delete');
    return true;
  }
  try {
    const key = await crypto.subtle.generateKey({ name: 'AES-GCM', length: 256 }, false, ['encrypt', 'decrypt']);
    const iv = crypto.getRandomValues(new Uint8Array(12));
    const data = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, key, new TextEncoder().encode(token));
    await credentialStore('put', { key, iv, data });
    login = { key, iv, data };
    return true;
  } catch {
    await credentialStore('delete').catch(() => undefined);
    return false;
  }
}

export async function restoreClientToken() {
  const legacy = getStored(HTTP_TOKEN_KEY);
  if (legacy) return setClientToken(legacy);
  if (window.__cloudHarnessDesktopToken || !globalThis.indexedDB) return;
  try {
    const sealed = await credentialStore('get');
    if (sealed) {
      const data = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: sealed.iv }, sealed.key, sealed.data);
      bearer = new TextDecoder().decode(data);
      login = sealed;
      if (sealed.approvals) {
        const { iv, data } = sealed.approvals;
        const plain = await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, sealed.key, data);
        const saved = JSON.parse(new TextDecoder().decode(plain));
        service = saved.service;
        for (const [host, token] of saved.tokens) approvalTokens.set(host, token);
      }
    }
  } catch { /* A missing browser key requires reconnecting through settings. */ }
}
