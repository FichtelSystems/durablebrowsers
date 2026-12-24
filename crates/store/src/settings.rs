//! `config.toml` in the data folder: a few things a person can change, each with a default that works.

use std::fmt;
use std::fs::{self, OpenOptions};
use std::io::{ErrorKind, Write};
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use toml::Spanned;
use toml::de::{DeTable, DeValue};

const NEW_FILE: &str = r##"# durablebrowsers works without this file. Take the # away from a line to change it; it is read again
# as soon as it is saved.

# max_live = 60            # browsers that run at once
# memory = "50%"           # what they may use, of the computer's, or a size: "8GB"
# idle = "10m"             # until a browser without a call sleeps
# recycle_after = "12h"    # until a running browser is replaced by a fresh one
# keep_history = "30d"     # until a closed session is deleted
# disk = "10GB"            # for pictures, downloads and caches
# chrome = ""              # the browser's program, instead of looking for it
# update = "auto"          # or "ask" or "off"
# port = 4330              # where agents reach it on this computer, from its next start on; 0 for any
# blocked_hosts = []       # no page opens them: ["ads.example"]
# upload_folders = []      # files may come from them too, besides the project's and the temporary folder
# permissions = []         # what pages may use: "camera", "microphone", "geolocation", "notifications", "clipboard"
"##;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Size {
    Bytes(u64),
    Percent(u8),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Update {
    Auto,
    Ask,
    Off,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Settings {
    pub max_live: u32,
    pub memory: Size,
    pub idle: Duration,
    pub recycle_after: Duration,
    pub keep_history: Duration,
    /// In bytes.
    pub disk: u64,
    pub chrome: Option<PathBuf>,
    pub update: Update,
    /// 0 for any that is free.
    pub port: u16,
    pub blocked_hosts: Vec<String>,
    pub upload_folders: Vec<PathBuf>,
    pub permissions: Vec<String>,
}

impl Default for Settings {
    fn default() -> Self {
        Self {
            max_live: 60,
            memory: Size::Percent(50),
            idle: Duration::from_secs(10 * 60),
            recycle_after: Duration::from_secs(12 * 3600),
            keep_history: Duration::from_secs(30 * 86400),
            disk: 10 << 30,
            chrome: None,
            update: Update::Auto,
            port: 4330,
            blocked_hosts: Vec::new(),
            upload_folders: Vec::new(),
            permissions: Vec::new(),
        }
    }
}

/// A line that was not understood. What it would set keeps its default.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Problem {
    /// The setting's name, "" when the line has none that can be read.
    pub name: String,
    /// From 1, 0 for the whole file.
    pub line: usize,
    pub said: String,
}

impl fmt::Display for Problem {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "config.toml")?;
        if self.line > 0 {
            write!(f, ", line {}", self.line)?;
        }
        if !self.name.is_empty() {
            write!(f, ", {}", self.name)?;
        }
        write!(f, ": {}", self.said)
    }
}

/// The settings as the file had them when it was read.
#[derive(Debug, Clone)]
pub struct Loaded {
    pub settings: Settings,
    pub problems: Vec<Problem>,
    path: PathBuf,
    seen: Option<(SystemTime, u64)>,
}

impl Loaded {
    /// Whether the file is another one now.
    pub fn changed(&self) -> bool {
        self.seen != stamp(&self.path)
    }
}

fn stamp(path: &Path) -> Option<(SystemTime, u64)> {
    let file = fs::metadata(path).ok()?;
    Some((file.modified().ok()?, file.len()))
}

impl Settings {
    /// Reads `config.toml`, or writes one that changes nothing when there is none. Never fails: what is
    /// wrong is in `problems`.
    pub fn load(data_dir: &Path) -> Loaded {
        let path = data_dir.join("config.toml");
        // Before the read: a change in between is seen as one.
        let mut seen = stamp(&path);
        let (settings, problems) = match fs::read_to_string(&path) {
            Ok(text) => Self::parse(&text),
            Err(e) if e.kind() == ErrorKind::NotFound => {
                let made = OpenOptions::new().write(true).create_new(true).open(&path);
                let problems = match made.and_then(|mut f| f.write_all(NEW_FILE.as_bytes())) {
                    Ok(()) => Vec::new(),
                    Err(e) => vec![whole_file(format!("not written: {e}"))],
                };
                seen = stamp(&path);
                (Self::default(), problems)
            }
            Err(e) => (Self::default(), vec![whole_file(format!("not read: {e}"))]),
        };
        Loaded {
            settings,
            problems,
            path,
            seen,
        }
    }

    pub fn parse(text: &str) -> (Self, Vec<Problem>) {
        let text = text.strip_prefix('\u{feff}').unwrap_or(text);
        let line = |at: usize| {
            text.as_bytes()[..at.min(text.len())]
                .iter()
                .filter(|b| **b == b'\n')
                .count()
                + 1
        };
        let mut settings = Self::default();
        let (table, errors) = DeTable::parse_recoverable(text);
        let mut problems: Vec<Problem> = errors
            .iter()
            .map(|e| Problem {
                name: String::new(),
                line: e.span().map_or(0, |s| line(s.start)),
                said: e.message().to_owned(),
            })
            .collect();
        for (name, value) in table.get_ref() {
            let at = line(name.span().start);
            // What the parser guessed for a broken line is not what the person meant.
            if problems.iter().any(|p| p.line == at) {
                for problem in problems.iter_mut().filter(|p| p.line == at) {
                    problem.name = name.get_ref().to_string();
                }
                continue;
            }
            if let Err(said) = settings.set(name.get_ref(), value.get_ref()) {
                problems.push(Problem {
                    name: name.get_ref().to_string(),
                    line: at,
                    said,
                });
            }
        }
        problems.sort_by_key(|p| p.line);
        (settings, problems)
    }

    fn set(&mut self, name: &str, value: &DeValue) -> Result<(), String> {
        match name {
            "max_live" => {
                self.max_live = value
                    .as_integer()
                    .and_then(|i| u32::from_str_radix(i.as_str(), i.radix()).ok())
                    .filter(|n| *n > 0)
                    .ok_or("a number from 1 on, like 20")?;
            }
            "memory" => {
                self.memory = value
                    .as_str()
                    .and_then(size)
                    .ok_or(r#"a share or a size, like "50%" or "6GB""#)?;
            }
            "idle" => self.idle = duration(value)?,
            "recycle_after" => self.recycle_after = duration(value)?,
            "keep_history" => self.keep_history = duration(value)?,
            "disk" => match value.as_str().and_then(size) {
                Some(Size::Bytes(bytes)) => self.disk = bytes,
                _ => return Err(r#"a size, like "10GB""#.into()),
            },
            "chrome" => {
                let path = value.as_str().ok_or("a path in quotes")?.trim();
                self.chrome = (!path.is_empty()).then(|| path.into());
            }
            "update" => {
                self.update = match value.as_str() {
                    Some("auto") => Update::Auto,
                    Some("ask") => Update::Ask,
                    Some("off") => Update::Off,
                    _ => return Err(r#""auto", "ask" or "off""#.into()),
                }
            }
            "port" => {
                self.port = value
                    .as_integer()
                    .and_then(|i| u16::from_str_radix(i.as_str(), i.radix()).ok())
                    .ok_or("a port, like 4330, or 0 for any")?;
            }
            "blocked_hosts" => {
                self.blocked_hosts = list(value)?.iter().map(|h| h.to_lowercase()).collect();
            }
            "upload_folders" => {
                self.upload_folders = list(value)?.into_iter().map(PathBuf::from).collect();
            }
            "permissions" => self.permissions = list(value)?,
            _ => return Err("there is no setting of this name".into()),
        }
        Ok(())
    }
}

fn whole_file(said: String) -> Problem {
    Problem {
        name: String::new(),
        line: 0,
        said,
    }
}

fn list(value: &DeValue) -> Result<Vec<String>, String> {
    value
        .as_array()
        .and_then(|all| {
            all.iter()
                .map(Spanned::get_ref)
                .map(|v| Some(v.as_str()?.trim().to_owned()))
                .collect::<Option<Vec<_>>>()
        })
        .ok_or_else(|| r#"a list of texts, like ["a", "b"]"#.into())
}

/// A number and its unit: `10m`, `1.5 GB`.
fn number(text: &str) -> Option<(f64, String)> {
    let text = text.trim();
    let unit = text.find(|c: char| !c.is_ascii_digit() && c != '.')?;
    let number: f64 = text[..unit].parse().ok()?;
    (number > 0.0).then(|| (number, text[unit..].trim().to_ascii_lowercase()))
}

fn duration(value: &DeValue) -> Result<Duration, String> {
    let read = || {
        let (n, unit) = number(value.as_str()?)?;
        let seconds = match unit.as_str() {
            "s" => 1.0,
            "m" => 60.0,
            "h" => 3600.0,
            "d" => 86400.0,
            _ => return None,
        };
        // A hundred years: far enough, and safe to count with in milliseconds.
        Some(n * seconds)
            .filter(|s| *s <= 100.0 * 366.0 * 86400.0)
            .map(Duration::from_secs_f64)
    };
    read().ok_or_else(|| r#"a time, like "10m", "12h" or "30d""#.into())
}

fn size(text: &str) -> Option<Size> {
    let (n, unit) = number(text)?;
    let shift = match unit.as_str() {
        "%" => {
            return (1.0..=100.0).contains(&n).then_some(Size::Percent(n as u8));
        }
        "mb" => 20,
        "gb" => 30,
        "tb" => 40,
        _ => return None,
    };
    let bytes = n * (1u64 << shift) as f64;
    (bytes < (1u64 << 60) as f64).then_some(Size::Bytes(bytes as u64))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn names(problems: &[Problem]) -> Vec<(&str, usize)> {
        problems.iter().map(|p| (p.name.as_str(), p.line)).collect()
    }

    #[test]
    fn a_missing_file_is_written_and_changes_nothing() {
        let dir = tempfile::tempdir().unwrap();
        let first = Settings::load(dir.path());
        assert_eq!(
            (&first.settings, first.problems.len()),
            (&Settings::default(), 0)
        );
        assert!(!first.changed());
        let text = fs::read_to_string(dir.path().join("config.toml")).unwrap();
        assert!(text.lines().all(|l| l.is_empty() || l.starts_with('#')));
        // Without its #, each line says the default.
        let open: String = text
            .lines()
            .filter_map(|l| l.strip_prefix("# ").filter(|l| l.contains(" = ")))
            .map(|l| format!("{l}\n"))
            .collect();
        assert_eq!(open.lines().count(), 12);
        assert_eq!(Settings::parse(&open), (Settings::default(), vec![]));

        fs::write(dir.path().join("config.toml"), "max_live = 3").unwrap();
        assert!(first.changed());
        assert_eq!(Settings::load(dir.path()).settings.max_live, 3);
    }

    #[test]
    fn values_are_read_with_their_units() {
        let (read, problems) = Settings::parse(
            "memory = '1.5 GB'\nidle = '90s'\nkeep_history = '7d'\ndisk = '500mb'\nupdate = 'off'\n\
             blocked_hosts = ['Ads.Example']\nupload_folders = ['/srv/a']\nchrome = '/usr/bin/chromium'",
        );
        assert_eq!(problems, []);
        assert_eq!(read.memory, Size::Bytes(3 << 29));
        assert_eq!(read.idle, Duration::from_secs(90));
        assert_eq!(read.keep_history, Duration::from_secs(7 * 86400));
        assert_eq!(read.disk, 500 << 20);
        assert_eq!(read.update, Update::Off);
        assert_eq!(read.blocked_hosts, ["ads.example"]);
        assert_eq!(read.chrome.as_deref(), Some(Path::new("/usr/bin/chromium")));
    }

    #[test]
    fn a_wrong_value_keeps_its_default_and_is_named() {
        let (read, problems) = Settings::parse(
            "max_live = 0\nmemory = '900%'\nidle = 10\ndisk = '10%'\nkeep_history = '99999999d'\n\
             update = 'never'\nblocked_hosts = 'x'\nmax_lives = 3\nrecycle_after = '2h'",
        );
        let expected = Settings {
            recycle_after: Duration::from_secs(7200),
            ..Settings::default()
        };
        assert_eq!(read, expected);
        assert_eq!(
            names(&problems),
            [
                ("max_live", 1),
                ("memory", 2),
                ("idle", 3),
                ("disk", 4),
                ("keep_history", 5),
                ("update", 6),
                ("blocked_hosts", 7),
                ("max_lives", 8)
            ]
        );
    }

    #[test]
    fn a_broken_line_costs_only_itself() {
        let (read, problems) =
            Settings::parse("max_live = 5\nidle = \"10m\nkeep_history = \"7d\"\n");
        assert_eq!(read.max_live, 5);
        assert_eq!(read.idle, Settings::default().idle);
        assert_eq!(read.keep_history, Duration::from_secs(7 * 86400));
        assert_eq!(names(&problems), [("idle", 2)]);
        let (read, problems) = Settings::parse("\u{0}\u{1}{{{ not toml at all");
        assert_eq!(read, Settings::default());
        assert!(!problems.is_empty());
    }
}
