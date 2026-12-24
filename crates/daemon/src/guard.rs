//! In front of every route: who may ask. Any program and any web page of this computer can reach a port of
//! loopback, so the name the request is for, where it comes from and what it holds are checked on each.

use std::sync::Arc;

use axum::extract::{Request, State};
use axum::http::header::{
    ACCESS_CONTROL_ALLOW_HEADERS, ACCESS_CONTROL_ALLOW_METHODS, ACCESS_CONTROL_ALLOW_ORIGIN,
    ACCESS_CONTROL_MAX_AGE, AUTHORIZATION, CACHE_CONTROL, HOST, ORIGIN, VARY,
    X_CONTENT_TYPE_OPTIONS,
};
use axum::http::{HeaderMap, HeaderValue, Method, StatusCode};
use axum::middleware::Next;
use axum::response::{IntoResponse, Response};
use parking_lot::Mutex;
use serde_json::json;
use store::{Key, Store};

use crate::proof::{Owner, random_hex, same};

/// Where the window's page comes from, on Windows and elsewhere.
const WINDOW: [&str; 2] = ["http://tauri.localhost", "tauri://localhost"];

/// View tokens that count at once; a window that is opened again gets a new one.
const VIEWS: usize = 16;

pub(crate) struct Guard {
    owner: Owner,
    store: Arc<Store>,
    /// The page's dev server.
    dev_origin: Option<String>,
    views: Mutex<Vec<String>>,
}

/// Why a request is not answered.
#[derive(Debug)]
pub(crate) struct Refused(pub(crate) StatusCode, pub(crate) String);

impl IntoResponse for Refused {
    fn into_response(self) -> Response {
        let body = json!({"error": {"message": self.1}});
        (self.0, axum::Json(body)).into_response()
    }
}

fn refused(status: StatusCode, why: &str) -> Refused {
    Refused(status, why.to_string())
}

impl Guard {
    pub(crate) fn new(owner: Owner, store: Arc<Store>, dev_origin: Option<String>) -> Guard {
        Guard {
            owner,
            store,
            dev_origin,
            views: Mutex::default(),
        }
    }

    pub(crate) fn owner(&self) -> &Owner {
        &self.owner
    }

    fn is_window(&self, origin: &str) -> bool {
        WINDOW.contains(&origin) || self.dev_origin.as_deref() == Some(origin)
    }

    /// The key a program calls with.
    pub(crate) fn key(&self, headers: &HeaderMap) -> Result<Key, Refused> {
        let sent = bearer(headers).ok_or_else(|| {
            refused(
                StatusCode::UNAUTHORIZED,
                "A key is needed: Authorization: Bearer dbk_….",
            )
        })?;
        // A client whose key is unknown has a new one made; one whose key was taken away does not.
        self.store.check_key(sent).map_err(|e| match e {
            store::Error::BadKey => refused(StatusCode::UNAUTHORIZED, "The key is not valid."),
            store::Error::Revoked => refused(
                StatusCode::FORBIDDEN,
                "This client's key was revoked, so nothing was done.",
            ),
            e => Refused(StatusCode::INTERNAL_SERVER_ERROR, e.to_string()),
        })
    }

    /// Whether the request holds the owner's token, which only programs of this user can read.
    pub(crate) fn is_owner(&self, headers: &HeaderMap) -> Result<(), Refused> {
        match bearer(headers) {
            Some(sent) if self.owner.is(sent) => Ok(()),
            _ => Err(refused(
                StatusCode::UNAUTHORIZED,
                "The owner's token is needed.",
            )),
        }
    }

    /// A token that only looks.
    pub(crate) fn new_view(&self) -> String {
        let token = format!("dbv_{}", random_hex(32));
        let mut views = self.views.lock();
        if views.len() >= VIEWS {
            views.remove(0);
        }
        views.push(token.clone());
        token
    }

    pub(crate) fn is_view(&self, sent: Option<&str>) -> Result<(), Refused> {
        let sent = sent.unwrap_or_default().as_bytes();
        // All are compared: the time says nothing about which one is near.
        let views = self.views.lock();
        let known = views.iter().filter(|v| same(v.as_bytes(), sent)).count();
        if known > 0 {
            Ok(())
        } else {
            Err(refused(
                StatusCode::UNAUTHORIZED,
                "A view token is needed: POST /view/token.",
            ))
        }
    }
}

/// Whether a request names this computer. A page whose own name was made to lead here names itself. The port
/// may be another one: that of a forward from another computer.
fn is_here(host: &str) -> bool {
    let name = match host.rsplit_once(':') {
        Some((name, port)) if port.bytes().all(|b| b.is_ascii_digit()) => name,
        _ => host,
    };
    name.eq_ignore_ascii_case("localhost") || name == "127.0.0.1" || name == "[::1]"
}

pub(crate) fn bearer(headers: &HeaderMap) -> Option<&str> {
    let value = headers.get(AUTHORIZATION)?.to_str().ok()?;
    let (scheme, token) = value.split_once(' ')?;
    scheme.eq_ignore_ascii_case("bearer").then(|| token.trim())
}

/// The first step of every request.
pub(crate) async fn check(
    State(guard): State<Arc<Guard>>,
    request: Request,
    next: Next,
) -> Response {
    let headers = request.headers();
    let text = |name| {
        headers
            .get(name)
            .map(|v: &HeaderValue| v.to_str().unwrap_or("?"))
    };
    let mut hosts = headers.get_all(HOST).iter();
    let host = hosts.next().and_then(|h| h.to_str().ok());
    if hosts.next().is_some() || !host.is_some_and(is_here) {
        return refused(
            StatusCode::MISDIRECTED_REQUEST,
            "This is not the address of durablebrowsers.",
        )
        .into_response();
    }
    // A browser says where a request comes from. Only the window's page is one of ours, and only to look.
    let view = request.uri().path().starts_with("/view/") && request.uri().path() != "/view/token";
    let origin = text(ORIGIN).map(str::to_string);
    let from_page = origin.is_some() || headers.contains_key("sec-fetch-site");
    let allowed = match &origin {
        Some(origin) => view && guard.is_window(origin),
        None => !from_page,
    };
    if !allowed {
        return refused(StatusCode::FORBIDDEN, "No web page may ask here.").into_response();
    }
    let asks_first = request.method() == Method::OPTIONS;
    let mut response = if asks_first && origin.is_some() {
        StatusCode::NO_CONTENT.into_response()
    } else {
        next.run(request).await
    };
    let headers = response.headers_mut();
    if let Some(origin) = origin.and_then(|o| HeaderValue::from_str(&o).ok()) {
        headers.insert(ACCESS_CONTROL_ALLOW_ORIGIN, origin);
        headers.insert(VARY, HeaderValue::from_static("origin"));
        if asks_first {
            headers.insert(
                ACCESS_CONTROL_ALLOW_METHODS,
                HeaderValue::from_static("GET"),
            );
            headers.insert(
                ACCESS_CONTROL_ALLOW_HEADERS,
                HeaderValue::from_static("authorization"),
            );
            headers.insert(ACCESS_CONTROL_MAX_AGE, HeaderValue::from_static("600"));
            // The page is no public site: Chrome asks before it lets one reach this computer.
            headers.insert(
                "access-control-allow-private-network",
                HeaderValue::from_static("true"),
            );
        }
    }
    headers
        .entry(CACHE_CONTROL)
        .or_insert(HeaderValue::from_static("no-store"));
    headers.insert(X_CONTENT_TYPE_OPTIONS, HeaderValue::from_static("nosniff"));
    response
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_page_of_the_window_may_look() {
        let folder = tempfile::tempdir().unwrap();
        let owner = Owner::read_or_make(folder.path()).unwrap();
        let store = Arc::new(Store::open(folder.path()).unwrap());
        let guard = Guard::new(owner, store, None);
        assert!(guard.is_window("http://tauri.localhost") && guard.is_window("tauri://localhost"));
        for other in [
            "https://tauri.localhost",
            "http://tauri.localhost:4330",
            "http://localhost",
            "null",
            "",
        ] {
            assert!(!guard.is_window(other), "{other}");
        }
    }
}
