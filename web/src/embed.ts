// It opens the live socket with the view token of its address, sends nothing on it, and shows only the
// newest picture.
import './app.css';
import './embed.css';
import { afterClose, embedTarget, liveURL, stateText, type EmbedState } from './lib/embed';
import { Newest } from './lib/newest';

const canvas = document.getElementById('picture') as HTMLCanvasElement;
const line = document.getElementById('status') as HTMLElement;
const ctx = canvas.getContext('bitmaprenderer');
const target = embedTarget(location);

const show = (state: EmbedState) => {
  line.textContent = stateText(state);
  canvas.classList.toggle('shown', state === 'live');
};

if (!target) {
  show('ended');
} else {
  const newest = new Newest<ImageBitmap>((b) => b.close());
  let seq = 0;
  let raf = 0;
  let fails = 0;
  let sock: WebSocket | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let ended = false;

  const paint = () => {
    raf = 0;
    const frame = newest.take();
    if (!frame || !ctx) return;
    if (canvas.width !== frame.width) canvas.width = frame.width;
    if (canvas.height !== frame.height) canvas.height = frame.height;
    ctx.transferFromImageBitmap(frame);
  };

  const connect = () => {
    clearTimeout(retry);
    if (sock || ended || document.hidden) return;
    const width = window.innerWidth * (window.devicePixelRatio || 1);
    const s = new WebSocket(liveURL(location, target, width));
    s.binaryType = 'blob';
    sock = s;
    let pictured = false;
    s.onmessage = (ev) => {
      if (!(ev.data instanceof Blob)) return;
      pictured = true;
      fails = 0;
      const n = ++seq;
      createImageBitmap(ev.data).then(
        (bitmap) => {
          if (newest.offer(n, bitmap)) {
            show('live');
            if (!raf) raf = requestAnimationFrame(paint);
          }
        },
        () => {},
      );
    };
    s.onclose = (ev) => {
      sock = null;
      if (!pictured) fails++;
      const next = afterClose(ev.code, fails);
      show(next.state);
      if (next.retryIn === null) {
        ended = true;
        newest.clear();
        return;
      }
      if (!document.hidden) retry = setTimeout(connect, next.retryIn);
    };
  };

  document.addEventListener('visibilitychange', () => {
    if (!document.hidden) return connect();
    clearTimeout(retry);
    sock?.close();
  });
  connect();
}
