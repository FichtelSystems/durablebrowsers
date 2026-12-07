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
    if (canvas.width !== frame.width) canvas.width = frame.width;
    if (canvas.height !== frame.height) canvas.height = frame.height;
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
 The picture sizes asked for (CSS pixels of the page's width): a tile of the overview, a pane that is
 not the focused one, the focused pane.
 */
export const TILE_WIDTH = 480;
export const PANE_WIDTH = 640;
export const FOCUS_WIDTH = 1280;

export const paneWidth = (focused: boolean) => (focused ? FOCUS_WIDTH : PANE_WIDTH);
