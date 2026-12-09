import { describe, expect, it } from 'vitest';
import type { Event } from './types';
import { pictureWords, picturesOf, Shutter } from './shutter';

const ev = (id: string, tool: string, args = '', more: Partial<Event> = {}): Event => ({
  id,
  at: 0,
  workspaceId: 'w',
  sessionId: 's',
  kind: 'call',
  actor: '',
  client: '',
  keyId: '',
  project: null,
  agent: '',
  tool,
  args,
  text: '',
  size: 0,
  millis: 0,
  failed: false,
  rule: '',
  ...more,
});

describe('the pictures of a call', () => {
  it('counts a screenshot as one and a sheet as one per device', () => {
    expect(picturesOf(ev('e1', 'browser_screenshot'))).toBe(1);
    expect(picturesOf(ev('e1', 'browser_screenshot', 'devices=3 full=true'))).toBe(3);
    expect(picturesOf(ev('e1', 'browser_screenshot', 'step=2/4 devices=2'))).toBe(2);
  });

  it('counts nothing for another tool, a failed call or no event', () => {
    expect(picturesOf(ev('e1', 'browser_click'))).toBe(0);
    expect(picturesOf(ev('e1', 'browser_screenshot', '', { failed: true }))).toBe(0);
    expect(picturesOf(ev('e1', '', '', { kind: 'lifecycle' }))).toBe(0);
    expect(picturesOf(null)).toBe(0);
  });
});

describe('the shutter', () => {
  it('does not flash for the event there when it starts', () => {
    const s = new Shutter(ev('e5', 'browser_screenshot'));
    expect(s.seen(ev('e5', 'browser_screenshot'), false)).toBe(0);
    expect(s.seen(ev('e4', 'browser_screenshot'), false)).toBe(0);
    expect(s.count).toBe(0);
  });

  it('adds the pictures of a flash and starts again after it', () => {
    const s = new Shutter(null);
    expect(s.seen(ev('e1', 'browser_screenshot'), false)).toBe(1);
    expect(s.seen(ev('e2', 'browser_screenshot', 'devices=2'), true)).toBe(2);
    expect(s.count).toBe(3);
    expect(s.seen(ev('e3', 'browser_click'), true)).toBe(0);
    expect(s.count).toBe(3);
    s.done();
    expect(s.seen(ev('e4', 'browser_screenshot'), false)).toBe(1);
    expect(s.count).toBe(1);
    expect(s.seen(ev('e10', 'browser_screenshot'), false)).toBe(1);
    expect(s.count).toBe(1);
  });

  it('says its count', () => {
    expect(pictureWords(1)).toBe('1 picture');
    expect(pictureWords(4)).toBe('4 pictures');
  });
});
