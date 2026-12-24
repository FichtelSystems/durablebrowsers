import type { Browser } from '../daemon/types.ts';
import type { Shape } from './arrange.ts';

/** Which browser gets how much of the wall, and when that may change. */

/** A call counts half as much after this time, as in the daemon. */
const HALF = 10 * 60_000;
/** So many calls make a browser as large as one becomes: the first call alone does not. */
const MUCH = 6;
/** The shares of the four sizes. */
const SHARES = [1, 2, 3.5, 6];
/** How far use must have gone past the middle between two sizes. */
const SURE = 0.7;
/** The sizes stand for so long, and nothing moves under a hand. */
const STANDS = 10_000;
const HAND = 2_000;

/** How large each browser is, 0 to 3. A size stays until the use of its browser clearly fits another. */
export class Sizes {
  #sizes = new Map<string, number>();

  of(browsers: Browser[]): Map<string, number> {
    // Not the clock: while nobody works, all lose alike and nothing moves.
    const at = Math.max(...browsers.map((browser) => browser.used));
    const uses = browsers.map((browser) => browser.use * 2 ** ((browser.used - at) / HALF));
    const most = Math.max(MUCH, ...uses);
    const top = SHARES.length - 1;
    this.#sizes = new Map(
      browsers.map((browser, index) => {
        const fits = top * Math.sqrt(uses[index]! / most);
        const was = this.#sizes.get(browser.id);
        return [browser.id, was !== undefined && Math.abs(fits - was) <= SURE ? was : Math.round(fits)];
      }),
    );
    return this.#sizes;
  }
}

/** The largest first; beyond that a project stays together, in the order things opened. */
export function shapesOf(browsers: Browser[], sizes: Map<string, number>): Shape[] {
  const began = new Map<string | null, number>();
  for (const { project, opened } of browsers) began.set(project, Math.min(opened, began.get(project) ?? Infinity));
  const size = (browser: Browser) => sizes.get(browser.id) ?? 0;
  return [...browsers]
    .sort((a, b) => size(b) - size(a) || began.get(a.project)! - began.get(b.project)! || a.opened - b.opened || (a.id < b.id ? -1 : 1))
    .map((browser) => ({ id: browser.id, aspect: aspectOf(browser), weight: SHARES[size(browser)]! }));
}

function aspectOf({ width, height }: Browser): number {
  return width > 0 && height > 0 ? Math.round((width / height) * 1000) / 1000 : 1.6;
}

/** Passes the shapes on: at once when a page opens, closes or gets another shape, and use alone only now and then. */
export class Plan {
  #sizes = new Sizes();
  #show: (shapes: Shape[]) => void;
  #shown = '';
  #pages = '';
  #moved = -Infinity;
  #touched = -Infinity;
  #next: Shape[] = [];
  #timer: ReturnType<typeof setTimeout> | undefined;
  #held = false;

  constructor(show: (shapes: Shape[]) => void) {
    this.#show = show;
  }

  offer(browsers: Browser[]): void {
    this.#next = browsers.length === 0 ? [] : shapesOf(browsers, this.#sizes.of(browsers));
    if (JSON.stringify(this.#next) === this.#shown) return this.end();
    const pages = pagesOf(this.#next);
    if (pages !== this.#pages) return this.#move();
    this.#wait();
  }

  /** The pointer moved over the wall. */
  touched(): void {
    this.#touched = Date.now();
  }

  /** While somebody looks at one, the others stay where they are. */
  hold(held: boolean): void {
    this.#held = held;
  }

  end(): void {
    clearTimeout(this.#timer);
    this.#timer = undefined;
  }

  #wait(): void {
    if (this.#timer !== undefined) return;
    const due = this.#held ? HAND : Math.max(this.#moved + STANDS, this.#touched + HAND) - Date.now();
    if (due <= 0) return this.#move();
    this.#timer = setTimeout(() => {
      this.#timer = undefined;
      this.#wait();
    }, due);
  }

  #move(): void {
    this.end();
    this.#moved = Date.now();
    this.#shown = JSON.stringify(this.#next);
    this.#pages = pagesOf(this.#next);
    this.#show(this.#next);
  }
}

const pagesOf = (shapes: Shape[]) =>
  shapes
    .map(({ id, aspect }) => `${id} ${aspect}`)
    .sort()
    .join();
