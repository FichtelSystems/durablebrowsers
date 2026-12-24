//! Claude Code set up to reach durablebrowsers: on Windows, in each WSL distribution, or on Linux itself.
//!
//! A setup is a key in a file, one line in Claude Code's config that starts the bridge, and a skill. What
//! 1.x wrote is the same and counts as connected.

mod ask;
mod heard;
mod line;
mod look;
mod os;
mod setup;
mod shell;
mod system;
mod text;

use std::path::Path;
use std::sync::Arc;

use futures::future::join_all;
use serde::Serialize;
use tokio::sync::Mutex;

pub use os::Os;
pub use system::{Cmd, KeyState, Keys, Secret, System, Talk};

use look::{LOOK, Seen, Spot};
use setup::RUN;
use text::hide;

/// One Claude Code on this computer.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct Place {
    /// `windows`, `linux` or `wsl:<distribution>`.
    #[serde(rename = "where")]
    pub id: String,
    pub name: String,
    pub state: State,
    /// What is wrong and what to do; empty when there is nothing to say.
    pub said: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum State {
    Connected,
    /// Claude Code is there, a line of ours is not.
    Missing,
    /// A line of ours is there and does not work, or the config cannot be read.
    Broken,
}

impl Place {
    fn new(spot: &Spot, state: State, said: String) -> Place {
        Place {
            id: spot.id.clone(),
            name: spot.name.clone(),
            state,
            said: hide(&said),
        }
    }
}

/// What is wrong and what to do, in words that hold no secret.
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
#[error("{0}")]
pub struct Error(String);

impl Error {
    fn new(words: impl AsRef<str>) -> Error {
        Error(hide(words.as_ref()))
    }
}

/// Let its calls run to their end: one that is dropped halfway undoes nothing.
pub struct Connector {
    system: Arc<dyn System>,
    keys: Arc<dyn Keys>,
    windows: bool,
    program: String,
    data: String,
    /// One change at a time.
    turn: Mutex<()>,
}

impl Connector {
    /// `program` is the `durablebrowsers` that Claude Code starts, `data` the daemon's data folder; both
    /// absolute.
    pub fn new(
        system: Arc<dyn System>,
        keys: Arc<dyn Keys>,
        program: &Path,
        data: &Path,
    ) -> Connector {
        // The long form that `canonicalize` gives on Windows is no path for WSL or for Claude Code.
        let plain = |path: &Path| {
            let path = path.to_string_lossy();
            path.strip_prefix(r"\\?\").unwrap_or(&path).to_owned()
        };
        Connector {
            windows: system.windows(),
            system,
            keys,
            program: plain(program),
            data: plain(data),
            turn: Mutex::new(()),
        }
    }

    /// Every place where Claude Code is, looked at without running it. A distribution that is stopped is
    /// left out, because looking would start it; `connect` takes its id all the same.
    pub async fn places(&self) -> Vec<Place> {
        let all = self.look_around().await;
        all.iter().filter_map(|seen| self.place(seen)).collect()
    }

    /// Sets a place up, or puts right what is wrong there, and tries it for real. What was done, a line
    /// each. Doing it again changes nothing.
    pub async fn connect(&self, id: &str) -> Result<Vec<String>, Error> {
        let _turn = self.turn.lock().await;
        let seen = self.find(id).await?;
        if let Some(why) = self.hindrance(&seen) {
            return Err(Error::new(why));
        }
        let mut did = self.set_up(&seen, false).await.map_err(Error::new)?;
        if did.is_empty() {
            did.push("everything was in place".to_owned());
        }
        did.push(format!("tried: {} reaches durablebrowsers", seen.spot.name));
        Ok(shown(did))
    }

    /// Takes the line, the skill and the key away. What was done, a line each.
    pub async fn remove(&self, id: &str) -> Result<Vec<String>, Error> {
        let _turn = self.turn.lock().await;
        let seen = self.find(id).await?;
        let mut did = self.take_away(&seen).await.map_err(Error::new)?;
        if did.is_empty() {
            did.push("there was nothing to remove".to_owned());
        }
        Ok(shown(did))
    }

    /// Tries every line of ours for real and makes right what does not work. Gives the places where
    /// something was done or still does not work; never adds a line where there is none, nor a key in place
    /// of one that was revoked.
    pub async fn repair(&self) -> Vec<(Place, Vec<String>)> {
        let _turn = self.turn.lock().await;
        let all = self.look_around().await;
        let ours = all
            .iter()
            .filter(|seen| seen.ours().is_some() && seen.claude.is_some());
        let mended = join_all(ours.map(|seen| self.mend(seen))).await;
        mended.into_iter().flatten().collect()
    }

    async fn mend(&self, seen: &Seen) -> Option<(Place, Vec<String>)> {
        let result = match self.hindrance(seen) {
            Some(why) => Err(why),
            None => self.set_up(seen, true).await,
        };
        match result {
            Ok(did) if did.is_empty() => None,
            Ok(did) => Some((
                Place::new(&seen.spot, State::Connected, String::new()),
                shown(did),
            )),
            Err(why) => Some((Place::new(&seen.spot, State::Broken, why), Vec::new())),
        }
    }

    async fn look_around(&self) -> Vec<Seen> {
        let distros = async {
            if !self.windows {
                return Vec::new();
            }
            self.distros().await.unwrap_or_else(|why| {
                tracing::debug!("no WSL distributions: {why}");
                Vec::new()
            })
        };
        // This machine does not wait for wsl.exe.
        let (here, there) = futures::join!(self.glance(self.here()), async {
            join_all(distros.await.into_iter().map(|spot| self.glance(spot))).await
        });
        std::iter::once(here).chain(there).flatten().collect()
    }

    async fn glance(&self, spot: Spot) -> Option<Seen> {
        if !spot.runs {
            tracing::debug!("{} is left out: it is stopped", spot.id);
            return None;
        }
        let id = spot.id.clone();
        match self.look(spot, LOOK).await {
            Ok(seen) => Some(seen),
            Err(why) => {
                tracing::warn!("{id} is left out: {}", hide(&why));
                None
            }
        }
    }

    async fn find(&self, id: &str) -> Result<Seen, Error> {
        let here = self.here();
        let spot = if id == here.id {
            here
        } else {
            let all = match self.windows && id.starts_with("wsl:") {
                true => self.distros().await.map_err(|why| {
                    Error::new(format!(
                        "WSL did not list its distributions: {why}. Run `wsl -l` to see why."
                    ))
                })?,
                false => Vec::new(),
            };
            let known = || {
                let ids: Vec<_> = all.iter().map(|spot| spot.id.as_str()).collect();
                [&[here.id.as_str()], ids.as_slice()].concat().join(", ")
            };
            match all.iter().find(|spot| spot.id == id) {
                Some(spot) => spot.clone(),
                None => {
                    return Err(Error::new(format!(
                        "There is no place {id:?} here. There is: {}.",
                        known()
                    )));
                }
            }
        };
        let name = spot.name.clone();
        self.look(spot, RUN).await.map_err(|why| {
            Error::new(format!(
                "{name} could not be looked at: {why}. Nothing was changed; try again."
            ))
        })
    }
}

fn shown(did: Vec<String>) -> Vec<String> {
    did.iter().map(|line| hide(line)).collect()
}
