import { describe, expect, it } from 'vitest';
import { matchCommands, moveSelection, toolArgs, toolFields, type Command } from './palette';

const cmd = (id: string, group: string, title: string, hint = ''): Command => ({ id, group, title, hint, run: () => {} });

const cmds = [
  cmd('overview', 'Go', 'Overview'),
  cmd('layout-4', 'Layout', 'Four panes'),
  cmd('ws-shop', 'Workspace', 'Switch to shop'),
  cmd('tool-nav', 'Tool', 'Go to an address', 'browser_navigate'),
  cmd('show-s1', 'Session', 'Show gitlab in the focused pane', 'git.example/dw/app'),
];

describe('the palette', () => {
  it('finds every command without a query', () => {
    expect(matchCommands(cmds, '  ')).toEqual(cmds);
  });

  it('finds by every word, in title, group and hint', () => {
    expect(matchCommands(cmds, 'navigate').map((c) => c.id)).toEqual(['tool-nav']);
    expect(matchCommands(cmds, 'tool address').map((c) => c.id)).toEqual(['tool-nav']);
    expect(matchCommands(cmds, 'git.example').map((c) => c.id)).toEqual(['show-s1']);
    expect(matchCommands(cmds, 'PANES').map((c) => c.id)).toEqual(['layout-4']);
    expect(matchCommands(cmds, 'shop nothing')).toEqual([]);
  });

  it('puts a title that starts with the query first', () => {
    expect(matchCommands(cmds, 'go').map((c) => c.id)).toEqual(['tool-nav', 'overview']);
    expect(matchCommands(cmds, 'pane').map((c) => c.id)).toEqual(['show-s1', 'layout-4']);
  });

  it('moves the selection around', () => {
    expect(moveSelection(3, 0, 1)).toBe(1);
    expect(moveSelection(3, 2, 1)).toBe(0);
    expect(moveSelection(3, 0, -1)).toBe(2);
    expect(moveSelection(0, 0, 1)).toBe(0);
  });
});

describe("a tool's fields", () => {
  const schema = {
    type: 'object',
    required: ['url'],
    properties: {
      url: { type: 'string', description: 'where to go' },
      timeout: { type: 'integer' },
      submit: { type: 'boolean' },
      keys: { type: 'array' },
    },
  };

  it('come from its schema', () => {
    expect(toolFields(schema)).toEqual([
      { name: 'url', kind: 'string', required: true, description: 'where to go' },
      { name: 'timeout', kind: 'number', required: false, description: '' },
      { name: 'submit', kind: 'boolean', required: false, description: '' },
      { name: 'keys', kind: 'json', required: false, description: '' },
    ]);
    expect(toolFields({ type: 'object' })).toEqual([]);
  });

  it('make the arguments', () => {
    const f = toolFields(schema);
    expect(toolArgs(f, { url: 'example.com', timeout: ' 5 ', submit: true, keys: '["a"]' })).toEqual({
      args: { url: 'example.com', timeout: 5, submit: true, keys: ['a'] },
    });
    expect(toolArgs(f, { url: 'x', timeout: '', submit: false })).toEqual({ args: { url: 'x' } });
  });

  it('say which one is wrong', () => {
    const f = toolFields(schema);
    expect(toolArgs(f, {})).toEqual({ error: 'url is needed' });
    expect(toolArgs(f, { url: 'x', timeout: 'soon' })).toEqual({ error: 'timeout is not a number' });
    expect(toolArgs(f, { url: 'x', keys: '[' })).toEqual({ error: 'keys is not JSON' });
  });
});
