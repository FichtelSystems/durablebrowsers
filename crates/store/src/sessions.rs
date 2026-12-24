use rusqlite::{Connection, OptionalExtension, Params, Row, ToSql, params};
use serde::{Deserialize, Serialize};

use crate::error::{changed, taken};
use crate::{Error, Result, Store, bare, new_id, now, to_json};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum State {
    Starting,
    Live,
    Asleep,
    Closed,
}

impl State {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Starting => "starting",
            Self::Live => "live",
            Self::Asleep => "asleep",
            Self::Closed => "closed",
        }
    }

    pub(crate) fn read(text: &str) -> Self {
        match text {
            "starting" => Self::Starting,
            "live" => Self::Live,
            "asleep" => Self::Asleep,
            _ => Self::Closed,
        }
    }
}

/// Whose a session is.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Holder {
    pub key: String,
    /// What the program was named where it was set up.
    pub label: String,
    pub project: Option<String>,
    /// The program: "claude-code".
    pub agent: String,
    /// One run of it, "" when it does not say.
    pub instance: String,
}

impl Holder {
    /// Whether both are the same program in the same project, perhaps in another run.
    pub fn is_like(&self, other: &Holder) -> bool {
        self.key == other.key && self.label == other.label && self.project == other.project
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Session {
    pub id: String,
    pub profile: Option<String>,
    pub name: Option<String>,
    pub holder: Holder,
    /// Where its holder's calls go that name no session.
    pub current: bool,
    pub state: State,
    pub why: String,
    pub url: String,
    pub title: String,
    pub created: i64,
    pub used: i64,
    pub closed: i64,
    pub viewport: String,
    pub motion: String,
    pub light: String,
    pub keep: bool,
}

#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct NewSession {
    pub profile: Option<String>,
    pub name: Option<String>,
    pub holder: Holder,
    pub current: bool,
    pub viewport: String,
    pub motion: String,
    pub light: String,
    pub keep: bool,
}

/// What a session without a process is woken from.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Kept {
    /// In their order.
    pub tabs: Vec<KeptTab>,
    /// Its cookies and `localStorage`, as they were read; only of a session without a profile.
    pub logins: serde_json::Value,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct KeptTab {
    pub id: String,
    pub url: String,
    pub title: String,
    pub selected: bool,
    pub scroll_x: f64,
    pub scroll_y: f64,
    /// Whose `sessionStorage` `storage` is.
    pub origin: String,
    pub storage: Vec<(String, String)>,
}

const COLUMNS: &str = "id, profile, name, key, label, project, agent, instance, current, state, why, url, title, \
    created, used, closed, viewport, motion, light, keep";

fn session(row: &Row) -> rusqlite::Result<Session> {
    Ok(Session {
        id: row.get("id")?,
        profile: row.get("profile")?,
        name: row.get("name")?,
        holder: Holder {
            key: row.get("key")?,
            label: row.get("label")?,
            project: row.get("project")?,
            agent: row.get("agent")?,
            instance: row.get("instance")?,
        },
        current: row.get("current")?,
        state: State::read(row.get_ref("state")?.as_str()?),
        why: row.get("why")?,
        url: row.get("url")?,
        title: row.get("title")?,
        created: row.get("created")?,
        used: row.get("used")?,
        closed: row.get("closed")?,
        viewport: row.get("viewport")?,
        motion: row.get("motion")?,
        light: row.get("light")?,
        keep: row.get("keep")?,
    })
}

/// One run of a program has one current session.
fn only_current(db: &Connection, holder: &Holder, id: &str) -> Result<()> {
    db.prepare_cached(
        "UPDATE sessions SET current = 0
         WHERE current AND key = ?1 AND label = ?2 AND project IS ?3 AND instance = ?4 AND id != ?5",
    )?
    .execute(params![holder.key, holder.label, holder.project, holder.instance, id])?;
    Ok(())
}

pub(crate) fn save_kept(db: &Connection, session: &str, at: i64, kept: &Kept) -> Result<()> {
    let mut kept = kept.clone();
    for tab in &mut kept.tabs {
        tab.url = bare(&tab.url);
    }
    db.prepare_cached(
        "INSERT INTO kept (session, at, data) VALUES (?1, ?2, ?3)
         ON CONFLICT DO UPDATE SET at = excluded.at, data = excluded.data",
    )?
    .execute(params![session, at, to_json(&kept)?])?;
    Ok(())
}

impl Store {
    /// A new session, `starting`. `ProfileInUse` and `NameTaken` say that an open one is in its way.
    pub fn open_session(&self, new: NewSession) -> Result<Session> {
        self.writer.now("a new session", move |db| {
            let at = now();
            let sql = format!(
                "INSERT INTO sessions (id, profile, name, key, label, project, agent, instance, current,
                     state, created, used, viewport, motion, light, keep)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, 'starting', ?10, ?10, ?11, ?12, ?13, ?14)
                 RETURNING {COLUMNS}"
            );
            if new.current {
                only_current(db, &new.holder, "")?;
            }
            loop {
                let made = db.prepare_cached(&sql)?.query_row(
                    params![
                        new_id("s_", 6),
                        new.profile,
                        new.name,
                        new.holder.key,
                        new.holder.label,
                        new.holder.project,
                        new.holder.agent,
                        new.holder.instance,
                        new.current,
                        at,
                        new.viewport,
                        new.motion,
                        new.light,
                        new.keep
                    ],
                    session,
                );
                match made {
                    Err(e) if taken(&e) == Some("sessions.id") => continue,
                    made => return Ok(made?),
                }
            }
        })
    }

    pub fn session(&self, id: &str) -> Result<Option<Session>> {
        self.one_session("id = ?1", id)
    }

    /// The open session of that name.
    pub fn session_by_name(&self, name: &str) -> Result<Option<Session>> {
        self.one_session("name = ?1 AND state != 'closed'", name)
    }

    /// The open session on a profile, by the profile's id.
    pub fn session_on_profile(&self, profile: &str) -> Result<Option<Session>> {
        self.one_session("profile = ?1 AND state != 'closed'", profile)
    }

    fn one_session(&self, which: &str, value: &str) -> Result<Option<Session>> {
        self.read(|db| {
            Ok(db
                .prepare_cached(&format!("SELECT {COLUMNS} FROM sessions WHERE {which}"))?
                .query_row([value], session)
                .optional()?)
        })
    }

    /// Every session that is not closed, the one used last first.
    pub fn open_sessions(&self) -> Result<Vec<Session>> {
        self.many_sessions(
            "state IN ('starting', 'live', 'asleep') ORDER BY used DESC, id",
            [],
        )
    }

    /// Those asleep whose last call was before `at`, the oldest first.
    pub fn asleep_before(&self, at: i64) -> Result<Vec<Session>> {
        self.many_sessions("state = 'asleep' AND used < ?1 ORDER BY used, id", [at])
    }

    /// Those closed before `at`, the oldest first.
    pub fn closed_before(&self, at: i64) -> Result<Vec<Session>> {
        self.many_sessions("state = 'closed' AND closed < ?1 ORDER BY closed, id", [at])
    }

    fn many_sessions(&self, which: &str, values: impl Params) -> Result<Vec<Session>> {
        self.read(|db| {
            let mut all =
                db.prepare_cached(&format!("SELECT {COLUMNS} FROM sessions WHERE {which}"))?;
            let rows = all.query_map(values, session)?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }

    /// A closed session keeps nothing to wake from, is nobody's current one and stays closed: any other state
    /// is refused as of a session that is not open.
    pub fn set_state(&self, id: &str, state: State, why: &str) -> Result<()> {
        let (id, why) = (id.to_owned(), why.to_owned());
        if state == State::Closed {
            self.counters.lock().remove(&id);
        }
        self.writer.now("a session's state", move |db| {
            let closed = if state == State::Closed { now() } else { 0 };
            let rows = db.execute(
                "UPDATE sessions SET state = ?2, why = ?3, closed = ?4, current = current AND ?4 = 0
                 WHERE id = ?1 AND (state != 'closed' OR ?2 = 'closed')",
                params![id, state.as_str(), why, closed],
            )?;
            changed(rows, "open session")?;
            if state == State::Closed {
                db.execute("DELETE FROM kept WHERE session = ?1", [&id])?;
            }
            Ok(())
        })
    }

    /// Hands the session to `holder`, whose current one it becomes in place of another.
    pub fn set_holder(&self, id: &str, holder: &Holder) -> Result<()> {
        let (id, holder) = (id.to_owned(), holder.clone());
        self.writer.now("a session's holder", move |db| {
            only_current(db, &holder, &id)?;
            let rows = db.execute(
                "UPDATE sessions SET key = ?2, label = ?3, project = ?4, agent = ?5, instance = ?6, current = 1
                 WHERE id = ?1",
                params![id, holder.key, holder.label, holder.project, holder.agent, holder.instance],
            )?;
            changed(rows, "session")
        })
    }

    pub fn set_name(&self, id: &str, name: Option<&str>) -> Result<()> {
        self.set_field(id, "name", name.map(str::to_owned))
    }

    pub fn set_keep(&self, id: &str, keep: bool) -> Result<()> {
        self.set_field(id, "keep", keep)
    }

    pub fn set_viewport(&self, id: &str, viewport: &str) -> Result<()> {
        self.set_field(id, "viewport", viewport.to_owned())
    }

    pub fn set_motion(&self, id: &str, motion: &str) -> Result<()> {
        self.set_field(id, "motion", motion.to_owned())
    }

    pub fn set_light(&self, id: &str, light: &str) -> Result<()> {
        self.set_field(id, "light", light.to_owned())
    }

    /// What was noted of secrets and scripts in the session, "" for nothing.
    pub fn marks(&self, id: &str) -> Result<String> {
        self.read(|db| {
            let marks = db
                .prepare_cached("SELECT marks FROM sessions WHERE id = ?1")?
                .query_row([id], |r| r.get(0))
                .optional()?;
            marks.ok_or(Error::NotFound("session"))
        })
    }

    /// Written when this returns.
    pub fn set_marks(&self, id: &str, marks: &str) -> Result<()> {
        self.set_field(id, "marks", marks.to_owned())
    }

    fn set_field(
        &self,
        id: &str,
        column: &'static str,
        value: impl ToSql + Send + 'static,
    ) -> Result<()> {
        let id = id.to_owned();
        self.writer.now("a session's field", move |db| {
            let sql = format!("UPDATE sessions SET {column} = ?2 WHERE id = ?1");
            changed(db.execute(&sql, params![id, value])?, "session")
        })
    }

    /// The page it shows. Queued.
    pub fn set_page(&self, id: &str, url: &str, title: &str) {
        let (id, url, title) = (id.to_owned(), bare(url), title.to_owned());
        self.writer.later("a session's page", move |db| {
            db.prepare_cached("UPDATE sessions SET url = ?2, title = ?3 WHERE id = ?1")?
                .execute([&id, &url, &title])?;
            Ok(())
        });
    }

    pub fn save_kept(&self, session: &str, kept: Kept) -> Result<()> {
        let session = session.to_owned();
        self.writer.now("a session's tabs", move |db| {
            save_kept(db, &session, now(), &kept)
        })
    }

    /// What was kept of a session, and when.
    pub fn kept(&self, session: &str) -> Result<Option<(Kept, i64)>> {
        let found: Option<(String, i64)> = self.read(|db| {
            Ok(db
                .prepare_cached("SELECT data, at FROM kept WHERE session = ?1")?
                .query_row([session], |r| Ok((r.get(0)?, r.get(1)?)))
                .optional()?)
        })?;
        found
            .map(|(data, at)| match serde_json::from_str(&data) {
                Ok(kept) => Ok((kept, at)),
                Err(e) => Err(Error::Database(format!("the tabs of {session}: {e}"))),
            })
            .transpose()
    }

    pub fn forget_kept(&self, session: &str) -> Result<()> {
        let session = session.to_owned();
        self.writer.now("a session's tabs", move |db| {
            db.execute("DELETE FROM kept WHERE session = ?1", [&session])?;
            Ok(())
        })
    }

    /// Deletes a closed session with its steps and pictures. The files it answers with are the caller's to
    /// remove; those of 1.x are not among them, they stay.
    pub fn delete_session(&self, id: &str) -> Result<Vec<String>> {
        let id = id.to_owned();
        self.counters.lock().remove(&id);
        self.writer.now("the end of a session", move |db| {
            let mut files = db.prepare(
                "SELECT file FROM pictures WHERE session = ?1 AND file NOT LIKE 'replays/%'",
            )?;
            let files = files
                .query_map([&id], |r| r.get(0))?
                .collect::<rusqlite::Result<_>>()?;
            let rows = db.execute(
                "DELETE FROM sessions WHERE id = ?1 AND state = 'closed'",
                [&id],
            )?;
            changed(rows, "closed session")?;
            Ok(files)
        })
    }
}
