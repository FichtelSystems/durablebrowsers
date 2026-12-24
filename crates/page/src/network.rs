//! The requests of a page and of its frames, from its first moment on.

mod body;
mod words;

use std::collections::HashMap;
use std::str::FromStr;
use std::sync::Arc;
use std::time::{Duration, Instant};

use cdp::{Event, Session};
use serde::Deserialize;
use serde_json::json;
use serde_json::value::RawValue;

use crate::console::feed::{Feed, Logged};
use crate::eval::remote::{ADDRESS, line};
use crate::{Error, Kind, Page, Result, bare};
pub use body::Body;
use words::Failure;

const REQUESTS: usize = 300;
const BYTES: usize = 96 << 10;
/// Headers are kept of the newest only, and none that are longer.
const WITH_HEADERS: usize = 100;
const HEADERS: usize = 16 << 10;

pub(crate) struct State {
    feed: Feed<Request>,
    /// The number of the newest request of each id: a redirect goes on under the same.
    numbers: HashMap<String, usize>,
    /// Under way, with the session each began on: a frame that goes takes its requests along untold.
    flying: HashMap<String, String>,
    changed: Option<Instant>,
}

impl Default for State {
    fn default() -> State {
        State {
            feed: Feed::new(REQUESTS, BYTES),
            numbers: HashMap::new(),
            flying: HashMap::new(),
            changed: None,
        }
    }
}

#[derive(Clone, Default)]
struct Request {
    id: String,
    /// The session that has its body.
    session: String,
    method: String,
    address: String,
    /// `document`, `script`, `fetch`, `image`, `websocket` …
    kind: String,
    /// 0 until an answer came.
    status: u16,
    mime: String,
    /// Bytes on the wire.
    bytes: u64,
    /// When it began, in seconds of the browser's clock.
    began: f64,
    millis: u64,
    done: bool,
    failed: Option<String>,
    /// A rule stopped it, ours or the page's own.
    blocked: bool,
    /// It sends a body.
    posts: bool,
    sent: Option<Arc<RawValue>>,
    received: Option<Arc<RawValue>>,
}

/// Which status to look for.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum StatusLook {
    Code(u16),
    /// `4` for every 4xx.
    Class(u16),
    Failed,
    Blocked,
    Pending,
}

impl FromStr for StatusLook {
    type Err = Error;

    fn from_str(text: &str) -> Result<StatusLook> {
        let text = text.trim().to_lowercase();
        let class = text.strip_suffix("xx").and_then(|c| c.parse().ok());
        Ok(match (text.as_str(), class, text.parse()) {
            ("failed", ..) => StatusLook::Failed,
            ("blocked", ..) => StatusLook::Blocked,
            ("pending", ..) => StatusLook::Pending,
            (_, Some(class @ 1..=5), _) => StatusLook::Class(class),
            (_, _, Ok(code @ 100..=599)) => StatusLook::Code(code),
            _ => {
                return Err(Error::new(
                    Kind::Argument,
                    "status is a code (404), a class (4xx), failed, blocked or pending",
                ));
            }
        })
    }
}

/// Which requests to read.
#[derive(Clone, Debug, Default)]
pub struct NetworkLook {
    /// Only requests whose address has this text, in any case.
    pub address: Option<String>,
    pub status: Option<StatusLook>,
    /// `document`, `script`, `xhr`, `fetch`, `image`, `websocket` …
    pub kind: Option<String>,
    pub method: Option<String>,
    /// Entries after this number; without it, after the last read.
    pub since: Option<usize>,
    /// 0 for the usual 50, at most 200.
    pub limit: usize,
}

/// How quiet the page's network is.
pub(crate) struct Quiet {
    /// Requests under way; a socket or an event stream is none.
    pub(crate) pending: usize,
    /// Since the last one began or ended.
    pub(crate) for_: Duration,
}

impl Page {
    pub(crate) fn quiet(&self) -> Quiet {
        let sessions = self.sessions();
        let state = self.parts().network.lock();
        let here = |of: &&String| sessions.iter().any(|s| s.id() == of.as_str());
        Quiet {
            pending: state.flying.values().filter(here).count(),
            for_: state.changed.map_or(Duration::MAX, |at| at.elapsed()),
        }
    }

    /// The page's requests since the last read, or since a number.
    pub fn requests(&self, look: &NetworkLook) -> Logged {
        let lower = |text: &Option<String>| text.as_deref().unwrap_or_default().to_lowercase();
        let (address, kind, method) =
            (lower(&look.address), lower(&look.kind), lower(&look.method));
        let book = self.book();
        let has = |of: &str| book.scrub_stored(of).to_lowercase().contains(&address);
        self.parts().network.lock().feed.read(
            look.since,
            look.limit,
            |r| {
                look.status.is_none_or(|status| r.is(status))
                    && (kind.is_empty() || r.kind == kind)
                    && (method.is_empty() || r.method.to_lowercase() == method)
                    && (address.is_empty() || has(&r.address))
            },
            // A password may have been typed since.
            |r| self.scrub(&r.line()),
        )
    }
}

impl Request {
    fn is(&self, status: StatusLook) -> bool {
        match status {
            StatusLook::Code(code) => self.status == code,
            StatusLook::Class(class) => self.status / 100 == class,
            StatusLook::Failed => self.failed.is_some(),
            StatusLook::Blocked => self.blocked,
            StatusLook::Pending => !self.done,
        }
    }

    fn outcome(&self) -> String {
        match &self.failed {
            Some(why) => format!("failed ({why})"),
            None if self.status != 0 => self.status.to_string(),
            None if !self.done => "pending".into(),
            None => "no status".into(),
        }
    }

    /// `POST 404 fetch 1.2 KB 34 ms https://…`
    fn line(&self) -> String {
        let mut out = format!("{} {}", self.method, self.outcome());
        if !self.kind.is_empty() {
            out.push_str(&format!(" {}", self.kind));
        }
        if self.done && self.failed.is_none() {
            out.push_str(&format!(" {}", size(self.bytes)));
        }
        if self.done {
            out.push_str(&format!(" {} ms", self.millis));
        }
        format!("{out} {}", self.address)
    }

    fn end(&mut self, at: f64) {
        self.done = true;
        self.millis = ((at - self.began).max(0.0) * 1000.0).round() as u64;
    }
}

fn size(bytes: u64) -> String {
    let kb = bytes as f64 / 1024.0;
    match bytes {
        0..1024 => format!("{bytes} B"),
        1024..10_240 => format!("{kb:.1} KB"),
        10_240..1_048_576 => format!("{} KB", bytes >> 10),
        _ => format!("{:.1} MB", kb / 1024.0),
    }
}

/// Registers handlers, before anything is enabled.
pub(crate) fn listen(page: &Page) {
    hear(page, page.session());
}

/// Asks the browser for what the handlers need.
pub(crate) async fn enable(page: &Page) -> Result<()> {
    tell(page.session()).await
}

/// A frame of another process can be reached. Its document's request began on the session around it, and
/// ends on this one.
pub(crate) async fn frame_attached(page: &Page, session: &Session) -> Result<()> {
    hear(page, session);
    tell(session).await
}

async fn tell(session: &Session) -> Result<()> {
    // Bodies are kept by the page's process, for `Page::body`: a few, not Chrome's 100 MB.
    let room = json!({"maxTotalBufferSize": 8 << 20, "maxResourceBufferSize": 2 << 20});
    Ok(session.tell("Network.enable", room).await?)
}

fn hear(page: &Page, session: &Session) {
    type Handle = fn(&Page, &str, &Event);
    let handlers: [(&str, Handle); 8] = [
        ("Network.requestWillBeSent", began),
        ("Network.responseReceived", answered),
        ("Network.loadingFinished", finished),
        ("Network.loadingFailed", failed),
        ("Network.webSocketCreated", socket_began),
        ("Network.webSocketHandshakeResponseReceived", answered),
        ("Network.webSocketFrameError", socket_failed),
        ("Network.webSocketClosed", socket_closed),
    ];
    for (event, handle) in handlers {
        let (weak, of) = (page.weak(), session.id().to_string());
        session
            .on(event, move |e| {
                if let Some(page) = weak.get() {
                    handle(&page, &of, &e);
                }
            })
            .keep();
    }
}

fn began(page: &Page, session: &str, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Began {
        request_id: String,
        #[serde(default)]
        r#type: String,
        #[serde(default)]
        timestamp: f64,
        request: Asked,
        redirect_response: Option<Response>,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Asked {
        url: String,
        method: String,
        #[serde(default)]
        headers: Option<Box<RawValue>>,
        #[serde(default)]
        has_post_data: bool,
    }
    let Some(began) = e.read::<Began>() else {
        return;
    };
    // What is in the page already, and the parts of Chrome's own PDF viewer, are no traffic.
    if ["data:", "chrome:", "chrome-extension:"]
        .iter()
        .any(|scheme| began.request.url.starts_with(scheme))
    {
        return;
    }
    let mut state = page.parts().network.lock();
    if let Some(answer) = began.redirect_response
        && let Some(old) = state.request(&began.request_id)
    {
        old.answer(answer);
        old.end(began.timestamp);
    }
    let kind = began.r#type.to_lowercase();
    if kind != "eventsource" {
        state
            .flying
            .insert(began.request_id.clone(), session.to_string());
    }
    state.add(Request {
        id: began.request_id,
        session: session.to_string(),
        method: began.request.method,
        address: line(&page.book(), &bare(&began.request.url), ADDRESS),
        kind,
        began: began.timestamp,
        posts: began.request.has_post_data,
        sent: short(began.request.headers),
        ..Request::default()
    });
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Response {
    status: u16,
    #[serde(default)]
    mime_type: String,
    #[serde(default)]
    headers: Option<Box<RawValue>>,
}

fn short(headers: Option<Box<RawValue>>) -> Option<Arc<RawValue>> {
    headers.filter(|h| h.get().len() <= HEADERS).map(Arc::from)
}

fn answered(page: &Page, session: &str, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Answered {
        request_id: String,
        #[serde(default)]
        frame_id: String,
        response: Response,
    }
    let Some(answered) = e.read::<Answered>() else {
        return;
    };
    let main = page.main_frame();
    let mut state = page.parts().network.lock();
    let Some(request) = state.request(&answered.request_id) else {
        return;
    };
    request.answer(answered.response);
    request.session = session.to_string();
    // A frame of another process tells the end of its document itself, maybe before anybody listens to it.
    if request.kind == "document" && answered.frame_id != main {
        state.end(&answered.request_id);
    }
}

fn finished(page: &Page, session: &str, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Finished {
        request_id: String,
        timestamp: f64,
        #[serde(default)]
        encoded_data_length: f64,
    }
    let Some(finished) = e.read::<Finished>() else {
        return;
    };
    let mut state = page.parts().network.lock();
    state.end(&finished.request_id);
    if let Some(request) = state.request(&finished.request_id) {
        request.end(finished.timestamp);
        request.bytes = finished.encoded_data_length.max(0.0) as u64;
        request.session = session.to_string();
    }
}

fn failed(page: &Page, _session: &str, e: &Event) {
    let Some(failure) = e.read::<Failure>() else {
        return;
    };
    let mut state = page.parts().network.lock();
    state.end(&failure.request_id);
    if let Some(request) = state.request(&failure.request_id) {
        request.end(failure.timestamp);
        request.blocked = failure.is_blocked();
        request.failed = Some(failure.words());
    }
}

/// A socket is listed and never waited for.
fn socket_began(page: &Page, session: &str, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Created {
        request_id: String,
        url: String,
    }
    let Some(created) = e.read::<Created>() else {
        return;
    };
    page.parts().network.lock().add(Request {
        id: created.request_id,
        session: session.to_string(),
        method: "GET".into(),
        address: line(&page.book(), &bare(&created.url), ADDRESS),
        kind: "websocket".into(),
        ..Request::default()
    });
}

fn socket_failed(page: &Page, _session: &str, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Wrong {
        request_id: String,
        error_message: String,
    }
    let Some(wrong) = e.read::<Wrong>() else {
        return;
    };
    let why = line(&page.book(), &wrong.error_message, 120);
    if let Some(request) = page.parts().network.lock().request(&wrong.request_id) {
        request.done = true;
        request.failed = Some(why);
    }
}

fn socket_closed(page: &Page, _session: &str, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Closed {
        request_id: String,
    }
    if let Some(closed) = e.read::<Closed>()
        && let Some(request) = page.parts().network.lock().request(&closed.request_id)
    {
        request.done = true;
    }
}

impl Request {
    fn answer(&mut self, response: Response) {
        self.status = response.status;
        self.mime = response.mime_type;
        self.received = short(response.headers);
    }
}

impl State {
    fn request(&mut self, id: &str) -> Option<&mut Request> {
        self.feed.get(*self.numbers.get(id)?)
    }

    fn end(&mut self, id: &str) {
        self.flying.remove(id);
        self.changed = Some(Instant::now());
    }

    fn add(&mut self, request: Request) {
        if request.kind != "websocket" {
            self.changed = Some(Instant::now());
        }
        let id = request.id.clone();
        let size = request.address.len() + 96;
        let (number, gone) = self.feed.add(request, size);
        self.numbers.insert(id, number);
        for old in gone {
            // Not one that a redirect goes on with.
            if self
                .numbers
                .get(&old.id)
                .is_some_and(|n| self.feed.get(*n).is_none())
            {
                self.numbers.remove(&old.id);
            }
        }
        if let Some(old) = number.checked_sub(WITH_HEADERS)
            && let Some(old) = self.feed.get(old)
        {
            old.sent = None;
            old.received = None;
        }
    }
}

#[cfg(test)]
mod tests;
