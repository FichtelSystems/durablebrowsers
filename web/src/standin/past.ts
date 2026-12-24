import type { Past, Project, Step } from '../daemon/types.ts';
import { stepOf } from './actor.ts';
import { dice } from './pen.ts';
import { FORMER, PROJECTS } from './projects.ts';
import { pageOf, siteOf, SITES, type Scene, type SiteName } from './sites/index.ts';

const DAY = 86_400_000;
const NAMES = Object.keys(SITES) as SiteName[];

export interface Kept {
  session: Past;
  steps: Step[];
}

/** Three weeks of sessions, the newest first; weekends are quiet. */
export function threeWeeks(now: number): Kept[] {
  const roll = dice(2026);
  const all: Kept[] = [];
  const projects: Project[] = [...PROJECTS, ...PROJECTS, ...FORMER];
  for (let back = 0; back < 21; back++) {
    const midnight = new Date(now - back * DAY).setHours(0, 0, 0, 0);
    const weekend = [0, 6].includes(new Date(midnight).getDay());
    const count = weekend ? Math.floor(roll() * 3) : 7 + Math.floor(roll() * 9);
    for (let at = 0; at < count; at++) {
      const opened = midnight + (8 + roll() * 10.5) * 3_600_000;
      const project = projects[Math.floor(roll() * projects.length)]!;
      const kept = session(all.length, opened, project, roll);
      if (kept.session.used < now - 120_000) all.push(kept);
    }
  }
  return all.sort((a, b) => b.session.opened - a.session.opened);
}

function session(number: number, opened: number, project: Project, roll: () => number): Kept {
  let scene: Scene = { site: NAMES[Math.floor(roll() * NAMES.length)]!, look: Math.floor(roll() * 3), view: '' };
  scene.view = Object.keys(siteOf(scene).views)[0]!;
  const acts = siteOf(scene).acts;
  const length = roll() < 0.06 ? 160 : 3 + Math.floor(roll() * roll() * 40);
  const clean = roll() < 0.55;
  const steps: Step[] = [];
  let at = opened + 1500;
  for (let n = 1; n <= length; n++) {
    const plan = acts[(n - 1) % acts.length]!;
    const act = clean && plan.error ? { ...plan, error: undefined, ms: 900 } : plan;
    const took = Math.round(act.ms * (0.6 + roll() * 0.8));
    const { step, then } = stepOf(scene, act, n, at, took);
    steps.push(step);
    scene = then;
    at += took + 1500 + roll() * 14_000;
  }
  const id = `s_${(number * 7919 + 46656 * 20).toString(36).padStart(6, 'k')}`;
  return { session: pastOf(id, project.id, 'closed', opened, scene, steps), steps };
}

export function pastOf(id: string, project: string | null, state: Past['state'], opened: number, scene: Scene, steps: Step[]): Past {
  const last = steps.at(-1);
  const picture = steps.findLast((step) => step.after)?.after ?? null;
  return {
    id,
    project,
    agent: 'claude-code',
    client: '',
    state,
    opened,
    used: last ? last.at + last.took : opened,
    ...pageOf(scene),
    sites: [...new Set(steps.map((step) => new URL(step.url).host))].slice(0, 5),
    profile: null,
    steps: steps.length,
    failed: steps.filter((step) => step.error).length,
    picture,
  };
}
