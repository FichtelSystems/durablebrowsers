import { describe, expect, it } from 'vitest';
import type { Session } from './types';
import { arrangement, asleepSessions, byCreation, isTyping, keyAction, liveMembers, needsBySession, sessionLabel, type KeyPress } from './shell';
import { noNeeds } from './needs';

const session = (id: string, createdAt = 1, extra: Partial<Session> = {}): Session => ({
  id, workspaceId: 'ws_a', state: 'live', name: '', profile: '', forkOf: '', kind: 'tab', reason: '', client: '', keyId: '', url: '', title: '', createdAt, lastUsedAt: 1, lastAction: '',
  project: null, agent: '',
  ...extra,
});

describe('the live grid', () => {
  it('holds every live and starting session, also those there before the page came', () => {
    const all = [
      session('s_c', 30),
      session('s_a', 10, { state: 'starting' }),
      session('s_z', 5, { state: 'hibernated' }),
      session('s_f', 1, { state: 'failed' }),
      session('s_x', 2, { state: 'closed' }),
      session('s_b', 10),
    ];
    expect(liveMembers(all).map((s) => s.id)).toEqual(['s_a', 's_b', 's_c']);
  });

  it('keeps its order when a session is used', () => {
    const a = session('s_a', 10, { lastUsedAt: 1 });
    const b = session('s_b', 20, { lastUsedAt: 1 });
    expect(liveMembers([b, a]).map((s) => s.id)).toEqual(['s_a', 's_b']);
    expect(liveMembers([{ ...a, lastUsedAt: 99 }, b]).map((s) => s.id)).toEqual(['s_a', 's_b']);
  });

  it('has no limit of tiles', () => {
    const many = Array.from({ length: 40 }, (_, i) => session(`s_${String(i).padStart(2, '0')}`, i));
    expect(liveMembers(many)).toHaveLength(40);
  });

  it('is arranged by its count', () => {
    expect([0, 1, 2, 3, 4, 5, 6, 7, 30].map(arrangement)).toEqual(['none', 'one', 'two', 'three', 'four', 'five', 'six', 'many', 'many']);
  });

  it('puts asleep sessions aside, the one used last first', () => {
    const all = [session('s_a', 1, { state: 'hibernated', lastUsedAt: 5 }), session('s_b', 2, { state: 'hibernated', lastUsedAt: 9 }), session('s_c')];
    expect(asleepSessions(all).map((s) => s.id)).toEqual(['s_b', 's_a']);
  });

  it('marks what a session waits for, an approval before a hand-off', () => {
    const m = needsBySession({
      ...noNeeds,
      handoffs: [
        { id: 'h1', workspaceId: 'ws_a', sessionId: 's_a', client: '', ask: 'Sign in', createdAt: 1, waitEndsAt: 0 },
        { id: 'h2', workspaceId: 'ws_a', sessionId: 's_b', client: '', ask: 'Solve it', createdAt: 1, waitEndsAt: 0 },
      ],
      approvals: [{ id: 'a1', workspaceId: 'ws_a', sessionId: 's_b', client: '', tool: 'browser_click', address: '', rule: '', what: 'button "Buy"', createdAt: 1, waitEndsAt: 0 }],
    });
    expect(m.get('s_a')).toEqual({ kind: 'handoff', text: 'Sign in' });
    expect(m.get('s_b')).toEqual({ kind: 'approval', text: 'click button "Buy"' });
    expect(m.has('s_c')).toBe(false);
  });

  it('orders by creation without changing its input', () => {
    const s = [session('s_c', 30), session('s_a', 10), session('s_b', 10)];
    expect(byCreation(s).map((x) => x.id)).toEqual(['s_a', 's_b', 's_c']);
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

  it('enlarge a tile by its digit, outside a field', () => {
    expect(keyAction(press('1'), false)).toEqual({ type: 'open', index: 0 });
    expect(keyAction(press('9'), false)).toEqual({ type: 'open', index: 8 });
    expect(keyAction(press('0'), false)).toBeNull();
    expect(keyAction(press('1'), true)).toBeNull();
    expect(keyAction(press('1', { ctrlKey: true }), false)).toBeNull();
    expect(keyAction(press('1', { altKey: true }), false)).toBeNull();
  });

  it('open a session and go back to the grid', () => {
    expect(keyAction(press('n'), false)).toEqual({ type: 'new' });
    expect(keyAction(press('Escape'), false)).toEqual({ type: 'back' });
    expect(keyAction(press('Escape'), true)).toBeNull();
    expect(keyAction(press('o'), false)).toBeNull();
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
