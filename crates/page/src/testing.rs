//! A page on the fake browser, for the tests of every part.

use cdp::Conn;
use cdp::fake::Fake;
use serde_json::{Value, json};

use crate::{Page, Tabs};

/// The session of the fake's one tab.
pub(crate) const TAB: &str = "TAB";
pub(crate) const FRAME: &str = "FRAME";

pub(crate) struct Site {
    pub(crate) conn: Conn,
    pub(crate) fake: Fake,
    pub(crate) page: Page,
}

/// A fake browser with one attached tab that shows a loaded, empty page.
pub(crate) async fn site() -> Site {
    let (conn, fake) = browser();
    let page = Page::attach(&conn, "TARGET").await.expect("a page");
    Site { conn, fake, page }
}

/// The same as the only tab of a session.
pub(crate) async fn tabbed() -> (Site, Tabs) {
    let (conn, fake) = browser();
    let tabs = Tabs::new(&conn, "TARGET", None).await.expect("tabs");
    let page = tabs.selected();
    (Site { conn, fake, page }, tabs)
}

/// The fake browser alone, which answers what an attach asks.
pub(crate) fn browser() -> (Conn, Fake) {
    let (conn, fake) = Fake::start();
    fake.on("Target.attachToTarget", |_| json!({"sessionId": TAB}));
    fake.on(
        "Page.getFrameTree",
        |_| json!({"frameTree": {"frame": {"id": FRAME, "loaderId": "L0", "url": "about:blank"}}}),
    );
    fake.on("Page.getNavigationHistory", |_| {
        json!({"currentIndex": 0, "entries": [{"url": "https://ada:pw@site.example/a", "title": "A page"}]})
    });
    fake.on(
        "Page.createIsolatedWorld",
        |_| json!({"executionContextId": 7}),
    );
    (conn, fake)
}

impl Site {
    /// An event of the tab.
    pub(crate) fn emit(&self, method: &str, params: Value) {
        self.fake.emit(TAB, method, params);
    }

    /// Returns when the events sent so far were handled.
    pub(crate) async fn settled(&self) {
        // The answer of a call comes after the events; their handlers run on the session's own task.
        self.conn.session(TAB).tell("Test.fence", ()).await.unwrap();
        let (tx, rx) = tokio::sync::oneshot::channel();
        let tx = std::sync::Mutex::new(Some(tx));
        let _heard = self.conn.session(TAB).on("Test.fence", move |_| {
            if let Some(tx) = tx.lock().unwrap().take() {
                let _ = tx.send(());
            }
        });
        self.emit("Test.fence", json!({}));
        rx.await.unwrap();
    }

    /// The main frame goes to another document, which loads.
    pub(crate) fn navigated(&self, loader: &str, url: &str) {
        navigated(&self.fake, loader, url);
    }
}

/// [`Site::navigated`] for the script of a fake.
pub(crate) fn navigated(fake: &Fake, loader: &str, url: &str) {
    let step = |name: &str| json!({"frameId": FRAME, "loaderId": loader, "name": name});
    let frame = json!({"id": FRAME, "loaderId": loader, "url": url});
    for (method, params) in [
        ("Page.frameStartedLoading", json!({"frameId": FRAME})),
        ("Page.lifecycleEvent", step("init")),
        ("Page.frameNavigated", json!({"frame": frame})),
        ("Page.lifecycleEvent", step("load")),
        ("Page.frameStoppedLoading", json!({"frameId": FRAME})),
    ] {
        fake.emit(TAB, method, params);
    }
}
