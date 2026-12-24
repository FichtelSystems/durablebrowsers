//! What the owner's own programs ask, with the token of the data folder: the command line, the window's
//! updater. No page reaches these routes, and no agent's key opens them.

use ::secrets::{Change, ValueKind};
use axum::Router;
use axum::body::Bytes;
use axum::extract::{DefaultBodyLimit, Path, Query, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::routing::{delete, get, post};
use serde::Deserialize;
use serde_json::json;
use store::Key;

use crate::guard::Refused;
use crate::routes::{Daemon, told};

const NAME: usize = 80;
/// A secret's value has at most 4096 bytes, each of which may be escaped.
const SECRET: usize = 32 << 10;

pub(crate) fn router() -> Router<Daemon> {
    Router::new()
        .route("/owner/status", get(status))
        .route("/owner/stop", post(stop))
        .route("/owner/keys", get(keys).post(make_key))
        .route("/owner/keys/{id}", delete(revoke_key))
        .route(
            "/owner/secrets",
            get(secrets)
                .post(set_secret)
                .layer(DefaultBodyLimit::max(SECRET)),
        )
        .route("/owner/secrets/{name}", delete(remove_secret))
        .route("/owner/stats", get(stats))
        .route("/owner/log", get(log))
}

async fn status(State(d): State<Daemon>, headers: HeaderMap) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    let running = d.tools.host().running();
    Ok(axum::Json(json!({
        "version": env!("CARGO_PKG_VERSION"),
        "pid": std::process::id(),
        "started": d.started,
        "sessions": running.sessions,
        "asleep": running.asleep,
        "used": running.used,
        "busy": running.busy,
    }))
    .into_response())
}

/// Ends the daemon. Its sessions sleep, their logins written; the lock of the data folder says when it is over.
async fn stop(State(d): State<Daemon>, headers: HeaderMap) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    d.stop.notify_one();
    Ok(axum::Json(json!({"ok": true})).into_response())
}

fn key(key: &Key) -> serde_json::Value {
    json!({
        "id": key.id,
        "name": key.name,
        "created": key.created,
        "used": key.used,
        "ends": key.ends,
        "revoked": key.revoked,
    })
}

async fn keys(State(d): State<Daemon>, headers: HeaderMap) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    let keys = d.tools.host().store().keys();
    Ok(told(keys.map(
        |all| json!({"keys": all.iter().map(key).collect::<Vec<_>>()}),
    )))
}

#[derive(Deserialize)]
struct NewKey {
    name: String,
}

async fn make_key(
    State(d): State<Daemon>,
    headers: HeaderMap,
    axum::Json(new): axum::Json<NewKey>,
) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    let name = page::clean(&new.name, NAME);
    if name.is_empty() {
        return Err(Refused(
            StatusCode::BAD_REQUEST,
            "A key needs a name.".into(),
        ));
    }
    let made = d.tools.host().store().make_key(&name);
    // The only time that anybody sees it.
    Ok(told(made.map(
        |(made, text)| json!({"key": key(&made), "secret": text}),
    )))
}

async fn revoke_key(
    State(d): State<Daemon>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    let revoked = d.tools.host().store().revoke_key(&id);
    Ok(told(revoked.map(|()| json!({"ok": true}))))
}

/// The secrets, without their values.
async fn secrets(State(d): State<Daemon>, headers: HeaderMap) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    let all = d.tools.host().secrets().list().map_err(unkept)?;
    Ok(axum::Json(json!({"secrets": all})).into_response())
}

/// No `Debug`: it holds what nobody may see.
#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct NewSecret {
    name: String,
    sites: Option<Vec<String>>,
    value: Option<String>,
    code: Option<String>,
    kind: Option<ValueKind>,
}

async fn set_secret(
    State(d): State<Daemon>,
    headers: HeaderMap,
    body: Bytes,
) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    // Not the parser's words: they quote what they do not understand.
    let new: NewSecret = serde_json::from_slice(&body).map_err(|_| {
        Refused(
            StatusCode::BAD_REQUEST,
            "A secret is JSON: name, and of sites, value, code and kind what changes.".into(),
        )
    })?;
    let change = Change {
        sites: new.sites,
        value: new.value.map(Into::into),
        code: new.code.map(Into::into),
        kind: new.kind,
    };
    let set = d.tools.host().secrets().set(&new.name, change);
    let (secret, is_new) = set.map_err(unkept)?;
    Ok(axum::Json(json!({"secret": secret, "new": is_new})).into_response())
}

async fn remove_secret(
    State(d): State<Daemon>,
    headers: HeaderMap,
    Path(name): Path<String>,
) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    (d.tools.host().secrets().remove(&name)).map_err(unkept)?;
    Ok(axum::Json(json!({"ok": true})).into_response())
}

fn unkept(e: ::secrets::Error) -> Refused {
    let status = match e {
        ::secrets::Error::NoSuch(_) => StatusCode::NOT_FOUND,
        ::secrets::Error::Key(_) | ::secrets::Error::Store(_) => StatusCode::INTERNAL_SERVER_ERROR,
        _ => StatusCode::BAD_REQUEST,
    };
    Refused(status, e.to_string())
}

#[derive(Deserialize)]
struct Since {
    #[serde(default)]
    since: i64,
}

/// How often each tool failed, and in which way.
async fn stats(
    State(d): State<Daemon>,
    headers: HeaderMap,
    Query(asked): Query<Since>,
) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    let store = d.tools.host().store().clone();
    let counted = tokio::task::spawn_blocking(move || store.failures(asked.since)).await;
    let counted = counted.map_err(|e| Refused(StatusCode::INTERNAL_SERVER_ERROR, e.to_string()))?;
    Ok(told(counted.map(|all| {
        let one = |f: &store::Failures| json!({"tool": f.tool, "kind": f.kind, "count": f.count});
        json!({"failures": all.iter().map(one).collect::<Vec<_>>()})
    })))
}

#[derive(Deserialize)]
struct Before {
    before: Option<i64>,
    #[serde(default)]
    limit: u32,
}

/// What became of browsers: opened, asleep, repaired.
async fn log(
    State(d): State<Daemon>,
    headers: HeaderMap,
    Query(asked): Query<Before>,
) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    let limit = if asked.limit == 0 {
        100
    } else {
        asked.limit.min(1000)
    };
    let lines = d.tools.host().store().log_lines(asked.before, limit);
    Ok(told(lines.map(|all| {
        let one = |l: &store::LogLine| {
            json!({"id": l.id, "at": l.at, "session": l.session, "kind": l.kind, "text": l.text})
        };
        json!({"lines": all.iter().map(one).collect::<Vec<_>>()})
    })))
}

#[cfg(test)]
pub(crate) mod tests;
