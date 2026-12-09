import type { ConnectCheck, ConnectStep, ConnectTarget } from './types';

export type Flow = 'claude' | 'ssh' | 'http' | 'app';

export const flows: { value: Flow; label: string }[] = [
  { value: 'claude', label: 'Claude Code on this PC' },
  { value: 'ssh', label: 'Another machine (SSH)' },
  { value: 'http', label: 'Cursor and HTTP clients' },
  { value: 'app', label: 'An app' },
];

export const INSTALL_HINT = 'Install it from https://claude.com/claude-code, then look again.';

export type TargetState =
  | { kind: 'unprobed'; word: string; detail: string }
  | { kind: 'problem'; word: string; detail: string }
  | { kind: 'noclaude'; word: string; detail: string }
  | { kind: 'none' | 'ours' | 'other'; word: string; detail: string };

export function claudeText(t: ConnectTarget): string {
  if (!t.claude) return 'Not looked at yet';
  if (!t.claude.found) return 'Claude Code is not installed here';
  return t.claude.version ? `Claude Code ${t.claude.version}` : 'Claude Code found';
}

export function wslText(t: ConnectTarget): string {
  if (!t.wsl) return '';
  const net = t.wsl.networking ? `networking ${t.wsl.networking}` : 'networking unknown';
  return `${net}, Windows programs ${t.wsl.interop ? 'allowed' : 'off'}`;
}

export function stateOf(t: ConnectTarget): TargetState {
  if (!t.probed) return { kind: 'unprobed', word: t.running === false ? 'Stopped' : 'Not looked at', detail: 'Looking starts it.' };
  if (t.problem) return { kind: 'problem', word: 'Cannot be set up here', detail: t.problem };
  if (t.claude && !t.claude.found) return { kind: 'noclaude', word: 'No Claude Code', detail: INSTALL_HINT };
  const s = t.setup;
  if (!s || s.state === 'none') return { kind: 'none', word: 'Not set up', detail: '' };
  if (s.state === 'other') return { kind: 'other', word: 'Set up by hand', detail: s.command ? `Another line is set: ${s.command}` : 'A line this daemon did not write is set.' };
  const who = s.keyName ? `key "${s.keyName}"` : 'a key';
  const bits = [s.keyAlive ? who : `${who} (no longer valid)`];
  if (s.skill) bits.push('skill installed');
  return { kind: 'ours', word: 'Set up', detail: bits.join(', ') };
}

export const canSetUp = (t: ConnectTarget): boolean => t.probed && !t.problem && !!t.claude?.found;

export function checkText(c: ConnectCheck): string {
  return c.ok ? `${c.tools} tools, in ${c.ms} ms` : `Failed: ${c.detail || 'no answer'}`;
}

const stepNames: Record<string, string> = {
  // A setup and a removal share these: the step's detail says what was done.
  key: 'Key',
  'key file': 'Key file',
  claude: 'Claude Code',
  skill: 'Skill',
  check: 'Check',
  'old key': 'Old key',
  remove: 'Earlier line',
};

export const stepLabel = (s: ConnectStep): string => stepNames[s.name] ?? s.name;

export function replaceTarget(list: ConnectTarget[], t: ConnectTarget): ConnectTarget[] {
  return list.some((x) => x.id === t.id) ? list.map((x) => (x.id === t.id ? t : x)) : [...list, t];
}

export function daemonPort(origin: string): string {
  try {
    return new URL(origin).port || '4330';
  } catch {
    return '4330';
  }
}

/*
 The address clients of the daemon use: the loopback address and the daemon's port. The page's own origin
 is one start's (`<label>.localhost`), and a client set up with it breaks at the next start.
 */
export const daemonBase = (origin: string): string => `http://127.0.0.1:${daemonPort(origin)}`;

/* The three things to run for a machine that reaches this daemon over SSH. */
export function sshCommands(o: { origin: string; label: string; user?: string }): { forward: string; file: string; add: string } {
  const port = daemonPort(o.origin);
  return {
    forward: `ssh -R ${port}:127.0.0.1:${port} ${o.user ?? 'user@host'}`,
    file: '(umask 077; cat > ~/.durablebrowsers-key)',
    add: `claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=$HOME/.durablebrowsers-key -- durablebrowsers mcp --url http://127.0.0.1:${port} --client ${o.label}`,
  };
}
