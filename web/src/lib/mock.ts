import { ApiError, type Client } from './client';
import { mockConnect } from './mock_connect';
import { mockReplays } from './mock_replays';
import { mockSites } from './mock_sites';
import { mockWorkflows } from './mock_workflows';
import { sessionOrder } from './state';
import type { BrowserBuild, Browsers, Counts, DaemonInfo, PageSettings, Event, EventPage, Key, Login, Profile, ProfileCookie, Project, Session, Settings, State, Tool, Workspace, WorkspaceDetail } from './types';

const FIRST_PAGE = 50;

const minute = 60_000;

const INSTALLED = { name: 'Chrome' as const, path: 'C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe', version: '158.0.8127.108' };
const PINNED = '131.0.6778.85';
const BUILD_SIZE = 220 * 1024 * 1024;
// What a channel or a major version names, as the daemon would find it: the rest is not found.
const KNOWN: Record<string, string> = { stable: '158.0.8127.108', beta: '159.0.8200.12', dev: '160.0.8260.3', canary: '161.0.8290.0', '131': PINNED, '158': '158.0.8127.108' };
const VERSION = /^\d+(\.\d+){3}$/;

function fixtures(now: number): State {
  const ws: Workspace[] = [
    { id: 'ws_dev', name: 'dev', createdAt: now - 40 * 24 * 60 * minute, managedBy: null },
    { id: 'ws_shop', name: 'shop', createdAt: now - 9 * 24 * 60 * minute, managedBy: null },
    { id: 'ws_p112', name: 'softpipe-112', createdAt: now - 2 * 24 * 60 * minute, managedBy: { id: 'k_spapp', name: 'softpipe' } },
    { id: 'ws_p113', name: 'softpipe-113', createdAt: now - 1 * 24 * 60 * minute, managedBy: { id: 'k_spapp', name: 'softpipe' } },
  ];
  const app: Project = { id: 'pj_a7k2m9', name: 'app', path: '/home/dw/src/app', remote: 'git@git.example:dw/app.git' };
  // Projects of both workspaces: "app" twice (dev and shop), and "invoices", whose sessions all sleep.
  const api: Project = { id: 'pj_api00001', name: 'api', path: '/home/dw/src/api', remote: 'git@git.example:dw/api.git' };
  const tests: Project = { id: 'pj_s3h0p1', name: 'shop-tests', path: '/home/dw/src/shop-tests', remote: '' };
  const shopApp: Project = { id: 'pj_shopapp1', name: 'app', path: '/home/dw/shop/app', remote: 'git@git.example:shop/app.git' };
  const store: Project = { id: 'pj_store001', name: 'storefront', path: '/home/dw/shop/storefront', remote: 'git@git.example:shop/storefront.git' };
  const invoices: Project = { id: 'pj_invc0001', name: 'invoices', path: '/home/dw/shop/invoices', remote: '' };
  const s = (x: Partial<Session> & Pick<Session, 'id' | 'workspaceId' | 'state'>): Session => ({
    name: '',
    profile: '',
    forkOf: '',
    kind: x.profile ? 'browser' : 'tab',
    reason: '',
    client: '',
    keyId: 'k_claude',
    project: null,
    agent: '',
    url: 'about:blank',
    title: '',
    createdAt: now - 50 * minute,
    lastUsedAt: now - minute,
    lastAction: '',
    ...x,
  });
  return {
    version: 'mock',
    workspaces: ws,
    sessions: [
      s({ id: 's_k3f9a2', workspaceId: 'ws_dev', state: 'live', profile: 'gitlab', client: 'softpipe/w-112', agent: 'softpipe', project: app, title: 'Issues · dw/app', url: 'https://git.example/dw/app/-/issues', lastAction: 'browser_click e7', lastUsedAt: now - 4000, memory: 340_000_000 }),
      s({ id: 's_b7m2q4', workspaceId: 'ws_dev', state: 'live', light: { images: true, media: true, fonts: false, block: ['*.ads.example'] }, client: 'worker-12', agent: 'claude-code', project: app, title: 'Vite + Svelte', url: 'http://localhost:5173/', lastAction: 'browser_snapshot', lastUsedAt: now - 20_000, memory: 118_000_000 }),
      s({ id: 's_c3n8r1', workspaceId: 'ws_dev', state: 'starting', client: 'worker-14', lastUsedAt: now }),
      s({ id: 's_p8d1w5', workspaceId: 'ws_dev', state: 'hibernated', profile: 'docs', client: 'claude', agent: 'claude-code', reason: 'closed by k_claude claude', title: 'MDN Web Docs', url: 'https://developer.mozilla.org/en-US/', lastAction: 'browser_navigate', lastUsedAt: now - 3 * 60 * minute }),
      s({ id: 's_x2v6t9', workspaceId: 'ws_dev', state: 'failed', profile: 'legacy', client: 'worker-3', reason: 'could not start a browser: no answer on the pipe', lastUsedAt: now - 26 * minute }),
      s({ id: 's_m4q7e3', workspaceId: 'ws_dev', state: 'live', keyId: '', client: 'owner', name: 'by hand', title: 'Example Domain', url: 'https://example.com/', lastUsedAt: now - 9 * minute }),
      s({ id: 's_r9a5h8', workspaceId: 'ws_shop', state: 'live', profile: 'shop-admin', client: 'orders-bot', title: 'Orders · Admin', url: 'https://shop.example/admin/orders', lastAction: 'browser_type e12', lastUsedAt: now - 1500 }),
      s({ id: 's_u6j3n7', workspaceId: 'ws_shop', state: 'hibernated', profile: 'supplier', client: 'orders-bot', reason: 'the daemon restarted', title: 'Supplier portal', url: 'https://supplier.example/', lastUsedAt: now - 2 * 24 * 60 * minute }),
      s({ id: 's_a1p9k3', workspaceId: 'ws_dev', state: 'live', client: 'claude-code', agent: 'claude-code', project: api, title: 'Pipelines · dw/api', url: 'https://git.example/dw/api/-/pipelines', lastAction: 'browser_snapshot', createdAt: now - 40 * minute, lastUsedAt: now - 8000, memory: 160_000_000 }),
      s({ id: 's_a2p8k4', workspaceId: 'ws_dev', state: 'live', client: 'cursor', agent: 'cursor', project: api, title: 'API reference', url: 'http://localhost:8080/docs', lastAction: 'browser_scroll down', createdAt: now - 30 * minute, lastUsedAt: now - 45_000, memory: 95_000_000 }),
      s({ id: 's_t7s3h1', workspaceId: 'ws_dev', state: 'live', keyId: 'k_ci', client: 'ci-smoke', agent: 'claude-code', project: tests, title: 'Cart', url: 'https://shop.example/cart', lastAction: 'browser_click e4', createdAt: now - 20 * minute, lastUsedAt: now - 12_000, memory: 120_000_000 }),
      s({ id: 's_h4p2a6', workspaceId: 'ws_shop', state: 'live', keyId: 'k_orders', client: 'claude-code', agent: 'claude-code', project: shopApp, title: 'Checkout · Shop', url: 'https://shop.example/checkout', lastAction: 'browser_type e12', createdAt: now - 25 * minute, lastUsedAt: now - 3000, memory: 140_000_000 }),
      s({ id: 's_f5r8n2', workspaceId: 'ws_shop', state: 'live', keyId: 'k_orders', client: 'cursor', agent: 'cursor', project: store, title: 'Storefront', url: 'http://localhost:3000/', lastAction: 'browser_navigate', createdAt: now - 15 * minute, lastUsedAt: now - 30_000, memory: 110_000_000 }),
      s({ id: 's_f6r9n3', workspaceId: 'ws_shop', state: 'live', keyId: 'k_orders', client: 'codex', agent: 'codex', project: store, title: 'Product · Lamp', url: 'http://localhost:3000/p/lamp', lastAction: 'browser_snapshot', createdAt: now - 10 * minute, lastUsedAt: now - 60_000, memory: 105_000_000 }),
      s({ id: 's_i1v4c7', workspaceId: 'ws_shop', state: 'hibernated', keyId: 'k_orders', profile: 'billing', client: 'claude-code', project: invoices, reason: 'idle for 10 min', title: 'Invoices · Billing', url: 'https://billing.example/invoices', lastUsedAt: now - 70 * minute }),
      s({ id: 's_i2v5c8', workspaceId: 'ws_shop', state: 'hibernated', keyId: 'k_orders', client: 'claude-code', project: invoices, reason: 'idle for 10 min', title: 'Tax report', url: 'https://billing.example/tax', lastUsedAt: now - 90 * minute }),
    ],
    keys: [
      { id: 'k_claude', kind: 'workspace', workspaceId: 'ws_dev', name: 'claude', createdAt: now - 30 * 24 * 60 * minute, lastUsedAt: now - 4000, limits: null, tools: 'core', role: 'control', expiresAt: 0, oldSecretUntil: 0 },
      { id: 'k_softpipe', kind: 'workspace', workspaceId: 'ws_dev', name: 'softpipe', createdAt: now - 12 * 24 * 60 * minute, lastUsedAt: 0, limits: null, tools: 'core', role: 'control', expiresAt: 0, oldSecretUntil: 0 },
      { id: 'k_reader', kind: 'workspace', workspaceId: 'ws_dev', name: 'dashboard', createdAt: now - 5 * 24 * 60 * minute, lastUsedAt: now - 20_000, limits: null, tools: 'core', role: 'view', expiresAt: 0, oldSecretUntil: 0 },
      { id: 'k_ci', kind: 'workspace', workspaceId: 'ws_dev', name: 'ci-smoke', createdAt: now - 2 * 24 * 60 * minute, lastUsedAt: now - 3 * 60 * minute, limits: null, tools: ['browser_navigate', 'browser_snapshot'], role: 'control', expiresAt: now + 3 * 24 * 60 * minute, oldSecretUntil: now + 40 * minute },
      { id: 'k_orders', kind: 'workspace', workspaceId: 'ws_shop', name: 'orders-bot', createdAt: now - 8 * 24 * 60 * minute, lastUsedAt: now - 1500, limits: null, tools: 'core', role: 'control', expiresAt: 0, oldSecretUntil: 0 },
      { id: 'k_spapp', kind: 'app', workspaceId: '', name: 'softpipe', createdAt: now - 3 * 24 * 60 * minute, lastUsedAt: now - 60_000, limits: { maxWorkspaces: 20, maxSessions: 50, maxLive: 8 }, tools: 'full', role: 'control', expiresAt: 0, oldSecretUntil: 0 },
      { id: 'k_nightly', kind: 'app', workspaceId: '', name: 'nightly', createdAt: now - 6 * 24 * 60 * minute, lastUsedAt: 0, limits: { maxWorkspaces: 5, maxSessions: 0, maxLive: 2 }, tools: ['browser_navigate', 'browser_snapshot'], role: 'control', expiresAt: 0, oldSecretUntil: 0 },
      { id: 'k_p112', kind: 'workspace', workspaceId: 'ws_p112', name: 'worker-112', createdAt: now - 2 * 24 * 60 * minute, lastUsedAt: now - 60_000, limits: null, tools: 'core', role: 'control', expiresAt: 0, oldSecretUntil: 0 },
    ],
    limits: { maxLive: 20, live: 10, memory: 1_210_000_000, memoryBudget: 8_000_000_000 },
    firstPage: FIRST_PAGE,
    counts: { sessions: 0, starting: 0, live: 0, hibernated: 0, failed: 0, workspaces: {} },
  };
}

function sent(full: State): State {
  const counts: Counts = { sessions: 0, starting: 0, live: 0, hibernated: 0, failed: 0, workspaces: {} };
  for (const w of full.workspaces) counts.workspaces[w.id] = { sessions: 0, failed: 0 };
  for (const s of full.sessions) {
    counts.sessions++;
    const c = (counts.workspaces[s.workspaceId] ??= { sessions: 0, failed: 0 });
    c.sessions++;
    if (s.state === 'failed') c.failed++;
    if (s.state !== 'closed') counts[s.state]++;
  }
  const copy = structuredClone(full);
  return { ...copy, sessions: [...copy.sessions].sort(sessionOrder).slice(0, FIRST_PAGE), firstPage: FIRST_PAGE, counts };
}

/*
 A grace as the daemon reads it: a number and s, m, h or d, at most 7d; null when it is none of
 these.
 */
function graceMs(grace: string): number | null {
  const m = /^(\d+)([smhd])$/.exec(grace);
  if (!m) return null;
  const ms = Number(m[1]) * { s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000 }[m[2] as 's' | 'm' | 'h' | 'd'];
  return ms > 7 * 86_400_000 ? null : ms;
}

const tools: Tool[] = [
  { name: 'browser_navigate', title: 'Go to an address', description: 'Open an address and read the page.', schema: { type: 'object', required: ['url'], properties: { url: { type: 'string' } } }, readOnly: false },
  { name: 'browser_snapshot', title: 'Read the page', description: 'The current page as text with refs.', schema: { type: 'object' }, readOnly: true },
  { name: 'browser_click', title: 'Click an element', description: 'Click the element of a ref from the last snapshot.', schema: { type: 'object', required: ['ref'], properties: { ref: { type: 'string', description: 'e7' } } }, readOnly: false },
  { name: 'browser_type', title: 'Type into a field', description: 'Type text into the field of a ref.', schema: { type: 'object', required: ['ref', 'text'], properties: { ref: { type: 'string' }, text: { type: 'string' }, submit: { type: 'boolean', description: 'press Enter after it' } } }, readOnly: false },
  { name: 'browser_screenshot', title: 'Take a picture', description: 'A picture of the page.', schema: { type: 'object' }, readOnly: true },
  { name: 'browser_upload', title: 'Upload files', description: 'Put files into a file field of a ref.', schema: { type: 'object', required: ['ref', 'files'], properties: { ref: { type: 'string' }, files: { type: 'array' } } }, readOnly: false },
];

const defaultSettings = (): Settings => ({
  limits: { maxSessions: 0, maxLive: 0, evictAfterIdle: '2m', memoryBudget: 'none', maxSessionMemory: 'none', currentFor: '30m' },
  retention: {
    idleHibernate: '10m',
    hibernatedClose: '7d',
    closedDelete: '30d',
    profileUnusedTrash: 'never',
    trashPurge: '7d',
    downloadsDelete: '7d',
    replayDelete: '14d',
    profileCacheTrim: '500MB',
    diskQuota: 'none',
  },
  recycleAfter: '12h',
  device: 'desktop',
  motion: 'page',
  light: { images: false, media: false, fonts: false, block: [] },
  allowSchemes: [],
  devices: [],
});

const timeRe = /^(never|\d+(s|m|h|d))$/;
const sizeRe = /^(none|\d+(KB|MB|GB|TB))$/;

function refuse(path: string, v: unknown): string | null {
  const text = typeof v === 'string' ? v : '';
  if (path.startsWith('limits.max')) return Number.isInteger(v) && (v as number) >= 0 && (v as number) <= 1000 ? null : 'a whole number from 0 to 1000';
  if (path === 'light.block') return Array.isArray(v) && v.length <= 100 && v.every((h) => typeof h === 'string' && /^(\*\.)?[a-z0-9_.-]+(:\d+(-\d+)?)?$/i.test(h)) ? null : 'a list of at most 100 host patterns: "example.com", "*.example.com", "example.com:8080"';
  if (path.startsWith('light.')) return typeof v === 'boolean' ? null : 'true or false';
  if (path === 'motion') return ['page', 'reduced', 'off'].includes(text) ? null : '"page", "reduced" or "off"';
  if (path === 'device') return text.length >= 1 && text.length <= 60 ? null : 'a name of 1 to 60 characters';
  if (path === 'retention.profileCacheTrim' || path === 'retention.diskQuota') return sizeRe.test(text) ? null : 'a size such as "500MB", "2GB", or "none"';
  return timeRe.test(text) ? null : 'a time such as "90s", "10m", "12h", "7d", or "never"';
}

function mergeSettings(stored: Record<string, unknown>, patch: Record<string, unknown>): Record<string, unknown> {
  const next = structuredClone(stored);
  const walk = (into: Record<string, unknown>, from: Record<string, unknown>, prefix: string) => {
    for (const [k, v] of Object.entries(from)) {
      const path = prefix + k;
      if (v && typeof v === 'object' && !Array.isArray(v)) {
        walk((into[k] ??= {}) as Record<string, unknown>, v as Record<string, unknown>, path + '.');
        continue;
      }
      if (v === null) {
        delete into[k];
        continue;
      }
      const want = refuse(path, v);
      if (want) throw new ApiError(400, 'bad_field', `settings.${path}: ${want}`, `settings.${path}`);
      into[k] = v;
    }
  };
  walk(next, patch, '');
  return next;
}

function effective(stored: Record<string, unknown>): Settings {
  const out = defaultSettings() as unknown as Record<string, unknown>;
  const over = (into: Record<string, unknown>, from: Record<string, unknown>) => {
    for (const [k, v] of Object.entries(from)) {
      if (v && typeof v === 'object' && !Array.isArray(v)) over(into[k] as Record<string, unknown>, v as Record<string, unknown>);
      else into[k] = v;
    }
  };
  over(out, stored);
  return out as unknown as Settings;
}

let serial = 0;
const id = (prefix: string) => prefix + (++serial).toString(36).padStart(6, 'x');

function draw(session: Session, width: number, tick: number): Promise<Blob> {
  const w = width;
  const h = Math.round((width * 10) / 16);
  const c = new OffscreenCanvas(w, h);
  const g = c.getContext('2d')!;
  const u = w / 100;
  // Each session a page of its own look: a hue and a layout from its id.
  const seed = [...session.id].reduce((a, c) => (a * 31 + c.charCodeAt(0)) >>> 0, 7);
  const hue = seed % 360;
  const kind = seed % 3;
  g.fillStyle = '#f4f5f7';
  g.fillRect(0, 0, w, h);
  g.fillStyle = kind === 1 ? `hsl(${hue} 45% 22%)` : '#ffffff';
  g.fillRect(0, 0, w, 7 * u);
  g.fillStyle = `hsl(${hue} 70% 50%)`;
  g.fillRect(3 * u, 2.2 * u, 2.6 * u, 2.6 * u);
  g.fillStyle = kind === 1 ? '#ffffff' : '#1f2328';
  g.font = `600 ${2.4 * u}px system-ui, sans-serif`;
  g.fillText(session.title || 'about:blank', 7 * u, 4.4 * u, 80 * u);
  let left = 3 * u;
  if (kind === 0) {
    g.fillStyle = '#e8eaee';
    g.fillRect(0, 7 * u, 18 * u, h);
    left = 22 * u;
  }
  g.fillStyle = '#1f2328';
  g.font = `650 ${3.4 * u}px system-ui, sans-serif`;
  g.fillText((session.title || '').split(' · ')[0], left, 14 * u, 70 * u);
  if (kind === 2) {
    for (let c = 0; c < 3; c++) {
      g.fillStyle = '#ffffff';
      g.fillRect(left + c * 31 * u, 19 * u, 29 * u, 22 * u);
      g.fillStyle = `hsl(${(hue + c * 40) % 360} 60% 55%)`;
      g.fillRect(left + c * 31 * u + 2 * u, 33 * u, (8 + ((seed >> c) % 16)) * u, 5 * u);
    }
  }
  g.fillStyle = '#d7dbe0';
  for (let row = 0; row < 6; row++) {
    g.fillRect(left, ((kind === 2 ? 46 : 20) + row * 6.5) * u, (30 + ((row * 37 + seed) % 40)) * u, 2.2 * u);
  }
  // Something that moves, so that the stream is seen to run.
  const x = 3 * u + ((tick * 2.5 * u) % (90 * u));
  g.fillStyle = '#2f81f7';
  g.fillRect(x, h - 5 * u, 4 * u, 1.2 * u);
  return c.convertToBlob({ type: 'image/jpeg', quality: 0.7 });
}

const eventId = (n: number) => String(n);

export function eventFixtures(now: number, app: Project): Event[] {
  const total = 5040;
  const calls = [
    ['browser_snapshot', ''],
    ['browser_click', 'ref=e7'],
    ['browser_type', 'ref=e5 text=••••'],
    ['browser_navigate', 'url=https://git.example'],
    ['browser_screenshot', ''],
  ];
  const reasons = ['timed out', 'refused', 'not found', 'busy'];
  const out: Event[] = [];
  for (let i = 1; i <= total; i++) {
    const other = i % 126 === 0;
    const base = {
      id: eventId(i),
      at: now - (total - i) * 4000,
      workspaceId: 'ws_dev',
      sessionId: other ? 's_b7m2q4' : 's_k3f9a2',
      actor: other ? 'k_claude worker-12' : 'k_softpipe softpipe/w-112',
      client: other ? 'worker-12' : 'softpipe/w-112',
      keyId: other ? 'k_claude' : 'k_softpipe',
      project: app,
      agent: other ? 'claude-code' : 'softpipe',
      rule: '',
    };
    if (i % 500 === 0) {
      out.push({ ...base, kind: 'lifecycle', tool: '', args: '', text: i % 1000 === 0 ? 'hibernated: idle' : 'woke on a call', size: 0, millis: 0, failed: false });
      continue;
    }
    const [tool, args] = calls[i % calls.length];
    const failed = i % 37 === 0;
    out.push({
      ...base,
      kind: 'call',
      tool,
      args: `${args} session=${base.sessionId}`.trim(),
      text: failed ? reasons[i % reasons.length] : 'https://git.example',
      size: failed ? 0 : 200 + ((i * 7919) % 90_000),
      millis: 20 + ((i * 104729) % 900),
      failed,
    });
  }
  return out;
}

function pageOf(log: Event[], mine: (e: Event) => boolean, limit: number, cursor: string): EventPage {
  const from = cursor ? Number(cursor) : Infinity;
  const events: Event[] = [];
  let more = false;
  for (let i = log.length - 1; i >= 0; i--) {
    const e = log[i];
    if (Number(e.id) >= from || !mine(e)) continue;
    if (events.length === limit) {
      more = true;
      break;
    }
    events.push(e);
  }
  return { events, next: more ? events[events.length - 1].id : '' };
}

const PAGES: [string, string][] = [
  ['Pull request !482 · dw/app', 'https://git.example/dw/app/-/merge_requests/482'],
  ['API latency · Grafana', 'https://grafana.example/d/api?from=now-6h'],
  ['Payments · Dashboard', 'https://pay.example/dashboard/payments'],
  ['Inbox · Linear', 'https://linear.example/team/inbox'],
  ['Vite + Svelte', 'http://localhost:5173/'],
  ['Issues · Sentry', 'https://sentry.example/organizations/dw/issues/'],
  ['Runes · Svelte docs', 'https://svelte.example/docs/svelte/what-are-runes'],
  ['Deployments · Vercel', 'https://deploy.example/dw/app/deployments'],
  ['Orders · Admin', 'https://shop.example/admin/orders'],
  ['Search results', 'https://search.example/?q=chrome+for+testing'],
  ['Sign in · Bank', 'https://bank.example/login'],
  ['Pipelines · dw/api', 'https://git.example/dw/api/-/pipelines'],
];
const CLIENTS = ['claude-code', 'cursor', 'softpipe/w-112', 'codex', 'claude-code', 'orders-bot'];
const ACTIONS = ['browser_click e7', 'browser_snapshot', 'browser_type e12', 'browser_navigate', 'browser_wait_for', 'browser_scroll down'];

/*
 `?live=N` in the address shows N live sessions in the first workspace (one of them starting, one waiting
 for an approval), for a look at the grid at that count; `?live=0&fresh` is a daemon with no key yet.
 */
function scenario(state: State, app: Project): boolean {
  const q = new URLSearchParams(globalThis.location?.search ?? '');
  if (!q.has('live')) return false;
  const n = Math.max(0, Math.min(60, Number(q.get('live')) || 0));
  const now = Date.now();
  const projects: (Project | null)[] = [app, { ...app, id: 'pj_api00001', name: 'api', path: '/home/dw/src/api' }, null, { ...app, id: 'pj_docs0001', name: 'docs', path: '/home/dw/src/docs' }];
  const kept = state.sessions.filter((s) => s.workspaceId !== 'ws_dev' || s.state === 'hibernated' || s.state === 'failed');
  const made: Session[] = Array.from({ length: n }, (_, i) => {
    const [title, url] = PAGES[i % PAGES.length];
    return {
      id: `s_live${String(i).padStart(2, '0')}`, workspaceId: 'ws_dev', name: '', profile: i % 3 === 0 ? 'gitlab' : '', forkOf: '', kind: 'tab',
      state: i === 2 && n > 3 ? 'starting' : 'live', reason: '', client: CLIENTS[i % CLIENTS.length], keyId: 'k_claude', project: projects[i % projects.length],
      agent: '', url, title, createdAt: now - (n - i) * 7 * minute, lastUsedAt: now - ((i * 7919) % 300) * 1000, lastAction: ACTIONS[i % ACTIONS.length], memory: 90_000_000 + i * 13_000_000,
    };
  });
  state.sessions = [...made, ...kept];
  if (q.has('fresh')) {
    state.sessions = [];
    state.keys = [];
  }
  state.limits.live = state.sessions.filter((s) => s.state === 'live').length;
  return true;
}

export function mockClient(): Client {
  const state = fixtures(Date.now());
  const app = state.sessions[0].project!;
  const shown = scenario(state, app);
  const log = eventFixtures(Date.now(), app);
  for (const s of state.sessions) s.lastEvent = log.filter((e) => e.sessionId === s.id).at(-1) ?? null;
  const record = (s: Session, tool: string, args: string, failed: boolean, text: string) => {
    const e: Event = {
      id: eventId(Number(log[log.length - 1].id) + 1), at: Date.now(), workspaceId: s.workspaceId, sessionId: s.id, kind: 'call',
      actor: 'owner', client: 'owner', keyId: '', project: s.project, agent: '', tool, args, text, size: failed ? 0 : 400, millis: 12, failed, rule: '',
    };
    log.push(e);
    s.lastEvent = e;
  };
  const watchers = new Set<(s: State, changes: null) => void>();
  let builds: { version: string; path: string; sizeBytes: number }[] = [
    { version: PINNED, path: `C:\\Users\\you\\.durablebrowsers\\browsers\\${PINNED}\\chrome.exe`, sizeBytes: BUILD_SIZE },
  ];
  // A live session runs on what its profile is pinned to, else on the installed Chrome.
  const syncBrowsers = () => {
    for (const s of state.sessions) {
      const p = s.profile ? profileList.find((x) => x.workspaceId === s.workspaceId && x.name === s.profile && !x.trashedAt) : undefined;
      const pin = p?.mode === 'full' ? p.settings?.browser : '';
      s.browser = s.state !== 'live' ? null : pin ? { name: 'Chrome for Testing', version: pin, pinned: true } : { name: INSTALLED.name, version: INSTALLED.version, pinned: false };
    }
  };
  const buildOf = (b: { version: string; path: string; sizeBytes: number }): BrowserBuild => ({
    ...b,
    profiles: profileList.filter((p) => p.settings?.browser === b.version).map((p) => ({ id: p.id, name: p.name, workspaceId: p.workspaceId, trashed: !!p.trashedAt })),
    live: state.sessions.filter((s) => s.browser?.pinned && s.browser.version === b.version).map((s) => s.id),
  });
  const browsersOf = (): Browsers => ({ installed: INSTALLED, builds: builds.map(buildOf), platform: 'win64' });
  const changed = () => {
    syncBrowsers();
    state.limits.live = state.sessions.filter((s) => s.state === 'live').length;
    const copy = sent(state);
    for (const w of watchers) w(copy, null);
  };
  const find = (sid: string) => {
    const s = state.sessions.find((x) => x.id === sid);
    if (!s) throw new ApiError(404, 'not_found', 'no such session');
    return s;
  };

  let updateCheck = false;
  let warmBrowser = true;
  // `?theme=light` starts the page in its light theme.
  const page: PageSettings = new URLSearchParams(globalThis.location?.search ?? '').get('theme') === 'light' ? { theme: 'light' } : {};
  const mockDaemon = (): DaemonInfo => ({
    warmBrowser,
    page: structuredClone(page),
    version: 'mock',
    dataDir: 'C:\\Users\\you\\.durablebrowsers',
    browser: { path: INSTALLED.path, version: INSTALLED.version },
    updateCheck,
    ...(updateCheck ? { latest: { version: '99.0.0', url: 'https://github.com/FichtelSystems/durablebrowsers/releases/tag/v99.0.0', checkedAt: Date.now() } } : {}),
  });
  let logins: Login[] = [
    { id: 'l_thispage', madeBy: 'page', createdAt: Date.now() - 2 * 24 * 60 * minute, lastUsedAt: Date.now(), endsAt: Date.now() + 28 * 24 * 60 * minute, current: true },
    { id: 'l_window', madeBy: 'window', createdAt: Date.now() - 9 * 24 * 60 * minute, lastUsedAt: Date.now() - 3 * 60 * minute, endsAt: Date.now() + 21 * 24 * 60 * minute, current: false },
  ];

  state.needsYou = {
    handoffs: [
      { id: 'h_login01', workspaceId: 'ws_dev', sessionId: 's_k3f9a2', client: 'softpipe/w-112', ask: 'Sign in to GitLab: it asks for a second factor', createdAt: Date.now() - 2 * minute, waitEndsAt: Date.now() + 8 * minute },
      { id: 'h_captcha2', workspaceId: 'ws_shop', sessionId: 's_r9a5h8', client: 'orders-bot', ask: 'Solve the captcha on the order page', createdAt: Date.now() - 30_000, waitEndsAt: 0 },
    ],
    approvals: [
      { id: 'a_buy00001', workspaceId: 'ws_shop', sessionId: 's_r9a5h8', client: 'orders-bot', tool: 'browser_click', address: 'https://shop.example/checkout/pay', rule: 'shop.example/checkout', what: 'button "Buy" [ref=e7]', createdAt: Date.now() - 5_000, waitEndsAt: Date.now() + 15_000 },
    ],
    quotas: [{ id: 'q_disk001', workspaceId: 'ws_dev', setting: 'retention.diskQuota', used: '10.2GB', limit: '10GB', since: Date.now() - 40 * minute }],
  };
  if (shown) {
    const has = (id: string) => state.sessions.some((s) => s.id === id);
    const needs = state.needsYou;
    needs.handoffs = has('s_live04') ? [{ ...needs.handoffs[0], sessionId: 's_live04' }] : [];
    needs.approvals = has('s_live01') ? [{ ...needs.approvals[0], workspaceId: 'ws_dev', sessionId: 's_live01', client: 'cursor' }] : [];
    if (!has('s_live01')) needs.quotas = [];
  }

  const endHandoff = (sessionId: string) => {
    const needs = state.needsYou!;
    if (!needs.handoffs.some((h) => h.sessionId === sessionId)) throw new ApiError(404, 'not_found', 'no hand-off is open on this session');
    needs.handoffs = needs.handoffs.filter((h) => h.sessionId !== sessionId);
    changed();
  };

  const endApproval = (sessionId: string, id: string) => {
    const needs = state.needsYou!;
    if (!needs.approvals.some((a) => a.sessionId === sessionId)) throw new ApiError(404, 'not_found', 'no call waits for approval on this session');
    if (!needs.approvals.some((a) => a.sessionId === sessionId && a.id === id)) throw new ApiError(409, 'conflict', 'another call waits on this session now: read the state again');
    needs.approvals = needs.approvals.filter((a) => a.sessionId !== sessionId);
    changed();
  };

  // What each workspace set: only that, never a default.
  const stored: Record<string, Record<string, unknown>> = {};
  const detail = (wid: string): WorkspaceDetail => {
    const w = state.workspaces.find((x) => x.id === wid);
    if (!w) throw new ApiError(404, 'not_found', 'no such workspace');
    return { ...w, settings: effective(stored[wid] ?? {}), set: structuredClone(stored[wid] ?? {}), defaults: defaultSettings() };
  };

  // Profiles: the ones the sessions name, with a size and the sites of their cookies; the trash holds
  // one.
  const mp = (x: Partial<Profile> & Pick<Profile, 'id' | 'workspaceId' | 'name'>): Profile => ({
    mode: 'full', createdAt: Date.now() - 20 * 24 * 60 * minute, lastUsedAt: 0, trashedAt: 0, heldBy: null, sizeBytes: 0, sites: [], settings: { browser: '' }, ...x,
  });
  let profileList: Profile[] = [
    mp({ id: 'p_gitlab01', workspaceId: 'ws_dev', name: 'gitlab', settings: { browser: PINNED }, lastUsedAt: Date.now() - 4000, sizeBytes: 212 * 1024 * 1024, sites: ['git.example', 'sso.example'], heldBy: { session: 's_k3f9a2', client: 'softpipe/w-112', agent: 'softpipe', lastUsedAt: Date.now() - 4000 } }),
    mp({ id: 'p_docs0001', workspaceId: 'ws_dev', name: 'docs', lastUsedAt: Date.now() - 3 * 60 * minute, sizeBytes: 48 * 1024 * 1024, sites: ['developer.mozilla.org'], heldBy: { session: 's_p8d1w5', client: 'claude', agent: 'claude-code', lastUsedAt: Date.now() - 3 * 60 * minute } }),
    mp({ id: 'p_legacy01', workspaceId: 'ws_dev', name: 'legacy', mode: 'light', lastUsedAt: Date.now() - 26 * minute, sizeBytes: 48 * 1024, sites: ['legacy.example'] }),
    mp({ id: 'p_empty001', workspaceId: 'ws_dev', name: 'fresh', createdAt: Date.now() - minute }),
    mp({ id: 'p_old00001', workspaceId: 'ws_dev', name: 'old shop', lastUsedAt: Date.now() - 12 * 24 * 60 * minute, trashedAt: Date.now() - 2 * 24 * 60 * minute, sizeBytes: 120 * 1024 * 1024, sites: ['shop.example'] }),
    mp({ id: 'p_shopadm1', workspaceId: 'ws_shop', name: 'shop-admin', lastUsedAt: Date.now() - 1500, sizeBytes: 305 * 1024 * 1024, sites: ['shop.example', 'pay.example', 'cdn.shop.example', 'analytics.example', 'mail.example'], heldBy: { session: 's_r9a5h8', client: 'orders-bot', agent: '', lastUsedAt: Date.now() - 1500 } }),
    mp({ id: 'p_supplier', workspaceId: 'ws_shop', name: 'supplier', lastUsedAt: Date.now() - 2 * 24 * 60 * minute, sizeBytes: 31 * 1024 * 1024, sites: ['supplier.example'] }),
  ];
  const profileOf = (pid: string) => {
    const p = profileList.find((x) => x.id === pid);
    if (!p) throw new ApiError(404, 'not_found', 'no such profile');
    return p;
  };
  const running = (p: Profile) => !!p.heldBy && state.sessions.find((s) => s.id === p.heldBy!.session)?.state !== 'hibernated';
  const refuse = (p: Profile, what: string) => {
    if (running(p)) throw new ApiError(409, 'in_use', `profile is in use by session ${p.heldBy!.session}: close or hibernate it before you ${what} it`);
  };
  const syncHolders = () => {
    for (const p of profileList) {
      const s = state.sessions.find((x) => x.workspaceId === p.workspaceId && x.profile === p.name && !p.trashedAt);
      p.heldBy = s ? { session: s.id, client: s.client, agent: s.agent, lastUsedAt: s.lastUsedAt } : null;
    }
  };

  const workflowMocks = mockWorkflows(app);
  const replayMocks = mockReplays('ws_dev', workflowMocks);
  return {
    ...workflowMocks,
    ...replayMocks,
    ...mockConnect(),
    ...mockSites({
      sessions: () => state.sessions, profiles: () => profileList, keys: () => state.keys,
      workflows: workflowMocks.workflows, replays: replayMocks.replays, replay: replayMocks.replay, app,
    }),
    state: async () => (syncBrowsers(), sent(state)),
    async profiles(workspace, trashed) {
      syncHolders();
      return structuredClone(profileList.filter((p) => p.workspaceId === workspace && !!p.trashedAt === !!trashed));
    },
    async cloneProfile(pid, name) {
      const p = profileOf(pid);
      refuse(p, 'clone');
      if (profileList.some((x) => x.workspaceId === p.workspaceId && !x.trashedAt && x.name === name)) throw new ApiError(409, 'exists', `profile "${name}": already exists`);
      const c = mp({ ...p, id: id('p_'), name, createdAt: Date.now(), lastUsedAt: 0, heldBy: null });
      profileList.push(c);
      return structuredClone(c);
    },
    async resetProfile(pid) {
      const p = profileOf(pid);
      refuse(p, 'reset');
      p.sizeBytes = 0;
      p.sites = [];
      return structuredClone(p);
    },
    async setProfileMode(pid, mode) {
      const p = profileOf(pid);
      if (p.trashedAt) throw new ApiError(409, 'trashed', 'the profile is in the trash');
      p.mode = mode;
      for (const s of state.sessions.filter((x) => x.workspaceId === p.workspaceId && x.profile === p.name && x.state !== 'closed')) {
        if (s.state === 'live') {
          s.state = 'hibernated';
          s.reason = `its profile became ${mode}`;
        }
        s.kind = mode === 'full' ? 'browser' : 'tab';
      }
      return structuredClone(p);
    },
    async exportProfile(pid) {
      const p = profileOf(pid);
      if (!running(p)) throw new ApiError(409, 'not_running', 'no browser runs on this profile: open it to log in, or wake its session, then ask again');
      return { file: 'state-' + id('').slice(0, 10).toLowerCase().replace(/[^a-z0-9]/g, 'x').padEnd(10, 'x') + '.json', workspaceId: p.workspaceId };
    },
    async deleteProfile(pid) {
      const p = profileOf(pid);
      refuse(p, 'delete');
      p.trashedAt = Date.now();
    },
    async restoreProfile(pid) {
      const p = profileOf(pid);
      p.trashedAt = 0;
      return structuredClone(p);
    },
    async profileCookies(pid, values) {
      const p = profileOf(pid);
      if (!running(p)) throw new ApiError(409, 'not_running', 'no browser runs on this profile: open it to log in, or wake its session, then ask again');
      const c = (domain: string, name: string, extra: Partial<ProfileCookie> = {}): ProfileCookie => ({
        name, domain, path: '/', expires: Date.now() / 1000 + 30 * 86400, secure: true, httpOnly: true, sameSite: 'Lax', ...(values ? { value: 'mock-' + name } : {}), ...extra,
      });
      const cookies = p.sites.flatMap((site) => [c(site, '_session'), c('.' + site, 'prefs', { expires: -1, httpOnly: false })]);
      return { cookies, total: cookies.length };
    },
    async sessions(q) {
      const all = state.sessions
        .filter((s) => (!q.workspace || s.workspaceId === q.workspace) && (q.state ? s.state === q.state : s.state !== 'closed'))
        .sort(sessionOrder);
      const from = q.cursor ? Number(q.cursor) : 0;
      const limit = q.limit ?? 50;
      const page = structuredClone(all.slice(from, from + limit));
      return { sessions: page, next: from + limit < all.length ? String(from + limit) : '' };
    },
    workspace: async (wid) => detail(wid),
    async patchSettings(wid, patch) {
      detail(wid);
      stored[wid] = mergeSettings(stored[wid] ?? {}, patch);
      return detail(wid);
    },
    async handoffDone(sid) {
      endHandoff(sid);
    },
    async handoffCancel(sid) {
      endHandoff(sid);
    },
    async approvalApprove(sid, id) {
      endApproval(sid, id);
    },
    async approvalRefuse(sid, id) {
      endApproval(sid, id);
    },
    async browsers() {
      syncBrowsers();
      return structuredClone(browsersOf());
    },
    async installBrowser(version) {
      const v = version.trim();
      if (!(v in KNOWN) && !VERSION.test(v) && !/^\d+$/.test(v)) throw new ApiError(400, 'bad_field', 'a channel (stable, beta, dev, canary), a major version or a full version', 'version');
      const full = KNOWN[v] ?? (VERSION.test(v) ? v : '');
      if (!full) throw new ApiError(404, 'not_found', `no Chrome for Testing ${v}`);
      const there = builds.find((b) => b.version === full);
      if (there) return { build: structuredClone(buildOf(there)), fresh: false };
      await new Promise((r) => setTimeout(r, 400));
      builds = [{ version: full, path: `C:\\Users\\you\\.durablebrowsers\\browsers\\${full}\\chrome.exe`, sizeBytes: BUILD_SIZE }, ...builds].sort((a, b) => b.version.localeCompare(a.version, undefined, { numeric: true }));
      return { build: structuredClone(buildOf(builds.find((b) => b.version === full)!)), fresh: true };
    },
    async removeBrowser(version) {
      const b = builds.find((x) => x.version === version);
      if (!b) throw new ApiError(404, 'not_found', `Chrome for Testing ${version} is not installed`);
      syncBrowsers();
      const o = buildOf(b);
      if (o.profiles.length > 0) throw new ApiError(409, 'in_use', `Chrome for Testing ${version} is pinned by profile ${o.profiles[0].name}`);
      if (o.live.length > 0) throw new ApiError(409, 'in_use', `a browser runs on Chrome for Testing ${version}`);
      builds = builds.filter((x) => x !== b);
    },
    async pinProfile(pid, version) {
      const p = profileOf(pid);
      if (p.trashedAt) throw new ApiError(409, 'trashed', 'the profile is in the trash');
      if (version && p.mode !== 'full') throw new ApiError(400, 'bad_field', 'only a full profile can run on a Chrome for Testing build', 'settings.browser');
      if (version && !builds.some((b) => b.version === version)) throw new ApiError(400, 'bad_field', `Chrome for Testing ${version} is not installed: \`durablebrowsers browsers install ${version}\` installs it`, 'settings.browser');
      p.settings = { ...p.settings, browser: version ?? '' };
      syncBrowsers();
      changed();
      return structuredClone(p);
    },
    daemon: async () => mockDaemon(),
    async setUpdateCheck(on) {
      updateCheck = on;
      return mockDaemon();
    },
    async setWarmBrowser(on) {
      warmBrowser = on;
      return mockDaemon();
    },
    async setPage(patch) {
      for (const [k, v] of Object.entries(patch)) {
        if (v === null) delete (page as Record<string, unknown>)[k];
        else (page as Record<string, unknown>)[k] = v;
      }
      return mockDaemon();
    },
    login: async () => {},
    logins: async () => structuredClone(logins),
    async endLogin(lid) {
      if (!logins.some((l) => l.id === lid)) throw new ApiError(404, 'not_found', 'no such login');
      logins = logins.filter((l) => l.id !== lid);
    },
    watchState(on, lost) {
      watchers.add(on);
      lost(false);
      syncBrowsers();
      queueMicrotask(() => on(sent(state), null));
      return () => watchers.delete(on);
    },
    async createWorkspace(name) {
      if (state.workspaces.some((w) => w.name === name)) throw new ApiError(409, 'exists', `workspace "${name}": already exists`);
      const ws: Workspace = { id: id('ws_'), name, createdAt: Date.now(), managedBy: null };
      state.workspaces.push(ws);
      changed();
      return ws;
    },
    async renameWorkspace(wid, name) {
      const ws = state.workspaces.find((w) => w.id === wid);
      if (!ws) throw new ApiError(404, 'not_found', `workspace "${wid}": not found`);
      if (state.workspaces.some((w) => w.id !== wid && w.name === name)) throw new ApiError(409, 'exists', `workspace "${name}": already exists`);
      ws.name = name;
      changed();
    },
    async deleteWorkspace(wid) {
      if (!state.workspaces.some((w) => w.id === wid)) throw new ApiError(404, 'not_found', `workspace "${wid}": not found`);
      if (state.workspaces.length === 1) throw new ApiError(409, 'last_workspace', 'the last workspace is kept');
      state.workspaces = state.workspaces.filter((w) => w.id !== wid);
      state.sessions = state.sessions.filter((s) => s.workspaceId !== wid);
      state.keys = state.keys.filter((k) => k.workspaceId !== wid);
      for (const p of profileList) if (p.workspaceId === wid && !p.trashedAt) p.trashedAt = Date.now();
      changed();
    },
    async createKey(workspace, name, tools, extra) {
      const role = extra?.role ?? 'control';
      if (role === 'view' && tools) throw new ApiError(400, 'bad_field', 'a view key takes no tool set');
      const key: Key = { id: id('k_'), kind: 'workspace', workspaceId: workspace, name, createdAt: Date.now(), lastUsedAt: 0, limits: null, tools: tools ?? 'core', role, expiresAt: extra?.expiresAt ?? 0, oldSecretUntil: 0 };
      state.keys.push(key);
      changed();
      return { key, secret: `dbk_${key.id.slice(2)}_${'0123456789abcdef'.repeat(4)}` };
    },
    async createAppKey(name, limits, tools, expiresAt) {
      const key: Key = {
        id: id('k_'),
        kind: 'app',
        workspaceId: '',
        name,
        createdAt: Date.now(),
        lastUsedAt: 0,
        limits: { maxWorkspaces: 20, maxSessions: 30, maxLive: 4, ...limits },
        tools: tools ?? 'full',
        role: 'control',
        expiresAt: expiresAt ?? 0,
        oldSecretUntil: 0,
      };
      state.keys.push(key);
      changed();
      return { key, secret: `dbk_${key.id.slice(2)}_${'0123456789abcdef'.repeat(4)}` };
    },
    async patchKey(kid, patch) {
      const key = state.keys.find((k) => k.id === kid);
      if (!key) throw new ApiError(404, 'not_found', 'no such key');
      if (patch.tools !== undefined && key.role === 'view') throw new ApiError(400, 'bad_field', 'a view key takes no tool set');
      if (patch.expiresAt !== undefined && patch.expiresAt !== 0 && patch.expiresAt <= Date.now()) throw new ApiError(400, 'bad_field', 'expiresAt: must be after now');
      if (patch.tools !== undefined) key.tools = patch.tools;
      if (patch.expiresAt !== undefined) key.expiresAt = patch.expiresAt;
      changed();
      return structuredClone(key);
    },
    async rotateKey(kid, grace = '1h') {
      const key = state.keys.find((k) => k.id === kid);
      if (!key) throw new ApiError(404, 'not_found', 'no such key');
      const ms = graceMs(grace);
      if (ms === null) throw new ApiError(400, 'bad_field', `grace: "${grace}" is not a span of 0s to 7d`);
      key.oldSecretUntil = ms ? Date.now() + ms : 0;
      changed();
      return { key: structuredClone(key), secret: `dbk_${key.id.slice(2)}_${'fedcba9876543210'.repeat(4)}` };
    },
    async revokeKey(kid) {
      for (const w of state.workspaces) if (w.managedBy?.id === kid) w.managedBy = null;
      state.keys = state.keys.filter((k) => k.id !== kid);
      changed();
    },
    async openSession(workspace, what) {
      const now = Date.now();
      if (what.profile && !profileList.some((p) => p.workspaceId === workspace && p.name === what.profile && !p.trashedAt)) {
        profileList.push(mp({ id: id('p_'), workspaceId: workspace, name: what.profile, createdAt: now }));
      }
      const s: Session = {
        id: id('s_'), workspaceId: workspace, name: what.name ?? '', profile: what.profile ?? '', forkOf: '', kind: what.profile ? 'browser' : 'tab',
        state: 'live', reason: '', client: 'owner', keyId: '', project: null, agent: '', url: what.url || 'about:blank', title: what.url ? 'A page' : '',
        createdAt: now, lastUsedAt: now, lastAction: what.url ? 'browser_navigate' : '',
      };
      state.sessions.unshift(s);
      changed();
      return s;
    },
    async closeSession(sid, keep) {
      const s = find(sid);
      if (keep && s.profile) {
        s.state = 'hibernated';
        s.reason = 'closed by owner';
      } else {
        state.sessions = state.sessions.filter((x) => x.id !== sid);
      }
      changed();
    },
    async setControl(sid, control) {
      const s = find(sid);
      s.control = control;
      changed();
      return s;
    },
    async events(scope, page = {}) {
      const limit = Math.min(page.limit ?? 50, 200);
      const sessions = new Set(state.sessions.filter((s) => s.project?.id === scope.id).map((s) => s.id));
      const mine = {
        session: (e: Event) => e.sessionId === scope.id,
        project: (e: Event) => e.project?.id === scope.id || sessions.has(e.sessionId),
        workspace: (e: Event) => e.workspaceId === scope.id,
      }[scope.kind];
      return structuredClone(pageOf(log, mine, limit, page.cursor ?? ''));
    },
    tools: async () => tools,
    async callTool(sid, name, args) {
      const s = find(sid);
      const shown = Object.entries(args as Record<string, unknown>).map(([k, v]) => `${k}=${k === 'url' ? String(v) : '••••'}`).join(' ');
      // A call wakes a session that sleeps.
      if (s.state === 'hibernated') {
        s.state = 'live';
        s.reason = '';
      }
      if (name !== 'browser_navigate') {
        record(s, name, shown, false, s.url);
        changed();
        return { text: `${s.id} · ${s.title} · ${s.url}\n`, isError: false };
      }
      const url = String((args as { url?: string }).url ?? '');
      if (!url || url.startsWith('file:')) {
        record(s, name, shown, true, 'refused');
        changed();
        return { text: `${s.id} · file: addresses are refused here, only http and https open`, isError: true };
      }
      s.url = url.includes('://') ? url : 'https://' + url;
      s.title = new URL(s.url).host;
      s.state = 'live';
      s.lastAction = 'browser_navigate';
      s.lastUsedAt = Date.now();
      record(s, name, shown, false, new URL(s.url).origin);
      changed();
      return { text: `${s.id} · ${s.title} · ${s.url}\n- heading "${s.title}" [level=1]\n`, isError: false };
    },
    live(sid, width, frame, end, tabs, cursor) {
      const s = state.sessions.find((x) => x.id === sid);
      let tick = 0;
      let timer: ReturnType<typeof setInterval> | undefined;
      if (!s) {
        queueMicrotask(() => end(4404));
      } else if (s.state !== 'live') {
        queueMicrotask(() => end(4409));
      } else {
        const send = () => void draw(s, Math.min(width, 1280), tick++).then(frame);
        send();
        timer = setInterval(send, width > 640 ? 100 : 500);
      }
      if (s && s.state === 'live' && tabs) {
        queueMicrotask(() => tabs([{ id: 't1', title: s.title, url: s.url, selected: true }]));
      }
      let aims: ReturnType<typeof setInterval> | undefined;
      const boxes: Array<[string, [number, number, number, number]]> = [
        ['e3', [0.1, 0.2, 0.25, 0.08]],
        ['e5', [0.55, 0.45, 0.2, 0.1]],
        ['e7', [0.3, 0.7, 0.3, 0.09]],
      ];
      if (s && s.state === 'live' && cursor) {
        let n = 0;
        aims = setInterval(() => {
          const [ref, box] = boxes[n++ % boxes.length];
          cursor.aim({ tab: 't1', ref, tool: 'browser_click', client: s.client || 'agent', box, point: [box[0] + box[2] / 2, box[1] + box[3] / 2] });
        }, 3000);
      }
      const close = () => {
        clearInterval(timer);
        clearInterval(aims);
      };
      close.send = () => {};
      close.showRefs = (on: boolean) => {
        if (on) cursor?.refs({ tab: 't1', boxes: boxes.map(([ref, box]) => ({ ref, box })) });
      };
      return close;
    },
  };
}
