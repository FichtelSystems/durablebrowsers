import { cuts, type Cut } from './cuts.ts';

/** The arrangement of the wall: it is full of pages, and those that are used most are largest. All in pixels. */

export interface Shape {
  id: string;
  /** Width by height of its page. */
  aspect: number;
  /** The share of the wall it should have, against the others. */
  weight: number;
}

export interface Placed {
  id: string;
  x: number;
  y: number;
  width: number;
  /** Of its picture, over its line. */
  height: number;
}

export interface Room {
  width: number;
  height: number;
}

export interface Arrangement {
  /** Of all of it; wider than the room when it scrolls. */
  width: number;
  height: number;
  tiles: Placed[];
}

/** The line under a picture, and what lies between two tiles. */
export const LINE = 26;
export const GAP = 10;
/** Nothing can be seen in less. */
const NARROWEST = 130;
const LOWEST = 80;
/** When some would become too small the sizes come closer to each other, up to all alike. */
const EVENLY = [1, 0.6, 0.3, 0];
const WIDER = 1.2;

export const clampAspect = (aspect: number) => Math.min(2.4, Math.max(0.42, aspect));

/** The room for pages so much larger than those that just fit: the height stays, the wall goes on sideways. */
export function roomFor({ width, height }: Room, size: number): Room {
  return size < 1 ? { width: width * size, height: height * size } : { width: width * size * size, height };
}

export function arrange(shapes: Shape[], room: Room): Arrangement {
  if (shapes.length === 0 || room.width <= 0 || room.height <= 0) return { width: 0, height: 0, tiles: [] };
  let ways: Cut[] = [];
  for (const evenly of EVENLY) {
    const weights = shapes.map((shape) => shape.weight ** evenly);
    ways = cuts(shapes.map(({ aspect }, at) => ({ aspect: clampAspect(aspect), weight: weights[at]! })));
    const best = largest(ways, shapes, weights, room);
    if (best) return best;
  }
  const alike = shapes.map(() => 1);
  for (let width = room.width * WIDER; ; width *= WIDER) {
    const best = largest(ways, shapes, alike, { width, height: room.height }, width > room.width * 100);
    if (best) return best;
  }
}

/** How high a part is for a width: `rise` for each pixel across, and its lines and gaps. */
interface Part {
  rise: number;
  more: number;
}

/** The cut whose pictures become largest; null when each has one that is too small. */
function largest(ways: Cut[], shapes: Shape[], weights: number[], room: Room, any = false): Arrangement | null {
  let best: Arrangement | null = null;
  let most = -Infinity;
  for (const way of ways) {
    const placed = place(way, shapes, room);
    if (!placed) continue;
    if (!any && placed.tiles.some((tile) => tile.width < NARROWEST || tile.height < LOWEST)) continue;
    const size = placed.tiles.reduce((sum, tile, at) => sum + weights[at]! * Math.log(tile.width * tile.height), 0);
    if (size > most + 1e-9) [best, most] = [placed, size];
  }
  return best;
}

function place(way: Cut, shapes: Shape[], room: Room): Arrangement | null {
  const parts = new Map<Cut, Part>();
  const measure = (cut: Cut): Part => {
    let part: Part;
    if (typeof cut === 'number') part = { rise: 1 / clampAspect(shapes[cut]!.aspect), more: LINE };
    else {
      const [a, b] = [measure(cut.first), measure(cut.second)];
      if (cut.beside) {
        // One height for both: their widths follow from it and add up.
        const rise = 1 / (1 / a.rise + 1 / b.rise);
        part = { rise, more: rise * (a.more / a.rise + b.more / b.rise - GAP) };
      } else part = { rise: a.rise + b.rise, more: a.more + b.more + GAP };
    }
    parts.set(cut, part);
    return part;
  };
  const whole = measure(way);
  const width = Math.min(room.width, (room.height - whole.more) / whole.rise);
  const height = whole.rise * width + whole.more;
  const tiles: Placed[] = [];
  let sound = width > 0;
  const lay = (cut: Cut, x: number, y: number, across: number, down: number) => {
    if (!(across > 0 && down > 0)) sound = false;
    if (!sound) return;
    if (typeof cut === 'number') {
      const [left, top] = [Math.round(x), Math.round(y)];
      tiles.push({ id: shapes[cut]!.id, x: left, y: top, width: Math.round(x + across) - left, height: Math.round(y + down) - LINE - top });
    } else if (cut.beside) {
      const first = parts.get(cut.first)!;
      const own = (down - first.more) / first.rise;
      lay(cut.first, x, y, own, down);
      lay(cut.second, x + own + GAP, y, across - own - GAP, down);
    } else {
      const first = parts.get(cut.first)!;
      const own = first.rise * across + first.more;
      lay(cut.first, x, y, across, own);
      lay(cut.second, x, y + own + GAP, across, down - own - GAP);
    }
  };
  lay(way, 0, 0, width, height);
  if (!sound) return null;
  tiles.sort((a, b) => order(shapes, a.id) - order(shapes, b.id));
  return { width: Math.ceil(width - 0.001), height: Math.ceil(height - 0.001), tiles };
}

const order = (shapes: Shape[], id: string) => shapes.findIndex((shape) => shape.id === id);

/** The tile an arrow key leads to: the nearest one that way. */
export function neighbour(tiles: Placed[], id: string, key: string): string | null {
  const from = tiles.find((tile) => tile.id === id);
  if (!from) return tiles[0]?.id ?? null;
  if (key === 'Home') return tiles[0]!.id;
  if (key === 'End') return tiles.at(-1)!.id;
  const [across, down] = { ArrowRight: [1, 0], ArrowLeft: [-1, 0], ArrowDown: [0, 1], ArrowUp: [0, -1] }[key] ?? [0, 0];
  if (!across && !down) return null;
  let nearest: { id: string; far: number } | null = null;
  for (const tile of tiles) {
    // From edge to edge that way, and how far aside it lies.
    const ahead = across ? (across > 0 ? tile.x - (from.x + from.width) : from.x - (tile.x + tile.width)) : down > 0 ? tile.y - (from.y + from.height) : from.y - (tile.y + tile.height);
    if (tile.id === id || ahead < 0) continue;
    const aside = across ? apart(from.y, from.height, tile.y, tile.height) : apart(from.x, from.width, tile.x, tile.width);
    const centre = across ? Math.abs(tile.y + tile.height / 2 - from.y - from.height / 2) : Math.abs(tile.x + tile.width / 2 - from.x - from.width / 2);
    const far = ahead + aside * 10 + centre * 0.1;
    if (!nearest || far < nearest.far) nearest = { id: tile.id, far };
  }
  return nearest?.id ?? null;
}

const apart = (a: number, long: number, b: number, other: number) => Math.max(0, b - (a + long), a - (b + other));
