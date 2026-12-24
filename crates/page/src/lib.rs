//! What an agent does in a tab: opens pages, reads them as text with refs, acts on a ref, waits, takes
//! pictures. The only place that calls the browser's domains for a page.
//!
//! A [`Page`] is one attached tab. The state every part needs is here and in the small modules under "the
//! core"; each part keeps its own in a `State` of its module and is told what happens through the
//! functions of [`parts`].

// The core.
mod dialogs;
mod error;
mod frames;
mod load;
mod notice;
mod parts;
mod refs;
mod text;
mod view;
mod world;

// Reading.
mod diff;
mod find;
mod pdf_text;
mod read;
mod snapshot;
mod transcript;
mod tree;

// Acting.
mod act;
mod downloads;
mod forms;
mod keys;
mod permissions;
mod pointer;
mod tabs;
mod typing;
mod upload;
mod wait;

// Looking, and what is under the page.
mod animation;
mod cast;
mod clock;
mod console;
mod devices;
mod early;
mod eval;
mod glyphs;
mod guard;
mod hang;
mod history;
mod intercept;
mod light;
mod looks;
mod motion;
mod network;
mod pdf;
mod picture;
mod place;
mod ready;
mod render;
mod saved;
mod secret;
mod sheet;
mod shot;
mod storage;
mod undo;
mod watch;

use std::sync::{Arc, Weak};

use cdp::{Conn, Session};
use parking_lot::Mutex;
use serde::Deserialize;
use serde_json::json;
use tokio::sync::watch as signal;

pub use act::{Acted, Point};
pub use animation::{Animate, Animated, Animation, How};
pub use cast::{Cast, Frame};
pub use console::{ConsoleLook, Level, Logged};
pub use devices::{Device, Devices, device, device_list};
pub use dialogs::Dialog;
pub use downloads::{Download, DownloadState, MAX_DOWNLOADS, Piece};
pub use early::{Early, EarlyShot, early_times};
pub use error::{Error, Kind, Result};
pub use eval::Evaluated;
pub use find::{FindOptions, Found};
pub use forms::{Field, Filled, FilledField, MAX_ITEMS, Selected};
pub use guard::{Folders, Guard, NO_FILES, Rules, holds_secrets};
pub use history::Way;
pub use keys::is_chord;
pub use light::Light;
pub use looks::Look;
pub use network::{Body, NetworkLook, StatusLook};
pub use pdf::{Pdf, PdfFrom};
pub use pdf_text::PageText as PdfPage;
pub use permissions::{permission_names, set_permissions};
pub use pointer::{
    Button, ClickOptions, Direction, Drag, Dragged, Modifier, Scroll, Scrolled, Wheel,
};
pub use read::{ReadOptions, Reading};
pub use render::{Files, Render, Rendered, folder};
pub use saved::{Saved, SavedTab};
pub use secret::{Given, Marks, SecretField, SecretFill, SecretKind};
pub use sheet::{Tile, sheet};
pub use shot::{MAX_WIDTH, Rect, Shot, ShotOptions};
pub use snapshot::{Mode, SnapshotOptions, Text};
pub use storage::{
    Cookie, Logins, Origin, Pair, PartitionKey, context_cookies, put_context_cookies,
};
pub use tabs::{Aim, Lost, MAX_TABS, Tab, Tabs, Watching};
pub use text::{bare, clean};
pub use transcript::{Transcript, TranscriptOptions};
pub use typing::Typed;
pub use upload::{File, Uploaded, file_name};
pub use view::Viewport;
pub use wait::{WaitFor, Waited};
pub use watch::{
    MediaPoint, WatchFrame, WatchLog, WatchMedia, WatchMoment, WatchOptions, WatchState,
    media_clock, seconds,
};

use secret::Book;

/// One attached tab. A clone is the same tab.
#[derive(Clone)]
pub struct Page(Arc<Inner>);

pub(crate) struct Inner {
    conn: Conn,
    /// The tab's own session. A frame of another site has one of its own (`frames`).
    session: Session,
    target: String,
    gone: signal::Sender<bool>,
    /// The browser was asked for all that the parts need.
    whole: signal::Sender<bool>,
    load: load::State,
    frames: Mutex<frames::State>,
    refs: Mutex<refs::Table>,
    notices: Mutex<notice::Notices>,
    dialogs: dialogs::State,
    view: Mutex<Viewport>,
    /// What must never be shown: shared by all tabs of a session.
    book: Mutex<Arc<Book>>,
    /// Which tab of a session it is: "t1"; "" for a page on its own.
    tab: Mutex<String>,
    parts: parts::Parts,
}

/// A page that does not keep it alive, for the handlers of its events.
#[derive(Clone)]
pub(crate) struct WeakPage(Weak<Inner>);

impl WeakPage {
    pub(crate) fn get(&self) -> Option<Page> {
        self.0.upgrade().map(Page)
    }
}

impl Page {
    /// Attaches to a tab and follows its loads. `book` is the session's, so that a tab's first request
    /// is scrubbed too.
    pub(crate) async fn attach_with(conn: &Conn, target: &str, book: Arc<Book>) -> Result<Page> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Attached {
            session_id: String,
        }
        let attached: Attached = conn
            .browser()
            .call(
                "Target.attachToTarget",
                json!({"targetId": target, "flatten": true}),
            )
            .await?;
        let page = Page(Arc::new(Inner {
            conn: conn.clone(),
            session: conn.session(&attached.session_id),
            target: target.to_string(),
            gone: signal::Sender::new(false),
            whole: signal::Sender::new(false),
            load: load::State::of(target),
            frames: Mutex::default(),
            refs: Mutex::default(),
            notices: Mutex::default(),
            dialogs: dialogs::State::default(),
            view: Mutex::new(Viewport::default()),
            book: Mutex::new(book),
            tab: Mutex::default(),
            parts: parts::Parts::default(),
        }));
        // Handlers first: an event without one is dropped.
        load::listen(&page);
        frames::listen(&page, &page.0.session, None);
        dialogs::listen(&page);
        parts::listen(&page);
        match page.unless_dialog(page.set_up()).await {
            Ok(Ok(())) => {
                page.0.whole.send_replace(true);
            }
            Ok(Err(e)) => {
                page.detach();
                return Err(e);
            }
            // A page that opens one as it loads answers nothing until it is answered.
            Err(_) => page.set_up_later(),
        }
        Ok(page)
    }

    /// Attaches to a tab that is on its own.
    pub async fn attach(conn: &Conn, target: &str) -> Result<Page> {
        Page::attach_with(conn, target, Arc::default()).await
    }

    async fn set_up(&self) -> Result<()> {
        load::enable(self).await?;
        frames::enable(&self.0.session).await?;
        // The page's size is this, whatever a window's frame takes.
        self.set_viewport(&Viewport::default()).await?;
        parts::enable(self).await
    }

    /// Sets the tab up once its dialog was answered.
    fn set_up_later(&self) {
        let page = self.clone();
        tokio::spawn(async move {
            loop {
                tokio::select! {
                    () = page.dialog_closed() => {}
                    () = page.gone() => return,
                }
                match page.unless_dialog(page.set_up()).await {
                    Ok(Ok(())) => break,
                    Ok(Err(e)) => {
                        tracing::debug!(error = %e, "a tab was not set up behind its dialog");
                        break;
                    }
                    Err(_) => {}
                }
            }
            page.0.whole.send_replace(true);
        });
    }

    /// Returns when the tab is set up.
    pub(crate) async fn whole(&self) {
        let mut whole = self.0.whole.subscribe();
        tokio::select! {
            _ = whole.wait_for(|whole| *whole) => {}
            () = self.gone() => {}
        }
    }

    /// Forgets the tab without closing it.
    pub fn detach(&self) {
        if self.0.gone.send_replace(true) {
            return;
        }
        parts::detached(self);
        for session in self.0.frames.lock().clear() {
            self.0.conn.forget(&session);
        }
        self.0.conn.forget(self.0.session.id());
    }

    pub fn is_gone(&self) -> bool {
        *self.0.gone.borrow()
    }

    /// Returns when the tab was detached or its browser went away.
    pub async fn gone(&self) {
        let mut gone = self.0.gone.subscribe();
        tokio::select! {
            _ = gone.wait_for(|gone| *gone) => {}
            () = self.0.conn.closed() => {}
        }
    }

    /// The tab in its browser.
    pub fn target(&self) -> &str {
        &self.0.target
    }

    /// The tab among its session's: "t1", or "" for a page on its own.
    pub fn tab(&self) -> String {
        self.0.tab.lock().clone()
    }

    /// The address and the title of the page that is shown, without a login in the address, as they may be
    /// shown.
    pub async fn info(&self) -> Result<(String, String)> {
        let (url, title) = self.raw_info().await?;
        Ok((self.scrub(&url), self.scrub(&title)))
    }

    /// [`info`](Page::info) with nothing masked, for what is compared or used and not shown.
    pub(crate) async fn raw_info(&self) -> Result<(String, String)> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct History {
            current_index: usize,
            entries: Vec<Entry>,
        }
        #[derive(Deserialize)]
        struct Entry {
            url: String,
            title: String,
        }
        // Not the target's address: that is where it was sent, also while that server has not answered.
        let mut history: History = self.session().call("Page.getNavigationHistory", ()).await?;
        if history.current_index >= history.entries.len() {
            return Err(Error::new(Kind::Browser, "the tab has no page"));
        }
        let entry = history.entries.swap_remove(history.current_index);
        Ok((bare(&entry.url), entry.title))
    }

    /// Takes out of a text what must never be shown.
    pub fn scrub(&self, text: &str) -> String {
        self.0.book.lock().scrub(text)
    }

    pub(crate) fn book(&self) -> Arc<Book> {
        self.0.book.lock().clone()
    }

    pub(crate) fn session(&self) -> &Session {
        &self.0.session
    }

    pub(crate) fn conn(&self) -> &Conn {
        &self.0.conn
    }

    pub(crate) fn parts(&self) -> &parts::Parts {
        &self.0.parts
    }

    pub(crate) fn weak(&self) -> WeakPage {
        WeakPage(Arc::downgrade(&self.0))
    }

    pub(crate) fn same(&self, other: &Page) -> bool {
        Arc::ptr_eq(&self.0, &other.0)
    }
}

#[cfg(test)]
mod looking_tests;
#[cfg(feature = "probe")]
mod probe;
#[cfg(test)]
mod testing;
#[cfg(test)]
mod tests;
