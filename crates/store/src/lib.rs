//! Sessions, profiles, keys, projects and steps in SQLite, and the settings file.
//!
//! Every function is synchronous and takes well under a millisecond, unless it says otherwise. What a
//! finished call writes is queued and never waited for; every read sees what was queued before it.
//! Times are milliseconds since 1970, `0` for never.

mod address;
mod error;
mod history;
mod import;
mod import_parts;
mod import_text;
mod keys;
mod log;
mod pictures;
mod profiles;
mod projects;
mod schema;
mod secrets;
mod sessions;
mod settings;
mod steps;
mod writer;

use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use parking_lot::Mutex;
use rusqlite::{Connection, OpenFlags};

pub use address::{bare, site};
pub use error::{Error, Result};
pub use history::{HistoryPage, Look, Past, Step, StepPage};
pub use import::Imported;
pub use keys::{Key, key_id};
pub use log::{LogKind, LogLine};
pub use pictures::Picture;
pub use profiles::Profile;
pub use projects::{Project, ProjectUse};
pub use secrets::Secret;
pub use sessions::{Holder, Kept, KeptTab, NewSession, Session, State};
pub use settings::{Loaded, Problem, Settings, Size, Update};
pub use steps::{Done, Failures, NewStep};

use writer::Writer;

const READERS: usize = 4;

pub struct Store {
    dir: PathBuf,
    // Before the writer: the last connection to close writes the log into the database.
    readers: Mutex<Vec<Connection>>,
    writer: Writer,
    counters: Mutex<HashMap<String, steps::Counter>>,
}

impl Store {
    /// Opens `browsers.db` in the data folder, and makes both when they are missing.
    pub fn open(data_dir: &Path) -> Result<Self> {
        std::fs::create_dir_all(data_dir)
            .map_err(|e| Error::Database(format!("{}: {e}", data_dir.display())))?;
        let mut db = Connection::open_with_flags(
            data_dir.join("browsers.db"),
            OpenFlags::SQLITE_OPEN_READ_WRITE
                | OpenFlags::SQLITE_OPEN_CREATE
                | OpenFlags::SQLITE_OPEN_NO_MUTEX,
        )?;
        db.busy_timeout(Duration::from_secs(5))?;
        db.pragma_update(None, "journal_mode", "WAL")?;
        db.pragma_update(None, "synchronous", "NORMAL")?;
        schema::migrate(&mut db)?;
        Ok(Self {
            dir: data_dir.to_owned(),
            readers: Mutex::default(),
            writer: Writer::start(db)?,
            counters: Mutex::default(),
        })
    }

    /// Waits until everything that was queued is written.
    pub fn flush(&self) {
        self.writer.settle();
    }

    fn read<T>(&self, f: impl FnOnce(&Connection) -> Result<T>) -> Result<T> {
        self.writer.settle();
        self.read_now(f)
    }

    /// A read that does not wait for the queue: only for rows whose writes are all waited for.
    fn read_now<T>(&self, f: impl FnOnce(&Connection) -> Result<T>) -> Result<T> {
        let idle = self.readers.lock().pop();
        let db = match idle {
            Some(db) => db,
            None => {
                let db = Connection::open_with_flags(
                    self.dir.join("browsers.db"),
                    OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
                )?;
                db.busy_timeout(Duration::from_secs(5))?;
                db
            }
        };
        let out = f(&db);
        let mut readers = self.readers.lock();
        if readers.len() < READERS {
            readers.push(db);
        }
        out
    }
}

pub fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map_or(0, |d| d.as_millis() as i64)
}

/// `prefix` and `n` random characters, none of which is read as another.
pub fn new_id(prefix: &str, n: usize) -> String {
    const ALPHABET: &[u8; 32] = b"abcdefghijkmnpqrstuvwxyz23456789";
    let mut id = prefix.to_owned();
    id.extend(
        random(n)
            .iter()
            .map(|b| char::from(ALPHABET[usize::from(b % 32)])),
    );
    id
}

pub(crate) fn random(n: usize) -> Vec<u8> {
    let mut bytes = vec![0; n];
    getrandom::fill(&mut bytes).expect("the system gives random bytes");
    bytes
}

pub(crate) fn to_json<T: serde::Serialize>(value: &T) -> Result<String> {
    serde_json::to_string(value).map_err(|e| Error::Invalid(e.to_string()))
}
