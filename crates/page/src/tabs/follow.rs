//! What the browser tells of a session's tabs: one opened, crashed, closed.

use std::time::Duration;

use cdp::Event;
use futures::StreamExt;
use futures::stream::FuturesUnordered;
use serde::Deserialize;
use serde_json::Value;

use super::attach::unusable;
use super::{Entry, Lost, MAX_TABS, Tabs};
use crate::{Page, bare, clean};

/// A tab that closes is detached first; this long after it the browser has said what became of it.
const CLOSES: Duration = Duration::from_millis(if cfg!(test) { 30 } else { 300 });
/// How long the pages may take together to say which frames they have.
const FRAMES: Duration = Duration::from_millis(300);

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Of {
    target_id: String,
}

pub(super) fn listen(tabs: &Tabs) {
    let browser = tabs.0.conn.browser();
    let weak = std::sync::Arc::downgrade(&tabs.0);
    let on = |method: &str, lost: Lost| {
        let weak = weak.clone();
        browser.on(method, move |e| {
            if let (Some(tabs), Some(of)) = (Tabs::of(&weak), e.read::<Of>()) {
                tabs.gone(&of.target_id, lost);
            }
        })
    };
    let destroyed = on("Target.targetDestroyed", Lost::Closed);
    let crashed = on("Target.targetCrashed", Lost::Crashed);
    let from = weak.clone();
    let detached = browser.on("Target.detachedFromTarget", move |e| {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct From {
            session_id: String,
        }
        let (Some(tabs), Some(from)) = (Tabs::of(&from), e.read::<From>()) else {
            return;
        };
        let page = tabs
            .pages()
            .into_iter()
            .find(|p| p.session().id() == from.session_id);
        if let Some(page) = page {
            tokio::spawn(async move {
                tokio::time::sleep(CLOSES).await;
                tabs.gone(page.target(), Lost::Detached);
            });
        }
    });
    let created = browser.on_async("Target.targetCreated", move |e| {
        let tabs = Tabs::of(&weak);
        Box::pin(async move {
            if let Some(tabs) = tabs {
                tabs.created(&e).await;
            }
        })
    });
    tabs.0
        .subscriptions
        .lock()
        .extend([destroyed, crashed, detached, created]);
}

impl Tabs {
    /// Takes a page of the session's context that nobody asked for: a page of the session opened it.
    async fn created(&self, e: &Event) {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Created {
            target_info: Info,
        }
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Info {
            target_id: String,
            r#type: String,
            /// "prerender" for a page that nobody sees yet.
            #[serde(default)]
            subtype: String,
            #[serde(default)]
            url: String,
            #[serde(default)]
            browser_context_id: String,
        }
        let Some(Created { target_info: info }) = e.read::<Created>() else {
            return;
        };
        if info.r#type != "page"
            || !info.subtype.is_empty()
            || info.browser_context_id != self.0.within
        {
            return;
        }
        let _made = self.0.making.lock().await;
        // Masked before it is cut: a part of a secret is none any more.
        let url = self.0.book.scrub(&bare(&info.url));
        let id = {
            let mut state = self.0.state.lock();
            if state.closed || state.at(&info.target_id).is_some() {
                return;
            }
            if state.list.len() >= MAX_TABS {
                None
            } else {
                let id = state.new_id();
                state.know(&info.target_id);
                state.list.push(Entry {
                    id: id.clone(),
                    target: info.target_id.clone(),
                    url: url.clone(),
                    page: None,
                    ready: tokio::sync::watch::Sender::new(false),
                });
                Some(id)
            }
        };
        let (tabs, target) = (self.clone(), info.target_id);
        let Some(id) = id else {
            self.selected().notice_count("tabs over the limit", |n| {
                let tabs = if n == 1 { "tab" } else { "tabs" };
                format!("closed {n} new {tabs}: a session has at most {MAX_TABS} tabs")
            });
            tokio::spawn(async move {
                let _one = tabs.0.closing.lock().await;
                tabs.close_target(&target).await;
            });
            return;
        };
        let address = match url.as_str() {
            "" | "about:blank" => String::new(),
            url => format!(" {}", clean(url, 80)),
        };
        self.notice(&format!("a new tab opened: {id}{address}"));
        self.stir();
        tokio::spawn(async move {
            if let Err(e) = tabs.attach(&id, &target).await {
                tabs.forget(&target).await;
                if let Some(line) = unusable(&id, &e) {
                    tabs.notice(&line);
                }
            }
        });
    }

    /// A tab went without being asked to.
    fn gone(&self, target: &str, how: Lost) {
        let ((gone, next), lost) = {
            let mut state = self.0.state.lock();
            let Some(at) = state.at(target) else { return };
            let page = state.list[at].page.clone();
            if let Some(page) = page
                && state.attached_besides(target) == 0
            {
                if state.list.len() == 1 {
                    drop(state);
                    self.lose(how);
                    page.detach();
                    return;
                }
                state.losing = Some(how);
            }
            (state.remove(at), state.lost_now())
        };
        gone.ready.send_replace(true);
        if let Some(how) = lost {
            self.lose(how);
        }
        if let Some(page) = &gone.page {
            page.detach();
        }
        let line = format!("tab {} {}", gone.id, how.as_str());
        match (&gone.page, &next) {
            (_, Some(next)) => next.notice(&format!("{line}: back on {}", next.tab())),
            _ => self.notice(&line),
        }
        let tabs = self.clone();
        tokio::spawn(async move {
            if how == Lost::Crashed {
                // The browser keeps the tab of a page that crashed until somebody closes it.
                tabs.close_target(&gone.target).await;
            }
            if let (Some(from), Some(next)) = (&gone.page, &next) {
                tabs.switched(from, next).await;
            }
        });
    }

    /// Whether a frame is in one of the tabs, or was.
    pub(crate) async fn has_frame(&self, frame: &str) -> bool {
        if self.0.state.lock().known.iter().any(|t| t == frame) {
            return true;
        }
        let pages = self.pages();
        let known = |p: &Page| p.main_frame() == frame || p.remote_session(frame).is_some();
        if pages.iter().any(known) {
            return true;
        }
        // All at once: the browser's next event, of any session, waits for this.
        let sessions = pages.iter().flat_map(Page::sessions);
        let mut trees: FuturesUnordered<_> = sessions
            .map(async |session| {
                let tree = session.call_within::<Value>(FRAMES, "Page.getFrameTree", ());
                let tree = tree.await;
                tree.is_ok_and(|tree| holds_frame(&tree["frameTree"], frame))
            })
            .collect();
        while let Some(holds) = trees.next().await {
            if holds {
                return true;
            }
        }
        false
    }
}

fn holds_frame(tree: &Value, frame: &str) -> bool {
    tree["frame"]["id"] == frame
        || tree["childFrames"]
            .as_array()
            .is_some_and(|children| children.iter().any(|c| holds_frame(c, frame)))
}
