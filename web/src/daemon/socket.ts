import type { Door } from './door.ts';
import { readFrame, type Frame } from './frame.ts';
import type { Access, Asked, Told, Watched } from './types.ts';

const PROTOCOL = 'durablebrowsers.view.1';
/** So long nothing is said of a daemon that does not answer: a restart passes unseen. */
const PATIENCE = 900;
const OPENS_WITHIN = 5000;
const WAITS = [150, 400, 1000, 2000, 4000];

export type LinkState = 'connecting' | 'open' | 'away';

/** The part of a WebSocket this needs. */
export interface Wire {
  binaryType: string;
  onmessage: ((event: { data: unknown }) => void) | null;
  onclose: (() => void) | null;
  send(text: string): void;
  close(): void;
}

export interface Hears {
  told(told: Told): void;
  picture(frame: Frame): void;
  state(state: LinkState): void;
}

export type Dial = (url: string, protocols: string[]) => Wire;

/** Hears the daemon, and comes back by itself: with what it watched, on a new token. */
export class LiveSocket {
  #door: Door;
  #dial: Dial;
  #hears: Hears;
  #wire: Wire | null = null;
  #open = false;
  #tries = 0;
  #running = false;
  #watched: Watched[] = [];
  #sent = '';
  #retry: ReturnType<typeof setTimeout> | undefined;
  #away: ReturnType<typeof setTimeout> | undefined;

  constructor(door: Door, dial: Dial, hears: Hears) {
    this.#door = door;
    this.#dial = dial;
    this.#hears = hears;
  }

  start(): void {
    if (this.#running) return;
    this.#running = true;
    this.#miss();
    void this.#connect();
  }

  stop(): void {
    this.#running = false;
    clearTimeout(this.#retry);
    clearTimeout(this.#away);
    this.#away = undefined;
    const wire = this.#wire;
    this.#wire = null;
    this.#open = false;
    wire?.close();
  }

  /** All it wants pictures of; the same again is not sent twice. */
  watch(browsers: Watched[]): void {
    this.#watched = browsers;
    this.#tellWatched();
  }

  /** The last picture of this browser is on the screen: the next may come. */
  seen(id: string): void {
    this.#send({ type: 'seen', id });
  }

  #tellWatched(): void {
    if (!this.#open) return;
    const wanted = JSON.stringify(this.#watched);
    if (wanted === this.#sent) return;
    this.#sent = wanted;
    this.#send({ type: 'watch', browsers: this.#watched });
  }

  #send(asked: Asked): void {
    if (this.#open) this.#wire?.send(JSON.stringify(asked));
  }

  async #connect(): Promise<void> {
    let access: Access;
    try {
      access = await this.#door.get();
    } catch {
      this.#again();
      return;
    }
    if (!this.#running) return;
    const wire = this.#dial(`${access.url.replace(/^http/, 'ws')}/view/live`, [PROTOCOL, access.token]);
    wire.binaryType = 'arraybuffer';
    this.#wire = wire;
    const late = setTimeout(() => wire.close(), OPENS_WITHIN);
    wire.onmessage = ({ data }) => {
      if (this.#wire !== wire) return;
      if (typeof data === 'string') {
        clearTimeout(late);
        this.#hear(JSON.parse(data) as Told);
      } else if (data instanceof ArrayBuffer) {
        const frame = readFrame(data);
        if (frame) this.#hears.picture(frame);
      }
    };
    wire.onclose = () => {
      clearTimeout(late);
      if (this.#wire !== wire) return;
      this.#wire = null;
      this.#open = false;
      this.#miss();
      // A refused token closes like a daemon that is gone, so the next try has a new one in any case.
      void this.#door.end(access).then(() => this.#again());
    };
  }

  #hear(told: Told): void {
    if (told.type === 'state' && !this.#open) {
      this.#open = true;
      this.#tries = 0;
      clearTimeout(this.#away);
      this.#away = undefined;
      this.#sent = '[]';
      this.#hears.state('open');
      this.#hears.told(told);
      this.#tellWatched();
      return;
    }
    this.#hears.told(told);
  }

  #miss(): void {
    if (this.#away !== undefined || !this.#running) return;
    this.#hears.state('connecting');
    this.#away = setTimeout(() => this.#hears.state('away'), PATIENCE);
  }

  #again(): void {
    if (!this.#running) return;
    const wait = WAITS[Math.min(this.#tries++, WAITS.length - 1)]!;
    clearTimeout(this.#retry);
    this.#retry = setTimeout(() => void this.#connect(), wait);
  }
}
