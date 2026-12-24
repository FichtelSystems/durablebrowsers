//! The requests of one page that are answered here: those a light page does without, and those of files that
//! are shown without a server. On the page's own sessions, and only the requests it is about; the rules
//! about addresses are the whole browser's and lie on its session.

use std::collections::HashSet;
use std::sync::Arc;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use cdp::Session;
use serde::Deserialize;
use serde_json::{Value, json};

use crate::light::{Host, Light};
use crate::render::Site;
use crate::{Page, Result};

#[derive(Default)]
pub(crate) struct State {
    pub(crate) light: Light,
    pub(crate) hosts: Vec<Host>,
    /// Files the page shows, and the origin they have.
    pub(crate) site: Option<Arc<Site>>,
    /// Requests are stopped at all.
    on: bool,
    /// The sessions whose stopped requests are answered: each once.
    answered: HashSet<String>,
}

impl State {
    fn patterns(&self) -> Vec<Value> {
        let mut patterns = Vec::new();
        for (held, kind) in [
            (self.light.images, "Image"),
            (self.light.media, "Media"),
            (self.light.fonts, "Font"),
        ] {
            if held {
                patterns.push(json!({"urlPattern": "*", "resourceType": kind}));
            }
        }
        let hosts = self.hosts.iter().flat_map(Host::urls);
        patterns.extend(hosts.map(|url| json!({"urlPattern": url})));
        if let Some(site) = &self.site {
            patterns.push(json!({"urlPattern": format!("*{}*", site.host())}));
        }
        patterns
    }
}

pub(crate) fn listen(page: &Page) {
    answer(page, page.session());
}

/// A frame of another process can be reached.
pub(crate) async fn frame_attached(page: &Page, session: &Session) -> Result<()> {
    let patterns = page.parts().intercept.lock().patterns();
    answer(page, session);
    if patterns.is_empty() {
        return Ok(());
    }
    ask(session, &patterns).await
}

/// Has the browser stop what is to be answered now, in every frame.
pub(crate) async fn apply(page: &Page) -> Result<()> {
    let (patterns, was_on) = {
        let mut state = page.parts().intercept.lock();
        let patterns = state.patterns();
        let was_on = std::mem::replace(&mut state.on, !patterns.is_empty());
        (patterns, was_on)
    };
    if patterns.is_empty() && !was_on {
        return Ok(());
    }
    ask(page.session(), &patterns).await?;
    for session in page.sessions().iter().skip(1) {
        answer(page, session);
        let _ = ask(session, &patterns).await;
    }
    Ok(())
}

async fn ask(session: &Session, patterns: &[Value]) -> Result<()> {
    if patterns.is_empty() {
        session.tell("Fetch.disable", ()).await?;
    } else {
        session
            .tell("Fetch.enable", json!({"patterns": patterns}))
            .await?;
    }
    Ok(())
}

fn answer(page: &Page, session: &Session) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Paused {
        request_id: String,
        request: Request,
        #[serde(default)]
        resource_type: String,
    }
    #[derive(Deserialize)]
    struct Request {
        url: String,
        #[serde(default)]
        method: String,
    }
    let mut state = page.parts().intercept.lock();
    if !state.answered.insert(session.id().to_string()) {
        return;
    }
    drop(state);
    let weak = page.weak();
    let to = session.clone();
    session
        .on("Fetch.requestPaused", move |e| {
            let (Some(page), Some(paused)) = (weak.get(), e.read::<Paused>()) else {
                return;
            };
            let (held, site) = {
                let state = page.parts().intercept.lock();
                let url = &paused.request.url;
                let held = state.light.blocks(&state.hosts, url, &paused.resource_type);
                (held, state.site.clone())
            };
            let id = paused.request_id;
            let reply = site
                .as_ref()
                .and_then(|s| s.reply(&paused.request.method, &paused.request.url));
            let (method, params) = match reply {
                Some(reply) => (
                    "Fetch.fulfillRequest",
                    json!({
                        "requestId": id,
                        "responseCode": reply.status,
                        "responseHeaders": [
                            {"name": "Content-Type", "value": reply.kind},
                            {"name": "Cache-Control", "value": "no-store"},
                        ],
                        "body": BASE64_STANDARD.encode(reply.body),
                    }),
                ),
                None if held => (
                    "Fetch.failRequest",
                    json!({"requestId": id, "errorReason": "BlockedByClient"}),
                ),
                None => ("Fetch.continueRequest", json!({"requestId": id})),
            };
            // Beside the session's events: a page waits for every answer.
            let to = to.clone();
            tokio::spawn(async move {
                let _ = to.tell(method, params).await;
            });
        })
        .keep();
}
