//! Setting one place up, with every step undone when a later one fails.

use std::io::ErrorKind;
use std::time::Duration;

use crate::Connector;
use crate::ask::ask;
use crate::line::{self, Line, SERVER};
use crate::look::{Seen, Skill};
use crate::shell;
use crate::system::{Cmd, KeyState};
use crate::text::text;

const SKILL: &str = include_str!("../skill/SKILL.md");

pub(crate) const RUN: Duration = Duration::from_secs(30);
/// Longer than the bridge waits for its daemon, so that its own words arrive.
const TRY: Duration = Duration::from_secs(60);

/// What a setup did, a line each; empty when everything was in place.
pub(crate) type Did = Vec<String>;

/// What a setup changed, for taking it back.
#[derive(Default)]
struct Changed {
    /// The key file as it was; the inner none is no file.
    file: Option<Option<Vec<u8>>>,
    key: Option<String>,
    /// The line as it was; the inner none is no line.
    line: Option<Option<Line>>,
    skill: bool,
}

pub(crate) enum Removed {
    None,
    Other,
    Gone,
}

impl Connector {
    /// Puts right what is not, and tries it. `mending` brings nothing back that somebody may have taken away:
    /// no skill where there is none, no key for a revoked one.
    pub(crate) async fn set_up(&self, seen: &Seen, mending: bool) -> Result<Did, String> {
        let mut changed = Changed::default();
        let mut did = Did::new();
        match self.steps(seen, mending, &mut changed, &mut did).await {
            Ok(()) => Ok(did),
            Err(why) => {
                let undone = self.undo(seen, changed).await;
                Err(if undone.is_empty() {
                    why
                } else {
                    format!("{why} Undone: {}.", undone.join("; "))
                })
            }
        }
    }

    async fn steps(
        &self,
        seen: &Seen,
        mending: bool,
        changed: &mut Changed,
        did: &mut Did,
    ) -> Result<(), String> {
        self.set_key(seen, mending, changed, did).await?;
        let line = self.set_line(seen, changed, did).await?;
        if !(mending && seen.skill == Skill::None) {
            self.set_skill(seen, changed, did).await?;
        }
        self.try_line(seen, &line).await.map_err(|why| {
            format!(
                "{} does not reach durablebrowsers: {}. `durablebrowsers doctor` says more.",
                seen.spot.name,
                why.trim_end_matches('.')
            )
        })
    }

    async fn set_key(
        &self,
        seen: &Seen,
        mending: bool,
        changed: &mut Changed,
        did: &mut Did,
    ) -> Result<(), String> {
        let file = &seen.wanted.key_file;
        let before = match self.system.read(file) {
            Ok(before) => Some(before),
            Err(e) if e.kind() == ErrorKind::NotFound => None,
            Err(e) => return Err(format!("The key file {file} could not be read: {e}.")),
        };
        if let Some(key) = self.held(seen) {
            let state = self.keys.check(&key).await;
            match state.map_err(|e| format!("The key could not be checked: {e}."))? {
                KeyState::Works => return Ok(()),
                KeyState::Revoked if mending => {
                    return Err(format!(
                        "Its key was revoked, so it was not repaired. `durablebrowsers connect {}` makes a new one.",
                        seen.spot.id
                    ));
                }
                KeyState::Revoked | KeyState::Unknown => {}
            }
        }
        let key = self.keys.make(&seen.spot.name).await;
        let key = key.map_err(|e| format!("No key could be made: {e}."))?;
        changed.key = key.id();
        if changed.key.is_none() {
            return Err("No key could be made: the new one has not the form of a key.".to_owned());
        }
        changed.file = Some(before);
        self.system
            .write(file, format!("{}\n", key.text()).as_bytes(), true)
            .map_err(|e| format!("The key file {file} could not be written: {e}."))?;
        did.push(format!("a new key in {file}"));
        Ok(())
    }

    /// Gives the line that is in the config at the end.
    async fn set_line(
        &self,
        seen: &Seen,
        changed: &mut Changed,
        did: &mut Did,
    ) -> Result<Line, String> {
        let wrong = match &seen.line {
            Some(line) => match seen.wanted.wrong(line) {
                None => return Ok(line.clone()),
                wrong => wrong,
            },
            None => None,
        };
        if let Some(before) = &seen.line {
            if !before.plain() {
                let extra = before.extra().join(", ");
                return Err(format!(
                    "The line {SERVER} has to be written anew, but holds values of your own ({extra}) that would \
                     be lost. Run `claude mcp remove --scope user {SERVER}` there, then connect again.",
                    extra = if extra.is_empty() {
                        "arguments"
                    } else {
                        &extra
                    }
                ));
            }
            self.run_claude(seen, line::remove())
                .await
                .map_err(|e| format!("The old line could not be removed from Claude Code: {e}."))?;
        }
        changed.line = Some(seen.line.clone());
        self.run_claude(seen, seen.wanted.line().add())
            .await
            .map_err(|e| format!("Claude Code did not take the line: {e}."))?;
        let now = self.look(seen.spot.clone(), RUN).await?;
        let Some(line) = now.ours().filter(|line| now.wanted.wrong(line).is_none()) else {
            return Err(
                "`claude mcp add` ran, but Claude Code's config has no line of ours.".to_owned(),
            );
        };
        did.push(match wrong {
            Some(wrong) => format!(
                "the line in Claude Code made right ({wrong}): {}",
                line.display()
            ),
            None => format!("the line in Claude Code: {}", line.display()),
        });
        Ok(line.clone())
    }

    async fn run_claude(&self, seen: &Seen, args: Vec<String>) -> Result<(), String> {
        let run = self.system.run(self.claude(seen, args)?, RUN);
        run.await.map(drop)
    }

    async fn set_skill(
        &self,
        seen: &Seen,
        changed: &mut Changed,
        did: &mut Did,
    ) -> Result<(), String> {
        let wrong = |e: String| format!("The skill could not be written: {e}.");
        let what = if self.windows && seen.spot.distro.is_none() {
            let file = self.skill_file();
            if seen.skill == Skill::Other {
                "other".to_owned()
            } else if self
                .system
                .read(&file)
                .is_ok_and(|now| now == SKILL.as_bytes())
            {
                "same".to_owned()
            } else {
                let written = self.system.write(&file, SKILL.as_bytes(), false);
                written.map_err(|e| wrong(e.to_string()))?;
                "written".to_owned()
            }
        } else {
            let mut cmd = self.script(&seen.spot, shell::SKILL_WRITE, "skill", &[]);
            cmd.input = SKILL.as_bytes().to_vec();
            text(&self.system.run(cmd, RUN).await.map_err(wrong)?)
        };
        match what.trim() {
            "same" => {}
            "written" => {
                changed.skill = seen.skill == Skill::None;
                did.push("the skill durablebrowsers written".to_owned());
            }
            "other" => did.push(
                "a skill durablebrowsers of your own is there: it was left as it is".to_owned(),
            ),
            _ => return Err(wrong("nobody said it was".to_owned())),
        }
        Ok(())
    }

    /// Starts what Claude Code would start and asks the daemon something through it.
    async fn try_line(&self, seen: &Seen, line: &Line) -> Result<(), String> {
        if !shell::names_fit(line) {
            return Err("the line sets a variable whose name is none: it is not run".to_owned());
        }
        let cmd = match &seen.spot.distro {
            Some(distro) => shell::bridge(distro, line, self.system.var(line::WSLENV))?,
            None => Cmd {
                program: line.command.clone(),
                args: line.args.clone(),
                env: line.env.clone().into_iter().collect(),
                dir: Some(self.system.home()),
                ..Cmd::default()
            },
        };
        ask(self.system.talk(cmd)?, TRY).await
    }

    async fn undo(&self, seen: &Seen, changed: Changed) -> Vec<String> {
        let mut undone = Vec::new();
        let mut say = |ok: bool, done: &str, not: &str| {
            undone.push(if ok { done } else { not }.to_owned());
        };
        if changed.skill {
            let ok = matches!(
                self.remove_skill(seen, Skill::Ours).await,
                Ok(Removed::Gone)
            );
            say(ok, "the skill removed", "the skill could not be removed");
        }
        if let Some(before) = changed.line {
            // Nothing to remove when it was the adding that failed.
            let _ = self.run_claude(seen, line::remove()).await;
            match before {
                None => {
                    let now = self.look(seen.spot.clone(), RUN).await;
                    let ok = now.is_ok_and(|now| now.unread.is_none() && now.line.is_none());
                    say(ok, "no line left", "the line could not be removed");
                }
                Some(before) => say(
                    self.run_claude(seen, before.add()).await.is_ok(),
                    "the old line put back",
                    "the old line could not be put back",
                ),
            }
        }
        if let Some(before) = changed.file {
            let file = &seen.wanted.key_file;
            let ok = match before {
                Some(before) => self.system.write(file, &before, true),
                None => self.system.remove(file),
            };
            say(
                ok.is_ok(),
                "the key file as it was",
                "the key file could not be put back",
            );
        }
        if let Some(id) = changed.key {
            say(
                self.keys.revoke(&id).await.is_ok(),
                "the new key revoked",
                &format!("the new key {id} could not be revoked"),
            );
        }
        undone
    }

    /// Deletes our skill; one that is not ours stays.
    pub(crate) async fn remove_skill(&self, seen: &Seen, now: Skill) -> Result<Removed, String> {
        if self.windows && seen.spot.distro.is_none() {
            return match now {
                Skill::None => Ok(Removed::None),
                Skill::Other => Ok(Removed::Other),
                Skill::Ours => {
                    let file = self.skill_file();
                    self.system.remove(&file).map_err(|e| e.to_string())?;
                    // It stays when somebody put more into it.
                    let _ = self.system.remove(file.trim_end_matches("\\SKILL.md"));
                    Ok(Removed::Gone)
                }
            };
        }
        let cmd = self.script(&seen.spot, shell::SKILL_REMOVE, "skill", &[]);
        match text(&self.system.run(cmd, RUN).await?).trim() {
            "none" => Ok(Removed::None),
            "other" => Ok(Removed::Other),
            "removed" => Ok(Removed::Gone),
            _ => Err("nobody said it was removed".to_owned()),
        }
    }

    pub(crate) async fn take_away(&self, seen: &Seen) -> Result<Did, String> {
        if let Some(why) = &seen.unread {
            return Err(format!(
                "Claude Code's config could not be read ({why}), so nothing was removed. Repair the file, then \
                 try again."
            ));
        }
        let mut did = Did::new();
        if seen.ours().is_some() {
            self.run_claude(seen, line::remove()).await.map_err(|e| {
                format!("The line could not be removed from Claude Code ({e}); its key stays.")
            })?;
            did.push("the line removed from Claude Code".to_owned());
        } else if let Some(line) = &seen.line {
            did.push(format!(
                "the line {SERVER} in Claude Code is not from this durablebrowsers ({}): it was left as it is",
                line.display()
            ));
        }
        let skill = self.remove_skill(seen, seen.skill).await;
        // Another distribution may use the key file under the same name.
        let shared = seen.spot.twin.is_some() && seen.ours().is_none();
        let file = &seen.wanted.key_file;
        if !shared && self.system.exists(file) {
            // Revoked before the file goes: the id is nowhere else, for a second try.
            if let Some(id) = self.held(seen).and_then(|key| key.id()) {
                self.keys
                    .revoke(&id)
                    .await
                    .map_err(|e| format!("The key {id} could not be revoked: {e}. Try again."))?;
            }
            self.system
                .remove(file)
                .map_err(|e| format!("The key file {file} could not be removed: {e}."))?;
            did.push(format!("the key revoked and {file} removed"));
        }
        match skill.map_err(|e| format!("The skill could not be removed: {e}. Try again."))? {
            Removed::None => {}
            Removed::Gone => did.push("the skill durablebrowsers removed".to_owned()),
            Removed::Other => did.push(
                "a skill durablebrowsers of your own is there: it was left as it is".to_owned(),
            ),
        }
        Ok(did)
    }
}
