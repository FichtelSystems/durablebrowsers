// The page never holds a secret that a script of its origin could read and send on: for a short bearer
// it signs a nonce of the daemon's and the daemon's address, and the daemon takes that only on the
// address the login was registered on.

/*
 What the page keeps of its login: the login's id, the key, which may sign but never be read, the public
 key of the daemon that took the login (what every proof of the daemon is checked with), and who made it.
 */
export interface HeldLogin {
  id: string;
  key: CryptoKey;
  daemon: CryptoKey;
  madeBy: 'page' | 'window';
}

export interface KeyStore {
  load(): Promise<HeldLogin | null>;
  save(held: HeldLogin): Promise<void>;
  clear(id: string): Promise<void>;
}

const SESSION_DOMAIN = 'durablebrowsers session v1\x00';

export const sessionMessage = (id: string, nonce: string, addr: string) => `${SESSION_DOMAIN}${id}\x00${nonce}\x00${addr}`;

const DAEMON_DOMAIN = 'durablebrowsers daemon v1\x00';

/* What the daemon signs to prove itself: the page's own challenge and the address the page signs in at. */
export const daemonMessage = (challenge: string, addr: string) => `${DAEMON_DOMAIN}${challenge}\x00${addr}`;

export const fromB64url = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));

/* A nonce of the page's own: 32 random bytes in lowercase hex, fresh for every proof it asks for. */
export function newChallenge(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(32)), (b) => b.toString(16).padStart(2, '0')).join('');
}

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

/* The daemon's key, from the SPKI in base64url that the address of the page carried; throws for anything else. */
export const importDaemonKey = (spki: string): Promise<CryptoKey> => crypto.subtle.importKey('spki', fromB64url(spki), ECDSA, false, ['verify']);

/* Whether `proof` is the daemon's signature over this challenge and address; never throws. */
export async function verifyDaemon(daemon: CryptoKey, proof: unknown, challenge: string, addr: string): Promise<boolean> {
  if (typeof proof !== 'string' || !/^[A-Za-z0-9_-]+$/.test(proof)) return false;
  try {
    return await crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, daemon, fromB64url(proof), new TextEncoder().encode(daemonMessage(challenge, addr)));
  } catch {
    return false;
  }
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
      // Strict: a login of an earlier page, which kept no daemon key, cannot check the daemon and is none.
      return v && typeof v.id === 'string' && v.key instanceof CryptoKey && v.daemon instanceof CryptoKey && (v.madeBy === 'page' || v.madeBy === 'window')
        ? { id: v.id, key: v.key, daemon: v.daemon, madeBy: v.madeBy }
        : null;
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
