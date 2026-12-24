import { createContext } from 'svelte';
import type { Daemon } from './daemon/daemon.svelte.ts';

export const [useDaemon, setDaemon] = createContext<Daemon>();
