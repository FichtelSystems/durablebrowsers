use std::collections::HashMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use futures::future::BoxFuture;
use parking_lot::Mutex;
use serde::Serialize;
use serde::de::DeserializeOwned;
use serde_json::value::{RawValue, to_raw_value};
use tokio::runtime::Handle;
use tokio::sync::mpsc;

use crate::{CALL_LIMIT, Conn, Error, Result};

/// Something the browser tells on its own.
#[derive(Clone, Debug)]
pub struct Event {
    pub method: String,
    pub params: Box<RawValue>,
    /// The session it came on, empty for the browser's own.
    pub session: String,
}

impl Event {
    /// Its parameters as the caller's type; `None` when they are something else.
    pub fn read<T: DeserializeOwned>(&self) -> Option<T> {
        serde_json::from_str(self.params.get()).ok()
    }
}

type Handler = Arc<dyn Fn(Event) -> BoxFuture<'static, ()> + Send + Sync>;

pub(crate) struct SessionInner {
    id: String,
    handlers: Mutex<HashMap<String, Vec<(u64, Handler)>>>,
    next: AtomicU64,
    /// `None` once the session ended.
    events: Mutex<Option<mpsc::UnboundedSender<Event>>>,
}

impl SessionInner {
    pub(crate) fn start(id: &str, runtime: &Handle) -> Arc<SessionInner> {
        let (tx, mut rx) = mpsc::unbounded_channel::<Event>();
        let session = Arc::new(SessionInner {
            id: id.to_string(),
            handlers: Mutex::default(),
            next: AtomicU64::new(1),
            events: Mutex::new(Some(tx)),
        });
        let weak = Arc::downgrade(&session);
        runtime.spawn(async move {
            while let Some(event) = rx.recv().await {
                let Some(session) = weak.upgrade() else {
                    return;
                };
                let handlers: Vec<Handler> = session
                    .handlers
                    .lock()
                    .get(&event.method)
                    .map(|list| list.iter().map(|(_, handler)| handler.clone()).collect())
                    .unwrap_or_default();
                drop(session);
                for handler in handlers {
                    handler(event.clone()).await;
                }
            }
        });
        session
    }

    pub(crate) fn push(&self, event: Event) {
        // An event nobody asked for is not queued.
        if !self.handlers.lock().contains_key(&event.method) {
            return;
        }
        if let Some(events) = self.events.lock().as_ref() {
            let _ = events.send(event);
        }
    }

    pub(crate) fn end(&self) {
        self.events.lock().take();
        self.handlers.lock().clear();
    }
}

/// One target's side of the connection. A clone is the same session.
#[derive(Clone)]
pub struct Session {
    conn: Conn,
    inner: Arc<SessionInner>,
}

impl Session {
    pub(crate) fn new(conn: Conn, inner: Arc<SessionInner>) -> Session {
        Session { conn, inner }
    }

    pub fn id(&self) -> &str {
        &self.inner.id
    }

    pub fn conn(&self) -> &Conn {
        &self.conn
    }

    /// Calls a method and reads its answer. It can be dropped at any time; the browser still does
    /// what it was asked.
    pub async fn call<R: DeserializeOwned>(
        &self,
        method: &str,
        params: impl Serialize,
    ) -> Result<R> {
        self.call_within(CALL_LIMIT, method, params).await
    }

    /// [`call`](Session::call) with a limit of its own.
    pub async fn call_within<R: DeserializeOwned>(
        &self,
        limit: Duration,
        method: &str,
        params: impl Serialize,
    ) -> Result<R> {
        let shape = |reason: serde_json::Error| Error::Shape {
            method: method.to_string(),
            reason: reason.to_string(),
        };
        let params = to_raw_value(&params).map_err(shape)?;
        // `()` serializes as null, which the browser takes for wrong parameters.
        let params = (params.get() != "null").then_some(params);
        let answer = self.conn.call(self.id(), method, params, limit).await?;
        serde_json::from_str(answer.get()).map_err(shape)
    }

    /// Calls a method whose answer says nothing more than that it was done.
    pub async fn tell(&self, method: &str, params: impl Serialize) -> Result<()> {
        self.call::<serde::de::IgnoredAny>(method, params)
            .await
            .map(drop)
    }

    /// Runs `handler` for every such event from now on, one after the other in the order they came.
    /// Register it before enabling the event's domain: an event without a handler is dropped.
    #[must_use = "the handler goes with the subscription; keep() leaves it for the session's life"]
    pub fn on(
        &self,
        method: &str,
        handler: impl Fn(Event) + Send + Sync + 'static,
    ) -> Subscription {
        self.on_async(method, move |event| {
            handler(event);
            Box::pin(std::future::ready(()))
        })
    }

    /// [`on`](Session::on) for a handler that calls the browser. The session's next event waits for it.
    #[must_use = "the handler goes with the subscription; keep() leaves it for the session's life"]
    pub fn on_async(
        &self,
        method: &str,
        handler: impl Fn(Event) -> BoxFuture<'static, ()> + Send + Sync + 'static,
    ) -> Subscription {
        let id = self.inner.next.fetch_add(1, Ordering::Relaxed);
        self.inner
            .handlers
            .lock()
            .entry(method.to_string())
            .or_default()
            .push((id, Arc::new(handler)));
        Subscription {
            session: self.inner.clone(),
            method: method.to_string(),
            id,
            kept: false,
        }
    }
}

/// Dropped, its handler runs no more.
pub struct Subscription {
    session: Arc<SessionInner>,
    method: String,
    id: u64,
    kept: bool,
}

impl Subscription {
    /// Leaves the handler in place for as long as the session lives.
    pub fn keep(mut self) {
        self.kept = true;
    }
}

impl Drop for Subscription {
    fn drop(&mut self) {
        if self.kept {
            return;
        }
        let mut handlers = self.session.handlers.lock();
        if let Some(list) = handlers.get_mut(&self.method) {
            list.retain(|(id, _)| *id != self.id);
            if list.is_empty() {
                handlers.remove(&self.method);
            }
        }
    }
}
