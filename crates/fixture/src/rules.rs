//! Pages that ask for the address in `?to=` in every way a page can: what a blocked host is proven on.

use std::fmt::Write;
use std::sync::Arc;

use axum::Router;
use axum::extract::Query;
use axum::http::{StatusCode, header};
use axum::response::{Html, IntoResponse, Response};
use axum::routing::{any, get};

use crate::routes::{Params, escape, fresh, of, typed};
use crate::{Shared, media};

/// The pictures of `/rules/images`.
pub const IMAGES: usize = 200;

pub(crate) fn router() -> Router<Arc<Shared>> {
    // What a page says of the address, put as HTML or as a script's string.
    let html = |title: &'static str, body: &'static str| {
        get(move |Query(q): Params| async move {
            page(title, &body.replace("{to}", &escape(of(&q, "to"))))
        })
    };
    let script = |title: &'static str, body: &'static str| {
        get(move |Query(q): Params| async move {
            page(title, &body.replace("{to}", &quoted(of(&q, "to"))))
        })
    };
    let worker = |title: &'static str, body: &'static str| {
        get(move |Query(q): Params| async move {
            let to = format!("/rules/worker.js?to={}", percent(of(&q, "to")));
            page(title, &body.replace("{to}", &quoted(&to)))
        })
    };
    Router::new()
        .route(
            "/rules/redirect",
            get(|Query(q): Params| async move {
                let to = [(header::LOCATION, of(&q, "to").to_string())];
                (StatusCode::FOUND, to).into_response()
            }),
        )
        .route("/rules/link", html("Link", r#"<a href="{to}">Go there</a>"#))
        .route(
            "/rules/form",
            html("Form", r#"<form method="post" action="{to}"><input name="q" value="x"><button type="submit">Send it</button></form>"#),
        )
        .route("/rules/fetch", script("Fetch", FETCH))
        .route(
            "/rules/frame",
            html("Frame to there", r#"<iframe title="There" src="{to}"></iframe>"#),
        )
        .route(
            "/rules/popup",
            script("Pop-up to there", "<script>window.open({to})</script>"),
        )
        .route("/rules/socket", script("Socket", SOCKET))
        .route("/rules/worker", worker("Worker", WORKER))
        .route("/rules/sw", worker("Service worker", SERVICE_WORKER))
        .route(
            "/rules/worker.js",
            get(|Query(q): Params| async move {
                typed("text/javascript", WORKER_JS.replace("{to}", &quoted(of(&q, "to"))))
            }),
        )
        .route(
            "/rules/beacon",
            script("Beacon", r#"<p id="out"></p><script>document.getElementById('out').textContent = 'Beacon queued ' + navigator.sendBeacon({to}, 'x')</script>"#),
        )
        .route(
            "/rules/script",
            html("Script from there", r#"<p id="out">Loading</p><script src="{to}" onload="document.getElementById('out').textContent = 'Script ran'" onerror="document.getElementById('out').textContent = 'Script failed'"></script>"#),
        )
        .route(
            "/rules/image",
            html("Picture from there", r#"<p id="out">Loading</p><img alt="There" src="{to}" onload="document.getElementById('out').textContent = 'Picture shown'" onerror="document.getElementById('out').textContent = 'Picture failed'">"#),
        )
        .route(
            "/rules/hello.js",
            get(|| async { typed("text/javascript", "window.hello = true\n") }),
        )
        .route("/rules/dot.png", get(|| async { typed("image/png", media::dot()) }))
        .route(
            "/rules/ping",
            html("Ping", r#"<a href="/rules/pinged" ping="{to}">Go and ping</a>"#),
        )
        .route("/rules/pinged", html("Pinged", "The link was followed."))
        .route("/rules/collect/{n}", any(collect))
        .route(
            "/rules/prefetch",
            html("Prefetch", r#"<link rel="prefetch" href="{to}"><link rel="preload" as="fetch" crossorigin href="{to}"><link rel="dns-prefetch" href="{to}"><link rel="preconnect" href="{to}">"#),
        )
        .route(
            "/rules/report",
            get(|Query(q): Params| async move {
                let policy = format!("img-src 'none'; report-uri {}", of(&q, "to"));
                let body = r#"<img alt="blocked" src="/rules/pixel"><p>A violation was made.</p>"#;
                ([(header::CONTENT_SECURITY_POLICY, policy)], page("Report", body)).into_response()
            }),
        )
        .route("/rules/images", get(images))
        .route("/rules/pixel", get(|| async { fresh("image/gif", media::PIXEL) }))
}

const FETCH: &str = "<p id=\"out\">Asking</p><script>
fetch({to}).then(r => r.text()).then(t => 'Answered: ' + t.slice(0, 40), e => 'Failed: ' + e.name)
  .then(s => document.getElementById('out').textContent = s)
</script>";

const SOCKET: &str = "<p id=\"out\">Connecting</p><script>
const out = document.getElementById('out')
try {
  const ws = new WebSocket({to})
  ws.onopen = () => out.textContent = 'Socket opened'
  ws.onclose = e => { if (out.textContent === 'Connecting') out.textContent = 'Socket closed ' + e.code }
} catch (e) { out.textContent = 'Socket closed ' + e.name }
</script>";

const WORKER: &str = "<p id=\"out\">Working</p><script>
const wk = new Worker({to})
wk.onmessage = e => document.getElementById('out').textContent = 'Worker ' + e.data
</script>";

const SERVICE_WORKER: &str = "<p id=\"out\">Registering</p><script>
const out = document.getElementById('out')
navigator.serviceWorker.onmessage = e => out.textContent = 'Worker ' + e.data
navigator.serviceWorker.register({to}, {scope: '/rules/'}).then(
  r => { out.textContent = 'Registered' },
  e => { out.textContent = 'Not registered: ' + e.name })
</script>";

const WORKER_JS: &str = "const tell = async m => {
  if (self.clients) { for (const c of await self.clients.matchAll({includeUncontrolled: true})) c.postMessage(m) }
  else self.postMessage(m)
}
const ask = () => fetch({to}).then(r => tell('answered ' + r.status), e => tell('failed: ' + e.name))
if (self.registration) {
  self.addEventListener('install', e => { self.skipWaiting(); e.waitUntil(ask()) })
  self.addEventListener('activate', e => e.waitUntil(self.clients.claim().then(ask)))
} else ask()
";

fn page(title: &str, body: &str) -> Html<String> {
    Html(format!(
        "<!doctype html><title>{title}</title><main><h1>{title}</h1>{body}</main>"
    ))
}

/// A script's string that cannot end the script it stands in.
fn quoted(text: &str) -> String {
    serde_json::Value::from(text)
        .to_string()
        .replace('<', "\\u003c")
}

fn percent(text: &str) -> String {
    let mut out = String::new();
    for byte in text.bytes() {
        if byte.is_ascii_alphanumeric() || b"-_.~".contains(&byte) {
            out.push(byte as char);
        } else {
            let _ = write!(out, "%{byte:02X}");
        }
    }
    out
}

/// Answers every method and every origin.
async fn collect() -> Response {
    let open = [
        (header::ACCESS_CONTROL_ALLOW_ORIGIN, "*"),
        (header::ACCESS_CONTROL_ALLOW_HEADERS, "*"),
        (header::ACCESS_CONTROL_ALLOW_METHODS, "*"),
    ];
    (open, "collected").into_response()
}

async fn images() -> Html<String> {
    let mut body = String::new();
    for i in 0..IMAGES {
        let _ = write!(body, r#"<img alt="" src="/rules/pixel?i={i}">"#);
    }
    page("Images", &body)
}
