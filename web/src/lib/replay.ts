import type { Replay, ReplayShot, StepBox } from './types';
import { locatorText, replayArg, toolWord } from './workflows';

export const HOLD_BEFORE = 700;
export const HOLD_AFTER = 500;
export const CLIP_FRAME = 200;
export const HOLD_STILL = 600;

export const SPEEDS = [0.25, 0.5, 1, 2, 4, 8] as const;
export type Speed = (typeof SPEEDS)[number];
export const DEFAULT_SPEED: Speed = 1;

export type Phase = 'before' | 'clip' | 'after' | 'still';

export interface Slot {
  step: number;
  phase: Phase;
  picture: string;
  start: number;
  end: number;
}

export interface Timeline {
  slots: Slot[];
  starts: number[];
  total: number;
}

export function buildTimeline(steps: ReplayShot[]): Timeline {
  const slots: Slot[] = [];
  const starts: number[] = [];
  let t = 0;
  let last = '';
  steps.forEach((s, step) => {
    starts.push(t);
    const add = (phase: Phase, picture: string, ms: number) => {
      slots.push({ step, phase, picture, start: t, end: t + ms });
      t += ms;
      last = picture;
    };
    const before = s.before || last;
    const after = s.after && s.after !== before ? s.after : '';
    if (!s.before && !s.after && s.clip.length === 0) {
      add('still', last, HOLD_STILL);
      return;
    }
    add('before', before, HOLD_BEFORE);
    for (const frame of s.clip) add('clip', frame, CLIP_FRAME);
    if (after) add('after', after, HOLD_AFTER);
  });
  return { slots, starts, total: t };
}

export function slotIndexAt(tl: Timeline, t: number): number {
  if (tl.slots.length === 0) return -1;
  const at = Math.min(Math.max(t, 0), tl.total - 1e-6);
  let lo = 0;
  let hi = tl.slots.length - 1;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (tl.slots[mid].end <= at) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

export const slotAt = (tl: Timeline, t: number): Slot | undefined => tl.slots[slotIndexAt(tl, t)];

export const stepAt = (tl: Timeline, t: number) => slotAt(tl, t)?.step ?? 0;

export function startOf(tl: Timeline, step: number): number {
  if (tl.starts.length === 0) return 0;
  return tl.starts[Math.min(Math.max(step, 0), tl.starts.length - 1)];
}

export function stepBy(tl: Timeline, t: number, by: number): number {
  return startOf(tl, stepAt(tl, t) + by);
}

export function advance(t: number, dt: number, speed: number, total: number): { t: number; ended: boolean } {
  const next = t + Math.max(0, dt) * speed;
  return next >= total ? { t: total, ended: true } : { t: next, ended: false };
}

export function speedBy(speed: number, by: number): Speed {
  const i = SPEEDS.findIndex((s) => s >= speed);
  return SPEEDS[Math.min(Math.max((i < 0 ? SPEEDS.length - 1 : i) + by, 0), SPEEDS.length - 1)];
}

export const speedText = (s: number) => `${s}×`;

export function upcoming(tl: Timeline, t: number, count: number): string[] {
  const at = slotIndexAt(tl, t);
  if (at < 0) return [];
  const here = tl.slots[at];
  const out: string[] = [];
  for (let i = at + 1; i < tl.slots.length && out.length < count; i++) {
    const p = tl.slots[i].picture;
    if (p && p !== here.picture && !out.includes(p)) out.push(p);
  }
  return out;
}

export interface Outline {
  left: number;
  top: number;
  width: number;
  height: number;
}

const clamp100 = (v: number) => Math.min(100, Math.max(0, v));

export function outlineOf(box: StepBox | undefined, width: number, height: number): Outline | null {
  if (!box || !(width > 0) || !(height > 0) || !(box.width > 0) || !(box.height > 0)) return null;
  const left = clamp100((box.x / width) * 100);
  const top = clamp100((box.y / height) * 100);
  const right = clamp100(((box.x + box.width) / width) * 100);
  const bottom = clamp100(((box.y + box.height) / height) * 100);
  if (right <= left || bottom <= top) return null;
  return { left, top, width: right - left, height: bottom - top };
}

export function outlinesFor(step: ReplayShot | undefined, slot: Slot | undefined): Outline[] {
  if (!step || !slot || slot.phase === 'after' || slot.phase === 'still') return [];
  const out: Outline[] = [];
  for (const e of step.elements) {
    const o = outlineOf(e.box, step.width, step.height);
    if (o) out.push(o);
  }
  return out;
}

export const firstPicture = (steps: ReplayShot[]) => steps.find((s) => s.before || s.after)?.before || steps.find((s) => s.after)?.after || '';

export function stepText(s: ReplayShot): string {
  const word = toolWord(s.tool);
  const el = s.elements[0];
  if (s.tool === 'browser_navigate' || s.tool === 'browser_open') return `${word} ${s.urlAfter || replayArg(s.args, 'url')}`.trim();
  if (s.tool === 'browser_press') return `${word} ${replayArg(s.args, 'key') || ''}`.trim();
  const what = el ? (el.locator ? locatorText(el.locator) : (el.line ?? el.ref)) : '';
  return `${word}${what ? ` ${what}` : ''}`;
}

export function clock(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

export function spanText(r: Pick<Replay, 'startedAt' | 'lastAt'>): string {
  const s = Math.max(0, Math.round((r.lastAt - r.startedAt) / 1000));
  if (s < 60) return `${s} s`;
  if (s < 3600) return `${Math.round(s / 60)} min`;
  return `${(s / 3600).toFixed(1)} h`;
}

export const replayTitle = (r: Pick<Replay, 'name' | 'session'>) => r.name || `Replay of ${r.session}`;

export const isKept = (r: Pick<Replay, 'savedAt'>) => r.savedAt > 0;

export type PlayerKey = { type: 'toggle' } | { type: 'step'; by: number } | { type: 'edge'; end: 'first' | 'last' } | { type: 'speed'; by: number };

export interface KeyPress {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

export function playerKey(e: KeyPress, on: { typing: boolean; target: 'button' | 'range' | 'other' }): PlayerKey | null {
  if (on.typing || e.ctrlKey || e.metaKey || e.altKey) return null;
  switch (e.key) {
    case ' ':
      return on.target === 'button' ? null : { type: 'toggle' };
    case 'ArrowRight':
    case 'ArrowLeft':
      if (on.target === 'range') return null;
      return { type: 'step', by: e.key === 'ArrowRight' ? 1 : -1 };
    case 'ArrowUp':
    case 'ArrowDown':
      if (on.target === 'range') return null;
      return { type: 'speed', by: e.key === 'ArrowUp' ? 1 : -1 };
    case 'Home':
      return on.target === 'range' ? null : { type: 'edge', end: 'first' };
    case 'End':
      return on.target === 'range' ? null : { type: 'edge', end: 'last' };
  }
  return null;
}

export function cleanName(s: string): string {
  return s.replace(/[\p{Cc}\p{Cf}]/gu, ' ').replace(/\s+/g, ' ').trim().slice(0, 80).trim();
}

/*
 The file an export is saved as: the daemon names it in Content-Disposition; this is for a page that
 must say.
 */
export const exportName = (r: Pick<Replay, 'session' | 'name'>) => `replay-${r.session}.dbreplay`;

export const MAX_FILE = 512 * 1024 * 1024;

export function fileProblem(f: { name: string; size: number }): string {
  if (f.size === 0) return 'The file is empty.';
  if (f.size > MAX_FILE) return `The file is larger than ${MAX_FILE >> 20} MB, the most a replay file holds.`;
  return '';
}
