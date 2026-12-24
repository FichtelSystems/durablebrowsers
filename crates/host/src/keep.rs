//! What is kept of a session so that it can come back: its tabs and its logins. Read after its calls, not
//! only when it goes to sleep: a browser that crashes cannot be asked any more.

use std::path::PathBuf;
use std::time::Duration;

use futures::future::join_all;
use page::{Cookie, Folders, Logins, Origin, Saved, SavedTab};
use serde_json::Value;
use store::{Kept, KeptTab};
use tokio::time::timeout;

use crate::runtime::Runtime;
use crate::session::Session;
use crate::{Caller, Host, Result, stored};

/// The cookies, and each page, are not waited for longer.
const READ: Duration = Duration::from_secs(5);

/// The sites whose `localStorage` is kept, the last ones.
const SITES: usize = 20;

impl Host {
    /// Reads what the session would lose with its browser, and keeps it. When only its page went, the
    /// browser still has its cookies.
    pub(crate) async fn spare(&self, session: &Session, runtime: &Runtime) {
        // One at a time, or the older of two could be the last.
        let _alone = session.sparing.lock().await;
        if runtime.chrome.conn().is_closed() || !session.is_on(runtime) {
            return;
        }
        let before = match self.known(session) {
            Ok(before) => before.unwrap_or_default(),
            Err(e) => return tracing::warn!(session = session.id, "it was not read: {e}"),
        };
        let kept = read(before, runtime).await;
        if !session.is_on(runtime) {
            return;
        }
        if let Some(tab) = kept.tabs.iter().find(|t| t.selected) {
            let mut state = session.state();
            state.shown.url = runtime.tabs.selected().scrub(&tab.url);
            state.shown.title.clone_from(&tab.title);
            state.shown.tabs = kept.tabs.len();
        }
        if self.keep(session, kept) {
            self.told(session);
        }
    }

    /// What is known of a session, from this daemon or the one before it.
    pub(crate) fn known(&self, session: &Session) -> Result<Option<Kept>> {
        if let Some((kept, _)) = &session.state().spare {
            return Ok(Some(kept.clone()));
        }
        let found = self.0.store.kept(&session.id).map_err(stored)?;
        if let Some(found) = &found {
            session.state().spare.get_or_insert_with(|| found.clone());
        }
        Ok(found.map(|(kept, _)| kept))
    }

    /// Keeps it, for the next daemon too; false when nothing is new in it.
    pub(crate) fn keep(&self, session: &Session, kept: Kept) -> bool {
        {
            let mut state = session.state();
            if state.row.state == store::State::Closed {
                return false;
            }
            let known = state.spare.as_ref().is_some_and(|(old, _)| *old == kept);
            state.spare = Some((kept.clone(), store::now()));
            if known {
                return false;
            }
        }
        if let Err(e) = self.0.store.save_kept(&session.id, kept) {
            tracing::warn!(session = session.id, "its tabs were not kept: {e}");
        }
        true
    }

    /// Forgets the logins that a profile's browser has written: it ended in order, and its own are newer.
    pub(crate) fn drop_logins(&self, session: &Session) {
        if let Ok(Some(mut kept)) = self.known(session) {
            kept.logins = unwritten(&kept.logins);
            self.keep(session, kept);
        }
    }

    /// The logins that a profile's folder lacks: of the session on it, or of the last one that was.
    pub(crate) fn left(&self, profile: &str, session: Option<&Session>) -> Result<Value> {
        let kept = match session {
            Some(session) => self.known(session)?,
            None => None,
        };
        match kept.map(|kept| kept.logins) {
            Some(logins) if !logins.is_null() => Ok(logins),
            _ => self.0.store.profile_logins(profile).map_err(stored),
        }
    }

    /// The folders whose files a caller may use, itself and in its pages.
    pub fn folders(&self, caller: &Caller) -> Folders {
        let closed = vec![self.0.data.clone()];
        if !caller.files {
            return Folders {
                closed,
                ..Folders::default()
            };
        }
        let mut others = vec![std::env::temp_dir()];
        others.extend(self.0.settings.read().upload_folders.iter().cloned());
        let project = caller.project.as_ref().filter(|p| !p.path.is_empty());
        Folders {
            project: project.map(|p| PathBuf::from(&p.path)),
            others,
            closed,
        }
    }

    /// Lets the session's pages open what the caller whose turn it is may use, and nothing of the last one's.
    pub(crate) fn let_read(&self, session: &Session, caller: &Caller) {
        let folders = self.folders(caller);
        let runtime = {
            let mut state = session.state();
            state.folders = folders.clone();
            state.runtime.clone()
        };
        if let Some(runtime) = runtime {
            runtime.tabs.selected().may_read(folders);
        }
    }

    /// A session's own files.
    pub(crate) fn folder(&self, session: &str) -> PathBuf {
        self.0.data.join("sessions").join(session)
    }
}

async fn read(before: Kept, runtime: &Runtime) -> Kept {
    let mut logins = Logins::kept(&before.logins);
    // First and alone: a page that does not answer must not cost them.
    if let Some(cookies) = cookies(runtime).await {
        logins.cookies = cookies;
    }
    let known = saved(&before.tabs);
    let pages = async { tokio::join!(runtime.tabs.save(&known), storages(runtime)) };
    let read = tokio::select! {
        biased;
        _ = runtime.when_lost() => None,
        read = pages => Some(read),
    };
    let mut tabs = before.tabs;
    if let Some((saved, origins)) = read.filter(|_| runtime.lost().is_none()) {
        renew(&mut logins.origins, origins);
        if !saved.tabs.is_empty() {
            tabs = (saved.tabs.into_iter().enumerate())
                .map(|(n, tab)| kept_tab(tab, n == saved.selected))
                .collect();
        }
    }
    // What was read before the secret was filled too.
    runtime.tabs.unstore(&mut logins);
    Kept {
        tabs,
        logins: serde_json::to_value(logins).unwrap_or_default(),
    }
}

async fn cookies(runtime: &Runtime) -> Option<Vec<Cookie>> {
    let conn = runtime.chrome.conn();
    let cookies = page::context_cookies(conn, runtime.context.as_deref());
    timeout(READ, cookies).await.ok()?.ok()
}

/// The `localStorage` of the sites that are open.
pub(crate) async fn storages(runtime: &Runtime) -> Vec<Origin> {
    let pages = runtime.tabs.pages();
    let read = pages
        .iter()
        .map(|page| timeout(READ, page.local_storage()))
        .map(async |read| read.await.ok()?.ok()?);
    let read = join_all(read).await.into_iter().flatten();
    read.map(Origin::trimmed).collect()
}

/// Of a site that is not open any more, what was read before stays.
pub(crate) fn renew(origins: &mut Vec<Origin>, read: Vec<Origin>) {
    for origin in read {
        origins.retain(|o| o.origin != origin.origin);
        origins.push(origin);
    }
    let many = origins.len().saturating_sub(SITES);
    origins.drain(..many);
}

/// Of the logins of a browser that ended in order, those that its next start does not have: Chrome forgets
/// cookies without an expiry.
pub(crate) fn unwritten(logins: &Value) -> Value {
    let mut cookies = Logins::kept(logins).cookies;
    cookies.retain(|cookie| cookie.expires <= 0.0);
    if cookies.is_empty() {
        return Value::Null;
    }
    let logins = Logins {
        cookies,
        origins: Vec::new(),
    };
    serde_json::to_value(logins).unwrap_or_default()
}

fn kept_tab(tab: SavedTab, selected: bool) -> KeptTab {
    KeptTab {
        id: tab.id,
        url: tab.url,
        title: tab.title,
        selected,
        scroll_x: tab.scroll_x,
        scroll_y: tab.scroll_y,
        origin: tab.origin,
        storage: tab.storage,
    }
}

pub(crate) fn saved(tabs: &[KeptTab]) -> Saved {
    let tab = |tab: &KeptTab| SavedTab {
        id: tab.id.clone(),
        url: tab.url.clone(),
        title: tab.title.clone(),
        scroll_x: tab.scroll_x,
        scroll_y: tab.scroll_y,
        origin: tab.origin.clone(),
        storage: tab.storage.clone(),
        unkept: 0,
    };
    Saved {
        selected: tabs.iter().position(|t| t.selected).unwrap_or(0),
        tabs: tabs.iter().map(tab).collect(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn only_what_chrome_does_not_write_is_kept_after_an_end_in_order() {
        let cookie = |name: &str, expires: f64| json!({"name": name, "value": "v", "domain": "x.test", "expires": expires});
        let logins = json!({
            "cookies": [cookie("lasting", 4e9), cookie("passing", -1.0)],
            "origins": [{"origin": "https://x.test", "localStorage": [{"name": "k", "value": "v"}]}],
        });
        let left = Logins::kept(&unwritten(&logins));
        assert_eq!((left.cookies.len(), left.origins.len()), (1, 0));
        assert_eq!(left.cookies[0].name, "passing");
        let lasting = json!({"cookies": [cookie("lasting", 4e9)]});
        assert!(unwritten(&lasting).is_null() && unwritten(&Value::Null).is_null());
    }
}
