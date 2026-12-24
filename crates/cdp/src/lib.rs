//! A client of the DevTools Protocol that knows its envelope and no domain: calls and their answers,
//! events in order per session, many sessions on one connection (flat mode). Callers pass small
//! structs of their own.
//!
//! The connection is a pipe, which Windows can only read and write with a thread that waits, so each
//! connection has two threads of its own; everything above them is async.

mod error;
#[cfg(feature = "fake")]
pub mod fake;
mod meter;
mod session;

use std::collections::HashMap;
use std::io::{BufRead, BufReader, Read, Write};
use std::sync::Arc;
use std::sync::atomic::{AtomicI64, Ordering};
use std::time::Duration;

use parking_lot::Mutex;
use serde::Deserialize;
use serde_json::value::RawValue;
use tokio::runtime::Handle;
use tokio::sync::{oneshot, watch};

pub use error::Error;
pub use meter::Meter;
pub use session::{Event, Session, Subscription};

use session::SessionInner;

/// How long a call waits when its caller sets no shorter limit: nothing waits forever for a browser
/// that hangs.
pub const CALL_LIMIT: Duration = Duration::from_secs(90);

pub type Result<T> = std::result::Result<T, Error>;

/// One browser's connection. A clone is the same connection.
#[derive(Clone)]
pub struct Conn(Arc<Inner>);

struct Inner {
    next: AtomicI64,
    /// To the writing thread; `None` once closed, which ends the thread and closes the pipe.
    out: Mutex<Option<std::sync::mpsc::Sender<Vec<u8>>>>,
    /// `None` once closed: a call that comes later is refused at once.
    waiting: Mutex<Option<HashMap<i64, oneshot::Sender<Answer>>>>,
    sessions: Mutex<HashMap<String, Arc<SessionInner>>>,
    closed: watch::Sender<bool>,
    runtime: Handle,
}

type Answer = std::result::Result<Box<RawValue>, ProtocolError>;

#[derive(Debug, Clone, Deserialize)]
struct ProtocolError {
    #[serde(default)]
    code: i64,
    #[serde(default)]
    message: String,
    #[serde(default)]
    data: Option<String>,
}

/// What the browser sends, looked at once: the parts a caller reads stay as they came.
#[derive(Deserialize)]
struct Message<'a> {
    #[serde(default)]
    id: i64,
    #[serde(default, rename = "sessionId")]
    session: Option<String>,
    #[serde(default)]
    method: Option<String>,
    #[serde(default, borrow)]
    params: Option<&'a RawValue>,
    #[serde(default, borrow)]
    result: Option<&'a RawValue>,
    #[serde(default)]
    error: Option<ProtocolError>,
}

impl Conn {
    /// Speaks over a pair of pipes, one message a NUL. Call it inside a tokio runtime, whose tasks
    /// deliver the events.
    pub fn over(
        read: impl Read + Send + 'static,
        write: impl Write + Send + 'static,
    ) -> std::io::Result<Conn> {
        let (out, rx) = std::sync::mpsc::channel::<Vec<u8>>();
        let conn = Conn(Arc::new(Inner {
            next: AtomicI64::new(1),
            out: Mutex::new(Some(out)),
            waiting: Mutex::new(Some(HashMap::new())),
            sessions: Mutex::new(HashMap::new()),
            closed: watch::Sender::new(false),
            runtime: Handle::current(),
        }));
        let writing = conn.clone();
        std::thread::Builder::new()
            .name("cdp-write".into())
            .spawn(move || {
                let mut write = write;
                while let Ok(message) = rx.recv() {
                    if write
                        .write_all(&message)
                        .and_then(|()| write.flush())
                        .is_err()
                    {
                        writing.close();
                        return;
                    }
                }
            })?;
        let reading = conn.clone();
        std::thread::Builder::new()
            .name("cdp-read".into())
            .spawn(move || {
                let mut read = BufReader::with_capacity(1 << 16, read);
                let mut message = Vec::new();
                loop {
                    message.clear();
                    match read.read_until(0, &mut message) {
                        Ok(n) if n > 0 && message.last() == Some(&0) => {
                            message.pop();
                            reading.take(&message);
                        }
                        _ => break,
                    }
                    // One answer of many megabytes must not keep its room for good.
                    if message.capacity() > 1 << 22 {
                        message = Vec::new();
                    }
                }
                reading.close();
            })?;
        Ok(conn)
    }

    /// The browser's own session.
    pub fn browser(&self) -> Session {
        self.session("")
    }

    /// A session that `Target.attachToTarget` made; asked for again it is the same one.
    pub fn session(&self, id: &str) -> Session {
        let mut sessions = self.0.sessions.lock();
        let inner = match sessions.get(id) {
            Some(inner) => inner.clone(),
            None => {
                let inner = SessionInner::start(id, &self.0.runtime);
                if self.is_closed() {
                    inner.end();
                } else {
                    sessions.insert(id.to_string(), inner.clone());
                }
                inner
            }
        };
        Session::new(self.clone(), inner)
    }

    /// Drops a session: its handlers run no more. Its target is not touched.
    pub fn forget(&self, id: &str) {
        if let Some(session) = self.0.sessions.lock().remove(id) {
            session.end();
        }
    }

    /// Whether both are one browser's connection.
    pub fn same(&self, other: &Conn) -> bool {
        Arc::ptr_eq(&self.0, &other.0)
    }

    pub fn is_closed(&self) -> bool {
        *self.0.closed.borrow()
    }

    /// Returns when the connection has closed, by either side.
    pub async fn closed(&self) {
        let mut closed = self.0.closed.subscribe();
        // An error means that the sender is gone, which it is not while `self` lives.
        let _ = closed.wait_for(|closed| *closed).await;
    }

    /// Ends the connection; every call that waits fails with [`Error::Closed`].
    pub fn close(&self) {
        if self.0.closed.send_replace(true) {
            return;
        }
        self.0.out.lock().take();
        // Dropped, a waiting call sees its sender gone.
        self.0.waiting.lock().take();
        for (_, session) in self.0.sessions.lock().drain() {
            session.end();
        }
    }

    fn take(&self, data: &[u8]) {
        // A message that cannot be read is dropped: the next one may be fine.
        let Ok(message) = serde_json::from_slice::<Message>(data) else {
            tracing::debug!(bytes = data.len(), "a message of the browser is not JSON");
            return;
        };
        if message.id != 0 {
            let waiter = self
                .0
                .waiting
                .lock()
                .as_mut()
                .and_then(|w| w.remove(&message.id));
            if let Some(waiter) = waiter {
                let _ = waiter.send(match message.error {
                    Some(error) => Err(error),
                    None => Ok(message.result.map_or_else(empty, ToOwned::to_owned)),
                });
            }
            return;
        }
        let Some(method) = message.method else { return };
        let id = message.session.unwrap_or_default();
        let session = self.0.sessions.lock().get(&id).cloned();
        if let Some(session) = session {
            session.push(Event {
                method,
                params: message.params.map_or_else(empty, ToOwned::to_owned),
                session: id,
            });
        }
    }

    async fn call(
        &self,
        session: &str,
        method: &str,
        params: Option<Box<RawValue>>,
        limit: Duration,
    ) -> Result<Box<RawValue>> {
        let id = self.0.next.fetch_add(1, Ordering::Relaxed);
        let mut message = format!(
            r#"{{"id":{id},"method":{}"#,
            serde_json::Value::from(method)
        );
        if !session.is_empty() {
            message.push_str(r#","sessionId":"#);
            message.push_str(&serde_json::Value::from(session).to_string());
        }
        if let Some(params) = params {
            message.push_str(r#","params":"#);
            message.push_str(params.get());
        }
        message.push('}');
        let mut message = message.into_bytes();
        message.push(0);

        let (tx, rx) = oneshot::channel();
        match self.0.waiting.lock().as_mut() {
            Some(waiting) => waiting.insert(id, tx),
            None => return Err(Error::Closed),
        };
        // Also when the caller stops waiting: an answer nobody waits for is forgotten.
        let _entry = Entry { conn: self, id };
        let sent = match self.0.out.lock().as_ref() {
            Some(out) => out.send(message).is_ok(),
            None => false,
        };
        if !sent {
            return Err(Error::Closed);
        }
        let _metered = meter::begin();
        match tokio::time::timeout(limit, rx).await {
            Ok(Ok(Ok(result))) => Ok(result),
            Ok(Ok(Err(e))) => Err(Error::Protocol {
                method: method.to_string(),
                code: e.code,
                message: e.message,
                data: e.data.filter(|d| !d.is_empty()),
            }),
            Ok(Err(_)) => Err(Error::Closed),
            Err(_) => Err(Error::NoAnswer {
                method: method.to_string(),
            }),
        }
    }
}

struct Entry<'a> {
    conn: &'a Conn,
    id: i64,
}

impl Drop for Entry<'_> {
    fn drop(&mut self) {
        if let Some(waiting) = self.conn.0.waiting.lock().as_mut() {
            waiting.remove(&self.id);
        }
    }
}

fn empty() -> Box<RawValue> {
    RawValue::from_string("{}".into()).expect("an empty object is JSON")
}

#[cfg(test)]
mod tests;
