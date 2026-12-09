import { describe, expect, it } from 'vitest';
import { parseTabs } from './client';
import { FIRST_RATIO, liveWidth, PANE_MAX, TILE_MAX } from './live';

describe('the width asked for', () => {
  it('is the step at or above the width the picture is shown at, in device pixels', () => {
    expect(liveWidth(600, 2000, 16 / 10, 1)).toBe(640);
    expect(liveWidth(600, 2000, 16 / 10, 2)).toBe(1280);
    expect(liveWidth(641, 2000, 16 / 10, 1)).toBe(960);
    expect(liveWidth(100, 100, 16 / 10, 1)).toBe(320);
  });

  it('follows the height when the box is wider than the picture', () => {
    expect(liveWidth(2000, 400, 16 / 10, 1)).toBe(640);
    expect(liveWidth(2000, 400, 0, 1)).toBe(liveWidth(2000, 400, FIRST_RATIO, 1));
  });

  it('stays in the same step for a small change of the box', () => {
    expect(liveWidth(700, 900, 16 / 10, 1)).toBe(liveWidth(760, 900, 16 / 10, 1));
  });

  it('is capped: a tile at its own, a pane at the daemon\'s largest', () => {
    expect(liveWidth(900, 900, 16 / 10, 2, TILE_MAX)).toBe(TILE_MAX);
    expect(liveWidth(4000, 4000, 16 / 10, 2)).toBe(PANE_MAX);
    expect(PANE_MAX).toBeLessThanOrEqual(1920);
  });
});

describe('the tab list of the live socket', () => {
  it('reads a message and skips what is no tab', () => {
    expect(parseTabs('{"tabs":[{"id":"t1","title":"A","url":"https://a.test/","selected":true},{"id":"t2","title":"","url":"","selected":false},{"nope":1}]}')).toEqual([
      { id: 't1', title: 'A', url: 'https://a.test/', selected: true },
      { id: 't2', title: '', url: '', selected: false },
    ]);
    expect(parseTabs('not json')).toBeNull();
    expect(parseTabs('{"other":1}')).toBeNull();
  });
});
