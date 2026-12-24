import type { Box } from '../daemon/types.ts';

export interface Skin {
  brand: string;
  host: string;
  accent: string;
  /** Text on the accent. */
  on: string;
  /** Grounds and inks of the site. */
  page: string;
  card: string;
  line: string;
  ink: string;
  soft: string;
}

export interface TextLook {
  size?: number;
  weight?: number;
  color?: string;
  align?: CanvasTextAlign;
  face?: string;
}

/** Draws a page that never was, in its CSS pixels, and remembers where its elements stand. */
export class Pen {
  readonly spots = new Map<string, Box>();
  readonly c: CanvasRenderingContext2D;
  readonly width: number;
  readonly height: number;
  readonly skin: Skin;

  constructor(c: CanvasRenderingContext2D, width: number, height: number, skin: Skin) {
    this.c = c;
    this.width = width;
    this.height = height;
    this.skin = skin;
    this.box(0, 0, width, height, skin.page);
  }

  spot(name: string, x: number, y: number, width: number, height: number): void {
    this.spots.set(name, [x, y, width, height]);
  }

  box(x: number, y: number, width: number, height: number, fill: string, radius = 0, stroke?: string): void {
    this.c.beginPath();
    this.c.roundRect(x, y, width, height, radius);
    this.c.fillStyle = fill;
    this.c.fill();
    if (!stroke) return;
    this.c.strokeStyle = stroke;
    this.c.lineWidth = 1;
    this.c.stroke();
  }

  text(words: string, x: number, y: number, look: TextLook = {}): void {
    const { size = 15, weight = 400, color = this.skin.ink, align = 'left', face = 'Segoe UI, system-ui, sans-serif' } = look;
    this.c.font = `${weight} ${size}px ${face}`;
    this.c.fillStyle = color;
    this.c.textAlign = align;
    this.c.fillText(words, x, y);
  }

  lines(words: string[], x: number, y: number, step: number, look: TextLook = {}): void {
    words.forEach((line, at) => this.text(line, x, y + at * step, look));
  }

  button(name: string, words: string, x: number, y: number, width: number, height = 40, quiet = false): void {
    const { accent, on, card, line, ink } = this.skin;
    this.box(x, y, width, height, quiet ? card : accent, 6, quiet ? line : undefined);
    this.text(words, x + width / 2, y + height / 2 + 5, { weight: 600, color: quiet ? ink : on, align: 'center' });
    this.spot(name, x, y, width, height);
  }

  field(name: string, value: string, hint: string, x: number, y: number, width: number, focus = false): void {
    const { card, line, accent, ink, soft } = this.skin;
    this.box(x, y, width, 42, card, 6, focus ? accent : line);
    this.text(value || hint, x + 14, y + 27, { color: value ? ink : soft });
    this.spot(name, x, y, width, 42);
  }

  curve(points: [number, number][], color: string, thick = 2, fill?: { to: number; color: string }): void {
    this.c.beginPath();
    points.forEach(([x, y], at) => (at === 0 ? this.c.moveTo(x, y) : this.c.lineTo(x, y)));
    this.c.strokeStyle = color;
    this.c.lineWidth = thick;
    this.c.lineJoin = 'round';
    this.c.stroke();
    if (!fill) return;
    this.c.lineTo(points.at(-1)![0], fill.to);
    this.c.lineTo(points[0]![0], fill.to);
    this.c.fillStyle = fill.color;
    this.c.fill();
  }
}

/** Numbers that are always the same for the same seed. */
export function dice(seed: number): () => number {
  let state = seed | 0;
  return () => {
    state = (state + 0x6d2b79f5) | 0;
    let mixed = Math.imul(state ^ (state >>> 15), 1 | state);
    mixed ^= mixed + Math.imul(mixed ^ (mixed >>> 7), 61 | mixed);
    return ((mixed ^ (mixed >>> 14)) >>> 0) / 4294967296;
  };
}

export interface Act {
  tool: string;
  text: string;
  /** The element it acts on, a spot of the page. */
  on?: string;
  /** The view after it; without one the page stays as it is. */
  to?: string;
  /** How long it runs. */
  ms: number;
  error?: string;
}

export interface Site {
  width: number;
  height: number;
  device?: string;
  skins: Skin[];
  /** Title and path of each view; the first is where it starts. */
  views: Record<string, { title: string; path: string }>;
  acts: Act[];
  /** It changes by itself, once in so many milliseconds. */
  ticks?: number;
  draw(pen: Pen, view: string, tick: number): void;
}
