// When a session takes a picture, its pane and tile flash and count the pictures of that flash.
import type { Event } from './types';
import { newer } from './activity';

export const FLASH_MS = 1400;

/* The pictures a call took: a screenshot is one, or one per device of a sheet. */
export function picturesOf(e: Event | null | undefined): number {
  if (!e || e.kind !== 'call' || e.failed || e.tool !== 'browser_screenshot') return 0;
  const devices = /(?:^|\s)devices=(\d+)(?:\s|$)/.exec(e.args);
  return devices ? Math.max(1, Number(devices[1])) : 1;
}

/*
 Reads a session's last event as it changes. The event there when it starts is old news and flashes
 nothing; each newer one adds its pictures to the count of the flash that runs, or starts one.
 */
export class Shutter {
  count = 0;
  private last: string;

  constructor(first: Event | null | undefined) {
    this.last = first?.id ?? '';
  }

  /* The pictures `e` adds, 0 for none (an old event, or no picture). */
  seen(e: Event | null | undefined, flashing: boolean): number {
    if (!e || e.id === this.last || (this.last && !newer(e.id, this.last))) return 0;
    this.last = e.id;
    const n = picturesOf(e);
    if (!n) return 0;
    this.count = (flashing ? this.count : 0) + n;
    return n;
  }

  done(): void {
    this.count = 0;
  }
}

export const pictureWords = (n: number): string => (n === 1 ? '1 picture' : `${n} pictures`);
