import { describe, expect, it } from 'vitest';
import type { Project, Session, Workspace } from './types';
import { chipOrder, chips, groupKey, groupSessions, markStyle, monogram } from './projects';
import { parseRoute, routeHash } from './view';

const ws: Workspace[] = [
  { id: 'ws_a', name: 'dev', createdAt: 1, managedBy: null },
  { id: 'ws_b', name: 'shop', createdAt: 2, managedBy: null },
];
const project = (id: string, name: string, path = `/src/${name}`): Project => ({ id, name, path, remote: '' });
const session = (id: string, extra: Partial<Session> = {}): Session => ({
  id, workspaceId: 'ws_a', state: 'live', name: '', profile: '', forkOf: '', kind: 'tab', reason: '', client: '', keyId: 'k_1', url: '', title: '', createdAt: 1, lastUsedAt: 1, lastAction: '',
  project: null, agent: '',
  ...extra,
});

describe('groups', () => {
  it('are the project, else the client in its workspace, else the workspace', () => {
    const app = project('pj_app', 'app');
    const g = groupSessions(
      [
        session('s1', { project: app }),
        session('s2', { project: app, state: 'hibernated' }),
        session('s3', { client: 'softpipe/w-112' }),
        session('s4', { keyId: '', client: 'owner' }),
        session('s5'),
        session('s6', { state: 'closed', client: 'gone' }),
      ],
      ws,
      new Map([['s1', 1]]),
    );
    expect([...g.keys()]).toEqual(['pj_app', 'ws_a:softpipe%2Fw-112', 'ws_a:~you', 'ws_a']);
    expect(g.get('pj_app')).toMatchObject({ kind: 'project', name: 'app', running: 1, waiting: 1, workspaceName: 'dev' });
    expect(g.get('ws_a:~you')?.name).toBe('You');
    expect(g.get('ws_a')).toMatchObject({ kind: 'workspace', name: 'dev' });
  });

  it('tell equal names apart by workspace, then by parent folder', () => {
    const g = groupSessions(
      [
        session('s1', { project: project('pj_1', 'app', '/home/dw/src/app') }),
        session('s2', { project: project('pj_2', 'app', '/home/dw/shop/app'), workspaceId: 'ws_b' }),
        session('s3', { project: project('pj_3', 'api', '/home/dw/old/api') }),
        session('s4', { project: project('pj_4', 'api', '/home/dw/new/api') }),
        session('s5', { project: project('pj_5', 'docs') }),
      ],
      ws,
    );
    expect(g.get('pj_1')?.qualifier).toBe('dev');
    expect(g.get('pj_2')?.qualifier).toBe('shop');
    expect(g.get('pj_3')?.qualifier).toBe('old');
    expect(g.get('pj_4')?.qualifier).toBe('new');
    expect(g.get('pj_5')?.qualifier).toBe('');
  });

  it('have keys the address carries', () => {
    for (const s of [session('s1', { client: "a b/c!'()*" }), session('s2', { keyId: '' }), session('s3', { project: project('pj_x', 'x') })]) {
      const key = groupKey(s);
      expect(parseRoute(routeHash({ view: 'live', project: key }))).toEqual({ view: 'live', project: key });
    }
  });
});

describe('chips', () => {
  it('keep the order they were first seen in', () => {
    const seen = new Map<string, number>();
    const a = session('s1', { project: project('pj_a', 'a'), createdAt: 5 });
    const b = session('s2', { project: project('pj_b', 'b'), createdAt: 1 });
    const first = groupSessions([a, b], ws);
    expect(chipOrder(first.values(), seen).map((g) => g.key)).toEqual(['pj_b', 'pj_a']);
    const c = session('s3', { project: project('pj_c', 'c'), createdAt: 0 });
    const later = groupSessions([c, a, { ...b, createdAt: 9 }], ws);
    expect(chipOrder(later.values(), seen).map((g) => g.key)).toEqual(['pj_b', 'pj_a', 'pj_c']);
  });

  it('show what runs, and the chosen one also asleep', () => {
    const g = groupSessions([session('s1', { project: project('pj_a', 'a') }), session('s2', { project: project('pj_b', 'b'), state: 'hibernated' })], ws);
    expect(chips(g, '', new Map()).map((x) => x.key)).toEqual(['pj_a']);
    expect(chips(g, 'pj_b', new Map()).map((x) => x.key)).toEqual(['pj_a', 'pj_b']);
  });
});

describe('a mark', () => {
  it('has two letters of the name', () => {
    expect(monogram('shop-tests')).toBe('ST');
    expect(monogram('app')).toBe('Ap');
    expect(monogram('myProject')).toBe('MP');
    expect(monogram('x')).toBe('X');
    expect(monogram('')).toBe('?');
  });

  it('keeps its shape and fill for a key', () => {
    expect(markStyle('pj_a7k2m9')).toEqual(markStyle('pj_a7k2m9'));
    const styles = new Set(Array.from({ length: 40 }, (_, i) => JSON.stringify(markStyle(`pj_${i}`))));
    expect(styles.size).toBeGreaterThan(6);
  });
});
