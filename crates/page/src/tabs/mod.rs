//! The tabs of a session: its page and every page that opens from it, all in one browser context.

mod aim;
mod attach;
mod follow;
mod state;

use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use cdp::{Conn, Subscription};
use parking_lot::Mutex;
use serde_json::{Value, json};
use tokio::sync::watch;

pub use aim::{Aim, Watching};
pub(crate) use state::{Entry, State};
pub use state::{Lost, Tab};

use crate::error::fail;
use crate::secret::Book;
use crate::{Page, Result, clean, downloads, storage};

/// The most tabs a session has.
pub const MAX_TABS: usize = 10;
/// How long a tab may take to be attached, and to say its address or be shown.
const ATTACH: Duration = Duration::from_millis(if cfg!(test) { 500 } else { 10_000 });
const ANSWER: Duration = Duration::from_millis(if cfg!(test) { 100 } else { 2000 });
/// How long the browser may take over a call that changes a tab.
pub(crate) const CHANGE: Duration = Duration::from_secs(5);

/// The tabs of a session. A clone is the same.
#[derive(Clone)]
pub struct Tabs(pub(crate) Arc<Inner>);

pub(crate) type Weak = std::sync::Weak<Inner>;

pub(crate) struct Inner {
    pub(crate) conn: Conn,
    /// The browser context new tabs go into; `None` for the browser's own.
    pub(crate) context: Option<String>,
    /// The id of the context whose tabs are the session's.
    within: String,
    /// Held while a tab is made here, so that the browser's word of it is not taken for a pop-up.
    making: tokio::sync::Mutex<()>,
    /// Held while a tab over the limit is closed: a storm of them goes one by one.
    closing: tokio::sync::Mutex<()>,
    pub(crate) state: Mutex<State>,
    lost: watch::Sender<Option<Lost>>,
    /// Counts what an action may lead to beside its page: a new tab, a download.
    stirs: watch::Sender<u64>,
    aims: Mutex<aim::Watchers>,
    pub(crate) downloads: Mutex<downloads::State>,
    pub(crate) subscriptions: Mutex<Vec<Subscription>>,
    uploads: Mutex<Option<PathBuf>>,
    pub(crate) brought: Mutex<storage::Waiting>,
    pub(crate) book: Arc<Book>,
}

impl Tabs {
    /// Attaches to a session's page and follows what opens from it. `context` is the session's in a browser
    /// that it shares; without one the browser is its own.
    pub async fn new(conn: &Conn, target: &str, context: Option<&str>) -> Result<Tabs> {
        let within = match context {
            Some(context) => context.to_string(),
            None => {
                let info: Value = conn
                    .browser()
                    .call("Target.getTargetInfo", json!({"targetId": target}))
                    .await?;
                info["targetInfo"]["browserContextId"]
                    .as_str()
                    .unwrap_or_default()
                    .to_string()
            }
        };
        let book = Arc::new(Book::default());
        let page = Page::attach_with(conn, target, book.clone()).await?;
        let first = Entry {
            id: "t1".into(),
            target: target.into(),
            url: String::new(),
            page: Some(page.clone()),
            ready: watch::Sender::new(true),
        };
        let tabs = Tabs(Arc::new(Inner {
            conn: conn.clone(),
            context: context.map(str::to_string),
            within,
            making: tokio::sync::Mutex::default(),
            closing: tokio::sync::Mutex::default(),
            state: Mutex::new(State {
                list: vec![first],
                shown: watch::Sender::new(page.clone()),
                recent: Vec::new(),
                next: 2,
                known: vec![target.into()],
                closed: false,
                losing: None,
            }),
            lost: watch::Sender::new(None),
            stirs: watch::Sender::new(0),
            aims: Mutex::default(),
            downloads: Mutex::default(),
            subscriptions: Mutex::default(),
            uploads: Mutex::default(),
            brought: Mutex::default(),
            book,
        }));
        tabs.adopt(&page, "t1");
        // Handlers first: an event without one is dropped.
        follow::listen(&tabs);
        let discover = json!({"discover": true});
        if let Err(e) = conn
            .browser()
            .tell("Target.setDiscoverTargets", discover)
            .await
        {
            tabs.detach().await;
            return Err(e.into());
        }
        Ok(tabs)
    }

    pub(crate) fn of(weak: &Weak) -> Option<Tabs> {
        weak.upgrade().map(Tabs)
    }

    /// Makes a page one of these tabs.
    fn adopt(&self, page: &Page, id: &str) {
        *page.0.tab.lock() = id.to_string();
        page.parts().pointer.lock().tabs = Arc::downgrade(&self.0);
    }

    /// The tab that calls act on.
    pub fn selected(&self) -> Page {
        self.0.state.lock().selected()
    }

    /// The selected tab, and each one that is selected later.
    pub(crate) fn selection(&self) -> watch::Receiver<Page> {
        self.0.state.lock().shown.subscribe()
    }

    pub fn count(&self) -> usize {
        self.0.state.lock().list.len()
    }

    /// Every tab that is attached.
    pub fn pages(&self) -> Vec<Page> {
        let state = self.0.state.lock();
        state.list.iter().filter_map(|e| e.page.clone()).collect()
    }

    /// The tabs in the order they opened, with the page each shows.
    pub async fn list(&self) -> Vec<Tab> {
        let rows: Vec<(String, String, String, watch::Receiver<bool>)> = {
            let state = self.0.state.lock();
            let row = |e: &Entry| {
                let (id, target) = (e.id.clone(), e.target.clone());
                (id, target, e.url.clone(), e.ready.subscribe())
            };
            state.list.iter().map(row).collect()
        };
        let read = rows.into_iter().map(async |(id, target, url, mut ready)| {
            let _ = tokio::time::timeout(ATTACH, ready.wait_for(|r| *r)).await;
            let (page, selected) = {
                let state = self.0.state.lock();
                let page = state.at(&target).and_then(|at| state.list[at].page.clone());
                (page, state.selected().target() == target)
            };
            let info = async { page?.info().await.ok() };
            let info = tokio::time::timeout(ANSWER, info).await.ok().flatten();
            let (url, title) = info.unwrap_or((url, String::new()));
            Tab {
                id,
                url,
                title,
                selected,
            }
        });
        futures::future::join_all(read).await
    }

    /// Opens a tab, shows an address in it when one is given, and selects it. The answer is its id, and a
    /// remark on the load.
    pub async fn open(&self, url: Option<&str>) -> Result<(String, Option<String>)> {
        let (id, page) = self.create(None).await?;
        self.select(&id).await?;
        let Some(url) = url else {
            return Ok((id, None));
        };
        match page.navigate(url).await {
            Ok(remark) => Ok((id, remark)),
            Err(e) => Err(e.during(&format!("tab {id} is open and selected"))),
        }
    }

    /// Opens an empty tab for files and selects it. Its size is its own: no other tab takes it over.
    pub(crate) async fn open_empty(&self) -> Result<(String, Page)> {
        let (id, page) = self.create(None).await?;
        page.parts().render.lock().own = true;
        self.select(&id).await?;
        Ok((id, page))
    }

    fn target_of(&self, id: &str) -> Result<(String, watch::Receiver<bool>)> {
        let state = self.0.state.lock();
        match state.list.iter().find(|e| e.id == id) {
            Some(entry) => Ok((entry.target.clone(), entry.ready.subscribe())),
            None => fail!(
                NotFound,
                "no tab {:?}: browser_tabs lists them",
                clean(id, 20)
            ),
        }
    }

    /// Makes a tab the one that calls act on.
    pub async fn select(&self, id: &str) -> Result<()> {
        let (target, mut ready) = self.target_of(id)?;
        let _ = tokio::time::timeout(ATTACH, ready.wait_for(|r| *r)).await;
        let (from, to) = {
            let mut state = self.0.state.lock();
            let page = state.at(&target).and_then(|at| state.list[at].page.clone());
            let Some(page) = page else {
                fail!(
                    NotFound,
                    "tab {id} is gone: browser_tabs lists the ones that are open"
                );
            };
            let from = state.selected();
            if from.same(&page) {
                return Ok(());
            }
            state.shown.send_replace(page.clone());
            state.recent.retain(|t| t != from.target());
            state.recent.push(from.target().to_string());
            (from, page)
        };
        self.switched(&from, &to).await;
        Ok(())
    }

    /// Puts a change of the selected tab into effect.
    pub(crate) async fn switched(&self, from: &Page, to: &Page) {
        // What no answer has said yet is said by the tab that answers now.
        for line in from.take_notices() {
            to.notice(&line);
        }
        let show = async {
            // One stopped in a dialog takes nothing; it is made so once it is answered.
            if to.dialog().is_none() {
                to.look_like(from).await;
            }
            let _ = self
                .0
                .conn
                .browser()
                .tell("Target.activateTarget", json!({"targetId": to.target()}))
                .await;
        };
        let _ = tokio::time::timeout(ANSWER, show).await;
    }

    /// Closes a tab and says which one is selected then.
    pub async fn close(&self, id: &str) -> Result<String> {
        let (target, _) = self.target_of(id)?;
        let ((gone, next), lost) = {
            let mut state = self.0.state.lock();
            let Some(at) = state.at(&target) else {
                fail!(NotFound, "tab {id} is gone already");
            };
            if state.list[at].page.is_some() && state.attached_besides(&target) == 0 {
                fail!(
                    Refused,
                    "tab {id} is the session's only tab: browser_close ends the session"
                );
            }
            // Out of the list first: the events of its closing are not a loss.
            (state.remove(at), state.lost_now())
        };
        if let Some(how) = lost {
            self.lose(how);
        }
        if let Some(page) = &gone.page {
            page.release_dialog().await;
        }
        self.close_target(&target).await;
        if let Some(page) = &gone.page {
            page.detach();
            if let Some(next) = next {
                self.switched(page, &next).await;
            }
        }
        Ok(self.selected().tab())
    }

    /// Returns when the session has no tab left, and says how it lost the last one.
    pub async fn lost(&self) -> Lost {
        let mut lost = self.0.lost.subscribe();
        tokio::select! {
            biased;
            how = async { lost.wait_for(Option::is_some).await.ok().and_then(|how| *how) } => {
                how.unwrap_or(Lost::Detached)
            }
            () = self.0.conn.closed() => Lost::Browser,
        }
    }

    /// Forgets every tab without closing it.
    pub async fn detach(&self) {
        let pages: Vec<Page> = {
            let mut state = self.0.state.lock();
            if state.closed {
                return;
            }
            state.closed = true;
            state.list.iter().filter_map(|e| e.page.clone()).collect()
        };
        self.0.subscriptions.lock().clear();
        self.lose(Lost::Detached);
        for page in pages {
            page.detach();
        }
    }

    /// Only the first way it was lost counts.
    fn lose(&self, how: Lost) {
        self.0.lost.send_if_modified(|lost| {
            let first = lost.is_none();
            lost.get_or_insert(how);
            first
        });
    }

    /// The folder for the files that pages are given; it is made when the first one comes.
    pub fn uploads_to(&self, folder: PathBuf) {
        *self.0.uploads.lock() = Some(folder);
    }

    pub(crate) fn uploads(&self) -> Option<PathBuf> {
        self.0.uploads.lock().clone()
    }

    pub(crate) fn stirs(&self) -> u64 {
        *self.0.stirs.borrow()
    }

    pub(crate) fn stir(&self) {
        self.0.stirs.send_modify(|n| *n += 1);
    }

    /// Waits until a tab opened or a download began since `mark` was read.
    pub(crate) async fn stirred(&self, mark: u64, limit: Duration) {
        let mut stirs = self.0.stirs.subscribe();
        let _ = tokio::time::timeout(limit, stirs.wait_for(|n| *n != mark)).await;
    }

    /// Says a line in the next answer, whichever tab gives it.
    pub(crate) fn notice(&self, line: &str) {
        self.selected().notice(line);
    }
}

impl Page {
    /// The tabs this one is among.
    pub(crate) fn tabs(&self) -> Option<Tabs> {
        Tabs::of(&self.parts().pointer.lock().tabs)
    }
}

#[cfg(test)]
pub(crate) mod tests;
