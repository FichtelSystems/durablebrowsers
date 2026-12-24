import type { Step } from '../daemon/types.ts';

export type Side = 'before' | 'after';

/** The step a key leads to, or null when the key means nothing here. */
export function stepAfterKey(key: string, at: number, count: number): number | null {
  const to = { ArrowDown: at + 1, ArrowUp: at - 1, PageDown: at + 10, PageUp: at - 10, Home: 0, End: count - 1 }[key];
  return to === undefined || count === 0 ? null : Math.min(count - 1, Math.max(0, to));
}

/** The failed step after this one, round to the first. */
export function nextFailed(steps: Step[], at: number): number | null {
  const failed = steps.flatMap((step, index) => (step.error ? [index] : []));
  return failed.find((index) => index > at) ?? failed[0] ?? null;
}

/** Which picture tells a step best: the one with the place it acted on, else the one after it. */
export function bestSide(step: Step): Side {
  return step.before && (step.box || !step.after) ? 'before' : 'after';
}
