use rusqlite::params;

use crate::{Result, Store, now};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum LogKind {
    Open,
    Sleep,
    Wake,
    Close,
    Repair,
    House,
}

impl LogKind {
    pub fn as_str(self) -> &'static str {
        match self {
            Self::Open => "open",
            Self::Sleep => "sleep",
            Self::Wake => "wake",
            Self::Close => "close",
            Self::Repair => "repair",
            Self::House => "house",
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct LogLine {
    pub id: i64,
    pub at: i64,
    /// "" for none, as the project.
    pub session: String,
    pub project: String,
    pub kind: String,
    pub text: String,
}

impl Store {
    /// Queued. `session` and `project` are "" for none.
    pub fn log(&self, kind: LogKind, session: &str, project: &str, text: &str) {
        let (session, project, text) = (session.to_owned(), project.to_owned(), text.to_owned());
        let at = now();
        self.writer.later("a line of the log", move |db| {
            db.prepare_cached(
                "INSERT INTO log (at, session, project, kind, text) VALUES (?1, ?2, ?3, ?4, ?5)",
            )?
            .execute(params![at, session, project, kind.as_str(), text])?;
            Ok(())
        });
    }

    /// Newest first; `before` is the id of the last line of the page before.
    pub fn log_lines(&self, before: Option<i64>, limit: u32) -> Result<Vec<LogLine>> {
        self.read(|db| {
            let mut page = db.prepare_cached(
                "SELECT id, at, session, project, kind, text FROM log WHERE id < ?1 ORDER BY id DESC LIMIT ?2",
            )?;
            let rows = page.query_map(params![before.unwrap_or(i64::MAX), limit], |r| {
                Ok(LogLine {
                    id: r.get(0)?,
                    at: r.get(1)?,
                    session: r.get(2)?,
                    project: r.get(3)?,
                    kind: r.get(4)?,
                    text: r.get(5)?,
                })
            })?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }

    /// Forgets the lines written before `at`.
    pub fn trim_log(&self, at: i64) -> Result<()> {
        self.writer.now("the end of old log lines", move |db| {
            db.execute("DELETE FROM log WHERE at < ?1", [at])?;
            Ok(())
        })
    }
}
