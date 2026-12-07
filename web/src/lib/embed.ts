
export const ENDED = 4401; // the view token was revoked or reached its end
export const GONE = 4404;
export const NOT_LIVE = 4409;

export const MAX_FAILS = 6;

export interface Target {
  session: string;
  token: string;
}

/* The session and the view token of an embed address, or null for another address. */
export function embedTarget(loc: { pathname: string; search: string }): Target | null {
  const m = /^\/embed\/(s_[A-Za-z0-9]+)$/.exec(loc.pathname);
  const token = new URLSearchParams(loc.search).get('t') ?? '';
  if (!m || !token.startsWith('dbv_')) return null;
  return { session: m[1], token };
}

/* The address of the session's live socket, opened with the view token. */
export function liveURL(loc: { protocol: string; host: string }, t: Target, width: number): string {
  const scheme = loc.protocol === 'https:' ? 'wss:' : 'ws:';
  const w = Math.min(Math.max(Math.round(width), 160), 1920);
  return `${scheme}//${loc.host}/api/v1/sessions/${encodeURIComponent(t.session)}/live?width=${w}&view=${encodeURIComponent(t.token)}`;
}

export type EmbedState = 'waiting' | 'live' | 'asleep' | 'ended';

/*
 What to do after the socket closed with code, after fails sockets in a row that brought no picture
 (this one counted): the state to show, and when to try again (null: never).
 */
export function afterClose(code: number, fails: number): { state: EmbedState; retryIn: number | null } {
  if (code === ENDED || code === GONE) return { state: 'ended', retryIn: null };
  if (code === NOT_LIVE) return { state: 'asleep', retryIn: 5000 };
  if (fails >= MAX_FAILS) return { state: 'ended', retryIn: null };
  return { state: 'waiting', retryIn: Math.min(500 * 2 ** Math.max(fails - 1, 0), 8000) };
}

export function stateText(state: EmbedState): string {
  switch (state) {
    case 'live':
      return '';
    case 'asleep':
      return 'the session sleeps';
    case 'ended':
      return 'this view link has ended';
    default:
      return 'waiting for the page';
  }
}
