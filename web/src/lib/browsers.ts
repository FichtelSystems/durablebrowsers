import type { BrowserBuild, Browsers, Profile, SessionBrowser } from './types';

/* What a session runs on: "Chrome 158.0.8127.108", "Chrome for Testing 131.0.6778.85 · pinned"; '' when it is not live. */
export function sessionBrowserText(b: SessionBrowser | null | undefined): string {
  if (!b) return '';
  return `${b.name} ${b.version}${b.pinned ? ' · pinned' : ''}`;
}

/* The build a profile is pinned to, '' for the installed Chrome. */
export const pinOf = (p: Profile): string => p.settings?.browser ?? '';

/* What a profile runs on, as its row says it: the installed Chrome (with its name and version when known) or a pinned build. */
export function runsOn(p: Profile, browsers: Browsers | null): string {
  const pin = pinOf(p);
  if (pin) return `Chrome for Testing ${pin}`;
  if (p.mode === 'light') return 'Installed Chrome (light profiles run in the shared browser)';
  const i = browsers?.installed;
  return i ? `Installed ${i.name} ${i.version}` : 'Installed Chrome';
}

/* A full profile may be pinned to the installed Chrome (value '') or an installed build. */
export function pinChoices(builds: BrowserBuild[], p: Profile): { value: string; label: string }[] {
  const pin = pinOf(p);
  const list = [{ value: '', label: 'Installed Chrome' }, ...builds.map((b) => ({ value: b.version, label: `Chrome for Testing ${b.version}` }))];
  // A pin whose build is gone is still shown, so the select never claims another browser.
  if (pin && !builds.some((b) => b.version === pin)) list.push({ value: pin, label: `Chrome for Testing ${pin} (not installed)` });
  return list;
}

/* Why a build cannot be removed now; '' when it can. */
export function whyKept(b: BrowserBuild): string {
  const names = b.profiles.map((p) => (p.trashed ? `${p.name} (in the trash)` : p.name));
  const why: string[] = [];
  if (names.length > 0) why.push(`${names.length === 1 ? 'the profile' : 'the profiles'} ${names.join(', ')} ${names.length === 1 ? 'runs' : 'run'} on it: pin another browser first`);
  if (b.live.length > 0) why.push(`${b.live.length === 1 ? 'a browser runs' : `${b.live.length} browsers run`} on it now: close or hibernate ${b.live.length === 1 ? 'its session' : 'their sessions'} first`);
  const text = why.join('; and ');
  return text ? text[0].toUpperCase() + text.slice(1) : '';
}

/* The profiles that run on a build, for its row. */
export function profilesText(b: BrowserBuild): string {
  return b.profiles.length === 0 ? 'none' : b.profiles.map((p) => (p.trashed ? `${p.name} (trash)` : p.name)).join(', ');
}

/* What the install field takes, as the daemon does: a channel, a milestone (157) or a whole version (157.0.8103.78). Empty is not. */
export const versionWanted = (v: string): boolean => /^(stable|beta|dev|canary|[1-9]\d{0,3}|\d+\.\d+\.\d+\.\d+)$/.test(v.trim());
