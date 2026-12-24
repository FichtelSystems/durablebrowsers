//! Loading: going to an address, and knowing when a page that an action began to load is there.

use std::collections::HashSet;
use std::time::Duration;

use parking_lot::{Mutex, MutexGuard};
use serde::Deserialize;
use serde_json::json;
use tokio::sync::Notify;
use tokio::time::Instant;

use crate::error::fail;
use crate::{Page, Result, bare, parts};

/// How long a call waits for a page it was sent to: the server's answer and the load, together.
pub(crate) const NAVIGATE: Duration = Duration::from_millis(if cfg!(test) { 2000 } else { 30_000 });
/// How long an action waits for a page it began to load.
const ACTION: Duration = Duration::from_secs(15);
/// How long after an action a load may still begin and be waited for.
const GRACE: Duration = Duration::from_millis(150);

#[derive(Default)]
pub(crate) struct State {
    now: Mutex<Now>,
    changed: Notify,
}

impl State {
    /// Until the page says more, its main frame has the name of the target, as the browser gives it.
    pub(crate) fn of(target: &str) -> State {
        let state = State::default();
        state.now.lock().frame = target.to_string();
        state
    }
}

/// How far the tab's main frame is.
#[derive(Default)]
pub(crate) struct Now {
    /// The main frame; it changes when a page of another site takes its place.
    pub(crate) frame: String,
    /// Its newest document.
    pub(crate) loader: String,
    /// The documents whose load event came.
    pub(crate) loaded: HashSet<String>,
    /// How often it began to load.
    pub(crate) starts: u64,
    pub(crate) loading: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct OfFrame {
    frame_id: String,
}

pub(crate) fn listen(page: &Page) {
    let session = page.session();
    let weak = page.weak();
    session
        .on("Page.lifecycleEvent", move |e| {
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Step {
                frame_id: String,
                loader_id: String,
                name: String,
            }
            let (Some(page), Some(step)) = (weak.get(), e.read::<Step>()) else {
                return;
            };
            let mut now = page.now();
            if step.frame_id != now.frame {
                return;
            }
            match step.name.as_str() {
                "init" if step.loader_id != now.loader => {
                    now.loader = step.loader_id;
                    now.loaded.clear();
                }
                "load" => {
                    now.loaded.insert(step.loader_id);
                }
                _ => return,
            }
            drop(now);
            page.0.load.changed.notify_waiters();
        })
        .keep();
    for (event, loading) in [
        ("Page.frameStartedLoading", true),
        ("Page.frameStoppedLoading", false),
    ] {
        let weak = page.weak();
        session
            .on(event, move |e| {
                let (Some(page), Some(of)) = (weak.get(), e.read::<OfFrame>()) else {
                    return;
                };
                let mut now = page.now();
                if of.frame_id != now.frame {
                    return;
                }
                now.loading = loading;
                now.starts += u64::from(loading);
                drop(now);
                page.0.load.changed.notify_waiters();
            })
            .keep();
    }
    let weak = page.weak();
    session
        .on("Page.frameNavigated", move |e| {
            #[derive(Deserialize)]
            struct Navigated {
                frame: Frame,
            }
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Frame {
                id: String,
                #[serde(default)]
                parent_id: String,
                #[serde(default)]
                url: String,
            }
            let (Some(page), Some(to)) = (weak.get(), e.read::<Navigated>()) else {
                return;
            };
            if !to.frame.parent_id.is_empty() {
                return;
            }
            page.now().frame = to.frame.id;
            page.forget_refs();
            parts::new_document(&page, &to.frame.url);
            page.0.load.changed.notify_waiters();
        })
        .keep();
}

pub(crate) async fn enable(page: &Page) -> Result<()> {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Tree {
        frame_tree: Root,
    }
    #[derive(Deserialize)]
    struct Root {
        frame: Frame,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Frame {
        id: String,
        loader_id: String,
    }
    let session = page.session();
    // First: it brings the events of dialogs, and a page that has one open answers nothing.
    session.tell("Page.enable", ()).await?;
    let tree: Tree = session.call("Page.getFrameTree", ()).await?;
    {
        let mut now = page.now();
        now.frame = tree.frame_tree.frame.id;
        now.loader = tree.frame_tree.frame.loader_id.clone();
        now.loaded.insert(tree.frame_tree.frame.loader_id);
    }
    session
        .tell("Page.setLifecycleEventsEnabled", json!({"enabled": true}))
        .await?;
    Ok(())
}

impl Page {
    pub(crate) fn now(&self) -> MutexGuard<'_, Now> {
        self.0.load.now.lock()
    }

    /// The tab's main frame.
    pub(crate) fn main_frame(&self) -> String {
        self.now().frame.clone()
    }

    /// Waits until `done` holds of how far the page is, at most `limit`; false when it does not.
    pub(crate) async fn until(&self, limit: Duration, done: impl Fn(&Now) -> bool) -> bool {
        let end = Instant::now() + limit;
        loop {
            let changed = self.0.load.changed.notified();
            tokio::pin!(changed);
            // Registered before the look, so that a change right after it is not missed.
            changed.as_mut().enable();
            if done(&self.now()) {
                return true;
            }
            if tokio::time::timeout_at(end, changed).await.is_err() {
                return done(&self.now());
            }
        }
    }

    /// Goes to an address and waits for its page. The answer is a remark for the agent, when there is
    /// one: the page is there and still loads.
    pub async fn navigate(&self, url: &str) -> Result<Option<String>> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Went {
            #[serde(default)]
            loader_id: String,
            #[serde(default)]
            error_text: String,
        }
        let shown = self.scrub(&bare(url));
        self.freed().await?;
        let end = Instant::now() + NAVIGATE;
        let before = self.now().loader.clone();
        // Chrome answers when the server has. A dialog (the page that is left asks to stay, or the new one
        // alerts) holds it as well.
        let going =
            self.session()
                .call_within::<Went>(NAVIGATE, "Page.navigate", json!({"url": url}));
        let went = match self.unless_dialog(going).await {
            Ok(Ok(went)) => went,
            Ok(Err(cdp::Error::NoAnswer { .. })) => {
                // Until it answers, Chrome answers nothing else about this page.
                let _ = self
                    .session()
                    .call_within::<serde::de::IgnoredAny>(
                        Duration::from_secs(5),
                        "Page.stopLoading",
                        (),
                    )
                    .await;
                fail!(
                    TimedOut,
                    "could not open {shown}: no answer from the server after {} s; the page from before is still open",
                    NAVIGATE.as_secs()
                );
            }
            Ok(Err(e)) => {
                return Err(crate::Error::from(e).during(&format!("could not open {shown}")));
            }
            Err(e) => return Err(e.during(&format!("could not open {shown}"))),
        };
        match went.error_text.as_str() {
            "" | "net::ERR_ABORTED" => {}
            "net::ERR_BLOCKED_BY_CLIENT" => {
                let why = self
                    .take_stops()
                    .unwrap_or_else(|| "an address rule refuses it".into());
                fail!(Refused, "could not open {shown}: {why}");
            }
            error => fail!(NotFound, "could not open {shown}: {}", explain(error)),
        }
        if went.loader_id.is_empty() {
            return Ok(None); // the same document
        }
        let loaded = self.until(end - Instant::now(), |now| {
            now.loaded.contains(&went.loader_id)
                // Another document took its place and is there.
                || (now.loader != before
                    && now.loader != went.loader_id
                    && now.loaded.contains(&now.loader))
        });
        Ok(match self.unless_dialog(loaded).await {
            Ok(true) => None,
            Ok(false) => Some(format!("still loading after {} s", NAVIGATE.as_secs())),
            Err(_) => Some("a dialog opened while the page loaded".into()),
        })
    }

    /// How often the page began to load, for [`settle`](Page::settle).
    pub(crate) fn starts(&self) -> u64 {
        self.now().starts
    }

    /// Waits for a page that the action just before began to load, if it began one; true when it did.
    /// `starts` is from before the action.
    pub(crate) async fn settle(&self, starts: u64) -> bool {
        if !self.until(GRACE, |now| now.starts != starts).await {
            return false;
        }
        let _ = self
            .unless_dialog(self.until(ACTION, |now| !now.loading))
            .await;
        true
    }
}

/// Chrome's word for a failed load, with what an agent can make of it.
fn explain(error: &str) -> String {
    let hint = match error {
        "net::ERR_CONNECTION_REFUSED" => "nothing listens there: is the server running?",
        "net::ERR_NAME_NOT_RESOLVED" => "no such host",
        "net::ERR_INTERNET_DISCONNECTED" => "this computer is offline",
        "net::ERR_CONNECTION_TIMED_OUT" | "net::ERR_TIMED_OUT" => "the server did not answer",
        "net::ERR_CONNECTION_RESET" | "net::ERR_EMPTY_RESPONSE" | "net::ERR_CONNECTION_CLOSED" => {
            "the server closed the connection"
        }
        "net::ERR_SSL_PROTOCOL_ERROR" => "the server does not speak HTTPS there: try http://",
        "net::ERR_FILE_NOT_FOUND" => "there is no such file",
        "net::ERR_HTTP_RESPONSE_CODE_FAILURE" => {
            "the server answered with an error and an empty page: browser_network shows its status"
        }
        _ if error.starts_with("net::ERR_CERT_") => "the site's certificate is not valid",
        _ => return error.to_string(),
    };
    format!("{hint} ({error})")
}
