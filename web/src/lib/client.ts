import { parseAim, parseRefs, type CursorHooks } from './cursor';
import type {
  ConnectCheck,
  ConnectDone,
  ConnectKey,
  ConnectTarget,
  DaemonInfo,
  PagePatch,
  EventPage,
  EventScope,
  AppLimits,
  Control,
  Key,
  LiveTab,
  Login,
  NewSession,
  OwnerInput,
  Browsers,
  BrowserBuild,
  Profile,
  ProfileCookie,
  ProfileMode,
  Session,
  SessionPage,
  SettingsPatch,
  State,
  Tool,
  ToolResult,
  ToolSet,
  Workspace,
  WorkspaceDetail,
  Replay,
  ReplayShot,
  ReplayStep,
  Workflow,
  WorkflowDetail,
  WorkflowParam,
  WorkflowPick,
  WorkflowStep,
  WorkflowVersion,
  Pack,
  ProjectDetail,
  ProjectSummary,
  Site,
  SiteDetail,
  SiteNote,
} from './types';
import { applyMessage, STATE_VERSION, type Change, type Synced } from './state';
import {
  daemonAddr,
  forgetLegacyLogin,
  forgetServiceWorkers,
  importDaemonKey,
  indexedKeys,
  newChallenge,
  newLoginKey,
  signSession,
  verifyDaemon,
  type HeldLogin,
  type KeyStore,
} from './signin';

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: string,
    message: string,
    public field?: string,
  ) {
    super(message);
  }
}

export const REPLAY_STEPS = 2000;
export const REPLAY_VIEW_STEPS = 10000;

export const SIGNED_OUT = 4401;

export interface Client {
  state(): Promise<State>;
  /* `daemonKey` is the key of the address that carried the ticket: the daemon's answer must name the same. */
  login(ticket: string, daemonKey: string): Promise<void>;
  logins(): Promise<Login[]>;
  endLogin(id: string): Promise<void>;
  /*
   `restarted`: the ticket for the socket was refused because this page belongs to an earlier start of the
   daemon; the watch has stopped.
   */
  watchState(on: (s: State, changes: Change[] | null) => void, lost: (isLost: boolean) => void, signedOut?: () => void, restarted?: () => void): () => void;
  sessions(q: { workspace?: string; state?: Session['state']; limit?: number; cursor?: string }): Promise<SessionPage>;
  createWorkspace(name: string): Promise<Workspace>;
  renameWorkspace(id: string, name: string): Promise<void>;
  deleteWorkspace(id: string): Promise<void>;
  createKey(workspace: string, name: string, tools?: ToolSet, extra?: { role?: Key['role']; expiresAt?: number }): Promise<{ key: Key; secret: string }>;
  createAppKey(name: string, limits?: Partial<AppLimits>, tools?: ToolSet, expiresAt?: number): Promise<{ key: Key; secret: string }>;
  revokeKey(id: string): Promise<void>;
  patchKey(id: string, patch: { tools?: ToolSet; expiresAt?: number }): Promise<Key>;
  /*
   A new secret for the same key, shown once; the old one works for `grace` ('1h' without one, '0s' for
   none, at most '7d').
   */
  rotateKey(id: string, grace?: string): Promise<{ key: Key; secret: string }>;
  connect(): Promise<ConnectTarget[]>;
  connectProbe(target: string): Promise<ConnectTarget>;
  connectSetup(target: string, body: { workspace: string; tools?: ToolSet; skill?: boolean; replace?: boolean }): Promise<ConnectDone>;
  connectCheck(target: string): Promise<ConnectCheck>;
  connectKey(target: string, body: { workspace: string; tools?: ToolSet }): Promise<ConnectKey>;
  connectRemove(target: string): Promise<ConnectDone>;
  openSession(workspace: string, what: NewSession): Promise<Session>;
  closeSession(id: string, keep?: boolean): Promise<void>;
  setControl(id: string, control: Control): Promise<Session>;
  workspace(id: string): Promise<WorkspaceDetail>;
  patchSettings(id: string, patch: SettingsPatch): Promise<WorkspaceDetail>;
  handoffDone(sessionId: string): Promise<void>;
  handoffCancel(sessionId: string): Promise<void>;
  approvalApprove(sessionId: string, id: string): Promise<void>;
  approvalRefuse(sessionId: string, id: string, reason?: string): Promise<void>;
  daemon(): Promise<DaemonInfo | null>;
  setUpdateCheck(on: boolean): Promise<DaemonInfo>;
  setWarmBrowser(on: boolean): Promise<DaemonInfo>;
  setPage(patch: PagePatch): Promise<DaemonInfo>;
  events(scope: EventScope, page?: { limit?: number; cursor?: string }): Promise<EventPage>;
  tools(): Promise<Tool[]>;
  callTool(session: string, name: string, args: object): Promise<ToolResult>;
  live(
    session: string,
    width: number,
    frame: (jpeg: Blob) => void,
    end: (code: number) => void,
    tabs?: (tabs: LiveTab[]) => void,
    cursor?: CursorHooks,
  ): LiveHandle;
  profiles(workspace: string, trashed?: boolean): Promise<Profile[]>;
  cloneProfile(id: string, name: string): Promise<Profile>;
  resetProfile(id: string): Promise<Profile>;
  setProfileMode(id: string, mode: ProfileMode): Promise<Profile>;
  /* Pins a full profile to an installed Chrome for Testing build; null puts the installed Chrome back. */
  pinProfile(id: string, version: string | null): Promise<Profile>;
  browsers(): Promise<Browsers>;
  /* Downloads a build (about 200 MB: the request waits a minute or a few); `fresh` is false when it was there. */
  installBrowser(version: string): Promise<{ build: BrowserBuild; fresh: boolean }>;
  removeBrowser(version: string): Promise<void>;
  /* Saves its cookies as a file in the data folder; answers with the file's name only. */
  exportProfile(id: string): Promise<{ file: string; workspaceId: string }>;
  deleteProfile(id: string): Promise<void>;
  restoreProfile(id: string): Promise<Profile>;
  /*
   The cookies of the browser that runs on the profile (`not_running` otherwise); values only when
   asked for.
   */
  profileCookies(id: string, values: boolean): Promise<{ cookies: ProfileCookie[]; total: number }>;
  workflows(workspace: string): Promise<Workflow[]>;
  workflow(id: string, version?: number): Promise<WorkflowDetail>;
  workflowVersions(id: string): Promise<WorkflowVersion[]>;
  createWorkflow(
    workspace: string,
    what: { name: string; project?: string; note?: string; params?: WorkflowParam[] } & ({ from: { session: string; steps: WorkflowPick[] } } | { site: string; steps: WorkflowStep[] }),
  ): Promise<WorkflowDetail>;
  /* Saves edited steps as a new version on top of `base`, which must be the newest (`stale` otherwise). */
  saveWorkflowVersion(id: string, version: { base: number; note?: string; params: WorkflowParam[]; steps: WorkflowStep[] }): Promise<WorkflowDetail>;
  renameWorkflow(id: string, name: string): Promise<Workflow>;
  deleteWorkflow(id: string): Promise<void>;
  replaySteps(session: string): Promise<{ steps: ReplayStep[]; more: boolean }>;
  replay(session: string): Promise<{ replay: Replay; steps: ReplayShot[]; more: boolean }>;
  replays(workspace: string): Promise<Replay[]>;
  patchReplay(session: string, patch: { name?: string; saved?: boolean }): Promise<Replay>;
  deleteReplay(session: string): Promise<void>;
  exportReplay(session: string): Promise<Blob>;
  importReplay(workspace: string, file: Blob): Promise<Replay>;
  replayPicture(address: string): Promise<Blob>;
  sites(workspace: string): Promise<Site[]>;
  site(workspace: string, site: string): Promise<SiteDetail>;
  setSiteProfile(workspace: string, site: string, profile: string): Promise<SiteDetail>;
  addSiteNote(workspace: string, site: string, text: string, project: string): Promise<SiteNote>;
  editSiteNote(id: string, text: string): Promise<SiteNote>;
  deleteSiteNote(id: string): Promise<void>;
  packs(workspace: string): Promise<Pack[]>;
  setPackOn(workspace: string, pack: string, on: boolean): Promise<Pack>;
  projects(workspace: string): Promise<ProjectSummary[]>;
  project(id: string): Promise<ProjectDetail>;
}

export type LiveHandle = (() => void) & { send(input: OwnerInput): void; showRefs(on: boolean): void };

export interface Net {
  fetch: typeof fetch;
  socket: (url: string) => WebSocket;
  origin: string;
  keys: KeyStore;
  /* Loads the page again: in the app's window that is caught, and the window signs in at the new origin. */
  reload: () => void;
  /* Milliseconds between the window's reloads of a page of an earlier start; WINDOW_RELOAD without. */
  reloadEvery?: number;
}

export const NOT_THE_DAEMON = 'not_the_daemon';
export const STALE_ORIGIN = 'stale_origin';

const RENEW_BEFORE = 60_000;

/* How often the window's page of an earlier start reloads until the window signed in at the new origin. */
export const WINDOW_RELOAD = 5_000;

const browser = (): Net => {
  forgetLegacyLogin(localStorage);
  forgetServiceWorkers(navigator);
  return {
    fetch: (input, init) => fetch(input, init),
    socket: (url) => new WebSocket(url),
    origin: location.origin,
    keys: indexedKeys(),
    reload: () => location.reload(),
  };
};

/* The calls of the sign-in itself: they carry nothing the owner typed, and make the login the others prove against. */
const SIGN_IN_PATHS = ['/api/v1/owner/login', '/api/v1/owner/challenge', '/api/v1/owner/session', '/api/v1/owner/socket-ticket'];

export function httpClient(net: Net = browser()): Client {
  const ws = net.origin.replace(/^http/, 'ws');
  const addr = daemonAddr(net.origin);

  let held: HeldLogin | null | undefined;
  let bearer: { value: string; expiresAt: number } | null = null;
  let signing: Promise<string | null> | null = null;
  let retryAt = 0;

  const notOurs = () =>
    new ApiError(0, NOT_THE_DAEMON, `Something else answers on the daemon's port (${net.origin}): nothing was signed or sent. Is the daemon running?`);
  const busy = (why: string) => new ApiError(503, 'busy', `The daemon is busy (${why}): trying again later.`);
  const daemonError = (res: Response, d: Record<string, unknown>) => {
    const e = d.error as { code?: string; message?: string; field?: string };
    return new ApiError(res.status, e.code ?? 'failed', `the daemon says: ${e.message ?? res.status}`, e.field);
  };
  const isError = (d: Record<string, unknown>) => !!d.error && typeof d.error === 'object' && typeof (d.error as { message?: unknown }).message === 'string';

  async function heldLogin(): Promise<HeldLogin | null> {
    if (held === undefined) held = await net.keys.load().catch(() => null);
    return held;
  }

  /*
   Forgets the login h: here, and in the store only while the store still holds it (another tab may
   have signed in anew).
   */
  async function forget(h: HeldLogin) {
    if (held === h) {
      held = null;
      bearer = null;
    }
    await net.keys.clear(h.id).catch(() => {});
  }

  /* One request of the sign-in, which sends nothing secret: JSON in, JSON out, no redirect. */
  async function ask(path: string, body?: object): Promise<{ res: Response; data: Record<string, unknown> }> {
    const res = await net.fetch(net.origin + path, {
      method: 'POST',
      credentials: 'omit',
      redirect: 'error',
      cache: 'no-store',
      headers: { 'Content-Type': 'application/json' },
      body: body ? JSON.stringify(body) : undefined,
    });
    let data: unknown;
    try {
      data = await res.json();
    } catch {
      throw notOurs();
    }
    if (!data || typeof data !== 'object') throw notOurs();
    const d = data as Record<string, unknown>;
    if ((res.status === 429 || res.status >= 500) && isError(d)) {
      const wait = Number(res.headers.get('Retry-After'));
      retryAt = Date.now() + Math.min(Number.isFinite(wait) && wait > 0 ? wait : 1, 30) * 1000;
      throw busy((d.error as { message: string }).message);
    }
    return { res, data: d };
  }

  async function exchange(): Promise<string | null> {
    for (let attempt = 0; ; attempt++) {
      const h = await heldLogin();
      if (!h) return null;
      if (Date.now() < retryAt) throw busy('asked to wait');
      const c = await ask('/api/v1/owner/challenge');
      if (c.res.status !== 200 || typeof c.data.nonce !== 'string') throw isError(c.data) ? daemonError(c.res, c.data) : notOurs();
      const signature = await signSession(h, c.data.nonce, addr);
      const challenge = newChallenge();
      const s = await ask('/api/v1/owner/session', { login: h.id, nonce: c.data.nonce, signature, challenge });
      if (s.res.status !== 200 || typeof s.data.bearer !== 'string' || typeof s.data.expiresAt !== 'number') {
        if (!isError(s.data)) throw notOurs();
        if (s.res.status === 400 && (s.data.error as { code?: string }).code === 'stale_nonce') {
          if (attempt === 0) continue;
          throw busy('its nonces went stale twice in a row');
        }
        if (s.res.status === 401) await forget(h);
        throw daemonError(s.res, s.data);
      }
      // A bearer is taken only from the daemon that took the login. Not forgotten otherwise: the answer was not its.
      if (!(await verifyDaemon(h.daemon, s.data.proof, challenge, addr))) throw notOurs();
      if (held !== h) continue;
      bearer = { value: s.data.bearer, expiresAt: s.data.expiresAt };
      return bearer.value;
    }
  }

  async function currentBearer(): Promise<string | null> {
    if (bearer && bearer.expiresAt - Date.now() > RENEW_BEFORE) return bearer.value;
    if (!signing) signing = exchange().finally(() => (signing = null));
    return signing;
  }

  async function call<T>(method: string, path: string, body?: object, signed = true): Promise<T> {
    const res = await send(method, path, body ? JSON.stringify(body) : undefined, body ? 'application/json' : '', signed);
    const text = await res.text();
    let data: unknown = undefined;
    try {
      data = text ? JSON.parse(text) : undefined;
    } catch {
    }
    if (!res.ok) throw refused(res, data);
    return data as T;
  }

  function refused(res: Response, data: unknown): ApiError {
    const e = (data as { error?: { code?: string; message?: string; field?: string } } | undefined)?.error;
    return new ApiError(res.status, e?.code ?? 'failed', e?.message ?? `the daemon answered ${res.status}`, e?.field);
  }

  /*
   Asks the daemon for its signature over a challenge of ours and checks it with the key of the login. Sends
   nothing but the challenge, which is no secret.
   */
  async function proveDaemon(h: HeldLogin): Promise<void> {
    const challenge = newChallenge();
    const res = await net.fetch(`${net.origin}/api/v1/health?challenge=${challenge}`, { method: 'GET', credentials: 'omit', redirect: 'error', cache: 'no-store' });
    let data: unknown;
    try {
      data = await res.json();
    } catch {
      throw notOurs();
    }
    const d = data && typeof data === 'object' ? (data as Record<string, unknown>) : null;
    if (!d) throw notOurs();
    if (res.status === 421 && isError(d) && (d.error as { code?: string }).code === STALE_ORIGIN) throw daemonError(res, d);
    if (res.status !== 200 || !(await verifyDaemon(h.daemon, d.signature, challenge, addr))) throw notOurs();
  }

  /*
   The one place that guards what the owner types: a call with a body (and any that changes something) is
   handed to fetch only after the daemon proved itself with a fresh challenge, so that a stranger that took
   over the port gets nothing. The calls of the sign-in itself are the exception.
   */
  const changes = (method: string, body: BodyInit | undefined) => body !== undefined || !['GET', 'HEAD'].includes(method.toUpperCase());

  async function send(method: string, path: string, body: BodyInit | undefined, contentType: string, signed = true): Promise<Response> {
    for (let attempt = 0; ; attempt++) {
      if (changes(method, body) && !SIGN_IN_PATHS.includes(path)) {
        const h = await heldLogin();
        if (!h) throw new ApiError(401, 'unauthorized', 'Not signed in: nothing was sent. Run `durablebrowsers open`.');
        await proveDaemon(h);
      }
      const headers: Record<string, string> = {};
      if (contentType) headers['Content-Type'] = contentType;
      const sent = signed ? await currentBearer() : null;
      if (sent) headers['Authorization'] = `Bearer ${sent}`;
      const res = await net.fetch(net.origin + path, {
        method,
        credentials: 'omit',
        redirect: 'error',
        cache: 'no-store',
        headers,
        body,
      });
      if (res.status === 401 && sent && attempt === 0) {
        if (bearer?.value === sent) bearer = null;
        await res.text().catch(() => '');
        continue;
      }
      return res;
    }
  }

  async function readReplay<S>(session: string, most: number): Promise<{ replay: Replay; steps: S[]; more: boolean }> {
    const steps: S[] = [];
    let after = '0';
    let replay: Replay | undefined;
    for (;;) {
      const page = await call<{ replay: Replay; steps: S[]; next: string }>('GET', `/api/v1/sessions/${encodeURIComponent(session)}/replay?limit=500&after=${encodeURIComponent(after)}`);
      replay = page.replay;
      steps.push(...page.steps);
      if (!page.next) return { replay: replay!, steps, more: false };
      if (steps.length >= most) return { replay: replay!, steps, more: true };
      after = page.next;
    }
  }

  async function file(path: string): Promise<Blob> {
    const res = await send('GET', path, undefined, '');
    if (res.ok) return res.blob();
    let data: unknown;
    try {
      data = await res.json();
    } catch {
    }
    throw refused(res, data);
  }

  async function socketURL(path: string, socket: { socket: 'state' } | { socket: 'live'; session: string }): Promise<{ url: string; challenge: string }> {
    const { ticket } = await call<{ ticket: string }>('POST', '/api/v1/owner/socket-ticket', socket);
    const challenge = newChallenge();
    return { url: `${ws}${path}${path.includes('?') ? '&' : '?'}ticket=${encodeURIComponent(ticket)}&challenge=${challenge}`, challenge };
  }

  /*
   The handler of a socket's messages that handles none before the first one proved the daemon: that one
   must be `{"proof": …}` over our challenge, checked with the login's daemon key. What comes while it is
   checked waits and is handled after it, in order. A first message that is not such a proof: `fail`.
   */
  function proven(challenge: string, handle: (ev: MessageEvent) => void, proved: () => void, fail: () => void): (ev: MessageEvent) => void {
    let phase: 'first' | 'checking' | 'open' | 'dead' = 'first';
    const waiting: MessageEvent[] = [];
    return (ev) => {
      if (phase === 'open') return handle(ev);
      if (phase !== 'first') {
        if (phase === 'checking') waiting.push(ev);
        return;
      }
      phase = 'checking';
      const check = async () => {
        const h = await heldLogin();
        let proof: unknown;
        try {
          proof = typeof ev.data === 'string' ? (JSON.parse(ev.data) as { proof?: unknown } | null)?.proof : undefined;
        } catch {
          proof = undefined;
        }
        return !!h && (await verifyDaemon(h.daemon, proof, challenge, addr));
      };
      void check().then((ok) => {
        if (!ok) {
          phase = 'dead';
          return fail();
        }
        phase = 'open';
        proved();
        for (const w of waiting.splice(0)) handle(w);
      });
    };
  }

  const unauthorized = (e: unknown) => e instanceof ApiError && e.status === 401;

  return {
    state: () => call('GET', '/api/v1/state'),
    async login(ticket, daemonKey) {
      let daemon: CryptoKey;
      try {
        daemon = await importDaemonKey(daemonKey);
      } catch {
        throw notOurs();
      }
      // A new key for every sign-in: its private half never leaves this browser, not even to the page.
      const { key, publicKey } = await newLoginKey();
      const out = await call<{ login: { id: string; madeBy?: string }; daemonKey?: unknown }>('POST', '/api/v1/owner/login', { ticket, madeBy: 'page', publicKey }, false);
      // Only the daemon the address named may have answered: nothing is stored for any other.
      if (typeof out?.login?.id !== 'string' || out.daemonKey !== daemonKey) throw notOurs();
      const h: HeldLogin = { id: out.login.id, key, daemon, madeBy: out.login.madeBy === 'window' ? 'window' : 'page' };
      await net.keys.save(h);
      held = h;
      bearer = null;
    },
    logins: async () => (await call<{ logins: Login[] }>('GET', '/api/v1/owner/logins')).logins,
    endLogin: (id) => call('DELETE', `/api/v1/owner/logins/${encodeURIComponent(id)}`),
    createWorkspace: (name) => call('POST', '/api/v1/workspaces', { name }),
    renameWorkspace: async (id, name) => void (await call('PATCH', `/api/v1/workspaces/${encodeURIComponent(id)}`, { name })),
    deleteWorkspace: (id) => call('DELETE', `/api/v1/workspaces/${encodeURIComponent(id)}`),
    createKey: (workspace, name, tools, extra) =>
      call('POST', `/api/v1/workspaces/${encodeURIComponent(workspace)}/keys`, {
        name,
        ...(tools ? { tools } : {}),
        ...(extra?.role ? { role: extra.role } : {}),
        ...(extra?.expiresAt ? { expiresAt: extra.expiresAt } : {}),
      }),
    createAppKey: (name, limits, tools, expiresAt) =>
      call('POST', '/api/v1/app-keys', { name, ...(limits && Object.keys(limits).length ? { limits } : {}), ...(tools ? { tools } : {}), ...(expiresAt ? { expiresAt } : {}) }),
    patchKey: (id, patch) => call('PATCH', `/api/v1/keys/${encodeURIComponent(id)}`, patch),
    rotateKey: (id, grace) => call('POST', `/api/v1/keys/${encodeURIComponent(id)}/rotate`, grace ? { grace } : {}),
    revokeKey: (id) => call('DELETE', `/api/v1/keys/${encodeURIComponent(id)}`),
    connect: async () => (await call<{ targets: ConnectTarget[] }>('GET', '/api/v1/connect')).targets,
    connectProbe: (t) => call('POST', `/api/v1/connect/${encodeURIComponent(t)}/probe`),
    connectSetup: (t, body) => call('POST', `/api/v1/connect/${encodeURIComponent(t)}`, body),
    connectCheck: (t) => call('POST', `/api/v1/connect/${encodeURIComponent(t)}/check`),
    connectKey: (t, body) => call('POST', `/api/v1/connect/${encodeURIComponent(t)}/key`, body),
    connectRemove: (t) => call('DELETE', `/api/v1/connect/${encodeURIComponent(t)}`),
    openSession: (workspace, what) => call('POST', `/api/v1/workspaces/${encodeURIComponent(workspace)}/sessions`, what),
    closeSession: (id, keep) => call('DELETE', `/api/v1/sessions/${encodeURIComponent(id)}${keep ? '?keep=1' : ''}`),
    workspace: (id) => call('GET', `/api/v1/workspaces/${encodeURIComponent(id)}`),
    setControl: (id, control) => call('PATCH', `/api/v1/sessions/${encodeURIComponent(id)}`, { control }),
    patchSettings: (id, patch) => call('PATCH', `/api/v1/workspaces/${encodeURIComponent(id)}`, { settings: patch }),
    handoffDone: (id) => call('POST', `/api/v1/sessions/${encodeURIComponent(id)}/handoff/done`),
    handoffCancel: (id) => call('POST', `/api/v1/sessions/${encodeURIComponent(id)}/handoff/cancel`),
    approvalApprove: (session, id) => call('POST', `/api/v1/sessions/${encodeURIComponent(session)}/approval/approve`, { id }),
    approvalRefuse: (session, id, reason) => call('POST', `/api/v1/sessions/${encodeURIComponent(session)}/approval/refuse`, { id, ...(reason ? { reason } : {}) }),
    async daemon() {
      try {
        return await call<DaemonInfo>('GET', '/api/v1/daemon');
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return null;
        throw e;
      }
    },
    setUpdateCheck: (on) => call<DaemonInfo>('PATCH', '/api/v1/daemon', { updateCheck: on }),
    setWarmBrowser: (on) => call<DaemonInfo>('PATCH', '/api/v1/daemon', { warmBrowser: on }),
    setPage: (patch) => call<DaemonInfo>('PATCH', '/api/v1/daemon', { page: patch }),
    events(scope, page = {}) {
      const base = { session: 'sessions', project: 'projects', workspace: 'workspaces' }[scope.kind];
      const q = new URLSearchParams();
      if (page.limit) q.set('limit', String(page.limit));
      if (page.cursor) q.set('cursor', page.cursor);
      const qs = q.size ? `?${q}` : '';
      return call('GET', `/api/v1/${base}/${encodeURIComponent(scope.id)}/events${qs}`);
    },
    sessions(q) {
      const p = new URLSearchParams();
      if (q.state) p.set('state', q.state);
      if (q.limit) p.set('limit', String(q.limit));
      if (q.cursor) p.set('cursor', q.cursor);
      const base = q.workspace ? `/api/v1/workspaces/${encodeURIComponent(q.workspace)}/sessions` : '/api/v1/sessions';
      const qs = p.toString();
      return call('GET', qs ? `${base}?${qs}` : base);
    },
    profiles: async (workspace, trashed) =>
      (await call<{ profiles: Profile[] }>('GET', `/api/v1/workspaces/${encodeURIComponent(workspace)}/profiles${trashed ? '?trashed=1' : ''}`)).profiles,
    cloneProfile: (id, name) => call('POST', `/api/v1/profiles/${encodeURIComponent(id)}/clone`, { name }),
    resetProfile: (id) => call('POST', `/api/v1/profiles/${encodeURIComponent(id)}/reset`),
    setProfileMode: (id, mode) => call('PATCH', `/api/v1/profiles/${encodeURIComponent(id)}`, { mode }),
    pinProfile: (id, version) => call('PATCH', `/api/v1/profiles/${encodeURIComponent(id)}`, { settings: { browser: version } }),
    browsers: () => call('GET', '/api/v1/browsers'),
    installBrowser: (version) => call('POST', '/api/v1/browsers', { version }),
    removeBrowser: (version) => call('DELETE', `/api/v1/browsers/${encodeURIComponent(version)}`),
    exportProfile: (id) => call('POST', `/api/v1/profiles/${encodeURIComponent(id)}/export`),
    deleteProfile: (id) => call('DELETE', `/api/v1/profiles/${encodeURIComponent(id)}`),
    restoreProfile: (id) => call('POST', `/api/v1/profiles/${encodeURIComponent(id)}/restore`),
    profileCookies: (id, values) => call('GET', `/api/v1/profiles/${encodeURIComponent(id)}/cookies${values ? '?values=1' : ''}`),
    sites: async (workspace) => (await call<{ sites: Site[] }>('GET', `/api/v1/workspaces/${encodeURIComponent(workspace)}/sites`)).sites,
    site: (workspace, site) => call('GET', `/api/v1/workspaces/${encodeURIComponent(workspace)}/sites/${encodeURIComponent(site)}`),
    setSiteProfile: (workspace, site, profile) =>
      call('PATCH', `/api/v1/workspaces/${encodeURIComponent(workspace)}/sites/${encodeURIComponent(site)}`, { profile: profile || null }),
    addSiteNote: (workspace, site, text, project) =>
      call('POST', `/api/v1/workspaces/${encodeURIComponent(workspace)}/sites/${encodeURIComponent(site)}/notes`, { text, project }),
    editSiteNote: (id, text) => call('PATCH', `/api/v1/site-notes/${encodeURIComponent(id)}`, { text }),
    deleteSiteNote: (id) => call('DELETE', `/api/v1/site-notes/${encodeURIComponent(id)}`),
    packs: async (workspace) => (await call<{ packs: Pack[] }>('GET', `/api/v1/workspaces/${encodeURIComponent(workspace)}/packs`)).packs,
    setPackOn: (workspace, pack, on) => call('PATCH', `/api/v1/workspaces/${encodeURIComponent(workspace)}/packs/${encodeURIComponent(pack)}`, { on }),
    projects: async (workspace) => (await call<{ projects: ProjectSummary[] }>('GET', `/api/v1/workspaces/${encodeURIComponent(workspace)}/projects`)).projects,
    project: (id) => call('GET', `/api/v1/projects/${encodeURIComponent(id)}`),
    workflows: async (workspace) => (await call<{ workflows: Workflow[] }>('GET', `/api/v1/workspaces/${encodeURIComponent(workspace)}/workflows`)).workflows,
    workflow: (id, version) => call('GET', `/api/v1/workflows/${encodeURIComponent(id)}${version ? `?version=${version}` : ''}`),
    workflowVersions: async (id) => (await call<{ versions: WorkflowVersion[] }>('GET', `/api/v1/workflows/${encodeURIComponent(id)}/versions`)).versions,
    createWorkflow: (workspace, what) => call('POST', `/api/v1/workspaces/${encodeURIComponent(workspace)}/workflows`, what),
    saveWorkflowVersion: (id, version) => call('POST', `/api/v1/workflows/${encodeURIComponent(id)}/versions`, version),
    renameWorkflow: (id, name) => call('PATCH', `/api/v1/workflows/${encodeURIComponent(id)}`, { name }),
    deleteWorkflow: (id) => call('DELETE', `/api/v1/workflows/${encodeURIComponent(id)}`),
    async replaySteps(session) {
      const { steps, more } = await readReplay<ReplayStep>(session, REPLAY_STEPS);
      return { steps, more };
    },
    replay: (session) => readReplay<ReplayShot>(session, REPLAY_VIEW_STEPS),
    replays: async (workspace) => (await call<{ replays: Replay[] }>('GET', `/api/v1/workspaces/${encodeURIComponent(workspace)}/replays`)).replays,
    patchReplay: (session, patch) => call('PATCH', `/api/v1/sessions/${encodeURIComponent(session)}/replay`, patch),
    deleteReplay: (session) => call('DELETE', `/api/v1/sessions/${encodeURIComponent(session)}/replay`),
    exportReplay: (session) => file(`/api/v1/sessions/${encodeURIComponent(session)}/replay/export`),
    async importReplay(workspace, data) {
      const res = await send('POST', `/api/v1/workspaces/${encodeURIComponent(workspace)}/replays/import`, data, 'application/zip');
      const text = await res.text();
      let out: unknown;
      try {
        out = text ? JSON.parse(text) : undefined;
      } catch {
      }
      if (!res.ok) throw refused(res, out);
      return out as Replay;
    },
    replayPicture(address) {
      if (!/^\/api\/v1\/sessions\/[\w-]+\/replay\/pictures\/[\w.-]+$/.test(address)) return Promise.reject(new ApiError(400, 'bad_request', 'not the address of a replay picture'));
      return file(address);
    },
    tools: async () => (await call<{ tools: Tool[] }>('GET', '/api/v1/tools')).tools,
    callTool: (session, name, args) =>
      call('POST', `/api/v1/sessions/${encodeURIComponent(session)}/tools/${encodeURIComponent(name)}`, args),

    watchState(on, lost, signedOut = () => {}, restarted = () => {}) {
      let stopped = false;
      let sock: WebSocket | null = null;
      let timer: ReturnType<typeof setTimeout> | undefined;
      let delay = 500;
      const out = () => {
        stopped = true;
        signedOut();
      };
      let reloads: ReturnType<typeof setInterval> | undefined;
      const stale = async () => {
        stopped = true;
        restarted();
        // The window's page is caught on a reload and signed in at the new origin; a reload the window cancels
        // (the new daemon is not up yet, or did not prove itself) is tried again. A page in a browser stays: a
        // stranger could send this answer.
        if ((await heldLogin())?.madeBy !== 'window') return;
        net.reload();
        reloads = setInterval(() => net.reload(), net.reloadEvery ?? WINDOW_RELOAD);
      };
      const again = () => {
        if (stopped) return;
        lost(true);
        timer = setTimeout(connect, delay);
        delay = Math.min(delay * 2, 5000);
      };
      const connect = async () => {
        if (stopped) return;
        let target: { url: string; challenge: string };
        try {
          target = await socketURL('/api/v1/state/socket', { socket: 'state' });
        } catch (e) {
          if (e instanceof ApiError && e.code === STALE_ORIGIN) return void stale();
          return unauthorized(e) ? out() : again();
        }
        if (stopped) return;
        let synced: Synced | null = null;
        let asked = false;
        const s = net.socket(target.url);
        sock = s;
        const onData = (ev: MessageEvent) => {
          let msg: unknown;
          try {
            msg = JSON.parse(String(ev.data));
          } catch {
            msg = undefined;
          }
          const got = applyMessage(synced, msg);
          if (got === 'resync') {
            // Never guess: what is held stays shown until the whole state comes.
            synced = null;
            if (asked) return;
            asked = true;
            try {
              s.send(JSON.stringify({ v: STATE_VERSION, type: 'resync' }));
            } catch {
              s.close();
            }
            return;
          }
          if (got.changes === null) asked = false;
          synced = got.synced;
          on(got.synced.state, got.changes);
        };
        // Nothing of the socket is handled before the daemon proved itself on it; a socket that cannot is a lost one.
        s.onmessage = proven(
          target.challenge,
          onData,
          () => {
            delay = 500;
            lost(false);
          },
          () => s.close(),
        );
        s.onclose = (ev) => {
          sock = null;
          if (stopped) return;
          if (ev.code === SIGNED_OUT) return out();
          // The daemon that proved itself on this socket may be gone, and something else may answer on its port
          // now: the next call signs for a new bearer, and so takes the daemon's proof, before it sends or shows
          // anything.
          bearer = null;
          again();
        };
      };
      void connect();
      return () => {
        stopped = true;
        clearTimeout(timer);
        clearInterval(reloads);
        sock?.close();
      };
    },

    live(session, width, frame, end, tabs, cursor) {
      let closed = false;
      let sock: WebSocket | null = null;
      let proved = false;
      const query = `width=${width}${tabs ? '&tabs=1' : ''}${cursor ? '&aim=1' : ''}${cursor?.showRefs ? '&refs=1' : ''}`;
      socketURL(`/api/v1/sessions/${encodeURIComponent(session)}/live?${query}`, { socket: 'live', session }).then(
        ({ url, challenge }) => {
          if (closed) return;
          const s = net.socket(url);
          sock = s;
          s.binaryType = 'blob';
          s.onmessage = proven(
            challenge,
            (ev) => {
              if (closed) return;
              if (ev.data instanceof Blob) frame(ev.data);
              else if (typeof ev.data === 'string') {
                if (tabs) {
                  const list = parseTabs(ev.data);
                  if (list) return tabs(list);
                }
                if (cursor) {
                  const aim = parseAim(ev.data);
                  if (aim) return cursor.aim(aim);
                  const refs = parseRefs(ev.data);
                  if (refs) cursor.refs(refs);
                }
              }
            },
            () => (proved = true),
            () => {
              // Not the daemon: no input goes on this socket, and it ends as a lost one does.
              s.onclose = null;
              s.close();
              if (!closed) end(1006);
            },
          );
          s.onclose = (ev) => end(ev.code);
        },
        (e) => {
          if (!closed) end(unauthorized(e) ? SIGNED_OUT : 1006);
        },
      );
      const close = () => {
        closed = true;
        if (sock) {
          sock.onclose = null;
          sock.close();
        }
      };
      // What the owner does goes on the socket only after the daemon proved itself on it.
      close.send = (input: OwnerInput) => {
        if (sock && proved && sock.readyState === 1) sock.send(JSON.stringify(input));
      };
      close.showRefs = (on: boolean) => {
        if (sock && proved && sock.readyState === 1) sock.send(JSON.stringify({ refs: on }));
      };
      return close;
    },
  };
}

export function parseTabs(data: string): LiveTab[] | null {
  let m: unknown;
  try {
    m = JSON.parse(data);
  } catch {
    return null;
  }
  const list = (m as { tabs?: unknown } | null)?.tabs;
  if (!Array.isArray(list)) return null;
  return list.flatMap((t: Partial<LiveTab> | null) =>
    t && typeof t.id === 'string' ? [{ id: t.id, title: String(t.title ?? ''), url: String(t.url ?? ''), selected: t.selected === true }] : [],
  );
}

export async function signIn(
  c: Client,
  loc: { hash: string; pathname: string; search: string } = location,
  hist: { replaceState(data: unknown, unused: string, url: string): void } = history,
): Promise<State | null> {
  // The ticket comes with the key of the daemon that made it; one without is no ticket (but leaves the address).
  const m = /^#ticket=([0-9a-zA-Z]+)&key=([A-Za-z0-9_-]+)$/.exec(loc.hash);
  if (m || loc.hash.startsWith('#ticket=')) hist.replaceState(null, '', loc.pathname + loc.search);
  try {
    return await c.state();
  } catch (e) {
    if (!(e instanceof ApiError) || e.status !== 401) throw e;
  }
  if (!m) return null;
  try {
    await c.login(m[1], m[2]);
    return await c.state();
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) return null;
    throw e;
  }
}
