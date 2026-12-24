/**
 * Ways to cut a rectangle into pages that keep their shapes. Pages stand side by side at one height, or one over
 * the other at one width, again and again; the shapes then decide every size, and nothing is left empty.
 * Of all ways the best gives each page a share of the area as large as its weight.
 */

export interface Page {
  /** Width by height. */
  aspect: number;
  weight: number;
}

/** A page by its place in the list, or two parts that stand side by side or one over the other. */
export type Cut = number | { beside: boolean; first: Cut; second: Cut };

/** No part is flatter or steeper than this, as the logarithm of its aspect. */
const FAR = 2.3;

/** The best ways for a run of pages, one for each shape the whole of it may get. */
interface Ways {
  aspect: Float64Array;
  /** The logarithm of that; NaN where there is no way. */
  log: Float64Array;
  score: Float64Array;
  /** Where it is cut, with which way of each part, and how; -1 for a single page. */
  split: Int16Array;
  first: Uint8Array;
  second: Uint8Array;
  beside: Uint8Array;
}

/** The best cuts of all pages in their order, one for each shape of the whole. */
export function cuts(pages: Page[]): Cut[] {
  const count = pages.length;
  if (count === 0) return [];
  // Many pages have many ways, and a rough shape does for them.
  const fine = count <= 12 ? 6 : count <= 24 ? 4 : 2;
  const middle = (steps: number) => Math.ceil(FAR * steps);
  const total = pages.reduce((sum, page) => sum + page.weight, 0);
  const sums = [0];
  for (const page of pages) sums.push(sums.at(-1)! + page.weight / total);

  const ways: Ways[] = Array.from({ length: count * count }, () => none(0));
  const at = (from: number, to: number) => ways[from * count + to]!;
  pages.forEach(({ aspect }, index) => {
    const own = none(1);
    own.aspect[0] = aspect;
    own.log[0] = Math.log(aspect);
    own.score[0] = 0;
    own.split[0] = -1;
    ways[index * count + index] = own;
  });

  for (let length = 2; length <= count; length++) {
    for (let from = 0; from + length <= count; from++) {
      const to = from + length - 1;
      // The whole has to fit the room, so its shape is chosen finely.
      const steps = length === count ? fine * 4 : fine;
      const zero = middle(steps);
      const slots = 2 * zero + 1;
      const all = none(slots);
      for (let split = from; split < to; split++) {
        const [a, b] = [at(from, split), at(split + 1, to)];
        const [heavyA, heavyB] = [sums[split + 1]! - sums[from]!, sums[to + 1]! - sums[split + 1]!];
        for (let i = 0; i < a.log.length; i++) {
          const logA = a.log[i]!;
          if (logA !== logA) continue;
          for (let j = 0; j < b.log.length; j++) {
            const logB = b.log[j]!;
            if (logB !== logB) continue;
            const wide = a.aspect[i]! + b.aspect[j]!;
            const log = Math.log(wide);
            const scores = a.score[i]! + b.score[j]!;
            const over = logA + logB - log;
            // Each part of the area counts by its logarithm, so that shares like the weights are best.
            keep(over, (a.aspect[i]! * b.aspect[j]!) / wide, scores + heavyA * (over - logA) + heavyB * (over - logB), 0);
            keep(log, wide, scores + heavyA * (logA - log) + heavyB * (logB - log), 1);

            function keep(shape: number, aspect: number, score: number, beside: number) {
              const slot = Math.round(shape * steps) + zero;
              if (slot < 0 || slot >= slots || !(score > all.score[slot]!)) return;
              all.aspect[slot] = aspect;
              all.log[slot] = shape;
              all.score[slot] = score;
              all.split[slot] = split;
              all.first[slot] = i;
              all.second[slot] = j;
              all.beside[slot] = beside;
            }
          }
        }
      }
      ways[from * count + to] = all;
    }
  }

  const build = (from: number, to: number, slot: number): Cut => {
    const own = at(from, to);
    const split = own.split[slot]!;
    if (split < 0) return from;
    return { beside: own.beside[slot] === 1, first: build(from, split, own.first[slot]!), second: build(split + 1, to, own.second[slot]!) };
  };
  const whole = at(0, count - 1);
  return [...whole.log.keys()].filter((slot) => !Number.isNaN(whole.log[slot]!)).map((slot) => build(0, count - 1, slot));
}

function none(slots: number): Ways {
  return {
    aspect: new Float64Array(slots),
    log: new Float64Array(slots).fill(NaN),
    score: new Float64Array(slots).fill(-Infinity),
    split: new Int16Array(slots),
    first: new Uint8Array(slots),
    second: new Uint8Array(slots),
    beside: new Uint8Array(slots),
  };
}
