//! Giving a session a browser: a new one its first, one that slept or lost its own the next, with its tabs
//! and logins as they were.

use std::sync::Arc;
use std::time::Duration;

use page::Light;
use serde_json::Value;
use store::{Kept, LogKind, State as Rest};
use tokio::sync::watch;
use tokio::time::Instant;

use crate::runtime::Runtime;
use crate::session::{KeptSize, Session};
use crate::{Host, Result};

/// A page that breaks its browser this often within [`BREAKS`] is not opened again by itself.
const BREAK: usize = 3;
const BREAKS: Duration = Duration::from_secs(600);

impl Host {
    /// The session's browser; when it has none that works, a new one. The caller has the session's turn.
    pub(crate) async fn carry(
        &self,
        session: &Arc<Session>,
        stop: &watch::Receiver<Option<String>>,
        until: Instant,
        notes: &mut Vec<String>,
    ) -> Result<Arc<Runtime>> {
        let mut broken = None;
        if let Some(runtime) = session.runtime() {
            let Some(why) = runtime.lost() else {
                return Ok(runtime);
            };
            self.bury(session, &runtime, &why).await;
            broken = Some(why);
        }
        let (rest, profile, since, project) = {
            let state = session.state();
            let row = &state.row;
            (
                row.state,
                row.profile.clone(),
                row.used,
                row.holder.project.clone().unwrap_or_default(),
            )
        };
        let mut kept = self.kept(session)?;
        let started = self.start_runtime(&session.id, profile.as_deref(), until);
        let runtime = match started.await {
            Ok(runtime) => runtime,
            Err(_) if session.is_closed() => return Err(session.over()),
            Err(e) => {
                // The next call tries again.
                self.set_rest(session, Rest::Asleep, "its browser did not start")?;
                return Err(e);
            }
        };
        if let Some(profile) = &profile {
            // Only now: the profile's last browser has ended, and what it left is known.
            self.inherit(session, profile, &mut kept);
        }
        let mut remarks = Vec::new();
        if !stop.has_changed().unwrap_or(true) {
            remarks = self.furnish(session, &runtime, kept.as_ref()).await;
        }
        if self.is_ending() || !session.takes(&runtime, stop) {
            runtime.end().await;
            if session.is_closed() {
                return Err(session.over());
            }
            self.set_rest(session, Rest::Asleep, "it was put to sleep")?;
            return Err(page::Error::new(
                page::Kind::Ended,
                "The browser was put to sleep while it started. Call again.",
            ));
        }
        self.set_rest(session, Rest::Live, "")?;

        let had = kept.is_some_and(|k| k.tabs.iter().any(|t| is_page(&t.url)));
        let (kind, note) = match (&broken, rest) {
            (Some(why), _) => (
                LogKind::Repair,
                Some(format!("{why}. It has a new one{}", back(had))),
            ),
            (None, Rest::Asleep) if session.state().cut => (
                LogKind::Repair,
                Some(format!("durablebrowsers was started again{}", back(had))),
            ),
            (None, Rest::Asleep) => (
                LogKind::Wake,
                Some(format!(
                    "it slept for {}{}",
                    ago(store::now() - since),
                    back(had)
                )),
            ),
            _ => (LogKind::Open, None),
        };
        session.state().cut = false;
        self.0.store.log(
            kind,
            &session.id,
            &project,
            broken.as_deref().unwrap_or_default(),
        );
        notes.extend(note);
        notes.extend(remarks);
        Ok(runtime)
    }

    /// Makes an empty browser the session's: its size, its folders, its logins, its tabs.
    async fn furnish(
        &self,
        session: &Session,
        runtime: &Runtime,
        kept: Option<&Kept>,
    ) -> Vec<String> {
        let (row, folders) = {
            let state = session.state();
            (state.row.clone(), state.folders.clone())
        };
        let mut remarks = Vec::new();
        let mut trouble = |what: &str, e: page::Error| {
            tracing::warn!(session = row.id, "{what}: {e}");
            remarks.push(format!("{what} ({e})"));
        };
        let tabs = &runtime.tabs;
        self.remember(&row.id, tabs);
        let page = tabs.selected();
        page.may_read(folders);
        if let Ok(size) = serde_json::from_str::<KeptSize>(&row.viewport)
            && let Err(e) = page.set_viewport(&size.view).await
        {
            trouble("its size was not set", e);
        }
        if !row.motion.is_empty()
            && let Err(e) = page.set_motion(&row.motion).await
        {
            trouble("its motion was not set", e);
        }
        if let Ok(light) = serde_json::from_str::<Light>(&row.light)
            && let Err(e) = page.set_light(&light).await
        {
            trouble("it loads everything", e);
        }
        let folder = self.folder(&row.id);
        tabs.uploads_to(folder.join("uploads"));
        if let Err(e) = tabs.downloads_to(folder.join("downloads")).await {
            trouble("its downloads are not kept", e);
        }
        let permissions = self.0.settings.read().permissions.clone();
        let conn = runtime.chrome.conn();
        if let Err(e) = page::set_permissions(conn, runtime.context.as_deref(), &permissions).await
        {
            trouble("its permissions were not given", e);
        }
        if let Some(kept) = kept {
            if let Err(e) = self.log_in(runtime, &kept.logins).await {
                trouble("its logins were not put back", e);
            }
            remarks.extend(tabs.restore(&crate::keep::saved(&kept.tabs)).await);
        }
        remarks
    }

    /// Puts cookies and `localStorage` back before a page needs them, the one whatever becomes of the other.
    async fn log_in(&self, runtime: &Runtime, logins: &Value) -> Result<()> {
        let logins = page::Logins::kept(logins);
        let conn = runtime.chrome.conn();
        let context = runtime.context.as_deref();
        let put = page::put_context_cookies(conn, context, &logins.cookies).await;
        runtime.tabs.bring_local_storage(logins.origins).await;
        put
    }

    /// What the session comes back with.
    fn kept(&self, session: &Session) -> Result<Option<Kept>> {
        let mut kept = self.known(session)?;
        let hopeless = {
            let mut state = session.state();
            state.broke.retain(|at| at.elapsed() < BREAKS);
            let hopeless = state.broke.len() >= BREAK;
            if hopeless {
                state.broke.clear();
            }
            hopeless
        };
        if hopeless && let Some(kept) = &mut kept {
            kept.tabs.clear();
            self.keep(session, kept.clone());
        }
        Ok(kept)
    }

    /// Gives the session the logins that the profile's last browser did not write.
    fn inherit(&self, session: &Session, profile: &str, kept: &mut Option<Kept>) {
        let store = &self.0.store;
        let left = store.profile_logins(profile).unwrap_or_default();
        if left.is_null() {
            return;
        }
        let kept = kept.get_or_insert_default();
        if kept.logins.is_null() {
            kept.logins = left;
            self.keep(session, kept.clone());
        }
        if let Err(e) = store.set_profile_logins(profile, &Value::Null) {
            tracing::warn!(profile, "its last logins are still kept: {e}");
        }
    }

    /// Lets go of a browser that broke. When only its page did, the browser has newer logins than those that
    /// were kept.
    async fn bury(&self, session: &Session, runtime: &Arc<Runtime>, why: &str) {
        self.spare(session, runtime).await;
        {
            let mut state = session.state();
            state.runtime = None;
            state.broke.push(Instant::now());
        }
        tracing::warn!(session = session.id, "{why}");
        if runtime.end().await && runtime.context.is_none() {
            self.drop_logins(session);
        }
    }
}

pub(crate) fn is_page(url: &str) -> bool {
    !url.is_empty() && url != "about:blank"
}

fn back(had: bool) -> &'static str {
    if had {
        "; its page was loaded again, so refs are new"
    } else {
        ""
    }
}

/// "3 min", "2 h", "4 days".
pub fn ago(ms: i64) -> String {
    match ms / 60_000 {
        0 => "a moment".to_string(),
        m @ 1..=119 => format!("{m} min"),
        m if m < 48 * 60 => format!("{} h", m / 60),
        m => format!("{} days", m / 1440),
    }
}
