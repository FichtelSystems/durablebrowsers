//! One request in full: its headers, what was sent and what came back.

use std::time::Duration;

use base64::Engine;
use serde::Deserialize;
use serde_json::json;
use serde_json::value::RawValue;

use super::{Request, size};
use crate::error::fail;
use crate::eval::part;
use crate::secret::MASK;
use crate::{Page, Result, clean};

/// How long the browser may take for a body.
const WAIT: Duration = Duration::from_secs(10);
const SO_FAR: Duration = Duration::from_secs(2);
/// What of a body is looked at.
const KEEP: usize = 1 << 20;

/// A part of a request in full.
#[derive(Clone, Debug, PartialEq)]
pub struct Body {
    pub text: String,
    /// Where the rest begins.
    pub next: Option<usize>,
}

impl Page {
    /// A request in full, by its number in [`Page::requests`]: headers and body, sent and received, from a
    /// character on, at most `max` of them (0 for the usual 4000). What signs a request in is never in it.
    pub async fn body(&self, number: usize, from: usize, max: usize) -> Result<Body> {
        let known = self.parts().network.lock().feed.get(number).cloned();
        let Some(request) = known else {
            fail!(
                NotFound,
                "request #{number} is not known: browser_network lists the last 300"
            );
        };
        let session = self
            .sessions()
            .into_iter()
            .find(|s| s.id() == request.session);
        let mut text = format!("{} {}\n", request.method, request.address);
        headers(&mut text, '>', request.sent.as_deref());
        if let Some(session) = &session
            && request.posts
        {
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Sent {
                post_data: String,
            }
            let sent = session.call_within::<Sent>(
                WAIT,
                "Network.getRequestPostData",
                json!({"requestId": request.id}),
            );
            match self.unless_dialog(sent).await? {
                Ok(sent) => text.push_str(&format!("\n{}\n", kept(sent.post_data))),
                Err(_) => text.push_str("\n(what was sent is not kept any more)\n"),
            }
        }
        text.push_str(&format!("\n{}\n", request.outcome()));
        headers(&mut text, '<', request.received.as_deref());
        if request.status != 0 {
            text.push('\n');
            let body = match &session {
                Some(session) => self.received(&request, session).await?,
                None => "(the frame it was made in is gone, and its body with it)".into(),
            };
            text.push_str(&body);
        }
        // Whole, before the cut.
        let text = self.book().scrub_cut(&text);
        let (text, next) = part(&text, from, max)?;
        Ok(Body { text, next })
    }

    fn is_under_way(&self, request: &str) -> bool {
        self.parts().network.lock().flying.contains_key(request)
    }

    async fn received(&self, request: &Request, session: &cdp::Session) -> Result<String> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Received {
            body: String,
            base64_encoded: bool,
        }
        if self.is_under_way(&request.id) {
            return self.so_far(request, session).await;
        }
        let call = session.call_within::<Received>(
            WAIT,
            "Network.getResponseBody",
            json!({"requestId": request.id}),
        );
        let Ok(received) = self.unless_dialog(call).await? else {
            return Ok(
                "(the browser has no body for it any more: load the page again and ask at once)"
                    .into(),
            );
        };
        if !received.base64_encoded {
            return Ok(kept(received.body));
        }
        Ok(readable(request, decoded(&received.body)))
    }

    /// What came of a body that has no end yet. That of an answer the page threw away without reading it,
    /// as many do with an error, never has one.
    async fn so_far(&self, request: &Request, session: &cdp::Session) -> Result<String> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Came {
            buffered_data: String,
        }
        let call = session.call_within::<Came>(
            SO_FAR,
            "Network.streamResourceContent",
            json!({"requestId": request.id}),
        );
        let came = self.unless_dialog(call).await?;
        let came = came.map_or(Vec::new(), |came| decoded(&came.buffered_data));
        if came.is_empty() {
            return Ok("(the body is still on its way)".into());
        }
        let text = readable(request, came);
        Ok(format!(
            "{text}\n(so far: the page has not read it to its end)"
        ))
    }
}

fn decoded(base64: &str) -> Vec<u8> {
    let decoded = base64::engine::general_purpose::STANDARD.decode(base64);
    decoded.unwrap_or_default()
}

fn readable(request: &Request, bytes: Vec<u8>) -> String {
    match String::from_utf8(bytes) {
        Ok(text) if !text.contains('\0') => kept(text),
        Ok(text) => binary(request, text.len()),
        Err(e) => binary(request, e.as_bytes().len()),
    }
}

fn binary(request: &Request, bytes: usize) -> String {
    let kind = clean(&request.mime, 60);
    format!("({kind}, {}: no text)", size(bytes as u64))
}

fn kept(text: String) -> String {
    if text.len() <= KEEP {
        return text;
    }
    let end = (0..=KEEP).rev().find(|i| text.is_char_boundary(*i));
    format!(
        "{}… (cut here: {} in all)",
        &text[..end.unwrap_or(0)],
        size(text.len() as u64)
    )
}

/// The headers of one side, a line each, without the values that sign in.
fn headers(out: &mut String, side: char, headers: Option<&RawValue>) {
    let read = headers.and_then(|raw| {
        serde_json::from_str::<serde_json::Map<String, serde_json::Value>>(raw.get()).ok()
    });
    let Some(read) = read else { return };
    for (name, value) in read {
        // Several of one name come in one value, a line each.
        for value in value.as_str().unwrap_or_default().lines() {
            let value = if signs_in(&name) {
                MASK.to_string()
            } else {
                clean(value, 500)
            };
            out.push_str(&format!("{side} {}: {value}\n", clean(&name, 100)));
        }
    }
}

/// Whether a header is one that signs a request in, or hands out what does.
fn signs_in(name: &str) -> bool {
    let name = name.to_ascii_lowercase();
    [
        "authorization",
        "cookie",
        "token",
        "secret",
        "api-key",
        "apikey",
        "password",
    ]
    .iter()
    .any(|word| name.contains(word))
        && !name.starts_with("access-control-")
}
