//! The History as the window pages it (docs/view.md): `Past`, `Step` and the pages serialize to what it says.

use rusqlite::{OptionalExtension, Row, params};
use serde::Serialize;

use crate::{Error, Result, Store};

const SESSIONS: usize = 40;
const STEPS: usize = 100;

#[derive(Debug, Clone, Copy, Default)]
pub struct Look<'a> {
    pub project: Option<&'a str>,
    /// Looked for in titles, addresses and the text of steps; "" for everything.
    pub find: &'a str,
    /// The `next` of the page before.
    pub before: Option<&'a str>,
}

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct HistoryPage {
    pub sessions: Vec<Past>,
    pub next: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct StepPage {
    pub session: Past,
    pub steps: Vec<Step>,
    pub next: Option<u32>,
}

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Past {
    pub id: String,
    pub project: Option<String>,
    pub agent: String,
    pub client: String,
    /// `open`, `asleep` or `closed`.
    pub state: &'static str,
    pub opened: i64,
    pub used: i64,
    pub title: String,
    pub url: String,
    pub sites: Vec<String>,
    /// The profile's name.
    pub profile: Option<String>,
    pub steps: u32,
    pub failed: u32,
    pub picture: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize)]
pub struct Step {
    pub n: u32,
    pub at: i64,
    pub took: i64,
    pub tool: String,
    pub text: String,
    pub url: String,
    pub error: Option<String>,
    #[serde(skip)]
    pub kind: String,
    #[serde(rename = "box")]
    pub area: Option<[f64; 4]>,
    pub width: u32,
    pub height: u32,
    pub before: Option<String>,
    pub after: Option<String>,
}

const PAST: &str = "SELECT s.id, s.project, s.agent, s.label, s.state, s.created, s.used, s.title, s.url, \
    s.sites, p.name, s.steps, s.failed, s.picture FROM sessions s LEFT JOIN profiles p ON p.id = s.profile";

fn past(row: &Row) -> rusqlite::Result<Past> {
    Ok(Past {
        id: row.get(0)?,
        project: row.get(1)?,
        agent: row.get(2)?,
        client: row.get(3)?,
        state: match row.get_ref(4)?.as_str()? {
            "asleep" => "asleep",
            "closed" => "closed",
            _ => "open",
        },
        opened: row.get(5)?,
        used: row.get(6)?,
        title: row.get(7)?,
        url: row.get(8)?,
        sites: serde_json::from_str(row.get_ref(9)?.as_str()?).unwrap_or_default(),
        profile: row.get(10)?,
        steps: row.get(11)?,
        failed: row.get(12)?,
        picture: row.get(13)?,
    })
}

fn step(row: &Row) -> rusqlite::Result<Step> {
    let area: Option<String> = row.get(8)?;
    Ok(Step {
        n: row.get(0)?,
        at: row.get(1)?,
        took: row.get(2)?,
        tool: row.get(3)?,
        text: row.get(4)?,
        url: row.get(5)?,
        error: row.get(6)?,
        kind: row.get(7)?,
        area: area.and_then(|a| serde_json::from_str(&a).ok()),
        width: row.get(9)?,
        height: row.get(10)?,
        before: row.get(11)?,
        after: row.get(12)?,
    })
}

/// LIKE knows upper and lower case only of ASCII, so any other letter that has a case matches any letter.
fn pattern(find: &str) -> String {
    let mut out = String::from("%");
    for c in find.trim().chars() {
        match c {
            '%' | '_' | '\\' => out.extend(['\\', c]),
            c if !c.is_ascii() && (c.is_lowercase() || c.is_uppercase()) => out.push('_'),
            c => out.push(c),
        }
    }
    out.push('%');
    out
}

fn cursor(text: &str) -> Result<(i64, &str)> {
    text.split_once('.')
        .and_then(|(at, id)| Some((at.parse().ok()?, id)))
        .ok_or_else(|| Error::Invalid("before is the next of the page before".into()))
}

impl Store {
    /// A page of sessions, the one opened last first. With `find` it reads the text of every step until the
    /// page is full, up to 50 ms: call it on a blocking thread.
    pub fn history(&self, look: Look) -> Result<HistoryPage> {
        let (at, id) = look.before.map_or(Ok((i64::MAX, "")), cursor)?;
        let find = (!look.find.trim().is_empty()).then(|| pattern(look.find));
        let mut sessions: Vec<Past> = self.read(|db| {
            let mut page = db.prepare_cached(&format!(
                "{PAST} WHERE (s.created, s.id) < (?1, ?2) AND (?3 IS NULL OR s.project = ?3)
                 AND (?4 IS NULL OR s.title LIKE ?4 ESCAPE '\\' OR s.url LIKE ?4 ESCAPE '\\' OR EXISTS (
                     SELECT 1 FROM steps WHERE session = s.id
                     AND (text LIKE ?4 ESCAPE '\\' OR url LIKE ?4 ESCAPE '\\')))
                 ORDER BY s.created DESC, s.id DESC LIMIT ?5"
            ))?;
            let rows =
                page.query_map(params![at, id, look.project, find, SESSIONS as i64 + 1], past)?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })?;
        let more = sessions.len() > SESSIONS;
        sessions.truncate(SESSIONS);
        let last = sessions.last().filter(|_| more);
        let next = last.map(|s| format!("{}.{}", s.opened, s.id));
        Ok(HistoryPage { sessions, next })
    }

    /// A page of one session's steps, from number `from` on.
    pub fn steps(&self, session: &str, from: u32) -> Result<StepPage> {
        let (session, mut steps) = self.read(|db| {
            let session = db
                .prepare_cached(&format!("{PAST} WHERE s.id = ?1"))?
                .query_row([session], past)
                .optional()?
                .ok_or(Error::NotFound("session"))?;
            let mut page = db.prepare_cached(
                "SELECT n, at, took, tool, text, url, error, kind, box, width, height, before, after
                 FROM steps WHERE session = ?1 AND n >= ?2 ORDER BY n LIMIT ?3",
            )?;
            let steps = page
                .query_map(params![session.id, from, STEPS as i64 + 1], step)?
                .collect::<rusqlite::Result<Vec<_>>>()?;
            Ok((session, steps))
        })?;
        let next = steps.get(STEPS).map(|s| s.n);
        steps.truncate(STEPS);
        Ok(StepPage {
            session,
            steps,
            next,
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn what_is_looked_for_is_text_not_a_pattern() {
        assert_eq!(pattern(" 100%_a "), "%100\\%\\_a%");
        assert_eq!(pattern("Übernehmen 日"), "%_bernehmen 日%");
    }
}
