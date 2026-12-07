import { describe, expect, it } from 'vitest';
import type { ReplayShot } from './types';
import {
  advance,
  buildTimeline,
  cleanName,
  clock,
  CLIP_FRAME,
  fileProblem,
  HOLD_AFTER,
  HOLD_BEFORE,
  HOLD_STILL,
  MAX_FILE,
  outlineOf,
  outlinesFor,
  playerKey,
  slotAt,
  speedBy,
  spanText,
  startOf,
  stepAt,
  stepBy,
  stepText,
  upcoming,
} from './replay';

const shot = (n: number, extra: Partial<ReplayShot> = {}): ReplayShot => ({
  n,
  tool: 'browser_click',
  args: 'ref=e1',
  elements: [],
  urlBefore: 'https://shop.test/',
  urlAfter: 'https://shop.test/',
  at: n * 1000,
  failed: false,
  tab: '',
  millis: 10,
  width: 640,
  height: 400,
  before: `/p/${n}-b.jpg`,
  after: `/p/${n}-a.jpg`,
  clip: [],
  held: '',
  ...extra,
});

describe('the timeline', () => {
  const steps = [shot(1), shot(2, { clip: ['/p/2-c1.jpg', '/p/2-c2.jpg'] }), shot(3, { before: '', after: '' }), shot(4, { before: '', after: '/p/4-a.jpg' }), shot(5, { before: '/p/5-b.jpg', after: '/p/5-b.jpg' })];
  const tl = buildTimeline(steps);

  it('shows a step before, its clip, then after, and starts each step where the last ended', () => {
    expect(tl.slots.filter((s) => s.step === 1).map((s) => [s.phase, s.picture])).toEqual([
      ['before', '/p/2-b.jpg'],
      ['clip', '/p/2-c1.jpg'],
      ['clip', '/p/2-c2.jpg'],
      ['after', '/p/2-a.jpg'],
    ]);
    expect(tl.starts[0]).toBe(0);
    expect(tl.starts[1]).toBe(HOLD_BEFORE + HOLD_AFTER);
    expect(tl.starts[2]).toBe(tl.starts[1] + HOLD_BEFORE + 2 * CLIP_FRAME + HOLD_AFTER);
    expect(tl.total).toBe(tl.slots.at(-1)!.end);
  });

  it('keeps the last picture for a step that has none, and shows one that has none at all as a short still', () => {
    const still = tl.slots.find((s) => s.step === 2)!;
    expect(still).toMatchObject({ phase: 'still', picture: '/p/2-a.jpg' });
    expect(still.end - still.start).toBe(HOLD_STILL);
    expect(tl.slots.find((s) => s.step === 3 && s.phase === 'before')!.picture).toBe('/p/2-a.jpg');
  });

  it('shows one picture once when the page did not change', () => {
    expect(tl.slots.filter((s) => s.step === 4).map((s) => s.phase)).toEqual(['before']);
  });

  it('has no slots for no steps', () => {
    const none = buildTimeline([]);
    expect(none).toEqual({ slots: [], starts: [], total: 0 });
    expect(slotAt(none, 5)).toBeUndefined();
    expect(stepAt(none, 5)).toBe(0);
    expect(startOf(none, 3)).toBe(0);
  });

  it('finds the slot at a time, clamped into the replay', () => {
    expect(slotAt(tl, 0)!.picture).toBe('/p/1-b.jpg');
    expect(slotAt(tl, HOLD_BEFORE - 1)!.phase).toBe('before');
    expect(slotAt(tl, HOLD_BEFORE)!.phase).toBe('after');
    expect(slotAt(tl, tl.starts[1] + HOLD_BEFORE + CLIP_FRAME + 5)!.picture).toBe('/p/2-c2.jpg');
    expect(slotAt(tl, -50)).toBe(tl.slots[0]);
    expect(slotAt(tl, tl.total + 1e6)).toBe(tl.slots.at(-1));
    expect(slotAt(tl, tl.total)).toBe(tl.slots.at(-1));
  });

  it('scrubs by step: the step at a time, where it starts, and a step on either side held at the ends', () => {
    expect(stepAt(tl, tl.starts[3] + 1)).toBe(3);
    expect(startOf(tl, 3)).toBe(tl.starts[3]);
    expect(startOf(tl, -2)).toBe(0);
    expect(startOf(tl, 99)).toBe(tl.starts[4]);
    expect(stepBy(tl, tl.starts[1] + 300, 1)).toBe(tl.starts[2]);
    expect(stepBy(tl, tl.starts[1] + 300, -1)).toBe(0);
    expect(stepBy(tl, 0, -1)).toBe(0);
    expect(stepBy(tl, tl.total, 1)).toBe(tl.starts[4]);
  });

  it('reads ahead the pictures that come next, each once', () => {
    expect(upcoming(tl, 0, 3)).toEqual(['/p/1-a.jpg', '/p/2-b.jpg', '/p/2-c1.jpg']);
    expect(upcoming(tl, tl.total, 3)).toEqual([]);
    expect(upcoming(buildTimeline([]), 0, 3)).toEqual([]);
  });
});

describe('the player', () => {
  it('advances by real time times the speed and stops at the end', () => {
    expect(advance(1000, 100, 1, 5000)).toEqual({ t: 1100, ended: false });
    expect(advance(1000, 100, 4, 5000)).toEqual({ t: 1400, ended: false });
    expect(advance(1000, 100, 0.25, 5000)).toEqual({ t: 1025, ended: false });
    expect(advance(4900, 100, 2, 5000)).toEqual({ t: 5000, ended: true });
    expect(advance(1000, -50, 1, 5000)).toEqual({ t: 1000, ended: false });
  });

  it('changes the speed along the list and holds it at the ends', () => {
    expect(speedBy(1, 1)).toBe(2);
    expect(speedBy(1, -1)).toBe(0.5);
    expect(speedBy(8, 1)).toBe(8);
    expect(speedBy(0.25, -1)).toBe(0.25);
    expect(speedBy(3, 0)).toBe(4);
    expect(speedBy(100, 0)).toBe(8);
  });

  it('takes the keys it is for, and leaves the others to the field or the button that has them', () => {
    const key = (k: string, extra = {}) => ({ key: k, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...extra });
    const free = { typing: false, target: 'other' as const };
    expect(playerKey(key(' '), free)).toEqual({ type: 'toggle' });
    expect(playerKey(key('ArrowRight'), free)).toEqual({ type: 'step', by: 1 });
    expect(playerKey(key('ArrowLeft'), free)).toEqual({ type: 'step', by: -1 });
    expect(playerKey(key('ArrowUp'), free)).toEqual({ type: 'speed', by: 1 });
    expect(playerKey(key('ArrowDown'), free)).toEqual({ type: 'speed', by: -1 });
    expect(playerKey(key('Home'), free)).toEqual({ type: 'edge', end: 'first' });
    expect(playerKey(key('End'), free)).toEqual({ type: 'edge', end: 'last' });
    expect(playerKey(key('x'), free)).toBeNull();
    expect(playerKey(key(' '), { typing: true, target: 'other' })).toBeNull();
    expect(playerKey(key(' '), { typing: false, target: 'button' })).toBeNull();
    expect(playerKey(key('ArrowRight'), { typing: false, target: 'button' })).toEqual({ type: 'step', by: 1 });
    expect(playerKey(key('ArrowRight'), { typing: false, target: 'range' })).toBeNull();
    expect(playerKey(key(' '), { typing: false, target: 'range' })).toEqual({ type: 'toggle' });
    expect(playerKey(key(' ', { ctrlKey: true }), free)).toBeNull();
    expect(playerKey(key('ArrowRight', { altKey: true }), free)).toBeNull();
  });
});

describe('the outline', () => {
  it('is the box as shares of the picture', () => {
    expect(outlineOf({ x: 64, y: 40, width: 128, height: 20 }, 640, 400)).toEqual({ left: 10, top: 10, width: 20, height: 5 });
  });

  it('is cut at the picture and is none for a box that is not one', () => {
    expect(outlineOf({ x: 600, y: 380, width: 100, height: 100 }, 640, 400)).toEqual({ left: 93.75, top: 95, width: 6.25, height: 5 });
    expect(outlineOf({ x: 700, y: 10, width: 10, height: 10 }, 640, 400)).toBeNull();
    expect(outlineOf({ x: 1, y: 1, width: 0, height: 5 }, 640, 400)).toBeNull();
    expect(outlineOf(undefined, 640, 400)).toBeNull();
    expect(outlineOf({ x: 1, y: 1, width: 5, height: 5 }, 0, 400)).toBeNull();
    expect(outlineOf({ x: -50, y: 1, width: 40, height: 5 }, 640, 400)).toBeNull();
  });

  it('is drawn on the before picture and the clip, never on the after picture', () => {
    const s = shot(1, { elements: [{ ref: 'e1', box: { x: 0, y: 0, width: 64, height: 40 } }, { ref: 'e2' }, { ref: 'e3', box: { x: 320, y: 200, width: 64, height: 40 } }] });
    const tl = buildTimeline([{ ...s, clip: ['/c.jpg'] }]);
    const at = (phase: string) => tl.slots.find((x) => x.phase === phase);
    expect(outlinesFor(s, at('before'))).toHaveLength(2);
    expect(outlinesFor(s, at('clip'))).toHaveLength(2);
    expect(outlinesFor(s, at('after'))).toEqual([]);
    expect(outlinesFor(undefined, at('before'))).toEqual([]);
    expect(outlinesFor(s, undefined)).toEqual([]);
  });
});

describe('words', () => {
  it('say what a step did', () => {
    const loc = { v: 1, role: 'button', name: 'Sign in', nth: 1, of: 1 };
    expect(stepText(shot(1, { elements: [{ ref: 'e1', locator: loc }] }))).toBe('click button "Sign in"');
    expect(stepText(shot(1, { tool: 'browser_navigate', args: 'url=https://shop.test', urlAfter: 'https://shop.test/login' }))).toBe('navigate https://shop.test/login');
    expect(stepText(shot(1, { tool: 'browser_press', args: 'key=Enter' }))).toBe('press Enter');
    expect(stepText(shot(1, { tool: 'browser_press', args: 'key=••••' }))).toBe('press ••••');
    expect(stepText(shot(1, { tool: 'browser_fill_secret', elements: [{ ref: 'e4', line: 'textbox "Password" [ref=e4]' }] }))).toBe('fill secret textbox "Password" [ref=e4]');
    expect(stepText(shot(1, { tool: 'browser_scroll' }))).toBe('scroll');
  });

  it('read a time and a span as a clock and a few words', () => {
    expect(clock(0)).toBe('0:00');
    expect(clock(7999)).toBe('0:07');
    expect(clock(12 * 60_000 + 3000)).toBe('12:03');
    expect(clock(3_723_000)).toBe('1:02:03');
    expect(clock(-5)).toBe('0:00');
    expect(spanText({ startedAt: 0, lastAt: 40_000 })).toBe('40 s');
    expect(spanText({ startedAt: 0, lastAt: 150_000 })).toBe('3 min');
    expect(spanText({ startedAt: 0, lastAt: 5_400_000 })).toBe('1.5 h');
  });

  it('make a name the daemon takes', () => {
    expect(cleanName('  buy   a\tthing \n')).toBe('buy a thing');
    expect(cleanName('x'.repeat(100))).toHaveLength(80);
    expect(cleanName('a\u0000b')).toBe('a b');
    expect(cleanName('   ')).toBe('');
  });

  it('turn a file away that no daemon takes', () => {
    expect(fileProblem({ name: 'a.dbreplay', size: 10 })).toBe('');
    expect(fileProblem({ name: 'a.dbreplay', size: 0 })).toMatch(/empty/);
    expect(fileProblem({ name: 'a.dbreplay', size: MAX_FILE + 1 })).toMatch(/512 MB/);
  });
});
