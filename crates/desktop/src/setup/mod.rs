//! What the installer does besides writing its files, as steps of this program: `--setup before` runs from a
//! temporary copy before the first file, `after` when all are written, `undo` when the installer stopped
//! between the two, `remove` before the uninstaller deletes. The script that calls them is `installer.nsh`.

mod entries;
#[cfg(test)]
mod fake;
pub(crate) mod files;
mod real;
mod running;
mod system;
#[cfg(test)]
mod tests;

use std::path::{Path, PathBuf};
use std::time::Duration;

use crate::daemon::UPDATING;
use crate::logfile;
use crate::names::{APP, DAEMON, Names, OLD_LAUNCHER};
use crate::updates::decide::Failed;
use files::Journal;
use system::System;

#[cfg(windows)]
pub(crate) use system::split;
pub(crate) use system::{Process, Value};

/// How long a new daemon has to answer.
const ANSWERS: Duration = Duration::from_secs(60);

pub(crate) struct Setup<'a> {
    pub(crate) names: Names,
    pub(crate) programs: PathBuf,
    pub(crate) data: PathBuf,
    /// The version this installer brings.
    pub(crate) version: String,
    pub(crate) flags: Flags,
    pub(crate) system: &'a dyn System,
}

#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) struct Flags {
    /// The program's own update: what the person did to the entries stays.
    pub(crate) update: bool,
    /// Whether the window is opened at the end.
    pub(crate) open: bool,
    /// The person asked to delete the logins and the history as well.
    pub(crate) delete_data: bool,
}

/// Runs the step the installer names; the text is for the person.
pub(crate) fn main(args: &[String]) -> Result<String, String> {
    let names = Names::of_this_build();
    let value = |name: &str| {
        let at = args.iter().position(|arg| arg == name)?;
        args.get(at + 1).cloned()
    };
    let has = |name: &str| args.iter().any(|arg| arg == name);
    let programs = value("--dir").map_or_else(|| names.programs(), PathBuf::from);
    let data = names.data();
    logfile::start(&data);
    let system = real::Real::new(&data, &programs);
    let setup = Setup {
        programs,
        data,
        version: value("--version").unwrap_or_default(),
        flags: Flags {
            update: has("--update"),
            open: has("--open"),
            delete_data: has("--delete-data"),
        },
        names,
        system: &system,
    };
    let step = args.first().map(String::as_str).unwrap_or_default();
    let done = match step {
        "before" => setup.before(),
        "after" => setup.after(),
        "undo" => setup.undo("the installer stopped"),
        "remove" => setup.remove(),
        _ => Err(format!("no step {step:?}")),
    };
    match &done {
        Ok(said) => logfile::line(&format!("setup {step}: done. {said}")),
        Err(why) => logfile::line(&format!("setup {step}: {why}")),
    }
    done
}

impl Setup<'_> {
    /// Ends what runs, so that nothing works on the data folder, and moves the programs away. When it fails,
    /// everything is as it was.
    fn before(&self) -> Result<String, String> {
        self.recover();
        self.refuse_older()?;
        let faces = self.faces();
        let journal = Journal {
            version: self.installed_version(),
            tray: !faces.is_empty(),
            open: self.flags.open,
            keys: self.keys_as_they_are()?,
            ..Journal::default()
        };
        journal.write(&self.programs)?;
        match self.make_room(journal) {
            Ok(()) => Ok(String::new()),
            Err(why) => Err(self.roll_back(&why)),
        }
    }

    fn make_room(&self, mut journal: Journal) -> Result<(), String> {
        self.mark();
        // First what would start the daemon again.
        self.end_faces()?;
        self.stop_daemon(&self.programs.join(DAEMON))?;
        self.mark();
        files::save_databases(&self.data, &mut journal)?;
        files::move_away(&self.programs, &mut journal)?;
        // A bridge may have started one while the program was still in its place.
        let moved = journal.moved.iter().flatten();
        if let Some((_, away)) = moved.into_iter().find(|(name, _)| name == DAEMON)
            && !self.daemons().is_empty()
        {
            self.stop_daemon(&self.programs.join(away))?;
            files::save_databases(&self.data, &mut journal)?;
            journal.write(&self.programs)?;
        }
        Ok(())
    }

    /// Starts the new daemon. Only when it answers are the old programs given up.
    fn after(&self) -> Result<String, String> {
        let mut journal = Journal::read(&self.programs).ok_or("the step before was not run")?;
        self.mark();
        journal.started = true;
        journal.write(&self.programs)?;
        if let Err(why) = self.start_new() {
            return Err(self.roll_back(&why));
        }
        self.unmark();
        Journal::remove(&self.programs);
        files::drop_copies(&self.data);
        files::clear_leftovers(&self.programs);
        Failed::forget(&self.data);
        // From here on the installation stands: what goes wrong is said and nothing more.
        if !self.flags.update
            && let Err(why) = entries::write(self.system, &self.names, &self.programs)
        {
            logfile::line(&format!("setup: {why}"));
        }
        let args: &[&str] = if self.flags.open { &[] } else { &["--hidden"] };
        if let Err(why) = self.system.start(&self.programs.join(APP), args) {
            logfile::line(&format!("setup: the tray did not start: {why}"));
        }
        let old = journal.version.map(|old| format!(" instead of {old}"));
        Ok(format!(
            "durablebrowsers {} is installed{}.",
            self.version,
            old.unwrap_or_default()
        ))
    }

    fn start_new(&self) -> Result<(), String> {
        let program = self.programs.join(DAEMON);
        let version = self.version_of(&program)?;
        let deadline = self.system.now() + ANSWERS;
        self.start_daemon(&program)?;
        while self.system.daemon().as_ref() != Some(&version) {
            if self.system.now() >= deadline {
                let secs = ANSWERS.as_secs();
                return Err(format!(
                    "the new daemon {version} did not answer within {secs} s"
                ));
            }
            self.system.pause(Duration::from_millis(250));
        }
        Ok(())
    }

    fn undo(&self, why: &str) -> Result<String, String> {
        if Journal::read(&self.programs).is_none() {
            return Ok(String::new());
        }
        Err(self.roll_back(why))
    }

    /// Brings back what was there and starts it; the answer is what the person is told.
    fn roll_back(&self, why: &str) -> String {
        logfile::line(&format!("setup: {} is taken back: {why}", self.version));
        let journal = Journal::read(&self.programs).unwrap_or_default();
        self.mark();
        if journal.started {
            self.end_new_daemon();
        }
        let mut trouble = Vec::new();
        trouble.extend(files::move_back(&self.programs, &journal).err());
        for (key, values) in &journal.keys {
            trouble.extend(self.put_key_back(key, values.as_deref()).err());
        }
        if journal.started {
            trouble.extend(files::restore_databases(&self.data, &journal).err());
        }
        if trouble.is_empty() {
            files::drop_copies(&self.data);
            Journal::remove(&self.programs);
        }
        files::clear_leftovers(&self.programs);
        Failed {
            version: self.version.clone(),
            why: why.to_owned(),
        }
        .write(&self.data);
        let said = match &journal.version {
            Some(old) => {
                let daemon = self.start_daemon(&self.programs.join(DAEMON));
                trouble.extend(daemon.err().map(|e| format!("its daemon: {e}")));
                self.start_face(&journal);
                format!(
                    "durablebrowsers {} was not installed: {why}. {old} is back.",
                    self.version
                )
            }
            None => format!("durablebrowsers {} was not installed: {why}.", self.version),
        };
        self.unmark();
        let log = self.data.join(logfile::FILE);
        let log = if log.exists() {
            format!(" The log is {}.", self.shown(&log))
        } else {
            String::new()
        };
        if trouble.is_empty() {
            format!("{said}{log}")
        } else {
            format!("{said} But: {}.{log}", trouble.join("; "))
        }
    }

    /// The tray as it was, 1.x's or ours.
    fn start_face(&self, journal: &Journal) {
        if !journal.tray {
            return;
        }
        let launcher = self.programs.join(OLD_LAUNCHER);
        let (program, args): (_, &[&str]) = if launcher.exists() {
            (launcher, &["tray"])
        } else if self.programs.join(APP).exists() {
            let args: &[&str] = if journal.open { &[] } else { &["--hidden"] };
            (self.programs.join(APP), args)
        } else {
            (self.programs.join(DAEMON), &["tray"])
        };
        if let Err(why) = self.system.start(&program, args) {
            logfile::line(&format!("setup: the old tray did not start: {why}"));
        }
    }

    /// An installation that was cut off, by a shutdown perhaps, is ended before the next begins.
    fn recover(&self) {
        let Some(journal) = Journal::read(&self.programs) else {
            return;
        };
        logfile::line("setup: an installation before this one was cut off");
        // Once the new daemon was started, all its programs were there: they stay.
        if !journal.started
            && let Err(why) = files::move_back(&self.programs, &journal)
        {
            logfile::line(&format!("setup: {why}"));
        }
        Journal::remove(&self.programs);
    }

    /// Ends everything and takes away what an installation wrote; the script deletes the files after it.
    fn remove(&self) -> Result<String, String> {
        let program = self.programs.join(DAEMON);
        let data = self.data.as_os_str();
        let args = ["connect", "--remove", "all", "--data"].map(AsRef::as_ref);
        let args: Vec<_> = args.into_iter().chain([data]).collect();
        if let Err(why) = self.system.run(&program, &args, Duration::from_secs(120)) {
            logfile::line(&format!("setup: Claude Code keeps its entry: {why}"));
        }
        // Whatever does not end or go: the rest goes all the same.
        for step in [
            self.end_faces(),
            self.stop_daemon(&program),
            entries::remove(self.system, &self.names, &self.programs),
        ] {
            if let Err(why) = step {
                logfile::line(&format!("setup: {why}"));
            }
        }
        self.clear_programs();
        for folder in self.names.window_folders() {
            let _ = files::patiently(|| files::gone(std::fs::remove_dir_all(&folder)));
        }
        if self.flags.delete_data {
            files::patiently(|| files::gone(std::fs::remove_dir_all(&self.data)))
                .map_err(|e| format!("{} could not be deleted: {e}", self.shown(&self.data)))?;
            return Ok("The logins and the history are deleted.".to_owned());
        }
        Ok(format!(
            "The logins and the history of the browsers stay in {}.",
            self.shown(&self.data)
        ))
    }

    /// A path as the person can paste it into the Explorer. The installer reads the words of a step in an
    /// old character set, in which the name of the person may not be there.
    fn shown(&self, path: &Path) -> String {
        match path.strip_prefix(&self.names.home) {
            Ok(rest) => format!(r"%USERPROFILE%\{}", rest.display()),
            Err(_) => path.display().to_string(),
        }
    }

    /// The file that tells bridges to wait for the next daemon. It ages, so it is written anew.
    fn mark(&self) {
        if self.data.exists() {
            let _ = std::fs::write(self.data.join(UPDATING), &self.version);
        }
    }

    fn unmark(&self) {
        let _ = std::fs::remove_file(self.data.join(UPDATING));
    }
}
