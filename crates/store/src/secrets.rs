use rusqlite::{Connection, OptionalExtension, Row, params};

use crate::error::changed;
use crate::{Result, Store, now, to_json};

/// What an agent may fill in without reading it. `value` and `code` are sealed by the caller.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Secret {
    pub name: String,
    pub sites: Vec<String>,
    /// `password` or `text`.
    pub kind: String,
    /// How `value` and `code` were sealed.
    pub seal: String,
    pub value: Option<Vec<u8>>,
    /// The seed of its one-time codes.
    pub code: Option<Vec<u8>>,
    pub created: i64,
    pub used: i64,
}

const COLUMNS: &str = "name, sites, kind, seal, value, code, created, used";

fn secret(row: &Row) -> rusqlite::Result<Secret> {
    Ok(Secret {
        name: row.get(0)?,
        sites: serde_json::from_str(&row.get::<_, String>(1)?).unwrap_or_default(),
        kind: row.get(2)?,
        seal: row.get(3)?,
        value: row.get(4)?,
        code: row.get(5)?,
        created: row.get(6)?,
        used: row.get(7)?,
    })
}

fn find(db: &Connection, name: &str) -> Result<Option<Secret>> {
    let sql = format!("SELECT {COLUMNS} FROM secrets WHERE name = ?1");
    Ok(db.query_row(&sql, [name], secret).optional()?)
}

impl Store {
    /// Makes a secret or changes the one of that name, and says whether it is new. `change` gets what is
    /// there and answers with what shall be, both in one write, so that two changes at the same time lose
    /// nothing; when it refuses, nothing is written. It may run twice, and must not use the store.
    pub fn change_secret<E: Send + 'static>(
        &self,
        name: &str,
        mut change: impl FnMut(Option<&Secret>) -> std::result::Result<Secret, E> + Send + 'static,
    ) -> Result<std::result::Result<(Secret, bool), E>> {
        let name = name.to_owned();
        self.writer.now("a secret", move |db| {
            let old = find(db, &name)?;
            let mut next = match change(old.as_ref()) {
                Ok(next) => next,
                Err(refused) => return Ok(Err(refused)),
            };
            next.name.clone_from(&name);
            (next.created, next.used) = old.as_ref().map_or((now(), 0), |o| (o.created, o.used));
            db.execute(
                "INSERT INTO secrets (name, sites, kind, seal, value, code, created, used)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)
                 ON CONFLICT DO UPDATE SET sites = excluded.sites, kind = excluded.kind,
                    seal = excluded.seal, value = excluded.value, code = excluded.code",
                params![
                    next.name,
                    to_json(&next.sites)?,
                    next.kind,
                    next.seal,
                    next.value,
                    next.code,
                    next.created,
                    next.used
                ],
            )?;
            Ok(Ok((next, old.is_none())))
        })
    }

    pub fn secret(&self, name: &str) -> Result<Option<Secret>> {
        self.read(|db| find(db, name))
    }

    pub fn secrets(&self) -> Result<Vec<Secret>> {
        self.read(|db| {
            let mut all = db.prepare(&format!("SELECT {COLUMNS} FROM secrets ORDER BY name"))?;
            let rows = all.query_map([], secret)?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }

    /// Queued.
    pub fn secret_used(&self, name: &str) {
        let (name, at) = (name.to_owned(), now());
        self.writer.later("the use of a secret", move |db| {
            db.execute(
                "UPDATE secrets SET used = ?2 WHERE name = ?1",
                params![name, at],
            )?;
            Ok(())
        });
    }

    pub fn delete_secret(&self, name: &str) -> Result<()> {
        let name = name.to_owned();
        self.writer.now("the end of a secret", move |db| {
            changed(
                db.execute("DELETE FROM secrets WHERE name = ?1", [&name])?,
                "secret",
            )
        })
    }
}
