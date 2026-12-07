import type { Session } from './types';

export const layoutKinds = ['1', '2', '3', '4', '6', '9'] as const;
export type LayoutKind = (typeof layoutKinds)[number];

export const layoutNames: Record<LayoutKind, string> = {
  '1': 'one pane',
  '2': 'two panes side by side',
  '3': 'one large pane and two',
  '4': 'four panes',
  '6': 'six panes',
  '9': 'nine panes',
};

export const maxPanes = 9;

export interface Layout {
  kind: LayoutKind;
  panes: (string | null)[];
  focus: number;
}

export const paneCount = (kind: LayoutKind): number => Number(kind);

const slots = (ids: (string | null)[]): (string | null)[] => {
  const out = ids.slice(0, maxPanes);
  while (out.length < maxPanes) out.push(null);
  return out;
};

export function defaultLayout(ids: string[]): Layout {
  const kind: LayoutKind = ids.length <= 1 ? '1' : ids.length === 2 ? '2' : ids.length === 3 ? '3' : '4';
  return { kind, panes: slots(ids), focus: 0 };
}

export function withKind(l: Layout, kind: LayoutKind): Layout {
  const n = paneCount(kind);
  const panes = [...l.panes];
  let focus = l.focus;
  if (focus >= n) {
    [panes[n - 1], panes[focus]] = [panes[focus], panes[n - 1]];
    focus = n - 1;
  }
  return { kind, panes, focus };
}

export function paneOf(l: Layout, id: string): number {
  const i = l.panes.indexOf(id);
  return i >= 0 && i < paneCount(l.kind) ? i : -1;
}

/*
 When a shown pane holds it already, that pane gets the focus; else it goes into pane `at` (the
 focused one), and what was there takes the slot the session leaves, so nothing is shown twice.
 */
export function show(l: Layout, id: string, at: number = l.focus): Layout {
  const there = paneOf(l, id);
  if (there >= 0) return { ...l, focus: there };
  const target = Math.min(Math.max(at, 0), paneCount(l.kind) - 1);
  const panes = [...l.panes];
  const from = panes.indexOf(id);
  if (from >= 0) panes[from] = panes[target];
  panes[target] = id;
  return { ...l, panes, focus: target };
}

export function focusPane(l: Layout, i: number): Layout {
  return i >= 0 && i < paneCount(l.kind) ? { ...l, focus: i } : l;
}

export function clearPane(l: Layout, i: number): Layout {
  if (i < 0 || i >= maxPanes) return l;
  const panes = [...l.panes];
  panes[i] = null;
  return { ...l, panes };
}

export function shownPanes(l: Layout, sessions: Session[]): (Session | null)[] {
  const byId = new Map(sessions.map((s) => [s.id, s]));
  return l.panes.slice(0, paneCount(l.kind)).map((id) => (id ? (byId.get(id) ?? null) : null));
}

export function parseLayout(text: string | null): Layout | null {
  if (!text) return null;
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch {
    return null;
  }
  if (!v || typeof v !== 'object') return null;
  const o = v as { kind?: unknown; panes?: unknown; focus?: unknown };
  if (typeof o.kind !== 'string' || !(layoutKinds as readonly string[]).includes(o.kind)) return null;
  if (!Array.isArray(o.panes) || o.panes.length > maxPanes) return null;
  if (!o.panes.every((p) => p === null || (typeof p === 'string' && /^[\w-]+$/.test(p)))) return null;
  const kind = o.kind as LayoutKind;
  const focus = typeof o.focus === 'number' && Number.isInteger(o.focus) ? o.focus : 0;
  const panes = slots(o.panes as (string | null)[]);
  const seen = new Set<string>();
  for (let i = 0; i < panes.length; i++) {
    const p = panes[i];
    if (p === null) continue;
    if (seen.has(p)) panes[i] = null;
    else seen.add(p);
  }
  return { kind, panes, focus: Math.min(Math.max(focus, 0), paneCount(kind) - 1) };
}

export const layoutItem = (workspace: string) => `layout.${workspace}`;

export function loadLayout(store: Pick<Storage, 'getItem'>, workspace: string): Layout | null {
  try {
    return parseLayout(store.getItem(layoutItem(workspace)));
  } catch {
    return null;
  }
}

export function saveLayout(store: Pick<Storage, 'setItem'>, workspace: string, l: Layout): void {
  try {
    store.setItem(layoutItem(workspace), JSON.stringify(l));
  } catch {
  }
}

export function stripOrder(sessions: Session[]): Session[] {
  return [...sessions].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id));
}

export function sessionLabel(s: Session): string {
  return s.name || s.title || s.id;
}

export type KeyAction =
  | { type: 'palette' }
  | { type: 'focus'; pane: number }
  | { type: 'overview' }
  | { type: 'new' };

export interface KeyPress {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

/*
 Ctrl+K (⌘K) opens the palette from anywhere, also from a field; the others work only when no field
 has the keys: a digit focuses its pane, `o` switches between the panes and the overview, `n` opens a
 new session in the focused pane.
 */
export function keyAction(e: KeyPress, typing: boolean): KeyAction | null {
  const mod = e.ctrlKey || e.metaKey;
  if (mod && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') return { type: 'palette' };
  if (mod && e.shiftKey && !e.altKey && e.key.toLowerCase() === 'p') return { type: 'palette' };
  if (typing || mod || e.altKey) return null;
  if (/^[1-9]$/.test(e.key)) return { type: 'focus', pane: Number(e.key) - 1 };
  if (e.key === 'o') return { type: 'overview' };
  if (e.key === 'n') return { type: 'new' };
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
