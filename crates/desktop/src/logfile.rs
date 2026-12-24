//! `durablebrowsers-app.log` in the data folder: starts, errors, what updates and the installer did, and
//! panics. 5 MB at most, then it becomes `durablebrowsers-app.log.1`. Nothing here fails.

use std::ffi::OsString;
use std::fs::{self, File, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::{Mutex, OnceLock, PoisonError};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

pub(crate) const FILE: &str = "durablebrowsers-app.log";
const LIMIT: u64 = 5 * 1024 * 1024;

static LOG: OnceLock<LogFile> = OnceLock::new();

/// Keeps the log in the data folder from now on, panics included. The folder is the daemon's to make: until
/// it is there, nothing is written.
pub(crate) fn start(data: &Path) {
    if LOG.set(LogFile::new(data.join(FILE), LIMIT)).is_err() {
        return;
    }
    let before = std::panic::take_hook();
    std::panic::set_hook(Box::new(move |panic| {
        line(&format!("PANIC {panic}"));
        before(panic);
    }));
}

/// One line, with the time before it.
pub(crate) fn line(text: &str) {
    if let Some(log) = LOG.get() {
        log.line(text);
    }
}

struct LogFile {
    path: PathBuf,
    limit: u64,
}

impl LogFile {
    fn new(path: PathBuf, limit: u64) -> Self {
        Self { path, limit }
    }

    fn line(&self, text: &str) {
        let now = SystemTime::now().duration_since(UNIX_EPOCH);
        let time = utc(now.unwrap_or_default());
        self.append(&format!("{time} {}\n", text.replace(['\r', '\n'], " ")));
    }

    /// Opened for each line: the installer's steps write into the same file, and a data folder that the
    /// person deletes is not held.
    fn append(&self, line: &str) {
        static ONE: Mutex<()> = Mutex::new(());
        let _one = ONE.lock().unwrap_or_else(PoisonError::into_inner);
        let size = fs::metadata(&self.path).map_or(0, |file| file.len());
        if size > 0 && size + line.len() as u64 > self.limit {
            let mut older = OsString::from(&self.path);
            older.push(".1");
            if fs::rename(&self.path, older).is_err() {
                // Somebody holds the older one: the limit counts more than what is in this one.
                let _ = File::create(&self.path);
            }
        }
        let mut options = OpenOptions::new();
        options.create(true).append(true);
        #[cfg(unix)]
        std::os::unix::fs::OpenOptionsExt::mode(&mut options, 0o600);
        if let Ok(mut file) = options.open(&self.path) {
            let _ = file.write_all(line.as_bytes());
        }
    }
}

/// `2026-12-22T14:05:09Z`, from the time since 1970.
fn utc(since: Duration) -> String {
    let secs = since.as_secs();
    let (days, of_day) = (secs / 86_400, secs % 86_400);
    // The date of a day, counted in 400-year eras from 1 March of the year 0.
    let days = days + 719_468;
    let (era, day) = (days / 146_097, days % 146_097);
    let year = (day - day / 1_460 + day / 36_524 - day / 146_096) / 365;
    let day = day - (365 * year + year / 4 - year / 100);
    let from_march = (5 * day + 2) / 153;
    let day = day - (153 * from_march + 2) / 5 + 1;
    let month = (from_march + 2) % 12 + 1;
    let year = era * 400 + year + u64::from(month <= 2);
    let (hour, minute, second) = (of_day / 3_600, of_day / 60 % 60, of_day % 60);
    format!("{year:04}-{month:02}-{day:02}T{hour:02}:{minute:02}:{second:02}Z")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_full_log_becomes_the_older_one_and_only_one_is_kept() {
        let folder = tempfile::tempdir().unwrap();
        let path = folder.path().join(FILE);
        let read = |path: &Path| fs::read_to_string(path).unwrap_or_default();
        let older = folder.path().join("durablebrowsers-app.log.1");
        fs::write(&path, "earlier\n").unwrap();
        let log = LogFile::new(path.clone(), 12);
        log.append("one\n");
        log.append("two\n");
        assert_eq!(
            (read(&path), read(&older)),
            ("two\n".into(), "earlier\none\n".into())
        );
        log.append("three, four\n");
        assert_eq!(read(&older), "two\n");
        assert_eq!(fs::read_dir(folder.path()).unwrap().count(), 2);
    }

    #[test]
    fn a_line_has_its_time_and_a_missing_folder_stops_nothing() {
        let folder = tempfile::tempdir().unwrap();
        let later = folder.path().join("later");
        let log = LogFile::new(later.join(FILE), LIMIT);
        log.line("nobody hears it");
        assert!(!later.exists());
        fs::create_dir(&later).unwrap();
        log.line("two\nlines");
        let kept = fs::read_to_string(later.join(FILE)).unwrap();
        assert!(kept.starts_with("20") && kept.ends_with("Z two lines\n"));
    }

    #[test]
    fn a_time_is_said_as_a_date() {
        let said = |secs| utc(Duration::from_secs(secs));
        assert_eq!(said(0), "1970-01-01T00:00:00Z");
        assert_eq!(said(951_782_400), "2000-02-29T00:00:00Z");
        assert_eq!(said(1_798_761_599), "2026-12-31T23:59:59Z");
    }
}
