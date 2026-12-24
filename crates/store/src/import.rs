//! The takeover from durablebrowsers 1.x: `durablebrowsers.db` is read once, from a copy, into a new
//! `browsers.db`. Nothing of 1.x is written to, so that going back to it finds everything as it was.

use std::collections::{HashMap, HashSet};
use std::fmt;

use rusqlite::{Connection, Row, params};

use crate::import_parts::{Copy, Pictures, converted, json_text};
use crate::import_text::{area, elements, text};
use crate::projects::bare_remote;
use crate::sessions::save_kept;
use crate::steps::{add_sites, insert_step};
use crate::{Error, Kept, KeptTab, NewStep, Result, State, Store, bare, now, to_json};

const OLDEST: i64 = 20;
const NEWEST: i64 = 30;

/// How much was taken over.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct Imported {
    pub keys: u32,
    pub projects: u32,
    pub profiles: u32,
    pub sessions: u32,
    pub steps: u32,
    pub pictures: u32,
}

impl fmt::Display for Imported {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(
            f,
            "taken over from 1.x: {} keys, {} projects, {} profiles, {} sessions, {} steps, {} pictures",
            self.keys, self.projects, self.profiles, self.sessions, self.steps, self.pictures
        )
    }
}

impl Store {
    /// Takes over what 1.x left in the data folder, all of it or nothing. `None` when there is nothing, or
    /// when this database is in use already. It may take seconds: call it before the first session.
    pub fn import(&self) -> Result<Option<Imported>> {
        let old = self.dir.join("durablebrowsers.db");
        if !old.is_file() || !self.read(is_new)? {
            return Ok(None);
        }
        let copy = Copy::of(&old).map_err(|e| Error::Import(e.to_string()))?;
        let file = copy.database();
        self.writer
            .now("the takeover from 1.x", move |db| {
                let old = Connection::open(&file)?;
                let version: i64 = old.query_row("PRAGMA user_version", [], |r| r.get(0))?;
                if !(OLDEST..=NEWEST).contains(&version) {
                    return Err(Error::Import(format!(
                        "its database is of version {version}, and {OLDEST} to {NEWEST} can be read; \
                         durablebrowsers 1.6.1 brings an older one to {NEWEST} when it starts"
                    )));
                }
                let mut import = Import {
                    old: &old,
                    db,
                    version,
                    at: now(),
                    workspaces: HashMap::new(),
                    keys: HashSet::new(),
                    projects: HashMap::new(),
                    profiles: HashSet::new(),
                    open: HashSet::new(),
                    count: Imported::default(),
                };
                import.all()?;
                Ok(Some(import.count))
            })
            .map_err(|e| match e {
                Error::Import(_) => e,
                e => Error::Import(e.to_string()),
            })
    }
}

fn is_new(db: &Connection) -> Result<bool> {
    Ok(db.query_row(
        "SELECT NOT EXISTS (SELECT 1 FROM imported) AND NOT EXISTS (SELECT 1 FROM keys)
             AND NOT EXISTS (SELECT 1 FROM projects) AND NOT EXISTS (SELECT 1 FROM profiles)
             AND NOT EXISTS (SELECT 1 FROM sessions)",
        [],
        |r| r.get(0),
    )?)
}

struct Import<'a> {
    old: &'a Connection,
    db: &'a Connection,
    version: i64,
    at: i64,
    /// Name by id, of those that were not deleted.
    workspaces: HashMap<String, String>,
    keys: HashSet<String>,
    /// The new id by the old one: a folder of two workspaces is one project now.
    projects: HashMap<String, String>,
    profiles: HashSet<String>,
    open: HashSet<String>,
    count: Imported,
}

struct OldSession {
    id: String,
    workspace: String,
    profile: String,
    name: String,
    key: String,
    client: String,
    project: String,
    agent: String,
    state: String,
    why: String,
    url: String,
    title: String,
    created: i64,
    used: i64,
    closed: i64,
    viewport: String,
    motion: String,
    light: String,
    keep: bool,
    saved: Option<(String, i64)>,
}

impl Import<'_> {
    fn all(&mut self) -> Result<()> {
        self.rows(
            "SELECT id, name FROM workspaces WHERE deleted_at = 0",
            |me, r| {
                me.workspaces.insert(r.get(0)?, r.get(1)?);
                Ok(())
            },
        )?;
        self.keys()?;
        self.projects()?;
        self.profiles()?;
        self.sessions()?;
        self.current()?;
        self.db
            .execute("INSERT INTO imported (at) VALUES (?1)", [self.at])?;
        Ok(())
    }

    fn rows(
        &mut self,
        sql: &str,
        mut each: impl FnMut(&mut Self, &Row) -> Result<()>,
    ) -> Result<()> {
        let mut all = self.old.prepare(sql)?;
        let mut rows = all.query([])?;
        while let Some(row) = rows.next()? {
            each(self, row)?;
        }
        Ok(())
    }

    /// Every key of 2.0 acts, so one that only looked on, or was an app's, comes as a revoked one. None is
    /// left out: a client whose key is unknown gets a new one by itself.
    fn keys(&mut self) -> Result<()> {
        self.rows(
            "SELECT id, name, hash, created_at, last_used_at, expires_at, revoked_at,
                 kind = 'workspace' AND role = 'control' FROM keys",
            |me, r| {
                let id: String = r.get(0)?;
                let (ends, revoked, acts): (i64, i64, bool) = (r.get(5)?, r.get(6)?, r.get(7)?);
                let revoked = match revoked {
                    0 if ends != 0 && ends <= me.at => ends,
                    0 if !acts => me.at,
                    at => at,
                };
                me.db
                    .prepare_cached(
                        "INSERT INTO keys (id, name, hash, created, used, ends, revoked)
                         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)",
                    )?
                    .execute(params![
                        id,
                        r.get::<_, String>(1)?,
                        r.get::<_, Vec<u8>>(2)?,
                        r.get::<_, i64>(3)?,
                        r.get::<_, i64>(4)?,
                        ends,
                        revoked
                    ])?;
                if revoked == 0 {
                    me.keys.insert(id);
                    me.count.keys += 1;
                }
                Ok(())
            },
        )
    }

    fn projects(&mut self) -> Result<()> {
        let mut by_path: HashMap<String, String> = HashMap::new();
        self.rows(
            "SELECT id, workspace_id, path, name, remote, created_at FROM projects
             ORDER BY remote = '', created_at, id",
            |me, r| {
                let (id, workspace, path): (String, String, String) =
                    (r.get(0)?, r.get(1)?, r.get(2)?);
                if !me.workspaces.contains_key(&workspace) {
                    return Ok(());
                }
                if let Some(first) = by_path.get(&path) {
                    me.projects.insert(id, first.clone());
                    return Ok(());
                }
                me.db
                    .prepare_cached(
                        "INSERT INTO projects (id, path, name, remote, created) VALUES (?1, ?2, ?3, ?4, ?5)",
                    )?
                    .execute(params![
                        id,
                        path,
                        r.get::<_, String>(3)?,
                        bare_remote(&r.get::<_, String>(4)?),
                        r.get::<_, i64>(5)?
                    ])?;
                by_path.insert(path, id.clone());
                me.projects.insert(id.clone(), id);
                me.count.projects += 1;
                Ok(())
            },
        )
    }

    fn profiles(&mut self) -> Result<()> {
        let mut names = HashSet::new();
        self.rows(
            "SELECT p.id, p.name, p.created_at, p.last_used_at, p.workspace_id
             FROM profiles p JOIN workspaces w ON w.id = p.workspace_id
             WHERE p.mode = 'full' AND p.trashed_at = 0 AND w.deleted_at = 0
             ORDER BY w.created_at, w.id, p.created_at, p.id",
            |me, r| {
                let id: String = r.get(0)?;
                let name = me.free_name(&mut names, r.get(1)?, &r.get::<_, String>(4)?);
                me.db
                    .prepare_cached(
                        "INSERT INTO profiles (id, name, created, used) VALUES (?1, ?2, ?3, ?4)",
                    )?
                    .execute(params![id, name, r.get::<_, i64>(2)?, r.get::<_, i64>(3)?])?;
                me.profiles.insert(id);
                me.count.profiles += 1;
                Ok(())
            },
        )
    }

    /// The name, or with its workspace behind it when another one has it.
    fn free_name(&self, names: &mut HashSet<String>, name: String, workspace: &str) -> String {
        let owner = self.workspaces.get(workspace).map_or(workspace, |w| w);
        let mut free = name.clone();
        let mut n = 1;
        while !names.insert(free.clone()) {
            free = match n {
                1 => format!("{name} ({owner})"),
                n => format!("{name} ({owner} {n})"),
            };
            n += 1;
        }
        free
    }

    fn sessions(&mut self) -> Result<()> {
        let mut names = HashSet::new();
        let light = if self.version >= 25 { "s.light" } else { "''" };
        let sql = format!(
            "SELECT s.id, s.workspace_id, s.profile_id, s.name, s.key_id, s.client, s.project_id, s.agent, s.state,
                 s.reason, s.url, s.title, s.created_at, s.last_used_at, s.closed_at, s.viewport, s.motion, {light},
                 s.keep, t.tab, t.saved_at
             FROM sessions s JOIN workspaces w ON w.id = s.workspace_id LEFT JOIN saved_tabs t ON t.session_id = s.id
             WHERE w.deleted_at = 0 ORDER BY w.created_at, w.id, s.last_used_at DESC, s.id"
        );
        self.rows(&sql, |me, r| {
            let tab: Option<String> = r.get(19)?;
            let session = OldSession {
                id: r.get(0)?,
                workspace: r.get(1)?,
                profile: r.get(2)?,
                name: r.get(3)?,
                key: r.get(4)?,
                client: r.get(5)?,
                project: r.get(6)?,
                agent: r.get(7)?,
                state: r.get(8)?,
                why: r.get(9)?,
                url: r.get(10)?,
                title: r.get(11)?,
                created: r.get(12)?,
                used: r.get(13)?,
                closed: r.get(14)?,
                viewport: r.get(15)?,
                motion: r.get(16)?,
                light: r.get(17)?,
                keep: r.get(18)?,
                saved: match tab {
                    Some(tab) => Some((tab, r.get(20)?)),
                    None => None,
                },
            };
            me.session(session, &mut names)
        })
    }

    fn session(&mut self, old: OldSession, names: &mut HashSet<String>) -> Result<()> {
        let open = matches!(old.state.as_str(), "starting" | "live" | "hibernated");
        let state = if open { State::Asleep } else { State::Closed };
        let name = match old.name.as_str() {
            "" => None,
            _ if open => Some(self.free_name(names, old.name.clone(), &old.workspace)),
            _ => Some(old.name.clone()),
        };
        let closed = match (open, old.closed) {
            (true, _) => 0,
            (false, 0) => old.used,
            (false, at) => at,
        };
        self.db
            .prepare_cached(
                "INSERT INTO sessions (id, profile, name, key, label, project, agent, state, why, url, title,
                     created, used, closed, viewport, motion, light, keep)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16, ?17, ?18)",
            )?
            .execute(params![
                old.id,
                self.profiles.get(&old.profile),
                name,
                old.key,
                old.client,
                self.projects.get(&old.project),
                old.agent,
                state.as_str(),
                old.why,
                bare(&old.url),
                old.title,
                old.created,
                old.used,
                closed,
                json_text(old.viewport)?,
                json_text(old.motion)?,
                json_text(old.light)?,
                old.keep
            ])?;
        self.count.sessions += 1;
        if open {
            self.open.insert(old.id.clone());
            let (kept, at) = match old.saved.as_ref() {
                Some((tab, at)) => (converted(tab), *at),
                None => (None, old.used),
            };
            // One that ran when 1.x ended has only its address.
            let kept = kept.or_else(|| {
                crate::site(&old.url).map(|_| Kept {
                    tabs: vec![KeptTab {
                        url: old.url.clone(),
                        title: old.title.clone(),
                        selected: true,
                        ..KeptTab::default()
                    }],
                    ..Kept::default()
                })
            });
            if let Some(kept) = kept {
                save_kept(self.db, &old.id, at, &kept)?;
            }
        }
        self.steps(&old.id, &old.url)
    }

    fn steps(&mut self, session: &str, url: &str) -> Result<()> {
        let mut sites = Vec::new();
        let mut last = None;
        let (mut count, mut failed) = (0, 0);
        let mut pictures = Pictures::default();
        if self.version >= 21 {
            let mut all = self.old.prepare_cached(
                "SELECT n, tool, args, elements, url_before, url_after, at, millis, failed, width, height, before, after
                 FROM replay_steps WHERE session_id = ?1 ORDER BY n",
            )?;
            let mut rows = all.query([session])?;
            while let Some(r) = rows.next()? {
                let (before, after): (String, String) = (r.get(4)?, r.get(5)?);
                let on = elements(&r.get::<_, String>(3)?);
                let (at, took): (i64, i64) = (r.get(6)?, r.get(7)?);
                let tool: String = r.get(1)?;
                let wrong: bool = r.get(8)?;
                let shown = if after.is_empty() { &before } else { &after };
                // After a failure the page is still the one before: not what was to be opened.
                let opened = if wrong { "" } else { after.as_str() };
                let step = NewStep {
                    at,
                    took,
                    text: text(&tool, &r.get::<_, String>(2)?, &on, opened),
                    tool,
                    url: shown.clone(),
                    error: wrong.then(|| "It failed. durablebrowsers 1.x did not keep why.".into()),
                    kind: String::new(),
                    area: area(&on),
                    width: r.get(9)?,
                    height: r.get(10)?,
                    before: pictures.id(self.db, session, r.get(11)?, at)?,
                    after: pictures.id(self.db, session, r.get(12)?, at + took)?,
                };
                insert_step(self.db, session, r.get(0)?, &step)?;
                add_sites(&mut sites, [before.as_str(), after.as_str()]);
                last = step.after.or(step.before).or(last);
                count += 1;
                failed += u32::from(wrong);
            }
        }
        add_sites(&mut sites, [url]);
        self.db
            .prepare_cached(
                "UPDATE sessions SET steps = ?2, failed = ?3, picture = ?4, pictures = ?5, sites = ?6 WHERE id = ?1",
            )?
            .execute(params![
                session,
                count,
                failed,
                last,
                pictures.count(),
                to_json(&sites)?
            ])?;
        self.count.steps += count;
        self.count.pictures += pictures.count();
        Ok(())
    }

    /// The session a program used last is still where its calls go.
    fn current(&mut self) -> Result<()> {
        self.rows(
            "SELECT session_id FROM clients WHERE session_id != '' ORDER BY last_call_at DESC",
            |me, r| {
                let session: String = r.get(0)?;
                if me.open.contains(&session) {
                    me.db
                        .prepare_cached("UPDATE sessions SET current = 1 WHERE id = ?1")?
                        .execute([session])?;
                }
                Ok(())
            },
        )
    }
}
