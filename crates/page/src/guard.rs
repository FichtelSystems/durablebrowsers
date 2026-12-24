//! The rule every request of a browser is held to. Chrome stops a request that matches one of the rule's
//! patterns, before anything is sent, and waits for the answer given here.

mod address;
mod files;

use std::collections::HashSet;
use std::sync::Arc;
use std::time::Duration;

use cdp::{Conn, Session};
use parking_lot::Mutex;
use serde::Deserialize;
use serde_json::{Value, json};
use url::Url;

use crate::{Page, Result, WeakPage};

pub use address::Rules;
use address::{Closed, Look};
pub use files::{Folders, NO_FILES, holds_secrets};

/// How long a stopped request waits for the rule: then it fails.
const DECIDE: Duration = Duration::from_millis(if cfg!(test) { 300 } else { 5000 });
/// How long a refusal waits for the frame that asked to be known.
const FRAME: Duration = Duration::from_millis(if cfg!(test) { 200 } else { 3000 });
const LOOK_AGAIN: Duration = Duration::from_millis(20);
const UNREADABLE: &str = "an address that cannot be read is refused";
const TOO_SLOW: &str = "the address rule did not answer in time, so the request was refused";

/// The attached pages of every browser, to find the one a request belongs to.
static PAGES: Mutex<Vec<WeakPage>> = Mutex::new(Vec::new());

/// The frames of a tab that share its process, or the process of one of its frames.
#[derive(Default)]
pub(crate) struct State {
    frames: HashSet<String>,
}

/// A request that Chrome stopped.
#[derive(Default, Deserialize)]
#[serde(default)]
struct Request {
    url: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Paused {
    request_id: String,
    #[serde(default)]
    frame_id: String,
    #[serde(default)]
    resource_type: String,
    /// One without an address is refused, not left waiting.
    #[serde(default)]
    request: Request,
}

enum Decision {
    Go,
    Refuse(String),
}

/// The rule of one browser, for as long as its connection lasts. A clone is the same rule.
#[derive(Clone)]
pub struct Guard(Arc<Inner>);

struct Inner {
    browser: Session,
    rules: Mutex<Arc<Closed>>,
    /// One change after the other: what Chrome stops for and what is decided stay one rule.
    setting: tokio::sync::Mutex<()>,
}

impl Guard {
    /// Holds every request of a browser to the rules, from before its first page on.
    pub async fn new(conn: &Conn, rules: Rules) -> Result<Guard> {
        let guard = Guard(Arc::new(Inner {
            browser: conn.browser(),
            rules: Mutex::new(Arc::new(Closed::new(&rules))),
            setting: tokio::sync::Mutex::default(),
        }));
        let own = guard.clone();
        let hearing = guard.0.browser.on("Fetch.requestPaused", move |e| {
            // One that cannot be read has no id to answer with.
            if let Some(paused) = e.read::<Paused>() {
                // Not here: this is where every other event of the browser waits.
                tokio::spawn(own.clone().answer(paused));
            }
        });
        guard.stop_for(&guard.closed()).await?;
        hearing.keep();
        Ok(guard)
    }

    /// Other rules from now on, for pages that are open too.
    pub async fn set(&self, rules: Rules) -> Result<()> {
        let _one = self.0.setting.lock().await;
        let closed = Arc::new(Closed::new(&rules));
        *self.0.rules.lock() = closed.clone();
        self.stop_for(&closed).await
    }

    /// Why a page may not go to an address, `None` when it may: asked before a navigation is sent, because
    /// Chrome opens some addresses of its own without asking.
    pub fn refused(&self, page: &Page, url: &str) -> Option<String> {
        let Ok(url) = Url::parse(url.trim()) else {
            return Some(UNREADABLE.into());
        };
        match self.closed().look(&url, true) {
            Look::Open => None,
            Look::Refused(why) => Some(why),
            Look::File => files::refused(&url, &page.book().folders()),
        }
    }

    fn closed(&self) -> Arc<Closed> {
        self.0.rules.lock().clone()
    }

    async fn stop_for(&self, closed: &Closed) -> Result<()> {
        Ok(self
            .0
            .browser
            .tell("Fetch.enable", json!({"patterns": closed.patterns()}))
            .await?)
    }

    async fn answer(self, paused: Paused) {
        let decision = tokio::time::timeout(DECIDE, self.decide(&paused))
            .await
            .unwrap_or_else(|_| Decision::Refuse(TOO_SLOW.into()));
        let id = &paused.request_id;
        let (method, params) = match decision {
            Decision::Go => ("Fetch.continueRequest", json!({"requestId": id})),
            Decision::Refuse(why) => {
                // Said before the request fails: a navigation that waits for it reads the reason.
                self.tell(paused.frame_id, why);
                (
                    "Fetch.failRequest",
                    json!({"requestId": id, "errorReason": "BlockedByClient"}),
                )
            }
        };
        // An error means that the request is gone, with its page or its browser.
        let _ = self.0.browser.tell(method, params).await;
    }

    async fn decide(&self, paused: &Paused) -> Decision {
        let Ok(url) = Url::parse(&paused.request.url) else {
            return Decision::Refuse(UNREADABLE.into());
        };
        let page = paused.resource_type == "Document";
        match self.closed().look(&url, page) {
            Look::Open => Decision::Go,
            Look::Refused(why) => Decision::Refuse(why),
            Look::File => {
                let folders = self.folders(&paused.frame_id).await;
                // The disk may take its time, and must not hold anything else up.
                let looked =
                    tokio::task::spawn_blocking(move || files::refused(&url, &folders)).await;
                match looked {
                    Ok(None) => Decision::Go,
                    Ok(Some(why)) => Decision::Refuse(why),
                    Err(_) => Decision::Refuse(TOO_SLOW.into()),
                }
            }
        }
    }

    /// The folders of the session a frame belongs to, none for a frame that nobody has.
    async fn folders(&self, frame: &str) -> Arc<Folders> {
        let end = tokio::time::Instant::now() + FRAME;
        while !frame.is_empty() && tokio::time::Instant::now() < end {
            if let Some(page) = self.page(frame) {
                return page.book().folders();
            }
            // A new tab loads before it is attached to: it belongs to the page that opened it. Only the
            // list has it: asked for by its id, Chrome does not know it yet.
            let all = self.0.browser.call("Target.getTargets", ()).await;
            let opener = all.ok().and_then(|all: Value| {
                let mut all = all["targetInfos"].as_array()?.iter();
                let tab = all.find(|tab| tab["targetId"] == frame)?;
                self.page(tab["openerId"].as_str()?)
            });
            if let Some(page) = opener {
                return page.book().folders();
            }
            tokio::time::sleep(LOOK_AGAIN).await;
        }
        Arc::default()
    }

    fn page(&self, frame: &str) -> Option<Page> {
        let conn = self.0.browser.conn();
        let pages: Vec<Page> = PAGES.lock().iter().filter_map(WeakPage::get).collect();
        pages
            .into_iter()
            .find(|page| page.conn().same(conn) && page.has_frame(frame))
    }

    /// The page of a frame whose event is still on its way: a request comes on another session.
    async fn page_later(&self, frame: &str) -> Option<Page> {
        if frame.is_empty() {
            return None;
        }
        let end = tokio::time::Instant::now() + FRAME;
        loop {
            if let Some(page) = self.page(frame) {
                return Some(page);
            }
            if tokio::time::Instant::now() >= end {
                return None;
            }
            tokio::time::sleep(LOOK_AGAIN).await;
        }
    }

    fn tell(&self, frame: String, why: String) {
        if let Some(page) = self.page(&frame) {
            page.stopped(&why);
            return;
        }
        let guard = self.clone();
        tokio::spawn(async move {
            if let Some(page) = guard.page_later(&frame).await {
                page.stopped(&why);
            }
        });
    }
}

/// Registers the page and follows its frames, before anything is enabled.
pub(crate) fn listen(page: &Page) {
    let mut pages = PAGES.lock();
    pages.retain(|page| page.0.strong_count() > 0);
    pages.push(page.weak());
    drop(pages);
    follow(page, page.session());
}

/// The frames that were there before the page was attached to.
pub(crate) async fn enable(page: &Page) -> Result<()> {
    known(page, page.session()).await
}

/// A frame of another process can be reached.
pub(crate) async fn frame_attached(page: &Page, session: &Session) -> Result<()> {
    follow(page, session);
    known(page, session).await
}

/// The main frame shows another document: the frames of the last one are gone.
pub(crate) fn new_document(page: &Page) {
    page.parts().guard.lock().frames.clear();
}

/// The tab is let go.
pub(crate) fn detached(page: &Page) {
    PAGES
        .lock()
        .retain(|other| other.get().is_some_and(|other| !other.same(page)));
}

fn follow(page: &Page, session: &Session) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Frame {
        frame_id: String,
        #[serde(default)]
        reason: String,
    }
    for (event, here) in [("Page.frameAttached", true), ("Page.frameDetached", false)] {
        let weak = page.weak();
        session
            .on(event, move |e| {
                let (Some(page), Some(frame)) = (weak.get(), e.read::<Frame>()) else {
                    return;
                };
                let mut state = page.parts().guard.lock();
                if here {
                    state.frames.insert(frame.frame_id);
                } else if frame.reason != "swap" {
                    // One that moves to another process keeps its id.
                    state.frames.remove(&frame.frame_id);
                }
            })
            .keep();
    }
}

async fn known(page: &Page, session: &Session) -> Result<()> {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Answer {
        frame_tree: Tree,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Tree {
        frame: Frame,
        #[serde(default)]
        child_frames: Vec<Tree>,
    }
    #[derive(Deserialize)]
    struct Frame {
        id: String,
    }
    let answer: Answer = session.call("Page.getFrameTree", ()).await?;
    let mut trees = vec![answer.frame_tree];
    let mut state = page.parts().guard.lock();
    while let Some(tree) = trees.pop() {
        state.frames.insert(tree.frame.id);
        trees.extend(tree.child_frames);
    }
    Ok(())
}

impl Page {
    /// The folders whose files this page's session may open as `file:` addresses, in every tab it has and
    /// opens; none at first.
    pub fn may_read(&self, folders: Folders) {
        self.book().set_folders(folders);
    }

    fn has_frame(&self, frame: &str) -> bool {
        !frame.is_empty()
            && (frame == self.target()
                || frame == self.main_frame()
                || self.parts().guard.lock().frames.contains(frame)
                || self.remote_session(frame).is_some())
    }
}

#[cfg(test)]
mod tests;
