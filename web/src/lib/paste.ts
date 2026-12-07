
export interface PasteLine {
  label: string;
  text: string;
  note?: string;
}

/* The environment variable that holds the key for the files that name no secret. */
export const KEY_ENV = 'DURABLEBROWSERS_KEY';

export function clientLabel(name: string): string {
  return name.replace(/[^A-Za-z0-9._-]/g, '') || 'claude-code';
}

export function mcpUrl(origin: string, label: string): string {
  return `${origin.replace(/\/+$/, '')}/mcp/c/${label}`;
}

/* The lines for a workspace key's secret, one per client. */
export function pasteLines(o: { origin: string; name: string; secret: string }): PasteLine[] {
  const label = clientLabel(o.name);
  const url = mcpUrl(o.origin, label);
  const json = (v: unknown) => JSON.stringify(v, null, 2);
  return [
    {
      label: 'Claude Code',
      text: `claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<a file that holds the key> -- durablebrowsers mcp --client ${label}`,
      note: 'Every folder: the bridge sends the working directory as the project on its own, and starts the daemon when none runs. The page cannot write the file: save the key above into a new file only you can read, or make the key in a terminal with `durablebrowsers key create --name NAME --key-file FILE`, which writes the file and shows no key.',
    },
    {
      label: 'Claude Code (HTTP)',
      text: `claude mcp add --transport http durablebrowsers ${url} --header "Authorization: Bearer ${o.secret}" --header "Durable-Client: ${label}" --header "Durable-Project: $PWD"`,
      note: 'For a client that cannot run a program. Run it in the project. Windows cmd does not expand $PWD: put the project folder there.',
    },
    {
      label: '.mcp.json',
      text: json({
        mcpServers: {
          durablebrowsers: {
            type: 'http',
            url,
            headers: { Authorization: `Bearer \${${KEY_ENV}}`, 'Durable-Client': label, 'Durable-Project': '${PWD:-}' },
          },
        },
      }),
      note: `Set ${KEY_ENV} to the key; the file names no secret, so it may be committed.`,
    },
    {
      label: 'Cursor',
      text: json({
        mcpServers: {
          durablebrowsers: {
            url,
            headers: { Authorization: `Bearer \${env:${KEY_ENV}}`, 'Durable-Client': label, 'Durable-Project': '${workspaceFolder}' },
          },
        },
      }),
      note: `In .cursor/mcp.json or ~/.cursor/mcp.json. Set ${KEY_ENV} to the key.`,
    },
    {
      label: 'stdio (mcp.json)',
      text: json({
        mcpServers: {
          durablebrowsers: {
            command: 'durablebrowsers',
            args: ['mcp', '--client', label],
            env: { DURABLEBROWSERS_KEY_FILE: '<a file that holds the key>' },
          },
        },
      }),
    },
  ];
}
