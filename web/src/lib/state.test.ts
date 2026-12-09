import { describe, expect, it } from 'vitest';
import { applyMessage, applyToList, covered, emptyList, addPage, listKeep, SessionLists, type Change, type Synced } from './state';
import type { Session, SessionPage, State } from './types';

const session = (id: string, lastUsedAt: number, x: Partial<Session> = {}): Session => ({
  id, workspaceId: 'ws_a', state: 'live', name: '', profile: '', forkOf: '', kind: 'tab', reason: '', client: '', keyId: '', project: null, agent: '', url: '', title: '', createdAt: 1, lastUsedAt, lastAction: '',
  ...x,
});

const counts = (n: number) => ({ sessions: n, starting: 0, live: n, hibernated: 0, failed: 0, workspaces: { ws_a: { sessions: n, failed: 0 } } });

function whole(sessions: Session[], page = 3, seq = 1) {
  const state: State = {
    version: 't', workspaces: [{ id: 'ws_a', name: 'a', createdAt: 1, managedBy: null }], sessions, firstPage: page, counts: counts(sessions.length), keys: [], limits: { maxLive: 4, live: 0 },
  };
  return { v: 1, type: 'state', seq, state };
}

const changes = (seq: number, ...cs: Change[]) => ({ v: 1, type: 'changes', seq, changes: cs });

function synced(msg: unknown, cur: Synced | null = null): Synced {
  const got = applyMessage(cur, msg);
  if (got === 'resync') throw new Error('resync');
  return got.synced;
}

const ids = (s: Synced) => s.state.sessions.map((x) => x.id);

describe('the state store', () => {
  const first = () => synced(whole([session('s_c', 30), session('s_b', 20), session('s_a', 10)]));

  it('takes a whole state as it is, and says so with no changes', () => {
    const got = applyMessage(null, whole([session('s_a', 10)]));
    expect(got).not.toBe('resync');
    if (got !== 'resync') {
      expect(got.changes).toBeNull();
      expect(got.synced.seq).toBe(1);
    }
  });

  it('applies an added session in its place and keeps the first page at its length', () => {
    const got = synced(changes(2, { kind: 'session', session: session('s_d', 40) }), first());
    expect(ids(got)).toEqual(['s_d', 's_c', 's_b']);
  });

  it('applies a changed session, moved by its last use', () => {
    const got = synced(changes(2, { kind: 'session', session: session('s_a', 50, { title: 'new' }) }), first());
    expect(ids(got)).toEqual(['s_a', 's_c', 's_b']);
    expect(got.state.sessions[0].title).toBe('new');
  });

  it('applies a gone session, and the one the daemon sends into its place', () => {
    const cur = synced(whole([session('s_c', 30), session('s_b', 20)], 2));
    const got = synced(
      changes(2, { kind: 'sessionGone', id: 's_c', workspaceId: 'ws_a' }, { kind: 'session', session: session('s_x', 5) }, { kind: 'counts', counts: counts(2) }),
      cur,
    );
    expect(ids(got)).toEqual(['s_b', 's_x']);
    expect(got.state.counts.sessions).toBe(2);
  });

  it('cuts a tie at the last place by id, as the daemon does', () => {
    const cur = synced(whole([session('s_c', 30), session('s_m', 20)], 2));
    const got = synced(changes(2, { kind: 'session', session: session('s_a', 20) }), cur);
    expect(ids(got)).toEqual(['s_c', 's_a']);
    const back = synced(changes(3, { kind: 'session', session: session('s_z', 20) }), got);
    expect(ids(back)).toEqual(['s_c', 's_a']);
  });

  it('applies a last event to the session it names', () => {
    const event = { id: '9', at: 1, workspaceId: 'ws_a', sessionId: 's_b', kind: 'call', actor: 'owner', client: '', keyId: '', project: null, agent: '', tool: 'browser_click', args: 'ref=e1', text: '', size: 1, millis: 1, failed: false, rule: '' } as const;
    const got = synced(changes(2, { kind: 'lastEvent', session: 's_b', event }), first());
    expect(got.state.sessions.find((s) => s.id === 's_b')?.lastEvent?.tool).toBe('browser_click');
  });

  it('never changes the state it was given', () => {
    const cur = first();
    synced(changes(2, { kind: 'sessionGone', id: 's_c', workspaceId: 'ws_a' }), cur);
    expect(ids(cur)).toEqual(['s_c', 's_b', 's_a']);
  });

  it('asks again for a message it does not know, rather than guess', () => {
    const cur = first();
    for (const msg of [
      'not json',
      null,
      { ...changes(2), v: 2 },
      { v: 1, type: 'patch', seq: 2 },
      changes(2, { kind: 'tabs' } as unknown as Change),
      changes(3, { kind: 'counts', counts: counts(1) }),
      changes(2, { kind: 'session', session: session('s_z', 60, { workspaceId: 'ws_unknown' }) }),
      { v: 1, type: 'state', seq: 9, state: { sessions: 'all' } },
    ]) {
      expect(applyMessage(cur, msg)).toBe('resync');
    }
  });

  it('applies changes only on top of a whole state', () => {
    expect(applyMessage(null, changes(1, { kind: 'counts', counts: counts(1) }))).toBe('resync');
  });
});

describe('a list read by pages', () => {
  const keep = (s: Session) => s.state !== 'closed';
  const page: SessionPage = { sessions: [session('s_9', 90), session('s_8', 80)], next: '80.s_8' };

  it('applies add, change and gone to the rows it holds', () => {
    let l = addPage(emptyList(), page, keep);
    l = applyToList(l, [{ kind: 'session', session: session('s_new', 100) }], keep);
    l = applyToList(l, [{ kind: 'session', session: session('s_old', 1) }], keep);
    l = applyToList(l, [{ kind: 'session', session: session('s_8', 95, { title: 'changed' }) }], keep);
    l = applyToList(l, [{ kind: 'sessionGone', id: 's_9', workspaceId: 'ws_a' }], keep);
    expect(l.rows.map((s) => [s.id, s.title])).toEqual([
      ['s_new', ''],
      ['s_8', 'changed'],
    ]);
    l = addPage(l, { sessions: [session('s_9', 90), session('s_7', 70)], next: '' }, keep);
    expect(l.rows.map((s) => s.id)).toEqual(['s_new', 's_8', 's_7']);
  });

  it('takes out a session that no longer belongs', () => {
    const l = applyToList(addPage(emptyList(), page, keep), [{ kind: 'session', session: session('s_9', 90, { state: 'closed' }) }], keep);
    expect(l.rows.map((s) => s.id)).toEqual(['s_8']);
  });

  it('is read only when the first page does not hold the workspace', () => {
    const msg = whole([session('s_b', 20), session('s_a', 10)]);
    expect(covered(msg.state, 'ws:ws_a')).toBe(true);
    msg.state.counts.workspaces.ws_a.sessions = 80;
    expect(covered(msg.state, 'ws:ws_a')).toBe(false);
  });

  it('for All counts every workspace and keeps every session that is not closed', () => {
    const msg = whole([session('s_b', 20, { workspaceId: 'ws_b' }), session('s_a', 10)]);
    expect(covered(msg.state, 'all')).toBe(true);
    msg.state.counts.sessions = 3;
    expect(covered(msg.state, 'all')).toBe(false);
    const l = addPage(emptyList(), { sessions: [session('s_b', 20, { workspaceId: 'ws_b' }), session('s_c', 5, { state: 'closed' })], next: '' }, listKeep('all'));
    expect(l.rows.map((s) => s.id)).toEqual(['s_b']);
  });

  it('is read to its end, keeps the changes that come meanwhile, and is forgotten on a whole state', async () => {
    const pages: Record<string, SessionPage> = {
      '': { sessions: [session('s_9', 90)], next: 'p2' },
      p2: { sessions: [session('s_8', 80)], next: '' },
    };
    let release = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const seen: (string[] | null)[] = [];
    const lists = new SessionLists(
      async (_name, cursor) => {
        await gate;
        return pages[cursor];
      },
      (_name, l) => seen.push(l ? l.rows.map((s) => s.id) : null),
    );
    lists.want('ws:ws_a');
    lists.apply([{ kind: 'session', session: session('s_8', 99, { title: 'meanwhile' }) }]);
    release();
    await new Promise((r) => setTimeout(r, 0));
    expect(seen).toEqual([['s_8', 's_9']]);
    expect(lists.get('ws:ws_a')?.rows[0].title).toBe('meanwhile');
    lists.reset();
    expect(seen.at(-1)).toBeNull();
    expect(lists.get('ws:ws_a')).toBeUndefined();
  });
});
