//! Keys are `dbk_<id>_<secret>`. Only the SHA-256 of the secret is kept.

use std::fmt::Write;
use std::hint::black_box;

use rusqlite::{OptionalExtension, Row, params};
use sha2::{Digest, Sha256};

use crate::error::changed;
use crate::{Error, Result, Store, new_id, now, random};

const PREFIX: &str = "dbk_";
const TOUCH_EVERY: i64 = 60_000;

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Key {
    pub id: String,
    pub name: String,
    pub created: i64,
    pub used: i64,
    /// When it stops working. Only keys of 1.x have an end.
    pub ends: i64,
    pub revoked: i64,
}

const COLUMNS: &str = "id, name, created, used, ends, revoked";

fn key(row: &Row) -> rusqlite::Result<Key> {
    Ok(Key {
        id: row.get(0)?,
        name: row.get(1)?,
        created: row.get(2)?,
        used: row.get(3)?,
        ends: row.get(4)?,
        revoked: row.get(5)?,
    })
}

/// The id in a key a client sent, without checking the key.
pub fn key_id(sent: &str) -> Option<String> {
    split(sent).map(|(id, _)| format!("k_{id}"))
}

fn split(sent: &str) -> Option<(&str, &str)> {
    let (id, secret) = sent.trim().strip_prefix(PREFIX)?.split_once('_')?;
    (!id.is_empty() && !secret.is_empty()).then_some((id, secret))
}

/// Takes as long for a wrong first byte as for a wrong last one.
fn same(a: &[u8], b: &[u8]) -> bool {
    a.len() == b.len()
        && a.iter()
            .zip(b)
            .fold(0, |diff, (x, y)| black_box(diff | (x ^ y)))
            == 0
}

impl Store {
    /// The new key and its text, which nothing can show a second time.
    pub fn make_key(&self, name: &str) -> Result<(Key, String)> {
        let mut secret = String::new();
        for byte in random(32) {
            let _ = write!(secret, "{byte:02x}");
        }
        let hash = Sha256::digest(&secret).to_vec();
        let made = Key {
            id: new_id("k_", 8),
            name: name.to_owned(),
            created: now(),
            used: 0,
            ends: 0,
            revoked: 0,
        };
        let text = format!("{PREFIX}{}_{secret}", &made.id[2..]);
        let row = made.clone();
        self.writer.now("a new key", move |db| {
            db.execute(
                "INSERT INTO keys (id, name, hash, created) VALUES (?1, ?2, ?3, ?4)",
                params![row.id, row.name, hash, row.created],
            )?;
            Ok(())
        })?;
        Ok((made, text))
    }

    /// The key a client sent. `BadKey` whatever is wrong with it, but `Revoked` for a right one that was or
    /// that has ended.
    pub fn check_key(&self, sent: &str) -> Result<Key> {
        let (id, secret) = split(sent).ok_or(Error::BadKey)?;
        let id = format!("k_{id}");
        let found = self.read_now(|db| {
            let sql = format!("SELECT {COLUMNS}, hash FROM keys WHERE id = ?1");
            Ok(db
                .prepare_cached(&sql)?
                .query_row([&id], |r| Ok((key(r)?, r.get::<_, Vec<u8>>(6)?)))
                .optional()?)
        })?;
        let (key, hash) = found.ok_or(Error::BadKey)?;
        let at = now();
        if !same(&Sha256::digest(secret), &hash) {
            return Err(Error::BadKey);
        }
        if key.revoked != 0 || (key.ends != 0 && key.ends <= at) {
            return Err(Error::Revoked);
        }
        if at - key.used > TOUCH_EVERY {
            self.writer.later("the use of a key", move |db| {
                db.execute("UPDATE keys SET used = ?2 WHERE id = ?1", params![id, at])?;
                Ok(())
            });
        }
        Ok(key)
    }

    /// What is kept of a key that counts, by the id in its text: for the proof that this daemon knows it.
    pub fn key_hash(&self, id: &str) -> Result<Option<Vec<u8>>> {
        self.read_now(|db| {
            let sql =
                "SELECT hash FROM keys WHERE id = ?1 AND revoked = 0 AND (ends = 0 OR ends > ?2)";
            Ok(db
                .prepare_cached(sql)?
                .query_row(params![format!("k_{id}"), now()], |r| r.get(0))
                .optional()?)
        })
    }

    /// All keys, revoked ones too, in the order they were made.
    pub fn keys(&self) -> Result<Vec<Key>> {
        self.read(|db| {
            let mut all =
                db.prepare(&format!("SELECT {COLUMNS} FROM keys ORDER BY created, id"))?;
            let rows = all.query_map([], key)?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }

    pub fn revoke_key(&self, id: &str) -> Result<()> {
        let id = id.to_owned();
        self.writer.now("the end of a key", move |db| {
            let rows = db.execute(
                "UPDATE keys SET revoked = ?2 WHERE id = ?1 AND revoked = 0",
                params![id, now()],
            )?;
            changed(rows, "key")
        })
    }
}
