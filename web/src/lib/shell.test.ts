import { describe, expect, it } from 'vitest';
import type { Session } from './types';
import {
  clearPane,
  defaultLayout,
  focusPane,
  isTyping,
  keyAction,
  layoutItem,
  loadLayout,
  maxPanes,
  paneOf,
  parseLayout,
  saveLayout,
  sessionLabel,
  show,
  shownPanes,
  stripOrder,
  withKind,
  type KeyPress,
  type Layout,
} from './shell';

const session = (id: string, createdAt = 1, extra: Partial<Session> = {}): Session => ({
  id, workspaceId: 'ws_a', state: 'live', name: '', profile: '', forkOf: '', kind: 'tab', reason: '', client: '', keyId: '', url: '', title: '', createdAt, lastUsedAt: 1, lastAction: '',
  project: null, agent: '',
  ...extra,
});

const four = () => defaultLayout(['s_1', 's_2', 's_3', 's_4']);

function memory() {
  const m = new Map<string, string>();
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v), m };
}

describe('the layout a workspace starts with', () => {
  it('has a pane per session, up to four', () => {
    expect(defaultLayout([]).kind).toBe('1');
    expect(defaultLayout(['s_1']).kind).toBe('1');
    expect(defaultLayout(['s_1', 's_2']).kind).toBe('2');
    expect(defaultLayout(['s_1', 's_2', 's_3']).kind).toBe('3');
    const l = defaultLayout(['s_1', 's_2', 's_3', 's_4', 's_5', 's_6']);
    expect(l.kind).toBe('4');
    expect(l.panes).toHaveLength(maxPanes);
    expect(l.panes.slice(0, 6)).toEqual(['s_1', 's_2', 's_3', 's_4', 's_5', 's_6']);
    expect(l.focus).toBe(0);
  });
});

describe('another split', () => {
  it('keeps the hidden panes for when it grows again', () => {
    const one = withKind(four(), '1');
    expect(shownPanes(one, ['s_1', 's_2', 's_3', 's_4'].map((id) => session(id))).map((s) => s?.id)).toEqual(['s_1']);
    expect(withKind(one, '4').panes.slice(0, 4)).toEqual(['s_1', 's_2', 's_3', 's_4']);
  });

  it('keeps the focused session on screen', () => {
    const l = withKind(focusPane(four(), 3), '2');
    expect(l.focus).toBe(1);
    expect(l.panes.slice(0, 4)).toEqual(['s_1', 's_4', 's_3', 's_2']);
  });
});

describe('showing a session', () => {
  it('focuses the pane that shows it already', () => {
    const l = show(four(), 's_3');
    expect(l.focus).toBe(2);
    expect(l.panes).toEqual(four().panes);
  });

  it('puts it into the focused pane, and what was there takes its slot', () => {
    const l = show(withKind(four(), '2'), 's_4');
    expect(l.panes.slice(0, 4)).toEqual(['s_4', 's_2', 's_3', 's_1']);
    expect(l.focus).toBe(0);
    const n = show(l, 's_new', 1);
    expect(n.panes.slice(0, 4)).toEqual(['s_4', 's_new', 's_3', 's_1']);
    expect(n.focus).toBe(1);
  });

  it('never shows one session twice', () => {
    let l = four();
    for (const id of ['s_2', 's_9', 's_1', 's_9', 's_4']) l = show(withKind(l, '2'), id, 1);
    const ids = l.panes.filter(Boolean);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it('knows which pane shows a session', () => {
    expect(paneOf(four(), 's_2')).toBe(1);
    expect(paneOf(withKind(four(), '1'), 's_2')).toBe(-1);
    expect(paneOf(four(), 's_x')).toBe(-1);
  });
});

describe('panes', () => {
  it('focus only the panes shown', () => {
    expect(focusPane(four(), 3).focus).toBe(3);
    expect(focusPane(four(), 4).focus).toBe(0);
    expect(focusPane(four(), -1).focus).toBe(0);
  });

  it('are emptied without ending the session', () => {
    expect(clearPane(four(), 1).panes.slice(0, 4)).toEqual(['s_1', null, 's_3', 's_4']);
    expect(clearPane(four(), 12)).toEqual(four());
  });

  it('are empty for a session that is no more', () => {
    expect(shownPanes(four(), [session('s_1'), session('s_4')]).map((s) => s?.id ?? null)).toEqual(['s_1', null, null, 's_4']);
  });
});

describe('a stored layout', () => {
  it('survives a reload', () => {
    const store = memory();
    const l: Layout = show(withKind(four(), '6'), 's_7', 5);
    saveLayout(store, 'ws_a', l);
    expect(store.m.has(layoutItem('ws_a'))).toBe(true);
    expect(loadLayout(store, 'ws_a')).toEqual(l);
    expect(loadLayout(store, 'ws_b')).toBeNull();
  });

  it('is refused when it is not one', () => {
    for (const bad of [null, '', 'nope', '[]', '{"kind":"5","panes":[]}', '{"kind":"2","panes":"s_1"}', '{"kind":"2","panes":[1]}', '{"kind":"2","panes":["../x"]}', JSON.stringify({ kind: '2', panes: Array(10).fill(null) })]) {
      expect(parseLayout(bad)).toBeNull();
    }
  });

  it('is mended where it can be', () => {
    const l = parseLayout('{"kind":"2","panes":["s_1","s_1","s_2"],"focus":7}');
    expect(l).toEqual({ kind: '2', panes: ['s_1', null, 's_2', ...Array(6).fill(null)], focus: 1 });
  });

  it('survives a store that throws', () => {
    const broken = {
      getItem: () => {
        throw new Error('no');
      },
      setItem: () => {
        throw new Error('no');
      },
    };
    expect(loadLayout(broken, 'ws_a')).toBeNull();
    expect(() => saveLayout(broken, 'ws_a', four())).not.toThrow();
  });
});

describe('the strip', () => {
  it('keeps the order sessions were opened in', () => {
    const s = [session('s_c', 30), session('s_a', 10), session('s_b', 10)];
    expect(stripOrder(s).map((x) => x.id)).toEqual(['s_a', 's_b', 's_c']);
    expect(s.map((x) => x.id)).toEqual(['s_c', 's_a', 's_b']);
  });

  it('names a session by its name, its page or its id', () => {
    expect(sessionLabel(session('s_1', 1, { name: 'gitlab', title: 'Issues' }))).toBe('gitlab');
    expect(sessionLabel(session('s_1', 1, { title: 'Issues' }))).toBe('Issues');
    expect(sessionLabel(session('s_1'))).toBe('s_1');
  });
});

describe('keys', () => {
  const press = (key: string, mods: Partial<KeyPress> = {}): KeyPress => ({ key, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...mods });

  it('open the palette from anywhere', () => {
    expect(keyAction(press('k', { ctrlKey: true }), false)).toEqual({ type: 'palette' });
    expect(keyAction(press('k', { metaKey: true }), true)).toEqual({ type: 'palette' });
    expect(keyAction(press('P', { ctrlKey: true, shiftKey: true }), true)).toEqual({ type: 'palette' });
    expect(keyAction(press('k', { ctrlKey: true, altKey: true }), false)).toBeNull();
  });

  it('focus panes by digit, outside a field', () => {
    expect(keyAction(press('1'), false)).toEqual({ type: 'focus', pane: 0 });
    expect(keyAction(press('9'), false)).toEqual({ type: 'focus', pane: 8 });
    expect(keyAction(press('0'), false)).toBeNull();
    expect(keyAction(press('1'), true)).toBeNull();
    expect(keyAction(press('1', { ctrlKey: true }), false)).toBeNull();
    expect(keyAction(press('1', { altKey: true }), false)).toBeNull();
  });

  it('switch to the overview and open a session', () => {
    expect(keyAction(press('o'), false)).toEqual({ type: 'overview' });
    expect(keyAction(press('n'), false)).toEqual({ type: 'new' });
    expect(keyAction(press('o'), true)).toBeNull();
    expect(keyAction(press('x'), false)).toBeNull();
  });

  it('know when a field has them', () => {
    const el = (tagName: string, extra: object = {}) => ({ tagName, ...extra }) as unknown as Element;
    expect(isTyping(null)).toBe(false);
    expect(isTyping(el('INPUT', { type: 'text' }))).toBe(true);
    expect(isTyping(el('INPUT', { type: 'checkbox' }))).toBe(false);
    expect(isTyping(el('TEXTAREA'))).toBe(true);
    expect(isTyping(el('BUTTON'))).toBe(false);
    expect(isTyping(el('DIV', { isContentEditable: true }))).toBe(true);
  });
});
