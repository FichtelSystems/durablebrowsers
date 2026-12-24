//! Which programs of the installation run, and how they are ended. Only what lies in its folder is ever
//! touched, and never a bridge: an agent talks to it, and it goes on from the file that was moved away.

use std::path::Path;
use std::time::Duration;

use super::Setup;
use super::files::{self, Key};
use super::system::{Process, Value};
use crate::logfile;
use crate::names::{APP, same_path};

/// `durablebrowsers stop` waits up to 40 s for its browsers to write their logins.
const STOP: Duration = Duration::from_secs(60);
/// 1.x says it is stopped before its process has ended.
const END: Duration = Duration::from_secs(45);
const SHORT: Duration = Duration::from_secs(20);

#[derive(Debug, PartialEq, Eq)]
enum Role {
    Daemon,
    /// The tray and the window.
    Face,
    /// Bridges, and commands that end by themselves.
    Other,
}

fn role(process: &Process, data: &Path) -> Role {
    let name = process.program.file_name().unwrap_or_default();
    let name = name.to_string_lossy().to_lowercase();
    if name.starts_with("durablebrowsers-app") {
        return Role::Face;
    }
    if !name.starts_with("durablebrowsers") || works_elsewhere(&process.args, data) {
        return Role::Other;
    }
    match process.args.first().map(String::as_str) {
        _ if name.starts_with("durablebrowsersw") => Role::Face,
        Some("serve") => Role::Daemon,
        Some("tray" | "window") => Role::Face,
        _ => Role::Other,
    }
}

/// Whether it was told to work on another data folder.
fn works_elsewhere(args: &[String], data: &Path) -> bool {
    let mut args = args.iter();
    while let Some(arg) = args.next() {
        let folder = match arg.trim_start_matches('-').split_once('=') {
            Some(("data", folder)) => Some(folder),
            None if arg == "--data" || arg == "-data" => args.next().map(String::as_str),
            _ => None,
        };
        if let Some(folder) = folder {
            return !same_path(Path::new(folder), data);
        }
    }
    false
}

impl Setup<'_> {
    fn ours(&self, wanted: Role) -> Vec<Process> {
        let mut all = self.system.processes();
        all.retain(|process| {
            let folder = process.program.parent();
            process.pid != std::process::id()
                && folder.is_some_and(|folder| same_path(folder, &self.programs))
                && role(process, &self.data) == wanted
        });
        all
    }

    pub(super) fn daemons(&self) -> Vec<Process> {
        self.ours(Role::Daemon)
    }

    pub(super) fn faces(&self) -> Vec<Process> {
        self.ours(Role::Face)
    }

    pub(super) fn end_faces(&self) -> Result<(), String> {
        for process in self.faces() {
            self.system.end(&process)?;
        }
        Ok(())
    }

    /// Asks the daemon to end, which puts its browsers to sleep and writes their logins. One that hangs is
    /// ended, and its browsers go with it.
    pub(super) fn stop_daemon(&self, program: &Path) -> Result<(), String> {
        // Again when a bridge has started the next one in the meantime: that one has browsers too.
        for _ in 0..3 {
            let asked = self.daemons();
            if asked.is_empty() && self.system.daemon().is_none() {
                return Ok(());
            }
            let args = ["stop".as_ref(), "--data".as_ref(), self.data.as_os_str()];
            let said = self.system.run(program, &args, STOP);
            let patience = match &said {
                Ok(_) => END,
                Err(_) => Duration::from_secs(3),
            };
            let deadline = self.system.now() + patience;
            let runs = || self.daemons().iter().any(|daemon| asked.contains(daemon));
            while runs() && self.system.now() < deadline {
                self.system.pause(Duration::from_millis(200));
            }
            if let Err(why) = said {
                logfile::line(&format!("setup: stop: {why}"));
                break;
            }
        }
        for process in self.daemons() {
            logfile::line("setup: the daemon does not end and is ended");
            self.system.end(&process)?;
        }
        match self.system.daemon() {
            None => Ok(()),
            Some(version) => Err(format!(
                "another durablebrowsers ({version}) works on {} and could not be stopped",
                self.shown(&self.data)
            )),
        }
    }

    /// The new daemon, which may hang.
    pub(super) fn end_new_daemon(&self) {
        let program = self.programs.join(crate::names::DAEMON);
        if self.system.daemon().is_some() {
            let args = ["stop".as_ref(), "--data".as_ref(), self.data.as_os_str()];
            let _ = self.system.run(&program, &args, SHORT);
        }
        for process in self.daemons() {
            if let Err(why) = self.system.end(&process) {
                logfile::line(&format!("setup: {why}"));
            }
        }
    }

    /// Both versions end `start` once the daemon answers.
    pub(super) fn start_daemon(&self, program: &Path) -> Result<(), String> {
        let args = ["start".as_ref(), "--data".as_ref(), self.data.as_os_str()];
        self.system.run(program, &args, super::ANSWERS).map(drop)
    }

    /// 1.x prints `1.6.1`, 2.0 `durablebrowsers 2.0.0`.
    pub(super) fn version_of(&self, program: &Path) -> Result<String, String> {
        let said = self.system.run(program, &["version".as_ref()], SHORT)?;
        let version = said.lines().next().unwrap_or_default();
        let version = version.split_whitespace().next_back();
        version
            .map(str::to_owned)
            .ok_or_else(|| "the new program does not say its version".to_owned())
    }

    /// What is installed: as the program says, or the registry when it does not run.
    pub(super) fn installed_version(&self) -> Option<String> {
        let program = self.programs.join(crate::names::DAEMON);
        if !program.exists() {
            return None;
        }
        let version = self.version_of(&program).ok();
        Some(
            version
                .or_else(|| self.registered())
                .unwrap_or_else(|| "the old version".into()),
        )
    }

    fn registered(&self) -> Option<String> {
        let values = self.system.values(&self.names.uninstall_key()).ok()??;
        let value = values.iter().find(|value| value.name == "DisplayVersion")?;
        value.as_text()
    }

    /// An older daemon may not be able to read what a newer one wrote.
    pub(super) fn refuse_older(&self) -> Result<(), String> {
        let parse = |text: &str| semver::Version::parse(text).ok();
        let there = self.registered();
        match (there.as_deref().and_then(parse), parse(&self.version)) {
            (Some(there), Some(this)) if there > this && self.programs.join(APP).exists() => {
                Err(format!(
                    "durablebrowsers {there} is installed, which is newer than {this}. Nothing was changed."
                ))
            }
            _ => Ok(()),
        }
    }

    /// The keys that the installer's script writes, as they are now.
    pub(super) fn keys_as_they_are(&self) -> Result<Vec<Key>, String> {
        [self.names.uninstall_key(), self.names.product_key()]
            .into_iter()
            .map(|key| {
                let values = self.system.values(&key)?;
                Ok((key, values))
            })
            .collect()
    }

    pub(super) fn put_key_back(&self, key: &str, were: Option<&[Value]>) -> Result<(), String> {
        let Some(were) = were else {
            return self.system.remove_key(key);
        };
        for now in self.system.values(key)?.unwrap_or_default() {
            if !were.iter().any(|value| value.name == now.name) {
                self.system.unset(key, &now.name)?;
            }
        }
        were.iter()
            .try_for_each(|value| self.system.set(key, value))
    }

    /// Deletes the programs the script does not know of. One that runs for an agent cannot be deleted; it is
    /// moved to the temporary folder, so that nothing stays where the program was.
    pub(super) fn clear_programs(&self) {
        let mut files = files::leftovers(&self.programs);
        files.extend(crate::names::PROGRAMS.map(|name| self.programs.join(name)));
        // The uninstaller deletes itself and this program.
        files.retain(|file| {
            let name = file.file_name().unwrap_or_default();
            name != APP && name != crate::names::UNINSTALLER
        });
        for file in files {
            if files::gone(std::fs::remove_file(&file)).is_ok() {
                continue;
            }
            let name = file.file_name().unwrap_or_default().to_string_lossy();
            let away = format!("removed-{}-{name}", std::process::id());
            if let Err(e) = std::fs::rename(&file, std::env::temp_dir().join(away)) {
                logfile::line(&format!("setup: {name} stays: {e}"));
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_bridge_is_never_what_is_ended() {
        let data = Path::new(r"C:\Users\a\.durablebrowsers");
        let of = |name: &str, args: &str| {
            let process = Process {
                pid: 7,
                program: Path::new("/p").join(name),
                args: args.split_whitespace().map(str::to_owned).collect(),
            };
            role(&process, data)
        };
        assert_eq!(of("durablebrowsers.exe", "serve"), Role::Daemon);
        assert_eq!(
            of(
                "durablebrowsers.old-1.exe",
                r"serve --data c:/users/A/.durablebrowsers"
            ),
            Role::Daemon
        );
        assert_eq!(of("durablebrowsers.exe", "tray"), Role::Face);
        assert_eq!(of("durablebrowsers.exe", "window --with-tray"), Role::Face);
        assert_eq!(of("durablebrowsersw.exe", ""), Role::Face);
        assert_eq!(of("durablebrowsers-app.exe", "--hidden"), Role::Face);
        for other in [
            "mcp",
            "mcp --data x",
            "session ls",
            "",
            "serve --data=D:/try",
        ] {
            assert_eq!(of("durablebrowsers.exe", other), Role::Other, "{other}");
        }
        assert_eq!(of("durablebrowsers.old-2.exe", "mcp"), Role::Other);
        assert_eq!(of("chrome.exe", "serve"), Role::Other);
    }
}
