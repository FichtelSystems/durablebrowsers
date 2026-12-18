import { describe, expect, it } from 'vitest';
import { Feed, NEAR_END, PAGE, ROW_HEIGHT, eventRow, maxRows, newer, newestEvent, nearEnd, projectsOf, windowOf } from './activity';
import type { Client } from './client';
import { mockClient } from './mock';
import { parseRoute, routeHash } from './view';
import type { EventScope, State } from './types';

const session: EventScope = { kind: 'session', id: 's_k3f9a2' };
const viewport = 360;

function counted() {
  const client = mockClient();
  const asked: Array<{ scope: EventScope; cursor?: string }> = [];
  const events = client.events.bind(client);
  client.events = (scope, page) => {
    asked.push({ scope, cursor: page?.cursor });
    return events(scope, page);
  };
  return { client, asked };
}

describe('windowOf', () => {
  it('draws the rows in view and a few beyond', () => {
    expect(windowOf(0, viewport, 5000)).toEqual({ start: 0, end: Math.ceil(viewport / ROW_HEIGHT) + 8 });
    const w = windowOf(2500 * ROW_HEIGHT, viewport, 5000);
    expect(w.start).toBe(2500 - 8);
    expect(w.end - w.start).toBeLessThanOrEqual(maxRows(viewport));
  });

  it('stays inside the list', () => {
    expect(windowOf(0, viewport, 3)).toEqual({ start: 0, end: 3 });
    expect(windowOf(99_999 * ROW_HEIGHT, viewport, 10)).toEqual({ start: 10, end: 10 });
  });
});

describe('a log of 5000 events', () => {
  it('pages through as the window reaches the end and draws a bounded number of rows', async () => {
    const { client, asked } = counted();
    const feed = new Feed(client, session);
    await feed.start();
    expect(feed.events).toHaveLength(PAGE);

    let drawn = 0;
    for (let guard = 0; guard < 1000; guard++) {
      const w = windowOf(feed.events.length * ROW_HEIGHT, viewport, feed.events.length);
      drawn = Math.max(drawn, w.end - w.start);
      expect(w.end - w.start).toBeLessThanOrEqual(maxRows(viewport));
      if (!nearEnd(w.end, feed.events.length) || !feed.next) break;
      await feed.more();
    }
    expect(feed.next).toBe('');
    expect(feed.events.length).toBeGreaterThanOrEqual(5000);
    // Newest first, never a repeat.
    const ids = feed.events.map((e) => Number(e.id));
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids).toEqual([...ids].sort((a, b) => b - a));
    expect(drawn).toBeLessThanOrEqual(maxRows(viewport));
    expect(drawn).toBeLessThan(50);
    expect(asked[0].cursor).toBeUndefined();
    expect(asked.length).toBe(Math.ceil(feed.events.length / PAGE));
  });

  it('does not read pages the owner has not scrolled to', async () => {
    const { client, asked } = counted();
    const feed = new Feed(client, session);
    await feed.start();
    const w = windowOf(0, viewport, feed.events.length);
    expect(nearEnd(w.end, feed.events.length)).toBe(false);
    expect(asked).toHaveLength(1);
    expect(NEAR_END).toBeLessThan(PAGE);
  });
});

describe('following', () => {
  it('prepends a new event without a reload', async () => {
    const { client, asked } = counted();
    const feed = new Feed(client, session);
    await feed.start();
    await feed.more();
    const before = feed.events.map((e) => e.id);
    const state = await client.state();
    const old = newestEvent(state, session);
    expect(old).toBe(before[0]);

    await client.callTool(session.id, 'browser_click', { ref: 'e7' });
    const next = newestEvent(await client.state(), session);
    expect(newer(next, old)).toBe(true);

    asked.length = 0;
    await feed.head();
    expect(feed.events[0].id).toBe(next);
    expect(feed.events[0].tool).toBe('browser_click');
    expect(feed.events.slice(1).map((e) => e.id)).toEqual(before);
    expect(asked).toEqual([{ scope: session, cursor: undefined }]);
  });

  it('prepends several new events in order and a head with nothing new changes nothing', async () => {
    const { client } = counted();
    const feed = new Feed(client, { kind: 'workspace', id: 'ws_dev' });
    await feed.start();
    const held = feed.events;
    await feed.head();
    expect(feed.events).toBe(held);
    for (let i = 0; i < 3; i++) await client.callTool(session.id, 'browser_snapshot', {});
    await feed.head();
    expect(feed.events).toHaveLength(held.length + 3);
    expect(feed.events.slice(3)).toEqual(held);
  });

  it('tells the newest event of the log shown from the state', async () => {
    const { client } = counted();
    const state = await client.state();
    const top = newestEvent(state, { kind: 'workspace', id: 'ws_dev' });
    expect(top).toBe('5040');
    expect(newestEvent(state, { kind: 'workspace', id: 'ws_shop' })).toBe('');
    expect(newestEvent(state, { kind: 'session', id: 's_b7m2q4' })).toBe('5040');
    expect(newestEvent(state, { kind: 'project', id: 'pj_a7k2m9' })).toBe('5040');
    expect(newestEvent({ ...state, sessions: [] } as State, session)).toBe('');
  });

  it('keeps every event of a refresh that finds more new than one page holds', async () => {
    const { client } = counted();
    const feed = new Feed(client, session, () => {}, 2);
    await feed.start();
    for (let i = 0; i < 3; i++) await client.callTool(session.id, 'browser_snapshot', {});
    await feed.head();
    expect(feed.events.slice(0, 3).map((e) => e.tool)).toEqual(['browser_snapshot', 'browser_snapshot', 'browser_snapshot']);
    expect(new Set(feed.events.map((e) => e.id)).size).toBe(feed.events.length);
  });
});

describe('the paging of the fixtures', () => {
  it('tells a project from its sessions and ends the log', async () => {
    const { client } = counted();
    const page = await client.events({ kind: 'project', id: 'pj_a7k2m9' }, { limit: 200 });
    expect(page.events).toHaveLength(200);
    expect(page.next).toBe(page.events[199].id);
    const other = await client.events({ kind: 'session', id: 's_b7m2q4' }, { limit: 200 });
    expect(other.events.every((e) => e.sessionId === 's_b7m2q4')).toBe(true);
    expect(other.next).toBe('');
  });
});

describe('a line in words', () => {
  it('shows a failed call with its reason', async () => {
    const { client } = counted();
    await client.callTool(session.id, 'browser_navigate', { url: 'file:///etc/passwd' });
    const page = await client.events(session, { limit: 5 });
    const row = eventRow(page.events[0]);
    expect(page.events[0].failed).toBe(true);
    expect(row.reason).toBe('refused');
    expect(row.what).toBe('browser_navigate');
    expect(row.origin).toBe('');
  });

  it('shows a failure in the fixtures and a call that went well with its page and size', async () => {
    const { client } = counted();
    const all = (await client.events(session, { limit: 200 })).events;
    const bad = all.find((e) => e.failed)!;
    expect(eventRow(bad).reason).toBe(bad.text);
    const good = all.find((e) => e.kind === 'call' && !e.failed)!;
    const r = eventRow(good);
    expect(r.reason).toBe('');
    expect(r.origin).toBe('https://git.example');
    expect(r.took).toMatch(/ ms$/);
    expect(r.size).toMatch(/ (B|kB)$/);
    expect(r.who).toBe('softpipe/w-112 · softpipe · app');
  });

  it('shows a lifecycle step by what happened', async () => {
    const { client } = counted();
    const step = (await client.events(session, { limit: 200 })).events.find((e) => e.kind === 'lifecycle')!;
    const r = eventRow(step);
    expect(r.what).toBe('session');
    expect(r.args).toBe(step.text);
    expect(r.took).toBe('');
  });

  it('shows the reason of a failed call that has none as "failed"', () => {
    const base = { id: '1', at: 0, workspaceId: 'w', sessionId: 's', kind: 'call', actor: 'owner', client: '', keyId: '', project: null, agent: '', tool: 't', args: '', text: '', size: 0, millis: 1, failed: true, rule: '' } as const;
    expect(eventRow({ ...base }).reason).toBe('failed');
  });
});

describe('errors and the rest', () => {
  it('says what went wrong and keeps what it holds', async () => {
    const client = mockClient();
    const feed = new Feed(client, session);
    await feed.start();
    client.events = () => Promise.reject(new Error('the daemon answered 500'));
    await feed.more();
    expect(feed.error).toBe('the daemon answered 500');
    expect(feed.events).toHaveLength(PAGE);
  });

  it('lists the projects of a workspace and routes to every log', async () => {
    const state = await mockClient().state();
    expect(projectsOf(state, 'ws_dev').map((p) => p.name)).toEqual(['api', 'app', 'shop-tests']);
    expect(projectsOf(state, 'ws_shop').map((p) => p.name)).toEqual(['app', 'invoices', 'storefront']);
    expect(projectsOf(state, 'ws_p112')).toEqual([]);
    for (const h of ['#/activity', '#/activity/s/s_k3f9a2', '#/activity/p/pj_a7k2m9']) expect(routeHash(parseRoute(h))).toBe(h);
    expect(parseRoute('#/activity/x/a')).toEqual({ view: 'live' });
  });
});
