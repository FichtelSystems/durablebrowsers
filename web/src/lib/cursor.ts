
export type Box = [number, number, number, number];
export type Point = [number, number];

export interface AgentAim {
  tab: string;
  ref: string;
  tool: string;
  client: string;
  box: Box;
  point: Point;
}

export interface RefBox {
  ref: string;
  box: Box;
}

export interface RefsMessage {
  tab: string;
  boxes: RefBox[];
}

const num = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v);
const fractions = (v: unknown, n: number): v is number[] => Array.isArray(v) && v.length === n && v.every(num);

export const MAX_REF_BOXES = 300;

function parse(data: string, key: string): Record<string, unknown> | null {
  let m: unknown;
  try {
    m = JSON.parse(data);
  } catch {
    return null;
  }
  const v = (m as Record<string, unknown> | null)?.[key];
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : null;
}

export function parseAim(data: string): AgentAim | null {
  const a = parse(data, 'aim');
  if (!a || !fractions(a.box, 4) || !fractions(a.point, 2)) return null;
  return {
    tab: String(a.tab ?? ''),
    ref: String(a.ref ?? ''),
    tool: String(a.tool ?? ''),
    client: String(a.client ?? ''),
    box: a.box as Box,
    point: a.point as Point,
  };
}

export function parseRefs(data: string): RefsMessage | null {
  const r = parse(data, 'refs');
  if (!r || !Array.isArray(r.boxes)) return null;
  const boxes: RefBox[] = [];
  for (const b of r.boxes.slice(0, MAX_REF_BOXES) as Array<Record<string, unknown> | null>) {
    if (b && typeof b.ref === 'string' && fractions(b.box, 4)) boxes.push({ ref: b.ref, box: b.box as Box });
  }
  return { tab: String(r.tab ?? ''), boxes };
}

export interface CursorHooks {
  aim(a: AgentAim): void;
  refs(r: RefsMessage): void;
  showRefs?: boolean;
}

export interface Size {
  width: number;
  height: number;
}

export interface Rect {
  left: number;
  top: number;
  width: number;
  height: number;
}

const unit = (v: number) => Math.min(1, Math.max(0, v));

export function boxToPixels(box: Box, size: Size): Rect {
  const x0 = unit(box[0]);
  const y0 = unit(box[1]);
  const x1 = unit(box[0] + box[2]);
  const y1 = unit(box[1] + box[3]);
  return {
    left: x0 * size.width,
    top: y0 * size.height,
    width: (x1 - x0) * size.width,
    height: (y1 - y0) * size.height,
  };
}

export function pointToPixels(point: Point, size: Size): { x: number; y: number } {
  return { x: unit(point[0]) * size.width, y: unit(point[1]) * size.height };
}

export interface CursorView {
  client: string;
  tool: string;
  ref: string;
  box: Box;
  point: Point;
  at: number;
}

export const OUTLINE_HOLD = 1200;
export const CURSOR_IDLE = 8000;
export const MAX_CURSORS = 8;

export const cursorLabel = (c: { client: string }) => c.client || 'agent';

export function applyAim(list: CursorView[], a: AgentAim, now: number): CursorView[] {
  const next: CursorView = {
    client: a.client,
    tool: a.tool,
    ref: a.ref,
    box: a.box,
    point: a.point,
    at: now,
  };
  const i = list.findIndex((c) => c.client === a.client);
  if (i >= 0) return list.map((c, j) => (j === i ? next : c));
  const kept = list.length >= MAX_CURSORS ? [...list].sort((p, q) => q.at - p.at).slice(0, MAX_CURSORS - 1) : list;
  return [...kept, next];
}

export const outlineShown = (c: CursorView, now: number) => now - c.at < OUTLINE_HOLD;
export const cursorShown = (c: CursorView, now: number) => now - c.at < CURSOR_IDLE;
export const cursorFading = (c: CursorView, now: number) => now - c.at > CURSOR_IDLE - 1500;

export const prune = (list: CursorView[], now: number) => {
  const kept = list.filter((c) => cursorShown(c, now));
  return kept.length === list.length ? list : kept;
};
