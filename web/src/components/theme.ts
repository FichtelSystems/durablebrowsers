// Only the choice is stored, never anything else.
export type Theme = 'dark' | 'light';

const keyName = 'theme';

export function readTheme(store: Pick<Storage, 'getItem'>): Theme {
  try {
    return store.getItem(keyName) === 'light' ? 'light' : 'dark';
  } catch {
    return 'dark';
  }
}

export function saveTheme(store: Pick<Storage, 'setItem'>, theme: Theme): void {
  try {
    store.setItem(keyName, theme);
  } catch {
  }
}

export function applyTheme(root: HTMLElement, theme: Theme): void {
  if (theme === 'light') root.setAttribute('data-theme', 'light');
  else root.removeAttribute('data-theme');
}
