//! The side of the live picture that talks to Chrome: starting and ending the screencast, taking its frames,
//! and telling Chrome that it may send the next.

use std::sync::atomic::{AtomicU64, Ordering};
use std::time::{Duration, Instant};

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use serde::Deserialize;
use serde_json::json;

use super::{Frame, State, UNTAKEN};
use crate::Page;

const CALL: Duration = Duration::from_secs(5);
/// The pause after a screencast did not start.
const AGAIN: Duration = Duration::from_secs(1);
/// How long after a document was replaced Chrome may still draw it.
const OLD_DOCUMENT: Duration = Duration::from_millis(700);
/// How long after a frame that was kept back a good one may still come by itself.
const CATCH_UP: Duration = Duration::from_millis(300);
/// A page is mostly small text: with less there is a haze around it.
const QUALITY: u32 = 80;
/// The pause for frames that nobody gets.
const UNSEEN_PAUSE: Duration = Duration::from_millis(500);

pub(crate) fn listen(page: &Page) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Sent {
        data: String,
        session_id: i64,
        #[serde(default)]
        metadata: Metadata,
    }
    #[derive(Default, Deserialize)]
    #[serde(rename_all = "camelCase", default)]
    struct Metadata {
        device_width: f64,
        device_height: f64,
    }
    let weak = page.weak();
    page.session()
        .on("Page.screencastFrame", move |e| {
            let (Some(page), Some(sent)) = (weak.get(), e.read::<Sent>()) else {
                return;
            };
            let size = (
                sent.metadata.device_width.round() as u32,
                sent.metadata.device_height.round() as u32,
            );
            page.frame_came(sent.session_id, size, &sent.data);
        })
        .keep();
}

/// The tab is let go: nothing is shown of it any more.
pub(crate) fn detached(page: &Page) {
    let mut state = page.parts().cast.lock();
    state.latest = None;
    state.check.forget();
    state.owed.clear();
    state.running = 0;
}

/// The main frame shows another document. When the last one may have shown a secret, Chrome may draw it a
/// little longer.
pub(crate) fn new_document(page: &Page) {
    if !page.secret_shown() && !page.book().filled() {
        return;
    }
    let until = tokio::time::Instant::now() + OLD_DOCUMENT;
    {
        let mut state = page.parts().cast.lock();
        state.old_until = Some(until);
        state.latest = None;
    }
    let weak = page.weak();
    tokio::spawn(async move {
        tokio::time::sleep_until(until).await;
        if let Some(page) = weak.get() {
            page.cast_anew();
        }
    });
}

/// Waits until nothing of a document that had a secret can be in a picture.
pub(crate) async fn old_document_gone(page: &Page) {
    let until = page.parts().cast.lock().old_until;
    if let Some(until) = until {
        tokio::time::sleep_until(until).await;
    }
}

/// Whether Chrome may still draw a document that had a secret.
pub(crate) fn draws_old_document(page: &Page) -> bool {
    page.parts().cast.lock().old_document()
}

/// While it lives no frame is shown: a picture is taken, for which Chrome moves the view.
pub(crate) struct Hush(Page);

pub(crate) fn hush(page: &Page) -> Hush {
    page.parts().cast.lock().hushed += 1;
    Hush(page.clone())
}

impl Drop for Hush {
    fn drop(&mut self) {
        let mut state = self.0.parts().cast.lock();
        state.hushed -= 1;
        let missed = state.hushed == 0 && state.missed;
        drop(state);
        if missed {
            self.0.catch_up(CATCH_UP);
        }
    }
}

/// Brings the screencast to what the viewers want, in a task of its own.
pub(crate) fn sync(page: &Page) {
    let mut state = page.parts().cast.lock();
    if state.syncing || page.is_gone() {
        return;
    }
    state.syncing = true;
    drop(state);
    let work = page.clone();
    match tokio::runtime::Handle::try_current() {
        Ok(runtime) => drop(runtime.spawn(async move { work.run_cast().await })),
        Err(_) => page.parts().cast.lock().syncing = false,
    }
}

impl State {
    fn wanted(&self) -> u32 {
        self.viewers.values().map(|v| v.width).max().unwrap_or(0)
    }

    /// Whoever wants the most frames gets them, and so do the others.
    fn pause(&self) -> Duration {
        let pauses = self.viewers.values().map(|v| v.pause);
        pauses.min().unwrap_or_default()
    }

    fn old_document(&self) -> bool {
        self.old_until
            .is_some_and(|until| tokio::time::Instant::now() < until)
    }
}

impl Page {
    async fn run_cast(&self) {
        loop {
            let (have, want) = {
                let mut state = self.parts().cast.lock();
                let want = if self.is_gone() { 0 } else { state.wanted() };
                if want == state.running && !(state.anew && want > 0) {
                    state.anew = false;
                    state.syncing = false;
                    return;
                }
                let have = std::mem::replace(&mut state.running, want);
                state.anew = false;
                state.missed = false;
                // They were of the screencast that ends.
                state.owed.clear();
                if want == 0 {
                    state.latest = None;
                }
                (have, want)
            };
            let ask = async |method: &str, params: serde_json::Value| {
                self.session()
                    .call_within::<serde::de::IgnoredAny>(CALL, method, params)
                    .await
            };
            if have != 0 {
                let _ = ask("Page.stopScreencast", json!({})).await;
            }
            if want != 0 {
                // The width decides the size, the height only must not.
                let started = ask(
                    "Page.startScreencast",
                    json!({
                        "format": "jpeg",
                        "quality": QUALITY,
                        "maxWidth": want,
                        "maxHeight": want.saturating_mul(4),
                    }),
                )
                .await;
                if started.is_err() {
                    self.parts().cast.lock().running = 0;
                    // A tab that is gone, or its browser, does not come back.
                    if self.is_gone() || self.conn().is_closed() {
                        self.parts().cast.lock().syncing = false;
                        return;
                    }
                    tokio::time::sleep(AGAIN).await;
                }
            }
        }
    }

    /// Starts the screencast again, which sends the page as it is.
    pub(super) fn cast_anew(&self) {
        self.parts().cast.lock().anew = true;
        sync(self);
    }

    /// Has the newest frame sent again after a pause, unless a good one comes by itself.
    pub(super) fn catch_up(&self, pause: Duration) {
        let weak = self.weak();
        tokio::spawn(async move {
            tokio::time::sleep(pause).await;
            let Some(page) = weak.get() else { return };
            let due = {
                let state = page.parts().cast.lock();
                state.missed && state.hushed == 0
            };
            if due {
                page.cast_anew();
            }
        });
    }

    fn frame_came(&self, name: i64, size: (u32, u32), data: &str) {
        static NUMBER: AtomicU64 = AtomicU64::new(1);
        let n = NUMBER.fetch_add(1, Ordering::Relaxed);
        let view = self.viewport();
        let secret = self.secret_shown();
        let mut state = self.parts().cast.lock();
        if state.viewers.is_empty() {
            return; // the screencast ends
        }
        // A size that is not the page's own is one it was given for a picture, or not told yet. One that
        // stays is the page's after all.
        let odd = size != (view.width, view.height) && size.0 != 0 && state.strikes < 2;
        if secret || state.old_document() || state.hushed > 0 || odd {
            let first = !state.missed;
            state.missed = true;
            if odd && state.hushed == 0 && first {
                state.strikes += 1;
            }
            // What hides the others says itself when it is over.
            let catch_up = odd && state.hushed == 0 && first && !secret;
            drop(state);
            self.tell_later(name, UNSEEN_PAUSE);
            if catch_up {
                self.catch_up(CATCH_UP);
            }
            return;
        }
        let Ok(jpeg) = BASE64_STANDARD.decode(data) else {
            drop(state);
            self.tell_later(name, UNSEEN_PAUSE);
            return;
        };
        if size == (view.width, view.height) {
            state.strikes = 0;
        }
        drop(state);
        let frame = Frame {
            jpeg: jpeg.into(),
            width: if size.0 == 0 { view.width } else { size.0 },
            height: if size.1 == 0 { view.height } else { size.1 },
            n,
            at: Instant::now(),
        };
        if self.secret_filled() {
            self.check_frame(frame, name);
        } else {
            self.show_frame(frame, vec![name]);
        }
    }

    /// Lets Chrome go on after frames that nobody gets.
    pub(super) fn keep_back(&self, names: Vec<i64>) {
        self.parts().cast.lock().missed = true;
        for name in names {
            self.tell_later(name, UNSEEN_PAUSE);
        }
    }

    /// Gives the viewers a frame, for which Chrome waits to hear about all of `names`.
    pub(super) fn show_frame(&self, frame: Frame, names: Vec<i64>) {
        let (n, now) = (frame.n, Instant::now());
        let secret = self.secret_shown();
        let mut state = self.parts().cast.lock();
        if state.viewers.is_empty() {
            return;
        }
        // It may have been looked at meanwhile.
        if secret || state.old_document() || state.hushed > 0 {
            drop(state);
            return self.keep_back(names);
        }
        state.missed = false;
        state.latest = Some(Frame { at: now, ..frame });
        state
            .owed
            .extend(names.into_iter().map(|name| (n, name, now)));
        let changed = state.changed.clone();
        drop(state);
        changed.notify_waiters();
        let weak = self.weak();
        tokio::spawn(async move {
            tokio::time::sleep(UNTAKEN).await;
            if let Some(page) = weak.get() {
                page.settle_up(|owed| owed == n);
            }
        });
    }

    /// Somebody has the newest frame: Chrome may send the next.
    pub(super) fn frame_taken(&self) {
        self.settle_up(|_| true);
    }

    fn settle_up(&self, which: impl Fn(u64) -> bool) {
        let now = Instant::now();
        let mut later = Vec::new();
        {
            let mut state = self.parts().cast.lock();
            let pause = state.pause();
            let (due, rest) = std::mem::take(&mut state.owed)
                .into_iter()
                .partition(|(n, _, _)| which(*n));
            state.owed = rest;
            let due: Vec<(u64, i64, Instant)> = due;
            for (_, name, came) in due {
                let mut at = now;
                if !pause.is_zero() {
                    // Chrome has two frames on their way: each waits for the one before.
                    at = at.max(came + pause);
                    if let Some(told) = state.told {
                        at = at.max(told + pause);
                    }
                }
                state.told = Some(at);
                later.push((name, at.saturating_duration_since(now)));
            }
        }
        for (name, pause) in later {
            self.tell_later(name, pause);
        }
    }

    fn tell_later(&self, name: i64, pause: Duration) {
        let weak = self.weak();
        tokio::spawn(async move {
            if !pause.is_zero() {
                tokio::time::sleep(pause).await;
            }
            let Some(page) = weak.get() else { return };
            let told = page.session().call_within::<serde::de::IgnoredAny>(
                CALL,
                "Page.screencastFrameAck",
                json!({"sessionId": name}),
            );
            let _ = told.await;
        });
    }
}
