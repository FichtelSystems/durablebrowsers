import type { Watched } from './types.ts';

/** Wider than any page is on a screen: such a picture has every pixel of its page. */
export const WHOLE = 2560;
/** So many browsers get whole pictures; of more, each only what it shows. */
const FEW = 12;
/** Widths go in steps, so that a window drawn larger does not ask anew for each pixel. */
const STEP = 64;
const SETTLES = 80;
/** Milliseconds between two pictures of a page that nobody works in. */
const RESTS = 250;

export function pictureWidth(width: number, ratio: number, count: number): number {
  return count <= FEW ? WHOLE : Math.min(WHOLE, Math.max(STEP, Math.ceil((width * ratio) / STEP) * STEP));
}

/** The time between two pictures of one of so many. */
export function pictureWait(awake: boolean, count: number): number {
  if (!awake) return RESTS;
  return count <= 4 ? 0 : count <= FEW ? 40 : 80;
}

interface Place {
  width: number;
  inSight: boolean;
  awake: boolean;
}

/** What is on the screen right now, and so what pictures are asked for. */
export class Sight {
  #places = new Map<string, Place>();
  #ids = new WeakMap<Element, string>();
  #large: string | null = null;
  #timer: ReturnType<typeof setTimeout> | undefined;
  #watch: (browsers: Watched[]) => void;
  #observer: IntersectionObserver;

  constructor(watch: (browsers: Watched[]) => void) {
    this.#watch = watch;
    this.#observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          const place = this.#places.get(this.#ids.get(entry.target) ?? '');
          if (place) place.inSight = entry.isIntersecting;
        }
        this.#settle();
      },
      { rootMargin: '80px' },
    );
    document.addEventListener('visibilitychange', () => this.#settle());
    addEventListener('resize', () => this.#settle());
  }

  add(id: string, element: Element): () => void {
    this.#ids.set(element, id);
    const before = this.#places.get(id);
    const place = { width: before?.width ?? 0, inSight: false, awake: before?.awake ?? true };
    this.#places.set(id, place);
    this.#observer.observe(element);
    return () => {
      this.#observer.unobserve(element);
      if (this.#places.get(id) === place) this.#places.delete(id);
      this.#settle();
    };
  }

  /** How wide it is drawn, in CSS pixels. */
  size(id: string, width: number): void {
    this.#change(id, { width });
  }

  /** Whether somebody works in it. */
  awake(id: string, awake: boolean): void {
    this.#change(id, { awake });
  }

  /** This one lies large over the others, which go on slowly. */
  large(id: string | null): void {
    this.#large = id;
    this.#settle();
  }

  #change(id: string, change: Partial<Place>): void {
    const place = this.#places.get(id);
    if (!place || Object.entries(change).every(([key, value]) => place[key as keyof Place] === value)) return;
    Object.assign(place, change);
    this.#settle();
  }

  #settle(): void {
    clearTimeout(this.#timer);
    this.#timer = setTimeout(() => this.#watch(this.#list()), SETTLES);
  }

  #list(): Watched[] {
    if (document.visibilityState === 'hidden') return [];
    const seen = [...this.#places].filter(([id, place]) => place.inSight && place.width > 0 && id !== this.#large);
    const large = this.#large === null ? [] : [{ id: this.#large, width: WHOLE, wait: 0 }];
    const behind = this.#large !== null;
    return [...large, ...seen.map(([id, { width, awake }]) => ({ id, width: pictureWidth(width, devicePixelRatio, seen.length), wait: pictureWait(awake && !behind, seen.length) }))];
  }
}
