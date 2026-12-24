//! The files an installation moves: the programs, which may be running and so are renamed and never written
//! over, and copies of the databases, which a new daemon may change in a way the old one cannot read.

use std::io;
use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use serde::{Deserialize, Serialize};

use super::system::Value;
use crate::names::{PROGRAMS, aside, is_leftover};

/// 1.x's and ours, each with what SQLite keeps beside it.
const DATABASES: [&str; 6] = [
    "browsers.db",
    "browsers.db-wal",
    "browsers.db-shm",
    "durablebrowsers.db",
    "durablebrowsers.db-wal",
    "durablebrowsers.db-shm",
];
const COPY: &str = ".before-update";
/// A virus scanner holds a new file for a moment.
const PATIENCE: Duration = Duration::from_secs(5);

/// A key of the registry and its values, or that there was none.
pub(crate) type Key = (String, Option<Vec<Value>>);

/// What was there before, written down before anything is changed. While the file exists, the installation is
/// neither done nor taken back.
#[derive(Clone, Debug, Default, Serialize, Deserialize, PartialEq, Eq)]
pub(crate) struct Journal {
    /// What was installed; `None` for the first installation.
    pub(crate) version: Option<String>,
    /// Whether the tray or the window ran, and whether the window is to be open afterwards.
    pub(crate) tray: bool,
    pub(crate) open: bool,
    /// Each program and where it was moved to; `None` until that begins.
    pub(crate) moved: Option<Vec<(String, String)>>,
    /// The databases there was a copy made of; `None` until all of them are made.
    pub(crate) databases: Option<Vec<String>>,
    /// Whether the new daemon was started and may have changed them.
    pub(crate) started: bool,
    pub(crate) keys: Vec<Key>,
}

impl Journal {
    const FILE: &str = "before.json";

    pub(crate) fn read(programs: &Path) -> Option<Self> {
        let text = std::fs::read_to_string(programs.join(Self::FILE)).ok()?;
        serde_json::from_str(&text).ok()
    }

    pub(crate) fn write(&self, programs: &Path) -> Result<(), String> {
        let text = serde_json::to_string(self).map_err(|e| e.to_string())?;
        std::fs::create_dir_all(programs)
            .and_then(|()| std::fs::write(programs.join(Self::FILE), text))
            .map_err(|e| format!("{} cannot be written: {e}", programs.display()))
    }

    pub(crate) fn remove(programs: &Path) {
        let _ = std::fs::remove_file(programs.join(Self::FILE));
    }
}

/// Moves the programs away. Those that run go on doing so.
pub(crate) fn move_away(programs: &Path, journal: &mut Journal) -> Result<(), String> {
    let there = PROGRAMS.iter().filter(|name| programs.join(name).exists());
    let moves: Vec<(String, String)> = there
        .map(|name| {
            let free = |n: &usize| !programs.join(aside(name, *n)).exists();
            let n = (1..).find(free).expect("there is always a next number");
            ((*name).to_owned(), aside(name, n))
        })
        .collect();
    journal.moved = Some(moves.clone());
    journal.write(programs)?;
    for (name, away) in moves {
        patiently(|| std::fs::rename(programs.join(&name), programs.join(&away)))
            .map_err(|e| format!("{name} could not be moved away: {e}"))?;
    }
    Ok(())
}

/// Puts the programs back where they were and takes away what is new.
pub(crate) fn move_back(programs: &Path, journal: &Journal) -> Result<(), String> {
    let Some(moved) = &journal.moved else {
        return Ok(());
    };
    for name in PROGRAMS {
        let file = programs.join(name);
        let away = moved.iter().find(|(from, _)| from == name);
        match away.map(|(_, away)| programs.join(away)) {
            // Never moved: it is the old one.
            Some(away) if !away.exists() => {}
            Some(away) => {
                clear(&file).map_err(|e| format!("{name} could not be taken away: {e}"))?;
                patiently(|| std::fs::rename(&away, &file))
                    .map_err(|e| format!("{name} could not be put back: {e}"))?;
            }
            None => clear(&file).map_err(|e| format!("{name} could not be taken away: {e}"))?,
        }
    }
    Ok(())
}

/// Deletes a program, or renames one that runs.
fn clear(file: &Path) -> io::Result<()> {
    if patiently(|| gone(std::fs::remove_file(file))).is_ok() {
        return Ok(());
    }
    let name = file.file_name().unwrap_or_default().to_string_lossy();
    let away = (1..).map(|n| file.with_file_name(aside(&name, n)));
    let away = away.into_iter().find(|away| !away.exists());
    std::fs::rename(file, away.expect("there is always a next number"))
}

/// Deletes the programs that earlier installations left, except those that still run.
pub(crate) fn clear_leftovers(programs: &Path) {
    for file in leftovers(programs) {
        let _ = std::fs::remove_file(file);
    }
}

pub(crate) fn leftovers(programs: &Path) -> Vec<PathBuf> {
    let files = std::fs::read_dir(programs).into_iter().flatten().flatten();
    files
        .filter(|file| is_leftover(&file.file_name().to_string_lossy()))
        .map(|file| file.path())
        .collect()
}

/// Copies the databases of a daemon that has ended.
pub(crate) fn save_databases(data: &Path, journal: &mut Journal) -> Result<(), String> {
    drop_copies(data);
    let mut saved = Vec::new();
    for name in DATABASES {
        let file = data.join(name);
        if file.exists() {
            patiently(|| std::fs::copy(&file, copy_of(data, name)))
                .map_err(|e| format!("{name} could not be copied: {e}"))?;
            saved.push(name.to_owned());
        }
    }
    journal.databases = Some(saved);
    Ok(())
}

/// The databases as they were: one that the new daemon made goes, so that the next one makes it afresh.
pub(crate) fn restore_databases(data: &Path, journal: &Journal) -> Result<(), String> {
    let Some(saved) = &journal.databases else {
        return Ok(());
    };
    for name in DATABASES {
        let file = data.join(name);
        patiently(|| gone(std::fs::remove_file(&file)))
            .map_err(|e| format!("{name} could not be taken away: {e}"))?;
        if saved.iter().any(|saved| saved == name) {
            patiently(|| std::fs::rename(copy_of(data, name), &file))
                .map_err(|e| format!("{name} could not be put back: {e}"))?;
        }
    }
    Ok(())
}

pub(crate) fn drop_copies(data: &Path) {
    for name in DATABASES {
        let _ = std::fs::remove_file(copy_of(data, name));
    }
}

fn copy_of(data: &Path, name: &str) -> PathBuf {
    data.join(format!("{name}{COPY}"))
}

pub(crate) fn gone(done: io::Result<()>) -> io::Result<()> {
    match done {
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(()),
        done => done,
    }
}

pub(crate) fn patiently<T>(mut act: impl FnMut() -> io::Result<T>) -> io::Result<T> {
    let deadline = Instant::now() + PATIENCE;
    loop {
        match act() {
            Err(e) if e.kind() != io::ErrorKind::NotFound && Instant::now() < deadline => {
                std::thread::sleep(Duration::from_millis(100));
            }
            done => return done,
        }
    }
}
