//! What the window sees (`docs/view.md`): the open browsers as they change, and the History. Nothing here
//! acts on a browser.

use std::collections::HashMap;
use std::sync::Arc;
use std::time::Duration;

use axum::Router;
use axum::extract::ws::{Message, WebSocket, WebSocketUpgrade};
use axum::extract::{Path, Query, State};
use axum::http::header::{CACHE_CONTROL, CONTENT_TYPE, SEC_WEBSOCKET_PROTOCOL};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::routing::{get, post};
use host::{Event, Host};
use page::Frame;
use serde::Deserialize;
use serde_json::{Value, json};
use store::Look;
use tokio::sync::broadcast::error::RecvError;
use tokio::sync::{Notify, broadcast, mpsc};
use tokio::task::AbortHandle;
use tokio::time::{MissedTickBehavior, interval, timeout};

use crate::guard::{Refused, bearer};
use crate::routes::{Daemon, told};

const PROTOCOL: &str = "durablebrowsers.view.1";

/// A window that takes nothing for this long has gone.
const SLOW: Duration = Duration::from_secs(10);
const PING: Duration = Duration::from_secs(20);

/// What one window may ask for.
const ASKED: usize = 64 << 10;
const WATCHED: usize = 200;

pub(crate) fn router() -> Router<Daemon> {
    Router::new()
        .route("/view/token", post(token))
        .route("/view/live", get(live))
        .route("/view/history", get(history))
        .route("/view/history/{id}", get(session))
        .route("/view/projects", get(projects))
        .route("/view/pictures/{id}", get(picture))
}

async fn token(State(d): State<Daemon>, headers: HeaderMap) -> Result<Response, Refused> {
    d.guard.is_owner(&headers)?;
    Ok(axum::Json(json!({"token": d.guard.new_view()})).into_response())
}

/// Reads on a thread that may wait for the disk.
async fn read<T: serde::Serialize + Send + 'static>(
    d: Daemon,
    headers: &HeaderMap,
    read: impl FnOnce(&store::Store) -> store::Result<T> + Send + 'static,
) -> Result<Response, Refused> {
    d.guard.is_view(bearer(headers))?;
    let done = tokio::task::spawn_blocking(move || read(d.tools.host().store())).await;
    done.map(told)
        .map_err(|e| Refused(StatusCode::INTERNAL_SERVER_ERROR, e.to_string()))
}

#[derive(Deserialize)]
struct Asked {
    #[serde(default)]
    project: String,
    #[serde(default)]
    find: String,
    #[serde(default)]
    before: String,
}

async fn history(
    State(d): State<Daemon>,
    headers: HeaderMap,
    Query(asked): Query<Asked>,
) -> Result<Response, Refused> {
    read(d, &headers, move |store| {
        let some = |text| Some(text).filter(|t: &&str| !t.is_empty());
        store.history(Look {
            project: some(&asked.project),
            find: &asked.find,
            before: some(&asked.before),
        })
    })
    .await
}

#[derive(Deserialize)]
struct From {
    #[serde(default)]
    from: u32,
}

async fn session(
    State(d): State<Daemon>,
    headers: HeaderMap,
    Path(id): Path<String>,
    Query(asked): Query<From>,
) -> Result<Response, Refused> {
    read(d, &headers, move |store| store.steps(&id, asked.from)).await
}

async fn projects(State(d): State<Daemon>, headers: HeaderMap) -> Result<Response, Refused> {
    read(d, &headers, |store| {
        store.projects().map(|all| json!({"projects": all}))
    })
    .await
}

async fn picture(
    State(d): State<Daemon>,
    headers: HeaderMap,
    Path(id): Path<String>,
) -> Result<Response, Refused> {
    d.guard.is_view(bearer(&headers))?;
    let host = d.tools.host().clone();
    let read = tokio::task::spawn_blocking(move || {
        let picture = host.store().picture(&id).ok().flatten()?;
        std::fs::read(host.data().join(picture.file)).ok()
    });
    match read.await.ok().flatten() {
        Some(jpeg) => Ok((
            [
                (CONTENT_TYPE, "image/jpeg"),
                (CACHE_CONTROL, "private, max-age=31536000, immutable"),
            ],
            jpeg,
        )
            .into_response()),
        None => Err(Refused(
            StatusCode::NOT_FOUND,
            "There is no such picture.".into(),
        )),
    }
}

async fn live(
    State(d): State<Daemon>,
    headers: HeaderMap,
    upgrade: WebSocketUpgrade,
) -> Result<Response, Refused> {
    let sent = headers
        .get(SEC_WEBSOCKET_PROTOCOL)
        .and_then(|v| v.to_str().ok());
    let token = sent.unwrap_or_default().split(',').map(str::trim);
    d.guard
        .is_view(token.clone().find(|t| t.starts_with("dbv_")))?;
    let host = d.tools.host().clone();
    Ok(upgrade
        .protocols([PROTOCOL])
        .max_message_size(ASKED)
        .on_upgrade(move |socket| async move {
            let window = Window {
                host,
                socket,
                wanted: HashMap::new(),
                watched: HashMap::new(),
                pictures: mpsc::channel(8).0,
            };
            window.show().await;
        }))
}

/// One window that looks.
struct Window {
    host: Host,
    socket: WebSocket,
    /// The browsers it wants pictures of.
    wanted: HashMap<String, Wish>,
    watched: HashMap<String, Watched>,
    pictures: mpsc::Sender<(String, Frame)>,
}

/// How wide the pictures of a browser shall be, and the time between two of them.
#[derive(Clone, Copy, PartialEq)]
struct Wish {
    width: u32,
    pause: Duration,
}

/// The live picture of one browser. Dropped, it ends.
struct Watched {
    wish: Wish,
    drawn: Arc<Notify>,
    task: AbortHandle,
}

impl Drop for Watched {
    fn drop(&mut self) {
        self.task.abort();
    }
}

#[derive(Deserialize)]
#[serde(tag = "type", rename_all = "lowercase")]
enum FromWindow {
    Watch { browsers: Vec<Want> },
    Seen { id: String },
}

#[derive(Deserialize)]
struct Want {
    id: String,
    width: f64,
    #[serde(default)]
    wait: f64,
}

impl Want {
    fn wish(&self) -> Wish {
        Wish {
            width: self.width.clamp(80.0, 4096.0) as u32,
            pause: Duration::from_millis(self.wait.clamp(0.0, 5000.0) as u64),
        }
    }
}

impl Window {
    async fn show(mut self) {
        let (pictures, mut frames) = mpsc::channel(8);
        self.pictures = pictures;
        let Some(mut events) = self.all().await else {
            return;
        };
        let host = self.host.clone();
        let ending = host.ending();
        tokio::pin!(ending);
        let mut pings = interval(PING);
        pings.set_missed_tick_behavior(MissedTickBehavior::Delay);
        loop {
            let sent = tokio::select! {
                event = events.recv() => match event {
                    Ok(event) => {
                        // A browser that came back is watched again.
                        if matches!(event, Event::Browser(_)) {
                            self.watch();
                        }
                        self.send(Message::text(said(&event).to_string())).await
                    }
                    Err(RecvError::Lagged(_)) => match self.all().await {
                        Some(newer) => {
                            events = newer;
                            Some(())
                        }
                        None => None,
                    },
                    Err(RecvError::Closed) => None,
                },
                asked = self.socket.recv() => match asked {
                    Some(Ok(Message::Text(text))) => {
                        self.asked(&text);
                        Some(())
                    }
                    Some(Ok(Message::Close(_)) | Err(_)) | None => None,
                    Some(Ok(_)) => Some(()),
                },
                Some((id, frame)) = frames.recv() => self.send(drawn(&id, &frame)).await,
                _ = pings.tick() => self.send(Message::Ping(Vec::new().into())).await,
                () = &mut ending => None,
            };
            if sent.is_none() {
                let _ = timeout(SLOW, self.socket.send(Message::Close(None))).await;
                return;
            }
        }
    }

    /// Everything that is open, and what changes from there on.
    async fn all(&mut self) -> Option<broadcast::Receiver<Event>> {
        let (projects, browsers, events) = match self.host.look() {
            Ok(all) => all,
            Err(e) => {
                tracing::warn!("a window was not told what is open: {e}");
                return None;
            }
        };
        let state = json!({
            "type": "state",
            "version": env!("CARGO_PKG_VERSION"),
            "projects": projects,
            "browsers": browsers,
        });
        self.send(Message::text(state.to_string())).await?;
        Some(events)
    }

    async fn send(&mut self, message: Message) -> Option<()> {
        timeout(SLOW, self.socket.send(message)).await.ok()?.ok()
    }

    fn asked(&mut self, text: &str) {
        match serde_json::from_str(text) {
            Ok(FromWindow::Watch { browsers }) => {
                self.wanted = browsers
                    .into_iter()
                    .take(WATCHED)
                    .map(|b| (b.id.clone(), b.wish()))
                    .collect();
                self.watch();
            }
            Ok(FromWindow::Seen { id }) => {
                if let Some(watched) = self.watched.get(&id) {
                    watched.drawn.notify_one();
                }
            }
            // A newer window may ask for more than this daemon has.
            Err(e) => tracing::debug!("a window asked what is not known here: {e}"),
        }
    }

    /// Has a live picture of each browser that is wanted and open.
    fn watch(&mut self) {
        self.watched.retain(|id, _| self.wanted.contains_key(id));
        for (id, wish) in &self.wanted {
            let is_there = |w: &Watched| w.wish == *wish && !w.task.is_finished();
            if self.watched.get(id).is_some_and(is_there) {
                continue;
            }
            let Some(mut cast) = self.host.cast(id, wish.width, wish.pause) else {
                continue;
            };
            let drawn = Arc::new(Notify::new());
            let (pictures, seen, id) = (self.pictures.clone(), drawn.clone(), id.clone());
            let task = tokio::spawn({
                let id = id.clone();
                async move {
                    while let Some(frame) = cast.next().await {
                        if pictures.send((id.clone(), frame)).await.is_err() {
                            return;
                        }
                        // The newest one then, however many there were.
                        seen.notified().await;
                    }
                }
            });
            self.watched.insert(
                id,
                Watched {
                    wish: *wish,
                    drawn,
                    task: task.abort_handle(),
                },
            );
        }
    }
}

fn said(event: &Event) -> Value {
    match event {
        Event::Project(project) => json!({"type": "project", "project": project}),
        Event::Browser(browser) => json!({"type": "browser", "browser": browser}),
        Event::Gone(id) => json!({"type": "gone", "id": id}),
        Event::Pointer {
            id,
            x,
            y,
            area,
            tool,
        } => json!({"type": "pointer", "id": id, "x": x, "y": y, "box": area, "tool": tool}),
    }
}

/// A picture as the window reads it: its kind, the browser, the page's size, the JPEG.
fn drawn(id: &str, frame: &Frame) -> Message {
    let size = |n: u32| u16::try_from(n).unwrap_or(u16::MAX).to_be_bytes();
    let mut bytes = Vec::with_capacity(6 + id.len() + frame.jpeg.len());
    bytes.extend([1, id.len() as u8]);
    bytes.extend(id.as_bytes());
    bytes.extend(size(frame.width));
    bytes.extend(size(frame.height));
    bytes.extend(frame.jpeg.iter());
    Message::Binary(bytes.into())
}
