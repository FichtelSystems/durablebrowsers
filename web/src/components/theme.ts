// The choice is kept by the daemon (the page's settings), not by the page: its origin is new at every start.
export type Theme = 'dark' | 'light';

export const asTheme = (v: unknown): Theme => (v === 'light' ? 'light' : 'dark');

export function applyTheme(root: HTMLElement, theme: Theme): void {
  if (theme === 'light') root.setAttribute('data-theme', 'light');
  else root.removeAttribute('data-theme');
}
