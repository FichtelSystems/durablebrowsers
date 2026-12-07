// The page never holds a secret that a script of its origin could read and send on: for a short bearer
// it signs a nonce of the daemon's and the daemon's address, and the daemon takes that only on the
// address the login was registered on.

/* What the page keeps of its login: the login's id and the key, which may sign but never be read. */
export interface HeldLogin {
  id: string;
  key: CryptoKey;
}

export interface KeyStore {
  load(): Promise<HeldLogin | null>;
  save(held: HeldLogin): Promise<void>;
  clear(id: string): Promise<void>;
}

const SESSION_DOMAIN = 'durablebrowsers session v1\x00';

export const sessionMessage = (id: string, nonce: string, addr: string) => `${SESSION_DOMAIN}${id}\x00${nonce}\x00${addr}`;

export const b64url = (b: ArrayBuffer | Uint8Array) =>
  btoa(String.fromCharCode(...new Uint8Array(b)))
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '');

const ECDSA = { name: 'ECDSA', namedCurve: 'P-256' } as const;

export async function newLoginKey(): Promise<{ key: CryptoKey; publicKey: string }> {
  const pair = await crypto.subtle.generateKey(ECDSA, false, ['sign', 'verify']);
  return { key: pair.privateKey, publicKey: b64url(await crypto.subtle.exportKey('spki', pair.publicKey)) };
}

export async function signSession(held: HeldLogin, nonce: string, addr: string): Promise<string> {
  const sig = await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, held.key, new TextEncoder().encode(sessionMessage(held.id, nonce, addr)));
  return b64url(sig);
}

/* The daemon's address as the page's own origin names it ("127.0.0.1:4330"), for the signature. */
export function daemonAddr(origin: string): string {
  const u = new URL(origin);
  return `${u.hostname}:${u.port || (u.protocol === 'https:' ? '443' : '80')}`;
}

/*
 The page registers none: one there was left by a stranger that held the daemon's port, and would run
 in the page's origin.
 */
export function forgetServiceWorkers(nav: { serviceWorker?: { getRegistrations(): Promise<readonly { unregister(): Promise<boolean> }[]> } }) {
  nav.serviceWorker?.getRegistrations().then(
    (all) => all.forEach((r) => void r.unregister().catch(() => {})),
    () => {},
  );
}

export const LEGACY_LOGIN_ITEM = 'durablebrowsers.login';

export function forgetLegacyLogin(storage: Pick<Storage, 'removeItem'>) {
  try {
    storage.removeItem(LEGACY_LOGIN_ITEM);
  } catch {
  }
}

const DB = 'durablebrowsers';
const STORE = 'login';
const CURRENT = 'current';

export function indexedKeys(idb: IDBFactory = indexedDB): KeyStore {
  const open = () =>
    new Promise<IDBDatabase>((resolve, reject) => {
      const r = idb.open(DB, 1);
      r.onupgradeneeded = () => r.result.createObjectStore(STORE);
      r.onsuccess = () => resolve(r.result);
      r.onerror = () => reject(r.error);
    });
  async function run<T>(mode: IDBTransactionMode, f: (s: IDBObjectStore) => IDBRequest<T>): Promise<T> {
    const db = await open();
    try {
      return await new Promise<T>((resolve, reject) => {
        const tx = db.transaction(STORE, mode);
        const req = f(tx.objectStore(STORE));
        tx.oncomplete = () => resolve(req.result);
        tx.onerror = () => reject(tx.error);
        tx.onabort = () => reject(tx.error);
      });
    } finally {
      db.close();
    }
  }
  return {
    async load() {
      const v = (await run('readonly', (s) => s.get(CURRENT))) as Partial<HeldLogin> | undefined;
      return v && typeof v.id === 'string' && v.key instanceof CryptoKey ? { id: v.id, key: v.key } : null;
    },
    save: async (held) => void (await run('readwrite', (s) => s.put(held, CURRENT))),
    clear: async (id) =>
      void (await run('readwrite', (s) => {
        const r = s.get(CURRENT);
        r.onsuccess = () => {
          if ((r.result as Partial<HeldLogin> | undefined)?.id === id) s.delete(CURRENT);
        };
        return r;
      })),
  };
}
