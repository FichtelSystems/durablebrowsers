//! A copy of a profile's logins, for a session that is not on it.

use std::sync::Arc;

use page::{Error, Kind, Logins};
use serde_json::Value;
use store::Kept;
use tokio::time::Instant;

use crate::keep::{renew, storages};
use crate::session::Session;
use crate::{Host, Result, START, stored};

pub(crate) struct Fork {
    logins: Value,
    /// Of the session that is open on the profile: what was filled there is in its logins.
    marks: String,
}

impl Host {
    /// Reads them from the profile's browser, which is started for it when it does not run. On the host's own
    /// time: a caller that hangs up must not cut a browser off.
    pub(crate) async fn fork_of(&self, profile: &str) -> Result<Fork> {
        let (host, profile) = (self.clone(), profile.to_string());
        let reading = tokio::spawn(async move { host.read_fork(&profile).await });
        reading.await.unwrap_or_else(|e| {
            Err(Error::new(
                Kind::Browser,
                format!("The daemon failed ({e}). Call again."),
            ))
        })
    }

    async fn read_fork(&self, profile: &str) -> Result<Fork> {
        let profile = self.profile(profile)?;
        let until = Instant::now() + START;
        let session = self.on_profile(&profile.id)?;
        let runs = |session: &Arc<Session>| session.runtime().filter(|r| r.lost().is_none());
        let mut running = session.as_ref().and_then(runs);
        let mut _turn = None;
        if running.is_none()
            && let Some(session) = &session
        {
            _turn = Some(session.turn(until).await?);
            // The call before this one may have woken it.
            running = runs(session);
            if running.is_none() {
                // One that broke still has the folder.
                self.sleep(session, "its profile was copied").await;
            }
        }
        let left = self.left(&profile.id, session.as_deref())?;
        let mut logins = Logins::kept(&left);
        match running {
            Some(runtime) => {
                logins.cookies = page::context_cookies(runtime.chrome.conn(), None).await?;
                renew(&mut logins.origins, storages(&runtime).await);
                runtime.tabs.unstore(&mut logins);
            }
            None => {
                let runtime = self.start_runtime("", Some(&profile.id), until).await?;
                if let Some(session) = &session {
                    self.remember(&session.id, &runtime.tabs);
                }
                let conn = runtime.chrome.conn();
                let put = page::put_context_cookies(conn, None, &logins.cookies).await;
                let cookies = page::context_cookies(conn, None).await;
                runtime.end().await;
                put?;
                logins.cookies = cookies?;
                runtime.tabs.unstore(&mut logins);
            }
        }
        let marks = match &session {
            Some(session) => self.0.store.marks(&session.id).map_err(stored)?,
            None => String::new(),
        };
        Ok(Fork {
            logins: serde_json::to_value(logins).unwrap_or_default(),
            marks,
        })
    }

    /// Gives a session that was just made the copy.
    pub(crate) fn forked(&self, session: &Session, fork: Fork) -> Result<()> {
        let store = &self.0.store;
        store.set_marks(&session.id, &fork.marks).map_err(stored)?;
        let kept = Kept {
            logins: fork.logins,
            ..Kept::default()
        };
        self.keep(session, kept);
        Ok(())
    }

    pub(crate) fn on_profile(&self, profile: &str) -> Result<Option<Arc<Session>>> {
        let on_it = self.0.store.session_on_profile(profile).map_err(stored)?;
        Ok(on_it.and_then(|s| self.0.sessions.lock().get(&s.id).cloned()))
    }
}
