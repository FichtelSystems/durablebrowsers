use rusqlite::{OptionalExtension, Params, Row, params};

use crate::{Result, Store, now};

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Picture {
    pub id: String,
    pub session: String,
    /// Relative to the data folder, with `/`.
    pub file: String,
    pub bytes: u64,
    pub at: i64,
}

fn picture(row: &Row) -> rusqlite::Result<Picture> {
    Ok(Picture {
        id: row.get(0)?,
        session: row.get(1)?,
        file: row.get(2)?,
        bytes: row.get::<_, i64>(3)?.max(0) as u64,
        at: row.get(4)?,
    })
}

/// Pictures of 1.x stay where they are and count for no limit: nothing of 1.x is ever removed.
const OURS: &str = "file NOT LIKE 'replays/%'";

impl Store {
    /// Gives a picture its id and its place; the row is queued, the file is the caller's to write.
    pub fn new_picture(&self, session: &str, bytes: u64) -> Result<Picture> {
        let n = self.count(session, |c| {
            c.pictures += 1;
            c.pictures
        })?;
        let made = Picture {
            id: format!("{session}-p{n}"),
            session: session.to_owned(),
            file: format!("pictures/{session}/{n}.jpg"),
            bytes,
            at: now(),
        };
        let row = made.clone();
        self.writer.later("a picture", move |db| {
            db.prepare_cached(
                "INSERT INTO pictures (id, session, file, bytes, at) VALUES (?1, ?2, ?3, ?4, ?5)",
            )?
            .execute(params![
                row.id,
                row.session,
                row.file,
                row.bytes as i64,
                row.at
            ])?;
            db.prepare_cached("UPDATE sessions SET pictures = max(pictures, ?2) WHERE id = ?1")?
                .execute(params![row.session, n])?;
            Ok(())
        });
        Ok(made)
    }

    pub fn picture(&self, id: &str) -> Result<Option<Picture>> {
        self.read(|db| {
            Ok(db
                .prepare_cached("SELECT id, session, file, bytes, at FROM pictures WHERE id = ?1")?
                .query_row([id], picture)
                .optional()?)
        })
    }

    /// What the pictures weigh.
    pub fn picture_bytes(&self) -> Result<u64> {
        self.read(|db| {
            let sql = format!("SELECT coalesce(sum(bytes), 0) FROM pictures WHERE {OURS}");
            Ok(db.query_row(&sql, [], |r| r.get::<_, i64>(0))?.max(0) as u64)
        })
    }

    /// The pictures to delete so that the rest weighs `limit` at most, the oldest first.
    pub fn pictures_over(&self, limit: u64) -> Result<Vec<Picture>> {
        let sql = format!(
            "SELECT id, session, file, bytes, at FROM (
                 SELECT *, sum(bytes) OVER (ORDER BY at DESC, rowid DESC ROWS UNBOUNDED PRECEDING) AS weight
                 FROM pictures WHERE {OURS}
             ) WHERE weight > ?1 ORDER BY at, id"
        );
        self.many_pictures(&sql, [i64::try_from(limit).unwrap_or(i64::MAX)])
    }

    /// The pictures taken before `at`, the oldest first.
    pub fn pictures_before(&self, at: i64) -> Result<Vec<Picture>> {
        let sql = format!(
            "SELECT id, session, file, bytes, at FROM pictures WHERE at < ?1 AND {OURS} ORDER BY at, id"
        );
        self.many_pictures(&sql, [at])
    }

    fn many_pictures(&self, sql: &str, values: impl Params) -> Result<Vec<Picture>> {
        self.read(|db| {
            let mut all = db.prepare(sql)?;
            let rows = all.query_map(values, picture)?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }

    /// Forgets pictures, also in the steps that show them. The caller removes the files.
    pub fn delete_pictures(&self, pictures: &[Picture]) -> Result<()> {
        let gone: Vec<(String, String)> = pictures
            .iter()
            .map(|p| (p.id.clone(), p.session.clone()))
            .collect();
        self.writer.now("the end of pictures", move |db| {
            for (id, session) in &gone {
                db.prepare_cached(
                    "UPDATE steps SET before = nullif(before, ?1), after = nullif(after, ?1)
                     WHERE session = ?2 AND (before = ?1 OR after = ?1)",
                )?
                .execute([id, session])?;
                db.prepare_cached(
                    "UPDATE sessions SET picture = NULL WHERE id = ?2 AND picture = ?1",
                )?
                .execute([id, session])?;
                db.prepare_cached("DELETE FROM pictures WHERE id = ?1")?
                    .execute([id])?;
            }
            Ok(())
        })
    }
}
