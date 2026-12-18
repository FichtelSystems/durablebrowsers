import { describe, expect, it } from 'vitest';
import type { Session, State } from './types';
import { ago, ofOneWorkspace, parseRoute, pickWorkspace, placeOf, places, routeHash, sessionsOf, openSessions, ALL, shortUrl, tabOf } from './view';

const session = (id: string, workspaceId: string, state: Session['state']): Session => ({
  id, workspaceId, state, name: '', profile: '', forkOf: '', kind: 'tab', reason: '', client: '', keyId: '', project: null, agent: '', url: '', title: '', createdAt: 1, lastUsedAt: 1, lastAction: '',
});

const state: State = {
  version: 't',
  workspaces: [
    { id: 'ws_a', name: 'a', createdAt: 1, managedBy: null },
    { id: 'ws_b', name: 'b', createdAt: 2, managedBy: { id: 'k_app', name: 'softpipe' } },
  ],
  sessions: [session('s_1', 'ws_a', 'live'), session('s_2', 'ws_b', 'hibernated'), session('s_3', 'ws_a', 'closed')],
  keys: [],
  limits: { maxLive: 20, live: 1 },
  firstPage: 50,
  counts: { sessions: 2, starting: 0, live: 1, hibernated: 1, failed: 0, workspaces: { ws_a: { sessions: 1, failed: 0 }, ws_b: { sessions: 1, failed: 0 } } },
};

describe('routes', () => {
  it('reads the fragment', () => {
    expect(parseRoute('')).toEqual({ view: 'live' });
    expect(parseRoute('#/')).toEqual({ view: 'live' });
    expect(parseRoute('#/keys')).toEqual({ view: 'keys' });
    expect(parseRoute('#/connect')).toEqual({ view: 'connect' });
    expect(routeHash({ view: 'connect' })).toBe('#/connect');
    expect(parseRoute('#/profiles')).toEqual({ view: 'profiles' });
    expect(parseRoute('#/overview')).toEqual({ view: 'live' });
    expect(parseRoute('#/needs')).toEqual({ view: 'needs' });
    expect(parseRoute('#/settings')).toEqual({ view: 'settings' });
    expect(parseRoute('#/s/s_k3f9a2')).toEqual({ view: 'session', id: 's_k3f9a2' });
    expect(parseRoute('#/workflows')).toEqual({ view: 'workflows', id: '' });
    expect(parseRoute('#/workflows/w_signin01')).toEqual({ view: 'workflows', id: 'w_signin01' });
    expect(parseRoute('#/workflows/../x')).toEqual({ view: 'live' });
    expect(parseRoute('#/replays')).toEqual({ view: 'replays', id: '' });
    expect(parseRoute('#/replays/s_b7m2q4')).toEqual({ view: 'replays', id: 's_b7m2q4' });
    expect(parseRoute('#/replays/r_ab3k9d2m')).toEqual({ view: 'replays', id: 'r_ab3k9d2m' });
    expect(parseRoute('#/replays/../x')).toEqual({ view: 'live' });
    expect(parseRoute('#/sites')).toEqual({ view: 'sites', id: '' });
    expect(parseRoute('#/sites/git.example')).toEqual({ view: 'sites', id: 'git.example' });
    expect(parseRoute('#/sites/[::1]:8080')).toEqual({ view: 'sites', id: '[::1]:8080' });
    expect(parseRoute('#/sites/..')).toEqual({ view: 'live' });
    expect(parseRoute('#/sites/Git.Example')).toEqual({ view: 'live' });
    expect(parseRoute('#/projects/pj_a7k2m9')).toEqual({ view: 'projects', id: 'pj_a7k2m9' });
    expect(parseRoute('#ticket=abc')).toEqual({ view: 'live' });
    expect(parseRoute('#/s/../x')).toEqual({ view: 'live' });
    expect(parseRoute('#/browsers')).toEqual({ view: 'browsers' });
    expect(parseRoute('#/live')).toEqual({ view: 'live' });
    expect(parseRoute('#/live/pj_a7k2m9')).toEqual({ view: 'live', project: 'pj_a7k2m9' });
    expect(parseRoute('#/live/ws_dev:softpipe%2Fw-112')).toEqual({ view: 'live', project: 'ws_dev:softpipe%2Fw-112' });
    expect(parseRoute('#/live/a/b')).toEqual({ view: 'live' });
  });

  it('writes what it reads', () => {
    for (const r of [{ view: 'live' }, { view: 'live', project: 'ws_a:~you' }, { view: 'browsers' }, { view: 'workspaces' }, { view: 'keys' }, { view: 'connect' }, { view: 'profiles' }, { view: 'needs' }, { view: 'settings' }, { view: 'session', id: 's_k3f9a2' }, { view: 'workflows', id: '' }, { view: 'workflows', id: 'w_signin01' }, { view: 'replays', id: '' }, { view: 'replays', id: 's_b7m2q4' }, { view: 'sites', id: '' }, { view: 'sites', id: '127.0.0.1:8080' }, { view: 'projects', id: '' }, { view: 'projects', id: 'pj_a7k2m9' }] as const) {
      expect(parseRoute(routeHash(r))).toEqual(r);
    }
  });
});

describe('places', () => {
  it('open every old address in its place, on its tab', () => {
    const at = (hash: string) => {
      const r = parseRoute(hash);
      return `${placeOf(r)}/${tabOf(r)}`;
    };
    expect(at('')).toBe('live/live');
    expect(at('#/s/s_k3f9a2')).toBe('live/live');
    expect(at('#/overview')).toBe('live/live');
    expect(at('#/live/pj_a7k2m9')).toBe('live/live');
    expect(at('#/needs')).toBe('needs/needs');
    expect(at('#/activity')).toBe('library/activity');
    expect(at('#/activity/s/s_k3f9a2')).toBe('library/activity');
    expect(at('#/activity/p/pj_a7k2m9')).toBe('library/activity');
    expect(at('#/projects')).toBe('library/projects');
    expect(at('#/projects/pj_a7k2m9')).toBe('library/projects');
    expect(at('#/replays/r_ab3k9d2m')).toBe('library/replays');
    expect(at('#/workflows/w_signin01')).toBe('library/workflows');
    expect(at('#/sites/git.example')).toBe('library/sites');
    expect(at('#/profiles')).toBe('setup/profiles');
    expect(at('#/workspaces')).toBe('setup/workspaces');
    expect(at('#/keys')).toBe('setup/keys');
    expect(at('#/connect')).toBe('setup/connect');
    expect(at('#/browsers')).toBe('setup/browsers');
    expect(at('#/settings')).toBe('setup/settings');
  });

  it('say which views show one workspace', () => {
    expect(ofOneWorkspace({ view: 'live' })).toBe(false);
    expect(ofOneWorkspace({ view: 'needs' })).toBe(false);
    expect(ofOneWorkspace({ view: 'browsers' })).toBe(false);
    expect(ofOneWorkspace({ view: 'settings' })).toBe(true);
    expect(ofOneWorkspace({ view: 'projects', id: '' })).toBe(true);
  });

  it('have one tab for every view, each in one place, the first its default', () => {
    const ids = Object.values(places).flatMap((p) => p.tabs.map((t) => t.id));
    expect(new Set(ids).size).toBe(ids.length);
    for (const [name, p] of Object.entries(places)) {
      for (const t of p.tabs) {
        expect(tabOf(t.route)).toBe(t.id);
        expect(placeOf(t.route)).toBe(name);
        expect(parseRoute(routeHash(t.route))).toEqual(t.route);
      }
    }
    expect(places.live.tabs[0].route).toEqual({ view: 'live' });
    expect(places.setup.tabs[0].route).toEqual({ view: 'connect' });
  });
});

describe('the workspace shown', () => {
  it('is the chosen one while it exists, else the first', () => {
    expect(pickWorkspace(state, 'ws_b')).toBe('ws_b');
    expect(pickWorkspace(state, 'ws_gone')).toBe('ws_a');
    expect(pickWorkspace(state, '')).toBe('ws_a');
    expect(pickWorkspace({ ...state, workspaces: [] }, 'ws_a')).toBe('');
  });

  it('has its own sessions that are not closed', () => {
    expect(sessionsOf(state, 'ws_a').map((s) => s.id)).toEqual(['s_1']);
    expect(sessionsOf(state, 'ws_b').map((s) => s.id)).toEqual(['s_2']);
  });

  it('on All is the sessions of every workspace that are not closed; All is no workspace id', () => {
    expect(openSessions(state).map((s) => s.id)).toEqual(['s_1', 's_2']);
    expect(pickWorkspace(state, ALL)).toBe('ws_a');
  });
});

describe('small words', () => {
  it('says how long ago', () => {
    const now = 1_000_000_000;
    expect(ago(0, now)).toBe('never');
    expect(ago(now - 2000, now)).toBe('now');
    expect(ago(now - 42_000, now)).toBe('42 s ago');
    expect(ago(now - 5 * 60_000, now)).toBe('5 min ago');
    expect(ago(now - 3 * 3_600_000, now)).toBe('3 h ago');
    expect(ago(now - 49 * 3_600_000, now)).toBe('2 d ago');
    expect(ago(now + 5000, now)).toBe('now');
  });

  it('shortens an address', () => {
    expect(shortUrl('https://git.example/dw/app/')).toBe('git.example/dw/app');
    expect(shortUrl('http://localhost:5173/')).toBe('localhost:5173');
  });
});
