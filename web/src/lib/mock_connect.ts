import { ApiError, type Client } from './client';
import type { ConnectSetup, ConnectStep, ConnectTarget } from './types';

const none: ConnectSetup = { state: 'none', keyId: '', keyName: '', workspace: '', keyAlive: false, keyFile: '', skill: false, command: '' };
const found = { found: true, path: '/usr/local/bin/claude', version: '2.1.4' };
const wsl = (distro: string, rest: Partial<ConnectTarget> = {}): ConnectTarget => ({
  id: `wsl:${distro}`,
  kind: 'wsl',
  name: `WSL · ${distro}`,
  distro,
  running: true,
  probed: true,
  claude: found,
  wsl: { networking: 'mirrored', interop: true },
  setup: none,
  problem: '',
  label: `claude-code-wsl-${distro.toLowerCase()}`,
  ...rest,
});

const ours = (name: string, file: string, rest: Partial<ConnectSetup> = {}): ConnectSetup => ({
  state: 'ours',
  keyId: 'k_ab12cd',
  keyName: name,
  workspace: 'ws_demo',
  keyAlive: true,
  keyFile: file,
  skill: true,
  command: `durablebrowsers mcp --client ${name}`,
  ...rest,
});

const fixtures = (): ConnectTarget[] => [
  {
    id: 'windows',
    kind: 'windows',
    name: 'Windows',
    probed: true,
    claude: { found: true, path: 'C:\\Users\\me\\.local\\bin\\claude.exe', version: '2.1.4' },
    setup: ours('Claude Code on Windows', 'C:\\Users\\me\\AppData\\Local\\durablebrowsers\\clients\\claude-code.key'),
    problem: '',
    label: 'claude-code',
  },
  wsl('Ubuntu', { defaultDistro: true }),
  wsl('Debian', { running: false, probed: false, claude: null, wsl: null, setup: null }),
  wsl('Alpine', {
    wsl: { networking: 'nat', interop: false },
    claude: null,
    setup: null,
    problem: 'Windows interop is off in this distro, so the bridge cannot run. Add "[interop] enabled=true" to /etc/wsl.conf, run "wsl --shutdown", and look again.',
  }),
  wsl('Fedora', { claude: { found: false, path: '', version: '' } }),
  wsl('Arch', { wsl: { networking: 'virtioproxy', interop: true } }),
  wsl('Mint', { setup: ours('Claude Code in WSL (Mint)', 'C:\\Users\\me\\AppData\\Local\\durablebrowsers\\clients\\claude-code-wsl-mint.key', { keyAlive: false, skill: false }) }),
  wsl('Nix', { setup: { ...none, state: 'other', command: 'npx durablebrowsers-mcp --port 4330' } }),
];

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
const keyLine = (t: ConnectTarget) => `claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=C:\\Users\\me\\AppData\\Local\\durablebrowsers\\clients\\${t.label}.key -- durablebrowsers mcp --client ${t.label}`;

export function mockConnect(): Pick<Client, 'connect' | 'connectProbe' | 'connectSetup' | 'connectCheck' | 'connectKey' | 'connectRemove'> {
  let targets = fixtures();
  const find = (id: string) => {
    const t = targets.find((x) => x.id === id);
    if (!t) throw new ApiError(404, 'no_target', `unknown target ${id}`);
    return t;
  };
  const put = (t: ConnectTarget) => (targets = targets.map((x) => (x.id === t.id ? t : x)));

  return {
    async connect() {
      await wait(250);
      return structuredClone(targets);
    },
    async connectProbe(id) {
      const t = find(id);
      await wait(900);
      const next = { ...t, running: true, probed: true, claude: found, wsl: { networking: 'mirrored', interop: true }, setup: none };
      put(next);
      return structuredClone(next);
    },
    async connectSetup(id, body) {
      const t = find(id);
      await wait(1400);
      const skill = body.skill !== false;
      const steps: ConnectStep[] = [
        { name: 'key', ok: true, detail: `key k_ab12cd in ${body.workspace}` },
        { name: 'key file', ok: true, detail: `clients\\${t.label}.key` },
      ];
      if (t.id === 'wsl:Arch') {
        steps.push({ name: 'claude', ok: false, detail: 'claude mcp add exited 1: unknown option --scope' });
        return { ok: false, steps, target: structuredClone(t), check: null };
      }
      steps.push({ name: 'claude', ok: true, detail: 'durablebrowsers added' });
      if (skill) steps.push({ name: 'skill', ok: true, detail: '~/.claude/skills/durablebrowsers' });
      steps.push({ name: 'check', ok: true, detail: 'initialize, tools/list' });
      const next = { ...t, setup: ours(`Claude Code in ${t.name}`, `clients\\${t.label}.key`, { workspace: body.workspace, skill }) };
      put(next);
      return { ok: true, steps, target: structuredClone(next), check: { ok: true, tools: body.tools === 'full' ? 38 : 24, ms: 412, detail: '' } };
    },
    async connectCheck(id) {
      const t = find(id);
      await wait(700);
      return t.setup?.keyAlive === false
        ? { ok: false, tools: 0, ms: 0, detail: 'the daemon refused the key: it is revoked' }
        : { ok: true, tools: 24, ms: 380, detail: '' };
    },
    async connectKey(id) {
      const t = find(id);
      await wait(500);
      return { keyId: 'k_ab12cd', keyFile: `clients\\${t.label}.key`, line: keyLine(t), steps: [{ name: 'key', ok: true, detail: '' }, { name: 'key file', ok: true, detail: '' }] };
    },
    async connectRemove(id) {
      const t = find(id);
      await wait(800);
      const next = { ...t, setup: none };
      put(next);
      return { ok: true, steps: [{ name: 'remove', ok: true, detail: '' }, { name: 'key', ok: true, detail: 'revoked' }], target: structuredClone(next) };
    },
  };
}
