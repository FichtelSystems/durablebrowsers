use rusqlite::Connection;

use crate::{Error, Result};

/// One step a version. A step that was released is never edited: a change is a new step.
const STEPS: &[&str] = &["
CREATE TABLE keys (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    hash BLOB NOT NULL,
    created INTEGER NOT NULL,
    used INTEGER NOT NULL DEFAULT 0,
    ends INTEGER NOT NULL DEFAULT 0,
    revoked INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE projects (
    id TEXT PRIMARY KEY,
    path TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    remote TEXT NOT NULL DEFAULT '',
    created INTEGER NOT NULL
) STRICT;
CREATE TABLE profiles (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    created INTEGER NOT NULL,
    used INTEGER NOT NULL DEFAULT 0,
    deleted INTEGER NOT NULL DEFAULT 0,
    logins TEXT NOT NULL DEFAULT '' -- read from its last browser, which ended without writing them
) STRICT;
CREATE UNIQUE INDEX profiles_name ON profiles (name) WHERE deleted = 0;
CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    profile TEXT REFERENCES profiles (id) ON DELETE SET NULL,
    name TEXT,
    key TEXT NOT NULL DEFAULT '',
    label TEXT NOT NULL DEFAULT '',
    project TEXT REFERENCES projects (id) ON DELETE SET NULL,
    agent TEXT NOT NULL DEFAULT '',
    instance TEXT NOT NULL DEFAULT '', -- one run of the program
    current INTEGER NOT NULL DEFAULT 0, -- where its calls that name no session go
    state TEXT NOT NULL CHECK (state IN ('starting', 'live', 'asleep', 'closed')),
    why TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    created INTEGER NOT NULL,
    used INTEGER NOT NULL,
    closed INTEGER NOT NULL DEFAULT 0,
    viewport TEXT NOT NULL DEFAULT '',
    motion TEXT NOT NULL DEFAULT '',
    light TEXT NOT NULL DEFAULT '',
    keep INTEGER NOT NULL DEFAULT 0,
    steps INTEGER NOT NULL DEFAULT 0,
    failed INTEGER NOT NULL DEFAULT 0,
    picture TEXT,
    pictures INTEGER NOT NULL DEFAULT 0, -- the highest number given, so that none is given twice
    sites TEXT NOT NULL DEFAULT '[]',
    marks TEXT NOT NULL DEFAULT '' -- the secrets filled in it, and whether a script ran
) STRICT;
CREATE UNIQUE INDEX sessions_open_profile ON sessions (profile) WHERE profile IS NOT NULL AND state != 'closed';
CREATE UNIQUE INDEX sessions_open_name ON sessions (name) WHERE name IS NOT NULL AND state != 'closed';
CREATE INDEX sessions_created ON sessions (created, id);
CREATE INDEX sessions_state ON sessions (state, used);
CREATE INDEX sessions_project ON sessions (project, used);
CREATE INDEX sessions_profile ON sessions (profile);
CREATE TABLE kept (
    session TEXT PRIMARY KEY REFERENCES sessions (id) ON DELETE CASCADE,
    at INTEGER NOT NULL,
    data TEXT NOT NULL
) STRICT;
CREATE TABLE steps (
    session TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    n INTEGER NOT NULL,
    at INTEGER NOT NULL,
    took INTEGER NOT NULL,
    tool TEXT NOT NULL,
    text TEXT NOT NULL,
    url TEXT NOT NULL,
    error TEXT,
    kind TEXT NOT NULL DEFAULT '',
    box TEXT,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    before TEXT,
    after TEXT,
    PRIMARY KEY (session, n)
) STRICT;
CREATE INDEX steps_failed ON steps (at) WHERE error IS NOT NULL;
CREATE TABLE pictures (
    id TEXT PRIMARY KEY,
    session TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    file TEXT NOT NULL,
    bytes INTEGER NOT NULL,
    at INTEGER NOT NULL
) STRICT;
CREATE INDEX pictures_session ON pictures (session);
CREATE INDEX pictures_at ON pictures (at);
CREATE TABLE log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at INTEGER NOT NULL,
    session TEXT NOT NULL DEFAULT '',
    project TEXT NOT NULL DEFAULT '',
    kind TEXT NOT NULL,
    text TEXT NOT NULL
) STRICT;
CREATE TABLE secrets (
    name TEXT PRIMARY KEY,
    sites TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('password', 'text')),
    seal TEXT NOT NULL, -- how both of the next were sealed
    value BLOB,
    code BLOB,
    created INTEGER NOT NULL,
    used INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE imported (at INTEGER NOT NULL) STRICT;
"];

pub(crate) fn migrate(db: &mut Connection) -> Result<()> {
    let known = STEPS.len() as i64;
    let found: i64 = db.query_row("PRAGMA user_version", [], |r| r.get(0))?;
    if found > known {
        return Err(Error::Newer { found, known });
    }
    // A step that rebuilds a table drops the old one, which would delete what refers to it.
    db.pragma_update(None, "foreign_keys", false)?;
    for (i, step) in STEPS.iter().enumerate().skip(found as usize) {
        let tx = db.transaction()?;
        tx.execute_batch(step)?;
        if tx.prepare("PRAGMA foreign_key_check")?.exists([])? {
            return Err(Error::Database(format!(
                "step {} leaves rows that refer to nothing",
                i + 1
            )));
        }
        tx.pragma_update(None, "user_version", i as i64 + 1)?;
        tx.commit()?;
    }
    db.pragma_update(None, "foreign_keys", true)?;
    Ok(())
}
