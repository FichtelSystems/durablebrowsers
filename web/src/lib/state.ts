// A message this store cannot apply is never guessed at: the store says "resync" and the socket asks
// for a whole state.
import type { Counts, Event, Key, NeedsYou, Session, SessionPage, State, Workspace } from './types';

export const STATE_VERSION = 1;

export type Change =
  | { kind: 'session'; session: Session }
  | { kind: 'sessionGone'; id: string; workspaceId: string }
  | { kind: 'lastEvent'; session: string; event: Event | null }
  | { kind: 'workspaces'; workspaces: Workspace[] }
  | { kind: 'keys'; keys: Key[] }
  | { kind: 'limits'; limits: State['limits'] }
  | { kind: 'needsYou'; needsYou: NeedsYou }
  | { kind: 'counts'; counts: Counts };

export interface Synced {
  state: State;
  seq: number;
}

export type Applied = { synced: Synced; changes: Change[] | null } | 'resync';

export function sessionOrder(a: Session, b: Session): number {
  return b.lastUsedAt - a.lastUsedAt || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const isSession = (v: unknown): v is Session => isObject(v) && typeof v.id === 'string' && typeof v.workspaceId === 'string' && typeof v.lastUsedAt === 'number';

function isState(v: unknown): v is State {
  return (
    isObject(v) &&
    Array.isArray(v.workspaces) &&
    Array.isArray(v.sessions) &&
    v.sessions.every(isSession) &&
    Array.isArray(v.keys) &&
    isObject(v.limits) &&
    isObject(v.counts) &&
    typeof v.firstPage === 'number'
  );
}

function isChange(c: unknown): c is Change {
  if (!isObject(c)) return false;
  switch (c.kind) {
    case 'session':
      return isSession(c.session);
    case 'sessionGone':
      return typeof c.id === 'string';
    case 'lastEvent':
      return typeof c.session === 'string' && (c.event === null || isObject(c.event));
    case 'workspaces':
      return Array.isArray(c.workspaces);
    case 'keys':
      return Array.isArray(c.keys);
    case 'limits':
      return isObject(c.limits);
    case 'needsYou':
      return isObject(c.needsYou);
    case 'counts':
      return isObject(c.counts);
  }
  return false;
}

/*
 Changes apply only on top of the message before them (seq + 1), only when every one of them is
 known, and a session only in a workspace the store knows; anything else is "resync".
 */
export function applyMessage(cur: Synced | null, msg: unknown): Applied {
  if (!isObject(msg) || msg.v !== STATE_VERSION || typeof msg.seq !== 'number') return 'resync';
  if (msg.type === 'state') {
    if (!isState(msg.state)) return 'resync';
    return { synced: { state: msg.state, seq: msg.seq }, changes: null };
  }
  if (msg.type !== 'changes' || !cur || msg.seq !== cur.seq + 1 || !Array.isArray(msg.changes) || !msg.changes.every(isChange)) return 'resync';
  const changes = msg.changes as Change[];
  const next: State = { ...cur.state };
  let sessions = next.sessions;
  for (const c of changes) {
    switch (c.kind) {
      case 'workspaces':
        next.workspaces = c.workspaces;
        break;
      case 'session':
        if (!next.workspaces.some((w) => w.id === c.session.workspaceId)) return 'resync';
        sessions = [...sessions.filter((s) => s.id !== c.session.id), c.session];
        break;
      case 'sessionGone':
        sessions = sessions.filter((s) => s.id !== c.id);
        break;
      case 'lastEvent':
        sessions = sessions.map((s) => (s.id === c.session ? { ...s, lastEvent: c.event } : s));
        break;
      case 'keys':
        next.keys = c.keys;
        break;
      case 'limits':
        next.limits = c.limits;
        break;
      case 'needsYou':
        next.needsYou = c.needsYou;
        break;
      case 'counts':
        next.counts = c.counts;
        break;
    }
  }
  next.sessions = [...sessions].sort(sessionOrder).slice(0, next.firstPage);
  return { synced: { state: next, seq: msg.seq }, changes };
}

export interface Listed {
  rows: Session[];
  next: string;
  gone: ReadonlySet<string>;
}

export const emptyList = (): Listed => ({ rows: [], next: '', gone: new Set() });

export function addPage(l: Listed, page: SessionPage, keep: (s: Session) => boolean): Listed {
  const known = new Set(l.rows.map((s) => s.id));
  const add = page.sessions.filter((s) => !known.has(s.id) && !l.gone.has(s.id) && keep(s));
  return { ...l, rows: [...l.rows, ...add].sort(sessionOrder), next: page.next };
}

export function applyToList(l: Listed, changes: Change[], keep: (s: Session) => boolean): Listed {
  let rows = l.rows;
  let gone = l.gone;
  for (const c of changes) {
    if (c.kind === 'session') {
      const s = c.session;
      const held = rows.some((x) => x.id === s.id);
      rows = rows.filter((x) => x.id !== s.id);
      const last = rows[rows.length - 1];
      if (keep(s) && (held || l.next === '' || !last || sessionOrder(s, last) < 0)) rows = [...rows, s];
    } else if (c.kind === 'sessionGone') {
      rows = rows.filter((x) => x.id !== c.id);
      gone = new Set([...gone, c.id]);
    } else if (c.kind === 'lastEvent') {
      rows = rows.map((x) => (x.id === c.session ? { ...x, lastEvent: c.event } : x));
    }
  }
  if (rows === l.rows && gone === l.gone) return l;
  return { rows: [...rows].sort(sessionOrder), next: l.next, gone };
}

export function listKeep(name: string): (s: Session) => boolean {
  if (name === 'failed') return (s) => s.state === 'failed';
  if (name === 'all') return (s) => s.state !== 'closed';
  const ws = name.replace(/^ws:/, '');
  return (s) => s.workspaceId === ws && s.state !== 'closed';
}

export function covered(state: State, name: string): boolean {
  const keep = listKeep(name);
  const inPage = state.sessions.filter(keep).length;
  const total = name === 'failed' ? state.counts.failed : name === 'all' ? state.counts.sessions : (state.counts.workspaces[name.replace(/^ws:/, '')]?.sessions ?? 0);
  return inPage >= total;
}

export class SessionLists {
  private lists = new Map<string, Listed>();
  private loading = new Map<string, Change[]>();
  private gen = 0;

  constructor(
    private read: (name: string, cursor: string) => Promise<SessionPage>,
    private changed: (name: string, list: Listed | null) => void,
    private maxPages = 10,
  ) {}

  want(name: string): void {
    if (this.lists.has(name) || this.loading.has(name)) return;
    const gen = this.gen;
    this.loading.set(name, []);
    const keep = listKeep(name);
    void (async () => {
      let l = emptyList();
      try {
        let cursor = '';
        for (let i = 0; i < this.maxPages; i++) {
          l = addPage(l, await this.read(name, cursor), keep);
          if (!l.next) break;
          cursor = l.next;
        }
      } catch {
      }
      if (gen !== this.gen) return;
      l = applyToList(l, this.loading.get(name) ?? [], keep);
      this.loading.delete(name);
      this.lists.set(name, l);
      this.changed(name, l);
    })();
  }

  get(name: string): Listed | undefined {
    return this.lists.get(name);
  }

  apply(changes: Change[]): void {
    for (const pending of this.loading.values()) pending.push(...changes);
    for (const [name, l] of this.lists) {
      const next = applyToList(l, changes, listKeep(name));
      if (next !== l) {
        this.lists.set(name, next);
        this.changed(name, next);
      }
    }
  }

  reset(): void {
    this.gen++;
    this.loading.clear();
    for (const name of this.lists.keys()) this.changed(name, null);
    this.lists.clear();
  }
}
