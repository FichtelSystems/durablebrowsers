// The contract with the daemon and the window: docs/view.md.

export type Told =
  | { type: 'state'; version: string; projects: Project[]; browsers: Browser[] }
  | { type: 'project'; project: Project }
  | { type: 'browser'; browser: Browser }
  | { type: 'gone'; id: string }
  | Pointer;

export interface Pointer {
  type: 'pointer';
  id: string;
  x: number;
  y: number;
  box: Box | null;
  tool: string;
}

export interface Project {
  id: string;
  name: string;
  path: string;
}

export interface Browser {
  id: string;
  project: string | null;
  agent: string;
  client: string;
  opened: number;
  used: number;
  /** Its calls until then, each half as much after ten minutes. */
  use: number;
  starting: boolean;
  title: string;
  url: string;
  width: number;
  height: number;
  device: string | null;
  tabs: number;
  profile: string | null;
  doing: Doing | null;
  last: Step | null;
}

export interface Doing {
  tool: string;
  text: string;
  since: number;
}

/** x, y, width and height in CSS pixels of the page. */
export type Box = [x: number, y: number, width: number, height: number];

export interface Watched {
  id: string;
  width: number;
  /** Milliseconds between two pictures, at least. */
  wait: number;
}

export type Asked = { type: 'watch'; browsers: Watched[] } | { type: 'seen'; id: string };

export interface Past {
  id: string;
  project: string | null;
  agent: string;
  client: string;
  state: 'open' | 'asleep' | 'closed';
  opened: number;
  used: number;
  title: string;
  url: string;
  sites: string[];
  profile: string | null;
  steps: number;
  failed: number;
  picture: string | null;
}

export interface Step {
  n: number;
  at: number;
  took: number;
  tool: string;
  text: string;
  url: string;
  error: string | null;
  box: Box | null;
  width: number;
  height: number;
  before: string | null;
  after: string | null;
}

export type UsedProject = Project & { sessions: number; last: number };

export interface PastPage {
  sessions: Past[];
  next: string | null;
}

export interface StepPage {
  session: Past;
  steps: Step[];
  next: number | null;
}

export interface Agent {
  where: string;
  name: string;
  state: 'connected' | 'missing' | 'broken';
  said: string;
}

export interface Update {
  version: string;
  state: 'found' | 'loading' | 'ready' | 'failed';
  said: string;
}

/** Where the daemon is and what opens it. */
export interface Access {
  url: string;
  token: string;
}
