import { expect, test } from 'vitest';
import { arrange, LINE, neighbour, roomFor, type Arrangement, type Shape } from './arrange.ts';
import { stage } from './stage.ts';

const DESKTOP = 1.6;
const PHONE = 390 / 844;

const shapes = (...pages: [aspect: number, weight: number][]): Shape[] => pages.map(([aspect, weight], at) => ({ id: `s${at}`, aspect, weight }));
const mixed = (count: number) => shapes(...Array.from({ length: count }, (_, at): [number, number] => [at % 7 === 3 ? PHONE : at % 5 === 2 ? 1.78 : DESKTOP, [6, 3.5, 3.5, 2, 2, 2][at] ?? 1]));
const area = (wall: Arrangement, at: number) => wall.tiles[at]!.width * wall.tiles[at]!.height;
const filled = (wall: Arrangement, room: { width: number; height: number }) => wall.tiles.reduce((sum, tile) => sum + tile.width * (tile.height + LINE), 0) / (room.width * room.height);

/** Everything stands inside, in its own shape, and nothing lies on anything else. */
function sound(wall: Arrangement, given: Shape[], height: number) {
  expect(wall.tiles.map((tile) => tile.id)).toEqual(given.map((shape) => shape.id));
  wall.tiles.forEach((a, at) => {
    expect(a.x).toBeGreaterThanOrEqual(0);
    expect(a.x + a.width).toBeLessThanOrEqual(wall.width);
    expect(a.y + a.height + LINE).toBeLessThanOrEqual(height + 1);
    expect(Math.abs(a.width - a.height * given[at]!.aspect)).toBeLessThan(3.5);
    for (const b of wall.tiles.slice(at + 1)) {
      const apart = a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height + LINE <= b.y || b.y + b.height + LINE <= a.y;
      expect(apart, `${a.id} and ${b.id}`).toBe(true);
    }
  });
}

test.each([
  [1248, 724],
  [1888, 1004],
  [2528, 1364],
  [900, 1300],
])('one to thirty browsers in %i by %i stand apart, in their shapes', (width, height) => {
  for (let count = 1; count <= 30; count++) {
    const given = mixed(count);
    const wall = arrange(given, { width, height });
    sound(wall, given, height);
    if (count <= 20) expect(wall.width, `${count} browsers`).toBeLessThanOrEqual(width);
    if (count >= 4 && count <= 20) expect(filled(wall, { width, height }), `${count} browsers`).toBeGreaterThan(0.72);
  }
});

test('one browser is as large as it can be', () => {
  const [tile] = arrange(shapes([DESKTOP, 1]), { width: 1248, height: 724 }).tiles;
  expect(tile!.height).toBe(724 - LINE);
});

test('the one that is used most is much larger than the others', () => {
  const wall = arrange(shapes([DESKTOP, 6], [DESKTOP, 1], [DESKTOP, 1], [DESKTOP, 1], [DESKTOP, 1]), { width: 1888, height: 1004 });
  for (const at of [1, 2, 3, 4]) expect(area(wall, 0) / area(wall, at)).toBeGreaterThan(3);
});

test('alike used, alike large', () => {
  const wall = arrange(shapes(...Array.from({ length: 4 }, (): [number, number] => [DESKTOP, 1])), { width: 1888, height: 1204 });
  for (const at of [1, 2, 3]) expect(area(wall, 0) / area(wall, at)).toBeCloseTo(1, 1);
});

test('too many for the room scroll instead of vanishing', () => {
  const given = mixed(60);
  const began = performance.now();
  const wall = arrange(given, { width: 1248, height: 724 });
  console.log(`60 browsers: ${Math.round(performance.now() - began)} ms`);
  sound(wall, given, 724);
  expect(wall.width).toBeGreaterThan(1248);
  expect(Math.min(...wall.tiles.map((tile) => tile.width))).toBeGreaterThanOrEqual(130);
});

test('a larger size makes every browser larger and the wall wider, never higher', () => {
  const [given, room] = [mixed(9), { width: 1576, height: 830 }];
  const all = (size: number) => {
    const wall = arrange(given, roomFor(room, size));
    sound(wall, given, room.height);
    return { width: wall.width, area: wall.tiles.reduce((sum, tile) => sum + tile.width * tile.height, 0) };
  };
  const [small, fits, large] = [all(0.65), all(1), all(1.5)];
  expect(small.area).toBeLessThan(fits.area * 0.6);
  expect(large.area).toBeGreaterThan(fits.area * 1.9);
  expect(fits.width).toBeLessThanOrEqual(room.width);
  expect(large.width).toBeGreaterThan(room.width * 1.6);
});

test('the arrow keys lead to the nearest one that way', () => {
  const tiles = [
    { id: 'big', x: 0, y: 0, width: 600, height: 400 },
    { id: 'top', x: 610, y: 0, width: 300, height: 187 },
    { id: 'low', x: 610, y: 223, width: 300, height: 177 },
    { id: 'under', x: 0, y: 436, width: 300, height: 187 },
  ];
  expect(neighbour(tiles, 'top', 'ArrowDown')).toBe('low');
  expect(neighbour(tiles, 'low', 'ArrowLeft')).toBe('big');
  expect(neighbour(tiles, 'big', 'ArrowDown')).toBe('under');
  expect(neighbour(tiles, 'big', 'ArrowLeft')).toBeNull();
  expect(['top', 'low']).toContain(neighbour(tiles, 'big', 'ArrowRight'));
  expect(neighbour(tiles, 'low', 'Home')).toBe('big');
  expect(neighbour(tiles, 'gone', 'ArrowDown')).toBe('big');
  expect(neighbour(tiles, 'big', 'a')).toBeNull();
});

test('a large one has its steps where they leave it more room', () => {
  expect(stage({ width: 1248, height: 724 }, DESKTOP).beside).toBe(true);
  expect(stage({ width: 900, height: 1200 }, DESKTOP).beside).toBe(false);
});
