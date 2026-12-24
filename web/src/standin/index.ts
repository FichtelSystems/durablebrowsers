import type { Fetch } from '../daemon/client.ts';
import type { Dial } from '../daemon/socket.ts';
import type { Agent, Update } from '../daemon/types.ts';
import type { Shell } from '../daemon/window.ts';
import { PlayedDaemon } from './daemon.ts';

const wait = (milliseconds: number) => new Promise<void>((done) => setTimeout(done, milliseconds));

/**
 * A daemon and a window that are played, for `npm run dev`. The address chooses the situation:
 *   ?browsers=0|1|30   so many, none comes or goes
 *   ?daemon=away       ends after three seconds and does not come back
 *   ?daemon=never      does not answer from the start
 *   ?still             nobody acts and no page changes
 */
export function standIn(): { shell: Shell; dial: Dial; fetch: Fetch } {
  const asked = new URLSearchParams(location.search);
  const browsers = asked.get('browsers');
  const away = asked.get('daemon');
  const daemon = new PlayedDaemon(browsers === null ? 14 : Number(browsers), browsers === null && !asked.has('still'), asked.has('still'));
  let gone = away === 'never';
  if (away === 'away')
    setTimeout(() => {
      gone = true;
      daemon.hangUp();
    }, 3000);

  let update: Update | null = null;
  let changed: (update: Update | null) => void = () => {};
  const tell = (next: Update | null) => changed((update = next));
  if (!asked.has('still')) setTimeout(() => tell({ version: '2.0.1', state: 'ready', said: '' }), 20_000);

  const agents: Agent[] = [
    { where: 'windows', name: 'Claude Code on Windows', state: 'connected', said: 'Asked for a browser 12 minutes ago' },
    { where: 'wsl:Ubuntu', name: 'Claude Code in Ubuntu', state: 'missing', said: 'Not connected yet' },
    { where: 'wsl:Debian', name: 'Claude Code in Debian', state: 'broken', said: 'Its line names a program that is gone' },
  ];

  const shell: Shell = {
    async daemon() {
      while (gone) await wait(300);
      return { url: 'http://played.example', token: 'dbv_played' };
    },
    agents: async () => agents.map((agent) => ({ ...agent })),
    async connect(where) {
      await wait(1400);
      const agent = agents.find((one) => one.where === where)!;
      Object.assign(agent, { state: 'connected', said: 'Connected. New conversations have a browser' } satisfies Partial<Agent>);
      return { ...agent };
    },
    update: async () => update,
    async install() {
      await wait(900);
      gone = true;
      daemon.hangUp();
      await wait(3500);
      daemon.version = '2.0.1';
      gone = false;
      tell(null);
    },
    onUpdate: (hears) => (changed = hears),
  };
  return { shell, dial: () => daemon.dial(), fetch: (url) => daemon.fetch(url) };
}
