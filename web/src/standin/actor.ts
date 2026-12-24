import type { Browser, Pointer, Step } from '../daemon/types.ts';
import type { Act } from './pen.ts';
import { pageOf, siteOf, spotOf, wordsOf, type Scene } from './sites/index.ts';

export interface Stage {
  changed(actor: Actor): void;
  points(pointer: Pointer): void;
  drew(actor: Actor): void;
}

const READS = /snapshot|find|read|screenshot|console|network|evaluate|wait|downloads/;

export const pictureId = (scene: Scene): string => `p_${scene.site}-${scene.look}-${scene.view}`;

/** The step an act leaves behind. */
export function stepOf(scene: Scene, act: Act, n: number, at: number, took: number): { step: Step; then: Scene } {
  const then = act.to ? { ...scene, view: act.to } : scene;
  const { width, height } = siteOf(scene);
  const reads = READS.test(act.tool);
  const step: Step = {
    n,
    at,
    took,
    tool: act.tool,
    text: wordsOf(scene, act),
    url: pageOf(then).url,
    error: act.error ?? null,
    box: act.on ? spotOf(scene, act.on) : null,
    width,
    height,
    before: reads || act.tool === 'browser_navigate' ? null : pictureId(scene),
    after: act.error && !act.to ? null : pictureId(then),
  };
  return { step, then };
}

/** One agent with one browser: it plays the acts of its site, thinks in between, and starts over. */
export class Actor {
  browser: Browser;
  scene: Scene;
  tick = 0;
  readonly steps: Step[] = [];
  #next: number;
  #stage: Stage;
  #timers = new Set<ReturnType<typeof setTimeout>>();
  #pace: number;

  constructor(stage: Stage, id: string, project: string | null, scene: Scene, begins: number, pace: number) {
    const site = siteOf(scene);
    this.#stage = stage;
    this.#pace = pace;
    this.scene = scene;
    this.#next = 0;
    const now = Date.now();
    this.browser = {
      id,
      project,
      agent: 'claude-code',
      client: '',
      opened: now,
      used: now,
      use: 0,
      starting: true,
      title: '',
      url: 'about:blank',
      width: site.width,
      height: site.height,
      device: site.device ?? null,
      tabs: 1,
      profile: null,
      doing: null,
      last: null,
    };
    if (begins > 0) this.#before(begins);
  }

  /** It has been at work for a while already. */
  #before(count: number): void {
    const acts = siteOf(this.scene).acts;
    let at = Date.now() - count * 9000;
    this.browser.opened = at;
    for (let done = 0; done < count; done++) {
      const act = acts[this.#next]!;
      at += 7000 + ((done * 37) % 30) * 120;
      this.#keep(act, at, act.ms);
    }
    this.browser.starting = false;
  }

  #keep(act: Act, at: number, took: number): void {
    const { step, then } = stepOf(this.scene, act, this.steps.length + 1, at, took);
    this.steps.push(step);
    this.scene = then;
    this.#next = (this.#next + 1) % siteOf(this.scene).acts.length;
    this.browser = { ...this.browser, ...pageOf(then), used: at + took, use: this.browser.use * 2 ** ((this.browser.used - at - took) / 600_000) + 1, doing: null, last: step };
  }

  start(): void {
    if (this.browser.starting) {
      this.#in(1800, () => {
        this.browser = { ...this.browser, starting: false };
        this.#stage.changed(this);
        this.#act();
      });
    } else this.#in(300 + this.#pace * 900, () => this.#act());
    const ticks = siteOf(this.scene).ticks;
    if (ticks) this.#every(ticks);
  }

  stop(): void {
    for (const timer of this.#timers) clearTimeout(timer);
    this.#timers.clear();
  }

  #every(ticks: number): void {
    this.#in(ticks, () => {
      this.tick++;
      if (this.scene.view === 'day') this.#stage.drew(this);
      this.#every(ticks);
    });
  }

  #act(): void {
    const act = siteOf(this.scene).acts[this.#next]!;
    const since = Date.now();
    const box = act.on ? spotOf(this.scene, act.on) : null;
    if (box) this.#stage.points({ type: 'pointer', id: this.browser.id, x: box[0] + box[2] * 0.5, y: box[1] + box[3] * 0.5, box, tool: act.tool });
    this.browser = { ...this.browser, doing: { tool: act.tool, text: wordsOf(this.scene, act), since } };
    this.#stage.changed(this);
    this.#in(act.ms, () => {
      const view = this.scene.view;
      this.#keep(act, since, Date.now() - since);
      this.#stage.changed(this);
      if (this.scene.view !== view) this.#stage.drew(this);
      // Agents think longer than they act; after a round this one is quiet for a while.
      const rests = this.#next === 0 ? 9000 : 700;
      this.#in(rests + ((this.steps.length * 7919) % 100) * 22 * (1 + this.#pace), () => this.#act());
    });
  }

  #in(milliseconds: number, then: () => void): void {
    const timer = setTimeout(() => {
      this.#timers.delete(timer);
      then();
    }, milliseconds);
    this.#timers.add(timer);
  }
}
