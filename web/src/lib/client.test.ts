import { describe, expect, it } from 'vitest';
import { ApiError, httpClient, NOT_THE_DAEMON, signIn, SIGNED_OUT, STALE_ORIGIN, type Net } from './client';
import { daemonAddr, daemonMessage, forgetLegacyLogin, forgetServiceWorkers, LEGACY_LOGIN_ITEM, sessionMessage, type HeldLogin, type KeyStore } from './signin';
import { challengeOf, ECDSA, enc, FakeSocket, fromB64url, newDaemonKey, type DaemonKey } from './testdaemon';
import type { State } from './types';

const state: State = { version: 't', workspaces: [], sessions: [], firstPage: 50, counts: { sessions: 0, starting: 0, live: 0, hibernated: 0, failed: 0, workspaces: {} }, keys: [], limits: { maxLive: 20, live: 0 } };

type Reply = { status: number; body?: unknown; text?: string; headers?: Record<string, string> };

function keysOf(id: string | null, known: Map<string, CryptoKey>, knows: boolean, daemonKey: Promise<DaemonKey>, madeBy: 'page' | 'window') {
  let held: HeldLogin | null | undefined = id ? undefined : null;
  const store: KeyStore & { current(): HeldLogin | null | undefined; cleared: number; replace(h: HeldLogin): void } = {
    cleared: 0,
    current: () => held,
    async load() {
      if (held === undefined && id) {
        const pair = await crypto.subtle.generateKey(ECDSA, false, ['sign', 'verify']);
        if (knows) known.set(id, pair.publicKey);
        held = { id, key: pair.privateKey, daemon: (await daemonKey).pub, madeBy };
      }
      return held ?? null;
    },
    async save(h) {
      held = h;
    },
    async clear(id) {
      if (held?.id !== id) return;
      held = null;
      store.cleared++;
    },
    replace(h) {
      held = h;
    },
  };
  return store;
}

type Sent = { login: string; nonce: string; signature: string; challenge?: string };

type Proof = 'valid' | 'none' | 'other';

/* How the fake daemon answers the sign-in: as the daemon does, unless a test says otherwise. */
interface Daemon {
  knows?: boolean;
  origin?: string;
  madeBy?: 'page' | 'window';
  challenge?: (n: number) => Reply | 'daemon';
  session?: (sent: Sent, verified: boolean) => Reply | 'daemon';
  /* The proof in the session answer, the signature in the health answer, the first message of a socket. */
  sessionProof?: Proof;
  health?: Proof | Reply;
  socket?: Proof;
  /* Sockets hold their first message until the test releases it (FakeSocket.release). */
  hold?: boolean;
  /* The key a login answer names (the daemon's own when not set). */
  loginKey?: string;
  /* Something else answers on the port: every call gets JSON that proves nothing. */
  stranger?: boolean;
}

const reply = (r: Reply) => new Response(r.status === 204 ? null : (r.text ?? (r.body === undefined ? '' : JSON.stringify(r.body))), { status: r.status, headers: r.headers });

function net(replies: Reply[], login: string | null = null, daemon: Daemon = {}) {
  const asked: { method: string; url: string; body?: string; auth?: string; credentials?: string; redirect?: string; cache?: string }[] = [];
  const signins: { path: string; auth?: string; redirect?: string; credentials?: string; cache?: string; sent?: Sent; verified?: boolean }[] = [];
  const healths: { challenge: string; credentials?: string; redirect?: string; cache?: string }[] = [];
  /* Everything the fake fetch was handed, whoever answered. */
  const received: { url: string; body?: unknown }[] = [];
  const reloads: number[] = [];
  const sockets: FakeSocket[] = [];
  const known = new Map<string, CryptoKey>();
  const key = newDaemonKey();
  const other = newDaemonKey();
  const addr = '127.0.0.1:4330';
  const prove = async (kind: Proof, challenge: string) => (kind === 'none' ? undefined : await (await (kind === 'other' ? other : key)).prove(challenge, addr));
  const keys = keysOf(login, known, daemon.knows ?? true, key, daemon.madeBy ?? 'page');
  let nonces = 0;
  let bearers = 0;
  const n: Net = {
    origin: daemon.origin ?? 'http://127.0.0.1:4330',
    keys,
    reload: () => void reloads.push(1),
    socket: (url) => {
      const first = prove(daemon.socket ?? 'valid', challengeOf(url)).then((proof) => (proof === undefined ? { hello: 1 } : { proof }));
      const s = new FakeSocket(url, first, daemon.hold);
      sockets.push(s);
      return s as unknown as WebSocket;
    },
    fetch: async (input, init) => {
      const url = String(input);
      received.push({ url, body: init?.body });
      if (daemon.stranger) return reply({ status: 200, body: { ok: true, nonce: '0'.repeat(64), bearer: 'x', expiresAt: Date.now() + 900_000, ticket: 't', signature: 'AAAA', proof: 'AAAA' } });
      const headers = (init?.headers ?? {}) as Record<string, string>;
      const seen = { auth: headers['Authorization'], redirect: init?.redirect, credentials: init?.credentials, cache: init?.cache };
      if (url.includes('/api/v1/health?challenge=')) {
        const challenge = challengeOf(url);
        healths.push({ challenge, ...seen });
        if (typeof daemon.health === 'object') return reply(daemon.health);
        const signature = await prove(daemon.health ?? 'valid', challenge);
        return reply({ status: 200, body: { ok: true, origin: n.origin, ...(signature ? { signature } : {}) } });
      }
      if (url.endsWith('/api/v1/owner/challenge')) {
        signins.push({ path: 'challenge', ...seen });
        const r = daemon.challenge?.(nonces + 1) ?? 'daemon';
        return r === 'daemon' ? reply({ status: 200, body: { nonce: (++nonces).toString(16).padStart(64, '0') } }) : reply(r);
      }
      if (url.endsWith('/api/v1/owner/session')) {
        const sent = JSON.parse(String(init?.body)) as Sent;
        const login = known.get(sent.login);
        const verified =
          !!login && (await crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, login, fromB64url(sent.signature), enc.encode(sessionMessage(sent.login, sent.nonce, addr))));
        signins.push({ path: 'session', ...seen, sent, verified });
        const r = daemon.session?.(sent, verified) ?? 'daemon';
        const proof = await prove(daemon.sessionProof ?? 'valid', sent.challenge ?? '');
        // An answer a test made up is the daemon's too: it gets the proof the daemon gives.
        if (r !== 'daemon') return reply(r.status === 200 && proof ? { ...r, body: { ...(r.body as object), proof } } : r);
        return verified
          ? reply({ status: 200, body: { bearer: `dbs_${++bearers}`, expiresAt: Date.now() + 900_000, login: sent.login, ...(proof ? { proof } : {}) } })
          : reply({ status: 401, body: { error: { code: 'unauthorized', message: 'this login does not sign in here' } } });
      }
      asked.push({ method: init?.method ?? 'GET', url, body: init?.body as string | undefined, ...seen });
      const r = replies.shift();
      if (!r) throw new Error('asked more often than the test expects');
      if (url.endsWith('/api/v1/owner/login') && r.status === 201) {
        const sent = JSON.parse(String(init?.body)) as { publicKey: string };
        const id = (r.body as { login: { id: string } }).login.id;
        known.set(id, await crypto.subtle.importKey('spki', fromB64url(sent.publicKey), ECDSA, true, ['verify']));
        return reply({ ...r, body: { daemonKey: daemon.loginKey ?? (await key).spki, ...(r.body as object) } });
      }
      return reply(r);
    },
  };
  return { n, asked, sockets, keys, signins, healths, received, reloads, known, spki: key.then((k) => k.spki) };
}

const until = async (cond: () => boolean, ms = 3000) => {
  const end = Date.now() + ms;
  while (!cond()) {
    if (Date.now() > end) throw new Error('the condition did not come true');
    await new Promise((r) => setTimeout(r, 1));
  }
};

const unauthorized: Reply = { status: 401, body: { error: { code: 'unauthorized', message: 'show a key' } } };

describe('the client', () => {
  it('turns an error answer into an ApiError with the daemon’s words', async () => {
    const { n } = net([{ status: 409, body: { error: { code: 'exists', message: 'workspace "dev": already exists' } } }], 'l_abc');
    const err = await httpClient(n)
      .createWorkspace('dev')
      .catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({ status: 409, code: 'exists', message: 'workspace "dev": already exists' });
  });

  it('survives an error answer that is not JSON', async () => {
    const { n } = net([{ status: 502, text: '<html>bad gateway</html>' }]);
    const err = await httpClient(n)
      .state()
      .catch((e) => e);
    expect(err).toMatchObject({ status: 502, code: 'failed' });
  });

  it('asks the routes of the contract', async () => {
    const { n, asked } = net([
      { status: 204 },
      { status: 204 },
      { status: 200, body: { text: 'ok', isError: false } },
      { status: 200, body: { logins: [] } },
      { status: 204 },
    ], 'l_abc');
    const c = httpClient(n);
    await c.closeSession('s_abc123', true);
    await c.revokeKey('k_abc');
    await c.callTool('s_abc123', 'browser_navigate', { url: 'example.com' });
    expect(await c.logins()).toEqual([]);
    await c.endLogin('l_abc');
    expect(asked.map((a) => `${a.method} ${a.url.replace(n.origin, '')}`)).toEqual([
      'DELETE /api/v1/sessions/s_abc123?keep=1',
      'DELETE /api/v1/keys/k_abc',
      'POST /api/v1/sessions/s_abc123/tools/browser_navigate',
      'GET /api/v1/owner/logins',
      'DELETE /api/v1/owner/logins/l_abc',
    ]);
    expect(asked[2].body).toBe('{"url":"example.com"}');
  });

  it('reads a replay page by page, following next, and says when it stopped short', async () => {
    const step = (n: number) => ({ n, tool: 'browser_click', args: '', elements: [], urlBefore: '', urlAfter: '', at: n, failed: false });
    const page = (from: number, next: string) => ({ status: 200, body: { steps: Array.from({ length: 500 }, (_, i) => step(from + i)), next } });
    const { n, asked } = net([page(1, '500'), { status: 200, body: { steps: [step(501)], next: '' } }]);
    const got = await httpClient(n).replaySteps('s_abc123');
    expect(got.steps.length).toBe(501);
    expect(got.more).toBe(false);
    expect(asked.map((a) => a.url.replace(n.origin, ''))).toEqual(['/api/v1/sessions/s_abc123/replay?limit=500&after=0', '/api/v1/sessions/s_abc123/replay?limit=500&after=500']);

    const long = net([page(1, '500'), page(501, '1000'), page(1001, '1500'), page(1501, '2000')]);
    const cut = await httpClient(long.n).replaySteps('s_abc123');
    expect(cut.steps.length).toBe(2000);
    expect(cut.more).toBe(true);
    expect(long.asked.length).toBe(4);
  });

  it('keeps, names, deletes, exports and imports a replay, and fetches only a replay’s pictures', async () => {
    const replay = { session: 's_a', workspace: 'ws_a', startedAt: 1, lastAt: 2, savedAt: 3, steps: 1, bytes: 0, name: 'x' };
    const { n, asked } = net([
      { status: 200, body: replay },
      { status: 204 },
      { status: 200, text: 'PK' },
      { status: 201, body: { ...replay, session: 'r_b' } },
      { status: 400, body: { error: { code: 'bad_file', message: 'not a replay file: not a ZIP archive' } } },
      { status: 200, text: 'jpeg' },
      { status: 200, body: { replays: [replay] } },
    ], 'l_abc');
    const c = httpClient(n);
    await c.patchReplay('s_a', { name: 'x', saved: true });
    await c.deleteReplay('s_a');
    expect(await (await c.exportReplay('s_a')).text()).toBe('PK');
    expect((await c.importReplay('ws_a', new Blob(['PK']))).session).toBe('r_b');
    const bad = await c.importReplay('ws_a', new Blob(['no'])).catch((e) => e);
    expect(bad).toMatchObject({ status: 400, code: 'bad_file' });
    expect(await (await c.replayPicture('/api/v1/sessions/s_a/replay/pictures/0001-b.jpg')).text()).toBe('jpeg');
    for (const address of ['https://evil.test/api/v1/sessions/s_a/replay/pictures/0001-b.jpg', '/api/v1/sessions/s_a/replay/pictures/../../keys', '/api/v1/state', '//evil.test/x']) {
      await expect(c.replayPicture(address)).rejects.toMatchObject({ status: 400 });
    }
    expect((await c.replays('ws_a'))[0].name).toBe('x');
    expect(asked.map((a) => `${a.method} ${a.url.replace(n.origin, '')}`)).toEqual([
      'PATCH /api/v1/sessions/s_a/replay',
      'DELETE /api/v1/sessions/s_a/replay',
      'GET /api/v1/sessions/s_a/replay/export',
      'POST /api/v1/workspaces/ws_a/replays/import',
      'POST /api/v1/workspaces/ws_a/replays/import',
      'GET /api/v1/sessions/s_a/replay/pictures/0001-b.jpg',
      'GET /api/v1/workspaces/ws_a/replays',
    ]);
    expect(asked[0].body).toBe('{"name":"x","saved":true}');
  });

  it('makes an app key with the limits and tools given, and leaves out what is not', async () => {
    const key = { key: { id: 'k_a' }, secret: 's' };
    const { n, asked } = net([
      { status: 201, body: key },
      { status: 201, body: key },
    ], 'l_abc');
    const c = httpClient(n);
    await c.createAppKey('softpipe', { maxLive: 2 }, 'core');
    await c.createAppKey('softpipe', {});
    expect(asked.map((a) => `${a.method} ${a.url.replace(n.origin, '')}`)).toEqual(['POST /api/v1/app-keys', 'POST /api/v1/app-keys']);
    expect(asked[0].body).toBe('{"name":"softpipe","limits":{"maxLive":2},"tools":"core"}');
    expect(asked[1].body).toBe('{"name":"softpipe"}');
  });

  it('makes a key with its tool set, or with none for the default', async () => {
    const key = { key: { id: 'k_a' }, secret: 's' };
    const { n, asked } = net([
      { status: 201, body: key },
      { status: 201, body: key },
    ], 'l_abc');
    const c = httpClient(n);
    await c.createKey('ws_dev', 'claude', 'full');
    await c.createKey('ws_dev', 'claude');
    expect(asked.map((a) => `${a.method} ${a.url.replace(n.origin, '')}`)).toEqual(['POST /api/v1/workspaces/ws_dev/keys', 'POST /api/v1/workspaces/ws_dev/keys']);
    expect(asked[0].body).toBe('{"name":"claude","tools":"full"}');
    expect(asked[1].body).toBe('{"name":"claude"}');
  });

  it('makes a view key with an end, changes a key, and rotates it with a grace', async () => {
    const key = { key: { id: 'k_a' }, secret: 's' };
    const { n, asked } = net([
      { status: 201, body: key },
      { status: 200, body: key.key },
      { status: 200, body: key },
      { status: 200, body: key },
    ], 'l_abc');
    const c = httpClient(n);
    await c.createKey('ws_dev', 'dash', undefined, { role: 'view', expiresAt: 1767225600000 });
    await c.patchKey('k_a', { tools: ['browser_navigate'], expiresAt: 0 });
    await c.rotateKey('k_a', '30m');
    await c.rotateKey('k_a');
    expect(asked.map((a) => `${a.method} ${a.url.replace(n.origin, '')}`)).toEqual([
      'POST /api/v1/workspaces/ws_dev/keys',
      'PATCH /api/v1/keys/k_a',
      'POST /api/v1/keys/k_a/rotate',
      'POST /api/v1/keys/k_a/rotate',
    ]);
    expect(asked[0].body).toBe('{"name":"dash","role":"view","expiresAt":1767225600000}');
    expect(asked[1].body).toBe('{"tools":["browser_navigate"],"expiresAt":0}');
    expect(asked[2].body).toBe('{"grace":"30m"}');
    expect(asked[3].body).toBe('{}');
  });
});

describe('signing in', () => {
  const at = (hash: string) => {
    const loc = { hash, pathname: '/', search: '' };
    const replaced: string[] = [];
    return { loc, replaced, hist: { replaceState: (_d: unknown, _u: string, url: string) => void replaced.push(url) } };
  };

  it('is the state with a bearer the page signed for with the key it keeps, and with no cookie', async () => {
    const { n, asked, signins } = net([{ status: 200, body: state }], 'l_abc');
    const a = at('#/keys');
    expect(await signIn(httpClient(n), a.loc, a.hist)).toEqual(state);
    expect(asked).toHaveLength(1);
    expect(asked[0]).toMatchObject({ auth: 'Bearer dbs_1', credentials: 'omit', redirect: 'error', cache: 'no-store' });
    expect(signins.map((s) => `${s.path} ${s.auth} ${s.redirect} ${s.credentials} ${s.cache}`)).toEqual(['challenge undefined error omit no-store', 'session undefined error omit no-store']);
    expect(signins[1].verified).toBe(true);
    expect(a.replaced).toEqual([]);
  });

  it('trades the ticket for a login of a new key whose private half cannot be read, and takes the ticket out of the address first', async () => {
    const { n, asked, keys, signins, spki } = net([unauthorized, { status: 201, body: { login: { id: 'l_new', madeBy: 'page' } } }, { status: 200, body: state }]);
    const a = at('#ticket=0a1b2c&key=' + (await spki));
    expect(await signIn(httpClient(n), a.loc, a.hist)).toEqual(state);
    expect(a.replaced).toEqual(['/']);
    expect(asked[0].auth).toBeUndefined();
    expect(asked[1]).toMatchObject({ method: 'POST', url: n.origin + '/api/v1/owner/login' });
    expect(asked[1].auth).toBeUndefined();
    const sent = JSON.parse(asked[1].body!) as Record<string, string>;
    expect(Object.keys(sent)).toEqual(['ticket', 'madeBy', 'publicKey']);
    expect(sent).toMatchObject({ ticket: '0a1b2c', madeBy: 'page' });
    const held = keys.current()!;
    expect(held.id).toBe('l_new');
    expect(held.madeBy).toBe('page');
    expect(held.daemon).toMatchObject({ type: 'public', algorithm: { name: 'ECDSA' } });
    expect(held.key).toMatchObject({ type: 'private', extractable: false });
    await expect(crypto.subtle.exportKey('pkcs8', held.key)).rejects.toThrow();
    expect(signins[signins.length - 1]).toMatchObject({ path: 'session', verified: true, sent: { login: 'l_new' } });
    expect(asked[2].auth).toBe('Bearer dbs_1');
  });

  it('forgets a login the daemon does not take and uses the ticket', async () => {
    const { n, asked, keys, spki } = net([{ status: 201, body: { login: { id: 'l_new' } } }, { status: 200, body: state }], 'l_old', { knows: false });
    const a = at('#ticket=0a1b2c&key=' + (await spki));
    expect(await signIn(httpClient(n), a.loc, a.hist)).toEqual(state);
    expect(keys.current()?.id).toBe('l_new');
    expect(asked.map((x) => `${x.method} ${x.url.replace(n.origin, '')} ${x.auth}`)).toEqual(['POST /api/v1/owner/login undefined', 'GET /api/v1/state Bearer dbs_1']);
  });

  it('takes the ticket out of the address also when the login it keeps works', async () => {
    const { n, asked, spki } = net([{ status: 200, body: state }], 'l_abc');
    const a = at('#ticket=0a1b2c&key=' + (await spki));
    expect(await signIn(httpClient(n), a.loc, a.hist)).toEqual(state);
    expect(a.replaced).toEqual(['/']);
    expect(asked).toHaveLength(1);
  });

  it('is nothing without a ticket, and forgets a login the daemon does not take', async () => {
    const { n, asked, keys } = net([], 'l_old', { knows: false });
    const a = at('');
    expect(await signIn(httpClient(n), a.loc, a.hist)).toBeNull();
    expect(asked).toHaveLength(0);
    expect(keys.current()).toBeNull();
    expect(keys.cleared).toBe(1);
  });

  it('is nothing without a login and without a ticket, after one call that sends nothing', async () => {
    const { n, asked, signins } = net([unauthorized]);
    const a = at('');
    expect(await signIn(httpClient(n), a.loc, a.hist)).toBeNull();
    expect(asked).toHaveLength(1);
    expect(asked[0].auth).toBeUndefined();
    expect(signins).toHaveLength(0);
  });

  it('is nothing with a ticket that is used up', async () => {
    const { n, spki } = net([unauthorized, unauthorized]);
    const a = at('#ticket=dead&key=' + (await spki));
    expect(await signIn(httpClient(n), a.loc, a.hist)).toBeNull();
    expect(a.replaced).toEqual(['/']);
  });

  it('takes nothing from a login answer that names another daemon than the address did', async () => {
    const other = await newDaemonKey();
    const { n, asked, keys, spki } = net([unauthorized, { status: 201, body: { login: { id: 'l_new' } } }], null, { loginKey: other.spki });
    const a = at('#ticket=0a1b2c&key=' + (await spki));
    await expect(signIn(httpClient(n), a.loc, a.hist)).rejects.toMatchObject({ code: NOT_THE_DAEMON });
    expect(a.replaced).toEqual(['/']);
    expect(asked.map((x) => x.url.replace(n.origin, ''))).toEqual(['/api/v1/state', '/api/v1/owner/login']);
    expect(keys.current()).toBeNull();
  });

  it('takes nothing from a login answer that names no daemon, and sends no ticket to a key that is none', async () => {
    const { n, asked, keys, spki } = net([unauthorized, { status: 201, body: { login: { id: 'l_new' } } }, unauthorized], null, { loginKey: '' });
    await expect(signIn(httpClient(n), at('#ticket=0a1b2c&key=' + (await spki)).loc, { replaceState() {} })).rejects.toMatchObject({ code: NOT_THE_DAEMON });
    expect(keys.current()).toBeNull();
    const none = net([unauthorized]);
    await expect(signIn(httpClient(none.n), at('#ticket=0a1b2c&key=AAAA').loc, { replaceState() {} })).rejects.toMatchObject({ code: NOT_THE_DAEMON });
    expect(none.asked.map((x) => x.url.replace(none.n.origin, ''))).toEqual(['/api/v1/state']);
    expect(asked).toHaveLength(2);
  });

  it('is no ticket without the key of the daemon, and leaves the address clean', async () => {
    const { n, asked, keys } = net([unauthorized]);
    const a = at('#ticket=0a1b2c');
    expect(await signIn(httpClient(n), a.loc, a.hist)).toBeNull();
    expect(a.replaced).toEqual(['/']);
    expect(asked.map((x) => x.url.replace(n.origin, ''))).toEqual(['/api/v1/state']);
    expect(keys.current()).toBeNull();
  });

  it('keeps who made the login, from the daemon’s answer', async () => {
    const { n, keys, spki } = net([unauthorized, { status: 201, body: { login: { id: 'l_win', madeBy: 'window' } } }, { status: 200, body: state }]);
    const a = at('#ticket=0a1b2c&key=' + (await spki));
    await signIn(httpClient(n), a.loc, a.hist);
    expect(keys.current()?.madeBy).toBe('window');
  });

  it('does not take a daemon that is down for being signed out', async () => {
    const { n, keys } = net([{ status: 500, body: { error: { code: 'failed', message: 'boom' } } }], 'l_abc');
    const a = at('');
    await expect(signIn(httpClient(n), a.loc, a.hist)).rejects.toMatchObject({ status: 500 });
    expect(keys.current()?.id).toBe('l_abc');
  });
});

describe('the key and its bearers', () => {
  const vectorKey = 'MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEhmSIInyLLI08HTgQwvd-zA2zWarQcns1R9YPrHoxJWxkZa6nQsCK0OVFkwmD39XliL1qrHuSFXJBU4e75WUj2g';
  const vectorSig = 'CPyv87N27nZ2boNmQ25qh6Ag_9KpyXnvxw4gC-_A31zQVVTFy2uMxa4MqDtwYjDMBnVbOmREWvemdY_WGuWJaA';

  it('signs the message the daemon checks, with the daemon’s own address in it', async () => {
    const msg = sessionMessage('l_abc', 'n'.repeat(32), '127.0.0.1:4330');
    expect(msg).toBe('durablebrowsers session v1\x00l_abc\x00' + 'n'.repeat(32) + '\x00127.0.0.1:4330');
    const key = await crypto.subtle.importKey('spki', fromB64url(vectorKey), ECDSA, false, ['verify']);
    const verify = (m: string) => crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, key, fromB64url(vectorSig), enc.encode(m));
    expect(await verify(msg)).toBe(true);
    expect(await verify(sessionMessage('l_abc', 'n'.repeat(32), '127.0.0.1:4331'))).toBe(false);
    expect(daemonAddr('http://localhost:4330')).toBe('localhost:4330');
    expect(daemonAddr('http://127.0.0.1:4331')).toBe('127.0.0.1:4331');
  });

  it('signs a fresh nonce for every bearer and sends the key itself never', async () => {
    const { n, signins } = net([{ status: 200, body: state }], 'l_abc', { session: (_s, ok) => (ok ? { status: 200, body: { bearer: 'dbs_short', expiresAt: Date.now() + 30_000 } } : 'daemon') });
    const c = httpClient(n);
    await c.state().catch(() => {});
    expect(signins.filter((s) => s.path === 'session').map((s) => Object.keys(s.sent!).join(','))).toEqual(['login,nonce,signature,challenge']);
    expect(signins[1].sent!.challenge).toMatch(/^[0-9a-f]{64}$/);
    expect(signins[1].sent!.nonce).toBe('1'.padStart(64, '0'));
  });

  it('asks for a new bearer before the one it holds ends', async () => {
    let short = true;
    const { n, asked } = net(
      [
        { status: 200, body: state },
        { status: 200, body: state },
        { status: 200, body: state },
      ],
      'l_abc',
      { session: (_s, ok) => (ok && short ? ((short = false), { status: 200, body: { bearer: 'dbs_short', expiresAt: Date.now() + 30_000 } }) : 'daemon') },
    );
    const c = httpClient(n);
    await c.state();
    await c.state();
    await c.state();
    expect(asked.map((a) => a.auth)).toEqual(['Bearer dbs_short', 'Bearer dbs_1', 'Bearer dbs_1']);
  });

  it('signs for a new bearer once when the daemon does not know the one it holds (it started again), and keeps its key', async () => {
    const { n, asked, keys } = net([{ status: 200, body: state }, unauthorized, { status: 200, body: state }], 'l_abc');
    const c = httpClient(n);
    await c.state();
    expect(await c.state()).toEqual(state);
    expect(asked.map((a) => a.auth)).toEqual(['Bearer dbs_1', 'Bearer dbs_1', 'Bearer dbs_2']);
    expect(keys.current()?.id).toBe('l_abc');
  });

  it('asks for a new nonce once when the one it signed went stale', async () => {
    let stale = true;
    const { n, asked, signins } = net([{ status: 200, body: state }], 'l_abc', {
      session: () => (stale ? ((stale = false), { status: 400, body: { error: { code: 'stale_nonce', message: 'too old' } } }) : 'daemon'),
    });
    expect(await httpClient(n).state()).toEqual(state);
    expect(signins.map((s) => s.path)).toEqual(['challenge', 'session', 'challenge', 'session']);
    expect(asked[0].auth).toBe('Bearer dbs_1');
  });

  it('shares one signature among calls at once', async () => {
    const { n, asked, signins } = net(
      [
        { status: 200, body: state },
        { status: 200, body: state },
        { status: 200, body: state },
      ],
      'l_abc',
    );
    const c = httpClient(n);
    await Promise.all([c.state(), c.state(), c.state()]);
    expect(signins.filter((s) => s.path === 'session')).toHaveLength(1);
    expect(asked.map((a) => a.auth)).toEqual(['Bearer dbs_1', 'Bearer dbs_1', 'Bearer dbs_1']);
  });

  it('says that something else answers when the challenge is not the daemon’s, and signs nothing', async () => {
    for (const r of [{ status: 200, text: '<html>a dev server</html>' }, { status: 200, body: { hello: 1 } }, { status: 404, body: {} }] as Reply[]) {
      const { n, asked, signins, keys } = net([], 'l_abc', { challenge: () => r });
      const err = await httpClient(n)
        .state()
        .catch((e) => e);
      expect((err as ApiError).code).toBe(NOT_THE_DAEMON);
      expect(asked).toHaveLength(0);
      expect(signins.map((s) => s.path)).toEqual(['challenge']);
      expect(keys.current()?.id).toBe('l_abc');
    }
  });

  it('does not call a busy daemon a stranger, and honours its Retry-After', async () => {
    let busy = true;
    const { n, asked, signins } = net([{ status: 200, body: state }], 'l_abc', {
      challenge: () => (busy ? ((busy = false), { status: 429, body: { error: { code: 'rate_limited', message: 'later' } }, headers: { 'Retry-After': '1' } }) : 'daemon'),
    });
    const c = httpClient(n);
    await expect(c.state()).rejects.toMatchObject({ status: 503, code: 'busy' });
    await expect(c.state()).rejects.toMatchObject({ code: 'busy' });
    expect(signins).toHaveLength(1);
    await new Promise((r) => setTimeout(r, 1050));
    expect(await c.state()).toEqual(state);
    expect(asked).toHaveLength(1);
  });

  it('forgets the login and signs out when the daemon refuses its signature', async () => {
    const { n, asked, keys } = net([], 'l_abc', { session: () => ({ status: 401, body: { error: { code: 'unauthorized', message: 'no' } } }) });
    await expect(httpClient(n).state()).rejects.toMatchObject({ status: 401 });
    expect(asked).toHaveLength(0);
    expect(keys.current()).toBeNull();
  });

  it('signs for localhost at localhost, which the daemon on 127.0.0.1 does not take: it fails closed', async () => {
    const { n, signins, asked } = net([], 'l_abc', { origin: 'http://localhost:4330' });
    await expect(httpClient(n).state()).rejects.toMatchObject({ status: 401 });
    expect(signins[1].verified).toBe(false);
    expect(asked).toHaveLength(0);
  });

  it('shows the daemon’s own words for an error it answers, at any status', async () => {
    const { n, asked } = net([], 'l_abc', { challenge: () => ({ status: 403, body: { error: { code: 'forbidden_origin', message: 'this origin may not call the daemon' } } }) });
    const err = (await httpClient(n)
      .state()
      .catch((e) => e)) as ApiError;
    expect(err).toMatchObject({ status: 403, code: 'forbidden_origin', message: 'the daemon says: this origin may not call the daemon' });
    expect(asked).toHaveLength(0);
  });

  it('calls a daemon whose nonces go stale twice in a row busy, and keeps the login', async () => {
    const { n, keys, signins } = net([], 'l_abc', { session: () => ({ status: 400, body: { error: { code: 'stale_nonce', message: 'too old' } } }) });
    await expect(httpClient(n).state()).rejects.toMatchObject({ code: 'busy' });
    expect(signins.map((s) => s.path)).toEqual(['challenge', 'session', 'challenge', 'session']);
    expect(keys.current()?.id).toBe('l_abc');
  });

  it('forgets only its own login: one another tab saved meanwhile stays', async () => {
    let other: HeldLogin | null = null;
    const net1 = net([], 'l_old', {
      session: () => {
        if (other) net1.keys.replace(other);
        return { status: 401, body: { error: { code: 'unauthorized', message: 'no' } } };
      },
    });
    const pair = await crypto.subtle.generateKey(ECDSA, false, ['sign', 'verify']);
    other = { id: 'l_new', key: pair.privateKey, daemon: pair.publicKey, madeBy: 'page' };
    await expect(httpClient(net1.n).state()).rejects.toMatchObject({ status: 401 });
    expect(net1.keys.current()?.id).toBe('l_new');
  });

  it('unregisters every service worker of its origin', async () => {
    const gone: number[] = [];
    forgetServiceWorkers({ serviceWorker: { getRegistrations: async () => [1, 2].map((i) => ({ unregister: async () => (gone.push(i), true) })) } });
    await until(() => gone.length === 2);
    forgetServiceWorkers({});
  });

  it('takes out the login value a page from before the keys kept', () => {
    const items = new Map([[LEGACY_LOGIN_ITEM, 'dbl_abc_123'], ['workspace', 'ws_a']]);
    forgetLegacyLogin({ removeItem: (k) => void items.delete(k) });
    expect([...items.keys()]).toEqual(['workspace']);
  });
});

describe('the sockets', () => {
  it('open with a one-time ticket each, never with the login in the address', async () => {
    const { n, asked, sockets } = net(
      [
        { status: 200, body: { ticket: 'st1' } },
        { status: 200, body: { ticket: 'st2' } },
      ],
      'l_abc',
    );
    const c = httpClient(n);
    const stop = c.watchState(
      () => {},
      () => {},
    );
    c.live(
      's_a',
      480,
      () => {},
      () => {},
    );
    await until(() => sockets.length === 2);
    expect(asked.map((a) => `${a.method} ${a.url.replace(n.origin, '')} ${a.auth} ${a.body}`)).toEqual([
      'POST /api/v1/owner/socket-ticket Bearer dbs_1 {"socket":"state"}',
      'POST /api/v1/owner/socket-ticket Bearer dbs_1 {"socket":"live","session":"s_a"}',
    ]);
    expect(sockets.map((s) => s.url.replace(/&challenge=[0-9a-f]{64}$/, ''))).toEqual([
      'ws://127.0.0.1:4330/api/v1/state/socket?ticket=st1',
      'ws://127.0.0.1:4330/api/v1/sessions/s_a/live?width=480&ticket=st2',
    ]);
    const challenges = sockets.map((s) => challengeOf(s.url));
    expect(challenges.every((c) => /^[0-9a-f]{64}$/.test(c))).toBe(true);
    expect(new Set(challenges).size).toBe(2);
    expect(sockets.some((s) => s.url.includes('dbs_'))).toBe(false);
    stop();
    expect(sockets[0].closed).toBe(true);
  });

  it('start every connection again from a whole state', async () => {
    const { n, sockets } = net(
      [
        { status: 200, body: { ticket: 'st1' } },
        { status: 200, body: { ticket: 'st2' } },
      ],
      'l_abc',
    );
    const heard: (string | null)[] = [];
    const s1 = { ...state, workspaces: [{ id: 'ws_a', name: 'a', createdAt: 1, managedBy: null }] };
    const stop = httpClient(n).watchState(
      (s, changes) => heard.push(changes ? changes.map((c) => c.kind).join(',') : `whole:${s.version}`),
      () => {},
    );
    await until(() => sockets.length === 1);
    await sockets[0].ready;
    sockets[0].receive({ v: 1, type: 'state', seq: 1, state: s1 });
    sockets[0].receive({ v: 1, type: 'changes', seq: 2, changes: [{ kind: 'limits', limits: { maxLive: 4, live: 1 } }] });
    await until(() => heard.length === 2);
    expect(heard).toEqual(['whole:t', 'limits']);

    sockets[0].onclose?.({ code: 1006 });
    await until(() => sockets.length === 2);
    expect(sockets).toHaveLength(2);
    await sockets[1].ready;
    sockets[1].receive({ v: 1, type: 'changes', seq: 3, changes: [{ kind: 'limits', limits: { maxLive: 4, live: 2 } }] });
    await until(() => sockets[1].sent.length === 1);
    expect(heard).toEqual(['whole:t', 'limits']);
    expect(sockets[1].sent).toEqual(['{"v":1,"type":"resync"}']);
    sockets[1].receive({ v: 1, type: 'state', seq: 1, state: { ...s1, version: 'u' } });
    await until(() => heard.length === 3);
    expect(heard).toEqual(['whole:t', 'limits', 'whole:u']);
    stop();
  });

  it('ask for a whole state once for messages they do not know', async () => {
    const { n, sockets } = net([{ status: 200, body: { ticket: 'st1' } }], 'l_abc');
    const heard: string[] = [];
    httpClient(n).watchState(
      (_s, changes) => heard.push(changes ? 'changes' : 'whole'),
      () => {},
    );
    await until(() => sockets.length === 1);
    await sockets[0].ready;
    sockets[0].receive({ v: 1, type: 'state', seq: 1, state });
    sockets[0].receive({ v: 1, type: 'changes', seq: 2, changes: [{ kind: 'tabs', tabs: [] }] });
    sockets[0].receive({ v: 2, type: 'changes', seq: 3, changes: [] });
    sockets[0].receive('{not json');
    await until(() => sockets[0].sent.length === 1);
    expect(heard).toEqual(['whole']);
    expect(sockets[0].sent).toEqual(['{"v":1,"type":"resync"}']);
    sockets[0].receive({ v: 1, type: 'state', seq: 4, state });
    sockets[0].receive({ v: 1, type: 'changes', seq: 5, changes: [{ kind: 'keys', keys: [] }] });
    await until(() => heard.length === 3);
    expect(heard).toEqual(['whole', 'whole', 'changes']);
  });

  it('stop when the login ends, and say so', async () => {
    const { n, asked, sockets } = net([{ status: 200, body: { ticket: 'st1' } }], 'l_abc');
    let out = 0;
    httpClient(n).watchState(
      () => {},
      () => {},
      () => out++,
    );
    await until(() => sockets.length === 1);
    sockets[0].onclose?.({ code: SIGNED_OUT });
    await new Promise((r) => setTimeout(r, 600));
    expect(out).toBe(1);
    expect(asked).toHaveLength(1);
  });

  it('are signed out when no ticket is given, for the state and for a picture', async () => {
    const { n, sockets } = net([unauthorized, unauthorized, unauthorized, unauthorized], 'l_abc');
    const c = httpClient(n);
    let out = 0;
    const ended: number[] = [];
    c.watchState(
      () => {},
      () => {},
      () => out++,
    );
    c.live(
      's_a',
      480,
      () => {},
      (code) => ended.push(code),
    );
    await until(() => out === 1 && ended.length === 1);
    expect(out).toBe(1);
    expect(ended).toEqual([SIGNED_OUT]);
    expect(sockets).toHaveLength(0);
  });
});

describe('the daemon proving itself', () => {
  const typed = 'typed secret';

  it('signs the text the daemon checks: the domain, the page’s challenge and the address', async () => {
    const challenge = 'c'.repeat(64);
    expect(daemonMessage(challenge, 'a1b2.localhost:4330')).toBe('durablebrowsers daemon v1\x00' + challenge + '\x00a1b2.localhost:4330');
    expect(daemonAddr('http://0123456789abcdef0123456789abcdef.localhost:4330')).toBe('0123456789abcdef0123456789abcdef.localhost:4330');
    const daemon = await newDaemonKey();
    const proof = await daemon.prove(challenge, '127.0.0.1:4330');
    const verify = (m: string) => crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, daemon.pub, fromB64url(proof), enc.encode(m));
    expect(await verify(daemonMessage(challenge, '127.0.0.1:4330'))).toBe(true);
    expect(await verify(daemonMessage(challenge, '127.0.0.1:4331'))).toBe(false);
    expect(await verify(daemonMessage('d'.repeat(64), '127.0.0.1:4330'))).toBe(false);
  });

  it('takes no bearer from a session answer without a proof of the daemon’s key, and keeps the login', async () => {
    for (const sessionProof of ['none', 'other'] as const) {
      const { n, asked, keys, signins } = net([], 'l_abc', { sessionProof });
      const c = httpClient(n);
      await expect(c.state()).rejects.toMatchObject({ code: NOT_THE_DAEMON });
      await expect(c.state()).rejects.toMatchObject({ code: NOT_THE_DAEMON });
      expect(asked).toHaveLength(0);
      expect(signins.filter((s) => s.path === 'session')).toHaveLength(2);
      expect(keys.current()?.id).toBe('l_abc');
      expect(keys.cleared).toBe(0);
    }
  });

  it('asks the daemon to prove itself with a fresh challenge before every call with a body, and sends the call after', async () => {
    const { n, asked, healths, received } = net([{ status: 201, body: { id: 'ws_a' } }, { status: 204 }, { status: 204 }, { status: 200, body: state }], 'l_abc');
    const c = httpClient(n);
    await c.createWorkspace('a');
    await c.renameWorkspace('ws_a', 'b');
    await c.deleteWorkspace('ws_a');
    await c.state();
    expect(healths).toHaveLength(3);
    expect(new Set(healths.map((h) => h.challenge)).size).toBe(3);
    expect(healths.every((h) => /^[0-9a-f]{64}$/.test(h.challenge) && h.credentials === 'omit' && h.redirect === 'error' && h.cache === 'no-store')).toBe(true);
    const order = received.filter((r) => !r.url.includes('/owner/')).map((r) => r.url.replace(n.origin, '').replace(/\?challenge=.*/, '?'));
    expect(order).toEqual([
      '/api/v1/health?',
      '/api/v1/workspaces',
      '/api/v1/health?',
      '/api/v1/workspaces/ws_a',
      '/api/v1/health?',
      '/api/v1/workspaces/ws_a',
      '/api/v1/state',
    ]);
    expect(asked.map((a) => a.method)).toEqual(['POST', 'PATCH', 'DELETE', 'GET']);
  });

  it('sends nothing, not even to ask, when it holds no login', async () => {
    const { n, received } = net([]);
    await expect(httpClient(n).createWorkspace(typed)).rejects.toMatchObject({ status: 401, code: 'unauthorized' });
    expect(received).toHaveLength(0);
  });

  it('sends a call with a body only when the health answer carries the daemon’s signature', async () => {
    const answers: Daemon[] = [
      { health: 'none' },
      { health: 'other' },
      { health: { status: 200, text: '<html>a dev server</html>' } },
      { health: { status: 500, body: { error: { code: 'failed', message: 'boom' } } } },
      { health: { status: 404, body: {} } },
    ];
    for (const daemon of answers) {
      const { n, asked, received, keys } = net([{ status: 201, body: {} }], 'l_abc', daemon);
      const err = await httpClient(n)
        .createWorkspace(typed)
        .catch((e) => e);
      expect(err).toMatchObject({ code: NOT_THE_DAEMON });
      expect(err.message).toContain('nothing was');
      expect(asked).toHaveLength(0);
      expect(received.some((r) => r.body !== undefined && String(r.body).includes(typed))).toBe(false);
      expect(keys.current()?.id).toBe('l_abc');
    }
  });

  it('says that the page belongs to an earlier start when the health answer is a stale origin, and sends nothing', async () => {
    const { n, asked } = net([], 'l_abc', { health: { status: 421, body: { error: { code: 'stale_origin', message: 'this page belongs to an earlier start' } } } });
    await expect(httpClient(n).createWorkspace(typed)).rejects.toMatchObject({ status: 421, code: STALE_ORIGIN });
    expect(asked).toHaveLength(0);
  });

  it('sends nothing the owner typed to a stranger that answers JSON after the daemon went away', async () => {
    const daemon: Daemon = {};
    const { n, received, asked } = net([{ status: 200, body: state }], 'l_abc', daemon);
    const c = httpClient(n);
    expect(await c.state()).toEqual(state);
    expect(asked[0].auth).toBe('Bearer dbs_1');
    const from = received.length;
    daemon.stranger = true;
    const bad = { code: NOT_THE_DAEMON };
    await expect(c.createWorkspace(typed)).rejects.toMatchObject(bad);
    await expect(c.patchSettings('ws_a', { retention: { diskQuota: typed } })).rejects.toMatchObject(bad);
    await expect(c.callTool('s_a', 'browser_type', { text: 'typed' })).rejects.toMatchObject(bad);
    await expect(c.importReplay('ws_a', new Blob([typed]))).rejects.toMatchObject(bad);
    await expect(c.renameWorkspace('ws_a', typed)).rejects.toMatchObject(bad);
    await expect(c.createKey('ws_a', typed)).rejects.toMatchObject(bad);
    await expect(c.setSiteProfile('ws_a', 'example.com', 'p_a')).rejects.toMatchObject(bad);
    await expect(c.closeSession('s_a')).rejects.toMatchObject(bad);
    const stranger = received.slice(from);
    expect(stranger.length).toBeGreaterThan(0);
    expect(stranger.every((r) => r.body === undefined && r.url.includes('/api/v1/health?challenge='))).toBe(true);
    expect(JSON.stringify(stranger)).not.toContain('typed');
  });
});

describe('the sockets and the daemon’s proof', () => {
  const typed = 'typed secret';
  const tickets = (k: number) => Array.from({ length: k }, (_, i) => ({ status: 200, body: { ticket: `st${i + 1}` } }));

  it('ends a state socket whose first message is no proof of the daemon, handles nothing of it, and tries again', async () => {
    for (const socket of ['none', 'other'] as const) {
      const { n, sockets } = net(tickets(2), 'l_abc', { socket });
      const heard: unknown[] = [];
      const losts: boolean[] = [];
      const stop = httpClient(n).watchState(
        (s) => heard.push(s),
        (l) => losts.push(l),
      );
      await until(() => sockets.length === 1);
      await sockets[0].ready;
      sockets[0].receive({ v: 1, type: 'state', seq: 1, state });
      await until(() => sockets[0].closed);
      expect(heard).toEqual([]);
      expect(losts).not.toContain(false);
      sockets[0].onclose?.({ code: 1005 });
      await until(() => sockets.length === 2);
      stop();
    }
  });

  it('handles what the daemon wrote right after its proof, in order', async () => {
    const { n, sockets } = net(tickets(1), 'l_abc', { hold: true });
    const heard: string[] = [];
    const losts: boolean[] = [];
    httpClient(n).watchState(
      (s) => heard.push(s.version),
      (l) => losts.push(l),
    );
    await until(() => sockets.length === 1);
    let before: string[] = ['unset'];
    await sockets[0].release(
      [
        { v: 1, type: 'state', seq: 1, state: { ...state, version: 'first' } },
        { v: 1, type: 'state', seq: 1, state: { ...state, version: 'second' } },
      ],
      () => (before = [...heard]),
    );
    expect(before).toEqual([]);
    await until(() => heard.length === 2);
    expect(heard).toEqual(['first', 'second']);
    expect(losts).toEqual([false]);
  });

  it('sends no input on a live socket whose first message is no proof, closes it, and ends it as a lost one', async () => {
    for (const socket of ['none', 'other'] as const) {
      const { n, sockets } = net(tickets(1), 'l_abc', { socket });
      const frames: Blob[] = [];
      const ended: number[] = [];
      const live = httpClient(n).live(
        's_a',
        480,
        (f) => frames.push(f),
        (code) => ended.push(code),
      );
      await until(() => sockets.length === 1);
      sockets[0].readyState = 1;
      live.send({ kind: 'text', text: typed });
      live.showRefs(true);
      await sockets[0].ready;
      sockets[0].receive(new Blob(['jpeg']));
      await until(() => ended.length === 1);
      live.send({ kind: 'text', text: typed });
      live.showRefs(true);
      expect(ended).toEqual([1006]);
      expect(sockets[0].closed).toBe(true);
      expect(sockets[0].sent).toEqual([]);
      expect(frames).toEqual([]);
    }
  });

  it('sends no input before the proof verified, hands on a frame that came right after it, then sends', async () => {
    const { n, sockets } = net(tickets(1), 'l_abc', { hold: true });
    const frames: Blob[] = [];
    const ended: number[] = [];
    const live = httpClient(n).live(
      's_a',
      480,
      (f) => frames.push(f),
      (code) => ended.push(code),
    );
    await until(() => sockets.length === 1);
    sockets[0].readyState = 1;
    live.send({ kind: 'key', key: 'a' });
    let sentBefore: string[] = ['unset'];
    await sockets[0].release([new Blob(['jpeg'])], () => {
      live.send({ kind: 'key', key: 'b' });
      sentBefore = [...sockets[0].sent];
    });
    expect(sentBefore).toEqual([]);
    await until(() => frames.length === 1);
    expect(await frames[0].text()).toBe('jpeg');
    live.send({ kind: 'key', key: 'c' });
    live.showRefs(true);
    expect(sockets[0].sent).toEqual(['{"kind":"key","key":"c"}', '{"refs":true}']);
    expect(ended).toEqual([]);
  });

  it('stops the watch and says so when its ticket is refused as a stale origin, and reloads only for the window’s login, until it moved', async () => {
    const stale = { status: 421, body: { error: { code: 'stale_origin', message: 'this page belongs to an earlier start' } } };
    for (const madeBy of ['page', 'window'] as const) {
      const { n, sockets, reloads, asked } = net([stale], 'l_abc', { madeBy });
      n.reloadEvery = 200;
      let restarted = 0;
      let out = 0;
      const stop = httpClient(n).watchState(
        () => {},
        () => {},
        () => out++,
        () => restarted++,
      );
      await until(() => restarted === 1);
      await new Promise((r) => setTimeout(r, 650));
      // The window cancels a reload while the new daemon does not prove itself: the page asks again.
      if (madeBy === 'window') expect(reloads.length).toBeGreaterThanOrEqual(3);
      else expect(reloads).toHaveLength(0);
      stop();
      const seen = reloads.length;
      await new Promise((r) => setTimeout(r, 450));
      expect(reloads).toHaveLength(seen);
      expect(restarted).toBe(1);
      expect(out).toBe(0);
      expect(sockets).toHaveLength(0);
      expect(asked).toHaveLength(1);
    }
  });

  it('signs for a new bearer, and so takes the daemon’s proof, before its next call once its state socket was lost', async () => {
    const daemon: Daemon = {};
    const { n, sockets, asked, received } = net([{ status: 200, body: state }, { status: 200, body: { ticket: 'st1' } }, { status: 200, body: { ticket: 'st2' } }], 'l_abc', daemon);
    const c = httpClient(n);
    expect(await c.state()).toEqual(state);
    const stop = c.watchState(
      () => {},
      () => {},
    );
    await until(() => sockets.length === 1);
    // The daemon goes away: the socket closes, and a stranger answers JSON on the port.
    daemon.stranger = true;
    sockets[0].onclose?.({ code: 1006 });
    const from = received.length;
    await expect(c.sessions({})).rejects.toMatchObject({ code: NOT_THE_DAEMON });
    expect(received.slice(from).some((r) => r.url.includes('/api/v1/sessions'))).toBe(false);
    expect(asked.filter((a) => a.url.includes('/api/v1/sessions'))).toHaveLength(0);
    stop();
  });
});
