//! Where Claude Code is on this computer, and setting it up there: `durablebrowsers connect` does the work.

use std::ffi::OsString;
use std::path::PathBuf;
use std::time::Duration;

use serde::{Deserialize, Serialize};

use crate::child;

/// It asks Claude Code in every WSL distribution, one of which may have to start first.
const LIMIT: Duration = Duration::from_secs(120);

#[derive(Clone, Debug, Deserialize, Serialize, PartialEq, Eq)]
pub(crate) struct Agent {
    /// `windows` or `wsl:<distribution>`.
    #[serde(rename = "where")]
    pub(crate) place: String,
    pub(crate) name: String,
    pub(crate) state: State,
    pub(crate) said: String,
}

#[derive(Clone, Copy, Debug, Deserialize, Serialize, PartialEq, Eq)]
#[serde(rename_all = "lowercase")]
pub(crate) enum State {
    Connected,
    Missing,
    Broken,
}

/// Both may take seconds: they run on a thread where that is allowed.
pub(crate) trait Agents: Send + Sync {
    fn list(&self) -> Result<Vec<Agent>, String>;
    fn connect(&self, place: &str) -> Result<Agent, String>;
}

/// Asks the daemon's program.
pub(crate) struct Program {
    pub(crate) path: PathBuf,
    pub(crate) data: PathBuf,
}

impl Program {
    fn ask(&self, place: Option<&str>) -> Result<Vec<Agent>, String> {
        let mut args: Vec<OsString> = vec!["connect".into(), "--json".into()];
        args.extend(["--data".into(), self.data.clone().into()]);
        if let Some(place) = place {
            args.extend(["--".into(), place.into()]);
        }
        read(&child::run(&self.path, &args, LIMIT)?)
    }
}

impl Agents for Program {
    fn list(&self) -> Result<Vec<Agent>, String> {
        self.ask(None)
    }

    fn connect(&self, place: &str) -> Result<Agent, String> {
        let found = self.ask(Some(place))?;
        let one = found.into_iter().find(|agent| agent.place == place);
        one.ok_or_else(|| "Claude Code is not there any more".to_owned())
    }
}

fn read(said: &str) -> Result<Vec<Agent>, String> {
    #[derive(Deserialize)]
    struct Said {
        agents: Vec<Agent>,
    }
    let said: Said = serde_json::from_str(said)
        .map_err(|e| format!("durablebrowsers connect answered something else: {e}"))?;
    Ok(said.agents)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_agent_is_told_in_the_words_of_the_page() {
        let agent = Agent {
            place: "wsl:Ubuntu".into(),
            name: "Claude Code in Ubuntu".into(),
            state: State::Missing,
            said: "Not connected yet".into(),
        };
        let told = serde_json::to_value(agent).unwrap();
        let want = serde_json::json!({
            "where": "wsl:Ubuntu",
            "name": "Claude Code in Ubuntu",
            "state": "missing",
            "said": "Not connected yet",
        });
        assert_eq!(told, want);
        let said = serde_json::json!({ "agents": [want] }).to_string();
        assert_eq!(read(&said).unwrap()[0].place, "wsl:Ubuntu");
        assert!(read("").is_err());
    }
}
