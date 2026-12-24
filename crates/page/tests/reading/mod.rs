//! A real Chrome and the test site's pages, for the tests that need both.

use axum::Router;
use axum::extract::Path;
use axum::http::{StatusCode, header};
use axum::response::{Html, IntoResponse, Response};
use axum::routing::get;
use cdp::Conn;
use page::Page;
use serde::Deserialize;
use serde_json::json;

use crate::chrome::Chrome;

pub(crate) struct Browser {
    pub(crate) conn: Conn,
    /// `http://127.0.0.1:port`; the same port on `localhost` is another site.
    pub(crate) site: String,
    _chrome: Chrome,
}

impl Browser {
    pub(crate) async fn start() -> Browser {
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let site = format!("http://{}", listener.local_addr().unwrap());
        tokio::spawn(async move { axum::serve(listener, pages()).await });

        let chrome = Chrome::start().await;
        Browser {
            conn: chrome.conn.clone(),
            site,
            _chrome: chrome,
        }
    }

    /// A new tab that shows a page of the site.
    pub(crate) async fn open(&self, path: &str) -> Page {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Made {
            target_id: String,
        }
        let made: Made = self
            .conn
            .browser()
            .call("Target.createTarget", json!({"url": "about:blank"}))
            .await
            .unwrap();
        let page = Page::attach(&self.conn, &made.target_id).await.unwrap();
        page.navigate(&format!("{}{path}", self.site))
            .await
            .unwrap();
        page
    }

    /// Runs a script in a tab, as its page does.
    pub(crate) async fn script(&self, page: &Page, script: &str) {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Attached {
            session_id: String,
        }
        let attached: Attached = self
            .conn
            .browser()
            .call(
                "Target.attachToTarget",
                json!({"targetId": page.target(), "flatten": true}),
            )
            .await
            .unwrap();
        let session = self.conn.session(&attached.session_id);
        session
            .tell("Runtime.evaluate", json!({"expression": script}))
            .await
            .unwrap();
        self.conn.forget(&attached.session_id);
    }
}

const CAPTIONS: &str = r#"<!doctype html><title>A talk</title><main><h1>A talk</h1><video controls>
<track kind="captions" srclang="en" label="English" src="/en.vtt">
<track kind="subtitles" srclang="de" label="Deutsch" src="/de.vtt" default></video></main>"#;
const ENGLISH: &str = "WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nHello <b>there</b>\n\n\
                       01:02:05.500 --> 01:02:07.000\nTwo lines\nof &amp; one cue\n";
const GERMAN: &str = "WEBVTT\n\n00:00:02.000 --> 00:00:04.000\nHallo\n";

/// `/frame/cross` is the file `frame-cross.html`, as in the test site.
fn pages() -> Router {
    let vtt = |text: &'static str| {
        get(move || async move { ([(header::CONTENT_TYPE, "text/vtt")], text) })
    };
    let list: String = (0..3000)
        .map(|i| format!("<li><a href=/list/{i}>Item {i}</a></li>"))
        .collect();
    let list =
        format!("<!doctype html><title>List</title><main><h1>List</h1><ul>{list}</ul></main>");
    Router::new()
        .route("/captions", get(|| async { Html(CAPTIONS) }))
        .route("/en.vtt", vtt(ENGLISH))
        .route("/de.vtt", vtt(GERMAN))
        .route("/list", get(|| async { Html(list) }))
        .route("/{*path}", get(file))
}

async fn file(Path(path): Path<String>) -> Response {
    let name = path.replace('/', "-");
    let pages = concat!(env!("CARGO_MANIFEST_DIR"), "/../fixture/pages");
    match std::fs::read_to_string(format!("{pages}/{name}.html")) {
        Ok(text) => Html(text).into_response(),
        Err(_) => StatusCode::NOT_FOUND.into_response(),
    }
}
