import type { PixelShape } from '@fichtelsystems/ui/shared/pixel';

// The left half of a figure and its middle column, from the head down; the right half mirrors it.
const TOPS = ['...#', '..#.', '.#..', '#...', '..##', '.#.#', '.##.', '#..#'];
const CROWNS = ['..##', '.###', '####', '#.##', '.#.#', '..#.', '##.#', '.##.'];
const FACES = ['####/#.##', '#.##/####', '#.##/#.##', '##.#/####', '.###/##.#', '##.#/##.#', '#..#/####', '.#.#/####'];
const CHEEKS = ['####', '.###', '#.##', '##..', '###.', '.#.#', '..##', '.##.'];
const BODIES = ['..##', '.###', '#.##', '####', '...#', '.#.#', '#.#.', '##.#'];
const LEGS = ['.#..', '#...', '..#.', '#.#.', '.##.', '#..#', '..##', '##..'];

/** One place on a disk has one path, however it is written: from Windows, from Git Bash or from WSL. */
export function samePath(path: string): string {
  return path
    .replaceAll('\\', '/')
    .replace(/^\/(?:mnt\/)?([a-z])(?=\/|$)/i, '$1:')
    .replace(/^[a-z]:.*/i, (windows) => windows.toLowerCase())
    .replace(/(?<=.)\/+$/, '');
}

/** Numbers that follow from a text, always the same ones. */
function* numbers(text: string): Generator<number, never> {
  let state = 0x811c9dc5;
  for (const byte of new TextEncoder().encode(text)) state = Math.imul(state ^ byte, 0x01000193);
  for (;;) {
    state = (state + 0x6d2b79f5) | 0;
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state);
    mixed ^= mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed);
    yield (mixed ^ (mixed >>> 14)) >>> 0;
  }
}

const made = new Map<string, PixelShape>();

/** The figure of a project, seven by seven cells, from its path alone. */
export function sprite(path: string): PixelShape {
  const place = samePath(path);
  let figure = made.get(place);
  if (!figure) {
    const from = numbers(place);
    const halves = [TOPS, CROWNS, FACES, CHEEKS, BODIES, LEGS].flatMap((choices) => choices[from.next().value % choices.length]!.split('/'));
    figure = halves.map((half) => half + [...half.slice(0, 3)].reverse().join(''));
    made.set(place, figure);
  }
  return figure;
}
