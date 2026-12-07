import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Client } from './client';
import { attachLive, GONE, Newest } from './live';

describe('the newest frame wins', () => {
  const setup = () => {
    const dropped: string[] = [];
    return { dropped, newest: new Newest<string>((v) => dropped.push(v)) };
  };

  it('keeps one frame and drops the one it replaces', () => {
    const { newest, dropped } = setup();
    expect(newest.offer(1, 'a')).toBe(true);
    expect(newest.offer(2, 'b')).toBe(true);
    expect(newest.offer(3, 'c')).toBe(true);
    expect(dropped).toEqual(['a', 'b']);
    expect(newest.take()).toBe('c');
    expect(newest.take()).toBeNull();
  });

  it('drops a frame that finished decoding after a newer one', () => {
    const { newest, dropped } = setup();
    newest.offer(5, 'new');
    expect(newest.offer(4, 'late')).toBe(false);
    expect(dropped).toEqual(['late']);
    expect(newest.take()).toBe('new');
  });

  it('drops a frame older than the one already drawn', () => {
    const { newest, dropped } = setup();
    newest.offer(7, 'drawn');
    newest.take();
    expect(newest.offer(6, 'late')).toBe(false);
    expect(newest.offer(7, 'twice')).toBe(false);
    expect(dropped).toEqual(['late', 'twice']);
    expect(newest.take()).toBeNull();
  });

  it('drops what it holds when it is cleared', () => {
    const { newest, dropped } = setup();
    newest.offer(1, 'a');
    newest.clear();
    expect(dropped).toEqual(['a']);
    expect(newest.take()).toBeNull();
  });
});

describe('one socket per visible pane', () => {
  type Opened = { width: number; closed: boolean; tabs: boolean; end: (code: number) => void };

  const setup = () => {
    let seen: (entries: { isIntersecting: boolean }[]) => void = () => {};
    let visibility: () => void = () => {};
    const doc = { hidden: false, addEventListener: (_: string, f: () => void) => (visibility = f), removeEventListener: () => {} };
    vi.stubGlobal('document', doc);
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        constructor(cb: typeof seen) {
          seen = cb;
        }
        observe() {}
        disconnect() {}
      },
    );
    vi.stubGlobal('createImageBitmap', () => new Promise(() => {}));
    const opened: Opened[] = [];
    const client = {
      live: (_s: string, width: number, _f: unknown, end: (code: number) => void, tabs?: unknown) => {
        const o: Opened = { width, closed: false, tabs: !!tabs, end };
        opened.push(o);
        const close = () => {
          o.closed = true;
        };
        close.send = () => {};
        return close;
      },
    } as unknown as Client;
    const canvas = { getContext: () => null } as unknown as HTMLCanvasElement;
    const show = (on: boolean) => seen([{ isIntersecting: on }]);
    const hide = (on: boolean) => {
      doc.hidden = on;
      visibility();
    };
    return { opened, client, canvas, show, hide };
  };

  afterEach(() => vi.unstubAllGlobals());

  it('has no socket until the pane is on screen, and closes it when it scrolls out', () => {
    const { opened, client, canvas, show } = setup();
    attachLive(canvas, client, 's_a', 480);
    expect(opened).toHaveLength(0);
    show(true);
    expect(opened).toHaveLength(1);
    show(false);
    expect(opened[0].closed).toBe(true);
    show(true);
    expect(opened).toHaveLength(2);
    expect(opened[1].closed).toBe(false);
  });

  it('closes the socket while the page is hidden', () => {
    const { opened, client, canvas, show, hide } = setup();
    attachLive(canvas, client, 's_a', 480);
    show(true);
    hide(true);
    expect(opened[0].closed).toBe(true);
    hide(false);
    expect(opened).toHaveLength(2);
  });

  it('asks for a bigger picture when a tile becomes the focused pane, with one new socket', () => {
    const { opened, client, canvas, show } = setup();
    const live = attachLive(canvas, client, 's_a', 480);
    show(true);
    live.resize(480);
    expect(opened).toHaveLength(1);
    live.resize(1280);
    expect(opened.map((o) => [o.width, o.closed])).toEqual([
      [480, true],
      [1280, false],
    ]);
    show(false);
    show(true);
    expect(opened[2].width).toBe(1280);
  });

  it('resizes nothing for a pane that is off screen, and asks the width later', () => {
    const { opened, client, canvas, show } = setup();
    const live = attachLive(canvas, client, 's_a', 480);
    live.resize(1280);
    expect(opened).toHaveLength(0);
    show(true);
    expect(opened[0].width).toBe(1280);
  });

  it('asks for the tab list only when given a handler, and closes for good when stopped', () => {
    const { opened, client, canvas, show } = setup();
    const live = attachLive(canvas, client, 's_a', 1280, () => {}, () => {});
    show(true);
    expect(opened[0].tabs).toBe(true);
    live();
    expect(opened[0].closed).toBe(true);
    show(true);
    expect(opened).toHaveLength(1);
  });

  it('does not reopen a session that is closed', () => {
    const { opened, client, canvas, show } = setup();
    const states: string[] = [];
    attachLive(canvas, client, 's_a', 480, (s) => states.push(s));
    show(true);
    opened[0].end(GONE);
    show(false);
    show(true);
    expect(states).toEqual(['gone']);
    expect(opened).toHaveLength(1);
  });
});
