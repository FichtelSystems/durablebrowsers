import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Browser } from '../daemon/types.ts';
import type { Shape } from './arrange.ts';
import { Plan, Sizes } from './plan.ts';

const NOW = 1_800_000_000_000;
const browser = (id: string, use: number, more: Partial<Browser> = {}) => ({ id, project: 'p', opened: NOW - 1000, used: NOW, use, width: 1280, height: 800, ...more }) as Browser;
const MINUTE = 60_000;

beforeEach(() => vi.useFakeTimers({ now: NOW }));
afterEach(() => vi.useRealTimers());

test('the most used is largest, and one call does not make one large', () => {
  const sizes = new Sizes().of([browser('a', 40), browser('b', 10), browser('c', 0)]);
  expect([...sizes.values()]).toEqual([3, 2, 0]);
  expect([...new Sizes().of([browser('a', 1), browser('b', 0)]).values()]).toEqual([1, 0]);
});

test('what was used long ago counts less, and nothing changes while nobody works', () => {
  const now = [browser('new', 10), browser('old', 40, { used: NOW - 60 * MINUTE })];
  expect([...new Sizes().of(now).values()]).toEqual([3, 1]);
  vi.setSystemTime(NOW + 300 * MINUTE);
  expect([...new Sizes().of(now).values()]).toEqual([3, 1]);
});

test('a size stays until another clearly fits', () => {
  const sizes = new Sizes();
  sizes.of([browser('a', 40), browser('b', 9)]);
  const was = sizes.of([browser('a', 40), browser('b', 9)]).get('b');
  expect(sizes.of([browser('a', 40), browser('b', 11)]).get('b')).toBe(was);
  expect(sizes.of([browser('a', 40), browser('b', 39)]).get('b')).toBe(3);
});

function planned() {
  const shown: Shape[][] = [];
  const plan = new Plan((shapes) => shown.push(shapes));
  return { plan, ids: () => shown.map((shapes) => shapes.map((shape) => shape.id).join('')) };
}

test('what opens or closes shows at once, and use only after a while', () => {
  const { plan, ids } = planned();
  plan.offer([browser('a', 9), browser('b', 0)]);
  plan.offer([browser('a', 9), browser('b', 0), browser('c', 0)]);
  expect(ids()).toEqual(['ab', 'abc']);
  plan.offer([browser('a', 9), browser('b', 0), browser('c', 90)]);
  vi.advanceTimersByTime(9_900);
  expect(ids()).toHaveLength(2);
  vi.advanceTimersByTime(200);
  expect(ids()).toEqual(['ab', 'abc', 'cab']);
  plan.offer([browser('a', 9), browser('c', 90)]);
  expect(ids().at(-1)).toBe('ca');
  // Nothing new, nothing shown.
  plan.offer([browser('a', 9), browser('c', 90)]);
  expect(ids()).toHaveLength(4);
});

test('nothing moves behind one that is looked at', () => {
  const { plan, ids } = planned();
  plan.offer([browser('a', 9), browser('b', 0)]);
  plan.hold(true);
  plan.offer([browser('a', 9), browser('b', 90)]);
  vi.advanceTimersByTime(60_000);
  expect(ids()).toEqual(['ab']);
  plan.hold(false);
  vi.advanceTimersByTime(2_100);
  expect(ids()).toEqual(['ab', 'ba']);
});

test('nothing moves under a hand', () => {
  const { plan, ids } = planned();
  plan.offer([browser('a', 9), browser('b', 0)]);
  vi.advanceTimersByTime(20_000);
  plan.touched();
  plan.offer([browser('a', 9), browser('b', 90)]);
  vi.advanceTimersByTime(1_500);
  plan.touched();
  vi.advanceTimersByTime(1_900);
  expect(ids()).toEqual(['ab']);
  vi.advanceTimersByTime(200);
  expect(ids()).toEqual(['ab', 'ba']);
});
