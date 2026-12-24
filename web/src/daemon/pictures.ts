import type { Frame } from './frame.ts';

/** In CSS pixels. */
export interface Size {
  width: number;
  height: number;
}

/** The last picture of each browser, and the canvases that show it. */
export class Pictures {
  #canvases = new Map<string, Map<HTMLCanvasElement, Size>>();
  #last = new Map<string, ImageBitmap>();
  #seen: (id: string) => void;

  constructor(seen: (id: string) => void) {
    this.#seen = seen;
  }

  async take({ id, jpeg }: Frame): Promise<void> {
    let picture: ImageBitmap | null = null;
    try {
      picture = await createImageBitmap(new Blob([jpeg], { type: 'image/jpeg' }));
    } catch {
      // Not a picture: the next one may be.
    }
    if (picture) {
      this.#last.get(id)?.close();
      this.#last.set(id, picture);
      for (const [canvas, size] of this.#canvases.get(id) ?? []) paint(canvas, picture, size);
    }
    this.#seen(id);
  }

  /** Shows this browser on the canvas from now on, which is so large, its last picture at once. */
  show(id: string, canvas: HTMLCanvasElement, size: Size): () => void {
    const shown = this.#canvases.get(id) ?? new Map<HTMLCanvasElement, Size>();
    this.#canvases.set(id, shown.set(canvas, size));
    const last = this.#last.get(id);
    if (last) paint(canvas, last, size);
    return () => {
      shown.delete(canvas);
      if (shown.size === 0 && this.#canvases.get(id) === shown) this.#canvases.delete(id);
    };
  }

  /** Those canvases keep what is drawn on them. */
  forget(id: string): void {
    this.#last.get(id)?.close();
    this.#last.delete(id);
  }

  keepOnly(ids: Set<string>): void {
    for (const id of [...this.#last.keys()]) if (!ids.has(id)) this.forget(id);
  }
}

/** With a size every pixel of the screen gets its own: a picture that the page's style made smaller would be blurred. */
export function paint(canvas: HTMLCanvasElement, picture: ImageBitmap, size?: Size): void {
  const [width, height] = size ? [Math.round(size.width * devicePixelRatio), Math.round(size.height * devicePixelRatio)] : [picture.width, picture.height];
  if (canvas.width !== width) canvas.width = width;
  if (canvas.height !== height) canvas.height = height;
  const on = canvas.getContext('2d', { alpha: false });
  if (!on) return;
  on.imageSmoothingQuality = 'high';
  on.drawImage(picture, 0, 0, width, height);
  canvas.dataset.drawn = '';
}
