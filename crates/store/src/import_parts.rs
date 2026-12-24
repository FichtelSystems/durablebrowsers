//! What the takeover from 1.x reads and turns into the form of 2.0.

use std::collections::HashMap;
use std::fs;
use std::path::{Path, PathBuf};

use rusqlite::{Connection, params};
use serde::Deserialize;

use crate::{Kept, KeptTab, Result, new_id, to_json};

/// A folder of its own with the old database and its log. SQLite would write beside the original: to read
/// a log that was left behind it makes or repairs the `-shm` file, also when it opens read-only.
pub(crate) struct Copy(PathBuf);

impl Copy {
    pub(crate) fn of(old: &Path) -> std::io::Result<Self> {
        let folder = std::env::temp_dir().join(new_id("durablebrowsers-import-", 12));
        #[cfg_attr(not(unix), allow(unused_mut))]
        let mut make = fs::DirBuilder::new();
        // The temporary folder is everybody's on Linux.
        #[cfg(unix)]
        std::os::unix::fs::DirBuilderExt::mode(&mut make, 0o700);
        make.create(&folder)?;
        let copy = Self(folder);
        fs::copy(old, copy.database())?;
        let log = old.with_extension("db-wal");
        if log.is_file() {
            fs::copy(log, copy.0.join("old.db-wal"))?;
        }
        Ok(copy)
    }

    pub(crate) fn database(&self) -> PathBuf {
        self.0.join("old.db")
    }
}

impl Drop for Copy {
    fn drop(&mut self) {
        if let Err(error) = fs::remove_dir_all(&self.0) {
            tracing::warn!(folder = %self.0.display(), %error, "the copy of the old database is left");
        }
    }
}

/// The pictures of one session: 1.x names a file in several steps when the page did not change.
#[derive(Default)]
pub(crate) struct Pictures(HashMap<String, String>);

impl Pictures {
    pub(crate) fn count(&self) -> u32 {
        self.0.len() as u32
    }

    pub(crate) fn id(
        &mut self,
        db: &Connection,
        session: &str,
        file: String,
        at: i64,
    ) -> Result<Option<String>> {
        // The daemon serves these files: nothing but a name in the session's folder.
        let plain = |name: &str| {
            !name.is_empty()
                && !name.starts_with('.')
                && name
                    .chars()
                    .all(|c| c.is_ascii_alphanumeric() || "-_.".contains(c))
        };
        if !plain(&file) || !plain(session) {
            return Ok(None);
        }
        if let Some(id) = self.0.get(&file) {
            return Ok(Some(id.clone()));
        }
        let id = format!("{session}-p{}", self.0.len() + 1);
        // Without its size, which would be a look at every file: it counts for no limit.
        db.prepare_cached(
            "INSERT INTO pictures (id, session, file, bytes, at) VALUES (?1, ?2, ?3, 0, ?4)",
        )?
        .execute(params![
            id,
            session,
            format!("replays/{session}/{file}"),
            at
        ])?;
        self.0.insert(file, id.clone());
        Ok(Some(id))
    }
}

/// A tab as 1.x saved it: the selected one, with the others inside.
#[derive(Deserialize, Default)]
#[serde(default, rename_all = "camelCase")]
struct OldTab {
    id: String,
    url: String,
    title: String,
    scroll_x: f64,
    scroll_y: f64,
    origin: String,
    storage: Vec<(String, String)>,
    others: Vec<OldTab>,
    position: usize,
}

pub(crate) fn converted(tab: &str) -> Option<Kept> {
    let mut selected: OldTab = serde_json::from_str(tab).ok()?;
    let mut tabs = std::mem::take(&mut selected.others);
    let place = selected.position.min(tabs.len());
    tabs.insert(place, selected);
    let tabs = tabs
        .into_iter()
        .enumerate()
        .map(|(i, t)| KeptTab {
            id: t.id,
            url: t.url,
            title: t.title,
            selected: i == place,
            scroll_x: t.scroll_x,
            scroll_y: t.scroll_y,
            origin: t.origin,
            storage: t.storage,
        })
        .collect();
    Some(Kept {
        tabs,
        ..Kept::default()
    })
}

/// 1.x kept some of these as bare words.
pub(crate) fn json_text(text: String) -> Result<String> {
    if text.is_empty() || serde_json::from_str::<serde_json::Value>(&text).is_ok() {
        return Ok(text);
    }
    to_json(&text)
}
