// A daemon for the page's tests: the key of its start, the proofs it gives, and a socket that opens with one.
// Only tests import this.
import type { Net } from './client';
import { b64url, daemonAddr, daemonMessage, fromB64url, type HeldLogin } from './signin';

export const enc = new TextEncoder();
export { fromB64url };
export const ECDSA = { name: 'ECDSA', namedCurve: 'P-256' } as const;

export interface DaemonKey {
  pub: CryptoKey;
  /* The SPKI in base64url: what the address of the page carries and the login answer names. */
  spki: string;
  prove(challenge: string, addr: string): Promise<string>;
}

export async function newDaemonKey(): Promise<DaemonKey> {
  const pair = await crypto.subtle.generateKey(ECDSA, true, ['sign', 'verify']);
  return {
    pub: pair.publicKey,
    spki: b64url(await crypto.subtle.exportKey('spki', pair.publicKey)),
    async prove(challenge, addr) {
      return b64url(await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, pair.privateKey, enc.encode(daemonMessage(challenge, addr))));
    },
  };
}

export const challengeOf = (url: string): string => new URL(url).searchParams.get('challenge') ?? '';

export class FakeSocket {
  binaryType = '';
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  readyState = 0;
  closed = false;
  sent: string[] = [];
  /* Resolves when the first message the daemon would write (its proof, or none) has been delivered. */
  ready: Promise<void>;
  private first: Promise<unknown>;
  constructor(
    public url: string,
    first: Promise<unknown> = Promise.resolve(undefined),
    hold = false,
  ) {
    this.first = first;
    this.ready = hold
      ? new Promise(() => {})
      : first.then((m) => {
          if (m !== undefined) this.receive(m);
        });
  }
  /*
   For a socket made with hold: delivers the first message and then `more` in one turn, and runs `then`
   in that same turn, before any check the first message started (a proof's) can have finished.
   */
  release(more: unknown[], then: () => void = () => {}): Promise<void> {
    return this.first.then((m) => {
      if (m !== undefined) this.receive(m);
      for (const x of more) this.receive(x);
      then();
    });
  }
  send(data: string) {
    this.sent.push(data);
  }
  close() {
    this.closed = true;
  }
  receive(msg: unknown) {
    this.onmessage?.({ data: typeof msg === 'string' || msg instanceof Blob ? msg : JSON.stringify(msg) });
  }
}

/* A held login of a page signed in at a daemon with this key. */
export async function heldLogin(daemon: DaemonKey, madeBy: 'page' | 'window' = 'page'): Promise<HeldLogin> {
  const pair = await crypto.subtle.generateKey(ECDSA, false, ['sign', 'verify']);
  return { id: 'l_abc', key: pair.privateKey, daemon: daemon.pub, madeBy };
}

/*
 A signed-in page of a daemon that answers the sign-in and the health check as the real one does and hands
 every other call to `answer`. Sockets open with the daemon's proof.
 */
export async function signedNet(answer: (url: string, init?: RequestInit) => Response | Promise<Response>, origin = 'http://127.0.0.1:4330') {
  const daemon = await newDaemonKey();
  const held = await heldLogin(daemon);
  const addr = daemonAddr(origin);
  const sockets: FakeSocket[] = [];
  const n: Net = {
    origin,
    keys: { load: async () => held, save: async () => {}, clear: async () => {} },
    reload: () => {},
    socket: (url) => {
      const s = new FakeSocket(url, daemon.prove(challengeOf(url), addr).then((proof) => ({ proof })));
      sockets.push(s);
      return s as unknown as WebSocket;
    },
    fetch: async (input, init) => {
      const url = String(input);
      if (url.endsWith('/api/v1/owner/challenge')) return Response.json({ nonce: '0'.repeat(64) });
      if (url.endsWith('/api/v1/owner/session')) {
        const sent = JSON.parse(String(init?.body)) as { challenge: string };
        return Response.json({ bearer: 'dbs_1', expiresAt: Date.now() + 900_000, login: 'l_abc', proof: await daemon.prove(sent.challenge, addr) });
      }
      if (url.includes('/api/v1/health?challenge=')) return Response.json({ ok: true, signature: await daemon.prove(challengeOf(url), addr) });
      return answer(url, init);
    },
  };
  return { n, sockets, daemon, held };
}
