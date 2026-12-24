//! What each part keeps for a page, and the order in which the parts are told what happens to it.

use cdp::Session;

use crate::{Page, Result};
use crate::{
    cast, console, early, eval, guard, intercept, motion, network, pointer, render, secret,
    snapshot, storage, upload,
};

/// One field a part, locked by the part itself.
#[derive(Default)]
#[allow(dead_code)]
pub(crate) struct Parts {
    pub(crate) snapshot: parking_lot::Mutex<snapshot::State>,
    pub(crate) pointer: parking_lot::Mutex<pointer::State>,
    pub(crate) upload: parking_lot::Mutex<upload::State>,
    pub(crate) cast: parking_lot::Mutex<cast::State>,
    pub(crate) intercept: parking_lot::Mutex<intercept::State>,
    pub(crate) motion: parking_lot::Mutex<motion::State>,
    pub(crate) early: parking_lot::Mutex<early::State>,
    pub(crate) render: parking_lot::Mutex<render::State>,
    pub(crate) eval: parking_lot::Mutex<eval::State>,
    pub(crate) console: parking_lot::Mutex<console::State>,
    pub(crate) network: parking_lot::Mutex<network::State>,
    pub(crate) storage: parking_lot::Mutex<storage::State>,
    pub(crate) secret: parking_lot::Mutex<secret::State>,
    pub(crate) guard: parking_lot::Mutex<guard::State>,
}

/// Registers every part's handlers, before anything is enabled.
pub(crate) fn listen(page: &Page) {
    pointer::listen(page);
    upload::listen(page);
    cast::listen(page);
    early::listen(page);
    intercept::listen(page);
    console::listen(page);
    network::listen(page);
    guard::listen(page);
}

/// Asks the browser for what they need.
pub(crate) async fn enable(page: &Page) -> Result<()> {
    upload::enable(page).await?;
    motion::enable(page).await?;
    console::enable(page).await?;
    network::enable(page).await?;
    guard::enable(page).await?;
    Ok(())
}

/// The main frame shows another document, whose address is `url`.
pub(crate) fn new_document(page: &Page, url: &str) {
    // Before the secret of the last document is forgotten.
    cast::new_document(page);
    upload::new_document(page, url);
    storage::new_document(page, url);
    secret::new_document(page, url);
    guard::new_document(page);
}

/// A frame that runs in a process of its own can be reached.
pub(crate) async fn frame_attached(page: &Page, session: &Session) -> Result<()> {
    upload::frame_attached(page, session).await?;
    intercept::frame_attached(page, session).await?;
    guard::frame_attached(page, session).await?;
    network::frame_attached(page, session).await?;
    console::frame_attached(page, session).await?;
    motion::frame_attached(page, session).await?;
    Ok(())
}

/// The tab is let go.
pub(crate) fn detached(page: &Page) {
    upload::detached(page);
    cast::detached(page);
    render::detached(page);
    guard::detached(page);
}
