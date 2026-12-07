import { describe, expect, it } from 'vitest';
import { clientLabel, mcpUrl, pasteLines } from './paste';

const SECRET = 'dbk_abc123_0123456789abcdef0123456789abcdef';
const lines = pasteLines({ origin: 'http://127.0.0.1:4331', name: 'my agent!', secret: SECRET });
const line = (label: string) => lines.find((l) => l.label === label)!.text;

describe('the lines to paste', () => {
  it('labels the client with what a shell and a path take, and puts it in the path', () => {
    expect(clientLabel('my agent!')).toBe('myagent');
    expect(clientLabel('???')).toBe('claude-code');
    expect(mcpUrl('http://127.0.0.1:4331/', 'myagent')).toBe('http://127.0.0.1:4331/mcp/c/myagent');
  });

  it('gives Claude Code the add line: HTTP, the key as a bearer, the client and the project as headers', () => {
    expect(line('Claude Code (HTTP)')).toBe(
      `claude mcp add --transport http durablebrowsers http://127.0.0.1:4331/mcp/c/myagent --header "Authorization: Bearer ${SECRET}" --header "Durable-Client: myagent" --header "Durable-Project: $PWD"`,
    );
  });

  it('gives .mcp.json an http entry that names the key by a variable, not by its secret', () => {
    const text = line('.mcp.json');
    expect(JSON.parse(text)).toEqual({
      mcpServers: {
        durablebrowsers: {
          type: 'http',
          url: 'http://127.0.0.1:4331/mcp/c/myagent',
          headers: { Authorization: 'Bearer ${DURABLEBROWSERS_KEY}', 'Durable-Client': 'myagent', 'Durable-Project': '${PWD:-}' },
        },
      },
    });
    expect(text).not.toContain(SECRET);
  });

  it('gives Cursor a url entry with its own variable syntax', () => {
    const text = line('Cursor');
    expect(JSON.parse(text)).toEqual({
      mcpServers: {
        durablebrowsers: {
          url: 'http://127.0.0.1:4331/mcp/c/myagent',
          headers: { Authorization: 'Bearer ${env:DURABLEBROWSERS_KEY}', 'Durable-Client': 'myagent', 'Durable-Project': '${workspaceFolder}' },
        },
      },
    });
    expect(text).not.toContain(SECRET);
  });

  it('gives the stdio bridge a key file and never the key in an argument', () => {
    expect(lines[0].label).toBe('Claude Code');
    expect(line('Claude Code')).toBe(
      'claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<a file that holds the key> -- durablebrowsers mcp --client myagent',
    );
    const json = JSON.parse(line('stdio (mcp.json)'));
    expect(json.mcpServers.durablebrowsers).toEqual({
      command: 'durablebrowsers',
      args: ['mcp', '--client', 'myagent'],
      env: { DURABLEBROWSERS_KEY_FILE: '<a file that holds the key>' },
    });
    for (const l of lines.filter((l) => l.label === 'Claude Code' || l.label.startsWith('stdio'))) expect(l.text).not.toContain(SECRET);
  });

  it('puts the secret only in the HTTP line: the bridge reads it from a file', () => {
    expect(lines.filter((l) => l.text.includes(SECRET)).map((l) => l.label)).toEqual(['Claude Code (HTTP)']);
  });
});
