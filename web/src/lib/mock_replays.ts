import { ApiError, type Client } from './client';
import type { Locator, Replay, ReplayShot, StepBox } from './types';

const minute = 60_000;
const day = 24 * 60 * minute;
const W = 640;
const H = 400;

const loc = (role: string, name: string, nth = 1, of = 1): Locator => ({ v: 1, role, name, nth, of });

type Plan = { tool: string; args: string; line?: string; locator?: Locator; box?: StepBox; url: string; clip?: number; failed?: boolean; held?: boolean; scene: string };

const SHOP = 'https://shop.example';
const PLAN: Plan[] = [
  { tool: 'browser_navigate', args: 'url=https://shop.example', url: `${SHOP}/`, scene: 'Home' },
  { tool: 'browser_click', args: 'ref=e3', line: 'link "Shoes" [ref=e3]', locator: loc('link', 'Shoes'), box: { x: 210, y: 70, width: 60, height: 22 }, url: `${SHOP}/shoes`, clip: 4, scene: 'Shoes' },
  { tool: 'browser_type', args: 'ref=e5 text=••••', line: 'searchbox "Search" [ref=e5]', locator: loc('searchbox', 'Search'), box: { x: 400, y: 66, width: 190, height: 30 }, url: `${SHOP}/shoes`, scene: 'Shoes' },
  { tool: 'browser_press', args: 'key=Enter', url: `${SHOP}/shoes?q=••••`, scene: 'Results' },
  { tool: 'browser_click', args: 'ref=e11', line: 'link "Trail runner" [ref=e11]', locator: loc('link', 'Trail runner', 2, 6), box: { x: 60, y: 150, width: 160, height: 110 }, url: `${SHOP}/p/trail-runner`, scene: 'Product' },
  { tool: 'browser_select', args: 'ref=e14 values=••••', line: 'combobox "Size" [ref=e14]', locator: loc('combobox', 'Size'), box: { x: 360, y: 190, width: 120, height: 28 }, url: `${SHOP}/p/trail-runner`, scene: 'Product' },
  { tool: 'browser_click', args: 'ref=e16', line: 'button "Add to basket" [ref=e16]', locator: loc('button', 'Add to basket'), box: { x: 360, y: 250, width: 150, height: 34 }, url: `${SHOP}/p/trail-runner`, clip: 3, scene: 'Product' },
  { tool: 'browser_click', args: 'ref=e2', line: 'link "Basket (1)" [ref=e2]', locator: loc('link', 'Basket (1)'), box: { x: 540, y: 20, width: 80, height: 22 }, url: `${SHOP}/basket`, scene: 'Basket' },
  { tool: 'browser_scroll', args: 'dy=••••', url: `${SHOP}/basket`, scene: 'Basket' },
  { tool: 'browser_click', args: 'ref=e9', line: 'button "Checkout" [ref=e9]', locator: loc('button', 'Checkout'), box: { x: 440, y: 300, width: 150, height: 36 }, url: `${SHOP}/login?next=••••`, scene: 'Sign in' },
  { tool: 'browser_type', args: 'ref=e4 text=••••', line: 'textbox "Email" [ref=e4]', locator: loc('textbox', 'Email'), box: { x: 180, y: 130, width: 280, height: 32 }, url: `${SHOP}/login?next=••••`, scene: 'Sign in' },
  { tool: 'browser_fill_secret', args: 'ref=e5 secret=shop', line: 'textbox "Password" [ref=e5]', locator: loc('textbox', 'Password'), box: { x: 180, y: 180, width: 280, height: 32 }, url: `${SHOP}/login?next=••••`, scene: 'Sign in', held: true },
  { tool: 'browser_click', args: 'ref=e6', line: 'button "Sign in" [ref=e6]', locator: loc('button', 'Sign in'), box: { x: 180, y: 232, width: 100, height: 34 }, url: `${SHOP}/checkout`, scene: 'Checkout', held: true },
  { tool: 'browser_click', args: 'ref=e8', line: 'radio "Standard delivery" [ref=e8]', locator: loc('radio', 'Standard delivery'), box: { x: 80, y: 150, width: 220, height: 24 }, url: `${SHOP}/checkout`, scene: 'Checkout' },
  { tool: 'browser_click', args: 'ref=e12', line: 'checkbox "Gift wrap" [ref=e12]', locator: loc('checkbox', 'Gift wrap'), box: { x: 80, y: 190, width: 150, height: 24 }, url: `${SHOP}/checkout`, scene: 'Checkout' },
  { tool: 'browser_hover', args: 'ref=e13', line: 'button "Pay now" [ref=e13]', locator: loc('button', 'Pay now'), box: { x: 400, y: 300, width: 160, height: 40 }, url: `${SHOP}/checkout`, scene: 'Checkout' },
  { tool: 'browser_click', args: 'ref=e13', line: 'button "Pay now" [ref=e13]', locator: loc('button', 'Pay now'), box: { x: 400, y: 300, width: 160, height: 40 }, url: `${SHOP}/pay`, clip: 5, failed: true, scene: 'Payment' },
  { tool: 'browser_dialog', args: 'accept=true', url: `${SHOP}/pay`, scene: 'Payment' },
  { tool: 'browser_click', args: 'ref=e21', line: 'button "Try again" [ref=e21]', locator: loc('button', 'Try again'), box: { x: 250, y: 220, width: 130, height: 34 }, url: `${SHOP}/thanks`, scene: 'Thanks' },
  { tool: 'browser_navigate', args: 'url=https://shop.example', url: `${SHOP}/orders`, scene: 'Orders' },
];

const pad = (n: number, w = 4) => String(n).padStart(w, '0');

function drawing(session: string, name: string, plan: Plan[]): string {
  const m = /^(\d+)-(b|a|c(\d+))\.jpg$/.exec(name);
  const n = m ? Number(m[1]) : 1;
  const p = plan[Math.min(Math.max(n - 1, 0), plan.length - 1)];
  const phase = m?.[2] ?? 'a';
  const prev = plan[Math.max(n - 2, 0)];
  const showing = phase === 'b' ? prev : p;
  const frame = m?.[3] ? Number(m[3]) : 0;
  const slide = phase.startsWith('c') ? Math.max(0, 1 - frame / ((p.clip ?? 1) + 1)) * 160 : 0;
  const hue = (plan.indexOf(showing) * 37) % 360;
  const e = (s: string) => s.replace(/[<>&"]/g, '');
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${W}" height="${H}" viewBox="0 0 ${W} ${H}">
<rect width="${W}" height="${H}" fill="#f6f7f9"/>
<rect width="${W}" height="48" fill="hsl(${hue} 45% 32%)"/>
<text x="20" y="30" font-family="sans-serif" font-size="18" fill="#fff">${e(showing.scene)}</text>
<text x="${W - 20}" y="30" font-family="sans-serif" font-size="12" fill="#fff" text-anchor="end">${e(showing.url.replace(/^https?:\/\//, ''))}</text>
<g transform="translate(${slide} 0)">
<rect x="40" y="90" width="${W - 80}" height="${H - 140}" rx="8" fill="#fff" stroke="#d5d9e0"/>
${Array.from({ length: 5 }, (_, i) => `<rect x="60" y="${110 + i * 44}" width="${160 + ((plan.indexOf(showing) * 53 + i * 71) % 280)}" height="14" rx="3" fill="hsl(${hue} 20% ${78 + (i % 2) * 6}%)"/>`).join('\n')}
</g>
<text x="20" y="${H - 14}" font-family="monospace" font-size="11" fill="#6b7280">${e(session)} · ${e(name)}</text>
</svg>`;
}

export function mockReplays(workspace: string, base: Pick<Client, 'replaySteps'>): Pick<Client, 'replay' | 'replays' | 'patchReplay' | 'deleteReplay' | 'exportReplay' | 'importReplay' | 'replayPicture'> {
  const now = Date.now();
  const at0 = now - 40 * minute;
  const addr = (session: string, name: string) => `/api/v1/sessions/${session}/replay/pictures/${name}`;

  const shop = (session: string): ReplayShot[] => {
    return PLAN.map((p, i) => {
      const n = i + 1;
      const held = !!p.held;
      const before = held && p.tool !== 'browser_fill_secret' ? '' : `${pad(n)}-b.jpg`;
      const after = held ? '' : `${pad(n)}-a.jpg`;
      return {
        n,
        tool: p.tool,
        args: p.args,
        tab: '',
        elements: p.locator ? [{ ref: p.args.match(/ref=(\w+)/)?.[1] ?? 'e1', line: p.line, locator: p.locator, ...(p.box ? { box: p.box } : {}) }] : [],
        urlBefore: i === 0 ? 'about:blank' : PLAN[i - 1].url,
        urlAfter: p.url,
        at: at0 + i * 9000,
        millis: 40 + ((i * 37) % 300),
        failed: !!p.failed,
        width: W,
        height: H,
        before: before ? addr(session, before) : '',
        after: after ? addr(session, after) : '',
        clip: Array.from({ length: p.clip ?? 0 }, (_, k) => addr(session, `${pad(n)}-c${pad(k + 1, 3)}.jpg`)),
        held: held ? 'pictures held: a secret is shown' : '',
      } satisfies ReplayShot;
    });
  };

  type Kept = { replay: Replay; steps: ReplayShot[]; more: boolean; plan?: Plan[] };
  const kept: Kept[] = [
    {
      replay: { session: 's_b7m2q4', workspace, startedAt: at0, lastAt: at0 + 19 * 9000, savedAt: 0, steps: PLAN.length, bytes: 1_840_000, name: '' },
      steps: shop('s_b7m2q4'),
      more: false,
    },
  ];
  const withoutPictures = async (): Promise<Kept> => {
    const { steps } = await base.replaySteps('s_k3f9a2');
    const shots: ReplayShot[] = steps.map((s) => ({ ...s, tab: '', millis: 30, width: W, height: H, before: '', after: '', clip: [], held: '' }));
    return {
      replay: { session: 's_k3f9a2', workspace, startedAt: shots[0].at, lastAt: shots.at(-1)!.at, savedAt: now - 2 * day, steps: shots.length, bytes: 0, name: 'sign in to GitLab' },
      steps: shots,
      more: false,
    };
  };
  let ready: Promise<void> | null = null;
  const load = () => (ready ??= withoutPictures().then((k) => void kept.push(k)));

  const find = async (session: string) => {
    await load();
    const k = kept.find((x) => x.replay.session === session);
    if (!k) throw new ApiError(404, 'not_found', 'this session has no replay');
    return k;
  };
  let serial = 0;

  return {
    async replay(session) {
      const k = await find(session);
      return structuredClone({ replay: k.replay, steps: k.steps, more: k.more });
    },
    async replays(ws) {
      await load();
      return structuredClone(kept.filter((k) => k.replay.workspace === ws).map((k) => k.replay).sort((a, b) => b.lastAt - a.lastAt));
    },
    async patchReplay(session, patch) {
      const k = await find(session);
      if (patch.name === undefined && patch.saved === undefined) throw new ApiError(400, 'bad_request', 'name, saved or both');
      if (patch.name !== undefined) {
        if ([...patch.name].length > 80 || patch.name !== patch.name.trim()) throw new ApiError(400, 'bad_field', 'name: up to 80 characters, no space at either end', 'name');
        k.replay.name = patch.name;
      }
      if (patch.saved !== undefined && patch.saved !== k.replay.savedAt > 0) k.replay.savedAt = patch.saved ? Date.now() : 0;
      return structuredClone(k.replay);
    },
    async deleteReplay(session) {
      const k = await find(session);
      kept.splice(kept.indexOf(k), 1);
    },
    async exportReplay(session) {
      const k = await find(session);
      return new Blob([JSON.stringify({ mockReplay: true, replay: k.replay, steps: k.steps })], { type: 'application/zip' });
    },
    async importReplay(ws, file) {
      let got: { mockReplay?: boolean; replay: Replay; steps: ReplayShot[] };
      try {
        got = JSON.parse(await file.text());
      } catch {
        throw new ApiError(400, 'bad_file', 'not a replay file: not a ZIP archive');
      }
      if (!got.mockReplay) throw new ApiError(400, 'bad_file', 'not a replay file: the file has no replay.json');
      const session = `r_mock${String(++serial).padStart(4, '0')}`;
      const fix = (a: string) => (a ? a.replace(/\/sessions\/[\w-]+\//, `/sessions/${session}/`) : a);
      const steps = got.steps.map((s) => ({ ...s, before: fix(s.before), after: fix(s.after), clip: s.clip.map(fix) }));
      const replay: Replay = { ...got.replay, session, workspace: ws, savedAt: Date.now() };
      kept.push({ replay, steps, more: false });
      return structuredClone(replay);
    },
    async replayPicture(address) {
      const m = /^\/api\/v1\/sessions\/([\w-]+)\/replay\/pictures\/([\w.-]+)$/.exec(address);
      if (!m) throw new ApiError(400, 'bad_request', 'not the address of a replay picture');
      await find(m[1]);
      return new Blob([drawing(m[1], m[2], PLAN)], { type: 'image/svg+xml' });
    },
  };
}
