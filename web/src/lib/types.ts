
export interface State {
  version: string;
  workspaces: Workspace[];
  sessions: Session[];
  firstPage: number;
  counts: Counts;
  keys: Key[];
  limits: { maxLive: number; live: number; memory?: number; memoryBudget?: number };
  needsYou?: NeedsYou;
}

export interface Counts {
  sessions: number;
  starting: number;
  live: number;
  hibernated: number;
  failed: number;
  workspaces: Record<string, { sessions: number; failed: number }>;
}

export interface SessionPage {
  sessions: Session[];
  next: string;
}

export interface Workspace {
  id: string;
  name: string;
  createdAt: number;
  managedBy: Manager | null;
}

export interface Manager {
  id: string;
  name: string;
}

export interface Key {
  id: string; // "k_…", also the visible part of the secret
  kind: 'workspace' | 'app';
  workspaceId: string;
  name: string;
  createdAt: number;
  lastUsedAt: number;
  limits: AppLimits | null;
  tools: ToolSet;
  role: 'control' | 'view';
  expiresAt: number; // when it stops working, 0 for never
  oldSecretUntil: number; // the end of the secret its last rotation kept, 0 for none
}

export type ToolSet = 'core' | 'full' | string[];

export interface AppLimits {
  maxWorkspaces: number;
  maxSessions: number;
  maxLive: number;
}

export interface Login {
  id: string;
  madeBy: 'page' | 'window';
  createdAt: number;
  lastUsedAt: number;
  endsAt: number;
  current: boolean;
}

export type SessionState = 'starting' | 'live' | 'hibernated' | 'closed' | 'failed';

export interface Session {
  id: string;
  workspaceId: string;
  name: string;
  profile: string;
  forkOf: string;
  kind: 'tab' | 'browser';
  state: SessionState;
  reason: string;
  client: string;
  keyId: string;
  project: Project | null;
  agent: string;
  url: string;
  title: string;
  createdAt: number;
  lastUsedAt: number;
  lastAction: string;
  memory?: number;
  /*
   Who may work in the page: only the agents (the default; a daemon that does not say it means agent:
   the pane is view-only), both, or the owner only.
   */
  control?: Control;
  lastEvent?: Event | null;
  light?: Light | null;
  /* The browser it runs on; null when it is not live, absent from a daemon that does not say. */
  browser?: SessionBrowser | null;
}

export interface SessionBrowser {
  name: 'Chrome' | 'Chromium' | 'Chrome for Testing';
  version: string;
  pinned: boolean;
}

/* What the daemon has: the installed Chrome and the Chrome for Testing builds in its data folder. */
export interface Browsers {
  installed: { name: 'Chrome' | 'Chromium'; path: string; version: string } | null;
  builds: BrowserBuild[]; // newest first
  platform: string; // 'win64', 'linux64', …; '' when Chrome for Testing has no build for the system
}

export interface BrowserBuild {
  version: string;
  path: string;
  sizeBytes: number;
  profiles: { id: string; name: string; workspaceId: string; trashed: boolean }[]; // those that pin it
  live: string[]; // ids of the sessions a browser of it runs for
}

export interface Light {
  images: boolean;
  media: boolean;
  fonts: boolean;
  block: string[];
}

export type Control = 'both' | 'you' | 'agent';

export interface Event {
  id: string;
  at: number;
  workspaceId: string;
  sessionId: string;
  kind: 'call' | 'lifecycle' | 'janitor';
  actor: string;
  client: string;
  keyId: string;
  project: Project | null;
  agent: string;
  tool: string; // a call's tool, '' otherwise
  args: string; // `ref=e1 session=s_k3f9a2`: typed text is never kept
  text: string;
  size: number;
  millis: number;
  failed: boolean;
  rule: string;
}

export interface EventPage {
  events: Event[];
  next: string;
}

export interface EventScope {
  kind: 'session' | 'project' | 'workspace';
  id: string;
}

export interface Project {
  id: string;
  name: string;
  path: string;
  remote: string;
}

export interface Tool {
  name: string;
  title: string;
  description: string;
  schema: object;
  readOnly: boolean;
}

export interface ToolResult {
  text: string;
  image?: { mime: string; data: string };
  images?: { mime: string; data: string }[];
  isError: boolean;
}

/*
 What a profile keeps: a Chrome profile folder (full) or its logins and site storage in a sealed file
 (light).
 */
export type ProfileMode = 'full' | 'light';

export interface Profile {
  id: string;
  workspaceId: string;
  name: string;
  mode: ProfileMode;
  createdAt: number;
  lastUsedAt: number;
  trashedAt: number; // 0 unless it is in the trash
  heldBy: { session: string; client: string; agent: string; lastUsedAt: number } | null;
  sizeBytes: number;
  sites: string[]; // the sites that hold cookies: names only
  settings?: { browser?: string }; // browser: the Chrome for Testing build it is pinned to, '' for the installed Chrome
}

/* A cookie of a profile that a browser runs on; `value` only when the owner asked for it. */
export interface ProfileCookie {
  name: string;
  domain: string;
  path: string;
  expires: number; // Unix seconds, -1 for a session cookie
  secure: boolean;
  httpOnly: boolean;
  sameSite: string;
  value?: string;
}

export type OwnerInput =
  | { kind: 'click'; x: number; y: number; button?: 'left' | 'right' | 'middle'; double?: boolean; modifiers?: Modifier[] }
  | { kind: 'move'; x: number; y: number; button?: 'left' | 'right' | 'middle'; modifiers?: Modifier[] }
  | { kind: 'down' | 'up'; x: number; y: number; button?: 'left' | 'right' | 'middle'; double?: boolean; modifiers?: Modifier[] }
  | { kind: 'key'; key: string }
  | { kind: 'text'; text: string }
  | { kind: 'wheel'; x: number; y: number; dx: number; dy: number };

export type Modifier = 'Alt' | 'Control' | 'Meta' | 'Shift';

export interface LiveTab {
  id: string;
  title: string;
  url: string;
  selected: boolean;
}

export interface NewSession {
  profile?: string;
  name?: string;
  url?: string;
}

export interface WorkspaceDetail extends Workspace {
  settings: Settings;
  set: SettingsPatch;
  defaults: Settings;
}

/* A time is "90s", "10m", "12h", "7d" or "never"; a size is "500MB", "2GB" or "none". */
export interface Settings {
  limits: {
    maxSessions: number;
    maxLive: number;
    evictAfterIdle: string;
    memoryBudget: string;
    maxSessionMemory: string;
    currentFor: string;
  };
  retention: {
    idleHibernate: string;
    hibernatedClose: string;
    closedDelete: string;
    profileUnusedTrash: string;
    trashPurge: string;
    downloadsDelete: string;
    replayDelete: string;
    profileCacheTrim: string;
    diskQuota: string;
  };
  recycleAfter: string;
  device: string;
  motion: 'page' | 'reduced' | 'off';
  light: Light;
  allowSchemes: string[];
  devices: Array<{ name: string; width: number; height: number; scale?: number; touch?: boolean; userAgent?: string }>;
}

export type SettingsPatch = { [member: string]: unknown };


export interface Handoff {
  id: string;
  workspaceId: string;
  sessionId: string;
  client: string;
  ask: string;
  createdAt: number;
  waitEndsAt: number;
}

export interface Approval {
  id: string;
  workspaceId: string;
  sessionId: string;
  client: string;
  tool: string;
  address: string;
  rule: string;
  what: string;
  createdAt: number;
  waitEndsAt: number;
}

export interface Quota {
  id: string;
  workspaceId: string;
  setting: 'limits.maxSessions' | 'limits.maxLive' | 'retention.diskQuota';
  used: string;
  limit: string;
  since: number;
}

export interface NeedsYou {
  handoffs: Handoff[];
  approvals: Approval[];
  quotas: Quota[];
}

export interface DaemonInfo {
  version: string;
  dataDir: string;
  browser: { path: string; version: string };
  embedOrigins?: string[];
  updateCheck?: boolean;
  latest?: { version: string; url: string; checkedAt: number };
  warmBrowser?: boolean;
  page?: PageSettings;
}

/* What the page remembers, kept by the daemon: the page's origin is new at every start. */
export interface PageSettings {
  theme?: 'dark' | 'light';
  workspace?: string;
  layouts?: Record<string, unknown>;
}

/* A merge patch of it: null puts a member back. */
export interface PagePatch {
  theme?: 'dark' | 'light' | null;
  workspace?: string | null;
  layouts?: Record<string, unknown>;
}


export interface Locator {
  v: number;
  role: string;
  name?: string;
  nth: number;
  of: number;
  near?: { role: string; name?: string };
  frames?: Array<{ name?: string; nth: number }>;
}

/* What a step expects of the page after it; every member that is set must hold. */
export interface WorkflowExpect {
  url?: string;
  shows?: Locator;
  gone?: Locator;
}

export interface WorkflowOptions {
  double?: boolean;
  clear?: boolean;
  submit?: boolean;
  code?: boolean;
  accept?: boolean;
}

export type WorkflowTool =
  | 'browser_navigate'
  | 'browser_click'
  | 'browser_type'
  | 'browser_fill'
  | 'browser_select'
  | 'browser_press'
  | 'browser_hover'
  | 'browser_fill_secret'
  | 'browser_dialog';

export interface WorkflowStep {
  tool: WorkflowTool;
  locator?: Locator;
  value?: string; // the address, text, option or key; never a secret
  param?: string;
  secret?: string; // browser_fill_secret: the secret's name, never its value
  options?: WorkflowOptions;
  expect?: WorkflowExpect;
  line?: string;
  from?: number;
}

export interface WorkflowParam {
  name: string;
  kind: 'text' | 'secret'; // secret: the name of a workspace's secret
  about?: string;
  default?: string;
}

export interface Workflow {
  id: string;
  workspace: string;
  name: string;
  site: string;
  project: string;
  projectName: string;
  version: number;
  steps: number;
  params: string[];
  createdAt: number;
  updatedAt: number;
}

export interface WorkflowVersion {
  version: number;
  createdAt: number;
  client: string;
  key: string;
  note: string;
  fromSession: string;
  steps: number;
}

export interface WorkflowDetail {
  format: number;
  workflow: Workflow;
  version: WorkflowVersion;
  params: WorkflowParam[];
  steps: WorkflowStep[];
}

export interface WorkflowPick {
  step: number;
  field?: number;
  param?: string;
  value?: string;
}

export interface ReplayStep {
  n: number;
  tool: string;
  args: string;
  elements: Array<{ ref: string; line?: string; locator?: Locator; password?: boolean }>; // password: the agent typed a password into it
  urlBefore: string;
  urlAfter: string;
  at: number;
  failed: boolean;
}

export interface StepBox {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface Replay {
  session: string;
  workspace: string;
  startedAt: number;
  lastAt: number;
  savedAt: number;
  steps: number;
  bytes: number;
  name: string;
}

export interface ReplayShot extends ReplayStep {
  tab: string;
  millis: number;
  width: number;
  height: number;
  before: string;
  after: string;
  clip: string[];
  held: string; // 'pictures held: a secret is shown' for a step without pictures for that reason
  elements: Array<ReplayStep['elements'][number] & { box?: StepBox }>;
}

export interface Site {
  site: string;
  profile: { id: string; name: string; trashed: boolean } | null;
  notes: number;
  workflows: number;
  replays: number;
  packs: number;
}

export interface SiteNote {
  id: string;
  workspace: string;
  site: string;
  project: string;
  projectName: string;
  text: string;
  line: string;
  by: string;
  createdAt: number;
  updatedAt: number;
}

export interface SavedReplay {
  session: string;
  site: string;
  project: string;
  name: string;
  savedAt: number;
  steps: number;
  lastAt: number;
}

export interface SiteDetail extends Site {
  noteList: SiteNote[];
  workflowList: Workflow[];
  replayList: SavedReplay[];
  packList: Pack[];
}

export interface PackWorkflow {
  name: string;
  about: string;
  params: WorkflowParam[];
  steps: WorkflowStep[];
  saved: boolean;
}

export interface Pack {
  id: string;
  version: number;
  title: string;
  about: string;
  site: string;
  on: boolean;
  workflows: PackWorkflow[];
}

export interface ProjectSummary extends Project {
  workspace: string;
  open: number;
  sessions: number;
  workflows: number;
  notes: number;
  lastUsed: number;
  createdAt: number;
}

export interface ProjectDetail {
  project: ProjectSummary;
  sessionList: Session[];
  workflowList: Workflow[];
  noteList: SiteNote[];
  replayList: SavedReplay[];
}

export interface ConnectSetup {
  state: 'none' | 'ours' | 'other';
  keyId: string;
  keyName: string;
  workspace: string;
  keyAlive: boolean;
  keyFile: string;
  skill: boolean;
  command: string;
}

export interface ConnectTarget {
  id: string;
  kind: 'windows' | 'wsl' | 'local';
  name: string;
  distro?: string;
  defaultDistro?: boolean;
  running?: boolean;
  probed: boolean;
  claude: { found: boolean; path: string; version: string } | null;
  wsl?: { networking: string; interop: boolean } | null;
  setup: ConnectSetup | null;
  problem: string;
  label: string;
}

export interface ConnectStep {
  name: string;
  ok: boolean;
  detail: string;
}

export interface ConnectCheck {
  ok: boolean;
  tools: number;
  ms: number;
  detail: string;
}

export interface ConnectDone {
  ok: boolean;
  steps: ConnectStep[];
  target: ConnectTarget;
  check?: ConnectCheck | null;
}

export interface ConnectKey {
  keyId: string;
  keyFile: string;
  line: string;
  steps: ConnectStep[];
}
