use rusqlite::{Connection, OptionalExtension, params};

use crate::{Error, Result, Store, bare, site, to_json};

const MAX_SITES: usize = 5;

/// What a finished call leaves behind.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Done {
    pub session: String,
    /// When it ended.
    pub at: i64,
    /// Address and title of the page after it, when they are known.
    pub page: Option<(String, String)>,
    pub step: Option<NewStep>,
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct NewStep {
    pub at: i64,
    pub took: i64,
    pub tool: String,
    pub text: String,
    pub url: String,
    pub error: Option<String>,
    /// The kind of the failure, "" for none.
    pub kind: String,
    /// x, y, width, height.
    pub area: Option<[f64; 4]>,
    pub width: u32,
    pub height: u32,
    /// Ids of pictures.
    pub before: Option<String>,
    pub after: Option<String>,
}

/// How often a tool failed in one way.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Failures {
    pub tool: String,
    pub kind: String,
    pub count: u32,
}

/// The last numbers given to a session's steps and pictures. They are given before the row is written.
#[derive(Clone, Copy)]
pub(crate) struct Counter {
    pub(crate) steps: u32,
    pub(crate) pictures: u32,
}

/// Adds the sites of `urls` that `sites` does not have, up to the most a session keeps.
pub(crate) fn add_sites<'a>(sites: &mut Vec<String>, urls: impl IntoIterator<Item = &'a str>) {
    for host in urls.into_iter().filter_map(site) {
        if sites.len() < MAX_SITES && !sites.contains(&host) {
            sites.push(host);
        }
    }
}

pub(crate) fn insert_step(db: &Connection, session: &str, n: u32, step: &NewStep) -> Result<()> {
    db.prepare_cached(
        "INSERT INTO steps (session, n, at, took, tool, text, url, error, kind, box, width, height, before, after)
         VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14)",
    )?
    .execute(params![
        session,
        n,
        step.at,
        step.took,
        step.tool,
        step.text,
        bare(&step.url),
        step.error,
        step.kind,
        step.area.as_ref().map(to_json).transpose()?,
        step.width,
        step.height,
        step.before,
        step.after
    ])?;
    Ok(())
}

fn write_done(db: &Connection, done: &Done, n: u32) -> Result<()> {
    let known: Option<String> = db
        .prepare_cached("SELECT sites FROM sessions WHERE id = ?1")?
        .query_row([&done.session], |r| r.get(0))
        .optional()?;
    let known = known.ok_or(Error::NotFound("session"))?;
    let mut sites: Vec<String> = serde_json::from_str(&known).unwrap_or_default();
    let step = done.step.as_ref();
    let page = done.page.as_ref();
    let urls = [step.map(|s| s.url.as_str()), page.map(|p| p.0.as_str())];
    add_sites(&mut sites, urls.into_iter().flatten());

    db.prepare_cached(
        "UPDATE sessions SET used = max(used, ?2), url = coalesce(?3, url), title = coalesce(?4, title),
             sites = ?5, steps = steps + ?6, failed = failed + ?7, picture = coalesce(?8, picture)
         WHERE id = ?1",
    )?
    .execute(params![
        done.session,
        done.at,
        page.map(|p| bare(&p.0)),
        page.map(|p| &p.1),
        to_json(&sites)?,
        step.is_some(),
        step.is_some_and(|s| s.error.is_some()),
        step.and_then(|s| s.after.as_ref().or(s.before.as_ref())),
    ])?;
    db.prepare_cached(
        "UPDATE profiles SET used = max(used, ?2) WHERE id = (SELECT profile FROM sessions WHERE id = ?1)",
    )?
    .execute(params![done.session, done.at])?;
    if let Some(step) = step {
        insert_step(db, &done.session, n, step)?;
    }
    Ok(())
}

impl Store {
    /// Queues everything a finished call writes, and answers with the number of its step, 0 without one.
    pub fn call_done(&self, done: Done) -> Result<u32> {
        let n = match done.step {
            Some(_) => self.count(&done.session, |c| {
                c.steps += 1;
                c.steps
            })?,
            None => 0,
        };
        self.writer
            .later("the end of a call", move |db| write_done(db, &done, n));
        Ok(n)
    }

    /// Queues the picture of the page after a step, which settles only once its call was answered.
    pub fn step_after(&self, session: &str, n: u32, picture: &str) {
        let (session, picture) = (session.to_owned(), picture.to_owned());
        self.writer.later("a step's picture", move |db| {
            db.prepare_cached("UPDATE steps SET after = ?3 WHERE session = ?1 AND n = ?2")?
                .execute(params![session, n, picture])?;
            db.prepare_cached("UPDATE sessions SET picture = ?2 WHERE id = ?1 AND steps = ?3")?
                .execute(params![session, picture, n])?;
            Ok(())
        });
    }

    /// Changes a session's counter, read from the database for the first number.
    pub(crate) fn count(
        &self,
        session: &str,
        next: impl FnOnce(&mut Counter) -> u32,
    ) -> Result<u32> {
        let mut counters = self.counters.lock();
        if let Some(counter) = counters.get_mut(session) {
            return Ok(next(counter));
        }
        let mut counter = self.read(|db| {
            db.prepare_cached(
                "SELECT (SELECT coalesce(max(n), 0) FROM steps WHERE session = ?1), pictures FROM sessions WHERE id = ?1",
            )?
            .query_row([session], |r| Ok(Counter { steps: r.get(0)?, pictures: r.get(1)? }))
            .optional()?
            .ok_or(Error::NotFound("session"))
        })?;
        let n = next(&mut counter);
        counters.insert(session.to_owned(), counter);
        Ok(n)
    }

    /// Failed steps since `at` by tool and kind, the most frequent first.
    pub fn failures(&self, since: i64) -> Result<Vec<Failures>> {
        self.read(|db| {
            let mut all = db.prepare(
                "SELECT tool, kind, count(*) AS n FROM steps WHERE error IS NOT NULL AND at >= ?1
                 GROUP BY tool, kind ORDER BY n DESC, tool, kind",
            )?;
            let rows = all.query_map([since], |r| {
                Ok(Failures {
                    tool: r.get(0)?,
                    kind: r.get(1)?,
                    count: r.get(2)?,
                })
            })?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }
}
