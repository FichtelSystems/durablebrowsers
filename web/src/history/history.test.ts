import { flushSync, mount, unmount } from 'svelte';
import { expect, test, vi } from 'vitest';
import type { HistoryClient, HistoryFilter } from '../daemon/client.ts';
import { HistoryClient as Client } from '../daemon/client.ts';
import { Door } from '../daemon/door.ts';
import type { Past, PastPage, Step, StepPage } from '../daemon/types.ts';
import { day, took } from '../kit/time.ts';
import { bestSide, nextFailed, stepAfterKey } from './keys.ts';
import { byDay, PastList } from './past.svelte.ts';
import { SessionSteps } from './steps.svelte.ts';
import Harness from './Harness.test.svelte';

const past = (id: string, opened = 0, steps = 0) => ({ id, opened, steps }) as Past;
const step = (n: number, more: Partial<Step> = {}): Step => ({ n, at: n, took: 1, tool: 'browser_click', text: `Step ${n}`, url: 'https://a.example/', error: null, box: null, width: 100, height: 100, before: null, after: null, ...more });

/** A daemon with so many sessions or steps. */
function client(count: number, size = 40) {
  const sessions = vi.fn(async ({ before }: HistoryFilter): Promise<PastPage> => {
    const from = Number(before ?? 0);
    return { sessions: Array.from({ length: Math.min(size, count - from) }, (_, at) => past(`s_${from + at}`)), next: from + size < count ? String(from + size) : null };
  });
  const steps = vi.fn(async (_id: string, from = 1): Promise<StepPage> => {
    const first = Math.max(1, from);
    const last = Math.min(count, first + 99);
    return { session: past('s_a', 0, count), steps: Array.from({ length: Math.max(0, last - first + 1) }, (_, at) => step(first + at)), next: last < count ? last + 1 : null };
  });
  return { sessions, steps } as unknown as HistoryClient & { sessions: typeof sessions; steps: typeof steps };
}

test('the list goes on page after page and ends', async () => {
  const source = client(90);
  const list = new PastList(source);
  await list.open({ find: 'shop' });
  expect(list.more).toBe(true);
  await Promise.all([list.further(), list.further()]);
  await list.further();
  await list.further();
  expect(source.sessions).toHaveBeenCalledTimes(3);
  expect(source.sessions).toHaveBeenLastCalledWith({ find: 'shop', before: '80' });
  expect(new Set(list.sessions.map((one) => one.id)).size).toBe(90);
  expect(list.more).toBe(false);
});

test('of two searches the later one counts, whichever answers last', async () => {
  const answers: ((page: PastPage) => void)[] = [];
  const list = new PastList({ sessions: () => new Promise((done) => answers.push(done)) } as unknown as HistoryClient);
  const [first, second] = [list.open({ find: 'a' }), list.open({ find: 'ab' })];
  answers[1]!({ sessions: [past('s_ab')], next: null });
  answers[0]!({ sessions: [past('s_a')], next: null });
  await Promise.all([first, second]);
  expect(list.sessions.map((one) => one.id)).toEqual(['s_ab']);
});

test('a page that cannot be read keeps what was found', async () => {
  const source = client(90);
  const list = new PastList(source);
  await list.open({});
  source.sessions.mockRejectedValueOnce(new Error('away'));
  await list.further();
  expect(list.state).toBe('failed');
  expect(list.sessions).toHaveLength(40);
});

test('all steps are read, or only the last ones', async () => {
  const all = new SessionSteps(client(250), 's_a');
  await all.load(false);
  expect(all.steps.map((one) => one.n)).toEqual(Array.from({ length: 250 }, (_, at) => at + 1));
  const tail = new SessionSteps(client(250), 's_a');
  await tail.load(true);
  expect(tail.steps[0]!.n).toBe(151);
  expect(tail.steps.at(-1)!.n).toBe(250);
});

test('an open session grows at the end, and what was missed is read', async () => {
  const source = client(3);
  const record = new SessionSteps(source, 's_a');
  await record.load(false);
  record.grew(step(4));
  record.grew(step(4));
  expect(record.steps.map((one) => one.n)).toEqual([1, 2, 3, 4]);
  source.steps.mockResolvedValueOnce({ session: past('s_a'), steps: [step(5), step(6), step(7)], next: null });
  record.grew(step(7));
  await vi.waitFor(() => expect(record.steps).toHaveLength(7));
  expect(source.steps).toHaveBeenLastCalledWith('s_a', 5);
});

test('days have names people use', () => {
  const now = new Date(2026, 11, 23, 9).getTime();
  const at = (date: number, hour: number) => new Date(2026, 11, date, hour).getTime();
  expect(byDay([past('a', at(23, 8)), past('b', at(23, 1)), past('c', at(22, 23)), past('d', at(7, 12))], now).map((one) => [one.name, one.sessions.length])).toEqual([['Today', 2], ['Yesterday', 1], ['Monday 7 December', 1]]);
  expect(day(new Date(2025, 0, 2).getTime(), now)).toBe('Thursday 2 January 2025');
  expect([400, 9940, 12_300, 61_000, 7_500_000].map(took)).toEqual(['0.4 s', '9.9 s', '12 s', '1 min', '2 h 05 min']);
});

test('the keys of the steps', () => {
  expect(stepAfterKey('ArrowDown', 3, 10)).toBe(4);
  expect(stepAfterKey('ArrowDown', 9, 10)).toBe(9);
  expect(stepAfterKey('ArrowUp', 0, 10)).toBe(0);
  expect(stepAfterKey('PageDown', 3, 10)).toBe(9);
  expect(stepAfterKey('End', 3, 10)).toBe(9);
  expect(stepAfterKey('Home', 3, 10)).toBe(0);
  expect(stepAfterKey('a', 3, 10)).toBeNull();
  expect(stepAfterKey('ArrowDown', 0, 0)).toBeNull();
  const steps = [step(1), step(2, { error: 'no' }), step(3), step(4, { error: 'no' })];
  expect([nextFailed(steps, 0), nextFailed(steps, 1), nextFailed(steps, 3), nextFailed([step(1)], 0)]).toEqual([1, 3, 1, null]);
  expect(bestSide(step(1, { before: 'p1', after: 'p2', box: [0, 0, 1, 1] }))).toBe('before');
  expect(bestSide(step(1, { before: 'p1', after: 'p2' }))).toBe('after');
  expect(bestSide(step(1, { before: 'p1' }))).toBe('before');
});

test('in a session the arrows change the step and the picture, and Escape goes back', async () => {
  vi.stubGlobal('createImageBitmap', () => new Promise(() => {}));
  const steps = [step(1, { before: 'p1', after: 'p2', box: [0, 0, 9, 9] }), step(2, { before: 'p2', after: 'p3', box: [0, 0, 9, 9], error: 'It did not answer.' }), step(3, { after: 'p3' })];
  const history = { steps: async () => ({ session: past('s_a', 0, 3), steps, next: null }), picture: async () => new Blob() };
  location.hash = '#/history/s_a';
  const page = mount(Harness, { target: document.body, props: { daemon: { history, browsers: new Map(), projects: new Map() } as never, id: 's_a' } });
  const press = (key: string) => {
    window.dispatchEvent(new KeyboardEvent('keydown', { key, cancelable: true }));
    flushSync();
  };
  const chosen = () => document.querySelector('[role=option][aria-selected=true]')?.textContent;
  const shown = () => document.querySelector('canvas')?.getAttribute('aria-label');
  await vi.waitFor(() => expect(chosen()).toContain('Step 1'));
  expect(shown()).toBe('The page before this step');
  press('ArrowRight');
  expect(shown()).toBe('The page after this step');
  press('ArrowDown');
  expect(chosen()).toContain('Step 2');
  expect(shown()).toBe('The page before this step');
  expect(document.body.textContent).toContain('It did not answer.');
  press('End');
  expect(chosen()).toContain('Step 3');
  press('Escape');
  expect(location.hash).toBe('#/history');
  await unmount(page);
  vi.unstubAllGlobals();
});

test('a request with a token that ended is made again with the next, once', async () => {
  let token = 0;
  const door = new Door(async () => ({ url: 'http://127.0.0.1:9', token: `dbv_${++token}` }));
  const fetch = vi.fn(async (_url: string, { headers }: { headers: Record<string, string> }) => (headers.Authorization === 'Bearer dbv_1' ? new Response(null, { status: 401 }) : Response.json({ projects: [] })));
  const history = new Client(door, fetch);
  expect(await history.projects()).toEqual([]);
  expect(fetch).toHaveBeenCalledTimes(2);
  await history.sessions({ project: 'p a', find: '', before: null });
  expect(fetch.mock.lastCall![0]).toBe('http://127.0.0.1:9/view/history?project=p+a');
});

test('a picture is fetched once', async () => {
  const fetch = vi.fn(async () => new Response('jpeg'));
  const history = new Client(new Door(async () => ({ url: 'http://a', token: 't' })), fetch);
  await Promise.all([history.picture('p1'), history.picture('p1')]);
  await history.picture('p1');
  expect(fetch).toHaveBeenCalledTimes(1);
});
