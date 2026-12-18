import type { NeedsYou, Session } from './types';

/* The grid's members: every session that is live or starting, in the order they were opened. */
export function liveMembers(sessions: Session[]): Session[] {
  return byCreation(sessions.filter((s) => s.state === 'live' || s.state === 'starting'));
}

/* Asleep sessions, the one used last first. */
export function asleepSessions(sessions: Session[]): Session[] {
  return sessions.filter((s) => s.state === 'hibernated').sort((a, b) => b.lastUsedAt - a.lastUsedAt || a.id.localeCompare(b.id));
}

export function byCreation(sessions: Session[]): Session[] {
  return [...sessions].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id));
}

const filled = ['one', 'two', 'three', 'four', 'five', 'six'] as const;
export type Arrangement = 'none' | (typeof filled)[number] | 'many';

/* How the grid places n tiles: up to six fill the view (on a narrow one they flow); more flow and scroll. */
export function arrangement(n: number): Arrangement {
  if (n <= 0) return 'none';
  return n <= filled.length ? filled[n - 1] : 'many';
}

/* What a session waits for from the owner, as a tile shows it. */
export type Need = { kind: 'approval' | 'handoff'; text: string };

export function needsBySession(needs: NeedsYou): Map<string, Need> {
  const out = new Map<string, Need>();
  for (const h of needs.handoffs) out.set(h.sessionId, { kind: 'handoff', text: h.ask });
  // An approval is the more urgent: its call gives up soon.
  for (const a of needs.approvals ?? []) out.set(a.sessionId, { kind: 'approval', text: `${a.tool.replace(/^browser_/, '')} ${a.what}`.trim() });
  return out;
}

export function sessionLabel(s: Session): string {
  return s.name || s.title || s.id;
}

export type KeyAction = { type: 'palette' } | { type: 'open'; index: number } | { type: 'new' } | { type: 'back' };

export interface KeyPress {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

/*
 Ctrl+K (⌘K) opens the palette from anywhere, also from a field; the others work only when no field
 has the keys: a digit enlarges that tile, `n` opens a new session, Escape goes back to the grid.
 */
export function keyAction(e: KeyPress, typing: boolean): KeyAction | null {
  const mod = e.ctrlKey || e.metaKey;
  if (mod && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') return { type: 'palette' };
  if (mod && e.shiftKey && !e.altKey && e.key.toLowerCase() === 'p') return { type: 'palette' };
  if (typing || mod || e.altKey) return null;
  if (/^[1-9]$/.test(e.key)) return { type: 'open', index: Number(e.key) - 1 };
  if (e.key === 'n') return { type: 'new' };
  if (e.key === 'Escape' && !e.shiftKey) return { type: 'back' };
  return null;
}

export function isTyping(el: Element | null): boolean {
  if (!el) return false;
  const tag = el.tagName;
  if (tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (tag === 'INPUT') {
    const type = (el as HTMLInputElement).type;
    return !['checkbox', 'radio', 'button', 'submit', 'reset', 'range', 'color'].includes(type);
  }
  return (el as HTMLElement).isContentEditable === true;
}
