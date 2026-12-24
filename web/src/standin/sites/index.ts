import type { Box } from '../../daemon/types.ts';
import { Pen, type Act, type Site, type Skin } from '../pen.ts';
import { board } from './board.ts';
import { docs } from './docs.ts';
import { forge } from './forge.ts';
import { orders } from './orders.ts';
import { phone } from './phone.ts';
import { shop } from './shop.ts';

export const SITES = { shop, board, docs, phone, forge, orders } as const satisfies Record<string, Site>;
export type SiteName = keyof typeof SITES;

/** What stands on the screen of a browser: a site in one of its looks, one view of it. */
export interface Scene {
  site: SiteName;
  look: number;
  view: string;
}

export const siteOf = (scene: Scene): Site => SITES[scene.site];
export const skinOf = (scene: Scene): Skin => siteOf(scene).skins[scene.look % siteOf(scene).skins.length]!;

export function pageOf(scene: Scene): { title: string; url: string } {
  const site = siteOf(scene);
  const view = site.views[scene.view]!;
  const { brand, host } = skinOf(scene);
  return { title: `${view.title} | ${brand}`, url: `${/^(localhost|127)/.test(host) ? 'http' : 'https'}://${host}${view.path}` };
}

export const wordsOf = (scene: Scene, act: Act): string => act.text.replace('{host}', skinOf(scene).host).replace(/https(:\/\/(?:localhost|127))/, 'http$1');

const spots = new Map<string, Map<string, Box>>();

/** Where an element of the scene stands. */
export function spotOf(scene: Scene, name: string): Box | null {
  const key = `${scene.site}/${scene.view}`;
  let found = spots.get(key);
  if (!found) {
    const { width, height } = siteOf(scene);
    const pen = new Pen(document.createElement('canvas').getContext('2d')!, width, height, skinOf(scene));
    siteOf(scene).draw(pen, scene.view, 0);
    spots.set(key, (found = pen.spots));
  }
  return found.get(name) ?? null;
}

/** A JPEG of the scene, so many pixels wide. */
export async function shoot(scene: Scene, width: number, tick = 0): Promise<Blob> {
  const site = siteOf(scene);
  const scale = Math.min(width, 1280) / site.width;
  const canvas = new OffscreenCanvas(Math.round(site.width * scale), Math.round(site.height * scale));
  const context = canvas.getContext('2d', { alpha: false })!;
  context.scale(scale, scale);
  site.draw(new Pen(context as unknown as CanvasRenderingContext2D, site.width, site.height, skinOf(scene)), scene.view, tick);
  return canvas.convertToBlob({ type: 'image/jpeg', quality: 0.84 });
}
