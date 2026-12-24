//! Which places there are, and what is in one.

use std::io::ErrorKind;
use std::time::Duration;

use crate::line::{Line, SERVER, Wanted};
use crate::shell::{self, SKILL_MARK, looked};
use crate::system::{Cmd, Secret};
use crate::text::{batch_problem, join, lines, same_path, text};
use crate::{Connector, Place, State};

/// How long one place has when all are looked at.
pub(crate) const LOOK: Duration = Duration::from_secs(10);

#[derive(Clone)]
pub(crate) struct Spot {
    pub(crate) id: String,
    pub(crate) name: String,
    /// The client label of its line, which also names its key file.
    pub(crate) label: String,
    pub(crate) distro: Option<String>,
    /// Another distribution with the same label, and so the same key file.
    pub(crate) twin: Option<String>,
    pub(crate) runs: bool,
}

#[derive(Clone, Copy, PartialEq)]
pub(crate) enum Skill {
    None,
    Ours,
    Other,
}

pub(crate) struct Seen {
    pub(crate) spot: Spot,
    pub(crate) claude: Option<String>,
    pub(crate) line: Option<Line>,
    /// Why the config could not be read, so that nobody knows whether it has a line.
    pub(crate) unread: Option<String>,
    pub(crate) skill: Skill,
    /// Whether programs of Windows can be started there.
    pub(crate) interop: bool,
    pub(crate) wanted: Wanted,
}

impl Seen {
    pub(crate) fn ours(&self) -> Option<&Line> {
        self.line.as_ref().filter(|line| self.wanted.is_ours(line))
    }
}

impl Connector {
    pub(crate) fn here(&self) -> Spot {
        let (id, name) = if self.windows {
            ("windows", "Claude Code on Windows")
        } else {
            ("linux", "Claude Code on Linux")
        };
        Spot {
            id: id.to_owned(),
            name: name.to_owned(),
            label: "claude-code".to_owned(),
            distro: None,
            twin: None,
            runs: true,
        }
    }

    /// The WSL distributions but the ones of Docker Desktop, from `wsl.exe`'s own lists.
    pub(crate) async fn distros(&self) -> Result<Vec<Spot>, String> {
        let (all, on) = futures::join!(
            self.system.run(shell::wsl(&["-l", "-q"]), LOOK),
            self.system
                .run(shell::wsl(&["-l", "--running", "-q"]), LOOK),
        );
        // It fails when none runs.
        let on = on.map(|out| lines(&out)).unwrap_or_default();
        let mut names = lines(&all?);
        names.retain(|name| !name.to_lowercase().starts_with("docker-desktop"));
        let twin = |name: &String| {
            let same =
                |other: &&String| *other != name && shell::label(other) == shell::label(name);
            names.iter().find(same).cloned()
        };
        Ok(names
            .iter()
            .map(|name| Spot {
                id: format!("wsl:{name}"),
                name: format!("Claude Code in {name}"),
                label: shell::label(name),
                distro: Some(name.clone()),
                twin: twin(name),
                runs: on.contains(name),
            })
            .collect())
    }

    pub(crate) async fn look(&self, spot: Spot, limit: Duration) -> Result<Seen, String> {
        let mut seen = Seen {
            claude: None,
            line: None,
            unread: None,
            skill: Skill::None,
            interop: true,
            wanted: self.wanted(&spot),
            spot,
        };
        if self.windows && seen.spot.distro.is_none() {
            self.look_at_files(&mut seen);
            return Ok(seen);
        }
        let cmd = self.script(
            &seen.spot,
            shell::LOOK,
            "look",
            std::slice::from_ref(&self.program),
        );
        let mut found = looked(&self.system.run(cmd, limit).await?);
        let mut value = |name: &str| found.values.remove(name).filter(|v| !v.is_empty());
        seen.claude = value("claude");
        seen.skill = match value("skill").as_deref() {
            Some("ours") => Skill::Ours,
            Some("other") => Skill::Other,
            _ => Skill::None,
        };
        if seen.spot.distro.is_some() {
            seen.interop = value("interop").as_deref() == Some("1");
            seen.wanted.program = value("program")
                .filter(|path| path.starts_with('/'))
                .unwrap_or_else(|| shell::mounted(&self.program));
        }
        seen.line = found.line;
        seen.unread = found.unread;
        Ok(seen)
    }

    fn look_at_files(&self, seen: &mut Seen) {
        seen.claude = self.claude_on_windows();
        match self.system.read(&self.config_file()) {
            Ok(config) => match Line::read(&text(&config)) {
                Ok(line) => seen.line = line,
                Err(why) => seen.unread = Some(why),
            },
            Err(e) if e.kind() == ErrorKind::NotFound => {}
            Err(e) => seen.unread = Some(e.to_string()),
        }
        if let Ok(skill) = self.system.read(&self.skill_file()) {
            seen.skill = if String::from_utf8_lossy(&skill).contains(SKILL_MARK) {
                Skill::Ours
            } else {
                Skill::Other
            };
        }
    }

    /// Where the installers put it comes before the PATH, which may be older than Claude Code.
    fn claude_on_windows(&self) -> Option<String> {
        let own = join(true, &self.system.home(), &[".local", "bin", "claude.exe"]);
        if self.system.exists(&own) {
            return Some(own);
        }
        self.system.find("claude").or_else(|| {
            let npm = join(true, &self.system.var("APPDATA")?, &["npm", "claude.cmd"]);
            self.system.exists(&npm).then_some(npm)
        })
    }

    fn config_file(&self) -> String {
        let folder = self.system.var("CLAUDE_CONFIG_DIR");
        let folder = folder.unwrap_or_else(|| self.system.home());
        join(self.windows, &folder, &[".claude.json"])
    }

    /// The skill of the Claude Code on Windows itself.
    pub(crate) fn skill_file(&self) -> String {
        let folder = self.system.var("CLAUDE_CONFIG_DIR");
        let folder =
            folder.unwrap_or_else(|| join(self.windows, &self.system.home(), &[".claude"]));
        join(self.windows, &folder, &["skills", SERVER, "SKILL.md"])
    }

    fn wanted(&self, spot: &Spot) -> Wanted {
        let usual = join(self.windows, &self.system.home(), &[".durablebrowsers"]);
        Wanted {
            windows: self.windows,
            wsl: spot.distro.is_some(),
            program: self.program.clone(),
            key_file: join(
                self.windows,
                &self.data,
                &["clients", &format!("{}.key", spot.label)],
            ),
            data: (!same_path(self.windows, &self.data, &usual)).then(|| self.data.clone()),
            label: spot.label.clone(),
        }
    }

    pub(crate) fn script(&self, spot: &Spot, body: &str, name: &str, args: &[String]) -> Cmd {
        shell::script(
            spot.distro.as_deref(),
            &self.system.home(),
            body,
            name,
            args,
        )
    }

    /// `claude` of a place with these arguments.
    pub(crate) fn claude(&self, seen: &Seen, args: Vec<String>) -> Result<Cmd, String> {
        let claude = seen
            .claude
            .as_deref()
            .ok_or_else(|| no_claude(&seen.spot))?;
        if !self.windows || seen.spot.distro.is_some() {
            return Ok(self.script(&seen.spot, shell::RUN, claude, &args));
        }
        match batch_problem(claude, &args) {
            Some(why) => Err(why),
            None => Ok(Cmd {
                program: claude.to_owned(),
                args,
                dir: Some(self.system.home()),
                ..Cmd::default()
            }),
        }
    }

    /// The key in the key file of a place; none when there is no file or no key in it.
    pub(crate) fn held(&self, seen: &Seen) -> Option<Secret> {
        let file = self.system.read(&seen.wanted.key_file).ok()?;
        let key = Secret::new(String::from_utf8(file).ok()?.trim());
        key.id().is_some().then_some(key)
    }

    /// What this program cannot put right by itself, with what to do.
    pub(crate) fn hindrance(&self, seen: &Seen) -> Option<String> {
        let spot = &seen.spot;
        let distro = spot.distro.as_deref().unwrap_or_default();
        if seen.claude.is_none() {
            return Some(no_claude(spot));
        }
        if !seen.interop {
            return Some(format!(
                "{distro} cannot start programs of Windows, and the bridge is one. Add the lines \
                 \"[interop]\" and \"enabled=true\" to /etc/wsl.conf there, run `wsl --shutdown` in Windows, \
                 then connect again."
            ));
        }
        if let Some(why) = &seen.unread {
            return Some(format!(
                "Claude Code's config could not be read, so it is not known whether it has a line {SERVER}: \
                 {why}. Repair the file, then connect again."
            ));
        }
        if let Some(line) = seen.line.as_ref().filter(|line| !seen.wanted.is_ours(line)) {
            return Some(format!(
                "Claude Code has a line {SERVER} that is not from this durablebrowsers ({}); it was left as it \
                 is. To replace it, run `claude mcp remove --scope user {SERVER}` there and connect again.",
                line.display()
            ));
        }
        if let (Some(twin), None) = (&spot.twin, &seen.line) {
            return Some(format!(
                "{distro} and {twin} would share one key file, because their names differ only in signs. \
                 Rename one of them (`wsl --export` and `wsl --import`), then connect again."
            ));
        }
        None
    }

    /// What is wrong with a line of ours and its key file.
    fn wrong(&self, seen: &Seen, line: &Line) -> Option<String> {
        seen.wanted.wrong(line).or_else(|| {
            let file = &seen.wanted.key_file;
            if !self.system.exists(file) {
                Some(format!("its key file {file} is gone"))
            } else if self.held(seen).is_none() {
                Some(format!("its key file {file} holds no key"))
            } else {
                None
            }
        })
    }

    /// None where there is no Claude Code.
    pub(crate) fn place(&self, seen: &Seen) -> Option<Place> {
        seen.claude.as_ref()?;
        let hindrance = self.hindrance(seen);
        let (state, said) = match (seen.ours(), hindrance) {
            (None, why) if seen.unread.is_none() => (State::Missing, why),
            (_, Some(why)) => (State::Broken, Some(why)),
            (Some(line), None) => match self.wrong(seen, line) {
                Some(why) => (
                    State::Broken,
                    Some(format!("{why}. Connect again to repair it.")),
                ),
                None => (State::Connected, None),
            },
            (None, None) => (State::Missing, None),
        };
        Some(Place::new(&seen.spot, state, said.unwrap_or_default()))
    }
}

fn no_claude(spot: &Spot) -> String {
    match &spot.distro {
        Some(distro) => format!(
            "Claude Code was not found in {distro}. Install it there \
             (curl -fsSL https://claude.ai/install.sh | bash), then connect again."
        ),
        None => "Claude Code was not found on this machine. Install it (https://claude.com/claude-code), \
                 then connect again."
            .to_owned(),
    }
}
