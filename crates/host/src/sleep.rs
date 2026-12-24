//! Ending a session's browser: for a while, for good, or with the daemon.

use std::sync::Arc;

use serde_json::Value;
use store::{LogKind, State as Rest};
use tokio::time::Instant;

use crate::keep::unwritten;
use crate::session::{DAEMON_ENDED, Session};
use crate::{Caller, Host, Result};

/// What a close left.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Closed {
    pub session: String,
    pub profile: Option<String>,
    /// It sleeps instead.
    pub asleep: bool,
}

impl Host {
    /// Closes a session, the caller's own when none is named; a call that still runs in it ends. With `keep`
    /// it sleeps instead.
    pub async fn close(&self, caller: &Caller, id: Option<&str>, keep: bool) -> Result<Closed> {
        let session = match id {
            Some(id) => self.named(caller, id)?,
            None => self.own(caller, false, &mut Vec::new()).await?,
        };
        let host = self.clone();
        let ending = tokio::spawn(async move {
            session.stop("The browser was closed while this ran.");
            // A call that does not end in time, or still starts its browser, finds out by itself.
            let turn = session.turn(Instant::now() + host.0.times.close).await;
            if session.is_closed() {
                return Err(session.over());
            }
            let closed = Closed {
                session: session.id.clone(),
                profile: session.state().profile.clone(),
                asleep: keep,
            };
            if keep {
                host.sleep(&session, "it was put to sleep").await;
                session.resume();
            } else {
                host.end(&session, "").await?;
            }
            drop(turn);
            Ok(closed)
        });
        ending.await.unwrap_or_else(|e| {
            Err(page::Error::new(
                page::Kind::Browser,
                format!("The daemon failed ({e}). Call again."),
            ))
        })
    }

    /// Puts a session to sleep if nobody uses it at this moment.
    pub(crate) async fn rest(&self, session: &Arc<Session>, why: &str) {
        if let Some(_turn) = session.try_turn() {
            self.sleep(session, why).await;
        }
    }

    /// Puts a session to sleep; the caller has its turn, or has ended the call that had it.
    pub(crate) async fn sleep(&self, session: &Arc<Session>, why: &str) {
        let Some(runtime) = session.runtime() else {
            return;
        };
        runtime.tabs.release_dialogs().await;
        self.spare(session, &runtime).await;
        session.state().runtime = None;
        if let Err(e) = self.set_rest(session, Rest::Asleep, why) {
            tracing::warn!(session = session.id, "{e}");
        }
        self.log(session, LogKind::Sleep, why);
        if runtime.end().await && runtime.context.is_none() {
            self.drop_logins(session);
        }
        // What it needs to come back is in the store.
        session.state().spare = None;
    }

    /// Closes a session for good; the caller has its turn, or has ended the call that had it.
    pub(crate) async fn end(&self, session: &Arc<Session>, why: &str) -> Result<()> {
        let (runtime, profile) = {
            let mut state = session.state();
            (state.runtime.take(), state.row.profile.clone())
        };
        // Closing forgets what was kept.
        let kept = match &profile {
            Some(_) => self.known(session).unwrap_or_default(),
            None => None,
        };
        self.set_rest(session, Rest::Closed, why)?;
        self.0.sessions.lock().remove(&session.id);
        self.log(session, LogKind::Close, why);
        let in_order = match runtime {
            Some(runtime) => runtime.end().await,
            None => false,
        };
        if let (Some(profile), Some(kept)) = (profile, kept) {
            let left = match in_order {
                true => unwritten(&kept.logins),
                false => kept.logins,
            };
            self.leave_logins(&profile, &left);
        }
        // Its files; the pictures belong to the History.
        crate::chromes::remove(&self.folder(&session.id)).await;
        Ok(())
    }

    /// Leaves the profile's next session what its folder lacks.
    pub(crate) fn leave_logins(&self, profile: &str, left: &Value) {
        if !left.is_null()
            && let Err(e) = self.0.store.set_profile_logins(profile, left)
        {
            tracing::warn!(profile, "its last logins were not kept: {e}");
        }
    }

    /// Ends every browser: the daemon is about to end. The sessions sleep.
    pub async fn stop(&self) {
        self.0.ending.send_replace(true);
        let sessions: Vec<_> = self.0.sessions.lock().values().cloned().collect();
        let all = sessions.into_iter().map(|session| async move {
            if session.runtime().is_none() {
                return;
            }
            session.stop("The daemon is ending; it is back in a moment. Call again.");
            let _turn = session.turn(Instant::now() + self.0.times.close).await;
            self.sleep(&session, DAEMON_ENDED).await;
        });
        futures::future::join_all(all).await;
        self.end_shared().await;
    }

    pub(crate) fn log(&self, session: &Session, kind: LogKind, text: &str) {
        let project = session.state().row.holder.project.clone();
        let project = project.unwrap_or_default();
        self.0.store.log(kind, &session.id, &project, text);
    }
}
