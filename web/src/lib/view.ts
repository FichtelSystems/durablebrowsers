import type { Light, Session, State } from './types';

export type Route = { view: 'live'; project?: string } | { view: 'workspaces' } | { view: 'browsers' } | { view: 'keys' } | { view: 'connect' } | { view: 'profiles' } | { view: 'needs' } | { view: 'settings' } | { view: 'workflows'; id: string } | { view: 'replays'; id: string } | { view: 'sites'; id: string } | { view: 'projects'; id: string } | { view: 'session'; id: string } | { view: 'activity'; scope: 'workspace' | 'session' | 'project'; id: string };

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
  const l = /^\/live\/([\w%.~:-]+)$/.exec(path);
  if (l) return { view: 'live', project: l[1] };
  if (path === '/workspaces') return { view: 'workspaces' };
  if (path === '/browsers') return { view: 'browsers' };
  if (path === '/keys') return { view: 'keys' };
  if (path === '/connect') return { view: 'connect' };
  if (path === '/profiles') return { view: 'profiles' };
  if (path === '/needs') return { view: 'needs' };
  if (path === '/settings') return { view: 'settings' };
  // The live grid, also for an address it replaced (the overview's).
  return { view: 'live' };
}

export function routeHash(r: Route): string {
  if (r.view === 'session') return `#/s/${r.id}`;
  if (r.view === 'activity') return r.scope === 'workspace' ? '#/activity' : `#/activity/${r.scope === 'session' ? 's' : 'p'}/${r.id}`;
  if (r.view === 'workflows') return r.id ? `#/workflows/${r.id}` : '#/workflows';
  if (r.view === 'replays') return r.id ? `#/replays/${r.id}` : '#/replays';
  if (r.view === 'sites') return r.id ? `#/sites/${r.id}` : '#/sites';
  if (r.view === 'projects') return r.id ? `#/projects/${r.id}` : '#/projects';
  if (r.view === 'live' && r.project) return `#/live/${r.project}`;
  if (r.view === 'workspaces') return '#/workspaces';
  if (r.view === 'browsers') return '#/browsers';
  if (r.view === 'keys') return '#/keys';
  if (r.view === 'connect') return '#/connect';
  if (r.view === 'profiles') return '#/profiles';
  if (r.view === 'needs') return '#/needs';
  return r.view === 'settings' ? '#/settings' : '#/';
}

/*
 The page's places: Live and Needs you in the top bar, Setup and Library in its menu. Each view is a tab of
 one place; the menu lists the tabs of Setup and Library.
 */
export type Place = 'live' | 'needs' | 'setup' | 'library';
export type TabId = Exclude<Route['view'], 'session'>;
export type Tab = { id: TabId; label: string; route: Route; icon: string; hint: string };

export const places: Record<Place, { label: string; tabs: Tab[] }> = {
  live: { label: 'Live', tabs: [{ id: 'live', label: 'Live', route: { view: 'live' }, icon: 'overview', hint: 'every running session' }] },
  needs: { label: 'Needs you', tabs: [{ id: 'needs', label: 'Needs you', route: { view: 'needs' }, icon: 'handoff', hint: 'hand-offs, approvals, failed sessions, limits' }] },
  setup: {
    label: 'Setup',
    tabs: [
      { id: 'connect', label: 'Connect', route: { view: 'connect' }, icon: 'plug', hint: 'Claude Code, Cursor or another client' },
      { id: 'keys', label: 'Keys', route: { view: 'keys' }, icon: 'key', hint: 'API keys and app keys' },
      { id: 'profiles', label: 'Profiles', route: { view: 'profiles' }, icon: 'profile', hint: 'logins kept between sessions' },
      { id: 'workspaces', label: 'Workspaces', route: { view: 'workspaces' }, icon: 'layers', hint: 'make, rename and delete' },
      { id: 'browsers', label: 'Browsers', route: { view: 'browsers' }, icon: 'browser', hint: 'Chrome and the builds profiles pin' },
      { id: 'settings', label: 'Settings', route: { view: 'settings' }, icon: 'settings', hint: 'limits, retention, the daemon' },
    ],
  },
  library: {
    label: 'Library',
    tabs: [
      { id: 'workflows', label: 'Workflows', route: { view: 'workflows', id: '' }, icon: 'workflow', hint: 'steps saved per site, in versions' },
      { id: 'sites', label: 'Sites', route: { view: 'sites', id: '' }, icon: 'globe', hint: 'notes for agents, packs, a profile per site' },
      { id: 'replays', label: 'Replays', route: { view: 'replays', id: '' }, icon: 'film', hint: 'what each session did, played back' },
      { id: 'projects', label: 'Projects', route: { view: 'projects', id: '' }, icon: 'folder', hint: 'notes, workflows and history per project' },
      { id: 'activity', label: 'Activity', route: { view: 'activity', scope: 'workspace', id: '' }, icon: 'activity', hint: 'every call and step' },
    ],
  },
};

export function tabOf(r: Route): TabId {
  return r.view === 'session' ? 'live' : r.view;
}

export function placeOf(r: Route): Place {
  const tab = tabOf(r);
  return (Object.keys(places) as Place[]).find((p) => places[p].tabs.some((t) => t.id === tab)) ?? 'live';
}

/* The views of one workspace; the others show every workspace, or none. */
export function ofOneWorkspace(r: Route): boolean {
  return !['live', 'session', 'needs', 'workspaces', 'browsers'].includes(r.view);
}

export function pickWorkspace(state: State, chosen: string): string {
  if (state.workspaces.some((w) => w.id === chosen)) return chosen;
  return state.workspaces[0]?.id ?? '';
}

export function sessionsOf(state: State, workspace: string): Session[] {
  return state.sessions.filter((s) => s.workspaceId === workspace && s.state !== 'closed');
}

/* What an earlier page kept for All workspaces; a workspace's id starts with ws_, so it is never this. */
export const ALL = 'all';

export function openSessions(state: State): Session[] {
  return state.sessions.filter((s) => s.state !== 'closed');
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
