import { cubicOut } from 'svelte/easing';
import type { TransitionConfig } from 'svelte/transition';

export interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}

const still = () => matchMedia('(prefers-reduced-motion: reduce)').matches;

/** Lets an element that has its new place already come there from where it was, so that the eye can follow. */
export function glide(element: HTMLElement, from: Box, to: Box): void {
  if (from.x === to.x && from.y === to.y && from.width === to.width) return;
  if (!element.animate || still() || !(to.width > 0 && to.height > 0)) return;
  element.animate([{ transform: shift(from, to, 1) }, { transform: 'none' }], { duration: 220, easing: 'cubic-bezier(0.2, 0, 0, 1)' });
}

function shift(from: Box, to: Box, part: number): string {
  const scale = (a: number, b: number) => 1 + (a / b - 1) * part;
  return `translate(${(from.x - to.x) * part}px, ${(from.y - to.y) * part}px) scale(${scale(from.width, to.width)}, ${scale(from.height, to.height)})`;
}

/** Grows out of a place on the screen, and goes back into it. Without one it comes out of the middle. */
export function grow(element: HTMLElement, { from }: { from: Box | null }): TransitionConfig {
  const { x, y, width, height } = element.getBoundingClientRect();
  const to = { x, y, width, height };
  const start = from && from.width > 0 ? from : { x: x + width * 0.05, y: y + height * 0.05, width: width * 0.9, height: height * 0.9 };
  return { duration: still() || !(width > 0) ? 0 : 200, easing: cubicOut, css: (_, left) => `transform: ${shift(start, to, left)}` };
}
