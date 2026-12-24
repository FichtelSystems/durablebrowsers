-- The database of durablebrowsers 1.x at version 30, dumped from its migrations.
CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    profile_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL DEFAULT '',
    key_id TEXT NOT NULL DEFAULT '',
    client TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    state TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    last_action TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL,
    closed_at INTEGER NOT NULL DEFAULT 0
    , viewport TEXT NOT NULL DEFAULT '', project_id TEXT NOT NULL DEFAULT '', agent TEXT NOT NULL DEFAULT '', by_key_id TEXT NOT NULL DEFAULT '', by_client TEXT NOT NULL DEFAULT '', by_agent TEXT NOT NULL DEFAULT '', by_project_id TEXT NOT NULL DEFAULT '', by_at INTEGER NOT NULL DEFAULT 0, keep INTEGER NOT NULL DEFAULT 0, motion TEXT NOT NULL DEFAULT '', light TEXT NOT NULL DEFAULT '', fork_of TEXT NOT NULL DEFAULT '');
CREATE TABLE events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at INTEGER NOT NULL,
    workspace_id TEXT NOT NULL,
    session_id TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    actor TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL,
    millis INTEGER NOT NULL DEFAULT 0
    , key_id TEXT NOT NULL DEFAULT '', client TEXT NOT NULL DEFAULT '', project_id TEXT NOT NULL DEFAULT '', agent TEXT NOT NULL DEFAULT '', tool TEXT NOT NULL DEFAULT '', args TEXT NOT NULL DEFAULT '', size INTEGER NOT NULL DEFAULT 0, failed INTEGER NOT NULL DEFAULT 0, rule TEXT NOT NULL DEFAULT '', item TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT '');
CREATE TABLE "workspaces" (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    managed_by TEXT NOT NULL DEFAULT '',
    settings TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    deleted_at INTEGER NOT NULL DEFAULT 0
    , narrowing TEXT NOT NULL DEFAULT '{}');
CREATE TABLE "profiles" (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    mode TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    trashed_at INTEGER NOT NULL DEFAULT 0
    , settings TEXT NOT NULL DEFAULT '{}');
CREATE TABLE logins (
    id TEXT PRIMARY KEY,
    hash BLOB NOT NULL,
    made_by TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    ends_at INTEGER NOT NULL,
    revoked_at INTEGER NOT NULL DEFAULT 0
    , public_key BLOB NOT NULL DEFAULT x'', addr TEXT NOT NULL DEFAULT '');
CREATE TABLE projects (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    path TEXT NOT NULL,
    name TEXT NOT NULL,
    remote TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
    );
CREATE TABLE saved_tabs (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    tab TEXT NOT NULL,
    saved_at INTEGER NOT NULL
    );
CREATE TABLE "keys" (
    id TEXT PRIMARY KEY,
    kind TEXT NOT NULL DEFAULT 'workspace' CHECK (kind IN ('workspace', 'app')),
    workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    hash BLOB NOT NULL,
    limits TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    revoked_at INTEGER NOT NULL DEFAULT 0, tools TEXT NOT NULL DEFAULT 'core', role TEXT NOT NULL DEFAULT 'control'
    CHECK (role = 'control' OR (role = 'view' AND kind = 'workspace')), expires_at INTEGER NOT NULL DEFAULT 0, prev_hash BLOB NOT NULL DEFAULT x'', prev_until INTEGER NOT NULL DEFAULT 0, cdp INTEGER NOT NULL DEFAULT 0
    CHECK (cdp = 0 OR (cdp = 1 AND role = 'control')), default_profile TEXT NOT NULL DEFAULT '',
    CHECK ((kind = 'workspace' AND workspace_id IS NOT NULL AND limits = '{}') OR (kind = 'app' AND workspace_id IS NULL))
    );
CREATE TABLE webhooks (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    url TEXT NOT NULL,
    hash BLOB NOT NULL,
    types TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    cursor INTEGER NOT NULL DEFAULT 0,
    failures INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    last_sent_at INTEGER NOT NULL DEFAULT 0,
    paused_at INTEGER NOT NULL DEFAULT 0
    );
CREATE TABLE view_tokens (
    id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    key_id TEXT NOT NULL DEFAULT '',
    login_id TEXT NOT NULL DEFAULT '',
    hash BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    ends_at INTEGER NOT NULL,
    revoked_at INTEGER NOT NULL DEFAULT 0
    );
CREATE TABLE daemon_settings (
    name TEXT PRIMARY KEY,
    value TEXT NOT NULL
    );
CREATE TABLE secrets (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    sites TEXT NOT NULL DEFAULT '[]',
    kind TEXT NOT NULL DEFAULT 'password' CHECK (kind IN ('password', 'text')),
    seal TEXT NOT NULL,
    sealed BLOB NOT NULL,
    has_value INTEGER NOT NULL DEFAULT 0,
    has_code INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    used_at INTEGER NOT NULL DEFAULT 0,
    uses INTEGER NOT NULL DEFAULT 0
    );
CREATE TABLE replays (
    session_id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    started_at INTEGER NOT NULL,
    last_at INTEGER NOT NULL,
    saved_at INTEGER NOT NULL DEFAULT 0,
    steps INTEGER NOT NULL DEFAULT 0,
    bytes INTEGER NOT NULL DEFAULT 0
    , name TEXT NOT NULL DEFAULT '');
CREATE TABLE replay_steps (
    session_id TEXT NOT NULL REFERENCES replays(session_id) ON DELETE CASCADE,
    n INTEGER NOT NULL,
    tool TEXT NOT NULL,
    args TEXT NOT NULL DEFAULT '',
    tab TEXT NOT NULL DEFAULT '',
    elements TEXT NOT NULL DEFAULT '',
    url_before TEXT NOT NULL DEFAULT '',
    url_after TEXT NOT NULL DEFAULT '',
    at INTEGER NOT NULL,
    millis INTEGER NOT NULL DEFAULT 0,
    failed INTEGER NOT NULL DEFAULT 0,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    before TEXT NOT NULL DEFAULT '',
    after TEXT NOT NULL DEFAULT '',
    clip INTEGER NOT NULL DEFAULT 0,
    held TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (session_id, n)
    );
CREATE TABLE "clients" (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    key_id TEXT NOT NULL,
    label TEXT NOT NULL,
    project_id TEXT NOT NULL DEFAULT '',
    agent TEXT NOT NULL DEFAULT '',
    session_id TEXT NOT NULL DEFAULT '',
    last_call_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, key_id, label, project_id)
    );
CREATE TABLE workflows (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    site TEXT NOT NULL,
    project_id TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
    );
CREATE TABLE workflow_versions (
    workflow_id TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    version INTEGER NOT NULL CHECK (version >= 1),
    created_at INTEGER NOT NULL,
    key_id TEXT NOT NULL DEFAULT '',
    client TEXT NOT NULL DEFAULT '',
    note TEXT NOT NULL DEFAULT '',
    from_session TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (workflow_id, version)
    );
CREATE TABLE workflow_params (
    workflow_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    about TEXT NOT NULL DEFAULT '',
    default_value TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (workflow_id, version, name),
    FOREIGN KEY (workflow_id, version) REFERENCES workflow_versions(workflow_id, version) ON DELETE CASCADE
    );
CREATE TABLE workflow_steps (
    workflow_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    n INTEGER NOT NULL CHECK (n >= 1),
    tool TEXT NOT NULL,
    locator TEXT NOT NULL DEFAULT '',
    value TEXT NOT NULL DEFAULT '',
    param TEXT,
    secret TEXT NOT NULL DEFAULT '',
    options TEXT NOT NULL DEFAULT '',
    expect TEXT NOT NULL DEFAULT '',
    line TEXT NOT NULL DEFAULT '',
    from_step INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (workflow_id, version, n),
    FOREIGN KEY (workflow_id, version) REFERENCES workflow_versions(workflow_id, version) ON DELETE CASCADE,
    FOREIGN KEY (workflow_id, version, param) REFERENCES workflow_params(workflow_id, version, name),
    CHECK (param IS NULL OR value = ''),
    CHECK (secret = '' OR (tool = 'browser_fill_secret' AND param IS NULL)),
    CHECK (tool != 'browser_fill_secret' OR (value = '' AND (secret != '' OR param IS NOT NULL)))
    );
CREATE TABLE sites (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    site TEXT NOT NULL,
    profile_id TEXT REFERENCES profiles(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, site)
    );
CREATE TABLE site_notes (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    site TEXT NOT NULL,
    project_id TEXT NOT NULL DEFAULT '',
    text TEXT NOT NULL CHECK (length(text) BETWEEN 1 AND 280 AND instr(text, char(10)) = 0 AND instr(text, char(13)) = 0),
    key_id TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
    );
CREATE TABLE site_packs (
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    pack TEXT NOT NULL,
    enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, pack)
    );
CREATE INDEX sessions_open ON sessions (workspace_id, state, last_used_at);
CREATE INDEX events_session ON events (session_id, id);
CREATE INDEX events_workspace ON events (workspace_id, id);
CREATE UNIQUE INDEX sessions_profile ON sessions (profile_id) WHERE profile_id != '' AND state != 'closed';
CREATE UNIQUE INDEX sessions_name ON sessions (workspace_id, name) WHERE name != '' AND state != 'closed';
CREATE UNIQUE INDEX workspaces_name ON workspaces (name) WHERE deleted_at = 0;
CREATE UNIQUE INDEX profiles_name ON profiles (workspace_id, name) WHERE trashed_at = 0;
CREATE UNIQUE INDEX projects_path ON projects (workspace_id, path);
CREATE INDEX events_project ON events (project_id, id) WHERE project_id != '';
CREATE INDEX workspaces_managed ON workspaces (managed_by) WHERE managed_by != '';
CREATE INDEX webhooks_workspace ON webhooks (workspace_id);
CREATE INDEX view_tokens_session ON view_tokens (session_id);
CREATE UNIQUE INDEX secrets_name ON secrets (workspace_id, name);
CREATE INDEX replays_workspace ON replays (workspace_id, saved_at, last_at);
CREATE UNIQUE INDEX workflows_name ON workflows (workspace_id, site, project_id, name COLLATE NOCASE);
CREATE INDEX site_notes_site ON site_notes (workspace_id, site, project_id);
CREATE TRIGGER sites_profile_insert BEFORE INSERT ON sites
    WHEN NEW.profile_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM profiles WHERE id = NEW.profile_id AND workspace_id = NEW.workspace_id)
    BEGIN SELECT RAISE(ABORT, 'site profile of another workspace'); END;
CREATE TRIGGER sites_profile_update BEFORE UPDATE OF profile_id ON sites
    WHEN NEW.profile_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM profiles WHERE id = NEW.profile_id AND workspace_id = NEW.workspace_id)
    BEGIN SELECT RAISE(ABORT, 'site profile of another workspace'); END;
PRAGMA user_version = 30;
