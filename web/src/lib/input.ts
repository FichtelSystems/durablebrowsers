import type { Modifier, OwnerInput } from './types';

const named = new Set([
  'Enter', 'Tab', 'Backspace', 'Delete', 'Insert', 'Home', 'End', 'PageUp', 'PageDown',
  'ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', ...Array.from({ length: 12 }, (_, i) => `F${i + 1}`),
]);

export interface KeyLike {
  key: string;
  ctrlKey: boolean;
  altKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
  /* `getModifierState('AltGraph')`: on Windows AltGr arrives as Ctrl+Alt as well. */
  altGraph?: boolean;
}

export function keyChord(e: KeyLike): string | null {
  const k = e.key === ' ' ? 'Space' : e.key;
  if (['Shift', 'Control', 'Alt', 'Meta', 'AltGraph', 'Dead', 'Unidentified', 'Process'].includes(k)) return null;
  const character = [...k].length === 1;
  if (!character && k !== 'Space' && !named.has(k)) return null;
  if ((e.ctrlKey || e.metaKey) && k.toLowerCase() === 'v') return null;
  const mods: string[] = [];
  if (e.ctrlKey) mods.push('Control');
  if (e.altKey) mods.push('Alt');
  if (e.metaKey) mods.push('Meta');
  if (e.shiftKey && !character) mods.push('Shift');
  return [...mods, k].join('+');
}

export function keyInput(e: KeyLike): OwnerInput | null {
  if ([...e.key].length === 1 && (e.altGraph || (e.ctrlKey && e.altKey))) return { kind: 'text', text: e.key };
  const key = keyChord(e);
  return key === null ? null : { kind: 'key', key };
}

type Rect = { left: number; top: number; width: number; height: number };

export function fraction(rect: Rect, clientX: number, clientY: number): { x: number; y: number } | null {
  if (rect.width <= 0 || rect.height <= 0) return null;
  const x = (clientX - rect.left) / rect.width;
  const y = (clientY - rect.top) / rect.height;
  if (x < 0 || x > 1 || y < 0 || y > 1) return null;
  return { x, y };
}

const buttons = ['left', 'middle', 'right'] as const;

export function clickInput(rect: Rect, e: { clientX: number; clientY: number; button: number; detail?: number }): OwnerInput | null {
  const at = fraction(rect, e.clientX, e.clientY);
  const button = buttons[e.button];
  if (!at || !button) return null;
  return { kind: 'click', ...at, button, double: (e.detail ?? 1) >= 2 && button === 'left' ? true : undefined };
}

export function wheelInput(rect: Rect, e: { clientX: number; clientY: number; deltaX: number; deltaY: number; deltaMode: number }): OwnerInput | null {
  const at = fraction(rect, e.clientX, e.clientY);
  if (!at) return null;
  const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 600 : 1;
  const clamp = (v: number) => Math.max(-5000, Math.min(5000, Math.round(v * unit)));
  return { kind: 'wheel', ...at, dx: clamp(e.deltaX), dy: clamp(e.deltaY) };
}

type Mods = { ctrlKey?: boolean; altKey?: boolean; metaKey?: boolean; shiftKey?: boolean };

/* The modifiers held, as the daemon names them; undefined when none, so that the message stays small. */
export function modifiersOf(e: Mods): Modifier[] | undefined {
  const m: Modifier[] = [];
  if (e.ctrlKey) m.push('Control');
  if (e.altKey) m.push('Alt');
  if (e.metaKey) m.push('Meta');
  if (e.shiftKey) m.push('Shift');
  return m.length ? m : undefined;
}

function clamp01(v: number): number {
  return Math.max(0, Math.min(1, v));
}

export function heldButton(buttons: number): 'left' | 'right' | 'middle' | undefined {
  if (buttons & 1) return 'left';
  if (buttons & 2) return 'right';
  if (buttons & 4) return 'middle';
  return undefined;
}

type PointerLike = Mods & { clientX: number; clientY: number };

/*
 While `drag` is set the place is clamped into the picture, so that the drag goes on when the pointer
 leaves it; otherwise a pointer outside sends nothing.
 */
export function moveInput(rect: Rect, e: PointerLike & { buttons: number }, drag = false): OwnerInput | null {
  const at = drag ? clampedFraction(rect, e.clientX, e.clientY) : fraction(rect, e.clientX, e.clientY);
  if (!at) return null;
  return { kind: 'move', ...at, button: heldButton(e.buttons), modifiers: modifiersOf(e) };
}

function clampedFraction(rect: Rect, clientX: number, clientY: number): { x: number; y: number } | null {
  if (rect.width <= 0 || rect.height <= 0) return null;
  return { x: clamp01((clientX - rect.left) / rect.width), y: clamp01((clientY - rect.top) / rect.height) };
}

export function buttonInput(kind: 'down' | 'up', rect: Rect, e: PointerLike & { button: number; detail?: number }): OwnerInput | null {
  const at = kind === 'up' ? clampedFraction(rect, e.clientX, e.clientY) : fraction(rect, e.clientX, e.clientY);
  const button = buttons[e.button];
  if (!at || !button) return null;
  return { kind, ...at, button, double: (e.detail ?? 1) >= 2 ? true : undefined, modifiers: modifiersOf(e) };
}

/*
 Calls `send` for the first value at once and then at most once in `ms`, with the newest value that
 came meanwhile: a hover or a drag is where the pointer is, not every step to it. `flush` sends what
 waits now (before a press or a release, so that they come after the move that preceded them).
 */
export function rateLimited<T>(send: (v: T) => void, ms: number): { push(v: T): void; flush(): void; cancel(): void } {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let pending: { v: T } | undefined;
  const tick = () => {
    timer = undefined;
    if (pending) {
      const { v } = pending;
      pending = undefined;
      send(v);
      timer = setTimeout(tick, ms);
    }
  };
  return {
    push(v) {
      if (timer === undefined) {
        send(v);
        timer = setTimeout(tick, ms);
      } else {
        pending = { v };
      }
    },
    flush() {
      if (pending) {
        const { v } = pending;
        pending = undefined;
        send(v);
      }
    },
    cancel() {
      pending = undefined;
      if (timer !== undefined) clearTimeout(timer);
      timer = undefined;
    },
  };
}

export function compositionInput(data: string): OwnerInput | null {
  return textInput(data);
}

export function textInput(text: string, max = 2000): OwnerInput | null {
  const t = [...text].slice(0, max).join('');
  return t ? { kind: 'text', text: t } : null;
}
