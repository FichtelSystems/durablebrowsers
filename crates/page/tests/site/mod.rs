//! A small web server with the test site's pages and those of these tests, and a tab of a real Chrome on it.
#![allow(dead_code, unreachable_pub)]

use std::path::PathBuf;
use std::time::Duration;

use axum::Router;
use axum::body::Bytes;
use axum::extract::Path;
use axum::http::header;
use axum::response::{Html, IntoResponse, Response};
use axum::routing::{get, post};
use page::{ClickOptions, Error, Field, Page, Tabs};
use serde_json::Value;
use tokio::sync::{Semaphore, SemaphorePermit};

use crate::chrome::Chrome;

/// Opens a page of the site, or ends the test when no real browser is wanted.
macro_rules! open {
    ($path:literal) => {
        match Site::open($path).await {
            Some(site) => site,
            None => return,
        }
    };
}
pub(crate) use open;

pub fn field(r: &str, value: &str) -> Field {
    Field {
        r: r.into(),
        value: value.into(),
    }
}

/// So many browsers at once, for the times in these tests to mean something.
static BROWSERS: Semaphore = Semaphore::const_new(3);

pub struct Site {
    pub tabs: Tabs,
    pub page: Page,
    /// `http://localhost:1234`, without a slash at its end.
    pub url: String,
    pub folder: tempfile::TempDir,
    _chrome: Chrome,
    _permit: SemaphorePermit<'static>,
}

async fn shown(Path(path): Path<String>) -> Response {
    let name = path.replace('/', "-");
    let own = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("tests/site");
    let fixture = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../fixture/pages");
    for folder in [own, fixture] {
        if let Ok(html) = std::fs::read_to_string(folder.join(format!("{name}.html"))) {
            return Html(html).into_response();
        }
    }
    (axum::http::StatusCode::NOT_FOUND, "no such page").into_response()
}

async fn file(name: &'static str) -> Response {
    // Slower than a page takes to say that it began to load.
    tokio::time::sleep(Duration::from_millis(300)).await;
    let as_file = format!("attachment; filename=\"{name}\"");
    ([(header::CONTENT_DISPOSITION, as_file)], "a,b\n1,2\n").into_response()
}

async fn sent(body: Bytes) -> Html<String> {
    let text = String::from_utf8_lossy(&body).into_owned();
    let line = |start: &str| {
        let at = text.find(start).map_or("", |at| &text[at..]);
        at.lines().next().unwrap_or_default().to_string()
    };
    Html(format!(
        "<title>Sent</title><p id=out>{} {}</p>",
        line("filename="),
        line("hello")
    ))
}

impl Site {
    /// A tab on a page of the site; `None` when no real browser is wanted.
    pub async fn open(path: &str) -> Option<Site> {
        if !crate::chrome::wanted() {
            return None;
        }
        let permit = BROWSERS.acquire().await.expect("a turn");
        let app = Router::new()
            .route("/download/report.csv", get(|| file("report.csv")))
            .route("/download/device", get(|| file("CON.csv")))
            .route("/upload/send", post(sent))
            .route("/{*path}", get(shown));
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0")
            .await
            .expect("a port");
        let port = listener.local_addr().expect("its address").port();
        tokio::spawn(async move { axum::serve(listener, app).await });
        let chrome = Chrome::start().await;
        let tabs = Tabs::new(&chrome.conn, &chrome.target, None)
            .await
            .expect("tabs");
        let folder = tempfile::tempdir().expect("a folder");
        tabs.uploads_to(folder.path().join("uploads"));
        tabs.downloads_to(folder.path().join("downloads"))
            .await
            .expect("downloads");
        let page = tabs.selected();
        let url = format!("http://localhost:{port}");
        page.navigate(&format!("{url}/{path}"))
            .await
            .expect("the page");
        Some(Site {
            tabs,
            page,
            url,
            folder,
            _chrome: chrome,
            _permit: permit,
        })
    }

    pub fn conn(&self) -> &cdp::Conn {
        &self._chrome.conn
    }

    pub async fn js(&self, expression: &str) -> Value {
        self.page.probe_js(expression).await.expect(expression)
    }

    /// The text of the element with an id.
    pub async fn text(&self, id: &str) -> String {
        let text = self
            .js(&format!("document.getElementById({id:?}).textContent"))
            .await;
        text.as_str().unwrap_or_default().to_string()
    }

    /// What `#out` says once it says something else than `not`, within a second.
    pub async fn out(&self, not: &str) -> String {
        for _ in 0..20 {
            let text = self.text("out").await;
            if text != not {
                return text;
            }
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
        not.to_string()
    }

    pub async fn at(&self, css: &str) -> String {
        self.page.probe_ref(css).await.expect(css)
    }

    pub async fn click(&self, css: &str) -> Result<page::Acted, Error> {
        let r = self.at(css).await;
        self.page.click(&r, &ClickOptions::default()).await
    }
}
