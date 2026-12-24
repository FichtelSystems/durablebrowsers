use rusqlite::{OptionalExtension, Params, Row, params};

use crate::error::changed;
use crate::{Error, Result, Store, new_id, now};

/// Logins that outlive a session, in the folder `profiles/<id>`.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Profile {
    pub id: String,
    pub name: String,
    pub created: i64,
    pub used: i64,
    pub deleted: i64,
}

const COLUMNS: &str = "id, name, created, used, deleted";

fn profile(row: &Row) -> rusqlite::Result<Profile> {
    Ok(Profile {
        id: row.get(0)?,
        name: row.get(1)?,
        created: row.get(2)?,
        used: row.get(3)?,
        deleted: row.get(4)?,
    })
}

impl Store {
    pub fn profile(&self, id: &str) -> Result<Option<Profile>> {
        self.one_profile("id = ?1", id)
    }

    pub fn profile_by_name(&self, name: &str) -> Result<Option<Profile>> {
        self.one_profile("name = ?1 AND deleted = 0", name)
    }

    fn one_profile(&self, which: &str, value: &str) -> Result<Option<Profile>> {
        self.read(|db| {
            Ok(db
                .prepare_cached(&format!("SELECT {COLUMNS} FROM profiles WHERE {which}"))?
                .query_row([value], profile)
                .optional()?)
        })
    }

    /// The profile of that name, made when there is none.
    pub fn ensure_profile(&self, name: &str) -> Result<Profile> {
        if name.trim().is_empty() {
            return Err(Error::Invalid("a profile needs a name".into()));
        }
        if let Some(known) = self.profile_by_name(name)? {
            return Ok(known);
        }
        let name = name.to_owned();
        self.writer.now("a new profile", move |db| {
            db.execute(
                "INSERT INTO profiles (id, name, created) VALUES (?1, ?2, ?3) ON CONFLICT (name) WHERE deleted = 0 DO NOTHING",
                params![new_id("p_", 8), name, now()],
            )?;
            let sql = format!("SELECT {COLUMNS} FROM profiles WHERE name = ?1 AND deleted = 0");
            Ok(db.query_row(&sql, [&name], profile)?)
        })
    }

    /// Those that are not deleted, the one used last first.
    pub fn profiles(&self) -> Result<Vec<Profile>> {
        self.many_profiles("deleted = 0 ORDER BY max(used, created) DESC, name", [])
    }

    /// Those deleted before `at`, the oldest first.
    pub fn profiles_deleted_before(&self, at: i64) -> Result<Vec<Profile>> {
        self.many_profiles("deleted != 0 AND deleted < ?1 ORDER BY deleted, id", [at])
    }

    fn many_profiles(&self, which: &str, values: impl Params) -> Result<Vec<Profile>> {
        self.read(|db| {
            let mut all =
                db.prepare_cached(&format!("SELECT {COLUMNS} FROM profiles WHERE {which}"))?;
            let rows = all.query_map(values, profile)?;
            Ok(rows.collect::<rusqlite::Result<_>>()?)
        })
    }

    /// Hosts that were open on a profile, the latest session's first, 10 at most.
    pub fn profile_sites(&self, id: &str) -> Result<Vec<String>> {
        self.read(|db| {
            let mut all = db.prepare_cached(
                "SELECT sites FROM sessions WHERE profile = ?1 ORDER BY used DESC LIMIT 20",
            )?;
            let mut sites: Vec<String> = Vec::new();
            for row in all.query_map([id], |r| r.get::<_, String>(0))? {
                let known: Vec<String> = serde_json::from_str(&row?).unwrap_or_default();
                sites.extend(known);
            }
            let mut seen = std::collections::HashSet::new();
            sites.retain(|site| seen.insert(site.clone()));
            sites.truncate(10);
            Ok(sites)
        })
    }

    pub fn rename_profile(&self, id: &str, name: &str) -> Result<()> {
        if name.trim().is_empty() {
            return Err(Error::Invalid("a profile needs a name".into()));
        }
        let (id, name) = (id.to_owned(), name.to_owned());
        self.writer.now("a profile's name", move |db| {
            let rows = db.execute(
                "UPDATE profiles SET name = ?2 WHERE id = ?1 AND deleted = 0",
                [&id, &name],
            )?;
            changed(rows, "profile")
        })
    }

    /// The logins that the profile's next browser needs and its folder lacks, `Null` for none.
    pub fn profile_logins(&self, id: &str) -> Result<serde_json::Value> {
        let text: Option<String> = self.read(|db| {
            Ok(db
                .prepare_cached("SELECT logins FROM profiles WHERE id = ?1")?
                .query_row([id], |r| r.get(0))
                .optional()?)
        })?;
        Ok(serde_json::from_str(&text.unwrap_or_default()).unwrap_or_default())
    }

    /// Keeps them for its next browser. When a session runs on the profile already they come too late, and
    /// nothing is kept.
    pub fn set_profile_logins(&self, id: &str, logins: &serde_json::Value) -> Result<()> {
        let id = id.to_owned();
        let text = match logins {
            serde_json::Value::Null => String::new(),
            logins => logins.to_string(),
        };
        self.writer.now("a profile's logins", move |db| {
            db.execute(
                "UPDATE profiles SET logins = ?2 WHERE id = ?1
                 AND (?2 = '' OR NOT EXISTS (SELECT 1 FROM sessions WHERE profile = ?1 AND state = 'live'))",
                [&id, &text],
            )?;
            Ok(())
        })
    }

    /// Marks it deleted and frees its name; `purge_profile` ends it. Not while a session is open on it.
    pub fn delete_profile(&self, id: &str) -> Result<()> {
        let id = id.to_owned();
        self.writer.now("the end of a profile", move |db| {
            let open = "SELECT 1 FROM sessions WHERE profile = ?1 AND state != 'closed'";
            if db.prepare(open)?.exists([&id])? {
                return Err(Error::ProfileInUse);
            }
            let rows = db.execute(
                "UPDATE profiles SET deleted = ?2 WHERE id = ?1 AND deleted = 0",
                params![id, now()],
            )?;
            changed(rows, "profile")
        })
    }

    /// Forgets a deleted profile. The caller has removed its folder.
    pub fn purge_profile(&self, id: &str) -> Result<()> {
        let id = id.to_owned();
        self.writer.now("the end of a profile", move |db| {
            let rows = db.execute("DELETE FROM profiles WHERE id = ?1 AND deleted != 0", [&id])?;
            changed(rows, "deleted profile")
        })
    }
}
