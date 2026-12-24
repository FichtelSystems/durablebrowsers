import { expect, test } from 'vitest';
import { samePath, sprite } from './sprite.ts';

const NAMES = 'shop admin api docs website blog notes mailer infra monitor billing crm portal gateway worker search media auth tools cli desktop mobile landing playground sandbox demo backup deploy metrics alerts'.split(' ');
const PATHS = NAMES.flatMap((name) => [`C:/Users/dev/Desktop/code/${name}`, `C:/Users/dev/Desktop/code/${name}-web`, `/home/dev/code/${name}`]);

test('a project always has the same figure, seven by seven and the same on both sides', () => {
  for (const path of PATHS) {
    const figure = sprite(path);
    expect(figure).toHaveLength(7);
    for (const row of figure) {
      expect(row).toMatch(/^[.#]{7}$/);
      expect([...row].reverse().join('')).toBe(row);
    }
  }
  expect(sprite('/home/dev/code/shop').join('/')).toBe('.#...#./.##.##./##.#.##/##.#.##/.##.##./..###../#..#..#');
});

test('no two of ninety projects look the same', () => {
  expect(new Set(PATHS.map((path) => sprite(path).join('/'))).size).toBe(PATHS.length);
});

test('one place has one figure, however its path is written', () => {
  const ways = ['C:\\Users\\dev\\code\\shop', 'c:/Users/dev/code/shop/', '/c/Users/dev/code/shop', '/mnt/c/Users/dev/code/shop'];
  expect(new Set(ways.map(samePath)).size).toBe(1);
  expect(samePath('/home/Dev/shop/')).toBe('/home/Dev/shop');
  expect(samePath('/')).toBe('/');
});
