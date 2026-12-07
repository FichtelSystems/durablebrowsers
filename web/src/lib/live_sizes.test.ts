import { describe, expect, it } from 'vitest';
import { parseTabs } from './client';
import { FOCUS_WIDTH, PANE_WIDTH, paneWidth, TILE_WIDTH } from './live';

describe('the sizes asked for', () => {
  it('are small for a tile, bigger for a pane, full for the focused pane', () => {
    expect(TILE_WIDTH).toBeLessThan(PANE_WIDTH);
    expect(paneWidth(false)).toBe(PANE_WIDTH);
    expect(paneWidth(true)).toBe(FOCUS_WIDTH);
    expect(FOCUS_WIDTH).toBeGreaterThan(PANE_WIDTH);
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
