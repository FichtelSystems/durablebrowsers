//! A server of a few pages that keeps what it was asked for.

use std::future::Future;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use axum::Router;
use axum::body::Bytes;
use axum::http::{HeaderMap, Method, StatusCode, Uri, header};
use axum::response::{IntoResponse, Response};

pub(crate) struct Web {
    pub(crate) port: u16,
    hits: Arc<Mutex<Vec<String>>>,
}

impl Web {
    /// Serves these pages; `/echo` answers with what it was sent, `?to=` goes on to another address, and
    /// everything else is not there.
    pub(crate) async fn start(pages: &[(&str, &str)]) -> Web {
        let pages: Vec<(String, String)> = pages
            .iter()
            .map(|(path, body)| (path.to_string(), body.to_string()))
            .collect();
        let hits: Arc<Mutex<Vec<String>>> = Arc::default();
        let seen = hits.clone();
        let app = Router::new().fallback(
            move |_: Method, uri: Uri, headers: HeaderMap, body: Bytes| {
                seen.lock().unwrap().push(uri.path().to_string());
                let answer = answer(&pages, &uri, &headers, body);
                async move { answer }
            },
        );
        let listener = tokio::net::TcpListener::bind("127.0.0.1:0").await.unwrap();
        let port = listener.local_addr().unwrap().port();
        tokio::spawn(async move { axum::serve(listener, app).await });
        Web { port, hits }
    }

    pub(crate) fn at(&self, path: &str) -> String {
        format!("http://127.0.0.1:{}{path}", self.port)
    }

    #[allow(dead_code)]
    pub(crate) fn forget(&self) {
        self.hits.lock().unwrap().clear();
    }

    /// The paths it was asked for, sorted, each once.
    #[allow(dead_code)]
    pub(crate) fn hits(&self) -> Vec<String> {
        let mut hits = self.hits.lock().unwrap().clone();
        hits.sort();
        hits.dedup();
        hits
    }
}

fn answer(pages: &[(String, String)], uri: &Uri, headers: &HeaderMap, body: Bytes) -> Response {
    if let Some(to) = uri.query().and_then(|q| q.strip_prefix("to=")) {
        return (StatusCode::FOUND, [(header::LOCATION, to.to_string())]).into_response();
    }
    if uri.path() == "/echo" {
        let kind = headers.get(header::CONTENT_TYPE);
        let kind = kind.map_or("text/plain", |k| k.to_str().unwrap());
        return (
            [
                (header::CONTENT_TYPE, kind.to_string()),
                (header::SET_COOKIE, "sid=hunter2".into()),
            ],
            body,
        )
            .into_response();
    }
    let Some((path, body)) = pages.iter().find(|(path, _)| path == uri.path()) else {
        return (StatusCode::NOT_FOUND, "nothing").into_response();
    };
    let kind = match path.rsplit_once('.').map(|(_, end)| end) {
        Some("js") => "text/javascript",
        Some("pdf") => "application/pdf",
        _ => "text/html; charset=utf-8",
    };
    ([(header::CONTENT_TYPE, kind)], body.clone()).into_response()
}

/// Waits until `done` answers with something, at most ten seconds.
#[allow(dead_code)]
pub(crate) async fn until<T, F: Future<Output = Option<T>>>(
    what: &str,
    mut done: impl FnMut() -> F,
) -> T {
    for _ in 0..200 {
        if let Some(it) = done().await {
            return it;
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    panic!("waited for {what}");
}
