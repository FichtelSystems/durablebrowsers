import '@fichtelsystems/ui/tokens.css';
import '@fichtelsystems/ui/base.css';
import '@fichtelsystems/ui/themes/graphite.theme.css';
import './app.css';
import { STYLES, styleAttributes } from '@fichtelsystems/ui/shared/theme';
import { mount } from 'svelte';
import App from './App.svelte';
import type { Fetch } from './daemon/client.ts';
import { Daemon } from './daemon/daemon.svelte.ts';
import type { Dial, Wire } from './daemon/socket.ts';
import { fixedShell, tauriShell, windowInternals, type Shell } from './daemon/window.ts';

for (const [name, value] of Object.entries(styleAttributes(STYLES.pixel))) if (value) document.documentElement.setAttribute(name, value);

const dial: Dial = (url, protocols) => new WebSocket(url, protocols) as unknown as Wire;
const reach: Fetch = (url, init) => fetch(url, init);

async function around(): Promise<{ shell: Shell; dial: Dial; fetch: Fetch }> {
  const internals = windowInternals();
  if (internals) return { shell: tauriShell(internals), dial, fetch: reach };
  if (import.meta.env.DEV) {
    const { VITE_DAEMON, VITE_VIEW_TOKEN } = import.meta.env as Record<string, string | undefined>;
    if (VITE_DAEMON) return { shell: fixedShell({ url: VITE_DAEMON, token: VITE_VIEW_TOKEN ?? '' }), dial, fetch: reach };
    return (await import('./standin/index.ts')).standIn();
  }
  throw new Error('This page belongs into the window of durablebrowsers.');
}

const { shell, dial: call, fetch: get } = await around();
const daemon = new Daemon(shell, call, get);
daemon.start();
mount(App, { target: document.getElementById('app')!, props: { daemon } });
