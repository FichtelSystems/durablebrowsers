import type { Light, Session, State } from './types';

export type Route = { view: 'sessions' } | { view: 'overview' } | { view: 'keys' } | { view: 'profiles' } | { view: 'needs' } | { view: 'settings' } | { view: 'workflows'; id: string } | { view: 'replays'; id: string } | { view: 'sites'; id: string } | { view: 'projects'; id: string } | { view: 'session'; id: string } | { view: 'activity'; scope: 'workspace' | 'session' | 'project'; id: string };

export function parseRoute(hash: string): Route {
  const path = hash.replace(/^#/, '');
  const m = /^\/s\/([\w-]+)$/.exec(path);
  if (m) return { view: 'session', id: m[1] };
  if (path === '/activity') return { view: 'activity', scope: 'workspace', id: '' };
  const a = /^\/activity\/([sp])\/([\w-]+)$/.exec(path);
  if (a) return { view: 'activity', scope: a[1] === 's' ? 'session' : 'project', id: a[2] };
  const w = /^\/workflows(?:\/([\w-]+))?$/.exec(path);
  if (w) return { view: 'workflows', id: w[1] ?? '' };
  const rp = /^\/replays(?:\/([\w-]+))?$/.exec(path);
  if (rp) return { view: 'replays', id: rp[1] ?? '' };
  const site = /^\/sites(?:\/([a-z0-9.:[\]-]+))?$/.exec(path);
  if (site && !site[1]?.includes('..')) return { view: 'sites', id: site[1] ?? '' };
  const p = /^\/projects(?:\/([\w-]+))?$/.exec(path);
  if (p) return { view: 'projects', id: p[1] ?? '' };
  if (path === '/keys') return { view: 'keys' };
  if (path === '/profiles') return { view: 'profiles' };
  if (path === '/needs') return { view: 'needs' };
  if (path === '/settings') return { view: 'settings' };
  if (path === '/overview') return { view: 'overview' };
  return { view: 'sessions' };
}

export function routeHash(r: Route): string {
  if (r.view === 'session') return `#/s/${r.id}`;
  if (r.view === 'activity') return r.scope === 'workspace' ? '#/activity' : `#/activity/${r.scope === 'session' ? 's' : 'p'}/${r.id}`;
  if (r.view === 'overview') return '#/overview';
  if (r.view === 'workflows') return r.id ? `#/workflows/${r.id}` : '#/workflows';
  if (r.view === 'replays') return r.id ? `#/replays/${r.id}` : '#/replays';
  if (r.view === 'sites') return r.id ? `#/sites/${r.id}` : '#/sites';
  if (r.view === 'projects') return r.id ? `#/projects/${r.id}` : '#/projects';
  if (r.view === 'keys') return '#/keys';
  if (r.view === 'profiles') return '#/profiles';
  if (r.view === 'needs') return '#/needs';
  return r.view === 'settings' ? '#/settings' : '#/';
}

export function pickWorkspace(state: State, chosen: string): string {
  if (state.workspaces.some((w) => w.id === chosen)) return chosen;
  return state.workspaces[0]?.id ?? '';
}

export function sessionsOf(state: State, workspace: string): Session[] {
  return state.sessions.filter((s) => s.workspaceId === workspace && s.state !== 'closed');
}

export function ago(then: number, now: number = Date.now()): string {
  if (!then) return 'never';
  const s = Math.max(0, Math.round((now - then) / 1000));
  if (s < 5) return 'now';
  if (s < 60) return `${s} s ago`;
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  return `${Math.floor(s / 86400)} d ago`;
}

export function lightWords(l: Light | null | undefined): string {
  if (!l) return '';
  const parts: string[] = [];
  if (l.images) parts.push('images');
  if (l.media) parts.push('media');
  if (l.fonts) parts.push('fonts');
  if (l.block?.length) parts.push(l.block.length === 1 ? '1 host' : `${l.block.length} hosts`);
  return parts.join(', ');
}

export function lightWhy(l: Light | null | undefined): string {
  const words = lightWords(l);
  return words ? `Light page: ${words} are left out of this session, so the picture shows the page without them. Set in Settings, on the profile or when the session was opened.` : '';
}

export function shortUrl(url: string): string {
  return url.replace(/^https?:\/\//, '').replace(/\/$/, '');
}
