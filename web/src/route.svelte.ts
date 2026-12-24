export type Route = { view: 'live' } | { view: 'history'; session: string | null };

export function readRoute(hash: string): Route {
  const [, view, session] = hash.split('/');
  return view === 'history' ? { view, session: session ? decodeURIComponent(session) : null } : { view: 'live' };
}

/** Where the page is: its address says it, so a reload comes back to it. */
class Place {
  route = $state.raw<Route>(readRoute(location.hash));

  constructor() {
    addEventListener('hashchange', () => (this.route = readRoute(location.hash)));
  }
}

export const place = new Place();
