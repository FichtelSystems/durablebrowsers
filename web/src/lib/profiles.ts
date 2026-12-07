import type { Profile, ProfileCookie, ProfileMode, Session } from './types';

export function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let v = bytes / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 || Number.isInteger(v) ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

/* The sites that hold cookies for a cell: the first few, then how many more. */
export function sitesText(sites: string[], shown = 3): string {
  if (sites.length === 0) return 'none';
  const head = sites.slice(0, shown).join(', ');
  return sites.length > shown ? `${head} and ${sites.length - shown} more` : head;
}

/* Newest use first, then by name: a profile never used has its creation as its use. */
export function byUse(profiles: Profile[]): Profile[] {
  const used = (p: Profile) => Math.max(p.lastUsedAt, p.createdAt);
  return [...profiles].sort((a, b) => used(b) - used(a) || a.name.localeCompare(b.name));
}

export interface Standing {
  session: Session | null;
  running: boolean;
}

export function standing(p: Profile, sessions: Session[]): Standing {
  const session = p.heldBy ? (sessions.find((s) => s.id === p.heldBy!.session) ?? null) : null;
  const running = !!p.heldBy && (!session || session.state === 'live' || session.state === 'starting');
  return { session, running };
}

export interface Actions {
  open: 'open' | 'show';
  cookies: boolean;
  export: boolean;
  clone: boolean;
  reset: boolean;
  remove: boolean;
}

/*
 What the owner may do with a profile: a browser that runs on it blocks changing it, and its cookies
 and export need that browser.
 */
export function actions(p: Profile, sessions: Session[]): Actions {
  if (p.trashedAt) return { open: 'open', cookies: false, export: false, clone: false, reset: false, remove: false };
  const { running } = standing(p, sessions);
  return { open: running ? 'show' : 'open', cookies: running, export: running, clone: !running, reset: !running, remove: !running };
}

export function heldText(p: Profile, sessions: Session[]): string {
  if (!p.heldBy) return 'free';
  const { session } = standing(p, sessions);
  const who = p.heldBy.client || p.heldBy.agent || 'a client';
  return session?.state === 'hibernated' ? `asleep, ${who}` : who;
}

export function modeChange(p: Profile, sessions: Session[]): { to: ProfileMode; label: string; ask: string } {
  const sleeps = standing(p, sessions).running ? ' Its session is put to sleep now and wakes in the new kind on its next call.' : '';
  if (p.mode === 'light') {
    return {
      to: 'full',
      label: 'Make full',
      ask: `Make "${p.name}" full? It gets a Chrome profile folder and a browser of its own; its cookies are carried into the folder.${sleeps}`,
    };
  }
  return {
    to: 'light',
    label: 'Make light',
    ask:
      `Make "${p.name}" light? Its cookies, localStorage and IndexedDB are kept in a sealed file and it runs as a tab of a shared browser. ` +
      `Not kept: service workers, the cache, permissions, history. Its cookies are carried; the folder's other site data stays on disk unused while it is light.${sleeps}`,
  };
}

export function cloneName(name: string, taken: string[]): string {
  const used = new Set(taken);
  const base = `${name} copy`;
  if (!used.has(base)) return base;
  for (let n = 2; ; n++) if (!used.has(`${base} ${n}`)) return `${base} ${n}`;
}

/* Cookies grouped by site, for the panel; names only unless the owner asked for values. */
export function cookiesBySite(cookies: ProfileCookie[]): { site: string; cookies: ProfileCookie[] }[] {
  const out = new Map<string, ProfileCookie[]>();
  for (const c of cookies) {
    const site = c.domain.replace(/^\./, '');
    out.set(site, [...(out.get(site) ?? []), c]);
  }
  return [...out].map(([site, list]) => ({ site, cookies: list })).sort((a, b) => a.site.localeCompare(b.site));
}

/* A cookie's expiry for a table: a session cookie has none. */
export function expiryText(c: ProfileCookie, now: number): string {
  if (c.expires < 0) return 'session';
  const days = Math.round((c.expires * 1000 - now) / 86_400_000);
  return days <= 0 ? 'expired' : `${days} d`;
}
