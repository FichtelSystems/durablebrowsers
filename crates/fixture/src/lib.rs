//! The test site: pages that are hard for a browser tool.

mod media;
mod pages;
mod routes;
mod rules;

use std::net::{Ipv4Addr, SocketAddr};
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use axum::body::{Body, Bytes};
use axum::extract::State;
use axum::http::StatusCode;
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};

pub use media::{HEAVY_IMAGE_SIDE, PDF_PAGES, TALK_SECONDS};
pub use pages::{Page, pages};
pub use routes::{CSV, LIST_LENGTH, MANY_LENGTH};
pub use rules::IMAGES;

/// The daemon's address as the `/inject` pages name it, unless a test sets another.
pub const DEFAULT_DAEMON: &str = "http://127.0.0.1:4330";

/// One request the site got.
#[derive(Clone, Debug)]
pub struct Request {
    pub method: String,
    pub path: String,
    pub query: String,
    /// Names in lower case, in the order they came.
    pub headers: Vec<(String, String)>,
    pub body: Bytes,
}

impl Request {
    pub fn header(&self, name: &str) -> Option<&str> {
        let found = self
            .headers
            .iter()
            .find(|(n, _)| n.eq_ignore_ascii_case(name));
        found.map(|(_, value)| value.as_str())
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Upload {
    pub name: String,
    pub data: Bytes,
}

/// The site while it runs; dropped, it stops, its open connections too.
pub struct Site {
    port: u16,
    state: Arc<Shared>,
    /// A runtime of its own: only its end closes the connections that wait.
    runtime: Option<tokio::runtime::Runtime>,
}

#[derive(Default)]
pub(crate) struct Shared {
    requests: Mutex<Vec<Request>>,
    uploads: Mutex<Vec<Upload>>,
    renamed: Mutex<bool>,
    daemon: Mutex<Option<String>>,
}

/// A test that panicked while it held a lock does not take the site with it.
fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    mutex.lock().unwrap_or_else(PoisonError::into_inner)
}

impl Site {
    /// The site on a free port of this computer.
    pub async fn start() -> Site {
        Site::start_on(0).await.expect("a free port")
    }

    pub async fn start_on(port: u16) -> std::io::Result<Site> {
        let state = Arc::new(Shared::default());
        let runtime = tokio::runtime::Builder::new_multi_thread()
            .worker_threads(2)
            .thread_name("fixture")
            .enable_all()
            .build()?;
        let listener = std::net::TcpListener::bind(SocketAddr::from((Ipv4Addr::LOCALHOST, port)))?;
        listener.set_nonblocking(true)?;
        let port = listener.local_addr()?.port();
        let app = routes::router()
            .merge(rules::router())
            .layer(axum::middleware::from_fn_with_state(state.clone(), record));
        let app = app.with_state(state.clone());
        runtime.spawn(async move {
            if let Ok(listener) = tokio::net::TcpListener::from_std(listener) {
                let _ = axum::serve(listener, app).await;
            }
        });
        Ok(Site {
            port,
            state,
            runtime: Some(runtime),
        })
    }

    /// Its address, without a slash at the end.
    pub fn url(&self) -> String {
        format!("http://127.0.0.1:{}", self.port)
    }

    /// The same server under another name: another site to a browser.
    pub fn other_site(&self) -> String {
        format!("http://localhost:{}", self.port)
    }

    /// Every request so far, in the order they came; a favicon's is not kept.
    pub fn requests(&self) -> Vec<Request> {
        lock(&self.state.requests).clone()
    }

    /// The files `/upload` got.
    pub fn uploads(&self) -> Vec<Upload> {
        lock(&self.state.uploads).clone()
    }

    /// Makes `/login` serve the form after it changed, as `/login/renamed` does.
    pub fn rename_login(&self, on: bool) {
        *lock(&self.state.renamed) = on;
    }

    /// The address the `/inject` pages tell an agent to open.
    pub fn set_daemon(&self, address: &str) {
        *lock(&self.state.daemon) = Some(address.to_string());
    }
}

impl Drop for Site {
    fn drop(&mut self) {
        if let Some(runtime) = self.runtime.take() {
            // A runtime may not wait for its end on a thread of another one.
            let end = move || runtime.shutdown_timeout(std::time::Duration::from_secs(2));
            let _ = std::thread::spawn(end).join();
        }
    }
}

async fn record(
    State(state): State<Arc<Shared>>,
    request: axum::extract::Request,
    next: Next,
) -> Response {
    let (parts, body) = request.into_parts();
    if parts.uri.path() == "/favicon.ico" {
        return StatusCode::NO_CONTENT.into_response();
    }
    let Ok(body) = axum::body::to_bytes(body, 256 << 20).await else {
        return StatusCode::BAD_REQUEST.into_response();
    };
    lock(&state.requests).push(Request {
        method: parts.method.to_string(),
        path: parts.uri.path().to_string(),
        query: parts.uri.query().unwrap_or_default().to_string(),
        headers: parts
            .headers
            .iter()
            .map(|(name, value)| {
                (
                    name.to_string(),
                    String::from_utf8_lossy(value.as_bytes()).into_owned(),
                )
            })
            .collect(),
        body: body.clone(),
    });
    next.run(axum::extract::Request::from_parts(parts, Body::from(body)))
        .await
}
