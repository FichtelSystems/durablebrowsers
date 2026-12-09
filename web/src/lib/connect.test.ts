import { describe, expect, it } from 'vitest';
import { canSetUp, checkText, claudeText, daemonBase, daemonPort, flows, replaceTarget, sshCommands, stateOf, stepLabel, wslText } from './connect';
import type { ConnectTarget } from './types';

const base: ConnectTarget = {
  id: 'windows',
  kind: 'windows',
  name: 'Windows',
  probed: true,
  claude: { found: true, path: 'C:\\claude.exe', version: '2.1.4' },
  setup: { state: 'none', keyId: '', keyName: '', workspace: '', keyAlive: false, keyFile: '', skill: false, command: '' },
  problem: '',
  label: 'claude-code',
};

describe('what a target shows', () => {
  it('names Claude and its version, or that it is missing, or that nothing was looked at', () => {
    expect(claudeText(base)).toBe('Claude Code 2.1.4');
    expect(claudeText({ ...base, claude: { found: false, path: '', version: '' } })).toBe('Claude Code is not installed here');
    expect(claudeText({ ...base, probed: false, claude: null })).toBe('Not looked at yet');
  });

  it('says the networking mode and interop of a distro', () => {
    expect(wslText({ ...base, wsl: { networking: 'mirrored', interop: true } })).toBe('networking mirrored, Windows programs allowed');
    expect(wslText({ ...base, wsl: { networking: '', interop: false } })).toBe('networking unknown, Windows programs off');
    expect(wslText(base)).toBe('');
  });

  it('tells the five states apart', () => {
    expect(stateOf({ ...base, probed: false, running: false, claude: null, setup: null }).kind).toBe('unprobed');
    expect(stateOf({ ...base, problem: 'interop is off: enable it' })).toMatchObject({ kind: 'problem', detail: 'interop is off: enable it' });
    expect(stateOf({ ...base, claude: { found: false, path: '', version: '' } }).kind).toBe('noclaude');
    expect(stateOf(base)).toMatchObject({ kind: 'none', word: 'Not set up' });
    expect(stateOf({ ...base, setup: { ...base.setup!, state: 'other', command: 'x mcp' } })).toMatchObject({ kind: 'other', word: 'Set up by hand' });
    const ours = stateOf({ ...base, setup: { ...base.setup!, state: 'ours', keyName: 'Claude Code on Windows', keyAlive: true, skill: true } });
    expect(ours).toMatchObject({ kind: 'ours', word: 'Set up', detail: 'key "Claude Code on Windows", skill installed' });
    expect(stateOf({ ...base, setup: { ...base.setup!, state: 'ours', keyName: 'k', keyAlive: false } }).detail).toContain('no longer valid');
  });

  it('offers the setup only where it can run', () => {
    expect(canSetUp(base)).toBe(true);
    expect(canSetUp({ ...base, problem: 'x' })).toBe(false);
    expect(canSetUp({ ...base, probed: false, claude: null })).toBe(false);
    expect(canSetUp({ ...base, claude: { found: false, path: '', version: '' } })).toBe(false);
  });
});

describe('answers', () => {
  it('words a check', () => {
    expect(checkText({ ok: true, tools: 24, ms: 380, detail: '' })).toBe('24 tools, in 380 ms');
    expect(checkText({ ok: false, tools: 0, ms: 0, detail: 'timed out' })).toBe('Failed: timed out');
  });

  it('names a step and keeps an unknown one', () => {
    expect(stepLabel({ name: 'claude', ok: false, detail: '' })).toBe('Claude Code');
    expect(stepLabel({ name: 'other', ok: true, detail: '' })).toBe('other');
  });

  it('replaces a target by its id, or adds it', () => {
    const w = { ...base, id: 'wsl:Ubuntu' };
    expect(replaceTarget([base, w], { ...w, probed: false }).map((t) => t.probed)).toEqual([true, false]);
    expect(replaceTarget([base], w)).toHaveLength(2);
  });
});

describe('the flows and the SSH lines', () => {
  it('lists four flows, Claude Code first', () => {
    expect(flows.map((f) => f.value)).toEqual(['claude', 'ssh', 'http', 'app']);
  });

  it('forwards the daemon port, writes a private key file and adds the bridge with --url, never the key', () => {
    const c = sshCommands({ origin: 'http://127.0.0.1:4331', label: 'claude-code' });
    expect(c.forward).toBe('ssh -R 4331:127.0.0.1:4331 user@host');
    expect(c.file).toContain('umask 077');
    expect(c.add).toContain('--url http://127.0.0.1:4331');
    expect(c.add).toContain('--client claude-code');
    expect(c.add).not.toMatch(/dbk_/);
    expect(daemonPort('nonsense')).toBe('4330');
  });

  it('builds the addresses clients keep from the loopback address and the port, not from the origin of one start', () => {
    expect(daemonBase('http://0123456789abcdef0123456789abcdef.localhost:4331')).toBe('http://127.0.0.1:4331');
    expect(daemonBase('http://127.0.0.1:4330')).toBe('http://127.0.0.1:4330');
    expect(daemonBase('http://a.localhost')).toBe('http://127.0.0.1:4330');
    expect(daemonBase('nonsense')).toBe('http://127.0.0.1:4330');
    const c = sshCommands({ origin: daemonBase('http://0123456789abcdef0123456789abcdef.localhost:4331'), label: 'claude-code' });
    expect(c.add).toContain('--url http://127.0.0.1:4331');
    expect(c.add).not.toContain('localhost');
  });
});
