//! Making a tab, and attaching one so that it is like the session's others.

use serde::Deserialize;
use serde_json::json;
use tokio::sync::watch;

use super::{ANSWER, ATTACH, CHANGE, Entry, MAX_TABS, Tabs};
use crate::error::fail;
use crate::{Error, Kind, Page, Result};

impl Tabs {
    /// Makes a tab in the session's context and attaches it, without selecting it.
    pub(crate) async fn create(&self, id: Option<String>) -> Result<(String, Page)> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Made {
            target_id: String,
        }
        let (id, target) = {
            let _making = self.0.making.lock().await;
            {
                let state = self.0.state.lock();
                if state.closed {
                    fail!(Ended, "the session's browser is gone");
                }
                if state.list.len() >= MAX_TABS {
                    fail!(
                        Refused,
                        "a session has at most {MAX_TABS} tabs: close one first with browser_tabs"
                    );
                }
            }
            let mut params = json!({"url": "about:blank"});
            if let Some(context) = &self.0.context {
                params["browserContextId"] = context.as_str().into();
            }
            let made: Made = self
                .0
                .conn
                .browser()
                .call("Target.createTarget", params)
                .await?;
            let mut state = self.0.state.lock();
            let id = id.unwrap_or_else(|| state.new_id());
            state.know(&made.target_id);
            state.list.push(Entry {
                id: id.clone(),
                target: made.target_id.clone(),
                url: String::new(),
                page: None,
                ready: watch::Sender::new(false),
            });
            (id, made.target_id)
        };
        match self.attach(&id, &target).await {
            Ok(page) => Ok((id, page)),
            Err(e) => {
                self.forget(&target).await;
                Err(e.during("could not open a tab"))
            }
        }
    }

    /// Attaches the page of a tab that is in the list and makes it like the session's others. It is selected
    /// when the last of them went meanwhile.
    pub(super) async fn attach(&self, id: &str, target: &str) -> Result<Page> {
        let attach = Page::attach_with(&self.0.conn, target, self.0.book.clone());
        let page = match tokio::time::timeout(ATTACH, attach).await {
            Ok(page) => page?,
            Err(_) => fail!(Browser, "the browser did not hand over the tab"),
        };
        self.adopt(&page, id);
        let like = self.selected();
        if let Some(dialog) = page.dialog() {
            self.notice(&format!(
                "tab {id} opened with a dialog, {} {:?}: select the tab with browser_tabs and answer it with browser_dialog",
                dialog.kind, dialog.message
            ));
            let page = page.clone();
            tokio::spawn(async move {
                page.whole().await;
                page.look_like(&like).await;
            });
        } else {
            let _ = tokio::time::timeout(ANSWER, page.look_like(&like)).await;
        }
        let before = {
            let mut state = self.0.state.lock();
            let Some(at) = state.at(target).filter(|_| !state.closed) else {
                drop(state);
                page.detach();
                fail!(Ended, "the tab closed as it opened");
            };
            let entry = &mut state.list[at];
            entry.page = Some(page.clone());
            entry.ready.send_replace(true);
            let before = state.losing.take().map(|_| state.selected());
            if before.is_some() {
                state.shown.send_replace(page.clone());
            }
            before
        };
        if let Some(before) = before {
            self.switched(&before, &page).await;
            page.notice(&format!("tab {id} is selected now"));
        }
        let (tabs, brought) = (self.clone(), page.clone());
        let bring = tokio::spawn(async move { tabs.bring_into(&brought).await });
        let _ = tokio::time::timeout(ANSWER, bring).await;
        Ok(page)
    }

    /// Drops a tab that cannot be used, and closes it.
    pub(super) async fn forget(&self, target: &str) {
        let lost = {
            let mut state = self.0.state.lock();
            if let Some(at) = state.at(target) {
                let (entry, _) = state.remove(at);
                entry.ready.send_replace(true);
            }
            state.lost_now()
        };
        if let Some(how) = lost {
            self.lose(how);
        }
        self.close_target(target).await;
    }

    pub(crate) async fn close_target(&self, target: &str) {
        let _ = self
            .0
            .conn
            .browser()
            .call_within::<serde::de::IgnoredAny>(
                CHANGE,
                "Target.closeTarget",
                json!({"targetId": target}),
            )
            .await;
    }
}

impl Page {
    /// Has the size, the motion and the lightness of another tab, as far as this one takes them.
    pub(super) async fn look_like(&self, other: &Page) {
        if self.parts().render.lock().own || other.parts().render.lock().own {
            return;
        }
        let view = other.viewport();
        if view != self.viewport() {
            let _ = self.set_viewport(&view).await;
        }
        let _ = self.set_moves(other.moves()).await;
        let _ = self.set_light(&other.light()).await;
    }
}

/// What went wrong with a tab that opened by itself.
pub(super) fn unusable(id: &str, e: &Error) -> Option<String> {
    (e.kind != Kind::Ended).then(|| format!("tab {id} could not be followed and was closed"))
}
