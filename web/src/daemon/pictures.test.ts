import { afterEach, expect, test, vi } from 'vitest';
import type { Frame } from './frame.ts';
import { Pictures } from './pictures.ts';
import { pictureWait, pictureWidth, WHOLE } from './sight.ts';

const frame = (id: string): Frame => ({ id, width: 1280, height: 800, jpeg: new Uint8Array([1]) });
const bitmap = () => ({ width: 640, height: 400, close: vi.fn() });

function canvas(order: string[]) {
  return { width: 300, height: 150, dataset: {}, getContext: () => ({ drawImage: () => order.push('drawn') }) } as unknown as HTMLCanvasElement;
}

const SIZE = { width: 320, height: 200 };

afterEach(() => vi.unstubAllGlobals());

test('seen comes after the picture was drawn', async () => {
  const order: string[] = [];
  vi.stubGlobal('createImageBitmap', async () => bitmap());
  const pictures = new Pictures((id) => order.push(`seen ${id}`));
  const own = canvas(order);
  vi.stubGlobal('devicePixelRatio', 1.5);
  pictures.show('s_a', own, SIZE);
  await pictures.take(frame('s_a'));
  expect(order).toEqual(['drawn', 'seen s_a']);
  expect([own.width, own.height]).toEqual([480, 300]);
});

test('a broken picture is answered too, so that the next one comes', async () => {
  vi.stubGlobal('createImageBitmap', () => Promise.reject(new Error('no picture')));
  const seen = vi.fn();
  await new Pictures(seen).take(frame('s_a'));
  expect(seen).toHaveBeenCalledWith('s_a');
});

test('the last picture stands on a new canvas at once, and is let go with its browser', async () => {
  const [first, second] = [bitmap(), bitmap()];
  const made = [first, second];
  vi.stubGlobal('createImageBitmap', async () => made.shift());
  const order: string[] = [];
  const pictures = new Pictures(() => {});
  await pictures.take(frame('s_a'));
  await pictures.take(frame('s_a'));
  expect(first.close).toHaveBeenCalled();
  pictures.show('s_a', canvas(order), SIZE);
  expect(order).toEqual(['drawn']);
  pictures.keepOnly(new Set());
  expect(second.close).toHaveBeenCalled();
});

test('a few browsers get every pixel of their pages, many only what is shown of each', () => {
  expect(pictureWidth(300, 1, 12)).toBe(WHOLE);
  expect(pictureWidth(300, 1, 13)).toBe(320);
  expect(pictureWidth(300, 2, 13)).toBe(640);
  expect(pictureWidth(5000, 1, 13)).toBe(WHOLE);
});

test('where somebody works the pictures come quickest', () => {
  expect(pictureWait(true, 3)).toBe(0);
  expect(pictureWait(true, 12)).toBeLessThan(pictureWait(true, 13));
  expect(pictureWait(true, 40)).toBeLessThan(pictureWait(false, 1));
});
