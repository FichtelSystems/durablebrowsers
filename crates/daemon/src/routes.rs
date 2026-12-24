//! What the daemon answers: agents over MCP, the window that looks, and the owner's own commands.

use std::sync::Arc;

use axum::Router;
use axum::body::Bytes;
use axum::extract::{DefaultBodyLimit, Path, Query, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use host::Caller;
use serde::Deserialize;
use serde_json::json;
use store::{Holder, Key};
use tokio::sync::Notify;
use tools::Tools;

use crate::bridge::HERE;
use crate::guard::{Guard, Refused, check};
use crate::link::{PROJECT, PROJECT_PROOF};
use crate::mcp::{Asked, Mcp};
use crate::{owner, proof, view};

/// Uploads and the files of a render come as base64.
const CALL: usize = 40 << 20;
const SMALL: usize = 64 << 10;

/// What every route needs. A clone is the same.
#[derive(Clone)]
pub(crate) struct Daemon {
    pub(crate) guard: Arc<Guard>,
    pub(crate) tools: Tools,
    pub(crate) mcp: Arc<Mcp>,
    /// Where it listens.
    pub(crate) address: Arc<str>,
    /// Told when the daemon is to end.
    pub(crate) stop: Arc<Notify>,
    pub(crate) started: i64,
}

pub(crate) fn router(daemon: Daemon) -> Router {
    Router::new()
        .route("/mcp", post(mcp).layer(DefaultBodyLimit::max(CALL)))
        .route(
            "/mcp/c/{label}",
            post(mcp_labelled).layer(DefaultBodyLimit::max(CALL)),
        )
        .route(HERE, get(here))
        .route("/api/v1/health", get(health))
        .merge(view::router())
        .merge(owner::router())
        .fallback(|| async {
            Refused(
                StatusCode::NOT_FOUND,
                "There is nothing here. MCP is at POST /mcp.".into(),
            )
        })
        .layer(DefaultBodyLimit::max(SMALL))
        .layer(axum::middleware::from_fn_with_state(
            daemon.guard.clone(),
            check,
        ))
        .with_state(daemon)
}

#[derive(Deserialize)]
struct Health {
    challenge: Option<String>,
    key: Option<String>,
}

/// That it is there, and proof that it is the daemon somebody looks for.
async fn health(State(d): State<Daemon>, Query(asked): Query<Health>) -> Response {
    let mut answer = json!({"ok": true, "version": env!("CARGO_PKG_VERSION")});
    if let Some(challenge) = asked.challenge {
        if !proof::valid_challenge(&challenge) {
            return Refused(
                StatusCode::BAD_REQUEST,
                "A challenge is 32 to 128 letters and digits.".into(),
            )
            .into_response();
        }
        let owner = d.guard.owner();
        // The first of each two is what bridges of 1.6 check.
        answer["proof"] = owner.prove(&challenge).into();
        answer["proofAt"] = owner.prove_at(&challenge, &d.address).into();
        if let Some(id) = asked.key.filter(|id| proof::valid_key_id(id)) {
            let hash = d.tools.host().store().key_hash(&id).ok().flatten();
            let prove = |at| owner.prove_key(hash.as_deref(), &id, &challenge, at);
            answer["keyProofs"] = json!(prove(None));
            answer["keyProofsAt"] = json!(prove(Some(&d.address)));
        }
    }
    axum::Json(answer).into_response()
}

async fn mcp(State(d): State<Daemon>, headers: HeaderMap, body: Bytes) -> Response {
    answer(&d, &headers, None, &body).await
}

async fn mcp_labelled(
    State(d): State<Daemon>,
    Path(label): Path<String>,
    headers: HeaderMap,
    body: Bytes,
) -> Response {
    answer(&d, &headers, Some(label), &body).await
}

async fn answer(d: &Daemon, headers: &HeaderMap, label: Option<String>, body: &[u8]) -> Response {
    let key = match d.guard.key(headers) {
        Ok(key) => key,
        Err(refused) => return refused.into_response(),
    };
    let call = match d.mcp.read(body) {
        Asked::Answered(answer) => return axum::Json(answer).into_response(),
        Asked::Nothing | Asked::Cancelled(_) => return StatusCode::ACCEPTED.into_response(),
        Asked::Call(call) => call,
    };
    if d.tools.host().is_ending() {
        // Nothing of it was done: the bridge sends it to the next daemon.
        return Refused(
            StatusCode::SERVICE_UNAVAILABLE,
            "The daemon is ending.".into(),
        )
        .into_response();
    }
    let caller = match caller(d, key, headers, label) {
        Ok(caller) => caller,
        Err(e) => {
            return axum::Json(call.say(&format!("The daemon's database failed: {e}."), true))
                .into_response();
        }
    };
    let said = d
        .tools
        .call(&caller, &call.name, call.arguments.clone())
        .await;
    let mut content = vec![json!({"type": "text", "text": said.text})];
    for jpeg in said.pictures {
        content.push(json!({
            "type": "image", "mimeType": "image/jpeg", "data": BASE64_STANDARD.encode(jpeg),
        }));
    }
    axum::Json(call.answer(content, said.failed)).into_response()
}

/// Who calls: the key says it, the headers of the bridge say the rest.
fn caller(
    d: &Daemon,
    key: Key,
    headers: &HeaderMap,
    label: Option<String>,
) -> store::Result<Caller> {
    let sent = |name: &str| {
        let value = headers.get(name).and_then(|v| v.to_str().ok());
        value.unwrap_or_default()
    };
    let header = |name: &str, most: usize| page::clean(&decode(sent(name)), most);
    let label = label.map_or_else(|| header("durable-client", 80), |l| page::clean(&l, 80));
    // A key alone names a project, for the window and the History, and opens none of its files.
    let files = (d.guard.owner()).is_project_proof(sent(PROJECT), sent(PROJECT_PROOF));
    let path = header(PROJECT, 400);
    let store = d.tools.host().store();
    let project = match path.as_str() {
        "" => None,
        path => Some(store.ensure_project(path, &header("durable-project-remote", 400))?),
    };
    Ok(Caller {
        holder: Holder {
            key: key.id,
            label,
            project: project.as_ref().map(|p| p.id.clone()),
            agent: header("durable-agent", 80),
            instance: header("durable-instance", 64),
        },
        project,
        files,
    })
}

/// What the bridge wrote with percent signs.
fn decode(text: &str) -> String {
    let bytes = text.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut at = 0;
    while at < bytes.len() {
        let hex = bytes.get(at + 1..at + 3).filter(|_| bytes[at] == b'%');
        let byte = hex
            .and_then(|h| std::str::from_utf8(h).ok())
            .and_then(|h| u8::from_str_radix(h, 16).ok());
        match byte {
            Some(byte) => {
                out.push(byte);
                at += 3;
            }
            None => {
                out.push(bytes[at]);
                at += 1;
            }
        }
    }
    String::from_utf8_lossy(&out).into_owned()
}

/// Held open by a bridge for as long as it runs. Dropped with its connection, the run counts as gone.
async fn here(State(d): State<Daemon>, headers: HeaderMap) -> Response {
    if let Err(refused) = d.guard.key(&headers) {
        return refused.into_response();
    }
    let run = headers
        .get("durable-instance")
        .and_then(|v| v.to_str().ok());
    let Some(run) = run.filter(|r| !r.is_empty() && r.len() <= 64) else {
        return Refused(
            StatusCode::BAD_REQUEST,
            "Durable-Instance is missing.".into(),
        )
        .into_response();
    };
    let _here = d.tools.host().present(run);
    d.tools.host().ending().await;
    StatusCode::NO_CONTENT.into_response()
}

/// An answer in JSON, or the store's failure as one.
pub(crate) fn told<T: serde::Serialize>(result: store::Result<T>) -> Response {
    match result {
        Ok(value) => axum::Json(value).into_response(),
        Err(e) => {
            let status = match e {
                store::Error::NotFound(_) => StatusCode::NOT_FOUND,
                store::Error::Invalid(_) => StatusCode::BAD_REQUEST,
                store::Error::ProfileInUse | store::Error::NameTaken => StatusCode::CONFLICT,
                _ => StatusCode::INTERNAL_SERVER_ERROR,
            };
            Refused(status, e.to_string()).into_response()
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_header_reads_back_as_the_bridge_wrote_it() {
        for (sent, read) in [
            ("C:/Gr%C3%B6%C3%9Fe/a b", "C:/Größe/a b"),
            ("100%25", "100%"),
            ("50%", "50%"),
            ("%zz", "%zz"),
            ("", ""),
        ] {
            assert_eq!(decode(sent), read);
        }
    }

    #[tokio::test]
    async fn a_key_alone_opens_no_files() {
        let running = crate::owner::tests::running().await;
        let owner = running.daemon.guard.owner();
        let stranger = crate::proof::Owner::read_or_make(tempfile::tempdir().unwrap().path());
        let (here, there) = ("C:/Gr%C3%B6%C3%9Fe/shop", "C:/Users/me");
        let right = owner.prove_project(here);
        for (project, proof, files) in [
            (here, Some(right.clone()), true),
            (here, None, false),
            (here, Some(String::new()), false),
            (here, Some(right[1..].to_string()), false),
            (here, Some(right.to_uppercase()), false),
            (here, Some(stranger.unwrap().prove_project(here)), false),
            (here, Some(owner.prove(here)), false),
            (there, Some(right.clone()), false),
            // The same folder, but not the text that was signed.
            ("C:/Gr%c3%b6%c3%9fe/shop", Some(right.clone()), false),
            ("", None, false),
        ] {
            let mut headers = HeaderMap::new();
            headers.insert(PROJECT, project.parse().unwrap());
            if let Some(proof) = &proof {
                headers.insert(PROJECT_PROOF, proof.parse().unwrap());
            }
            let (key, _) = running.store.make_key("agent").unwrap();
            let caller = caller(&running.daemon, key, &headers, None).unwrap();
            assert_eq!(caller.files, files, "{project} {proof:?}");
            // It is named all the same.
            assert_eq!(caller.project.is_some(), !project.is_empty());
            let folders = running.daemon.tools.host().folders(&caller);
            assert_eq!(folders.project.is_some(), files);
            assert_eq!(folders.others.is_empty(), !files);
        }
    }
}
