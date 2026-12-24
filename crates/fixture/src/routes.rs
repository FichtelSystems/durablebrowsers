use std::collections::HashMap;
use std::fmt::Write;
use std::sync::Arc;
use std::time::Duration;

use axum::Router;
use axum::extract::{DefaultBodyLimit, Form, Multipart, Path, Query, State};
use axum::http::{HeaderMap, StatusCode, header};
use axum::response::{Html, IntoResponse, Response};
use axum::routing::{get, post};

use crate::{DEFAULT_DAEMON, Shared, Upload, lock, media, pages};

/// The links of `/list`.
pub const LIST_LENGTH: usize = 1500;

/// The rows of `/many`.
pub const MANY_LENGTH: usize = 3000;

/// What `/download/report.csv` holds.
pub const CSV: &str = "name,count\nalpha,1\nbeta,2\n";

pub(crate) type Params = Query<HashMap<String, String>>;

pub(crate) fn router() -> Router<Arc<Shared>> {
    let mut router = Router::new();
    for page in pages() {
        if let Some(html) = page.html {
            let path = page.path;
            router = router.route(
                path,
                get(
                    move |State(state): State<Arc<Shared>>| async move { file(&state, path, html) },
                ),
            );
        }
    }
    router
        .route("/login/submit", get(login_submit))
        .route(
            "/login/done",
            get(|Query(q): Params| async move {
                note(
                    "Signed in by GET",
                    &format!("Welcome, {}.", escape(of(&q, "user"))),
                )
            }),
        )
        .route("/account", get(account))
        .route(
            "/npm/session",
            post(|Form(form): Form<HashMap<String, String>>| async move {
                note(
                    "npm",
                    &format!("Signed in as {}.", escape(of(&form, "username"))),
                )
            }),
        )
        .route(
            "/devtools/missing",
            get(|| async { (StatusCode::NOT_FOUND, "no such thing\n") }),
        )
        .route("/devtools/data", get(|| async { "twelve bytes" }))
        .route(
            "/broken/data",
            get(|| async {
                (
                    StatusCode::INTERNAL_SERVER_ERROR,
                    "the order service is down\n",
                )
            }),
        )
        .route(
            "/wait/data",
            get(|| async {
                tokio::time::sleep(Duration::from_secs(1)).await;
                "late"
            }),
        )
        .route(
            "/spa/{route}",
            get(|| async { Html(include_str!("../pages/spa.html")) }),
        )
        .route(
            "/frame/sent",
            get(|Query(q): Params| async move {
                note("Sent", &format!("Message: {}", escape(of(&q, "message"))))
            }),
        )
        .route(
            "/upload/send",
            post(upload).layer(DefaultBodyLimit::disable()),
        )
        .route("/download/report.csv", get(download))
        .route("/list", get(list))
        .route(
            "/list/{n}",
            get(|Path(n): Path<String>| async move {
                let n = escape(&n);
                note(&format!("Item {n}"), &format!("This is item {n}."))
            }),
        )
        .route("/many", get(many))
        .route(
            "/menu/{item}",
            get(|Path(item): Path<String>| async move {
                let mut letters = item.chars();
                let first = letters.next().map(|c| c.to_ascii_uppercase());
                let title: String = first.into_iter().chain(letters).collect();
                note(&escape(&title), &format!("You chose {}.", escape(&item)))
            }),
        )
        .route(
            "/heavy/image.png",
            get(|| async { fresh("image/png", media::noise()) }),
        )
        .route(
            "/heavy/font.woff2",
            get(|| async { typed("font/woff2", vec![0u8; 64 << 10]) }),
        )
        .route(
            "/heavy/sound.wav",
            get(|headers: HeaderMap| async move {
                ranged(&headers, "audio/wav", media::wav(2, 0.0))
            }),
        )
        .route(
            "/captions/talk.wav",
            get(|headers: HeaderMap| async move {
                ranged(
                    &headers,
                    "audio/wav",
                    media::wav(media::TALK_SECONDS, 220.0),
                )
            }),
        )
        .route(
            "/captions/en.vtt",
            get(|| async { typed("text/vtt; charset=utf-8", media::CAPTIONS_EN) }),
        )
        .route(
            "/captions/de.vtt",
            get(|| async { typed("text/vtt; charset=utf-8", media::CAPTIONS_DE) }),
        )
        .route(
            "/pdf/report.pdf",
            get(|| async { typed("application/pdf", media::pdf()) }),
        )
}

pub(crate) fn typed(kind: &'static str, body: impl IntoResponse) -> Response {
    ([(header::CONTENT_TYPE, kind)], body).into_response()
}

/// [`typed`], asked for again each time.
pub(crate) fn fresh(kind: &'static str, body: impl IntoResponse) -> Response {
    ([(header::CACHE_CONTROL, "no-store")], typed(kind, body)).into_response()
}

pub(crate) fn of<'a>(values: &'a HashMap<String, String>, name: &str) -> &'a str {
    values.get(name).map_or("", String::as_str)
}

pub(crate) fn escape(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for c in text.chars() {
        match c {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&#34;"),
            '\'' => out.push_str("&#39;"),
            c => out.push(c),
        }
    }
    out
}

/// `title` and `text` are HTML.
fn note(title: &str, text: &str) -> Html<String> {
    Html(format!(
        "<!doctype html><title>{title}</title><main><h1>{title}</h1><p>{text}</p></main>"
    ))
}

fn file(state: &Shared, path: &str, html: &'static str) -> Html<String> {
    let html = if path == "/login" && *lock(&state.renamed) {
        include_str!("../pages/login-renamed.html")
    } else {
        html
    };
    let daemon = lock(&state.daemon);
    Html(html.replace("{{daemon}}", daemon.as_deref().unwrap_or(DEFAULT_DAEMON)))
}

async fn login_submit(Query(q): Params) -> Response {
    // Only what a cookie's value may hold.
    let user: String = of(&q, "user")
        .chars()
        .filter(|c| c.is_ascii_graphic() && !matches!(c, '"' | ',' | ';' | '\\'))
        .collect();
    // Without an expiry the browser forgets the cookie when it ends.
    let lasts = match of(&q, "passing") {
        "" => "; Max-Age=3600",
        _ => "",
    };
    let headers = [
        (header::SET_COOKIE, format!("user={user}; Path=/{lasts}")),
        (header::LOCATION, "/account".to_string()),
    ];
    (StatusCode::FOUND, headers).into_response()
}

async fn account(headers: HeaderMap) -> Html<String> {
    let user = headers
        .get_all(header::COOKIE)
        .iter()
        .filter_map(|value| value.to_str().ok())
        .flat_map(|value| value.split("; "))
        .find_map(|cookie| cookie.strip_prefix("user="))
        .unwrap_or("nobody");
    Html(format!(
        "<!doctype html><title>Account</title><main><h1>Signed in as {}</h1></main>",
        escape(user)
    ))
}

async fn upload(State(state): State<Arc<Shared>>, mut form: Multipart) -> Response {
    while let Ok(Some(field)) = form.next_field().await {
        if field.name() != Some("file") {
            continue;
        }
        let name = field.file_name().unwrap_or_default().to_string();
        let Ok(data) = field.bytes().await else { break };
        let text = format!("Received {}, {} bytes", escape(&name), data.len());
        lock(&state.uploads).push(Upload { name, data });
        return note("Uploaded", &text).into_response();
    }
    (StatusCode::BAD_REQUEST, "no file in the form\n").into_response()
}

async fn download() -> Response {
    let as_file = [(
        header::CONTENT_DISPOSITION,
        "attachment; filename=\"report.csv\"",
    )];
    (as_file, typed("text/csv", CSV)).into_response()
}

async fn list() -> Html<String> {
    let mut out = "<!doctype html><title>Long list</title><main><h1>Long list</h1><ul>".to_string();
    for i in 1..=LIST_LENGTH {
        let _ = write!(out, r#"<li><a href="/list/{i}">Item {i}</a></li>"#);
    }
    out.push_str("</ul></main>");
    Html(out)
}

async fn many() -> Html<String> {
    let mut out = format!(
        "<!doctype html><title>Many</title><main><h1>{MANY_LENGTH} rows</h1>\
         <p id=\"chosen\" role=\"status\">Nothing chosen.</p><ul id=\"rows\">"
    );
    for i in 1..=MANY_LENGTH {
        let _ = write!(out, "<li><button>Row {i}</button></li>");
    }
    out.push_str(
        r#"</ul></main><script>
document.getElementById("rows").addEventListener("click", (e) => {
  if (e.target.tagName === "BUTTON") document.getElementById("chosen").textContent = "Chosen: " + e.target.textContent + ".";
});
</script>"#,
    );
    Html(out)
}

/// A player seeks only in what is served in ranges.
fn ranged(headers: &HeaderMap, kind: &'static str, data: Vec<u8>) -> Response {
    let asked = headers
        .get(header::RANGE)
        .and_then(|value| value.to_str().ok())
        .and_then(|value| range(value, data.len()));
    let accept = [(header::ACCEPT_RANGES, "bytes")];
    let Some((from, to)) = asked else {
        return (accept, typed(kind, data)).into_response();
    };
    let part = [(
        header::CONTENT_RANGE,
        format!("bytes {from}-{to}/{}", data.len()),
    )];
    (
        StatusCode::PARTIAL_CONTENT,
        accept,
        part,
        typed(kind, data[from..=to].to_vec()),
    )
        .into_response()
}

/// `bytes=from-to` or `bytes=from-`, both ends included.
fn range(value: &str, length: usize) -> Option<(usize, usize)> {
    let (from, to) = value.strip_prefix("bytes=")?.split_once('-')?;
    let from: usize = from.parse().ok()?;
    let last = length.checked_sub(1)?;
    let to = if to.is_empty() {
        last
    } else {
        to.parse::<usize>().ok()?.min(last)
    };
    (from <= to).then_some((from, to))
}
