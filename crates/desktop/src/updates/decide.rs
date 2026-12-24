//! When to look for an update and when to install it.

use std::path::Path;
use std::time::Duration;

use serde::{Deserialize, Serialize};

use crate::daemon::Status;

/// The start of a computer is busy enough.
const FIRST: Duration = Duration::from_secs(60);
const EVERY: Duration = Duration::from_secs(4 * 60 * 60);
/// So long no agent called before its browsers are put to sleep for an update.
const QUIET: Duration = Duration::from_secs(10 * 60);

/// `update` in `config.toml`.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Mode {
    Auto,
    Ask,
    Off,
}

impl Mode {
    pub(crate) fn read(data: &Path) -> Self {
        match std::fs::read_to_string(data.join("config.toml")) {
            Ok(text) => Self::of(&text),
            Err(_) => Self::Auto,
        }
    }

    /// A file that cannot be understood may have said `off`: then nothing is installed unasked.
    fn of(text: &str) -> Self {
        let Ok(config) = text.parse::<toml::Table>() else {
            return Self::Ask;
        };
        match config.get("update").map(|value| value.as_str()) {
            None | Some(Some("auto")) => Self::Auto,
            Some(Some("off")) => Self::Off,
            _ => Self::Ask,
        }
    }
}

/// When the next look is due, in time since the program started.
pub(crate) struct Rounds {
    next: Duration,
}

impl Rounds {
    pub(crate) fn new() -> Self {
        Self { next: FIRST }
    }

    pub(crate) fn due(&mut self, now: Duration, mode: Mode) -> bool {
        if mode == Mode::Off || now < self.next {
            return false;
        }
        self.next = now + EVERY;
        true
    }
}

/// Whether an installation disturbs nobody. A daemon that does not answer as it should may still have an
/// agent at work; none at all has nobody.
pub(crate) fn nobody_works(status: &Result<Option<Status>, String>, now: u64) -> bool {
    match status {
        Ok(None) => true,
        Ok(Some(status)) => {
            let quiet = now.saturating_sub(status.used.unwrap_or_default());
            !status.busy && quiet >= QUIET.as_millis() as u64
        }
        Err(_) => false,
    }
}

/// A version whose installation was taken back. It is not tried again by itself: every try stops the daemon.
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub(crate) struct Failed {
    pub(crate) version: String,
    pub(crate) why: String,
}

impl Failed {
    const FILE: &str = "update-failed.json";

    pub(crate) fn read(data: &Path) -> Option<Self> {
        let text = std::fs::read_to_string(data.join(Self::FILE)).ok()?;
        serde_json::from_str(&text).ok()
    }

    pub(crate) fn write(&self, data: &Path) {
        let text = serde_json::to_string(self).expect("two texts");
        let _ = std::fs::write(data.join(Self::FILE), text);
    }

    pub(crate) fn forget(data: &Path) {
        let _ = std::fs::remove_file(data.join(Self::FILE));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_settings_file_says_whether_updates_come_by_themselves() {
        for (text, mode) in [
            ("", Mode::Auto),
            ("# update = \"off\"\nidle = \"10m\"", Mode::Auto),
            ("update = \"auto\"", Mode::Auto),
            ("update = \"ask\"", Mode::Ask),
            ("update = \"off\"", Mode::Off),
            ("update = \"never\"", Mode::Ask),
            ("update = false", Mode::Ask),
            ("update = off", Mode::Ask),
        ] {
            assert_eq!(Mode::of(text), mode, "{text}");
        }
        let folder = tempfile::tempdir().unwrap();
        assert_eq!(Mode::read(folder.path()), Mode::Auto);
    }

    #[test]
    fn it_looks_after_a_minute_and_then_every_four_hours() {
        let at = Duration::from_secs;
        let mut rounds = Rounds::new();
        assert!(!rounds.due(at(59), Mode::Auto));
        assert!(!rounds.due(at(60), Mode::Off));
        assert!(rounds.due(at(60), Mode::Ask));
        assert!(!rounds.due(at(61), Mode::Auto));
        assert!(!rounds.due(at(60 + 4 * 3600 - 1), Mode::Auto));
        assert!(rounds.due(at(60 + 4 * 3600), Mode::Auto));
    }

    #[test]
    fn an_update_waits_until_nobody_works() {
        let now = 1_800_000_000_000;
        let minutes = |n: u64| Some(now - n * 60_000);
        let status = |busy, used| {
            Ok(Some(Status {
                sessions: 2,
                used,
                busy,
            }))
        };
        assert!(nobody_works(&status(false, minutes(10)), now));
        assert!(!nobody_works(&status(false, minutes(9)), now));
        assert!(!nobody_works(&status(true, minutes(60)), now));
        // Never used, no daemon, and one that does not answer.
        assert!(nobody_works(&status(false, None), now));
        assert!(nobody_works(&Ok(None), now));
        assert!(!nobody_works(&Err("timed out".into()), now));
        // A clock that was set back.
        assert!(!nobody_works(&status(false, Some(now + 5000)), now));
    }

    #[test]
    fn a_version_that_was_taken_back_is_remembered() {
        let folder = tempfile::tempdir().unwrap();
        assert_eq!(Failed::read(folder.path()), None);
        let failed = Failed {
            version: "2.0.1".into(),
            why: "the new daemon did not answer".into(),
        };
        failed.write(folder.path());
        assert_eq!(Failed::read(folder.path()), Some(failed));
        Failed::forget(folder.path());
        assert_eq!(Failed::read(folder.path()), None);
    }
}
