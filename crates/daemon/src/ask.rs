//! The command line's way to its daemon: with the owner's token, which goes only to a daemon that proved
//! itself.

use std::path::{Path, PathBuf};
use std::time::Duration;

use anyhow::{Context, anyhow, bail};
use hyper::Method;
use serde_json::Value;

use crate::link::{Link, Lost, Trust};
use crate::lock;
use crate::proof::Owner;

const PATIENCE: Duration = Duration::from_secs(45);
/// A daemon that runs answers sooner, unless it is about to end.
const SOON: Duration = Duration::from_secs(10);

pub(crate) struct Ask {
    data: PathBuf,
    link: Link,
    start: bool,
}

impl Ask {
    /// Asks the daemon that runs, or one that is started for it.
    pub(crate) fn starting(data: &Path) -> Ask {
        let link = Link::starting(Trust::Folder(data.to_path_buf()), crate::spawn::serve).at_once();
        Ask {
            data: data.to_path_buf(),
            link,
            start: true,
        }
    }

    /// Asks only a daemon that runs.
    pub(crate) fn running(data: &Path) -> Ask {
        let none = |_: &Path| Err(std::io::Error::other("none runs"));
        Ask {
            data: data.to_path_buf(),
            link: Link::starting(Trust::Folder(data.to_path_buf()), none).at_once(),
            start: false,
        }
    }

    /// What the daemon says of itself: it answers, and it is the one of this folder.
    pub(crate) async fn health(&self) -> anyhow::Result<Value> {
        self.send(Method::GET, "/api/v1/health", None).await
    }

    /// A request as the owner.
    pub(crate) async fn owner(
        &self,
        method: Method,
        path: &str,
        body: Option<&Value>,
    ) -> anyhow::Result<Value> {
        // The first start of a daemon makes the token.
        self.health().await?;
        let owner = Owner::read(&self.data).context("owner.token")?;
        let owner = owner.ok_or_else(|| anyhow!("the data folder has no owner.token"))?;
        self.link.bearer(owner.token());
        self.send(method, path, body).await
    }

    async fn send(
        &self,
        method: Method,
        path: &str,
        body: Option<&Value>,
    ) -> anyhow::Result<Value> {
        if !self.start && !lock::is_held(&self.data) {
            bail!("no daemon runs on {}", self.data.display());
        }
        let patience = if self.start { PATIENCE } else { SOON };
        match self.link.send(method, path, body, patience).await {
            Ok(answer) if answer.status.is_success() => Ok(answer.json().unwrap_or(Value::Null)),
            Ok(answer) => bail!("{}", answer.error()),
            Err(Lost::Before(why)) => bail!("{why}{}", self.log_says()),
            Err(Lost::After) => bail!("the daemon ended while it worked on this"),
        }
    }

    /// The end of the log, for a daemon that does not come up.
    fn log_says(&self) -> String {
        let log = std::fs::read(self.data.join("daemon.log")).unwrap_or_default();
        let log = String::from_utf8_lossy(&log[log.len().saturating_sub(4000)..]).into_owned();
        let last: Vec<_> = log.lines().rev().take(3).collect();
        match last.is_empty() || !self.start {
            true => String::new(),
            false => format!(
                "; daemon.log ends with:\n  {}",
                last.into_iter().rev().collect::<Vec<_>>().join("\n  ")
            ),
        }
    }
}
