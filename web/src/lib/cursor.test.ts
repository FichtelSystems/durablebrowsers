import { describe, expect, it } from 'vitest';
import {
  CURSOR_IDLE,
  MAX_CURSORS,
  OUTLINE_HOLD,
  applyAim,
  boxToPixels,
  cursorLabel,
  cursorShown,
  outlineShown,
  parseAim,
  parseRefs,
  pointToPixels,
  prune,
  type AgentAim,
} from './cursor';

const aim = (client: string, over: Partial<AgentAim> = {}): AgentAim => ({
  tab: 't1',
  ref: 'e5',
  tool: 'browser_click',
  client,
  box: [0.1, 0.2, 0.3, 0.1],
  point: [0.25, 0.25],
  ...over,
});

describe('fractions to pixels', () => {
  it('scales a box and a point to the size the picture is shown at, at any pane size', () => {
    for (const [w, h] of [
      [1280, 800],
      [640, 400],
      [333, 217],
      [3840, 2160],
    ]) {
      const r = boxToPixels([0.1, 0.2, 0.3, 0.1], { width: w, height: h });
      expect(r.left).toBeCloseTo(0.1 * w);
      expect(r.top).toBeCloseTo(0.2 * h);
      expect(r.width).toBeCloseTo(0.3 * w);
      expect(r.height).toBeCloseTo(0.1 * h);
      const p = pointToPixels([0.25, 0.75], { width: w, height: h });
      expect(p.x).toBeCloseTo(0.25 * w);
      expect(p.y).toBeCloseTo(0.75 * h);
    }
  });

  it('keeps what is outside the picture inside it', () => {
    const r = boxToPixels([0.9, 0.9, 0.5, 0.5], { width: 200, height: 100 });
    expect([r.left, r.top, r.width, r.height]).toEqual([180, 90, expect.closeTo(20), expect.closeTo(10)]);
    expect(pointToPixels([-1, 2], { width: 200, height: 100 })).toEqual({
      x: 0,
      y: 100,
    });
    expect(boxToPixels([0.1, 0.1, 0.2, 0.2], { width: 0, height: 0 })).toEqual({
      left: 0,
      top: 0,
      width: 0,
      height: 0,
    });
  });
});

describe('the messages of the live socket', () => {
  it('reads an aim and refuses what is not one', () => {
    const msg = JSON.stringify({ aim: aim('claude-code') });
    expect(parseAim(msg)).toEqual(aim('claude-code'));
    expect(parseAim('{"tabs":[]}')).toBeNull();
    expect(parseAim('not json')).toBeNull();
    expect(parseAim('{"aim":{"box":[0,0,1],"point":[0,0]}}')).toBeNull();
    expect(parseAim('{"aim":{"box":[0,0,1,1],"point":[0,"x"]}}')).toBeNull();
    expect(parseAim('{"aim":[1]}')).toBeNull();
  });

  it('reads the refs, drops a box that is not one, and keeps at most what the daemon sends', () => {
    const boxes = Array.from({ length: 400 }, (_, i) => ({
      ref: `e${i}`,
      box: [0, 0, 0.1, 0.1],
    }));
    const got = parseRefs(
      JSON.stringify({
        refs: { tab: 't2', boxes: [...boxes, { ref: 5, box: [0, 0, 0, 0] }] },
      }),
    );
    expect(got?.tab).toBe('t2');
    expect(got?.boxes).toHaveLength(300);
    expect(parseRefs('{"refs":{"tab":"t1"}}')).toBeNull();
    expect(parseRefs('{"aim":{}}')).toBeNull();
  });
});

describe('cursors', () => {
  it('give each client its own, moved by its next aim', () => {
    let list = applyAim([], aim('claude-code'), 100);
    list = applyAim(list, aim('worker-2', { point: [0.5, 0.5] }), 200);
    list = applyAim(list, aim('claude-code', { point: [0.9, 0.1], ref: 'e9' }), 300);
    expect(list.map((c) => [c.client, c.ref, c.point, c.at])).toEqual([
      ['claude-code', 'e9', [0.9, 0.1], 300],
      ['worker-2', 'e5', [0.5, 0.5], 200],
    ]);
  });

  it('are at most a few, the newest kept', () => {
    let list: ReturnType<typeof applyAim> = [];
    for (let i = 0; i < MAX_CURSORS + 3; i++) list = applyAim(list, aim(`c${i}`), i);
    expect(list).toHaveLength(MAX_CURSORS);
    expect(list.some((c) => c.client === `c${MAX_CURSORS + 2}`)).toBe(true);
    expect(list.some((c) => c.client === 'c0')).toBe(false);
  });

  it('outline an element for a while, and go when idle', () => {
    const [c] = applyAim([], aim('a'), 1000);
    expect(outlineShown(c, 1000 + OUTLINE_HOLD - 1)).toBe(true);
    expect(outlineShown(c, 1000 + OUTLINE_HOLD)).toBe(false);
    expect(cursorShown(c, 1000 + CURSOR_IDLE - 1)).toBe(true);
    expect(prune([c], 1000 + CURSOR_IDLE)).toEqual([]);
    const same = [c];
    expect(prune(same, 1001)).toBe(same);
  });

  it('are labelled with the client, or "agent" without one', () => {
    expect(cursorLabel({ client: 'claude-code' })).toBe('claude-code');
    expect(cursorLabel({ client: '' })).toBe('agent');
  });
});
