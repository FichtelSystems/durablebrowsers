// A session's live picture on a canvas. What keeps it cheap: the socket is open only while the canvas
// is on screen and the tab is visible; a frame is decoded off the main thread; only the newest decoded
// frame is kept and it is drawn once per animation frame; a frame that was never drawn is dropped, not
// queued.
import { SIGNED_OUT, type Client, type LiveHandle } from './client';
import type { LiveTab, OwnerInput } from './types';
import { Newest } from './newest';
import type { CursorHooks } from './cursor';

export { Newest };

export const GONE = 4404;

export type LiveStatus = 'waiting' | 'live' | 'gone';

export type Attached = (() => void) & {
  send(input: OwnerInput): void;
  showRefs(on: boolean): void;
  resize(width: number): void;
};

/*
 With `tabs` the socket also brings the session's tab list (only the focused pane asks: it is read
 for nobody else). One socket per visible pane: it opens when the canvas is on screen and the page is
 shown, and is closed when either stops; the daemon stops the screencast when the last socket of a
 session closes.
 */
export function attachLive(
  canvas: HTMLCanvasElement,
  client: Client,
  session: string,
  width: number,
  status: (s: LiveStatus) => void = () => {},
  tabs?: (tabs: LiveTab[]) => void,
  cursor?: CursorHooks,
  sized: (width: number, height: number) => void = () => {},
): Attached {
  let refsOn = false;
  const ctx = canvas.getContext('bitmaprenderer');
  const newest = new Newest<ImageBitmap>((b) => b.close());
  let seq = 0;
  let raf = 0;
  let close: LiveHandle | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let delay = 500;
  let onScreen = false;
  let stopped = false;
  let gone = false;

  const paint = () => {
    raf = 0;
    const frame = newest.take();
    if (!frame || !ctx) return;
    if (canvas.width !== frame.width || canvas.height !== frame.height) {
      canvas.width = frame.width;
      canvas.height = frame.height;
      sized(frame.width, frame.height);
    }
    ctx.transferFromImageBitmap(frame);
  };

  const onFrame = (jpeg: Blob) => {
    const n = ++seq;
    delay = 500;
    createImageBitmap(jpeg).then(
      (bitmap) => {
        if (stopped) return bitmap.close();
        if (newest.offer(n, bitmap)) {
          status('live');
          if (!raf) raf = requestAnimationFrame(paint);
        }
      },
      () => {},
    );
  };

  const wanted = () => !stopped && !gone && onScreen && !document.hidden;

  const connect = () => {
    clearTimeout(retry);
    if (close || !wanted()) return;
    close = client.live(session, width, onFrame, (code) => {
      close = null;
      if (code === GONE) {
        gone = true;
        status('gone');
        return;
      }
      if (code === SIGNED_OUT) {
        gone = true;
        status('waiting');
        return;
      }
      status('waiting');
      if (wanted()) {
        retry = setTimeout(connect, delay);
        delay = Math.min(delay * 2, 5000);
      }
    }, tabs, cursor && { ...cursor, showRefs: refsOn });
  };

  const sync = () => {
    if (wanted()) return connect();
    clearTimeout(retry);
    close?.();
    close = null;
  };

  const seen = new IntersectionObserver((entries) => {
    onScreen = entries[entries.length - 1].isIntersecting;
    sync();
  });
  seen.observe(canvas);
  document.addEventListener('visibilitychange', sync);

  const stop = () => {
    stopped = true;
    seen.disconnect();
    document.removeEventListener('visibilitychange', sync);
    clearTimeout(retry);
    if (raf) cancelAnimationFrame(raf);
    close?.();
    close = null;
    newest.clear();
  };
  stop.send = (input: OwnerInput) => close?.send(input);
  stop.showRefs = (on: boolean) => {
    refsOn = on;
    close?.showRefs(on);
  };
  stop.resize = (w: number) => {
    if (w === width) return;
    width = w;
    if (!close) return;
    close();
    close = null;
    connect();
  };
  return stop;
}

/*
 The width asked of the daemon follows the size the picture is shown at, in device pixels, never the
 focus: a step of a few, so that a small change of the window opens no new socket. A tile stays at or
 under 640, where the daemon paces its cast slowly.
 */
export const LIVE_STEPS = [320, 480, 640, 960, 1280, 1600, 1920] as const;
export const TILE_MAX = 640;
export const PANE_MAX = 1920;
/* What a picture's ratio is taken to be before its first frame. */
export const FIRST_RATIO = 16 / 10;

export function liveWidth(boxWidth: number, boxHeight: number, ratio: number, dpr: number, max: number = PANE_MAX): number {
  const shown = Math.max(0, Math.min(boxWidth, boxHeight * (ratio > 0 ? ratio : FIRST_RATIO)));
  const want = shown * (dpr > 0 ? dpr : 1);
  const cap = LIVE_STEPS.filter((w) => w <= max).at(-1) ?? LIVE_STEPS[0];
  return LIVE_STEPS.find((w) => w >= want && w <= cap) ?? cap;
}
