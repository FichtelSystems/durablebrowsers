//! A browser that answers from a script, for tests: every call it gets is kept, every answer comes from
//! a function the test gave for its method, and events are sent when the test says so.

use std::collections::HashMap;
use std::io::{BufRead, BufReader, PipeWriter, Write};
use std::sync::Arc;

use parking_lot::Mutex;
use serde_json::{Value, json};

use crate::Conn;

/// One call the fake got.
#[derive(Clone, Debug)]
pub struct Call {
    pub method: String,
    pub params: Value,
    pub session: String,
}

type Script = Arc<dyn Fn(&Call) -> Reply + Send + Sync>;

/// What the fake does with a call.
pub enum Reply {
    Result(Value),
    Error(&'static str),
    /// No answer at all, as a browser that hangs.
    Nothing,
}

impl From<Value> for Reply {
    fn from(result: Value) -> Reply {
        Reply::Result(result)
    }
}

/// The browser's end. A clone is the same browser.
#[derive(Clone)]
pub struct Fake(Arc<Inner>);

struct Inner {
    out: Mutex<Option<PipeWriter>>,
    scripts: Mutex<HashMap<String, Script>>,
    calls: Mutex<Vec<Call>>,
}

impl Fake {
    /// A fake browser and the connection to it. A method without a script answers `{}`.
    pub fn start() -> (Conn, Fake) {
        let (from_client, to_fake) = std::io::pipe().expect("a pipe");
        let (from_fake, to_client) = std::io::pipe().expect("a pipe");
        let fake = Fake(Arc::new(Inner {
            out: Mutex::new(Some(to_client)),
            scripts: Mutex::default(),
            calls: Mutex::default(),
        }));
        let serving = fake.clone();
        std::thread::spawn(move || {
            let mut read = BufReader::new(from_client);
            let mut message = Vec::new();
            while read
                .read_until(0, &mut message)
                .is_ok_and(|n| n > 0 && message.last() == Some(&0))
            {
                message.pop();
                if let Ok(message) = serde_json::from_slice(&message) {
                    serving.answer(message);
                }
                message.clear();
            }
            serving.hang_up();
        });
        let conn = Conn::over(from_fake, to_fake).expect("threads for the connection");
        (conn, fake)
    }

    /// How a method is answered from now on.
    pub fn on<R: Into<Reply>>(
        &self,
        method: &str,
        script: impl Fn(&Call) -> R + Send + Sync + 'static,
    ) -> &Fake {
        self.0.scripts.lock().insert(
            method.to_string(),
            Arc::new(move |call| script(call).into()),
        );
        self
    }

    /// Sends an event; `session` is empty for the browser's own.
    pub fn emit(&self, session: &str, method: &str, params: Value) {
        let mut event = json!({"method": method, "params": params});
        if !session.is_empty() {
            event["sessionId"] = session.into();
        }
        self.send(&event);
    }

    /// Every call so far, in order.
    pub fn calls(&self) -> Vec<Call> {
        self.0.calls.lock().clone()
    }

    /// The parameters of every call of one method so far.
    pub fn calls_of(&self, method: &str) -> Vec<Value> {
        let calls = self.0.calls.lock();
        calls
            .iter()
            .filter(|call| call.method == method)
            .map(|call| call.params.clone())
            .collect()
    }

    /// Ends the connection, as a browser that crashed does.
    pub fn hang_up(&self) {
        self.0.out.lock().take();
    }

    fn answer(&self, message: Value) {
        let text = |name: &str| message[name].as_str().unwrap_or_default().to_string();
        let call = Call {
            method: text("method"),
            params: message.get("params").cloned().unwrap_or_else(|| json!({})),
            session: text("sessionId"),
        };
        self.0.calls.lock().push(call.clone());
        let script = self.0.scripts.lock().get(&call.method).cloned();
        let mut answer = match script.map_or_else(|| json!({}).into(), |script| script(&call)) {
            Reply::Result(result) => json!({"id": message["id"], "result": result}),
            Reply::Error(text) => {
                json!({"id": message["id"], "error": {"code": -32000, "message": text}})
            }
            Reply::Nothing => return,
        };
        if !call.session.is_empty() {
            answer["sessionId"] = call.session.into();
        }
        self.send(&answer);
    }

    fn send(&self, message: &Value) {
        let mut data = message.to_string().into_bytes();
        data.push(0);
        if let Some(out) = self.0.out.lock().as_mut() {
            let _ = out.write_all(&data);
        }
    }
}
