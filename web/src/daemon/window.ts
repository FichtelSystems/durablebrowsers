import type { Access, Agent, Update } from './types.ts';

/** What the page asks of the window around it. */
export interface Shell {
  daemon(): Promise<Access>;
  agents(): Promise<Agent[]>;
  connect(where: string): Promise<Agent>;
  update(): Promise<Update | null>;
  install(): Promise<void>;
  onUpdate(changed: (update: Update | null) => void): void;
}

interface Internals {
  invoke<T>(command: string, args?: Record<string, unknown>): Promise<T>;
  transformCallback(callback: (value: unknown) => void): number;
}

/** The window's own commands. */
export function tauriShell(internals: Internals): Shell {
  return {
    daemon: () => internals.invoke('daemon'),
    agents: () => internals.invoke('agents'),
    connect: (where) => internals.invoke('connect', { where }),
    update: () => internals.invoke('update'),
    install: () => internals.invoke('install'),
    onUpdate(changed) {
      const handler = internals.transformCallback((event) => changed((event as { payload: Update | null }).payload));
      void internals.invoke('plugin:event|listen', { event: 'update', target: { kind: 'Any' }, handler });
    },
  };
}

/** A daemon named by the dev server's environment, without a window around the page. */
export function fixedShell(access: Access): Shell {
  return {
    daemon: async () => access,
    agents: async () => [],
    connect: () => Promise.reject(new Error('no window')),
    update: async () => null,
    install: async () => {},
    onUpdate() {},
  };
}

export function windowInternals(): Internals | undefined {
  return (globalThis as { __TAURI_INTERNALS__?: Internals }).__TAURI_INTERNALS__;
}
